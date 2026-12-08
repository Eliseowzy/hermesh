import HermeshHer
import HermeshKit
import HermeshProto
import HermeshSessions
import SwiftUI

// The environments and what each has (docs/settings-environments.md §4.2, §5.9): one page per
// environment, as Settings shows a device, and its pages: name, agent providers, projects, Her
// and storage. The same structure as the Mac's settings; this iPhone is not one of them.

/// Whether this machine advertises a desktop screen (ready, missing permission, locked, or turned off).
extension Hermesh_Local_V1_Machine {
    var hasRemoteDesktop: Bool {
        hasStatus && status.hasScreen && (status.screen.available || !status.screen.way.isEmpty || status.screen.off)
    }

    var canShowRemoteDesktopInMenu: Bool {
        !local && online && hasRemoteDesktop
    }
}

/// A size as Files counts it.
func byteText<T: BinaryInteger>(_ n: T) -> String {
    ByteCountFormatter.string(fromByteCount: Int64(n), countStyle: .file)
}

/// hermeshd there answers method of its admin service: what its status lists; nil for a machine
/// from before the list, taken as yes (docs/version-skew.md §6.1).
func machineAnswers(_ m: Machine, _ method: String) -> Bool? {
    m.status.methods.isEmpty ? nil : m.status.methods.contains(method)
}

/// The environments, each opening its page: where the overview sends the owner when several can't be
/// reached.
struct EnvironmentsView: View {
    var isRoot = true
    @Environment(AppModel.self) private var model
    @Environment(\.barsOnTheSide) private var sideBars
    @Environment(\.menuCoversPage) private var menuCoversPage

    var body: some View {
        let trusted = Set(model.devices.map(\.machineID).filter { !$0.isEmpty })
        List {
            Section {
                EnvironmentRows(trusted: trusted)
            }
        }
        .navigationTitle("Environments")
        .rootToolbar(enabled: isRoot)
        .toolbar {
            if !(isRoot && sideBars && !model.menuBeside) && !menuCoversPage {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("Add Environment…", systemImage: "plus") { model.sheet = .addMachine }
                }
            }
        }
    }
}

/// One row per environment, its state on the right.
struct EnvironmentRows: View {
    var trusted: Set<String> = []
    @Environment(AppModel.self) private var model

    var body: some View {
        ForEach(model.machines, id: \.machineID) { m in
            NavigationLink(value: Route.machine(m.machineID)) { MachineRow(machine: m, trusted: trusted.contains(m.machineID)) }
                .accessibilityIdentifier("machine-\(m.machineName)")
        }
        if model.machines.isEmpty {
            if model.hasWorld { Text("No environments yet.").foregroundStyle(.secondary) } else { PageLoader(text: "Reading your environments…") }
        }
    }
}

/// An environment: its icon, name and state; paused, a banner to resume; its name, agent providers,
/// projects, Her and storage, each a page; its system and Hermesh; pausing and removing it.
struct EnvironmentView: View {
    @Environment(AppModel.self) private var model
    let id: String
    @State private var confirm: Confirm?
    @State private var help: Help?
    @State private var storage: Hermesh_Machine_V1_ListWorkspacesResponse?

    private enum Confirm {
        case update(running: Int)
        case remove
    }

    private enum Help: Identifiable {
        case reconnect, update
        var id: Self { self }
    }

    var body: some View {
        Group {
            if let m = model.machines.first(where: { $0.machineID == id }) {
                content(m)
            } else {
                ContentUnavailableView("This environment is gone", systemImage: "desktopcomputer")
            }
        }
    }

