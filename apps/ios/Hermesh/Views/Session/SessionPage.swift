import HermeshHer
import HermeshKit
import HermeshProto
import HermeshSessions
import PhotosUI
import SwiftUI
import UniformTypeIdentifiers

// Unified session page on iPhone: a new session where the owner picks the machine,
// project, model, reasoning effort, and permission mode; and any session under way
// (started by Owner, Her, External Grant, or CLI) over the same interactive composer.

/// What a new session used last, and what each machine had when last read, kept on this iPhone.
enum SessionChoices {
    private static let store = SessionChoiceStore()

    static var lastMachine: String? { store.lastMachine }
    static var projectMachines: [String: String] { store.projectMachines }
    static var effort: String? { store.effort }
    static func projectMachine(_ project: String) -> String? { store.projectMachine(project) }
    static func mine(_ machine: String) -> SessionChoiceStore.Mine? { store.mine(machine) }
    static func rememberTarget(machine: String, project: String) { store.rememberTarget(machine: machine, project: project) }
    static func selection(machine: String, project: String = "") -> Hermesh_Session_V1_ModelSelection? {
        store.selection(machine: machine, project: project)
    }
    static func lastSelection(_ machine: String) -> Hermesh_Session_V1_ModelSelection? {
        store.lastSelection(machine)
    }
    static func rememberSelection(machine: String, project: String, selection: Hermesh_Session_V1_ModelSelection, effort: String? = nil) {
        store.rememberSelection(machine: machine, project: project, selection: selection, effort: effort)
    }
    static func rememberEffort(_ effort: String) { store.rememberEffort(effort) }

    static func lastHerSelection(_ machine: String) -> Hermesh_Session_V1_ModelSelection? {
        store.lastHerSelection(machine)
    }
    static func rememberHer(machine: String, selection: Hermesh_Session_V1_ModelSelection) {
        store.rememberHer(machine: machine, selection: selection)
    }
    static func forgetHer(machine: String) {
        store.forgetHer(machine: machine)
    }

    static func worktree(machine: String, project: String) -> Bool? {
        store.worktree(machine: machine, project: project)
    }
    static func rememberWorktree(machine: String, project: String, worktree: Bool) {
        store.rememberWorktree(machine: machine, project: project, worktree: worktree)
    }
    static func forgetWorktree(machine: String, project: String) {
        store.forgetWorktree(machine: machine, project: project)
    }

    static func branch(machine: String, project: String) -> SessionChoiceStore.ProjectBranch {
        store.branch(machine: machine, project: project)
    }
    static func rememberBranch(machine: String, project: String, base: String? = nil, fromRemote: Bool? = nil) {
        store.rememberBranch(machine: machine, project: project, base: base, fromRemote: fromRemote)
    }
    static func clearBranchBase(machine: String, project: String) {
        store.clearBranchBase(machine: machine, project: project)
    }

    static func pendingCheckoutBranch(machine: String, project: String) -> String {
        store.pendingCheckoutBranch(machine: machine, project: project)
    }
    static func setPendingCheckoutBranch(machine: String, project: String, branch: String) {
        store.setPendingCheckoutBranch(machine: machine, project: project, branch: branch)
    }
    static func clearPendingCheckoutBranch(machine: String, project: String) {
        store.clearPendingCheckoutBranch(machine: machine, project: project)
    }

    static func mode(machine: String, project: String = "") -> Hermesh_Identity_V1_RuntimeMode? {
        store.mode(machine: machine, project: project)
    }
    static func rememberMode(machine: String, project: String, mode: Hermesh_Identity_V1_RuntimeMode, updateTarget: Bool = true) {
        store.rememberMode(machine: machine, project: project, mode: mode, updateTarget: updateTarget)
    }
    static func forgetProjectChoices(machine: String, project: String) {
        store.forgetProjectChoices(machine: machine, project: project)
    }

    static func remember(
        machine: String,
        project: String,
        selection: Hermesh_Session_V1_ModelSelection,
        mode: Hermesh_Identity_V1_RuntimeMode,
        worktree: Bool? = nil,
        base: String? = nil,
        fromRemote: Bool? = nil,
        effort: String? = nil
    ) {
        store.remember(
            machine: machine,
            project: project,
            selection: selection,
            mode: mode,
            worktree: worktree,
            base: base,
            fromRemote: fromRemote,
            effort: effort
        )
    }

    static func keepProjects(_ projects: [Project], machines: [Machine]) {
        store.keepProjects(projects, machines: machines)
    }
    static func lastProjects(_ machine: String) -> [Project] {
        store.lastProjects(machine)
    }
    static func keepProviders(_ machine: String, _ res: Hermesh_Session_V1_ListProvidersResponse) {
        store.keepProviders(machine, res)
    }
    static func lastProviders(_ machine: String) -> Hermesh_Session_V1_ListProvidersResponse? {
        store.lastProviders(machine)
    }
}

