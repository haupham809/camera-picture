package protocol

// Thống kê một buổi chụp. Định nghĩa từng chỉ số và cách xử lý ảnh thiếu EXIF:
// docs/session-stats.md.
//
// Mọi bucket trong byLens/byFocal/byISO/byShutter CHỈ chứa ảnh có giá trị hợp lệ;
// ảnh thiếu hoặc giá trị không đúng kiểu được đếm riêng ở Missing, KHÔNG đoán.
// Vì vậy với mỗi chiều: tổng count của bucket + count thiếu tương ứng = Total.

// StatBucket là một nhóm giá trị của thống kê (ví dụ ống kính "85mm", 12 ảnh).
type StatBucket struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// MissingStats đếm ảnh thiếu thông số. Các cột độc lập nhau và có thể cùng trỏ
// tới một ảnh (một ảnh có thể thiếu cả ống kính lẫn ISO), nên không cộng chúng
// lại để suy ra số ảnh.
type MissingStats struct {
	// NoEXIF là số ảnh có đối tượng exif rỗng (không có khoá nào).
	NoEXIF  int `json:"noExif"`
	Lens    int `json:"lens"`
	Focal   int `json:"focal"`
	ISO     int `json:"iso"`
	Shutter int `json:"shutter"`
}

// SessionStats là kết quả GET /v1/sessions/{id}/stats.
//
// Kept nghĩa là ảnh chưa xoá và KHÔNG bị đánh dấu rejected; cờ flagged và số sao
// không làm ảnh bị coi là loại. KeepRate = Kept / Total, là 0 khi Total = 0.
// ByHour luôn có 24 bucket (giờ UTC, "00".."23"), ByRating luôn có 6 bucket
// ("0".."5"). Các chiều còn lại chỉ gồm giá trị có thật, sắp theo count giảm dần
// rồi value tăng dần.
type SessionStats struct {
	SessionID string       `json:"sessionId"`
	Total     int          `json:"total"`
	Kept      int          `json:"kept"`
	Rejected  int          `json:"rejected"`
	Flagged   int          `json:"flagged"`
	KeepRate  float64      `json:"keepRate"`
	ByHour    []StatBucket `json:"byHour"`
	ByRating  []StatBucket `json:"byRating"`
	ByLens    []StatBucket `json:"byLens"`
	ByFocal   []StatBucket `json:"byFocal"`
	ByISO     []StatBucket `json:"byISO"`
	ByShutter []StatBucket `json:"byShutter"`
	Missing   MissingStats `json:"missing"`
}
