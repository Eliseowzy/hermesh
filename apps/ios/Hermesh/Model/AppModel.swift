import Foundation
import HermeshHer
import HermeshKit
import HermeshProto
import HermeshSessions
import Network
import Observation
import os
import SwiftUI
import UserNotifications

private let appConnLog = Logger(subsystem: "ai.hermesh.app", category: "connectivity")

/// Where the side menu leads.
enum Root: Hashable {
    case her, overview, sessions, grants, machines
    /// A new session: what its entry asked for (empty: as last time).
    case newSession(SectionNewTarget = SectionNewTarget())
    case session(String)

    /// A page with a large title (Her's, the overview's, the sessions hub's and a session's are in the bar or custom).
    var titleLarge: Bool {
        switch self {
        case .her, .overview, .sessions, .session, .newSession: false
        default: true
        }
    }
}

/// A project Add a Project just added, for the new-session page it was opened from to take.
struct AddedProject: Equatable {
    let machineID: String
    let projectID: String
    let worktree: Bool
}

/// Pages pushed onto the main or account navigation stack.
enum Route: Hashable {
    case machines, grants
    case sessions // full Sessions Hub pushed from the overview's See All
    case session(String)
    case grant(String) // grant id
    case machine(String) // machine id: its environment page (docs/settings-environments.md §5.9)
    case machineAgent(String, String) // machine id, agent provider
    case environmentName(String) // machine id
    case providers(String) // machine id
    case network(String) // machine id
    case projects(String) // machine id
    case project(String, String) // machine id, project id
    case environmentHer(String) // machine id
    case remoteDesktop(String) // machine id
    case storage(String) // machine id
    case storageProject(String, String) // machine id, project id
    case account // the account, from Settings
    case devices // the trusted devices, from Settings
    case sharing // what this owner shares and what is shared with it (docs/collaboration.md §3.1)
    case appearance
    case notifications
    case herSettings // the environment's Her shown
    case herConnectors // the environment's connectors (docs/her-connectors-v2-demo.html)
    case herConnector(String) // one of them, by name
    case herConnectorTools(String) // the tools of one, by its name
    case herConnectorGroup(String) // the whole of a group the page offers, by its id
    case herChannels // her chat channels (docs/her-channels.md §4.6)
    case herChannelAdd(String) // adding one: "feishu", "telegram", "lark" or "feishuByHand"
    case herChannelAccount(String) // one account, by id
    case herChannelPlace(String, String) // one place of an account: account id, place key
    case progress // the work Her sent out (docs/her-team.md §15), from her page's top
    case progressAgent(String) // a sub-agent of Her's: its record
    case routines // Her's scheduled tasks, from her page's top
    case herFiles // the files Her sent (docs/her-deliverables.md §3.3), from her page's top
    case sessionFile(String, String, String, Int, Int) // a session's file (docs/session-files.md §4): session, turn, path, line, last line
    case sessionFolder(String, String) // a folder of a session's, as it is now: session, folder ("" for its own)
    case sessionAttachment(String, String, Hermesh_Session_V1_AttachmentRef) // a file the owner sent with a prompt: session, machine, the file
    case routine(String) // one of them, by id
    case routineRun(String, String) // a run of one: routine id, run id
    case herMemory // what Her remembers (docs/her-memory.md)
    case herModel // her model and thinking, and the model sign-ins of her environment
    case herModelChoice // choosing Her's model, holding her connections while browsing
    case herProvider(String) // a model provider's models, by its id
    case herEnvironment // where Her runs: the environments, storage, the console, turning her off
    case herStorage // where her data is on her machine
    case herConsole // the environment's console, the web page
    case herSkills // her skills
    case herSkill(String) // one of them, by its folder
    case herSearch // web search
    case herBrowser // the browsers she uses

    func isSessionPreview(for sessionID: String) -> Bool {
        switch self {
        case .sessionFile(let sid, _, _, _, _),
             .sessionFolder(let sid, _),
             .sessionAttachment(let sid, _, _):
            return sid == sessionID
        default:
            return false
        }
    }
}

/// Sheets over everything.
enum SheetKind: Identifiable, Hashable {
    case account
    case pairing(String) // pairing code
    case sessionInfo(String)
    case sessionChanges(String, Int) // session id, turn ordinal (0 = all)
    case renew(String) // grant id
    case scope(String) // grant id
    /// mcp: opened on MCP (after turning it on from there).
    case connectAgent(mcp: Bool = false)
    /// Turning MCP connections on (docs/connect-methods.md); thenConnect: back to Connect Your Agent.
    case mcpOn(thenConnect: Bool = false)
    case addMachine
    case enterCode
    case scan
    case addDevice
    case addProject(String, forSession: Bool = false) // machine id; from a new session, which takes it
    /// A new project group on a machine: of the repositories in root, or of its Git projects when root is empty.
    case addGroup(String, root: String = "", forSession: Bool = false, keeping: String = "")
    case search
    /// What is left of each coding agent's account, and what was used, from the account menu.
    case usageLimits
    /// Cross-environment session move confirmation & resolver (session id, target machine id).
    case migrateSession(String, String)
    /// An agent's doorbell: see and change it.
    case wake(String, String, Wake) // client id, the agent's name
    /// Sharing a session with another person (docs/collaboration.md §3): its share panel, by session id; who can
    /// see a session shared with this owner; an invite link opened here.
    case share(String)
    /// Sharing a session as a web page (docs/session-web-share.md), by session id.
    case publish(String)
    case acceptShare(String)

    var id: Self { self }
}

/// A short confirmation at the bottom, with Undo when the action can be undone.
struct Toast: Identifiable, Equatable {
    let id = UUID()
    let text: String
    var undo: (@MainActor () -> Void)?

    static func == (a: Toast, b: Toast) -> Bool { a.id == b.id }
}

/// Why what the app shows is not current, while it is not: the sync line
/// at the top of the pages says so.
enum Sync: Equatable {
    /// Connecting to the relay, or the world not read yet since the app came to the front.
    case connecting
    /// The relay has not been reached for a while: what shows is last known.
    case offline
    /// Reading a machine again (by its name), or that many.
    case machine(String)
    case machines(Int)

    var text: String {
        switch self {
        case .connecting: String(localized: "Connecting to Hermesh…")
        case .offline: String(localized: "Can’t reach Hermesh")
        case .machine(let name): String(localized: "Updating from \(name)…")
        case .machines(let n): String(localized: "Updating from \(n) machines…")
        }
    }
}

/// Everything the app shows, kept current while it is in front: the owner's
/// world as the in-process hermeshd pushes it (Watch), nothing polled;
/// older sessions are paged. What it last showed is kept on the phone, so
/// that a launch shows it at once while the Watch brings it up to date.
@Observable
final class AppModel {
    /// The one model: the app's scene and its notification handling share it.
    static let shared = AppModel()

    enum Phase: Equatable {
        case starting
        case failed(String)
        case onboarding
        case ready
    }

    var phase: Phase = .starting
    var status = StatusResponse()
    let signer = Signer()
    var newSessionSeq: UInt64 = 0

    private struct PendingArchiveState: Equatable {
        var archived: Bool
        var at: Date
    }

    @ObservationIgnored private var sessionsCacheRev: UInt64 = 0
    @ObservationIgnored private var sessionsBuiltRev: UInt64 = .max
    @ObservationIgnored private var cachedSessionsList: [Session] = []
    @ObservationIgnored private var cachedSessionByID: [String: Session] = [:]
    @ObservationIgnored private var cachedHerChildren: [String: [Session]] = [:]
    @ObservationIgnored private var searchTextCache: [String: (rev: String, text: String)] = [:]

    private func rebuildSessionsCacheIfNeeded() {
        guard sessionsBuiltRev != sessionsCacheRev else { return }
        let base = withKnownState(heldSessions, unreachable: Set(unreachable.map(\.machineID)))
        let list: [Session]
        if pendingArchived.isEmpty {
            list = base
        } else {
            list = base.map { s in
                guard let p = pendingArchived[s.sessionID], (s.status == .archived) != p.archived else { return s }
                var copy = s
                copy.status = p.archived ? .archived : .idle
                copy.updatedAt = .init(date: p.at)
                return copy
            }
        }
        var byID: [String: Session] = [:]
        byID.reserveCapacity(list.count)
        for s in list { byID[s.sessionID] = s }
        cachedSessionsList = list
        cachedSessionByID = byID
        cachedHerChildren = childrenOf(list, nest: true)
        sessionsBuiltRev = sessionsCacheRev
    }

    /// As screens show them, wherever they started: those of a machine that cannot be read now with their state unknown (withKnownState).
    var sessions: [Session] {
        _ = heldSessions.count
        _ = unreachable.count
        _ = pendingArchived.count
        rebuildSessionsCacheIfNeeded()
        return cachedSessionsList
    }
    var sessionsRevision: UInt64 {
        _ = sessions
        return sessionsBuiltRev
    }
    /// As hermeshd last told of them.
    private var heldSessions: [Session] = [] {
        didSet { sessionsCacheRev &+= 1 }
    }
    /// Optimistic archive/unarchive overrides while the RPC is in flight.
    private var pendingArchived: [String: PendingArchiveState] = [:] {
        didSet {
            sessionsCacheRev &+= 1
            reconcileReadState()
        }
    }
    /// Local read watermark for freshly completed sessions, persisted per device.
    @ObservationIgnored private var readState: SessionReadState?
    /// The turns this run told each session's machine the owner saw.
    @ObservationIgnored private var seenTold: [String: UInt32] = [:]
    @ObservationIgnored private var tidyTask: Task<Void, Never>?
    /// Sessions that cleanly completed a turn since the owner last viewed them.
    private(set) var unreadSessionIDs: Set<String> = []
    @ObservationIgnored private var archiveOps: [String: UInt64] = [:]
    @ObservationIgnored private var archiveChain: Task<Void, Never>?
    @ObservationIgnored private var awaitingCleanupTitles: [String: String] = [:]
    /// Set by Add a Project once it added one; the new-session page takes it.
    var addedProject: AddedProject?
    /// Last-seen workspace storage snapshot per machine for instant Storage rendering.
    var workspaceSnapshots: [String: Hermesh_Machine_V1_ListWorkspacesResponse] = [:]
    /// Active Remote Desktop session opened from any session, Her or environment page.
    var activeScreen: ScreenSession?
    var loadingOlder = false
    var noOlder = false
    var unreachable: [Unreachable] = [] {
        didSet { sessionsCacheRev &+= 1 }
    }
    var machines: [Machine] = [] {
        didSet {
            searchTextCache.removeAll(keepingCapacity: true)
            if herLater, machines.contains(where: \.her.enabled) { herLater = false } // she runs now: the choice is over
        }
    }
    // Read the last maintenance report while a machine is unreachable.
    func providerMachine(_ machine: Machine) -> Machine {
        guard !machine.hasStatus, let last = knownMachineStatus[machine.machineID] else { return machine }
        var held = machine
        held.status = last
        held.online = false
        return held
    }
    var clients: [Client] = [] {
        didSet { searchTextCache.removeAll(keepingCapacity: true) }
    }
    var devices: [Device] = []
    /// Who this owner shares sessions with, and who shares with it (docs/collaboration.md; Sharing.swift).
    var sharing = Sharing()
    /// The sessions this owner shares as web pages (Published.swift).
    var published = Hermesh_Local_V1_PublishedSessions()
    /// Notifying only the device in use (docs/notifications-presence.md); nil with a relay that cannot.
    private(set) var activity: Hermesh_Local_V1_Activity?
    private var activityTask: Task<Void, Never>?
    private var activityTold: Task<Void, Never>?
    /// The shared session this owner is leaving (DropShare): its page goes without saying it was stopped.
    var droppingShare = ""
    var projects: [Project] = []
    var pairings: [PairingDetails] = []
    /// Today's work counted, for the team panel's head.
    var work: [WorkPeriod: RangeWork] = [:]
    /// Which of the overview's views shows, and the answers its numbers asked for.
    let stats: StatsModel
    var now = Date()
    /// There is a world to show: kept from before, or watched.
    var hasWorld = false
    /// The Watch's first message came since the app came to the front.
    var watched = false
    /// Since when the relay has not been reached, while it is not.
    var relayDownSince: Date?
    /// Current iPhone network interface summary ("wifi", "cell", "wired", "offline", or "").
    var networkKind = ""
    /// The last conversations opened.
    @ObservationIgnored let conversations: Conversations
    /// Unsent composer drafts per session and for New Session.
    @ObservationIgnored let drafts: ComposerDraftStore
    /// Resolved file tags of recent sessions, so reopening one needs no second wait.
    @ObservationIgnored let sessionFiles = SessionFilesCache()
    /// Sessions opened right after Send on what it knew (SessionPage): their page reads them whole once.
    @ObservationIgnored var seededSessions: Set<String> = []
    /// The Her entry: the environment shown, and each one's chat.
    let her: HerPlace
    let isDemo: Bool
    var demoAppearance = ProcessInfo.processInfo.arguments.contains("-DemoDarkAppearance") ? "dark" : "system"

    /// Why what shows is not current, while it is not (the sync line).
    var sync: Sync? {
        guard phase == .ready else { return nil }
        if !watched { return .connecting }
        if !status.relayConnected {
            if let d = relayDownSince, now.timeIntervalSince(d) > 10 { return .offline }
            return .connecting
        }
        let reading = machines.filter(\.syncing)
        if reading.count == 1 { return .machine(reading[0].machineName) }
        if reading.count > 1 { return .machines(reading.count) }
        return nil
    }

