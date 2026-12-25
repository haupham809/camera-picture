import Foundation

struct PTPReply: Equatable {
    var params: [UInt32] = []
    var data = Data()
}

/// Máy trạng thái của MỘT giao dịch chỉ nhận dữ liệu: [StartData → Data* → EndData] → Response.
struct PTPTransaction {
    enum Step: Equatable {
        case wait
        case data(Data)
        case finished(code: UInt16, params: [UInt32])
    }

    private enum Phase { case idle, receiving, received, done }

    let id: UInt32
    /// Trần do phía gọi đặt: máy khai bao nhiêu cũng không được vượt.
    let maxBytes: Int
    private var phase = Phase.idle
    private var total: UInt64?
    private(set) var received = 0

    /// `.max` khi máy chưa khai tổng độ dài.
    var remaining: Int { total.map { Int($0) - received } ?? .max }

    init(id: UInt32, maxBytes: Int) {
        self.id = id
        self.maxBytes = maxBytes
    }

    mutating func consume(_ frame: PTPIPFrame) throws -> Step {
        switch frame {
        case .startData(let t, let size):
            guard try matches(t) else { return .wait }
            guard phase == .idle else { throw PTPError.malformed("StartData lặp lại") }
            phase = .receiving
            // Toàn bit 1 nghĩa là máy chưa biết tổng độ dài.
            if size != .max, size != UInt64(UInt32.max) {
                guard size <= UInt64(maxBytes) else { throw PTPError.malformed("máy khai \(size) byte, trần \(maxBytes)") }
                total = size
            }
            return .wait
        case .data(let t, let bytes):
            guard try matches(t) else { return .wait }
            guard phase == .receiving else { throw PTPError.malformed("dữ liệu ngoài pha dữ liệu") }
            received += bytes.count
            guard received <= maxBytes, UInt64(received) <= total ?? .max else {
                throw PTPError.malformed("nhận quá số byte đã khai")
            }
            return bytes.isEmpty ? .wait : .data(bytes)
        case .endData(let t):
            guard try matches(t) else { return .wait }
            guard phase == .receiving else { throw PTPError.malformed("EndData ngoài pha dữ liệu") }
            phase = .received
            return .wait
        case .response(let code, let t, let params):
            guard try matches(t) else { return .wait }
            let cut = phase == .receiving || (total.map { UInt64(received) != $0 } ?? false)
            phase = .done
            // Máy báo lỗi giữa chừng là chuyện hợp lệ; báo OK mà thiếu byte thì không.
            if code == PTPResponseCode.ok, cut { throw PTPError.truncated }
            return .finished(code: code, params: params)
        case .event, .probeRequest, .probeResponse:
            return .wait
        case .initCommandAck, .initEventAck, .initFail:
            throw PTPError.malformed("gói bắt tay giữa phiên")
        }
    }

    /// Gói của giao dịch TRƯỚC (đã huỷ) được phép về muộn và bị bỏ qua. Số lớn hơn thì không
    /// thể có: app chưa từng gửi nó, tức là luồng đã lệch.
    private func matches(_ t: UInt32) throws -> Bool {
        if t == id { return true }
        if t < id { return false }
        throw PTPError.malformed("mã giao dịch \(t), đang chờ \(id)")
    }
}
