import CoreMedia
import CoreVideo
import Foundation
import VideoToolbox

/// ScreenCanvas puts together what a machine shows from the messages it sends
/// over a slow or distant network: parts of the screen, pages to keep and to
/// show again. The messages are described where they are made, in
/// apps/screen/macos/Sources/HermeshScreen/Parts.swift.
///
/// One thread at a time.
public final class ScreenCanvas: @unchecked Sendable {
    /// The parts of a picture, as the machine divides it (Parts.grid).
    static func grid(_ w: Int, _ h: Int) -> [(x: Int, y: Int, w: Int, h: Int)] {
        let mid = w * 8 / 15 & ~15
        return (0 ..< 24).map { i in
            let y = i / 2 * h / 12 & ~15, below = i / 2 == 11 ? h : (i / 2 + 1) * h / 12 & ~15
            return i % 2 == 0 ? (0, y, mid, below - y) : (mid, y, w - mid, below - y)
        }
    }

    /// The part a place of a picture of this size is in.
    public static func part(_ x: Double, _ y: Double, _ w: Int, _ h: Int) -> Int? {
        grid(w, h).firstIndex { Double($0.x) <= x && x < Double($0.x + $0.w) && Double($0.y) <= y && y < Double($0.y + $0.h) }
    }

    /// What is shown now.
    public private(set) var shown: CVPixelBuffer?
    /// When the screen was as each part shows it (µs since 1970, the machine's clock).
    public private(set) var times = [UInt64](repeating: 0, count: 24)

    private var parts: [(x: Int, y: Int, w: Int, h: Int)] = []
    private var kept: [UInt8: CVPixelBuffer] = [:]
    private var sps: Data?, pps: Data?, format: CMVideoFormatDescription?, decoder: VTDecompressionSession?

    public init() {}
    deinit { if let decoder { VTDecompressionSessionInvalidate(decoder) } }

    public enum Outcome { case changed, same, broken }

    /// The pictures can't be followed: nothing is shown until the machine
    /// begins again, with a picture that needs none before it.
    private var lost = true

    /// Takes a message, whole and in the order they were sent. broken: the
    /// machine has to be asked to begin again.
    public func take(_ message: Data) -> Outcome {
        if lost {
            guard message.first == Character("p").asciiValue, message.count > 17, message[message.startIndex + 17] & 0x1F == 7 else { return .same }
            lost = false; kept = [:]; times = times.map { _ in 0 }
        }
        let outcome = put(message)
        if outcome == .broken { forget() }
        return outcome
    }

    /// The first decoder of a process takes a while to come up: it can while
    /// the connection is made. Any thread, which it holds up.
    public static func wakeDecoder() { _ = ScreenCanvas().take(smallest) }

    /// A grey screen of 640 × 480, as the machine's encoder makes it.
    static let smallest = Data("p".utf8) + Data(count: 8) + [0, 0xFF, 0xFF, 0xFF] +
        Data(base64Encoded: "AAAAASdkAB6sVlAoD2QAAAABKO48sAAAAAEluCAf3gjjxv+C04KYnmZODsUFH0+TaK/sfnGJvN2DegAAAwAAAwAEG4Ze5tb6taLiAAADAJqAhILGGGEVDrDUDvFBHUKYQAgAAAMAAAMAAAMAAAMAAAMAAAMAAAMAAAMAAAMAAAcU")!

    /// Lets go of the decoder, which does not outlive the app being away.
    public func forget() {
        lost = true
        if let decoder { VTDecompressionSessionInvalidate(decoder) }
        decoder = nil; format = nil; sps = nil; pps = nil
    }

