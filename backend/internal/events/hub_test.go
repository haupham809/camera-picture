package events_test

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/hauph/camera/backend/internal/events"
)

func subscribe(t *testing.T, h *events.Hub, user, session string) *events.Sub {
	t.Helper()
	s, err := h.Subscribe(user, session)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func closed(s *events.Sub) bool {
	select {
	case <-s.Done():
		return true
	default:
		return false
	}
}

func TestSlowSubscriberGetsMergedHints(t *testing.T) {
	h := events.NewHub()
	s, other := subscribe(t, h, "u", "s1"), subscribe(t, h, "u", "s2")
	for i := range 10_000 {
		h.Publish(events.Event{Kind: events.KindRevision, SessionID: "s1", Revision: int64(i)})
		h.Publish(events.Event{Kind: events.KindFeedback, SessionID: "s1", ShareID: "x"})
	}
	// Tới sau nhưng cũ hơn: hai server commit gần nhau thì thứ tự không bảo đảm.
	h.Publish(events.Event{Kind: events.KindRevision, SessionID: "s1", Revision: 3})
	h.Publish(events.Event{Kind: events.KindJob, SessionID: "s1"})

	<-s.Wake()
	if p := s.Take(); p.Revision != 9999 || len(p.Shares) != 1 || !p.Job || p.Resync {
		t.Errorf("gộp sai: %+v", p)
	}
	select {
	case <-s.Wake():
		t.Error("đã lấy hết mà vẫn còn tín hiệu")
	case <-other.Wake():
		t.Error("lời nhắc của buổi này lọt sang buổi khác")
	default:
	}
}

func TestTooManySharesBecomeResync(t *testing.T) {
	h := events.NewHub()
	s := subscribe(t, h, "u", "s")
	for i := range 1000 {
		h.Publish(events.Event{Kind: events.KindFeedback, SessionID: "s", ShareID: fmt.Sprint(i)})
	}
	if p := s.Take(); len(p.Shares) > 32 || !p.Resync {
		t.Errorf("phải có trần và báo resync: %d link, resync=%v", len(p.Shares), p.Resync)
	}
}

func TestPerUserLimitDropsOldest(t *testing.T) {
	h := events.NewHub()
	stranger := subscribe(t, h, "khac", "s")
	var mine []*events.Sub
	for range events.MaxPerUser + 1 {
		mine = append(mine, subscribe(t, h, "u", "s"))
	}
	if !closed(mine[0]) || !mine[0].Evicted() {
		t.Error("kết nối cũ nhất phải bị ngắt")
	}
	for _, s := range append(mine[1:], stranger) {
		if closed(s) {
			t.Error("chỉ được ngắt đúng một kết nối, của đúng người đó")
		}
	}
	// Trả chỗ thì mở thêm được mà không ngắt ai.
	mine[1].Close()
	mine[1].Close()
	subscribe(t, h, "u", "s")
	if closed(mine[2]) {
		t.Error("đã trả chỗ mà vẫn ngắt kết nối khác")
	}
}

func TestHubClose(t *testing.T) {
	h := events.NewHub()
	s := subscribe(t, h, "u", "s")
	h.Close()
	if !closed(s) || s.Evicted() {
		t.Error("tắt server phải ngắt kết nối, và không phải vì quá số lượng")
	}
	if _, err := h.Subscribe("u", "s"); !errors.Is(err, events.ErrClosed) {
		t.Errorf("Subscribe sau khi tắt: %v", err)
	}
	s.Close()
	h.Publish(events.Event{Kind: events.KindJob, SessionID: "s"})
}

func TestHubConcurrency(t *testing.T) {
	h := events.NewHub()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for range 200 {
				s, err := h.Subscribe(fmt.Sprint(i%2), "s")
				if err != nil {
					return
				}
				h.Publish(events.Event{Kind: events.KindRevision, SessionID: "s", Revision: 1})
				h.Resync()
				s.Take()
				s.Close()
			}
		})
	}
	wg.Wait()
	h.Close()
}
