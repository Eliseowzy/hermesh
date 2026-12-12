package io.hermesh.sessions

import hermesh.identity.v1.Identity.RuntimeMode
import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass.ListProvidersResponse
import hermesh.session.v1.SessionOuterClass.ModelSelection
import io.hermesh.kit.MemoryPrefs
import io.hermesh.kit.Prefs
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import java.util.Base64

/**
 * Remembered choices for New Session on this device, as the Mac's choiceMemory.ts: the last coding-agent machine, the
 * machine per named project, the last reasoning effort, per-machine last project, models and per-project settings, and
 * last-read projects and providers for offline machines. A port of HermeshSessions/ChoiceMemory.swift; protobuf
 * messages are kept as base64 of their bytes.
 */
class SessionChoiceStore(private val prefs: Prefs = MemoryPrefs(), private val storageKey: String = DEFAULT_STORAGE_KEY) {
    companion object {
        const val DEFAULT_STORAGE_KEY = "threadComposer"
        private val json = Json { ignoreUnknownKeys = true; explicitNulls = false }
    }

    data class ProjectBranch(val base: String? = null, val fromRemote: Boolean? = null)

    @Serializable
    data class ProjectMine(
        val worktree: Boolean? = null,
        val base: String? = null,
        val fromRemote: Boolean? = null,
        val selection: String? = null,
        val mode: Int? = null,
    ) {
        internal val pruned: ProjectMine?
            get() {
                val cleanBase = base?.takeIf { it.isNotEmpty() }
                val cleanSel = selection?.takeIf { it.isNotEmpty() }
                if (worktree == null && cleanBase == null && fromRemote == null && cleanSel == null && mode == null) return null
                return ProjectMine(worktree, cleanBase, fromRemote, cleanSel, mode)
            }
    }

    @Serializable
    data class Mine(
        val projectID: String? = null,
        val selection: String? = null,
        val herSelection: String? = null,
        val mode: Int? = null,
        val worktrees: Map<String, Boolean>? = null,
        val projects: Map<String, ProjectMine>? = null,
    )

    @Serializable
    private data class Kept(
        val machineID: String? = null,
        val byProject: Map<String, String>? = null,
        val effort: String? = null,
        val byMachine: Map<String, Mine> = emptyMap(),
        val projects: Map<String, List<String>> = emptyMap(),
        val providers: Map<String, String> = emptyMap(),
    )

    private val pendingCheckout = mutableMapOf<String, String>()

    private var kept: Kept
        get() = prefs.string(storageKey)?.let { runCatching { json.decodeFromString(Kept.serializer(), it) }.getOrNull() } ?: Kept()
        set(value) = prefs.set(storageKey, json.encodeToString(Kept.serializer(), value))

    private fun b64(bytes: ByteArray) = Base64.getEncoder().encodeToString(bytes)
    private fun bytes(s: String?) = s?.let { runCatching { Base64.getDecoder().decode(it) }.getOrNull() }
    private fun selectionOf(s: String?) = bytes(s)?.let { runCatching { ModelSelection.parseFrom(it) }.getOrNull() }

    private fun slotKey(machine: String, project: String) = "$machine\u0000$project"

    fun pendingCheckoutBranch(machine: String, project: String): String {
        if (machine.isEmpty() || project.isEmpty() || project == SCRATCH_PROJECT) return ""
        return pendingCheckout[slotKey(machine, project)] ?: ""
    }

    fun setPendingCheckoutBranch(machine: String, project: String, branch: String) {
        if (machine.isEmpty() || project.isEmpty() || project == SCRATCH_PROJECT) return
        val k = slotKey(machine, project)
        if (branch.isEmpty()) pendingCheckout.remove(k) else pendingCheckout[k] = branch
    }

    fun clearPendingCheckoutBranch(machine: String, project: String) {
        if (machine.isEmpty() || project.isEmpty()) return
        pendingCheckout.remove(slotKey(machine, project))
    }

    private fun applyTarget(k: Kept, machine: String, project: String?): Kept {
        var out = k.copy(machineID = machine)
        if (!project.isNullOrEmpty()) {
            val m = (out.byMachine[machine] ?: Mine()).copy(projectID = project)
            out = out.copy(byMachine = out.byMachine + (machine to m))
            if (project != SCRATCH_PROJECT) out = out.copy(byProject = (out.byProject ?: emptyMap()) + (project to machine))
        }
        return out
    }

    private fun updateProject(m: Mine, project: String, mutate: (ProjectMine) -> ProjectMine): Mine {
        val map = (m.projects ?: emptyMap()).toMutableMap()
        val pruned = mutate(map[project] ?: ProjectMine()).pruned
        if (pruned != null) map[project] = pruned else map.remove(project)
        return m.copy(projects = map.ifEmpty { null })
    }

