import CoreMedia
import Foundation
import VideoToolbox

/// The Mac's own H.264: one picture at one quality, and back.
final class H264 {
    static let steps = [38, 30, 24]
    private let s: VTCompressionSession
    init() {
        var made: VTCompressionSession?
        VTCompressionSessionCreate(allocator: nil, width: Int32(W), height: Int32(H), codecType: kCMVideoCodecType_H264, encoderSpecification: [kVTVideoEncoderSpecification_EnableLowLatencyRateControl: kCFBooleanTrue] as CFDictionary, imageBufferAttributes: nil, compressedDataAllocator: nil, outputCallback: nil, refcon: nil, compressionSessionOut: &made)
        s = made!
        for (k, v) in [(kVTCompressionPropertyKey_RealTime, kCFBooleanTrue as CFTypeRef), (kVTCompressionPropertyKey_ProfileLevel, kVTProfileLevel_H264_High_AutoLevel), (kVTCompressionPropertyKey_AllowFrameReordering, kCFBooleanFalse),
                       (kVTCompressionPropertyKey_MaxKeyFrameInterval, 360_000 as CFNumber), (kVTCompressionPropertyKey_ExpectedFrameRate, 30 as CFNumber), (kVTCompressionPropertyKey_AverageBitRate, 20_000_000 as CFNumber)] { VTSessionSetProperty(s, key: k, value: v) }
    }
    /// One picture at one quality, Annex B; again until the encoder lets it out.
    func encode(_ p: [UInt8], qp: Int) -> Data {
        VTSessionSetProperty(s, key: kVTCompressionPropertyKey_MaxAllowedFrameQP, value: qp as CFNumber)
        VTSessionSetProperty(s, key: kVTCompressionPropertyKey_MinAllowedFrameQP, value: qp as CFNumber)
        let pb = Yuv.buffer(p, width: W, height: H)
        for _ in 0 ..< 30 {
            let done = DispatchSemaphore(value: 0); var out: Data?
            VTCompressionSessionEncodeFrame(s, imageBuffer: pb, presentationTimeStamp: CMClockGetTime(CMClockGetHostTimeClock()), duration: .invalid, frameProperties: nil, infoFlagsOut: nil) { _, _, sb in if let sb { out = H264.annexB(sb) }; done.signal() }
            done.wait()
            if let out { return out }
        }
        return Data()
    }
    static func annexB(_ sb: CMSampleBuffer) -> Data {
        let fmt = CMSampleBufferGetFormatDescription(sb)!, block = CMSampleBufferGetDataBuffer(sb)!
        let list = CMSampleBufferGetSampleAttachmentsArray(sb, createIfNecessary: false) as? [[CFString: Any]]
        var o = Data()
        if !((list?.first?[kCMSampleAttachmentKey_NotSync] as? Bool) ?? false) {
            for i in 0 ..< 2 { var p: UnsafePointer<UInt8>?, n = 0
                CMVideoFormatDescriptionGetH264ParameterSetAtIndex(fmt, parameterSetIndex: i, parameterSetPointerOut: &p, parameterSetSizeOut: &n, parameterSetCountOut: nil, nalUnitHeaderLengthOut: nil)
                o.append(contentsOf: [0, 0, 0, 1]); o.append(p!, count: n) }
        }
        var b = [UInt8](repeating: 0, count: CMBlockBufferGetDataLength(block)); CMBlockBufferCopyDataBytes(block, atOffset: 0, dataLength: b.count, destination: &b)
        var i = 0
        while i + 4 <= b.count { let n = Int(b[i]) << 24 | Int(b[i + 1]) << 16 | Int(b[i + 2]) << 8 | Int(b[i + 3]); o.append(contentsOf: [0, 0, 0, 1]); o.append(contentsOf: b[i + 4 ..< i + 4 + n]); i += 4 + n }
        return o
    }
}

final class H264Decoder {
    private var sps = Data(), pps = Data(), fmt: CMVideoFormatDescription?, s: VTDecompressionSession?
    func decode(_ d: Data) -> [UInt8]? {
        var units: [Data] = [], start = -1, i = 0
        let b = [UInt8](d)
        while i + 3 <= b.count { if b[i] == 0, b[i + 1] == 0, b[i + 2] == 1 { if start >= 0 { units.append(Data(b[start ..< (b[i - 1] == 0 ? i - 1 : i)])) }; start = i + 3; i += 3 } else { i += 1 } }
        if start >= 0 { units.append(Data(b[start...])) }
        var body = Data()
        for u in units where !u.isEmpty {
            switch u[0] & 31 {
            case 7: if u != sps { sps = u; fmt = nil }
            case 8: if u != pps { pps = u; fmt = nil }
            default: var n = UInt32(u.count).bigEndian; body.append(Data(bytes: &n, count: 4)); body.append(u)
            }
        }
        if fmt == nil {
            s = nil
            sps.withUnsafeBytes { a in pps.withUnsafeBytes { p in
                guard !a.isEmpty, !p.isEmpty else { return }
                CMVideoFormatDescriptionCreateFromH264ParameterSets(allocator: nil, parameterSetCount: 2, parameterSetPointers: [a.bindMemory(to: UInt8.self).baseAddress!, p.bindMemory(to: UInt8.self).baseAddress!],
                                                                    parameterSetSizes: [a.count, p.count], nalUnitHeaderLength: 4, formatDescriptionOut: &fmt) } }
            guard let fmt else { return nil }
            VTDecompressionSessionCreate(allocator: nil, formatDescription: fmt, decoderSpecification: nil, imageBufferAttributes: [kCVPixelBufferPixelFormatTypeKey: kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange] as CFDictionary, outputCallback: nil, decompressionSessionOut: &s)
        }
        guard let s, let fmt, !body.isEmpty else { return nil }
        var block: CMBlockBuffer?, sample: CMSampleBuffer?, size = body.count
        CMBlockBufferCreateWithMemoryBlock(allocator: nil, memoryBlock: nil, blockLength: size, blockAllocator: nil, customBlockSource: nil, offsetToData: 0, dataLength: size, flags: 0, blockBufferOut: &block)
        _ = body.withUnsafeBytes { CMBlockBufferReplaceDataBytes(with: $0.baseAddress!, blockBuffer: block!, offsetIntoDestination: 0, dataLength: size) }
        CMSampleBufferCreateReady(allocator: nil, dataBuffer: block, formatDescription: fmt, sampleCount: 1, sampleTimingEntryCount: 0, sampleTimingArray: nil, sampleSizeEntryCount: 1, sampleSizeArray: &size, sampleBufferOut: &sample)
        var o: [UInt8]?
        VTDecompressionSessionDecodeFrame(s, sampleBuffer: sample!, flags: [], infoFlagsOut: nil) { _, _, im, _, _ in if let im { o = Yuv.planes(im) } }
        return o
    }
}
