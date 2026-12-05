import HermeshProto
import HermeshSessions
import QuartzCore
import SwiftUI
import UIKit

extension AppModel {
    /// Unified real-time connection state for any machine across all iOS surfaces.
    func environmentState(_ m: Machine?) -> EnvironmentConnectionState {
        environmentConnectionState(
            m,
            networkOffline: networkKind == "offline",
            relayConnecting: !watched || !status.relayConnected
        )
    }

    /// Spoken state string for VoiceOver and accessibility queries.
    func environmentSpokenState(_ m: Machine?) -> String {
        switch environmentState(m) {
        case .online, .slow:
            return String(localized: "Online")
        case .connecting:
            let reconnecting = status.relayHealth.retryCount > 0
                || (relayDownSince.map { now.timeIntervalSince($0) > 10 } ?? false)
                || (m?.hasTunnel == true && m?.tunnel.phase == "retrying")
            return String(localized: reconnecting ? "Reconnecting" : "Connecting…")
        case .paused:
            return String(localized: "Paused")
        case .unreachable:
            return String(localized: "Unreachable")
        case .offline:
            return String(localized: "Offline")
        }
    }
}

enum EnvironmentBadgeSize {
    /// 16pt bare / 19pt tiled — compact capsules, headers, subtitles.
    case sm
    /// 23pt — popover menu items & standard rows.
    case md
    /// 30pt — Settings list rows, Network Diagnostics, Turn On Her cards.
    case lg
    /// 68pt — Environment detail hero showcase.
    case hero

    var box: CGFloat {
        switch self {
        case .sm: 19
        case .md: 23
        case .lg: 30
        case .hero: 68
        }
    }

    var bareBox: CGFloat {
        switch self {
        case .sm: 16
        case .md: 20
        case .lg: 24
        case .hero: 56
        }
    }

    var artSize: CGFloat {
        switch self {
        case .sm: 15
        case .md: 17
        case .lg: 21.5
        case .hero: 46
        }
    }

    var cornerRadius: CGFloat {
        switch self {
        case .sm: 5.5
        case .md: 6.5
        case .lg: 8.5
        case .hero: 18
        }
    }

    var dotSize: CGFloat {
        switch self {
        case .sm: 5.0
        case .md: 6.0
        case .lg: 7.0
        case .hero: 8.0
        }
    }

    var cutoutRing: CGFloat {
        switch self {
        case .sm: 1.15
        case .md: 1.3
        case .lg: 1.45
        case .hero: 1.8
        }
    }

    func dotOffset(tiled: Bool) -> CGFloat {
        switch self {
        case .sm: tiled ? 2.0 : 1.5
        case .md: tiled ? 2.5 : 1.8
        case .lg: tiled ? 2.8 : 2.0
        case .hero: tiled ? 3.2 : 2.4
        }
    }
}

/// Unified hardware/OS environment badge with Lit (powered-on) vs Unlit (powered-off) craft artwork
/// and bottom-trailing real-time connection status dot with true alpha cutout.
struct EnvironmentBadge: View {
    @Environment(AppModel.self) private var model: AppModel?
    @Environment(\.colorScheme) private var scheme
    @Environment(\.scenePhase) private var scenePhase

    let machine: Machine?
    var explicitState: EnvironmentConnectionState? = nil
    var size: EnvironmentBadgeSize = .md
    var tiled = false
    var showDot = true
    var animationsPaused = false

    private var resolvedState: EnvironmentConnectionState {
        if let explicitState { return explicitState }
        if let model { return model.environmentState(machine) }
        return environmentConnectionState(machine)
    }

