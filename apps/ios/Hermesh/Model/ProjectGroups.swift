import Foundation
import HermeshProto

// Project groups (docs/project-groups.md): a project whose members are other Git projects of its machine,
// worked on together in one session. As the desktop's packages/core/src/groups.ts.

/// What a machine says it can do with groups (MachineStatus.abilities, §4.1.2).
enum GroupAbility: String {
    case groups = "project_groups"
    case root = "project_group_root"
    case subset = "project_group_subset"
    case inPlace = "project_group_in_place"
}

extension Machine {
    func can(_ ability: GroupAbility) -> Bool { status.abilities.contains(ability.rawValue) }
}

extension Project {
    /// Whether it is a project group: one with members.
    var isGroup: Bool { !members.isEmpty }
    /// The members a new session works in unless asked otherwise (§3.3): those not off by default.
    var defaultMembers: [String] { members.filter { !$0.offByDefault }.map(\.projectID) }
}

/// The groups of these projects that have this one as a member.
func groupsWith(_ projects: [Project], machineID: String, projectID: String) -> [Project] {
    projects.filter { $0.machineID == machineID && $0.members.contains { $0.projectID == projectID } }
}

/// A project's name from a folder's: lower case, what a name can't hold as dashes, numbered when taken.
func projectIDFromFolder(_ folder: String, taken: Set<String>) -> String {
    let s = folder.lowercased().map { c in c.isLetter && c.isASCII || c.isNumber && c.isASCII || "._-".contains(c) ? String(c) : "-" }.joined()
    let t = s.drop { "-._".contains($0) }
    let base = t.isEmpty ? "project" : String(t.prefix(60))
    var n = base, i = 2
    while taken.contains(n) {
        n = "\(base)-\(i)"
        i += 1
    }
    return n
}

/// The name a repository found in a group's root folder is added under (§3.2): the root folder's name, a dash and
/// the repository's folder name ("~/code/shop/api" → "shop-api"), made unique as a project's name is.
func memberProjectID(root: String, repo: String, taken: Set<String>) -> String {
    let r = folderName(root), leaf = folderName(repo)
    return projectIDFromFolder(r.isEmpty ? leaf : "\(r)-\(leaf)", taken: taken)
}

/// A branch a group session can start from, and the members that have it.
struct GroupBranch: Equatable {
    var name: String
    var has: [String]
}

/// The branches a group session can start from (§3.4): every branch any of its members has, those every member has
/// first, each with the members that have it. Hermesh's own session branches are left out.
func groupBranches(_ members: [(projectID: String, branches: [String])]) -> [GroupBranch] {
    var order: [String] = []
    var by: [String: [String]] = [:]
    for m in members {
        for b in Set(m.branches) where !b.isEmpty && !b.hasPrefix("hermesh/") {
            if by[b] == nil { order.append(b) }
            by[b, default: []].append(m.projectID)
        }
    }
    return order.map { GroupBranch(name: $0, has: by[$0] ?? []) }
        .sorted { $0.has.count != $1.has.count ? $0.has.count > $1.has.count : $0.name < $1.name }
}
