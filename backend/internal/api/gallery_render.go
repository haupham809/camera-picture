package api

import (
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/gallery"
	"github.com/hauph/camera/backend/internal/imaging/trace"
	"github.com/hauph/camera/backend/internal/look"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
)

const (
	galleryCacheBytes = 96 << 20
	// Mỗi preview ~2MP mất khoảng vài trăm mili giây CPU. Khách cuộn nhanh qua lưới
	// ảnh không được phép chiếm hết máy chủ của cả việc đồng bộ và xuất ảnh.
	galleryRenderers = 2
	// Mỗi lượt giữ một file trong RAM, nên đây cũng là trần bộ nhớ.
	galleryFetchers = 6
	galleryMaxFile  = 20 << 20
	galleryTimeout  = 30 * time.Second
	galleryQuality  = 85
)

// galleryRenderer dựng ảnh cho album lúc khách xem, và giữ kết quả trong bộ nhớ.
//
// Không ghi bản dựng ra nơi lưu trữ: nó sẽ ăn vào hạn mức của nhiếp ảnh gia, và phải
// có người xoá mỗi khi họ kéo slider. Khoá cache chứa cả nội dung chỉnh sửa nên sửa
// xong là khách thấy bản mới, không cần báo huỷ.
type galleryRenderer struct {
	store store.Store
	files export.Objects
	ref   refFunc
	draw  func(ctx context.Context, userID, key string, p export.Payload) (export.Rendered, error)
	// logo đọc ảnh logo đã chụp vào link; chỉ gọi khi ảnh phải dựng thật, không gọi
	// cho ảnh đã nằm trong cache.
	logo func(ctx context.Context, shareID string) (gallery.ShareLogo, error)
	// traceKey bật dấu chìm vô hình theo link cho ảnh preview; rỗng là tắt.
	traceKey []byte
	slots    chan struct{} // dựng ảnh: tốn CPU
	fetches  chan struct{} // chỉ đọc file: chờ mạng
	bulk     chan struct{} // xem onceBulk
	maxBytes int

	mu      sync.Mutex
	order   *list.List // mới dùng nhất ở đầu
	entries map[string]*list.Element
	bytes   int
	flying  map[string]*flight
}

type cached struct {
	key  string
	data []byte
}

// flight gộp các yêu cầu cùng một ảnh: cả nhà mở link cùng lúc thì chỉ dựng một lần.
type flight struct {
	done chan struct{}
	data []byte
	err  error
}

func newGalleryRenderer(st store.Store, ref refFunc, objects export.Objects, luts export.LUTs) *galleryRenderer {
	r := export.Renderer{Objects: objects, LUTs: luts, Limits: export.Limits{
		// Chặt hơn lúc xuất nhiều: đây là đường công khai, và thumb hay preview hợp lệ
		// không bao giờ tới cỡ này.
		MaxBytes: galleryMaxFile, MaxPixels: 16_000_000, MaxProgressivePixels: 16_000_000,
	}}
	return &galleryRenderer{
		store: st, files: objects, ref: ref, draw: r.Render,
		slots: make(chan struct{}, galleryRenderers), fetches: make(chan struct{}, galleryFetchers),
		bulk:     make(chan struct{}, 1),
		maxBytes: galleryCacheBytes,
		order:    list.New(), entries: map[string]*list.Element{}, flying: map[string]*flight{},
	}
}

