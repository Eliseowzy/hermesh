package io.hermesh.android.her

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.scale
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.session.v1.SessionOuterClass.Answer
import hermesh.session.v1.SessionOuterClass.SessionStatus
import io.hermesh.android.Haptic
import io.hermesh.android.HermeshApp
import io.hermesh.android.LocalModel
import io.hermesh.android.QuoteDraft
import io.hermesh.android.Root
import io.hermesh.android.Route
import io.hermesh.android.hideKeyboard
import io.hermesh.android.main.timerText
import io.hermesh.android.session.ConnectionGlyph
import io.hermesh.android.session.FailLine
import io.hermesh.android.session.FollowingConnection
import io.hermesh.android.session.HerChip
import io.hermesh.android.session.LightboxItem
import io.hermesh.android.session.LocalMessageFlash
import io.hermesh.android.session.LocalMessageMarks
import io.hermesh.android.session.MarkdownStyle
import io.hermesh.android.session.MarkdownText
import io.hermesh.android.session.PanelButton
import io.hermesh.android.session.QuotedInBubble
import io.hermesh.android.session.SessionFilesModel
import io.hermesh.android.session.SessionLightboxHost
import io.hermesh.android.session.SessionLightboxPresentation
import io.hermesh.android.session.ToEndButton
import io.hermesh.android.session.connectionNoticeWords
import io.hermesh.android.session.markedWords
import io.hermesh.android.session.sceneActive
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.CollapsibleBubbleText
import io.hermesh.android.ui.Divider
import io.hermesh.android.ui.GrantAvatar
import io.hermesh.android.ui.Mark
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.PageLoader
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Styled
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.bold
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.reduceMotion
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.shimmer
import io.hermesh.android.ui.tap
import io.hermesh.her.HerBusyBubble
import io.hermesh.her.HerCard
import io.hermesh.her.HerEnvState
import io.hermesh.her.HerFile
import io.hermesh.her.HerImage
import io.hermesh.her.HerItem
import io.hermesh.her.HerMachine
import io.hermesh.her.HerRoutineChange
import io.hermesh.her.HerRoutineSource
import io.hermesh.her.HerStarted
import io.hermesh.her.HerWork
import io.hermesh.her.baseName
import io.hermesh.her.herBubbleStart
import io.hermesh.her.herBusyBubble
import io.hermesh.her.herChat
import io.hermesh.her.herOnboardingPlace
import io.hermesh.her.herOutbox
import io.hermesh.her.herPendingApproval
import io.hermesh.her.herPlainText
import io.hermesh.her.herQuote
import io.hermesh.her.herReachable
import io.hermesh.her.herWithOnboarding
import io.hermesh.kit.ConnectionNotice
import io.hermesh.kit.L
import io.hermesh.sessions.agentShortTitle
import io.hermesh.sessions.displayTitle
import io.hermesh.sessions.isActive
import io.hermesh.sessions.isFailed
import io.hermesh.sessions.needsAttention
import io.hermesh.sessions.pendingQuestion
import io.hermesh.sessions.quickChoice
import io.hermesh.sessions.tokensText
import io.hermesh.sessions.turnStartedDate
import io.hermesh.sessions.turnTimeLine
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.io.File
import java.time.Duration
import java.time.Instant
import java.time.ZoneId
import java.util.UUID
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt

// The conversation with Her (the Mac's Conversation.tsx): the owner's messages on the right in the blue bubble, what Her
// sent on the left in hers, and under it the composer, or an approval Her waits for. Offline, what was read stays
// readable, and what is written meanwhile waits on this phone. As iOS's HerConversation.swift.

/** How a row's message is replied to: to all of it, or on a sheet to select a part of it from. */
class HerReplying(val reply: () -> Unit, val select: () -> Unit, val quote: (picked: String, partial: Boolean, mark: Boolean) -> Unit)

/** Set by the conversation for the messages that can be replied to; null elsewhere. */
val LocalHerReplying = compositionLocalOf<HerReplying?> { null }

/** The message whose words a sheet offers to select from: its row's key, whose it is, its words. */
data class HerSelecting(val id: String, val own: Boolean, val text: String)

/** A file Her sent, brought here and read, for its page. */
data class HerFileText(val file: File, val text: String, val markdown: Boolean)

/** The room above a message: close under one from the same side, as a run of them reads as one; apart where the side changes. */
fun herGap(joined: Boolean): Dp = if (joined) 6.dp else 21.dp

private enum class HerSide { OWNER, HER }

private val HerItem.side: HerSide?
    get() = when (kind) {
        is HerItem.Kind.User, is HerItem.Kind.Waiting, is HerItem.Kind.Sending -> HerSide.OWNER
        is HerItem.Kind.Her, is HerItem.Kind.Attachment, is HerItem.Kind.Question, is HerItem.Kind.Card, is HerItem.Kind.Session, is HerItem.Kind.Work -> HerSide.HER
        else -> null
    }

/**
 * Whether Her's conversation is open, or her page needs no connection now (her starting there, or without a model;
 * the app in the background): what the line above her box follows. Her's machine offline, it is down.
 */
fun herLinkUp(chat: HerChat, state: HerEnvState): Boolean {
    if (chat.paused || chat.convUp) return true
    if (state is HerEnvState.Offline) return false
    return !(state == HerEnvState.Ready && !chat.noModel)
}

/** A row of the list, top to bottom; the list draws them from the bottom up. */
private class HerListRow(val key: String, val draw: @Composable () -> Unit)

