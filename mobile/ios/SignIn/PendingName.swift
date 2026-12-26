import Foundation
import Security

/// Tên Apple vừa trả mà server chưa xác nhận đã nhận.
///
/// Apple trả tên đúng một lần. Mất mạng ngay sau hộp thoại, hoặc app bị tắt, mà không
/// giữ lại thì tài khoản không bao giờ có tên. Nằm trong Keychain vì là dữ liệu cá nhân, và
/// theo từng định danh Apple để không gắn tên người này cho người khác.
struct PendingName {
    let service: String

    private func query(_ user: String) -> [CFString: Any] {
        [
            kSecClass: kSecClassGenericPassword,
            kSecAttrService: service,
            kSecAttrAccount: user,
        ]
    }

    func read(user: String) -> String? {
        var ask = query(user)
        ask[kSecReturnData] = true
        ask[kSecMatchLimit] = kSecMatchLimitOne
        var out: CFTypeRef?
        guard SecItemCopyMatching(ask as CFDictionary, &out) == errSecSuccess else { return nil }
        return (out as? Data).flatMap { String(data: $0, encoding: .utf8) }
    }

    /// Ghi hỏng không chặn đăng nhập: lần này tên vẫn được gửi đi.
    func write(_ name: String, user: String) {
        let change: [CFString: Any] = [
            kSecValueData: Data(name.utf8),
            kSecAttrAccessible: kSecAttrAccessibleWhenUnlockedThisDeviceOnly,
        ]
        let item = query(user)
        var status = SecItemUpdate(item as CFDictionary, change as CFDictionary)
        if status == errSecItemNotFound {
            status = SecItemAdd(item.merging(change) { $1 } as CFDictionary, nil)
        }
        if status != errSecSuccess { NSLog("[SignIn] không giữ được tên chờ gửi: OSStatus %d", status) }
    }

    func clear(user: String) {
        SecItemDelete(query(user) as CFDictionary)
    }
}
