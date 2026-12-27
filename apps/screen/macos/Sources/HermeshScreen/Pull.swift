import CoreMedia
import CoreVideo
import Foundation

/// PictureSink takes the screen's pictures as they come.
protocol PictureSink: AnyObject {
    func encode(_ image: CVImageBuffer, time: CMTime, stamps: Stamps)
    /// The viewer can't go on from what it has.
    func requestKeyframe()
    func setBitrate(_ bps: Int)
}

extension Encoder: PictureSink {}

/// Pull gives hermeshd a message (Parts) each time it asks for one: from the
/// screen as it is then, or when it next changes if the viewer has all of it.
final class Pull: PictureSink {
    private let out: Output
    private let newCodec: (Int, Int) -> PartsCodec?
    private let queue = DispatchQueue(label: "hermesh.screen.pull", qos: .userInteractive)
    private let lock = NSLock()
    private var latest: (image: CVImageBuffer, at: UInt64)? // under lock: the one place a picture waits

    // On queue.
    private var parts: Parts?
    private var screen: Planes?, screenAt: UInt64 = 0
    private var bps: Double? // asked for, and not answered yet
    private var again = false // the encoder failed, and is asked again shortly
    private var worded: UInt64 = 0 // the screen whose words were last asked for
    private var view = CGRect(x: 0, y: 0, width: 1, height: 1)

    init(out: Output, codec: @escaping (Int, Int) -> PartsCodec? = PartsCodec.init) {
        self.out = out; newCodec = codec
        // The first encoder and decoder of a process take a third of a second to come up: they do, side by side, while the connection is made.
        queue.async { _ = codec(640, 480)?.encode(Planes(640, 480), qp: 38) }
        DispatchQueue.global(qos: .userInitiated).async { PartsCodec.wakeDecoder() }
    }

    func encode(_ image: CVImageBuffer, time _: CMTime, stamps: Stamps) {
        let at = stamps.displayed > 0 ? stamps.displayed : stamps.captured > 0 ? stamps.captured : Stamps.now()
        lock.lock(); latest = (image, at); lock.unlock()
        queue.async { self.serve() }
    }

    func requestKeyframe() { queue.async { self.parts?.reset(); self.serve() } }

    /// How much is sent follows from how often it is asked for.
    func setBitrate(_: Int) {}

    func next(bps: Double) { queue.async { self.bps = bps; self.serve() } }

    func look(at view: CGRect) { queue.async { self.view = view; self.parts?.view = view; self.serve() } }

    private func serve() {
        guard let bps, !again else { return }
        lock.lock(); let new = latest; latest = nil; lock.unlock()
        if let new { screen = Planes(new.image); screenAt = new.at }
        guard let screen else { return }
        if parts == nil || parts!.width != screen.w || parts!.height != screen.h {
            parts = Parts(width: screen.w, height: screen.h, codec: newCodec)
            parts!.view = view
            out.send(.format, json: FormatMessage(width: screen.w, height: screen.h))
        }
        guard let message = parts!.next(screen, at: screenAt, now: Stamps.now(), bps: bps) else {
            if parts!.failed {
                again = true
                queue.asyncAfter(deadline: .now() + 0.1) { self.again = false; self.serve() }
            }
            return
        }
        self.bps = nil
        out.send(.flow, message)
        if parts!.wantsWords(bps), worded != screenAt { read(screen, at: screenAt) }
        parts!.follow()
    }

    /// Tells the viewer where what it typed went. near: where the letters before the caret are, in points.
    func tell(_ r: Caret.Report, near: CGRect) {
        queue.async { [self] in
            guard let screen else { return }
            var r = r
            if r.ok {
                let d = CGDisplayBounds(CGMainDisplayID()), k = Double(screen.w) / d.width, ky = Double(screen.h) / d.height
                let b = CGRect(x: (near.minX - d.minX) * k, y: (near.minY - d.minY) * ky, width: near.width * k, height: near.height * ky)
                if let c = screen.colours(b.integral), zip(c.behind, c.ink).contains(where: { abs(Int($0) - Int($1)) > 60 }) { r.behind = c.behind; r.ink = c.ink } else { r.ok = false }
                r.x = (r.x - d.minX) * k; r.y = (r.y - d.minY) * ky; r.height *= ky; r.right = (min(r.right, d.maxX) - d.minX) * k; r.size *= k; r.cell *= k
            }
            guard let j = try? JSONEncoder().encode(r) else { return }
            let now = Stamps.now()
            var o = Data([UInt8(ascii: "c")])
            for s in stride(from: 56, through: 0, by: -8) { o.append(UInt8(now >> UInt64(s) & 255)) }
            out.send(.flow, o + [0, 0, 0, 0] + j)
        }
    }

    /// Has the words of the screen read, off to the side: the picture does not wait for them.
    private func read(_ screen: Planes, at: UInt64) {
        worded = at
        DispatchQueue.global(qos: .userInitiated).async { [self] in
            let words = Words.front()
            guard !words.isEmpty, let body = Words.body(words, display: CGDisplayBounds(CGMainDisplayID()).size, screen) else { return }
            queue.async { self.parts?.offer(words: body, at: at); self.serve() }
        }
    }
}
