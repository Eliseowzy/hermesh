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

/// One environment's Her: the menu button, her mark large in the middle with the capsule over its lower edge, and
/// the conversation scrolling under them, fading as it reaches them. The capsule says what goes on in this
/// conversation (docs/her-team.md §17); her mark opens her page (docs/her-panel-demo.html), where her work, her
/// abilities, her settings and the machine she runs on are, or closes ⌄'s list while it shows. The header keeps its
/// size and position while the keyboard opens.
private struct HerPage: View {
    @Environment(AppModel.self) private var model
    @Environment(\.scenePhase) private var phase
    @Environment(\.accessibilityReduceMotion) private var still
    /// With the bars on the side, the menu button is in the system's bar, as on every page; the top is still hers.
    @Environment(\.barsOnTheSide) private var sideBars
    @Environment(\.menuCoversPage) private var menuCoversPage
    let machine: HerMachine
    /// The capsule's list of this conversation's tasks shows.
    @State private var team = false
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
        .background(Color(.systemBackground))
        // Scrolled up, the conversation fades out in a short band at the bar's lower edge and is gone under her mark,
        // the buttons and the clock: no blurred message reads behind them, and no line where a blur would stop.
        // Drawn as a top overlay rather than `.mask` so the conversation stays out of an offscreen mask group and keeps
        // native `safeAreaBar` bottom scroll-edge blur and Liquid Glass backdrop sampling under `HerComposer`.
        .scrollEdgeEffectHidden(true, for: .top)
        .overlay(alignment: .top) {
            HerTopFade(height: max(statusBar + barHeight - fade, statusBar), fade: fade)
        }
        // Over the conversation and its composer, under the capsule, not dimming them: the list grows from the capsule.
        .overlay(alignment: .top) {
            if team { HerTaskListOverlay(chat: chat) { showTeam(false) } }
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
            .containerCornerOffset(.leading, sizeToFit: true) // clear of an iPad window's controls
            VStack(spacing: -16) {
                avatar(chat, size: 72).zIndex(1)
                HerCapsule(chat: chat, machine: machine, name: chat.bot?.name ?? "Her", listing: Binding(get: { team }, set: { showTeam($0) }))
            }
        }
        // The tag's words grow with the text size, up to what the top has room for.
        .dynamicTypeSize(...DynamicTypeSize.xxLarge)
        .padding(.horizontal, 16).padding(.bottom, 4)
        .keyboardAwayOnTap()
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { barHeight = $0 }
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
        .accessibilityHint(team ? Text("Closes the task list") : Text("Opens Her’s page"))
        .accessibilityIdentifier("her-avatar")
    }

    private func showTeam(_ on: Bool) {
        if on { hideKeyboard() }
        withAnimation(still ? .easeOut(duration: 0.15) : .snappy(duration: 0.36, extraBounce: 0.08)) { team = on }
    }

    /// ⋯: the environment's Remote Desktop and console, Her's settings. The environments are her page's
    /// (docs/her-team.md §17).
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
            Button("Her’s Settings", systemImage: "gearshape") {
                model.path.append(.herSettings)
            }
            .accessibilityIdentifier("her-more-settings")
        }
    }
}

/// Over Her's box while she runs on more than one machine (docs/her-team.md §17), as a new session's box shows its
/// branch: the machine shown ("· Offline" while it is), opening the environments (each with whether it is online and
/// what is unread there, the one shown checked, then Add Environment); beside it another one with something unread,
/// the most first, which goes there.
struct HerEnvPlace: View {
    @Environment(AppModel.self) private var model
    @Environment(\.accessibilityReduceMotion) private var still
    let machine: HerMachine
    var dimmed = false
    @State private var picking = false
    @State private var adding = false

