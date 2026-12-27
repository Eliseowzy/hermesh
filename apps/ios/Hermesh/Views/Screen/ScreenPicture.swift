import CoreMedia
import HermeshKit
import UIKit
import VideoToolbox

/// Shows the machine's frames, each as soon as it arrives: no clock, no
/// queue. Frames come as H.264 in Annex B, a keyframe with its parameter
/// sets first.
///
/// A frame is decoded on the thread that brings it and becomes a layer's
/// contents there and then, in a transaction of its own: it is on screen at
/// the next refresh. Measured on the Simulator against letting
/// AVSampleBufferDisplayLayer decode and show it, this is 6 ms sooner, and
/// 3 ms sooner than going through the main thread, which may be busy with
/// the owner's fingers (docs/computer-control.md §5).
final class ScreenPictureView: UIView {
    // What show uses, on the thread that feeds frames, under lock.
    private nonisolated let lock = NSLock()
    // Stop flag and callback guarded apart from decode/flush so close() never blocks the main thread.
    private nonisolated let stopLock = NSLock()
    private nonisolated(unsafe) let picture = CALayer()
    /// The letters typed that the picture does not have yet, over it.
    private let typed = CALayer()
    private var typedPlace = CGRect.zero // in fractions of the picture
    private nonisolated(unsafe) var sps: Data?
    private nonisolated(unsafe) var pps: Data?
    private nonisolated(unsafe) var format: CMVideoFormatDescription?
    private nonisolated(unsafe) var decoder: VTDecompressionSession?
    private nonisolated(unsafe) var canvas = ScreenCanvas()
    private nonisolated(unsafe) var waitingForKey = true
    private nonisolated(unsafe) var lastKeyframeRequest: TimeInterval = 0
    private nonisolated(unsafe) var shown = false
    private nonisolated(unsafe) var stopped = false
    private nonisolated(unsafe) var needsKeyframe: (@Sendable () -> Void)?

    /// Called (on the thread that feeds frames) when the frames it has can't
    /// be shown and a keyframe is needed.
    var onNeedsKeyframe: (@Sendable () -> Void)? {
        get { stopLock.withLock { needsKeyframe } }
        set { stopLock.withLock { needsKeyframe = newValue } }
    }

    /// Called when the first frame was shown.
    var onFirstFrame: (() -> Void)?

    override init(frame: CGRect) {
        super.init(frame: frame)
        isUserInteractionEnabled = false
        picture.contentsGravity = .resize
        layer.addSublayer(picture)
        typed.isHidden = true
        layer.addSublayer(typed)
    }

    required init?(coder: NSCoder) { fatalError() }

    deinit {
        if let decoder {
            DispatchQueue.global(qos: .utility).async { VTDecompressionSessionInvalidate(decoder) }
        }
    }

    /// Re-arms frame decoding before starting or reconnecting a session.
    nonisolated func prepare() {
        stopLock.withLock { stopped = false }
        lock.withLock {
            waitingForKey = true
            lastKeyframeRequest = 0
            shown = false
            canvas = ScreenCanvas()
        }
    }

    /// Stops accepting frames immediately without blocking the main thread, and invalidates the decoder off-main.
    nonisolated func stop() {
        stopLock.withLock {
            stopped = true
            needsKeyframe = nil
        }
        DispatchQueue.global(qos: .utility).async { [weak self] in
            guard let self else { return }
            self.lock.lock()
            defer { self.lock.unlock() }
            guard self.stopLock.withLock({ self.stopped }) else { return }
            if let decoder = self.decoder {
                VTDecompressionSessionInvalidate(decoder)
                self.decoder = nil
            }
            self.canvas.forget()
            self.format = nil
            self.sps = nil
            self.pps = nil
            self.waitingForKey = true
        }
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        picture.frame = bounds
        placeTyped()
        CATransaction.commit()
    }

    private func placeTyped() {
        typed.frame = CGRect(x: typedPlace.minX * bounds.width, y: typedPlace.minY * bounds.height, width: typedPlace.width * bounds.width, height: typedPlace.height * bounds.height)
    }

