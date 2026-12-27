import AppKit
import ScreenCaptureKit

/// Records real apps for the lab: only the windows of the processes it is given. Everything else on the screen is black in it: no
/// other window, no desktop, no notification.
///
///     record <file> <seconds> <process id>...
///
/// The file: for each time the picture changed, when it was shown, µs since 1970 (8), length (4), the BGRA picture of 1920 x 1200, LZFSE.
/// Refuses when the screen is locked or a process is not there.
final class Recorder: NSObject, SCStreamOutput {
    var frames: [Data] = [], times: [UInt64] = []
    let lock = NSLock(), work = DispatchQueue(label: "work", attributes: .concurrent), group = DispatchGroup()
    func stream(_ s: SCStream, didOutputSampleBuffer b: CMSampleBuffer, of type: SCStreamOutputType) {
        let info = (CMSampleBufferGetSampleAttachmentsArray(b, createIfNecessary: false) as? [[SCStreamFrameInfo: Any]])?.first
        guard let raw = info?[.status] as? Int, SCFrameStatus(rawValue: raw) == .complete, let shown = info?[.displayTime] as? UInt64, let p = b.imageBuffer else { return }
        let ago = CMTimeGetSeconds(CMTimeSubtract(CMClockGetTime(CMClockGetHostTimeClock()), CMClockMakeHostTimeFromSystemUnits(shown)))
        CVPixelBufferLockBaseAddress(p, .readOnly); defer { CVPixelBufferUnlockBaseAddress(p, .readOnly) }
        let w = CVPixelBufferGetWidth(p), h = CVPixelBufferGetHeight(p), row = CVPixelBufferGetBytesPerRow(p)
        var d = Data(capacity: w * h * 4)
        for y in 0 ..< h { d.append(CVPixelBufferGetBaseAddress(p)!.assumingMemoryBound(to: UInt8.self) + y * row, count: w * 4) }
        lock.lock(); let i = frames.count; frames.append(Data()); times.append(UInt64((Date().timeIntervalSince1970 - ago) * 1e6)); lock.unlock()
        work.async(group: group) { [d] in let z = try! (d as NSData).compressed(using: .lzfse) as Data; self.lock.lock(); self.frames[i] = z; self.lock.unlock() }
    }
    func save(_ path: String) {
        group.wait()
        FileManager.default.createFile(atPath: path, contents: nil, attributes: [.posixPermissions: 0o600])
        let out = FileHandle(forWritingAtPath: path)!
        for (t, z) in zip(times, frames) { var t = t.bigEndian, n = UInt32(z.count).bigEndian; out.write(Data(bytes: &t, count: 8) + Data(bytes: &n, count: 4) + z) }
    }
}

@main struct Record {
    static func main() async throws {
        let a = CommandLine.arguments, pids = Set(a.dropFirst(3).compactMap { pid_t($0) })
        if (CGSessionCopyCurrentDictionary() as? [String: Any])?["CGSSessionScreenIsLocked"] != nil { print("the screen is locked"); exit(2) }
        let content = try await SCShareableContent.excludingDesktopWindows(true, onScreenWindowsOnly: true)
        let apps = content.applications.filter { pids.contains($0.processID) }
        guard apps.count == pids.count, !pids.isEmpty, let display = content.displays.first else { print("not all of these processes have windows"); exit(3) }
        print("recording only:", apps.map { "\($0.applicationName) (\($0.processID))" }.joined(separator: ", "))
        let c = SCStreamConfiguration()
        c.width = 1920; c.height = 1200; c.pixelFormat = kCVPixelFormatType_32BGRA; c.minimumFrameInterval = CMTime(value: 1, timescale: 60); c.showsCursor = false; c.queueDepth = 8; c.capturesAudio = false
        let r = Recorder()
        let s = SCStream(filter: SCContentFilter(display: display, including: apps, exceptingWindows: []), configuration: c, delegate: nil)
        try s.addStreamOutput(r, type: .screen, sampleHandlerQueue: DispatchQueue(label: "frames"))
        try await s.startCapture()
        try await Task.sleep(for: .seconds(Double(a[2])!))
        try await s.stopCapture()
        r.save(a[1])
        print(r.frames.count, "pictures")
    }
}
