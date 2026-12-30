package gallery

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

// ImageSource là phần của store.Store mà bản trong bộ nhớ cần để biết buổi chụp có
// những ảnh nào. Bản Postgres đọc thẳng bảng nên không cần.
type ImageSource interface {
	GetSession(ctx context.Context, sessionID string) (store.Session, error)
	Changes(ctx context.Context, sessionID string, since int64, limit int) (protocol.ChangesResponse, error)
}

var _ ImageSource = store.Store(nil)

type favKey struct{ image, viewer string }

type memShare struct {
	Share
	favs     map[favKey]bool
	comments []Comment
	viewers  map[string]time.Time
	hits     map[string]*memHits
	subs     []Submission // cũ nhất trước
	receipts []Receipt    // cũ nhất trước
	orders   []PhotoOrder // cũ nhất trước
	insights map[string]*memInsight
}

type memInsight struct {
	opens, reopen int
	dwellMs       int64
}

// openSub trả bản chốt còn hiệu lực. Gọi khi đang giữ khoá.
func (s *memShare) openSub() *Submission {
	// Chỉ bản cuối có thể còn hiệu lực: chốt lại đòi bản trước đã được mở lại.
	if n := len(s.subs); n > 0 && s.subs[n-1].ReopenedAt == nil {
		return &s.subs[n-1]
	}
	return nil
}

// currentReceipt trả biên nhận còn hiệu lực. Gọi khi đang giữ khoá.
func (s *memShare) currentReceipt() *Receipt {
	if n := len(s.receipts); n > 0 && s.receipts[n-1].ReopenedAt == nil {
		return &s.receipts[n-1]
	}
	return nil
}

type memHits struct {
	start time.Time
	count int
}

// MemRepo dùng cho dev không có Postgres và cho unit test.
type MemRepo struct {
	src      ImageSource
	mu       sync.Mutex
	shares   map[string]*memShare
	logos    map[string]WatermarkLogo // theo userID
	branding map[string]AlbumBranding // theo userID
	// orderSettings theo userID; không có khoá là chưa đặt.
	orderSettings map[string]OrderSettings
	// payments theo chủ studio (ownerID), cũ nhất trước.
	payments map[string][]PaymentTransaction
}

func NewMemRepo(src ImageSource) *MemRepo {
	return &MemRepo{src: src, shares: map[string]*memShare{}, logos: map[string]WatermarkLogo{}, branding: map[string]AlbumBranding{}, orderSettings: map[string]OrderSettings{}, payments: map[string][]PaymentTransaction{}}
}

func cloneShareLogo(l *ShareLogo) *ShareLogo {
	if l == nil {
		return nil
	}
	c := *l
	c.SHA256 = bytes.Clone(l.SHA256)
	if l.PNG != nil {
		c.PNG = bytes.Clone(l.PNG)
	}
	return &c
}

// metaShareLogo giống bản Postgres đọc lại: có thông tin định vị, không kèm PNG.
func metaShareLogo(l *ShareLogo) *ShareLogo {
	c := cloneShareLogo(l)
	if c != nil {
		c.PNG = nil
	}
	return c
}

func cloneLogo(l WatermarkLogo) WatermarkLogo {
	l.PNG = bytes.Clone(l.PNG)
	l.SHA256 = bytes.Clone(l.SHA256)
	return l
}

func cloneBrandingImage(img *BrandingImage) *BrandingImage {
	if img == nil {
		return nil
	}
	c := *img
	c.PNG = bytes.Clone(img.PNG)
	c.SHA256 = bytes.Clone(img.SHA256)
	return &c
}

func cloneBranding(b AlbumBranding) AlbumBranding {
	b.Logo = cloneBrandingImage(b.Logo)
	b.Cover = cloneBrandingImage(b.Cover)
	return b
}

// metaBranding giống bản Postgres đọc lại: chỉ metadata ảnh, không kèm PNG.
func metaBranding(b AlbumBranding) AlbumBranding {
	c := cloneBranding(b)
	for _, img := range []*BrandingImage{c.Logo, c.Cover} {
		if img != nil {
			img.PNG = nil
		}
	}
	return c
}

