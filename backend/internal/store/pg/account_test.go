package pg_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/account"
	"github.com/hauph/camera/backend/internal/account/accounttest"
	"github.com/hauph/camera/backend/internal/events"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/store/pg"
)

func TestAccountConformance(t *testing.T) {
	accounttest.Run(t, func(t *testing.T) accounttest.Env {
		pool := newPool(t)
		var ahead time.Duration
		return accounttest.Env{
			Accounts: pg.NewAccountRepo(pool, time.Now),
			Auth:     pg.NewAuthRepo(pool, time.Now),
			Store:    pg.NewStore(pool, func() time.Time { return time.Now().Add(ahead) }),
			Billing:  pg.NewBillingRepo(pool, time.Now),
			Presets:  pg.NewPresetRepo(pool),
			Delivery: pg.NewDeliveryRepo(pool),
			NewID:    ids.New,
			Advance:  func(d time.Duration) { ahead += d },
		}
	})
}

// keptTables là các bảng ĐƯỢC PHÉP không đi theo tài khoản, kèm lý do.
var keptTables = map[string]string{
	"schema_migrations":  "không phải dữ liệu người dùng",
	"storage_gc":         "hàng đợi dọn file; dòng tự mất khi file đã bị xoá",
	"retired_purchases":  "chỉ có hash của mã giao dịch, chặn dùng lại một lần mua",
	"auth_known_clients": "hash của email và địa chỉ, không tra ngược được; tự hết hạn sau 90 ngày",
}

