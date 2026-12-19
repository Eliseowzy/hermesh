package io.hermesh.sessions

import hermesh.identity.v1.Identity
import hermesh.local.v1.Local
import hermesh.machine.v1.Machine
import hermesh.session.v1.SessionOuterClass.Actor
import hermesh.session.v1.SessionOuterClass.ActorKind
import hermesh.session.v1.SessionOuterClass.ModelCatalogEntry
import hermesh.session.v1.SessionOuterClass.ModelSelection
import hermesh.session.v1.SessionOuterClass.OptionChoice
import hermesh.session.v1.SessionOuterClass.OptionDescriptorType
import hermesh.session.v1.SessionOuterClass.OptionValue
import hermesh.session.v1.SessionOuterClass.ProviderInstance

// The new-session composer's rules (docs/thread-composer.md). A port of HermeshSessions/ThreadComposer.swift.

/** The workspace each machine's session kernel makes for sessions that name no project. */
const val SCRATCH_PROJECT = "scratch"

/** Who an actor is, as a session's created_by and a turn's asker say it: "owner" for the owner (or none told), else its client id. */
fun actorClientId(a: Actor?): String = if (a == null || a.kind == ActorKind.ACTOR_KIND_OWNER) "owner" else a.id

/** How hard the selected model thinks: its "reasoning" option, the levels it offers and the one chosen. */
data class Reasoning(val id: String, val choices: List<OptionChoice>, val value: String)

fun providerInstance(providers: List<ProviderInstance>, id: String) = providers.firstOrNull { it.instanceId == id }

fun modelEntry(providers: List<ProviderInstance>, sel: ModelSelection): ModelCatalogEntry? {
    val inst = providerInstance(providers, sel.instanceId) ?: return null
    return inst.modelsList.firstOrNull { it.slug == sel.model } ?: inst.modelsList.firstOrNull { it.isDefault } ?: inst.modelsList.firstOrNull()
}

private fun OptionValue?.stringOrNull() = if (this != null && kindCase == OptionValue.KindCase.STRING_VALUE) stringValue else null

fun reasoningOf(providers: List<ProviderInstance>, sel: ModelSelection): Reasoning? {
    val d = modelEntry(providers, sel)?.optionDescriptorsList?.firstOrNull {
        it.role == "reasoning" && it.type == OptionDescriptorType.OPTION_DESCRIPTOR_TYPE_SELECT && it.choicesCount > 0
    } ?: return null
    val value = sel.optionsMap[d.id].stringOrNull()
        ?: (if (d.hasCurrentValue()) d.currentValue.stringOrNull() else null)
        ?: (d.choicesList.firstOrNull { it.isDefault } ?: d.choicesList[0]).id
    return Reasoning(d.id, d.choicesList, value)
}

fun withReasoning(sel: ModelSelection, id: String, value: String): ModelSelection =
    sel.toBuilder().putOptions(id, OptionValue.newBuilder().setStringValue(value).build()).build()

/** A reasoning level that could not be kept, and the one it became. */
data class EffortChange(val from: String, val to: String)

data class ModelChoice(val selection: ModelSelection, val changed: EffortChange?)

/** Another model: its own default options, with how hard it thinks kept when it offers that level. */
fun selectModel(providers: List<ProviderInstance>, from: ModelSelection, instanceId: String, slug: String, preferredEffort: String? = null): ModelChoice {
    val inst = providerInstance(providers, instanceId)
    val entry = inst?.modelsList?.firstOrNull { it.slug == slug } ?: return ModelChoice(from, null)
    val b = ModelSelection.newBuilder().setInstanceId(inst.instanceId).setModel(entry.slug)
    for (d in entry.optionDescriptorsList) if (d.hasCurrentValue()) b.putOptions(d.id, d.currentValue)
    val sel = b.build()
    val before = reasoningOf(providers, from)
    val wanted = before?.value ?: preferredEffort?.takeIf { it.isNotEmpty() } ?: return ModelChoice(sel, null)
    val after = reasoningOf(providers, sel) ?: return ModelChoice(sel, null)
    if (wanted == after.value) return ModelChoice(sel, null)
    if (after.choices.any { it.id == wanted }) return ModelChoice(withReasoning(sel, after.id, wanted), null)
    return ModelChoice(sel, before?.let { EffortChange(it.value, after.value) })
}

