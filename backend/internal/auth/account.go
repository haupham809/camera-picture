package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var (
	ErrUserNotFound     = errors.New("không tìm thấy người dùng")
	ErrWrongCredentials = errors.New("email hoặc mật khẩu không đúng")
	ErrEmailTaken       = errors.New("email đã được dùng")
	ErrWeakPassword     = errors.New("mật khẩu quá yếu")
	ErrSessionInvalid   = errors.New("phiên không hợp lệ")
	ErrInvalidEmail     = errors.New("email không hợp lệ")
	ErrPasswordTooLong  = errors.New("mật khẩu tối đa 72 byte")
	// ErrProviderNotConfigured: bản triển khai này chưa bật Apple/Google.
	ErrProviderNotConfigured = errors.New("nhà cung cấp đăng nhập chưa được cấu hình")
	// ErrIdentityTaken: danh tính Apple/Google này đã thuộc về một tài khoản khác.
	ErrIdentityTaken      = errors.New("danh tính đã liên kết với tài khoản khác")
	ErrLinkRequiresSignIn = errors.New("email đã tồn tại với phương thức đăng nhập khác")
	// ErrMFARequired: mật khẩu đúng nhưng tài khoản đã bật TOTP; không có token.
	ErrMFARequired = errors.New("cần xác thực hai lớp")
)

type User struct {
	ID            string
	Email         string
	EmailVerified bool
	Name          string
	CreatedAt     time.Time
}

type IdentityRecord struct {
	UserID   string
	Provider Provider
	Subject  string
	Email    string
	// CreatedAt do tầng lưu trữ ghi ở lần liên kết đầu tiên; LinkIdentity bỏ qua trường này.
	CreatedAt time.Time
}

type SessionRecord struct {
	UserID    string
	ExpiresAt time.Time
}

