package protocol

// RenameImagesRequest đổi tên hàng loạt ảnh trong một buổi chụp theo mẫu.
//
// Start vắng mặt (nil) nghĩa là bắt đầu từ 1. ImageIDs vắng mặt hoặc rỗng
// nghĩa là mọi ảnh chưa xoá của buổi chụp; có mặt thì chỉ đổi đúng những ảnh
// đó, nhưng thứ tự số thứ tự vẫn theo thứ tự xác định của cả tập đã chọn.
type RenameImagesRequest struct {
	Pattern  string   `json:"pattern"`
	Start    *int     `json:"start,omitempty"`
	ImageIDs []string `json:"imageIds,omitempty"`
}

// RenamedImage là kết quả của một ảnh THỰC SỰ đổi tên. Ảnh có tên mới trùng
// tên cũ không xuất hiện trong danh sách và không tốn revision.
type RenamedImage struct {
	ID          string `json:"id"`
	OldFilename string `json:"oldFilename"`
	NewFilename string `json:"newFilename"`
}

type RenameImagesResponse struct {
	Renamed []RenamedImage `json:"renamed"`
	Count   int            `json:"count"`
}