/** The selection a provider starts with: its default model and that model's own options. */
fun defaultSelection(inst: ProviderInstance): ModelSelection {
    val slug = (inst.modelsList.firstOrNull { it.isDefault } ?: inst.modelsList.firstOrNull())?.slug ?: "default"
    return selectModel(listOf(inst), ModelSelection.getDefaultInstance(), inst.instanceId, slug).selection
}

/** Why a provider can't be chosen here, or null when it can. */
enum class ProviderUnusable(val raw: String) { Off("off"), NotInstalled("notInstalled"), NotForProject("notForProject"), SignedOut("signedOut") }

fun providerUnusable(inst: ProviderInstance, projectAgents: List<String>): ProviderUnusable? = when {
    !inst.enabled -> ProviderUnusable.Off
    !inst.installed -> ProviderUnusable.NotInstalled
    projectAgents.isNotEmpty() && listOf(inst.instanceId, inst.driver, inst.acpFlavor).none { it.isNotEmpty() && it in projectAgents } ->
        ProviderUnusable.NotForProject
    !inst.authenticated -> ProviderUnusable.SignedOut
    else -> null
}

/** The providers the model picker offers for the active role: only Her when talking to Her, else only coding agents. */
fun providersForRole(providers: List<ProviderInstance>, forHer: Boolean) = providers.filter { (it.instanceId == HER_AGENT) == forHer }

/** Canonical order for coding agents when rendering presence tiles (matches packages/core/src/agents.ts). */
private val presenceCanonicalOrder = listOf(
    "claude", "codex", "gemini", "antigravity", "cursor", "copilot", "opencode",
    "qwen", "goose", "omp", "auggie", "kimi", "kiro", "qoder", "qoder-cn", "deepseek", "codebuddy", "minimax", "grok",
)

private fun canonicalSortAgents(ids: List<String>): List<String> {
    val unique = ids.filter { it.isNotEmpty() && it != HER_AGENT }.distinct()
    fun rank(id: String) = presenceCanonicalOrder.indexOf(id).let { if (it < 0) Int.MAX_VALUE else it }
    return unique.sortedBy { rank(it) }
}

private fun withActiveFirst(ids: List<String>, activeProviderId: String?): List<String> {
    if (activeProviderId.isNullOrEmpty() || activeProviderId == HER_AGENT) return ids
    val idx = ids.indexOf(activeProviderId)
    if (idx <= 0) return ids
    return listOf(activeProviderId) + ids.filterIndexed { i, _ -> i != idx }
}

/** Coding agent presence on a machine: ready providers (active selection first), signed-out ones, and whether status has settled. */
data class AgentPresence(val ready: List<String>, val signedOut: List<String>, val known: Boolean)

/** Ready coding agent IDs reported on a machine's status snapshot. */
fun machineReadyAgents(machine: Local.Machine?): List<String> {
    if (machine == null || !machine.hasStatus()) return emptyList()
    return canonicalSortAgents(machine.status.agentsList.filter { it.name != HER_AGENT && !it.disabled && it.available && it.loggedIn }.map { it.name })
}

/** Whether a machine's coding agent check has settled enough to distinguish empty from still-checking. */
fun machineAgentsKnown(machine: Local.Machine?): Boolean {
    if (machine == null || !machine.hasStatus()) return false
    val coding = machine.status.agentsList.filter { it.name != HER_AGENT }
    if (coding.isEmpty()) return false
    return coding.any { it.available && !it.disabled } || coding.none { it.checking }
}

/**
 * Coding agent providers to display in the new-session presence emblem: live ListProviders when loaded, else the
 * machine status's agents, so switching roles or cold-opening does not flicker.
 */
