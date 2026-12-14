package io.hermesh.android.session

import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import hermesh.identity.v1.Identity
import hermesh.identity.v1.Identity.RuntimeMode
import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass.DispatchIntent
import hermesh.session.v1.SessionOuterClass.InteractionMode
import hermesh.session.v1.SessionOuterClass.ListProvidersResponse
import hermesh.session.v1.SessionOuterClass.ModelSelection
import hermesh.session.v1.SessionOuterClass.ProviderInstance
import hermesh.session.v1.SessionOuterClass.SessionProjection
import hermesh.session.v1.SessionOuterClass.StartSessionRequest
import hermesh.session.v1.SessionOuterClass.StartSessionResponse
import hermesh.session.v1.SessionOuterClass.TurnItem
import hermesh.session.v1.SessionOuterClass.TurnItemKind
import hermesh.session.v1.SessionOuterClass.UpdateSessionRequest
import hermesh.session.v1.SessionOuterClass.WorkspaceStrategy
import io.hermesh.android.AppAPI
import io.hermesh.android.AppLocale
import io.hermesh.android.AppPrefs
import io.hermesh.android.GroupAbility
import io.hermesh.android.Root
import io.hermesh.android.Route
import io.hermesh.android.SessionChoices
import io.hermesh.android.can
import io.hermesh.android.defaultMembers
import io.hermesh.android.folders
import io.hermesh.android.groupBranches
import io.hermesh.android.her.HerAIConsentPrompt
import io.hermesh.android.isGroup
import io.hermesh.android.startSession
import io.hermesh.android.updateSession
import io.hermesh.her.HerMachine
import io.hermesh.her.herEnvironments
import io.hermesh.her.herKept
import io.hermesh.her.herPick
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import io.hermesh.sessions.AgentPresence
import io.hermesh.sessions.ComposerDraft
import io.hermesh.sessions.ComposerDraftStore
import io.hermesh.sessions.HER_AGENT
import io.hermesh.sessions.HER_SECTION
import io.hermesh.sessions.HerSwitchHint
import io.hermesh.sessions.ProviderUnusable
import io.hermesh.sessions.SCRATCH_PROJECT
import io.hermesh.sessions.agentPresenceOf
import io.hermesh.sessions.allReachableAgentsKnown
import io.hermesh.sessions.defaultSelection
import io.hermesh.sessions.hasAnyReadyAgent
import io.hermesh.sessions.isHerConversation
import io.hermesh.sessions.modelEntry
import io.hermesh.sessions.pickAgentMachine
import io.hermesh.sessions.preferredProvider
import io.hermesh.sessions.projectOnMachine
import io.hermesh.sessions.projectWorktree
import io.hermesh.sessions.providerUnusable
import io.hermesh.sessions.reasoningOf
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.Duration
import java.time.Instant
import java.util.UUID

// A port of the new session's half of SessionPage.swift: who it goes to (an agent or Her), where (machine, project,
// branch), and its start, from Send until the machine answers. Its view is NewSessionView.kt.

/** Where a new session works in a repository: its own worktree from a base branch, or the folder itself on a branch. */
data class SessionPlace(val worktree: Boolean = true, val base: String = "", val on: String = "", val fromRemote: Boolean = false) {
    fun chosen(b: SessionBranches): String =
        if (worktree) base.ifEmpty { b.default.ifEmpty { b.current } } else on.ifEmpty { b.current }

    fun workspace(b: SessionBranches?): WorkspaceStrategy = WorkspaceStrategy.newBuilder().apply {
        if (worktree) {
            mode = Identity.Workspace.WORKSPACE_WORKTREE
            baseRef = base.ifEmpty { b?.default ?: "" }
            fromRemote = this@SessionPlace.fromRemote
        } else {
            mode = Identity.Workspace.WORKSPACE_IN_PLACE
            if (on.isNotEmpty() && on != b?.current) branch = on
        }
    }.build()
}

/** Who a new session goes to (docs/her-conversations.md §3.1, §3.10): a coding agent, or Her. */
enum class NewSessionWho {
    Agent, Her;

    companion object {
        private const val KEY = "new-session-who"

        /** Who the last new session went to; the first time, Agent (D19). */
        fun remembered(persistent: Boolean): NewSessionWho =
            if (persistent && AppPrefs.string(KEY) == "her") Her else Agent

        fun hasRemembered(persistent: Boolean) = persistent && AppPrefs.string(KEY) != null

        fun remember(who: NewSessionWho, persistent: Boolean) {
            if (persistent) AppPrefs.set(KEY, if (who == Her) "her" else "agent")
        }
    }
}

/** The first-time "try Her" tip's state, kept on this phone (in the demo, only while it runs). */
object HerSwitchHintStore {
    private var demoState = HerSwitchHint.State()

    private fun load(persistent: Boolean) = if (persistent) HerSwitchHint.load(AppPrefs) else demoState

    private fun save(s: HerSwitchHint.State, persistent: Boolean) {
        if (persistent) HerSwitchHint.save(s, AppPrefs) else demoState = s
    }

