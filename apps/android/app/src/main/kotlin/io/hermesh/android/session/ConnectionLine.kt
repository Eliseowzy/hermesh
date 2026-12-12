package io.hermesh.android.session

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.currentStateAsState
import hermesh.local.v1.Local
import io.hermesh.android.LocalModel
import io.hermesh.android.her.HerChat
import io.hermesh.android.main.ConnectionDiagnosticsSheet
import io.hermesh.android.main.timerText
import io.hermesh.android.ui.MarkMotion
import io.hermesh.android.ui.MovingMark
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.inlineMarkdown
import io.hermesh.android.ui.reduceMotion
import io.hermesh.android.ui.shimmer
import io.hermesh.android.ui.tap
import io.hermesh.her.HerEnvState
import io.hermesh.kit.ConnectionFacts
import io.hermesh.kit.ConnectionNotice
import io.hermesh.kit.ConnectionWaits
import io.hermesh.kit.L
import io.hermesh.kit.connectionNotice
import io.hermesh.sessions.STEP_WAIT_TURN_GAP
import io.hermesh.sessions.SessionWaitKind
import io.hermesh.sessions.shouldShowStepWait
import kotlinx.coroutines.delay
import java.time.Duration
import java.time.Instant

/** Whether the app is in front (SwiftUI's scenePhase == .active). */
@Composable
fun sceneActive(): Boolean {
    val state by LocalLifecycleOwner.current.lifecycle.currentStateAsState()
    return state.isAtLeast(Lifecycle.State.RESUMED)
}

/**
 * Follows the connection a page uses while it is down (docs/connection-status-v2-demo.html): a short wait never shows,
 * and once shown it stays at least half a second (ConnectionWaits.SHOWN_AT_LEAST). Gives the current notice and an
 * action that opens the connection diagnostics to whichever inline status slot the page has.
 */
@Composable
fun FollowingConnection(
    machine: Local.Machine?,
    linkUp: Boolean,
    chat: HerChat? = null,
    state: HerEnvState? = null,
    content: @Composable (ConnectionNotice?, () -> Unit) -> Unit,
) {
    val model = LocalModel.current
    val active = sceneActive()
    var downSince by remember { mutableStateOf<Instant?>(null) }
    var shown by remember { mutableStateOf<ConnectionNotice?>(null) }
    var shownAt by remember { mutableStateOf(Instant.MIN) }
    var diagnosing by remember { mutableStateOf(false) }
    val still = reduceMotion()
    AnimatedContent(shown, transitionSpec = { fadeIn(tween(if (still) 150 else 200)) togetherWith fadeOut(tween(if (still) 150 else 200)) }, label = "connection") { notice ->
        content(notice) { diagnosing = true }
    }
    LaunchedEffect(linkUp, active, machine?.online, machine?.unreachable?.isNotEmpty()) {
        if (linkUp) downSince = null else if (downSince == null) downSince = Instant.now()
        while (true) {
            val now = Instant.now()
            val facts = ConnectionFacts(
                noNetwork = model.networkKind == "offline",
                relayUp = model.status.relayConnected,
                relayDownFor = model.relayDownSince?.let { Duration.between(it, now).toMillis() / 1000.0 } ?: 0.0,
                machineLocal = machine?.local ?: false,
                machineOnline = machine?.online ?: true,
                machineUnreachable = machine?.unreachable?.isNotEmpty() ?: false,
                linkUp = linkUp,
                linkDownFor = downSince?.let { Duration.between(it, now).toMillis() / 1000.0 } ?: 0.0,
            )
            val notice = if (active && !model.isDemo) connectionNotice(facts) else null
            if (notice != null) {
                if (shown == null) shownAt = now
                if (shown != notice) shown = notice
            } else if (shown != null) {
                val left = ConnectionWaits.SHOWN_AT_LEAST - Duration.between(shownAt, now).toMillis() / 1000.0
                if (left > 0) {
                    delay((left * 1000).toLong())
                    continue
                }
                shown = null
            }
            if (linkUp && shown == null) return@LaunchedEffect
            delay(250)
        }
    }
    PresentedSheet(diagnosing, dismiss = { diagnosing = false }, id = "connection-diagnostics") {
        ConnectionDiagnosticsSheet(machine, chat, state) { diagnosing = false }
    }
}

/** Active work on a session turn, merged in place with any connection notice at the end of the conversation. */
data class SessionWorkStatus(
    val text: String,
    val waitKind: SessionWaitKind = SessionWaitKind.FirstResponse,
    val since: Instant? = null,
    val quietSince: Instant? = null,
    val thinkingText: String? = null,
)

/**
 * The inline status line at the end of a session's conversation (or under the environment picker on a new session):
 * what the agent is doing while the connection is up, the connection state while idle and disconnected, or both in one
 * line while a running session reconnects. A tap on a connection notice opens the connection diagnostics.
 */
