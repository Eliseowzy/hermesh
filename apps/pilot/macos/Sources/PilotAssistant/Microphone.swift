import AVFoundation
import Foundation
import PilotCore

/// Only called from the input tap. Convert before storing, bounded to a short instruction.
private final class Samples: @unchecked Sendable {
    let rate: Double
    private let lock = NSLock()
    private var bytes = Data()
    private var valid = true
    private var activity = VoiceActivity()
    let automatic: Bool
    var ended: Bool { lock.withLock { activity.state == .ended } }
    private let converter: AVAudioConverter
    private let format: AVAudioFormat
    init?(from source: AVAudioFormat, rate: Double, automatic: Bool) {
        self.automatic = automatic
        guard let format = AVAudioFormat(commonFormat:.pcmFormatInt16,sampleRate:rate,channels:1,interleaved:true),
              let converter = AVAudioConverter(from:source,to:format) else { return nil }
        self.format = format
        self.converter = converter
        self.rate = rate
    }
    func append(_ buffer: AVAudioPCMBuffer) {
        lock.withLock {
            guard valid, bytes.count < Int(rate) * 60 else { valid = false; return }
            let capacity = AVAudioFrameCount(ceil(Double(buffer.frameLength) * rate / buffer.format.sampleRate) + 128)
            guard let output = AVAudioPCMBuffer(pcmFormat:format,frameCapacity:capacity) else { valid = false; return }
            var consumed = false
            let status = converter.convert(to:output,error:nil) { _, state in
                state.pointee = consumed ? .noDataNow : .haveData
                if consumed { return nil }
                consumed = true
                return buffer
            }
            guard status != .error, let samples = output.int16ChannelData else { valid = false; return }
            let count = Int(output.frameLength)
            guard count > 0 else { return }
            if automatic {
                guard activity.state != .ended else { return }
                var sum = 0.0
                for i in 0..<count {
                    let x = Double(samples[0][i]) / 32768
                    sum += x*x
                }
                activity.feed(level:sqrt(sum/Double(count)),seconds:Double(count)/rate)
                if activity.state == .waiting && bytes.count > Int(rate) {
                    bytes = Data(bytes.suffix(Int(rate)/2))
                }
            }
            bytes.append(Data(bytes:samples[0],count:count*2))
        }
    }
    func take() -> Data? {
        lock.withLock {
            defer { valid = false; bytes = Data() }
            return valid && bytes.count > Int(rate / 4) ? bytes : nil
        }
    }
}

@MainActor final class Microphone {
    private var engine: AVAudioEngine?
    private var samples: Samples?
    var ended: Bool { samples?.ended == true }
    func start(rate: Double, automatic: Bool) throws {
        let engine = AVAudioEngine()
        let input = engine.inputNode
        let source = input.outputFormat(forBus:0)
        guard source.channelCount > 0, source.sampleRate > 0, let capture = Samples(from:source,rate:rate,automatic:automatic) else { throw Failure.connection }
        input.installTap(onBus:0,bufferSize:1024,format:source) { buffer, _ in capture.append(buffer) }
        self.engine = engine
        samples = capture
        do { try engine.start() } catch { stop(); throw error }
    }
    @discardableResult func stop() -> Data? {
        engine?.stop()
        engine?.inputNode.removeTap(onBus:0)
        engine = nil
        defer { samples = nil }
        return samples?.take()
    }
}
