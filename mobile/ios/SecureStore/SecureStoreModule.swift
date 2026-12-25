import Foundation
import React

/// Giữ token phiên trong Keychain để mở lại app không phải đăng nhập.
///
/// Đối ứng phía JavaScript: mobile/src/platform/sessionTokens.ts
@objc(SecureStore)
final class SecureStoreModule: NSObject {

    private let item = KeychainItem(
        service: (Bundle.main.bundleIdentifier ?? "camera") + ".session",
        account: "token",
        defaults: .standard
    )

    /// Tuần tự: ghi rồi xoá phải tới Keychain đúng thứ tự đó.
    private let queue = DispatchQueue(label: "vn.pth.camera.securestore", qos: .userInitiated)

    @objc static func requiresMainQueueSetup() -> Bool { false }

    @objc(read:rejecter:)
    func read(resolve: @escaping RCTPromiseResolveBlock, reject: @escaping RCTPromiseRejectBlock) {
        run(resolve, reject) { try $0.read() }
    }

    @objc(write:resolver:rejecter:)
    func write(
        value: String,
        resolve: @escaping RCTPromiseResolveBlock,
        reject: @escaping RCTPromiseRejectBlock
    ) {
        run(resolve, reject) {
            try $0.write(value)
            return nil
        }
    }

    @objc(clear:rejecter:)
    func clear(resolve: @escaping RCTPromiseResolveBlock, reject: @escaping RCTPromiseRejectBlock) {
        run(resolve, reject) {
            try $0.clear()
            return nil
        }
    }

    private func run(
        _ resolve: @escaping RCTPromiseResolveBlock,
        _ reject: @escaping RCTPromiseRejectBlock,
        _ work: @escaping (KeychainItem) throws -> String?
    ) {
        let item = self.item
        queue.async {
            do {
                resolve(try work(item))
            } catch let failure as KeychainItem.Failure {
                reject("keychain", failure.message, nil)
            } catch {
                reject("keychain", error.localizedDescription, error)
            }
        }
    }
}
