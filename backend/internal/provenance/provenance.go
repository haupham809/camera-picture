// Package provenance ký và xác minh nguồn gốc ảnh JPEG do máy chủ kết xuất.
//
// Manifest nằm trong một đoạn APP3 riêng của JPEG, chữ ký là HMAC-SHA256 bằng
// khoá cấu hình phía máy chủ, và digest là SHA-256 trên RGB đã giải mã — không
// phải trên byte file — để sửa một pixel là phát hiện được, còn việc ghi lại
// metadata (EXIF/XMP) không làm mất hiệu lực.
//
// Không phải chứng nhận pháp lý hay C2PA: ai giữ khoá máy chủ đều ký được.
package provenance

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// Version của định dạng manifest.
	Version = 1
	// Algorithm là chữ ký duy nhất hiện hỗ trợ.
	Algorithm = "HMAC-SHA256"
	// DigestKind mô tả cách tính digest (xem digest.go).
	DigestKind = "pixels-rgb8-v1"
	// SegmentMarker là APP3 — trình xem ảnh bỏ qua đoạn lạ nên file vẫn mở bình thường.
	SegmentMarker = 0xE3
	// SegmentPrefix nhận dạng đoạn của ta giữa các APP3 khác.
	SegmentPrefix = "hfoto-provenance\x00"
	// MaxImageBytes là trần ảnh gửi lên xác minh (byte JPEG).
	MaxImageBytes = 32 << 20
)

// Các lý do ổn định mà endpoint trả về. Client đọc `reason`, không đọc `message`.
const (
	ReasonOK           = "ok"
	ReasonNoSignature  = "no_signature"
	ReasonBadSignature = "bad_signature"
	ReasonBadManifest  = "bad_manifest"
	ReasonModified     = "modified"
	ReasonCorrupt      = "corrupt"
)

var (
	ErrNoKey       = errors.New("chưa cấu hình khoá chữ ký nguồn gốc")
	ErrNotJPEG     = errors.New("không phải file JPEG")
	ErrCorruptJPEG = errors.New("JPEG hỏng hoặc cụt")
	ErrTooLarge    = errors.New("ảnh vượt quá giới hạn kích thước hoặc số pixel")
	ErrBadManifest = errors.New("manifest nguồn gốc hỏng")
)

// Manifest là nội dung đoạn APP3. Tên trường JSON ngắn để đoạn luôn vừa một APP.
type Manifest struct {
	Version    int    `json:"v"`
	Algorithm  string `json:"alg"`
	KeyID      string `json:"kid"`
	Studio     string `json:"studio,omitempty"`
	Session    string `json:"session,omitempty"`
	Image      string `json:"image,omitempty"`
	ExportedAt string `json:"exportedAt"`
	DigestKind string `json:"digestKind"`
	Digest     string `json:"digest"`
	Signature  string `json:"sig"`
}

// PublicManifest là phần công khai trả cho người gọi khi chữ ký hợp lệ.
type PublicManifest struct {
	Version    int    `json:"version"`
	Algorithm  string `json:"algorithm"`
	KeyID      string `json:"keyId"`
	Studio     string `json:"studio"`
	Session    string `json:"session"`
	Image      string `json:"image"`
	ExportedAt string `json:"exportedAt"`
	DigestKind string `json:"digestKind"`
	Digest     string `json:"digest"`
}

// VerifyResult là phản hồi của VerifyImage / endpoint xác minh.
type VerifyResult struct {
	Valid    bool            `json:"valid"`
	Reason   string          `json:"reason"`
	Message  string          `json:"message"`
	Manifest *PublicManifest `json:"manifest,omitempty"`
}

func result(reason, message string) VerifyResult {
	return VerifyResult{Valid: false, Reason: reason, Message: message}
}

type signingKey struct {
	secret []byte
	id     string
}

// Keyring giữ khoá hiện tại và các khoá cũ để xoay khoá mà không làm ảnh cũ
// mất hiệu lực. Khoá đầu tiên luôn dùng để ký ảnh mới; mọi khoá đều thử khi xác minh.
type Keyring struct {
	keys []signingKey
}

// ParseKey đọc khoá base64 đúng 32 byte (openssl rand -base64 32).
func ParseKey(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, ErrNoKey
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, errors.New("khoá chữ ký nguồn gốc không phải base64 hợp lệ")
	}
	if len(b) != 32 {
		return nil, fmt.Errorf("khoá chữ ký nguồn gốc phải đúng 32 byte, nhận %d", len(b))
	}
	return b, nil
}

