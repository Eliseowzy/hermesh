import HermeshKit
import HermeshProto
import HermeshSessions
import SwiftUI
import VisionKit

/// Copy and Share for a piece of text, the phone's way of getting a
/// command or a message to where it is needed.
struct CopyShareButtons: View {
    @Environment(AppModel.self) private var model
    let text: String
    var shareTitle: LocalizedStringKey = "Share…"

    var body: some View {
        HStack(spacing: 10) {
            Button {
                UIPasteboard.general.string = text
                model.show(String(localized: "Copied"))
            } label: {
                Label("Copy", systemImage: "doc.on.doc").frame(maxWidth: .infinity)
            }
            .buttonStyle(.glass)
            ShareLink(item: text) {
                Label(shareTitle, systemImage: "square.and.arrow.up").frame(maxWidth: .infinity)
            }
            .buttonStyle(.glassProminent)
        }
        .controlSize(.large)
    }
}

struct MonoBox: View {
    let text: String
    var body: some View {
        Text(text).font(.footnote.monospaced()).textSelection(.enabled)
            .padding(14).frame(maxWidth: .infinity, alignment: .leading)
            .background(.fill.tertiary, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
    }
}

/// How an agent connects (docs/connect-methods.md): with the hermesh CLI,
/// its key its own; or over MCP, its key held by the server.
enum ConnectMethod: Hashable { case cli, mcp }

/// The personal agents people connect, the popular ones first.
struct PersonalAgentKind: Identifiable, Hashable {
    let id: String
    let name: String
    let logo: String?
    /// Its settings add an MCP server by its address (the connector URL).
    var connector = false
    /// The one way it can connect: a chat app runs no commands (.mcp); an
    /// agent that runs them keeps its own key (.cli). nil: both.
    var only: ConnectMethod?
    /// What it is called when it connects with the CLI, where that is
    /// another app of its maker's (Claude Code has Claude's icon).
    var cliName: String?

    func name(_ method: ConnectMethod) -> String { method == .cli ? cliName ?? name : name }
    func blocked(_ method: ConnectMethod) -> Bool { only != nil && only != method }

    static let all = [
        PersonalAgentKind(id: "claude", name: "Claude", logo: "claude", connector: true, cliName: "Claude Code"),
        PersonalAgentKind(id: "chatgpt", name: "ChatGPT", logo: "codex", connector: true, only: .mcp),
        PersonalAgentKind(id: "grok", name: "Grok Bot", logo: "grokbot"),
        PersonalAgentKind(id: "muse", name: "Muse", logo: "muse"),
        PersonalAgentKind(id: "hermes", name: "Hermes Agent", logo: nil, only: .cli),
    ]
}

/// The server that holds an MCP connection's key, as it is named to the
/// owner: hermesh.io, or an own server's host.
func mcpServerName(_ status: StatusResponse) -> String {
    let raw = status.hosted ? status.consoleURL : status.relayURL
    guard let u = URL(string: raw), let host = u.host else { return raw }
    return u.port.map { "\(host):\($0)" } ?? host
}

/// A line under a way to connect: what holds the key, and what that means.
private struct TrustLine: View {
    let method: ConnectMethod
    let server: String

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: method == .cli ? "checkmark.shield" : "exclamationmark.triangle")
                .foregroundStyle(method == .cli ? .green : .orange)
            // Two texts, not Markdown's bold: after a full stop, ** before a Chinese character doesn't close.
            VStack(alignment: .leading, spacing: 2) {
                Group {
                    if method == .cli { Text("End-to-end encrypted · zero trust") } else { Text("Connects through \(server), which holds its key") }
                }
                .fontWeight(.semibold).foregroundStyle(.primary)
                if method == .cli {
                    Text("Only the agent holds its key: the server can’t act as it, even if it is compromised.")
                } else {
                    Text("It can act as this agent within what you approve.")
                }
            }
        }
        .font(.footnote).foregroundStyle(.secondary)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// In place of what to send: why, with one thing to do about it.
private struct ConnectNotice: View {
    var systemImage: String?
    let title: Text
    let message: Text
    let button: LocalizedStringKey
    let id: String
    let action: () -> Void

    var body: some View {
        VStack(spacing: 8) {
            if let systemImage {
                Image(systemName: systemImage).font(.title3).foregroundStyle(.secondary)
                    .frame(width: 40, height: 40).background(.fill.tertiary, in: .circle)
            }
            title.font(.headline)
            message.font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
        }
        .padding(.vertical, 20).padding(.horizontal, 16).frame(maxWidth: .infinity)
        .background(.fill.tertiary, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        .padding(.top, 18)
        CardButton(title: button, action: action).padding(.top, 18).accessibilityIdentifier(id)
    }
}

/// Connect a personal agent, as a card like the request it leads to: the
/// way it connects (the CLI, or MCP once the owner has turned it on:
/// docs/connect-methods.md), which agent, then what to copy or send. Its
/// request then shows up here to approve.
struct ConnectAgentSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State var method = ConnectMethod.cli
    @State private var kind = PersonalAgentKind.all[0]
    @State private var byConnector = true

