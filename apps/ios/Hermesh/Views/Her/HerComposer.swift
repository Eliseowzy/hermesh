import HermeshHer
import HermeshKit
import HermeshProto
import HermeshSessions
import PhotosUI
import SwiftUI
import UniformTypeIdentifiers

/// The composer under Her's conversation: words, photos and files, and only
/// Send; every message goes in as it is sent, and the composer is free at once
/// (docs/her-sending.md §5.1). Words pasted too long for it are attached as a
/// file of them, which Insert as Text puts back while it is short enough. Without a model, the onboarding in the
/// conversation says what to do and the composer waits.
struct HerComposer: View {
    @Environment(AppModel.self) private var model
    @Bindable var chat: HerChat
    let machine: HerMachine
    let state: HerEnvState
    let noModel: Bool
    @State private var photos: [PhotosPickerItem] = []
    /// Photos picked and still being read: they show, and Send waits for them.
    @State private var loadingPhotos = 0
    @State private var pickingPhotos = false
    @State private var pickingFiles = false
    @State private var adding = false
    @State private var connectors = false
    @State private var focused = false
    /// The field's own height, and the height it keeps: it grows at once and shrinks only once the text has been
    /// still for a moment. Typing Chinese, the letters being composed are wider than the characters they become, so
    /// at a line's end they wrap and come back with each character; held, the composer doesn't jump up and down.
    @State private var fieldHeight: CGFloat = 0
    @State private var heldHeight: CGFloat = 0
    /// The words Insert as Text just put into the field: no paste, though as long as one.
    @State private var putBack: String?

    /// Where the words go: Her, or the group or person of a chat place's conversation, as they go out there.
    private var placeholder: String {
        // A place's conversation is the one this chat is for (her session, the session's provider ref).
        let place = chat.conversation.flatMap { ref in ref.isEmpty ? nil : model.sessions.first { $0.providerSessionRef == ref && $0.isChannelPlace } }
        if let src = place?.herSource {
            return src.placeKind == "group" ? String(localized: "Message “\(src.placeName)”") : String(localized: "Message \(src.placeName)")
        }
        return String(localized: "Message \(chat.bot?.name ?? "Her")")
    }

