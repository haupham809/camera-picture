import FakePTPCamera
import Network
import XCTest
@testable import PTPIP

/// Phiên thật qua TCP thật tới máy ảnh giả.
final class CameraTests: XCTestCase {
    private var cameras: [FakePTPCamera] = []
    private var links: [PTPCameraLink] = []

    override func tearDown() async throws {
        for l in links { await l.close() }
        for c in cameras { c.stop() }
        links = []
        cameras = []
    }

    private final class Inbox: @unchecked Sendable {
        private let lock = NSLock()
        private var items: [PTPLinkEvent] = []
        func add(_ e: PTPLinkEvent) { lock.withLock { items.append(e) } }
        var names: [String] {
            lock.withLock { items.compactMap { if case .captured(let p) = $0 { return p.filename } else { return nil } } }
        }
        var photos: [PTPPhoto] {
            lock.withLock { items.compactMap { if case .captured(let p) = $0 { return p } else { return nil } } }
        }
        var closed: [PTPError] {
            lock.withLock { items.compactMap { if case .closed(let e) = $0 { return e } else { return nil } } }
        }
    }

    private func makeCamera(_ body: (inout FakePTPCamera.Options) -> Void = { _ in }) throws -> (FakePTPCamera, UInt16) {
        var o = FakePTPCamera.Options()
        body(&o)
        let c = FakePTPCamera(options: o)
        cameras.append(c)
        return (c, try c.start())
    }

    private var fast: PTPLinkOptions {
        var o = PTPLinkOptions()
        o.pollFast = 0.1
        o.pollSlow = 0.3
        o.pairGrace = 0.15
        o.shutterTimeout = 2
        o.timings.probeAfter = 0.2
        o.timings.silence = 0.6
        o.timings.busySilence = 1.5
        o.timings.drain = 0.5
        o.timings.busyDelay = 0.01
        return o
    }

    private func connect(_ port: UInt16, guid: UUID = UUID(), announced: Set<String> = [], options: PTPLinkOptions? = nil,
                         log: PTPLog = PTPLog()) async throws -> (PTPCameraLink, Inbox) {
        let link = try await PTPCameraLink.open(
            dial: { try await NWChannel.open(.hostPort(host: "127.0.0.1", port: .init(rawValue: port)!), timeout: 3) },
            guid: guid, name: "test", announced: announced, options: options ?? fast, log: log)
        links.append(link)
        let inbox = Inbox()
        Task { for await e in link.events { inbox.add(e) } }
        return (link, inbox)
    }

    private func eventually(_ what: String, timeout: TimeInterval = 5, _ ok: () async -> Bool, line: UInt = #line) async {
        let end = Date().addingTimeInterval(timeout)
        while Date() < end {
            if await ok() { return }
            try? await Task.sleep(nanoseconds: 10_000_000)
        }
        XCTFail("chờ mãi không thấy: \(what)", line: line)
    }

    private func assertThrows<T>(_ expected: PTPError, line: UInt = #line, _ run: () async throws -> T) async {
        do {
            _ = try await run()
            XCTFail("phải lỗi \(expected)", line: line)
        } catch { XCTAssertEqual(error as? PTPError, expected, line: line) }
    }

    private let raw = FakeFiles.nef(large: FakeFiles.jpeg(width: 2400, height: 1600, seed: 1),
                                    medium: FakeFiles.jpeg(width: 1620, height: 1080, seed: 1), sensorBytes: 3 << 20)

    // MARK: - Kết nối

    func testConnectListAndCapabilities() async throws {
        let (cam, port) = try makeCamera { $0.fragment = 7 }
        let folder = cam.addFolder("100NZ_8")
        for i in 1...3 { cam.add("DSC_000\(i).NEF", in: folder, date: "2026122\(i)T101112", data: Data(count: 10)) }
        cam.add("DSC_0009.MOV", in: folder, date: "20261225T101112", data: Data(count: 10))
        let (link, inbox) = try await connect(port)
        XCTAssertEqual(link.device.model, "Z 8 (PTP/IP giả)")
        XCTAssertTrue(link.canBrowse && link.canPreviewCheaply && link.canTrigger && link.canReadSettings)
        let photos = try await link.allPhotos()
        XCTAssertEqual(photos.map(\.filename), ["DSC_0001.NEF", "DSC_0002.NEF", "DSC_0003.NEF"])
        XCTAssertTrue(photos[0].id.hasSuffix("/00010001/100NZ_8/DSC_0001.NEF@20261221T101112"), photos[0].id)
        XCTAssertFalse(photos[0].id.contains("0000001"), "số serial không được lộ trong id")
        let settings = try await link.settings()
        XCTAssertEqual(settings["battery"] as? Int, 83)
        XCTAssertEqual(settings["aperture"] as? String, "f/1.8")
        XCTAssertNil(settings["focal"], "máy từ chối thuộc tính này thì phải bỏ, không điền bừa")
        XCTAssertEqual(inbox.names, [], "ảnh có sẵn không phải ảnh vừa chụp")
    }

