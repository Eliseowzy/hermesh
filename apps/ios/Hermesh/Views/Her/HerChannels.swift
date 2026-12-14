import CoreImage.CIFilterBuiltins
import HermeshHer
import HermeshKit
import HermeshProto
import HermeshSessions
import SwiftUI

// Her's chat channels (docs/her-channels.md §4.6, docs/her-channels-demo.html), as the Mac's channel pages: the
// accounts and what can be added; adding Feishu by a scan, Telegram by a token, Lark or a Feishu app by hand; one
// account with its places; one place with whether Her replies there and who asked. Nothing is pushed: a page open on
// them reads again every two seconds.

extension HerChat {
    /// The channels/* calls, each on a request of its own as her pages' are: hermeshd answers them, not her.
    var channels: HerChannelCalls { HerChannelCalls { [weak self] m, p in
        guard let self else { throw CancellationError() }
        return try await self.callAlone(m, p)
    } }
}

/// A channel's name.
func herChannelName(_ k: HerChannelKind) -> String {
    switch k {
    case .feishu: String(localized: "Feishu")
    case .lark: String(localized: "Lark")
    case .telegram: String(localized: "Telegram")
    case .weixin: String(localized: "WeChat")
    }
}

/// A channel's name inside a sentence ("in Feishu"), spaced as the language wants it.
func herChannelWithin(_ k: HerChannelKind) -> String {
    switch k {
    case .feishu: String(localized: "her.channel.in.feishu", defaultValue: "Feishu")
    case .lark: String(localized: "her.channel.in.lark", defaultValue: "Lark")
    case .telegram: String(localized: "her.channel.in.telegram", defaultValue: "Telegram")
    case .weixin: String(localized: "her.channel.in.weixin", defaultValue: "WeChat")
    }
}

/// A session's channel, when it is Her's conversation for a place on one.
extension Session {
    var channelKind: HerChannelKind? { isChannelPlace ? HerChannelKind(rawValue: herSource.channel) : nil }
}

/// A place's line in the session list: its channel and kind, and the machine.
func herPlaceLine(_ s: Session, machine: String) -> String {
    let src = s.herSource
    let channel = HerChannelKind(rawValue: src.channel).map(herChannelName) ?? src.channel
    let kind = src.placeKind == "group" ? String(localized: "Group Chat") : String(localized: "Direct Chat")
    return [channel, kind, machine].joined(separator: " · ")
}

/// A channel's mark: its app's icon, where an assistant's logo would be. Lark wears Feishu's: they are one app.
///
/// The icons (Assets.xcassets/Channels, which the desktop app and Android's sync-assets.mjs take too) are 128 pt square
/// vector tiles, full bleed, rounded where they are drawn; coordinates kept to two decimals. They are their makers'
/// trademarks, used only to name each channel:
///   feishu: the three-colour bird of open.feishu.cn's favicon-logo.svg, on white.
///   weixin: Simple Icons' wechat (CC0), white on WeChat green #07C160.
///   telegram: the plane of SVG Logos' telegram (CC0), white on Telegram blue #2AABEE.
struct ChannelMark: View {
    let kind: HerChannelKind
    var size: CGFloat = 28

    var body: some View {
        let asset = kind == .lark ? "feishu" : kind.rawValue
        Image("Channels/\(asset)").resizable().interpolation(.high)
            .frame(width: size, height: size)
            .clipShape(RoundedRectangle(cornerRadius: size * 0.26, style: .continuous))
            .overlay {
                // Feishu's white tile keeps an edge on a light page.
                RoundedRectangle(cornerRadius: size * 0.26, style: .continuous).strokeBorder(Color.primary.opacity(0.08), lineWidth: 0.5)
            }
            .accessibilityElement()
            .accessibilityLabel(Text(herChannelName(kind)))
    }
}

/// A session's logo: its channel's mark for a chat place's conversation, else its agent's.
struct SessionLogo: View {
    let session: Session
    var size: CGFloat = 28
    var paused = false

    var body: some View {
        if let kind = session.channelKind { ChannelMark(kind: kind, size: size) } else { AgentLogo(id: session.agent, size: size, paused: paused) }
    }
}

/// How an account stands, in a line: its handle where wanted, its state, and its places once it works.
private func herAccountLine(_ a: HerChannelAccount, handle: Bool) -> String {
    let look = a.look
    let state: String = switch look {
    case .claim: String(localized: "Waiting to Be Claimed")
    case .unauthorized: String(localized: "Credentials No Longer Valid")
    case .failed(let why): why ?? String(localized: "Can’t Connect")
    case .connected: String(localized: "Connected")
    case .connecting: String(localized: "Connecting…")
    }
    var parts = [state]
    if handle, let u = a.username { parts.insert("@\(u)", at: 0) }
    if a.claimed && !look.warns { parts.append(String(localized: "\(a.places) places")) }
    return parts.joined(separator: " · ")
}

/// Reads again every two seconds while the page is open.
private struct HerPolls: ViewModifier {
    var every: Duration = .seconds(2)
    let read: () async -> Void

    func body(content: Content) -> some View {
        content.task {
            while !Task.isCancelled {
                await read()
                try? await Task.sleep(for: every)
            }
        }
    }
}

// MARK: - The channels

struct HerChannelsPage: View {
    var body: some View {
        HerEnvironmentPage { chat, machine in HerChannelsList(chat: chat, machine: machine) }
            .navigationTitle("Channels")
    }
}