    var body: some View {
        let st = resolvedState
        let lit = st.isLit
        let dim = tiled ? size.box : size.bareBox
        let shape = RoundedRectangle(cornerRadius: size.cornerRadius, style: .continuous)
        let dotOff = size.dotOffset(tiled: tiled)
        let cutDiam = size.dotSize + size.cutoutRing * 2

        ZStack {
            if tiled {
                if lit {
                    shape.fill(
                        LinearGradient(
                            colors: scheme == .dark
                                ? [Color.white.opacity(0.13), Color.white.opacity(0.05)]
                                : [Color.white, Color(red: 0.93, green: 0.95, blue: 0.98)],
                            startPoint: .top,
                            endPoint: .bottom
                        )
                    )
                    .overlay {
                        shape.strokeBorder(
                            scheme == .dark ? Color.white.opacity(0.14) : Color.black.opacity(0.11),
                            lineWidth: 0.65
                        )
                    }
                    .shadow(color: .black.opacity(scheme == .dark ? 0.28 : 0.06), radius: 1.8, y: 1)
                } else {
                    shape.fill(scheme == .dark ? Color.black.opacity(0.30) : Color.black.opacity(0.048))
                        .overlay {
                            shape.strokeBorder(
                                scheme == .dark ? Color.white.opacity(0.05) : Color.black.opacity(0.065),
                                lineWidth: 0.6
                            )
                        }
                }
            }

            OfficialDeviceArt(visualKind: machineVisualKind(machine), isLit: lit, size: size.artSize)
                .opacity(st.isStandby ? 0.88 : 1)
        }
        .frame(width: dim, height: dim)
        .overlay(alignment: .bottomTrailing) {
            if showDot {
                Color.clear
                    .frame(width: size.dotSize, height: size.dotSize)
                    .overlay {
                        Circle()
                            .frame(width: cutDiam, height: cutDiam)
                    }
                    .offset(x: dotOff, y: dotOff)
                    .blendMode(.destinationOut)
            }
        }
        .compositingGroup()
        .overlay(alignment: .bottomTrailing) {
            if showDot {
                EnvironmentStatusDot(
                    state: st,
                    dotSize: size.dotSize,
                    cutout: nil,
                    paused: animationsPaused || scenePhase != .active
                )
                .offset(x: dotOff, y: dotOff)
            }
        }
        .accessibilityHidden(true)
    }
}

/// Connection status dot shared across badges, popovers, rows, headers, and map nodes.
struct EnvironmentStatusDot: View {
    let state: EnvironmentConnectionState
    var dotSize: CGFloat = 6
    var cutout: Color? = nil
    var paused = false

    var body: some View {
        switch state {
        case .online:
            Circle()
                .fill(Color.green)
                .frame(width: dotSize, height: dotSize)
                .overlay {
                    if let cutout { Circle().strokeBorder(cutout, lineWidth: 1.4) }
                }
        case .slow, .paused:
            Circle()
                .fill(Color.orange)
                .frame(width: dotSize, height: dotSize)
                .overlay {
                    if let cutout { Circle().strokeBorder(cutout, lineWidth: 1.4) }
                }
        case .connecting:
            PulsingMachineDot(color: .orange, paused: paused, dotSize: dotSize, cutout: cutout)
                .frame(width: dotSize, height: dotSize)
        case .unreachable:
            Circle()
                .fill(Color.red)
                .frame(width: dotSize, height: dotSize)
                .overlay {
                    if let cutout { Circle().strokeBorder(cutout, lineWidth: 1.4) }
                }
        case .offline:
            Circle()
                .fill(cutout ?? .clear)
                .frame(width: dotSize, height: dotSize)
                .overlay { Circle().strokeBorder(Color.secondary.opacity(0.75), lineWidth: 1.25) }
        }
    }
}

/// Render-server CoreAnimation breathing dot for connecting/syncing environments (zero SwiftUI layout loop).
struct PulsingMachineDot: View {
    let color: Color
    let paused: Bool
    var dotSize: CGFloat = 6
    var cutout: Color? = nil
    @Environment(\.accessibilityReduceMotion) private var still

    private struct LoopKey: Hashable {
        let color: UIColor
        let cutout: UIColor?
        let dotSize: CGFloat
    }

