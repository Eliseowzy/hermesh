import CoreImage.CIFilterBuiltins
import HermeshKit
import HermeshProto
import HermeshSessions
import SwiftUI

// Sharing a session with another person to observe (docs/collaboration.md §3): the owner's share panel, an invite
// link's acceptance, who is here, the observer's bar in the composer's place, and Settings › Sharing. The desktop
// app has the same (apps/desktop/src/renderer/src/share), in the same words.

/// A person's picture, else their initial on a colour of their own.
struct PersonAvatar: View {
    let person: SharePerson?
    var size: CGFloat = 28

    var body: some View {
        Group {
            if let url = URL(string: person?.avatarURL.trimmingCharacters(in: .whitespaces) ?? ""), url.scheme == "https" {
                AsyncImage(url: url) { phase in
                    if let image = phase.image { image.resizable().scaledToFill() } else { initial }
                }
            } else {
                initial
            }
        }
        .frame(width: size, height: size)
        .clipShape(.circle)
        .accessibilityHidden(true)
    }

    private var initial: some View {
        Text(verbatim: String(personName(person).prefix(1)).uppercased())
            .font(.system(size: size * 0.45, weight: .semibold))
            .foregroundStyle(.white)
            .frame(width: size, height: size)
            .background(Self.color(person?.ownerID ?? ""))
    }

    /// A colour of the person's own, the same every time.
    static func color(_ id: String) -> Color {
        let colors: [Color] = [.blue, .indigo, .purple, .pink, .orange, .teal, .green, .brown]
        let sum = id.unicodeScalars.reduce(0) { ($0 &* 31 &+ Int($1.value)) & 0xFFFF }
        return colors[sum % colors.count]
    }
}

/// The people who can see a session, overlapping: lit while they have it open, faded otherwise. Only pictures (§3.4).
struct ShareFaces: View {
    let faces: [ShareFace]
    var size: CGFloat = 26

    var body: some View {
        HStack(spacing: -size * 0.32) {
            ForEach(faces.prefix(3)) { f in
                PersonAvatar(person: f.person, size: size)
                    .overlay(Circle().strokeBorder(Color(.systemBackground), lineWidth: 1.5))
                    .overlay(alignment: .bottomTrailing) {
                        if f.online {
                            Circle().fill(.green).frame(width: size * 0.32, height: size * 0.32)
                                .overlay(Circle().strokeBorder(Color(.systemBackground), lineWidth: 1.5))
                        }
                    }
                    .opacity(f.online ? 1 : 0.45)
            }
        }
    }

    static func label(_ faces: [ShareFace]) -> String {
        let n = faces.filter(\.online).count
        return n == 0 ? String(localized: "Nobody online") : String(localized: "\(n) online")
    }
}

/// A row for one person: picture, name, a line under it, and their role.
private struct PersonRow<Trailing: View>: View {
    let person: SharePerson?
    var me = false
    let role: String
    var status: String?
    var live = false
    var id = ""
    @ViewBuilder var trailing: () -> Trailing

    var body: some View {
        HStack(spacing: 12) {
            HStack(spacing: 12) {
                PersonAvatar(person: person, size: 34)
                VStack(alignment: .leading, spacing: 2) {
                    Text(me ? String(localized: "\(personName(person)) (you)") : personName(person)).lineLimit(1)
                    if let status {
                        Text(status).font(.footnote).foregroundStyle(live ? Color.green : .secondary).lineLimit(1)
                    }
                }
                Spacer(minLength: 8)
                Text(role).font(.footnote).foregroundStyle(.secondary)
            }
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier(id)
            trailing()
        }
    }
}

extension PersonRow where Trailing == EmptyView {
    init(person: SharePerson?, me: Bool = false, role: String, status: String? = nil, live: Bool = false) {
        self.init(person: person, me: me, role: role, status: status, live: live, id: "") { EmptyView() }
    }
}

/// Whether the first invite already said that the other person sees this account's nickname (§3.1).
private let nickShownKey = "share.nickShown"

