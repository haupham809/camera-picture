import Foundation
import Network

/// Máy ảnh PTP/IP giả, nghe TCP thật.
///
/// Đây là cách hiểu của người viết về đặc tả, KHÔNG phải bản ghi lại một máy Nikon. Nó chứng
/// minh app xử lý đúng giao thức và đúng các kiểu hỏng; nó không chứng minh app chạy với Nikon.
public final class FakePTPCamera: @unchecked Sendable {
    public struct File {
        public var handle: UInt32
        public var storage: UInt32
        public var parent: UInt32
        public var name: String
        public var date: String
        public var data: Data
        public var thumb: Data
        public var isFolder: Bool
    }

    public enum Fault {
        /// Trả mã lỗi thay vì làm việc.
        case respond(UInt16)
        /// Đóng cả hai kênh.
        case drop
        /// Gửi StartData và nửa dữ liệu rồi đóng.
        case dropMidData
        /// Không trả lời gì.
        case silence
        case wrongTransaction
        /// Khai đủ dữ liệu nhưng gửi thiếu rồi báo OK.
        case truncate
        /// Header khai độ dài khổng lồ.
        case hugeLength
        /// StartData khai tổng độ dài khổng lồ.
        case hugeTotal
    }

    public struct Options {
        public var model = "Z 8 (PTP/IP giả)"
        public var serial = "0000001"
        public var operations: [UInt16] = [0x1001, 0x1002, 0x1003, 0x1004, 0x1005, 0x1007, 0x1008, 0x1009, 0x100A, 0x100E, 0x1015, 0x101B]
        public var sendsEvents = true
        public var answersProbes = true
        /// Lý do InitFail; `nil` là chấp nhận.
        public var initFail: UInt32?
        /// Cắt mọi thứ gửi đi thành mẩu ngẫu nhiên 1…n byte.
        public var fragment: Int?
        /// Gửi dữ liệu thành các gói Data chừng này byte; 0 là dồn hết vào EndData.
        public var dataPacket = 60_000
        /// Trễ trước mỗi trả lời, giống một mạng Wi-Fi.
        public var latency: TimeInterval = 0
        public var battery: UInt8 = 83
        public init() {}
    }

    private final class Peer {
        let connection: NWConnection
        var buffer = Data()
        init(_ c: NWConnection) { connection = c }
    }

    private let queue = DispatchQueue(label: "fake-ptp-camera")
    private var listener: NWListener!
    private var options: Options
    private var files: [File] = []
    private var stores: [UInt32] = [0x0001_0001]
    private var nextHandle: UInt32 = 1
    private var command: Peer?
    private var event: Peer?
    private var peers: [Peer] = []
    private var faults: [(UInt16, Fault)] = []
    private var log: [(code: UInt16, params: [UInt32])] = []
    private var guids: [Data] = []
    private var probes = 0
    private var cancels: [UInt32] = []
    private var shots = 0

    /// Gọi khi có lệnh bấm chụp; mặc định thêm một file NEF.
    public var onCapture: ((FakePTPCamera) -> Void)?

    public init(options: Options = Options()) { self.options = options }

    // MARK: - Điều khiển

    /// - Parameter port: 0 để hệ điều hành chọn cổng.
    @discardableResult
    public func start(port: UInt16 = 0, loopbackOnly: Bool = true, bonjourName: String? = nil) throws -> UInt16 {
        let parameters = NWParameters.tcp
        parameters.allowLocalEndpointReuse = true
        if loopbackOnly { parameters.requiredInterfaceType = .loopback }
        listener = try NWListener(using: parameters, on: port == 0 ? .any : NWEndpoint.Port(rawValue: port)!)
        if let bonjourName { listener.service = .init(name: bonjourName, type: "_ptp._tcp") }
        let ready = DispatchSemaphore(value: 0)
        listener.stateUpdateHandler = { state in
            switch state {
            case .ready, .failed, .cancelled: ready.signal()
            default: break
            }
        }
        listener.newConnectionHandler = { [weak self] c in self?.accept(c) }
        listener.start(queue: queue)
        guard ready.wait(timeout: .now() + 5) == .success, case .ready = listener.state, let p = listener.port else {
            throw NSError(domain: "FakePTPCamera", code: 1, userInfo: [NSLocalizedDescriptionKey: "không mở được cổng"])
        }
        return p.rawValue
    }

