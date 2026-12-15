import HermeshKit
import HermeshProto
import SwiftUI

/// A new project group (docs/project-groups.md §3.2): the repositories in a root folder, all chosen, each added as a
/// project when it isn't one; or, without a root folder, two or more of the machine's Git projects.
struct AddGroupSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let machineID: String
    /// The group's root folder; empty: none, the members chosen from the machine's Git projects.
    let root: String
    /// Opened from a new session, which takes the group once it is made.
    var forSession = false
    /// An in-place project of root that becomes the group, keeping its name (§4.7).
    var keeping = ""

    struct Candidate: Identifiable {
        var path: String
        var projectID: String
        var existing: Bool
        var branch: String
        var on: Bool
        var id: String { path }
    }

    @State private var name = ""
    @State private var candidates: [Candidate]?
    @State private var failed: String?
    @State private var busy = false

    private var machine: Machine? { model.machines.first { $0.machineID == machineID } }
    private var mine: [Project] { model.projects.filter { $0.machineID == machineID } }
    private var picked: [Candidate] { candidates?.filter(\.on) ?? [] }
    private var nameTaken: Bool { name != keeping && mine.contains { $0.projectID == name } }
    private var canAdd: Bool { picked.count >= 2 && !name.isEmpty && !nameTaken && machine?.online == true && !busy }

    var body: some View {
        NavigationStack {
            List {
                Section {
                    TextField("Name", text: $name)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .disabled(!keeping.isEmpty)
                        .accessibilityIdentifier("add-group-name")
                    if !root.isEmpty {
                        LabeledContent("Root Folder") {
                            Text(root).font(.subheadline.monospaced()).lineLimit(2).truncationMode(.head)
                        }
                    }
                } footer: {
                    if nameTaken { Text("“\(name)” is already a project here.") }
                }
                repositories
            }
            .navigationTitle("New Project Group")
            .navigationSubtitle(model.machineName(machineID))
            .navigationBarTitleDisplayMode(.inline)
            .task { await load() }
            .toolbar {
                CloseButton()
                ToolbarItem(placement: .confirmationAction) {
                    if busy {
                        ProgressView()
                    } else {
                        Button("Add", systemImage: "checkmark", role: .confirm) { add() }.disabled(!canAdd)
                            .accessibilityIdentifier("add-group-confirm")
                    }
                }
            }
        }
    }

    @ViewBuilder private var repositories: some View {
        Section {
            if let candidates {
                ForEach(Array(candidates.enumerated()), id: \.element.id) { i, c in
                    Button { self.candidates?[i].on.toggle() } label: {
                        HStack(spacing: 12) {
                            Image(systemName: c.on ? "checkmark.circle.fill" : "circle")
                                .font(.title3).foregroundStyle(c.on ? AnyShapeStyle(.tint) : AnyShapeStyle(.tertiary))
                            VStack(alignment: .leading, spacing: 2) {
                                HStack(spacing: 6) {
                                    Text(verbatim: c.projectID).foregroundStyle(.primary)
                                    if !c.existing {
                                        Text("New project").font(.caption2.weight(.medium)).foregroundStyle(.secondary)
                                            .padding(.horizontal, 6).padding(.vertical, 1)
                                            .background(Palette.fill, in: Capsule())
                                    }
                                }
                                Text(verbatim: ([c.path, c.branch].filter { !$0.isEmpty }).joined(separator: " · "))
                                    .font(.caption.monospaced()).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
                            }
                        }
                        .contentShape(Rectangle())
                    }
                    // The names in the text colour, as a list's choices are; only the checkmark in the accent.
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(c.on ? .isSelected : [])
                    .accessibilityIdentifier("add-group-repo-\(c.projectID)")
                }
                if candidates.isEmpty {
                    Text(root.isEmpty ? "This environment has no Git projects yet" : "No repositories in this folder")
                        .foregroundStyle(.secondary)
                }
            } else if let failed {
                Text("Couldn’t list its repositories: \(failed)").foregroundStyle(.secondary)
            } else {
                HStack(spacing: 10) {
                    ProgressView()
                    Text("Looking for repositories…").foregroundStyle(.secondary)
                }
            }
        } header: {
            HStack {
                Text("Repositories")
                Spacer()
                if let candidates, !candidates.isEmpty { Text("\(picked.count) of \(candidates.count)") }
            }
        } footer: {
            VStack(alignment: .leading, spacing: 6) {
                Text("A session works in the chosen repositories together, each in its own worktree. Choose at least two.")
                if picked.contains(where: { !$0.existing }) { Text("Repositories marked New project are added as worktree projects too.") }
            }
        }
    }

    private func load() async {
        let taken = Set(mine.map(\.projectID)), anyScript = machine?.namesInAnyScript == true
        guard !root.isEmpty else {
            candidates = mine.filter { $0.repo && !$0.isGroup }.sorted { $0.projectID < $1.projectID }
                .map { Candidate(path: $0.path, projectID: $0.projectID, existing: true, branch: $0.defaultBaseRef == "HEAD" ? "" : $0.defaultBaseRef, on: false) }
            return
        }
        if name.isEmpty { name = keeping.isEmpty ? projectIDFromFolder(folderName(root), taken: taken, anyScript: anyScript) : keeping }
        do {
            let repos = try await model.api?.repos(machine: machineID, under: root) ?? []
            var names = taken.union([name])
            candidates = repos.sorted { $0.path < $1.path }.map { r in
                if let p = mine.first(where: { $0.path == r.path && !$0.isGroup }) {
                    return Candidate(path: r.path, projectID: p.projectID, existing: true, branch: r.branch, on: true)
                }
                let id = memberProjectID(root: root, repo: r.path, taken: names, anyScript: anyScript)
                names.insert(id)
                return Candidate(path: r.path, projectID: id, existing: false, branch: r.branch, on: true)
            }
        } catch {
            failed = error.localizedDescription
        }
    }

    private func add() {
        let name = name.precomposedStringWithCanonicalMapping, members = picked
        busy = true
        Task {
            defer { busy = false }
            do {
                for c in members where !c.existing {
                    var r = Hermesh_Local_V1_AddProjectRequest()
                    r.machineID = machineID
                    r.projectID = c.projectID
                    r.path = c.path
                    r.workspace = .worktree
                    try await model.addProject(r)
                }
                var g = Hermesh_Identity_V1_SetProjectGroup()
                g.projectID = name
                g.rootPath = root
                g.members = members.map { c in .with { $0.projectID = c.projectID } }
                try await model.setProjectGroup(machine: machineID, group: g)
                model.show(String(localized: "Added project group “\(name)”"))
                if forSession { model.addedProject = AddedProject(machineID: machineID, projectID: name, worktree: true) }
                dismiss()
            } catch {
                model.report(error)
            }
        }
    }
}

