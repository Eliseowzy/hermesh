package io.hermesh.android.session

import android.graphics.BitmapFactory
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.InlineTextContent
import androidx.compose.foundation.text.appendInlineContent
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.Placeholder
import androidx.compose.ui.text.PlaceholderVerticalAlign
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.identity.v1.Identity
import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass.Actor
import hermesh.session.v1.SessionOuterClass.AttachmentRef
import hermesh.session.v1.SessionOuterClass.Checkpoint
import hermesh.session.v1.SessionOuterClass.Failure
import hermesh.session.v1.SessionOuterClass.FailureKind
import hermesh.session.v1.SessionOuterClass.FileRefKind
import hermesh.session.v1.SessionOuterClass.MessageQuote
import hermesh.session.v1.SessionOuterClass.Question
import hermesh.session.v1.SessionOuterClass.QuestionResolution
import hermesh.session.v1.SessionOuterClass.QuestionResolved
import hermesh.session.v1.SessionOuterClass.ResolvedFile
import hermesh.session.v1.SessionOuterClass.Run
import hermesh.session.v1.SessionOuterClass.SessionStatus
import hermesh.session.v1.SessionOuterClass.SyncMigrationIgnoredFilesRequest
import hermesh.session.v1.SessionOuterClass.WorkspaceStrategy
import io.hermesh.android.AppAPI
import io.hermesh.android.LocalModel
import io.hermesh.android.QuoteDraft
import io.hermesh.android.Route
import io.hermesh.android.downloadBlob
import io.hermesh.android.hideKeyboard
import io.hermesh.android.main.ArchiveDialogs
import io.hermesh.android.person
import io.hermesh.android.personName
import io.hermesh.android.quotesAreMarks
import io.hermesh.android.sharedSession
import io.hermesh.android.syncMigrationIgnoredFiles
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.CollapsibleBubbleText
import io.hermesh.android.ui.ContextMenu
import io.hermesh.android.ui.Delayed
import io.hermesh.android.ui.GrantAvatar
import io.hermesh.android.ui.MarkMotion
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.MovingMark
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Styled
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.previewFile
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.kit.joinSentences
import io.hermesh.sessions.DeliverableKind
import io.hermesh.sessions.EnvironmentMigrationRow
import io.hermesh.sessions.FailedWorkspaceSwitch
import io.hermesh.sessions.FileView
import io.hermesh.sessions.InterrupterAttribution
import io.hermesh.sessions.ModelSwitchRow
import io.hermesh.sessions.ParsedOptionLabel
import io.hermesh.sessions.ReplyDeliverable
import io.hermesh.sessions.Session
import io.hermesh.sessions.SettledQuestionRow
import io.hermesh.sessions.Step
import io.hermesh.sessions.TranscriptItem
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.agoText
import io.hermesh.sessions.deliverableLabel
import io.hermesh.sessions.failureAdvice
import io.hermesh.sessions.failureHeadline
import io.hermesh.sessions.failureTitle
import io.hermesh.sessions.fileBaseName
import io.hermesh.sessions.fileView
import io.hermesh.sessions.interruptAttribution
import io.hermesh.sessions.isArchivable
import io.hermesh.sessions.isFailed
import io.hermesh.sessions.isHerConversation
import io.hermesh.sessions.isInterruption
import io.hermesh.sessions.sameImagePath
import io.hermesh.sessions.scanReplyDeliverables
import io.hermesh.sessions.settledQuestionRows
import io.hermesh.sessions.switchEndpointLabel
import io.hermesh.sessions.turnTimeLine
import io.hermesh.sessions.workspaceSwitchFailureCopy
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle

// A port of SessionView.swift's rows: the conversation's rows, endings and failures, shared by the session's page and
// Her's sub-agent records.

/**
 * The archived note at the top of a conversation, with Unarchive for its owner. [sharer]: who shares the session with
 * this owner, when it is another's.
 */
@Composable
fun ArchivedNote(session: Session, sharer: String? = null) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val p = colors
    Styled(Type.footnote, p.secondaryLabel) {
        Row(
            Modifier
                .padding(bottom = 3.dp)
                .fillMaxWidth()
                .background(p.fill, Rounded(10.dp))
                .padding(horizontal = 12.dp, vertical = 8.dp)
                .testTag("archived-note"),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym("archivebox", 15.dp)
            T(
                if (sharer != null) L("%@ archived this session. It’s read-only.", sharer)
                else archivedLine(session.workspaceStrategy),
                Modifier.weight(1f),
            )
            if (sharer == null) T(L("Unarchive"), Modifier.tap { scope.launch { model.setArchived(session, false) } }, color = p.accent)
        }
    }
}

/** What was not committed, and whether the worktree stays, once the cleanup has told. */
private fun archivedLine(ws: WorkspaceStrategy): String {
    val parts = mutableListOf(L("Archived: read-only."))
    if (ws.mode == Identity.Workspace.WORKSPACE_WORKTREE && !ws.archiveCleanupPending) {
        val uncommitted = ws.archivedUncommittedFiles
        if (uncommitted > 0) parts += L("%lld files were not committed; unarchive to restore them.", uncommitted)
        if (ws.worktreeKept) parts += L("Local files kept.") else if (uncommitted == 0) parts += L("All code is on the branch.")
    }
    return joinSentences(parts)
}

/** When the turn before step i started, for the time lines. */
fun previousTurn(steps: List<Step>, before: Int): Instant? {
    for (j in before - 1 downTo 0) {
        val s = steps[j]
        if (s is Step.Item && s.item is TranscriptItem.Turn) return (s.item as TranscriptItem.Turn).at
    }
    return null
}

/** Rewind to Here… and Fork from Here on a turn's own message. */
class PromptTurnActions(
    val rewind: (Int, String, List<AttachmentRef>) -> Unit,
    val fork: (Int, String, List<AttachmentRef>) -> Unit,
)

val LocalOpenBackgroundTasks = compositionLocalOf<((String) -> Unit)?> { null }
val LocalPromptTurnActions = compositionLocalOf<PromptTurnActions?> { null }

/** How the session's messages are selected in and quoted (docs/message-select-reply.md); null where they aren't. */
val LocalSessionQuoting = compositionLocalOf<SessionQuoting?> { null }

/**
 * What the session's page lets its messages do with words selected in them (docs/message-select-reply.md): Reply and
 * 标记 where its machine takes quotes (canQuote), Copy everywhere; the words each message has marked, and a quote's
 * words brought into view. One object for the page's life.
 */
@Stable
class SessionQuoting {
    /** The agent, as quotes name it: Claude Code, Codex, … */
    var name by mutableStateOf("")
    var canQuote by mutableStateOf(false)

    /** Words marked in each message, by its row's seq. */
    val marks = mutableStateMapOf<Long, List<String>>()

    /** A quote's words brought into view, in the message of this row's seq. */
    var flash by mutableStateOf<SessionQuoteFlash?>(null)

    /** A row's turn item, by the row's seq (transcriptItemSeq). */
    var itemID by mutableStateOf<(Long) -> String?>({ null })
    var reply: (QuoteDraft) -> Unit = {}
    var mark: (QuoteDraft) -> Unit = {}

    /** Words may be asked about in the session's side chat (docs/side-chat.md §10), and what asks. */
    var canAskAside by mutableStateOf(false)
    var aside: (QuoteDraft) -> Unit = {}

    /** These are a side chat's own messages: an answer, or a question of the owner's, may be taken to the main chat. */
    var sideChat = false
    var bring: (row: Long, own: Boolean, text: String) -> Unit = { _, _, _ -> }

    /** Brings the message a sent quote quotes into view, its words marked a moment. */
    var show: (QuoteDraft) -> Unit = {}
}

data class SessionQuoteFlash(val seq: Long, val text: String)