    fun shouldShow(persistent: Boolean, hasHer: Boolean, isHerSelected: Boolean, agentKnown: Boolean, agentEmpty: Boolean, rememberedHer: Boolean) =
        HerSwitchHint.shouldShow(load(persistent), hasHer, isHerSelected, agentKnown, agentEmpty, rememberedHer)

    fun recordShown(persistent: Boolean) = load(persistent).let { HerSwitchHint.recordShown(it); save(it, persistent) }
    fun recordIgnoredSend(persistent: Boolean) = load(persistent).let { HerSwitchHint.recordIgnoredSend(it); save(it, persistent) }
    fun markSeen(persistent: Boolean) = load(persistent).let { HerSwitchHint.markSeen(it); save(it, persistent) }
}

/** A new conversation with Her: the model chosen on this page, else the last Her model chosen on this machine, else Her's default. */
fun herSelection(providers: List<ProviderInstance> = emptyList(), machineID: String = "", prev: ModelSelection? = null): ModelSelection {
    val her = providers.firstOrNull { it.instanceId == HER_AGENT && providerUnusable(it, emptyList()) == null }
    if (prev != null && prev.instanceId == HER_AGENT && prev.model.isNotEmpty() && her?.modelsList?.any { it.slug == prev.model } == true) return prev
    if (machineID.isNotEmpty()) {
        val last = SessionChoices.lastHerSelection(machineID)
        if (last != null && last.model.isNotEmpty() && her?.modelsList?.any { it.slug == last.model } == true) return last
    }
    if (her != null) return defaultSelection(her)
    return ModelSelection.newBuilder().setInstanceId(HER_AGENT).build()
}

fun isDefaultHerSelection(her: ProviderInstance, sel: ModelSelection): Boolean {
    val def = defaultSelection(her)
    return sel.model == def.model && (reasoningOf(listOf(her), sel)?.value ?: "") == (reasoningOf(listOf(her), def)?.value ?: "")
}

/**
 * An agent for a new session on the machine: an explicitly asked provider first, else as last time in this project or
 * on this machine, else the one already chosen, else Claude, Codex, Gemini, or the first that works.
 */
fun agentSelection(
    providers: List<ProviderInstance>,
    machineID: String,
    projectID: String = "",
    projectAgents: List<String> = emptyList(),
    prev: ModelSelection? = null,
    askedAgent: String? = null,
): ModelSelection? {
    val nonHer = providers.filter { it.instanceId != HER_AGENT }
    val usable = nonHer.filter { providerUnusable(it, projectAgents) == null }
    val projLast = if (projectID.isNotEmpty()) SessionChoices.selection(machineID, projectID) else null
    val machLast = SessionChoices.lastSelection(machineID)
    val candidates = listOfNotNull(projLast, machLast)
    if (!askedAgent.isNullOrEmpty() && askedAgent != HER_AGENT) {
        for (cand in candidates.filter { it.instanceId == askedAgent }) {
            val inst = usable.firstOrNull { it.instanceId == askedAgent }
            if (inst != null && inst.modelsList.any { it.slug == cand.model }) return cand
        }
        if (prev != null && prev.instanceId == askedAgent && prev.model.isNotEmpty()) {
            val inst = usable.firstOrNull { it.instanceId == askedAgent }
            if (inst != null && (inst.modelsCount == 0 || inst.modelsList.any { it.slug == prev.model })) return prev
        }
        usable.firstOrNull { it.instanceId == askedAgent }?.let { return defaultSelection(it) }
    }
    for (cand in candidates.filter { it.instanceId != HER_AGENT }) {
        val inst = usable.firstOrNull { it.instanceId == cand.instanceId }
        if (inst != null && inst.modelsList.any { it.slug == cand.model }) return cand
    }
    if (prev != null && prev.instanceId.isNotEmpty() && prev.instanceId != HER_AGENT) {
        val inst = usable.firstOrNull { it.instanceId == prev.instanceId }
        if (inst != null) return if (inst.modelsCount == 0 || inst.modelsList.any { it.slug == prev.model }) prev else defaultSelection(inst)
    }
    val allowedNonHer = nonHer.filter { providerUnusable(it, projectAgents) != ProviderUnusable.NotForProject }
    return preferredProvider(usable.ifEmpty { allowedNonHer })?.let { defaultSelection(it) }
}

/** What only a new session's page keeps: who it goes to, the "try Her" tip, and the role being swiped. */
@Stable
class NewSessionState {
    var userPickedWho by mutableStateOf(false)
    var userPickedHerMode by mutableStateOf(false)
    var pendingAgentID by mutableStateOf("")
    var herTipShownThisVisit by mutableStateOf(false)
    var herTipVisible by mutableStateOf(false)
    var savedAgentMachineID by mutableStateOf("")
    var savedAgentProjectID by mutableStateOf("")

    /** 0 is the agent, 1 is Her; between while swiping. */
    var roleProgress by mutableFloatStateOf(0f)
    var isDraggingRole by mutableStateOf(false)

    /** Whether a change of who it goes to animates (not on the page's first showing). */
    var rise by mutableStateOf(false)
    var worktreeTurns by mutableStateOf(0)
    var aiConsentPrompt by mutableStateOf<HerAIConsentPrompt?>(null)
    var herModeTask: Job? = null
}

