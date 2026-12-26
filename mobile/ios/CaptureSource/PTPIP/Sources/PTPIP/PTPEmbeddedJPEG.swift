import Foundation

/// Tìm JPEG mà máy ảnh nhúng sẵn trong file còn nằm trên thẻ, chỉ đọc phần cấu trúc.
///
/// Cùng cách làm và cùng các giới hạn với backend/internal/imaging/rawpreview, nhưng đọc qua
/// mạng của máy ảnh: mỗi trang là một lượt hỏi. Vì vậy ở đây chọn tấm VỪA ĐỦ để xem, còn máy
/// chủ chọn tấm lớn nhất để xuất.
///
/// Mọi offset và số đếm trong file đều bị coi là thù địch.
struct PTPEmbeddedJPEG: Equatable {
    var offset: Int
    var length: Int
    var width: Int
    var height: Int
    /// EXIF 1…8 lấy từ file RAW; 1 nếu không ghi. JPEG nhúng trong RAW thường không tự mang thẻ này.
    var orientation = 1

    var longEdge: Int { max(width, height) }

    /// Đọc đúng `length` byte tại `offset`.
    typealias Read = (_ offset: Int, _ length: Int) async throws -> Data

    /// Đủ nét cho màn hình điện thoại khi xem toàn khung.
    static let wantedLongEdge = 1600
    static let maxBytes = 24 << 20

    /// `nil` khi file không có JPEG nhúng nào dùng được. Chỉ ném lỗi của `read`.
    static func find(size: Int, read: @escaping Read) async throws -> PTPEmbeddedJPEG? {
        let s = Scanner(size: size, read: read)
        guard let head = try await s.bytes(0, 12) else { return nil }
        if head[0] == 0xFF, head[1] == 0xD8 {
            try await s.multiPicture()
        } else {
            try await s.tiff(base: 0, images: true)
        }
        // Nhỏ nhất trong số đủ nét; không có tấm nào đủ nét thì lấy tấm lớn nhất.
        let enough = s.found.filter { $0.longEdge >= wantedLongEdge }.min { $0.length < $1.length }
        guard var best = enough ?? s.found.max(by: { $0.longEdge < $1.longEdge }) else { return nil }
        best.orientation = s.orientation
        return best
    }

    /// Kích thước và hướng của một JPEG hoàn chỉnh đang có trong bộ nhớ.
    static func dimensions(of jpeg: Data) async -> (width: Int, height: Int)? {
        let s = Scanner(size: jpeg.count) { off, n in jpeg.subdata(in: jpeg.startIndex + off..<jpeg.startIndex + off + n) }
        return try? await s.jpegSize(0, jpeg.count)
    }

    /// Gắn thẻ hướng ảnh vào JPEG nhúng chưa ghi hướng, để tấm chụp dọc không hiện nằm ngang.
    static func tagging(_ jpeg: Data, orientation: Int) async -> Data {
        guard (2...8).contains(orientation), jpeg.count > 4 else { return jpeg }
        let b = [UInt8](jpeg.prefix(128 << 10))
        // Khối EXIF không nói gì về hướng thì bỏ đi: để hai khối EXIF thì mỗi nơi đọc một kiểu.
        var end = 2, p = 2, cut: Range<Int>?
        while p + 10 <= b.count, b[p] == 0xFF, b[p + 1] >= 0xE0, b[p + 1] <= 0xEF {
            end = p + 2 + max(2, Int(b[p + 2]) << 8 | Int(b[p + 3]))
            if b[p + 1] == 0xE1, Array(b[p + 4..<p + 8]) == Array("Exif".utf8) {
                guard end <= jpeg.count else { return jpeg }
                let s = Scanner(size: jpeg.count) { off, n in jpeg.subdata(in: jpeg.startIndex + off..<jpeg.startIndex + off + n) }
                s.orientation = 0
                try? await s.tiff(base: p + 10, images: false)
                if s.orientation != 0 { return jpeg }
                cut = p..<end
                break
            }
            p = end
        }
        var app1 = Data([0xFF, 0xE1, 0x00, 0x22])
        app1.append(contentsOf: Array("Exif\0\0".utf8))
        app1.append(contentsOf: [0x4D, 0x4D, 0x00, 0x2A, 0x00, 0x00, 0x00, 0x08, 0x00, 0x01])
        app1.append(contentsOf: [0x01, 0x12, 0x00, 0x03, 0x00, 0x00, 0x00, 0x01, 0x00, UInt8(orientation), 0x00, 0x00])
        app1.append(contentsOf: [0x00, 0x00, 0x00, 0x00])
        guard let cut else { return jpeg.prefix(2) + app1 + jpeg.dropFirst(2) }
        return jpeg.prefix(2) + app1 + jpeg.dropFirst(2).prefix(cut.lowerBound - 2) + jpeg.dropFirst(cut.upperBound)
    }
}

