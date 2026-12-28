package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/migrate"
)

const defaultDSN = "postgres://camera:camera@127.0.0.1:5433/camera?sslmode=disable"

// repoEnv là một hàng đợi kèm cách tạo dữ liệu nền và tua thời gian.
type repoEnv struct {
	Repo
	// image tạo user, buổi chụp và một ảnh, trả Job sẵn sàng để xếp hàng.
	image func() Job
	// age làm mọi việc trông như đã đứng yên lâu thêm d.
	age func(d time.Duration)
}

func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = defaultDSN
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("t%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Skipf("không kết nối được Postgres — bỏ qua (%v)", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("không có Postgres — bỏ qua test tích hợp (%v)", err)
	}
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		pool.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		pool.Close()
	})
	if err := migrate.Run(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

func pgEnv(t *testing.T) repoEnv { return pgEnvOn(t, newPool(t)) }

func pgEnvOn(t *testing.T, pool *pgxpool.Pool) repoEnv {
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	return repoEnv{
		Repo: NewPGRepo(pool),
		image: func() Job {
			j := Job{UserID: ids.New(), SessionID: ids.New(), ImageID: ids.New(), Payload: Payload{Quality: 90}}
			exec(`INSERT INTO users (id) VALUES ($1)`, j.UserID)
			exec(`INSERT INTO sessions (id, user_id, name, started_at) VALUES ($1, $2, 'x', now())`, j.SessionID, j.UserID)
			exec(`INSERT INTO images (id, session_id, client_id, filename, format, byte_size, captured_at, is_raw, revision)
				VALUES ($1, $2, 'c', 'a.jpg', 'JPEG', 1, now(), false, 1)`, j.ImageID, j.SessionID)
			return j
		},
		age: func(d time.Duration) {
			exec(`UPDATE jobs SET updated_at = updated_at - $1::float8 * interval '1 second',
				run_after = run_after - $1::float8 * interval '1 second'`, d.Seconds())
		},
	}
}

func memEnv(*testing.T) repoEnv {
	var mu sync.Mutex
	var shift time.Duration
	return repoEnv{
		Repo: NewMemRepo(func() time.Time { mu.Lock(); defer mu.Unlock(); return time.Now().Add(shift) }),
		image: func() Job {
			return Job{UserID: ids.New(), SessionID: ids.New(), ImageID: ids.New(), Payload: Payload{Quality: 90}}
		},
		age: func(d time.Duration) { mu.Lock(); shift += d; mu.Unlock() },
	}
}

// Hai bản phải hành xử như nhau: test của worker và HTTP chạy trên bản bộ nhớ,
// production chạy bản Postgres.
func TestRepoConformance(t *testing.T) {
	for name, open := range map[string]func(*testing.T) repoEnv{"memory": memEnv, "postgres": pgEnv} {
		t.Run(name, func(t *testing.T) { testRepo(t, open(t)) })
	}
}

func testRepo(t *testing.T, e repoEnv) {
	ctx := context.Background()
	enqueue := func(t *testing.T, jobs ...Job) []string {
		t.Helper()
		got, err := e.Enqueue(ctx, jobs)
		if err != nil || len(got) != len(jobs) {
			t.Fatalf("Enqueue: %v %v", got, err)
		}
		return got
	}
	claim := func(t *testing.T) Job {
		t.Helper()
		j, ok, err := e.Claim(ctx)
		if err != nil || !ok {
			t.Fatalf("Claim: ok=%v err=%v", ok, err)
		}
		return j
	}
	empty := func(t *testing.T) {
		t.Helper()
		if j, ok, err := e.Claim(ctx); ok || err != nil {
			t.Fatalf("hàng đợi phải trống: %+v %v", j, err)
		}
	}
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Run("vòng đời và quyền sở hữu", func(t *testing.T) {
		in := e.image()
		in.Payload = Payload{PresetID: "p", Overrides: map[string]any{"exposure": 1.5}, LongEdge: 800, Quality: 80}
		id := enqueue(t, in)[0]
		if _, err := e.Get(ctx, ids.New(), id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("người khác phải nhận ErrNotFound, nhận %v", err)
		}
		if _, err := e.Get(ctx, in.UserID, ids.New()); !errors.Is(err, ErrNotFound) {
			t.Fatalf("id lạ: %v", err)
		}
		j := claim(t)
		if j.ID != id || j.UserID != in.UserID || j.SessionID != in.SessionID || j.ImageID != in.ImageID ||
			j.Attempts != 1 || j.Payload.LongEdge != 800 || j.Payload.Overrides["exposure"] != 1.5 || j.Payload.PresetID != "p" {
			t.Fatalf("sai việc: %+v", j)
		}
		empty(t)
		must(t, e.Heartbeat(ctx, j))
		must(t, e.Complete(ctx, j, json.RawMessage(`{"width":7}`)))
		got, err := e.Get(ctx, in.UserID, id)
		must(t, err)
		var res Result
		must(t, json.Unmarshal(got.Result, &res))
		if got.Status != StatusDone || res.Width != 7 || got.Error != "" {
			t.Fatalf("sau khi xong: %+v", got)
		}
	})

	t.Run("bấm đúp không tạo hai việc", func(t *testing.T) {
		a := e.image()
		b := a
		b.Payload.LongEdge = 500
		first := enqueue(t, a)[0]
		if again := enqueue(t, a)[0]; again != first {
			t.Fatal("payload y hệt phải trả lại việc đang chờ")
		}
		second := enqueue(t, b)[0]
		if second == first {
			t.Fatal("payload khác phải là việc mới")
		}
		// Hàng đợi là [a, b]; xin lại a phải thành việc thứ ba, nếu không kết quả
		// cuối cùng sẽ là b.
		third := enqueue(t, a)[0]
		if third == first || third == second {
			t.Fatal("không được gộp với việc đã có việc mới hơn đứng sau")
		}
		// Cùng một ảnh: tuần tự, đúng thứ tự.
		for _, want := range []string{first, second, third} {
			j := claim(t)
			if j.ID != want {
				t.Fatalf("sai thứ tự: %s, cần %s", j.ID, want)
			}
			empty(t)
			must(t, e.Complete(ctx, j, json.RawMessage(`{}`)))
		}
	})

	t.Run("đang chạy thì không gộp", func(t *testing.T) {
		in := e.image()
		first := enqueue(t, in)[0]
		running := claim(t)
		// Việc đang chạy có thể đã đọc file nguồn cũ; yêu cầu mới phải được chạy lại.
		if enqueue(t, in)[0] == first {
			t.Fatal("không được gộp vào việc đang chạy")
		}
		must(t, e.Complete(ctx, running, json.RawMessage(`{}`)))
		must(t, e.Complete(ctx, claim(t), json.RawMessage(`{}`)))
	})

	t.Run("thử lại sau một khoảng, giữ thứ tự", func(t *testing.T) {
		a := e.image()
		id := enqueue(t, a)[0]
		must(t, e.Retry(ctx, claim(t), time.Hour))
		newer := a
		newer.Payload.Quality = 50
		enqueue(t, newer)
		empty(t) // việc mới phải chờ việc cũ, dù việc cũ chưa đến hạn
		e.age(2 * time.Hour)
		j := claim(t)
		if j.ID != id || j.Attempts != 2 {
			t.Fatalf("cần việc cũ lần 2: %+v", j)
		}
		must(t, e.Fail(ctx, j, "hỏng"))
		got, _ := e.Get(ctx, a.UserID, id)
		if got.Status != StatusFailed || got.Error != "hỏng" {
			t.Fatalf("%+v", got)
		}
		must(t, e.Complete(ctx, claim(t), json.RawMessage(`{}`)))
	})

	t.Run("trả lại không tốn lượt thử", func(t *testing.T) {
		enqueue(t, e.image())
		must(t, e.Release(ctx, claim(t)))
		j := claim(t)
		if j.Attempts != 1 {
			t.Fatalf("attempts = %d", j.Attempts)
		}
		must(t, e.Complete(ctx, j, json.RawMessage(`{}`)))
	})

	t.Run("thu hồi việc bị bỏ rơi", func(t *testing.T) {
		in := e.image()
		id := enqueue(t, in)[0]
		old := claim(t)
		if n, err := e.RecoverStale(ctx, time.Minute, 2); n != 0 || err != nil {
			t.Fatalf("việc còn mới không được thu hồi: %d %v", n, err)
		}
		e.age(2 * time.Minute)
		if n, err := e.RecoverStale(ctx, time.Minute, 2); n != 1 || err != nil {
			t.Fatalf("%d %v", n, err)
		}
		cur := claim(t)
		// Worker cũ tỉnh lại: vé đã hết hạn, không được đụng vào việc nữa.
		for op, err := range map[string]error{
			"Heartbeat": e.Heartbeat(ctx, old), "Complete": e.Complete(ctx, old, json.RawMessage(`{}`)),
			"Fail": e.Fail(ctx, old, "x"), "Retry": e.Retry(ctx, old, 0), "Release": e.Release(ctx, old),
		} {
			if !errors.Is(err, ErrLostClaim) {
				t.Errorf("%s với vé cũ: %v", op, err)
			}
		}
		if cur.Attempts != 2 {
			t.Fatalf("attempts = %d", cur.Attempts)
		}
		e.age(2 * time.Minute)
		if n, err := e.RecoverStale(ctx, time.Minute, 2); n != 1 || err != nil {
			t.Fatalf("%d %v", n, err)
		}
		if got, _ := e.Get(ctx, in.UserID, id); got.Status != StatusFailed || got.Error == "" {
			t.Fatalf("hết lượt thử phải hỏng hẳn: %+v", got)
		}
		empty(t)
	})

	t.Run("nhiều worker không lấy trùng", func(t *testing.T) {
		const n = 30
		var batch []Job
		for range n {
			batch = append(batch, e.image())
		}
		enqueue(t, batch...)
		var mu sync.Mutex
		seen := map[string]int{}
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				for {
					j, ok, err := e.Claim(ctx)
					if err != nil {
						t.Error(err)
						return
					}
					if !ok {
						return
					}
					mu.Lock()
					seen[j.ID]++
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		for id, c := range seen {
			if c != 1 {
				t.Errorf("%s bị lấy %d lần", id, c)
			}
		}
		// SKIP LOCKED cho phép một worker thấy hàng đợi "trống" trong khoảnh khắc,
		// nên vét nốt trước khi đếm.
		for {
			j, ok, _ := e.Claim(ctx)
			if !ok {
				break
			}
			seen[j.ID]++
		}
		if len(seen) != n {
			t.Errorf("lấy được %d/%d việc", len(seen), n)
		}
	})

	t.Run("RunJobs chỉ trả việc của đúng chủ và đúng lượt", func(t *testing.T) {
		runID := ids.New()
		base := e.image()
		j1, j2 := base, base
		j1.Payload = Payload{Quality: 90, RunID: runID, RecipeID: "r1"}
		j2.Payload = Payload{Quality: 80, RunID: runID, RecipeID: "r2"}
		other := e.image()
		other.Payload = Payload{Quality: 90, RunID: runID, RecipeID: "r1"}
		enqueue(t, j1, j2, other)

		mine, err := e.RunJobs(ctx, base.UserID, runID)
		seenRecipe := map[string]bool{}
		for _, j := range mine {
			if j.UserID != base.UserID {
				t.Errorf("lẫn việc người khác: %+v", j)
			}
			seenRecipe[j.Payload.RecipeID] = true
		}
		if err != nil || len(mine) != 2 || !seenRecipe["r1"] || !seenRecipe["r2"] {
			t.Fatalf("RunJobs = %+v, %v", mine, err)
		}
		theirs, err := e.RunJobs(ctx, other.UserID, runID)
		if err != nil || len(theirs) != 1 || theirs[0].UserID != other.UserID {
			t.Errorf("người khác thấy %+v, %v", theirs, err)
		}
		for _, u := range []string{ids.New(), base.UserID} {
			if got, err := e.RunJobs(ctx, u, ids.New()); err != nil || len(got) != 0 {
				t.Errorf("lượt không có = %+v, %v", got, err)
			}
		}
		if got, err := e.RunJobs(ctx, base.UserID, "abc"); err != nil || len(got) != 0 {
			t.Errorf("runID rác = %+v, %v", got, err)
		}
	})
}

// Một server đang giữ khoá dòng đầu hàng đợi không được làm các server khác đứng chờ.
func TestClaimSkipsLockedRow(t *testing.T) {
	pool := newPool(t)
	e := pgEnvOn(t, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ids, err := e.Enqueue(ctx, []Job{e.image(), e.image()})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var locked string
	if err := tx.QueryRow(ctx, `SELECT id::text FROM jobs ORDER BY created_at, id LIMIT 1 FOR UPDATE`).Scan(&locked); err != nil {
		t.Fatal(err)
	}
	j, ok, err := e.Claim(ctx)
	if err != nil || !ok || j.ID == locked || (j.ID != ids[0] && j.ID != ids[1]) {
		t.Fatalf("phải lấy được việc còn lại: ok=%v err=%v %s", ok, err, j.ID)
	}
}