    /// The sync line's: as sync, but nothing for a wait under 400 ms, and
    /// once shown for at least 500 ms, so that a short wait never flashes.
    var shownSync: Sync?
    @ObservationIgnored private var syncShownAt = Date.distantPast

    /// Follows sync into shownSync (run again at each change of it).
    func showSync(_ sync: Sync?) async {
        if let sync {
            if shownSync == nil {
                try? await Task.sleep(for: .milliseconds(400))
                guard !Task.isCancelled else { return }
                syncShownAt = .now
            }
            shownSync = sync
        } else if shownSync != nil {
            let left = 0.5 - Date.now.timeIntervalSince(syncShownAt)
            if left > 0 { try? await Task.sleep(for: .seconds(left)) }
            guard !Task.isCancelled else { return }
            shownSync = nil
        }
    }

    // Navigation
    /// Her's page first (docs/her-team.md §4.1); Work once the owner put her first run off.
    var root: Root = .overview {
        didSet { if root != oldValue { reconcileReadState() } }
    }
    @ObservationIgnored private var startSettled = false
    /// "Not Now" on Her's first run: Work is the first page until a machine runs her. Kept on this iPhone.
    var herLater = false { didSet { save(herLater, "herLater") } }
    var path: [Route] = [] {
        didSet {
            if path != oldValue {
                hideKeyboard()
                reconcileReadState()
            }
        }
    }
    /// The root page scrolled far enough that its title is small.
    var rootTitleSmall = false
    var drawerOpen = false {
        didSet {
            if drawerOpen && !oldValue {
                hideKeyboard()
                drawerGitRefreshTask?.cancel()
                drawerGitRefreshTask = Task {
                    try? await Task.sleep(for: .milliseconds(350))
                    guard !Task.isCancelled, self.drawerOpen else { return }
                    await self.refreshGitStatus()
                }
            } else if !drawerOpen {
                drawerGitRefreshTask?.cancel()
                drawerGitRefreshTask = nil
                if oldValue { reconcileReadState() }
            }
        }
    }
    /// How a wide screen is shared (regular width, wider than tall): the menu stands beside the page, expanded
    /// or as its rail (docs/iphone-app.md). Nil on any other screen.
    var wide: WideLayout?
    /// Whether the system stands its bars on the side of the screen (iPhone Duo closed, or open and on its side).
    var verticalBars = false
    /// Whether the root container has a physical system vertical bar (`traitCollection.verticalBarEdge != .unspecified`).
    var physicalVerticalBars = false
    /// The menu stands beside the page, or its rail does: no menu button then.
    var menuBeside: Bool { wide != nil }
    /// The owner shrank the menu that stands beside the page to its rail, and how wide they dragged it; kept
    /// on this iPhone.
    var menuRail = false {
        didSet {
            if menuRail != oldValue { hideKeyboard() }
            save(menuRail, "menuRail")
        }
    }
    var menuWidth: Double = 322 { didSet { save(menuWidth, "menuWidth") } }
    /// The expanded menu in view beside the page.
    var menuInView: Bool { wide.map { !$0.rail } ?? false }
    /// The session the menu opened, while its page is in front: its row is the current one.
    var chosenSession: String? {
        guard path.isEmpty else { return nil }
        if case .session(let id) = root { return id }
        return nil
    }
    /// The session currently visible to the owner, whether opened from the sidebar or pushed onto the navigation stack.
    var visibleSessionID: String? {
        if case .session(let id) = path.last { return id }
        if path.isEmpty, case .session(let id) = root { return id }
        return nil
    }
    /// Whether the page currently in front shows a trailing side panel beside its conversation.
    var trailingPanelOpen: Bool {
        guard let id = visibleSessionID, session(id)?.isHerConversation != true else { return false }
        let files = sessionFiles.model(id, api: api)
        return files.panelOpen || files.backgroundPanelOpen
    }
    /// Pops any narrow-screen file, folder or attachment pages of `sessionID` from the top of the stack
    /// once a wide screen's side panel takes them over.
    func popSessionPreviews(for sessionID: String) {
        var trimmed = path
        while let last = trimmed.last, last.isSessionPreview(for: sessionID) {
            trimmed.removeLast()
        }
        if trimmed != path {
            path = trimmed
        }
    }
    var accountPresented = false {
        didSet {
            if accountPresented && !oldValue { hideKeyboard() }
            if !accountPresented { accountPath = [] }
            if !accountPresented && oldValue { reconcileReadState() }
        }
    }
    var accountPath: [Route] = []
    var sheet: SheetKind? {
        didSet {
            if sheet != nil && sheet != oldValue { hideKeyboard() }
            if sheet == nil && oldValue != nil { reconcileReadState() }
        }
    }
    /// How the session list is laid out, whether it shows archived sessions,
    /// and its collapsed sections ("grouping:key"); kept on this iPhone.
    var listView = SessionListLayout() { didSet { save(listView, "listView") } }
    var showArchived = false { didSet { save(showArchived, "showArchived") } }
    var collapsed: Set<String> = [] { didSet { save(collapsed, "collapsed") } }
    var collapsedTrees: Set<String> = [] { didSet { save(collapsedTrees, "collapsedTrees") } }
    var pinnedOrder: [String] = [] { didSet { save(pinnedOrder, "pinnedOrder") } }
    var activeOrder: [String] = [] { didSet { save(activeOrder, "activeOrder") } }
    var sectionOrder: [String: [String]] = [:] { didSet { save(sectionOrder, "sectionOrder") } }
    @ObservationIgnored var draggingSessionID: String?
    var sessionDropHighlight: SessionDropHighlight?
    var migrations: [String: SessionMigrationJob] = [:]
    @ObservationIgnored var migrationTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored var migrationClearTasks: [String: Task<Void, Never>] = [:]
    var toast: Toast?
    var problem: String?
    /// Pairing requests the owner put off ("Deny"): hidden until they expire.
    var dismissedPairings: Set<String> = [] {
        didSet {
            let added = dismissedPairings.subtracting(oldValue)
            guard !added.isEmpty else { return }
            for code in added { lookedUpPairings.removeValue(forKey: code) }
            pairings.removeAll { added.contains($0.code) }
            for code in added { resolveBadgeItem("pairing:\(code)") }
        }
    }
    /// A hermesh:// link the app was opened with, for onboarding.
    var onboardingLink: URL?
    /// A hermesh://share invite link opened before the app entered `.ready`.
    var pendingShareInvite: URL?
    /// The first run's sample workspace shows: it keeps the app's own look, not the first run's ink.
    var inDemo = false
    /// Just set up or joined: the first page after the first run is met once (Her's arrival).
    var arrived = false

    init(demo: DemoService? = nil) {
        isDemo = demo != nil
        stats = StatsModel(isDemo: demo != nil)
        #if targetEnvironment(simulator)
        let switchPerfDir: URL? = demo != nil && ProcessInfo.processInfo.arguments.contains("-DemoSwitchPerf")
            ? FileManager.default.temporaryDirectory.appendingPathComponent("hermesh-switch-perf-\(UUID().uuidString)", isDirectory: true)
            : nil
        #else
        let switchPerfDir: URL? = nil
        #endif
        conversations = Conversations(persistent: demo == nil || switchPerfDir != nil, directoryOverride: switchPerfDir)
        drafts = ComposerDraftStore(persistent: demo == nil)
        her = HerPlace(persistent: demo == nil)
        if let demo { active = true; api = AppAPI(demo: demo); root = .her; return }
        listView = Self.saved("listView") ?? SessionListLayout()
        showArchived = Self.saved("showArchived") ?? false
        collapsed = Self.saved("collapsed") ?? []
        collapsedTrees = Self.saved("collapsedTrees") ?? []
        pinnedOrder = Self.saved("pinnedOrder") ?? []
        activeOrder = Self.saved("activeOrder") ?? []
        sectionOrder = Self.saved("sectionOrder") ?? [:]
        menuRail = Self.saved("menuRail") ?? false
        menuWidth = Self.saved("menuWidth") ?? 322
        herLater = Self.saved("herLater") ?? false
        readState = Self.saved("readState")
        root = herLater ? .overview : .her
    }

    private func reconcileReadState(deletedIDs: [String] = [], explicitViewedID: String? = nil) {
        guard hasWorld else { return }
        let viewed = explicitViewedID ?? ((!drawerOpen || menuBeside) ? visibleSessionID : nil)
        let result = reconcileSessionReadState(
            readState,
            sessions: sessions,
            now: Date(),
            viewedSessionID: viewed,
            foreground: explicitViewedID != nil || active,
            deletedIDs: deletedIDs
        )
        if result.changed {
            readState = result.state
            save(result.state, "readState")
        }
        let nextUnread = unreadCompletedSessionIDs(sessions, state: readState)
        if nextUnread != unreadSessionIDs {
            unreadSessionIDs = nextUnread
        }
        reportSeen(viewed)
    }

    /// Tells the session's machine that the owner has seen how its turn ended, for their other devices
    /// (docs/notifications.md §4.1): only what really was on screen, unlike the local read watermark.
    private func reportSeen(_ viewed: String?) {
        guard !isDemo, active, sheet == nil, !accountPresented, let api,
              let s = viewed.flatMap(session), sharedSession(s.sessionID) == nil else { return }
        let turns = s.finishedTurns
        if let told = seenTold[s.sessionID], told > turns { seenTold[s.sessionID] = nil } // rewound
        guard turns > max(s.seenTurns, seenTold[s.sessionID] ?? 0) else { return }
        seenTold[s.sessionID] = turns
        Core.whenReady { Task { try? await api.markSeen(s.sessionID, turns: turns) } }
        tidyNotices()
    }

    private func save(_ v: some Encodable, _ key: String) {
        guard !isDemo else { return }
        UserDefaults.standard.set(try? JSONEncoder().encode(v), forKey: "sessions." + key)
    }

    private static func saved<T: Decodable>(_ key: String) -> T? {
        UserDefaults.standard.data(forKey: "sessions." + key).flatMap { try? JSONDecoder().decode(T.self, from: $0) }
    }

    @ObservationIgnored private(set) var api: AppAPI?
    @ObservationIgnored private var cursor: SessionCursor?
    @ObservationIgnored private var watchTask: Task<Void, Never>?
    @ObservationIgnored private var clockTask: Task<Void, Never>?
    @ObservationIgnored private var toastTask: Task<Void, Never>?
    @ObservationIgnored private var workTask: Task<Void, Never>?
    @ObservationIgnored private var workVersion: UInt64 = 0
    @ObservationIgnored private var herKeptVersion: UInt64 = 0
    /// True only after the background grace window expires and active streams/core are paused.
    var isBackgroundPaused = false
    @ObservationIgnored private var saveTask: Task<Void, Never>?
    @ObservationIgnored private var pauseGraceTask: Task<Void, Never>?
    @ObservationIgnored private var bgTaskID: UIBackgroundTaskIdentifier = .invalid
    private static let backgroundGraceDuration: Duration = .seconds(15)
    @ObservationIgnored private var active = false
    @ObservationIgnored private var network: NWPathMonitor?
    @ObservationIgnored private var networkSeen: String?
    @ObservationIgnored private var networkPending = false
    @ObservationIgnored private var foregroundAt: Date?
    @ObservationIgnored private var loggedFirstReset = false
    @ObservationIgnored private var knownMachineStatus: [String: Hermesh_Machine_V1_MachineStatus] = [:]
    @ObservationIgnored private var gitScheduler: GitRefreshScheduler?
    @ObservationIgnored private var visibleSessionIDs: Set<String> = []
    @ObservationIgnored private var hadVisibleSnapshot = false
    @ObservationIgnored private var drawerGitRefreshTask: Task<Void, Never>?
    @ObservationIgnored private var syncedBadgeItems: Set<String>?
    @ObservationIgnored private var lookedUpPairings: [String: PairingDetails] = [:]

    // MARK: Lifecycle

    func start() async {
        if isDemo {
            await refreshStatus()
            phase = .ready
            begin()
            return
        }
        if api == nil {
            do {
                api = AppAPI(live: try Core.start())
            } catch {
                phase = .failed(error.localizedDescription)
                return
            }
            signer.start(api!.live!)
            let kept = restoreWorld()
            if kept != nil { phase = .ready } // shown at once; the status, which the core has at hand, confirms it
            watchNetwork()
        }
        // The core answers from memory, never waiting on the network: an
        // error means it is not answering at all, not that this iPhone
        // belongs to no one.
        var answered = false
        for attempt in 0 ..< 5 {
            if let s = try? await api?.status() {
                status = s
                answered = true
                break
            }
            try? await Task.sleep(for: .milliseconds(200 * (attempt + 1)))
        }
        guard answered else {
            if phase != .ready { phase = .failed(String(localized: "The Hermesh core isn’t answering. Quit the app and open it again.")) }
            return
        }
        if !status.initialized || status.signedOut || (hasWorld && keptOwner != status.ownerID) {
            forgetWorld(keepOwnerPrefs: status.initialized && status.signedOut && (!hasWorld || keptOwner == status.ownerID))
        }
        phase = (status.initialized && !status.signedOut) ? .ready : .onboarding
        if active && phase == .ready { begin() }
        if phase == .ready {
            await consumePendingLinksOnReady()
        }
    }