// seedEverything đặt ít nhất một dòng của người dùng vào MỌI bảng.
//
// Test đỏ vì bảng mới của bạn? Thêm một câu INSERT ở đây, rồi xem khoá ngoại của bảng đó có
// ON DELETE CASCADE và mục tương ứng trong exportSections chưa.
func seedEverything(t *testing.T, pool *pgxpool.Pool, name string) (userID string) {
	t.Helper()
	ctx := context.Background()
	id := map[string]string{}
	for _, k := range []string{"user", "client", "session", "camera", "image", "preset", "share", "row", "submission", "invite", "order", "item", "bpack", "blink", "breq", "payment", "bwh", "bblack"} {
		id[k] = ids.New()
	}
	for _, q := range []string{
		`INSERT INTO users (id, email, name) VALUES (:user, 'NAME@example.test', 'NAME')`,
		`INSERT INTO identities (provider, subject, user_id, email) VALUES ('google', 'sub-NAME', :user, 'NAME@example.test')`,
		`INSERT INTO user_passwords (user_id, password_hash) VALUES (:user, 'BIMAT-matkhau-NAME')`,
		`INSERT INTO sessions_auth (token_hash, user_id, expires_at, user_agent) VALUES ('BIMAT-phien-NAME', :user, now() + interval '1 day', 'iPhone')`,
		`INSERT INTO auth_totp (user_id, secret_enc, confirmed_at) VALUES (:user, 'BIMAT-totp', now())`,
		`INSERT INTO auth_totp_backup_codes (user_id, salt, hash) VALUES (:user, 'BIMAT-salt', 'BIMAT-hash')`,
		`INSERT INTO auth_totp_challenges (ticket_hash, user_id, expires_at) VALUES ('BIMAT-phieu-NAME', :user, now())`,
		`INSERT INTO auth_email_codes (user_id, purpose, email, code_hash, expires_at)
		 VALUES (:user, 'reset', 'NAME@example.test', 'BIMAT-macode-NAME', now() + interval '15 minutes')`,
		`INSERT INTO storage_links (user_id, provider, refresh_token_enc) VALUES (:user, 'google_drive', 'BIMAT-drive')`,
		`INSERT INTO entitlements (platform, transaction_id, user_id, product_id, storage_bytes, expires_at)
		 VALUES ('apple', 'tx-NAME', :user, 'goi', 1, now())`,
		`INSERT INTO storage_usage (user_id, used_bytes) VALUES (:user, 10)`,
		`INSERT INTO delivery_profiles (user_id, profile) VALUES (:user, '{"creator": "NAME"}')`,
		`INSERT INTO user_watermark_logos (user_id, png, sha256, width, height, updated_at)
		 VALUES (:user, 'png', sha256('png'), 1, 1, now())`,
		`INSERT INTO album_branding (user_id, studio_name, accent, greeting,
		     logo_png, logo_sha256, logo_width, logo_height, logo_updated_at,
		     cover_png, cover_sha256, cover_width, cover_height, cover_updated_at, updated_at)
		 VALUES (:user, 'Studio NAME', '#ff8800', 'Chào NAME', 'png', sha256('png'), 1, 1, now(),
		     'png', sha256('png'), 1, 1, now(), now())`,
		`INSERT INTO cameras (id, user_id, manufacturer, model, transport) VALUES (:camera, :user, 'Nikon', 'Z8', 'usb')`,
		`INSERT INTO presets (id, user_id, name, version, body) VALUES (:preset, :user, 'Ấm', 1, '{"version": 1}')`,
		`INSERT INTO clients (id, user_id, name, phone, email, note) VALUES (:client, :user, 'Khách NAME', '0912345678', 'NAME@example.test', 'Ghi chú NAME')`,
		`INSERT INTO sessions (id, user_id, name, client_id, client_name, started_at) VALUES (:session, :user, 'Cưới của NAME', :client, 'Khách NAME', now())`,
		`INSERT INTO export_recipes (id, user_id, name, long_edge, quality, watermark, watermark_logo, filename_pattern)
		 VALUES (:row, :user, 'Bản in', 2048, 90, '© NAME', '{"position":"bottom-left","scale":0.22,"opacity":0.85}', '{goc}')`,
		`INSERT INTO images (id, session_id, client_id, filename, format, byte_size, captured_at, is_raw, camera_id, revision)
		 VALUES (:image, :session, 'c', 'NAME.NEF', 'NEF', 1, now(), true, :camera, 1)`,
		`INSERT INTO image_assets (image_id, tier, storage_key, byte_size, provider) VALUES
		 (:image, 'preview', 'users/' || :user || '/preview.jpg', 10, 'managed'),
		 (:image, 'export', 'drive-NAME', 10, 'google_drive')`,
		`INSERT INTO image_edits (image_id, preset_id, rating, revision) VALUES (:image, :preset, 5, 2)`,
		`INSERT INTO image_edit_history (id, image_id, revision, preset_id) VALUES (:row, :image, 2, :preset)`,
		`INSERT INTO ai_results (id, image_id, kind) VALUES (:row, :image, 'culling')`,
		`INSERT INTO jobs (id, kind, status, session_id, image_id) VALUES (:row, 'export', 'running', :session, :image)`,
		`INSERT INTO gallery_shares (id, session_id, owner_id, title, token_hash, password_hash, receipt_enabled, expires_at, created_at)
		 VALUES (:share, :session, :user, 'Album NAME', 'BIMAT-link-NAME', 'BIMAT-album', true, now() + interval '1 day', now())`,
		`INSERT INTO share_watermarks (share_id, png, sha256, position, scale, opacity)
		 VALUES (:share, 'png', sha256('png'), 'center', 0.2, 0.5)`,
		`INSERT INTO gallery_viewer_sessions (token_hash, share_id, expires_at) VALUES ('BIMAT-xem-NAME', :share, now())`,
		`INSERT INTO gallery_favourites (share_id, image_id, viewer, created_at) VALUES (:share, :image, 'BIMAT-nguoixem', now())`,
		`INSERT INTO gallery_comments (id, share_id, image_id, author, body, created_at)
		 VALUES (:row, :share, :image, 'Cô dâu', 'Đẹp quá', now())`,
		`INSERT INTO gallery_hits (share_id, key, window_start, count) VALUES (:share, 'BIMAT-diachi', now(), 1)`,
		`INSERT INTO gallery_submissions (id, share_id, viewer, name, note, submitted_at)
		 VALUES (:submission, :share, 'BIMAT-nguoichot', 'Cô dâu NAME', 'Chọn giúp', now())`,
		`INSERT INTO gallery_submission_photos (submission_id, image_id, position, filename)
		 VALUES (:submission, :image, 1, 'NAME.NEF')`,
		`INSERT INTO gallery_insights (share_id, image_id, opens, reopen, dwell_ms, updated_at)
		 VALUES (:share, :image, 3, 1, 4200, now())`,
		`INSERT INTO gallery_receipts (id, share_id, name, note, photos, photo_count,
		     signature_png, signature_mac, key_id, code_hash, confirmed_at)
		 VALUES (:row, :share, 'Khách NAME', 'Đã nhận NAME',
		     jsonb_build_array(jsonb_build_object('imageId', :image, 'filename', 'NAME.NEF')), 1,
		     'BIMAT-chuky-NAME'::bytea, sha256('BIMAT-mac-NAME'::bytea), 'key-NAME',
		     sha256('BIMAT-code-NAME'::bytea), now())`,
		`INSERT INTO photo_order_settings (user_id, enabled, sizes, digital_price, bank_bin, bank_account,
		     bank_account_name, message, updated_at)
		 VALUES (:user, true, '[{"key":"10x15","label":"10×15 cm","widthMm":100,"heightMm":150,"price":15000}]'::jsonb,
		     50000, '970436', '0123456789', 'CHU TAI KHOAN NAME', 'Chuyển khoản ghi mã đơn NAME', now())`,
		`INSERT INTO photo_orders (id, code, share_id, idempotency_key, customer_name, customer_phone,
		     customer_email, customer_note, total, status, paid, paid_at, history, created_at, updated_at)
		 VALUES (:order, 'DH-' || upper(substr(md5(:row), 1, 8)), :share, 'idem-NAME',
		     'Khách đặt NAME', '0900000001', 'dat-NAME@example.test', 'Giao giúp NAME', 30000, 'pending',
		     false, NULL, '[{"status":"pending","at":"2026-01-01T00:00:00Z"}]'::jsonb, now(), now())`,
		`INSERT INTO photo_order_items (id, order_id, position, image_id, filename, kind, size_key, size_label,
		     width_mm, height_mm, quantity, unit_price, line_total)
		 VALUES (:item, :order, 0, :image, 'NAME-dat-in.jpg', 'print', '10x15', '10×15 cm', 100, 150, 2, 15000, 30000)`,
		`INSERT INTO booking_settings (user_id, bank_bin, bank_account, bank_account_name, message, updated_at)
		 VALUES (:user, '970436', '0123456789', 'CHU TAI KHOAN NAME', 'Lịch NAME', now())`,
		`INSERT INTO booking_availability (user_id, timezone, step_minutes, capacity, hold_hours, days_ahead, slots_enabled, updated_at)
		 VALUES (:user, 'Asia/Ho_Chi_Minh', 30, 2, 12, 14, true, now())`,
		`INSERT INTO booking_working_hours (id, user_id, weekday, start_minute, end_minute)
		 VALUES (:bwh, :user, 1, 540, 720)`,
		`INSERT INTO booking_blackouts (id, user_id, day, start_minute, end_minute, reason, created_at)
		 VALUES (:bblack, :user, '2027-01-02', NULL, NULL, 'Nghỉ NAME', now())`,
		`INSERT INTO booking_packages (id, user_id, name, description, duration_minutes, price_vnd, deposit_vnd, active, position, created_at, updated_at)
		 VALUES (:bpack, :user, 'Gói NAME', 'Mô tả NAME', 60, 2000000, 500000, true, 0, now(), now())`,
		`INSERT INTO booking_links (id, user_id, title, token_hash, enabled, expires_at, created_at, updated_at)
		 VALUES (:blink, :user, 'Link NAME', sha256('BIMAT-link-dat-NAME'::bytea), true, now() + interval '1 day', now(), now())`,
		`INSERT INTO booking_requests (id, code, link_id, user_id, idempotency_key, package_id, package_name,
		     package_description, duration_minutes, price_vnd, deposit_vnd, customer_name, customer_phone,
		     customer_email, customer_note, desired_date, desired_time, status, deposit_paid, deposit_paid_at,
		     deposit_reference, history, client_id, session_id, created_at, updated_at,
		     slot_start, slot_end, slot_timezone, hold_expires_at)
		 VALUES (:breq, 'BK-' || upper(substr(md5(:row), 1, 8)), :blink, :user, 'idem-dat-NAME', :bpack,
		     'Gói NAME', 'Mô tả NAME', 60, 2000000, 500000, 'Khách lịch NAME', '0900000002',
		     'lich-NAME@example.test', 'Chụp NAME', '2027-01-15', '09:30', 'pending', true, now(),
		     'FT-NAME', '[{"status":"pending","at":"2026-01-01T00:00:00Z"}]'::jsonb, :client, :session, now(), now(),
		     '2027-01-15T02:30:00Z', '2027-01-15T04:30:00Z', 'Asia/Ho_Chi_Minh', '2027-01-16T02:30:00Z')`,
		`INSERT INTO photo_payments (id, owner_id, source, external_id, amount, content, occurred_at,
		     match_status, order_id, match_method, matched_at, created_at)
		 VALUES (:payment, :user, 'csv', 'FT-NAME', 30000, 'khach NAME chuyen tien', now(),
		     'matched', :order, 'auto', now(), now())`,
		`INSERT INTO audit_events (id, user_id, action, target_kind, target_id, metadata, created_at)
		 VALUES (:row, :user, 'auth.signin', 'user', :user, '{}'::jsonb, now())`,
		`INSERT INTO studio_members (studio_owner_id, user_id, role) VALUES (:user, :user, 'owner')`,
		`INSERT INTO studio_invites (id, studio_owner_id, role, token_hash, created_by, max_uses, expires_at, created_at)
		 VALUES (:invite, :user, 'editor', 'BIMAT-loimoi-NAME', :user, 1, now() + interval '1 day', now())`,
	} {
		q = strings.ReplaceAll(q, "NAME", name)
		for k, v := range id {
			q = strings.ReplaceAll(q, ":"+k, "'"+v+"'")
		}
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("dữ liệu mẫu: %v\n%s", err, q)
		}
	}
	return id["user"]
}

