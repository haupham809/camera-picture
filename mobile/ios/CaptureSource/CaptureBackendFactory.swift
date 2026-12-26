import Foundation

/// Chỗ DUY NHẤT quyết định app nói chuyện với máy ảnh nào.
///
/// Thêm một đường capture thật thì chỉ đổi nhánh `demo == false` ở đây.
enum CaptureBackendFactory {
    static func make(demo: Bool) -> CameraBackend {
        demo ? MockBackend() : UnavailableBackend()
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
