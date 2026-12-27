package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/clientip"
)

// Xác nhận lại danh tính trước một thao tác không lấy lại được.
//
// Phiên đăng nhập sống 90 ngày, nên cầm được token (điện thoại bỏ quên, bản sao lưu bị
// lộ) KHÔNG đủ để chứng minh là chủ tài khoản. Ở đây đòi đúng thứ mà token không cho:
// mật khẩu và yếu tố thứ hai, hoặc một ID token vừa được Apple/Google cấp.

// maxIDTokenAge: ID token sống tới một giờ (Google) hoặc hơn, đủ lâu để một bản cũ bị
// chặn được đem ra dùng lại. Chỉ nhận bản vừa cấp cho chính lần xác nhận này.
const maxIDTokenAge = 5 * time.Minute

var (
	// ErrReauthInput bọc lỗi thiếu trường. Nội dung hiển thị được.
	ErrReauthInput = errors.New("thiếu thông tin xác nhận")
	// ErrReauthIdentity: ID token hợp lệ nhưng không phải của người lập ra tài khoản này.
	ErrReauthIdentity = errors.New("không đúng tài khoản Apple/Google đã dùng để đăng ký")
)

// ReauthNeed cho biết phải xác nhận bằng gì.
type ReauthNeed struct {
	Password bool
	TOTP     bool
	// Provider có giá trị khi tài khoản không có mật khẩu.
	Provider Provider
}

// Reauth là thứ người dùng vừa nộp.
type Reauth struct {
	Password   string
	Code       string
	BackupCode string

	Provider Provider
	IDToken  string
	Nonce    string
}

// ReauthNeed trả cách xác nhận của tài khoản.
func (s *Service) ReauthNeed(ctx context.Context, userID string) (ReauthNeed, error) {
	need, _, _, err := s.reauthNeed(ctx, userID)
	return need, err
}

func (s *Service) reauthNeed(ctx context.Context, userID string) (need ReauthNeed, hash []byte, rec TOTPRecord, err error) {
	hash, err = s.repo.PasswordHash(ctx, userID)
	if err != nil && !errors.Is(err, ErrUserNotFound) {
		return need, nil, rec, err
	}
	if len(hash) > 0 {
		need.Password = true
		// Có bản ghi mà không đọc được (mất khoá mã hoá) thì từ chối, như lúc đăng nhập.
		rec, err = s.repo.TOTP(ctx, userID)
		if err != nil && !errors.Is(err, ErrTOTPNotFound) {
			return need, nil, rec, err
		}
		need.TOTP = err == nil && rec.Confirmed
		return need, hash, rec, nil
	}
	first, err := s.firstIdentity(ctx, userID)
	if err != nil {
		return need, nil, rec, err
	}
	need.Provider = first.Provider
	return need, nil, rec, nil
}

// firstIdentity là danh tính đã lập ra tài khoản.
//
// Chỉ nhận danh tính này chứ không nhận mọi danh tính đã liên kết: LinkOIDC chỉ cần
// phiên đăng nhập, nên kẻ cầm token gắn được tài khoản Google của CHÍNH HẮN vào rồi dùng
// nó để xác nhận.
func (s *Service) firstIdentity(ctx context.Context, userID string) (IdentityRecord, error) {
	list, err := s.repo.IdentitiesOf(ctx, userID)
	if err != nil {
		return IdentityRecord{}, err
	}
	if len(list) == 0 {
		return IdentityRecord{}, ErrUserNotFound
	}
	first := list[0]
	for _, id := range list[1:] {
		if id.CreatedAt.Before(first.CreatedAt) {
			first = id
		}
	}
	return first, nil
}

// ConfirmIdentity trả nil khi người gọi vừa chứng minh lại được mình là chủ tài khoản.
//
// Lượt thử mật khẩu và mã tính chung bộ đếm với đăng nhập: cầm token không cho thêm một
// ngân sách đoán riêng.
func (s *Service) ConfirmIdentity(ctx context.Context, userID string, in Reauth, clientIP string) error {
	need, hash, rec, err := s.reauthNeed(ctx, userID)
	if err != nil {
		return err
	}
	if !need.Password {
		return s.confirmWithOIDC(ctx, userID, in, clientIP)
	}

	code, backup := strings.TrimSpace(in.Code), strings.TrimSpace(in.BackupCode)
	switch {
	case in.Password == "":
		return fmt.Errorf("%w: hãy nhập mật khẩu hiện tại", ErrReauthInput)
	case need.TOTP && (code == "") == (backup == ""):
		return fmt.Errorf("%w: cần đúng một trong mã xác thực hoặc mã dự phòng", ErrReauthInput)
	}
	user, err := s.repo.UserByID(ctx, userID)
	if err != nil {
		return err
	}
	attempt, err := s.admitSignIn(ctx, user.Email, clientIP)
	if err != nil {
		return err
	}
	match, err := s.hashes.compare(ctx, hash, in.Password)
	if err != nil {
		attempt.refund() // chưa kiểm tra được, không phải một lượt đoán sai
		return err
	}
	if !match {
		return ErrWrongPassword
	}
	if need.TOTP {
		if code != "" {
			err = s.verifyTOTPAndAdvance(ctx, rec, userID, code)
		} else {
			var ok bool
			if ok, err = s.consumeBackupCode(ctx, userID, backup); err == nil && !ok {
				err = ErrTOTPInvalidCode
			}
		}
		if err != nil {
			return err
		}
	}
	attempt.refund()
	return nil
}

func (s *Service) confirmWithOIDC(ctx context.Context, userID string, in Reauth, clientIP string) error {
	first, err := s.firstIdentity(ctx, userID)
	if err != nil {
		return err
	}
	if in.IDToken == "" || in.Nonce == "" {
		return fmt.Errorf("%w: cần đăng nhập lại bằng Apple hoặc Google", ErrReauthInput)
	}
	if in.Provider != first.Provider {
		return ErrReauthIdentity
	}
	v, ok := s.verifiers[first.Provider]
	if !ok {
		return fmt.Errorf("%w: %q", ErrProviderNotConfigured, first.Provider)
	}
	attempt, err := s.limits.take([]limit{
		{key: keyOf("reauth-user", userID), max: maxSignInFailuresPair},
		{key: keyOf("reauth-client", clientip.Bucket(clientIP)), max: maxSignInFailuresClient},
	})
	if err != nil {
		return err
	}
	id, err := v.Verify(ctx, in.IDToken, in.Nonce)
	if err != nil {
		return err
	}
	if id.IssuedAt.IsZero() || s.now().Sub(id.IssuedAt) > maxIDTokenAge {
		return ErrTokenExpired
	}
	if id.Subject != first.Subject {
		return ErrReauthIdentity
	}
	attempt.refund()
	return nil
}
