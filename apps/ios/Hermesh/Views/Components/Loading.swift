import SwiftUI
import UIKit

// Waiting, in the brand's motion (as packages/ui's mark.tsx and brand.css):
// motion only says what is happening, it uses the mark (or, in a card read
// for the first time, the card's own shapes: Skeleton), and every
// animation is the mark's locked shape at rest. A wait under 400 ms shows
// nothing; once shown, a loader stays at least 500 ms; with Reduce Motion
// nothing moves, the mark breathes instead.

/// How the mark moves: pulse, loading (a bright pulse runs along each beam
/// and the three meet in the middle); seq, busy at small sizes (the beams
/// light up in turn); wait, waiting for the other side (the beams hover
/// apart and breathe).
enum MarkMotion {
    case pulse, seq, wait
}

/// The mark, moving. The motions that stay on a page for as long as something is at work (seq, wait) are drawn once,
/// frame by frame, and played by the render server (SpriteLoop): a view that redraws itself every frame has the whole
/// page it is on evaluated every frame, which a phone held for an hour of an agent's work pays for in heat. The page
/// loader's pulse, which is on a page of its own for a moment, is drawn as it goes.
struct MovingMark: View {
    var size: CGFloat = 32
    var motion: MarkMotion = .pulse
    /// In the text colour, as in buttons and small inline waits.
    var mono = false
    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var still
    @Environment(\.displayScale) private var displayScale
    @Environment(\.scenePhase) private var phase

    var body: some View {
        Group {
            // Mono, the mark is drawn in white and masks the text colour.
            if mono { Rectangle().fill(.foreground).mask { mark } } else { mark }
        }
        .frame(width: size, height: size)
        .contentShape(Rectangle())
        .accessibilityHidden(true)
    }

    @ViewBuilder private var mark: some View {
        if motion == .pulse && !still {
            TimelineView(.animation(paused: phase != .active)) { timeline in
                let t = timeline.date.timeIntervalSinceReferenceDate
                Canvas { ctx, s in
                    ctx.withCGContext { MarkDrawing.draw($0, side: s.width, motion: .pulse, mono: mono, dark: scheme == .dark, still: false, t: t) }
                }
            }
        } else {
            // Never touched: a UIKit view under a finger takes the tap from the button it is drawn in.
            SpriteLoop(frames: MarkDrawing.loop(size: size, scale: displayScale, motion: motion, mono: mono, dark: scheme == .dark, still: still))
                .allowsHitTesting(false)
        }
    }
}

/// The mark's drawing, in Core Graphics: at a time for the pulse, and as the frames of a loop for the rest.
enum MarkDrawing {
    // The beams: at 0°, 60° and 120°, each 10 units off the centre, 74 long, 12 wide.
    private static let beams: [(p0: CGPoint, p1: CGPoint, n: CGPoint)] = (0 ..< 3).map { i in
        let a = Double(i) * .pi / 3
        let d = CGPoint(x: cos(a), y: sin(a)), n = CGPoint(x: -d.y, y: d.x)
        let m = CGPoint(x: n.x * 10, y: n.y * 10)
        return (CGPoint(x: m.x - d.x * 37, y: m.y - d.y * 37), CGPoint(x: m.x + d.x * 37, y: m.y + d.y * 37), n)
    }

    // The Aurora gradient's nine stops (--aurora-g0..8), on light and on dark.
    private static let light = gradient(["0891b2", "008cc2", "0084d3", "0079e3", "2f6bf0", "4361f2", "5356f3", "614af2", "6d3cf0"])
    private static let dark = gradient(["22e1c9", "00d0de", "00b9f1", "009cfe", "3e7bff", "5175ff", "616eff", "6e68ff", "7b61ff"])
    private static let space = CGColorSpace(name: CGColorSpace.sRGB)!

    private static func gradient(_ hex: [String]) -> CGGradient {
        let colors = hex.map { h -> CGColor in
            let v = UInt32(h, radix: 16) ?? 0
            return CGColor(colorSpace: space, components: [CGFloat(v >> 16 & 0xff) / 255, CGFloat(v >> 8 & 0xff) / 255, CGFloat(v & 0xff) / 255, 1])!
        }
        return CGGradient(colorsSpace: space, colors: colors as CFArray, locations: nil)!
    }

