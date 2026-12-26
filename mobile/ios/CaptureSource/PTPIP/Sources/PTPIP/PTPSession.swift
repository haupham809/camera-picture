import Foundation

struct PTPTimings {
    var connect: TimeInterval = 10
    /// Im lặng chừng này giữa một giao dịch thì hỏi thăm bằng ProbeRequest.
    var probeAfter: TimeInterval = 5
    /// Im lặng chừng này mà ProbeRequest cũng không được trả lời thì coi là mất máy.
    var silence: TimeInterval = 15
    /// Trần tuyệt đối, kể cả khi máy vẫn trả lời ProbeRequest: buffer đầy sau một loạt ảnh có
    /// thể giữ máy bận khá lâu.
    var busySilence: TimeInterval = 45
    var drain: TimeInterval = 3
    var busyRetries = 7
    var busyDelay: TimeInterval = 0.15
}

/// Thứ tự phục vụ khi nhiều việc cùng chờ một đường truyền.
enum PTPPriority: Int {
    /// Ảnh mới, thông số, bấm chụp.
    case control = 0
    case preview
    case listing
    /// Tải nguyên bản. Chia khối, nên các việc trên chen được vào giữa hai khối.
    case bulk
}

private final class PTPPacketReader: @unchecked Sendable {
    private let channel: PTPChannel
    private var framer = PTPIPFramer()

    init(_ channel: PTPChannel) { self.channel = channel }

    /// Chỉ một nơi được gọi tại một thời điểm.
    func next() async throws -> PTPIPFrame {
        while true {
            if let frame = try framer.next() { return frame }
            framer.push(try await channel.receive())
        }
    }
}

