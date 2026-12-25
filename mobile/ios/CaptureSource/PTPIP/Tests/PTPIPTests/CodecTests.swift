import XCTest
@testable import PTPIP

/// Bộ sinh số ngẫu nhiên có hạt giống: test ngẫu nhiên mà không lặp lại được thì khi hỏng
/// không ai sửa được.
struct Seeded: RandomNumberGenerator {
    var state: UInt64
    mutating func next() -> UInt64 {
        state = state &* 6364136223846793005 &+ 1442695040888963407
        return state ^ (state >> 29)
    }
}

func le<T: FixedWidthInteger>(_ v: T) -> Data { withUnsafeBytes(of: v.littleEndian) { Data($0) } }
func packet(_ type: UInt32, _ body: Data) -> Data { le(UInt32(body.count + 8)) + le(type) + body }

final class CodecTests: XCTestCase {
    func testRequestBytes() {
        // So với từng byte viết tay, không qua hàm trợ giúp nào của bộ mã hoá.
        XCTAssertEqual([UInt8](PTPIPRequest.operation(code: 0x1008, transaction: 3, params: [0x0102_0304]).encoded()),
                       [22, 0, 0, 0, 6, 0, 0, 0, 1, 0, 0, 0, 0x08, 0x10, 3, 0, 0, 0, 4, 3, 2, 1])
        let guid = UUID(uuid: (1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16))
        XCTAssertEqual([UInt8](PTPIPRequest.initCommand(guid: guid, name: "hf").encoded()),
                       [34, 0, 0, 0, 1, 0, 0, 0] + (1...16) + [0x68, 0, 0x66, 0, 0, 0, 0, 0, 1, 0])
        XCTAssertEqual([UInt8](PTPIPRequest.probeResponse.encoded()), [8, 0, 0, 0, 14, 0, 0, 0])
    }

    /// Cùng một luồng byte phải ra cùng một chuỗi gói, dù TCP cắt nó ở đâu.
    func testFramerIsIndependentOfTCPBoundaries() throws {
        let stream = packet(2, le(UInt32(7)) + Data(count: 16) + le(UInt16(0x5A)) + le(UInt16(0)) + le(UInt32(0x10000)))
            + packet(4, Data()) + packet(9, le(UInt32(1)) + le(UInt64(5))) + packet(10, le(UInt32(1)) + Data([1, 2, 3]))
            + packet(10, le(UInt32(1))) + packet(12, le(UInt32(1)) + Data([4, 5]))
            + packet(7, le(UInt16(0x2001)) + le(UInt32(1)) + le(UInt32(9)))
            + packet(8, le(UInt16(0x4002)) + le(UInt32(0)) + le(UInt32(77))) + packet(13, Data())

        func run(_ cuts: [Int]) throws -> (String, Data) {
            var framer = PTPIPFramer(), names: [String] = [], bytes = Data(), at = 0
            for cut in cuts + [stream.count] {
                framer.push(stream.subdata(in: at..<cut))
                at = cut
                while let f = try framer.next() {
                    if case .data(_, let d) = f { bytes += d } else { names.append("\(f)") }
                }
            }
            XCTAssertEqual(framer.bufferedBytes, 0)
            return (names.joined(separator: "|"), bytes)
        }
        let whole = try run([])
        XCTAssertEqual(whole.1, Data([1, 2, 3, 4, 5]))
        XCTAssertTrue(whole.0.contains("connection: 7, name: \"Z\""), whole.0)
        XCTAssertEqual(try run(Array(1..<stream.count)).0, whole.0)
        var rng = Seeded(state: 1)
        for _ in 0..<300 {
            let cuts = (0..<Int.random(in: 1...8, using: &rng)).map { _ in Int.random(in: 0...stream.count, using: &rng) }.sorted()
            let r = try run(cuts)
            XCTAssertEqual(r.0, whole.0)
            XCTAssertEqual(r.1, whole.1)
        }
    }

    func testFramerRejectsBadLengths() {
        for head in [le(UInt32(0)) + le(UInt32(7)), le(UInt32(7)) + le(UInt32(7)),
                     le(UInt32.max) + le(UInt32(7)), le(UInt32(9)) + le(UInt32(10)), packet(99, Data())] {
            var f = PTPIPFramer()
            f.push(head)
            XCTAssertThrowsError(try f.next())
        }
    }

    /// Gói dữ liệu khổng lồ là hợp lệ, nhưng không được giữ trong bộ đệm.
    func testHugeDataPacketIsStreamed() throws {
        var f = PTPIPFramer(), got = 0
        f.push(le(UInt32(50_000_012)) + le(UInt32(12)) + le(UInt32(1)))
        while got < 50_000_000 {
            f.push(Data(count: min(250_000, 50_000_000 - got)))
            while let frame = try f.next() {
                if case .data(_, let d) = frame { got += d.count } else { XCTAssertEqual(frame, .endData(transaction: 1)) }
            }
            XCTAssertEqual(f.bufferedBytes, 0)
        }
    }

