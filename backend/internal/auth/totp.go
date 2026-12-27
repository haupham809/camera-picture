package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/hauph/camera/backend/internal/clientip"
)

// Xác thực hai lớp bằng TOTP (RFC 6238) cho tài khoản đăng nhập bằng mật khẩu.
//
// Vì sao chỉ gác đường mật khẩu: Apple/Google đã tự làm xác thực hai lớp ở phía
// họ, còn một chuỗi mật khẩu bị lộ (dùng lại ở nơi khác, bị lừa nhập) là vào được
// ngay nếu không có yếu tố thứ hai.

const (
	totpPeriodSeconds = 30
	totpPeriod        = totpPeriodSeconds * time.Second
	totpDigits        = 6
	// ±1 bước: đồng hồ điện thoại lệch vài giây là chuyện thường, lệch cả phút thì không.
	totpSkewSteps = 1
	// 160 bit theo RFC 4226 khuyến nghị cho HMAC-SHA1.
	totpSecretBytes = 20
	totpIssuer      = "hfoto"

	backupCodeCount = 10
	// 10 byte ngẫu nhiên = 80 bit = 16 ký tự base32. Đủ lớn để SHA-256 thuần
	// (không cần KDF chậm) chống nổi dò offline nếu cơ sở dữ liệu bị lộ.
	backupCodeBytes = 10
	backupCodeSalt  = 16

	// ChallengeTTL: đủ lâu để mở app xác thực và gõ mã, đủ ngắn để một phiếu bị
	// chặn không dùng lại được sau đó.
	ChallengeTTL = 5 * time.Minute
	// MaxChallengeAttempts: mỗi phiếu chỉ được thử 5 mã. Trần này cộng với giới
	// hạn tốc độ theo địa chỉ/tài khoản (ratelimit.go) nên dò 10^6 mã là vô vọng.
	MaxChallengeAttempts = 5
)

var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

var (
	ErrTOTPNotFound      = errors.New("chưa bật xác thực hai lớp")
	ErrTOTPNotConfigured = errors.New("chưa cấu hình khoá mã hoá cho xác thực hai lớp")
	ErrTOTPEnabled       = errors.New("xác thực hai lớp đã được bật")
	ErrTOTPNotEnabled    = errors.New("xác thực hai lớp chưa được bật")
	// ErrTOTPInvalidCode: mã sai, mã đã dùng, hoặc thao tác TOTP sai yếu tố. Cùng
	// một lỗi cho mọi trường hợp để client không phân biệt được chúng.
	ErrTOTPInvalidCode  = errors.New("mã xác thực không đúng")
	ErrTOTPInput        = errors.New("cần đúng một trong mã xác thực, mã dự phòng hoặc mật khẩu")
	ErrWrongPassword    = errors.New("mật khẩu hiện tại không đúng")
	ErrChallengeInvalid = errors.New("phiếu xác thực không hợp lệ")
	// ErrTOTPReplay: bước thời gian này đã được chấp nhận rồi (lỗi nội bộ giữa
	// các tầng lưu trữ; ra ngoài luôn thành ErrTOTPInvalidCode).
	ErrTOTPReplay = errors.New("mã đã được dùng")
)

// TOTPRecord là bản ghi TOTP của một người dùng, Secret đã được giải mã.
type TOTPRecord struct {
	Secret               string
	Confirmed            bool
	LastUsedStep         int64
	BackupCodesRemaining int
}

// BackupCodeHash là hash của một mã dự phòng; bản gốc không bao giờ được lưu.
type BackupCodeHash struct {
	Salt []byte
	Hash []byte
}

// BackupCode là một dòng còn dùng được trong cơ sở dữ liệu.
type BackupCode struct {
	ID   int64
	Salt []byte
	Hash []byte
}

// SignInChallenge là phiếu đăng nhập ngắn hạn sau khi mật khẩu đúng.
type SignInChallenge struct {
	UserID    string
	ExpiresAt time.Time
	Attempts  int
	CreatedAt time.Time
}

