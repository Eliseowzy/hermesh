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

/// What can be done with a computer, wherever one shows: Remote Desktop, a new session on it, its settings. Remote
/// Desktop stays, greyed, while the computer is offline: its status is not known then, nor whether it has a desktop.
struct MachineMenuItems: View {
    @Environment(AppModel.self) private var model
    let machine: Machine
    /// Off in the list of environments, where a tap opens them.
    var settings = true

    var body: some View {
        if machine.canShowRemoteDesktopInMenu {
            Button("Remote Desktop", systemImage: "display") { model.openRemoteDesktop(machine) }
                .accessibilityIdentifier("machine-remote-desktop")
        } else if !machine.local, !machine.online {
            Button {} label: {
                Text("Remote Desktop")
                Text("Offline")
                Image(systemName: "display")
            }
            .disabled(true)
            .accessibilityIdentifier("machine-remote-desktop")
        }
        Button("New Session on \(machine.machineName)", systemImage: "square.and.pencil") {
            model.open(.newSession(SectionNewTarget(machineID: machine.machineID)))
        }
        .accessibilityIdentifier("machine-new-session")
        if settings {
            Button("Environment Settings", systemImage: "gearshape") {
                model.drawerOpen = false
                model.path.append(.machine(machine.machineID))
            }
            .accessibilityIdentifier("machine-settings")
        }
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
                .contextMenu { MachineMenuItems(machine: m, settings: false) }
                .accessibilityIdentifier("machine-\(m.machineName)")
        }
        if model.machines.isEmpty {
            if model.hasWorld { Text("No environments yet.").foregroundStyle(.secondary) } else { PageLoader(text: "Reading your environments…") }
        }
    }
}