    var body: some View {
        let server = mcpServerName(model.status)
        let mcpOff = method == .mcp && !model.status.mcpAllowed
        VStack(spacing: 0) {
            Text("Connect Your Agent").font(.title2.bold())
            Picker("How It Connects", selection: $method) {
                Text("CLI · Recommended").tag(ConnectMethod.cli)
                Text(model.status.mcpAllowed ? "MCP" : "MCP · Off").tag(ConnectMethod.mcp)
            }
            .pickerStyle(.segmented).labelsHidden()
            .padding(.top, 18)
            .accessibilityIdentifier("connect-method")
            if mcpOff {
                ConnectNotice(systemImage: "lock", title: Text("MCP Connections Are Off"),
                              message: Text("An MCP connection’s key is held by \(server), not by the agent. If the server is compromised, an attacker can act as these connections. An agent that can run commands should use the CLI."),
                              button: "Turn On MCP Connections…", id: "mcp-turn-on") { model.sheet = .mcpOn(thenConnect: true) }
            } else {
                TrustLine(method: method, server: server).padding(.top, 14)
                picker.padding(.top, 18)
                if kind.blocked(method) {
                    blockedNotice(server)
                } else {
                    send
                }
            }
        }
        .padding(.horizontal, 26).padding(.top, 44).padding(.bottom, 6)
        .overlay(alignment: .topTrailing) { CardCloseButton { dismiss() }.padding(16) }
        .fittedSheet()
    }

    /// The agents in a row: one the chosen way can't connect is dimmed, under the way it needs.
    private var picker: some View {
        HStack(alignment: .top, spacing: 0) {
            ForEach(PersonalAgentKind.all) { k in
                let off = k.blocked(method)
                Button {
                    kind = k
                } label: {
                    VStack(spacing: 6) {
                        AgentLogo(id: k.logo ?? k.name, size: 48)
                            .saturation(off ? 0 : 1).opacity(off ? 0.42 : 1)
                            .padding(4)
                            .overlay(RoundedRectangle(cornerRadius: 48 * 0.26 + 4, style: .continuous)
                                .strokeBorder(kind == k ? (off ? Color.secondary : Color.accentColor) : .clear, lineWidth: 2))
                            .overlay(alignment: .bottom) {
                                if off {
                                    Text(k.only == .mcp ? "MCP only" : "Use CLI")
                                        .font(.system(size: 9.5, weight: .semibold)).lineLimit(1).fixedSize()
                                        .padding(.horizontal, 5).padding(.vertical, 1)
                                        .background(Color(.secondarySystemGroupedBackground), in: .capsule)
                                        .overlay(Capsule().strokeBorder(.quaternary))
                                        .offset(y: 5)
                                }
                            }
                        Text(k.name(method)).font(.caption).fontWeight(kind == k ? .semibold : .regular)
                            .foregroundStyle(kind == k ? .primary : .secondary).lineLimit(1).minimumScaleFactor(0.8)
                    }
                    .frame(maxWidth: .infinity).contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(k.name(method))
                .accessibilityValue(off ? Text(k.only == .mcp ? "MCP only" : "Use CLI") : Text(verbatim: ""))
                .accessibilityAddTraits(kind == k ? .isSelected : [])
                .accessibilityIdentifier("agent-\(k.id)")
            }
        }
    }

    /// A chat app runs no commands; an agent that does keeps its own key: nothing to send it this way.
    @ViewBuilder private func blockedNotice(_ server: String) -> some View {
        let name = kind.name(method)
        if method == .cli {
            ConnectNotice(title: Text("\(name) can’t use the CLI"),
                          message: Text("\(name) is a chat app: it can’t run commands or keep a key of its own, so the CLI can’t connect it. It connects through MCP only."),
                          button: "Use MCP", id: "use-mcp") { method = .mcp }
        } else {
            ConnectNotice(title: Text("Connect \(name) with the CLI"),
                          message: Text("\(name) can run commands. With the CLI its key stays with it, and nothing goes through \(server)."),
                          button: "Use the CLI", id: "use-cli") { method = .cli }
        }
    }

    /// What to copy or send, for the way and the agent chosen.
    @ViewBuilder private var send: some View {
        let name = kind.name(method)
        let connector = mcpConnectorAddress(model.status)
        let canConnector = method == .mcp && kind.connector && !connector.isEmpty
        let useConnector = canConnector && byConnector
        let text = method == .cli ? connectMessage(model.status, agent: name) : useConnector ? connector : mcpMessage(model.status, agent: name)
        if canConnector {
            Picker("Way", selection: $byConnector) {
                Text("Connector").tag(true)
                Text("Message").tag(false)
            }
            .pickerStyle(.segmented).labelsHidden()
            .padding(.top, 18)
        }
        Text(useConnector ? "Add this connector in \(name)" : "Send this to \(name)")
            .font(.subheadline).foregroundStyle(.secondary).padding(.top, 18)
        // The CLI's message is its steps, long: the box scrolls past a few lines.
        ScrollView {
            Text(text).font(useConnector ? .footnote.monospaced() : .callout).textSelection(.enabled)
                .padding(14).frame(maxWidth: .infinity, alignment: .leading)
        }
        .scrollBounceBehavior(.basedOnSize)
        .frame(maxHeight: 160)
        .background(.fill.tertiary, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        .padding(.top, 10)
        .accessibilityIdentifier("connect-text")
        if method == .cli, kind.cliName != nil {
            note(Text("Send it to Code in the Claude desktop app, or to Claude Code in a terminal. Chats on claude.ai and the phone can’t run commands: connect those through MCP."), "Use MCP") { method = .mcp }
        } else if method == .mcp, kind.only == nil {
            note(kind.cliName != nil ? Text("Code in the Claude desktop app and Claude Code in a terminal can run commands: prefer the CLI for them.")
                : Text("\(name) takes the CLI too: end-to-end encrypted and zero trust. Prefer it where you can."), "Use the CLI") { method = .cli }
        }
        HStack(spacing: 8) {
            WaitingMark(size: 16)
            Text(method == .mcp ? "Once connected, its request shows up here." : "Once it runs it, its request shows up here.")
        }
        .font(.footnote).foregroundStyle(.secondary)
        .padding(.top, 14)
        CardButton(title: "Copy", systemImage: "doc.on.doc") {
            UIPasteboard.general.string = text
            model.show(String(localized: "Copied"))
        }
        .padding(.top, 18)
        ShareLink(item: text) { Text("Send…") }.padding(.top, 14)
    }

    private func note(_ text: Text, _ button: LocalizedStringKey, action: @escaping () -> Void) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            text.foregroundStyle(.secondary)
            Button(button, action: action)
        }
        .font(.footnote).frame(maxWidth: .infinity, alignment: .leading)
        .padding(.top, 10)
    }
}