    func testCapabilitiesFollowDeviceInfo() async throws {
        let (_, port) = try makeCamera { $0.operations = [0x1001, 0x1002, 0x1003, 0x1004, 0x1007, 0x1008, 0x1009] }
        let (link, _) = try await connect(port)
        XCTAssertTrue(link.canBrowse)
        XCTAssertFalse(link.canPreviewCheaply || link.canTrigger || link.canThumb || link.canReadSettings)
    }

    func testInitFailReasons() async throws {
        for (reason, error) in [(1, PTPError.rejected), (2, .hostBusy), (3, .initFailed(3)), (77, .initFailed(77))] as [(UInt32, PTPError)] {
            let (_, port) = try makeCamera { $0.initFail = reason }
            await assertThrows(error) { try await self.connect(port) }
        }
    }

    func testNothingListening() async throws {
        let (cam, port) = try makeCamera()
        cam.stop()
        do {
            _ = try await connect(port)
            XCTFail("phải lỗi")
        } catch PTPError.unreachable {
        } catch { XCTFail("\(type(of: error)) \(error)") }
    }

    // MARK: - Ảnh mới

    func testNewPhotoByEvent() async throws {
        let (cam, port) = try makeCamera()
        let folder = cam.addFolder("100NZ_8")
        cam.add("OLD.NEF", in: folder, date: "20261225T101112", data: Data(count: 9))
        var o = fast
        o.pollFast = 60 // chỉ còn đường sự kiện
        let (_, inbox) = try await connect(port, options: o)
        cam.add("NEW.NEF", in: folder, date: "20261225T101113", data: Data(count: 9))
        await eventually("ảnh mới") { inbox.names == ["NEW.NEF"] }
    }

    func testNewPhotoByPollingWhenCameraSendsNoEvents() async throws {
        let (cam, port) = try makeCamera { $0.sendsEvents = false }
        let folder = cam.addFolder("100NZ_8")
        cam.add("OLD.NEF", in: folder, date: "20261225T101112", data: Data(count: 9))
        let (_, inbox) = try await connect(port)
        cam.add("NEW.NEF", in: folder, date: "20261225T101113", data: Data(count: 9))
        // Máy sang thư mục mới giữa buổi chụp.
        let next = cam.addFolder("101NZ_8")
        cam.add("NEW2.NEF", in: next, date: "20261225T101114", data: Data(count: 9))
        await eventually("hai ảnh mới") { inbox.names == ["NEW.NEF", "NEW2.NEF"] }
        try await Task.sleep(nanoseconds: 300_000_000)
        XCTAssertEqual(inbox.names.count, 2, "mỗi ảnh chỉ báo một lần")
    }

    func testPairIsReportedOnceWhicheverFileComesFirst() async throws {
        for jpegFirst in [true, false] {
            let (cam, port) = try makeCamera()
            let folder = cam.addFolder("100NZ_8")
            let (link, inbox) = try await connect(port)
            let names = jpegFirst ? ["A.JPG", "A.NEF"] : ["A.NEF", "A.JPG"]
            for n in names { cam.add(n, in: folder, date: "20261225T101112", data: Data(count: 9)) }
            await eventually("cặp ảnh") { inbox.names == ["A.NEF"] }
            try await Task.sleep(nanoseconds: 300_000_000)
            XCTAssertEqual(inbox.names, ["A.NEF"])
            let listed = try await link.allPhotos()
            XCTAssertEqual(listed.map(\.id), inbox.photos.map(\.id), "duyệt thẻ phải ra đúng id đã báo")
        }
    }

    func testJPEGOnlyShooterWaitsOnlyOnce() async throws {
        let (cam, port) = try makeCamera()
        let folder = cam.addFolder("100NZ_8")
        var o = fast
        o.pairGrace = 0.4
        let (_, inbox) = try await connect(port, options: o)
        cam.add("A.JPG", in: folder, date: "20261225T101112", data: Data(count: 9))
        await eventually("tấm đầu") { inbox.names == ["A.JPG"] }
        let began = Date()
        cam.add("B.JPG", in: folder, date: "20261225T101113", data: Data(count: 9))
        await eventually("tấm sau") { inbox.names == ["A.JPG", "B.JPG"] }
        XCTAssertLessThan(Date().timeIntervalSince(began), 0.35)
    }

