import HermeshProto
import HermeshSessions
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

/// What a proposal says in one line: its words, else what it answers or attaches.
func proposalPreview(_ p: MessageProposal) -> String {
    if !p.requestID.isEmpty {
        if p.approvePlan { return String(localized: "Approve the plan") }
        let said = p.answers.values.flatMap { $0.selectedOptions + ($0.customText.isEmpty ? [] : [$0.customText]) }
        return said.isEmpty ? p.text : said.joined(separator: " · ")
    }
    return p.text.isEmpty ? p.attachments.map(\.name).joined(separator: ", ") : p.text
}

struct ProposalCards: View {
    let proposals: [MessageProposal]
    /// This owner's id: whose own proposals these may be.
    let me: String
    /// This device's owner owns the session: Send and Decline are theirs.
    let isOwner: Bool
    /// The session owner's name, as the others call them.
    let ownerName: String
    /// The session's permission mode now, in words: what a message sent now runs with.
    let mode: String
    /// The person behind an author's id, for their picture.
    let person: (String, String) -> SharePerson
    /// The proposal being sent, declined or changed now.
    let busy: String
    let act: ProposalActions

    @State private var open = ""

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
    }

    private func name(_ p: MessageProposal) -> String {
        p.author.id == me ? String(localized: "\(p.author.label) (you)") : p.author.label
    }

    private func row(_ p: MessageProposal) -> some View {
        Button { withAnimation(.smooth(duration: 0.2)) { open = p.proposalID } } label: {
            HStack(spacing: 8) {
                PersonAvatar(person: person(p.author.id, p.author.label), size: 20)
                Text(verbatim: name(p)).fontWeight(.semibold).lineLimit(1).layoutPriority(1)
                Text(verbatim: (!p.requestID.isEmpty && !p.approvePlan ? String(localized: "Answer: ") : "") + proposalPreview(p))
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

    private func opened(_ p: MessageProposal) -> some View {
        let mine = p.author.id == me
        let off = busy == p.proposalID
        let at = p.hasUpdatedAt ? p.updatedAt.date : p.hasCreatedAt ? p.createdAt.date : nil
        let facts = [p.requestID.isEmpty ? "" : String(localized: "Answers a question"),
                     at.map { agoText($0, now: Date()) } ?? "",
                     p.revision > 1 ? String(localized: "Edited") : ""].filter { !$0.isEmpty }.joined(separator: " · ")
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
                Text(verbatim: proposalPreview(p)).font(.subheadline).textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .accessibilityIdentifier("proposal-text")
            }
            .frame(maxHeight: 150)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.leading, 28)
            if !p.attachments.isEmpty {
                Text(verbatim: p.attachments.map(\.name).joined(separator: ", "))
                    .font(.caption).foregroundStyle(.secondary).padding(.leading, 28)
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
}