    public func stop() {
        // Chờ cổng đóng hẳn: `cancel` trả về trước khi hệ điều hành thôi nhận kết nối.
        let closed = DispatchSemaphore(value: 0)
        queue.sync {
            dropAll()
            guard let listener, listener.state != .cancelled else {
                closed.signal()
                return
            }
            listener.stateUpdateHandler = { if $0 == .cancelled { closed.signal() } }
            listener.cancel()
        }
        _ = closed.wait(timeout: .now() + 2)
    }

    public func update(_ body: @escaping (inout Options) -> Void) { queue.sync { body(&options) } }
    public func dropConnections() { queue.sync { dropAll() } }
    public func inject(_ fault: Fault, on code: UInt16, times: Int = 1) {
        queue.sync { for _ in 0..<times { faults.append((code, fault)) } }
    }

    public var operationLog: [(code: UInt16, params: [UInt32])] { queue.sync { log } }
    public var seenGUIDs: [Data] { queue.sync { guids } }
    public var probeCount: Int { queue.sync { probes } }
    public var cancelled: [UInt32] { queue.sync { cancels } }
    public var hasSession: Bool { queue.sync { command != nil } }

    public func setStores(_ s: [UInt32]) { queue.sync { stores = s } }

    /// Khởi động lại đánh số: máy thật không hứa giữ handle qua các lần kết nối.
    public func renumberHandles() {
        queue.sync {
            var map: [UInt32: UInt32] = [:]
            for i in files.indices {
                map[files[i].handle] = files[i].handle + 5000
                files[i].handle += 5000
            }
            for i in files.indices { files[i].parent = map[files[i].parent] ?? files[i].parent }
            nextHandle += 5000
        }
    }

    @discardableResult
    public func addFolder(_ name: String, storage: UInt32 = 0x0001_0001) -> UInt32 {
        queue.sync { append(name, storage: storage, parent: 0, date: "", data: Data(), thumb: Data(), folder: true) }
    }

    /// - Parameter announce: gửi sự kiện ObjectAdded.
    @discardableResult
    public func add(_ name: String, in folder: UInt32, storage: UInt32 = 0x0001_0001, date: String, data: Data,
                    thumb: Data = Data(), announce: Bool = true) -> UInt32 {
        queue.sync {
            let h = append(name, storage: storage, parent: folder, date: date, data: data, thumb: thumb, folder: false)
            if announce { emit(0x4002, [h]) }
            return h
        }
    }

    public func remove(_ handle: UInt32) { queue.sync { files.removeAll { $0.handle == handle } } }
    public func sendEvent(_ code: UInt16, _ params: [UInt32]) { queue.sync { emit(code, params) } }
    public func sendProbe() { queue.sync { if let event { send(event, packet(13, Data())) } } }
    /// Gửi byte tuỳ ý trên kênh sự kiện, để thử dữ liệu hỏng.
    public func sendRawEvent(_ data: Data) { queue.sync { if let event { send(event, data) } } }

    private func append(_ name: String, storage: UInt32, parent: UInt32, date: String, data: Data, thumb: Data, folder: Bool) -> UInt32 {
        let h = nextHandle
        nextHandle += 1
        files.append(File(handle: h, storage: storage, parent: parent, name: name, date: date, data: data, thumb: thumb, isFolder: folder))
        return h
    }

    // MARK: - Mạng

    private func accept(_ c: NWConnection) {
        let peer = Peer(c)
        peers.append(peer)
        c.start(queue: queue)
        receive(peer)
    }

    private func receive(_ peer: Peer) {
        peer.connection.receive(minimumIncompleteLength: 1, maximumLength: 65536) { [weak self] data, _, done, error in
            guard let self else { return }
            if let data { peer.buffer.append(data) }
            self.drain(peer)
            if done || error != nil {
                peer.connection.cancel()
                self.peers.removeAll { $0 === peer }
                if self.command === peer { self.command = nil }
                if self.event === peer { self.event = nil }
                return
            }
            self.receive(peer)
        }
    }

    private func drain(_ peer: Peer) {
        while peer.buffer.count >= 8 {
            let b = [UInt8](peer.buffer)
            let n = Int(le32(b, 0))
            guard n >= 8, n < 100_000 else { return peer.connection.cancel() }
            guard b.count >= n else { return }
            peer.buffer = Data(b[n...])
            handle(peer, type: le32(b, 4), Array(b[8..<n]))
        }
    }

    private func dropAll() {
        for p in peers { p.connection.cancel() }
        peers = []
        command = nil
        event = nil
    }

    private func send(_ peer: Peer, _ data: Data) {
        guard let n = options.fragment else {
            peer.connection.send(content: data, completion: .idempotent)
            return
        }
        var rest = data
        while !rest.isEmpty {
            let piece = rest.prefix(Int.random(in: 1...n))
            peer.connection.send(content: Data(piece), completion: .idempotent)
            rest = Data(rest.dropFirst(piece.count))
        }
    }

