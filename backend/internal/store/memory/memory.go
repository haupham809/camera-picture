// Package memory là bản Store lưu trong bộ nhớ, dùng cho test và chạy thử local.
//
// KHÔNG dùng cho production: không bền, không chịu được nhiều tiến trình. Nó tồn
// tại để logic đồng bộ delta — phần dễ sai nhất của backend — được test kỹ mà
// không cần dựng Postgres.
package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/tags"
)

const defaultLimit = 500

type imageRow struct {
	rec       protocol.ImageRecord
	sessionID string
}

type Store struct {
	mu       sync.Mutex
	newID    store.IDGen
	now      store.Clock
	sessions map[string]*store.Session
	clients  map[string]*store.Client
	cameras  map[string]*store.Camera
	images   map[string]*imageRow
	// byClient khoá theo (sessionID, clientID) — nền tảng của tính idempotent.
	byClient map[string]string
	edits    map[string]*protocol.EditRecord
	// history giữ các trạng thái chỉnh sửa của từng ảnh, MỚI NHẤT trước.
	history map[string][]protocol.EditHistoryEntry
	// gc là hàng đợi object chờ xoá, đối ứng của bảng storage_gc.
	gc map[gcKey]gcEntry
	// studioMembers theo studioOwnerID -> userID; studioInvites theo id.
	studioMembers map[string]map[string]store.StudioMember
	studioInvites map[string]store.StudioInvite

	onRevision func(sessionID string, revision int64)
}

// OnRevision đăng ký hàm nhận mỗi revision mới, đối ứng của NOTIFY ở bản Postgres. Gọi
// trước khi dùng store. fn chạy khi store đang giữ khoá nên không được chặn.
func (s *Store) OnRevision(fn func(sessionID string, revision int64)) { s.onRevision = fn }

type gcKey struct {
	provider storage.ProviderID
	key      string
}

type gcEntry struct {
	userID    string
	notBefore time.Time
}

func New(idGen store.IDGen, clock store.Clock) *Store {
	return &Store{
		newID:         idGen,
		now:           clock,
		sessions:      map[string]*store.Session{},
		clients:       map[string]*store.Client{},
		cameras:       map[string]*store.Camera{},
		images:        map[string]*imageRow{},
		byClient:      map[string]string{},
		edits:         map[string]*protocol.EditRecord{},
		history:       map[string][]protocol.EditHistoryEntry{},
		gc:            map[gcKey]gcEntry{},
		studioMembers: map[string]map[string]store.StudioMember{},
		studioInvites: map[string]store.StudioInvite{},
	}
}