/// The owner's share panel for one of their sessions (§3.1): invite by email or by a link, who it is shared with,
/// requests to answer, and invites by email nobody took yet.
struct SharePanel: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let sessionID: String

    @State private var email = ""
    @State private var invite: (link: String, days: Int)?
    @State private var qr = false
    /// The nickname asked for before the first invite (nil while not asked), and what it was asked for.
    @State private var nick: String?
    @State private var thenEmail = false
    @State private var busy = false
    @State private var error = ""
    @State private var revoking: SessionShare?
    @FocusState private var emailFocused: Bool

    private var session: Session? { model.session(sessionID) }

    var body: some View {
        let sh = model.sharing
        let shares = model.shares(of: sessionID)
        let requests = model.shareRequests(of: sessionID)
        let emailed = model.emailInvites(of: sessionID)
        let presence = model.presence(of: sessionID)
        let old = session.map { sh.outdatedMachineIds.contains($0.machineID) } ?? false
        NavigationStack {
            ScrollViewReader { scroller in
            List {
                Section {
                    Text("They can only view. They can’t send messages or do anything.")
                        .font(.subheadline).foregroundStyle(.secondary)
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets(top: 0, leading: 4, bottom: 0, trailing: 4))
                }
                if old, let s = session {
                    Section {
                        Text("Hermesh on “\(model.machineName(s.machineID))” is too old to be observed. Update it to share this session.")
                            .font(.subheadline)
                            .accessibilityIdentifier("share-outdated")
                    }
                }
                if sh.byEmail && nick == nil && !old {
                    Section {
                        HStack(spacing: 10) {
                            TextField("Their email address", text: $email)
                                .keyboardType(.emailAddress).textContentType(.emailAddress)
                                .textInputAutocapitalization(.never).autocorrectionDisabled()
                                .submitLabel(.send)
                                .focused($emailFocused)
                                .onSubmit { if ShareLinks.looksLikeEmail(email) && !busy { asked(email: true) } }
                                .onChange(of: email) { error = "" }
                                .accessibilityIdentifier("share-email")
                            Button("Send invite") { asked(email: true) }
                                .buttonStyle(.borderless)
                                .disabled(busy || !ShareLinks.looksLikeEmail(email))
                                .accessibilityIdentifier("share-email-go")
                        }
                    } footer: {
                        Text("The email shows them your address and name.")
                    }
                }
                Section {
                    PersonRow(person: model.me, me: true, role: String(localized: "Owner"))
                    ForEach(shares, id: \.shareID) { s in
                        let x = status(s.person, presence)
                        PersonRow(person: s.person, role: String(localized: "Observer"), status: x.text, live: x.live, id: "share-person") {
                            Button("Remove") { revoking = s }
                                .buttonStyle(.borderless).foregroundStyle(.red)
                                .disabled(busy)
                                .accessibilityIdentifier("share-revoke")
                        }
                    }
                }
                if !requests.isEmpty {
                    Section("To Confirm") {
                        ForEach(requests, id: \.offerID) { r in request(r) }
                    }
                }
                if !emailed.isEmpty {
                    Section("Pending") {
                        ForEach(emailed, id: \.offerID) { e in
                            HStack(spacing: 12) {
                                Image(systemName: "envelope").frame(width: 34, height: 34)
                                    .background(Color(.tertiarySystemFill), in: Circle())
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(verbatim: e.email).lineLimit(1)
                                    Text("\(ShareLinks.daysLeft(e.hasExpiresAt ? e.expiresAt.date : nil)) days left")
                                        .font(.footnote).foregroundStyle(.secondary)
                                }
                                .accessibilityElement(children: .combine)
                                .accessibilityIdentifier("share-emailed")
                                Spacer(minLength: 8)
                                Button("Withdraw") { withdraw(e) }
                                    .buttonStyle(.borderless).disabled(busy)
                                    .accessibilityIdentifier("share-withdraw")
                            }
                        }
                    }
                }
                if let n = nick {
                    Section {
                        TextField("Nickname", text: Binding(get: { n }, set: { nick = String($0.prefix(32)); error = "" }))
                            .submitLabel(.continue)
                            .onSubmit { nickGo() }
                            .accessibilityIdentifier("share-nick")
                        Button("Continue") { nickGo() }
                            .disabled(busy || n.trimmingCharacters(in: .whitespaces).isEmpty)
                            .accessibilityIdentifier("share-nick-go")
                    } header: {
                        Text("They’ll see your nickname").id("nick-step")
                    } footer: {
                        Text("What the people you share sessions with see. Your picture comes from how you sign in.")
                    }
                }
                if let invite {
                    Section {
                        Text(verbatim: invite.link).font(.footnote.monospaced()).textSelection(.enabled).lineLimit(3)
                            .accessibilityIdentifier("share-link")
                        if qr {
                            ShareQRCode(text: invite.link).frame(maxWidth: 200).frame(maxWidth: .infinity)
                        }
                        CopyShareButtons(text: invite.link)
                            .listRowBackground(Color.clear)
                            .listRowInsets(EdgeInsets())
                    } header: {
                        HStack {
                            Text("Invite Link").id("invite-link")
                            Spacer()
                            Button(qr ? "Hide QR Code" : "QR Code") { qr.toggle() }.font(.footnote).textCase(nil)
                        }
                    } footer: {
                        Text("One person only · valid for \(invite.days) days")
                    }
                } else if nick == nil && !old {
                    Section {
                        Button { asked(email: false) } label: { Label("Copy Invite Link", systemImage: "link") }
                            .disabled(busy)
                            .accessibilityIdentifier("share-invite")
                    }
                }
                if !error.isEmpty {
                    Section { Text(error).foregroundStyle(.red).font(.footnote) }
                }
            }
            // The nickname asked for and the link just made, in sight: below the people, they can start past the
            // sheet's foot.
            .onChange(of: nick != nil) { _, asked in
                if asked { withAnimation { scroller.scrollTo("nick-step", anchor: .top) } }
            }
            .onChange(of: invite?.link) { _, link in
                if link != nil { withAnimation { scroller.scrollTo("invite-link", anchor: .top) } }
            }
            }
            .navigationTitle(Text("Invite to Collaborate"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() }.accessibilityIdentifier("share-done") }
            }
            .alert(Text("Stop sharing with “\(personName(revoking?.person))”?"), isPresented: Binding(get: { revoking != nil }, set: { if !$0 { revoking = nil } })) {
                Button("Cancel", role: .cancel) { revoking = nil }
                Button("Stop Sharing", role: .destructive) { if let s = revoking { revoke(s) } }
                    .accessibilityIdentifier("share-revoke-go")
            } message: {
                Text("They can no longer see this session, and what their devices saved of it is cleared.")
            }
        }
        .accessibilityIdentifier("share-panel")
    }

    private func request(_ r: ShareRequest) -> some View {
        let name = personName(r.requester)
        let hint = [r.requester.provider, r.requester.accountHint].filter { !$0.isEmpty }.joined(separator: " · ")
        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 12) {
                PersonAvatar(person: r.requester, size: 34)
                VStack(alignment: .leading, spacing: 2) {
                    Text("\(name) accepted your invite and waits for you to confirm").lineLimit(2)
                    if !hint.isEmpty { Text(verbatim: hint).font(.footnote).foregroundStyle(.secondary) }
                    if !r.email.isEmpty {
                        Text("Invited by email · \(r.email)").font(.footnote).foregroundStyle(.secondary)
                            .accessibilityIdentifier("share-request-email")
                    }
                }
            }
            HStack(spacing: 10) {
                Button { decline(r) } label: { Text("Decline").frame(maxWidth: .infinity) }
                    .buttonStyle(.glass)
                    .accessibilityIdentifier("share-decline")
                Button { approve(r) } label: { Text("Confirm…").frame(maxWidth: .infinity) }
                    .buttonStyle(.glassProminent)
                    .accessibilityIdentifier("share-approve")
            }
            .controlSize(.regular)
            .disabled(busy)
        }
        .padding(.vertical, 4)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("share-request")
    }

    private func status(_ person: SharePerson, _ p: SessionPresence?) -> (text: String, live: Bool) {
        let v = p?.viewers.first { $0.person.ownerID == person.ownerID }
        if v?.online == true { return (String(localized: "Online"), true) }
        if let v, v.hasLastSeen {
            return (String(localized: "Viewed \(v.lastSeen.date.formatted(.relative(presentation: .named)))"), false)
        }
        return (String(localized: "Hasn’t opened it yet"), false)
    }

    /// The first invite says once that the other person sees this account's nickname, and lets it be changed
    /// (§3.1); one is needed.
    private func asked(email: Bool) {
        thenEmail = email
        emailFocused = false
        if model.sharing.accountName.isEmpty || !UserDefaults.standard.bool(forKey: nickShownKey) {
            nick = model.sharing.accountName
        } else if email {
            sendEmail()
        } else {
            makeInvite()
        }
    }

    private func nickGo() {
        let name = (nick ?? "").trimmingCharacters(in: .whitespaces)
        guard !name.isEmpty else { return }
        run {
            if name != model.sharing.accountName { try await model.setAccountName(name) }
            UserDefaults.standard.set(true, forKey: nickShownKey)
            nick = nil
            if thenEmail { try await sendEmailNow() } else { try await makeInviteNow() }
        }
    }

    private func makeInvite() { run { try await makeInviteNow() } }

    /// Made to be sent on: copied at once, and the link stays on screen to copy or send again.
    private func makeInviteNow() async throws {
        guard let s = session else { return }
        let r = try await model.createShareInvite(machineID: s.machineID, sessionID: sessionID)
        invite = (r.link, ShareLinks.daysLeft(r.hasExpiresAt ? r.expiresAt.date : nil))
        qr = false
        UIPasteboard.general.string = r.link
        model.show(String(localized: "Copied"))
    }

    private func sendEmail() { run { try await sendEmailNow() } }

    private func sendEmailNow() async throws {
        guard let s = session else { return }
        let to = email.trimmingCharacters(in: .whitespaces).lowercased()
        do {
            let already = try await model.inviteByEmail(machineID: s.machineID, sessionID: sessionID, email: to)
            model.show(already ? String(localized: "\(to) was already invited and hasn't accepted yet") : String(localized: "Invite sent to \(to)"))
            email = ""
        } catch {
            throw ShareProblem(text: ShareLinks.emailError(error))
        }
    }

    private func approve(_ r: ShareRequest) {
        let name = personName(r.requester)
        run {
            try await model.approveShare(r)
            Haptic.success.play()
            model.show(String(localized: "Shared with \(name)"))
        }
    }

    private func decline(_ r: ShareRequest) {
        let name = personName(r.requester)
        run {
            try await model.declineShare(offerID: r.offerID)
            model.show(String(localized: "Declined \(name)’s request"))
        }
    }

    private func withdraw(_ e: EmailInvite) {
        run {
            try await model.declineShare(offerID: e.offerID)
            model.show(String(localized: "Withdrew the invite to \(e.email)"))
        }
    }

    private func revoke(_ s: SessionShare) {
        let name = personName(s.person)
        revoking = nil
        run {
            try await model.revokeShare(s.shareID)
            model.show(String(localized: "Stopped sharing with \(name)"))
        }
    }

    private func run(_ work: @escaping () async throws -> Void) {
        busy = true
        error = ""
        Task {
            defer { busy = false }
            do { try await work() } catch {
                self.error = (error as? ShareProblem)?.text ?? (error as? APIError)?.message ?? error.localizedDescription
            }
        }
    }
}

