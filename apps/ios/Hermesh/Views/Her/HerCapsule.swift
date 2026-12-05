import HermeshHer
import HermeshKit
import HermeshProto
import HermeshSessions
import SwiftUI

/// The sessions the conversation holds a card of (docs/her-team.md §17): Her started them there, or asked more of them there.
func herCardSessions(_ chat: HerChat) -> [String] {
    (chat.session.map(herChat) ?? []).compactMap { row in
        if case .session(let s) = row.kind { s.sessionID } else { nil }
    }
}

/// The capsule under Her's avatar (docs/her-team.md §17, docs/her-task-capsule-demo.html): one thing at a time, the first
/// that holds. Her's machine offline; Her's own status while she types, compacts or retries; the most urgent state of
/// the tasks this conversation holds a card of; her name while nothing goes on. Only a state of the tasks is pressed:
/// the state goes to the most urgent card (each tap within 5 seconds to the next), ⌄ lists them all.
struct HerCapsule: View {
    @Environment(AppModel.self) private var model
    @Environment(\.scenePhase) private var phase
    @Environment(\.accessibilityReduceMotion) private var still
    let chat: HerChat
    let machine: HerMachine
    let name: String
    /// ⌄'s list shows (the page animates it, and puts the keyboard away).
    @Binding var listing: Bool
    /// What the last tap went to, and when: a tap within 5 seconds goes to the next.
    @State private var cursor: (id: String, at: Date)?
    /// "1 / 3 · title", a moment after a tap.
    @State private var chip: (at: String, session: Session)?
    @State private var chipTask: Task<Void, Never>?

    static let height: CGFloat = 36

    var body: some View {
        TimelineView(.periodic(from: .now, by: chat.live?.live?.retryAt != nil ? 1 : 30)) { tick in
            content(now: tick.date)
        }
        // "1 / 3 · title" under the capsule, a moment after a tap: outside it, so neither its glass nor its
        // accessibility element holds it.
        .overlay(alignment: .top) {
            if let chip {
                HStack(spacing: 6) {
                    HerTaskMark(session: chip.session, size: 15)
                    Text(verbatim: chip.at).foregroundStyle(.secondary).monospacedDigit()
                    Text(chip.session.displayTitle).fontWeight(.medium).lineLimit(1)
                }
                .font(.footnote)
                .padding(.horizontal, 12).frame(height: 30)
                .glassEffect(.regular, in: .capsule)
                .fixedSize()
                .offset(y: Self.height + 8)
                .transition(.opacity)
                .allowsHitTesting(false)
                .accessibilityElement(children: .combine)
                .accessibilityIdentifier("her-cap-chip")
            }
        }
        .dynamicTypeSize(...DynamicTypeSize.xxLarge)
    }

    @ViewBuilder private func content(now: Date) -> some View {
        let state = herState(machine)
        let status = chat.live.flatMap { herStatus($0, now: now.timeIntervalSince1970 * 1000) }
        let tasks = conversationTasks(model.sessions, ids: herCardSessions(chat), now: now)
        if case .offline(let seen) = state {
            // Offline, before anything: the machine's own icon, faded as the session list fades it, and when it was last seen.
            still(identifier: "her-cap") {
                HStack(spacing: 7) {
                    EnvironmentBadge(machine: machine, explicitState: .offline, size: .sm, tiled: false, showDot: false)
                    Text(seen.map { String(localized: "Offline · seen \(agoText($0, now: model.now))") } ?? String(localized: "Offline"))
                        .lineLimit(1)
                }
                .font(.subheadline.weight(.medium))
                .foregroundStyle(.secondary)
            }
        } else if let status {
            // Her's own status, short-lived, alone: no state of the tasks, no ⌄, nothing to press.
            still(identifier: "her-cap") {
                Text(verbatim: herStatusWords(status))
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(Color(.label))
                    .shimmer(paused: phase != .active)
                    .lineLimit(1)
            }
        } else if tasks.team.tag == .quiet {
            still(identifier: "her-cap") { Text(name).font(.headline).lineLimit(1) }
        } else {
            pressed(tasks)
        }
    }

    /// Words on glass, nothing to press.
    private func still(identifier: String, @ViewBuilder _ words: () -> some View) -> some View {
        words()
            .padding(.horizontal, 14)
            .frame(height: Self.height)
            .glassEffect(.regular, in: .capsule)
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier(identifier)
    }

