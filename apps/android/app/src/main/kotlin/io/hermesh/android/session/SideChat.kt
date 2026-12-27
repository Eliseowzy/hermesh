@file:Suppress("TooGenericExceptionCaught") // a call that fails in any way says why on the page, as the share panel does

package io.hermesh.android.session

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import hermesh.session.v1.SessionOuterClass.AttachmentRef
import hermesh.session.v1.SessionOuterClass.DispatchMessageRequest
import hermesh.session.v1.SessionOuterClass.ForkSessionRequest
import hermesh.session.v1.SessionOuterClass.ModelSelection
import hermesh.session.v1.SessionOuterClass.ProviderInstance
import hermesh.session.v1.SessionOuterClass.SessionProjection
import hermesh.session.v1.SessionOuterClass.SessionStatus
import io.hermesh.android.AppAPI
import io.hermesh.android.AppModel
import io.hermesh.android.Haptic
import io.hermesh.android.LocalModel
import io.hermesh.android.QuoteDraft
import io.hermesh.android.QuotesAbove
import io.hermesh.android.Root
import io.hermesh.android.delete
import io.hermesh.android.dispatchMessage
import io.hermesh.android.forkSession
import io.hermesh.android.getSession
import io.hermesh.android.hideKeyboard
import io.hermesh.android.interrupt
import io.hermesh.android.markSeen
import io.hermesh.android.openSideChat
import io.hermesh.android.subscribeSessionBatched
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.ToastView
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.menuGroups
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import io.hermesh.sessions.ComposerDraft
import io.hermesh.sessions.ComposerDraftStore
import io.hermesh.sessions.Session
import io.hermesh.sessions.Step
import io.hermesh.sessions.TranscriptItem
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.applySessionEventBatch
import io.hermesh.sessions.dateOf
import io.hermesh.sessions.failureAdvice
import io.hermesh.sessions.failureHeadline
import io.hermesh.sessions.finishedTurns
import io.hermesh.sessions.liveReasoningText
import io.hermesh.sessions.mergeSessionProjectionPage
import io.hermesh.sessions.sessionFailure
import io.hermesh.sessions.sessionFocusText
import io.hermesh.sessions.transcriptItemSeq
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.util.UUID

// A session's side chat (docs/side-chat.md §10), a port of SideChatPanel.swift: questions asked beside the session,
// answered by an agent that knows how far it is and only reads. A sheet over the session, drawn with its own rows.

/**
 * What this phone keeps of a session's side chat: what the next question quotes, the model chosen, questions on their
 * way, and the conversation as last read. The conversation itself is its machine's.
 */
@Stable
class SideChatState private constructor(private val mainID: String) {
    data class Sent(val id: String, val text: String, val attachments: List<AttachmentRef>, val quotes: List<QuoteDraft>, val run: String = "")

    companion object {
        private const val PAGE = 80
        private val all = HashMap<String, SideChatState>()

        fun of(mainID: String) = all.getOrPut(mainID) { SideChatState(mainID) }
    }

    /** The session it is beside. */
    var main by mutableStateOf(Session.getDefaultInstance())
        private set
    var providers by mutableStateOf(emptyList<ProviderInstance>())
    var projectAgents by mutableStateOf(emptyList<String>())
    var quotes by mutableStateOf(emptyList<QuoteDraft>())

    /** Chosen here for the next question. */
    var selection by mutableStateOf<ModelSelection?>(null)
    var sent by mutableStateOf(emptyList<Sent>())
        private set

    /** Its box is to have the keyboard once it shows. */
    var keyboard by mutableStateOf(false)
    var projection by mutableStateOf<SessionProjection?>(null)
        private set
    var following by mutableStateOf(false)
        private set

    /** A question asked from the session's box that could not be sent, to go in this one. */
    var unsent by mutableStateOf("")

    /** What went wrong while its sheet is up, which may cover the app's own alert. */
    var problem by mutableStateOf<String?>(null)
    var covering = false

