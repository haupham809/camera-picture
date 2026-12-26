// Kiểm thử phần thuần của SignInFlow.swift. Chạy trên máy Mac, không cần simulator:
//
//   cd mobile/ios/SignIn && swiftc SignInFlow.swift Tests/main.swift -o /tmp/signin-test && /tmp/signin-test

import Foundation

var failures = 0
func check(_ name: String, _ ok: Bool) {
    print("\(ok ? "  ✓" : "  ✗") \(name)")
    if !ok { failures += 1 }
}
func failure<T>(_ work: () throws -> T) -> SignInError? {
    do { _ = try work(); return nil } catch { return error as? SignInError }
}

print("Nonce và PKCE")
// Cùng giá trị với TestHashNonceVector ở backend.
check("băm nonce khớp server", SignInCrypto.hashNonce("abc")
    == "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")
// Ví dụ trong RFC 7636, phụ lục B.
check("code_challenge đúng RFC 7636",
    SignInCrypto.codeChallenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk")
    == "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM")
let token = try SignInCrypto.randomToken()
check("chuỗi ngẫu nhiên 43 ký tự base64url", token.count == 43
    && token.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "-" || $0 == "_") })
check("mỗi lần một khác", try SignInCrypto.randomToken() != token)

print("Client ID")
let client = GoogleClient(id: " 123-abc.apps.googleusercontent.com\n")!
check("scheme là client ID viết ngược", client.scheme == "com.googleusercontent.apps.123-abc")
check("redirect_uri", client.redirectURI == "com.googleusercontent.apps.123-abc:/oauth2redirect")
for bad in [nil, "", "$(HFOTO_GOOGLE_CLIENT_ID)", ".apps.googleusercontent.com", "GOCSPX-bi-mat",
            "a b.apps.googleusercontent.com", "123-abc.apps.googleusercontent.com.ke-xau.com"] {
    check("từ chối \(bad ?? "nil")", GoogleClient(id: bad) == nil)
}

print("URL xin quyền")
let request = try GoogleRequest(client: client)
let query = URLComponents(url: request.authorizeURL, resolvingAgainstBaseURL: false)!.queryItems!
func param(_ name: String) -> String? { query.first { $0.name == name }?.value }
check("gửi nonce đã băm, không gửi bản gốc", param("nonce") == SignInCrypto.hashNonce(request.nonce)
    && !request.authorizeURL.absoluteString.contains(request.nonce))
check("PKCE S256, không lộ verifier", param("code_challenge_method") == "S256"
    && param("code_challenge") == SignInCrypto.codeChallenge(request.verifier)
    && !request.authorizeURL.absoluteString.contains(request.verifier))
check("nonce, state, verifier khác nhau", Set([request.nonce, request.state, request.verifier]).count == 3)
check("luôn cho chọn tài khoản", param("prompt") == "select_account")

print("URL gọi lại")
func callback(_ query: String) -> URL { URL(string: "\(client.redirectURI)?\(query)")! }
check("lấy và giải mã code",
    try request.code(from: callback("state=\(request.state)&code=4%2F0Ab&scope=x")) == "4/0Ab")
check("sai state", failure { try request.code(from: callback("state=khac&code=x")) } == .stateMismatch)
check("thiếu state", failure { try request.code(from: callback("code=x")) } == .stateMismatch)
check("state lặp lại",
    failure { try request.code(from: callback("state=\(request.state)&state=x&code=x")) } == .stateMismatch)
check("từ chối quyền là huỷ, không phải lỗi",
    try request.code(from: callback("state=\(request.state)&error=access_denied")) == nil)
check("từ chối với state sai vẫn là lỗi",
    failure { try request.code(from: callback("state=x&error=access_denied")) } == .stateMismatch)
check("lỗi khác giữ mã lỗi",
    failure { try request.code(from: callback("state=\(request.state)&error=invalid_scope")) } == .rejected("invalid_scope"))
check("thiếu code",
    failure { try request.code(from: callback("state=\(request.state)")) } == .rejected("missing_code"))

print("Đổi code lấy token")
let exchange = request.tokenRequest(code: "4/a+b&c=d")
let body = String(data: exchange.httpBody!, encoding: .utf8)!
check("POST form", exchange.httpMethod == "POST"
    && exchange.value(forHTTPHeaderField: "Content-Type") == "application/x-www-form-urlencoded")
check("code được mã hoá trọn vẹn", body.contains("code=4%2Fa%2Bb%26c%3Dd&"))
check("gửi verifier, không có client_secret", body.contains("code_verifier=\(request.verifier)&")
    && !body.contains("secret"))
func parse(_ status: Int, _ json: String) throws -> String {
    try GoogleRequest.idToken(status: status, body: Data(json.utf8))
}
check("lấy id_token", try parse(200, #"{"id_token":"a.b.c","access_token":"x"}"#) == "a.b.c")
check("thiếu id_token", failure { try parse(200, "{}") } == .rejected("missing_id_token"))
check("mã lỗi của Google", failure { try parse(400, #"{"error":"invalid_grant"}"#) } == .rejected("invalid_grant"))
check("lỗi không phải JSON", failure { try parse(403, "<html>") } == .rejected("http_403"))
check("Google quá tải coi như lỗi mạng", failure { try parse(503, "") } == .network)

print(failures == 0 ? "\nTất cả đạt" : "\n\(failures) bài hỏng")
exit(failures == 0 ? 0 : 1)