    /// Shows the letters a ScreenTyping has, on a picture of size, until told otherwise.
    func show(typing: ScreenTyping, on size: CGSize) {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        defer { CATransaction.commit() }
        guard let c = typing.caret, let first = typing.letters.first, let last = typing.letters.last, let font = typing.font(c), size.width > 0, size.height > 0 else {
            typed.isHidden = true
            return
        }
        let area = CGRect(x: first.x, y: c.y, width: last.x + last.width - first.x, height: c.height)
        func colour(_ v: [UInt8]) -> UIColor { UIColor(cgColor: CGColor(srgbRed: CGFloat(v[0]) / 255, green: CGFloat(v[1]) / 255, blue: CGFloat(v[2]) / 255, alpha: 1)) } // as on the machine's screen
        let format = UIGraphicsImageRendererFormat()
        format.opaque = true
        format.scale = max(1, bounds.width / size.width * traitCollection.displayScale)
        let image = UIGraphicsImageRenderer(size: area.size, format: format).image { r in
            colour(c.behind).setFill()
            r.fill(CGRect(origin: .zero, size: area.size))
            let f = font as UIFont, top = (area.height - f.ascender + f.descender) / 2
            for l in typing.letters { NSAttributedString(string: l.text, attributes: [.font: f, .foregroundColor: colour(c.ink)]).draw(at: CGPoint(x: l.x - area.minX, y: top)) }
        }
        typed.contents = image.cgImage
        typedPlace = CGRect(x: area.minX / size.width, y: area.minY / size.height, width: area.width / size.width, height: area.height / size.height)
        placeTyped()
        typed.isHidden = false
    }

    /// Shows a locally generated synthetic frame (used only by -HermeshTestScreen UI tests).
    func showSynthetic(_ image: CGImage) {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        picture.contents = image
        CATransaction.commit()
    }

    /// Shows one frame. Any thread, one at a time.
    nonisolated func show(key: Bool, annexB: Data) {
        if let ask = showLocked(key: key, annexB: annexB) {
            ask()
        }
    }

    private nonisolated func requestKeyframeIfNeeded(force: Bool = false) -> (@Sendable () -> Void)? {
        let now = ProcessInfo.processInfo.systemUptime
        guard force || now - lastKeyframeRequest >= 0.25 else { return nil }
        lastKeyframeRequest = now
        return stopLock.withLock { needsKeyframe }
    }

