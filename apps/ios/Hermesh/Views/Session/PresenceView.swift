import HermeshHer
import HermeshProto
import HermeshSessions
import SwiftUI
import UIKit

// Who a new session goes to (docs/her-conversations.md §3.1, §3.10): a coding agent, or Her.
// The one chosen stands in the middle with its name under it; the other waits small beside it,
// Agent on the left and Her on the right. Swiping horizontally tracks the finger 1:1 with soft
// rubber-banding at either end and settles on a velocity-preserving spring; tapping the smaller
// one swaps them with a gentle spring, while the background light shifts smoothly between Agent's
// cyan/violet and Her's lavender/pink.

enum NewSessionWho: String {
    case agent, her

    private static let key = "new-session-who"

    /// Who the last new session went to; the first time, Agent (D19).
    static func remembered(persistent: Bool) -> NewSessionWho {
        guard persistent else { return .agent }
        return UserDefaults.standard.string(forKey: key) == "her" ? .her : .agent
    }

    static func hasRemembered(persistent: Bool) -> Bool {
        guard persistent else { return false }
        return UserDefaults.standard.object(forKey: key) != nil
    }

    static func remember(_ who: NewSessionWho, persistent: Bool) {
        guard persistent else { return }
        UserDefaults.standard.set(who.rawValue, forKey: key)
    }
}

/// Persists first-time Her switch tip state in UserDefaults (or process-local memory in Demo mode).
@MainActor
enum HerSwitchHintStore {
    private static var demoState = HerSwitchHint.State()

    static func load(persistent: Bool) -> HerSwitchHint.State {
        persistent ? HerSwitchHint.load() : demoState
    }

    static func save(_ state: HerSwitchHint.State, persistent: Bool) {
        if persistent {
            HerSwitchHint.save(state)
        } else {
            demoState = state
        }
    }

    static func shouldShow(
        persistent: Bool,
        hasHer: Bool,
        isHerSelected: Bool,
        agentKnown: Bool,
        agentEmpty: Bool,
        rememberedHer: Bool
    ) -> Bool {
        HerSwitchHint.shouldShow(
            state: load(persistent: persistent),
            hasHer: hasHer,
            isHerSelected: isHerSelected,
            agentKnown: agentKnown,
            agentEmpty: agentEmpty,
            rememberedHer: rememberedHer
        )
    }

    static func recordShown(persistent: Bool) {
        var state = load(persistent: persistent)
        HerSwitchHint.recordShown(&state)
        save(state, persistent: persistent)
    }

    static func recordIgnoredSend(persistent: Bool) {
        var state = load(persistent: persistent)
        HerSwitchHint.recordIgnoredSend(&state)
        save(state, persistent: persistent)
    }

    static func markSeen(persistent: Bool) {
        var state = load(persistent: persistent)
        HerSwitchHint.markSeen(&state)
        save(state, persistent: persistent)
    }
}

/// A new conversation with Her: the model chosen on this page, else the last Her model chosen on this machine, else Her's configured default; none known yet, hers to pick.
func herSelection(providers: [Hermesh_Session_V1_ProviderInstance] = [], machineID: String = "", prev: Hermesh_Session_V1_ModelSelection? = nil) -> Hermesh_Session_V1_ModelSelection {
    let her = providers.first { $0.instanceID == herAgent && providerUnusable($0, projectAgents: []) == nil }
    if let prev, prev.instanceID == herAgent, !prev.model.isEmpty, her?.models.contains(where: { $0.slug == prev.model }) == true {
        return prev
    }
    if !machineID.isEmpty, let last = SessionChoices.lastHerSelection(machineID), !last.model.isEmpty,
       her?.models.contains(where: { $0.slug == last.model }) == true {
        return last
    }
    if let her {
        return defaultSelection(her)
    }
    var sel = Hermesh_Session_V1_ModelSelection()
    sel.instanceID = herAgent
    return sel
}

func isDefaultHerSelection(_ her: Hermesh_Session_V1_ProviderInstance, _ sel: Hermesh_Session_V1_ModelSelection) -> Bool {
    let def = defaultSelection(her)
    return sel.model == def.model && (reasoningOf([her], sel)?.value ?? "") == (reasoningOf([her], def)?.value ?? "")
}

