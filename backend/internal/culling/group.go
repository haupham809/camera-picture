package culling

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

type Flag string

const (
	FlagBlurry       Flag = "blurry"
	FlagOverexposed  Flag = "overexposed"
	FlagUnderexposed Flag = "underexposed"
)

// Flags suy ra cờ từ số đo. Tính lúc đọc nên đổi ngưỡng có hiệu lực ngay.
func Flags(m Metrics) []Flag {
	out := []Flag{} // không nil: JSON phải là []
	if isBlurry(m) {
		out = append(out, FlagBlurry)
	}
	if m.ClippedHighlights >= overClipped || m.Mean >= overMean {
		out = append(out, FlagOverexposed)
	}
	if m.P95 <= underP95 || m.ClippedShadows >= underClipped {
		out = append(out, FlagUnderexposed)
	}
	return out
}

func isBlurry(m Metrics) bool {
	if m.HasDetail {
		return m.Sharpness < blurrySharpness
	}
	// Không đo được cạnh nào. Có thể vì mờ hẳn, vì khung hình vốn phẳng, hoặc vì
	// nhiễu lấn át chi tiết; chỉ trường hợp đầu mới được gọi là mờ.
	return m.StdDev >= flatStdDev && m.Noise*noiseSlope <= minEdgeSlope
}

// Shot là một ảnh đã phân tích, đầu vào của việc gom nhóm.
type Shot struct {
	ImageID    string
	CameraID   string // rỗng nghĩa là không biết
	CapturedAt time.Time
	Metrics    Metrics
}

type Group struct {
	ID          string   `json:"id"`
	ImageIDs    []string `json:"imageIds"`
	BestImageID string   `json:"bestImageId"`
	Reasons     []string `json:"reasons"`
}

// SortShots xếp theo giờ chụp, rồi theo id để kết quả luôn xác định.
func SortShots(shots []Shot) {
	slices.SortFunc(shots, func(a, b Shot) int {
		if c := a.CapturedAt.Compare(b.CapturedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ImageID, b.ImageID)
	})
}

// GroupShots gom các ảnh chụp liên tiếp hoặc gần trùng, và gợi ý tấm tốt nhất.
//
// Một ảnh chỉ vào nhóm khi giống MỌI thành viên, không phải chỉ giống tấm liền
// trước. Nối theo cặp kề sẽ trôi dần: máy lia chậm từ cô dâu sang bàn tiệc, tấm nào
// cũng giống tấm trước nó, và cuối cùng cả hai nằm chung một nhóm "trùng lặp".
func GroupShots(shots []Shot) []Group {
	shots = slices.Clone(shots)
	SortShots(shots)

	var clusters [][]Shot
	open := 0 // các cụm trước chỉ số này đã quá xa về thời gian
	for _, s := range shots {
		for open < len(clusters) &&
			s.CapturedAt.Sub(clusters[open][len(clusters[open])-1].CapturedAt) > maxGroupGap {
			open++
		}
		best, bestDist := -1, math.MaxInt
		for i := open; i < len(clusters); i++ {
			if d, ok := fits(clusters[i], s); ok && d < bestDist {
				best, bestDist = i, d
			}
		}
		if best < 0 {
			clusters = append(clusters, []Shot{s})
		} else {
			clusters[best] = append(clusters[best], s)
		}
	}

	out := []Group{}
	for _, c := range clusters {
		if len(c) < 2 {
			continue
		}
		g := Group{ID: "g-" + c[0].ImageID}
		for _, s := range c {
			g.ImageIDs = append(g.ImageIDs, s.ImageID)
		}
		best, reasons := pickBest(c)
		g.BestImageID, g.Reasons = best.ImageID, reasons
		out = append(out, g)
	}
	return out
}

// fits trả khoảng cách tới thành viên khác biệt NHẤT của cụm.
func fits(cluster []Shot, s Shot) (int, bool) {
	worst := 0
	// Duyệt ngược: tấm gần nhất trước, tấm đầu cụm (xa nhất) sau.
	for _, m := range slices.Backward(cluster) {
		if !comparable(m, s) {
			return 0, false
		}
		d := hashDistance(m.Metrics.Hash, s.Metrics.Hash)
		if d > maxHashDistance(s.CapturedAt.Sub(m.CapturedAt)) {
			return 0, false
		}
		worst = max(worst, d)
	}
	return worst, true
}

