import Foundation
import React

/// Những gì JavaScript cần biết về chính bản build này.
///
/// Địa chỉ máy chủ đi từ build setting HFOTO_API_BASE_URL qua Info.plist, nên đổi môi
/// trường không phải sửa code. Đối ứng phía JavaScript: mobile/src/platform/appInfo.ts
@objc(AppInfo)
final class AppInfoModule: NSObject {

    @objc static func requiresMainQueueSetup() -> Bool { false }

    @objc func constantsToExport() -> [AnyHashable: Any] {
        func info(_ key: String) -> String {
            Bundle.main.object(forInfoDictionaryKey: key) as? String ?? ""
        }
        return [
            "apiBaseUrl": info("HFOTOApiBaseURL"),
            "version": info("CFBundleShortVersionString"),
            "build": info("CFBundleVersion"),
        ]
    }
}
