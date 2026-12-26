import StoreKit
import UIKit

/// Mọi thứ app cần ở StoreKit 2, không phụ thuộc React để test được bằng StoreKitTest.
///
/// Lớp này KHÔNG quyết định ai được dung lượng: nó chỉ chuyển bản giao dịch Apple đã ký
/// lên máy chủ. Vì vậy giao dịch mà máy tự kiểm là không hợp lệ vẫn được chuyển đi —
/// máy chủ sẽ từ chối và người dùng thấy lý do, thay vì tiền bị trừ trong im lặng.
@MainActor
public final class PurchaseStore {

    public static let shared = PurchaseStore()

    public struct Offer {
        public let id: String
        public let title: String
        /// Đã định dạng theo cửa hàng của người mua. Không tự ghép số với ký hiệu tiền.
        public let price: String
        public let periodUnit: String
        public let periodCount: Int
    }

    public struct Receipt {
        public let transactionID: String
        public let jws: String
    }

    public enum Outcome {
        case bought(Receipt)
        /// Chờ người khác duyệt (Ask to Buy) hoặc chờ ngân hàng. Kết quả tới sau qua
        /// `Transaction.updates`.
        case pending
        case cancelled
    }

    public enum Failure: LocalizedError {
        case productNotFound
        case noWindow
        case badAccount

        public var errorDescription: String? {
            switch self {
            case .productNotFound: return "Cửa hàng không còn bán gói này."
            case .noWindow: return "Hãy mở lại ứng dụng rồi thử lại."
            case .badAccount: return "Hãy đăng nhập lại trước khi mua."
            }
        }
    }

    /// Gọi khi có giao dịch tới ngoài lúc bấm mua.
    public var onChange: (() -> Void)?

    private var listener: Task<Void, Never>?
    /// Bản cập nhật của giao dịch đã đóng từ trước (hoàn tiền, thu hồi) không nằm trong
    /// `Transaction.unfinished`, nên giữ ở đây tới khi máy chủ nhận.
    private var updated: [String: Receipt] = [:]

    private init() {}

    /// Phải gọi lúc app khởi động: StoreKit chỉ phát lại giao dịch dở dang một lần, ngay
    /// sau khi mở app, cho ai đang nghe lúc đó.
    public func start() {
        guard listener == nil else { return }
        listener = Task { [weak self] in
            for await result in Transaction.updates {
                self?.received(result)
            }
        }
    }

    private func received(_ result: VerificationResult<Transaction>) {
        let receipt = Self.receipt(result)
        updated[receipt.transactionID] = receipt
        onChange?()
    }

    public func offers(_ ids: [String]) async throws -> [Offer] {
        try await Product.products(for: ids).compactMap { product in
            // Chỉ bán gói tự gia hạn: thiếu chu kỳ thì màn hình không ghi được người mua
            // trả tiền cho bao lâu.
            guard let period = product.subscription?.subscriptionPeriod else { return nil }
            return Offer(
                id: product.id,
                title: product.displayName,
                price: product.displayPrice,
                periodUnit: Self.name(of: period.unit),
                periodCount: period.value
            )
        }
    }

    /// `accountID` đi vào phần Apple ký, nên hoá đơn không dùng được cho tài khoản khác.
    public func purchase(_ id: String, accountID: String) async throws -> Outcome {
        // Không mua khi thiếu mã: giao dịch không gắn với ai thì ai nộp trước người đó được.
        guard let account = UUID(uuidString: accountID) else { throw Failure.badAccount }
        guard let product = try await Product.products(for: [id]).first else {
            throw Failure.productNotFound
        }

        let options: Set<Product.PurchaseOption> = [.appAccountToken(account)]
        let result: Product.PurchaseResult
        if #available(iOS 17.0, *) {
            guard let scene = Self.scene else { throw Failure.noWindow }
            result = try await product.purchase(confirmIn: scene, options: options)
        } else {
            result = try await product.purchase(options: options)
        }

        switch result {
        case .success(let verification): return .bought(Self.receipt(verification))
        case .pending: return .pending
        case .userCancelled: return .cancelled
        @unknown default: return .cancelled
        }
    }

    /// Giao dịch đã trả tiền mà máy chủ chưa xác nhận.
    public func unfinished() async -> [Receipt] {
        var found = updated
        for await result in Transaction.unfinished {
            let receipt = Self.receipt(result)
            found[receipt.transactionID] = receipt
        }
        return Array(found.values)
    }

    /// Gói đang có hiệu lực trên Apple ID này, kể cả đã đóng giao dịch.
    public func entitlements() async -> [Receipt] {
        var found: [Receipt] = []
        for await result in Transaction.currentEntitlements {
            found.append(Self.receipt(result))
        }
        return found
    }

    /// Hỏi lại App Store. Có thể hiện hộp đăng nhập Apple ID nên CHỈ gọi khi người dùng
    /// bấm khôi phục. Trả `false` khi họ đóng hộp đó.
    public func sync() async throws -> Bool {
        do {
            try await AppStore.sync()
            return true
        } catch StoreKitError.userCancelled {
            return false
        }
    }

    /// CHỈ gọi sau khi máy chủ đã nhận giao dịch: đóng rồi thì StoreKit không giao lại.
    public func finish(_ transactionID: String) async {
        updated[transactionID] = nil
        for await result in Transaction.unfinished {
            let transaction = result.unsafePayloadValue
            if String(transaction.id) == transactionID {
                await transaction.finish()
            }
        }
    }

    public func manageSubscriptions() async throws {
        guard let scene = Self.scene else { throw Failure.noWindow }
        try await AppStore.showManageSubscriptions(in: scene)
    }

    private static var scene: UIWindowScene? {
        let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
        return scenes.first { $0.activationState == .foregroundActive } ?? scenes.first
    }

    private static func receipt(_ result: VerificationResult<Transaction>) -> Receipt {
        Receipt(transactionID: String(result.unsafePayloadValue.id), jws: result.jwsRepresentation)
    }

    private static func name(of unit: Product.SubscriptionPeriod.Unit) -> String {
        switch unit {
        case .day: return "day"
        case .week: return "week"
        case .month: return "month"
        case .year: return "year"
        @unknown default: return "unknown"
        }
    }
}