    private func put(_ message: Data) -> Outcome {
        let m = [UInt8](message.prefix(13))
        guard m.count == 13 else { return .broken }
        let at = m[1 ..< 9].reduce(UInt64(0)) { $0 << 8 | UInt64($1) }, mask = m[9 ..< 13].reduce(UInt32(0)) { $0 << 8 | UInt32($1) }
        let body = message.dropFirst(13)
        func note() { for i in times.indices where mask & 1 << UInt32(i) != 0 { times[i] = max(times[i], at) } }
        switch UnicodeScalar(m[0]) {
        case "p":
            guard let image = decode(body) else { return .broken }
            let w = CVPixelBufferGetWidth(image), h = CVPixelBufferGetHeight(image)
            if parts.isEmpty || shown.map({ CVPixelBufferGetWidth($0) != w || CVPixelBufferGetHeight($0) != h }) ?? true { parts = Self.grid(w, h); shown = nil; kept = [:] }
            if mask == 1 << 24 - 1 { shown = image } else {
                guard let next = paper(w, h, from: shown) else { return .broken }
                copy(parts.indices.filter { mask & 1 << UInt32($0) != 0 }.map { parts[$0] }, image, next)
                shown = next
            }
        case "s":
            guard let id = body.first, let shown else { return .same }
            kept[id] = shown
            return .same
        case "r":
            guard let id = body.first, let page = kept[id] else { return .broken }
            shown = page
        case "w":
            // Under the parts that are there already.
            guard let was = shown, let next = words(Data(body), CVPixelBufferGetWidth(was), CVPixelBufferGetHeight(was)) else { return .same }
            copy(parts.indices.filter { mask & 1 << UInt32($0) != 0 }.map { parts[$0] }, was, next)
            shown = next
        default: return .same // from a machine that has more to say than this knows
        }
        note()
        return .changed
    }

    /// The page drawn here from its words.
    private func words(_ body: Data, _ w: Int, _ h: Int) -> CVPixelBuffer? {
        var drawn: CVPixelBuffer?, transfer: VTPixelTransferSession?
        CVPixelBufferCreate(nil, w, h, kCVPixelFormatType_32BGRA, [kCVPixelBufferIOSurfacePropertiesKey: [:] as CFDictionary] as CFDictionary, &drawn)
        VTPixelTransferSessionCreate(allocator: nil, pixelTransferSessionOut: &transfer)
        guard let drawn, let transfer, let next = paper(w, h, from: nil) else { return nil }
        CVPixelBufferLockBaseAddress(drawn, [])
        let ok = CGContext(data: CVPixelBufferGetBaseAddress(drawn), width: w, height: h, bitsPerComponent: 8, bytesPerRow: CVPixelBufferGetBytesPerRow(drawn), space: CGColorSpaceCreateDeviceRGB(),
                           bitmapInfo: CGImageAlphaInfo.noneSkipFirst.rawValue | CGBitmapInfo.byteOrder32Little.rawValue).map { ScreenWords.draw(body, width: w, height: h, in: $0) } ?? false
        CVPixelBufferUnlockBaseAddress(drawn, [])
        guard ok else { return nil }
        CVBufferSetAttachment(next, kCVImageBufferYCbCrMatrixKey, kCVImageBufferYCbCrMatrix_ITU_R_709_2, .shouldPropagate)
        return VTPixelTransferSessionTransferImage(transfer, from: drawn, to: next) == noErr ? next : nil
    }

    /// A picture to draw on, with what another shows.
    private func paper(_ w: Int, _ h: Int, from: CVPixelBuffer?) -> CVPixelBuffer? {
        var made: CVPixelBuffer?
        CVPixelBufferCreate(nil, w, h, kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange, [kCVPixelBufferIOSurfacePropertiesKey: [:] as CFDictionary] as CFDictionary, &made)
        guard let made else { return nil }
        if let from { copy([(0, 0, w, h)], from, made) } else { // grey
            CVPixelBufferLockBaseAddress(made, [])
            for p in 0 ... 1 { memset(CVPixelBufferGetBaseAddressOfPlane(made, p)!, 128, CVPixelBufferGetBytesPerRowOfPlane(made, p) * h / (p + 1)) }
            CVPixelBufferUnlockBaseAddress(made, [])
        }
        return made
    }

