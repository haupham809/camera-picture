package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode"

	"github.com/hauph/camera/backend/internal/clientip"
	"github.com/hauph/camera/backend/internal/mail"
)

// Đặt lại mật khẩu và xác minh email bằng mã gõ vào app.
//
// Dùng mã thay vì liên kết: liên kết cần tên miền, universal link và một trang web, còn
// mã thì chạy ngay trên mọi bản dựng và iOS tự điền được từ hộp thư.

type CodePurpose string

const (
	PurposeReset  CodePurpose = "reset"
	PurposeVerify CodePurpose = "verify"
)

const (
	EmailCodeTTL = 15 * time.Minute
	// MaxEmailCodeAttempts cùng trần số mã mỗi giờ giữ xác suất đoán trúng một mã 8 chữ
	// số dưới một phần triệu mỗi giờ.
	MaxEmailCodeAttempts = 5

	emailCodeDigits = 8

	mailWindow = time.Hour
	// Theo người gọi, trên mọi địa chỉ thư: chặn rải thư hàng loạt.
	maxMailsClient = 20
	maxMailsPair   = 3
	// Theo hộp thư, trên mọi người gọi: đây là thứ bảo vệ hộp thư của nạn nhân.
	maxMailsAccount = 6
	// Trần riêng cho thư báo đổi mật khẩu. Dùng chung với mã thì kẻ tấn công xin mã cho
	// cạn trần rồi mới đổi mật khẩu, và chủ tài khoản không được báo.
	maxNoticesAccount = 5
)

var (
	ErrMailNotConfigured = errors.New("chưa cấu hình gửi email")
	// ErrEmailCodeInvalid gộp mọi lý do: sai, hết hạn, hết lượt, đã dùng, email không có
	// tài khoản. Tách ra là cho người gọi dò được email nào đã đăng ký.
	ErrEmailCodeInvalid = errors.New("mã không đúng hoặc đã hết hạn")
	ErrEmailVerified    = errors.New("email đã được xác minh")
	ErrNoEmail          = errors.New("tài khoản không có email nhận được thư")
	ErrNoPassword       = errors.New("tài khoản chưa đặt mật khẩu")
)

// EmailCode là một mã đang chờ. Hash là bcrypt; bản gốc chỉ nằm trong thư.
type EmailCode struct {
	UserID    string
	Purpose   CodePurpose
	Email     string
	Hash      []byte
	ExpiresAt time.Time
}

// Mailer là hàng đợi gửi thư ở nền. Xem mail.Queue.
type Mailer interface {
	Enqueue(kind string, prepare mail.Prepare) error
}

// SetMailer bật đặt lại mật khẩu và xác minh email. Phải gọi trước khi phục vụ request.
func (s *Service) SetMailer(m Mailer) { s.mailer = m }

func (s *Service) MailConfigured() bool { return s.mailer != nil }

// RequestPasswordReset xếp hàng gửi mã rồi trả về ngay.
//
// Nó không tra cơ sở dữ liệu xem email có tài khoản hay không, nên cả nội dung lẫn thời
// gian phản hồi đều không nói lên điều đó.
func (s *Service) RequestPasswordReset(ctx context.Context, email, clientIP string) error {
	if s.mailer == nil {
		return ErrMailNotConfigured
	}
	email = normalizeEmail(email)
	if !mail.ValidAddress(email) {
		return ErrInvalidEmail
	}
	return s.enqueueCode(ctx, PurposeReset, email, clientIP, func(ctx context.Context) (User, bool, error) {
		user, err := s.repo.UserByEmail(ctx, email)
		if errors.Is(err, ErrUserNotFound) {
			return User{}, false, nil
		}
		if err != nil {
			return User{}, false, err
		}
		if user.EmailVerified {
			return user, true, nil
		}
		// Email chưa xác minh: chỉ tài khoản mật khẩu mới được đặt lại, vì ở đó email
		// chính là tên đăng nhập. Tài khoản Apple/Google mà nhà cung cấp KHÔNG xác nhận
		// email thì chủ hộp thư có thể là người khác; gửi mã là trao tài khoản cho họ.
		has, err := s.HasPassword(ctx, user.ID)
		return user, has, err
	})
}

// RequestEmailVerification gửi mã xác minh cho email của người đang đăng nhập.
func (s *Service) RequestEmailVerification(ctx context.Context, user User, clientIP string) error {
	if s.mailer == nil {
		return ErrMailNotConfigured
	}
	if user.EmailVerified {
		return ErrEmailVerified
	}
	if !mail.ValidAddress(user.Email) {
		return ErrNoEmail
	}
	return s.enqueueCode(ctx, PurposeVerify, user.Email, clientIP, func(context.Context) (User, bool, error) {
		return user, true, nil
	})
}

