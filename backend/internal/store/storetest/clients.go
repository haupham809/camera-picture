package storetest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/store"
)

func testClientCRUDAndSearch(t *testing.T, s store.Store) {
	ctx := context.Background()
	user, other := newUserID(t, s), newUserID(t, s)

	lan, err := s.CreateClient(ctx, user, "Chị Lan", "0912345678", "lan@example.com", "Gọi trước 1 giờ")
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	if lan.ID == "" || lan.UserID != user || lan.Name != "Chị Lan" || lan.Phone != "0912345678" ||
		lan.Email != "lan@example.com" || lan.Note != "Gọi trước 1 giờ" || lan.CreatedAt.IsZero() {
		t.Errorf("khách vừa tạo sai: %+v", lan)
	}
	if _, err := s.CreateClient(ctx, user, "Anh Đào", "+84987654321", "dao@studio.vn", "Album cưới ngoại cảnh"); err != nil {
		t.Fatalf("CreateClient 2: %v", err)
	}
	if _, err := s.CreateClient(ctx, other, "Khách người khác", "0900000000", "", ""); err != nil {
		t.Fatalf("CreateClient người khác: %v", err)
	}

	got, err := s.GetClient(ctx, lan.ID)
	if err != nil || got.Name != "Chị Lan" {
		t.Errorf("GetClient: %+v %v", got, err)
	}
	if _, err := s.GetClient(ctx, "khong-co"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetClient id lạ: %v", err)
	}

	names := func(query string) []string {
		t.Helper()
		list, err := s.ListClients(ctx, user, query, 0, nil)
		if err != nil {
			t.Fatalf("ListClients %q: %v", query, err)
		}
		out := []string{}
		for _, c := range list {
			out = append(out, c.Name)
		}
		return out
	}
	if got := names(""); len(got) != 2 || slices.Contains(got, "Khách người khác") {
		t.Errorf("danh sách chưa lọc đúng chủ: %v", got)
	}
	for q, want := range map[string]string{
		"lan":        "Chị Lan",
		"CHI LAN":    "Chị Lan",
		"0912":       "Chị Lan",
		"9876":       "Anh Đào",
		"studio":     "Anh Đào",
		"ngoai canh": "Anh Đào",
		"dao studio": "Anh Đào",
		"khong-co":   "",
		"%":          "",
	} {
		got := names(q)
		if want == "" {
			if len(got) != 0 {
				t.Errorf("tìm %q = %v, muốn rỗng", q, got)
			}
		} else if len(got) != 1 || got[0] != want {
			t.Errorf("tìm %q = %v, muốn [%s]", q, got, want)
		}
	}

	// Phân trang theo khoá (created_at, id): không lặp, không sót.
	first, err := s.ListClients(ctx, user, "", 1, nil)
	if err != nil || len(first) != 1 {
		t.Fatalf("trang đầu: %+v %v", first, err)
	}
	rest, err := s.ListClients(ctx, user, "", 10,
		&store.ClientCursor{CreatedAt: first[0].CreatedAt, ID: first[0].ID})
	if err != nil || len(rest) != 1 || rest[0].ID == first[0].ID {
		t.Errorf("trang sau: %+v %v", rest, err)
	}

	// Sửa khách đồng bộ tên trên buổi chụp đang gắn, không đụng buổi khác.
	sess, err := s.CreateSessionWithClient(ctx, user, "Cưới nhà Lan", "", lan.ID,
		time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("CreateSessionWithClient: %v", err)
	}
	updated, err := s.UpdateClient(ctx, lan.ID, "Chị Lan Nguyễn", "0909000111", "lan.new@example.com", "Ghi chú mới")
	if err != nil {
		t.Fatalf("UpdateClient: %v", err)
	}
	if updated.Name != "Chị Lan Nguyễn" || updated.Phone != "0909000111" || updated.Email != "lan.new@example.com" ||
		updated.Note != "Ghi chú mới" || !updated.UpdatedAt.After(lan.UpdatedAt) && !updated.UpdatedAt.Equal(lan.UpdatedAt) {
		t.Errorf("sau khi sửa: %+v", updated)
	}
	readSess, err := s.GetSession(ctx, sess.ID)
	if err != nil || readSess.ClientName != "Chị Lan Nguyễn" || readSess.ClientID != lan.ID {
		t.Errorf("buổi chụp chưa theo tên khách mới: %+v %v", readSess, err)
	}
	if _, err := s.UpdateClient(ctx, "khong-co", "x", "", "", ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("sửa khách không có: %v", err)
	}

	if err := s.DeleteClient(ctx, lan.ID); err != nil {
		t.Fatalf("DeleteClient: %v", err)
	}
	if _, err := s.GetClient(ctx, lan.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("khách đã xoá vẫn đọc được: %v", err)
	}
	if err := s.DeleteClient(ctx, lan.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("xoá lần hai: %v", err)
	}
	if got := names(""); len(got) != 1 || got[0] != "Anh Đào" {
		t.Errorf("sau xoá còn %v", got)
	}
}

