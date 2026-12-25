// Package culling gợi ý chọn ảnh: ảnh nào mờ, ảnh nào cháy/thiếu sáng, và trong
// một loạt chụp liên tiếp thì tấm nào đáng giữ nhất.
//
// Đây là phân tích ảnh CỔ ĐIỂN, không có mô hình học máy — giao diện không nên gọi
// nó là "AI". Nó cũng không phát hiện khuôn mặt, nên không biết ai nhắm mắt hay
// biểu cảm có đẹp không.
//
// Hai nguyên tắc:
//
//  1. CHỈ GỢI Ý. Package này không có đường nào ghi vào image_edits (rating,
//     flagged, rejected). Tự loại một tấm ảnh cưới vì thuật toán nghĩ nó mờ là
//     lỗi không cứu được bằng lời xin lỗi.
//
//  2. NGƯỠNG LÀ KINH NGHIỆM, CHƯA HIỆU CHỈNH. Các ngưỡng trong thresholds.go được
//     chọn trên ảnh tổng hợp có độ mờ biết trước, chưa đo trên buổi chụp thật.
//     Vì vậy số đo thô được lưu, còn cờ được tính lúc đọc: chỉnh ngưỡng không cần
//     phân tích lại ảnh.
package culling