func comparable(a, b Shot) bool {
	// Đồng hồ của hai máy ảnh lệch nhau tuỳ ý nên "chụp cách 1 giây" vô nghĩa.
	if a.CameraID != "" && b.CameraID != "" && a.CameraID != b.CameraID {
		return false
	}
	// Máy chưa đặt giờ: mọi ảnh trùng mốc 0 và trông như một loạt chụp khổng lồ.
	return a.CapturedAt.Year() >= 1990 && b.CapturedAt.Year() >= 1990
}

func frameScore(m Metrics) float64 {
	s := m.Sharpness - m.ClippedHighlights - 0.5*m.ClippedShadows
	// Sai phơi sáng chỉ trừ điểm chứ không loại: bản hơi tối mà nét vẫn cứu được, còn
	// bản mờ thì không.
	if exposureFlagged(m) {
		s -= 0.3
	}
	return s
}

func exposureFlagged(m Metrics) bool {
	for _, f := range Flags(m) {
		if f != FlagBlurry {
			return true
		}
	}
	return false
}

func pickBest(shots []Shot) (Shot, []string) {
	top := math.Inf(-1)
	for _, s := range shots {
		top = math.Max(top, frameScore(s.Metrics))
	}
	// Trong các tấm ngang điểm lấy tấm chụp sớm nhất, để gợi ý không nhảy qua lại
	// vì chênh lệch nằm trong sai số đo.
	var tied []Shot
	for _, s := range shots {
		if frameScore(s.Metrics) >= top-scoreTie {
			tied = append(tied, s)
		}
	}
	best := tied[0]
	return best, explain(best, shots, len(tied))
}

// explain chỉ nêu những điều THỰC SỰ phân biệt tấm được chọn với các tấm còn lại.
func explain(best Shot, shots []Shot, tied int) []string {
	var reasons []string
	blurry, badExposure := 0, 0
	sharpest, maxOther := true, 0.0
	for _, s := range shots {
		if isBlurry(s.Metrics) {
			blurry++
		}
		if exposureFlagged(s.Metrics) {
			badExposure++
		}
		if s.ImageID != best.ImageID {
			maxOther = math.Max(maxOther, s.Metrics.Sharpness)
			if s.Metrics.Sharpness >= best.Metrics.Sharpness-scoreTie {
				sharpest = false
			}
		}
	}

	if sharpest {
		reasons = append(reasons, fmt.Sprintf("Nét nhất trong %d ảnh (độ nét %s, ảnh kế tiếp %s)",
			len(shots), percent(best.Metrics.Sharpness), percent(maxOther)))
	} else if blurry > 0 && !isBlurry(best.Metrics) {
		reasons = append(reasons, fmt.Sprintf("Không bị mờ, trong khi %d ảnh khác có vẻ mờ", blurry))
	}
	if badExposure > 0 && !exposureFlagged(best.Metrics) {
		reasons = append(reasons, fmt.Sprintf("Phơi sáng ổn, trong khi %d ảnh khác bị cháy hoặc thiếu sáng", badExposure))
	}
	if tied == len(shots) {
		reasons = append(reasons, "Các ảnh gần như ngang nhau, gợi ý ảnh chụp đầu tiên")
	} else if tied > 1 {
		reasons = append(reasons, fmt.Sprintf("Ngang điểm với %d ảnh khác, gợi ý ảnh chụp sớm hơn", tied-1))
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "Cân bằng tốt nhất giữa độ nét và phơi sáng")
	}

	// Tấm tốt nhất của một loạt hỏng vẫn là tấm hỏng; phải nói ra.
	if isBlurry(best.Metrics) {
		reasons = append(reasons, "Lưu ý: ảnh này cũng có vẻ mờ, nên xem lại cả nhóm")
	}
	if exposureFlagged(best.Metrics) {
		reasons = append(reasons, "Lưu ý: ảnh này cũng bị cháy hoặc thiếu sáng")
	}
	return reasons
}

func percent(v float64) string { return fmt.Sprintf("%.0f%%", v*100) }