func queryStrings(t *testing.T, pool *pgxpool.Pool, q string, args ...any) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), q, args...)
	if err != nil {
		t.Fatalf("%v\n%s", err, q)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func allTables(t *testing.T, pool *pgxpool.Pool) []string {
	return queryStrings(t, pool, `
		SELECT table_name::text FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_type = 'BASE TABLE' ORDER BY 1`)
}

func contents(t *testing.T, pool *pgxpool.Pool) map[string][]string {
	out := map[string][]string{}
	for _, table := range allTables(t, pool) {
		out[table] = queryStrings(t, pool, `SELECT t::text FROM "`+table+`" t ORDER BY 1`)
	}
	return out
}

// foreignKeysToUsers trả "bảng (quy tắc xoá)" của mọi khoá ngoại tới users, kể cả đi vòng qua
// bảng khác, đọc từ chính lược đồ chứ không từ một danh sách viết tay.
func foreignKeysToUsers(t *testing.T, pool *pgxpool.Pool) (tables []string, badRules []string) {
	t.Helper()
	edges := queryStrings(t, pool, `
		SELECT DISTINCT c.table_name || '|' || u.table_name || '|' || r.delete_rule || '|' || k.column_name
		FROM information_schema.referential_constraints r
		JOIN information_schema.table_constraints c
		  ON c.constraint_schema = r.constraint_schema AND c.constraint_name = r.constraint_name
		JOIN information_schema.key_column_usage k
		  ON k.constraint_schema = r.constraint_schema AND k.constraint_name = r.constraint_name
		JOIN information_schema.constraint_column_usage u
		  ON u.constraint_schema = r.constraint_schema AND u.constraint_name = r.constraint_name
		WHERE r.constraint_schema = current_schema()`)
	if len(edges) < 20 {
		t.Fatalf("chỉ đọc được %d khoá ngoại — truy vấn lược đồ hỏng?", len(edges))
	}
	reach := map[string]bool{"users": true}
	for grew := true; grew; {
		grew = false
		for _, e := range edges {
			f := strings.Split(e, "|")
			// SET NULL không xoá dòng con, nên không được tính là một đường xoá.
			if f[2] == "CASCADE" && reach[f[1]] && !reach[f[0]] {
				reach[f[0]], grew = true, true
			}
			if f[1] == "users" && f[2] != "CASCADE" && !slices.Contains(badRules, f[0]+"."+f[3]) {
				badRules = append(badRules, f[0]+"."+f[3])
			}
		}
	}
	for table := range reach {
		tables = append(tables, table)
	}
	slices.Sort(tables)
	return tables, badRules
}

// TestNoRowSurvivesAccountDeletion: mọi bảng phải trở lại ĐÚNG như trước khi người này đăng
// ký. So nội dung chứ không đếm theo user_id, nên bắt được cả bảng không có khoá ngoại,
// dòng con mồ côi sau SET NULL, và việc sửa nhầm dữ liệu của người khác.
func TestNoRowSurvivesAccountDeletion(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)

	reachable, badRules := foreignKeysToUsers(t, pool)
	if len(badRules) > 0 {
		t.Errorf("khoá ngoại tới users thiếu ON DELETE CASCADE, xoá tài khoản sẽ hỏng: %v", badRules)
	}
	for _, table := range allTables(t, pool) {
		if _, kept := keptTables[table]; !kept && !slices.Contains(reachable, table) {
			t.Errorf("bảng %s không đi theo users khi xoá tài khoản — thêm khoá ngoại ON DELETE CASCADE, "+
				"hoặc ghi lý do được giữ lại vào keptTables", table)
		}
	}

	seedEverything(t, pool, "binh")
	before := contents(t, pool)
	victim := seedEverything(t, pool, "an")
	for table, rows := range contents(t, pool) {
		if _, kept := keptTables[table]; !kept && len(rows) <= len(before[table]) {
			t.Errorf("bảng %s chưa có dữ liệu mẫu nên không chứng minh được gì — thêm vào seedEverything", table)
		}
	}

	if err := pg.NewAccountRepo(pool, time.Now).Delete(ctx, victim); err != nil {
		t.Fatal(err)
	}
	after := contents(t, pool)
	for table := range before {
		if _, kept := keptTables[table]; !kept && !slices.Equal(before[table], after[table]) {
			t.Errorf("bảng %s khác lúc chưa có người này:\n trước %v\n sau   %v", table, before[table], after[table])
		}
	}
	// Bảng được giữ lại cũng không được mang thứ nhận ra người đó.
	for table, rows := range after {
		for _, row := range rows {
			if strings.Contains(row, "tx-an") || strings.Contains(row, "an@example.test") ||
				(table != "storage_gc" && strings.Contains(row, victim)) {
				t.Errorf("bảng %s còn dấu vết: %s", table, row)
			}
		}
	}
	if got := after["storage_gc"]; len(got) != 1 || !strings.Contains(got[0], "users/"+victim+"/preview.jpg") {
		t.Errorf("hàng đợi dọn file = %v, muốn đúng một file managed", got)
	}
}