    var body: some View {
        let draft = chat.draft
        VStack(alignment: .leading, spacing: 8) {
            if let note { Label(note, systemImage: "clock").font(.footnote).foregroundStyle(.secondary).padding(.horizontal, 12) }
            VStack(alignment: .leading, spacing: 6) {
                // What the message replies to or marks (docs/message-select-reply.md §4): above its words, until it is sent
                // or taken away.
                if !draft.quotes.isEmpty {
                    QuotesAbove(quotes: Binding(get: { chat.draft.quotes }, set: { chat.draft.quotes = $0 }), name: chat.bot?.name ?? "Her",
                                barID: "her-reply-bar", cancelID: "her-reply-cancel") { chat.marking = $0 }
                }
                if !draft.photos.isEmpty || !draft.files.isEmpty || loadingPhotos > 0 {
                    ScrollView(.horizontal) {
                        HStack(spacing: 6) {
                            ForEach(draft.photos) { p in
                                ZStack(alignment: .topTrailing) {
                                    if let picture = UIImage(data: p.data) {
                                        Image(uiImage: picture).resizable().scaledToFill().frame(width: 56, height: 56)
                                            .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                                    }
                                    Button { chat.draft.photos.removeAll { $0.id == p.id } } label: {
                                        Image(systemName: "xmark.circle.fill").symbolRenderingMode(.palette).foregroundStyle(.white, .black.opacity(0.55))
                                    }
                                    .padding(3)
                                    .accessibilityLabel(Text("Remove \(p.name)"))
                                }
                            }
                            ForEach(0 ..< loadingPhotos, id: \.self) { _ in
                                ProgressView().frame(width: 56, height: 56)
                                    .background(Palette.fill2, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                                    .accessibilityIdentifier("her-photo-loading")
                            }
                            ForEach(draft.files) { f in
                                HerChip(name: f.name) { chat.draft.files.removeAll { $0.id == f.id } }
                                if let count = f.pasted, count <= herPasteTextMax {
                                    Button("Insert as Text") { insertAsText(f) }
                                        .buttonStyle(.plain).font(.footnote.weight(.medium)).foregroundStyle(.tint)
                                        .frame(minHeight: 32).contentShape(.rect)
                                        .accessibilityIdentifier("her-pasted-as-text")
                                }
                            }
                        }
                        .padding(.horizontal, 6).padding(.top, 6)
                    }
                    .scrollIndicators(.hidden)
                }
                HStack(alignment: .bottom, spacing: 8) {
                    // A small popover out of the plus, not a Menu: a menu opens out of the composer's whole glass
                    // and takes the field away meanwhile; the popover leaves the composer as it is.
                    Button { adding = true } label: {
                        Image(systemName: "plus").font(.body.weight(.medium)).frame(width: 36, height: 36)
                            .background(Palette.fill2, in: .circle)
                    }
                    .tint(.primary)
                    .accessibilityLabel(Text("Add Photos or Files"))
                    .accessibilityIdentifier("her-attach")
                    .disabled(model.isDemo)
                    .popover(isPresented: $adding, arrowEdge: .bottom) {
                        VStack(alignment: .leading, spacing: 0) {
                            Button { add(photos: true) } label: { Label("Photos", systemImage: "photo.on.rectangle").frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 18).padding(.vertical, 12).contentShape(.rect) }
                            Button { add(photos: false) } label: { Label("Files", systemImage: "folder").frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 18).padding(.vertical, 12).contentShape(.rect) }
                            Divider().padding(.vertical, 4)
                            // The connectors' switches, and managing them, a sheet of their own.
                            Button {
                                adding = false
                                focused = false
                                hideKeyboard()
                                connectors = true
                            } label: {
                                Label("Connectors", systemImage: "powerplug").frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 18).padding(.vertical, 12).contentShape(.rect)
                            }
                            .accessibilityIdentifier("her-connectors-menu")
                        }
                        .buttonStyle(.plain)
                        .frame(width: 200)
                        .padding(.vertical, 6)
                        .presentationCompactAdaptation(.popover)
                    }
                    .sheet(isPresented: $connectors) { HerConnectorsSheet(chat: chat, machine: machine) }
                    ComposerTextView(
                        placeholder: noModel ? String(localized: "I can reply once a model is connected") : placeholder,
                        text: $chat.draft.text,
                        isFocused: $focused,
                        minLines: 1,
                        maxLines: 6
                    )
                        .padding(.vertical, 8)
                        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { h in
                            fieldHeight = h
                            if h > heldHeight || chat.draft.text.isEmpty { heldHeight = h } // sent or cleared: at once
                        }
                        .task(id: fieldHeight) {
                            guard fieldHeight < heldHeight else { return }
                            try? await Task.sleep(for: .milliseconds(800))
                            if !Task.isCancelled { heldHeight = fieldHeight }
                        }
                        .frame(minHeight: heldHeight, alignment: .top)
                        .accessibilityIdentifier("her-composer")
                        // A paste too long for the field: out of it again, and attached as a file of the words.
                        .onChange(of: chat.draft.text) { was, now in
                            if now == putBack { return putBack = nil }
                            guard let paste = herLongPaste(was: was, now: now), let file = Self.keep(pasted: paste.pasted) else { return }
                            chat.draft.text = paste.text
                            chat.draft.files.append(.init(path: file.path, name: herPastedName, pasted: paste.pasted.count))
                        }
                    Button { send() } label: {
                        Image(systemName: "arrow.up").font(.body.weight(.semibold)).frame(width: 36, height: 36)
                            .foregroundStyle(.white)
                            // The asset itself: accentColor turns grey while the button is disabled.
                            .background(Color("AccentColor").opacity(canSend ? 1 : 0.4), in: .circle)
                    }
                    .disabled(!canSend)
                    .accessibilityLabel(Text("Send"))
                    .accessibilityIdentifier("her-send")
                }
            }
            .padding(6)
            .glassEffect(.regular, in: RoundedRectangle(cornerRadius: 24, style: .continuous))
            .keyboardAwayOnFlickDown()
            .disabled(noModel)
            .opacity(noModel ? 0.6 : 1)
        }
        .padding(.horizontal, 12).padding(.bottom, 6)
        // End focus as navigation starts, so returning from settings lays the composer above the keyboard again.
        .onChange(of: model.path) { focused = false }
        // Words put here for the owner to finish: the keyboard comes up once the page above has gone.
        .onChange(of: chat.wantsFocus, initial: true) {
            guard chat.wantsFocus else { return }
            chat.wantsFocus = false
            Task {
                try? await Task.sleep(for: .milliseconds(500))
                focused = true
            }
        }
        .photosPicker(isPresented: $pickingPhotos, selection: $photos, maxSelectionCount: 10, matching: .images)
        .onChange(of: photos) {
            let picked = photos
            guard !picked.isEmpty else { return }
            photos = []
            loadingPhotos += picked.count
            Task {
                for item in picked {
                    if let data = try? await item.loadTransferable(type: Data.self), let jpeg = Self.jpeg(data) {
                        chat.draft.photos.append(.init(name: String(localized: "Photo") + ".jpg", data: jpeg))
                    }
                    loadingPhotos -= 1
                }
            }
        }
        .fileImporter(isPresented: $pickingFiles, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            guard case .success(let urls) = result else { return }
            for url in urls {
                if let copy = Self.keep(url) { chat.draft.files.append(.init(path: copy.path, name: url.lastPathComponent)) }
            }
        }
    }

    private var canSend: Bool { !noModel && loadingPhotos == 0 && !chat.draft.isEmpty }

    /// What keeps the environment from answering, above the composer.
    private var note: String? {
        switch state {
        case .starting: String(localized: "Her is starting on \(machine.machineName)…")
        case .failed: String(localized: "Her couldn’t start on \(machine.machineName)")
        default: nil
        }
    }

    /// Closes the popover, then opens a picker once it has gone (one presentation at a time).
    private func add(photos: Bool) {
        adding = false
        focused = false
        hideKeyboard()
        Task {
            try? await Task.sleep(for: .milliseconds(400))
            if photos { pickingPhotos = true } else { pickingFiles = true }
        }
    }

    /// What the keyboard is composing (pinyin not yet chosen, say) goes with the message. Emptied while it composes,
    /// the field would get it back from the keyboard, which keeps it: letting go of the keyboard first commits it,
    /// then the message goes and the keyboard stays away so the reply has the screen.
    private func send() {
        guard focused, let field = UIResponder.herFirst, (field as? UITextInput)?.markedTextRange != nil else {
            focused = false
            hideKeyboard()
            if canSend { chat.send() }
            return
        }
        focused = false
        _ = field.resignFirstResponder()
        Task { @MainActor in
            if canSend { chat.send() }
        }
    }

    /// A photo as a model reads it: JPEG, at most 2048 points on its longer side.
    static func jpeg(_ data: Data) -> Data? {
        guard let image = UIImage(data: data) else { return nil }
        let scale = min(1, 2048 / max(image.size.width, image.size.height))
        let size = CGSize(width: image.size.width * scale, height: image.size.height * scale)
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        return UIGraphicsImageRenderer(size: size, format: format).image { _ in image.draw(in: CGRect(origin: .zero, size: size)) }.jpegData(compressionQuality: 0.85)
    }

    /// A file of pasted words, back into the field after what is written.
    private func insertAsText(_ file: HerDraft.File) {
        guard let words = try? String(contentsOfFile: file.path, encoding: .utf8) else { return }
        let text = herWithPasted(chat.draft.text, words)
        putBack = text
        chat.draft.files.removeAll { $0.id == file.id }
        chat.draft.text = text
    }

    /// Words pasted too long for the field, as a file where the core can read it.
    private static func keep(pasted: String) -> URL? {
        let dir = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appendingPathComponent("her-files/\(UUID().uuidString)")
        let file = dir.appendingPathComponent(herPastedName)
        do {
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            try pasted.write(to: file, atomically: true, encoding: .utf8)
            return file
        } catch {
            return nil
        }
    }

    /// A file picked from Files, copied where the core can read it (until it was uploaded, or delivered later).
    private static func keep(_ url: URL) -> URL? {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        let dir = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appendingPathComponent("her-files/\(UUID().uuidString)")
        let copy = dir.appendingPathComponent(url.lastPathComponent)
        do {
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            try FileManager.default.copyItem(at: url, to: copy)
            return copy
        } catch {
            return nil
        }
    }
}