/// An agent for a new session on the machine: an explicitly asked provider first, else as last time in this project or on this machine, else the one already chosen, else Claude, Codex, Gemini, or the first that works.
func agentSelection(
    providers: [Hermesh_Session_V1_ProviderInstance],
    machineID: String,
    projectID: String = "",
    projectAgents: [String] = [],
    prev: Hermesh_Session_V1_ModelSelection? = nil,
    askedAgent: String? = nil
) -> Hermesh_Session_V1_ModelSelection? {
    let nonHer = providers.filter { $0.instanceID != herAgent }
    let usable = nonHer.filter { providerUnusable($0, projectAgents: projectAgents) == nil }
    let projLast = !projectID.isEmpty ? SessionChoices.selection(machine: machineID, project: projectID) : nil
    let machLast = SessionChoices.lastSelection(machineID)
    let candidates = [projLast, machLast].compactMap { $0 }
    if let askedAgent, !askedAgent.isEmpty, askedAgent != herAgent {
        for cand in candidates where cand.instanceID == askedAgent {
            if let lastInst = usable.first(where: { $0.instanceID == askedAgent }),
               lastInst.models.contains(where: { $0.slug == cand.model }) {
                return cand
            }
        }
        if let prev, prev.instanceID == askedAgent, !prev.model.isEmpty,
           let prevInst = usable.first(where: { $0.instanceID == askedAgent }),
           prevInst.models.isEmpty || prevInst.models.contains(where: { $0.slug == prev.model }) {
            return prev
        }
        if let askedInst = usable.first(where: { $0.instanceID == askedAgent }) {
            return defaultSelection(askedInst)
        }
    }
    for cand in candidates where cand.instanceID != herAgent {
        if let lastInst = usable.first(where: { $0.instanceID == cand.instanceID }),
           lastInst.models.contains(where: { $0.slug == cand.model }) {
            return cand
        }
    }
    if let prev, !prev.instanceID.isEmpty, prev.instanceID != herAgent,
       let prevInst = usable.first(where: { $0.instanceID == prev.instanceID }) {
        return prevInst.models.isEmpty || prevInst.models.contains(where: { $0.slug == prev.model }) ? prev : defaultSelection(prevInst)
    }
    let allowedNonHer = nonHer.filter { providerUnusable($0, projectAgents: projectAgents) != .notForProject }
    if let first = preferredProvider(usable.isEmpty ? allowedNonHer : usable) {
        return defaultSelection(first)
    }
    return nil
}

/// Ambient visual mood for the new-session aurora & composer glow.
enum NewSessionMood: Equatable {
    case agent, her, empty, signedOut
}

/// Soft ambient aurora behind the new-session prompt, continuously tinted by role progress (0 = Agent, 1 = Her)
/// or calmed when showing empty/signed-out onboarding.
struct NewSessionAurora: View {
    let progress: CGFloat
    var mood: NewSessionMood = .agent
    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var still
    @Environment(\.scenePhase) private var phase

    var body: some View {
        let baseOpacity = scheme == .dark ? 0.20 : 0.16
        let opacity = (mood == .empty || mood == .signedOut) ? baseOpacity * 0.72 : baseOpacity
        // It drifts two points a second, 12 s each way: placed ten times a second (a step under a pixel), not at
        // every frame of the display as an animation that repeats for ever is.
        TimelineView(.animation(minimumInterval: 0.1, paused: still || phase != .active)) { timeline in
            let turn = (timeline.date.timeIntervalSinceReferenceDate / 12).truncatingRemainder(dividingBy: 2)
            let x = turn > 1 ? 2 - turn : turn
            let drift = still ? 0.5 : x < 0.5 ? 2 * x * x : 1 - 2 * (1 - x) * (1 - x)
            AuroraLayer(progress: progress, mood: mood, opacity: opacity)
                .offset(x: -12 + 24 * drift, y: 6 - 12 * drift)
        }
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }
}

private struct AuroraLayer: View, Animatable {
    var progress: CGFloat
    var mood: NewSessionMood
    let opacity: Double

    var animatableData: CGFloat {
        get { progress }
        set { progress = newValue }
    }

    var body: some View {
        let t = Double(min(max(progress, 0), 1))
        let overshoot = progress - CGFloat(t)
        let agentC1: (Double, Double, Double) = switch mood {
        case .empty: (120, 136, 168)
        case .signedOut: (217, 138, 43)
        default: (8, 145, 178)
        }
        let agentC2: (Double, Double, Double) = switch mood {
        case .empty: (152, 150, 200)
        case .signedOut: (109, 124, 160)
        default: (109, 60, 240)
        }
        let c1 = Color(
            red: (agentC1.0 + (179 - agentC1.0) * t) / 255,
            green: (agentC1.1 + (188 - agentC1.1) * t) / 255,
            blue: (agentC1.2 + (242 - agentC1.2) * t) / 255
        )
        let c2 = Color(
            red: (agentC2.0 + (255 - agentC2.0) * t) / 255,
            green: (agentC2.1 + (163 - agentC2.1) * t) / 255,
            blue: (agentC2.2 + (190 - agentC2.2) * t) / 255
        )
        let o1 = CGSize(
            width: -110 + 45 * CGFloat(t) - overshoot * 28,
            height: -55 - 40 * CGFloat(t)
        )
        let o2 = CGSize(
            width: 105 - 25 * CGFloat(t) - overshoot * 28,
            height: -80 + 5 * CGFloat(t)
        )

        ZStack {
            Circle()
                .fill(RadialGradient(colors: [c1.opacity(opacity), .clear], center: .center, startRadius: 0, endRadius: 240))
                .frame(width: 480, height: 480)
                .offset(o1)
            Circle()
                .fill(RadialGradient(colors: [c2.opacity(opacity), .clear], center: .center, startRadius: 0, endRadius: 220))
                .frame(width: 440, height: 440)
                .offset(o2)
        }
    }
}

