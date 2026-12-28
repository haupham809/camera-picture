import Foundation
import PhotosUI
import React
import UIKit

/// Ghi ảnh đã chỉnh ra file trong vùng của app.
///
/// Vì sao cần native module cho một việc nhỏ như thế này: React Native không có
/// API ghi file, và Skia chỉ trả về được base64 hoặc bytes trong bộ nhớ. Muốn
/// đưa ảnh cho người dùng — qua bảng chia sẻ của iOS, hoặc mở trong ứng dụng
/// khác — thì phải có một file thật với đường dẫn thật.
///
/// KHÔNG dùng react-native-fs: thư viện đó mang theo hàng chục API mà dự án
/// không cần, còn thứ cần ở đây là đúng một hàm.
///
/// Đối ứng phía JavaScript: mobile/src/export/nativeExport.ts
@objc(ImageExport)
final class ImageExportModule: NSObject {

    /// Không cần khởi tạo trên main queue: module này không đụng UIKit.
    @objc static func requiresMainQueueSetup() -> Bool { false }

    /// PHPicker giữ delegate yếu; giữ cả hai tới lúc ảnh được đọc xong.
    fileprivate static var activePicker: (picker: PHPickerViewController, delegate: PickerDelegate)?

    fileprivate static func finishPicker() {
        activePicker = nil
    }

    /// Chọn một ảnh logo từ thư viện, trả về base64 PNG đã thu nhỏ (hoặc nil khi huỷ).
    ///
    /// PHPickerViewController chạy ngoài tiến trình nên không cần xin quyền truy cập
    /// thư viện ảnh. Ảnh thu về tối đa 1024 px và mã hoá lại: ảnh 12MP không cần
    /// thiết cho một logo, còn server chỉ nhận tối đa 2 MB. Vì vậy logo đi qua cầu
    /// JS dưới dạng base64 trong JSON — React Native không dựng được Blob từ
    /// ArrayBuffer để gửi bằng fetch.
    ///
    /// Đối ứng phía JavaScript: mobile/src/features/share/logoPicker.ts
    @objc(pickImage:rejecter:)
    func pickImage(resolve: @escaping RCTPromiseResolveBlock,
                   reject: @escaping RCTPromiseRejectBlock) {
        DispatchQueue.main.async {
            guard let root = Self.presentingController() else {
                reject("noWindow", "Không mở được thư viện ảnh", nil)
                return
            }
            var config = PHPickerConfiguration()
            config.filter = .images
            config.selectionLimit = 1
            let picker = PHPickerViewController(configuration: config)
            let delegate = PickerDelegate(resolve: resolve, reject: reject)
            picker.delegate = delegate
            Self.activePicker = (picker, delegate)
            root.present(picker, animated: true)
        }
    }

    private static func presentingController() -> UIViewController? {
        let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
        let window = scenes.flatMap { $0.windows }.first { $0.isKeyWindow } ?? scenes.first?.windows.first
        var top = window?.rootViewController
        while let presented = top?.presentedViewController {
            top = presented
        }
        return top
    }

    /// Thu ảnh về tối đa `maxEdge` px rồi mã hoá PNG. PNG giữ alpha của logo; ảnh
    /// chụp nhiều chi tiết có thể vượt 2 MB nên thử lại nhỏ hơn trước khi bỏ.
    fileprivate static func encodeLogo(_ image: UIImage) -> (base64: String, mime: String)? {
        for maxEdge in [1024.0, 640.0] {
            let size = image.size
            guard size.width > 0, size.height > 0 else { return nil }
            let scale = min(1, maxEdge / max(size.width, size.height))
            let target = CGSize(width: max(1, (size.width * scale).rounded()),
                                height: max(1, (size.height * scale).rounded()))
            let format = UIGraphicsImageRendererFormat()
            format.scale = 1
            format.opaque = false
            let resized = UIGraphicsImageRenderer(size: target, format: format).image { _ in
                image.draw(in: CGRect(origin: .zero, size: target))
            }
            if let data = resized.pngData(), data.count <= 2 << 20 {
                return (data.base64EncodedString(), "image/png")
            }
        }
        return nil
    }

