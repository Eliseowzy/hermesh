import AuthenticationServices
import CryptoKit
import HermeshKit
import HermeshProto
import HermeshSessions
import Network
import SwiftUI
import UserNotifications
import VisionKit

/// The official service the app signs in to.
let officialCenter = URL(string: "https://hermesh.io")!

/// The first run (docs/cold-start-iphone.md), in ink: the phone runs nothing, so it starts by
/// reaching a computer. The way in is the QR code Hermesh on that computer shows: scanned, this
/// iPhone joins its owner with one Face ID, approved there, and lands on Her. Without the app on
/// a computer yet, it says how to get it; signing in (or one's own server) is the other way, for
/// an iPhone set up first. Notifications last.
struct OnboardingView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.webAuthenticationSession) private var webAuth
    @Environment(\.accessibilityReduceMotion) private var still
    @AppStorage(Guide.key) private var guide = ""

    enum Step: Hashable {
        case welcome
        /// No Hermesh on a computer yet: how to get it there.
        case install
        case ownServer
        /// Joining an owner: by the QR a computer of theirs shows, or by the account just signed in to.
        case join(Joining)
        case digits(code: String, by: String)
        case joined
        /// A new account: this iPhone becomes its first trusted device.
        case key
        /// Last; the guide follows when this iPhone set the owner up.
        case notifications(guided: Bool)
    }

    /// Whom to join and how this iPhone knows them.
    struct Joining: Hashable {
        var relay: String
        var owner: String
        /// The computer that showed the QR ("" when joining by the account).
        var name = ""
        /// The invite's key, from the QR: the owner came from its screen, so no codes to compare.
        var key: Data?
    }

    @State private var step: Step = .welcome
    /// The mark has drawn itself and settled into the wordmark (once a launch).
    @State private var launched = OnboardingView.launchedOnce
    @State private var titleShown = OnboardingView.launchedOnce
    @Namespace private var markSpace
    @State private var showingDemo = false
    /// The sample workspace has risen over the page (it is back under it before the workspace goes down again).
    @State private var demoCovers = false
    @State private var scanning = false
    @State private var otherWays = false
    /// What a step explains on request (how joining works, what the key does).
    @State private var learn = false
    /// The setup the key page runs, and the server it names.
    @State private var pending: Hermesh_Local_V1_SetupRequest?
    @State private var server = "hermesh.io"
    /// The request to join, once made: its code and the code to compare.
    @State private var request: (code: String, verification: String)?
    @State private var address = ""
    @State private var claim = ""
    @State private var claiming = false
    @State private var digits = ""
    @State private var busy = false
    @State private var error: String?
    @State private var lost = false
    @State private var waitTask: Task<Void, Never>?
    @FocusState private var typing: Bool

    /// The launch's mark is drawn once per run of the app; coming back to the first page later, it is in place.
    private static var launchedOnce = false
    /// How long the launch takes before the page comes in.
    private var lead: Double { launched && titleShown ? 0 : 1.75 }

    var body: some View {
        ZStack {
            // Under the sample workspace nothing of the first run shows, so nothing of it is kept moving: its story
            // loops and its marks redraw every frame otherwise, for as long as the demo is open.
            if !demoCovers {
                page(step)
                    .readingColumn(ReadingWidth.firstRun)
                    .id(step)
                    .transition(.opacity.animation(.easeOut(duration: 0.16)))
            }
        }
        .background { if demoCovers { Ink.background.ignoresSafeArea() } else { InkBackground(spot: spot) } }
        .environment(\.ink, true)
        .environment(\.colorScheme, .dark)
        .overlay(alignment: .bottom) {
            if let t = model.toast {
                ToastView(toast: t) { model.toast = nil }.padding(.bottom, 24).transition(.move(edge: .bottom).combined(with: .opacity))
            }
        }
        .animation(.smooth(duration: 0.35), value: model.toast)
        .onChange(of: model.onboardingLink, initial: true) { _, url in if let url { handle(url) } }
        .onAppear(perform: launch)
        .sheet(isPresented: $scanning) {
            InviteScanSheet(
                found: { link in
                    scanning = false
                    follow(invite: link)
                },
                notInstalled: signedOut ? nil : {
                    scanning = false
                    go(.install)
                }
            )
            .environment(\.ink, true)
        }
        .sheet(isPresented: $otherWays) {
            OtherWaysSheet(
                signedOut: signedOut,
                install: { otherWays = false; go(.install) },
                signIn: { otherWays = false; signIn() },
                ownServer: { otherWays = false; go(.ownServer) }
            )
            .environment(\.ink, true)
        }
        .fullScreenCover(isPresented: $showingDemo) {
            DemoView(connect: { showingDemo = false; scanning = true })
        }
        .onChange(of: showingDemo, initial: true) { _, shown in model.inDemo = shown }
        .task(id: showingDemo) {
            guard showingDemo else { demoCovers = false; return }
            try? await Task.sleep(for: .milliseconds(700))
            if !Task.isCancelled { demoCovers = true }
        }
    }

    /// Where the light behind the page sits.
    private var spot: InkSpot {
        switch step {
        case .welcome: launched ? .welcome : .launch
        case .install, .ownServer, .key: .top
        case .join: request == nil ? .join : .wait
        case .digits: .wait
        case .joined: .joined
        case .notifications: .notify
        }
    }

    /// The first page, the first time this run: the mark draws itself in the middle (1 s), then
    /// settles into the wordmark, and the page comes in.
    private func launch() {
        guard !Self.launchedOnce else { return }
        Self.launchedOnce = true
        guard !still else {
            launched = true
            titleShown = true
            return
        }
        Task {
            try? await Task.sleep(for: .seconds(1.05))
            withAnimation(.timingCurve(0.6, 0, 0.2, 1, duration: 0.8)) { launched = true }
            try? await Task.sleep(for: .seconds(0.45))
            withAnimation(.easeOut(duration: 0.5)) { titleShown = true }
        }
    }

    private func go(_ next: Step) {
        error = nil
        learn = false
        withAnimation(.easeOut(duration: 0.18)) { step = next }
    }

    @ViewBuilder private func page(_ s: Step) -> some View {
        switch s {
        case .welcome: welcome
        case .install: install
        case .ownServer: ownServer
        case .join(let j): joinPage(j)
        case .digits(let code, let by): digitsPage(code: code, by: by)
        case .joined: joinedPage
        case .key: keyPage
        case .notifications(let guided): notificationsPage(guided: guided)
        }
    }

    // MARK: Pages

    private var welcome: some View {
        VStack(alignment: .leading, spacing: 0) {
            ErasedNote().padding(.horizontal, 16).padding(.top, 8)
            HStack(spacing: 8) {
                HStack(spacing: 8) {
                    if launched {
                        MarkShape().matchedGeometryEffect(id: "mark", in: markSpace).frame(width: 26, height: 26)
                    } else {
                        Color.clear.frame(width: 26, height: 26)
                    }
                    Text(verbatim: "Hermesh").font(.title2.weight(.semibold)).opacity(titleShown ? 1 : 0)
                }
                .accessibilityElement(children: .combine)
                Spacer(minLength: 8)
                Button { showingDemo = true } label: {
                    HStack(spacing: 5) {
                        Image(systemName: "play.circle")
                            .font(.subheadline.weight(.medium))
                            .foregroundStyle(.white.opacity(0.75))
                        Text("Try It")
                            .font(.subheadline.weight(.medium))
                            .foregroundStyle(.white.opacity(0.92))
                    }
                    .padding(.horizontal, 13)
                    .frame(height: 32)
                    .background(Color.white.opacity(0.08), in: .capsule)
                    .overlay(Capsule().strokeBorder(Color.white.opacity(0.13), lineWidth: 0.5))
                    .contentShape(.capsule)
                }
                .buttonStyle(InkPress())
                .disabled(busy)
                .accessibilityIdentifier("try-demo")
                .rise(1, after: lead)
            }
            .padding(.horizontal, 20).padding(.top, 14)
            .containerCornerOffset(.leading, sizeToFit: true) // clear of an iPad window's controls
            Text("Welcome to Hermesh")
                .font(.largeTitle.bold())
                .fixedSize(horizontal: false, vertical: true)
                .padding(.horizontal, 20).padding(.top, 10)
                .accessibilityAddTraits(.isHeader)
                .rise(1, after: lead)
            Text("A dedicated assistant and a securely connected agent team — at your command when you’re here, moving work forward when you’re not.")
                .font(.subheadline)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.horizontal, 20).padding(.top, 6)
                .rise(2, after: lead)
            // Three real session cards where they fit, two on compact iPhones.
            ViewThatFits(in: .vertical) {
                HerStory(cardCount: 3, after: lead + 0.25)
                HerStory(cardCount: 2, after: lead + 0.25)
                Color.clear
            }
            .padding(.vertical, 6)
            .frame(maxHeight: .infinity, alignment: .center)
            if let error {
                Text(error).font(.footnote).foregroundStyle(.red).multilineTextAlignment(.center)
                    .frame(maxWidth: .infinity).padding(.horizontal, 28).padding(.bottom, 10)
            }
            VStack(spacing: 10) {
                if signedOut {
                    Text(signedOutNote)
                        .font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
                        .frame(maxWidth: .infinity).padding(.horizontal, 8)
                    GuideButton(
                        title: Text("Sign In"),
                        systemImage: model.status.hosted ? "person.crop.circle" : "arrow.clockwise",
                        id: "sign-in-again"
                    ) { resumeSignIn() }
                        .disabled(busy)
                    GuideSecondaryButton(
                        title: Text("Scan the QR Code on Your Computer"),
                        systemImage: "qrcode.viewfinder",
                        id: "scan-computer"
                    ) { scanning = true }
                        .disabled(busy)
                } else {
                    GuideButton(title: Text("Scan the QR Code on Your Computer"), systemImage: "qrcode.viewfinder", id: "scan-computer") { scanning = true }
                    GuideSecondaryButton(title: Text("Sign In with Account"), systemImage: "person.crop.circle", id: "sign-in") { signIn() }
                        .disabled(busy)
                }
                Button { otherWays = true } label: {
                    HStack(spacing: 4) {
                        Text(signedOut ? "Switch account, or use your own server" : "Not on a computer yet, or use your own server")
                        Image(systemName: "chevron.right")
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(.white.opacity(0.42))
                    }
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(.white.opacity(0.68))
                    .frame(maxWidth: .infinity, minHeight: 34)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .disabled(busy)
                .accessibilityIdentifier("other-ways")
                .padding(.top, 2)
                HStack(spacing: 5) {
                    Image(systemName: "lock.fill")
                        .font(.system(size: 10.5, weight: .medium))
                        .foregroundStyle(.white.opacity(0.32))
                    Text("End-to-end encrypted ·")
                        .foregroundStyle(.white.opacity(0.36))
                    PrivacyPolicyLink()
                        .underline()
                        .tint(.white.opacity(0.48))
                        .accessibilityIdentifier("welcome-privacy-policy")
                }
                .font(.caption)
                .frame(maxWidth: .infinity)
                .padding(.bottom, 2)
            }
            .padding(.horizontal, 16)
            .rise(4, after: lead)
        }
        .padding(.bottom, 6)
        // Launching: the mark draws itself in the middle, then takes the wordmark's place.
        .overlay {
            if !launched {
                DrawingMark(start: .now)
                    .matchedGeometryEffect(id: "mark", in: markSpace)
                    .frame(width: 72, height: 72)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .accessibilityHidden(true)
            }
        }
    }

    private static let download = "https://hermesh.io/download"

    private var install: some View {
        GuidePage(back: { go(.welcome) }, title: Text("Install Hermesh on your computer first"),
                  lede: Text("Her and the agents run on your computer; this iPhone is how you reach them anywhere.")) {
            GuideCard {
                numbered(1) {
                    Text("Open on your computer").font(.body.weight(.semibold))
                    Text(verbatim: "hermesh.io/download").font(.subheadline.monospaced()).foregroundStyle(.secondary)
                    HStack(spacing: 10) {
                        Button {
                            UIPasteboard.general.string = Self.download
                            model.show(String(localized: "Copied"))
                        } label: {
                            Label("Copy Link", systemImage: "doc.on.doc").frame(maxWidth: .infinity)
                        }
                        ShareLink(item: URL(string: Self.download)!) {
                            Label("AirDrop…", systemImage: "square.and.arrow.up").frame(maxWidth: .infinity)
                        }
                    }
                    .buttonStyle(.glass).padding(.top, 8)
                }
                GuideDivider(inset: 52)
                numbered(2) { Text("Install and open it, and follow its setup").font(.body.weight(.semibold)) }
                GuideDivider(inset: 52)
                numbered(3) { Text("Choose Add a Device… there to show a QR code").font(.body.weight(.semibold)) }
            }
        } footer: {
            if let error { Text(error).font(.footnote).foregroundStyle(.red).multilineTextAlignment(.center) }
            GuideButton(title: Text("Scan the QR Code on Your Computer"), systemImage: "qrcode.viewfinder", id: "install-scan") { scanning = true }
            GuideLink(title: Text("Only a Linux Server?"), id: "linux-only") { signIn() }
                .disabled(busy)
        }
    }

    private func numbered(_ n: Int, @ViewBuilder _ content: () -> some View) -> some View {
        HStack(alignment: .top, spacing: 12) {
            Text(verbatim: "\(n)").font(.footnote.bold()).foregroundStyle(Ink.accentText)
                .frame(width: 24, height: 24).background(Ink.accentFill, in: Circle())
            VStack(alignment: .leading, spacing: 2) { content() }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 16).padding(.vertical, 12)
    }

    private var ownServer: some View {
        GuidePage(back: { go(.welcome) }, title: claiming ? Text("Set up your own server") : Text("Join your own server"),
                  lede: claiming ? Text("Type your server’s address and the claim code it printed when it started. This iPhone becomes its owner.") : Text("Type the connection address one of your trusted devices shows (on a Mac: Settings › Account).")) {
            VStack(alignment: .leading, spacing: 14) {
                TextField(claiming ? "relay.example.com" : "relay.example.com/o_…", text: $address)
                    .font(.body.monospaced()).textInputAutocapitalization(.never).autocorrectionDisabled().keyboardType(.URL)
                    .padding(14).background(Ink.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).strokeBorder(Ink.hairline, lineWidth: 0.5))
                    .focused($typing)
                    .accessibilityIdentifier("connection-address")
                if claiming {
                    TextField("Claim code", text: $claim)
                        .font(.body.monospaced()).textInputAutocapitalization(.characters).autocorrectionDisabled()
                        .padding(14).background(Ink.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                        .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).strokeBorder(Ink.hairline, lineWidth: 0.5))
                        .accessibilityIdentifier("claim-code")
                }
                Button(claiming ? "Join a server you already use instead" : "A new server? Enter its claim code…") {
                    claiming.toggle()
                    error = nil
                }
                .font(.footnote).tint(Ink.accentText)
                .accessibilityIdentifier("claim-toggle")
                if plainHTTP(address) {
                    Label("Not encrypted (HTTP). Your sessions stay end-to-end encrypted, but the claim code and which machines are online travel in the clear: someone on the network could see them, or claim this server before you do. Claude and ChatGPT can't connect either. Fine for trying Hermesh or on a network you trust; to keep using it, give the server a domain.", systemImage: "exclamationmark.triangle.fill")
                        .font(.footnote).foregroundStyle(.orange)
                        .accessibilityElement(children: .combine)
                        .accessibilityIdentifier("plain-http")
                }
                if let error { Text(error).font(.footnote).foregroundStyle(.red) }
            }
            .padding(.horizontal, 20)
        } footer: {
            GuideButton(title: Text("Continue"), id: "continue") {
                typing = false
                if claiming { return claimServer() }
                guard let a = ConnectAddress(address) else { return error = String(localized: "That isn’t a connection address. It looks like relay.example.com/o_…") }
                server = URL(string: a.relay)?.host ?? a.relay
                go(.join(Joining(relay: a.relay, owner: a.owner)))
            }
            .disabled(address.trimmingCharacters(in: .whitespaces).isEmpty || (claiming && claim.trimmingCharacters(in: .whitespaces).isEmpty) || busy)
        }
    }

    private func keyRow(_ symbol: String, _ title: Text, _ detail: Text) -> some View {
        HStack(spacing: 12) {
            GuideTile(systemImage: symbol)
            VStack(alignment: .leading, spacing: 2) {
                title.font(.body.weight(.semibold))
                detail.font(.subheadline).foregroundStyle(.secondary)
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 16).padding(.vertical, 10)
    }

    /// Joining: one line on what it gives and the computer scanned; how it works on request. Once
    /// the request is signed, the computer approves (by its QR there is nothing to compare; by the
    /// account, the code shown here).
    private func joinPage(_ j: Joining) -> some View {
        let sent = request != nil
        let scanned = j.key != nil
        return GuidePage(back: { cancelJoin() },
                         title: !sent ? Text("Join your Hermesh") : scanned ? Text("Approve on your computer") : Text("Approve on your other device"),
                         lede: sent ? nil : Text("Once joined, this iPhone can see your computers and agents, and approve new devices with Face ID.")) {
            if let request {
                GuideCard { JoinDiagram(server: server, stage: .sent, approver: j.name).padding(.horizontal, 8).padding(.vertical, 12) }
                if !scanned {
                    VStack(spacing: 4) {
                        Text("Verification code").font(.subheadline).foregroundStyle(.secondary)
                        Text(request.verification).font(.system(size: 30, weight: .semibold, design: .monospaced)).tracking(2)
                            .lineLimit(1).minimumScaleFactor(0.6)
                    }
                    .frame(maxWidth: .infinity).padding(.vertical, 22)
                    .background(Ink.card, in: RoundedRectangle(cornerRadius: 26, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: 26, style: .continuous).strokeBorder(Ink.hairline, lineWidth: 0.5))
                    .padding(.horizontal, 16)
                    .accessibilityElement(children: .combine)
                    .accessibilityIdentifier("verification-code")
                    Text("Approve when your other device shows the same code").font(.subheadline).foregroundStyle(.secondary)
                        .multilineTextAlignment(.center).frame(maxWidth: .infinity).padding(.horizontal, 28)
                } else {
                    // A QR left open too long, or used already: the computer then asks to compare this code.
                    Text("If your computer asks to compare a code: \(Text(request.verification).monospaced())")
                        .font(.footnote).foregroundStyle(.tertiary)
                        .multilineTextAlignment(.center).frame(maxWidth: .infinity).padding(.horizontal, 28)
                        .accessibilityIdentifier("invite-fallback-code")
                }
            } else {
                if scanned {
                    GuideCard {
                        keyRow("laptopcomputer", Text(verbatim: j.name.isEmpty ? server : j.name), Text("You scanned its QR code"))
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityIdentifier("scanned-computer")
                }
                if learn {
                    GuideCard {
                        keyRow("key", Text("This iPhone creates a management key"), Text("In its Secure Enclave; it can’t be exported"))
                        GuideDivider()
                        keyRow("faceid", Text("Face ID signs the join request"), Text("Proves it comes from this iPhone; \(server) can’t pretend to be it"))
                        GuideDivider()
                        if scanned {
                            keyRow("checkmark.shield", Text("Approve on your computer"), Text("The QR code already checked it’s this iPhone"))
                        } else {
                            keyRow("checkmark.shield", Text("Check and approve on your other device"), Text("If both show the same code, it’s this iPhone"))
                        }
                    }
                    .transition(.opacity)
                }
            }
        } footer: {
            if sent {
                GuideWaiting(text: Text("Waiting for approval…"))
            } else {
                if let error { Text(error).font(.footnote).foregroundStyle(.red).multilineTextAlignment(.center) }
                GuideButton(title: Text("Join with Face ID"), systemImage: "faceid", id: "send-join") { join(j) }
                    .disabled(busy)
                GuideLink(title: learn ? Text("Show Less") : Text("How Joining Works"), id: "learn-join") { withAnimation(Ink.ease(0.3)) { learn.toggle() } }
            }
            if !scanned { GuideLink(title: Text("No other device?"), id: "no-other-device") { lost = true } }
        }
        .alert("Can’t join", isPresented: $lost) {
            Button("OK", role: .cancel) {}
        } message: {
            Text("You can only set up again on this iPhone; your machines and agents then need pairing again.")
        }
    }

    private func digitsPage(code: String, by: String) -> some View {
        GuidePage(back: { cancelJoin() }, title: by.isEmpty ? Text("Type the digits on your other device") : Text("Type the digits on \(by)")) {
            GuideCard { JoinDiagram(server: server, stage: .approved(by: by)).padding(.horizontal, 8).padding(.vertical, 12) }
            HStack(spacing: 14) {
                ForEach(0 ..< 2, id: \.self) { i in
                    let d = Array(digits)
                    Text(i < d.count ? String(d[i]) : "")
                        .font(.system(size: 48, weight: .semibold, design: .monospaced))
                        .frame(width: 76, height: 94)
                        .background(Ink.card, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
                        .overlay(RoundedRectangle(cornerRadius: 22, style: .continuous).strokeBorder(i == d.count && typing ? Ink.accentText : Ink.hairline, lineWidth: i == d.count && typing ? 2 : 0.5))
                }
            }
            .frame(maxWidth: .infinity)
            .contentShape(.rect)
            .onTapGesture { typing = true }
            .overlay {
                TextField(String(""), text: $digits)
                    .keyboardType(.numberPad).focused($typing).opacity(0.02)
                    .onChange(of: digits) { _, d in
                        digits = String(d.filter(\.isNumber).prefix(2))
                        if digits.count == 2 { confirm(code: code) }
                    }
                    .accessibilityIdentifier("digits")
            }
            .onAppear { typing = true }
            if let error { Text(error).font(.footnote).foregroundStyle(.red).frame(maxWidth: .infinity).multilineTextAlignment(.center) }
            if busy { MovingMark(size: 22, motion: .seq).frame(maxWidth: .infinity) }
        } footer: {
            EmptyView()
        }
    }

    /// Joined: the one moment with particles. A check, two rings, a handful of light, then on.
    private var joinedPage: some View {
        VStack(spacing: 18) {
            ZStack {
                Ripple(color: Color.green.opacity(0.6))
                Burst().frame(width: 320, height: 320)
                Image(systemName: "checkmark")
                    .font(.system(size: 30, weight: .bold)).foregroundStyle(.white)
                    .frame(width: 64, height: 64).background(Color.green, in: Circle())
                    .transition(.scale(scale: 0.3).combined(with: .opacity))
            }
            .frame(width: 64, height: 64)
            Text("Joined").font(.largeTitle.bold())
                .accessibilityIdentifier("joined")
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .task {
            Haptic.success.play()
            try? await Task.sleep(for: .seconds(1.5))
            go(.notifications(guided: false))
        }
    }

    /// A new account: one question, as on the Mac; what the key does on request.
    private var keyPage: some View {
        GuidePage(part: .account, back: { go(.welcome) }, centered: true, icon: AnyView(GuideTile(systemImage: "checkmark.shield", size: 64)),
                  title: Text("Make this iPhone your trusted device?"),
                  lede: Text("From now on, computers, agents and devices that want to connect need your approval here, with Face ID.")) {
            if learn {
                GuideCard {
                    keyRow("lock", Text("Only on this iPhone"), Text("In its Secure Enclave; it can’t be exported"))
                    GuideDivider()
                    keyRow("faceid", Text("Everything that joins needs you"), Text("New computers, agents and devices need Face ID"))
                    GuideDivider()
                    keyRow("server.rack", Text("The server can’t approve"), Text("\(server) only relays; it can’t approve for you"))
                }
                .transition(.opacity)
            }
        } footer: {
            if let error { Text(error).font(.footnote).foregroundStyle(.red).multilineTextAlignment(.center) }
            GuideButton(title: Text("Continue with Face ID"), systemImage: "faceid", id: "create-key") { setUp() }
                .disabled(busy)
            GuideLink(title: learn ? Text("Show Less") : Text("About the Management Key"), id: "learn-key") { withAnimation(Ink.ease(0.3)) { learn.toggle() } }
        }
    }

    private func notificationsPage(guided: Bool) -> some View {
        GuidePage(part: guided ? .account : nil, title: Text("Turn on notifications")) {
            LockScreenPreview()
            Label("Notifications are end-to-end encrypted; the server can’t read them", systemImage: "lock")
                .font(.footnote).foregroundStyle(.secondary).frame(maxWidth: .infinity)
        } footer: {
            GuideButton(title: Text("Turn On Notifications"), id: "notifications-on") {
                Task {
                    _ = try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge, .timeSensitive])
                    await finish(guided: guided)
                }
            }
            GuideLink(title: Text("Not Now"), id: "notifications-later") { Task { await finish(guided: guided) } }
        }
    }

    // MARK: Doing it

    private var signedOut: Bool { model.status.initialized && model.status.signedOut }

    private var signedOutNote: String {
        if model.status.hosted {
            if !model.status.account.isEmpty {
                return String(localized: "Signed out of \(model.status.account) · Sign in again without approval on another device")
            }
            return String(localized: "Signed out · Sign in again with your Hermesh account")
        }
        let host = URL(string: model.status.relayURL)?.host ?? model.status.relayURL
        return String(localized: "Signed out of \(host) · Reconnect without pairing again")
    }

    private func finish(guided: Bool) async {
        // Joined, the app comes next and Her is met there (docs/cold-start-iphone.md); set up here, the guide comes first.
        model.arrived = !guided
        await model.ready()
    }

    /// Signs back in to the profile this iPhone signed out of: on a server of
    /// one's own without a browser; on a hosted service with Claim(resume).
    /// Whether the center is hosted is asked afresh: the core learns it after it starts, and
    /// signed out it may learn it only as it signs in (which then asks for the browser).
    private func resumeSignIn() {
        error = nil
        busy = true
        Task {
            guard let api = model.api else { busy = false; return }
            await model.refreshStatus()
            if !model.status.hosted {
                do {
                    try await api.signIn()
                    model.arrived = false
                    await model.ready()
                    busy = false
                    return
                } catch {
                    await model.refreshStatus()
                    if !model.status.hosted {
                        self.error = (error as? APIError)?.message ?? error.localizedDescription
                        busy = false
                        return
                    }
                }
            }
            // The browser's sign-in keeps busy until it comes back.
            let center = hostedCenter(consoleURL: model.status.consoleURL) ?? officialCenter
            openBrowserSignIn(center: center, resumeOwner: model.status.ownerID)
        }
    }

    /// The service's sign-in page in a browser sheet; it comes back with a
    /// link code (no owner yet: set one up; with resumeOwner: sign back in)
    /// or the owner to join.
    private func signIn() {
        openBrowserSignIn(center: officialCenter, resumeOwner: nil)
    }

    private func openBrowserSignIn(center: URL, resumeOwner: String?) {
        error = nil
        busy = true
        Task {
            defer { busy = false }
            let verifier = Data((0 ..< 32).map { _ in UInt8.random(in: 0 ... 255) }).base64URL
            let challenge = Data(SHA256.hash(data: Data(verifier.utf8))).base64URL
            var c = URLComponents(url: center.appendingPathComponent("app-login"), resolvingAgainstBaseURL: false)!
            var items = [URLQueryItem(name: "challenge", value: challenge)]
            if let resumeOwner, !resumeOwner.isEmpty {
                items.append(URLQueryItem(name: "owners", value: resumeOwner))
            }
            c.queryItems = items
            do {
                let back = try await webAuth.authenticate(using: c.url!, callbackURLScheme: "hermesh", preferredBrowserSession: nil)
                await follow(back, verifier: verifier, center: center, resuming: resumeOwner != nil)
            } catch let e as ASWebAuthenticationSessionError where e.code == .canceledLogin {
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    private func handle(_ url: URL) {
        if ShareLinks.isInvite(url) {
            model.pendingShareInvite = url
            model.onboardingLink = nil
            return
        }
        model.onboardingLink = nil
        if let invite = InviteLink(url) { return follow(invite: invite) }
        Task { await follow(url, verifier: nil, center: officialCenter, resuming: false) }
    }

    /// A computer's QR, scanned (or its link opened): join that owner, or sign
    /// back in if this iPhone already holds a profile for it.
    private func follow(invite: InviteLink) {
        request = nil
        server = URL(string: invite.relay)?.host ?? invite.relay
        Task {
            if await resumeExistingOwnerIfPresent(invite.owner) { return }
            go(.join(Joining(relay: invite.relay, owner: invite.owner, name: invite.name, key: invite.key)))
        }
    }

    /// Where signing in leads, by what the account has: signing back in to the
    /// kept profile, an owner to join, or none yet to set up here.
    private func follow(_ url: URL, verifier: String?, center: URL, resuming: Bool) async {
        guard let link = AppLink(url) else { return }
        do {
            let relay = try await connectURL(center)
            server = center.host ?? "hermesh.io"
            switch link {
            case .join(let owner):
                if await resumeExistingOwnerIfPresent(owner) { return }
                go(.join(Joining(relay: relay, owner: owner)))
            case .link(let code):
                guard let verifier else { return }
                if resuming, let api = model.api {
                    var req = Hermesh_Local_V1_SignInRequest()
                    req.claimCode = code
                    req.claimVerifier = verifier
                    do {
                        try await api.signIn(req)
                        model.arrived = false
                        await model.ready()
                    } catch let e as APIError where e.code == "unavailable" {
                        go(.welcome)
                        self.error = e.message
                    } catch {
                        go(.welcome)
                        self.error = String(localized: "This iPhone belongs to another Hermesh account. Sign in with that account, or choose Other Ways… to switch accounts.")
                    }
                    return
                }
                var r = Hermesh_Local_V1_SetupRequest()
                r.relayURL = relay
                r.claimCode = code
                r.claimVerifier = verifier
                pending = r
                go(.key)
            }
        } catch {
            go(.welcome)
            self.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }

    /// When this iPhone already holds a profile for ownerID, switches to it and
    /// resumes it instead of starting a duplicate join.
    private func resumeExistingOwnerIfPresent(_ ownerID: String) async -> Bool {
        guard !ownerID.isEmpty, let api = model.api,
              let profiles = try? await api.listProfiles(),
              let existing = profiles.first(where: { $0.ownerID == ownerID }) else { return false }
        do {
            if !existing.current {
                try await api.switchProfile(existing.id)
                await model.refreshStatus()
            }
            if !model.status.signedOut {
                model.arrived = false
                await model.ready()
                return true
            }
            if !model.status.hosted {
                try await api.signIn()
                model.arrived = false
                await model.ready()
                return true
            }
            resumeSignIn()
            return true
        } catch {
            self.error = (error as? APIError)?.message ?? error.localizedDescription
            return true
        }
    }

    /// Your own server, new: this iPhone claims it with the code it printed,
    /// once its key is made.
    private func claimServer() {
        var t = address.trimmingCharacters(in: .whitespacesAndNewlines)
        if !t.contains("://") { t = (isIPAddress(addressHost(t)) ? "http://" : "https://") + t }
        guard let center = URL(string: t), center.host != nil else { return error = String(localized: "That isn’t a server address. It looks like relay.example.com") }
        error = nil
        busy = true
        Task {
            defer { busy = false }
            do {
                var r = Hermesh_Local_V1_SetupRequest()
                r.relayURL = try await connectURL(center)
                r.claimCode = claim.trimmingCharacters(in: .whitespacesAndNewlines)
                pending = r
                server = center.host ?? t
                go(.key)
            } catch {
                self.error = (error as? APIError)?.message ?? error.localizedDescription
            }
        }
    }

    /// The management key: the signer makes it (Face ID) as the owner is set up.
    private func setUp() {
        guard var r = pending, let api = model.api else { return }
        r.rootLabel = UIDevice.current.name
        r.rootPlatform = "ios"
        error = nil
        busy = true
        Task {
            defer { busy = false }
            do {
                if model.status.initialized {
                    _ = try await api.addProfile()
                    await model.refreshStatus()
                }
                model.signer.expect(.firstSetup)
                _ = try await api.setup(r)
                guide = Guide.on
                go(.notifications(guided: true))
            } catch {
                if model.signer.cancelledSetup() { return }
                self.error = (error as? APIError)?.message ?? error.localizedDescription
            }
        }
    }

    private func join(_ j: Joining) {
        error = nil
        busy = true
        waitTask = Task {
            defer { busy = false }
            guard let api = model.api else { return }
            do {
                if await resumeExistingOwnerIfPresent(j.owner) { return }
                if model.status.initialized {
                    _ = try await api.addProfile()
                    await model.refreshStatus()
                }
                var r = Hermesh_Local_V1_RequestJoinRequest()
                r.relayURL = j.relay
                r.ownerID = j.owner
                r.rootLabel = UIDevice.current.name
                r.rootPlatform = "ios"
                if let key = j.key { r.inviteKey = key }
                model.signer.expect(.firstSetup)
                let res = try await api.requestJoin(r)
                withAnimation(.smooth) { request = (res.code, res.verificationCode) }
                while !Task.isCancelled {
                    let w = try await api.waitJoin(res.code)
                    if w.done && !w.matchRequired {
                        try await api.confirmJoin(res.code, accept: true)
                        go(.joined)
                        return
                    }
                    if w.done {
                        go(.digits(code: res.code, by: w.approvedBy))
                        return
                    }
                    if w.expired { throw APIError(code: "expired", message: String(localized: "The request expired. Start again.")) }
                }
            } catch {
                if Task.isCancelled { return }
                request = nil
                // Face ID cancelled: back to the button, nothing to say.
                if model.signer.cancelledSetup() { return }
                self.error = (error as? APIError)?.message ?? error.localizedDescription
            }
        }
    }

    private func cancelJoin() {
        waitTask?.cancel()
        if let code = request?.code { Task { try? await model.api?.confirmJoin(code, accept: false) } }
        request = nil
        digits = ""
        go(.welcome)
    }

    private func confirm(code: String) {
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                try await model.api?.confirmJoin(code, accept: true, match: digits)
                go(.joined)
            } catch let e as APIError where e.code == "invalid_argument" {
                error = String(localized: "Those aren’t the digits. Check the other device and try again.")
                digits = ""
            } catch {
                self.error = (error as? APIError)?.message ?? error.localizedDescription
            }
        }
    }
}

/// The QR Hermesh on a computer shows (Add a Device), through the camera.
private struct InviteScanSheet: View {
    let found: (InviteLink) -> Void
    var notInstalled: (() -> Void)?
    @Environment(\.dismiss) private var dismiss
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Group {
                if DataScannerViewController.isSupported && DataScannerViewController.isAvailable {
                    CodeScanner { text in
                        guard let url = URL(string: text.trimmingCharacters(in: .whitespacesAndNewlines)), let link = InviteLink(url) else {
                            error = String(localized: "That isn’t a Hermesh code.")
                            return false
                        }
                        Haptic.success.play()
                        found(link)
                        return true
                    }
                    .ignoresSafeArea(edges: .bottom)
                    .overlay(alignment: .bottom) {
                        VStack(spacing: 10) {
                            Text(error ?? String(localized: "In Hermesh on your computer, choose Add a Device… to show it"))
                                .font(.callout)
                                .multilineTextAlignment(.center)
                                .padding(.horizontal, 16).padding(.vertical, 10)
                                .glassEffect()
                            if let notInstalled {
                                Button("Not Installed on a Computer Yet?", action: notInstalled)
                                    .font(.footnote.weight(.medium))
                                    .tint(Ink.accentText)
                                    .accessibilityIdentifier("scan-not-installed")
                            }
                        }
                        .padding(.horizontal, 20)
                        .padding(.bottom, 34)
                    }
                } else {
                    ContentUnavailableView {
                        Label("No camera to scan with", systemImage: "camera")
                    } description: {
                        Text("Allow Hermesh to use the camera in Settings.")
                    } actions: {
                        if let notInstalled {
                            Button("Not Installed on a Computer Yet?", action: notInstalled)
                                .tint(Ink.accentText)
                                .accessibilityIdentifier("scan-not-installed")
                        }
                    }
                }
            }
            .navigationTitle("Scan the QR Code")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { CloseButton() }
        }
        .presentationBackground(Ink.background)
    }
}

/// Fallback connection options: installing Hermesh on a computer first, switching accounts, or using one's own server.
private struct OtherWaysSheet: View {
    let signedOut: Bool
    let install: () -> Void
    let signIn: () -> Void
    let ownServer: () -> Void

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                GuideCard {
                    if signedOut {
                        GuideChoice(
                            systemImage: "person.crop.circle",
                            title: Text("Switch Hermesh Account"),
                            subtitle: Text("Sign in with another account"),
                            id: "sign-in",
                            action: signIn
                        )
                    } else {
                        GuideChoice(
                            systemImage: "laptopcomputer",
                            title: Text("Not Installed on a Computer Yet"),
                            subtitle: Text("Get Mac, Windows, or Linux setup steps"),
                            id: "not-installed",
                            action: install
                        )
                    }
                    GuideDivider()
                    GuideChoice(
                        systemImage: "server.rack",
                        title: Text("Use Your Own Server…"),
                        subtitle: Text("Connect to or claim a self-hosted relay"),
                        id: "own-server",
                        action: ownServer
                    )
                }
                Spacer(minLength: 0)
            }
            .padding(.top, 8)
            .navigationTitle("More Options")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { CloseButton() }
        }
        .presentationDetents([.height(260)])
        .presentationBackground(Color(red: 0.055, green: 0.055, blue: 0.067))
        .environment(\.colorScheme, .dark)
    }
}

