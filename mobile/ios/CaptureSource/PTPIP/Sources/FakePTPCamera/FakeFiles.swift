import CoreGraphics
import Foundation
import ImageIO

/// Ảnh tổng hợp cho máy ảnh giả. Không có ảnh thật nào trong repo.
public enum FakeFiles {
    public static func jpeg(width: Int, height: Int, seed: Int, exifOrientation: Int? = nil) -> Data {
        let ctx = CGContext(data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: 0,
                            space: CGColorSpace(name: CGColorSpace.sRGB)!,
                            bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
        let w = CGFloat(width), h = CGFloat(height)
        let hue = CGFloat(seed * 47 % 360) / 360
        func color(_ phase: CGFloat, _ k: CGFloat) -> CGColor {
            CGColor(red: (0.5 + 0.5 * cos(6.283 * (hue + phase))) * k, green: (0.5 + 0.5 * cos(6.283 * (hue + phase + 0.33))) * k,
                    blue: (0.5 + 0.5 * cos(6.283 * (hue + phase + 0.66))) * k, alpha: 1)
        }
        ctx.setFillColor(color(0, 0.9))
        ctx.fill(CGRect(x: 0, y: 0, width: w, height: h))
        // Nửa dưới tối: nhìn là biết ảnh có bị xoay sai không.
        ctx.setFillColor(color(0.1, 0.35))
        ctx.fill(CGRect(x: 0, y: 0, width: w, height: h * 0.3))
        ctx.setFillColor(color(0.5, 1))
        for i in 0...(seed % 5) {
            ctx.fillEllipse(in: CGRect(x: w * (0.08 + 0.18 * CGFloat(i)), y: h * 0.4, width: h * 0.24, height: h * 0.24))
        }
        let out = NSMutableData()
        let dest = CGImageDestinationCreateWithData(out, "public.jpeg" as CFString, 1, nil)!
        var props: [CFString: Any] = [kCGImageDestinationLossyCompressionQuality: 0.8]
        if let o = exifOrientation { props[kCGImagePropertyOrientation] = o }
        CGImageDestinationAddImage(dest, ctx.makeImage()!, props as CFDictionary)
        CGImageDestinationFinalize(dest)
        return out as Data
    }

    /// File TIFF có cấu trúc như một NEF: IFD0 với hai SubIFD, mỗi SubIFD trỏ tới một JPEG, và
    /// một khối lớn đóng vai dữ liệu cảm biến.
    public static func nef(large: Data, medium: Data, orientation: Int = 1, sensorBytes: Int) -> Data {
        var b = Data("II".utf8)
        func u16(_ v: Int) { b.append(UInt8(v & 255)); b.append(UInt8(v >> 8 & 255)) }
        func u32(_ v: Int) { u16(v & 0xFFFF); u16(v >> 16 & 0xFFFF) }
        func entry(_ tag: Int, _ type: Int, _ count: Int, _ value: Int) {
            u16(tag); u16(type); u32(count)
            if type == 3 { u16(value); u16(0) } else { u32(value) }
        }
        let ifd0 = 8, sub1 = ifd0 + 2 + 3 * 12 + 4, sub2 = sub1 + 2 + 3 * 12 + 4
        let list = sub2 + 2 + 3 * 12 + 4
        let sensor = list + 8, jpg1 = sensor + sensorBytes, jpg2 = jpg1 + large.count
        u16(42); u32(ifd0)
        u16(3); entry(0x0103, 3, 1, 1); entry(0x0112, 3, 1, orientation); entry(0x014A, 4, 2, list); u32(0)
        u16(3); entry(0x0103, 3, 1, 6); entry(0x0201, 4, 1, jpg1); entry(0x0202, 4, 1, large.count); u32(0)
        u16(3); entry(0x0103, 3, 1, 6); entry(0x0201, 4, 1, jpg2); entry(0x0202, 4, 1, medium.count); u32(0)
        u32(sub1); u32(sub2)
        // Mẫu lặp có quy luật để test so được từng byte sau khi tải theo khối.
        b.append(contentsOf: (0..<sensorBytes).lazy.map { UInt8(truncatingIfNeeded: $0 &* 31 &+ $0 >> 9) })
        b.append(large)
        b.append(medium)
        return b
    }

    /// JPEG nhiều ảnh theo CIPA DC-007: ảnh chính, rồi một JPEG xem trước nối đằng sau.
    public static func multiPicture(main: Data, preview: Data) -> Data {
        var m = Data()
        func u16(_ v: Int) { m.append(UInt8(v >> 8 & 255)); m.append(UInt8(v & 255)) }
        func u32(_ v: Int) { u16(v >> 16 & 0xFFFF); u16(v & 0xFFFF) }
        let total = 2 + 2 + 4 + 8 + 2 + 2 * 12 + 4 + 32
        u16(0xFFE2); u16(total - 2)
        m.append(contentsOf: Array("MPF\0".utf8))
        let base = 2 + 8 // tính từ đầu file, sau SOI
        m.append(contentsOf: [0x4D, 0x4D, 0x00, 0x2A]); u32(8)
        u16(2)
        u16(0xB001); u16(4); u32(1); u32(2)
        u16(0xB002); u16(7); u32(32); u32(8 + 2 + 24 + 4)
        u32(0)
        u32(0x0003_0000); u32(main.count + total); u32(0); u32(0)
        u32(0x0001_0002); u32(preview.count); u32(main.count + total - base); u32(0)
        return main.prefix(2) + m + main.dropFirst(2) + preview
    }
}
