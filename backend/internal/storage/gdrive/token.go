package gdrive

import (
	"context"
	"errors"
	"fmt"
	"time"

	"golang.org/x/oauth2"
)

const (
	// tokenMargin: bỏ token sớm hơn hạn thật, để nó không chết giữa một lượt tải.
	tokenMargin = 10 * time.Minute
	// deniedFor: Google đã từ chối refresh token thì hỏi lại ngay cũng vô ích, mà một
	// album trăm ảnh sẽ hỏi trăm lần.
	deniedFor = time.Minute
)

// cachedToken buộc vào đúng refresh token đã sinh ra nó: liên kết lại hay huỷ liên kết
// là bản nhớ này hết giá trị ngay, không cần ai báo.
type cachedToken struct {
	refresh string
	access  string // rỗng nghĩa là Google đã từ chối refresh token này
	until   time.Time
}

// accessToken lấy access token còn hạn, tự làm mới từ refresh token.
func (s *Store) accessToken(ctx context.Context, userID string) (string, error) {
	t, err := s.token(ctx, userID)
	return t.access, err
}

// token nhớ access token tới gần hết hạn. Không nhớ thì mỗi ô ảnh trong album là thêm
// một lượt gọi máy chủ OAuth của Google.
func (s *Store) token(ctx context.Context, userID string) (cachedToken, error) {
	rt, err := s.tokens.RefreshToken(ctx, userID)
	if err != nil {
		return cachedToken{}, err
	}
	if rt == "" {
		return cachedToken{}, ErrNoRefreshToken
	}

	s.tokenMu.Lock()
	t, ok := s.cached[userID]
	s.tokenMu.Unlock()
	if ok && t.refresh == rt && time.Now().Before(t.until) {
		if t.access == "" {
			return cachedToken{}, ErrNoRefreshToken
		}
		return t, nil
	}

	ctx = context.WithValue(ctx, oauth2.HTTPClient, s.http)
	tok, err := s.oauthConfig().TokenSource(ctx, &oauth2.Token{RefreshToken: rt}).Token()
	if err != nil {
		// Chỉ invalid_grant mới là người dùng đã thu hồi quyền. Mạng chập chờn mà cũng
		// báo "liên kết lại" thì họ làm một việc không giúp gì, và việc xuất ảnh hỏng hẳn
		// thay vì được thử lại.
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.ErrorCode == "invalid_grant" {
			s.remember(userID, cachedToken{refresh: rt, until: time.Now().Add(deniedFor)})
			return cachedToken{}, fmt.Errorf("%w: %v", ErrNoRefreshToken, err)
		}
		return cachedToken{}, fmt.Errorf("%w: làm mới token: %w", ErrDriveAPI, err)
	}
	t = cachedToken{refresh: rt, access: tok.AccessToken, until: tok.Expiry.Add(-tokenMargin)}
	s.remember(userID, t)
	return t, nil
}

func (s *Store) remember(userID string, t cachedToken) {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	s.cached[userID] = t
}

// forgetAccess bỏ token mà Google vừa từ chối, để lần gọi sau xin token mới.
func (s *Store) forgetAccess(access string) {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	for u, t := range s.cached {
		if access != "" && t.access == access {
			delete(s.cached, u)
		}
	}
}
