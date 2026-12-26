package gallery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/events/eventstest"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
)

func selectionShare(owner, session string, limit int) Share {
	s := newShare(owner, session)
	s.Selection, s.SelectionLimit = true, limit
	return s
}

func newSub(viewer, name string, at time.Time) Submission {
	return Submission{ID: ids.New(), Viewer: []byte(viewer), Name: name, Note: "in khổ lớn", SubmittedAt: at}
}

func TestRepoSubmissionSnapshot(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r, u := f.repo(), f.user(t)
		sess := f.session(t, u)
		at := func(i int) time.Time { return t0.Add(time.Duration(i) * time.Minute) }
		a := f.photo(t, sess, photoSpec{name: "A.NEF", rating: 3, at: at(1)})
		b := f.photo(t, sess, photoSpec{name: "B.NEF", rating: 3, at: at(2)})
		c := f.photo(t, sess, photoSpec{name: "C.NEF", rating: 3, at: at(3)})
		s := selectionShare(u, sess, 2)
		s.MinRating = 3
		mustCreate(t, r, s)
		if got, err := r.ActiveShare(ctx, s.TokenHash, t0); err != nil || !got.Selection || got.SelectionLimit != 2 {
			t.Fatalf("đọc lại link: %+v %v", got, err)
		}
		fav := func(id, viewer string, on bool) {
			t.Helper()
			if err := r.SetFavourite(ctx, s.ID, id, []byte(viewer), on, t0, 100); err != nil {
				t.Fatal(err)
			}
		}
		fav(c, "co dau", true)
		fav(a, "co dau", true)
		fav(b, "co dau", true)
		fav(b, "chu re", true)

		submit := func(viewer string, expect int) (Submission, error) {
			sub := newSub(viewer, "Lan", at(10))
			return sub, r.Submit(ctx, s, sub, expect)
		}
		var over overLimitError
		if _, err := submit("co dau", 3); !errors.As(err, &over) || over != (overLimitError{2, 3}) {
			t.Fatalf("vượt số ảnh: %v", err)
		}
		if _, err := submit("nguoi la", 0); !errors.Is(err, ErrInvalid) {
			t.Errorf("chưa chọn ảnh nào: %v", err)
		}
		fav(b, "co dau", false)
		if _, err := submit("co dau", 3); !errors.Is(err, ErrSelectionChanged) {
			t.Errorf("số ảnh khác lúc xác nhận: %v", err)
		}
		if _, _, err := r.OpenSubmission(ctx, s); !errors.Is(err, ErrNotFound) {
			t.Fatalf("lần chốt hỏng vẫn để lại bản ghi: %v", err)
		}
		first, err := submit("co dau", 2)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := submit("chu re", 1); !errors.Is(err, ErrSelectionLocked) {
			t.Errorf("chốt lần hai: %v", err)
		}
		for _, on := range []bool{true, false} {
			if err := r.SetFavourite(ctx, s.ID, b, []byte("chu re"), on, t0, 100); !errors.Is(err, ErrSelectionLocked) {
				t.Errorf("yêu thích=%v sau khi chốt: %v", on, err)
			}
		}

		photos, err := r.Photos(ctx, s, []byte("chu re"), PhotoQuery{Limit: 10, SubmittedOnly: true})
		if err != nil || !slices.Equal(photoIDs(photos), []string{a, c}) || !photos[0].Submitted || photos[0].Favourite {
			t.Errorf("người khác xem ảnh đã chốt: %+v %v", photos, err)
		}

		// Bản chốt là bản chụp: loại, hạ sao hay xoá ảnh sau đó không làm nó đổi.
		f.update(t, a, photoSpec{name: "A.NEF", rating: 1, at: at(1)})
		f.update(t, c, photoSpec{name: "DOI_TEN.NEF", rating: 5, deleted: true, at: at(3)})
		sub, shown, err := r.OpenSubmission(ctx, s)
		if err != nil || sub.ID != first.ID || string(sub.Viewer) != "co dau" || sub.Count != 2 || shown != 0 {
			t.Errorf("bản chốt đang mở: %+v hiện %d, %v", sub, shown, err)
		}
		wantPhotos := []SubmittedPhoto{{a, "A.NEF"}, {c, "C.NEF"}}
		list, err := r.Submissions(ctx, u, s.ID)
		if err != nil || len(list) != 1 || !slices.Equal(list[0].Photos, wantPhotos) || list[0].Name != "Lan" ||
			list[0].Note != "in khổ lớn" || !list[0].SubmittedAt.Equal(at(10)) || list[0].ReopenedAt != nil {
			t.Fatalf("chủ album đọc: %+v %v", list, err)
		}
		shares, err := r.SharesOfSession(ctx, u, sess)
		if err != nil || len(shares) != 1 || shares[0].Submission == nil || shares[0].Submission.ID != first.ID || shares[0].Submission.Count != 2 {
			t.Errorf("danh sách link: %+v %v", shares, err)
		}

		// Mở lại giữ lịch sử; lặp lại không đổi thời điểm.
		for _, m := range []int{20, 30} {
			if err := r.ReopenSubmission(ctx, u, s.ID, first.ID, at(m)); err != nil {
				t.Fatal(err)
			}
		}
		if shares, _ = r.SharesOfSession(ctx, u, sess); shares[0].Submission != nil {
			t.Errorf("mở lại rồi vẫn báo đã chốt: %+v", shares[0].Submission)
		}
		fav(b, "co dau", true)
		sub2 := newSub("co dau", "Lan 2", at(40))
		if err := r.Submit(ctx, s, sub2, 1); err != nil {
			t.Fatal(err)
		}
		// Mở lại lần nữa bằng id CŨ không được huỷ bản vừa chốt.
		if err := r.ReopenSubmission(ctx, u, s.ID, first.ID, at(50)); err != nil {
			t.Fatal(err)
		}
		list, err = r.Submissions(ctx, u, s.ID)
		if err != nil || len(list) != 2 || list[0].ID != sub2.ID || list[0].ReopenedAt != nil ||
			list[1].ReopenedAt == nil || !list[1].ReopenedAt.Equal(at(20)) || !slices.Equal(list[1].Photos, wantPhotos) {
			t.Errorf("lịch sử: %+v %v", list, err)
		}
	})
}