struct SessionPage: View {
    @Environment(AppModel.self) private var model
    @Environment(\.locale) private var locale
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.barsOnTheSide) private var sideBars
    @Environment(\.screenWidth) private var screenWidth
    /// The session shown; empty on a new one.
    let sessionID: String
    let isRoot: Bool
    private let askedTarget: SectionNewTarget

    @State private var machineID = ""
    @State private var projectID = scratchProject
    @State private var place = SessionPlace()
    @State private var worktreeTurns: Double = 0
    @State private var branches: SessionBranches?
    @State private var pickingBranch = false
    /// A project group's new session: the repositories it works in (docs/project-groups.md §3.3), and the branches
    /// they have to start from (§3.4).
    @State private var groupRepos: [String] = []
    @State private var groupBranchList: [GroupBranch]?
    @State private var selection = Hermesh_Session_V1_ModelSelection()
    @State private var mode: Hermesh_Identity_V1_RuntimeMode = .auto
    @State private var plan = false
    @State private var providers: [Hermesh_Session_V1_ProviderInstance] = []
    @State private var providersStale = false
    @State private var providersMachineID = ""
    @State private var ceiling: Hermesh_Identity_V1_RuntimeMode = .unspecified
    @State private var composerState = SessionComposerState()
    @State private var renderCache = SessionRenderCache()
    @State private var rowActions = SessionRowActions()
    @State private var sending = false
    @State private var attached: [Attached] = []
    /// What the next message quotes or marks (docs/message-select-reply.md), and the mark whose sheet is open.
    @State private var quotes: [QuoteDraft] = []
    @State private var marking: QuoteDraft?
    /// What the page's messages may do with words selected in them, for its rows (SessionQuoting).
    @State private var quoting = SessionQuoting()
    @State private var loadedDraftKey: String?
    /// A picture in the box, large (the session's Lightbox).
    @State private var boxLightbox: SessionLightboxPresentation?
    @State private var uploading = 0
    @State private var attaching = false
    @State private var pickingPhotos = false
    @State private var pickingFiles = false
    @State private var photos: [PhotosPickerItem] = []
    @State private var projection: Hermesh_Session_V1_SessionProjection?
    /// Newer disjoint tail snapshot held while the owner is scrolled up reading earlier history, applied once back at the end.
    @State private var deferredTailProjection: Hermesh_Session_V1_SessionProjection?
    /// Scrolled-up offset captured on leaving foreground so iOS background snapshotting/re-layout cannot drift the reading spot.
    @State private var backgroundScrollAnchor: (firstStepID: UInt64?, offsetY: CGFloat)?
    @State private var initialized = false
    @State private var following = false
    @State private var pickingModel = false
    @State private var pickingContinuation = false
    @State private var atEnd = true
    @State private var spoken = 0
    @State private var position = ScrollPosition(edge: .bottom)
    @State private var scrollBox = ConversationScrollBox()
    /// Starting index of the eager tail window in `steps`; `nil` follows the tail until initial load settles or the user scrolls up.
    @State private var windowStart: Int?
    @State private var loadingEarlierItems = false
    @State private var earlierBlockedOffline = false
    private static let pageItemLimit: UInt32 = 80
    /// The least time between two changes of the page made by the session's events (see followSession).
    private static let streamPace: Duration = .milliseconds(80)
    private static let initialStepWindow = 24
    private static let earlierStepChunk = 24
    @State private var renaming = false
    @State private var archiving = false
    /// Whose session this is while another owner shares it with this one, and the same once they stopped sharing
    /// it (docs/collaboration.md §3.2).
    @State private var sharer: String?
    @State private var sharerGone: String?
    @State private var deleting = false
    @State private var showingBackgroundTasks = false
    @State private var showingSide = false
    @State private var bgPanelState = BackgroundTasksPanelState()
    @State private var rewindTarget: RewindSheetTarget?
    @State private var askHeight: CGFloat = 0
    @State private var askSpace: CGFloat = 0
    /// Messages to a session go out one after another, in the order sent.
    @State private var lastSend: Task<Void, Never>?
    /// Queued run IDs with an in-flight ManageQueue action.
    @State private var managingRuns: Set<String> = []
    /// A collaborator's waiting message, back in the composer to be changed (docs/collaboration-collaborator.md §3.3),
    /// and the one being sent, declined or changed now.
    @State private var editingProposal: MessageProposal?
    @State private var proposalBusy = ""
    @State private var batchManagingQueue = false
    /// A new session's first message, from Send until its machine answers.
    @State private var starting: Starting?
    /// First-use third-party AI data-sharing disclosure when starting a Her conversation before accepting on Her's page.
    @State private var aiConsentPrompt: HerAIConsentPrompt?
    /// Moves when the owner switches between Agent and Her on a new session, animating the prompt in.
    @State private var rise = false
    /// Continuous visual position between Agent (0) and Her (1), driven directly by horizontal swipe and spring release.
    @State private var roleProgress: CGFloat = 0
    @State private var isDraggingRole = false
    @State private var roleDragStart: CGFloat = 0
    @State private var roleDragLastHaptic: NewSessionWho = .agent
    @State private var roleDragEndedAt: CFTimeInterval = 0
    @State private var roleSwipeFrame: CGRect = .zero
    @State private var roleHaptic = UISelectionFeedbackGenerator()
    @State private var savedAgentMachineID = ""
    @State private var savedAgentProjectID = ""
    @State private var userPickedWho = false
    @State private var userPickedHerMode = false
    @State private var herModeTask: Task<Void, Never>?
    @State private var pendingAgentID = ""
    /// First-time Scheme B tip introducing Her switching on New Session.
    @State private var herTipVisible = false
    @State private var herTipShownThisVisit = false
    @State private var herTipHeight: CGFloat = 0
    @Environment(\.accessibilityReduceMotion) private var still
    /// True once the wide trailing panel has settled open, so the conversation lays out once at rest rather than across every spring frame.
    @State private var trailingSettled = false
    @State private var questionTyping = false
    @State private var queueTyping = false
    @State private var retryingTurn = false
    @State private var boxOpen = false
    @State private var boxFocused = false
    @State private var composerBarHeight: CGFloat = 36
    @ScaledMetric(relativeTo: .body) private var composerLineHeight: CGFloat = 20.5
    @State private var focused = false

    init(target: SectionNewTarget = SectionNewTarget()) {
        sessionID = ""
        isRoot = true
        askedTarget = target
    }

    init(sessionID: String, isRoot: Bool = true) {
        self.sessionID = sessionID
        self.isRoot = isRoot
        askedTarget = SectionNewTarget()
    }

    private var isNew: Bool { sessionID.isEmpty }
    private var draft: String {
        get { composerState.text }
        nonmutating set { composerState.text = newValue }
    }
    private var draftBinding: Binding<String> {
        Binding(get: { composerState.text }, set: { composerState.text = $0 })
    }
    private var draftKey: String {
        if !isNew { return ComposerDraftStore.key(sessionID: sessionID) }
        if let starting { return "starting:\(starting.request.commandID)" }
        return ComposerDraftStore.newSessionKey
    }
    private var herEnvs: [HerMachine] { herEnvironments(model.machines) }
    private var herAt: HerMachine? { herPick(herEnvs, remembered: model.her.machine) }
    private var who: NewSessionWho { isNew && selection.instanceID == herAgent && herAt != nil ? .her : .agent }
    private var agentPresence: AgentPresence {
        let preview = agentPreviewTarget
        let previewMachine = model.machines.first { $0.machineID == preview.machineID }
        return agentPresenceOf(
            providers: providers,
            providersKnown: !preview.machineID.isEmpty && providersMachineID == preview.machineID,
            machineAgents: previewMachine?.status.agents ?? [],
            activeProviderID: who == .agent ? selection.instanceID : nil
        )
    }
    private var bothEmpty: Bool {
        isNew && herAt == nil && agentPresence.known && agentPresence.ready.isEmpty && agentPresence.signedOut.isEmpty
    }
    private var agentEmpty: Bool {
        isNew && who == .agent && agentPresence.known && agentPresence.ready.isEmpty
    }
    private var signedOutAgentID: String? {
        agentEmpty ? agentPresence.signedOut.first : nil
    }
    private var newSessionMood: NewSessionMood {
        if bothEmpty { return .empty }
        if who == .her && herAt != nil { return .her }
        if agentEmpty { return signedOutAgentID != nil ? .signedOut : .empty }
        return .agent
    }
    private var listedSession: Session? { isNew ? nil : model.session(sessionID) }
    /// Whose session this is, while another owner shares it with this one.
    private var sharerNow: String? { isNew ? nil : model.sharedSession(sessionID).map { personName($0.sharer) } }

    private var canKeepConversation: Bool {
        guard !isNew, sharerGone == nil else { return false }
        return model.sessions.contains { $0.sessionID == sessionID } || model.sharing.sharedWithMe.contains { $0.sessionID == sessionID }
    }

    private func sharerChanged(_ was: String?, _ now: String?) {
        bgPanelState.canStop = now == nil
        if let now {
            sharer = now
        } else if was != nil, model.droppingShare != sessionID {
            // Its owner stopped sharing it while it was open; leaving it here is no news (SharedGoneView).
            projection = nil
            deferredTailProjection = nil
            backgroundScrollAnchor = nil
            model.conversations.forget(sessionID)
            model.drafts.forget(sessionID: sessionID)
            model.sessionFiles.forget(sessionID)
            sharerGone = was
        }
    }
    private var activeProjection: Hermesh_Session_V1_SessionProjection? {
        if let p = projection, p.session.sessionID == sessionID { return p }
        guard !isNew else { return nil }
        return model.conversations.peek(sessionID)
    }
    private var currentSession: Session? {
        if !isNew, let p = activeProjection {
            var best = p.session
            if let deferred = deferredTailProjection, deferred.session.sessionID == sessionID,
               deferred.session.progress.lastEventSeq > best.progress.lastEventSeq ||
               (deferred.session.progress.lastEventSeq == best.progress.lastEventSeq && deferred.session.updatedDate > best.updatedDate) {
                best = deferred.session
            }
            if let listed = listedSession,
               listed.progress.lastEventSeq > best.progress.lastEventSeq ||
               (listed.progress.lastEventSeq == best.progress.lastEventSeq && listed.updatedDate > best.updatedDate) {
                return listed
            }
            return best
        }
        return listedSession
    }
    private var failedRun: Hermesh_Session_V1_Run? {
        guard sessionFailure(currentSession) != nil else { return nil }
        return activeProjection?.runs.last { $0.status != .queued && $0.status != .rolledBack && ($0.status == .failed || !$0.errorMessage.isEmpty) }
            ?? activeProjection?.runs.last { $0.status != .queued && $0.status != .rolledBack }
    }

    private var quotaRun: Hermesh_Session_V1_Run? {
        guard let failure = sessionFailure(currentSession), failure.kind == .quota else { return nil }
        return activeProjection?.runs.last { $0.failure.kind == .quota && $0.failure.message == failure.message }
    }

    private var failedSelection: Hermesh_Session_V1_ModelSelection {
        let raw = (quotaRun ?? failedRun)?.modelSelection ?? currentSession?.modelSelection ?? Hermesh_Session_V1_ModelSelection()
        let instID = !raw.instanceID.isEmpty ? raw.instanceID : (currentSession?.agent ?? "")
        if !raw.instanceID.isEmpty && !raw.model.isEmpty { return raw }
        let inst = providers.first { $0.instanceID == instID }
        let slug = !raw.model.isEmpty ? raw.model : (inst?.models.first(where: \.isDefault)?.slug ?? inst?.models.first?.slug ?? "")
        var resolved = raw
        resolved.instanceID = instID
        resolved.model = slug
        return resolved
    }

    private var canRecoverHere: Bool {
        guard sessionFailure(currentSession) != nil, !isNew, online, reachable,
              let status = currentSession?.status, status == .idle || status == .crashed,
              queuedRuns(of: activeProjection).isEmpty else { return false }
        return true
    }

    private var canRetryFailure: Bool {
        guard canRecoverHere, let failure = sessionFailure(currentSession) else { return false }
        let failedSel = failedSelection
        let changed = !failedSel.instanceID.isEmpty && !selection.instanceID.isEmpty && selection != failedSel
        let nonRetryableSame: Set<FailureKind> = [.quota, .modelUnavailable, .invalidRequest, .refused]
        if !nonRetryableSame.contains(failure.kind) { return true }
        return changed && (failure.kind != .quota || selection.instanceID != failedSel.instanceID)
    }

    private var recoveryProviders: [Hermesh_Session_V1_ProviderInstance] {
        guard canRecoverHere, let failure = sessionFailure(currentSession), !providersStale, providersMachineID == effectiveMachineID else { return [] }
        let failedSel = failedSelection
        guard !failedSel.instanceID.isEmpty else { return [] }
        let agents = findProject(machine: effectiveMachineID, project: effectiveProjectID)?.agents ?? []
        let configuredAgents = providersForRole(providers, forHer: false).filter {
            !$0.models.isEmpty && providerUnusable($0, projectAgents: agents) == nil
        }
        if failure.kind == .quota {
            guard quotaRun != nil, configuredAgents.count > 1 else { return [] }
            return configuredAgents.filter { $0.instanceID != failedSel.instanceID }
        }
        let modelSwitchKinds: Set<FailureKind> = [.network, .rateLimit, .providerError, .timeout, .stalled, .modelUnavailable, .contextOverflow]
        guard modelSwitchKinds.contains(failure.kind) else { return [] }
        return configuredAgents.compactMap { p in
            guard p.instanceID == failedSel.instanceID else { return p }
            var copy = p
            copy.models = p.models.filter { $0.slug != failedSel.model }
            return copy.models.isEmpty ? nil : copy
        }
    }

    private var activeBgTasks: [Hermesh_Session_V1_BackgroundTask] { activeBackgroundTasks(of: activeProjection) }
    private var allBgTasks: [Hermesh_Session_V1_BackgroundTask] { backgroundTasks(of: activeProjection) }
    private var effectiveMachineID: String { isNew ? machineID : (currentSession?.machineID ?? machineID) }
    private var effectiveProjectID: String { isNew ? projectID : (currentSession?.projectID ?? projectID) }
    private var machine: Machine? { model.machines.first { $0.machineID == effectiveMachineID } }
    private var online: Bool { machine.map { $0.online || $0.local } ?? true }
    private var running: Bool {
        switch currentSession?.status ?? .idle {
        case .preparing, .running: true
        case .waitingInput: !(currentSession?.activeRunID.isEmpty ?? true)
        default: false
        }
    }

    private func projects(on id: String) -> (list: [Project], stale: Bool) {
        let live = model.projects.filter { $0.machineID == id }
        guard let m = model.machines.first(where: { $0.machineID == id }), !m.online, !m.local else { return (live, false) }
        let list = live.isEmpty ? SessionChoices.lastProjects(id) : live
        return (list, !list.isEmpty)
    }

    private var displaySession: Session? {
        guard var s = currentSession else { return nil }
        if !selection.instanceID.isEmpty || !selection.model.isEmpty {
            if let entry = modelEntry(providers, selection) {
                s.model = entry.shortName.isEmpty ? entry.name : entry.shortName
            } else if !selection.model.isEmpty {
                s.model = selection.model
            }
            if let r = reasoningOf(providers, selection) {
                s.effort = r.value
            }
        }
        if s.branch.isEmpty && s.hasWorkspaceStrategy {
            s.branch = s.workspaceStrategy.branch
        }
        if let f = sessionFailure(currentSession) { s.progress.lastFailure = f }
        return s
    }

    private func historyReady(_ s: Session) -> Bool {
        guard let p = activeProjection else { return false }
        guard initialized || model.conversations.peek(sessionID) != nil else { return false }
        if deferredTailProjection != nil { return true }
        let targetSeq = listedSession?.progress.lastEventSeq ?? s.progress.lastEventSeq
        if p.session.progress.lastEventSeq >= targetSeq { return true }
        return !p.items.isEmpty && !reachable
    }

    var body: some View {
        Group {
            if let gone = sharerGone {
                SharedGoneView(name: gone) { model.leaveSession(sessionID) }
                    .sessionBar(nil, isRoot: isRoot, renaming: $renaming, archiving: $archiving, deleting: $deleting)
            } else if isNew, let starting {
                startingPage(starting)
            } else if isNew {
                newSession.navigationTitle(String(localized: "New Session")).rootToolbar(sync: false)
            } else if let s = displaySession, s.isHerConversation {
                HerConversationPage(sessionID: s.sessionID, isRoot: isRoot)
            } else if let s = displaySession {
                session(s)
                    .onChange(of: s.pendingQuestion?.questionID) { _, asked in if asked != nil { Haptic.asks.play() } }
                    .onChange(of: s.status) { was, now in
                        guard [.queued, .preparing, .running, .waitingInput].contains(was), now == .idle || now == .crashed,
                              let cur = currentSession else { return }
                        model.sessionFiles.model(s.sessionID, api: model.api).refreshLive()
                        if model.sharedSession(s.sessionID) == nil { model.inspectSessionsGit([s.sessionID], force: true) }
                        if cur.isFailed { Haptic.error.play() } else if !cur.progress.hasLastFailure { Haptic.success.play() }
                    }
            } else {
                PageLoader(text: "Reading the session…", bare: true).sessionBar(nil, isRoot: isRoot, renaming: $renaming, archiving: $archiving, deleting: $deleting)
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .onChange(of: sharerNow, initial: true, sharerChanged)
        .onAppear {
            loadDraftIfNeeded(for: draftKey)
            bgPanelState.onClose = closeBackgroundTasks
            bgPanelState.onStop = stopBackgroundTask
        }
        .onChange(of: draftKey) { _, key in loadDraftIfNeeded(for: key) }
        .onChange(of: allBgTasks, initial: true) { _, next in
            bgPanelState.tasks = next
            if next.isEmpty && showingBackgroundTasks { closeBackgroundTasks() }
        }
        .onChange(of: showingBackgroundTasks && !allBgTasks.isEmpty, initial: true) { _, visible in
            bgPanelState.isVisible = visible
            if !isNew {
                model.sessionFiles.model(sessionID, api: model.api).backgroundPanelOpen = visible
            }
        }
        .fullScreenCover(item: $boxLightbox) { SessionImageLightbox(presentation: $0) }
        .task(id: sessionID) { await start() }
        .onChange(of: model.machines.isEmpty) { _, empty in
            if !empty, isNew, machineID.isEmpty, starting == nil, !userPickedWho {
                Task { await start() }
            }
        }
        .task(id: "\(isNew)/\(who == .her)/\(effectiveMachineID)") {
            await syncHerModeIfNeeded()
        }
        // Keep following while not background-paused; quick app switches (< 15 s) stay live with zero reconnect.
        .task(id: "\(sessionID)/\(!model.isBackgroundPaused)") {
            if !isNew && !model.isBackgroundPaused { await followSession() }
        }
        .onChange(of: reachable) {
            if reachable { earlierBlockedOffline = false }
            if reachable && !following { wakeRetry() }
        }
        .task(id: "\(effectiveMachineID)/\(effectiveProjectID)/\(agentsStamp)") { await loadProviders() }
        .onChange(of: model.projects) {
            SessionChoices.keepProjects(model.projects, machines: model.machines)
            if isNew, let pr = model.projects.first(where: { $0.machineID == machineID && $0.projectID == projectID }) {
                let want = projectWorktree(pr, remembered: SessionChoices.worktree(machine: machineID, project: projectID))
                if place.worktree != want { place.worktree = want }
            }
        }
        .onChange(of: model.addedProject) {
            guard let added = model.addedProject, added.machineID == machineID else { return }
            userPickedWho = true
            pendingAgentID = ""
            if !model.isDemo {
                NewSessionWho.remember(.agent, persistent: true)
                SessionChoices.rememberTarget(machine: machineID, project: added.projectID)
            }
            projectID = added.projectID
            place = SessionPlace(worktree: added.worktree)
            mode = SessionChoices.mode(machine: machineID, project: added.projectID) ?? .auto
            let knownProviders = (machineID == providersMachineID && !providers.isEmpty) ? providers : (SessionChoices.lastProviders(machineID)?.providers ?? [])
            if let next = agentSelection(providers: knownProviders, machineID: machineID, projectID: added.projectID) {
                selection = next
            }
            model.addedProject = nil
        }
        .onDisappear {
            if !isNew {
                model.sessionFiles.model(sessionID, api: model.api).backgroundPanelOpen = false
                if canKeepConversation, let p = deferredTailProjection ?? projection, p.session.sessionID == sessionID { model.conversations.keep(sessionID, p) }
            }
        }
        .onChange(of: scenePhase) { _, phase in
            switch phase {
            case .inactive, .background:
                if !isNew, !atEnd, backgroundScrollAnchor == nil,
                   let sv = scrollBox.view, sv.contentSize.height > 0 {
                    backgroundScrollAnchor = (firstStepID: currentFirstVisibleStepID(), offsetY: sv.contentOffset.y)
                }
                if phase == .background, canKeepConversation, let p = deferredTailProjection ?? projection, p.session.sessionID == sessionID {
                    model.conversations.keep(sessionID, p)
                }
            case .active:
                restoreBackgroundScrollAnchorIfNeeded()
            @unknown default:
                break
            }
        }
        .sheet(isPresented: $pickingModel, onDismiss: { pickingContinuation = false }) {
            ModelSheet(providers: pickingContinuation ? recoveryProviders : providersForRole(providers, forHer: who == .her),
                       selection: Binding(
                get: { pickingContinuation ? failedSelection : selection },
                set: { next in
                    if pickingContinuation {
                        continueFailedTurn(with: next)
                        return
                    }
                    if isNew { pendingAgentID = next.instanceID != herAgent ? next.instanceID : "" }
                    let wasHer = selection.instanceID == herAgent
                    selection = next
                    if isNew, next.instanceID == herAgent {
                        userPickedWho = true
                        NewSessionWho.remember(.her, persistent: !model.isDemo)
                        HerSwitchHintStore.markSeen(persistent: !model.isDemo)
                        herTipVisible = false
                        if !wasHer {
                            userPickedHerMode = false
                            mode = herInitialMode(machineID: effectiveMachineID, providers: providers)
                        }
                        if !effectiveMachineID.isEmpty, !model.isDemo {
                            if let her = providers.first(where: { $0.instanceID == herAgent }), isDefaultHerSelection(her, next) {
                                SessionChoices.forgetHer(machine: effectiveMachineID)
                            } else {
                                SessionChoices.rememberHer(machine: effectiveMachineID, selection: next)
                            }
                        }
                    } else if isNew, !next.instanceID.isEmpty {
                        userPickedWho = true
                        NewSessionWho.remember(.agent, persistent: !model.isDemo)
                        if wasHer {
                            mode = SessionChoices.mode(machine: effectiveMachineID, project: effectiveProjectID) ?? .auto
                        }
                        if !effectiveMachineID.isEmpty, !model.isDemo {
                            SessionChoices.rememberSelection(machine: effectiveMachineID, project: effectiveProjectID, selection: next)
                        }
                    }
                    // In another owner's session the model goes with each message, not into the session (§3.3).
                    if !isNew && model.sharedSession(sessionID) == nil { update { $0.modelSelection = next } }
                }
            ), projection: isNew ? nil : activeProjection,
            hasActiveBackgroundTasks: !activeBgTasks.isEmpty, continuing: pickingContinuation,
            stale: providersStale, preferredEffort: isNew && who != .her ? SessionChoices.effort : nil,
            machineName: machine?.machineName ?? "",
            projectAgents: who == .her ? [] : projects(on: effectiveMachineID).list.first { $0.projectID == effectiveProjectID }?.agents ?? [],
            levelTitle: levelTitle,
            onExplicitEffort: { level in
                if isNew, who != .her, !model.isDemo {
                    SessionChoices.rememberEffort(level)
                }
            }) { changed in
                model.show(String(localized: "\(modelTitle) has no “\(levelTitle(changed.from))” level; thinking is now “\(levelTitle(changed.to))”"))
            }
        }
        .sheet(isPresented: $attaching) {
            AttachSheet(mode: clamped, ceiling: ceiling, modeTitle: modeTitle, modeHint: modeHint, onMode: setMode,
                        modeNote: model.sharedSession(sessionID).map { String(localized: "\(personName($0.sharer)) chooses the permission mode. Your messages run in this session’s mode.") }) { photos in add(photos: photos) }
        }
        .sheet(isPresented: $pickingBranch) {
            if let branches {
                BranchSheet(
                    place: Binding(get: { place }, set: { applyPlace($0) }),
                    branches: branches,
                    busySessionTitle: busyInPlace.map { $0.title.trimmingCharacters(in: .whitespacesAndNewlines) }
                )
                .task { await loadBranches(keepCurrent: true) }
            }
        }
        .sheet(isPresented: Binding(
            get: { showingBackgroundTasks && model.wide == nil && !allBgTasks.isEmpty },
            set: { next in
                // Only clear state when the user dismisses the sheet in narrow mode,
                // not when SwiftUI closes the sheet because the screen rotated to wide.
                if !next && model.wide == nil {
                    closeBackgroundTasks()
                } else if next {
                    showingBackgroundTasks = true
                }
            }
        )) {
            BackgroundTasksPanel(state: bgPanelState)
                .presentationDetents([.medium, .large])
                .presentationDragIndicator(.visible)
        }
        .sheet(isPresented: Binding(
            get: { showingSide && model.wide == nil },
            set: { if !$0 && model.wide == nil { showingSide = false } }
        )) {
            SideChatPanel(side: side, sheet: true)
                .presentationDetents([.fraction(0.82), .large])
                .presentationDragIndicator(.visible)
        }
        .onChange(of: sessionID) { showingSide = false }
        .onChange(of: sideShows, initial: true) { syncSide() }
        .sheet(item: $marking) { q in
            MarkSheet(quote: q, name: agentLabel) { note in keepMark(q, note: note) }
        }
        .onChange(of: sessionID) { quotes = [] }
        .onChange(of: quotingState, initial: true) { syncQuoting() }
        .sheet(item: $rewindTarget) { target in
            RewindSessionSheet(target: target) { mode, chosenText, chosenAtts in
                handleRewindCompleted(mode: mode, text: chosenText, attachments: chosenAtts)
            }
            .presentationDetents([.medium, .large])
            .presentationDragIndicator(.visible)
        }
        .alert("Share data with third-party AI?", isPresented: Binding(
            get: { aiConsentPrompt != nil },
            set: { if !$0 { aiConsentPrompt = nil } }
        ), presenting: aiConsentPrompt) { consent in
            Button("Allow AI Sharing") { consent.allow() }
            Button("Don’t Allow", role: .cancel) {}
        } message: { consent in
            if let provider = consent.provider, let model = consent.model {
                Text("Provider: \(provider)\nModel: \(model)\n\nData: messages, chat history, images, attachment contents, memory, and tool results, which may include data from connected services.\n\nPurpose: generate replies and perform Her’s tasks, including scheduled tasks on your computer.\n\nNote: Her sends data through your computer to the AI model service configured there, including any custom provider or gateway.")
            } else {
                Text("Data: messages, chat history, images, attachment contents, memory, and tool results, which may include data from connected services.\n\nPurpose: generate replies and perform Her’s tasks, including scheduled tasks on your computer.\n\nNote: Her sends data through your computer to the AI model service configured there, including any custom provider or gateway.")
            }
        }
        .onChange(of: model.path) { focused = false }
        .onChange(of: showingBackgroundTasks || deleting) { _, on in if on { focused = false; hideKeyboard() } }
        // A new session's project's branches, read from its folder (only the owner's devices can): again as the page
        // opens or the project changes, since a branch switched on the machine isn't sent here.
        .task(id: "\(machineID)/\(projectID)/\(isNew)") { await loadBranches() }
        .task(id: groupKey) {
            groupRepos = groupProject?.defaultMembers ?? []
            await loadGroupBranches()
        }
        .onChange(of: inPlaceSwitchLocked) { _, locked in
            guard isNew, locked, !place.on.isEmpty, place.on != branches?.current else { return }
            place.on = ""
            if !model.isDemo {
                SessionChoices.setPendingCheckoutBranch(machine: machineID, project: projectID, branch: "")
            }
        }
    }

    // MARK: A new session

    private var askFits: Bool {
        askSpace <= 0 || askHeight <= 0 || askSpace >= askHeight + 24
    }

    private var herTipOpen: Bool {
        herTipVisible && herAt != nil && who == .agent && !agentEmpty && starting == nil && !bothEmpty
    }

    /// Nudges the centered New Session prompt downward on compact screens (such as iPhone Duo's cover display)
    /// when the first-time Her tip needs more headroom above `NewSessionPresence` than half the spare vertical space.
    private var herTipOffsetY: CGFloat {
        guard herTipOpen, askSpace > 0, askHeight > 0 else { return 0 }
        let halfMargin = max(0, (askSpace - askHeight) / 2)
        let neededAbove = (herTipHeight > 0 ? herTipHeight : 136) + 12
        return min(max(0, neededAbove - halfMargin), max(0, halfMargin - 12))
    }

    private var newSession: some View {
        ScrollView {
            Color.clear
                .frame(maxWidth: .infinity)
                .containerRelativeFrame(.vertical) { h, _ in max(0, askSpace > 0 ? askSpace : h) }
                .overlay {
                    ask
                        .fixedSize(horizontal: false, vertical: true)
                        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { askHeight = $0 }
                        .offset(y: herTipOffsetY)
                        .animation(still ? .easeOut(duration: 0.18) : .spring(response: 0.34, dampingFraction: 0.82), value: herTipOffsetY)
                        .opacity(askFits ? 1 : 0)
                        .animation(.easeOut(duration: 0.18), value: askFits)
                        .allowsHitTesting(askFits)
                        .accessibilityHidden(!askFits)
                }
                .clipped()
                .contentShape(Rectangle())
                .onTapGesture { focused = false }
                .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { roleSwipeFrame = $0 }
                .gesture(
                    RoleSwipeGesture(
                        enabled: herAt != nil && !bothEmpty && askFits,
                        canSwipeRight: who == .her,
                        rubberBandRightOnAgent: model.menuBeside,
                        activeWindowFrame: roleSwipeFrame,
                        onBegan: beginRoleDrag,
                        onChanged: updateRoleDrag,
                        onEnded: endRoleDrag
                    )
                )
        }
        .onScrollGeometryChange(for: CGFloat.self) { $0.containerSize.height } action: { _, h in
            askSpace = h
        }
        .onChange(of: who, initial: true) { _, next in
            guard !isDraggingRole else { return }
            let target: CGFloat = next == .her ? 1 : 0
            guard roleProgress != target else { return }
            if rise {
                withAnimation(still ? .easeOut(duration: 0.2) : .spring(response: 0.55, dampingFraction: 0.72)) {
                    roleProgress = target
                }
            } else {
                var t = Transaction()
                t.disablesAnimations = true
                withTransaction(t) { roleProgress = target }
            }
        }
        .onChange(of: agentPresence) { _, _ in
            autoSelectHerIfNeeded()
        }
        .task(id: herTipTriggerID) {
            await evaluateHerTip()
        }
        .scrollIndicators(.hidden)
        .scrollBounceBehavior(.always)
        .scrollDismissesKeyboard(.immediately)
        .keyboardAwayOnTap()
        .background {
            NewSessionAurora(progress: herAt != nil ? roleProgress : 0, mood: newSessionMood).ignoresSafeArea()
        }
        .scrollEdgeEffectStyle(.soft, for: .bottom)
        .safeAreaBar(edge: .bottom) {
            if !bothEmpty {
                VStack(spacing: 6) {
                    if who == .agent && !agentEmpty {
                        placeRow
                            .transition(.opacity.combined(with: .move(edge: .bottom)))
                    }
                    box
                }
                .animation(still ? .easeOut(duration: 0.2) : .smooth(duration: 0.26), value: who)
                .padding(.bottom, 4)
                .readingColumn(ReadingWidth.composer)
            }
        }
    }

    private var agentPreviewTarget: (machineID: String, projectID: String) {
        if who == .agent { return (machineID, projectID) }
        let preferredMachine = savedAgentMachineID.isEmpty ? SessionChoices.lastMachine : savedAgentMachineID
        let mid = pickAgentMachine(model.machines, lastMachineID: preferredMachine)?.machineID ?? ""
        let list = projects(on: mid).list
        let preferred = (!savedAgentProjectID.isEmpty && (savedAgentProjectID == scratchProject || list.contains { $0.projectID == savedAgentProjectID }))
            ? savedAgentProjectID
            : SessionChoices.mine(mid)?.projectID
        let pid = projectOnMachine(list, machineID: mid, current: "", lastUsed: preferred)
        return (mid, pid)
    }

    private func openAgentSetup() {
        focused = false
        let mid = effectiveMachineID
        if !mid.isEmpty {
            model.path.append(Route.providers(mid))
        } else {
            model.open(.machines)
        }
    }

    private func openAgentLogin(_ agentID: String) {
        focused = false
        let mid = effectiveMachineID
        if !mid.isEmpty {
            model.path.append(Route.machineAgent(mid, agentID))
        } else {
            model.open(.machines)
        }
    }

    private func openHerSetup() {
        focused = false
        model.open(.her)
    }

    private func machinePickerMenu(targetMachineID: String, isActive: Bool) -> some View {
        let targetMachine = model.machines.first { $0.machineID == targetMachineID }
        return VStack(spacing: 8) {
            if !model.machines.isEmpty {
                SessionMachinePickerPopover(
                    machines: model.machines,
                    targetMachine: targetMachine,
                    targetMachineID: targetMachineID,
                    isActive: isActive,
                    onPick: { pick(machine: $0) }
                )
            }
            ConnectionLine(machine: targetMachine, linkUp: reachable, centered: true)
                .frame(minHeight: 24)
        }
    }

    private var ask: some View {
        let preview = agentPreviewTarget
        let previewMachineName = model.machines.first { $0.machineID == preview.machineID }?.machineName ?? preview.machineID
        let agentPreviewEmpty = agentPresence.known && agentPresence.ready.isEmpty
        return VStack(spacing: 14) {
            if bothEmpty {
                BothEmptyNewSessionAsk(
                    onSetupAgent: openAgentSetup,
                    onEnableHer: openHerSetup
                ) {
                    machinePickerMenu(targetMachineID: machineID, isActive: true)
                }
            } else if herAt != nil {
                let tipOpen = herTipOpen
                let tipMuted = !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || isDraggingRole || roleProgress > 0.02
                NewSessionPresence(
                    who: who,
                    progress: roleProgress,
                    presence: agentPresence,
                    hasHer: true,
                    perkHer: tipOpen && !tipMuted,
                    onWho: tapWho
                )
                .overlay(alignment: .top) {
                    Color.clear
                        .frame(height: 0)
                        .overlay(alignment: .bottom) {
                            if tipOpen {
                                HerSwitchTipCard(
                                    muted: tipMuted,
                                    onTryHer: { tapWho(.her) },
                                    onDismiss: dismissHerTip
                                )
                                .fixedSize()
                                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { herTipHeight = $0 }
                                .padding(.bottom, 2)
                                .offset(x: 6)
                                .transition(still ? .opacity : .opacity.combined(with: .scale(scale: 0.92, anchor: UnitPoint(x: 0.78, y: 1))))
                            }
                        }
                }
                ZStack(alignment: .top) {
                    Group {
                        if agentPreviewEmpty {
                            AgentEmptyNewSessionAsk(
                                presence: agentPresence,
                                machineName: previewMachineName,
                                hasHer: true,
                                isActive: who == .agent,
                                onSetupAgent: openAgentSetup,
                                onLoginAgent: openAgentLogin,
                                onTryHer: { tapWho(.her) },
                                onEnableHer: openHerSetup
                            ) {
                                machinePickerMenu(targetMachineID: preview.machineID, isActive: who == .agent)
                            }
                        } else {
                            agentAsk(machineID: preview.machineID, projectID: preview.projectID, isActive: who == .agent)
                        }
                    }
                    .modifier(RolePromptEffect(progress: roleProgress, isHer: false, reduceMotion: still))
                    .allowsHitTesting(!isDraggingRole && who == .agent)
                    .accessibilityHidden(who != .agent)

                    if let herTarget = (who == .her ? herEnvs.first { $0.machineID == machineID } : nil) ?? herAt {
                        HerNewSessionAsk(machine: herTarget, envs: herEnvs, reachable: reachable, isActive: who == .her) { nextMachine in
                            userPickedWho = true
                            model.her.machine = nextMachine
                            guard nextMachine != machineID else { return }
                            userPickedHerMode = false
                            machineID = nextMachine
                            let knownProviders = SessionChoices.lastProviders(nextMachine)?.providers ?? []
                            mode = herInitialMode(machineID: nextMachine, providers: knownProviders)
                            selection = herSelection(providers: knownProviders, machineID: nextMachine)
                        }
                        .modifier(RolePromptEffect(progress: roleProgress, isHer: true, reduceMotion: still))
                        .allowsHitTesting(!isDraggingRole && who == .her)
                        .accessibilityHidden(who != .her)
                    }
                }
            } else {
                NewSessionPresence(who: .agent, progress: 0, presence: agentPresence, hasHer: false, onWho: tapWho)
                if agentPreviewEmpty {
                    AgentEmptyNewSessionAsk(
                        presence: agentPresence,
                        machineName: previewMachineName,
                        hasHer: false,
                        isActive: true,
                        onSetupAgent: openAgentSetup,
                        onLoginAgent: openAgentLogin,
                        onTryHer: {},
                        onEnableHer: openHerSetup
                    ) {
                        machinePickerMenu(targetMachineID: machineID, isActive: true)
                    }
                } else {
                    agentAsk(machineID: machineID, projectID: projectID, isActive: true)
                }
            }
        }
        .padding(.horizontal, 28)
    }

    private func agentAsk(machineID targetMachineID: String, projectID targetProjectID: String, isActive: Bool) -> some View {
        let (here, stale) = projects(on: targetMachineID)
        let targetMachine = model.machines.first { $0.machineID == targetMachineID }
        let targetOnline = targetMachine.map { $0.online || $0.local } ?? true
        let projectTitle = targetProjectID == scratchProject ? String(localized: "Temporary Workspace") : targetProjectID
        let projectFirst = ["ja", "ko"].contains(locale.language.languageCode?.identifier ?? AppLocale.current)
        let projectRow = HStack(spacing: 0) {
            SessionProjectPicker(
                title: projectTitle, selected: targetProjectID, projects: here,
                heading: stale ? String(localized: "Projects on \(targetMachine?.machineName ?? "") · last known") : String(localized: "Projects on \(targetMachine?.machineName ?? "")"),
                online: targetOnline, onPick: selectProject,
                onAdd: { model.sheet = .addProject(targetMachineID, forSession: true) }
            )
            .accessibilityIdentifier(isActive ? "thread-project" : "")
            Text("What should we build in · end")
        }
        return VStack(spacing: 18) {
            VStack(spacing: 2) {
                if projectFirst {
                    projectRow
                    Text("What should we build in")
                } else {
                    Text("What should we build in")
                    projectRow
                }
            }
            .font(.title.weight(.semibold))
            .multilineTextAlignment(.center)
            .accessibilityElement(children: isActive ? .contain : .ignore)
            .accessibilityIdentifier(isActive ? "new-session-title" : "")
            machinePickerMenu(targetMachineID: targetMachineID, isActive: isActive)
        }
    }

    private func tapWho(_ next: NewSessionWho) {
        guard !isDraggingRole, CACurrentMediaTime() - roleDragEndedAt > 0.08 else { return }
        guard isNew, next != who, next != .her || herAt != nil else { return }
        roleHaptic.selectionChanged()
        chooseWho(next)
        withAnimation(still ? .easeOut(duration: 0.2) : .spring(response: 0.55, dampingFraction: 0.72)) {
            roleProgress = next == .her ? 1 : 0
        }
    }

    private func beginRoleDrag() {
        isDraggingRole = true
        roleDragStart = who == .her ? 1 : 0
        roleDragLastHaptic = who
        roleHaptic.prepare()
        var t = Transaction()
        t.disablesAnimations = true
        withTransaction(t) { roleProgress = roleDragStart }
    }

    private func updateRoleDrag(_ translationX: CGFloat) {
        let next = CGFloat(RoleSwipeMath.dragProgress(start: Double(roleDragStart), translationX: Double(translationX)))
        var t = Transaction()
        t.disablesAnimations = true
        withTransaction(t) { roleProgress = next }
        let detent: NewSessionWho = RoleSwipeMath.hapticDetent(progress: Double(next), currentIsHer: roleDragLastHaptic == .her) ? .her : .agent
        if detent != roleDragLastHaptic {
            roleDragLastHaptic = detent
            roleHaptic.selectionChanged()
            roleHaptic.prepare()
        }
    }

    private func endRoleDrag(_ translationX: CGFloat, _ velocityX: CGFloat, _ completed: Bool) {
        isDraggingRole = false
        roleDragEndedAt = CACurrentMediaTime()
        let target: NewSessionWho = if completed {
            RoleSwipeMath.landsOnHer(start: Double(roleDragStart), translationX: Double(translationX), velocityX: Double(velocityX)) ? .her : .agent
        } else {
            who
        }
        let targetProgress: CGFloat = target == .her ? 1 : 0
        let initialVelocity = RoleSwipeMath.initialSpringVelocity(
            current: Double(roleProgress),
            target: Double(targetProgress),
            velocityX: completed ? Double(velocityX) : 0
        )
        if target != who {
            if roleDragLastHaptic != target { roleHaptic.selectionChanged() }
            chooseWho(target)
        }
        let anim: Animation = still
            ? .easeOut(duration: 0.2)
            : .interpolatingSpring(duration: 0.42, bounce: 0.16, initialVelocity: initialVelocity)
        withAnimation(anim) {
            roleProgress = targetProgress
        }
    }

    private func chooseWho(_ next: NewSessionWho) {
        guard isNew, next != who, next != .her || herAt != nil else { return }
        userPickedWho = true
        pendingAgentID = ""
        NewSessionWho.remember(next, persistent: !model.isDemo)
        rise = true
        if next == .her, let herAt {
            HerSwitchHintStore.markSeen(persistent: !model.isDemo)
            herTipVisible = false
            savedAgentMachineID = machineID
            savedAgentProjectID = projectID
            userPickedHerMode = false
            let knownProviders = herAt.machineID == effectiveMachineID ? providers : (SessionChoices.lastProviders(herAt.machineID)?.providers ?? [])
            machineID = herAt.machineID
            projectID = scratchProject
            place = SessionPlace(worktree: false)
            mode = herInitialMode(machineID: herAt.machineID, providers: knownProviders)
            selection = herSelection(providers: knownProviders, machineID: herAt.machineID)
            return
        }
        let target = agentPreviewTarget
        machineID = target.machineID
        let knownProviders = (target.machineID == effectiveMachineID && !providers.isEmpty) ? providers : (SessionChoices.lastProviders(target.machineID)?.providers ?? [])
        applyProject(machine: target.machineID, project: target.projectID, knownProviders: knownProviders)
    }

    /// If no machine has a ready coding agent and Her is available, auto-select Her without overwriting NewSessionWho.
    private func autoSelectHerIfNeeded() {
        let explicitAgentIntent = (!askedTarget.projectID.isEmpty && askedTarget.projectID != herSection)
            || (!askedTarget.agentID.isEmpty && askedTarget.agentID != herAgent)
        guard isNew, starting == nil, !explicitAgentIntent, !userPickedWho,
              !NewSessionWho.hasRemembered(persistent: !model.isDemo), SessionChoices.lastMachine == nil,
              who == .agent, let her = herAt else { return }
        if !askedTarget.machineID.isEmpty {
            guard her.machineID == askedTarget.machineID, effectiveMachineID == askedTarget.machineID,
                  agentPresence.known, agentPresence.ready.isEmpty, agentPresence.signedOut.isEmpty else { return }
        } else {
            guard allReachableAgentsKnown(machines: model.machines, currentMachineID: effectiveMachineID, currentPresence: agentPresence),
                  !hasAnyReadyAgent(machines: model.machines, currentMachineID: effectiveMachineID, currentPresence: agentPresence) else { return }
        }
        savedAgentMachineID = machineID
        savedAgentProjectID = projectID
        userPickedHerMode = false
        let knownProviders = her.machineID == effectiveMachineID ? providers : (SessionChoices.lastProviders(her.machineID)?.providers ?? [])
        machineID = her.machineID
        projectID = scratchProject
        mode = herInitialMode(machineID: her.machineID, providers: knownProviders)
        selection = herSelection(providers: knownProviders, machineID: her.machineID)
        var t = Transaction()
        t.disablesAnimations = true
        withTransaction(t) { roleProgress = 1 }
    }

    private var herTipTriggerID: String {
        "\(isNew):\(initialized):\(starting == nil):\(bothEmpty):\(herAt != nil):\(who == .agent):\(agentPresence.known):\(agentEmpty)"
    }

    private func evaluateHerTip() async {
        guard isNew, initialized, starting == nil, !bothEmpty, herAt != nil, who == .agent, !agentEmpty else {
            herTipVisible = false
            return
        }
        guard agentPresence.known, !herTipShownThisVisit else { return }
        let persistent = !model.isDemo
        guard HerSwitchHintStore.shouldShow(
            persistent: persistent,
            hasHer: true,
            isHerSelected: false,
            agentKnown: agentPresence.known,
            agentEmpty: agentEmpty,
            rememberedHer: NewSessionWho.remembered(persistent: persistent) == .her
        ) else { return }
        try? await Task.sleep(for: .milliseconds(220))
        guard !Task.isCancelled, isNew, initialized, starting == nil, !bothEmpty, herAt != nil, who == .agent, !agentEmpty, !herTipShownThisVisit else {
            return
        }
        herTipShownThisVisit = true
        HerSwitchHintStore.recordShown(persistent: persistent)
        withAnimation(still ? .easeOut(duration: 0.18) : .spring(response: 0.36, dampingFraction: 0.78)) {
            herTipVisible = true
        }
    }

    private func dismissHerTip() {
        HerSwitchHintStore.markSeen(persistent: !model.isDemo)
        withAnimation(.easeOut(duration: 0.16)) {
            herTipVisible = false
        }
    }

    // MARK: A session starting

    /// Shown from Send until the machine answers, as the session's page will be: its title, the time, the owner's message
    /// faded with where it is under it ("Sending…" once that takes 400 ms), or why it was not sent, with Try Again and Edit.
    private func startingPage(_ st: Starting) -> some View {
        let text = st.request.initialPrompt
        let note = st.refused.map { why in PromptNote(kind: .refused(why: why, retry: retryStart, edit: editStart)) } ?? PromptNote(kind: .sending)
        return ScrollView {
            VStack(alignment: .leading, spacing: 13) {
                if let line = turnTimeLine(st.at, previous: nil, now: model.now) {
                    Text(line).font(.caption).foregroundStyle(.tertiary).frame(maxWidth: .infinity)
                        .padding(.top, 8)
                }
                PromptBubble(text: text, sent: st.at, attachments: st.request.attachments, machineID: st.request.machineID,
                             faded: st.refused == nil, note: note) { EmptyView() }
                ConnectionLine(machine: machine, linkUp: reachable)
            }
            .padding(.horizontal, 20)
            .padding(.top, 13).padding(.bottom, 21)
            .readingColumn(ReadingWidth.column)
        }
        .defaultScrollAnchor(.bottom, for: .initialOffset)
        .scrollDismissesKeyboard(.interactively)
        .keyboardAwayOnTap()
        .scrollEdgeEffectStyle(.soft, for: .bottom)
        .safeAreaBar(edge: .bottom) {
            box.padding(.bottom, 4).readingColumn(ReadingWidth.composer)
        }
        .sessionBar(nil, isRoot: isRoot, renaming: $renaming, archiving: $archiving, deleting: $deleting,
                    starting: .init(title: firstLine(text),
                                    place: st.request.modelSelection.instanceID == herAgent ? "Her · \(machine?.machineName ?? "")" : "\(machine?.machineName ?? "")/\(projectID)"))
        .accessibilityIdentifier("session-starting")
    }

    private func firstLine(_ text: String) -> String {
        text.split(separator: "\n").map { $0.trimmingCharacters(in: .whitespaces) }.first { !$0.isEmpty } ?? String(localized: "New Session")
    }

    // MARK: A session under way

    /// Its conversation: the same rows, ending, and toolbar across every session; under it, what the agent waits on,
    /// then the box. A run that went well needs no line at its end.
    private func session(_ s: Session) -> some View {
        let activeProj = activeProjection
        let grant = model.grantLabel(s)
        let turnRunning = s.status == .preparing || s.status == .running || (s.status == .waitingInput && !s.activeRunID.isEmpty)
        let memo = renderCache.resolve(activeProj, sessionID: s.sessionID, running: turnRunning)
        let steps = memo.steps
        let previousTurns = memo.previousTurns
        let writing = memo.writing
        let replies = memo.replies
        let replyEnds = memo.replyEnds
        let checkpointsByRun = memo.checkpointsByRun
        let files = model.sessionFiles.model(s.sessionID, api: model.api)
        let codeActions = codeActions(for: s)
        // Another owner's session shared with this one: watched only, of its files those it shows (docs/collaboration.md §4.4.6).
        let shared = model.sharedSession(s.sessionID)
        let observing = shared != nil
        let owner = personName(shared?.sharer)
        // A collaborator also writes: their messages, and their answers to the agent's questions and plans (§3.3).
        let collab = collaborates(shared?.role)
        let me = model.status.ownerID
        let proposals = activeProj?.proposals ?? []
        let pendingReq = s.status == .archived ? nil : pendingRequest(of: activeProj)
        let myAnswerWaits = pendingReq.map { r in proposals.contains { $0.status == .pending && $0.requestID == r.requestID && $0.author.id == me } } ?? false
        let answersReadOnly = observing && (!collab || myAnswerWaits)
        let bylines = s.isHerConversation ? [:] : sessionBylines(activeProj)
        let fallbackQuestion: Question? = if pendingReq == nil, s.status != .archived, let q = s.pendingQuestion,
            activeProj?.requests.contains(where: { $0.requestID == q.questionID && $0.status != .pending }) != true {
            q
        } else {
            nil
        }
        let hasInlineQuestion = pendingReq?.kind == .userInput || fallbackQuestion != nil
        let hasInlinePlan = pendingReq?.kind == .planReview
        let hasInlinePrompt = hasInlineQuestion || hasInlinePlan
        let queued = s.status == .archived ? [] : queuedRuns(of: activeProj)
        let inlineTyping = (hasInlinePrompt && questionTyping) || queueTyping
        let todos = memo.todos
        let workStatus = sessionWorkStatus(activeProj, steps: steps)
        let todoWindow = windowTodoSteps(todos, workText: workStatus?.text)
        // Words that only repeat a step of the checklist say nothing new: the plain word for working instead.
        var lineWork = workStatus
        if todoWindow != nil, todoWindow?.subFocus == nil { lineWork?.text = String(localized: "Working…") }
        let todoEndSummary: TodoEndSummary? = todoWindow.flatMap { w in
            w.active.first.map { TodoEndSummary(stepNumber: w.stepNumber, total: w.total, text: $0.text, failed: w.hasFailed) }
        }
        // A wide screen: the side panel or background tasks beside the conversation (docs/session-files.md §15).
        let panel = model.wide != nil && files.panelOpen
        let wideBg = model.wide != nil && !panel && showingBackgroundTasks && !allBgTasks.isEmpty
        let wideSide = model.wide != nil && !panel && showingSide
        let trailingKind: WideTrailingPanelKind = panel ? .files : wideSide ? .side : wideBg ? .background : .none
        let ready = historyReady(s)
        let visibleStart: Int = if let locked = windowStart {
            min(max(0, locked), steps.count)
        } else {
            max(0, steps.count - Self.initialStepWindow)
        }
        let visibleSteps = Array(steps.enumerated())[visibleStart...]
        let firstVisibleStepID = visibleSteps.first?.element.id
        let lastVisibleStepID = visibleSteps.last?.element.id
        let showGitCapsule = !observing && !s.isHerConversation && !turnRunning && !sending && pendingReq == nil && fallbackQuestion == nil && !steps.isEmpty
        let sessionProjectPath = projects(on: s.machineID).list.first { $0.projectID == s.projectID }?.path ?? ""
        let contentVersion = "\(steps.count):\(visibleStart):\(lastVisibleStepID ?? 0):\(queued.count):\(activeBgTasks.count):\(showGitCapsule)"
        // What the rows act with: given to rowActions, whose own values the rows keep (SessionRowActions).
        rowActions.code = codeActions
        rowActions.openBackgroundTasks = { reason in presentBackgroundTasks(focus: reason) }
        rowActions.turn = PromptTurnActions(
            rewind: { turn, text, atts in openRewindSheet(turn: turn, text: text, attachments: atts) },
            fork: { turn, text, atts in forkFromTurn(turn: turn, text: text, attachments: atts) }
        )
        rowActions.openURL = { url in
            guard scrollBox.allowTap() else { return .handled }
            guard let route = FileRefLink.route(url, session: s.sessionID) else { return .systemAction }
            if observing, case .sessionFolder = route { return .handled }
            if case .sessionFile(_, let r, let p, let line, _) = route, isSessionImage(p, line: line > 0 ? line : nil) {
                files.openLightbox(run: r, path: p, machineID: s.machineID)
                return .handled
            }
            // A wide screen: a tab of the side panel, the menu elastically yielding to its rail as needed.
            if model.wide != nil {
                switch route {
                case .sessionFile(_, let r, let p, let line, let end):
                    files.openTab(run: r, path: p, line: line > 0 ? line : nil, endLine: end > 0 ? end : nil)
                case .sessionFolder(_, let dir):
                    files.reveal("\(dir)/x")
                    files.openProject()
                default: model.path.append(route)
                }
                return .handled
            }
            model.path.append(route)
            return .handled
        }
        // Enlarged, the panel covers the conversation, which keeps its width and place underneath. On iPhone Duo
        // (`sideBars`), the split aligns with the physical center fold (`screenWidth / 2`).
        return GeometryReader { geo in
        let panelWidth = sidePanelWidth(geo)
        ZStack(alignment: .trailing) {
        ScrollView {
            VStack(alignment: .leading, spacing: 13) {
                if let shared, !shared.online {
                    Label {
                        Text("\(owner)’s \(model.machineName(shared.machineID)) is offline. This is what was last read.")
                    } icon: {
                        Image(systemName: "wifi.slash")
                    }
                    .font(.footnote).foregroundStyle(.secondary)
                    .accessibilityIdentifier("observer-offline")
                }
                if let mig = model.migrations[s.sessionID], mig.phase.isActive || mig.phase == .failed {
                    SessionMigrationBanner(job: mig)
                }
                if s.status == .archived { ArchivedNote(session: s, sharer: observing ? owner : nil) }
                if visibleStart == 0 && activeProj?.hasEarlierItems == true && loadingEarlierItems {
                    ProgressView()
                        .controlSize(.small)
                        .frame(maxWidth: .infinity)
                        .padding(.bottom, 4)
                }
                ForEach(visibleSteps, id: \.element.id) { i, step in
                    let isEnd = replyEnds.contains(step.id)
                    let cp: Hermesh_Session_V1_Checkpoint? = if isEnd, case .item(.agent(_, _, let runID)) = step, !runID.isEmpty {
                        checkpointsByRun[runID]
                    } else {
                        nil
                    }
                    StepView(step: step, session: s, previousTurn: previousTurns[i], live: writing.contains(step.id), copyText: replies[step.id], replyEnd: isEnd, checkpoint: cp,
                             byline: messageByline(step, bylines, me: me, shared: shared)).equatable()
                }
                .environment(\.sessionFiles, files)
                .environment(\.sessionCodeActions, rowActions.codeActions)
                .environment(\.openBackgroundTasks, rowActions.backgroundTasks)
                .environment(\.sessionQuoting, quoting)
                .environment(\.promptTurnActions, (!s.isHerConversation && s.status != .archived && !s.offlineQueued && online && !observing)
                    ? rowActions.turnActions
                    : nil)
                .environment(\.openURL, rowActions.url)
                if answersReadOnly, let req = pendingReq, req.kind == .userInput || req.kind == .planReview {
                    ObserverRequest(name: owner, note: myAnswerWaits ? String(localized: "Your answer waits for \(owner) to confirm it.") : nil) {
                        if req.kind == .userInput {
                            inlineQuestionPanel(req, s)
                        } else {
                            PlanReviewPanel(session: s, request: req, isTyping: .constant(false)) { _ in }
                        }
                    }
                } else if observing, let q = fallbackQuestion {
                    ObserverRequest(name: owner) {
                        QuestionPanel(session: s, question: q, isTyping: .constant(false)) { _, _ in }
                    }
                } else if let req = pendingReq, req.kind == .userInput {
                    inlineQuestionPanel(req, s)
                } else if let req = pendingReq, req.kind == .planReview {
                    PlanReviewPanel(session: s, request: req, isTyping: $questionTyping) { build in
                        await respondNow(req, build)
                    }
                    .id(req.requestID)
                } else if let q = fallbackQuestion {
                    QuestionPanel(session: s, question: q, isTyping: $questionTyping) { answers, decline in
                        if await model.answer(s, answers: answers, decline: decline) { spoken += 1 }
                    }
                    .id(q.questionID)
                }
                if let todoWindow {
                    SessionTodoSpine(window: todoWindow)
                }
                // Under a checklist, the line's words start where the steps start theirs.
                ConnectionLine(machine: machine, linkUp: s.status == .archived || (following && reachable), work: lineWork)
                    .padding(.leading, todoWindow == nil ? 0 : -1)
                backgroundLine
                if let f = sessionFailure(currentSession) {
                    let fSel = failedSelection
                    let swFail = failedWorkspaceSwitch(activeProj, runID: failedRun?.runID)
                    FailedView(session: s, failure: f, grant: grant,
                               agentID: quotaRun?.modelSelection.instanceID ?? (!fSel.instanceID.isEmpty ? fSel.instanceID : nil),
                               quotaRun: quotaRun,
                               retry: canRetryFailure && !observing ? { continueFailedTurn() } : nil,
                               retrying: retryingTurn,
                               chooseProviderLabel: f.kind == .quota ? "Try another Agent" : "Try another model",
                               chooseProvider: recoveryProviders.isEmpty || observing ? nil : {
                                   presentSheetAfterKeyboard {
                                       pickingContinuation = true
                                       pickingModel = true
                                   }
                               },
                               switchFail: swFail,
                               stayOnBranch: (swFail != nil && swFail?.busy == false && canRecoverHere && !observing)
                                   ? { continueFailedTurn(stayOnBranch: swFail?.currentBranch) }
                                   : nil)
                }
                if showGitCapsule {
                    SessionGitCapsule(
                        session: s,
                        projectPath: sessionProjectPath,
                        files: files,
                        onAsk: s.status == .archived ? nil : { askAgent($0) }
                    )
                    .transition(.opacity)
                }
                if !queued.isEmpty {
                    QueuedStreamView(
                        projection: activeProj,
                        runs: queued,
                        sessionID: s.sessionID,
                        machineID: s.machineID,
                        running: running,
                        queueHeld: currentSession?.queueHeld == true,
                        busyRunIDs: managingRuns,
                        batchBusy: batchManagingQueue,
                        isTyping: $queueTyping,
                        onSteer: { run in manage(run, .promoteToSteer) },
                        onEdit: { run, text in await editQueuedRun(run, text: text) },
                        onMoveUp: { run, beforeID in moveQueuedRunUp(run, beforeRunID: beforeID) },
                        onWithdraw: { run in withdrawQueuedRun(run) },
                        onMergeAll: { mergeQueuedRuns(queued) },
                        onSteerAll: { steerAllQueuedRuns(queued) },
                        onResume: { resumeHeldQueue() },
                        collaborator: collab ? me : nil
                    )
                    .task(id: online && !model.isBackgroundPaused ? queued.map(\.runID) : []) {
                        guard online, !model.isBackgroundPaused else { return }
                        await reconcileOfflineQueue(queued, machineID: s.machineID)
                    }
                    .disabled(observing && !collab)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 20)
            .padding(.top, 13).padding(.bottom, 21)
            .readingColumn(ReadingWidth.column)
            .environment(\.conversationScrollBox, scrollBox)
            .background(ConversationScrollFinder(box: scrollBox))
        }
        // Reveal earlier chunks smoothly two screen heights before the top when the user scrolls up, or top up once
        // if the initial tail does not yet fill a single viewport, keeping the current visual anchor fixed via direct
        // UIScrollView offset adjustment (as in HerConversation).
        .onScrollGeometryChange(for: SessionNearTop.self) { g in
            let valid = g.containerSize.height > 0 && g.contentSize.height > 0
            let shortViewport = valid && atEnd && ready && g.contentSize.height <= g.containerSize.height + 48
            let scrolledNearTop = valid && !atEnd && g.contentOffset.y + g.contentInsets.top < 2 * g.containerSize.height
            let hasLocalEarlier = visibleStart > 0
            let hasRemoteEarlier = activeProj?.hasEarlierItems == true && !earlierBlockedOffline
            let wantReveal = hasLocalEarlier && (scrolledNearTop || shortViewport)
            let wantFetch = hasRemoteEarlier && (
                (scrolledNearTop && visibleStart <= Self.earlierStepChunk) ||
                (shortViewport && visibleStart == 0)
            )
            return SessionNearTop(
                start: visibleStart,
                earliestSeq: activeProj?.items.first?.seq ?? 0,
                reveal: wantReveal,
                fetch: wantFetch
            )
        } action: { _, state in
            if state.reveal { revealEarlierSteps(from: state.start) }
            if state.fetch { Task { await loadEarlierItems() } }
        }
        .onScrollGeometryChange(for: SessionStepGrowth.self) { g in
            SessionStepGrowth(first: firstVisibleStepID, height: g.contentSize.height)
        } action: { was, now in
            guard was.first != now.first,
                  let prevFirst = was.first,
                  visibleSteps.contains(where: { $0.element.id == prevFirst }),
                  now.height > was.height,
                  let sv = scrollBox.view else { return }
            backgroundScrollAnchor = nil
            if atEnd {
                let minY = -sv.adjustedContentInset.top
                let maxY = max(minY, now.height + sv.adjustedContentInset.bottom - sv.bounds.height)
                if abs(sv.contentOffset.y - maxY) > 1 {
                    UIView.performWithoutAnimation {
                        sv.setContentOffset(CGPoint(x: sv.contentOffset.x, y: maxY), animated: false)
                    }
                }
            } else {
                sv.contentOffset.y += now.height - was.height
            }
        }
        .onChange(of: sessionID) { oldID, _ in
            if !oldID.isEmpty { model.sessionFiles.model(oldID, api: model.api).backgroundPanelOpen = false }
            deferredTailProjection = nil
            backgroundScrollAnchor = nil
            windowStart = nil
            loadingEarlierItems = false
            earlierBlockedOffline = false
            closeBackgroundTasks()
            retryingTurn = false
        }
        .onChange(of: atEnd) { _, isAtEnd in
            if isAtEnd {
                backgroundScrollAnchor = nil
                flushDeferredTailIfNeeded()
            } else if windowStart == nil, !steps.isEmpty {
                windowStart = visibleStart
            }
        }
        .onChange(of: spoken) {
            backgroundScrollAnchor = nil
            flushDeferredTailIfNeeded()
        }
        .onChange(of: ready, initial: true) { _, isReady in
            if isReady, windowStart == nil, !steps.isEmpty {
                windowStart = visibleStart
            }
        }
        .keyboardAwayOnTap()
        .onChange(of: inlineTyping) { _, typingNow in
            if typingNow {
                focused = false
                atEnd = true
                spoken += 1
                withAnimation(.smooth(duration: 0.2)) { position.scrollTo(edge: .bottom) }
            }
        }
        .onChange(of: hasInlinePrompt) { _, has in
            if !has && questionTyping { questionTyping = false }
        }
        .followsEnd(id: sessionID, ready: ready, contentVersion: contentVersion, spoken: spoken,
                    waitingAgent: hasInlinePrompt && !questionTyping ? s.agent : nil,
                    waitingPlan: hasInlinePlan,
                    todoSummary: todoEndSummary, queuedCount: queued.count, atEnd: $atEnd, position: $position, scrollBox: scrollBox) {
            if observing && !collab {
                VStack(spacing: 6) {
                    if let req = pendingReq, req.kind != .userInput, req.kind != .planReview {
                        ObserverRequest(name: owner) {
                            SessionRequestPanel(session: s, request: req, mode: clamped, ceiling: ceiling, modeTitle: modeTitle,
                                                modeHint: modeHint, setMode: { _ in false }) { _ in }
                        }
                    }
                    ObserverBar(sessionID: s.sessionID, name: owner)
                }
                .padding(.bottom, 4)
            } else if s.status != .archived {
                VStack(spacing: 6) {
                    if !proposals.isEmpty {
                        proposalCards(proposals, s: s, me: me, shared: shared)
                    }
                    if observing, let req = pendingReq, req.kind != .userInput, req.kind != .planReview {
                        ObserverRequest(name: owner) {
                            SessionRequestPanel(session: s, request: req, mode: clamped, ceiling: ceiling, modeTitle: modeTitle,
                                                modeHint: modeHint, setMode: { _ in false }) { _ in }
                        }
                    } else if let req = pendingReq, req.kind != .userInput, req.kind != .planReview {
                        SessionRequestPanel(
                            session: s,
                            request: req,
                            mode: clamped,
                            ceiling: ceiling,
                            modeTitle: modeTitle,
                            modeHint: modeHint,
                            setMode: setModeNow
                        ) { build in
                            await respondNow(req, build)
                        }
                        .id(req.requestID)
                    }
                    if let shared, collab, !shared.online {
                        // Nothing a collaborator writes waits on this device for the machine (§3.3).
                        Text("\(owner)’s \(model.machineName(shared.machineID)) is offline. You can send messages once it’s back.")
                            .font(.subheadline).foregroundStyle(.secondary)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.horizontal, 16).padding(.vertical, 12)
                            .glassEffect(.regular, in: .rect(cornerRadius: 24))
                            .padding(.horizontal, 12)
                            .accessibilityIdentifier("collab-offline")
                    } else if !inlineTyping {
                        box
                        if collab, let note = editingProposal != nil ? String(localized: "Editing a message that waits")
                            : shared?.role == .collaborator ? String(localized: "Sent once \(owner) confirms") : nil {
                            Text(note).font(.caption).foregroundStyle(.secondary).accessibilityIdentifier("collab-note")
                        }
                    }
                }
                .padding(.bottom, 4)
            }
        }
        .scrollDismissesKeyboard(.interactively)
        .onChange(of: editingProposal.map { e in proposals.contains { $0.proposalID == e.proposalID && $0.status == .pending } }) { _, waits in
            // Sent, declined or withdrawn meanwhile: nothing left to save it into.
            if waits == false { editingProposal = nil }
        }
        .onChange(of: shared?.role) { was, now in
            // Told once, when the owner changes this person's role while they look (§3.1).
            guard let was, let now, was != now else { return }
            switch now {
            case .observer: model.show(String(localized: "\(owner) made you an observer"))
            case .collaborator: model.show(String(localized: "\(owner) now confirms each of your messages"))
            case .collaboratorDirect: model.show(String(localized: "\(owner) now lets your messages run at once"))
            default: break
            }
        }
        .sessionBar(s, isRoot: isRoot, renaming: $renaming, archiving: $archiving, deleting: $deleting,
                    backgroundTasks: allBgTasks.isEmpty ? nil : .init(runningCount: activeBgTasks.count) {
                        presentBackgroundTasks()
                    },
                    sideChat: hasSide(s) ? .init(asked: Int(s.sideChat.turnCount), unread: sideChatUnread(s.sideChat) && !showingSide) { openSide() } : nil)
        .padding(.trailing, trailingKind != .none && trailingSettled ? panelWidth : 0)
        .animation(nil, value: trailingSettled)
        .accessibilityHidden(panel && files.panelMax)
        .onChange(of: files.panelOpen) { _, on in
            if on && showingBackgroundTasks { closeBackgroundTasks() }
            if on { showingSide = false }
        }
        .onChange(of: trailingKind) { _, next in
            if next == .none, trailingSettled {
                var tx = Transaction()
                tx.disablesAnimations = true
                withTransaction(tx) { trailingSettled = false }
            }
        }
        if model.wide != nil {
            wideTrailingPanel(for: s, files: files, kind: trailingKind, panelWidth: panelWidth)
        }
        }
        }
        .sheet(item: Binding(get: { files.sharing }, set: { files.sharing = $0 })) {
            HerShareSheet(url: $0).presentationDetents([.medium, .large])
        }
        .fullScreenCover(item: Binding(get: { files.lightbox }, set: { files.lightbox = $0 })) {
            SessionImageLightbox(presentation: $0)
        }
        .onChange(of: files.sharing != nil || files.lightbox != nil) { _, on in if on { focused = false; hideKeyboard() } }
    }

    private func revealEarlierSteps(from currentStart: Int) {
        guard currentStart > 0 else { return }
        let next = max(0, currentStart - Self.earlierStepChunk)
        if windowStart != next {
            windowStart = next
        }
    }

    private func currentFirstVisibleStepID() -> UInt64? {
        guard let p = activeProjection else { return nil }
        let s = currentSession
        let turnRunning = s?.status == .preparing || s?.status == .running || (s?.status == .waitingInput && !(s?.activeRunID.isEmpty ?? true))
        let steps = renderCache.resolve(p, sessionID: sessionID, running: turnRunning).steps
        let visibleStart: Int = if let locked = windowStart {
            min(max(0, locked), steps.count)
        } else {
            max(0, steps.count - Self.initialStepWindow)
        }
        return visibleStart < steps.count ? steps[visibleStart].id : nil
    }

    private func flushDeferredTailIfNeeded() {
        guard let deferred = deferredTailProjection else { return }
        deferredTailProjection = nil
        windowStart = nil
        projection = deferred
        if canKeepConversation, (!deferred.items.isEmpty || deferred.hasSession) {
            model.conversations.keep(sessionID, deferred)
        }
    }

    private func restoreBackgroundScrollAnchorIfNeeded() {
        guard let anchor = backgroundScrollAnchor else { return }
        let targetSessionID = sessionID
        Task { @MainActor in
            await Task.yield()
            guard sessionID == targetSessionID, scenePhase == .active,
                  let saved = backgroundScrollAnchor, saved.firstStepID == anchor.firstStepID, saved.offsetY == anchor.offsetY else { return }
            backgroundScrollAnchor = nil
            guard !atEnd, let sv = scrollBox.view, sv.window != nil, sv.bounds.height > 0, sv.contentSize.height > 0,
                  !sv.isTracking, !sv.isDragging, !sv.isDecelerating,
                  currentFirstVisibleStepID() == saved.firstStepID else { return }
            let minY = -sv.adjustedContentInset.top
            let maxY = max(minY, sv.contentSize.height + sv.adjustedContentInset.bottom - sv.bounds.height)
            let clamped = min(max(saved.offsetY, minY), maxY)
            if abs(sv.contentOffset.y - clamped) > 2 {
                UIView.performWithoutAnimation {
                    sv.setContentOffset(CGPoint(x: sv.contentOffset.x, y: clamped), animated: false)
                }
            }
        }
    }

    private func loadEarlierItems() async {
        guard !loadingEarlierItems, !earlierBlockedOffline,
              let api = model.api,
              let cur = projection ?? model.conversations.peek(sessionID),
              cur.session.sessionID == sessionID,
              cur.hasEarlierItems,
              let firstSeq = cur.items.first?.seq,
              firstSeq > 0 else { return }
        let targetSessionID = sessionID
        loadingEarlierItems = true
        defer { if sessionID == targetSessionID { loadingEarlierItems = false } }
        do {
            let res = try await api.getSession(targetSessionID, compact: true, itemLimit: Self.pageItemLimit, beforeItemSeq: firstSeq)
            guard sessionID == targetSessionID else { return }
            let latest = projection ?? cur
            guard latest.session.sessionID == targetSessionID else { return }
            if res.fromCache && res.projection.items.isEmpty {
                earlierBlockedOffline = true
                return
            }
            let oldStepsCount = renderCache.resolve(latest, sessionID: targetSessionID).steps.count
            let oldStart = windowStart ?? max(0, oldStepsCount - Self.initialStepWindow)
            let merged = mergeSessionProjectionPage(existing: latest, incoming: res.projection, beforeItemSeq: firstSeq).projection
            let newStepsCount = renderCache.resolve(merged, sessionID: targetSessionID).steps.count
            let addedSteps = max(0, newStepsCount - oldStepsCount)
            if addedSteps > 0 {
                if !atEnd && oldStart == 0 {
                    windowStart = max(0, addedSteps - Self.earlierStepChunk)
                } else if !atEnd {
                    windowStart = oldStart + addedSteps
                } else {
                    windowStart = max(0, oldStart + addedSteps - Self.earlierStepChunk)
                }
            }
            projection = merged
            model.conversations.keep(targetSessionID, merged)
        } catch {
            if sessionID == targetSessionID, !reachable {
                earlierBlockedOffline = true
            }
        }
    }

    private func sidePanelWidth(_ geo: GeometryProxy) -> CGFloat {
        if sideBars, screenWidth > 0 {
            let fromFold = round(geo.frame(in: .global).maxX - screenWidth / 2)
            return min(max(320, fromFold), max(320, geo.size.width - 260))
        }
        return min(470, round(geo.size.width * 0.54))
    }

    private func wideTrailingPanel(for s: Session, files: SessionFilesModel, kind: WideTrailingPanelKind, panelWidth: CGFloat) -> some View {
        WideSidePanelHost(
            kind: kind,
            splitWidth: panelWidth,
            isMax: files.panelMax,
            reduceMotion: still,
            filesKey: ObjectIdentifier(files),
            bgKey: kind == .side ? ObjectIdentifier(side) : ObjectIdentifier(bgPanelState),
            makeFiles: { wideFilesRoot(for: s, files: files) },
            makeBackground: { wideBackgroundRoot(kind) },
            onSettled: { settled in
                guard trailingSettled != settled else { return }
                var tx = Transaction()
                tx.disablesAnimations = true
                withTransaction(tx) { trailingSettled = settled }
            },
            onCloseFiles: {
                files.panelOpen = false
                files.panelMax = false
                files.panelDrawer = false
            },
            onCloseBackground: {
                showingSide = false
                closeBackgroundTasks()
            }
        )
    }

    private func wideFilesRoot(for s: Session, files: SessionFilesModel) -> some View {
        SessionSidePanel(files: files)
            .environment(model)
            .environment(\.openURL, OpenURLAction { url in
                guard let route = FileRefLink.route(url, session: s.sessionID) else { return .systemAction }
                switch route {
                case .sessionFile(_, let r, let p, let line, let end):
                    if isSessionImage(p, line: line > 0 ? line : nil) {
                        files.openLightbox(run: r, path: p, machineID: s.machineID)
                    } else {
                        files.openTab(run: r, path: p, line: line > 0 ? line : nil, endLine: end > 0 ? end : nil)
                    }
                case .sessionFolder(_, let dir):
                    if model.sharedSession(s.sessionID) != nil { break }
                    files.reveal("\(dir)/x")
                    files.openProject()
                default:
                    model.path.append(route)
                }
                return .handled
            })
    }

    @ViewBuilder private func wideBackgroundRoot(_ kind: WideTrailingPanelKind) -> some View {
        if kind == .side {
            SideChatPanel(side: side, sheet: false).environment(model)
        } else {
            BackgroundTasksPanel(state: bgPanelState).environment(model)
        }
    }

    private func presentBackgroundTasks(focus reason: String = "") {
        guard !allBgTasks.isEmpty else { return }
        bgPanelState.tasks = allBgTasks
        bgPanelState.onClose = closeBackgroundTasks
        bgPanelState.onStop = stopBackgroundTask
        bgPanelState.isVisible = true
        if !reason.isEmpty {
            let matched = allBgTasks.first {
                $0.taskID == reason || $0.title == reason || $0.command == reason || BackgroundTaskFormat.label(of: $0) == reason
            }
            bgPanelState.selectedTaskID = matched?.taskID
        } else {
            bgPanelState.selectedTaskID = nil
        }
        if model.wide != nil {
            let files = model.sessionFiles.model(sessionID, api: model.api)
            files.panelOpen = false
            files.panelMax = false
            files.panelDrawer = false
            showingSide = false
            showingBackgroundTasks = true
        } else {
            withAnimation(.snappy(duration: 0.26)) { showingBackgroundTasks = true }
        }
    }

    private func closeBackgroundTasks() {
        bgPanelState.isVisible = false
        bgPanelState.selectedTaskID = nil
        if model.wide != nil {
            showingBackgroundTasks = false
        } else {
            withAnimation(.snappy(duration: 0.24)) {
                showingBackgroundTasks = false
            }
        }
    }

    @ViewBuilder private func inlineQuestionPanel(_ req: Hermesh_Session_V1_RuntimeRequest, _ s: Session) -> some View {
        QuestionPanel(session: s, question: sessionQuestion(req), isTyping: $questionTyping) { answers, decline in
            await respondNow(req) { r in
                r.decline = decline
                r.decision = decline ? .decline : .acceptOnce
                if !decline {
                    for a in answers {
                        r.answers[a.itemID] = .with { $0.selectedOptions = a.selected; $0.customText = a.text }
                    }
                }
            }
        }
        .id(req.requestID)
    }

    /// At the conversation's end, under the working line: how many background tasks still work; opens or closes the panel.
    @ViewBuilder private var backgroundLine: some View {
        let active = activeBgTasks
        if !active.isEmpty {
            let open = showingBackgroundTasks && !allBgTasks.isEmpty
            Button {
                if model.wide != nil && showingBackgroundTasks {
                    closeBackgroundTasks()
                } else {
                    presentBackgroundTasks()
                }
            } label: {
                HStack(spacing: 4) {
                    Text(String(localized: "\(active.count) background tasks running"))
                        .monospacedDigit()
                    Image(systemName: "chevron.right")
                        .font(.system(size: 11, weight: .semibold))
                }
                .font(.footnote)
                .foregroundStyle(Palette.accentText)
                .padding(.horizontal, 9)
                .padding(.vertical, 6)
                .background(
                    open ? Palette.accentFillActive : Palette.accentFill,
                    in: RoundedRectangle(cornerRadius: 8, style: .continuous)
                )
                .contentShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
            }
            .buttonStyle(.plain)
            .padding(.leading, -8)
            .accessibilityAddTraits(open ? .isSelected : [])
            .accessibilityIdentifier("thread-background-bar")
        }
    }

    private func sessionWorkStatus(_ activeProj: Hermesh_Session_V1_SessionProjection?, steps: [Step]) -> SessionWorkStatus? {
        switch currentSession?.status {
        case .preparing:
            return SessionWorkStatus(text: String(localized: "Starting…"))
        case .queued where currentSession?.offlineQueued != true && currentSession?.queueHeld != true:
            return SessionWorkStatus(text: statusTitle(.queued))
        case .running:
            let run = activeProj?.runs.first { $0.runID == currentSession?.activeRunID }
            let kind = sessionWork(activeProj)
            let rawFocus = sessionFocusText(activeProj)
            let since = run.flatMap { dateOf($0.startedAt, set: $0.hasStartedAt) }
            let thinking = liveReasoningText(activeProj)
            if kind == .waiting {
                if let retry = parseTransientRetry(rawFocus) {
                    return SessionWorkStatus(
                        text: Self.localizedRetryStatus(retry),
                        since: since,
                        thinkingText: thinking
                    )
                }
                if let rawFocus {
                    return SessionWorkStatus(text: rawFocus, since: since, thinkingText: thinking)
                }
                let quietSince = currentSession.flatMap { s in
                    dateOf(s.progress.quietSince, set: s.progress.hasQuietSince)
                }
                let waitKind = sessionWaitKind(activeProj)
                let waitText = switch waitKind {
                case .generatingContent: String(localized: "Generating content…")
                case .analyzingResults: String(localized: "Analyzing results…")
                case .firstResponse: String(localized: "Waiting for model response…")
                }
                return SessionWorkStatus(
                    text: waitText,
                    waitKind: waitKind,
                    since: since,
                    quietSince: quietSince,
                    thinkingText: thinking
                )
            }
            let defaultText = switch kind {
            case .tool: String(localized: "Running tools…")
            case .thinking: String(localized: "Thinking…")
            case .replying: String(localized: "Replying…")
            case .waiting: String(localized: "Waiting for model response…")
            case .working: String(localized: "Working…")
            }
            return SessionWorkStatus(
                text: rawFocus ?? defaultText,
                since: since,
                thinkingText: thinking
            )
        case .idle where sessionFailure(currentSession) == nil:
            guard let last = steps.last else { return nil }
            if case .item(.turnEnd) = last { return nil }
            guard (currentSession?.activeBackgroundCount ?? 0) > 0 || activeBgTasks.contains(where: \.awaited) else { return nil }
            let count = max(Int(currentSession?.activeBackgroundCount ?? 0), activeBgTasks.filter(\.awaited).count)
            let since = activeBgTasks.first(where: \.awaited).flatMap { dateOf($0.startedAt, set: $0.hasStartedAt) }
            return SessionWorkStatus(
                text: String(localized: "This reply finished; waiting for \(count) background task(s) to report back…"),
                since: since
            )
        default:
            return nil
        }
    }

    private static func localizedRetryStatus(_ retry: TransientRetryInfo) -> String {
        switch (retry.kind, retry.attempt) {
        case (.network, let attempt?):
            String(localized: "Connection interrupted, retrying (attempt \(attempt))…")
        case (.network, nil):
            String(localized: "Connection interrupted, retrying…")
        case (.rateLimit, let attempt?):
            String(localized: "Rate limited, retrying (attempt \(attempt))…")
        case (.rateLimit, nil):
            String(localized: "Rate limited, retrying…")
        case (.server, let attempt?):
            String(localized: "Service busy, retrying (attempt \(attempt))…")
        case (.server, nil):
            String(localized: "Service busy, retrying…")
        case (.generic, let attempt?):
            String(localized: "Request interrupted, retrying (attempt \(attempt))…")
        case (.generic, nil):
            String(localized: "Request interrupted, retrying…")
        }
    }

    // MARK: The box

    private var boxShouldOpen: Bool {
        focused || !draft.isEmpty || !attached.isEmpty || attaching || pickingModel
    }

    private var composerAnimation: Animation? {
        still ? .easeOut(duration: 0.16) : .smooth(duration: 0.20)
    }

    private var isShellDraft: Bool {
        guard !isNew else { return false }
        let trimmed = draft.drop(while: { $0 == " " || $0 == "\t" })
        return trimmed.first == "!"
    }

    private var canLiveSteer: Bool {
        guard let cur = currentSession, cur.status == .running, cur.pendingRequestID.isEmpty else { return false }
        let targetID = selection.instanceID.isEmpty ? cur.modelSelection.instanceID : selection.instanceID
        let inst = providers.first { $0.instanceID == targetID }
        guard inst?.capabilities.midTurnSteer == true else { return false }
        let run = activeProjection?.runs.first { $0.runID == cur.activeRunID && $0.hasModelSelection }
        let runningSelection = run?.modelSelection ?? cur.modelSelection
        return selection.instanceID.isEmpty || runningSelection.instanceID.isEmpty || selection == runningSelection
    }

    private var box: some View {
        ComposerScope { composerBox }
    }

    private var composerBox: some View {
        let ready = !sending && starting == nil && !agentEmpty && uploading == 0
            && (!draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !attached.isEmpty || quotesSendAlone(quotes))
        let open = boxOpen
        let shellDraft = isShellDraft
        let store = SessionAttachmentStore.shared
        let waitingInput = currentSession?.status == .waitingInput
        let liveSteer = canLiveSteer
        let canAltSend = ready && online && !shellDraft && running && !waitingInput
        // A collaborator whose messages wait for the owner submits them; a waiting one being changed is saved (§3.3).
        let submitText: String? = editingProposal != nil ? String(localized: "Save")
            : model.sharedSession(sessionID)?.role == .collaborator ? String(localized: "Submit") : nil
        let ends = HStack(spacing: 8) {
            if running {
                Button { stop() } label: {
                    Image(systemName: "stop.fill").font(.footnote).frame(width: 36, height: 36).background(Palette.fill2, in: .circle)
                }
                .tint(.primary)
                .accessibilityLabel(Text("Stop"))
                .accessibilityIdentifier("thread-stop")
            }
            Button { send() } label: {
                if let submitText {
                    Text(submitText).font(.subheadline.weight(.semibold)).lineLimit(1).padding(.horizontal, 14).frame(height: 36)
                        .foregroundStyle(.white)
                        .background(Color("AccentColor").opacity(ready ? 1 : 0.4), in: .capsule)
                } else {
                    Image(systemName: "arrow.up").font(.body.weight(.semibold)).frame(width: 36, height: 36)
                        .foregroundStyle(.white)
                        .background(Color("AccentColor").opacity(ready ? 1 : 0.4), in: .circle)
                }
            }
            .contentShape(.capsule)
            .disabled(!ready)
            .contextMenu {
                if canAltSend {
                    if liveSteer {
                        Button { send(explicitIntent: .queue) } label: {
                            Label("Queue for Next Turn", systemImage: "text.append")
                        }
                    } else {
                        Button { send(explicitIntent: .steer) } label: {
                            Label("Interrupt & Send Now", systemImage: "bolt.fill")
                        }
                    }
                }
            }
            .accessibilityLabel(Text(online ? (running && !waitingInput && !shellDraft ? (liveSteer ? "Steer" : "Queue") : "Send") : "Queue Until It’s Online"))
            .accessibilityIdentifier("thread-send")
        }
        let boxShape = RoundedRectangle(cornerRadius: 24, style: .continuous)
        let hasFocusGlow = isNew && starting == nil && !agentEmpty
        let glowColor = who == .her ? Color(hex: "b3bcf2") : Color.accentColor
        return VStack(alignment: .leading, spacing: 6) {
            if !quotes.isEmpty && !isNew {
                QuotesAbove(quotes: $quotes, name: agentLabel, wholeAsReply: false) { marking = $0 }
                    .padding(.trailing, 4)
            }
            if !attached.isEmpty || uploading > 0 {
                ScrollView(.horizontal) {
                    HStack(spacing: 6) {
                        ForEach(attached) { a in
                            if let picture = a.picture ?? (store.pictures[a.id] ?? nil) {
                                ZStack(alignment: .topTrailing) {
                                    Button { openAttached(a) } label: {
                                        Image(uiImage: picture).resizable().scaledToFill().frame(width: 56, height: 56)
                                            .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                                    }
                                    .buttonStyle(.plain)
                                    .accessibilityLabel(Text(verbatim: a.ref.name))
                                    .accessibilityIdentifier("thread-attached-\(a.ref.name)")
                                    Button { removeAttached(a.id) } label: {
                                        Image(systemName: "xmark.circle.fill").symbolRenderingMode(.palette).foregroundStyle(.white, .black.opacity(0.55))
                                    }
                                    .padding(3)
                                    .accessibilityLabel(Text("Remove \(a.ref.name)"))
                                }
                            } else {
                                HerChip(name: a.ref.name) { removeAttached(a.id) }
                                    .contentShape(.capsule)
                                    .onTapGesture { openAttached(a) }
                                    .accessibilityAddTraits(attachmentOpensInApp(a.ref) ? .isButton : [])
                                    .accessibilityIdentifier("thread-attached-\(a.ref.name)")
                            }
                        }
                        ForEach(0 ..< uploading, id: \.self) { _ in
                            ProgressView().frame(width: 56, height: 56)
                                .background(Palette.fill2, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                                .accessibilityIdentifier("thread-attach-loading")
                        }
                    }
                    .padding(.horizontal, 6).padding(.top, 6)
                }
                .scrollIndicators(.hidden)
                .fixedSize(horizontal: false, vertical: true)
                .accessibilityIdentifier("thread-attached")
            }
            VStack(alignment: .leading, spacing: 0) {
                let emptyPlaceholder: String = if let id = signedOutAgentID {
                    String(localized: "Sign in to \(agentTitle(id)) to start a task…")
                } else if agentEmpty {
                    String(localized: "Connect a coding agent to start a task…")
                } else {
                    String(localized: "Describe what to build, debug or plan")
                }
                ComposerTextView(
                    placeholder: isNew && starting == nil ? (who == .her ? String(localized: "Message Her") : emptyPlaceholder) : running ? (liveSteer ? String(localized: "Say more to steer this turn") : String(localized: "Say more; it goes to the next turn")) : String(localized: "Keep going"),
                    text: draftBinding,
                    isFocused: $focused,
                    minLines: open ? 2 : 1,
                    maxLines: 6,
                    monospaced: shellDraft
                )
                    .disabled(agentEmpty)
                    .padding(.vertical, 8)
                    .frame(minHeight: open ? 0 : max(36, composerLineHeight + 16), alignment: open ? .top : .center)
                    .clipped()
                    .accessibilityIdentifier("thread-composer")
                    .padding(.leading, open ? 10 : 44)
                    .padding(.trailing, open ? 0 : (running ? 44 : 0) + (submitText != nil ? 80 : 44))

                Color.clear
                    .frame(height: open ? composerBarHeight + 6 : 0)
                    .layoutPriority(1)
                    .overlay(alignment: .bottom) {
                        HStack(spacing: 6) {
                            plusButton
                            if open {
                                // In the model's place, which has no part in it.
                                if sideCommand(draft) != nil, let s = currentSession, hasSide(s) {
                                    Text("Goes to the side chat").font(.caption).foregroundStyle(.secondary).lineLimit(1)
                                        .padding(.leading, 4)
                                        .accessibilityIdentifier("thread-to-side")
                                } else {
                                    modelButton
                                        .transition(.opacity.combined(with: .scale(scale: 0.94, anchor: .leading)))
                                }
                                if shellDraft {
                                    Label("Direct shell", systemImage: "terminal")
                                        .font(.caption.weight(.medium))
                                        .foregroundStyle(.secondary)
                                        .padding(.horizontal, 9).frame(height: 36)
                                        .background(Palette.fill2, in: Capsule())
                                        .accessibilityIdentifier("thread-shell-badge")
                                        .transition(.opacity.combined(with: .scale(scale: 0.94, anchor: .leading)))
                                }
                            }
                            Spacer(minLength: 0)
                            ends
                        }
                        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { h in
                            if h > 0, abs(h - composerBarHeight) > 0.5 { composerBarHeight = h }
                        }
                        .accessibilityElement(children: .contain)
                        .accessibilityIdentifier(open ? "thread-bar" : "")
                    }
            }
        }
        .padding(6)
        .glassEffect(.regular, in: boxShape)
        .opacity(agentEmpty ? 0.72 : 1)
        .background {
            if hasFocusGlow {
                ComposerFocusHalo(color: glowColor)
                    .opacity(boxFocused ? 1 : 0)
            }
        }
        .overlay {
            if hasFocusGlow {
                boxShape
                    .strokeBorder(glowColor.opacity(0.45), lineWidth: 1)
                    .opacity(boxFocused ? 1 : 0)
                    .allowsHitTesting(false)
            }
        }
        .keyboardAwayOnFlickDown()
        .animation(composerAnimation, value: who)
        .onAppear {
            boxOpen = boxShouldOpen
            boxFocused = focused
        }
        .onChange(of: [boxShouldOpen, focused]) {
            guard boxOpen != boxShouldOpen || boxFocused != focused else { return }
            Task { @MainActor in
                withAnimation(composerAnimation) {
                    boxOpen = boxShouldOpen
                    boxFocused = focused
                }
            }
        }
        .onChange(of: composerState.text) { _, next in
            guard loadedDraftKey == draftKey else { return }
            model.drafts.save(ComposerDraft(text: next, attachments: attached.map(\.ref)), for: draftKey)
        }
        .padding(.horizontal, 12)
        .photosPicker(isPresented: $pickingPhotos, selection: $photos, maxSelectionCount: 10, matching: .images)
        .onChange(of: photos) {
            let picked = photos
            guard !picked.isEmpty else { return }
            let targetKey = draftKey
            let targetMachineID = effectiveMachineID
            photos = []
            uploading += picked.count
            Task {
                for item in picked {
                    if let data = try? await item.loadTransferable(type: Data.self), let jpeg = HerComposer.jpeg(data) {
                        await upload(name: String(localized: "Photo") + ".jpg", mime: "image/jpeg", data: jpeg, picture: UIImage(data: jpeg), targetKey: targetKey, targetMachineID: targetMachineID)
                    }
                    uploading -= 1
                }
            }
        }
        .fileImporter(isPresented: $pickingFiles, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            guard case .success(let urls) = result else { return }
            let targetKey = draftKey
            let targetMachineID = effectiveMachineID
            uploading += urls.count
            Task {
                for url in urls {
                    let scoped = url.startAccessingSecurityScopedResource()
                    let data = try? Data(contentsOf: url)
                    if scoped { url.stopAccessingSecurityScopedResource() }
                    if let data {
                        let mime = UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"
                        let picture = (mime.lowercased().hasPrefix("image/") || fileView(url.lastPathComponent) == .image) ? UIImage(data: data) : nil
                        await upload(name: url.lastPathComponent, mime: mime, data: data, picture: picture, targetKey: targetKey, targetMachineID: targetMachineID)
                    } else {
                        model.show(String(localized: "Couldn’t read \(url.lastPathComponent)"))
                    }
                    uploading -= 1
                }
            }
        }
    }

    private func isImageRef(_ ref: Hermesh_Session_V1_AttachmentRef) -> Bool {
        ref.mimeType.lowercased().hasPrefix("image/") || fileView(ref.name) == .image
    }

    private func loadDraftIfNeeded(for key: String) {
        guard loadedDraftKey != key else { return }
        let saved = model.drafts.draft(for: key)
        loadedDraftKey = key
        draft = saved.text
        let store = SessionAttachmentStore.shared
        attached = saved.attachments.map { ref in
            Attached(ref: ref, picture: store.pictures[ref.blobSha256] ?? nil)
        }
        boxOpen = boxShouldOpen
        boxFocused = focused
        for ref in saved.attachments where isImageRef(ref) && store.pictures[ref.blobSha256] == nil {
            Task { await store.loadPicture(api: model.api, sessionID: sessionID, machineID: effectiveMachineID, ref: ref) }
        }
    }

    private func removeAttached(_ sha: String) {
        attached.removeAll { $0.id == sha }
        if let key = loadedDraftKey {
            model.drafts.removeAttachment(sha256: sha, for: key)
        }
    }

    private func add(photos: Bool) {
        attaching = false
        Task {
            try? await Task.sleep(for: .milliseconds(400))
            if photos { pickingPhotos = true } else { pickingFiles = true }
        }
    }

    private func upload(name: String, mime: String, data: Data, picture: UIImage?, targetKey: String, targetMachineID: String) async {
        guard let api = model.api else { return }
        do {
            let ref = try await api.uploadBlob(machineID: targetMachineID, name: name, mimeType: mime, data: data).attachment
            SessionAttachmentStore.shared.keep(sha256: ref.blobSha256, name: name, data: data, picture: picture)
            model.drafts.addAttachment(ref, for: targetKey)
            if loadedDraftKey == targetKey, !attached.contains(where: { $0.id == ref.blobSha256 }) {
                attached.append(Attached(ref: ref, picture: picture))
            }
        } catch { model.report(error) }
    }

    private var modelTitle: String {
        guard let m = modelEntry(providers, selection) else { return String(localized: "Model") }
        return m.shortName.isEmpty ? m.name : m.shortName
    }

    private func levelTitle(_ id: String, _ label: String = "") -> String { effortTitle(id, label) }

    private func modeTitle(_ m: Hermesh_Identity_V1_RuntimeMode) -> String { runtimeModeName(m) }

    private func modeHint(_ m: Hermesh_Identity_V1_RuntimeMode) -> String {
        switch m {
        case .supervised: String(localized: "Asks before each file change, command or outside tool")
        case .autoEdits: String(localized: "Changes files in the project; asks before commands and sensitive files")
        case .fullAccess: String(localized: "Does anything, within the machine’s limit")
        default: String(localized: "Changes files and runs routine builds and tests; asks before risky steps")
        }
    }

    /// Dismisses the composer keyboard outside SwiftUI's view update before presenting a sheet,
    /// avoiding iOS keyboard/sheet presentation deadlocks when triggered from inside `safeAreaBar`.
    private func presentSheetAfterKeyboard(_ present: @escaping () -> Void) {
        let keyboardActive = focused || (UIResponder.herFirst is UIKeyInput)
        focused = false
        hideKeyboard()
        guard keyboardActive else {
            present()
            return
        }
        Task { @MainActor in
            await Task.yield()
            present()
        }
    }

    private var plusButton: some View {
        Button {
            presentSheetAfterKeyboard { attaching = true }
        } label: {
            Image(systemName: "plus").font(.body.weight(.medium)).frame(width: 36, height: 36)
                .background(Palette.fill2, in: .circle)
        }
        .tint(.primary)
        .accessibilityLabel(Text("Add Photos or Files"))
        .accessibilityIdentifier("thread-attach")
        .disabled(model.isDemo)
    }

    @ViewBuilder private var modelButton: some View {
        if let signedOutID = signedOutAgentID {
            Button {
                openAgentLogin(signedOutID)
            } label: {
                HStack(spacing: 5) {
                    Text("\(agentTitle(signedOutID)) · Sign in").lineLimit(1)
                    Image(systemName: "chevron.right").font(.caption2.weight(.semibold))
                }
                .font(.subheadline)
                .foregroundStyle(Color.orange)
                .padding(.horizontal, 11).frame(height: 36)
                .background(Color.orange.opacity(0.16), in: Capsule())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("launch-model-signin-chip")
        } else if agentEmpty {
            Button {
                openAgentSetup()
            } label: {
                HStack(spacing: 5) {
                    Text("No Agent · Set up").lineLimit(1)
                    Image(systemName: "chevron.right").font(.caption2.weight(.semibold))
                }
                .font(.subheadline)
                .foregroundStyle(Color("AccentColor"))
                .padding(.horizontal, 11).frame(height: 36)
                .background(Color("AccentColor").opacity(0.14), in: Capsule())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("launch-model-setup-chip")
        } else {
            let reasoning = reasoningOf(providers, selection)
            let effortText = reasoning.map { r in levelTitle(r.value, r.choices.first { $0.id == r.value }?.label ?? r.value) }
            Button {
                presentSheetAfterKeyboard { pickingModel = true }
            } label: {
                HStack(spacing: 6) {
                    if let inst = providerInstance(providers, selection.instanceID) {
                        AgentLogo(id: inst.instanceID, size: 16)
                    } else if selection.instanceID == herAgent {
                        AgentLogo(id: herAgent, size: 16)
                    }
                    Text(verbatim: modelTitle).lineLimit(1)
                    if let effortText {
                        Text(verbatim: effortText).foregroundStyle(.secondary).lineLimit(1)
                    }
                    Image(systemName: "chevron.down").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary)
                }
                .font(.subheadline)
                .padding(.horizontal, 11).frame(height: 36)
                .background(Palette.fill2, in: Capsule())
            }
            .tint(.primary)
            .accessibilityIdentifier("thread-model")
        }
    }

    @ViewBuilder private var placeRow: some View {
        let project = projects(on: machineID).list.first { $0.projectID == projectID }
        if let g = groupProject {
            groupPlaceRow(g)
        } else if project?.repo == true || project?.workspace == .worktree {
            HStack(spacing: 6) {
                Button {
                    setWorktree(!place.worktree)
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: place.worktree ? "arrow.triangle.branch" : "folder")
                            .contentTransition(.symbolEffect(.replace))
                        Text(verbatim: place.worktree ? String(localized: "Separate worktree") : String(localized: "Current checkout"))
                            .lineLimit(1)
                        Image(systemName: "arrow.left.arrow.right")
                            .font(.caption2.weight(.semibold))
                            .foregroundStyle(.tertiary)
                            .rotationEffect(.degrees(worktreeTurns * 180))
                    }
                    .font(.footnote).foregroundStyle(.primary)
                    .padding(.horizontal, 10).frame(height: 32)
                    .background(Palette.fill2, in: Capsule())
                }
                .tint(.primary)
                .sensoryFeedback(.selection, trigger: worktreeTurns)
                .contextMenu {
                    Section("Working copy") {
                        Button { setWorktree(false) } label: {
                            Label { Text("Current checkout"); Text("Works on the project’s own folder") } icon: { Image(systemName: !place.worktree ? "checkmark" : "folder") }
                        }
                        Button { setWorktree(true) } label: {
                            Label { Text("Separate worktree"); Text("A branch of its own; your files are left alone") } icon: { Image(systemName: place.worktree ? "checkmark" : "arrow.triangle.branch") }
                        }
                    }
                }
                .accessibilityIdentifier("thread-worktree")
                if let branches {
                    let name = place.chosen(branches, switchLocked: inPlaceSwitchLocked)
                    Button {
                        presentSheetAfterKeyboard { pickingBranch = true }
                    } label: {
                        HStack(spacing: 4) {
                            Image(systemName: "point.topleft.down.to.point.bottomright.curvepath")
                            if place.worktree {
                                Text("From \(Text(verbatim: (place.fromRemote ? "origin/" : "") + name).font(.footnote.monospaced()).foregroundStyle(.primary))").lineLimit(1)
                            } else {
                                Text(verbatim: name).font(.footnote.monospaced()).lineLimit(1)
                            }
                            Image(systemName: "chevron.right").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary)
                        }
                        .font(.footnote).foregroundStyle(.secondary)
                        .padding(.horizontal, 10).frame(height: 30)
                        .background(Palette.fill, in: Capsule())
                    }
                    .tint(.primary)
                    .accessibilityIdentifier("thread-branch")
                } else if place.worktree && !place.base.isEmpty {
                    HStack(spacing: 4) {
                        Image(systemName: "point.topleft.down.to.point.bottomright.curvepath")
                        Text("From \(Text(verbatim: (place.fromRemote ? "origin/" : "") + place.base).font(.footnote.monospaced()).foregroundStyle(.primary))").lineLimit(1)
                    }
                    .font(.footnote).foregroundStyle(.secondary)
                    .padding(.horizontal, 10).frame(height: 30)
                    .background(Palette.fill, in: Capsule())
                    .accessibilityElement(children: .combine)
                    .accessibilityIdentifier("thread-branch")
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 18)
        }
    }

    // MARK: Project groups

    /// The project group a new session is for, if it is one.
    private var groupProject: Project? {
        isNew ? projects(on: machineID).list.first { $0.projectID == projectID && $0.isGroup } : nil
    }
    private var groupCanPick: Bool { groupProject != nil && machine?.can(.subset) == true }
    /// In place, in its root folder as it is (§4.7): only a group with one, on a machine that can.
    private var groupCanInPlace: Bool { groupProject?.path.isEmpty == false && machine?.can(.inPlace) == true }
    private var groupInPlace: Bool { groupCanInPlace && !place.worktree }
    /// The repositories a new session takes: those chosen, or the group's defaults where they can't be chosen.
    private var groupTaken: [String] { groupCanPick ? groupRepos : groupProject?.defaultMembers ?? [] }
    private var groupKey: String {
        guard let g = groupProject else { return "" }
        return "\(machineID)/\(g.projectID)/" + g.members.map { $0.projectID + ($0.offByDefault ? "-" : "") }.joined(separator: ",")
    }

    /// The branches of the repositories taken, read from each one's folder.
    private func loadGroupBranches() async {
        groupBranchList = nil
        guard let g = groupProject, online, let api = model.api else { return }
        let mid = machineID, list = projects(on: mid).list
        var got: [(projectID: String, branches: [String])] = []
        for id in groupTaken {
            guard let path = list.first(where: { $0.projectID == id })?.path,
                  let r = try? await api.folders(machine: mid, path: path), r.repo else {
                got.append((id, []))
                continue
            }
            got.append((id, ([r.branch, r.defaultBranch] + r.branches).filter { !$0.isEmpty }))
        }
        if groupProject?.projectID == g.projectID, machineID == mid { groupBranchList = groupBranches(got) }
    }

    /// A group's: how (worktrees, or in place where it can), which repositories, and the one base they start from.
    private func groupPlaceRow(_ g: Project) -> some View {
        let total = g.members.count
        let taken = groupTaken
        return HStack(spacing: 6) {
            Button {
                if groupCanInPlace { setWorktree(!place.worktree) }
            } label: {
                HStack(spacing: 4) {
                    Image(systemName: place.worktree || !groupCanInPlace ? "arrow.triangle.branch" : "folder")
                    Text(verbatim: place.worktree || !groupCanInPlace ? String(localized: "Separate worktree") : String(localized: "Current checkout")).lineLimit(1)
                    if groupCanInPlace {
                        Image(systemName: "arrow.left.arrow.right").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary)
                            .rotationEffect(.degrees(worktreeTurns * 180))
                    }
                }
                .font(.footnote).foregroundStyle(.primary)
                .padding(.horizontal, 10).frame(height: 32)
                .background(Palette.fill2, in: Capsule())
            }
            .tint(.primary)
            .disabled(!groupCanInPlace)
            .accessibilityIdentifier("thread-worktree")
            if groupCanPick {
                Menu {
                    Section("Repositories in This Session") {
                        ForEach(g.members, id: \.projectID) { m in
                            let on = groupRepos.contains(m.projectID)
                            Button {
                                groupRepos = on ? groupRepos.filter { $0 != m.projectID } : g.members.map(\.projectID).filter { $0 == m.projectID || groupRepos.contains($0) }
                                Task { await loadGroupBranches() }
                            } label: {
                                Label { Text(verbatim: m.projectID) } icon: { if on { Image(systemName: "checkmark") } }
                            }
                            // At least one stays.
                            .disabled(on && groupRepos.count <= 1)
                            .accessibilityIdentifier("group-repo-\(m.projectID)")
                        }
                    }
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "square.stack.3d.up")
                        Text("Repositories \(groupRepos.count)/\(total)").lineLimit(1)
                        Image(systemName: "chevron.down").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary)
                    }
                    .font(.footnote).foregroundStyle(.secondary)
                    .padding(.horizontal, 10).frame(height: 30)
                    .background(Palette.fill, in: Capsule())
                }
                .tint(.primary)
                .accessibilityIdentifier("group-repos")
            }
            if place.worktree || !groupCanInPlace {
                Menu {
                    Toggle("Start from Remote", isOn: Binding(get: { place.fromRemote }, set: { place.fromRemote = $0 }))
                    Section {
                        Button { place.base = "" } label: {
                            Label { Text("Default Branch"); Text("Each repository from its own default base branch") } icon: { if place.base.isEmpty { Image(systemName: "checkmark") } }
                        }
                        ForEach(groupBranchList ?? [], id: \.name) { b in
                            Button { place.base = b.name } label: {
                                Label {
                                    Text(verbatim: b.name)
                                    if b.has.count < taken.count { Text("Only in \(SigningPreview.list(b.has))") }
                                } icon: { if place.base == b.name { Image(systemName: "checkmark") } }
                            }
                        }
                    } header: {
                        Text("A repository without the branch starts from its own default base branch.")
                    }
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "point.topleft.down.to.point.bottomright.curvepath")
                        if place.base.isEmpty {
                            Text("From default branch").lineLimit(1)
                        } else {
                            Text("From \(Text(verbatim: (place.fromRemote ? "origin/" : "") + place.base).font(.footnote.monospaced()).foregroundStyle(.primary))").lineLimit(1)
                        }
                        Image(systemName: "chevron.down").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary)
                    }
                    .font(.footnote).foregroundStyle(.secondary)
                    .padding(.horizontal, 10).frame(height: 30)
                    .background(Palette.fill, in: Capsule())
                }
                .tint(.primary)
                .accessibilityIdentifier("thread-branch")
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 18)
    }

    private var clamped: Hermesh_Identity_V1_RuntimeMode { clampRuntimeMode(mode, ceiling: ceiling) }

    private var busyInPlace: Session? {
        isNew ? busyInPlaceSession(model.sessions, machineID: machineID, projectID: projectID) : nil
    }

    private var inPlaceSwitchLocked: Bool {
        !place.worktree && (busyInPlace != nil || (branches?.dirty ?? false))
    }

    // MARK: Choosing

    private func setWorktree(_ next: Bool) {
        guard place.worktree != next else { return }
        withAnimation(.spring(duration: 0.3, bounce: 0.25)) {
            worktreeTurns += 1
            place.worktree = next
        }
        if !model.isDemo {
            SessionChoices.rememberWorktree(machine: machineID, project: projectID, worktree: next)
        }
    }

    private func applyPlace(_ next: SessionPlace) {
        if !model.isDemo {
            if next.worktree != place.worktree {
                SessionChoices.rememberWorktree(machine: machineID, project: projectID, worktree: next.worktree)
            }
            if next.base != place.base || next.fromRemote != place.fromRemote {
                SessionChoices.rememberBranch(machine: machineID, project: projectID, base: next.base, fromRemote: next.fromRemote)
            }
            if next.on != place.on {
                SessionChoices.setPendingCheckoutBranch(machine: machineID, project: projectID, branch: next.on)
            }
        }
        place = next
    }

    private func findProject(machine id: String, project pid: String) -> Project? {
        projects(on: id).list.first { $0.projectID == pid } ?? SessionChoices.lastProjects(id).first { $0.projectID == pid }
    }

    private func applyProject(
        machine mid: String,
        project pid: String,
        knownProviders: [Hermesh_Session_V1_ProviderInstance],
        askedAgent: String = ""
    ) {
        projectID = pid
        let pr = findProject(machine: mid, project: pid)
        let br = SessionChoices.branch(machine: mid, project: pid)
        place = SessionPlace(
            worktree: projectWorktree(pr, remembered: SessionChoices.worktree(machine: mid, project: pid)),
            base: br.base ?? "",
            on: SessionChoices.pendingCheckoutBranch(machine: mid, project: pid),
            fromRemote: br.fromRemote ?? false
        )
        mode = SessionChoices.mode(machine: mid, project: pid) ?? .auto
        if let next = agentSelection(
            providers: knownProviders,
            machineID: mid,
            projectID: pid,
            projectAgents: pr?.agents ?? [],
            askedAgent: askedAgent
        ) {
            selection = next
        } else {
            var sel = Hermesh_Session_V1_ModelSelection()
            sel.instanceID = askedAgent
            selection = sel
        }
    }

    private func pick(machine id: String) {
        userPickedWho = true
        pendingAgentID = ""
        let pid = projectOnMachine(projects(on: id).list, machineID: id, current: projectID, lastUsed: SessionChoices.mine(id)?.projectID)
        if !model.isDemo {
            NewSessionWho.remember(.agent, persistent: true)
            SessionChoices.rememberTarget(machine: id, project: pid)
        }
        machineID = id
        let knownProviders = (id == providersMachineID && !providers.isEmpty) ? providers : (SessionChoices.lastProviders(id)?.providers ?? [])
        applyProject(machine: id, project: pid, knownProviders: knownProviders)
    }

    private func selectProject(_ id: String) {
        userPickedWho = true
        pendingAgentID = ""
        if !model.isDemo {
            NewSessionWho.remember(.agent, persistent: true)
            SessionChoices.rememberTarget(machine: machineID, project: id)
        }
        let knownProviders = (machineID == providersMachineID && !providers.isEmpty) ? providers : (SessionChoices.lastProviders(machineID)?.providers ?? [])
        applyProject(machine: machineID, project: id, knownProviders: knownProviders)
    }

    private func runtimeModeFromHerPermission(_ raw: String?) -> Hermesh_Identity_V1_RuntimeMode? {
        switch raw {
        case "manual": .supervised
        case "accept-edits": .autoEdits
        case "auto": .auto
        case "bypass-permissions": .fullAccess
        default: nil
        }
    }

    private func herPermissionFromRuntimeMode(_ m: Hermesh_Identity_V1_RuntimeMode) -> String? {
        switch m {
        case .supervised: "manual"
        case .autoEdits: "accept-edits"
        case .auto: "auto"
        case .fullAccess: "bypass-permissions"
        default: nil
        }
    }

    private func herProviderPermissionMode(_ providers: [Hermesh_Session_V1_ProviderInstance]) -> Hermesh_Identity_V1_RuntimeMode? {
        guard let her = providers.first(where: { $0.instanceID == herAgent }),
              let opt = her.workspaceOptions.first(where: { $0.id == "permission_mode" }),
              case .stringValue(let val)? = opt.currentValue.kind else { return nil }
        return runtimeModeFromHerPermission(val)
    }

    private func herInitialMode(machineID mid: String, providers: [Hermesh_Session_V1_ProviderInstance]) -> Hermesh_Identity_V1_RuntimeMode {
        runtimeModeFromHerPermission(model.her.peekPermissionMode(mid))
            ?? herProviderPermissionMode(providers)
            ?? .auto
    }

    private func syncHerModeIfNeeded() async {
        guard isNew, who == .her else { return }
        let mid = effectiveMachineID
        guard !mid.isEmpty else { return }
        if let live = runtimeModeFromHerPermission(model.her.peekPermissionMode(mid)) {
            if !userPickedHerMode { mode = live }
            return
        }
        if let probed = herProviderPermissionMode(providers) {
            if !userPickedHerMode { mode = probed }
            return
        }
        guard let api = model.api else { return }
        var req = Hermesh_Local_V1_GetHerConversationRequest()
        req.machineID = mid
        guard let res: Hermesh_Local_V1_GetHerConversationResponse = try? await api.call("GetHerConversation", req),
              !Task.isCancelled, isNew, who == .her, effectiveMachineID == mid, !userPickedHerMode,
              let keptMode = runtimeModeFromHerPermission(herKept(res)?.session?.permissionMode) else { return }
        mode = keptMode
    }

    private func setMode(_ m: Hermesh_Identity_V1_RuntimeMode) {
        mode = m
        if isNew {
            if who == .her {
                userPickedHerMode = true
                let mid = effectiveMachineID
                guard !mid.isEmpty, let perm = herPermissionFromRuntimeMode(m) else { return }
                model.her.notePermissionMode(mid, perm)
                guard !model.isDemo, let api = model.api else { return }
                let botID = model.her.peekBotID(mid) ?? ""
                let prev = herModeTask
                herModeTask = Task {
                    await prev?.value
                    var req = Hermesh_Local_V1_SetHerAssistantModeRequest()
                    req.machineID = mid
                    req.botID = botID
                    req.permissionMode = perm
                    do {
                        let _: Hermesh_Local_V1_SetHerAssistantModeResponse = try await api.call("SetHerAssistantMode", req, timeout: 30)
                    } catch {
                        model.report(error)
                    }
                }
                return
            }
            if !effectiveMachineID.isEmpty, !model.isDemo {
                SessionChoices.rememberMode(machine: effectiveMachineID, project: effectiveProjectID, mode: m)
            }
            return
        }
        if currentSession?.isHerConversation == true {
            if let perm = herPermissionFromRuntimeMode(m) {
                model.her.notePermissionMode(effectiveMachineID, perm)
            }
        } else if !effectiveMachineID.isEmpty, !model.isDemo {
            SessionChoices.rememberMode(machine: effectiveMachineID, project: effectiveProjectID, mode: m, updateTarget: false)
        }
        update { $0.runtimeMode = m }
    }

    private func setModeNow(_ m: Hermesh_Identity_V1_RuntimeMode) async -> Bool {
        guard !isNew else {
            setMode(m)
            return true
        }
        var r = Hermesh_Session_V1_UpdateSessionRequest()
        r.commandID = UUID().uuidString
        r.sessionID = sessionID
        r.runtimeMode = m
        do {
            if let res = try await model.api?.updateSession(r) {
                mode = m
                if projection != nil { projection?.session = res.session }
                if !effectiveMachineID.isEmpty, !model.isDemo {
                    if res.session.isHerConversation {
                        if let perm = herPermissionFromRuntimeMode(m) {
                            model.her.notePermissionMode(effectiveMachineID, perm)
                        }
                    } else {
                        SessionChoices.rememberMode(machine: effectiveMachineID, project: effectiveProjectID, mode: m, updateTarget: false)
                    }
                }
                return true
            }
            return false
        } catch {
            model.report(error)
            return false
        }
    }

    // MARK: Talking to hermeshd

    private func start() async {
        atEnd = true
        rise = false
        if isNew {
            initialized = false
            projection = nil
            deferredTailProjection = nil
            backgroundScrollAnchor = nil
            userPickedWho = false
            pendingAgentID = (!askedTarget.agentID.isEmpty && askedTarget.agentID != herAgent) ? askedTarget.agentID : ""
            herTipShownThisVisit = false
            herTipVisible = false
            let projectMid: String? = (askedTarget.machineID.isEmpty && !askedTarget.projectID.isEmpty && askedTarget.projectID != herSection)
                ? SessionChoices.projectMachine(askedTarget.projectID)
                : nil
            let validProjectMid: String = if let projectMid,
                model.machines.contains(where: { $0.machineID == projectMid }),
                askedTarget.projectID == scratchProject || projects(on: projectMid).list.contains(where: { $0.projectID == askedTarget.projectID }) {
                projectMid
            } else {
                ""
            }
            let mid = pickAgentMachine(
                model.machines,
                askedMachineID: !askedTarget.machineID.isEmpty ? askedTarget.machineID : validProjectMid,
                preferredMachineID: askedTarget.preferredMachineID,
                askedAgentID: askedTarget.agentID,
                lastMachineID: SessionChoices.lastMachine
            )?.machineID ?? ""
            let list = projects(on: mid).list
            let pid = (!askedTarget.projectID.isEmpty && askedTarget.projectID != herSection)
                ? askedTarget.projectID
                : projectOnMachine(
                    list,
                    machineID: mid,
                    current: "",
                    lastUsed: SessionChoices.mine(mid)?.projectID,
                    fallback: askedTarget.fallbackProjectID,
                    agentID: askedTarget.agentID
                )
            let explicitHer = askedTarget.projectID == herSection || askedTarget.agentID == herAgent
            let hasExplicitAgentTarget = !askedTarget.machineID.isEmpty || !askedTarget.preferredMachineID.isEmpty
                || (!askedTarget.projectID.isEmpty && askedTarget.projectID != herSection)
                || (!askedTarget.agentID.isEmpty && askedTarget.agentID != herAgent)
            let wantsHer = explicitHer || (!hasExplicitAgentTarget && NewSessionWho.remembered(persistent: !model.isDemo) == .her)
            let herPref = !askedTarget.preferredMachineID.isEmpty ? herEnvs.first { $0.machineID == askedTarget.preferredMachineID } : nil
            let her = wantsHer ? (herPref ?? herAt) : nil
            let targetMid = her?.machineID ?? mid
            machineID = targetMid
            let knownProviders = (targetMid == providersMachineID && !providers.isEmpty) ? providers : (SessionChoices.lastProviders(targetMid)?.providers ?? [])
            if let her {
                if explicitHer { NewSessionWho.remember(.her, persistent: !model.isDemo) }
                userPickedHerMode = false
                projectID = scratchProject
                place = SessionPlace(worktree: false)
                mode = herInitialMode(machineID: her.machineID, providers: knownProviders)
                selection = herSelection(providers: knownProviders, machineID: her.machineID)
            } else {
                if hasExplicitAgentTarget, !model.isDemo {
                    NewSessionWho.remember(.agent, persistent: true)
                    SessionChoices.rememberTarget(machine: targetMid, project: pid)
                }
                applyProject(machine: targetMid, project: pid, knownProviders: knownProviders, askedAgent: pendingAgentID)
            }
            isDraggingRole = false
            savedAgentMachineID = ""
            savedAgentProjectID = ""
            var t = Transaction()
            t.disablesAnimations = true
            withTransaction(t) { roleProgress = her != nil ? 1 : 0 }
            SessionChoices.keepProjects(model.projects, machines: model.machines)
            autoSelectHerIfNeeded()
            initialized = true
            return
        }
        if projection?.session.sessionID != sessionID {
            if let cached = model.conversations.peek(sessionID) {
                model.conversations.touch(sessionID)
                apply(cached.session)
                projection = cached
            } else if let cached = await model.conversations.load(sessionID) {
                if projection?.session.sessionID != sessionID ||
                   (projection?.session.progress.lastEventSeq ?? 0) < cached.session.progress.lastEventSeq {
                    apply(cached.session)
                    projection = cached
                }
            } else if projection?.session.sessionID != sessionID {
                projection = nil
            }
        }
        initialized = true
    }

    @State private var retrySleep: Task<Void, Never>?

    private func wakeRetry() {
        retrySleep?.cancel()
        retrySleep = nil
    }

    private func waitBeforeRetry(seconds: Int) async {
        let sleep = Task<Void, Never> { try? await Task.sleep(for: .seconds(seconds)) }
        retrySleep = sleep
        defer { if retrySleep == sleep { retrySleep = nil } }
        await withTaskCancellationHandler {
            await sleep.value
        } onCancel: {
            sleep.cancel()
        }
    }

    /// A session's projection, then its events as they come, until the page goes: renders local SQLite cache in 0 ms
    /// when available, refreshes the latest tail page via `GetSession` whenever local state may lag so completed work
    /// never replays event-by-event, and subscribes incrementally from `lastEventSeq` with burst coalescing.
    private func followSession() async {
        guard let api = model.api else { return }
        var applied = projection != nil
        // Opened right after Send on what it knew: read the whole session once, not only what comes after it.
        var seeded = model.seededSessions.remove(sessionID) != nil
            || (projection?.items.contains(where: { $0.itemID == "starting" }) == true)
        if projection == nil,
           let cached = try? await api.getSession(sessionID, cachedOnly: true, compact: true, itemLimit: Self.pageItemLimit),
           cached.hasProjection, cached.projection.hasSession {
            applied = true
            apply(cached.projection.session)
            projection = cached.projection
        }
        var failures = 0
        while !Task.isCancelled {
            do {
                let liveBase = deferredTailProjection ?? projection
                let curSeq = liveBase?.session.progress.lastEventSeq ?? 0
                let targetSeq = listedSession?.progress.lastEventSeq ?? 0
                let hasStaleStream = liveBase?.items.contains(where: \.streaming) == true
                let worldCurrent = model.isDemo || (model.watched && model.status.relayConnected)
                let needsSnapshot = liveBase == nil
                    || (liveBase?.items.isEmpty == true)
                    || failures > 0
                    || seeded
                    || !worldCurrent
                    || targetSeq > curSeq
                    || hasStaleStream
                if needsSnapshot {
                    let first = try await api.getSession(sessionID, compact: true, itemLimit: Self.pageItemLimit)
                    if !applied && first.projection.hasSession {
                        applied = true
                        apply(first.projection.session)
                    }
                    if !first.fromCache {
                        seeded = false
                        if let existingDeferred = deferredTailProjection {
                            let merged = mergeSessionProjectionPage(existing: existingDeferred, incoming: first.projection, beforeItemSeq: 0)
                            let nextProj = merged.projection
                            if atEnd {
                                deferredTailProjection = nil
                                windowStart = nil
                                projection = nextProj
                            } else {
                                deferredTailProjection = nextProj
                            }
                            if canKeepConversation, (!nextProj.items.isEmpty || nextProj.hasSession) {
                                model.conversations.keep(sessionID, nextProj)
                            }
                        } else {
                            let merged = mergeSessionProjectionPage(existing: projection, incoming: first.projection, beforeItemSeq: 0)
                            let nextProj = merged.projection
                            let changed = projection == nil
                                || curSeq != nextProj.session.progress.lastEventSeq
                                || hasStaleStream
                                || projection?.items.count != nextProj.items.count
                                || projection?.hasEarlierItems != nextProj.hasEarlierItems
                                || projection?.session != nextProj.session
                            if merged.replacedDisjointTail && !atEnd {
                                // Keep the owner's scrolled-up reading window intact until they return to the end.
                                deferredTailProjection = nextProj
                            } else {
                                if merged.replacedDisjointTail && atEnd {
                                    windowStart = nil
                                }
                                if changed {
                                    projection = nextProj
                                }
                            }
                            if canKeepConversation, (!nextProj.items.isEmpty || nextProj.hasSession) {
                                model.conversations.keep(sessionID, nextProj)
                            }
                        }
                        following = true
                        failures = 0
                    } else {
                        if projection == nil || (projection?.items.isEmpty == true && !first.projection.items.isEmpty) {
                            projection = first.projection
                        }
                        // GetSession fell back to local cache because the machine could not be reached:
                        // retry GetSession once reachable instead of subscribing from a stale or zero seq.
                        throw APIError(code: "unavailable", message: "waiting for session from machine")
                    }
                }
                if seeded {
                    throw APIError(code: "unavailable", message: "waiting for session from machine")
                }
                let subscribeBase = deferredTailProjection ?? projection
                let afterSeq = (subscribeBase?.items.isEmpty == true) ? 0 : (subscribeBase?.session.progress.lastEventSeq ?? 0)
                let eventStream = api.subscribeSessionBatched(sessionID, afterSeq: afterSeq)
                defer { eventStream.cancel() }
                for try await batch in eventStream {
                    following = true
                    failures = 0
                    if let existingDeferred = deferredTailProjection {
                        let next = applySessionEventBatch(batch, to: existingDeferred)
                        if atEnd {
                            deferredTailProjection = nil
                            windowStart = nil
                            projection = next
                        } else {
                            deferredTailProjection = next
                        }
                    } else {
                        projection = applySessionEventBatch(batch, to: projection)
                    }
                    if let lastModeEv = batch.last(where: { $0.hasSession && $0.session.interactionMode != .unspecified }) {
                        plan = lastModeEv.session.interactionMode == .plan
                    }
                    // What came is on the page at once; what comes within the next moment is one change of the page,
                    // not one each. A reply is let out a row at a time (StreamingMarkdownText), slower than this, so
                    // it reads the same, and the page is laid out a dozen times a second instead of at every token.
                    try await Task.sleep(for: Self.streamPace)
                }
            } catch let e as APIError where e.code == "not_found" {
                // A shared session that went: its page says so (sharerGone).
                if !Task.isCancelled, sharer == nil {
                    model.path.removeAll { $0 == .session(sessionID) }
                    if case .session(let id) = model.root, id == sessionID { model.root = .overview }
                }
                return
            } catch {
                if projection == nil, let s = model.session(sessionID) {
                    apply(s)
                    projection = .with { $0.session = s }
                }
            }
            if following { failures = 0 }
            following = false
            guard !Task.isCancelled else { return }
            failures += 1
            await waitBeforeRetry(seconds: min(30, 1 << min(5, failures - 1)))
        }
    }

    private var reachable: Bool {
        guard let m = machine else { return true }
        return m.local || (model.status.relayConnected && m.online && m.unreachable.isEmpty)
    }

    private func apply(_ s: Session) {
        machineID = s.machineID
        projectID = s.projectID
        if s.hasModelSelection { selection = s.modelSelection }
        if s.runtimeMode != .unspecified { mode = s.runtimeMode }
        plan = s.interactionMode == .plan
        if s.maxRuntimeMode != .unspecified { ceiling = s.maxRuntimeMode }
    }

    private func loadBranches(keepCurrent: Bool = false) async {
        if !keepCurrent { branches = nil }
        let targetMachine = machineID
        let targetProject = projectID
        guard isNew, online, let path = projects(on: targetMachine).list.first(where: { $0.projectID == targetProject && $0.repo })?.path,
              let res = try? await model.api?.folders(machine: targetMachine, path: path), res.repo,
              targetMachine == machineID, targetProject == projectID else { return }
        let known = Set(([res.branch, res.defaultBranch] + res.branches).filter { !$0.isEmpty })
        let locked = res.dirty || busyInPlaceSession(model.sessions, machineID: targetMachine, projectID: targetProject) != nil
        branches = SessionBranches(current: res.branch, default: res.defaultBranch, all: res.branches, inWorktrees: res.worktreeBranches, dirty: res.dirty)
        if !place.base.isEmpty, !known.contains(place.base) {
            place.base = ""
            if !model.isDemo {
                SessionChoices.clearBranchBase(machine: targetMachine, project: targetProject)
            }
        }
        if !place.on.isEmpty, !known.contains(place.on) || ((locked || res.worktreeBranches.contains(place.on)) && place.on != res.branch) {
            place.on = ""
            if !model.isDemo {
                SessionChoices.setPendingCheckoutBranch(machine: targetMachine, project: targetProject, branch: "")
            }
        }
    }

    /// What the models to choose from depend on: an updated CLI may offer others.
    private var agentsStamp: String {
        machine?.status.agents.map { a in
            let models = a.models.map { "\($0.id)=\($0.efforts.joined(separator: "/"))" }.joined(separator: " ")
            return "\(a.name):\(a.available):\(a.loggedIn):\(a.disabled):\(a.version):\(models)"
        }.joined(separator: ",") ?? ""
    }

    private func loadProviders() async {
        let mid = effectiveMachineID
        let pid = effectiveProjectID
        guard !mid.isEmpty, let api = model.api else { return }
        // Another owner's session: the models its project allows, which a collaborator picks from (docs/collaboration-collaborator.md §3.3).
        if let shared = model.sharedSession(sessionID) {
            guard collaborates(shared.role), let list = try? await model.sessionModels(sessionID), mid == effectiveMachineID else { return }
            providersMachineID = mid
            providers = list
            return
        }
        var res: Hermesh_Session_V1_ListProvidersResponse?
        do {
            res = try await api.listProviders(machineID: mid, projectID: pid == scratchProject ? "" : pid)
            guard mid == effectiveMachineID, pid == effectiveProjectID else { return }
            if let res { SessionChoices.keepProviders(mid, res) }
            providersStale = false
        } catch {
            guard mid == effectiveMachineID, pid == effectiveProjectID else { return }
            res = SessionChoices.lastProviders(mid)
            providersStale = true
        }
        guard let res else { return }
        providersMachineID = mid
        providers = res.providers
        if res.maxRuntimeMode != .unspecified { ceiling = res.maxRuntimeMode }
        guard isNew else { return }
        // To Her: the model chosen on this page, else the last Her model chosen on this machine, else Her's default.
        let pr = findProject(machine: mid, project: pid)
        if selection.instanceID == herAgent && herAt != nil {
            if !userPickedHerMode, model.her.peekPermissionMode(mid) == nil, let probed = herProviderPermissionMode(res.providers) {
                mode = probed
            }
            selection = herSelection(providers: res.providers, machineID: mid, prev: selection)
        } else if let next = agentSelection(providers: res.providers, machineID: mid, projectID: pid, projectAgents: pr?.agents ?? [], prev: selection, askedAgent: pendingAgentID) {
            selection = next
        } else {
            selection = Hermesh_Session_V1_ModelSelection()
        }
        autoSelectHerIfNeeded()
    }

    private func continueFailedTurn(with next: Hermesh_Session_V1_ModelSelection? = nil, stayOnBranch: String? = nil) {
        guard !isNew, !retryingTurn, let api = model.api else { return }
        if let next, !recoveryProviders.contains(where: { $0.instanceID == next.instanceID }) { return }
        let prevSelection = selection
        if let next { selection = next }
        let chosen: Hermesh_Session_V1_ModelSelection? = next ?? (!prevSelection.instanceID.isEmpty ? prevSelection : nil)
        let failure = sessionFailure(currentSession)
        let fRun = failedRun
        let qRun = quotaRun
        let refRunID = (qRun ?? fRun)?.runID ?? ""
        let runTag = !refRunID.isEmpty ? refRunID : "\(currentSession?.progress.lastEventSeq ?? 0)"
        let targetSessionID = sessionID
        var r = Hermesh_Session_V1_DispatchMessageRequest()
        if next != nil, failure?.kind == .quota, let qRun {
            r.commandID = "continue-quota-\(qRun.runID)"
        } else if let stayOnBranch, !stayOnBranch.isEmpty {
            r.commandID = "retry-branch-\(runTag)-\(stayOnBranch)"
        } else {
            r.commandID = "retry-\(runTag)-\(chosen?.instanceID ?? "")-\(chosen?.model ?? "")"
        }
        r.sessionID = targetSessionID
        r.text = String(localized: "Continue the interrupted task.")
        r.locale = AppLocale.current
        if next == nil, let fRun, fRun.providerSessionID.isEmpty {
            r.attachments = fRun.attachments
        }
        r.intent = .auto
        if let chosen, !chosen.instanceID.isEmpty {
            r.modelSelection = chosen
        }
        r.runtimeMode = clamped
        r.interactionMode = plan ? .plan : .code
        retryingTurn = true
        Task {
            defer { if sessionID == targetSessionID { retryingTurn = false } }
            do {
                if let stayOnBranch, !stayOnBranch.isEmpty {
                    var u = Hermesh_Session_V1_UpdateSessionRequest()
                    u.commandID = "stay-branch-\(runTag)-\(stayOnBranch)"
                    u.sessionID = targetSessionID
                    u.workspaceBranch = stayOnBranch
                    let uRes = try await api.updateSession(u)
                    if uRes.hasSession { model.conversations.updateSession(uRes.session) }
                }
                let res = try await api.dispatchMessage(r)
                guard sessionID == targetSessionID else { return }
                if res.hasRun, res.run.hasModelSelection {
                    selection = res.run.modelSelection
                } else if let next {
                    selection = next
                }
                spoken += 1
            } catch {
                if sessionID == targetSessionID, next != nil {
                    selection = prevSelection
                }
                model.report(error)
            }
        }
    }

    private func send(explicitIntent: Hermesh_Session_V1_DispatchIntent? = nil) {
        if focused, let field = UIResponder.herFirst, (field as? UITextInput)?.markedTextRange != nil {
            focused = false
            _ = field.resignFirstResponder()
            Task { @MainActor in sendCommitted(explicitIntent: explicitIntent) }
            return
        }
        focused = false
        hideKeyboard()
        sendCommitted(explicitIntent: explicitIntent)
    }

    private func sendCommitted(explicitIntent: Hermesh_Session_V1_DispatchIntent? = nil) {
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty || !attached.isEmpty || (!isNew && quotesSendAlone(quotes)), let api = model.api else { return }
        if isNew && who == .her && !model.isDemo && !model.her.aiConsentAccepted {
            guard aiConsentPrompt == nil else { return }
            let entry = modelEntry(providers, selection)
            let slug = entry?.slug ?? selection.model
            let providerLabel = slug.split(separator: "/", maxSplits: 1).first.map(String.init)
            let modelLabel = entry?.name ?? (slug.isEmpty ? nil : slug)
            aiConsentPrompt = HerAIConsentPrompt(provider: providerLabel, model: modelLabel, allow: {
                model.her.aiConsentAccepted = true
                send(explicitIntent: explicitIntent)
            })
            return
        }
        let files = attached
        if isNew {
            do {
                var r = Hermesh_Session_V1_StartSessionRequest()
                r.commandID = UUID().uuidString
                r.machineID = machineID
                r.projectID = projectID
                r.initialPrompt = text
                r.locale = AppLocale.current
                r.attachments = files.map(\.ref)
                if !selection.instanceID.isEmpty { r.modelSelection = selection }
                r.runtimeMode = clamped
                r.interactionMode = plan ? .plan : .code
                if groupProject != nil {
                    r.workspace = groupInPlace ? .with { $0.mode = .inPlace } : .with { $0.mode = .worktree; $0.baseRef = place.base; $0.fromRemote = place.fromRemote }
                    if groupCanPick { r.memberProjectIds = groupRepos }
                } else {
                    r.workspace = projectID == scratchProject ? .with { $0.mode = .inPlace } : place.workspace(branches, switchLocked: inPlaceSwitchLocked)
                }
                let st = Starting(request: r, files: files)
                model.drafts.clear(ComposerDraftStore.newSessionKey)
                loadedDraftKey = "starting:\(st.request.commandID)"
                draft = ""
                attached = []
                starting = st
                Task { await begin(st, api) }
            }
            return
        }
        if text == "/rewind", files.isEmpty,
           let cur = currentSession, !cur.isHerConversation, cur.status != .archived, !cur.offlineQueued, online {
            let choices = rewindTurnChoices()
            if let latest = choices.first {
                model.drafts.clear(draftKey)
                draft = ""
                focused = false
                openRewindSheet(turn: latest.turn, text: latest.text, attachments: latest.attachments, turns: choices)
                return
            }
        }
        if let q = sideCommand(text), let s = currentSession, hasSide(s) {
            guard openSide() else { return }
            model.drafts.clear(draftKey)
            draft = ""
            attached = []
            if !q.isEmpty || !files.isEmpty {
                side.keyboard = false
                askSide(q, files.map(\.ref), api)
            }
            return
        }
        if let p = editingProposal {
            saveProposal(p, text: text, files: files)
            return
        }
        let targetKey = draftKey
        let modelDrafts = model.drafts
        modelDrafts.clear(targetKey)
        draft = ""
        attached = []
        let sentQuotes = quotes
        quotes = []
        spoken += 1
        // AUTO tries live steering on the machine and queues if the active provider cannot accept it.
        let queueByDefault = !online || (running && currentSession?.status != .waitingInput && !canLiveSteer)
        let defaultIntent: Hermesh_Session_V1_DispatchIntent = queueByDefault ? .queue : .auto
        var r = Hermesh_Session_V1_DispatchMessageRequest()
        r.commandID = UUID().uuidString
        r.sessionID = sessionID
        r.text = text
        r.locale = AppLocale.current
        r.attachments = files.map(\.ref)
        r.quotes = sentQuotes.map(\.messageQuote)
        r.intent = explicitIntent ?? defaultIntent
        if !selection.instanceID.isEmpty { r.modelSelection = selection }
        // The permission mode is the owner's: a collaborator's message runs with the session's (§3.3).
        r.runtimeMode = model.sharedSession(sessionID) != nil ? .unspecified : clamped
        r.interactionMode = plan ? .plan : .code
        let before = lastSend
        lastSend = Task {
            await before?.value
            do {
                let res = try await api.dispatchMessage(r)
                if res.queuedOffline || (res.hasRun && res.run.status == .queued) {
                    var next = projection ?? .init()
                    if res.hasSession { next.session = res.session }
                    if res.hasRun, !next.runs.contains(where: { $0.runID == res.run.runID }) {
                        next.runs.append(res.run)
                    }
                    projection = next
                    spoken += 1
                }
            } catch {
                model.report(error)
                if quotes.isEmpty { quotes = sentQuotes }
                let restored = modelDrafts.restore(ComposerDraft(text: text, attachments: files.map(\.ref)), for: targetKey)
                if loadedDraftKey == targetKey {
                    draft = restored.text
                    let store = SessionAttachmentStore.shared
                    let bySha = Dictionary(uniqueKeysWithValues: (files + attached).map { ($0.id, $0.picture) })
                    attached = restored.attachments.map { ref in
                        Attached(ref: ref, picture: bySha[ref.blobSha256] ?? (store.pictures[ref.blobSha256] ?? nil))
                    }
                }
            }
        }
    }

    /// Who wrote a message over its bubble (docs/collaboration-collaborator.md §3.4): a person
    /// the session is shared with, or its owner when it is shared with this one.
    private func messageByline(_ step: Step, _ bylines: [UInt64: Byline], me: String, shared: SharedSession?) -> MessageByline? {
        guard case .item(let item) = step, case .user(_, _, _, let asker, _, _, _, _, _) = item else { return nil }
        let owner = personName(shared?.sharer)
        if let b = bylines[item.seq] {
            if b.personID == me { return MessageByline(person: nil, text: "") }
            return MessageByline(person: model.person(b.personID, label: b.name), text: b.name)
        }
        if let shared, asker.isEmpty || asker == "owner" { return MessageByline(person: shared.sharer, text: owner) }
        return nil
    }

    /// Messages that wait for the owner (§3.2): everyone in the session sees them.
    private func proposalCards(_ proposals: [MessageProposal], s: Session, me: String, shared: SharedSession?) -> some View {
        let act = { (p: MessageProposal, call: @escaping (AppAPI) async throws -> Void) in
            guard let api = model.api else { return }
            proposalBusy = p.proposalID
            Task {
                defer { proposalBusy = "" }
                do { try await call(api) } catch { model.report(error) }
            }
        }
        let resolve = { (p: MessageProposal, send: Bool) in
            act(p) { api in
                _ = try await api.resolveProposal(.with {
                    $0.commandID = UUID().uuidString
                    $0.sessionID = s.sessionID
                    $0.proposalID = p.proposalID
                    $0.revision = p.revision
                    $0.send = send
                })
            }
        }
        let change = { (p: MessageProposal, c: Hermesh_Session_V1_UpdateProposalRequest.OneOf_Change) in
            act(p) { api in
                _ = try await api.updateProposal(.with {
                    $0.commandID = UUID().uuidString
                    $0.sessionID = s.sessionID
                    $0.proposalID = p.proposalID
                    $0.revision = p.revision
                    $0.change = c
                })
            }
        }
        return ProposalCards(
            proposals: proposals, me: me, isOwner: shared == nil, ownerName: personName(shared?.sharer),
            mode: s.effectiveRuntimeMode == .unspecified ? "" : runtimeModeName(s.effectiveRuntimeMode),
            sessionID: s.sessionID, machineID: s.machineID, sessionAgent: s.agent,
            sessionModel: s.hasModelSelection ? s.modelSelection : nil,
            sessionInteractionMode: s.interactionMode == .plan ? .plan : .code,
            quoting: quoting,
            person: { model.person($0, label: $1) }, busy: proposalBusy,
            act: ProposalActions(
                send: { resolve($0, true) },
                decline: { resolve($0, false) },
                edit: { p in
                    draft = p.text
                    let store = SessionAttachmentStore.shared
                    attached = p.attachments.map { Attached(ref: $0, picture: store.pictures[$0.blobSha256] ?? nil) }
                    quotes = p.quotes.map(QuoteDraft.init)
                    editingProposal = p
                    focused = true
                },
                withdraw: { change($0, .withdraw(true)) },
                acknowledge: { change($0, .acknowledge(true)) }
            )
        )
    }

    /// Saved as the next version of the same waiting message, where it was (§3.3).
    private func saveProposal(_ p: MessageProposal, text: String, files: [Attached]) {
        guard let api = model.api else { return }
        let key = draftKey
        let sentQuotes = quotes.map(\.messageQuote)
        proposalBusy = p.proposalID
        Task {
            defer { proposalBusy = "" }
            do {
                _ = try await api.updateProposal(.with {
                    $0.commandID = UUID().uuidString
                    $0.sessionID = sessionID
                    $0.proposalID = p.proposalID
                    $0.revision = p.revision
                    $0.edit = .with { $0.text = text; $0.attachments = files.map(\.ref); $0.quotes = sentQuotes }
                })
                model.drafts.clear(key)
                draft = ""
                attached = []
                quotes = []
                editingProposal = nil
            } catch {
                model.report(error)
            }
        }
    }

    private func codeActions(for s: Session) -> SessionCodeActions? {
        guard !s.sessionID.isEmpty, s.status != .archived, let api = model.api else { return nil }
        let sid = s.sessionID
        let mid = s.machineID
        return SessionCodeActions(
            sessionID: sid,
            runStream: { cmd in api.runCommand(sid, command: cmd, machineID: mid) },
            sendOutputToChat: { cmd, code, out, stopped in
                sendOutputToChat(sessionID: sid, command: cmd, exitCode: code, output: out, stopped: stopped)
            }
        )
    }

    private func sendOutputToChat(sessionID sid: String, command: String, exitCode: Int32, output: String, stopped: Bool) {
        guard !sid.isEmpty, currentSession?.status != .archived, let api = model.api else { return }
        let cleanOut = stripTerminalEscapes(output).trimmingCharacters(in: .whitespacesAndNewlines)
        let capped: String = if cleanOut.count > 12_000 {
            "\(cleanOut.prefix(6_000))\n...[truncated]...\n\(cleanOut.suffix(6_000))"
        } else {
            cleanOut
        }
        let header = stopped
            ? String(localized: "Command stopped manually; output so far:")
            : String(localized: "Command result (exit code \(Int(exitCode))):")
        let bodyText = capped.isEmpty
            ? "\(header)\n```bash\n\(command)\n```\n\(String(localized: "(no output)"))"
            : "\(header)\n```bash\n\(command)\n```\n```text\n\(capped)\n```"
        spoken += 1
        var r = Hermesh_Session_V1_DispatchMessageRequest()
        r.commandID = UUID().uuidString
        r.sessionID = sid
        r.text = bodyText
        r.locale = AppLocale.current
        r.intent = .queue
        if !selection.instanceID.isEmpty { r.modelSelection = selection }
        r.runtimeMode = clamped
        r.interactionMode = plan ? .plan : .code
        let before = lastSend
        lastSend = Task {
            await before?.value
            do {
                let res = try await api.dispatchMessage(r)
                if sid == sessionID, res.queuedOffline || (res.hasRun && res.run.status == .queued) {
                    var next = projection ?? .init()
                    if res.hasSession { next.session = res.session }
                    if res.hasRun, !next.runs.contains(where: { $0.runID == res.run.runID }) {
                        next.runs.append(res.run)
                    }
                    projection = next
                    spoken += 1
                }
            } catch {
                model.report(error)
            }
        }
    }

    /// The branch card's delivery actions: the agent gets the text as an ordinary message; the draft stays as it is.
    private func askAgent(_ text: String) {
        guard !isNew, currentSession?.status != .archived, let api = model.api else { return }
        let sid = sessionID
        spoken += 1
        var r = Hermesh_Session_V1_DispatchMessageRequest()
        r.commandID = UUID().uuidString
        r.sessionID = sid
        r.text = text
        r.locale = AppLocale.current
        // AUTO tries live steering on the machine and queues if the active provider cannot accept it.
        r.intent = online ? .auto : .queue
        if !selection.instanceID.isEmpty { r.modelSelection = selection }
        r.runtimeMode = clamped
        r.interactionMode = plan ? .plan : .code
        let before = lastSend
        lastSend = Task {
            await before?.value
            do {
                let res = try await api.dispatchMessage(r)
                if sid == sessionID, res.queuedOffline || (res.hasRun && res.run.status == .queued) {
                    var next = projection ?? .init()
                    if res.hasSession { next.session = res.session }
                    if res.hasRun, !next.runs.contains(where: { $0.runID == res.run.runID }) {
                        next.runs.append(res.run)
                    }
                    projection = next
                    spoken += 1
                }
            } catch {
                model.report(error)
            }
        }
    }

    /// Starts the session: once its machine answers (or the core keeps it for a machine offline), its page opens with the
    /// message already in it; refused, the message stays with why. The same command id each time, so a retry after an
    /// answer lost on the way makes no second session.
    private func begin(_ st: Starting, _ api: AppAPI) async {
        sending = true
        defer { sending = false }
        let began = Date.now
        do {
            if st.request.modelSelection.instanceID == herAgent {
                await herModeTask?.value
            }
            let res = try await api.startSession(st.request)
            // An agent's choices are kept for the next session; Her's stay hers (NewSessionWho).
            if st.request.modelSelection.instanceID == herAgent {
                NewSessionWho.remember(.her, persistent: !model.isDemo)
                HerSwitchHintStore.markSeen(persistent: !model.isDemo)
            } else {
                if herTipShownThisVisit {
                    HerSwitchHintStore.recordIgnoredSend(persistent: !model.isDemo)
                }
                let pr = findProject(machine: st.request.machineID, project: st.request.projectID)
                let canWt = pr?.repo == true || pr?.workspace == .worktree
                let isWt = st.request.workspace.mode == .worktree
                SessionChoices.clearPendingCheckoutBranch(machine: st.request.machineID, project: st.request.projectID)
                if !model.isDemo {
                    NewSessionWho.remember(.agent, persistent: true)
                    SessionChoices.remember(
                        machine: st.request.machineID,
                        project: st.request.projectID,
                        selection: selection,
                        mode: clamped,
                        worktree: canWt ? isWt : nil,
                        base: canWt && isWt ? place.base : nil,
                        fromRemote: canWt && isWt ? place.fromRemote : nil
                    )
                }
            }
            // "Sending…", once shown (at 400 ms), stays half a second.
            let took = Date.now.timeIntervalSince(began)
            if took > 0.4 && took < 0.9 { try? await Task.sleep(for: .seconds(0.9 - took)) }
            let id = res.session.sessionID
            model.drafts.move(from: "starting:\(st.request.commandID)", to: ComposerDraftStore.key(sessionID: id))
            model.noteStarted(res.session)
            if !res.session.isHerConversation {
                model.conversations.keep(id, startedProjection(res, st))
                model.seededSessions.insert(id)
            }
            starting = nil
            model.open(.session(id))
        } catch {
            guard starting?.request.commandID == st.request.commandID else { return }
            starting?.refused = (error as? APIError)?.message ?? error.localizedDescription
        }
    }

    private func retryStart() {
        guard var st = starting, let api = model.api else { return }
        st.refused = nil
        starting = st
        Task { await begin(st, api) }
    }

    private func editStart() {
        guard let st = starting else { return }
        let cmdKey = "starting:\(st.request.commandID)"
        model.drafts.restore(ComposerDraft(text: st.request.initialPrompt, attachments: st.files.map(\.ref)), for: ComposerDraftStore.newSessionKey)
        model.drafts.move(from: cmdKey, to: ComposerDraftStore.newSessionKey)
        starting = nil
        loadedDraftKey = nil
        loadDraftIfNeeded(for: ComposerDraftStore.newSessionKey)
    }

    /// What the session's page shows until it reads the session: the session, its first run, and the message in it.
    private func startedProjection(_ res: Hermesh_Session_V1_StartSessionResponse, _ st: Starting) -> Hermesh_Session_V1_SessionProjection {
        var p = Hermesh_Session_V1_SessionProjection()
        p.session = res.session
        p.session.progress.lastEventSeq = 0
        if res.hasInitialRun { p.runs = [res.initialRun] }
        p.items = [.with {
            $0.itemID = "starting"
            $0.sessionID = res.session.sessionID
            $0.runID = res.initialRun.runID
            $0.seq = 1
            $0.kind = .userMessage
            $0.status = "completed"
            $0.text = st.request.initialPrompt
            $0.attachments = st.request.attachments
            $0.createdAt = .init(date: st.at)
        }]
        return p
    }

    private func stop() {
        Task { _ = try? await model.api?.interrupt(sessionID) }
    }

    private func checkpointBeforeTurn(_ turn: Int) -> Hermesh_Session_V1_Checkpoint? {
        let maxOrd = UInt32(max(0, turn - 1))
        var best: Hermesh_Session_V1_Checkpoint?
        for cp in activeProjection?.checkpoints ?? [] where cp.runOrdinal <= maxOrd {
            if best == nil || cp.runOrdinal >= best!.runOrdinal {
                best = cp
            }
        }
        return best
    }

    // MARK: Quoting (docs/message-select-reply.md)

    /// The agent, as quotes name it.
    private var agentLabel: String { currentSession.map { agentTitle($0.agent) } ?? "" }

    /// What the rows' quoting turns on: kept in step with SessionQuoting when it changes, not at each layout.
    private var quotingState: [String] {
        let s = currentSession
        let can = !isNew && s?.status != .archived && (machine?.status.abilities.contains("session_quotes") ?? false)
        return [agentLabel, "\(can)", "\(s.map(hasSide) ?? false)", "\(activeProjection?.items.count ?? 0)"] + quotes.map { "\($0.ref)\u{0}\($0.mark)\u{0}\($0.text)" }
    }

    /// The rows' quoting, from the page's state: Reply and 标记 where the machine takes quotes and the session can be
    /// written to (Copy always), the words marked in each message, and what Reply, 标记 and a quote's tap do.
    private func syncQuoting() {
        let items = activeProjection?.items ?? []
        let can = !isNew && currentSession?.status != .archived && (machine?.status.abilities.contains("session_quotes") ?? false)
        var marks: [UInt64: [String]] = [:]
        for q in quotes where q.mark {
            if let seq = items.first(where: { $0.itemID == q.ref })?.seq { marks[transcriptRowSeq(seq), default: []].append(q.text) }
        }
        if quoting.name != agentLabel { quoting.name = agentLabel }
        if quoting.canQuote != can { quoting.canQuote = can }
        let canAsk = can && currentSession.map(hasSide) ?? false
        if quoting.canAskAside != canAsk { quoting.canAskAside = canAsk }
        quoting.aside = { q in
            guard openSide() else { return }
            side.quotes = [q]
            side.keyboard = true
        }
        if quoting.marks != marks { quoting.marks = marks }
        quoting.itemID = { row in transcriptItemSeq(row).flatMap { seq in items.first { $0.seq == seq }?.itemID } }
        quoting.reply = { q in
            withAnimation(.snappy(duration: 0.22)) { quotes = adding(q, to: quotes) }
            focused = true
        }
        quoting.mark = { q in marking = q }
        quoting.show = { q in showQuoted(q) }
    }

    /// 标记's sheet done: the mark kept with what was written about it, or what was written changed.
    private func keepMark(_ q: QuoteDraft, note: String) {
        if let i = quotes.firstIndex(where: { $0.id == q.id }) {
            quotes[i].note = note
            quotes[i].mark = true
        } else {
            var m = q
            m.note = note
            m.mark = true
            withAnimation(.snappy(duration: 0.22)) { quotes = adding(m, to: quotes) }
        }
    }

    /// The message a sent quote quotes, brought into view, its words washed a moment; one no longer read here says so.
    private func showQuoted(_ q: QuoteDraft) {
        if q.side { return _ = openSide() }
        let steps = renderCache.resolve(activeProjection, sessionID: sessionID).steps
        guard let item = activeProjection?.items.first(where: { $0.itemID == q.ref }).map({ transcriptRowSeq($0.seq) }),
              let i = steps.firstIndex(where: { $0.id == item }) else {
            return model.show(String(localized: "The message this replies to isn’t here anymore"))
        }
        let start = windowStart ?? max(0, steps.count - Self.initialStepWindow)
        if i < start { windowStart = max(0, i - 2) }
        atEnd = false
        Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(60))
            withAnimation(still ? nil : .smooth(duration: 0.35)) { position.scrollTo(id: steps[i].id, anchor: .center) }
            quoting.flash = SessionQuoteFlash(seq: item, text: q.text)
            try? await Task.sleep(for: .milliseconds(1600))
            if quoting.flash?.seq == item { withAnimation(.easeOut(duration: 0.5)) { quoting.flash = nil } }
        }
    }

    // MARK: The side chat (docs/side-chat.md)

    private var side: SideChatState { SideChatState.of(sessionID) }

    /// The owner's only, beside an agent that can answer in one: until the machine's agents are read, it is taken to be
    /// one that can. A machine from before side chats says it needs an update.
    private func hasSide(_ s: Session) -> Bool {
        guard !isNew, sharer == nil, model.sharedSession(sessionID) == nil, !s.isHerConversation, !s.offlineQueued else { return false }
        if s.status == .archived { return s.sideChat.turnCount > 0 }
        let agent = providerInstance(providers, s.modelSelection.instanceID.isEmpty ? s.agent : s.modelSelection.instanceID)
        return !sideReady || agent == nil || agent?.capabilities.sideChat == true
    }

    private var sideReady: Bool { machine?.status.abilities.contains("side_chat") == true }

    @discardableResult private func openSide() -> Bool {
        guard sideReady else {
            model.show(String(localized: "Hermesh on \(model.machineName(effectiveMachineID)) needs an update before it can have side chats"))
            return false
        }
        focused = false
        hideKeyboard()
        syncSide()
        side.keyboard = currentSession?.sideChat.turnCount == 0
        if model.wide != nil {
            let files = model.sessionFiles.model(sessionID, api: model.api)
            files.panelOpen = false
            files.panelMax = false
            files.panelDrawer = false
            if showingBackgroundTasks { closeBackgroundTasks() }
        }
        side.covering = model.wide == nil
        showingSide = true
        return true
    }

    private func askSide(_ text: String, _ files: [Hermesh_Session_V1_AttachmentRef], _ api: AppAPI) {
        Task {
            do {
                try await side.ask(text, attachments: files, api: api)
            } catch {
                side.unsent = text
                side.report(error, model)
            }
        }
    }

    /// What the side chat shows of this session: kept in step when it changes, not at each layout.
    private var sideShows: [String] {
        guard let s = currentSession else { return [] }
        let c = s.sideChat
        return ["\(s.status)", s.pendingRequestID, s.modelSelection.instanceID, s.modelSelection.model, c.sessionID, "\(c.status)", "\(c.turnCount)", "\(c.seenTurns)",
                "\(providers.count)", providersMachineID, "\(hasSide(s))"]
    }

    private func syncSide() {
        guard !isNew, let s = currentSession else { return }
        if !hasSide(s) { showingSide = false }
        let side = side
        side.main = s
        side.providers = providers
        side.projectAgents = projects(on: effectiveMachineID).list.first { $0.projectID == effectiveProjectID }?.agents ?? []
        side.close = { showingSide = false }
        // Its files are the session's: opened over the session, where the sheet would hide them.
        side.openURL = { url in
            if model.wide == nil { showingSide = false }
            return rowActions.openURL(url)
        }
        side.quoting.show = { q in
            if model.wide == nil { showingSide = false }
            showQuoted(q)
        }
        // An answer goes back as a quote the owner adds to; a question of their own, as words to send.
        side.quoting.bring = { row, own, text in
            if model.wide == nil { showingSide = false }
            if own {
                draft = draft.isEmpty ? text : draft + "\n" + text
            } else {
                quotes = adding(QuoteDraft(ref: side.quoting.itemID(row) ?? "", own: false, text: text, partial: false, side: true), to: quotes)
            }
            focused = true
        }
    }

    private func rewindTurnChoices() -> [RewindTurnOption] {
        let steps = renderCache.resolve(activeProjection, sessionID: sessionID).steps
        var list: [RewindTurnOption] = []
        for step in steps {
            if case .item(.user(_, let text, _, _, let atts, let steered, _, let turn, _)) = step,
               !steered, turn > 0 {
                let cp = checkpointBeforeTurn(turn)
                list.append(RewindTurnOption(
                    turn: turn,
                    text: text,
                    attachments: atts,
                    checkpointID: cp?.checkpointID ?? "",
                    hasGitCheckpoint: cp != nil
                ))
            }
        }
        return list.reversed()
    }

    private func openRewindSheet(turn: Int, text: String, attachments: [Hermesh_Session_V1_AttachmentRef], turns: [RewindTurnOption] = []) {
        guard !sessionID.isEmpty, let s = currentSession else { return }
        focused = false
        let cp = checkpointBeforeTurn(turn)
        let curDraft = model.drafts.draft(for: ComposerDraftStore.key(sessionID: sessionID))
        let hasDraft = !curDraft.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !curDraft.attachments.isEmpty
        rewindTarget = RewindSheetTarget(
            sessionID: sessionID,
            machineID: s.machineID,
            turn: turn,
            turns: turns,
            text: text,
            attachments: attachments,
            checkpointID: cp?.checkpointID ?? "",
            hasGitCheckpoint: cp != nil,
            activeBgCount: activeBgTasks.count,
            running: running,
            hasDraft: hasDraft
        )
    }

    private func handleRewindCompleted(mode: Hermesh_Session_V1_RewindMode, text: String, attachments: [Hermesh_Session_V1_AttachmentRef]) {
        let sid = sessionID
        let mid = effectiveMachineID
        Task {
            if let api = model.api, let res = try? await api.getSession(sid, machineID: mid, itemLimit: Self.pageItemLimit) {
                deferredTailProjection = nil
                projection = res.projection
                model.conversations.keep(sid, res.projection)
            }
        }
        guard mode != .codeOnly else { return }
        let key = ComposerDraftStore.key(sessionID: sid)
        model.drafts.save(ComposerDraft(text: text, attachments: attachments), for: key)
        loadedDraftKey = nil
        loadDraftIfNeeded(for: key)
        focused = true
    }

    private func forkFromTurn(turn: Int, text: String, attachments: [Hermesh_Session_V1_AttachmentRef]) {
        guard !sessionID.isEmpty, let api = model.api else { return }
        let sid = sessionID
        focused = false
        Task {
            do {
                var req = Hermesh_Session_V1_ForkSessionRequest()
                req.sourceSessionID = sid
                req.beforeRunOrdinal = UInt32(turn)
                let res = try await api.forkSession(req)
                if res.hasSession {
                    let newID = res.session.sessionID
                    model.drafts.save(ComposerDraft(text: text, attachments: attachments), for: ComposerDraftStore.key(sessionID: newID))
                    model.noteStarted(res.session)
                    model.open(.session(newID))
                }
            } catch {
                model.report(error)
            }
        }
    }

    private func stopBackgroundTask(_ taskID: String = "") {
        Task {
            do {
                guard let res = try await model.api?.stopBackgroundTask(sessionID, taskID: taskID) else { return }
                if var cur = activeProjection {
                    var stoppedByID = Dictionary(uniqueKeysWithValues: res.stoppedTasks.map { ($0.taskID, $0) })
                    let stoppedItems = Set(res.stoppedTasks.map(\.itemID).filter { !$0.isEmpty })
                    for idx in cur.backgroundTasks.indices {
                        if let hit = stoppedByID.removeValue(forKey: cur.backgroundTasks[idx].taskID) {
                            cur.backgroundTasks[idx] = hit
                        }
                    }
                    for bt in res.stoppedTasks where stoppedByID[bt.taskID] != nil {
                        cur.backgroundTasks.append(bt)
                    }
                    if !stoppedItems.isEmpty {
                        for idx in cur.items.indices where stoppedItems.contains(cur.items[idx].itemID) && cur.items[idx].status == "running" {
                            cur.items[idx].streaming = false
                            cur.items[idx].status = "interrupted"
                        }
                    }
                    if res.hasSession { cur.session = res.session }
                    projection = cur
                    bgPanelState.tasks = backgroundTasks(of: cur)
                    model.conversations.keep(sessionID, cur)
                }
            } catch { model.report(error) }
        }
    }

    private func update(_ build: (inout Hermesh_Session_V1_UpdateSessionRequest) -> Void) {
        var r = Hermesh_Session_V1_UpdateSessionRequest()
        r.commandID = UUID().uuidString
        r.sessionID = sessionID
        build(&r)
        Task {
            do {
                let res = try await model.api?.updateSession(r)
                if let s = res?.session, projection != nil { projection?.session = s }
            } catch { model.report(error) }
        }
    }

    private func respondNow(_ req: Hermesh_Session_V1_RuntimeRequest, _ build: (inout Hermesh_Session_V1_RespondRuntimeRequestRequest) -> Void) async {
        if let s = projection?.session, s.sessionID == sessionID, s.pendingRequestID != req.requestID {
            spoken += 1
            return
        }
        var r = Hermesh_Session_V1_RespondRuntimeRequestRequest()
        r.commandID = UUID().uuidString
        r.sessionID = sessionID
        r.requestID = req.requestID
        build(&r)
        do {
            _ = try await model.api?.respondRuntimeRequest(r)
            spoken += 1
        } catch {
            if let apiErr = error as? APIError,
               apiErr.code == "failed_precondition",
               apiErr.message.localizedCaseInsensitiveContains("already resolved") {
                spoken += 1
                return
            }
            model.report(error)
        }
    }

    private func manage(_ run: Hermesh_Session_V1_Run, _ op: Hermesh_Session_V1_QueueOperation) {
        guard !managingRuns.contains(run.runID), !batchManagingQueue, let api = model.api else { return }
        var r = Hermesh_Session_V1_ManageQueueRequest()
        r.commandID = UUID().uuidString
        r.sessionID = sessionID
        r.runID = run.runID
        r.operation = op
        managingRuns.insert(run.runID)
        Task {
            defer { managingRuns.remove(run.runID) }
            do {
                let res = try await api.manageQueue(r)
                if op == .promoteToSteer { spoken += 1 }
                reconcileQueueResponse(res)
            } catch {
                model.report(error)
            }
        }
    }

    private func editQueuedRun(_ run: Hermesh_Session_V1_Run, text: String) async -> Bool {
        guard !managingRuns.contains(run.runID), !batchManagingQueue, let api = model.api else { return false }
        var r = Hermesh_Session_V1_ManageQueueRequest()
        r.commandID = UUID().uuidString
        r.sessionID = sessionID
        r.runID = run.runID
        r.operation = .edit
        r.text = text
        r.attachments = run.attachments
        managingRuns.insert(run.runID)
        defer { managingRuns.remove(run.runID) }
        do {
            let res = try await api.manageQueue(r)
            reconcileQueueResponse(res)
            return true
        } catch {
            model.report(error)
            return false
        }
    }

    private func moveQueuedRunUp(_ run: Hermesh_Session_V1_Run, beforeRunID: String) {
        guard !managingRuns.contains(run.runID), !batchManagingQueue, let api = model.api else { return }
        var r = Hermesh_Session_V1_ManageQueueRequest()
        r.commandID = UUID().uuidString
        r.sessionID = sessionID
        r.runID = run.runID
        r.beforeRunID = beforeRunID
        r.operation = .reorder
        managingRuns.insert(run.runID)
        Task {
            defer { managingRuns.remove(run.runID) }
            do {
                let res = try await api.manageQueue(r)
                reconcileQueueResponse(res)
            } catch {
                model.report(error)
            }
        }
    }

    private func withdrawQueuedRun(_ run: Hermesh_Session_V1_Run) {
        guard !managingRuns.contains(run.runID), !batchManagingQueue, let api = model.api else { return }
        let savedText = run.prompt
        let savedAtts = run.attachments
        let savedSel = run.hasModelSelection ? run.modelSelection : selection
        let savedMode = run.runtimeMode != .unspecified ? run.runtimeMode : clamped
        let savedInter = run.interactionMode != .unspecified ? run.interactionMode : (plan ? .plan : .code)
        let sid = sessionID
        var r = Hermesh_Session_V1_ManageQueueRequest()
        r.commandID = UUID().uuidString
        r.sessionID = sid
        r.runID = run.runID
        r.operation = .cancel
        managingRuns.insert(run.runID)
        Task {
            defer { managingRuns.remove(run.runID) }
            do {
                let res = try await api.manageQueue(r)
                reconcileQueueResponse(res)
                model.show(String(localized: "Withdrawn")) {
                    requeueWithdrawn(sessionID: sid, text: savedText, attachments: savedAtts,
                                     modelSelection: savedSel, runtimeMode: savedMode, interactionMode: savedInter)
                }
            } catch {
                model.report(error)
            }
        }
    }

    private func requeueWithdrawn(
        sessionID sid: String,
        text: String,
        attachments: [Hermesh_Session_V1_AttachmentRef],
        modelSelection: Hermesh_Session_V1_ModelSelection,
        runtimeMode: Hermesh_Identity_V1_RuntimeMode,
        interactionMode: Hermesh_Session_V1_InteractionMode
    ) {
        guard let api = model.api else { return }
        var r = Hermesh_Session_V1_DispatchMessageRequest()
        r.commandID = UUID().uuidString
        r.sessionID = sid
        r.text = text
        r.locale = AppLocale.current
        r.attachments = attachments
        r.intent = .queue
        if !modelSelection.instanceID.isEmpty { r.modelSelection = modelSelection }
        r.runtimeMode = runtimeMode
        r.interactionMode = interactionMode
        Task {
            do {
                let res = try await api.dispatchMessage(r)
                if sid == sessionID, res.queuedOffline || (res.hasRun && res.run.status == .queued) {
                    var next = projection ?? .init()
                    if res.hasSession { next.session = res.session }
                    if res.hasRun, !next.runs.contains(where: { $0.runID == res.run.runID }) {
                        next.runs.append(res.run)
                    }
                    projection = next
                    spoken += 1
                }
            } catch {
                model.report(error)
            }
        }
    }

    private func combinedQueuePayload(_ runs: [Hermesh_Session_V1_Run]) -> (text: String, attachments: [Hermesh_Session_V1_AttachmentRef]) {
        let joinedText = runs
            .map { $0.prompt.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
            .joined(separator: "\n")
        var seen = Set<String>()
        var combinedAtts: [Hermesh_Session_V1_AttachmentRef] = []
        for att in runs.flatMap(\.attachments) where seen.insert(att.blobSha256).inserted {
            combinedAtts.append(att)
        }
        return (joinedText, combinedAtts)
    }

    private func mergeQueuedRuns(_ runs: [Hermesh_Session_V1_Run]) {
        guard runs.count >= 2, !batchManagingQueue, managingRuns.isEmpty, let api = model.api else { return }
        let first = runs[0]
        let rest = Array(runs.dropFirst())
        let merged = combinedQueuePayload(runs)
        batchManagingQueue = true
        Task {
            defer { batchManagingQueue = false }
            do {
                var editReq = Hermesh_Session_V1_ManageQueueRequest()
                editReq.commandID = UUID().uuidString
                editReq.sessionID = sessionID
                editReq.runID = first.runID
                editReq.operation = .edit
                editReq.text = merged.text
                editReq.attachments = merged.attachments
                var latest = try await api.manageQueue(editReq)
                for r in rest {
                    var cancelReq = Hermesh_Session_V1_ManageQueueRequest()
                    cancelReq.commandID = UUID().uuidString
                    cancelReq.sessionID = sessionID
                    cancelReq.runID = r.runID
                    cancelReq.operation = .cancel
                    if let nextRes = try? await api.manageQueue(cancelReq) {
                        latest = nextRes
                    }
                }
                reconcileQueueResponse(latest)
                model.show(String(localized: "Merged into one message"))
            } catch {
                model.report(error)
            }
        }
    }

    private func reconcileOfflineQueue(_ queued: [Hermesh_Session_V1_Run], machineID: String) async {
        guard queued.contains(where: { $0.runID.hasPrefix("offline_") }), let api = model.api else { return }
        let sid = sessionID
        var delay = 1
        while !Task.isCancelled {
            if let outbox = try? await api.listOutbox(machineID: machineID) {
                guard !Task.isCancelled, sid == sessionID else { return }
                // Only remove IDs present before the lookup. A new send may have arrived meanwhile.
                let expired = expiredOfflineRunIDs(queued: queued, outbox: outbox)
                if !expired.isEmpty {
                    projection?.runs.removeAll { expired.contains($0.runID) }
                    deferredTailProjection?.runs.removeAll { expired.contains($0.runID) }
                    return
                }
            }
            try? await Task.sleep(for: .seconds(delay))
            delay = min(delay * 2, 15)
        }
    }

    private func steerAllQueuedRuns(_ runs: [Hermesh_Session_V1_Run]) {
        guard !runs.isEmpty, !batchManagingQueue, managingRuns.isEmpty, let api = model.api else { return }
        let allOwner = runs.allSatisfy { queuedRunSender(of: projection, run: $0) == nil }
        let first = runs[0]
        let rest = Array(runs.dropFirst())
        let merged = combinedQueuePayload(runs)
        batchManagingQueue = true
        Task {
            defer { batchManagingQueue = false }
            do {
                if !allOwner {
                    var latest = Hermesh_Session_V1_ManageQueueResponse()
                    for r in runs {
                        var promoteReq = Hermesh_Session_V1_ManageQueueRequest()
                        promoteReq.commandID = UUID().uuidString
                        promoteReq.sessionID = sessionID
                        promoteReq.runID = r.runID
                        promoteReq.operation = .promoteToSteer
                        latest = try await api.manageQueue(promoteReq)
                    }
                    spoken += 1
                    reconcileQueueResponse(latest)
                    return
                }
                if !rest.isEmpty {
                    var editReq = Hermesh_Session_V1_ManageQueueRequest()
                    editReq.commandID = UUID().uuidString
                    editReq.sessionID = sessionID
                    editReq.runID = first.runID
                    editReq.operation = .edit
                    editReq.text = merged.text
                    editReq.attachments = merged.attachments
                    _ = try await api.manageQueue(editReq)
                    for r in rest {
                        var cancelReq = Hermesh_Session_V1_ManageQueueRequest()
                        cancelReq.commandID = UUID().uuidString
                        cancelReq.sessionID = sessionID
                        cancelReq.runID = r.runID
                        cancelReq.operation = .cancel
                        _ = try? await api.manageQueue(cancelReq)
                    }
                }
                var promoteReq = Hermesh_Session_V1_ManageQueueRequest()
                promoteReq.commandID = UUID().uuidString
                promoteReq.sessionID = sessionID
                promoteReq.runID = first.runID
                promoteReq.operation = .promoteToSteer
                let res = try await api.manageQueue(promoteReq)
                spoken += 1
                reconcileQueueResponse(res)
            } catch {
                model.report(error)
            }
        }
    }

    private func resumeHeldQueue() {
        guard !batchManagingQueue, managingRuns.isEmpty, let api = model.api else { return }
        batchManagingQueue = true
        Task {
            defer { batchManagingQueue = false }
            do {
                var r = Hermesh_Session_V1_ManageQueueRequest()
                r.commandID = UUID().uuidString
                r.sessionID = sessionID
                r.operation = .resumeQueue
                let res = try await api.manageQueue(r)
                spoken += 1
                reconcileQueueResponse(res)
            } catch {
                model.report(error)
            }
        }
    }

    private func reconcileQueueResponse(_ res: Hermesh_Session_V1_ManageQueueResponse) {
        guard var cur = projection else { return }
        let prevSeq = cur.session.progress.lastEventSeq
        let resSeq = res.session.progress.lastEventSeq
        if resSeq > 0, prevSeq >= resSeq, !res.session.offlineQueued, !cur.session.offlineQueued {
            return
        }
        var stillQueued = Dictionary(uniqueKeysWithValues: res.queuedRuns.map { ($0.runID, $0) })
        let shown = Set(cur.items.filter { $0.kind == .userMessage }.map(\.runID))
        let activeID = res.hasSession ? res.session.activeRunID : cur.session.activeRunID
        for idx in cur.runs.indices {
            let rid = cur.runs[idx].runID
            if let q = stillQueued.removeValue(forKey: rid) {
                cur.runs[idx] = q
            } else if cur.runs[idx].status == .queued, !shown.contains(rid), rid != activeID {
                cur.runs[idx].status = .cancelled
            }
        }
        for q in res.queuedRuns where stillQueued[q.runID] != nil {
            cur.runs.append(q)
        }
        if res.hasSession { cur.session = res.session }
        projection = cur
    }
}

