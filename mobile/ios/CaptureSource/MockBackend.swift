import Foundation
import UIKit

/// Máy ảnh giả, chạy được thật.
///
/// Không phải đồ chơi — đây là thứ cho phép phát triển và kiểm thử TOÀN BỘ luồng
/// ứng dụng trước khi có license CascableCore, và sau đó vẫn dùng để:
///
///  - Chạy trên simulator, nơi không cắm được máy ảnh
///  - Kiểm thử tự động trên CI mà không cần phần cứng
///  - Tái hiện các trường hợp khó dựng bằng máy thật: thẻ đầy, rớt kết nối giữa
///    lúc truyền, ảnh không có preview nhúng. Đây là lý do quan trọng nhất: lỗi tệ
///    nhất của tether xảy ra đúng lúc mọi thứ không suôn sẻ, và dựng lại chúng bằng
///    máy ảnh thật vừa chậm vừa không lặp lại được
///  - Chế độ dùng thử trong bản phát hành, xem `DemoMode`
///
/// Vì người dùng thật thấy được nó, mọi thứ ở đây phải tự nói mình là giả: tên máy, tên
/// file, và chữ in thẳng lên ảnh. Ảnh đi tiếp tới album và bản xuất, nơi không còn nhãn
/// nào của app.
final class MockBackend: CameraBackend {
    weak var delegate: CameraBackendDelegate?

    /// Khả năng mô phỏng. Đặt `previewWithoutFullDownload = false` để kiểm thử
    /// nhánh mà tầng trên phải cảnh báo người dùng trước khi tải cả file RAW.
    var capabilities: [CameraCapability] = [
        .remoteShutter, .liveView, .settingsRead, .settingsWrite,
        .tetheredEvents, .storageBrowse, .previewWithoutFullDownload,
    ]

    /// Bật để mô phỏng rớt kết nối sau `dropAfterSeconds`.
    var simulateDisconnect = false
    var dropAfterSeconds: TimeInterval = 20

    private let cameraID = "demo-camera"
    private var connected = false
    private var discovering = false

    /// "Thẻ nhớ" giả. Giữ nguyên từng mục thay vì dựng lại khi được hỏi: cùng một
    /// ảnh mà mỗi lần duyệt ra một giờ chụp khác thì server coi là đã sửa.
    private var items: [CaptureItem] = []

    /// Riêng cho mỗi lần chạy app. Id ảnh là `clientId` trên máy chủ, nên đếm lại
    /// từ 0 sau khi khởi động lại sẽ khiến ảnh mới ghi đè ảnh cũ trong buổi chụp.
    private let cardID = UUID().uuidString.prefix(8).lowercased()

    private var settings: [String: Any] = [
        "iso": 400, "aperture": "f/1.8", "shutter": "1/200", "focal": "85mm",
    ]

    /// Chỉ đụng tới trên main thread: `Timer` phải được huỷ đúng trên thread đã
    /// tạo ra nó, nếu không nó cứ chạy tiếp.
    private var captureTimer: Timer?
    private let queue = DispatchQueue(label: "vn.pth.camera.mock")

    private var info: CameraInfo {
        CameraInfo(
            id: cameraID,
            manufacturer: "hfoto",
            model: "Máy ảnh dùng thử",
            firmwareVersion: "2.10",
            transport: "wifi",
            capabilities: capabilities
        )
    }

    func startDiscovery() {
        // Trễ một chút cho giống thật: máy ảnh không xuất hiện tức thì, và giao
        // diện phải xử lý được khoảng chờ đó thay vì giả định có ngay.
        queue.async { [weak self] in self?.discovering = true }
        queue.asyncAfter(deadline: .now() + 0.6) { [weak self] in
            guard let self, self.discovering else { return }
            self.delegate?.backend(self, didDiscover: self.info)
        }
    }

    func stopDiscovery() {
        queue.async { [weak self] in self?.discovering = false }
    }

    func connect(cameraID: String, completion: @escaping (Result<CameraInfo, Error>) -> Void) {
        queue.asyncAfter(deadline: .now() + 0.4) { [weak self] in
            guard let self else { return }
            self.connected = true
            completion(.success(self.info))
            self.delegate?.backend(self, didConnect: self.info)
            self.startFakeShooting()

            if self.simulateDisconnect {
                self.queue.asyncAfter(deadline: .now() + self.dropAfterSeconds) {
                    guard self.connected else { return }
                    self.connected = false
                    self.stopFakeShooting()
                    self.delegate?.backend(self, didDisconnect: self.cameraID,
                                           reason: "Mất kết nối Wi-Fi (giả lập)")
                }
            }
        }
    }