/// Turn On MCP Connections (docs/connect-methods.md §4): what it costs and
/// what bounds it, a box to tick, then Face ID (the next root cert says so).
/// Asked from Connect Your Agent, it goes back there, to MCP.
struct McpOnSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let thenConnect: Bool
    @State private var understood = false
    @State private var busy = false

    var body: some View {
        let server = mcpServerName(model.status)
        VStack(spacing: 0) {
            Text("Turn On MCP Connections?").font(.title2.bold())
            Text("Cloud apps such as ChatGPT and Claude connect only through MCP. An MCP connection’s key is held by \(server), not by the agent.")
                .font(.subheadline).foregroundStyle(.secondary)
                .frame(maxWidth: .infinity, alignment: .leading).padding(.top, 14)
            Text("If \(server) is compromised, an attacker can act as your MCP connections: read and write files and run commands in the projects you approved for them, and read those tasks.")
                .font(.subheadline)
                .padding(12).frame(maxWidth: .infinity, alignment: .leading)
                .background(.orange.opacity(0.14), in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                .padding(.top, 12)
                .accessibilityIdentifier("mcp-risk")
            Text("You still approve each connection, which expires after 30 days. You can turn this off at any time: every MCP connection is then disconnected. CLI connections are end-to-end encrypted and zero trust, and are not affected.")
                .font(.footnote).foregroundStyle(.secondary)
                .frame(maxWidth: .infinity, alignment: .leading).padding(.top, 12)
            Toggle(isOn: $understood) {
                Text("I understand: once on, these connections are only as safe as \(server).").font(.subheadline)
            }
            .padding(.top, 16)
            .accessibilityIdentifier("mcp-understood")
            CardButton(title: "Turn On", systemImage: "lock") {
                busy = true
                Task {
                    let ok = await model.setMCPAllowed(true)
                    busy = false
                    if ok { model.sheet = thenConnect ? .connectAgent(mcp: true) : nil }
                }
            }
            .disabled(!understood || busy)
            .padding(.top, 18)
            .accessibilityIdentifier("mcp-on")
        }
        .padding(.horizontal, 26).padding(.top, 44).padding(.bottom, 12)
        .overlay(alignment: .topTrailing) {
            CardCloseButton { model.sheet = thenConnect ? .connectAgent(mcp: true) : nil }.padding(16)
        }
        .fittedSheet()
    }
}

/// What the owner sends an agent to connect it with the CLI. It is whole in
/// itself (the install command, the connection address, the verification
/// code to compare), on the official service too: nothing in it is read from
/// a server, which is what makes this way zero trust
/// (docs/connect-methods.md §1.2).
func connectMessage(_ status: StatusResponse, agent: String) -> String {
    return String(localized: """
        Please connect yourself to my computer (Hermesh):
        1. Install: curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh -s -- --cli
        2. Sign in: ~/.local/bin/hermesh auth login \(status.connectAddress) --name "\(agent)"
        3. Tell me the verification code shown on screen. Once I confirm it on my iPhone, you’re ready.
        Then use hermesh project list to see the projects you can use, hermesh session start --project <project> --prompt "…" to start working, and hermesh --help for every command.
        If you can’t run commands, or can’t keep what you install for next time, tell me instead of connecting another way.
        """)
}

/// What the owner sends an agent that adds the MCP server itself: the
/// official service's page for agents, or an own server's address.
func mcpMessage(_ status: StatusResponse, agent: String) -> String {
    if status.hosted, let url = URL(string: status.consoleURL), let scheme = url.scheme, let host = url.host {
        let page = "\(scheme)://\(host)\(url.port.map { ":\($0)" } ?? "")/connect/mcp"
        return String(localized: "Connect to Hermesh over MCP: follow \(page). Your name in Hermesh is “\(agent)”.")
    }
    return String(localized: "Connect to Hermesh over MCP: add the MCP server \(status.mcpURL) and name the connector Hermesh. Your name in Hermesh is “\(agent)”.")
}