// exportExcluded là các bảng cố ý không có trong file dữ liệu cá nhân.
var exportExcluded = map[string]string{
	"user_passwords":          "chỉ có hash",
	"auth_totp_backup_codes":  "chỉ có hash",
	"auth_totp_challenges":    "phiếu đăng nhập sống vài phút",
	"auth_email_codes":        "chỉ có hash của mã email đang chờ",
	"gallery_viewer_sessions": "phiên của khách xem",
	"gallery_hits":            "bộ đếm chống dò, khoá là hash địa chỉ của khách",
}

func TestExportCoversEveryTable(t *testing.T) {
	pool := newPool(t)
	reachable, _ := foreignKeysToUsers(t, pool)
	covered := pg.ExportSQL()
	for _, table := range reachable {
		_, excluded := exportExcluded[table]
		if in := strings.Contains(covered, " "+table+" "); in == excluded {
			t.Errorf("bảng %s: có trong file tải về = %v, nằm trong exportExcluded = %v — phải đúng một",
				table, in, excluded)
		}
	}
}

func TestExportIsOwnCompleteAndHasNoSecrets(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	repo := pg.NewAccountRepo(pool, time.Now)
	mine := seedEverything(t, pool, "an")
	other := seedEverything(t, pool, "binh")

	var buf bytes.Buffer
	if err := repo.Export(ctx, mine, &buf); err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatalf("không phải JSON: %v\n%s", err, buf.String())
	}
	if out["complete"] != true || out["format"] != "hfoto-account" {
		t.Errorf("phần đầu/cuối: %v %v", out["format"], out["complete"])
	}
	for name, v := range out {
		if list, ok := v.([]any); ok && len(list) != 1 {
			t.Errorf("mục %s có %d dòng, muốn 1", name, len(list))
		}
		if v == nil {
			t.Errorf("mục %s rỗng", name)
		}
	}
	text := buf.String()
	for _, leak := range []string{"BIMAT", hexOf("BIMAT"), "binh", other} {
		if strings.Contains(text, leak) {
			t.Errorf("file tải về chứa %q", leak)
		}
	}
	for _, want := range []string{"an@example.test", "an.NEF", "Đẹp quá", "drive-an", "tx-an", `"rating":5`, "Studio an", "Chào an",
		`"receiptEnabled":true`, "Khách an", "Đã nhận an", "signaturePngBase64", "keyId",
		"photoOrderSettings", "photoOrders", "photoOrderItems", "Khách đặt an", "an-dat-in.jpg", "10×15 cm", "970436",
		"bookingSettings", "bookingPackages", "bookingLinks", "bookingRequests", "Khách lịch an", "Gói an",
		"Link an", "FT-an", "09:30", "Mô tả an", "2000000", "500000",
		"bookingAvailability", "bookingWorkingHours", "bookingBlackouts", "Nghỉ an", `"slotsEnabled":true`,
		`"slotTimezone":"Asia/Ho_Chi_Minh"`, `"holdExpiresAt"`, `"startMinute":540`, `"stepMinutes":30`,
		"photoPayments", "FT-an", "khach an chuyen tien"} {
		if !strings.Contains(text, want) {
			t.Errorf("file tải về thiếu %q", want)
		}
	}

	if err := repo.Export(ctx, ids.New(), io.Discard); !errors.Is(err, account.ErrNotFound) {
		t.Errorf("người không tồn tại: %v", err)
	}
	boom := errors.New("client đã ngắt")
	if err := repo.Export(ctx, mine, failingWriter{boom}); !errors.Is(err, boom) {
		t.Errorf("lỗi ghi bị nuốt: %v", err)
	}
	// Tài khoản chưa có gì vẫn phải ra JSON hợp lệ.
	bare := (&pgStore{Store: pg.NewStore(pool, time.Now), pool: pool}).TestUserID(t)
	buf.Reset()
	if err := repo.Export(ctx, bare, &buf); err != nil || !json.Valid(buf.Bytes()) {
		t.Errorf("tài khoản trống: %v\n%s", err, buf.String())
	}
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