    var body: some View {
        let envs = herEnvironments(model.machines)
        let curLit = model.environmentState(machine).isLit
        let quiet = dimmed && !picking
        if envs.count > 1 {
            HStack(spacing: 6) {
                Button { picking = true } label: {
                    HStack(spacing: 6) {
                        EnvironmentBadge(machine: machine, size: .sm, tiled: false)
                        Text(machine.machineName)
                            .foregroundStyle(curLit ? .primary : .secondary)
                            .lineLimit(1)
                            .truncationMode(.middle)
                        Image(systemName: "chevron.down").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary)
                    }
                    .font(.footnote.weight(.medium))
                    .padding(.horizontal, 10).frame(height: 32)
                    // Solid at the end; faded once scrolled up so the conversation reads beneath it undisturbed.
                    .background(Color(.secondarySystemBackground), in: Capsule())
                }
                .buttonStyle(HerEnvPillStyle(quiet: quiet))
                .accessibilityLabel(Text(verbatim: machine.machineName))
                .accessibilityHint(Text("Shows Her’s environments"))
                .accessibilityIdentifier("her-env")
                .popover(isPresented: $picking, arrowEdge: .bottom) {
                    VStack(alignment: .leading, spacing: 0) {
                        ForEach(envs, id: \.machineID) { e in
                            EnvironmentPopoverRow(
                                machine: e,
                                selected: e.machineID == machine.machineID,
                                unread: Int(e.her.unread),
                                identifier: "her-env-\(e.machineName)"
                            ) {
                                picking = false
                                go(e.machineID)
                            }
                        }
                        Divider().padding(.vertical, 4)
                        Button {
                            picking = false
                            adding = true
                        } label: {
                            HStack(spacing: 10) {
                                Image(systemName: "plus").font(.footnote.weight(.semibold)).frame(width: 14)
                                Text("Add Environment…").font(.subheadline)
                                Spacer(minLength: 0)
                            }
                            .padding(.horizontal, 14)
                            .frame(minHeight: 40)
                            .contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("her-env-add")
                    }
                    .padding(.vertical, 6)
                    .frame(minWidth: 236)
                    .presentationCompactAdaptation(.popover)
                }
                if let e = herUnreadElsewhere(model.machines, excluding: machine.machineID).first {
                    Button { go(e.machineID) } label: {
                        HStack(spacing: 6) {
                            EnvironmentBadge(machine: e, size: .sm, tiled: false)
                            Text("\(Int(e.her.unread)) unread on \(e.machineName)").lineLimit(1)
                        }
                        .font(.footnote).foregroundStyle(.secondary)
                        .padding(.horizontal, 10).frame(height: 30)
                        .background(Color(.secondarySystemBackground), in: Capsule())
                    }
                    .buttonStyle(HerEnvPillStyle(quiet: quiet))
                    .accessibilityIdentifier("her-elsewhere")
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 18)
            .padding(.bottom, 8)
            .sheet(isPresented: $adding) { HerAddSheet().environment(model) }
        }
    }

    private func go(_ id: String) {
        guard id != machine.machineID else { return }
        withAnimation(still ? nil : .snappy(duration: 0.3)) { model.her.machine = id }
    }
}

/// Press feedback without SwiftUI's default label-opacity flash, plus single-layer scroll fade when quiet.
private struct HerEnvPillStyle: ButtonStyle {
    @Environment(\.accessibilityReduceMotion) private var still
    var quiet = false

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .overlay {
                Capsule().fill(Color.primary.opacity(configuration.isPressed ? 0.08 : 0))
            }
            .compositingGroup()
            .opacity(quiet ? 0.24 : 1)
            .scaleEffect(configuration.isPressed && !still ? 0.96 : 1)
            .animation(still ? nil : .easeOut(duration: 0.12), value: configuration.isPressed)
            .animation(still ? nil : .easeOut(duration: 0.2), value: quiet)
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
/// Her's chat on that conversation, under the same Her header as her main page (her large animated mark, the capsule
/// saying what goes on in this conversation, and Progress on the right), plus ⋯ for this conversation's actions and
/// Her's settings.
struct HerConversationPage: View {
    @Environment(AppModel.self) private var model
    @Environment(\.accessibilityReduceMotion) private var still
    @Environment(\.barsOnTheSide) private var sideBars
    @Environment(\.menuCoversPage) private var menuCoversPage
    let sessionID: String
    var isRoot = true
    /// The capsule's list of this conversation's tasks shows.
    @State private var team = false
    @State private var statusBar: CGFloat = 0
    @State private var barHeight: CGFloat = 0
    @State private var renaming = false
    @State private var archiving = false
    @State private var deleting = false
    @State private var offlinePrompt: (text: String, sent: Date?, attachments: [Hermesh_Session_V1_AttachmentRef])?

    private let fade: CGFloat = 20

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
        .overlay(alignment: .top) {
            if team { HerTaskListOverlay(chat: chat) { showTeam(false) } }
        }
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
                .containerCornerOffset(.leading, sizeToFit: true) // clear of an iPad window's controls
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
            .containerCornerOffset(.leading, sizeToFit: true) // clear of an iPad window's controls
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
                .accessibilityHint(team ? Text("Closes the task list") : Text("Opens Her’s page"))
                .accessibilityIdentifier("her-avatar")
                .zIndex(1)

                HerCapsule(chat: chat, machine: machine, name: chat.bot?.name ?? "Her", listing: Binding(get: { team }, set: { showTeam($0) }))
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
        // The order of every session menu: what moves it on; pin, rename, archive; delete. Then Her's own.
        ContinueOnItems(session: session)
        if machine.canShowRemoteDesktopInMenu {
            Button("Remote Desktop", systemImage: "display") {
                model.openRemoteDesktop(machine)
            }
            .accessibilityIdentifier("session-remote-desktop")
        }
        if machine.canShowRemoteDesktopInMenu || ContinueOnItems.shown(session, model) {
            Divider()
        }
        SessionActions(session: session, continueOn: false, renaming: $renaming, archiving: $archiving, deleting: $deleting)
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
            .readingColumn(ReadingWidth.column)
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

/// The menu button, as root pages have it in their bar, on a page that draws its own top (Her's, a session's) while
/// the menu is not beside the page.
struct GlassMenuButton: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        if !model.menuBeside {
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