private struct HerChannelsList: View {
    @Environment(AppModel.self) private var model
    let chat: HerChat
    let machine: HerMachine
    @State private var channels: HerChannels?
    @State private var failed: String?

    var body: some View {
        List {
            if let channels {
                let some = !channels.accounts.isEmpty
                if some {
                    Section {
                        ForEach(channels.accounts) { a in
                            Button { model.path.append(.herChannelAccount(a.id)) } label: { HerAccountRow(a: a) }
                                .accessibilityIdentifier("her-channel-\(a.id)")
                        }
                    } header: {
                        Text("Connected")
                    }
                }
                Section {
                    offer(.weixin, title: herChannelName(.weixin), note: String(localized: "Scan a QR code with WeChat to chat with Her there"), add: "weixin")
                    offer(.feishu, title: herChannelName(.feishu), note: String(localized: "Scan a QR code to create the app in one step"), add: "feishu")
                    offer(.telegram, title: herChannelName(.telegram), note: String(localized: "Enter a bot token from @BotFather"), add: "telegram")
                    offer(.lark, title: String(localized: "Lark (International)"), note: String(localized: "Create an app in the developer console, then enter it here"), add: "lark")
                } header: {
                    if some { Text("Available") }
                } footer: {
                    VStack(alignment: .leading, spacing: 8) {
                        if some { Text("A channel can be connected more than once, such as Feishu for two companies.") }
                        Text("Feishu’s, Telegram’s and WeChat’s servers handle the content of these conversations, unlike end-to-end encrypted conversations in Hermesh. App credentials are stored on \(machine.machineName) and never pass through Hermesh’s servers.")
                    }
                }
                if !some {
                    Section {} header: {
                        Text("Once connected, you can talk with Her in Feishu or Telegram, and add her to groups, where anyone can @ her with a question.")
                            .font(.subheadline).foregroundStyle(.secondary).textCase(nil)
                    }
                }
            } else if let failed {
                Section { Text(failed).foregroundStyle(.secondary) }
            } else {
                Section { HStack { Spacer(); ProgressView(); Spacer() } }
            }
        }
        .modifier(HerPolls { await load() })
    }

    private func offer(_ kind: HerChannelKind, title: String, note: String, add: String) -> some View {
        Button { model.path.append(.herChannelAdd(add)) } label: {
            HStack(spacing: 12) {
                ChannelMark(kind: kind, size: 30)
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).foregroundStyle(Color.primary)
                    Text(note).font(.footnote).foregroundStyle(Color.secondary)
                }
                Spacer(minLength: 8)
                Text("Connect").foregroundStyle(Color.accentColor)
            }
        }
        .accessibilityIdentifier("her-channel-add-\(add)")
    }

    private func load() async {
        do {
            channels = try await chat.channels.list()
            failed = nil
        } catch {
            if channels == nil { failed = error.localizedDescription }
        }
    }
}

private struct HerAccountRow: View {
    let a: HerChannelAccount

    var body: some View {
        HStack(spacing: 12) {
            ChannelMark(kind: a.kind, size: 30)
            VStack(alignment: .leading, spacing: 2) {
                Text(herChannelName(a.kind)).foregroundStyle(Color.primary)
                Text(herAccountLine(a, handle: true)).font(.footnote).foregroundStyle(a.look.warns ? Color.orange : Color.secondary).lineLimit(2)
            }
            Spacer(minLength: 8)
            Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(Color(.tertiaryLabel))
        }
        .accessibilityElement(children: .combine)
    }
}

// MARK: - Adding one

struct HerChannelAddPage: View {
    /// "weixin", "feishu", "telegram", "lark" or "feishuByHand".
    let channel: String

    var body: some View {
        HerEnvironmentPage { chat, machine in
            switch channel {
            case "weixin": HerChannelWeixinScan(chat: chat, machine: machine)
            case "feishu": HerChannelScan(chat: chat, machine: machine)
            case "telegram": HerChannelToken(chat: chat, machine: machine)
            default: HerChannelByHand(chat: chat, machine: machine, kind: channel == "lark" ? .lark : .feishu)
            }
        }
        .navigationTitle(title)
        .navigationBarTitleDisplayMode(.inline)
    }

    private var title: String {
        switch channel {
        case "weixin": String(localized: "Connect WeChat")
        case "telegram": String(localized: "Connect Telegram")
        case "lark": String(localized: "Connect Lark")
        default: String(localized: "Connect Feishu")
        }
    }
}

/// Numbered steps, as the prototype writes them.
private struct HerSteps: View {
    let items: [String]

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            ForEach(Array(items.enumerated()), id: \.element) { i, s in
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    Text(verbatim: "\(i + 1)").font(.footnote.weight(.semibold)).foregroundStyle(.secondary)
                        .frame(width: 20, height: 20).background(Color(.tertiarySystemFill), in: Circle())
                    Text(s).fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .padding(.vertical, 4)
    }
}

/// A QR code of a text, black on white.
private struct HerQRCode: View {
    let text: String

    private var image: CGImage? {
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data(text.utf8)
        guard let out = filter.outputImage else { return nil }
        return CIContext().createCGImage(out, from: out.extent)
    }

