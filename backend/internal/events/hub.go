// Package events báo cho app đang mở một buổi chụp rằng có thứ vừa đổi, để nó kéo về
// ngay thay vì đợi lượt hỏi định kỳ.
//
// Chỉ có LỜI NHẮC, không bao giờ có dữ liệu: app luôn kéo qua các endpoint sẵn có.
// Nhờ vậy lời nhắc được phép mất, trùng, gộp hay tới sai thứ tự mà không làm sai gì,
// và mọi phép kiểm quyền vẫn nằm ở đúng một chỗ.
package events

import (
	"errors"
	"slices"
	"sync"
)

type Kind string

const (
	// KindRevision: buổi chụp có revision mới, kéo bằng GET /changes.
	KindRevision Kind = "revision"
	// KindFeedback: khách vừa chọn ảnh hoặc góp ý trong một link.
	KindFeedback Kind = "feedback"
	// KindJob: có việc xuất ảnh vừa kết thúc, xong hoặc hỏng.
	KindJob Kind = "job"
	// KindOrder: khách vừa gửi đơn ảnh trên một link album.
	KindOrder Kind = "order"
	// KindAccountDeleted: tài khoản vừa bị xoá, ngắt mọi kết nối của người đó.
	KindAccountDeleted Kind = "account_deleted"
)

type Event struct {
	Kind      Kind   `json:"kind"`
	SessionID string `json:"session"`
	Revision  int64  `json:"revision,omitempty"`
	ShareID   string `json:"share,omitempty"`
	// UserID chỉ có ở KindAccountDeleted; các loại khác thuộc về một buổi chụp.
	UserID string `json:"user,omitempty"`
}

// MaxPerUser là số kết nối một người giữ được trên MỘT tiến trình.
const MaxPerUser = 8

// maxShares chặn phần duy nhất của Pending có thể phình ra.
const maxShares = 32

var ErrClosed = errors.New("máy chủ đang tắt")

// Pending là mọi lời nhắc chưa gửi của một kết nối, đã gộp.
type Pending struct {
	Revision int64
	Shares   []string
	// Orders: link có đơn mới; tách khỏi Shares để app hiện thông báo đúng loại.
	Orders []string
	Job    bool
	// Resync: có thể đã lỡ lời nhắc, hãy kiểm tra lại mọi thứ.
	Resync bool
}

// Hub phát lời nhắc tới các kết nối của tiến trình này.
type Hub struct {
	mu       sync.Mutex
	sessions map[string]map[*Sub]struct{}
	users    map[string][]*Sub // cũ nhất trước
	studios  map[string]map[*Sub]struct{}
	closed   bool
}

func NewHub() *Hub {
	return &Hub{
		sessions: map[string]map[*Sub]struct{}{},
		users:    map[string][]*Sub{},
		studios:  map[string]map[*Sub]struct{}{},
	}
}

// Sub là một kết nối đang nghe một buổi chụp.
//
// Lời nhắc được GỘP vào một trạng thái cỡ cố định chứ không xếp hàng: client chậm chỉ
// nhận ít lời nhắc hơn, không giữ thêm bộ nhớ và không làm ai phải chờ.
type Sub struct {
	hub                   *Hub
	userID, studioOwnerID string
	sessionID             string

	wake chan struct{}
	done chan struct{}

	mu      sync.Mutex
	pending Pending
	evicted bool
}

// Subscribe nghe một buổi chụp. Người gọi phải tự kiểm quyền sở hữu TRƯỚC, và gọi Close.
//
// Vượt MaxPerUser thì kết nối CŨ NHẤT bị ngắt chứ không từ chối kết nối mới: điện thoại
// đổi từ Wi-Fi sang 4G để lại kết nối chết mà server chưa biết, và từ chối nghĩa là chính
// những kết nối chết đó khoá người dùng ở ngoài.
func (h *Hub) Subscribe(userID, sessionID string) (*Sub, error) {
	return h.SubscribeStudio(userID, userID, sessionID)
}

// SubscribeStudio như Subscribe nhưng ghi rõ chủ studio của buổi chụp. Kênh của
// thành viên phải bị cắt khi họ bị gỡ khỏi studio, và hạn mức kết nối vẫn tính
// theo NGƯỜI đang mở, không theo chủ studio.
func (h *Hub) SubscribeStudio(userID, studioOwnerID, sessionID string) (*Sub, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, ErrClosed
	}
	for len(h.users[userID]) >= MaxPerUser {
		h.drop(h.users[userID][0], true)
	}
	s := &Sub{
		hub: h, userID: userID, studioOwnerID: studioOwnerID, sessionID: sessionID,
		wake: make(chan struct{}, 1), done: make(chan struct{}),
	}
	if h.sessions[sessionID] == nil {
		h.sessions[sessionID] = map[*Sub]struct{}{}
	}
	h.sessions[sessionID][s] = struct{}{}
	if h.studios[studioOwnerID] == nil {
		h.studios[studioOwnerID] = map[*Sub]struct{}{}
	}
	h.studios[studioOwnerID][s] = struct{}{}
	h.users[userID] = append(h.users[userID], s)
	return s, nil
}

