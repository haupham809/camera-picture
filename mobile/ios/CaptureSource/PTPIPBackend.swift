import CryptoKit
import Foundation
import ImageIO
import Network
import UniformTypeIdentifiers

/// `CameraBackend` qua Wi-Fi bằng PTP/IP tự viết. Giao thức nằm ở PTPIP/Sources/PTPIP; file này
/// chỉ dịch qua lại giữa nó và hợp đồng capture, và giữ file trên đĩa.
///
/// CHƯA thử với máy Nikon thật nào — xem docs/thu-may-anh.md.
final class PTPIPBackend: CameraBackend {
    weak var delegate: CameraBackendDelegate?

    static let idPrefix = "ptpip:"

    private struct Active {
        let id: String
        let link: PTPCameraLink
    }

    /// Địa chỉ người dùng đã nhập, nhớ qua các lần mở app để lần sau chỉ việc bấm.
    private struct SavedAddress: Codable, Equatable {
        var host: String
        var port: UInt16
        var name: String?
    }

    /// Bảo vệ mọi biến bên dưới. Không giữ khoá khi gọi delegate hay completion.
    private let lock = NSLock()
    private var browser: NWBrowser?
    private var endpoints: [String: (endpoint: NWEndpoint, info: CameraInfo)] = [:]
    private var active: Active?
    /// Tăng mỗi lần nối hoặc ngắt; kết nối về muộn mang số cũ thì bị đóng ngay.
    private var generation = 0
    /// Sống lâu hơn một lần nối: xem `PTPCardIndex.announced`.
    private var announced: Set<String> = []
    private var previews: [String: Task<LocalImage, Error>] = [:]
    private var originals: [String: Task<LocalImage, Error>] = [:]

    private let log = PTPLog()
    private let browserQueue = DispatchQueue(label: "vn.pth.camera.ptpip.browser")
    private let folder = FileManager.default.temporaryDirectory.appendingPathComponent("tether", isDirectory: true)

    init() {
        try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let folder = self.folder
        DispatchQueue.global(qos: .background).async { Self.removeOldFiles(in: folder) }
    }

    // MARK: - Tìm máy

    var acceptsManualAddress: Bool { true }

    func startDiscovery() {
        for saved in Self.savedAddresses { remember(saved) }
        let browser = NWBrowser(for: .bonjour(type: "_ptp._tcp", domain: nil), using: .tcp)
        browser.stateUpdateHandler = { [weak self] state in
            let error: NWError, final: Bool
            switch state {
            case .waiting(let e): (error, final) = (e, false)
            case .failed(let e): (error, final) = (e, true)
            default: return
            }
            guard let self else { return }
            self.log.add("tìm máy gặp lỗi: \(error)")
            if NWChannel.isPolicyDenied(error) {
                self.delegate?.backend(self, didFailWith: .localNetworkDenied, message: "", itemID: nil)
            } else if final {
                // `waiting` vì chưa có mạng thì tự hết khi có Wi-Fi, không đáng báo lỗi.
                self.delegate?.backend(self, didFailWith: .unknown, message: "không tìm được máy trong mạng: \(error)", itemID: nil)
            }
        }
        browser.browseResultsChangedHandler = { [weak self] results, _ in
            guard let self else { return }
            for r in results {
                guard case .service(let name, _, _, _) = r.endpoint, !name.isEmpty else { continue }
                self.discovered(id: "\(Self.idPrefix)bonjour:\(name)", endpoint: r.endpoint, manufacturer: "Máy ảnh", model: name)
            }
        }
        let old = lock.withLock { () -> NWBrowser? in
            defer { self.browser = browser }
            return self.browser
        }
        old?.cancel()
        browser.start(queue: browserQueue)
        let known = lock.withLock { endpoints.values.map(\.info) }
        for info in known where info.id.hasPrefix(Self.idPrefix + "host:") { delegate?.backend(self, didDiscover: info) }
    }

    func stopDiscovery() {
        let old = lock.withLock { () -> NWBrowser? in
            defer { browser = nil }
            return browser
        }
        old?.cancel()
    }

