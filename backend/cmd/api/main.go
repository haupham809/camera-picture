// Command api là backend của app.
//
// Phạm vi (xem docs/adr/0001-capture-strategy.md): backend KHÔNG làm capture.
// Capture chạy trên điện thoại qua CascableCore. Backend giữ tài khoản, đồng bộ,
// render RAW khi xuất, điều phối AI, phân phối preset, và lưu trữ dài hạn.
package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/account"
	"github.com/hauph/camera/backend/internal/albumlayout"
	"github.com/hauph/camera/backend/internal/api"
	"github.com/hauph/camera/backend/internal/audit"
	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/billing"
	"github.com/hauph/camera/backend/internal/billing/appstore"
	"github.com/hauph/camera/backend/internal/booking"
	"github.com/hauph/camera/backend/internal/culling"
	cullingpg "github.com/hauph/camera/backend/internal/culling/pgrepo"
	"github.com/hauph/camera/backend/internal/delivery"
	"github.com/hauph/camera/backend/internal/envfile"
	"github.com/hauph/camera/backend/internal/events"
	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/gallery"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/legal"
	"github.com/hauph/camera/backend/internal/mail"
	"github.com/hauph/camera/backend/internal/migrate"
	"github.com/hauph/camera/backend/internal/notify"
	"github.com/hauph/camera/backend/internal/observe"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/provenance"
	"github.com/hauph/camera/backend/internal/recipe"
	"github.com/hauph/camera/backend/internal/reports"
	"github.com/hauph/camera/backend/internal/secrets"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/storage/gdrive"
	"github.com/hauph/camera/backend/internal/storage/miniostore"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/store/memory"
	"github.com/hauph/camera/backend/internal/store/pg"
)

// version do Dockerfile gắn lúc build, để biết chắc bản nào đang chạy.
var version = "dev"

func main() {
	// Nạp .env nếu có. Biến môi trường đã đặt sẵn LUÔN thắng file, nên trên
	// production và CI cấu hình thật không bao giờ bị một file lỡ tay commit đè lên.
	envErr := envfile.Load()

	mode, err := appEnv(os.Getenv)
	var logs slog.Handler = slog.NewTextHandler(os.Stdout, nil)
	if mode == envProduction {
		logs = slog.NewJSONHandler(os.Stdout, nil)
	}
	log := slog.New(logs)
	if envErr != nil {
		log.Warn("không đọc được .env", "err", envErr)
	}
	if err == nil && mode == envProduction {
		err = checkProduction(os.Getenv)
	}
	if err != nil {
		log.Error("cấu hình không dùng được, từ chối khởi động", "err", err)
		os.Exit(1)
	}

	if err := run(log); err != nil {
		log.Error("khởi động thất bại", "err", err)
		os.Exit(1)
	}
}

