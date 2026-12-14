import Foundation
import HermeshKit
import HermeshProto
import HermeshSessions
import SwiftUI

private let builtinLoopbackHosts: Set<String> = ["localhost", "127.0.0.1", "::1", "[::1]"]
private let domesticDirectProviders: Set<String> = ["deepseek", "kimi", "qwen", "qwenpaw", "codebuddy", "minimax"]

struct NormalizedProxyURL: Equatable {
    var url: String
    var username: String
    var password: String
}

/// Validates and normalizes a proxy server URL using the exact rules of Go's netproxy.ParseServerURL.
func normalizeProxyURL(_ raw: String) -> NormalizedProxyURL? {
    let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    if s.isEmpty || s.utf8.count > 2048 || s.unicodeScalars.contains(where: { $0.value <= 0x20 || $0.value == 0x7F }) {
        return nil
    }
    let hadScheme = s.contains("://")
    let full = hadScheme ? s : "http://" + s
    guard let comps = URLComponents(string: full),
          let scheme = comps.scheme?.lowercased(),
          let host = comps.host, !host.isEmpty else {
        return nil
    }

    let defaultPort: Int
    switch scheme {
    case "http": defaultPort = 80
    case "https": defaultPort = 443
    case "socks5", "socks5h": defaultPort = 1080
    default: return nil
    }

    if (!comps.path.isEmpty && comps.path != "/") || comps.query != nil || comps.fragment != nil {
        return nil
    }

    let port: Int
    if let p = comps.port {
        port = p
    } else if hadScheme {
        port = defaultPort
    } else {
        return nil
    }
    guard (1 ... 65535).contains(port) else { return nil }

    let bracketedHost = host.contains(":") && !host.hasPrefix("[") ? "[\(host)]" : host
    return NormalizedProxyURL(
        url: "\(scheme)://\(bracketedHost):\(port)",
        username: comps.user ?? "",
        password: comps.password ?? ""
    )
}

func sanitizeBypassEntry(_ raw: String) -> String {
    var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    if s.isEmpty { return "" }
    if s.contains("://"), let comps = URLComponents(string: s), let host = comps.host, !host.isEmpty {
        if let port = comps.port {
            s = host.contains(":") && !host.hasPrefix("[") ? "[\(host)]:\(port)" : "\(host):\(port)"
        } else {
            s = host
        }
    }
    while s.hasSuffix("/") { s.removeLast() }
    let allowed = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._:*-[]/")
    guard !s.isEmpty, s.unicodeScalars.allSatisfy({ allowed.contains($0) }) else { return "" }
    return s
}

func commitBypassEntries(_ existing: [String], raw: String) -> [String] {
    let separators = CharacterSet(charactersIn: ",，;\n\r\t ")
    var out = existing
    for part in raw.components(separatedBy: separators) {
        let item = sanitizeBypassEntry(part)
        if item.isEmpty { continue }
        let lower = item.lowercased()
        if builtinLoopbackHosts.contains(lower) { continue }
        if out.contains(where: { $0.lowercased() == lower }) { continue }
        if out.count < 64 { out.append(item) }
    }
    return out
}

func shortProxyAddress(_ url: String) -> String {
    if url.lowercased().hasPrefix("http://") { return String(url.dropFirst(7)) }
    if url.lowercased().hasPrefix("https://") { return String(url.dropFirst(8)) }
    return url
}

func machineProviderExceptions(_ m: Machine) -> [AgentStatus] {
    m.status.agents.filter { $0.hasNetworkProxy && $0.networkProxy.mode != .unspecified }
}

func networkSummaryText(_ m: Machine) -> String {
    let np = m.status.networkProxy
    let mode = (!m.status.hasNetworkProxy || np.mode == .unspecified) ? Hermesh_Identity_V1_ProxyMode.system : np.mode
    let count = machineProviderExceptions(m).count
    let tail = count > 0 ? " · \(String(localized: "\(count) exceptions"))" : ""
    switch mode {
    case .direct:
        return String(localized: "Direct") + tail
    case .custom:
        let ep = shortProxyAddress(np.url)
        return (ep.isEmpty ? String(localized: "Proxy") : ep) + tail
    default:
        if !np.detectedSystemURL.isEmpty {
            return "\(String(localized: "System")) (\(shortProxyAddress(np.detectedSystemURL)))" + tail
        }
        return String(localized: "System") + tail
    }
}

