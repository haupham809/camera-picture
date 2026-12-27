package auth

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const goodPassword = "mat-khau-du-dai-12"

// stubRepo là Repo tối thiểu, và ghi lại chuỗi lời gọi. Không dùng memrepo được: package
// đó import auth, còn test này phải nằm trong auth để thay hàm băm.
type stubRepo struct {
	Repo
	mu      sync.Mutex
	users   map[string]User
	hashes  map[string][]byte
	clients map[string]time.Time
	calls   []string
}

func (r *stubRepo) log(name string) func() {
	r.mu.Lock()
	r.calls = append(r.calls, name)
	return r.mu.Unlock
}

func (r *stubRepo) UserByEmail(_ context.Context, email string) (User, error) {
	defer r.log("UserByEmail")()
	if u, ok := r.users[email]; ok {
		return u, nil
	}
	return User{}, ErrUserNotFound
}

func (r *stubRepo) PasswordHash(_ context.Context, id string) ([]byte, error) {
	defer r.log("PasswordHash")()
	if h, ok := r.hashes[id]; ok {
		return h, nil
	}
	return nil, ErrUserNotFound
}

func (r *stubRepo) CreateUser(_ context.Context, email, _ string, _ bool) (User, error) {
	defer r.log("CreateUser")()
	u := User{ID: "id-" + email, Email: email}
	r.users[email] = u
	return u, nil
}

func (r *stubRepo) SetPasswordHash(_ context.Context, id string, h []byte) error {
	defer r.log("SetPasswordHash")()
	r.hashes[id] = h
	return nil
}

func (r *stubRepo) LinkIdentity(context.Context, IdentityRecord) error { return nil }

func (r *stubRepo) CreateSession(context.Context, string, []byte, time.Time) error {
	defer r.log("CreateSession")()
	return nil
}

func (r *stubRepo) RememberClient(_ context.Context, key []byte, at time.Time) error {
	defer r.log("RememberClient")()
	r.clients[string(key)] = at
	return nil
}

func (r *stubRepo) ClientKnown(_ context.Context, key []byte, since time.Time) (bool, error) {
	defer r.log("ClientKnown")()
	return r.clients[string(key)].After(since), nil
}

// Không ghi vào calls: các test thứ tự lời gọi ở đây chỉ quan tâm đường mật khẩu,
// và tài khoản trong stub chưa bật TOTP.
func (r *stubRepo) TOTPConfigured() bool { return false }

func (r *stubRepo) TOTP(context.Context, string) (TOTPRecord, error) {
	return TOTPRecord{}, ErrTOTPNotFound
}

type limitEnv struct {
	*Service
	t        *testing.T
	repo     *stubRepo
	clock    time.Time
	compares atomic.Int64
}

// newLimitEnv thay bcrypt bằng phép so chuỗi để thử được hàng trăm lượt.
func newLimitEnv(t *testing.T) *limitEnv {
	e := &limitEnv{t: t, clock: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), repo: &stubRepo{
		users: map[string]User{}, hashes: map[string][]byte{}, clients: map[string]time.Time{},
	}}
	e.Service = NewService(e.repo, nil, func() time.Time { return e.clock })
	e.hashes = newHashGateSize(4)
	e.hashes.generateFn = func(p []byte, _ int) ([]byte, error) { return p, nil }
	e.hashes.compareFn = func(h, p []byte) error {
		e.compares.Add(1)
		if string(h) != string(p) {
			return bcrypt.ErrMismatchedHashAndPassword
		}
		return nil
	}
	return e
}

func (e *limitEnv) signUp(email, ip string) {
	e.t.Helper()
	if _, _, err := e.SignUpWithPassword(context.Background(), email, goodPassword, "", ip); err != nil {
		e.t.Fatalf("đăng ký %s: %v", email, err)
	}
}

func (e *limitEnv) try(email, password, ip string) error {
	_, _, err := e.SignInWithPassword(context.Background(), email, password, ip)
	return err
}

