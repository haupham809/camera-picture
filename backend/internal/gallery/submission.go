package gallery

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
)

const (
	maxNoteRunes = 1000
	// maxSubmissionPhotos khớp CHECK của gallery_shares.selection_limit. Cũng là trần cho
	// link không đặt số ảnh: một bản chốt được đọc trọn vào bộ nhớ.
	maxSubmissionPhotos = 5000
	maxSubmitsClient    = 20

	codeSelectionLocked    = "selection_locked"
	codeSelectionChanged   = "selection_changed"
	codeSelectionOverLimit = "selection_over_limit"
)

var (
	ErrSelectionOff = errors.New("album này không nhận chốt ảnh")
	// ErrSelectionLocked: link đang có một bản chốt còn hiệu lực. Chốt lần hai và đổi
	// lượt yêu thích đều nhận lỗi này.
	ErrSelectionLocked = errors.New("danh sách ảnh đã chốt; muốn đổi hãy nhờ nhiếp ảnh gia mở lại")
	// ErrSelectionChanged: số ảnh khách vừa xác nhận khác số ảnh server sắp ghi.
	ErrSelectionChanged = errors.New("danh sách ảnh vừa thay đổi, hãy xem lại rồi chốt")
)

type overLimitError struct{ max, got int }

func (e overLimitError) Error() string {
	return fmt.Sprintf("chỉ được chốt tối đa %d ảnh, bạn đang chọn %d", e.max, e.got)
}

// Submission là một lần khách chốt danh sách: bản chụp, không đổi theo ảnh hay bộ lọc.
type Submission struct {
	ID          string
	Viewer      []byte
	Name        string
	Note        string
	SubmittedAt time.Time
	// ReopenedAt có giá trị khi nhiếp ảnh gia đã mở lại; bản chốt chỉ còn là lịch sử.
	ReopenedAt *time.Time
	// Count luôn có. Photos chỉ có khi đọc qua Repo.Submissions.
	Count  int
	Photos []SubmittedPhoto
}

type SubmittedPhoto struct {
	ImageID  string
	Filename string
}

// checkSelection là luật chung cho hai bản Repo, chạy sau khi đã khoá link.
func checkSelection(s Share, got, expect int) error {
	limit := maxSubmissionPhotos
	if s.SelectionLimit > 0 {
		limit = s.SelectionLimit
	}
	switch {
	case got > limit:
		return overLimitError{max: limit, got: got}
	case got != expect:
		return ErrSelectionChanged
	case got == 0:
		return fmt.Errorf("%w: bạn chưa chọn ảnh nào", ErrInvalid)
	}
	return nil
}

// selectionRequest: có mặt là bật chốt ảnh, vắng mặt là link như trước nay.
type selectionRequest struct {
	Limit *int `json:"limit"`
}

func (r *selectionRequest) clean() (enabled bool, limit int, err error) {
	if r == nil {
		return false, 0, nil
	}
	if r.Limit == nil {
		return true, 0, nil
	}
	if *r.Limit < 1 || *r.Limit > maxSubmissionPhotos {
		return false, 0, fmt.Errorf("%w: số ảnh được chọn phải trong khoảng 1..%d", ErrInvalid, maxSubmissionPhotos)
	}
	return true, *r.Limit, nil
}

func (s *service) submit(ctx context.Context, sh Share, viewer []byte, name, note string, expect int, clientIP string) error {
	name, err := cleanText("tên", name, maxAuthorRunes, false)
	if err != nil {
		return err
	}
	if name == "" {
		name = "Khách"
	}
	if note, err = cleanText("lời nhắn", note, maxNoteRunes, true); err != nil {
		return err
	}
	if err := s.limit(ctx, sh.ID, hitKey("sub", sh.ID, clientIP), maxSubmitsClient); err != nil {
		return err
	}
	return s.repo.Submit(ctx, sh, Submission{
		ID: ids.New(), Viewer: viewer, Name: name, Note: note, SubmittedAt: s.clock(),
	}, expect)
}

// ---- HTTP phía khách ----

