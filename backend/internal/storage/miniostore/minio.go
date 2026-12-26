// Package miniostore là provider `managed` — lưu trên hạ tầng của ta, dùng MinIO
// (hoặc bất kỳ dịch vụ tương thích S3 nào).
//
// Đây là provider duy nhất mà ta cưỡng chế được hạn mức, và cũng là provider duy
// nhất khiến việc bán dung lượng trở thành dịch vụ số chịu hoa hồng Apple. Xem
// docs/adr/0002-auth-and-storage.md.
package miniostore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/hauph/camera/backend/internal/storage"
)

const (
	// uploadTTL phải ngắn hơn store.ObjectGCDelay. Giữ ngắn: URL upload bị lộ ra log hay ảnh chụp màn hình vẫn là quyền
	// ghi vào không gian của người dùng. Đủ dài cho một file RAW 60MB qua mạng
	// chậm, không dài hơn.
	uploadTTL = 30 * time.Minute
	// downloadTTL dài hơn vì URL đọc thường được nhúng vào giao diện và người
	// dùng có thể lướt lại sau một lúc.
	downloadTTL = 2 * time.Hour
)

var ErrUnsafeKey = errors.New("khoá đối tượng không hợp lệ")

// QuotaFunc trả hạn mức hiện tại của người dùng. Thường là billing.Service.QuotaBytes.
type QuotaFunc func(ctx context.Context, userID string) (int64, error)

// UsageRepo cho biết dung lượng đã dùng. Chỉ đọc: cộng trừ thuộc về store.Store, nơi
// nó nằm cùng giao dịch với bản ghi asset.
//
// Cố ý KHÔNG tính bằng cách liệt kê toàn bộ object mỗi lần: một người dùng có
// hàng chục nghìn file, và liệt kê chúng chỉ để trả lời "còn bao nhiêu chỗ" là
// một truy vấn đắt chạy ở đường nóng.
type UsageRepo interface {
	Used(ctx context.Context, userID string) (int64, error)
}

type Store struct {
	client *minio.Client
	// signer chỉ ký URL cho client, không bao giờ gọi mạng. Host nằm trong chữ ký, nên
	// phải ký đúng địa chỉ mà điện thoại và trình duyệt của khách sẽ mở.
	signer *minio.Client
	origin string
	bucket string
	quota  QuotaFunc
	usage  UsageRepo
}

type Config struct {
	Endpoint  string
	AccessKey string
	SecretKey string
	Bucket    string
	UseSSL    bool

	// PublicURL là gốc mà client mở được, ví dụ "https://files.example.com". Để trống thì
	// client dùng chung Endpoint với server.
	PublicURL string
	// Region chỉ dùng khi có PublicURL. Mặc định us-east-1, cũng là mặc định của MinIO.
	Region string
}

func New(cfg Config, quota QuotaFunc, usage UsageRepo) (*Store, error) {
	c, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: cfg.UseSSL,
	})
	if err != nil {
		return nil, fmt.Errorf("kết nối MinIO: %w", err)
	}
	s := &Store{client: c, signer: c, origin: c.EndpointURL().String(), bucket: cfg.Bucket, quota: quota, usage: usage}
	if cfg.PublicURL != "" {
		if s.signer, err = newSigner(cfg); err != nil {
			return nil, err
		}
		s.origin = s.signer.EndpointURL().String()
	}
	return s, nil
}

func newSigner(cfg Config) (*minio.Client, error) {
	u, err := url.Parse(strings.TrimRight(cfg.PublicURL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("MINIO_PUBLIC_URL phải có dạng https://ten-mien[:cổng], không kèm đường dẫn")
	}
	region := cfg.Region
	if region == "" {
		// Phải có sẵn vùng: thiếu nó thư viện sẽ hỏi chính địa chỉ công khai, mà từ bên
		// trong mạng server có khi không gọi vòng ra ngoài được.
		region = "us-east-1"
	}
	c, err := minio.New(u.Host, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: u.Scheme == "https",
		Region: region,
	})
	if err != nil {
		return nil, fmt.Errorf("địa chỉ công khai của kho file: %w", err)
	}
	return c, nil
}

// PublicOrigin là origin của mọi URL cấp cho client, dùng để mở CSP của trang album.
func (s *Store) PublicOrigin() string { return s.origin }