@Composable
fun ConnectionLine(machine: Local.Machine?, linkUp: Boolean, work: SessionWorkStatus? = null, centered: Boolean = false, modifier: Modifier = Modifier) {
    val p = colors
    val active = sceneActive()
    val wide = if (centered) Modifier else Modifier.fillMaxWidth()
    val align = if (centered) TextAlign.Center else TextAlign.Start
    FollowingConnection(machine, linkUp) { notice, openDiagnostics ->
        Box(modifier.then(wide), contentAlignment = if (centered) Alignment.Center else Alignment.CenterStart) {
            if (notice != null) {
                NoticeButton(notice, work?.text, machine, align, active, openDiagnostics)
            } else if (work != null) {
                val thinking = work.thinkingText
                Row(Modifier.testTag("thread-working"), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.Top) {
                    MovingMark(18.dp, MarkMotion.SEQ)
                    if (!thinking.isNullOrEmpty()) {
                        LiveThinkingView(thinking) {
                            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                T(work.text, Modifier.weight(1f, fill = false).shimmer(true, paused = !active), style = Type.footnote, color = p.secondaryLabel, maxLines = 2, align = align)
                                work.since?.let { Clock(it) }
                            }
                        }
                    } else {
                        WorkingLabel(work, Modifier.weight(1f, fill = !centered).shimmer(true, paused = !active), align)
                        work.since?.let { Clock(it) }
                    }
                }
            }
        }
    }
}

/** How long the turn has run, as Text(date, style: .timer) counts. */
@Composable
private fun Clock(since: Instant) {
    var tick by remember { mutableIntStateOf(0) }
    LaunchedEffect(since) {
        while (true) {
            delay(1000 - System.currentTimeMillis() % 1000)
            tick++
        }
    }
    tick.let {}
    T(timerText(Duration.between(since, Instant.now()).toMillis() / 1000.0), style = Type.footnote.copy(fontFeatureSettings = "tnum"), color = colors.tertiaryLabel, maxLines = 1)
}

/** The work's words; a step quiet for a while says how long it has waited, and on what. */
@Composable
private fun WorkingLabel(work: SessionWorkStatus, modifier: Modifier, align: TextAlign) {
    val p = colors
    val quiet = work.quietSince
    val since = work.since
    if (quiet != null && (since == null || Duration.between(since, quiet).toMillis() / 1000.0 >= STEP_WAIT_TURN_GAP)) {
        var now by remember { mutableStateOf(Instant.now()) }
        LaunchedEffect(quiet) {
            while (true) {
                now = Instant.now()
                delay(1000)
            }
        }
        val secs = shouldShowStepWait(since, quiet, now)
        val text = if (secs != null) {
            val elapsed = stepClockText(secs.toInt())
            when (work.waitKind) {
                SessionWaitKind.GeneratingContent -> L("Generating content (step %@)…", elapsed)
                SessionWaitKind.AnalyzingResults -> L("Analyzing results (step %@)…", elapsed)
                SessionWaitKind.FirstResponse -> L("Waiting for model response (step %@)…", elapsed)
            }
        } else {
            work.text
        }
        T(text, modifier, style = Type.footnote, color = p.secondaryLabel, maxLines = 2, align = align)
    } else {
        T(work.text, modifier, style = Type.footnote, color = p.secondaryLabel, maxLines = 2, align = align)
    }
}

private fun stepClockText(totalSeconds: Int): String {
    val s = maxOf(0, totalSeconds)
    val h = s / 3600
    val m = (s % 3600) / 60
    val sec = s % 60
    return if (h > 0) "%d:%02d:%02d".format(h, m, sec) else "%d:%02d".format(m, sec)
}

