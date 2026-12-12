package io.hermesh.android.session

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass.ModelSelection
import hermesh.session.v1.SessionOuterClass.Session
import io.hermesh.android.LocalModel
import io.hermesh.android.SessionMigrationJob
import io.hermesh.android.StartSessionMigrationParams
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.BadgeSize
import io.hermesh.android.ui.BarTextButton
import io.hermesh.android.ui.ButtonLook
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.EnvironmentBadge
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.MediumSheet
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.Styled
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.section
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.MigrationPreflight
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.computeOversizeRemaining
import io.hermesh.sessions.displayTitle
import io.hermesh.sessions.formatMigrationBytes
import kotlin.math.roundToInt

// Moving a session to another environment (SessionMigrationViews.swift): the confirmation and the questions the move
// can come back with, the banner over the conversation while it goes, and its row in the environment it goes to.

/** A move asked for: what it moves and where, when a running reply lets it go, another agent if the target lacks this one. */
@Composable
fun MigrateSessionSheet(sessionID: String, targetMachineID: String) {
    val model = LocalModel.current
    MediumSheet()
    val sess = model.session(sessionID)
    val targetMachine = model.machines.firstOrNull { it.machineId == targetMachineID }
    val targetName = targetMachine?.machineName ?: targetMachineID
    val existingJob = model.migrations[sessionID]
    val decision = existingJob?.decision
    val preflight = sess?.let { model.preflightMigration(it, targetMachineID) }
    var runningPolicy by remember { mutableStateOf(Local.MigrationRunningPolicy.MIGRATION_RUNNING_POLICY_WAIT_TURN_END) }
    var chosenAgent by remember { mutableStateOf("") }
    val skippedPaths = remember { mutableStateListOf<String>() }
    var followUp by remember { mutableStateOf("") }
    LaunchedEffect(Unit) {
        val details = (preflight as? MigrationPreflight.Resolve)?.details
        if (details != null && details.needsAgentSwitch && chosenAgent.isEmpty()) chosenAgent = details.fallbackAgents.firstOrNull() ?: ""
        existingJob?.let { job ->
            if (job.runningPolicy != Local.MigrationRunningPolicy.MIGRATION_RUNNING_POLICY_UNSPECIFIED) runningPolicy = job.runningPolicy
            job.targetModel?.instanceId?.takeIf { it.isNotEmpty() }?.let { chosenAgent = it }
            if (job.excludePaths.isNotEmpty()) skippedPaths.addAll(job.excludePaths.filter { it !in skippedPaths })
            if (job.queuedPrompt.isNotEmpty() && followUp.isEmpty()) followUp = job.queuedPrompt
        }
    }
    fun start(params: StartSessionMigrationParams) {
        model.sheet = null
        model.startSessionMigration(params)
    }
    val targetProj = preflight?.targetProjectId ?: existingJob?.targetProjectID ?: ""
    Page(
        L("Continue On"),
        Modifier.testTag("migrate-session-sheet"),
        leading = { BarTextButton(L("Cancel"), "migrate-cancel") { model.sheet = null } },
    ) {
        when {
            sess == null -> item { Unavailable("exclamationmark.circle", L("Session Not Found"), modifier = Modifier.padding(top = 60.dp)) }
            decision?.kind == Local.MigrationDecisionKind.MIGRATION_DECISION_KIND_DISK_FULL -> item {
                val needed = if (decision.diskRequiredBytes > decision.diskFreeBytes) decision.diskRequiredBytes - decision.diskFreeBytes else decision.diskRequiredBytes
                val label = decision.diskMachineName.ifEmpty { targetName }
                Column(Modifier.fillMaxWidth().padding(28.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(16.dp)) {
                    Sym("externaldrive.badge.exclamationmark", 36.dp, color = colors.orange)
                    T(L("Not enough space on “%@”", label), style = Type.headline, align = TextAlign.Center)
                    T(L("About %@ of free space is needed to move this task.", formatMigrationBytes(needed)), style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center)
                    SmallButton(L("Close"), look = ButtonLook.PROMINENT) { model.sheet = null }
                }
            }
            decision?.kind == Local.MigrationDecisionKind.MIGRATION_DECISION_KIND_OVERSIZE_FILES -> {
                val calc = computeOversizeRemaining(decision.effectiveLimitBytes, decision.baseChangesBytes, decision.oversizeFilesList, skippedPaths.toSet())
                val allPaths = decision.oversizeFilesList.map { it.path }
                section("oversize-intro") {
                    T(
                        L("Skip large files below to stay within the %@ limit for “%@”. Skipped files stay untouched on the original environment.", formatMigrationBytes(calc.effectiveLimit), targetName),
                        Modifier.padding(horizontal = 20.dp, vertical = 11.dp), style = Type.subheadline, color = colors.secondaryLabel,
                    )
                }
                section(
                    "oversize-files",
                    header = L("Large Files"),
                    footer = L("Remaining to move: %@ (limit %@)", formatMigrationBytes(calc.remainingBytes), formatMigrationBytes(calc.effectiveLimit)),
                ) {
                    for (f in decision.oversizeFilesList) {
                        val skipped = f.path in skippedPaths
                        ListRow {
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                T(
                                    buildAnnotatedString { withStyle(SpanStyle(textDecoration = if (skipped) TextDecoration.LineThrough else null)) { append(f.path) } },
                                    style = Type.footnote.monospaced, color = if (skipped) colors.secondaryLabel else colors.label,
                                )
                                T(formatMigrationBytes(f.sizeBytes), style = Type.caption, color = colors.secondaryLabel)
                            }
                            SmallButton(if (skipped) L("Keep") else L("Skip")) { if (skipped) skippedPaths.remove(f.path) else skippedPaths.add(f.path) }
                        }
                    }
                }
                section("oversize-go") {
                    ButtonRow(
                        if (calc.fits) L("Move remaining changes (%@)", formatMigrationBytes(calc.remainingBytes)) else L("Skip %lld files and move", allPaths.size),
                        center = true, medium = true,
                    ) {
                        start(
                            StartSessionMigrationParams(
                                sess, targetMachineID, targetProj, existingJob?.targetModel,
                                existingJob?.runningPolicy ?: Local.MigrationRunningPolicy.MIGRATION_RUNNING_POLICY_UNSPECIFIED,
                                if (calc.fits) skippedPaths.toList() else allPaths, allowLargeTransfer = true, queuedPrompt = followUp.trim(),
                            ),
                        )
                    }
                }
            }
            decision?.kind == Local.MigrationDecisionKind.MIGRATION_DECISION_KIND_LARGE_TRANSFER -> item {
                Column(Modifier.fillMaxWidth().padding(28.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(18.dp)) {
                    Sym("arrow.left.arrow.right.circle.fill", 40.dp, color = colors.accent)
                    T(L("Move to “%@”?", targetName), style = Type.headline, align = TextAlign.Center)
                    T(
                        L("About %@ of workspace changes will be transferred. Stay on this screen while it finishes.", formatMigrationBytes(decision.totalTransferBytes)),
                        style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center,
                    )
                    Box(
                        Modifier.fillMaxWidth().height(50.dp).background(colors.accent, Capsule).tap(id = "migrate-confirm") {
                            start(
                                StartSessionMigrationParams(
                                    sess, targetMachineID, targetProj, existingJob?.targetModel,
                                    existingJob?.runningPolicy ?: Local.MigrationRunningPolicy.MIGRATION_RUNNING_POLICY_UNSPECIFIED,
                                    existingJob?.excludePaths ?: emptyList(), allowLargeTransfer = true, queuedPrompt = followUp.trim(),
                                ),
                            )
                        },
                        contentAlignment = Alignment.Center,
                    ) { T(L("Continue"), style = Type.body.semibold, color = androidx.compose.ui.graphics.Color.White) }
                }
            }
            else -> confirmForm(sess, targetMachineID, targetName, preflight, runningPolicy, { runningPolicy = it }, chosenAgent, { chosenAgent = it }, followUp, { followUp = it }, ::start)
        }
    }
}

private fun androidx.compose.foundation.lazy.LazyListScope.confirmForm(
    sess: Session,
    targetMachineID: String,
    targetName: String,
    preflight: MigrationPreflight?,
    runningPolicy: Local.MigrationRunningPolicy,
    setPolicy: (Local.MigrationRunningPolicy) -> Unit,
    chosenAgent: String,
    setAgent: (String) -> Unit,
    followUp: String,
    setFollowUp: (String) -> Unit,
    start: (StartSessionMigrationParams) -> Unit,
) {
    val details = (preflight as? MigrationPreflight.Resolve)?.details
    val needsRunningChoice = details?.let { it.isRunning || it.isWaitingInput } ?: false
    val needsAgentSwitch = details?.needsAgentSwitch ?: false
    val agents = details?.fallbackAgents.orEmpty()
    val targetProjectID = preflight?.targetProjectId ?: sess.projectId
    val fromAgent = agentTitle(sess.agent.ifEmpty { sess.modelSelection.instanceId })
    section("what", footer = L("Conversation history and workspace changes move to “%@”, and the original session is archived.", targetName)) {
        MigrationRoute(sess, targetMachineID, targetName)
    }
    if (needsRunningChoice) {
        section("when", header = L("When to Move")) {
            PolicyRow(L("Wait for current reply to finish"), L("Moves automatically as soon as this reply settles."), runningPolicy == Local.MigrationRunningPolicy.MIGRATION_RUNNING_POLICY_WAIT_TURN_END) {
                setPolicy(Local.MigrationRunningPolicy.MIGRATION_RUNNING_POLICY_WAIT_TURN_END)
            }
            PolicyRow(L("Stop now and move"), L("Stops the current reply right away and moves saved progress."), runningPolicy == Local.MigrationRunningPolicy.MIGRATION_RUNNING_POLICY_INTERRUPT_NOW) {
                setPolicy(Local.MigrationRunningPolicy.MIGRATION_RUNNING_POLICY_INTERRUPT_NOW)
            }
        }
    }
    if (needsAgentSwitch && agents.isNotEmpty()) {
        section("agent", header = L("Agent"), footer = L("%@ isn’t available on “%@”. Choose an agent to continue with.", fromAgent, targetName)) {
            for (a in agents) {
                ListRow(onClick = { setAgent(a) }) {
                    AgentLogo(a, 20.dp)
                    T(agentTitle(a), Modifier.weight(1f), style = Type.body)
                    if (chosenAgent == a) Sym("checkmark", 15.dp, color = colors.accent)
                }
            }
        }
    }
    section("next", header = L("Next Instruction (Optional)")) {
        Box(Modifier.fillMaxWidth().heightIn(min = 44.dp).padding(horizontal = 20.dp, vertical = 11.dp)) {
            Styled(Type.body, colors.label) {
                Field(followUp, setFollowUp, L("Send a message once ready on %@…", targetName), Modifier.fillMaxWidth(), id = "migrate-followup-field")
            }
        }
    }
    section("go") {
        ButtonRow(L("Continue on “%@”", targetName), id = "migrate-confirm", center = true, medium = true, enabled = !(needsAgentSwitch && chosenAgent.isEmpty())) {
            val targetModel = if (needsAgentSwitch && chosenAgent.isNotEmpty()) ModelSelection.newBuilder().setInstanceId(chosenAgent).setModel("").build() else null
            start(
                StartSessionMigrationParams(
                    sess, targetMachineID, targetProjectID, targetModel,
                    if (needsRunningChoice) runningPolicy else Local.MigrationRunningPolicy.MIGRATION_RUNNING_POLICY_UNSPECIFIED,
                    queuedPrompt = followUp.trim(),
                ),
            )
        }
    }
}

@Composable
private fun MigrationRoute(sess: Session, targetMachineID: String, targetName: String) {
    val model = LocalModel.current
    val src = model.machines.firstOrNull { it.machineId == sess.machineId }
    val target = model.machines.firstOrNull { it.machineId == targetMachineID }
    Column(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 13.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        T(sess.displayTitle, Modifier.testTag("migrate-session-title"), style = Type.headline)
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            Row(Modifier.weight(1f, fill = false), horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                EnvironmentBadge(src, BadgeSize.SM, tiled = false)
                T(src?.machineName ?: sess.machineId, style = Type.subheadline, color = colors.secondaryLabel, maxLines = 1)
            }
            Sym("arrow.right", 12.dp, color = colors.tertiaryLabel)
            Row(Modifier.weight(1f, fill = false), horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                EnvironmentBadge(target, BadgeSize.SM, tiled = false)
                T(targetName, style = Type.subheadline.semibold, color = colors.label, maxLines = 1)
            }
        }
    }
}