func (s *Service) enqueueCode(
	ctx context.Context, purpose CodePurpose, email, clientIP string,
	resolve func(context.Context) (User, bool, error),
) error {
	attempt, err := s.admitMail(ctx, email, clientIP)
	if err != nil {
		return err
	}
	err = s.mailer.Enqueue("code-"+string(purpose), func(ctx context.Context) (*mail.Message, error) {
		// Sinh và băm mã TRƯỚC khi biết có tài khoản hay không. Bỏ bước băm ở nhánh
		// "không có" thì một lượt đăng nhập gửi ngay sau đó đo được hàng đợi bcrypt có
		// bận hay không, và suy ra email nào đã đăng ký.
		code, err := newEmailCode()
		if err != nil {
			return nil, err
		}
		hash, err := s.hashes.generate(ctx, code)
		if err != nil {
			return nil, err
		}
		user, ok, err := resolve(ctx)
		if err != nil || !ok {
			return nil, err
		}
		if err := s.repo.SaveEmailCode(ctx, EmailCode{
			UserID: user.ID, Purpose: purpose, Email: email, Hash: hash, ExpiresAt: s.now().Add(EmailCodeTTL),
		}); err != nil {
			return nil, err
		}
		return codeMessage(purpose, email, code)
	})
	if err != nil {
		attempt.refund()
		return ErrBusy
	}
	return nil
}

// ResetPassword đặt mật khẩu mới bằng mã trong thư. KHÔNG trả phiên: người dùng đăng nhập
// lại bằng mật khẩu mới, nên tài khoản bật TOTP vẫn phải qua bước hai.
func (s *Service) ResetPassword(ctx context.Context, email, code, newPassword, clientIP string) error {
	if s.mailer == nil {
		return ErrMailNotConfigured
	}
	if err := checkNewPassword(newPassword); err != nil {
		return err
	}
	email = normalizeEmail(email)
	attempt, err := s.limits.take(codeLimits(email, clientIP))
	if err != nil {
		return err
	}
	rec, err := s.checkEmailCode(ctx, PurposeReset, email, code)
	if err != nil {
		return err
	}
	hash, err := s.hashes.generate(ctx, newPassword)
	if err != nil {
		return err
	}
	ok, err := s.repo.ResetPassword(ctx, rec, hash, s.now())
	if err != nil {
		return err
	}
	if !ok {
		// Request song song đã dùng mã này, hoặc mã mới vừa thay nó.
		return ErrEmailCodeInvalid
	}
	attempt.refund()
	// Người vừa đọc được hộp thư không nên bị các lượt đoán sai trước đó chặn ngoài cửa.
	s.limits.forget(signInKeys(email, clientIP).pair)
	s.rememberClient(ctx, email, clientIP)
	s.notifyPasswordChanged(email)
	return nil
}

// VerifyEmail đánh dấu email đã xác minh. Từ đó quy tắc tự ghép tài khoản (resolveUser)
// coi phía này là đã xác minh.
func (s *Service) VerifyEmail(ctx context.Context, user User, code, clientIP string) (User, error) {
	if s.mailer == nil {
		return User{}, ErrMailNotConfigured
	}
	if user.EmailVerified {
		return user, nil
	}
	if user.Email == "" {
		return User{}, ErrNoEmail
	}
	attempt, err := s.limits.take(codeLimits(user.Email, clientIP))
	if err != nil {
		return User{}, err
	}
	rec, err := s.checkEmailCode(ctx, PurposeVerify, user.Email, code)
	if err != nil {
		return User{}, err
	}
	if rec.UserID != user.ID {
		return User{}, ErrEmailCodeInvalid
	}
	ok, err := s.repo.ConfirmEmail(ctx, rec, s.now())
	if err != nil {
		return User{}, err
	}
	if !ok {
		return User{}, ErrEmailCodeInvalid
	}
	attempt.refund()
	return s.repo.UserByID(ctx, user.ID)
}

// checkEmailCode làm cùng những bước như nhau dù mã có tồn tại hay không: một lần giữ
// lượt, một lần bcrypt. Xem checkPassword.
func (s *Service) checkEmailCode(ctx context.Context, purpose CodePurpose, email, raw string) (EmailCode, error) {
	code := normalizeEmailCode(raw)
	if code == "" || !mail.ValidAddress(email) {
		return EmailCode{}, ErrEmailCodeInvalid
	}
	rec, err := s.repo.ClaimEmailCode(ctx, purpose, email, s.now())
	if err != nil && !errors.Is(err, ErrEmailCodeInvalid) {
		return EmailCode{}, err
	}
	hash := rec.Hash
	if err != nil {
		hash = dummyHash
	}
	match, cerr := s.hashes.compare(ctx, hash, code)
	if cerr != nil {
		return EmailCode{}, cerr
	}
	if err != nil || !match {
		return EmailCode{}, ErrEmailCodeInvalid
	}
	return rec, nil
}