    func addCamera(address: String) throws -> CameraInfo {
        guard let (host, port) = Self.parse(address) else {
            throw CaptureError.failed(.cameraUnreachable, "Địa chỉ không hợp lệ. Nhập dạng 192.168.1.1")
        }
        var all = Self.savedAddresses
        let saved = all.first { $0.host == host && $0.port == port } ?? SavedAddress(host: host, port: port)
        all.removeAll { $0.host == host && $0.port == port }
        Self.savedAddresses = Array(([saved] + all).prefix(5))
        let info = remember(saved)
        delegate?.backend(self, didDiscover: info)
        return info
    }

    /// `192.168.1.1`, `192.168.1.1:15740` hoặc tên máy trong mạng.
    static func parse(_ raw: String) -> (String, UInt16)? {
        let parts = raw.trimmingCharacters(in: .whitespacesAndNewlines).split(separator: ":", omittingEmptySubsequences: false)
        guard let host = parts.first.map(String.init), (1...253).contains(host.count), parts.count <= 2,
              host.allSatisfy({ $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "." || $0 == "-") }) else { return nil }
        // Chỉ có chữ số và dấu chấm thì phải là IPv4 đủ bốn nhóm, không để "192.168.1" đi tra DNS.
        if host.allSatisfy({ $0.isNumber || $0 == "." }) {
            let groups = host.split(separator: ".", omittingEmptySubsequences: false)
            guard groups.count == 4, groups.allSatisfy({ UInt8($0) != nil }) else { return nil }
        }
        guard parts.count == 2 else { return (host, 15740) }
        guard let port = UInt16(parts[1]), port > 0 else { return nil }
        return (host, port)
    }

    @discardableResult
    private func remember(_ a: SavedAddress) -> CameraInfo {
        let id = "\(Self.idPrefix)host:\(a.host):\(a.port)"
        let info = Self.unidentified(id: id, manufacturer: a.name ?? "Máy ảnh", model: a.host)
        lock.withLock {
            endpoints[id] = (.hostPort(host: NWEndpoint.Host(a.host), port: NWEndpoint.Port(rawValue: a.port)!), info)
        }
        return info
    }

    private func discovered(id: String, endpoint: NWEndpoint, manufacturer: String, model: String) {
        let info = Self.unidentified(id: id, manufacturer: manufacturer, model: model)
        lock.withLock { endpoints[id] = (endpoint, info) }
        delegate?.backend(self, didDiscover: info)
    }

    /// Chưa nối thì chưa biết máy làm được gì.
    private static func unidentified(id: String, manufacturer: String, model: String) -> CameraInfo {
        CameraInfo(id: id, manufacturer: manufacturer, model: model, firmwareVersion: nil, transport: "wifi", capabilities: [])
    }

    private static var savedAddresses: [SavedAddress] {
        get { (UserDefaults.standard.data(forKey: "ptpip.addresses")).flatMap { try? JSONDecoder().decode([SavedAddress].self, from: $0) } ?? [] }
        set { UserDefaults.standard.set(try? JSONEncoder().encode(newValue), forKey: "ptpip.addresses") }
    }

    /// Máy ảnh nhớ điện thoại theo GUID này, nên nó phải giữ nguyên qua các lần mở app.
    private static var guid: UUID {
        if let s = UserDefaults.standard.string(forKey: "ptpip.guid"), let id = UUID(uuidString: s) { return id }
        let id = UUID()
        UserDefaults.standard.set(id.uuidString, forKey: "ptpip.guid")
        return id
    }

    // MARK: - Kết nối

    func connect(cameraID: String, completion: @escaping (Result<CameraInfo, Error>) -> Void) {
        let (endpoint, old, mine) = lock.withLock { () -> (NWEndpoint?, Active?, Int) in
            generation += 1
            defer { active = nil }
            return (endpoints[cameraID]?.endpoint, active, generation)
        }
        guard let endpoint else { return completion(.failure(CaptureError.notConnected(cameraID))) }
        log.add("nối tới \(cameraID.hasPrefix(Self.idPrefix + "host:") ? String(cameraID.dropFirst(11)) : "máy tìm thấy bằng Bonjour")")
        Task {
            if let old { await retire(old.link) }
            let announced = lock.withLock { self.announced }
            do {
                let link = try await PTPCameraLink.open(
                    dial: { try await NWChannel.open(endpoint, timeout: PTPTimings().connect) },
                    // Tên này hiện trên màn hình máy ảnh; không lộ tên iPhone của người dùng.
                    guid: Self.guid, name: "hfoto", announced: announced, log: log)
                let current = lock.withLock { () -> Bool in
                    guard generation == mine else { return false }
                    active = Active(id: cameraID, link: link)
                    return true
                }
                guard current else {
                    await link.close()
                    return completion(.failure(CaptureError.failed(.connectionLost, "đã huỷ kết nối")))
                }
                Self.saveName(of: cameraID, link.device.model)
                let info = Self.describe(link, id: cameraID)
                completion(.success(info))
                delegate?.backend(self, didConnect: info)
                await listen(to: link, id: cameraID)
            } catch {
                completion(.failure(Self.map(error, connecting: true)))
            }
        }
    }

    func disconnect(cameraID: String, completion: @escaping (Result<Void, Error>) -> Void) {
        let old = lock.withLock { () -> Active? in
            guard active == nil || active?.id == cameraID else { return nil }
            generation += 1
            defer { active = nil }
            return active
        }
        Task {
            if let old { await retire(old.link) }
            completion(.success(()))
        }
    }

    private func retire(_ link: PTPCameraLink) async {
        let ids = await link.announced
        lock.withLock { announced.formUnion(ids) }
        await link.close()
    }

    private static func saveName(of id: String, _ model: String) {
        guard id.hasPrefix(idPrefix + "host:"), !model.isEmpty else { return }
        savedAddresses = savedAddresses.map { a in
            var a = a
            if id == "\(idPrefix)host:\(a.host):\(a.port)" { a.name = model }
            return a
        }
    }

    private static func describe(_ link: PTPCameraLink, id: String) -> CameraInfo {
        var c: [CameraCapability] = []
        if link.canBrowse { c.append(.storageBrowse) }
        if link.canReportShots { c.append(.tetheredEvents) }
        if link.canPreviewCheaply { c.append(.previewWithoutFullDownload) }
        if link.canTrigger { c.append(.remoteShutter) }
        if link.canReadSettings { c.append(.settingsRead) }
        let d = link.device
        return CameraInfo(id: id, manufacturer: d.manufacturer.isEmpty ? "Máy ảnh" : d.manufacturer,
                          model: d.model.isEmpty ? "PTP/IP" : d.model,
                          firmwareVersion: d.version.isEmpty ? nil : d.version, transport: "wifi", capabilities: c)
    }

    private func listen(to link: PTPCameraLink, id: String) async {
        for await event in link.events {
            switch event {
            case .captured(let photo):
                let item = Self.item(photo)
                delegate?.backend(self, didCapture: item, preview: nil)
                Task { await push(photo, item, link) }
            case .settings(let changed):
                delegate?.backend(self, didChangeSettings: changed)
            case .closed(let error):
                let ids = await link.announced
                let mine = lock.withLock { () -> Bool in
                    announced.formUnion(ids)
                    guard active?.link === link else { return false }
                    active = nil
                    return true
                }
                // Người dùng tự ngắt thì không phải "mất kết nối".
                if mine { delegate?.backend(self, didDisconnect: id, reason: Self.reason(error)) }
            }
        }
    }

    /// Ảnh thu nhỏ trước (vài KB, hiện gần như ngay), rồi tới preview đủ nét.
    private func push(_ photo: PTPPhoto, _ item: CaptureItem, _ link: PTPCameraLink) async {
        if link.canThumb, let data = try? await link.thumbnail(photo), let image = try? store(data, name: "thumb-" + Self.key(photo.id)) {
            delegate?.backend(self, didLoadThumbnail: image, itemID: photo.id)
        }
        guard link.canPreviewCheaply, item.hasEmbeddedPreview else { return }
        // Hỏng thì tầng trên tự hỏi lại qua fetchPreview, có đếm số lần.
        if let image = try? await loadPreview(photo.id, link) {
            delegate?.backend(self, didCapture: item, preview: image)
        }
    }

    // MARK: - Ảnh

    private func current(_ cameraID: String) throws -> PTPCameraLink {
        guard let a = lock.withLock({ active }), a.id == cameraID else { throw CaptureError.notConnected(cameraID) }
        return a.link
    }

    /// Chạy một việc bất đồng bộ và trả kết quả với lỗi đã ánh xạ.
    private func perform<T>(_ completion: @escaping (Result<T, Error>) -> Void, _ body: @escaping () async throws -> T) {
        Task {
            do { completion(.success(try await body())) } catch { completion(.failure(Self.map(error))) }
        }
    }

    /// Danh sách của lần duyệt gần nhất, để các trang sau không phải hỏi lại máy.
    private var listing: (camera: String, items: [CaptureItem])?

    func listItems(cameraID: String, after: String?, limit: Int, completion: @escaping (Result<[CaptureItem], Error>) -> Void) {
        perform(completion) { [self] in
            let link = try current(cameraID)
            var items: [CaptureItem]
            if after != nil, let cached = lock.withLock({ listing }), cached.camera == cameraID {
                items = cached.items
            } else {
                items = try await link.allPhotos().map(Self.item)
                lock.withLock { listing = (cameraID, items) }
            }
            // Con trỏ lạ thì trả từ đầu: phía gọi khử trùng được, còn bỏ sót thì không ai biết.
            let start = after.flatMap { id in items.firstIndex { $0.id == id } }.map { $0 + 1 } ?? 0
            return Array(items.dropFirst(start).prefix(max(limit, 1)))
        }
    }

    func fetchPreview(cameraID: String, itemID: String, completion: @escaping (Result<LocalImage, Error>) -> Void) {
        perform(completion) { [self] in try await loadPreview(itemID, try current(cameraID)) }
    }

    /// Giao diện và luồng tự đẩy có thể cùng xin một tấm; chỉ lấy từ máy ảnh một lần.
    private func loadPreview(_ id: String, _ link: PTPCameraLink) async throws -> LocalImage {
        let name = "preview-" + Self.key(id)
        let task = lock.withLock { () -> Task<LocalImage, Error> in
            if let t = previews[id] { return t }
            let t = Task { () throws -> LocalImage in
                defer { self.lock.withLock { self.previews[id] = nil } }
                if let cached = self.existing(name) { return cached }
                guard let data = try await link.preview(try await link.photo(id: id)) else {
                    throw CaptureError.failed(.unsupportedOperation, "ảnh không có preview nhúng")
                }
                return try self.store(data, name: name)
            }
            previews[id] = t
            return t
        }
        return try await task.value
    }

    func fetchOriginal(cameraID: String, itemID: String, progress: @escaping (Int64, Int64) -> Void,
                       completion: @escaping (Result<LocalImage, Error>) -> Void) {
        perform(completion) { [self] in
            let link = try current(cameraID)
            // Hai lần tải cùng ghi vào một file dở dang sẽ làm hỏng nó.
            let task = lock.withLock { () -> Task<LocalImage, Error> in
                if let t = originals[itemID] { return t }
                let t = Task { () throws -> LocalImage in
                    defer { self.lock.withLock { self.originals[itemID] = nil } }
                    return try await self.download(itemID, link, progress)
                }
                originals[itemID] = t
                return t
            }
            return try await task.value
        }
    }

    private func download(_ id: String, _ link: PTPCameraLink, _ progress: @escaping (Int64, Int64) -> Void) async throws -> LocalImage {
        let photo = try await link.photo(id: id)
        let total = Int64(photo.byteSize)
        let part = folder.appendingPathComponent("original-\(Self.key(id)).part")
        let done = folder.appendingPathComponent("original-\(Self.key(id)).\(photo.fileExtension.lowercased())")
        if Self.size(of: done) == total { return Self.describe(done) }

        // Rớt mạng giữa file 60 MB thì lần sau tải tiếp, không tải lại từ đầu.
        var offset = Self.size(of: part) ?? 0
        if offset > total || !link.canPreviewCheaply { offset = 0 }
        let free = try? folder.resourceValues(forKeys: [.volumeAvailableCapacityForImportantUsageKey]).volumeAvailableCapacityForImportantUsage
        if let free, free < total - offset + 200 << 20 {
            throw CaptureError.failed(.deviceStorageFull, "cần \((total - offset) >> 20) MB")
        }
        if offset == 0 { FileManager.default.createFile(atPath: part.path, contents: nil) }
        let file = try FileHandle(forWritingTo: part)
        defer { try? file.close() }
        try file.seek(toOffset: UInt64(offset))
        try await link.download(photo, from: Int(offset), write: { try file.write(contentsOf: $0) },
                                progress: { progress(Int64($0), total) })
        try file.synchronize()
        guard Self.size(of: part) == total else { throw PTPError.truncated }
        try? FileManager.default.removeItem(at: done)
        try FileManager.default.moveItem(at: part, to: done)
        return Self.describe(done)
    }

    private static func item(_ p: PTPPhoto) -> CaptureItem {
        CaptureItem(id: p.id, filename: p.filename, format: p.format, byteSize: Int64(p.byteSize),
                    capturedAt: p.capturedAt, isRaw: p.isRaw, hasEmbeddedPreview: p.isRaw || p.isJPEG)
    }

    // MARK: - File trên đĩa

    /// Id chứa dấu `/`, và độ dài tuỳ tên thư mục trên thẻ.
    private static func key(_ id: String) -> String {
        SHA256.hash(data: Data(id.utf8)).prefix(16).map { String(format: "%02x", $0) }.joined()
    }

    private func existing(_ name: String) -> LocalImage? {
        let url = folder.appendingPathComponent(name + ".jpg")
        guard FileManager.default.fileExists(atPath: url.path) else { return nil }
        let image = Self.describe(url)
        return image.width > 0 ? image : nil
    }

    private static let maxPreviewEdge = 2048

    /// Ghi JPEG ra file, đã xoay đúng chiều và không lớn hơn mức cần để xem.
    private func store(_ jpeg: Data, name: String) throws -> LocalImage {
        guard let source = CGImageSourceCreateWithData(jpeg as CFData, nil), let size = Self.pixelSize(source) else {
            throw CaptureError.failed(.transferFailed, "ảnh nhận được không đọc được")
        }
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let url = folder.appendingPathComponent(name + ".jpg")
        if size.orientation == 1, max(size.width, size.height) <= Self.maxPreviewEdge {
            try jpeg.write(to: url, options: .atomic)
            return LocalImage(uri: url.absoluteString, width: size.width, height: size.height, byteSize: Int64(jpeg.count))
        }
        // Không trông vào việc nơi hiển thị và máy chủ cùng hiểu thẻ hướng ảnh: xoay hẳn pixel.
        let options: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: min(Self.maxPreviewEdge, max(size.width, size.height)),
        ]
        let out = NSMutableData()
        guard let image = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary),
              let dest = CGImageDestinationCreateWithData(out, UTType.jpeg.identifier as CFString, 1, nil) else {
            throw CaptureError.failed(.transferFailed, "ảnh nhận được không giải mã được")
        }
        CGImageDestinationAddImage(dest, image, [kCGImageDestinationLossyCompressionQuality: 0.88] as CFDictionary)
        guard CGImageDestinationFinalize(dest) else { throw CaptureError.failed(.transferFailed, "không ghi được preview") }
        try (out as Data).write(to: url, options: .atomic)
        return LocalImage(uri: url.absoluteString, width: image.width, height: image.height, byteSize: Int64(out.length))
    }

    private static func pixelSize(_ source: CGImageSource) -> (width: Int, height: Int, orientation: Int)? {
        guard let p = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              let w = p[kCGImagePropertyPixelWidth] as? Int, let h = p[kCGImagePropertyPixelHeight] as? Int, w > 0, h > 0 else { return nil }
        return (w, h, p[kCGImagePropertyOrientation] as? Int ?? 1)
    }

    /// 0 × 0 khi iOS không đọc được định dạng: file vẫn dùng được, chỉ là chưa biết kích thước.
    private static func describe(_ url: URL) -> LocalImage {
        let size = CGImageSourceCreateWithURL(url as CFURL, nil).flatMap(pixelSize)
        return LocalImage(uri: url.absoluteString, width: size?.width ?? 0, height: size?.height ?? 0, byteSize: Self.size(of: url) ?? 0)
    }

    private static func size(of url: URL) -> Int64? {
        (try? FileManager.default.attributesOfItem(atPath: url.path)[.size] as? NSNumber)?.int64Value
    }

    /// Thư mục tạm chỉ được iOS dọn khi máy gần đầy; vài buổi cưới là đủ thành vài GB.
    private static func removeOldFiles(in folder: URL) {
        let old = Date().addingTimeInterval(-3 * 86_400)
        let files = (try? FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: [.contentModificationDateKey])) ?? []
        for f in files {
            let modified = try? f.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate
            if let modified, modified < old { try? FileManager.default.removeItem(at: f) }
        }
    }

    // MARK: - Điều khiển

    func triggerShutter(cameraID: String, completion: @escaping (Result<CaptureItem, Error>) -> Void) {
        perform(completion) { [self] in
            do {
                return Self.item(try await current(cameraID).trigger())
            } catch PTPError.timedOut {
                throw CaptureError.failed(.cameraBusy, "máy nhận lệnh chụp nhưng không có ảnh mới, có thể chưa lấy được nét")
            }
        }
    }

    func readSettings(cameraID: String, completion: @escaping (Result<[String: Any], Error>) -> Void) {
        perform(completion) { [self] in try await current(cameraID).settings() }
    }

    // Live view và ghi thông số cần lệnh riêng của Nikon, không khai trong khả năng.
    func startLiveView(cameraID: String, completion: @escaping (Result<Void, Error>) -> Void) {
        completion(.failure(CaptureError.unsupported("live view")))
    }

    func stopLiveView(cameraID: String, completion: @escaping (Result<Void, Error>) -> Void) { completion(.success(())) }

    func writeSetting(cameraID: String, key: String, valueJSON: String, completion: @escaping (Result<Void, Error>) -> Void) {
        completion(.failure(CaptureError.unsupported("ghi thông số")))
    }

    // MARK: - Lỗi và nhật ký

    func debugLog() -> String? { log.text() }

    private static func reason(_ e: PTPError) -> String {
        switch e {
        case .timedOut: return "máy ảnh không trả lời"
        case .malformed: return "dữ liệu từ máy ảnh bị hỏng"
        default: return "máy ảnh đã tắt hoặc ra khỏi vùng Wi-Fi"
        }
    }

    private static func map(_ error: Error, connecting: Bool = false) -> Error {
        guard let e = error as? PTPError else {
            if error is CaptureError { return error }
            let full = (error as NSError).domain == NSCocoaErrorDomain && (error as NSError).code == NSFileWriteOutOfSpaceError
            return CaptureError.failed(full ? .deviceStorageFull : .transferFailed, error.localizedDescription)
        }
        let detail = "\(e)"
        switch e {
        case .rejected: return CaptureError.failed(.pairingRejected, detail)
        case .hostBusy, .response(PTPResponseCode.deviceBusy): return CaptureError.failed(.cameraBusy, detail)
        case .localNetworkDenied: return CaptureError.failed(.localNetworkDenied, detail)
        case .unreachable: return CaptureError.failed(.cameraUnreachable, detail)
        case .connectionLost, .timedOut, .cancelled, .malformed:
            // Đứt ngay lúc bắt tay thường là máy chưa ở chế độ chờ kết nối, không phải "mất".
            return CaptureError.failed(connecting ? .cameraUnreachable : .connectionLost, detail)
        case .response(PTPResponseCode.operationNotSupported): return CaptureError.failed(.unsupportedOperation, detail)
        case .response(PTPResponseCode.invalidObjectHandle), .response(PTPResponseCode.storeNotAvailable):
            return CaptureError.failed(.storageReadFailed, detail)
        case .initFailed: return CaptureError.failed(.pairingRejected, detail)
        case .response, .tooLarge, .truncated: return CaptureError.failed(.transferFailed, detail)
        }
    }
}