/// An error already in the app's words.
private struct ShareProblem: Error {
    let text: String
}

/// A QR code of a text, black on white.
private struct ShareQRCode: View {
    let text: String

    var body: some View {
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data(text.utf8)
        return Group {
            if let out = filter.outputImage, let image = CIContext().createCGImage(out, from: out.extent) {
                Image(decorative: image, scale: 1).interpolation(.none).resizable().scaledToFit()
                    .padding(10).background(.white, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            }
        }
    }
}

/// An invite link opened on this device (§3.2): who made it, as the center knows them (a link names nobody), what
/// they will see of this account, Accept; then the wait for the owner.
struct AcceptShareSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let link: String

    @State private var sharer: SharePerson?
    @State private var failed = ""
    @State private var nick = ""
    @State private var accepted = false
    @State private var busy = false
    @State private var error = ""

    var body: some View {
        NavigationStack {
            Group {
                if !failed.isEmpty {
                    centered(person: nil, title: Text("This invite can’t be opened"), titleID: "share-accept-failed", body: Text(failed)) {
                        Button { dismiss() } label: { Text("OK").frame(maxWidth: .infinity) }.buttonStyle(.glassProminent)
                    }
                } else if let sharer {
                    let who = personName(sharer)
                    if accepted {
                        centered(person: sharer, title: Text("Waiting for \(who) to confirm"), titleID: "share-accepted",
                                 body: Text("Once they confirm, the session appears in the menu under Shared with Me.")) {
                            Button { dismiss() } label: { Text("OK").frame(maxWidth: .infinity) }.buttonStyle(.glassProminent)
                                .accessibilityIdentifier("share-accepted-ok")
                        }
                    } else {
                        form(sharer, who)
                    }
                } else {
                    ProgressView("Checking this link…").frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            }
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { CloseButton() }
        }
        .task {
            nick = model.sharing.accountName
            do { sharer = try await model.previewShareInvite(link) } catch { failed = ShareLinks.inviteError(error) }
        }
    }

    private func form(_ sharer: SharePerson, _ who: String) -> some View {
        List {
            Section {
                VStack(spacing: 10) {
                    PersonAvatar(person: sharer, size: 64)
                    Text("\(who) invites you to observe a session").font(.title3.weight(.semibold)).multilineTextAlignment(.center)
                    Text("The name and picture come from their Hermesh account.").font(.footnote).foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                    Text("Once you accept, \(who) confirms on their device. You see nothing until then. While you watch, the people who can see this session see your nickname, picture and whether you’re online.")
                        .font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center)
                }
                .frame(maxWidth: .infinity)
                .listRowBackground(Color.clear)
            }
            Section {
                TextField("Nickname", text: Binding(get: { nick }, set: { nick = String($0.prefix(32)); error = "" }))
                    .accessibilityIdentifier("share-accept-nick")
            } header: {
                Text("They’ll see")
            } footer: {
                Text("You can change your nickname. They’ll also see your picture, how you sign in and your email address, partly hidden.")
            }
            if !error.isEmpty {
                Section { Text(error).foregroundStyle(.red).font(.footnote) }
            }
            Section {
                VStack(spacing: 10) {
                    Button { accept() } label: { Text("Accept").frame(maxWidth: .infinity) }
                        .buttonStyle(.glassProminent)
                        .disabled(busy || nick.trimmingCharacters(in: .whitespaces).isEmpty)
                        .accessibilityIdentifier("share-accept-go")
                    Button { dismiss() } label: { Text("Not Now").frame(maxWidth: .infinity) }
                        .buttonStyle(.glass)
                        .disabled(busy)
                }
                .controlSize(.large)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets())
            }
        }
        .accessibilityIdentifier("share-accept")
    }

    private func centered<Actions: View>(person: SharePerson?, title: Text, titleID: String, body: Text,
                                         @ViewBuilder actions: () -> Actions) -> some View {
        VStack(spacing: 14) {
            Spacer()
            if let person { PersonAvatar(person: person, size: 64) }
            title.font(.title3.weight(.semibold)).multilineTextAlignment(.center).accessibilityIdentifier(titleID)
            body.font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center)
            Spacer()
            actions().controlSize(.large)
        }
        .padding(24)
    }

    private func accept() {
        let n = nick.trimmingCharacters(in: .whitespaces)
        guard !n.isEmpty else { return }
        busy = true
        error = ""
        Task {
            defer { busy = false }
            do {
                if n != model.sharing.accountName { try await model.setAccountName(n) }
                do { try await model.acceptShareInvite(link) } catch { throw ShareProblem(text: ShareLinks.inviteError(error)) }
                UserDefaults.standard.set(true, forKey: nickShownKey)
                accepted = true
            } catch {
                self.error = (error as? ShareProblem)?.text ?? (error as? APIError)?.message ?? error.localizedDescription
            }
        }
    }
}