// ChangePassword đổi mật khẩu khi đang đăng nhập và thu hồi mọi phiên KHÁC. token là
// phiên đang gọi; giữ nó lại để người dùng không bị đá ra ngay sau khi đổi.
//
// Không cần cấu hình email: thiếu thì chỉ không có thư báo.
func (s *Service) ChangePassword(ctx context.Context, user User, token, current, newPassword, clientIP string) error {
	if err := checkNewPassword(newPassword); err != nil {
		return err
	}
	old, err := s.repo.PasswordHash(ctx, user.ID)
	if errors.Is(err, ErrUserNotFound) || (err == nil && len(old) == 0) {
		return ErrNoPassword
	}
	if err != nil {
		return err
	}
	attempt, err := s.limits.take([]limit{
		{key: keyOf("password-change-user", user.ID), max: maxSignInFailuresPair},
		{key: keyOf("password-change-client", clientip.Bucket(clientIP)), max: maxSignInFailuresClient},
	})
	if err != nil {
		return err
	}
	match, err := s.hashes.compare(ctx, old, current)
	if err != nil {
		attempt.refund()
		return err
	}
	if !match {
		return ErrWrongPassword
	}
	hash, err := s.hashes.generate(ctx, newPassword)
	if err != nil {
		attempt.refund()
		return err
	}
	ok, err := s.repo.ChangePassword(ctx, user.ID, old, hash, hashToken(token), s.now())
	if err != nil {
		return err
	}
	if !ok {
		// Mật khẩu vừa bị đổi ở nơi khác: mật khẩu "hiện tại" không còn đúng nữa.
		return ErrWrongPassword
	}
	attempt.refund()
	s.notifyPasswordChanged(user.Email)
	return nil
}

func (s *Service) HasPassword(ctx context.Context, userID string) (bool, error) {
	hash, err := s.repo.PasswordHash(ctx, userID)
	if errors.Is(err, ErrUserNotFound) {
		return false, nil
	}
	return len(hash) > 0, err
}

// notifyPasswordChanged bỏ qua lỗi: mật khẩu đã đổi xong, và hàng đợi tự ghi log.
func (s *Service) notifyPasswordChanged(email string) {
	if s.mailer == nil || !mail.ValidAddress(email) {
		return
	}
	if _, err := s.limits.take([]limit{
		{key: keyOf("notice-account", email), max: maxNoticesAccount, window: mailWindow},
	}); err != nil {
		return
	}
	at := s.now()
	_ = s.mailer.Enqueue("password-changed", func(context.Context) (*mail.Message, error) {
		return passwordChangedMessage(email, at)
	})
}

// admitMail giới hạn số thư gửi tới một hộp thư. Địa chỉ từng đăng nhập vào tài khoản
// được miễn trần theo hộp thư, cùng lý do với admitSignIn: không thì kẻ xin mã liên tục
// giữ được chủ tài khoản ở ngoài cửa.
func (s *Service) admitMail(ctx context.Context, email, clientIP string) (attempt, error) {
	ip := clientip.Bucket(clientIP)
	account := keyOf("mail-account", email)
	return s.takeOrKnown(ctx, []limit{
		{key: keyOf("mail-client", ip), max: maxMailsClient, window: mailWindow},
		{key: keyOf("mail-pair", ip, email), max: maxMailsPair, window: mailWindow},
	}, limit{key: account, max: maxMailsAccount, window: mailWindow}, email, clientIP)
}

func codeLimits(email, clientIP string) []limit {
	ip := clientip.Bucket(clientIP)
	return []limit{
		{key: keyOf("code-client", ip), max: maxSignInFailuresClient},
		{key: keyOf("code-pair", ip, email), max: maxSignInFailuresPair},
	}
}

func newEmailCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(100_000_000))
	if err != nil {
		return "", fmt.Errorf("sinh mã email: %w", err)
	}
	return fmt.Sprintf("%0*d", emailCodeDigits, n), nil
}

// normalizeEmailCode bỏ khoảng trắng và gạch nối do chép dán; trả rỗng khi không phải 8
// chữ số.
func normalizeEmailCode(raw string) string {
	if len(raw) > 64 {
		return ""
	}
	code := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '-' {
			return -1
		}
		return r
	}, raw)
	if len(code) != emailCodeDigits || strings.Trim(code, "0123456789") != "" {
		return ""
	}
	return code
}
