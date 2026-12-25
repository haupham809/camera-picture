package culling

import "time"

// Toàn bộ ngưỡng nằm ở đây để hiệu chỉnh một chỗ khi có dữ liệu thật.
//
// CẢNH BÁO: đây là giá trị kinh nghiệm trên ảnh tổng hợp, chưa đối chiếu với đánh
// giá của nhiếp ảnh gia trên buổi chụp thật.
const (
	// blurrySharpness tương ứng độ mờ Gauss sigma khoảng 2,4px trên khung 1600px.
	// Cố ý dễ tính: báo nhầm một tấm nét là mờ gây mất lòng tin nhanh hơn nhiều so
	// với bỏ sót một tấm hơi mềm.
	blurrySharpness = 0.40

	// Dưới mức tương phản này (độ lệch chuẩn, thang 0..255) khung hình gần như
	// phẳng — bức tường, trời trong. Không có chi tiết để đo thì không kết luận mờ.
	flatStdDev = 8.0

	overClipped = 0.20 // tỉ lệ điểm ảnh cháy sáng
	overMean    = 0.88

	// Thiếu sáng xét điểm 95% chứ không xét trung bình: chân dung nền đen có trung
	// bình rất thấp nhưng khuôn mặt vẫn sáng, và đó là chủ ý của người chụp.
	underP95     = 0.35
	underClipped = 0.80

	// Mức xám coi là mất chi tiết. Không lấy đúng 0/255 vì nén JPEG làm vùng cháy
	// dao động vài mức.
	highlightLevel = 250
	shadowLevel    = 5

	// scoreTie: chênh lệch nhỏ hơn mức này coi như ngang nhau.
	scoreTie = 0.03
)

// maxHashDistance là khoảng cách băm (trên 64 bit) còn coi là cùng một cảnh, theo
// thời gian giữa hai lần bấm máy. Chụp càng xa nhau thì càng phải giống nhau mới
// được gộp. Trả -1 nghĩa là không bao giờ gộp.
func maxHashDistance(gap time.Duration) int {
	if gap < 0 {
		gap = -gap
	}
	switch {
	case gap <= 3*time.Second:
		return 14
	case gap <= 30*time.Second:
		return 10
	case gap <= maxGroupGap:
		return 6
	}
	return -1
}

const maxGroupGap = 2 * time.Minute