// Repo là tầng lưu trữ mà Service cần. Tách interface để test được toàn bộ logic
// tài khoản — vốn là nơi tập trung các quyết định bảo mật — mà không cần Postgres.
type Repo interface {
	UserByIdentity(ctx context.Context, p Provider, subject string) (User, error)
	UserByEmail(ctx context.Context, email string) (User, error)
	UserByID(ctx context.Context, id string) (User, error)
	CreateUser(ctx context.Context, email, name string, emailVerified bool) (User, error)
	// LinkIdentity gắn danh tính vào người dùng. Đã thuộc về chính người đó thì là
	// no-op; thuộc về người KHÁC thì PHẢI trả ErrIdentityTaken, không được đổi chủ.
	LinkIdentity(ctx context.Context, rec IdentityRecord) error
	IdentitiesOf(ctx context.Context, userID string) ([]IdentityRecord, error)

	SetPasswordHash(ctx context.Context, userID string, hash []byte) error
	PasswordHash(ctx context.Context, userID string) ([]byte, error)

	CreateSession(ctx context.Context, userID string, tokenHash []byte, expiresAt time.Time) error
	SessionByTokenHash(ctx context.Context, tokenHash []byte) (SessionRecord, error)
	DeleteSession(ctx context.Context, tokenHash []byte) error
	DeleteSessionsOfUser(ctx context.Context, userID string) error

	// RememberClient và ClientKnown giữ dấu vết "tài khoản này từng đăng nhập từ địa
	// chỉ này". key đã băm; xem signInKeys.
	RememberClient(ctx context.Context, key []byte, at time.Time) error
	ClientKnown(ctx context.Context, key []byte, since time.Time) (bool, error)

	// TOTPConfigured cho biết tầng lưu trữ mã hoá được bí mật TOTP. Sai thì mọi
	// thao tác TOTP trả ErrTOTPNotConfigured thay vì ghi bí mật dạng thô.
	TOTPConfigured() bool
	TOTP(ctx context.Context, userID string) (TOTPRecord, error)
	SavePendingTOTP(ctx context.Context, userID, secret string, at time.Time) error
	ConfirmTOTP(ctx context.Context, userID string, step int64, at time.Time, codes []BackupCodeHash) error
	// AdvanceTOTPStep đặt bước đã dùng nếu bước đó mới hơn bước đã ghi (so sánh
	// và gán nguyên tử), trả false khi request khác vừa dùng mất bước này.
	AdvanceTOTPStep(ctx context.Context, userID string, step int64, at time.Time) (bool, error)
	ReplaceBackupCodes(ctx context.Context, userID string, codes []BackupCodeHash, at time.Time) error
	BackupCodes(ctx context.Context, userID string) ([]BackupCode, error)
	ConsumeBackupCode(ctx context.Context, userID string, id int64, at time.Time) (bool, error)
	DeleteTOTP(ctx context.Context, userID string) error

	CreateSignInChallenge(ctx context.Context, userID string, ticketHash []byte, expiresAt, createdAt time.Time) error
	SignInChallenge(ctx context.Context, ticketHash []byte) (SignInChallenge, error)
	// ClaimSignInChallenge kiểm tra hạn, đã dùng, số lượt rồi tăng lượt trong một
	// thao tác, để nhiều request song song không cùng lọt qua trần lượt thử.
	ClaimSignInChallenge(ctx context.Context, ticketHash []byte, now time.Time) (SignInChallenge, error)
	ConsumeSignInChallenge(ctx context.Context, ticketHash []byte, at time.Time) (bool, error)

	// SaveEmailCode thay mã cũ cùng mục đích của người đó và đếm lại lượt thử từ đầu.
	SaveEmailCode(ctx context.Context, code EmailCode) error
	// ClaimEmailCode tìm mã còn hạn, còn lượt theo địa chỉ nhận thư và tính một lượt thử
	// trong cùng một thao tác. Không có thì ErrEmailCodeInvalid. Hai nhánh phải tốn thời
	// gian như nhau.
	ClaimEmailCode(ctx context.Context, purpose CodePurpose, email string, now time.Time) (EmailCode, error)
	// ResetPassword dùng mã và đổi mật khẩu trong MỘT giao dịch; false khi mã đã bị dùng,
	// bị thay hay hết hạn. Cùng giao dịch đó:
	//   - xoá mọi phiên, phiếu đăng nhập đang chờ và mã email khác;
	//   - email chưa xác minh mà tài khoản không bật TOTP thì thành đã xác minh, và gỡ
	//     mọi danh tính Apple/Google. Người đăng ký trước bằng email của người khác có
	//     thể đã gắn Google của họ vào để giữ đường quay lại. Google của chính chủ thì
	//     tự ghép lại ở lần đăng nhập sau, vì lúc đó cả hai phía đều đã xác minh.
	//   - bật TOTP thì giữ nguyên cả hai: hộp thư không được một mình mở ra con đường
	//     đăng nhập Apple/Google, vốn không hỏi mã TOTP.
	ResetPassword(ctx context.Context, code EmailCode, newHash []byte, at time.Time) (bool, error)
	// ChangePassword chỉ ghi khi hash hiện tại đúng là oldHash, rồi xoá mọi phiên trừ
	// keepSession, phiếu đăng nhập và mã đặt lại đang chờ.
	ChangePassword(ctx context.Context, userID string, oldHash, newHash, keepSession []byte, at time.Time) (bool, error)
	// ConfirmEmail dùng mã và đánh dấu đã xác minh, nếu email tài khoản vẫn là địa chỉ
	// mã đã gửi tới.
	ConfirmEmail(ctx context.Context, code EmailCode, at time.Time) (bool, error)
}

type Service struct {
	repo      Repo
	verifiers map[Provider]*Verifier
	now       func() time.Time

	// sessionTTL đủ dài để nhiếp ảnh gia không phải đăng nhập lại giữa buổi chụp.
	sessionTTL time.Duration

	limits *limiter
	hashes *hashGate
	// mailer nil: các tính năng cần gửi email trả ErrMailNotConfigured.
	mailer Mailer
}