/// Add a machine: its system as three tiles, then how: the app (a Mac or a
/// Windows PC, which then signs in to this account or joins this server) or
/// the command to run there (Linux has only this; send it to the Mac by
/// AirDrop), install.sh's or install.ps1's in PowerShell; the steps numbered
/// in one card. What it waits for, and typing a pairing code instead, at the
/// bottom; with a code to scan, "Can't Scan?" offers both other ways.
struct AddMachineSheet: View {
    enum System: Hashable, CaseIterable { case mac, windows, linux }

    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var forThisPhone = false
    @State private var system = System.mac
    @State private var app = true

    static let install = "curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh"
    static let installScript = "https://github.com/hermeshai/hermesh/releases/latest/download/install.ps1"
    /// Where that Mac or PC gets the app: the site picks the build for it.
    static let download = "hermesh.io/download"
    private var windows: Bool { system == .windows }
    private var viaApp: Bool { app && system != .linux }
    /// The command with a code to scan: on the official service, from another computer.
    private var scans: Bool { !viaApp && model.status.hosted && !forThisPhone }
    private var install: String { windows ? "irm \(Self.installScript) | iex" : Self.install }
    /// The command with this account's address in it: the machine's request
    /// comes here by itself, to compare its verification code.
    private var pinned: String {
        windows ? "& ([scriptblock]::Create((irm \(Self.installScript)))) \(model.status.connectAddress)" : Self.install + " -s -- \(model.status.connectAddress)"
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Add a Machine").font(.title2.bold()).frame(maxWidth: .infinity).padding(.bottom, 8)
            systems
            Picker("How to install", selection: Binding(get: { viaApp }, set: { app = $0; forThisPhone = false })) {
                Text("Install the App").tag(true)
                Text("Terminal Command").tag(false)
            }
            .pickerStyle(.segmented)
            .disabled(system == .linux)
            Group {
                if system == .linux {
                    Text("Linux has no app: install it with the command.") + Text(verbatim: " ") + Text("Agents use Claude Code and Codex on it.")
                } else {
                    Text("Agents use Claude Code and Codex on it.")
                }
            }
            .font(.footnote).foregroundStyle(.secondary).padding(.horizontal, 4)
            steps
                .padding(16)
                .background(.fill.tertiary, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
            if !scans {
                HStack(spacing: 12) {
                    waiting
                    Spacer(minLength: 8)
                    Button("Enter a Pairing Code") { model.sheet = .enterCode }.font(.subheadline)
                }
                .padding(.horizontal, 4).padding(.top, 4)
            }
        }
        .padding(.horizontal, 20).padding(.top, 44).padding(.bottom, 12)
        .animation(.smooth(duration: 0.25), value: system)
        .animation(.smooth(duration: 0.25), value: viaApp)
        .overlay(alignment: .topTrailing) { CardCloseButton { dismiss() }.padding(16) }
        .fittedSheet()
    }

