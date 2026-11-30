import SwiftUI

// 墨黑 (docs/cold-start-iphone.md, after the desktop's first run, docs/cold-start-prd.md §4): the
// first run's fixed look. Near black, hairlines, a white button, and colour only where something
// moves: the mark, the light behind the page, the progress. Motion is quiet: each page's blocks
// rise in turn, the light glides to where the eye goes, and three moments are marked once each
// (the mark drawn at launch, joining, meeting Her). With Reduce Motion, everything is in place.

enum Ink {
    static let background = Color(red: 0.035, green: 0.035, blue: 0.043) // #09090b
    static let card = Color(red: 0.075, green: 0.075, blue: 0.086) // #131316
    static let hairline = Color.white.opacity(0.09)
    static let accentText = Color(red: 0.616, green: 0.69, blue: 1) // #9db0ff
    static let accentFill = Color(red: 0.357, green: 0.475, blue: 1).opacity(0.16)
    static let solid = Color(red: 0.239, green: 0.357, blue: 1) // #3d5bff
    static let buttonText = Color(red: 0.039, green: 0.039, blue: 0.043)
    /// The brand's light: teal, blue, violet.
    static let aurora = [Color(red: 0.031, green: 0.569, blue: 0.698), Color(red: 0.184, green: 0.42, blue: 0.941), Color(red: 0.427, green: 0.235, blue: 0.941)]
    /// The mark's and the particles' brighter colours.
    static let bright = [Color(red: 0.133, green: 0.882, blue: 0.788), Color(red: 0.243, green: 0.482, blue: 1), Color(red: 0.482, green: 0.38, blue: 1), Color(red: 0.796, green: 0.827, blue: 0.984)]
    /// The standard ease of every move: cubic-bezier(.2,.8,.2,1).
    static func ease(_ duration: Double) -> Animation { .timingCurve(0.2, 0.8, 0.2, 1, duration: duration) }
}

extension EnvironmentValues {
    /// The first run draws in ink.
    @Entry var ink = false
}

// MARK: The light behind the page

/// Where the two lights sit, by what the page asks the eye to look at.
enum InkSpot: Equatable {
    case launch, welcome, top, join, wait, joined, notify
}

/// Two soft lights in the brand's colours over ink, with a faint grain. They glide (1.5 s) to the
/// page's spot and otherwise only drift, 12 s each way; waiting, they breathe.
struct InkBackground: View {
    let spot: InkSpot
    @Environment(\.accessibilityReduceMotion) private var still
    @State private var drift = false
    @State private var breathe = false

    private struct Light { var x: CGFloat, y: CGFloat, scale: CGFloat, opacity: Double }

    private var lights: (Light, Light, Color, Color) {
        let a = Ink.aurora
        switch spot {
        case .launch: return (Light(x: -36, y: -34, scale: 0.5, opacity: 0.9), Light(x: 36, y: -14, scale: 0.5, opacity: 0.9), a[0], a[2])
        case .welcome: return (Light(x: -120, y: -340, scale: 1, opacity: 1), Light(x: 140, y: -270, scale: 1, opacity: 1), a[0], a[2])
        case .top: return (Light(x: -150, y: -360, scale: 0.9, opacity: 0.7), Light(x: 160, y: -330, scale: 0.9, opacity: 0.5), a[0], a[2])
        case .join: return (Light(x: -150, y: 300, scale: 1, opacity: 0.7), Light(x: 150, y: 340, scale: 1, opacity: 0.6), a[0], a[2])
        case .wait: return (Light(x: -70, y: -150, scale: 0.8, opacity: 0.75), Light(x: 80, y: -120, scale: 0.8, opacity: 0.75), a[0], a[2])
        case .joined: return (Light(x: -80, y: -40, scale: 1.25, opacity: 1), Light(x: 90, y: -10, scale: 1.25, opacity: 1), a[1], a[2])
        case .notify: return (Light(x: -150, y: -360, scale: 0.9, opacity: 0.35), Light(x: 160, y: -330, scale: 0.9, opacity: 0.3), a[0], a[2])
        }
    }