    /// The mark at `t` seconds, in a context `side` points wide and high. Mono, it is drawn in white: a mask of the
    /// text colour (the pulse, drawn into a Canvas, is given that colour by its `foregroundStyle`).
    static func draw(_ ctx: CGContext, side: CGFloat, motion: MarkMotion, mono: Bool, dark: Bool, still: Bool, t: Double) {
        let pad: CGFloat = motion == .wait ? 20 : 0 // room for the beams to move apart
        let scale = side / (104 + 2 * pad) // as Mark
        ctx.saveGState()
        defer { ctx.restoreGState() }
        ctx.translateBy(x: side / 2, y: side / 2)
        ctx.scaleBy(x: scale, y: scale)
        ctx.setLineWidth(12)
        ctx.setLineCap(.round)
        let base = mono ? 1 : dark ? 0.6 : 0.72
        if !mono { ctx.setBlendMode(dark ? .plusLighter : .multiply) }
        for (i, b) in beams.enumerated() {
            func stroke(_ from: CGFloat, _ to: CGFloat, opacity: Double, shift: CGFloat = 0) {
                let d = CGPoint(x: b.p1.x - b.p0.x, y: b.p1.y - b.p0.y)
                let o = CGPoint(x: b.n.x * shift, y: b.n.y * shift)
                ctx.saveGState()
                ctx.setAlpha(opacity)
                ctx.move(to: CGPoint(x: b.p0.x + d.x * from + o.x, y: b.p0.y + d.y * from + o.y))
                ctx.addLine(to: CGPoint(x: b.p0.x + d.x * to + o.x, y: b.p0.y + d.y * to + o.y))
                if mono {
                    ctx.setStrokeColor(UIColor.white.cgColor)
                    ctx.strokePath()
                } else {
                    ctx.replacePathWithStrokedPath()
                    ctx.clip()
                    ctx.drawLinearGradient(dark ? Self.dark : Self.light, start: CGPoint(x: b.p0.x + o.x, y: b.p0.y + o.y), end: CGPoint(x: b.p1.x + o.x, y: b.p1.y + o.y),
                                           options: [.drawsBeforeStartLocation, .drawsAfterEndLocation])
                }
                ctx.restoreGState()
            }
            switch (motion, still) {
            case (_, true):
                stroke(0, 1, opacity: base) // Reduce Motion: the whole mark fades in and out (the loop's own opacity)
            case (.pulse, false):
                stroke(0, 1, opacity: mono ? 0.28 : 0.26)
                // A dash 26% of the beam long, from before its tail to past its head.
                let start = -0.28 + 1.3 * ease((t / 1.6).truncatingRemainder(dividingBy: 1))
                let from = max(0, start), to = min(1, start + 0.26)
                if to > from { stroke(from, to, opacity: 1) }
            case (.seq, false):
                var p = ((t - 0.4 * Double(i)) / 1.2).truncatingRemainder(dividingBy: 1)
                if p < 0 { p += 1 } // a loop's frames start at zero: the beams lit later are the end of the turn before
                let lit = p < 0.3 ? p / 0.3 : p < 0.6 ? (0.6 - p) / 0.3 : 0
                stroke(0, 1, opacity: (0.28 + 0.72 * max(0, lit)) * (mono ? 1 : base / 0.72))
            case (.wait, false):
                let e = ease(alternate(t, 2.4))
                stroke(0, 1, opacity: base * (0.6 + 0.4 * e), shift: 9 * (1 - 0.65 * e))
            }
        }
    }

    /// 0 → 1 → 0 over twice period seconds.
    private static func alternate(_ t: Double, _ period: Double) -> Double {
        let p = (t / period).truncatingRemainder(dividingBy: 2)
        return p > 1 ? 2 - p : p
    }

    /// The brand's ease-in-out, cubic-bezier(0.45, 0, 0.55, 1), near enough.
    private static func ease(_ x: Double) -> Double { x < 0.5 ? 4 * x * x * x : 1 - pow(-2 * x + 2, 3) / 2 }

    /// The loops made, by what they show: a few hundred kilobytes each at the sizes a line has, some megabytes for
    /// the large waiting mark of a sheet, let go when memory is wanted.
    private static let loops: NSCache<NSString, SpriteFrames> = {
        let c = NSCache<NSString, SpriteFrames>()
        c.totalCostLimit = 24 << 20
        return c
    }()