func testClientSessionsAndDeleteKeepsSession(t *testing.T, s store.Store) {
	ctx := context.Background()
	user := newUserID(t, s)
	other := newUserID(t, s)

	free, err := s.CreateSession(ctx, user, "Buổi chưa gắn khách", "Tên tự do", longAgo)
	if err != nil {
		t.Fatal(err)
	}
	if free.ClientID != "" || free.ClientName != "Tên tự do" {
		t.Errorf("buổi tự do: %+v", free)
	}
	client, err := s.CreateClient(ctx, user, "Cô dâu", "0912345678", "", "")
	if err != nil {
		t.Fatal(err)
	}
	otherClient, err := s.CreateClient(ctx, other, "Khách lạ", "", "", "")
	if err != nil {
		t.Fatal(err)
	}

	// Gắn lúc tạo buổi chụp.
	linked, err := s.CreateSessionWithClient(ctx, user, "Buổi của cô dâu", "", client.ID, longAgo.Add(time.Hour))
	if err != nil {
		t.Fatalf("CreateSessionWithClient: %v", err)
	}
	if linked.ClientID != client.ID || linked.ClientName != "Cô dâu" {
		t.Errorf("tạo buổi gắn khách: %+v", linked)
	}
	if _, err := s.CreateSessionWithClient(ctx, user, "Sai khách", "", otherClient.ID, longAgo); !errors.Is(err, store.ErrInvalidInput) {
		t.Errorf("tạo buổi với khách người khác: %v", err)
	}
	if _, err := s.CreateSessionWithClient(ctx, user, "Khách bịa", "", "khong-co", longAgo); !errors.Is(err, store.ErrInvalidInput) {
		t.Errorf("tạo buổi với khách bịa: %v", err)
	}
	if _, err := s.GetSession(ctx, "x"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("buổi lạ: %v", err)
	}

	// Gắn/gỡ bằng SetSessionClient.
	got, err := s.SetSessionClient(ctx, free.ID, client.ID)
	if err != nil {
		t.Fatalf("SetSessionClient gắn: %v", err)
	}
	if got.ClientID != client.ID || got.ClientName != "Cô dâu" {
		t.Errorf("gắn không đổi tên khách: %+v", got)
	}
	if _, err := s.SetSessionClient(ctx, free.ID, otherClient.ID); !errors.Is(err, store.ErrInvalidInput) {
		t.Errorf("gắn khách người khác: %v", err)
	}
	if _, err := s.SetSessionClient(ctx, "khong-co", client.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("gắn vào buổi không có: %v", err)
	}

	// Danh sách buổi của khách: chỉ của chủ, mới nhất trước.
	mine, err := s.ListClientSessions(ctx, user, client.ID)
	if err != nil || len(mine) != 2 {
		t.Fatalf("ListClientSessions: %+v %v", mine, err)
	}
	if mine[0].ID != linked.ID || mine[1].ID != free.ID {
		t.Errorf("thứ tự buổi của khách sai: %s, %s", mine[0].ID, mine[1].ID)
	}
	if theirs, err := s.ListClientSessions(ctx, other, client.ID); err != nil || len(theirs) != 0 {
		t.Errorf("người khác thấy buổi của khách này: %+v %v", theirs, err)
	}

	// UpdateSession: nil giữ liên kết, chuỗi rỗng gỡ, id khác gắn lại.
	same := client.ID
	renamed, err := s.UpdateSession(ctx, linked.ID, "Tên mới", "Tên khách gửi kèm", &same)
	if err != nil || renamed.Name != "Tên mới" || renamed.ClientID != client.ID || renamed.ClientName != "Cô dâu" {
		t.Errorf("UpdateSession giữ/gắn khách: %+v %v", renamed, err)
	}
	renamed, err = s.UpdateSession(ctx, linked.ID, "Tên mới hơn", "Tên khách gửi kèm", nil)
	if err != nil || renamed.ClientName != "Tên khách gửi kèm" || renamed.ClientID != client.ID {
		t.Errorf("UpdateSession nil: %+v %v", renamed, err)
	}
	empty := ""
	detached, err := s.UpdateSession(ctx, linked.ID, "Tên mới hơn", "Tự do", &empty)
	if err != nil || detached.ClientID != "" || detached.ClientName != "Tự do" {
		t.Errorf("UpdateSession gỡ: %+v %v", detached, err)
	}
	if _, err := s.UpdateSession(ctx, linked.ID, "x", "", &otherClient.ID); !errors.Is(err, store.ErrInvalidInput) {
		t.Errorf("UpdateSession gắn khách người khác: %v", err)
	}
	if _, err := s.UpdateSession(ctx, "khong-co", "x", "", nil); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("UpdateSession buổi lạ: %v", err)
	}
	if _, err := s.SetSessionClient(ctx, linked.ID, client.ID); err != nil {
		t.Fatal(err)
	}

	// Xoá khách KHÔNG xoá buổi chụp: gỡ liên kết, giữ tên chữ tự do đang có.
	if err := s.DeleteClient(ctx, client.ID); err != nil {
		t.Fatalf("DeleteClient: %v", err)
	}
	for _, id := range []string{free.ID, linked.ID} {
		sess, err := s.GetSession(ctx, id)
		if err != nil {
			t.Fatalf("xoá khách làm mất buổi chụp %s: %v", id, err)
		}
		if sess.ClientID != "" {
			t.Errorf("buổi %s còn trỏ tới khách đã xoá: %+v", id, sess)
		}
		if sess.ClientName == "" {
			t.Errorf("buổi %s mất luôn tên khách cũ", id)
		}
	}
	if list, err := s.ListClientSessions(ctx, user, client.ID); err != nil || len(list) != 0 {
		t.Errorf("buổi vẫn nằm trong khách đã xoá: %+v %v", list, err)
	}
}

func testSameNameClientsStaySeparate(t *testing.T, s store.Store) {
	ctx := context.Background()
	user := newUserID(t, s)
	a, err := s.CreateClient(ctx, user, "Chị Lan", "0911111111", "", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateClient(ctx, user, "Chị Lan", "0922222222", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID {
		t.Fatal("hai khách trùng tên bị gộp làm một")
	}
	s1, err := s.CreateSessionWithClient(ctx, user, "Buổi 1", "", a.ID, longAgo)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := s.CreateSessionWithClient(ctx, user, "Buổi 2", "", b.ID, longAgo.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if s1.ClientID == s2.ClientID {
		t.Error("hai buổi trỏ về cùng một khách dù tên chỉ là chữ tự do")
	}
	if err := s.DeleteClient(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	kept, err := s.GetSession(ctx, s2.ID)
	if err != nil || kept.ClientID != b.ID {
		t.Errorf("xoá khách này ảnh hưởng khách trùng tên kia: %+v %v", kept, err)
	}
	unlinked, err := s.GetSession(ctx, s1.ID)
	if err != nil || unlinked.ClientID != "" {
		t.Errorf("buổi của khách bị xoá chưa gỡ liên kết: %+v %v", unlinked, err)
	}
}