// Tổng hai hạn này phải nhỏ hơn stop_grace_period trong deploy/compose.yml, nếu không
// Docker giết tiến trình giữa lúc đang dọn.
const (
	// httpDrain là thời gian cho request đang chạy kết thúc. ZIP dài hơn sẽ bị cắt.
	httpDrain = 20 * time.Second
	// workerDrain là thời gian cho worker trả việc đang dở về hàng đợi.
	workerDrain = 10 * time.Second
)

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Info("khởi động", "version", version)
	metrics := observe.NewMetrics()
	metrics.Collect(func(_ context.Context, w *observe.Writer) {
		w.Family("hfoto_build_info", "gauge", "Phiên bản đang chạy.")
		w.Sample("hfoto_build_info", 1, "version", version)
	})
	a, err := wire(ctx, log, metrics)
	defer a.cleanup()
	if err != nil {
		return err
	}

	addr := env("API_ADDR", ":8080")
	srv := &http.Server{
		Addr:              addr,
		Handler:           observe.HTTP(a.handler, metrics, log),
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
		ReadHeaderTimeout: 10 * time.Second,
		// Thiếu các trần này thì mỗi client gửi hoặc nhận nhỏ giọt giữ một kết nối vô
		// thời hạn. Đặt rộng cho mạng di động chậm; file RAW đi thẳng lên nơi lưu trữ,
		// không qua đây, nên lớn nhất chỉ là JSON 8MB và ảnh album.
		ReadTimeout:  5 * time.Minute,
		WriteTimeout: 5 * time.Minute,
		IdleTimeout:  2 * time.Minute,
	}

	errCh := make(chan error, 2)
	if maddr := env("METRICS_ADDR", ""); maddr != "" {
		mux := http.NewServeMux()
		mux.Handle("GET /metrics", metrics)
		ms := &http.Server{Addr: maddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second}
		go func() {
			log.Info("số đo đang lắng nghe", "addr", maddr)
			if err := ms.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("cổng số đo: %w", err)
			}
		}()
		// Đóng sau cùng để còn xem được số đo trong lúc server đang tắt.
		defer ms.Close()
	}
	go func() {
		log.Info("api đang lắng nghe", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	// Từ đây tín hiệu thứ hai giết hẳn tiến trình, để người vận hành không phải chờ.
	stop()

	// Thứ tự: thôi nhận khách mới, cắt SSE (hub đóng theo ctx, nếu không Shutdown đợi
	// chúng tới hết hạn), chờ request đang chạy, chờ worker, rồi mới đóng pool. Worker
	// thôi nhận việc ngay từ lúc có tín hiệu nên hai lượt chờ chồng lên nhau.
	log.Info("đang tắt")
	a.ready.Drain()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), httpDrain)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Warn("hết giờ chờ, cắt các request còn lại", "err", err)
		_ = srv.Close()
	}
	a.cleanup()
	log.Info("đã dừng")
	return nil
}

type app struct {
	handler http.Handler
	ready   *observe.Readiness
	// cleanup luôn gọi được, kể cả khi wire trả lỗi, và gọi hai lần là vô hại.
	cleanup func()
}