/// For an observer: who can see the session, and who has it open now (§3.4).
struct ShareWhoSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let sessionID: String

    var body: some View {
        let shared = model.sharedSession(sessionID)
        let p = model.presence(of: sessionID)
        let online = String(localized: "Online")
        NavigationStack {
            List {
                Section {
                    PersonRow(person: shared?.sharer, role: String(localized: "Owner"), status: p?.ownerOnline == true ? online : nil, live: true)
                    PersonRow(person: model.me, me: true, role: String(localized: "Observer"))
                    ForEach((p?.viewers ?? []).filter { $0.hasPerson && $0.person.ownerID != model.status.ownerID }, id: \.person.ownerID) { v in
                        PersonRow(person: v.person, role: String(localized: "Observer"), status: v.online ? online : nil, live: true)
                    }
                } header: {
                    Text("The people who can see this session, and who has it open now.").textCase(nil)
                } footer: {
                    Text("Everyone on this list sees the same session.")
                }
            }
            .navigationTitle(Text("Who’s Here"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } }
            }
        }
        .accessibilityIdentifier("share-who")
    }
}

/// In the composer's place on a shared session (§3.2): it can only be watched; the people who can see it at the end
/// (§3.4).
struct ObserverBar: View {
    @Environment(AppModel.self) private var model
    let sessionID: String
    let name: String

