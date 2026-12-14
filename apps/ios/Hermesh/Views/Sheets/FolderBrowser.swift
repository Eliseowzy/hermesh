import HermeshKit
import HermeshProto
import HermeshSessions
import SwiftUI

/// One of a machine's folders, for Add a Project: its folders, each opening
/// a screen of its own, and Choose at the bottom. Breadcrumbs step up above
/// the home folder to "/" (or the drive root) so other mounts can be browsed,
/// and Type a Path… sits beside the trail as well as in the menu.
struct FolderBrowser: View {
    @Environment(AppModel.self) private var model
    let machineID: String
    let path: String
    @Binding var browsing: [String]
    @Binding var homeFullPath: String
    /// The folder chosen, with its listing; none from a machine from before
    /// ListFolders, where the person typed its path.
    let choose: (String, Hermesh_Machine_V1_ListFoldersResponse?) -> Void
    @State private var listing: Hermesh_Machine_V1_ListFoldersResponse?
    @State private var failure: String?
    @State private var tooOld = false
    @AppStorage("showHiddenFolders") private var hidden = false
    @State private var demoHidden = false
    private var hiddenSelection: Binding<Bool> { model.isDemo ? $demoHidden : $hidden }
    @State private var typing = false
    @State private var typed = ""
    @State private var asking: Hermesh_Machine_V1_Folder?
    /// A new folder here (docs/thread-composer.md §4.3): its name, while asked.
    @State private var making = false
    @State private var newName = ""

    private var shown: String { listing?.path ?? path }
    private var unchoosable: Bool { isUnchoosableFolderRoot(shown) }
    private var crumbs: [FolderCrumb] { folderCrumbs(shown, fullPath: listing?.fullPath ?? "", homeFullPath: homeFullPath) }
    private var machine: String { model.machineName(machineID) }
    private var onWindows: Bool { model.machines.first { $0.machineID == machineID }?.status.platform.hasPrefix("windows") ?? false }
    private var pathPlaceholder: String { onWindows ? #"C:\code\my-app"# : "/path/to/my-app" }

    var body: some View {
        List {
            Section {
                if let listing {
                    ForEach(listing.folders, id: \.path) { f in
                        Button { open(f) } label: {
                            HStack {
                                FolderLabel(name: f.name, detail: f.repo ? "git · \(f.branch)" : f.protected ? String(localized: "macOS asks on that Mac before it opens") : "",
                                            repo: f.repo, protected: f.protected)
                                Spacer()
                                Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                            }
                            .contentShape(Rectangle())
                        }
                        .tint(.primary)
                        .opacity(f.name.hasPrefix(".") ? 0.6 : 1)
                        .accessibilityIdentifier("folder-\(f.name)")
                    }
                    if listing.folders.isEmpty { Text("No folders").foregroundStyle(.secondary) }
                } else if let failure {
                    Text(failure).foregroundStyle(.secondary)
                    Button("Type a Path…") { typing = true }
                } else {
                    HStack(spacing: 10) {
                        ProgressView()
                        Text("Reading \(machine)…").foregroundStyle(.secondary)
                    }
                }
            } header: {
                trail
            } footer: {
                if let listing {
                    VStack(alignment: .leading, spacing: 4) {
                        if listing.repo { Text("A git repository, on \(listing.branch).") }
                        if listing.files > 0 { Text("\(listing.files) files aren’t shown.") }
                    }
                }
            }
        }
        .navigationTitle(folderName(shown))
        .navigationSubtitle(machine)
        .navigationBarTitleDisplayMode(.inline)
        .safeAreaInset(edge: .bottom) {
            Button {
                if let listing { choose(listing.path, listing) }
            } label: {
                Text(unchoosable ? "Open a Folder to Choose It" : "Choose “\(folderName(shown))”").lineLimit(1).frame(maxWidth: .infinity)
            }
            .buttonStyle(.glassProminent).controlSize(.large)
            .disabled(listing == nil || unchoosable)
            .padding(.horizontal, 20).padding(.bottom, 8)
            .accessibilityIdentifier("choose-folder")
        }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Menu {
                    Toggle("Show Hidden Folders", isOn: hiddenSelection)
                    Button("Type a Path…", systemImage: "character.cursor.ibeam") { typed = ""; typing = true }
                    Button("New Folder…", systemImage: "folder.badge.plus") { newName = ""; making = true }
                        .disabled(listing == nil)
                        .accessibilityIdentifier("new-folder")
                } label: {
                    Label("More", systemImage: "ellipsis")
                }
                .accessibilityIdentifier("folder-menu")
            }
        }
        .task(id: "\(path)\0\(hiddenSelection.wrappedValue)") { listing = nil; await load() }
        .alert("Type a Path", isPresented: $typing) {
            TextField(text: $typed, prompt: Text(verbatim: pathPlaceholder)) { EmptyView() }
                .textInputAutocapitalization(.never).autocorrectionDisabled()
            Button("Cancel", role: .cancel) {}
            Button("Go") { go(typed) }
        } message: {
            Text("A folder on \(machine).")
        }
        .alert("New Folder", isPresented: $making) {
            TextField("Folder name", text: $newName).textInputAutocapitalization(.never).autocorrectionDisabled()
                .accessibilityIdentifier("new-folder-name")
            Button("Cancel", role: .cancel) {}
            Button("Create Git Repository") { make(git: true) }
            Button("Create Empty Folder") { make(git: false) }
        } message: {
            Text("In \(folderName(shown)) on \(machine). A git repository can give each session its own worktree.")
        }
        .alert("Open “\(asking?.name ?? "")”?", isPresented: Binding(get: { asking != nil }, set: { if !$0 { asking = nil } }), presenting: asking) { f in
            Button("Cancel", role: .cancel) {}
            Button("Open") { browsing.append(f.path) }
        } message: { _ in
            Text("macOS asks on \(machine) whether Hermesh may read this folder. Someone at that Mac has to click Allow.")
        }
    }

    /// Where this folder is, each folder above it (including "/" above Home) one tap away, with Type a Path… beside it.
    private var trail: some View {
        HStack(spacing: 12) {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 4) {
                    ForEach(Array(crumbs.enumerated()), id: \.offset) { i, c in
                        if i > 0 { Image(systemName: "chevron.compact.right").foregroundStyle(.tertiary) }
                        if c.path == shown {
                            if c.label == "~" {
                                Text("Home").fontWeight(.semibold).foregroundStyle(.primary)
                            } else {
                                Text(verbatim: c.label).fontWeight(.semibold).foregroundStyle(.primary)
                            }
                        } else if c.label == "~" {
                            Button("Home") { jump(c.path) }.buttonStyle(.borderless)
                                .accessibilityIdentifier("crumb-home")
                        } else {
                            Button { jump(c.path) } label: { Text(verbatim: c.label) }.buttonStyle(.borderless)
                                .accessibilityIdentifier("crumb-\(c.path)")
                        }
                    }
                }
                .font(.subheadline)
            }
            .defaultScrollAnchor(.trailing)
            Button("Type a Path…") { typed = ""; typing = true }
                .font(.subheadline)
                .buttonStyle(.borderless)
                .accessibilityIdentifier("type-path")
        }
        .textCase(nil)
    }

    private func load() async {
        failure = nil
        do {
            let res = try await model.api?.folders(machine: machineID, path: path, hidden: hiddenSelection.wrappedValue)
            listing = res
            if let res, res.path == "~", !res.fullPath.isEmpty { homeFullPath = res.fullPath }
        } catch let e as APIError where e.code == "unimplemented" {
            tooOld = true
            failure = String(localized: "Hermesh on \(machine) is too old to browse its folders. Update it there, or type a path.")
        } catch let e as APIError where e.code == "permission_denied" {
            failure = String(localized: "macOS didn’t let Hermesh read this folder. On that Mac, allow it in System Settings › Privacy & Security › Files & Folders.")
        } catch {
            failure = error.localizedDescription
        }
    }

    /// Makes the folder and goes into it, to choose it.
    private func make(git: Bool) {
        let name = newName.trimmingCharacters(in: .whitespaces)
        let parent = shown
        guard !name.isEmpty else { return }
        Task {
            do {
                try await model.createFolder(machine: machineID, parent: parent, name: name, gitInit: git)
                browsing.append(joinFolderPath(parent, name))
            } catch {
                model.report(error)
            }
        }
    }

    private func open(_ f: Hermesh_Machine_V1_Folder) {
        if f.protected { asking = f } else { browsing.append(f.path) }
    }

    /// A folder above this one: back to it when it was browsed, else to it alone.
    private func jump(_ p: String) {
        if let i = browsing.firstIndex(of: p) { browsing = Array(browsing[...i]) } else { browsing = [p] }
    }

    private func go(_ p: String) {
        let trimmed = p.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        let next = normalizeBrowserPath(trimmed)
        if tooOld { choose(next, nil) } else { browsing.append(next) }
    }
}