// ParseKeyList đọc danh sách khoá cũ phân tách bằng dấu phẩy.
func ParseKeyList(raw string) ([][]byte, error) {
	var out [][]byte
	for _, part := range strings.Split(raw, ",") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		k, err := ParseKey(part)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, nil
}

// NewKeyring dựng bộ khoá. Khoá nào không đúng 32 byte là lỗi cấu hình, không
// đoán bừa một khoá yếu hơn.
func NewKeyring(current []byte, previous ...[]byte) (*Keyring, error) {
	if len(current) != 32 {
		return nil, fmt.Errorf("khoá chữ ký nguồn gốc phải đúng 32 byte, nhận %d", len(current))
	}
	k := &Keyring{}
	add := func(secret []byte) error {
		if len(secret) != 32 {
			return fmt.Errorf("khoá chữ ký nguồn gốc phải đúng 32 byte, nhận %d", len(secret))
		}
		c := append([]byte(nil), secret...)
		k.keys = append(k.keys, signingKey{secret: c, id: keyID(c)})
		return nil
	}
	if err := add(current); err != nil {
		return nil, err
	}
	for _, p := range previous {
		if err := add(p); err != nil {
			return nil, err
		}
	}
	return k, nil
}

// keyID không tiết lộ khoá: 8 ký tự hex đầu của SHA-256 có tách miền. Chỉ để
// biết khoá nào đã ký và khi xoay khoá.
func keyID(secret []byte) string {
	h := sha256.New()
	h.Write([]byte("hfoto-provenance-key-id-v1\x00"))
	h.Write(secret)
	return hex.EncodeToString(h.Sum(nil)[:4])
}

func (k *Keyring) Active() bool { return k != nil && len(k.keys) > 0 }

func (k *Keyring) KeyID() string {
	if !k.Active() {
		return ""
	}
	return k.keys[0].id
}

// signingInput cố định thứ tự trường và nhãn từng dòng để không phụ thuộc cách
// tuần tự hoá JSON, và để đổi chỗ hai trường không thành một chữ ký khác hợp lệ.
func signingInput(m Manifest) []byte {
	var b strings.Builder
	b.Grow(220)
	fmt.Fprintf(&b, "hfoto-provenance\nv=%d\nalg=%s\nkid=%s\nstudio=%s\nsession=%s\nimage=%s\nexportedAt=%s\ndigestKind=%s\ndigest=%s",
		m.Version, m.Algorithm, m.KeyID, m.Studio, m.Session, m.Image, m.ExportedAt, m.DigestKind, m.Digest)
	return []byte(b.String())
}

// Sign điền các trường cố định và chữ ký bằng khoá hiện tại.
func (k *Keyring) Sign(m *Manifest) error {
	if !k.Active() {
		return ErrNoKey
	}
	m.Version = Version
	m.Algorithm = Algorithm
	m.KeyID = k.keys[0].id
	m.DigestKind = DigestKind
	mac := hmac.New(sha256.New, k.keys[0].secret)
	mac.Write(signingInput(*m))
	m.Signature = base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return nil
}

