package gallery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/notify"
	"github.com/hauph/camera/backend/internal/protocol"
)

// 16KB thừa cho mọi body hợp lệ của package này (nhận xét 1000 ký tự).
const maxBodyBytes = 16 << 10

const (
	// Cookie mở khoá album có mật khẩu; ngắn hạn.
	unlockCookie = "gallery_unlock"
	// Cookie phân biệt người xem để đếm lượt yêu thích; sống bằng link.
	viewerCookie = "gallery_viewer"

	codeRateLimited      = "rate_limited"
	codePasswordRequired = "password_required"
	codeWrongPassword    = "wrong_password"
	codeDownloadBusy     = "download_busy"
	codeStorageOffline   = "storage_offline"
)

// Deps là mọi thứ package cần từ bên ngoài.
type Deps struct {
	Repo Repo

	// DownloadURL cấp URL ngắn hạn mở được bằng một GET trần từ trình duyệt. Trả
	// ErrNoDirectURL khi nơi lưu trữ không làm được (Google Drive đòi header).
	DownloadURL func(ctx context.Context, ownerID, imageID string, tier protocol.AssetTier) (string, error)

	// Fetch đọc hộ JPEG khi DownloadURL trả ErrNoDirectURL. Là nil thì ảnh đó thành 404.
	Fetch func(ctx context.Context, ownerID, imageID string, tier protocol.AssetTier) ([]byte, error)

	// Render trả JPEG đã áp chỉnh sửa và đóng dấu. data nil nghĩa là ảnh này không có
	// gì để áp, cứ dùng DownloadURL. Hàm này là nil thì link có màu hoặc đóng dấu bị từ
	// chối lúc tạo.
	Render func(ctx context.Context, req RenderRequest) (data []byte, err error)

	// Open đọc file mà DownloadURL trỏ tới, để gửi cho khách tải về. Chỉ được gọi khi
	// Render không có gì để áp. Trả ErrUnavailable khi server không đọc được nơi lưu trữ
	// đó. Hàm này là nil thì link cho tải ảnh bị từ chối lúc tạo.
	Open func(ctx context.Context, ownerID, imageID string, tier protocol.AssetTier) (io.ReadCloser, error)

	// Print dựng một ảnh in cho gói lab: đúng tỉ lệ cỡ in, không đóng dấu. Nil thì
	// gói lab trả 501 not_configured.
	Print func(ctx context.Context, req PrintRequest) ([]byte, error)

	// TraceKey là khoá HMAC để suy ra mã truy vết vô hình cho từng link. Rỗng là tắt
	// nhúng dấu và tắt luôn endpoint xác minh. Đặt tối thiểu 16 byte.
	TraceKey []byte

	// ReceiptKey ký HMAC-SHA256 biên nhận giao ảnh (32 byte). Rỗng là tắt tính năng:
	// tạo link bật biên nhận bị từ chối, không có chữ ký bịa. ReceiptOldKeys là các
	// khoá trước để kiểm biên nhận cũ trong lúc xoay khoá.
	ReceiptKey     []byte
	ReceiptOldKeys [][]byte

	// WebhookKey xác thực HMAC-SHA256 của webhook cổng thanh toán (PAYMENT_WEBHOOK_KEY,
	// tối thiểu 16 byte). Rỗng là tắt: webhook trả 501, không nhận bừa.
	WebhookKey []byte
	// RecordAudit ghi một hoạt động (import đối soát, gắn thủ công) cho actorID. Nil thì bỏ qua.
	RecordAudit func(ctx context.Context, actorID, action, targetKind, targetID string)

	// PublicBaseURL là địa chỉ khách mở, ví dụ "https://anh.example.com". Lấy từ cấu
	// hình chứ KHÔNG suy ra từ header Host: Host do người gọi đặt, suy ra từ nó là
	// cho phép tạo link trỏ về tên miền của kẻ khác.
	PublicBaseURL string

	// ImageOrigins là các origin mà DownloadURL trả về, ví dụ "https://s3.example.com".
	// CSP img-src chỉ mở đúng những origin này.
	ImageOrigins []string

	// ClientIP lấy địa chỉ người xem để giới hạn tốc độ. Mặc định là RemoteAddr. Đứng
	// sau reverse proxy thì PHẢI cấp hàm đọc header mà proxy đó tự ghi; nếu không mọi
	// khách chung một địa chỉ. Đừng tin X-Forwarded-For khi không có proxy.
	ClientIP func(*http.Request) string

	Now         func() time.Time
	RequireAuth func(http.HandlerFunc) http.HandlerFunc
	UserID      func(context.Context) (string, bool)
	// Resolve đổi actor đã đăng nhập thành chủ tài khoản của request sau khi kiểm
	// quyền (studio). Nil nghĩa là actor thao tác trên tài khoản của chính mình.
	Resolve func(ctx context.Context, actorID, sessionID, shareID, action string) (ownerID string, err error)
	Log     *slog.Logger

	// Notify gửi thư thông báo đơn ở nền; nil là tắt im lặng, endpoint vẫn chạy như cũ.
	Notify *notify.Notifier
	// OwnerEmail trả email chủ studio để báo đơn mới; rỗng hoặc không hợp lệ thì bỏ qua.
	OwnerEmail func(ctx context.Context, ownerID string) string
}

// Hai hành động của route chủ album; chuỗi khớp với lớp authz của API.
const (
	AccessRead   = "read"
	AccessManage = "manage"
)

