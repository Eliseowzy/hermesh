import HermeshHer
import HermeshKit
import HermeshProto
import HermeshSessions
import SwiftUI

/// The Her entry (docs/her-server.md §9): the conversation with Her, the
/// environment's assistant, as the whole page, under her mark and her name;
/// a tap on them opens her settings, where her environments are. The first
/// run while Her runs nowhere.
struct HerView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let envs = herEnvironments(model.machines)
        if let m = herPick(envs, remembered: model.her.machine) {
            HerPage(machine: m).id(m.machineID)
        } else if model.hasWorld {
            HerFirstRun()
        } else { // the machines are not read yet: whether she runs is not known
            PageLoader(text: "Reading your machines…").rootToolbar(sync: false)
        }
    }
}

/// One environment's Her: the menu button, her mark large in the middle with her name tag over its lower edge, and
/// the conversation scrolling under them, fading as it reaches them. The tag says what the team is doing
/// (docs/her-team.md §4.2) and opens the team panel; her mark opens her page (docs/her-panel-demo.html), where her
/// work, her abilities and her settings are, or closes the panel while it shows; it is marked while something of hers
/// waits for the owner. The header keeps its size and position while the keyboard opens.
private struct HerPage: View {
    @Environment(AppModel.self) private var model
    @Environment(\.scenePhase) private var phase
    @Environment(\.accessibilityReduceMotion) private var still
    /// With the bars on the side, the menu button is in the system's bar, as on every page; the top is still hers.
    @Environment(\.barsOnTheSide) private var sideBars
    @Environment(\.menuCoversPage) private var menuCoversPage
    let machine: HerMachine
    /// The team panel shows.
    @State private var team = false
    /// The add-environment sheet shows from ⋯.
    @State private var addingEnvironment = false
    /// The environments show, from the left of the name tag (docs/her-env-switch-demo.html).
    @State private var choosingEnvironment = false
    /// What the environments sheet goes on to once it is down: another environment, or adding one.
    @State private var afterChoosing: AfterChoosing?
    /// How far a sideways swipe on the top has gone, which the conversation follows.
    @State private var swipe: CGFloat = 0
    /// Whether letting go of the swipe now goes to the next environment; a tick each time it changes.
    @State private var swipeArmed = false
    @State private var swipeEndedAt: TimeInterval = 0
    @State private var swipeHaptic = UISelectionFeedbackGenerator()
    /// How wide the top is, which the swipe is measured against.
    @State private var barWidth: CGFloat = 390
    /// How tall the status bar is, where the conversation fades out.
    @State private var statusBar: CGFloat = 0
    /// How tall the bar under it is (the buttons, her mark and the tag), where the conversation fades out.
    @State private var barHeight: CGFloat = 0
    /// How tall the band where the conversation fades out is.
    private let fade: CGFloat = 20

    var body: some View {
        let chat = model.her.chat(machine.machineID, model: model)
        let state = herState(machine)
        Group {
            if chat.bot != nil {
                HerConversation(chat: chat, machine: machine, state: state, elsewhere: true)
            } else {
                HerStatus(machine: machine, state: state)
            }
        }
        // The whole page whatever shows: her mark at the top and the panel's dim over all of it, not around a
        // status as tall as its words.
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        // A swipe on the top to another environment: the conversation follows the finger.
        .offset(x: swipe)
        .opacity(1 - min(0.5, abs(swipe) / max(barWidth, 1) * 0.7))
        .background(Color(.systemBackground))
        // Scrolled up, the conversation fades out in a short band at the bar's lower edge and is gone under her mark,
        // the buttons and the clock: no blurred message reads behind them, and no line where a blur would stop.
        // Drawn as a top overlay rather than `.mask` so the conversation stays out of an offscreen mask group and keeps
        // native `safeAreaBar` bottom scroll-edge blur and Liquid Glass backdrop sampling under `HerComposer`.
        .scrollEdgeEffectHidden(true, for: .top)
        .overlay(alignment: .top) {
            HerTopFade(height: max(statusBar + barHeight - fade, statusBar), fade: fade)
        }
        // Over the conversation and its composer, under her mark: the panel grows from where the tag is.
        .overlay(alignment: .top) {
            if team {
                ZStack(alignment: .top) {
                    Color.black.opacity(0.22).ignoresSafeArea()
                        .onTapGesture { showTeam(false) }
                        .accessibilityElement()
                        .accessibilityLabel("Close")
                        .accessibilityAddTraits(.isButton)
                        .accessibilityAction { showTeam(false) }
                        .accessibilityIdentifier("team-close")
                    TeamPanel { showTeam(false) }
                        .padding(.top, -tagHeight - 4)
                        .transition(still ? .opacity : .scale(scale: 0.3, anchor: .top).combined(with: .opacity))
                }
                .transition(.opacity)
            }
        }
        .toolbar(sideBars && !menuCoversPage ? .visible : .hidden, for: .navigationBar)
        // With the bars on the side (iPhone Duo), the menu button and Progress are in the system's bar while in view.
        .toolbar {
            if sideBars && !menuCoversPage {
                MenuToolbarItem()
                if chat.bot != nil { ToolbarItem(placement: .topBarTrailing) { HerProgressButton(marks: herProgressMarks(chat), inBar: true) } }
                ToolbarItem(placement: .topBarTrailing) {
                    Menu {
                        herMoreMenuItems
                    } label: {
                        Image(systemName: "ellipsis")
                    }
                    .accessibilityLabel("More")
                    .accessibilityIdentifier("her-more")
                }
            }
        }
        .safeAreaBar(edge: .top) { header(chat, state: state) }
        // Outside the bar, the top inset is the status bar's (or the system's bar's, beside the menu).
        .onGeometryChange(for: CGFloat.self) { $0.safeAreaInsets.top } action: { statusBar = $0 }
        // A row opened, or a sheet: the panel is done.
        .onChange(of: model.path) { team = false }
        .onChange(of: model.sheet) { team = false }
        .onChange(of: model.accountPresented) { team = false }
        .onChange(of: model.drawerOpen) { team = false }
        .onAppear {
            model.her.machine = machine.machineID
            model.her.conversation = nil
        }
        .herConnections(chat, machine: machine)
        // Nothing is unread while the owner looks.
        .task(id: [chat.bot?.unread ?? 0, chat.envUp ? 1 : 0, phase == .active ? 1 : 0]) { if phase == .active { await chat.markRead() } }
        .herAISharingAlert(chat)
        .sheet(isPresented: $addingEnvironment) { HerAddSheet().environment(model) }
        .sheet(isPresented: $choosingEnvironment, onDismiss: {
            switch afterChoosing {
            case .go(let id): go(to: id)
            case .add: addingEnvironment = true
            case nil: break
            }
            afterChoosing = nil
        }) {
            HerEnvironmentsSheet(current: machine.machineID) { e in
                if e.machineID != machine.machineID { afterChoosing = .go(e.machineID) }
                choosingEnvironment = false
            } add: {
                afterChoosing = .add
                choosingEnvironment = false
            }
            .environment(model)
        }
    }