    /// That machine's system, as three tiles: Mac, Windows and Linux.
    private var systems: some View {
        HStack(spacing: 10) {
            ForEach(System.allCases, id: \.self) { s in
                let on = system == s
                Button {
                    system = s
                    forThisPhone = false
                } label: {
                    VStack(spacing: 8) {
                        Group {
                            switch s {
                            case .mac: Image(systemName: "apple.logo").font(.system(size: 22))
                            case .windows: WindowsLogo().frame(width: 19, height: 19)
                            case .linux: Image(systemName: "apple.terminal").font(.system(size: 20))
                            }
                        }
                        .frame(height: 24)
                        Text(verbatim: name(s)).font(.subheadline)
                    }
                    .frame(maxWidth: .infinity).frame(height: 78)
                    .foregroundStyle(on ? .primary : .secondary)
                    .background(on ? AnyShapeStyle(.fill.secondary) : AnyShapeStyle(.fill.tertiary),
                                in: RoundedRectangle(cornerRadius: 18, style: .continuous))
                    .overlay {
                        if on { RoundedRectangle(cornerRadius: 18, style: .continuous).strokeBorder(.primary.opacity(0.5), lineWidth: 1.5) }
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(on ? .isSelected : [])
                .accessibilityIdentifier("system-\(name(s))")
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("That machine’s system")
    }

    private func name(_ s: System) -> String {
        switch s {
        case .mac: "Mac"
        case .windows: "Windows"
        case .linux: "Linux"
        }
    }

    /// The steps, numbered, in one card.
    @ViewBuilder private var steps: some View {
        VStack(alignment: .leading, spacing: 18) {
            if viaApp {
                step(1, windows ? "On that PC, open" : "On that Mac, open") { link(Self.download, copy: "https://\(Self.download)") }
                if model.status.hosted {
                    step(2, "Install it, open it, and sign in with the same account")
                } else {
                    step(2, "Install it, open it, and join") { link(model.status.connectAddress, copy: model.status.connectAddress) }
                }
            } else if scans {
                step(1, "On that machine, run") {
                    command(install, footer: windows ? "In PowerShell, as the user you code as. It shows a code." : "As the user you code as. It shows a code.")
                }
                step(2, "Scan the code it shows") {
                    Button {
                        model.sheet = .scan
                    } label: {
                        Label("Scan the Code", systemImage: "qrcode.viewfinder").frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.glassProminent).controlSize(.large)
                    .accessibilityIdentifier("scan")
                    Menu("Can’t Scan?") {
                        Button("Enter a Pairing Code", systemImage: "keyboard") { model.sheet = .enterCode }
                        Button("Install from a Terminal on This iPhone", systemImage: "apple.terminal") { forThisPhone = true }
                    }
                    .font(.footnote)
                    .frame(maxWidth: .infinity)
                    .accessibilityIdentifier("cant-scan")
                }
            } else {
                step(1, "On that machine, run") {
                    command(pinned, footer: forThisPhone
                        ? "With nothing to scan: its request comes here by itself. Compare the verification code."
                        : windows
                        ? "In PowerShell, as the user you code as on that PC (Windows 10 or later). It installs Hermesh, runs it in the background, and shows a verification code."
                        : "As the user you code as on that machine. It installs Hermesh, runs it in the background, and shows a verification code.")
                }
                step(2, "Approve it here")
            }
        }
    }

    private func step(_ n: Int, _ title: LocalizedStringKey) -> some View {
        step(n, title) { EmptyView() }
    }

    private func step(_ n: Int, _ title: LocalizedStringKey, @ViewBuilder content: () -> some View) -> some View {
        HStack(alignment: .top, spacing: 12) {
            Text(verbatim: "\(n)").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                .frame(width: 22, height: 22)
                .background(Color(.tertiarySystemFill), in: .circle)
            VStack(alignment: .leading, spacing: 10) {
                Text(title).font(.subheadline).frame(minHeight: 22)
                content()
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    /// An address to open or join there, with Copy and Send.
    private func link(_ text: String, copy: String) -> some View {
        HStack(spacing: 8) {
            Text(text).font(.subheadline.monospaced()).lineLimit(1).truncationMode(.middle).textSelection(.enabled)
                .padding(.horizontal, 12).padding(.vertical, 10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(.background, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            CopyIcons(text: copy)
        }
    }

    /// A command to run there, what to know of it, and Copy and Send.
    private func command(_ text: String, footer: LocalizedStringKey) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(text).font(.footnote.monospaced()).textSelection(.enabled)
                .padding(12).frame(maxWidth: .infinity, alignment: .leading)
                .background(.background, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            HStack(alignment: .top, spacing: 8) {
                Text(footer).font(.footnote).foregroundStyle(.secondary)
                Spacer(minLength: 0)
                CopyIcons(text: text)
            }
        }
    }

    @ViewBuilder private var waiting: some View {
        // The app joins as a machine only, or as a trusted device (which is a machine too).
        if let p = model.pairings.first(where: { $0.kind == .machine || $0.kind == .device }) {
            Button(PairingText.title(p)) { model.sheet = .pairing(p.code) }.font(.subheadline).lineLimit(2)
        } else {
            HStack(spacing: 10) {
                WaitingMark(size: 22)
                Text("Waiting for that machine to connect…").font(.subheadline).foregroundStyle(.secondary)
            }
        }
    }
}

/// Copy and Send as two small glass circles.
struct CopyIcons: View {
    @Environment(AppModel.self) private var model
    let text: String
    private let size: CGFloat = 36

    var body: some View {
        HStack(spacing: 8) {
            Button {
                UIPasteboard.general.string = text
                model.show(String(localized: "Copied"))
            } label: {
                Image(systemName: "doc.on.doc").frame(width: size, height: size).contentShape(.circle)
            }
            .glassEffect(.regular.interactive(), in: .circle)
            .accessibilityLabel("Copy")
            ShareLink(item: text) {
                Image(systemName: "square.and.arrow.up").frame(width: size, height: size).contentShape(.circle)
            }
            .glassEffect(.regular.interactive(), in: .circle)
            .accessibilityLabel("Send…")
        }
        .buttonStyle(.plain)
        .font(.subheadline)
        .foregroundStyle(.primary)
    }
}

/// The Windows logo: four panes.
private struct WindowsLogo: View {
    var body: some View {
        Grid(horizontalSpacing: 1.5, verticalSpacing: 1.5) {
            GridRow { Rectangle(); Rectangle() }
            GridRow { Rectangle(); Rectangle() }
        }
    }
}

/// The camera, reading a Hermesh code: a machine's QR in its terminal, or an
/// agent's link.
struct ScanSheet: View {
    @Environment(AppModel.self) private var model
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Group {
                if DataScannerViewController.isSupported && DataScannerViewController.isAvailable {
                    CodeScanner { text in
                        guard let code = PairingLink.code(scanned: text) else {
                            error = String(localized: "That isn’t a Hermesh code.")
                            return false
                        }
                        Haptic.success.play()
                        Task { await model.openPairingCode(code) }
                        return true
                    }
                    .ignoresSafeArea(edges: .bottom)
                    .overlay(alignment: .bottom) {
                        Text(error ?? String(localized: "Point the camera at the code in the terminal."))
                            .font(.callout).padding(.horizontal, 16).padding(.vertical, 10)
                            .glassEffect().padding(.bottom, 40)
                    }
                } else {
                    ContentUnavailableView {
                        Label("No camera to scan with", systemImage: "camera")
                    } description: {
                        Text("Allow Hermesh to use the camera in Settings, or enter the pairing code.")
                    } actions: {
                        Button("Enter the Pairing Code…") { model.sheet = .enterCode }
                    }
                }
            }
            .navigationTitle("Scan the Code")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { CloseButton() }
        }
    }
}

/// VisionKit's data scanner, for QR codes; `found` says whether to stop.
struct CodeScanner: UIViewControllerRepresentable {
    let found: (String) -> Bool

    func makeUIViewController(context: Context) -> DataScannerViewController {
        let v = DataScannerViewController(recognizedDataTypes: [.barcode(symbologies: [.qr])], qualityLevel: .balanced, isHighlightingEnabled: true)
        v.delegate = context.coordinator
        try? v.startScanning()
        return v
    }

    func updateUIViewController(_ v: DataScannerViewController, context: Context) {}

    func makeCoordinator() -> Coordinator { Coordinator(found: found) }

    final class Coordinator: NSObject, DataScannerViewControllerDelegate {
        let found: (String) -> Bool
        private var done = false
        init(found: @escaping (String) -> Bool) { self.found = found }

        func dataScanner(_ v: DataScannerViewController, didAdd items: [RecognizedItem], allItems: [RecognizedItem]) {
            for case .barcode(let b) in items {
                guard !done, let s = b.payloadStringValue else { continue }
                if found(s) {
                    done = true
                    v.stopScanning()
                }
            }
        }
    }
}

/// A pairing code from a terminal, for a machine or agent that came without
/// the connection address.
struct EnterCodeSheet: View {
    @Environment(AppModel.self) private var model
    @State private var code = ""
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            List {
                Section {
                    TextField("Pairing code", text: $code).font(.body.monospaced()).textInputAutocapitalization(.characters).autocorrectionDisabled()
                        .accessibilityIdentifier("pairing-code")
                } footer: {
                    if let error { Text(error).foregroundStyle(.red) } else if model.isDemo {
                        Text("A sample code is filled in. Tap Find to try approving a simulated machine.")
                    } else {
                        Text("The code a machine or agent shows in its terminal. Its request then opens here, to approve.")
                    }
                }
            }
            .navigationTitle("Enter a Pairing Code")
            .task {
                if code.isEmpty, let demo = model.api?.demo { code = demo.pairing(.machine) }
            }
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                CloseButton()
                ToolbarItem(placement: .confirmationAction) {
                    Button(busy ? "Finding…" : "Find") { find() }.disabled(code.isEmpty || busy)
                }
            }
        }
        .presentationDetents([.medium])
    }

    private func find() {
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                guard let p = try await model.api?.lookupPairing(code.trimmingCharacters(in: .whitespaces)) else { return }
                model.notePairing(p)
                model.sheet = .pairing(p.code)
            } catch {
                self.error = (error as? APIError)?.message ?? error.localizedDescription
            }
        }
    }
}

/// A project on a machine: a directory there, typed (the phone can't browse
/// that machine's files).
struct AddProjectSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let machineID: String
    /// Opened from a new session (docs/thread-composer.md §4.2): that session takes the project, one
    /// already there included, once it is added.
    var forSession = false
    /// The folder chosen, as the person writes it ("~/code/app").
    @State private var path = ""
    /// What its machine said of it: nil while asked, or from a machine from
    /// before ListFolders.
    @State private var folder: Hermesh_Machine_V1_ListFoldersResponse?
    @State private var inPlace = false
    /// Where new sessions' branches start; empty: the branch checked out then.
    @State private var baseRef = ""
    @State private var busy = false
    @State private var repos: [Hermesh_Machine_V1_Repo]?
    @State private var reposError: String?
    /// The folders browsed over this form, one screen each.
    @State private var browsing: [String] = []
    @State private var homeFullPath = ""
    /// A chosen folder that is no repository: how many repositories are in it (a project group's root, §3.2).
    @State private var reposInside = 0

