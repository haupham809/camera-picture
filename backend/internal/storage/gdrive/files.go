package gdrive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/hauph/camera/backend/internal/storage"
)

// Open và PutFile cho CHÍNH SERVER đọc ghi file: dựng ảnh cho album, xuất ảnh, phân
// tích ảnh. Người gọi phải tự giới hạn số byte đọc và đặt hạn giờ qua ctx.

func (s *Store) Open(ctx context.Context, userID, fileID string) (io.ReadCloser, error) {
	token, err := s.accessToken(ctx, userID)
	if err != nil {
		return nil, err
	}
	resp, err := s.send(ctx, token, http.MethodGet, s.mediaURL(fileID), "", nil)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// PutFile ghi file và trả fileId.
//
// replace là file đã ghi cho cùng khoá ở lần trước, nếu có. Ghi đè lên nó thay vì tạo
// file mới: Drive cho phép trùng tên, nên xuất lại năm lần sẽ để lại năm file giống
// hệt nhau trong thư mục giao khách, và link người dùng đã gửi vẫn trỏ về bản cũ.
func (s *Store) PutFile(ctx context.Context, userID string, spec storage.UploadSpec, replace, contentType string, data []byte) (string, error) {
	if replace != "" {
		_, err := s.Confirm(ctx, userID, spec.Key, replace)
		switch {
		case err == nil:
			token, err := s.accessToken(ctx, userID)
			if err != nil {
				return "", err
			}
			return s.sendFile(ctx, token, http.MethodPatch,
				s.cfg.uploadURL()+"/"+url.PathEscape(replace)+"?uploadType=media", contentType, data)
		case errors.Is(err, storage.ErrObjectNotFound), errors.Is(err, storage.ErrKeyMismatch):
			// Người dùng đã xoá bản cũ: tạo file mới.
		default:
			return "", err
		}
	}
	spec.Size = int64(len(data))
	target, err := s.Upload(ctx, userID, spec)
	if err != nil {
		return "", err
	}
	// URI của phiên đã mang sẵn quyền, không gửi kèm token.
	return s.sendFile(ctx, "", target.Method, target.URL, contentType, data)
}

func (s *Store) sendFile(ctx context.Context, token, method, u, contentType string, data []byte) (string, error) {
	resp, err := s.send(ctx, token, method, u, contentType, data)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
		return "", fmt.Errorf("%w: đọc phản hồi tải lên: %v", ErrDriveAPI, err)
	}
	if out.ID == "" {
		return "", fmt.Errorf("%w: phản hồi tải lên thiếu id", ErrDriveAPI)
	}
	return out.ID, nil
}

// send trả phản hồi 2xx; người gọi phải đóng Body.
func (s *Store) send(ctx context.Context, token, method, u, contentType string, data []byte) (*http.Response, error) {
	var body io.Reader
	if data != nil {
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		// Bỏ lớp url.Error: nó in cả URL, mà URI của phiên tải lên là quyền ghi thật và
		// lỗi này đi vào log.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("%w: %w", ErrDriveAPI, err)
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, s.apiError(resp, token)
	}
	return resp, nil
}

func (s *Store) mediaURL(fileID string) string {
	return s.cfg.apiBase() + "/files/" + url.PathEscape(fileID) + "?alt=media"
}