    private enum AfterChoosing { case go(String), add }

    private var envs: [HerMachine] { herEnvironments(model.machines) }

    /// To another environment: its page takes this one's place.
    private func go(to id: String) {
        withAnimation(still ? nil : .snappy(duration: 0.3)) { model.her.machine = id }
    }

    /// A swipe just ended: the tap that may end it too is not one.
    private var justSwiped: Bool { CACurrentMediaTime() - swipeEndedAt < 0.3 }

    /// A sideways swipe on the top, to the environment before or after this one (docs/her-env-switch-demo.html): the
    /// conversation follows the finger; past the line letting go goes there, with a tick as it is crossed, either way.
    private var envSwipe: some Gesture {
        DragGesture(minimumDistance: 16)
            .onChanged { v in
                guard swipe != 0 || abs(v.translation.width) > abs(v.translation.height) else { return }
                let can = herNeighbor(envs, of: machine.machineID, step: v.translation.width < 0 ? 1 : -1) != nil
                if swipe == 0 { swipeHaptic.prepare() }
                swipe = can ? v.translation.width : v.translation.width * 0.22
                let armed = can && herSwipeArmed(Double(swipe), width: Double(barWidth), armed: swipeArmed)
                if armed != swipeArmed {
                    swipeArmed = armed
                    swipeHaptic.selectionChanged()
                    swipeHaptic.prepare()
                }
            }
            .onEnded { v in
                defer { swipeArmed = false }
                guard swipe != 0 else { return }
                swipeEndedAt = CACurrentMediaTime()
                let flung = abs(v.predictedEndTranslation.width) > barWidth * 0.6 && (v.predictedEndTranslation.width < 0) == (swipe < 0)
                if swipeArmed || flung, let next = herNeighbor(envs, of: machine.machineID, step: swipe < 0 ? 1 : -1) {
                    if !swipeArmed { swipeHaptic.selectionChanged() }
                    go(to: next.machineID)
                } else {
                    withAnimation(still ? nil : .spring(response: 0.35, dampingFraction: 0.8)) { swipe = 0 }
                }
            }
    }