/// A new session's first message on its way: what was asked, the files with it, when, and why it was refused if it was.
private struct Starting {
    let request: Hermesh_Session_V1_StartSessionRequest
    let files: [Attached]
    let at = Date.now
    var refused: String?
}

extension SessionPage {
    /// A file in the box, before it is sent: a picture large, with the box's other pictures; a page, Markdown or code on
    /// its page. Its bytes are on this iPhone already.
    fileprivate func openAttached(_ a: Attached) {
        focused = false
        hideKeyboard()
        let store = SessionAttachmentStore.shared
        let hasPic = { (x: Attached) in (x.picture ?? (store.pictures[x.id] ?? nil)) != nil }
        if hasPic(a) {
            let pictures = attached.filter(hasPic)
            boxLightbox = SessionLightboxPresentation(sessionID: sessionID, machineID: effectiveMachineID, run: "", items: pictures.map { .attachment($0.ref) },
                                                      initialIndex: pictures.firstIndex { $0.id == a.id } ?? 0)
        } else if attachmentOpensInApp(a.ref) {
            model.path.append(.sessionAttachment(sessionID, effectiveMachineID, a.ref))
        }
    }
}

private struct Attached: Identifiable {
    let ref: Hermesh_Session_V1_AttachmentRef
    let picture: UIImage?
    var id: String { ref.blobSha256 }
}

