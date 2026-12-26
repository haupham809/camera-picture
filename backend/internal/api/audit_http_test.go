package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/hauph/camera/backend/internal/audit"
	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store/memory"
)

// auditTick trả đồng hồ tăng dần cho audit.Service để thứ tự sự kiện trong test
// không phụ thuộc độ phân giải của time.Now.
func auditTick() func() time.Time {
	base := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	var n int
	return func() time.Time {
		n++
		return base.Add(time.Duration(n) * time.Second)
	}
}

func newAuditServerWith(t *testing.T, repo audit.Repo, authSvc *auth.Service, log *slog.Logger) (http.Handler, *Server) {
	t.Helper()
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if repo == nil {
		repo = audit.NewMemRepo()
	}
	srv := New(memory.New(ids.New, time.Now), authSvc, StorageDeps{}, log)
	srv.SetPresets(preset.NewMemRepo())
	srv.SetAudit(audit.NewService(repo, log, audit.WithClock(auditTick(), nil)))
	return srv.Routes(), srv
}

func newAuditServer(t *testing.T, repo audit.Repo) http.Handler {
	t.Helper()
	authSvc := auth.NewService(memrepo.New(time.Now), map[auth.Provider]*auth.Verifier{}, time.Now)
	h, _ := newAuditServerWith(t, repo, authSvc, nil)
	return h
}

func listAuditEvents(t *testing.T, c *testClient, query string) (auditListResponse, *httptest.ResponseRecorder) {
	t.Helper()
	rec := c.do(t, "GET", "/v1/audit"+query, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/audit%s: %d %s", query, rec.Code, rec.Body.String())
	}
	return decodeInto[auditListResponse](t, rec), rec
}

func actionsOf(events []audit.Event) []audit.Action {
	out := make([]audit.Action, len(events))
	for i, ev := range events {
		out[i] = ev.Action
	}
	return out
}

func wantActions(t *testing.T, events []audit.Event, want ...audit.Action) {
	t.Helper()
	got := actionsOf(events)
	if len(got) != len(want) {
		t.Fatalf("nhận %d sự kiện %v\nmuốn %d %v", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("sự kiện %d = %q, muốn %q (tất cả: %v)", i, got[i], want[i], got)
		}
	}
}

