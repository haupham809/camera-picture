package gallery

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
)

func TestRepoInsights(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r, u, other := f.repo(), f.user(t), f.user(t)
		sess, otherSess := f.session(t, u), f.session(t, u)
		at := func(i int) time.Time { return t0.Add(time.Duration(i) * time.Minute) }
		p1 := f.photo(t, sess, photoSpec{name: "A.NEF", rating: 5, at: at(1)})
		p3 := f.photo(t, sess, photoSpec{name: "C.NEF", rating: 5, at: at(3)})
		low := f.photo(t, sess, photoSpec{name: "B.NEF", rating: 1, at: at(2)})
		rejected := f.photo(t, sess, photoSpec{name: "D.NEF", rating: 5, rejected: true, at: at(4)})
		foreign := f.photo(t, otherSess, photoSpec{name: "E.NEF", rating: 5})

		sh := newShare(u, sess)
		sh.MinRating = 3
		mustCreate(t, r, sh)
		caps := InsightCaps{MaxOpens: 3, MaxReopen: 2, MaxDwellMs: 1000}
		if err := r.AddInsights(ctx, sh, []InsightEvent{
			{ImageID: p1, DwellMs: 600},
			{ImageID: p1, Reopen: true, DwellMs: 600},
			{ImageID: p1, Reopen: true, DwellMs: 600},
			{ImageID: p1, Reopen: true, DwellMs: 600},
			{ImageID: low, DwellMs: 500},
			{ImageID: rejected, DwellMs: 500},
			{ImageID: foreign, DwellMs: 500},
		}, caps, t0); err != nil {
			t.Fatal(err)
		}

		rep, err := r.Insights(ctx, u, sh.ID)
		if err != nil {
			t.Fatal(err)
		}
		want := []ImageInsight{
			{ImageID: p1, Filename: "A.NEF", Opens: 3, Reopen: 2, DwellMs: 1000},
			{ImageID: p3, Filename: "C.NEF"},
		}
		if !slices.Equal(rep.Photos, want) {
			t.Errorf("thống kê: %+v, muốn %+v", rep.Photos, want)
		}
		if rep.Hidden != 0 {
			t.Errorf("ảnh ngoài bộ lọc không được tạo dòng, hidden = %d", rep.Hidden)
		}
		if _, err := r.Insights(ctx, other, sh.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("người khác đọc được: %v", err)
		}
		if _, err := r.Insights(ctx, u, ids.New()); !errors.Is(err, ErrNotFound) {
			t.Errorf("link không tồn tại: %v", err)
		}

		// Ảnh đã có số liệu nhưng bị loại sau đó: không còn hiện, chỉ còn trong số ẩn.
		f.update(t, p1, photoSpec{name: "A.NEF", rating: 5, rejected: true, at: at(1)})
		rep, err = r.Insights(ctx, u, sh.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Photos) != 1 || rep.Photos[0].ImageID != p3 || rep.Hidden != 1 {
			t.Errorf("sau khi loại ảnh: %+v", rep)
		}

		f.update(t, p3, photoSpec{name: "C.NEF", rating: 5, deleted: true, at: at(3)})
		rep, err = r.Insights(ctx, u, sh.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Photos) != 0 || rep.Hidden != 1 {
			t.Errorf("sau khi xoá ảnh: %+v", rep)
		}
	})
}

func TestRepoInsightsConcurrent(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r, u := f.repo(), f.user(t)
		sess := f.session(t, u)
		p := f.photo(t, sess, photoSpec{name: "A.NEF"})
		sh := mustCreate(t, r, newShare(u, sess))
		var wg sync.WaitGroup
		for range 12 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := r.AddInsights(ctx, sh, []InsightEvent{{ImageID: p, DwellMs: 100}}, insightCaps(), t0); err != nil {
					t.Errorf("AddInsights: %v", err)
				}
			}()
		}
		wg.Wait()
		rep, err := r.Insights(ctx, u, sh.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Photos) != 1 || rep.Photos[0].Opens != 12 || rep.Photos[0].DwellMs != 1200 {
			t.Errorf("cộng dồn song song: %+v", rep.Photos)
		}
	})
}

func insightBody(events ...string) string {
	return `{"events":[` + joinComma(events) + `]}`
}

func joinComma(list []string) string {
	out := ""
	for i, x := range list {
		if i > 0 {
			out += ","
		}
		out += x
	}
	return out
}

func insightEvent(imageID string, reopen bool, dwell int64) string {
	raw, _ := json.Marshal(map[string]any{"imageId": imageID, "reopen": reopen, "dwellMs": dwell})
	return string(raw)
}

type insightsReply struct {
	ShareID string `json:"shareId"`
	Totals  struct {
		Opens  int   `json:"opens"`
		Reopen int   `json:"reopen"`
		Dwell  int64 `json:"dwellMs"`
	} `json:"totals"`
	Photos []struct {
		ImageID  string `json:"imageId"`
		Filename string `json:"filename"`
		Opens    int    `json:"opens"`
		Reopen   int    `json:"reopen"`
		DwellMs  int64  `json:"dwellMs"`
	} `json:"photos"`
	HiddenImages int `json:"hiddenImages"`
	Watching     struct {
		Count  int `json:"count"`
		Images []struct {
			ImageID string `json:"imageId"`
			Count   int    `json:"count"`
		} `json:"images"`
	} `json:"watching"`
}

