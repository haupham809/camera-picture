import Foundation

/// Bản build chưa có đường nào tới máy ảnh thật.
///
/// Báo lỗi rõ ngay khi bắt đầu tìm, thay vì để người dùng nhìn "Đang tìm máy ảnh…" mãi.
final class UnavailableBackend: CameraBackend {
    weak var delegate: CameraBackendDelegate?

    private let error = CaptureError.failed(
        .cameraUnavailable, "Bản ứng dụng này chưa kết nối được máy ảnh thật")

    func startDiscovery() {
        delegate?.backend(self, didFailWith: .cameraUnavailable,
                          message: error.localizedDescription, itemID: nil)
    }

    func stopDiscovery() {}

    func connect(cameraID: String, completion: @escaping (Result<CameraInfo, Error>) -> Void) {
        completion(.failure(error))
    }

    /// Không có gì để ngắt, nên coi như đã ngắt.
    func disconnect(cameraID: String, completion: @escaping (Result<Void, Error>) -> Void) {
        completion(.success(()))
    }

    func listItems(cameraID: String, after: String?, limit: Int,
                   completion: @escaping (Result<[CaptureItem], Error>) -> Void) {
        completion(.failure(error))
    }

    func fetchPreview(cameraID: String, itemID: String,
                      completion: @escaping (Result<LocalImage, Error>) -> Void) {
        completion(.failure(error))
    }

    func fetchOriginal(cameraID: String, itemID: String,
                       progress: @escaping (Int64, Int64) -> Void,
                       completion: @escaping (Result<LocalImage, Error>) -> Void) {
        completion(.failure(error))
    }

    func triggerShutter(cameraID: String, completion: @escaping (Result<CaptureItem, Error>) -> Void) {
        completion(.failure(error))
    }

    func startLiveView(cameraID: String, completion: @escaping (Result<Void, Error>) -> Void) {
        completion(.failure(error))
    }

    func stopLiveView(cameraID: String, completion: @escaping (Result<Void, Error>) -> Void) {
        completion(.success(()))
    }

    func readSettings(cameraID: String, completion: @escaping (Result<[String: Any], Error>) -> Void) {
        completion(.failure(error))
    }

    func writeSetting(cameraID: String, key: String, valueJSON: String,
                      completion: @escaping (Result<Void, Error>) -> Void) {
        completion(.failure(error))
    }
}