// render là gallery.Deps.Render. Quyền xem đã do gallery kiểm, như galleryURL.
func (g *galleryRenderer) render(ctx context.Context, req gallery.RenderRequest) ([]byte, error) {
	im, err := g.store.GetImage(ctx, req.ImageID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, gallery.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p := export.Payload{Quality: galleryQuality, Watermark: req.Watermark, ImageID: req.ImageID}
	if req.Logo != nil {
		p.WatermarkLogo = &export.Logo{Position: req.Logo.Position, Scale: req.Logo.Scale, Opacity: req.Logo.Opacity}
	}
	if req.Graded {
		e, err := g.store.GetEdit(ctx, req.ImageID)
		if err != nil {
			return nil, err
		}
		color := look.Effective(im, e)
		p.PresetID, p.Overrides = color.PresetID, color.Overrides
	}
	// Dấu chìm chỉ nhúng vào bản preview (bản tải về cũng dùng tier này); thumbnail
	// bỏ qua để lưới album không phải giải mã lại hàng trăm ảnh nhỏ.
	var tracePart string
	if len(g.traceKey) > 0 && req.Tier == protocol.TierPreview && req.ShareID != "" {
		code := trace.Derive(g.traceKey, req.ShareID)
		p.Trace = code[:]
		// Mã chìm nằm ngoài JSON của payload (trường json:"-"), nên khoá cache phải
		// mang riêng mã: hai link khác nhau không được dùng chung ảnh đã đóng dấu.
		tracePart = "|trace:" + code.String()
	}
	if !p.Changes() {
		return nil, nil
	}
	src := exportImage("", im, protocol.EditRecord{}, g.ref).Assets[req.Tier]
	if src == "" || im.Deleted {
		// Ở nơi server không đọc được, hoặc vừa bị gỡ. KHÔNG lùi về ảnh gốc: có thể là ảnh phải đóng dấu.
		return nil, gallery.ErrUnavailable
	}

	raw, err := json.Marshal(p) // khoá map được sắp xếp nên cùng chỉnh sửa là cùng chuỗi
	if err != nil {
		return nil, err
	}
	// Revision của ảnh đổi khi file bị thay, kể cả khi thay vào đúng khoá cũ. Logo
	// nằm ngoài JSON của payload nên khoá phải mang riêng SHA và tham số của nó.
	key := fmt.Sprintf("%s|%s|%d|%s|%s%s", src, req.Tier, im.Revision, raw, logoKey(req.Logo), tracePart)
	once := g.once
	if req.Bulk {
		once = g.onceBulk
	}
	return once(ctx, key, func(ctx context.Context) ([]byte, error) {
		if p.WatermarkLogo != nil {
			// Đọc PNG ở đây chứ không ở gallery: ảnh đã có trong cache thì không cần.
			// Thiếu hoặc lệch logo là lỗi, tuyệt đối không lùi về ảnh không logo.
			if g.logo == nil {
				return nil, errors.New("album chưa nối tới kho logo studio")
			}
			snap, err := g.logo(ctx, req.ShareID)
			if err != nil {
				return nil, galleryErr(err)
			}
			if len(snap.PNG) == 0 || !bytes.Equal(snap.SHA256, req.Logo.SHA256) {
				return nil, errors.New("logo đã chụp vào link không khớp")
			}
			logo := *p.WatermarkLogo
			logo.PNG, logo.SHA256 = snap.PNG, snap.SHA256
			p.WatermarkLogo = &logo
		}
		out, err := g.draw(ctx, req.OwnerID, src, p)
		if errors.Is(err, export.ErrPresetGone) {
			// Như app: preset đã xoá thì hiện ảnh với phần chỉnh còn lại, vì một ô ảnh
			// vỡ trước mặt khách tệ hơn. Bản XUẤT thì vẫn báo lỗi cho nhiếp ảnh gia.
			q := p
			q.PresetID = ""
			out, err = g.draw(ctx, req.OwnerID, src, q)
		}
		return out.Data, galleryErr(err)
	})
}

// fetch là gallery.Deps.Fetch: đọc hộ khách file ở nơi không cấp được URL mở thẳng.
//
// Ngoại lệ DUY NHẤT của luật "file không đi qua API" (ADR 0002), nên phải giữ nhỏ:
// gallery chỉ xin thumb và preview, mỗi file có trần, và kết quả nằm lại trong cache.
func (g *galleryRenderer) fetch(ctx context.Context, ownerID, imageID string, tier protocol.AssetTier) ([]byte, error) {
	im, err := g.store.GetImage(ctx, imageID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, gallery.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	src := exportImage("", im, protocol.EditRecord{}, g.ref).Assets[tier]
	if src == "" || im.Deleted {
		return nil, gallery.ErrUnavailable
	}
	key := fmt.Sprintf("%s|%s|%d|goc", src, tier, im.Revision)
	return g.onceIn(ctx, g.fetches, key, func(ctx context.Context) ([]byte, error) {
		rc, err := g.files.Open(ctx, ownerID, src)
		if err != nil {
			return nil, galleryErr(err)
		}
		defer rc.Close()
		data, err := io.ReadAll(io.LimitReader(rc, galleryMaxFile+1))
		if err != nil {
			return nil, fmt.Errorf("đọc ảnh album: %w", err)
		}
		if len(data) > galleryMaxFile {
			return nil, fmt.Errorf("ảnh album vượt %d byte", galleryMaxFile)
		}
		// Trang này cùng origin với cookie của khách: chỉ JPEG mới được đi qua.
		if !bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}) {
			return nil, gallery.ErrUnavailable
		}
		return data, nil
	})
}