    var body: some View {
        if let image {
            Image(decorative: image, scale: 1).interpolation(.none).resizable().scaledToFit()
                .padding(10).background(.white, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        }
    }
}

/// Feishu by QR: the scanner's Feishu makes the app, and the scanner owns it (§4.1).
private struct HerChannelScan: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openURL) private var openURL
    let chat: HerChat
    let machine: HerMachine
    @State private var reg: (id: String, url: String)?
    @State private var state: HerRegistration?
    @State private var failed: String?
    @State private var attempt = 0

    var body: some View {
        Group {
            if let id = state?.accountID, state?.state == "connected" {
                HerChannelMade(chat: chat, machine: machine, id: id)
            } else if failed != nil || state?.state == "failed" {
                ended(String(localized: "Couldn’t Create the App"), note: failed ?? state?.error)
            } else if state?.state == "expired" {
                ended(String(localized: "The QR Code Has Expired"))
            } else if state?.state == "denied" {
                ended(String(localized: "Cancelled in Feishu"))
            } else {
                waiting
            }
        }
        .task(id: attempt) { await run() }
    }

    private var waiting: some View {
        List {
            Section {
                VStack(spacing: 14) {
                    Group {
                        if let reg { HerQRCode(text: reg.url) } else { ProgressView() }
                    }
                    .frame(width: 180, height: 180)
                    .accessibilityIdentifier("her-channel-qr")
                    Text("Scan with Feishu").font(.title3.weight(.semibold))
                }
                .frame(maxWidth: .infinity).padding(.vertical, 8)
                HerSteps(items: [String(localized: "Feishu creates an app named “Her”, used only to send and receive Her’s messages."),
                                 String(localized: "Whoever scans becomes Her’s owner in Feishu."),
                                 String(localized: "Nothing to set up in the Feishu developer console.")])
            }
            Section {
                Button { if let reg, let u = URL(string: reg.url) { openURL(u) } } label: {
                    Text("Open in Feishu").frame(maxWidth: .infinity)
                }
                .disabled(reg == nil)
                .accessibilityIdentifier("her-channel-open")
            } footer: {
                VStack(spacing: 6) {
                    Text("Or scan the code with Feishu on another device")
                    HStack(spacing: 6) {
                        Text("The code is valid for 1 hour · Waiting for a scan")
                        ProgressView().controlSize(.mini)
                    }
                }
                .frame(maxWidth: .infinity)
            }
            Section {
                Button("Already have a Feishu app? Enter it by hand") { model.path.append(.herChannelAdd("feishuByHand")) }
                    .accessibilityIdentifier("her-channel-by-hand")
            } footer: {
                Text("Feishu’s, Telegram’s and WeChat’s servers handle the content of these conversations, unlike end-to-end encrypted conversations in Hermesh. App credentials are stored on \(machine.machineName) and never pass through Hermesh’s servers.")
            }
        }
    }

    private func ended(_ title: String, note: String? = nil) -> some View {
        VStack(spacing: 12) {
            Text(title).font(.title3.weight(.semibold))
            if let note { Text(note).font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center) }
            Button("Get a New Code") { attempt += 1 }
                .buttonStyle(.borderedProminent).controlSize(.large)
        }
        .padding(24)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Color(.systemGroupedBackground))
    }

    /// Asks for a code, then reads how it stands until it ends; one left while waiting is cancelled.
    private func run() async {
        reg = nil
        state = nil
        failed = nil
        let calls = chat.channels
        let started: (id: String, url: String)
        do {
            started = try await calls.register(.feishu)
        } catch {
            if !Task.isCancelled { failed = error.localizedDescription }
            return
        }
        reg = started
        while !Task.isCancelled {
            if let s = try? await calls.registration(started.id) {
                state = s
                if s.state != "waiting" { return }
            }
            try? await Task.sleep(for: .seconds(2))
        }
        // The page is gone while it waits: a scan nobody waits for ends on its own within the hour.
        Task { try? await calls.cancelRegistration(started.id) }
    }
}

/// WeChat by QR: the scanner confirms on the phone (and types the digits WeChat shows, when it asks), and the bot is
/// theirs at once; their chat with it is Her's main conversation.
private struct HerChannelWeixinScan: View {
    let chat: HerChat
    let machine: HerMachine
    @State private var reg: (id: String, url: String)?
    @State private var state: HerRegistration?
    @State private var failed: String?
    @State private var attempt = 0
    @State private var code = ""
    @State private var sending = false
    @FocusState private var typing: Bool

    var body: some View {
        Group {
            if let id = state?.accountID, state?.state == "connected" {
                HerChannelMade(chat: chat, machine: machine, id: id)
            } else if failed != nil || state?.state == "failed" || state?.state == "blocked" {
                ended(String(localized: "Couldn’t Connect WeChat"),
                      note: state?.state == "blocked" ? String(localized: "Too many wrong digits. Get a new code.") : failed ?? state?.error)
            } else if state?.state == "expired" {
                ended(String(localized: "The QR Code Has Expired"))
            } else if state?.state == "need_code" || state?.state == "bad_code" {
                digits(wrong: state?.state == "bad_code")
            } else {
                waiting
            }
        }
        .task(id: attempt) { await run() }
    }

