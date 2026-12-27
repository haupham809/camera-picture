package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"runtime"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/hauph/camera/backend/internal/clientip"
)

// Chống dò mật khẩu.
//
// Bộ đếm nằm trong bộ nhớ của tiến trình: chạy N bản sao server thì trần thực tế là N
// lần các số dưới đây, và khởi động lại là đếm từ đầu. Chấp nhận được vì trần đặt thấp
// hơn rất xa mức cần để đoán một mật khẩu 12 ký tự, đổi lại một đợt tấn công không
// biến thành tải ghi lên Postgres.
const (
	attemptWindow = 15 * time.Minute

	// Theo địa chỉ, trên mọi tài khoản: chặn thử một mật khẩu phổ biến với nhiều email.
	// Cao hơn hẳn mức một người gõ nhầm, vì cả studio hay cả một trạm di động có thể
	// chung một địa chỉ.
	maxSignInFailuresClient = 60
	// Theo cặp địa chỉ + tài khoản. Thấp hơn nhiều trần theo tài khoản, nên một địa chỉ
	// không tự mình khoá được tài khoản của người khác.
	maxSignInFailuresPair = 10
	// Theo tài khoản, trên mọi địa chỉ: đổi IP liên tục cũng không dò tiếp được.
	maxSignInFailuresAccount = 50

	// Đăng ký tính cả lượt thành công: thứ cần chặn là tạo tài khoản hàng loạt và dò
	// email qua lỗi "đã được dùng".
	maxSignUpsClient = 30

	// maxTrackedKeys ~ vài chục MB ở mức tệ nhất.
	maxTrackedKeys = 100_000

	// KnownClientTTL là thời gian một địa chỉ từng đăng nhập thành công còn được miễn
	// trần theo tài khoản.
	KnownClientTTL = 90 * 24 * time.Hour
)

// ErrBusy: hàng đợi băm mật khẩu đã đầy. Người gọi thử lại sau vài giây được.
var ErrBusy = errors.New("máy chủ đang bận")

// RateLimitError mang thời gian phải đợi để trả Retry-After.
type RateLimitError struct {
	RetryAfter time.Duration
	// blocked là giới hạn đã chạm. Không lộ ra ngoài package.
	blocked limitKey
}

func (RateLimitError) Error() string { return "thử quá nhiều lần" }

type limitKey [sha256.Size]byte

type limit struct {
	key limitKey
	max int
	// window bằng 0 là attemptWindow.
	window time.Duration
}

type window struct {
	count int
	reset time.Time
}

// limiter đếm lượt trong cửa sổ CỐ ĐỊNH. Lượt bị từ chối không được đếm và không kéo dài
// cửa sổ, nên không ai bị khoá quá một cửa sổ vì một đợt thử đã dừng.
type limiter struct {
	now  func() time.Time
	size int

	mu        sync.Mutex
	windows   map[limitKey]window
	nextSweep time.Time
}

func newLimiter(now func() time.Time) *limiter {
	return &limiter{now: now, size: maxTrackedKeys, windows: map[limitKey]window{}}
}

// attempt là một lượt đã được tính.
type attempt struct {
	l     *limiter
	taken []takenKey
}

type takenKey struct {
	key   limitKey
	reset time.Time
}

// take tính một lượt vào MỌI giới hạn, hoặc không tính vào cái nào nếu một cái đã đầy.
// Tính trước khi kiểm tra mật khẩu, nếu không các request song song cùng lọt qua.
func (l *limiter) take(limits []limit) (attempt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	for _, lim := range limits {
		if w, ok := l.windows[lim.key]; ok && now.Before(w.reset) && w.count >= lim.max {
			return attempt{}, RateLimitError{RetryAfter: w.reset.Sub(now), blocked: lim.key}
		}
	}
	a := attempt{l: l}
	for _, lim := range limits {
		w, ok := l.windows[lim.key]
		if !ok {
			l.makeRoom(now)
		}
		if !ok || !now.Before(w.reset) {
			d := lim.window
			if d == 0 {
				d = attemptWindow
			}
			w = window{reset: now.Add(d)}
		}
		w.count++
		l.windows[lim.key] = w
		a.taken = append(a.taken, takenKey{lim.key, w.reset})
	}
	return a, nil
}

// makeRoom giữ bộ nhớ có trần. Đầy mà chưa có gì hết hạn thì bỏ một mục bất kỳ thay vì
// từ chối người mới: thứ tự duyệt map là ngẫu nhiên nên kẻ tấn công không chọn được mục
// bị bỏ, còn từ chối là để họ khoá cửa với tất cả mọi người.
func (l *limiter) makeRoom(now time.Time) {
	if len(l.windows) < l.size {
		return
	}
	if !now.Before(l.nextSweep) {
		l.nextSweep = now.Add(time.Minute)
		for k, w := range l.windows {
			if !now.Before(w.reset) {
				delete(l.windows, k)
			}
		}
	}
	for k := range l.windows {
		if len(l.windows) < l.size {
			return
		}
		delete(l.windows, k)
	}
}

func (l *limiter) forget(k limitKey) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.windows, k)
}