func TestRepoSubmissionOwnership(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r, u, stranger := f.repo(), f.user(t), f.user(t)
		sess := f.session(t, u)
		img := f.photo(t, sess, photoSpec{})
		s, other := mustCreate(t, r, selectionShare(u, sess, 0)), mustCreate(t, r, selectionShare(u, sess, 0))
		if err := r.SetFavourite(ctx, s.ID, img, []byte("v"), true, t0, 10); err != nil {
			t.Fatal(err)
		}
		sub := newSub("v", "Lan", t0)
		if err := r.Submit(ctx, s, sub, 1); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{s.ID, ids.New(), "rac", ""} {
			if _, err := r.Submissions(ctx, stranger, id); !errors.Is(err, ErrNotFound) {
				t.Errorf("người lạ đọc %q: %v", id, err)
			}
			if err := r.ReopenSubmission(ctx, stranger, id, sub.ID, t0); !errors.Is(err, ErrNotFound) {
				t.Errorf("người lạ mở lại %q: %v", id, err)
			}
		}
		for _, p := range [][2]string{{other.ID, sub.ID}, {s.ID, ids.New()}, {s.ID, "rac"}} {
			if err := r.ReopenSubmission(ctx, u, p[0], p[1], t0); !errors.Is(err, ErrNotFound) {
				t.Errorf("mở lại %v: %v", p, err)
			}
		}
		if _, _, err := r.OpenSubmission(ctx, s); err != nil {
			t.Errorf("bản chốt đã bị mở lại: %v", err)
		}
		if _, _, err := r.OpenSubmission(ctx, other); !errors.Is(err, ErrNotFound) {
			t.Errorf("bản chốt lẫn sang link khác: %v", err)
		}
	})
}

