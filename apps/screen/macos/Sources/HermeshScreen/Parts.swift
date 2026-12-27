import CoreMedia
import CoreVideo
import Foundation
import VideoToolbox

/// Parts makes the messages of a session on a slow or distant network
/// (internal/screen/flow), one each time the network has room: from the
/// screen as it is then, so that nothing sent is out of date.
///
/// The screen is sent in 24 parts, the ones the viewer looks at first, each
/// readable as it comes and then sharper. The viewer keeps the last 8 pages:
/// one that comes back is shown again at once. bench/weaknet compares this
/// with sending whole pictures, and runs this very file.
///
/// A message is its kind (1 byte), when the screen was as it says (8, µs
/// since 1970), the parts that are then right in what the viewer shows (4, a
/// bit each), and:
///
///     p: H.264, Annex B: a picture in which those parts are right
///     s: a number (1): keep what is shown now under it
///     r: a number (1): show what is kept under it
///     w: a page's words, to show until their parts come (Words.swift)
///     c: where what was typed went (Caret.swift); not of the picture, and sent at once
///
/// ScreenCanvas.swift in HermeshKit is the viewer's end.
final class Parts {
    /// The parts of a picture: 12 rows of two, the left one a little wider,
    /// on the encoder's blocks. ScreenCanvas.swift has the same.
    static func grid(_ w: Int, _ h: Int) -> [(x: Int, y: Int, w: Int, h: Int)] {
        let mid = w * 8 / 15 & ~15
        return (0 ..< 24).map { i in
            let y = i / 2 * h / 12 & ~15, below = i / 2 == 11 ? h : (i / 2 + 1) * h / 12 & ~15
            return i % 2 == 0 ? (0, y, mid, below - y) : (mid, y, w - mid, below - y)
        }
    }

    /// The ladder of quality, the encoder's QP: just readable, then clear, then sharp.
    static let steps = [38, 30, 24]
    private static let none = 999

    let width: Int, height: Int
    /// What the viewer is zoomed in on, in fractions of the screen.
    var view = CGRect(x: 0, y: 0, width: 1, height: 1) { didSet { order = nil } }

    private let parts: [(x: Int, y: Int, w: Int, h: Int)]
    private var order: (near: [Int], all: [Int])?
    private let newCodec: (Int, Int) -> PartsCodec?
    private var codec: PartsCodec?
    /// The encoder gave nothing, as when other programs keep it busy: next is worth asking again, though nothing changed.
    private(set) var failed = false
    private var decoded: Planes // what the viewer's decoder holds, once follow() was called
    private var behind = false // it was not, since the last picture
    private var held: [Planes?] // the screen each part of what the viewer shows is from
    private var stream: [Planes?] // and each part of what its decoder holds: not the same once a kept page is shown again
    private var level: [Int]
    private struct Page { var screen: Planes, held: [Planes?], level: [Int], id: UInt8 }
    private var kept: [Page] = []
    private var ids: UInt8 = 0
    private var cur: Planes?
    private var curAt: UInt64 = 0
    private var saved = false // the page shown now is kept already
    private var bigAt: UInt64 = 0, big = false
    private var moving = false
    private var words: Data?
    private var perPart = 0.0 // the bytes each part took in the last message of several
    private var opening = true // nothing but the first screen was sent

    init(width: Int, height: Int, codec: @escaping (Int, Int) -> PartsCodec? = PartsCodec.init) {
        self.width = width; self.height = height; newCodec = codec
        parts = Parts.grid(width, height)
        decoded = Planes(width, height)
        held = parts.map { _ in nil }; stream = held; level = parts.map { _ in Parts.none }
    }

    /// The viewer lost what it had: from the beginning.
    func reset() {
        codec = nil; behind = false; kept = []; cur = nil; saved = false; words = nil; opening = true
        held = parts.map { _ in nil }; stream = held; level = parts.map { _ in Parts.none }
    }

    /// Finds what the viewer's decoder makes of the last picture, which the next is made from. A message
    /// need not wait for it: called once that is sent, or by next.
    func follow() {
        guard behind else { return }
        behind = false
        if let now = codec?.decode() { decoded = now } else { reset() }
    }