fun agentPresenceOf(
    providers: List<ProviderInstance>,
    providersKnown: Boolean,
    machineAgents: List<Machine.AgentStatus> = emptyList(),
    activeProviderId: String? = null,
): AgentPresence {
    if (providersKnown) {
        val coding = providers.filter { it.instanceId != HER_AGENT }
        val ready = withActiveFirst(canonicalSortAgents(coding.filter { providerUnusable(it, emptyList()) == null }.map { it.instanceId }), activeProviderId)
        val signedOut = canonicalSortAgents(coding.filter { providerUnusable(it, emptyList()) == ProviderUnusable.SignedOut }.map { it.instanceId })
        return AgentPresence(ready, signedOut, true)
    }
    val coding = machineAgents.filter { it.name != HER_AGENT }
    if (coding.isEmpty()) return AgentPresence(emptyList(), emptyList(), false)
    val ready = withActiveFirst(canonicalSortAgents(coding.filter { !it.disabled && it.available && it.loggedIn }.map { it.name }), activeProviderId)
    val signedOut = canonicalSortAgents(coding.filter { !it.disabled && it.available && !it.loggedIn }.map { it.name })
    val known = ready.isNotEmpty() || signedOut.isNotEmpty() || coding.none { it.checking }
    return AgentPresence(ready, signedOut, known)
}

/**
 * Picks the initial machine for a new coding-agent session: an explicit askedMachineId; with askedAgentId, a machine
 * where that agent is ready (preferred first, then last/local/online/any); otherwise the preferred or last machine while
 * still paired, falling back to a machine with ready agents only when nothing was remembered.
 */
fun pickAgentMachine(
    machines: List<Local.Machine>,
    askedMachineId: String = "",
    preferredMachineId: String = "",
    askedAgentId: String = "",
    lastMachineId: String? = null,
): Local.Machine? {
    if (machines.isEmpty()) return null
    fun byId(id: String?) = if (id.isNullOrEmpty()) null else machines.firstOrNull { it.machineId == id }
    byId(askedMachineId)?.let { return it }

    if (askedAgentId.isNotEmpty() && askedAgentId != HER_AGENT) {
        fun hasAsked(m: Local.Machine) = askedAgentId in machineReadyAgents(m)
        fun canTryAsked(m: Local.Machine) = hasAsked(m) || !machineAgentsKnown(m)
        byId(preferredMachineId)?.takeIf { canTryAsked(it) }?.let { return it }
        byId(lastMachineId)?.takeIf { canTryAsked(it) }?.let { return it }
        machines.firstOrNull { it.local && hasAsked(it) }?.let { return it }
        machines.firstOrNull { (it.local || it.online) && hasAsked(it) }?.let { return it }
        machines.firstOrNull { hasAsked(it) }?.let { return it }
        byId(preferredMachineId)?.let { return it }
    }
    byId(preferredMachineId)?.let { return it }
    byId(lastMachineId)?.let { return it }

    val local = machines.firstOrNull { it.local }
    if (local != null && machineReadyAgents(local).isNotEmpty()) return local
    machines.firstOrNull { (it.local || it.online) && machineReadyAgents(it).isNotEmpty() }?.let { return it }
    machines.firstOrNull { machineReadyAgents(it).isNotEmpty() }?.let { return it }
    return local ?: machines.first()
}

/** Whether any machine in the workspace has at least one ready coding agent. */
fun hasAnyReadyAgent(machines: List<Local.Machine>, currentMachineId: String, currentPresence: AgentPresence): Boolean =
    currentPresence.ready.isNotEmpty() || machines.any { it.machineId != currentMachineId && machineReadyAgents(it).isNotEmpty() }

/** Whether agent availability across reachable machines is known enough to auto-fallback to Her or show empty state. */
fun allReachableAgentsKnown(machines: List<Local.Machine>, currentMachineId: String, currentPresence: AgentPresence): Boolean =
    currentPresence.known && machines.filter { it.machineId != currentMachineId && (it.local || it.online) }.all { machineAgentsKnown(it) }