// Nhiều khách chốt cùng lúc, xen với lượt đổi yêu thích: đúng một bản được ghi, và không
// lượt đổi nào lọt vào sau bản đó.
func TestRepoConcurrentSubmit(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r, u := f.repo(), f.user(t)
		sess := f.session(t, u)
		img, extra := f.photo(t, sess, photoSpec{}), f.photo(t, sess, photoSpec{})
		for range 5 {
			s := mustCreate(t, r, selectionShare(u, sess, 0))
			const n = 8
			for i := range n {
				if err := r.SetFavourite(ctx, s.ID, img, fmt.Appendf(nil, "v%d", i), true, t0, 100); err != nil {
					t.Fatal(err)
				}
			}
			var wg sync.WaitGroup
			errs, favs := make([]error, n), make([]error, n)
			for i := range n {
				v := fmt.Sprintf("v%d", i)
				wg.Go(func() { errs[i] = r.Submit(ctx, s, newSub(v, v, t0), 1) })
				wg.Go(func() { favs[i] = r.SetFavourite(ctx, s.ID, extra, []byte(v), true, t0, 100) })
			}
			wg.Wait()
			won := 0
			for i := range n {
				switch {
				case errs[i] == nil:
					won++
				// Đổi yêu thích chen vào trước thì số ảnh đã khác lúc xác nhận.
				case !errors.Is(errs[i], ErrSelectionLocked) && !errors.Is(errs[i], ErrSelectionChanged):
					t.Errorf("lỗi lạ: %v", errs[i])
				}
				if favs[i] != nil && !errors.Is(favs[i], ErrSelectionLocked) {
					t.Errorf("lỗi lạ khi yêu thích: %v", favs[i])
				}
			}
			list, err := r.Submissions(ctx, u, s.ID)
			if err != nil || won > 1 || len(list) != won {
				t.Fatalf("%d người được báo thành công, %d bản được ghi, %v", won, len(list), err)
			}
			if won == 1 {
				got, _ := r.Photos(ctx, s, list[0].Viewer, PhotoQuery{Limit: 10, FavouritesOnly: true})
				if len(got) != len(list[0].Photos) {
					t.Errorf("yêu thích đổi được sau khi chốt: %d so với %d", len(got), len(list[0].Photos))
				}
			}
		}
		// Không có gì chen vào thì phải có đúng một người được.
		s := mustCreate(t, r, selectionShare(u, sess, 0))
		errs := make([]error, 8)
		for i := range errs {
			if err := r.SetFavourite(ctx, s.ID, img, fmt.Appendf(nil, "v%d", i), true, t0, 100); err != nil {
				t.Fatal(err)
			}
		}
		var wg sync.WaitGroup
		for i := range errs {
			v := fmt.Sprintf("v%d", i)
			wg.Go(func() { errs[i] = r.Submit(ctx, s, newSub(v, v, t0), 1) })
		}
		wg.Wait()
		locked := 0
		for _, err := range errs {
			if errors.Is(err, ErrSelectionLocked) {
				locked++
			}
		}
		if locked != len(errs)-1 {
			t.Errorf("muốn đúng một người chốt được: %v", errs)
		}
	})
}

func TestSubmissionNotifiesOwner(t *testing.T) {
	ctx := context.Background()
	f := newPGFixture(t).(*pgFixture)
	u := f.user(t)
	sess := f.session(t, u)
	img := f.photo(t, sess, photoSpec{})
	s := mustCreate(t, f.r, selectionShare(u, sess, 0))
	if err := f.r.SetFavourite(ctx, s.ID, img, []byte("v"), true, t0, 10); err != nil {
		t.Fatal(err)
	}
	watch := eventstest.Watch(t, f.pool.Config().ConnConfig, sess)
	sub := newSub("v", "Lan", t0)
	if err := f.r.Submit(ctx, s, sub, 9); err == nil {
		t.Fatal("sai số ảnh mà vẫn chốt được")
	}
	eventstest.Quiet(t, watch)
	for _, step := range []func() error{
		func() error { return f.r.Submit(ctx, s, sub, 1) },
		func() error { return f.r.ReopenSubmission(ctx, u, s.ID, sub.ID, t0) },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
		if p := eventstest.Next(t, watch); len(p.Shares) != 1 || p.Shares[0] != s.ID {
			t.Errorf("lời nhắc: %+v", p)
		}
	}
}

// ---- HTTP ----

type infoBody struct {
	Favourites int
	Selection  *struct{ Limit int }
	Submission *struct {
		Name         string
		Count, Shown int
		Mine         bool
	}
}

func (c *client) info(url string) infoBody {
	c.e.t.Helper()
	var v infoBody
	c.want(200, "GET", url+"/info", "").into(c.e.t, &v)
	return v
}