    /// Thư mục chứa ảnh xuất.
    ///
    /// Đặt trong Documents chứ không phải thư mục tạm: thư mục tạm bị hệ điều
    /// hành xoá bất cứ lúc nào, kể cả trong lúc bảng chia sẻ đang mở, và khi đó
    /// người dùng bấm "Lưu ảnh" xong nhận về một lỗi không giải thích được.
    private static func exportDirectory() throws -> URL {
        let docs = try FileManager.default.url(
            for: .documentDirectory, in: .userDomainMask, appropriateFor: nil, create: true)
        let dir = docs.appendingPathComponent("Xuat", isDirectory: true)
        if !FileManager.default.fileExists(atPath: dir.path) {
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        }
        return dir
    }

    /// Thư mục giữ ảnh xem trước cần header mới tải được (Google Drive).
    ///
    /// Đặt trong Caches: tải lại lúc nào cũng được, nên không để nó vào bản sao lưu
    /// iCloud. Dọn sạch ở lần dùng đầu tiên của mỗi lượt mở app, vì app bị tắt ngang
    /// thì JavaScript không kịp xoá.
    private static let previewDirectory: Result<URL, Error> = Result {
        let caches = try FileManager.default.url(
            for: .cachesDirectory, in: .userDomainMask, appropriateFor: nil, create: true)
        let dir = caches.appendingPathComponent("XemTruoc", isDirectory: true)
        try? FileManager.default.removeItem(at: dir)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir
    }