// Who a new session goes to

val SessionPageState.herEnvs: List<HerMachine> get() = herEnvironments(model.machines)
val SessionPageState.herAt: HerMachine? get() = herPick(herEnvs, model.her.machine)
val SessionPageState.who: NewSessionWho get() = if (isNew && selection.instanceId == HER_AGENT && herAt != null) NewSessionWho.Her else NewSessionWho.Agent

/** Where an agent's session would start: this page's choice, or (while Her is chosen) the one kept for the agent. */
val SessionPageState.agentPreviewTarget: Pair<String, String>
    get() {
        if (who == NewSessionWho.Agent) return machineID to projectID
        val preferredMachine = fresh.savedAgentMachineID.ifEmpty { SessionChoices.lastMachine ?: "" }
        val mid = pickAgentMachine(model.machines, lastMachineId = preferredMachine)?.machineId ?: ""
        val list = projects(mid).first
        val saved = fresh.savedAgentProjectID
        val preferred = if (saved.isNotEmpty() && (saved == SCRATCH_PROJECT || list.any { it.projectId == saved })) saved else SessionChoices.mine(mid)?.projectID
        return mid to projectOnMachine(list, mid, "", preferred)
    }

val SessionPageState.agentPresence: AgentPresence
    get() {
        val (mid, _) = agentPreviewTarget
        val m = model.machines.firstOrNull { it.machineId == mid }
        return agentPresenceOf(
            providers,
            providersKnown = mid.isNotEmpty() && providersMachineID == mid,
            machineAgents = m?.status?.agentsList ?: emptyList(),
            activeProviderId = if (who == NewSessionWho.Agent) selection.instanceId else null,
        )
    }

val SessionPageState.bothEmpty: Boolean
    get() = isNew && herAt == null && agentPresence.let { it.known && it.ready.isEmpty() && it.signedOut.isEmpty() }

val SessionPageState.agentEmpty: Boolean
    get() = isNew && who == NewSessionWho.Agent && agentPresence.let { it.known && it.ready.isEmpty() }

private fun SessionPageState.knownProviders(mid: String): List<ProviderInstance> =
    if (mid == providersMachineID && providers.isNotEmpty()) providers else SessionChoices.lastProviders(mid)?.providersList ?: emptyList()

/** A new session's page opening: the machine, project and agent asked for, or as last time. */
fun SessionPageState.startNew() {
    val asked = askedTarget
    val f = fresh
    initialized = false
    projection = null
    f.rise = false
    f.userPickedWho = false
    f.pendingAgentID = if (asked.agentId.isNotEmpty() && asked.agentId != HER_AGENT) asked.agentId else ""
    f.herTipShownThisVisit = false
    f.herTipVisible = false
    val projectMid = if (asked.machineId.isEmpty() && asked.projectId.isNotEmpty() && asked.projectId != HER_SECTION) SessionChoices.projectMachine(asked.projectId) else null
    val validProjectMid = if (projectMid != null && model.machines.any { it.machineId == projectMid } &&
        (asked.projectId == SCRATCH_PROJECT || projects(projectMid).first.any { it.projectId == asked.projectId })
    ) projectMid else ""
    val mid = pickAgentMachine(
        model.machines,
        askedMachineId = asked.machineId.ifEmpty { validProjectMid },
        preferredMachineId = asked.preferredMachineId,
        askedAgentId = asked.agentId,
        lastMachineId = SessionChoices.lastMachine,
    )?.machineId ?: ""
    val list = projects(mid).first
    val pid = if (asked.projectId.isNotEmpty() && asked.projectId != HER_SECTION) asked.projectId
    else projectOnMachine(list, mid, "", SessionChoices.mine(mid)?.projectID, asked.fallbackProjectId, asked.agentId)
    val explicitHer = asked.projectId == HER_SECTION || asked.agentId == HER_AGENT
    val hasExplicitAgentTarget = asked.machineId.isNotEmpty() || asked.preferredMachineId.isNotEmpty() ||
        (asked.projectId.isNotEmpty() && asked.projectId != HER_SECTION) || (asked.agentId.isNotEmpty() && asked.agentId != HER_AGENT)
    val wantsHer = explicitHer || (!hasExplicitAgentTarget && NewSessionWho.remembered(!model.isDemo) == NewSessionWho.Her)
    val herPref = if (asked.preferredMachineId.isNotEmpty()) herEnvs.firstOrNull { it.machineId == asked.preferredMachineId } else null
    val her = if (wantsHer) herPref ?: herAt else null
    val targetMid = her?.machineId ?: mid
    machineID = targetMid
    val known = knownProviders(targetMid)
    if (her != null) {
        if (explicitHer) NewSessionWho.remember(NewSessionWho.Her, !model.isDemo)
        f.userPickedHerMode = false
        projectID = SCRATCH_PROJECT
        place = SessionPlace(worktree = false)
        mode = herInitialMode(her.machineId, known)
        selection = herSelection(known, her.machineId)
    } else {
        if (hasExplicitAgentTarget && !model.isDemo) {
            NewSessionWho.remember(NewSessionWho.Agent, true)
            SessionChoices.rememberTarget(targetMid, pid)
        }
        applyProject(targetMid, pid, known, f.pendingAgentID)
    }
    f.isDraggingRole = false
    f.savedAgentMachineID = ""
    f.savedAgentProjectID = ""
    f.roleProgress = if (her != null) 1f else 0f
    SessionChoices.keepProjects(model.projects, model.machines)
    autoSelectHerIfNeeded()
    initialized = true
}