    func disconnect(cameraID: String, completion: @escaping (Result<Void, Error>) -> Void) {
        queue.async { [weak self] in
            self?.connected = false
            self?.stopFakeShooting()
            completion(.success(()))
        }
    }

    func listItems(cameraID: String, after: String?, limit: Int,
                   completion: @escaping (Result<[CaptureItem], Error>) -> Void) {
        guard connected else { return completion(.failure(CaptureError.notConnected(cameraID))) }
        queue.asyncAfter(deadline: .now() + 0.2) { [weak self] in
            guard let self else { return }
            // Con trỏ lạ thì trả về từ đầu: phía gọi khử trùng được, còn bỏ sót
            // thì không ai biết.
            let start = after.flatMap { id in self.items.firstIndex { $0.id == id } }.map { $0 + 1 } ?? 0
            completion(.success(Array(self.items.dropFirst(start).prefix(limit))))
        }
    }

    func fetchPreview(cameraID: String, itemID: String,
                      completion: @escaping (Result<LocalImage, Error>) -> Void) {
        guard connected else { return completion(.failure(CaptureError.notConnected(cameraID))) }
        // Preview nhúng nhanh vì nó đã nằm sẵn trong file, không phải decode RAW.
        queue.asyncAfter(deadline: .now() + 0.15) { [weak self] in
            guard let self else { return }
            completion(self.makeImage(seed: itemID, width: 1620, height: 1080))
        }
    }

    func fetchOriginal(cameraID: String, itemID: String,
                       progress: @escaping (Int64, Int64) -> Void,
                       completion: @escaping (Result<LocalImage, Error>) -> Void) {
        guard connected else { return completion(.failure(CaptureError.notConnected(cameraID))) }
        let total: Int64 = 55 * 1024 * 1024
        // Mô phỏng tốc độ Wi-Fi thật: ~55MB mất khoảng 10 giây. Giao diện phải
        // dùng được trong suốt khoảng đó, không phải đứng yên.
        var done: Int64 = 0
        queue.async {
            for _ in 0..<20 {
                Thread.sleep(forTimeInterval: 0.5)
                done += total / 20
                progress(min(done, total), total)
            }
            completion(self.makeImage(seed: itemID + "-full", width: 8256, height: 5504))
        }
    }

    func triggerShutter(cameraID: String, completion: @escaping (Result<CaptureItem, Error>) -> Void) {
        guard connected else { return completion(.failure(CaptureError.notConnected(cameraID))) }
        guard capabilities.contains(.remoteShutter) else {
            return completion(.failure(CaptureError.unsupported("bấm chụp từ xa")))
        }
        queue.async { [weak self] in
            guard let self else { return }
            let item = self.emitCapture()
            completion(.success(item))
        }
    }

    func startLiveView(cameraID: String, completion: @escaping (Result<Void, Error>) -> Void) {
        guard capabilities.contains(.liveView) else {
            return completion(.failure(CaptureError.unsupported("live view")))
        }
        completion(.success(()))
    }

    func stopLiveView(cameraID: String, completion: @escaping (Result<Void, Error>) -> Void) {
        completion(.success(()))
    }

    func readSettings(cameraID: String, completion: @escaping (Result<[String: Any], Error>) -> Void) {
        queue.async { [weak self] in
            guard let self else { return }
            completion(.success(self.settings))
        }
    }

    func writeSetting(cameraID: String, key: String, valueJSON: String,
                      completion: @escaping (Result<Void, Error>) -> Void) {
        guard capabilities.contains(.settingsWrite) else {
            return completion(.failure(CaptureError.unsupported("ghi thông số")))
        }
        guard let value = try? JSONSerialization.jsonObject(with: Data(valueJSON.utf8),
                                                            options: [.fragmentsAllowed]) else {
            return completion(.failure(CaptureError.unsupported("giá trị của \(key)")))
        }
        queue.async { [weak self] in
            guard let self else { return }
            self.settings[key] = value
            completion(.success(()))
            self.delegate?.backend(self, didChangeSettings: [key: value])
        }
    }

    // MARK: - Nội bộ