    /** Its session, from this phone opening it until the session it is beside tells of it. */
    private var opened by mutableStateOf("")
    val quoting = SessionQuoting().apply {
        sideChat = true
        itemID = { row -> transcriptItemSeq(row)?.let { seq -> projection?.itemsList?.firstOrNull { it.seq == seq }?.itemId } }
    }
    var close: () -> Unit = {}
    private var last: Job? = null
    private var follows = 0
    private var loadingEarlier = false

    val id: String get() = main.sideChat.sessionId.ifEmpty { opened }
    val draftKey: String get() = ComposerDraftStore.key("$mainID:side")

    /** Once the session tells of a side chat, what it says is what there is: none, when another device cleared it. */
    fun beside(session: Session) {
        main = session
        if (session.hasSideChat()) opened = "" else if (opened.isEmpty()) projection = null
    }

    /** Cleared: the next question starts a new one. */
    fun forget() {
        opened = ""
        main = main.toBuilder().clearSideChat().build()
        projection = null
        sent = emptyList()
        quotes = emptyList()
        selection = null
    }

    /**
     * Asks, in the side chat the first question makes. Questions go out one after another; one that could not be sent
     * is no longer shown as sent, and failed hears why.
     */
    fun ask(text: String, attachments: List<AttachmentRef>, api: AppAPI, scope: CoroutineScope, failed: (Exception) -> Unit) {
        val q = Sent(UUID.randomUUID().toString(), text, attachments, quotes)
        quotes = emptyList()
        sent = sent + q
        val before = last
        last = scope.launch {
            before?.join()
            try {
                if (id.isEmpty()) opened = api.openSideChat(mainID).sessionId
                val r = DispatchMessageRequest.newBuilder().setCommandId(UUID.randomUUID().toString()).setSessionId(id).setText(q.text)
                    .addAllAttachments(q.attachments).addAllQuotes(q.quotes.map { it.messageQuote })
                selection?.let { r.setModelSelection(it) }
                val run = api.dispatchMessage(r.build()).run.runId
                sent = sent.map { if (it.id == q.id) it.copy(run = run) else it }
                settle()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                sent = sent.filterNot { it.id == q.id }
                if (quotes.isEmpty()) quotes = q.quotes
                failed(e)
            }
        }
    }

    fun report(e: Throwable, model: AppModel) {
        if (covering) problem = (e as? APIError)?.message ?: e.message ?: e.toString() else model.report(e)
    }

    /** Those the conversation has by now are not shown twice. */
    private fun settle() {
        val runs = projection?.runsList?.mapTo(HashSet()) { it.runId } ?: return
        if (sent.any { it.run in runs }) sent = sent.filterNot { it.run in runs }
    }

    /** Follows the conversation while it is on screen. */
    suspend fun follow(side: String, api: AppAPI) {
        var failures = 0
        // Its sheet closed and opened again: the one before may end after this one follows.
        val mine = ++follows
        try {
            while (true) {
                try {
                    val first = api.getSession(side, compact = true, itemLimit = PAGE)
                    val same = projection?.takeIf { it.session.sessionId == side }
                    if (!first.fromCache || same == null) {
                        projection = mergeSessionProjectionPage(same, first.projection, 0).projection
                        settle()
                    }
                    if (first.fromCache) throw APIError("unavailable", "waiting for session from machine")
                    following = true
                    api.subscribeSessionBatched(side, afterSeq = projection?.session?.progress?.lastEventSeq ?: 0).collect { batch ->
                        failures = 0
                        projection = applySessionEventBatch(batch, projection)
                        settle()
                        // As the session's page: drawn a dozen times a second, not at every token.
                        delay(SessionPageState.STREAM_PACE_MS)
                    }
                } catch (e: CancellationException) {
                    throw e
                } catch (e: APIError) {
                    if (e.code == "not_found") return // Cleared, here or on another device.
                } catch (_: Exception) {
                }
                following = false
                failures += 1
                delay(1000L * minOf(30, 1 shl minOf(5, failures - 1)))
            }
        } finally {
            if (mine == follows) following = false
        }
    }

    suspend fun earlier(api: AppAPI) {
        val p = projection ?: return
        val first = p.itemsList.firstOrNull()?.seq ?: return
        if (loadingEarlier || !p.hasEarlierItems) return
        loadingEarlier = true
        try {
            val res = api.getSession(p.session.sessionId, compact = true, itemLimit = PAGE, beforeItemSeq = first)
            if (projection?.itemsList?.firstOrNull()?.seq == first) projection = mergeSessionProjectionPage(projection, res.projection, first).projection
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
        } finally {
            loadingEarlier = false
        }
    }
}