func (a attempt) refund() {
	a.l.mu.Lock()
	defer a.l.mu.Unlock()
	for _, t := range a.taken {
		w, ok := a.l.windows[t.key]
		// Cửa sổ đã sang vòng mới: lượt này không còn nằm trong đó.
		if !ok || !w.reset.Equal(t.reset) {
			continue
		}
		if w.count--; w.count <= 0 {
			delete(a.l.windows, t.key)
		} else {
			a.l.windows[t.key] = w
		}
	}
}

type signInKeySet struct{ client, pair, account limitKey }

func signInKeys(email, clientIP string) signInKeySet {
	ip := clientip.Bucket(clientIP)
	return signInKeySet{
		client:  keyOf("signin-client", ip),
		pair:    keyOf("signin-pair", ip, email),
		account: keyOf("signin-account", email),
	}
}

func signUpLimits(clientIP string) []limit {
	return []limit{{key: keyOf("signup-client", clientip.Bucket(clientIP)), max: maxSignUpsClient}}
}

// keyOf băm để khoá có độ dài cố định: email do người gọi gõ vào, dài tuỳ ý.
func keyOf(parts ...string) limitKey {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return limitKey(h.Sum(nil))
}

// admitSignIn quyết định có kiểm tra mật khẩu hay không.
//
// Khi tài khoản chạm trần chung, địa chỉ từng đăng nhập thành công vào tài khoản đó vẫn
// được thử, trong giới hạn của riêng nó. Không có ngoại lệ này thì một kẻ có nhiều địa
// chỉ IP giữ được chủ tài khoản ở ngoài cửa bao lâu tuỳ thích.
func (s *Service) admitSignIn(ctx context.Context, email, clientIP string) (attempt, error) {
	k := signInKeys(email, clientIP)
	return s.takeOrKnown(ctx, []limit{
		{key: k.client, max: maxSignInFailuresClient},
		{key: k.pair, max: maxSignInFailuresPair},
	}, limit{key: k.account, max: maxSignInFailuresAccount}, email, clientIP)
}

// takeOrKnown tính một lượt vào own và account. Chỉ riêng account đã đầy thì địa chỉ từng
// đăng nhập vào tài khoản vẫn được đi tiếp, trong giới hạn own.
func (s *Service) takeOrKnown(ctx context.Context, own []limit, account limit, email, clientIP string) (attempt, error) {
	a, err := s.limits.take(append(own[:len(own):len(own)], account))
	var re RateLimitError
	if !errors.As(err, &re) || re.blocked != account.key {
		return a, err
	}
	pair := signInKeys(email, clientIP).pair
	known, kerr := s.repo.ClientKnown(ctx, pair[:], s.now().Add(-KnownClientTTL))
	if kerr != nil || !known {
		return attempt{}, err
	}
	return s.limits.take(own)
}

// rememberClient bỏ qua lỗi: người dùng đã đăng nhập xong, mất dấu vết này chỉ khiến họ
// không được miễn trần theo tài khoản ở lần sau.
func (s *Service) rememberClient(ctx context.Context, email, clientIP string) {
	k := signInKeys(email, clientIP)
	_ = s.repo.RememberClient(ctx, k.pair[:], s.now())
}

// hashGate giới hạn số phép bcrypt chạy cùng lúc.
//
// Mỗi phép chiếm trọn một nhân khoảng 250ms. Không có trần thì vài trăm request đăng
// nhập là đủ để mọi API khác đứng hình.
type hashGate struct {
	// queue gồm cả phép đang chạy lẫn đang đợi; slots chỉ gồm phép đang chạy.
	queue, slots chan struct{}
	wait         time.Duration
	cost         int

	compareFn  func(hash, password []byte) error
	generateFn func(password []byte, cost int) ([]byte, error)
}

const (
	hashWait = 5 * time.Second
	// Mỗi suất băm được chừng 20 mật khẩu trong hashWait; xếp thêm chỉ để rồi hết giờ.
	hashQueuePerSlot = 20
)

func newHashGate() *hashGate {
	// Một nửa số nhân, để phần còn lại phục vụ các request khác.
	return newHashGateSize(max(1, runtime.GOMAXPROCS(0)/2))
}

func newHashGateSize(slots int) *hashGate {
	return &hashGate{
		queue:      make(chan struct{}, slots*hashQueuePerSlot),
		slots:      make(chan struct{}, slots),
		wait:       hashWait,
		cost:       bcryptCost,
		compareFn:  bcrypt.CompareHashAndPassword,
		generateFn: bcrypt.GenerateFromPassword,
	}
}

func (g *hashGate) run(ctx context.Context, f func()) error {
	select {
	case g.queue <- struct{}{}:
		defer func() { <-g.queue }()
	default:
		return ErrBusy
	}
	t := time.NewTimer(g.wait)
	defer t.Stop()
	select {
	case g.slots <- struct{}{}:
		defer func() { <-g.slots }()
	case <-t.C:
		return ErrBusy
	case <-ctx.Done():
		return ErrBusy
	}
	f()
	return nil
}

func (g *hashGate) compare(ctx context.Context, hash []byte, password string) (bool, error) {
	var match bool
	err := g.run(ctx, func() { match = g.compareFn(hash, []byte(password)) == nil })
	return match, err
}

func (g *hashGate) generate(ctx context.Context, password string) (hash []byte, err error) {
	if gerr := g.run(ctx, func() { hash, err = g.generateFn([]byte(password), g.cost) }); gerr != nil {
		return nil, gerr
	}
	return hash, err
}