    /// Lỗi nặng nhất có thể có ở đây là kéo ảnh của khách khác vào buổi chụp.
    func testPhotosOnSwappedCardAreNotNew() async throws {
        let (cam, port) = try makeCamera()
        let folder = cam.addFolder("100NZ_8")
        cam.add("OLD.NEF", in: folder, date: "20261225T101112", data: Data(count: 9))
        let (_, inbox) = try await connect(port)
        cam.sendEvent(0x4005, [0x0001_0001])
        let other = cam.addFolder("200NZ_8")
        for i in 0..<5 { cam.add("KHACH_\(i).NEF", in: other, date: "20260101T101112", data: Data(count: 9), announce: false) }
        cam.sendEvent(0x4004, [0x0001_0001])
        cam.add("MOI.NEF", in: other, date: "20261225T111112", data: Data(count: 9))
        await eventually("ảnh chụp sau khi thay thẻ") { inbox.names.contains("MOI.NEF") }
        // Khe thứ hai xuất hiện giữa chừng.
        cam.add("KHE2.NEF", in: 0, storage: 0x0002_0001, date: "20260101T101112", data: Data(count: 9), announce: false)
        cam.setStores([0x0001_0001, 0x0002_0001])
        try await Task.sleep(nanoseconds: 800_000_000)
        XCTAssertEqual(inbox.names, ["MOI.NEF"])
    }

    func testFileStillBeingWrittenIsRetried() async throws {
        let (cam, port) = try makeCamera()
        let folder = cam.addFolder("100NZ_8")
        let (_, inbox) = try await connect(port)
        cam.inject(.respond(0x200F), on: 0x1008, times: 2)
        cam.add("A.NEF", in: folder, date: "20261225T101112", data: Data(count: 9))
        await eventually("ảnh sau hai lần bị từ chối") { inbox.names == ["A.NEF"] }
    }

    func testTrigger() async throws {
        let (cam, port) = try makeCamera()
        let folder = cam.addFolder("100NZ_8")
        cam.onCapture = { $0.add("SHOT.NEF", in: folder, date: "20261225T101112", data: Data(count: 9)) }
        let (link, _) = try await connect(port)
        let p = try await link.trigger()
        XCTAssertEqual(p.filename, "SHOT.NEF")
        cam.onCapture = nil // máy nhận lệnh nhưng không lấy nét được
        await assertThrows(.timedOut) { try await link.trigger() }
    }

    // MARK: - Lấy ảnh

    func testPreviewReadsOnlyAPartOfTheFile() async throws {
        let (cam, port) = try makeCamera()
        let folder = cam.addFolder("100NZ_8")
        cam.add("A.NEF", in: folder, date: "20261225T101112", data: raw, thumb: Data([0xFF, 0xD8, 1]))
        let (link, _) = try await connect(port)
        let all = try await link.allPhotos()
        let p = try XCTUnwrap(all.first)
        let thumb = try await link.thumbnail(p)
        XCTAssertEqual(thumb, Data([0xFF, 0xD8, 1]))
        let got = try await link.preview(p)
        let jpeg = try XCTUnwrap(got)
        let size = await PTPEmbeddedJPEG.dimensions(of: jpeg)
        XCTAssertEqual(size?.width, 1620)
        let asked = cam.operationLog.filter { $0.code == 0x101B }.reduce(0) { $0 + Int($1.params[2]) }
        XCTAssertLessThan(asked, raw.count / 4)
        XCTAssertFalse(cam.operationLog.contains { $0.code == 0x1009 })
    }

    func testDownloadIsExactAndResumable() async throws {
        let (cam, port) = try makeCamera()
        let folder = cam.addFolder("100NZ_8")
        cam.add("A.NEF", in: folder, date: "20261225T101112", data: raw)
        let (link, _) = try await connect(port)
        let all = try await link.allPhotos()
        for offset in [0, 1_234_567] {
            var got = Data(raw.prefix(offset)), marks: [Int] = []
            try await link.download(all[0], from: offset, write: { got += $0 }, progress: { marks.append($0) })
            XCTAssertEqual(got, raw)
            XCTAssertEqual(marks.last, raw.count)
        }
    }

