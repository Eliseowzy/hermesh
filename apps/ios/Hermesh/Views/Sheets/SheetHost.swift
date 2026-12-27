import HermeshProto
import HermeshSessions
import SwiftUI

/// Shows the sheet the model asks for.
struct SheetHost: View {
    @Environment(AppModel.self) private var model
    let kind: SheetKind

    var body: some View {
        content
            .safeAreaInset(edge: .bottom) {
                if model.isDemo {
                    Text("Demo Mode · All changes are simulated")
                        .font(.caption).foregroundStyle(.secondary).padding(8).frame(maxWidth: .infinity).background(.regularMaterial)
                }
            }
    }

    @ViewBuilder private var content: some View {
        switch kind {
        case .account: AccountSheet()
        case .pairing(let code): PairingSheet(code: code)
        case .sessionInfo(let id): SessionInfoSheet(id: id)
        case .sessionChanges(let id, let turn): SessionChangesSheet(id: id, initialTurn: turn)
        case .renew(let grant): RenewSheet(grantID: grant)
        case .scope(let grant): ScopeSheet(grantID: grant)
        case .connectAgent(let mcp):
            if model.isDemo { DemoPairingSheet(kind: .client) } else { ConnectAgentSheet(method: mcp ? .mcp : .cli) }
        case .mcpOn(let thenConnect): McpOnSheet(thenConnect: thenConnect)
        case .addMachine:
            if model.isDemo { DemoPairingSheet(kind: .machine) } else { AddMachineSheet() }
        case .enterCode: EnterCodeSheet()
        case .scan:
            if model.isDemo { DemoPairingSheet(kind: .machine) } else { ScanSheet() }
        case .addDevice:
            if model.isDemo { DemoPairingSheet(kind: .device) } else { AddDeviceSheet() }
        case .addProject(let machine, let forSession): AddProjectSheet(machineID: machine, forSession: forSession)
        case .addGroup(let machine, let root, let forSession, let keeping): AddGroupSheet(machineID: machine, root: root, forSession: forSession, keeping: keeping)
        case .search: SearchSheet()
        case .usageLimits: UsageLimitsSheet()
        case .migrateSession(let sessionID, let targetMachineID):
            MigrateSessionSheet(sessionID: sessionID, targetMachineID: targetMachineID)
        case .wake(let client, let agent, let wake): WakeSheet(clientID: client, agent: agent, existing: wake)
        case .share(let id):
            if model.status.selfHosted && !model.canShare { OfficialOnly(what: .share) } else { SharePanel(sessionID: id) }
        case .publish(let id):
            if model.status.selfHosted && !model.published.available { OfficialOnly(what: .publish) } else { PublishPanel(sessionID: id) }
        case .acceptShare(let link): AcceptShareSheet(link: link)
        }
    }
}

/// A sheet's close button.
struct CloseButton: ToolbarContent {
    @Environment(\.dismiss) private var dismiss
    var body: some ToolbarContent {
        ToolbarItem(placement: .cancellationAction) {
            Button("Close", systemImage: "xmark") { dismiss() }.accessibilityIdentifier("close")
        }
    }
}

// MARK: Session info

/// Who started the session, where it runs, and its context (the model and
/// reasoning effort it runs with, once known).
struct SessionInfoSheet: View {
    @Environment(AppModel.self) private var model
    let id: String

    var body: some View {
        NavigationStack {
            List {
                if let s = model.session(id) {
                    // The whole title: the bar's capsule ends a long one in ….
                    Section {
                        Text(s.displayTitle).font(.headline).fixedSize(horizontal: false, vertical: true)
                            .textSelection(.enabled)
                            .accessibilityIdentifier("session-info-title")
                    }
                    Section("Environment") {
                        LabeledContent("Started by", value: model.grantLabel(s))
                        LabeledContent("Machine / project") {
                            HStack(spacing: 6) {
                                EnvironmentBadge(
                                    machine: model.machines.first { $0.machineID == s.machineID },
                                    size: .sm,
                                    tiled: false
                                )
                                Text(verbatim: "\(model.machineName(s.machineID)) / \(s.projectID)")
                            }
                        }
                        LabeledContent("Coding agent", value: agentTitle(s.agent))
                        if !s.branch.isEmpty { LabeledContent("Branch", value: s.branch) }
                        LabeledContent("Started", value: s.createdDate.formatted(date: .abbreviated, time: .shortened))
                    }
                    if !s.model.isEmpty || !s.effort.isEmpty {
                        // What the agent does not tell (Claude Code's effort) follows its own setting.
                        let same = String(localized: "Same as \(agentTitle(s.agent))")
                        let models = model.machines.first { $0.machineID == s.machineID }?.status.agents.first { $0.name == s.agent }?.models ?? []
                        Section("Context") {
                            LabeledContent("Model", value: s.model.isEmpty ? same : modelTitle(s.model, models))
                            LabeledContent("Reasoning Effort", value: s.effort.isEmpty ? same : effortName(s.effort))
                        }
                    }
                }
            }
            .navigationTitle("Session Info")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { CloseButton() }
        }
        .presentationDetents([.medium, .large])
    }
}

/// One file's changes, unified: the phone is too narrow for side by side.
struct DiffView: View {
    let file: DiffFile

