import HermeshHer
import HermeshProto
import HermeshSessions
import SwiftUI

func workspaceText(_ w: Hermesh_Identity_V1_Workspace) -> String {
    switch w {
    case .inPlace: String(localized: "In place")
    default: String(localized: "Separate worktree")
    }
}

/// Where each coding agent says how to install it.
let installPage: [String: URL] = [
    "claude": URL(string: "https://code.claude.com/docs/en/setup")!,
    "codex": URL(string: "https://github.com/openai/codex")!,
    "antigravity": URL(string: "https://github.com/google-antigravity/antigravity-cli")!,
    "cursor": URL(string: "https://cursor.com/docs/cli/installation")!,
    "qwenpaw": URL(string: "https://github.com/agentscope-ai/QwenPaw")!,
    "goose": URL(string: "https://github.com/aaif-goose/goose")!,
    "omp": URL(string: "https://omp.sh/docs/install")!,
    "kiro": URL(string: "https://kiro.dev/docs/getting-started/installation/")!,
    "deepseek": URL(string: "https://github.com/deepseek-ai/deepseek-harness")!,
    "minimax": URL(string: "https://code.minimax.io")!,
]

let providerLoginCommands: [String: String] = [
    "claude": "claude",
    "codex": "codex login",
    "antigravity": "hermesh agent login antigravity",
    "copilot": "copilot",
    "opencode": "opencode auth login",
    "qoder": "qodercli",
    "qoder-cn": "qoderclicn",
    "qwen": "qwen",
    "qwenpaw": "qwenpaw models config",
    "kimi": "kimi",
    "codebuddy": "codebuddy",
    "minimax": "mcode login",
    "grok": "grok",
    "auggie": "auggie login",
]

/// "v1.2.3" or "1.2.3-dev" as [1, 2, 3]; nil for a build with no version.
func versionParts(_ v: String) -> [Int]? {
    let core = v.trimmingCharacters(in: CharacterSet(charactersIn: "v")).split(separator: "-").first ?? ""
    let parts = core.split(separator: ".").compactMap { Int($0) }
    return parts.count >= 2 ? parts : nil
}

/// True when `candidate` is a newer release than `current`.
func isNewerVersion(_ candidate: String, than current: String) -> Bool {
    guard let a = versionParts(candidate), let b = versionParts(current) else { return false }
    if a != b { return b.lexicographicallyPrecedes(a) }
    return !candidate.contains("-") && current.contains("-")
}

/// A machine's "darwin/arm64" as "macOS · arm64".
func platformText(_ platform: String) -> String {
    let parts = platform.split(separator: "/").map(String.init)
    let os = ["darwin": "macOS", "linux": "Linux", "windows": "Windows"][parts.first ?? ""] ?? parts.first ?? ""
    return ([os] + parts.dropFirst()).filter { !$0.isEmpty }.joined(separator: " · ")
}

/// Renders a machine's Official 3D/Lit vs Unlit hardware/OS craft icon.
struct MachineDeviceIcon: View {
    @Environment(AppModel.self) private var model: AppModel?
    let machine: Machine?
    var size: CGFloat = 15
    var lit: Bool? = nil

    var body: some View {
        let resolvedLit = lit ?? (model?.environmentState(machine).isLit ?? environmentConnectionState(machine).isLit)
        OfficialDeviceArt(visualKind: machineVisualKind(machine), isLit: resolvedLit, size: size)
    }
}

/// The green shield of a trusted device.
struct TrustedMark: View {
    var body: some View {
        Image(systemName: "checkmark.shield.fill").font(.footnote).foregroundStyle(.green)
            .accessibilityLabel(Text("Trusted device"))
    }
}

struct MachineRow: View {
    @Environment(AppModel.self) private var model
    let machine: Machine
    var trusted = false

    @Environment(\.dynamicTypeSize) private var size

    var body: some View {
        let m = machine
        let st = model.environmentState(m)
        let running = Int(m.status.runningSessions)
        // In the largest text sizes the state goes under the name, which then has the row's width.
        let layout = size.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 6)) : AnyLayout(HStackLayout(spacing: 12))
        layout {
            HStack(spacing: 12) {
                EnvironmentBadge(machine: m, explicitState: st, size: .lg, tiled: true)
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 5) {
                        Text(m.machineName)
                            .foregroundStyle(st.isLit ? .primary : .secondary)
                        if trusted { TrustedMark() }
                    }
                    Text(m.online ? platformText(m.status.platform) : String(localized: "Last online \(m.hasLastSeen ? agoText(m.lastSeen.date, now: model.now) : String(localized: "a long time ago"))"))
                        .font(.subheadline).foregroundStyle(.secondary)
                }
            }
            if !size.isAccessibilitySize { Spacer() }
            if st.isLit && !m.status.paused && running > 0 {
                Text("\(running) running")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
                    .padding(.leading, size.isAccessibilitySize ? 42 : 0)
            }
        }
        .accessibilityValue(Text(verbatim: model.environmentSpokenState(m)))
    }
}

/// A command to run on a machine, to copy or send there: what it is for,
/// the command, and what went wrong when that is known.
struct CommandSheet: View {
    let title: LocalizedStringKey
    let message: LocalizedStringKey
    let command: String
    var details = ""
    /// Its content's height: the sheet is as tall as that.
    @State private var height: CGFloat = 300

    var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: 16) {
                Text(message).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                MonoBox(text: command)
                CopyShareButtons(text: command, shareTitle: "Send…")
                if !details.isEmpty {
                    DisclosureGroup("Details") {
                        Text(details).font(.caption.monospaced()).foregroundStyle(.secondary).textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading).padding(.top, 8)
                    }
                    .font(.subheadline)
                }
            }
            .padding(.horizontal, 20).padding(.top, 8).padding(.bottom, 8)
            .fixedSize(horizontal: false, vertical: true)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height = $0 }
            .frame(maxHeight: .infinity, alignment: .top)
            .navigationTitle(title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { CloseButton() }
        }
        .presentationDetents([.height(height + 70)])
    }
}

/// A project in a list: its name, how agents work in it and its directory.
struct ProjectLine: View {
    let project: Project
    let detail: String

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: "folder").foregroundStyle(.secondary).frame(width: 30)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(project.projectID)
                    Text(detail).font(.subheadline).foregroundStyle(.secondary)
                }
                .lineLimit(1)
                Text(project.path).font(.caption.monospaced()).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
            }
        }
    }
}
