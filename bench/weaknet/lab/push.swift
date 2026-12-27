import CoreMedia
import Foundation

/// What the product does today, against the scripted screen: its own Encoder and Pipe (compiled from apps/screen/macos), and
/// Capture's own rules for when to encode. Only the screen is scripted: a frame when it changes, as ScreenCaptureKit gives them.
/// The clock starts at the first keyframe or message hermeshd asks for, which is when the connection is up.
let out = Output()
let dir = ProcessInfo.processInfo.environment["WEAKNET_PICTURES"]!
let pages = Pages(dir)
let q = DispatchQueue(label: "capture")
#if FIXED
var encoder: Encoder!
#else
var encoder: PictureSink!
#endif
var last: CVPixelBuffer?, lastStamp: UInt64 = 0, rate = 120, most = 120, running = false
#if FIXED
var turn = 0, refine = 0
func again(_ t: Int, _ wait: Double) {
    q.asyncAfter(deadline: .now() + wait) {
        guard t == turn, let last else { return }
        encoder.encode(last, time: CMClockGetTime(CMClockGetHostTimeClock()), stamps: Stamps(displayed: lastStamp, captured: lastStamp))
        if refine > 0 { refine -= 1; again(t, 0.1) }
    }
}
#endif
func follow(_ bps: Int) { // Capture.follow
    var want = rate
    if bps < 800_000 { want = 30 } else if bps < 1_800_000 { want = min(rate, 60) }
    if bps >= 2_200_000 { want = most } else if bps >= 1_000_000 { want = max(want, 60) }
    want = min(want, most)
    guard want != rate else { return }
    rate = want
    #if FIXED
    encoder.setFps(want)
    #endif
}
func run() {
    let t0 = Date(); out.log("t0 \(Stamps.now())")
    var shown = Moment(y: -1), at = Date.distantPast
    while -t0.timeIntervalSinceNow < Moment.end {
        let m = Moment.at(-t0.timeIntervalSinceNow)
        if m != shown, -at.timeIntervalSinceNow > 0.9 / Double(rate) {
            shown = m; at = Date(); let stamp = Stamps.now()
            let pb = Yuv.buffer(pages.i420(m), width: W, height: H)
            q.sync {
                last = pb; lastStamp = stamp
                #if FIXED
                turn += 1; refine = 10; again(turn, 0.1)
                #endif
                encoder.encode(pb, time: CMClockGetTime(CMClockGetHostTimeClock()), stamps: Stamps(displayed: stamp, captured: stamp))
            }
        }
        Thread.sleep(forTimeInterval: 0.004)
    }
    out.log("done")
}
signal(SIGPIPE, SIG_IGN)
pages.warm()
Thread.detachNewThread {
    readMessages { kind, p in
        switch kind {
        case .start:
            let m = try! JSONDecoder().decode(StartMessage.self, from: p)
            #if FIXED
            encoder = Encoder(out: out, fps: m.fps!, bitrate: m.bitrate!)
            encoder.dropped = { q.async { again(turn, 1.0 / Double(rate)) } }
            #else
            encoder = (m.flow ?? 0) > 0 ? Pull(out: out) : Encoder(out: out, fps: m.fps!, bitrate: m.bitrate!)
            #endif
            out.send(.state, json: StateMessage(error: "", detail: "", can_control: true))
        case .bitrate:
            let b = try! JSONDecoder().decode(BitrateMessage.self, from: p).bps
            encoder.setBitrate(b); q.sync { follow(b) }
        case .keyframe:
            if !running { running = true; Thread.detachNewThread(run); return }
            encoder.requestKeyframe()
            q.async { if let last { encoder.encode(last, time: CMClockGetTime(CMClockGetHostTimeClock()), stamps: Stamps()) } }
        #if !FIXED
        case .next:
            if !running { running = true; Thread.detachNewThread(run) }
            (encoder as? Pull)?.next(bps: try! JSONDecoder().decode(NextMessage.self, from: p).bps)
        case .view:
            let v = try! JSONDecoder().decode(ViewMessage.self, from: p)
            (encoder as? Pull)?.look(at: CGRect(x: v.x, y: v.y, width: v.width, height: v.height))
        #endif
        case .input: out.log("input " + String(decoding: p, as: UTF8.self))
        default: break
        }
    }
    exit(0)
}
dispatchMain()