    /// The state, which goes to a card, and ⌄, which lists the tasks: two pills inside the glass.
    private func pressed(_ tasks: ConversationTasks) -> some View {
        HStack(spacing: 3) {
            Button { jump(tasks) } label: {
                HerTaskWords(team: tasks.team, paused: phase != .active)
                    .padding(.horizontal, 11)
                    .frame(height: 30)
                    .contentShape(.capsule)
            }
            .buttonStyle(HerPillStyle())
            .accessibilityLabel(Text(verbatim: HerTaskWords.spoken(tasks.team)))
            .accessibilityHint(Text("Goes to the most urgent task"))
            .accessibilityIdentifier("her-cap-go")
            // ⌄: a pill of its own, tinted so it reads as a button, 34×30 inside the capsule; what takes the tap is 44×44.
            Button { listing.toggle() } label: {
                Image(systemName: "chevron.down")
                    .font(.system(size: 15, weight: .semibold))
                    .rotationEffect(.degrees(listing ? 180 : 0))
                    .frame(width: 34, height: 30)
                    .background(Color(.tertiarySystemFill), in: .capsule)
                    .padding(.vertical, 7).padding(.horizontal, 5)
                    .contentShape(.rect)
                    .padding(.vertical, -7).padding(.horizontal, -5)
            }
            .buttonStyle(HerPillStyle(scale: 0.92))
            .accessibilityLabel(Text("Tasks from This Conversation"))
            .accessibilityIdentifier("her-cap-list")
        }
        .padding(3)
        .frame(height: Self.height)
        .glassEffect(.regular.interactive(), in: .capsule)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("her-cap")
        .animation(still ? nil : .snappy, value: tasks.team.tag)
    }

    /// The most urgent card, then the next on each tap within 5 seconds.
    private func jump(_ tasks: ConversationTasks) {
        let list = tasks.active
        guard !list.isEmpty else { return }
        let was = cursor.flatMap { c in Date().timeIntervalSince(c.at) < 5 ? list.firstIndex { $0.sessionID == c.id } : nil }
        let i = was.map { ($0 + 1) % list.count } ?? 0
        cursor = (list[i].sessionID, Date())
        chat.revealMessage = "session:\(list[i].sessionID)"
        withAnimation(.easeOut(duration: 0.2)) { chip = ("\(i + 1) / \(list.count)", list[i]) }
        chipTask?.cancel()
        chipTask = Task {
            try? await Task.sleep(for: .seconds(2))
            guard !Task.isCancelled else { return }
            withAnimation(.easeOut(duration: 0.3)) { chip = nil }
        }
    }
}

/// Her's status as the capsule says it.
func herStatusWords(_ status: HermeshHer.HerStatus) -> String {
    switch status {
    case .typing: String(localized: "Typing…")
    case .compacting: String(localized: "Compacting…")
    case .retrying: String(localized: "Retrying…")
    }
}

/// A pill inside the capsule: pressed, it darkens and shrinks a little.
private struct HerPillStyle: ButtonStyle {
    var scale: CGFloat = 0.95

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .background(configuration.isPressed ? Color(.quaternarySystemFill) : .clear, in: .capsule)
            .scaleEffect(configuration.isPressed ? scale : 1)
            .animation(.easeOut(duration: 0.12), value: configuration.isPressed)
    }
}

/// The state of the tasks, the most urgent alone: what waits, what failed, or what runs.
struct HerTaskWords: View {
    let team: TeamState
    let paused: Bool

    var body: some View {
        HStack(spacing: 7) {
            switch team.tag {
            case .waiting(let agent):
                dot(.orange)
                Text("\(agentShortTitle(agent)) is waiting").foregroundStyle(.orange)
            case .needYou(let n):
                dot(.orange)
                Text("\(n) need you").foregroundStyle(.orange)
            case .failed(let n):
                dot(.red)
                Text("\(n) failed")
            case .working(let n):
                HStack(spacing: -5) {
                    ForEach(team.runningAgents.prefix(3), id: \.self) { AgentLogo(id: $0, size: 18) }
                }
                Text("\(n) in progress").foregroundStyle(.secondary).shimmer(paused: paused)
            case .quiet:
                EmptyView()
            }
        }
        .font(.subheadline.weight(.medium))
        .lineLimit(1)
    }

    static func spoken(_ team: TeamState) -> String {
        switch team.tag {
        case .waiting(let agent): String(localized: "\(agentShortTitle(agent)) is waiting")
        case .needYou(let n): String(localized: "\(n) need you")
        case .failed(let n): String(localized: "\(n) failed")
        case .working(let n): String(localized: "\(n) in progress")
        case .quiet: ""
        }
    }

    private func dot(_ color: Color) -> some View { Circle().fill(color).frame(width: 9, height: 9) }
}

/// A task's mark, as its card has it.
struct HerTaskMark: View {
    let session: Session
    var size: CGFloat = 18

    var body: some View {
        if session.status == .waitingInput {
            Circle().fill(.orange).frame(width: 9, height: 9)
        } else if session.isFailed {
            Circle().fill(.red).frame(width: 9, height: 9)
        } else if session.isActive {
            AgentLogo(id: session.agent, size: size)
        } else {
            Image(systemName: "checkmark.circle.fill").foregroundStyle(.green).font(.system(size: size * 0.9))
        }
    }
}

