import Accelerate
import CoreGraphics
import CoreVideo

/// Pictures between RGB and 4:2:0, BT.709 video range, the way the capture gives them.
struct Yuv {
    static func pixels(_ image: CGImage, y: Int = 0, width: Int, height: Int) -> [UInt8] {
        var p = [UInt8](repeating: 255, count: width * height * 4)
        p.withUnsafeMutableBytes { b in
            let c = CGContext(data: b.baseAddress, width: width, height: height, bitsPerComponent: 8, bytesPerRow: width * 4, space: CGColorSpaceCreateDeviceRGB(),
                              bitmapInfo: CGImageAlphaInfo.premultipliedFirst.rawValue | CGBitmapInfo.byteOrder32Little.rawValue)!
            c.draw(image, in: CGRect(x: 0, y: height - image.height + y, width: image.width, height: image.height))
        }
        return p
    }

    static func i420(_ bgra: [UInt8], width w: Int, height h: Int) -> [UInt8] {
        var o = [UInt8](repeating: 0, count: w * h * 3 / 2)
        bgra.withUnsafeBufferPointer { s in o.withUnsafeMutableBufferPointer { d in
            let u = w * h, v = w * h * 5 / 4
            for y in 0 ..< h { for x in 0 ..< w {
                let i = (y * w + x) * 4
                d[y * w + x] = UInt8((Int(s[i + 2]) * 11966 + Int(s[i + 1]) * 40254 + Int(s[i]) * 4064 + 1_081_344) >> 16)
            } }
            for y in stride(from: 0, to: h, by: 2) { for x in stride(from: 0, to: w, by: 2) {
                var r = 0, g = 0, b = 0
                for (dy, dx) in [(0, 0), (0, 1), (1, 0), (1, 1)] { let i = ((y + dy) * w + x + dx) * 4; b += Int(s[i]); g += Int(s[i + 1]); r += Int(s[i + 2]) }
                let c = y / 2 * (w / 2) + x / 2
                d[u + c] = UInt8(clamping: (-r * 6596 - g * 22189 + b * 28784 + 33_554_432 + 131_072) >> 18)
                d[v + c] = UInt8(clamping: (r * 28784 - g * 26145 - b * 2639 + 33_554_432 + 131_072) >> 18)
            } }
        } }
        return o
    }

    static func image(_ p: [UInt8], width w: Int, height h: Int) -> CGImage {
        var o = [UInt8](repeating: 255, count: w * h * 4)
        p.withUnsafeBufferPointer { s in o.withUnsafeMutableBufferPointer { d in
            let ub = w * h, vb = w * h * 5 / 4
            for y in 0 ..< h { for x in 0 ..< w {
                let c = y / 2 * (w / 2) + x / 2, l = (Int(s[y * w + x]) - 16) * 76309, u = Int(s[ub + c]) - 128, v = Int(s[vb + c]) - 128, i = (y * w + x) * 4
                d[i + 2] = UInt8(clamping: (l + 117_489 * v + 32768) >> 16)
                d[i + 1] = UInt8(clamping: (l - 13975 * u - 34925 * v + 32768) >> 16)
                d[i] = UInt8(clamping: (l + 138_438 * u + 32768) >> 16)
            } }
        } }
        return CGContext(data: &o, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4, space: CGColorSpaceCreateDeviceRGB(),
                         bitmapInfo: CGImageAlphaInfo.noneSkipFirst.rawValue | CGBitmapInfo.byteOrder32Little.rawValue)!.makeImage()!
    }

    static func image(bgra: [UInt8], width w: Int, height h: Int) -> CGImage {
        var o = bgra
        return CGContext(data: &o, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4, space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.noneSkipFirst.rawValue | CGBitmapInfo.byteOrder32Little.rawValue)!.makeImage()!
    }

    static func buffer(_ p: [UInt8], width w: Int, height h: Int) -> CVPixelBuffer {
        var pb: CVPixelBuffer?
        CVPixelBufferCreate(nil, w, h, kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange, [kCVPixelBufferIOSurfacePropertiesKey: [:] as CFDictionary] as CFDictionary, &pb)
        CVPixelBufferLockBaseAddress(pb!, []); defer { CVPixelBufferUnlockBaseAddress(pb!, []) }
        let y = CVPixelBufferGetBaseAddressOfPlane(pb!, 0)!.assumingMemoryBound(to: UInt8.self), c = CVPixelBufferGetBaseAddressOfPlane(pb!, 1)!.assumingMemoryBound(to: UInt8.self)
        let sy = CVPixelBufferGetBytesPerRowOfPlane(pb!, 0), sc = CVPixelBufferGetBytesPerRowOfPlane(pb!, 1)
        p.withUnsafeBufferPointer { s in
            for r in 0 ..< h { memcpy(y + r * sy, s.baseAddress! + r * w, w) }
            for r in 0 ..< h / 2 { for x in 0 ..< w / 2 { c[r * sc + 2 * x] = s[w * h + r * w / 2 + x]; c[r * sc + 2 * x + 1] = s[w * h * 5 / 4 + r * w / 2 + x] } }
        }
        return pb!
    }

    static func planes(_ pb: CVPixelBuffer) -> [UInt8] {
        CVPixelBufferLockBaseAddress(pb, .readOnly); defer { CVPixelBufferUnlockBaseAddress(pb, .readOnly) }
        let w = CVPixelBufferGetWidth(pb), h = CVPixelBufferGetHeight(pb)
        let y = CVPixelBufferGetBaseAddressOfPlane(pb, 0)!.assumingMemoryBound(to: UInt8.self), c = CVPixelBufferGetBaseAddressOfPlane(pb, 1)!.assumingMemoryBound(to: UInt8.self)
        let sy = CVPixelBufferGetBytesPerRowOfPlane(pb, 0), sc = CVPixelBufferGetBytesPerRowOfPlane(pb, 1)
        var o = [UInt8](repeating: 0, count: w * h * 3 / 2)
        o.withUnsafeMutableBufferPointer { d in
            for r in 0 ..< h { memcpy(d.baseAddress! + r * w, y + r * sy, w) }
            for r in 0 ..< h / 2 { for x in 0 ..< w / 2 { d[w * h + r * w / 2 + x] = c[r * sc + 2 * x]; d[w * h * 5 / 4 + r * w / 2 + x] = c[r * sc + 2 * x + 1] } }
        }
        return o
    }
}