func defaultEnvironmentRouteLabel(_ m: Machine) -> String {
    let np = m.status.networkProxy
    let mode = (!m.status.hasNetworkProxy || np.mode == .unspecified) ? Hermesh_Identity_V1_ProxyMode.system : np.mode
    switch mode {
    case .direct: return String(localized: "Direct")
    case .custom:
        let ep = shortProxyAddress(np.url)
        return ep.isEmpty ? String(localized: "Proxy") : ep
    default:
        if !np.detectedSystemURL.isEmpty {
            return "\(String(localized: "System")) \(shortProxyAddress(np.detectedSystemURL))"
        }
        return String(localized: "System")
    }
}

func providerProxyBadge(_ a: AgentStatus) -> String {
    guard a.hasNetworkProxy, a.networkProxy.mode != .unspecified else { return "" }
    switch a.networkProxy.mode {
    case .direct:
        return String(localized: "Always Direct")
    case .custom:
        let ep = shortProxyAddress(a.networkProxy.url)
        return ep.isEmpty ? String(localized: "Custom Proxy") : ep
    default:
        return ""
    }
}

struct ProxyDraftState: Equatable {
    var mode: Hermesh_Identity_V1_ProxyMode
    var url: String
    var auth: Bool
    var username: String
    var password: String
    var hasPassword: Bool
    var bypassList: [String]

    static func fromStatus(_ st: Hermesh_Machine_V1_NetworkProxyStatus?, hasStatus: Bool, fallbackMode: Hermesh_Identity_V1_ProxyMode, fallbackURL: String = "") -> ProxyDraftState {
        let mode = (!hasStatus || st == nil || st?.mode == .unspecified) ? fallbackMode : (st?.mode ?? fallbackMode)
        let user = st?.username ?? ""
        let hasPass = st?.hasPassword_p ?? false
        let url = (st?.url.isEmpty == false) ? st!.url : fallbackURL
        return ProxyDraftState(
            mode: mode,
            url: url,
            auth: !user.isEmpty || hasPass,
            username: user,
            password: "",
            hasPassword: hasPass,
            bypassList: st?.bypassList ?? []
        )
    }

    func toProtoConfig() -> (config: Hermesh_Identity_V1_NetworkProxyConfig, normalized: ProxyDraftState)? {
        if mode != .custom {
            var cfg = Hermesh_Identity_V1_NetworkProxyConfig()
            cfg.mode = mode
            var norm = self
            norm.password = ""
            return (cfg, norm)
        }
        guard let parsed = normalizeProxyURL(url) else { return nil }
        var nextAuth = auth
        var nextUser = username.trimmingCharacters(in: .whitespacesAndNewlines)
        var nextPass = password
        var nextHasPass = hasPassword

        if !parsed.username.isEmpty || !parsed.password.isEmpty {
            nextAuth = true
            if !parsed.username.isEmpty { nextUser = parsed.username }
            if !parsed.password.isEmpty {
                nextPass = parsed.password
                nextHasPass = true
            }
        }
        if !nextAuth {
            nextUser = ""
            nextPass = ""
            nextHasPass = false
        }

        let keepPassword = nextAuth && nextPass.isEmpty && nextHasPass && !nextUser.isEmpty
        var cfg = Hermesh_Identity_V1_NetworkProxyConfig()
        cfg.mode = .custom
        cfg.url = parsed.url
        cfg.username = nextUser
        cfg.password = nextPass
        cfg.keepPassword = keepPassword
        cfg.bypassList = bypassList

        let normalized = ProxyDraftState(
            mode: .custom,
            url: parsed.url,
            auth: nextAuth,
            username: nextUser,
            password: "",
            hasPassword: nextAuth && !nextUser.isEmpty && (!nextPass.isEmpty || nextHasPass),
            bypassList: bypassList
        )
        return (cfg, normalized)
    }
}

enum ProxyProbeState: Equatable {
    case idle
    case running
    case ok(UInt32)
    case failed(String)
}

/// Wrapping bypass token chips + inline input field.
struct BypassChipsEditor: View {
    @Binding var items: [String]
    @Binding var draftText: String
    var disabled = false
    var onCommit: (([String]) -> Void)?