@Composable
fun HerConversation(chat: HerChat, machine: HerMachine, state: HerEnvState, topPad: Dp, archived: Boolean = false, elsewhere: Boolean = false) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    val density = LocalDensity.current
    val still = reduceMotion()
    val noModel = state == HerEnvState.NoModel || chat.noModel
    val openedModel = if (state == HerEnvState.Ready && chat.convUp && !chat.noModel) chat.live?.model else null
    val said = chat.session?.let(::herChat) ?: emptyList()
    val waiting = chat.bot?.let { herOutbox(chat.sending, chat.waiting, it.id, chat.conversation ?: "", said) } ?: emptyList()
    val place = herOnboardingPlace(if (chat.isMainConversation) chat.flow else null, chat.isMainConversation && noModel, chat.session?.sessionID, (said + waiting).lastOrNull()?.key)
    val rows = herWithOnboarding(said + waiting, place, chat.flow?.at ?: Instant.now())
    val busy = chat.live?.let(::herBusyBubble)
    val asking = if (chat.convUp) chat.live?.let(::herPendingApproval) else null
    val files = remember(chat) { SessionFilesModel("", model.api) }
    var page by remember { mutableStateOf<HerFileText?>(null) }
    var selecting by remember { mutableStateOf<HerSelecting?>(null) }
    var marked by remember { mutableStateOf<String?>(null) }
    val list = rememberLazyListState()
    var atEnd by remember { mutableStateOf(true) }
    var bottomHeight by remember { mutableIntStateOf(0) }
    val bottomDp = with(density) { bottomHeight.toDp() }

    // Her's onboarding: begun when her says no model works there, or HerStatus says so for a while.
    LaunchedEffect(state == HerEnvState.NoModel) {
        if (state != HerEnvState.NoModel) return@LaunchedEffect
        delay(3000)
        chat.beginOnboarding()
    }
    LaunchedEffect(chat.noModel) { if (chat.noModel) chat.beginOnboarding() }
    LaunchedEffect(openedModel) {
        val m = openedModel ?: return@LaunchedEffect
        chat.flow = chat.flow?.finish(m, chat.live?.sessionID, said.lastOrNull()?.key, Instant.now())
    }

    FollowingConnection(machine, herLinkUp(chat, state), chat, state) { link, openDiagnostics ->
        // The machine offline is the capsule's to say; the link's own troubles stay here.
        val notice = if (link == ConnectionNotice.Offline) null else link
        val items = buildList {
            if (chat.live?.before != null) add(HerListRow("her-earlier") {
                Box(Modifier.fillMaxWidth().padding(bottom = 21.dp).testTag("her-earlier"), contentAlignment = Alignment.Center) { ActivityIndicator() }
            })
            rows.forEachIndexed { i, row ->
                val previous = if (i > 0) rows[i - 1] else null
                add(HerListRow(row.key) { HerRowView(chat, row, previous, machine, marked == row.key, files, { page = it }, { selecting = it }) })
            }
            val gap = if (rows.isEmpty()) 0.dp else herGap(rows.lastOrNull()?.side == HerSide.HER)
            if (notice != null && (rows.isNotEmpty() || busy != null)) {
                add(HerListRow("her-notice") { Box(Modifier.padding(top = gap)) { HerConnectionBubble(notice, machine, openDiagnostics) } })
            } else if (busy != null) {
                add(HerListRow("her-typing") { Box(Modifier.padding(top = gap)) { HerTyping(busy.her, busy.agents) } })
            }
        }
        val reversed = items.asReversed()
        // How far up from the end it is: the first in view, and how much of it is off.
        val fromEnd by remember(list) { derivedStateOf { if (list.firstVisibleItemIndex == 0) list.firstVisibleItemScrollOffset else Int.MAX_VALUE } }
        val endPx = with(density) { 80.dp.toPx() }
        val away = with(density) { 20.dp.toPx() }
        LaunchedEffect(list) {
            snapshotFlow { list.isScrollInProgress to (fromEnd < endPx) }.collect { (scrolling, near) -> if (scrolling) atEnd = near else if (near) atEnd = true }
        }
        // Earlier messages are read while the top is near.
        LaunchedEffect(list, chat.live?.before, chat.convUp) {
            snapshotFlow { list.layoutInfo.let { info -> (info.visibleItemsInfo.lastOrNull()?.index ?: 0) >= info.totalItemsCount - 3 } }.collect { near ->
                if (near && chat.live?.before != null) chat.earlier()
            }
        }
        // As it grows, what was last stays in view unless the owner scrolled up.
        LaunchedEffect(rows.size, rows.lastOrNull()?.key, notice, busy != null) {
            if (atEnd && !list.isScrollInProgress) list.requestScrollToItem(0)
        }
        // A message sent, or an answer tapped: it shows at the end, wherever the owner had scrolled to.
        LaunchedEffect(chat.spoken) {
            if (chat.spoken == 0) return@LaunchedEffect
            atEnd = true
            list.scrollToItem(0)
        }
        // A choice in the onboarding is the owner's word: the conversation goes to its end.
        val chose = chat.flow?.said?.count { it.byOwner } ?: 0
        LaunchedEffect(chose) {
            if (chose > 0) {
                atEnd = true
                list.scrollToItem(0)
            }
        }
        fun reveal(key: String, wait: Long) {
            val i = reversed.indexOfFirst { it.key == key }
            if (i < 0) return
            atEnd = false
            scope.launch {
                delay(wait)
                val half = (list.layoutInfo.viewportSize.height / 3)
                if (still) list.scrollToItem(i, -half) else list.animateScrollToItem(i, -half)
                // Words quoted from it are washed where they are (chat.quoteFlash); a whole message is marked.
                val words = chat.quoteFlash?.key == key
                if (!words) marked = key
                delay(1600)
                if (marked == key) marked = null
                if (chat.quoteFlash?.key == key) chat.quoteFlash = null
            }
        }
        // A run's message, asked for from its page: brought into view and marked a moment.
        LaunchedEffect(chat.revealRun) {
            val run = chat.revealRun ?: return@LaunchedEffect
            chat.revealRun = null
            rows.firstOrNull { it.source?.runID == run }?.key?.let { reveal(it, 450) }
        }
        // The message a reply quotes, asked for from its quote: the same. One not among those read here says so.
        LaunchedEffect(chat.revealMessage) {
            val key = chat.revealMessage ?: return@LaunchedEffect
            chat.revealMessage = null
            if (rows.none { it.key == key }) model.show(L("The message this replies to isn’t here anymore")) else reveal(key, 0)
        }

        Box(Modifier.fillMaxSize().background(p.background)) {
            LazyColumn(
                Modifier.fillMaxSize().testTag("her-conversation"),
                state = list,
                reverseLayout = true,
                contentPadding = PaddingValues(start = 20.dp, end = 20.dp, top = topPad + 13.dp, bottom = bottomDp + 21.dp),
            ) {
                items(reversed.size, key = { reversed[it].key }) { i -> reversed[i].draw() }
            }
            if (rows.isEmpty() && busy == null) {
                Box(Modifier.fillMaxSize().padding(top = topPad, bottom = bottomDp), contentAlignment = Alignment.Center) {
                    HerEmpty(chat, machine, noModel || (chat.session == null && state == HerEnvState.Ready), notice, openDiagnostics)
                }
            }
            Column(
                Modifier.align(Alignment.BottomCenter).fillMaxWidth().onSizeChanged { bottomHeight = it.height }
                    .background(Brush.verticalGradient(0f to p.background.copy(alpha = 0f), 0.35f to p.background.copy(alpha = 0.85f), 1f to p.background))
                    .navigationBarsPadding().imePadding().padding(bottom = 4.dp),
            ) {
                if (!archived) {
                    // The button back to the end, over what stands at the conversation's bottom.
                    val far = !atEnd && fromEnd > away
                    Box(Modifier.fillMaxWidth().height(0.dp)) {
                        androidx.compose.animation.AnimatedVisibility(
                            far, Modifier.align(Alignment.BottomCenter).padding(bottom = 12.dp),
                            enter = fadeIn(tween(180)) + slideInVertically(tween(180)) { it / 8 },
                            exit = fadeOut(tween(180)) + slideOutVertically(tween(180)) { it / 8 },
                        ) {
                            ToEndButton(null, false, null, 0) {
                                atEnd = true
                                scope.launch { if (still) list.scrollToItem(0) else list.animateScrollToItem(0) }
                            }
                        }
                    }
                    if (asking == null && elsewhere) HerEnvPlace(machine, dimmed = fromEnd > away)
                    if (asking != null) {
                        androidx.compose.runtime.key(asking.approval.callID) { HerApprovalPanel(chat, asking.approval, asking.agent, asking.waiting) }
                    } else {
                        HerComposer(chat, machine, state, noModel)
                    }
                }
            }
        }
    }
    SessionLightboxHost(files)
    page?.let { f -> HerFilePage(f) { page = null } }
    chat.marking?.let { q ->
        androidx.compose.runtime.key(q.id) { io.hermesh.android.MarkSheet(q, chat.bot?.name ?: "Her", { chat.marking = null }) { note -> chat.keepMark(q, note) } }
    }
    selecting?.let { from ->
        androidx.compose.runtime.key(from.id) {
            HerSelectText(from.text, { selecting = null }) { picked -> chat.reply(herQuote(from.id, from.own, from.text, picked)) }
        }
    }
    LaunchedEffect(page != null || selecting != null) { if (page != null || selecting != null) hideKeyboard() }
}