/// A project group's page (docs/project-groups.md §3.6): its root folder, description, members and which of them new
/// sessions take, another repository added, and the group removed. Each change is saved as it is made.
struct ProjectGroupContent: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let group: Project
    @State private var description = ""
    @State private var removing = false

    private var machine: Machine? { model.machines.first { $0.machineID == group.machineID } }
    private var online: Bool { machine?.online == true }
    private var canPick: Bool { machine?.can(.subset) == true }
    private var mine: [Project] { model.projects.filter { $0.machineID == group.machineID } }
    /// The machine's Git projects not in it, those in its root folder only when it has one.
    private var addable: [Project] {
        mine.filter { p in
            p.repo && !p.isGroup && !group.members.contains { $0.projectID == p.projectID }
                && (group.path.isEmpty || p.path.hasPrefix(group.path.hasSuffix("/") ? group.path : group.path + "/"))
        }.sorted { $0.projectID < $1.projectID }
    }

    var body: some View {
        let onCount = group.members.filter { !$0.offByDefault }.count
        List {
            Section {
                LabeledContent("Root Folder") {
                    if group.path.isEmpty {
                        Text("None").foregroundStyle(.secondary)
                    } else {
                        Text(group.path).font(.subheadline.monospaced()).lineLimit(2).truncationMode(.head)
                    }
                }
                TextField("Description", text: $description, axis: .vertical)
                    .onSubmit { save(description: description) }
                    .submitLabel(.done)
                    .disabled(!online)
                    .accessibilityIdentifier("group-description")
            }
            Section {
                ForEach(group.members, id: \.projectID) { m in
                    let p = mine.first { $0.projectID == m.projectID }
                    HStack(spacing: 12) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(verbatim: m.projectID)
                            Text(verbatim: p?.path ?? "").font(.caption.monospaced()).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
                        }
                        Spacer(minLength: 8)
                        if canPick {
                            Toggle("In New Sessions", isOn: Binding(
                                get: { !m.offByDefault },
                                set: { on in save(members: group.members.map { x in x.projectID == m.projectID ? .with { $0.projectID = x.projectID; $0.offByDefault = !on } : x }) }
                            ))
                            .labelsHidden()
                            // The last one new sessions take stays on.
                            .disabled(!online || (!m.offByDefault && onCount <= 1))
                            .accessibilityLabel(Text("In New Sessions: \(m.projectID)"))
                        }
                    }
                    .swipeActions {
                        if group.members.count > 2 {
                            Button("Take Out", role: .destructive) { save(members: group.members.filter { $0.projectID != m.projectID }) }
                        }
                    }
                    .accessibilityIdentifier("group-member-\(m.projectID)")
                }
                Menu {
                    ForEach(addable, id: \.projectID) { p in
                        Button { save(members: group.members + [.with { $0.projectID = p.projectID }]) } label: {
                            Label { Text(verbatim: p.projectID); Text(verbatim: p.path) } icon: { Image(systemName: "folder") }
                        }
                    }
                } label: {
                    Label("Add Repository…", systemImage: "plus")
                }
                .disabled(!online || addable.isEmpty)
                .accessibilityIdentifier("group-add-repo")
            } header: {
                HStack {
                    Text("Repositories")
                    Spacer()
                    if canPick { Text("In New Sessions") }
                }
            } footer: {
                VStack(alignment: .leading, spacing: 6) {
                    if addable.isEmpty { Text(group.path.isEmpty ? "Every Git project here is in it." : "No other Git project in its root folder; add one as a project first.") }
                    Text("Changes apply to sessions started from now on. A group keeps at least two repositories.")
                }
            }
            Section {
                Button("Remove Project Group…", role: .destructive) { removing = true }
                    .disabled(!online)
                    .accessibilityIdentifier("group-remove")
                    .confirmationDialog("Remove project group “\(group.projectID)”?", isPresented: $removing, titleVisibility: .visible) {
                        Button("Remove", role: .destructive) {
                            Task {
                                do {
                                    try await model.removeProject(machine: group.machineID, project: group.projectID)
                                    dismiss()
                                } catch { model.report(error) }
                            }
                        }
                    } message: {
                        Text("Its repositories stay projects of this environment, and the sessions it already has are kept.")
                    }
            }
        }
        .onAppear { description = group.description_p }
    }

    private func save(members: [Hermesh_Identity_V1_ProjectGroupMember]? = nil, description: String? = nil) {
        var g = Hermesh_Identity_V1_SetProjectGroup()
        g.projectID = group.projectID
        g.rootPath = group.path
        g.description_p = description ?? group.description_p
        g.members = members ?? group.members
        guard g.members != group.members || g.description_p != group.description_p else { return }
        Task { do { try await model.setProjectGroup(machine: group.machineID, group: g) } catch { model.report(error) } }
    }
}