/** Who sent work in when it isn't the owner: Her, or another of the owner's agents (its grant, when still known). */
data class PromptSender(val name: String, val client: Local.Client?)

/**
 * One row of the conversation, as on the Mac: the owner on the right in a blue bubble, the agent's words across the
 * page, its tool calls as quiet grey lines folded until opened.
 */
@Composable
fun StepView(
    step: Step,
    session: Session,
    previousTurn: Instant?,
    live: Boolean = false,
    copyText: String? = null,
    replyEnd: Boolean = false,
    checkpoint: Checkpoint? = null,
    byline: MessageByline? = null,
) {
    when (step) {
        is Step.Tools -> if (step.calls.size == 1) ToolRow(step.calls[0], session.sessionId) else ToolGroup(step.calls, session.sessionId)
        is Step.Item -> StepItem(step.item, session, previousTurn, live, copyText, replyEnd, checkpoint, byline)
    }
}

@Composable
private fun StepItem(item: TranscriptItem, session: Session, previousTurn: Instant?, live: Boolean, copyText: String?, replyEnd: Boolean, checkpoint: Checkpoint?, byline: MessageByline?) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    fun sender(clientID: String): PromptSender? =
        if (clientID == "owner") null else PromptSender(model.senderName(clientID), model.clients.firstOrNull { it.clientId == clientID })
    when (item) {
        is TranscriptItem.Turn -> {
            // A time line before a turn, only for the first one and after a pause.
            val at = item.at
            if (at != null && turnTimeLine(at, previousTurn, at) != null) TurnTimeLine(at, previousTurn)
            if (item.wakeReason.isNotEmpty()) {
                val open = LocalOpenBackgroundTasks.current
                Row(
                    Modifier.tap(id = "thread-wake-line") { open?.invoke(item.wakeReason) },
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    T(L("%@ finished", item.wakeReason), style = Type.subheadline, color = p.secondaryLabel, maxLines = 1)
                    Caret(false)
                }
            }
        }
        is TranscriptItem.User -> {
            // Who asked for the turn speaks on the right: the owner in the blue bubble; another of the owner's agents
            // (Her, a granted one) in a quiet bubble with its face on the corner. Queued here while its machine is
            // offline: faded, and said under it, with Discard.
            val note = when {
                session.offlineQueued -> PromptNote.Kind.Waiting(model.machineName(session.machineId)) { scope.launch { model.delete(session) } }
                item.steered -> PromptNote.Kind.Steered
                else -> null
            }
            val actions = LocalPromptTurnActions.current
            val turnActions = if (!item.steered && item.turn > 0 && !session.offlineQueued && session.status != SessionStatus.SESSION_STATUS_ARCHIVED &&
                !session.isHerConversation
            ) actions else null
            Column(horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(4.dp)) {
                // Who wrote it and who confirmed it (docs/collaboration-collaborator.md §3.4).
                if (byline != null && byline.text.isNotEmpty()) {
                    Row(
                        Modifier.fillMaxWidth().testTag("message-byline"),
                        horizontalArrangement = Arrangement.spacedBy(5.dp, Alignment.End),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        if (byline.person != null) PersonAvatar(byline.person, 16.dp)
                        T(byline.text, style = Type.caption, color = p.secondaryLabel, maxLines = 1)
                    }
                }
                // A person's words are theirs, not an agent's: no agent header on them; other humans still use the quiet bubble.
                PromptBubble(
                    item.text, item.at, if (byline != null) null else sender(item.asker.ifEmpty { session.createdBy }),
                    quiet = byline != null && byline.text.isNotEmpty(),
                    attachments = item.attachments, sessionID = session.sessionId, machineID = session.machineId, faded = session.offlineQueued,
                    note = note, turn = item.turn, turnActions = turnActions, seq = item.seq, quotes = item.quotes,
                )
            }
        }
        is TranscriptItem.Workspace -> WorkspaceLine(item.row)
        is TranscriptItem.ModelSwitch -> ModelSwitchLine(item.row, session.machineId)
        is TranscriptItem.Migration -> EnvironmentMigrationDivider(item.row, session.sessionId)
        is TranscriptItem.Agent -> {
            val settled = replyEnd && !live && !session.isHerConversation
            val changedPaths = if (settled) checkpoint?.filesList?.filter { it.status != "D" }?.map { it.path } else null
            val deliverables = if (settled) remember(item.text, changedPaths) { scanReplyDeliverables(item.text, changedPaths) } else emptyList()
            val extra = settled && deliverables.isNotEmpty()
            CompositionLocalProvider(LocalFilesRun provides item.runId) {
                Column(
                    Modifier.fillMaxWidth().padding(bottom = if (copyText != null && !live) 2.dp else 8.dp),
                    verticalArrangement = Arrangement.spacedBy(if (extra) 6.dp else 2.dp),
                ) {
                    AgentWords(item.seq, item.text, live)
                    if (settled && deliverables.isNotEmpty()) ReplyDeliverablesStack(session.sessionId, session.machineId, item.runId, deliverables, changedPaths)
                    if (!copyText.isNullOrEmpty() && !live) {
                        val quoting = LocalSessionQuoting.current
                        Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                            ReplyCopyButton(copyText)
                            if (quoting?.sideChat == true) {
                                Row(
                                    Modifier.heightIn(min = 34.dp).tap(id = "side-bring") { quoting.bring(item.seq, false, copyText) },
                                    horizontalArrangement = Arrangement.spacedBy(5.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Sym("arrowshape.turn.up.left", 14.dp, color = p.secondaryLabel)
                                    T(L("Take to Main Chat"), style = Type.footnote, color = p.secondaryLabel, maxLines = 1)
                                }
                            }
                        }
                    }
                }
            }
        }
        is TranscriptItem.Message -> Column(
            Modifier.fillMaxWidth().background(p.fill, Rounded(12.dp)).padding(horizontal = 12.dp, vertical = 10.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            Styled(Type.caption) {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    Sym("envelope", 13.dp, color = p.secondaryLabel)
                    T(if (item.incoming) L("Message from %@", item.name) else L("Message to %@", item.name), style = Type.caption.semibold)
                    if (item.queued) {
                        Spacer(Modifier.weight(1f))
                        T(L("Queued for next turn"), color = p.secondaryLabel)
                    }
                }
            }
            SelectionContainer { MarkdownText(item.text, style = MarkdownStyle.small) }
        }
        is TranscriptItem.QuestionRow -> item.resolution?.let { SettledQuestionCard(item.question, it) }
        is TranscriptItem.PlanReview -> SettledPlanReviewCard(item.title, item.approved, item.by)
        is TranscriptItem.TurnEnd -> {
            val end = item.end
            val f = if (end.hasFailure()) end.failure else null
            if (end.isError && isInterruption(f)) {
                InterruptNote(end.failure, item.interruptedBy, session.sessionId)
            } else if (end.isError && !(session.isFailed && sameFailure(session.progress.lastFailure, end.failure))) {
                FailLine(L("Turn %u failed: %@", end.turn, failureTitle(end.failure.kind, end.failure)), end.failure.message)
            }
        }
        is TranscriptItem.Error -> {
            val e = item.error
            if (e.hasFailure() && isInterruption(e.failure)) {
                InterruptNote(e.failure, null, session.sessionId)
            } else if (!(session.isFailed && e.hasFailure() && sameFailure(session.progress.lastFailure, e.failure))) {
                FailLine(if (e.hasFailure()) L("Failed: %@", failureTitle(e.failure.kind, e.failure)) else L("Failed"), e.message)
            }
        }
        is TranscriptItem.Tool -> {}
    }
}

