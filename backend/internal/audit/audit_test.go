package audit_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/audit"
)

type failingRepo struct {
	addErr  error
	listErr error
}

func (f failingRepo) Add(context.Context, audit.Event) error { return f.addErr }
func (f failingRepo) List(context.Context, string, int, *audit.Cursor) ([]audit.Event, error) {
	return nil, f.listErr
}

func testLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, nil))
}

// TestRecordNeverFailsAction: kho nhật ký lỗi là sự cố phụ, không được biến thành
// sự cố của thao tác người dùng.
func TestRecordNeverFailsAction(t *testing.T) {
	var buf bytes.Buffer
	svc := audit.NewService(failingRepo{addErr: errors.New("database chết")}, testLogger(&buf))
	// Record không có giá trị trả về và không được panic.
	svc.Record(context.Background(), "u1", audit.ActionSignIn, "user", "u1", nil)
	logged := buf.String()
	if !strings.Contains(logged, "ghi nhật ký hoạt động thất bại") || !strings.Contains(logged, "auth.signin") {
		t.Errorf("thiếu cảnh báo khi ghi hỏng: %q", logged)
	}

	// Chưa cấu hình kho nhật ký: cũng chỉ cảnh báo.
	buf.Reset()
	unconfigured := audit.NewService(nil, testLogger(&buf))
	unconfigured.Record(context.Background(), "u1", audit.ActionImageDelete, "image", "i1", nil)
	if !strings.Contains(buf.String(), "chưa cấu hình") {
		t.Errorf("thiếu cảnh báo khi chưa cấu hình: %q", buf.String())
	}

	// Service nil cũng không được panic.
	var nilSvc *audit.Service
	nilSvc.Record(context.Background(), "u1", audit.ActionSignIn, "user", "u1", nil)

	// Thiếu userID: bỏ qua và cảnh báo, không ghi sự kiện mồ côi.
	buf.Reset()
	repo := audit.NewMemRepo()
	ok := audit.NewService(repo, testLogger(&buf))
	ok.Record(context.Background(), "", audit.ActionSignIn, "user", "", nil)
	if !strings.Contains(buf.String(), "thiếu userID") {
		t.Errorf("thiếu cảnh báo khi thiếu userID: %q", buf.String())
	}
	if got, err := repo.List(context.Background(), "", 10, nil); err != nil || len(got) != 0 {
		t.Errorf("ghi sự kiện mồ côi: %+v, %v", got, err)
	}
}

// TestRecordSanitizesMetadata: chỉ khoá trong danh sách trắng được lưu; mật khẩu,
// mã, token, email và giá trị chứa ký tự điều khiển bị bỏ.
func TestRecordSanitizesMetadata(t *testing.T) {
	repo := audit.NewMemRepo()
	at := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	tick := 0
	svc := audit.NewService(repo, slog.New(slog.DiscardHandler), audit.WithClock(
		func() time.Time { tick++; return at.Add(time.Duration(tick) * time.Second) },
		func() string { return fmt.Sprintf("00000000-0000-7000-8000-%012d", tick) },
	))
	svc.Record(context.Background(), "u1", audit.ActionSignInTOTP, "user", "u1", map[string]string{
		"provider":   "google",
		"factor":     "totp",
		"kind":       "lut",
		"password":   "mat-khau-bi-mat",
		"code":       "123456",
		"token":      "tok-bi-mat",
		"email":      "a@example.com",
		"backupCode": "ABCD-EFGH",
		"provider\n": "xuống dòng",
	})
	svc.Record(context.Background(), "u1", audit.ActionStorageSelect, "storage", "managed", map[string]string{
		"kind":     "dòng 1\ndòng 2",
		"password": "van-bi-bo",
	})

	got, err := svc.List(context.Background(), "u1", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("nhận %d sự kiện, muốn 2", len(got))
	}
	first := got[1] // sự kiện cũ hơn
	if first.Action != audit.ActionSignInTOTP {
		t.Fatalf("sự kiện đầu = %+v", first)
	}
	want := map[string]string{
		"provider": "google",
		"factor":   "totp",
		"kind":     "lut",
	}
	if len(first.Metadata) != len(want) {
		t.Errorf("metadata = %v, muốn chỉ còn %v", first.Metadata, want)
	}
	for k, v := range want {
		if first.Metadata[k] != v {
			t.Errorf("metadata[%q] = %q, muốn %q", k, first.Metadata[k], v)
		}
	}
	for _, bad := range []string{"mat-khau-bi-mat", "123456", "tok-bi-mat", "a@example.com", "ABCD-EFGH"} {
		if strings.Contains(strings.Join(metadataValues(first.Metadata), " "), bad) {
			t.Errorf("lọt bí mật %q vào metadata: %v", bad, first.Metadata)
		}
	}
	// Giá trị chứa xuống dòng bị bỏ; event thứ hai không còn metadata nào.
	if got[0].Metadata != nil {
		t.Errorf("metadata có ký tự điều khiển vẫn được lưu: %v", got[0].Metadata)
	}
}

func metadataValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

func TestSanitizeMetadataTruncates(t *testing.T) {
	long := strings.Repeat("a", 100)
	got := audit.SanitizeMetadata(map[string]string{"provider": "  " + long + "  "})
	if len([]rune(got["provider"])) != 64 {
		t.Errorf("độ dài = %d, muốn 64", len([]rune(got["provider"])))
	}
	if audit.SanitizeMetadata(map[string]string{"password": "x"}) != nil {
		t.Error("chỉ có khoá lạ nhưng vẫn trả map khác nil")
	}
}

func TestServiceListUnconfigured(t *testing.T) {
	if _, err := audit.NewService(nil, nil).List(context.Background(), "u1", 10, nil); !errors.Is(err, audit.ErrNotConfigured) {
		t.Errorf("List = %v, muốn ErrNotConfigured", err)
	}
	var nilSvc *audit.Service
	if _, err := nilSvc.List(context.Background(), "u1", 10, nil); !errors.Is(err, audit.ErrNotConfigured) {
		t.Errorf("List trên service nil = %v, muốn ErrNotConfigured", err)
	}
}

// TestActionConstantsStable: chuỗi này đi vào dữ liệu đã lưu và app đã cài.
func TestActionConstantsStable(t *testing.T) {
	want := map[audit.Action]string{
		audit.ActionSignUp:            "auth.signup",
		audit.ActionSignIn:            "auth.signin",
		audit.ActionSignInTOTP:        "auth.signin_totp",
		audit.ActionSignInOIDC:        "auth.signin_oidc",
		audit.ActionSignOutEverywhere: "auth.signout_everywhere",
		audit.ActionTOTPEnable:        "auth.totp_enable",
		audit.ActionTOTPDisable:       "auth.totp_disable",
		audit.ActionTOTPBackupCodes:   "auth.totp_backup_codes",
		audit.ActionSessionDelete:     "session.delete",
		audit.ActionImageDelete:       "image.delete",
		audit.ActionPresetCreate:      "preset.create",
		audit.ActionPresetDelete:      "preset.delete",
		audit.ActionStorageSelect:     "storage.select",
		audit.ActionPaymentImport:     "payment.import",
		audit.ActionPaymentMatch:      "payment.match",
	}
	for got, expected := range want {
		if string(got) != expected {
			t.Errorf("hằng = %q, muốn %q", got, expected)
		}
	}
}
