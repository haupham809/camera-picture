import Foundation

/// Chỗ DUY NHẤT quyết định app nói chuyện với máy ảnh nào.
///
/// Đường thật là PTP/IP qua Wi-Fi; nó chưa được thử với máy ảnh thật nào.
enum CaptureBackendFactory {
    static func make(demo: Bool) -> CameraBackend {
        guard demo else { return PTPIPBackend() }
        #if DEBUG
        // Lập trình viên cần cả hai cùng lúc: máy giả trên simulator, và fake-camera của
        // gói PTPIP qua mạng.
        return CombinedBackend()
        #else
        return MockBackend()
        #endif
    }
}

/// Chế độ dùng thử: máy ảnh giả, có nhãn, do người dùng tự bật.
///
/// Bản phát hành mặc định TẮT: tự hiện một máy ảnh giả thì người dùng tưởng máy của họ đã
/// kết nối. Người duyệt App Store không có máy ảnh nên cũng cần chế độ này. Bản Debug mặc
/// định bật để chạy được ngay trên simulator.
enum DemoMode {
    private static let key = "capture.demoMode"

    static var isOn: Bool {
        get { UserDefaults.standard.object(forKey: key) as? Bool ?? defaultValue }
        set { UserDefaults.standard.set(newValue, forKey: key) }
    }

    private static var defaultValue: Bool {
        #if DEBUG
        true
        #else
        false
        #endif
    }
}