/// A join invite, as the QR a computer shows holds it: relay=…, owner=…, key=…, name=…
/// (internal/owner/invite.go).
struct InviteLink: Equatable {
    let relay: String
    let owner: String
    let name: String
    let key: Data

    /// hermesh://invite?…, or a hosted center's https://<console>/j#…, whose fragment never reaches its server.
    init?(_ url: URL) {
        var c = URLComponents()
        if url.scheme == "hermesh", url.host == "invite" {
            c.percentEncodedQuery = url.query(percentEncoded: true)
        } else if url.scheme == "https", url.path == "/j" {
            c.percentEncodedQuery = url.fragment(percentEncoded: true)
        }
        guard let items = c.queryItems else { return nil }
        func value(_ n: String) -> String { items.first { $0.name == n }?.value ?? "" }
        var k = value("key").replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
        k += String(repeating: "=", count: (4 - k.count % 4) % 4)
        guard let key = Data(base64Encoded: k), key.count >= 16, !value("relay").isEmpty, value("owner").hasPrefix("o_") else { return nil }
        relay = value("relay")
        owner = value("owner")
        name = value("name")
        self.key = key
    }
}


// MARK: Links and addresses

/// hermesh://link?code=… (signed in; no owner yet) or hermesh://join?owner=… (join the account's owner).
enum AppLink {
    case link(String)
    case join(String)

