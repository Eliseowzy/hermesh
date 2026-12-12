package io.hermesh.sessions

import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass.MigrationFileInfo
import hermesh.session.v1.SessionOuterClass.SessionStatus
import io.hermesh.kit.Formats
import io.hermesh.kit.localizedStandardCompare

// Cross-environment session migration preflight, menu state, and byte-budget helpers (a port of
// HermeshSessions/Migration.swift, itself of `@hermesh/core` `migration.ts` and desktop `migrationModel.ts`).

const val MIGRATION_MIN_FREE_BYTES: Long = 1024L * 1024 * 1024 // 1 GiB

sealed class MigrationBlockReason {
    data object HerUnsupported : MigrationBlockReason()
    data object ScratchUnsupported : MigrationBlockReason()
    data object SourceArchived : MigrationBlockReason()
    data object SourceOffline : MigrationBlockReason()
    data object TargetOffline : MigrationBlockReason()
    data object TargetPaused : MigrationBlockReason()
    data object TargetOutdated : MigrationBlockReason()
    data object TargetNoGit : MigrationBlockReason()
    data class ProjectMissing(val projectId: String) : MigrationBlockReason()
    data object NoReadyAgent : MigrationBlockReason()
    data object TargetDiskLow : MigrationBlockReason()
}

data class MigrationResolveDetails(
    val targetProjectId: String,
    val needsAgentSwitch: Boolean,
    val fallbackAgents: List<String>,
    val isRunning: Boolean,
    val isWaitingInput: Boolean,
)

sealed class MigrationPreflight {
    data object Same : MigrationPreflight()
    data class Blocked(val reason: MigrationBlockReason) : MigrationPreflight()
    data class Resolve(val details: MigrationResolveDetails) : MigrationPreflight()
    data class Ready(override val targetProjectId: String) : MigrationPreflight()

    open val targetProjectId: String? get() = (this as? Resolve)?.details?.targetProjectId

    val isAllowed get() = this is Ready || this is Resolve
}

/**
 * Matches a source session's project to a registered project on targetMachineId using normalized Git origin URL,
 * initial root commit, or exact Git repo projectId.
 */
fun matchTargetProject(session: Session, targetMachineId: String, projects: List<Local.Project>): Local.Project? {
    if (session.projectId == SCRATCH_PROJECT) return null
    val srcProj = projects.firstOrNull { it.machineId == session.machineId && it.projectId == session.projectId }
    val candidates = projects.filter { it.machineId == targetMachineId }
    if (candidates.isEmpty()) return null

    fun pickBest(list: List<Local.Project>) = if (list.isEmpty()) null else list.firstOrNull { it.projectId == session.projectId } ?: list[0]
    fun remote(p: Local.Project?) = if (p != null && p.hasRepoIdentity()) p.repoIdentity.canonicalRemote.trim() else ""
    fun root(p: Local.Project?) = if (p != null && p.hasRepoIdentity()) p.repoIdentity.rootCommit.trim() else ""

    val srcRemote = remote(srcProj)
    if (srcRemote.isNotEmpty()) pickBest(candidates.filter { remote(it) == srcRemote })?.let { return it }
    val srcRoot = root(srcProj)
    if (srcRoot.isNotEmpty()) pickBest(candidates.filter { root(it) == srcRoot })?.let { return it }

    val sameName = candidates.firstOrNull { it.projectId == session.projectId }
    if (sameName != null && srcProj != null && srcProj.repo && sameName.repo) {
        val dstRemote = remote(sameName)
        val dstRoot = root(sameName)
        if ((srcRemote.isNotEmpty() && dstRemote.isNotEmpty() && srcRemote != dstRemote) ||
            (srcRoot.isNotEmpty() && dstRoot.isNotEmpty() && srcRoot != dstRoot)
        ) {
            return null
        }
        return sameName
    }
    return null
}

/** Ready (installed, signed-in, enabled) coding agents on a machine, in display order. */
fun readyMigrationAgents(machine: Local.Machine?): List<String> {
    if (machine == null || !machine.hasStatus()) return emptyList()
    return machine.status.agentsList.filter { it.available && it.loggedIn && !it.disabled && it.name.isNotEmpty() && it.name != HER_AGENT }.map { it.name }
}

