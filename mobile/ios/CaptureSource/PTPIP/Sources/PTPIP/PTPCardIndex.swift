import Foundation

/// Một file ảnh trên thẻ.
struct PTPPhoto: Equatable {
    /// Ổn định qua mọi lần kết nối: thân máy + khe thẻ + thư mục + tên file + giờ chụp.
    ///
    /// Giờ chụp có mặt vì khoá này chống trùng trên máy chủ: format thẻ mà máy đánh số lại từ
    /// đầu thì tấm mới trùng y hệt đường dẫn tấm cũ, và sẽ ghi đè nó.
    let id: String
    let handle: UInt32
    let storage: UInt32
    let folder: String
    let filename: String
    let byteSize: Int
    let capturedAt: String

    var fileExtension: String { (filename as NSString).pathExtension.uppercased() }
    var stem: String { (filename as NSString).deletingPathExtension.uppercased() }
    var isRaw: Bool { Self.raw.contains(fileExtension) }
    var isJPEG: Bool { Self.jpeg.contains(fileExtension) }

    private static let raw: Set = ["NEF", "NRW"]
    private static let jpeg: Set = ["JPG", "JPEG"]
    private static let others: Set = ["HIF", "HEIF", "HEIC", "TIF", "TIFF"]

    /// Bỏ video, âm thanh và file phụ: buổi chụp là ảnh, và một video 10 GB không có preview.
    static func accepts(_ filename: String) -> Bool {
        let e = (filename as NSString).pathExtension.uppercased()
        return raw.contains(e) || jpeg.contains(e) || others.contains(e)
    }

    /// Khớp `ImageFormat` trong mobile/src/capture/types.ts.
    var format: String {
        switch fileExtension {
        case "NEF", "NRW": return fileExtension
        case "JPG", "JPEG": return "JPEG"
        case "HIF", "HEIF", "HEIC": return "HEIF"
        case "TIF", "TIFF": return "TIFF"
        default: return "unknown"
        }
    }

    static func makeID(body: String, storage: UInt32, folder: String, filename: String, captureDate: String) -> String {
        "\(body)/\(String(format: "%08x", storage))/\(folder)/\(filename)@\(captureDate.prefix(15))"
    }
}

/// Gom các file của cùng một cú bấm máy: RAW + JPEG, hoặc hai bản sao ở hai khe thẻ.
///
/// Mỗi cú bấm chỉ hiện MỘT ảnh, ưu tiên RAW. Ngoại lệ: file nào đã báo lên app rồi thì giữ
/// nguyên, vì id của nó đã nằm trên máy chủ.
struct PTPCardIndex {
    private(set) var byHandle: [UInt32: PTPPhoto] = [:]
    private var groups: [String: [PTPPhoto]] = [:]
    /// Id đã báo lên app; sống lâu hơn một lần kết nối.
    var announced: Set<String>

    init(announced: Set<String> = []) { self.announced = announced }

    /// Hai khe thẻ và hai định dạng của một cú bấm chung thư mục, tên và giờ chụp.
    private static func key(_ p: PTPPhoto) -> String { "\(p.folder)/\(p.stem)@\(p.capturedAt)" }

    mutating func add(_ p: PTPPhoto) {
        remove(p.handle)
        byHandle[p.handle] = p
        groups[Self.key(p), default: []].append(p)
    }

    mutating func remove(_ handle: UInt32) {
        guard let old = byHandle.removeValue(forKey: handle) else { return }
        let k = Self.key(old)
        groups[k]?.removeAll { $0.handle == handle }
        if groups[k]?.isEmpty == true { groups[k] = nil }
    }

    func siblings(of p: PTPPhoto) -> [PTPPhoto] { groups[Self.key(p)] ?? [p] }

    /// Những file đại diện cho cú bấm máy chứa `p`.
    func representatives(of p: PTPPhoto) -> [PTPPhoto] { Self.pick(siblings(of: p), announced) }

    private static func pick(_ members: [PTPPhoto], _ announced: Set<String>) -> [PTPPhoto] {
        guard let best = members.min(by: { rank($0) < rank($1) }) else { return [] }
        let known = members.filter { announced.contains($0.id) }
        if known.isEmpty { return [best] }
        // JPEG đã lên trước rồi RAW mới tới: vẫn báo RAW, thà hiện hai ảnh còn hơn giấu file RAW.
        if best.isRaw, !known.contains(where: \.isRaw) { return known + [best] }
        return known
    }

    private static func rank(_ p: PTPPhoto) -> (Int, UInt32, String) {
        (p.isRaw ? 0 : p.isJPEG ? 1 : 2, p.storage, p.filename)
    }

    /// Thứ tự cố định để phân trang được bằng id.
    func photos() -> [PTPPhoto] {
        groups.values.flatMap { Self.pick($0, announced) }
            .sorted { ($0.storage, $0.folder, $0.filename, $0.id) < ($1.storage, $1.folder, $1.filename, $1.id) }
    }
}
