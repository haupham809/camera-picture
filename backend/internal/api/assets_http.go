package api

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/authz"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
)

// File KHÔNG đi qua API: client xin chỉ dẫn, tải thẳng lên nơi lưu trữ, rồi báo lại.
//
// Vì server không thấy dữ liệu đi qua, mọi lời client nói về nó đều phải kiểm lại với
// chính nơi lưu trữ: file có thật không, của ai, và nặng bao nhiêu.

// ownedLiveImage lấy ảnh chưa xoá mà actor được phép chạm theo action. Trả ownerID
// (chủ studio) để mọi thao tác kho file dùng đúng tiền tố của chủ ảnh.
func (s *Server) ownedLiveImage(w http.ResponseWriter, r *http.Request, action authz.Action) (userID, sessionID string, img protocol.ImageRecord, ok bool) {
	imageID := r.PathValue("imageID")
	sessionID, userID, ok = s.authorizeImage(w, r, imageID, action)
	if !ok {
		return "", "", img, false
	}
	var err error
	if img, err = s.store.GetImage(r.Context(), imageID); err != nil {
		s.failStore(w, err, "GetImage")
		return "", "", img, false
	}
	if img.Deleted {
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
		return "", "", img, false
	}
	return userID, sessionID, img, true
}

// assetKey dựng khoá của một asset. Chỉ server đặt khoá, và lúc confirm server dựng
// lại y hệt để so — client không có chỗ nào chen vào.
func assetKey(sessionID string, img protocol.ImageRecord, tier protocol.AssetTier) string {
	return sessionID + "/" + img.ID + "/" + string(tier) + assetExt(img, tier)
}

func assetExt(img protocol.ImageRecord, tier protocol.AssetTier) string {
	// Mọi tier trừ bản gốc đều do app kết xuất ra JPEG.
	if tier != protocol.TierOriginal {
		return ".jpg"
	}
	// Tên file đến từ máy ảnh qua client nên không tin được: phần mở rộng lạ có thể
	// chứa bất cứ thứ gì, kể cả ký tự làm hỏng đường dẫn.
	ext := strings.ToLower(path.Ext(img.Filename))
	if len(ext) < 2 || len(ext) > 6 {
		return ".bin"
	}
	for _, c := range ext[1:] {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return ".bin"
		}
	}
	return ext
}

// displayName là tên người dùng thấy khi tự mở Drive của họ.
func displayName(img protocol.ImageRecord, tier protocol.AssetTier) string {
	if tier == protocol.TierOriginal {
		return img.Filename
	}
	base := strings.TrimSuffix(img.Filename, path.Ext(img.Filename))
	return base + " (" + string(tier) + ")" + assetExt(img, tier)
}