    private func header(_ chat: HerChat, state: HerEnvState) -> some View {
        ZStack(alignment: .top) {
            HStack(spacing: 8) {
                if !sideBars { GlassMenuButton() }
                Spacer()
                // Progress, looked at often: a button of its own, not a card of her page (docs/her-team.md §15).
                if chat.bot != nil, !sideBars { HerProgressButton(marks: herProgressMarks(chat)) }
                if !sideBars {
                    Menu {
                        herMoreMenuItems
                    } label: {
                        BarIcon(systemImage: "ellipsis")
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("More")
                    .accessibilityIdentifier("her-more")
                }
            }
            VStack(spacing: -16) {
                avatar(chat, size: 72).zIndex(1)
                tagRow(chat, state: state)
            }
        }
        // The tag's words grow with the text size, up to what the top has room for.
        .dynamicTypeSize(...DynamicTypeSize.xxLarge)
        .padding(.horizontal, 16).padding(.bottom, 4)
        .keyboardAwayOnTap()
        // Only the top swipes to another environment: a message swiped left replies to it.
        .simultaneousGesture(envSwipe, including: envs.count > 1 ? .all : .subviews)
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { barHeight = $0 }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { barWidth = $0 }
    }

    /// The name tag, and while Her runs on several machines the environments before and after this one beside it,
    /// fading toward the edges: a tap goes there (docs/her-env-switch-demo.html).
    private func tagRow(_ chat: HerChat, state: HerEnvState) -> some View {
        let envs = self.envs
        let many = envs.count > 1
        return HStack(spacing: 0) {
            if many { neighbor(herNeighbor(envs, of: machine.machineID, step: -1), before: true) }
            tag(chat, state: state, place: many ? machine.machineName : nil)
            if many { neighbor(herNeighbor(envs, of: machine.machineID, step: 1), before: false) }
        }
        .offset(x: swipe * 0.3)
    }

    private func neighbor(_ e: HerMachine?, before: Bool) -> some View {
        ZStack(alignment: before ? .trailing : .leading) {
            Color.clear.frame(height: 44)
            if let e {
                Button { go(to: e.machineID) } label: {
                    HStack(spacing: 5) {
                        if e.her.unread > 0 { Circle().fill(Color.accentColor).frame(width: 6, height: 6) }
                        if !herReachable(e) { Image(systemName: "moon.fill").imageScale(.small) }
                        Text(e.machineName).lineLimit(1)
                    }
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .fixedSize()
                    .padding(.horizontal, 10)
                    .frame(height: 44)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text(verbatim: e.machineName))
                .accessibilityValue(Text(verbatim: herEnvironmentDetail(e)))
                .accessibilityIdentifier(before ? "her-env-previous" : "her-env-next")
            }
        }
        .frame(maxWidth: .infinity)
        .clipped()
        .mask {
            LinearGradient(stops: [.init(color: .clear, location: 0), .init(color: .black, location: 0.75)],
                           startPoint: before ? .leading : .trailing, endPoint: before ? .trailing : .leading)
        }
    }

    private func avatar(_ chat: HerChat, size: CGFloat) -> some View {
        Button {
            // Over the panel, it closes it: her page would open from under it.
            if team { showTeam(false) } else { model.path.append(.herSettings) }
        } label: {
            HerAvatar(size: size, busy: chat.live.map(herBusy) ?? false, greet: true)
                .background { HerArrival() }
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text(chat.bot?.name ?? "Her"))
        .accessibilityHint(team ? Text("Closes the team panel") : Text("Opens Her’s page"))
        .accessibilityIdentifier("her-avatar")
    }

    /// Her's name tag. While Her runs on several machines it splits: the machine on the left, never covered by Her's
    /// status, opening the environments; what goes on on the right, opening the team panel as before.
    private func tag(_ chat: HerChat, state: HerEnvState, place: String?) -> some View {
        let words = HerTag(name: chat.bot?.name ?? "Her",
                           session: chat.live,
                           team: teamState(model.sessions, requests: model.pairings.count),
                           paused: phase != .active,
                           place: place)
        return Group {
            if let place {
                HStack(spacing: 0) {
                    Button {
                        if !justSwiped { choosingEnvironment = true }
                    } label: {
                        Text(verbatim: place).font(.headline).lineLimit(1)
                            .padding(.leading, 14).padding(.trailing, 10)
                            .frame(height: tagHeight)
                            .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityHint(Text("Shows Her’s environments"))
                    .accessibilityIdentifier("her-env-switch")
                    Capsule().fill(.tertiary).frame(width: 1, height: 14)
                    Button {
                        if !justSwiped { showTeam(true) }
                    } label: {
                        words
                            .frame(height: tagHeight)
                            .padding(.leading, 10).padding(.trailing, 14)
                            .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityHint(Text("Shows what your agents are doing"))
                    .accessibilityIdentifier("her-tag")
                }
                .glassEffect(.regular.interactive(), in: .capsule)
            } else {
                Button {
                    showTeam(true)
                } label: {
                    words
                        .frame(height: tagHeight)
                        .padding(.horizontal, 14)
                        .glassEffect(.regular.interactive(), in: .capsule)
                }
                .buttonStyle(.plain)
                .accessibilityHint(Text("Shows what your agents are doing"))
                .accessibilityIdentifier("her-tag")
            }
        }
        // The panel takes its place.
        .opacity(team ? 0 : 1)
        .allowsHitTesting(!team)
    }

    private let tagHeight: CGFloat = 36

    private func showTeam(_ on: Bool) {
        if on { hideKeyboard() }
        withAnimation(still ? .easeOut(duration: 0.15) : .snappy(duration: 0.36, extraBounce: 0.08)) { team = on }
    }

    /// ⋯: the environment's Remote Desktop and console, another environment, Her's settings. The environments are the
    /// name tag's.
    @ViewBuilder private var herMoreMenuItems: some View {
        if machine.canShowRemoteDesktopInMenu {
            Button("Remote Desktop", systemImage: "display") {
                model.openRemoteDesktop(machine)
            }
            .accessibilityIdentifier("her-more-remote-desktop")
            Divider()
        }
        Section {
            Button("Manage Configuration", systemImage: "arrow.up.right.square") {
                model.path.append(.herConsole)
            }
            .disabled(!herReachable(machine))
            .accessibilityIdentifier("her-more-console")
            Button("Add Environment…", systemImage: "plus") {
                addingEnvironment = true
            }
            .accessibilityIdentifier("her-more-add-environment")
            Button("Her’s Settings", systemImage: "gearshape") {
                model.path.append(.herSettings)
            }
            .accessibilityIdentifier("her-more-settings")
        }
    }
}

/// Her's environments, from the left of her name tag (docs/her-env-switch-demo.html): each with whether it is online
/// and what is unread there, the one shown checked; a tap goes there. Add Environment last.
private struct HerEnvironmentsSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let current: String
    let choose: (HerMachine) -> Void
    let add: () -> Void

    var body: some View {
        NavigationStack {
            List {
                Section {
                    ForEach(herEnvironments(model.machines), id: \.machineID) { e in
                        HerEnvironmentRow(environment: e, current: e.machineID == current) { choose(e) }
                    }
                }
                Section {
                    Button("Add Environment…", systemImage: "plus", action: add)
                        .accessibilityIdentifier("her-envs-add")
                }
            }
            .navigationTitle("Environments")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .topBarTrailing) { Button(role: .close) { dismiss() } } }
        }
        .presentationDetents([.medium, .large])
    }
}