@Composable
private fun PolicyRow(title: String, subtitle: String, checked: Boolean, onClick: () -> Unit) {
    ListRow(onClick = onClick) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(title, style = Type.body)
            T(subtitle, style = Type.caption, color = colors.secondaryLabel)
        }
        if (checked) Sym("checkmark", 15.dp, color = colors.accent)
    }
}

/** Over the conversation while the session moves, with Cancel; or why it didn't, with Retry. */
@Composable
fun SessionMigrationBanner(job: SessionMigrationJob) {
    val model = LocalModel.current
    val p = colors
    if (job.phase.isActive) {
        val subtitle = when (job.phase) {
            SessionMigrationJob.Phase.WAITING -> L("Waiting for current reply to finish before moving to “%@”…", job.targetMachineName)
            SessionMigrationJob.Phase.PREPARING -> L("Preparing workspace changes…")
            SessionMigrationJob.Phase.TRANSFERRING -> {
                val pct = (job.bytesTransferred.toDouble() / maxOf(job.bytesTotal, 1) * 100).roundToInt().coerceIn(5, 92)
                L("Transferring to “%@” · %lld%%", job.targetMachineName, pct)
            }
            SessionMigrationJob.Phase.RESTORING, SessionMigrationJob.Phase.FINALIZING -> L("Restoring workspace on “%@”…", job.targetMachineName)
            else -> ""
        }
        Row(
            Modifier.fillMaxWidth().background(p.fill, Rounded(10.dp)).padding(horizontal = 12.dp, vertical = 9.dp).testTag("session-migration-banner"),
            horizontalArrangement = Arrangement.spacedBy(10.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            ActivityIndicator(Modifier.size(18.dp))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                T(L("Moving to “%@”", job.targetMachineName), style = Type.footnote.semibold, color = p.label)
                T(subtitle, style = Type.caption.monospacedDigits, color = p.secondaryLabel)
            }
            if (job.phase != SessionMigrationJob.Phase.FINALIZING) {
                T(L("Cancel"), Modifier.tap(id = "migration-cancel") { model.cancelSessionMigration(job.sourceSessionID) }, style = Type.footnote.medium, color = p.secondaryLabel)
            }
        }
    } else if (job.phase == SessionMigrationJob.Phase.FAILED) {
        Row(
            Modifier.fillMaxWidth().background(p.red.copy(alpha = 0.10f), Rounded(10.dp)).padding(horizontal = 12.dp, vertical = 9.dp).testTag("session-migration-failed-banner"),
            horizontalArrangement = Arrangement.spacedBy(10.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym("exclamationmark.triangle.fill", 17.dp, color = p.red)
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                T(L("Couldn’t move to “%@”", job.targetMachineName), style = Type.footnote.semibold, color = p.label)
                if (job.error.isNotEmpty()) T(job.error, style = Type.caption, color = p.secondaryLabel)
            }
            T(L("Retry"), Modifier.tap(id = "migration-retry") { model.retrySessionMigration(job.sourceSessionID) }, style = Type.footnote.semibold, color = p.accent)
            Box(Modifier.tap(id = "migration-dismiss", label = L("Close")) { model.dismissSessionMigration(job.sourceSessionID) }) {
                Sym("xmark", 12.dp, color = p.secondaryLabel)
            }
        }
    }
}