    private var waiting: some View {
        let scanned = state?.state == "scanned"
        return List {
            Section {
                VStack(spacing: 14) {
                    Group {
                        if let url = state?.url ?? reg?.url { HerQRCode(text: url) } else { ProgressView() }
                    }
                    .frame(width: 180, height: 180)
                    .accessibilityIdentifier("her-channel-qr")
                    Text(scanned ? String(localized: "Scanned") : String(localized: "Scan with WeChat")).font(.title3.weight(.semibold))
                }
                .frame(maxWidth: .infinity).padding(.vertical, 8)
                HerSteps(items: [String(localized: "Scan the code above with WeChat on your phone, then confirm on the phone."),
                                 String(localized: "Whoever scans becomes Her’s owner in WeChat; your WeChat chat with Her is the main conversation here."),
                                 String(localized: "In WeChat, Her chats one to one and can’t be added to groups.")])
            } footer: {
                VStack(spacing: 10) {
                    HStack(spacing: 6) {
                        Text(scanned ? String(localized: "Confirm in WeChat on your phone") : String(localized: "The QR code is valid for 5 minutes · Waiting for a scan"))
                        ProgressView().controlSize(.mini)
                    }
                    .frame(maxWidth: .infinity)
                    .accessibilityElement(children: .combine)
                    .accessibilityIdentifier("her-channel-wx-state")
                    Text("Feishu’s, Telegram’s and WeChat’s servers handle the content of these conversations, unlike end-to-end encrypted conversations in Hermesh. App credentials are stored on \(machine.machineName) and never pass through Hermesh’s servers.")
                }
            }
        }
    }

    private func digits(wrong: Bool) -> some View {
        List {
            Section {
                VStack(spacing: 10) {
                    Text("Enter the Digits on Your Phone").font(.title3.weight(.semibold))
                    Text(wrong ? String(localized: "Those digits are wrong. Check your phone and enter them again.") : String(localized: "WeChat on your phone shows a few digits. Enter them here."))
                        .font(.subheadline).foregroundStyle(wrong ? Color.orange : Color.secondary).multilineTextAlignment(.center)
                }
                .frame(maxWidth: .infinity).padding(.vertical, 8)
                TextField("Enter the Digits on Your Phone", text: $code, prompt: Text(verbatim: "123456"))
                    .keyboardType(.numberPad).textContentType(.oneTimeCode)
                    .font(.title2.monospacedDigit().weight(.semibold)).multilineTextAlignment(.center)
                    .focused($typing)
                    .disabled(sending)
                    .onChange(of: code) { _, v in code = String(v.filter(\.isNumber).prefix(8)) }
                    .accessibilityIdentifier("her-channel-wx-code")
            }
            Section {
                Button { send() } label: { Text("Continue").frame(maxWidth: .infinity) }
                    .disabled(code.isEmpty || sending)
                    .accessibilityIdentifier("her-channel-wx-continue")
            }
        }
        .onAppear { typing = true }
    }

    private func ended(_ title: String, note: String? = nil) -> some View {
        VStack(spacing: 12) {
            Text(title).font(.title3.weight(.semibold))
            if let note { Text(note).font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center) }
            Button("Get a New Code") { attempt += 1 }
                .buttonStyle(.borderedProminent).controlSize(.large)
        }
        .padding(24)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Color(.systemGroupedBackground))
    }

    private func send() {
        guard let reg, !code.isEmpty else { return }
        let calls = chat.channels
        let digits = code
        sending = true
        Task {
            try? await calls.registrationCode(reg.id, code: digits)
            code = ""
            sending = false
        }
    }

    /// Asks for a code, then reads how it stands every second until it ends; one left while waiting is cancelled.
    private func run() async {
        reg = nil
        state = nil
        failed = nil
        code = ""
        let calls = chat.channels
        let started: (id: String, url: String)
        do {
            started = try await calls.register(.weixin)
        } catch {
            if !Task.isCancelled { failed = error.localizedDescription }
            return
        }
        reg = started
        while !Task.isCancelled {
            if let s = try? await calls.registration(started.id) {
                state = s
                if ["connected", "expired", "blocked", "failed"].contains(s.state) { return }
            }
            try? await Task.sleep(for: .seconds(1))
        }
        // The page is gone while it waits: a sign-in nobody waits for ends on its own within minutes.
        Task { try? await calls.cancelRegistration(started.id) }
    }
}

/// Reads the accounts every two seconds: the one a page waits on.
private struct HerAccountWait<Content: View>: View {
    let chat: HerChat
    let id: String
    @ViewBuilder let content: (HerChannelAccount) -> Content
    @State private var account: HerChannelAccount?

    var body: some View {
        Group {
            if let account { content(account) } else { ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity) }
        }
        .modifier(HerPolls { if let list = try? await chat.channels.list() { account = list.accounts.first { $0.id == id } } })
    }
}

/// A scan that made an app: connected, with what comes next, or made but not working yet and why.
private struct HerChannelMade: View {
    @Environment(AppModel.self) private var model
    let chat: HerChat
    let machine: HerMachine
    let id: String

    var body: some View {
        HerAccountWait(chat: chat, id: id) { a in
            if a.problem == nil && a.state != "connected" {
                VStack(spacing: 10) {
                    ProgressView()
                    Text("Connecting…").foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if a.problem != nil {
                VStack(spacing: 12) {
                    Image(systemName: "clock").font(.system(size: 30)).foregroundStyle(.orange)
                        .frame(width: 64, height: 64).background(Color.orange.opacity(0.14), in: Circle())
                    Text("Not Ready Yet").font(.title3.weight(.semibold))
                    Text(herAccountLine(a, handle: false)).font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center)
                    Text("The app was created. Once the problem is solved (for example, an administrator approves the app), this changes to “Connected” by itself.")
                        .font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
                    Button("Later") { model.path.removeLast() }
                        .buttonStyle(.bordered).controlSize(.large)
                }
                .padding(24)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(Color(.systemGroupedBackground))
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("her-channel-not-yet")
            } else {
                HerChannelDone(kind: a.kind, note: a.kind == .weixin ? String(localized: "Send Her a message in WeChat to start.") : String(localized: "Her has sent you a message in \(herChannelWithin(a.kind)).")) {
                    model.path.removeLast()
                    model.path.append(.herChannelAccount(id))
                }
            }
        }
    }
}

/// Connected: what the owner can do next, and, once, what Her can do there (§5.5).
private struct HerChannelDone: View {
    let kind: HerChannelKind
    let note: String
    let finish: () -> Void