/** The providers a new session's machine answered with: Her's or the agent's model as chosen before. */
fun SessionPageState.newProvidersLoaded(res: ListProvidersResponse, mid: String, pid: String) {
    val pr = findProject(mid, pid)
    if (selection.instanceId == HER_AGENT && herAt != null) {
        if (!fresh.userPickedHerMode && model.her.peekPermissionMode(mid) == null) herProviderPermissionMode(res.providersList)?.let { mode = it }
        selection = herSelection(res.providersList, mid, selection)
    } else {
        selection = agentSelection(res.providersList, mid, pid, pr?.agentsList ?: emptyList(), selection, fresh.pendingAgentID) ?: ModelSelection.getDefaultInstance()
    }
    autoSelectHerIfNeeded()
}

fun SessionPageState.applyProject(mid: String, pid: String, knownProviders: List<ProviderInstance>, askedAgent: String = "") {
    projectID = pid
    val pr = findProject(mid, pid)
    val br = SessionChoices.branch(mid, pid)
    place = SessionPlace(
        worktree = projectWorktree(pr, SessionChoices.worktree(mid, pid)),
        base = br.base ?: "",
        on = SessionChoices.pendingCheckoutBranch(mid, pid),
        fromRemote = br.fromRemote ?: false,
    )
    mode = SessionChoices.mode(mid, pid) ?: RuntimeMode.RUNTIME_MODE_AUTO
    selection = agentSelection(knownProviders, mid, pid, pr?.agentsList ?: emptyList(), askedAgent = askedAgent)
        ?: ModelSelection.newBuilder().setInstanceId(askedAgent).build()
}

fun SessionPageState.pickMachine(id: String) {
    fresh.userPickedWho = true
    fresh.pendingAgentID = ""
    val pid = projectOnMachine(projects(id).first, id, projectID, SessionChoices.mine(id)?.projectID)
    if (!model.isDemo) {
        NewSessionWho.remember(NewSessionWho.Agent, true)
        SessionChoices.rememberTarget(id, pid)
    }
    machineID = id
    applyProject(id, pid, knownProviders(id))
}

fun SessionPageState.selectProject(id: String) {
    fresh.userPickedWho = true
    fresh.pendingAgentID = ""
    if (!model.isDemo) {
        NewSessionWho.remember(NewSessionWho.Agent, true)
        SessionChoices.rememberTarget(machineID, id)
    }
    applyProject(machineID, id, knownProviders(machineID))
}

/** Her's environment for a new conversation with her changed. */
fun SessionPageState.pickHerMachine(next: String) {
    fresh.userPickedWho = true
    model.her.machine = next
    if (next == machineID) return
    fresh.userPickedHerMode = false
    machineID = next
    val known = SessionChoices.lastProviders(next)?.providersList ?: emptyList()
    mode = herInitialMode(next, known)
    selection = herSelection(known, next)
}

fun SessionPageState.setWorktree(next: Boolean) {
    if (place.worktree == next) return
    fresh.worktreeTurns += 1
    place = place.copy(worktree = next)
    if (!model.isDemo) SessionChoices.rememberWorktree(machineID, projectID, next)
}

fun SessionPageState.applyPlace(next: SessionPlace) {
    if (!model.isDemo) {
        if (next.worktree != place.worktree) SessionChoices.rememberWorktree(machineID, projectID, next.worktree)
        if (next.base != place.base || next.fromRemote != place.fromRemote) SessionChoices.rememberBranch(machineID, projectID, next.base, next.fromRemote)
        if (next.on != place.on) SessionChoices.setPendingCheckoutBranch(machineID, projectID, next.on)
    }
    place = next
}

/** The project group a new session is in, if it is in one. */
val SessionPageState.groupProject: hermesh.local.v1.Local.Project?
    get() = if (isNew) projects(machineID).first.firstOrNull { it.projectId == projectID && it.isGroup } else null
val SessionPageState.groupCanPick: Boolean get() = groupProject != null && machine?.can(GroupAbility.Subset) == true
val SessionPageState.groupCanInPlace: Boolean get() = groupProject?.path?.isNotEmpty() == true && machine?.can(GroupAbility.InPlace) == true
val SessionPageState.groupInPlace: Boolean get() = groupCanInPlace && !place.worktree
val SessionPageState.groupTaken: List<String> get() = if (groupCanPick) groupRepos else groupProject?.defaultMembers ?: emptyList()

/** What a group's choices depend on: the group and which members new sessions take. */
val SessionPageState.groupKey: String
    get() {
        val g = groupProject ?: return ""
        return "$machineID/${g.projectId}/" + g.membersList.joinToString(",") { it.projectId + if (it.offByDefault) "-" else "" }
    }