func NewService(repo Repo, verifiers map[Provider]*Verifier, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{
		repo:       repo,
		verifiers:  verifiers,
		now:        now,
		sessionTTL: 90 * 24 * time.Hour,
		limits:     newLimiter(now),
		hashes:     newHashGate(),
	}
}

// bcryptCost 12 là cân bằng giữa chi phí bẻ khoá và độ trễ đăng nhập (~250ms trên
// phần cứng hiện đại). Đừng hạ xuống để "đăng nhập nhanh hơn" — chi phí đó chính
// là thứ bảo vệ mật khẩu khi cơ sở dữ liệu bị lộ.
const bcryptCost = 12

// WithHashCost cho bộ test HTTP hạ chi phí bcrypt dưới -race: hàng chục lần đăng ký
// thật ở chi phí 12 vượt hạn 10 phút của go test trên máy chậm. Không bao giờ gọi
// ngoài test — quên gọi thì vẫn giữ bcryptCost.
func (s *Service) WithHashCost(cost int) *Service {
	if cost >= bcrypt.MinCost && cost <= bcryptCost {
		s.hashes.cost = cost
	}
	return s
}

// dummyHash dùng cho phòng thủ chống dò tài khoản qua thời gian phản hồi. Xem
// checkPassword.
var dummyHash []byte

func init() {
	dummyHash, _ = bcrypt.GenerateFromPassword([]byte("chuoi-gia-de-can-bang-thoi-gian"), bcryptCost)
}

// SignInWithOIDC đăng nhập bằng Apple hoặc Google.
//
// TOTP KHÔNG áp cho đường này. Apple/Google đã tự làm xác thực hai lớp (hoặc
// passkey) ở phía họ; bắt thêm mã TOTP chỉ khoá chủ tài khoản ra ngoài khi họ
// không cài app xác thực, mà không chặn được kẻ đã chiếm được tài khoản Apple/Google.
// TOTP chỉ gác đường mật khẩu — nơi một chuỗi bị lộ là vào được ngay.
//
// firstAuthName là cạm bẫy riêng của Apple: Apple CHỈ trả tên người dùng ở lần
// uỷ quyền ĐẦU TIÊN, và chỉ trả cho client, không nằm trong ID token. Các lần sau
// chỉ có sub. Không lưu ngay lần đầu là mất vĩnh viễn — không có API nào lấy lại.
// Vì vậy client phải chuyển tiếp tên lên server ở lần đầu, và server lưu ngay.
func (s *Service) SignInWithOIDC(ctx context.Context, p Provider, idToken, nonce, firstAuthName string) (string, User, error) {
	v, ok := s.verifiers[p]
	if !ok {
		return "", User{}, fmt.Errorf("%w: %q", ErrProviderNotConfigured, p)
	}

	id, err := v.Verify(ctx, idToken, nonce)
	if err != nil {
		return "", User{}, err
	}
	if firstAuthName != "" {
		id.Name = firstAuthName
	}

	user, err := s.resolveUser(ctx, id)
	if errors.Is(err, ErrIdentityTaken) || errors.Is(err, ErrEmailTaken) {
		// Hai request đăng nhập LẦN ĐẦU chạy song song (bấm nút hai lần): bên thua thấy
		// tài khoản vừa được bên kia tạo. Tra lại là ra đúng người.
		user, err = s.resolveUser(ctx, id)
	}
	if err != nil {
		return "", User{}, err
	}

	token, err := s.issueSession(ctx, user.ID)
	if err != nil {
		return "", User{}, err
	}
	// Đặt lại mật khẩu có thể vừa gỡ danh tính này (xem Repo.ResetPassword) sau lúc tra
	// ở trên; cùng lý do với issuePasswordSession.
	if owner, err := s.repo.UserByIdentity(ctx, id.Provider, id.Subject); err != nil || owner.ID != user.ID {
		_ = s.repo.DeleteSession(ctx, hashToken(token))
		if err == nil || errors.Is(err, ErrUserNotFound) {
			err = ErrLinkRequiresSignIn
		}
		return "", User{}, err
	}
	return token, user, nil
}

