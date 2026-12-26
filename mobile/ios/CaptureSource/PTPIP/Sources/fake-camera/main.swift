import FakePTPCamera
import Foundation

// Máy ảnh PTP/IP giả chạy như một tiến trình, để nối thử từ app trong simulator.
//
//   swift run fake-camera --port 15740 --existing 5 --every 4 [--jpeg] [--no-events] [--lan] [--latency 0.02]
//
// Mặc định chỉ nghe trên 127.0.0.1; `--lan` mở ra mạng nội bộ và quảng bá Bonjour.

setvbuf(stdout, nil, _IOLBF, 0)
let args = CommandLine.arguments
func value(_ name: String) -> String? {
    args.firstIndex(of: name).flatMap { $0 + 1 < args.count ? args[$0 + 1] : nil }
}

var options = FakePTPCamera.Options()
options.sendsEvents = !args.contains("--no-events")
options.latency = Double(value("--latency") ?? "") ?? 0.005
let camera = FakePTPCamera(options: options)
let folder = camera.addFolder("100NZ_8")
let jpeg = args.contains("--jpeg")
camera.onCapture = { $0.shoot(in: folder, jpeg: jpeg) }
for _ in 0..<(Int(value("--existing") ?? "") ?? 0) { camera.shoot(in: folder, jpeg: jpeg) }

let lan = args.contains("--lan")
let port = try camera.start(port: UInt16(value("--port") ?? "") ?? 15740, loopbackOnly: !lan,
                            bonjourName: lan ? "hfoto fake camera" : nil)
print("máy ảnh giả nghe cổng \(port)")

let every = Double(value("--every") ?? "") ?? 0
if every > 0 {
    // Chỉ chụp khi có người nối, để ảnh tới app là ảnh MỚI.
    let timer = DispatchSource.makeTimerSource(queue: .global())
    timer.schedule(deadline: .now() + every, repeating: every)
    timer.setEventHandler {
        guard camera.hasSession else { return }
        camera.shoot(in: folder, jpeg: jpeg)
        print("chụp một tấm")
    }
    timer.resume()
    withExtendedLifetime(timer) { dispatchMain() }
}
dispatchMain()
