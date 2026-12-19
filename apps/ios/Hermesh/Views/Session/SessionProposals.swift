import HermeshProto
import HermeshSessions
import QuickLook
import SwiftUI

// Messages a collaborator wrote that wait for the session's owner (docs/collaboration-collaborator.md §3.2), above the
// composer. Everyone in the session sees them; the owner sends or declines, the author edits or withdraws.

typealias MessageProposal = Hermesh_Session_V1_MessageProposal

/// The line over a message: who wrote it and who confirmed it (docs/collaboration-collaborator.md §3.4). Empty text: a
/// person's own message, said by nobody, but still not an agent's.
nonisolated struct MessageByline: Equatable {
    let person: SharePerson?
    let text: String
}

struct ProposalActions {
    var send: (MessageProposal) -> Void
    var decline: (MessageProposal) -> Void
    var edit: (MessageProposal) -> Void
    var withdraw: (MessageProposal) -> Void
    var acknowledge: (MessageProposal) -> Void
}

private struct IndexedProposalQuote: Identifiable {
    let id: String
    let quote: Hermesh_Session_V1_MessageQuote
}

/// What a proposal says in one line: its words, else what it answers, quotes, or attaches.
func proposalPreview(_ p: MessageProposal) -> String {
    HermeshSessions.proposalPreview(p, approvesPlan: String(localized: "Approve the plan"))
}

struct ProposalCards: View {
    @Environment(AppModel.self) private var model
    let proposals: [MessageProposal]
    /// This owner's id: whose own proposals these may be.
    let me: String
    /// This device's owner owns the session: Send and Decline are theirs.
    let isOwner: Bool
    /// The session owner's name, as the others call them.
    let ownerName: String
    /// The session's permission mode now, in words: what a message sent now runs with.
    let mode: String
    var sessionID = ""
    var machineID = ""
    var sessionAgent = ""
    var sessionModel: Hermesh_Session_V1_ModelSelection?
    var sessionInteractionMode: Hermesh_Session_V1_InteractionMode = .code
    var quoting: SessionQuoting?
    /// The person behind an author's id, for their picture.
    let person: (String, String) -> SharePerson
    /// The proposal being sent, declined or changed now.
    let busy: String
    let act: ProposalActions

    @State private var open = ""
    @State private var preview: URL?
    @State private var opening: String?
    @State private var lightbox: SessionLightboxPresentation?

