package gallery

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Gói file cho lab được dựng TRỰC TUYẾN như ZIP album: không ghi file tạm, nên
// không có gì phải hết hạn; thứ cần giới hạn là CPU/RAM (số lượt đồng thời) và
// thời gian một lượt. Ảnh in lấy từ pipeline kết xuất hiện có (chỉnh màu/LUT của
// studio) nhưng KHÔNG đóng dấu watermark, cắt về đúng tỉ lệ cỡ in.
const (
	maxLabZips        = 2
	maxLabZipDuration = 30 * time.Minute
	labPhotoTimeout   = 60 * time.Second
)

type labSlots struct {
	mu      sync.Mutex
	total   int
	byOrder map[string]int
}

func newLabSlots() labSlots { return labSlots{byOrder: map[string]int{}} }

func (l *labSlots) free(orderID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.total < maxLabZips && l.byOrder[orderID] < 1
}

func (l *labSlots) take(orderID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.total >= maxLabZips || l.byOrder[orderID] >= 1 {
		return false
	}
	l.total++
	l.byOrder[orderID]++
	return true
}

func (l *labSlots) release(orderID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.total--
	if l.byOrder[orderID]--; l.byOrder[orderID] == 0 {
		delete(l.byOrder, orderID)
	}
}

func (h *Handler) orderLabZip(w http.ResponseWriter, r *http.Request, uid string) error {
	o, err := h.d.Repo.PhotoOrder(r.Context(), uid, r.PathValue("shareID"), r.PathValue("orderID"))
	if err != nil {
		return err
	}
	if h.d.Print == nil {
		return errOrderPrintOff
	}
	if o.Status == OrderCancelled {
		return fmt.Errorf("%w: đơn đã huỷ không xuất gói lab", ErrOrderState)
	}
	prints := make([]PhotoOrderItem, 0, len(o.Items))
	for _, it := range o.Items {
		if it.Kind == OrderKindPrint {
			prints = append(prints, it)
		}
	}
	if len(prints) == 0 {
		return fmt.Errorf("%w: đơn không có ảnh in", ErrInvalid)
	}
	name := "goi-lab-" + o.Code + ".zip"
	if r.Method == http.MethodHead {
		if !h.lab.free(o.ID) {
			return errDownloadBusy
		}
		attachment(w, "application/zip", name)
		return nil
	}
	if !h.lab.take(o.ID) {
		return errDownloadBusy
	}
	defer h.lab.release(o.ID)

	ctx, cancel := context.WithTimeout(r.Context(), maxLabZipDuration)
	defer cancel()
	attachment(w, "application/zip", name)
	out := h.stallWriter(w)
	out.flush()
	if err := h.writeLabZip(ctx, out, o, prints); err != nil {
		h.abort(r, err)
	}
	out.clear()
	return nil
}

func (h *Handler) writeLabZip(ctx context.Context, out *stallWriter, o PhotoOrder, prints []PhotoOrderItem) error {
	zw := zip.NewWriter(out)
	names := nameSet{}
	var missing []string
	for i, it := range prints {
		if err := ctx.Err(); err != nil {
			return err
		}
		base := safeName(stripExt(it.Filename))
		if base == "" {
			base = fmt.Sprintf("anh-%02d", i+1)
		}
		tag := fmt.Sprintf("%dx%dmm", it.WidthMM, it.HeightMM)
		for copy := 1; copy <= it.Quantity; copy++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			pctx, cancel := context.WithTimeout(ctx, labPhotoTimeout)
			data, err := h.d.Print(pctx, PrintRequest{
				OwnerID: o.OwnerID, ImageID: it.ImageID, WidthMM: it.WidthMM, HeightMM: it.HeightMM,
			})
			cancel()
			if err != nil {
				h.d.Log.Warn("gói lab thiếu ảnh", "order", o.Code, "image", it.ImageID, "err", err)
				missing = append(missing, fmt.Sprintf("%s (%s×%d)", base, strings.TrimSuffix(tag, "mm"), copy))
				continue
			}
			stem := fmt.Sprintf("%02d-%s-%s-%d", i+1, base, tag, copy)
			if err := storeFile(zw, names.take(o.Code+"/"+stem, ".jpg"), data, h.d.Now()); err != nil {
				return err
			}
			if err := zw.Flush(); err != nil {
				return err
			}
			out.flush()
		}
	}
	if len(missing) > 0 {
		text := "Các ảnh in dưới đây chưa lấy được lúc dựng gói lab. Hãy thử lại hoặc kiểm tra ảnh còn trên máy chủ.\r\n\r\n" +
			strings.Join(missing, "\r\n") + "\r\n"
		if err := storeFile(zw, names.take("THIEU", ".txt"), []byte(text), h.d.Now()); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	out.flush()
	return out.err
}