@Composable
fun ColumnScope.SideChatPanel(side: SideChatState, shown: Boolean) {
    val model = LocalModel.current
    val p = colors
    val main = side.main
    val session = side.projection?.session
    val archived = main.status == SessionStatus.SESSION_STATUS_ARCHIVED
    val machine = model.machines.firstOrNull { it.machineId == main.machineId }
    val reachable = machine != null && (machine.local || (model.status.relayConnected && machine.online && machine.unreachable.isEmpty()))
    val running = session?.status in working
    val asked = main.sideChat.turnCount > 0 || (side.projection?.itemsCount ?: 0) > 0
    var draft by remember(side) { mutableStateOf(model.drafts.draft(side.draftKey).text) }
    fun write(text: String) {
        draft = text
        model.drafts.save(ComposerDraft(text), side.draftKey)
    }
    DisposableEffect(side, shown) {
        side.covering = shown
        onDispose { side.covering = false }
    }
    LaunchedEffect(side.problem) { if (side.problem != null) Haptic.ERROR.play() }
    side.problem?.let { Alert(L("Something went wrong"), it, dismiss = { side.problem = null }) }
    LaunchedEffect(side.unsent) {
        if (side.unsent.isNotEmpty() && draft.isEmpty()) write(side.unsent)
        side.unsent = ""
    }
    var spoken by remember(side) { mutableIntStateOf(0) }
    val focusManager = LocalFocusManager.current

    fun ask(text: String) {
        val api = model.api ?: return
        if (text.isEmpty() && side.quotes.isEmpty()) return
        if (text == draft.trim()) write("")
        focusManager.clearFocus()
        hideKeyboard()
        spoken += 1
        side.ask(text.ifEmpty { L("Explain this part.") }, emptyList(), api, model.scope) { e ->
            side.report(e, model)
            if (model.drafts.draft(side.draftKey).text.isEmpty()) write(text)
        }
    }

    LaunchedEffect(side.id, model.isBackgroundPaused, shown) {
        val api = model.api ?: return@LaunchedEffect
        if (shown && side.id.isNotEmpty() && !model.isBackgroundPaused) side.follow(side.id, api)
    }
    val active = sceneActive()
    LaunchedEffect(session?.finishedTurns, active, shown) {
        if (shown && active && session != null && session.finishedTurns > main.sideChat.seenTurns) {
            runCatching { model.api?.markSeen(session.sessionId, session.finishedTurns) }
        }
    }

    Header(side, archived, asked)
    // Over the session, which it hides: what that waits for is said here.
    if (main.status == SessionStatus.SESSION_STATUS_WAITING_INPUT && main.pendingRequestId.isNotEmpty()) {
        Row(
            Modifier.padding(start = 14.dp, end = 14.dp, bottom = 6.dp).fillMaxWidth().heightIn(min = 44.dp)
                .background(p.orange.copy(alpha = 0.14f), Rounded(14.dp)).tap(id = "side-main-waits") { side.close() }.padding(horizontal = 14.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym("exclamationmark.triangle.fill", 15.dp, color = p.orange)
            T(L("The main chat is waiting for you"), Modifier.weight(1f), style = Type.subheadline, color = p.orange)
            Sym("chevron.right", 11.dp, color = p.orange)
        }
    }
    Box(Modifier.weight(1f).fillMaxWidth()) {
        Conversation(side, machine != null && reachable && (side.following || side.id.isEmpty()), running, spoken) {
            Blank(asked, choices = side.quotes.isEmpty() && !archived, enabled = reachable, ::ask)
        }
        // Said here while this covers the page's own.
        model.toast?.let { t -> Box(Modifier.align(Alignment.BottomCenter).padding(bottom = 8.dp)) { ToastView(t) { model.toast = null } } }
    }
    if (!archived) Box(Modifier.imePadding().padding(bottom = 4.dp)) { SideComposer(side, draft, ::write, reachable, running, asked, ::ask) }
}

private val working = setOf(SessionStatus.SESSION_STATUS_QUEUED, SessionStatus.SESSION_STATUS_PREPARING, SessionStatus.SESSION_STATUS_RUNNING)

/** Its name and how the session it is beside is, ⋯ and Close. */
@Composable
private fun Header(side: SideChatState, archived: Boolean, asked: Boolean) {
    val model = LocalModel.current
    var clearing by remember { mutableStateOf(false) }
    fun act(work: suspend (AppAPI) -> Unit) {
        val api = model.api ?: return
        if (side.id.isEmpty()) return
        model.scope.launch {
            try {
                work(api)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                side.report(e, model)
            }
        }
    }
    val promote = MenuItem.Action(L("Turn into a Session"), "arrow.up.right.square", id = "side-promote") {
        act { api ->
            val s = api.forkSession(ForkSessionRequest.newBuilder().setSourceSessionId(side.id).build()).session
            side.close()
            model.noteStarted(s)
            model.open(Root.Session(s.sessionId))
            model.show(L("Turned into a session"))
        }
    }
    val clear = MenuItem.Action(L("Clear Side Chat"), "trash", destructive = true, id = "side-clear") { clearing = true }
    Box(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 16.dp, bottom = 6.dp).height(44.dp)) {
        PullDownMenu({ menuGroups(if (archived) emptyList() else listOf(promote), listOf(clear)) }, Modifier.align(Alignment.CenterStart)) { open ->
            BarButton("ellipsis", L("Side Chat Menu"), "side-more", enabled = asked, onClick = open)
        }
        Column(Modifier.align(Alignment.Center), horizontalAlignment = Alignment.CenterHorizontally) {
            T(L("Side Chat"), Modifier.semantics { heading() }, style = Type.subheadline.semibold, maxLines = 1)
            val status = when (side.main.status) {
                in working -> L("The main chat is working")
                SessionStatus.SESSION_STATUS_WAITING_INPUT -> L("The main chat is waiting for you")
                else -> L("The main chat is done")
            }
            T(status, Modifier.testTag("side-main-status"), style = Type.caption2, color = colors.secondaryLabel, maxLines = 1)
        }
        Box(Modifier.align(Alignment.CenterEnd)) { BarButton("xmark", L("Close"), "side-close") { side.close() } }
    }
    if (clearing) {
        Alert(
            L("Clear this side chat?"),
            L("Its questions and answers are deleted and can’t be restored. The main conversation isn’t affected."),
            dismiss = { clearing = false },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Clear Side Chat"), AlertButton.Role.DESTRUCTIVE, id = "side-clear-confirm") {
                    act { api ->
                        api.delete(side.id)
                        side.forget()
                    }
                },
            ),
        )
    }
}