/** When a row was sent, over it after a pause: the day as it is called now, and the time. */
@Composable
private fun HerTimeLine(at: Instant, previous: Instant?) {
    val model = LocalModel.current
    val line = turnTimeLine(at, previous, model.now) ?: return
    T(line, Modifier.fillMaxWidth().padding(top = 6.dp), style = Type.caption, color = colors.tertiaryLabel, align = TextAlign.Center)
}

private fun instantOf(ms: Double): Instant = Instant.ofEpochMilli(ms.toLong())

/** A row of the conversation, with a time line before it after a pause. */
@Composable
private fun HerRowView(
    chat: HerChat,
    row: HerItem,
    previous: HerItem?,
    machine: HerMachine,
    marked: Boolean,
    files: SessionFilesModel,
    openPage: (HerFileText) -> Unit,
    select: (HerSelecting) -> Unit,
) {
    val model = LocalModel.current
    val p = colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val at = instantOf(row.ts)
    val before = previous?.let { instantOf(it.ts) }
    val timed = row.kind != HerItem.Kind.Onboarding && turnTimeLine(at, before, at) != null
    val isCard = row.kind is HerItem.Kind.Session
    var opening by remember { mutableStateOf<String?>(null) }
    fun open(path: String) {
        if (opening != null) return
        opening = path
        scope.launch {
            openHerFile(context, chat, path, openPage = openPage)
            opening = null
        }
    }
    // How this row's message is replied to: one of the conversation that has words.
    val words: Pair<String?, Boolean>? = when (val k = row.kind) {
        is HerItem.Kind.User -> k.text to true
        is HerItem.Kind.Her -> k.text to false
        is HerItem.Kind.Question -> k.text to false
        is HerItem.Kind.Attachment -> k.text to false
        is HerItem.Kind.Card -> k.text to false
        else -> null
    }
    val replying = words?.first?.takeIf { it.isNotEmpty() }?.let { w ->
        val own = words.second
        HerReplying(
            reply = { chat.reply(herQuote(row.key, own, w)) },
            select = { select(HerSelecting(row.key, own, herPlainText(w))) },
            quote = { picked, partial, mark ->
                val q = QuoteDraft(ref = row.key, own = own, text = herQuote(row.key, own, herPlainText(w), picked).text, partial = partial, mark = mark)
                if (mark) chat.marking = q else chat.reply(q)
            },
        )
    }
    val markFill by animateColorAsState(if (marked && !isCard) p.yellow.copy(alpha = 0.22f) else Color.Transparent, tween(if (marked) 200 else 600), label = "marked")
    Column(Modifier.fillMaxWidth().padding(top = previous?.let { herGap(!timed && row.side != null && row.side == it.side) } ?: 0.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (timed) HerTimeLine(at, before)
        Column(
            // Marked, washed 8 beyond its edges, as iOS pads it by 8 and back: the row keeps its place and size.
            Modifier.fillMaxWidth().drawBehind {
                val e = 8.dp.toPx()
                drawRoundRect(markFill, Offset(-e, -e), Size(size.width + 2 * e, size.height + 2 * e), CornerRadius(14.dp.toPx()))
            }
                .then(if (isCard && marked) Modifier.border(2.dp, p.accent, Rounded(22.dp)) else Modifier),
            verticalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            row.source?.let { HerRunSource(it) }
            CompositionLocalProvider(
                LocalHerReplying provides replying,
                LocalMessageMarks provides (chat.markedWords[row.key] ?: emptyList()),
                LocalMessageFlash provides chat.quoteFlash?.takeIf { it.key == row.key }?.text,
            ) {
                val quotes = HerBubbleQuotes(row.replies.map(::QuoteDraft), chat.bot?.name ?: "Her") { chat.show(it) }
                when (val k = row.kind) {
                    is HerItem.Kind.User -> {
                        // A message a channel brought: who asked and where, the words alone in the bubble.
                        val m = io.hermesh.her.herChannelMessage(k.text)
                        if (m != null) {
                            HerChannelBubble(m) { Box(Modifier.alpha(if (k.queued) 0.62f else 1f)) { HerBubble(m.text, k.images, k.files, files, opening, ::open, quotes, row.key) } }
                        } else {
                            Box(Modifier.alpha(if (k.queued) 0.62f else 1f)) { HerBubble(k.text, k.images, k.files, files, opening, ::open, quotes, row.key) }
                        }
                    }
                    is HerItem.Kind.Waiting -> Column(Modifier.fillMaxWidth().testTag("her-waiting"), horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(5.dp)) {
                        Box(Modifier.alpha(0.62f)) { HerBubble(k.text, emptyList(), k.files, files, quotes = quotes, stateKey = row.key) }
                        // One her keeps refusing holds back those after it, so it can be discarded.
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                            if (k.error.isEmpty() || k.error == "offline") {
                                T(L("Delivered when %@ is back", machine.machineName), style = Type.caption, color = p.tertiaryLabel)
                            } else {
                                Sym("exclamationmark.triangle", 11.dp, color = p.tertiaryLabel)
                                T(L("Not delivered: %@", k.error), Modifier.weight(1f, fill = false), style = Type.caption, color = p.tertiaryLabel, maxLines = 2)
                            }
                            T(L("Discard"), Modifier.tap(id = "her-discard") { scope.launch { chat.discard(k.id) } }, style = Type.caption.semibold, color = p.secondaryLabel)
                        }
                    }
                    is HerItem.Kind.Sending -> Column(Modifier.fillMaxWidth().testTag("her-sending"), horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(5.dp)) {
                        Box(Modifier.alpha(if (k.refused == null) 0.62f else 1f)) { HerBubble(k.text, k.images, k.files, files, quotes = quotes, stateKey = row.key) }
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                            val refused = k.refused
                            if (refused != null) {
                                Sym("exclamationmark.triangle", 11.dp, color = p.tertiaryLabel)
                                T(L("Not delivered: %@", refused), Modifier.weight(1f, fill = false), style = Type.caption, color = p.tertiaryLabel, maxLines = 2)
                                T(L("Try Again"), Modifier.tap(id = "her-retry") { chat.retry(k.id) }, style = Type.caption.semibold, color = p.secondaryLabel)
                                T(L("Edit"), Modifier.tap(id = "her-edit") { chat.edit(k.id) }, style = Type.caption.semibold, color = p.secondaryLabel)
                            } else {
                                T(L("Sending…"), style = Type.caption, color = p.tertiaryLabel)
                            }
                        }
                    }
                    is HerItem.Kind.Her -> HerWords(k.text)
                    is HerItem.Kind.Attachment -> Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        k.text?.let { HerWords(it) }
                        HerFiles(chat, k.files, files, openPage)
                    }
                    is HerItem.Kind.Question -> HerQuestion(chat, k.text, k.options, k.open)
                    is HerItem.Kind.Card -> Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        k.text?.let { HerWords(it) }
                        HerSecureCard(chat, HerCard.of(k.card), machine)
                    }
                    is HerItem.Kind.Failure -> FailLine(L("This task didn’t finish"), k.failure.message)
                    is HerItem.Kind.Session -> HerSessionCard(k.started)
                    is HerItem.Kind.Work -> HerWorkCard(k.work)
                    is HerItem.Kind.Routine -> HerRoutineLine(k.change)
                    HerItem.Kind.Onboarding -> chat.flow?.let { HerOnboardingView(chat, it, machine) }
                }
            }
        }
    }
}