    // MARK: - Giao thức

    private func handle(_ peer: Peer, type: UInt32, _ b: [UInt8]) {
        switch type {
        case 1:
            guids.append(Data(b.prefix(16)))
            if let reason = options.initFail { return send(peer, packet(5, le(reason))) }
            // Máy chỉ phục vụ một điện thoại.
            if command != nil { return send(peer, packet(5, le(UInt32(2)))) }
            command = peer
            send(peer, packet(2, le(UInt32(7)) + Data(repeating: 0xAB, count: 16) + utf16z(options.model) + le(UInt32(0x10000))))
        case 3:
            guard command != nil, le32(b, 0) == 7 else { return send(peer, packet(5, le(UInt32(1)))) }
            event = peer
            send(peer, packet(4, Data()))
        case 6:
            let code = UInt16(b[4]) | UInt16(b[5]) << 8
            let params = stride(from: 10, to: b.count - 3, by: 4).map { le32(b, $0) }
            let run = { [weak self] in _ = self?.operate(peer, code, le32(b, 6), params) }
            if options.latency > 0 { queue.asyncAfter(deadline: .now() + options.latency, execute: run) } else { run() }
        case 11:
            cancels.append(le32(b, 0))
        case 13:
            probes += 1
            if options.answersProbes { send(peer, packet(14, Data())) }
        default:
            break
        }
    }

    private func operate(_ peer: Peer, _ code: UInt16, _ tid: UInt32, _ p: [UInt32]) {
        log.append((code, p))
        var fault: Fault?
        if let i = faults.firstIndex(where: { $0.0 == code }) { fault = faults.remove(at: i).1 }
        switch fault {
        case .respond(let r): return respond(peer, r, tid)
        case .drop: return dropAll()
        case .silence: return
        case .wrongTransaction: return respond(peer, 0x2001, tid + 1000)
        case .hugeLength: return send(peer, le(UInt32(0xFFFF_FFF0)) + le(UInt32(7)) + Data(count: 64))
        case .hugeTotal: return send(peer, packet(9, le(tid) + le(UInt64(1) << 40)))
        default: break
        }
        guard options.operations.contains(code) else { return respond(peer, 0x2005, tid) }

        func reply(_ d: Data, _ params: [UInt32] = []) {
            send(peer, packet(9, le(tid) + le(UInt64(d.count))))
            var rest = d
            if case .dropMidData = fault {
                peer.connection.send(content: packet(10, le(tid) + d.prefix(d.count / 2)), completion: .contentProcessed { [weak self] _ in
                    self?.queue.async { self?.dropAll() }
                })
                return
            }
            if case .truncate = fault { rest = Data(d.prefix(d.count / 2)) }
            while options.dataPacket > 0, rest.count > options.dataPacket {
                send(peer, packet(10, le(tid) + rest.prefix(options.dataPacket)))
                rest = Data(rest.dropFirst(options.dataPacket))
            }
            send(peer, packet(12, le(tid) + rest))
            respond(peer, 0x2001, tid, params)
        }

        let file = p.first.flatMap { h in files.first { $0.handle == h } }
        switch code {
        case 0x1001: reply(deviceInfo())
        case 0x1002, 0x1003: respond(peer, 0x2001, tid)
        case 0x1004: reply(array(stores))
        case 0x1007:
            guard stores.contains(p[0]) else { return respond(peer, 0x2008, tid) }
            reply(array(files.filter { $0.storage == p[0] }.map(\.handle)))
        case 0x1008:
            guard let file else { return respond(peer, 0x2009, tid) }
            reply(objectInfo(file))
        case 0x1009:
            guard let file else { return respond(peer, 0x2009, tid) }
            reply(file.data)
        case 0x100A:
            guard let file, !file.thumb.isEmpty else { return respond(peer, 0x2010, tid) }
            reply(file.thumb)
        case 0x101B:
            guard let file else { return respond(peer, 0x2009, tid) }
            let from = min(Int(p[1]), file.data.count)
            let part = file.data.subdata(in: from..<min(file.data.count, from + Int(p[2])))
            reply(part, [UInt32(part.count)])
        case 0x100E:
            respond(peer, 0x2001, tid)
            if let onCapture { DispatchQueue.global().async { onCapture(self) } }
        case 0x1015:
            switch p[0] {
            case 0x5001: reply(Data([options.battery]))
            case 0x5007: reply(le(UInt16(180)))
            case 0x500D: reply(le(UInt32(50)))
            case 0x500F: reply(le(UInt16(400)))
            // Giống lỗi đã được báo với Z8: khai thuộc tính nhưng hỏi thì từ chối.
            default: respond(peer, 0x2005, tid)
            }
        default: respond(peer, 0x2005, tid)
        }
    }