    private func content(_ m: Machine) -> some View {
        let agents = sortedAgents(m.status.agents)
        let enabledInstalled = agents.installed.filter { !$0.disabled }
        let ready = enabledInstalled.filter(\.loggedIn).count
        let unsigned = enabledInstalled.count - ready
        let disabledCount = agents.installed.count - enabledInstalled.count
        let projects = model.projects.filter { $0.machineID == m.machineID }.count
        let version = m.status.version.isEmpty ? m.version : m.status.version
        let updPhase = model.machineUpdatePhase(m)
        let supportsUpdateStatus = m.status.abilities.contains("machine_update")
        let canRemoteUpdate = supportsUpdateStatus && m.status.update.supported
        let availVer = m.status.update.availableVersion
        let hasUpdate = supportsUpdateStatus
            ? (!availVer.isEmpty && isNewerVersion(availVer, than: version))
            : isOlder(version)
        let runningTasks = model.runningTasksCount(on: m)
        let answers = machineAnswers(m, "ListWorkspaces")
        return List {
            Section { hero(m) }
            if m.online && m.status.paused {
                Section {
                    HStack(spacing: 12) {
                        Image(systemName: "pause.circle.fill").foregroundStyle(.orange)
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Not accepting new tasks")
                            Text("Running tasks go on; new ones start once you resume.").font(.subheadline).foregroundStyle(.secondary)
                        }
                        Spacer(minLength: 0)
                        Button("Resume") { Task { await model.setPaused(m, false) } }.buttonStyle(.bordered)
                            .accessibilityIdentifier("env-resume")
                    }
                    .listRowBackground(Color.orange.opacity(0.12))
                }
            }
            if !m.online && updPhase == nil {
                Section {
                    Button("How to Reconnect", systemImage: "questionmark.circle") { help = .reconnect }
                        .accessibilityIdentifier("machine-offline")
                }
            }
            Section {
                NavigationLink(value: Route.environmentName(m.machineID)) {
                    LabeledContent("Name", value: m.machineName)
                }
                .disabled(!m.online)
                .accessibilityIdentifier("env-name")
            }
            Section {
                entry("Agent Providers", symbol: "chevron.left.forwardslash.chevron.right", color: .gray, route: .providers(m.machineID), id: "env-providers", off: !m.online && model.providerMachine(m).status.providerMaintenance.isEmpty) {
                    if m.online {
                        Text("\(ready) available")
                            + (unsigned > 0 ? Text(" · \(unsigned)").foregroundStyle(.orange) : Text(verbatim: ""))
                            + (disabledCount > 0 ? Text(" · \(disabledCount) disabled") : Text(verbatim: ""))
                    } else {
                        Text(verbatim: "—")
                    }
                }
                entry("Network", symbol: "globe", color: .cyan, route: .network(m.machineID), id: "env-network", off: !m.online) {
                    if !m.online {
                        Text(verbatim: "—")
                    } else if machineAnswers(m, "TestNetworkProxy") == false {
                        Text("Needs Update")
                    } else {
                        Text(networkSummaryText(m))
                    }
                }
                entry("Projects", symbol: "folder.fill", color: .teal, route: .projects(m.machineID), id: "env-projects", off: !m.online) {
                    Text(m.online ? "\(projects)" : "—")
                }
                entry("Her", symbol: "heart.fill", color: .purple, route: .environmentHer(m.machineID), id: "env-her", off: false) {
                    Text(m.her.enabled ? "On" : "Off")
                }
                if m.hasRemoteDesktop {
                    entry("Remote Desktop", symbol: "display", color: .blue, route: .remoteDesktop(m.machineID), id: "env-screen", off: !m.online) {
                        if !m.online {
                            Text(verbatim: "—")
                        } else if m.status.screen.off {
                            Text("Off")
                        } else if m.status.screen.error == "screen_recording" || m.status.screen.error == "consent" || (m.status.screen.way == "darwin" && !m.status.screen.canControl) {
                            Text("Needs Permission").foregroundStyle(.orange)
                        } else if m.status.screen.error == "locked" {
                            Text("Locked")
                        } else if !m.status.screen.viewer.isEmpty {
                            Text(verbatim: m.status.screen.viewer)
                        } else {
                            Text("On")
                        }
                    }
                }
                entry("Storage", symbol: "externaldrive.fill", color: .brown, route: .storage(m.machineID), id: "env-storage", off: !m.online) {
                    let snap = model.workspaceSnapshots[m.machineID] ?? storage
                    if !m.online { Text(verbatim: "—") } else if answers == false { Text("Needs Update") } else if let snap { Text(byteText(snap.workspaces.reduce(0) { $0 + $1.sizeBytes } + (snap.hasData ? snap.data.totalBytes : 0))) } else { Text(verbatim: "") }
                }
            }
            Section {
                let platform = platformText(m.status.platform)
                if !platform.isEmpty { LabeledContent("Operating System", value: platform) }
                if !version.isEmpty {
                    LabeledContent {
                        HStack(spacing: 10) {
                            Text(version).lineLimit(1).truncationMode(.middle)
                            if let updPhase {
                                HStack(spacing: 6) {
                                    ProgressView().controlSize(.small)
                                    Text(updPhase == "waiting" ? "Waiting for Idle…" : "Updating…")
                                        .font(.subheadline)
                                        .foregroundStyle(.secondary)
                                }
                                .accessibilityIdentifier("machine-updating")
                            } else if hasUpdate {
                                Button("Update") {
                                    if m.online && canRemoteUpdate {
                                        confirm = .update(running: runningTasks)
                                    } else {
                                        help = .update
                                    }
                                }
                                .buttonStyle(.glass)
                                .accessibilityIdentifier("machine-update")
                            }
                        }
                    } label: {
                        Text(verbatim: "Hermesh")
                    }
                }
            }
            if m.online {
                Section {
                    Button(m.status.paused ? "Accept New Tasks" : "Stop Accepting New Tasks") { Task { await model.setPaused(m, !m.status.paused) } }
                        .accessibilityIdentifier("accept-sessions")
                } footer: {
                    Text("Running tasks aren’t affected.")
                }
            }
            Section {
                Button("Remove…", role: .destructive) { confirm = .remove }
                    .frame(maxWidth: .infinity)
                    .accessibilityIdentifier("env-remove")
            } footer: {
                if device(m) != nil { Text("“\(m.machineName)” is also your trusted device: removing it removes the device too.") }
            }
        }
        .navigationTitle(m.machineName)
        .navigationBarTitleDisplayMode(.inline)
        .task(id: m.online) {
            // A machine looks for its coding agents when asked: opened with none listed (just joined), it is asked once.
            if m.online, m.status.agents.isEmpty { await model.recheck(machine: m.machineID) }
            if m.online, answers != false { storage = try? await model.workspaces(m.machineID, cached: true) }
        }
        .refreshable { await model.recheck(machine: m.machineID) }
        .sheet(item: $help) { h in
            switch h {
            case .reconnect:
                CommandSheet(title: "How to Reconnect", message: "Make sure it’s on and online, then run this there:",
                             command: "hermeshd status", details: model.unreachable.first { $0.machineID == m.machineID }?.error ?? "")
            case .update:
                CommandSheet(title: "Update Hermesh", message: "On \(m.machineName), run the install command again:", command: AddMachineSheet.install)
            }
        }
        .alert(
            confirmTitle(for: m),
            isPresented: Binding(get: { confirm != nil }, set: { if !$0 { confirm = nil } }),
            presenting: confirm
        ) { c in
            switch c {
            case .update(let running):
                if running > 0 {
                    Button("Update When Idle") { Task { await model.updateMachine(m, whenIdle: true) } }
                    Button("Interrupt and Update Now", role: .destructive) { Task { await model.updateMachine(m, whenIdle: false) } }
                    Button("Cancel", role: .cancel) {}
                } else {
                    Button("Cancel", role: .cancel) {}
                    Button("Update") { Task { await model.updateMachine(m, whenIdle: false) } }
                }
            case .remove:
                Button("Cancel", role: .cancel) {}
                if hasHer(m) && herReachable(m) {
                    Button("Remove, Keep Her’s Data", role: .destructive) { remove(m, eraseHer: false) }
                    Button("Remove and Erase Her’s Data", role: .destructive) { remove(m, eraseHer: true) }
                } else {
                    Button("Remove", role: .destructive) { remove(m, eraseHer: false) }
                }
            }
        } message: { c in
            switch c {
            case .update(let running):
                if running > 0 {
                    Text("“Update When Idle” waits for active tasks to finish before restarting. “Interrupt and Update Now” stops active turns (keeping session history) and updates immediately.")
                } else if !availVer.isEmpty {
                    Text("“\(m.machineName)” will update to Hermesh \(availVer) and restart briefly.")
                } else {
                    Text("“\(m.machineName)” will update to the latest release and restart briefly.")
                }
            case .remove:
                let base = device(m) != nil
                    ? String(localized: "This device will immediately lose approval rights and its own machine will be removed. Machines and agents it previously approved will be re-signed by this iPhone so they keep working (requires Face ID).")
                    : String(localized: "This environment will disconnect immediately and running tasks will stop. You will need to pair it again to reconnect.")
                if !hasHer(m) {
                    Text(base)
                } else if herReachable(m) {
                    Text(base + "\n\n" + String(localized: "Kept, Her’s data stays on it. Erasing deletes her assistants, conversations, memory, routines, files, connectors and model logins there, and can’t be undone."))
                } else {
                    Text(base + "\n\n" + String(localized: "Her’s data stays on it: it’s offline, so it can’t be erased now."))
                }
            }
        }
    }

    private func confirmTitle(for m: Machine) -> String {
        switch confirm {
        case .update(let running):
            return running > 0
                ? String(localized: "\(running) tasks are running on “\(m.machineName)”")
                : String(localized: "Update Hermesh on “\(m.machineName)”?")
        case .remove:
            return device(m).map { String(localized: "Remove the trusted device “\($0.label)”?") }
                ?? String(localized: "Remove the environment “\(m.machineName)”?")
        case nil:
            return ""
        }
    }

    /// A row that opens one of its pages: a tile, its name and a value.
    private func entry(_ title: LocalizedStringKey, symbol: String, color: Color, route: Route, id: String, off: Bool, @ViewBuilder value: () -> some View) -> some View {
        NavigationLink(value: route) {
            LabeledContent {
                value().foregroundStyle(.secondary).monospacedDigit()
            } label: {
                Label { Text(title) } icon: { SettingsIcon(symbol: symbol, color: color) }
            }
        }
        .disabled(off)
        .accessibilityIdentifier(id)
    }

    /// Its icon, name, system, and a capsule: online and what runs there, paused, or offline since when.
    private func hero(_ m: Machine) -> some View {
        let running = Int(m.status.runningSessions)
        let st = model.environmentState(m)
        return VStack(spacing: 8) {
            EnvironmentBadge(machine: m, explicitState: st, size: .hero, tiled: true, showDot: false)
            HStack(spacing: 6) {
                Text(m.machineName).font(.title2.bold())
                if device(m) != nil { TrustedMark() }
            }
            Text(platformText(m.status.platform)).font(.subheadline).foregroundStyle(.secondary)
            HStack(spacing: 6) {
                EnvironmentStatusDot(state: st, dotSize: 6.5)
                if !m.online && model.machineUpdatePhase(m) != nil {
                    Text("Updating…")
                } else if !m.online {
                    Text("Offline · last online \(m.hasLastSeen ? agoText(m.lastSeen.date, now: model.now) : String(localized: "a long time ago"))")
                } else if m.status.paused {
                    Text("Paused")
                } else if running > 0 {
                    Text("Online · \(running) tasks running")
                } else {
                    Text("Online")
                }
            }
            .font(.footnote).foregroundStyle(.secondary)
            .padding(.horizontal, 12).padding(.vertical, 5)
            .background(Color(.secondarySystemGroupedBackground), in: .capsule)
            .accessibilityIdentifier("env-state")
        }
        .frame(maxWidth: .infinity).listRowBackground(Color.clear)
        .accessibilityElement(children: .combine)
    }

    /// The machine's Hermesh is older than this app's. A build of no release (0.0.0) is never older.
    private func isOlder(_ v: String) -> Bool {
        guard let mine = Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String,
              let a = versionParts(v), a.contains(where: { $0 != 0 }), let b = versionParts(mine) else { return false }
        return a.lexicographicallyPrecedes(b)
    }

    /// The trusted device this machine is, if it is one.
    private func device(_ m: Machine) -> Device? { model.devices.first { $0.machineID == m.machineID } }

    /// Her runs on it, or her data is still there.
    private func hasHer(_ m: Machine) -> Bool { m.her.enabled || herData(m) }

    /// Removes it; with eraseHer, Her's data there is erased first, with the same approval. A trusted device's
    /// machine goes with the device.
    private func remove(_ m: Machine, eraseHer: Bool) {
        Task {
            if let d = device(m) {
                await model.removeDevice(d, eraseHer: eraseHer)
            } else {
                await model.remove(m, eraseHer: eraseHer)
            }
        }
    }
}