    /// Words of the screen as it was at a time, for the viewer to show meanwhile.
    func offer(words w: Data, at: UInt64) { if at == curAt { words = w } }

    /// Whether so much is still to come, and so slowly, that words would be read before it. Not of
    /// the first page: there is nothing to look at meanwhile, and its first parts are there sooner.
    func wantsWords(_ bps: Double) -> Bool { bps < 600_000 && !opening && !moving && level.filter { $0 == Parts.none }.count >= parts.count / 2 }

    private func same(_ i: Int, _ a: Planes?, _ b: Planes) -> Bool { a === b || a.map { $0.same(parts[i], b) } ?? false }

    /// The next message for a network of bps, or nil when the viewer has all
    /// there is. screen is the latest picture, at when it was captured.
    func next(_ screen: Planes, at: UInt64, now: UInt64, bps: Double) -> Data? {
        follow()
        failed = false
        if order == nil {
            let v = CGRect(x: view.minX * Double(width), y: view.minY * Double(height), width: view.width * Double(width), height: view.height * Double(height))
            let near = parts.indices.filter { v.intersects(CGRect(x: parts[$0].x, y: parts[$0].y, width: parts[$0].w, height: parts[$0].h).insetBy(dx: 8, dy: 8)) }
            order = (near, near + parts.indices.filter { !near.contains($0) })
        }
        let (near, all) = order!
        if cur !== screen {
            let before = cur, changed = before.map { b in parts.indices.filter { !same($0, b, screen) }.count } ?? 0
            // It moves (much of it changed twice within half a second, or in two messages running where they are slow):
            // as much of it at once as arrives soon, or the viewer sees it torn.
            moving = changed >= 4 && bigAt > 0 && (now - bigAt < 500_000 || big)
            if changed >= 4, !moving, !saved, let before { // another page, or a menu or a dialog on this one: keep it, as far as it came
                let id = kept.first { $0.screen === before }?.id ?? ids % 8
                if id == ids % 8 { ids &+= 1 }
                kept.removeAll { $0.id == id }; kept.append(Page(screen: before, held: held, level: level, id: id))
                saved = true
                return message("s", held, before) + [id]
            }
            if changed >= 4 { bigAt = now }
            opening = before == nil
            big = changed >= 4
            cur = screen; curAt = at; saved = false; words = nil
            // A page seen before, or most of it: a real one never comes back quite the same. What differs is sent after it.
            func right(_ h: [Planes?]) -> Int { parts.indices.filter { same($0, h[$0], screen) }.count }
            if changed >= 4 || before == nil, let k = kept.max(by: { right($0.held) < right($1.held) }), right(k.held) >= max(parts.count / 2, right(held) + 4) {
                held = k.held; level = k.level
                return message("r", held, screen) + [k.id]
            }
        } else { big = false; moving = false }
        let ladder = bps < 1_500_000 ? Parts.steps : Array(Parts.steps.dropFirst())
        // A message is a fraction of a second, so what comes next does not wait long.
        let coarse = bps < 600_000 ? 2 : bps < 3_000_000 ? 6 : parts.count, finer = bps < 3_000_000 ? coarse / 2 : coarse
        let stale = all.filter { !same($0, held[$0], screen) }
        for i in stale { level[i] = Parts.none }
        if let w = words, wantsWords(bps) { words = nil; return message("w", held, screen) + w }
        // What is looked at comes first, to its sharpest; then the rest.
        let first = near.allSatisfy { level[$0] <= ladder.last! } ? all : near
        let low = first.map { level[$0] }.max()!
        guard let qp = ladder.first(where: { $0 < low }) else { return nil }
        // While it moves: what the network carries in 0.6 s, going by the message before; the rest with the next.
        let soon = perPart > 0 ? max(2, Int(0.6 * bps / 8 / perPart)) : parts.count
        let target = moving ? Array(stale.prefix(soon)) : Array(first.filter { level[$0] == low }.prefix(low == Parts.none ? coarse : finer))
        let source = Planes(copy: decoded)
        for i in target { source.take(parts[i], from: screen); level[i] = qp; held[i] = screen; stream[i] = screen }
        if codec == nil { codec = newCodec(width, height) }
        guard let h264 = codec?.encode(source, qp: qp) else { reset(); failed = true; return nil }
        behind = true
        if target.count > 1 { perPart = Double(h264.count) / Double(target.count) }
        return message("p", stream, screen) + h264
    }

