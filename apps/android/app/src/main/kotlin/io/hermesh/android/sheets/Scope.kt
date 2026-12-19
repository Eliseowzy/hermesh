package io.hermesh.android.sheets

import androidx.compose.foundation.layout.Spacer
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import hermesh.local.v1.Local
import io.hermesh.android.LocalModel
import io.hermesh.android.main.daysLeft
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.BarTextButton
import io.hermesh.android.ui.CheckRow
import io.hermesh.android.ui.InlineLoader
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.MediumSheet
import io.hermesh.android.ui.NavRow
import io.hermesh.android.ui.NavStack
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PickerRow
import io.hermesh.android.ui.Segmented
import io.hermesh.android.ui.T
import io.hermesh.android.ui.ToggleRow
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.section
import io.hermesh.kit.L
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.listText
import kotlinx.coroutines.launch

// A personal agent's scope as the owner chooses it (SheetHost.swift, Grants): its projects, coding agents and lifetime.

/** The coding agents a grant can name; matches machine.AgentNames in hermeshd. */
val codingAgentIDs = listOf(
    "claude", "codex", "gemini", "antigravity", "cursor", "copilot", "opencode", "qwen", "goose", "omp", "auggie", "kimi", "kiro",
    "qoder", "qoder-cn", "deepseek", "codebuddy", "minimax", "grok",
)

/** The coding agents ready on some machine. */
fun readyAgents(machines: List<Local.Machine>): List<String> {
    val ready = machines.flatMap { m -> m.status.agentsList.filter { it.available && !it.disabled }.map { it.name } }.toSet()
    return codingAgentIDs.filter { it in ready }
}

/** A personal agent's scope as the owner chooses it: projects (or all), coding agents and lifetime. */
data class ScopeChoice(
    val allProjects: Boolean = false,
    /** "machineID/projectID". */
    val projects: Set<String> = emptySet(),
    /** Every coding agent, including ones installed later. */
    val allAgents: Boolean = true,
    val agents: Set<String> = emptySet(),
    val ttlDays: Int = 30,
) {
    val complete: Boolean get() = (allProjects || projects.isNotEmpty()) && (allAgents || agents.isNotEmpty())

    val agentsText: String
        get() = when {
            allAgents -> L("All coding agents")
            agents.isEmpty() -> L("None yet")
            else -> listText(codingAgentIDs.filter { it in agents }.map(::agentTitle))
        }

    val projectsText: String
        get() = when {
            allProjects -> L("All projects")
            projects.isEmpty() -> L("None yet")
            else -> listText(projects.sorted().map { it.substringAfterLast("/") })
        }

    val spec: Local.GrantSpec
        get() {
            val s = Local.GrantSpec.newBuilder()
                .addAllAgents(if (allAgents) listOf("*") else agents.sorted())
                .setTtlDays(ttlDays)
            if (!allProjects) {
                val pairs = projects.map { it.split("/", limit = 2) }
                s.addAllMachineIds(pairs.map { it[0] }.toSet().sorted())
                s.addAllProjectIds(pairs.map { it.getOrElse(1) { "" } }.toSet().sorted())
            }
            return s.build()
        }

    companion object {
        val ttlChoices = listOf(7, 30, 90)

        /** A grant's scope; "*" (or nothing) means all. */
        fun of(client: Local.Client, all: List<Local.Project>): ScopeChoice {
            val machines = client.spec.machineIdsList.filter { it != "*" }
            val ids = client.spec.projectIdsList.filter { it != "*" }
            val named = client.spec.agentsList.filter { it != "*" }
            return ScopeChoice(
                allProjects = machines.isEmpty() && ids.isEmpty(),
                projects = all.filter { (machines.isEmpty() || it.machineId in machines) && (ids.isEmpty() || it.projectId in ids) }
                    .map { "${it.machineId}/${it.projectId}" }.toSet(),
                allAgents = named.isEmpty(),
                agents = named.toSet(),
            )
        }
    }
}

/** The pages a scope's rows open. */
enum class ScopePage { PROJECTS, AGENTS }

/** The scope rows, as a section of a list: projects, coding agents and lifetime. */
fun androidx.compose.foundation.lazy.LazyListScope.scopeRows(scope: MutableState<ScopeChoice>, showsTTL: Boolean = true, open: (ScopePage) -> Unit) {
    section(
        "scope",
        footerContent = { if (!scope.value.complete) T(L("Choose at least one project, or All Projects, and one coding agent.")) },
    ) {
        val s = scope.value
        NavRow(L("Projects"), value = s.projectsText, id = "scope-projects") { open(ScopePage.PROJECTS) }
        NavRow(L("Coding agents"), value = s.agentsText, id = "scope-agents") { open(ScopePage.AGENTS) }
        if (showsTTL) {
            PickerRow(L("Valid for"), ScopeChoice.ttlChoices.map { it to L("%lld days", it) }, s.ttlDays) { scope.value = scope.value.copy(ttlDays = it) }
        }
    }
}

/** A scope's page, by which row opened it. */
@Composable
fun ScopePageView(page: ScopePage, scope: MutableState<ScopeChoice>, projects: List<Local.Project>) {
    when (page) {
        ScopePage.PROJECTS -> ProjectPicker(scope, projects)
        ScopePage.AGENTS -> AgentPicker(scope)
    }
}