/** The questions and answers, from their end up, as the session's own conversation. */
@Composable
private fun Conversation(side: SideChatState, linkUp: Boolean, running: Boolean, spoken: Int, blank: @Composable () -> Unit) {
    val model = LocalModel.current
    val main = side.main
    val session = side.projection?.session
    val memo = SessionRenderCache.resolve(side.projection, side.id, running)
    val files = model.sessionFiles.model(main.sessionId, model.api)
    val machine = model.machines.firstOrNull { it.machineId == main.machineId }
    val list = rememberLazyListState()
    var atEnd by remember { mutableStateOf(true) }
    val threshold = with(LocalDensity.current) { 64.dp.toPx() }
    LaunchedEffect(list) {
        snapshotFlow { list.isScrollInProgress to (list.firstVisibleItemIndex == 0 && list.firstVisibleItemScrollOffset <= threshold) }
            .collect { (scrolling, near) -> if (scrolling) atEnd = near else if (near) atEnd = true }
    }
    LaunchedEffect(spoken) {
        if (spoken > 0) {
            atEnd = true
            list.scrollToItem(0)
        }
    }
    val steps = memo.steps
    LaunchedEffect(steps.size, steps.lastOrNull()?.id, side.sent.size, running) { if (atEnd && !list.isScrollInProgress) list.requestScrollToItem(0) }
    val nearTop by remember(list) { derivedStateOf { list.layoutInfo.let { i -> (i.visibleItemsInfo.lastOrNull()?.index ?: 0) >= i.totalItemsCount - 4 } } }
    LaunchedEffect(nearTop, side.projection?.hasEarlierItems) { if (nearTop) model.api?.let { side.earlier(it) } }

    val system = LocalUriHandler.current
    // Its files are the session's: opened over the session, where this would hide them.
    val links = remember(side, main.sessionId, main.machineId, files, system) {
        val open = sessionLinks(model, files, main.sessionId, main.machineId, system)
        object : UriHandler {
            override fun openUri(uri: String) {
                side.close()
                open.openUri(uri)
            }
        }
    }
    CompositionLocalProvider(LocalUriHandler provides links, LocalSessionFiles provides files, LocalSessionQuoting provides side.quoting) {
        LazyColumn(
            Modifier.fillMaxWidth().testTag("side-conversation"),
            state = list,
            reverseLayout = true,
            verticalArrangement = Arrangement.spacedBy(13.dp, Alignment.Top),
            contentPadding = PaddingValues(start = 20.dp, end = 20.dp, top = 13.dp, bottom = 21.dp),
        ) {
            session?.let(::sessionFailure)?.let { f ->
                item("failed") { FailedCard(failureHeadline(f.kind, agentTitle(session.agent), f), listOf(failureAdvice(f)), f.message) {} }
            }
            item("connection") { ConnectionLine(machine, linkUp, work(side, running)) }
            for (q in side.sent.asReversed()) item("sent-${q.id}") {
                PromptBubble(q.text, null, attachments = q.attachments, sessionID = side.id, machineID = main.machineId, faded = true, quotes = q.quotes.map { it.messageQuote })
            }
            if (session != null) items(steps.size, key = { steps[steps.size - 1 - it].id }) { n ->
                val i = steps.size - 1 - n
                Box(Modifier.fillMaxWidth()) {
                    StepView(ofNow(steps[i]), session, memo.previousTurns.getOrNull(i), steps[i].id in memo.writing, memo.replies[steps[i].id])
                }
            }
            if (steps.isEmpty() && side.sent.isEmpty()) item("blank") { blank() }
        }
    }
}