    private var machine: Machine? { model.machines.first { $0.machineID == machineID } }
    private var onMac: Bool { machine?.status.platform.hasPrefix("darwin") ?? false }
    /// The project the chosen folder already is.
    private var existing: Project? {
        guard let full = folder?.fullPath, !full.isEmpty else { return nil }
        return model.projects.first { $0.machineID == machineID && $0.path == full }
    }
    /// What agents call the project: the folder's name, made to fit a
    /// project's, numbered when another project of this machine has it.
    private var name: String {
        if let existing { return existing.projectID }
        let names = Set(model.projects.filter { $0.machineID == machineID }.map(\.projectID))
        let base = projectID(folderName(path))
        var n = base, i = 2
        while names.contains(n) {
            n = "\(base)-\(i)"
            i += 1
        }
        return n
    }
    /// Whether the folder is a git repository; nil when its machine couldn't say.
    private var isRepo: Bool? { folder.map(\.repo) ?? (repos?.contains { $0.path == path } == true ? true : nil) }
    private var canAdd: Bool {
        !path.isEmpty && (existing == nil || forSession) && (machine?.online ?? false)
    }

    var body: some View {
        NavigationStack(path: $browsing) {
            List {
                if !(machine?.online ?? false) {
                    Section {
                        Label("Choose a Folder", systemImage: "folder").foregroundStyle(.secondary)
                    } footer: {
                        Text("\(model.machineName(machineID)) is offline. Once it’s back, you can browse its folders and add a project.")
                    }
                } else if path.isEmpty {
                    recent
                } else {
                    chosen
                    if isRepo == false && existing == nil && reposInside >= 2 { makeGroup }
                    if isRepo != false && existing == nil { workspace }
                }
            }
            .navigationTitle("Add a Project")
            .navigationSubtitle(model.machineName(machineID))
            .navigationBarTitleDisplayMode(.inline)
            .navigationDestination(for: String.self) { p in
                FolderBrowser(machineID: machineID, path: p, browsing: $browsing, homeFullPath: $homeFullPath) { choose($0, listing: $1) }
            }
            .task {
                do {
                    repos = try await model.api?.repos(machine: machineID)
                } catch {
                    reposError = error.localizedDescription
                }
            }
            .toolbar {
                CloseButton()
                ToolbarItem(placement: .confirmationAction) {
                    if busy {
                        ProgressView()
                    } else {
                        Button("Add", systemImage: "checkmark", role: .confirm) { add() }.disabled(!canAdd)
                            .accessibilityIdentifier("add-project-confirm")
                    }
                }
            }
        }
    }