struct SessionBranches: Equatable {
    var current: String
    var `default`: String
    var all: [String]
    var inWorktrees: [String]
    var dirty = false
}

struct SessionPlace: Equatable {
    var worktree = true
    var base = ""
    var on = ""
    var fromRemote = false

    init(worktree: Bool = true, base: String = "", on: String = "", fromRemote: Bool = false) {
        self.worktree = worktree
        self.base = base
        self.on = on
        self.fromRemote = fromRemote
    }

    func chosen(_ b: SessionBranches, switchLocked: Bool = false) -> String {
        worktree ? (base.isEmpty ? (b.default.isEmpty ? b.current : b.default) : base) : ((switchLocked || on.isEmpty) ? b.current : on)
    }

    func workspace(_ b: SessionBranches?, switchLocked: Bool = false) -> Hermesh_Session_V1_WorkspaceStrategy {
        .with {
            if worktree {
                $0.mode = .worktree
                $0.baseRef = base.isEmpty ? b?.default ?? "" : base
                $0.fromRemote = fromRemote
            } else {
                $0.mode = .inPlace
                if !switchLocked, !on.isEmpty, on != b?.current { $0.branch = on }
            }
        }
    }
}

private struct SessionProjectPicker: View {
    let title: String
    let selected: String
    let projects: [Project]
    let heading: String
    let online: Bool
    let onPick: (String) -> Void
    let onAdd: () -> Void
    @State private var open = false