    func testWholeObjectWhenPartialIsMissing() async throws {
        let (cam, port) = try makeCamera { $0.operations.removeAll { $0 == 0x101B }; $0.dataPacket = 0 }
        let folder = cam.addFolder("100NZ_8")
        cam.add("A.NEF", in: folder, date: "20261225T101112", data: raw)
        let (link, _) = try await connect(port)
        let all = try await link.allPhotos()
        var got = Data()
        try await link.download(all[0], from: 0, write: { got += $0 }, progress: { _ in })
        XCTAssertEqual(got, raw)
    }

    /// Tải một file lớn không được giữ đường truyền: ảnh mới phải hiện ra trước khi tải xong.
    func testNewPhotoAndPreviewCutIntoBigDownload() async throws {
        let (cam, port) = try makeCamera { $0.latency = 0.01 }
        let folder = cam.addFolder("100NZ_8")
        cam.add("BIG.NEF", in: folder, date: "20261225T101112", data: raw)
        var o = fast
        o.chunk = 32 << 10
        let (link, inbox) = try await connect(port, options: o)
        let all = try await link.allPhotos()
        let done = Inbox()
        let big = Task {
            try await link.download(all[0], from: 0, write: { _ in }, progress: { _ in })
            done.add(.captured(all[0]))
        }
        cam.add("NEW.NEF", in: folder, date: "20261225T101113", data: raw)
        await eventually("ảnh mới") { !inbox.photos.isEmpty }
        let preview = try await link.preview(inbox.photos[0])
        XCTAssertNotNil(preview)
        XCTAssertEqual(done.names, [], "file lớn phải còn đang tải")
        big.cancel()
        _ = try? await big.value
        let still = try await link.allPhotos()
        XCTAssertEqual(still.count, 2, "huỷ tải không được làm hỏng phiên")
    }

    /// Lỗi ghi đĩa giữa một lần tải KHÔNG chia khối: gửi Cancel, và phiên không được treo.
    func testSinkErrorCancelsWholeObject() async throws {
        struct DiskFull: Error {}
        let (cam, port) = try makeCamera { $0.operations.removeAll { $0 == 0x101B } }
        let folder = cam.addFolder("100NZ_8")
        cam.add("A.NEF", in: folder, date: "20261225T101112", data: raw + Data(count: 6 << 20))
        let (link, _) = try await connect(port)
        let all = try await link.allPhotos()
        do {
            try await link.download(all[0], from: 0, write: { _ in throw DiskFull() }, progress: { _ in })
            XCTFail("phải lỗi")
        } catch { XCTAssertTrue(error is DiskFull, "\(error)") }
        await eventually("gói Cancel") { cam.cancelled.count == 1 }
        let still = try await link.allPhotos()
        XCTAssertEqual(still.count, 1)
    }

    // MARK: - Khi mọi thứ hỏng

    func testDeviceBusyIsRetriedThenReported() async throws {
        let (cam, port) = try makeCamera()
        let folder = cam.addFolder("100NZ_8")
        cam.add("A.NEF", in: folder, date: "20261225T101112", data: raw)
        let (link, _) = try await connect(port)
        let all = try await link.allPhotos()
        cam.inject(.respond(0x2019), on: 0x101B, times: 3)
        let ok = try await link.preview(all[0])
        XCTAssertNotNil(ok)
        cam.inject(.respond(0x2019), on: 0x101B, times: 50)
        await assertThrows(.response(0x2019)) { try await link.preview(all[0]) }
    }

    func testLosingTheCameraAtAnyPoint() async throws {
        let faults: [(FakePTPCamera.Fault, String)] = [
            (.drop, "đứt"), (.dropMidData, "đứt giữa dữ liệu"), (.silence, "im lặng"),
            (.wrongTransaction, "sai mã giao dịch"), (.hugeLength, "độ dài khổng lồ"), (.hugeTotal, "tổng khổng lồ"),
        ]
        for (fault, name) in faults {
            // Cả lúc đang nối lẫn lúc đang lấy ảnh.
            for code: UInt16 in [0x1001, 0x1007, 0x1008, 0x101B] {
                let (cam, port) = try makeCamera { $0.answersProbes = false }
                let folder = cam.addFolder("100NZ_8")
                cam.add("A.NEF", in: folder, date: "20261225T101112", data: raw)
                cam.inject(fault, on: code)
                let began = Date()
                var inbox: Inbox?
                do {
                    let (link, box) = try await connect(port)
                    inbox = box
                    let all = try await link.allPhotos()
                    _ = try await link.preview(all[0])
                    XCTFail("\(name) ở \(PTPLog.hex(code)) phải báo lỗi")
                } catch let e as PTPError {
                    XCTAssertTrue(e.isFatal, "\(name) ở \(PTPLog.hex(code)): \(e)")
                }
                XCTAssertLessThan(Date().timeIntervalSince(began), 4, name)
                if let inbox { await eventually("sự kiện mất kết nối, \(name)") { inbox.closed.count == 1 } }
                cam.stop()
            }
        }
    }