/// An environment's name, as agents find its projects ("name/project").
struct EnvironmentNameView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let id: String
    @State private var name = ""

    private var normalizedName: String {
        name.components(separatedBy: .whitespacesAndNewlines).filter { !$0.isEmpty }.joined(separator: " ")
    }

    private var nameValid: Bool {
        let n = normalizedName
        return !n.isEmpty && !n.contains("/") && n.utf8.count <= 64
    }

    var body: some View {
        let m = model.machines.first { $0.machineID == id }
        List {
            Section {
                TextField("Name", text: $name).autocorrectionDisabled()
                    .submitLabel(.done).onSubmit(save)
                    .accessibilityIdentifier("env-name-field")
            } footer: {
                Text("Agents find projects as “name/project” and will see the new name. Names can’t contain /.")
            }
        }
        .navigationTitle("Name")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button("Save", systemImage: "checkmark", role: .confirm, action: save).disabled(!nameValid || normalizedName == m?.machineName)
            }
        }
        .onAppear { name = m?.machineName ?? "" }
    }

    private func save() {
        let n = normalizedName
        guard let m = model.machines.first(where: { $0.machineID == id }), nameValid, n != m.machineName else { return }
        Task {
            await model.rename(m, to: n)
            dismiss()
        }
    }
}

/// An environment's agent providers: each installed one opening its page, those being checked, Check
/// Again; the ones not installed, with one-tap Hermesh installation or how to install externally.
struct ProvidersView: View {
    @Environment(AppModel.self) private var model
    let id: String
    @State private var checking = false
    @State private var installTarget: String?
    @State private var cancelling = false
    @State private var startingHerAgent: String?
    @State private var prevHerActiveAgents: Set<String> = []