    var body: some View {
        Button { open = true } label: {
            Text(verbatim: title).lineLimit(1).underline(color: .secondary)
        }
        .tint(.primary)
        .popover(isPresented: $open) {
            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    Text(verbatim: heading)
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.secondary)
                        .padding(.vertical, 8)
                    ForEach(projects, id: \.projectID) { p in
                        row(p.projectID, title: p.projectID, detail: p.isGroup ? String(localized: "Project group of \(p.members.count) repositories") : p.path)
                            .accessibilityIdentifier("project-\(p.projectID)")
                    }
                    row(scratchProject, title: String(localized: "Temporary Workspace"))
                        .accessibilityIdentifier("project-scratch")
                    Divider()
                    Button {
                        open = false
                        onAdd()
                    } label: {
                        Label("Add Project…", systemImage: "plus")
                            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                            .contentShape(Rectangle())
                    }
                    .disabled(!online)
                    .accessibilityIdentifier("thread-add-project")
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 6)
            }
            .scrollBounceBehavior(.basedOnSize)
            .frame(width: 288)
            .font(.body)
            .buttonStyle(.plain)
            .multilineTextAlignment(.leading)
            .presentationCompactAdaptation(.popover)
        }
    }

    private func row(_ id: String, title: String, detail: String = "") -> some View {
        Button {
            open = false
            onPick(id)
        } label: {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text(verbatim: title)
                    if !detail.isEmpty {
                        Text(verbatim: detail).font(.caption).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
                    }
                }
                Spacer()
                if selected == id { Image(systemName: "checkmark") }
            }
            .padding(.vertical, 6)
            .frame(minHeight: 44)
            .contentShape(Rectangle())
        }
        .accessibilityAddTraits(selected == id ? .isSelected : [])
    }
}