private final class Scanner {
    static let pageSize = 32 << 10
    static let maxPages = 64
    static let maxIFDs = 32
    static let maxEntries = 1024
    static let maxSubIFDs = 16
    static let maxCandidates = 32
    static let maxSegments = 256

    let size: Int
    let source: PTPEmbeddedJPEG.Read
    var pages: [Int: [UInt8]] = [:]
    var tried: Set<Int> = []
    var found: [PTPEmbeddedJPEG] = []
    var orientation = 1

    init(size: Int, read: @escaping PTPEmbeddedJPEG.Read) {
        self.size = size
        source = read
    }

    /// `nil` khi vùng cần đọc nằm ngoài file hoặc đã hết ngân sách trang.
    func bytes(_ off: Int, _ n: Int) async throws -> [UInt8]? {
        guard off >= 0, n >= 0, off <= size, n <= size - off else { return nil }
        var out: [UInt8] = []
        out.reserveCapacity(n)
        while out.count < n {
            let at = off + out.count
            guard let page = try await page(at / Self.pageSize) else { return nil }
            let from = at % Self.pageSize
            out.append(contentsOf: page[from..<min(page.count, from + n - out.count)])
        }
        return out
    }

    private func page(_ i: Int) async throws -> [UInt8]? {
        if let p = pages[i] { return p }
        guard pages.count < Self.maxPages else { return nil }
        let start = i * Self.pageSize
        let n = min(Self.pageSize, size - start)
        let data = [UInt8](try await source(start, n))
        guard data.count == n else { throw PTPError.truncated }
        pages[i] = data
        return data
    }

    struct Order {
        let little: Bool
        func u16(_ b: [UInt8], _ i: Int) -> Int {
            little ? Int(b[i]) | Int(b[i + 1]) << 8 : Int(b[i]) << 8 | Int(b[i + 1])
        }
        func u32(_ b: [UInt8], _ i: Int) -> Int {
            little ? u16(b, i) | u16(b, i + 2) << 16 : u16(b, i) << 16 | u16(b, i + 2)
        }
    }

    struct IFD {
        var entries: [UInt8]
        var next: Int
    }

    func order(at base: Int) async throws -> (Order, first: Int)? {
        guard let h = try await bytes(base, 8) else { return nil }
        let o: Order
        switch (h[0], h[1], h[2], h[3]) {
        case (0x49, 0x49, 0x2A, 0x00): o = Order(little: true)
        case (0x4D, 0x4D, 0x00, 0x2A): o = Order(little: false)
        default: return nil
        }
        return (o, o.u32(h, 4))
    }

    func ifd(_ o: Order, _ at: Int) async throws -> IFD? {
        guard let c = try await bytes(at, 2) else { return nil }
        let n = o.u16(c, 0)
        guard n > 0, n <= Self.maxEntries, let entries = try await bytes(at + 2, n * 12) else { return nil }
        // Thiếu con trỏ kế tiếp ở cuối file thì IFD này vẫn dùng được.
        let next = try await bytes(at + 2 + n * 12, 4).map { o.u32($0, 0) } ?? 0
        return IFD(entries: entries, next: next)
    }

    func values(_ d: IFD, _ o: Order, _ base: Int, _ tag: Int, limit: Int) async throws -> [Int] {
        var i = 0
        while i + 12 <= d.entries.count {
            defer { i += 12 }
            guard o.u16(d.entries, i) == tag else { continue }
            let width: Int
            switch o.u16(d.entries, i + 2) {
            case 3: width = 2
            case 4, 13: width = 4
            default: return []
            }
            let count = o.u32(d.entries, i + 4)
            guard count > 0, count <= limit else { return [] }
            var raw = Array(d.entries[i + 8..<i + 12])
            if count * width > 4 {
                guard let far = try await bytes(base + o.u32(raw, 0), count * width) else { return [] }
                raw = far
            }
            return (0..<count).map { width == 2 ? o.u16(raw, $0 * 2) : o.u32(raw, $0 * 4) }
        }
        return []
    }

    func one(_ d: IFD, _ o: Order, _ base: Int, _ tag: Int) async throws -> Int {
        try await values(d, o, base, tag, limit: 1).first ?? 0
    }