func (s *Server) assetUploadURL(w http.ResponseWriter, r *http.Request) {
	userID, sessionID, img, ok := s.ownedLiveImage(w, r, authz.ActionWrite)
	if !ok {
		return
	}
	var req protocol.UploadURLRequest
	if !decode(w, r, &req) {
		return
	}
	if !validTier(req.Tier) {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "tier không hợp lệ")
		return
	}
	if req.ByteSize <= 0 {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "byteSize phải là số dương")
		return
	}

	id, err := s.selectedProvider(userID)
	if err != nil {
		s.failStorage(w, err)
		return
	}
	if id == storage.ProviderDevice {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "đang chọn chỉ lưu trên máy")
		return
	}
	p, err := s.storage.Registry.Get(id)
	if err != nil {
		s.notConfigured(w, string(id))
		return
	}

	key := assetKey(sessionID, img, req.Tier)
	if storage.Has(p, storage.CapEnforcedQuota) {
		// Chặn sớm để người dùng không tải 60MB lên rồi mới biết hết chỗ. Việc cưỡng
		// chế thật nằm ở ConfirmAsset, dưới khoá.
		u, err := p.Usage(r.Context(), userID)
		if err != nil {
			s.failStorage(w, err)
			return
		}
		if grow := req.ByteSize - managedBytes(img.Assets[req.Tier]); grow > 0 && grow > u.LimitBytes-u.UsedBytes {
			s.failStorage(w, storage.ErrQuotaExceeded)
			return
		}
		// Ghi lịch xoá TRƯỚC khi cấp URL: client tải xong rồi biến mất thì file vẫn
		// có người dọn, thay vì chiếm đĩa của ta mà không tính vào hạn mức của ai.
		if err := s.store.DeferObjectDelete(r.Context(), id, userID,
			storage.UserPrefix(userID)+key, time.Now().Add(store.UploadGrace)); err != nil {
			s.failStore(w, err, "DeferObjectDelete")
			return
		}
	}

	sess, err := s.store.GetSession(r.Context(), sessionID)
	if err != nil {
		s.failStore(w, err, "GetSession")
		return
	}
	target, err := p.Upload(r.Context(), userID, storage.UploadSpec{
		Key: key, Size: req.ByteSize, Name: displayName(img, req.Tier),
		Folder: storage.FolderPath(sess.StartedAt, sess.Name, req.Tier),
	})
	if err != nil {
		s.failStorage(w, err)
		return
	}
	respondTarget(w, target)
}

func managedBytes(a protocol.AssetRecord) int64 {
	if a.Provider == string(storage.ProviderManaged) {
		return a.ByteSize
	}
	return 0
}

func (s *Server) confirmAsset(w http.ResponseWriter, r *http.Request) {
	userID, sessionID, img, ok := s.ownedLiveImage(w, r, authz.ActionWrite)
	if !ok {
		return
	}
	var req protocol.ConfirmAssetRequest
	if !decode(w, r, &req) {
		return
	}
	if !validTier(req.Tier) {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "tier không hợp lệ")
		return
	}
	if req.StorageKey == "" {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "storageKey không được rỗng")
		return
	}
	const maxDim = 1 << 20
	if req.Width < 0 || req.Height < 0 || req.Width > maxDim || req.Height > maxDim {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "width/height không hợp lệ")
		return
	}
	p, ok := s.providerOfKey(req.StorageKey)
	if !ok {
		s.notConfigured(w, "lưu trữ")
		return
	}

	key := assetKey(sessionID, img, req.Tier)
	if err := s.commitAsset(r.Context(), p, userID, img.ID, key, req); err != nil {
		if errors.Is(err, storage.ErrObjectNotFound) {
			// 400 chứ không phải 404: 404 trên route này nghĩa là ẢNH không tồn tại, và
			// client sẽ bỏ hẳn thay vì tải lại file.
			fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "chưa thấy file ở nơi lưu trữ, hãy tải lên lại")
			return
		}
		s.failStorage(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// providerOfKey suy ra nhà cung cấp từ dạng khoá.
//
// KHÔNG dùng lựa chọn hiện tại của người dùng: họ có thể đổi giữa lúc tải lên và lúc
// xác nhận, và file thì vẫn nằm ở chỗ cũ. fileId của Drive không bao giờ có "/", còn
// khoá của ta thì luôn có. Đoán sai cũng vô hại — Confirm của provider sẽ từ chối.
func (s *Server) providerOfKey(storageKey string) (storage.Provider, bool) {
	order := []storage.ProviderID{storage.ProviderManaged, storage.ProviderGoogleDrive}
	if !strings.Contains(storageKey, "/") {
		order[0], order[1] = order[1], order[0]
	}
	for _, id := range order {
		if p, err := s.storage.Registry.Get(id); err == nil {
			return p, true
		}
	}
	return nil, false
}

// commitAsset xác minh file với nơi lưu trữ rồi ghi nhận kích thước thật.
func (s *Server) commitAsset(ctx context.Context, p storage.Provider, userID, imageID, key string, req protocol.ConfirmAssetRequest) error {
	quota := int64(-1)
	if storage.Has(p, storage.CapEnforcedQuota) {
		// Dời lịch xoá TRƯỚC khi hỏi kích thước. Đảo lại thì tiến trình dọn có thể xoá
		// file ngay sau khi ta thấy nó còn đó. Chỉ dời khoá đúng của ảnh này, không
		// phải chuỗi client gửi — nếu không, họ đặt được lịch xoá cho khoá tuỳ ý.
		if err := s.store.DeferObjectDelete(ctx, p.ID(), userID,
			storage.UserPrefix(userID)+key, time.Now().Add(store.UploadGrace)); err != nil {
			return err
		}
		u, err := p.Usage(ctx, userID)
		if err != nil {
			return err
		}
		quota = u.LimitBytes
	}

	size, err := p.Confirm(ctx, userID, key, req.StorageKey)
	if err != nil {
		return err
	}
	return s.store.ConfirmAsset(ctx, imageID, store.AssetCommit{
		Tier: req.Tier, Provider: p.ID(), StorageKey: req.StorageKey, ByteSize: size,
		Width: req.Width, Height: req.Height, QuotaBytes: quota,
	})
}

func (s *Server) assetDownloadURL(w http.ResponseWriter, r *http.Request) {
	userID, _, img, ok := s.ownedLiveImage(w, r, authz.ActionRead)
	if !ok {
		return
	}
	tier := protocol.AssetTier(r.PathValue("tier"))
	asset, ok := img.Assets[tier]
	if !ok {
		// Trạng thái BÌNH THƯỜNG: ảnh vẫn nằm trên thẻ, chưa ai tải lên.
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "ảnh chưa có phiên bản này trên máy chủ")
		return
	}
	target, err := s.downloadTarget(r.Context(), userID, img, tier, asset)
	if errors.Is(err, storage.ErrProviderNotFound) {
		s.notConfigured(w, asset.Provider)
		return
	}
	if err != nil {
		s.failStorage(w, err)
		return
	}
	respondTarget(w, target)
}