    /// A motion's loop at a size: its beams lighting in turn (1.2 s, 30 frames a second), hovering apart and back
    /// (2.4 s each way, 24 a second: it moves a point a second), or, with Reduce Motion, the mark breathing.
    static func loop(size: CGFloat, scale: CGFloat, motion: MarkMotion, mono: Bool, dark: Bool, still: Bool) -> SpriteFrames {
        let pixels = max(1, Int((size * scale).rounded()))
        let key = "\(motion)/\(mono)/\(dark)/\(still)/\(pixels)" as NSString
        if let made = loops.object(forKey: key) { return made }
        let (count, duration, reverses): (Int, Double, Bool) = still ? (1, 2, true) : motion == .wait ? (58, 2.4, true) : (36, 1.2, false)
        let images = (0 ..< count).compactMap { k -> CGImage? in
            guard let ctx = CGContext(data: nil, width: pixels, height: pixels, bitsPerComponent: 8, bytesPerRow: 0, space: space,
                                      bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return nil }
            // As a view draws: the origin at the top left.
            ctx.translateBy(x: 0, y: CGFloat(pixels))
            ctx.scaleBy(x: 1, y: -1)
            draw(ctx, side: CGFloat(pixels), motion: motion, mono: mono, dark: dark, still: still,
                 t: reverses ? duration * Double(k) / Double(max(1, count - 1)) : duration * Double(k) / Double(count))
            return ctx.makeImage()
        }
        let made = SpriteFrames(images: images, duration: duration, autoreverses: reverses, fades: still ? (0.35, 1) : nil,
                                framesPerSecond: still ? 30 : Float(Double(count) / duration))
        loops.setObject(made, forKey: key, cost: images.count * pixels * pixels * 4)
        return made
    }
}

/// The frames of a loop, and how it is played.
final class SpriteFrames {
    let images: [CGImage]
    let duration: CFTimeInterval
    let autoreverses: Bool
    /// One frame alone, fading between two opacities instead (Reduce Motion's breathing).
    let fades: (from: Float, to: Float)?
    let framesPerSecond: Float

    init(images: [CGImage], duration: CFTimeInterval, autoreverses: Bool, fades: (from: Float, to: Float)?, framesPerSecond: Float) {
        self.images = images
        self.duration = duration
        self.autoreverses = autoreverses
        self.fades = fades
        self.framesPerSecond = framesPerSecond
    }
}

/// Frames played in a loop by the render server: nothing of the app runs while it plays, it asks the display for
/// no more frames a second than it has, and views showing the same loop are in step. It stops while it is in no
/// window, and starts again when the app comes back to the front (a layer's animations go when the app leaves).
struct SpriteLoop: UIViewRepresentable {
    let frames: SpriteFrames

    func makeUIView(context: Context) -> SpriteLoopUIView { SpriteLoopUIView() }
    func updateUIView(_ view: SpriteLoopUIView, context: Context) { view.show(frames) }

    final class SpriteLoopUIView: UIView {
        private var frames: SpriteFrames?

        override init(frame: CGRect) {
            super.init(frame: frame)
            isUserInteractionEnabled = false
            backgroundColor = .clear
            NotificationCenter.default.addObserver(self, selector: #selector(sync), name: UIApplication.didBecomeActiveNotification, object: nil)
        }

        required init?(coder: NSCoder) { fatalError() }

        func show(_ next: SpriteFrames) {
            guard next !== frames else { return }
            frames = next
            layer.removeAnimation(forKey: "loop")
            layer.contents = next.images.first
            sync()
        }

        override func didMoveToWindow() {
            super.didMoveToWindow()
            sync()
        }

        @objc private func sync() {
            guard window != nil, let frames, frames.images.count > 1 || frames.fades != nil else {
                layer.removeAnimation(forKey: "loop")
                return
            }
            guard layer.animation(forKey: "loop") == nil else { return }
            let loop: CAAnimation
            if let fades = frames.fades {
                let a = CABasicAnimation(keyPath: "opacity")
                a.fromValue = fades.from
                a.toValue = fades.to
                a.timingFunction = CAMediaTimingFunction(controlPoints: 0.45, 0, 0.55, 1)
                loop = a
            } else {
                let a = CAKeyframeAnimation(keyPath: "contents")
                a.values = frames.images
                a.calculationMode = .discrete
                loop = a
            }
            loop.duration = frames.duration
            loop.autoreverses = frames.autoreverses
            loop.repeatCount = .infinity
            loop.isRemovedOnCompletion = false
            loop.beginTime = syncedBeginTime(for: layer, period: frames.autoreverses ? 2 * frames.duration : frames.duration)
            loop.preferredFrameRateRange = CAFrameRateRange(minimum: frames.framesPerSecond, maximum: frames.framesPerSecond, preferred: frames.framesPerSecond)
            layer.add(loop, forKey: "loop")
        }
    }
}

extension Color {
    nonisolated init(hex: String) {
        let v = UInt32(hex, radix: 16) ?? 0
        self.init(red: Double(v >> 16 & 0xff) / 255, green: Double(v >> 8 & 0xff) / 255, blue: Double(v & 0xff) / 255)
    }
}

/// A wait the page has the room for: the mark, pulsing, and what is being
/// done ("Reading the conversation…", never just "Loading…"); bare, the
/// mark alone, which says it to VoiceOver only, in the middle of the
/// screen (not of the room the bars leave, which sits lower).
struct PageLoader: View {
    let text: LocalizedStringKey
    var bare = false
    var body: some View {
        Delayed(active: true) {
            VStack(spacing: 12) {
                MovingMark(size: 40)
                if !bare {
                    Text(text).font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center)
                }
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, bare ? 0 : 34)
            .accessibilityElement(children: .combine)
            .accessibilityLabel(Text(text))
            .accessibilityIdentifier("loading")
        }
        .frame(maxHeight: bare ? .infinity : nil)
        .ignoresSafeArea(edges: bare ? .all : [])
    }
}

