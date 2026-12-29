package gallery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"strconv"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/imaging/watermark"
)

// Biên nhận giao ảnh là bằng chứng NỘI BỘ giữa khách và nhiếp ảnh gia: server ký
// HMAC-SHA256 nội dung bản chụp bằng khoá riêng nên sửa dòng trong cơ sở dữ liệu
// sẽ bị phát hiện, nhưng nó KHÔNG phải chữ ký số hợp pháp đã được cơ quan chứng
// thực. Không lưu địa chỉ mạng của khách.
const (
	maxReceiptPhotos    = 5000
	maxSignatureBytes   = 1 << 20 // PNG/JPEG thô của chữ ký, trước khi chuẩn hoá
	maxSignaturePNG     = 1 << 20 // PNG sau chuẩn hoá
	maxReceiptsClient   = 20
	maxReceiptBodyBytes = 2 << 20

	codeReceiptExists  = "receipt_exists"
	codeReceiptInvalid = "receipt_invalid"

	receiptPayloadDomain = "hfoto-delivery-receipt-v1"
	receiptCodeDomain    = "hfoto-receipt-code|"
)

var (
	// ErrReceiptExists: link đang có một biên nhận hiện hành. Chủ album phải mở lại
	// thì khách mới xác nhận được lần nữa; bản cũ thành lịch sử.
	ErrReceiptExists = errors.New("album này đã có biên nhận; muốn xác nhận lại hãy nhờ nhiếp ảnh gia mở lại")
	// ErrReceiptTampered: chữ ký HMAC không khớp nội dung đã lưu.
	ErrReceiptTampered = errors.New("biên nhận không còn nguyên vẹn")
	errReceiptKeyMiss  = errors.New("máy chủ chưa cấu hình khoá biên nhận giao ảnh")
)

// ReceiptPhoto là một ảnh trong bản chụp lúc khách xác nhận.
type ReceiptPhoto struct {
	ImageID  string `json:"imageId"`
	Filename string `json:"filename"`
}

// Receipt là một lần khách ký xác nhận đã nhận ảnh. Photos là bản chụp, không
// đổi khi ảnh bị loại, xoá hay đổi tên sau đó.
type Receipt struct {
	ID           string
	ShareID      string
	SessionID    string
	OwnerID      string
	Name         string
	Note         string
	Photos       []ReceiptPhoto
	Count        int
	SignaturePNG []byte
	ConfirmedAt  time.Time
	ReopenedAt   *time.Time
	// Signature là HMAC-SHA256 của ReceiptPayload; KeyID cho biết khoá nào đã ký.
	Signature []byte
	KeyID     string
	// CodeHash là SHA-256 của mã xác nhận; mã thật suy lại từ ID + Signature.
	CodeHash []byte
	// Code và Verified tính lúc đọc, không lưu.
	Code     string
	Verified bool
}

// ReceiptSummary là phần chủ album thấy trong danh sách link.
type ReceiptSummary struct {
	ID          string
	Name        string
	ConfirmedAt time.Time
	Count       int
}

// ReceiptKeyID là nhãn công khai của khoá ký, lưu cùng biên nhận để chọn đúng khoá
// khi đã xoay sang khoá mới. Không lộ khoá: băm một chiều.
func ReceiptKeyID(key []byte) string {
	sum := sha256.Sum256(key)
	return hex.EncodeToString(sum[:8])
}

// ReceiptCode là mã xác nhận ngắn, suy lại được từ id + chữ ký HMAC nên chỉ cần
// lưu bản băm. Không chứa ký tự dễ nhầm.
func ReceiptCode(id string, signature []byte) string {
	h := sha256.New()
	h.Write([]byte(receiptCodeDomain))
	h.Write([]byte(id))
	h.Write([]byte("|"))
	h.Write(signature)
	s := strings.ToUpper(hex.EncodeToString(h.Sum(nil)))[:12]
	return s[0:4] + "-" + s[4:8] + "-" + s[8:12]
}