// PrintRequest là một ảnh trong gói lab: cắt về đúng tỉ lệ cỡ in, không đóng dấu.
type PrintRequest struct {
	OwnerID, ImageID  string
	WidthMM, HeightMM int
}

type RenderRequest struct {
	OwnerID, ImageID string
	Tier             protocol.AssetTier
	// Graded=false thì chỉ đóng dấu, giữ màu gốc.
	Graded    bool
	Watermark string
	// Logo là logo đã chụp vào link, chỉ có thông tin định vị (PNG để trống). Bên
	// dựng đọc ảnh qua Repo.ShareLogo lúc thật sự dựng, để ảnh trong cache không
	// phải kéo bytea từ cơ sở dữ liệu.
	Logo *ShareLogo
	// ShareID là link đang xem: có logo thì để đọc logo đã chụp vào link, còn khi
	// bật truy vết thì luôn có để bên dựng suy ra mã chìm của đúng link đó.
	ShareID string
	// Bulk: dựng hàng loạt cho ZIP, không được chiếm chỗ của khách đang xem.
	Bulk bool
}

type Handler struct {
	d       Deps
	svc     *service
	base    *url.URL
	origins map[string]bool
	csp     string
	csrf    *http.CrossOriginProtection
	zips    zipSlots
	stall   time.Duration
	// Truy vết ảnh rò rỉ: trần lượt theo chủ tài khoản và trần giải mã đồng thời để
	// một tài khoản không đốt hết CPU của máy chủ bằng ảnh lớn.
	trace      traceLimiter
	traceSlots chan struct{}
	// "Khách đang xem" sống trong RAM của tiến trình, không ghi DB.
	presence *presenceBoard
	// Gói lab: giới hạn số ZIP cùng lúc theo tiến trình và theo đơn (như ZIP album).
	lab labSlots
	// Webhook thanh toán: đếm lượt theo địa chỉ (băm) trong RAM.
	webhook webhookLimiter
}

// New kiểm tra cấu hình ngay lúc khởi động: một origin sai chính tả sẽ chỉ hiện ra
// thành "album trắng ảnh" trên máy khách, rất xa nguyên nhân.
func New(d Deps) (*Handler, error) {
	if d.Repo == nil || d.DownloadURL == nil || d.RequireAuth == nil || d.UserID == nil {
		return nil, errors.New("gallery: thiếu Repo, DownloadURL, RequireAuth hoặc UserID")
	}
	base, err := url.Parse(strings.TrimRight(d.PublicBaseURL, "/"))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" ||
		base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, fmt.Errorf("gallery: PublicBaseURL không hợp lệ: %q", d.PublicBaseURL)
	}
	if len(d.TraceKey) > 0 && len(d.TraceKey) < 16 {
		return nil, errors.New("gallery: TraceKey cần ít nhất 16 byte")
	}
	if len(d.ReceiptKey) > 0 && len(d.ReceiptKey) != 32 {
		return nil, errors.New("gallery: ReceiptKey phải đúng 32 byte")
	}
	for _, k := range d.ReceiptOldKeys {
		if len(k) != 32 {
			return nil, errors.New("gallery: ReceiptOldKeys có khoá không đúng 32 byte")
		}
	}
	if len(d.WebhookKey) > 0 && len(d.WebhookKey) < 16 {
		return nil, errors.New("gallery: WebhookKey cần ít nhất 16 byte")
	}
	h := &Handler{d: d, base: base, origins: map[string]bool{}, csrf: http.NewCrossOriginProtection(),
		zips: zipSlots{byShare: map[string]int{}}, stall: writeStall,
		trace: traceLimiter{hits: map[string]traceHit{}}, traceSlots: make(chan struct{}, traceConcurrency),
		presence: newPresenceBoard(), lab: newLabSlots(), webhook: webhookLimiter{hits: map[string]webhookHit{}}}
	var list []string
	for _, o := range d.ImageOrigins {
		n, err := normalizeOrigin(o)
		if err != nil {
			return nil, err
		}
		if !h.origins[n] {
			h.origins[n] = true
			list = append(list, n)
		}
	}
	h.csp = pageCSP(list)
	// Sau proxy, Host tới tay ta có thể đã bị viết lại; origin công khai vẫn là ta.
	if err := h.csrf.AddTrustedOrigin(base.Scheme + "://" + base.Host); err != nil {
		return nil, fmt.Errorf("gallery: PublicBaseURL: %w", err)
	}
	if h.d.Now == nil {
		h.d.Now = time.Now
	}
	if h.d.Log == nil {
		h.d.Log = slog.New(slog.DiscardHandler)
	}
	if h.d.ClientIP == nil {
		h.d.ClientIP = remoteIP
	}
	h.svc = &service{repo: d.Repo, now: h.d.Now, cost: bcryptCost, canRender: d.Render != nil, canDownload: d.Open != nil,
		receiptKey: d.ReceiptKey, receiptOldKeys: d.ReceiptOldKeys, notify: d.Notify}
	return h, nil
}