// Configured cho biết phương thức đăng nhập có dùng được trên máy chủ này không.
// UserByID trả hồ sơ cơ bản của một tài khoản. Dùng để hiển thị thành viên
// studio; không lộ bí mật đăng nhập.
func (s *Service) UserByID(ctx context.Context, id string) (User, error) {
	return s.repo.UserByID(ctx, id)
}

func (s *Service) Configured(p Provider) bool {
	_, ok := s.verifiers[p]
	return ok
}

// LinkOIDC gắn danh tính Apple/Google vào tài khoản ĐANG ĐĂNG NHẬP.
//
// Đây là lối ra của ErrLinkRequiresSignIn. Khác với tự động ghép, ở đây không cần
// so email: người gọi đã chứng minh họ sở hữu cả hai phía — phiên đăng nhập và ID
// token — nên email có khác nhau hay chưa xác minh cũng không quan trọng.
func (s *Service) LinkOIDC(ctx context.Context, userID string, p Provider, idToken, nonce string) error {
	v, ok := s.verifiers[p]
	if !ok {
		return fmt.Errorf("%w: %q", ErrProviderNotConfigured, p)
	}
	id, err := v.Verify(ctx, idToken, nonce)
	if err != nil {
		return err
	}
	return s.repo.LinkIdentity(ctx, IdentityRecord{
		UserID: userID, Provider: id.Provider, Subject: id.Subject, Email: id.Email,
	})
}

// resolveUser tìm hoặc tạo người dùng cho một danh tính đã xác minh.
//
// Quy tắc ghép tài khoản ở đây là quyết định bảo mật quan trọng nhất của package,
// nên nó được viết tường minh thay vì "tìm theo email rồi gắn vào".
//
// Kịch bản tấn công mà quy tắc này chặn: kẻ tấn công đăng ký tài khoản mật khẩu
// bằng email của nạn nhân (chưa xác minh). Sau đó nạn nhân đăng nhập bằng Google
// với chính email đó. Nếu tự động ghép, kẻ tấn công đang giữ mật khẩu của một tài
// khoản mà nạn nhân vừa mang dữ liệu thật vào.
//
// Vì vậy chỉ tự động ghép khi CẢ HAI phía đều có email đã xác minh. Trường hợp
// còn lại trả về ErrLinkRequiresSignIn để client yêu cầu người dùng đăng nhập
// bằng phương thức cũ rồi liên kết một cách tường minh.
func (s *Service) resolveUser(ctx context.Context, id Identity) (User, error) {
	// Khoá tra cứu là (provider, sub) — KHÔNG phải email. Email đổi được; sub thì không.
	user, err := s.repo.UserByIdentity(ctx, id.Provider, id.Subject)
	if err == nil {
		return user, nil
	}
	if !errors.Is(err, ErrUserNotFound) {
		return User{}, err
	}

	if id.Email != "" {
		existing, err := s.repo.UserByEmail(ctx, id.Email)
		switch {
		case err == nil:
			if !id.EmailVerified || !existing.EmailVerified {
				return User{}, ErrLinkRequiresSignIn
			}
			// Đường Apple/Google không hỏi mã TOTP, nên tự ghép ở đây là để ai đọc được
			// hộp thư (đủ để lập một tài khoản Google bằng email đó) đi vòng qua lớp thứ
			// hai. Chủ tài khoản vẫn liên kết được từ trong Cài đặt.
			rec, err := s.repo.TOTP(ctx, existing.ID)
			if err != nil && !errors.Is(err, ErrTOTPNotFound) {
				return User{}, err
			}
			if rec.Confirmed {
				return User{}, ErrLinkRequiresSignIn
			}
			if err := s.repo.LinkIdentity(ctx, IdentityRecord{
				UserID: existing.ID, Provider: id.Provider, Subject: id.Subject, Email: id.Email,
			}); err != nil {
				return User{}, err
			}
			return existing, nil
		case !errors.Is(err, ErrUserNotFound):
			return User{}, err
		}
	}

	created, err := s.repo.CreateUser(ctx, id.Email, id.Name, id.EmailVerified)
	if err != nil {
		return User{}, err
	}
	if err := s.repo.LinkIdentity(ctx, IdentityRecord{
		UserID: created.ID, Provider: id.Provider, Subject: id.Subject, Email: id.Email,
	}); err != nil {
		return User{}, err
	}
	return created, nil
}