    var body: some View {
        let m = model.machines.first { $0.machineID == id }.map(model.providerMachine)
        let herReady = canAskHerToInstall(machine: m)
        let agents = sortedAgents(m?.status.agents ?? [])
        let capOf = { (name: String) in m?.status.providerMaintenance.first { $0.provider == name } }
        let latestOf = { (name: String) in m?.status.providerOperations.last { $0.request.provider == name } }
        let orderedMissing = agents.missing.sorted { (capOf($0)?.package.isEmpty == false ? 0 : 1) < (capOf($1)?.package.isEmpty == false ? 0 : 1) }
        let activeHerAgents = Set(codingAgentIDs.filter { model.linkedHerInstall(machineID: id, agent: $0)?.phase.isActive == true })
        List {
            Section {
                ForEach(agents.installed, id: \.name) { a in
                    let cap = capOf(a.name)
                    let latest = latestOf(a.name)
                    let active = providerOperationActive(latest?.phase ?? "")
                    let hasUpdate = !a.disabled && hasProviderUpdate(current: cap?.managedVersion, target: cap?.targetVersion)
                    NavigationLink(value: Route.machineAgent(id, a.name)) {
                        LabeledContent {
                            if a.disabled {
                                Text("Disabled").foregroundStyle(.secondary)
                            } else if active && m?.online == true {
                                HStack(spacing: 6) {
                                    ProgressView()
                                    Text(providerPhaseTitle(latest?.phase ?? ""))
                                }
                                .font(.subheadline)
                            } else {
                                Text(a.loggedIn ? String(localized: "Signed in") : String(localized: "Not signed in")).foregroundStyle(a.loggedIn ? Color.secondary : .orange)
                            }
                        } label: {
                            HStack(spacing: 12) {
                                AgentLogo(id: a.name, size: 30).grayscale(a.disabled ? 1 : 0).opacity(a.disabled ? 0.45 : 1)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(agentTitle(a.name)).foregroundStyle(a.disabled ? .secondary : .primary)
                                    let proxyBadge = providerProxyBadge(a)
                                    let proxySuffix = proxyBadge.isEmpty ? "" : " · \(proxyBadge)"
                                    if hasUpdate, let target = cap?.targetVersion {
                                        Text("\(a.version) · \(String(localized: "Update \(target) available"))\(proxySuffix)").font(.caption.monospaced()).foregroundStyle(.secondary)
                                    } else {
                                        Text("\(a.version)\(proxySuffix)").font(.caption.monospaced()).foregroundStyle(.secondary)
                                    }
                                }
                            }
                        }
                    }
                    .swipeActions(edge: .trailing, allowsFullSwipe: true) {
                        if let m, m.online {
                            Button(a.disabled ? String(localized: "Enable") : String(localized: "Disable")) {
                                Task { await model.setAgentEnabled(m, agent: a.name, enabled: a.disabled) }
                            }
                            .tint(a.disabled ? .green : .gray)
                        }
                    }
                    .accessibilityIdentifier("agent-\(a.name)")
                }
                ForEach(agents.troubled, id: \.name) { a in
                    let linked = model.linkedHerInstall(machineID: id, agent: a.name)
                    NavigationLink(value: Route.machineAgent(id, a.name)) {
                        LabeledContent {
                            if let linked, linked.phase == .attention {
                                Text("Confirm in Chat").foregroundStyle(.orange)
                            } else if let linked, linked.phase == .running {
                                HStack(spacing: 6) {
                                    ProgressView()
                                    Text("In Progress")
                                }
                                .font(.subheadline)
                            } else {
                                Text(a.problem == .appWithoutCli ? String(localized: "Needs CLI") : String(localized: "Cannot run")).foregroundStyle(.orange)
                            }
                        } label: {
                            HStack(spacing: 12) {
                                AgentLogo(id: a.name, size: 30)
                                Text(agentTitle(a.name))
                            }
                        }
                    }
                    .accessibilityIdentifier("agent-\(a.name)")
                }
                ForEach(agents.checking, id: \.name) { a in
                    HStack(spacing: 12) {
                        AgentLogo(id: a.name, size: 30)
                        Text(agentTitle(a.name))
                        Spacer()
                        ProgressView()
                    }
                }
                if agents.installed.isEmpty && agents.troubled.isEmpty && agents.checking.isEmpty {
                    Text("No agent provider found here.").foregroundStyle(.secondary)
                }
                Button {
                    checking = true
                    Task {
                        await model.recheck(machine: id)
                        checking = false
                    }
                } label: {
                    HStack {
                        Text("Check Again")
                        if checking { Spacer(); ProgressView() }
                    }
                }
                .disabled(checking || m?.online != true)
                .accessibilityIdentifier("check-again")
            } footer: {
                Text("Hermesh runs them on the command line as you do, never reading API keys or tokens.")
            }
            if !orderedMissing.isEmpty {
                Section {
                    ForEach(orderedMissing, id: \.self) { a in
                        let cap = capOf(a)
                        let canManage = cap?.package.isEmpty == false
                        let job = latestOf(a)
                        let active = providerOperationActive(job?.phase ?? "")
                        let failed = job?.phase == "failed" || job?.phase == "interrupted"
                        let url = installPage[a]
                        let linked = model.linkedHerInstall(machineID: id, agent: a)
                        let starting = startingHerAgent == a
                        let herActive = starting || linked?.phase.isActive == true
                        let canAskHerExternal = !canManage && url != nil && herReady
                        let bright = canManage || active || herActive || canAskHerExternal
                        LabeledContent {
                            if active {
                                HStack(spacing: 8) {
                                    if m?.online == true { ProgressView() }
                                    Text(m?.online == true ? providerPhaseTitle(job?.phase ?? "") : "Offline").font(.subheadline)
                                    if m?.online == true, let job, ["preflight", "waiting"].contains(job.phase) {
                                        Button("Cancel") {
                                            cancelling = true
                                            var op = Hermesh_Identity_V1_MaintainProvider()
                                            op.provider = a
                                            op.action = "cancel"
                                            op.requestID = job.request.requestID
                                            Task {
                                                defer { cancelling = false }
                                                await model.maintainProvider(machine: id, operation: op)
                                            }
                                        }
                                        .buttonStyle(.bordered)
                                        .disabled(cancelling)
                                    }
                                }
                            } else if starting {
                                HStack(spacing: 6) {
                                    ProgressView()
                                    Text("In Progress").font(.subheadline)
                                }
                            } else if let linked, linked.phase == .attention {
                                Button {
                                    model.open(.session(linked.sessionID))
                                } label: {
                                    Label("Confirm in Chat", systemImage: "arrow.up.right")
                                }
                                .buttonStyle(.borderedProminent)
                                .tint(.orange)
                                .accessibilityIdentifier("her-confirm-\(a)")
                            } else if let linked, linked.phase == .running {
                                HStack(spacing: 8) {
                                    ProgressView()
                                    Button("View Chat") {
                                        model.open(.session(linked.sessionID))
                                    }
                                    .buttonStyle(.bordered)
                                    .accessibilityIdentifier("her-chat-\(a)")
                                }
                            } else if canManage {
                                HStack(spacing: 6) {
                                    if let linked {
                                        Button("View Chat") {
                                            model.open(.session(linked.sessionID))
                                        }
                                        .buttonStyle(.bordered)
                                    }
                                    if failed, herReady, let m {
                                        Button("Ask Her to Fix") {
                                            startingHerAgent = a
                                            Task {
                                                defer { startingHerAgent = nil }
                                                _ = await model.startHerProviderInstall(
                                                    machine: m,
                                                    agent: a,
                                                    kind: .fixManaged,
                                                    docURL: url?.absoluteString,
                                                    packageSpec: cap.map { "\($0.package)@\($0.targetVersion)" },
                                                    failureDetail: job?.detail,
                                                    loginCmd: providerLoginCommands[a]
                                                )
                                            }
                                        }
                                        .buttonStyle(.bordered)
                                        .disabled(startingHerAgent != nil)
                                        .accessibilityIdentifier("her-fix-\(a)")
                                    }
                                    Button(failed ? String(localized: "Retry") : String(localized: "Install…")) { installTarget = a }
                                        .buttonStyle(.bordered)
                                        .disabled(m?.online != true)
                                        .accessibilityIdentifier("install-\(a)")
                                }
                            } else if canAskHerExternal, let m {
                                HStack(spacing: 6) {
                                    if let linked {
                                        Button("View Chat") {
                                            model.open(.session(linked.sessionID))
                                        }
                                        .buttonStyle(.bordered)
                                    } else if let url {
                                        Link(destination: url) {
                                            Image(systemName: "arrow.up.right.square")
                                        }
                                        .accessibilityLabel("How to Install")
                                    }
                                    Button {
                                        startingHerAgent = a
                                        Task {
                                            defer { startingHerAgent = nil }
                                            _ = await model.startHerProviderInstall(
                                                machine: m,
                                                agent: a,
                                                kind: .install,
                                                docURL: url?.absoluteString,
                                                loginCmd: providerLoginCommands[a]
                                            )
                                        }
                                    } label: {
                                        HStack(spacing: 5) {
                                            HerSmallCat(size: 14)
                                            Text("Ask Her to Install")
                                        }
                                    }
                                    .buttonStyle(.bordered)
                                    .disabled(startingHerAgent != nil)
                                    .accessibilityIdentifier("her-install-\(a)")
                                }
                            } else if let url {
                                Link("How to Install", destination: url).font(.subheadline)
                            }
                        } label: {
                            HStack(spacing: 12) {
                                AgentLogo(id: a, size: 30).grayscale(bright ? 0 : 1).opacity(bright ? 1 : 0.5)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(agentTitle(a))
                                    if active {
                                        Text(job?.detail.isEmpty == false ? job!.detail : String(localized: "Running installer")).font(.caption).foregroundStyle(.secondary)
                                    } else if starting {
                                        Text("Starting Her conversation…").font(.caption).foregroundStyle(.secondary)
                                    } else if let linked, linked.phase == .attention {
                                        Text("Waiting for your confirmation in chat").font(.caption).foregroundStyle(.orange)
                                    } else if let linked, linked.phase == .running {
                                        Text("Her is handling the installation…").font(.caption).foregroundStyle(.secondary)
                                    } else if failed, let detail = job?.detail, !detail.isEmpty {
                                        Text(detail).font(.caption).foregroundStyle(.orange)
                                    } else if let linked, linked.phase == .failed {
                                        Text("Her conversation ran into an issue").font(.caption).foregroundStyle(.orange)
                                    } else if let linked, linked.phase == .done {
                                        Text("Her conversation ended · CLI not detected yet").font(.caption).foregroundStyle(.secondary)
                                    } else if let cap, canManage {
                                        Text("npm · \(cap.package)@\(cap.targetVersion)").font(.caption.monospaced()).foregroundStyle(.secondary)
                                    } else if canAskHerExternal {
                                        Text("Her can install this from the official guide").font(.caption).foregroundStyle(.secondary)
                                    } else {
                                        Text("Not installed").font(.subheadline).foregroundStyle(.secondary)
                                    }
                                }
                            }
                        }
                    }
                } header: {
                    Text("Not Installed")
                } footer: {
                    if m?.status.providerMaintenance.contains(where: { $0.account == "root" }) == true,
                       m?.status.providerMaintenance.allSatisfy({ $0.package.isEmpty }) == true {
                        Text("Hermesh runs as root in this environment, so remote tool installation is off. Install one in a terminal or reinstall Hermesh for a non-root user (--user), then Check Again.")
                    }
                }
            }
            if let m, !m.status.providerOperations.isEmpty {
                Section {
                    NavigationLink {
                        ProviderHistoryView(machineID: id)
                    } label: {
                        Label("Installation and Update Activity", systemImage: "clock.arrow.circlepath")
                    }
                    .accessibilityIdentifier("provider-history")
                }
            }
        }
        .navigationTitle("Agent Providers")
        .navigationBarTitleDisplayMode(.inline)
        .onAppear { prevHerActiveAgents = activeHerAgents }
        .onChange(of: activeHerAgents) { _, next in
            let finished = prevHerActiveAgents.subtracting(next)
            prevHerActiveAgents = next
            if !finished.isEmpty && m?.online == true {
                Task { await model.recheck(machine: id) }
            }
        }
        .sheet(isPresented: Binding(get: { installTarget != nil }, set: { if !$0 { installTarget = nil } })) {
            if let target = installTarget {
                ProviderInstallSheet(machineID: id, provider: target)
            }
        }
    }
}