// normalizeOrigin chỉ nhận scheme://host[:port]. Chuỗi này đi thẳng vào header CSP,
// nên một dấu cách hay dấu chấm phẩy lọt vào là thêm được cả một chỉ thị.
func normalizeOrigin(o string) (string, error) {
	u, err := url.Parse(strings.TrimRight(o, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(u.Host, " ;,'\"*") {
		return "", fmt.Errorf("gallery: ImageOrigins không hợp lệ: %q", o)
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" && (u.Scheme != "http" || port != "80") && (u.Scheme != "https" || port != "443") {
		host += ":" + port
	}
	return u.Scheme + "://" + host, nil
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/sessions/{sessionID}/shares", h.owner(AccessManage, h.createShare))
	mux.HandleFunc("GET /v1/sessions/{sessionID}/shares", h.owner(AccessRead, h.listShares))
	mux.HandleFunc("DELETE /v1/shares/{shareID}", h.owner(AccessManage, h.revokeShare))
	mux.HandleFunc("GET /v1/shares/{shareID}/feedback", h.owner(AccessRead, h.feedback))
	mux.HandleFunc("GET /v1/shares/{shareID}/insights", h.owner(AccessRead, h.ownerInsights))
	mux.HandleFunc("GET /v1/shares/{shareID}/submissions", h.owner(AccessRead, h.submissions))
	mux.HandleFunc("POST /v1/shares/{shareID}/submissions/{submissionID}/reopen", h.owner(AccessManage, h.reopenSubmission))
	mux.HandleFunc("GET /v1/shares/{shareID}/receipts", h.owner(AccessRead, h.receipts))
	mux.HandleFunc("POST /v1/shares/{shareID}/receipts/{receiptID}/reopen", h.owner(AccessManage, h.reopenReceipt))
	mux.HandleFunc("GET /v1/shares/{shareID}/receipt/pdf", h.owner(AccessRead, h.ownerReceiptPDF))
	mux.HandleFunc("GET /v1/me/photo-orders", h.owner(AccessRead, h.getOrderSettings))
	mux.HandleFunc("PUT /v1/me/photo-orders", h.owner(AccessManage, h.putOrderSettings))
	mux.HandleFunc("GET /v1/sessions/{sessionID}/photo-orders", h.owner(AccessRead, h.sessionOrders))
	mux.HandleFunc("GET /v1/shares/{shareID}/photo-orders", h.owner(AccessRead, h.shareOrders))
	mux.HandleFunc("GET /v1/shares/{shareID}/photo-orders/{orderID}", h.owner(AccessRead, h.orderDetail))
	mux.HandleFunc("POST /v1/shares/{shareID}/photo-orders/{orderID}/status", h.owner(AccessManage, h.setOrderStatus))
	mux.HandleFunc("PUT /v1/shares/{shareID}/photo-orders/{orderID}/paid", h.owner(AccessManage, h.setOrderPaid))
	mux.HandleFunc("GET /v1/shares/{shareID}/photo-orders/{orderID}/lab.zip", h.owner(AccessRead, h.orderLabZip))
	mux.HandleFunc("GET /v1/shares/{shareID}/photo-orders/{orderID}/sheet.csv", h.owner(AccessRead, h.orderSheetCSV))
	mux.HandleFunc("GET /v1/shares/{shareID}/photo-orders/{orderID}/sheet.pdf", h.owner(AccessRead, h.orderSheetPDF))
	mux.HandleFunc("GET /v1/me/photo-payments", h.owner(AccessRead, h.listPayments))
	mux.HandleFunc("GET /v1/me/photo-payments/orders", h.owner(AccessRead, h.pendingPaymentOrders))
	mux.HandleFunc("POST /v1/me/photo-payments/import", h.owner(AccessManage, h.importPayments))
	mux.HandleFunc("POST /v1/me/photo-payments/{paymentID}/match", h.owner(AccessManage, h.matchPayment))
	mux.HandleFunc("POST /v1/payment-webhook", h.public(h.paymentWebhook))
	mux.HandleFunc("GET /v1/me/watermark-logo", h.owner(AccessRead, h.getLogo))
	mux.HandleFunc("PUT /v1/me/watermark-logo", h.owner(AccessManage, h.putLogo))
	mux.HandleFunc("DELETE /v1/me/watermark-logo", h.owner(AccessManage, h.deleteLogo))
	mux.HandleFunc("GET /v1/me/album-branding", h.owner(AccessRead, h.getBranding))
	mux.HandleFunc("PUT /v1/me/album-branding", h.owner(AccessManage, h.putBranding))
	mux.HandleFunc("DELETE /v1/me/album-branding", h.owner(AccessManage, h.deleteBranding))
	mux.HandleFunc("PUT /v1/me/album-branding/logo", h.owner(AccessManage, h.putBrandingImage(BrandingLogoKind)))
	mux.HandleFunc("DELETE /v1/me/album-branding/logo", h.owner(AccessManage, h.deleteBrandingImage(BrandingLogoKind)))
	mux.HandleFunc("PUT /v1/me/album-branding/cover", h.owner(AccessManage, h.putBrandingImage(BrandingCoverKind)))
	mux.HandleFunc("DELETE /v1/me/album-branding/cover", h.owner(AccessManage, h.deleteBrandingImage(BrandingCoverKind)))
	mux.HandleFunc("POST /v1/leak-trace", h.owner(AccessManage, h.traceImage))

	mux.HandleFunc("GET /g/{token}", h.public(h.page))
	mux.HandleFunc("GET /g/{token}/info", h.public(h.info))
	mux.HandleFunc("POST /g/{token}/unlock", h.public(h.unlock))
	mux.HandleFunc("GET /g/{token}/photos", h.public(h.photos))
	mux.HandleFunc("GET /g/{token}/live", h.public(h.live))
	mux.HandleFunc("GET /g/{token}/photos/{imageID}/image/{tier}", h.public(h.image))
	mux.HandleFunc("GET /g/{token}/branding/logo", h.public(h.brandingImage(BrandingLogoKind)))
	mux.HandleFunc("GET /g/{token}/branding/cover", h.public(h.brandingImage(BrandingCoverKind)))
	mux.HandleFunc("GET /g/{token}/photos/{imageID}/download", h.public(h.downloadPhoto))
	mux.HandleFunc("GET /g/{token}/download", h.public(h.downloadZip))
	mux.HandleFunc("PUT /g/{token}/photos/{imageID}/favourite", h.public(h.favourite(true)))
	mux.HandleFunc("DELETE /g/{token}/photos/{imageID}/favourite", h.public(h.favourite(false)))
	mux.HandleFunc("GET /g/{token}/photos/{imageID}/comments", h.public(h.comments))
	mux.HandleFunc("POST /g/{token}/photos/{imageID}/comments", h.public(h.addComment))
	mux.HandleFunc("POST /g/{token}/submission", h.public(h.submit))
	mux.HandleFunc("POST /g/{token}/receipt", h.public(h.confirmReceipt))
	mux.HandleFunc("GET /g/{token}/receipt/pdf", h.public(h.guestReceiptPDF))
	mux.HandleFunc("POST /g/{token}/orders/quote", h.public(h.quoteOrder))
	mux.HandleFunc("POST /g/{token}/orders", h.public(h.createOrder))
	mux.HandleFunc("GET /g/{token}/orders/{code}", h.public(h.guestOrder))
	mux.HandleFunc("POST /g/{token}/insights", h.public(h.recordInsights))
	mux.HandleFunc("POST /g/{token}/presence", h.public(h.presencePing))
	// Bắt mọi thứ còn lại dưới /g/, nếu không 404 mặc định của mux sẽ thiếu các header
	// no-store/no-referrer và trông khác với 404 của link sai.
	mux.HandleFunc("/g/", h.public(func(http.ResponseWriter, *http.Request) error { return ErrNotFound }))
}

// ---- phía chủ album ----

func (h *Handler) owner(action string, next func(w http.ResponseWriter, r *http.Request, userID string) error) http.HandlerFunc {
	return h.d.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		// Phản hồi tạo link chứa token; không để proxy hay URLCache của iOS giữ lại.
		w.Header().Set("Cache-Control", "no-store")
		uid, ok := h.d.UserID(r.Context())
		if !ok {
			fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
			return
		}
		if h.d.Resolve != nil {
			ownerID, err := h.d.Resolve(r.Context(), uid, r.PathValue("sessionID"), r.PathValue("shareID"), action)
			if err != nil {
				h.fail(w, r, err)
				return
			}
			uid = ownerID
		}
		if err := next(w, r, uid); err != nil {
			h.fail(w, r, err)
		}
	})
}

