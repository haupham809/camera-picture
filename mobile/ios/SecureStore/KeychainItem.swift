import Foundation
import Security

/// Một chuỗi bí mật duy nhất trong Keychain: token phiên đăng nhập.
///
/// Tách khỏi `SecureStoreModule` để không phụ thuộc React.
struct KeychainItem {
    struct Failure: Error {
        let status: OSStatus
        var message: String {
            (SecCopyErrorMessageString(status, nil) as String?) ?? "OSStatus \(status)"
        }
    }

    let service: String
    let account: String
    let defaults: UserDefaults

    private var installedKey: String { "\(service).installed" }

    private var query: [CFString: Any] {
        [
            kSecClass: kSecClassGenericPassword,
            kSecAttrService: service,
            kSecAttrAccount: account,
        ]
    }

    /// `nil` khi chưa có phiên nào được lưu.
    func read() throws -> String? {
        var ask = query
        ask[kSecReturnData] = true
        ask[kSecMatchLimit] = kSecMatchLimitOne
        var out: CFTypeRef?
        let status = SecItemCopyMatching(ask as CFDictionary, &out)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess else { throw Failure(status: status) }

        // Keychain sống sót qua việc gỡ app, UserDefaults thì không. Có phiên mà không có
        // dấu nghĩa là phiên của lần cài trước: người gỡ app đi, hoặc người mua lại máy,
        // không chờ đợi mở ra là thấy ngay ảnh khách cũ.
        //
        // Phải kiểm SAU khi đọc Keychain thành công: trước lần mở khoá đầu tiên,
        // UserDefaults cũng trả về rỗng, và xoá lúc đó là đăng xuất oan người dùng.
        guard defaults.bool(forKey: installedKey) else {
            try clear()
            return nil
        }
        return (out as? Data).flatMap { String(data: $0, encoding: .utf8) }
    }

    func write(_ value: String) throws {
        let change: [CFString: Any] = [
            kSecValueData: Data(value.utf8),
            // Đọc được khi app chạy nền lúc máy khoá (đang tether trong túi áo), nhưng
            // không theo bản sao lưu sang máy khác.
            kSecAttrAccessible: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly,
        ]
        var status = SecItemUpdate(query as CFDictionary, change as CFDictionary)
        if status == errSecItemNotFound {
            status = SecItemAdd(query.merging(change) { $1 } as CFDictionary, nil)
        }
        guard status == errSecSuccess else { throw Failure(status: status) }
        defaults.set(true, forKey: installedKey)
    }

    func clear() throws {
        let status = SecItemDelete(query as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else {
            throw Failure(status: status)
        }
    }
}
