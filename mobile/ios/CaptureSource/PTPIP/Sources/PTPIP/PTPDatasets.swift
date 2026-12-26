import Foundation

struct PTPDeviceInfo: Equatable {
    var operations: Set<UInt16> = []
    var events: Set<UInt16> = []
    var properties: Set<UInt16> = []
    var manufacturer = ""
    var model = ""
    var version = ""
    var serial = ""

    init(_ data: Data) throws {
        var r = PTPReader(data)
        _ = try r.u16() // phiên bản PTP
        _ = try r.u32() // id phần mở rộng của hãng
        _ = try r.u16()
        _ = try r.string()
        _ = try r.u16() // chế độ hoạt động
        operations = Set(try r.array(UInt16.self))
        events = Set(try r.array(UInt16.self))
        properties = Set(try r.array(UInt16.self))
        _ = try r.array(UInt16.self) // định dạng khi chụp
        _ = try r.array(UInt16.self) // định dạng ảnh
        manufacturer = try r.string()
        model = try r.string()
        version = try r.string()
        serial = try r.string()
    }
}

struct PTPStorageInfo: Equatable {
    let storageType: UInt16
    let maxCapacity: UInt64
    let freeSpace: UInt64
    let description: String

    init(_ data: Data) throws {
        var r = PTPReader(data)
        storageType = try r.u16()
        _ = try r.u16() // kiểu hệ thống file
        _ = try r.u16() // quyền truy cập
        maxCapacity = try r.u64()
        freeSpace = try r.u64()
        _ = try r.u32() // số ảnh còn chụp được
        description = try r.string()
    }
}

struct PTPObjectInfo: Equatable {
    let storage: UInt32
    let format: UInt16
    let size: UInt32
    let parent: UInt32
    let filename: String
    /// Nguyên văn chuỗi của máy: `YYYYMMDDThhmmss`, có thể kèm phần mười giây và múi giờ.
    let captureDate: String
    let modificationDate: String

    init(_ data: Data) throws {
        var r = PTPReader(data)
        storage = try r.u32()
        format = try r.u16()
        _ = try r.u16() // bảo vệ
        size = try r.u32()
        _ = try r.data(2 + 4 * 6) // ảnh thu nhỏ (2+4+4+4) và kích thước ảnh (4+4+4)
        parent = try r.u32()
        _ = try r.data(2 + 4 + 4) // kiểu thư mục, mô tả, số thứ tự
        filename = try r.string()
        captureDate = try r.string()
        modificationDate = r.remaining > 0 ? try r.string() : ""
    }
}

enum PTPDate {
    /// Đổi giờ PTP sang ISO 8601.
    ///
    /// Máy ảnh thường không ghi múi giờ; lúc đó coi đồng hồ máy cùng múi giờ với điện thoại,
    /// vì máy chủ và JavaScript đều cần một thời điểm tuyệt đối.
    static func iso8601(_ raw: String, zone: TimeZone = .current) -> String? {
        let c = Array(raw.utf8)
        guard c.count >= 15, c[8] == UInt8(ascii: "T") else { return nil }
        func number(_ from: Int, _ n: Int) -> Int? {
            var v = 0
            for b in c[from..<from + n] {
                guard (48...57).contains(b) else { return nil }
                v = v * 10 + Int(b - 48)
            }
            return v
        }
        guard let y = number(0, 4), let mo = number(4, 2), let d = number(6, 2),
              let h = number(9, 2), let mi = number(11, 2), let s = number(13, 2) else { return nil }

        var used = zone
        let tail = raw.dropFirst(15).drop { $0 == "." || $0.isNumber }
        if tail.first == "Z" {
            used = TimeZone(secondsFromGMT: 0)!
        } else if let sign = tail.first, sign == "+" || sign == "-" {
            let digits = tail.dropFirst().filter(\.isNumber)
            guard digits.count == 4, let hhmm = Int(digits),
                  let z = TimeZone(secondsFromGMT: (hhmm / 100 * 60 + hhmm % 100) * (sign == "-" ? -60 : 60))
            else { return nil }
            used = z
        }

        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = used
        let parts = DateComponents(calendar: calendar, timeZone: used, year: y, month: mo, day: d,
                                   hour: h, minute: mi, second: s)
        guard y >= 1970, parts.isValidDate, let date = parts.date else { return nil }
        let f = ISO8601DateFormatter()
        f.timeZone = used
        return f.string(from: date)
    }
}