// wire dựng toàn bộ phụ thuộc từ biến môi trường.
//
// Nguyên tắc xuyên suốt: THIẾU CẤU HÌNH THÌ TẮT TÍNH NĂNG VÀ CẢNH BÁO RÕ, không
// sập lúc khởi động và cũng không im lặng. Endpoint của tính năng bị tắt trả 501
// kèm mã not_configured, nên client ẩn nút thay vì hiện lỗi.
//
// Ngoại lệ là những cấu hình mà chạy tiếp NGUY HIỂM hơn dừng lại — ví dụ bật
// Drive mà không có khoá mã hoá, vì khi đó refresh token sẽ nằm dạng thô.
func wire(ctx context.Context, log *slog.Logger, metrics *observe.Metrics) (app, error) {
	var cleanups []func()
	a := app{cleanup: sync.OnceFunc(func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	})}

	var (
		pool         *pgxpool.Pool
		managed      *miniostore.Store
		mainStore    store.Store
		authRepo     auth.Repo
		billRepo     billing.Repo
		storeRepo    *pg.StorageRepo
		presetRepo   preset.Repo
		recipeRepo   recipe.Repo
		deliveryRepo delivery.Repo
		accountRepo  account.Repo
		accountData  account.Exporter
		memSelection *storage.MemSelection
		auditRepo    audit.Repo
		hub          = events.NewHub()
		workers      []func(context.Context)
		checks       []observe.Check
	)

	// Đọc khoá mã hoá trước, vì quyết định có bật Drive hay không phụ thuộc nó.
	var cipher *secrets.Cipher
	var traceKey []byte
	receiptKey, receiptOldKeys, err := loadReceiptKeys()
	if err != nil {
		return a, err
	}
	// Webhook cổng thanh toán tuỳ chọn: thiếu khoá thì tắt rõ ràng (501), không nhận bừa.
	var paymentWebhookKey []byte
	if raw := strings.TrimSpace(os.Getenv("PAYMENT_WEBHOOK_KEY")); raw != "" {
		if len(raw) < 16 {
			return a, errors.New("PAYMENT_WEBHOOK_KEY phải dài ít nhất 16 ký tự")
		}
		paymentWebhookKey = []byte(raw)
	} else {
		log.Warn("thiếu PAYMENT_WEBHOOK_KEY — webhook cổng thanh toán bị tắt")
	}
	if raw := os.Getenv("STORAGE_SECRET_KEY"); raw != "" {
		c, err := secrets.FromEnv("STORAGE_SECRET_KEY")
		if err != nil {
			return a, err
		}
		cipher = c
		// Dùng chung khoá với mã hoá lưu trữ, tách miền bằng nhãn trong trace.Derive:
		// không cần thêm biến môi trường phải cấu hình, nhưng xoay khoá này sẽ làm
		// ảnh cũ không còn đối chiếu được.
		if k, err := base64.StdEncoding.DecodeString(raw); err != nil || len(k) < 16 {
			return a, errors.New("STORAGE_SECRET_KEY không dùng được cho dấu chìm truy vết")
		} else {
			traceKey = k
		}
	}

	// Chữ ký nguồn gốc ảnh xuất dùng khoá riêng, không tái sử dụng khoá mã hoá:
	// lộ nó chỉ ảnh hưởng chữ ký, và tắt nó không làm hỏng Drive/TOTP đã lưu.
	var provenanceKeyring *provenance.Keyring
	if raw := os.Getenv("PROVENANCE_KEY"); raw != "" {
		cur, err := provenance.ParseKey(raw)
		if err != nil {
			return a, fmt.Errorf("PROVENANCE_KEY: %w", err)
		}
		prev, err := provenance.ParseKeyList(os.Getenv("PROVENANCE_KEY_PREVIOUS"))
		if err != nil {
			return a, fmt.Errorf("PROVENANCE_KEY_PREVIOUS: %w", err)
		}
		provenanceKeyring, err = provenance.NewKeyring(cur, prev...)
		if err != nil {
			return a, fmt.Errorf("PROVENANCE_KEY: %w", err)
		}
		log.Info("chữ ký nguồn gốc ảnh xuất sẵn sàng", "keyId", provenanceKeyring.KeyID())
	} else {
		log.Warn("thiếu PROVENANCE_KEY — chữ ký nguồn gốc ảnh xuất và endpoint xác minh bị tắt")
	}

	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		p, err := pgxpool.New(ctx, dsn)
		if err != nil {
			return a, err
		}
		pool = p
		cleanups = append(cleanups, pool.Close)
		if err := pool.Ping(ctx); err != nil {
			return a, err
		}

		// Chạy migration lúc khởi động. Advisory lock trong migrate.Run xử lý
		// trường hợp nhiều bản sao cùng khởi động khi rolling deploy.
		if err := migrate.Run(ctx, pool); err != nil {
			return a, err
		}
		checks = append(checks, observe.Check{Name: "postgres", Run: pool.Ping})
		metrics.Collect(poolMetrics(pool))
		metrics.Collect(queueMetrics(pool))
		applied, _ := migrate.Applied(ctx, pool)
		log.Info("cơ sở dữ liệu sẵn sàng", "migrations", len(applied))

		mainStore = pg.NewStore(pool, time.Now)
		// Không có STORAGE_SECRET_KEY thì bí mật TOTP không mã hoá được: các endpoint
		// TOTP trả 501 chứ không ghi dạng thô.
		pgAuth := pg.NewAuthRepo(pool, time.Now).WithCipher(cipher)
		authRepo = pgAuth
		workers = append(workers, func(ctx context.Context) { purgeAuth(ctx, pgAuth, log) })
		billRepo = pg.NewBillingRepo(pool, time.Now)
		presetRepo = pg.NewPresetRepo(pool)
		recipeRepo = pg.NewRecipeRepo(pool)
		deliveryRepo = pg.NewDeliveryRepo(pool)
		auditRepo = pg.NewAuditRepo(pool)
		storeRepo = pg.NewStorageRepo(pool, cipher, time.Now)
		accounts := pg.NewAccountRepo(pool, time.Now)
		accountRepo, accountData = accounts, accounts
	} else {
		// Cảnh báo phải rất rõ: chạy như thế này thì mọi dữ liệu mất khi tắt
		// tiến trình, và không ai muốn phát hiện điều đó sau một buổi chụp thật.
		log.Warn("KHÔNG có DATABASE_URL — dùng store trong bộ nhớ, DỮ LIỆU SẼ MẤT KHI TẮT")
		mem := memory.New(ids.New, time.Now)
		mem.OnRevision(func(sessionID string, revision int64) {
			hub.Publish(events.Event{Kind: events.KindRevision, SessionID: sessionID, Revision: revision})
		})
		mainStore = mem
		users, bills := memrepo.New(time.Now), billing.NewMemRepo()
		presets, profiles := preset.NewMemRepo(), delivery.NewMemRepo()
		recipes := recipe.NewMemRepo()
		auditMem := audit.NewMemRepo()
		memSelection = storage.NewMemSelection()
		authRepo, billRepo, presetRepo, deliveryRepo, auditRepo = users, bills, presets, profiles, auditMem
		recipeRepo = recipes
		accountRepo = account.NewMemRepo(users.DeleteUser, mem.DeleteUser, bills.DeleteUser,
			presets.DeleteUser, profiles.DeleteUser, recipes.DeleteUser, memSelection.DeleteUser, auditMem.DeleteUser)
	}

	// --- xác thực ---
	verifiers := map[auth.Provider]*auth.Verifier{}
	if v := splitEnv("GOOGLE_CLIENT_IDS"); len(v) > 0 {
		verifiers[auth.ProviderGoogle] = auth.NewGoogleVerifier(v, nil)
	} else {
		log.Warn("thiếu GOOGLE_CLIENT_IDS — đăng nhập Google bị tắt")
	}
	if v := splitEnv("APPLE_CLIENT_IDS"); len(v) > 0 {
		verifiers[auth.ProviderApple] = auth.NewAppleVerifier(v, nil)
	} else {
		// Nhắc lại ràng buộc App Store: có đăng nhập Google thì Sign in with
		// Apple là bắt buộc, không phải tuỳ chọn. Xem ADR 0002.
		log.Warn("thiếu APPLE_CLIENT_IDS — đăng nhập Apple bị tắt; " +
			"App Store guideline 4.8 bắt buộc có Apple nếu đã có Google")
	}
	authSvc := auth.NewService(authRepo, verifiers, time.Now)

	// --- gửi email ---
	var notifier *notify.Notifier
	mailCfg, ok, err := mail.ConfigFromEnv(os.Getenv)
	if err != nil {
		return app{}, err
	}
	if ok {
		client, err := mail.New(mailCfg)
		if err != nil {
			return app{}, err
		}
		if !client.Encrypted() {
			log.Warn("SMTP_TLS=none với máy chủ khác máy này — mã đặt lại mật khẩu đi qua mạng dạng thô")
		}
		queue := mail.NewQueue(client, log)
		// cleanup chạy sau khi HTTP đã dừng và trước khi pool đóng, nên không còn ai xếp
		// thêm thư, và thư đang chờ vẫn ghi được mã.
		cleanups = append(cleanups, func() {
			ctx, cancel := context.WithTimeout(context.Background(), mailDrain)
			defer cancel()
			if err := queue.Shutdown(ctx); err != nil {
				log.Warn("tắt khi còn thư chưa gửi", "err", err)
			}
		})
		authSvc.SetMailer(queue)
		if notify.EmailsEnabled(os.Getenv("NOTIFY_EMAILS")) {
			notifier = notify.New(queue)
			log.Info("gửi email sẵn sàng", "host", mailCfg.Host, "notifications", true)
		} else {
			log.Info("gửi email sẵn sàng", "host", mailCfg.Host, "notifications", false)
		}
	} else {
		log.Warn("thiếu SMTP_HOST — quên mật khẩu, xác minh email và thông báo đơn/đặt lịch bị tắt")
	}

	// --- thanh toán ---
	//
	// Mặc định là TỪ CHỐI mọi hoá đơn chứ không phải chấp nhận mọi hoá đơn. Một
	// bản chấp nhận tất cả sẽ cho bất kỳ ai tự cấp dung lượng không giới hạn, và
	// lỗi đó không có triệu chứng nào ngoài hoá đơn hạ tầng tăng vọt.
	var (
		receiptVerifier billing.ReceiptVerifier = rejectAllReceipts{}
		appleVerifier   *appstore.Verifier
	)
	if certFile := os.Getenv("APPLE_ROOT_CERT_FILE"); certFile != "" {
		bundleID := os.Getenv("APPLE_BUNDLE_ID")
		if bundleID == "" {
			return a, errors.New(
				"APPLE_ROOT_CERT_FILE được đặt nhưng thiếu APPLE_BUNDLE_ID — " +
					"không kiểm bundle id thì hoá đơn hợp lệ của app KHÁC cũng được chấp nhận")
		}
		pemBytes, err := os.ReadFile(certFile)
		if err != nil {
			return a, err
		}
		env := os.Getenv("APPLE_ENVIRONMENT")
		if env == "" {
			// Không mặc định về rỗng (chấp nhận cả hai): giao dịch Sandbox miễn
			// phí và ai có tài khoản nhà phát triển cũng tạo được.
			env = "Production"
		}
		v, err := appstore.New(appstore.Config{
			AppleRootCertsPEM: pemBytes,
			BundleID:          bundleID,
			Environment:       env,
			SandboxAccounts:   splitEnv("APPLE_SANDBOX_USER_IDS"),
			Now:               time.Now,
		})
		if err != nil {
			return a, err
		}
		appleVerifier = v
		receiptVerifier = appstore.NewReceiptVerifier(v)
		log.Info("xác minh hoá đơn App Store sẵn sàng", "bundleId", bundleID, "environment", env)
		if env == appstore.EnvironmentXcode {
			log.Warn("APPLE_ENVIRONMENT=Xcode — hoá đơn do Xcode tự ký được chấp nhận, KHÔNG dùng cho người dùng thật")
		}
	} else {
		log.Warn("thiếu APPLE_ROOT_CERT_FILE — mọi hoá đơn mua dung lượng đều bị từ chối")
	}

	billSvc := billing.NewService(billRepo, receiptVerifier, billing.DefaultCatalog(), time.Now)
	billSvc.SetAccountLookup(func(ctx context.Context, userID string) (bool, error) {
		_, err := authRepo.UserByID(ctx, userID)
		if errors.Is(err, auth.ErrUserNotFound) {
			return false, nil
		}
		return err == nil, err
	})

	// --- lưu trữ ---
	sd := api.StorageDeps{Billing: billSvc}
	if appleVerifier != nil {
		sd.AppleNotifications = appleVerifier
	}
	var providers []storage.Provider

	if ep := os.Getenv("MINIO_ENDPOINT"); ep != "" {
		if storeRepo == nil {
			return a, errors.New(
				"MINIO_ENDPOINT được đặt nhưng thiếu DATABASE_URL — " +
					"không theo dõi được dung lượng đã dùng thì hạn mức là vô nghĩa")
		}
		m, err := miniostore.New(miniostore.Config{
			Endpoint:  ep,
			AccessKey: os.Getenv("MINIO_ACCESS_KEY"),
			SecretKey: os.Getenv("MINIO_SECRET_KEY"),
			Bucket:    env("MINIO_BUCKET", "camera"),
			UseSSL:    os.Getenv("MINIO_USE_SSL") == "true",
			PublicURL: env("MINIO_PUBLIC_URL", ""),
			Region:    env("MINIO_REGION", ""),
		}, billSvc.QuotaBytes, mainStore)
		if err != nil {
			return a, err
		}
		if err := m.EnsureBucket(ctx); err != nil {
			return a, err
		}
		managed = m
		checks = append(checks, observe.Check{Name: "object_storage", Run: m.Ping})
		providers = append(providers, m)
		log.Info("provider managed sẵn sàng", "endpoint", ep, "publicOrigin", m.PublicOrigin())
	} else {
		log.Warn("thiếu MINIO_ENDPOINT — lưu trữ do máy chủ quản lý bị tắt")
	}

	if id := os.Getenv("GOOGLE_DRIVE_CLIENT_ID"); id != "" {
		switch {
		case cipher == nil:
			// Dừng hẳn chứ không tắt tính năng: chạy tiếp nghĩa là refresh token
			// nằm dạng thô trong cơ sở dữ liệu, và token đó cho quyền đọc ghi
			// Drive của người dùng gần như vô thời hạn.
			return a, errors.New(
				"GOOGLE_DRIVE_CLIENT_ID được đặt nhưng thiếu STORAGE_SECRET_KEY — " +
					"từ chối chạy vì refresh token sẽ không được mã hoá")
		case storeRepo == nil:
			return a, errors.New(
				"GOOGLE_DRIVE_CLIENT_ID được đặt nhưng thiếu DATABASE_URL — " +
					"không có chỗ lưu refresh token bền vững")
		}
		d := gdrive.New(gdrive.Config{
			ClientID:     id,
			ClientSecret: os.Getenv("GOOGLE_DRIVE_CLIENT_SECRET"),
			RedirectURI:  os.Getenv("GOOGLE_DRIVE_REDIRECT_URI"),
			FolderName:   env("GOOGLE_DRIVE_FOLDER", "hfoto"),
		}, storeRepo, nil)
		providers = append(providers, d)
		sd.Drive = d
		sd.StateCipher = cipher
		log.Info("provider Google Drive sẵn sàng", "scope", gdrive.ScopeDriveFile)
	} else {
		log.Warn("thiếu GOOGLE_DRIVE_CLIENT_ID — liên kết Drive bị tắt")
	}

	sd.Registry = storage.NewRegistry(providers...)
	if storeRepo != nil {
		sd.Selection = storeRepo
	} else {
		sd.Selection = memSelection
	}

	srv := api.New(mainStore, authSvc, sd, log)
	srv.SetNotifier(notifier)
	srv.SetPublicBaseURL(env("PUBLIC_BASE_URL", ""))
	srv.SetPresets(presetRepo)
	srv.SetExportRecipes(recipeRepo)
	srv.SetDeliveryProfiles(deliveryRepo)
	srv.SetProvenance(provenanceKeyring)
	srv.SetAccounts(accountRepo, accountData)
	srv.SetAudit(audit.NewService(auditRepo, log))
	srv.SetEvents(hub)
	legalPages, err := legalFromEnv(log)
	if err != nil {
		return a, err
	}
	srv.SetLegal(legalPages)
	// ctx bị huỷ ngay trước srv.Shutdown, vốn đợi mọi kết nối đang mở tự kết thúc.
	context.AfterFunc(ctx, hub.Close)

	var fromHeader func(*http.Request) string
	if h := env("CLIENT_IP_HEADER", ""); h != "" {
		fromHeader = func(r *http.Request) string { return clientIP(r, h) }
		srv.SetClientIP(fromHeader)
	} else if strings.HasPrefix(os.Getenv("PUBLIC_BASE_URL"), "https://") {
		// Server này không tự làm TLS, nên có https nghĩa là có proxy đứng trước.
		log.Warn("thiếu CLIENT_IP_HEADER trong khi PUBLIC_BASE_URL là https — mọi người dùng " +
			"bị tính chung một địa chỉ, và một người gõ sai mật khẩu nhiều lần sẽ chặn đăng nhập của tất cả")
	}

	if _, err := sd.Registry.Get(storage.ProviderManaged); err == nil {
		workers = append(workers, func(ctx context.Context) { sweepObjects(ctx, mainStore, sd.Registry, log) })
	}

	if pool != nil {
		workers = append(workers, func(ctx context.Context) {
			events.Listen(ctx, pool.Config().ConnConfig, hub, log)
		})
	}

	// --- gợi ý chọn ảnh ---
	if pool != nil {
		// Truyền nil trần khi không có MinIO. Con trỏ *miniostore.Store rỗng nhét vào
		// interface sẽ KHÁC nil và làm sập worker ở lần đọc đầu tiên.
		var objects culling.Objects
		var cfg culling.Config
		if managed != nil {
			files := srv.Files(managed)
			objects, cfg.Ref = files, files.Ref
		}
		svc := culling.NewService(cullingpg.New(pool), cullingpg.NewSource(pool), objects, log, cfg)
		srv.SetCulling(svc)
		if managed != nil {
			workers = append(workers, svc.Run)
		}
	}

	// --- xuất ảnh ---
	if managed != nil {
		// Công thức xuất đóng logo đọc logo studio hiện tại của tài khoản, cùng bảng
		// user_watermark_logos với album cho khách.
		srv.SetWatermarkLogos(gallery.NewPGRepo(pool))
		workers = append(workers, srv.SetExport(export.NewPGRepo(pool), managed).Run)
		srv.SetContactSheet(managed)
		workers = append(workers, srv.SetAlbumLayout(albumlayout.NewPGRepo(pool), managed).Run)
	} else {
		log.Warn("không có lưu trữ do máy chủ quản lý — xuất ảnh, gợi ý chọn ảnh, album cho khách, bảng ghép ảnh và dàn trang album bị tắt")
	}

	// --- album cho khách ---
	if base := env("PUBLIC_BASE_URL", ""); base != "" && managed != nil {
		if len(traceKey) == 0 {
			log.Warn("thiếu STORAGE_SECRET_KEY — dấu chìm truy vết ảnh album bị tắt")
		}
		if len(receiptKey) == 0 {
			log.Warn("thiếu RECEIPT_KEY — biên nhận giao ảnh bị tắt")
		}
		d := gallery.Deps{
			Repo:           gallery.NewPGRepo(pool),
			PublicBaseURL:  base,
			ImageOrigins:   []string{managed.PublicOrigin()},
			TraceKey:       traceKey,
			ReceiptKey:     receiptKey,
			ReceiptOldKeys: receiptOldKeys,
			WebhookKey:     paymentWebhookKey,
			Now:            time.Now,
			ClientIP:       fromHeader,
		}
		if err := srv.SetGallery(d, managed); err != nil {
			return a, err
		}
	} else if base == "" {
		log.Warn("thiếu PUBLIC_BASE_URL — chia sẻ album cho khách bị tắt")
	}

	// --- đặt lịch chụp có cọc (không cần MinIO, chỉ cần Postgres + địa chỉ công khai) ---
	if base := env("PUBLIC_BASE_URL", ""); base != "" && pool != nil {
		if err := srv.SetBooking(booking.Deps{
			Repo:          booking.NewPGRepo(pool),
			PublicBaseURL: base,
			Now:           time.Now,
			ClientIP:      fromHeader,
		}); err != nil {
			return a, err
		}
	}

	// --- báo cáo doanh thu & kinh doanh (chỉ cần Postgres; số liệu từ đơn ảnh,
	// đối soát và đặt lịch) ---
	if pool != nil {
		if err := srv.SetReports(reports.NewPGRepo(pool)); err != nil {
			return a, err
		}
	}

	// Khởi động worker SAU CÙNG, khi không còn đường nào trả lỗi. cleanup chạy ngược thứ
	// tự nên worker dừng hẳn rồi pool mới đóng; đảo lại thì việc đang dở không trả được
	// về hàng đợi.
	if len(workers) > 0 {
		wctx, cancel := context.WithCancel(ctx)
		var wg sync.WaitGroup
		for _, run := range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				run(wctx)
			}()
		}
		cleanups = append(cleanups, func() {
			cancel()
			done := make(chan struct{})
			go func() { wg.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(workerDrain):
				// Việc dở sẽ được giành lại sau khi hết hạn giữ, nên bỏ đi là an toàn.
				log.Warn("worker không dừng kịp, bỏ qua")
			}
		})
	}

	origins := splitEnv("CORS_ORIGINS")
	if slices.Contains(origins, "*") {
		log.Warn("CORS_ORIGINS không hỗ trợ \"*\" — hãy liệt kê từng origin")
	}
	a.ready = observe.NewReadiness(log, checks...)
	srv.SetReady(a.ready)
	a.handler = api.CORS(origins, srv.Routes())
	return a, nil
}