/// An environment: its icon, name and state; paused, a banner to resume; its name, agent providers,
/// projects, Her and storage, each a page; its system and Hermesh; removing it.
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
                entry("Agent Providers", symbol: "terminal", route: .providers(m.machineID), id: "env-providers", off: !m.online && model.providerMachine(m).status.providerMaintenance.isEmpty) {
                    if m.online {
                        Text("\(ready) available")
                            + (unsigned > 0 ? Text(" · \(unsigned)").foregroundStyle(.orange) : Text(verbatim: ""))
                            + (disabledCount > 0 ? Text(" · \(disabledCount) disabled") : Text(verbatim: ""))
                    } else {
                        Text(verbatim: "—")
                    }
                }
                entry("Projects", symbol: "folder", route: .projects(m.machineID), id: "env-projects", off: !m.online) {
                    Text(m.online ? "\(projects)" : "—")
                }
                entry("Her", icon: Image(uiImage: herCatUIImage), route: .environmentHer(m.machineID), id: "env-her", off: false) {
                    Text(m.her.enabled ? "On" : "Off")
                }
            }
            if m.hasRemoteDesktop {
                Section {
                    entry("Remote Desktop", symbol: "display", route: .remoteDesktop(m.machineID), id: "env-screen", off: !m.online) {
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
            }
            Section {
                NavigationLink(value: Route.environmentName(m.machineID)) {
                    LabeledContent("Name", value: m.machineName)
                }
                .disabled(!m.online)
                .accessibilityIdentifier("env-name")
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
                entry("Storage", route: .storage(m.machineID), id: "env-storage", off: !m.online) {
                    let snap = model.workspaceSnapshots[m.machineID] ?? storage
                    let cleanup = model.activeStorageCleanup(for: m.machineID)
                    let totalBytes = snap.map { $0.workspaces.reduce(0) { $0 + $1.sizeBytes } + ($0.hasData ? $0.data.totalBytes : 0) }
                    if !m.online {
                        Text(verbatim: "—")
                    } else if answers == false {
                        Text("Needs Update")
                    } else if storageCleanupIsActive(cleanup) {
                        HStack(spacing: 6) {
                            ProgressView().controlSize(.small)
                            if let totalBytes {
                                Text("Cleaning · \(byteText(totalBytes))")
                            } else {
                                Text("Cleaning…")
                            }
                        }
                        .foregroundStyle(.tint)
                    } else if let totalBytes {
                        Text(byteText(totalBytes))
                    } else {
                        Text(verbatim: "")
                    }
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
                CommandSheet(title: "How to Reconnect", message: "If Remote Control is off on that computer, turn it on there in Settings › Remote Control. Otherwise, make sure it’s on and online, then run this there:",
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

    /// A row that opens one of its pages: its symbol (none among the computer's own facts), its name and a value.
    private func entry(_ title: LocalizedStringKey, symbol: String? = nil, route: Route, id: String, off: Bool, @ViewBuilder value: () -> some View) -> some View {
        entry(title, icon: symbol.map { Image(systemName: $0) }, route: route, id: id, off: off, value: value)
    }

    private func entry(_ title: LocalizedStringKey, icon: Image?, route: Route, id: String, off: Bool, @ViewBuilder value: () -> some View) -> some View {
        NavigationLink(value: route) {
            LabeledContent {
                value().foregroundStyle(.secondary).monospacedDigit()
            } label: {
                if let icon {
                    Label { Text(title) } icon: { icon.foregroundStyle(.primary).accessibilityHidden(true) }
                } else {
                    Text(title)
                }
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
                                        Text(verbatim: "\(a.version) · \(String(localized: "Update \(target) available"))\(proxySuffix)").font(.caption.monospaced()).foregroundStyle(.secondary)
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
                                                    packageSpec: cap.map(providerPackageSpec),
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
                                        Text(verbatim: "npm · \(providerPackageSpec(cap))").font(.caption.monospaced()).foregroundStyle(.secondary)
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
            if let net = model.machines.first(where: { $0.machineID == id }) {
                Section {
                    NavigationLink(value: Route.network(id)) {
                        LabeledContent("Network Proxy") {
                            Group {
                                if !net.online {
                                    Text(verbatim: "—")
                                } else if machineAnswers(net, "TestNetworkProxy") == false {
                                    Text("Needs Update")
                                } else {
                                    Text(networkSummaryText(net))
                                }
                            }
                            .foregroundStyle(.secondary)
                        }
                    }
                    .disabled(!net.online)
                    .accessibilityIdentifier("env-network")
                }
            }
        }
        .navigationTitle("Agent Providers")
        .navigationBarTitleDisplayMode(.inline)
        .task(id: model.releasesStamp(machine: id)) { await model.lookUpReleases(machine: id) }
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
                            Text(p.isGroup ? String(localized: "\(p.members.count) repositories") : workspaceText(p.workspace)).font(.subheadline)
                        } label: {
                            HStack(spacing: 12) {
                                SettingsIcon(symbol: p.isGroup ? "square.stack.3d.up" : "folder")
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(p.projectID)
                                    // A group: its root folder, else its members.
                                    Text(verbatim: p.isGroup && p.path.isEmpty ? SigningPreview.list(p.members.map(\.projectID)) : p.path)
                                        .font(.caption.monospaced()).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
                                }
                            }
                        }
                    }
                    .swipeActions {
                        Button("Remove", role: .destructive) {
                            // A project still in a group is taken out of the group first (§3.6).
                            if let g = groupsWith(model.projects, machineID: id, projectID: p.projectID).first {
                                model.show(String(localized: "“\(p.projectID)” is in project group “\(g.projectID)”: take it out of the group first."))
                            } else {
                                removing = p
                            }
                        }
                    }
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
                if m?.can(.groups) == true {
                    Button("New Project Group…") { model.sheet = .addGroup(id) }
                        .disabled(m?.online != true)
                        .accessibilityIdentifier("add-group")
                }
            }
        }
        .navigationTitle("Projects")
        .navigationBarTitleDisplayMode(.inline)
        .alert(
            removing.map { $0.isGroup ? String(localized: "Remove project group “\($0.projectID)”?") : String(localized: "Remove project “\($0.projectID)”?") } ?? "",
            isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
            presenting: removing
        ) { p in
            Button("Cancel", role: .cancel) {}
            Button("Remove", role: .destructive) {
                Task { do { try await model.removeProject(machine: id, project: p.projectID) } catch { model.report(error) } }
            }
        } message: { p in
            if p.isGroup {
                Text("Its repositories stay projects of this environment, and the sessions it already has are kept.")
            } else {
                Text("The directory itself isn’t deleted; agents can no longer start sessions there.")
            }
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
                if p.isGroup { ProjectGroupContent(group: p) } else { content(p) }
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
                // An in-place project of a plain folder can become a project group of the repositories in it (§4.7).
                if p.workspace == .inPlace && !p.repo && model.machines.first(where: { $0.machineID == machineID })?.can(.inPlace) == true {
                    Button("Make It a Project Group…") { model.sheet = .addGroup(machineID, root: p.path, keeping: p.projectID) }
                        .disabled(!online)
                        .accessibilityIdentifier("project-make-group")
                }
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
                if on { Image(systemName: "checkmark").foregroundStyle(Color.accentColor) }
            }
        }
        .tint(.primary)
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
    @AppStorage(ScreenSession.slowNetworks) private var slowNetworks = false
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
                    if m.status.platform.hasPrefix("darwin/") { // only a Mac can send it so far
                        Section {
                            Toggle("Optimize for Slow Networks", isOn: $slowNetworks)
                                .accessibilityIdentifier("env-screen-slow-networks")
                        } footer: {
                            Text("Shows the part you are looking at first and sharpens it as the network allows. While on Wi-Fi, also uses mobile data when Wi-Fi is slow or lost. Applies to this device, from the next connection.")
                        }
                    }
                }
            }
        }
        .navigationTitle("Remote Desktop")
        .navigationBarTitleDisplayMode(.inline)
    }
}

/// Whether a background storage cleanup job is currently running on the machine.
func storageCleanupIsActive(_ st: Hermesh_Machine_V1_StorageCleanupStatus?) -> Bool {
    guard let st else { return false }
    switch st.phase {
    case .releasingWorktrees, .compactingData, .purgingDisk:
        return true
    default:
        return false
    }
}