func orderSheetCSV(o PhotoOrder, lang string) ([]byte, error) {
	en := lang == "en"
	header := []string{"Mã đơn", "Trạng thái", "Đã nhận tiền", "Ngày tạo", "Khách", "SĐT", "Email", "Ghi chú",
		"STT", "Loại", "Mã ảnh", "Tệp", "Cỡ", "Kích thước (mm)", "Số lượng", "Đơn giá (VND)", "Thành tiền (VND)"}
	if en {
		header = []string{"Order code", "Status", "Paid", "Created at", "Customer", "Phone", "Email", "Note",
			"No.", "Type", "Image ID", "Filename", "Size", "Dimensions (mm)", "Quantity", "Unit price (VND)", "Line total (VND)"}
	}
	paidText := "Không"
	if o.Paid {
		paidText = "Có"
	}
	if en {
		if o.Paid {
			paidText = "Yes"
		} else {
			paidText = "No"
		}
	}
	var buf bytes.Buffer
	buf.WriteString("\xEF\xBB\xBF") // BOM để Excel đọc đúng tiếng Việt
	cw := csv.NewWriter(&buf)
	if err := cw.Write(header); err != nil {
		return nil, err
	}
	for i, it := range o.Items {
		dims := ""
		if it.WidthMM > 0 && it.HeightMM > 0 {
			dims = fmt.Sprintf("%d×%d", it.WidthMM, it.HeightMM)
		}
		row := []string{
			o.Code, orderStatusText(o.Status, lang), paidText, o.CreatedAt.UTC().Format(time.RFC3339),
			o.CustomerName, o.CustomerPhone, o.CustomerEmail, o.CustomerNote,
			strconv.Itoa(i + 1), orderKindText(it.Kind, lang), it.ImageID, it.Filename, it.SizeLabel, dims,
			strconv.Itoa(it.Quantity), strconv.FormatInt(it.UnitPrice, 10), strconv.FormatInt(it.LineTotal, 10),
		}
		if err := cw.Write(row); err != nil {
			return nil, err
		}
	}
	totalLabel := "TỔNG CỘNG"
	if en {
		totalLabel = "TOTAL"
	}
	totalRow := make([]string, len(header))
	totalRow[0] = totalLabel
	totalRow[len(header)-1] = strconv.FormatInt(o.Total, 10)
	if err := cw.Write(totalRow); err != nil {
		return nil, err
	}
	cw.Flush()
	return buf.Bytes(), cw.Error()
}

func (h *Handler) orderSheetCSV(w http.ResponseWriter, r *http.Request, uid string) error {
	o, err := h.d.Repo.PhotoOrder(r.Context(), uid, r.PathValue("shareID"), r.PathValue("orderID"))
	if err != nil {
		return err
	}
	data, err := orderSheetCSV(o, guestLang(r))
	if err != nil {
		return err
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	attachment(w, "text/csv; charset=utf-8", "phieu-don-"+o.Code+".csv")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	return nil
}

func (h *Handler) orderSheetPDF(w http.ResponseWriter, r *http.Request, uid string) error {
	o, err := h.d.Repo.PhotoOrder(r.Context(), uid, r.PathValue("shareID"), r.PathValue("orderID"))
	if err != nil {
		return err
	}
	branding, logo, err := h.receiptBranding(r.Context(), o.OwnerID)
	if err != nil {
		return err
	}
	lang := guestLang(r)
	pdf, err := renderOrderSheetPDF(o, branding, logo, lang)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(pdf)))
	attachment(w, "application/pdf", "phieu-don-"+o.Code+".pdf")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pdf)
	return nil
}