func legalFromEnv(log *slog.Logger) (*legal.Handler, error) {
	cfg := legal.Config{
		CompanyName:    env("LEGAL_COMPANY_NAME", ""),
		CompanyAddress: env("LEGAL_COMPANY_ADDRESS", ""),
		SupportEmail:   env("LEGAL_SUPPORT_EMAIL", ""),
		DataLocation:   env("LEGAL_DATA_LOCATION", ""),
	}
	if missing := cfg.Missing(); len(missing) > 0 {
		log.Warn("trang pháp lý còn chỗ trống, chưa đưa cho người dùng được", "missing", strings.Join(missing, ", "))
	}
	return legal.New(cfg)
}

// clientIP đọc địa chỉ người xem từ header do reverse proxy ghi.
//
// Lấy phần tử CUỐI: với X-Forwarded-For, proxy của ta nối thêm vào sau, còn mọi thứ
// đứng trước là do người gọi tự khai và đổi được mỗi lần thử mật khẩu.
func clientIP(r *http.Request, header string) string {
	parts := strings.Split(strings.Join(r.Header.Values(header), ","), ",")
	if ip := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(ip) != nil {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// mailDrain là thời gian chờ gửi nốt thư khi tắt server.
const mailDrain = 8 * time.Second

// Dọn object mỗi 10 phút. Trễ không gây hại: dung lượng đã được trả lại cho người
// dùng ngay lúc xoá ảnh, phần này chỉ đòi lại đĩa của ta.
const (
	sweepEvery = 10 * time.Minute
	sweepBatch = 500
)

// sweepObjects xoá các object không còn ai dùng: upload bỏ dở, file đã bị thay, file
// của ảnh đã xoá. An toàn khi nhiều bản sao server cùng chạy — xem PurgeObjects.
func sweepObjects(ctx context.Context, s store.Store, reg *storage.Registry, log *slog.Logger) {
	t := time.NewTicker(sweepEvery)
	defer t.Stop()
	for {
		n, err := s.PurgeObjects(ctx, sweepBatch,
			func(ctx context.Context, id storage.ProviderID, userID, key string) error {
				p, err := reg.Get(id)
				if err != nil {
					return err
				}
				return p.Delete(ctx, userID, key)
			})
		if err != nil && ctx.Err() == nil {
			log.Error("dọn object", "err", err)
		}
		if n > 0 {
			log.Info("đã dọn object không còn dùng", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// purgeAuth dọn phiên hết hạn và địa chỉ quen đã cũ. Authenticate chỉ xoá phiên hết hạn
// mà nó GẶP, còn phiên của người không quay lại thì nằm đó mãi.
func purgeAuth(ctx context.Context, repo *pg.AuthRepo, log *slog.Logger) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		_, err := repo.PurgeExpiredSessions(ctx)
		if err == nil {
			_, err = repo.PurgeKnownClients(ctx, time.Now().Add(-auth.KnownClientTTL))
		}
		if err == nil {
			_, err = repo.PurgeTOTPChallenges(ctx, time.Now())
		}
		if err == nil {
			_, err = repo.PurgeEmailCodes(ctx, time.Now())
		}
		if err != nil && ctx.Err() == nil {
			log.Error("dọn phiên đăng nhập", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// rejectAllReceipts là ReceiptVerifier tạm thời cho tới khi nối App Store Server
// API và Google Play Developer API. Xem chú thích tại chỗ dùng.
type rejectAllReceipts struct{}

func (rejectAllReceipts) Verify(context.Context, billing.Platform, string) (billing.Purchase, error) {
	return billing.Purchase{}, errors.New("chưa cấu hình xác minh hoá đơn với store")
}

func env(name, def string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return def
}

// splitEnv đọc danh sách phân tách bằng dấu phẩy. Nhiều client id vì iOS, Android
// và web thường được cấp riêng.
func splitEnv(name string) []string {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// loadReceiptKeys đọc khoá ký HMAC biên nhận giao ảnh. RECEIPT_KEY (hoặc
// PROVENANCE_KEY nếu để trống) là khoá hiện hành; RECEIPT_KEY_PREVIOUS là danh sách khoá
// cũ phân tách bằng dấu phẩy, chỉ dùng để kiểm biên nhận đã ký trước khi xoay khoá.
// Thiếu khoá thì tính năng tắt rõ ràng, không bao giờ ký bằng khoá bịa.
func loadReceiptKeys() (key []byte, old [][]byte, err error) {
	raw := strings.TrimSpace(os.Getenv("RECEIPT_KEY"))
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv("PROVENANCE_KEY"))
	}
	if raw != "" {
		if key, err = decodeReceiptKey(raw); err != nil {
			return nil, nil, fmt.Errorf("RECEIPT_KEY: %w", err)
		}
	}
	for _, part := range strings.Split(os.Getenv("RECEIPT_KEY_PREVIOUS"), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, err := decodeReceiptKey(part)
		if err != nil {
			return nil, nil, fmt.Errorf("RECEIPT_KEY_PREVIOUS: %w", err)
		}
		old = append(old, k)
	}
	return key, old, nil
}

func decodeReceiptKey(raw string) ([]byte, error) {
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil || len(k) != 32 {
		return nil, errors.New("phải là base64 của đúng 32 byte")
	}
	return k, nil
}