/// Concise single-line row subtitle for why a worktree stays.
func blockText(_ w: Hermesh_Machine_V1_Workspace) -> String {
    switch w.block {
    case .busy:
        String(localized: "Task in progress")
    case .changes:
        w.blockPath.isEmpty ? String(localized: "Uncommitted changes") : String(localized: "Uncommitted changes · \(w.blockPath)")
    case .localFiles:
        w.blockPath.isEmpty ? String(localized: "Local files") : String(localized: "Local files · \(w.blockPath)")
    default:
        String(localized: "Unverified directory")
    }
}

/// Full detail-sheet explanation for a worktree's current state.
private func detailBlockExplanation(_ w: Hermesh_Machine_V1_Workspace) -> String {
    switch w.block {
    case .unspecified:
        String(localized: "No uncommitted changes or local ignored files. Releasing frees disk space while keeping the conversation and Git branch intact.")
    case .busy:
        String(localized: "This task is currently running. Wait for it to finish before releasing its worktree.")
    case .changes:
        w.blockPath.isEmpty
            ? String(localized: "Contains uncommitted changes. Open the session to commit them first, or force-release if they are no longer needed.")
            : String(localized: "Contains uncommitted changes (\(w.blockPath)). Open the session to commit them first, or force-release if they are no longer needed.")
    case .localFiles:
        w.blockPath.isEmpty
            ? String(localized: "Contains untracked local configuration files skipped by automatic cleanup.")
            : String(localized: "Contains local ignored files (\(w.blockPath)) skipped by automatic cleanup.")
    default:
        String(localized: "Residual folder inside the managed worktrees directory without a valid Git worktree link. You can delete it permanently to reclaim space.")
    }
}

/// An environment's storage: iOS Storage breakdown bar, decoupled machine-hosted async cleanup actions with
/// live progress, single-line auto-release toggle, and non-collapsing tappable/selectable worktrees list.
struct StorageView: View {
    @Environment(AppModel.self) private var model
    let id: String
    @State private var res: Hermesh_Machine_V1_ListWorkspacesResponse?
    @State private var failed: Error?
    @State private var refreshing = false
    @State private var filter: StorageFilter = .all
    @State private var projectFilter: String = "all"
    @State private var askingCleanWorktrees = false
    @State private var askingCleanData = false
    @State private var askingBatchConfirm = false
    @State private var isSelecting = false
    @State private var selectedIDs: Set<String> = []
    @State private var detailRow: Hermesh_Machine_V1_Workspace?
    @State private var forceRow: Hermesh_Machine_V1_Workspace?

    private enum StorageFilter: Hashable {
        case all, safe, review
    }

    private var shown: Hermesh_Machine_V1_ListWorkspacesResponse? {
        model.workspaceSnapshots[id] ?? res
    }

    private var activeCleanup: Hermesh_Machine_V1_StorageCleanupStatus? {
        model.activeStorageCleanup(for: id)
    }

    private var isCleaning: Bool {
        storageCleanupIsActive(activeCleanup)
    }

    var body: some View {
        let m = model.machines.first { $0.machineID == id }
        let pollToken = isCleaning ? (activeCleanup?.jobID ?? "active") : ""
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
        .safeAreaInset(edge: .bottom) {
            if isSelecting {
                batchSelectionBar
            }
        }
        .task { await initialLoad() }
        .task(id: pollToken) {
            guard !pollToken.isEmpty else { return }
            while !Task.isCancelled && storageCleanupIsActive(model.activeStorageCleanup(for: id)) {
                try? await Task.sleep(for: .milliseconds(550))
                guard !Task.isCancelled else { break }
                await load(fresh: false)
            }
            if !Task.isCancelled {
                await load(fresh: false)
            }
        }
        .onChange(of: activeCleanup?.phase) { _, phase in
            if phase == .completed || phase == .canceled || phase == .failed {
                Task { await load(fresh: false) }
            }
        }
        .refreshable { await load(fresh: true) }
        .sheet(isPresented: Binding(get: { detailRow != nil }, set: { if !$0 { detailRow = nil } })) {
            if let w = detailRow {
                WorktreeDetailSheet(
                    machineID: id,
                    workspace: w,
                    canOpenSession: model.sessions.contains { $0.sessionID == w.sessionID },
                    onOpenSession: {
                        detailRow = nil
                        model.open(.session(w.sessionID))
                    },
                    onRelease: {
                        detailRow = nil
                        if w.block == .unspecified {
                            Task { await model.releaseWorkspaces(id, [w], force: false) }
                        } else {
                            forceRow = w
                        }
                    }
                )
            }
        }
        .alert(
            forceAlertTitle(for: forceRow),
            isPresented: Binding(get: { forceRow != nil }, set: { if !$0 { forceRow = nil } }),
            presenting: forceRow
        ) { w in
            Button("Cancel", role: .cancel) {}
            Button(
                w.block == .unverified
                    ? String(localized: "Delete Directory (\(byteText(w.sizeBytes)))")
                    : String(localized: "Force Release (\(byteText(w.sizeBytes)))"),
                role: .destructive
            ) {
                forceRow = nil
                let allowUnverified = w.block == .unverified
                Task {
                    await model.releaseWorkspaces(id, [w], force: true, allowUnverified: allowUnverified)
                }
            }
        } message: { w in
            if w.block == .unverified {
                Text("This folder inside the managed worktrees directory cannot be matched to a Git worktree and will be permanently deleted.")
            } else {
                Text("Uncommitted changes or local ignored files inside this worktree can’t be recovered. Conversation and Git branch stay.")
            }
        }
        .alert(
            String(localized: "Release \(selectedWorktrees.count) selected worktrees?"),
            isPresented: $askingBatchConfirm
        ) {
            Button("Cancel", role: .cancel) {}
            Button(String(localized: "Release (\(byteText(sumBytes(selectedWorktrees))))"), role: .destructive) {
                runBatchSelectionRelease()
            }
        } message: {
            Text("Selected worktrees include uncommitted changes, local files, or unverified folders that cannot be recovered. Conversations and Git branches stay.")
        }
    }