    private func commitCurrent() {
        let trimmed = draftText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            draftText = ""
            return
        }
        let next = commitBypassEntries(items, raw: trimmed)
        draftText = ""
        if next != items {
            items = next
            onCommit?(next)
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("Bypass").font(.subheadline)
            HerWrap(spacing: 6) {
                Text(verbatim: "localhost · 127.0.0.1")
                    .font(.caption.monospaced())
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .background(Color(.tertiarySystemFill), in: RoundedRectangle(cornerRadius: 6, style: .continuous))

                ForEach(items, id: \.self) { item in
                    HStack(spacing: 4) {
                        Text(verbatim: item)
                            .font(.caption.monospaced())
                            .lineLimit(1)
                        if !disabled {
                            Button {
                                let next = items.filter { $0 != item }
                                items = next
                                onCommit?(next)
                            } label: {
                                Image(systemName: "xmark")
                                    .font(.system(size: 9, weight: .bold))
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .foregroundStyle(Color.accentColor)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .background(Color.accentColor.opacity(0.14), in: RoundedRectangle(cornerRadius: 6, style: .continuous))
                }
            }

            TextField(items.isEmpty ? String(localized: "Add host or CIDR…") : String(localized: "Add…"), text: $draftText)
                .font(.footnote.monospaced())
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .disabled(disabled)
                .submitLabel(.done)
                .onSubmit(commitCurrent)
                .onChange(of: draftText) { _, val in
                    if val.contains(",") || val.contains("，") || val.contains(";") || val.contains(" ") || val.contains("\n") {
                        commitCurrent()
                    }
                }
        }
        .padding(.vertical, 2)
    }
}

struct ProxyProbeBadgeButton: View {
    let state: ProxyProbeState
    var disabled = false
    let action: () -> Void

    var body: some View {
        switch state {
        case .running:
            ProgressView().controlSize(.small)
        case .ok(let ms):
            Button(action: action) {
                HStack(spacing: 4) {
                    Circle().fill(Color.green).frame(width: 6, height: 6)
                    Text("\(ms) ms").font(.caption.monospacedDigit())
                }
                .foregroundStyle(.green)
                .padding(.horizontal, 8)
                .padding(.vertical, 4)
                .background(Color.green.opacity(0.14), in: .capsule)
            }
            .buttonStyle(.plain)
            .disabled(disabled)
        case .failed(let msg):
            Button(action: action) {
                Text(msg)
                    .font(.caption)
                    .lineLimit(1)
                    .foregroundStyle(.red)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .background(Color.red.opacity(0.14), in: .capsule)
            }
            .buttonStyle(.plain)
            .disabled(disabled)
        case .idle:
            Button("Test", action: action)
                .font(.caption.weight(.medium))
                .buttonStyle(.bordered)
                .controlSize(.small)
                .disabled(disabled)
        }
    }
}

/// Shared 4-row proxy editor used across Environment Default Connection, Provider Exception Sheet, and Provider Detail.
struct ProxyConfigSectionRows: View {
    @Binding var draft: ProxyDraftState
    @Binding var bypassDraft: String
    var urlError = false
    var probeState: ProxyProbeState
    var disabled = false
    var placeholder = "http://127.0.0.1:7890"
    var onCommit: (() -> Void)?
    var onProbe: () -> Void

    var body: some View {
        HStack(spacing: 8) {
            Text("Server")
            Spacer(minLength: 8)
            TextField(placeholder, text: $draft.url)
                .font(.subheadline.monospaced())
                .multilineTextAlignment(.trailing)
                .textInputAutocapitalization(.never)
                .keyboardType(.URL)
                .autocorrectionDisabled()
                .disabled(disabled)
                .foregroundStyle(urlError ? .red : .primary)
                .submitLabel(.done)
                .onSubmit { onCommit?() }
                .accessibilityIdentifier("proxy-server-url")
            ProxyProbeBadgeButton(state: probeState, disabled: disabled, action: onProbe)
        }

        Toggle("Authentication", isOn: Binding(
            get: { draft.auth },
            set: { on in
                draft.auth = on
                if !on {
                    draft.username = ""
                    draft.password = ""
                    draft.hasPassword = false
                    onCommit?()
                }
            }
        ))
        .disabled(disabled)

        if draft.auth {
            LabeledContent("Username") {
                TextField("Username", text: $draft.username)
                    .font(.subheadline.monospaced())
                    .multilineTextAlignment(.trailing)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .disabled(disabled)
                    .submitLabel(.done)
                    .onSubmit { onCommit?() }
            }
            LabeledContent("Password") {
                SecureField(draft.hasPassword ? "••••••••" : String(localized: "Password"), text: $draft.password)
                    .font(.subheadline.monospaced())
                    .multilineTextAlignment(.trailing)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .disabled(disabled)
                    .submitLabel(.done)
                    .onSubmit { onCommit?() }
            }
        }

        BypassChipsEditor(
            items: $draft.bypassList,
            draftText: $bypassDraft,
            disabled: disabled,
            onCommit: { _ in onCommit?() }
        )
    }
}

@MainActor
private func performProxyProbe(
    model: AppModel,
    machineID: String,
    agent: String,
    config: Hermesh_Identity_V1_NetworkProxyConfig,
    setState: (ProxyProbeState) -> Void
) async {
    guard let api = model.api else { return }
    setState(.running)
    do {
        let res = try await api.testNetworkProxy(machineID, agent: agent, config: config)
        if res.ok {
            setState(.ok(res.millis))
        } else {
            setState(.failed(String(localized: "Unreachable")))
        }
    } catch {
        setState(.failed(String(localized: "Unreachable")))
    }
}

/// Environment › Network page on iPhone/iPad.
struct EnvironmentNetworkView: View {
    @Environment(AppModel.self) private var model
    let id: String
    @State private var draft = ProxyDraftState(mode: .system, url: "http://127.0.0.1:7890", auth: false, username: "", password: "", hasPassword: false, bypassList: [])
    @State private var bypassDraft = ""
    @State private var urlError = false
    @State private var probeState: ProxyProbeState = .idle
    @State private var sheetAgent: SheetTarget?
    @State private var showHelp = false

    private struct SheetTarget: Identifiable {
        let agent: String
        var id: String { agent }
    }

    var body: some View {
        Group {
            if let m = model.machines.first(where: { $0.machineID == id }) {
                if machineAnswers(m, "TestNetworkProxy") == false {
                    ContentUnavailableView(
                        "Update Hermesh on \(m.machineName)",
                        systemImage: "globe",
                        description: Text("Update Hermesh on “\(m.machineName)” to configure its network proxy.")
                    )
                } else {
                    content(m)
                }
            } else {
                ContentUnavailableView("This environment is gone", systemImage: "desktopcomputer")
            }
        }
        .navigationTitle("Network")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button("About Network", systemImage: "questionmark.circle") { showHelp = true }
            }
        }
        .sheet(item: $sheetAgent) { target in
            ProviderProxySheet(machineID: id, agent: target.agent)
        }
        .sheet(isPresented: $showHelp) {
            NetworkHelpSheet()
                .presentationDetents([.height(290), .medium])
        }
    }