func TestInsightsHTTP(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		other := f.session(t, e.owner)
		good := f.photo(t, e.sess, photoSpec{name: "A.NEF", rating: 5, at: t0.Add(time.Minute)})
		zero := f.photo(t, e.sess, photoSpec{name: "C.NEF", rating: 5, at: t0.Add(150 * time.Second)})
		low := f.photo(t, e.sess, photoSpec{name: "B.NEF", rating: 1, at: t0.Add(2 * time.Minute)})
		foreign := f.photo(t, other, photoSpec{name: "E.NEF", rating: 5})
		sh := e.share(`{"minRating":3}`)
		g := e.guest()
		body := insightBody(
			insightEvent(good, false, 1500),
			insightEvent(good, true, 999999), // máy chủ cắt về trần mỗi lượt
			insightEvent(low, false, 100),
			insightEvent(foreign, false, 100),
		)
		g.want(204, "POST", sh.URL+"/insights", body)

		var out insightsReply
		e.as(e.owner).want(200, "GET", "/v1/shares/"+sh.ID+"/insights", "").into(t, &out)
		if out.ShareID != sh.ID || out.Totals.Opens != 2 || out.Totals.Reopen != 1 ||
			out.Totals.Dwell != 1500+maxInsightDwellEventMs || out.HiddenImages != 0 {
			t.Errorf("tổng: %+v", out)
		}
		if len(out.Photos) != 2 || out.Photos[0].ImageID != good || out.Photos[0].Opens != 2 ||
			out.Photos[0].Reopen != 1 || out.Photos[0].DwellMs != 1500+maxInsightDwellEventMs ||
			out.Photos[0].Filename != "A.NEF" || out.Photos[1].ImageID != zero || out.Photos[1].Opens != 0 {
			t.Errorf("ảnh: %+v", out.Photos)
		}
		if out.Watching.Count != 0 || len(out.Watching.Images) != 0 {
			t.Errorf("chưa ai gửi nhịp: %+v", out.Watching)
		}

		if c := e.as(f.user(t)).want(404, "GET", "/v1/shares/"+sh.ID+"/insights", "").code(t); c != "not_found" {
			t.Errorf("người khác: mã %q", c)
		}
		e.guest().want(401, "GET", "/v1/shares/"+sh.ID+"/insights", "")

		// Ảnh bị loại sau khi có số liệu: biến mất khỏi bảng, chỉ còn đếm ở hiddenImages.
		f.update(t, good, photoSpec{name: "A.NEF", rating: 5, rejected: true, at: t0.Add(time.Minute)})
		out = insightsReply{}
		e.as(e.owner).want(200, "GET", "/v1/shares/"+sh.ID+"/insights", "").into(t, &out)
		if len(out.Photos) != 1 || out.Photos[0].ImageID != zero || out.HiddenImages != 1 ||
			out.Totals.Opens != 0 || out.Totals.Dwell != 0 {
			t.Errorf("sau khi loại ảnh: %+v", out)
		}

		// Lô hỏng bị từ chối, không ghi gì.
		many := make([]string, 0, maxInsightEventsPerRequest+1)
		for range maxInsightEventsPerRequest + 1 {
			many = append(many, insightEvent(zero, false, 10))
		}
		for _, bad := range []string{
			`{}`, `{"events":[]}`, `{"events":[{"imageId":"rac","dwellMs":1}]}`,
			`{"events":[{"imageId":"` + zero + `","dwellMs":-1}]}`,
			`{"events":[{"imageId":"` + zero + `","dwellMs":1,"la":1}]}`,
			insightBody(many...),
		} {
			if c := g.want(400, "POST", sh.URL+"/insights", bad).code(t); c != "invalid_input" {
				t.Errorf("%.60s: mã %q", bad, c)
			}
		}
		var after insightsReply
		e.as(e.owner).want(200, "GET", "/v1/shares/"+sh.ID+"/insights", "").into(t, &after)
		if after.Photos[0].Opens != 0 || after.Photos[0].DwellMs != 0 {
			t.Errorf("lô hỏng vẫn ghi: %+v", after.Photos)
		}
	})
}