    var body: some View {
        let faces = model.faces(of: sessionID)
        HStack(spacing: 10) {
            Image(systemName: "eye").foregroundStyle(.secondary)
            (Text("Observing only").fontWeight(.semibold) + Text(verbatim: " · ") + Text("This is \(name)’s session. You can’t send messages."))
                .font(.subheadline).foregroundStyle(.secondary)
                .lineLimit(2)
                .frame(maxWidth: .infinity, alignment: .leading)
            if !faces.isEmpty {
                Button { model.sheet = .shareWho(sessionID) } label: { ShareFaces(faces: faces, size: 24) }
                    .buttonStyle(.plain)
                    .accessibilityLabel(ShareFaces.label(faces))
                    .accessibilityIdentifier("share-faces")
            }
        }
        .padding(.horizontal, 16).padding(.vertical, 12)
        .glassEffect(.regular, in: .rect(cornerRadius: 24))
        .padding(.horizontal, 12)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("observer-bar")
    }
}

/// A request of the session's (a permission, a question, a plan) shown to an observer: what it asks, not to be
/// answered (§3.2).
struct ObserverRequest<Content: View>: View {
    let name: String
    @ViewBuilder var content: () -> Content

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("Waiting for \(name)").font(.footnote.weight(.semibold)).foregroundStyle(.secondary).padding(.horizontal, 16)
            content().disabled(true).opacity(0.7)
            Text("Only \(name) can answer.").font(.footnote).foregroundStyle(.secondary).padding(.horizontal, 16)
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("observer-request")
    }
}