/// Dynamic coding-agent emblem reflecting the providers actually connected on the target environment:
/// 1 ready -> upright centered tile; 2 -> classic tilted pair (active front-right);
/// 3+ -> balanced 3-tile fan (active center hero) with +N frosted pill;
/// signed-out -> muted tile + amber badge; 0 -> tilted dashed ghost cards.
struct AgentPresenceTiles: View {
    let presence: AgentPresence
    var progress: CGFloat = 0
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        let ready = presence.ready
        let signedOut = presence.signedOut
        ZStack {
            if ready.isEmpty, let id = signedOut.first {
                AgentLogo(id: id, size: 48)
                    .saturation(0.15)
                    .opacity(0.72)
                    .shadow(color: .black.opacity(0.16), radius: 6, y: 3)
                Image(systemName: "exclamationmark")
                    .font(.system(size: 9.5, weight: .bold))
                    .foregroundStyle(.white)
                    .frame(width: 17, height: 17)
                    .background(Color.orange, in: Circle())
                    .overlay(Circle().stroke(Color(uiColor: .systemBackground), lineWidth: 2))
                    .offset(x: 20, y: 20)
            } else if ready.isEmpty {
                let fill = Color.primary.opacity(scheme == .dark ? 0.08 : 0.045)
                let stroke = Color.primary.opacity(scheme == .dark ? 0.32 : 0.24)
                RoundedRectangle(cornerRadius: 11, style: .continuous)
                    .fill(fill)
                    .overlay(
                        RoundedRectangle(cornerRadius: 11, style: .continuous)
                            .stroke(stroke, style: StrokeStyle(lineWidth: 1.2, dash: [4, 3]))
                    )
                    .frame(width: 40, height: 40)
                    .opacity(0.72)
                    .rotationEffect(.degrees(-11))
                    .offset(x: -13, y: 4)

                RoundedRectangle(cornerRadius: 11, style: .continuous)
                    .fill(fill)
                    .overlay(
                        RoundedRectangle(cornerRadius: 11, style: .continuous)
                            .stroke(stroke, style: StrokeStyle(lineWidth: 1.2, dash: [4, 3]))
                    )
                    .overlay(
                        Image(systemName: "plus")
                            .font(.system(size: 14, weight: .semibold))
                            .foregroundStyle(.secondary)
                    )
                    .frame(width: 40, height: 40)
                    .rotationEffect(.degrees(10))
                    .offset(x: 13, y: -4)
            } else if ready.count == 1 {
                AgentLogo(id: ready[0], size: 50)
                    .shadow(color: .black.opacity(0.22), radius: 8, y: 4)
            } else if ready.count == 2 {
                // Active provider (ready[0]) sits on front-right; secondary (ready[1]) back-left.
                AgentLogo(id: ready[1], size: 40)
                    .shadow(color: .black.opacity(0.22), radius: 8, y: 4)
                    .rotationEffect(.degrees(-11))
                    .offset(x: -14, y: 4)
                AgentLogo(id: ready[0], size: 40)
                    .shadow(color: .black.opacity(0.22), radius: 8, y: 4)
                    .rotationEffect(.degrees(10))
                    .offset(x: 14, y: -4)
            } else {
                // 3+ ready providers: active (ready[0]) center hero, ready[1] left wing, ready[2] right wing.
                AgentLogo(id: ready[1], size: 36)
                    .shadow(color: .black.opacity(0.20), radius: 7, y: 4)
                    .rotationEffect(.degrees(-15))
                    .offset(x: -24, y: 7)
                AgentLogo(id: ready[2], size: 36)
                    .shadow(color: .black.opacity(0.20), radius: 7, y: 4)
                    .rotationEffect(.degrees(15))
                    .offset(x: 24, y: 7)
                AgentLogo(id: ready[0], size: 42)
                    .shadow(color: .black.opacity(0.24), radius: 8, y: 4)
                    .offset(x: 0, y: -7)

                if ready.count > 3 {
                    let badgeOpacity = max(0, 1 - Double(min(max(progress, 0), 1)) * 2.5)
                    Text(verbatim: "+\(ready.count - 3)")
                        .font(.system(size: 10.5, weight: .semibold).monospacedDigit())
                        .foregroundStyle(.primary)
                        .padding(.horizontal, 6)
                        .frame(height: 19)
                        .background(.ultraThinMaterial, in: Capsule())
                        .overlay(Capsule().stroke(Color.primary.opacity(0.16), lineWidth: 0.75))
                        .shadow(color: .black.opacity(0.22), radius: 5, y: 2)
                        .offset(x: 27, y: 24)
                        .opacity(badgeOpacity)
                        .accessibilityIdentifier("presence-agent-more")
                }
            }
        }
        .frame(width: 82, height: 82)
        .accessibilityValue(Text(verbatim: ready.joined(separator: ",")))
    }
}