@Composable
fun ProjectPicker(scope: MutableState<ScopeChoice>, projects: List<Local.Project>) {
    val model = LocalModel.current
    val s = scope.value
    Page(L("Projects")) {
        section("all") {
            ToggleRow(L("All projects (including ones added later)"), s.allProjects, { scope.value = scope.value.copy(allProjects = it) })
        }
        if (!s.allProjects) {
            for ((machine, ps) in projects.groupBy { it.machineId }.toSortedMap()) {
                section("m-$machine", header = model.machineName(machine)) {
                    for (p in ps) {
                        val key = "${p.machineId}/${p.projectId}"
                        CheckRow(p.projectId, key in s.projects, subtitle = p.path) {
                            val now = scope.value.projects
                            scope.value = scope.value.copy(projects = if (key in now) now - key else now + key)
                        }
                    }
                }
            }
            if (projects.isEmpty()) {
                section("none", card = false) {
                    T(L("No projects yet. Add one on a machine’s page."), style = Type.body, color = colors.secondaryLabel)
                }
            }
        }
    }
}

@Composable
fun AgentPicker(scope: MutableState<ScopeChoice>) {
    val model = LocalModel.current
    // Chosen when it opened: they stay listed, even when not ready, while the owner changes them.
    val kept = remember { scope.value.agents }
    var scanning by remember { mutableStateOf(true) }
    LaunchedEffect(Unit) {
        model.recheckUnlisted()
        scanning = false
    }
    val ready = readyAgents(model.machines)
    val listed = codingAgentIDs.filter { it in ready || it in kept }
    val s = scope.value
    Page(L("Coding Agents")) {
        section("all") {
            ToggleRow(L("All coding agents (including ones installed later)"), s.allAgents, { scope.value = scope.value.copy(allAgents = it) }, id = "all-agents")
        }
        if (!s.allAgents) {
            section("agents") {
                for (a in listed) {
                    CheckRow(agentTitle(a), a in s.agents, id = "scope-agent-$a", leading = { AgentLogo(a, 24.dp) }) {
                        val now = scope.value.agents
                        scope.value = scope.value.copy(agents = if (a in now) now - a else now + a)
                    }
                }
                if (listed.isEmpty()) {
                    ListRow {
                        if (scanning) {
                            InlineLoader(L("Scanning your machines…"))
                        } else {
                            T(L("No coding agent found on your machines."), style = Type.body, color = colors.secondaryLabel)
                        }
                        Spacer(Modifier.weight(1f))
                    }
                }
            }
        }
    }
}

/** Renews a grant: the same scope for longer, signed again. */
@Composable
fun RenewSheet(grantID: String) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var days by remember { mutableStateOf(30) }
    var busy by remember { mutableStateOf(false) }
    MediumSheet()
    val c = model.grant(grantID) ?: return
    Page(
        L("Renew “%@”", c.label),
        leading = { BarButton("xmark", L("Close"), "close") { model.sheet = null } },
        trailing = {
            BarTextButton(L("Renew"), "renew-confirm", enabled = !busy, prominent = true) {
                busy = true
                val spec = c.spec.toBuilder().setTtlDays(days).build()
                scope.launch {
                    if (model.update(c, spec, L("Renewed “%@” for %lld days", c.label, days))) model.sheet = null
                    busy = false
                }
            }
        },
    ) {
        section(
            "days",
            footer = L("Its projects and coding agents stay the same. Once you confirm with Face ID, “%@” works with the new expiry and the old grant stops working.", c.label),
            card = false,
        ) {
            Segmented(ScopeChoice.ttlChoices.map { it to L("%lld days", it) }, days) { days = it }
        }
    }
}

/** Changes what a grant may use. */
@Composable
fun ScopeSheet(grantID: String) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val choice = remember { mutableStateOf(ScopeChoice()) }
    var loadedWith by remember { mutableStateOf<Boolean?>(null) }
    var busy by remember { mutableStateOf(false) }
    var path by remember { mutableStateOf(listOf<ScopePage>()) }
    val c = model.grant(grantID) ?: return
    // Again once the projects came (the first Watch after a launch); not on coming back from a picker: it would undo the choice.
    val ready = if (model.isDemo) model.hasWorld else model.projects.isNotEmpty()
    LaunchedEffect(ready) {
        if (loadedWith == ready || (!ready && model.isDemo)) return@LaunchedEffect
        loadedWith = ready
        choice.value = ScopeChoice.of(c, model.projects)
    }
    NavStack(listOf<Any>(Unit) + path, pop = { path = path.dropLast(1) }) { page ->
        if (page is ScopePage) {
            ScopePageView(page, choice, model.projects)
            return@NavStack
        }
        Page(
            L("What “%@” Can Use", c.label),
            leading = { BarButton("xmark", L("Close"), "close") { model.sheet = null } },
            trailing = {
                BarTextButton(L("Save"), "scope-save", enabled = !busy && choice.value.complete, prominent = true) {
                    busy = true
                    val spec = choice.value.spec.toBuilder()
                        .setLabel(c.label)
                        .setTtlDays(if (model.isDemo) 0 else maxOf(1, c.daysLeft(java.time.Instant.now())))
                        .setTaskVisibility(c.spec.taskVisibility)
                        .setMaxConcurrentSessions(c.spec.maxConcurrentSessions)
                        .build()
                    scope.launch {
                        if (model.update(c, spec, L("“%@” works with the new settings", c.label))) model.sheet = null
                        busy = false
                    }
                }
            },
        ) {
            scopeRows(choice, showsTTL = false) { path = path + it }
            section("note", footer = L("Once you confirm with Face ID, “%@” works with the new settings and the old ones stop working at once.", c.label), card = false) {}
        }
    }
}