    private func syncFromMachine(_ m: Machine, initial: Bool = false) {
        let st = m.status.hasNetworkProxy ? m.status.networkProxy : nil
        let defaultURL = m.status.networkProxy.detectedSystemURL.isEmpty ? "http://127.0.0.1:7890" : m.status.networkProxy.detectedSystemURL
        let fallback = (!initial && !draft.url.isEmpty) ? draft.url : defaultURL
        var next = ProxyDraftState.fromStatus(st, hasStatus: m.status.hasNetworkProxy, fallbackMode: .system, fallbackURL: fallback)
        if !initial && next.mode == draft.mode {
            if draft.auth && !next.auth {
                next.auth = true
                next.username = draft.username
            }
            if !draft.password.isEmpty && !next.hasPassword {
                next.password = draft.password
            }
        }
        draft = next
        urlError = false
    }

    private func saveDefault(_ m: Machine) {
        if !bypassDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            draft.bypassList = commitBypassEntries(draft.bypassList, raw: bypassDraft)
            bypassDraft = ""
        }
        guard let built = draft.toProtoConfig() else {
            if !draft.url.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { urlError = true }
            return
        }
        urlError = false
        draft = built.normalized
        Task { await model.setNetworkProxy(m, agent: "", config: built.config) }
    }

    private func probeDefault(_ m: Machine) {
        if draft.mode == .system {
            var cfg = Hermesh_Identity_V1_NetworkProxyConfig()
            cfg.mode = .system
            Task { await performProxyProbe(model: model, machineID: m.machineID, agent: "", config: cfg) { probeState = $0 } }
            return
        }
        if !bypassDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            draft.bypassList = commitBypassEntries(draft.bypassList, raw: bypassDraft)
            bypassDraft = ""
        }
        guard let built = draft.toProtoConfig() else {
            urlError = true
            probeState = .failed(String(localized: "Invalid"))
            return
        }
        urlError = false
        draft = built.normalized
        Task { await performProxyProbe(model: model, machineID: m.machineID, agent: "", config: built.config) { probeState = $0 } }
    }

    private func summaryFooter(mode: Hermesh_Identity_V1_ProxyMode, exceptionsCount: Int) -> Text {
        switch mode {
        case .system:
            if exceptionsCount == 0 {
                return Text("No extra intervention; everything follows this environment’s system and shell settings.")
            }
            return Text("Except for the \(exceptionsCount) provider exceptions below, everything else follows system settings.")
        case .custom:
            if exceptionsCount == 0 {
                return Text("All providers, CLI installs, and Git on this environment use this proxy.")
            }
            return Text("Except for the \(exceptionsCount) provider exceptions below, all other providers, CLI installs, and Git use this proxy.")
        default:
            if exceptionsCount == 0 {
                return Text("Ignores system proxy; all providers and Git on this environment connect directly.")
            }
            return Text("Except for the \(exceptionsCount) provider exceptions below, everything else connects directly.")
        }
    }

    private func content(_ m: Machine) -> some View {
        let editable = m.online
        let overrides = machineProviderExceptions(m)
        let taken = Set(overrides.map(\.name))
        let sorted = sortedAgents(m.status.agents)
        let primaryChoices = (sorted.installed + sorted.troubled).map(\.name).filter { !taken.contains($0) }
        let secondaryChoices = sorted.missing.filter { !taken.contains($0) }
        let hasChoices = !primaryChoices.isEmpty || !secondaryChoices.isEmpty
        let statusSig = "\(m.status.networkProxy.mode.rawValue)|\(m.status.networkProxy.url)|\(m.status.networkProxy.username)|\(m.status.networkProxy.hasPassword_p)|\(m.status.networkProxy.bypassList.joined(separator: ","))"

        return List {
            Section {
                Picker("Mode", selection: Binding(
                    get: { draft.mode },
                    set: { nextMode in
                        guard nextMode != draft.mode else { return }
                        probeState = .idle
                        urlError = false
                        draft.mode = nextMode
                        if nextMode == .custom {
                            if draft.url.isEmpty {
                                draft.url = m.status.networkProxy.detectedSystemURL.isEmpty ? "http://127.0.0.1:7890" : m.status.networkProxy.detectedSystemURL
                            }
                            saveDefault(m)
                        } else {
                            var cfg = Hermesh_Identity_V1_NetworkProxyConfig()
                            cfg.mode = nextMode
                            Task { await model.setNetworkProxy(m, agent: "", config: cfg) }
                        }
                    }
                )) {
                    Text("System").tag(Hermesh_Identity_V1_ProxyMode.system)
                    Text("Proxy").tag(Hermesh_Identity_V1_ProxyMode.custom)
                    Text("Direct").tag(Hermesh_Identity_V1_ProxyMode.direct)
                }
                .pickerStyle(.segmented)
                .disabled(!editable)

                if draft.mode == .system {
                    HStack(spacing: 8) {
                        Text("Detected")
                        Spacer()
                        let detected = m.status.networkProxy.detectedSystemURL
                        Text(detected.isEmpty ? String(localized: "No proxy (Direct)") : detected)
                            .font(detected.isEmpty ? .subheadline : .subheadline.monospaced())
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                        ProxyProbeBadgeButton(state: probeState, disabled: !editable) {
                            probeDefault(m)
                        }
                    }
                }

                if draft.mode == .custom {
                    ProxyConfigSectionRows(
                        draft: $draft,
                        bypassDraft: $bypassDraft,
                        urlError: urlError,
                        probeState: probeState,
                        disabled: !editable,
                        placeholder: "http://127.0.0.1:7890",
                        onCommit: { saveDefault(m) },
                        onProbe: { probeDefault(m) }
                    )
                    if editable {
                        Button("Save Proxy Settings") { saveDefault(m) }
                            .font(.subheadline.weight(.medium))
                    }
                }
            } header: {
                Text("Default Connection")
            } footer: {
                summaryFooter(mode: draft.mode, exceptionsCount: overrides.count)
            }

            Section {
                if overrides.isEmpty {
                    Text("None — all providers use Default Connection")
                        .foregroundStyle(.secondary)
                } else {
                    ForEach(overrides, id: \.name) { a in
                        let np = a.networkProxy
                        let isCustom = np.mode == .custom
                        let hasAuth = !np.username.isEmpty || np.hasPassword_p
                        HStack(spacing: 12) {
                            AgentLogo(id: a.name, size: 30)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(agentTitle(a.name))
                                if isCustom {
                                    Button {
                                        sheetAgent = SheetTarget(agent: a.name)
                                    } label: {
                                        HStack(spacing: 4) {
                                            if hasAuth {
                                                Image(systemName: "lock.fill").font(.system(size: 10))
                                            }
                                            Text(verbatim: np.url)
                                                .font(.caption.monospaced())
                                                .lineLimit(1)
                                            if !np.bypassList.isEmpty {
                                                Text("· \(np.bypassList.count) bypass")
                                                    .font(.caption2)
                                            }
                                        }
                                        .foregroundStyle(.secondary)
                                    }
                                    .buttonStyle(.plain)
                                    .disabled(!editable)
                                }
                            }
                            Spacer(minLength: 8)
                            Menu {
                                Button {
                                    sheetAgent = SheetTarget(agent: a.name)
                                } label: {
                                    if isCustom {
                                        Label("Custom Proxy…", systemImage: "checkmark")
                                    } else {
                                        Text("Custom Proxy…")
                                    }
                                }
                                Button {
                                    var cfg = Hermesh_Identity_V1_NetworkProxyConfig()
                                    cfg.mode = .direct
                                    Task { await model.setNetworkProxy(m, agent: a.name, config: cfg) }
                                } label: {
                                    if !isCustom {
                                        Label("Always Direct", systemImage: "checkmark")
                                    } else {
                                        Text("Always Direct")
                                    }
                                }
                                Divider()
                                Button("Follow Default", role: .destructive) {
                                    var cfg = Hermesh_Identity_V1_NetworkProxyConfig()
                                    cfg.mode = .unspecified
                                    Task { await model.setNetworkProxy(m, agent: a.name, config: cfg) }
                                }
                            } label: {
                                HStack(spacing: 4) {
                                    Text(isCustom ? String(localized: "Proxy") : String(localized: "Always Direct"))
                                        .font(.subheadline)
                                    Image(systemName: "chevron.up.chevron.down")
                                        .font(.caption2)
                                }
                                .foregroundStyle(.primary)
                                .padding(.horizontal, 10)
                                .padding(.vertical, 5)
                                .background(Color(.tertiarySystemFill), in: RoundedRectangle(cornerRadius: 7, style: .continuous))
                            }
                            .tint(.primary)
                            .disabled(!editable)
                        }
                        .swipeActions(edge: .trailing, allowsFullSwipe: true) {
                            if editable {
                                Button("Follow Default", role: .destructive) {
                                    var cfg = Hermesh_Identity_V1_NetworkProxyConfig()
                                    cfg.mode = .unspecified
                                    Task { await model.setNetworkProxy(m, agent: a.name, config: cfg) }
                                }
                            }
                        }
                    }
                }
            } header: {
                HStack {
                    Text("Provider Exceptions · Always overrides default")
                    Spacer()
                    if hasChoices {
                        Menu {
                            ForEach(primaryChoices, id: \.self) { ag in
                                Button(agentTitle(ag)) { addException(m, agent: ag) }
                            }
                            if !primaryChoices.isEmpty && !secondaryChoices.isEmpty {
                                Divider()
                            }
                            ForEach(secondaryChoices, id: \.self) { ag in
                                Button(agentTitle(ag)) { addException(m, agent: ag) }
                            }
                        } label: {
                            Label("Add", systemImage: "plus")
                                .font(.caption.weight(.semibold))
                                .textCase(nil)
                        }
                        .disabled(!editable)
                    }
                }
            }
        }
        .onAppear { syncFromMachine(m, initial: true) }
        .onChange(of: statusSig) { _, _ in syncFromMachine(m) }
    }

    private func addException(_ m: Machine, agent: String) {
        if domesticDirectProviders.contains(agent) {
            var cfg = Hermesh_Identity_V1_NetworkProxyConfig()
            cfg.mode = .direct
            Task { await model.setNetworkProxy(m, agent: agent, config: cfg) }
        } else {
            sheetAgent = SheetTarget(agent: agent)
        }
    }
}

