package api

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/gallery"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/store/memory"
)

func TestGalleryBulkRender(t *testing.T) {
	g := newGalleryRenderer(nil, nil, nil, nil)
	g.maxBytes = 100
	ctx := context.Background()
	sized := func(n int) func(context.Context) ([]byte, error) {
		return func(context.Context) ([]byte, error) { return make([]byte, n), nil }
	}
	_, _ = g.once(ctx, "a", sized(50))
	_, _ = g.once(ctx, "b", sized(50))
	for _, k := range []string{"1", "2", "3"} {
		if b, err := g.onceBulk(ctx, k, sized(60)); err != nil || len(b) != 60 {
			t.Fatalf("%d %v", len(b), err)
		}
	}
	if b, err := g.onceBulk(ctx, "a", sized(1)); err != nil || len(b) != 50 {
		t.Errorf("không dùng lại cache: %d %v", len(b), err)
	}
	if len(g.entries) != 2 || g.order.Front().Value.(*cached).key != "b" {
		t.Errorf("ZIP làm xáo trộn cache: %d mục", len(g.entries))
	}

	// Nhiều ZIP cùng dựng chỉ chiếm một suất; khách đang xem vẫn có suất ngay.
	gate, running := make(chan struct{}), make(chan struct{}, 8)
	done := make(chan error, 8)
	for _, k := range []string{"x", "y", "z"} {
		go func() {
			_, err := g.onceBulk(ctx, k, func(context.Context) ([]byte, error) {
				running <- struct{}{}
				<-gate
				return nil, nil
			})
			done <- err
		}()
	}
	<-running
	view, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := g.once(view, "xem", sized(1)); err != nil {
		t.Errorf("khách đang xem bị ZIP chặn: %v", err)
	}
	if n := len(running); n != 0 {
		t.Errorf("%d ZIP nữa cùng dựng", n)
	}
	// Khách bỏ tải trong lúc xếp hàng thì thôi ngay.
	gone, stop := context.WithCancel(ctx)
	stop()
	if _, err := g.onceBulk(gone, "w", sized(1)); !errors.Is(err, context.Canceled) {
		t.Errorf("xếp hàng sau khi ngắt: %v", err)
	}
	close(gate)
	for range 3 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if _, err := g.onceBulk(ctx, "p", func(context.Context) ([]byte, error) { panic("x") }); err == nil {
		t.Error("panic phải thành lỗi")
	}
	if len(g.slots)+len(g.bulk) != 0 {
		t.Error("suất không được trả lại")
	}
}

type openOnly struct {
	ObjectStore
	err error
	got string
}

func (o *openOnly) ID() storage.ProviderID { return storage.ProviderManaged }
func (o *openOnly) Capabilities() []storage.Capability {
	return []storage.Capability{storage.CapServerSideRender}
}
func (o *openOnly) Open(_ context.Context, userID, key string) (io.ReadCloser, error) {
	o.got = userID + " " + key
	return nil, o.err
}

func TestGalleryOpener(t *testing.T) {
	ctx := context.Background()
	st := memory.New(ids.New, time.Now)
	sess, _ := st.CreateSession(ctx, "chu", "Cưới", "", time.Now())
	res, err := st.BatchUpsertImages(ctx, sess.ID, []protocol.ImageInput{{ClientID: "a", Filename: "a.JPG", Format: "JPEG"}})
	if err != nil {
		t.Fatal(err)
	}
	id := res.IDs["a"]
	put := func(p storage.ProviderID) {
		if err := st.ConfirmAsset(ctx, id, store.AssetCommit{Tier: protocol.TierPreview, Provider: p,
			StorageKey: "k", ByteSize: 1, QuotaBytes: -1}); err != nil {
			t.Fatal(err)
		}
	}
	objects := &openOnly{}
	files := ServerFiles{managed: objects, store: st}
	open := (&Server{store: st}).galleryOpener(files)

	put(storage.ProviderManaged)
	if _, err := open(ctx, "chu", id, protocol.TierPreview); err != nil || objects.got != "chu k" {
		t.Errorf("%v, đọc %q", err, objects.got)
	}
	objects.err = storage.ErrObjectNotFound
	for _, tc := range []struct {
		id   string
		tier protocol.AssetTier
	}{{id, protocol.TierPreview}, {id, protocol.TierThumb}, {ids.New(), protocol.TierPreview}} {
		if _, err := open(ctx, "chu", tc.id, tc.tier); !errors.Is(err, gallery.ErrUnavailable) {
			t.Errorf("%v: %v", tc, err)
		}
	}
	objects.err, objects.got = nil, ""
	put(storage.ProviderGoogleDrive)
	if _, err := open(ctx, "chu", id, protocol.TierPreview); !errors.Is(err, gallery.ErrUnavailable) || objects.got != "" {
		t.Errorf("file trên Drive: %v", err)
	}
}

// Ảnh nằm trên Drive: server đọc hộ nên khách tải được cả ảnh lẫn ZIP.
func TestGalleryDownloadDrivePhoto(t *testing.T) {
	d := newDriveWorld(t)
	rec := d.owner.do(t, "POST", "/v1/sessions/"+d.sess+"/shares", map[string]any{"allowDownload": true})
	link := decodeInto[map[string]any](t, rec)
	u, _ := link["url"].(string)
	if rec.Code != http.StatusCreated || u == "" {
		t.Fatalf("tạo link: %d %s", rec.Code, rec.Body.String())
	}
	base := strings.TrimPrefix(u, "http://anh.test")
	want := d.objects["anh-xem-truoc"]
	if one := do(t, d.owner.h, "GET", base+"/photos/"+d.image+"/download", nil); one.Code != 200 ||
		!bytes.Equal(one.Body.Bytes(), want) || one.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("tải một ảnh Drive: %d %s", one.Code, one.Body.String())
	}
	all := do(t, d.owner.h, "GET", base+"/download", nil)
	zr, err := zip.NewReader(bytes.NewReader(all.Body.Bytes()), int64(all.Body.Len()))
	if err != nil || all.Code != 200 || len(zr.File) != 1 {
		t.Fatalf("ZIP Drive: %d %v %q", all.Code, err, all.Body.String())
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("nội dung ZIP Drive: %v, %d byte", err, len(got))
	}

	d.revoke(true)
	d.asset(storage.ProviderGoogleDrive, "anh-xem-truoc")
	if rec := do(t, d.owner.h, "GET", base+"/photos/"+d.image+"/download", nil); rec.Code != 503 ||
		!strings.Contains(rec.Body.String(), "storage_offline") {
		t.Errorf("Drive mất quyền: %d %s, muốn 503", rec.Code, rec.Body.String())
	}
}