func TestAuditRecordsResourceAndAccountActions(t *testing.T) {
	h := newAuditServer(t, nil)
	c := signUpAs(t, h, "a@example.com")
	uid := userID(t, c)

	// Đăng nhập mật khẩu.
	rec := do(t, h, "POST", "/v1/auth/signin", map[string]any{
		"email": "a@example.com", "password": "mat-khau-du-dai-12",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("signin: %d %s", rec.Code, rec.Body)
	}

	// Buổi chụp + ảnh: tạo, đẩy metadata, xoá ảnh, xoá buổi chụp.
	sid := mkSession(t, c)
	rec = c.do(t, "POST", "/v1/sessions/"+sid+"/images/batch", protocol.BatchImagesRequest{
		Images: []protocol.ImageInput{{ClientID: "c1", Filename: "DSC_0001.NEF", Format: protocol.FormatNEF}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body)
	}
	imgID := decodeInto[protocol.BatchImagesResponse](t, rec).IDs["c1"]
	if rec := c.do(t, "DELETE", "/v1/images/"+imgID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("xoá ảnh: %d %s", rec.Code, rec.Body)
	}
	if rec := c.do(t, "DELETE", "/v1/sessions/"+sid, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("xoá buổi chụp: %d %s", rec.Code, rec.Body)
	}

	// Preset thanh chỉnh để không phải chạy chuyển đổi LUT.
	rec = c.do(t, "POST", "/v1/presets", map[string]any{"name": "Ấm", "basic": map[string]float64{"exposure": 0.2}})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo preset: %d %s", rec.Code, rec.Body)
	}
	presetID := decodeInto[presetPayload](t, rec).ID
	if rec := c.do(t, "DELETE", "/v1/presets/"+presetID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("xoá preset: %d %s", rec.Code, rec.Body)
	}

	if rec := c.do(t, "POST", "/v1/storage/select", map[string]any{"provider": "device"}); rec.Code != http.StatusOK {
		t.Fatalf("chọn nơi lưu: %d %s", rec.Code, rec.Body)
	}

	// Đăng xuất mọi nơi rồi đăng nhập lại để có token đọc nhật ký; lần đăng nhập đó
	// cũng là sự kiện mới nhất.
	if rec := c.do(t, "POST", "/v1/auth/signout-everywhere", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("signout-everywhere: %d %s", rec.Code, rec.Body)
	}
	if rec := c.do(t, "GET", "/v1/audit", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("token cũ còn đọc được nhật ký sau signout-everywhere: %d", rec.Code)
	}
	rec = do(t, h, "POST", "/v1/auth/signin", map[string]any{
		"email": "a@example.com", "password": "mat-khau-du-dai-12",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("signin lại: %d %s", rec.Code, rec.Body)
	}
	c2 := &testClient{h: h, token: decodeInto[authResponse](t, rec).Token}

	page, raw := listAuditEvents(t, c2, "")
	if got := raw.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, muốn no-store", got)
	}
	wantActions(t, page.Events,
		audit.ActionSignIn,
		audit.ActionSignOutEverywhere,
		audit.ActionStorageSelect,
		audit.ActionPresetDelete,
		audit.ActionPresetCreate,
		audit.ActionSessionDelete,
		audit.ActionImageDelete,
		audit.ActionSignIn,
		audit.ActionSignUp,
	)
	for _, ev := range page.Events {
		if ev.UserID != uid {
			t.Errorf("sự kiện của người khác lọt vào: %+v", ev)
		}
		if ev.ID == "" || ev.CreatedAt.IsZero() {
			t.Errorf("sự kiện thiếu id/thời điểm: %+v", ev)
		}
	}
	// Kiểm mục tiêu và metadata an toàn của từng loại.
	byAction := map[audit.Action]audit.Event{}
	for _, ev := range page.Events {
		if _, ok := byAction[ev.Action]; !ok {
			byAction[ev.Action] = ev
		}
	}
	if ev := byAction[audit.ActionSessionDelete]; ev.TargetKind != "session" || ev.TargetID != sid {
		t.Errorf("session.delete = %+v", ev)
	}
	if ev := byAction[audit.ActionImageDelete]; ev.TargetKind != "image" || ev.TargetID != imgID {
		t.Errorf("image.delete = %+v", ev)
	}
	if ev := byAction[audit.ActionPresetCreate]; ev.TargetKind != "preset" || ev.TargetID != presetID ||
		len(ev.Metadata) != 1 || ev.Metadata["kind"] != "basic" {
		t.Errorf("preset.create = %+v", ev)
	}
	if ev := byAction[audit.ActionPresetDelete]; ev.TargetKind != "preset" || ev.TargetID != presetID {
		t.Errorf("preset.delete = %+v", ev)
	}
	if ev := byAction[audit.ActionStorageSelect]; ev.TargetKind != "storage" || ev.TargetID != "device" {
		t.Errorf("storage.select = %+v", ev)
	}
	if ev := byAction[audit.ActionSignUp]; ev.TargetKind != "user" || ev.TargetID != uid {
		t.Errorf("auth.signup = %+v", ev)
	}
}

func TestAuditRecordsTOTPActions(t *testing.T) {
	base := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	now := base
	clock := func() time.Time { return now }
	repo := audit.NewMemRepo()
	authSvc := auth.NewService(memrepo.New(clock), map[auth.Provider]*auth.Verifier{}, clock)
	h, _ := newAuditServerWith(t, repo, authSvc, nil)

	c := signUpAs(t, h, "totp@example.com")
	const password = "mat-khau-du-dai-12"

	rec := c.do(t, "POST", "/v1/auth/totp/setup", map[string]any{"password": password})
	if rec.Code != http.StatusOK {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body)
	}
	setup := decodeInto[totpSetupResponse](t, rec)
	rec = c.do(t, "POST", "/v1/auth/totp/confirm", map[string]any{"code": totpCodeAt(t, setup.Secret, now)})
	if rec.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	backup := decodeInto[totpConfirmResponse](t, rec).BackupCodes

	now = now.Add(30 * time.Second)
	rec = c.do(t, "POST", "/v1/auth/totp/backup-codes", map[string]any{"code": totpCodeAt(t, setup.Secret, now)})
	if rec.Code != http.StatusOK {
		t.Fatalf("backup-codes: %d %s", rec.Code, rec.Body)
	}
	// Tạo lại mã dự phòng thay toàn bộ bộ cũ; dùng bộ mới cho lần đăng nhập dưới.
	fresh := decodeInto[totpConfirmResponse](t, rec).BackupCodes
	if len(fresh) != 10 {
		t.Fatalf("nhận %d mã dự phòng mới, muốn 10", len(fresh))
	}
	if fresh[0] == backup[0] {
		t.Fatal("mã dự phòng không đổi sau khi tạo lại")
	}

	signIn := func() map[string]any {
		t.Helper()
		rec := do(t, h, "POST", "/v1/auth/signin", map[string]any{"email": "totp@example.com", "password": password})
		if rec.Code != http.StatusOK {
			t.Fatalf("signin: %d %s", rec.Code, rec.Body)
		}
		return decodeInto[map[string]any](t, rec)
	}
	// Nhịp một (mật khẩu đúng, chưa có mã) chưa phải đăng nhập xong: không ghi.
	signIn()
	now = now.Add(30 * time.Second)
	ticket := signIn()["ticket"].(string)
	code := totpCodeAt(t, setup.Secret, now)
	rec = do(t, h, "POST", "/v1/auth/signin/totp", map[string]any{"ticket": ticket, "code": code})
	if rec.Code != http.StatusOK {
		t.Fatalf("signin/totp: %d %s", rec.Code, rec.Body)
	}
	tokenTOTP := decodeInto[authResponse](t, rec).Token

	// Đăng nhập bằng mã dự phòng (bộ vừa tạo lại).
	ticket = signIn()["ticket"].(string)
	rec = do(t, h, "POST", "/v1/auth/signin/totp", map[string]any{"ticket": ticket, "backupCode": fresh[1]})
	if rec.Code != http.StatusOK {
		t.Fatalf("signin/totp backup: %d %s", rec.Code, rec.Body)
	}

	if rec := c.do(t, "POST", "/v1/auth/totp/disable", map[string]any{"password": password}); rec.Code != http.StatusNoContent {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body)
	}

	page, raw := listAuditEvents(t, c, "")
	wantActions(t, page.Events,
		audit.ActionTOTPDisable,
		audit.ActionSignInTOTP,
		audit.ActionSignInTOTP,
		audit.ActionTOTPBackupCodes,
		audit.ActionTOTPEnable,
		audit.ActionSignUp,
	)
	if page.Events[1].Metadata["factor"] != "backup_code" || page.Events[2].Metadata["factor"] != "totp" {
		t.Errorf("factor = %v / %v", page.Events[1].Metadata, page.Events[2].Metadata)
	}
	// Không lọt mật khẩu, mã TOTP, mã dự phòng hay token vào phản hồi nhật ký.
	body := raw.Body.String()
	for name, secret := range map[string]string{
		"mật khẩu":    password,
		"mã TOTP":     code,
		"mã dự phòng": fresh[1],
		"token":       tokenTOTP,
		"email":       "totp@example.com",
	} {
		if strings.Contains(body, secret) {
			t.Errorf("lọt %s vào nhật ký: %s", name, body)
		}
	}
}