/// Role emblem(s) at the top of a new session: Agent + Her switcher when Her is on, or single centered Agent emblem when Her is off.
struct NewSessionPresence: View {
    let who: NewSessionWho
    let progress: CGFloat
    let presence: AgentPresence
    let hasHer: Bool
    var perkHer: Bool = false
    let onWho: (NewSessionWho) -> Void
    @Environment(\.accessibilityReduceMotion) private var still

    private var statusBadge: (text: String, warn: Bool)? {
        guard who == .agent, presence.known, presence.ready.isEmpty else { return nil }
        if !presence.signedOut.isEmpty {
            return (String(localized: "Sign in"), true)
        }
        return (String(localized: "Not connected"), false)
    }

    var body: some View {
        VStack(spacing: 2) {
            if hasHer {
                ZStack {
                    Button {
                        onWho(.agent)
                    } label: {
                        AgentPresenceTiles(presence: presence, progress: progress)
                            .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .modifier(RoleIconEffect(progress: progress, isHer: false, perked: false))
                    .accessibilityLabel(Text("Agent"))
                    .accessibilityAddTraits(who == .agent ? .isSelected : [])
                    .accessibilityIdentifier("presence-agent")

                    Button {
                        onWho(.her)
                    } label: {
                        HerAvatar(size: 72, greet: who == .her)
                            .shadow(color: Color(hex: "b3bcf2").opacity(0.35), radius: 10, y: 4)
                            .frame(width: 82, height: 82)
                            .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .modifier(RoleIconEffect(progress: progress, isHer: true, perked: perkHer))
                    .accessibilityLabel(Text("Her"))
                    .accessibilityAddTraits(who == .her ? .isSelected : [])
                    .accessibilityIdentifier("presence-her")
                }
                .frame(width: 248, height: 86)

                ZStack {
                    HStack(spacing: 5) {
                        Text("Agent")
                        if let badge = statusBadge {
                            Text(verbatim: badge.text)
                                .font(.caption2.weight(.medium))
                                .foregroundStyle(badge.warn ? Color.orange : Color.secondary)
                                .padding(.horizontal, 6)
                                .padding(.vertical, 1.5)
                                .background(badge.warn ? Color.orange.opacity(0.16) : Palette.fill2, in: Capsule())
                        }
                    }
                    .modifier(RoleLabelEffect(progress: progress, isHer: false, reduceMotion: still))

                    Text("Her")
                        .modifier(RoleLabelEffect(progress: progress, isHer: true, reduceMotion: still))
                }
                .font(.footnote)
                .foregroundStyle(.secondary)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(who == .her ? Text("Her") : Text("Agent"))
                .accessibilityIdentifier("presence-name")
            } else {
                AgentPresenceTiles(presence: presence, progress: 0)
                    .frame(height: 86)
                    .accessibilityIdentifier("presence-agent")

                HStack(spacing: 5) {
                    Text("Agent")
                    if let badge = statusBadge {
                        Text(verbatim: badge.text)
                            .font(.caption2.weight(.medium))
                            .foregroundStyle(badge.warn ? Color.orange : Color.secondary)
                            .padding(.horizontal, 6)
                            .padding(.vertical, 1.5)
                            .background(badge.warn ? Color.orange.opacity(0.16) : Palette.fill2, in: Capsule())
                    }
                }
                .font(.footnote)
                .foregroundStyle(.secondary)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(Text("Agent"))
                .accessibilityIdentifier("presence-name")
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("presence")
    }
}

private struct RoleIconEffect: ViewModifier, Animatable {
    var progress: CGFloat
    let isHer: Bool
    let perked: Bool

    var animatableData: CGFloat {
        get { progress }
        set { progress = newValue }
    }

    func body(content: Content) -> some View {
        let clamped = min(max(progress, 0), 1)
        let active = isHer ? clamped : (1 - clamped)
        let spacing = CGFloat(RoleSwipeMath.spacing)
        let offsetX = isHer ? spacing * (1 - progress) : -spacing * progress
        let minScale: CGFloat = (isHer && perked) ? 0.56 : 0.46
        let minOpacity: Double = (isHer && perked) ? 0.95 : 0.50
        let minSaturation: Double = (isHer && perked) ? 1.0 : 0.40
        content
            .scaleEffect(minScale + (1 - minScale) * active)
            .opacity(minOpacity + (1 - minOpacity) * active)
            .saturation(minSaturation + (1 - minSaturation) * active)
            .offset(x: offsetX)
            .zIndex(active >= 0.5 ? 1 : 0)
    }
}

/// First-time native Tip popover anchored cleanly above Her's avatar on New Session (Scheme B).
struct HerSwitchTipCard: View {
    let muted: Bool
    let onTryHer: () -> Void
    let onDismiss: () -> Void
    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var still

    private var borderColor: Color {
        scheme == .dark ? Color(hex: "b3bcf2").opacity(0.28) : Color(hex: "6874d6").opacity(0.24)
    }

    private var accentTint: Color {
        scheme == .dark ? Color(hex: "cfd6ff") : Color(hex: "5362cc")
    }

    private var cardSurface: Color {
        scheme == .dark ? Color(red: 0.145, green: 0.149, blue: 0.184).opacity(0.92) : Color.white.opacity(0.95)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                HerAvatar(size: 16)
                Text("You can start with Her too")
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(.primary)
                Spacer(minLength: 4)
                Button(action: onDismiss) {
                    Image(systemName: "xmark")
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(.tertiary)
                        .frame(width: 22, height: 22)
                        .contentShape(.circle)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text("Dismiss tip"))
            }

            Text("Tap Her’s avatar or swipe left to start a separate Her conversation without cluttering her main chat.")
                .font(.caption)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)

            Divider()
                .overlay(Color.primary.opacity(0.08))
                .padding(.top, 2)

            HStack {
                Button(action: onTryHer) {
                    HStack(spacing: 2) {
                        Text("Try Her")
                        Image(systemName: "chevron.right")
                            .font(.caption2.weight(.semibold))
                    }
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(accentTint)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("her-switch-tip-try")

                Spacer()

                Button("Got it", action: onDismiss)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("her-switch-tip-dismiss")
            }
        }
        .padding(.horizontal, 13)
        .padding(.top, 11)
        .padding(.bottom, 10)
        .frame(width: 254, alignment: .leading)
        .background {
            RoundedRectangle(cornerRadius: 14, style: .continuous)
                .fill(.ultraThinMaterial)
                .overlay(
                    RoundedRectangle(cornerRadius: 14, style: .continuous)
                        .fill(cardSurface)
                )
        }
        .overlay {
            RoundedRectangle(cornerRadius: 14, style: .continuous)
                .strokeBorder(borderColor, lineWidth: 1)
        }
        .overlay(alignment: .bottomTrailing) {
            // Downward caret pointing directly at Her's avatar (+86pt from center).
            RoundedRectangle(cornerRadius: 1.5, style: .continuous)
                .fill(cardSurface)
                .frame(width: 10, height: 10)
                .overlay(alignment: .bottomTrailing) {
                    Path { p in
                        p.move(to: CGPoint(x: 10, y: 0))
                        p.addLine(to: CGPoint(x: 10, y: 10))
                        p.addLine(to: CGPoint(x: 0, y: 10))
                    }
                    .stroke(borderColor, lineWidth: 1)
                }
                .rotationEffect(.degrees(45))
                .offset(x: -40, y: 5)
                .allowsHitTesting(false)
        }
        .shadow(color: Color.black.opacity(scheme == .dark ? 0.42 : 0.12), radius: 14, y: 6)
        .opacity(muted ? 0 : 1)
        .scaleEffect(muted ? 0.96 : 1, anchor: UnitPoint(x: 0.78, y: 1))
        .offset(y: muted ? 4 : 0)
        .allowsHitTesting(!muted)
        .accessibilityHidden(muted)
        .animation(still ? .easeOut(duration: 0.18) : .spring(response: 0.34, dampingFraction: 0.78), value: muted)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("her-switch-tip")
    }
}

private struct RoleLabelEffect: ViewModifier, Animatable {
    var progress: CGFloat
    let isHer: Bool
    let reduceMotion: Bool

    var animatableData: CGFloat {
        get { progress }
        set { progress = newValue }
    }

    func body(content: Content) -> some View {
        let clamped = min(max(progress, 0), 1)
        let opacity = isHer ? max(0, 1 - (1 - clamped) * 2.2) : max(0, 1 - clamped * 2.2)
        let offsetX: CGFloat = reduceMotion ? 0 : (isHer ? 16 * (1 - progress) : -16 * progress)
        content
            .opacity(opacity)
            .offset(x: offsetX)
    }
}

/// Continuously crossfades and slides the Agent / Her prompt below the switcher as role progress moves 0 <-> 1.
struct RolePromptEffect: ViewModifier, Animatable {
    var progress: CGFloat
    let isHer: Bool
    let reduceMotion: Bool

    var animatableData: CGFloat {
        get { progress }
        set { progress = newValue }
    }

    func body(content: Content) -> some View {
        let clamped = min(max(progress, 0), 1)
        let opacity = isHer ? max(0, (clamped - 0.45) / 0.55) : max(0, 1 - clamped / 0.55)
        let offsetX: CGFloat = reduceMotion ? 0 : (isHer ? 56 * (1 - progress) : -56 * progress)
        let scale: CGFloat = reduceMotion ? 1 : (isHer ? 0.97 + 0.03 * clamped : 1 - 0.03 * clamped)
        content
            .opacity(opacity)
            .scaleEffect(scale)
            .offset(x: offsetX)
    }
}

final class RoleSwipePanRecognizer: UIPanGestureRecognizer, HorizontalSwipeBackRecognizer {
    var canSwipeRight = false
    var activeWindowFrame: CGRect = .zero

    func claimsRightSwipe(at pointInWindow: CGPoint) -> Bool {
        isEnabled && canSwipeRight && activeWindowFrame.contains(pointInWindow)
    }
}

/// Interactive horizontal swipe recognizer for New Session's Agent <-> Her switcher.
/// Cooperates with both the enclosing vertical ScrollView (keyboard dismissal) and SideMenuController (drawer swipe).
struct RoleSwipeGesture: UIGestureRecognizerRepresentable {
    let enabled: Bool
    let canSwipeRight: Bool
    let rubberBandRightOnAgent: Bool
    let activeWindowFrame: CGRect
    let onBegan: () -> Void
    let onChanged: (CGFloat) -> Void
    let onEnded: (CGFloat, CGFloat, Bool) -> Void

    func makeUIGestureRecognizer(context: Context) -> RoleSwipePanRecognizer {
        let pan = RoleSwipePanRecognizer()
        pan.maximumNumberOfTouches = 1
        pan.cancelsTouchesInView = true
        pan.delaysTouchesBegan = false
        pan.delaysTouchesEnded = false
        pan.delegate = context.coordinator
        sync(pan, coordinator: context.coordinator)
        return pan
    }

    func updateUIGestureRecognizer(_ recognizer: RoleSwipePanRecognizer, context: Context) {
        sync(recognizer, coordinator: context.coordinator)
    }

    func handleUIGestureRecognizerAction(_ recognizer: RoleSwipePanRecognizer, context: Context) {
        let tx = recognizer.translation(in: recognizer.view).x
        switch recognizer.state {
        case .began:
            onBegan()
            onChanged(tx)
        case .changed:
            onChanged(tx)
        case .ended:
            onEnded(tx, recognizer.velocity(in: recognizer.view).x, true)
        case .cancelled, .failed:
            onEnded(tx, 0, false)
        default:
            break
        }
    }

    func makeCoordinator(converter: CoordinateSpaceConverter) -> Coordinator { Coordinator() }

    private func sync(_ recognizer: RoleSwipePanRecognizer, coordinator: Coordinator) {
        recognizer.isEnabled = enabled
        recognizer.canSwipeRight = enabled && canSwipeRight
        recognizer.activeWindowFrame = activeWindowFrame
        coordinator.enabled = enabled
        coordinator.canSwipeRight = canSwipeRight
        coordinator.rubberBandRightOnAgent = rubberBandRightOnAgent
        coordinator.activeWindowFrame = activeWindowFrame
    }

    final class Coordinator: NSObject, UIGestureRecognizerDelegate {
        var enabled = false
        var canSwipeRight = false
        var rubberBandRightOnAgent = false
        var activeWindowFrame: CGRect = .zero

        func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
            guard enabled else { return false }
            var v: UIView? = touch.view
            while let cur = v {
                if cur is UITextField || cur is UITextView { return false }
                v = cur.superview
            }
            if !activeWindowFrame.isEmpty, let window = touch.window, !activeWindowFrame.contains(touch.location(in: window)) {
                return false
            }
            return true
        }

        func gestureRecognizerShouldBegin(_ gestureRecognizer: UIGestureRecognizer) -> Bool {
            guard enabled, let pan = gestureRecognizer as? UIPanGestureRecognizer else { return false }
            let v = pan.velocity(in: pan.view)
            guard abs(v.x) > abs(v.y) * 1.25 else { return false }
            // On Agent in drawer mode, a right-swipe opens the side menu instead of fighting it.
            if !canSwipeRight && !rubberBandRightOnAgent && v.x > 0 { return false }
            return true
        }

        func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldBeRequiredToFailBy otherGestureRecognizer: UIGestureRecognizer) -> Bool {
            if let scrollView = otherGestureRecognizer.view as? UIScrollView,
               otherGestureRecognizer === scrollView.panGestureRecognizer {
                return true
            }
            // When swiping Her back to Agent, beat SideMenuController's pan recognizer so the drawer stays closed.
            if canSwipeRight, otherGestureRecognizer is UIPanGestureRecognizer, otherGestureRecognizer !== gestureRecognizer {
                return true
            }
            return false
        }

        func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith otherGestureRecognizer: UIGestureRecognizer) -> Bool {
            false
        }
    }
}