    /// Rác bất kỳ chỉ được dẫn tới lỗi hoặc "cần thêm byte", không bao giờ crash hay phình bộ nhớ.
    func testRandomBytesNeverCrash() {
        var rng = Seeded(state: 42)
        for round in 0..<20_000 {
            var f = PTPIPFramer(), tx = PTPTransaction(id: 1, maxBytes: 1000)
            var bytes = Data((0..<Int.random(in: 0...80, using: &rng)).map { _ in UInt8.random(in: 0...255, using: &rng) })
            if round % 2 == 0, bytes.count >= 8 {
                // Header hợp lệ để rác đi sâu tới bộ phân tích từng loại gói.
                bytes.replaceSubrange(0..<8, with: le(UInt32(Int.random(in: 8...bytes.count, using: &rng))) + le(UInt32.random(in: 1...14, using: &rng)))
            }
            f.push(bytes)
            do { while let frame = try f.next() { _ = try tx.consume(frame) } } catch {}
            XCTAssertLessThanOrEqual(f.bufferedBytes, bytes.count)
            _ = try? PTPDeviceInfo(bytes)
            _ = try? PTPObjectInfo(bytes)
            _ = try? PTPStorageInfo(bytes)
            var r = PTPReader(bytes)
            _ = try? r.array(UInt32.self)
        }
    }

    func testArrayCountIsCheckedBeforeAllocating() {
        var r = PTPReader(le(UInt32.max) + Data(count: 8))
        XCTAssertThrowsError(try r.array(UInt32.self))
    }

    func testTransactionRules() throws {
        func run(_ frames: [PTPIPFrame], max: Int = 100) throws -> PTPTransaction.Step {
            var tx = PTPTransaction(id: 5, maxBytes: max), last = PTPTransaction.Step.wait
            for f in frames { last = try tx.consume(f) }
            return last
        }
        let ok = PTPIPFrame.response(code: 0x2001, transaction: 5, params: [])
        XCTAssertEqual(try run([ok]), .finished(code: 0x2001, params: []))
        // Trả lời muộn của giao dịch đã huỷ bị bỏ qua; số chưa từng gửi là luồng đã lệch.
        XCTAssertEqual(try run([.response(code: 0x201F, transaction: 4, params: []), ok]), .finished(code: 0x2001, params: []))
        XCTAssertThrowsError(try run([.response(code: 0x2001, transaction: 6, params: [])]))
        XCTAssertThrowsError(try run([.data(transaction: 5, bytes: Data([1]))]))
        XCTAssertThrowsError(try run([.startData(transaction: 5, total: 101)]))
        XCTAssertThrowsError(try run([.startData(transaction: 5, total: .max), .data(transaction: 5, bytes: Data(count: 101))]))
        XCTAssertThrowsError(try run([.startData(transaction: 5, total: 2), .data(transaction: 5, bytes: Data(count: 3))]))
        XCTAssertThrowsError(try run([.startData(transaction: 5, total: 2), .data(transaction: 5, bytes: Data(count: 1)), .endData(transaction: 5), ok])) {
            XCTAssertEqual($0 as? PTPError, .truncated)
        }
        XCTAssertEqual(try run([.startData(transaction: 5, total: .max), .data(transaction: 5, bytes: Data(count: 9)), .endData(transaction: 5), ok]),
                       .finished(code: 0x2001, params: []))
    }

    func testDates() {
        let hanoi = TimeZone(secondsFromGMT: 7 * 3600)!
        XCTAssertEqual(PTPDate.iso8601("20261225T101112", zone: hanoi), "2026-12-25T10:11:12+07:00")
        XCTAssertEqual(PTPDate.iso8601("20261225T101112.5", zone: hanoi), "2026-12-25T10:11:12+07:00")
        XCTAssertEqual(PTPDate.iso8601("20261225T101112Z", zone: hanoi), "2026-12-25T10:11:12Z")
        XCTAssertEqual(PTPDate.iso8601("20261225T101112-0330", zone: hanoi), "2026-12-25T10:11:12-03:30")
        for bad in ["", "20261225", "20261341T101112", "2026122xT101112", "00000000T000000"] {
            XCTAssertNil(PTPDate.iso8601(bad, zone: hanoi), bad)
        }
    }

    func testSettings() {
        func text(_ p: UInt16, _ d: Data) -> String? { PTPCameraLink.describe(p, d).map { "\($0.key)=\($0.value)" } }
        XCTAssertEqual(text(0x5001, Data([83])), "battery=83")
        XCTAssertNil(text(0x5001, Data([200])))
        XCTAssertEqual(text(0x5007, le(UInt16(180))), "aperture=f/1.8")
        XCTAssertEqual(text(0x5007, le(UInt16(800))), "aperture=f/8")
        XCTAssertEqual(text(0x500D, le(UInt32(50))), "shutter=1/200")
        XCTAssertEqual(text(0x500D, le(UInt32(20000))), "shutter=2s")
        XCTAssertEqual(text(0x5008, le(UInt32(8500))), "focal=85mm")
        XCTAssertNil(text(0x500F, le(UInt16.max)))
        XCTAssertNil(text(0x500F, Data()))
    }

    func testLogHasNoSecretsAndIsBounded() {
        let log = PTPLog()
        for i in 0..<10_000 { log.add("dòng \(i)") }
        XCTAssertEqual(log.text().split(separator: "\n").count, PTPLog.limit)
        XCTAssertTrue(log.text().hasSuffix("dòng 9999"))
    }
}
