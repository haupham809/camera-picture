# Phiếu thử máy ảnh thật

**Tới nay CHƯA có máy Nikon thật nào được thử với app này.** Phần kết nối Wi-Fi được viết theo
đặc tả PTP (ISO 15740) và PTP/IP (CIPA DC-005), rồi thử với một máy ảnh giả do chính dự án viết.
Máy giả chứng minh app xử lý đúng giao thức; nó không chứng minh app chạy với Nikon.

Phiếu này để người có máy thật làm từng bước, khoảng 45 phút. Dừng ở bước nào hỏng thì gửi nhật
ký (mục cuối) kèm số bước đó: bước 2 hỏng quan trọng hơn mọi bước sau.

## Chuẩn bị

- Điện thoại thật (simulator không kiểm tra được quyền "Mạng cục bộ").
- Máy ảnh pin đầy. Dùng thẻ nhớ KHÔNG có ảnh của khách.
- Một router Wi-Fi 5 GHz, nếu có. Điện thoại và máy ảnh vào cùng mạng đó.
- Tắt SnapBridge trên điện thoại: máy ảnh chỉ nhận một kết nối mỗi lúc.

Ghi lại: đời máy, phiên bản firmware (Menu cài đặt > Firmware version), đời iPhone, phiên bản iOS.

## 1. Đưa máy ảnh lên Wi-Fi