// ReceiptCodeHash băm mã xác nhận để lưu; cơ sở dữ liệu không giữ mã thô.
func ReceiptCodeHash(code string) []byte {
	sum := sha256.Sum256([]byte(receiptCodeDomain + code))
	return sum[:]
}

// ReceiptPayload dựng chuỗi byte ĐÃ CHUẨN để ký. Mọi trường có độ dài tiền tố
// nên không thể ghép hai trường thành một giá trị khác.
func ReceiptPayload(rc *Receipt) []byte {
	var buf bytes.Buffer
	field := func(s string) {
		var l [4]byte
		binary.BigEndian.PutUint32(l[:], uint32(len(s)))
		buf.Write(l[:])
		buf.WriteString(s)
	}
	field(receiptPayloadDomain)
	field(rc.ID)
	field(rc.ShareID)
	field(rc.SessionID)
	field(rc.OwnerID)
	field(rc.Name)
	field(rc.Note)
	field(rc.ConfirmedAt.UTC().Format(time.RFC3339Nano))
	pngSum := sha256.Sum256(rc.SignaturePNG)
	field(hex.EncodeToString(pngSum[:]))
	field(strconv.Itoa(rc.Count))
	for _, p := range rc.Photos {
		field(p.ImageID)
		field(p.Filename)
	}
	return buf.Bytes()
}

// SignReceipt ký biên nhận bằng khoá hiện hành và điền Signature, KeyID, CodeHash.
func SignReceipt(key []byte, rc *Receipt) error {
	if len(key) == 0 {
		return errReceiptKeyMiss
	}
	if rc.Count != len(rc.Photos) {
		return fmt.Errorf("số ảnh biên nhận %d khác danh sách %d", rc.Count, len(rc.Photos))
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(ReceiptPayload(rc))
	rc.Signature = mac.Sum(nil)
	rc.KeyID = ReceiptKeyID(key)
	rc.Code = ReceiptCode(rc.ID, rc.Signature)
	rc.CodeHash = ReceiptCodeHash(rc.Code)
	return nil
}

// VerifyReceipt kiểm chữ ký HMAC và bản băm mã xác nhận. keys gồm khoá hiện hành
// và các khoá cũ còn nằm trong thời gian xoay. Biên nhận bị sửa trả false.
func VerifyReceipt(rc *Receipt, keys [][]byte) bool {
	if rc == nil || len(rc.Signature) == 0 || len(rc.SignaturePNG) == 0 || rc.Count != len(rc.Photos) {
		return false
	}
	wantCode := ReceiptCode(rc.ID, rc.Signature)
	if !hmac.Equal(rc.CodeHash, ReceiptCodeHash(wantCode)) {
		return false
	}
	payload := ReceiptPayload(rc)
	for _, key := range keys {
		if len(key) == 0 {
			continue
		}
		if rc.KeyID != "" && ReceiptKeyID(key) != rc.KeyID {
			continue
		}
		mac := hmac.New(sha256.New, key)
		mac.Write(payload)
		if hmac.Equal(mac.Sum(nil), rc.Signature) {
			return true
		}
	}
	return false
}

// signatureHasInk từ chối chữ ký trắng trơn: một ảnh nền trắng không có nét nào
// không phải là chữ ký. Nền trong suốt được tính là trắng như khi in ra giấy.
func signatureHasInk(pngData []byte) bool {
	img, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		return false
	}
	b := img.Bounds()
	n := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(n, n.Rect, img, b.Min, draw.Src)
	for i := 0; i+3 < len(n.Pix); i += 4 {
		a := int(n.Pix[i+3])
		if a == 0 {
			continue
		}
		r := (int(n.Pix[i])*a + 255*(255-a)) / 255
		g := (int(n.Pix[i+1])*a + 255*(255-a)) / 255
		bl := (int(n.Pix[i+2])*a + 255*(255-a)) / 255
		if (299*r+587*g+114*bl)/1000 < 160 {
			return true
		}
	}
	return false
}