/// Một phiên PTP/IP: hai kênh TCP, mỗi lúc đúng một giao dịch.
///
/// Mọi lỗi làm lệch luồng byte đều đóng cả phiên. Cố đọc tiếp sau một gói hỏng là có thể
/// ghép nhầm byte của ảnh này vào ảnh khác.
actor PTPSession {
    private static let cancelThreshold = 2 << 20

    typealias Dial = @Sendable () async throws -> PTPChannel

    nonisolated let events: AsyncStream<PTPEvent>
    private let eventSink: AsyncStream<PTPEvent>.Continuation

    private let command: PTPChannel
    private let event: PTPChannel
    private let reader: PTPPacketReader
    private let eventReader: PTPPacketReader
    private let timings: PTPTimings
    private let log: PTPLog

    private var transaction: UInt32 = 0
    private(set) var failure: PTPError?
    private var lastActivity = Date()
    private var lastProbeReply = Date.distantPast
    private var eventLoop: Task<Void, Never>?

    private struct Waiter {
        let id: UInt64
        let priority: Int
        let resume: CheckedContinuation<Void, Error>
    }
    private var occupied = false
    private var waiters: [Waiter] = []
    private var nextWaiter: UInt64 = 0

    private init(command: PTPChannel, event: PTPChannel, reader: PTPPacketReader, eventReader: PTPPacketReader,
                 timings: PTPTimings, log: PTPLog) {
        self.command = command
        self.event = event
        self.reader = reader
        self.eventReader = eventReader
        self.timings = timings
        self.log = log
        var sink: AsyncStream<PTPEvent>.Continuation!
        // Có trần: sự kiện bị bỏ vẫn được bù bằng lần đối chiếu danh sách ảnh kế tiếp.
        events = AsyncStream(bufferingPolicy: .bufferingNewest(1000)) { sink = $0 }
        eventSink = sink
    }

    // MARK: - Mở và đóng

    /// Bắt tay hai kênh. Kênh sự kiện chỉ mở được sau khi có số kết nối từ kênh lệnh.
    static func open(dial: Dial, guid: UUID, name: String, timings: PTPTimings = PTPTimings(),
                     log: PTPLog = PTPLog()) async throws -> PTPSession {
        let command = try await dial()
        var event: PTPChannel?
        do {
            let reader = PTPPacketReader(command)
            let first = try await handshake(command, reader, .initCommand(guid: guid, name: name), timings)
            guard case .initCommandAck(let connection, _) = first else {
                throw PTPError.malformed("trả lời bắt tay không đúng loại")
            }
            log.add("bắt tay kênh lệnh xong, kết nối số \(connection)")

            let eventChannel = try await dial()
            event = eventChannel
            let eventReader = PTPPacketReader(eventChannel)
            guard case .initEventAck = try await handshake(eventChannel, eventReader, .initEvent(connection: connection), timings) else {
                throw PTPError.malformed("trả lời bắt tay kênh sự kiện không đúng loại")
            }
            log.add("bắt tay kênh sự kiện xong")

            let session = PTPSession(command: command, event: eventChannel, reader: reader,
                                     eventReader: eventReader, timings: timings, log: log)
            await session.startEvents()
            do {
                // OpenSession bắt buộc mang mã giao dịch 0 (ISO 15740).
                _ = try await session.run(PTPOperation.openSession, [1])
            } catch PTPError.response(PTPResponseCode.sessionAlreadyOpen) {
                log.add("máy báo phiên đã mở sẵn, dùng tiếp")
            }
            return session
        } catch {
            command.close()
            event?.close()
            log.add("không mở được phiên: \(error)")
            throw error
        }
    }

    private static func handshake(_ channel: PTPChannel, _ reader: PTPPacketReader, _ request: PTPIPRequest,
                                  _ timings: PTPTimings) async throws -> PTPIPFrame {
        // Máy có thể đang chờ người dùng xác nhận trên màn hình, nên chờ lâu hơn một lệnh thường.
        let watchdog = Task {
            try await Task.sleep(nanoseconds: UInt64(timings.busySilence * 1e9))
            channel.close()
        }
        defer { watchdog.cancel() }
        try await channel.send(request.encoded())
        let frame = try await reader.next()
        // Ba lý do theo CIPA DC-005: 1 từ chối thiết bị, 2 đang bận, 3 không nói rõ.
        if case .initFail(let reason) = frame {
            switch reason {
            case 1: throw PTPError.rejected
            case 2: throw PTPError.hostBusy
            default: throw PTPError.initFailed(reason)
            }
        }
        return frame
    }

    /// Đóng tử tế để máy nhả phiên ngay; máy không trả lời thì vẫn đóng.
    func close() async {
        if failure == nil {
            let watchdog = Task { [command, timings] in
                try await Task.sleep(nanoseconds: UInt64(timings.drain * 1e9))
                command.close()
            }
            _ = try? await run(PTPOperation.closeSession, [], priority: .control)
            watchdog.cancel()
        }
        fail(.cancelled)
    }

    private func fail(_ error: PTPError) {
        guard failure == nil else { return }
        failure = error
        log.add("phiên kết thúc: \(error)")
        command.close()
        event.close()
        eventLoop?.cancel()
        eventSink.finish()
        let pending = waiters
        waiters = []
        for w in pending { w.resume.resume(throwing: error) }
    }

    // MARK: - Giao dịch

    /// Chạy một thao tác chỉ nhận dữ liệu.
    ///
    /// - Parameter sink: nhận dữ liệu từng mảnh thay vì gom vào `PTPReply.data`.
    func run(_ code: UInt16, _ params: [UInt32] = [], priority: PTPPriority = .control,
             maxBytes: Int = 8 << 20, sink: ((Data) throws -> Void)? = nil) async throws -> PTPReply {
        var attempt = 0
        while true {
            do {
                try await acquire(priority)
                defer { release() }
                return try await perform(code, params, maxBytes: maxBytes, sink: sink)
            } catch PTPError.response(PTPResponseCode.deviceBusy) where attempt < timings.busyRetries {
                // Nhả đường truyền trong lúc chờ: việc khác có thể vẫn làm được.
                let delay = timings.busyDelay * pow(2, Double(min(attempt, 4)))
                attempt += 1
                log.add("máy bận \(PTPLog.hex(code)), thử lại lần \(attempt)")
                do { try await Task.sleep(nanoseconds: UInt64(delay * 1e9)) } catch { throw PTPError.cancelled }
            }
        }
    }

    private func perform(_ code: UInt16, _ params: [UInt32], maxBytes: Int,
                         sink: ((Data) throws -> Void)?) async throws -> PTPReply {
        if let failure { throw failure }
        if Task.isCancelled { throw PTPError.cancelled }
        let id = transaction
        // 0 dành cho OpenSession, 0xFFFFFFFF không hợp lệ.
        transaction = transaction >= UInt32.max - 1 ? 1 : transaction + 1

        var tx = PTPTransaction(id: id, maxBytes: maxBytes)
        var reply = PTPReply()
        var abandoned: Error?
        let began = Date()
        lastActivity = began
        let watchdog = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: UInt64(min(1, (self?.timings.probeAfter ?? 1) / 2) * 1e9))
                if Task.isCancelled { return }
                await self?.checkSilence()
            }
        }
        defer { watchdog.cancel() }
        var drain: Task<Void, Error>?
        defer { drain?.cancel() }

        do {
            try await command.send(PTPIPRequest.operation(code: code, transaction: id, params: params).encoded())
            while true {
                let frame = try await reader.next()
                lastActivity = Date()
                if case .event(let e) = frame { eventSink.yield(e) }
                let step = try tx.consume(frame)
                if case .finished(let response, let out) = step {
                    log.add("\(PTPLog.hex(code)) → \(PTPLog.hex(response)) \(tx.received) byte \(Int(Date().timeIntervalSince(began) * 1000)) ms")
                    if let abandoned { throw abandoned }
                    guard response == PTPResponseCode.ok else { throw PTPError.response(response) }
                    reply.params = out
                    return reply
                }
                guard abandoned == nil else { continue }
                if case .data(let bytes) = step {
                    if let sink {
                        do { try sink(bytes) } catch { abandoned = error }
                    } else {
                        reply.data.append(bytes)
                    }
                }
                if Task.isCancelled { abandoned = PTPError.cancelled }
                // Phần còn lại ngắn thì nhận nốt: rẻ và chắc hơn là huỷ.
                if abandoned != nil, tx.remaining > Self.cancelThreshold {
                    // GIẢ ĐỊNH: gói Cancel đi trên kênh sự kiện, vì kênh lệnh đang đầy dữ liệu
                    // chiều ngược lại. Máy không hiểu cũng không sao: đọc bỏ trong ít giây rồi
                    // đóng phiên.
                    try? await event.send(PTPIPRequest.cancel(transaction: id).encoded())
                    drain = Task { [command, timings] in
                        try await Task.sleep(nanoseconds: UInt64(timings.drain * 1e9))
                        command.close()
                    }
                }
            }
        } catch let error as PTPError {
            if error.isFatal { fail(error) }
            // Watchdog đóng kênh thì `failure` mang lý do thật ("quá giờ"), còn lỗi ở đây chỉ là
            // hệ quả ("kênh đã đóng").
            throw abandoned ?? failure ?? error
        }
    }

    private func checkSilence() async {
        guard failure == nil else { return }
        let now = Date()
        let silent = now.timeIntervalSince(lastActivity)
        guard silent >= timings.probeAfter else { return }
        let alive = lastProbeReply > lastActivity && now.timeIntervalSince(lastProbeReply) < timings.silence
        if silent >= timings.busySilence || (silent >= timings.silence && !alive) {
            fail(.timedOut)
            return
        }
        try? await event.send(PTPIPRequest.probeRequest.encoded())
    }

    // MARK: - Kênh sự kiện

    private func startEvents() {
        eventLoop = Task { [weak self, eventReader] in
            while !Task.isCancelled {
                do {
                    let frame = try await eventReader.next()
                    await self?.handle(frame)
                } catch {
                    await self?.fail((error as? PTPError) ?? .connectionLost("\(error)"))
                    return
                }
            }
        }
    }

    private func handle(_ frame: PTPIPFrame) async {
        switch frame {
        case .event(let e):
            log.add("sự kiện \(PTPLog.hex(e.code))")
            eventSink.yield(e)
        case .probeRequest:
            try? await event.send(PTPIPRequest.probeResponse.encoded())
        case .probeResponse:
            lastProbeReply = Date()
        default:
            fail(.malformed("gói lạ trên kênh sự kiện"))
        }
    }

    // MARK: - Xếp hàng

    private func acquire(_ priority: PTPPriority) async throws {
        if let failure { throw failure }
        if Task.isCancelled { throw PTPError.cancelled }
        if !occupied {
            occupied = true
            return
        }
        let id = nextWaiter
        nextWaiter += 1
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in
                if Task.isCancelled { return c.resume(throwing: PTPError.cancelled) }
                waiters.append(Waiter(id: id, priority: priority.rawValue, resume: c))
            }
        } onCancel: {
            Task { await self.abandon(id) }
        }
    }

    private func abandon(_ id: UInt64) {
        guard let i = waiters.firstIndex(where: { $0.id == id }) else { return }
        waiters.remove(at: i).resume.resume(throwing: PTPError.cancelled)
    }

    /// Trao thẳng cho người chờ kế tiếp, không nhả ra rồi giành lại: nhả ra thì khối tải kế
    /// tiếp có thể chen trước preview đang chờ.
    private func release() {
        guard let next = waiters.enumerated().min(by: {
            ($0.element.priority, $0.element.id) < ($1.element.priority, $1.element.id)
        }) else {
            occupied = false
            return
        }
        waiters.remove(at: next.offset).resume.resume()
    }
}