// Ping kiểm tra kho file còn trả lời và bucket còn đó.
func (s *Store) Ping(ctx context.Context) error {
	ok, err := s.client.BucketExists(ctx, s.bucket)
	if err == nil && !ok {
		err = fmt.Errorf("không thấy bucket %q", s.bucket)
	}
	return err
}

// EnsureBucket tạo bucket nếu chưa có. Gọi lúc khởi động.
func (s *Store) EnsureBucket(ctx context.Context) error {
	ok, err := s.client.BucketExists(ctx, s.bucket)
	if err != nil {
		return fmt.Errorf("kiểm tra bucket: %w", err)
	}
	if !ok {
		if err := s.client.MakeBucket(ctx, s.bucket, minio.MakeBucketOptions{}); err != nil {
			return fmt.Errorf("tạo bucket: %w", err)
		}
	}
	return nil
}

func (s *Store) ID() storage.ProviderID { return storage.ProviderManaged }

func (s *Store) Capabilities() []storage.Capability {
	return []storage.Capability{
		storage.CapServerSideRender,
		storage.CapEnforcedQuota,
		storage.CapDurable,
	}
}

// objectKey đặt mọi file của một người dùng dưới tiền tố riêng.
//
// Đây là ranh giới cách ly giữa các người dùng ở tầng lưu trữ, và nó quan trọng
// vì presigned URL không kiểm tra gì ngoài chữ ký — một khi URL đã cấp, storage
// không hỏi lại người gọi là ai.
func objectKey(userID, key string) (string, error) {
	if userID == "" {
		return "", fmt.Errorf("%w: thiếu userID", ErrUnsafeKey)
	}

	key = strings.TrimSpace(key)

	// Kiểm tra ".." trên khoá GỐC, trước khi path.Clean chạm vào.
	//
	// Cách viết trực giác là clean trước rồi tìm ".." trong kết quả — nhưng
	// path.Clean("/../x") trả về "/x", tức là ".." đã bị triệt tiêu và phép kiểm
	// tra không bao giờ thấy gì. Ở đây điều đó không tạo lỗ hổng thoát namespace
	// vì tiền tố users/<id>/ vẫn được ghép vào, nhưng nó ÂM THẦM VIẾT LẠI khoá
	// của client: client xin ghi vào "../a/b.NEF" và nhận về "users/u1/a/b.NEF",
	// rồi sau đó không tìm lại được file của chính mình.
	//
	// Khoá chứa ".." nghĩa là có lỗi ở phía client hoặc có người đang thử thoát
	// thư mục. Cả hai đều phải dừng lại và báo, không phải im lặng sửa hộ.
	for _, seg := range strings.Split(key, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: chứa \"..\": %q", ErrUnsafeKey, key)
		}
	}

	cleaned := path.Clean("/" + key)
	if cleaned == "/" {
		return "", fmt.Errorf("%w: khoá rỗng", ErrUnsafeKey)
	}
	return storage.UserPrefix(userID) + cleaned[1:], nil
}

// Upload cấp URL presigned để client tự tải lên.
//
// Presigned PUT thông thường KHÔNG ràng buộc kích thước: client khai 1MB rồi tải
// lên 10GB thì S3 vẫn nhận. Nên Content-Length được đưa vào chữ ký — gửi số byte
// khác với đã khai thì storage từ chối ngay. Hệ quả: client phải khai ĐÚNG kích
// thước file, và không cần tự đặt header này (mọi HTTP client đều tự đặt).
//
// Đó là lớp thứ nhất. Con số ghi vào hạn mức vẫn lấy từ Confirm.
func (s *Store) Upload(ctx context.Context, userID string, spec storage.UploadSpec) (storage.Target, error) {
	obj, err := objectKey(userID, spec.Key)
	if err != nil {
		return storage.Target{}, err
	}
	if spec.Size <= 0 {
		return storage.Target{}, fmt.Errorf("kích thước upload phải dương, nhận %d", spec.Size)
	}

	u, err := s.signer.PresignHeader(ctx, http.MethodPut, s.bucket, obj, uploadTTL, nil,
		http.Header{"Content-Length": {strconv.FormatInt(spec.Size, 10)}})
	if err != nil {
		return storage.Target{}, fmt.Errorf("tạo URL upload: %w", err)
	}

	return storage.Target{
		Provider:  storage.ProviderManaged,
		URL:       u.String(),
		Method:    http.MethodPut,
		Key:       obj,
		ExpiresAt: time.Now().Add(uploadTTL),
	}, nil
}