/** A turn stopped on purpose: by you, by one of your agents, or by Hermesh. That it can go on, the box under it shows. */
@Composable
private fun InterruptNote(f: Failure, actor: Actor? = null, sessionID: String = "") {
    val model = LocalModel.current
    val shared = model.sharedSession(sessionID)
    val attribution = interruptAttribution(
        failure = f,
        actor = actor,
        myOwnerId = model.status.ownerId,
        sharedOwnerName = shared?.let { personName(it.sharer) },
        clientName = { id -> model.clients.firstOrNull { it.clientId == id }?.let { AgentLogo.name(it.label) } },
        personName = { id, label -> model.person(id, label).name.ifEmpty { null } },
    )
    val text = when (attribution) {
        InterrupterAttribution.You -> L("You interrupted this turn")
        is InterrupterAttribution.Named -> L("%@ interrupted this turn", attribution.name)
        InterrupterAttribution.Unknown -> L("This turn was interrupted")
    }
    TurnNote(text)
}

private fun sameFailure(a: Failure, b: Failure) = a.kind == b.kind && a.message == b.message

/**
 * Settled question record: in-stream secondary question prompt over a compact checked option pill with a calm inline
 * Recommended badge and no outer wrapper box.
 */
@Composable
fun SettledQuestionCard(question: Question, resolution: QuestionResolved) {
    val model = LocalModel.current
    val p = colors
    val nameOf = { id: String -> AgentLogo.name(model.clientLabel(id)) }
    val rows = remember(question, resolution) { settledQuestionRows(question, resolution, nameOf) }
    val byOther = if (resolution.by.isEmpty() || resolution.by == "owner") null else nameOf(resolution.by)
    Column(Modifier.fillMaxWidth().testTag("settled-question"), verticalArrangement = Arrangement.spacedBy(11.dp)) {
        if (byOther != null && resolution.resolution == QuestionResolution.QUESTION_RESOLUTION_ANSWERED) {
            T(L("%@ answered", byOther), style = Type.caption, color = p.secondaryLabel)
        }
        for (row in rows) {
            Column(verticalArrangement = Arrangement.spacedBy(5.dp)) {
                if (row.prompt.isNotEmpty()) T(row.prompt, style = Type.footnote.copy(lineHeight = 20.sp), color = p.secondaryLabel)
                if (row.status == SettledQuestionRow.StatusKind.Answered && row.choices.isNotEmpty()) {
                    AnsweredChoices(row.choices)
                } else if (row.statusText.isNotEmpty()) {
                    Row(
                        Modifier.border(0.5.dp, p.separator, Rounded(9.dp)).padding(start = 10.dp, end = 12.dp, top = 7.dp, bottom = 7.dp),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        AnswerMark(row.status, Modifier.padding(top = 1.dp))
                        T(row.statusText, style = Type.footnote.copy(lineHeight = 20.5.sp), color = p.secondaryLabel)
                    }
                }
            }
        }
    }
}

@Composable
private fun AnsweredChoices(choices: List<ParsedOptionLabel>) {
    val p = colors
    val multi = choices.size > 1
    Column(
        Modifier
            .width(IntrinsicSize.Max)
            .shadow(1.5.dp, Rounded(9.dp), ambientColor = p.settledAnswerShadow, spotColor = p.settledAnswerShadow)
            .background(p.settledAnswer, Rounded(9.dp))
            .border(0.5.dp, p.settledAnswerBorder, Rounded(9.dp)),
    ) {
        choices.forEachIndexed { i, choice ->
            if (i > 0) Box(Modifier.fillMaxWidth().height(0.5.dp).background(p.separator))
            Row(
                Modifier.then(if (multi) Modifier.fillMaxWidth() else Modifier).padding(start = 10.dp, end = 12.dp, top = 7.dp, bottom = 7.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                AnswerMark(SettledQuestionRow.StatusKind.Answered, Modifier.padding(top = 2.dp))
                RecommendedText(choice.text, choice.recommended, Type.subheadline.copy(lineHeight = 22.5.sp), p.label)
            }
        }
    }
}

@Composable
private fun AnswerMark(status: SettledQuestionRow.StatusKind, modifier: Modifier = Modifier) {
    val p = colors
    val (symbol, tint, ground) = when (status) {
        SettledQuestionRow.StatusKind.Answered -> Triple("checkmark", p.secondaryLabel, p.fill2)
        SettledQuestionRow.StatusKind.TimedOut -> Triple("clock", p.orange, p.orange.copy(alpha = 0.15f))
        else -> Triple("minus", p.secondaryLabel, p.fill2)
    }
    Box(modifier.size(15.dp).background(ground, CircleShape), contentAlignment = Alignment.Center) { Sym(symbol, 9.dp, color = tint) }
}

/** A choice's words, and after them a calm Recommended badge when it is. */
@Composable
fun RecommendedText(text: String, recommended: Boolean, style: TextStyle, color: Color, modifier: Modifier = Modifier) {
    if (!recommended) {
        T(text, modifier, style = style, color = color)
        return
    }
    val p = colors
    val badge = L("Recommended")
    val badgeStyle = Type.caption2.medium
    val measurer = rememberTextMeasurer()
    val density = LocalDensity.current
    val w = remember(badge, density) { with(density) { (measurer.measure(badge, badgeStyle).size.width + 12.dp.roundToPx()).toSp() } }
    val h = with(density) { (badgeStyle.lineHeight.toPx() + 4.dp.toPx()).toSp() }
    val annotated = buildAnnotatedString {
        append(text)
        append(" ")
        appendInlineContent("badge", badge)
    }
    val inline = mapOf(
        "badge" to InlineTextContent(Placeholder(w, h, PlaceholderVerticalAlign.TextCenter)) {
            Box(Modifier.fillMaxWidth().fillMaxHeight().border(0.5.dp, p.separator, Rounded(5.dp)), contentAlignment = Alignment.Center) {
                T(badge, style = badgeStyle, color = p.secondaryLabel, maxLines = 1)
            }
        },
    )
    T(annotated, modifier, style = style, color = color, inline = inline)
}

@Composable
private fun TurnTimeLine(at: Instant, previousTurn: Instant?) {
    val model = LocalModel.current
    val line = turnTimeLine(at, previousTurn, model.now) ?: return
    T(line, Modifier.fillMaxWidth().padding(top = 8.dp).testTag("turn-time-line"), style = Type.caption, color = colors.tertiaryLabel, align = TextAlign.Center)
}

/** Minimalist hairline divider shown between records when a session switches models or providers. */
@Composable
private fun ModelSwitchLine(row: ModelSwitchRow, machineID: String) {
    val model = LocalModel.current
    val p = colors
    val agents = model.machines.firstOrNull { it.machineId == machineID }?.status?.agentsList ?: emptyList()
    val cross = row.from.instanceId != row.to.instanceId
    val fromLabel = switchEndpointLabel(row.from, cross, agents = agents)
    val toLabel = switchEndpointLabel(row.to, cross, agents = agents)
    Row(
        Modifier
            .padding(vertical = 4.dp)
            .clearAndSetSemantics { contentDescription = L("Switched from %@ to %@", fromLabel, toLabel) }
            .testTag("model-switch-line"),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.weight(1f).height(0.5.dp).background(p.separator))
        Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
            if (row.from.instanceId.isNotEmpty()) AgentLogo(row.from.instanceId, 13.5.dp)
            T(fromLabel, style = Type.caption, color = p.secondaryLabel, maxLines = 1)
            Sym("arrow.right", 10.dp, color = p.tertiaryLabel)
            if (cross && row.to.instanceId.isNotEmpty()) AgentLogo(row.to.instanceId, 13.5.dp)
            T(toLabel, style = Type.caption.medium, color = p.label, maxLines = 1)
        }
        Box(Modifier.weight(1f).height(0.5.dp).background(p.separator))
    }
}

