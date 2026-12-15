package io.hermesh.android.sheets

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.toggleableState
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import hermesh.identity.v1.Identity
import hermesh.local.v1.Local
import io.hermesh.android.AddedProject
import io.hermesh.android.GroupAbility
import io.hermesh.android.LocalModel
import io.hermesh.android.can
import io.hermesh.android.isGroup
import io.hermesh.android.memberProjectID
import io.hermesh.android.namesInAnyScript
import io.hermesh.android.projectIDFromFolder
import io.hermesh.android.repos
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.ConfirmAnchor
import io.hermesh.android.ui.DoneButton
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.LabeledRow
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.SwipeAction
import io.hermesh.android.ui.SwipeRow
import io.hermesh.android.ui.Switch
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.confirmAnchor
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.section
import io.hermesh.kit.L
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.text.Normalizer

// A port of ProjectGroupSheets.swift.

private data class Candidate(val path: String, val projectId: String, val existing: Boolean, val branch: String, val on: Boolean)

/**
 * A new project group (docs/project-groups.md §3.2): the repositories in a root folder, all chosen, each added as a
 * project when it isn't one; or, without a root folder, two or more of the machine's Git projects. forSession: opened
 * from a new session, which takes the group once it is made.
 */
@Composable
fun AddGroupSheet(machineID: String, root: String, forSession: Boolean, keeping: String = "") {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var name by remember { mutableStateOf("") }
    var candidates by remember { mutableStateOf<List<Candidate>?>(null) }
    var failed by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }

    val machine = model.machines.firstOrNull { it.machineId == machineID }
    val mine = model.projects.filter { it.machineId == machineID }
    val picked = candidates?.filter { it.on } ?: emptyList()
    val nameTaken = name != keeping && mine.any { it.projectId == name }
    val canAdd = picked.size >= 2 && name.isNotEmpty() && !nameTaken && machine?.online == true && !busy

    LaunchedEffect(Unit) {
        val taken = mine.map { it.projectId }.toSet()
        val anyScript = machine?.namesInAnyScript == true
        if (root.isEmpty()) {
            candidates = mine.filter { it.repo && !it.isGroup }.sortedBy { it.projectId }
                .map { Candidate(it.path, it.projectId, true, if (it.defaultBaseRef == "HEAD") "" else it.defaultBaseRef, false) }
            return@LaunchedEffect
        }
        if (name.isEmpty()) name = keeping.ifEmpty { projectIDFromFolder(folderName(root), taken, anyScript) }
        runCatching { model.api?.repos(machineID, root) ?: emptyList() }.onSuccess { repos ->
            val names = (taken + name).toMutableSet()
            candidates = repos.sortedBy { it.path }.map { r ->
                val p = mine.firstOrNull { it.path == r.path && !it.isGroup }
                if (p != null) {
                    Candidate(r.path, p.projectId, true, r.branch, true)
                } else {
                    val id = memberProjectID(root, r.path, names, anyScript)
                    names += id
                    Candidate(r.path, id, false, r.branch, true)
                }
            }
        }.onFailure {
            if (it is CancellationException) throw it
            failed = it.message
        }
    }

    fun add() {
        val members = picked
        val groupName = Normalizer.normalize(name, Normalizer.Form.NFC)
        busy = true
        scope.launch {
            runCatching {
                for (c in members.filter { !it.existing }) {
                    model.addProject(
                        Local.AddProjectRequest.newBuilder().setMachineId(machineID).setProjectId(c.projectId).setPath(c.path)
                            .setWorkspace(Identity.Workspace.WORKSPACE_WORKTREE).build(),
                    )
                }
                val g = Identity.SetProjectGroup.newBuilder().setProjectId(groupName).setRootPath(root)
                    .addAllMembers(members.map { Identity.ProjectGroupMember.newBuilder().setProjectId(it.projectId).build() }).build()
                model.setProjectGroup(machineID, g)
            }.onSuccess {
                model.show(L("Added project group “%@”", groupName))
                if (forSession) model.addedProject = AddedProject(machineID, groupName, true)
                model.sheet = null
            }.onFailure {
                busy = false
                if (it is CancellationException) throw it
                model.report(it)
            }
            busy = false
        }
    }

    Page(
        L("New Project Group"),
        subtitle = model.machineName(machineID),
        leading = { BarButton("xmark", L("Close"), "close") { model.sheet = null } },
        trailing = { if (busy) ActivityIndicator() else DoneButton("add-group-confirm", enabled = canAdd) { add() } },
    ) {
        section("name", footer = if (nameTaken) L("“%@” is already a project here.", name) else null) {
            ListRow { Field(name, { name = it }, L("Name"), Modifier.weight(1f), id = "add-group-name", corrections = false, enabled = keeping.isEmpty()) }
            if (root.isNotEmpty()) {
                LabeledRow(L("Root Folder")) { T(root, style = Type.subheadline.monospaced, maxLines = 2, overflow = TextOverflow.StartEllipsis) }
            }
        }
        section(
            "repos",
            header = L("Repositories"),
            headerTrailing = candidates?.takeIf { it.isNotEmpty() }?.let { c -> { T(L("%lld of %lld", picked.size.toLong(), c.size.toLong()), style = Type.subheadline, color = colors.secondaryLabel) } },
            footerContent = {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    T(L("A session works in the chosen repositories together, each in its own worktree. Choose at least two."))
                    if (picked.any { !it.existing }) T(L("Repositories marked New project are added as worktree projects too."))
                }
            },
        ) {
            val list = candidates
            when {
                list != null -> {
                    list.forEachIndexed { i, c ->
                        ListRow(
                            Modifier.semantics { selected = c.on },
                            id = "add-group-repo-${c.projectId}",
                            onClick = { candidates = list.toMutableList().also { it[i] = c.copy(on = !c.on) } },
                        ) {
                            Sym(if (c.on) "checkmark.circle.fill" else "circle", 22.dp, color = if (c.on) colors.accent else colors.tertiaryLabel)
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                                    T(c.projectId)
                                    if (!c.existing) {
                                        T(
                                            L("New project"), Modifier.background(colors.secondaryFill.copy(alpha = 0.16f), CircleShape).padding(horizontal = 6.dp, vertical = 1.dp),
                                            style = Type.caption2.copy(fontWeight = androidx.compose.ui.text.font.FontWeight.Medium), color = colors.secondaryLabel,
                                        )
                                    }
                                }
                                T(
                                    listOf(c.path, c.branch).filter { it.isNotEmpty() }.joinToString(" · "),
                                    style = Type.caption.monospaced, color = colors.secondaryLabel, maxLines = 1, overflow = TextOverflow.MiddleEllipsis,
                                )
                            }
                        }
                    }
                    if (list.isEmpty()) {
                        ListRow { T(if (root.isEmpty()) L("This environment has no Git projects yet") else L("No repositories in this folder"), color = colors.secondaryLabel) }
                    }
                }
                failed != null -> ListRow { T(L("Couldn’t list its repositories: %@", failed), color = colors.secondaryLabel) }
                else -> ListRow {
                    Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                        ActivityIndicator()
                        T(L("Looking for repositories…"), color = colors.secondaryLabel)
                    }
                }
            }
        }
        listEnd()
    }
}

