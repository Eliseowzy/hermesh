import Foundation
import HermeshProto
import SwiftProtobuf

/// Remembered choices for New Session on this device, mirroring `@hermesh/desktop` `choiceMemory.ts`:
/// - `machineID`: last active coding-agent machine
/// - `byProject`: preferred machine per named project (`projectID -> machineID`)
/// - `effort`: last explicitly chosen reasoning effort level across coding models
/// - `byMachine`: per-machine last project, fallback model, Her model, and per-project settings
///   (`worktree`, worktree `base` + `fromRemote`, project `selection`, and `mode`)
/// - `projects` / `providers`: last-read caches for offline machines
public final class SessionChoiceStore {
    public static let defaultStorageKey = "threadComposer"

    public struct ProjectBranch: Equatable, Sendable {
        public var base: String?
        public var fromRemote: Bool?

        public init(base: String? = nil, fromRemote: Bool? = nil) {
            self.base = base
            self.fromRemote = fromRemote
        }
    }

    public struct ProjectMine: Codable, Equatable, Sendable {
        public var worktree: Bool?
        public var base: String?
        public var fromRemote: Bool?
        public var selection: Data?
        public var mode: Int?

        public init(
            worktree: Bool? = nil,
            base: String? = nil,
            fromRemote: Bool? = nil,
            selection: Data? = nil,
            mode: Int? = nil
        ) {
            self.worktree = worktree
            self.base = base
            self.fromRemote = fromRemote
            self.selection = selection
            self.mode = mode
        }

        var pruned: ProjectMine? {
            let cleanBase = (base?.isEmpty == false) ? base : nil
            let cleanSel = (selection?.isEmpty == false) ? selection : nil
            if worktree == nil && cleanBase == nil && fromRemote == nil && cleanSel == nil && mode == nil {
                return nil
            }
            return ProjectMine(worktree: worktree, base: cleanBase, fromRemote: fromRemote, selection: cleanSel, mode: mode)
        }
    }

    public struct Mine: Codable, Equatable, Sendable {
        public var projectID: String?
        public var selection: Data?
        public var herSelection: Data?
        public var mode: Int?
        public var worktrees: [String: Bool]?
        public var projects: [String: ProjectMine]?

        public init(
            projectID: String? = nil,
            selection: Data? = nil,
            herSelection: Data? = nil,
            mode: Int? = nil,
            worktrees: [String: Bool]? = nil,
            projects: [String: ProjectMine]? = nil
        ) {
            self.projectID = projectID
            self.selection = selection
            self.herSelection = herSelection
            self.mode = mode
            self.worktrees = worktrees
            self.projects = projects
        }
    }

    private struct Kept: Codable {
        var machineID: String?
        var byProject: [String: String]?
        var effort: String?
        var byMachine: [String: Mine] = [:]
        var projects: [String: [Data]] = [:]
        var providers: [String: Data] = [:]
    }

    private let persistent: Bool
    private let defaults: UserDefaults
    private let storageKey: String
    private var inMemory = Kept()
    private var pendingCheckout: [String: String] = [:]

    public init(
        persistent: Bool = true,
        defaults: UserDefaults = .standard,
        storageKey: String = SessionChoiceStore.defaultStorageKey
    ) {
        self.persistent = persistent
        self.defaults = defaults
        self.storageKey = storageKey
    }

    private var kept: Kept {
        get {
            guard persistent else { return inMemory }
            return defaults.data(forKey: storageKey).flatMap { try? JSONDecoder().decode(Kept.self, from: $0) } ?? Kept()
        }
        set {
            if persistent {
                defaults.set(try? JSONEncoder().encode(newValue), forKey: storageKey)
            } else {
                inMemory = newValue
            }
        }
    }

    private func slotKey(machine: String, project: String) -> String {
        "\(machine)\0\(project)"
    }