func (e *limitEnv) fail(n int, email, ip string) {
	e.t.Helper()
	for i := range n {
		if err := e.try(email, "sai", ip); !errors.Is(err, ErrWrongCredentials) {
			e.t.Fatalf("lượt sai %d của %s từ %s: %v", i+1, email, ip, err)
		}
	}
}

func (e *limitEnv) wantLimited(err error, after time.Duration) {
	e.t.Helper()
	var re RateLimitError
	if !errors.As(err, &re) || re.RetryAfter != after {
		e.t.Fatalf("lỗi = %#v, muốn RateLimitError sau %v", err, after)
	}
}

func TestGuessingOneAccountIsLimited(t *testing.T) {
	e := newLimitEnv(t)
	e.signUp("a@example.com", "192.0.2.1")
	e.signUp("b@example.com", "192.0.2.1")
	const ip = "203.0.113.5"

	e.fail(maxSignInFailuresPair, "a@example.com", ip)
	before := e.compares.Load()
	e.clock = e.clock.Add(5 * time.Minute)
	// Mật khẩu ĐÚNG cũng bị từ chối, nếu không 429 chẳng ngăn được việc dò.
	e.wantLimited(e.try("a@example.com", goodPassword, ip), 10*time.Minute)
	if e.compares.Load() != before {
		t.Error("lượt bị từ chối vẫn tốn một phép băm")
	}
	if err := e.try("b@example.com", goodPassword, ip); err != nil {
		t.Errorf("tài khoản khác bị vạ lây: %v", err)
	}
	if err := e.try("a@example.com", goodPassword, "192.0.2.77"); err != nil {
		t.Errorf("chủ tài khoản ở địa chỉ khác bị chặn: %v", err)
	}

	// Thử tiếp trong lúc bị chặn không được kéo dài thời gian chặn.
	for range 50 {
		_ = e.try("a@example.com", "sai", ip)
	}
	e.clock = e.clock.Add(10 * time.Minute)
	if err := e.try("a@example.com", goodPassword, ip); err != nil {
		t.Errorf("hết cửa sổ vẫn bị chặn: %v", err)
	}
}

// Email có thật, email chưa đăng ký và tài khoản chỉ dùng Google phải cho cùng kết quả,
// cùng số phép băm và cùng chuỗi truy vấn ở MỌI lượt, kể cả sau khi chạm trần.
func TestLimitDoesNotRevealAccounts(t *testing.T) {
	type trace struct {
		errs     []error
		calls    []string
		compares int64
	}
	run := func(prepare func(*limitEnv)) trace {
		e := newLimitEnv(t)
		prepare(e)
		e.repo.calls = nil
		var tr trace
		for i := range maxSignInFailuresAccount + 20 {
			tr.errs = append(tr.errs, e.try("x@example.com", "sai", fmt.Sprintf("198.51.100.%d", i/8)))
		}
		tr.calls, tr.compares = e.repo.calls, e.compares.Load()
		return tr
	}

	missing := run(func(*limitEnv) {})
	if missing.compares != maxSignInFailuresAccount {
		t.Fatalf("số phép băm = %d, muốn %d", missing.compares, maxSignInFailuresAccount)
	}
	for name, prepare := range map[string]func(*limitEnv){
		"có thật":      func(e *limitEnv) { e.signUp("x@example.com", "192.0.2.1") },
		"chỉ Google":   func(e *limitEnv) { e.repo.users["x@example.com"] = User{ID: "g"} },
		"hash rỗng":    func(e *limitEnv) { e.repo.users["x@example.com"] = User{ID: "g"}; e.repo.hashes["g"] = nil },
		"viết hoa lẫn": func(e *limitEnv) { e.signUp(" X@Example.com ", "192.0.2.1") },
	} {
		if got := run(prepare); !reflect.DeepEqual(got, missing) {
			t.Errorf("%s khác với email chưa đăng ký", name)
		}
	}
}

