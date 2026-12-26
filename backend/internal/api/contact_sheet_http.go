package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/hauph/camera/backend/internal/imaging/contactsheet"
	"github.com/hauph/camera/backend/internal/protocol"
)

const (
	contactSheetMaxFile = 20 << 20
	contactSheetQuality = 85
	contactSheetSlots   = 2
	// contactSheetSlugMax cắt tên file gợi ý để Content-Disposition không dài lê thê.
	contactSheetSlugMax = 60
)

// contactSheetServer giữ phần server cần để đọc ảnh nguồn cho bảng ghép.
type contactSheetServer struct {
	files ServerFiles
	// slots chặn vài yêu cầu cùng lúc chiếm hết CPU và RAM của việc phục vụ album.
	slots chan struct{}
}

// SetContactSheet bật bảng ghép ảnh của buổi chụp.
//
// objects là kho mà server tự đọc được (MinIO); Drive đã đăng ký trong registry
// cũng đọc hộ được qua ServerFiles như album. Chưa gọi hàm này thì route trả 501
// not_configured, giống các tính năng cần lưu trữ khác.
func (s *Server) SetContactSheet(objects ObjectStore) {
	if objects == nil {
		s.contactSheet = nil
		return
	}
	s.contactSheet = &contactSheetServer{files: s.Files(objects), slots: make(chan struct{}, contactSheetSlots)}
}