Các bước này lấy từ tài liệu Nikon ([Z50II](https://onlinemanual.nikonimglib.com/z50II/en/25-03.html))
và hướng dẫn của một app khác ([Evoto](https://support.evoto.ai/?p=22239)). Tên menu có thể khác.

1. Menu mạng (Network) > **Connect to computer**. Z6, Z7 đời đầu và đời II: menu cài đặt (Setup) >
   **Connect to PC**.
2. **Connection type** > **Camera control**.
3. **Network settings** > **Create profile**, rồi chọn một trong hai:
   - **Search for Wi-Fi network**: vào cùng mạng với điện thoại (nên thử cách này trước).
   - **Direct connection to computer**: máy ảnh tự phát Wi-Fi; nối điện thoại vào tên mạng hiện
     trên màn hình máy ảnh.
4. **Obtain automatically** cho địa chỉ IP. **Ghi lại địa chỉ hiện ra.**
5. Để máy ở màn hình chờ ghép đôi.

## 2. Kết nối — bước rủi ro nhất

| # | Làm gì | Mong đợi | Kết quả |
|---|---|---|---|
| 2.1 | Mở một buổi chụp trong app | iOS hỏi quyền mạng cục bộ; chọn Cho phép | |
| 2.2 | Chờ 10 giây | Máy ảnh tự hiện trong danh sách | |
| 2.3 | Không hiện: bấm **Nhập địa chỉ máy ảnh**, nhập địa chỉ ở bước 1 | App nối được, hiện đúng đời máy | |
| 2.4 | Nhìn màn hình máy ảnh | Có hỏi xác nhận hay hiện mã không? Chép lại nguyên văn | |
| 2.5 | Tắt rồi mở lại máy ảnh, nối lại | Không phải ghép đôi lại | |

**Nếu app báo "Máy ảnh từ chối điện thoại này"** hoặc máy ảnh chờ mã mà app không có chỗ nhập: rất
có thể Nikon đòi một bước ghép đôi riêng mà đặc tả công khai không nói tới. Gửi nhật ký; đây là
thông tin quý nhất của cả phiếu này.

## 3. Nhận ảnh

| # | Làm gì | Mong đợi | Kết quả |
|---|---|---|---|
| 3.1 | Chụp 1 tấm RAW trên thân máy | Ô ảnh hiện trong 1–2 giây, ảnh nét theo sau. Bấm giờ | |
| 3.2 | Thân máy có còn bấm chụp được khi đang nối không? | Có. Nếu máy khoá nút chụp, ghi lại | |
| 3.3 | Chụp dọc 1 tấm | Ảnh hiện đúng chiều | |
| 3.4 | Đổi sang RAW+JPEG, chụp 3 tấm | 3 ô, không phải 6 | |
| 3.5 | Chỉ JPEG, chụp 3 tấm | 3 ô, có ảnh nét | |
| 3.6 | Chụp liên tục 20 tấm | Đủ 20 ô, không trùng, không thiếu | |
| 3.7 | Nếu máy có hai khe thẻ: bật ghi sao lưu, chụp 2 tấm | 2 ô | |
| 3.8 | So ISO, khẩu, tốc và mức pin | Khớp màn hình máy ảnh, hoặc không hiện; không được hiện sai | |
| 3.9 | Bấm nút chụp trong app | Máy chụp, ảnh về | |

## 4. Khi có sự cố

| # | Làm gì | Mong đợi | Kết quả |
|---|---|---|---|
| 4.1 | Tắt máy ảnh giữa chừng | App báo mất kết nối trong khoảng 15 giây | |
| 4.2 | Chụp 2 tấm lúc điện thoại tắt Wi-Fi, rồi bật lại | App tự nối lại và 2 tấm đó tự về | |
| 4.3 | Khoá màn hình điện thoại 1 phút rồi mở | Tự nối lại, đủ ảnh | |
| 4.4 | Thay thẻ có ảnh cũ vào khi đang nối | Ảnh cũ KHÔNG tự vào buổi chụp | |
| 4.5 | **Nhập ảnh có sẵn trên thẻ**, thẻ trên 500 tấm | Hiện đủ danh sách. Bấm giờ | |
| 4.6 | Cài đặt > Quyền riêng tư > Mạng cục bộ: tắt hfoto, mở lại app | App nói rõ phải bật quyền ở đâu | |

## 5. Gửi nhật ký

Ngắt máy ảnh > **Nhập địa chỉ máy ảnh** > **Chia sẻ nhật ký kết nối**. Làm trước khi tắt app: nhật
ký chỉ nằm trong bộ nhớ.

Nhật ký có: đời máy, firmware, các lệnh máy hỗ trợ, mã lệnh và mã trả lời, kích thước, thời gian,
địa chỉ IP trong mạng nội bộ. Nó không có ảnh, tên file, số serial hay tên iPhone. Đừng đăng nhật
ký hay ảnh lên repo này (repo công khai); gửi riêng cho người phát triển.

## Những giả định phiếu này kiểm tra

| Giả định trong code | Bước | Nếu sai |
|---|---|---|
| Bắt tay PTP/IP chuẩn là đủ, không cần lệnh ghép đôi riêng của Nikon | 2.3, 2.4 | Không nối được; phải phân tích gói tin của phần mềm Nikon |
| Máy quảng bá `_ptp._tcp` qua Bonjour | 2.2 | Vẫn nối được bằng địa chỉ nhập tay |
| Máy khai `GetPartialObject` (0x101B) trong DeviceInfo | 3.1 | Chỉ có ảnh thu nhỏ; app nói rõ lý do |
| File NEF có JPEG nhúng dài từ 1600 px | 3.1 | Dùng tấm lớn nhất có được |
| JPEG của máy có bản xem trước kiểu CIPA DC-007 | 3.5 | App tải cả file JPEG, chậm hơn |
| Máy gửi sự kiện ObjectAdded | 3.1 | App hỏi lại danh sách mỗi 1,5 giây |
| Một phiên PTP không khoá nút chụp trên thân máy | 3.2 | Phải tìm chế độ kết nối khác |
| `InitiateCapture` (0x100E) bấm chụp được | 3.9 | Nút chụp báo lỗi; các phần khác không ảnh hưởng |
| Mức pin theo thang 0–100 | 3.8 | Hiện sai pin, phải sửa |
| Máy trả lời ProbeRequest; Cancel đi trên kênh sự kiện | 4.1 | App vẫn dựa vào thời gian chờ |

## Thử không cần máy ảnh

```bash
cd mobile/ios/CaptureSource/PTPIP
swift test                                                    # test giao thức
swift run fake-camera --port 15740 --existing 3 --every 4     # máy ảnh giả
```

Chạy app trong simulator, mở một buổi chụp, nhập địa chỉ `127.0.0.1`. Thêm `--no-events` để thử
máy không báo ảnh mới, `--jpeg` để thử RAW+JPEG, `--lan` để mở ra mạng nội bộ cho điện thoại thật.