/// A shared session its owner stopped sharing while it was open (§3.2).
struct SharedGoneView: View {
    let name: String
    let ok: () -> Void

    var body: some View {
        VStack(spacing: 14) {
            Image(systemName: "link").font(.largeTitle).foregroundStyle(.secondary)
            Text("\(name) stopped sharing this session").font(.title3.weight(.semibold)).multilineTextAlignment(.center)
            Text("What this device saved of it is cleared. To see it again, \(name) needs to invite you again.")
                .font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center)
            Button { ok() } label: { Text("OK").frame(maxWidth: 240) }.buttonStyle(.glassProminent).controlSize(.large)
        }
        .padding(32)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("share-gone")
    }
}

/// Account › Nickname: the name the people this owner shares with see (§3.1).
struct NicknameRow: View {
    @Environment(AppModel.self) private var model
    @State private var draft: String?
    @State private var busy = false
    @State private var error = ""

    var body: some View {
        let name = model.sharing.accountName
        Section {
            if let d = draft {
                TextField("Nickname", text: Binding(get: { d }, set: { draft = String($0.prefix(32)); error = "" }))
                    .submitLabel(.done)
                    .onSubmit { save() }
                    .accessibilityIdentifier("nickname-input")
                HStack {
                    Button("Cancel") { draft = nil }.buttonStyle(.borderless)
                    Spacer()
                    Button("Save") { save() }.buttonStyle(.borderless).fontWeight(.semibold)
                        .disabled(busy || d.trimmingCharacters(in: .whitespaces).isEmpty)
                        .accessibilityIdentifier("nickname-save")
                }
            } else {
                Button { draft = name } label: {
                    LabeledContent("Nickname") { Text(name.isEmpty ? String(localized: "Not set") : name) }
                }
                .tint(.primary)
                .accessibilityIdentifier("nickname-row")
            }
        } footer: {
            Text(error.isEmpty ? String(localized: "What the people you share sessions with see. Your picture comes from how you sign in.") : error)
                .foregroundStyle(error.isEmpty ? Color.secondary : .red)
        }
    }