    init?(_ url: URL) {
        guard url.scheme == "hermesh", let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems else { return nil }
        switch url.host {
        case "link": guard let c = items.first(where: { $0.name == "code" })?.value, !c.isEmpty else { return nil }; self = .link(c)
        case "join": guard let o = items.first(where: { $0.name == "owner" })?.value, !o.isEmpty else { return nil }; self = .join(o)
        default: return nil
        }
    }
}

/// A pairing code to look up, from a link or a scan: hermesh://pair?code=…,
/// a center's https://host/p/CODE, or the bare code as a machine shows it.
enum PairingLink {
    static func code(_ url: URL) -> String? {
        if url.scheme == "hermesh", url.host == "pair" {
            return URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?.first { $0.name == "code" }?.value.flatMap(bare)
        }
        guard ["https", "http"].contains(url.scheme ?? "") else { return nil }
        let parts = url.path.split(separator: "/")
        guard parts.count == 2, parts[0] == "p" else { return nil }
        return bare(String(parts[1]))
    }

    static func code(scanned s: String) -> String? {
        let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
        if let u = URL(string: t), u.scheme != nil { return code(u) }
        return bare(t)
    }

    private static func bare(_ s: String) -> String? {
        let c = s.uppercased()
        return c.wholeMatch(of: /[0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4}/) != nil ? c : nil
    }
}

