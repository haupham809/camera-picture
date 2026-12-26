import Foundation

/// Gói PTP/IP mà app gửi đi (CIPA DC-005).
///
/// Mỗi gói: UInt32 tổng độ dài, UInt32 loại, rồi phần thân. Tất cả little-endian.
enum PTPIPRequest {
    case initCommand(guid: UUID, name: String)
    case initEvent(connection: UInt32)
    case operation(code: UInt16, transaction: UInt32, params: [UInt32])
    case cancel(transaction: UInt32)
    case probeRequest
    case probeResponse

    func encoded() -> Data {
        var body = Data()
        let type: UInt32
        switch self {
        case .initCommand(let guid, let name):
            type = 1
            Swift.withUnsafeBytes(of: guid.uuid) { body.append(contentsOf: $0) }
            // Trần 40 ký tự: tên thiết bị trong PTP là chuỗi ngắn, và tên iPhone do người
            // dùng đặt có thể dài tuỳ ý.
            for unit in name.prefix(39).utf16 where unit != 0 { body.appendLE(unit) }
            body.appendLE(UInt16(0))
            body.appendLE(UInt32(0x0001_0000)) // phiên bản giao thức 1.0
        case .initEvent(let connection):
            type = 3
            body.appendLE(connection)
        case .operation(let code, let transaction, let params):
            type = 6
            body.appendLE(UInt32(1)) // không có pha dữ liệu gửi đi
            body.appendLE(code)
            body.appendLE(transaction)
            for p in params.prefix(5) { body.appendLE(p) }
        case .cancel(let transaction):
            type = 11
            body.appendLE(transaction)
        case .probeRequest: type = 13
        case .probeResponse: type = 14
        }
        var out = Data()
        out.appendLE(UInt32(body.count + 8))
        out.appendLE(type)
        out.append(body)
        return out
    }
}

struct PTPEvent: Equatable {
    let code: UInt16
    let params: [UInt32]
}

/// Thứ bộ tách gói trả ra.
///
/// Gói dữ liệu đi ra từng mảnh chứ không đợi đủ gói: máy được phép gửi cả file 60 MB trong
/// MỘT gói, và gom đủ rồi mới trả là giữ cả file trong RAM.
enum PTPIPFrame: Equatable {
    case initCommandAck(connection: UInt32, name: String)
    case initEventAck
    case initFail(reason: UInt32)
    case response(code: UInt16, transaction: UInt32, params: [UInt32])
    case event(PTPEvent)
    case startData(transaction: UInt32, total: UInt64)
    case data(transaction: UInt32, bytes: Data)
    /// Gói EndData đã hết; các byte của nó đã đi ra qua `data`.
    case endData(transaction: UInt32)
    case probeRequest
    case probeResponse
}

/// Tách luồng byte TCP thành gói. TCP không giữ ranh giới gói: một lần nhận có thể là nửa
/// gói hoặc ba gói rưỡi.
struct PTPIPFramer {
    /// Các gói điều khiển thật chỉ vài chục byte.
    static let maxControlLength = 4096

    private var buffer = Data()
    private var open: (transaction: UInt32, left: Int, isEnd: Bool)?

    var bufferedBytes: Int { buffer.count }

    mutating func push(_ data: Data) { buffer.append(data) }

    /// `nil` khi cần thêm byte. Ném lỗi thì luồng này bỏ đi, không đọc tiếp được nữa.
    mutating func next() throws -> PTPIPFrame? {
        if let frame = openDataFrame() { return frame }
        if open != nil { return nil }

        guard buffer.count >= 8 else { return nil }
        var header = PTPReader(buffer.prefix(8))
        let length = Int(try header.u32())
        let type = try header.u32()
        guard length >= 8 else { throw PTPError.malformed("gói dài \(length) byte") }

        if type == 10 || type == 12 {
            guard length >= 12 else { throw PTPError.malformed("gói dữ liệu dài \(length) byte") }
            guard buffer.count >= 12 else { return nil }
            var r = PTPReader(buffer.prefix(12).suffix(4))
            open = (try r.u32(), length - 12, type == 12)
            drop(12)
            return try next()
        }

        guard length <= Self.maxControlLength else {
            throw PTPError.malformed("gói loại \(type) khai \(length) byte")
        }
        guard buffer.count >= length else { return nil }
        let body = PTPReader(buffer.prefix(length).dropFirst(8))
        drop(length)
        return try Self.parse(type: type, body)
    }

    private mutating func openDataFrame() -> PTPIPFrame? {
        guard var o = open else { return nil }
        if o.left > 0 {
            guard !buffer.isEmpty else { return nil }
            let bytes = Data(buffer.prefix(o.left))
            drop(bytes.count)
            o.left -= bytes.count
            open = o.left == 0 && !o.isEnd ? nil : o
            return .data(transaction: o.transaction, bytes: bytes)
        }
        open = nil
        return o.isEnd ? .endData(transaction: o.transaction) : .data(transaction: o.transaction, bytes: Data())
    }

    private mutating func drop(_ n: Int) {
        // Chép phần còn lại thay vì removeFirst: Data cắt lát giữ nguyên chỉ số và vùng nhớ cũ.
        buffer = Data(buffer.dropFirst(n))
    }

    private static func parse(type: UInt32, _ body: PTPReader) throws -> PTPIPFrame {
        var r = body
        switch type {
        case 2:
            let connection = try r.u32()
            _ = try r.data(16)
            var units: [UInt16] = []
            while r.remaining >= 2 {
                let u = try r.u16()
                if u == 0 { break }
                units.append(u)
            }
            return .initCommandAck(connection: connection, name: String(decoding: units, as: UTF16.self))
        case 4: return .initEventAck
        case 5: return .initFail(reason: r.remaining >= 4 ? try r.u32() : 0)
        case 7:
            let code = try r.u16()
            let transaction = try r.u32()
            return .response(code: code, transaction: transaction, params: try params(&r, 5))
        case 8:
            let code = try r.u16()
            _ = try r.u32()
            return .event(PTPEvent(code: code, params: try params(&r, 3)))
        case 9:
            let transaction = try r.u32()
            // Đặc tả ghi UInt64; tài liệu cũ của gPhoto mô tả máy chỉ gửi UInt32.
            let total = r.remaining >= 8 ? try r.u64() : UInt64(try r.u32())
            return .startData(transaction: transaction, total: total)
        case 13: return .probeRequest
        case 14: return .probeResponse
        default: throw PTPError.malformed("loại gói lạ \(type)")
        }
    }

    private static func params(_ r: inout PTPReader, _ limit: Int) throws -> [UInt32] {
        var out: [UInt32] = []
        while r.remaining >= 4, out.count < limit { out.append(try r.u32()) }
        return out
    }
}
