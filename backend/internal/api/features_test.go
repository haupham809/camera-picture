package api

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/store/memory"
)

func TestDisabledFeaturesReturn501(t *testing.T) {
	c := newAuthed(t)
	sid := mkSession(t, c)
	for _, r := range [][2]string{
		{"POST", "/v1/sessions/" + sid + "/export"},
		{"GET", "/v1/jobs/x"},
		{"GET", "/v1/export-recipes"},
		{"POST", "/v1/export-recipes"},
		{"PUT", "/v1/export-recipes/x"},
		{"DELETE", "/v1/export-recipes/x"},
		{"POST", "/v1/images/x/export-recipes"},
		{"POST", "/v1/sessions/" + sid + "/export-recipes"},
		{"GET", "/v1/export-runs/x/zip"},
		{"POST", "/v1/sessions/" + sid + "/culling/analyze"},
		{"GET", "/v1/sessions/" + sid + "/culling"},
		{"POST", "/v1/sessions/" + sid + "/shares"},
		{"GET", "/v1/sessions/" + sid + "/shares"},
		{"DELETE", "/v1/shares/x"},
		{"GET", "/v1/shares/x/feedback"},
		{"GET", "/v1/shares/x/receipts"},
		{"POST", "/v1/shares/x/receipts/y/reopen"},
		{"GET", "/v1/shares/x/receipt/pdf"},
		{"GET", "/v1/me/delivery-profile"},
		{"PUT", "/v1/me/delivery-profile"},
		{"POST", "/v1/provenance/verify"},
		{"GET", "/v1/me/watermark-logo"},
		{"PUT", "/v1/me/watermark-logo"},
		{"DELETE", "/v1/me/watermark-logo"},
		{"GET", "/v1/me/album-branding"},
		{"PUT", "/v1/me/album-branding"},
		{"DELETE", "/v1/me/album-branding"},
		{"PUT", "/v1/me/album-branding/logo"},
		{"DELETE", "/v1/me/album-branding/logo"},
		{"PUT", "/v1/me/album-branding/cover"},
		{"DELETE", "/v1/me/album-branding/cover"},
		{"GET", "/v1/sessions/" + sid + "/contact-sheet"},
		{"GET", "/v1/me/booking/settings"},
		{"PUT", "/v1/me/booking/settings"},
		{"GET", "/v1/booking/packages"},
		{"POST", "/v1/booking/packages"},
		{"PUT", "/v1/booking/packages/x"},
		{"DELETE", "/v1/booking/packages/x"},
		{"GET", "/v1/booking/links"},
		{"POST", "/v1/booking/links"},
		{"PATCH", "/v1/booking/links/x"},
		{"DELETE", "/v1/booking/links/x"},
		{"GET", "/v1/booking/requests"},
		{"GET", "/v1/booking/requests/x"},
		{"POST", "/v1/booking/requests/x/status"},
		{"PUT", "/v1/booking/requests/x/deposit"},
		{"POST", "/v1/booking/requests/x/convert"},
	} {
		if rec := c.do(t, r[0], r[1], map[string]any{}); rec.Code != 501 {
			t.Errorf("%s %s: %d %s, muốn 501", r[0], r[1], rec.Code, rec.Body.String())
		}
		if rec := do(t, c.h, r[0], r[1], map[string]any{}); rec.Code != 401 {
			t.Errorf("%s %s không token: %d, muốn 401", r[0], r[1], rec.Code)
		}
	}
}

func TestExportLookup(t *testing.T) {
	ctx := context.Background()
	n := 0
	mem := memory.New(func() string { n++; return fmt.Sprintf("id-%04d", n) }, time.Now)
	sess, err := mem.CreateSession(ctx, "chu", "Cưới", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}

	// Hơn một trang Changes (500), để ảnh và chỉnh sửa của nó rơi vào hai trang khác nhau.
	const total = 600
	in := make([]protocol.ImageInput, total)
	for i := range in {
		in[i] = protocol.ImageInput{ClientID: fmt.Sprint(i), Filename: "a.NEF", Format: "NEF",
			IsRaw: true, CapturedAt: time.Now()}
	}
	res, err := mem.BatchUpsertImages(ctx, sess.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	first, gone := res.IDs["0"], res.IDs["1"]
	if _, err := mem.PutEdit(ctx, first, protocol.PutEditRequest{Rating: 4, Flagged: true,
		Overrides: map[string]any{"exposure": 1.0}}); err != nil {
		t.Fatal(err)
	}
	for tier, p := range map[protocol.AssetTier]storage.ProviderID{
		protocol.TierPreview: storage.ProviderManaged, protocol.TierProxy: storage.ProviderGoogleDrive,
	} {
		if err := mem.ConfirmAsset(ctx, first, store.AssetCommit{Tier: tier, Provider: p,
			StorageKey: "k-" + string(tier), ByteSize: 1, QuotaBytes: -1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := mem.SoftDeleteImage(ctx, gone); err != nil {
		t.Fatal(err)
	}

	l := exportLookup{mem, managedRef}
	all, err := l.SessionImages(ctx, "chu", sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, im := range all {
		seen[im.ID] = true
	}
	if len(all) != total-1 || len(seen) != total-1 || seen[gone] {
		t.Errorf("nhận %d ảnh (%d khác nhau), ảnh đã xoá có mặt: %v", len(all), len(seen), seen[gone])
	}

	im, err := l.Image(ctx, "chu", first)
	if err != nil {
		t.Fatal(err)
	}
	if im.Rating != 4 || !im.Flagged || im.Overrides["exposure"] != 1.0 {
		t.Errorf("mất chỉnh sửa: %+v", im)
	}
	if len(im.Assets) != 1 || im.Assets[protocol.TierPreview] != "k-preview" {
		t.Errorf("assets = %v, chỉ được có file server đọc được", im.Assets)
	}

	for name, call := range map[string]func() error{
		"ảnh của người khác":   func() error { _, err := l.Image(ctx, "ke-la", first); return err },
		"buổi chụp người khác": func() error { _, err := l.SessionImages(ctx, "ke-la", sess.ID); return err },
		"ảnh đã xoá":           func() error { _, err := l.Image(ctx, "chu", gone); return err },
		"buổi chụp không có":   func() error { _, err := l.SessionImages(ctx, "chu", "x"); return err },
	} {
		if err := call(); !errors.Is(err, export.ErrNotFound) {
			t.Errorf("%s: %v, muốn ErrNotFound", name, err)
		}
	}
}