    public func pendingCheckoutBranch(machine: String, project: String) -> String {
        guard !machine.isEmpty, !project.isEmpty, project != scratchProject else { return "" }
        return pendingCheckout[slotKey(machine: machine, project: project)] ?? ""
    }

    public func setPendingCheckoutBranch(machine: String, project: String, branch: String) {
        guard !machine.isEmpty, !project.isEmpty, project != scratchProject else { return }
        let k = slotKey(machine: machine, project: project)
        if branch.isEmpty {
            pendingCheckout.removeValue(forKey: k)
        } else {
            pendingCheckout[k] = branch
        }
    }

    public func clearPendingCheckoutBranch(machine: String, project: String) {
        guard !machine.isEmpty, !project.isEmpty else { return }
        pendingCheckout.removeValue(forKey: slotKey(machine: machine, project: project))
    }

    private func applyTarget(_ k: inout Kept, machine: String, project: String?) {
        k.machineID = machine
        if let project, !project.isEmpty {
            var m = k.byMachine[machine] ?? Mine()
            m.projectID = project
            k.byMachine[machine] = m
            if project != scratchProject {
                var bp = k.byProject ?? [:]
                bp[project] = machine
                k.byProject = bp
            }
        }
    }

    private func updateProject(_ m: inout Mine, project: String, mutate: (inout ProjectMine) -> Void) {
        var map = m.projects ?? [:]
        var cur = map[project] ?? ProjectMine()
        mutate(&cur)
        if let pruned = cur.pruned {
            map[project] = pruned
        } else {
            map.removeValue(forKey: project)
        }
        m.projects = map.isEmpty ? nil : map
    }

    public var lastMachine: String? { kept.machineID }
    public var projectMachines: [String: String] { kept.byProject ?? [:] }
    public var effort: String? {
        let e = kept.effort ?? ""
        return e.isEmpty ? nil : e
    }

    public func projectMachine(_ project: String) -> String? {
        guard !project.isEmpty, project != scratchProject else { return nil }
        let mid = kept.byProject?[project] ?? ""
        return mid.isEmpty ? nil : mid
    }

    public func mine(_ machine: String) -> Mine? { kept.byMachine[machine] }

    public func rememberTarget(machine: String, project: String) {
        guard !machine.isEmpty, !project.isEmpty else { return }
        var k = kept
        applyTarget(&k, machine: machine, project: project)
        kept = k
    }

    public func selection(machine: String, project: String = "") -> Hermesh_Session_V1_ModelSelection? {
        guard !machine.isEmpty, let m = mine(machine) else { return nil }
        if !project.isEmpty,
           let data = m.projects?[project]?.selection,
           let sel = try? Hermesh_Session_V1_ModelSelection(serializedBytes: data),
           !sel.instanceID.isEmpty {
            return sel
        }
        return m.selection.flatMap { try? Hermesh_Session_V1_ModelSelection(serializedBytes: $0) }
    }

    public func lastSelection(_ machine: String) -> Hermesh_Session_V1_ModelSelection? {
        selection(machine: machine)
    }

    public func rememberSelection(machine: String, project: String, selection: Hermesh_Session_V1_ModelSelection, effort: String? = nil) {
        guard !machine.isEmpty, !selection.instanceID.isEmpty else { return }
        let encoded = try? selection.serializedData()
        var k = kept
        applyTarget(&k, machine: machine, project: project.isEmpty ? nil : project)
        if let effort, !effort.isEmpty { k.effort = effort }
        var m = k.byMachine[machine] ?? Mine()
        m.selection = encoded
        if !project.isEmpty {
            updateProject(&m, project: project) { $0.selection = encoded }
        }
        k.byMachine[machine] = m
        kept = k
    }

    public func rememberEffort(_ next: String) {
        guard !next.isEmpty else { return }
        var k = kept
        guard k.effort != next else { return }
        k.effort = next
        kept = k
    }