    /// The app came to the front: keep everything current.
    func foreground() {
        active = true
        reconcileReadState()
        foregroundAt = Date()
        loggedFirstReset = false
        let hadPendingGrace = pauseGraceTask != nil
        pauseGraceTask?.cancel()
        pauseGraceTask = nil
        endBackgroundAssertion()
        if isDemo {
            isBackgroundPaused = false
            begin()
            her.resume()
            sweepGitStatus(resetCooldown: true)
            return
        }
        // Short app switch (< 15 s): streams and Go core stayed live during the grace window!
        if hadPendingGrace && !isBackgroundPaused && watchTask != nil {
            flushNetworkChange()
            begin()
            her.resume()
            sweepGitStatus(resetCooldown: true)
            appConnLog.info("app.foreground instant_grace=true")
            return
        }
        // Back from a full pause, a new Watch begins: what shows is not
        // current until its first message.
        if watchTask == nil {
            watched = false
            relayDownSince = nil
        }
        // If the network switched while suspended, notify Go before Core.resume
        // so stale old-interface kept sockets are dropped upfront.
        if phase == .ready && networkPending {
            networkPending = false
            Core.networkChanged()
        }
        let fgAt = foregroundAt ?? Date()
        Core.resume { [self] in // the core listens again
            let resumeMs = Int(Date().timeIntervalSince(fgAt) * 1000)
            appConnLog.info("app.foreground core_ready_ms=\(resumeMs)")
            guard active else { return }
            isBackgroundPaused = false
            guard phase == .ready else { return }
            flushNetworkChange()
            begin()
            her.resume()
            // Queues a foreground sweep; flushed once `watch()` delivers its initial `reset` snapshot.
            sweepGitStatus(resetCooldown: true)
            Task { await askForNotifications() }
        }
    }

    private func endBackgroundAssertion() {
        guard bgTaskID != .invalid else { return }
        let id = bgTaskID
        bgTaskID = .invalid
        UIApplication.shared.endBackgroundTask(id)
    }

    private func performFullPause() {
        pauseGraceTask?.cancel()
        pauseGraceTask = nil
        guard !active else {
            endBackgroundAssertion()
            return
        }
        isBackgroundPaused = true
        watchTask?.cancel()
        clockTask?.cancel()
        workTask?.cancel()
        watchTask = nil
        clockTask = nil
        workTask = nil
        her.pause()
        if !isDemo {
            Core.pause()
        }
        endBackgroundAssertion()
    }