/// A wait in a line: the small mark in the text colour, its beams lighting
/// up in turn, and what is being done.
struct InlineLoader: View {
    let text: LocalizedStringKey
    var body: some View {
        HStack(spacing: 8) {
            MovingMark(size: 15, motion: .seq, mono: true)
            Text(text)
        }
        .foregroundStyle(.secondary)
        .accessibilityElement(children: .combine)
    }
}

/// What a card shows while it is read for the first time: its shapes, in
/// placeholder grey (Skeleton.grey), a soft light sweeping across them
/// every 1.5 s; with Reduce Motion they breathe instead. It shows at once,
/// holding the card's place, and goes as soon as what it stands for comes.
struct Skeleton: ViewModifier {
    var active = true
    static let grey = Color(.systemGray5)
    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var still

    func body(content: Content) -> some View {
        if active {
            // Both are the render server's (LayerLoop): a card may wait a long while for a machine that is away.
            if still {
                content.breathes(from: 0.55, to: 1, duration: 1.2, timing: .linear)
            } else {
                content.overlay {
                    SweepLoop(stops: [(.clear, 0), (UIColor.white.withAlphaComponent(scheme == .dark ? 0.12 : 0.75), 0.5), (.clear, 1)],
                              band: 0.5, from: -0.5, to: 1, duration: 1.5)
                        .mask(content)
                }
            }
        } else {
            content
        }
    }
}

extension View {
    /// Its shapes as a skeleton while active.
    func skeleton(_ active: Bool = true) -> some View { modifier(Skeleton(active: active)) }
}

/// Waiting for the other side (another device, a machine to connect): the
/// beams hover apart and breathe.
struct WaitingMark: View {
    var size: CGFloat = 64
    var body: some View { MovingMark(size: size, motion: .wait) }
}

/// Its content once active has lasted 400 ms, and then for at least 500 ms,
/// so that a short wait never flashes.
struct Delayed<Content: View>: View {
    let active: Bool
    @ViewBuilder var content: () -> Content
    @State private var shown = false
    @State private var since = Date.distantPast

    var body: some View {
        ZStack {
            if shown { content().transition(.opacity) }
        }
        .task(id: active) {
            if active {
                try? await Task.sleep(for: .milliseconds(400))
                guard !Task.isCancelled else { return }
                since = .now
                withAnimation(.easeOut(duration: 0.2)) { shown = true }
            } else if shown {
                let left = 0.5 - Date.now.timeIntervalSince(since)
                if left > 0 { try? await Task.sleep(for: .seconds(left)) }
                guard !Task.isCancelled else { return }
                withAnimation(.easeOut(duration: 0.2)) { shown = false }
            }
        }
    }
}

/// While what a page shows is not current yet (the app is connecting, or
/// reading a machine again after a while away): a quiet line saying so,
/// always in the navigation bar, never over the page. A root page has it in
/// the middle of its bar, where its title goes once small (the title comes
/// back when it is gone); a page with a title of its own has it under that
/// title.
struct SyncLine: View {
    @Environment(AppModel.self) private var model
    /// Under a title: smaller.
    var small = false

    var body: some View {
        if let sync = model.shownSync {
            HStack(spacing: small ? 5 : 7) {
                if case .offline = sync {
                    Mark(size: small ? 11 : 15).opacity(0.4) // offline: the mark at rest, faint (as the menu bar's)
                } else {
                    MovingMark(size: small ? 11 : 15, motion: .seq, mono: true)
                }
                Text(sync.text).lineLimit(1)
            }
            .font(small ? .caption2 : .subheadline).foregroundStyle(.secondary)
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("sync-line")
        }
    }
}

extension View {
    /// The sync line under the page's title, while there is one.
    func syncSubtitle() -> some View { modifier(SyncSubtitle()) }
}

private struct SyncSubtitle: ViewModifier {
    @Environment(AppModel.self) private var model

    func body(content: Content) -> some View {
        content.toolbar {
            if model.shownSync != nil { ToolbarItem(placement: .subtitle) { SyncLine(small: true) } }
        }
    }
}