    var body: some View {
        GeometryReader { geo in
            ScrollView([.vertical, .horizontal]) {
                LazyVStack(alignment: .leading, spacing: 0) {
                    if file.binary { Text("A binary file").foregroundStyle(.secondary).padding() }
                    ForEach(Array(file.hunks.enumerated()), id: \.offset) { _, h in
                        Text(verbatim: h.header)
                            .fixedSize(horizontal: true, vertical: false)
                            .foregroundStyle(.secondary)
                            .padding(.horizontal, 12)
                            .padding(.vertical, 4)
                        ForEach(Array(h.lines.enumerated()), id: \.offset) { _, l in
                            HStack(spacing: 8) {
                                Text(verbatim: l.new.map(String.init) ?? l.old.map(String.init) ?? "")
                                    .foregroundStyle(.tertiary)
                                    .frame(width: 34, alignment: .trailing)
                                Text(verbatim: prefix(l) + l.text)
                                    .fixedSize(horizontal: true, vertical: false)
                                    .foregroundStyle(color(l))
                            }
                            .padding(.horizontal, 8).padding(.vertical, 1)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(background(l))
                        }
                    }
                }
                .frame(minWidth: geo.size.width, alignment: .leading)
                .font(.system(size: 12.5, design: .monospaced))
                .textSelection(.enabled)
            }
        }
        .navigationTitle(URL(fileURLWithPath: file.path).lastPathComponent)
        .navigationBarTitleDisplayMode(.inline)
    }

    private func prefix(_ l: DiffLine) -> String {
        switch l.kind {
        case .added: "+"
        case .removed: "-"
        case .context: " "
        case .note: ""
        }
    }

    private func color(_ l: DiffLine) -> Color {
        switch l.kind {
        case .added: .green
        case .removed: .red
        case .note: .secondary
        case .context: .primary
        }
    }

    private func background(_ l: DiffLine) -> Color {
        switch l.kind {
        case .added: .green.opacity(0.1)
        case .removed: .red.opacity(0.08)
        default: .clear
        }
    }
}

// MARK: Session changes (per-turn & cumulative directory-grouped browser)

struct SessionChangesSheet: View {
    @Environment(AppModel.self) private var model
    let id: String
    let initialTurn: Int
    @State private var scope: PanelTab.ChangesScope
    @State private var selectedPath: String?

    init(id: String, initialTurn: Int) {
        self.id = id
        self.initialTurn = initialTurn
        _scope = State(initialValue: initialTurn > 0 ? .turn : .all)
    }

    private var machineID: String { model.session(id)?.machineID ?? "" }
    private var checkpoints: [Hermesh_Session_V1_Checkpoint] { model.conversations.peek(id)?.checkpoints ?? [] }

    var body: some View {
        NavigationStack {
            SessionChangesBrowser(
                sessionID: id,
                machineID: machineID,
                checkpoints: checkpoints,
                initialTurn: initialTurn,
                scope: $scope,
                onPickFile: { path in selectedPath = path }
            )
            .navigationTitle("Changes")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { CloseButton() }
            .navigationDestination(item: $selectedPath) { path in
                let latestTurn = checkpoints.map { Int($0.runOrdinal) }.max() ?? 0
                let effectiveTurn = initialTurn > 0 ? initialTurn : latestTurn
                SingleFileDiffPage(
                    sessionID: id,
                    machineID: machineID,
                    turn: scope == .turn ? effectiveTurn : 0,
                    path: path
                )
            }
        }
        .presentationDetents([.medium, .large])
        .onChange(of: model.wide != nil, initial: true) { _, isWide in
            if isWide { absorbIntoSidePanel() }
        }
    }

    private func absorbIntoSidePanel() {
        guard model.wide != nil, model.visibleSessionID == id else { return }
        let files = model.sessionFiles.model(id, api: model.api)
        files.openChanges(turn: initialTurn, scope: scope, path: selectedPath ?? "")
        if case .sessionChanges(let sid, _) = model.sheet, sid == id {
            var tx = Transaction()
            tx.disablesAnimations = true
            withTransaction(tx) {
                model.sheet = nil
            }
        }
    }
}

struct SessionChangesBrowser: View {
    @Environment(AppModel.self) private var model
    let sessionID: String
    let machineID: String
    let checkpoints: [Hermesh_Session_V1_Checkpoint]
    let initialTurn: Int
    @Binding var scope: PanelTab.ChangesScope
    let onPickFile: (String) -> Void

    @State private var allFiles: [ChangedFileEntry]?
    @State private var allFailed = false
    @State private var turnFiles: [ChangedFileEntry]?
    @State private var turnFailed = false
    @State private var query = ""
    @State private var closedDirs: Set<String> = []

    private var latestTurn: Int { checkpoints.map { Int($0.runOrdinal) }.max() ?? 0 }
    private var effectiveTurn: Int { initialTurn > 0 ? initialTurn : latestTurn }
    private var turnCheckpoint: Hermesh_Session_V1_Checkpoint? {
        checkpoints.first { Int($0.runOrdinal) == effectiveTurn }
    }

    private var activeFiles: [ChangedFileEntry]? {
        if scope == .turn && effectiveTurn > 0 {
            return turnFiles ?? turnCheckpoint?.files.map(ChangedFileEntry.init)
        }
        return allFiles
    }

    private var activeFailed: Bool {
        scope == .turn && effectiveTurn > 0 ? (turnFailed && turnCheckpoint == nil) : allFailed
    }

    private var turnCount: Int {
        turnFiles?.count ?? turnCheckpoint?.files.count ?? 0
    }

    private var allCount: Int {
        allFiles?.count ?? 0
    }

