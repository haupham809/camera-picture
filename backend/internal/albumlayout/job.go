package albumlayout

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Kind là cột jobs.kind của việc dàn trang album. Dùng chung bảng jobs với xuất ảnh.
const Kind = "album_layout"

// Status cùng tập giá trị với hàng đợi export.
type Status string

const (
	StatusQueued  Status = "queued"
	StatusRunning Status = "running"
	StatusDone    Status = "done"
	StatusFailed  Status = "failed"
)

// ErrNotFound dùng chung cho không tồn tại và của studio khác.
var ErrNotFound = errors.New("không tìm thấy")

// ErrForbidden: thành viên studio nhưng vai trò không đủ (viewer xin tạo).
var ErrForbidden = errors.New("không đủ quyền")

// ErrLostClaim: việc đã bị thu hồi hoặc giao cho worker khác.
var ErrLostClaim = errors.New("việc không còn thuộc về worker này")

const staleMessage = "dàn trang bị gián đoạn quá nhiều lần"

// Payload là ảnh chụp tham số và danh sách ảnh lúc bấm dàn trang.
type Payload struct {
	Config Config `json:"config"`
	Items  []Item `json:"items"`
}

// Result là kết quả ghi vào jobs.result khi xong.
type Result struct {
	StorageKey    string    `json:"storageKey"`
	ByteSize      int64     `json:"byteSize"`
	PageCount     int       `json:"pageCount"`
	PhysicalPages int       `json:"physicalPages"`
	PerPage       int       `json:"perPage"`
	Missing       []Missing `json:"missing,omitempty"`
	Warnings      []Warning `json:"warnings,omitempty"`
}

// Job là một việc dàn trang trong bảng jobs.
type Job struct {
	ID          string
	Kind        string
	Status      Status
	UserID      string
	SessionID   string
	SessionName string
	Payload     Payload
	Result      json.RawMessage
	Error       string
	Attempts    int
	CreatedAt   time.Time
}

// Repo là hàng đợi việc dàn trang; hai bản memory và pg dùng chung bộ ngữ nghĩa
// với export: claim có vé Attempts, retry, release, thu hồi việc bỏ rơi.
type Repo interface {
	Enqueue(ctx context.Context, job Job) (string, error)
	Get(ctx context.Context, userID, id string) (Job, error)
	Claim(ctx context.Context) (Job, bool, error)
	Heartbeat(ctx context.Context, j Job) error
	Complete(ctx context.Context, j Job, result json.RawMessage) error
	Fail(ctx context.Context, j Job, message string) error
	Retry(ctx context.Context, j Job, delay time.Duration) error
	Release(ctx context.Context, j Job) error
	RecoverStale(ctx context.Context, olderThan time.Duration, maxAttempts int) (int, error)
}