    func testTruncatedReplyFailsOnlyThatTransaction() async throws {
        let (cam, port) = try makeCamera()
        let folder = cam.addFolder("100NZ_8")
        cam.add("A.NEF", in: folder, date: "20261225T101112", data: raw)
        let (link, inbox) = try await connect(port)
        let all = try await link.allPhotos()
        cam.inject(.truncate, on: 0x101B)
        await assertThrows(.truncated) { try await link.preview(all[0]) }
        let again = try await link.preview(all[0])
        XCTAssertNotNil(again)
        XCTAssertEqual(inbox.closed, [])
    }

    func testIdleDropIsNoticed() async throws {
        let (cam, port) = try makeCamera()
        let (_, inbox) = try await connect(port)
        cam.dropConnections()
        await eventually("mất kết nối") { inbox.closed.count == 1 }
    }

    func testGarbageOnEventChannelClosesSession() async throws {
        let (cam, port) = try makeCamera()
        let (_, inbox) = try await connect(port)
        cam.sendRawEvent(Data(repeating: 0xFF, count: 32))
        await eventually("đóng phiên") { inbox.closed.count == 1 }
    }

    /// Máy bận lâu nhưng vẫn trả lời ProbeRequest thì phải chờ tiếp, không được coi là đã mất.
    func testProbeKeepsSlowTransactionAlive() async throws {
        let (cam, port) = try makeCamera()
        let folder = cam.addFolder("100NZ_8")
        cam.add("A.NEF", in: folder, date: "20261225T101112", data: raw)
        var o = fast
        o.pollFast = 60
        let (link, _) = try await connect(port, options: o)
        cam.sendProbe()
        cam.update { $0.latency = 1 } // lâu hơn ngưỡng im lặng 0,6 giây
        let all = try await link.allPhotos()
        XCTAssertEqual(all.count, 1)
        XCTAssertGreaterThan(cam.probeCount, 0)
    }

    func testReconnectKeepsGUIDAndIDs() async throws {
        let (cam, port) = try makeCamera()
        let folder = cam.addFolder("100NZ_8")
        let guid = UUID()
        let (link, inbox) = try await connect(port, guid: guid)
        // JPEG trước và RAW không tới kịp: id JPEG đã lên máy chủ.
        cam.add("A.JPG", in: folder, date: "20261225T101112", data: Data(count: 9))
        await eventually("ảnh đầu") { inbox.names == ["A.JPG"] }
        let before = try await link.allPhotos().map(\.id)
        let announced = await link.announced
        cam.dropConnections()
        await eventually("mất kết nối") { inbox.closed.count == 1 }

        cam.renumberHandles()
        cam.add("B.NEF", in: folder + 5000, date: "20261225T101200", data: Data(count: 9)) // chụp lúc mất mạng
        let (again, second) = try await connect(port, guid: guid, announced: announced)
        let after = try await again.allPhotos().map(\.id)
        XCTAssertEqual(after.count, 2)
        XCTAssertTrue(after.contains(before[0]))
        XCTAssertEqual(second.names, [], "ảnh lỡ được tìm lại bằng duyệt thẻ, không báo như ảnh vừa chụp")
        XCTAssertEqual(Set(cam.seenGUIDs).count, 1)
    }

    func testSecondPhoneIsToldCameraIsBusy() async throws {
        let (_, port) = try makeCamera()
        _ = try await connect(port)
        await assertThrows(.hostBusy) { try await self.connect(port) }
    }

    func testLogNamesNoFilesOrSerial() async throws {
        let (cam, port) = try makeCamera { $0.serial = "SERIAL123" }
        let folder = cam.addFolder("100NZ_8")
        cam.add("BIMAT.NEF", in: folder, date: "20261225T101112", data: raw)
        let log = PTPLog()
        let (link, _) = try await connect(port, log: log)
        _ = try await link.preview(try await link.allPhotos()[0])
        let text = log.text()
        XCTAssertTrue(text.contains("0x101B → 0x2001"), text)
        for secret in ["SERIAL123", "BIMAT", "100NZ_8"] { XCTAssertFalse(text.contains(secret), secret) }
    }
}