    private func message(_ kind: Character, _ has: [Planes?], _ screen: Planes) -> Data {
        var mask = UInt32(0)
        for i in parts.indices where same(i, has[i], screen) { mask |= 1 << UInt32(i) }
        var o = Data([kind.asciiValue!])
        for s in stride(from: 56, through: 0, by: -8) { o.append(UInt8(curAt >> UInt64(s) & 255)) }
        for s in stride(from: 24, through: 0, by: -8) { o.append(UInt8(mask >> UInt32(s) & 255)) }
        return o
    }
}

/// A picture as the capture gives it (4:2:0, two planes), in memory of its own.
final class Planes {
    let w: Int, h: Int
    let y: UnsafeMutablePointer<UInt8> // the rows of light, then half as many of colour

    init(_ w: Int, _ h: Int) {
        self.w = w; self.h = h
        y = .allocate(capacity: w * h * 3 / 2)
        memset(y, 128, w * h * 3 / 2)
    }
    convenience init(copy p: Planes) { self.init(p.w, p.h); memcpy(y, p.y, w * h * 3 / 2) }
    convenience init(_ image: CVPixelBuffer) {
        self.init(CVPixelBufferGetWidth(image), CVPixelBufferGetHeight(image))
        CVPixelBufferLockBaseAddress(image, .readOnly)
        defer { CVPixelBufferUnlockBaseAddress(image, .readOnly) }
        for p in 0 ... 1 {
            guard let from = CVPixelBufferGetBaseAddressOfPlane(image, p) else { return }
            let row = CVPixelBufferGetBytesPerRowOfPlane(image, p)
            for r in 0 ..< h / (p + 1) { memcpy(y + (p * h + r) * w, from + r * row, w) }
        }
    }
    deinit { y.deallocate() }

    func fill(_ image: CVPixelBuffer) {
        CVPixelBufferLockBaseAddress(image, [])
        defer { CVPixelBufferUnlockBaseAddress(image, []) }
        for p in 0 ... 1 {
            guard let to = CVPixelBufferGetBaseAddressOfPlane(image, p) else { return }
            let row = CVPixelBufferGetBytesPerRowOfPlane(image, p)
            for r in 0 ..< h / (p + 1) { memcpy(to + r * row, y + (p * h + r) * w, w) }
        }
    }

    func same(_ p: (x: Int, y: Int, w: Int, h: Int), _ o: Planes) -> Bool {
        for r in p.y ..< p.y + p.h where memcmp(y + r * w + p.x, o.y + r * w + p.x, p.w) != 0 { return false }
        for r in h + p.y / 2 ..< h + (p.y + p.h) / 2 where memcmp(y + r * w + p.x, o.y + r * w + p.x, p.w) != 0 { return false }
        return true
    }
    func take(_ p: (x: Int, y: Int, w: Int, h: Int), from o: Planes) {
        for r in p.y ..< p.y + p.h { memcpy(y + r * w + p.x, o.y + r * w + p.x, p.w) }
        for r in h + p.y / 2 ..< h + (p.y + p.h) / 2 { memcpy(y + r * w + p.x, o.y + r * w + p.x, p.w) }
    }
}

/// The encoder at a quality asked for each time, and what a decoder makes of it.
final class PartsCodec {
    private let width: Int, height: Int
    private var encoder: VTCompressionSession?, decoder: VTDecompressionSession?
    private var began = false
    private var last: CMSampleBuffer? // not decoded yet

    init?(width: Int, height: Int) {
        self.width = width; self.height = height
        VTCompressionSessionCreate(allocator: nil, width: Int32(width), height: Int32(height), codecType: kCMVideoCodecType_H264,
                                   encoderSpecification: [kVTVideoEncoderSpecification_EnableLowLatencyRateControl: kCFBooleanTrue] as CFDictionary, imageBufferAttributes: nil,
                                   compressedDataAllocator: nil, outputCallback: nil, refcon: nil, compressionSessionOut: &encoder)
        guard let e = encoder else { return nil }
        for (k, v) in [(kVTCompressionPropertyKey_RealTime, kCFBooleanTrue as CFTypeRef), (kVTCompressionPropertyKey_ProfileLevel, kVTProfileLevel_H264_High_AutoLevel),
                       (kVTCompressionPropertyKey_AllowFrameReordering, kCFBooleanFalse), (kVTCompressionPropertyKey_MaxKeyFrameInterval, 360_000 as CFNumber),
                       (kVTCompressionPropertyKey_ExpectedFrameRate, 30 as CFNumber), (kVTCompressionPropertyKey_AverageBitRate, 20_000_000 as CFNumber)] { VTSessionSetProperty(e, key: k, value: v) }
    }