    var body: some View {
        let files = activeFiles
        let groups = files.map { groupChangedFiles($0, query: query) } ?? []
        // A project group session's: under each repository (docs/project-groups.md §3.5).
        let repos = files.flatMap { groupChangesByRepo($0, query: query) }
        let totalAdd = files?.reduce(0) { $0 + $1.additions } ?? 0
        let totalDel = files?.reduce(0) { $0 + $1.deletions } ?? 0

        VStack(spacing: 0) {
            HStack(spacing: 10) {
                if effectiveTurn > 0 {
                    Picker("Changes", selection: $scope) {
                        Text("This turn (\(turnCount))").tag(PanelTab.ChangesScope.turn)
                        Text("All (\(allCount))").tag(PanelTab.ChangesScope.all)
                    }
                    .pickerStyle(.segmented)
                } else {
                    Text("All (\(allCount))")
                        .font(.subheadline.weight(.semibold))
                }
                Spacer(minLength: 4)
                if let files, !files.isEmpty {
                    HStack(spacing: 4) {
                        Text("+\(totalAdd)").foregroundStyle(.green)
                        if totalDel > 0 {
                            Text("−\(totalDel)").foregroundStyle(.red)
                        }
                    }
                    .font(.caption.monospaced())
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 9)

            if let files, !files.isEmpty {
                HStack(spacing: 7) {
                    Image(systemName: "magnifyingglass")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                    TextField("Filter changed files…", text: $query)
                        .font(.subheadline)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    if !query.isEmpty {
                        Button {
                            query = ""
                        } label: {
                            Image(systemName: "xmark.circle.fill")
                                .foregroundStyle(.tertiary)
                        }
                        .buttonStyle(.plain)
                    }
                }
                .padding(.horizontal, 10)
                .frame(height: 34)
                .background(Palette.fill, in: RoundedRectangle(cornerRadius: 9, style: .continuous))
                .padding(.horizontal, 16)
                .padding(.bottom, 8)
            }

            Divider()

            if let files {
                if files.isEmpty {
                    ContentUnavailableView {
                        Label("No changes", systemImage: "checkmark.circle")
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                } else if groups.isEmpty {
                    Text("No matching files")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                } else {
                    ScrollView {
                        LazyVStack(alignment: .leading, spacing: 2) {
                            if let repos {
                                ForEach(repos) { r in
                                    repoHead(r)
                                    ForEach(r.dirs) { g in dirSection(g) }
                                }
                            } else {
                                ForEach(groups) { g in
                                    dirSection(g)
                                }
                            }
                        }
                        .padding(.horizontal, 10)
                        .padding(.vertical, 8)
                    }
                }
            } else if activeFailed {
                Text("The changes can’t be fetched right now.")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                InlineLoader(text: "Reading the changes…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .accessibilityIdentifier("session-changes-browser")
        .task(id: "\(sessionID):\(checkpoints.count)") {
            await loadSummaries()
        }
    }

    private func repoHead(_ r: ChangedRepoGroup) -> some View {
        HStack(spacing: 7) {
            Image(systemName: "square.stack.3d.up").font(.footnote).foregroundStyle(.secondary)
            Text(verbatim: r.projectID).font(.subheadline.weight(.semibold)).lineLimit(1)
            Spacer(minLength: 6)
            HStack(spacing: 4) {
                Text("+\(r.additions)").foregroundStyle(.green)
                if r.deletions > 0 { Text("−\(r.deletions)").foregroundStyle(.red) }
            }
            .font(.caption.monospaced())
        }
        .padding(.horizontal, 8)
        .padding(.top, 10).padding(.bottom, 2)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("changes-repo-\(r.projectID)")
    }

    @ViewBuilder private func dirSection(_ g: ChangedDirGroup) -> some View {
        let closed = closedDirs.contains(g.dir) && query.trimmingCharacters(in: .whitespaces).isEmpty
        let dirLabel = g.dir == "." ? String(localized: "Root") : g.dir
        VStack(alignment: .leading, spacing: 0) {
            Button {
                if closedDirs.contains(g.dir) { closedDirs.remove(g.dir) } else { closedDirs.insert(g.dir) }
            } label: {
                HStack(spacing: 6) {
                    Image(systemName: "chevron.down")
                        .font(.system(size: 10, weight: .bold))
                        .foregroundStyle(.tertiary)
                        .rotationEffect(.degrees(closed ? -90 : 0))
                    SessionFileIcon(name: g.dir == "." ? "src" : g.dir, isDir: true, isOpen: !closed, size: 15)
                    Text(verbatim: dirLabel)
                        .font(.caption.monospaced().weight(.semibold))
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .truncationMode(.head)
                    Spacer(minLength: 6)
                    Text(verbatim: "\(g.files.count)")
                        .font(.caption2.monospaced())
                        .foregroundStyle(.tertiary)
                }
                .padding(.horizontal, 8)
                .frame(height: 28)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)

            if !closed {
                ForEach(g.files) { f in
                    let name = fileBaseName(f.path)
                    let app = fileAppearance(name, dir: false)
                    Button {
                        onPickFile(f.path)
                    } label: {
                        HStack(spacing: 7) {
                            SessionFileIcon(name: name, isDir: false, size: 16)
                            sessionFileNameText(name, dir: false, active: false)
                                .font(.subheadline.monospaced())
                                .lineLimit(1)
                                .truncationMode(.middle)
                            Spacer(minLength: 8)
                            HStack(spacing: 4) {
                                Text("+\(f.additions)").foregroundStyle(.green)
                                if f.deletions > 0 {
                                    Text("−\(f.deletions)").foregroundStyle(.red)
                                }
                            }
                            .font(.caption.monospaced())
                        }
                        .padding(.leading, 22)
                        .padding(.trailing, 8)
                        .frame(minHeight: 34)
                        .contentShape(.rect)
                        .opacity(app.dimmed ? 0.72 : 1)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(Text(verbatim: "\(name), +\(f.additions), −\(f.deletions)"))
                    .accessibilityIdentifier("changes-row-\(f.path)")
                }
            }
        }
    }

    private func loadSummaries() async {
        guard let api = model.api else { return }
        async let allReq = api.diffDetail(sessionID, machineID: machineID, statOnly: true)
        do {
            let res = try await allReq
            allFiles = res.files.map(ChangedFileEntry.init)
            allFailed = false
        } catch {
            allFailed = true
        }
        guard effectiveTurn > 0 else { return }
        do {
            let res = try await api.diffDetail(sessionID, machineID: machineID, turn: UInt32(effectiveTurn), statOnly: true)
            turnFiles = res.files.map(ChangedFileEntry.init)
            turnFailed = false
        } catch {
            turnFailed = true
        }
    }
}

struct SingleFileDiffPage: View {
    @Environment(AppModel.self) private var model
    let sessionID: String
    let machineID: String
    let turn: Int
    let path: String
    @State private var file: DiffFile?
    @State private var failed = false

    var body: some View {
        Group {
            if let file {
                DiffView(file: file)
            } else if failed {
                Text("The changes can’t be fetched right now.")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .navigationTitle(fileBaseName(path))
                    .navigationBarTitleDisplayMode(.inline)
            } else {
                InlineLoader(text: "Reading the changes…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .navigationTitle(fileBaseName(path))
                    .navigationBarTitleDisplayMode(.inline)
            }
        }
        .task(id: "\(sessionID):\(turn):\(path)") {
            guard let api = model.api else { return }
            do {
                let res = try await api.diffDetail(sessionID, machineID: machineID, turn: UInt32(max(0, turn)), path: path)
                let parsed = parseUnifiedDiff(res.diff)
                file = parsed.first(where: { $0.path == path }) ?? parsed.first ?? DiffFile(path: path)
            } catch {
                failed = true
            }
        }
    }
}

// MARK: Scope

/// The coding agents a grant can name; matches machine.AgentNames in hermeshd.
let codingAgentIDs = ["claude", "codex", "gemini", "antigravity", "cursor", "copilot", "opencode", "qwen", "qwenpaw", "goose", "omp", "auggie", "kimi", "kiro", "qoder", "qoder-cn", "deepseek", "codebuddy", "minimax", "grok"]

/// The coding agents ready on some machine.
func readyAgents(_ machines: [Machine]) -> [String] {
    let ready = Set(machines.flatMap { $0.status.agents.filter { $0.available && !$0.disabled }.map(\.name) })
    return codingAgentIDs.filter(ready.contains)
}

/// A personal agent's scope as the owner chooses it: projects (or all),
/// coding agents and lifetime.
struct ScopeChoice: Equatable {
    var allProjects = false
    /// "machineID/projectID".
    var projects: Set<String> = []
    /// Every coding agent, including ones installed later.
    var allAgents = true
    var agents: Set<String> = []
    var ttlDays = 30

    static let ttlChoices = [7, 30, 90]

    var complete: Bool { (allProjects || !projects.isEmpty) && (allAgents || !agents.isEmpty) }

    var agentsText: String {
        if allAgents { return String(localized: "All coding agents") }
        if agents.isEmpty { return String(localized: "None yet") }
        return listText(codingAgentIDs.filter(agents.contains).map(agentTitle))
    }

    var projectsText: String {
        if allProjects { return String(localized: "All projects") }
        if projects.isEmpty { return String(localized: "None yet") }
        return listText(projects.sorted().map { $0.split(separator: "/").last.map(String.init) ?? $0 })
    }

    var spec: GrantSpec {
        var s = GrantSpec()
        s.agents = allAgents ? ["*"] : agents.sorted()
        s.ttlDays = UInt32(ttlDays)
        if !allProjects {
            let pairs = projects.map { $0.split(separator: "/", maxSplits: 1).map(String.init) }
            s.machineIds = Array(Set(pairs.map { $0[0] })).sorted()
            s.projectIds = Array(Set(pairs.map { $0[1] })).sorted()
        }
        return s
    }

    /// A grant's scope; "*" (or nothing) means all.
    init() {}
    init(client: Client, projects all: [Project]) {
        let machines = client.spec.machineIds.filter { $0 != "*" }
        let ids = client.spec.projectIds.filter { $0 != "*" }
        let named = client.spec.agents.filter { $0 != "*" }
        allProjects = machines.isEmpty && ids.isEmpty
        projects = Set(all.filter { (machines.isEmpty || machines.contains($0.machineID)) && (ids.isEmpty || ids.contains($0.projectID)) }.map { "\($0.machineID)/\($0.projectID)" })
        allAgents = named.isEmpty
        agents = Set(named)
    }
}

/// The scope rows: projects, coding agents and lifetime.
struct ScopeRows: View {
    @Environment(AppModel.self) private var model
    @Binding var scope: ScopeChoice
    let projects: [Project]?
    var showsTTL = true

    var body: some View {
        Section {
            NavigationLink {
                ProjectPicker(scope: $scope, projects: projects ?? [])
            } label: {
                LabeledContent("Projects", value: scope.projectsText)
            }
            .accessibilityIdentifier("scope-projects")
            NavigationLink {
                AgentPicker(scope: $scope)
            } label: {
                LabeledContent("Coding agents", value: scope.agentsText)
            }
            .accessibilityIdentifier("scope-agents")
            if showsTTL {
                Picker("Valid for", selection: $scope.ttlDays) {
                    ForEach(ScopeChoice.ttlChoices, id: \.self) { d in Text("\(d) days").tag(d) }
                }
            }
        } footer: {
            if !scope.complete { Text("Choose at least one project, or All Projects, and one coding agent.") }
        }
    }
}

struct ProjectPicker: View {
    @Environment(AppModel.self) private var model
    @Binding var scope: ScopeChoice
    let projects: [Project]

    var body: some View {
        List {
            Section {
                Toggle("All projects (including ones added later)", isOn: $scope.allProjects)
            }
            if !scope.allProjects {
                ForEach(Dictionary(grouping: projects, by: \.machineID).sorted(by: { $0.key < $1.key }), id: \.key) { machine, ps in
                    Section(model.machineName(machine)) {
                        ForEach(ps, id: \.projectID) { p in
                            let key = "\(p.machineID)/\(p.projectID)"
                            Button {
                                if scope.projects.contains(key) { scope.projects.remove(key) } else { scope.projects.insert(key) }
                            } label: {
                                HStack {
                                    VStack(alignment: .leading) {
                                        Text(p.projectID)
                                        Text(p.path).font(.caption.monospaced()).foregroundStyle(.secondary)
                                    }
                                    Spacer()
                                    if scope.projects.contains(key) { Image(systemName: "checkmark").foregroundStyle(Color.accentColor) }
                                }
                            }
                            .tint(.primary)
                        }
                    }
                }
                if projects.isEmpty { Text("No projects yet. Add one on a machine’s page.").foregroundStyle(.secondary) }
            }
        }
        .navigationTitle("Projects")
    }
}

struct AgentPicker: View {
    @Environment(AppModel.self) private var model
    @Binding var scope: ScopeChoice
    /// Chosen when it opened: they stay listed, even when not ready, while the owner changes them.
    @State private var kept: Set<String>
    @State private var scanning = true

    init(scope: Binding<ScopeChoice>) {
        _scope = scope
        _kept = State(initialValue: scope.wrappedValue.agents)
    }

    var body: some View {
        let ready = readyAgents(model.machines)
        let listed = codingAgentIDs.filter { ready.contains($0) || kept.contains($0) }
        List {
            Section {
                Toggle("All coding agents (including ones installed later)", isOn: $scope.allAgents)
                    .accessibilityIdentifier("all-agents")
            }
            if !scope.allAgents {
                Section {
                    ForEach(listed, id: \.self) { a in
                        Button {
                            if scope.agents.contains(a) { scope.agents.remove(a) } else { scope.agents.insert(a) }
                        } label: {
                            HStack(spacing: 12) {
                                AgentLogo(id: a, size: 24)
                                Text(agentTitle(a))
                                Spacer()
                                if scope.agents.contains(a) { Image(systemName: "checkmark").foregroundStyle(Color.accentColor) }
                            }
                        }
                        .tint(.primary)
                        .accessibilityIdentifier("scope-agent-\(a)")
                    }
                    if listed.isEmpty {
                        if scanning {
                            HStack(spacing: 10) {
                                ProgressView()
                                Text("Scanning your machines…").foregroundStyle(.secondary)
                            }
                        } else {
                            Text("No coding agent found on your machines.").foregroundStyle(.secondary)
                        }
                    }
                }
            }
        }
        .navigationTitle("Coding Agents")
        .task {
            await model.recheckUnlisted()
            scanning = false
        }
    }
}

// MARK: Pairing

/// A request to connect: who asks, the verification code to compare, and
/// (for an agent) what it may use. Approving signs with Face ID at once:
/// this sheet is the confirmation. A device or an agent asking is a card of
/// its own, and what follows the approval takes its place in the card.
struct PairingSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let code: String
    @State private var scope = ScopeChoice()
    @State private var machineName = ""
    @State private var busy = false
    @State private var approving: PairingDetails?
    /// The device just approved: its name and the digits to type on it.
    @State private var device: (label: String, digits: String)?
    /// The machine just approved: its id, name and the digits to type on it.
    @State private var joining: (id: String, name: String, digits: String)?
    /// The agent just approved: its client id and name, for the first task.
    @State private var connected: (id: String, name: String)?

    var body: some View {
        if let device {
            if model.isDemo {
                NavigationStack {
                    ContentUnavailableView("Demo device added", systemImage: "checkmark.shield", description: Text("It now appears in Machines. No physical device was paired."))
                        .toolbar { CloseButton() }
                }
            } else { MatchSheet(label: device.label, digits: device.digits) }
        } else if let connected {
            FirstTask(clientID: connected.id, name: connected.name) { dismiss() }
                .fittedSheet()
        } else if let joining {
            MachineJoining(machineID: joining.id, name: joining.name, digits: joining.digits) { dismiss() }
                .fittedSheet()
        } else if let p = pairing, p.kind == .device {
            DeviceCard(pairing: p, busy: busy, approve: { approve(p) }, deny: { deny(p) }, close: { dismiss() })
                .fittedSheet()
        } else if let p = pairing, p.kind == .client {
            ClientCard(pairing: p, report: selfReport(p), scope: $scope, busy: busy, approve: { approve(p) }, deny: { deny(p) }, close: { dismiss() })
        } else {
            form
        }
    }

    private var form: some View {
        NavigationStack {
            Group {
                if let p = pairing {
                    form(p)
                } else {
                    ContentUnavailableView("This request is gone", systemImage: "checkmark.circle", description: Text("It may have been approved elsewhere, or it expired."))
                }
            }
            .toolbar { CloseButton() }
        }
        .presentationDetents([.large])
        .task {
            if let p = pairing { machineName = p.label }
        }
    }

    private var pairing: PairingDetails? { model.pairings.first { $0.code == code } ?? approving }

    private func form(_ p: PairingDetails) -> some View {
        List {
            Section {
                VStack(spacing: 10) {
                    AgentLogo(id: p.label, size: 58)
                    Text(PairingText.title(p)).font(.title2.bold()).multilineTextAlignment(.center)
                    Text(selfReport(p)).font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center)
                    if !p.confirmed {
                        CodeTiles(code: p.verificationCode, caption: "Does it match what the other side shows?").padding(.top, 8)
                    }
                }
                .frame(maxWidth: .infinity)
                .listRowBackground(Color.clear)
            }
            if p.confirmed && p.kind == .machine {
                Section {
                    Label {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("The pairing code matches this machine’s key")
                            Text(p.code).font(.footnote.monospaced()).foregroundStyle(.secondary)
                        }
                    } icon: {
                        Image(systemName: "checkmark.circle.fill").foregroundStyle(.green)
                    }
                    .accessibilityIdentifier("code-matches")
                }
            }
            switch p.kind {
            case .machine:
                Section {
                    TextField("Machine name", text: $machineName).autocorrectionDisabled()
                        .accessibilityIdentifier("machine-name")
                } header: {
                    Text("Name this machine")
                } footer: {
                    Text("Agents find projects as “machine/project”. Once approved, add projects to it on its page and choose which grants may use them.")
                }
            default:
                EmptyView()
            }
            Section {
                VStack(spacing: 14) {
                    CardButton(title: "Approve", systemImage: "faceid") { approve(p) }
                        .disabled(busy || (p.kind == .machine && machineName.isEmpty))
                        .accessibilityIdentifier("approve")
                    Button("Deny") { deny(p) }
                }
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets())
            }
        }
    }

    private func deny(_ p: PairingDetails) {
        model.dismissedPairings.insert(p.code)
        model.show(p.confirmed ? String(localized: "Put off.") : String(localized: "Put off. Don’t approve unless the codes match."))
        dismiss()
    }

    private func selfReport(_ p: PairingDetails) -> String {
        let who = [p.hostname, p.platform].filter { !$0.isEmpty }.joined(separator: " · ")
        if who.isEmpty { return p.confirmed ? "" : String(localized: "Compare the code with what it shows.") }
        return String(localized: "It says it is: \(who)")
    }

    private func approve(_ p: PairingDetails) {
        busy = true
        approving = p
        Task {
            defer { busy = false }
            switch p.kind {
            case .client:
                var spec = scope.spec
                spec.label = p.label
                if await model.approveClient(p, spec: spec) { connected = (p.subjectID, p.label) } else { approving = nil }
            case .machine:
                if let res = await model.approveMachine(p, name: machineName) {
                    joining = (res.machineID.isEmpty ? p.subjectID : res.machineID, machineName, res.matchCode)
                } else {
                    approving = nil
                }
            default:
                if let res = await model.approveDevice(p, inline: true) { device = (p.label, res.matchCode) } else { approving = nil }
            }
        }
    }
}

/// A device asking to become a trusted one, as a card like the system's own
/// when AirPods come near: what asks, the code to compare, one button.
private struct DeviceCard: View {
    let pairing: PairingDetails
    let busy: Bool
    let approve: () -> Void
    let deny: () -> Void
    let close: () -> Void

    var body: some View {
        let p = pairing
        VStack(spacing: 0) {
            Image(systemName: deviceSymbol(p.platform))
                .font(.system(size: 80, weight: .thin)).symbolRenderingMode(.hierarchical)
                .frame(height: 96)
            Text(p.label).font(.title2.bold()).multilineTextAlignment(.center).padding(.top, 18)
            Text(subtitle).font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center).padding(.top, 4)
            if !p.confirmed {
                VStack(spacing: 10) {
                    HStack(spacing: 8) {
                        ForEach(Array(p.verificationCode.split(separator: "-").enumerated()), id: \.offset) { _, g in
                            Text(g).font(.system(size: 22, weight: .semibold, design: .monospaced)).tracking(1)
                                .frame(maxWidth: .infinity).padding(.vertical, 12)
                                .background(.fill.tertiary, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                        }
                    }
                    Text("The same as on “\(p.label)”?").font(.footnote).foregroundStyle(.secondary)
                }
                .accessibilityElement(children: .combine)
                .accessibilityIdentifier("verification-code")
                .padding(.top, 26)
            }
            Text("Once approved, it approves machines, personal agents and new devices, as this iPhone does. Approve only if it is in your hands.")
                .font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
                .padding(.top, 22)
            CardButton(title: "Approve", systemImage: "faceid", action: approve)
                .disabled(busy)
                .accessibilityIdentifier("approve")
                .padding(.top, 26)
            Button("Deny", action: deny).padding(.top, 14)
        }
        .padding(.horizontal, 26).padding(.top, 44).padding(.bottom, 6)
        .overlay(alignment: .topTrailing) { CardCloseButton(action: close).padding(16) }
    }

    /// Its platform, and the name its computer goes by when that differs.
    private var subtitle: String {
        let platform = ["windows": "Windows", "macos": "Mac", "linux": "Linux", "ios": "iPhone"][pairing.platform] ?? pairing.platform
        let host = pairing.hostname == pairing.label ? "" : pairing.hostname
        return [platform, host, String(localized: "Wants to become a trusted device")].filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

/// A device's picture by its platform.
private func deviceSymbol(_ platform: String) -> String {
    switch platform {
    case "ios": "iphone"
    case "macos": "laptopcomputer"
    default: "desktopcomputer"
    }
}

/// An agent asking to connect, as a card like a device's: who asks, the code
/// to compare when it was not confirmed already, what it may use, one
/// button. A row of its scope opens its picker, the card growing to full
/// height until it comes back.
private struct ClientCard: View {
    @Environment(AppModel.self) private var model
    let pairing: PairingDetails
    let report: String
    @Binding var scope: ScopeChoice
    let busy: Bool
    let approve: () -> Void
    let deny: () -> Void
    let close: () -> Void
    @State private var path: [Page] = []
    @State private var height: CGFloat = 560

    enum Page { case projects, agents }

    var body: some View {
        NavigationStack(path: $path) {
            card
                .fixedSize(horizontal: false, vertical: true)
                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height = $0 }
                .frame(maxHeight: .infinity, alignment: .top)
                .toolbar(.hidden, for: .navigationBar)
                .navigationDestination(for: Page.self) { page in
                    switch page {
                    case .projects: ProjectPicker(scope: $scope, projects: model.projects)
                    case .agents: AgentPicker(scope: $scope)
                    }
                }
        }
        .presentationDetents(path.isEmpty ? [.height(height)] : [.large])
    }

    private var card: some View {
        let p = pairing
        return VStack(spacing: 0) {
            AgentLogo(id: p.label, size: 58)
            Text(PairingText.title(p)).font(.title2.bold()).multilineTextAlignment(.center).padding(.top, 16)
            if !report.isEmpty {
                Text(report).font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center).padding(.top, 4)
            }
            if !p.confirmed {
                CodeTiles(code: p.verificationCode, caption: "Does it match what the other side shows?").padding(.top, 22)
            }
            rows.padding(.top, 22)
            VStack(spacing: 2) {
                Text("In these projects it can do anything you can.")
                if !p.custodian.isEmpty {
                    let host = URL(string: p.custodian)?.host ?? p.custodian
                    Text("\(host) keeps its key, can act for it, and sees the sessions it reaches.")
                }
            }
            .font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
            .padding(.top, 14)
            CardButton(title: "Approve", systemImage: "faceid", action: approve)
                .disabled(busy || !scope.complete)
                .accessibilityIdentifier("approve")
                .padding(.top, 22)
            Button("Deny", action: deny).padding(.top, 14)
        }
        .padding(.horizontal, 26).padding(.top, 44).padding(.bottom, 6)
        .overlay(alignment: .topTrailing) { CardCloseButton(action: close).padding(16) }
    }

    /// Its scope: projects and coding agents open their pickers; the
    /// lifetime is a menu.
    private var rows: some View {
        VStack(spacing: 0) {
            NavigationLink(value: Page.projects) {
                row("Projects") {
                    if scope.allProjects || !scope.projects.isEmpty {
                        Text(scope.projectsText)
                    } else {
                        Text("Choose…").foregroundStyle(Color.accentColor)
                    }
                }
            }
            .accessibilityIdentifier("scope-projects")
            Divider().padding(.leading, 16)
            NavigationLink(value: Page.agents) {
                row("Coding agents") {
                    let chosen = codingAgentIDs.filter(scope.agents.contains)
                    if scope.allAgents {
                        Text(scope.agentsText)
                    } else if chosen.isEmpty {
                        Text("Choose…").foregroundStyle(Color.accentColor)
                    } else {
                        HStack(spacing: 4) {
                            ForEach(chosen.prefix(4), id: \.self) { AgentLogo(id: $0, size: 18) }
                            Text("\(chosen.count) chosen").padding(.leading, 2)
                        }
                        .accessibilityElement(children: .ignore)
                        .accessibilityLabel(listText(chosen.map(agentTitle)))
                    }
                }
            }
            .accessibilityIdentifier("scope-agents")
            Divider().padding(.leading, 16)
            LabeledContent("Valid for") {
                Picker("Valid for", selection: $scope.ttlDays) {
                    ForEach(ScopeChoice.ttlChoices, id: \.self) { d in Text("\(d) days").tag(d) }
                }
                .labelsHidden().tint(.secondary)
            }
            .padding(.leading, 16).padding(.trailing, 4).frame(minHeight: 44)
        }
        .buttonStyle(.plain)
        .background(.fill.tertiary, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
    }

    private func row(_ title: LocalizedStringKey, @ViewBuilder value: () -> some View) -> some View {
        HStack(spacing: 8) {
            Text(title)
            Spacer(minLength: 12)
            value().foregroundStyle(.secondary).lineLimit(1)
            Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
        }
        .padding(.horizontal, 16).frame(minHeight: 44).contentShape(.rect)
    }
}

/// After a machine is approved, as a card like a device's: the two digits
/// to type on it, when it asked for them, until it connects; then that it
/// joined, and its page.
struct MachineJoining: View {
    @Environment(AppModel.self) private var model
    let machineID: String
    let name: String
    let digits: String
    let close: () -> Void
    @State private var long = false

    private var joined: Bool { model.machines.contains { $0.machineID == machineID && $0.online } }

    var body: some View {
        VStack(spacing: 0) {
            if joined {
                Image(systemName: "checkmark.circle.fill").font(.system(size: 58)).foregroundStyle(.green)
                Text("“\(name)” joined").font(.title2.bold()).multilineTextAlignment(.center).padding(.top, 16)
                    .accessibilityIdentifier("machine-joined")
                Text("Add projects to it on its page.").font(.subheadline).foregroundStyle(.secondary).padding(.top, 4)
                CardButton(title: "Open \(name)") {
                    close()
                    if model.accountPresented { model.accountPath.append(.machine(machineID)) }
                    else { model.path.append(.machine(machineID)) }
                }
                .accessibilityIdentifier("open-machine")
                .padding(.top, 26)
            } else {
                if digits.isEmpty {
                    WaitingMark(size: 58)
                } else {
                    Text("Type these digits on “\(name)”").font(.title2.bold()).multilineTextAlignment(.center)
                    DigitTiles(digits: digits).padding(.top, 22)
                    Text("They prove the approval came from your own device.")
                        .font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center).padding(.top, 14)
                }
                HStack(spacing: 8) {
                    WaitingMark(size: 16)
                    Text("Waiting for “\(name)” to connect…")
                }
                .font(.footnote).foregroundStyle(.secondary)
                .padding(.top, 22)
                if long {
                    Button("It didn’t join? Remove it", role: .destructive) {
                        Task {
                            if let m = model.machines.first(where: { $0.machineID == machineID }) { await model.remove(m, eraseHer: false) }
                            close()
                        }
                    }
                    .padding(.top, 14)
                }
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.horizontal, 26).padding(.top, 64).padding(.bottom, 6) // the title below the close button
        .overlay(alignment: .topTrailing) { CardCloseButton(action: close).padding(16) }
        .task {
            try? await Task.sleep(for: .seconds(120))
            long = true
        }
    }
}

/// What to send an agent just connected: one short task that shows the whole
/// way works.
func firstTaskPrompt(_ model: AppModel) -> String {
    let agent = model.machines.flatMap { $0.status.agents.filter { $0.available && $0.loggedIn && !$0.disabled }.map(\.name) }.first.map(agentTitle) ?? String(localized: "a coding agent")
    if let project = model.projects.first?.projectID {
        return String(localized: "Use Hermesh to have \(agent) say hello to me in the \(project) project.")
    }
    return String(localized: "Use Hermesh to have \(agent) say hello to me.")
}

/// After an agent is approved, in the card that asked: one thing to send it
/// that shows the whole way works (as the Mac's first task), then its first
/// session as soon as it starts.
struct FirstTask: View {
    @Environment(AppModel.self) private var model
    let clientID: String
    let name: String
    let close: () -> Void

    private var prompt: String { firstTaskPrompt(model) }

    private var first: Session? {
        model.sessions.filter { $0.createdBy == clientID }.min { $0.createdAt.date < $1.createdAt.date }
    }

    var body: some View {
        VStack(spacing: 0) {
            AgentLogo(id: name, size: 58)
                .overlay(alignment: .bottomTrailing) {
                    Image(systemName: "checkmark.circle.fill").font(.system(size: 24))
                        .symbolRenderingMode(.palette).foregroundStyle(.white, .green)
                        .offset(x: 7, y: 7)
                }
            Text("“\(name)” is connected").font(.title2.bold()).multilineTextAlignment(.center).padding(.top, 16)
                .accessibilityIdentifier("client-connected")
            Text(model.isDemo ? "Start a simulated task to try it:" : "Send it this to try it:").font(.subheadline).foregroundStyle(.secondary).padding(.top, 4)
            Text(prompt).font(.callout).textSelection(.enabled)
                .padding(14).frame(maxWidth: .infinity, alignment: .leading)
                .background(.fill.tertiary, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                .padding(.top, 22)
            HStack(spacing: 8) {
                WaitingMark(size: 16)
                Text("As soon as it starts working, its session opens here.")
            }
            .font(.footnote).foregroundStyle(.secondary)
            .padding(.top, 14)
            if model.isDemo {
                CardButton(title: "Run Demo Task", systemImage: "play.fill") {
                    model.runDemoTask(client: clientID)
                    close()
                }.accessibilityIdentifier("run-demo-task").padding(.top, 22)
            } else {
                CardButton(title: "Copy", systemImage: "doc.on.doc") {
                    UIPasteboard.general.string = prompt
                    model.show(String(localized: "Copied"))
                }
                .accessibilityIdentifier("copy-prompt")
                .padding(.top, 22)
                ShareLink(item: prompt) { Text("Send…") }.padding(.top, 14)
            }
        }
        .padding(.horizontal, 26).padding(.top, 44).padding(.bottom, 6)
        .overlay(alignment: .topTrailing) { CardCloseButton(action: close).padding(16) }
        .onChange(of: first?.sessionID) { _, id in
            if let id {
                close()
                model.openSession(id)
            }
        }
    }
}

// MARK: Grants

/// Renews a grant: the same scope for longer, signed again.
struct RenewSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let grantID: String
    @State private var days = 30
    @State private var busy = false

    var body: some View {
        NavigationStack {
            if let c = model.grant(id: grantID) {
                List {
                    Section {
                        Picker("Valid for", selection: $days) {
                            ForEach(ScopeChoice.ttlChoices, id: \.self) { d in Text("\(d) days").tag(d) }
                        }
                        .pickerStyle(.segmented)
                    } footer: {
                        Text("Its projects and coding agents stay the same. Once you confirm with Face ID, “\(c.label)” works with the new expiry and the old grant stops working.")
                    }
                }
                .navigationTitle("Renew “\(c.label)”")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    CloseButton()
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Renew") {
                            busy = true
                            var spec = c.spec
                            spec.ttlDays = UInt32(days)
                            Task {
                                if await model.update(c, spec: spec, done: String(localized: "Renewed “\(c.label)” for \(days) days")) { dismiss() }
                                busy = false
                            }
                        }
                        .disabled(busy)
                        .accessibilityIdentifier("renew-confirm")
                    }
                }
            }
        }
        .presentationDetents([.medium])
    }
}

/// Changes what a grant may use.
struct ScopeSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let grantID: String
    @State private var scope = ScopeChoice()
    @State private var loadedWith: Bool?
    @State private var busy = false