/** What Her did to a scheduled task, as a line of its own in the middle that opens it (the list, for one deleted). */
@Composable
private fun HerRoutineLine(change: HerRoutineChange) {
    val model = LocalModel.current
    val p = colors
    val time = change.nextRun?.let { momentText(it, model.now) } ?: change.`when`
    val name = change.name
    val words = when (change.action) {
        "create" -> L("Created the scheduled task “%@” · %@", name, time)
        "update" -> L("Changed the scheduled task “%@” · %@", name, time)
        "pause" -> L("Paused the scheduled task “%@”", name)
        "resume" -> L("Resumed the scheduled task “%@” · %@", name, time)
        "delete" -> L("Deleted the scheduled task “%@”", name)
        else -> name
    }
    Box(Modifier.fillMaxWidth().heightIn(min = 44.dp), contentAlignment = Alignment.Center) {
        Row(
            Modifier.background(p.secondaryBackground, Capsule).tap(id = "her-routine-line") {
                model.path = model.path + if (change.action == "delete") Route.Routines else Route.Routine(change.routineID)
            }.padding(horizontal = 12.dp, vertical = 7.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym("clock", 13.dp, color = p.secondaryLabel)
            T(words, Modifier.weight(1f, fill = false), style = Type.footnote, color = p.secondaryLabel)
            Sym("chevron.right", 10.dp, color = p.tertiaryLabel)
        }
    }
}

/** "Today 09:00", "Tonight 21:30", "Tomorrow 08:00", or the date: when a scheduled task runs next. */
fun momentText(d: Instant, now: Instant, zone: ZoneId = ZoneId.systemDefault()): String {
    val at = d.atZone(zone)
    val time = "%02d:%02d".format(at.hour, at.minute)
    val day = at.toLocalDate()
    val today = now.atZone(zone).toLocalDate()
    return when (day) {
        today -> if (at.hour >= 18) L("Tonight %@", time) else L("Today %@", time)
        today.plusDays(1) -> L("Tomorrow %@", time)
        today.minusDays(1) -> L("Yesterday %@", time)
        else -> "${io.hermesh.sessions.monthDay(d, zone)} $time"
    }
}

/** Over a message Her passed on from a scheduled task's run: the task's name, opening the run. */
@Composable
private fun HerRunSource(source: HerRoutineSource) {
    val model = LocalModel.current
    val p = colors
    Row(
        Modifier.heightIn(min = 32.dp).tap(id = "her-routine-source", label = L("From the scheduled task “%@”", source.name)) {
            model.path = model.path + Route.RoutineRun(source.routineID, source.runID)
        },
        horizontalArrangement = Arrangement.spacedBy(5.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Sym("clock", 13.dp, color = p.secondaryLabel)
        T(source.name, style = Type.footnote, color = p.secondaryLabel, maxLines = 1)
        Sym("chevron.right", 10.dp, color = p.tertiaryLabel)
    }
}

/** What an owner's bubble quotes or marks, the name quotes give Her, and what a tap on one does. */
class HerBubbleQuotes(val list: List<QuoteDraft>, val name: String, val show: (QuoteDraft) -> Unit)

private object BubblePictures {
    private val cache = object : android.util.LruCache<String, ImageBitmap>(48) {}
    fun of(b64: String): ImageBitmap? {
        val key = "${b64.length}:${b64.take(48)}:${b64.takeLast(48)}"
        cache.get(key)?.let { return it }
        val bytes = runCatching { android.util.Base64.decode(b64, android.util.Base64.DEFAULT) }.getOrNull() ?: return null
        val img = android.graphics.BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap() ?: return null
        cache.put(key, img)
        return img
    }
}

/**
 * The owner's message: its pictures and files above its words, in the blue bubble on the right. With `open`, a file is
 * tapped to read it, as one Her sent; `opening` is the one being brought here.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun HerBubble(
    text: String,
    images: List<HerImage>,
    files: List<String>,
    lightbox: SessionFilesModel? = null,
    opening: String? = null,
    open: ((String) -> Unit)? = null,
    quotes: HerBubbleQuotes? = null,
    stateKey: String? = null,
) {
    val p = colors
    val replying = LocalHerReplying.current
    val marks = LocalMessageMarks.current
    val flash = LocalMessageFlash.current
    val pictures = images.mapNotNull { BubblePictures.of(it.data) }
    Column(Modifier.fillMaxWidth().padding(start = 48.dp), horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (images.isNotEmpty() || files.isNotEmpty()) {
            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.End), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                pictures.forEachIndexed { i, picture ->
                    Image(
                        picture, null,
                        Modifier.size(72.dp).clip(Rounded(12.dp)).tap(id = "her-own-picture") {
                            hideKeyboard()
                            lightbox?.lightbox = SessionLightboxPresentation("", "", "", pictures.map { LightboxItem.Picture(L("Picture"), it, keep = false) }, i)
                        },
                        contentScale = ContentScale.Crop,
                    )
                }
                for (f in files) {
                    if (open != null) HerChip(baseName(f), busy = opening == f, modifier = Modifier.tap(id = "her-sent-${baseName(f)}") { open(f) })
                    else HerChip(baseName(f))
                }
            }
        }
        if (text.isNotEmpty() || quotes?.list?.isNotEmpty() == true) {
            HerSwipeToReply(replying?.reply) {
                HerSelectable(text, replying, tint = Color.White) {
                    Column(
                        Modifier.background(p.bubble, Rounded(18.dp)).padding(horizontal = 14.dp, vertical = 9.dp),
                        verticalArrangement = Arrangement.spacedBy(7.dp),
                    ) {
                        Styled(color = p.bubbleText) {
                            if (quotes != null && quotes.list.isNotEmpty()) QuotedInBubble(quotes.list, quotes.name, show = quotes.show)
                            // Very long words show their beginning; all of them are on the sheet Show All opens.
                            val start = herBubbleStart(text)
                            if (start != null) {
                                CollapsibleBubbleText(
                                    text = AnnotatedString("$start…"),
                                    color = p.bubbleText,
                                    stateKey = stateKey,
                                    showAllAction = replying?.select,
                                )
                            } else if (text.isNotEmpty()) {
                                CollapsibleBubbleText(
                                    text = markedWords(text, marks, flash, p.mark, p.markLine),
                                    color = p.bubbleText,
                                    stateKey = stateKey,
                                    flash = flash,
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

/**
 * A message's words selectable where they are, Reply and 标记 on what is selected: all of it is a reply to the
 * message, part of it a quote. message: what is done to the whole message besides.
 */
@Composable
private fun HerSelectable(
    text: String,
    r: HerReplying?,
    message: List<io.hermesh.android.MessageAction> = emptyList(),
    tint: Color? = null,
    content: @Composable () -> Unit,
) {
    if (r == null) {
        content()
        return
    }
    io.hermesh.android.QuotingSelection(
        whole = text,
        reply = { w, partial -> if (partial) r.quote(w, true, false) else r.reply() },
        mark = { w, partial -> r.quote(w, partial, true) },
        message = message,
        tint = tint,
        content = content,
    )
}

/** Her's words, in Markdown, in her bubble on the left. */
@Composable
fun HerWords(text: String) {
    val replying = LocalHerReplying.current
    HerSide {
        HerSwipeToReply(replying?.reply) {
            HerSelectable(text, replying) {
                Box(Modifier.herReply().padding(horizontal = 14.dp, vertical = 9.dp).testTag("her-reply")) {
                    MarkdownText(text, style = MarkdownStyle.bubble)
                }
            }
        }
    }
}

/** Her's bubble, as the Mac draws hers: a shade off the page, with a hairline. */
@Composable
fun Modifier.herReply(): Modifier {
    val p = colors
    val shape = Rounded(18.dp)
    return this.clip(shape).background(p.reply, shape).border(0.5.dp, p.separator, shape)
}

/** Her's side: from the left, to 20 short of the page's right margin, where all she sends ends. */
@Composable
fun HerSide(content: @Composable () -> Unit) {
    Box(Modifier.fillMaxWidth().padding(end = 20.dp), contentAlignment = Alignment.CenterStart) { content() }
}

/**
 * Swiping a message left replies to it. The bubble follows the finger a little, an arrow shows where it was, and once
 * it is far enough to reply on letting go, the arrow fills and a tap is felt. A drag that goes up or down is the
 * conversation's scroll, and is left to it.
 */
@Composable
fun HerSwipeToReply(action: (() -> Unit)?, content: @Composable () -> Unit) {
    if (action == null) {
        content()
        return
    }
    val p = colors
    val density = LocalDensity.current
    val reach = with(density) { 64.dp.toPx() }
    val enough = with(density) { 72.dp.toPx() }
    var across by remember { mutableFloatStateOf(0f) }
    var armed by remember { mutableStateOf(false) }
    val pull = min(max(across, 0f) * 0.62f, reach)
    Box(
        Modifier.pointerInput(Unit) {
            detectHorizontalDragGestures(
                onDragEnd = {
                    if (armed) action()
                    armed = false
                    across = 0f
                },
                onDragCancel = {
                    armed = false
                    across = 0f
                },
            ) { change, dx ->
                across -= dx
                if (across > 0) change.consume()
                val far = across >= enough
                if (far && !armed) Haptic.ARMED.play()
                armed = far
            }
        },
        contentAlignment = Alignment.CenterEnd,
    ) {
        Box(Modifier.offset { IntOffset(-pull.roundToInt(), 0) }) { content() }
        if (pull > 0) {
            val t = min(pull / reach, 1f)
            Box(
                Modifier.padding(end = 6.dp).size(30.dp).scale(0.6f + 0.4f * t).alpha(min(pull / (reach * 0.6f), 1f))
                    .background(if (armed) p.accent else p.fill2, CircleShape),
                contentAlignment = Alignment.Center,
            ) { Sym("arrowshape.turn.up.left.fill", 13.dp, color = if (armed) Color.White else p.secondaryLabel) }
        }
    }
}

/**
 * A coding session Her started or works on, where she last did (docs/her-team.md §4.4): the agent, the title, where it
 * runs, and how it stands now; it opens the session's page. While it waits for the owner, its question under it:
 * answered here when one tap can, else a way to the session to answer it there.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun HerSessionCard(started: HerStarted) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    val s = model.session(started.sessionID)
    var sending by remember { mutableStateOf(false) }
    val agent = s?.agent ?: started.agent
    val active = sceneActive()
    HerSide {
        Column(Modifier.herReply().testTag("her-session-${s?.displayTitle ?: started.title}")) {
            Row(
                Modifier.fillMaxWidth().tap(enabled = s != null) { model.openSession(started.sessionID) }.padding(12.dp),
                horizontalArrangement = Arrangement.spacedBy(10.dp),
                verticalAlignment = Alignment.Top,
            ) {
                AgentLogo(agent, 30.dp)
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    T(
                        s?.displayTitle ?: started.title, Modifier.shimmer(s?.let { it.isActive && !it.needsAttention } ?: false, paused = !active),
                        style = Type.callout.semibold, maxLines = 1,
                    )
                    T("${agentShortTitle(agent)} · ${s?.let { model.machineName(it.machineId) } ?: started.machine}", style = Type.footnote, color = p.secondaryLabel, maxLines = 1)
                    if (s != null) HerSessionState(s)
                }
                if (s != null) Box(Modifier.height(20.dp), contentAlignment = Alignment.Center) {
                    when {
                        s.status == SessionStatus.SESSION_STATUS_WAITING_INPUT -> Box(Modifier.size(9.dp).background(p.orange, CircleShape))
                        s.isFailed -> Box(Modifier.size(9.dp).background(p.red, CircleShape))
                        s.status == SessionStatus.SESSION_STATUS_IDLE -> Sym("checkmark.circle.fill", 17.dp, color = p.green)
                    }
                }
            }
            val q = s?.takeIf { it.status == SessionStatus.SESSION_STATUS_WAITING_INPUT }?.pendingQuestion
            if (s != null && q != null) {
                val choice = quickChoice(q)
                val item = choice ?: q.itemsList.firstOrNull()
                Column(Modifier.padding(start = 52.dp, end = 12.dp, bottom = 12.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    if (item != null && !(item.text.isEmpty() && item.header.isEmpty())) {
                        T(item.text.ifEmpty { item.header }, Modifier.testTag("her-card-question"), style = Type.callout, maxLines = 2)
                    }
                    if (choice != null) {
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            for (o in choice.optionsList.map { it.label }) {
                                PanelButton(o, Modifier.widthIn(min = 80.dp), prominent = false, enabled = !sending, id = "quick-answer-$o") {
                                    sending = true
                                    scope.launch {
                                        model.answer(s, listOf(Answer.newBuilder().setItemId(choice.id).addSelected(o).build()), decline = false)
                                        sending = false
                                    }
                                }
                            }
                        }
                    } else {
                        Row(
                            Modifier.heightIn(min = 44.dp).tap(id = "her-card-open-to-answer") { model.openSession(s.sessionId) },
                            horizontalArrangement = Arrangement.spacedBy(3.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            T(L("Open to Answer"), style = Type.body, color = p.accent)
                            Sym("chevron.right", 11.dp, color = p.accent)
                        }
                    }
                }
            }
        }
    }
}

/** The third line: what it does now, that it waits, how it failed, or what it changed. */
@Composable
private fun HerSessionState(s: io.hermesh.sessions.Session) {
    val model = LocalModel.current
    val p = colors
    when {
        s.status == SessionStatus.SESSION_STATUS_WAITING_INPUT -> T(L("Waiting for an answer"), style = Type.footnote, color = p.orange)
        s.isFailed -> T(L("Failed"), style = Type.footnote, color = p.red)
        s.isActive -> Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            if (s.progress.currentTool.isNotEmpty()) T(s.progress.currentTool, Modifier.weight(1f, fill = false), style = Type.caption.monospaced, color = p.secondaryLabel, maxLines = 1)
            s.turnStartedDate?.let { T(timerText(Duration.between(it, model.now).toMillis() / 1000.0), style = Type.caption.monospacedDigits, color = p.secondaryLabel) }
        }
        s.status == SessionStatus.SESSION_STATUS_IDLE -> {
            val d = s.progress.diffStat
            if (d.filesChanged > 0) {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    T(L("%lld files", d.filesChanged.toLong()), style = Type.footnote.monospacedDigits, color = p.secondaryLabel)
                    T("+${d.insertions}", style = Type.footnote.monospacedDigits, color = p.green)
                    T("−${d.deletions}", style = Type.footnote.monospacedDigits, color = p.red)
                }
            } else {
                T(L("Done"), style = Type.footnote, color = p.secondaryLabel)
            }
        }
    }
}