// minPasswordLength 12 ký tự.
//
// Cố ý không áp luật "phải có hoa, số, ký tự đặc biệt": các luật đó đẩy người dùng
// tới những mật khẩu ngắn và dễ đoán kiểu "Password1!", trong khi độ dài mới là
// yếu tố quyết định thực sự. Đây cũng là khuyến nghị hiện hành của NIST.
const minPasswordLength = 12

func checkNewPassword(password string) error {
	if len([]rune(password)) < minPasswordLength {
		return fmt.Errorf("%w: cần ít nhất %d ký tự", ErrWeakPassword, minPasswordLength)
	}
	// bcrypt không nhận quá 72 byte. Chặn ở đây để người dùng thấy lý do thay vì một
	// lỗi máy chủ; tự cắt bớt thì phần đuôi mật khẩu trở nên vô nghĩa mà họ không biết.
	if len(password) > 72 {
		return ErrPasswordTooLong
	}
	return nil
}

// clientIP là địa chỉ người gọi, dùng để giới hạn tốc độ; xem ratelimit.go.
func (s *Service) SignUpWithPassword(ctx context.Context, email, password, name, clientIP string) (string, User, error) {
	email = normalizeEmail(email)
	if email == "" || !strings.Contains(email, "@") {
		return "", User{}, ErrInvalidEmail
	}
	if err := checkNewPassword(password); err != nil {
		return "", User{}, err
	}

	attempt, err := s.limits.take(signUpLimits(clientIP))
	if err != nil {
		return "", User{}, err
	}

	if _, err := s.repo.UserByEmail(ctx, email); err == nil {
		return "", User{}, ErrEmailTaken
	} else if !errors.Is(err, ErrUserNotFound) {
		return "", User{}, err
	}

	hash, err := s.hashes.generate(ctx, password)
	if err != nil {
		attempt.refund()
		return "", User{}, err
	}

	// emailVerified = false: chưa gửi email xác minh. Điều này CÓ HỆ QUẢ — tài
	// khoản mật khẩu chưa xác minh sẽ không được tự động ghép với Apple/Google.
	// Đó là chủ ý, xem resolveUser.
	user, err := s.repo.CreateUser(ctx, email, name, false)
	if err != nil {
		return "", User{}, err
	}
	if err := s.repo.SetPasswordHash(ctx, user.ID, hash); err != nil {
		return "", User{}, err
	}
	if err := s.repo.LinkIdentity(ctx, IdentityRecord{
		UserID: user.ID, Provider: ProviderPassword, Subject: email, Email: email,
	}); err != nil {
		return "", User{}, err
	}

	token, err := s.issueSession(ctx, user.ID)
	if err != nil {
		return "", User{}, err
	}
	s.rememberClient(ctx, email, clientIP)
	return token, user, nil
}

// SignInResult là kết quả một lượt đăng nhập mật khẩu: hoặc có token phiên, hoặc
// phải xác thực thêm một yếu tố (MFA khác nil).
type SignInResult struct {
	Token string
	User  User
	MFA   *MFAChallenge
}

// MFAChallenge là phiếu ngắn hạn cấp sau khi mật khẩu đúng, để đổi lấy phiên sau
// khi nộp mã TOTP hoặc mã dự phòng.
type MFAChallenge struct {
	Ticket  string
	Methods []string
}