func TestInsightsPasswordRevokeExpiry(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		img := f.photo(t, e.sess, photoSpec{})
		sh := e.share(`{"password":"mat-khau-dai"}`)
		body := insightBody(insightEvent(img, false, 500))
		pres := `{"viewer":"khach-mot","imageId":"` + img + `"}`

		for _, rt := range [][2]string{{"/insights", body}, {"/presence", pres}} {
			g := e.guest()
			if c := g.want(401, "POST", sh.URL+rt[0], rt[1]).code(t); c != "password_required" {
				t.Errorf("chưa mở khoá %s: mã %q", rt[0], c)
			}
			g.want(200, "GET", sh.URL+"/info", "")
			g.want(204, "POST", sh.URL+"/unlock", `{"password":"mat-khau-dai"}`)
			g.want(204, "POST", sh.URL+rt[0], rt[1])
		}
		var out insightsReply
		e.as(e.owner).want(200, "GET", "/v1/shares/"+sh.ID+"/insights", "").into(t, &out)
		if out.Totals.Opens != 1 || out.Watching.Count != 1 {
			t.Errorf("sau mở khoá: %+v", out)
		}

		e.as(e.owner).want(204, "DELETE", "/v1/shares/"+sh.ID, "")
		for _, rt := range [][2]string{{"/insights", body}, {"/presence", pres}} {
			e.guest().want(404, "POST", sh.URL+rt[0], rt[1])
		}
		// Chủ album vẫn đọc được thống kê cũ như góp ý.
		e.as(e.owner).want(200, "GET", "/v1/shares/"+sh.ID+"/insights", "")

		exp := e.share(`{"expiresInDays":1}`)
		e.clock.add(24 * time.Hour)
		for _, rt := range [][2]string{{"/insights", insightBody(insightEvent(img, false, 10))}, {"/presence", pres}} {
			e.guest().want(404, "POST", exp.URL+rt[0], rt[1])
		}
	})
}

func TestInsightsFloodLimit(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		img := f.photo(t, e.sess, photoSpec{})
		sh := e.share("")
		body := insightBody(insightEvent(img, false, 10))
		g := e.guest()
		for i := range maxInsightBatchesShare {
			if r := g.do("POST", sh.URL+"/insights", body); r.status != 204 {
				t.Fatalf("lượt %d: %d %s", i+1, r.status, r.body)
			}
		}
		r := g.do("POST", sh.URL+"/insights", body)
		if r.status != 429 || r.code(t) != "rate_limited" || r.header.Get("Retry-After") == "" {
			t.Errorf("vượt hạn tốc độ: %d %s", r.status, r.body)
		}
		var out insightsReply
		e.as(e.owner).want(200, "GET", "/v1/shares/"+sh.ID+"/insights", "").into(t, &out)
		if out.Totals.Opens != maxInsightBatchesShare {
			t.Errorf("bị chặn rồi vẫn ghi: %d", out.Totals.Opens)
		}
	})
}

func TestInsightsPresence(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		good := f.photo(t, e.sess, photoSpec{name: "A.NEF"})
		hidden := f.photo(t, e.sess, photoSpec{name: "B.NEF", rejected: true})
		sh := e.share("")
		g := e.guest()
		put := func(body string) result { return g.do("POST", sh.URL+"/presence", body) }
		touch := func(viewer, image string) string {
			raw, _ := json.Marshal(map[string]string{"viewer": viewer, "imageId": image})
			return string(raw)
		}
		if r := put(touch("khach-mot", good)); r.status != 204 {
			t.Fatalf("nhịp đầu: %d %s", r.status, r.body)
		}
		if r := put(touch("khach-mot", good)); r.status != 204 {
			t.Fatalf("nhịp lặp: %d %s", r.status, r.body)
		}
		if r := put(touch("khach-hai", "")); r.status != 204 {
			t.Fatalf("xem lưới: %d %s", r.status, r.body)
		}
		for _, bad := range []string{touch("ngan", good), touch("co dau cach", good)} {
			if c := put(bad).code(t); c != "invalid_input" {
				t.Errorf("mã khách hỏng %q: %q", bad, c)
			}
		}
		if r := put(touch("khach-ba", hidden)); r.status != 404 {
			t.Errorf("ảnh bị ẩn: %d %s", r.status, r.body)
		}
		if r := put(touch("khach-ba", ids.New())); r.status != 404 {
			t.Errorf("ảnh không tồn tại: %d %s", r.status, r.body)
		}

		var out insightsReply
		e.as(e.owner).want(200, "GET", "/v1/shares/"+sh.ID+"/insights", "").into(t, &out)
		if out.Watching.Count != 2 || len(out.Watching.Images) != 1 ||
			out.Watching.Images[0].ImageID != good || out.Watching.Images[0].Count != 1 {
			t.Errorf("đang xem: %+v", out.Watching)
		}

		e.clock.add(presenceTTL + time.Second)
		out = insightsReply{}
		e.as(e.owner).want(200, "GET", "/v1/shares/"+sh.ID+"/insights", "").into(t, &out)
		if out.Watching.Count != 0 || len(out.Watching.Images) != 0 {
			t.Errorf("không có nhịp mà vẫn còn người xem: %+v", out.Watching)
		}
		// Nhịp mới sau khi hết hạn lại được đếm bình thường.
		if r := put(touch("khach-mot", good)); r.status != 204 {
			t.Fatalf("nhịp sau khi hết hạn: %d %s", r.status, r.body)
		}
		out = insightsReply{}
		e.as(e.owner).want(200, "GET", "/v1/shares/"+sh.ID+"/insights", "").into(t, &out)
		if out.Watching.Count != 1 {
			t.Errorf("nhịp mới: %+v", out.Watching)
		}
	})
}