    var body: some View {
        if still || paused {
            Circle()
                .fill(color)
                .frame(width: dotSize, height: dotSize)
                .overlay {
                    if let cutout { Circle().strokeBorder(cutout, lineWidth: 1.4) }
                }
        } else {
            LayerLoop(key: LoopKey(color: UIColor(color), cutout: cutout.map(UIColor.init), dotSize: dotSize)) { c in
                let d = dotSize
                let dot = CGRect(x: (c.size.width - d) / 2, y: (c.size.height - d) / 2, width: d, height: d)
                let fill = c.color(UIColor(color))
                let halo = CAShapeLayer(), core = CAShapeLayer()
                for l in [halo, core] {
                    l.frame = dot
                    l.path = UIBezierPath(ovalIn: l.bounds).cgPath
                    c.host.addSublayer(l)
                }
                halo.fillColor = fill
                halo.opacity = 0
                core.fillColor = fill
                if let cutout {
                    let edge = CAShapeLayer()
                    edge.frame = dot
                    edge.path = UIBezierPath(ovalIn: edge.bounds.insetBy(dx: 0.65, dy: 0.65)).cgPath
                    edge.fillColor = nil
                    edge.strokeColor = c.color(UIColor(cutout))
                    edge.lineWidth = 1.3
                    c.host.addSublayer(edge)
                }
                c.loop(c.basic("transform.scale", from: 1, to: 12.0 / 7, duration: 0.625, timing: .sine, reverses: true), on: halo, key: "grow", period: 1.25)
                c.loop(c.basic("opacity", from: 0.34, to: 0, duration: 0.625, timing: .sine, reverses: true), on: halo, key: "fade", period: 1.25)
                c.loop(c.basic("opacity", from: 0.48, to: 1, duration: 0.625, timing: .sine, reverses: true), on: core, key: "glow", period: 1.25)
            }
            .frame(width: 12, height: 12)
        }
    }
}

/// Official 3D/Lit vs Unlit hardware & OS vector craft view matching Desktop `DeviceIcon`.
struct OfficialDeviceArt: View {
    @Environment(\.colorScheme) private var scheme
    let visualKind: MachineVisualKind
    let isLit: Bool
    let size: CGFloat

    private var metalGradient: LinearGradient {
        if isLit {
            return LinearGradient(
                colors: scheme == .dark
                    ? [Color(white: 0.98), Color(red: 0.85, green: 0.89, blue: 0.94), Color(red: 0.62, green: 0.69, blue: 0.78)]
                    : [Color(red: 0.94, green: 0.96, blue: 0.98), Color(red: 0.78, green: 0.83, blue: 0.89), Color(red: 0.54, green: 0.59, blue: 0.67)],
                startPoint: .top,
                endPoint: .bottom
            )
        }
        return LinearGradient(
            colors: scheme == .dark
                ? [Color(red: 0.30, green: 0.32, blue: 0.39), Color(red: 0.21, green: 0.23, blue: 0.28)]
                : [Color(red: 0.71, green: 0.74, blue: 0.79), Color(red: 0.60, green: 0.64, blue: 0.71)],
            startPoint: .top,
            endPoint: .bottom
        )
    }

    private var deadScreenGradient: LinearGradient {
        LinearGradient(
            colors: scheme == .dark
                ? [Color(red: 0.09, green: 0.10, blue: 0.14), Color(red: 0.05, green: 0.06, blue: 0.09)]
                : [Color(red: 0.28, green: 0.31, blue: 0.38), Color(red: 0.20, green: 0.23, blue: 0.29)],
            startPoint: .top,
            endPoint: .bottom
        )
    }

    private var etchColor: Color {
        if isLit {
            return Color(red: 0.11, green: 0.14, blue: 0.20).opacity(0.84)
        }
        return scheme == .dark
            ? Color(red: 0.13, green: 0.15, blue: 0.20).opacity(0.55)
            : Color(red: 0.46, green: 0.50, blue: 0.58).opacity(0.62)
    }

    var body: some View {
        Group {
            switch visualKind {
            case .macbook:
                macbookArt
            case .macStudio:
                macStudioArt
            case .macMini:
                macMiniArt
            case .imac:
                imacArt
            case .macPro:
                macProArt
            case .linuxUbuntu:
                ubuntuArt
            case .linuxDebian:
                debianArt
            case .linuxArch:
                archArt
            case .linuxNixos:
                nixosArt
            case .linux:
                linuxRackArt
            case .windows:
                windowsArt
            }
        }
        .frame(width: size, height: size)
    }

    private var macbookArt: some View {
        ZStack {
            RoundedRectangle(cornerRadius: size * 0.06, style: .continuous)
                .fill(
                    isLit
                        ? LinearGradient(
                            colors: [
                                Color(red: 0.22, green: 0.74, blue: 0.97),
                                Color(red: 0.39, green: 0.40, blue: 0.95),
                                Color(red: 0.66, green: 0.33, blue: 0.97),
                                Color(red: 0.98, green: 0.44, blue: 0.52),
                            ],
                            startPoint: .topLeading,
                            endPoint: .bottomTrailing
                        )
                        : deadScreenGradient
                )
                .frame(width: size * 0.64, height: size * 0.41)
                .offset(y: -size * 0.04)

            if isLit {
                Image(systemName: "apple.logo")
                    .font(.system(size: size * 0.15, weight: .semibold))
                    .foregroundStyle(Color.white.opacity(0.92))
                    .offset(y: -size * 0.035)
            }

            Image(systemName: "macbook")
                .resizable()
                .scaledToFit()
                .frame(width: size * 0.90, height: size * 0.64)
                .foregroundStyle(metalGradient)
        }
    }