    private var wsAll: [Hermesh_Machine_V1_Workspace] { shown?.workspaces ?? [] }
    private var safeList: [Hermesh_Machine_V1_Workspace] { wsAll.filter { $0.block == .unspecified } }
    private var reviewList: [Hermesh_Machine_V1_Workspace] { wsAll.filter { $0.block == .changes || $0.block == .localFiles } }
    private var attentionList: [Hermesh_Machine_V1_Workspace] { wsAll.filter { $0.block == .changes || $0.block == .localFiles || $0.block == .unverified } }
    private var idleAll: [Hermesh_Machine_V1_Workspace] { wsAll.filter { $0.block == .unspecified || $0.block == .changes || $0.block == .localFiles } }
    private var selectableWorktrees: [Hermesh_Machine_V1_Workspace] { wsAll.filter { $0.block != .busy } }
    private var selectedWorktrees: [Hermesh_Machine_V1_Workspace] { wsAll.filter { selectedIDs.contains($0.sessionID) && $0.block != .busy } }

    private func forceAlertTitle(for w: Hermesh_Machine_V1_Workspace?) -> String {
        guard let w else { return "" }
        let title = w.title.isEmpty ? w.sessionID : w.title
        return w.block == .unverified
            ? String(localized: "Delete unverified folder “\(title)”?")
            : String(localized: "Force release “\(title)”?")
    }

    private func sumBytes(_ list: [Hermesh_Machine_V1_Workspace]) -> UInt64 {
        list.reduce(0) { $0 + $1.sizeBytes }
    }