/**
 * The team's work Her counted for the owner (docs/her-team.md §6.3), as Work's card draws it, smaller: the sessions at
 * work, what came of them, a bar for each hour or day, and the coding agents and who sent the work. It opens Work.
 */
@Composable
private fun HerWorkCard(work: HerWork) {
    val model = LocalModel.current
    val p = colors
    val top = max(work.buckets.maxOrNull() ?: 0, 1)
    HerSide {
        Column(
            Modifier.herReply().tap(id = "her-work") { model.open(Root.Overview) }.padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.Bottom) {
                T("${work.sessions}", style = Type.body.copy(fontSize = 34.sp, lineHeight = 40.sp).bold.monospacedDigits)
                T(if (work.days == 1) L("sessions today") else L("sessions in %lld days", work.days.toLong()), Modifier.padding(bottom = 6.dp), style = Type.body, color = p.secondaryLabel)
                Spacer(Modifier.weight(1f))
                Sym("chevron.right", 11.dp, Modifier.padding(bottom = 10.dp), color = p.tertiaryLabel)
            }
            T(L("Done %@ · %lld turns · %@ tokens", "${work.done}", work.turns.toLong(), tokensText(work.tokens)), style = Type.footnote.monospacedDigits, color = p.secondaryLabel)
            if (work.buckets.isNotEmpty()) {
                Row(Modifier.fillMaxWidth().height(32.dp), horizontalArrangement = Arrangement.spacedBy(2.dp), verticalAlignment = Alignment.Bottom) {
                    for (b in work.buckets) {
                        Box(Modifier.weight(1f).height(max(3f, b.toFloat() / top * 32f).dp).background(p.label.copy(alpha = if (b > 0) 0.32f else 0.08f), Rounded(2.dp)))
                    }
                }
            }
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                for (g in work.agents.take(3)) Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                    AgentLogo(g.id, 18.dp)
                    T("${agentShortTitle(g.id)} ${g.sessions}", style = Type.caption.monospacedDigits, color = p.secondaryLabel, maxLines = 1)
                }
            }
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                for (g in work.senders.take(3)) Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                    val c = model.clients.firstOrNull { it.clientId == g.id }
                    if (c != null) GrantAvatar(c, 18.dp) else Sym("person.crop.circle.fill", 16.dp, color = p.secondaryLabel)
                    T("${model.senderName(g.id)} ${g.sessions}", style = Type.caption.monospacedDigits, color = p.secondaryLabel, maxLines = 1)
                }
            }
        }
    }
}