    func tiff(base: Int, images: Bool) async throws {
        guard let (o, first) = try await order(at: base) else { return }
        var queue = [first]
        var seen: Set<Int> = []
        while !queue.isEmpty, seen.count < Self.maxIFDs {
            let off = queue.removeFirst()
            guard off >= 8, !seen.contains(off) else { continue }
            seen.insert(off)
            guard let d = try await ifd(o, base + off) else { continue }
            if off == first {
                let v = try await one(d, o, base, 0x0112)
                if (1...8).contains(v) { orientation = v }
            }
            guard images else { return }
            try await consider(base + one(d, o, base, 0x0201), one(d, o, base, 0x0202))
            // Dữ liệu cảm biến cũng có thể nằm trong vỏ JPEG; giải mã ra thì màu sai hoàn toàn.
            let photometric = try await one(d, o, base, 0x0106)
            let compression = try await one(d, o, base, 0x0103)
            if photometric != 32803, photometric != 34892, compression == 6 || compression == 7 {
                try await consider(base + one(d, o, base, 0x0111), one(d, o, base, 0x0117))
            }
            if queue.count < Self.maxIFDs {
                queue += try await values(d, o, base, 0x014A, limit: Self.maxSubIFDs)
                queue.append(d.next)
            }
        }
    }

    /// JPEG nhiều ảnh (CIPA DC-007): khối APP2 "MPF" là một TIFF nhỏ liệt kê các JPEG phụ nối
    /// sau ảnh chính. GIẢ ĐỊNH: JPEG của máy Nikon Z có bản xem trước kiểu này. Không có thì phía
    /// gọi tải cả file JPEG.
    func multiPicture() async throws {
        var p = 2
        for _ in 0..<Self.maxSegments {
            guard let h = try await bytes(p, 4), h[0] == 0xFF else { return }
            let n = Int(h[2]) << 8 | Int(h[3])
            guard h[1] >= 0xE0, h[1] <= 0xEF, n >= 2 else { return }
            if h[1] == 0xE1, n >= 16, let tag = try await bytes(p + 4, 6), tag == Array("Exif\0\0".utf8) {
                try await tiff(base: p + 10, images: false)
            }
            if h[1] == 0xE2, n >= 14, let tag = try await bytes(p + 4, 4), tag == Array("MPF\0".utf8) {
                return try await pictures(base: p + 8)
            }
            p += 2 + n
        }
    }

    private func pictures(base: Int) async throws {
        guard let (o, first) = try await order(at: base), let d = try await ifd(o, base + first) else { return }
        var i = 0
        while i + 12 <= d.entries.count {
            defer { i += 12 }
            guard o.u16(d.entries, i) == 0xB002 else { continue }
            let length = o.u32(d.entries, i + 4)
            guard length >= 32, length <= 16 * Self.maxCandidates,
                  let list = try await bytes(base + o.u32(d.entries, i + 8), length) else { return }
            // Mục đầu là chính ảnh gốc, offset 0.
            for e in stride(from: 16, to: length - 15, by: 16) {
                try await consider(base + o.u32(list, e + 8), o.u32(list, e + 4))
            }
        }
    }

    func consider(_ off: Int, _ length: Int) async throws {
        guard off > 0, length > 0, off <= size, length <= size - off, length <= PTPEmbeddedJPEG.maxBytes,
              !tried.contains(off), tried.count < Self.maxCandidates else { return }
        tried.insert(off)
        guard let (w, h) = try await jpegSize(off, length), w > 0, h > 0 else { return }
        found.append(PTPEmbeddedJPEG(offset: off, length: length, width: w, height: h))
    }

    /// Chỉ nhận SOF0–SOF2, 8 bit: SOF3 (không mất dữ liệu) là dữ liệu cảm biến.
    func jpegSize(_ off: Int, _ length: Int) async throws -> (Int, Int)? {
        let end = off + length
        guard length >= 4, let m = try await bytes(off, 3), m == [0xFF, 0xD8, 0xFF] else { return nil }
        var p = off + 2
        for _ in 0..<Self.maxSegments {
            guard end - p >= 4, let b = try await bytes(p, 4), b[0] == 0xFF else { return nil }
            let n = Int(b[2]) << 8 | Int(b[3])
            switch b[1] {
            case 0xFF:
                p += 1
            case 0xC0...0xC2:
                guard n >= 8, end - p >= 10, let f = try await bytes(p + 4, 6), f[0] == 8, f[5] == 1 || f[5] == 3 else { return nil }
                return (Int(f[3]) << 8 | Int(f[4]), Int(f[1]) << 8 | Int(f[2]))
            case 0xC4, 0xDB, 0xDD, 0xFE, 0xE0...0xEF:
                guard n >= 2 else { return nil }
                p += 2 + n
            default:
                return nil
            }
        }
        return nil
    }
}