    var body: some View {
        let (one, two, c1, c2) = lights
        // The lights are larger than the screen: they hang over it, never size it.
        Ink.background
            .overlay {
                ZStack {
                    light(one, c1)
                    light(two, c2)
                }
                .offset(x: still ? 0 : (drift ? 10 : -10), y: still ? 0 : (drift ? -6 : 6))
                .opacity((spot == .wait && breathe && !still) ? 0.28 : 0.5)
                .animation(Ink.ease(1.5), value: spot)
            }
            .overlay { InkGrain().opacity(0.22).blendMode(.softLight) }
            .clipped()
            .ignoresSafeArea()
        .allowsHitTesting(false)
        .accessibilityHidden(true)
        .onAppear {
            guard !still else { return }
            withAnimation(.easeInOut(duration: 12).repeatForever(autoreverses: true)) { drift = true }
            withAnimation(.easeInOut(duration: 2.2).repeatForever(autoreverses: true)) { breathe = true }
        }
    }

    private func light(_ l: Light, _ c: Color) -> some View {
        Circle()
            .fill(RadialGradient(stops: [.init(color: c, location: 0), .init(color: c.opacity(0.45), location: 0.45), .init(color: .clear, location: 1)],
                                 center: .center, startRadius: 0, endRadius: 220))
            .frame(width: 440, height: 440)
            .scaleEffect(l.scale)
            .offset(x: l.x, y: l.y)
            .opacity(l.opacity)
    }
}

/// A faint grain, made once.
private struct InkGrain: View {
    private static let tile: UIImage = {
        let side = 160
        var bytes = [UInt8](repeating: 0, count: side * side * 4)
        for i in stride(from: 0, to: bytes.count, by: 4) {
            let a = UInt8.random(in: 0 ... 255)
            bytes[i] = a; bytes[i + 1] = a; bytes[i + 2] = a; bytes[i + 3] = a // premultiplied white
        }
        let data = CFDataCreate(nil, bytes, bytes.count)!
        let image = CGImage(width: side, height: side, bitsPerComponent: 8, bitsPerPixel: 32, bytesPerRow: side * 4, space: CGColorSpaceCreateDeviceRGB(),
                            bitmapInfo: CGBitmapInfo(rawValue: CGImageAlphaInfo.premultipliedLast.rawValue), provider: CGDataProvider(data: data)!,
                            decode: nil, shouldInterpolate: false, intent: .defaultIntent)!
        return UIImage(cgImage: image, scale: 2, orientation: .up)
    }()

    var body: some View {
        Image(uiImage: Self.tile).resizable(resizingMode: .tile)
    }
}

// MARK: Coming in

/// A block of a page coming in: from transparent, 14 pt lower and blurred to in place, 0.7 s,
/// 80 ms after the block before it. Only in ink: the guide after setting up keeps its pages still.
private struct Rise: ViewModifier {
    let delay: Double
    @Environment(\.accessibilityReduceMotion) private var still
    @Environment(\.ink) private var ink
    @State private var shown = false

    func body(content: Content) -> some View {
        let on = shown || still || !ink
        content
            .opacity(on ? 1 : 0)
            .offset(y: on ? 0 : 14)
            .blur(radius: on ? 0 : 6)
            .onAppear { withAnimation(Ink.ease(0.7).delay(delay)) { shown = true } }
    }
}

extension View {
    /// The nth block of a page, coming in after `after` seconds.
    func rise(_ n: Int, after: Double = 0) -> some View { modifier(Rise(delay: after + Double(n) * 0.08)) }
}

// MARK: The mark, drawn

/// The Hermesh mark as `Mark` draws it, each beam drawn from its start as far as `drawn` says,
/// at any size its frame gives.
struct MarkShape: View {
    var drawn: [CGFloat] = [1, 1, 1]

    var body: some View {
        Canvas { ctx, s in
            let scale = s.width / 104
            ctx.translateBy(x: s.width / 2, y: s.height / 2)
            ctx.scaleBy(x: scale, y: scale)
            let colors = Array(Ink.bright.prefix(3))
            ctx.blendMode = .plusLighter
            for i in 0 ..< 3 where drawn[i] > 0 {
                let a = Double(i) * .pi / 3
                let d = CGPoint(x: cos(a), y: sin(a)), n = CGPoint(x: -d.y, y: d.x)
                let m = CGPoint(x: n.x * 10, y: n.y * 10)
                let p0 = CGPoint(x: m.x - d.x * 37, y: m.y - d.y * 37), p1 = CGPoint(x: m.x + d.x * 37, y: m.y + d.y * 37)
                let end = CGPoint(x: p0.x + (p1.x - p0.x) * drawn[i], y: p0.y + (p1.y - p0.y) * drawn[i])
                var path = Path()
                path.move(to: p0)
                path.addLine(to: end)
                ctx.opacity = 0.92 * min(1, drawn[i] * 8)
                ctx.stroke(path, with: .linearGradient(Gradient(colors: colors), startPoint: p0, endPoint: p1), style: StrokeStyle(lineWidth: 12, lineCap: .round))
            }
        }
        .aspectRatio(1, contentMode: .fit)
        .accessibilityLabel(Text(verbatim: "Hermesh"))
    }
}

