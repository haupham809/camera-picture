import Foundation

/// Đọc số little-endian từ dữ liệu của máy ảnh. Mọi lần đọc đều kiểm tra giới hạn: độ dài
/// và số phần tử đến từ mạng, nên không được dùng để cấp phát trước khi đối chiếu với số
/// byte thật sự có.
struct PTPReader {
    private let bytes: [UInt8]
    private(set) var offset = 0

    init(_ data: Data) { bytes = [UInt8](data) }

    var remaining: Int { bytes.count - offset }

    mutating func integer<T: FixedWidthInteger>(_: T.Type = T.self) throws -> T {
        let n = T.bitWidth / 8
        guard remaining >= n else { throw PTPError.malformed("thiếu \(n) byte ở vị trí \(offset)") }
        var v: T = 0
        for i in (0..<n).reversed() { v = (v << 8) | T(truncatingIfNeeded: bytes[offset + i]) }
        offset += n
        return v
    }

    mutating func u8() throws -> UInt8 {
        guard remaining >= 1 else { throw PTPError.malformed("thiếu 1 byte ở vị trí \(offset)") }
        defer { offset += 1 }
        return bytes[offset]
    }

    mutating func u16() throws -> UInt16 { try integer() }
    mutating func u32() throws -> UInt32 { try integer() }
    mutating func u64() throws -> UInt64 { try integer() }

    mutating func data(_ n: Int) throws -> Data {
        guard n >= 0, remaining >= n else { throw PTPError.malformed("thiếu \(n) byte ở vị trí \(offset)") }
        defer { offset += n }
        return Data(bytes[offset..<offset + n])
    }

    /// Chuỗi PTP: một byte đếm số đơn vị UTF-16, tính cả ký tự kết thúc.
    mutating func string() throws -> String {
        let count = Int(try u8())
        var units: [UInt16] = []
        for _ in 0..<count { units.append(try u16()) }
        if let end = units.firstIndex(of: 0) { units.removeSubrange(end...) }
        return String(decoding: units, as: UTF16.self)
    }

    /// Mảng PTP: UInt32 số phần tử rồi tới các phần tử.
    mutating func array<T: FixedWidthInteger>(_: T.Type = T.self) throws -> [T] {
        let count = Int(try u32())
        guard count <= remaining / (T.bitWidth / 8) else {
            throw PTPError.malformed("mảng khai \(count) phần tử, chỉ còn \(remaining) byte")
        }
        var out: [T] = []
        out.reserveCapacity(count)
        for _ in 0..<count { out.append(try integer()) }
        return out
    }
}

extension Data {
    mutating func appendLE<T: FixedWidthInteger>(_ value: T) {
        Swift.withUnsafeBytes(of: value.littleEndian) { append(contentsOf: $0) }
    }
}