/// Above Her's box on her page: another environment with something unread, the most first, as a line that goes there
/// (docs/her-env-switch-demo.html).
struct HerElsewhere: View {
    @Environment(AppModel.self) private var model
    @Environment(\.accessibilityReduceMotion) private var still
    let current: String

    var body: some View {
        if let e = herUnreadElsewhere(model.machines, excluding: current).first {
            Button {
                withAnimation(still ? nil : .snappy(duration: 0.3)) { model.her.machine = e.machineID }
            } label: {
                HStack(spacing: 7) {
                    Circle().fill(Color.accentColor).frame(width: 7, height: 7)
                    Text("\(Int(e.her.unread)) unread on \(e.machineName)").lineLimit(1)
                    Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(.tertiary)
                }
                .font(.footnote.weight(.medium))
                .padding(.horizontal, 14)
                .frame(minHeight: 36)
                .glassEffect(.regular.interactive(), in: .capsule)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("her-elsewhere")
        }
    }
}

/// Her's name tag under her avatar: her name, and what the team is doing; while Her answers (and isn't awaiting
/// approval), her live status replaces her name in place. The connection is said in the `···` bubble at the foot of
/// her conversation (`HerConnectionBubble`). With a `place` (the machine, on the tag's left half), what goes on alone:
/// her status, the team's words, or quiet, the team's mark.
private struct HerTag: View {
    @Environment(\.accessibilityReduceMotion) private var still
    let name: String
    let session: HerSession?
    let team: TeamState
    /// Nothing turns while the app is not in front.
    let paused: Bool
    var place: String? = nil

    var body: some View {
        TimelineView(.periodic(from: .now, by: session?.live?.retryAt != nil ? 1 : 60)) { tick in
            let status = session.flatMap { herStatus($0, now: tick.date.timeIntervalSince1970 * 1000) }
            let statusText = status.map(Self.words(for:))
            content(statusText: statusText)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(Text(verbatim: spoken(statusText: statusText)))
        }
    }

    private func content(statusText: String?) -> some View {
        HStack(spacing: 7) {
            if place == nil || statusText != nil {
                HStack(spacing: 5) {
                    if let statusText {
                        Text(verbatim: statusText)
                            .font(.subheadline.weight(.medium))
                            .foregroundStyle(Color(.label))
                            .shimmer(paused: paused)
                    } else {
                        Text(name).font(.headline)
                    }
                }
            }
            if team.tag == .quiet {
                // Quiet beside the machine's name: the team is still a tap away.
                if place != nil && statusText == nil { Image(systemName: "person.2").foregroundStyle(.tertiary) }
            } else {
                if place == nil || statusText != nil { Capsule().fill(.tertiary).frame(width: 1, height: 14) }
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
                    Text("\(n) working").foregroundStyle(.secondary).shimmer(paused: paused)
                case .quiet:
                    EmptyView()
                }
                if !team.running.isEmpty {
                    if case .working = team.tag {} else {
                        Text("\(team.running.count) working").foregroundStyle(.secondary).monospacedDigit().shimmer(paused: paused)
                    }
                }
            }
        }
        .font(.subheadline.weight(.medium))
        .lineLimit(1)
        .animation(still ? nil : .snappy, value: team.tag)
        .animation(still ? nil : .easeInOut(duration: 0.2), value: statusText)
    }

    fileprivate static func words(for status: HermeshHer.HerStatus) -> String {
        switch status {
        case .typing: String(localized: "Typing…")
        case .compacting: String(localized: "Compacting…")
        case .retrying: String(localized: "Retrying…")
        }
    }

    /// What the tag says, in words.
    private func spoken(statusText: String?) -> String {
        var parts = [statusText ?? (place == nil ? name : String(localized: "Team"))]
        switch team.tag {
        case .waiting(let agent): parts.append(String(localized: "\(agentShortTitle(agent)) is waiting"))
        case .needYou(let n): parts.append(String(localized: "\(n) need you"))
        case .failed(let n): parts.append(String(localized: "\(n) failed"))
        case .working(let n): parts.append(String(localized: "\(n) working"))
        case .quiet: break
        }
        if case .working = team.tag {} else if team.tag != .quiet && !team.running.isEmpty { parts.append(String(localized: "\(team.running.count) working")) }
        return parts.joined(separator: ", ")
    }

    private func dot(_ color: Color) -> some View { Circle().fill(color).frame(width: 9, height: 9) }
}

/// The team panel (docs/her-team.md §4.3): what needs the owner, answered in place where one tap can, what
/// runs and what ended last, on glass under Her's mark; its head leads to Work.
private struct TeamPanel: View {
    @Environment(AppModel.self) private var model
    let close: () -> Void

    var body: some View {
        let team = teamState(model.sessions, requests: model.pairings.count)
        let today = model.work[.today]?.sessions
        // As tall as what it lists, and scrolling once that is taller than the page.
        ViewThatFits(in: .vertical) {
            content(team, today: today)
            ScrollView { content(team, today: today) }.scrollIndicators(.hidden)
        }
        .glassEffect(.regular, in: RoundedRectangle(cornerRadius: 34, style: .continuous))
        // Short of the composer's row however much it lists: the dim to tap stays in sight on a small iPhone.
        .padding(.horizontal, 10).padding(.bottom, 88)
        .task { await model.loadWork(.today) }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("team-panel")
    }