/// The mark drawing itself, beam after beam, from `start`.
struct DrawingMark: View {
    let start: Date
    private static let curve = UnitCurve.bezier(startControlPoint: UnitPoint(x: 0.6, y: 0), endControlPoint: UnitPoint(x: 0.2, y: 1))

    var body: some View {
        TimelineView(.animation) { t in
            let e = t.date.timeIntervalSince(start)
            MarkShape(drawn: (0 ..< 3).map { i in
                let p = min(1, max(0, (e - 0.15 - Double(i) * 0.16) / 0.7))
                return CGFloat(Self.curve.value(at: p))
            })
        }
    }
}

// MARK: A moment, marked once

/// Two thin rings that spread out from what they surround and fade, once.
struct Ripple: View {
    let color: Color
    var delay = 0.2
    @Environment(\.accessibilityReduceMotion) private var still
    @State private var on = false

    var body: some View {
        ZStack {
            ring(delay)
            ring(delay + 0.35)
        }
        .allowsHitTesting(false)
        .accessibilityHidden(true)
        .onAppear { on = true }
    }

    private func ring(_ d: Double) -> some View {
        Circle().strokeBorder(color, lineWidth: 1.5)
            .scaleEffect(on ? 2.4 : 0.7)
            .opacity(still ? 0 : (on ? 0 : 0.7))
            .animation(still ? nil : Ink.ease(1.6).delay(d), value: on)
    }
}

/// A handful of points and short strokes in the brand's colours, flung out from the middle and
/// gone within about a second. Joining is the only moment that has them.
struct Burst: View {
    @Environment(\.accessibilityReduceMotion) private var still
    @State private var start = Date.now
    @State private var parts: [Part] = (0 ..< 18).map { _ in Part() }

    struct Part {
        let angle = Double.random(in: 0 ..< 2 * .pi)
        let speed = Double.random(in: 1.4 ... 4.2)
        let line = Double.random(in: 0 ... 1) < 0.35
        let size = Double.random(in: 1 ... 2.2)
        let life = Double.random(in: 40 ... 70)
        let spin = Double.random(in: -0.05 ... 0.05)
        let color = Ink.bright.randomElement()!
    }

    var body: some View {
        if !still {
            TimelineView(.animation) { t in
                let frames = t.date.timeIntervalSince(start) * 60
                Canvas { ctx, s in
                    ctx.blendMode = .plusLighter
                    let c = CGPoint(x: s.width / 2, y: s.height / 2), r = 0.95
                    for p in parts where frames < p.life {
                        let k = frames / p.life
                        let geo = (1 - pow(r, frames)) / (1 - r) // Σ rⁿ: where a speed that decays by r gets
                        let x = c.x + cos(p.angle) * p.speed * geo
                        let y = c.y + sin(p.angle) * p.speed * geo + 0.6 * (frames - geo) // falls a little
                        ctx.opacity = k < 1 / 6 ? k * 6 : k > 0.7 ? (1 - k) / 0.3 : 1
                        if p.line {
                            let a = p.angle + p.spin * frames, h = p.size * 2.2
                            var path = Path()
                            path.move(to: CGPoint(x: x - cos(a) * h, y: y - sin(a) * h))
                            path.addLine(to: CGPoint(x: x + cos(a) * h, y: y + sin(a) * h))
                            ctx.stroke(path, with: .color(p.color), style: StrokeStyle(lineWidth: 1.6, lineCap: .round))
                        } else {
                            ctx.fill(Path(ellipseIn: CGRect(x: x - p.size, y: y - p.size, width: p.size * 2, height: p.size * 2)), with: .color(p.color))
                        }
                    }
                }
            }
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            .onAppear { start = .now }
        }
    }
}