/**
 * What Her sent as files: her pictures, read from the machine, then her other files in one list in her bubble, each
 * brought here when tapped, to read on a page of the app's (Markdown, code) or in the app that shows its kind.
 */
@Composable
private fun HerFiles(chat: HerChat, files: List<HerFile>, lightbox: SessionFilesModel, openPage: (HerFileText) -> Unit) {
    val p = colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var workbook by remember { mutableStateOf<HerFile?>(null) }
    val current = workbook
    val session = chat.live?.sessionID
    if (current != null && session != null) {
        if (current.name.endsWith(".xlsx", ignoreCase = true)) {
            HerWorkbook(chat, session, current) { workbook = null }
        } else {
            HerOfficePage(chat, session, current) { workbook = null }
        }
    }
    var opening by remember { mutableStateOf<String?>(null) }
    val pictures = files.filter { it.image && !chat.unreadable(it) }
    val others = files.filter { it !in pictures }
    fun open(f: HerFile) {
        hideKeyboard()
        // A picture she sent, read here already: large in the app's one picture viewer, with the message's other pictures.
        if (f.image && chat.pictures[f.source] != null) {
            val shown = files.filter { it.image }.mapNotNull { g -> chat.pictures[g.source]?.let { g to it } }
            lightbox.lightbox = SessionLightboxPresentation("", "", "", shown.map { LightboxItem.Picture(it.first.name, it.second, keep = true) }, shown.indexOfFirst { it.first.path == f.path }.coerceAtLeast(0))
            return
        }
        if (opening != null) return
        opening = f.path
        scope.launch {
            openHerFile(context, chat, f.path, f.snapshot, openPage = openPage)
            opening = null
        }
    }
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        for (f in pictures) {
            LaunchedEffect(f.source, chat.convUp) { chat.loadPicture(f) }
            val picture = chat.pictures[f.source]
            Box(Modifier.widthIn(max = 300.dp).heightIn(max = 360.dp).clip(Rounded(18.dp)).tap(label = f.name) { open(f) }) {
                if (picture != null) Image(picture, f.name, Modifier.heightIn(max = 360.dp), contentScale = ContentScale.Fit)
                else Box(Modifier.width(240.dp).height(180.dp).background(p.fill), contentAlignment = Alignment.Center) { ActivityIndicator() }
            }
        }
        if (others.isNotEmpty()) {
            HerSide {
                Column(Modifier.herReply()) {
                    others.forEachIndexed { i, f ->
                        if (i > 0) Divider(inset = 56.dp)
                        Row(
                            Modifier.fillMaxWidth().tap(id = "her-file-${f.name}") { open(f) }.padding(horizontal = 12.dp, vertical = 9.dp),
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Box(Modifier.size(34.dp, 40.dp).background(p.fill2, Rounded(7.dp)), contentAlignment = Alignment.Center) {
                                Sym("doc.text", 20.dp, color = p.secondaryLabel)
                            }
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                T(f.name, style = Type.subheadline.medium, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                                T(android.text.format.Formatter.formatShortFileSize(context, f.size), style = Type.caption, color = p.secondaryLabel)
                            }
                            if (opening == f.path) ActivityIndicator()
                        }
                        if (session != null && f.name.endsWith(".xlsx", ignoreCase = true)) {
                            T(L("Open current workbook"), Modifier.tap { workbook = f }.padding(12.dp), color = p.accent)
                        } else if (session != null && f.name.substringAfterLast('.').lowercase() in setOf("docx", "pptx")) {
                            T(L("View current document"), Modifier.tap { workbook = f }.padding(12.dp), color = p.accent)
                        }
                    }
                }
            }
        }
    }
}