/** The provider a new session starts with when nothing was used on the machine before. */
fun preferredProvider(providers: List<ProviderInstance>): ProviderInstance? {
    val ready = providers.filter { providerUnusable(it, emptyList()) == null }
    return listOf("claude", "codex", "gemini").firstNotNullOfOrNull { id -> ready.firstOrNull { it.instanceId == id } } ?: ready.firstOrNull()
        ?: providers.firstOrNull()
}

data class ProviderModels(val provider: ProviderInstance, val models: List<ModelCatalogEntry>)

/** What the search finds, by provider: a model matches by its name, short name or slug, or its provider's name. */
fun findModels(providers: List<ProviderInstance>, query: String): List<ProviderModels> {
    val q = query.trim(' ', '\t').lowercase()
    if (q.isEmpty()) return emptyList()
    return providers.mapNotNull { inst ->
        val models = inst.modelsList.filter { m -> listOf(m.name, m.shortName, m.slug, inst.displayName).any { q in it.lowercase() } }
        if (models.isEmpty()) null else ProviderModels(inst, models)
    }
}

/**
 * The project a new session takes on a machine: the current one when that machine has it, else the one last used
 * there, else a section fallback, else the temporary workspace. Skips projects whose agents exclude agentId.
 */
fun projectOnMachine(
    projects: List<Local.Project>,
    machineId: String,
    current: String,
    lastUsed: String? = null,
    fallback: String? = null,
    agentId: String = "",
): String {
    fun find(id: String?) = if (id.isNullOrEmpty()) null else projects.firstOrNull { it.machineId == machineId && it.projectId == id }
    fun allows(p: Local.Project) = agentId.isEmpty() || agentId == HER_AGENT || p.agentsCount == 0 || agentId in p.agentsList
    fun usable(id: String?): Boolean {
        if (id.isNullOrEmpty()) return false
        if (id == SCRATCH_PROJECT) return true
        return find(id)?.let { allows(it) } ?: false
    }
    if (current.isNotEmpty()) find(current)?.takeIf { allows(it) }?.let { return current }
    if (usable(lastUsed)) return lastUsed!!
    if (usable(fallback)) return fallback!!
    return SCRATCH_PROJECT
}

/** Whether a new session in a project uses its own worktree. */
fun projectWorktree(project: Local.Project?, remembered: Boolean? = null): Boolean {
    if (project == null || !(project.repo || project.workspace == Identity.Workspace.WORKSPACE_WORKTREE)) return false
    return remembered ?: (project.workspace == Identity.Workspace.WORKSPACE_WORKTREE)
}

data class GrantReach(val client: Local.Client, val all: Boolean)

/** The grants a new project on a machine would reach at once (docs/thread-composer.md §3.2). all: by "*". */
fun grantsReaching(clients: List<Local.Client>, machineId: String, projectId: String): List<GrantReach> = clients
    .filter { !it.revoked && it.hasSpec() }
    .filter { "*" in it.spec.machineIdsList || machineId in it.spec.machineIdsList }
    .filter { "*" in it.spec.projectIdsList || (projectId.isNotEmpty() && projectId in it.spec.projectIdsList) }
    .map { GrantReach(it, "*" in it.spec.projectIdsList) }

/** One step in the folder browser's breadcrumb trail ("~" is rendered as "Home" by the view). */
data class FolderCrumb(val label: String, val path: String)

private val driveRoot = Regex("[A-Za-z]:[\\\\/]*")
private val uncRoot = Regex("\\\\\\\\[^\\\\]+\\\\[^\\\\]+\\\\?")
private val driveRootCapture = Regex("([A-Za-z]:)[\\\\/]*")
private val drivePath = Regex("([A-Za-z]:)[\\\\/]*(.*)", RegexOption.DOT_MATCHES_ALL)
private val driveAbs = Regex("([A-Za-z]:)(?:[\\\\/](.*))?", RegexOption.DOT_MATCHES_ALL)
private fun isSep(c: Char) = c == '/' || c == '\\'

