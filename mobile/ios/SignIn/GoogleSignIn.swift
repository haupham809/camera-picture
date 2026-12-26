import AuthenticationServices
import UIKit

/// Đăng nhập Google bằng trình duyệt hệ thống + PKCE, không kèm SDK.
///
/// Mọi hàm gọi trên luồng chính.
final class GoogleSignIn: NSObject, ASWebAuthenticationPresentationContextProviding {
    struct Credential {
        let idToken: String
        let nonce: String
    }

    private let endpoints: GoogleEndpoints
    private var session: ASWebAuthenticationSession?

    init(endpoints: GoogleEndpoints = GoogleEndpoints()) {
        self.endpoints = endpoints
    }

    /// Trả `nil` khi người dùng tự đóng.
    func start(client: GoogleClient, completion: @escaping (Result<Credential?, Error>) -> Void) {
        let request: GoogleRequest
        do {
            request = try GoogleRequest(client: client, endpoints: endpoints)
        } catch {
            completion(.failure(error))
            return
        }

        // Scheme chỉ khai ở đây, KHÔNG khai trong Info.plist: phiên này tự bắt URL gọi lại,
        // còn khai công khai thì chỉ thêm một đường để app khác gửi URL giả vào.
        let session = ASWebAuthenticationSession(
            url: request.authorizeURL,
            callbackURLScheme: client.scheme
        ) { [weak self] callback, error in
            DispatchQueue.main.async {
                self?.session = nil
                if let error {
                    let cancelled = (error as? ASWebAuthenticationSessionError)?.code == .canceledLogin
                    completion(cancelled ? .success(nil) : .failure(SignInError.rejected("web_session")))
                    return
                }
                do {
                    guard let callback else { throw SignInError.rejected("missing_callback") }
                    guard let code = try request.code(from: callback) else {
                        completion(.success(nil))
                        return
                    }
                    Self.exchange(request, code: code, completion: completion)
                } catch {
                    completion(.failure(error))
                }
            }
        }
        session.presentationContextProvider = self
        // Dùng chung cookie với Safari: người đã đăng nhập Google trên máy chỉ cần chọn tài
        // khoản. Phiên riêng tư bắt gõ lại mật khẩu và mã hai lớp ngay giữa buổi chụp. Cái giá
        // là iOS hỏi "muốn dùng google.com để đăng nhập" một lần, và `prompt=select_account`
        // để không tự vào nhầm tài khoản.
        session.prefersEphemeralWebBrowserSession = false
        self.session = session
        if !session.start() {
            self.session = nil
            completion(.failure(SignInError.rejected("web_session_start")))
        }
    }

    private static func exchange(
        _ request: GoogleRequest,
        code: String,
        completion: @escaping (Result<Credential?, Error>) -> Void
    ) {
        // Phiên mạng tạm: phản hồi chứa token, không được nằm lại trong cache trên đĩa.
        let network = URLSession(configuration: .ephemeral)
        network.dataTask(with: request.tokenRequest(code: code)) { body, response, _ in
            let result: Result<Credential?, Error> = Result {
                guard let body, let status = (response as? HTTPURLResponse)?.statusCode else {
                    throw SignInError.network
                }
                let token = try GoogleRequest.idToken(status: status, body: body)
                return Credential(idToken: token, nonce: request.nonce)
            }
            DispatchQueue.main.async { completion(result) }
        }.resume()
        network.finishTasksAndInvalidate()
    }

    func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor {
        .signInAnchor
    }
}

extension UIWindow {
    /// Cửa sổ để hộp thoại đăng nhập bám vào.
    static var signInAnchor: UIWindow {
        let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
        let scene = scenes.first { $0.activationState == .foregroundActive } ?? scenes.first
        return scene?.windows.first(where: \.isKeyWindow) ?? scene?.windows.first ?? UIWindow()
    }
}