/** The branches the group's repositories in this session have, for the one it starts from. */
suspend fun SessionPageState.loadGroupBranches() {
    groupBranchList = null
    val g = groupProject ?: return
    val api = model.api ?: return
    if (!online) return
    val mid = machineID
    val list = projects(mid).first
    val got = groupTaken.map { id ->
        val path = list.firstOrNull { it.projectId == id }?.path
        val r = path?.let {
            try {
                api.folders(mid, it)
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                null
            }
        }
        id to if (r != null && r.repo) (listOf(r.branch, r.defaultBranch) + r.branchesList).filter { it.isNotEmpty() } else emptyList()
    }
    if (groupProject?.projectId == g.projectId && machineID == mid) groupBranchList = groupBranches(got)
}

/** The project's branches, for where a new session works; a remembered branch that is gone is forgotten. */
suspend fun SessionPageState.loadBranches() {
    branches = null
    val targetMachine = machineID
    val targetProject = projectID
    if (!isNew || !online) return
    val path = projects(targetMachine).first.firstOrNull { it.projectId == targetProject && it.repo }?.path ?: return
    val res = try {
        model.api?.folders(targetMachine, path) ?: return
    } catch (e: CancellationException) {
        throw e
    } catch (_: Exception) {
        return
    }
    if (!res.repo || targetMachine != machineID || targetProject != projectID) return
    val known = (listOf(res.branch, res.defaultBranch) + res.branchesList).filter { it.isNotEmpty() }.toSet()
    branches = SessionBranches(res.branch, res.defaultBranch, res.branchesList, res.worktreeBranchesList)
    if (place.base.isNotEmpty() && place.base !in known) {
        place = place.copy(base = "")
        if (!model.isDemo) SessionChoices.clearBranchBase(targetMachine, targetProject)
    }
    if (place.on.isNotEmpty() && (place.on !in known || (place.on in res.worktreeBranchesList && place.on != res.branch))) {
        place = place.copy(on = "")
        SessionChoices.setPendingCheckoutBranch(targetMachine, targetProject, "")
    }
}

fun SessionPageState.chooseWho(next: NewSessionWho) {
    val her = herAt
    if (!isNew || next == who || (next == NewSessionWho.Her && her == null)) return
    val f = fresh
    f.userPickedWho = true
    f.pendingAgentID = ""
    NewSessionWho.remember(next, !model.isDemo)
    f.rise = true
    if (next == NewSessionWho.Her && her != null) {
        HerSwitchHintStore.markSeen(!model.isDemo)
        f.herTipVisible = false
        f.savedAgentMachineID = machineID
        f.savedAgentProjectID = projectID
        f.userPickedHerMode = false
        val known = if (her.machineId == effectiveMachineID) providers else SessionChoices.lastProviders(her.machineId)?.providersList ?: emptyList()
        machineID = her.machineId
        projectID = SCRATCH_PROJECT
        place = SessionPlace(worktree = false)
        mode = herInitialMode(her.machineId, known)
        selection = herSelection(known, her.machineId)
        return
    }
    val (mid, pid) = agentPreviewTarget
    machineID = mid
    val known = if (mid == effectiveMachineID && providers.isNotEmpty()) providers else SessionChoices.lastProviders(mid)?.providersList ?: emptyList()
    applyProject(mid, pid, known)
}

/** If no machine has a ready coding agent and Her is available, Her is chosen, without overwriting NewSessionWho. */
fun SessionPageState.autoSelectHerIfNeeded() {
    val asked = askedTarget
    val explicitAgentIntent = (asked.projectId.isNotEmpty() && asked.projectId != HER_SECTION) || (asked.agentId.isNotEmpty() && asked.agentId != HER_AGENT)
    val her = herAt
    if (!isNew || starting != null || explicitAgentIntent || fresh.userPickedWho || NewSessionWho.hasRemembered(!model.isDemo) ||
        SessionChoices.lastMachine != null || who != NewSessionWho.Agent || her == null
    ) return
    val presence = agentPresence
    if (asked.machineId.isNotEmpty()) {
        if (her.machineId != asked.machineId || effectiveMachineID != asked.machineId || !presence.known || presence.ready.isNotEmpty() || presence.signedOut.isNotEmpty()) return
    } else {
        if (!allReachableAgentsKnown(model.machines, effectiveMachineID, presence) || hasAnyReadyAgent(model.machines, effectiveMachineID, presence)) return
    }
    val f = fresh
    f.savedAgentMachineID = machineID
    f.savedAgentProjectID = projectID
    f.userPickedHerMode = false
    val known = if (her.machineId == effectiveMachineID) providers else SessionChoices.lastProviders(her.machineId)?.providersList ?: emptyList()
    machineID = her.machineId
    projectID = SCRATCH_PROJECT
    mode = herInitialMode(her.machineId, known)
    selection = herSelection(known, her.machineId)
    f.roleProgress = 1f
}

