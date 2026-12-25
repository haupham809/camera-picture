package storetest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
)

// longAgo khiến một object tới hạn dọn ngay, bất kể đồng hồ của store là gì.
var longAgo = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

func mkSessionFor(t *testing.T, s store.Store, userID, name string, at time.Time) string {
	t.Helper()
	sess, err := s.CreateSession(context.Background(), userID, name, "", at)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	return sess.ID
}

func managed(tier protocol.AssetTier, key string, size, quota int64) store.AssetCommit {
	return store.AssetCommit{
		Tier: tier, Provider: storage.ProviderManaged, StorageKey: key, ByteSize: size, QuotaBytes: quota,
	}
}

func wantUsed(t *testing.T, s store.Store, userID string, want int64) {
	t.Helper()
	got, err := s.Used(context.Background(), userID)
	if err != nil {
		t.Fatalf("Used: %v", err)
	}
	if got != want {
		t.Errorf("đã dùng = %d, muốn %d", got, want)
	}
}

// userWithImages dựng một người dùng có một buổi chụp n ảnh.
func userWithImages(t *testing.T, s store.Store, n int) (userID, sessionID string, imageIDs []string) {
	t.Helper()
	userID = newUserID(t, s)
	sessionID = mkSessionFor(t, s, userID, "Buổi chụp", longAgo)
	in := mkImages(0, n)
	res, err := s.BatchUpsertImages(context.Background(), sessionID, in)
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	for _, item := range in {
		imageIDs = append(imageIDs, res.IDs[item.ClientID])
	}
	return userID, sessionID, imageIDs
}

func purge(t *testing.T, s store.Store) []string {
	t.Helper()
	var keys []string
	n, err := s.PurgeObjects(context.Background(), 100,
		func(_ context.Context, _ storage.ProviderID, _, key string) error {
			keys = append(keys, key)
			return nil
		})
	if err != nil {
		t.Fatalf("PurgeObjects: %v", err)
	}
	if n != len(keys) {
		t.Errorf("báo dọn %d, thực tế %d", n, len(keys))
	}
	return keys
}

// testListSessionsPagination: đi hết mọi trang và khẳng định mỗi buổi chụp xuất hiện
// đúng một lần. Ba buổi TRÙNG giờ là phần quan trọng — con trỏ chỉ có thời gian sẽ
// bỏ sót hoặc lặp đúng ở đó.
func testListSessionsPagination(t *testing.T, s store.Store) {
	ctx := context.Background()
	user := newUserID(t, s)
	base := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)

	for i, offset := range []int{0, 1, 2, 2, 2, 3, 4} {
		mkSessionFor(t, s, user, fmt.Sprintf("B%d", i), base.Add(time.Duration(offset)*time.Hour))
	}

	seen := map[string]bool{}
	var prev *store.SessionSummary
	var before *store.SessionCursor
	for round := 0; ; round++ {
		if round > 10 {
			t.Fatal("phân trang không hội tụ")
		}
		page, err := s.ListSessions(ctx, user, "", 2, before)
		if err != nil {
			t.Fatalf("ListSessions: %v", err)
		}
		if page == nil {
			t.Fatal("trả nil — sẽ thành null trong JSON")
		}
		if len(page) == 0 {
			break
		}
		for i := range page {
			cur := page[i]
			if seen[cur.ID] {
				t.Errorf("buổi %s lặp lại", cur.Name)
			}
			seen[cur.ID] = true
			if prev != nil && (cur.StartedAt.After(prev.StartedAt) ||
				cur.StartedAt.Equal(prev.StartedAt) && cur.ID >= prev.ID) {
				t.Errorf("sai thứ tự: %s đứng sau %s", cur.Name, prev.Name)
			}
			prev = &cur
		}
		last := page[len(page)-1]
		before = &store.SessionCursor{StartedAt: last.StartedAt, ID: last.ID}
	}
	if len(seen) != 7 {
		t.Errorf("thấy %d buổi, muốn 7", len(seen))
	}
}

func testListSessionsCountsLiveImages(t *testing.T, s store.Store) {
	ctx := context.Background()
	user, sid, imgs := userWithImages(t, s, 5)
	if err := s.SoftDeleteImage(ctx, imgs[0]); err != nil {
		t.Fatalf("SoftDeleteImage: %v", err)
	}

	list, err := s.ListSessions(ctx, user, "", 0, nil)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(list) != 1 || list[0].ID != sid || list[0].ShotCount != 4 || list[0].UserID != user {
		t.Errorf("danh sách = %+v, muốn đúng một buổi với 4 ảnh còn sống", list)
	}
}