// Verify kiểm cấu trúc và chữ ký bằng bất kỳ khoá nào trong bộ.
func (k *Keyring) Verify(m Manifest) bool {
	if !k.Active() || !validManifest(m) {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(m.Signature)
	if err != nil || len(sig) != sha256.Size {
		return false
	}
	for _, key := range k.keys {
		if subtle.ConstantTimeCompare([]byte(key.id), []byte(m.KeyID)) != 1 {
			continue
		}
		mac := hmac.New(sha256.New, key.secret)
		mac.Write(signingInput(m))
		return hmac.Equal(sig, mac.Sum(nil))
	}
	return false
}

// Build dựng và ký manifest cho một ảnh vừa kết xuất.
func (k *Keyring) Build(studio, sessionID, imageID string, exportedAt time.Time, digest string) (Manifest, error) {
	if !k.Active() {
		return Manifest{}, ErrNoKey
	}
	m := Manifest{
		Version:    Version,
		Algorithm:  Algorithm,
		KeyID:      k.KeyID(),
		Studio:     CleanStudio(studio),
		Session:    PublicCode(sessionID),
		Image:      PublicCode(imageID),
		ExportedAt: exportedAt.UTC().Format(time.RFC3339),
		DigestKind: DigestKind,
		Digest:     digest,
	}
	if err := k.Sign(&m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

func validManifest(m Manifest) bool {
	if m.Version != Version || m.Algorithm != Algorithm || m.DigestKind != DigestKind {
		return false
	}
	if !isShortCode(m.KeyID) {
		return false
	}
	if !utf8.ValidString(m.Studio) || !utf8.ValidString(m.Session) || !utf8.ValidString(m.Image) {
		return false
	}
	if utf8.RuneCountInString(m.Studio) > 100 {
		return false
	}
	for _, r := range m.Studio {
		if unicode.IsControl(r) || r == '\uFFFE' || r == '\uFFFF' {
			return false
		}
	}
	if m.Session != "" && !isShortCode(m.Session) {
		return false
	}
	if m.Image != "" && !isShortCode(m.Image) {
		return false
	}
	if _, err := time.Parse(time.RFC3339, m.ExportedAt); err != nil {
		return false
	}
	if len(m.Digest) != sha256.Size*2 || m.Digest != strings.ToLower(m.Digest) {
		return false
	}
	if b, err := hex.DecodeString(m.Digest); err != nil || len(b) != sha256.Size {
		return false
	}
	return m.Signature != ""
}

func isShortCode(s string) bool {
	if len(s) != 8 || s != strings.ToLower(s) {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// PublicCode rút UUID thành mã 8 hex không đảo ngược được: đủ để đối chiếu
// buổi/ảnh trong cùng studio, không đủ để tra cứu API (API đòi UUID đầy đủ và
// vẫn kiểm chủ sở hữu), và không lộ dữ liệu gì khác.
func PublicCode(id string) string {
	if id == "" {
		return ""
	}
	h := sha256.New()
	h.Write([]byte("hfoto-provenance-code-v1\x00"))
	h.Write([]byte(id))
	return hex.EncodeToString(h.Sum(nil)[:4])
}

// CleanStudio làm sạch tên studio lấy từ hồ sơ giao ảnh: bỏ ký tự điều khiển,
// cắt còn tối đa 100 ký tự để manifest luôn vừa một đoạn APP.
func CleanStudio(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	n := 0
	for _, r := range s {
		if !utf8.ValidRune(r) || unicode.IsControl(r) || r == '\uFFFE' || r == '\uFFFF' {
			continue
		}
		if n >= 100 {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// VerifyImage xác minh một file JPEG hoàn chỉnh và trả kết quả kèm lý do rõ.
func (k *Keyring) VerifyImage(data []byte) VerifyResult {
	m, found, err := Extract(data)
	if err != nil {
		if errors.Is(err, ErrNotJPEG) || errors.Is(err, ErrCorruptJPEG) {
			return result(ReasonCorrupt, "Không đọc được ảnh JPEG.")
		}
		return result(ReasonBadManifest, "Manifest nguồn gốc hỏng hoặc dùng phiên bản không hỗ trợ.")
	}
	if !found {
		if _, derr := DigestJPEG(data); derr != nil {
			return result(ReasonCorrupt, "Không đọc được ảnh JPEG.")
		}
		return result(ReasonNoSignature, "Ảnh không có chữ ký nguồn gốc.")
	}
	if !validManifest(m) {
		return result(ReasonBadManifest, "Manifest nguồn gốc hỏng hoặc dùng phiên bản không hỗ trợ.")
	}
	if !k.Verify(m) {
		return result(ReasonBadSignature, "Chữ ký nguồn gốc không hợp lệ hoặc thông tin nguồn gốc đã bị sửa.")
	}
	digest, derr := DigestJPEG(data)
	if derr != nil {
		return result(ReasonCorrupt, "Không đọc được ảnh JPEG.")
	}
	if subtle.ConstantTimeCompare([]byte(digest), []byte(m.Digest)) != 1 {
		return result(ReasonModified, "Ảnh đã bị sửa sau khi xuất: digest ảnh không còn khớp.")
	}
	return VerifyResult{
		Valid:   true,
		Reason:  ReasonOK,
		Message: "Ảnh hợp lệ: chữ ký nguồn gốc khớp và ảnh chưa bị sửa sau khi xuất.",
		Manifest: &PublicManifest{
			Version:    m.Version,
			Algorithm:  m.Algorithm,
			KeyID:      m.KeyID,
			Studio:     m.Studio,
			Session:    m.Session,
			Image:      m.Image,
			ExportedAt: m.ExportedAt,
			DigestKind: m.DigestKind,
			Digest:     m.Digest,
		},
	}
}