/// A connection address, "relay.example.com/o_…": where devices connect and the owner.
struct ConnectAddress {
    let relay: String
    let owner: String

    init?(_ s: String) {
        var t = s.trimmingCharacters(in: .whitespacesAndNewlines)
        if t.isEmpty { return nil }
        if !t.contains("://") { t = "https://" + t }
        guard let u = URL(string: t), let scheme = u.scheme, ["https", "http"].contains(scheme), let host = u.host else { return nil }
        let parts = u.path.split(separator: "/").map(String.init)
        guard let owner = parts.last, owner.hasPrefix("o_"), owner.count == 26 else { return nil }
        let prefix = parts.dropLast().isEmpty ? "" : "/" + parts.dropLast().joined(separator: "/")
        let port = u.port.map { ":\($0)" } ?? ""
        relay = "\(scheme)://\(host)\(port)\(prefix)"
        self.owner = owner
    }
}

/// Where a center's devices connect: its .well-known/hermesh.json, else itself.
func connectURL(_ center: URL) async throws -> String {
    let base = center.absoluteString.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
    // A server by plain HTTP is a relay of one's own, which has none; and
    // iOS keeps the app's own requests (not its core's) to HTTPS.
    if center.scheme == "http" { return base }
    let (data, res) = try await URLSession.shared.data(from: center.appendingPathComponent(".well-known/hermesh.json"))
    let status = (res as? HTTPURLResponse)?.statusCode ?? 0
    if status == 404 { return base }
    guard status == 200 else { throw APIError(code: "unavailable", message: "\(center.host ?? base): HTTP \(status)") }
    let s = (try? JSONSerialization.jsonObject(with: data) as? [String: Any])?["connect_url"] as? String ?? ""
    guard !s.isEmpty else { return base }
    guard let u = URL(string: s), let scheme = u.scheme, scheme == "https" || (scheme == "http" && base.hasPrefix("http://")), let host = u.host,
          u.query == nil, u.fragment == nil, u.path.replacingOccurrences(of: "/", with: "").isEmpty
    else { throw APIError(code: "invalid", message: "The service gave an invalid connect URL: \(s)") }
    return "\(scheme)://\(host)\(u.port.map { ":\($0)" } ?? "")"
}