    /// Before a folder is chosen: the machine's newest repositories, one tap
    /// each, and its folders to browse.
    private var recentRepos: [Hermesh_Machine_V1_Repo]? {
        let added = Set(model.projects.filter { $0.machineID == machineID }.map(\.path))
        return repos?.filter { !added.contains($0.path) }
    }

    private var recent: some View {
        Section {
            if let recentRepos {
                ForEach(recentRepos.prefix(5), id: \.path) { r in
                    Button { choose(r.path) } label: {
                        FolderLabel(name: folderName(r.path), detail: ([r.path, r.branch] + (r.hasLastCommit ? [agoText(r.lastCommit.date, now: model.now)] : [])).filter { !$0.isEmpty }.joined(separator: " · "), repo: true)
                    }
                    .tint(.primary)
                    .accessibilityIdentifier("repo-\(r.path)")
                }
            } else if reposError == nil {
                HStack(spacing: 10) {
                    ProgressView()
                    Text("Looking for repositories…").foregroundStyle(.secondary)
                }
            }
            NavigationLink(value: "~") {
                Label("Browse Other Folders…", systemImage: "folder")
            }
            .accessibilityIdentifier("browse-folders")
            if machine?.can(.groups) == true {
                Button { model.sheet = .addGroup(machineID, forSession: forSession) } label: {
                    Label("New Project Group…", systemImage: "square.stack.3d.up")
                }
                .accessibilityIdentifier("add-group")
            }
        } header: {
            if recentRepos?.isEmpty == false { Text("Recent Repositories") }
        } footer: {
            VStack(alignment: .leading, spacing: 6) {
                if let reposError { Text("Couldn’t list its repositories: \(reposError)") }
                Text("A project is a directory agents can work in. Then choose in each grant which projects it can use.")
                if onMac && repos != nil { Text("Repositories in folders macOS protects, such as Documents, aren’t listed: browse to them.") }
            }
        }
    }

    private var chosen: some View {
        Section {
            NavigationLink(value: parentFolder(path)) {
                FolderLabel(name: folderName(path), detail: path, repo: isRepo == true, large: true)
            }
            .accessibilityIdentifier("chosen-folder")
        } header: {
            Text("Folder")
        } footer: {
            if let existing {
                if forSession {
                    Text("Already the project “\(existing.projectID)”: the new session uses it.")
                } else {
                    Text("“\(existing.projectID)” is already a project here.")
                }
            } else {
                VStack(alignment: .leading, spacing: 6) {
                    let base = projectID(folderName(path))
                    if name != base {
                        Text("Agents call it “\(name)”: another project here is called “\(base)”.")
                    } else if name != folderName(path) {
                        Text("Agents call it “\(name)”.")
                    }
                    if isRepo == false { Text("Not a git repository: agents change the files in this folder directly.") }
                    reach
                }
            }
        }
    }

    /// Which grants could use the project once it's added, without anyone signing anything (§3.2): said, not stopped.
    @ViewBuilder private var reach: some View {
        let reaching = grantsReaching(model.clients, machineID: machineID, projectID: name)
        let all = reaching.filter(\.all).map(\.client.label)
        let named = reaching.filter { !$0.all }.map(\.client.label)
        if !all.isEmpty { Text("\(all.formatted()) may use every project on this machine, so this one too once it’s added.").accessibilityIdentifier("add-project-reach") }
        if !named.isEmpty { Text("\(named.formatted()) may use a project called “\(name)”, so this folder too once it’s added.").accessibilityIdentifier("add-project-reach") }
    }

    /// A folder holding several repositories, offered as a project group of them.
    private var makeGroup: some View {
        Section {
            Button { model.sheet = .addGroup(machineID, root: folder?.fullPath.isEmpty == false ? folder!.fullPath : path, forSession: forSession) } label: {
                Label("Make It a Project Group…", systemImage: "square.stack.3d.up")
            }
            .accessibilityIdentifier("add-project-make-group")
        } footer: {
            Text("It holds \(reposInside) Git repositories: as a project group, a session works in them together.")
        }
    }