    /// Làm sạch tên file.
    ///
    /// Tên đến từ tên file trên thẻ nhớ, tức là từ máy ảnh — không phải dữ liệu
    /// của ta. Một dấu gạch chéo trong đó sẽ ghi ra ngoài thư mục dự định.
    private static func safeName(_ raw: String) -> String {
        let allowed = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "-_. "))
        let cleaned = String(raw.unicodeScalars.map { allowed.contains($0) ? Character($0) : "-" })
            .trimmingCharacters(in: CharacterSet(charactersIn: " .-"))
        return cleaned.isEmpty ? "anh-xuat.jpg" : cleaned
    }

    /// Ghi JPEG từ chuỗi base64 và trả về đường dẫn file.
    ///
    /// Nhận base64 chứ không phải bytes vì cầu JavaScript không truyền được dữ
    /// liệu nhị phân. Với ảnh xuất cỡ preview (~1–2MB) thì chi phí encode chấp
    /// nhận được; nếu sau này xuất bản full-res, phải đổi sang đường khác —
    /// base64 làm phình 33% và đi qua cầu JS hai lần.
    @objc(writeJPEG:filename:resolver:rejecter:)
    func writeJPEG(base64: String,
                   filename: String,
                   resolve: @escaping RCTPromiseResolveBlock,
                   reject: @escaping RCTPromiseRejectBlock) {
        // Bỏ tiền tố data URI nếu có: tuỳ phiên bản, Skia trả kèm hoặc không.
        var payload = base64
        if let comma = payload.range(of: ","), payload.hasPrefix("data:") {
            payload = String(payload[comma.upperBound...])
        }

        guard let data = Data(base64Encoded: payload, options: .ignoreUnknownCharacters) else {
            reject("decodeFailed", "Chuỗi base64 không hợp lệ", nil)
            return
        }

        do {
            let url = try Self.exportDirectory().appendingPathComponent(Self.safeName(filename))
            try data.write(to: url, options: .atomic)
            resolve(url.absoluteString)
        } catch {
            reject("writeFailed", "Không ghi được file: \(error.localizedDescription)", error)
        }
    }

    /// Tải một file đã ghi lên URL cho sẵn.
    ///
    /// Vì sao phải là native: React Native KHÔNG tạo được Blob từ ArrayBuffer
    /// ("Creating blobs from 'ArrayBuffer' and 'ArrayBufferView' are not
    /// supported"), nên không có cách nào gửi dữ liệu nhị phân thô bằng `fetch`.
    /// Gửi chuỗi base64 thì file trên kho lưu trữ là văn bản base64, mở ra không
    /// phải ảnh — và bước tải lên vẫn báo thành công.
    ///
    /// Làm ở đây còn đúng với luật của dự án: pixel không đi qua cầu JavaScript.
    /// `uploadTask(with:fromFile:)` đọc thẳng từ đĩa, nên một file 50MB cũng
    /// không bao giờ nằm trong bộ nhớ của JS.
    @objc(uploadFile:url:method:headers:resolver:rejecter:)
    func uploadFile(uri: String,
                    urlString: String,
                    method: String,
                    headers: [String: String],
                    resolve: @escaping RCTPromiseResolveBlock,
                    reject: @escaping RCTPromiseRejectBlock) {
        guard let fileURL = URL(string: uri), fileURL.isFileURL,
              FileManager.default.fileExists(atPath: fileURL.path) else {
            reject("fileMissing", "Không tìm thấy file cần tải lên", nil)
            return
        }
        guard let url = URL(string: urlString) else {
            reject("invalidURL", "URL tải lên không hợp lệ", nil)
            return
        }

        var req = URLRequest(url: url)
        req.httpMethod = method.isEmpty ? "PUT" : method
        for (k, v) in headers {
            req.setValue(v, forHTTPHeaderField: k)
        }

        URLSession.shared.uploadTask(with: req, fromFile: fileURL) { data, response, error in
            if let error {
                reject("uploadFailed", error.localizedDescription, error)
                return
            }
            // HTTP lỗi vẫn là một câu trả lời: JavaScript quyết định nói gì. Thân trả lời
            // bắt buộc phải có, vì Google Drive chỉ báo id của file ở đó.
            resolve([
                "status": (response as? HTTPURLResponse)?.statusCode ?? 0,
                "body": data.flatMap { String(data: $0, encoding: .utf8) } ?? "",
            ] as [String: Any])
        }.resume()
    }

    /// Tải một ảnh đã xuất trên máy chủ về thành file.
    @objc(download:headers:filename:resolver:rejecter:)
    func download(urlString: String,
                  headers: [String: String],
                  filename: String,
                  resolve: @escaping RCTPromiseResolveBlock,
                  reject: @escaping RCTPromiseRejectBlock) {
        Self.fetch(urlString, headers, filename, into: Self.exportDirectory, resolve, reject)
    }

    /// Như `download`, cho ảnh chỉ để hiển thị: Skia không gửi được header, nên nó cần
    /// một file có sẵn trên máy.
    @objc(downloadPreview:headers:filename:resolver:rejecter:)
    func downloadPreview(urlString: String,
                         headers: [String: String],
                         filename: String,
                         resolve: @escaping RCTPromiseResolveBlock,
                         reject: @escaping RCTPromiseRejectBlock) {
        Self.fetch(urlString, headers, filename, into: { try Self.previewDirectory.get() }, resolve, reject)
    }

    private static func fetch(_ urlString: String,
                              _ headers: [String: String],
                              _ filename: String,
                              into directory: @escaping () throws -> URL,
                              _ resolve: @escaping RCTPromiseResolveBlock,
                              _ reject: @escaping RCTPromiseRejectBlock) {
        guard let url = URL(string: urlString) else {
            reject("invalidURL", "URL tải về không hợp lệ", nil)
            return
        }
        var req = URLRequest(url: url)
        for (k, v) in headers {
            req.setValue(v, forHTTPHeaderField: k)
        }
        URLSession.shared.downloadTask(with: req) { temp, response, error in
            let status = (response as? HTTPURLResponse)?.statusCode ?? 0
            guard let temp, error == nil, (200...299).contains(status) else {
                reject("downloadFailed", error?.localizedDescription ?? "HTTP \(status)", error)
                return
            }
            // Phải chuyển file ngay trong hàm này: hệ thống xoá bản tạm khi hàm trả về.
            do {
                let target = try directory().appendingPathComponent(safeName(filename))
                try? FileManager.default.removeItem(at: target)
                try FileManager.default.moveItem(at: temp, to: target)
                resolve(target.absoluteString)
            } catch {
                reject("writeFailed", "Không ghi được file: \(error.localizedDescription)", error)
            }
        }.resume()
    }

    /// Xoá file đã xuất.
    ///
    /// Ảnh xuất là bản tạm để chia sẻ; giữ lại thì thư mục của app phình ra sau
    /// mỗi buổi chụp và người dùng không có cách nào dọn.
    @objc(remove:resolver:rejecter:)
    func remove(uri: String,
                resolve: @escaping RCTPromiseResolveBlock,
                reject: @escaping RCTPromiseRejectBlock) {
        guard let url = URL(string: uri), url.isFileURL else {
            reject("invalidURI", "Đường dẫn không hợp lệ", nil)
            return
        }
        do {
            if FileManager.default.fileExists(atPath: url.path) {
                try FileManager.default.removeItem(at: url)
            }
            resolve(nil)
        } catch {
            reject("removeFailed", error.localizedDescription, error)
        }
    }

    /// Xoá mọi ảnh app đã để lại trên máy, khi người dùng xoá tài khoản.
    ///
    /// Gồm cả thư mục tạm (preview ảnh khách) và hàng đợi đồng bộ còn sót.
    @objc(removeAll:rejecter:)
    func removeAll(resolve: @escaping RCTPromiseResolveBlock,
                   reject: @escaping RCTPromiseRejectBlock) {
        URLCache.shared.removeAllCachedResponses()
        do {
            try LocalFiles.empty([
                Self.exportDirectory(),
                Self.previewDirectory.get(),
                try Self.queueDirectory(),
                FileManager.default.temporaryDirectory,
            ])
            resolve(nil)
        } catch {
            reject("removeFailed", error.localizedDescription, error)
        }
    }

    // MARK: - Hàng đợi đồng bộ (TN-09)

    /// File hàng đợi nằm trong Application Support, KHÔNG ở thư mục tạm (iOS xoá
    /// bất cứ lúc nào) và KHÔNG sao lưu iCloud — đây là hàng đợi sẽ gửi lại.
    private static func queueDirectory() throws -> URL {
        let support = try FileManager.default.url(
            for: .applicationSupportDirectory, in: .userDomainMask, appropriateFor: nil, create: true)
        let dir = support.appendingPathComponent("HangDoi", isDirectory: true)
        if !FileManager.default.fileExists(atPath: dir.path) {
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            var mutable = dir
            var values = URLResourceValues()
            values.isExcludedFromBackup = true
            try? mutable.setResourceValues(values)
        }
        return dir
    }

    /// JavaScript đã mã hoá từng đoạn; vẫn kiểm lại để một tên lạ không thoát ra ngoài.
    private static let queueNameCharacters =
        CharacterSet(charactersIn: "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-%")
    private static let queueMaxBytes = 8 << 20

    private static func queueURL(_ name: String, in root: URL) throws -> URL {
        let bad = NSError(domain: "ImageExport", code: 1,
                          userInfo: [NSLocalizedDescriptionKey: "Tên hàng đợi không hợp lệ"])
        guard !name.isEmpty, name.count <= 512, !name.hasPrefix("/"), !name.hasSuffix("/"),
              !name.contains("\\"), !name.contains("\0") else { throw bad }
        let parts = name.split(separator: "/", omittingEmptySubsequences: false).map(String.init)
        guard parts.allSatisfy({ !$0.isEmpty && $0 != "." && $0 != ".." &&
            $0.unicodeScalars.allSatisfy { queueNameCharacters.contains($0) } }) else { throw bad }
        let url = root.appendingPathComponent(name, isDirectory: false).standardizedFileURL
        guard url.path.hasPrefix(root.standardizedFileURL.path + "/") else { throw bad }
        return url
    }

    private static func queueFileURL(_ name: String) throws -> URL {
        try queueURL(name, in: try queueDirectory())
    }

    /// Đọc một file hàng đợi; `nil` nếu chưa có.
    @objc(queueRead:resolver:rejecter:)
    func queueRead(name: String,
                   resolve: @escaping RCTPromiseResolveBlock,
                   reject: @escaping RCTPromiseRejectBlock) {
        do {
            let url = try Self.queueFileURL(name)
            guard FileManager.default.fileExists(atPath: url.path) else {
                resolve(nil)
                return
            }
            let size = try url.resourceValues(forKeys: [.fileSizeKey]).fileSize ?? 0
            guard size <= Self.queueMaxBytes else {
                reject("tooLarge", "Tệp hàng đợi vượt giới hạn kích thước", nil)
                return
            }
            let data = try Data(contentsOf: url)
            guard data.count <= Self.queueMaxBytes else {
                reject("tooLarge", "Tệp hàng đợi vượt giới hạn kích thước", nil)
                return
            }
            guard let text = String(data: data, encoding: .utf8) else {
                reject("corrupt", "Tệp hàng đợi không phải UTF-8 hợp lệ", nil)
                return
            }
            resolve(text)
        } catch {
            reject("queueReadFailed", "Không đọc được hàng đợi: \(error.localizedDescription)", error)
        }
    }

    /// Ghi nguyên tử: file tạm trong cùng thư mục rồi đổi tên, app bị tắt giữa
    /// chừng chỉ thấy bản cũ hoặc bản mới trọn vẹn.
    @objc(queueWrite:data:resolver:rejecter:)
    func queueWrite(name: String,
                    data dataString: String,
                    resolve: @escaping RCTPromiseResolveBlock,
                    reject: @escaping RCTPromiseRejectBlock) {
        do {
            guard let data = dataString.data(using: .utf8), data.count <= Self.queueMaxBytes else {
                reject("tooLarge", "Hàng đợi vượt giới hạn kích thước", nil)
                return
            }
            let url = try Self.queueFileURL(name)
            try FileManager.default.createDirectory(
                at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
            try data.write(to: url, options: .atomic)
            resolve(nil)
        } catch {
            reject("queueWriteFailed", "Không ghi được hàng đợi: \(error.localizedDescription)", error)
        }
    }

    @objc(queueRemove:resolver:rejecter:)
    func queueRemove(name: String,
                     resolve: @escaping RCTPromiseResolveBlock,
                     reject: @escaping RCTPromiseRejectBlock) {
        do {
            let url = try Self.queueFileURL(name)
            // Bản ghi đã xong: không có thì coi như đã xoá.
            if FileManager.default.fileExists(atPath: url.path) {
                try FileManager.default.removeItem(at: url)
            }
            resolve(nil)
        } catch {
            reject("queueRemoveFailed", "Không xoá được hàng đợi: \(error.localizedDescription)", error)
        }
    }

    /// Liệt kê tên file (tương đối với thư mục hàng đợi) bắt đầu bằng `prefix`.
    @objc(queueList:resolver:rejecter:)
    func queueList(prefix: String,
                   resolve: @escaping RCTPromiseResolveBlock,
                   reject: @escaping RCTPromiseRejectBlock) {
        do {
            let root = try Self.queueDirectory()
            let rootPath = root.standardizedFileURL.path
            var out: [String] = []
            if let walker = FileManager.default.enumerator(
                at: root, includingPropertiesForKeys: [.isRegularFileKey], options: []) {
                for case let url as URL in walker {
                    guard url.pathExtension == "json" else { continue }
                    let full = url.standardizedFileURL.path
                    guard full.hasPrefix(rootPath + "/") else { continue }
                    let rel = String(full.dropFirst(rootPath.count + 1))
                    if rel.hasPrefix(prefix) { out.append(rel) }
                }
            }
            resolve(out.sorted())
        } catch {
            reject("queueListFailed", "Không liệt kê được hàng đợi: \(error.localizedDescription)", error)
        }
    }
}