private struct AttachSheet: View {
    @Environment(\.dismiss) private var dismiss
    let mode: Hermesh_Identity_V1_RuntimeMode
    let ceiling: Hermesh_Identity_V1_RuntimeMode
    let modeTitle: (Hermesh_Identity_V1_RuntimeMode) -> String
    let modeHint: (Hermesh_Identity_V1_RuntimeMode) -> String
    let onMode: (Hermesh_Identity_V1_RuntimeMode) -> Void
    /// In another owner's session: why the mode is not this person's to choose, in its place.
    var modeNote: String?
    let add: (_ photos: Bool) -> Void

    var body: some View {
        List {
            Section {
                HStack(spacing: 10) {
                    tile("Photos", "photo.on.rectangle", id: "thread-attach-photos") { add(true) }
                    tile("Files", "folder", id: "thread-attach-files") { add(false) }
                }
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
            }
            if let modeNote {
                Section("Permission mode") {
                    Text(modeNote).font(.footnote).foregroundStyle(.secondary).accessibilityIdentifier("thread-mode-note")
                }
            } else {
            Section("Permission mode") {
                ForEach(orderedRuntimeModes, id: \.rawValue) { m in
                    let allowed = isRuntimeModeAllowed(m, ceiling: ceiling)
                    Button { onMode(m) } label: {
                        HStack(alignment: .firstTextBaseline, spacing: 10) {
                            Image(systemName: "checkmark").font(.subheadline.weight(.semibold)).foregroundStyle(Color.accentColor).opacity(clampRuntimeMode(mode, ceiling: ceiling) == m ? 1 : 0)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(modeTitle(m)).foregroundStyle(.primary)
                                Text(allowed ? modeHint(m) : String(localized: "Above the limit this machine or grant allows")).font(.footnote).foregroundStyle(.secondary)
                            }
                        }
                    }
                    .tint(.primary)
                    .disabled(!allowed)
                    .accessibilityIdentifier("thread-mode-\(m.rawValue)")
                }
            }
            }
        }
        .contentMargins(.top, 18, for: .scrollContent)
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
        .accessibilityIdentifier("thread-attach-sheet")
    }

    private func tile(_ title: LocalizedStringKey, _ icon: String, id: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            VStack(alignment: .leading, spacing: 10) {
                Image(systemName: icon).font(.title3).foregroundStyle(.tint)
                Text(title).foregroundStyle(.primary)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(14)
            .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier(id)
    }
}