    /// Makes a decoder, for 640 × 480, and lets go of it: the first of a process takes long to come up.
    @discardableResult static func wakeDecoder() -> Bool {
        let sps: [UInt8] = [39, 100, 0, 30, 172, 86, 80, 40, 15, 100], pps: [UInt8] = [40, 238, 60, 176]
        var format: CMVideoFormatDescription?, decoder: VTDecompressionSession?
        sps.withUnsafeBufferPointer { s in pps.withUnsafeBufferPointer { p in
            _ = CMVideoFormatDescriptionCreateFromH264ParameterSets(allocator: nil, parameterSetCount: 2, parameterSetPointers: [s.baseAddress!, p.baseAddress!], parameterSetSizes: [s.count, p.count], nalUnitHeaderLength: 4, formatDescriptionOut: &format)
        } }
        if let format { VTDecompressionSessionCreate(allocator: nil, formatDescription: format, decoderSpecification: nil, imageBufferAttributes: nil, outputCallback: nil, decompressionSessionOut: &decoder) }
        if let decoder { VTDecompressionSessionInvalidate(decoder) }
        return decoder != nil
    }

    deinit {
        if let encoder { VTCompressionSessionInvalidate(encoder) }
        if let decoder { VTDecompressionSessionInvalidate(decoder) }
    }

    /// The picture as Annex B. The encoder may leave a picture out: it is
    /// given again until it does not.
    func encode(_ p: Planes, qp: Int) -> Data? {
        guard let encoder else { return nil }
        for k in [kVTCompressionPropertyKey_MaxAllowedFrameQP, kVTCompressionPropertyKey_MinAllowedFrameQP] { VTSessionSetProperty(encoder, key: k, value: qp as CFNumber) }
        var image: CVPixelBuffer?
        CVPixelBufferCreate(nil, width, height, kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange, [kCVPixelBufferIOSurfacePropertiesKey: [:] as CFDictionary] as CFDictionary, &image)
        guard let image else { return nil }
        p.fill(image)
        for _ in 0 ..< 30 {
            let done = DispatchSemaphore(value: 0)
            nonisolated(unsafe) var sample: CMSampleBuffer?
            let props = began ? nil : [kVTEncodeFrameOptionKey_ForceKeyFrame: kCFBooleanTrue] as CFDictionary
            guard VTCompressionSessionEncodeFrame(encoder, imageBuffer: image, presentationTimeStamp: CMClockGetTime(CMClockGetHostTimeClock()), duration: .invalid, frameProperties: props, infoFlagsOut: nil, outputHandler: { _, _, s in sample = s; done.signal() }) == noErr else { return nil }
            done.wait()
            guard let sample else { continue }
            began = true
            last = sample
            return Encoder.annexB(sample)
        }
        return nil
    }

    /// The last picture as the viewer will have it.
    func decode() -> Planes? {
        guard let sample = last, let format = CMSampleBufferGetFormatDescription(sample) else { return nil }
        last = nil
        if decoder == nil {
            VTDecompressionSessionCreate(allocator: nil, formatDescription: format, decoderSpecification: nil, imageBufferAttributes: [kCVPixelBufferPixelFormatTypeKey: kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange] as CFDictionary, outputCallback: nil, decompressionSessionOut: &decoder)
        }
        nonisolated(unsafe) var seen: Planes?
        guard let decoder, VTDecompressionSessionDecodeFrame(decoder, sampleBuffer: sample, flags: [], infoFlagsOut: nil, outputHandler: { _, _, im, _, _ in seen = im.map(Planes.init) }) == noErr else { return nil }
        return seen
    }
}