struct ProviderProxySheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let machineID: String
    let agent: String

    @State private var draft = ProxyDraftState(mode: .custom, url: "", auth: false, username: "", password: "", hasPassword: false, bypassList: [])
    @State private var bypassDraft = ""
    @State private var urlError = false
    @State private var probeState: ProxyProbeState = .idle
    @State private var saving = false

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    ProxyConfigSectionRows(
                        draft: $draft,
                        bypassDraft: $bypassDraft,
                        urlError: urlError,
                        probeState: probeState,
                        disabled: saving,
                        placeholder: "socks5://127.0.0.1:7895",
                        onProbe: probe
                    )
                } header: {
                    HStack(spacing: 8) {
                        AgentLogo(id: agent, size: 22)
                        Text("\(agentTitle(agent)) · \(String(localized: "Custom Proxy"))")
                            .textCase(nil)
                    }
                }
            }
            .navigationTitle("Custom Proxy")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }.disabled(saving)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") { save() }.disabled(saving)
                }
            }
            .onAppear {
                guard let m = model.machines.first(where: { $0.machineID == machineID }) else { return }
                if let a = m.status.agents.first(where: { $0.name == agent }), a.hasNetworkProxy, a.networkProxy.mode == .custom {
                    draft = ProxyDraftState.fromStatus(a.networkProxy, hasStatus: true, fallbackMode: .custom, fallbackURL: "socks5://127.0.0.1:7895")
                } else {
                    let fallback = !m.status.networkProxy.url.isEmpty ? m.status.networkProxy.url : m.status.networkProxy.detectedSystemURL
                    draft = ProxyDraftState(mode: .custom, url: fallback, auth: false, username: "", password: "", hasPassword: false, bypassList: [])
                }
            }
        }
    }

    private func flushBypass() {
        if !bypassDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            draft.bypassList = commitBypassEntries(draft.bypassList, raw: bypassDraft)
            bypassDraft = ""
        }
    }

    private func probe() {
        flushBypass()
        guard let built = draft.toProtoConfig() else {
            urlError = true
            probeState = .failed(String(localized: "Invalid"))
            return
        }
        urlError = false
        draft = built.normalized
        Task { await performProxyProbe(model: model, machineID: machineID, agent: agent, config: built.config) { probeState = $0 } }
    }

    private func save() {
        flushBypass()
        guard let m = model.machines.first(where: { $0.machineID == machineID }),
              let built = draft.toProtoConfig() else {
            urlError = true
            return
        }
        urlError = false
        saving = true
        Task {
            let ok = await model.setNetworkProxy(m, agent: agent, config: built.config)
            saving = false
            if ok { dismiss() }
        }
    }
}