    var body: some View {
        List {
            Section {
                VStack(spacing: 10) {
                    Image(systemName: "checkmark").font(.system(size: 28, weight: .semibold)).foregroundStyle(.green)
                        .frame(width: 64, height: 64).background(Color.green.opacity(0.14), in: Circle())
                    Text("Connected").font(.title3.weight(.semibold))
                    Text(note).font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center)
                }
                .frame(maxWidth: .infinity).padding(.vertical, 8)
            }
            Section {
                row("Chat with Her directly", "It is the main conversation here; both sides are the same conversation")
                if kind != .weixin {
                    row("Add Her to a group", "Anyone in it can @ her with a question; each group is its own conversation")
                    row("People in those groups can chat with Her directly", "Each person is their own conversation")
                }
            } header: {
                Text("What’s Next")
            } footer: {
                if kind == .weixin {
                    Text("Her can do as much in WeChat as on this computer: read files, use your connectors and work in your projects.")
                } else {
                    Text("Her can do as much in \(herChannelWithin(kind)) as on this computer: people in a group can have her read files, use your connectors and work in your projects. Only add her to groups you trust.")
                }
            }
            Section {
                Button(action: finish) { Text("Done").frame(maxWidth: .infinity) }
                    .accessibilityIdentifier("her-channel-finish")
            }
        }
        .accessibilityIdentifier("her-channel-made")
    }

    private func row(_ title: LocalizedStringKey, _ note: LocalizedStringKey) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(title)
            Text(note).font(.footnote).foregroundStyle(.secondary)
        }
    }
}

/// Telegram: a token from @BotFather, then the owner claims the bot with a code.
private struct HerChannelToken: View {
    @Environment(AppModel.self) private var model
    let chat: HerChat
    let machine: HerMachine
    @State private var token = ""
    @State private var busy = false
    @State private var error: String?
    @State private var made: HerChannelConnected?

    var body: some View {
        if let made {
            HerChannelClaim(chat: chat, machine: machine, id: made.accountID, code: made.code)
        } else {
            List {
                Section {
                    HerSteps(items: [String(localized: "In Telegram, find @BotFather, send /newbot and name your bot as prompted."),
                                     String(localized: "Paste the token it gives you below.")])
                }
                Section {
                    SecureField("Bot token", text: $token, prompt: Text(verbatim: "123456:ABC-DEF…"))
                        .textInputAutocapitalization(.never).autocorrectionDisabled()
                        .disabled(busy)
                        .onSubmit { connect() }
                        .accessibilityIdentifier("her-channel-token")
                } header: {
                    Text("Bot token")
                } footer: {
                    if let error {
                        Text(error).foregroundStyle(.red).accessibilityIdentifier("her-channel-error")
                    } else {
                        Text("The token is stored on \(machine.machineName) and never passes through Hermesh’s servers.")
                    }
                }
                Section {
                    Button { connect() } label: {
                        HStack { Spacer(); if busy { ProgressView() } else { Text("Continue") }; Spacer() }
                    }
                    .disabled(token.trimmingCharacters(in: .whitespaces).isEmpty || busy)
                    .accessibilityIdentifier("her-channel-connect")
                }
            }
        }
    }

    private func connect() {
        let v = token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !v.isEmpty, !busy else { return }
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                made = try await chat.channels.connectTelegram(token: v)
                token = ""
            } catch {
                self.error = error.localizedDescription
            }
        }
    }
}

/// Lark, or a Feishu app the owner made: the app's credentials, set up as a scan would, then a claim.
private struct HerChannelByHand: View {
    @Environment(AppModel.self) private var model
    let chat: HerChat
    let machine: HerMachine
    let kind: HerChannelKind
    @State private var manual: HerChannelManual?
    @State private var appID = ""
    @State private var secret = ""
    @State private var busy = false
    @State private var error: String?
    @State private var made: HerChannelConnected?

    var body: some View {
        if let made {
            HerChannelClaim(chat: chat, machine: machine, id: made.accountID, code: made.code)
        } else {
            List {
                Section {
                    HerSteps(items: [String(localized: "In the \(herChannelWithin(kind)) developer console, create a custom app and enable its bot."),
                                     String(localized: "Under Permissions, batch-import the permission list below."),
                                     String(localized: "Under Events & Callbacks, choose the long connection, add the events and callbacks below, then publish a version."),
                                     String(localized: "Enter the App ID and App Secret here.")])
                }
                if let manual {
                    Section {
                        copyRow("Permission list", manual.scopes).accessibilityIdentifier("her-channel-copy-scopes")
                        copyRow("Events and callbacks", manual.events).accessibilityIdentifier("her-channel-copy-events")
                    }
                }
                Section {
                    TextField("App ID", text: $appID, prompt: Text(verbatim: "cli_…"))
                        .textInputAutocapitalization(.never).autocorrectionDisabled()
                        .accessibilityIdentifier("her-channel-app-id")
                    SecureField("App Secret", text: $secret)
                        .onSubmit { connect() }
                        .accessibilityIdentifier("her-channel-app-secret")
                } header: {
                    Text("App Credentials")
                } footer: {
                    if let error {
                        Text(error).foregroundStyle(.red).accessibilityIdentifier("her-channel-error")
                    } else {
                        Text("Stored on \(machine.machineName); they never pass through Hermesh’s servers.")
                    }
                }
                .disabled(busy)
                Section {
                    Button { connect() } label: {
                        HStack { Spacer(); if busy { ProgressView() } else { Text("Continue") }; Spacer() }
                    }
                    .disabled(appID.trimmingCharacters(in: .whitespaces).isEmpty || secret.trimmingCharacters(in: .whitespaces).isEmpty || busy)
                    .accessibilityIdentifier("her-channel-connect")
                } footer: {
                    Text("Then, as with Telegram, claim the bot by sending pair and the code.")
                }
            }
            .task { manual = (try? await chat.channels.list())?.manual }
        }
    }