/// A tool call waiting for the owner (the Mac's Approval), Her's own or a sub-agent's, in place of the composer:
/// what Her wants to do and why, the command or the change itself, and the answers. Several waiting are answered
/// in order.
struct HerApprovalPanel: View {
    @Environment(AppModel.self) private var model
    let chat: HerChat
    let approval: HerApproval
    let agent: HerAgent?
    let waiting: Int
    @State private var scope: ApprovalScope = .once
    @State private var busy = false
    @State private var liveSheet = false

    /// A website's grants are a site's or every site's; an app's start with this (a Mac's desktop tools).
    private var site: String? {
        let g = approval.grants
        guard let first = g.first, !g.contains(where: { $0.authority == "script" || $0.origin.hasPrefix("app://") }) else { return nil }
        return first.origin.replacingOccurrences(of: "https://", with: "")
    }

    private var canOfferFullAccess: Bool {
        !model.isDemo && chat.bot != nil && chat.live?.permissionMode != "bypass-permissions"
    }

    private var canOpenLiveBrowser: Bool {
        let m = model.machines.first { $0.machineID == chat.machineID }
        return m.flatMap { herAnswers($0.her, "browser/live_start") } != false
    }

    private var scopes: [ApprovalScope] {
        availableApprovalScopes(
            canAlwaysAllow: always != nil,
            canSwitchToFullAccess: canOfferFullAccess
        )
    }