// SignIn kiểm tra mật khẩu rồi quyết định có cấp phiên hay không.
//
// Trả cùng một chuỗi kết quả cho email có thật và email chưa đăng ký, kể cả khi
// bị giới hạn tốc độ: bộ đếm tính theo email người gọi GÕ VÀO, trước khi tra xem
// nó có tồn tại không. Tài khoản bật TOTP chỉ bị lộ khi mật khẩu đã đúng.
func (s *Service) SignIn(ctx context.Context, email, password, clientIP string) (SignInResult, error) {
	email = normalizeEmail(email)

	attempt, err := s.admitSignIn(ctx, email, clientIP)
	if err != nil {
		return SignInResult{}, err
	}
	user, hash, err := s.checkPassword(ctx, email, password)
	if errors.Is(err, ErrWrongCredentials) {
		return SignInResult{}, err
	}
	// Đúng mật khẩu, hoặc máy chủ chưa kịp kiểm tra: không phải một lượt đoán sai.
	attempt.refund()
	if err != nil {
		return SignInResult{}, err
	}

	rec, terr := s.repo.TOTP(ctx, user.ID)
	if terr == nil && rec.Confirmed {
		ticket, err := s.newChallenge(ctx, user.ID)
		if err != nil {
			return SignInResult{}, err
		}
		// Phiếu tạo sau khi mật khẩu cũ bị thu hồi thì không được sống.
		if err := s.passwordUnchanged(ctx, user.ID, hash); err != nil {
			_, _ = s.repo.ConsumeSignInChallenge(ctx, hashToken(ticket), s.now())
			return SignInResult{}, err
		}
		return SignInResult{User: user, MFA: &MFAChallenge{
			Ticket: ticket, Methods: []string{"totp", "backup_code"},
		}}, nil
	}
	if terr != nil && !errors.Is(terr, ErrTOTPNotFound) {
		// Có bản ghi TOTP nhưng không giải mã được (mất khoá): từ chối chứ không
		// bỏ qua lớp thứ hai.
		return SignInResult{}, terr
	}

	token, err := s.issuePasswordSession(ctx, user.ID, hash)
	if err != nil {
		return SignInResult{}, err
	}
	s.limits.forget(signInKeys(email, clientIP).pair)
	s.rememberClient(ctx, email, clientIP)
	return SignInResult{Token: token, User: user}, nil
}

// SignInWithPassword giữ lại chữ ký cũ cho tài khoản không bật TOTP. Tài khoản
// đã bật trả ErrMFARequired và KHÔNG có token; dùng SignIn để lấy phiếu MFA.
func (s *Service) SignInWithPassword(ctx context.Context, email, password, clientIP string) (string, User, error) {
	res, err := s.SignIn(ctx, email, password, clientIP)
	if err != nil {
		return "", User{}, err
	}
	if res.MFA != nil {
		return "", res.User, ErrMFARequired
	}
	return res.Token, res.User, nil
}

// noUserID không thuộc về ai. Xem checkPassword.
const noUserID = "00000000-0000-0000-0000-000000000000"

// checkPassword làm ĐÚNG những bước như nhau dù tài khoản có tồn tại hay không: hai
// lượt đọc rồi một lần bcrypt. Bỏ bớt bước nào ở nhánh "không tồn tại" thì kẻ tấn công
// dò được email nào đã đăng ký chỉ bằng cách đo thời gian phản hồi.
func (s *Service) checkPassword(ctx context.Context, email, password string) (User, []byte, error) {
	user, err := s.repo.UserByEmail(ctx, email)
	if errors.Is(err, ErrUserNotFound) {
		user = User{ID: noUserID}
	} else if err != nil {
		return User{}, nil, err
	}

	hash, err := s.repo.PasswordHash(ctx, user.ID)
	if err != nil && !errors.Is(err, ErrUserNotFound) {
		return User{}, nil, err
	}
	// Không có mật khẩu: email chưa đăng ký, hoặc tài khoản chỉ dùng Apple/Google. Cả hai
	// trả lỗi chung chung: nói "tài khoản này dùng Google" là tiết lộ thông tin.
	real := err == nil && len(hash) > 0
	if !real {
		hash = dummyHash
	}
	match, err := s.hashes.compare(ctx, hash, password)
	if err != nil {
		return User{}, nil, err
	}
	if !real || !match {
		return User{}, nil, ErrWrongCredentials
	}
	return user, hash, nil
}