/** Whether the "try Her" tip shows: once, a moment after the page settles on an agent while Her is there. */
suspend fun SessionPageState.evaluateHerTip() {
    val f = fresh
    fun eligible() = isNew && initialized && starting == null && !bothEmpty && herAt != null && who == NewSessionWho.Agent && !agentEmpty
    if (!eligible()) {
        f.herTipVisible = false
        return
    }
    if (!agentPresence.known || f.herTipShownThisVisit) return
    val persistent = !model.isDemo
    if (!HerSwitchHintStore.shouldShow(persistent, true, false, agentPresence.known, agentEmpty, NewSessionWho.remembered(persistent) == NewSessionWho.Her)) return
    delay(220)
    if (!eligible() || f.herTipShownThisVisit) return
    f.herTipShownThisVisit = true
    HerSwitchHintStore.recordShown(persistent)
    f.herTipVisible = true
}

fun SessionPageState.dismissHerTip() {
    HerSwitchHintStore.markSeen(!model.isDemo)
    fresh.herTipVisible = false
}

// Her's permission mode, as the runtime's

private fun runtimeModeFromHerPermission(raw: String?): RuntimeMode? = when (raw) {
    "manual" -> RuntimeMode.RUNTIME_MODE_SUPERVISED
    "accept-edits" -> RuntimeMode.RUNTIME_MODE_AUTO_EDITS
    "auto" -> RuntimeMode.RUNTIME_MODE_AUTO
    "bypass-permissions" -> RuntimeMode.RUNTIME_MODE_FULL_ACCESS
    else -> null
}

private fun herPermissionFromRuntimeMode(m: RuntimeMode): String? = when (m) {
    RuntimeMode.RUNTIME_MODE_SUPERVISED -> "manual"
    RuntimeMode.RUNTIME_MODE_AUTO_EDITS -> "accept-edits"
    RuntimeMode.RUNTIME_MODE_AUTO -> "auto"
    RuntimeMode.RUNTIME_MODE_FULL_ACCESS -> "bypass-permissions"
    else -> null
}

private fun herProviderPermissionMode(providers: List<ProviderInstance>): RuntimeMode? {
    val her = providers.firstOrNull { it.instanceId == HER_AGENT } ?: return null
    val opt = her.workspaceOptionsList.firstOrNull { it.id == "permission_mode" } ?: return null
    if (!opt.currentValue.hasStringValue()) return null
    return runtimeModeFromHerPermission(opt.currentValue.stringValue)
}

private fun SessionPageState.herInitialMode(mid: String, providers: List<ProviderInstance>): RuntimeMode =
    runtimeModeFromHerPermission(model.her.peekPermissionMode(mid)) ?: herProviderPermissionMode(providers) ?: RuntimeMode.RUNTIME_MODE_AUTO

/** A new conversation with Her takes the mode her conversation on that machine keeps, until the owner picks one. */
suspend fun SessionPageState.syncHerModeIfNeeded() {
    if (!isNew || who != NewSessionWho.Her) return
    val mid = effectiveMachineID
    if (mid.isEmpty()) return
    runtimeModeFromHerPermission(model.her.peekPermissionMode(mid))?.let { if (!fresh.userPickedHerMode) mode = it; return }
    herProviderPermissionMode(providers)?.let { if (!fresh.userPickedHerMode) mode = it; return }
    val api = model.api ?: return
    val req = Local.GetHerConversationRequest.newBuilder().setMachineId(mid).build()
    val res = try {
        api.call("GetHerConversation", req, Local.GetHerConversationResponse.parser())
    } catch (e: CancellationException) {
        throw e
    } catch (_: Exception) {
        return
    }
    if (!isNew || who != NewSessionWho.Her || effectiveMachineID != mid || fresh.userPickedHerMode) return
    runtimeModeFromHerPermission(herKept(res)?.session?.permissionMode)?.let { mode = it }
}

/** The mode chosen in the composer: kept for the next session here, or (a session under way) set on it. */
fun SessionPageState.setMode(m: RuntimeMode) {
    mode = m
    if (isNew) {
        if (who == NewSessionWho.Her) {
            fresh.userPickedHerMode = true
            val mid = effectiveMachineID
            val perm = herPermissionFromRuntimeMode(m) ?: return
            if (mid.isEmpty()) return
            model.her.notePermissionMode(mid, perm)
            val api = model.api ?: return
            if (model.isDemo) return
            val botID = model.her.peekBotID(mid) ?: ""
            val prev = fresh.herModeTask
            fresh.herModeTask = scope.launch {
                prev?.join()
                val req = Local.SetHerAssistantModeRequest.newBuilder().setMachineId(mid).setBotId(botID).setPermissionMode(perm).build()
                try {
                    api.call("SetHerAssistantMode", req, Local.SetHerAssistantModeResponse.parser(), 30)
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    model.report(e)
                }
            }
            return
        }
        if (effectiveMachineID.isNotEmpty() && !model.isDemo) SessionChoices.rememberMode(effectiveMachineID, effectiveProjectID, m)
        return
    }
    if (currentSession?.isHerConversation == true) {
        herPermissionFromRuntimeMode(m)?.let { model.her.notePermissionMode(effectiveMachineID, it) }
    } else if (effectiveMachineID.isNotEmpty() && !model.isDemo) {
        SessionChoices.rememberMode(effectiveMachineID, effectiveProjectID, m, updateTarget = false)
    }
    update { runtimeMode = m }
}

