// swift-tools-version:5.9
import PackageDescription

// Gói này chỉ để kiểm thử trên macOS bằng `swift test`. App biên dịch cùng các file trong
// Sources/PTPIP qua CaptureSource.podspec; máy ảnh giả và test không lọt vào app.
let package = Package(
    name: "PTPIP",
    platforms: [.macOS(.v12), .iOS(.v15)],
    targets: [
        .target(name: "PTPIP"),
        // Cố ý KHÔNG phụ thuộc PTPIP: máy ảnh giả tự mã hoá gói tin bằng code riêng, để một
        // lỗi trong bộ mã hoá không tự triệt tiêu ở hai đầu.
        .target(name: "FakePTPCamera"),
        .executableTarget(name: "fake-camera", dependencies: ["FakePTPCamera"]),
        .testTarget(name: "PTPIPTests", dependencies: ["PTPIP", "FakePTPCamera"]),
    ],
    swiftLanguageVersions: [.v5]
)
