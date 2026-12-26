import Foundation
import React

/// Đăng nhập Apple và Google.
///
/// Đối ứng phía JavaScript: mobile/src/account/nativeSignIn.ts
@objc(SignIn)
final class SignInModule: NSObject {

    private let apple = AppleSignIn()
    private let google = GoogleSignIn()
    private let names = PendingName(
        service: (Bundle.main.bundleIdentifier ?? "camera") + ".apple-name"
    )
    private var running = false

    private static let appleEnabled = setting("HfotoAppleSignIn") == "YES"
    private static let googleClient: GoogleClient? = {
        let raw = setting("HfotoGoogleClientID")
        let client = GoogleClient(id: raw)
        if client == nil, !raw.isEmpty {
            // Nút Google sẽ biến mất; không nói gì thì người cấu hình không biết tìm ở đâu.
            NSLog("[SignIn] HFOTO_GOOGLE_CLIENT_ID sai dạng, cần …apps.googleusercontent.com")
        }
        return client
    }()

    private static func setting(_ key: String) -> String {
        Bundle.main.object(forInfoDictionaryKey: key) as? String ?? ""
    }

    /// Hộp thoại của hệ thống phải mở trên luồng chính.
    @objc var methodQueue: DispatchQueue { .main }

    @objc static func requiresMainQueueSetup() -> Bool { false }

    @objc func constantsToExport() -> [AnyHashable: Any] {
        ["apple": Self.appleEnabled, "google": Self.googleClient != nil]
    }

    @objc(signIn:resolver:rejecter:)
    func signIn(
        provider: String,
        resolve: @escaping RCTPromiseResolveBlock,
        reject: @escaping RCTPromiseRejectBlock
    ) {
        func fail(_ error: Error) {
            let known = error as? SignInError ?? .rejected("unknown")
            reject(known.code, known.detail, nil)
        }
        guard !running else { return fail(SignInError.busy) }

        switch provider {
        case "apple" where Self.appleEnabled:
            running = true
            apple.start { [self] result in
                running = false
                switch result {
                case .success(let credential?): resolve(payload(credential))
                case .success(nil): resolve(nil)
                case .failure(let error): fail(error)
                }
            }
        case "google":
            guard let client = Self.googleClient else { return fail(SignInError.notConfigured) }
            running = true
            google.start(client: client) { [self] result in
                running = false
                switch result {
                case .success(let credential?):
                    resolve(["idToken": credential.idToken, "nonce": credential.nonce])
                case .success(nil): resolve(nil)
                case .failure(let error): fail(error)
                }
            }
        default:
            fail(SignInError.notConfigured)
        }
    }

    /// Server đã nhận tên của người dùng Apple này.
    @objc(nameDelivered:)
    func nameDelivered(user: String) {
        names.clear(user: user)
    }

    private func payload(_ credential: AppleSignIn.Credential) -> [String: String] {
        // Ghi TRƯỚC khi trả về JavaScript: app có thể bị tắt trước khi server trả lời.
        if let name = credential.name { names.write(name, user: credential.user) }
        var out = [
            "idToken": credential.idToken,
            "nonce": credential.nonce,
            "user": credential.user,
        ]
        out["name"] = credential.name ?? names.read(user: credential.user)
        return out
    }
}