    private var macStudioArt: some View {
        ZStack {
            RoundedRectangle(cornerRadius: size * 0.04, style: .continuous)
                .fill(isLit ? Color(red: 0.08, green: 0.10, blue: 0.14) : Color.black.opacity(0.25))
                .frame(width: size * 0.46, height: size * 0.06)
                .offset(y: size * 0.22)

            RoundedRectangle(cornerRadius: size * 0.06, style: .continuous)
                .fill(isLit ? Color(red: 0.07, green: 0.09, blue: 0.13) : Color.black.opacity(0.22))
                .frame(width: size * 0.66, height: size * 0.18)
                .offset(y: size * 0.09)

            Image(systemName: "macstudio.fill")
                .resizable()
                .scaledToFit()
                .frame(width: size * 0.84, height: size * 0.52)
                .foregroundStyle(metalGradient)

            Image(systemName: "apple.logo")
                .font(.system(size: size * 0.145, weight: .semibold))
                .foregroundStyle(etchColor)
                .offset(y: -size * 0.075)

            Circle()
                .fill(isLit ? Color.white : Color.black.opacity(0.45))
                .frame(width: size * 0.068, height: size * 0.068)
                .shadow(color: isLit ? Color.green.opacity(0.75) : .clear, radius: size * 0.07)
                .offset(x: size * 0.26, y: size * 0.095)
        }
    }

    private var macMiniArt: some View {
        ZStack {
            RoundedRectangle(cornerRadius: size * 0.04, style: .continuous)
                .fill(isLit ? Color(red: 0.08, green: 0.10, blue: 0.14) : Color.black.opacity(0.25))
                .frame(width: size * 0.45, height: size * 0.055)
                .offset(y: size * 0.165)

            Image(systemName: "macmini.fill")
                .resizable()
                .scaledToFit()
                .frame(width: size * 0.86, height: size * 0.38)
                .foregroundStyle(metalGradient)

            Image(systemName: "apple.logo")
                .font(.system(size: size * 0.13, weight: .semibold))
                .foregroundStyle(etchColor)
                .offset(x: -size * 0.02, y: -size * 0.01)

            Circle()
                .fill(isLit ? Color.white : Color.black.opacity(0.45))
                .frame(width: size * 0.065, height: size * 0.065)
                .shadow(color: isLit ? Color.green.opacity(0.75) : .clear, radius: size * 0.07)
                .offset(x: size * 0.265, y: size * 0.01)
        }
    }

    private var imacArt: some View {
        ZStack {
            RoundedRectangle(cornerRadius: size * 0.05, style: .continuous)
                .fill(
                    isLit
                        ? LinearGradient(
                            colors: [
                                Color(red: 0.13, green: 0.83, blue: 0.93),
                                Color(red: 0.23, green: 0.51, blue: 0.96),
                                Color(red: 0.55, green: 0.36, blue: 0.96),
                            ],
                            startPoint: .topLeading,
                            endPoint: .bottomTrailing
                        )
                        : deadScreenGradient
                )
                .frame(width: size * 0.72, height: size * 0.40)
                .offset(y: -size * 0.115)

            Image(systemName: "desktopcomputer")
                .resizable()
                .scaledToFit()
                .frame(width: size * 0.86, height: size * 0.78)
                .foregroundStyle(metalGradient)

            Image(systemName: "apple.logo")
                .font(.system(size: size * 0.10, weight: .semibold))
                .foregroundStyle(etchColor)
                .offset(y: size * 0.145)
        }
    }

    private var macProArt: some View {
        ZStack {
            RoundedRectangle(cornerRadius: size * 0.06, style: .continuous)
                .fill(isLit ? Color(red: 0.08, green: 0.10, blue: 0.15) : Color.black.opacity(0.24))
                .frame(width: size * 0.46, height: size * 0.46)

            Image(systemName: "macpro.gen3.fill")
                .resizable()
                .scaledToFit()
                .frame(width: size * 0.70, height: size * 0.86)
                .foregroundStyle(metalGradient)

            if isLit {
                Circle()
                    .fill(Color.green)
                    .frame(width: size * 0.055, height: size * 0.055)
                    .offset(x: size * 0.18, y: -size * 0.23)
            }
        }
    }