/** A session on its way here, at the top of the environment it moves to. */
@Composable
fun IncomingMigrationListRow(job: SessionMigrationJob) {
    val model = LocalModel.current
    val p = colors
    val subtitle = when (job.phase) {
        SessionMigrationJob.Phase.WAITING, SessionMigrationJob.Phase.PREPARING -> L("Preparing…")
        SessionMigrationJob.Phase.RESTORING, SessionMigrationJob.Phase.FINALIZING -> L("Restoring workspace…")
        SessionMigrationJob.Phase.TRANSFERRING -> {
            val pct = minOf(88, 15 + (job.bytesTransferred.toDouble() / maxOf(job.bytesTotal, 1) * 73.0).roundToInt())
            L("Receiving %lld%%", pct)
        }
        else -> L("Moving…")
    }
    val title = model.session(job.sourceSessionID)?.displayTitle ?: job.sourceSessionID
    Row(
        Modifier.padding(horizontal = 10.dp, vertical = 2.dp).fillMaxWidth().background(p.secondaryFill.copy(alpha = p.secondaryFill.alpha * 0.6f), Capsule)
            .padding(horizontal = 16.dp, vertical = 9.dp).testTag("migration-incoming-row"),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        ActivityIndicator(Modifier.size(18.dp))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(title, style = Type.body, color = p.label, maxLines = 1)
            T(subtitle, style = Type.footnote.monospacedDigits, color = p.secondaryLabel)
        }
        Spacer(Modifier.size(8.dp))
        if (job.phase != SessionMigrationJob.Phase.FINALIZING) {
            T(L("Cancel"), Modifier.tap(id = "migration-incoming-cancel") { model.cancelSessionMigration(job.sourceSessionID) }, style = Type.footnote.medium, color = p.secondaryLabel)
        }
    }
}