    private var activeScope: ApprovalScope {
        clampedApprovalScope(scope, available: scopes)
    }

    var body: some View {
        let target = herCallTarget(approval.name, approval.args)
        let live = (agent?.view ?? chat.live)?.live?.tools.first { $0.callID == approval.callID }
        let category = live?.category ?? herToolCategory(target.name)
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Mark(size: 20)
                Text(said?.title ?? question(category: category, title: live?.title ?? target.name, name: target.name))
                    .font(.subheadline.weight(.semibold))
                    .lineLimit(2)
                Spacer(minLength: 4)
                if waiting > 1 {
                    Text("1 of \(waiting)")
                        .font(.caption2.weight(.semibold).monospacedDigit())
                        .foregroundStyle(.secondary)
                        .padding(.horizontal, 8)
                        .padding(.vertical, 3)
                        .background(Palette.fill2, in: Capsule())
                }
            }
            .padding(.horizontal, 2)
            if let agent {
                Text("Sub-agent · \(agent.description.isEmpty ? agent.name : agent.description)")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 2)
            }
            if let reason = approval.reason {
                Text(reason)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.horizontal, 2)
            }
            ScrollView {
                preview.font(.footnote.monospaced()).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
            }
            .frame(maxHeight: 132)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, 11).padding(.vertical, 9)
            .background(Palette.code, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).strokeBorder(Palette.separator, lineWidth: 0.5))

            VStack(alignment: .leading, spacing: 8) {
                ApprovalScopeBar(
                    scopes: scopes,
                    selection: Binding(get: { activeScope }, set: { scope = $0 }),
                    idPrefix: "her",
                    disabled: busy || !chat.convUp
                )
                if scopes.count > 1, let hint = scopeHint {
                    Text(hint)
                        .font(.caption)
                        .foregroundStyle(activeScope == .fullAccess ? Color.orange : Color.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(.horizontal, 3)
                }
                if target.name == "browser_wait", target.args["user"].string != nil,
                   canOpenLiveBrowser,
                   let sid = chat.live?.sessionID
                {
                    Button {
                        liveSheet = true
                    } label: {
                        Label("Open Remote Page", systemImage: "globe")
                            .font(.subheadline.weight(.semibold))
                            .frame(maxWidth: .infinity, minHeight: 38)
                    }
                    .buttonStyle(.bordered)
                    .accessibilityIdentifier("her-approval-live-browser")
                    .sheet(isPresented: $liveSheet) {
                        HerLiveBrowserSheet(
                            chat: chat,
                            sessionID: sid,
                            initialTab: target.args["tab"].string,
                            taskLabel: target.args["user"].string
                        ) {
                            give(["type": "approve"])
                        }
                    }
                }
                ApprovalPrimaryButton(
                    title: primaryTitle,
                    systemImage: activeScope == .fullAccess ? "bolt.fill" : nil,
                    prominentOrange: activeScope == .fullAccess,
                    id: primaryID
                ) {
                    approveSelectedScope()
                }
                Button {
                    give(["type": "deny"])
                } label: {
                    Text("Deny")
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(.red)
                        .frame(maxWidth: .infinity, minHeight: 34)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("her-deny")
            }
            .disabled(busy || !chat.convUp)
        }
        .padding(12)
        .glassEffect(.regular, in: RoundedRectangle(cornerRadius: 26, style: .continuous))
        .padding(.horizontal, 10).padding(.bottom, 4)
        .onChange(of: scopes) { _, next in
            scope = clampedApprovalScope(scope, available: next)
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("her-approval")
    }

    private var scopeHint: String? {
        switch activeScope {
        case .once: String(localized: "Allow this once and ask again next time.")
        case .always: always?.note
        case .fullAccess: String(localized: "Her, sub-agents, and routines will act without asking.")
        }
    }

    private var primaryTitle: String {
        switch activeScope {
        case .once: String(localized: "Allow Once")
        case .always: always?.title ?? String(localized: "Always Allow")
        case .fullAccess: String(localized: "Turn On Full Access & Allow")
        }
    }

    private var primaryID: String {
        switch activeScope {
        case .once: "her-allow-once"
        case .always: "her-allow-always"
        case .fullAccess: "her-allow-full"
        }
    }

    private func approveSelectedScope() {
        switch activeScope {
        case .once:
            give(["type": "approve"])
        case .always:
            give(always?.decision ?? ["type": "approve"])
        case .fullAccess:
            enableFullAccessAndApprove()
        }
    }

    private func enableFullAccessAndApprove() {
        guard let bot = chat.bot, let api = model.api else { return }
        busy = true
        var r = Hermesh_Local_V1_SetHerAssistantModeRequest()
        r.machineID = chat.machineID
        r.botID = bot.id
        r.permissionMode = "bypass-permissions"
        Task {
            defer { busy = false }
            do {
                let _: Hermesh_Local_V1_SetHerAssistantModeResponse = try await api.call("SetHerAssistantMode", r, timeout: 30)
                model.her.notePermissionMode(chat.machineID, "bypass-permissions")
                model.show(String(localized: "\(bot.name) has full access"))
                _ = await chat.op(herApprovalOp(approval, agent: agent, decision: ["type": "approve"]))
            } catch {
                model.report(error)
            }
        }
    }

    private func question(category: String, title: String, name: String) -> String {
        if let site { return String(localized: "Allow Her to use \(site)?") }
        if let script = approval.grants.first(where: { $0.authority == "script" }) {
            return String(localized: "Run a script on \(script.origin.replacingOccurrences(of: "https://", with: ""))?")
        }
        let object = herToolObject(name: name, title: title, category: category)
        switch category {
        case "execute": return String(localized: "Run this command?")
        case "read": return String(localized: "Read \(object)?")
        case "edit": return String(localized: "Edit \(object)?")
        case "delete": return String(localized: "Delete \(object)?")
        case "move": return String(localized: "Move \(object)?")
        case "search": return String(localized: "Search \(object)?")
        case "fetch": return String(localized: "Fetch \(object)?")
        default: return String(localized: "Call \(object)?")
        }
    }

    /// A summary of several lines (a session on the owner's computers, docs/her-mesh.md §5): its first is the
    /// question, the rest shows under it.
    private var said: (title: String, body: String)? {
        if case .args = herApprovalPreview(approval), site == nil { return herSummaryParts(approval.summary) }
        return nil
    }

    /// The call itself: a command, a change as removed and added lines, or what it writes.
    @ViewBuilder private var preview: some View {
        switch herApprovalPreview(approval) {
        case .args(let text):
            Text(said?.body ?? text)
        case .command(let text):
            Text(text)
        case .diff(let lines, let more):
            VStack(alignment: .leading, spacing: 1) {
                ForEach(Array(lines.enumerated()), id: \.offset) { _, l in
                    Text(verbatim: "\(l.sign) \(l.text)").foregroundStyle(l.sign == "+" ? Color.green : Color.red)
                }
                if more > 0 { Text("\(more) more lines").foregroundStyle(.secondary) }
            }
        case .content(let lines, let more):
            VStack(alignment: .leading, spacing: 1) {
                Text(lines.joined(separator: "\n"))
                if more > 0 { Text("\(more) more lines").foregroundStyle(.secondary) }
            }
        }
    }

    /// Allowing more than this once, when the call can be: a site from now on, a permission for the conversation,
    /// or commands like it.
    private var always: (title: String, decision: JSON, note: String)? {
        if site != nil {
            return (String(localized: "Always Allow"), ["type": "approve_for_session", "grant": 0, "persist": true],
                    String(localized: "Browsing and acting on this site won’t ask again; kept in this environment."))
        }
        if !approval.grants.isEmpty {
            return (String(localized: "Always Allow"), ["type": "approve_for_session", "grant": 0], String(localized: "Won’t ask again for this in this conversation."))
        }
        if let rule = approval.rule {
            // A project on the owner's computers reads by its name, not as the raw rule.
            let note = herMeshProject(rule).map { String(localized: "Don’t ask again for \($0)") }
                ?? String(localized: "Commands starting with “\(rule.joined(separator: " "))” won’t ask again in this conversation.")
            return (String(localized: "Always Allow"), ["type": "approve_for_session"], note)
        }
        if approval.mode != nil {
            return (String(localized: "Always Allow"), ["type": "approve_for_session"], String(localized: "Calls like this one won’t ask again in this conversation."))
        }
        return nil
    }

    private func give(_ decision: JSON) {
        busy = true
        Task {
            await chat.op(herApprovalOp(approval, agent: agent, decision: decision))
            busy = false
        }
    }
}