    private var linuxRackArt: some View {
        ZStack {
            RoundedRectangle(cornerRadius: size * 0.09, style: .continuous)
                .fill(isLit ? Color(red: 0.07, green: 0.09, blue: 0.13) : Color.black.opacity(0.24))
                .frame(width: size * 0.72, height: size * 0.56)

            Image(systemName: "server.rack")
                .resizable()
                .scaledToFit()
                .frame(width: size * 0.82, height: size * 0.66)
                .foregroundStyle(metalGradient)

            let ledX = size * 0.225
            let ys: [CGFloat] = [-size * 0.185, 0, size * 0.185]
            ForEach(0 ..< 3, id: \.self) { idx in
                Circle()
                    .fill(isLit ? (idx == 2 ? Color.cyan : Color.green) : Color.black.opacity(0.45))
                    .frame(width: size * 0.072, height: size * 0.072)
                    .offset(x: ledX, y: ys[idx])
            }
        }
    }

    private var ubuntuArt: some View {
        Canvas { ctx, sz in
            let w = min(sz.width, sz.height)
            let c = CGPoint(x: sz.width / 2, y: sz.height / 2)
            let r = w * 0.42
            let disc = Path(ellipseIn: CGRect(x: c.x - r, y: c.y - r, width: r * 2, height: r * 2))
            if isLit {
                ctx.fill(
                    disc,
                    with: .linearGradient(
                        Gradient(colors: [Color(red: 1.0, green: 0.40, blue: 0.20), Color(red: 0.87, green: 0.28, blue: 0.08)]),
                        startPoint: .zero,
                        endPoint: CGPoint(x: w, y: w)
                    )
                )
            } else {
                ctx.fill(disc, with: .color(scheme == .dark ? Color(white: 0.26) : Color(white: 0.68)))
            }
            let fg: Color = isLit ? .white : (scheme == .dark ? Color(white: 0.14) : Color(white: 0.48))
            let ringR = w * 0.21
            let strokeW = max(1.1, w * 0.068)
            let angles: [Double] = [.pi, -.pi / 3, .pi / 3]
            for a in angles {
                var arc = Path()
                arc.addArc(center: c, radius: ringR, startAngle: .radians(a + 0.34), endAngle: .radians(a + (2 * .pi / 3) - 0.34), clockwise: false)
                ctx.stroke(arc, with: .color(fg), style: StrokeStyle(lineWidth: strokeW, lineCap: .butt))

                let nr = w * 0.064
                let nx = c.x + CGFloat(cos(a)) * (w * 0.295)
                let ny = c.y + CGFloat(sin(a)) * (w * 0.295)
                ctx.fill(Path(ellipseIn: CGRect(x: nx - nr, y: ny - nr, width: nr * 2, height: nr * 2)), with: .color(fg))
            }
        }
    }

    private var debianArt: some View {
        Canvas { ctx, sz in
            let w = min(sz.width, sz.height)
            let c = CGPoint(x: sz.width / 2, y: sz.height / 2)
            let r = w * 0.42
            let disc = Path(ellipseIn: CGRect(x: c.x - r, y: c.y - r, width: r * 2, height: r * 2))
            if isLit {
                ctx.fill(
                    disc,
                    with: .linearGradient(
                        Gradient(colors: [Color(red: 0.88, green: 0.11, blue: 0.28), Color(red: 0.66, green: 0.0, blue: 0.19)]),
                        startPoint: .zero,
                        endPoint: CGPoint(x: w, y: w)
                    )
                )
            } else {
                ctx.fill(disc, with: .color(scheme == .dark ? Color(white: 0.26) : Color(white: 0.68)))
            }
            let fg: Color = isLit ? .white : (scheme == .dark ? Color(white: 0.14) : Color(white: 0.48))
            var swirl = Path()
            var first = true
            let steps = 42
            for i in 0 ... steps {
                let t = Double(i) / Double(steps)
                let theta = -0.75 * .pi + t * 2.85 * .pi
                let rad = Double(w) * (0.275 * (1.0 - 0.72 * t))
                let pt = CGPoint(x: c.x + CGFloat(cos(theta) * rad), y: c.y + CGFloat(sin(theta) * rad) - w * 0.02)
                if first {
                    swirl.move(to: pt)
                    first = false
                } else {
                    swirl.addLine(to: pt)
                }
            }
            ctx.stroke(swirl, with: .color(fg), style: StrokeStyle(lineWidth: max(1.2, w * 0.072), lineCap: .round))
        }
    }