// Kẻ tấn công có nhiều địa chỉ IP không được giữ chủ tài khoản ở ngoài cửa.
func TestOwnerIsNotLockedOut(t *testing.T) {
	e := newLimitEnv(t)
	const owner = "192.0.2.1"
	e.signUp("a@example.com", owner)

	for i := range maxSignInFailuresAccount / maxSignInFailuresPair {
		e.fail(maxSignInFailuresPair, "a@example.com", fmt.Sprintf("203.0.113.%d", i))
	}
	e.wantLimited(e.try("a@example.com", goodPassword, "198.51.100.1"), attemptWindow)
	if err := e.try("a@example.com", goodPassword, owner); err != nil {
		t.Fatalf("chủ tài khoản ở địa chỉ quen bị khoá: %v", err)
	}
	// Địa chỉ quen chỉ được miễn trần chung, không được đoán vô hạn.
	e.fail(maxSignInFailuresPair, "a@example.com", owner)
	e.wantLimited(e.try("a@example.com", goodPassword, owner), attemptWindow)

	// Quen với tài khoản này không có nghĩa là quen với tài khoản khác.
	e.clock = e.clock.Add(attemptWindow)
	for i := range maxSignInFailuresAccount / maxSignInFailuresPair {
		e.fail(maxSignInFailuresPair, "b@example.com", fmt.Sprintf("203.0.113.%d", i))
	}
	e.wantLimited(e.try("b@example.com", "sai", owner), attemptWindow)
}

func TestSprayingFromOneAddressIsLimited(t *testing.T) {
	e := newLimitEnv(t)
	for i := range maxSignInFailuresClient {
		// Đổi địa chỉ trong cùng /64 không được tính là người khác.
		e.fail(1, fmt.Sprintf("u%d@example.com", i), fmt.Sprintf("2001:db8:0:1::%x", i+1))
	}
	e.wantLimited(e.try("moi@example.com", "sai", "2001:db8:0:1:ffff::1"), attemptWindow)
	e.fail(1, "moi@example.com", "2001:db8:0:2::1")
}

func TestSuccessfulSignInsAreNotCounted(t *testing.T) {
	e := newLimitEnv(t)
	e.signUp("a@example.com", "192.0.2.1")
	for i := range maxSignInFailuresClient * 2 {
		if err := e.try("a@example.com", goodPassword, "192.0.2.9"); err != nil {
			t.Fatalf("lượt đúng thứ %d: %v", i+1, err)
		}
	}
	// Gõ nhầm rồi đúng thì được đếm lại từ đầu.
	e.fail(maxSignInFailuresPair-1, "a@example.com", "192.0.2.9")
	if err := e.try("a@example.com", goodPassword, "192.0.2.9"); err != nil {
		t.Fatal(err)
	}
	e.fail(maxSignInFailuresPair, "a@example.com", "192.0.2.9")
}

func TestParallelGuessesCannotExceedLimit(t *testing.T) {
	e := newLimitEnv(t)
	e.hashes.queue = make(chan struct{}, 1000)
	var wg sync.WaitGroup
	for range 200 {
		wg.Go(func() { _ = e.try("a@example.com", "sai", "203.0.113.5") })
	}
	wg.Wait()
	if n := e.compares.Load(); n != maxSignInFailuresPair {
		t.Errorf("đã băm %d lần, muốn đúng %d", n, maxSignInFailuresPair)
	}
}