    private func respond(_ peer: Peer, _ code: UInt16, _ tid: UInt32, _ params: [UInt32] = []) {
        send(peer, packet(7, le(code) + le(tid) + params.reduce(Data()) { $0 + le($1) }))
    }

    private func emit(_ code: UInt16, _ params: [UInt32]) {
        guard options.sendsEvents, let event else { return }
        send(event, packet(8, le(code) + le(UInt32(0xFFFF_FFFF)) + params.reduce(Data()) { $0 + le($1) }))
    }

    private func deviceInfo() -> Data {
        var d = le(UInt16(100)) + le(UInt32(0x0A)) + le(UInt16(100)) + string("") + le(UInt16(0))
        d += array(options.operations) + array(options.sendsEvents ? [UInt16(0x4002), 0x4006] : [])
        d += array([UInt16(0x5001), 0x5007, 0x5008, 0x500D, 0x500F]) + array([UInt16(0x3801)]) + array([UInt16(0x3801), 0x3000])
        return d + string("Nikon Corporation") + string(options.model) + string("V0.00") + string(options.serial)
    }

    private func objectInfo(_ f: File) -> Data {
        var d = le(f.storage) + le(UInt16(f.isFolder ? 0x3001 : f.name.hasSuffix("JPG") ? 0x3801 : 0x3000)) + le(UInt16(0))
        d += le(UInt32(f.data.count)) + le(UInt16(0x3808)) + le(UInt32(f.thumb.count))
        for v in [160, 120, 0, 0, 0] { d += le(UInt32(v)) }
        d += le(f.parent) + le(UInt16(f.isFolder ? 1 : 0)) + le(UInt32(0)) + le(UInt32(0))
        return d + string(f.name) + string(f.date) + string("") + string("")
    }

    // MARK: - Mã hoá, viết riêng cho máy giả

    private func packet(_ type: UInt32, _ body: Data) -> Data { le(UInt32(body.count + 8)) + le(type) + body }
    private func utf16z(_ s: String) -> Data { s.utf16.reduce(Data()) { $0 + le($1) } + le(UInt16(0)) }
    private func string(_ s: String) -> Data { s.isEmpty ? Data([0]) : Data([UInt8(s.utf16.count + 1)]) + utf16z(s) }
    private func array<T: FixedWidthInteger>(_ a: [T]) -> Data {
        var d = le(UInt32(a.count))
        for v in a { d += le(v) }
        return d
    }

    /// Một cú bấm máy trọn vẹn với ảnh tổng hợp. `raw`/`jpeg` chọn định dạng ghi.
    public func shoot(in folder: UInt32, raw: Bool = true, jpeg: Bool = false, sensorBytes: Int = 4 << 20) {
        let n = queue.sync { () -> Int in shots += 1; return shots }
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "yyyyMMdd'T'HHmmss"
        let date = f.string(from: Date())
        let thumb = FakeFiles.jpeg(width: 160, height: 120, seed: n)
        let portrait = n % 4 == 0
        let stem = String(format: "DSC_%04d", n)
        if raw {
            add(stem + ".NEF", in: folder, date: date,
                data: FakeFiles.nef(large: FakeFiles.jpeg(width: 4128, height: 2752, seed: n),
                                    medium: FakeFiles.jpeg(width: 1620, height: 1080, seed: n),
                                    orientation: portrait ? 8 : 1, sensorBytes: sensorBytes), thumb: thumb)
        }
        if jpeg {
            add(stem + ".JPG", in: folder, date: date,
                data: FakeFiles.multiPicture(main: FakeFiles.jpeg(width: 4128, height: 2752, seed: n),
                                             preview: FakeFiles.jpeg(width: 1920, height: 1280, seed: n)), thumb: thumb)
        }
    }
}

private func le<T: FixedWidthInteger>(_ v: T) -> Data { withUnsafeBytes(of: v.littleEndian) { Data($0) } }
private func le32(_ b: [UInt8], _ i: Int) -> UInt32 {
    guard i + 4 <= b.count else { return 0 }
    return UInt32(b[i]) | UInt32(b[i + 1]) << 8 | UInt32(b[i + 2]) << 16 | UInt32(b[i + 3]) << 24
}
