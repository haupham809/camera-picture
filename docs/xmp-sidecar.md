# Sidecar XMP: từ hfoto sang Lightroom, Capture One

`GET /v1/sessions/{id}/xmp` trả một file ZIP: mỗi ảnh chưa xoá **đã có chỉnh sửa** một file
`.xmp`, cùng `hfoto.csv` tóm tắt. Mã nguồn: `backend/internal/xmp`.

| Tham số | Mặc định | Ý nghĩa |
|---|---|---|
| `adjustments` | `false` | `true` thì ghi thêm chỉnh màu (`crs:*`), **chỉ gần đúng** |

## Cách dùng

1. Chép các file `.xmp` vào **cùng thư mục** với file RAW, trước khi nhập ảnh vào phần mềm.
2. Đã nhập rồi thì chép xong phải bảo phần mềm đọc lại: *Metadata > Read Metadata from
   File* (Lightroom Classic), *Load Metadata* (Capture One). Lệnh này thay cài đặt đang có.
3. **Đừng ghi đè file `.xmp` có sẵn**: nó có thể đang giữ các chỉnh sửa trước đó.

## Sao, cờ và loại

| hfoto | XMP | Ghi chú |
|---|---|---|
| 0–5 sao | `xmp:Rating` = 0..5 | |
| Loại | `xmp:Rating` = -1, `xmpDM:pick` = -1, `xmpDM:good` = False | -1 là "rejected". Số sao cũ chỉ còn trong CSV |
| Cờ | `xmp:Label` = `Green`, `xmpDM:pick` = 1, `xmpDM:good` = True | Vừa cờ vừa loại thì tính là loại |

Cờ được ghi hai cách vì không trường nào mọi phần mềm cùng đọc. Lightroom Classic dùng
`xmpDM:pick` từ bản 13.2, theo ghi nhận của cộng đồng chứ không phải tài liệu Adobe. Nhãn
màu dành cho phần còn lại, và được so theo **chữ**: bộ nhãn không phải tiếng Anh sẽ không
nhận ra `Green`.

## Chỉnh màu: vì sao mặc định tắt

Công thức của hfoto ([adjustments.md](adjustments.md)) chạy trên JPEG sRGB. Adobe chạy công
thức riêng, không công bố, trên dữ liệu RAW. Cùng một con số **không ra cùng một màu**; bảng
dưới chỉ quy đổi vị trí thanh trượt để có điểm xuất phát. Capture One không đọc `crs:*`.

| hfoto | `crs:` | Quy đổi | Khoảng ghi ra |
|---|---|---|---|
| `exposure` (EV) | `Exposure2012` | giữ nguyên, cùng đơn vị EV | -3.00..+3.00 (thanh của Adobe: ±5) |
| `contrast` | `Contrast2012` | × 100 | -100..+100 |
| `highlights` | `Highlights2012` | × 100 | -100..+100 |
| `shadows` | `Shadows2012` | × 100 | -100..+100 |
| `saturation` | `Saturation` | × 100 | -100..+100 |
| `temperature`, `tint` của ảnh **không phải RAW** | `IncrementalTemperature`, `IncrementalTint`, `WhiteBalance` = Custom | × 100 | -100..+100 |
| `temperature`, `tint` của ảnh **RAW** | không ghi | | |

- **RAW không có cân bằng trắng.** `crs:Temperature` (2000..50000) là số Kelvin tuyệt đối,
  `crs:Tint` (-150..150) cũng tuyệt đối, còn hfoto chỉ biết độ lệch so với giá trị máy ảnh
  đã chọn. Không có giá trị đó thì mọi con số đều là bịa, nên bỏ trống và ghi chú trong CSV.
- `IncrementalTemperature` và `IncrementalTint` không có trong đặc tả XMP của Adobe; khoảng
  ±100 lấy theo thanh trượt của Lightroom.
- `crs:ProcessVersion` = 11.0, vì các trường `...2012` chỉ có nghĩa từ bản 6.7.
- Preset (LUT) không chuyển sang được. CSV đánh dấu ảnh nào có preset.

## Tên file

Phần mềm ghép sidecar với ảnh **chỉ bằng tên**, nên không đổi tên để tránh trùng được.

| Trường hợp | Trong ZIP |
|---|---|
| `DSC_4001.NEF` | `DSC_4001.xmp` |
| JPEG chụp kèm RAW | `DSC_4001.JPG.xmp`; `DSC_4001.xmp` là của file RAW |
| Hai ảnh trùng tên (hai thân máy) | `trung-ten/<máy ảnh>/DSC_4001.xmp`, không tấm nào ở gốc |

Ảnh trùng tên nằm riêng để điểm của máy này không âm thầm rơi vào ảnh của máy kia. Cột
`may_anh` và `chup_luc_utc` trong CSV cho biết chép vào đâu.

Lightroom Classic thường **bỏ qua** sidecar của JPEG, HEIF và TIFF: nó đọc metadata nằm trong
chính file đó. Với những ảnh này hãy dùng CSV.

## Chưa kiểm chứng

Test chỉ chứng minh XMP đúng cú pháp và đúng giá trị. Chưa mở thử bằng Lightroom hay Capture
One thật.

Nguồn: [namespace crs của Adobe](https://github.com/adobe/xmp-docs/blob/master/XMPNamespaces/crs.md),
[bảng thẻ XMP của ExifTool](https://exiftool.org/TagNames/XMP.html).