    private func content(_ team: TeamState, today: Int?) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline) {
                Text("Team").font(.title2.bold())
                Spacer()
                Button {
                    close()
                    model.open(.overview)
                } label: {
                    HStack(spacing: 3) {
                        if let today { Text("Today · \(today) sessions") } else { Text("Overview") }
                        Image(systemName: "chevron.right").font(.caption2.weight(.semibold))
                    }
                    .font(.subheadline).foregroundStyle(.secondary)
                    .frame(minHeight: 44).contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("team-work")
            }
            .padding(.horizontal, 8)
            .contentShape(.rect)
            .simultaneousGesture(DragGesture(minimumDistance: 20).onEnded { drag in
                if drag.translation.height < -30 && abs(drag.translation.height) > abs(drag.translation.width) { close() }
            })
            if team.waiting.isEmpty && team.running.isEmpty && team.failed.isEmpty && model.pairings.isEmpty {
                Text("Nothing is running now.").font(.callout).foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity).padding(.vertical, 18)
            }
            TeamLists(team: team, pairings: model.pairings, finished: 2, finishedTitle: "Just Finished", fill: AnyShapeStyle(Color(.secondarySystemGroupedBackground).opacity(0.72)))
        }
        .padding(.horizontal, 12).padding(.top, 30).padding(.bottom, 14)
    }
}

/// Her's connections while a page of hers shows the environment (docs/her-server.md §5.1): the environment's,
/// while her runs there; the conversation's, opened again when what it follows changes (a cleared conversation is a
/// new one; a model just connected opens it); and what this iPhone keeps. The pages hold them one after another
/// (HerChat.hold), so going from her conversation to Progress, a card's record or her settings opens nothing again.
private struct HerConnections: ViewModifier {
    let chat: HerChat
    let machine: HerMachine

    func body(content: Content) -> some View {
        let running = herReachable(machine) && machine.her.running
        // A task conversation whose id Her has not created yet (`""`) never opens her main conversation.
        let targetBot = chat.conversation == "" ? nil : chat.bot?.id
        let sessionNow = chat.conversation ?? chat.bot?.sessionID
        let following = HerChat.Following(bot: targetBot, session: sessionNow, conversation: chat.conversation, running: running, modelReady: machine.her.modelReady)
        content
            .task(id: following) {
                if chat.isMainConversation && chat.kept == nil { await chat.loadKept() }
                let botNow = chat.conversation == "" ? nil : chat.bot?.id
                let sesNow = chat.conversation ?? chat.bot?.sessionID
                let current = HerChat.Following(bot: botNow, session: sesNow, conversation: chat.conversation, running: running, modelReady: machine.her.modelReady)
                await chat.hold(current)
            }
            .task { if chat.isMainConversation && chat.kept == nil { await chat.loadKept() } }
            .task(id: herReachable(machine)) { await chat.refreshWaiting() }
            // Delivered meanwhile: what waits is asked for again as the conversation grows.
            .onChange(of: chat.live?.entries.count) { if !chat.waiting.isEmpty { Task { await chat.refreshWaiting() } } }
    }
}

/// A conversation of the owner's with Her besides her main one, opened from the task list (docs/her-conversations.md §3.2):
/// Her's chat on that conversation, under the same Her header as her main page (her large animated mark, her floating name
/// and team capsule, and Progress on the right), plus ⋯ for this conversation's actions and Her's settings.
struct HerConversationPage: View {
    @Environment(AppModel.self) private var model
    @Environment(\.scenePhase) private var phase
    @Environment(\.accessibilityReduceMotion) private var still
    @Environment(\.barsOnTheSide) private var sideBars
    @Environment(\.menuCoversPage) private var menuCoversPage
    let sessionID: String
    var isRoot = true
    @State private var team = false
    @State private var statusBar: CGFloat = 0
    @State private var barHeight: CGFloat = 0
    @State private var renaming = false
    @State private var archiving = false
    @State private var deleting = false
    @State private var offlinePrompt: (text: String, sent: Date?, attachments: [Hermesh_Session_V1_AttachmentRef])?

    private let fade: CGFloat = 20
    private let tagHeight: CGFloat = 36

    private var session: Session? { model.session(sessionID) }
    private var machine: HerMachine? { session.flatMap { s in model.machines.first { $0.machineID == s.machineID } } }

    var body: some View {
        if let session, let machine {
            conversationScreen(session: session, machine: machine)
        } else {
            loadingScreen
        }
    }

    private func conversationScreen(session: Session, machine: HerMachine) -> some View {
        let convID = session.providerSessionRef
        let chat = model.her.chat(machine.machineID, conversation: convID, model: model)
        return conversationStage(session: session, machine: machine, chat: chat, convID: convID)
            .toolbar(sideBars && !menuCoversPage ? .visible : .hidden, for: .navigationBar)
            .background { if !sideBars { SwipesBack() } }
            .toolbar { sideBarItems(session: session, machine: machine, chat: chat, convID: convID) }
            .onChange(of: model.path) { team = false }
            .onChange(of: model.sheet) { team = false }
            .onChange(of: model.accountPresented) { team = false }
            .onChange(of: model.drawerOpen) { team = false }
            .onAppear {
                model.her.machine = machine.machineID
                model.her.conversation = convID.isEmpty ? nil : convID
            }
            .onChange(of: convID) { _, next in
                model.her.conversation = next.isEmpty ? nil : next
            }
            .herConnections(chat, machine: machine)
            .herAISharingAlert(chat)
            .background {
                if sideBars && menuCoversPage {
                    Color.clear.sessionDialogs(session, renaming: $renaming, archiving: $archiving, deleting: $deleting)
                }
            }
            .onChange(of: archiving) { _, on in if on { hideKeyboard() } }
            .onChange(of: deleting) { _, on in if on { hideKeyboard() } }
            .task(id: "\(sessionID)/\(session.offlineQueued)") {
                await loadOfflinePrompt(session: session, convID: convID)
            }
    }