/// An environment's projects, for every agent provider there: each opening its page; swiped, removed.
struct ProjectsView: View {
    @Environment(AppModel.self) private var model
    let id: String
    @State private var removing: Project?

    var body: some View {
        let m = model.machines.first { $0.machineID == id }
        let projects = model.projects.filter { $0.machineID == id }.sorted { $0.projectID < $1.projectID }
        List {
            Section {
                ForEach(projects, id: \.projectID) { p in
                    NavigationLink(value: Route.project(id, p.projectID)) {
                        LabeledContent {
                            Text(workspaceText(p.workspace)).font(.subheadline)
                        } label: {
                            HStack(spacing: 12) {
                                SettingsIcon(symbol: "folder.fill", color: .teal)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(p.projectID)
                                    Text(p.path).font(.caption.monospaced()).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
                                }
                            }
                        }
                    }
                    .swipeActions { Button("Remove", role: .destructive) { removing = p } }
                    .accessibilityIdentifier("project-\(p.projectID)")
                }
                if projects.isEmpty { Text("No projects yet").foregroundStyle(.secondary) }
            } footer: {
                Text("Every signed-in agent provider here can work in these projects; to limit an agent, change its scope in Access.")
            }
            Section {
                Button("Add Project…") { model.sheet = .addProject(id) }
                    .disabled(m?.online != true)
                    .accessibilityIdentifier("add-project")
            }
        }
        .navigationTitle("Projects")
        .navigationBarTitleDisplayMode(.inline)
        .alert(
            removing.map { String(localized: "Remove project “\($0.projectID)”?") } ?? "",
            isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
            presenting: removing
        ) { p in
            Button("Cancel", role: .cancel) {}
            Button("Remove", role: .destructive) {
                Task { do { try await model.removeProject(machine: id, project: p.projectID) } catch { model.report(error) } }
            }
        } message: { _ in
            Text("The directory itself isn’t deleted; agents can no longer start sessions there.")
        }
    }
}

/// A project: its folder, how agents work in it, and removing it.
struct ProjectView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let machineID: String
    let projectID: String
    @State private var removing = false

    var body: some View {
        Group {
            if let p = model.projects.first(where: { $0.machineID == machineID && $0.projectID == projectID }) {
                content(p)
            } else {
                ContentUnavailableView("This project is gone", systemImage: "folder")
            }
        }
        .navigationTitle(projectID)
        .navigationBarTitleDisplayMode(.inline)
    }

    private func content(_ p: Project) -> some View {
        let online = model.machines.first { $0.machineID == machineID }?.online == true
        return List {
            Section {
                LabeledContent("Path") { Text(p.path).font(.subheadline.monospaced()).lineLimit(2).truncationMode(.middle) }
            }
            Section("How Agents Work") {
                choice(p, .worktree, "Separate Worktree: Each Session on Its Own Branch").disabled(!online)
                choice(p, .inPlace, "In Place: Change This Folder Directly").disabled(!online)
            }
            Section {
                Button("Remove Project…", role: .destructive) { removing = true }
                    .accessibilityIdentifier("project-remove")
                    .confirmationDialog("Remove project “\(p.projectID)”?", isPresented: $removing, titleVisibility: .visible) {
                        Button("Remove", role: .destructive) {
                            Task {
                                do {
                                    try await model.removeProject(machine: machineID, project: p.projectID)
                                    dismiss()
                                } catch { model.report(error) }
                            }
                        }
                    }
            } footer: {
                Text("The directory itself isn’t deleted; agents can no longer start sessions there.")
            }
        }
    }

    private func choice(_ p: Project, _ w: Hermesh_Identity_V1_Workspace, _ title: LocalizedStringKey) -> some View {
        let on = (p.workspace == .inPlace) == (w == .inPlace)
        return Button {
            guard !on else { return }
            Task { do { try await model.saveProject(p, workspace: w) } catch { model.report(error) } }
        } label: {
            HStack {
                Text(title).foregroundStyle(.primary)
                Spacer()
                if on { Image(systemName: "checkmark").foregroundStyle(.tint) }
            }
        }
        .accessibilityIdentifier(w == .inPlace ? "workspace-in-place" : "workspace-worktree")
    }
}