// looksLikeUUID chỉ kiểm HÌNH DẠNG, không kiểm phiên bản hay checksum: mục đích
// là khớp hành vi của cột uuid trong Postgres, nơi mọi chuỗi sai dạng đều bị từ
// chối trước khi chạm tới khoá ngoại.
func looksLikeUUID(v string) bool {
	if len(v) != 36 {
		return false
	}
	for i, c := range v {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}

func clientKey(sessionID, clientID string) string {
	return sessionID + "\x00" + clientID
}

// cloneImage sao chép SÂU bản ghi ảnh trước khi trả ra ngoài.
//
// Copy nông là không đủ và đây là chỗ dễ bỏ sót: `rec := row.rec` sao chép struct
// nhưng `Assets` là map, nên bản sao vẫn trỏ tới CÙNG map với store. Người gọi
// đọc map đó trong khi một goroutine khác chạy ConfirmAsset là tranh chấp dữ
// liệu thật — mutex không bảo vệ được gì sau khi giá trị đã rời khỏi hàm.
func cloneImage(rec protocol.ImageRecord) protocol.ImageRecord {
	if rec.Assets != nil {
		assets := make(map[protocol.AssetTier]protocol.AssetRecord, len(rec.Assets))
		for k, v := range rec.Assets {
			assets[k] = v
		}
		rec.Assets = assets
	}
	rec.EXIF = cloneOverrides(rec.EXIF)
	rec.Look = cloneLook(rec.Look)
	return rec
}

func cloneLook(l *protocol.Look) *protocol.Look {
	if l == nil {
		return nil
	}
	return &protocol.Look{PresetID: l.PresetID, Overrides: cloneOverrides(l.Overrides)}
}

func cloneSession(sess store.Session) store.Session {
	sess.Look = cloneLook(sess.Look)
	return sess
}

// cloneOverrides sao chép map do caller cấp hoặc do store giữ, cùng lý do với
// cloneImage.
func cloneOverrides(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneTags(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	return append([]string(nil), in...)
}

func cloneEdit(rec protocol.EditRecord) protocol.EditRecord {
	rec.Overrides = cloneOverrides(rec.Overrides)
	rec.Tags = cloneTags(rec.Tags)
	return rec
}

// nextRevision cấp một revision MỚI cho mỗi bản ghi thay đổi.
//
// Cấp riêng từng bản ghi chứ không dùng chung một revision cho cả lô: nếu nhiều
// bản ghi cùng revision, phân trang sẽ bỏ sót. Xem hợp đồng của Store.Changes.
func (s *Store) nextRevision(sess *store.Session) int64 {
	sess.Revision++
	if s.onRevision != nil {
		s.onRevision(sess.ID, sess.Revision)
	}
	return sess.Revision
}

func (s *Store) CreateSession(ctx context.Context, userID, name, clientName string, startedAt time.Time) (store.Session, error) {
	return s.CreateSessionWithClient(ctx, userID, name, clientName, "", startedAt)
}

func matchesAll(text string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

func (s *Store) ListSessions(_ context.Context, userID, query string, limit int, before *store.SessionCursor) ([]store.SessionSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	words := store.SearchWords(query)
	out := []store.SessionSummary{}
	for _, sess := range s.sessions {
		if sess.UserID != userID {
			continue
		}
		if !matchesAll(store.FoldText(sess.Name+" "+sess.ClientName), words) {
			continue
		}
		if before != nil && !newer(before.StartedAt, before.ID, sess.StartedAt, sess.ID) {
			continue
		}
		out = append(out, store.SessionSummary{Session: cloneSession(*sess)})
	}
	sort.Slice(out, func(i, j int) bool {
		return newer(out[i].StartedAt, out[i].ID, out[j].StartedAt, out[j].ID)
	})
	if n := store.ClampSessionLimit(limit); len(out) > n {
		out = out[:n]
	}

	at := make(map[string]int, len(out))
	for i := range out {
		at[out[i].ID] = i
	}
	for _, row := range s.images {
		if i, ok := at[row.sessionID]; ok && !row.rec.Deleted {
			out[i].ShotCount++
		}
	}
	return out, nil
}

// newer: a đứng TRƯỚC b trong danh sách mới-nhất-trước. Trùng giờ thì phân định
// bằng ID để thứ tự là toàn phần.
func newer(aAt time.Time, aID string, bAt time.Time, bID string) bool {
	if !aAt.Equal(bAt) {
		return aAt.After(bAt)
	}
	return aID > bID
}

func (s *Store) GetSession(_ context.Context, sessionID string) (store.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.sessions[sessionID]
	if !ok {
		return store.Session{}, store.ErrNotFound
	}
	return cloneSession(*sess), nil
}

func (s *Store) SetSessionLook(_ context.Context, sessionID string, look *protocol.Look) (store.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.sessions[sessionID]
	if !ok {
		return store.Session{}, store.ErrNotFound
	}
	sess.Look = cloneLook(look)
	return cloneSession(*sess), nil
}

func (s *Store) RenameSession(_ context.Context, sessionID, name, clientName string) (store.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.sessions[sessionID]
	if !ok {
		return store.Session{}, store.ErrNotFound
	}
	sess.Name, sess.ClientName = name, clientName
	return cloneSession(*sess), nil
}

func (s *Store) DeleteSession(_ context.Context, sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deleteSession(sessionID)
}

// DeleteUser là phần của store khi xoá tài khoản. File trên Drive không bị đụng tới, nên
// lịch xoá của chúng bị bỏ.
func (s *Store) DeleteUser(_ context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for id, sess := range s.sessions {
		if sess.UserID == userID {
			if err := s.deleteSession(id); err != nil {
				return err
			}
		}
	}
	for id, cam := range s.cameras {
		if cam.UserID == userID {
			delete(s.cameras, id)
		}
	}
	for id, cl := range s.clients {
		if cl.UserID == userID {
			delete(s.clients, id)
		}
	}
	// Tài khoản bị xoá biến mất khỏi mọi studio, và studio của họ bị gỡ cùng.
	s.deleteUserStudioRows(userID)
	soon := s.now().Add(store.ObjectGCDelay)
	for k, e := range s.gc {
		switch {
		case e.userID != userID:
		case k.provider != storage.ProviderManaged:
			delete(s.gc, k)
		case e.notBefore.After(soon):
			e.notBefore = soon
			s.gc[k] = e
		}
	}
	return nil
}

// deleteSession: gọi khi đang giữ khoá.
func (s *Store) deleteSession(sessionID string) error {
	sess, ok := s.sessions[sessionID]
	if !ok {
		return store.ErrNotFound
	}
	for id, row := range s.images {
		if row.sessionID != sessionID {
			continue
		}
		for _, a := range row.rec.Assets {
			if a.Provider == string(storage.ProviderManaged) {
				s.deferDelete(storage.ProviderManaged, sess.UserID, a.StorageKey, s.now().Add(store.ObjectGCDelay))
			}
		}
		delete(s.byClient, clientKey(sessionID, row.rec.ClientID))
		delete(s.edits, id)
		delete(s.history, id)
		delete(s.images, id)
	}
	delete(s.sessions, sessionID)
	return nil
}

func (s *Store) RegisterCamera(_ context.Context, userID string, in protocol.RegisterCameraRequest) (store.Camera, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, cam := range s.cameras {
		if cam.UserID == userID && cam.Manufacturer == in.Manufacturer && cam.Model == in.Model {
			// Danh tính giữ nguyên, phần đổi theo từng lần kết nối thì cập nhật.
			cam.Firmware = in.Firmware
			cam.Transport = in.Transport
			cam.Capabilities = append([]string(nil), in.Capabilities...)
			cam.LastSeenAt = s.now()
			return *cam, nil
		}
	}

	cam := &store.Camera{
		ID:           s.newID(),
		UserID:       userID,
		Manufacturer: in.Manufacturer,
		Model:        in.Model,
		Firmware:     in.Firmware,
		Transport:    in.Transport,
		Capabilities: append([]string(nil), in.Capabilities...),
		LastSeenAt:   s.now(),
	}
	s.cameras[cam.ID] = cam
	return *cam, nil
}

func (s *Store) GetCamera(_ context.Context, cameraID string) (store.Camera, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cam, ok := s.cameras[cameraID]
	if !ok {
		return store.Camera{}, store.ErrNotFound
	}
	return *cam, nil
}

func (s *Store) BatchUpsertImages(_ context.Context, sessionID string, in []protocol.ImageInput) (store.BatchResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.sessions[sessionID]
	if !ok {
		return store.BatchResult{}, store.ErrNotFound
	}

	now := s.now()
	res := store.BatchResult{IDs: make(map[string]string, len(in))}

	for _, item := range in {
		if item.ClientID == "" {
			return store.BatchResult{}, fmt.Errorf("%w: clientId rỗng", store.ErrConflict)
		}
		if err := s.checkCamera(item.CameraID, sess.UserID); err != nil {
			return store.BatchResult{}, err
		}
		key := clientKey(sessionID, item.ClientID)

		if id, exists := s.byClient[key]; exists {
			row := s.images[id]
			// Chỉ cấp revision mới khi nội dung THẬT SỰ đổi. Nếu không, mỗi lần
			// client retry mù sẽ đẩy revision lên và làm mọi client khác phải
			// đồng bộ lại vô ích — một vòng lặp tự nuôi rất tốn pin và băng thông.
			if sameImage(row.rec, item) {
				res.IDs[item.ClientID] = id
				continue
			}
			applyInput(&row.rec, item)
			row.rec.Revision = s.nextRevision(sess)
			row.rec.UpdatedAt = now
			res.IDs[item.ClientID] = id
			res.Updated++
			continue
		}

		id := s.newID()
		rec := protocol.ImageRecord{ID: id, ClientID: item.ClientID, Look: cloneLook(sess.Look)}
		applyInput(&rec, item)
		rec.Revision = s.nextRevision(sess)
		rec.UpdatedAt = now

		s.images[id] = &imageRow{rec: rec, sessionID: sessionID}
		s.byClient[key] = id
		res.IDs[item.ClientID] = id
		res.Created++
	}

	res.Revision = sess.Revision
	return res, nil
}

// checkCamera từ chối ảnh trỏ tới máy ảnh không tồn tại hoặc của người khác.
//
// Gọi phải giữ s.mu.
func (s *Store) checkCamera(cameraID, userID string) error {
	// Rỗng là hợp lệ: ảnh nhập từ nguồn khác, hoặc client cũ chưa đăng ký máy.
	if cameraID == "" {
		return nil
	}
	cam, ok := s.cameras[cameraID]
	if !ok || cam.UserID != userID {
		// Cùng một lỗi cho "không tồn tại" và "của người khác": phân biệt hai
		// trường hợp là cho phép dò id máy ảnh của người lạ.
		return fmt.Errorf("%w: cameraId không thuộc tài khoản này", store.ErrInvalidInput)
	}
	return nil
}

func applyInput(rec *protocol.ImageRecord, in protocol.ImageInput) {
	rec.Filename = in.Filename
	rec.Format = in.Format
	rec.ByteSize = in.ByteSize
	rec.CapturedAt = in.CapturedAt
	rec.IsRaw = in.IsRaw
	if in.CameraID != "" { // xem sameImage trong bản pg
		rec.CameraID = in.CameraID
	}
	rec.EXIF = nil
	if len(in.EXIF) > 0 {
		// Qua JSON để số có cùng kiểu với bản đọc lại từ jsonb.
		rec.EXIF, _ = canonicalJSON(in.EXIF).(map[string]any)
	}
}

func canonicalJSON(m map[string]any) any {
	b, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

func sameImage(rec protocol.ImageRecord, in protocol.ImageInput) bool {
	return rec.Filename == in.Filename &&
		rec.Format == in.Format &&
		rec.ByteSize == in.ByteSize &&
		rec.CapturedAt.Equal(in.CapturedAt) &&
		rec.IsRaw == in.IsRaw &&
		(in.CameraID == "" || rec.CameraID == in.CameraID) &&
		(len(rec.EXIF) == 0 && len(in.EXIF) == 0 ||
			reflect.DeepEqual(any(rec.EXIF), canonicalJSON(in.EXIF)))
}

func (s *Store) Changes(_ context.Context, sessionID string, since int64, limit int) (protocol.ChangesResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.sessions[sessionID]
	if !ok {
		return protocol.ChangesResponse{}, store.ErrNotFound
	}
	if limit <= 0 || limit > defaultLimit {
		limit = defaultLimit
	}

	// Ảnh và chỉnh sửa dùng CHUNG một bộ đếm revision của session, nên có thể
	// trộn rồi sắp xếp chung. Nếu tách hai con trỏ riêng, client sẽ phải giữ hai
	// trạng thái và rất dễ lệch nhau.
	type entry struct {
		rev   int64
		image *protocol.ImageRecord
		edit  *protocol.EditRecord
	}
	var all []entry

	for _, row := range s.images {
		if row.sessionID != sessionID || row.rec.Revision <= since {
			continue
		}
		rec := cloneImage(row.rec)
		all = append(all, entry{rev: rec.Revision, image: &rec})
	}
	for imageID, ed := range s.edits {
		row, ok := s.images[imageID]
		if !ok || row.sessionID != sessionID || ed.Revision <= since {
			continue
		}
		e := cloneEdit(*ed)
		all = append(all, entry{rev: e.Revision, edit: &e})
	}

	sort.Slice(all, func(i, j int) bool { return all[i].rev < all[j].rev })

	resp := protocol.ChangesResponse{Revision: since, SessionLook: cloneLook(sess.Look)}
	if len(all) > limit {
		all = all[:limit]
		resp.HasMore = true
	}
	for _, e := range all {
		if e.image != nil {
			resp.Images = append(resp.Images, *e.image)
		} else {
			resp.Edits = append(resp.Edits, *e.edit)
		}
		resp.Revision = e.rev
	}

	// Không có thay đổi nào: trả về revision hiện tại của session để client
	// nhảy thẳng tới đầu hàng đợi thay vì hỏi lại từ con trỏ cũ.
	if len(all) == 0 {
		resp.Revision = sess.Revision
	}
	return resp, nil
}

func (s *Store) PutEdit(_ context.Context, imageID string, in protocol.PutEditRequest) (protocol.EditRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row, ok := s.images[imageID]
	if !ok {
		return protocol.EditRecord{}, store.ErrNotFound
	}
	// Bản pg có cột uuid nên tự chặn presetId rác; bản này phải chặn tay, nếu
	// không hai bản hành xử khác nhau và mọi test ở tầng trên sẽ xanh trong khi
	// production trả lỗi. Đó đúng là thứ bộ test tuân thủ sinh ra để chặn.
	if in.PresetID != "" && !looksLikeUUID(in.PresetID) {
		return protocol.EditRecord{}, fmt.Errorf("%w: presetId không hợp lệ", store.ErrInvalidInput)
	}
	sess := s.sessions[row.sessionID]

	// Giải quyết xung đột: last-write-wins.
	//
	// Chấp nhận được vì trên thực tế một ảnh gần như luôn được chỉnh trên một
	// thiết bị tại một thời điểm. Nếu sau này xuất hiện khiếu nại "mất chỉnh
	// sửa", UpdatedByDevice là manh mối để chẩn đoán, và khi đó mới cân nhắc
	// khoá lạc quan theo revision.
	rec := protocol.EditRecord{
		ImageID:  imageID,
		PresetID: in.PresetID,
		// Copy map do caller cấp: giữ tham chiếu nghĩa là caller vẫn sửa được
		// dữ liệu đã nằm trong store, sau khi mutex đã nhả.
		Overrides:       cloneOverrides(in.Overrides),
		Rating:          in.Rating,
		Flagged:         in.Flagged,
		Rejected:        in.Rejected,
		Tags:            cloneTags(in.Tags),
		Revision:        s.nextRevision(sess),
		UpdatedAt:       s.now(),
		UpdatedByDevice: in.DeviceID,
	}
	// Trạng thái y hệt bản đang có (retry mù, khôi phục đúng bản hiện tại) không
	// thành một phiên bản lịch sử mới: lịch sử là các trạng thái khác nhau, còn
	// việc lệnh đã tới nơi thì thể hiện qua revision mới ở trên.
	if prev, ok := s.edits[imageID]; !ok || !sameEditState(*prev, rec) {
		entry := protocol.EditHistoryEntry{
			ID:              s.newID(),
			ImageID:         imageID,
			Revision:        rec.Revision,
			PresetID:        rec.PresetID,
			Overrides:       cloneOverrides(rec.Overrides),
			Rating:          rec.Rating,
			Flagged:         rec.Flagged,
			Rejected:        rec.Rejected,
			Tags:            cloneTags(rec.Tags),
			UpdatedByDevice: rec.UpdatedByDevice,
			RecordedAt:      rec.UpdatedAt,
		}
		list := append([]protocol.EditHistoryEntry{entry}, s.history[imageID]...)
		if len(list) > store.EditHistoryKeep {
			list = list[:store.EditHistoryKeep]
		}
		s.history[imageID] = list
	}

	s.edits[imageID] = &rec
	return cloneEdit(rec), nil
}

func sameEditState(a, b protocol.EditRecord) bool {
	return a.PresetID == b.PresetID && a.Rating == b.Rating &&
		a.Flagged == b.Flagged && a.Rejected == b.Rejected &&
		tags.Equal(a.Tags, b.Tags) &&
		sameOverrides(a.Overrides, b.Overrides)
}

// sameOverrides so sánh theo JSON chuẩn hoá: số nguyên trong Go và số đọc lại từ jsonb
// khác kiểu dù cùng giá trị.
func sameOverrides(a, b map[string]any) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(canonicalJSON(a), canonicalJSON(b))
}

func cloneHistoryEntry(e protocol.EditHistoryEntry) protocol.EditHistoryEntry {
	e.Overrides = cloneOverrides(e.Overrides)
	e.Tags = cloneTags(e.Tags)
	return e
}

func (s *Store) EditHistory(_ context.Context, imageID string, limit int) ([]protocol.EditHistoryEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.images[imageID]; !ok {
		return nil, store.ErrNotFound
	}
	list := s.history[imageID]
	if n := store.ClampEditHistoryLimit(limit); len(list) > n {
		list = list[:n]
	}
	out := make([]protocol.EditHistoryEntry, 0, len(list))
	for _, e := range list {
		out = append(out, cloneHistoryEntry(e))
	}
	return out, nil
}

func (s *Store) GetEditHistoryEntry(_ context.Context, imageID, entryID string) (protocol.EditHistoryEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.images[imageID]; !ok {
		return protocol.EditHistoryEntry{}, store.ErrNotFound
	}
	for _, e := range s.history[imageID] {
		if e.ID == entryID {
			return cloneHistoryEntry(e), nil
		}
	}
	return protocol.EditHistoryEntry{}, store.ErrNotFound
}

func (s *Store) ConfirmAsset(_ context.Context, imageID string, in store.AssetCommit) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	row, ok := s.images[imageID]
	if !ok || row.rec.Deleted {
		return store.ErrNotFound
	}
	userID := s.sessions[row.sessionID].UserID
	old, hadOld := row.rec.Assets[in.Tier]
	managed := in.Provider == storage.ProviderManaged

	delta := -managedSize(old)
	if managed {
		delta += in.ByteSize
	}
	touch := func() {
		// Asset đổi là thay đổi client khác cần biết, nên phải cấp revision mới.
		row.rec.Revision = s.nextRevision(s.sessions[row.sessionID])
		row.rec.UpdatedAt = s.now()
	}

	if in.QuotaBytes >= 0 && delta > 0 && delta > in.QuotaBytes-s.used(userID) {
		s.deferDelete(in.Provider, userID, in.StorageKey, s.now().Add(store.ObjectGCDelay))
		if hadOld && old.Provider == string(in.Provider) && old.StorageKey == in.StorageKey {
			delete(row.rec.Assets, in.Tier)
			touch()
		}
		return storage.ErrQuotaExceeded
	}

	if row.rec.Assets == nil {
		row.rec.Assets = map[protocol.AssetTier]protocol.AssetRecord{}
	}
	row.rec.Assets[in.Tier] = protocol.AssetRecord{
		Provider:   string(in.Provider),
		StorageKey: in.StorageKey,
		ByteSize:   in.ByteSize,
		Width:      in.Width,
		Height:     in.Height,
	}
	delete(s.gc, gcKey{in.Provider, in.StorageKey})
	if old.Provider == string(storage.ProviderManaged) && old.StorageKey != in.StorageKey {
		s.deferDelete(storage.ProviderManaged, userID, old.StorageKey, s.now().Add(store.ObjectGCDelay))
	}
	touch()
	return nil
}

func managedSize(a protocol.AssetRecord) int64 {
	if a.Provider == string(storage.ProviderManaged) {
		return a.ByteSize
	}
	return 0
}

func (s *Store) Used(_ context.Context, userID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.used(userID), nil
}

// used tính lại từ đầu mỗi lần. Chậm, nhưng không thể lệch — nên nó cũng là chuẩn
// để bộ test tuân thủ đối chiếu con số đếm dồn của bản pg.
func (s *Store) used(userID string) int64 {
	var total int64
	for _, row := range s.images {
		if s.sessions[row.sessionID].UserID != userID {
			continue
		}
		for _, a := range row.rec.Assets {
			total += managedSize(a)
		}
	}
	return total
}

func (s *Store) DeferObjectDelete(_ context.Context, p storage.ProviderID, userID, key string, notBefore time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deferDelete(p, userID, key, notBefore)
	return nil
}

func (s *Store) deferDelete(p storage.ProviderID, userID, key string, notBefore time.Time) {
	s.gc[gcKey{p, key}] = gcEntry{userID: userID, notBefore: notBefore}
}

// PurgeObjects giữ khoá suốt lúc gọi del, nên del KHÔNG được gọi ngược vào store.
func (s *Store) PurgeObjects(ctx context.Context, limit int, del store.DeleteObjectFunc) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	live := map[gcKey]bool{}
	for _, row := range s.images {
		for _, a := range row.rec.Assets {
			live[gcKey{storage.ProviderID(a.Provider), a.StorageKey}] = true
		}
	}

	now := s.now()
	var purged int
	var errs []error
	for k, e := range s.gc {
		if purged+len(errs) >= limit {
			break
		}
		if e.notBefore.After(now) {
			continue
		}
		if !live[k] {
			if err := del(ctx, k.provider, e.userID, k.key); err != nil {
				errs = append(errs, err)
				continue
			}
			purged++
		}
		delete(s.gc, k)
	}
	return purged, errors.Join(errs...)
}

func (s *Store) GetImage(_ context.Context, imageID string) (protocol.ImageRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row, ok := s.images[imageID]
	if !ok {
		return protocol.ImageRecord{}, store.ErrNotFound
	}
	return cloneImage(row.rec), nil
}

func (s *Store) GetEdit(_ context.Context, imageID string) (protocol.EditRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.images[imageID]; !ok {
		return protocol.EditRecord{}, store.ErrNotFound
	}
	if e, ok := s.edits[imageID]; ok {
		return cloneEdit(*e), nil
	}
	return protocol.EditRecord{ImageID: imageID}, nil
}

func (s *Store) SessionOfImage(_ context.Context, imageID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row, ok := s.images[imageID]
	if !ok {
		return "", store.ErrNotFound
	}
	return row.sessionID, nil
}

// SoftDeleteImage đánh dấu xoá thay vì xoá hẳn.
//
// Bản ghi phải ở lại để lần đồng bộ sau còn báo được cho các client khác biết mà
// gỡ khỏi danh sách. Xoá hẳn thì client offline sẽ không bao giờ biết.
func (s *Store) SoftDeleteImage(_ context.Context, imageID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	row, ok := s.images[imageID]
	if !ok {
		return store.ErrNotFound
	}
	if row.rec.Deleted {
		return nil
	}
	userID := s.sessions[row.sessionID].UserID
	for tier, a := range row.rec.Assets {
		if a.Provider == string(storage.ProviderManaged) {
			s.deferDelete(storage.ProviderManaged, userID, a.StorageKey, s.now().Add(store.ObjectGCDelay))
			delete(row.rec.Assets, tier)
		}
	}
	row.rec.Deleted = true
	row.rec.Revision = s.nextRevision(s.sessions[row.sessionID])
	row.rec.UpdatedAt = s.now()
	return nil
}

var _ store.Store = (*Store)(nil)