    /// The app went to the background: persist world asynchronously and hold a
    /// brief 15 s grace window via beginBackgroundTask so quick app switches
    /// (copying text / 2FA) return in 0 ms without tearing down active streams;
    /// longer backgrounding or OS expiration executes a clean full pause.
    func background() {
        active = false
        if isDemo {
            performFullPause()
            return
        }
        endBackgroundAssertion()
        bgTaskID = UIApplication.shared.beginBackgroundTask(withName: "hermesh.graceful-pause") { [weak self] in
            Task { @MainActor in self?.performFullPause() }
        }
        activityTask?.cancel()
        activityTask = nil
        reportActivity()
        if phase == .ready {
            syncBadge(force: true)
            saveWorld(now: false)
        }
        if bgTaskID == .invalid {
            performFullPause()
            return
        }
        pauseGraceTask?.cancel()
        pauseGraceTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: Self.backgroundGraceDuration)
            guard !Task.isCancelled else { return }
            self?.performFullPause()
        }
    }

    /// Tells the core whether this app is in front, once the owner agreed to it (it tells the relay a yes or a no):
    /// every 10 s while it is, and once when it no longer is. One after another, so the last one holds.
    private func reportActivity() {
        guard !isDemo, activity?.on == true, let api = api?.live else { return }
        let before = activityTold
        activityTold = Task {
            await before?.value
            let s = await UNUserNotificationCenter.current().notificationSettings()
            let prefs = NotificationPrefs.current
            var r = Hermesh_Local_V1_ReportActivityRequest()
            r.awake = active
            r.alerts = s.authorizationStatus == .authorized && s.alertSetting == .enabled && prefs.questions && prefs.results && prefs.herReplies && prefs.herRequests
            let _: Hermesh_Local_V1_ReportActivityResponse? = try? await api.call("ReportActivity", r, timeout: 5)
        }
    }

    /// Forces an immediate network and Her reconnect (used by the diagnostics sheet).
    func reconnectNow() {
        if !isDemo { Core.networkChanged() }
        her.reconnectNow()
    }

    /// Wi-Fi to cellular and back: the connections made on the old network
    /// may be dead without anything noticing, so the core connects again.
    /// Any other change is the core's to judge, by the device's addresses
    /// (one Wi-Fi to another keeps the interface).
    private func watchNetwork() {
        let m = NWPathMonitor()
        m.pathUpdateHandler = { [weak self] path in
            let seen = Self.networkSignature(for: path)
            Task { @MainActor in self?.networkChanged(to: seen) }
        }
        m.start(queue: .global(qos: .utility))
        network = m
    }

    private nonisolated static func networkSignature(for path: NWPath) -> String? {
        guard path.status == .satisfied else { return nil }
        let types: [(NWInterface.InterfaceType, String)] = [
            (.wifi, "wifi"), (.cellular, "cell"), (.wiredEthernet, "wired"), (.other, "other"),
        ]
        let activeTypes = types.filter { path.usesInterfaceType($0.0) }.map(\.1).joined(separator: "+")
        if !activeTypes.isEmpty { return activeTypes }
        return path.availableInterfaces.first.map { interfaceTag($0.type) } ?? ""
    }

    private nonisolated static func interfaceTag(_ type: NWInterface.InterfaceType) -> String {
        switch type {
        case .wifi: "wifi"
        case .cellular: "cell"
        case .wiredEthernet: "wired"
        case .loopback: "lo"
        default: "other"
        }
    }

    private func networkChanged(to seen: String?) {
        networkKind = seen ?? "offline"
        if !isDemo {
            let parts = seen?.split(separator: "+") ?? []
            let cellularOnly = parts.contains("cell") && !parts.contains("wifi") && !parts.contains("wired")
            Core.setCellularOnly(cellularOnly)
        }
        guard let seen else {
            if networkSeen != nil { networkPending = true }
            return
        }
        guard let before = networkSeen else {
            networkSeen = seen
            return
        }
        let changed = before != seen || networkPending
        networkSeen = seen
        guard active, phase == .ready else {
            if changed { networkPending = true }
            return
        }
        networkPending = false
        if changed {
            Core.networkChanged()
            her.wakeRetries()
        } else {
            Core.pathChanged()
        }
    }

    private func flushNetworkChange() {
        guard !isDemo, active, phase == .ready, networkPending else { return }
        networkPending = false
        Core.networkChanged()
    }

    // MARK: What is kept on the phone

    /// The owner the world kept on the phone belongs to.
    @ObservationIgnored private var keptOwner = ""

    private var worldFile: URL { Core.dataDirectory.appendingPathComponent("world.pb") }

    /// The world as the app last showed it, from the phone, as a Watch's first message.
    private func restoreWorld() -> Hermesh_Local_V1_WatchResponse? {
        guard let data = try? Data(contentsOf: worldFile), var w = try? Hermesh_Local_V1_WatchResponse(serializedBytes: data) else { return nil }
        // One kept before this iPhone belonged to an owner is not shown: the first run follows, with nothing before it.
        guard w.status.initialized else { return nil }
        w.pairings.removeAll { $0.hasExpiresAt && $0.expiresAt.date < Date() }
        w.status.relayConnected = false
        apply(w)
        saveTask?.cancel() // nothing new to keep
        watched = false
        keptOwner = w.status.ownerID
        if root == .her, let m = herPick(herEnvironments(machines), remembered: her.machine) {
            let chat = her.chat(m.machineID, model: self)
            Task { await chat.loadKept() }
        }
        return w
    }

    /// Keeps what the app shows: the newest sessions and all else it holds.
    /// now: written before this returns, as the app leaves the front (it may
    /// be suspended right after); else off the main thread.
    private func saveWorld(now: Bool = false) {
        guard !isDemo else { return }
        saveTask?.cancel()
        var w = Hermesh_Local_V1_WatchResponse()
        w.reset = true
        w.status = status
        w.machines = machines
        w.clients = clients
        w.devices = devices
        w.projects = projects
        w.pairings = pairings
        w.sessions = Array(heldSessions.sorted { $0.updatedDate > $1.updatedDate }.prefix(200))
        if let c = w.sessions.count < heldSessions.count ? w.sessions.last.map(cursorAt) : cursor { w.next = c }
        keptOwner = status.ownerID
        guard let data = try? w.serializedData() else { return }
        let url = worldFile
        let options: Data.WritingOptions = [.atomic, .completeFileProtectionUntilFirstUserAuthentication]
        if now {
            try? data.write(to: url, options: options)
        } else {
            Task.detached(priority: .utility) {
                try? data.write(to: url, options: options)
            }
        }
    }

    /// Keeps it a little after the last change, while the app is in front.
    private func saveSoon() {
        guard !isDemo else { return }
        saveTask?.cancel()
        saveTask = Task {
            try? await Task.sleep(for: .seconds(3))
            guard !Task.isCancelled else { return }
            saveWorld()
        }
    }

    /// Forgets the world: another owner, signed out, or none.
    private func forgetWorld(keepOwnerPrefs: Bool = false) {
        accountPresented = false
        drawerOpen = false
        path = []
        saveTask?.cancel()
        gitScheduler?.dispose()
        gitScheduler = nil
        visibleSessionIDs = []
        hadVisibleSnapshot = false
        heldSessions = []
        machines = []
        knownMachineStatus = [:]
        clients = []
        devices = []
        projects = []
        pairings = []
        lookedUpPairings = [:]
        cursor = nil
        hasWorld = false
        startSettled = false
        keptOwner = ""
        clearBadge()
        Push.shared.invalidate()
        try? FileManager.default.removeItem(at: worldFile)
        if !keepOwnerPrefs {
            UserDefaults.standard.removeObject(forKey: Guide.key) // the guide is the owner's
            UserDefaults.standard.removeObject(forKey: Guide.stepKey)
            UserDefaults.standard.removeObject(forKey: "sessions.readState")
            var prefs = NotificationPrefs.current // what the owner agreed to was for their devices, not the next one's
            prefs.onlyInUse = false
            prefs.save()
        }
        activity = nil
        readState = nil
        seenTold = [:]
        unreadSessionIDs = []
        conversations.forgetAll()
        drafts.forgetAll()
        sessionFiles.forgetAll()
    }

    /// Set up or joined: show the app.
    func ready() async {
        await refreshStatus()
        phase = .ready
        begin()
        await consumePendingLinksOnReady()
        await askForNotifications()
    }

    /// The push token, when notifications are allowed (each launch: tokens change).
    func askForNotifications() async {
        guard !isDemo else { return }
        let s = await UNUserNotificationCenter.current().notificationSettings()
        if s.authorizationStatus == .authorized || s.authorizationStatus == .provisional {
            syncBadge(force: true)
            Push.shared.requestToken()
            await Push.shared.register(api: api?.live)
        }
    }

    /// Keeps the Home Screen app icon badge and shared keychain aligned with what currently waits on the owner.
    func syncBadge(force: Bool = false) {
        guard !isDemo, phase == .ready, sync == nil else { return }
        let items = NoticeKey.badgeItems(sessions: sessions, pairings: pairings, machines: machines)
        guard force || items != syncedBadgeItems else { return }
        syncedBadgeItems = items
        NoticeKey.badgeItems = items
        UNUserNotificationCenter.current().setBadgeCount(items.count) { _ in }
    }

    func resolveBadgeItem(_ item: String) {
        guard !isDemo else { return }
        if phase == .ready, sync == nil {
            syncBadge(force: true)
            return
        }
        var items = syncedBadgeItems ?? NoticeKey.badgeItems
        guard items.remove(item) != nil else { return }
        syncedBadgeItems = items
        NoticeKey.badgeItems = items
        UNUserNotificationCenter.current().setBadgeCount(items.count) { _ in }
    }

    /// Clears the notifications `done` says the owner has dealt with, and what they added to the badge.
    func takeBackNotices(_ done: ([AnyHashable: Any]) -> Bool) async {
        let center = UNUserNotificationCenter.current()
        let shown = await center.deliveredNotifications().map { (id: $0.request.identifier, info: Push.info($0)) }
        let gone = shown.filter { done($0.info) }
        guard !gone.isEmpty else { return }
        center.removeDeliveredNotifications(withIdentifiers: gone.map(\.id))
        let left = Set(shown.filter { !done($0.info) }.compactMap { NoticeSettled.badgeItem($0.info) })
        let items = NoticeKey.badgeItems.subtracting(Set(gone.compactMap { NoticeSettled.badgeItem($0.info) }).subtracting(left))
        guard items != NoticeKey.badgeItems else { return }
        syncedBadgeItems = items
        NoticeKey.badgeItems = items
        try? await center.setBadgeCount(items.count)
    }

    /// Clears the notifications dealt with, here or on another device, while the app is open. The wait is for
    /// the world to show what a notification just told of, and for several changes to make one look.
    private func tidyNotices() {
        guard !isDemo, active, tidyTask == nil else { return }
        tidyTask = Task {
            try? await Task.sleep(for: .seconds(2))
            tidyTask = nil
            guard active, phase == .ready, sync == nil else { return }
            let byID = Dictionary(sessions.map { ($0.sessionID, $0) }, uniquingKeysWith: { a, _ in a })
            let codes = Set(pairings.map(\.code))
            await takeBackNotices {
                NoticeSettled.settled($0, sessions: byID, pairingCodes: codes, machines: machines, seen: seenTold)
            }
        }
    }

    func noteHerRead(_ machineID: String) {
        if let i = machines.firstIndex(where: { $0.machineID == machineID }), machines[i].her.unread > 0 {
            machines[i].her.unread = 0
        }
        resolveBadgeItem("her:\(machineID)")
    }

    private func clearBadge() {
        guard !isDemo else { return }
        syncedBadgeItems = []
        NoticeKey.badgeItems = []
        UNUserNotificationCenter.current().setBadgeCount(0) { _ in }
    }

    /// Whether that session is the page on screen (its notifications then stay quiet).
    func isShowing(session id: String) -> Bool {
        guard UIApplication.shared.applicationState == .active, phase == .ready,
              !drawerOpen, sheet == nil, !accountPresented else { return false }
        if case .session(let s)? = path.last { return s == id }
        if path.isEmpty, case .session(let s) = root { return s == id }
        return false
    }

    /// The Her conversation visible on this iPhone when a reply arrives.
    func isShowingHer(machineID: String, botID: String) -> Bool {
        guard UIApplication.shared.applicationState == .active, phase == .ready,
              root == .her, path.isEmpty, !drawerOpen, sheet == nil, !accountPresented,
              !machineID.isEmpty, !botID.isEmpty,
              herPick(herEnvironments(machines), remembered: her.machine)?.machineID == machineID,
              let chat = her.existingChat(machineID), chat.session != nil else { return false }
        return chat.bot?.id == botID
    }

    /// A tap or an action on a notification: answer the question with the
    /// option or text chosen, or open what it is about.
    func handle(_ response: UNNotificationResponse) async {
        if api == nil { await start() }
        guard let api else { return }
        // An action answered from the lock screen: the app is in the
        // background, its core paused until it is done.
        let woke = !active
        if woke {
            await withCheckedContinuation { k in Core.resume { k.resume() } }
        } else if !isDemo {
            await withCheckedContinuation { k in Core.whenReady { k.resume() } }
        }
        defer { if woke && !active { Core.pause() } }
        var info = response.notification.request.content.userInfo
        // The extension may not have run (a Simulator's simulated push): open the notice here.
        if info["session"] == nil, let h = info["hermesh"] as? [String: Any], let b64 = h["n"] as? String,
           let sealed = Data(base64Encoded: b64), let notice = try? NoticeKey.open(sealed) {
            let c = UNMutableNotificationContent()
            NoticeText.fill(c, with: notice)
            info = c.userInfo
        }
        let session = info["session"] as? String ?? ""
        let action = response.actionIdentifier
        if action.hasPrefix("option.") || action == "reply", let question = info["question"] as? String {
            var a = Answer()
            a.itemID = info["item"] as? String ?? ""
            if let reply = response as? UNTextInputNotificationResponse {
                a.text = reply.userText
            } else if let i = Int(action.dropFirst("option.".count)), let options = info["options"] as? [String], i < options.count {
                a.selected = [options[i]]
            }
            do {
                replace(try await api.answer(session, question: question, answers: [a], decline: false))
            } catch {
                report(error)
            }
            return
        }
        guard action == UNNotificationDefaultActionIdentifier else { return }
        if let code = info["pairing"] as? String {
            dismissedPairings.remove(code)
            if !pairings.contains(where: { $0.code == code }), let p = try? await api.pairings() {
                pairings = p
            }
            if !pairings.contains(where: { $0.code == code }) {
                for _ in 0 ..< 6 where !pairings.contains(where: { $0.code == code }) {
                    try? await Task.sleep(for: .milliseconds(100))
                }
            }
            sheet = .pairing(code)
        } else if let offer = info["shareOffer"] as? String {
            await openShareNotice(offer: offer)
        } else if let id = info["publish"] as? String {
            drawerOpen = false
            sheet = .publish(id)
        } else if !session.isEmpty {
            sheet = nil
            drawerOpen = false
            if !sessions.contains(where: { $0.sessionID == session }) { await listFirstPage() }
            if path.last == .session(session) || (path.isEmpty && root == .session(session)) {
                openSession(session)
            } else {
                open(.session(session))
            }
        } else if let machine = info["her"] as? String {
            openHer(machineID: machine)
        } else if let machine = info["machine"] as? String, !machine.isEmpty {
            sheet = nil
            open(.machines)
            path = [.machine(machine)]
        }
    }

    /// A Her notice tapped: that machine's Her (docs/her-server.md §9.1).
    func openHer(machineID: String) {
        sheet = nil
        her.machine = machineID
        open(.her)
    }

    private func begin() {
        flushNetworkChange()
        if api != nil, !isDemo, activityTask == nil {
            activityTask = Task {
                while !Task.isCancelled {
                    reportActivity()
                    try? await Task.sleep(for: .seconds(10))
                }
            }
        }
        guard api != nil, watchTask == nil else { return }
        watchTask = Task { await watch() }
        clockTask = Task { await clock() }
    }

    // MARK: Keeping current

    func runDemoTask(client: String? = nil) {
        guard let demo = api?.demo else { return }
        do {
            let id = try demo.runTask(client: client ?? clients.first(where: { !$0.revoked })?.clientID ?? "")
            sheet = nil
            openSession(id)
        } catch { report(error) }
    }

    func refreshStatus() async {
        if let s = try? await api?.status() { status = s }
    }

    /// The time, for what counts down (grants about to expire) and relative minute/day labels.
    private func clock() async {
        while !Task.isCancelled {
            now = Date()
            try? await Task.sleep(for: .seconds(30))
        }
    }

    /// The first page, merged into what is loaded (a session a notification
    /// is about may not be in it yet).
    private func listFirstPage() async {
        guard let api, let page = try? await api.listSessions() else { return }
        heldSessions = mergeSessions(heldSessions, page.sessions)
    }

    private func ensureGitScheduler() -> GitRefreshScheduler {
        if let s = gitScheduler { return s }
        let s = GitRefreshScheduler(
            getSnapshot: { [weak self] in
                guard let self else {
                    return GitRefreshSnapshot(ready: false, sessions: [])
                }
                let isReady = self.phase == .ready && self.active && (self.watched || self.isDemo) && self.api != nil
                return GitRefreshSnapshot(
                    ready: isReady,
                    sessions: self.heldSessions,
                    selectedID: self.chosenSession,
                    visibleIDs: self.visibleSessionIDs,
                    unreachable: Set(self.unreachable.map(\.machineID))
                )
            },
            runRPC: { [weak self] params in
                guard let self, let api = self.api else { return [] }
                let res = try await api.refreshGitStatus(
                    params.sessionIDs,
                    syncRemote: params.syncRemote,
                    force: params.force
                )
                if !res.sessions.isEmpty {
                    let next = mergeSessions(self.heldSessions, res.sessions)
                    if next != self.heldSessions {
                        self.heldSessions = next
                        if self.watched { self.saveSoon() }
                        self.syncBadge()
                    }
                }
                return res.sessions.map(\.sessionID)
            }
        )
        gitScheduler = s
        return s
    }

    /// Budgeted priority sweep of settled Git/PR sessions (awaited by pull-to-refresh).
    func refreshGitStatus(force: Bool = false) async {
        await ensureGitScheduler().sweep(force: force, resetCooldown: force)
    }

    /// Non-blocking priority sweep on foreground, view transitions, or machine recovery.
    func sweepGitStatus(machineID: String? = nil, resetCooldown: Bool = false) {
        Task { await ensureGitScheduler().sweep(machineID: machineID, resetCooldown: resetCooldown) }
    }

    /// High-priority on-demand refresh for actively inspected session(s) (preview card, open session, search).
    func inspectSessionsGit(_ ids: [String], force: Bool = false) {
        guard !ids.isEmpty else { return }
        Task { await ensureGitScheduler().inspect(ids, force: force) }
    }

    /// Updates viewport-visible session IDs from the active list surface and inspects newly revealed rows.
    func updateVisibleSessions(_ ids: Set<String>) {
        let prev = visibleSessionIDs
        visibleSessionIDs = ids
        if !hadVisibleSnapshot {
            hadVisibleSnapshot = true
            return
        }
        let newlyRevealed = ids.subtracting(prev)
        if !newlyRevealed.isEmpty {
            inspectSessionsGit(Array(newlyRevealed))
        }
    }

    private func watch() async {
        while !Task.isCancelled {
            guard let api else { return }
            do {
                for try await r in api.watch() { apply(r) }
            } catch {}
            // Erased from another device (docs/erase-everything.md) or signed out:
            // the core ended this active session, and onboarding is what is left.
            if phase == .ready, !erasing, let s = try? await api.status(), (!s.initialized || s.signedOut) {
                status = s
                Task { await ownerGone(keepOwnerPrefs: s.initialized && s.signedOut) }
                return
            }
            try? await Task.sleep(for: .milliseconds(500)) // the core is in this process: it is back at once
        }
    }

    /// A Watch message applied: the first replaces everything but the
    /// sessions, which are merged so older pages loaded stay, less those it
    /// shows were deleted meanwhile (resetSessions).
    private func apply(_ r: Hermesh_Local_V1_WatchResponse) {
        let known = machines
        if r.reset {
            cursor = relistedCursor(loaded: cursor, first: r.hasNext ? r.next : nil)
            noOlder = !r.hasNext && cursor == nil
            watched = true
            hasWorld = true
            if !loggedFirstReset, let fg = foregroundAt {
                loggedFirstReset = true
                let ms = Int(Date().timeIntervalSince(fg) * 1000)
                appConnLog.info("app.watch.first_reset after_fg_ms=\(ms) relay_connected=\(r.status.relayConnected) machines=\(r.machines.count)")
            }
        }
        let wasRelay = status.relayConnected
        if r.hasStatus {
            if status != r.status { status = r.status }
            let nextDown = status.relayConnected ? nil : relayDownSince ?? Date()
            if relayDownSince != nextDown { relayDownSince = nextDown }
            if !wasRelay && status.relayConnected {
                her.wakeRetries()
            }
        }
        for m in known where m.hasStatus { knownMachineStatus[m.machineID] = m.status }
        for m in r.machines where m.hasStatus { knownMachineStatus[m.machineID] = m.status }
        let heldKnown: [Machine] = knownMachineStatus.map { id, st in
            var m = Machine()
            m.machineID = id
            m.status = st
            return m
        }
        let prevReachable = Set(known.filter { $0.online && $0.unreachable.isEmpty }.map(\.machineID))
        let prevSyncedReady = Set(known.filter { $0.online && $0.unreachable.isEmpty && !$0.syncing }.map(\.machineID))
        let prevMachineIDs = Set(known.map(\.machineID))
        // Each list is set only when it changed: setting one has every view that reads it drawn again, changed or
        // not, and a message comes at every event of a session that is running.
        let nextMachines = upsert(r.reset ? [] : machines, holdingState(r.machines, known: heldKnown, relayConnected: status.relayConnected), removed: r.removedMachineIds, key: \.machineID).sorted {
            let cmp = $0.machineName.localizedCaseInsensitiveCompare($1.machineName)
            return cmp == .orderedSame ? $0.machineName < $1.machineName : cmp == .orderedAscending
        }
        if nextMachines != machines {
            machines = nextMachines
            reconcileMachineUpdates()
        }
        let activeMachineIDs = Set(machines.map(\.machineID))
        knownMachineStatus = knownMachineStatus.filter { activeMachineIDs.contains($0.key) }
        NoticeKey.herEnvironments = machines.filter(\.her.enabled).count
        if !known.isEmpty && Set(machines.map(\.machineID)) != prevMachineIDs {
            Push.shared.invalidate()
            Task { await Push.shared.register(api: api?.live, force: true) }
        }
        for m in machines where m.online && m.unreachable.isEmpty && !prevReachable.contains(m.machineID) {
            her.wakeRetries(for: m.machineID)
        }
        let newlyReadyMachineIDs = machines
            .filter { $0.online && $0.unreachable.isEmpty && !$0.syncing && !prevSyncedReady.contains($0.machineID) }
            .map(\.machineID)
        let nextClients = upsert(r.reset ? [] : clients, r.clients, removed: r.removedGrantIds, key: \.grantID).sorted { $0.label < $1.label }
        if nextClients != clients { clients = nextClients }
        let nextDevices = upsert(r.reset ? [] : devices, r.devices, removed: r.removedDeviceKeyIds, key: \.keyID)
        if nextDevices != devices { devices = nextDevices }
        let nextProjects = upsert(r.reset ? [] : projects, r.projects, removed: r.removedProjects.map { "\($0.machineID)/\($0.projectID)" }, key: { "\($0.machineID)/\($0.projectID)" })
        if nextProjects != projects { projects = nextProjects }
        if r.reset || r.hasActivity {
            let on = activity?.on == true
            let next = r.hasActivity ? r.activity : nil
            if next != activity { activity = next }
            if !on, next?.on == true { reportActivity() }
        }
        let prevSharedWithMe = sharing.sharedWithMe
        if r.hasSharing, r.sharing != sharing { sharing = r.sharing }
        if r.hasPublishedSessions, r.publishedSessions != published { published = r.publishedSessions }
        let evictedShared: [String] = if r.hasSharing {
            prevSharedWithMe
                .filter { s in !s.sessionID.isEmpty && !r.sharing.sharedWithMe.contains(where: { $0.sessionID == s.sessionID }) && !activeMachineIDs.contains(s.machineID) }
                .map(\.sessionID)
        } else {
            []
        }
        let deletedSessionIDs = evictedShared.isEmpty ? r.deletedSessionIds : r.deletedSessionIds + evictedShared
        for p in r.pairings { lookedUpPairings.removeValue(forKey: p.code) }
        for code in r.removedPairingCodes { lookedUpPairings.removeValue(forKey: code) }
        lookedUpPairings = lookedUpPairings.filter { !$0.value.hasExpiresAt || $0.value.expiresAt.date > Date() }
        var nextPairings = upsert(r.reset ? [] : pairings, r.pairings, removed: r.removedPairingCodes, key: \.code)
        for p in lookedUpPairings.values where !nextPairings.contains(where: { $0.code == p.code }) {
            nextPairings.append(p)
        }
        nextPairings = nextPairings.filter { !dismissedPairings.contains($0.code) }
        if nextPairings != pairings { pairings = nextPairings }
        let nextUnreachable = machines.filter { !$0.unreachable.isEmpty }.map { m in
            var u = Unreachable()
            u.machineID = m.machineID
            u.machineName = m.machineName
            u.error = m.unreachable
            return u
        }
        if nextUnreachable != unreachable { unreachable = nextUnreachable }
        if r.reset {
            let readNow = Set(machines.filter { $0.online && $0.unreachable.isEmpty && !$0.syncing }.map(\.machineID))
            heldSessions = mergeSessions(resetSessions(heldSessions, r.sessions, next: r.hasNext ? r.next : nil, readNow: readNow), [], deleted: deletedSessionIDs)
            reconcileArchiveUpdates(r.sessions)
            reconcileReadState(deletedIDs: deletedSessionIDs)
            if active {
                sweepGitStatus(resetCooldown: true)
            }
        } else if !r.sessions.isEmpty || !deletedSessionIDs.isEmpty {
            heldSessions = mergeSessions(heldSessions, r.sessions, deleted: deletedSessionIDs)
            reconcileArchiveUpdates(r.sessions)
            reconcileReadState(deletedIDs: deletedSessionIDs)
        }
        if !r.reset && active {
            for mid in newlyReadyMachineIDs {
                sweepGitStatus(machineID: mid)
            }
        }
        if r.workVersion != 0 && r.workVersion != workVersion {
            workVersion = r.workVersion
            workChanged()
        }
        if r.herKeptVersion != 0 && r.herKeptVersion != herKeptVersion {
            herKeptVersion = r.herKeptVersion
            her.reloadKept()
        }
        deletedSessionIDs.forEach(conversations.forget)
        deletedSessionIDs.forEach(drafts.forget(sessionID:))
        deletedSessionIDs.forEach(sessionFiles.forget)
        if watched { saveSoon() }
        syncBadge()
        tidyNotices()
        // Status-only snapshots before joining know no machines yet. Choose from the initialized owner's first
        // snapshot: with none, Work has the way to a first machine. Enabled Her wins over an old Not Now choice.
        if r.reset && status.initialized && !status.signedOut && !startSettled {
            startSettled = true
            if root == .her && path.isEmpty && machines.isEmpty { root = .overview }
            if !isDemo && root == .overview && path.isEmpty && machines.contains(where: \.her.enabled) { root = .her }
        }
    }

    /// The next older page, when the end of the list comes into view.
    func loadOlder() async {
        guard !loadingOlder, !noOlder, let api, let cursor else { return }
        loadingOlder = true
        defer { loadingOlder = false }
        if let page = try? await api.listSessions(before: cursor) {
            heldSessions = mergeSessions(heldSessions, page.sessions)
            reconcileReadState()
            if page.hasNext { self.cursor = page.next } else { noOlder = true }
        } else {
            try? await Task.sleep(for: .seconds(2))
        }
        olderKey += 1
    }

    /// A range's work counted (today's, for the team panel), from what the
    /// core holds (nothing is asked of the machines, so it answers at once).
    func loadWork(_ period: WorkPeriod) async {
        guard let api else { return }
        let now = Date()
        let r = period.request(now)
        if let res = try? await api.queryWork(r) {
            work[period] = RangeWork(period: period, firstDay: r.firstDay, res)
        }
    }

    /// The core's counts moved: Usage asks again while it shows (read
    /// locally, in milliseconds).
    private func workChanged() {
        guard workTask == nil else { return }
        workTask = Task {
            try? await Task.sleep(for: .seconds(1)) // a burst of changes is one count
            guard !Task.isCancelled else { return }
            workTask = nil
            if stats.shown { await stats.load(api, now: Date()) }
        }
    }
    /// Changes after each page asked for: the list's last row asks again
    /// while it still shows (the page may have added nothing it shows: all
    /// archived, or in a folded group), or after a page failed.
    var olderKey = 0

    // MARK: Looking things up

    func session(_ id: String) -> Session? {
        _ = sessions
        // A session another owner shares with this one is not among this owner's: as the machine last told of it.
        return cachedSessionByID[id] ?? sharedSession(id).flatMap { $0.hasSession ? $0.session : nil }
    }

    func grant(id: String) -> Client? { clients.first { $0.grantID == id } }

    /// Who started a session, as the person knows them.
    func grantLabel(_ s: Session) -> String {
        if s.createdBy == "owner" || s.createdBy.isEmpty {
            if let shared = sharedSession(s.sessionID) { return personName(shared.sharer) }
            return String(localized: "You")
        }
        return clientLabel(s.createdBy)
    }

    /// A client by its id (a session's created_by), as the person knows it.
    func clientLabel(_ clientID: String) -> String {
        clients.first { $0.clientID == clientID }?.label ?? String(localized: "Disconnected agent")
    }

    /// Who sent work, in a row: Her by her name alone, the owner as "You", the others as their grants name them.
    func senderName(_ clientID: String) -> String {
        if clientID == "owner" { return String(localized: "You") }
        if let c = clients.first(where: { $0.clientID == clientID }), !c.herMachineID.isEmpty { return "Her" }
        return AgentLogo.name(clientLabel(clientID))
    }

    /// Where a session is, wherever it is listed: its project and the machine it runs on; a conversation with Her, which has no project, the machine alone.
    func listLine(_ s: Session) -> String {
        if s.isChannelPlace { return herPlaceLine(s, machine: machineName(s.machineID)) }
        return s.isHerConversation ? machineName(s.machineID) : "\(s.projectID) · \(machineName(s.machineID))"
    }

    /// The work a conversation with Her sent, nested in the list or not: archived with it (docs/her-conversations.md D14).
    func sentFrom(_ s: Session) -> [Session] {
        guard s.isHerConversation else { return [] }
        _ = sessions
        return cachedHerChildren[s.sessionID] ?? []
    }

    /// Whether a session can be archived now: a conversation with Her only once all it sent has stopped too (D14).
    func canArchive(_ s: Session) -> Bool {
        isTreeArchivable(s, children: sentFrom(s))
    }

    /// Immediately merges a newly started session into the list before Watch arrives.
    func noteStarted(_ s: Session) {
        replace(s)
    }

    func machineName(_ id: String) -> String {
        machines.first { $0.machineID == id }?.machineName
            ?? sharing.sharedWithMe.first { $0.machineID == id && !$0.machineName.isEmpty }?.machineName
            ?? String(id.prefix(12))
    }

    var attentionCount: Int { sessions.filter { $0.status == .waitingInput }.count + pairings.count }

    /// Grants that end within a week.
    var expiringClients: [Client] {
        clients.filter { !$0.revoked && $0.hasExpiresAt && $0.expiresAt.date.timeIntervalSince(now) < 7 * 86400 }
    }

    /// Machines whose sessions could not be listed, with how long they have been gone.
    var unreachableMachines: [(name: String, lastSeen: Date?, online: Bool)] {
        unreachable.map { u in
            let m = machines.first { $0.machineID == u.machineID }
            return (u.machineName.isEmpty ? machineName(u.machineID) : u.machineName, m.flatMap { $0.hasLastSeen ? $0.lastSeen.date : nil }, m?.online ?? false)
        }
    }

    func searchText(_ s: Session) -> String {
        let rev = "\(s.updatedAt.seconds):\(s.updatedAt.nanos):\(s.displayTitle):\(s.effectiveBranch):\(s.progress.lastMessageExcerpt.count)"
        if let hit = searchTextCache[s.sessionID], hit.rev == rev { return hit.text }
        let built = [
            s.displayTitle,
            s.projectID,
            grantLabel(s),
            senderName(s.createdBy),
            machineName(s.machineID),
            agentTitle(s.agent),
            agentShortTitle(s.agent),
            s.effectiveBranch,
            s.searchExcerpt?.text ?? "",
        ].joined(separator: " ")
        if searchTextCache.count > 600 { searchTextCache.removeAll(keepingCapacity: true) }
        searchTextCache[s.sessionID] = (rev, built)
        return built
    }

    // MARK: Navigation

    func open(_ r: Root) {
        hideKeyboard()
        accountPresented = false
        drawerOpen = false
        if case .newSession = r { newSessionSeq &+= 1 }
        root = r
        path = []
        switch r {
        case .session(let id):
            reconcileReadState(explicitViewedID: id)
            inspectSessionsGit([id])
        case .sessions:
            sweepGitStatus()
        default:
            break
        }
    }

    func openSession(_ id: String) {
        hideKeyboard()
        accountPresented = false
        // A session shared with this owner: its machine answers only what an observer may read.
        if sharedSession(id) == nil { inspectSessionsGit([id]) }
        if case .session(let cur) = root, cur == id, path.isEmpty {
            reconcileReadState(explicitViewedID: id)
            return
        }
        if path.last == .session(id) {
            reconcileReadState(explicitViewedID: id)
            return
        }
        path.append(.session(id))
        reconcileReadState(explicitViewedID: id)
    }

    func show(_ text: String, undo: (@MainActor () -> Void)? = nil) {
        toast = Toast(text: text, undo: undo)
        toastTask?.cancel()
        toastTask = Task {
            try? await Task.sleep(for: .seconds(undo == nil ? 2.4 : 5))
            guard !Task.isCancelled else { return }
            withAnimation { self.toast = nil }
        }
    }

    func report(_ error: Error) {
        let raw = (error as? APIError)?.message ?? error.localizedDescription
        problem = Self.friendlyErrorText(raw)
    }

    static func friendlyErrorText(_ raw: String) -> String {
        guard raw.hasPrefix("workspace kept:") else { return raw }
        if let open = raw.lastIndex(of: "("), let close = raw.lastIndex(of: ")"), open < close {
            var path = String(raw[raw.index(after: open)..<close]).trimmingCharacters(in: .whitespaces)
            for prefix in ["!! ", "?? "] where path.hasPrefix(prefix) {
                path.removeFirst(prefix.count)
            }
            if !path.isEmpty {
                return String(localized: "The environment kept this task’s worktree to protect local files (\(path)). Update Hermesh on that environment to archive without releasing the worktree.")
            }
        }
        return String(localized: "The environment kept this task’s worktree to protect local changes or files. Update Hermesh on that environment to archive without releasing the worktree.")
    }

    /// The owner changed which notifications they want: tell the machines
    /// (they encrypt and send them; see Push).
    func notificationPrefsChanged() {
        Task { await Push.shared.register(api: api?.live) }
    }

    // MARK: Actions

    private func replace(_ s: Session) {
        heldSessions = mergeSessions(heldSessions, [s])
        reconcileArchiveUpdates([s])
        reconcileReadState()
        conversations.updateSession(s)
        if s.status == .waitingInput {
            syncBadge()
        } else {
            resolveBadgeItem("session:\(s.sessionID)")
        }
    }

    private func reconcileArchiveUpdates(_ updated: [Session]) {
        for s in updated {
            if let p = pendingArchived[s.sessionID], (s.status == .archived) == p.archived {
                pendingArchived.removeValue(forKey: s.sessionID)
            }
            if s.status == .archived, !s.workspaceStrategy.archiveCleanupPending,
               let title = awaitingCleanupTitles.removeValue(forKey: s.sessionID),
               s.workspaceStrategy.worktreeKept {
                show(String(localized: "Archived “\(title)”; local files kept"))
            }
        }
    }

    func answer(_ s: Session, answers: [Answer], decline: Bool) async -> Bool {
        guard let api, let q = s.pendingQuestion else { return false }
        do {
            replace(try await api.answer(s.sessionID, question: q.questionID, answers: answers, decline: decline))
            show(decline ? String(localized: "Told it to decide by itself") : String(localized: "Answered; \(agentTitle(s.agent)) is working again"))
            Haptic.success.play()
            return true
        } catch {
            report(error)
            return false
        }
    }

    func interrupt(_ s: Session) async {
        guard let api else { return }
        do {
            replace(try await api.interrupt(s.sessionID))
            show(String(localized: "Interrupted “\(s.displayTitle)”"))
        } catch { report(error) }
    }

    func setPinned(_ s: Session, _ pinned: Bool) async {
        guard let api else { return }
        let curPinned = heldSessions.filter { $0.pinned && $0.status != .archived }.map(\.sessionID)
        var base = (sectionOrder["pinned:pinned"] ?? pinnedOrder).filter { curPinned.contains($0) }
        for id in curPinned where !base.contains(id) { base.append(id) }
        if pinned {
            let next = reorderIDs(base, movedID: s.sessionID, slot: 0)
            pinnedOrder = next
            sectionOrder["pinned:pinned"] = next
        } else {
            pinnedOrder.removeAll { $0 == s.sessionID }
            sectionOrder["pinned:pinned"]?.removeAll { $0 == s.sessionID }
        }
        do {
            replace(try await api.setPinned(s.sessionID, pinned))
        } catch { report(error) }
    }

    var hasCustomSessionOrder: Bool {
        !activeOrder.isEmpty || !pinnedOrder.isEmpty || !sectionOrder.isEmpty
    }

    func resetCustomSessionOrder() {
        activeOrder = []
        pinnedOrder = []
        sectionOrder = [:]
    }

    func moveSessions(in section: SessionSection, from offsets: IndexSet, to destination: Int) {
        var ids = section.sessions.map(\.sessionID)
        ids.move(fromOffsets: offsets, toOffset: destination)
        if section.key == SessionBucket.pinned.rawValue {
            pinnedOrder = ids
            sectionOrder["pinned:pinned"] = ids
        } else {
            sectionOrder[section.id] = ids
            if section.id == "status:active" {
                activeOrder = ids
            }
        }
    }

    func reorderSession(_ movedID: String, into section: SessionSection, visibleTopIDs: [String], slot: Int) {
        func insertAt(_ otherIDs: [String], movedID: String, slot: Int) -> [String] {
            var next = otherIDs.filter { $0 != movedID }
            next.insert(movedID, at: max(0, min(next.count, slot)))
            return next
        }
        if section.key == SessionBucket.pinned.rawValue {
            let curPinnedIDs = section.sessions.map(\.sessionID)
            let nextPinned = insertAt(curPinnedIDs, movedID: movedID, slot: slot)
            withAnimation(.snappy(duration: 0.24)) {
                pinnedOrder = nextPinned
                sectionOrder["pinned:pinned"] = nextPinned
                collapsed.remove("pinned:pinned")
            }
            if let s = session(movedID), !s.pinned, let api {
                Task {
                    do { replace(try await api.setPinned(movedID, true)) } catch { report(error) }
                }
            }
        } else {
            let reorderedVisible = insertAt(visibleTopIDs, movedID: movedID, slot: slot)
            let hiddenIDs = section.sessions.map(\.sessionID).filter { $0 != movedID && !reorderedVisible.contains($0) }
            let nextOrder = reorderedVisible + hiddenIDs
            withAnimation(.snappy(duration: 0.24)) {
                sectionOrder[section.id] = nextOrder
                if section.id == "status:active" {
                    activeOrder = nextOrder
                }
                if let s = session(movedID), s.pinned {
                    pinnedOrder.removeAll { $0 == movedID }
                    sectionOrder["pinned:pinned"]?.removeAll { $0 == movedID }
                }
            }
            if let s = session(movedID), s.pinned, let api {
                Task {
                    do { replace(try await api.setPinned(movedID, false)) } catch { report(error) }
                }
            }
        }
    }

    private static let archiveUndoGraceSeconds: UInt32 = 6

    /// The local files the owner was asked about before archiving, and whether they are to be deleted.
    struct AskedFiles {
        let files: [String]
        let remove: Bool
    }

    /// What archiving a session and what it sent would find in their worktrees. Without an answer in time archiving
    /// goes on: the machine then keeps what may matter.
    func checkArchive(_ s: Session) async -> [Hermesh_Session_V1_ArchiveCheck] {
        guard let api else { return [] }
        return (try? await api.checkArchive(([s] + sentFrom(s)).map(\.sessionID))) ?? []
    }

    func setArchived(_ s: Session, _ archived: Bool, undoable: Bool = true, asked: AskedFiles? = nil) async {
        await setTreeArchived(archived ? [s] + sentFrom(s) : [s], archived, title: s.displayTitle, undoable: undoable, asked: asked)
    }

    private func setTreeArchived(_ tree: [Session], _ archived: Bool, title: String, undoable: Bool, asked: AskedFiles? = nil) async {
        guard let api, !tree.isEmpty else { return }
        let at = Date()
        var ops: [String: UInt64] = [:]
        for item in tree {
            let nextOp = (archiveOps[item.sessionID] ?? 0) + 1
            archiveOps[item.sessionID] = nextOp
            ops[item.sessionID] = nextOp
        }
        withAnimation(.snappy) {
            for item in tree {
                pendingArchived[item.sessionID] = PendingArchiveState(archived: archived, at: at)
            }
        }
        let rootID = tree[0].sessionID
        let childCount = tree.count - 1
        // Files the owner chose to keep are said to be kept at once, not again after the cleanup.
        let keeps = asked.map { !$0.remove } ?? false
        if archived, !keeps {
            awaitingCleanupTitles[rootID] = title
        } else {
            awaitingCleanupTitles.removeValue(forKey: rootID)
        }
        var undo: (@MainActor () -> Void)?
        if undoable {
            undo = { [weak self] in
                Task { await self?.setTreeArchived(tree, !archived, title: title, undoable: false) }
            }
        }
        let immediateText: String
        if archived {
            if childCount == 1 {
                immediateText = String(localized: "Archived “\(title)” and \(childCount) task")
            } else if childCount > 1 {
                immediateText = String(localized: "Archived “\(title)” and \(childCount) tasks")
            } else if keeps {
                immediateText = String(localized: "Archived “\(title)”; local files kept")
            } else {
                immediateText = String(localized: "Archived “\(title)”")
            }
        } else {
            immediateText = String(localized: "Unarchived “\(title)”")
        }
        show(immediateText, undo: undo)

        let prev = archiveChain
        let grace = archived ? Self.archiveUndoGraceSeconds : 0
        let deleteFiles = asked.map { $0.remove ? $0.files : [] } ?? []
        let task = Task { @MainActor [weak self] in
            _ = await prev?.value
            guard let self else { return }
            do {
                let responses = try await withThrowingTaskGroup(of: (Int, Hermesh_Session_V1_UpdateSessionResponse).self) { group in
                    for (i, item) in tree.enumerated() {
                        group.addTask {
                            (i, try await api.archive(item.sessionID, archived, graceSeconds: grace, deleteFiles: deleteFiles))
                        }
                    }
                    var collected: [(Int, Hermesh_Session_V1_UpdateSessionResponse)] = []
                    for try await pair in group { collected.append(pair) }
                    return collected.sorted { $0.0 < $1.0 }.map(\.1)
                }
                for (item, res) in zip(tree, responses) {
                    if self.archiveOps[item.sessionID] == ops[item.sessionID] {
                        if res.hasSession { self.replace(res.session) }
                        self.pendingArchived.removeValue(forKey: item.sessionID)
                    }
                }
                if archived, responses.contains(where: { $0.transitionApplied == "workspace_kept" }),
                   self.archiveOps[rootID] == ops[rootID] {
                    self.awaitingCleanupTitles.removeValue(forKey: rootID)
                    let keptText: String
                    if childCount == 1 {
                        keptText = String(localized: "Archived “\(title)” and \(childCount) task; local files kept")
                    } else if childCount > 1 {
                        keptText = String(localized: "Archived “\(title)” and \(childCount) tasks; local files kept")
                    } else {
                        keptText = String(localized: "Archived “\(title)”; local files kept")
                    }
                    self.show(keptText, undo: undo)
                }
            } catch {
                withAnimation(.snappy) {
                    for item in tree where self.archiveOps[item.sessionID] == ops[item.sessionID] {
                        self.pendingArchived.removeValue(forKey: item.sessionID)
                    }
                }
                if self.archiveOps[rootID] == ops[rootID] {
                    self.awaitingCleanupTitles.removeValue(forKey: rootID)
                    if self.toast?.text == immediateText { self.toast = nil }
                }
                self.report(error)
            }
        }
        archiveChain = task
        await task.value
    }

    /// Deletes a session for good (its branch stays); off its page if it is open.
    func delete(_ s: Session) async -> Bool {
        guard let api else { return false }
        do {
            try await api.delete(s.sessionID)
            heldSessions = mergeSessions(heldSessions, [], deleted: [s.sessionID])
            resolveBadgeItem("session:\(s.sessionID)")
            conversations.forget(s.sessionID)
            drafts.forget(sessionID: s.sessionID)
            sessionFiles.forget(s.sessionID)
            path.removeAll { $0 == .session(s.sessionID) }
            if case .session(let id) = root, id == s.sessionID { root = .overview }
            show(String(localized: "Deleted “\(s.displayTitle)”"))
            return true
        } catch {
            report(error)
            return false
        }
    }

    func rename(_ s: Session, to title: String) async {
        let title = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let api, !title.isEmpty, title != s.displayTitle else { return }
        do {
            replace(try await api.rename(s.sessionID, to: title))
        } catch { report(error) }
    }

    func approveClient(_ p: PairingDetails, spec: GrantSpec) async -> Bool {
        guard let api else { return false }
        // Confirmed requests show no code: what the person chose here is the grant.
        signer.expect(p.confirmed ? .types([SigningPreview.grant]) : .code(p.verificationCode))
        do {
            try await api.approveClient(p.code, spec: spec)
            lookedUpPairings.removeValue(forKey: p.code)
            pairings.removeAll { $0.code == p.code }
            resolveBadgeItem("pairing:\(p.code)")
            clients = (try? await api.clients()) ?? clients
            Haptic.success.play()
            return true
        } catch {
            report(error)
            return false
        }
    }

    /// Approves a machine; the answer carries the two digits to type on it
    /// when it asked for them (the approval sheet shows them itself).
    func approveMachine(_ p: PairingDetails, name: String) async -> Hermesh_Local_V1_ApproveMachinePairingResponse? {
        guard let api else { return nil }
        // Found by its code: nothing to compare, the code binds its key.
        signer.expect(p.confirmed ? .types([SigningPreview.machineCert]) : .code(p.verificationCode))
        signer.inlineMatch = true
        defer { signer.inlineMatch = false }
        do {
            let res = try await api.approveMachine(p.code, name: name)
            lookedUpPairings.removeValue(forKey: p.code)
            pairings.removeAll { $0.code == p.code }
            resolveBadgeItem("pairing:\(p.code)")
            machines = (try? await api.machines()) ?? machines
            Haptic.success.play()
            return res
        } catch {
            report(error)
            return nil
        }
    }

    /// Keeps a pairing request just looked up by code across a warm Watch reset
    /// until WatchOwner catches up with the relay.
    func notePairing(_ p: PairingDetails) {
        dismissedPairings.remove(p.code)
        lookedUpPairings[p.code] = p
        pairings.removeAll { $0.code == p.code }
        pairings.append(p)
        syncBadge()
    }

    /// A pairing code from a scan or a link: its request, to approve.
    func openPairingCode(_ code: String) async {
        guard let api else { return }
        if !isDemo {
            await withCheckedContinuation { k in Core.whenReady { k.resume() } }
        }
        do {
            let p = try await api.lookupPairing(code)
            notePairing(p)
            sheet = .pairing(p.code)
        } catch {
            report(error)
        }
    }

    private func consumePendingLinksOnReady() async {
        if let shareURL = pendingShareInvite {
            pendingShareInvite = nil
            sheet = .acceptShare(shareURL.absoluteString)
        }
        if let url = onboardingLink {
            if ShareLinks.isInvite(url) {
                onboardingLink = nil
                sheet = .acceptShare(url.absoluteString)
            } else if let code = PairingLink.code(url) {
                onboardingLink = nil
                await openPairingCode(code)
            }
        }
    }

    /// A link the app was opened with: a pairing code (a scanned machine,
    /// an agent's link) once set up, else onboarding's.
    func open(_ url: URL) {
        if phase == .ready, let code = PairingLink.code(url) {
            Task { await openPairingCode(code) }
        } else if ShareLinks.isInvite(url) {
            // Someone's invite to observe a session (docs/collaboration.md §3.2).
            if phase == .ready {
                sheet = .acceptShare(url.absoluteString)
            } else {
                pendingShareInvite = url
            }
        } else if phase == .ready, InviteLink(url) != nil {
            // A computer's QR, scanned with the Camera once this iPhone joined: nothing to do.
            show(String(localized: "This iPhone has already joined"))
        } else {
            onboardingLink = url
        }
    }

    /// Approves a trusted device; the answer carries the two digits to type
    /// on it. Inline, the caller shows them itself, not the signer's sheet.
    func approveDevice(_ p: PairingDetails, inline: Bool = false) async -> Hermesh_Local_V1_ApproveDevicePairingResponse? {
        guard let api else { return nil }
        signer.expect(p.confirmed ? .types([SigningPreview.rootCert]) : .code(p.verificationCode))
        signer.inlineMatch = inline
        defer { signer.inlineMatch = false }
        do {
            let res = try await api.approveDevice(p.code)
            lookedUpPairings.removeValue(forKey: p.code)
            pairings.removeAll { $0.code == p.code }
            resolveBadgeItem("pairing:\(p.code)")
            devices = (try? await api.devices()) ?? devices
            Haptic.success.play()
            return res
        } catch {
            report(error)
            return nil
        }
    }

    /// Renews or changes a grant: the new version is signed (Face ID).
    func update(_ c: Client, spec: GrantSpec, done: String) async -> Bool {
        guard let api else { return false }
        signer.expect(.types([SigningPreview.grant]))
        do {
            _ = try await api.updateClient(c.grantID, spec: spec)
            clients = (try? await api.clients()) ?? clients
            show(done)
            return true
        } catch {
            report(error)
            return false
        }
    }

    /// Gives an agent another name: its grant signed again with that alone changed (Face ID).
    func rename(_ c: Client, to label: String) async {
        let label = label.trimmingCharacters(in: .whitespacesAndNewlines)
        // Kept as shown ("Claude" for "Claude (claude.ai)"): nothing to sign.
        guard let api, !label.isEmpty, label != c.label, label != AgentLogo.name(c.label) else { return }
        signer.expect(.types([SigningPreview.grant]))
        do {
            try await api.renameClient(c.grantID, to: label)
            clients = (try? await api.clients()) ?? clients
        } catch { report(error) }
    }

    func disconnect(_ c: Client) async {
        guard let api else { return }
        do {
            let acks = try await api.revokeClient(c.grantID)
            clients = (try? await api.clients()) ?? clients
            let offline = acks.filter { !$0.ok }.map(\.machineName)
            show(offline.isEmpty ? String(localized: "Disconnected “\(c.label)”")
                : String(localized: "Disconnected “\(c.label)”; \(listText(offline)) will hear once online"))
            if case .grant(let id)? = path.last, id == c.grantID { path.removeLast() }
        } catch { report(error) }
    }

    /// Turns MCP connections on or off (docs/connect-methods.md): the next
    /// root cert says so. Off disconnects every one of them.
    func setMCPAllowed(_ allowed: Bool) async -> Bool {
        guard let api else { return false }
        signer.expect(.types([SigningPreview.rootCert]))
        do {
            let ended = try await api.setMCPAllowed(allowed)
            await refreshStatus()
            clients = (try? await api.clients()) ?? clients
            show(allowed ? String(localized: "MCP connections are on")
                : ended > 0 ? String(localized: "MCP connections are off · \(ended) disconnected") : String(localized: "MCP connections are off"))
            return true
        } catch {
            report(error)
            return false
        }
    }

    func setPaused(_ m: Machine, _ paused: Bool) async {
        guard let api else { return }
        signer.expect(.types([SigningPreview.adminCommand]))
        do {
            try await api.setPaused(m.machineID, paused)
            machines = (try? await api.machines()) ?? machines
            show(paused ? String(localized: "“\(m.machineName)” takes no new sessions") : String(localized: "“\(m.machineName)” takes new sessions again"))
        } catch { report(error) }
    }

    struct PendingMachineUpdate: Equatable {
        var fromVersion: String
        var phase: String
        var startedAt: Date
        var settledAt: Date?
        var ignoredFailedReqID: String = ""
    }

    var pendingMachineUpdates: [String: PendingMachineUpdate] = [:]
    private var notifiedUpdateFailures: Set<String> = []

    func machineUpdatePhase(_ m: Machine) -> String? {
        if m.online, ["waiting", "updating"].contains(m.status.update.phase) {
            return m.status.update.phase
        }
        if let p = pendingMachineUpdates[m.machineID], Date().timeIntervalSince(p.startedAt) < 180 {
            return p.phase
        }
        return nil
    }

    func runningTasksCount(on m: Machine) -> Int {
        let activeSessions = sessions.filter {
            $0.machineID == m.machineID && ($0.isActive || $0.status == .waitingInput)
        }.count
        return max(activeSessions, Int(m.status.runningSessions))
    }

    func updateMachine(_ m: Machine, whenIdle: Bool) async {
        guard let api else { return }
        let ver = m.status.version.isEmpty ? m.version : m.status.version
        let initialPhase = whenIdle && runningTasksCount(on: m) > 0 ? "waiting" : "updating"
        let ignoredFailed = m.status.update.phase == "failed" ? m.status.update.requestID : ""
        pendingMachineUpdates[m.machineID] = PendingMachineUpdate(
            fromVersion: ver,
            phase: initialPhase,
            startedAt: Date(),
            ignoredFailedReqID: ignoredFailed
        )
        do {
            try await api.updateMachine(m.machineID, whenIdle: whenIdle)
        } catch {
            pendingMachineUpdates.removeValue(forKey: m.machineID)
            report(error)
        }
    }

    private func reconcileMachineUpdates() {
        let now = Date()
        for m in machines {
            let ver = m.status.version.isEmpty ? m.version : m.status.version
            let upd = m.status.update
            if m.online, ["waiting", "updating"].contains(upd.phase) {
                let existing = pendingMachineUpdates[m.machineID]
                pendingMachineUpdates[m.machineID] = PendingMachineUpdate(
                    fromVersion: existing?.fromVersion ?? ver,
                    phase: upd.phase,
                    startedAt: now,
                    settledAt: nil
                )
                continue
            }
            if m.online, upd.phase == "failed", !upd.error.isEmpty {
                if let existing = pendingMachineUpdates[m.machineID], existing.ignoredFailedReqID == upd.requestID {
                    // Retry RPC still in flight; ignore the previous attempt's failure snapshot.
                    continue
                }
                let wasPending = pendingMachineUpdates.removeValue(forKey: m.machineID) != nil
                let key = "\(m.machineID):\(upd.requestID):\(upd.error)"
                if wasPending, !notifiedUpdateFailures.contains(key) {
                    notifiedUpdateFailures.insert(key)
                    show(String(localized: "“\(m.machineName)” update failed: \(upd.error)"))
                    postLocalUpdateNotice(kind: "machine_update_failed", machine: m, text: upd.error)
                }
                continue
            }
            guard var pending = pendingMachineUpdates[m.machineID] else { continue }
            if m.online, !ver.isEmpty, !pending.fromVersion.isEmpty, isNewerVersion(ver, than: pending.fromVersion) {
                pendingMachineUpdates.removeValue(forKey: m.machineID)
                show(String(localized: "“\(m.machineName)” updated to Hermesh \(ver)"))
                postLocalUpdateNotice(kind: "machine_updated", machine: m, text: ver)
            } else if !m.online || m.status.version.isEmpty {
                if now.timeIntervalSince(pending.startedAt) >= 180 {
                    pendingMachineUpdates.removeValue(forKey: m.machineID)
                } else if pending.settledAt != nil {
                    pending.settledAt = nil
                    pendingMachineUpdates[m.machineID] = pending
                }
            } else if upd.phase.isEmpty {
                let settled = pending.settledAt ?? now
                if now.timeIntervalSince(settled) > 8 {
                    pendingMachineUpdates.removeValue(forKey: m.machineID)
                } else if pending.settledAt == nil {
                    pending.settledAt = settled
                    pendingMachineUpdates[m.machineID] = pending
                }
            }
        }
    }

    private func postLocalUpdateNotice(kind: String, machine m: Machine, text: String) {
        guard Push.shared.token == nil else { return }
        var notice = Notice()
        notice.kind = kind
        notice.machineID = m.machineID
        notice.machine = m.machineName
        notice.text = text
        let content = UNMutableNotificationContent()
        content.sound = .default
        NoticeText.fill(content, with: notice)
        let req = UNNotificationRequest(identifier: "machine-update-\(m.machineID)", content: content, trigger: nil)
        UNUserNotificationCenter.current().add(req)
    }

    func maintainProvider(machine: String, operation: Hermesh_Identity_V1_MaintainProvider) async {
        guard let api else { return }
        var request = Hermesh_Local_V1_MaintainProviderRequest()
        request.machineID = machine
        request.operation = operation
        signer.expect(.provider(machine, operation))
        do {
            let _: Hermesh_Local_V1_MaintainProviderResponse = try await api.call("MaintainProvider", request, timeout: signingTimeout)
            machines = (try? await api.machines()) ?? machines
        } catch { report(error) }
    }

    private static let herProviderInstallsKey = "hermesh.herProviderInstalls.v1"
    var herProviderInstalls: [String: String] = (UserDefaults.standard.dictionary(forKey: "hermesh.herProviderInstalls.v1") as? [String: String]) ?? [:]
    private var justStartedHerInstalls: [String: String] = [:]

    func linkedHerInstall(machineID: String, agent: String) -> (sessionID: String, phase: HerProviderInstallPhase)? {
        let key = linkedHerInstallKey(machineID: machineID, agent: agent)
        guard let sessionID = herProviderInstalls[key], !sessionID.isEmpty else { return nil }
        if let session = sessions.first(where: { $0.sessionID == sessionID }) {
            guard let phase = herProviderInstallPhase(session: session) else { return nil }
            return (sessionID, phase)
        }
        if justStartedHerInstalls[key] == sessionID {
            return (sessionID, .running)
        }
        return nil
    }

    func startHerProviderInstall(
        machine: Machine,
        agent: String,
        kind: HerProviderInstallKind,
        docURL: String? = nil,
        packageSpec: String? = nil,
        failureDetail: String? = nil,
        loginCmd: String? = nil
    ) async -> String? {
        guard let api, canAskHerToInstall(machine: machine) else { return nil }
        let locale = Locale.preferredLanguages.first ?? "en"
        var req = Hermesh_Session_V1_StartSessionRequest()
        req.machineID = machine.machineID
        req.projectID = scratchProject
        var sel = Hermesh_Session_V1_ModelSelection()
        sel.instanceID = herAgent
        req.modelSelection = sel
        req.initialPrompt = herProviderInstallPrompt(
            kind: kind,
            agent: agent,
            machineName: machine.machineName,
            docURL: docURL,
            packageSpec: packageSpec,
            failureDetail: failureDetail,
            loginCmd: loginCmd,
            locale: locale
        )
        req.commandID = UUID().uuidString
        req.locale = locale
        do {
            let res = try await api.startSession(req)
            let sessionID = res.session.sessionID
            guard !sessionID.isEmpty else { return nil }
            let key = linkedHerInstallKey(machineID: machine.machineID, agent: agent)
            herProviderInstalls[key] = sessionID
            UserDefaults.standard.set(herProviderInstalls, forKey: Self.herProviderInstallsKey)
            justStartedHerInstalls[key] = sessionID
            if res.hasSession {
                heldSessions.removeAll { $0.sessionID == sessionID }
                heldSessions.insert(res.session, at: 0)
            }
            return sessionID
        } catch {
            report(error)
            return nil
        }
    }

    /// What a coding agent's sessions on m run with when the client names
    /// no model.
    func setAgentDefaults(_ m: Machine, _ d: Hermesh_Identity_V1_AgentDefaults) async {
        guard let api else { return }
        do {
            try await api.setAgentDefaults(m.machineID, d)
            machines = (try? await api.machines()) ?? machines
        } catch { report(error) }
    }

    /// Turns a coding agent provider on or off on m.
    func setAgentEnabled(_ m: Machine, agent: String, enabled: Bool) async {
        guard let api else { return }
        do {
            try await api.setAgentEnabled(m.machineID, agent: agent, enabled: enabled)
            machines = (try? await api.machines()) ?? machines
        } catch { report(error) }
    }

    /// Updates the outbound network proxy for m (agent == "") or a specific provider exception on m.
    @discardableResult
    func setNetworkProxy(_ m: Machine, agent: String = "", config: Hermesh_Identity_V1_NetworkProxyConfig) async -> Bool {
        guard let api else { return false }
        do {
            try await api.setNetworkProxy(m.machineID, agent: agent, config: config)
            machines = (try? await api.machines()) ?? machines
            return true
        } catch {
            report(error)
            return false
        }
    }

    /// Adds a project (or again, to change it), as the person just asked.
    func addProject(_ r: Hermesh_Local_V1_AddProjectRequest) async throws {
        signer.expect(.types([SigningPreview.adminCommand]))
        try await api?.addProject(r)
        SessionChoices.forgetWorktree(machine: r.machineID, project: r.projectID)
    }

    func createFolder(machine: String, parent: String, name: String, gitInit: Bool) async throws {
        signer.expect(.types([SigningPreview.adminCommand]))
        try await api?.createFolder(machine: machine, parent: parent, name: name, gitInit: gitInit)
    }

    func setProjectGroup(machine: String, group: Hermesh_Identity_V1_SetProjectGroup) async throws {
        signer.expect(.types([SigningPreview.adminCommand]))
        try await api?.setProjectGroup(machine: machine, group: group)
    }

    func removeProject(machine: String, project: String) async throws {
        signer.expect(.types([SigningPreview.adminCommand]))
        try await api?.removeProject(machine: machine, project: project)
        SessionChoices.forgetProjectChoices(machine: machine, project: project)
    }

    /// Adds p again, working another way (adding again changes it). A project is for every agent provider
    /// (docs/settings-environments.md §5.6).
    func saveProject(_ p: Project, workspace: Hermesh_Identity_V1_Workspace) async throws {
        var r = Hermesh_Local_V1_AddProjectRequest()
        r.machineID = p.machineID
        r.projectID = p.projectID
        r.path = p.path
        r.workspace = workspace
        r.defaultBaseRef = workspace == .inPlace ? "" : p.defaultBaseRef
        r.description_p = p.description_p
        try await addProject(r)
    }

    /// A machine's tasks' worktrees (docs/settings-environments.md §5.7); cached, its last scan.
    func workspaces(_ machine: String, cached: Bool) async throws -> Hermesh_Machine_V1_ListWorkspacesResponse {
        guard let api else { throw CancellationError() }
        let res = try await api.workspaces(machine: machine, cached: cached)
        workspaceSnapshots[machine] = res
        return res
    }

    /// Most recent background storage cleanup status for `machine`, merging live `Watch` status and workspace snapshot.
    func activeStorageCleanup(for machine: String) -> Hermesh_Machine_V1_StorageCleanupStatus? {
        let fromMachine = machines.first { $0.machineID == machine }.flatMap { $0.status.hasStorageCleanup ? $0.status.storageCleanup : nil }
        let fromSnap = workspaceSnapshots[machine].flatMap { $0.hasCleanup ? $0.cleanup : nil }
        switch (fromMachine, fromSnap) {
        case let (.some(a), .some(b)):
            return a.updatedUnixMs >= b.updatedUnixMs ? a : b
        case let (.some(a), nil):
            return a
        case let (nil, .some(b)):
            return b
        case (nil, nil):
            return nil
        }
    }

    /// Releases worktrees or launches a machine-hosted background cleanup job, keeping `workspaceSnapshots` immediately up to date.
    func releaseWorkspaces(
        _ machine: String,
        _ ws: [Hermesh_Machine_V1_Workspace],
        force: Bool = false,
        compactData: Bool = false,
        allowUnverified: Bool = false,
        asyncCleanup: Bool = false
    ) async {
        guard let api else { return }
        let prevSnap = workspaceSnapshots[machine]
        let runAsync = asyncCleanup || compactData

        if runAsync {
            if var snap = prevSnap {
                snap.cleanup = .with {
                    $0.jobID = "optimistic-\(Int64(Date().timeIntervalSince1970 * 1000))"
                    $0.phase = ws.isEmpty && compactData ? .compactingData : .releasingWorktrees
                    $0.totalWorktrees = UInt32(ws.count)
                    $0.targetBytes = ws.reduce(0) { $0 + $1.sizeBytes } + (compactData && snap.hasData ? snap.data.reclaimableBytes : 0)
                    $0.updatedUnixMs = Int64(Date().timeIntervalSince1970 * 1000)
                }
                workspaceSnapshots[machine] = snap
            }
            do {
                let res = try await api.releaseWorkspaces(
                    machine: machine,
                    sessions: ws.map(\.sessionID),
                    force: force,
                    compactData: compactData,
                    async: true,
                    allowUnverified: allowUnverified
                )
                if res.hasCleanup {
                    if var snap = workspaceSnapshots[machine] {
                        snap.cleanup = res.cleanup
                        workspaceSnapshots[machine] = snap
                    }
                    if res.cleanup.phase == .completed || res.cleanup.phase == .canceled || res.cleanup.phase == .failed {
                        _ = try? await workspaces(machine, cached: true)
                    }
                } else {
                    // Older hermeshd executed synchronously without `cleanup` status.
                    _ = try? await workspaces(machine, cached: true)
                    announceSyncReleaseResult(res, requested: ws)
                }
            } catch {
                if let prevSnap { workspaceSnapshots[machine] = prevSnap }
                report(error)
            }
            return
        }

        // Fast synchronous single/small-batch worktree release: optimistically remove rows at once.
        if var snap = prevSnap, !ws.isEmpty {
            let removeIDs = Set(ws.map(\.sessionID))
            let freedEst = snap.workspaces.filter { removeIDs.contains($0.sessionID) }.reduce(UInt64(0)) { $0 + $1.sizeBytes }
            snap.workspaces.removeAll { removeIDs.contains($0.sessionID) }
            if snap.diskFreeBytes > 0 { snap.diskFreeBytes += freedEst }
            workspaceSnapshots[machine] = snap
        }
        do {
            let res = try await api.releaseWorkspaces(
                machine: machine,
                sessions: ws.map(\.sessionID),
                force: force,
                compactData: false,
                async: false,
                allowUnverified: allowUnverified
            )
            _ = try? await workspaces(machine, cached: true)
            announceSyncReleaseResult(res, requested: ws)
        } catch {
            if let prevSnap { workspaceSnapshots[machine] = prevSnap }
            report(error)
        }
    }

    func cancelStorageCleanup(_ machine: String) async {
        guard let api else { return }
        do {
            let res = try await api.releaseWorkspaces(machine: machine, sessions: [], cancel: true)
            if res.hasCleanup, var snap = workspaceSnapshots[machine] {
                snap.cleanup = res.cleanup
                workspaceSnapshots[machine] = snap
            }
            _ = try? await workspaces(machine, cached: true)
        } catch { report(error) }
    }

    private func announceSyncReleaseResult(_ res: Hermesh_Machine_V1_ReleaseWorkspacesResponse, requested ws: [Hermesh_Machine_V1_Workspace]) {
        let done = res.results.filter(\.released).count
        let kept = res.results.count - done
        if done == 1, ws.count == 1 { show(String(localized: "Released the local worktree of “\(ws[0].title)”.")) }
        else if done > 0 { show(String(localized: "Released \(done) worktrees")) }
        if res.freedDataBytes > 0 { show(String(localized: "Freed \(byteText(res.freedDataBytes)) from database and caches.")) }
        if !res.dataError.isEmpty { show(res.dataError) }
        if kept > 0 { show(String(localized: "\(kept) worktrees changed and were kept")) }
    }

    func setWorkspacePolicy(_ machine: String, autoRelease: Bool) async {
        guard let api else { return }
        do { try await api.setWorkspacePolicy(machine: machine, autoRelease: autoRelease) } catch { report(error) }
    }

    func setScreenPolicy(_ machine: String, enabled: Bool) async {
        guard let api else { return }
        do { try await api.setScreenPolicy(machine: machine, enabled: enabled) } catch { report(error) }
    }

    /// Opens Remote Desktop to `m` once Face ID confirms the owner holds the phone, or explains why `m` can't show its screen yet.
    func openRemoteDesktop(_ m: Machine) {
        guard !m.local, m.online else { return }
        let s = m.status.screen
        if s.off {
            show(String(localized: "Remote Desktop is turned off on “\(m.machineName)”. Turn it on in Environment Settings."))
            return
        }
        if s.error == "consent" {
            show(String(localized: "“\(m.machineName)” is waiting for desktop permission at its screen (or run “hermeshd screen allow”)."))
            return
        }
        if api?.live == nil {
            activeScreen = ScreenSession(machineID: m.machineID, machineName: m.machineName, linux: m.status.platform.hasPrefix("linux/"), synthetic: true)
            return
        }
        Task {
            guard await Authentication.confirm(String(localized: "Control \(m.machineName)")) != nil else { return }
            activeScreen = ScreenSession(machineID: m.machineID, machineName: m.machineName, linux: m.status.platform.hasPrefix("linux/"))
        }
    }

    func rename(_ m: Machine, to name: String) async {
        guard let api else { return }
        signer.expect(.types([SigningPreview.adminCommand]))
        do {
            try await api.renameMachine(m.machineID, to: name)
            machines = (try? await api.machines()) ?? machines
        } catch { report(error) }
    }

    /// eraseHer: Her's data there is erased first, signed; the owner chose it in the dialog, so Face ID asks at once.
    func remove(_ m: Machine, eraseHer: Bool) async {
        guard let api else { return }
        if eraseHer { signer.expect(.types([SigningPreview.adminCommand])) }
        do {
            try await api.removeMachine(m.machineID, eraseHer: eraseHer)
            machines = (try? await api.machines()) ?? machines
            show(String(localized: "Removed “\(m.machineName)”"))
            if case .machine(let id)? = path.last, id == m.machineID { path.removeLast() }
        } catch { report(error) }
    }

    /// Turns Her on or off on a machine (SetHer, docs/her-server.md §5.6 / §9.2). Called from a sheet or after a
    /// confirmation alert, so Face ID asks at once.
    func setHer(_ m: Machine, enabled: Bool, erase: Bool = false) async -> Bool {
        guard let api else { return false }
        signer.expect(.types(enabled ? [SigningPreview.adminCommand, SigningPreview.grant] : [SigningPreview.adminCommand]))
        var r = Hermesh_Local_V1_SetHerRequest()
        r.machineID = m.machineID
        r.enabled = enabled
        r.erase = erase
        do {
            let _: Hermesh_Local_V1_SetHerResponse = try await api.call("SetHer", r, timeout: signingTimeout)
            return true
        } catch {
            report(error)
            return false
        }
    }

    /// Erases Her's data on a machine where she is off (SetHer off with erase, docs/her-server.md §5.6). The owner
    /// chose it in a dialog, so Face ID asks at once.
    func eraseHer(_ m: Machine) async -> Bool {
        await setHer(m, enabled: false, erase: true)
    }

    /// Check Again: that machine looks at its coding agents now.
    func recheck(machine id: String) async {
        guard let api else { return }
        do {
            try await api.checkAgents(machine: id)
            machines = (try? await api.machines()) ?? machines
        } catch { report(error) }
    }

    /// When a page showing updates has that machine look up its providers' latest releases: once it opens, and
    /// again when the machine knows none (it restarted while the page is open).
    func releasesStamp(machine id: String) -> String {
        guard let m = machines.first(where: { $0.machineID == id }), m.online else { return "" }
        return m.status.providerMaintenance.contains { !$0.targetVersion.isEmpty } ? "known" : "unknown"
    }

    /// That machine looks up its providers' latest releases, for a page showing updates: never in the background.
    func lookUpReleases(machine id: String) async {
        guard let api, (try? await api.checkAgents(machine: id, updates: true)) != nil else { return }
        machines = (try? await api.machines()) ?? machines
    }

    /// Refreshes account rate limits on each online machine when Limits opens;
    /// stale cached limits stay visible while fresh ones arrive over Watch.
    func refreshLimits() async {
        guard let api else { return }
        let ids = machines.filter(\.online).map(\.machineID)
        guard !ids.isEmpty else { return }
        let tasks = ids.map { id in
            Task { _ = try? await api.checkAgents(machine: id, limits: true) }
        }
        for t in tasks { await t.value }
        if let fresh = try? await api.machines() {
            machines = fresh
        }
    }

    /// A machine looks for its coding agents when asked: a page that needs
    /// them asks those with none listed (just joined, or just restarted).
    func recheckUnlisted() async {
        for m in machines where m.online && m.status.agents.isEmpty {
            await recheck(machine: m.machineID)
        }
    }

    func removeDevice(_ d: Device, eraseHer: Bool = false) async {
        guard let api else { return }
        do {
            try await api.removeDevice(d.keyID, eraseHer: eraseHer)
            devices = (try? await api.devices()) ?? devices
            machines = (try? await api.machines()) ?? machines
            show(String(localized: "Removed “\(d.label)”"))
            if case .machine(let id)? = path.last, id == d.machineID { path.removeLast() }
        } catch { report(error) }
    }

    /// Signs this iPhone out without giving up its management key: notifications and
    /// connections stop until SignIn.
    func signOut() async {
        guard let api else { return }
        do {
            try await api.signOut()
            await ownerGone(keepOwnerPrefs: true)
        } catch { report(error) }
    }

    /// Leaves the owner after this iPhone was removed: forgets it, and the owner
    /// role has the signer delete its key.
    func leave() async {
        guard let api else { return }
        do {
            try await api.leave()
            await ownerGone()
        } catch { report(error) }
    }

    /// This iPhone erases everything: it goes to its first run itself
    /// (finishErase), not as one erased from another device.
    @ObservationIgnored private var erasing = false
    /// Going to the first run, once.
    @ObservationIgnored private var leaving = false

    /// This iPhone belongs to no active owner now (signed out, left, or erased):
    /// the world goes, and onboarding shows.
    private func ownerGone(keepOwnerPrefs: Bool = false) async {
        guard !leaving else { return }
        leaving = true
        defer { leaving = false }
        background()
        forgetWorld(keepOwnerPrefs: keepOwnerPrefs)
        sheet = nil
        active = true // still in front: the core serves the onboarding
        await withCheckedContinuation { k in Core.resume { k.resume() } }
        await refreshStatus()
        phase = .onboarding
    }

    // MARK: Erasing everything (docs/erase-everything.md)

    /// What erasing everything would reach now (and, on the official
    /// service, the account's email to type); with an erase id, how it stands.
    func eraseStatus(_ eraseID: String = "") async throws -> Hermesh_Local_V1_EraseStatusResponse {
        guard let api else { throw CancellationError() }
        return try await api.eraseStatus(eraseID)
    }

    /// Signs the erase order (Face ID) and hands it to the server: from now
    /// on every device, machine and agent erases itself as it hears.
    func eraseEverything() async throws -> String {
        guard let api else { throw CancellationError() }
        signer.expect(.types([SigningPreview.eraseOrder]))
        erasing = true
        do { return try await api.eraseEverything() } catch {
            erasing = false
            throw error
        }
    }

    /// This iPhone erases itself, last, and the first run shows.
    func finishErase() async throws {
        try await api?.finishErase()
        await ownerGone()
        erasing = false
    }
}

/// list with each changed item (by key) replaced where it was or added, and
/// those removed dropped.
private func upsert<T>(_ list: [T], _ changed: [T], removed: [String], key: (T) -> String) -> [T] {
    if changed.isEmpty && removed.isEmpty { return list }
    let gone = Set(removed)
    var out = list.filter { !gone.contains(key($0)) }
    var at: [String: Int] = [:]
    for (i, x) in out.enumerated() { at[key(x)] = i }
    for c in changed {
        if let i = at[key(c)] { out[i] = c } else {
            at[key(c)] = out.count
            out.append(c)
        }
    }
    return out
}