    private func copy(_ places: [(x: Int, y: Int, w: Int, h: Int)], _ from: CVPixelBuffer, _ to: CVPixelBuffer) {
        CVPixelBufferLockBaseAddress(from, .readOnly); CVPixelBufferLockBaseAddress(to, [])
        defer { CVPixelBufferUnlockBaseAddress(from, .readOnly); CVPixelBufferUnlockBaseAddress(to, []) }
        for p in 0 ... 1 {
            guard let a = CVPixelBufferGetBaseAddressOfPlane(from, p), let b = CVPixelBufferGetBaseAddressOfPlane(to, p) else { return }
            let ra = CVPixelBufferGetBytesPerRowOfPlane(from, p), rb = CVPixelBufferGetBytesPerRowOfPlane(to, p)
            for r in places { for y in r.y / (p + 1) ..< (r.y + r.h) / (p + 1) { memcpy(b + y * rb + r.x, a + y * ra + r.x, r.w) } }
        }
    }

    private func decode(_ annexB: Data) -> CVPixelBuffer? {
        var body = Data(capacity: annexB.count + 16)
        for u in Self.units(annexB) {
            switch u[u.startIndex] & 0x1F {
            case 7: if u != sps { sps = u; format = nil }
            case 8: if u != pps { pps = u; format = nil }
            case 9: break
            default:
                var n = UInt32(u.count).bigEndian
                body.append(Data(bytes: &n, count: 4)); body.append(u)
            }
        }
        if format == nil, let sps, let pps {
            sps.withUnsafeBytes { s in pps.withUnsafeBytes { p in
                _ = CMVideoFormatDescriptionCreateFromH264ParameterSets(allocator: nil, parameterSetCount: 2, parameterSetPointers: [s.bindMemory(to: UInt8.self).baseAddress!, p.bindMemory(to: UInt8.self).baseAddress!],
                                                                        parameterSetSizes: [s.count, p.count], nalUnitHeaderLength: 4, formatDescriptionOut: &format)
            } }
            if let decoder { VTDecompressionSessionInvalidate(decoder) }
            decoder = nil
        }
        guard let format, !body.isEmpty else { return nil }
        if decoder == nil {
            VTDecompressionSessionCreate(allocator: nil, formatDescription: format, decoderSpecification: nil,
                                         imageBufferAttributes: [kCVPixelBufferPixelFormatTypeKey: kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange, kCVPixelBufferIOSurfacePropertiesKey: [:] as CFDictionary] as CFDictionary,
                                         outputCallback: nil, decompressionSessionOut: &decoder)
            if let decoder { VTSessionSetProperty(decoder, key: kVTDecompressionPropertyKey_RealTime, value: kCFBooleanTrue) }
        }
        var block: CMBlockBuffer?, sample: CMSampleBuffer?, size = body.count
        guard let decoder,
              CMBlockBufferCreateWithMemoryBlock(allocator: nil, memoryBlock: nil, blockLength: size, blockAllocator: nil, customBlockSource: nil, offsetToData: 0, dataLength: size, flags: 0, blockBufferOut: &block) == noErr, let block,
              body.withUnsafeBytes({ CMBlockBufferReplaceDataBytes(with: $0.baseAddress!, blockBuffer: block, offsetIntoDestination: 0, dataLength: size) }) == noErr,
              CMSampleBufferCreateReady(allocator: nil, dataBuffer: block, formatDescription: format, sampleCount: 1, sampleTimingEntryCount: 0, sampleTimingArray: nil, sampleSizeEntryCount: 1, sampleSizeArray: &size, sampleBufferOut: &sample) == noErr, let sample
        else { return nil }
        nonisolated(unsafe) var image: CVPixelBuffer?
        // Without the asynchronous flag the picture is there when this returns.
        guard VTDecompressionSessionDecodeFrame(decoder, sampleBuffer: sample, flags: [], infoFlagsOut: nil, outputHandler: { _, _, b, _, _ in image = b }) == noErr else { return nil }
        return image
    }

    /// The units of an Annex B stream: what stands between its start codes.
    static func units(_ data: Data) -> [Data] {
        let b = [UInt8](data)
        var out: [Data] = [], start = -1, i = 0
        while i + 3 <= b.count {
            if b[i] == 0, b[i + 1] == 0, b[i + 2] == 1 {
                if start >= 0 { let end = b[i - 1] == 0 ? i - 1 : i; if end > start { out.append(Data(b[start ..< end])) } }
                start = i + 3; i += 3
            } else { i += 1 }
        }
        if start >= 0, start < b.count { out.append(Data(b[start...])) }
        return out
    }
}