func TestAuditRecordsOIDCSSO(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "k", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	defer jwks.Close()

	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": "iss", "aud": "aud", "sub": "sub-audit", "nonce": auth.HashNonce("n"),
		"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(),
	})
	tok.Header["kid"] = "k"
	signed, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}

	authSvc := auth.NewService(memrepo.New(time.Now), map[auth.Provider]*auth.Verifier{
		auth.ProviderGoogle: auth.NewVerifier(auth.ProviderGoogle, "iss", jwks.URL, []string{"aud"}, jwks.Client()),
	}, time.Now)
	h, _ := newAuditServerWith(t, nil, authSvc, nil)
	rec := do(t, h, "POST", "/v1/auth/oidc", map[string]any{
		"provider": "google", "idToken": signed, "nonce": "n",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("oidc: %d %s", rec.Code, rec.Body)
	}
	res := decodeInto[authResponse](t, rec)
	c := &testClient{h: h, token: res.Token}
	page, _ := listAuditEvents(t, c, "")
	wantActions(t, page.Events, audit.ActionSignInOIDC)
	if page.Events[0].Metadata["provider"] != "google" || page.Events[0].UserID != res.User.ID {
		t.Errorf("auth.signin_oidc = %+v", page.Events[0])
	}
}

func TestAuditListPaginationAndOwnership(t *testing.T) {
	h := newAuditServer(t, nil)
	a := signUpAs(t, h, "a@example.com")
	b := signUpAs(t, h, "b@example.com")
	uidA, uidB := userID(t, a), userID(t, b)

	// Thêm 5 lượt đăng nhập cho a → 6 sự kiện của a, 1 sự kiện của b.
	for range 5 {
		rec := do(t, h, "POST", "/v1/auth/signin", map[string]any{
			"email": "a@example.com", "password": "mat-khau-du-dai-12",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("signin: %d %s", rec.Code, rec.Body)
		}
	}

	var got []audit.Event
	before := ""
	for round := 0; round < 10; round++ {
		query := "?limit=2"
		if before != "" {
			query += "&before=" + before
		}
		page, raw := listAuditEvents(t, a, query)
		got = append(got, page.Events...)
		if page.NextBefore == "" {
			if strings.Contains(raw.Body.String(), `"nextBefore"`) {
				t.Errorf("trang cuối vẫn có nextBefore: %s", raw.Body.String())
			}
			break
		}
		before = page.NextBefore
	}
	if len(got) != 6 {
		t.Fatalf("nhận %d sự kiện, muốn 6", len(got))
	}
	seen := map[string]bool{}
	for i, ev := range got {
		if seen[ev.ID] {
			t.Errorf("sự kiện lặp lại: %s", ev.ID)
		}
		seen[ev.ID] = true
		if ev.UserID != uidA {
			t.Errorf("a thấy sự kiện của người khác: %+v", ev)
		}
		if i > 0 && ev.CreatedAt.After(got[i-1].CreatedAt) {
			t.Errorf("không phải mới nhất trước tại %d: %v > %v", i, ev.CreatedAt, got[i-1].CreatedAt)
		}
	}
	if got[0].Action != audit.ActionSignIn || got[len(got)-1].Action != audit.ActionSignUp {
		t.Errorf("thứ tự đầu/cuối = %q/%q", got[0].Action, got[len(got)-1].Action)
	}

	// b chỉ thấy đúng sự kiện của mình.
	pageB, _ := listAuditEvents(t, b, "")
	wantActions(t, pageB.Events, audit.ActionSignUp)
	if pageB.Events[0].UserID != uidB {
		t.Errorf("b thấy sự kiện của người khác: %+v", pageB.Events[0])
	}

	// Dùng con trỏ của a khi là b: vẫn chỉ thấy của b, không lộ của a.
	cursor := base64.RawURLEncoding.EncodeToString(
		[]byte(got[0].CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + got[0].ID))
	pageBWithCursor, _ := listAuditEvents(t, b, "?before="+cursor)
	for _, ev := range pageBWithCursor.Events {
		if ev.UserID != uidB {
			t.Errorf("lộ sự kiện của a qua con trỏ: %+v", ev)
		}
	}

	// Nhật ký rỗng trả [] chứ không null.
	emptyPage, rawEmpty := listAuditEvents(t, b, "?limit=1&before="+base64.RawURLEncoding.EncodeToString(
		[]byte("2020-01-01T00:00:00Z|00000000-0000-7000-8000-000000000000")))
	if len(emptyPage.Events) != 0 || !strings.Contains(rawEmpty.Body.String(), `"events":[]`) {
		t.Errorf("nhật ký rỗng = %s", rawEmpty.Body.String())
	}
}

func TestAuditListValidationAndLimits(t *testing.T) {
	repo := audit.NewMemRepo()
	h := newAuditServer(t, repo)
	c := signUpAs(t, h, "a@example.com")
	uid := userID(t, c)

	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	for i := 1; i <= 105; i++ {
		if err := repo.Add(context.Background(), audit.Event{
			ID: ids.New(), UserID: uid, Action: audit.ActionSignIn,
			CreatedAt: base.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}
	// 105 thêm + 1 signup = 106 sự kiện.
	page, _ := listAuditEvents(t, c, "")
	if len(page.Events) != audit.DefaultLimit || page.NextBefore == "" {
		t.Errorf("mặc định: %d sự kiện, nextBefore=%q; muốn %d", len(page.Events), page.NextBefore, audit.DefaultLimit)
	}
	page, _ = listAuditEvents(t, c, "?limit=1000")
	if len(page.Events) != audit.MaxLimit {
		t.Errorf("limit=1000: %d sự kiện, muốn trần %d", len(page.Events), audit.MaxLimit)
	}
	page, _ = listAuditEvents(t, c, "?limit=7")
	if len(page.Events) != 7 || page.NextBefore == "" {
		t.Errorf("limit=7: %d sự kiện, nextBefore=%q", len(page.Events), page.NextBefore)
	}

	for name, query := range map[string]string{
		"limit chữ":       "?limit=abc",
		"limit âm":        "?limit=-1",
		"limit thập phân": "?limit=1.5",
		"before rác":      "?before=!!!",
		"before thiếu |":  "?before=" + base64.RawURLEncoding.EncodeToString([]byte("khong-co-dau-gach")),
		"before thiếu id": "?before=" + base64.RawURLEncoding.EncodeToString([]byte("2026-12-25T09:00:00Z|")),
		"before sai giờ":  "?before=" + base64.RawURLEncoding.EncodeToString([]byte("hom-qua|00000000-0000-7000-8000-000000000001")),
	} {
		rec := c.do(t, "GET", "/v1/audit"+query, nil)
		wantError(t, rec, http.StatusBadRequest, protocol.ErrCodeInvalidInput)
		if rec := c.do(t, "GET", "/v1/audit"+query, nil); !strings.Contains(rec.Body.String(), "con trỏ") &&
			!strings.Contains(rec.Body.String(), "limit") {
			t.Errorf("%s: thông báo lỗi = %s", name, rec.Body.String())
		}
	}
}

type brokenAuditRepo struct {
	addErr  error
	listErr error
}

func (b brokenAuditRepo) Add(context.Context, audit.Event) error { return b.addErr }
func (b brokenAuditRepo) List(context.Context, string, int, *audit.Cursor) ([]audit.Event, error) {
	return nil, b.listErr
}

// TestAuditRecorderFailureDoesNotBreakAction: kho nhật ký hỏng hoặc chưa cấu
// hình KHÔNG được làm hỏng thao tác người dùng.
func TestAuditRecorderFailureDoesNotBreakAction(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	authSvc := auth.NewService(memrepo.New(time.Now), map[auth.Provider]*auth.Verifier{}, time.Now)
	h, _ := newAuditServerWith(t, brokenAuditRepo{
		addErr: errors.New("database nhật ký chết"), listErr: errors.New("database nhật ký chết"),
	}, authSvc, log)

	rec := do(t, h, "POST", "/v1/auth/signup", map[string]any{
		"email": "a@example.com", "password": "mat-khau-du-dai-12",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("đăng ký hỏng vì nhật ký lỗi: %d %s", rec.Code, rec.Body)
	}
	c := &testClient{h: h, token: decodeInto[authResponse](t, rec).Token}

	sid := mkSession(t, c)
	if rec := c.do(t, "DELETE", "/v1/sessions/"+sid, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("xoá buổi chụp hỏng vì nhật ký lỗi: %d %s", rec.Code, rec.Body)
	}
	rec = c.do(t, "POST", "/v1/presets", map[string]any{"name": "Ấm", "basic": map[string]float64{"exposure": 0.1}})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo preset hỏng vì nhật ký lỗi: %d %s", rec.Code, rec.Body)
	}
	if rec := c.do(t, "POST", "/v1/storage/select", map[string]any{"provider": "device"}); rec.Code != http.StatusOK {
		t.Fatalf("chọn nơi lưu hỏng vì nhật ký lỗi: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(buf.String(), "ghi nhật ký hoạt động thất bại") {
		t.Errorf("thiếu cảnh báo khi ghi hỏng: %q", buf.String())
	}
	// Đọc nhật ký thì báo lỗi máy chủ, không lộ chi tiết CSDL.
	rec = c.do(t, "GET", "/v1/audit", nil)
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "database") {
		t.Errorf("GET /v1/audit khi kho hỏng: %d %s", rec.Code, rec.Body)
	}

	// Chưa cấu hình nhật ký: thao tác vẫn chạy, chỉ cảnh báo; route đọc trả 501.
	buf.Reset()
	srv2 := New(memory.New(ids.New, time.Now), authSvc, StorageDeps{}, log)
	h2 := srv2.Routes()
	rec = do(t, h2, "POST", "/v1/auth/signup", map[string]any{
		"email": "b@example.com", "password": "mat-khau-du-dai-12",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("đăng ký hỏng vì chưa cấu hình nhật ký: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(buf.String(), "chưa cấu hình") {
		t.Errorf("thiếu cảnh báo khi chưa cấu hình: %q", buf.String())
	}
	c2 := &testClient{h: h2, token: decodeInto[authResponse](t, rec).Token}
	rec = c2.do(t, "GET", "/v1/audit", nil)
	wantError(t, rec, http.StatusNotImplemented, protocol.ErrCodeNotConfigured)
}

// TestAuditDoesNotRecordUserContent: tên người dùng nhập không vào nhật ký.
func TestAuditDoesNotRecordUserContent(t *testing.T) {
	h := newAuditServer(t, nil)
	c := signUpAs(t, h, "rieng@example.com")
	const (
		sessionName = "Khách tên rất riêng"
		presetName  = "Preset bí mật"
	)
	sid := func() string {
		rec := c.do(t, "POST", "/v1/sessions", map[string]any{"name": sessionName, "clientName": "Cô dâu riêng"})
		if rec.Code != http.StatusCreated {
			t.Fatalf("tạo buổi chụp: %d %s", rec.Code, rec.Body)
		}
		return decodeInto[struct{ ID string }](t, rec).ID
	}()
	if rec := c.do(t, "DELETE", "/v1/sessions/"+sid, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("xoá buổi chụp: %d %s", rec.Code, rec.Body)
	}
	rec := c.do(t, "POST", "/v1/presets", map[string]any{"name": presetName, "basic": map[string]float64{"exposure": 0.1}})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo preset: %d %s", rec.Code, rec.Body)
	}
	page, raw := listAuditEvents(t, c, "")
	if len(page.Events) != 3 {
		t.Fatalf("nhận %d sự kiện, muốn 3", len(page.Events))
	}
	body := raw.Body.String()
	for _, text := range []string{sessionName, "Cô dâu riêng", presetName, "rieng@example.com", "mat-khau-du-dai-12"} {
		if strings.Contains(body, text) {
			t.Errorf("lọt nội dung người dùng nhập %q vào nhật ký: %s", text, body)
		}
	}
}
