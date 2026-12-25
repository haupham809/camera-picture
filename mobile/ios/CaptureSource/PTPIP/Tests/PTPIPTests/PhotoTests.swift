import FakePTPCamera
import ImageIO
import XCTest
@testable import PTPIP

final class PhotoTests: XCTestCase {
    private func find(_ d: Data) async throws -> (PTPEmbeddedJPEG?, reads: Int, bytes: Int) {
        var reads = 0, bytes = 0
        let r = try await PTPEmbeddedJPEG.find(size: d.count) { off, n in
            reads += 1
            bytes += n
            return d.subdata(in: off..<off + n)
        }
        return (r, reads, bytes)
    }

    func testPicksSmallestSharpEnoughWithoutReadingTheFile() async throws {
        let large = FakeFiles.jpeg(width: 4128, height: 2752, seed: 1), medium = FakeFiles.jpeg(width: 1620, height: 1080, seed: 1)
        let nef = FakeFiles.nef(large: large, medium: medium, orientation: 8, sensorBytes: 8 << 20)
        let (found, reads, bytes) = try await find(nef)
        let p = try XCTUnwrap(found)
        XCTAssertEqual([p.width, p.height, p.orientation], [1620, 1080, 8])
        XCTAssertEqual(nef.subdata(in: p.offset..<p.offset + p.length), medium)
        XCTAssertLessThan(reads, 6)
        XCTAssertLessThan(bytes, 200_000)
    }

    func testFallsBackToLargestWhenNoneIsSharp() async throws {
        let nef = FakeFiles.nef(large: FakeFiles.jpeg(width: 640, height: 424, seed: 1),
                                medium: FakeFiles.jpeg(width: 160, height: 120, seed: 1), sensorBytes: 1000)
        let (found, _, _) = try await find(nef)
        XCTAssertEqual(found?.width, 640)
    }

    func testMultiPictureJPEG() async throws {
        let main = FakeFiles.jpeg(width: 4128, height: 2752, seed: 2, exifOrientation: 6), preview = FakeFiles.jpeg(width: 1920, height: 1280, seed: 2)
        let file = FakeFiles.multiPicture(main: main, preview: preview)
        let (found, _, _) = try await find(file)
        let p = try XCTUnwrap(found)
        XCTAssertEqual(p.width, 1920)
        XCTAssertEqual(file.subdata(in: p.offset..<p.offset + p.length), preview)
        let (none, _, _) = try await find(main)
        XCTAssertNil(none)
    }

    func testOrientationTagIsReadableByImageIO() async throws {
        let plain = FakeFiles.jpeg(width: 300, height: 200, seed: 3)
        let tagged = await PTPEmbeddedJPEG.tagging(plain, orientation: 8)
        let source = try XCTUnwrap(CGImageSourceCreateWithData(tagged as CFData, nil))
        let props = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any]
        XCTAssertEqual(props?[kCGImagePropertyOrientation] as? Int, 8)
        XCTAssertNotNil(CGImageSourceCreateImageAtIndex(source, 0, nil))
        let same = await PTPEmbeddedJPEG.tagging(plain, orientation: 1)
        XCTAssertEqual(same, plain)
        // JPEG tự ghi hướng thì thẻ của nó mới là thẻ đúng.
        let kept = await PTPEmbeddedJPEG.tagging(tagged, orientation: 3)
        XCTAssertEqual(kept, tagged)
        // JPEG trần, không có khối APP nào.
        let bare = plain.prefix(2) + plain.dropFirst(try XCTUnwrap(plain.range(of: Data([0xFF, 0xDB]))).lowerBound)
        let bareTagged = await PTPEmbeddedJPEG.tagging(bare, orientation: 6)
        XCTAssertEqual(bareTagged.count, bare.count + 36)
    }

    /// Lật byte ngẫu nhiên ở phần cấu trúc: không crash, không đọc ra ngoài file, và số lượt hỏi
    /// máy ảnh vẫn có trần.
    func testCorruptedFilesStayBounded() async throws {
        let small = FakeFiles.jpeg(width: 64, height: 48, seed: 1)
        let files = [FakeFiles.nef(large: small, medium: small, sensorBytes: 200_000), FakeFiles.multiPicture(main: small, preview: small)]
        var rng = Seeded(state: 7)
        for i in 0..<3000 {
            var d = files[i % 2]
            for _ in 0..<Int.random(in: 1...6, using: &rng) {
                d[Int.random(in: 0..<min(400, d.count), using: &rng)] = UInt8.random(in: 0...255, using: &rng)
            }
            var reads = 0
            let size = d.count
            let p = try await PTPEmbeddedJPEG.find(size: size) { off, n in
                XCTAssertTrue(off >= 0 && n > 0 && off + n <= size)
                reads += 1
                return d.subdata(in: off..<off + n)
            }
            XCTAssertLessThanOrEqual(reads, 64)
            if let p { XCTAssertLessThanOrEqual(p.offset + p.length, size) }
        }
    }

    // MARK: - Ghép cặp

    private func photo(_ name: String, _ handle: UInt32, storage: UInt32 = 0x10001, folder: String = "100NZ_8", at: String = "20261225T101112") -> PTPPhoto {
        PTPPhoto(id: PTPPhoto.makeID(body: "b", storage: storage, folder: folder, filename: name, captureDate: at),
                 handle: handle, storage: storage, folder: folder, filename: name, byteSize: 1, capturedAt: at)
    }

    func testPairsCollapseToRaw() {
        var i = PTPCardIndex()
        i.add(photo("DSC_0001.JPG", 1))
        i.add(photo("DSC_0001.NEF", 2, storage: 0x20001))
        i.add(photo("DSC_0001.NEF", 3))
        i.add(photo("DSC_0002.JPG", 4))
        // Cùng tên nhưng khác thư mục, hoặc cùng đường dẫn sau khi format thẻ: ảnh khác.
        i.add(photo("DSC_0001.NEF", 5, folder: "101NZ_8"))
        i.add(photo("DSC_0001.NEF", 6, at: "20261226T101112"))
        XCTAssertEqual(i.photos().map(\.handle), [3, 6, 4, 5])
        XCTAssertEqual(Set(i.photos().map(\.id)).count, 4)
    }

    func testAnnouncedPhotoKeepsItsID() {
        var i = PTPCardIndex()
        let copy = photo("DSC_0001.NEF", 1, storage: 0x20001)
        i.add(copy)
        i.announced.insert(copy.id)
        i.add(photo("DSC_0001.NEF", 2))
        XCTAssertEqual(i.photos().map(\.handle), [1])

        let jpeg = photo("DSC_0002.JPG", 3)
        i.add(jpeg)
        i.announced.insert(jpeg.id)
        let raw = photo("DSC_0002.NEF", 4)
        i.add(raw)
        XCTAssertEqual(i.representatives(of: raw).map(\.handle), [3, 4])
    }

    func testIDAndFormat() {
        XCTAssertEqual(photo("DSC_0001.NEF", 9).id, "b/00010001/100NZ_8/DSC_0001.NEF@20261225T101112")
        XCTAssertEqual(["A.nef", "A.JPG", "A.HIF", "A.TIF"].map { photo($0, 1).format }, ["NEF", "JPEG", "HEIF", "TIFF"])
        XCTAssertEqual(["A.MOV", "A.NEV", "A.WAV", "A", "NC_FLLST.DAT"].filter(PTPPhoto.accepts), [])
    }
}
