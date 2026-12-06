import Foundation
import HermeshProto

// Cross-environment session migration preflight, menu state, and byte-budget helpers
// (Swift port of `@hermesh/core` `migration.ts` and desktop `migrationModel.ts`).

public let migrationMinFreeBytes: UInt64 = 1024 * 1024 * 1024 // 1 GiB

public enum MigrationBlockReason: Equatable, Sendable {
    case herUnsupported
    case scratchUnsupported
    case sourceArchived
    case sourceOffline
    case targetOffline
    case targetPaused
    case targetOutdated
    case targetNoGit
    case projectMissing(projectID: String)
    case noReadyAgent
    case targetDiskLow
}

public struct MigrationResolveDetails: Equatable, Sendable {
    public var targetProjectID: String
    public var needsAgentSwitch: Bool
    public var fallbackAgents: [String]
    public var isRunning: Bool
    public var isWaitingInput: Bool

    public init(
        targetProjectID: String,
        needsAgentSwitch: Bool,
        fallbackAgents: [String],
        isRunning: Bool,
        isWaitingInput: Bool
    ) {
        self.targetProjectID = targetProjectID
        self.needsAgentSwitch = needsAgentSwitch
        self.fallbackAgents = fallbackAgents
        self.isRunning = isRunning
        self.isWaitingInput = isWaitingInput
    }
}

public enum MigrationPreflight: Equatable, Sendable {
    case same
    case blocked(MigrationBlockReason)
    case resolve(MigrationResolveDetails)
    case ready(targetProjectID: String)

    public var targetProjectID: String? {
        switch self {
        case .ready(let id): id
        case .resolve(let d): d.targetProjectID
        case .same, .blocked: nil
        }
    }

    public var isAllowed: Bool {
        switch self {
        case .ready, .resolve: true
        case .same, .blocked: false
        }
    }
}

/// Matches a source session's project to a registered project on `targetMachineID`
/// using normalized Git origin URL, initial root commit, or exact Git repo `projectID`.
public func matchTargetProject(
    _ session: Session,
    targetMachineID: String,
    projects: [Hermesh_Local_V1_Project]
) -> Hermesh_Local_V1_Project? {
    if session.projectID == scratchProject {
        return nil
    }
    let srcProj = projects.first { $0.machineID == session.machineID && $0.projectID == session.projectID }
    let candidates = projects.filter { $0.machineID == targetMachineID }
    guard !candidates.isEmpty else { return nil }

    func pickBest(_ list: [Hermesh_Local_V1_Project]) -> Hermesh_Local_V1_Project? {
        guard !list.isEmpty else { return nil }
        return list.first { $0.projectID == session.projectID } ?? list[0]
    }

    let srcRemote = (srcProj?.hasRepoIdentity == true ? srcProj?.repoIdentity.canonicalRemote : nil)?
        .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    if !srcRemote.isEmpty {
        let matched = candidates.filter {
            ($0.hasRepoIdentity ? $0.repoIdentity.canonicalRemote.trimmingCharacters(in: .whitespacesAndNewlines) : "") == srcRemote
        }
        if let best = pickBest(matched) { return best }
    }

    let srcRoot = (srcProj?.hasRepoIdentity == true ? srcProj?.repoIdentity.rootCommit : nil)?
        .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    if !srcRoot.isEmpty {
        let matched = candidates.filter {
            ($0.hasRepoIdentity ? $0.repoIdentity.rootCommit.trimmingCharacters(in: .whitespacesAndNewlines) : "") == srcRoot
        }
        if let best = pickBest(matched) { return best }
    }

    if let sameName = candidates.first(where: { $0.projectID == session.projectID }),
       let srcProj, srcProj.repo, sameName.repo
    {
        let dstRemote = sameName.hasRepoIdentity ? sameName.repoIdentity.canonicalRemote.trimmingCharacters(in: .whitespacesAndNewlines) : ""
        let dstRoot = sameName.hasRepoIdentity ? sameName.repoIdentity.rootCommit.trimmingCharacters(in: .whitespacesAndNewlines) : ""
        if (!srcRemote.isEmpty && !dstRemote.isEmpty && srcRemote != dstRemote) ||
           (!srcRoot.isEmpty && !dstRoot.isEmpty && srcRoot != dstRoot)
        {
            return nil
        }
        return sameName
    }
    return nil
}

/// Ready (installed, signed-in, enabled) coding agents on a machine, in display order.
public func readyMigrationAgents(_ machine: Hermesh_Local_V1_Machine?) -> [String] {
    guard let machine, machine.hasStatus else { return [] }
    return machine.status.agents
        .filter { $0.available && $0.loggedIn && !$0.disabled && !$0.name.isEmpty && $0.name != herAgent }
        .map(\.name)
}