    private fun withMine(k: Kept, machine: String, m: Mine) = k.copy(byMachine = k.byMachine + (machine to m))

    val lastMachine: String? get() = kept.machineID
    val projectMachines: Map<String, String> get() = kept.byProject ?: emptyMap()
    val effort: String? get() = kept.effort?.takeIf { it.isNotEmpty() }

    fun projectMachine(project: String): String? {
        if (project.isEmpty() || project == SCRATCH_PROJECT) return null
        return kept.byProject?.get(project)?.takeIf { it.isNotEmpty() }
    }

    fun mine(machine: String): Mine? = kept.byMachine[machine]

    fun rememberTarget(machine: String, project: String) {
        if (machine.isEmpty() || project.isEmpty()) return
        kept = applyTarget(kept, machine, project)
    }

    fun selection(machine: String, project: String = ""): ModelSelection? {
        if (machine.isEmpty()) return null
        val m = mine(machine) ?: return null
        if (project.isNotEmpty()) selectionOf(m.projects?.get(project)?.selection)?.takeIf { it.instanceId.isNotEmpty() }?.let { return it }
        return selectionOf(m.selection)
    }

    fun lastSelection(machine: String) = selection(machine)

    fun rememberSelection(machine: String, project: String, selection: ModelSelection, effort: String? = null) {
        if (machine.isEmpty() || selection.instanceId.isEmpty()) return
        val encoded = b64(selection.toByteArray())
        var k = applyTarget(kept, machine, project.ifEmpty { null })
        if (!effort.isNullOrEmpty()) k = k.copy(effort = effort)
        var m = (k.byMachine[machine] ?: Mine()).copy(selection = encoded)
        if (project.isNotEmpty()) m = updateProject(m, project) { it.copy(selection = encoded) }
        kept = withMine(k, machine, m)
    }

    fun rememberEffort(next: String) {
        if (next.isEmpty()) return
        val k = kept
        if (k.effort == next) return
        kept = k.copy(effort = next)
    }

    fun lastHerSelection(machine: String): ModelSelection? = selectionOf(mine(machine)?.herSelection)

    fun rememberHer(machine: String, selection: ModelSelection) {
        if (machine.isEmpty() || selection.model.isEmpty()) return
        val k = kept
        kept = withMine(k, machine, (k.byMachine[machine] ?: Mine()).copy(herSelection = b64(selection.toByteArray())))
    }

    fun forgetHer(machine: String) {
        if (machine.isEmpty()) return
        val k = kept
        val m = k.byMachine[machine] ?: return
        if (m.herSelection == null) return
        kept = withMine(k, machine, m.copy(herSelection = null))
    }

    fun worktree(machine: String, project: String): Boolean? {
        if (machine.isEmpty() || project.isEmpty() || project == SCRATCH_PROJECT) return null
        val m = mine(machine)
        return m?.projects?.get(project)?.worktree ?: m?.worktrees?.get(project)
    }

    fun rememberWorktree(machine: String, project: String, worktree: Boolean) {
        if (machine.isEmpty() || project.isEmpty() || project == SCRATCH_PROJECT) return
        val k = applyTarget(kept, machine, project)
        var m = k.byMachine[machine] ?: Mine()
        m = m.copy(worktrees = (m.worktrees ?: emptyMap()) + (project to worktree))
        m = updateProject(m, project) { it.copy(worktree = worktree) }
        kept = withMine(k, machine, m)
    }

    fun forgetWorktree(machine: String, project: String) {
        if (machine.isEmpty() || project.isEmpty()) return
        val k = kept
        var m = k.byMachine[machine] ?: return
        val hadLegacy = m.worktrees?.get(project) != null
        val hadProject = m.projects?.get(project)?.worktree != null
        if (!hadLegacy && !hadProject) return
        m.worktrees?.let { w -> m = m.copy(worktrees = (w - project).ifEmpty { null }) }
        m = updateProject(m, project) { it.copy(worktree = null) }
        kept = withMine(k, machine, m)
    }

    fun branch(machine: String, project: String): ProjectBranch {
        if (machine.isEmpty() || project.isEmpty() || project == SCRATCH_PROJECT) return ProjectBranch()
        val pm = mine(machine)?.projects?.get(project)
        return ProjectBranch(pm?.base?.takeIf { it.isNotEmpty() }, pm?.fromRemote)
    }

    fun rememberBranch(machine: String, project: String, base: String? = null, fromRemote: Boolean? = null) {
        if (machine.isEmpty() || project.isEmpty() || project == SCRATCH_PROJECT) return
        val k = applyTarget(kept, machine, project)
        val m = updateProject(k.byMachine[machine] ?: Mine(), project) {
            var p = it
            if (base != null) p = p.copy(base = base.ifEmpty { null })
            if (fromRemote != null) p = p.copy(fromRemote = fromRemote)
            p
        }
        kept = withMine(k, machine, m)
    }