func TestSubmissionFlow(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		var img []string
		for i := range 4 {
			img = append(img, f.photo(t, e.sess, photoSpec{name: fmt.Sprintf("BI_MAT_%d.NEF", i), at: t0.Add(time.Duration(i) * time.Second)}))
		}
		sh := e.share(`{"selection":{"limit":2},"allowDownload":true}`)
		bride, groom, owner := e.guest(), e.guest(), e.as(e.owner)
		if v := bride.info(sh.URL); v.Selection == nil || v.Selection.Limit != 2 || v.Submission != nil {
			t.Fatalf("info: %+v", v)
		}
		groom.info(sh.URL)
		fav := func(c *client, i, status int) result {
			return c.want(status, "PUT", sh.URL+"/photos/"+img[i]+"/favourite", "")
		}
		for i := range 3 {
			fav(bride, i, 204)
		}
		fav(groom, 3, 204)
		submit := func(c *client, status int, body string) result {
			t.Helper()
			return c.want(status, "POST", sh.URL+"/submission", body)
		}
		if r := submit(bride, 409, `{"count":3}`); r.code(t) != codeSelectionOverLimit || !strings.Contains(r.body, "tối đa 2 ảnh, bạn đang chọn 3") {
			t.Errorf("vượt số ảnh: %s", r.body)
		}
		bride.want(204, "DELETE", sh.URL+"/photos/"+img[1]+"/favourite", "")
		if c := submit(bride, 409, `{"count":3}`).code(t); c != codeSelectionChanged {
			t.Errorf("mã %q", c)
		}
		note := `<img src=x onerror=alert(1)> in "to"`
		body, _ := json.Marshal(map[string]any{"name": " <b>Lan</b> ", "note": note, "count": 2})
		submit(bride, 204, string(body))
		if c := submit(groom, 409, `{"count":1}`).code(t); c != codeSelectionLocked {
			t.Errorf("người thứ hai: %q", c)
		}
		if c := fav(groom, 0, 409).code(t); c != codeSelectionLocked {
			t.Errorf("yêu thích sau khi chốt: %q", c)
		}

		mine, theirs := bride.info(sh.URL), groom.info(sh.URL)
		if s := mine.Submission; s == nil || !s.Mine || s.Count != 2 || s.Shown != 2 || s.Name != "<b>Lan</b>" {
			t.Errorf("người chốt thấy: %+v", s)
		}
		if s := theirs.Submission; s == nil || s.Mine || s.Count != 2 {
			t.Errorf("người kia thấy: %+v", s)
		}
		raw := groom.want(200, "GET", sh.URL+"/info", "").body
		for _, secret := range []string{"onerror", "BI_MAT", "example.test", e.owner, "<b>"} {
			if strings.Contains(raw, secret) {
				t.Errorf("lộ %q ra cho khách: %s", secret, raw)
			}
		}
		var page struct{ Photos []photoPayload }
		groom.want(200, "GET", sh.URL+"/photos?submitted=1", "").into(t, &page)
		if len(page.Photos) != 2 || page.Photos[0].ID != img[0] || page.Photos[1].ID != img[2] || !page.Photos[0].Submitted {
			t.Errorf("ảnh đã chốt: %+v", page.Photos)
		}
		if names, _ := unzip(t, groom.want(200, "GET", sh.URL+"/download?submitted=1", "").body); len(names) != 2 {
			t.Errorf("ZIP ảnh đã chốt: %v", names)
		}

		var subs struct{ Submissions []submissionPayload }
		owner.want(200, "GET", "/v1/shares/"+sh.ID+"/submissions", "").into(t, &subs)
		if len(subs.Submissions) != 1 || subs.Submissions[0].Note != note || subs.Submissions[0].Name != "<b>Lan</b>" ||
			fmt.Sprint(subs.Submissions[0].Photos) != fmt.Sprintf("[{%s BI_MAT_0.NEF} {%s BI_MAT_2.NEF}]", img[0], img[2]) {
			t.Fatalf("chủ album đọc: %+v", subs)
		}
		id := subs.Submissions[0].ID
		if l := owner.want(200, "GET", "/v1/sessions/"+e.sess+"/shares", "").body; !strings.Contains(l, `"selection":{"limit":2},"submission":{"id":"`+id+`"`) {
			t.Errorf("danh sách link: %s", l)
		}
		owner.want(204, "POST", "/v1/shares/"+sh.ID+"/submissions/"+id+"/reopen", "")
		if v := bride.info(sh.URL); v.Submission != nil || v.Favourites != 2 {
			t.Errorf("mở lại phải giữ lượt yêu thích: %+v", v)
		}
		groom.want(400, "GET", sh.URL+"/download?submitted=1", "")
		fav(groom, 0, 204)
		submit(groom, 204, `{"count":2}`)
		owner.want(200, "GET", "/v1/shares/"+sh.ID+"/submissions", "").into(t, &subs)
		if len(subs.Submissions) != 2 || subs.Submissions[0].Name != "Khách" || subs.Submissions[1].ReopenedAt == nil {
			t.Errorf("lịch sử: %+v", subs)
		}
		if e.logs.Len() > 0 {
			t.Errorf("log lỗi bất ngờ: %s", e.logs)
		}
	})
}

