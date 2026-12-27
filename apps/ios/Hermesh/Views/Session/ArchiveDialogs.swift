import HermeshProto
import HermeshSessions
import SwiftUI

extension View {
    /// Archives a session once `archiving` is set, asking first when there is something to know about: the tasks it
    /// sent, changes not committed, or files in its worktree that may not be temporary. Build output goes without a word.
    func archiveDialogs(_ s: Session, archiving: Binding<Bool>) -> some View {
        modifier(ArchiveDialogs(session: s, archiving: archiving))
    }
}

private struct ArchiveDialogs: ViewModifier {
    @Environment(AppModel.self) private var model
    let session: Session
    @Binding var archiving: Bool
    @State private var confirmingTree = false
    @State private var confirmingUncommitted = false
    @State private var asking: ArchiveAsk?
    /// Files not committed; of a tree, its tasks with some.
    @State private var uncommitted = 0

    private var childCount: Int { model.sentFrom(session).count }

    private var treeTitle: String {
        let count = childCount
        if count == 1 {
            return String(localized: "Archive “\(session.displayTitle)” and \(count) task?")
        }
        return String(localized: "Archive “\(session.displayTitle)” and \(count) tasks?")
    }

    private var treeMessage: String {
        let count = childCount
        var parts = [count == 1
            ? String(localized: "The \(count) task it sent will be archived too, releasing its worktree while keeping changes on its branch. You can unarchive them later.")
            : String(localized: "The \(count) tasks it sent will be archived too, releasing their worktrees while keeping changes on their branches. You can unarchive them later.")]
        if uncommitted > 0 { parts.append(String(localized: "\(uncommitted) of these tasks have uncommitted changes, which will be saved.")) }
        return joinSentences(parts)
    }

    func body(content: Content) -> some View {
        content
            // Set while the machine is asked, so asking again meanwhile does nothing.
            .onChange(of: archiving) { _, on in if on { Task { await ask() } } }
            .confirmationDialog(Text(treeTitle), isPresented: $confirmingTree, titleVisibility: .visible) {
                Button("Archive All") { Task { await model.setArchived(session, true) } }
                    .accessibilityIdentifier("archive-confirm")
            } message: {
                Text(treeMessage)
            }
            .alert(Text("Archive “\(session.displayTitle)”?"), isPresented: $confirmingUncommitted) {
                Button("Cancel", role: .cancel) {}
                Button("Archive") { Task { await model.setArchived(session, true) } }
                    .accessibilityIdentifier("archive-confirm")
            } message: {
                Text(uncommittedLine(uncommitted))
            }
            .sheet(item: $asking) { ArchiveSheet(session: session, ask: $0) }
    }

    private func ask() async {
        let checks = await model.checkArchive(session)
        archiving = false
        if childCount > 0 {
            uncommitted = checks.count { $0.uncommittedFiles > 0 }
            confirmingTree = true
            return
        }
        uncommitted = Int(checks.first?.uncommittedFiles ?? 0)
        if let files = checks.first?.localFiles, !files.isEmpty {
            asking = ArchiveAsk(uncommitted: uncommitted, files: files)
        } else if uncommitted > 0 {
            confirmingUncommitted = true
        } else {
            await model.setArchived(session, true)
        }
    }
}

private func uncommittedLine(_ count: Int) -> String {
    String(localized: "\(count) files are not committed. Archiving saves these changes; unarchive to restore them.")
}

/// Sentences one after another: with a space between them, but for Chinese and Japanese.
func joinSentences(_ parts: [String]) -> String {
    let lang = Bundle.main.preferredLocalizations.first ?? ""
    return parts.joined(separator: lang.hasPrefix("zh") || lang.hasPrefix("ja") ? "" : " ")
}

private struct ArchiveAsk: Identifiable {
    let id = UUID()
    let uncommitted: Int
    let files: [String]
}

/// Files in the worktree that may not be temporary: kept with it, unless the owner has them deleted too.
private struct ArchiveSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let session: Session
    let ask: ArchiveAsk
    @State private var all = false
    @State private var remove = false

    /// How many of the files are listed before the rest are asked for.
    private static let listed = 3
    private static let rowHeight: CGFloat = 24

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text("Archive “\(session.displayTitle)”?").font(.title3.bold())
                .padding(.trailing, 44)
            if ask.uncommitted > 0 {
                Text(uncommittedLine(ask.uncommitted)).font(.subheadline).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.top, 8).padding(.trailing, 44)
            }
            VStack(alignment: .leading, spacing: 0) {
                VStack(alignment: .leading, spacing: 6) {
                    Text("\(ask.files.count) items may not be temporary")
                    files
                    if !all, ask.files.count > Self.listed {
                        Button("\(ask.files.count - Self.listed) more items") { all = true }
                            .font(.subheadline)
                            .accessibilityIdentifier("archive-more")
                    }
                }
                .padding(.horizontal, 16).padding(.vertical, 12)
                Divider().padding(.leading, 16)
                Toggle(isOn: $remove) {
                    Text("Also delete these files")
                    Text("This can’t be undone").font(.footnote).foregroundStyle(.secondary)
                }
                .padding(.horizontal, 16).padding(.vertical, 10)
                .accessibilityIdentifier("archive-delete-files")
            }
            .background(Palette.fill, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
            .padding(.top, 18)
            CardButton(title: remove ? "Archive and Delete" : "Archive") {
                dismiss()
                Task { await model.setArchived(session, true, asked: .init(files: ask.files, remove: remove)) }
            }
            .tint(remove ? .red : nil)
            .accessibilityIdentifier("archive-confirm")
            .padding(.top, 18)
        }
        .padding(.horizontal, 22).padding(.top, 24).padding(.bottom, 6)
        .overlay(alignment: .topTrailing) { CardCloseButton { dismiss() }.padding(16) }
        .fittedSheet()
    }

    /// Past six they scroll, so the card keeps its switch and button on the screen.
    @ViewBuilder private var files: some View {
        let shown = all ? ask.files : Array(ask.files.prefix(Self.listed))
        let list = VStack(alignment: .leading, spacing: 0) {
            ForEach(shown, id: \.self) { f in
                Text(verbatim: f).font(.footnote.monospaced()).foregroundStyle(.secondary)
                    .lineLimit(1).truncationMode(.middle)
                    .frame(height: Self.rowHeight)
                    .accessibilityIdentifier("archive-file")
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        if shown.count > 6 {
            ScrollView { list }.frame(height: Self.rowHeight * 6.5)
        } else {
            list
        }
    }
}