    var body: some View {
        let waiting = proposals.filter { $0.status == .pending }
        let declined = proposals.filter { $0.status == .declined && !$0.acknowledged && $0.author.id == me }
        VStack(spacing: 6) {
            if !waiting.isEmpty {
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(isOwner ? String(localized: "Waiting for You") : String(localized: "Waiting for \(ownerName) to confirm"))
                            .fontWeight(.semibold)
                            .foregroundStyle(isOwner ? Color.orange : .secondary)
                        Text(verbatim: "\(waiting.count)").monospacedDigit().foregroundStyle(.tertiary)
                    }
                    .font(.footnote)
                    .padding(.horizontal, 10).padding(.top, 4).padding(.bottom, 2)
                    ForEach(waiting, id: \.proposalID) { p in
                        if open == p.proposalID { opened(p) } else { row(p) }
                    }
                }
                .padding(6)
                .background(.background, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: 18, style: .continuous).strokeBorder(Color.primary.opacity(0.08)))
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("proposals")
            }
            ForEach(declined, id: \.proposalID) { p in
                HStack(spacing: 8) {
                    PersonAvatar(person: person(p.resolvedBy.id, ownerName), size: 20)
                    Text("\(ownerName) didn’t send this message").font(.subheadline.weight(.semibold)).lineLimit(1).layoutPriority(1)
                    Text(verbatim: proposalPreview(p)).font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
                    Spacer(minLength: 4)
                    Button("Got it") { act.acknowledge(p) }
                        .buttonStyle(.bordered).controlSize(.small)
                        .disabled(busy == p.proposalID)
                        .accessibilityIdentifier("proposal-ack")
                }
                .padding(.horizontal, 12).padding(.vertical, 8)
                .background(.background, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: 18, style: .continuous).strokeBorder(Color.primary.opacity(0.08)))
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("proposal-declined")
            }
        }
        .quickLookPreview($preview)
        .fullScreenCover(item: $lightbox) { SessionImageLightbox(presentation: $0) }
    }

    private func name(_ p: MessageProposal) -> String {
        p.author.id == me ? String(localized: "\(p.author.label) (you)") : p.author.label
    }

    private func row(_ p: MessageProposal) -> some View {
        Button { withAnimation(.smooth(duration: 0.2)) { open = p.proposalID } } label: {
            HStack(spacing: 8) {
                PersonAvatar(person: person(p.author.id, p.author.label), size: 20)
                Text(verbatim: name(p)).fontWeight(.semibold).lineLimit(1).layoutPriority(1)
                Text(verbatim: (!p.requestID.isEmpty && !isPurePlanApproval(p) ? String(localized: "Answer: ") : "") + proposalPreview(p))
                    .foregroundStyle(.secondary).lineLimit(1)
                Spacer(minLength: 4)
                Image(systemName: "chevron.right").font(.caption).foregroundStyle(.tertiary)
            }
            .font(.subheadline)
            .padding(.horizontal, 10).frame(minHeight: 36)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("proposal")
    }

    private func badges(_ p: MessageProposal) -> [String] {
        var out: [String] = []
        let curInstance = (sessionModel?.instanceID.isEmpty == false ? sessionModel?.instanceID : nil) ?? sessionAgent
        let curModel = sessionModel?.model ?? ""
        if p.hasModelSelection {
            let sel = p.modelSelection
            let providerChanged = !sel.instanceID.isEmpty && sel.instanceID != curInstance
            let modelChanged = !sel.model.isEmpty && sel.model != curModel
            if providerChanged {
                let provider = agentTitle(sel.instanceID)
                out.append(sel.model.isEmpty ? provider : "\(provider) · \(sel.model)")
            } else if modelChanged {
                out.append(String(localized: "Model \(sel.model)"))
            }
        }
        if p.interactionMode != .unspecified && p.interactionMode != sessionInteractionMode {
            out.append(interactionModeTitle(p.interactionMode))
        }
        switch p.intent {
        case .steer:
            out.append(String(localized: "Steer"))
        case .freshContext:
            out.append(String(localized: "Fresh context"))
        default:
            break
        }
        return out
    }

    private func indexedQuotes(_ p: MessageProposal) -> [IndexedProposalQuote] {
        var counts: [String: Int] = [:]
        return p.quotes.map { q in
            let base = "\(q.itemID)\0\(q.text)\0\(q.note)"
            let n = (counts[base] ?? 0) + 1
            counts[base] = n
            return IndexedProposalQuote(id: "\(base)\0\(n)", quote: q)
        }
    }

    private func opened(_ p: MessageProposal) -> some View {
        let mine = p.author.id == me
        let off = busy == p.proposalID
        let at = p.hasUpdatedAt ? p.updatedAt.date : p.hasCreatedAt ? p.createdAt.date : nil
        let facts = [p.requestID.isEmpty ? "" : String(localized: "Answers a question"),
                     at.map { agoText($0, now: Date()) } ?? "",
                     p.revision > 1 ? String(localized: "Edited") : ""].filter { !$0.isEmpty }.joined(separator: " · ")
        let trimmed = p.text.trimmingCharacters(in: .whitespacesAndNewlines)
        let bodyText = !p.requestID.isEmpty ? proposalPreview(p) : (!trimmed.isEmpty ? p.text : (p.quotes.isEmpty ? proposalPreview(p) : ""))
        let tags = badges(p)
        let agentName = quoting?.name.isEmpty == false ? quoting!.name : (sessionAgent.isEmpty ? String(localized: "Agent") : agentTitle(sessionAgent))
        return VStack(alignment: .leading, spacing: 8) {
            Button { withAnimation(.smooth(duration: 0.2)) { open = "" } } label: {
                HStack(spacing: 8) {
                    PersonAvatar(person: person(p.author.id, p.author.label), size: 20)
                    Text(verbatim: name(p)).fontWeight(.semibold).lineLimit(1)
                    Text(verbatim: facts).font(.caption).foregroundStyle(.tertiary).lineLimit(1)
                    Spacer(minLength: 4)
                    Image(systemName: "chevron.down").font(.caption).foregroundStyle(.tertiary)
                }
                .font(.subheadline)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(Text("Collapse"))
            ScrollView {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(indexedQuotes(p)) { iq in
                        quoteRow(iq.quote, agentName: agentName)
                    }
                    if !bodyText.isEmpty {
                        Text(verbatim: bodyText).font(.subheadline).textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("proposal-text")
            }
            .frame(maxHeight: 150)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.leading, 28)
            if !p.attachments.isEmpty || !tags.isEmpty {
                HerWrap(spacing: 6) {
                    ForEach(p.attachments, id: \.blobSha256) { att in
                        attachmentChip(att, proposal: p)
                    }
                    ForEach(tags, id: \.self) { tag in
                        Text(verbatim: tag)
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                            .padding(.horizontal, 8).padding(.vertical, 4)
                            .background(Palette.fill2, in: Capsule())
                    }
                }
                .padding(.leading, 28)
            }
            HStack(spacing: 8) {
                Text(isOwner ? (mode.isEmpty ? "" : String(localized: "Runs in “\(mode)” once sent")) : String(localized: "Waiting for \(ownerName) to confirm"))
                    .font(.caption).foregroundStyle(.tertiary).lineLimit(2)
                Spacer(minLength: 4)
                if isOwner {
                    Button("Decline") { act.decline(p) }.buttonStyle(.bordered).accessibilityIdentifier("proposal-decline")
                    Button("Send") { act.send(p) }.buttonStyle(.borderedProminent).accessibilityIdentifier("proposal-send")
                } else if mine {
                    if p.requestID.isEmpty {
                        Button("Edit") { act.edit(p) }.buttonStyle(.bordered).accessibilityIdentifier("proposal-edit")
                    }
                    Button("Withdraw") { act.withdraw(p) }.buttonStyle(.bordered).accessibilityIdentifier("proposal-withdraw")
                }
            }
            .controlSize(.small)
            .disabled(off)
            .padding(.leading, 28)
        }
        .padding(10)
        .background(Palette.fill, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("proposal-open")
    }

    @ViewBuilder private func quoteRow(_ q: Hermesh_Session_V1_MessageQuote, agentName: String) -> some View {
        let who = q.own ? String(localized: "You") : agentName
        let content = HStack(alignment: .top, spacing: 8) {
            RoundedRectangle(cornerRadius: 1.5).fill(Color.accentColor).frame(width: 3)
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: "\(who): “\(q.text)”")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                if !q.note.isEmpty {
                    Text(verbatim: q.note)
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(.primary)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, 8).padding(.vertical, 6)
        .background(Palette.fill2, in: RoundedRectangle(cornerRadius: 9, style: .continuous))
        if let quoting, !q.itemID.isEmpty {
            Button { quoting.show(QuoteDraft(q)) } label: { content }
                .buttonStyle(.plain)
                .accessibilityIdentifier("proposal-quote")
        } else {
            content.accessibilityIdentifier("proposal-quote")
        }
    }

    private func attachmentChip(_ att: Hermesh_Session_V1_AttachmentRef, proposal: MessageProposal) -> some View {
        let base = fileBaseName(att.name)
        let label = att.sizeBytes > 0
            ? "\(base) · \(ByteCountFormatter.string(fromByteCount: Int64(att.sizeBytes), countStyle: .file))"
            : base
        return Button { openAttachment(att, proposal: proposal) } label: {
            HerChip(name: label, busy: opening == att.blobSha256)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("proposal-attachment-\(base)")
    }

    private func openAttachment(_ att: Hermesh_Session_V1_AttachmentRef, proposal: MessageProposal) {
        let sid = sessionID.isEmpty ? proposal.sessionID : sessionID
        hideKeyboard()
        if isSessionImageAttachment(att) {
            let pictures = proposal.attachments.filter(isSessionImageAttachment)
            lightbox = SessionLightboxPresentation(
                sessionID: sid,
                machineID: machineID,
                run: "",
                items: pictures.map(LightboxItem.attachment),
                initialIndex: pictures.firstIndex(of: att) ?? 0
            )
            return
        }
        if attachmentOpensInApp(att) {
            if model.wide != nil, !sid.isEmpty {
                model.sessionFiles.model(sid, api: model.api).openTab(run: "", path: att.name, attachment: att)
            } else {
                model.path.append(.sessionAttachment(sid, machineID, att))
            }
            return
        }
        guard opening == nil else { return }
        opening = att.blobSha256
        Task {
            preview = await SessionAttachmentStore.shared.previewURL(api: model.api, sessionID: sid, machineID: machineID, ref: att)
            opening = nil
        }
    }
}