func TestSubmissionRules(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		img := f.photo(t, e.sess, photoSpec{})
		for _, body := range []string{`{"selection":{"limit":0}}`, `{"selection":{"limit":-1}}`, `{"selection":{"limit":5001}}`, `{"selection":{"x":1}}`} {
			e.as(e.owner).want(400, "POST", "/v1/sessions/"+e.sess+"/shares", body)
		}

		// Link không bật thì mọi câu trả lời giữ nguyên như trước khi có tính năng.
		old := e.share("")
		g := e.guest()
		if r := g.want(200, "GET", old.URL+"/info", "").body; strings.Contains(r, "selection") || strings.Contains(r, "submission") {
			t.Errorf("link cũ: %s", r)
		}
		g.want(204, "PUT", old.URL+"/photos/"+img+"/favourite", "")
		if c := g.want(403, "POST", old.URL+"/submission", `{"count":1}`).code(t); c != protocol.ErrCodeForbidden {
			t.Errorf("mã %q", c)
		}
		if r := g.want(200, "GET", old.URL+"/photos", "").body; strings.Contains(r, "submitted") {
			t.Errorf("link cũ: %s", r)
		}
		if l := e.as(e.owner).want(200, "GET", "/v1/sessions/"+e.sess+"/shares", "").body; strings.Contains(l, "selection") {
			t.Errorf("danh sách có link cũ: %s", l)
		}

		sh := e.share(`{"selection":{},"password":"hoa-hong-2026"}`)
		g = e.guest()
		g.want(401, "POST", sh.URL+"/submission", `{"count":1}`)
		g.want(204, "POST", sh.URL+"/unlock", `{"password":"hoa-hong-2026"}`)
		g.want(400, "POST", sh.URL+"/submission", `{"count":1}`) // chưa có cookie người xem
		g.info(sh.URL)
		g.want(400, "POST", sh.URL+"/submission", `{"count":0}`)
		g.want(204, "PUT", sh.URL+"/photos/"+img+"/favourite", "")
		for _, body := range []string{"", `{"count":1,"x":1}`, `{"count":1,"name":"a\nb"}`, `{"count":1,"name":"` + strings.Repeat("a", 61) + `"}`,
			`{"count":1,"note":"` + strings.Repeat("ă", 1001) + `"}`, `{"count":1,"note":"\u0000"}`} {
			g.want(400, "POST", sh.URL+"/submission", body)
		}
		g.want(403, "POST", sh.URL+"/submission", `{"count":1}`, "Origin", "https://la.example")
		for i := 1; i < maxSubmitsClient; i++ { // lượt count=0 ở trên đã tính một
			g.want(409, "POST", sh.URL+"/submission", `{"count":7}`)
		}
		g.want(429, "POST", sh.URL+"/submission", `{"count":1}`)

		stranger := e.as(f.user(t))
		e.guest().want(401, "GET", "/v1/shares/"+sh.ID+"/submissions", "")
		for _, rt := range [][2]string{{"GET", "/submissions"}, {"POST", "/submissions/" + ids.New() + "/reopen"}} {
			stranger.want(404, rt[0], "/v1/shares/"+sh.ID+rt[1], "")
		}
	})
}
