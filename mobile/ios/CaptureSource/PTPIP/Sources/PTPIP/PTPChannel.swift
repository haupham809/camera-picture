import Foundation
import Network

/// Một luồng byte hai chiều. Tách khỏi Network.framework để phiên PTP kiểm thử được với mọi
/// kiểu cắt gói và mọi kiểu đứt.
protocol PTPChannel: AnyObject, Sendable {
    func send(_ data: Data) async throws
    /// Ít nhất một byte. Ném lỗi khi kênh đã đóng.
    func receive() async throws -> Data
    /// Gọi được nhiều lần. Lời gọi `receive` đang chờ phải kết thúc bằng lỗi.
    func close()
}

final class NWChannel: PTPChannel, @unchecked Sendable {
    private let connection: NWConnection
    private let queue = DispatchQueue(label: "vn.pth.camera.ptpip.channel")

    private init(_ connection: NWConnection) { self.connection = connection }

    static func open(_ endpoint: NWEndpoint, timeout: TimeInterval) async throws -> NWChannel {
        let tcp = NWProtocolTCP.Options()
        tcp.noDelay = true // lệnh PTP là các gói vài chục byte, chờ gom là chậm mỗi lượt
        tcp.enableKeepalive = true
        tcp.keepaliveIdle = 10
        let parameters = NWParameters(tls: nil, tcp: tcp)
        // Wi-Fi của máy ảnh không có Internet, nên iOS có thể chuyển sang mạng di động.
        parameters.prohibitedInterfaceTypes = [.cellular]
        let channel = NWChannel(NWConnection(to: endpoint, using: parameters))
        try await channel.start(timeout: timeout)
        return channel
    }

    private func start(timeout: TimeInterval) async throws {
        let connection = self.connection
        let queue = self.queue
        try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in
            // Chỉ đụng tới trên `queue`.
            nonisolated(unsafe) var waiting: CheckedContinuation<Void, Error>? = c
            @Sendable func finish(_ result: Result<Void, Error>) {
                guard let w = waiting else { return }
                waiting = nil
                if case .failure = result { connection.cancel() }
                w.resume(with: result)
            }
            connection.stateUpdateHandler = { state in
                switch state {
                case .ready:
                    finish(.success(()))
                case .waiting(let error), .failed(let error):
                    finish(.failure(Self.map(error, path: connection.currentPath)))
                case .cancelled:
                    finish(.failure(PTPError.unreachable("đã huỷ")))
                default:
                    break
                }
            }
            connection.start(queue: queue)
            queue.asyncAfter(deadline: .now() + timeout) {
                finish(.failure(PTPError.unreachable("quá \(Int(timeout)) giây không trả lời")))
            }
        }
    }

    /// iOS không có API hỏi thẳng quyền "Mạng cục bộ"; bị từ chối chỉ lộ ra ở đây.
    /// CHƯA thử trên điện thoại thật: simulator không áp quyền này.
    static func map(_ error: NWError, path: NWPath?) -> PTPError {
        if path?.unsatisfiedReason == .localNetworkDenied || isPolicyDenied(error) { return .localNetworkDenied }
        return .unreachable("\(error)")
    }

    static func isPolicyDenied(_ error: NWError) -> Bool {
        if case .dns(let code) = error { return code == -65570 } // kDNSServiceErr_PolicyDenied
        return false
    }

    func send(_ data: Data) async throws {
        try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in
            connection.send(content: data, completion: .contentProcessed { error in
                if let error { c.resume(throwing: PTPError.connectionLost("\(error)")) } else { c.resume() }
            })
        }
    }

    func receive() async throws -> Data {
        try await withCheckedThrowingContinuation { (c: CheckedContinuation<Data, Error>) in
            connection.receive(minimumIncompleteLength: 1, maximumLength: 256 << 10) { data, _, _, error in
                if let data, !data.isEmpty {
                    c.resume(returning: data)
                } else {
                    c.resume(throwing: PTPError.connectionLost(error.map { "\($0)" } ?? "máy ảnh đóng kết nối"))
                }
            }
        }
    }

    func close() { connection.cancel() }
}