    private var archArt: some View {
        Canvas { ctx, sz in
            let s = min(sz.width, sz.height) / 24.0
            var p = Path()
            p.move(to: CGPoint(x: 12 * s, y: 2.4 * s))
            p.addLine(to: CGPoint(x: 9.2 * s, y: 8.6 * s))
            p.addQuadCurve(to: CGPoint(x: 12.1 * s, y: 10.9 * s), control: CGPoint(x: 10.4 * s, y: 9.8 * s))
            p.addQuadCurve(to: CGPoint(x: 8.7 * s, y: 9.4 * s), control: CGPoint(x: 10.2 * s, y: 10.3 * s))
            p.addLine(to: CGPoint(x: 3.1 * s, y: 20.8 * s))
            p.addQuadCurve(to: CGPoint(x: 10.1 * s, y: 17.8 * s), control: CGPoint(x: 6.6 * s, y: 18.6 * s))
            p.addCurve(
                to: CGPoint(x: 13.9 * s, y: 17.8 * s),
                control1: CGPoint(x: 10.0 * s, y: 13.2 * s),
                control2: CGPoint(x: 14.0 * s, y: 13.2 * s)
            )
            p.addQuadCurve(to: CGPoint(x: 20.9 * s, y: 20.8 * s), control: CGPoint(x: 17.4 * s, y: 18.6 * s))
            p.addLine(to: CGPoint(x: 16.9 * s, y: 13.0 * s))
            p.addQuadCurve(to: CGPoint(x: 13.9 * s, y: 10.9 * s), control: CGPoint(x: 15.6 * s, y: 11.8 * s))
            p.addQuadCurve(to: CGPoint(x: 16.3 * s, y: 11.9 * s), control: CGPoint(x: 15.2 * s, y: 11.3 * s))
            p.closeSubpath()

            if isLit {
                ctx.fill(
                    p,
                    with: .linearGradient(
                        Gradient(colors: [Color(red: 0.22, green: 0.74, blue: 0.97), Color(red: 0.09, green: 0.58, blue: 0.82)]),
                        startPoint: CGPoint(x: 12 * s, y: 2 * s),
                        endPoint: CGPoint(x: 12 * s, y: 21 * s)
                    )
                )
            } else {
                ctx.fill(p, with: .color(scheme == .dark ? Color(white: 0.28) : Color(white: 0.65)))
            }
        }
    }

    private var nixosArt: some View {
        Canvas { ctx, sz in
            let w = min(sz.width, sz.height)
            let center = CGPoint(x: sz.width / 2, y: sz.height / 2)
            let cA: Color = isLit
                ? Color(red: 0.49, green: 0.73, blue: 0.89)
                : (scheme == .dark ? Color(white: 0.31) : Color(white: 0.69))
            let cB: Color = isLit
                ? Color(red: 0.32, green: 0.47, blue: 0.76)
                : (scheme == .dark ? Color(white: 0.23) : Color(white: 0.58))
            let lw = max(1.15, w * 0.082)
            for i in 0 ..< 6 {
                var armCtx = ctx
                armCtx.translateBy(x: center.x, y: center.y)
                armCtx.rotate(by: .degrees(Double(i) * 60))
                var arm = Path()
                arm.move(to: CGPoint(x: -w * 0.12, y: -w * 0.36))
                arm.addLine(to: CGPoint(x: w * 0.14, y: w * 0.09))
                arm.move(to: CGPoint(x: w * 0.01, y: -w * 0.135))
                arm.addLine(to: CGPoint(x: -w * 0.14, y: w * 0.12))
                armCtx.stroke(arm, with: .color(i.isMultiple(of: 2) ? cA : cB), style: StrokeStyle(lineWidth: lw, lineCap: .round))
            }
        }
    }

