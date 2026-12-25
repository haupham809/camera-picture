package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
)

// fileOpener và fileWriter là phần thêm của nhà cung cấp mà server tự đọc, tự ghi được.
type fileOpener interface {
	Open(ctx context.Context, userID, storageKey string) (io.ReadCloser, error)
}

type fileWriter interface {
	PutFile(ctx context.Context, userID string, spec storage.UploadSpec, replace, contentType string, data []byte) (string, error)
}

// refFunc là ServerFiles.Ref.
type refFunc = func(provider, storageKey string) (string, bool)

// ServerFiles đọc ghi file ở mọi nơi khai CapServerSideRender, cho xuất ảnh, album và
// gợi ý chọn ảnh.
//
// Các package đó chỉ truyền một chuỗi khoá, còn khoá thì chỉ có nghĩa trong nơi lưu của
// nó. Vì vậy chuỗi đi qua chúng là một "ref": khoá trần nếu ở kho của ta (hàng đợi cũ
// đang giữ dạng này), "<nhà cung cấp>:<khoá>" nếu ở nơi khác.
type ServerFiles struct {
	managed  ObjectStore
	registry *storage.Registry
	store    store.Store
}

// Files gắn kho của ta với các nhà cung cấp đã đăng ký. managed không được nil.
func (s *Server) Files(managed ObjectStore) ServerFiles {
	return ServerFiles{managed, s.storage.Registry, s.store}
}

func (f ServerFiles) provider(id storage.ProviderID) (storage.Provider, error) {
	if id == f.managed.ID() {
		return f.managed, nil
	}
	if f.registry == nil {
		return nil, storage.ErrProviderNotFound
	}
	return f.registry.Get(id)
}

func (f ServerFiles) Ref(provider, storageKey string) (string, bool) {
	p, err := f.provider(storage.ProviderID(provider))
	if err != nil || !storage.Has(p, storage.CapServerSideRender) {
		return "", false
	}
	if _, ok := p.(fileOpener); !ok {
		return "", false
	}
	if p.ID() == f.managed.ID() {
		return storageKey, true
	}
	return provider + ":" + storageKey, true
}

func (f ServerFiles) resolve(ref string) (storage.Provider, string, error) {
	id, key, ok := strings.Cut(ref, ":")
	if !ok {
		return f.managed, ref, nil
	}
	p, err := f.provider(storage.ProviderID(id))
	return p, key, err
}

func (f ServerFiles) Open(ctx context.Context, userID, ref string) (io.ReadCloser, error) {
	p, key, err := f.resolve(ref)
	if err != nil {
		return nil, err
	}
	o, ok := p.(fileOpener)
	if !ok {
		return nil, storage.ErrUnsupported
	}
	r, err := o.Open(ctx, userID, key)
	return r, fileErr(err)
}

// Put ghi bản xuất (khoá do assetKey đặt) vào CÙNG NƠI với ảnh nguồn và trả ref.
//
// Người dùng Drive đã chọn không mua dung lượng của ta, nên không thể lặng lẽ ăn vào
// hạn mức của họ; và "da-chinh" trong Drive là nơi họ mở ra để giao khách.
func (f ServerFiles) Put(ctx context.Context, userID, key, contentType string, data []byte) (string, error) {
	parts := strings.Split(key, "/")
	if len(parts) != 3 {
		return "", fmt.Errorf("khoá bản xuất lạ: %q", key)
	}
	img, err := f.store.GetImage(ctx, parts[1])
	if err != nil {
		return "", exportErr(err)
	}
	if _, src, ok := exportImage(parts[0], img, protocol.EditRecord{}, f.Ref).Source(); ok {
		p, _, err := f.resolve(src)
		if err != nil {
			return "", err
		}
		if w, ok := p.(fileWriter); ok {
			return f.putBeside(ctx, p, w, userID, key, contentType, img, data)
		}
	}

	// Lên lịch xoá trước khi ghi, như mọi upload khác: server chết giữa lúc ghi file và
	// lúc ghi nhận asset thì file vẫn có người dọn. ConfirmAsset gỡ lịch này.
	if err := f.store.DeferObjectDelete(ctx, f.managed.ID(), userID, storage.UserPrefix(userID)+key,
		time.Now().Add(store.UploadGrace)); err != nil {
		return "", err
	}
	return f.managed.Put(ctx, userID, key, contentType, data)
}

func (f ServerFiles) putBeside(ctx context.Context, p storage.Provider, w fileWriter, userID, key, contentType string,
	img protocol.ImageRecord, data []byte) (string, error) {
	sess, err := f.store.GetSession(ctx, strings.Split(key, "/")[0])
	if err != nil {
		return "", exportErr(err)
	}
	old := ""
	if a := img.Assets[protocol.TierExport]; a.Provider == string(p.ID()) {
		old = a.StorageKey
	}
	id, err := w.PutFile(ctx, userID, storage.UploadSpec{
		Key: key, Size: int64(len(data)), Name: displayName(img, protocol.TierExport),
		Folder: storage.FolderPath(sess.StartedAt, sess.Name, protocol.TierExport),
	}, old, contentType, data)
	if err != nil {
		return "", fileErr(err)
	}
	if id != old {
		// Khoá chỉ có sau khi ghi nên không lên lịch trước được như ở kho của ta.
		if err := f.store.DeferObjectDelete(ctx, p.ID(), userID, id, time.Now().Add(store.UploadGrace)); err != nil {
			return "", err
		}
	}
	return string(p.ID()) + ":" + id, nil
}

// fileErr tách lỗi mà chạy lại cũng vô ích khỏi lỗi tạm thời, kèm việc người dùng cần làm.
func fileErr(err error) error {
	switch {
	case errors.Is(err, storage.ErrNotLinked):
		return export.Permanent("máy chủ không còn quyền mở nơi lưu ảnh của bạn — ảnh vẫn còn ở đó, "+
			"hãy liên kết lại trong Cài đặt rồi xuất lại", err)
	case errors.Is(err, storage.ErrQuotaExceeded):
		return export.Permanent("nơi lưu ảnh của bạn đã hết dung lượng, không lưu được bản xuất", err)
	}
	return exportErr(err)
}