/// Nhận kết quả từ PHPickerViewController. Ảnh đọc bất đồng bộ nên việc mã hoá
/// chạy lại trên main queue — UIKit không phải lúc nào cũng an toàn ở luồng khác.
private final class PickerDelegate: NSObject, PHPickerViewControllerDelegate {
    private let resolve: RCTPromiseResolveBlock
    private let reject: RCTPromiseRejectBlock

    init(resolve: @escaping RCTPromiseResolveBlock, reject: @escaping RCTPromiseRejectBlock) {
        self.resolve = resolve
        self.reject = reject
    }

    func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
        picker.dismiss(animated: true)
        guard let provider = results.first?.itemProvider,
              provider.canLoadObject(ofClass: UIImage.self) else {
            ImageExportModule.finishPicker()
            resolve(nil) // huỷ chọn: không phải lỗi
            return
        }
        let resolve = self.resolve
        let reject = self.reject
        provider.loadObject(ofClass: UIImage.self) { object, error in
            DispatchQueue.main.async {
                ImageExportModule.finishPicker()
                if let error {
                    reject("loadFailed", "Không đọc được ảnh: \(error.localizedDescription)", error)
                    return
                }
                guard let image = object as? UIImage else {
                    reject("loadFailed", "Tệp đã chọn không phải ảnh", nil)
                    return
                }
                guard let encoded = ImageExportModule.encodeLogo(image) else {
                    reject("tooLarge", "Ảnh logo quá lớn. Hãy chọn ảnh nhỏ hơn.", nil)
                    return
                }
                resolve(["base64": encoded.base64, "mime": encoded.mime])
            }
        }
    }
}
