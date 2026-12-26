import CryptoKit
import Foundation

struct PTPLinkOptions {
    var timings = PTPTimings()
    /// Nhịp đối chiếu danh sách ảnh khi máy chưa từng gửi sự kiện ObjectAdded.
    var pollFast: TimeInterval = 1.5
    /// Nhịp khi sự kiện đã chạy: chỉ để bù sự kiện rơi và để biết máy còn đó.
    var pollSlow: TimeInterval = 10
    /// Chờ file RAW của cùng cú bấm máy trước khi báo một file JPEG.
    var pairGrace: TimeInterval = 1
    var shutterTimeout: TimeInterval = 20
    var chunk = 1 << 20
    var maxWholeJPEG = 40 << 20
}

enum PTPLinkEvent {
    case captured(PTPPhoto)
    case settings([String: Any])
    /// Phiên đã chết. Luôn là sự kiện cuối cùng.
    case closed(PTPError)
}

/// Một máy ảnh đang nối: biết trên thẻ có gì, phát hiện ảnh mới, lấy preview và nguyên bản.
actor PTPCameraLink {
    nonisolated let events: AsyncStream<PTPLinkEvent>
    private let sink: AsyncStream<PTPLinkEvent>.Continuation

    nonisolated let device: PTPDeviceInfo
    private let session: PTPSession
    private let options: PTPLinkOptions
    private let log: PTPLog
    private let bodyID: String

    private var index: PTPCardIndex
    /// Mọi handle đã biết, theo khe thẻ. Handle chưa đọc được thông tin thì KHÔNG nằm ở đây,
    /// để lượt đối chiếu sau thử lại.
    private var known: [UInt32: Set<UInt32>] = [:]
    /// File không phải ảnh, hoặc thư mục.
    private var ignored: Set<UInt32> = []
    private var folders: [UInt32: String] = [:]
    private var inFlight: Set<UInt32> = []
    /// Khe vừa đổi thẻ: lượt đối chiếu kế tiếp coi mọi thứ trên đó là ảnh có sẵn.
    private var rebaseline: Set<UInt32> = []
    /// Ảnh mới chưa kịp báo lên app. Danh sách thẻ không được đánh dấu chúng là "đã báo", nếu
    /// không tấm vừa chụp sẽ không bao giờ hiện ra.
    private var unpublished: Set<UInt32> = []
    private var publishedCount = 0
    private var lastPublished: PTPPhoto?
    private var failures: [UInt32: Int] = [:]
    private var scanning: Task<Void, Error>?
    private var sawObjectAdded = false
    private var lastShotHadNoRaw = false
    private var shutterWaiters: [UInt64: CheckedContinuation<PTPPhoto, Error>] = [:]
    private var nextShutter: UInt64 = 0
    private var tasks: [Task<Void, Never>] = []
    private var closed = false

    // MARK: - Mở và đóng

    static func open(dial: PTPSession.Dial, guid: UUID, name: String, announced: Set<String> = [],
                     options: PTPLinkOptions = PTPLinkOptions(), log: PTPLog = PTPLog()) async throws -> PTPCameraLink {
        let session = try await PTPSession.open(dial: dial, guid: guid, name: name, timings: options.timings, log: log)
        do {
            let device = try PTPDeviceInfo(try await session.run(PTPOperation.getDeviceInfo).data)
            log.add("máy \(device.manufacturer) \(device.model), firmware \(device.version)")
            log.add("thao tác: " + device.operations.sorted().map { PTPLog.hex($0) }.joined(separator: " "))
            log.add("sự kiện: " + device.events.sorted().map { PTPLog.hex($0) }.joined(separator: " "))
            log.add("thuộc tính: " + device.properties.sorted().map { PTPLog.hex($0) }.joined(separator: " "))
            let link = PTPCameraLink(session: session, device: device, announced: announced, options: options, log: log)
            try await link.start()
            return link
        } catch {
            await session.close()
            throw error
        }
    }

    private init(session: PTPSession, device: PTPDeviceInfo, announced: Set<String>, options: PTPLinkOptions, log: PTPLog) {
        self.session = session
        self.device = device
        self.options = options
        self.log = log
        index = PTPCardIndex(announced: announced)
        // Băm: id ảnh đi lên máy chủ, còn số serial thì không việc gì phải đi theo.
        let digest = SHA256.hash(data: Data("\(device.model)|\(device.serial)".utf8))
        bodyID = digest.prefix(4).map { String(format: "%02x", $0) }.joined()
        var s: AsyncStream<PTPLinkEvent>.Continuation!
        events = AsyncStream { s = $0 }
        sink = s
    }

    private func start() async throws {
        if canBrowse {
            // Ảnh có sẵn trên thẻ không phải ảnh vừa chụp.
            for (store, handles) in try await currentHandles() { known[store] = handles }
            log.add("trên thẻ có \(known.values.reduce(0) { $0 + $1.count }) mục, \(known.count) khe")
        }
        tasks.append(Task { [weak self, session] in
            for await e in session.events { await self?.handle(e) }
            await self?.finish((await session.failure) ?? .connectionLost(""))
        })
        tasks.append(Task { [weak self] in await self?.pollLoop() })
    }

    func close() async {
        await session.close()
        finish(.cancelled)
    }

    private func finish(_ error: PTPError) {
        guard !closed else { return }
        closed = true
        for t in tasks { t.cancel() }
        let waiting = shutterWaiters
        shutterWaiters = [:]
        for w in waiting.values { w.resume(throwing: error) }
        sink.yield(.closed(error))
        sink.finish()
    }

    // MARK: - Khả năng: chỉ theo những gì máy khai

    private nonisolated func has(_ ops: UInt16...) -> Bool { ops.allSatisfy(device.operations.contains) }

    nonisolated var canBrowse: Bool {
        has(PTPOperation.getStorageIDs, PTPOperation.getObjectHandles, PTPOperation.getObjectInfo)
    }
    /// Báo ảnh mới: bằng sự kiện, hoặc bằng cách hỏi lại danh sách.
    nonisolated var canReportShots: Bool {
        canBrowse || (device.events.contains(PTPEventCode.objectAdded) && has(PTPOperation.getObjectInfo))
    }
    nonisolated var canPreviewCheaply: Bool { canReportShots && has(PTPOperation.getPartialObject) }
    nonisolated var canThumb: Bool { has(PTPOperation.getThumb) }
    nonisolated var canTrigger: Bool { canReportShots && has(PTPOperation.initiateCapture) }
    nonisolated var canReadSettings: Bool {
        has(PTPOperation.getDevicePropValue) && !device.properties.isDisjoint(with: Self.settingProperties)
    }

    // MARK: - Thẻ nhớ

    private func currentHandles() async throws -> [UInt32: Set<UInt32>] {
        var r = PTPReader(try await session.run(PTPOperation.getStorageIDs).data)
        var out: [UInt32: Set<UInt32>] = [:]
        // 16 bit thấp bằng 0 nghĩa là khe không có thẻ (ISO 15740).
        for store in try r.array(UInt32.self) where store & 0xFFFF != 0 {
            do {
                // Định dạng 0 và thư mục 0: mọi mục trên khe này.
                var list = PTPReader(try await session.run(PTPOperation.getObjectHandles, [store, 0, 0]).data)
                out[store] = Set(try list.array(UInt32.self))
            } catch PTPError.response(PTPResponseCode.storeNotAvailable) {
                continue
            }
        }
        return out
    }

    /// Đọc thông tin một mục và đưa vào chỉ mục. `nil` khi đó không phải ảnh.
    private func load(_ handle: UInt32, priority: PTPPriority) async throws -> PTPPhoto? {
        if let p = index.byHandle[handle] { return p }
        if ignored.contains(handle) { return nil }
        let info = try PTPObjectInfo(try await session.run(PTPOperation.getObjectInfo, [handle], priority: priority, maxBytes: 64 << 10).data)
        if info.format == PTPFormat.association {
            folders[handle] = info.filename
            ignored.insert(handle)
            return nil
        }
        guard PTPPhoto.accepts(info.filename) else {
            ignored.insert(handle)
            return nil
        }
        let folder = try await folderName(info.parent, priority)
        let raw = PTPDate.iso8601(info.captureDate) != nil ? info.captureDate : info.modificationDate
        let photo = PTPPhoto(
            id: PTPPhoto.makeID(body: bodyID, storage: info.storage, folder: folder, filename: info.filename, captureDate: raw),
            handle: handle, storage: info.storage, folder: folder, filename: info.filename,
            byteSize: Int(info.size),
            // Hằng số chứ không phải "bây giờ": cùng một ảnh phải luôn ra cùng một giá trị.
            capturedAt: PTPDate.iso8601(raw) ?? "1970-01-01T00:00:00Z"
        )
        index.add(photo)
        return photo
    }

    private func folderName(_ handle: UInt32, _ priority: PTPPriority) async throws -> String {
        if handle == 0 || handle == .max { return "-" }
        if let f = folders[handle] { return f }
        do {
            let info = try PTPObjectInfo(try await session.run(PTPOperation.getObjectInfo, [handle], priority: priority, maxBytes: 64 << 10).data)
            folders[handle] = info.filename
        } catch PTPError.response(PTPResponseCode.invalidObjectHandle) {
            folders[handle] = "-"
        }
        return folders[handle]!
    }

    /// Toàn bộ ảnh trên thẻ. Mỗi ảnh là một lượt hỏi, nên thẻ vài nghìn tấm mất nhiều giây; ảnh
    /// mới và preview vẫn chen vào giữa được.
    func allPhotos() async throws -> [PTPPhoto] {
        guard canBrowse else { throw PTPError.response(PTPResponseCode.operationNotSupported) }
        try await scan(priority: .listing)
        for handle in known.values.flatMap({ $0 }).sorted() {
            do {
                _ = try await load(handle, priority: .listing)
            } catch PTPError.response(let code) {
                // Một file hỏng không được làm mất cả danh sách.
                log.add("bỏ qua một mục khi duyệt thẻ: \(PTPLog.hex(code))")
            }
        }
        let photos = index.photos()
        // Đã đưa cho app thì từ nay giữ nguyên id đại diện.
        for p in photos where !unpublished.contains(p.handle) { index.announced.insert(p.id) }
        return photos
    }

    var announced: Set<String> { index.announced }

    func photo(id: String) async throws -> PTPPhoto {
        if let p = index.byHandle.values.first(where: { $0.id == id }) { return p }
        if canBrowse { _ = try await allPhotos() }
        guard let p = index.byHandle.values.first(where: { $0.id == id }) else {
            throw PTPError.response(PTPResponseCode.invalidObjectHandle)
        }
        return p
    }

    // MARK: - Ảnh mới

    private func pollLoop() async {
        while !Task.isCancelled, !closed {
            // GIẢ ĐỊNH: có thân máy không gửi ObjectAdded qua Wi-Fi, nên mặc định là hỏi dồn cho
            // tới khi thấy sự kiện đầu tiên.
            let wait = sawObjectAdded ? options.pollSlow : options.pollFast
            try? await Task.sleep(nanoseconds: UInt64(wait * 1e9))
            if Task.isCancelled || closed { return }
            if canBrowse {
                do { try await scan(priority: .control) } catch { log.add("đối chiếu thẻ lỗi: \(error)") }
            } else {
                _ = try? await session.run(PTPOperation.getDeviceInfo)
            }
        }
    }

    /// Hỏi lại danh sách và nhận mọi mục chưa biết. Các lời gọi trùng nhau dùng chung một lượt.
    private func scan(priority: PTPPriority) async throws {
        if let running = scanning { return try await running.value }
        let task = Task { try await self.scanNow() }
        scanning = task
        defer { scanning = nil }
        try await task.value
    }

    private func scanNow() async throws {
        let now = try await currentHandles()
        var fresh: [UInt32] = []
        for (store, handles) in now {
            guard let old = known[store], !rebaseline.contains(store) else {
                // Thẻ vừa lắp vào: ảnh trên đó có thể của khách khác, không phải vừa chụp.
                known[store] = handles
                rebaseline.remove(store)
                continue
            }
            for gone in old.subtracting(handles) { forget(gone) }
            known[store] = old.intersection(handles)
            fresh += handles.subtracting(old)
        }
        for (store, handles) in known where now[store] == nil {
            for gone in handles { forget(gone) }
            known[store] = nil
        }
        for handle in fresh.sorted() { await receive(handle) }
    }

    /// Máy được phép cấp lại handle của file đã xoá cho file mới.
    private func forget(_ handle: UInt32) {
        index.remove(handle)
        ignored.remove(handle)
        folders[handle] = nil
    }

    private func receive(_ handle: UInt32) async {
        guard !inFlight.contains(handle), !known.values.contains(where: { $0.contains(handle) }) else { return }
        inFlight.insert(handle)
        unpublished.insert(handle)
        defer { inFlight.remove(handle) }
        do {
            let photo = try await load(handle, priority: .control)
            failures[handle] = nil
            markKnown(handle, store: photo?.storage)
            if let photo { announce(photo) } else { unpublished.remove(handle) }
        } catch {
            // File có thể còn đang ghi. Lượt đối chiếu sau thử lại, nhưng không thử mãi.
            let n = failures[handle, default: 0] + 1
            failures[handle] = n
            log.add("chưa đọc được mục mới (lần \(n)): \(error)")
            if n >= 5 {
                markKnown(handle, store: nil)
                unpublished.remove(handle)
            }
        }
    }

    private func markKnown(_ handle: UInt32, store: UInt32?) {
        guard let store = store ?? known.keys.min() else { return }
        // Sự kiện tới trước lượt đối chiếu đầu tiên của thẻ mới: những ảnh khác trên thẻ đó vẫn
        // là ảnh có sẵn.
        if known[store] == nil { rebaseline.insert(store) }
        known[store, default: []].insert(handle)
    }

    private func announce(_ photo: PTPPhoto) {
        let hasRaw = index.siblings(of: photo).contains(where: \.isRaw)
        if hasRaw {
            lastShotHadNoRaw = false
        } else if photo.isJPEG, !lastShotHadNoRaw, options.pairGrace > 0 {
            // Chờ ở task riêng để không giữ các ảnh khác của loạt chụp.
            Task { [weak self, options] in
                try? await Task.sleep(nanoseconds: UInt64(options.pairGrace * 1e9))
                await self?.announceAfterGrace(photo)
            }
            return
        }
        publish(photo)
    }

    private func announceAfterGrace(_ photo: PTPPhoto) async {
        guard !closed else { return }
        if !index.siblings(of: photo).contains(where: \.isRaw) {
            try? await scan(priority: .control)
        }
        lastShotHadNoRaw = !index.siblings(of: photo).contains(where: \.isRaw)
        publish(photo)
    }

    private func publish(_ photo: PTPPhoto) {
        unpublished.remove(photo.handle)
        for p in index.representatives(of: photo) where index.announced.insert(p.id).inserted {
            sink.yield(.captured(p))
            publishedCount += 1
            lastPublished = p
            let waiting = shutterWaiters
            shutterWaiters = [:]
            for w in waiting.values { w.resume(returning: p) }
        }
    }

    private func handle(_ e: PTPEvent) async {
        switch e.code {
        case PTPEventCode.objectAdded:
            guard let handle = e.params.first else { return }
            sawObjectAdded = true
            await receive(handle)
        case PTPEventCode.storeRemoved, PTPEventCode.storeAdded:
            if let store = e.params.first {
                for h in known[store] ?? [] { forget(h) }
                known[store] = nil
                rebaseline.insert(store)
            }
        case PTPEventCode.devicePropChanged:
            guard let p = e.params.first.map({ UInt16(truncatingIfNeeded: $0) }), canReadSettings,
                  Self.settingProperties.contains(p), let v = try? await setting(p) else { return }
            sink.yield(.settings([v.key: v.value]))
        default:
            break
        }
    }

    // MARK: - Lấy ảnh

    func thumbnail(_ photo: PTPPhoto) async throws -> Data {
        guard canThumb else { throw PTPError.response(PTPResponseCode.operationNotSupported) }
        return try await session.run(PTPOperation.getThumb, [photo.handle], priority: .preview, maxBytes: 2 << 20).data
    }

    /// JPEG đủ nét để xem mà không tải cả file RAW. `nil` khi file không có.
    func preview(_ photo: PTPPhoto) async throws -> Data? {
        guard canPreviewCheaply else { throw PTPError.response(PTPResponseCode.operationNotSupported) }
        // RAW trước, rồi tới JPEG chụp kèm nếu file RAW không có preview dùng được.
        for file in [photo] + index.siblings(of: photo).filter({ $0.isJPEG && $0.id != photo.id }) {
            guard file.isRaw || file.isJPEG, file.byteSize > 0 else { continue }
            let found = try await PTPEmbeddedJPEG.find(size: file.byteSize) { [self] offset, length in
                try await read(file.handle, offset, length, .preview)
            }
            if let found, found.longEdge >= PTPEmbeddedJPEG.wantedLongEdge || !file.isJPEG {
                let jpeg = try await read(file.handle, found.offset, found.length, .preview)
                return await PTPEmbeddedJPEG.tagging(jpeg, orientation: found.orientation)
            }
            if file.isJPEG, file.byteSize <= options.maxWholeJPEG {
                return try await read(file.handle, 0, file.byteSize, .preview)
            }
        }
        return nil
    }

    private func read(_ handle: UInt32, _ offset: Int, _ length: Int, _ priority: PTPPriority) async throws -> Data {
        var out = Data()
        while out.count < length {
            let want = min(options.chunk, length - out.count)
            let part = try await partial(handle, offset + out.count, want, priority)
            out.append(part)
        }
        return out
    }

    private func partial(_ handle: UInt32, _ offset: Int, _ length: Int, _ priority: PTPPriority) async throws -> Data {
        guard let at = UInt32(exactly: offset), let n = UInt32(exactly: length) else { throw PTPError.tooLarge }
        let data = try await session.run(PTPOperation.getPartialObject, [handle, at, n], priority: priority, maxBytes: length).data
        // Trả OK mà không có byte nào thì hỏi lại cũng vậy; lặp tiếp là treo.
        guard !data.isEmpty else { throw PTPError.truncated }
        return data
    }

    /// Tải nguyên bản, bắt đầu từ `offset` nếu lần trước dở dang.
    func download(_ photo: PTPPhoto, from offset: Int, write: @escaping (Data) throws -> Void,
                  progress: (Int) -> Void) async throws {
        guard device.operations.contains(PTPOperation.getPartialObject) else {
            guard has(PTPOperation.getObject), offset == 0 else { throw PTPError.response(PTPResponseCode.operationNotSupported) }
            // Không đọc được từng khối thì ảnh mới phải chờ hết file này.
            _ = try await session.run(PTPOperation.getObject, [photo.handle], priority: .bulk,
                                      maxBytes: max(photo.byteSize, 1), sink: write)
            progress(photo.byteSize)
            return
        }
        var done = offset
        while done < photo.byteSize {
            if Task.isCancelled { throw PTPError.cancelled }
            let part = try await partial(photo.handle, done, min(options.chunk, photo.byteSize - done), .bulk)
            try write(part)
            done += part.count
            progress(done)
        }
    }

    // MARK: - Bấm chụp và thông số

    /// Bấm chụp rồi chờ đúng tấm ảnh đó hiện ra trên thẻ.
    func trigger() async throws -> PTPPhoto {
        guard canTrigger else { throw PTPError.response(PTPResponseCode.operationNotSupported) }
        let before = publishedCount
        // Khe thẻ 0, định dạng 0: để máy tự quyết theo cài đặt của nó.
        _ = try await session.run(PTPOperation.initiateCapture, [0, 0])
        // Ảnh có thể đã về ngay trong lúc chờ trả lời.
        if publishedCount > before, let lastPublished { return lastPublished }
        let id = nextShutter
        nextShutter += 1
        let timer = Task { [weak self, options] in
            try await Task.sleep(nanoseconds: UInt64(options.shutterTimeout * 1e9))
            await self?.expireShutter(id)
        }
        defer { timer.cancel() }
        return try await withCheckedThrowingContinuation { c in
            if closed { c.resume(throwing: PTPError.connectionLost("")) } else { shutterWaiters[id] = c }
        }
    }

    private func expireShutter(_ id: UInt64) {
        shutterWaiters.removeValue(forKey: id)?.resume(throwing: PTPError.timedOut)
    }

    private static let settingProperties: Set<UInt16> = [
        PTPProperty.batteryLevel, PTPProperty.fNumber, PTPProperty.focalLength,
        PTPProperty.exposureTime, PTPProperty.exposureIndex,
    ]

    /// Bỏ khoá nào máy không trả lời được, thay vì điền giá trị mặc định.
    func settings() async throws -> [String: Any] {
        var out: [String: Any] = [:]
        for p in device.properties.intersection(Self.settingProperties).sorted() {
            do {
                if let v = try await setting(p) { out[v.key] = v.value }
            } catch PTPError.response { continue }
        }
        return out
    }

    private func setting(_ property: UInt16) async throws -> (key: String, value: Any)? {
        let data = try await session.run(PTPOperation.getDevicePropValue, [UInt32(property)], maxBytes: 1024).data
        return Self.describe(property, data)
    }

    static func describe(_ property: UInt16, _ data: Data) -> (key: String, value: Any)? {
        guard (1...4).contains(data.count) else { return nil }
        let v = data.reversed().reduce(0) { $0 << 8 | Int($1) }
        // Toàn bit 1 là cách PTP nói "không áp dụng" (ISO tự động, ống kính không có chip).
        guard v > 0, v != (1 << (8 * data.count)) - 1 else { return nil }
        switch property {
        case PTPProperty.batteryLevel:
            // GIẢ ĐỊNH: thang 0–100. Chuẩn cho phép thang khác, nên số lớn hơn thì không hiện.
            return v <= 100 ? ("battery", v) : nil
        case PTPProperty.exposureIndex:
            return ("iso", v)
        case PTPProperty.fNumber: // phần trăm: 180 = f/1.8
            return ("aperture", "f/" + trim(Double(v) / 100))
        case PTPProperty.focalLength: // phần trăm milimét
            return ("focal", trim(Double(v) / 100) + "mm")
        case PTPProperty.exposureTime: // đơn vị 0,1 mili giây
            let seconds = Double(v) / 10_000
            return ("shutter", seconds >= 0.4 ? trim(seconds) + "s" : "1/\(Int((1 / seconds).rounded()))")
        default:
            return nil
        }
    }

    private static func trim(_ v: Double) -> String {
        let s = String(format: "%.1f", v)
        return s.hasSuffix(".0") ? String(s.dropLast(2)) : s
    }
}
