package gdrive

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Revoker đọc refresh token NGAY và trả hàm thu hồi nó ở phía Google.
//
// Hai bước vì khi xoá tài khoản, token chỉ được thu hồi sau khi giao dịch xoá đã xong
// (xoá hỏng thì Drive vẫn phải còn liên kết), mà lúc đó bản của ta đã mất. Hàm trả về là
// nil khi người dùng chưa liên kết Drive.
//
// Chỉ gỡ quyền của app, KHÔNG xoá file nào. Google gỡ quyền theo cặp (người dùng Google,
// app): một tài khoản hfoto khác dùng chung Drive này cũng sẽ phải liên kết lại.
func (s *Store) Revoker(ctx context.Context, userID string) (func(context.Context) error, error) {
	token, err := s.tokens.RefreshToken(ctx, userID)
	if errors.Is(err, ErrNoRefreshToken) || (err == nil && token == "") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) error {
		s.forgetUser(userID)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.revokeURL(),
			strings.NewReader(url.Values{"token": {token}}.Encode()))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := s.http.Do(req)
		if err != nil {
			return fmt.Errorf("%w: thu hồi quyền: %v", ErrDriveAPI, err)
		}
		defer resp.Body.Close()
		// 400 invalid_token: người dùng đã tự gỡ quyền trước đó. Kết quả là như nhau.
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusBadRequest {
			return fmt.Errorf("%w: thu hồi quyền: HTTP %d", ErrDriveAPI, resp.StatusCode)
		}
		return nil
	}, nil
}

func (s *Store) forgetUser(userID string) {
	s.tokenMu.Lock()
	delete(s.cached, userID)
	s.tokenMu.Unlock()
	s.forgetFolders(userID)
	s.pathMu.Delete(userID)
}