    private func conversationStage(session: Session, machine: HerMachine, chat: HerChat, convID: String) -> some View {
        let state = herState(machine)
        return Group {
            if chat.bot != nil && !convID.isEmpty {
                HerConversation(chat: chat, machine: machine, state: state, archived: session.status == .archived)
            } else if session.offlineQueued {
                offlineQueuedView(session: session, machine: machine)
            } else {
                HerStatus(machine: machine, state: state)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Color(.systemBackground))
        .scrollEdgeEffectHidden(true, for: .top)
        .overlay(alignment: .top) {
            HerTopFade(height: max(statusBar + barHeight - fade, statusBar), fade: fade)
        }
        .overlay(alignment: .top) { teamOverlay }
        .safeAreaBar(edge: .top) {
            VStack(spacing: 6) {
                header(session: session, machine: machine, chat: chat, convID: convID)
                if session.status == .archived {
                    ArchivedNote(session: session).padding(.horizontal, 16)
                }
            }
            .keyboardAwayOnTap()
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { barHeight = $0 }
        }
        .onGeometryChange(for: CGFloat.self) { $0.safeAreaInsets.top } action: { statusBar = $0 }
    }

    @ViewBuilder private var teamOverlay: some View {
        if team {
            ZStack(alignment: .top) {
                Color.black.opacity(0.22).ignoresSafeArea()
                    .onTapGesture { showTeam(false) }
                    .accessibilityElement()
                    .accessibilityLabel("Close")
                    .accessibilityAddTraits(.isButton)
                    .accessibilityAction { showTeam(false) }
                    .accessibilityIdentifier("team-close")
                TeamPanel { showTeam(false) }
                    .padding(.top, -tagHeight - 4)
                    .transition(still ? .opacity : .scale(scale: 0.3, anchor: .top).combined(with: .opacity))
            }
            .transition(.opacity)
        }
    }

    @ToolbarContentBuilder
    private func sideBarItems(session: Session, machine: HerMachine, chat: HerChat, convID: String) -> some ToolbarContent {
        if sideBars && !menuCoversPage {
            if isRoot { MenuToolbarItem() }
            if chat.bot != nil && !convID.isEmpty {
                ToolbarItem(placement: .topBarTrailing) { HerProgressButton(marks: herProgressMarks(chat), inBar: true) }
            }
            ToolbarItem(placement: .topBarTrailing) {
                Menu {
                    moreItems(session: session, machine: machine)
                } label: {
                    Image(systemName: "ellipsis")
                }
                .accessibilityLabel("More")
                .accessibilityIdentifier("session-more")
                .sessionDialogs(session, renaming: $renaming, archiving: $archiving, deleting: $deleting)
            }
        }
    }

    private func loadOfflinePrompt(session: Session, convID: String) async {
        guard session.offlineQueued, convID.isEmpty, let res = try? await model.api?.getSession(sessionID, cachedOnly: true) else { return }
        if let item = res.projection.items.first(where: { $0.kind == .userMessage }) {
            offlinePrompt = (item.text, dateOf(item.createdAt, set: item.hasCreatedAt), item.attachments)
        } else if let run = res.projection.runs.first {
            offlinePrompt = (run.prompt, dateOf(run.createdAt, set: run.hasCreatedAt), run.attachments)
        }
    }

    private var loadingScreen: some View {
        PageLoader(text: "Reading the conversation…", bare: true)
            .safeAreaBar(edge: .top) {
                HStack {
                    if !sideBars {
                        if !isRoot {
                            Button { model.path.removeLast() } label: { BarIcon(systemImage: "chevron.backward") }
                                .buttonStyle(.plain)
                                .accessibilityLabel("Back")
                                .accessibilityIdentifier("BackButton")
                        } else {
                            GlassMenuButton()
                        }
                    }
                    Spacer()
                }
                .padding(.horizontal, 16).padding(.bottom, 4)
            }
            .toolbar(sideBars && !menuCoversPage ? .visible : .hidden, for: .navigationBar)
            .toolbar {
                if sideBars && !menuCoversPage, isRoot { MenuToolbarItem() }
            }
    }

    private func header(session: Session, machine: HerMachine, chat: HerChat, convID: String) -> some View {
        ZStack(alignment: .top) {
            HStack(spacing: 8) {
                if !sideBars {
                    if !isRoot {
                        Button { model.path.removeLast() } label: { BarIcon(systemImage: "chevron.backward") }
                            .buttonStyle(.plain)
                            .accessibilityLabel("Back")
                            .accessibilityIdentifier("BackButton")
                    } else {
                        GlassMenuButton()
                    }
                }
                Spacer()
                if !sideBars {
                    if chat.bot != nil && !convID.isEmpty {
                        HerProgressButton(marks: herProgressMarks(chat))
                    }
                    Menu {
                        moreItems(session: session, machine: machine)
                    } label: {
                        BarIcon(systemImage: "ellipsis")
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("More")
                    .accessibilityIdentifier("session-more")
                    .sessionDialogs(session, renaming: $renaming, archiving: $archiving, deleting: $deleting)
                }
            }
            VStack(spacing: -16) {
                Button {
                    if team {
                        showTeam(false)
                    } else {
                        model.her.machine = machine.machineID
                        model.path.append(.herSettings)
                    }
                } label: {
                    HerAvatar(size: 72, busy: chat.live.map(herBusy) ?? false, greet: true)
                        .background { HerArrival() }
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text(chat.bot?.name ?? "Her"))
                .accessibilityHint(team ? Text("Closes the team panel") : Text("Opens Her’s page"))
                .accessibilityIdentifier("her-avatar")
                .zIndex(1)

                Button {
                    showTeam(true)
                } label: {
                    HerTag(name: chat.bot?.name ?? "Her",
                           session: chat.live,
                           team: teamState(model.sessions, requests: model.pairings.count),
                           paused: phase != .active)
                        .frame(height: tagHeight)
                        .padding(.horizontal, 14)
                        .glassEffect(.regular.interactive(), in: .capsule)
                }
                .buttonStyle(.plain)
                .accessibilityHint(Text("Shows what your agents are doing"))
                .accessibilityIdentifier("her-tag")
                .opacity(team ? 0 : 1)
                .allowsHitTesting(!team)
            }
        }
        .dynamicTypeSize(...DynamicTypeSize.xxLarge)
        .padding(.horizontal, 16).padding(.bottom, 4)
    }

    private func showTeam(_ on: Bool) {
        if on { hideKeyboard() }
        withAnimation(still ? .easeOut(duration: 0.15) : .snappy(duration: 0.36, extraBounce: 0.08)) { team = on }
    }

    @ViewBuilder private func moreItems(session: Session, machine: HerMachine) -> some View {
        if machine.canShowRemoteDesktopInMenu {
            Button("Remote Desktop", systemImage: "display") {
                model.openRemoteDesktop(machine)
            }
            .accessibilityIdentifier("session-remote-desktop")
            Divider()
        }
        SessionActions(session: session, renaming: $renaming, archiving: $archiving, deleting: $deleting)
        Divider()
        Button("Her’s Settings", systemImage: "gearshape") {
            model.her.machine = machine.machineID
            model.path.append(.herSettings)
        }
        .accessibilityIdentifier("her-conversation-settings")
    }

    private func offlineQueuedView(session: Session, machine: HerMachine) -> some View {
        let reachable = machine.local || (model.status.relayConnected && machine.online && machine.unreachable.isEmpty)
        return ScrollView {
            VStack(alignment: .leading, spacing: 13) {
                if let p = offlinePrompt {
                    PromptBubble(text: p.text, sent: p.sent, attachments: p.attachments, sessionID: session.sessionID, machineID: session.machineID,
                                 faded: true, note: PromptNote(kind: .waiting(machine: machine.machineName) {
                                     Task { _ = await model.delete(session) }
                                 })) { EmptyView() }
                }
                ConnectionLine(machine: machine, linkUp: reachable)
            }
            .padding(.horizontal, 20).padding(.top, 13).padding(.bottom, 21)
        }
        .defaultScrollAnchor(.bottom, for: .initialOffset)
    }
}

extension View {
    func herConnections(_ chat: HerChat, machine: HerMachine) -> some View { modifier(HerConnections(chat: chat, machine: machine)) }
}

private struct HerTopFade: View {
    let height: CGFloat
    let fade: CGFloat

    var body: some View {
        let bg = Color(.systemBackground)
        VStack(spacing: 0) {
            bg.frame(height: height)
            LinearGradient(colors: [bg, bg.opacity(0)], startPoint: .top, endPoint: .bottom).frame(height: fade)
            Spacer(minLength: 0)
        }
        .ignoresSafeArea()
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }
}

/// Progress, at the top right of Her's conversation, or in the system's bar where it stands on the side (inBar): the
/// work she sent out to her sub-agents (docs/her-team.md §15), marked orange while one waits for the owner, else blue
/// while one is at work.
private struct HerProgressButton: View {
    @Environment(AppModel.self) private var model
    let marks: (waiting: Int, running: Int)
    var inBar = false

    var body: some View {
        Group {
            if inBar {
                // The bar draws the button, as it does the menu button beside it.
                Button { model.path.append(.progress) } label: {
                    Image(systemName: "waveform.path.ecg")
                        .overlay(alignment: .topTrailing) {
                            if let dot { Circle().fill(dot).frame(width: 8, height: 8).offset(x: 5, y: -4) }
                        }
                }
            } else {
                Button { model.path.append(.progress) } label: {
                    Image(systemName: "waveform.path.ecg").font(.body.weight(.medium)).frame(width: 44, height: 44)
                        .overlay(alignment: .topTrailing) {
                            if let dot { Circle().fill(dot).frame(width: 8, height: 8).offset(x: -9, y: 11) }
                        }
                        .glassEffect(.regular.interactive(), in: .circle)
                        .contentShape(.circle)
                }
                .buttonStyle(.plain)
            }
        }
        .accessibilityLabel(marks.waiting > 0 ? Text("Progress, \(marks.waiting) waiting for you")
            : marks.running > 0 ? Text("Progress, \(marks.running) at work") : Text("Progress"))
        .accessibilityIdentifier("her-progress")
    }

    private var dot: Color? { marks.waiting > 0 ? .orange : marks.running > 0 ? .accentColor : nil }
}

/// The menu button, as root pages have it in their bar, on a page that draws its own top (Her's, a session's); beside
/// the expanded menu, the button that widens the page over it; none beside the menu's rail.
struct GlassMenuButton: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        if model.menuBeside {
            if model.menuInView { WidenPageButton(glass: true).buttonStyle(.plain) }
        } else {
            Button {
                model.drawerOpen = true
            } label: {
                Image(uiImage: sidebarMenuUIImage).frame(width: 44, height: 44)
                    .overlay(alignment: .topTrailing) {
                        if model.attentionCount > 0 {
                            Circle().fill(.orange).frame(width: 8, height: 8).offset(x: -6, y: 7)
                        }
                    }
                    .glassEffect(.regular.interactive(), in: .circle)
                    .contentShape(.circle)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(model.attentionCount > 0 ? Text("Menu, \(model.attentionCount) need you") : Text("Menu"))
            .accessibilityIdentifier("menu")
        }
    }
}

/// In place of the conversation while the environment has none to show: Her starting there, failing to, or the
/// machine away.
private struct HerStatus: View {
    @Environment(AppModel.self) private var model
    let machine: HerMachine
    let state: HerEnvState

