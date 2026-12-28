package gallery

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"
)

const (
	// Một lô lớn hơn thế là dấu hiệu gửi dồn chứ không phải một người xem.
	maxInsightEventsPerRequest = 20
	// Cắt một lượt xem dài bất thường: tab quên mở hay đồng hồ máy sai không được
	// thổi phồng tổng thời gian. Trang khách cũng tự cắt ở cùng mức.
	maxInsightDwellEventMs = 120_000
	// Trần cộng dồn của một ảnh trong một link.
	insightMaxOpens   = 1_000_000
	insightMaxReopen  = 1_000_000
	insightMaxDwellMs = int64(30 * 24 * time.Hour / time.Millisecond)
	// Hạn tốc độ theo link: đủ rộng cho một buổi duyệt ảnh thật, đủ chặt để một
	// script không bơm hàng nghìn lô trong vài phút.
	maxInsightBatchesShare = 300
	// Quá thời gian này không có nhịp thì khách coi như đã rời đi.
	presenceTTL = 45 * time.Second
	// Trần số người đang xem giữ trong bộ nhớ cho một link, để một script bịa hàng
	// trăm nghìn mã khách không làm phình RAM.
	maxPresenceViewersPerShare = 2000
)

func insightCaps() InsightCaps {
	return InsightCaps{MaxOpens: insightMaxOpens, MaxReopen: insightMaxReopen, MaxDwellMs: insightMaxDwellMs}
}

// recordInsights chuẩn hoá một lô sự kiện rồi cộng dồn vào kho. Sự kiện của ảnh đã
// bị loại/xoá/không còn lọt bộ lọc không phải lỗi của trang khách: tầng lưu bỏ qua.
func (s *service) recordInsights(ctx context.Context, sh Share, in []InsightEvent) error {
	if len(in) == 0 || len(in) > maxInsightEventsPerRequest {
		return fmt.Errorf("%w: cần từ 1 đến %d sự kiện mỗi lượt", ErrInvalid, maxInsightEventsPerRequest)
	}
	events := make([]InsightEvent, 0, len(in))
	for _, ev := range in {
		if !validID(ev.ImageID) {
			return fmt.Errorf("%w: imageId không hợp lệ", ErrInvalid)
		}
		if ev.DwellMs < 0 {
			return fmt.Errorf("%w: dwellMs không được âm", ErrInvalid)
		}
		if ev.DwellMs > maxInsightDwellEventMs {
			ev.DwellMs = maxInsightDwellEventMs
		}
		events = append(events, ev)
	}
	if err := s.limit(ctx, sh.ID, "ins", maxInsightBatchesShare); err != nil {
		return err
	}
	return s.repo.AddInsights(ctx, sh, events, insightCaps(), s.clock())
}

// ---- khách đang xem (chỉ trong RAM) ----

type presenceEntry struct {
	imageID  string
	lastSeen time.Time
}

type presenceCount struct {
	ImageID string
	Count   int
}

type presenceSnapshot struct {
	Count  int
	Images []presenceCount
}

// presenceBoard giữ nhịp "đang xem" theo từng link. Cố ý không nằm trong Repo:
// đây là trạng thái sống của tiến trình, mất khi khởi động lại là đúng, và không
// bao giờ được ghi xuống cơ sở dữ liệu.
type presenceBoard struct {
	mu     sync.Mutex
	shares map[string]map[string]presenceEntry
}

func newPresenceBoard() *presenceBoard {
	return &presenceBoard{shares: map[string]map[string]presenceEntry{}}
}

// touch ghi nhận nhịp của một khách. Trả false khi link đã đầy người đang xem.
func (p *presenceBoard) touch(shareID, viewer, imageID string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	viewers := p.shares[shareID]
	if viewers == nil {
		viewers = map[string]presenceEntry{}
		p.shares[shareID] = viewers
	}
	p.prune(viewers, now)
	if len(viewers) == 0 {
		delete(p.shares, shareID)
		viewers = map[string]presenceEntry{}
		p.shares[shareID] = viewers
	}
	// Nhiều link đã thu hồi không bao giờ được nhịp lại; thỉnh thoảng dọn cả bảng
	// để các link đó không giữ mã khách trong RAM mãi.
	if len(p.shares) > 256 {
		for id, m := range p.shares {
			p.prune(m, now)
			if len(m) == 0 {
				delete(p.shares, id)
			}
		}
		if p.shares[shareID] == nil {
			viewers = map[string]presenceEntry{}
			p.shares[shareID] = viewers
		}
	}
	if _, ok := viewers[viewer]; !ok && len(viewers) >= maxPresenceViewersPerShare {
		return false
	}
	viewers[viewer] = presenceEntry{imageID: imageID, lastSeen: now}
	return true
}