type createRequest struct {
	Title         string                `json:"title"`
	ExpiresInDays *int                  `json:"expiresInDays"`
	Password      string                `json:"password"`
	MinRating     int                   `json:"minRating"`
	FlaggedOnly   bool                  `json:"flaggedOnly"`
	ShowFilenames bool                  `json:"showFilenames"`
	Graded        bool                  `json:"graded"`
	Watermark     string                `json:"watermark"`
	AllowDownload bool                  `json:"allowDownload"`
	WatermarkLogo *watermarkLogoRequest `json:"watermarkLogo"`
	Selection     *selectionRequest     `json:"selection"`
	Live          bool                  `json:"live"`
	Receipt       bool                  `json:"receipt"`
	Orders        bool                  `json:"orders"`
}

type createResponse struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func (h *Handler) createShare(w http.ResponseWriter, r *http.Request, uid string) error {
	var req createRequest
	// Mọi trường đều tuỳ chọn nên body rỗng nghĩa là "dùng mặc định".
	if err := decode(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	sh, token, err := h.svc.createShare(r.Context(), uid, r.PathValue("sessionID"), createInput(req))
	if err != nil {
		return err
	}
	respond(w, http.StatusCreated, createResponse{
		ID: sh.ID, URL: h.base.String() + "/g/" + token, Token: token, ExpiresAt: sh.ExpiresAt,
	})
	return nil
}

type sharePayload struct {
	ID             string       `json:"id"`
	Title          string       `json:"title"`
	CreatedAt      time.Time    `json:"createdAt"`
	ExpiresAt      time.Time    `json:"expiresAt"`
	RevokedAt      *time.Time   `json:"revokedAt,omitempty"`
	Active         bool         `json:"active"`
	HasPassword    bool         `json:"hasPassword"`
	MinRating      int          `json:"minRating"`
	FlaggedOnly    bool         `json:"flaggedOnly"`
	ShowFilenames  bool         `json:"showFilenames"`
	Graded         bool         `json:"graded"`
	Watermark      string       `json:"watermark,omitempty"`
	HasLogo        bool         `json:"hasLogo"`
	WatermarkLogo  *logoPayload `json:"watermarkLogo,omitempty"`
	AllowDownload  bool         `json:"allowDownload"`
	Live           bool         `json:"live"`
	PhotoCount     int          `json:"photoCount"`
	FavouriteCount int          `json:"favouriteCount"`
	CommentCount   int          `json:"commentCount"`

	Receipt        bool            `json:"receipt,omitempty"`
	ReceiptSummary *receiptSummary `json:"receiptSummary,omitempty"`
	Orders         bool            `json:"orders,omitempty"`

	Selection  *selectionPayload  `json:"selection,omitempty"`
	Submission *submissionSummary `json:"submission,omitempty"`
}

func (h *Handler) listShares(w http.ResponseWriter, r *http.Request, uid string) error {
	list, err := h.d.Repo.SharesOfSession(r.Context(), uid, r.PathValue("sessionID"))
	if err != nil {
		return err
	}
	out := make([]sharePayload, 0, len(list))
	for _, s := range list {
		out = append(out, sharePayload{
			ID: s.ID, Title: s.Title, CreatedAt: s.CreatedAt, ExpiresAt: s.ExpiresAt, RevokedAt: s.RevokedAt,
			Active: s.active(h.d.Now()), HasPassword: len(s.PasswordHash) > 0,
			MinRating: s.MinRating, FlaggedOnly: s.FlaggedOnly, ShowFilenames: s.ShowFilenames,
			Graded: s.Graded, Watermark: s.Watermark, HasLogo: s.Logo != nil, WatermarkLogo: toLogoPayload(s.Logo),
			AllowDownload: s.AllowDownload, Live: s.Live, Receipt: s.Receipt, ReceiptSummary: toReceiptSummary(s.ReceiptSummary),
			Orders:     s.Orders,
			PhotoCount: s.Photos, FavouriteCount: s.Favourites, CommentCount: s.Comments,
			Selection: toSelectionPayload(s.Share), Submission: toSubmissionSummary(s.Submission),
		})
	}
	respond(w, http.StatusOK, map[string]any{"shares": out})
	return nil
}

func (h *Handler) revokeShare(w http.ResponseWriter, r *http.Request, uid string) error {
	if err := h.d.Repo.RevokeShare(r.Context(), uid, r.PathValue("shareID"), h.svc.clock()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type commentPayload struct {
	ImageID   string    `json:"imageId"`
	Author    string    `json:"author"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
}

func toComments(in []Comment) []commentPayload {
	out := make([]commentPayload, 0, len(in))
	for _, c := range in {
		out = append(out, commentPayload{c.ImageID, c.Author, c.Text, c.CreatedAt})
	}
	return out
}

func (h *Handler) feedback(w http.ResponseWriter, r *http.Request, uid string) error {
	fb, err := h.d.Repo.Feedback(r.Context(), uid, r.PathValue("shareID"))
	if err != nil {
		return err
	}
	type fav struct {
		ImageID string `json:"imageId"`
		Count   int    `json:"count"`
	}
	favs := make([]fav, 0, len(fb.Favourites))
	for _, f := range fb.Favourites {
		favs = append(favs, fav(f))
	}
	respond(w, http.StatusOK, map[string]any{"favourites": favs, "comments": toComments(fb.Comments)})
	return nil
}

// ---- phía khách ----

// public đặt header bảo vệ cho MỌI phản hồi dưới /g/, kể cả lỗi, và chặn request
// ghi từ trang khác.
//
// Chống CSRF dựa trên Sec-Fetch-Site/Origin (http.CrossOriginProtection) cộng với
// cookie SameSite=Strict. Không cần token CSRF riêng: kẻ tấn công còn phải biết
// token 256 bit của link thì mới dựng được URL.
func (h *Handler) public(next func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Cache-Control", "no-store")
		// Link nằm ngay trong URL. Không có no-referrer thì token sẽ rò sang log của
		// nơi lưu ảnh ở mỗi lần tải ảnh.
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("X-Robots-Tag", "noindex, nofollow, noarchive, noimageindex")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Cross-Origin-Opener-Policy", "same-origin")
		hd.Set("Cross-Origin-Resource-Policy", "same-origin")
		hd.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		hd.Set("Content-Security-Policy", h.csp)

		if err := h.csrf.Check(r); err != nil {
			fail(w, http.StatusForbidden, protocol.ErrCodeForbidden, "yêu cầu đến từ trang khác")
			return
		}
		if err := next(w, r); err != nil {
			h.fail(w, r, err)
		}
	}
}

// page trả vỏ HTML tĩnh, giống hệt nhau cho mọi link hợp lệ kể cả link có mật khẩu.
// Tiêu đề album chỉ đến sau, qua /info, nên trang không ghép chuỗi nào vào HTML.
func (h *Handler) page(w http.ResponseWriter, r *http.Request) error {
	if _, err := h.svc.lookup(r.Context(), r.PathValue("token")); err != nil {
		return err
	}
	lang := guestLang(r)
	hdr := w.Header()
	hdr.Set("Content-Language", lang)
	hdr.Add("Vary", "Accept-Language")
	writeHTML(w, http.StatusOK, pageFor(lang))
	return nil
}

func (h *Handler) open(r *http.Request) (Share, error) {
	return h.svc.open(r.Context(), r.PathValue("token"), cookieValue(r, unlockCookie))
}

func (h *Handler) info(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.open(r)
	if errors.Is(err, ErrLocked) {
		// 200 chứ không 401: "đang khoá" là câu trả lời bình thường cho câu hỏi này.
		respond(w, http.StatusOK, map[string]any{"locked": true})
		return nil
	}
	if err != nil {
		return err
	}
	viewer, err := h.ensureViewer(w, r, sh)
	if err != nil {
		return err
	}
	total, favs, err := h.d.Repo.CountPhotos(r.Context(), sh, viewer)
	if err != nil {
		return err
	}
	branding, err := h.publicBranding(r.Context(), sh.OwnerID)
	if err != nil {
		return err
	}
	out := map[string]any{
		"locked": false, "title": sh.Title, "expiresAt": sh.ExpiresAt,
		"total": total, "favourites": favs, "download": sh.AllowDownload, "live": sh.Live,
		"branding": branding,
	}
	if err := h.selectionInfo(r.Context(), sh, viewer, out); err != nil {
		return err
	}
	if err := h.receiptInfo(r.Context(), sh, out); err != nil {
		return err
	}
	if err := h.ordersInfo(r.Context(), sh, out); err != nil {
		return err
	}
	respond(w, http.StatusOK, out)
	return nil
}

func (h *Handler) unlock(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Password string `json:"password"`
	}
	if err := decode(w, r, &req); err != nil {
		return err
	}
	tok, exp, err := h.svc.unlock(r.Context(), r.PathValue("token"), req.Password, h.d.ClientIP(r))
	if err != nil {
		return err
	}
	h.setCookie(w, r, unlockCookie, tok, exp)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type photoPayload struct {
	ID        string `json:"id"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
	Favourite bool   `json:"favourite"`
	Submitted bool   `json:"submitted,omitempty"`
	Comments  int    `json:"comments"`
	Filename  string `json:"filename,omitempty"`
}

func (h *Handler) photos(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.open(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	after, err := decodeCursor(q.Get("cursor"))
	if err != nil {
		return err
	}
	limit := defaultPageSize
	if v := q.Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 {
			return fmt.Errorf("%w: limit phải là số nguyên dương", ErrInvalid)
		}
		limit = min(limit, maxPageSize)
	}
	// Xin dư một ảnh để biết còn trang sau hay không mà không phải đếm.
	list, err := h.d.Repo.Photos(r.Context(), sh, viewerHash(r), PhotoQuery{
		After: after, Limit: limit + 1, FavouritesOnly: q.Get("favourites") == "1", SubmittedOnly: q.Get("submitted") == "1",
	})
	if err != nil {
		return err
	}
	next := ""
	if len(list) > limit {
		list = list[:limit]
		next = encodeCursor(list[limit-1])
	}
	respond(w, http.StatusOK, map[string]any{"photos": photosPayload(sh, list), "next": next})
	return nil
}

func photosPayload(sh Share, list []Photo) []photoPayload {
	out := make([]photoPayload, 0, len(list))
	for _, p := range list {
		v := photoPayload{ID: p.ID, Width: p.Width, Height: p.Height, Favourite: p.Favourite, Submitted: p.Submitted, Comments: p.Comments}
		if sh.ShowFilenames {
			v.Filename = p.Filename
		}
		out = append(out, v)
	}
	return out
}

// live trả ảnh mới lọt qua bộ lọc cho trang khách ở chế độ trực tiếp. Không có ảnh
// nào lọt bộ lọc thì nơi đây cũng rỗng: dùng chung Repo.Live với định nghĩa
// "ảnh khách được thấy" của Photos.
//
// Thiếu `after` = chỉ hỏi mốc ban đầu (không kèm ảnh). Có `after` (kể cả rỗng) =
// lấy ảnh sau mốc đó; cursor trả về là mốc cho lần hỏi kế tiếp.
func (h *Handler) live(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.open(r)
	if err != nil {
		return err
	}
	// Link không bật trực tiếp hành xử như không tồn tại, không lộ ra là có cờ.
	if !sh.Live {
		return ErrNotFound
	}
	q := r.URL.Query()
	snapshot := !q.Has("after")
	var after *Cursor
	if !snapshot {
		if after, err = decodeCursor(q.Get("after")); err != nil {
			return err
		}
	}
	limit := 100
	if v := q.Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 {
			return fmt.Errorf("%w: limit phải là số nguyên dương", ErrInvalid)
		}
		limit = min(limit, maxPageSize)
	}
	page, err := h.d.Repo.Live(r.Context(), sh, viewerHash(r), LiveQuery{Snapshot: snapshot, After: after, Limit: limit + 1})
	if err != nil {
		return err
	}
	more := false
	if len(page.Photos) > limit {
		page.Photos = page.Photos[:limit]
		more = true
	}
	cursor := page.Cursor
	if !snapshot {
		cursor = q.Get("after")
		if len(page.Photos) > 0 {
			cursor = encodeCursor(page.Photos[len(page.Photos)-1])
		}
	}
	respond(w, http.StatusOK, map[string]any{
		"photos": photosPayload(sh, page.Photos), "total": page.Total, "cursor": cursor, "more": more,
	})
	return nil
}

// image chuyển hướng tới URL ngắn hạn thay vì nhét URL vào JSON: khách mở trang cả
// tối thì URL trong JSON đã hết hạn từ lâu, còn chuyển hướng thì mỗi lần tải lại
// đều kiểm tra link còn hiệu lực và ký URL mới.
func (h *Handler) image(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.open(r)
	if err != nil {
		return err
	}
	tier, ok := publicTier(r.PathValue("tier"))
	if !ok {
		return ErrNotFound
	}
	p, err := h.d.Repo.Photo(r.Context(), sh, r.PathValue("imageID"))
	if err != nil {
		return err
	}
	tier = pickTier(p, tier)
	data, err := h.rendered(r.Context(), sh, p, tier, false)
	if err != nil {
		return err
	}
	if data != nil {
		writeJPEG(w, data)
		return nil
	}
	raw, err := h.d.DownloadURL(r.Context(), sh.OwnerID, p.ID, tier)
	if errors.Is(err, ErrNoDirectURL) && h.d.Fetch != nil {
		data, err := h.d.Fetch(r.Context(), sh.OwnerID, p.ID, tier)
		if err != nil {
			return err
		}
		writeJPEG(w, data)
		return nil
	}
	if err != nil {
		return err
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("DownloadURL trả URL không phân tích được")
	}
	origin, err := normalizeOrigin(u.Scheme + "://" + u.Host)
	if err != nil || !h.origins[origin] {
		// Trình duyệt sẽ chặn âm thầm vì CSP; báo ở đây để người vận hành thấy.
		return fmt.Errorf("DownloadURL trả origin %q không có trong ImageOrigins", origin)
	}
	w.Header().Set("Location", raw)
	w.WriteHeader(http.StatusFound)
	return nil
}

// rendered trả ảnh đã áp màu và đóng dấu theo link, hoặc nil khi link và ảnh không có gì
// để áp. Xem và tải đều đi qua đây để hai đường không bao giờ cho ra ảnh khác nhau.
func (h *Handler) rendered(ctx context.Context, sh Share, p Photo, tier protocol.AssetTier, bulk bool) ([]byte, error) {
	marked := sh.Watermark != "" || sh.Logo != nil
	// Chỉ ảnh preview mang dấu chìm; thumbnail bỏ qua vì lưới album tải hàng trăm
	// ảnh nhỏ và dấu cần ảnh đủ lớn mới đọc chắc. Bản tải về cũng dùng tier preview.
	traced := len(h.d.TraceKey) > 0 && tier == protocol.TierPreview
	if !sh.Graded && !marked && !traced {
		return nil, nil
	}
	if h.d.Render == nil {
		// Link tạo từ lúc server còn bật tính năng, hoặc đang bật truy vết mà thiếu
		// đường dựng. Trả ảnh gốc ở đây là phát ảnh chưa đóng dấu cho khách.
		return nil, ErrUnavailable
	}
	req := RenderRequest{
		OwnerID: sh.OwnerID, ImageID: p.ID, Tier: tier, Graded: sh.Graded, Watermark: sh.Watermark, Bulk: bulk,
	}
	if sh.Logo != nil {
		req.Logo = sh.Logo
	}
	if traced || sh.Logo != nil {
		req.ShareID = sh.ID
	}
	data, err := h.d.Render(ctx, req)
	if err == nil && data == nil && (marked || traced) {
		return nil, errors.New("Render không trả ảnh nào cho link có đóng dấu hoặc truy vết")
	}
	return data, err
}

func writeJPEG(w http.ResponseWriter, data []byte) {
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

// errNoViewer: không tự cấp danh tính ở các đường ghi. Trình duyệt chặn cookie sẽ thành
// một người mới ở mỗi lần bấm, đếm sai và không bao giờ bỏ chọn được.
var errNoViewer = fmt.Errorf("%w: trình duyệt đang chặn cookie nên không lưu được lựa chọn", ErrInvalid)

func (h *Handler) favourite(on bool) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		sh, err := h.open(r)
		if err != nil {
			return err
		}
		viewer := viewerHash(r)
		if viewer == nil {
			return errNoViewer
		}
		if err := h.svc.setFavourite(r.Context(), sh, r.PathValue("imageID"), viewer, on, h.d.ClientIP(r)); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

func (h *Handler) comments(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.open(r)
	if err != nil {
		return err
	}
	p, err := h.d.Repo.Photo(r.Context(), sh, r.PathValue("imageID"))
	if err != nil {
		return err
	}
	list, err := h.d.Repo.Comments(r.Context(), sh.ID, p.ID)
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, map[string]any{"comments": toComments(list)})
	return nil
}

func (h *Handler) addComment(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.open(r)
	if err != nil {
		return err
	}
	var req struct {
		Author string `json:"author"`
		Text   string `json:"text"`
	}
	if err := decode(w, r, &req); err != nil {
		return err
	}
	c, err := h.svc.addComment(r.Context(), sh, r.PathValue("imageID"), req.Author, req.Text, h.d.ClientIP(r))
	if err != nil {
		return err
	}
	respond(w, http.StatusCreated, toComments([]Comment{c})[0])
	return nil
}

// ---- cookie ----

func (h *Handler) setCookie(w http.ResponseWriter, r *http.Request, name, value string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value,
		// Path theo từng link: mở hai album cùng lúc không đè cookie của nhau.
		Path: h.base.Path + "/g/" + r.PathValue("token"),
		// Max-Age chứ không Expires: Expires so với đồng hồ của máy khách, máy chạy sai
		// giờ sẽ vứt cookie ngay lập tức và khách kẹt ở màn hình mật khẩu.
		MaxAge:   max(1, int(exp.Sub(h.d.Now()).Seconds())),
		HttpOnly: true,
		Secure:   h.base.Scheme == "https",
		// Strict dùng được dù khách bấm link từ Zalo: trang là vỏ tĩnh không cần
		// cookie, còn mọi request sau đó đều cùng site.
		SameSite: http.SameSiteStrictMode,
	})
}