    private var windowsArt: some View {
        let inset = size * 0.135
        let inner = size - inset * 2
        let gap = max(1, inner * 0.085)
        let cell = (inner - gap) / 2
        let radius = max(0.8, cell * 0.16)
        let fill: LinearGradient = isLit
            ? LinearGradient(
                colors: [
                    Color(red: 0.30, green: 0.76, blue: 1.0),
                    Color(red: 0.0, green: 0.47, blue: 0.83),
                    Color(red: 0.0, green: 0.37, blue: 0.72),
                ],
                startPoint: .topLeading,
                endPoint: .bottomTrailing
            )
            : metalGradient

        return VStack(spacing: gap) {
            HStack(spacing: gap) {
                RoundedRectangle(cornerRadius: radius, style: .continuous).fill(fill).frame(width: cell, height: cell)
                RoundedRectangle(cornerRadius: radius, style: .continuous).fill(fill).frame(width: cell, height: cell)
            }
            HStack(spacing: gap) {
                RoundedRectangle(cornerRadius: radius, style: .continuous).fill(fill).frame(width: cell, height: cell)
                RoundedRectangle(cornerRadius: radius, style: .continuous).fill(fill).frame(width: cell, height: cell)
            }
        }
    }
}

/// Strictly single-line environment row for iOS `.popover` switchers, preserving VoiceOver state & UI test labels.
struct EnvironmentPopoverRow: View {
    @Environment(AppModel.self) private var model: AppModel?
    let machine: Machine
    let selected: Bool
    var unread: Int = 0
    var trailingCount: Int? = nil
    let identifier: String
    let action: () -> Void

    var body: some View {
        let st = model?.environmentState(machine) ?? environmentConnectionState(machine)
        let spoken = model?.environmentSpokenState(machine) ?? (st.isLit ? String(localized: "Online") : String(localized: "Offline"))
        let name = machine.machineName

        Button(action: action) {
            HStack(spacing: 10) {
                Image(systemName: "checkmark")
                    .font(.footnote.weight(.bold))
                    .foregroundStyle(Color.accentColor)
                    .opacity(selected ? 1 : 0)
                    .frame(width: 14)

                EnvironmentBadge(machine: machine, explicitState: st, size: .md, tiled: true)

                Text(verbatim: name)
                    .font(.subheadline.weight(st.isLit ? .medium : .regular))
                    .foregroundStyle(st.isLit ? .primary : .secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)

                Spacer(minLength: 6)

                if unread > 0 {
                    Text("\(unread)")
                        .font(.caption2.weight(.semibold))
                        .monospacedDigit()
                        .foregroundStyle(.white)
                        .padding(.horizontal, 6)
                        .frame(minWidth: 18, minHeight: 18)
                        .background(Color.accentColor, in: Capsule())
                } else if let trailingCount {
                    Text("\(trailingCount)")
                        .font(.caption)
                        .monospacedDigit()
                        .foregroundStyle(.tertiary)
                }
            }
            .padding(.horizontal, 14)
            .frame(minHeight: 40)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier(identifier)
        .accessibilityLabel(Text(verbatim: "\(name), \(spoken)"))
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

/// Compact single-line environment picker button + popover for `SessionPage`.
struct SessionMachinePickerPopover: View {
    let machines: [Machine]
    let targetMachine: Machine?
    let targetMachineID: String
    let isActive: Bool
    let onPick: (String) -> Void
    @State private var open = false

    var body: some View {
        Button { open = true } label: {
            HStack(spacing: 6) {
                EnvironmentBadge(machine: targetMachine, size: .sm, tiled: false)
                Text(verbatim: targetMachine?.machineName ?? "").lineLimit(1)
                Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(.tertiary)
            }
            .font(.subheadline)
            .foregroundStyle(.secondary)
        }
        .tint(.secondary)
        .accessibilityIdentifier(isActive ? "thread-machine" : "")
        .popover(isPresented: $open, arrowEdge: .top) {
            VStack(alignment: .leading, spacing: 0) {
                Text("Environment")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 14)
                    .padding(.top, 8)
                    .padding(.bottom, 4)
                ForEach(machines, id: \.machineID) { m in
                    EnvironmentPopoverRow(
                        machine: m,
                        selected: m.machineID == targetMachineID,
                        identifier: "machine-\(m.machineName)"
                    ) {
                        open = false
                        onPick(m.machineID)
                    }
                }
            }
            .padding(.vertical, 6)
            .frame(minWidth: 236)
            .presentationCompactAdaptation(.popover)
        }
    }
}
