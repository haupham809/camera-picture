import AuthenticationServices
import UIKit

/// Sign in with Apple. Mọi hàm gọi trên luồng chính.
final class AppleSignIn: NSObject, ASAuthorizationControllerDelegate,
    ASAuthorizationControllerPresentationContextProviding {

    struct Credential {
        let idToken: String
        let nonce: String
        /// Định danh ổn định của người dùng với app này.
        let user: String
        /// Chỉ có ở lần uỷ quyền đầu tiên.
        let name: String?
    }

    private typealias Completion = (Result<Credential?, Error>) -> Void

    private var pending: (nonce: String, completion: Completion)?
    private var controller: ASAuthorizationController?

    /// Trả `nil` khi người dùng tự đóng.
    func start(completion: @escaping (Result<Credential?, Error>) -> Void) {
        let nonce: String
        do {
            nonce = try SignInCrypto.randomToken()
        } catch {
            completion(.failure(error))
            return
        }
        let request = ASAuthorizationAppleIDProvider().createRequest()
        request.requestedScopes = [.fullName, .email]
        request.nonce = SignInCrypto.hashNonce(nonce)

        let controller = ASAuthorizationController(authorizationRequests: [request])
        controller.delegate = self
        controller.presentationContextProvider = self
        pending = (nonce, completion)
        self.controller = controller
        controller.performRequests()
    }

    func authorizationController(
        controller: ASAuthorizationController,
        didCompleteWithAuthorization authorization: ASAuthorization
    ) {
        guard let nonce = pending?.nonce,
              let apple = authorization.credential as? ASAuthorizationAppleIDCredential,
              let token = apple.identityToken.flatMap({ String(data: $0, encoding: .utf8) })
        else {
            finish(.failure(SignInError.rejected("missing_id_token")))
            return
        }
        let name = apple.fullName
            .map { PersonNameComponentsFormatter().string(from: $0) }?
            .trimmingCharacters(in: .whitespacesAndNewlines)
        finish(.success(Credential(
            idToken: token,
            nonce: nonce,
            user: apple.user,
            name: name?.isEmpty == false ? name : nil
        )))
    }

    func authorizationController(
        controller: ASAuthorizationController,
        didCompleteWithError error: Error
    ) {
        let code = (error as? ASAuthorizationError)?.code
        finish(code == .canceled
            ? .success(nil)
            : .failure(SignInError.rejected("apple_\((error as NSError).code)")))
    }

    private func finish(_ result: Result<Credential?, Error>) {
        let completion = pending?.completion
        pending = nil
        controller = nil
        completion?(result)
    }

    func presentationAnchor(for controller: ASAuthorizationController) -> ASPresentationAnchor {
        .signInAnchor
    }
}
