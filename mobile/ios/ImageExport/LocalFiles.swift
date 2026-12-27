import Foundation

/// Dọn file, tách khỏi `ImageExportModule` để không phụ thuộc React.
enum LocalFiles {
    /// Xoá mọi thứ BÊN TRONG các thư mục, giữ lại chính thư mục: chỗ khác trong app đã nhớ
    /// đường dẫn và không tạo lại.
    ///
    /// Một file không xoá được thì vẫn xoá tiếp phần còn lại, rồi mới ném lỗi đầu tiên.
    static func empty(_ directories: [URL], using files: FileManager = .default) throws {
        var firstError: Error?
        for dir in directories {
            do {
                for item in try files.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil) {
                    do {
                        try files.removeItem(at: item)
                    } catch CocoaError.fileNoSuchFile {
                        // Hệ thống hoặc một lượt tải vừa tự dọn nó.
                    } catch {
                        firstError = firstError ?? error
                    }
                }
            } catch {
                firstError = firstError ?? error
            }
        }
        if let firstError { throw firstError }
    }
}