/**
 * Keeps decoded attachment thumbnails so a photo just sent from the composer shows in the bubble at once, and
 * attachments from earlier or remote turns load once by sha256. Its files are kept in the cache's shared folder, so
 * they can be handed to the app that previews them.
 */
object SessionAttachmentStore {
    private const val MAX_ENTRIES = 32

    /** By sha256: the thumbnail, or null when it could not be read. Missing: not loaded. */
    val pictures = mutableStateMapOf<String, ImageBitmap?>()
    private val order = ArrayDeque<String>()
    private val inFlight = HashSet<String>()
    lateinit var cacheDir: File

    private fun thumbnail(data: ByteArray, maxPixel: Int = 320): ImageBitmap? {
        if (data.isEmpty()) return null
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(data, 0, data.size, bounds)
        var sample = 1
        while (maxOf(bounds.outWidth, bounds.outHeight) / (sample * 2) >= maxPixel) sample *= 2
        return BitmapFactory.decodeByteArray(data, 0, data.size, BitmapFactory.Options().apply { inSampleSize = sample })?.asImageBitmap()
    }

    /** Keeps what was just sent from here: its thumbnail and its bytes. */
    suspend fun keep(sha256: String, name: String, data: ByteArray) {
        if (sha256.isEmpty()) return
        val thumb = withContext(Dispatchers.Default) { thumbnail(data) }
        if (thumb != null) store(sha256, thumb)
        withContext(Dispatchers.IO) { runCatching { writeFile(sha256, name, data) } }
    }

    suspend fun loadPicture(api: AppAPI?, sessionID: String, machineID: String, ref: AttachmentRef) {
        val sha = ref.blobSha256
        if (sha.isEmpty() || pictures.containsKey(sha) || sha in inFlight || api == null) return
        inFlight += sha
        try {
            val data = data(api, sessionID, machineID, ref)
            store(sha, withContext(Dispatchers.Default) { thumbnail(data) })
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (_: Exception) {
            store(sha, null)
        } finally {
            inFlight -= sha
        }
    }

    /** An attachment's bytes: kept here when it was sent from here or opened before, else downloaded once. */
    suspend fun data(api: AppAPI, sessionID: String, machineID: String, ref: AttachmentRef): ByteArray {
        val f = file(ref.blobSha256, ref.name)
        withContext(Dispatchers.IO) { if (f.exists()) f.readBytes() else null }?.let { return it }
        val data = api.downloadBlob(sessionID, ref.blobSha256, machineID)
        withContext(Dispatchers.IO) { runCatching { writeFile(ref.blobSha256, ref.name, data) } }
        return data
    }

    /** The attachment as a file here, to hand to the app that previews it. */
    suspend fun previewFile(api: AppAPI?, sessionID: String, machineID: String, ref: AttachmentRef): File? {
        if (ref.blobSha256.isEmpty()) return null
        val f = file(ref.blobSha256, ref.name)
        if (withContext(Dispatchers.IO) { f.exists() }) return f
        api ?: return null
        return runCatching { data(api, sessionID, machineID, ref) }.getOrNull()?.let { f }
    }

    private fun store(sha: String, picture: ImageBitmap?) {
        pictures[sha] = picture
        order.remove(sha)
        order.addLast(sha)
        while (order.size > MAX_ENTRIES) pictures.remove(order.removeFirst())
    }

    /** Memory is short: the thumbnails go (the files stay). */
    fun trim() {
        pictures.clear()
        order.clear()
    }

    private fun file(sha: String, name: String) = File(File(cacheDir, "shared/attachments/$sha"), fileBaseName(name).ifEmpty { "attachment" })

    private fun writeFile(sha: String, name: String, data: ByteArray) {
        val f = file(sha, name)
        f.parentFile?.mkdirs()
        if (!f.exists()) f.writeBytes(data)
    }
}

fun isSessionImageAttachment(ref: AttachmentRef) = ref.mimeType.lowercase().startsWith("image/") || fileView(ref.name) == FileView.Image

/** The kinds of attachment the app shows itself; the rest go to the app that previews them. */
fun attachmentOpensInApp(ref: AttachmentRef) = fileView(ref.name) in setOf(FileView.Page, FileView.Svg, FileView.Markdown, FileView.Code, FileView.Text)

/**
 * What was sent to the agent, on the right, under sender; a long press copies it. The owner's is a blue bubble; one
 * another of the owner's agents sent (from) is a quiet one with that agent's face on its corner.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun PromptBubble(
    text: String,
    sent: Instant?,
    from: PromptSender? = null,
    quiet: Boolean = false,
    attachments: List<AttachmentRef> = emptyList(),
    sessionID: String = "",
    machineID: String = "",
    /** Not in the conversation yet (on its way, or waiting for its machine): the bubble faded. */
    faded: Boolean = false,
    /** Under it, where it is while it is not in the conversation, or why it was not sent. */
    note: PromptNote.Kind? = null,
    turn: Int = 0,
    turnActions: PromptTurnActions? = null,
    /** Its row's seq, for selecting in its words and quoting them; 0 where it has no row yet. */
    seq: Long = 0,
    quotes: List<MessageQuote> = emptyList(),
    sender: @Composable () -> Unit = {},
) {
    val model = LocalModel.current
    val p = colors
    val context = LocalContext.current
    val quoting = LocalSessionQuoting.current
    val hasText = text.isNotEmpty() || attachments.isEmpty()
    val isOther = from != null || quiet
    val menu = {
        val items = copyMenu(context, model, text, sent, from?.name).toMutableList()
        if (turnActions != null && turn > 0) {
            items += MenuItem.Divider
            items += MenuItem.Action(L("Rewind to Here…"), "arrow.uturn.backward", id = "message-rewind") { turnActions.rewind(turn, text, attachments) }
            items += MenuItem.Action(L("Fork from Here"), "arrow.triangle.branch", id = "message-fork") { turnActions.fork(turn, text, attachments) }
        }
        items
    }
    Column(
        Modifier
            .fillMaxWidth()
            .padding(start = 48.dp, top = 8.dp, bottom = 8.dp),
        horizontalAlignment = Alignment.End,
        verticalArrangement = Arrangement.spacedBy(5.dp),
    ) {
        sender()
        if (from != null) AgentSenderHeader(from)
        Column(Modifier.alphaIf(faded, 0.62f), horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(6.dp)) {
            if (attachments.isNotEmpty()) {
                ContextMenu(menu, enabled = !hasText) {
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.End), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        for (att in attachments) AttachmentView(att, attachments, sessionID, machineID)
                    }
                }
            }
            if (hasText || quotes.isNotEmpty()) {
                val shape = Rounded(18.dp)
                // No menu of its own, as on iOS: touch and hold selects in its words, and the selection's menu has
                // Reply and 标记, and Copy, Rewind and Fork for the whole message.
                Column(
                    Modifier
                        .background(if (!isOther) p.bubble else p.fill2, shape)
                        .padding(horizontal = 14.dp, vertical = 9.dp),
                    verticalArrangement = Arrangement.spacedBy(7.dp),
                ) {
                    val ink = if (!isOther) p.bubbleText else p.label
                    Styled(color = ink) {
                        if (quotes.isNotEmpty() && quoting != null) {
                            QuotedInBubble(quotes.map { QuoteDraft(it) }, quoting.name, wholeAsReply = false, onBlue = !isOther, head = if (quoting.sideChat) L("From the main chat") else null, show = quoting.show)
                        }
                        if (text.isNotEmpty()) {
                            val marks = quoting?.marks?.get(seq) ?: emptyList()
                            val flash = quoting?.flash?.takeIf { it.seq == seq }?.text
                            val ref = quoting?.takeIf { seq > 0 && it.canQuote }?.itemID?.invoke(seq)
                            fun quoted(words: String, partial: Boolean, mark: Boolean = false) = QuoteDraft(ref = ref.orEmpty(), own = true, text = words, partial = partial, mark = mark)
                            CollapsibleBubbleText(
                                text = markedWords(text, marks, flash, p.mark, p.markLine),
                                color = ink,
                                stateKey = if (seq > 0) "prompt-$seq" else null,
                                flash = flash,
                            ) { inner ->
                                io.hermesh.android.QuotingSelection(
                                    whole = text,
                                    reply = ref?.let { { w: String, partial: Boolean -> quoting.reply(quoted(w, partial)) } },
                                    mark = ref?.let { { w: String, partial: Boolean -> quoting.mark(quoted(w, partial, mark = true)) } },
                                    aside = ref?.takeIf { quoting.canAskAside }?.let { { w: String, partial: Boolean -> quoting.aside(quoted(w, partial)) } },
                                    message = promptWholeMessage(context, model, text, attachments, turn, turnActions, quoting?.takeIf { it.sideChat && seq > 0 }?.let { { it.bring(seq, true, text) } }),
                                    tint = if (!isOther) Color.White else null,
                                ) { inner() }
                            }
                        }
                    }
                }
            }
        }
        note?.let { PromptNote(it) }
    }
}