    fun clearBranchBase(machine: String, project: String) {
        if (machine.isEmpty() || project.isEmpty() || project == SCRATCH_PROJECT) return
        val k = kept
        val m = k.byMachine[machine] ?: return
        if (m.projects?.get(project)?.base == null) return
        kept = withMine(k, machine, updateProject(m, project) { it.copy(base = null) })
    }

    fun mode(machine: String, project: String = ""): RuntimeMode? {
        if (machine.isEmpty()) return null
        val m = mine(machine) ?: return null
        val raw = (if (project.isNotEmpty()) m.projects?.get(project)?.mode else null) ?: m.mode ?: return null
        return RuntimeMode.forNumber(raw)
    }

    fun rememberMode(machine: String, project: String, mode: RuntimeMode, updateTarget: Boolean = true) {
        if (machine.isEmpty()) return
        var k = kept
        if (updateTarget) k = applyTarget(k, machine, project.ifEmpty { null })
        var m = (k.byMachine[machine] ?: Mine()).copy(mode = mode.number)
        if (project.isNotEmpty()) m = updateProject(m, project) { it.copy(mode = mode.number) }
        kept = withMine(k, machine, m)
    }

    fun forgetProjectChoices(machine: String, project: String) {
        if (machine.isEmpty() || project.isEmpty()) return
        clearPendingCheckoutBranch(machine, project)
        var k = kept
        var changed = false
        k.byMachine[machine]?.let { orig ->
            var m = orig
            m.worktrees?.let { w -> if (project in w) { m = m.copy(worktrees = (w - project).ifEmpty { null }); changed = true } }
            m.projects?.let { p -> if (project in p) { m = m.copy(projects = (p - project).ifEmpty { null }); changed = true } }
            if (changed) k = withMine(k, machine, m)
        }
        if (k.byProject?.get(project) == machine) {
            k = k.copy(byProject = (k.byProject!! - project).ifEmpty { null })
            changed = true
        }
        if (changed) kept = k
    }

    fun remember(
        machine: String,
        project: String,
        selection: ModelSelection,
        mode: RuntimeMode,
        worktree: Boolean? = null,
        base: String? = null,
        fromRemote: Boolean? = null,
        effort: String? = null,
    ) {
        if (machine.isEmpty()) return
        var k = applyTarget(kept, machine, project.ifEmpty { null })
        if (!effort.isNullOrEmpty()) k = k.copy(effort = effort)
        var m = (k.byMachine[machine] ?: Mine()).copy(projectID = project)
        val encoded = if (selection.instanceId.isNotEmpty()) b64(selection.toByteArray()) else null
        if (encoded != null) m = m.copy(selection = encoded)
        m = m.copy(mode = mode.number)
        if (project.isNotEmpty() && project != SCRATCH_PROJECT && worktree != null) m = m.copy(worktrees = (m.worktrees ?: emptyMap()) + (project to worktree))
        if (project.isNotEmpty()) {
            m = updateProject(m, project) {
                var p = it
                if (project != SCRATCH_PROJECT) {
                    if (worktree != null) p = p.copy(worktree = worktree)
                    if (base != null) p = p.copy(base = base.ifEmpty { null })
                    if (fromRemote != null) p = p.copy(fromRemote = fromRemote)
                }
                if (encoded != null) p = p.copy(selection = encoded)
                p.copy(mode = mode.number)
            }
        }
        kept = withMine(k, machine, m)
    }

    fun keepProjects(projects: List<Local.Project>, machines: List<Local.Machine>) {
        var k = kept
        for (m in machines) {
            if (!(m.online || m.local)) continue
            val its = projects.filter { it.machineId == m.machineId }
            if (its.isNotEmpty()) k = k.copy(projects = k.projects + (m.machineId to its.map { b64(it.toByteArray()) }))
        }
        kept = k
    }

    fun lastProjects(machine: String): List<Local.Project> =
        (kept.projects[machine] ?: emptyList()).mapNotNull { s -> bytes(s)?.let { runCatching { Local.Project.parseFrom(it) }.getOrNull() } }

    fun keepProviders(machine: String, res: ListProvidersResponse) {
        val k = kept
        kept = k.copy(providers = k.providers + (machine to b64(res.toByteArray())))
    }

    fun lastProviders(machine: String): ListProvidersResponse? =
        bytes(kept.providers[machine])?.let { runCatching { ListProvidersResponse.parseFrom(it) }.getOrNull() }
}