func TestSignUpIsLimited(t *testing.T) {
	e := newLimitEnv(t)
	for i := range maxSignUpsClient - 1 {
		e.signUp(fmt.Sprintf("u%d@example.com", i), "203.0.113.5")
	}
	signUp := func(email, password, ip string) error {
		_, _, err := e.SignUpWithPassword(context.Background(), email, password, "", ip)
		return err
	}
	if err := signUp("x@example.com", "ngan", "203.0.113.5"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("form sai: %v", err)
	}
	if err := signUp("u0@example.com", goodPassword, "203.0.113.5"); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("email trùng: %v", err)
	}
	// Sau trần, email đã có và email mới phải trông như nhau.
	e.wantLimited(signUp("u0@example.com", goodPassword, "203.0.113.5"), attemptWindow)
	e.wantLimited(signUp("x@example.com", goodPassword, "203.0.113.5"), attemptWindow)
	e.signUp("x@example.com", "203.0.113.6")
}

func TestHashingIsBounded(t *testing.T) {
	e := newLimitEnv(t)
	e.hashes = newHashGateSize(2)
	var running, peak atomic.Int64
	release := make(chan struct{})
	e.hashes.compareFn = func(_, _ []byte) error {
		n := running.Add(1)
		defer running.Add(-1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		<-release
		return bcrypt.ErrMismatchedHashAndPassword
	}

	const callers = 100
	errs := make(chan error, callers)
	for i := range callers {
		go func() {
			errs <- e.try("a@example.com", "sai", fmt.Sprintf("2001:db8:0:%x::1", i))
		}()
	}
	// Mọi lượt vượt hàng đợi phải bị trả về NGAY, khi chưa có phép băm nào xong. Trần
	// theo tài khoản (50) lớn hơn hàng đợi (40) nên lỗi có thể là một trong hai.
	queue := 2 * hashQueuePerSlot
	for range callers - queue {
		err := <-errs
		if !errors.Is(err, ErrBusy) && !errors.As(err, new(RateLimitError)) {
			t.Fatalf("lỗi = %v, muốn bị từ chối", err)
		}
	}
	close(release)
	for range queue {
		if err := <-errs; !errors.Is(err, ErrWrongCredentials) {
			t.Errorf("lượt trong hàng đợi: %v", err)
		}
	}
	if peak.Load() != 2 {
		t.Errorf("đỉnh %d phép băm cùng lúc, muốn 2", peak.Load())
	}
}

// Máy chủ bận không phải lỗi của người gõ mật khẩu.
func TestBusyIsNotCountedAsFailure(t *testing.T) {
	e := newLimitEnv(t)
	e.signUp("a@example.com", "192.0.2.1")
	e.hashes.wait = time.Millisecond
	for range cap(e.hashes.slots) {
		e.hashes.slots <- struct{}{}
	}
	for range maxSignInFailuresPair + 1 {
		if err := e.try("a@example.com", goodPassword, "192.0.2.1"); !errors.Is(err, ErrBusy) {
			t.Fatalf("lỗi = %v, muốn ErrBusy", err)
		}
	}
	if len(e.hashes.queue) != 0 {
		t.Error("lượt hết giờ còn chiếm chỗ trong hàng đợi")
	}
	<-e.hashes.slots
	if err := e.try("a@example.com", goodPassword, "192.0.2.1"); err != nil {
		t.Errorf("hết bận mà vẫn không vào được: %v", err)
	}
}

func TestLimiterMemoryIsBounded(t *testing.T) {
	clock := time.Unix(0, 0)
	l := newLimiter(func() time.Time { return clock })
	l.size = 100
	take := func(i int) {
		if _, err := l.take([]limit{{key: keyOf("k", fmt.Sprint(i)), max: 1}}); err != nil {
			t.Fatalf("khoá mới %d bị từ chối: %v", i, err)
		}
	}
	for i := range 1000 {
		take(i)
		if len(l.windows) > l.size {
			t.Fatalf("giữ %d khoá, trần %d", len(l.windows), l.size)
		}
	}
	clock = clock.Add(attemptWindow)
	take(1000)
	if len(l.windows) != 1 {
		t.Errorf("còn %d khoá sau khi mọi cửa sổ hết hạn, muốn 1", len(l.windows))
	}
}