    private func copyRow(_ title: LocalizedStringKey, _ text: String) -> some View {
        Button {
            UIPasteboard.general.string = text
            model.show(String(localized: "Copied"))
        } label: {
            HStack {
                Text(title).foregroundStyle(Color.primary)
                Spacer()
                Text("Copy").foregroundStyle(Color.accentColor)
            }
        }
    }

    private func connect() {
        let id = appID.trimmingCharacters(in: .whitespacesAndNewlines), s = secret.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !id.isEmpty, !s.isEmpty, !busy else { return }
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                made = try await chat.channels.connect(kind, appID: id, secret: s)
                secret = ""
            } catch {
                self.error = error.localizedDescription
            }
        }
    }
}

/// The code that makes whoever sends it the bot's owner, until someone does.
private struct HerClaimCode: View {
    @Environment(AppModel.self) private var model
    let a: HerChannelAccount
    let code: String

    var body: some View {
        let bot = a.username.map { "@\($0)" } ?? a.name
        let words = "pair \(code)"
        Section {
            VStack(spacing: 12) {
                Text("In \(herChannelWithin(a.kind)), send this to \(Text(verbatim: bot).bold())")
                    .font(.subheadline).multilineTextAlignment(.center)
                Button {
                    UIPasteboard.general.string = words
                    model.show(String(localized: "Copied"))
                } label: {
                    HStack(spacing: 10) {
                        Text(verbatim: words).font(.title3.monospaced().weight(.semibold))
                        Image(systemName: "doc.on.doc").foregroundStyle(.secondary)
                    }
                    .padding(.horizontal, 16).padding(.vertical, 10)
                    .background(Color(.tertiarySystemFill), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text(verbatim: words))
                .accessibilityHint(Text("Copy"))
                .accessibilityIdentifier("her-channel-claim-code")
                HStack(spacing: 6) {
                    Text("Valid for 1 hour · Waiting")
                    ProgressView().controlSize(.mini)
                }
                .font(.footnote).foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity).padding(.vertical, 8)
        } footer: {
            Text("Whoever sends this becomes Her’s owner in \(herChannelWithin(a.kind)). Until then, Her answers no one.")
        }
    }
}

/// A new account waiting for its owner's code; once claimed, connected.
private struct HerChannelClaim: View {
    @Environment(AppModel.self) private var model
    let chat: HerChat
    let machine: HerMachine
    let id: String
    let code: String

    var body: some View {
        HerAccountWait(chat: chat, id: id) { a in
            if a.claimed {
                HerChannelDone(kind: a.kind, note: String(localized: "\(a.username.map { "@\($0)" } ?? a.name) is now claimed by you.")) {
                    model.path.removeLast()
                    model.path.append(.herChannelAccount(id))
                }
            } else {
                List {
                    HerClaimCode(a: a, code: code)
                    Section {
                        // Leaving here before anyone claims it takes the half-made account away again.
                        Button("Cancel", role: .destructive) {
                            let calls = chat.channels
                            Task { try? await calls.remove(id) }
                            model.path.removeLast()
                        }
                        .frame(maxWidth: .infinity)
                        .accessibilityIdentifier("her-channel-cancel")
                    }
                }
            }
        }
    }
}

// MARK: - One account

struct HerChannelAccountPage: View {
    let id: String

    var body: some View {
        HerEnvironmentPage { chat, machine in HerChannelAccountList(chat: chat, machine: machine, id: id) }
            .navigationBarTitleDisplayMode(.inline)
    }
}

private struct HerChannelAccountList: View {
    @Environment(AppModel.self) private var model
    let chat: HerChat
    let machine: HerMachine
    let id: String
    @State private var account: HerChannelAccount?
    @State private var read = false
    @State private var places: [HerChannelPlace]?
    /// An account nobody claimed yet shows a fresh code: the one it was made with is not kept here.
    @State private var code: Result<String, Error>?
    @State private var removing = false