/// An address's host, without scheme, path or port: "203.0.113.7" for
/// "203.0.113.7:8080", "2001:db8::1" for "[2001:db8::1]:8080".
func addressHost(_ address: String) -> String {
    var s = address.trimmingCharacters(in: .whitespacesAndNewlines)
    if let r = s.range(of: "://") { s = String(s[r.upperBound...]) }
    s = String(s.split(separator: "/", maxSplits: 1, omittingEmptySubsequences: false).first ?? "")
    if s.hasPrefix("["), let end = s.firstIndex(of: "]") { return String(s[s.index(after: s.startIndex)..<end]) }
    if let colon = s.lastIndex(of: ":") { return String(s[..<colon]) }
    return s
}

func isIPAddress(_ host: String) -> Bool { IPv4Address(host) != nil || IPv6Address(host) != nil }

/// Whether a server address is plain HTTP to another device: "http://…", or
/// an IP address, which is reached by HTTP (the relay gets certificates for
/// domain names only; internal/owner's normalizeRelayURL).
func plainHTTP(_ address: String) -> Bool {
    let s = address.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let host = addressHost(s)
    guard s.hasPrefix("http://") || (!s.contains("://") && isIPAddress(host)) else { return false }
    return !(host == "localhost" || host.hasPrefix("127.") || host == "::1")
}