/** Its files are the session's, as they are now: a side chat changes none, and has no versions of its own. */
private fun ofNow(step: Step): Step {
    val item = (step as? Step.Item)?.item as? TranscriptItem.Agent ?: return step
    return Step.Item(item.copy(runId = ""))
}

private fun work(side: SideChatState, running: Boolean): SessionWorkStatus? {
    if (!running && side.sent.isEmpty()) return null
    val p = side.projection
    val run = p?.runsList?.firstOrNull { it.runId == p.session.activeRunId }
    return SessionWorkStatus(sessionFocusText(p) ?: L("Working…"), since = run?.let { dateOf(it.startedAt, it.hasStartedAt()) }, thinkingText = liveReasoningText(p))
}

/** Before the first question: what a side chat is, and what may be asked. */
@Composable
private fun Blank(asked: Boolean, choices: Boolean, enabled: Boolean, ask: (String) -> Unit) {
    if (asked) {
        Box(Modifier.fillMaxWidth().padding(vertical = 60.dp), contentAlignment = Alignment.Center) { ActivityIndicator() }
        return
    }
    Column(Modifier.fillMaxWidth().padding(top = 28.dp).testTag("side-blank"), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        T(L("Ask anything without interrupting"), style = Type.title3.semibold)
        T(
            L("The side chat knows where the main conversation stands and can read the project’s files, but it changes nothing."),
            Modifier.padding(bottom = 6.dp), style = Type.subheadline, color = colors.secondaryLabel,
        )
        if (choices) for (q in listOf(L("How far along is it now?"), L("What has changed so far?"), L("Anything missed or risky?"))) {
            Box(
                Modifier.heightIn(min = 44.dp).background(colors.fill, Rounded(13.dp)).tap(enabled = enabled) { ask(q) }.padding(horizontal = 14.dp),
                contentAlignment = Alignment.CenterStart,
            ) { T(q, style = Type.subheadline) }
        }
    }
}