private fun Modifier.alphaIf(on: Boolean, alpha: Float) = if (on) this.alpha(alpha) else this

/** 整条消息 › of the owner's message: Copy, and from a turn's own message, Rewind to Here… and Fork from Here. */
private fun promptWholeMessage(
    context: android.content.Context,
    model: io.hermesh.android.AppModel,
    text: String,
    attachments: List<AttachmentRef>,
    turn: Int,
    turnActions: PromptTurnActions?,
    bring: (() -> Unit)?,
): List<io.hermesh.android.MessageAction> {
    val out = mutableListOf(io.hermesh.android.MessageAction(L("Copy Whole Message")) { copyText(context, text, model) })
    if (bring != null) out += io.hermesh.android.MessageAction(L("Take to Main Chat"), bring)
    if (turnActions != null && turn > 0) {
        out += io.hermesh.android.MessageAction(L("Rewind to Here…")) { turnActions.rewind(turn, text, attachments) }
        out += io.hermesh.android.MessageAction(L("Fork from Here")) { turnActions.fork(turn, text, attachments) }
    }
    return out
}

/** The long-press menu of a message: Copy, who sent it when it isn't the owner, and when. */
fun copyMenu(context: android.content.Context, model: io.hermesh.android.AppModel, text: String, sent: Instant?, from: String?): List<MenuItem> {
    val out = mutableListOf<MenuItem>(MenuItem.Action(L("Copy"), "doc.on.doc") { copyText(context, text, model) })
    if (from != null) out += MenuItem.Action(L("Sent by %@", from), enabled = false) {}
    if (sent != null) out += MenuItem.Action(L("Sent %@", agoText(sent, model.now)), enabled = false) {}
    return out
}