// TOTPStatus là trạng thái hiển thị ở phần bảo mật của ứng dụng.
type TOTPStatus struct {
	Enabled              bool
	Pending              bool
	BackupCodesRemaining int
}

// TOTPSetup là bí mật mới và liên kết otpauth:// để ứng dụng xác thực quét.
type TOTPSetup struct {
	Secret string
	URI    string
}

// TOTPDisableRequest là yếu tố thứ hai dùng để tắt TOTP (đúng một trường).
type TOTPDisableRequest struct {
	Code       string
	BackupCode string
	Password   string
}

// GenerateTOTPSecret sinh bí mật 160 bit dạng base32 không padding.
func GenerateTOTPSecret() (string, error) {
	raw := make([]byte, totpSecretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("sinh bí mật TOTP: %w", err)
	}
	return totpEncoding.EncodeToString(raw), nil
}

// TOTPURI dựng liên kết otpauth://totp/... theo Key Uri Format của Google
// Authenticator. Ứng dụng khác (1Password, Aegis, iOS) đều đọc định dạng này.
func TOTPURI(issuer, account, secret string) string {
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", strconv.Itoa(totpDigits))
	q.Set("period", strconv.Itoa(totpPeriodSeconds))
	return "otpauth://totp/" + label + "?" + q.Encode()
}

func decodeTOTPSecret(secret string) ([]byte, error) {
	clean := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	if clean == "" {
		return nil, errors.New("bí mật TOTP rỗng")
	}
	key, err := totpEncoding.DecodeString(clean)
	if err != nil {
		return nil, fmt.Errorf("bí mật TOTP không phải base32 hợp lệ: %w", err)
	}
	return key, nil
}

// hotpCode tính mã 6 chữ số cho một bộ đếm (RFC 4226, HMAC-SHA1).
func hotpCode(key []byte, counter uint64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", bin%1_000_000)
}