    private nonisolated func showLocked(key: Bool, annexB: Data) -> (@Sendable () -> Void)? {
        guard !stopLock.withLock({ stopped }) else { return nil }
        lock.lock()
        defer { lock.unlock() }
        guard !stopLock.withLock({ stopped }) else { return nil }
        var units: [Data] = []
        for unit in ScreenPictureView.units(annexB) {
            switch unit[unit.startIndex] & 0x1F {
            case 7: if unit != sps { sps = unit; format = nil }
            case 8: if unit != pps { pps = unit; format = nil }
            case 9: break // access unit delimiter
            default: units.append(unit)
            }
        }
        if waitingForKey && !key { return requestKeyframeIfNeeded() }
        if format == nil, let sps, let pps {
            format = sps.withUnsafeBytes { s in
                pps.withUnsafeBytes { p in
                    var out: CMVideoFormatDescription?
                    let sets = [s.bindMemory(to: UInt8.self).baseAddress!, p.bindMemory(to: UInt8.self).baseAddress!]
                    let sizes = [s.count, p.count]
                    CMVideoFormatDescriptionCreateFromH264ParameterSets(allocator: nil, parameterSetCount: 2, parameterSetPointers: sets, parameterSetSizes: sizes,
                                                                        nalUnitHeaderLength: 4, formatDescriptionOut: &out)
                    return out
                }
            }
            // Another size, or another stream: another decoder.
            if let decoder, let format, !VTDecompressionSessionCanAcceptFormatDescription(decoder, formatDescription: format) {
                VTDecompressionSessionInvalidate(decoder)
                self.decoder = nil
            }
        }
        guard let format, !units.isEmpty else { return nil }
        // AVCC: each unit after its 4-byte length.
        var body = Data(capacity: annexB.count + 16)
        for u in units {
            var n = UInt32(u.count).bigEndian
            body.append(Data(bytes: &n, count: 4))
            body.append(u)
        }
        var block: CMBlockBuffer?
        guard CMBlockBufferCreateWithMemoryBlock(allocator: nil, memoryBlock: nil, blockLength: body.count, blockAllocator: nil, customBlockSource: nil,
                                                 offsetToData: 0, dataLength: body.count, flags: 0, blockBufferOut: &block) == noErr, let block,
            body.withUnsafeBytes({ CMBlockBufferReplaceDataBytes(with: $0.baseAddress!, blockBuffer: block, offsetIntoDestination: 0, dataLength: body.count) }) == noErr
        else { return nil }
        var sample: CMSampleBuffer?
        var size = body.count
        guard CMSampleBufferCreateReady(allocator: nil, dataBuffer: block, formatDescription: format, sampleCount: 1, sampleTimingEntryCount: 0,
                                        sampleTimingArray: nil, sampleSizeEntryCount: 1, sampleSizeArray: &size, sampleBufferOut: &sample) == noErr, let sample
        else { return nil }

        if decoder == nil {
            // Pictures a layer can show as they are.
            let attrs: [CFString: Any] = [kCVPixelBufferPixelFormatTypeKey: kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange,
                                          kCVPixelBufferIOSurfacePropertiesKey: [:] as CFDictionary]
            VTDecompressionSessionCreate(allocator: nil, formatDescription: format, decoderSpecification: nil, imageBufferAttributes: attrs as CFDictionary,
                                         outputCallback: nil, decompressionSessionOut: &decoder)
            if let decoder { VTSessionSetProperty(decoder, key: kVTDecompressionPropertyKey_RealTime, value: kCFBooleanTrue) }
        }
        var image: CVImageBuffer?
        if let decoder, !stopLock.withLock({ stopped }) {
            // Without the asynchronous flag the picture is there when this returns.
            let status = VTDecompressionSessionDecodeFrame(decoder, sampleBuffer: sample, flags: [], infoFlagsOut: nil) { _, _, buffer, _, _ in image = buffer }
            if status != noErr { image = nil }
        }
        guard !stopLock.withLock({ stopped }) else { return nil }
        guard let image, let surface = CVPixelBufferGetIOSurface(image)?.takeUnretainedValue() else {
            // The decoder gave up (the app was away, a frame was bad): another one, from a keyframe.
            if let decoder { VTDecompressionSessionInvalidate(decoder) }
            decoder = nil
            waitingForKey = true
            return requestKeyframeIfNeeded(force: true)
        }
        waitingForKey = false
        present(surface)
        return nil
    }

    private nonisolated func present(_ surface: IOSurface) {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        picture.contents = surface
        CATransaction.commit()
        if !shown {
            shown = true
            DispatchQueue.main.async { [weak self] in self?.onFirstFrame?() }
        }
        CATransaction.flush()
    }

    /// Shows what a message makes of the picture (ScreenCanvas), and returns when each part of it
    /// was so, if it changed. Any thread, one at a time.
    nonisolated func show(message: Data) -> [UInt64]? {
        guard !stopLock.withLock({ stopped }) else { return nil }
        var times: [UInt64]?
        let ask: (@Sendable () -> Void)? = lock.withLock {
            switch canvas.take(message) {
            case .changed:
                if let surface = canvas.shown.flatMap({ CVPixelBufferGetIOSurface($0)?.takeUnretainedValue() }) { present(surface) }
                times = canvas.times
                return nil
            case .same: return nil
            case .broken: return stopLock.withLock { needsKeyframe }
            }
        }
        ask?()
        return times
    }

    /// The units of an Annex B stream: what stands between its start codes.
    nonisolated static func units(_ data: Data) -> [Data] {
        var out: [Data] = []
        data.withUnsafeBytes { (raw: UnsafeRawBufferPointer) in
            let b = raw.bindMemory(to: UInt8.self)
            let n = b.count
            var start = -1, i = 0
            while i + 3 <= n {
                if b[i] == 0, b[i + 1] == 0, b[i + 2] == 1 {
                    if start >= 0 {
                        var end = i
                        if end > start, b[end - 1] == 0 { end -= 1 } // the zero of a 4-byte start code
                        if end > start { out.append(Data(b[start ..< end])) }
                    }
                    start = i + 3
                    i += 3
                } else {
                    i += 1
                }
            }
            if start >= 0, start < n { out.append(Data(b[start ..< n])) }
        }
        return out
    }
}