private struct BranchSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Binding var place: SessionPlace
    let branches: SessionBranches
    var busySessionTitle: String? = nil
    @State private var query = ""

    var body: some View {
        let switchLocked = !place.worktree && (busySessionTitle != nil || branches.dirty)
        let chosen = place.chosen(branches, switchLocked: switchLocked)
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        let order = { (n: String) in n == branches.current ? 0 : n == branches.default ? 1 : 2 }
        var seen = Set<String>()
        let list = ([branches.current, branches.default] + branches.all)
            .filter { !$0.isEmpty && !$0.hasPrefix("hermesh/") && seen.insert($0).inserted && (q.isEmpty || $0.lowercased().contains(q)) }
            .sorted { order($0) != order($1) ? order($0) < order($1) : $0 < $1 }
        let hasOtherBranches = list.contains { $0 != branches.current } || branches.all.contains { $0 != branches.current }
        NavigationStack {
            List {
                if place.worktree {
                    Section {
                        Toggle(isOn: $place.fromRemote) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text("Start from remote")
                                Text("Fetches the latest commits first, then branches from them").font(.footnote).foregroundStyle(.secondary)
                            }
                        }
                        .accessibilityIdentifier("branch-remote")
                    }
                } else if let title = busySessionTitle, hasOtherBranches {
                    Group {
                        if !title.isEmpty {
                            Text("“\(title)” is working in this folder now; switch branches once it finishes, or use a separate worktree.")
                        } else {
                            Text("A session is working in this folder now; switch branches once it finishes, or use a separate worktree.")
                        }
                    }
                    .font(.footnote).foregroundStyle(.orange)
                    .accessibilityIdentifier("branch-switch-note")
                } else if branches.dirty, hasOtherBranches {
                    Text("This folder has uncommitted changes; commit or stash them before switching branches, or use a separate worktree.")
                        .font(.footnote).foregroundStyle(.orange)
                        .accessibilityIdentifier("branch-switch-note")
                } else if chosen != branches.current {
                    Text("The project folder switches to this branch before the session starts; it can’t while there are uncommitted changes.")
                        .font(.footnote).foregroundStyle(.orange)
                        .accessibilityIdentifier("branch-switch-note")
                }
                Section {
                    ForEach(list, id: \.self) { n in
                        let tags = [n == branches.current ? String(localized: "Current") : nil, n == branches.default ? String(localized: "Default") : nil,
                                    branches.inWorktrees.contains(n) ? String(localized: "Worktree") : nil].compactMap { $0 }
                        let inOtherWorktree = !place.worktree && branches.inWorktrees.contains(n) && n != branches.current
                        let blocked = !place.worktree && n != branches.current && (switchLocked || inOtherWorktree)
                        Button {
                            if place.worktree { place.base = n } else { place.on = n }
                            dismiss()
                        } label: {
                            HStack(spacing: 12) {
                                Image(systemName: "point.topleft.down.to.point.bottomright.curvepath").foregroundStyle(.secondary)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(verbatim: n).font(.body.monospaced()).foregroundStyle(.primary).lineLimit(1).truncationMode(.middle)
                                    if inOtherWorktree {
                                        Text("Checked out in another worktree").font(.caption).foregroundStyle(.secondary)
                                    } else if !tags.isEmpty {
                                        Text(verbatim: tags.joined(separator: " · ")).font(.caption).foregroundStyle(.secondary)
                                    }
                                }
                                Spacer(minLength: 0)
                                if n == chosen { Image(systemName: "checkmark").foregroundStyle(Color.accentColor) }
                            }
                        }
                        .tint(.primary)
                        .disabled(blocked)
                        .accessibilityIdentifier("branch-item-\(n)")
                    }
                    if list.isEmpty { Text("No matching branches").foregroundStyle(.secondary) }
                }
            }
            .searchable(text: $query, prompt: Text("Search branches"))
            .navigationTitle(place.worktree ? String(localized: "Base branch") : String(localized: "Branch to work on"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() }.accessibilityIdentifier("branch-done") } }
        }
        .presentationDetents([.medium, .large])
    }
}

func crossProviderSwitchFrom(_ proj: Hermesh_Session_V1_SessionProjection?, current: Hermesh_Session_V1_ModelSelection, next: Hermesh_Session_V1_ModelSelection) -> String? {
    guard let proj, proj.hasSession, !next.instanceID.isEmpty, next.instanceID != current.instanceID else { return nil }
    let s = proj.session
    let hasHistory = !s.activeProviderSessionID.isEmpty || s.progress.turnCount > 0
    guard hasHistory else { return nil }
    var bound = ""
    for r in proj.runs.reversed() where r.status != .queued && r.status != .rolledBack && !r.modelSelection.instanceID.isEmpty {
        bound = r.modelSelection.instanceID
        break
    }
    if bound.isEmpty {
        bound = !current.instanceID.isEmpty ? current.instanceID : (!s.modelSelection.instanceID.isEmpty ? s.modelSelection.instanceID : s.agent)
    }
    guard !bound.isEmpty, next.instanceID != bound else { return nil }
    return bound
}

private struct PendingProviderSwitch {
    let fromName: String
    let toName: String
    let selection: Hermesh_Session_V1_ModelSelection
    let changed: (from: String, to: String)?
}

/// A thinking level, as it is said.
func effortTitle(_ id: String, _ label: String) -> String {
    switch id {
    case "minimal": String(localized: "Minimal")
    case "low": String(localized: "Low")
    case "medium": String(localized: "Medium")
    case "high": String(localized: "High")
    case "xhigh": String(localized: "Extra High")
    case "max": String(localized: "Max")
    default: label.isEmpty ? id : label
    }
}

struct ModelSheet: View {
    @Environment(\.dismiss) private var dismiss
    let providers: [Hermesh_Session_V1_ProviderInstance]
    @Binding var selection: Hermesh_Session_V1_ModelSelection
    let projection: Hermesh_Session_V1_SessionProjection?
    let hasActiveBackgroundTasks: Bool
    let continuing: Bool
    let stale: Bool
    let preferredEffort: String?
    let machineName: String
    let projectAgents: [String]
    let levelTitle: (String, String) -> String
    let onExplicitEffort: (String) -> Void
    let changed: ((from: String, to: String)) -> Void
    @State private var query = ""
    @State private var pendingSwitch: PendingProviderSwitch?

    var body: some View {
        let usable = providers
            .filter { p in providerUnusable(p, projectAgents: p.instanceID == herAgent ? [] : projectAgents).map { $0 == .signedOut } ?? true }
        let groups: [(provider: Hermesh_Session_V1_ProviderInstance, models: [Hermesh_Session_V1_ModelCatalogEntry])] =
            query.trimmingCharacters(in: .whitespaces).isEmpty ? usable.map { ($0, $0.models) } : findModels(usable, query: query).map { ($0.provider, $0.models) }
        NavigationStack {
            Group {
                if continuing, let sw = pendingSwitch {
                    Form {
                        Section {
                            Text("The workspace keeps your file changes. \(sw.toName) will use a summary of this conversation to continue the task.")
                            if hasActiveBackgroundTasks { Text("Background tasks in \(sw.fromName) will stop.") }
                            Button(String(localized: "Continue with \(sw.toName)")) { accept(sw) }
                            Button("Cancel", role: .cancel) { pendingSwitch = nil }
                        }
                    }
                } else {
                    List {
                        if stale {
                            Text("\(machineName) is offline: these are the models last read there").font(.footnote).foregroundStyle(.secondary)
                        }
                        if usable.isEmpty {
                            Text("No models on \(machineName) yet").foregroundStyle(.secondary)
                        }
                        if !continuing, query.isEmpty, let r = reasoningOf(providers, selection), r.choices.count > 1 {
                            Section {
                                ThinkingSlider(levels: r.choices.map { ($0.id, levelTitle($0.id, $0.label)) },
                                               value: Binding(get: { r.value }, set: { nextLevel in
                                                   onExplicitEffort(nextLevel)
                                                   selection = withReasoning(selection, id: r.id, value: nextLevel)
                                               }))
                            }
                        }
                        ForEach(groups, id: \.provider.instanceID) { g in
                            Section {
                                ForEach(g.models, id: \.slug) { m in row(g.provider, m) }
                            } header: {
                                HStack(spacing: 6) {
                                    AgentLogo(id: g.provider.instanceID, size: 16)
                                    Text(g.provider.displayName)
                                    if providerUnusable(g.provider, projectAgents: projectAgents) == .signedOut { Text(verbatim: "· " + String(localized: "Signed out")) }
                                }
                                .accessibilityIdentifier("provider-\(g.provider.instanceID)")
                            }
                        }
                        if !usable.isEmpty && groups.isEmpty { Text("No matching models").foregroundStyle(.secondary) }
                    }
                    .searchable(text: $query, prompt: Text("Search models or Agents"))
                }
            }
            .navigationTitle((continuing ? pendingSwitch : nil).map { String(localized: "Switch to \($0.toName)?") } ?? String(localized: "Model"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                if !continuing || pendingSwitch == nil {
                    ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() }.accessibilityIdentifier("model-done") }
                }
            }
        }
        .presentationDetents([.medium, .large])
        .alert(pendingSwitch.map { String(localized: "Switch to \($0.toName)?") } ?? "", isPresented: Binding(
            get: { !continuing && pendingSwitch != nil },
            set: { if !continuing && !$0 { pendingSwitch = nil } }
        ), presenting: pendingSwitch) { sw in
            Button(String(localized: "Switch to \(sw.toName)")) { accept(sw) }
            Button("Cancel", role: .cancel) { pendingSwitch = nil }
        } message: { sw in
            switchMessage(sw)
        }
    }

    private func accept(_ sw: PendingProviderSwitch) {
        pendingSwitch = nil
        selection = sw.selection
        if let c = sw.changed { changed(c) }
        dismiss()
    }

    @ViewBuilder
    private func switchMessage(_ sw: PendingProviderSwitch) -> some View {
        if hasActiveBackgroundTasks {
            Text("Workspace file changes are kept. On your next message, running background tasks in \(sw.fromName) will stop and earlier conversation will be summarized for \(sw.toName).")
        } else {
            Text("Workspace file changes are kept. On your next message, earlier conversation with \(sw.fromName) will be summarized for \(sw.toName) without full raw tool outputs.")
        }
    }

    private func row(_ p: Hermesh_Session_V1_ProviderInstance, _ m: Hermesh_Session_V1_ModelCatalogEntry) -> some View {
        Button {
            let r = selectModel(providers, from: selection, instanceID: p.instanceID, slug: m.slug, preferredEffort: preferredEffort)
            let crossFrom: String? = continuing
                ? (p.instanceID != selection.instanceID && !selection.instanceID.isEmpty ? selection.instanceID : nil)
                : crossProviderSwitchFrom(projection, current: selection, next: r.selection)
            if let fromID = crossFrom {
                let fromName = providers.first { $0.instanceID == fromID }.map { $0.displayName.isEmpty ? fromID : $0.displayName } ?? agentTitle(fromID)
                let toName = p.displayName.isEmpty ? p.instanceID : p.displayName
                pendingSwitch = PendingProviderSwitch(fromName: fromName, toName: toName, selection: r.selection, changed: r.changed)
                return
            }
            selection = r.selection
            if let c = r.changed { changed(c) }
            dismiss()
        } label: {
            HStack {
                Text(m.name)
                if p.instanceID == herAgent && m.isDefault {
                    Text("Default").font(.caption2).foregroundStyle(.secondary)
                } else if !m.badge.isEmpty {
                    Text("New").font(.caption2).foregroundStyle(Color.accentColor)
                }
                Spacer()
                if selection.instanceID == p.instanceID && selection.model == m.slug { Image(systemName: "checkmark").foregroundStyle(Color.accentColor) }
            }
            .contentShape(Rectangle())
        }
        .tint(.primary)
        .accessibilityIdentifier("model-\(m.slug)")
    }
}

private struct ThinkingSlider: View {
    let levels: [(id: String, title: String)]
    @Binding var value: String
    @State private var dragged: CGFloat?
    @Environment(\.colorScheme) private var scheme
    private let pad: CGFloat = 4

    var body: some View {
        let last = levels.count - 1
        let chosen = levels.firstIndex { $0.id == value } ?? 0
        VStack(alignment: .leading, spacing: 14) {
            Label {
                Text("Reasoning Effort")
            } icon: {
                Image(systemName: "gauge.with.dots.needle.67percent").foregroundStyle(.secondary)
            }
            .font(.subheadline)
            GeometryReader { g in
                let column = max(1, (g.size.width - pad * 2) / CGFloat(max(1, levels.count)))
                let x = dragged ?? CGFloat(chosen) * column
                let shown = min(max(Int((x / column).rounded()), 0), max(0, last))
                let along = { (px: CGFloat) in min(max(px - pad - column / 2, 0), column * CGFloat(max(0, last))) }
                ZStack(alignment: .leading) {
                    Capsule().fill(Palette.fill2)
                    Capsule().fill(.clear)
                        .glassEffect(.regular.tint(.white.opacity(scheme == .dark ? 0.16 : 0.85)), in: Capsule())
                        .shadow(color: .black.opacity(0.12), radius: 4, y: 1)
                        .frame(width: column, height: max(1, g.size.height - pad * 2))
                        .scaleEffect(x: dragged == nil ? 1 : 1.14, y: dragged == nil ? 1 : 1.22)
                        .offset(x: pad + x)
                    HStack(spacing: 0) {
                        ForEach(Array(levels.enumerated()), id: \.offset) { i, l in
                            Text(verbatim: l.title)
                                .font(.subheadline.weight(i == shown ? .semibold : .regular))
                                .foregroundStyle(i == shown ? .primary : .secondary)
                                .lineLimit(1).minimumScaleFactor(0.7)
                                .scaleEffect(dragged != nil && i == shown ? 1.1 : 1)
                                .frame(maxWidth: .infinity)
                        }
                    }
                    .padding(.horizontal, pad)
                    .allowsHitTesting(false)
                }
                .contentShape(Capsule())
                .gesture(DragGesture(minimumDistance: 0)
                    .onChanged { v in
                        withAnimation(dragged == nil ? .spring(response: 0.3, dampingFraction: 0.75) : .interactiveSpring) { dragged = along(v.location.x) }
                    }
                    .onEnded { v in
                        value = levels[min(max(Int((along(v.location.x) / column).rounded()), 0), last)].id
                        withAnimation(.spring(response: 0.38, dampingFraction: 0.62)) { dragged = nil }
                    })
                .sensoryFeedback(.selection, trigger: shown)
            }
            .frame(height: 46)
        }
        .padding(.vertical, 6)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text("Reasoning Effort"))
        .accessibilityValue(Text(verbatim: levels[chosen].title))
        .accessibilityAdjustableAction { d in
            switch d {
            case .increment: value = levels[min(chosen + 1, last)].id
            case .decrement: value = levels[max(chosen - 1, 0)].id
            @unknown default: break
            }
        }
        .accessibilityIdentifier("model-thinking")
    }
}

// MARK: Background Tasks Formatting & Views

private enum BackgroundTaskFormat {
    private static let genericSchedules: Set<String> = ["run schedule", "schedule", "schedulewakeup"]