/** How a file Her sent reads on a page of the app's: Markdown, or code the highlighter knows; null for the system's viewer. */
internal fun herFileKind(name: String, size: Long): Boolean? {
    if (size > (1 shl 20)) return null
    val ext = name.substringAfterLast('.', "").lowercase()
    if (ext in setOf("md", "markdown", "mdown", "mkd", "mkdn")) return true
    val lang = ext.ifEmpty { name.lowercase() }
    if (lang !in io.hermesh.android.session.Highlighter.languages || lang in setOf("html", "csv", "tsv")) return null
    return false
}

/**
 * A file on Her's machine, brought here when tapped: Markdown and code to read on a page of the app's, the rest (a
 * PDF, a document) in the app that shows its kind. snapshot: the copy her kept of a file she sent, brought in its place.
 */
suspend fun openHerFile(context: android.content.Context, chat: HerChat, path: String, snapshot: String? = null, sha256: String? = null, openPage: (HerFileText) -> Unit) {
    val file = chat.download(path, snapshot, sha256) ?: return
    val markdown = herFileKind(file.name, file.length())
    val text = if (markdown != null) runCatching { file.readText() }.getOrNull() else null
    if (markdown != null && text != null) {
        openPage(HerFileText(file, text, markdown))
        return
    }
    io.hermesh.android.ui.previewFile(context, sharedCopy(file), "")
}

/** A copy of a file in the cache's shared folder, where the share panel and other apps may read it. */
internal fun sharedCopy(file: File): File {
    val dir = File(HermeshApp.instance.cacheDir, "shared/her/${UUID.randomUUID()}").apply { mkdirs() }
    return File(dir, file.name).also { file.copyTo(it, overwrite = true) }
}

