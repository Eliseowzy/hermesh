import HermeshKit
import HermeshProto
import HermeshSessions
import SwiftUI

// Sharing a session as a web page (docs/session-web-share.md), as the desktop app has it
// (apps/desktop/src/renderer/src/share/Publish.tsx), in the same words.

/// The share panel of one of this owner's sessions: before there is a link, what making one means; then the link,
/// who may see it, and how old the copy is.
struct PublishPanel: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let sessionID: String

    private enum Ask { case everyone, stop }
    private enum Doing { case publishing, other }

    @State private var mode: Hermesh_Publish_V1_PublishMode = .people
    /// One just made, until the list has it.
    @State private var made: PublishedSession?
    @State private var ask: Ask?
    @State private var email = ""
    @State private var doing: Doing?
    @State private var error = ""
    @FocusState private var emailFocused: Bool

    private var listed: PublishedSession? { model.published.page(of: sessionID) }

    var body: some View {
        let page = listed ?? made
        NavigationStack {
            List {
                if let page {
                    link(page)
                    who(page.mode, footer: kept(page)) { pick($0, on: page) }
                    if page.mode == .people { people(page) }
                    copy(page)
                } else {
                    who(mode, footer: nil) { mode = $0 }
                    create
                }
                if !error.isEmpty {
                    Section { Text(error).foregroundStyle(.red).font(.footnote).accessibilityIdentifier("publish-error") }
                }
            }
            .navigationTitle(Text("Share"))
            .navigationSubtitle(model.session(sessionID)?.displayTitle ?? "")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() }.accessibilityIdentifier("publish-done") }
            }
            .alert(ask == .stop ? Text("Stop sharing?") : Text("Let anyone view this?"), isPresented: Binding(get: { ask != nil }, set: { if !$0 { ask = nil } }), presenting: ask) { a in
                Button("Cancel", role: .cancel) {}
                if a == .stop {
                    Button(stopText, role: .destructive) { if let page { stop(page) } }
                        .accessibilityIdentifier("publish-stop-go")
                } else {
                    Button("Let Anyone View") { if let page { open(page) } }
                        .accessibilityIdentifier("publish-public-go")
                }
            } message: { a in
                Text(message(a, page))
            }
        }
        .accessibilityIdentifier("publish-panel")
        .onChange(of: listed) { if listed != nil { made = nil } }
        // The page's own is under this sheet.
        .overlay(alignment: .bottom) {
            if let t = model.toast {
                ToastView(toast: t) { model.toast = nil }
                    .padding(.bottom, 8)
                    .transition(.move(edge: .bottom).combined(with: .opacity))
            }
        }
        .animation(.smooth(duration: 0.35), value: model.toast)
    }

    private var stopText: String { String(localized: "publish.stop", defaultValue: "Stop Sharing") }

    /// Who may see the page, and under it what that means.
    private func who(_ now: Hermesh_Publish_V1_PublishMode, footer: String?, set: @escaping (Hermesh_Publish_V1_PublishMode) -> Void) -> some View {
        Section {
            Picker("Who can view", selection: Binding(get: { now }, set: set)) {
                Text("Specific people").tag(Hermesh_Publish_V1_PublishMode.people)
                Text("Anyone").tag(Hermesh_Publish_V1_PublishMode.public)
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .disabled(doing != nil)
            .listRowInsets(.init())
            .listRowBackground(Color.clear)
            .accessibilityIdentifier("publish-who")
        } header: {
            Text("Who can view")
        } footer: {
            VStack(alignment: .leading, spacing: 4) {
                now == .public ? Text("Anyone with the link can open it, without signing in.") : Text("They sign in, and are on your list.")
                if let footer { Text(footer) }
            }
        }
    }

    /// Whom going back to a list lets in again.
    private func kept(_ page: PublishedSession) -> String? {
        let n = page.added.count
        return page.mode == .public && n > 0 ? String(localized: "\(n) people on your list are kept, and have access again when you go back to “Specific people”.") : nil
    }

    // MARK: Before there is a link

    private var create: some View {
        Section {
            VStack(alignment: .leading, spacing: 4) {
                Text("The conversation is stored on Hermesh’s servers").fontWeight(.semibold)
                Group {
                    if mode == .public {
                        Text("Anyone with the link can view it, and Hermesh’s servers can read it. New messages aren’t added on their own. You can stop sharing at any time.")
                    } else {
                        Text("People on your list can view it, and Hermesh’s servers can read it. New messages aren’t added on their own. You can stop sharing at any time.")
                    }
                }
                .foregroundStyle(.secondary)
            }
            .font(.subheadline)
            .padding(.vertical, 2)
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("publish-notice")
            Button { publish() } label: {
                HStack(spacing: 8) {
                    if doing == .publishing { ProgressView() }
                    Text("Create Link")
                }
                .frame(maxWidth: .infinity)
            }
            .disabled(doing != nil)
            .accessibilityIdentifier("publish-create")
        }
    }

    // MARK: The page

    private func link(_ page: PublishedSession) -> some View {
        Section {
            HStack(spacing: 20) {
                Text(verbatim: page.url.replacing(/^https?:\/\//, with: "")).lineLimit(1).truncationMode(.middle)
                    .accessibilityIdentifier("publish-url")
                Spacer(minLength: 0)
                Button { copyLink(page) } label: { Image(systemName: "doc.on.doc") }
                    .accessibilityLabel(Text("Copy Link"))
                    .accessibilityIdentifier("publish-copy")
                ShareLink(item: page.url) { Image(systemName: "square.and.arrow.up") }
                    .accessibilityLabel(Text("Share…"))
            }
            .buttonStyle(.borderless)
        }
    }

    private func people(_ page: PublishedSession) -> some View {
        Section {
            HStack(spacing: 10) {
                TextField("Their email address", text: $email)
                    .keyboardType(.emailAddress).textContentType(.emailAddress)
                    .textInputAutocapitalization(.never).autocorrectionDisabled()
                    .submitLabel(.done)
                    .focused($emailFocused)
                    .onSubmit { add(to: page) }
                    .onChange(of: email) { error = "" }
                    .accessibilityIdentifier("publish-email")
                Button("Add") { add(to: page) }
                    .buttonStyle(.borderless)
                    .disabled(doing != nil || !ShareLinks.looksLikeEmail(email))
                    .accessibilityIdentifier("publish-add")
            }
            .alignmentGuide(.listRowSeparatorLeading) { _ in 0 }
            Group {
                ForEach(page.asks, id: \.viewerID) { v in request(v, page) }
                PersonRow(person: model.me, me: true, role: String(localized: "Owner"))
                ForEach(page.added, id: \.viewerID) { v in
                    PersonRow(person: viewerPerson(v), status: seen(v), id: "publish-viewer") {
                        Button("Remove") { remove(v, page) }
                            .buttonStyle(.borderless).font(.subheadline).foregroundStyle(Color.secondary).disabled(doing != nil)
                            .accessibilityIdentifier("publish-remove")
                    }
                }
            }
            // Under the names, past the pictures.
            .alignmentGuide(.listRowSeparatorLeading) { _ in 46 }
        }
    }

    private func seen(_ v: PublishedViewer) -> String {
        guard v.hasLastViewedAt else { return String(localized: "Hasn’t opened it yet") }
        return String(localized: "Viewed \(v.lastViewedAt.date.formatted(.relative(presentation: .named)))")
    }

    private func request(_ v: PublishedViewer, _ page: PublishedSession) -> some View {
        let hint = [v.provider, v.name.isEmpty ? "" : v.accountHint].filter { !$0.isEmpty }.joined(separator: " · ")
        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 12) {
                PersonAvatar(person: viewerPerson(v), size: 34)
                VStack(alignment: .leading, spacing: 2) {
                    Text(verbatim: personName(viewerPerson(v))).lineLimit(1)
                    Group {
                        if !hint.isEmpty { Text(verbatim: hint).lineLimit(1) }
                        Text("Asks to view")
                    }
                    .font(.footnote).foregroundStyle(.secondary)
                }
            }
            HStack(spacing: 10) {
                Button { answer(v, page, allow: false) } label: { Text(String(localized: "publish.decline", defaultValue: "Decline")).frame(maxWidth: .infinity) }
                    .buttonStyle(.glass)
                    .accessibilityIdentifier("publish-refuse")
                Button { answer(v, page, allow: true) } label: { Text("Allow").frame(maxWidth: .infinity) }
                    .buttonStyle(.glassProminent)
                    .accessibilityIdentifier("publish-allow")
            }
            .font(.subheadline)
            .padding(.leading, 46)
            .disabled(doing != nil)
        }
        .padding(.vertical, 4)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("publish-ask")
    }

    /// How old the copy is, with what brings it up to date, and the end of it.
    private func copy(_ page: PublishedSession) -> some View {
        let newer = model.session(sessionID).flatMap { page.newerTurns($0) }
        return Section {
            if let newer {
                Button { publish() } label: {
                    HStack(spacing: 8) {
                        Text(String(localized: "publish.update", defaultValue: "Update"))
                        Spacer(minLength: 8)
                        if doing == .publishing {
                            ProgressView()
                        } else {
                            Group { newer > 0 ? Text("\(newer) new turns since") : Text("The conversation changed since") }
                                .font(.footnote).foregroundStyle(.secondary)
                        }
                    }
                }
                .disabled(doing != nil)
                .accessibilityIdentifier("publish-update")
            }
            Button(role: .destructive) { ask = .stop } label: { Text("Stop Sharing…") }
                .disabled(doing != nil)
                .accessibilityIdentifier("publish-stop")
        } footer: {
            if page.hasCapturedAt, let when = turnTimeLine(page.capturedAt.date, previous: nil, now: model.now) {
                Text("As of \(when)").accessibilityIdentifier("publish-as-of")
            }
        }
    }

    private func message(_ a: Ask, _ page: PublishedSession?) -> String {
        if a == .stop {
            return String(localized: "The link stops working and the copy on the server is deleted. What people already saw or saved can’t be taken back. Sharing again makes a new link.")
        }
        var parts = [String(localized: "Anyone with the link can open it without signing in, and the link can be passed on.")]
        let waiting = page?.asks.count ?? 0
        if waiting > 0 { parts.append(String(localized: "\(waiting) waiting requests will be closed.")) }
        return parts.joined(separator: " ")
    }

    // MARK: Doing it

    private func copyLink(_ page: PublishedSession) {
        UIPasteboard.general.string = page.url
        model.show(String(localized: "Copied"))
    }

    private func publish() {
        run(.publishing) {
            let first = listed == nil
            let page = try await model.publishSession(sessionID, mode: mode)
            guard first else { return model.show(String(localized: "Updated to the latest")) }
            if listed == nil { made = page }
            UIPasteboard.general.string = page.url
            Haptic.success.play()
            model.show(String(localized: "Link created and copied"))
        }
    }

    private func pick(_ to: Hermesh_Publish_V1_PublishMode, on page: PublishedSession) {
        guard to != page.mode else { return }
        error = ""
        if to == .public { return ask = .everyone }
        run {
            try await model.setPublishedMode(page.publishID, to)
            model.show(String(localized: "Only people on your list can view it now"))
        }
    }

    private func open(_ page: PublishedSession) {
        run {
            try await model.setPublishedMode(page.publishID, .public)
            model.show(String(localized: "Anyone with the link can view it now"))
        }
    }

    private func stop(_ page: PublishedSession) {
        run {
            try await model.unpublishSession(page.publishID)
            model.show(String(localized: "Stopped sharing"))
            dismiss()
        }
    }

    private func add(to page: PublishedSession) {
        let to = email.trimmingCharacters(in: .whitespaces).lowercased()
        guard doing == nil, ShareLinks.looksLikeEmail(to) else { return }
        emailFocused = false
        if page.added.contains(where: { $0.email.lowercased() == to }) { return model.show(String(localized: "This address is on the list already")) }
        run {
            let mailed = try await model.addPublishedViewer(page.publishID, email: to)
            email = ""
            model.show(mailed ? String(localized: "Added, and emailed \(to)") : String(localized: "Added \(to), but no email was sent. Send them the link yourself"))
        }
    }

    private func answer(_ v: PublishedViewer, _ page: PublishedSession, allow: Bool) {
        let name = personName(viewerPerson(v))
        run {
            try await model.answerPageAsk(page.publishID, v.viewerID, allow: allow)
            model.show(allow ? String(localized: "\(name) can view it now") : String(localized: "Declined \(name)’s request"))
        }
    }

    private func remove(_ v: PublishedViewer, _ page: PublishedSession) {
        let name = personName(viewerPerson(v))
        run {
            try await model.removePublishedViewer(page.publishID, v.viewerID)
            model.show(String(localized: "Removed \(name)"))
        }
    }

    private func run(_ what: Doing = .other, _ work: @escaping () async throws -> Void) {
        guard doing == nil else { return }
        doing = what
        error = ""
        Task {
            defer { doing = nil }
            do { try await work() } catch {
                self.error = (error as? ShareProblem)?.text ?? (error as? APIError)?.message ?? error.localizedDescription
            }
        }
    }
}