    private func initialLoad() async {
        await load(fresh: false)
        guard let snap = shown else { return }
        let age = snap.hasScannedAt ? Date().timeIntervalSince(snap.scannedAt.date) : .infinity
        if age > 60 && !isCleaning {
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

    private func runBatchSelectionRelease() {
        let targets = selectedWorktrees
        guard !targets.isEmpty else { return }
        let needsForce = targets.contains { $0.block == .changes || $0.block == .localFiles || $0.block == .unverified }
        let needsUnverified = targets.contains { $0.block == .unverified }
        selectedIDs.removeAll()
        isSelecting = false
        Task {
            await model.releaseWorkspaces(
                id,
                targets,
                force: needsForce,
                allowUnverified: needsUnverified,
                asyncCleanup: targets.count > 3
            )
        }
    }

    private var batchSelectionBar: some View {
        let picked = selectedWorktrees
        let hasRisky = picked.contains { $0.block != .unspecified }
        return HStack(spacing: 12) {
            if picked.isEmpty {
                Text("Select worktrees to release")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            } else {
                Text("\(picked.count) selected · \(byteText(sumBytes(picked)))")
                    .font(.subheadline.weight(.medium))
                    .monospacedDigit()
                    .lineLimit(1)
            }
            Spacer(minLength: 8)
            Button(String(localized: "Release Selected"), role: .destructive) {
                if hasRisky {
                    askingBatchConfirm = true
                } else {
                    runBatchSelectionRelease()
                }
            }
            .buttonStyle(.borderedProminent)
            .tint(.red)
            .controlSize(.small)
            .disabled(picked.isEmpty || isCleaning)
            .accessibilityIdentifier("storage-batch-release")
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .background(.regularMaterial, in: Capsule())
        .padding(.horizontal, 16)
        .padding(.bottom, 8)
    }

    @ViewBuilder private func content(_ res: Hermesh_Machine_V1_ListWorkspacesResponse, name: String) -> some View {
        let ws = res.workspaces
        let projects = Array(Set(ws.map(\.projectID).filter { !$0.isEmpty })).sorted { a, b in size(ws, a) > size(ws, b) }
        let wtTotal = sumBytes(ws)
        let dataBytes = res.hasData ? res.data.totalBytes : 0
        let reclaimDataBytes = res.hasData ? res.data.reclaimableBytes : 0
        let canCompactData = reclaimDataBytes >= 4 * 1024 * 1024
        let total = wtTotal + dataBytes
        let diskCap = max(res.diskTotalBytes, total + res.diskFreeBytes, 1)
        let otherUsed = res.diskTotalBytes > total + res.diskFreeBytes ? res.diskTotalBytes - total - res.diskFreeBytes : 0
        let activeProject = projectFilter != "all" && !projects.contains(projectFilter) ? "all" : projectFilter
        let cleanup = activeCleanup
        let rows = ws.filter { w in
            if activeProject != "all", w.projectID != activeProject { return false }
            switch filter {
            case .all: return true
            case .safe: return w.block == .unspecified
            case .review: return w.block == .changes || w.block == .localFiles || w.block == .unverified
            }
        }

        // Section 1: Pure iOS Storage Breakdown Meter Card (no competing action buttons inside)
        Section {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(byteText(total))
                        .font(.title2.weight(.bold))
                        .monospacedDigit()
                    Spacer(minLength: 8)
                    if res.diskFreeBytes > 0 {
                        Text("\(byteText(res.diskFreeBytes)) available")
                            .font(.subheadline)
                            .foregroundStyle(res.diskFreeBytes < 5 * 1024 * 1024 * 1024 ? .orange : .secondary)
                            .monospacedDigit()
                            .fixedSize(horizontal: true, vertical: false)
                    }
                }

                GeometryReader { geo in
                    let width = max(geo.size.width, 1)
                    let wtW = max(wtTotal > 0 ? 4 : 0, width * CGFloat(Double(wtTotal) / Double(diskCap)))
                    let dataW = max(dataBytes > 0 ? 4 : 0, width * CGFloat(Double(dataBytes) / Double(diskCap)))
                    let otherW = max(0, min(width - wtW - dataW, width * CGFloat(Double(otherUsed) / Double(diskCap))))
                    HStack(spacing: 1.5) {
                        if wtW > 0 {
                            Rectangle().fill(Color.accentColor).frame(width: min(wtW, width))
                        }
                        if dataW > 0 {
                            Rectangle().fill(Color.indigo).frame(width: min(dataW, max(0, width - wtW)))
                        }
                        if otherW > 2 {
                            Rectangle().fill(Color.secondary.opacity(0.28)).frame(width: otherW)
                        }
                        Spacer(minLength: 0)
                    }
                    .frame(height: 10)
                    .background(Color(.tertiarySystemFill))
                    .clipShape(RoundedRectangle(cornerRadius: 5, style: .continuous))
                }
                .frame(height: 10)

                HStack(spacing: 14) {
                    HStack(spacing: 5) {
                        Circle().fill(Color.accentColor).frame(width: 7.5, height: 7.5)
                        Text("Worktrees \(byteText(wtTotal))")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .monospacedDigit()
                            .lineLimit(1)
                    }
                    if dataBytes > 0 {
                        HStack(spacing: 5) {
                            Circle().fill(Color.indigo).frame(width: 7.5, height: 7.5)
                            Text("Cache & DB \(byteText(dataBytes))")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .monospacedDigit()
                                .lineLimit(1)
                        }
                    }
                }
            }
            .padding(.vertical, 4)
            .animation(.snappy(duration: 0.25), value: total)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("storage-summary")
        }

        // Section 2: Decoupled Cleanup Actions + Live Machine-Hosted Async Progress
        Section {
            if let cleanup, storageCleanupIsActive(cleanup) {
                VStack(alignment: .leading, spacing: 8) {
                    HStack(spacing: 8) {
                        ProgressView().controlSize(.small)
                        Text(cleanupPhaseTitle(cleanup))
                            .font(.subheadline.weight(.semibold))
                            .lineLimit(1)
                        Spacer(minLength: 4)
                        if cleanup.phase == .releasingWorktrees {
                            Button("Stop") {
                                Task { await model.cancelStorageCleanup(id) }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.mini)
                        }
                    }
                    if cleanup.targetBytes > 0 {
                        let fraction = min(1.0, max(0.04, Double(cleanup.freedBytes) / Double(cleanup.targetBytes)))
                        ProgressView(value: fraction)
                    } else if cleanup.totalWorktrees > 0 {
                        let fraction = min(1.0, max(0.04, Double(cleanup.completedWorktrees) / Double(cleanup.totalWorktrees)))
                        ProgressView(value: fraction)
                    } else {
                        ProgressView()
                    }
                    HStack {
                        Text("Freed \(byteText(cleanup.freedBytes))")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .monospacedDigit()
                        Spacer()
                        if !cleanup.currentTitle.isEmpty {
                            Text(cleanup.currentTitle)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                        }
                    }
                }
                .padding(.vertical, 4)
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("storage-progress")
            }

            let canCleanWt = !idleAll.isEmpty
            let cleanableWtBytes = sumBytes(safeList.isEmpty ? idleAll : safeList)
            Button {
                askingCleanWorktrees = true
            } label: {
                HStack(spacing: 10) {
                    Text("Clean Idle Worktrees")
                        .foregroundStyle(canCleanWt && !isCleaning ? .primary : .secondary)
                        .lineLimit(1)
                    Spacer(minLength: 8)
                    HStack(spacing: 5) {
                        Text(canCleanWt ? byteText(cleanableWtBytes) : String(localized: "Clean"))
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                            .monospacedDigit()
                        if canCleanWt {
                            Image(systemName: "chevron.right")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(.tertiary)
                        }
                    }
                    .fixedSize(horizontal: true, vertical: false)
                }
            }
            .tint(.primary)
            .disabled(!canCleanWt || isCleaning)
            .accessibilityIdentifier("storage-free")
            .confirmationDialog(String(localized: "Clean Up Idle Worktrees"), isPresented: $askingCleanWorktrees, titleVisibility: .visible) {
                if !safeList.isEmpty {
                    Button(String(localized: "Release Unmodified (\(byteText(sumBytes(safeList))))")) {
                        Task {
                            await model.releaseWorkspaces(id, safeList, force: false, compactData: false, asyncCleanup: true)
                        }
                    }
                }
                if !reviewList.isEmpty {
                    Button(String(localized: "Force Release All Idle (\(byteText(sumBytes(idleAll))))"), role: .destructive) {
                        Task {
                            await model.releaseWorkspaces(id, idleAll, force: true, compactData: false, asyncCleanup: true)
                        }
                    }
                }
            } message: {
                if !safeList.isEmpty && !reviewList.isEmpty {
                    Text(String(localized: "Unmodified worktrees restore from their branches on the next message. Force-releasing all idle worktrees also removes \(reviewList.count) with local files or uncommitted changes that can’t be recovered."))
                } else if !reviewList.isEmpty {
                    Text(String(localized: "Force-releases \(reviewList.count) worktrees (\(byteText(sumBytes(reviewList)))). Ignored local files or uncommitted changes inside them can’t be recovered; conversations and Git branches stay."))
                } else {
                    Text(String(localized: "Frees \(byteText(sumBytes(safeList))) in the background. Conversations and Git branches stay; restored on the next message."))
                }
            }

            if res.hasData, dataBytes > 0 {
                let cachePart = res.data.blobsBytes + res.data.backupsAndLogsBytes
                Button {
                    askingCleanData = true
                } label: {
                    HStack(spacing: 10) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Clean Cache & Logs")
                                .foregroundStyle(.primary)
                                .lineLimit(1)
                            Text("DB \(byteText(res.data.databaseBytes)) · Cache \(byteText(cachePart))")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .monospacedDigit()
                                .lineLimit(1)
                            if res.data.separateDisk, res.data.diskFreeBytes > 0 {
                                Text("Data disk \(byteText(res.data.diskFreeBytes)) available")
                                    .font(.caption2)
                                    .foregroundStyle(res.data.diskFreeBytes < 5 * 1024 * 1024 * 1024 ? .orange : .secondary)
                                    .lineLimit(1)
                            }
                        }
                        Spacer(minLength: 8)
                        HStack(spacing: 5) {
                            if canCompactData {
                                Text(byteText(reclaimDataBytes))
                                    .font(.subheadline)
                                    .foregroundStyle(.secondary)
                                    .monospacedDigit()
                                Image(systemName: "chevron.right")
                                    .font(.caption.weight(.semibold))
                                    .foregroundStyle(.tertiary)
                            } else {
                                Image(systemName: "checkmark.circle.fill")
                                    .font(.caption)
                                    .foregroundStyle(.green)
                                Text("Optimized")
                                    .font(.subheadline)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        .fixedSize(horizontal: true, vertical: false)
                    }
                }
                .tint(.primary)
                .disabled(!canCompactData || isCleaning)
                .accessibilityIdentifier("storage-compact")
                .confirmationDialog(String(localized: "Clean Cache & Logs"), isPresented: $askingCleanData, titleVisibility: .visible) {
                    Button(String(localized: "Clean in Background (\(byteText(reclaimDataBytes)))")) {
                        Task {
                            await model.releaseWorkspaces(id, [], force: false, compactData: true, asyncCleanup: true)
                        }
                    }
                } message: {
                    Text(String(localized: "Frees \(byteText(reclaimDataBytes)) of rotated logs, orphan attachment caches, migration backups, and free SQLite pages. All conversations, images, and Git branches stay intact."))
                }
            }
        } footer: {
            if isCleaning {
                Text("Continues in the background on “\(name)” even if you leave this page.")
            } else if let cleanup, cleanup.phase == .completed, cleanup.freedBytes > 0 {
                Text("Last background cleanup freed \(byteText(cleanup.freedBytes)).")
            } else if let cleanup, cleanup.phase == .failed, !cleanup.error.isEmpty {
                Text(cleanup.error).foregroundStyle(.orange)
            }
        }

        // Section 3: Single-line Native Toggle + Section Footer (no multi-line subtitle inside Toggle row)
        Section {
            Toggle("Release Idle Worktrees Automatically", isOn: Binding(
                get: { res.autoRelease },
                set: { on in
                    Task {
                        await model.setWorkspacePolicy(id, autoRelease: on)
                        await load(fresh: false)
                    }
                }
            ))
            .accessibilityIdentifier("storage-auto")
        } footer: {
            Text("Automatically clean up worktrees idle for 7 days with no local changes. Conversations and Git branches stay, and restore on the next message.")
        }

        // Section 4: Worktrees List (Explicit HStack with fixedSize trailing column - never collapses vertically)
        Section {
            if !ws.isEmpty && (!attentionList.isEmpty || filter != .all) {
                Picker("Filter", selection: $filter) {
                    Text("All").tag(StorageFilter.all)
                    Text("Clean").tag(StorageFilter.safe)
                    Text("Review").tag(StorageFilter.review)
                }
                .pickerStyle(.segmented)
            }

            ForEach(rows, id: \.sessionID) { w in
                Button {
                    if isSelecting {
                        guard w.block != .busy else { return }
                        if selectedIDs.contains(w.sessionID) {
                            selectedIDs.remove(w.sessionID)
                        } else {
                            selectedIDs.insert(w.sessionID)
                        }
                    } else {
                        detailRow = w
                    }
                } label: {
                    HStack(alignment: .center, spacing: 10) {
                        if isSelecting {
                            Image(systemName: selectedIDs.contains(w.sessionID) ? "checkmark.circle.fill" : "circle")
                                .font(.title3)
                                .foregroundStyle(selectedIDs.contains(w.sessionID) ? Color.accentColor : .secondary)
                                .opacity(w.block == .busy ? 0.3 : 1)
                        }
                        VStack(alignment: .leading, spacing: 3) {
                            Text(w.title.isEmpty ? w.sessionID : w.title)
                                .foregroundStyle(w.block == .busy ? .secondary : .primary)
                                .lineLimit(1)
                            HStack(spacing: 6) {
                                if !w.projectID.isEmpty && projects.count > 1 {
                                    Text(verbatim: w.projectID)
                                        .font(.caption2.monospaced())
                                        .foregroundStyle(.secondary)
                                        .padding(.horizontal, 5)
                                        .padding(.vertical, 1)
                                        .background(.quaternary, in: RoundedRectangle(cornerRadius: 4))
                                        .fixedSize(horizontal: true, vertical: false)
                                }
                                if w.block == .unspecified {
                                    Text(w.hasLastActive ? agoText(w.lastActive.date, now: model.now) : "")
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                } else if w.block == .busy {
                                    Text(blockText(w))
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                } else {
                                    Text(blockText(w))
                                        .font(.caption)
                                        .foregroundStyle(.orange)
                                        .lineLimit(1)
                                }
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)

                        HStack(spacing: 5) {
                            Text(w.sizeError.isEmpty ? byteText(w.sizeBytes) : "—")
                                .font(.subheadline.monospacedDigit())
                                .foregroundStyle(.secondary)
                                .accessibilityIdentifier("worktree-size-\(w.sessionID)")
                            if !isSelecting {
                                Image(systemName: "chevron.right")
                                    .font(.caption.weight(.semibold))
                                    .foregroundStyle(.tertiary)
                            }
                        }
                        .fixedSize(horizontal: true, vertical: false)
                    }
                }
                .tint(.primary)
                .swipeActions {
                    if !isSelecting {
                        if w.block == .unspecified {
                            Button("Release") {
                                Task { await model.releaseWorkspaces(id, [w], force: false) }
                            }.tint(.red)
                        } else if w.block == .changes || w.block == .localFiles || w.block == .unverified {
                            Button(w.block == .unverified ? String(localized: "Delete…") : String(localized: "Force Release…")) {
                                forceRow = w
                            }.tint(.red)
                        }
                    }
                }
                .accessibilityIdentifier("worktree-\(w.title)")
            }

            if rows.isEmpty {
                Text(ws.isEmpty ? "No task worktrees take up space here." : "No worktrees match this filter.")
                    .foregroundStyle(.secondary)
            }
        } header: {
            if !ws.isEmpty {
                HStack(spacing: 12) {
                    Text("Task Worktrees (\(ws.count))")
                        .monospacedDigit()
                    Spacer()
                    if projects.count > 1 {
                        Menu {
                            Button("All Projects") { projectFilter = "all" }
                            ForEach(projects, id: \.self) { p in
                                Button(p) { projectFilter = p }
                            }
                        } label: {
                            HStack(spacing: 4) {
                                Text(activeProject == "all" ? String(localized: "All Projects") : activeProject)
                                    .lineLimit(1)
                                Image(systemName: "chevron.up.chevron.down")
                                    .font(.caption2)
                            }
                            .font(.caption.weight(.medium))
                            .textCase(nil)
                        }
                        .accessibilityLabel("Filter by Project")
                        .accessibilityIdentifier("storage-project-filter")
                    }
                    if !selectableWorktrees.isEmpty || isSelecting {
                        Button(isSelecting ? String(localized: "Done") : String(localized: "Select")) {
                            isSelecting.toggle()
                            selectedIDs.removeAll()
                        }
                        .font(.caption.weight(.semibold))
                        .textCase(nil)
                        .accessibilityIdentifier("storage-select")
                    }
                }
            }
        } footer: {
            Text("Tap any worktree for details or swipe left to release it.")
        }
    }

    private func cleanupPhaseTitle(_ st: Hermesh_Machine_V1_StorageCleanupStatus) -> String {
        switch st.phase {
        case .compactingData:
            return String(localized: "Cleaning cache, logs & database…")
        case .purgingDisk:
            return String(localized: "Reclaiming disk space…")
        default:
            if st.totalWorktrees > 0 {
                return String(localized: "Releasing worktrees (\(Int(st.completedWorktrees))/\(Int(st.totalWorktrees)))…")
            }
            return String(localized: "Releasing worktrees…")
        }
    }

    private func size(_ ws: [Hermesh_Machine_V1_Workspace], _ p: String) -> UInt64 {
        ws.filter { $0.projectID == p }.reduce(0) { $0 + $1.sizeBytes }
    }
}

/// Bottom detail sheet for a single task worktree: project, branch, disk size, full path, status reason,
/// jumping to the conversation, or releasing/deleting the directory.
private struct WorktreeDetailSheet: View {
    @Environment(\.dismiss) private var dismiss
    let machineID: String
    let workspace: Hermesh_Machine_V1_Workspace
    let canOpenSession: Bool
    let onOpenSession: () -> Void
    let onRelease: () -> Void

    var body: some View {
        let title = workspace.title.isEmpty ? workspace.sessionID : workspace.title
        NavigationStack {
            List {
                Section {
                    if !workspace.projectID.isEmpty {
                        LabeledContent("Project", value: workspace.projectID)
                    }
                    if !workspace.branch.isEmpty {
                        LabeledContent("Branch") {
                            Text(verbatim: workspace.branch)
                                .font(.subheadline.monospaced())
                                .lineLimit(1)
                                .truncationMode(.middle)
                        }
                    }
                    LabeledContent("Size") {
                        Text(workspace.sizeError.isEmpty ? byteText(workspace.sizeBytes) : "—")
                            .monospacedDigit()
                    }
                    if !workspace.path.isEmpty {
                        VStack(alignment: .leading, spacing: 4) {
                            Text("Path")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            Text(verbatim: workspace.path)
                                .font(.caption.monospaced())
                                .textSelection(.enabled)
                        }
                        .padding(.vertical, 2)
                    }
                }

                Section("Status") {
                    Text(detailBlockExplanation(workspace))
                        .font(.subheadline)
                        .foregroundStyle(workspace.block == .unspecified || workspace.block == .busy ? Color.secondary : .orange)
                }
            }
            .safeAreaInset(edge: .bottom) {
                VStack(spacing: 10) {
                    if canOpenSession {
                        Button {
                            onOpenSession()
                        } label: {
                            Label("Open Session", systemImage: "bubble.left.and.bubble.right")
                                .font(.body.weight(.semibold))
                                .frame(maxWidth: .infinity)
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.large)
                        .accessibilityIdentifier("worktree-detail-open-session")
                    }
                    if workspace.block != .busy {
                        Button(role: .destructive) {
                            onRelease()
                        } label: {
                            Text(releaseActionTitle)
                                .font(.body.weight(.semibold))
                                .frame(maxWidth: .infinity)
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(.red)
                        .controlSize(.large)
                        .accessibilityIdentifier("worktree-detail-release")
                    }
                }
                .padding(.horizontal, 16)
                .padding(.top, 10)
                .padding(.bottom, 12)
                .background(.regularMaterial)
            }
            .navigationTitle(title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Close") { dismiss() }
                }
            }
        }
        .presentationDetents([.fraction(0.64), .large])
    }

    private var releaseActionTitle: String {
        switch workspace.block {
        case .unspecified:
            String(localized: "Release Worktree (\(byteText(workspace.sizeBytes)))")
        case .unverified:
            String(localized: "Delete Unverified Directory (\(byteText(workspace.sizeBytes)))")
        default:
            String(localized: "Force Release Worktree (\(byteText(workspace.sizeBytes)))")
        }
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
                    HStack(spacing: 10) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(w.title.isEmpty ? w.sessionID : w.title)
                                .foregroundStyle(w.block == .unspecified ? .primary : .secondary)
                                .lineLimit(1)
                            if w.block == .unspecified {
                                Text(w.hasLastActive ? agoText(w.lastActive.date, now: model.now) : "")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            } else {
                                Text(blockText(w))
                                    .font(.caption)
                                    .foregroundStyle(.orange)
                            }
                        }
                        Spacer(minLength: 8)
                        Text(byteText(w.sizeBytes))
                            .font(.subheadline.monospacedDigit())
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: true, vertical: false)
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