// testEXIFAndCameraRoundTrip: cameraId là chuỗi tuỳ ý từ SDK, KHÔNG phải uuid. Số nằm
// lẫn trong EXIF là chỗ hai bản triển khai dễ khác nhau nhất (int trong Go so với số
// đọc lại từ jsonb), và so sánh sai khiến mỗi lần retry đều đẩy revision lên.
func testEXIFAndCameraRoundTrip(t *testing.T, s store.Store) {
	ctx := context.Background()
	user, sid, _ := userWithImages(t, s, 0)
	cam, err := s.RegisterCamera(ctx, user, z8("usb"))
	if err != nil {
		t.Fatalf("RegisterCamera: %v", err)
	}
	in := mkImages(7, 1)
	in[0].CameraID = cam.ID
	in[0].EXIF = map[string]any{"iso": 800, "aperture": "f/2.8", "gps": map[string]any{"lat": 10.5}}

	first, err := s.BatchUpsertImages(ctx, sid, in)
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	check := func(iso float64) {
		t.Helper()
		ch, err := s.Changes(ctx, sid, 0, 10)
		if err != nil || len(ch.Images) != 1 {
			t.Fatalf("Changes: %v (%d ảnh)", err, len(ch.Images))
		}
		got, err := s.GetImage(ctx, ch.Images[0].ID)
		if err != nil {
			t.Fatalf("GetImage: %v", err)
		}
		for _, rec := range []protocol.ImageRecord{ch.Images[0], got} {
			if rec.CameraID != in[0].CameraID || rec.EXIF["iso"] != iso || rec.EXIF["aperture"] != "f/2.8" {
				t.Errorf("cameraId=%q exif=%v", rec.CameraID, rec.EXIF)
			}
		}
	}
	check(800)

	again, err := s.BatchUpsertImages(ctx, sid, in)
	if err != nil {
		t.Fatalf("gửi lại: %v", err)
	}
	if again.Updated != 0 || again.Revision != first.Revision {
		t.Errorf("gửi lại y hệt: updated=%d revision %d -> %d", again.Updated, first.Revision, again.Revision)
	}

	// Gửi lại mà thiếu cameraId (app chưa đăng ký được máy) không xoá id đã biết.
	noCam := append([]protocol.ImageInput(nil), in...)
	noCam[0].CameraID = ""
	if r, err := s.BatchUpsertImages(ctx, sid, noCam); err != nil || r.Updated != 0 {
		t.Errorf("thiếu cameraId: %+v, %v", r, err)
	}
	noCam[0].EXIF = map[string]any{"iso": 1600, "aperture": "f/2.8"}
	changed, err := s.BatchUpsertImages(ctx, sid, noCam)
	if err != nil {
		t.Fatalf("đổi exif: %v", err)
	}
	if changed.Updated != 1 {
		t.Errorf("đổi exif: updated = %d, muốn 1", changed.Updated)
	}
	check(1600)
}

func testDuplicateClientIDInOneBatch(t *testing.T, s store.Store) {
	ctx := context.Background()
	_, sid, _ := userWithImages(t, s, 0)
	in := mkImages(0, 1)
	in = append(in, in[0])
	in[1].Filename = "ban-sau.NEF"

	res, err := s.BatchUpsertImages(ctx, sid, in)
	if err != nil {
		t.Fatalf("một clientId lặp lại làm hỏng cả lô: %v", err)
	}
	img, err := s.GetImage(ctx, res.IDs[in[0].ClientID])
	if err != nil || img.Filename != "ban-sau.NEF" || res.Created != 1 {
		t.Errorf("img=%q created=%d err=%v; muốn bản sau thắng", img.Filename, res.Created, err)
	}
}

// testUsageSurvivesRetries: client không biết lần confirm trước có tới nơi không nên
// sẽ gửi lại, kể cả song song. Chỉ được tính một lần.
func testUsageSurvivesRetries(t *testing.T, s store.Store) {
	ctx := context.Background()
	user, _, imgs := userWithImages(t, s, 1)

	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Hạn mức vừa khít: lần thứ hai mà bị tính là "thêm" thì sẽ bị từ chối.
			errs[i] = s.ConfirmAsset(ctx, imgs[0], managed(protocol.TierOriginal, "k/o", 1000, 1000))
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("lần %d: %v", i, err)
		}
	}
	wantUsed(t, s, user, 1000)
}