func hexOf(s string) string { return fmt.Sprintf("%x", s) }

// TestDeletionReachesOtherServers: kết nối nhận lời nhắc ở một tiến trình KHÁC cũng phải đứt
// ngay, và của người khác thì không.
func TestDeletionReachesOtherServers(t *testing.T) {
	pool := newPool(t)
	gone, stays := seedEverything(t, pool, "an"), seedEverything(t, pool, "binh")

	hub := events.NewHub()
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		events.Listen(ctx, pool.Config().ConnConfig, hub, slog.New(slog.DiscardHandler))
	}()
	t.Cleanup(func() { cancel(); <-stopped })

	var subs []*events.Sub
	for _, user := range []string{gone, gone, stays} {
		sub, err := hub.Subscribe(user, ids.New())
		if err != nil {
			t.Fatal(err)
		}
		subs = append(subs, sub)
	}
	select { // Resync đầu tiên: đã nghe được Postgres.
	case <-subs[0].Wake():
	case <-time.After(10 * time.Second):
		t.Fatal("không nghe được Postgres")
	}
	if err := pg.NewAccountRepo(pool, time.Now).Delete(context.Background(), gone); err != nil {
		t.Fatal(err)
	}
	for i, sub := range subs[:2] {
		select {
		case <-sub.Done():
		case <-time.After(5 * time.Second):
			t.Errorf("kết nối %d vẫn mở sau khi tài khoản đã xoá", i)
		}
	}
	select {
	case <-subs[2].Done():
		t.Error("ngắt nhầm kết nối của người khác")
	case <-time.After(100 * time.Millisecond):
	}
}