/// An environment's Her: running her there with Face ID, opening her chat, and erasing her kept data when off.
struct EnvironmentHerView: View {
    @Environment(AppModel.self) private var model
    let id: String
    @State private var pending: Bool?
    @State private var turningOff = false
    @State private var erasing = false

    var body: some View {
        let m = model.machines.first { $0.machineID == id }
        List {
            if let m {
                let on = pending ?? m.her.enabled
                let beforeHer = m.hasStatus && !m.status.hasHer
                let unsupported = beforeHer ? "" : (m.hasStatus ? m.status.her.unsupported : m.her.unsupported)
                let windows = unsupported == "windows"
                let cantTurnOn = beforeHer || windows || !unsupported.isEmpty
                Section {
                    Toggle("Run Her in This Environment", isOn: Binding(
                        get: { on },
                        set: { next in
                            if next {
                                turnOn(m)
                            } else {
                                turningOff = true
                            }
                        }
                    ))
                    .disabled(pending != nil || (!on && cantTurnOn) || !herReachable(m))
                    .accessibilityIdentifier("env-her-toggle")
                } footer: {
                    if beforeHer {
                        Text("Hermesh on this computer is older. Update it there to run Her")
                    } else if windows {
                        Text("Update Hermesh on this PC to run Her")
                    } else if !unsupported.isEmpty {
                        Text("Can’t run Her: \(unsupported)")
                    } else if m.her.enabled {
                        Text("Her’s assistants, conversations and settings are kept in this environment. Turning Her off asks whether to keep them for next time or erase them. Turning Her on or off requires Face ID.")
                    } else {
                        Text("Her’s assistants, conversations and settings will be kept in this environment. Her can use all your computers: start coding agents in any project, read their sessions and answer them. This doesn’t expire. Turn Her off to end it. Turning Her on requires Face ID.")
                    }
                }
                if m.her.enabled {
                    Section {
                        Button {
                            model.her.machine = m.machineID
                            model.open(.her)
                        } label: {
                            Label("Go to Her Chat", systemImage: "bubble.left.and.text.bubble.right")
                        }
                        .accessibilityIdentifier("env-her-chat")
                    }
                }
                if !on && !m.her.enabled && herData(m) && herReachable(m) {
                    Section {
                        Button("Erase Her’s Data…", role: .destructive) { erasing = true }
                            .accessibilityIdentifier("machine-erase-her")
                    } footer: {
                        Text("Her is off. Her’s data is still on this machine; turned on again, she carries on.")
                    }
                }
            }
        }
        .navigationTitle("Her")
        .navigationBarTitleDisplayMode(.inline)
        .alert("Turn off Her on “\(m?.machineName ?? "")”?", isPresented: $turningOff) {
            Button("Cancel", role: .cancel) {}
            Button("Turn Off, Keep Her Data") { if let m { turnOff(m, erase: false) } }
            Button("Turn Off and Erase Her Data", role: .destructive) { if let m { turnOff(m, erase: true) } }
        } message: {
            Text("Her stops there and can no longer use your computers. Kept, her data stays, and she carries on when you turn her on again. Erasing deletes her assistants, conversations, memory, routines, files, connectors and model logins on \(m?.machineName ?? ""), and can’t be undone.")
        }
        .alert("Erase Her’s data on “\(m?.machineName ?? "")”?", isPresented: $erasing) {
            Button("Cancel", role: .cancel) {}
            Button("Erase", role: .destructive) {
                guard let m else { return }
                Task { if await model.eraseHer(m) { model.show(String(localized: "Her’s data on \(m.machineName) is erased")) } }
            }
        } message: {
            Text("Her’s assistants, conversations, memory, routines, files, connectors and model logins on \(m?.machineName ?? "") are deleted. This can’t be undone.")
        }
    }

    private func turnOn(_ m: Machine) {
        pending = true
        Task {
            _ = await model.setHer(m, enabled: true)
            pending = nil
        }
    }

    private func turnOff(_ m: Machine, erase: Bool) {
        pending = false
        Task {
            if await model.setHer(m, enabled: false, erase: erase) {
                model.show(erase ? String(localized: "Her is off on \(m.machineName), and her data is erased") : String(localized: "Her is off on \(m.machineName)"))
            }
            pending = nil
        }
    }
}

/// An environment's Remote Desktop: whether trusted devices may see and operate its screen, permission status, and connecting.
struct EnvironmentScreenView: View {
    @Environment(AppModel.self) private var model
    let id: String

    var body: some View {
        let m = model.machines.first { $0.machineID == id }
        List {
            if let m {
                let s = m.status.screen
                let enabled = !s.off
                if !s.viewer.isEmpty {
                    Section {
                        Label("\(s.viewer) is controlling this screen", systemImage: "display")
                    }
                }
                Section {
                    Toggle("Allow Remote Desktop", isOn: Binding(
                        get: { enabled },
                        set: { next in Task { await model.setScreenPolicy(m.machineID, enabled: next) } }
                    ))
                    .disabled(!m.online)
                    .accessibilityIdentifier("env-screen-allow")
                } footer: {
                    Text("Let your trusted devices see and operate this environment’s screen over an end-to-end encrypted connection.")
                }
                if enabled {
                    Section {
                        Button {
                            model.openRemoteDesktop(m)
                        } label: {
                            Label("Open Remote Desktop", systemImage: "display")
                        }
                        .disabled(!m.online)
                        .accessibilityIdentifier("env-screen-open")
                    } footer: {
                        if s.error == "screen_recording" {
                            Text("Grant Screen Recording on “\(m.machineName)” to view and control its screen.")
                        } else if s.error == "consent" {
                            Text("“\(m.machineName)” is waiting for desktop permission at its screen (or run “hermeshd screen allow”).")
                        }
                    }
                }
            }
        }
        .navigationTitle("Remote Desktop")
        .navigationBarTitleDisplayMode(.inline)
    }
}

/// Why a worktree stays.
func blockText(_ w: Hermesh_Machine_V1_Workspace) -> String {
    switch w.block {
    case .busy: String(localized: "Task in progress")
    case .changes: w.blockPath.isEmpty ? String(localized: "Uncommitted changes") : String(localized: "Uncommitted changes · \(w.blockPath)")
    case .localFiles: String(localized: "Local files · \(w.blockPath)")
    default: String(localized: "Can’t confirm this is the task’s worktree")
    }
}