/** Pure preflight check used during context menus and confirmation sheets. */
fun evaluateMigrationTarget(session: Session, targetMachine: Local.Machine?, sourceMachine: Local.Machine?, projects: List<Local.Project>): MigrationPreflight {
    if (targetMachine == null) return MigrationPreflight.Blocked(MigrationBlockReason.TargetOffline)
    if (session.machineId == targetMachine.machineId) return MigrationPreflight.Same

    if (session.isHerConversation) return MigrationPreflight.Blocked(MigrationBlockReason.HerUnsupported)
    if (session.projectId == SCRATCH_PROJECT) return MigrationPreflight.Blocked(MigrationBlockReason.ScratchUnsupported)
    if (session.status == SessionStatus.SESSION_STATUS_ARCHIVED) return MigrationPreflight.Blocked(MigrationBlockReason.SourceArchived)

    if (sourceMachine != null && !sourceMachine.online && !sourceMachine.local) return MigrationPreflight.Blocked(MigrationBlockReason.SourceOffline)
    if (!targetMachine.online && !targetMachine.local) return MigrationPreflight.Blocked(MigrationBlockReason.TargetOffline)
    if (targetMachine.hasStatus() && targetMachine.status.paused) return MigrationPreflight.Blocked(MigrationBlockReason.TargetPaused)

    val targetAbilities = if (targetMachine.hasStatus()) targetMachine.status.abilitiesList else emptyList()
    if (targetAbilities.isNotEmpty() && "session_migration" !in targetAbilities) return MigrationPreflight.Blocked(MigrationBlockReason.TargetOutdated)
    val sourceAbilities = if (sourceMachine != null && sourceMachine.hasStatus()) sourceMachine.status.abilitiesList else emptyList()
    if (sourceAbilities.isNotEmpty() && "session_migration" !in sourceAbilities) return MigrationPreflight.Blocked(MigrationBlockReason.TargetOutdated)
    if (targetAbilities.isNotEmpty() && "git" !in targetAbilities) return MigrationPreflight.Blocked(MigrationBlockReason.TargetNoGit)

    val targetProject = matchTargetProject(session, targetMachine.machineId, projects)
        ?: return MigrationPreflight.Blocked(MigrationBlockReason.ProjectMissing(session.projectId))

    val freeBytes = if (targetMachine.hasStatus()) targetMachine.status.diskFreeBytes else 0L
    if (freeBytes > 0 && freeBytes < MIGRATION_MIN_FREE_BYTES) return MigrationPreflight.Blocked(MigrationBlockReason.TargetDiskLow)

    val readyAgents = readyMigrationAgents(targetMachine)
    if (readyAgents.isEmpty()) return MigrationPreflight.Blocked(MigrationBlockReason.NoReadyAgent)

    val sourceAgent = session.agent.ifEmpty { session.modelSelection.instanceId }
    val needsAgentSwitch = sourceAgent.isEmpty() || sourceAgent !in readyAgents
    val isRunning = session.status == SessionStatus.SESSION_STATUS_RUNNING || session.status == SessionStatus.SESSION_STATUS_PREPARING ||
        session.status == SessionStatus.SESSION_STATUS_QUEUED
    val isWaitingInput = session.status == SessionStatus.SESSION_STATUS_WAITING_INPUT

    if (needsAgentSwitch || isRunning || isWaitingInput) {
        return MigrationPreflight.Resolve(MigrationResolveDetails(targetProject.projectId, needsAgentSwitch, readyAgents, isRunning, isWaitingInput))
    }
    return MigrationPreflight.Ready(targetProject.projectId)
}

enum class ContinueOnDisabledReason { ScratchUnsupported, SourceOffline, NoOnlineEnvironment }

data class ContinueOnMenuTarget(val machine: Local.Machine, val preflight: MigrationPreflight)

sealed class ContinueOnMenuState {
    data object Hidden : ContinueOnMenuState()
    data class Disabled(val reason: ContinueOnDisabledReason) : ContinueOnMenuState()
    data class Submenu(val targets: List<ContinueOnMenuTarget>) : ContinueOnMenuState()
}

/** Computes the "Continue On" submenu state for a session (mirrors `@hermesh/core` `evaluateContinueOnMenu`). */
fun evaluateContinueOnMenu(session: Session, machines: List<Local.Machine>, projects: List<Local.Project>): ContinueOnMenuState {
    if (session.status == SessionStatus.SESSION_STATUS_ARCHIVED || session.isHerConversation) return ContinueOnMenuState.Hidden
    val others = machines.filter { it.machineId != session.machineId }
        .sortedWith { a, b -> if (a.local != b.local) (if (a.local) -1 else 1) else localizedStandardCompare(a.machineName, b.machineName) }
    if (others.isEmpty()) return ContinueOnMenuState.Hidden
    if (session.projectId == SCRATCH_PROJECT) return ContinueOnMenuState.Disabled(ContinueOnDisabledReason.ScratchUnsupported)
    val sourceMachine = machines.firstOrNull { it.machineId == session.machineId }
    if (sourceMachine != null && !sourceMachine.online && !sourceMachine.local) return ContinueOnMenuState.Disabled(ContinueOnDisabledReason.SourceOffline)
    val onlineOthers = others.filter { it.online || it.local }
    if (onlineOthers.isEmpty()) return ContinueOnMenuState.Disabled(ContinueOnDisabledReason.NoOnlineEnvironment)
    val targets = onlineOthers.mapNotNull { tm ->
        val pre = evaluateMigrationTarget(session, tm, sourceMachine, projects)
        if (pre == MigrationPreflight.Same) null else ContinueOnMenuTarget(tm, pre)
    }
    return if (targets.isEmpty()) ContinueOnMenuState.Disabled(ContinueOnDisabledReason.NoOnlineEnvironment) else ContinueOnMenuState.Submenu(targets)
}

fun formatMigrationBytes(bytes: Long): String {
    if (bytes == 0L) return "0 B"
    val units = listOf("B", "KB", "MB", "GB")
    var v = bytes.toDouble()
    var i = 0
    while (v >= 1024 && i < units.size - 1) {
        v /= 1024
        i += 1
    }
    if (v >= 10 || i == 0) return "${roundAway(v)} ${units[i]}"
    return "${Formats.fixed(v, 1)} ${units[i]}"
}

data class OversizeRemaining(val remainingBytes: Long, val effectiveLimit: Long, val fits: Boolean)

fun computeOversizeRemaining(effectiveLimitBytes: Long, baseChangesBytes: Long, oversizeFiles: List<MigrationFileInfo>, skippedPaths: Set<String>): OversizeRemaining {
    val singleCap = 100L * 1024 * 1024
    var remaining = baseChangesBytes
    var hasUnskippedOversize = false
    for (f in oversizeFiles) {
        if (f.path in skippedPaths) continue
        remaining += f.sizeBytes
        if (f.sizeBytes > singleCap || (effectiveLimitBytes > 0 && f.sizeBytes > effectiveLimitBytes)) hasUnskippedOversize = true
    }
    val fits = effectiveLimitBytes > 0 && remaining <= effectiveLimitBytes && !hasUnskippedOversize
    return OversizeRemaining(remaining, effectiveLimitBytes, fits)
}