/// Pure 0ms preflight check used during drag hover, context menus, and confirmation sheets.
public func evaluateMigrationTarget(
    _ session: Session,
    targetMachine: Hermesh_Local_V1_Machine?,
    sourceMachine: Hermesh_Local_V1_Machine?,
    projects: [Hermesh_Local_V1_Project]
) -> MigrationPreflight {
    guard let targetMachine else { return .blocked(.targetOffline) }
    if session.machineID == targetMachine.machineID { return .same }

    if session.isHerConversation { return .blocked(.herUnsupported) }
    if session.projectID == scratchProject { return .blocked(.scratchUnsupported) }
    if session.status == .archived { return .blocked(.sourceArchived) }

    if let sourceMachine, !sourceMachine.online && !sourceMachine.local {
        return .blocked(.sourceOffline)
    }
    if !targetMachine.online && !targetMachine.local {
        return .blocked(.targetOffline)
    }
    if targetMachine.hasStatus && targetMachine.status.paused {
        return .blocked(.targetPaused)
    }

    let targetAbilities = targetMachine.hasStatus ? targetMachine.status.abilities : []
    if !targetAbilities.isEmpty && !targetAbilities.contains("session_migration") {
        return .blocked(.targetOutdated)
    }
    let sourceAbilities = sourceMachine?.hasStatus == true ? sourceMachine!.status.abilities : []
    if !sourceAbilities.isEmpty && !sourceAbilities.contains("session_migration") {
        return .blocked(.targetOutdated)
    }
    if !targetAbilities.isEmpty && !targetAbilities.contains("git") {
        return .blocked(.targetNoGit)
    }

    guard let targetProject = matchTargetProject(session, targetMachineID: targetMachine.machineID, projects: projects) else {
        return .blocked(.projectMissing(projectID: session.projectID))
    }

    let freeBytes = targetMachine.hasStatus ? targetMachine.status.diskFreeBytes : 0
    if freeBytes > 0 && freeBytes < migrationMinFreeBytes {
        return .blocked(.targetDiskLow)
    }

    let readyAgents = readyMigrationAgents(targetMachine)
    if readyAgents.isEmpty {
        return .blocked(.noReadyAgent)
    }

    let sourceAgent = !session.agent.isEmpty ? session.agent : session.modelSelection.instanceID
    let needsAgentSwitch = sourceAgent.isEmpty || !readyAgents.contains(sourceAgent)
    let isRunning = session.status == .running || session.status == .preparing || session.status == .queued
    let isWaitingInput = session.status == .waitingInput

    if needsAgentSwitch || isRunning || isWaitingInput {
        return .resolve(
            MigrationResolveDetails(
                targetProjectID: targetProject.projectID,
                needsAgentSwitch: needsAgentSwitch,
                fallbackAgents: readyAgents,
                isRunning: isRunning,
                isWaitingInput: isWaitingInput
            )
        )
    }
    return .ready(targetProjectID: targetProject.projectID)
}

public enum ContinueOnDisabledReason: Equatable, Sendable {
    case scratchUnsupported
    case sourceOffline
    case noOnlineEnvironment
}

public struct ContinueOnMenuTarget: Equatable, Sendable {
    public var machine: Hermesh_Local_V1_Machine
    public var preflight: MigrationPreflight

    public init(machine: Hermesh_Local_V1_Machine, preflight: MigrationPreflight) {
        self.machine = machine
        self.preflight = preflight
    }
}

public enum ContinueOnMenuState: Equatable, Sendable {
    case hidden
    case disabled(ContinueOnDisabledReason)
    case submenu([ContinueOnMenuTarget])
}

/// Computes the "Continue On" submenu state for a session on iOS (mirrors `@hermesh/core` `evaluateContinueOnMenu`).
public func evaluateContinueOnMenu(
    _ session: Session,
    machines: [Hermesh_Local_V1_Machine],
    projects: [Hermesh_Local_V1_Project]
) -> ContinueOnMenuState {
    if session.status == .archived || session.isHerConversation {
        return .hidden
    }
    let others = machines
        .filter { $0.machineID != session.machineID }
        .sorted { a, b in
            if a.local != b.local { return a.local && !b.local }
            return a.machineName.localizedStandardCompare(b.machineName) == .orderedAscending
        }
    if others.isEmpty {
        return .hidden
    }
    if session.projectID == scratchProject {
        return .disabled(.scratchUnsupported)
    }
    let sourceMachine = machines.first { $0.machineID == session.machineID }
    if let sourceMachine, !sourceMachine.online && !sourceMachine.local {
        return .disabled(.sourceOffline)
    }
    let onlineOthers = others.filter { $0.online || $0.local }
    if onlineOthers.isEmpty {
        return .disabled(.noOnlineEnvironment)
    }
    let targets = onlineOthers.compactMap { tm -> ContinueOnMenuTarget? in
        let pre = evaluateMigrationTarget(session, targetMachine: tm, sourceMachine: sourceMachine, projects: projects)
        guard pre != .same else { return nil }
        return ContinueOnMenuTarget(machine: tm, preflight: pre)
    }
    return targets.isEmpty ? .disabled(.noOnlineEnvironment) : .submenu(targets)
}

public func formatMigrationBytes(_ bytes: UInt64) -> String {
    if bytes == 0 { return "0 B" }
    let units = ["B", "KB", "MB", "GB"]
    var v = Double(bytes)
    var i = 0
    while v >= 1024 && i < units.count - 1 {
        v /= 1024
        i += 1
    }
    if v >= 10 || i == 0 {
        return "\(Int(v.rounded())) \(units[i])"
    }
    return String(format: "%.1f %@", v, units[i])
}

public func computeOversizeRemaining(
    effectiveLimitBytes: UInt64,
    baseChangesBytes: UInt64,
    oversizeFiles: [Hermesh_Session_V1_MigrationFileInfo],
    skippedPaths: Set<String>
) -> (remainingBytes: UInt64, effectiveLimit: UInt64, fits: Bool) {
    let singleCap: UInt64 = 100 * 1024 * 1024
    var remaining = baseChangesBytes
    var hasUnskippedOversize = false
    for f in oversizeFiles where !skippedPaths.contains(f.path) {
        remaining &+= f.sizeBytes
        if f.sizeBytes > singleCap || (effectiveLimitBytes > 0 && f.sizeBytes > effectiveLimitBytes) {
            hasUnskippedOversize = true
        }
    }
    let fits = effectiveLimitBytes > 0 && remaining <= effectiveLimitBytes && !hasUnskippedOversize
    return (remaining, effectiveLimitBytes, fits)
}