func (m *MemRepo) ownsSession(ctx context.Context, ownerID, sessionID string) error {
	sess, err := m.src.GetSession(ctx, sessionID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && sess.UserID != ownerID) {
		return ErrNotFound
	}
	return err
}

func (m *MemRepo) CreateShare(ctx context.Context, s Share, maxActive int) error {
	if err := m.ownsSession(ctx, s.OwnerID, s.SessionID); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, o := range m.shares {
		if o.SessionID == s.SessionID && o.active(s.CreatedAt) {
			n++
		}
	}
	if n >= maxActive {
		return ErrLimit
	}
	cp := s
	cp.Logo = cloneShareLogo(s.Logo)
	m.shares[s.ID] = &memShare{
		Share: cp, favs: map[favKey]bool{},
		viewers: map[string]time.Time{}, hits: map[string]*memHits{},
		insights: map[string]*memInsight{},
	}
	return nil
}

func (m *MemRepo) SharesOfSession(ctx context.Context, ownerID, sessionID string) ([]ShareSummary, error) {
	if err := m.ownsSession(ctx, ownerID, sessionID); err != nil {
		return nil, err
	}
	recs, err := m.records(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []ShareSummary{}
	for _, s := range m.shares {
		if s.SessionID != sessionID {
			continue
		}
		sum := ShareSummary{Share: s.Share}
		sum.Logo = metaShareLogo(s.Logo)
		for _, r := range recs {
			if r.visible(s.Share) {
				sum.Photos++
			}
		}
		fb := s.feedback(recs)
		sum.Favourites, sum.Comments = len(fb.Favourites), len(fb.Comments)
		if sub := s.openSub(); sub != nil {
			cp := *sub
			cp.Photos = nil
			sum.Submission = &cp
		}
		if rc := s.currentReceipt(); rc != nil {
			sum.ReceiptSummary = receiptSummaryOf(*rc)
		}
		out = append(out, sum)
	}
	slices.SortFunc(out, func(a, b ShareSummary) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	return out, nil
}

func (m *MemRepo) SharesOfOwner(_ context.Context, ownerID string) ([]Share, error) {
	if !validID(ownerID) {
		return nil, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Share{}
	for _, s := range m.shares {
		if s.OwnerID != ownerID {
			continue
		}
		cp := s.Share
		cp.Logo = metaShareLogo(s.Logo)
		out = append(out, cp)
	}
	slices.SortFunc(out, func(a, b Share) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	return out, nil
}

func (m *MemRepo) ShareOwner(_ context.Context, shareID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.shares[shareID]
	if !ok {
		return "", ErrNotFound
	}
	return s.OwnerID, nil
}

func (m *MemRepo) RevokeShare(_ context.Context, ownerID, shareID string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.shares[shareID]
	if !ok || s.OwnerID != ownerID {
		return ErrNotFound
	}
	if s.RevokedAt == nil {
		s.RevokedAt = &at
	}
	clear(s.viewers)
	return nil
}

func (m *MemRepo) Feedback(ctx context.Context, ownerID, shareID string) (Feedback, error) {
	m.mu.Lock()
	s, ok := m.shares[shareID]
	m.mu.Unlock()
	if !ok || s.OwnerID != ownerID {
		return Feedback{}, ErrNotFound
	}
	recs, err := m.records(ctx, s.SessionID)
	if err != nil {
		return Feedback{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return s.feedback(recs), nil
}

func (m *MemRepo) AddInsights(ctx context.Context, sh Share, events []InsightEvent, caps InsightCaps, _ time.Time) error {
	recs, err := m.records(ctx, sh.SessionID)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[sh.ID]
	if s == nil {
		return ErrNotFound
	}
	for _, ev := range events {
		r := recs[ev.ImageID]
		if r == nil || !r.visible(s.Share) {
			continue
		}
		gi := s.insights[ev.ImageID]
		if gi == nil {
			gi = &memInsight{}
			s.insights[ev.ImageID] = gi
		}
		gi.opens = min(gi.opens+1, caps.MaxOpens)
		if ev.Reopen {
			gi.reopen = min(gi.reopen+1, caps.MaxReopen)
		}
		gi.dwellMs = min(gi.dwellMs+ev.DwellMs, caps.MaxDwellMs)
	}
	return nil
}

func (m *MemRepo) Insights(ctx context.Context, ownerID, shareID string) (InsightReport, error) {
	m.mu.Lock()
	s := m.shares[shareID]
	if s == nil || s.OwnerID != ownerID {
		m.mu.Unlock()
		return InsightReport{}, ErrNotFound
	}
	sessionID := s.SessionID
	m.mu.Unlock()
	recs, err := m.records(ctx, sessionID)
	if err != nil {
		return InsightReport{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s = m.shares[shareID]
	if s == nil || s.OwnerID != ownerID {
		return InsightReport{}, ErrNotFound
	}
	rep := InsightReport{Photos: []ImageInsight{}}
	visible := map[string]bool{}
	for _, p := range s.visible(recs, s.Share, nil) {
		visible[p.ID] = true
		ii := ImageInsight{ImageID: p.ID, Filename: p.Filename}
		if gi := s.insights[p.ID]; gi != nil {
			ii.Opens, ii.Reopen, ii.DwellMs = gi.opens, gi.reopen, gi.dwellMs
		}
		rep.Photos = append(rep.Photos, ii)
	}
	for id := range s.insights {
		if !visible[id] {
			rep.Hidden++
		}
	}
	return rep, nil
}

func (s *memShare) feedback(recs map[string]*memPhoto) Feedback {
	counts := map[string]int{}
	for k := range s.favs {
		if r := recs[k.image]; r != nil && !r.image.Deleted {
			counts[k.image]++
		}
	}
	fb := Feedback{Favourites: []FavouriteCount{}, Comments: []Comment{}}
	for id, n := range counts {
		fb.Favourites = append(fb.Favourites, FavouriteCount{ImageID: id, Count: n})
	}
	slices.SortFunc(fb.Favourites, func(a, b FavouriteCount) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.ImageID, b.ImageID))
	})
	for _, c := range s.comments {
		if r := recs[c.ImageID]; r != nil && !r.image.Deleted {
			fb.Comments = append(fb.Comments, c)
		}
	}
	return fb
}

func (m *MemRepo) ActiveShare(_ context.Context, tokenHash []byte, now time.Time) (Share, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.shares {
		if slices.Equal(s.TokenHash, tokenHash) && s.active(now) {
			out := s.Share
			out.Logo = metaShareLogo(s.Logo)
			return out, nil
		}
	}
	return Share{}, ErrNotFound
}

type memPhoto struct {
	image protocol.ImageRecord
	edit  protocol.EditRecord
}

func (m *MemRepo) records(ctx context.Context, sessionID string) (map[string]*memPhoto, error) {
	out := map[string]*memPhoto{}
	edits := map[string]protocol.EditRecord{}
	var since int64
	for {
		resp, err := m.src.Changes(ctx, sessionID, since, 0)
		if err != nil {
			return nil, err
		}
		for _, img := range resp.Images {
			out[img.ID] = &memPhoto{image: img}
		}
		for _, e := range resp.Edits {
			edits[e.ImageID] = e
		}
		if !resp.HasMore || resp.Revision <= since {
			break
		}
		since = resp.Revision
	}
	// Ghép sau cùng: chỉnh sửa có thể đến ở trang trước ảnh của nó.
	for id, e := range edits {
		if p := out[id]; p != nil {
			p.edit = e
		}
	}
	return out, nil
}

func (p *memPhoto) visible(s Share) bool {
	if p.image.Deleted || p.edit.Rejected || p.edit.Rating < s.MinRating ||
		(s.FlaggedOnly && !p.edit.Flagged) {
		return false
	}
	v := p.photo()
	return v.HasThumb || v.HasPreview
}

func (p *memPhoto) photo() Photo {
	out := Photo{
		ID: p.image.ID, Filename: p.image.Filename,
		CapturedAt: p.image.CapturedAt.UTC().Truncate(time.Microsecond),
	}
	for _, t := range []protocol.AssetTier{protocol.TierThumb, protocol.TierPreview} {
		a, ok := p.image.Assets[t]
		if !ok || !viewableProvider(a.Provider) {
			continue
		}
		if t == protocol.TierThumb {
			out.HasThumb = true
		} else {
			out.HasPreview = true
		}
		if a.Width > 0 && a.Height > 0 {
			out.Width, out.Height = a.Width, a.Height
		}
	}
	return out
}

func (m *MemRepo) visiblePhotos(ctx context.Context, s Share, viewer []byte) ([]Photo, error) {
	recs, err := m.records(ctx, s.SessionID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ms := m.shares[s.ID]
	if ms == nil {
		return nil, ErrNotFound
	}
	return ms.visible(recs, s, viewer), nil
}

// visible liệt kê ảnh khách được thấy. Gọi khi đang giữ khoá.
func (ms *memShare) visible(recs map[string]*memPhoto, s Share, viewer []byte) []Photo {
	submitted := map[string]bool{}
	if sub := ms.openSub(); sub != nil {
		for _, p := range sub.Photos {
			submitted[p.ImageID] = true
		}
	}
	comments := map[string]int{}
	for _, c := range ms.comments {
		comments[c.ImageID]++
	}
	var out []Photo
	for id, r := range recs {
		if !r.visible(s) {
			continue
		}
		p := r.photo()
		p.Favourite = ms.favs[favKey{id, string(viewer)}]
		p.Comments = comments[id]
		p.Submitted = submitted[id]
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Photo) int {
		return cmp.Or(a.CapturedAt.Compare(b.CapturedAt), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func (m *MemRepo) Photos(ctx context.Context, s Share, viewer []byte, q PhotoQuery) ([]Photo, error) {
	all, err := m.visiblePhotos(ctx, s, viewer)
	if err != nil {
		return nil, err
	}
	out := []Photo{}
	for _, p := range all {
		if q.After != nil && cmp.Or(p.CapturedAt.Compare(q.After.CapturedAt), cmp.Compare(p.ID, q.After.ID)) <= 0 {
			continue
		}
		if (q.FavouritesOnly && !p.Favourite) || (q.SubmittedOnly && !p.Submitted) {
			continue
		}
		if len(out) == q.Limit {
			break
		}
		out = append(out, p)
	}
	return out, nil
}

func (m *MemRepo) Live(ctx context.Context, s Share, viewer []byte, q LiveQuery) (LivePage, error) {
	all, err := m.visiblePhotos(ctx, s, viewer)
	if err != nil {
		return LivePage{}, err
	}
	out := LivePage{Total: len(all), Photos: []Photo{}}
	if n := len(all); n > 0 {
		out.Cursor = encodeCursor(all[n-1])
	}
	if q.Snapshot {
		return out, nil
	}
	for _, p := range all {
		if q.After != nil && cmp.Or(p.CapturedAt.Compare(q.After.CapturedAt), cmp.Compare(p.ID, q.After.ID)) <= 0 {
			continue
		}
		if len(out.Photos) == q.Limit {
			break
		}
		out.Photos = append(out.Photos, p)
	}
	return out, nil
}

func (m *MemRepo) CountPhotos(ctx context.Context, s Share, viewer []byte) (int, int, error) {
	all, err := m.visiblePhotos(ctx, s, viewer)
	favs := 0
	for _, p := range all {
		if p.Favourite {
			favs++
		}
	}
	return len(all), favs, err
}

func (m *MemRepo) Photo(ctx context.Context, s Share, imageID string) (Photo, error) {
	all, err := m.visiblePhotos(ctx, s, nil)
	if err != nil {
		return Photo{}, err
	}
	for _, p := range all {
		if p.ID == imageID {
			return p, nil
		}
	}
	return Photo{}, ErrNotFound
}

func (m *MemRepo) SetFavourite(_ context.Context, shareID, imageID string, viewer []byte, on bool, _ time.Time, max int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[shareID]
	if s == nil {
		return ErrNotFound
	}
	if s.openSub() != nil {
		return ErrSelectionLocked
	}
	k := favKey{imageID, string(viewer)}
	if !on {
		delete(s.favs, k)
		return nil
	}
	if !s.favs[k] && len(s.favs) >= max {
		return ErrLimit
	}
	s.favs[k] = true
	return nil
}

func (m *MemRepo) Submit(ctx context.Context, sh Share, sub Submission, expect int) error {
	recs, err := m.records(ctx, sh.SessionID)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[sh.ID]
	if s == nil {
		return ErrNotFound
	}
	if s.openSub() != nil {
		return ErrSelectionLocked
	}
	sub.Photos = nil
	for _, p := range s.visible(recs, s.Share, sub.Viewer) {
		if p.Favourite {
			sub.Photos = append(sub.Photos, SubmittedPhoto{ImageID: p.ID, Filename: p.Filename})
		}
	}
	sub.Count = len(sub.Photos)
	if err := checkSelection(s.Share, sub.Count, expect); err != nil {
		return err
	}
	s.subs = append(s.subs, sub)
	return nil
}

func (m *MemRepo) OpenSubmission(ctx context.Context, sh Share) (Submission, int, error) {
	recs, err := m.records(ctx, sh.SessionID)
	if err != nil {
		return Submission{}, 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[sh.ID]
	if s == nil || s.openSub() == nil {
		return Submission{}, 0, ErrNotFound
	}
	shown := 0
	for _, p := range s.visible(recs, s.Share, nil) {
		if p.Submitted {
			shown++
		}
	}
	out := *s.openSub()
	out.Photos = nil
	return out, shown, nil
}

func (m *MemRepo) Submissions(_ context.Context, ownerID, shareID string) ([]Submission, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[shareID]
	if s == nil || s.OwnerID != ownerID {
		return nil, ErrNotFound
	}
	out := slices.Clone(s.subs)
	slices.Reverse(out)
	for i := range out {
		out[i].Photos = slices.Clone(out[i].Photos)
	}
	return out, nil
}

func (m *MemRepo) ReopenSubmission(_ context.Context, ownerID, shareID, submissionID string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[shareID]
	if s == nil || s.OwnerID != ownerID {
		return ErrNotFound
	}
	for i := range s.subs {
		if s.subs[i].ID == submissionID {
			if s.subs[i].ReopenedAt == nil {
				s.subs[i].ReopenedAt = &at
			}
			return nil
		}
	}
	return ErrNotFound
}

func (m *MemRepo) AddComment(_ context.Context, shareID string, c Comment, max int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[shareID]
	if s == nil {
		return ErrNotFound
	}
	if len(s.comments) >= max {
		return ErrLimit
	}
	s.comments = append(s.comments, c)
	return nil
}

func (m *MemRepo) Comments(_ context.Context, shareID, imageID string) ([]Comment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Comment{}
	if s := m.shares[shareID]; s != nil {
		for _, c := range s.comments {
			if c.ImageID == imageID {
				out = append(out, c)
			}
		}
	}
	return out, nil
}

func (m *MemRepo) CreateViewerSession(_ context.Context, shareID string, tokenHash []byte, exp time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[shareID]
	if s == nil {
		return ErrNotFound
	}
	s.viewers[string(tokenHash)] = exp
	return nil
}

func (m *MemRepo) ViewerSessionValid(_ context.Context, shareID string, tokenHash []byte, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[shareID]
	if s == nil {
		return false, nil
	}
	exp, ok := s.viewers[string(tokenHash)]
	return ok && now.Before(exp), nil
}

func (m *MemRepo) Hit(_ context.Context, shareID, key string, now time.Time, window time.Duration) (int, time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[shareID]
	if s == nil {
		return 0, time.Time{}, ErrNotFound
	}
	h := s.hits[key]
	if h == nil || !now.Before(h.start.Add(window)) {
		h = &memHits{start: now}
		s.hits[key] = h
	}
	h.count++
	return h.count, h.start.Add(window), nil
}

func (m *MemRepo) ResetHits(_ context.Context, shareID, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.shares[shareID]; s != nil {
		delete(s.hits, key)
	}
	return nil
}

func (m *MemRepo) WatermarkLogo(_ context.Context, ownerID string) (WatermarkLogo, error) {
	if !validID(ownerID) {
		return WatermarkLogo{}, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.logos[ownerID]
	if !ok {
		return WatermarkLogo{}, ErrNotFound
	}
	return cloneLogo(l), nil
}

func (m *MemRepo) PutWatermarkLogo(_ context.Context, ownerID string, l WatermarkLogo, maxTotal int) error {
	if !validID(ownerID) {
		return ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// Mỗi người một logo: thay bản cũ nghĩa là tổng byte của người đó bằng đúng bản mới.
	if len(l.PNG) > maxTotal {
		return ErrLimit
	}
	m.logos[ownerID] = cloneLogo(l)
	return nil
}

func (m *MemRepo) DeleteWatermarkLogo(_ context.Context, ownerID string) error {
	if !validID(ownerID) {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.logos, ownerID)
	return nil
}

func (m *MemRepo) ShareLogo(_ context.Context, shareID string) (ShareLogo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[shareID]
	if s == nil || s.Logo == nil {
		return ShareLogo{}, ErrNotFound
	}
	return *cloneShareLogo(s.Logo), nil
}

func (m *MemRepo) AlbumBranding(_ context.Context, ownerID string) (AlbumBranding, error) {
	if !validID(ownerID) {
		return AlbumBranding{}, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.branding[ownerID]
	if !ok {
		return AlbumBranding{}, ErrNotFound
	}
	return metaBranding(b), nil
}

func (m *MemRepo) AlbumBrandingImage(_ context.Context, ownerID string, kind BrandingImageKind) (BrandingImage, error) {
	if !validID(ownerID) || !kind.valid() {
		return BrandingImage{}, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.branding[ownerID]
	if !ok {
		return BrandingImage{}, ErrNotFound
	}
	var img *BrandingImage
	if kind == BrandingLogoKind {
		img = b.Logo
	} else {
		img = b.Cover
	}
	if img == nil {
		return BrandingImage{}, ErrNotFound
	}
	return *cloneBrandingImage(img), nil
}

func (m *MemRepo) PutAlbumBranding(_ context.Context, ownerID string, b AlbumBranding) error {
	if !validID(ownerID) {
		return ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.branding[ownerID]
	cur.StudioName, cur.Accent, cur.Greeting, cur.UpdatedAt = b.StudioName, b.Accent, b.Greeting, b.UpdatedAt
	m.branding[ownerID] = cur
	return nil
}

func (m *MemRepo) DeleteAlbumBranding(_ context.Context, ownerID string) error {
	if !validID(ownerID) {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.branding, ownerID)
	return nil
}

func (m *MemRepo) PutAlbumBrandingImage(_ context.Context, ownerID string, kind BrandingImageKind, img BrandingImage, maxTotal int) error {
	if !validID(ownerID) || !kind.valid() {
		return ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.branding[ownerID]
	used := 0
	if cur.Logo != nil {
		used += len(cur.Logo.PNG)
	}
	if cur.Cover != nil {
		used += len(cur.Cover.PNG)
	}
	old := 0
	if kind == BrandingLogoKind && cur.Logo != nil {
		old = len(cur.Logo.PNG)
	}
	if kind == BrandingCoverKind && cur.Cover != nil {
		old = len(cur.Cover.PNG)
	}
	if used-old+len(img.PNG) > maxTotal {
		return ErrLimit
	}
	c := cloneBrandingImage(&img)
	if kind == BrandingLogoKind {
		cur.Logo = c
	} else {
		cur.Cover = c
	}
	cur.UpdatedAt = img.UpdatedAt
	m.branding[ownerID] = cur
	return nil
}

func (m *MemRepo) DeleteAlbumBrandingImage(_ context.Context, ownerID string, kind BrandingImageKind) error {
	if !validID(ownerID) || !kind.valid() {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.branding[ownerID]
	if !ok {
		return nil
	}
	if kind == BrandingLogoKind {
		cur.Logo = nil
	} else {
		cur.Cover = nil
	}
	m.branding[ownerID] = cur
	return nil
}

var _ Repo = (*MemRepo)(nil)
