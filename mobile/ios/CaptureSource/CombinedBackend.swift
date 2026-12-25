#if DEBUG
import Foundation

/// Máy thật qua Wi-Fi và máy giả cùng lúc, CHỈ ở bản Debug: lập trình viên cần cả hai mà không
/// phải build lại. Bản phát hành không được có máy giả trong danh sách.
final class CombinedBackend: CameraBackend {
    private let wifi = PTPIPBackend()
    private let mock = MockBackend()

    weak var delegate: CameraBackendDelegate? {
        didSet {
            wifi.delegate = delegate
            mock.delegate = delegate
        }
    }

    private func owner(_ id: String) -> CameraBackend { id.hasPrefix(PTPIPBackend.idPrefix) ? wifi : mock }

    func startDiscovery() {
        wifi.startDiscovery()
        mock.startDiscovery()
    }

    func stopDiscovery() {
        wifi.stopDiscovery()
        mock.stopDiscovery()
    }

    var acceptsManualAddress: Bool { true }
    func addCamera(address: String) throws -> CameraInfo { try wifi.addCamera(address: address) }
    func debugLog() -> String? { wifi.debugLog() }

    func connect(cameraID: String, completion: @escaping (Result<CameraInfo, Error>) -> Void) {
        owner(cameraID).connect(cameraID: cameraID, completion: completion)
    }
    func disconnect(cameraID: String, completion: @escaping (Result<Void, Error>) -> Void) {
        owner(cameraID).disconnect(cameraID: cameraID, completion: completion)
    }
    func listItems(cameraID: String, after: String?, limit: Int, completion: @escaping (Result<[CaptureItem], Error>) -> Void) {
        owner(cameraID).listItems(cameraID: cameraID, after: after, limit: limit, completion: completion)
    }
    func fetchPreview(cameraID: String, itemID: String, completion: @escaping (Result<LocalImage, Error>) -> Void) {
        owner(cameraID).fetchPreview(cameraID: cameraID, itemID: itemID, completion: completion)
    }
    func fetchOriginal(cameraID: String, itemID: String, progress: @escaping (Int64, Int64) -> Void,
                       completion: @escaping (Result<LocalImage, Error>) -> Void) {
        owner(cameraID).fetchOriginal(cameraID: cameraID, itemID: itemID, progress: progress, completion: completion)
    }
    func triggerShutter(cameraID: String, completion: @escaping (Result<CaptureItem, Error>) -> Void) {
        owner(cameraID).triggerShutter(cameraID: cameraID, completion: completion)
    }
    func startLiveView(cameraID: String, completion: @escaping (Result<Void, Error>) -> Void) {
        owner(cameraID).startLiveView(cameraID: cameraID, completion: completion)
    }
    func stopLiveView(cameraID: String, completion: @escaping (Result<Void, Error>) -> Void) {
        owner(cameraID).stopLiveView(cameraID: cameraID, completion: completion)
    }
    func readSettings(cameraID: String, completion: @escaping (Result<[String: Any], Error>) -> Void) {
        owner(cameraID).readSettings(cameraID: cameraID, completion: completion)
    }
    func writeSetting(cameraID: String, key: String, valueJSON: String, completion: @escaping (Result<Void, Error>) -> Void) {
        owner(cameraID).writeSetting(cameraID: cameraID, key: key, valueJSON: valueJSON, completion: completion)
    }
}
#endif