// sessionContactSheet là GET /v1/sessions/{sessionID}/contact-sheet.
//
// Ảnh nguồn đọc lúc vẽ từng ô (thumbnail → preview → proxy → ảnh gốc JPEG), không
// nạp sẵn cả buổi chụp: một buổi 2000 ảnh có ảnh xem trước vài trăm MB. Ô nào
// không có file đọc được thì vẽ ô giữ chỗ, không làm hỏng cả trang.
func (s *Server) sessionContactSheet(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("sessionID")
	// Kiểm quyền sở hữu TRƯỚC cả việc tính năng đã bật hay chưa: buổi chụp của
	// người khác phải giống hệt buổi chụp không tồn tại (404), không để lộ là có
	// thật bằng mã 501.
	if !s.ownsSession(w, r, sessionID) {
		return
	}
	if s.contactSheet == nil {
		s.notConfigured(w, "bảng ghép ảnh")
		return
	}
	user, _ := userFrom(r.Context())

	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "chuỗi truy vấn không hợp lệ")
		return
	}
	params, bad := parseContactSheetParams(q)
	if bad != "" {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, bad)
		return
	}

	items, live, err := s.contactSheetImages(r.Context(), sessionID)
	if err != nil {
		s.failStore(w, err, "contactSheetImages")
		return
	}
	if len(items) == 0 {
		fail(w, http.StatusConflict, protocol.ErrCodeEmptySession, "buổi chụp chưa có ảnh nào để ghép")
		return
	}
	pages := contactsheet.PageCount(len(items), params.Cols)
	if params.Page > pages {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
			fmt.Sprintf("page phải trong khoảng 1..%d", pages))
		return
	}
	sess, err := s.store.GetSession(r.Context(), sessionID)
	if err != nil {
		s.failStore(w, err, "GetSession")
		return
	}

	sheet := contactsheet.Sheet{
		Name: sess.Name, ClientName: sess.ClientName, Items: items,
		Load: func(ctx context.Context, it contactsheet.Item) ([]byte, error) {
			return s.contactSheetJPEG(ctx, user.ID, live[it.ID])
		},
	}
	select {
	case s.contactSheet.slots <- struct{}{}:
		defer func() { <-s.contactSheet.slots }()
	case <-r.Context().Done():
		return
	}
	out, err := contactsheet.Render(r.Context(), sheet, params, contactSheetQuality)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		s.log.Error("lỗi dựng bảng ghép ảnh", "session", sessionID, "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
		return
	}

	slug := sessionSlug(sess.Name)
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="bang-ghep-%s-trang-%d.jpg"`, slug, out.Page))
	// Bảng ghép phản ánh chỉnh sửa hiện tại: đổi sao, gắn cờ, tải thêm ảnh là phải
	// thấy bản mới ngay, không để proxy hay URLCache giữ bản cũ.
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out.Data)
}

// contactSheetImages đọc toàn bộ ảnh và chỉnh sửa của buổi chụp, giống cách
// exportLookup.SessionImages ghép hai loại bản ghi nằm ở hai revision khác nhau.
func (s *Server) contactSheetImages(ctx context.Context, sessionID string) ([]contactsheet.Item, map[string]protocol.ImageRecord, error) {
	images := map[string]protocol.ImageRecord{}
	edits := map[string]protocol.EditRecord{}
	var order []string
	for since := int64(0); ; {
		page, err := s.store.Changes(ctx, sessionID, since, 500)
		if err != nil {
			return nil, nil, err
		}
		for _, im := range page.Images {
			if _, seen := images[im.ID]; !seen {
				order = append(order, im.ID)
			}
			images[im.ID] = im
		}
		for _, e := range page.Edits {
			edits[e.ImageID] = e
		}
		if !page.HasMore || page.Revision <= since {
			break
		}
		since = page.Revision
	}

	items := make([]contactsheet.Item, 0, len(order))
	live := make(map[string]protocol.ImageRecord, len(order))
	for _, id := range order {
		im := images[id]
		if im.Deleted {
			continue
		}
		e := edits[id]
		items = append(items, contactsheet.Item{
			ID: im.ID, Filename: im.Filename, CapturedAt: im.CapturedAt,
			Rating: e.Rating, Flagged: e.Flagged, Rejected: e.Rejected,
		})
		live[id] = im
	}
	return items, live, nil
}

// contactSheetJPEG đọc file nguồn của một ảnh. Không có file đọc được thì trả nil
// kèm lỗi nil — ô đó thành ô giữ chỗ. File phải là JPEG và nằm trong trần kích
// thước như album, vì đây là bytes do người dùng tải lên.
func (s *Server) contactSheetJPEG(ctx context.Context, ownerID string, im protocol.ImageRecord) ([]byte, error) {
	key := contactSheetSource(im, s.contactSheet.files.Ref)
	if key == "" {
		return nil, nil
	}
	rc, err := s.contactSheet.files.Open(ctx, ownerID, key)
	if err != nil {
		return nil, nil
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, contactSheetMaxFile+1))
	if err != nil || len(data) > contactSheetMaxFile {
		return nil, nil
	}
	if !bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}) {
		return nil, nil
	}
	return data, nil
}

// contactSheetSource chọn asset tốt nhất server đọc được cho bảng ghép:
// thumb → preview → proxy → ảnh gốc CHỈ khi ảnh gốc là JPEG. File gốc RAW không
// dùng được (server không giải mã RAW) và không bao giờ đọc iCloud/thiết bị
// (ServerFiles.Ref đã lọc theo CapServerSideRender).
func contactSheetSource(im protocol.ImageRecord, ref refFunc) string {
	assets := exportImage("", im, protocol.EditRecord{}, ref).Assets
	for _, tier := range []protocol.AssetTier{protocol.TierThumb, protocol.TierPreview, protocol.TierProxy} {
		if k := assets[tier]; k != "" {
			return k
		}
	}
	if !im.IsRaw && im.Format == protocol.FormatJPEG {
		return assets[protocol.TierOriginal]
	}
	return ""
}

// parseContactSheetParams đọc truy vấn NGHIÊM: chỉ ba khoá cols, cell, page, mỗi
// khoá một số nguyên trong khoảng; thiếu thì lấy mặc định. Tham số lạ hoặc ngoài
// khoảng trả thông báo để handler đổi thành 400 invalid_input — không âm thầm kẹp
// như phía dựng ảnh, vì client gửi sai thì cần biết ngay.
func parseContactSheetParams(q url.Values) (contactsheet.Params, string) {
	p := contactsheet.DefaultParams()
	for key := range q {
		switch key {
		case "cols", "cell", "page":
		default:
			return contactsheet.Params{}, fmt.Sprintf("tham số lạ %q", key)
		}
	}
	for _, key := range []string{"cols", "cell", "page"} {
		vals, ok := q[key]
		if !ok {
			continue
		}
		if len(vals) != 1 || vals[0] == "" {
			return contactsheet.Params{}, fmt.Sprintf("%s phải có đúng một giá trị", key)
		}
		n, err := strconv.Atoi(vals[0])
		if err != nil {
			return contactsheet.Params{}, fmt.Sprintf("%s phải là số nguyên", key)
		}
		switch key {
		case "cols":
			if n < contactsheet.MinCols || n > contactsheet.MaxCols {
				return contactsheet.Params{}, fmt.Sprintf("cols phải trong khoảng %d..%d",
					contactsheet.MinCols, contactsheet.MaxCols)
			}
			p.Cols = n
		case "cell":
			if n < contactsheet.MinCell || n > contactsheet.MaxCell {
				return contactsheet.Params{}, fmt.Sprintf("cell phải trong khoảng %d..%d",
					contactsheet.MinCell, contactsheet.MaxCell)
			}
			p.Cell = n
		case "page":
			if n < 1 {
				return contactsheet.Params{}, "page phải từ 1 trở lên"
			}
			p.Page = n
		}
	}
	return p, ""
}

// sessionSlug biến tên buổi chụp thành đoạn ASCII an toàn cho tên file tải về:
// bỏ dấu tiếng Việt, chỉ giữ chữ thường, số và gạch ngang.
func sessionSlug(name string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(name) {
		var s string
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			s = string(r)
		case viFold[r] != "":
			s = viFold[r]
		}
		if s == "" {
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
			continue
		}
		b.WriteString(s)
		prevDash = false
	}
	slug := strings.Trim(b.String(), "-")
	rs := []rune(slug)
	if len(rs) > contactSheetSlugMax {
		slug = strings.TrimRight(string(rs[:contactSheetSlugMax]), "-")
	}
	if slug == "" {
		return "phien"
	}
	return slug
}

// viFold gấp chữ có dấu tiếng Việt về ASCII thường. Đủ cho tên buổi chụp; ký tự
// khác không nằm trong bảng thì thành gạch ngang.
var viFold = map[rune]string{
	'à': "a", 'á': "a", 'ạ': "a", 'ả': "a", 'ã': "a", 'â': "a", 'ầ': "a", 'ấ': "a", 'ậ': "a", 'ẩ': "a", 'ẫ': "a",
	'ă': "a", 'ằ': "a", 'ắ': "a", 'ặ': "a", 'ẳ': "a", 'ẵ': "a",
	'è': "e", 'é': "e", 'ẹ': "e", 'ẻ': "e", 'ẽ': "e", 'ê': "e", 'ề': "e", 'ế': "e", 'ệ': "e", 'ể': "e", 'ễ': "e",
	'ì': "i", 'í': "i", 'ị': "i", 'ỉ': "i", 'ĩ': "i",
	'ò': "o", 'ó': "o", 'ọ': "o", 'ỏ': "o", 'õ': "o", 'ô': "o", 'ồ': "o", 'ố': "o", 'ộ': "o", 'ổ': "o", 'ỗ': "o",
	'ơ': "o", 'ờ': "o", 'ớ': "o", 'ợ': "o", 'ở': "o", 'ỡ': "o",
	'ù': "u", 'ú': "u", 'ụ': "u", 'ủ': "u", 'ũ': "u", 'ư': "u", 'ừ': "u", 'ứ': "u", 'ự': "u", 'ử': "u", 'ữ': "u",
	'ỳ': "y", 'ý': "y", 'ỵ': "y", 'ỷ': "y", 'ỹ': "y",
	'đ': "d",
}