func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

// viewerHash trả nil khi chưa có danh tính người xem.
func viewerHash(r *http.Request) []byte {
	v := cookieValue(r, viewerCookie)
	if !validToken(v) {
		return nil
	}
	return hashToken(v)
}

func (h *Handler) ensureViewer(w http.ResponseWriter, r *http.Request, sh Share) ([]byte, error) {
	if v := viewerHash(r); v != nil {
		return v, nil
	}
	tok, err := newToken()
	if err != nil {
		return nil, err
	}
	h.setCookie(w, r, viewerCookie, tok, sh.ExpiresAt)
	return hashToken(tok), nil
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ---- JSON ----

func decode(w http.ResponseWriter, r *http.Request, dst any) error {
	ct := r.Header.Get("Content-Type")
	if mt, _, err := mime.ParseMediaType(ct); ct != "" && (err != nil || mt != "application/json") {
		return fmt.Errorf("%w: cần Content-Type application/json", ErrInvalid)
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: thiếu nội dung: %w", ErrInvalid, io.EOF)
	}
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if dec.More() {
		return fmt.Errorf("%w: thừa dữ liệu sau JSON", ErrInvalid)
	}
	return nil
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func fail(w http.ResponseWriter, status int, code, msg string) {
	respond(w, status, protocol.ErrorResponse{Code: code, Message: msg})
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if re, ok := asRate(err); ok {
		secs := max(1, int(re.retryAfter.Round(time.Second)/time.Second))
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		fail(w, http.StatusTooManyRequests, codeRateLimited, "bạn thử quá nhiều lần, hãy đợi ít phút rồi thử lại")
		return
	}
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrUnavailable):
		// Người mở link hỏng bằng trình duyệt cần một trang đọc được; script cần JSON.
		if strings.HasPrefix(r.URL.Path, "/g/") && strings.Contains(r.Header.Get("Accept"), "text/html") {
			lang := guestLang(r)
			hdr := w.Header()
			hdr.Set("Content-Language", lang)
			hdr.Add("Vary", "Accept-Language")
			writeHTML(w, http.StatusNotFound, notFoundFor(lang))
			return
		}
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
	case errors.Is(err, ErrStorageOffline):
		fail(w, http.StatusServiceUnavailable, codeStorageOffline, ErrStorageOffline.Error())
	case errors.Is(err, errTraceOff), errors.Is(err, errReceiptKeyMiss), errors.Is(err, errOrderPrintOff),
		errors.Is(err, errPaymentWebhookOff):
		fail(w, http.StatusNotImplemented, protocol.ErrCodeNotConfigured, err.Error())
	case errors.Is(err, errInvalidSignature):
		fail(w, http.StatusUnauthorized, codeInvalidSignature, err.Error())
	case errors.Is(err, errPaymentTooLarge):
		fail(w, http.StatusRequestEntityTooLarge, codePayloadTooLarge, err.Error())
	case errors.Is(err, ErrLocked):
		fail(w, http.StatusUnauthorized, codePasswordRequired, ErrLocked.Error())
	case errors.Is(err, ErrWrongPassword):
		fail(w, http.StatusUnauthorized, codeWrongPassword, ErrWrongPassword.Error())
	case errors.Is(err, ErrForbidden):
		fail(w, http.StatusForbidden, protocol.ErrCodeForbidden, err.Error())
	case errors.Is(err, errDownloadOff), errors.Is(err, ErrSelectionOff):
		fail(w, http.StatusForbidden, protocol.ErrCodeForbidden, err.Error())
	case errors.Is(err, ErrOrdersClosed):
		fail(w, http.StatusConflict, codePhotoOrdersClosed, ErrOrdersClosed.Error())
	case errors.Is(err, ErrOrderState):
		fail(w, http.StatusConflict, codePhotoOrderState, ErrOrderState.Error())
	case errors.Is(err, ErrPaymentState):
		fail(w, http.StatusConflict, codePhotoPaymentState, ErrPaymentState.Error())
	case errors.Is(err, ErrSelectionLocked):
		fail(w, http.StatusConflict, codeSelectionLocked, ErrSelectionLocked.Error())
	case errors.Is(err, ErrReceiptExists):
		fail(w, http.StatusConflict, codeReceiptExists, ErrReceiptExists.Error())
	case errors.Is(err, ErrReceiptTampered):
		fail(w, http.StatusConflict, codeReceiptInvalid, ErrReceiptTampered.Error())
	case errors.Is(err, ErrSelectionChanged):
		fail(w, http.StatusConflict, codeSelectionChanged, ErrSelectionChanged.Error())
	case errors.As(err, new(overLimitError)):
		fail(w, http.StatusConflict, codeSelectionOverLimit, err.Error())
	case errors.Is(err, errDownloadBusy):
		w.Header().Set("Retry-After", strconv.Itoa(int(busyRetryAfter/time.Second)))
		fail(w, http.StatusTooManyRequests, codeDownloadBusy, errDownloadBusy.Error())
	case errors.Is(err, ErrInvalid):
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
	case errors.Is(err, ErrLimit):
		fail(w, http.StatusConflict, protocol.ErrCodeConflict, ErrLimit.Error())
	default:
		// Ghi route chứ KHÔNG ghi r.URL: đường dẫn chứa token, và log thường được
		// nhiều người đọc hơn cơ sở dữ liệu.
		if !errors.Is(err, context.Canceled) {
			h.d.Log.Error("lỗi gallery", "route", r.Pattern, "err", err)
		}
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
	}
}