    var body: some View {
        List {
            if let a = account {
                Section {
                    HStack(spacing: 12) {
                        ChannelMark(kind: a.kind, size: 34)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(verbatim: a.username.map { "\(a.name) · @\($0)" } ?? a.name)
                            Text(herAccountLine(a, handle: false)).font(.footnote).foregroundStyle(a.look.warns ? .orange : .secondary)
                                .accessibilityIdentifier("her-channel-state")
                        }
                    }
                } footer: {
                    if a.groupPrivacy {
                        Text("Telegram’s group privacy mode is on, so @ mentions in groups don’t reach the bot. Send /setprivacy to @BotFather and choose Disable, or make it a group admin, then add it to the group again.")
                            .foregroundStyle(.orange)
                            .accessibilityIdentifier("her-channel-privacy")
                    }
                }
                if a.kind == .weixin && a.problem == "unauthorized" {
                    Section {
                        Button("Scan Again") { model.path.append(.herChannelAdd("weixin")) }
                            .accessibilityIdentifier("her-channel-rescan")
                    } footer: {
                        Text("The WeChat sign-in has expired. Scan again with the same WeChat to restore it; earlier conversations are kept.")
                    }
                }
                if !a.claimed {
                    switch code {
                    case .success(let c): HerClaimCode(a: a, code: c)
                    case .failure(let e): Section { Text(e.localizedDescription).foregroundStyle(.orange) }
                    case nil: Section { HStack { Spacer(); ProgressView(); Spacer() } }
                    }
                } else {
                    Section {
                        if let places {
                            ForEach(places) { p in
                                Button { model.path.append(.herChannelPlace(id, p.id)) } label: { HerPlaceRow(p: p) }
                                    .accessibilityIdentifier("her-channel-place-\(p.main ? "main" : p.name)")
                            }
                        } else {
                            HStack { Spacer(); ProgressView(); Spacer() }
                        }
                    } header: {
                        Text("Places")
                    } footer: {
                        Text("Each place is its own conversation. Her can do as much there as on this computer, with the same memory. Only you can approve actions that need approval.")
                    }
                }
                Section {
                    Button(herRemoveTitle(a.kind), role: .destructive) { removing = true }
                        .frame(maxWidth: .infinity)
                        .accessibilityIdentifier("her-channel-remove")
                } footer: {
                    Text("Once disconnected, Her no longer replies in \(herChannelWithin(a.kind)). Each place’s conversation stays on \(machine.machineName).")
                }
                .confirmationDialog(Text("Disconnect \(herChannelWithin(a.kind))?"), isPresented: $removing, titleVisibility: .visible) {
                    Button(herRemoveTitle(a.kind), role: .destructive) { remove() }
                        .accessibilityIdentifier("her-channel-remove-confirm")
                } message: {
                    Text("Her stops replying in \(herChannelWithin(a.kind)), and the app credentials are deleted from \(machine.machineName). Each place’s conversation is kept.")
                }
            } else if read {
                Section { Text("This connection has been removed.").foregroundStyle(.secondary) }
            } else {
                Section { HStack { Spacer(); ProgressView(); Spacer() } }
            }
        }
        .navigationTitle(account.map { herChannelName($0.kind) } ?? String(localized: "Channels"))
        .modifier(HerPolls { await load() })
        .task(id: account?.claimed == false) {
            guard account?.claimed == false else { return }
            do { code = .success(try await chat.channels.claimCode(id)) } catch { code = .failure(error) }
        }
    }

    private func load() async {
        let calls = chat.channels
        guard let list = try? await calls.list() else { return }
        account = list.accounts.first { $0.id == id }
        read = true
        if account?.claimed == true, let p = try? await calls.places(id) { places = p }
    }

    private func remove() {
        let calls = chat.channels
        Task {
            do {
                try await calls.remove(id)
                model.show(String(localized: "Disconnected"))
                model.path.removeLast()
            } catch {
                model.show(error.localizedDescription)
            }
        }
    }
}

private func herRemoveTitle(_ k: HerChannelKind) -> String {
    switch k {
    case .feishu: String(localized: "Disconnect Feishu")
    case .lark: String(localized: "Disconnect Lark")
    case .telegram: String(localized: "Disconnect Telegram")
    case .weixin: String(localized: "Disconnect WeChat")
    }
}

/// A place in a line: who or which group, and how it stands.
private func herPlaceState(_ p: HerChannelPlace) -> String {
    if p.main { return String(localized: "Direct Chat · Main Conversation") }
    var parts = [p.group ? String(localized: "Group Chat") : String(localized: "Direct Chat")]
    if p.gone { parts.append(String(localized: "No Longer in the Group")) }
    if p.paused { parts.append(String(localized: "Paused")) }
    return parts.joined(separator: " · ")
}

private struct HerPlaceRow: View {
    let p: HerChannelPlace

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: p.group ? "person.2.fill" : "person.fill")
                .font(.footnote).foregroundStyle(Color.secondary)
                .frame(width: 30, height: 30).background(Color(.tertiarySystemFill), in: Circle())
            VStack(alignment: .leading, spacing: 2) {
                Text(p.main ? String(localized: "You") : p.name).foregroundStyle(Color.primary)
                Text(herPlaceState(p)).font(.footnote).foregroundStyle(Color.secondary)
            }
            Spacer(minLength: 8)
            Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(Color(.tertiaryLabel))
        }
        .accessibilityElement(children: .combine)
    }
}

// MARK: - One place

struct HerChannelPlacePage: View {
    let account: String
    let place: String

    var body: some View {
        HerEnvironmentPage { chat, machine in HerChannelPlaceList(chat: chat, machine: machine, account: account, key: place) }
            .navigationBarTitleDisplayMode(.inline)
    }
}

private struct HerChannelPlaceList: View {
    @Environment(AppModel.self) private var model
    let chat: HerChat
    let machine: HerMachine
    let account: String
    let key: String
    @State private var kind: HerChannelKind = .feishu
    @State private var place: HerChannelPlace?
    @State private var read = false
    @State private var clearing = false