    private func save() {
        let n = (draft ?? "").trimmingCharacters(in: .whitespaces)
        guard !n.isEmpty else { return }
        busy = true
        Task {
            defer { busy = false }
            do {
                try await model.setAccountName(n)
                draft = nil
            } catch {
                self.error = (error as? APIError)?.message ?? error.localizedDescription
            }
        }
    }
}

/// Settings › Sharing: what this owner shares, by person, and what others share with it (§3.1).
struct SharingSettingsView: View {
    @Environment(AppModel.self) private var model
    @State private var revoking: (name: String, shares: [SessionShare])?
    @State private var removing: SharedSession?

    var body: some View {
        let mine = model.sharesByPerson
        let withMe = model.sharing.sharedWithMe
        List {
            NicknameRow()
            if mine.isEmpty {
                Section("Shared by Me") {
                    Text("You don’t share any sessions. Share one from its ⋯ menu.").foregroundStyle(.secondary)
                }
            }
            ForEach(mine, id: \.person.ownerID) { group in
                let name = personName(group.person)
                Section {
                    ForEach(group.shares, id: \.shareID) { s in
                        HStack {
                            Text(verbatim: model.session(s.sessionID)?.displayTitle ?? s.sessionID).lineLimit(1)
                                .accessibilityIdentifier("sharing-share")
                            Spacer(minLength: 8)
                            Button("Stop Sharing") { revoking = (name, [s]) }.buttonStyle(.borderless).foregroundStyle(.red)
                        }
                    }
                } header: {
                    HStack(spacing: 8) {
                        PersonAvatar(person: group.person, size: 22)
                        Text(verbatim: name).textCase(nil)
                        Text("\(group.shares.count) sessions").textCase(nil)
                        Spacer()
                        if group.shares.count > 1 {
                            Button("Stop Sharing All") { revoking = (name, group.shares) }.font(.footnote).textCase(nil)
                        }
                    }
                }
            }
            Section("Shared with Me") {
                if withMe.isEmpty {
                    Text("Nobody shares a session with you.").foregroundStyle(.secondary)
                }
                ForEach(withMe, id: \.shareID) { x in
                    HStack(spacing: 12) {
                        PersonAvatar(person: x.sharer, size: 28)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(verbatim: x.hasSession ? x.session.displayTitle : "…").lineLimit(1)
                            Text(verbatim: personName(x.sharer)).font(.footnote).foregroundStyle(.secondary)
                        }
                        .accessibilityElement(children: .combine)
                        .accessibilityIdentifier("sharing-with-me")
                        Spacer(minLength: 8)
                        Button("Remove") { removing = x }.buttonStyle(.borderless).foregroundStyle(.red)
                    }
                }
            }
        }
        .navigationTitle(Text("Sharing"))
        .alert(Text("Stop sharing with “\(revoking?.name ?? "")”?"), isPresented: Binding(get: { revoking != nil }, set: { if !$0 { revoking = nil } })) {
            Button("Cancel", role: .cancel) { revoking = nil }
            Button("Stop Sharing", role: .destructive) {
                guard let r = revoking else { return }
                revoking = nil
                Task {
                    do {
                        for s in r.shares { try await model.revokeShare(s.shareID) }
                        model.show(String(localized: "Stopped sharing with \(r.name)"))
                    } catch { model.report(error) }
                }
            }
        } message: {
            Text("They can no longer see this session, and what their devices saved of it is cleared.")
        }
        .alert(Text("Remove this share?"), isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } })) {
            Button("Cancel", role: .cancel) { removing = nil }
            Button("Remove", role: .destructive) {
                guard let x = removing else { return }
                removing = nil
                Task {
                    do {
                        try await model.dropShare(x.shareID)
                        model.show(String(localized: "Removed the share"))
                    } catch { model.report(error) }
                }
            }
        } message: {
            Text("You can no longer see this session, and what this device saved of it is cleared. To see it again, \(personName(removing?.sharer)) needs to invite you again.")
        }
    }
}