// TestDeleteRacesWithUploads: app đang xác nhận ảnh dồn dập lúc tài khoản bị xoá. File nào
// đã được ghi nhận thì cũng phải nằm trong hàng đợi dọn, và việc xoá không được chết vì
// khoá chéo.
func TestDeleteRacesWithUploads(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	st := &pgStore{Store: pg.NewStore(pool, time.Now), pool: pool}
	repo := pg.NewAccountRepo(pool, time.Now)

	for round := range 8 {
		user := st.TestUserID(t)
		var images []string
		for s := range 4 {
			sess, err := st.CreateSession(ctx, user, "x", "", time.Now())
			if err != nil {
				t.Fatal(err)
			}
			in := []protocol.ImageInput{}
			for i := range 5 {
				in = append(in, protocol.ImageInput{ClientID: fmt.Sprint(s, "-", i), Filename: "a.NEF", Format: "NEF"})
			}
			res, err := st.BatchUpsertImages(ctx, sess.ID, in)
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range res.IDs {
				images = append(images, id)
			}
		}

		var mu sync.Mutex
		var confirmed []string
		var wg sync.WaitGroup
		for _, img := range images {
			wg.Go(func() {
				key := "users/" + user + "/" + img
				if st.ConfirmAsset(ctx, img, store.AssetCommit{Tier: protocol.TierPreview,
					Provider: storage.ProviderManaged, StorageKey: key, ByteSize: 1, QuotaBytes: -1}) == nil {
					mu.Lock()
					confirmed = append(confirmed, key)
					mu.Unlock()
				}
			})
		}
		time.Sleep(time.Duration(round) * time.Millisecond)
		if err := repo.Delete(ctx, user); err != nil {
			t.Fatalf("lượt %d: %v", round, err)
		}
		wg.Wait()

		queued := queryStrings(t, pool, `SELECT storage_key FROM storage_gc WHERE user_id = $1`, user)
		for _, key := range confirmed {
			if !slices.Contains(queued, key) {
				t.Errorf("lượt %d: file %s đã ghi nhận mà không ai dọn", round, key)
			}
		}
		if n := queryStrings(t, pool, `SELECT id::text FROM users WHERE id = $1`, user); len(n) != 0 {
			t.Errorf("lượt %d: người dùng còn đó", round)
		}
	}
}