    public func lastHerSelection(_ machine: String) -> Hermesh_Session_V1_ModelSelection? {
        mine(machine)?.herSelection.flatMap { try? Hermesh_Session_V1_ModelSelection(serializedBytes: $0) }
    }

    public func rememberHer(machine: String, selection: Hermesh_Session_V1_ModelSelection) {
        guard !machine.isEmpty, !selection.model.isEmpty else { return }
        var k = kept
        var m = k.byMachine[machine] ?? Mine()
        m.herSelection = try? selection.serializedData()
        k.byMachine[machine] = m
        kept = k
    }

    public func forgetHer(machine: String) {
        guard !machine.isEmpty else { return }
        var k = kept
        guard var m = k.byMachine[machine], m.herSelection != nil else { return }
        m.herSelection = nil
        k.byMachine[machine] = m
        kept = k
    }

    public func worktree(machine: String, project: String) -> Bool? {
        guard !machine.isEmpty, !project.isEmpty, project != scratchProject else { return nil }
        let m = mine(machine)
        return m?.projects?[project]?.worktree ?? m?.worktrees?[project]
    }

    public func rememberWorktree(machine: String, project: String, worktree: Bool) {
        guard !machine.isEmpty, !project.isEmpty, project != scratchProject else { return }
        var k = kept
        applyTarget(&k, machine: machine, project: project)
        var m = k.byMachine[machine] ?? Mine()
        var w = m.worktrees ?? [:]
        w[project] = worktree
        m.worktrees = w
        updateProject(&m, project: project) { $0.worktree = worktree }
        k.byMachine[machine] = m
        kept = k
    }

    public func forgetWorktree(machine: String, project: String) {
        guard !machine.isEmpty, !project.isEmpty else { return }
        var k = kept
        guard var m = k.byMachine[machine] else { return }
        let hadLegacy = m.worktrees?[project] != nil
        let hadProject = m.projects?[project]?.worktree != nil
        guard hadLegacy || hadProject else { return }
        if var w = m.worktrees {
            w.removeValue(forKey: project)
            m.worktrees = w.isEmpty ? nil : w
        }
        updateProject(&m, project: project) { $0.worktree = nil }
        k.byMachine[machine] = m
        kept = k
    }

    public func branch(machine: String, project: String) -> ProjectBranch {
        guard !machine.isEmpty, !project.isEmpty, project != scratchProject else { return ProjectBranch() }
        let pm = mine(machine)?.projects?[project]
        return ProjectBranch(
            base: (pm?.base?.isEmpty == false) ? pm?.base : nil,
            fromRemote: pm?.fromRemote
        )
    }

    public func rememberBranch(machine: String, project: String, base: String? = nil, fromRemote: Bool? = nil) {
        guard !machine.isEmpty, !project.isEmpty, project != scratchProject else { return }
        var k = kept
        applyTarget(&k, machine: machine, project: project)
        var m = k.byMachine[machine] ?? Mine()
        updateProject(&m, project: project) {
            if let base { $0.base = base.isEmpty ? nil : base }
            if let fromRemote { $0.fromRemote = fromRemote }
        }
        k.byMachine[machine] = m
        kept = k
    }

    public func clearBranchBase(machine: String, project: String) {
        guard !machine.isEmpty, !project.isEmpty, project != scratchProject else { return }
        var k = kept
        guard var m = k.byMachine[machine], m.projects?[project]?.base != nil else { return }
        updateProject(&m, project: project) { $0.base = nil }
        k.byMachine[machine] = m
        kept = k
    }

    public func mode(machine: String, project: String = "") -> Hermesh_Identity_V1_RuntimeMode? {
        guard !machine.isEmpty, let m = mine(machine) else { return nil }
        guard let raw = (!project.isEmpty ? m.projects?[project]?.mode : nil) ?? m.mode else { return nil }
        return Hermesh_Identity_V1_RuntimeMode(rawValue: raw)
    }