/// An environment's storage: minimalist summary card + native auto-release toggle + flat sortable/filterable
/// worktrees list, backed by cache-first stale-while-revalidate loading and explicit manual refresh.
struct StorageView: View {
    @Environment(AppModel.self) private var model
    let id: String
    @State private var res: Hermesh_Machine_V1_ListWorkspacesResponse?
    @State private var failed: Error?
    @State private var refreshing = false
    @State private var filter: StorageFilter = .all
    @State private var projectFilter: String = "all"
    @State private var askingClean = false
    @State private var forceRow: Hermesh_Machine_V1_Workspace?

    private enum StorageFilter: Hashable {
        case all, safe, review
    }

    private var shown: Hermesh_Machine_V1_ListWorkspacesResponse? {
        res ?? model.workspaceSnapshots[id]
    }

    var body: some View {
        let m = model.machines.first { $0.machineID == id }
        List {
            if let m, machineAnswers(m, "ListWorkspaces") == false || (failed as? APIError)?.code == "unimplemented" {
                NeedsUpdateView(machineName: m.machineName)
            } else if let current = shown {
                content(current, name: m?.machineName ?? "")
            } else if let failed {
                Text((failed as? APIError)?.message ?? failed.localizedDescription).foregroundStyle(.secondary)
            } else {
                PageLoader(text: "Measuring…")
            }
        }
        .navigationTitle("Storage")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if let m, m.online, machineAnswers(m, "ListWorkspaces") != false {
                ToolbarItem(placement: .topBarTrailing) {
                    if refreshing {
                        ProgressView().controlSize(.small)
                    } else {
                        Button("Measure Again", systemImage: "arrow.clockwise") {
                            Task { await load(fresh: true) }
                        }
                        .accessibilityIdentifier("storage-refresh")
                    }
                }
            }
        }
        .task { await initialLoad() }
        .refreshable { await load(fresh: true) }
        .alert(
            forceRow.map { String(localized: "Force release “\($0.title.isEmpty ? $0.sessionID : $0.title)”?") } ?? "",
            isPresented: Binding(get: { forceRow != nil }, set: { if !$0 { forceRow = nil } }),
            presenting: forceRow
        ) { w in
            Button("Cancel", role: .cancel) {}
            Button(String(localized: "Force Release (\(byteText(w.sizeBytes)))"), role: .destructive) {
                forceRow = nil
                Task {
                    await model.releaseWorkspaces(id, [w], force: true)
                    await load(fresh: false)
                }
            }
        } message: { _ in
            Text("Uncommitted changes or local ignored files inside this worktree can’t be recovered. Conversation and Git branch stay.")
        }
    }

    private var wsAll: [Hermesh_Machine_V1_Workspace] { shown?.workspaces ?? [] }
    private var safeList: [Hermesh_Machine_V1_Workspace] { wsAll.filter { $0.block == .unspecified } }
    private var reviewList: [Hermesh_Machine_V1_Workspace] { wsAll.filter { $0.block == .changes || $0.block == .localFiles } }
    private var idleAll: [Hermesh_Machine_V1_Workspace] { wsAll.filter { $0.block == .unspecified || $0.block == .changes || $0.block == .localFiles } }

    private func sumBytes(_ list: [Hermesh_Machine_V1_Workspace]) -> UInt64 {
        list.reduce(0) { $0 + $1.sizeBytes }
    }

    private func initialLoad() async {
        if shown == nil {
            await load(fresh: false)
        }
        guard let snap = shown else { return }
        let age = snap.hasScannedAt ? Date().timeIntervalSince(snap.scannedAt.date) : .infinity
        if age > 60 {
            await load(fresh: true)
        }
    }

    private func load(fresh: Bool) async {
        let hadShown = shown != nil
        if hadShown && fresh { refreshing = true }
        defer { refreshing = false }
        do {
            res = try await model.workspaces(id, cached: !fresh)
            failed = nil
        } catch {
            if !(error is CancellationError) {
                failed = error
            }
        }
    }

    @ViewBuilder private func content(_ res: Hermesh_Machine_V1_ListWorkspacesResponse, name: String) -> some View {
        let ws = res.workspaces
        let projects = Array(Set(ws.map(\.projectID))).sorted { a, b in size(ws, a) > size(ws, b) }
        let wtTotal = sumBytes(ws)
        let dataBytes = res.hasData ? res.data.totalBytes : 0
        let reclaimDataBytes = res.hasData ? res.data.reclaimableBytes : 0
        let canCompactData = reclaimDataBytes >= 4 * 1024 * 1024
        let total = wtTotal + dataBytes
        let activeProject = projectFilter != "all" && !projects.contains(projectFilter) ? "all" : projectFilter
        let rows = ws.filter { w in
            if activeProject != "all", w.projectID != activeProject { return false }
            switch filter {
            case .all: return true
            case .safe: return w.block == .unspecified
            case .review: return w.block == .changes || w.block == .localFiles
            }
        }

        Section {
            HStack(alignment: .center, spacing: 12) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(byteText(total)).font(.title2.weight(.semibold)).monospacedDigit()
                    if res.diskFreeBytes > 0 {
                        Text("\(ws.count) task worktrees · \(byteText(res.diskFreeBytes)) available")
                            .font(.subheadline).foregroundStyle(.secondary).monospacedDigit()
                    } else {
                        Text("\(ws.count) worktrees").font(.subheadline).foregroundStyle(.secondary).monospacedDigit()
                    }
                }
                Spacer(minLength: 8)
                Button("Clean Up…") { askingClean = true }
                    .buttonStyle(.bordered)
                    .disabled(idleAll.isEmpty && !canCompactData)
                    .accessibilityIdentifier("storage-free")
                    .confirmationDialog(String(localized: "Clean Up Idle Worktrees"), isPresented: $askingClean, titleVisibility: .visible) {
                        if !safeList.isEmpty {
                            Button(String(localized: "Release Unmodified (\(byteText(sumBytes(safeList) + (canCompactData ? reclaimDataBytes : 0))))")) {
                                Task {
                                    await model.releaseWorkspaces(id, safeList, force: false, compactData: canCompactData)
                                    await load(fresh: canCompactData)
                                }
                            }
                        }
                        if canCompactData {
                            Button(String(localized: "Compact Database & Caches (\(byteText(reclaimDataBytes)))")) {
                                Task {
                                    await model.releaseWorkspaces(id, [], force: false, compactData: true)
                                    await load(fresh: true)
                                }
                            }
                        }
                        if !reviewList.isEmpty {
                            Button(String(localized: "Force Release All Idle (\(byteText(sumBytes(idleAll) + (canCompactData ? reclaimDataBytes : 0))))"), role: .destructive) {
                                Task {
                                    await model.releaseWorkspaces(id, idleAll, force: true, compactData: canCompactData)
                                    await load(fresh: canCompactData)
                                }
                            }
                        }
                    } message: {
                        if !safeList.isEmpty && !reviewList.isEmpty {
                            Text(String(localized: "Unmodified worktrees restore from their branches on the next message. Force-releasing all idle worktrees also removes \(reviewList.count) with local files or uncommitted changes that can’t be recovered."))
                        } else if !reviewList.isEmpty {
                            Text(String(localized: "Force-releases \(reviewList.count) worktrees (\(byteText(sumBytes(reviewList)))). Ignored local files or uncommitted changes inside them can’t be recovered; conversations and Git branches stay."))
                        } else if !safeList.isEmpty {
                            Text(String(localized: "\(byteText(sumBytes(safeList) + (canCompactData ? reclaimDataBytes : 0))) will be freed. Conversations and Git branches stay; restored on the next message."))
                        } else {
                            Text(String(localized: "Frees \(byteText(reclaimDataBytes)) of reclaimable database pages, orphan attachments and migration backups. All conversations and Git branches stay."))
                        }
                    }
            }
            .padding(.vertical, 4)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("storage-summary")

            if res.hasData, dataBytes > 0 {
                LabeledContent {
                    if canCompactData {
                        Button(String(localized: "Compact (\(byteText(reclaimDataBytes)))")) {
                            Task {
                                await model.releaseWorkspaces(id, [], force: false, compactData: true)
                                await load(fresh: true)
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.small)
                    } else {
                        Text(byteText(dataBytes)).foregroundStyle(.secondary).monospacedDigit()
                    }
                } label: {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("Database & Caches")
                        Text("\(byteText(dataBytes)) · databases \(byteText(res.data.databaseBytes)), attachments & logs \(byteText(res.data.blobsBytes + res.data.backupsAndLogsBytes))")
                            .font(.subheadline).foregroundStyle(.secondary)
                        if res.data.separateDisk, res.data.diskFreeBytes > 0 {
                            Text("Data disk \(byteText(res.data.diskFreeBytes)) available (\(res.data.dataDir))")
                                .font(.caption)
                                .foregroundStyle(res.data.diskFreeBytes < 5 * 1024 * 1024 * 1024 ? .orange : .secondary)
                        }
                    }
                }
            }

            Toggle(isOn: Binding(
                get: { res.autoRelease },
                set: { on in
                    Task {
                        await model.setWorkspacePolicy(id, autoRelease: on)
                        await load(fresh: false)
                    }
                }
            )) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Release Idle Worktrees Automatically")
                    Text("Automatically clean up worktrees idle for 7 days with no local changes")
                        .font(.subheadline).foregroundStyle(.secondary)
                }
            }
            .accessibilityIdentifier("storage-auto")
        }

        Section {
            if !ws.isEmpty && (!reviewList.isEmpty || projects.count > 1) {
                HStack(spacing: 8) {
                    Picker("Filter", selection: $filter) {
                        Text("All (\(ws.count))").tag(StorageFilter.all)
                        Text("Clean (\(safeList.count))").tag(StorageFilter.safe)
                        if !reviewList.isEmpty {
                            Text("Local Changes (\(reviewList.count))").tag(StorageFilter.review)
                        }
                    }
                    .pickerStyle(.segmented)
                    if projects.count > 1 {
                        Menu {
                            Button("All Projects") { projectFilter = "all" }
                            ForEach(projects, id: \.self) { p in
                                Button(p) { projectFilter = p }
                            }
                        } label: {
                            Image(systemName: "folder")
                        }
                    }
                }
            }

            ForEach(rows, id: \.sessionID) { w in
                LabeledContent {
                    Text(w.sizeError.isEmpty ? byteText(w.sizeBytes) : "—").monospacedDigit()
                } label: {
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text(w.title.isEmpty ? w.sessionID : w.title)
                                .foregroundStyle(w.block == .busy ? .secondary : .primary)
                                .lineLimit(1)
                            if projects.count > 1 {
                                Text(w.projectID)
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(.secondary)
                                    .padding(.horizontal, 5)
                                    .padding(.vertical, 1)
                                    .background(.quaternary, in: RoundedRectangle(cornerRadius: 4))
                            }
                        }
                        if w.block == .unspecified {
                            Text(w.hasLastActive ? agoText(w.lastActive.date, now: model.now) : "")
                                .font(.subheadline).foregroundStyle(.secondary)
                        } else if w.block == .busy {
                            Text(blockText(w)).font(.subheadline).foregroundStyle(.secondary)
                        } else {
                            Text(blockText(w)).font(.subheadline).foregroundStyle(.orange)
                        }
                    }
                }
                .swipeActions {
                    if w.block == .unspecified {
                        Button("Release") {
                            Task {
                                await model.releaseWorkspaces(id, [w], force: false)
                                await load(fresh: false)
                            }
                        }.tint(.red)
                    } else if w.block == .changes || w.block == .localFiles {
                        Button("Force Release…") {
                            forceRow = w
                        }.tint(.red)
                    }
                }
                .accessibilityIdentifier("worktree-\(w.title)")
            }

            if rows.isEmpty {
                Text(ws.isEmpty ? "No task worktrees take up space here." : "No worktrees match this filter.")
                    .foregroundStyle(.secondary)
            }
        } footer: {
            Text("Releasing deletes the worktrees on “\(name)” only. Branches stay, and a task’s next message restores its worktree.")
        }
    }

    private func size(_ ws: [Hermesh_Machine_V1_Workspace], _ p: String) -> UInt64 {
        ws.filter { $0.projectID == p }.reduce(0) { $0 + $1.sizeBytes }
    }
}