func decodeReceiptSignature(b64 string) ([]byte, error) {
	b64 = strings.TrimSpace(b64)
	if b64 == "" {
		return nil, fmt.Errorf("%w: thiếu chữ ký", ErrInvalid)
	}
	if base64.StdEncoding.DecodedLen(len(b64)) > maxSignatureBytes+2 {
		return nil, fmt.Errorf("%w: chữ ký lớn hơn %d MB", ErrInvalid, maxSignatureBytes>>20)
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) == 0 {
		return nil, fmt.Errorf("%w: chữ ký không phải base64 hợp lệ", ErrInvalid)
	}
	if len(raw) > maxSignatureBytes {
		return nil, fmt.Errorf("%w: chữ ký lớn hơn %d MB", ErrInvalid, maxSignatureBytes>>20)
	}
	img, err := watermark.NormalizeImage(raw, "chữ ký")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if len(img.PNG) > maxSignaturePNG {
		return nil, fmt.Errorf("%w: chữ ký quá nhiều chi tiết, hãy ký gọn hơn", ErrInvalid)
	}
	if !signatureHasInk(img.PNG) {
		return nil, fmt.Errorf("%w: chữ ký trống, hãy ký vào khung", ErrInvalid)
	}
	return img.PNG, nil
}

func (s *service) receiptKeys() [][]byte {
	if len(s.receiptKey) == 0 {
		return nil
	}
	keys := [][]byte{s.receiptKey}
	keys = append(keys, s.receiptOldKeys...)
	return keys
}

// confirmReceipt kiểm dữ liệu khách nhập, chuẩn hoá chữ ký rồi để repo chụp danh
// sách ảnh và ký trong cùng giao dịch.
func (s *service) confirmReceipt(ctx context.Context, sh Share, name, note, sigB64, clientIP string) (Receipt, error) {
	if !sh.Receipt {
		return Receipt{}, ErrNotFound
	}
	if len(s.receiptKey) == 0 {
		return Receipt{}, errReceiptKeyMiss
	}
	name, err := cleanText("họ tên", name, maxAuthorRunes, false)
	if err != nil {
		return Receipt{}, err
	}
	if name == "" {
		return Receipt{}, fmt.Errorf("%w: họ tên không được rỗng", ErrInvalid)
	}
	note, err = cleanText("ghi chú", note, maxNoteRunes, true)
	if err != nil {
		return Receipt{}, err
	}
	sigPNG, err := decodeReceiptSignature(sigB64)
	if err != nil {
		return Receipt{}, err
	}
	if err := s.limit(ctx, sh.ID, hitKey("rcpt", sh.ID, clientIP), maxReceiptsClient); err != nil {
		return Receipt{}, err
	}
	rc := Receipt{
		ID: ids.New(), ShareID: sh.ID, SessionID: sh.SessionID, OwnerID: sh.OwnerID,
		Name: name, Note: note, SignaturePNG: sigPNG, ConfirmedAt: s.clock(),
	}
	key := s.receiptKey
	if err := s.repo.ConfirmReceipt(ctx, sh, &rc, maxReceiptPhotos, func(r *Receipt) error {
		return SignReceipt(key, r)
	}); err != nil {
		return Receipt{}, err
	}
	rc.Code = ReceiptCode(rc.ID, rc.Signature)
	return rc, nil
}

func cloneReceipt(r Receipt) Receipt {
	c := r
	c.Photos = append([]ReceiptPhoto(nil), r.Photos...)
	c.SignaturePNG = bytes.Clone(r.SignaturePNG)
	c.Signature = bytes.Clone(r.Signature)
	c.CodeHash = bytes.Clone(r.CodeHash)
	if r.ReopenedAt != nil {
		t := *r.ReopenedAt
		c.ReopenedAt = &t
	}
	return c
}

func receiptSummaryOf(r Receipt) *ReceiptSummary {
	return &ReceiptSummary{ID: r.ID, Name: r.Name, ConfirmedAt: r.ConfirmedAt, Count: r.Count}
}

func (s *service) hasReceiptKey() bool { return len(s.receiptKey) > 0 }