extension Data {
    var base64URL: String {
        base64EncodedString().replacingOccurrences(of: "+", with: "-").replacingOccurrences(of: "/", with: "_").replacingOccurrences(of: "=", with: "")
    }
}

/// The first page's picture: a Vibe Coding prompt sent from iPhone, Her dispatching real
/// `HerSessionCard`-styled tasks across Claude Code, Antigravity, and Codex on three machines,
/// advancing automatically from live tool + timer to diff stats and green checks, then reporting back.
/// With Reduce Motion the completed state shows immediately. Only a picture: VoiceOver reads the title above it.
struct HerStory: View {
    let cardCount: Int
    /// When the sequence begins, after the page rises in.
    var after: Double = 0.25
    @Environment(\.accessibilityReduceMotion) private var still
    @State private var wishShown = false
    @State private var cardStates: [CardState] = [.hidden, .hidden, .hidden]
    @State private var cardTicks: [Int] = [1, 1, 1]
    @State private var replyShown = false

    private enum CardState: Equatable {
        case hidden, running, done
    }

    private struct DemoCard {
        let agentID: String
        let agentName: String
        let machine: String
        let title: LocalizedStringKey
        let tools: [String]
        let files: Int
        let insertions: Int
        let deletions: Int
    }

    private let cards: [DemoCard] = [
        DemoCard(
            agentID: "claude",
            agentName: "Claude Code",
            machine: "MacBook Pro",
            title: "Whisper transcription & local vector search",
            tools: ["Read", "Edit", "Write"],
            files: 9,
            insertions: 642,
            deletions: 18
        ),
        DemoCard(
            agentID: "antigravity",
            agentName: "Antigravity",
            machine: "Mac mini",
            title: "Frosted recorder UI & live waveform",
            tools: ["Write", "Edit"],
            files: 6,
            insertions: 418,
            deletions: 12
        ),
        DemoCard(
            agentID: "codex",
            agentName: "Codex",
            machine: "Linux Server",
            title: "End-to-end tests & preview deployment",
            tools: ["Bash", "pytest"],
            files: 4,
            insertions: 165,
            deletions: 0
        ),
    ]