// downloadTarget cấp quyền tải một asset, sau khi đối chiếu lại file với bản ghi.
func (s *Server) downloadTarget(ctx context.Context, userID string, img protocol.ImageRecord, tier protocol.AssetTier, asset protocol.AssetRecord) (storage.Target, error) {
	p, err := s.storage.Registry.Get(storage.ProviderID(asset.Provider))
	if err != nil {
		return storage.Target{}, err
	}

	if storage.Has(p, storage.CapEnforcedQuota) {
		// Khoá cố định theo tier nên URL upload còn hạn vẫn ghi đè được file SAU KHI đã
		// confirm. Đối chiếu lại ở đây để không ai confirm 1 byte rồi thay bằng 1GB và
		// tải về miễn phí mãi mãi.
		key := strings.TrimPrefix(asset.StorageKey, storage.UserPrefix(userID))
		size, err := p.Confirm(ctx, userID, key, asset.StorageKey)
		if err == nil && size != asset.ByteSize {
			err = s.commitAsset(ctx, p, userID, img.ID, key, protocol.ConfirmAssetRequest{
				Tier: tier, StorageKey: asset.StorageKey, Width: asset.Width, Height: asset.Height,
			})
		}
		if errors.Is(err, storage.ErrKeyMismatch) {
			// Bản ghi có từ trước khi server tự đặt khoá, chưa từng được xác minh.
			err = storage.ErrObjectNotFound
		}
		if err != nil {
			return storage.Target{}, err
		}
	}
	return p.Download(ctx, userID, asset.StorageKey)
}

func respondTarget(w http.ResponseWriter, t storage.Target) {
	// URL ký sẵn và token Drive là quyền truy cập thật — không để proxy hay trình duyệt
	// giữ lại.
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusOK, protocol.AssetURLResponse{
		Provider: string(t.Provider), URL: t.URL, Method: t.Method, Headers: t.Headers,
		StorageKey: t.Key, ExpiresAt: t.ExpiresAt,
	})
}