func testUsageFollowsTierReplacement(t *testing.T, s store.Store) {
	ctx := context.Background()
	user, _, imgs := userWithImages(t, s, 1)
	confirm := func(c store.AssetCommit) {
		t.Helper()
		if err := s.ConfirmAsset(ctx, imgs[0], c); err != nil {
			t.Fatalf("ConfirmAsset: %v", err)
		}
	}

	confirm(managed(protocol.TierPreview, "k/p.jpg", 100, 2000))
	confirm(managed(protocol.TierOriginal, "k/o.nef", 1000, 2000))
	wantUsed(t, s, user, 1100)
	confirm(managed(protocol.TierOriginal, "k/o.nef", 700, 2000)) // ghi đè tại chỗ
	wantUsed(t, s, user, 800)
	confirm(managed(protocol.TierOriginal, "k/o.jpg", 1900, 2000)) // khoá khác, vừa khít
	wantUsed(t, s, user, 2000)

	// Chuyển sang Drive: dung lượng của TA phải về phần còn lại.
	confirm(store.AssetCommit{Tier: protocol.TierOriginal, Provider: storage.ProviderGoogleDrive,
		StorageKey: "drive-id", ByteSize: 5000, QuotaBytes: -1})
	wantUsed(t, s, user, 100)

	img, err := s.GetImage(ctx, imgs[0])
	if err != nil {
		t.Fatalf("GetImage: %v", err)
	}
	if a := img.Assets[protocol.TierOriginal]; a.Provider != "google_drive" || a.StorageKey != "drive-id" {
		t.Errorf("asset = %+v", a)
	}
}

// testQuotaHoldsUnderConcurrency: nhiều ảnh confirm cùng lúc, qua hai buổi chụp khác
// nhau để khoá buổi chụp không vô tình che mất lỗi.
func testQuotaHoldsUnderConcurrency(t *testing.T, s store.Store) {
	ctx := context.Background()
	user, _, imgs := userWithImages(t, s, 6)
	second := mkSessionFor(t, s, user, "Buổi hai", longAgo)
	in := mkImages(1, 6)
	res, err := s.BatchUpsertImages(ctx, second, in)
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	for _, item := range in {
		imgs = append(imgs, res.IDs[item.ClientID])
	}

	errs := make([]error, len(imgs))
	var wg sync.WaitGroup
	for i, id := range imgs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = s.ConfirmAsset(ctx, id, managed(protocol.TierOriginal, "k/"+id, 100, 500))
		}()
	}
	wg.Wait()

	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, storage.ErrQuotaExceeded):
			t.Errorf("lỗi lạ: %v", err)
		}
	}
	if ok != 5 {
		t.Errorf("%d confirm lọt qua, hạn mức chỉ đủ cho 5", ok)
	}
	wantUsed(t, s, user, 500)
}

func testQuotaRejectionKeepsOldAsset(t *testing.T, s store.Store) {
	ctx := context.Background()
	user, _, imgs := userWithImages(t, s, 1)
	if err := s.ConfirmAsset(ctx, imgs[0], managed(protocol.TierOriginal, "k/o.nef", 100, 500)); err != nil {
		t.Fatalf("ConfirmAsset: %v", err)
	}
	original := func() (protocol.AssetRecord, bool) {
		img, err := s.GetImage(ctx, imgs[0])
		if err != nil {
			t.Fatalf("GetImage: %v", err)
		}
		a, ok := img.Assets[protocol.TierOriginal]
		return a, ok
	}

	// Khoá khác: bản cũ vẫn nằm nguyên trên storage nên phải giữ.
	err := s.ConfirmAsset(ctx, imgs[0], managed(protocol.TierOriginal, "k/o.jpg", 900, 500))
	if !errors.Is(err, storage.ErrQuotaExceeded) {
		t.Fatalf("lỗi = %v, muốn ErrQuotaExceeded", err)
	}
	if a, _ := original(); a.StorageKey != "k/o.nef" {
		t.Errorf("asset = %+v, muốn còn bản cũ", a)
	}
	wantUsed(t, s, user, 100)

	// Cùng khoá: bản cũ đã bị ghi đè, giữ lại là trỏ tới một file sắp bị xoá.
	err = s.ConfirmAsset(ctx, imgs[0], managed(protocol.TierOriginal, "k/o.nef", 900, 500))
	if !errors.Is(err, storage.ErrQuotaExceeded) {
		t.Fatalf("lỗi = %v, muốn ErrQuotaExceeded", err)
	}
	if a, ok := original(); ok {
		t.Errorf("còn asset trỏ tới file đã bị ghi đè: %+v", a)
	}
	wantUsed(t, s, user, 0)
}