    var body: some View {
        VStack(alignment: .leading, spacing: 7) {
            wishBubble(visible: still || wishShown)
            VStack(spacing: 6) {
                if cardCount > 0 {
                    sessionCard(cards[0], state: still ? .done : cardStates[0], ticks: cardTicks[0])
                }
                if cardCount > 1 {
                    sessionCard(cards[1], state: still ? .done : cardStates[1], ticks: cardTicks[1])
                }
                if cardCount > 2 {
                    sessionCard(cards[2], state: still ? .done : cardStates[2], ticks: cardTicks[2])
                }
            }
            .padding(.trailing, 16)
            replyBubble(visible: still || replyShown)
        }
        .padding(.horizontal, 16)
        .allowsHitTesting(false)
        .accessibilityHidden(true)
        .task(id: still) {
            guard !still else { return }
            try? await Task.sleep(for: .seconds(after))
            while !Task.isCancelled {
                reset()
                try? await Task.sleep(for: .milliseconds(100))
                withAnimation(.smooth(duration: 0.42)) { wishShown = true }

                let tickTask = Task {
                    while !Task.isCancelled {
                        try? await Task.sleep(for: .milliseconds(650))
                        guard !Task.isCancelled else { return }
                        for i in 0 ..< cardCount where cardStates[i] == .running {
                            cardTicks[i] += 1
                        }
                    }
                }

                try? await Task.sleep(for: .milliseconds(550))
                for i in 0 ..< cardCount {
                    if i > 0 { try? await Task.sleep(for: .milliseconds(300)) }
                    withAnimation(.smooth(duration: 0.4)) { cardStates[i] = .running }
                }

                try? await Task.sleep(for: .milliseconds(1450))
                for i in 0 ..< cardCount {
                    if i > 0 { try? await Task.sleep(for: .milliseconds(620)) }
                    withAnimation(.smooth(duration: 0.35)) { cardStates[i] = .done }
                }
                tickTask.cancel()

                try? await Task.sleep(for: .milliseconds(400))
                withAnimation(.smooth(duration: 0.42)) { replyShown = true }

                try? await Task.sleep(for: .seconds(5.5))
                withAnimation(.easeOut(duration: 0.45)) { reset() }
                try? await Task.sleep(for: .milliseconds(650))
            }
        }
    }