/// What a new conversation with Her asks, and where she runs; offline, ConnectionLine says messages wait for her machine.
struct HerNewSessionAsk: View {
    let machine: HerMachine
    let envs: [HerMachine]
    let reachable: Bool
    var isActive = true
    let onMachine: (String) -> Void
    @State private var picking = false

    var body: some View {
        VStack(spacing: 14) {
            Text("What should Her do?")
                .font(.title.weight(.semibold))
                .multilineTextAlignment(.center)
                .accessibilityIdentifier(isActive ? "new-session-title" : "")

            VStack(spacing: 8) {
                if envs.count > 1 {
                    Button { picking = true } label: {
                        whereLabel(showChevron: true)
                    }
                    .tint(.secondary)
                    .accessibilityIdentifier(isActive ? "launch-her-where" : "")
                    .popover(isPresented: $picking, arrowEdge: .top) {
                        VStack(alignment: .leading, spacing: 0) {
                            Text("Environment")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(.secondary)
                                .padding(.horizontal, 14)
                                .padding(.top, 8)
                                .padding(.bottom, 4)
                            ForEach(envs, id: \.machineID) { m in
                                EnvironmentPopoverRow(
                                    machine: m,
                                    selected: m.machineID == machine.machineID,
                                    identifier: "machine-\(m.machineName)"
                                ) {
                                    picking = false
                                    onMachine(m.machineID)
                                }
                            }
                        }
                        .padding(.vertical, 6)
                        .frame(minWidth: 236)
                        .presentationCompactAdaptation(.popover)
                    }
                } else {
                    whereLabel(showChevron: false)
                        .accessibilityElement(children: .combine)
                        .accessibilityIdentifier(isActive ? "launch-her-where" : "")
                }
                ConnectionLine(machine: machine, linkUp: reachable, centered: true)
                    .frame(minHeight: 24)
            }
        }
    }

