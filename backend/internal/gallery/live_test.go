package gallery

import (
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
)

type livePayload struct {
	Photos []photoPayload `json:"photos"`
	Total  int            `json:"total"`
	Cursor string         `json:"cursor"`
	More   bool           `json:"more"`
}

func TestLiveFlagAndList(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		owner := e.as(e.owner)
		off := e.share("{}")
		on := e.share(`{"live":true}`)

		var list struct {
			Shares []struct {
				ID   string
				Live bool
			}
		}
		owner.want(200, "GET", "/v1/sessions/"+e.sess+"/shares", "").into(t, &list)
		byID := map[string]bool{}
		for _, s := range list.Shares {
			byID[s.ID] = s.Live
		}
		if byID[off.ID] || !byID[on.ID] {
			t.Errorf("cờ live trong danh sách: %+v", byID)
		}

		var infoOff, infoOn map[string]any
		e.guest().want(200, "GET", off.URL+"/info", "").into(t, &infoOff)
		e.guest().want(200, "GET", on.URL+"/info", "").into(t, &infoOn)
		if infoOff["live"] != false || infoOn["live"] != true {
			t.Errorf("info live: %v %v", infoOff["live"], infoOn["live"])
		}
		// Link không bật live không mở endpoint mới, kể cả với token đúng.
		if c := e.guest().want(404, "GET", off.URL+"/live", "").code(t); c != "not_found" {
			t.Errorf("link thường /live: mã %q", c)
		}
		if r := e.guest().want(200, "GET", on.URL+"/live", ""); !strings.Contains(r.body, `"total":0`) {
			t.Errorf("snapshot rỗng: %s", r.body)
		}
	})
}

func TestLiveNewPhotosRespectFilters(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		base := t0.Add(-time.Hour)
		f.photo(t, e.sess, photoSpec{name: "Hien.NEF", rating: 4, flagged: true, at: base})
		hiddenOld := f.photo(t, e.sess, photoSpec{name: "An.NEF", rating: 2, flagged: true, at: base.Add(time.Minute)})
		otherSess := f.session(t, e.owner)
		f.photo(t, otherSess, photoSpec{name: "Khac.NEF", rating: 5, flagged: true, at: base.Add(2 * time.Minute)})
		sh := e.share(`{"live":true,"minRating":3,"flaggedOnly":true}`)
		g := e.guest()

		var snap livePayload
		g.want(200, "GET", sh.URL+"/live", "").into(t, &snap)
		if snap.Total != 1 || len(snap.Photos) != 0 || snap.Cursor == "" {
			t.Fatalf("snapshot: %+v", snap)
		}
		// Không thấy tên file khi link không bật.
		if strings.Contains(g.want(200, "GET", sh.URL+"/photos", "").body, "Hien") {
			t.Error("lộ tên file")
		}

		// Ảnh vừa tải lên nhưng không lọt (sao thấp, không cờ, bị loại, chỉ có
		// bản gốc, hoặc thuộc buổi khác) không bao giờ ra.
		f.photo(t, e.sess, photoSpec{name: "Thap.NEF", rating: 2, flagged: true, at: base.Add(3 * time.Minute)})
		f.photo(t, e.sess, photoSpec{name: "KhongCo.NEF", rating: 5, flagged: false, at: base.Add(4 * time.Minute)})
		f.photo(t, e.sess, photoSpec{name: "BiLoai.NEF", rating: 5, flagged: true, rejected: true, at: base.Add(5 * time.Minute)})
		f.photo(t, e.sess, photoSpec{name: "ChiGoc.NEF", rating: 5, flagged: true, at: base.Add(6 * time.Minute),
			tiers: []protocol.AssetTier{protocol.TierOriginal}})
		f.photo(t, otherSess, photoSpec{name: "BuoiKhac.NEF", rating: 5, flagged: true, at: base.Add(7 * time.Minute)})

		var none livePayload
		g.want(200, "GET", sh.URL+"/live?after="+snap.Cursor, "").into(t, &none)
		if none.Total != 1 || len(none.Photos) != 0 || none.Cursor != snap.Cursor {
			t.Fatalf("ảnh ngoài bộ lọc lọt ra /live: %+v", none)
		}

		// Ảnh mới lọt MỌI bộ lọc (5 sao, có cờ, có thumb) phải hiện sau mốc cũ.
		fresh := f.photo(t, e.sess, photoSpec{rating: 5, flagged: true, at: base.Add(8 * time.Minute)})
		var got livePayload
		g.want(200, "GET", sh.URL+"/live?after="+snap.Cursor, "").into(t, &got)
		if got.Total != 2 || len(got.Photos) != 1 || got.Photos[0].ID != fresh || got.Cursor == snap.Cursor {
			t.Fatalf("ảnh mới lọt bộ lọc: %+v", got)
		}
		if got.Photos[0].Filename != "" {
			t.Errorf("lộ tên file: %+v", got.Photos[0])
		}

		// Chấm sao một ảnh cũ để nó lọt bộ lọc: tổng đổi nhưng sau mốc không có
		// ảnh mới, nên client biết phải đối chiếu lại cả danh sách.
		f.update(t, hiddenOld, photoSpec{name: "An.NEF", rating: 5, flagged: true, at: base.Add(time.Minute)})
		var shifted livePayload
		g.want(200, "GET", sh.URL+"/live?after="+got.Cursor, "").into(t, &shifted)
		if shifted.Total != 3 || len(shifted.Photos) != 0 {
			t.Errorf("tổng thay đổi không nằm ở cuối: %+v", shifted)
		}

		// Link lọc theo sao: ảnh mới 4 sao không lọt cho tới khi được chấm 5.
		strict := e.share(`{"live":true,"minRating":5,"showFilenames":true}`)
		var s0 livePayload
		g.want(200, "GET", strict.URL+"/live", "").into(t, &s0)
		if s0.Total != 3 {
			t.Fatalf("snapshot lọc 5 sao: %+v", s0)
		}
		late := f.photo(t, e.sess, photoSpec{name: "Moi.NEF", rating: 4, at: base.Add(9 * time.Minute)})
		var s1 livePayload
		g.want(200, "GET", strict.URL+"/live?after="+s0.Cursor, "").into(t, &s1)
		if s1.Total != 3 || len(s1.Photos) != 0 {
			t.Errorf("ảnh 4 sao lọt link 5 sao: %+v", s1)
		}
		f.update(t, late, photoSpec{name: "Moi.NEF", rating: 5, at: base.Add(9 * time.Minute)})
		var s2 livePayload
		g.want(200, "GET", strict.URL+"/live?after="+s0.Cursor, "").into(t, &s2)
		if len(s2.Photos) != 1 || s2.Photos[0].ID != late || s2.Photos[0].Filename != "Moi.NEF" {
			t.Errorf("ảnh vừa lọt bộ lọc: %+v", s2)
		}
	})
}