    private var workspace: some View {
        Section("How Agents Work") {
            choice(false, "Separate worktree", "Each session gets its own branch; the files you’re changing are left alone")
            choice(true, "In place", "Agents change this folder directly, as if you worked in it yourself")
            if !inPlace, let folder, folder.repo {
                Picker("New Branches From", selection: $baseRef) {
                    Text("Current branch (\(folder.branch))").tag("")
                    ForEach(folder.branches, id: \.self) { Text($0).tag($0) }
                }
                .pickerStyle(.menu)
                .accessibilityIdentifier("base-branch")
            }
        }
    }

    private func choice(_ value: Bool, _ title: LocalizedStringKey, _ detail: LocalizedStringKey) -> some View {
        Button { inPlace = value } label: {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).foregroundStyle(.primary)
                    Text(detail).font(.footnote).foregroundStyle(.secondary)
                }
                Spacer()
                if inPlace == value { Image(systemName: "checkmark").fontWeight(.semibold).foregroundStyle(Color.accentColor) }
            }
            .contentShape(Rectangle())
        }
        .tint(.primary)
        .accessibilityAddTraits(inPlace == value ? .isSelected : [])
        .accessibilityIdentifier(value ? "workspace-in-place" : "workspace-worktree")
    }

    /// Takes a folder, with what its machine said of it, or asks.
    private func choose(_ p: String, listing: Hermesh_Machine_V1_ListFoldersResponse? = nil) {
        let clean = listing?.path ?? normalizeBrowserPath(p)
        path = clean
        folder = nil
        inPlace = false
        baseRef = ""
        reposInside = 0
        browsing = []
        if let listing { return describe(listing) }
        Task {
            if let l = try? await model.api?.folders(machine: machineID, path: clean), path == l.path { describe(l) }
        }
    }

    private func describe(_ listing: Hermesh_Machine_V1_ListFoldersResponse) {
        folder = listing
        inPlace = !listing.repo
        guard !listing.repo, machine?.can(.root) == true else { return }
        let at = listing.path
        Task {
            if let r = try? await model.api?.repos(machine: machineID, under: listing.fullPath.isEmpty ? at : listing.fullPath), path == at { reposInside = r.count }
        }
    }

    private func projectID(_ folder: String) -> String {
        let s = folder.lowercased().map { c in c.isLetter && c.isASCII || c.isNumber && c.isASCII || "._-".contains(c) ? String(c) : "-" }.joined()
        let t = s.drop { "-._".contains($0) }
        return t.isEmpty ? "project" : String(t.prefix(60))
    }

    private func add() {
        let name = name
        busy = true
        Task {
            defer { busy = false }
            do {
                if let existing, forSession {
                    model.addedProject = AddedProject(machineID: machineID, projectID: existing.projectID, worktree: projectWorktree(existing, remembered: SessionChoices.worktree(machine: machineID, project: existing.projectID)))
                } else {
                    var r = Hermesh_Local_V1_AddProjectRequest()
                    r.machineID = machineID
                    r.projectID = name
                    r.path = folder?.fullPath.isEmpty == false ? folder!.fullPath : path
                    r.workspace = inPlace ? .inPlace : .worktree
                    r.defaultBaseRef = inPlace ? "" : baseRef
                    try await model.addProject(r)
                    model.show(String(localized: "Added project “\(name)”"))
                    if forSession { model.addedProject = AddedProject(machineID: machineID, projectID: name, worktree: !inPlace) }
                }
                dismiss()
            } catch {
                model.report(error)
            }
        }
    }
}

/// Another trusted device, so this iPhone is not the only one that can
/// approve: on it, Hermesh joins this account, and its request comes here.
struct AddDeviceSheet: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        NavigationStack {
            List {
                Section {
                } footer: {
                    Text("Another iPhone or a Mac can approve too. If you lose this iPhone, it keeps your machines and agents working.")
                }
                Section {
                    if model.status.hosted {
                        Text("Install Hermesh on it and sign in with the same account.")
                    } else {
                        Text("Install Hermesh on it, choose Use Your Own Server…, and type this connection address:")
                        MonoBox(text: model.status.connectAddress)
                        CopyShareButtons(text: model.status.connectAddress, shareTitle: "Send…")
                            .listRowBackground(Color.clear).listRowInsets(EdgeInsets())
                    }
                } header: {
                    Text("1. On the other device")
                }
                Section {
                    if let p = model.pairings.first(where: { $0.kind == .device }) {
                        Button(PairingText.title(p)) { model.sheet = .pairing(p.code) }
                    } else {
                        HStack(spacing: 10) {
                            WaitingMark(size: 22)
                            Text("Waiting for its request…").foregroundStyle(.secondary)
                        }
                    }
                } header: {
                    Text("2. Approve it here")
                } footer: {
                    Text("Compare the code it shows, then type the two digits this iPhone shows on it.")
                }
            }
            .navigationTitle("Add a Trusted Device")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { CloseButton() }
        }
    }
}