// TestFailedDeletionChangesNothing: hỏng ở bước cuối thì tài khoản phải còn NGUYÊN, không mất
// file nào và không khoá giao dịch mua nào.
func TestFailedDeletionChangesNothing(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	user := seedEverything(t, pool, "an")
	if _, err := pool.Exec(ctx, `
		CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'hỏng'; END $$;
		CREATE TRIGGER refuse BEFORE DELETE ON gallery_comments FOR EACH ROW EXECUTE FUNCTION refuse()`); err != nil {
		t.Fatal(err)
	}
	before := contents(t, pool)
	if err := pg.NewAccountRepo(pool, time.Now).Delete(ctx, user); err == nil {
		t.Fatal("muốn có lỗi")
	}
	for table, rows := range contents(t, pool) {
		if !slices.Equal(rows, before[table]) {
			t.Errorf("bảng %s đã đổi dù việc xoá hỏng", table)
		}
	}
}

// TestStudioPresetsExportDeleteAndTransfer: thư viện preset studio đi theo tài khoản
// gốc — có trong file tải dữ liệu, chuyển quyền chủ không chuyển thư viện sang tài
// khoản thành viên, xoá tài khoản gốc cascade xoá thư viện và ảnh cũ (nếu còn) chỉ bị
// gỡ presetId chứ không hỏng chỉnh sửa/lịch sử.
func TestStudioPresetsExportDeleteAndTransfer(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	st := &pgStore{Store: pg.NewStore(pool, time.Now), pool: pool}
	owner, member := st.TestUserID(t), st.TestUserID(t)
	now := time.Now().UTC().Truncate(time.Microsecond)

	if _, err := pool.Exec(ctx, `
		INSERT INTO studio_members (studio_owner_id, user_id, role) VALUES ($1, $2, 'editor')`,
		owner, member); err != nil {
		t.Fatal(err)
	}
	pre := pg.NewPresetRepo(pool)
	studioLUT := preset.Preset{
		ID: ids.New(), UserID: owner, Scope: preset.ScopeStudio, Name: "Chuẩn studio",
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	if err := pre.CreateStudio(ctx, studioLUT, preset.LUT{PNG: []byte{0x89, 1, 2, 3}, SHA256: "sha-studio"}, 10, 1<<20); err != nil {
		t.Fatal(err)
	}
	personal := preset.Preset{
		ID: ids.New(), UserID: owner, Scope: preset.ScopePersonal, Name: "Riêng",
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	if err := pre.Create(ctx, personal, preset.LUT{}, 10); err != nil {
		t.Fatal(err)
	}

	// Ảnh của thành viên (studio riêng của họ) trỏ tới id preset studio, như một ảnh
	// cũ còn giữ presetId sau khi thư viện đổi. Ảnh của chủ studio cũng trỏ tới nó.
	sessMember, err := st.CreateSession(ctx, member, "Buổi thành viên", "", now)
	if err != nil {
		t.Fatal(err)
	}
	resMember, err := st.BatchUpsertImages(ctx, sessMember.ID, []protocol.ImageInput{
		{ClientID: "m", Filename: "m.NEF", Format: protocol.FormatNEF, CapturedAt: now}})
	if err != nil {
		t.Fatal(err)
	}
	imgMember := resMember.IDs["m"]
	if _, err := st.PutEdit(ctx, imgMember, protocol.PutEditRequest{
		PresetID: studioLUT.ID, Overrides: map[string]any{"amount": 1, "exposure": 0.5}, Rating: 4}); err != nil {
		t.Fatal(err)
	}
	sessOwner, err := st.CreateSession(ctx, owner, "Buổi chủ", "", now)
	if err != nil {
		t.Fatal(err)
	}
	resOwner, err := st.BatchUpsertImages(ctx, sessOwner.ID, []protocol.ImageInput{
		{ClientID: "o", Filename: "o.NEF", Format: protocol.FormatNEF, CapturedAt: now}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutEdit(ctx, resOwner.IDs["o"], protocol.PutEditRequest{
		PresetID: studioLUT.ID, Overrides: map[string]any{"amount": 1}}); err != nil {
		t.Fatal(err)
	}

	// Chuyển quyền chủ: thư viện vẫn thuộc tài khoản gốc (studio), không sang member.
	if err := st.TransferStudioOwnership(ctx, owner, owner, member, now); err != nil {
		t.Fatal(err)
	}
	if list, err := pre.ListStudio(ctx, owner); err != nil || len(list) != 1 || list[0].ID != studioLUT.ID {
		t.Errorf("thư viện studio sau chuyển chủ = %+v, %v", list, err)
	}
	if list, err := pre.ListStudio(ctx, member); err != nil || len(list) != 0 {
		t.Errorf("preset studio bị chuyển sang tài khoản thành viên: %+v, %v", list, err)
	}

	// File tải dữ liệu của chủ studio có preset studio kèm scope.
	var buf bytes.Buffer
	if err := pg.NewAccountRepo(pool, time.Now).Export(ctx, owner, &buf); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"scope":"studio"`, `"scope":"personal"`, "Chuẩn studio", "Riêng"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("file tải dữ liệu thiếu %q", want)
		}
	}
	// File của thành viên không lộ thư viện studio của chủ.
	buf.Reset()
	if err := pg.NewAccountRepo(pool, time.Now).Export(ctx, member, &buf); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "Chuẩn studio") || strings.Contains(buf.String(), `"scope":"studio"`) {
		t.Errorf("file của thành viên lộ preset studio của studio khác")
	}

	// Xoá tài khoản chủ: preset (cả hai scope) bị cascade; ảnh của chủ mất theo.
	if err := pg.NewAccountRepo(pool, time.Now).Delete(ctx, owner); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM presets WHERE id = ANY($1::uuid[])`,
		[]string{studioLUT.ID, personal.ID}).Scan(&left); err != nil || left != 0 {
		t.Errorf("preset còn sót sau khi xoá chủ: %d, %v", left, err)
	}
	var ownerImgs int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM images WHERE id = $1`, resOwner.IDs["o"]).Scan(&ownerImgs); err != nil || ownerImgs != 0 {
		t.Errorf("ảnh của chủ còn sót: %d, %v", ownerImgs, err)
	}
	// Ảnh của thành viên còn nguyên; presetId được gỡ (ON DELETE SET NULL) như hành vi
	// preset bị xoá hiện có, chỉnh sửa và lịch sử không hỏng.
	ed, err := st.GetEdit(ctx, imgMember)
	if err != nil || ed.PresetID != "" || ed.Rating != 4 || ed.Overrides["exposure"] != 0.5 {
		t.Errorf("chỉnh sửa ảnh cũ sau khi preset bị xoá: %+v, %v", ed, err)
	}
	hist, err := st.EditHistory(ctx, imgMember, 0)
	if err != nil || len(hist) == 0 || hist[0].PresetID != "" || hist[0].Rating != 4 {
		t.Errorf("lịch sử ảnh cũ sau khi preset bị xoá: %+v, %v", hist, err)
	}
	var members int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM studio_members WHERE studio_owner_id = $1 OR user_id = $1`, owner).Scan(&members); err != nil || members != 0 {
		t.Errorf("dòng thành viên studio của chủ còn sót: %d, %v", members, err)
	}
}