@Composable
private fun NoticeButton(notice: ConnectionNotice, workText: String?, machine: Local.Machine?, align: TextAlign, active: Boolean, openDiagnostics: () -> Unit) {
    val p = colors
    Row(
        Modifier
            .tap(id = "connection-line", onClick = openDiagnostics)
            .semantics { contentDescription = L("Opens connection diagnostics") }
            .padding(vertical = 3.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalAlignment = Alignment.Top,
    ) {
        Box(Modifier.heightIn(min = 18.dp), contentAlignment = Alignment.Center) { ConnectionGlyph(notice, 18.dp) }
        val text = if (workText != null && notice.retrying) {
            AnnotatedString(stripTrailingEllipsis(workText) + " · ") + connectionNoticeWords(notice, machine)
        } else {
            connectionNoticeWords(notice, machine)
        }
        T(
            text, Modifier.weight(1f, fill = false).shimmer(workText != null && notice.retrying || notice.retrying, paused = !active),
            style = Type.footnote, color = p.secondaryLabel, maxLines = if (workText == null) 1 else 2, align = align,
        )
        Sym("chevron.right", 9.dp, Modifier.padding(top = 4.dp), color = p.tertiaryLabel)
    }
}

/** The glyph before a connection notice: what is wrong, or the mark waiting while it is tried again. */
@Composable
fun ConnectionGlyph(notice: ConnectionNotice, markSize: androidx.compose.ui.unit.Dp) {
    val p = colors
    when (notice) {
        ConnectionNotice.NoNetwork -> Sym("wifi.slash", 13.dp, color = p.orange)
        ConnectionNotice.CantReachHermesh -> Sym("icloud.slash", 13.dp, color = p.orange)
        ConnectionNotice.Offline -> Box(Modifier.size(8.dp).border(1.5.dp, p.secondaryLabel, CircleShape))
        ConnectionNotice.Connecting, ConnectionNotice.NotResponding -> MovingMark(markSize, MarkMotion.WAIT)
    }
}

/** What a connection notice says, with the machine's name in bold. */
fun connectionNoticeWords(notice: ConnectionNotice, machine: Local.Machine?): AnnotatedString {
    val name = machine?.let { it.machineName.ifEmpty { it.machineId } }
    return when (notice) {
        ConnectionNotice.NoNetwork -> AnnotatedString(L("No network connection"))
        ConnectionNotice.Connecting -> AnnotatedString(name?.let { L("Connecting to %@…", it) } ?: L("Connecting to Hermesh…"))
        ConnectionNotice.CantReachHermesh -> AnnotatedString(L("Can’t reach Hermesh · Retrying"))
        ConnectionNotice.Offline -> inlineMarkdown(L("**%@** is offline · messages wait until it’s back", name ?: ""))
        ConnectionNotice.NotResponding -> inlineMarkdown(L("**%@** isn’t responding · Retrying", name ?: ""))
    }
}

private fun stripTrailingEllipsis(text: String) = when {
    text.endsWith("…") -> text.dropLast(1)
    text.endsWith("...") -> text.dropLast(3)
    else -> text
}

/**
 * Live chain-of-thought preview under the active working line: the latest three lines anchored to the bottom with a
 * top fade when overflowing, opened inline on a tap to a view that scrolls. Goes once thinking ends.
 */
@Composable
fun LiveThinkingView(text: String, header: @Composable () -> Unit) {
    val p = colors
    val body = text.trim()
    var open by remember { mutableStateOf(false) }
    var atEnd by remember { mutableStateOf(true) }
    var measured by remember { mutableIntStateOf(0) }
    val density = LocalDensity.current
    val line = with(density) { (19f * fontScale).dp }
    val peek = line * 3
    val measuredDp = with(density) { measured.toDp() }
    val overflows = measuredDp > peek + 1.dp
    Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
        if (body.isEmpty()) {
            header()
            return@Column
        }
        Row(
            Modifier
                .tap(id = "live-thinking-toggle") {
                    atEnd = true
                    open = !open
                }
                .semantics { stateDescription = if (open) "expanded" else "collapsed" },
            horizontalArrangement = Arrangement.spacedBy(4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(Modifier.weight(1f, fill = false)) { header() }
            Sym("chevron.down", 9.dp, Modifier.rotate(if (open) 0f else -90f), color = p.tertiaryLabel)
        }
        val scroll = rememberScrollState()
        // Kept at its end as it grows, unless the owner scrolled up in it.
        LaunchedEffect(body, open, scroll.maxValue) { if (!open || atEnd) scroll.scrollTo(scroll.maxValue) }
        LaunchedEffect(scroll) { snapshotFlow { scroll.maxValue - scroll.value < with(density) { 12.dp.roundToPx() } }.collect { if (open) atEnd = it } }
        val height = if (open) maxOf(measuredDp, line).coerceAtMost(220.dp) else if (measured > 0) minOf(measuredDp, peek) else peek
        Box(
            Modifier
                .fillMaxWidth()
                .height(height)
                .clipToBounds()
                .then(
                    if (!open && overflows) {
                        Modifier.graphicsLayer(compositingStrategy = CompositingStrategy.Offscreen).drawWithContent {
                            drawContent()
                            drawRect(Brush.verticalGradient(0f to Color.Transparent, (22.dp.toPx() / size.height) to Color.Black), blendMode = BlendMode.DstIn)
                        }
                    } else {
                        Modifier
                    },
                )
                .verticalScroll(scroll, enabled = open)
                .testTag("live-thinking-body"),
        ) {
            SelectionContainer {
                T(body, Modifier.fillMaxWidth().onSizeChanged { measured = it.height }, style = Type.footnote.copy(lineHeight = Type.footnote.lineHeight * 1.0f), color = p.secondaryLabel)
            }
        }
    }
}