// testOverQuotaUserCanShrink: gói hết hạn thì người dùng nằm trên hạn mức. Retry confirm
// và thay bằng file nhỏ hơn vẫn phải chạy.
func testOverQuotaUserCanShrink(t *testing.T, s store.Store) {
	ctx := context.Background()
	user, _, imgs := userWithImages(t, s, 1)
	for _, c := range []store.AssetCommit{
		managed(protocol.TierOriginal, "k/o", 1000, 1000),
		managed(protocol.TierOriginal, "k/o", 1000, 10),
		managed(protocol.TierOriginal, "k/o", 600, 10),
	} {
		if err := s.ConfirmAsset(ctx, imgs[0], c); err != nil {
			t.Errorf("size=%d quota=%d: %v", c.ByteSize, c.QuotaBytes, err)
		}
	}
	wantUsed(t, s, user, 600)
}

func testDeleteFreesUsage(t *testing.T, s store.Store) {
	ctx := context.Background()
	user, _, imgs := userWithImages(t, s, 2)
	for i, id := range imgs {
		if err := s.ConfirmAsset(ctx, id, managed(protocol.TierOriginal, fmt.Sprintf("k/%d", i), 100, 500)); err != nil {
			t.Fatalf("ConfirmAsset: %v", err)
		}
	}
	if err := s.ConfirmAsset(ctx, imgs[0], store.AssetCommit{Tier: protocol.TierExport,
		Provider: storage.ProviderGoogleDrive, StorageKey: "drive-id", ByteSize: 9, QuotaBytes: -1}); err != nil {
		t.Fatalf("ConfirmAsset drive: %v", err)
	}

	for i := 0; i < 2; i++ { // xoá hai lần không được trừ hai lần
		if err := s.SoftDeleteImage(ctx, imgs[0]); err != nil {
			t.Fatalf("SoftDeleteImage: %v", err)
		}
	}
	wantUsed(t, s, user, 100)

	// Upload về tới nơi sau khi ảnh đã bị xoá trên thiết bị khác.
	err := s.ConfirmAsset(ctx, imgs[0], managed(protocol.TierPreview, "k/muon", 100, 500))
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("confirm vào ảnh đã xoá: %v, muốn ErrNotFound", err)
	}
	wantUsed(t, s, user, 100)

	// File trong Drive là của người dùng: vẫn còn dấu vết để tra ra.
	img, err := s.GetImage(ctx, imgs[0])
	if err != nil {
		t.Fatalf("GetImage: %v", err)
	}
	if len(img.Assets) != 1 || img.Assets[protocol.TierExport].StorageKey != "drive-id" {
		t.Errorf("asset sau khi xoá = %+v, muốn chỉ còn bản trên Drive", img.Assets)
	}
}

func testPurgeNeverTouchesLiveObjects(t *testing.T, s store.Store) {
	ctx := context.Background()
	user, _, imgs := userWithImages(t, s, 1)
	schedule := func(key string, at time.Time) {
		t.Helper()
		if err := s.DeferObjectDelete(ctx, storage.ProviderManaged, user, key, at); err != nil {
			t.Fatalf("DeferObjectDelete: %v", err)
		}
	}

	schedule("k/live", longAgo)
	if err := s.ConfirmAsset(ctx, imgs[0], managed(protocol.TierOriginal, "k/live", 100, 500)); err != nil {
		t.Fatalf("ConfirmAsset: %v", err)
	}
	schedule("k/bo-do", longAgo)
	schedule("k/chua-toi-han", time.Date(2999, 1, 1, 0, 0, 0, 0, time.UTC))
	if got := purge(t, s); !slices.Equal(got, []string{"k/bo-do"}) {
		t.Errorf("dọn %v, muốn chỉ [k/bo-do]", got)
	}

	// Xin URL để thay file rồi bỏ dở: khoá có lịch xoá NHƯNG vẫn đang được dùng.
	schedule("k/live", longAgo)
	if got := purge(t, s); len(got) != 0 {
		t.Errorf("XOÁ MẤT FILE ĐANG DÙNG: %v", got)
	}

	if err := s.SoftDeleteImage(ctx, imgs[0]); err != nil {
		t.Fatalf("SoftDeleteImage: %v", err)
	}
	if got := purge(t, s); len(got) != 0 {
		t.Errorf("dọn %v ngay sau khi xoá ảnh — URL upload có thể còn hạn", got)
	}
	schedule("k/live", longAgo)
	if got := purge(t, s); !slices.Equal(got, []string{"k/live"}) {
		t.Errorf("dọn %v, muốn [k/live] sau khi ảnh đã xoá", got)
	}
}