/// A folder in a list: its icon (marked when it is a git repository or
/// macOS protects it), name and a line under it.
struct FolderLabel: View {
    let name: String
    let detail: String
    var repo = false
    var protected = false
    var large = false

    var body: some View {
        HStack(spacing: 14) {
            Image(systemName: "folder.fill").font(large ? .title : .title2).foregroundStyle(Color.accentColor)
                .overlay(alignment: .bottomTrailing) {
                    if repo || protected {
                        Image(systemName: repo ? "arrow.triangle.branch" : "lock.fill")
                            .font(.system(size: 8, weight: .bold)).foregroundStyle(.secondary)
                            .padding(3).background(Color(.secondarySystemGroupedBackground), in: Circle())
                            .offset(x: 5, y: 4)
                    }
                }
                .frame(width: 34)
            VStack(alignment: .leading, spacing: 2) {
                Text(name).fontWeight(large ? .semibold : .regular).foregroundStyle(.primary).lineLimit(1)
                if !detail.isEmpty {
                    Text(detail).font(large ? .caption.monospaced() : .footnote).foregroundStyle(.secondary)
                        .lineLimit(1).truncationMode(.middle)
                }
            }
        }
    }
}

/// A folder path's last part, as the person writes paths: "app" of "~/code/app".
func folderName(_ path: String) -> String {
    if path == "~" { return String(localized: "Home") }
    // A machine's own separators: "/", or "\" on Windows.
    return path.split(whereSeparator: { $0 == "/" || $0 == "\\" }).last.map(String.init) ?? path
}