// logoKey phần khoá cache dành cho logo: SHA ảnh và từng tham số định vị.
func logoKey(l *gallery.ShareLogo) string {
	if l == nil {
		return ""
	}
	return fmt.Sprintf("logo:%x:%s:%s:%s", l.SHA256, l.Position,
		strconv.FormatFloat(l.Scale, 'g', -1, 64), strconv.FormatFloat(l.Opacity, 'g', -1, 64))
}

func galleryErr(err error) error {
	switch {
	case errors.Is(err, storage.ErrNotLinked):
		return gallery.ErrStorageOffline
	case errors.Is(err, export.ErrNotFound), errors.Is(err, storage.ErrObjectNotFound),
		errors.Is(err, storage.ErrProviderNotFound), errors.Is(err, storage.ErrUnsupported):
		return gallery.ErrUnavailable
	}
	return err
}

func (g *galleryRenderer) once(ctx context.Context, key string, fn func(context.Context) ([]byte, error)) ([]byte, error) {
	return g.onceIn(ctx, g.slots, key, fn)
}

func (g *galleryRenderer) onceIn(ctx context.Context, slots chan struct{}, key string, fn func(context.Context) ([]byte, error)) ([]byte, error) {
	g.mu.Lock()
	if e, ok := g.entries[key]; ok {
		g.order.MoveToFront(e)
		g.mu.Unlock()
		return e.Value.(*cached).data, nil
	}
	f, ok := g.flying[key]
	if !ok {
		f = &flight{done: make(chan struct{})}
		g.flying[key] = f
		// Tách khỏi ctx của người gọi: người đầu tiên đóng tab không được làm hỏng ảnh
		// của những người đang chờ cùng tấm đó.
		go g.run(context.WithoutCancel(ctx), slots, key, f, fn)
	}
	g.mu.Unlock()

	select {
	case <-f.done:
		return f.data, f.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (g *galleryRenderer) run(ctx context.Context, slots chan struct{}, key string, f *flight, fn func(context.Context) ([]byte, error)) {
	defer func() {
		// Bộ giải mã chạy trên file do người dùng gửi; panic ở goroutine này sẽ kéo sập
		// cả server vì net/http không bắt giúp được.
		if p := recover(); p != nil {
			f.data, f.err = nil, fmt.Errorf("panic khi dựng ảnh album: %v", p)
		}
		g.mu.Lock()
		delete(g.flying, key)
		if f.err == nil {
			g.add(key, f.data)
		}
		g.mu.Unlock()
		close(f.done)
	}()

	slots <- struct{}{}
	defer func() { <-slots }()
	ctx, cancel := context.WithTimeout(ctx, galleryTimeout)
	defer cancel()
	f.data, f.err = fn(ctx)
}

// add phải được gọi khi đang giữ mu.
func (g *galleryRenderer) add(key string, data []byte) {
	if len(data) > g.maxBytes {
		return
	}
	g.entries[key] = g.order.PushFront(&cached{key, data})
	g.bytes += len(data)
	for g.bytes > g.maxBytes {
		last := g.order.Back()
		c := g.order.Remove(last).(*cached)
		delete(g.entries, c.key)
		g.bytes -= len(c.data)
	}
}