struct NetworkHelpSheet: View {
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            List {
                Section {
                    HStack {
                        Spacer()
                        Text("Exceptions").font(.footnote.weight(.semibold))
                            .padding(.horizontal, 8).padding(.vertical, 4)
                            .background(Color(.tertiarySystemFill), in: RoundedRectangle(cornerRadius: 6, style: .continuous))
                        Text(verbatim: "＞").foregroundStyle(.secondary)
                        Text("Default").font(.footnote.weight(.semibold))
                            .padding(.horizontal, 8).padding(.vertical, 4)
                            .background(Color(.tertiarySystemFill), in: RoundedRectangle(cornerRadius: 6, style: .continuous))
                        Spacer()
                    }
                    VStack(alignment: .leading, spacing: 8) {
                        Text("**Priority** Provider exceptions always win, even when Default is System or Direct.")
                        Text("**SOCKS5** Automatically bridged locally to HTTP for Claude Code compatibility.")
                        Text("**Safe link** Never affects Hermesh’s own encrypted relay connection to this environment.")
                    }
                    .font(.footnote)
                }
            }
            .navigationTitle("About Network")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") { dismiss() }
                }
            }
        }
    }
}

/// Network section embedded on MachineAgentView.
struct ProviderNetworkSection: View {
    @Environment(AppModel.self) private var model
    let machine: Machine
    let info: AgentStatus

