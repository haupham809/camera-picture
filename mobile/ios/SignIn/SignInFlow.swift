import CryptoKit
import Foundation
import Security

/// Phần tính toán của đăng nhập: nonce, PKCE, URL và phản hồi OAuth.
///
/// Không đụng UIKit hay React để chạy kiểm thử được bằng `swiftc` trên máy Mac; xem
/// Tests/main.swift.
enum SignInError: Error, Equatable {
    /// Đang có một hộp thoại đăng nhập khác mở.
    case busy
    /// Bản dựng thiếu cấu hình cho nhà cung cấp này.
    case notConfigured
    /// Không tới được máy chủ của nhà cung cấp.
    case network
    /// `state` không khớp: phản hồi không thuộc về yêu cầu vừa gửi.
    case stateMismatch
    /// Nhà cung cấp từ chối. Chuỗi là mã lỗi, không bao giờ chứa token hay code.
    case rejected(String)

    var code: String {
        switch self {
        case .busy: return "busy"
        case .notConfigured: return "not_configured"
        case .network: return "network"
        case .stateMismatch: return "state_mismatch"
        case .rejected: return "rejected"
        }
    }

    var detail: String {
        if case .rejected(let reason) = self { return reason }
        return code
    }
}

enum SignInCrypto {
    /// 32 byte ngẫu nhiên thành 43 ký tự base64url: đủ độ dài tối thiểu RFC 7636 đòi hỏi
    /// cho `code_verifier`.
    static func randomToken() throws -> String {
        var bytes = [UInt8](repeating: 0, count: 32)
        guard SecRandomCopyBytes(kSecRandomDefault, bytes.count, &bytes) == errSecSuccess else {
            throw SignInError.rejected("random")
        }
        return base64URL(Data(bytes))
    }

    /// Bản băm gửi cho nhà cung cấp. Phải khớp `HashNonce` ở backend/internal/auth/oidc.go.
    static func hashNonce(_ raw: String) -> String {
        SHA256.hash(data: Data(raw.utf8)).map { String(format: "%02x", $0) }.joined()
    }

    static func codeChallenge(_ verifier: String) -> String {
        base64URL(Data(SHA256.hash(data: Data(verifier.utf8))))
    }

    static func base64URL(_ data: Data) -> String {
        data.base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }
}

/// Client ID loại iOS của Google. Loại này KHÔNG có client secret; PKCE thay cho nó.
struct GoogleClient: Equatable {
    private static let suffix = ".apps.googleusercontent.com"

    let id: String
    /// Google chỉ chấp nhận scheme là client ID viết ngược.
    let scheme: String

    var redirectURI: String { "\(scheme):/oauth2redirect" }

    /// `nil` khi giá trị trống hoặc sai dạng, ví dụ dán nhầm client secret.
    init?(id: String?) {
        guard let id = id?.trimmingCharacters(in: .whitespacesAndNewlines),
              id.hasSuffix(Self.suffix) else { return nil }
        let name = id.dropLast(Self.suffix.count)
        let allowed = Set("abcdefghijklmnopqrstuvwxyz0123456789-")
        guard !name.isEmpty, name.allSatisfy(allowed.contains) else { return nil }
        self.id = id
        self.scheme = "com.googleusercontent.apps.\(name)"
    }
}

struct GoogleEndpoints {
    var authorize = URL(string: "https://accounts.google.com/o/oauth2/v2/auth")!
    var token = URL(string: "https://oauth2.googleapis.com/token")!
}

/// Một lần đăng nhập Google. Nonce, state và verifier sinh mới cho mỗi lần.
struct GoogleRequest {
    let client: GoogleClient
    let endpoints: GoogleEndpoints
    let nonce: String
    let state: String
    let verifier: String

    init(client: GoogleClient, endpoints: GoogleEndpoints = GoogleEndpoints()) throws {
        self.client = client
        self.endpoints = endpoints
        nonce = try SignInCrypto.randomToken()
        state = try SignInCrypto.randomToken()
        verifier = try SignInCrypto.randomToken()
    }

    var authorizeURL: URL {
        var parts = URLComponents(url: endpoints.authorize, resolvingAgainstBaseURL: false)!
        parts.queryItems = [
            URLQueryItem(name: "client_id", value: client.id),
            URLQueryItem(name: "redirect_uri", value: client.redirectURI),
            URLQueryItem(name: "response_type", value: "code"),
            URLQueryItem(name: "scope", value: "openid email profile"),
            URLQueryItem(name: "state", value: state),
            URLQueryItem(name: "nonce", value: SignInCrypto.hashNonce(nonce)),
            URLQueryItem(name: "code_challenge", value: SignInCrypto.codeChallenge(verifier)),
            URLQueryItem(name: "code_challenge_method", value: "S256"),
            // Phiên Google dùng chung với Safari (xem GoogleSignIn.swift). Không hỏi lại thì
            // trên máy dùng chung ở studio, người sau vào thẳng tài khoản của người trước.
            URLQueryItem(name: "prompt", value: "select_account"),
        ]
        return parts.url!
    }

    /// Lấy `code` từ URL Google gọi lại. `nil` khi người dùng bấm từ chối ở trang Google.
    func code(from callback: URL) throws -> String? {
        let items = URLComponents(url: callback, resolvingAgainstBaseURL: false)?.queryItems ?? []
        func value(_ name: String) -> String? {
            let found = items.filter { $0.name == name }
            // Tham số lặp lại là URL bị ghép thêm; không đoán xem nên tin bản nào.
            return found.count == 1 ? found[0].value : nil
        }
        // Kiểm state TRƯỚC mọi thứ khác, kể cả lỗi.
        guard value("state") == state else { throw SignInError.stateMismatch }
        if let error = value("error") {
            if error == "access_denied" { return nil }
            throw SignInError.rejected(error)
        }
        guard let code = value("code"), !code.isEmpty else { throw SignInError.rejected("missing_code") }
        return code
    }

    func tokenRequest(code: String) -> URLRequest {
        var request = URLRequest(url: endpoints.token, timeoutInterval: 30)
        request.httpMethod = "POST"
        request.setValue("application/x-www-form-urlencoded", forHTTPHeaderField: "Content-Type")
        request.httpBody = Data(Self.form([
            ("client_id", client.id),
            ("code", code),
            ("code_verifier", verifier),
            ("grant_type", "authorization_code"),
            ("redirect_uri", client.redirectURI),
        ]).utf8)
        return request
    }

    static func idToken(status: Int, body: Data) throws -> String {
        let json = (try? JSONSerialization.jsonObject(with: body)) as? [String: Any]
        guard status == 200 else {
            // Google quá tải không phải lỗi cấu hình: thử lại là được.
            if status >= 500 || status == 429 { throw SignInError.network }
            throw SignInError.rejected(json?["error"] as? String ?? "http_\(status)")
        }
        guard let token = json?["id_token"] as? String, !token.isEmpty else {
            throw SignInError.rejected("missing_id_token")
        }
        return token
    }

    /// Chỉ giữ ký tự "unreserved". `urlQueryAllowed` để nguyên dấu `+`, mà trong form dấu đó
    /// nghĩa là khoảng trắng.
    static func form(_ fields: [(String, String)]) -> String {
        let safe = CharacterSet(charactersIn:
            "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")
        return fields
            .map { "\($0.0)=\($0.1.addingPercentEncoding(withAllowedCharacters: safe) ?? "")" }
            .joined(separator: "&")
    }
}