    var body: some View {
        NavigationStack {
            if let c = model.grant(id: grantID) {
                List {
                    ScopeRows(scope: $scope, projects: model.projects, showsTTL: false)
                    Section {
                    } footer: {
                        Text("Once you confirm with Face ID, “\(c.label)” works with the new settings and the old ones stop working at once.")
                    }
                }
                .navigationTitle("What “\(c.label)” Can Use")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    CloseButton()
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Save") {
                            busy = true
                            var spec = scope.spec
                            spec.label = c.label
                            spec.ttlDays = model.isDemo ? 0 : UInt32(max(1, c.daysLeft(now: Date())))
                            spec.taskVisibility = c.spec.taskVisibility
                            spec.maxConcurrentSessions = c.spec.maxConcurrentSessions
                            Task {
                                if await model.update(c, spec: spec, done: String(localized: "“\(c.label)” works with the new settings")) { dismiss() }
                                busy = false
                            }
                        }
                        .disabled(busy || !scope.complete)
                    }
                }
                .task(id: model.isDemo ? model.hasWorld : !model.projects.isEmpty) { // again once the projects came (the first Watch after a launch)
                    let ready = model.isDemo ? model.hasWorld : !model.projects.isEmpty
                    // Not on coming back from a picker: it would undo the choice.
                    guard loadedWith != ready, ready || !model.isDemo else { return }
                    loadedWith = ready
                    scope = ScopeChoice(client: c, projects: model.projects)
                }
            }
        }
    }
}