/// The menu's Shared with Me group (§3.2): sessions others share with this owner, each under whose it is, and
/// invites accepted that their owner has yet to confirm. They are not this owner's: no other row's actions.
struct SharedWithMeList: View {
    @Environment(AppModel.self) private var model
    @Environment(\.colorScheme) private var colorScheme
    var onOpen: ((String) -> Void)?

    var body: some View {
        let shared = model.sharing.sharedWithMe
        let pending = model.sharing.pending
        if !shared.isEmpty || !pending.isEmpty {
            Text("Shared with Me")
                .font(.caption.weight(.medium)).tracking(0.2)
                .foregroundStyle(Color.primary.opacity(colorScheme == .dark ? 0.40 : 0.44))
                .padding(.leading, 26).padding(.trailing, 26).padding(.top, 18).padding(.bottom, 5)
                .frame(maxWidth: .infinity, alignment: .leading)
                .accessibilityAddTraits(.isHeader)
                .plainSharedRow()
            ForEach(shared, id: \.shareID) { x in
                let sub = [personName(x.sharer), x.hasSession ? x.session.projectID : "", x.online ? "" : String(localized: "Offline")]
                    .filter { !$0.isEmpty }.joined(separator: " · ")
                row(title: x.hasSession ? x.session.displayTitle : String(localized: "\(personName(x.sharer))’s session"),
                    sub: sub, person: x.sharer, selected: model.chosenSession == x.sessionID) {
                    if let onOpen { onOpen(x.sessionID) } else { model.open(.session(x.sessionID)) }
                }
                .accessibilityIdentifier("shared-\(x.sessionID)")
            }
            ForEach(pending, id: \.offerID) { p in
                row(title: String(localized: "\(personName(p.sharer))’s session"),
                    sub: String(localized: "Waiting for \(personName(p.sharer)) to confirm"), person: p.sharer, selected: false, action: nil)
                    .accessibilityIdentifier("shared-pending")
            }
        }
    }

    private func row(title: String, sub: String, person: SharePerson, selected: Bool, action: (() -> Void)?) -> some View {
        Button { action?() } label: {
            HStack(spacing: 10) {
                PersonAvatar(person: person, size: 22)
                VStack(alignment: .leading, spacing: 1) {
                    Text(verbatim: title).lineLimit(1).foregroundStyle(action == nil ? .secondary : .primary)
                    Text(verbatim: sub).font(.footnote).foregroundStyle(.secondary).lineLimit(1)
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 16).padding(.vertical, 7)
            .frame(minHeight: 44)
            .background(selected ? AnyShapeStyle(.fill.secondary) : AnyShapeStyle(.clear), in: .capsule)
            .contentShape(.capsule)
        }
        .buttonStyle(.plain)
        .disabled(action == nil)
        .accessibilityAddTraits(selected ? .isSelected : [])
        .plainSharedRow()
    }
}

private extension View {
    func plainSharedRow() -> some View {
        listRowInsets(EdgeInsets(top: 0, leading: 10, bottom: 0, trailing: 10))
            .listRowSeparator(.hidden)
            .listRowBackground(Color.clear)
    }
}