    var body: some View {
        let name = machine.machineName
        switch state {
        case .offline(let seen):
            ContentUnavailableView {
                Label("\(name) is offline", systemImage: "wifi.slash")
            } description: {
                if let seen {
                    Text("Her’s conversation is kept on that machine; it shows here once the machine is back. Last online \(agoText(seen, now: model.now)).")
                } else {
                    Text("Her’s conversation is kept on that machine; it shows here once the machine is back.")
                }
            }
        case .failed(let error):
            ContentUnavailableView {
                Label("Her couldn’t start on \(name)", systemImage: "exclamationmark.triangle")
            } description: {
                Text(error).textSelection(.enabled)
            } actions: {
                HerWayOut()
            }
        case .starting:
            HerStarting(name: name)
        default:
            PageLoader(text: "Reading the conversation…", bare: true)
        }
    }
}

/// Her starting on a machine; past the while it usually takes, it says so, and what the owner can do meanwhile.
private struct HerStarting: View {
    let name: String
    @State private var long = false

    var body: some View {
        VStack(spacing: 0) {
            PageLoader(text: "Her is starting on \(name)…")
            if long {
                VStack(spacing: 16) {
                    Text("This is taking longer than usual. You can keep waiting, look at Her’s settings, or run her on another machine.")
                        .font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
                    HerWayOut()
                }
                .padding(.horizontal, 32)
                .transition(.opacity)
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("her-starting-long")
            }
        }
        .task {
            try? await Task.sleep(for: .seconds(15))
            withAnimation { long = true }
        }
    }
}

/// Where the owner can go while Her doesn't run where she was turned on: her settings (turning her off there), or
/// another machine to run her on.
private struct HerWayOut: View {
    @Environment(AppModel.self) private var model
    @State private var adding = false

