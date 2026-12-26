import Foundation

/// Nhật ký kết nối để người dùng gửi đi khi máy ảnh không chạy.
///
/// KHÔNG ghi: nội dung ảnh, tên file, số serial, tên iPhone. Chỉ có mã lệnh, mã trả lời, kích
/// thước và thời gian.
final class PTPLog: @unchecked Sendable {
    static let limit = 4000

    private let lock = NSLock()
    private var lines: [String] = []
    private let format: DateFormatter = {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "HH:mm:ss.SSS"
        return f
    }()

    func add(_ line: String) {
        lock.lock()
        defer { lock.unlock() }
        // Cắt theo khối: bỏ từng dòng một ở đầu mảng là O(n) cho MỖI dòng mới.
        if lines.count >= Self.limit + 500 { lines.removeFirst(500) }
        lines.append("\(format.string(from: Date())) \(line)")
    }

    func text() -> String {
        lock.lock()
        defer { lock.unlock() }
        return lines.suffix(Self.limit).joined(separator: "\n")
    }

    static func hex(_ v: UInt16) -> String { String(format: "0x%04X", v) }
    static func hex(_ v: UInt32) -> String { String(format: "0x%08X", v) }
}