    /// Bắn ảnh về đều đặn, như một buổi chụp thật đang diễn ra.
    private func startFakeShooting() {
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.captureTimer?.invalidate()
            self.captureTimer = Timer.scheduledTimer(withTimeInterval: 3.5, repeats: true) { [weak self] _ in
                self?.queue.async { _ = self?.emitCapture() }
            }
        }
    }

    private func stopFakeShooting() {
        DispatchQueue.main.async { [weak self] in
            self?.captureTimer?.invalidate()
            self?.captureTimer = nil
        }
    }

    @discardableResult
    private func emitCapture() -> CaptureItem {
        let item = makeItem(index: items.count)
        items.append(item)

        // Sự kiện đi TRƯỚC, preview theo sau. Giao diện phải hiện chỗ trống ngay
        // rồi điền ảnh khi có — cả điểm hấp dẫn của tether nằm ở việc ảnh xuất
        // hiện dưới một giây.
        delegate?.backend(self, didCapture: item, preview: nil)

        // Không có khả năng này thì KHÔNG được tự gửi preview: tầng trên cần kiểm
        // thử đúng tình huống ô ảnh để trống.
        guard capabilities.contains(.previewWithoutFullDownload) else { return item }
        queue.asyncAfter(deadline: .now() + 0.35) { [weak self] in
            guard let self, self.connected, case .success(let img) = self.makeImage(seed: item.id, width: 1620, height: 1080) else { return }
            self.delegate?.backend(self, didCapture: item, preview: img)
        }
        return item
    }

    private func makeItem(index: Int) -> CaptureItem {
        let fmt = ISO8601DateFormatter()
        return CaptureItem(
            id: "demo-\(cardID)-\(index)",
            filename: String(format: "DUNGTHU_%04d.NEF", index + 1),
            format: "NEF",
            byteSize: 55 * 1024 * 1024,
            capturedAt: fmt.string(from: Date()),
            isRaw: true,
            // File luôn CÓ preview nhúng; lấy được nó mà không tải cả file hay
            // không là chuyện của `capabilities`.
            hasEmbeddedPreview: true
        )
    }

    /// Sinh ảnh giả và ghi ra thư mục tạm.
    ///
    /// Ghi ra FILE chứ không trả bytes: hợp đồng nói pixel không bao giờ đi qua
    /// cầu JavaScript, và bản giả phải tuân thủ đúng hợp đồng đó — nếu không nó
    /// sẽ giấu đi chính vấn đề hiệu năng mà hợp đồng tồn tại để tránh.
    private func makeImage(seed: String, width: Int, height: Int) -> Result<LocalImage, Error> {
        let size = CGSize(width: width / 4, height: height / 4)
        // scale mặc định là của màn hình (3x), khiến file ghi ra lớn gấp ba kích
        // thước báo về.
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        let renderer = UIGraphicsImageRenderer(size: size, format: format)
        let hue = CGFloat(abs(seed.hashValue % 100)) / 100.0

        let image = renderer.image { ctx in
            UIColor(hue: hue, saturation: 0.25, brightness: 0.85, alpha: 1).setFill()
            ctx.fill(CGRect(origin: .zero, size: size))
            UIColor(hue: hue, saturation: 0.35, brightness: 0.55, alpha: 0.6).setFill()
            ctx.cgContext.fillEllipse(in: CGRect(x: size.width * 0.25, y: size.height * 0.3,
                                                 width: size.width * 0.5, height: size.height * 0.6))
            let text = "DÙNG THỬ" as NSString
            let attributes: [NSAttributedString.Key: Any] = [
                .font: UIFont.boldSystemFont(ofSize: size.height * 0.16),
                .foregroundColor: UIColor.white,
            ]
            let box = text.size(withAttributes: attributes)
            text.draw(at: CGPoint(x: (size.width - box.width) / 2, y: (size.height - box.height) / 2),
                      withAttributes: attributes)
        }

        guard let data = image.jpegData(compressionQuality: 0.85) else {
            return .failure(CaptureError.sdk("không tạo được ảnh giả"))
        }
        let url = FileManager.default.temporaryDirectory
            .appendingPathComponent("demo-\(abs(seed.hashValue)).jpg")
        do {
            try data.write(to: url)
        } catch {
            return .failure(CaptureError.failed(.transferFailed, error.localizedDescription))
        }
        return .success(LocalImage(uri: url.absoluteString,
                                   width: Int(size.width), height: Int(size.height),
                                   byteSize: Int64(data.count)))
    }
}