    public func rememberMode(machine: String, project: String, mode: Hermesh_Identity_V1_RuntimeMode, updateTarget: Bool = true) {
        guard !machine.isEmpty else { return }
        var k = kept
        if updateTarget {
            applyTarget(&k, machine: machine, project: project.isEmpty ? nil : project)
        }
        var m = k.byMachine[machine] ?? Mine()
        m.mode = mode.rawValue
        if !project.isEmpty {
            updateProject(&m, project: project) { $0.mode = mode.rawValue }
        }
        k.byMachine[machine] = m
        kept = k
    }

    public func forgetProjectChoices(machine: String, project: String) {
        guard !machine.isEmpty, !project.isEmpty else { return }
        clearPendingCheckoutBranch(machine: machine, project: project)
        var k = kept
        var changed = false
        if var m = k.byMachine[machine] {
            if var w = m.worktrees, w.removeValue(forKey: project) != nil {
                m.worktrees = w.isEmpty ? nil : w
                changed = true
            }
            if var p = m.projects, p.removeValue(forKey: project) != nil {
                m.projects = p.isEmpty ? nil : p
                changed = true
            }
            if changed { k.byMachine[machine] = m }
        }
        if k.byProject?[project] == machine {
            var bp = k.byProject ?? [:]
            bp.removeValue(forKey: project)
            k.byProject = bp.isEmpty ? nil : bp
            changed = true
        }
        if changed { kept = k }
    }

    public func remember(
        machine: String,
        project: String,
        selection: Hermesh_Session_V1_ModelSelection,
        mode: Hermesh_Identity_V1_RuntimeMode,
        worktree: Bool? = nil,
        base: String? = nil,
        fromRemote: Bool? = nil,
        effort: String? = nil
    ) {
        guard !machine.isEmpty else { return }
        var k = kept
        applyTarget(&k, machine: machine, project: project.isEmpty ? nil : project)
        if let effort, !effort.isEmpty { k.effort = effort }
        var m = k.byMachine[machine] ?? Mine()
        m.projectID = project
        let encoded = !selection.instanceID.isEmpty ? (try? selection.serializedData()) : nil
        if let encoded { m.selection = encoded }
        m.mode = mode.rawValue
        if !project.isEmpty, project != scratchProject, let worktree {
            var w = m.worktrees ?? [:]
            w[project] = worktree
            m.worktrees = w
        }
        if !project.isEmpty {
            updateProject(&m, project: project) {
                if project != scratchProject {
                    if let worktree { $0.worktree = worktree }
                    if let base { $0.base = base.isEmpty ? nil : base }
                    if let fromRemote { $0.fromRemote = fromRemote }
                }
                if let encoded { $0.selection = encoded }
                $0.mode = mode.rawValue
            }
        }
        k.byMachine[machine] = m
        kept = k
    }

    public func keepProjects(_ projects: [Hermesh_Local_V1_Project], machines: [Hermesh_Local_V1_Machine]) {
        var k = kept
        for m in machines where m.online || m.local {
            let its = projects.filter { $0.machineID == m.machineID }
            if !its.isEmpty { k.projects[m.machineID] = its.compactMap { try? $0.serializedData() } }
        }
        kept = k
    }

    public func lastProjects(_ machine: String) -> [Hermesh_Local_V1_Project] {
        (kept.projects[machine] ?? []).compactMap { try? Hermesh_Local_V1_Project(serializedBytes: $0) }
    }

    public func keepProviders(_ machine: String, _ res: Hermesh_Session_V1_ListProvidersResponse) {
        var k = kept
        k.providers[machine] = try? res.serializedData()
        kept = k
    }

    public func lastProviders(_ machine: String) -> Hermesh_Session_V1_ListProvidersResponse? {
        kept.providers[machine].flatMap { try? Hermesh_Session_V1_ListProvidersResponse(serializedBytes: $0) }
    }
}