func isSixDigits(s string) bool {
	if len(s) != totpDigits {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// matchTOTP tìm bước thời gian khớp với code trong cửa sổ ±1 bước quanh now.
//
// Chỉ nhận bước LỚN HƠN lastUsedStep, quét từ bước nhỏ nhất lên. Chỉ nhận bước
// lớn hơn để một mã đã dùng không sống lại trong cùng bước (hoặc trong bước kề
// khi đồng hồ thiết bị chạy lệch). So sánh hằng thời gian để không lộ mã qua
// thời gian phản hồi.
func matchTOTP(key []byte, rawCode string, now time.Time, lastUsedStep int64) (int64, bool) {
	code := strings.TrimSpace(rawCode)
	if !isSixDigits(code) {
		return 0, false
	}
	current := now.Unix() / int64(totpPeriodSeconds)
	for off := -totpSkewSteps; off <= totpSkewSteps; off++ {
		step := current + int64(off)
		if step <= lastUsedStep {
			continue
		}
		want := hotpCode(key, uint64(step))
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

func normalizeBackupCode(code string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(code) {
		if unicode.IsSpace(r) || r == '-' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func formatBackupCode(normalized string) string {
	var b strings.Builder
	for i, r := range normalized {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// backupCodeDigest băm mã dự phòng với salt riêng của từng mã và userID.
//
// Mã dự phòng do máy sinh, 80 bit ngẫu nhiên — không phải mật khẩu người dùng tự
// đặt — nên không cần bcrypt chậm: dù có salt thì dò offline 2^80 vẫn bất khả
// thi. Salt riêng khiến hai mã trùng nhau (nếu có) ra hash khác nhau và chặn bảng
// tra sẵn; gắn userID khiến một dòng hash bị chép sang tài khoản khác thành vô dụng.
func backupCodeDigest(userID string, salt []byte, code string) []byte {
	h := sha256.New()
	h.Write(salt)
	h.Write([]byte{0})
	h.Write([]byte(userID))
	h.Write([]byte{0})
	h.Write([]byte(normalizeBackupCode(code)))
	return h.Sum(nil)
}

func generateBackupCodes(userID string) ([]string, []BackupCodeHash, error) {
	plain := make([]string, 0, backupCodeCount)
	hashes := make([]BackupCodeHash, 0, backupCodeCount)
	for range backupCodeCount {
		raw := make([]byte, backupCodeBytes)
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, fmt.Errorf("sinh mã dự phòng: %w", err)
		}
		code := formatBackupCode(totpEncoding.EncodeToString(raw))
		salt := make([]byte, backupCodeSalt)
		if _, err := rand.Read(salt); err != nil {
			return nil, nil, fmt.Errorf("sinh salt mã dự phòng: %w", err)
		}
		plain = append(plain, code)
		hashes = append(hashes, BackupCodeHash{Salt: salt, Hash: backupCodeDigest(userID, salt, code)})
	}
	return plain, hashes, nil
}

// --- Service ---

// TOTPStatus trả trạng thái TOTP của chính người dùng.
func (s *Service) TOTPStatus(ctx context.Context, userID string) (TOTPStatus, error) {
	if !s.repo.TOTPConfigured() {
		return TOTPStatus{}, ErrTOTPNotConfigured
	}
	rec, err := s.repo.TOTP(ctx, userID)
	if errors.Is(err, ErrTOTPNotFound) {
		return TOTPStatus{}, nil
	}
	if err != nil {
		return TOTPStatus{}, err
	}
	return TOTPStatus{
		Enabled:              rec.Confirmed,
		Pending:              !rec.Confirmed,
		BackupCodesRemaining: rec.BackupCodesRemaining,
	}, nil
}

// SetupTOTP sinh bí mật mới ở trạng thái chờ xác nhận, thay bí mật chờ cũ nếu có.
//
// Tài khoản có mật khẩu phải nhập lại mật khẩu hiện tại: một phiên bị chiếm
// (điện thoại bỏ quên) không đủ để kẻ khác gắn TOTP của mình vào và khoá chủ
// tài khoản ra ngoài. Tài khoản chỉ có Apple/Google không có mật khẩu để hỏi.
func (s *Service) SetupTOTP(ctx context.Context, userID, password, clientIP string) (TOTPSetup, error) {
	if !s.repo.TOTPConfigured() {
		return TOTPSetup{}, ErrTOTPNotConfigured
	}
	rec, err := s.repo.TOTP(ctx, userID)
	if err == nil && rec.Confirmed {
		return TOTPSetup{}, ErrTOTPEnabled
	}
	if err != nil && !errors.Is(err, ErrTOTPNotFound) {
		return TOTPSetup{}, err
	}

	user, err := s.repo.UserByID(ctx, userID)
	if err != nil {
		return TOTPSetup{}, err
	}
	hash, err := s.repo.PasswordHash(ctx, userID)
	if err != nil && !errors.Is(err, ErrUserNotFound) {
		return TOTPSetup{}, err
	}
	if len(hash) > 0 {
		attempt, err := s.setupAttempt(userID, clientIP)
		if err != nil {
			return TOTPSetup{}, err
		}
		match, err := s.hashes.compare(ctx, hash, password)
		if err != nil {
			return TOTPSetup{}, err
		}
		if !match {
			return TOTPSetup{}, ErrWrongPassword
		}
		attempt.refund()
	}

	secret, err := GenerateTOTPSecret()
	if err != nil {
		return TOTPSetup{}, err
	}
	if err := s.repo.SavePendingTOTP(ctx, userID, secret, s.now()); err != nil {
		if errors.Is(err, ErrTOTPEnabled) {
			return TOTPSetup{}, ErrTOTPEnabled
		}
		return TOTPSetup{}, err
	}
	account := user.Email
	if account == "" {
		account = user.ID
	}
	return TOTPSetup{Secret: secret, URI: TOTPURI(totpIssuer, account, secret)}, nil
}

// ConfirmTOTP bật TOTP sau khi người dùng chứng minh đã cài được bí mật, và trả
// 10 mã dự phòng — lần DUY NHẤT chúng xuất hiện dưới dạng đọc được.
func (s *Service) ConfirmTOTP(ctx context.Context, userID, code, clientIP string) ([]string, error) {
	if !s.repo.TOTPConfigured() {
		return nil, ErrTOTPNotConfigured
	}
	rec, err := s.repo.TOTP(ctx, userID)
	if errors.Is(err, ErrTOTPNotFound) {
		return nil, ErrTOTPNotEnabled
	}
	if err != nil {
		return nil, err
	}
	if rec.Confirmed {
		return nil, ErrTOTPEnabled
	}
	attempt, err := s.totpAttempt(ctx, userID, clientIP)
	if err != nil {
		return nil, err
	}
	key, err := decodeTOTPSecret(rec.Secret)
	if err != nil {
		return nil, err
	}
	step, ok := matchTOTP(key, code, s.now(), 0)
	if !ok {
		return nil, ErrTOTPInvalidCode
	}
	codes, hashes, err := generateBackupCodes(userID)
	if err != nil {
		return nil, err
	}
	if err := s.repo.ConfirmTOTP(ctx, userID, step, s.now(), hashes); err != nil {
		if errors.Is(err, ErrTOTPReplay) || errors.Is(err, ErrTOTPNotFound) {
			return nil, ErrTOTPInvalidCode
		}
		return nil, err
	}
	attempt.refund()
	return codes, nil
}

// DisableTOTP tắt TOTP sau khi xác nhận đúng một yếu tố, và xoá mọi mã dự phòng
// cùng các phiếu đăng nhập đang chờ. Bản ghi đang chờ (chưa xác nhận) chỉ cần xoá.
func (s *Service) DisableTOTP(ctx context.Context, userID string, req TOTPDisableRequest, clientIP string) error {
	if !s.repo.TOTPConfigured() {
		return ErrTOTPNotConfigured
	}
	rec, err := s.repo.TOTP(ctx, userID)
	if errors.Is(err, ErrTOTPNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !rec.Confirmed {
		return s.repo.DeleteTOTP(ctx, userID)
	}
	n := 0
	for _, v := range []string{req.Code, req.BackupCode, req.Password} {
		if strings.TrimSpace(v) != "" {
			n++
		}
	}
	if n != 1 {
		return ErrTOTPInput
	}
	attempt, err := s.totpAttempt(ctx, userID, clientIP)
	if err != nil {
		return err
	}
	switch {
	case strings.TrimSpace(req.Password) != "":
		ok, err := s.checkCurrentPassword(ctx, userID, req.Password)
		if err != nil {
			return err
		}
		if !ok {
			return ErrWrongPassword
		}
	case strings.TrimSpace(req.Code) != "":
		if err := s.verifyTOTPAndAdvance(ctx, rec, userID, req.Code); err != nil {
			return err
		}
	default:
		ok, err := s.consumeBackupCode(ctx, userID, req.BackupCode)
		if err != nil {
			return err
		}
		if !ok {
			return ErrTOTPInvalidCode
		}
	}
	attempt.refund()
	return s.repo.DeleteTOTP(ctx, userID)
}

// RegenerateBackupCodes thay toàn bộ mã dự phòng cũ bằng 10 mã mới.
func (s *Service) RegenerateBackupCodes(ctx context.Context, userID, code, clientIP string) ([]string, error) {
	if !s.repo.TOTPConfigured() {
		return nil, ErrTOTPNotConfigured
	}
	rec, err := s.repo.TOTP(ctx, userID)
	if errors.Is(err, ErrTOTPNotFound) {
		return nil, ErrTOTPNotEnabled
	}
	if err != nil {
		return nil, err
	}
	if !rec.Confirmed {
		return nil, ErrTOTPNotEnabled
	}
	attempt, err := s.totpAttempt(ctx, userID, clientIP)
	if err != nil {
		return nil, err
	}
	if err := s.verifyTOTPAndAdvance(ctx, rec, userID, code); err != nil {
		return nil, err
	}
	codes, hashes, err := generateBackupCodes(userID)
	if err != nil {
		return nil, err
	}
	if err := s.repo.ReplaceBackupCodes(ctx, userID, hashes, s.now()); err != nil {
		return nil, err
	}
	attempt.refund()
	return codes, nil
}

// SignInWithTOTP đổi phiếu MFA + mã TOTP (hoặc mã dự phòng) lấy phiên đăng nhập.
//
// Mọi thất bại — mã sai, mã đã dùng, phiếu lạ, phiếu hết hạn, phiếu đã dùng, phiếu
// hết lượt — trả cùng ErrChallengeInvalid/ErrTOTPInvalidCode để HTTP trả cùng một
// câu, không cho kẻ tấn công dò xem phiếu nào từng hợp lệ.
func (s *Service) SignInWithTOTP(ctx context.Context, ticket, code, backupCode, clientIP string) (string, User, error) {
	ticket = strings.TrimSpace(ticket)
	code = strings.TrimSpace(code)
	backupCode = strings.TrimSpace(backupCode)
	if ticket == "" {
		return "", User{}, ErrChallengeInvalid
	}
	if (code == "") == (backupCode == "") {
		return "", User{}, ErrTOTPInput
	}
	ticketHash := hashToken(ticket)

	ch, err := s.repo.SignInChallenge(ctx, ticketHash)
	if errors.Is(err, ErrChallengeInvalid) {
		// Phiếu lạ vẫn tốn lượt của địa chỉ: không thì đây là chỗ rẻ nhất để dò.
		if _, lerr := s.limits.take([]limit{
			{key: keyOf("signin-client", clientip.Bucket(clientIP)), max: maxSignInFailuresClient},
		}); lerr != nil {
			return "", User{}, lerr
		}
		return "", User{}, ErrChallengeInvalid
	}
	if err != nil {
		return "", User{}, err
	}

	// Mọi lượt gửi mã đều tính vào CÙNG bộ đếm với lượt thử mật khẩu.
	attempt, err := s.totpAttempt(ctx, ch.UserID, clientIP)
	if err != nil {
		return "", User{}, err
	}

	if _, err := s.repo.ClaimSignInChallenge(ctx, ticketHash, s.now()); err != nil {
		if errors.Is(err, ErrChallengeInvalid) {
			return "", User{}, ErrChallengeInvalid
		}
		return "", User{}, err
	}

	rec, err := s.repo.TOTP(ctx, ch.UserID)
	if errors.Is(err, ErrTOTPNotFound) {
		return "", User{}, ErrTOTPInvalidCode
	}
	if err != nil {
		return "", User{}, err
	}
	if !rec.Confirmed {
		return "", User{}, ErrTOTPInvalidCode
	}

	if code != "" {
		if err := s.verifyTOTPAndAdvance(ctx, rec, ch.UserID, code); err != nil {
			return "", User{}, err
		}
	} else {
		ok, err := s.consumeBackupCode(ctx, ch.UserID, backupCode)
		if err != nil {
			return "", User{}, err
		}
		if !ok {
			return "", User{}, ErrTOTPInvalidCode
		}
	}

	pwHash, err := s.repo.PasswordHash(ctx, ch.UserID)
	if err != nil && !errors.Is(err, ErrUserNotFound) {
		return "", User{}, err
	}
	// Yếu tố đúng, nhưng phiếu có thể vừa bị một request song song dùng mất, hoặc bị xoá
	// vì mật khẩu vừa đổi.
	consumed, err := s.repo.ConsumeSignInChallenge(ctx, ticketHash, s.now())
	if err != nil {
		return "", User{}, err
	}
	if !consumed {
		return "", User{}, ErrChallengeInvalid
	}

	user, err := s.repo.UserByID(ctx, ch.UserID)
	if err != nil {
		return "", User{}, err
	}
	token, err := s.issuePasswordSession(ctx, user.ID, pwHash)
	if errors.Is(err, ErrWrongCredentials) {
		return "", User{}, ErrChallengeInvalid
	}
	if err != nil {
		return "", User{}, err
	}
	attempt.refund()
	s.limits.forget(signInKeys(user.Email, clientIP).pair)
	s.rememberClient(ctx, user.Email, clientIP)
	return token, user, nil
}

func (s *Service) newChallenge(ctx context.Context, userID string) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("sinh phiếu xác thực: %w", err)
	}
	ticket := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now()
	if err := s.repo.CreateSignInChallenge(ctx, userID, hashToken(ticket), now.Add(ChallengeTTL), now); err != nil {
		return "", err
	}
	return ticket, nil
}

// verifyTOTPAndAdvance kiểm tra mã và đẩy mốc bước đã dùng lên nguyên tử. Mã ở
// bước đã chấp nhận (hoặc thua một request song song) bị coi là sai.
func (s *Service) verifyTOTPAndAdvance(ctx context.Context, rec TOTPRecord, userID, rawCode string) error {
	key, err := decodeTOTPSecret(rec.Secret)
	if err != nil {
		return err
	}
	step, ok := matchTOTP(key, rawCode, s.now(), rec.LastUsedStep)
	if !ok {
		return ErrTOTPInvalidCode
	}
	advanced, err := s.repo.AdvanceTOTPStep(ctx, userID, step, s.now())
	if err != nil {
		return err
	}
	if !advanced {
		return ErrTOTPInvalidCode
	}
	return nil
}

func (s *Service) consumeBackupCode(ctx context.Context, userID, raw string) (bool, error) {
	norm := normalizeBackupCode(raw)
	if norm == "" || len(norm) > 64 {
		return false, nil
	}
	codes, err := s.repo.BackupCodes(ctx, userID)
	if err != nil {
		return false, err
	}
	var matchID int64
	matched := false
	// Duyệt hết thay vì dừng ở mã khớp đầu tiên: thời gian phản hồi không lộ vị trí
	// của mã trong danh sách.
	for _, c := range codes {
		got := backupCodeDigest(userID, c.Salt, norm)
		if subtle.ConstantTimeCompare(got, c.Hash) == 1 && !matched {
			matched = true
			matchID = c.ID
		}
	}
	if !matched {
		return false, nil
	}
	// Gán used_at nguyên tử: hai request song song cùng một mã thì chỉ một thắng.
	return s.repo.ConsumeBackupCode(ctx, userID, matchID, s.now())
}

func (s *Service) checkCurrentPassword(ctx context.Context, userID, password string) (bool, error) {
	hash, err := s.repo.PasswordHash(ctx, userID)
	if errors.Is(err, ErrUserNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if len(hash) == 0 {
		return false, nil
	}
	return s.hashes.compare(ctx, hash, password)
}

// totpAttempt tính một lượt vào đúng các khoá giới hạn của đăng nhập mật khẩu, để
// kẻ có phiếu không có ngân sách đoán mã riêng rộng hơn ngân sách đoán mật khẩu.
func (s *Service) totpAttempt(ctx context.Context, userID, clientIP string) (attempt, error) {
	email := ""
	if u, err := s.repo.UserByID(ctx, userID); err == nil {
		email = u.Email
	}
	k := signInKeys(email, clientIP)
	return s.limits.take([]limit{
		{key: k.client, max: maxSignInFailuresClient},
		{key: k.pair, max: maxSignInFailuresPair},
		{key: k.account, max: maxSignInFailuresAccount},
	})
}

func (s *Service) setupAttempt(userID, clientIP string) (attempt, error) {
	return s.limits.take([]limit{
		{key: keyOf("totp-setup-user", userID), max: maxSignInFailuresPair},
		{key: keyOf("totp-setup-client", clientip.Bucket(clientIP)), max: maxSignInFailuresClient},
	})
}

// TOTPCode tính mã 6 chữ số của một bí mật base32 tại thời điểm t. Dùng cho
// kiểm thử và công cụ dòng lệnh; server không tự sinh mã khi xác thực.
func TOTPCode(secret string, t time.Time) (string, error) {
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		return "", err
	}
	return hotpCode(key, uint64(t.Unix()/int64(totpPeriodSeconds))), nil
}