func (h *Handler) submit(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.open(r)
	if err != nil {
		return err
	}
	if !sh.Selection {
		return ErrSelectionOff
	}
	viewer := viewerHash(r)
	if viewer == nil {
		return errNoViewer
	}
	var req struct {
		Name string `json:"name"`
		Note string `json:"note"`
		// Count là số ảnh khách vừa thấy lúc xác nhận.
		Count int `json:"count"`
	}
	if err := decode(w, r, &req); err != nil {
		return err
	}
	if err := h.svc.submit(r.Context(), sh, viewer, req.Name, req.Note, req.Count, h.d.ClientIP(r)); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type guestSubmission struct {
	Name        string    `json:"name"`
	SubmittedAt time.Time `json:"submittedAt"`
	Count       int       `json:"count"`
	// Shown là số ảnh trong bản chốt mà album còn hiện.
	Shown int  `json:"shown"`
	Mine  bool `json:"mine"`
}

// selectionInfo thêm phần chốt ảnh vào /info; link không bật thì /info giữ nguyên như cũ.
// Lời nhắn không có ở đây: nó viết cho nhiếp ảnh gia, còn link thì nhiều người mở.
func (h *Handler) selectionInfo(ctx context.Context, sh Share, viewer []byte, out map[string]any) error {
	if !sh.Selection {
		return nil
	}
	out["selection"] = toSelectionPayload(sh)
	sub, shown, err := h.d.Repo.OpenSubmission(ctx, sh)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	out["submission"] = guestSubmission{
		Name: sub.Name, SubmittedAt: sub.SubmittedAt, Count: sub.Count, Shown: shown,
		Mine: slices.Equal(sub.Viewer, viewer),
	}
	return nil
}

// ---- HTTP phía chủ album ----

type selectionPayload struct {
	Limit int `json:"limit,omitempty"`
}

func toSelectionPayload(s Share) *selectionPayload {
	if !s.Selection {
		return nil
	}
	return &selectionPayload{Limit: s.SelectionLimit}
}

// submissionSummary đi kèm danh sách link, để app biết có bản chốt mới mà không phải hỏi
// từng link.
type submissionSummary struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	SubmittedAt time.Time `json:"submittedAt"`
	Count       int       `json:"count"`
}

func toSubmissionSummary(s *Submission) *submissionSummary {
	if s == nil {
		return nil
	}
	return &submissionSummary{ID: s.ID, Name: s.Name, SubmittedAt: s.SubmittedAt, Count: s.Count}
}

type submittedPhotoPayload struct {
	ImageID  string `json:"imageId"`
	Filename string `json:"filename"`
}

type submissionPayload struct {
	ID          string                  `json:"id"`
	Name        string                  `json:"name"`
	Note        string                  `json:"note"`
	SubmittedAt time.Time               `json:"submittedAt"`
	ReopenedAt  *time.Time              `json:"reopenedAt,omitempty"`
	Photos      []submittedPhotoPayload `json:"photos"`
}

func (h *Handler) submissions(w http.ResponseWriter, r *http.Request, uid string) error {
	list, err := h.d.Repo.Submissions(r.Context(), uid, r.PathValue("shareID"))
	if err != nil {
		return err
	}
	out := make([]submissionPayload, 0, len(list))
	for _, s := range list {
		p := submissionPayload{ID: s.ID, Name: s.Name, Note: s.Note, SubmittedAt: s.SubmittedAt,
			ReopenedAt: s.ReopenedAt, Photos: make([]submittedPhotoPayload, 0, len(s.Photos))}
		for _, ph := range s.Photos {
			p.Photos = append(p.Photos, submittedPhotoPayload(ph))
		}
		out = append(out, p)
	}
	respond(w, http.StatusOK, map[string]any{"submissions": out})
	return nil
}

func (h *Handler) reopenSubmission(w http.ResponseWriter, r *http.Request, uid string) error {
	if err := h.d.Repo.ReopenSubmission(r.Context(), uid, r.PathValue("shareID"), r.PathValue("submissionID"), h.svc.clock()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