/** Unified header above an agent-sent bubble (Scheme A): its grant's avatar (or neutral cpu icon) and name. */
@Composable
private fun AgentSenderHeader(from: PromptSender) {
    val p = colors
    Row(
        Modifier
            .clearAndSetSemantics { contentDescription = L("Sent by %@", from.name) }
            .testTag("prompt-sender"),
        horizontalArrangement = Arrangement.spacedBy(5.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (from.client != null) {
            GrantAvatar(from.client, 16.dp)
        } else {
            Box(Modifier.size(16.dp).background(p.fill2, CircleShape), contentAlignment = Alignment.Center) {
                Sym("cpu", 10.dp, color = p.secondaryLabel)
            }
        }
        T(from.name, style = Type.caption, color = p.secondaryLabel, maxLines = 1)
    }
}

@Composable
internal fun AttachmentView(att: AttachmentRef, all: List<AttachmentRef>, sessionID: String, machineID: String) {
    val model = LocalModel.current
    val p = colors
    val files = LocalSessionFiles.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val store = SessionAttachmentStore
    val name = fileBaseName(att.name)
    val loaded = store.pictures.containsKey(att.blobSha256)
    val picture = store.pictures[att.blobSha256]
    var opening by remember { mutableStateOf(false) }
    fun openPicture() {
        hideKeyboard()
        val pictures = all.filter(::isSessionImageAttachment)
        val target = files ?: model.sessionFiles.model(sessionID, model.api)
        target.lightbox = SessionLightboxPresentation(sessionID, machineID, "", pictures.map { LightboxItem.Attachment(it) }, pictures.indexOf(att).coerceAtLeast(0))
    }
    fun open() {
        hideKeyboard()
        // A page, Markdown, code or text: shown by the app, as a reply's file is (a tab of the side panel on a wide
        // screen, a page of its own on a narrow one); the rest by the app that previews it.
        if (attachmentOpensInApp(att)) {
            if (model.wide != null && sessionID.isNotEmpty()) {
                model.sessionFiles.model(sessionID, model.api).openTab("", att.name, attachment = att)
                model.menuRail = true
            } else {
                model.path = model.path + Route.SessionAttachment(sessionID, machineID, att)
            }
            return
        }
        if (opening) return
        opening = true
        scope.launch {
            store.previewFile(model.api, sessionID, machineID, att)?.let { previewFile(context, it, att.mimeType) }
            opening = false
        }
    }
    val unreadable = loaded && picture == null
    if (isSessionImageAttachment(att) && !unreadable) {
        Box(
            Modifier
                .size(72.dp)
                .clip(Rounded(12.dp))
                .tap(id = "prompt-attachment-$name", label = name) { openPicture() },
        ) {
            if (picture != null) {
                Image(picture, null, Modifier.size(72.dp), contentScale = ContentScale.Crop)
            } else {
                Box(Modifier.size(72.dp).background(p.fill2), contentAlignment = Alignment.Center) { MovingMark(14.dp, MarkMotion.WAIT) }
            }
        }
        LaunchedEffect(att.blobSha256) { store.loadPicture(model.api, sessionID, machineID, att) }
    } else {
        // A picture that could not be read still opens large: the viewer says why, and tries again.
        HerChip(name, busy = opening, modifier = Modifier.tap(id = "prompt-attachment-$name") { if (isSessionImageAttachment(att)) openPicture() else open() })
    }
}

/** Plain words with those the owner marked underlined in amber, and a quote's words brought here washed in yellow. */
fun markedWords(text: String, marks: List<String>, flash: String?, mark: Color, markLine: Color): AnnotatedString {
    if (marks.isEmpty() && flash == null) return AnnotatedString(text)
    val b = AnnotatedString.Builder(text)
    for ((words, flashing) in marks.map { it to false } + listOfNotNull(flash?.let { it to true })) {
        for (raw in words.split('\n')) {
            val line = raw.trim()
            if (line.isEmpty()) continue
            val at = text.indexOf(line)
            if (at < 0) continue
            val style = if (flashing) SpanStyle(background = Color(0xFFFFCC00).copy(alpha = 0.45f))
            else SpanStyle(background = mark, textDecoration = TextDecoration.Underline, color = Color.Unspecified)
            b.addStyle(style, at, at + line.length)
        }
    }
    return b.toAnnotatedString()
}

/**
 * Under the owner's message while it is not in the conversation: on its way (said once that takes 400 ms), waiting
 * for its machine to come back, or not sent and why, with what can be done.
 */
object PromptNote {
    sealed class Kind {
        data object Sending : Kind()
        data object Steered : Kind()
        class Waiting(val machine: String, val discard: () -> Unit) : Kind()
        class Refused(val why: String, val retry: () -> Unit, val edit: () -> Unit) : Kind()
    }
}

@Composable
fun PromptNote(kind: PromptNote.Kind) {
    val p = colors
    Styled(Type.caption, p.tertiaryLabel) {
        Row(Modifier.testTag("prompt-note"), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            when (kind) {
                PromptNote.Kind.Sending -> Delayed(true) { T(L("Sending…")) }
                PromptNote.Kind.Steered -> T(L("Joined this turn"))
                is PromptNote.Kind.Waiting -> {
                    T(L("Delivered when %@ is back", kind.machine))
                    T(L("Discard"), Modifier.tap(id = "prompt-discard", onClick = kind.discard), style = Type.caption.semibold, color = p.secondaryLabel)
                }
                is PromptNote.Kind.Refused -> {
                    Row(Modifier.weight(1f, fill = false), horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                        Sym("exclamationmark.triangle", 11.dp)
                        T(L("Not delivered: %@", kind.why), maxLines = 2)
                    }
                    T(L("Try Again"), Modifier.tap(id = "prompt-retry", onClick = kind.retry), style = Type.caption.semibold, color = p.secondaryLabel)
                    T(L("Edit"), Modifier.tap(id = "prompt-edit", onClick = kind.edit), style = Type.caption.semibold, color = p.secondaryLabel)
                }
            }
        }
    }
}

/** A file named in a message, as a small chip. */
@Composable
fun HerChip(name: String, busy: Boolean = false, modifier: Modifier = Modifier, remove: (() -> Unit)? = null) {
    val p = colors
    Row(
        modifier.widthIn(max = 220.dp).background(p.fill2, androidx.compose.foundation.shape.RoundedCornerShape(50)).padding(horizontal = 10.dp, vertical = 7.dp),
        horizontalArrangement = Arrangement.spacedBy(5.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (busy) MovingMark(12.dp, MarkMotion.WAIT) else Sym("doc", 13.dp, color = p.secondaryLabel)
        T(name, Modifier.weight(1f, fill = false), style = Type.footnote, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
        if (remove != null) Sym("xmark.circle.fill", 15.dp, Modifier.tap(label = L("Remove %@", name), onClick = remove), color = p.tertiaryLabel)
    }
}

/**
 * What a sent message quotes, at the top of the owner's bubble (docs/message-select-reply.md §4): a whole message
 * pointed at in one line (Her), words quoted in a panel, marks a panel each with what was written under the words, the
 * first two and how many more. A tap brings the quoted message into view.
 */
@Composable
fun QuotedInBubble(quotes: List<QuoteDraft>, name: String, wholeAsReply: Boolean = true, onBlue: Boolean = true, head: String? = null, show: (QuoteDraft) -> Unit) {
    val p = colors
    var all by remember { mutableStateOf(false) }
    val panel = if (onBlue) Color.White.copy(alpha = 0.16f) else p.fill2
    @Composable
    fun card(q: QuoteDraft, lines: Int) {
        val who = head ?: when {
            q.side -> L("Side Chat")
            !q.own && q.partial -> L("%@’s Words", name)
            q.own && q.partial -> L("Your Words")
            !q.own -> name
            else -> L("You")
        }
        Row(
            Modifier
                .fillMaxWidth()
                .height(IntrinsicSize.Min)
                .background(panel, Rounded(11.dp))
                .tap(id = "message-quote") { show(q) }
                .clearAndSetSemantics { contentDescription = "$who: ${q.text}" + if (q.note.isEmpty()) "" else ". ${q.note}" }
                .padding(horizontal = 8.dp, vertical = 6.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Box(Modifier.width(3.dp).fillMaxHeight().background(if (onBlue) Color.White.copy(alpha = 0.85f) else p.accent, Rounded(1.5.dp)))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                T(who, Modifier.alphaIf(true, 0.9f), style = Type.footnote.semibold)
                T("“${q.text}”", Modifier.alphaIf(true, 0.82f), style = Type.subheadline, maxLines = lines)
                if (q.note.isNotEmpty()) T(q.note, Modifier.padding(top = 1.dp), style = Type.body.medium)
            }
        }
    }
    Column(Modifier.padding(top = 0.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        val first = quotes.firstOrNull()
        if (!quotesAreMarks(quotes) && first != null) {
            if (!first.partial && wholeAsReply) {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .background(panel, Rounded(10.dp))
                        .tap(id = "her-quote") { show(first) }
                        .padding(horizontal = 8.dp, vertical = 4.dp),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Sym("arrowshape.turn.up.left", 13.dp)
                    T(if (first.own) L("You") else name, style = Type.subheadline.semibold)
                    T(first.text.replace("\n", " "), Modifier.alphaIf(true, 0.82f), style = Type.subheadline, maxLines = 1)
                }
            } else {
                card(first, 3)
            }
        } else {
            for (q in if (all) quotes else quotes.take(2)) card(q, 2)
            if (quotes.size > 2 && !all) {
                T(
                    L("%lld More Marked", quotes.size - 2),
                    Modifier.heightIn(min = 28.dp).tap(id = "message-quote-more") { all = true },
                    style = Type.subheadline.semibold.copy(textDecoration = TextDecoration.Underline),
                )
            }
        }
    }
}

/** A turn stopped on purpose, or a note of the same kind, centred in a quiet pill. */
@Composable
fun TurnNote(text: String) {
    Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
        T(
            text, Modifier.background(colors.fill, Rounded(14.dp)).padding(horizontal = 12.dp, vertical = 5.dp),
            style = Type.footnote, color = colors.secondaryLabel, align = TextAlign.Center,
        )
    }
}

/** Under a conversation whose last turn went well: a quiet line that says so. */
@Composable
fun DoneLine(text: String) {
    Row(Modifier.fillMaxWidth().padding(top = 5.dp), horizontalArrangement = Arrangement.spacedBy(5.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically) {
        Sym("checkmark", 12.dp, color = colors.secondaryLabel)
        T(text, style = Type.footnote, color = colors.secondaryLabel, align = TextAlign.Center)
    }
}

private val adviceResumes = setOf(
    FailureKind.FAILURE_KIND_RATE_LIMIT, FailureKind.FAILURE_KIND_PROVIDER_ERROR, FailureKind.FAILURE_KIND_NETWORK, FailureKind.FAILURE_KIND_CONTEXT_OVERFLOW,
    FailureKind.FAILURE_KIND_RESUME_REJECTED, FailureKind.FAILURE_KIND_AGENT_CRASHED, FailureKind.FAILURE_KIND_STALLED,
)

/** The session's failure at the end of its conversation: what went wrong, what to do, and the way on. */
@Composable
fun FailedView(
    session: Session,
    failure: Failure?,
    grant: String,
    agentID: String? = null,
    quotaRun: Run? = null,
    retry: (() -> Unit)? = null,
    retrying: Boolean = false,
    chooseProviderLabel: String = L("Try another Agent"),
    chooseProvider: (() -> Unit)? = null,
    switchFail: FailedWorkspaceSwitch? = null,
    stayOnBranch: (() -> Unit)? = null,
) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    val effectiveAgent = agentID ?: quotaRun?.modelSelection?.instanceId ?: session.agent
    val sw = switchFail?.let(::workspaceSwitchFailureCopy)
    val hasStay = sw != null && sw.stayLabel.isNotEmpty() && stayOnBranch != null
    val quotaReset = if (quotaRun != null && quotaRun.hasCompletedAt() && quotaRun.failure.retryAfterSeconds > 0) {
        val reset = Instant.ofEpochSecond(quotaRun.completedAt.seconds + quotaRun.failure.retryAfterSeconds)
        L("Expected quota reset: %@.", DateTimeFormatter.ofLocalizedDateTime(FormatStyle.MEDIUM, FormatStyle.SHORT).withZone(ZoneId.systemDefault()).format(reset))
    } else ""
    val advice = if (failure == null || failure.kind in adviceResumes) "" else failureAdvice(failure)
    val hints = when {
        sw != null -> listOf(sw.hint)
        failure?.kind == FailureKind.FAILURE_KIND_QUOTA -> listOf(L("Your changes are saved. You can continue here once the quota resets."), quotaReset)
        else -> listOf(advice, L("When %@ sends another message, it picks up from here; the earlier changes are all still there.", AgentLogo.name(grant)))
    }
    FailedCard(
        sw?.headline ?: failureHeadline(failure?.kind ?: FailureKind.FAILURE_KIND_UNSPECIFIED, agentTitle(effectiveAgent), failure),
        hints, failure?.message ?: session.error, Modifier.testTag("session-failed"),
    ) {
        if (sw != null && sw.stayLabel.isNotEmpty() && stayOnBranch != null) {
            T(sw.stayLabel, Modifier.tap(enabled = !retrying, id = "failure-stay-branch", onClick = stayOnBranch), style = Type.footnote.medium, color = p.accent)
        }
        if (retry != null) {
            Row(Modifier.tap(enabled = !retrying, id = "failure-retry", onClick = retry), horizontalArrangement = Arrangement.spacedBy(3.dp), verticalAlignment = Alignment.CenterVertically) {
                val c = if (hasStay) p.secondaryLabel else p.accent
                Sym("arrow.clockwise", 11.dp, color = c)
                T(L("Retry"), style = if (hasStay) Type.footnote else Type.footnote.medium, color = c)
            }
        }
        if (chooseProvider != null) T(chooseProviderLabel, Modifier.tap(id = "quota-continue", onClick = chooseProvider))
        if (session.isArchivable) {
            var archiving by remember { mutableStateOf(false) }
            T(L("Archive"), Modifier.tap { archiving = true })
            if (archiving) ArchiveDialogs(session, { archiving = false })
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun FailedCard(headline: String, hints: List<String>, message: String, modifier: Modifier = Modifier, actions: @Composable () -> Unit) {
    val p = colors
    var open by remember { mutableStateOf(false) }
    val turn by animateFloatAsState(if (open) 90f else 0f, tween(250), label = "details")
    Row(
        modifier
            .padding(top = 6.dp)
            .fillMaxWidth()
            .background(p.fill, Rounded(13.dp))
            .border(0.5.dp, p.separator, Rounded(13.dp))
            .padding(horizontal = 14.dp, vertical = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Sym("exclamationmark.circle", 17.dp, Modifier.padding(top = 1.dp), color = p.red)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            T(headline, style = Type.subheadline.semibold)
            for (h in hints.filter { it.isNotEmpty() }) T(h, style = Type.footnote, color = p.secondaryLabel)
            Styled(Type.footnote, p.secondaryLabel) {
                FlowRow(Modifier.padding(top = 6.dp), horizontalArrangement = Arrangement.spacedBy(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (message.isNotEmpty()) {
                        Row(Modifier.tap(id = "failure-details") { open = !open }, horizontalArrangement = Arrangement.spacedBy(3.dp), verticalAlignment = Alignment.CenterVertically) {
                            T(L("Details"))
                            Sym("chevron.right", 9.dp, Modifier.rotate(turn))
                        }
                    }
                    actions()
                }
            }
            AnimatedVisibility(open) { RawMessage(message, Modifier.padding(top = 4.dp)) }
        }
    }
}

@Composable
fun FailLine(title: String, message: String) {
    val p = colors
    var open by remember { mutableStateOf(false) }
    val turn by animateFloatAsState(if (open) 90f else 0f, tween(250), label = "fail")
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Row(
            Modifier.tap { if (message.isNotEmpty()) open = !open },
            horizontalArrangement = Arrangement.spacedBy(7.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym("exclamationmark.circle", 14.dp, color = p.red)
            T(title, Modifier.weight(1f, fill = false), style = Type.footnote, color = p.red)
            if (message.isNotEmpty()) Sym("chevron.right", 9.dp, Modifier.rotate(turn), color = p.red)
        }
        AnimatedVisibility(open) { RawMessage(message, Modifier.padding(start = 21.dp)) }
    }
}

@Composable
private fun RawMessage(text: String, modifier: Modifier = Modifier) {
    val p = colors
    SelectionContainer(
        modifier
            .fillMaxWidth()
            .background(p.code, Rounded(8.dp))
            .border(0.5.dp, p.separator, Rounded(8.dp))
            .padding(horizontal = 10.dp, vertical = 8.dp),
    ) {
        T(text, style = Type.caption.monospaced, color = p.secondaryLabel)
    }
}

/** A quiet Copy button at the foot of a finished turn's reply, aligned with the first character above it. */
@Composable
fun ReplyCopyButton(text: String) {
    val model = LocalModel.current
    val p = colors
    val context = LocalContext.current
    var copied by remember { mutableStateOf(false) }
    LaunchedEffect(copied) {
        if (copied) {
            delay(1500)
            copied = false
        }
    }
    Box(
        Modifier
            .offset(x = (-7).dp)
            .size(30.dp, 28.dp)
            .tap(id = "reply-copy", label = if (copied) L("Copied") else L("Copy Reply")) {
                copyText(context, text, model)
                copied = true
            },
        contentAlignment = Alignment.Center,
    ) {
        Sym(if (copied) "checkmark" else "doc.on.doc", 15.dp, color = if (copied) p.green else p.tertiaryLabel)
    }
}

/** An agent's words in the conversation: selectable in place once settled. */
@Composable
private fun AgentWords(seq: Long, text: String, live: Boolean) {
    val quoting = LocalSessionQuoting.current
    CompositionLocalProvider(
        LocalMessageMarks provides (quoting?.marks?.get(seq) ?: emptyList()),
        LocalMessageFlash provides quoting?.flash?.takeIf { it.seq == seq }?.text,
    ) {
        if (live) {
            StreamingMarkdownText(text, true, Modifier.fillMaxWidth())
        } else {
            SelectableMessage(text, own = false, seq = seq) { StreamingMarkdownText(text, false, Modifier.fillMaxWidth()) }
        }
    }
}

/** A message's words, selectable where they are, Copy (and Reply and 标记 where the page quotes) on what is selected. */
@Composable
fun SelectableMessage(text: String, own: Boolean, seq: Long, content: @Composable () -> Unit) {
    val quoting = LocalSessionQuoting.current
    val ref = quoting?.takeIf { it.canQuote }?.itemID?.invoke(seq)
    if (quoting == null || ref == null) {
        SelectionContainer { content() }
        return
    }
    val context = LocalContext.current
    val model = LocalModel.current
    io.hermesh.android.QuotingSelection(
        whole = text,
        reply = { words, partial -> quoting.reply(QuoteDraft(ref = ref, own = own, text = words, partial = partial)) },
        mark = { words, partial -> quoting.mark(QuoteDraft(ref = ref, own = own, text = words, partial = partial, mark = true)) },
        aside = if (quoting.canAskAside) ({ words, partial -> quoting.aside(QuoteDraft(ref = ref, own = own, text = words, partial = partial)) }) else null,
        message = listOf(
            io.hermesh.android.MessageAction(L("Reply to Whole Message")) { quoting.reply(QuoteDraft(ref = ref, own = own, text = text, partial = false)) },
            io.hermesh.android.MessageAction(L("Copy Whole Message")) { copyText(context, text, model) },
        ),
        content = content,
    )
}

// Explicit deliverables & cardless reply change footnote (docs/session-changes.md §2)

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ReplyDeliverablesStack(sessionID: String, machineID: String, runID: String, items: List<ReplyDeliverable>, changedPaths: List<String>?) {
    val model = LocalModel.current
    val files = LocalSessionFiles.current
    LaunchedEffect(runID, items.joinToString("\u0000") { it.path }) { files?.want(runID, items.map { it.path }) }
    files ?: return
    val shown = items.mapNotNull { d ->
        val info = files.info(runID, d.path)
        if (info == null || info.kind != FileRefKind.FILE_REF_KIND_FILE) return@mapNotNull null
        val path = info.path.ifEmpty { d.path }
        if (d.kind == DeliverableKind.Md && !path.startsWith("/") && changedPaths != null && changedPaths.none { sameImagePath(it, path) }) return@mapNotNull null
        d to info
    }
    if (shown.isEmpty()) return
    FlowRow(
        Modifier.fillMaxWidth().padding(top = 3.dp).testTag("reply-deliverables"),
        horizontalArrangement = Arrangement.spacedBy(7.dp),
        verticalArrangement = Arrangement.spacedBy(7.dp),
    ) {
        for ((d, info) in shown) DeliverablePill(sessionID, runID, d, info)
    }
}

@Composable
private fun DeliverablePill(sessionID: String, runID: String, item: ReplyDeliverable, info: ResolvedFile) {
    val model = LocalModel.current
    val files = LocalSessionFiles.current
    val p = colors
    val path = info.path.ifEmpty { item.path }
    val label = deliverableLabel(path, info.title)
    Row(
        Modifier
            .shadow(1.5.dp, Rounded(10.dp), ambientColor = p.settledAnswerShadow, spotColor = p.settledAnswerShadow)
            .background(p.settledAnswer, Rounded(10.dp))
            .border(0.5.dp, p.settledAnswerBorder, Rounded(10.dp))
            .tap(id = "reply-deliverable-${fileBaseName(path)}") {
                hideKeyboard()
                if (model.wide != null) {
                    (files ?: model.sessionFiles.model(sessionID, model.api)).openTab(runID, path, pageTitle = info.title)
                    model.menuRail = true
                } else {
                    model.path = model.path + Route.SessionFile(sessionID, runID, path, 0, 0)
                }
            }
            .padding(start = 6.5.dp, end = 11.5.dp, top = 5.5.dp, bottom = 5.5.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        DeliverableIconWell(item.kind, path)
        T(
            label.text, Modifier.padding(vertical = 1.5.dp),
            style = if (label.mono) TextStyle(fontSize = 12.5.sp, lineHeight = 17.sp).medium.monospaced else TextStyle(fontSize = 13.5.sp, lineHeight = 18.sp).medium,
            color = p.label, maxLines = 2,
        )
    }
}

@Composable
private fun DeliverableIconWell(kind: DeliverableKind, name: String) {
    val dark = colors.dark
    val tint = when (kind) {
        DeliverableKind.Html -> if (dark) Color(0.97f, 0.55f, 0.27f) else Color(0.83f, 0.35f, 0.06f)
        DeliverableKind.Md -> if (dark) Color(0.47f, 0.72f, 1.0f) else Color(0.18f, 0.41f, 0.77f)
        DeliverableKind.Pdf -> if (dark) Color(0.94f, 0.42f, 0.45f) else Color(0.81f, 0.20f, 0.24f)
        DeliverableKind.Office, DeliverableKind.Media -> if (dark) Color(0.71f, 0.54f, 0.95f) else Color(0.49f, 0.27f, 0.77f)
    }
    Box(Modifier.size(22.dp).background(tint.copy(alpha = if (dark) 0.14f else 0.11f), Rounded(6.dp)), contentAlignment = Alignment.Center) {
        SessionFileIcon(name, size = 14.dp)
    }
}

/** A plan review the owner (or one of their agents) settled, as a quiet receipt in the conversation. */
@Composable
fun SettledPlanReviewCard(title: String, approved: Boolean, by: String) {
    val model = LocalModel.current
    val p = colors
    val actor = if (by.isEmpty() || by == "owner") null else AgentLogo.name(model.clientLabel(by))
    Row(
        Modifier
            .fillMaxWidth()
            .background(p.fill, Rounded(14.dp))
            .border(0.5.dp, p.separator, Rounded(14.dp))
            .padding(horizontal = 12.dp, vertical = 10.dp)
            .testTag("settled-plan-review"),
        horizontalArrangement = Arrangement.spacedBy(9.dp),
    ) {
        if (approved) {
            Box(
                Modifier.padding(top = 1.5.dp).size(18.dp).background(p.green.copy(alpha = 0.15f), CircleShape).border(0.5.dp, p.green.copy(alpha = 0.3f), CircleShape),
                contentAlignment = Alignment.Center,
            ) { Sym("checkmark", 10.dp, color = p.green) }
        } else {
            Box(Modifier.padding(top = 1.5.dp).size(18.dp).background(p.fill2, CircleShape), contentAlignment = Alignment.Center) {
                Sym("pencil", 10.dp, color = p.secondaryLabel)
            }
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            when {
                approved && actor != null -> T(L("%@ approved the plan", actor), style = Type.footnote.medium)
                approved -> Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    T(L("Plan approved"), style = Type.footnote.medium)
                    T("·", style = Type.footnote, color = p.tertiaryLabel)
                    T(L("Starting code"), style = Type.footnote, color = p.secondaryLabel)
                }
                actor != null -> T(L("%@ requested plan changes", actor), style = Type.footnote.medium, color = p.secondaryLabel)
                else -> T(L("Plan revision requested"), style = Type.footnote.medium, color = p.secondaryLabel)
            }
            if (title.isNotEmpty()) T(title, style = Type.footnote, color = p.secondaryLabel)
        }
    }
}

/** Where a session moved to another environment: a hairline with the move, and local files it left behind. */
@Composable
fun EnvironmentMigrationDivider(row: EnvironmentMigrationRow, sessionID: String) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    var syncing by remember { mutableStateOf(false) }
    var synced by remember { mutableStateOf(false) }
    val info = row.info
    val fromName = info.fromMachineName.ifEmpty { info.fromMachineId }
    val toName = info.toMachineName.ifEmpty { info.toMachineId }
    val switchedAgent = info.toAgent.isNotEmpty() && info.fromAgent != info.toAgent
    val ignored = info.skippedIgnoredFilesList
    Column(Modifier.padding(vertical = 4.dp).testTag("environment-migration-divider"), verticalArrangement = Arrangement.spacedBy(4.dp), horizontalAlignment = Alignment.CenterHorizontally) {
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.weight(1f).height(0.5.dp).background(p.separator))
            T(
                L("Moved from “%@” to “%@”", fromName, toName) + if (switchedAgent) " " + L("· %@", agentTitle(info.toAgent)) else "",
                style = Type.caption, color = p.secondaryLabel, maxLines = 1,
            )
            Box(Modifier.weight(1f).height(0.5.dp).background(p.separator))
        }
        if (ignored.isNotEmpty()) {
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                if (synced || info.ignoredFilesSynced) {
                    T(L("Synced local files"), style = Type.caption2, color = p.tertiaryLabel)
                } else {
                    T(L("Not synced: %@", ignored.joinToString(", ")), Modifier.weight(1f, fill = false), style = Type.caption2, color = p.tertiaryLabel, maxLines = 1)
                    T(
                        if (syncing) L("Syncing…") else L("Sync now"),
                        Modifier.tap(enabled = !syncing) {
                            val api = model.api ?: return@tap
                            syncing = true
                            scope.launch {
                                try {
                                    api.syncMigrationIgnoredFiles(
                                        SyncMigrationIgnoredFilesRequest.newBuilder().setMachineId(info.toMachineId).setSessionId(sessionID)
                                            .setFromMachineId(info.fromMachineId).setFromSessionId(info.fromSessionId).addAllPaths(ignored).build(),
                                    )
                                    synced = true
                                } catch (e: kotlinx.coroutines.CancellationException) {
                                    throw e
                                } catch (e: Exception) {
                                    model.report(e)
                                } finally {
                                    syncing = false
                                }
                            }
                        },
                        style = Type.caption2, color = p.accent,
                    )
                }
            }
        }
    }
}