    var body: some View {
        VStack(spacing: 10) {
            Button("Her’s Settings") { model.path.append(.herSettings) }
                .buttonStyle(.glass)
                .accessibilityIdentifier("her-status-settings")
            Button("Turn On Her on Another Machine…") { adding = true }
                .buttonStyle(.glass)
                .accessibilityIdentifier("her-status-another")
        }
        .sheet(isPresented: $adding) { HerAddSheet().environment(model) }
    }
}


extension View {
    func herAISharingAlert(_ chat: HerChat) -> some View {
        modifier(HerAISharingAlert(chat: chat))
    }
}

private struct HerAISharingAlert: ViewModifier {
    let chat: HerChat

    func body(content: Content) -> some View {
        content.alert("Share data with third-party AI?", isPresented: Binding(
            get: { chat.aiConsentPrompt != nil },
            set: { if !$0 { chat.aiConsentPrompt = nil } }
        ), presenting: chat.aiConsentPrompt) { consent in
            Button("Allow AI Sharing") { consent.allow() }
            Button("Don’t Allow", role: .cancel) {}
        } message: { consent in
            if let provider = consent.provider, let model = consent.model {
                Text("Provider: \(provider)\nModel: \(model)\n\nData: messages, chat history, images, attachment contents, memory, and tool results, which may include data from connected services.\n\nPurpose: generate replies and perform Her’s tasks, including scheduled tasks on your computer.\n\nNote: Her sends data through your computer to the AI model service configured there, including any custom provider or gateway.")
            } else {
                Text("Data: messages, chat history, images, attachment contents, memory, and tool results, which may include data from connected services.\n\nPurpose: generate replies and perform Her’s tasks, including scheduled tasks on your computer.\n\nNote: Her sends data through your computer to the AI model service configured there, including any custom provider or gateway.")
            }
        }
    }
}


/// Her met for the first time, right after the first run (docs/cold-start-iphone.md): two thin
/// rings and a soft pink and blue light behind her, once, gone in about three seconds.
private struct HerArrival: View {
    @Environment(AppModel.self) private var model
    @Environment(\.accessibilityReduceMotion) private var still
    @State private var glow = false

    var body: some View {
        if model.arrived {
            ZStack {
                ForEach(0 ..< 2, id: \.self) { i in
                    Circle()
                        .fill(RadialGradient(colors: [(i == 0 ? Color(red: 0.7, green: 0.74, blue: 0.95) : Color(red: 1, green: 0.64, blue: 0.75)).opacity(0.55), .clear],
                                             center: .center, startRadius: 0, endRadius: 90))
                        .frame(width: 180, height: 180)
                        .offset(x: i == 0 ? -26 : 26, y: 6)
                }
                .opacity(glow && !still ? 1 : 0)
                Ripple(color: Color(red: 0.8, green: 0.83, blue: 0.98), delay: 0.4)
            }
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            .task {
                withAnimation(.easeOut(duration: 1.2)) { glow = true }
                try? await Task.sleep(for: .seconds(1.8))
                withAnimation(.easeOut(duration: 1.2)) { glow = false }
                try? await Task.sleep(for: .seconds(1.2))
                model.arrived = false
            }
        }
    }
}