// Confirm trả kích thước THẬT của object đã tải lên.
//
// storageKey do client gửi, nên phải khớp CHÍNH XÁC khoá server tự dựng lại từ
// userID và key. Chỉ kiểm tra tiền tố của người dùng là chưa đủ: họ sẽ gắn được
// file của ảnh này vào ảnh khác, và xoá một ảnh làm hỏng ảnh kia.
func (s *Store) Confirm(ctx context.Context, userID, key, storageKey string) (int64, error) {
	obj, err := objectKey(userID, key)
	if err != nil {
		return 0, err
	}
	if storageKey != obj {
		return 0, storage.ErrKeyMismatch
	}

	info, err := s.client.StatObject(ctx, s.bucket, obj, minio.StatObjectOptions{})
	if err != nil {
		if minio.ToErrorResponse(err).StatusCode == http.StatusNotFound {
			return 0, storage.ErrObjectNotFound
		}
		return 0, fmt.Errorf("đọc thông tin đối tượng: %w", err)
	}
	return info.Size, nil
}

func (s *Store) Download(ctx context.Context, userID, key string) (storage.Target, error) {
	obj, err := objectKey(userID, strings.TrimPrefix(key, storage.UserPrefix(userID)))
	if err != nil {
		return storage.Target{}, err
	}
	u, err := s.signer.PresignedGetObject(ctx, s.bucket, obj, downloadTTL, url.Values{})
	if err != nil {
		return storage.Target{}, fmt.Errorf("tạo URL tải về: %w", err)
	}
	// Không cần header: quyền đã được ký thẳng vào URL.
	return storage.Target{
		Provider:  storage.ProviderManaged,
		URL:       u.String(),
		Method:    "GET",
		Key:       obj,
		ExpiresAt: time.Now().Add(downloadTTL),
	}, nil
}

// Delete xoá object. Object không tồn tại vẫn là thành công — đó là hành vi của S3,
// và lịch dọn dựa vào nó để chạy lại được.
func (s *Store) Delete(ctx context.Context, userID, key string) error {
	obj, err := objectKey(userID, strings.TrimPrefix(key, storage.UserPrefix(userID)))
	if err != nil {
		return err
	}
	if err := s.client.RemoveObject(ctx, s.bucket, obj, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("xoá đối tượng: %w", err)
	}
	return nil
}

func (s *Store) Usage(ctx context.Context, userID string) (storage.Usage, error) {
	used, err := s.usage.Used(ctx, userID)
	if err != nil {
		return storage.Usage{}, err
	}
	limit, err := s.quota(ctx, userID)
	if err != nil {
		return storage.Usage{}, err
	}
	return storage.Usage{
		Provider:   storage.ProviderManaged,
		UsedBytes:  used,
		LimitBytes: limit,
		Enforced:   true,
	}, nil
}

var _ storage.Provider = (*Store)(nil)

// Open và Put cho phép CHÍNH SERVER đọc ghi file: kết xuất bản giao khách và phân
// tích ảnh. Client không bao giờ đi đường này — file của họ lên thẳng nơi lưu trữ.

func (s *Store) Open(ctx context.Context, userID, storageKey string) (io.ReadCloser, error) {
	obj, err := objectKey(userID, strings.TrimPrefix(storageKey, storage.UserPrefix(userID)))
	if err != nil {
		return nil, err
	}
	o, err := s.client.GetObject(ctx, s.bucket, obj, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("mở đối tượng: %w", err)
	}
	// GetObject chưa gọi mạng. Hỏi ngay ở đây, nếu không "file không tồn tại" chỉ lộ ra
	// ở lần Read đầu tiên và trông giống một file JPEG hỏng.
	if _, err := o.Stat(); err != nil {
		_ = o.Close()
		if minio.ToErrorResponse(err).StatusCode == http.StatusNotFound {
			return nil, storage.ErrObjectNotFound
		}
		return nil, fmt.Errorf("mở đối tượng: %w", err)
	}
	return o, nil
}

func (s *Store) Put(ctx context.Context, userID, key, contentType string, data []byte) (string, error) {
	obj, err := objectKey(userID, key)
	if err != nil {
		return "", err
	}
	if _, err := s.client.PutObject(ctx, s.bucket, obj, bytes.NewReader(data), int64(len(data)),
		minio.PutObjectOptions{ContentType: contentType}); err != nil {
		return "", fmt.Errorf("ghi đối tượng: %w", err)
	}
	return obj, nil
}