    static func label(of bt: Hermesh_Session_V1_BackgroundTask) -> String {
        let title = bt.title.replacingOccurrences(of: #"\s+"#, with: " ", options: .regularExpression).trimmingCharacters(in: .whitespacesAndNewlines)
        let cmd = bt.command.replacingOccurrences(of: #"\s+"#, with: " ", options: .regularExpression).trimmingCharacters(in: .whitespacesAndNewlines)
        let sum = bt.summary.replacingOccurrences(of: #"\s+"#, with: " ", options: .regularExpression).trimmingCharacters(in: .whitespacesAndNewlines)
        if genericSchedules.contains(title.lowercased()) {
            if !sum.isEmpty && sum != "stopped by user" { return sum }
            if !cmd.isEmpty { return "\(String(localized: "Schedule")) · \(cmd)" }
        }
        if !title.isEmpty { return title }
        if !cmd.isEmpty { return cmd }
        return bt.taskID
    }

    static func iconName(_ kind: Hermesh_Session_V1_BackgroundTaskKind) -> String {
        switch kind {
        case .subagent: "sparkles"
        case .schedule: "clock"
        case .daemon: "waveform.path.ecg"
        default: "terminal"
        }
    }

    static func kindTitle(_ kind: Hermesh_Session_V1_BackgroundTaskKind) -> String {
        switch kind {
        case .subagent: String(localized: "Sub-agent")
        case .schedule: String(localized: "Schedule")
        case .daemon: String(localized: "Service")
        default: "Shell"
        }
    }

    static func stripANSI(_ text: String) -> String {
        text.replacingOccurrences(of: #"\u{001B}\[[0-9;]*[A-Za-z]"#, with: "", options: .regularExpression)
    }

    static func latestOutputLine(_ outputTail: String) -> String {
        stripANSI(outputTail)
            .components(separatedBy: .newlines)
            .map { $0.trimmingCharacters(in: .whitespaces) }
            .last { !$0.isEmpty } ?? ""
    }

    static func timing(of bt: Hermesh_Session_V1_BackgroundTask, now: Date) -> String {
        guard let started = dateOf(bt.startedAt, set: bt.hasStartedAt) else { return "" }
        let end: Date
        if bt.status == .running {
            end = now
        } else if let done = dateOf(bt.completedAt, set: bt.hasCompletedAt) ?? dateOf(bt.updatedAt, set: bt.hasUpdatedAt) {
            end = done
        } else {
            return ""
        }
        let sec = max(1, Int(round(end.timeIntervalSince(started))))
        return Duration.seconds(sec).formatted(
            .units(allowed: [.days, .hours, .minutes, .seconds], width: .abbreviated, maximumUnitCount: 2)
        )
    }

    static func statusLine(of bt: Hermesh_Session_V1_BackgroundTask, now: Date) -> (text: String, tint: Color?) {
        let dur = timing(of: bt, now: now)
        switch bt.status {
        case .running:
            return (dur, nil)
        case .completed:
            let base = String(localized: "Completed")
            return ([base, dur].filter { !$0.isEmpty }.joined(separator: " · "), nil)
        case .failed:
            let base = bt.hasExitCode && bt.exitCode != 0
                ? String(localized: "Failed (exit \(bt.exitCode))")
                : String(localized: "Failed")
            return ([base, dur].filter { !$0.isEmpty }.joined(separator: " · "), .red)
        default:
            let base = String(localized: "Stopped")
            return ([base, dur].filter { !$0.isEmpty }.joined(separator: " · "), .orange)
        }
    }
}

@Observable @MainActor
private final class BackgroundTasksPanelState {
    var tasks: [Hermesh_Session_V1_BackgroundTask] = []
    var selectedTaskID: String?
    var isVisible = false
    var onClose: () -> Void = {}
    var onStop: (String) -> Void = { _ in }
    /// An observer of a shared session watches its tasks only (docs/collaboration.md §3.2).
    var canStop = true
}

/// Interactive background tasks panel used both as a sheet on slab iPhones and as a side column on wide screens.
/// Switches between the task list and detail view directly via `state.selectedTaskID` rather than nesting a second
/// `NavigationStack` inside `WideSidePanelController` (which corrupts parent navigation / Duo vertical bars).
private struct BackgroundTasksPanel: View {
    @Bindable var state: BackgroundTasksPanelState
    @Environment(\.accessibilityReduceMotion) private var still

    @State private var foldRunning = false
    @State private var foldCompleted = false
    @State private var confirmStopAll = false

    private var runningTasks: [Hermesh_Session_V1_BackgroundTask] {
        state.tasks.filter { $0.status == .running }
    }

    private var recentTasks: [Hermesh_Session_V1_BackgroundTask] {
        state.tasks.filter { $0.status != .running }
    }

    private var selectedTask: Hermesh_Session_V1_BackgroundTask? {
        guard let id = state.selectedTaskID else { return nil }
        return state.tasks.first { $0.taskID == id }
    }

    private static let cardFill = Color(UIColor {
        $0.userInterfaceStyle == .dark
            ? UIColor(red: 0x1b / 255, green: 0x1b / 255, blue: 0x20 / 255, alpha: 1)
            : UIColor.white
    })

    private static let panelFill = Color(UIColor {
        $0.userInterfaceStyle == .dark
            ? UIColor(red: 0x0e / 255, green: 0x0e / 255, blue: 0x11 / 255, alpha: 1)
            : UIColor(red: 0xf2 / 255, green: 0xf3 / 255, blue: 0xf7 / 255, alpha: 1)
    })

    var body: some View {
        ZStack {
            listView
                .allowsHitTesting(selectedTask == nil)
                .accessibilityHidden(selectedTask != nil)
                .zIndex(0)

            if let bt = selectedTask {
                BackgroundTaskDetailView(
                    task: bt,
                    isVisible: state.isVisible,
                    panelFill: Self.panelFill,
                    cardFill: Self.cardFill,
                    onBack: {
                        if still {
                            state.selectedTaskID = nil
                        } else {
                            withAnimation(.snappy(duration: 0.24)) { state.selectedTaskID = nil }
                        }
                    },
                    onClose: state.onClose,
                    onStop: state.onStop,
                    canStop: state.canStop
                )
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .id(bt.taskID)
                .transition(still ? .opacity : .asymmetric(
                    insertion: .move(edge: .trailing),
                    removal: .move(edge: .trailing)
                ))
                .zIndex(1)
            }
        }
        .clipped()
        .background(Self.panelFill.ignoresSafeArea())
        .onChange(of: runningTasks.count) { _, cnt in
            if cnt <= 1 { confirmStopAll = false }
        }
        .onChange(of: state.isVisible) { _, visible in
            if !visible { confirmStopAll = false }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("background-tasks-panel")
    }

    private var listView: some View {
        VStack(spacing: 0) {
            headerBar
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    if !runningTasks.isEmpty {
                        sectionHeader(
                            title: String(localized: "Running"),
                            count: runningTasks.count,
                            folded: foldRunning
                        ) {
                            withAnimation(.snappy(duration: 0.22)) { foldRunning.toggle() }
                        }
                        if !foldRunning {
                            ForEach(runningTasks, id: \.taskID) { bt in
                                taskCard(bt)
                                    .id("running-\(bt.taskID)-\(bt.status.rawValue)")
                            }
                        }
                    }
                    if !recentTasks.isEmpty {
                        sectionHeader(
                            title: String(localized: "Completed"),
                            count: recentTasks.count,
                            folded: foldCompleted,
                            trailingNote: recentTasks.contains { $0.status == .failed } ? String(localized: "Failed") : nil
                        ) {
                            withAnimation(.snappy(duration: 0.22)) { foldCompleted.toggle() }
                        }
                        .padding(.top, runningTasks.isEmpty ? 0 : 6)
                        if !foldCompleted {
                            ForEach(recentTasks, id: \.taskID) { bt in
                                taskCard(bt)
                                    .id("recent-\(bt.taskID)-\(bt.status.rawValue)")
                            }
                        }
                    }
                }
                .padding(.horizontal, 16)
                .padding(.top, 4)
                .padding(.bottom, 28)
            }
        }
    }

    private var headerBar: some View {
        HStack(spacing: 10) {
            Text("Background Tasks")
                .font(.title3.weight(.semibold))
                .foregroundStyle(.primary)
            Spacer(minLength: 4)
            if state.canStop && runningTasks.count > 1 {
                Button {
                    if confirmStopAll {
                        confirmStopAll = false
                        state.onStop("")
                    } else {
                        withAnimation(.snappy(duration: 0.18)) { confirmStopAll = true }
                    }
                } label: {
                    Text(confirmStopAll ? String(localized: "Confirm (\(runningTasks.count))") : String(localized: "Stop All"))
                        .font(.footnote.weight(confirmStopAll ? .semibold : .medium))
                        .foregroundStyle(confirmStopAll ? Color.red : .secondary)
                        .padding(.horizontal, 11).padding(.vertical, 6)
                        .background(confirmStopAll ? Color.red.opacity(0.15) : Palette.fill2, in: Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("thread-background-stop")
            }
            Button(action: state.onClose) {
                Image(systemName: "xmark")
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(.secondary)
                    .frame(width: 32, height: 32)
                    .background(Palette.fill2, in: Circle())
                    .frame(width: 40, height: 40)
                    .contentShape(.circle)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(String(localized: "Close"))
            .accessibilityIdentifier("background-tasks-close")
        }
        .padding(.leading, 18)
        .padding(.trailing, 14)
        .padding(.top, 10)
        .padding(.bottom, 6)
    }

    private func sectionHeader(title: String, count: Int, folded: Bool, trailingNote: String? = nil, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 5) {
                Text(verbatim: title)
                    .font(.footnote.weight(.medium))
                    .foregroundStyle(.secondary)
                Text(verbatim: "\(count)")
                    .font(.footnote.weight(.medium).monospacedDigit())
                    .foregroundStyle(.tertiary)
                Image(systemName: "chevron.down")
                    .font(.system(size: 11, weight: .semibold))
                    .foregroundStyle(.tertiary)
                    .rotationEffect(.degrees(folded ? -90 : 0))
                Spacer(minLength: 0)
                if let trailingNote {
                    Text(verbatim: trailingNote)
                        .font(.caption2.weight(.medium))
                        .foregroundStyle(.red)
                }
            }
            .padding(.horizontal, 4)
            .padding(.vertical, 4)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
    }

    private func taskCard(_ bt: Hermesh_Session_V1_BackgroundTask) -> some View {
        let isRunning = bt.status == .running
        let title = BackgroundTaskFormat.label(of: bt)
        let peek = isRunning ? BackgroundTaskFormat.latestOutputLine(bt.outputTail) : ""

        return HStack(alignment: .top, spacing: 6) {
            Button {
                confirmStopAll = false
                if still {
                    state.selectedTaskID = bt.taskID
                } else {
                    withAnimation(.snappy(duration: 0.24)) { state.selectedTaskID = bt.taskID }
                }
            } label: {
                HStack(alignment: .top, spacing: 11) {
                    Image(systemName: BackgroundTaskFormat.iconName(bt.kind))
                        .font(.system(size: 15, weight: .medium))
                        .foregroundStyle(isRunning ? .primary : .secondary)
                        .frame(width: 20, height: 20)
                        .padding(.top, 1)

                    VStack(alignment: .leading, spacing: 5) {
                        Text(verbatim: title)
                            .font(.subheadline)
                            .foregroundStyle(isRunning ? Color.primary.opacity(0.76) : Color.primary)
                            .lineLimit(2)
                            .multilineTextAlignment(.leading)

                        if !peek.isEmpty {
                            Text(verbatim: peek)
                                .font(.system(size: 11.5, design: .monospaced))
                                .foregroundStyle(.tertiary)
                                .lineLimit(1)
                        }

                        HStack(spacing: 8) {
                            Text(verbatim: BackgroundTaskFormat.kindTitle(bt.kind))
                                .font(.caption.weight(.medium))
                                .foregroundStyle(.primary)
                            BackgroundTaskStatusText(task: bt, isVisible: state.isVisible, includeRunningPrefix: false)
                        }
                        .padding(.top, 1)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)

                    if !isRunning {
                        Image(systemName: "chevron.right")
                            .font(.system(size: 13, weight: .semibold))
                            .foregroundStyle(.tertiary)
                            .frame(width: 20, height: 22)
                            .padding(.top, 1)
                    }
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("bg-task-\(bt.taskID)")

            if isRunning && state.canStop {
                BackgroundStopRingButton {
                    confirmStopAll = false
                    state.onStop(bt.taskID)
                }
                .accessibilityLabel(String(localized: "Stop"))
                .accessibilityIdentifier("bg-task-stop-\(bt.taskID)")
            }
        }
        .padding(.horizontal, 15)
        .padding(.vertical, 14)
        .background(
            RoundedRectangle(cornerRadius: 18, style: .continuous)
                .fill(Self.cardFill)
                .overlay(
                    RoundedRectangle(cornerRadius: 18, style: .continuous)
                        .strokeBorder(Palette.settledAnswerBorder, lineWidth: 0.5)
                )
        )
    }
}

/// Live-updating status/duration label that scopes its 1-second `TimelineView` strictly to the text itself and only
/// while a task is actively running and visible, avoiding full `ScrollView` re-renders.
private struct BackgroundTaskStatusText: View {
    let task: Hermesh_Session_V1_BackgroundTask
    let isVisible: Bool
    let includeRunningPrefix: Bool
    var badgeColor: Color? = nil

    var body: some View {
        if task.status == .running && isVisible {
            TimelineView(.periodic(from: .now, by: 1)) { ctx in
                rendered(now: ctx.date)
            }
        } else {
            rendered(now: .now)
        }
    }

    @ViewBuilder
    private func rendered(now: Date) -> some View {
        let status = BackgroundTaskFormat.statusLine(of: task, now: now)
        if includeRunningPrefix {
            let text = status.text.isEmpty
                ? BackgroundTaskFormat.kindTitle(task.kind)
                : (task.status == .running ? "\(String(localized: "Running")) · \(status.text)" : status.text)
            Text(verbatim: text)
                .font(.caption.weight(.semibold).monospacedDigit())
                .foregroundStyle(badgeColor ?? .secondary)
        } else if !status.text.isEmpty {
            Text(verbatim: status.text)
                .font(.caption.monospacedDigit())
                .foregroundStyle(status.tint ?? .secondary)
                .lineLimit(1)
        }
    }
}

/// Circular subtle stop ring (`◎`) with rotating active progress arc and inner rounded square.
private struct BackgroundStopRingButton: View {
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            ZStack {
                Circle()
                    .stroke(Color.primary.opacity(0.24), lineWidth: 1.6)
                    .frame(width: 26, height: 26)
                // The arc going round is the render server's (LayerLoop).
                LayerLoop { c in
                    let arc = CAShapeLayer()
                    arc.frame = CGRect(origin: .zero, size: c.size)
                    arc.path = UIBezierPath(arcCenter: CGPoint(x: c.size.width / 2, y: c.size.height / 2), radius: c.size.width / 2,
                                            startAngle: 0, endAngle: 0.28 * 2 * .pi, clockwise: true).cgPath
                    arc.fillColor = nil
                    arc.strokeColor = c.color(UIColor.label.withAlphaComponent(0.86))
                    arc.lineWidth = 1.7
                    arc.lineCap = .round
                    c.host.addSublayer(arc)
                    c.loop(c.basic("transform.rotation.z", from: 0, to: 2 * Double.pi, duration: 2.4, timing: .linear), on: arc, key: "spin", period: 2.4)
                }
                .frame(width: 26, height: 26)
                RoundedRectangle(cornerRadius: 2, style: .continuous)
                    .fill(Color.primary)
                    .frame(width: 7.5, height: 7.5)
            }
            .frame(width: 36, height: 36)
            .contentShape(Circle())
        }
        .buttonStyle(.plain)
    }
}

/// Execution detail view for any running or finished background task.
private struct BackgroundTaskDetailView: View {
    let task: Hermesh_Session_V1_BackgroundTask
    let isVisible: Bool
    let panelFill: Color
    let cardFill: Color
    let onBack: () -> Void
    let onClose: () -> Void
    let onStop: (String) -> Void
    var canStop = true

    @State private var commandFolded = false
    @State private var copied = false

    var body: some View {
        VStack(spacing: 0) {
            topBar
            Divider()
            detailContent(task)
        }
        .background(panelFill.ignoresSafeArea())
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("background-task-detail")
    }

    private var topBar: some View {
        HStack(spacing: 8) {
            Button(action: onBack) {
                HStack(spacing: 4) {
                    Image(systemName: "chevron.left")
                        .font(.system(size: 14, weight: .semibold))
                    Text("Background Tasks")
                        .font(.subheadline.weight(.medium))
                }
                .foregroundStyle(.primary)
                .frame(minHeight: 38)
                .padding(.trailing, 10)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("background-detail-back")

            Spacer(minLength: 4)

            if task.status == .running && canStop {
                Button {
                    onStop(task.taskID)
                } label: {
                    Text("Stop")
                        .font(.footnote.weight(.medium))
                        .foregroundStyle(.red)
                        .padding(.horizontal, 11).padding(.vertical, 6)
                        .background(Color.red.opacity(0.14), in: Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("bg-detail-stop-\(task.taskID)")
            }

            Button(action: onClose) {
                Image(systemName: "xmark")
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(.secondary)
                    .frame(width: 32, height: 32)
                    .background(Palette.fill2, in: Circle())
                    .frame(width: 40, height: 40)
                    .contentShape(.circle)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(String(localized: "Close"))
            .accessibilityIdentifier("background-tasks-close")
        }
        .padding(.leading, 16)
        .padding(.trailing, 12)
        .padding(.top, 8)
        .padding(.bottom, 6)
    }

    private func detailContent(_ bt: Hermesh_Session_V1_BackgroundTask) -> some View {
        let isRunning = bt.status == .running
        let title = BackgroundTaskFormat.label(of: bt)
        let brief = bt.kind == .subagent
            ? (bt.command.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? bt.title : bt.command)
            : bt.command.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanOutput = BackgroundTaskFormat.stripANSI(bt.outputTail)
        let summaryTrimmed = bt.summary.trimmingCharacters(in: .whitespacesAndNewlines)
        let shownSummary = summaryTrimmed != "stopped by user" ? summaryTrimmed : ""
        let badgeColor: Color = switch bt.status {
        case .running: .accentColor
        case .completed: .green
        case .failed: .red
        default: .orange
        }

        return ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                // 1. Hero status & title card
                VStack(alignment: .leading, spacing: 10) {
                    HStack(spacing: 7) {
                        BackgroundTaskStatusText(task: bt, isVisible: isVisible, includeRunningPrefix: true, badgeColor: badgeColor)
                            .padding(.horizontal, 9).padding(.vertical, 3.5)
                            .background(badgeColor.opacity(0.14), in: Capsule())

                        Text(verbatim: BackgroundTaskFormat.kindTitle(bt.kind))
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                            .padding(.horizontal, 8).padding(.vertical, 3.5)
                            .background(Palette.fill2, in: Capsule())
                    }

                    Text(verbatim: title)
                        .font(.callout.weight(.semibold))
                        .foregroundStyle(.primary)
                        .textSelection(.enabled)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(15)
                .background(cardSurface)

                // 2. Collapsible Command / Brief box
                if !brief.isEmpty {
                    VStack(alignment: .leading, spacing: 8) {
                        HStack {
                            Button {
                                withAnimation(.snappy(duration: 0.18)) { commandFolded.toggle() }
                            } label: {
                                HStack(spacing: 5) {
                                    Text(bt.kind == .subagent ? String(localized: "Task brief") : String(localized: "Command"))
                                        .font(.caption.weight(.medium))
                                        .foregroundStyle(.secondary)
                                    Image(systemName: "chevron.down")
                                        .font(.system(size: 10, weight: .semibold))
                                        .foregroundStyle(.tertiary)
                                        .rotationEffect(.degrees(commandFolded ? -90 : 0))
                                }
                                .padding(.vertical, 4)
                                .contentShape(.rect)
                            }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("bg-detail-brief-toggle")

                            Spacer()

                            Button {
                                UIPasteboard.general.string = brief
                                copied = true
                                Task {
                                    try? await Task.sleep(for: .milliseconds(1400))
                                    copied = false
                                }
                            } label: {
                                HStack(spacing: 4) {
                                    Image(systemName: copied ? "checkmark" : "doc.on.doc")
                                    Text(copied ? String(localized: "Copied") : String(localized: "Copy"))
                                }
                                .font(.caption2.weight(.medium))
                                .foregroundStyle(.secondary)
                                .padding(.horizontal, 8).padding(.vertical, 4)
                                .background(Palette.fill2, in: Capsule())
                            }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("bg-detail-brief-copy")
                        }

                        if !commandFolded {
                            Text(verbatim: brief)
                                .font(bt.kind == .subagent ? .footnote : .system(size: 12, design: .monospaced))
                                .foregroundStyle(.primary)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .textSelection(.enabled)
                        }
                    }
                    .padding(14)
                    .background(cardSurface)
                }

                // 3. Terminal Output Box
                if !cleanOutput.isEmpty {
                    let lineCount = cleanOutput.components(separatedBy: .newlines).count
                    VStack(alignment: .leading, spacing: 0) {
                        HStack {
                            Text(String(localized: "Output · \(lineCount) lines"))
                                .font(.caption2.weight(.medium).monospacedDigit())
                                .foregroundStyle(Color.white.opacity(0.62))
                            Spacer()
                            if isRunning {
                                Text(String(localized: "Live"))
                                    .font(.caption2.weight(.semibold))
                                    .foregroundStyle(.green)
                            }
                        }
                        .padding(.horizontal, 13).padding(.vertical, 8)
                        .background(Color.white.opacity(0.05))

                        ScrollViewReader { proxy in
                            ScrollView(.vertical) {
                                VStack(alignment: .leading, spacing: 0) {
                                    Text(verbatim: cleanOutput)
                                        .font(.system(size: 11.5, design: .monospaced))
                                        .foregroundStyle(Color(white: 0.88))
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                        .textSelection(.enabled)
                                    Color.clear.frame(height: 1).id("bg-log-bottom")
                                }
                                .padding(13)
                            }
                            .scrollBounceBehavior(.basedOnSize)
                            .frame(maxHeight: 280)
                            .onAppear { proxy.scrollTo("bg-log-bottom", anchor: .bottom) }
                            .onChange(of: cleanOutput) { _, _ in
                                if isRunning { proxy.scrollTo("bg-log-bottom", anchor: .bottom) }
                            }
                        }
                    }
                    .background(
                        RoundedRectangle(cornerRadius: 16, style: .continuous)
                            .fill(Color(red: 0x0a / 255, green: 0x0b / 255, blue: 0x0f / 255))
                            .overlay(
                                RoundedRectangle(cornerRadius: 16, style: .continuous)
                                    .strokeBorder(Color.white.opacity(0.10), lineWidth: 0.5)
                            )
                    )
                } else if isRunning && shownSummary.isEmpty {
                    Text("No output yet")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .padding(.horizontal, 4)
                }

                // 4. Summary
                if !shownSummary.isEmpty {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("Summary")
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                        MarkdownText(text: shownSummary)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .padding(14)
                    .background(cardSurface)
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 14)
        }
    }

    private var cardSurface: some View {
        RoundedRectangle(cornerRadius: 16, style: .continuous)
            .fill(cardFill)
            .overlay(
                RoundedRectangle(cornerRadius: 16, style: .continuous)
                    .strokeBorder(Palette.settledAnswerBorder, lineWidth: 0.5)
            )
    }
}

/// Inline live checklist spine at the foot of the conversation: 18pt icon column aligned with `ConnectionLine`,
/// per-node spine segments (traversed sage solid, future 1pt dashed, zero tail after last step), and one tinted rail
/// behind the glyphs of steps that run together. What the session does this moment, for how long and what it thinks
/// are the working line's, under it (`ConnectionLine`).
private struct SessionTodoSpine: View {
    private enum SpineSegment {
        case none
        case traversed
        case activeBridge
        case future
    }

    let window: TodoSpineWindow

    private static let tokenRegex = /`([^`]+)`|(\b[a-zA-Z0-9_.-]+\/[a-zA-Z0-9_.\/-]+|\b[a-zA-Z0-9_-]+\.(?:swift|tsx?|jsx?|go|rs|py|css|html|md|json|ya?ml|sql|db|app)\b)/

    private var firstActiveIndex: Int { window.active.first?.index ?? 0 }
    private var lastActiveIndex: Int { window.active.last?.index ?? 0 }

    private func segment(for step: IndexedTodoStep) -> SpineSegment {
        guard step.index < window.total - 1 else { return .none }
        // On a rail, the rail joins the steps: only its last step has a line, to what comes after.
        if let rail = step.rail, rail != .last { return .none }
        if step.index < firstActiveIndex, step.status == .completed || step.status == .skipped {
            return .traversed
        }
        if step.index >= lastActiveIndex {
            return .future
        }
        return .activeBridge
    }

    var body: some View {
        let active = Set(window.active.map(\.index))
        VStack(alignment: .leading, spacing: 0) {
            ForEach(window.all, id: \.index) { step in
                if active.contains(step.index) {
                    activeNode(step)
                } else {
                    passiveNode(step)
                }
            }
        }
        .padding(.top, 3)
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("thread-todo-card")
    }

    @ViewBuilder private func activeNode(_ step: IndexedTodoStep) -> some View {
        HStack(alignment: .top, spacing: 9) {
            glyphBox(active: true) { stepGlyph(step.status) }
            Text(Self.styledStepText(step.text, meta: step.status == .failed ? nil : "\(step.index + 1)/\(window.total)"))
                .font(.subheadline.weight(.medium))
                .foregroundStyle(step.status == .failed ? .red : .primary)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, 6.5)
        .background { spineLine(step, active: true) }
        .background { railBand(step.rail) }
        .accessibilityElement(children: .combine)
        .accessibilityValue(step.rail == nil ? "" : String(localized: "Parallel"))
        .accessibilityIdentifier("thread-todo-step-\(step.index)")
    }


    @ViewBuilder private func passiveNode(_ step: IndexedTodoStep) -> some View {
        HStack(alignment: .top, spacing: 9) {
            glyphBox(active: false) { stepGlyph(step.status) }
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text(Self.styledStepText(step.text))
                    .font(.subheadline)
                    .foregroundStyle(step.status == .pending ? .secondary : .tertiary)
                    .opacity(step.status == .pending ? 0.88 : 1)
                    .fixedSize(horizontal: false, vertical: true)
                if step.status == .skipped {
                    Text("Skipped")
                        .font(.caption2.weight(.medium))
                        .foregroundStyle(.tertiary)
                        .padding(.horizontal, 5).padding(.vertical, 1)
                        .background(Palette.fill2, in: RoundedRectangle(cornerRadius: 4, style: .continuous))
                        .fixedSize()
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, 4.5)
        .background { spineLine(step, active: false) }
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("thread-todo-step-\(step.index)")
    }

    @ViewBuilder private func spineLine(_ step: IndexedTodoStep, active: Bool) -> some View {
        let seg = segment(for: step)
        if seg != .none {
            // Below a rail's end, and up to a rail's start: the line stops at the rail.
            let toRail = step.index + 1 < window.all.count && window.all[step.index + 1].rail == .first
            GeometryReader { geo in
                let startY: CGFloat = step.rail == .last ? 31.5 : active ? 25 : 22.5
                let endY: CGFloat = geo.size.height + (toRail ? 1.5 : 6.5)
                if endY > startY {
                    Path { p in
                        p.move(to: CGPoint(x: 8, y: startY))
                        p.addLine(to: CGPoint(x: 8, y: endY))
                    }
                    .stroke(
                        seg == .traversed ? Color.green.opacity(0.34) : (seg == .future ? Color(UIColor.quaternaryLabel) : Palette.separator),
                        style: seg == .future ? StrokeStyle(lineWidth: 1, dash: [2.5, 2.5]) : StrokeStyle(lineWidth: 1)
                    )
                }
            }
        }
    }

    /// The part of the rail behind one step's glyph: rounded where the rail starts and ends, running the step's whole
    /// height in between so the parts meet.
    @ViewBuilder private func railBand(_ rail: TodoRailPosition?) -> some View {
        if let rail {
            GeometryReader { geo in
                let top: CGFloat = rail == .first ? 3.5 : 0
                let bottom: CGFloat = rail == .last ? 29.5 : geo.size.height
                UnevenRoundedRectangle(
                    topLeadingRadius: rail == .first ? 11 : 0, bottomLeadingRadius: rail == .last ? 11 : 0,
                    bottomTrailingRadius: rail == .last ? 11 : 0, topTrailingRadius: rail == .first ? 11 : 0
                )
                .fill(Color.accentColor.opacity(0.15))
                .frame(width: 22, height: max(0, bottom - top))
                .offset(x: -3, y: top)
            }
        }
    }

    private func glyphBox<Content: View>(active: Bool, @ViewBuilder _ content: () -> Content) -> some View {
        content()
            .frame(width: 16, height: 20)
    }

    @ViewBuilder private func stepGlyph(_ status: TodoStepStatus) -> some View {
        switch status {
        case .inProgress:
            TodoRunningDot()
        case .completed:
            Image(systemName: "checkmark")
                .font(.system(size: 10.5, weight: .semibold))
                .foregroundStyle(Color.green.opacity(0.8))
        case .skipped:
            Image(systemName: "minus")
                .font(.system(size: 10.5, weight: .semibold))
                .foregroundStyle(.tertiary)
        case .failed:
            Image(systemName: "xmark")
                .font(.system(size: 10.5, weight: .bold))
                .foregroundStyle(.red)
        case .pending:
            Circle()
                .strokeBorder(Color(UIColor.quaternaryLabel), lineWidth: 1.35)
                .frame(width: 10, height: 10)
        }
    }

    private static func styledStepText(_ raw: String, meta: String? = nil) -> AttributedString {
        var out = AttributedString()
        var cursor = raw.startIndex
        for match in raw.matches(of: tokenRegex) {
            if match.range.lowerBound > cursor {
                out.append(AttributedString(String(raw[cursor ..< match.range.lowerBound])))
            }
            let token = String(match.output.1 ?? match.output.2 ?? match.output.0)
                .replacingOccurrences(of: "/", with: "/\u{200B}")
            var codePart = AttributedString(" \(token) ")
            codePart.font = .footnote.monospaced()
            codePart.backgroundColor = UIColor.tertiarySystemFill
            out.append(codePart)
            cursor = match.range.upperBound
        }
        if cursor < raw.endIndex {
            out.append(AttributedString(String(raw[cursor...])))
        }
        if let meta, !meta.isEmpty {
            var metaPart = AttributedString("  \(meta)")
            metaPart.font = .caption.monospacedDigit()
            metaPart.foregroundColor = UIColor.tertiaryLabel
            out.append(metaPart)
        }
        return out
    }
}

/// A step in progress: a quiet accent dot with a soft static ring (no pulse; the working line below owns motion).
private struct TodoRunningDot: View {
    var body: some View {
        Circle()
            .fill(Color.accentColor)
            .frame(width: 6, height: 6)
            .overlay {
                Circle()
                    .strokeBorder(Color.accentColor, lineWidth: 1)
                    .frame(width: 14, height: 14)
                    .opacity(0.4)
            }
    }
}

/// Soft outer glow around the new-session composer, cut out on the inside so translucent glass stays untinted while
/// the halo morphs with the box's exact continuous rounded-rectangle bounds on every frame.
private struct ComposerFocusHalo: View {
    let color: Color
    private let pad: CGFloat = 48

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 24, style: .continuous)
        ZStack {
            shape
                .fill(color.opacity(0.32))
                .offset(y: 4)
                .blur(radius: 14)
            shape
                .fill(.black)
                .blendMode(.destinationOut)
        }
        .padding(pad)
        .compositingGroup()
        .padding(-pad)
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }
}

/// Isolates composer text observation from `SessionPage.body` so keystrokes never re-evaluate or diff conversation rows.
@Observable private final class SessionComposerState {
    var text = ""
}

private struct ComposerScope<Content: View>: View {
    @ViewBuilder let content: () -> Content
    var body: some View { content() }
}

private struct SessionStepGrowth: Equatable {
    let first: UInt64?
    let height: CGFloat
}

private struct SessionNearTop: Equatable {
    let start: Int
    let earliestSeq: UInt64
    let reveal: Bool
    let fetch: Bool
}

/// What the conversation's rows act with, handed to them through the environment as the same values for the page's
/// life. Closures made at each drawing of the page are new values each time, and every row that reads one was drawn
/// again at every word that streamed in; these stay, and call what the page gave last.
@MainActor private final class SessionRowActions {
    var code: SessionCodeActions?
    var openBackgroundTasks: (String) -> Void = { _ in }
    var turn: PromptTurnActions?
    var openURL: (URL) -> OpenURLAction.Result = { _ in .systemAction }

    private(set) lazy var backgroundTasks: (String) -> Void = { [weak self] in self?.openBackgroundTasks($0) }
    private(set) lazy var turnActions = PromptTurnActions(
        rewind: { [weak self] in self?.turn?.rewind($0, $1, $2) },
        fork: { [weak self] in self?.turn?.fork($0, $1, $2) }
    )
    private(set) lazy var url = OpenURLAction { [weak self] in self?.openURL($0) ?? .systemAction }
    private var codeGiven: SessionCodeActions?
    /// `code`, as one value for as long as it is for one session.
    var codeActions: SessionCodeActions? {
        guard let code else { return nil }
        if codeGiven?.sessionID != code.sessionID {
            codeGiven = SessionCodeActions(
                sessionID: code.sessionID,
                runStream: { [weak self] in self?.code?.runStream($0) ?? AsyncThrowingStream { $0.finish() } },
                sendOutputToChat: { [weak self] in self?.code?.sendOutputToChat($0, $1, $2, $3) }
            )
        }
        return codeGiven
    }
}

/// Memoizes reduced transcript steps, O(N) `previousTurns` dates, live reply IDs, and todo steps across non-transcript UI updates.
@MainActor final class SessionRenderCache {
    struct Key: Equatable {
        let sessionID: String
        let lastEventSeq: UInt64
        let firstItemSeq: UInt64
        let hasEarlier: Bool
        let itemCount: Int
        let lastItemID: String
        let lastTextLen: Int
        let lastStatus: String
        let lastStreaming: Bool
        let prevTextLen: Int
        let runCount: Int
        let lastRunStatus: Int
        let reqCount: Int
        let lastReqStatus: Int
        let running: Bool
        let ckptCount: Int
        let lastCkptID: String
    }

    private struct CachedEntry {
        let key: Key
        let steps: [Step]
        let previousTurns: [Date?]
        let writing: Set<UInt64>
        let replies: [UInt64: String]
        let todos: [TodoStepView]
        let replyEnds: Set<UInt64>
        let checkpointsByRun: [String: Hermesh_Session_V1_Checkpoint]
    }

    private static let maxSharedSessions = 12
    private static var sharedEntries: [String: CachedEntry] = [:]
    private static var sharedOrder: [String] = []

    private var key: Key?
    private var steps: [Step] = []
    private var previousTurns: [Date?] = []
    private var writing: Set<UInt64> = []
    private var replies: [UInt64: String] = [:]
    private var todos: [TodoStepView] = []
    private var replyEnds: Set<UInt64> = []
    private var checkpointsByRun: [String: Hermesh_Session_V1_Checkpoint] = [:]

    func resolve(
        _ proj: Hermesh_Session_V1_SessionProjection?,
        sessionID: String,
        running: Bool = false
    ) -> (
        steps: [Step],
        previousTurns: [Date?],
        writing: Set<UInt64>,
        replies: [UInt64: String],
        todos: [TodoStepView],
        replyEnds: Set<UInt64>,
        checkpointsByRun: [String: Hermesh_Session_V1_Checkpoint]
    ) {
        let items = proj?.items ?? []
        let last = items.last
        let prev = items.count >= 2 ? items[items.count - 2] : nil
        let nextKey = Key(
            sessionID: sessionID,
            lastEventSeq: proj?.session.progress.lastEventSeq ?? 0,
            firstItemSeq: items.first?.seq ?? 0,
            hasEarlier: proj?.hasEarlierItems ?? false,
            itemCount: items.count,
            lastItemID: last?.itemID ?? "",
            lastTextLen: last?.text.utf8.count ?? 0,
            lastStatus: last?.status ?? "",
            lastStreaming: last?.streaming ?? false,
            prevTextLen: prev?.text.utf8.count ?? 0,
            runCount: proj?.runs.count ?? 0,
            lastRunStatus: proj?.runs.last?.status.rawValue ?? 0,
            reqCount: proj?.requests.count ?? 0,
            lastReqStatus: proj?.requests.last?.status.rawValue ?? 0,
            running: running,
            ckptCount: proj?.checkpoints.count ?? 0,
            lastCkptID: proj?.checkpoints.last?.checkpointID ?? ""
        )
        if key == nextKey {
            return (steps, previousTurns, writing, replies, todos, replyEnds, checkpointsByRun)
        }
        if let shared = Self.sharedEntries[sessionID], shared.key == nextKey {
            if let idx = Self.sharedOrder.firstIndex(of: sessionID), idx + 1 < Self.sharedOrder.count {
                Self.sharedOrder.remove(at: idx)
                Self.sharedOrder.append(sessionID)
            }
            key = shared.key
            steps = shared.steps
            previousTurns = shared.previousTurns
            writing = shared.writing
            replies = shared.replies
            todos = shared.todos
            replyEnds = shared.replyEnds
            checkpointsByRun = shared.checkpointsByRun
            return (steps, previousTurns, writing, replies, todos, replyEnds, checkpointsByRun)
        }
        let builtSteps = groupSteps(sessionTranscript(proj))
        var builtPrev = [Date?](repeating: nil, count: builtSteps.count)
        var seenTurn: Date?
        for (idx, step) in builtSteps.enumerated() {
            builtPrev[idx] = seenTurn
            if case .item(.turn(_, _, let at, _)) = step {
                seenTurn = at
            }
        }
        let builtWriting = sessionLiveReplies(proj)
        let builtReplies = turnReplies(builtSteps, running: running)
        let builtTodos = activeTodoSteps(proj)
        let isRunning: Bool = switch proj?.session.status {
        case .preparing?, .running?, .waitingInput?, .queued?: true
        default: false
        }
        var builtEnds: Set<UInt64> = []
        var lastAgentSeq: UInt64?
        for step in builtSteps {
            if case .item(let item) = step {
                switch item {
                case .agent(let seq, _, _):
                    lastAgentSeq = seq
                case .turnEnd, .turn:
                    if let last = lastAgentSeq {
                        builtEnds.insert(last)
                        lastAgentSeq = nil
                    }
                default:
                    break
                }
            }
        }
        if !isRunning, let last = lastAgentSeq {
            builtEnds.insert(last)
        }
        var builtCkpts: [String: Hermesh_Session_V1_Checkpoint] = [:]
        for cp in proj?.checkpoints ?? [] where !cp.runID.isEmpty {
            builtCkpts[cp.runID] = cp
        }
        key = nextKey
        steps = builtSteps
        previousTurns = builtPrev
        writing = builtWriting
        replies = builtReplies
        todos = builtTodos
        replyEnds = builtEnds
        checkpointsByRun = builtCkpts
        if !sessionID.isEmpty, !builtSteps.isEmpty {
            let entry = CachedEntry(
                key: nextKey,
                steps: builtSteps,
                previousTurns: builtPrev,
                writing: builtWriting,
                replies: builtReplies,
                todos: builtTodos,
                replyEnds: builtEnds,
                checkpointsByRun: builtCkpts
            )
            Self.sharedEntries[sessionID] = entry
            if let idx = Self.sharedOrder.firstIndex(of: sessionID) {
                Self.sharedOrder.remove(at: idx)
            }
            Self.sharedOrder.append(sessionID)
            while Self.sharedOrder.count > Self.maxSharedSessions {
                let evict = Self.sharedOrder.removeFirst()
                Self.sharedEntries.removeValue(forKey: evict)
            }
        }
        return (builtSteps, builtPrev, builtWriting, builtReplies, builtTodos, builtEnds, builtCkpts)
    }
}

struct RewindTurnOption: Identifiable {
    var id: Int { turn }
    let turn: Int
    let text: String
    let attachments: [Hermesh_Session_V1_AttachmentRef]
    let checkpointID: String
    let hasGitCheckpoint: Bool
}

struct RewindSheetTarget: Identifiable {
    let id = UUID()
    let sessionID: String
    let machineID: String
    let turn: Int
    let turns: [RewindTurnOption]
    let text: String
    let attachments: [Hermesh_Session_V1_AttachmentRef]
    let checkpointID: String
    let hasGitCheckpoint: Bool
    let activeBgCount: Int
    let running: Bool
    let hasDraft: Bool
}

private struct RewindSessionSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let target: RewindSheetTarget
    let onDone: (Hermesh_Session_V1_RewindMode, String, [Hermesh_Session_V1_AttachmentRef]) -> Void

    @State private var selectedTurn: Int
    @State private var mode: Hermesh_Session_V1_RewindMode
    @State private var diffLoaded = false
    @State private var diffFailed = false
    @State private var diffStat: Hermesh_Session_V1_DiffStat?
    @State private var busy = false

    init(target: RewindSheetTarget, onDone: @escaping (Hermesh_Session_V1_RewindMode, String, [Hermesh_Session_V1_AttachmentRef]) -> Void) {
        self.target = target
        self.onDone = onDone
        _selectedTurn = State(initialValue: target.turn)
        _mode = State(initialValue: target.hasGitCheckpoint ? .conversationAndCode : .conversationOnly)
    }

    private var activeOption: RewindTurnOption {
        target.turns.first { $0.turn == selectedTurn } ?? RewindTurnOption(
            turn: target.turn,
            text: target.text,
            attachments: target.attachments,
            checkpointID: target.checkpointID,
            hasGitCheckpoint: target.hasGitCheckpoint
        )
    }

    private var filesChanged: Int { Int(diffStat?.filesChanged ?? 0) }
    private var hasCodeChanges: Bool {
        activeOption.hasGitCheckpoint && (!diffLoaded || diffFailed || filesChanged > 0)
    }
    private var effectiveMode: Hermesh_Session_V1_RewindMode {
        hasCodeChanges ? mode : .conversationOnly
    }

    private var previewText: String {
        let trimmed = activeOption.text.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { return trimmed }
        return activeOption.attachments.map(\.name).filter { !$0.isEmpty }.joined(separator: ", ")
    }

    var body: some View {
        NavigationStack {
            Form {
                if target.turns.count > 1 {
                    Section("Choose Message") {
                        ForEach(target.turns) { opt in
                            let label = opt.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                                ? opt.attachments.map(\.name).joined(separator: ", ")
                                : opt.text.trimmingCharacters(in: .whitespacesAndNewlines)
                            Button {
                                selectedTurn = opt.turn
                                if !opt.hasGitCheckpoint { mode = .conversationOnly }
                            } label: {
                                HStack {
                                    Text("#\(opt.turn)").font(.caption.monospacedDigit()).foregroundStyle(.secondary)
                                    Text(verbatim: label).lineLimit(1).foregroundStyle(.primary)
                                    Spacer()
                                    if opt.turn == activeOption.turn {
                                        Image(systemName: "checkmark").foregroundStyle(Color.accentColor)
                                    }
                                }
                            }
                            .tint(.primary)
                        }
                    }
                } else if !previewText.isEmpty {
                    Section("Selected Message") {
                        Text(verbatim: previewText)
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                            .lineLimit(2)
                    }
                }

                if !activeOption.hasGitCheckpoint {
                    Section {
                        Text("This folder has no Git checkpoints. Messages from here onward will be rewound and this prompt will return to the composer.")
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                    }
                } else if diffLoaded && !diffFailed && filesChanged == 0 {
                    Section {
                        Text("No workspace files changed after this point. Messages from here onward will be rewound and this prompt will return to the composer.")
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                    }
                } else {
                    Section {
                        modeRow(.conversationAndCode,
                                title: String(localized: "Code and Conversation"),
                                subtitle: String(localized: "Restore workspace files to before this message and rewind later turns."))
                        modeRow(.conversationOnly,
                                title: String(localized: "Conversation Only"),
                                subtitle: String(localized: "Keep current workspace files untouched and rewind later turns."))
                        modeRow(.codeOnly,
                                title: String(localized: "Code Only"),
                                subtitle: String(localized: "Restore workspace files to before this message while keeping the conversation."))
                    } header: {
                        Text("Restore")
                    } footer: {
                        if diffLoaded && !diffFailed && filesChanged > 0 {
                            Text("\(filesChanged) file(s) changed since before this message (+\(Int(diffStat?.insertions ?? 0)) −\(Int(diffStat?.deletions ?? 0))).")
                        }
                    }
                }

                if target.running || (target.activeBgCount > 0 && effectiveMode != .codeOnly) || (target.hasDraft && effectiveMode != .codeOnly) {
                    Section {
                        if target.running {
                            Label("The active turn will be interrupted first.", systemImage: "stop.circle")
                                .font(.footnote).foregroundStyle(.secondary)
                        }
                        if target.activeBgCount > 0 && effectiveMode != .codeOnly {
                            Label("Running background tasks in this session will stop.", systemImage: "terminal")
                                .font(.footnote).foregroundStyle(.secondary)
                        }
                        if target.hasDraft && effectiveMode != .codeOnly {
                            Label("Your unsent draft in the composer will be replaced by this message.", systemImage: "square.and.pencil")
                                .font(.footnote).foregroundStyle(.secondary)
                        }
                    }
                }
            }
            .navigationTitle(String(localized: "Rewind to Here?"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                        .disabled(busy)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(effectiveMode == .codeOnly ? String(localized: "Restore Code") : String(localized: "Rewind"), role: .destructive) {
                        confirm()
                    }
                    .disabled(busy)
                    .accessibilityIdentifier("rewind-confirm")
                }
            }
            .task(id: "\(activeOption.turn):\(activeOption.checkpointID)") {
                guard activeOption.hasGitCheckpoint, let api = model.api else {
                    diffLoaded = true
                    diffFailed = false
                    diffStat = nil
                    return
                }
                diffLoaded = false
                diffFailed = false
                do {
                    let res = try await api.getSessionDiff(target.sessionID, checkpointID: activeOption.checkpointID, machineID: target.machineID, statOnly: true)
                    diffStat = res.stat
                    diffLoaded = true
                } catch {
                    diffFailed = true
                    diffLoaded = true
                }
            }
        }
    }

    private func modeRow(_ value: Hermesh_Session_V1_RewindMode, title: String, subtitle: String) -> some View {
        Button {
            mode = value
        } label: {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: effectiveMode == value ? "checkmark.circle.fill" : "circle")
                    .foregroundStyle(effectiveMode == value ? Color.accentColor : .secondary)
                    .padding(.top, 2)
                VStack(alignment: .leading, spacing: 2) {
                    Text(verbatim: title).font(.subheadline.weight(.medium)).foregroundStyle(.primary)
                    Text(verbatim: subtitle).font(.caption).foregroundStyle(.secondary)
                }
            }
        }
        .tint(.primary)
        .disabled(busy)
    }

    private func confirm() {
        guard let api = model.api else { return }
        busy = true
        let chosen = activeOption
        let chosenMode = effectiveMode
        Task {
            defer { busy = false }
            do {
                var req = Hermesh_Session_V1_RollbackCheckpointRequest()
                req.sessionID = target.sessionID
                req.checkpointID = chosen.checkpointID
                req.beforeRunOrdinal = UInt32(chosen.turn)
                req.mode = chosenMode
                req.restoreFiles = chosenMode != .conversationOnly
                req.interruptActive = true
                _ = try await api.rollbackCheckpoint(req)
                dismiss()
                onDone(chosenMode, chosen.text, chosen.attachments)
            } catch {
                model.report(error)
            }
        }
    }
}

/// A permission mode's name, as the composer's menu lists it.
func runtimeModeName(_ m: Hermesh_Identity_V1_RuntimeMode) -> String {
    switch m {
    case .supervised: String(localized: "Supervised")
    case .autoEdits: String(localized: "Auto-Accept Edits")
    case .fullAccess: String(localized: "Full Access")
    default: String(localized: "Smart Auto")
    }
}