/** Sets the mode now and says whether it took (a plan's "Approve and switch"). */
suspend fun SessionPageState.setModeNow(m: RuntimeMode): Boolean {
    if (isNew) {
        setMode(m)
        return true
    }
    val r = UpdateSessionRequest.newBuilder().setCommandId(UUID.randomUUID().toString()).setSessionId(sessionID).setRuntimeMode(m).build()
    return try {
        val res = model.api?.updateSession(r) ?: return false
        mode = m
        projection?.let { projection = it.toBuilder().setSession(res.session).build() }
        if (effectiveMachineID.isNotEmpty() && !model.isDemo) {
            if (res.session.isHerConversation) herPermissionFromRuntimeMode(m)?.let { model.her.notePermissionMode(effectiveMachineID, it) }
            else SessionChoices.rememberMode(effectiveMachineID, effectiveProjectID, m, updateTarget = false)
        }
        true
    } catch (e: CancellationException) {
        throw e
    } catch (e: Exception) {
        model.report(e)
        false
    }
}

// A session starting

/** Send on a new session's page: the start request goes out, and the page shows it until the machine answers. */
fun SessionPageState.sendNew(text: String, explicitIntent: DispatchIntent?) {
    val api = model.api ?: return
    if (who == NewSessionWho.Her && !model.isDemo && !model.her.aiConsentAccepted) {
        if (fresh.aiConsentPrompt != null) return
        val entry = modelEntry(providers, selection)
        val slug = entry?.slug ?: selection.model
        val providerLabel = slug.split("/", limit = 2).firstOrNull()?.takeIf { slug.isNotEmpty() }
        val modelLabel = entry?.name ?: slug.ifEmpty { null }
        fresh.aiConsentPrompt = HerAIConsentPrompt(providerLabel, modelLabel) {
            model.her.aiConsentAccepted = true
            send(explicitIntent)
        }
        return
    }
    val files = attached
    val r = StartSessionRequest.newBuilder()
        .setCommandId(UUID.randomUUID().toString())
        .setMachineId(machineID)
        .setProjectId(projectID)
        .setInitialPrompt(text)
        .setLocale(AppLocale.current)
        .addAllAttachments(files.map { it.ref })
        .setRuntimeMode(clamped)
        .setInteractionMode(if (plan) InteractionMode.INTERACTION_MODE_PLAN else InteractionMode.INTERACTION_MODE_CODE)
        .setWorkspace(
            when {
                projectID == SCRATCH_PROJECT -> WorkspaceStrategy.newBuilder().setMode(Identity.Workspace.WORKSPACE_IN_PLACE).build()
                groupProject != null ->
                    if (groupInPlace) {
                        WorkspaceStrategy.newBuilder().setMode(Identity.Workspace.WORKSPACE_IN_PLACE).build()
                    } else {
                        WorkspaceStrategy.newBuilder().setMode(Identity.Workspace.WORKSPACE_WORKTREE).setBaseRef(place.base).setFromRemote(place.fromRemote).build()
                    }
                else -> place.workspace(branches)
            },
        )
    if (groupCanPick) r.addAllMemberProjectIds(groupRepos)
    if (selection.instanceId.isNotEmpty()) r.setModelSelection(selection)
    val st = Starting(r.build(), files)
    model.drafts.clear(ComposerDraftStore.NEW_SESSION_KEY)
    loadedDraftKey = "starting:${st.request.commandId}"
    draft = ""
    attached = emptyList()
    starting = st
    scope.launch { begin(st, api) }
}

private suspend fun SessionPageState.begin(st: Starting, api: AppAPI) {
    sending = true
    val began = Instant.now()
    try {
        if (st.request.modelSelection.instanceId == HER_AGENT) fresh.herModeTask?.join()
        val res = api.startSession(st.request)
        // An agent's choices are kept for the next session; Her's stay hers (NewSessionWho).
        if (st.request.modelSelection.instanceId == HER_AGENT) {
            NewSessionWho.remember(NewSessionWho.Her, !model.isDemo)
            HerSwitchHintStore.markSeen(!model.isDemo)
        } else {
            if (fresh.herTipShownThisVisit) HerSwitchHintStore.recordIgnoredSend(!model.isDemo)
            val pr = findProject(st.request.machineId, st.request.projectId)
            val canWt = pr?.repo == true || pr?.workspace == Identity.Workspace.WORKSPACE_WORKTREE
            val isWt = st.request.workspace.mode == Identity.Workspace.WORKSPACE_WORKTREE
            SessionChoices.clearPendingCheckoutBranch(st.request.machineId, st.request.projectId)
            if (!model.isDemo) {
                NewSessionWho.remember(NewSessionWho.Agent, true)
                SessionChoices.remember(
                    st.request.machineId, st.request.projectId, selection, clamped,
                    worktree = if (canWt) isWt else null,
                    base = if (canWt && isWt) place.base else null,
                    fromRemote = if (canWt && isWt) place.fromRemote else null,
                )
            }
        }
        // "Sending…", once shown (at 400 ms), stays half a second.
        val took = Duration.between(began, Instant.now()).toMillis()
        if (took in 401..899) delay(900 - took)
        val id = res.session.sessionId
        model.drafts.move("starting:${st.request.commandId}", ComposerDraftStore.key(id))
        model.noteStarted(res.session)
        if (!res.session.isHerConversation) {
            model.conversations.keep(id, startedProjection(res, st))
            model.seededSessions.add(id)
        }
        starting = null
        model.open(Root.Session(id))
    } catch (e: CancellationException) {
        throw e
    } catch (e: Exception) {
        if (starting?.request?.commandId != st.request.commandId) return
        starting = starting?.copy(refused = (e as? APIError)?.message ?: e.localizedMessage ?: e.toString())
    } finally {
        sending = false
    }
}