    private func whereLabel(showChevron: Bool) -> some View {
        HStack(spacing: 6) {
            EnvironmentBadge(machine: machine, size: .sm, tiled: false)
            Text("Her on \(machine.machineName)").lineLimit(1)
            if showChevron {
                Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(.tertiary)
            }
        }
        .font(.subheadline)
        .foregroundStyle(.secondary)
    }
}

/// Guidance shown on the Agent side when the selected environment has no ready coding agents (empty or signed-out).
struct AgentEmptyNewSessionAsk<MachinePicker: View>: View {
    let presence: AgentPresence
    let machineName: String
    let hasHer: Bool
    var isActive = true
    let onSetupAgent: () -> Void
    let onLoginAgent: (String) -> Void
    let onTryHer: () -> Void
    let onEnableHer: () -> Void
    @ViewBuilder let machinePicker: () -> MachinePicker

    var body: some View {
        let signedOutID = presence.signedOut.first
        let signedOutName = signedOutID.map(agentTitle) ?? ""
        VStack(spacing: 14) {
            Text(signedOutID != nil ? String(localized: "Sign in to \(signedOutName) to start") : String(localized: "No coding agent connected"))
                .font(.title2.weight(.semibold))
                .multilineTextAlignment(.center)
                .accessibilityIdentifier(isActive ? "new-session-title" : "")

            Text(
                signedOutID != nil
                    ? String(localized: "\(signedOutName) is installed on \(machineName). Sign in or add an API key to start sessions.")
                    : String(localized: "Connect Claude Code, Codex, Cursor, or another provider on \(machineName) to start coding sessions.")
            )
            .font(.subheadline)
            .foregroundStyle(.secondary)
            .multilineTextAlignment(.center)

            HStack(spacing: 10) {
                if let signedOutID {
                    Button {
                        onLoginAgent(signedOutID)
                    } label: {
                        Text("Sign in to \(signedOutName)")
                            .font(.subheadline.weight(.semibold))
                            .padding(.horizontal, 16)
                            .frame(height: 38)
                            .foregroundStyle(.white)
                            .background(Color("AccentColor"), in: Capsule())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier(isActive ? "launch-login-agent" : "")

                    Button {
                        onSetupAgent()
                    } label: {
                        Text("Manage Agents")
                            .font(.subheadline.weight(.medium))
                            .padding(.horizontal, 14)
                            .frame(height: 38)
                            .foregroundStyle(.primary)
                            .background(Palette.fill2, in: Capsule())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier(isActive ? "launch-manage-agents" : "")
                } else {
                    Button {
                        onSetupAgent()
                    } label: {
                        Label("Connect Coding Agent", systemImage: "plus")
                            .font(.subheadline.weight(.semibold))
                            .padding(.horizontal, 16)
                            .frame(height: 38)
                            .foregroundStyle(.white)
                            .background(Color("AccentColor"), in: Capsule())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier(isActive ? "launch-setup-agent" : "")

                    if hasHer {
                        Button {
                            onTryHer()
                        } label: {
                            Text("Chat with Her")
                                .font(.subheadline.weight(.medium))
                                .padding(.horizontal, 14)
                                .frame(height: 38)
                                .foregroundStyle(.primary)
                                .background(Palette.fill2, in: Capsule())
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier(isActive ? "launch-try-her" : "")
                    } else {
                        Button {
                            onEnableHer()
                        } label: {
                            Text("Turn on Her")
                                .font(.subheadline.weight(.medium))
                                .padding(.horizontal, 14)
                                .frame(height: 38)
                                .foregroundStyle(.primary)
                                .background(Palette.fill2, in: Capsule())
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier(isActive ? "launch-enable-her" : "")
                    }
                }
            }
            .padding(.top, 2)

            machinePicker()
        }
        .accessibilityIdentifier(isActive ? (signedOutID != nil ? "agent-signedout-ask" : "agent-empty-ask") : "")
    }
}

/// Dual-asleep onboarding view when neither coding agents nor Her are connected yet (Style A).
struct BothEmptyNewSessionAsk<MachinePicker: View>: View {
    let onSetupAgent: () -> Void
    let onEnableHer: () -> Void
    @ViewBuilder let machinePicker: () -> MachinePicker

    var body: some View {
        let empty = AgentPresence(ready: [], signedOut: [], known: true)
        VStack(spacing: 14) {
            HStack(spacing: 14) {
                Button(action: onSetupAgent) {
                    AgentPresenceTiles(presence: empty)
                        .scaleEffect(0.86)
                        .frame(width: 74, height: 74)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text("Connect Coding Agent"))

                Button(action: onEnableHer) {
                    HerAvatar(size: 66, asleep: true)
                        .saturation(0.82)
                        .shadow(color: Color(hex: "b3bcf2").opacity(0.24), radius: 10, y: 4)
                        .frame(width: 74, height: 74)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text("Turn on Her"))
            }
            .frame(height: 82)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("presence")

            Text("Connect an assistant to start")
                .font(.title2.weight(.semibold))
                .multilineTextAlignment(.center)
                .accessibilityIdentifier("new-session-title")

            Text("Connect a coding agent to build here, or turn on Her as your personal assistant.")
                .font(.subheadline)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)

            VStack(spacing: 10) {
                Button(action: onSetupAgent) {
                    VStack(alignment: .leading, spacing: 8) {
                        HStack {
                            Image(systemName: "terminal")
                                .font(.subheadline.weight(.medium))
                                .frame(width: 34, height: 34)
                                .background(Palette.fill2, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                            Spacer()
                            HStack(spacing: 2) {
                                Text("Set up")
                                Image(systemName: "chevron.right").font(.caption2.weight(.semibold))
                            }
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(Color("AccentColor"))
                        }
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Connect Coding Agent")
                                .font(.subheadline.weight(.semibold))
                                .foregroundStyle(.primary)
                            Text("Run coding and debugging tasks on this machine or a remote host")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .multilineTextAlignment(.leading)
                        }
                        HStack(spacing: 4) {
                            ForEach(["claude", "codex", "cursor", "gemini"], id: \.self) { id in
                                AgentLogo(id: id, size: 16).opacity(0.85)
                            }
                            Text("& 15+ more")
                                .font(.caption2)
                                .foregroundStyle(.tertiary)
                                .padding(.leading, 2)
                        }
                    }
                    .padding(13)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .glassEffect(.regular, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("setup-card-agent")

                Button(action: onEnableHer) {
                    VStack(alignment: .leading, spacing: 8) {
                        HStack {
                            HerAvatar(size: 26, asleep: true)
                                .frame(width: 34, height: 34)
                                .background(Color(hex: "b3bcf2").opacity(0.18), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                            Spacer()
                            HStack(spacing: 2) {
                                Text("Turn on")
                                Image(systemName: "chevron.right").font(.caption2.weight(.semibold))
                            }
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(Color("AccentColor"))
                        }
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Turn on Her")
                                .font(.subheadline.weight(.semibold))
                                .foregroundStyle(.primary)
                            Text("Your personal assistant across devices—chats, remembers, and dispatches agents")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .multilineTextAlignment(.leading)
                        }
                    }
                    .padding(13)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .glassEffect(.regular, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("setup-card-her")
            }
            .frame(maxWidth: 340)
            .padding(.top, 2)

            machinePicker()
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("launch-both-empty")
    }
}