/**
 * A project group's page (docs/project-groups.md §3.6): its root folder, description, members and which of them new
 * sessions take, another repository added, and the group removed. Each change is saved as it is made.
 */
@Composable
fun ProjectGroupView(group: Local.Project) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var description by remember(group.projectId) { mutableStateOf(group.description) }
    var removing by remember { mutableStateOf(false) }
    val anchor = remember { ConfirmAnchor() }
    val machine = model.machines.firstOrNull { it.machineId == group.machineId }
    val online = machine?.online == true
    val canPick = machine?.can(GroupAbility.Subset) == true
    val mine = model.projects.filter { it.machineId == group.machineId }
    val inRoot = if (group.path.endsWith("/")) group.path else group.path + "/"
    // The machine's Git projects not in it, those in its root folder only when it has one.
    val addable = mine.filter { p ->
        p.repo && !p.isGroup && group.membersList.none { it.projectId == p.projectId } && (group.path.isEmpty() || p.path.startsWith(inRoot))
    }.sortedBy { it.projectId }
    val onCount = group.membersList.count { !it.offByDefault }

    fun save(members: List<Identity.ProjectGroupMember>? = null, desc: String? = null) {
        val g = Identity.SetProjectGroup.newBuilder().setProjectId(group.projectId).setRootPath(group.path)
            .setDescription(desc ?: group.description).addAllMembers(members ?: group.membersList).build()
        if (g.membersList == group.membersList && g.description == group.description) return
        scope.launch {
            runCatching { model.setProjectGroup(group.machineId, g) }.onFailure { if (it !is CancellationException) model.report(it) }
        }
    }

    fun member(id: String, off: Boolean = false) = Identity.ProjectGroupMember.newBuilder().setProjectId(id).setOffByDefault(off).build()

    Page(group.projectId) {
        section("root") {
            LabeledRow(L("Root Folder")) {
                if (group.path.isEmpty()) {
                    T(L("None"), color = colors.secondaryLabel)
                } else {
                    T(group.path, style = Type.subheadline.monospaced, maxLines = 2, overflow = TextOverflow.StartEllipsis)
                }
            }
            ListRow {
                Field(description, { description = it }, L("Description"), Modifier.weight(1f), id = "group-description", done = { save(desc = description) }, enabled = online)
            }
        }
        section(
            "members",
            header = L("Repositories"),
            headerTrailing = if (canPick) ({ T(L("In New Sessions"), style = Type.subheadline, color = colors.secondaryLabel) }) else null,
            footerContent = {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (addable.isEmpty()) T(if (group.path.isEmpty()) L("Every Git project here is in it.") else L("No other Git project in its root folder; add one as a project first."))
                    T(L("Changes apply to sessions started from now on. A group keeps at least two repositories."))
                }
            },
        ) {
            for (m in group.membersList) {
                val p = mine.firstOrNull { it.projectId == m.projectId }
                val takeOut = if (group.membersCount > 2) {
                    listOf(SwipeAction(L("Take Out"), destructive = true) { save(members = group.membersList.filter { it.projectId != m.projectId }) })
                } else {
                    emptyList()
                }
                // The last one new sessions take stays on.
                val canToggle = online && !(!m.offByDefault && onCount <= 1)
                SwipeRow(takeOut) {
                    ListRow(
                        if (canPick) {
                            Modifier.semantics(mergeDescendants = true) {
                                role = Role.Switch
                                toggleableState = ToggleableState(!m.offByDefault)
                                contentDescription = L("In New Sessions: %@", m.projectId)
                            }
                        } else {
                            Modifier
                        },
                        id = "group-member-${m.projectId}",
                        enabled = canToggle,
                        onClick = if (canPick) ({ save(members = group.membersList.map { x -> if (x.projectId == m.projectId) member(x.projectId, !x.offByDefault) else x }) }) else null,
                    ) {
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            T(m.projectId)
                            T(p?.path ?: "", style = Type.caption.monospaced, color = colors.secondaryLabel, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                        }
                        if (canPick) Switch(!m.offByDefault, canToggle)
                    }
                }
            }
            PullDownMenu({
                addable.map { p -> MenuItem.Action(p.projectId, "folder", subtitle = p.path) { save(members = group.membersList + member(p.projectId)) } }
            }) { open ->
                val enabled = online && addable.isNotEmpty()
                ListRow(Modifier.alpha(if (enabled) 1f else 0.45f), id = "group-add-repo", enabled = enabled, onClick = open) {
                    Sym("plus", 17.dp, color = colors.accent)
                    T(L("Add Repository…"), color = colors.accent)
                    Spacer(Modifier.weight(1f))
                }
            }
        }
        section("remove") {
            ButtonRow(L("Remove Project Group…"), id = "group-remove", destructive = true, enabled = online, modifier = Modifier.confirmAnchor(anchor)) { removing = true }
        }
        listEnd()
    }
    if (removing) {
        Alert(
            L("Remove project group “%@”?", group.projectId),
            L("Its repositories stay projects of this environment, and the sessions it already has are kept."),
            dismiss = { removing = false },
            buttons = listOf(
                AlertButton(L("Remove"), AlertButton.Role.DESTRUCTIVE) {
                    scope.launch {
                        runCatching { model.removeProject(group.machineId, group.projectId) }.onSuccess { model.pop() }.onFailure { model.report(it) }
                    }
                },
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
            ),
            from = anchor,
        )
    }
}