/** Whether path is a root container that must be opened rather than chosen ("~", "/", "C:\", a UNC share root). */
fun isUnchoosableFolderRoot(path: String) = path == "~" || path == "/" || driveRoot.matches(path) || uncRoot.matches(path)

/** Cleans a path typed into the folder browser, keeping "/" and Windows drive roots ("D:\") intact. */
fun normalizeBrowserPath(raw: String): String {
    val s = raw.trim()
    if (s.isEmpty()) return "~"
    if (s == "/") return "/"
    driveRootCapture.matchEntire(s)?.let { return it.groupValues[1] + "\\" }
    var trimmed = s
    while (trimmed.length > 1 && isSep(trimmed.last())) trimmed = trimmed.dropLast(1)
    return trimmed
}

/** Joins a child folder name onto a browsed parent path ("~", "/", "C:\", "/vol3"). */
fun joinFolderPath(parent: String, name: String): String {
    if (parent == "~") return "~/$name"
    if (parent.endsWith("/") || parent.endsWith("\\")) return "$parent$name"
    val sep = if (parent.contains("\\") && !parent.contains("/")) "\\" else "/"
    return "$parent$sep$name"
}

/** The folder a folder is in: "~" holds "~/code", "/" holds "/opt", "D:\" holds "D:\Projects". */
fun parentFolder(path: String): String {
    drivePath.matchEntire(path)?.let { m ->
        val root = m.groupValues[1] + "\\"
        val rest = m.groupValues[2].trim('/', '\\')
        if (rest.isEmpty()) return root
        val i = rest.indexOfLast { isSep(it) }
        return if (i < 0) root else root + rest.substring(0, i)
    }
    val i = path.indexOfLast { isSep(it) }
    if (i < 0) return path
    val p = path.substring(0, i)
    return p.ifEmpty { "/" }
}

private fun absoluteCrumbs(abs: String): List<FolderCrumb> {
    driveAbs.matchEntire(abs)?.let { m ->
        val root = m.groupValues[1] + "\\"
        val segs = m.groupValues[2].split('/', '\\').filter { it.isNotEmpty() }
        return listOf(FolderCrumb(root, root)) + segs.indices.map { i -> FolderCrumb(segs[i], root + segs.subList(0, i + 1).joinToString("\\")) }
    }
    if (abs.startsWith("/")) {
        val segs = abs.split('/').filter { it.isNotEmpty() }
        return listOf(FolderCrumb("/", "/")) + segs.indices.map { i -> FolderCrumb(segs[i], "/" + segs.subList(0, i + 1).joinToString("/")) }
    }
    return if (abs.isEmpty()) emptyList() else listOf(FolderCrumb(abs, abs))
}

/**
 * Breadcrumb trail for a browsed folder. Under "~", ancestors above the home folder ("/", "/home" or "C:\", "C:\Users")
 * are prepended so the person can step up out of "~" to reach other mounts.
 */
fun folderCrumbs(shown: String, fullPath: String = "", homeFullPath: String = ""): List<FolderCrumb> {
    if (shown == "~" || shown.startsWith("~/") || shown.startsWith("~\\")) {
        val rel = if (shown == "~") emptyList() else shown.drop(2).split('/', '\\').filter { it.isNotEmpty() }
        val tail = listOf(FolderCrumb("~", "~")) + rel.indices.map { i -> FolderCrumb(rel[i], "~/" + rel.subList(0, i + 1).joinToString("/")) }
        if (homeFullPath.isNotEmpty()) {
            val homeAbs = absoluteCrumbs(homeFullPath)
            return if (homeAbs.size > 1) homeAbs.dropLast(1) + tail else tail
        }
        if (fullPath.isNotEmpty()) {
            val abs = absoluteCrumbs(fullPath)
            if (abs.size > 1 + rel.size) {
                val matches = rel.withIndex().all { (idx, seg) -> abs[abs.size - rel.size + idx].label.lowercase() == seg.lowercase() }
                if (matches) return abs.dropLast(rel.size + 1) + tail
            }
        }
        return tail
    }
    return absoluteCrumbs(shown)
}
