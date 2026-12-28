package memory

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

// SessionStats tổng hợp trong bộ nhớ theo đúng luật của bản Postgres. Cách đọc
// EXIF phải khớp từng trường hợp với câu SQL trong store/pg/stats.go — bộ test
// tuân thủ so sánh hai bản.
func (s *Store) SessionStats(_ context.Context, sessionID string) (protocol.SessionStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.sessions[sessionID]; !ok {
		return protocol.SessionStats{}, store.ErrNotFound
	}

	out := protocol.SessionStats{SessionID: sessionID}
	var hours [24]int
	var ratings [6]int
	lenses := map[string]int{}
	focals := map[string]int{}
	isos := map[string]int{}
	shutters := map[string]int{}

	for _, row := range s.images {
		if row.sessionID != sessionID || row.rec.Deleted {
			continue
		}
		out.Total++
		rating := 0
		if edit, ok := s.edits[row.rec.ID]; ok {
			rating = edit.Rating
			if edit.Flagged {
				out.Flagged++
			}
			if edit.Rejected {
				out.Rejected++
			}
		}
		if rating >= 0 && rating <= 5 {
			ratings[rating]++
		}
		hours[row.rec.CapturedAt.UTC().Hour()]++

		exif := row.rec.EXIF
		if len(exif) == 0 {
			out.Missing.NoEXIF++
		}
		if v, ok := statString(exif, "lens"); ok {
			lenses[v]++
		} else {
			out.Missing.Lens++
		}
		if v, ok := statString(exif, "focal"); ok {
			focals[v]++
		} else {
			out.Missing.Focal++
		}
		if v, ok := statISO(exif); ok {
			isos[v]++
		} else {
			out.Missing.ISO++
		}
		if v, ok := statString(exif, "shutter"); ok {
			shutters[v]++
		} else {
			out.Missing.Shutter++
		}
	}

	out.Kept = out.Total - out.Rejected
	if out.Total > 0 {
		out.KeepRate = float64(out.Kept) / float64(out.Total)
	}
	out.ByHour = make([]protocol.StatBucket, 24)
	for h := range hours {
		out.ByHour[h] = protocol.StatBucket{Value: fmt.Sprintf("%02d", h), Count: hours[h]}
	}
	out.ByRating = make([]protocol.StatBucket, 6)
	for r := range ratings {
		out.ByRating[r] = protocol.StatBucket{Value: strconv.Itoa(r), Count: ratings[r]}
	}
	out.ByLens = sortedStatBuckets(lenses)
	out.ByFocal = sortedStatBuckets(focals)
	out.ByISO = sortedStatBuckets(isos)
	out.ByShutter = sortedStatBuckets(shutters)
	return out, nil
}

// statString nhận chuỗi KHÁC RỖNG nguyên văn; không chuẩn hoá, không đoán từ số
// hay từ trường khác.
func statString(exif map[string]any, key string) (string, bool) {
	v, ok := exif[key].(string)
	if !ok || v == "" {
		return "", false
	}
	return v, true
}

// statISO chỉ nhận số nguyên dương trong phạm vi int32 (ISO thực tế còn thấp hơn
// nhiều); chuỗi "400", số 400.0, 400.5 hay 0 đều là thiếu, không tự sửa.
func statISO(exif map[string]any) (string, bool) {
	f, ok := exif["iso"].(float64)
	if !ok || f < 1 || f > 2147483647 || f != math.Trunc(f) {
		return "", false
	}
	return strconv.FormatInt(int64(f), 10), true
}

func sortedStatBuckets(m map[string]int) []protocol.StatBucket {
	out := make([]protocol.StatBucket, 0, len(m))
	for value, count := range m {
		out = append(out, protocol.StatBucket{Value: value, Count: count})
	}
	// Cùng thứ tự với SQL: count giảm dần, value tăng dần theo byte (COLLATE "C").
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Value < out[j].Value
	})
	return out
}