// prune dọn người đã im quá TTL. Gọi khi đang giữ p.mu.
func (p *presenceBoard) prune(viewers map[string]presenceEntry, now time.Time) {
	for k, v := range viewers {
		if now.Sub(v.lastSeen) > presenceTTL {
			delete(viewers, k)
		}
	}
}

func (p *presenceBoard) snapshot(shareID string, now time.Time) presenceSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := presenceSnapshot{Images: []presenceCount{}}
	viewers := p.shares[shareID]
	if viewers == nil {
		return out
	}
	p.prune(viewers, now)
	if len(viewers) == 0 {
		delete(p.shares, shareID)
		return out
	}
	byImage := map[string]int{}
	for _, v := range viewers {
		out.Count++
		if v.imageID != "" {
			byImage[v.imageID]++
		}
	}
	for id, n := range byImage {
		out.Images = append(out.Images, presenceCount{ImageID: id, Count: n})
	}
	sort.Slice(out.Images, func(i, j int) bool {
		if out.Images[i].Count != out.Images[j].Count {
			return out.Images[i].Count > out.Images[j].Count
		}
		return out.Images[i].ImageID < out.Images[j].ImageID
	})
	return out
}

// validViewerID nhận mã ẩn danh do trang khách tự sinh cho một tab: không gắn với
// cookie người xem hay tài khoản nào, chỉ đủ để một khách gửi nhiều nhịp không bị
// đếm thành nhiều người.
func validViewerID(v string) bool {
	if len(v) < 8 || len(v) > 64 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

// ---- HTTP ----

func (h *Handler) recordInsights(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.open(r)
	if err != nil {
		return err
	}
	var req struct {
		Events []struct {
			ImageID string `json:"imageId"`
			Reopen  bool   `json:"reopen"`
			DwellMs int64  `json:"dwellMs"`
		} `json:"events"`
	}
	if err := decode(w, r, &req); err != nil {
		return err
	}
	events := make([]InsightEvent, 0, len(req.Events))
	for _, e := range req.Events {
		events = append(events, InsightEvent{ImageID: e.ImageID, Reopen: e.Reopen, DwellMs: e.DwellMs})
	}
	if err := h.svc.recordInsights(r.Context(), sh, events); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h *Handler) presencePing(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.open(r)
	if err != nil {
		return err
	}
	var req struct {
		Viewer  string `json:"viewer"`
		ImageID string `json:"imageId"`
	}
	if err := decode(w, r, &req); err != nil {
		return err
	}
	if !validViewerID(req.Viewer) {
		return fmt.Errorf("%w: viewer không hợp lệ", ErrInvalid)
	}
	if req.ImageID != "" {
		if !validID(req.ImageID) {
			return ErrNotFound
		}
		if _, err := h.d.Repo.Photo(r.Context(), sh, req.ImageID); err != nil {
			return err
		}
	}
	h.presence.touch(sh.ID, req.Viewer, req.ImageID, h.svc.clock())
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type insightPhotoPayload struct {
	ImageID  string `json:"imageId"`
	Filename string `json:"filename"`
	Opens    int    `json:"opens"`
	Reopen   int    `json:"reopen"`
	DwellMs  int64  `json:"dwellMs"`
}

type watchImagePayload struct {
	ImageID string `json:"imageId"`
	Count   int    `json:"count"`
}

func (h *Handler) ownerInsights(w http.ResponseWriter, r *http.Request, uid string) error {
	shareID := r.PathValue("shareID")
	rep, err := h.d.Repo.Insights(r.Context(), uid, shareID)
	if err != nil {
		return err
	}
	watch := h.presence.snapshot(shareID, h.svc.clock())
	photos := make([]insightPhotoPayload, 0, len(rep.Photos))
	var opens, reopen int
	var dwell int64
	for _, p := range rep.Photos {
		photos = append(photos, insightPhotoPayload{p.ImageID, p.Filename, p.Opens, p.Reopen, p.DwellMs})
		opens += p.Opens
		reopen += p.Reopen
		dwell += p.DwellMs
	}
	images := make([]watchImagePayload, 0, len(watch.Images))
	for _, x := range watch.Images {
		images = append(images, watchImagePayload{x.ImageID, x.Count})
	}
	respond(w, http.StatusOK, map[string]any{
		"shareId":      shareID,
		"totals":       map[string]any{"opens": opens, "reopen": reopen, "dwellMs": dwell},
		"photos":       photos,
		"hiddenImages": rep.Hidden,
		"watching":     map[string]any{"count": watch.Count, "images": images},
	})
	return nil
}