func TestLivePagingAndValidation(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		base := t0.Add(-time.Hour)
		for i := range 5 {
			f.photo(t, e.sess, photoSpec{at: base.Add(time.Duration(i) * time.Second)})
		}
		sh := e.share(`{"live":true}`)
		g := e.guest()
		var snap livePayload
		g.want(200, "GET", sh.URL+"/live", "").into(t, &snap)
		if snap.Total != 5 || snap.Cursor == "" {
			t.Fatalf("snapshot: %+v", snap)
		}
		// Chỉ lấy ảnh SAU mốc.
		f.photo(t, e.sess, photoSpec{at: base.Add(10 * time.Second)})
		f.photo(t, e.sess, photoSpec{at: base.Add(11 * time.Second)})
		var page1 livePayload
		g.want(200, "GET", sh.URL+"/live?after="+snap.Cursor+"&limit=1", "").into(t, &page1)
		if page1.Total != 7 || len(page1.Photos) != 1 || !page1.More || page1.Cursor == snap.Cursor {
			t.Fatalf("trang 1: %+v", page1)
		}
		var page2 livePayload
		g.want(200, "GET", sh.URL+"/live?after="+page1.Cursor+"&limit=1", "").into(t, &page2)
		if len(page2.Photos) != 1 || page2.More || page2.Photos[0].ID == page1.Photos[0].ID {
			t.Fatalf("trang 2: %+v", page2)
		}
		for _, q := range []string{"?after=!!", "?limit=0", "?limit=x"} {
			if c := g.want(400, "GET", sh.URL+"/live"+q, "").code(t); c != "invalid_input" {
				t.Errorf("%s: mã %q", q, c)
			}
		}
	})
}

func TestLivePasswordRevokeExpiry(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		f.photo(t, e.sess, photoSpec{})
		sh := e.share(`{"live":true,"password":"hoa-hong-2026"}`)
		g := e.guest()

		if c := g.want(401, "GET", sh.URL+"/live", "").code(t); c != codePasswordRequired {
			t.Errorf("chưa mở khoá: mã %q", c)
		}
		g.want(204, "POST", sh.URL+"/unlock", `{"password":"hoa-hong-2026"}`)
		var snap livePayload
		g.want(200, "GET", sh.URL+"/live", "").into(t, &snap)
		if snap.Total != 1 || snap.Cursor == "" {
			t.Fatalf("sau mở khoá: %+v", snap)
		}
		e.as(e.owner).want(204, "DELETE", "/v1/shares/"+sh.ID, "")
		g.want(404, "GET", sh.URL+"/live", "")

		exp := e.share(`{"live":true,"expiresInDays":1}`)
		e.clock.add(24 * time.Hour)
		g.want(404, "GET", exp.URL+"/live", "")
	})
}

func TestPageHasLiveControls(t *testing.T) {
	doc := string(pageHTML)
	for _, needle := range []string{`id="live-tools"`, `id="present-open"`, `id="present"`, `id="present-photo"`, `id="present-close"`, `id="live-new"`} {
		if !strings.Contains(doc, needle) {
			t.Errorf("trang thiếu %s", needle)
		}
	}
	if strings.Contains(appJS, ".innerHTML") || strings.Contains(appJS, "innerHTML =") {
		t.Error("mã trang không được dùng innerHTML (Trusted Types)")
	}
}