// drop gỡ s khỏi hub; gọi khi đang giữ h.mu. Gỡ lần hai là vô hại.
func (h *Hub) drop(s *Sub, evicted bool) {
	subs := h.sessions[s.sessionID]
	if _, ok := subs[s]; !ok {
		return
	}
	delete(subs, s)
	if len(subs) == 0 {
		delete(h.sessions, s.sessionID)
	}
	if studio := h.studios[s.studioOwnerID]; studio != nil {
		delete(studio, s)
		if len(studio) == 0 {
			delete(h.studios, s.studioOwnerID)
		}
	}
	rest := slices.DeleteFunc(h.users[s.userID], func(x *Sub) bool { return x == s })
	if len(rest) == 0 {
		delete(h.users, s.userID)
	} else {
		h.users[s.userID] = rest
	}
	s.mu.Lock()
	s.evicted = evicted
	s.mu.Unlock()
	close(s.done)
}

// Publish không bao giờ chặn, nên gọi được cả khi đang giữ khoá của store.
func (h *Hub) Publish(e Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e.Kind == KindAccountDeleted {
		// Bản sao: drop sửa chính slice đang nằm trong h.users.
		for _, s := range slices.Clone(h.users[e.UserID]) {
			h.drop(s, false)
		}
		// Studio của tài khoản bị xoá cũng biến mất, nên thành viên đang xem buổi
		// chụp của studio đó không còn gì để đọc.
		for _, s := range cloneSubs(h.studios[e.UserID]) {
			h.drop(s, false)
		}
		return
	}
	for s := range h.sessions[e.SessionID] {
		s.add(e)
	}
}

// RevokeMember cắt mọi kênh của userID đang mở trên buổi chụp của studioOwnerID.
// Gọi ngay khi gỡ thành viên: kênh đang mở phải tắt trước khi request trả về, lượt
// kiểm quyền định kỳ chỉ còn là lưới an toàn khi có nhiều tiến trình.
func (h *Hub) RevokeMember(studioOwnerID, userID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range cloneSubs(h.studios[studioOwnerID]) {
		if s.userID == userID {
			h.drop(s, false)
		}
	}
}

func cloneSubs(m map[*Sub]struct{}) []*Sub {
	out := make([]*Sub, 0, len(m))
	for s := range m {
		out = append(out, s)
	}
	return out
}

// Resync nhắc mọi kết nối kiểm tra lại từ đầu, sau một quãng có thể đã lỡ thông báo.
func (h *Hub) Resync() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, subs := range h.sessions {
		for s := range subs {
			s.merge(func(p *Pending) { p.Resync = true })
		}
	}
}

// Close ngắt mọi kết nối và từ chối kết nối mới. Thiếu nó thì http.Server.Shutdown đợi
// các kết nối sống lâu này cho tới hết hạn chờ.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for _, subs := range h.sessions {
		for s := range subs {
			h.drop(s, false)
		}
	}
}

func (s *Sub) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.hub.drop(s, false)
}

// Wake có tín hiệu khi có lời nhắc chờ Take.
func (s *Sub) Wake() <-chan struct{} { return s.wake }

// Done đóng khi kết nối phải kết thúc.
func (s *Sub) Done() <-chan struct{} { return s.done }

// Evicted cho biết kết nối bị ngắt vì người dùng mở quá nhiều.
func (s *Sub) Evicted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.evicted
}

// Take lấy và xoá mọi lời nhắc đang chờ.
func (s *Sub) Take() Pending {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pending
	s.pending = Pending{}
	return p
}

func (s *Sub) add(e Event) {
	s.merge(func(p *Pending) {
		switch e.Kind {
		case KindRevision:
			p.Revision = max(p.Revision, e.Revision)
		case KindJob:
			p.Job = true
		case KindFeedback:
			if slices.Contains(p.Shares, e.ShareID) {
				return
			}
			if len(p.Shares) >= maxShares {
				p.Resync = true
				return
			}
			p.Shares = append(p.Shares, e.ShareID)
		case KindOrder:
			if slices.Contains(p.Orders, e.ShareID) {
				return
			}
			if len(p.Orders) >= maxShares {
				p.Resync = true
				return
			}
			p.Orders = append(p.Orders, e.ShareID)
		}
	})
}

func (s *Sub) merge(fn func(*Pending)) {
	s.mu.Lock()
	fn(&s.pending)
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