/** A question in her bubble, with its answers under it as rows to tap; once the owner said anything, they fold away. */
@Composable
private fun HerQuestion(chat: HerChat, text: String, options: List<String>, open: Boolean) {
    val p = colors
    val scope = rememberCoroutineScope()
    val replying = LocalHerReplying.current
    var sending by remember { mutableStateOf(false) }
    val asking = open && options.isNotEmpty()
    HerSide {
        val context = LocalContext.current
        val model = LocalModel.current
        val whole = listOfNotNull(
            replying?.let { r -> io.hermesh.android.MessageAction(L("Reply to Whole Message"), r.reply) },
            io.hermesh.android.MessageAction(L("Copy Whole Message")) { copyText(context, text, model) },
        )
        HerSwipeToReply(replying?.reply) {
            HerSelectable(text, replying, whole) {
                Column(Modifier.then(if (asking) Modifier.fillMaxWidth() else Modifier).herReply().testTag("her-question")) {
                    Box(Modifier.padding(horizontal = 14.dp, vertical = 9.dp)) { MarkdownText(text, style = MarkdownStyle.bubble) }
                    AnimatedVisibility(asking, enter = fadeIn(tween(250)), exit = fadeOut(tween(250))) {
                        Column {
                            for (label in options) {
                                Divider()
                                T(
                                    label,
                                    Modifier.fillMaxWidth().tap(enabled = !sending && chat.convUp) {
                                        sending = true
                                        scope.launch { if (!chat.say(label)) sending = false }
                                    }.padding(horizontal = 14.dp, vertical = 11.dp),
                                    style = Type.body, color = if (!sending && chat.convUp) p.label else p.tertiaryLabel,
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

/**
 * The last bubble while something of Her's is at work (docs/her-team.md §15.6): the dots and who is at work, swept by
 * one light. Her while she answers, then her sub-agents at work by name. One sub-agent opens its record; several take
 * turns, with their number and a menu listing them all and Progress.
 */
@Composable
fun HerTyping(her: Boolean = true, agents: List<HerBusyBubble.Agent> = emptyList()) {
    val model = LocalModel.current
    val p = colors
    val active = sceneActive()
    val still = reduceMotion()
    var turn by remember { mutableIntStateOf(0) }
    if (agents.size > 1 && !still) LaunchedEffect(agents.size) {
        while (true) {
            delay(2500)
            turn++
        }
    }
    @Composable
    fun Line(end: @Composable () -> Unit) {
        Row(
            Modifier.heightIn(min = 44.dp).background(p.reply, Capsule).border(0.5.dp, p.separator, Capsule).padding(horizontal = 15.dp),
            horizontalArrangement = Arrangement.spacedBy(10.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Row(Modifier.shimmer(true, paused = !active), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                Row(horizontalArrangement = Arrangement.spacedBy(3.dp)) {
                    repeat(3) { Box(Modifier.size(5.dp).background(if (still) p.secondaryLabel else p.label, CircleShape)) }
                }
                if (agents.isNotEmpty()) {
                    val name = agents[if (agents.size > 1) turn % agents.size else 0].name
                    T(name, style = Type.subheadline, color = if (still) p.secondaryLabel else p.label, maxLines = 1)
                }
            }
            end()
        }
    }
    Box(Modifier.testTag("her-typing")) {
        when {
            agents.isEmpty() -> Line {}
            agents.size == 1 -> Box(Modifier.tap(label = L("Sub-agent · %@, at work", agents[0].name)) { model.path = model.path + Route.ProgressAgent(agents[0].id) }) {
                Line { Sym("chevron.right", 11.dp, color = p.tertiaryLabel) }
            }
            else -> io.hermesh.android.ui.PullDownMenu({
                buildList {
                    add(MenuItem.Heading(L("%lld sub-agents at work", agents.size.toLong())))
                    for (a in agents) add(MenuItem.Action(a.name) { model.path = model.path + Route.ProgressAgent(a.id) })
                    add(MenuItem.Divider)
                    add(MenuItem.Action(L("See All in Progress")) { model.path = model.path + Route.Progress })
                }
            }) { open ->
                Box(Modifier.tap(label = L("%lld sub-agents at work: %@", agents.size.toLong(), agents.joinToString { it.name }), onClick = open)) {
                    Line {
                        Row(horizontalArrangement = Arrangement.spacedBy(3.dp), verticalAlignment = Alignment.CenterVertically) {
                            T("${agents.size}", style = Type.footnote.monospacedDigits, color = p.tertiaryLabel)
                            Sym("chevron.up", 10.dp, color = p.tertiaryLabel)
                        }
                    }
                }
            }
        }
    }
}

/** The connection's trouble, as the conversation's last bubble: what is wrong, opening the diagnostics. */
@Composable
private fun HerConnectionBubble(notice: ConnectionNotice, machine: HerMachine, openDiagnostics: () -> Unit) {
    val p = colors
    val active = sceneActive()
    Row(
        Modifier.heightIn(min = 44.dp).background(p.reply, Capsule).border(0.5.dp, p.separator, Capsule)
            .tap(id = "connection-line", label = L("Opens connection diagnostics"), onClick = openDiagnostics).padding(horizontal = 15.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Row(Modifier.weight(1f, fill = false).shimmer(notice.retrying, paused = !active), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            if (notice.retrying) {
                Row(horizontalArrangement = Arrangement.spacedBy(3.dp)) { repeat(3) { Box(Modifier.size(5.dp).background(p.secondaryLabel, CircleShape)) } }
            } else {
                ConnectionGlyph(notice, 16.dp)
            }
            T(connectionNoticeWords(notice, machine), style = Type.subheadline, color = p.secondaryLabel, maxLines = 1)
        }
        Sym("chevron.right", 11.dp, color = p.tertiaryLabel)
    }
}

/** A new conversation, or one that can't be read now: Her's mark, her name, and a line; or the wait. */
@Composable
private fun HerEmpty(chat: HerChat, machine: HerMachine, loading: Boolean, notice: ConnectionNotice?, openDiagnostics: () -> Unit) {
    val p = colors
    val active = sceneActive()
    if (loading) {
        PageLoader(L("Reading the conversation…"), bare = true, modifier = Modifier.fillMaxSize())
        return
    }
    val name = chat.bot?.name ?: "Her"
    Column(Modifier.padding(horizontal = 40.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Mark(56.dp)
        T(name, style = Type.title3.semibold)
        T(
            if (herReachable(machine)) L("Hi, I’m %@. I work on %@. Tell me what you need, several things at once if you like.", name, machine.machineName)
            else L("This conversation is kept on %@. It shows once the machine is back.", machine.machineName),
            style = Type.subheadline, color = p.secondaryLabel, align = TextAlign.Center,
        )
        if (notice != null) {
            Row(
                Modifier.tap(id = "connection-line", label = L("Opens connection diagnostics"), onClick = openDiagnostics).padding(vertical = 4.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                ConnectionGlyph(notice, 18.dp)
                T(connectionNoticeWords(notice, machine), Modifier.shimmer(notice.retrying, paused = !active), style = Type.footnote, color = p.secondaryLabel, maxLines = 1)
                Sym("chevron.right", 10.dp, color = p.tertiaryLabel)
            }
        }
    }
}