/// Kept for deep-link compatibility with Route.storageProject.
struct StorageProjectView: View {
    @Environment(AppModel.self) private var model
    let machineID: String
    let projectID: String
    @State private var ws: [Hermesh_Machine_V1_Workspace] = []

    var body: some View {
        List {
            Section {
                ForEach(ws, id: \.sessionID) { w in
                    LabeledContent {
                        Text(byteText(w.sizeBytes)).monospacedDigit()
                    } label: {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(w.title.isEmpty ? w.sessionID : w.title).foregroundStyle(w.block == .unspecified ? .primary : .secondary)
                            if w.block == .unspecified {
                                Text(w.hasLastActive ? agoText(w.lastActive.date, now: model.now) : "").font(.subheadline).foregroundStyle(.secondary)
                            } else {
                                Text(blockText(w)).font(.subheadline).foregroundStyle(.orange)
                            }
                        }
                    }
                    .swipeActions {
                        if w.block == .unspecified {
                            Button("Release") { Task { await model.releaseWorkspaces(machineID, [w]); await load() } }.tint(.red)
                        } else if w.block == .changes || w.block == .localFiles {
                            Button("Force Release") { Task { await model.releaseWorkspaces(machineID, [w], force: true); await load() } }.tint(.red)
                        }
                    }
                    .accessibilityIdentifier("worktree-\(w.title)")
                }
                if ws.isEmpty { Text("All released.").foregroundStyle(.secondary) }
            } footer: {
                Text("Swipe left on an idle worktree to release it.")
            }
        }
        .navigationTitle(projectID)
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
    }

    private func load() async {
        ws = ((try? await model.workspaces(machineID, cached: true))?.workspaces ?? []).filter { $0.projectID == projectID }
    }
}