    private func reset() {
        wishShown = false
        cardStates = [.hidden, .hidden, .hidden]
        cardTicks = [1, 1, 1]
        replyShown = false
    }

    private func wishBubble(visible: Bool) -> some View {
        let shape = UnevenRoundedRectangle(topLeadingRadius: 18, bottomLeadingRadius: 18, bottomTrailingRadius: 6, topTrailingRadius: 18, style: .continuous)
        return HStack {
            Spacer(minLength: 42)
            Text("Build a minimal local voice notes app with live transcription and semantic search, run the tests, and ship a preview.")
                .font(.subheadline)
                .foregroundStyle(.white.opacity(0.95))
                .fixedSize(horizontal: false, vertical: true)
                .padding(.horizontal, 13).padding(.vertical, 8.5)
                .background(Ink.aurora[1].opacity(0.20), in: shape)
                .overlay(shape.strokeBorder(Ink.aurora[1].opacity(0.46), lineWidth: 0.5))
        }
        .opacity(visible ? 1 : 0)
        .scaleEffect(visible ? 1 : 0.97, anchor: .bottomTrailing)
        .offset(y: visible ? 0 : 10)
    }

    /// Mirrors `HerSessionCard` (HerConversation.swift): 30pt `AgentLogo`, shimmering title and
    /// monospaced tool + timer while running, then diff stats and a green checkmark when done.
    private func sessionCard(_ c: DemoCard, state: CardState, ticks: Int) -> some View {
        let shape = RoundedRectangle(cornerRadius: 18, style: .continuous)
        let visible = state != .hidden
        let running = state == .running
        let done = state == .done
        let tool = c.tools[min(c.tools.count - 1, max(0, (ticks - 1) / 2))]
        return HStack(alignment: .top, spacing: 10) {
            AgentLogo(id: c.agentID, size: 30, running: running)
                .padding(.top, 1)
            VStack(alignment: .leading, spacing: 2) {
                Text(c.title)
                    .font(.subheadline.weight(.semibold))
                    .lineLimit(1)
                    .shimmer(running)
                Text(verbatim: "\(c.agentName) · \(c.machine)")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                Group {
                    if done {
                        HStack(spacing: 6) {
                            Text("\(c.files) files")
                            Text(verbatim: "+\(c.insertions)").foregroundStyle(.green)
                            Text(verbatim: "−\(c.deletions)").foregroundStyle(.red)
                        }
                        .font(.caption).foregroundStyle(.secondary).monospacedDigit()
                    } else {
                        HStack(spacing: 6) {
                            Text(verbatim: tool).font(.caption.monospaced()).foregroundStyle(.white.opacity(0.68))
                            Text(verbatim: formatSeconds(ticks)).font(.caption).monospacedDigit().foregroundStyle(.secondary)
                        }
                    }
                }
                .padding(.top, 1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            Image(systemName: "checkmark.circle.fill")
                .font(.system(size: 16))
                .foregroundStyle(.green)
                .frame(width: 20, height: 20)
                .opacity(done ? 1 : 0)
                .scaleEffect(done ? 1 : 0.6)
        }
        .padding(.horizontal, 12).padding(.vertical, 8.5)
        .background(Ink.card, in: shape)
        .overlay(shape.strokeBorder(running ? Ink.accentText.opacity(0.28) : Ink.hairline, lineWidth: 0.5))
        .opacity(visible ? 1 : 0)
        .scaleEffect(visible ? 1 : 0.98, anchor: .bottomLeading)
        .offset(y: visible ? 0 : 10)
    }

    private func replyBubble(visible: Bool) -> some View {
        let shape = UnevenRoundedRectangle(topLeadingRadius: 18, bottomLeadingRadius: 6, bottomTrailingRadius: 18, topTrailingRadius: 18, style: .continuous)
        return HStack(alignment: .bottom, spacing: 8) {
            HerAvatar(size: 30)
            Text("All **18/18** tests passed and the preview is live. Changes are on branch `feat/voice-notes`, ready whenever you want to merge.")
                .font(.footnote)
                .foregroundStyle(.white.opacity(0.90))
                .fixedSize(horizontal: false, vertical: true)
                .padding(.horizontal, 13).padding(.vertical, 8.5)
                .background(Ink.card, in: shape)
                .overlay(shape.strokeBorder(Ink.hairline, lineWidth: 0.5))
        }
        .padding(.trailing, 16)
        .opacity(visible ? 1 : 0)
        .scaleEffect(visible ? 1 : 0.98, anchor: .bottomLeading)
        .offset(y: visible ? 0 : 10)
    }

    private func formatSeconds(_ total: Int) -> String {
        "\(total / 60):\(String(format: "%02d", total % 60))"
    }
}

/// Once, after this iPhone erased everything (or was erased from another
/// device): what was done, and who erases the next time it connects.
struct ErasedNote: View {
    @Environment(AppModel.self) private var model
    @AppStorage("erasedSeen") private var seen = ""

    var body: some View {
        let e = model.status.erased
        let id = e.eraseID.isEmpty ? String(e.at.seconds) : e.eraseID
        if model.status.hasErased && seen != id {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: e.by.isEmpty ? "checkmark.circle.fill" : "info.circle.fill").foregroundStyle(.secondary)
                VStack(alignment: .leading, spacing: 3) {
                    Text(e.by.isEmpty ? String(localized: "Hermesh erased everything") : String(localized: "You erased everything in Hermesh on “\(e.by)”"))
                        .font(.subheadline.weight(.semibold))
                    if !e.by.isEmpty { Text("Hermesh on this iPhone is erased too.") }
                    if !e.pending.isEmpty { Text("\(listText(e.pending)) were offline: reset or pair each again when you next use it.") }
                }
                .font(.footnote).foregroundStyle(.secondary)
                Spacer(minLength: 0)
                Button { seen = id } label: { Image(systemName: "xmark").font(.footnote.weight(.semibold)) }
                    .buttonStyle(.plain).foregroundStyle(.tertiary)
                    .accessibilityLabel(Text("Close"))
            }
            .padding(12)
            .background(.fill.tertiary, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("erased-note")
        }
    }
}