// issueSession sinh token phiên dạng mờ (opaque).
//
// Chọn token mờ thay vì JWT tự ký: JWT không thu hồi được trước khi hết hạn, nên
// người dùng bấm "đăng xuất khỏi mọi thiết bị" sau khi mất máy sẽ không có tác
// dụng thật. Đánh đổi là mỗi request phải tra cơ sở dữ liệu — chấp nhận được ở
// quy mô này, và thêm cache sau vẫn dễ hơn là gỡ JWT ra.
//
// Chỉ HASH của token được lưu. Nếu cơ sở dữ liệu bị lộ, kẻ tấn công không mạo
// danh được phiên nào — đúng lý do người ta không lưu mật khẩu dạng thô.
func (s *Service) issueSession(ctx context.Context, userID string) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("sinh token phiên: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	h := hashToken(token)

	if err := s.repo.CreateSession(ctx, userID, h, s.now().Add(s.sessionTTL)); err != nil {
		return "", err
	}
	return token, nil
}

// issuePasswordSession cấp phiên cho người vừa chứng minh mật khẩu có hash là hash.
//
// So mật khẩu mất cả trăm mili giây, có khi vài giây lúc hàng đợi đông. Mật khẩu bị đổi
// trong lúc đó thì phiên này ra đời SAU khi mọi phiên đã bị thu hồi, và kẻ biết mật khẩu
// cũ vẫn ở trong. Tạo phiên rồi mới đọc lại: xem ResetPassword ở tầng lưu trữ, nơi giữ
// khoá trên dòng người dùng khiến không có thứ tự nào lọt qua.
func (s *Service) issuePasswordSession(ctx context.Context, userID string, hash []byte) (string, error) {
	token, err := s.issueSession(ctx, userID)
	if err != nil {
		return "", err
	}
	if err := s.passwordUnchanged(ctx, userID, hash); err != nil {
		_ = s.repo.DeleteSession(ctx, hashToken(token))
		return "", err
	}
	return token, nil
}

func (s *Service) passwordUnchanged(ctx context.Context, userID string, hash []byte) error {
	current, err := s.repo.PasswordHash(ctx, userID)
	if err != nil && !errors.Is(err, ErrUserNotFound) {
		return err
	}
	if !bytes.Equal(current, hash) {
		return ErrWrongCredentials
	}
	return nil
}

// Authenticate đổi token phiên lấy người dùng.
func (s *Service) Authenticate(ctx context.Context, token string) (User, error) {
	if token == "" {
		return User{}, ErrSessionInvalid
	}
	rec, err := s.repo.SessionByTokenHash(ctx, hashToken(token))
	if err != nil {
		return User{}, ErrSessionInvalid
	}
	if s.now().After(rec.ExpiresAt) {
		// Dọn luôn thay vì để rác tích lại.
		_ = s.repo.DeleteSession(ctx, hashToken(token))
		return User{}, ErrSessionInvalid
	}
	return s.repo.UserByID(ctx, rec.UserID)
}

func (s *Service) SignOut(ctx context.Context, token string) error {
	return s.repo.DeleteSession(ctx, hashToken(token))
}

// SignOutEverywhere phục vụ tình huống mất thiết bị. Đây chính là khả năng mà
// JWT tự ký không cho được.
func (s *Service) SignOutEverywhere(ctx context.Context, userID string) error {
	return s.repo.DeleteSessionsOfUser(ctx, userID)
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// EqualTokenHash so sánh trong thời gian hằng định. Tầng lưu trữ dùng khi phải
// duyệt tuyến tính; bản Postgres tra bằng chỉ mục nên không cần.
func EqualTokenHash(a, b []byte) bool {
	return subtle.ConstantTimeCompare(a, b) == 1
}

func normalizeEmail(e string) string {
	return strings.ToLower(strings.TrimSpace(e))
}