/// ⌄'s list over the conversation, under the capsule: a tap anywhere else closes it, and does nothing else.
struct HerTaskListOverlay: View {
    @Environment(\.accessibilityReduceMotion) private var still
    let chat: HerChat
    let close: () -> Void

    var body: some View {
        ZStack(alignment: .top) {
            Color.clear.contentShape(.rect).ignoresSafeArea()
                .onTapGesture(perform: close)
                .accessibilityElement()
                .accessibilityLabel("Close")
                .accessibilityAddTraits(.isButton)
                .accessibilityAction { close() }
                .accessibilityIdentifier("her-tasks-close")
            HerTaskList(chat: chat, close: close)
                .padding(.top, 6)
                .transition(still ? .opacity : .scale(scale: 0.6, anchor: .top).combined(with: .opacity))
        }
        .transition(.opacity)
    }
}

/// ⌄: the conversation's tasks, one row each, grown from the capsule, over the conversation without dimming it: what
/// waits or failed, what runs, what finished in the last day, between hairlines. A tap goes to the card; a long press
/// offers Go to Card and Open Task. A tap anywhere else closes it.
struct HerTaskList: View {
    @Environment(AppModel.self) private var model
    let chat: HerChat
    let close: () -> Void

    var body: some View {
        TimelineView(.periodic(from: .now, by: 1)) { tick in
            let tasks = conversationTasks(model.sessions, ids: herCardSessions(chat), now: tick.date)
            ViewThatFits(in: .vertical) {
                content(tasks, now: tick.date)
                ScrollView { content(tasks, now: tick.date) }.scrollIndicators(.hidden)
            }
        }
        .glassEffect(.regular, in: RoundedRectangle(cornerRadius: 26, style: .continuous))
        .frame(maxWidth: 420)
        .padding(.horizontal, 12).padding(.bottom, 88)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("her-tasks")
    }

    private func content(_ tasks: ConversationTasks, now: Date) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text("Tasks from This Conversation").font(.headline)
                Text(verbatim: "\(tasks.list.count)").font(.subheadline).foregroundStyle(.secondary).monospacedDigit()
            }
            .padding(.horizontal, 16).padding(.top, 14).padding(.bottom, 6)
            ForEach(Array(tasks.list.enumerated()), id: \.element.sessionID) { i, s in
                if i > 0 && group(tasks.list[i - 1]) != group(s) {
                    Divider().padding(.horizontal, 16).padding(.vertical, 4)
                }
                row(s, now: now)
            }
        }
        .padding(.bottom, 8)
    }

    private func group(_ s: Session) -> Int { s.status == .waitingInput || s.isFailed ? 0 : s.isActive ? 1 : 2 }

    private func row(_ s: Session, now: Date) -> some View {
        Button { toCard(s) } label: {
            HStack(spacing: 10) {
                HerTaskMark(session: s).frame(width: 20)
                Text(s.displayTitle).font(.body).lineLimit(1).frame(maxWidth: .infinity, alignment: .leading)
                Group {
                    if s.status == .waitingInput {
                        Text("Waiting").foregroundStyle(.orange)
                    } else if s.isFailed {
                        Text("Failed").foregroundStyle(.red)
                    } else if s.isActive {
                        Text(s.turnStartedDate ?? s.createdDate, style: .timer).monospacedDigit()
                    } else {
                        HStack(spacing: 5) {
                            if model.unreadSessionIDs.contains(s.sessionID) { Circle().fill(Color.accentColor).frame(width: 7, height: 7) }
                            Text(agoText(s.updatedDate, now: now))
                        }
                    }
                }
                .font(.footnote).foregroundStyle(.secondary)
            }
            .padding(.horizontal, 16)
            .frame(minHeight: 44)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .contextMenu {
            Button("Go to Card", systemImage: "arrow.down.to.line") { toCard(s) }
            Button("Open Task", systemImage: "arrow.up.right.square") {
                close()
                model.openSession(s.sessionID)
            }
        }
        .accessibilityIdentifier("her-task-\(s.displayTitle)")
    }

    private func toCard(_ s: Session) {
        close()
        chat.revealMessage = "session:\(s.sessionID)"
    }
}

/// Where Her runs, under her name on her page (docs/her-team.md §17): "Runs on <machine>", "· Offline" while it is.
/// Words: the environments are over her box (HerEnvPlace).
struct HerRunsOn: View {
    @Environment(AppModel.self) private var model: AppModel?
    let machine: HerMachine

    var body: some View {
        let lit = model?.environmentState(machine).isLit ?? herReachable(machine)
        HStack(spacing: 6) {
            Text("Runs on").foregroundStyle(.secondary)
            EnvironmentBadge(machine: machine, size: .sm, tiled: false)
            Text(machine.machineName)
                .fontWeight(.medium)
                .foregroundStyle(lit ? .primary : .secondary)
                .lineLimit(1)
                .truncationMode(.middle)
        }
        .font(.subheadline)
        .frame(minHeight: 28)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("her-runs-on")
    }
}