    @State private var draft = ProxyDraftState(mode: .unspecified, url: "", auth: false, username: "", password: "", hasPassword: false, bypassList: [])
    @State private var bypassDraft = ""
    @State private var urlError = false
    @State private var probeState: ProxyProbeState = .idle

    private func syncFromStatus(initial: Bool = false) {
        let st = info.hasNetworkProxy ? info.networkProxy : nil
        var next = ProxyDraftState.fromStatus(st, hasStatus: info.hasNetworkProxy, fallbackMode: .unspecified, fallbackURL: draft.url)
        if !initial && next.mode == draft.mode {
            if draft.auth && !next.auth {
                next.auth = true
                next.username = draft.username
            }
            if !draft.password.isEmpty && !next.hasPassword {
                next.password = draft.password
            }
        }
        draft = next
        urlError = false
    }

    private func commitCustom() {
        if !bypassDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            draft.bypassList = commitBypassEntries(draft.bypassList, raw: bypassDraft)
            bypassDraft = ""
        }
        var customDraft = draft
        customDraft.mode = .custom
        guard let built = customDraft.toProtoConfig() else {
            if !draft.url.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { urlError = true }
            return
        }
        urlError = false
        draft = built.normalized
        Task { await model.setNetworkProxy(machine, agent: info.name, config: built.config) }
    }

    private func probeCustom() {
        if !bypassDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            draft.bypassList = commitBypassEntries(draft.bypassList, raw: bypassDraft)
            bypassDraft = ""
        }
        var customDraft = draft
        customDraft.mode = .custom
        guard let built = customDraft.toProtoConfig() else {
            urlError = true
            probeState = .failed(String(localized: "Invalid"))
            return
        }
        urlError = false
        draft = built.normalized
        Task { await performProxyProbe(model: model, machineID: machine.machineID, agent: info.name, config: built.config) { probeState = $0 } }
    }

    var body: some View {
        if machineAnswers(machine, "TestNetworkProxy") == false {
            EmptyView()
        } else {
            let editable = machine.online
            let routeLabel = defaultEnvironmentRouteLabel(machine)
            let statusSig = "\(info.networkProxy.mode.rawValue)|\(info.networkProxy.url)|\(info.networkProxy.username)|\(info.networkProxy.hasPassword_p)|\(info.networkProxy.bypassList.joined(separator: ","))"
            Section {
                Picker("Network", selection: Binding(
                    get: { draft.mode },
                    set: { nextMode in
                        probeState = .idle
                        urlError = false
                        draft.mode = nextMode
                        if nextMode == .custom {
                            if !draft.url.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                                commitCustom()
                            }
                        } else {
                            var cfg = Hermesh_Identity_V1_NetworkProxyConfig()
                            cfg.mode = nextMode
                            Task { await model.setNetworkProxy(machine, agent: info.name, config: cfg) }
                        }
                    }
                )) {
                    Text("Follow Default (\(routeLabel))").tag(Hermesh_Identity_V1_ProxyMode.unspecified)
                    Text("Always Direct").tag(Hermesh_Identity_V1_ProxyMode.direct)
                    Text("Custom Proxy").tag(Hermesh_Identity_V1_ProxyMode.custom)
                }
                .disabled(!editable)

                if draft.mode == .custom {
                    ProxyConfigSectionRows(
                        draft: $draft,
                        bypassDraft: $bypassDraft,
                        urlError: urlError,
                        probeState: probeState,
                        disabled: !editable,
                        placeholder: "socks5://127.0.0.1:7895",
                        onCommit: commitCustom,
                        onProbe: probeCustom
                    )
                    if editable {
                        Button("Save Proxy Settings", action: commitCustom)
                            .font(.subheadline.weight(.medium))
                    }
                }
            } header: {
                Text("Network")
            }
            .onAppear { syncFromStatus(initial: true) }
            .onChange(of: statusSig) { _, _ in syncFromStatus() }
        }
    }
}
