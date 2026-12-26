import Foundation
import React
import StoreKit

/// Cầu nối React Native cho `PurchaseStore`.
///
/// Đối ứng phía JavaScript: mobile/src/platform/purchases.ts
@objc(Store)
final class StoreModule: RCTEventEmitter {

    private static let changed = "purchasesChanged"

    override static func requiresMainQueueSetup() -> Bool { false }

    override func supportedEvents() -> [String] { [Self.changed] }

    override func startObserving() {
        Task { @MainActor in
            PurchaseStore.shared.onChange = { [weak self] in
                self?.sendEvent(withName: Self.changed, body: nil)
            }
        }
    }

    override func stopObserving() {
        Task { @MainActor in PurchaseStore.shared.onChange = nil }
    }

    @objc(offers:resolver:rejecter:)
    func offers(
        ids: [String],
        resolve: @escaping RCTPromiseResolveBlock,
        reject: @escaping RCTPromiseRejectBlock
    ) {
        run(resolve, reject) { store in
            try await store.offers(ids).map {
                [
                    "id": $0.id, "title": $0.title, "priceLabel": $0.price,
                    "periodUnit": $0.periodUnit, "periodCount": $0.periodCount,
                ]
            }
        }
    }

    @objc(purchase:accountId:resolver:rejecter:)
    func purchase(
        id: String,
        accountID: String,
        resolve: @escaping RCTPromiseResolveBlock,
        reject: @escaping RCTPromiseRejectBlock
    ) {
        run(resolve, reject) { store in
            switch try await store.purchase(id, accountID: accountID) {
            case .bought(let receipt): return ["status": "bought", "receipt": Self.body(receipt)]
            case .pending: return ["status": "pending"]
            case .cancelled: return ["status": "cancelled"]
            }
        }
    }

    @objc(unfinished:rejecter:)
    func unfinished(resolve: @escaping RCTPromiseResolveBlock, reject: @escaping RCTPromiseRejectBlock) {
        run(resolve, reject) { await $0.unfinished().map(Self.body) }
    }

    @objc(entitlements:rejecter:)
    func entitlements(resolve: @escaping RCTPromiseResolveBlock, reject: @escaping RCTPromiseRejectBlock) {
        run(resolve, reject) { await $0.entitlements().map(Self.body) }
    }

    @objc(sync:rejecter:)
    func sync(resolve: @escaping RCTPromiseResolveBlock, reject: @escaping RCTPromiseRejectBlock) {
        run(resolve, reject) { try await $0.sync() }
    }

    @objc(finish:resolver:rejecter:)
    func finish(
        transactionID: String,
        resolve: @escaping RCTPromiseResolveBlock,
        reject: @escaping RCTPromiseRejectBlock
    ) {
        run(resolve, reject) {
            await $0.finish(transactionID)
            return nil
        }
    }

    @objc(manageSubscriptions:rejecter:)
    func manageSubscriptions(
        resolve: @escaping RCTPromiseResolveBlock,
        reject: @escaping RCTPromiseRejectBlock
    ) {
        run(resolve, reject) {
            try await $0.manageSubscriptions()
            return nil
        }
    }

    private static func body(_ receipt: PurchaseStore.Receipt) -> [String: String] {
        ["id": receipt.transactionID, "jws": receipt.jws]
    }

    private func run(
        _ resolve: @escaping RCTPromiseResolveBlock,
        _ reject: @escaping RCTPromiseRejectBlock,
        _ work: @escaping @MainActor (PurchaseStore) async throws -> Any?
    ) {
        Task { @MainActor in
            do {
                resolve(try await work(.shared))
            } catch {
                reject(Self.code(error), error.localizedDescription, error)
            }
        }
    }

    private static func code(_ error: Error) -> String {
        if error is PurchaseStore.Failure { return "store" }
        if case StoreKitError.networkError = error { return "store_network" }
        if case Product.PurchaseError.purchaseNotAllowed = error { return "store_not_allowed" }
        return "store_unknown"
    }
}