    var body: some View {
        List {
            if let p = place {
                if p.gone {
                    Section { Text("Her is no longer in this group. The conversation is kept until you clear it.").foregroundStyle(.orange) }
                }
                Section {
                    Toggle(replyTitle(p), isOn: Binding(get: { !p.paused }, set: { on in write { try await $0.setPaused(account, place: key, !on) } }))
                        .accessibilityIdentifier("her-channel-reply")
                } footer: {
                    Text(p.main ? String(localized: "When off, Her no longer replies to what you send in \(herChannelWithin(kind)). The conversation is kept.")
                         : p.group ? String(localized: "When off, Her ignores @ mentions in this group. The conversation is kept.")
                         : String(localized: "When off, Her no longer replies to this person. The conversation is kept."))
                }
                if !p.main {
                    Section {
                        if p.others.isEmpty {
                            Text("No one has asked anything here yet.").foregroundStyle(.secondary)
                        }
                        ForEach(p.others) { x in
                            HStack {
                                Text(verbatim: x.name)
                                if x.blocked {
                                    Text("Blocked").font(.caption.weight(.semibold)).foregroundStyle(.red)
                                        .padding(.horizontal, 6).padding(.vertical, 2).background(Color.red.opacity(0.12), in: Capsule())
                                }
                                Spacer()
                                Button(x.blocked ? String(localized: "Unblock") : String(localized: "Block")) {
                                    write { try await $0.setBlocked(account, person: x.id, !x.blocked) }
                                }
                                .buttonStyle(.bordered).controlSize(.small).tint(x.blocked ? nil : .red)
                                .accessibilityIdentifier("her-channel-block-\(x.name)")
                            }
                            .accessibilityElement(children: .contain)
                        }
                    } header: {
                        Text("People Who Asked")
                    } footer: {
                        Text("Her ignores everything a blocked person sends in \(herChannelWithin(kind)).")
                    }
                    .accessibilityIdentifier("her-channel-askers")
                    Section {
                        Button("Clear Conversation", role: .destructive) { clearing = true }
                            .frame(maxWidth: .infinity)
                            .accessibilityIdentifier("her-channel-clear")
                    } footer: {
                        Text(herClearNote(group: p.group, kind: kind))
                    }
                    .confirmationDialog(Text("Clear the conversation in “\(p.name)”?"), isPresented: $clearing, titleVisibility: .visible) {
                        Button("Clear Conversation", role: .destructive) {
                            write(done: String(localized: "Cleared")) { try await $0.clear(account, place: key) }
                        }
                        .accessibilityIdentifier("her-channel-clear-confirm")
                    } message: {
                        Text(herClearNote(group: p.group, kind: kind))
                    }
                }
            } else if read {
                Section { Text("This place no longer exists.").foregroundStyle(.secondary) }
            } else {
                Section { HStack { Spacer(); ProgressView(); Spacer() } }
            }
        }
        .navigationTitle(place.map { $0.main ? String(localized: "Main Conversation") : $0.name } ?? String(localized: "Channels"))
        .modifier(HerPolls { await load() })
    }

    private func replyTitle(_ p: HerChannelPlace) -> String {
        p.main ? String(localized: "Reply to Your Messages") : p.group ? String(localized: "Reply in This Group") : String(localized: "Reply to This Person")
    }

    private func load() async {
        let calls = chat.channels
        if let list = try? await calls.list(), let a = list.accounts.first(where: { $0.id == account }) { kind = a.kind }
        guard let all = try? await calls.places(account) else { return }
        place = all.first { $0.id == key }
        read = true
    }

    private func write(done: String? = nil, _ action: @escaping (HerChannelCalls) async throws -> Void) {
        let calls = chat.channels
        Task {
            do {
                try await action(calls)
                if let done { model.show(done) }
            } catch {
                model.show(error.localizedDescription)
            }
            await load()
        }
    }
}

/// What clearing a place's conversation does.
func herClearNote(group: Bool, kind: HerChannelKind) -> String {
    group
        ? String(localized: "Clears this group’s conversation and stops what Her is doing there; the same as deleting it from the session list. Her’s memory is not affected. Her stays in the group; to remove her, do it in \(herChannelWithin(kind)).")
        : String(localized: "Clears this direct chat’s conversation and stops what Her is doing there; the same as deleting it from the session list. Her’s memory is not affected; the next message starts a new conversation.")
}

// MARK: - In the conversation

/// A message a channel brought: who asked and where above it, and the group's talk before it folded away below.
struct HerChannelBubble<Bubble: View>: View {
    let message: HerChannelMessage
    @ViewBuilder let bubble: Bubble
    @State private var earlier = false

    var body: some View {
        VStack(alignment: .trailing, spacing: 4) {
            HStack(spacing: 6) {
                Text(verbatim: message.from).fontWeight(.semibold).foregroundStyle(.primary)
                Text(verbatim: message.place).foregroundStyle(.secondary)
            }
            .font(.caption)
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("her-asker")
            bubble
            if !message.background.isEmpty {
                DisclosureGroup(isExpanded: $earlier) {
                    Text(verbatim: message.background)
                        .font(.footnote).foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .textSelection(.enabled)
                } label: {
                    Text("Earlier Messages in the Group").font(.caption).foregroundStyle(.secondary)
                }
                .frame(maxWidth: 320)
                .accessibilityIdentifier("her-channel-earlier")
            }
        }
        .frame(maxWidth: .infinity, alignment: .trailing)
    }
}