@Composable
private fun SideComposer(side: SideChatState, draft: String, write: (String) -> Unit, reachable: Boolean, running: Boolean, asked: Boolean, ask: (String) -> Unit) {
    val model = LocalModel.current
    val p = colors
    val main = side.main
    val focus = remember { FocusRequester() }
    LaunchedEffect(side.keyboard) {
        if (side.keyboard) {
            delay(350) // Once the sheet is up.
            side.keyboard = false
            runCatching { focus.requestFocus() }
        }
    }
    var picking by remember { mutableStateOf(false) }
    var stopping by remember { mutableStateOf("") }
    val session = side.projection?.session
    val selection = side.selection ?: if (session?.hasModelSelection() == true) session.modelSelection else main.modelSelection
    val ready = reachable && (draft.isNotBlank() || side.quotes.isNotEmpty())
    val placeholder = when {
        !reachable -> L("%@ is offline, so you can’t ask right now", model.machineName(main.machineId))
        side.quotes.isNotEmpty() -> L("What about this part?")
        asked -> L("Ask more…")
        else -> L("Ask something…")
    }
    Column(Modifier.padding(horizontal = 12.dp).fillMaxWidth().glass(Rounded(24.dp)).padding(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (side.quotes.isNotEmpty()) Box(Modifier.padding(end = 4.dp)) {
            QuotesAbove(side.quotes, { side.quotes = it }, "", wholeAsReply = false, head = L("From the main chat")) {}
        }
        BasicTextField(
            draft, write,
            Modifier.fillMaxWidth().padding(start = 10.dp).heightIn(min = 36.dp).focusRequester(focus).testTag("side-composer"),
            textStyle = Type.body.copy(color = p.label),
            cursorBrush = SolidColor(p.accent),
            maxLines = 6,
            decorationBox = { inner ->
                Box(Modifier.padding(vertical = 8.dp)) {
                    if (draft.isEmpty()) T(placeholder, style = Type.body, color = p.tertiaryLabel, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    inner()
                }
            },
        )
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            Row(
                Modifier.height(36.dp).background(p.fill2, Capsule).tap(id = "side-model") {
                    hideKeyboard()
                    picking = true
                }.padding(horizontal = 11.dp),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                AgentLogo(selection.instanceId, 16.dp)
                T(modelTitle(side.providers, selection), Modifier.widthIn(max = 150.dp), style = Type.subheadline, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Sym("chevron.down", 10.dp, color = p.tertiaryLabel)
            }
            Spacer(Modifier.weight(1f))
            if (running) {
                Box(
                    Modifier.size(36.dp).background(p.fill2, CircleShape).tap(id = "side-stop", label = L("Stop")) {
                        // Asked again of the same turn, it is made to stop.
                        val run = session?.activeRunId.orEmpty()
                        val force = run.isNotEmpty() && stopping == run
                        stopping = run
                        model.scope.launch { runCatching { model.api?.interrupt(side.id, force = force) } }
                    },
                    contentAlignment = Alignment.Center,
                ) { Sym("stop.fill", 13.dp, color = p.label) }
            }
            Box(
                Modifier.size(36.dp).alpha(if (ready) 1f else 0.4f).background(p.accent, CircleShape).tap(enabled = ready, id = "side-send", label = L("Send")) { ask(draft.trim()) },
                contentAlignment = Alignment.Center,
            ) { Sym("arrow.up", 17.dp, color = Color.White) }
        }
    }
    PresentedSheet(picking, { picking = false }, id = "side-model-sheet") {
        ModelSheet(
            side.providers.filter { it.capabilities.sideChat }, selection, projection = null, hasActiveBackgroundTasks = false, continuing = false, stale = false,
            preferredEffort = null, machineName = model.machineName(main.machineId), projectAgents = side.projectAgents, onExplicitEffort = {},
            pickModel = { next ->
                // Another agent has no memory of the conversation of its own.
                if (next.instanceId != selection.instanceId && next.instanceId != main.modelSelection.instanceId) {
                    model.show(L("Switched to %@, which sees a summary of the main conversation", agentTitle(next.instanceId)))
                }
                side.selection = next
            },
        ) { picking = false }
    }
}