fun SessionPageState.retryStart() {
    val st = starting ?: return
    val api = model.api ?: return
    val next = st.copy(refused = null)
    starting = next
    scope.launch { begin(next, api) }
}

fun SessionPageState.editStart() {
    val st = starting ?: return
    val cmdKey = "starting:${st.request.commandId}"
    model.drafts.restore(ComposerDraft(st.request.initialPrompt, st.files.map { it.ref }), ComposerDraftStore.NEW_SESSION_KEY)
    model.drafts.move(cmdKey, ComposerDraftStore.NEW_SESSION_KEY)
    starting = null
    loadedDraftKey = null
    loadDraftIfNeeded(ComposerDraftStore.NEW_SESSION_KEY)
}

/** What the session's page shows until it reads the session: the session, its first run, and the message in it. */
private fun startedProjection(res: StartSessionResponse, st: Starting): SessionProjection {
    val session = res.session.toBuilder().setProgress(res.session.progress.toBuilder().setLastEventSeq(0)).build()
    val p = SessionProjection.newBuilder().setSession(session)
    if (res.hasInitialRun()) p.addRuns(res.initialRun)
    p.addItems(
        TurnItem.newBuilder()
            .setItemId("starting")
            .setSessionId(res.session.sessionId)
            .setRunId(res.initialRun.runId)
            .setSeq(1)
            .setKind(TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE)
            .setStatus("completed")
            .setText(st.request.initialPrompt)
            .addAllAttachments(st.request.attachmentsList)
            .setCreatedAt(com.google.protobuf.Timestamp.newBuilder().setSeconds(st.at.epochSecond).setNanos(st.at.nano)),
    )
    return p.build()
}

/** Where a new session's setup is: the machine's providers, or its machines when none is chosen. */
fun SessionPageState.openAgentSetup() {
    focused = false
    val mid = effectiveMachineID
    if (mid.isNotEmpty()) model.path = model.path + Route.Providers(mid) else model.open(Root.Machines)
}

fun SessionPageState.openAgentLogin(agentID: String) {
    focused = false
    val mid = effectiveMachineID
    if (mid.isNotEmpty()) model.path = model.path + Route.MachineAgent(mid, agentID) else model.open(Root.Machines)
}

fun SessionPageState.openHerSetup() {
    focused = false
    model.open(Root.Her)
}

/** The first line of a message, as a starting session's title. */
fun firstLine(text: String): String =
    text.split("\n").map { it.trim() }.firstOrNull { it.isNotEmpty() } ?: L("New Session")

/**
 * A model chosen in the model sheet: a failed turn continued with it, or the composer's selection, with who a new
 * session talks to and the choice kept for the next one.
 */
fun SessionPageState.pickModel(next: ModelSelection) {
    if (pickingContinuation) {
        continueFailedTurn(next)
        return
    }
    val f = fresh
    val persistent = !model.isDemo
    if (isNew) f.pendingAgentID = if (next.instanceId != HER_AGENT) next.instanceId else ""
    val wasHer = selection.instanceId == HER_AGENT
    selection = next
    val mid = effectiveMachineID
    if (isNew && next.instanceId == HER_AGENT) {
        f.userPickedWho = true
        NewSessionWho.remember(NewSessionWho.Her, persistent)
        HerSwitchHintStore.markSeen(persistent)
        f.herTipVisible = false
        if (!wasHer) {
            f.userPickedHerMode = false
            mode = herInitialMode(mid, providers)
        }
        if (mid.isNotEmpty() && persistent) {
            val her = providers.firstOrNull { it.instanceId == HER_AGENT }
            if (her != null && isDefaultHerSelection(her, next)) SessionChoices.forgetHer(mid) else SessionChoices.rememberHer(mid, next)
        }
    } else if (isNew && next.instanceId.isNotEmpty()) {
        f.userPickedWho = true
        NewSessionWho.remember(NewSessionWho.Agent, persistent)
        if (wasHer) mode = SessionChoices.mode(mid, effectiveProjectID) ?: RuntimeMode.RUNTIME_MODE_AUTO
        if (mid.isNotEmpty() && persistent) SessionChoices.rememberSelection(mid, effectiveProjectID, next)
    }
    if (!isNew) update { modelSelection = next }
}
