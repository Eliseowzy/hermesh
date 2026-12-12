package io.hermesh.android.her

import android.icu.text.MeasureFormat
import android.icu.util.Measure
import android.icu.util.MeasureUnit
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.main.timerText
import io.hermesh.android.session.Caret
import io.hermesh.android.session.DoneLine
import io.hermesh.android.session.FailLine
import io.hermesh.android.session.FailedCard
import io.hermesh.android.session.MarkdownText
import io.hermesh.android.session.OutputText
import io.hermesh.android.session.PanelButton
import io.hermesh.android.session.PromptBubble
import io.hermesh.android.session.ReplyCopyButton
import io.hermesh.android.session.ToolFold
import io.hermesh.android.session.ToolLine
import io.hermesh.android.session.TurnNote
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.ButtonLook
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.LabeledRow
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PageLoader
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Section
import io.hermesh.android.ui.SheetBar
import io.hermesh.android.ui.SheetHeight
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.reduceMotion
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.shimmer
import io.hermesh.android.ui.tap
import io.hermesh.her.HerAgent
import io.hermesh.her.HerAgentPost
import io.hermesh.her.HerAgentState
import io.hermesh.her.HerLaunch
import io.hermesh.her.HerMachine
import io.hermesh.her.HerProgressGroup
import io.hermesh.her.HerProgressParent
import io.hermesh.her.HerProgressTask
import io.hermesh.her.HerStep
import io.hermesh.her.HerToolState
import io.hermesh.her.HerToolStep
import io.hermesh.her.JSON
import io.hermesh.her.herAgentBrief
import io.hermesh.her.herAgentCalls
import io.hermesh.her.herAgentElapsed
import io.hermesh.her.herAgentHistoryCursor
import io.hermesh.her.herAgentPost
import io.hermesh.her.herAgentState
import io.hermesh.her.herAgentTitle
import io.hermesh.her.herAgentTokens
import io.hermesh.her.herEnvironments
import io.hermesh.her.herPendingApproval
import io.hermesh.her.herPick
import io.hermesh.her.herReachable
import io.hermesh.her.herSteps
import io.hermesh.kit.L
import io.hermesh.kit.Strings
import io.hermesh.sessions.agoText
import io.hermesh.sessions.shortTime
import io.hermesh.sessions.tokensText
import kotlinx.coroutines.launch
import java.time.Instant

// Progress (docs/her-team.md §15): the work Her sent out to her sub-agents as a feed, one post a piece of work, with
// what set it off at its foot; behind a post the whole record of that piece of work. Everything is read from the
// conversation the app already follows for Her (HerChat: her sub-agents' own conversations come with it), so the
// pages ask her for nothing more. Coding sessions she started are not here: they are on their own pages. As iOS's
// ProgressPage.swift.

/** How a post stands: its sub-agent's state. */
private enum class Stand {
    STARTING, RUNNING, WAITING, DONE, FAILED, STOPPED;

    val atWork: Boolean get() = this == RUNNING || this == STARTING

    /** It waits for the owner, or could not go on: the posts that carry a mark, above the rest. */
    val needsOwner: Boolean get() = this == WAITING || this == FAILED

    val words: String
        get() = when (this) {
            STARTING -> L("Starting")
            RUNNING -> L("In progress")
            WAITING -> L("Needs your approval")
            DONE -> L("Done")
            FAILED -> L("Failed")
            STOPPED -> L("Stopped")
        }

    companion object {
        fun of(s: HerAgentState): Stand = when (s) {
            HerAgentState.STARTING -> STARTING
            HerAgentState.RUNNING -> RUNNING
            HerAgentState.WAITING -> WAITING
            HerAgentState.DONE -> DONE
            HerAgentState.FAILED -> FAILED
            HerAgentState.STOPPED -> STOPPED
        }
    }
}

private fun stand(t: HerProgressTask): Stand = when (t) {
    is HerProgressTask.Agent -> Stand.of(herAgentState(t.launch))
}

/** "13m 7s": a time in its two largest units (iOS: Duration's units, narrow). */
private fun tookText(ms: Double): String {
    val s = maxOf(1L, Math.round(ms / 1000))
    val h = s / 3600
    val m = s / 60 % 60
    val sec = s % 60
    return units(
        MeasureFormat.FormatWidth.NARROW,
        when {
            h > 0 -> listOf(h to MeasureUnit.HOUR, m to MeasureUnit.MINUTE)
            m > 0 -> listOf(m to MeasureUnit.MINUTE, sec to MeasureUnit.SECOND)
            else -> listOf(sec to MeasureUnit.SECOND)
        },
    )
}

/** "21 min": how long something has been at work, in its largest unit (iOS: Duration's units, abbreviated). */
private fun workedText(ms: Double): String {
    val s = maxOf(1L, (ms / 1000).toLong())
    return units(
        MeasureFormat.FormatWidth.SHORT,
        listOf(
            when {
                s >= 3600 -> s / 3600 to MeasureUnit.HOUR
                s >= 60 -> s / 60 to MeasureUnit.MINUTE
                else -> s to MeasureUnit.SECOND
            },
        ),
    )
}

/** The amounts that aren't zero, in the app's language. */
private fun units(width: MeasureFormat.FormatWidth, parts: List<Pair<Long, MeasureUnit>>): String =
    MeasureFormat.getInstance(Strings.locale, width).formatMeasures(*parts.filter { it.first > 0 }.map { Measure(it.first, it.second) }.toTypedArray())

private fun whenText(ts: Double, now: Instant): String = shortTime(Instant.ofEpochMilli(ts.toLong()), now)

private fun parentTime(g: HerProgressGroup): Double = when (val p = g.parent) {
    is HerProgressParent.User -> p.ts
    is HerProgressParent.Routine -> p.ts
    HerProgressParent.Earlier -> 0.0
}

/** A piece of work as the feed shows it: the work, what set it off, how it stands, and what its post says. */
private class Post(val task: HerProgressTask, val group: HerProgressGroup, val stand: Stand, val agent: HerAgentPost, val at: Double) {
    val id: String get() = task.id
    val title: String
        get() = when (task) {
            is HerProgressTask.Agent -> herAgentTitle(task.launch)
        }
}

private fun posts(groups: List<HerProgressGroup>): List<Post> = groups.flatMap { g ->
    g.tasks.map { t ->
        when (t) {
            is HerProgressTask.Agent -> Post(t, g, stand(t), herAgentPost(t.launch), t.launch.agent?.since ?: parentTime(g))
        }
    }
}

/** The page Progress on Her's page opens, pushed over her conversation: her environment as her page shows it. */
@Composable
fun ProgressPage() {
    val model = LocalModel.current
    val m = herPick(herEnvironments(model.machines), model.her.machine)
    if (m == null) {
        Page(L("Progress"), background = colors.background) {
            item {
                Unavailable("waveform.path.ecg", L("Her isn’t on"), L("The work Her sends out shows here once she runs on one of your machines."), Modifier.padding(top = 120.dp))
            }
        }
        return
    }
    androidx.compose.runtime.key(m.machineId) { ProgressBoard(m) }
}

/** The feed: what needs the owner, then what is at work now, then what ended; the latest first in each. */
@Composable
private fun ProgressBoard(machine: HerMachine) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    val chat = model.her.chat(machine.machineId, model.her.conversation, model)
    var source by remember { mutableStateOf<String?>(null) }
    val all = posts(chat.progress).sortedByDescending { it.at }
    val need = all.filter { it.stand.needsOwner }
    val working = all.filter { it.stand.atWork }
    val ended = all.filter { !it.stand.needsOwner && !it.stand.atWork }
    HerConnections(chat, machine)
    fun open(task: HerProgressTask) {
        when (task) {
            is HerProgressTask.Agent -> task.launch.agent?.let { model.path = model.path + Route.ProgressAgent(it.id) }
        }
    }
    Page(L("Progress"), Modifier.testTag("progress"), background = p.background) {
        if (chat.session == null) {
            item(key = "not-read") {
                Box(Modifier.fillMaxWidth().padding(top = 60.dp), contentAlignment = Alignment.Center) {
                    if (herReachable(machine)) {
                        PageLoader(L("Reading the conversation…"), bare = true)
                    } else {
                        Unavailable("wifi.slash", L("%@ is offline", machine.machineName), L("The work Her sent out shows here once the machine is back."))
                    }
                }
            }
        } else if (all.isEmpty()) {
            item(key = "empty") {
                Column(
                    Modifier.fillMaxWidth().padding(start = 24.dp, end = 24.dp, top = 60.dp).semantics(mergeDescendants = true) {}.testTag("progress-empty"),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    HerAvatar(56.dp, asleep = !chat.convUp)
                    T(L("No work sent out yet"), style = Type.headline)
                    T(
                        if (chat.convUp) L("Give Her something to do: each part she sends out shows up here.") else L("The work Her sent out shows here once the machine is back."),
                        style = Type.subheadline, color = p.secondaryLabel, align = TextAlign.Center,
                    )
                }
            }
        }
        // Each part's title, then its posts; a part with none is left out. A post keeps one key wherever it moves.
        for ((title, list) in listOf(L("Needs you") to need, L("Now") to working, L("Earlier") to ended)) {
            if (list.isEmpty()) continue
            item(key = "part:$title") {
                T(title, Modifier.padding(start = 20.dp, end = 20.dp, top = 24.dp).semantics { heading() }, style = Type.footnote.semibold, color = p.secondaryLabel)
            }
            for (post in list) {
                item(key = post.id) {
                    Box(Modifier.padding(horizontal = 20.dp)) { PostView(post, ::open) { source = post.group.key } }
                }
            }
        }
        if (chat.live?.before != null && chat.convUp) {
            item(key = "earlier") {
                Box(Modifier.fillMaxWidth().heightIn(min = 44.dp).padding(top = 8.dp), contentAlignment = Alignment.Center) {
                    if (chat.paging) {
                        ActivityIndicator()
                    } else {
                        T(L("Earlier Work"), Modifier.tap(id = "progress-earlier") { scope.launch { chat.earlier() } }.padding(10.dp), style = Type.subheadline, color = p.accent)
                    }
                }
            }
        }
        item(key = "end") { Spacer(Modifier.height(40.dp)) }
    }
    SourceSheet(chat, machine.machineId, source, null, { source = null }) { task ->
        source = null
        open(task)
    }
}

/**
 * A post: its title, a few lines of how it goes, one piece that shows where it stands, and at its foot one time (how
 * long it has worked, or how long ago it ended) with the tokens it used, and ⓘ, which shows what set it off in a
 * sheet. Only one that needs the owner carries a mark.
 */
@Composable
private fun PostView(post: Post, open: (HerProgressTask) -> Unit, why: () -> Unit) {
    val p = colors
    val words = post.agent.words
    val canOpen = when (post.task) {
        is HerProgressTask.Agent -> post.task.launch.agent != null
    }
    val used = when (post.task) {
        is HerProgressTask.Agent -> post.task.launch.agent?.let { herAgentTokens(it) } ?: 0
    }
    Column(Modifier.fillMaxWidth().padding(top = 16.dp)) {
        Column(
            Modifier.fillMaxWidth().tap(enabled = canOpen, id = "progress-card-${post.title}", label = listOfNotNull(post.title, post.stand.words, words).joinToString(", ")) { open(post.task) },
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                if (post.stand.needsOwner) Box(Modifier.size(8.dp).background(if (post.stand == Stand.WAITING) p.orange else p.red, CircleShape))
                T(post.title, style = Type.headline, maxLines = 2)
            }
            if (words != null) T(words, style = Type.subheadline, color = p.secondaryLabel, maxLines = 4)
        }
        PostPiece(post) { open(post.task) }
        Row(Modifier.padding(top = 2.dp), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
            PostTime(post)
            if (used > 0) {
                T(
                    "· " + tokensText(used.toLong()),
                    Modifier.semantics { contentDescription = L("%@ tokens", tokensText(used.toLong())) },
                    style = Type.footnote.monospacedDigits, color = p.tertiaryLabel,
                )
            }
            Spacer(Modifier.weight(1f))
            val earlier = post.group.parent == HerProgressParent.Earlier
            Box(
                Modifier.size(44.dp).tap(enabled = !earlier, id = "progress-why", label = L("Where it came from"), onClick = why),
                contentAlignment = Alignment.Center,
            ) { Sym("info.circle", 20.dp, color = if (earlier) p.tertiaryLabel else p.secondaryLabel) }
        }
        Box(Modifier.fillMaxWidth().height(0.5.dp).background(p.separator))
    }
}

/** What shows where a post stands: the step it is on while it works, what waits for the owner, what it made. */
@Composable
private fun PostPiece(post: Post, open: () -> Unit) {
    val p = colors
    when (post.stand) {
        Stand.STARTING -> Well { T(L("Starting…"), style = Type.subheadline, color = p.secondaryLabel) }
        Stand.RUNNING -> Well(Modifier.tap(id = "progress-now", onClick = open)) {
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                StepBeat(post.agent.calls)
                val now = post.agent.now
                if (now != null) StepWords(now) else T(L("Thinking about the next step"), style = Type.subheadline, color = p.secondaryLabel)
            }
        }
        Stand.WAITING -> Well {
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                T(L("Needs your approval"), Modifier.weight(1f), style = Type.subheadline, color = p.orange)
                SmallButton(L("Review"), look = ButtonLook.PROMINENT, id = "progress-review", onClick = open)
            }
        }
        Stand.DONE -> {
            val files = post.agent.files
            val first = files.firstOrNull()
            if (first != null) {
                Well(Modifier.tap(id = "progress-files", onClick = open)) {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                        Sym("doc", 15.dp, color = p.secondaryLabel)
                        T(first.substringAfterLast('/'), Modifier.weight(1f), style = Type.subheadline, maxLines = 1)
                        if (files.size > 1) T(L("%lld files", files.size.toLong()), style = Type.subheadline, color = p.secondaryLabel)
                    }
                }
            }
        }
        else -> {}
    }
}

/** The well a post's piece sits in. */
@Composable
private fun Well(modifier: Modifier = Modifier, content: @Composable () -> Unit) {
    Box(
        Modifier.padding(top = 12.dp).fillMaxWidth().heightIn(min = 44.dp).background(colors.secondaryBackground, Rounded(16.dp)).then(modifier)
            .padding(horizontal = 14.dp, vertical = 12.dp),
        contentAlignment = Alignment.CenterStart,
    ) { content() }
}

/** A sub-agent's calls as bars, the last beating while it works: at most the last eight. */
@Composable
private fun StepBeat(count: Int) {
    val heights = listOf(8, 12, 8, 16, 11, 8, 16, 12, 16, 11, 8, 14)
    val n = count.coerceIn(1, 8)
    val still = reduceMotion()
    val t by io.hermesh.android.ui.clockSeconds(!still)
    Row(Modifier.height(18.dp), horizontalArrangement = Arrangement.spacedBy(3.dp), verticalAlignment = Alignment.Bottom) {
        for (i in 0 until n) {
            val last = i == n - 1
            val h = heights[((count - n + i) % heights.size + heights.size) % heights.size]
            // The last bar beats, down to 45% and back, every 1.8 s.
            val scale = if (last && !still) {
                val phase = (t % 1.8) / 0.9
                val x = if (phase <= 1.0) phase else 2.0 - phase
                (1.0 - 0.55 * (0.5 - 0.5 * Math.cos(Math.PI * x))).toFloat()
            } else 1f
            Box(
                Modifier.width(4.dp).height(h.dp).graphicsLayer {
                    scaleY = scale
                    transformOrigin = androidx.compose.ui.graphics.TransformOrigin(0.5f, 1f)
                }.background(colors.accent.copy(alpha = if (last) 1f else 0.34f), Capsule),
            )
        }
    }
}

/** The time at a post's foot: while it works, how long it has, in the accent; else how long ago it ended. */
@Composable
private fun PostTime(post: Post) {
    val model = LocalModel.current
    val p = colors
    val now = model.now.toEpochMilli().toDouble()
    if (post.stand.atWork || post.stand == Stand.WAITING) {
        val since = when (post.task) {
            is HerProgressTask.Agent -> post.task.launch.agent?.since ?: post.at
        }
        T(workedText(now - since), style = Type.footnote.monospacedDigits, color = if (post.stand == Stand.WAITING) p.secondaryLabel else p.accent, maxLines = 1)
    } else {
        T(agoText(Instant.ofEpochMilli(post.at.toLong()), model.now), style = Type.footnote.monospacedDigits, color = p.tertiaryLabel, maxLines = 1)
    }
}

/** What set the work off, at the foot of a sub-agent's info: a tap shows it whole. */
@Composable
private fun FromLine(group: HerProgressGroup, action: () -> Unit) {
    val model = LocalModel.current
    val p = colors
    val origin = when (val g = group.parent) {
        is HerProgressParent.User -> L("You %@ · %@", whenText(g.ts, model.now), g.text)
        is HerProgressParent.Routine -> L("Scheduled task “%@” · %@", g.name, whenText(g.ts, model.now))
        HerProgressParent.Earlier -> L("Asked earlier")
    }
    Row(
        Modifier.fillMaxWidth().heightIn(min = 44.dp).tap(enabled = group.parent != HerProgressParent.Earlier, id = "progress-from", onClick = action)
            .padding(horizontal = 16.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Row(
            Modifier.height(28.dp).background(p.secondaryBackground, Capsule).padding(start = 9.dp, end = 11.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym("text.bubble", 12.dp, color = p.tertiaryLabel)
            T(origin, style = Type.footnote, color = p.secondaryLabel, maxLines = 1)
        }
    }
}

/**
 * What set work off, shown whole in a sheet: what the owner said and when, what Her said back, and everything it sent
 * out, each as it stands; a tap opens one. here: the piece of work being looked at, marked as such.
 */
@Composable
private fun SourceSheet(chat: HerChat, machineID: String, key: String?, here: String?, close: () -> Unit, open: (HerProgressTask) -> Unit) {
    val model = LocalModel.current
    val p = colors
    // Kept while the sheet goes down.
    var shownKey by remember { mutableStateOf(key) }
    if (key != null) shownKey = key
    val group = chat.progress.firstOrNull { it.key == shownKey }
    PresentedSheet(key != null, close, id = "progress-source", height = SheetHeight.MEDIUM) {
        val title = when (group?.parent) {
            is HerProgressParent.User -> L("What you said")
            is HerProgressParent.Routine -> L("What set it off")
            else -> ""
        }
        SheetBar(title, close)
        val subtitle = when (val g = group?.parent) {
            is HerProgressParent.User -> L("%@ · to Her", whenText(g.ts, model.now))
            is HerProgressParent.Routine -> L("Scheduled task “%@” · %@", g.name, whenText(g.ts, model.now))
            else -> ""
        }
        if (subtitle.isNotEmpty()) T(subtitle, Modifier.fillMaxWidth().padding(bottom = 6.dp), style = Type.caption, color = p.secondaryLabel, align = TextAlign.Center)
        if (group == null) return@PresentedSheet
        Column(
            Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 20.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            (group.parent as? HerProgressParent.User)?.let { u ->
                Box(Modifier.fillMaxWidth().padding(start = 40.dp), contentAlignment = Alignment.CenterEnd) {
                    SelectionContainer {
                        T(u.text, Modifier.background(p.bubble, Rounded(20.dp)).padding(horizontal = 15.dp, vertical = 10.dp), style = Type.body, color = p.bubbleText)
                    }
                }
            }
            group.said?.let { said ->
                Row(Modifier.padding(end = 40.dp), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.Bottom) {
                    HerAvatar(26.dp)
                    SelectionContainer {
                        T(said, Modifier.background(p.reply, Rounded(20.dp)).padding(horizontal = 15.dp, vertical = 10.dp), style = Type.body)
                    }
                }
            }
            if (group.tasks.size > 1) {
                T(L("This sent out %lld", group.tasks.size.toLong()), Modifier.padding(start = 8.dp, end = 8.dp, top = 6.dp), style = Type.footnote, color = p.secondaryLabel)
                Column(Modifier.fillMaxWidth().background(p.secondaryBackground.copy(alpha = 0.6f), Rounded(22.dp)).padding(4.dp)) {
                    for (task in group.tasks) SourceRow(task, task.id == here) { if (task.id != here) open(task) }
                }
            }
            group.run?.let { run ->
                PanelButton(L("Open This Run"), Modifier.fillMaxWidth().padding(top = 4.dp), prominent = false, id = "progress-open-run") {
                    close()
                    model.path = model.path + Route.RoutineRun(run.routineID, run.runID)
                }
            }
            PanelButton(L("Open the Conversation"), Modifier.fillMaxWidth().padding(top = 4.dp), prominent = false) {
                close()
                model.openHer(machineID)
            }
        }
    }
}

@Composable
private fun SourceRow(task: HerProgressTask, mine: Boolean, action: () -> Unit) {
    val p = colors
    val s = stand(task)
    val title = when (task) {
        is HerProgressTask.Agent -> herAgentTitle(task.launch)
    }
    Row(
        Modifier.fillMaxWidth().heightIn(min = 52.dp).tap(onClick = action).semantics { selected = mine }.padding(horizontal = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.width(18.dp), contentAlignment = Alignment.Center) { StandMark(s) }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
            T(title, Modifier.shimmer(s.atWork), style = if (mine) Type.body.semibold else Type.body, maxLines = 1)
            T(s.words, style = Type.footnote, color = p.secondaryLabel, maxLines = 1)
        }
        if (mine) T(L("Here"), Modifier.background(p.fill2, Capsule).padding(horizontal = 8.dp, vertical = 2.dp), style = Type.caption, color = p.secondaryLabel)
        Sym("chevron.right", 11.dp, color = p.tertiaryLabel)
    }
}

/** A small mark of how work stands: a dot when it waits or failed, a check when done; none while it works. */
@Composable
private fun StandMark(stand: Stand) {
    val p = colors
    when (stand) {
        Stand.STARTING, Stand.RUNNING -> {}
        Stand.WAITING -> Box(Modifier.size(8.dp).background(p.orange, CircleShape))
        Stand.DONE -> Sym("checkmark", 12.dp, color = p.green)
        Stand.FAILED -> Box(Modifier.size(8.dp).background(p.red, CircleShape))
        Stand.STOPPED -> Box(Modifier.size(8.dp).background(p.tertiaryLabel, CircleShape))
    }
}

/** A call in words: what it did or does, and to what; a command as code. */
@Composable
private fun StepWords(tool: HerToolStep) {
    val p = colors
    val failed = tool.state == HerToolState.FAILED || tool.state == HerToolState.DENIED
    Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
        T(herStepVerb(tool), Modifier.shimmer(tool.state == HerToolState.LIVE), style = Type.subheadline, color = if (failed) p.red else p.secondaryLabel, maxLines = 1)
        T(tool.obj, style = if (tool.category == "execute") Type.footnote.monospaced else Type.subheadline, maxLines = 1)
    }
}

/** What a step does, as Progress and Her's busy bubble say it: "Reading", "Ran"; a refused one "Denied". */
fun herStepVerb(tool: HerToolStep): String {
    when (tool.state) {
        HerToolState.DENIED -> return L("Denied")
        HerToolState.CANCELLED -> return L("Not run")
        HerToolState.AWAITING -> return L("Needs approval:")
        else -> {}
    }
    val live = tool.state == HerToolState.LIVE
    return when (tool.category) {
        "read" -> if (live) L("Reading") else L("Read")
        "edit" -> if (live) L("Editing") else L("Edited")
        "delete" -> if (live) L("Deleting") else L("Deleted")
        "move" -> if (live) L("Moving") else L("Moved")
        "search" -> if (live) L("Searching") else L("Searched")
        "execute" -> if (live) L("Running") else L("Ran")
        "fetch" -> if (live) L("Fetching") else L("Fetched")
        else -> if (live) L("Calling") else L("Called")
    }
}

// A sub-agent's record

/**
 * A sub-agent's post opened, read as a session is: what Her asked of it on the right, then its words across the page
 * and what it did in between as grey lines, folded until opened, and how it ended. While it works, the bar at the
 * bottom says so, with Stop; what it asks the owner is answered there. How it stands, how long, its tokens and steps,
 * and what set it off are its info, a tap away. A long record's earlier part is read when asked for.
 */
@Composable
fun ProgressAgentPage(agentID: String) {
    val model = LocalModel.current
    val machine = herPick(herEnvironments(model.machines), model.her.machine) ?: return
    val chat = model.her.chat(machine.machineId, model.her.conversation, model)
    HerConnections(chat, machine)
    var info by remember { mutableStateOf(false) }
    var source by remember { mutableStateOf<String?>(null) }
    val found = chat.progress.firstNotNullOfOrNull { g ->
        g.tasks.firstNotNullOfOrNull { t -> (t as? HerProgressTask.Agent)?.launch?.takeIf { it.agent?.id == agentID }?.let { g to it } }
    }
    val agent = found?.second?.agent
    if (found == null || agent == null) {
        Page("", background = colors.background) {
            item {
                if (chat.session == null) {
                    PageLoader(L("Reading the conversation…"), modifier = Modifier.padding(top = 160.dp))
                } else {
                    Unavailable("tray", L("This record is gone"), modifier = Modifier.padding(top = 160.dp))
                }
            }
        }
        return
    }
    AgentRecord(chat, found.first, found.second, agent, { info = true })
    AgentInfoSheet(info, chat.bot?.name ?: "Her", found.first, found.second, agent, { info = false }) {
        info = false
        source = found.first.key
    }
    SourceSheet(chat, machine.machineId, source, found.second.callID, { source = null }) { task ->
        source = null
        when (task) {
            is HerProgressTask.Agent -> task.launch.agent?.id?.let { id ->
                if (id != agentID) model.path = model.path.dropLast(1) + Route.ProgressAgent(id)
            }
        }
    }
}

@Composable
private fun AgentRecord(chat: HerChat, group: HerProgressGroup, launch: HerLaunch, agent: HerAgent, openInfo: () -> Unit) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    var stopping by remember { mutableStateOf(false) }
    val state = Stand.of(herAgentState(launch))
    val rows = agentRows(herSteps(agent.view), agent.status == "running", state == Stand.FAILED)
    val asking = chat.live?.let { herPendingApproval(it) }
    val mine = asking?.agent?.id == agent.id
    val title = herAgentTitle(launch)
    val name = chat.bot?.name ?: "Her"
    val brief = herAgentBrief(launch)
    // her sent none of its history (launched before the conversation's last items): its last steps, read now.
    LaunchedEffect(agent.id, chat.convUp) { if (chat.convUp && agent.view.entries.isEmpty()) chat.earlier(agent.id) }
    val list = rememberLazyListState()
    var bottomHeight by remember { mutableStateOf(0) }
    val density = androidx.compose.ui.platform.LocalDensity.current
    // Follows the end while it is there: a new step comes into view.
    var atEnd by remember { mutableStateOf(true) }
    LaunchedEffect(list) {
        snapshotFlow { !list.canScrollForward }.collect { atEnd = it }
    }
    LaunchedEffect(rows.size, rows.lastOrNull()?.id) { if (atEnd) list.scrollToItem(Int.MAX_VALUE.coerceAtMost(maxOf(0, list.layoutInfo.totalItemsCount - 1))) }
    Box(Modifier.fillMaxSize().background(p.background)) {
        Page(
            title,
            Modifier.testTag("progress-record"),
            background = p.background,
            state = list,
            principal = {
                Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    T(title, style = Type.subheadline.semibold, maxLines = 1)
                    T(L("Sub-agent · %@", state.words), Modifier.testTag("progress-state"), style = Type.caption2, color = p.secondaryLabel, maxLines = 1)
                }
            },
            trailing = { BarButton("info.circle", L("Sub-agent Info"), "progress-info", onClick = openInfo) },
            contentPadding = PaddingValues(bottom = with(density) { bottomHeight.toDp() }),
        ) {
            if (brief.isNotEmpty()) {
                item(key = "brief") {
                    Box(Modifier.padding(start = 20.dp, end = 20.dp, top = 13.dp).testTag("progress-brief")) {
                        PromptBubble(brief, null) {
                            Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                                HerAvatar(16.dp)
                                T(name, style = Type.caption, color = p.secondaryLabel)
                            }
                        }
                    }
                }
            }
            if (chat.convUp && herAgentHistoryCursor(agent) != null) {
                item(key = "earlier") {
                    Box(Modifier.fillMaxWidth().heightIn(min = 44.dp).padding(top = 13.dp), contentAlignment = Alignment.Center) {
                        if (agent.id in chat.agentPaging) {
                            ActivityIndicator()
                        } else {
                            T(L("Earlier Steps"), Modifier.tap(id = "progress-earlier-steps") { scope.launch { chat.earlier(agent.id) } }.padding(10.dp), style = Type.subheadline, color = p.accent)
                        }
                    }
                }
            }
            for (row in rows) {
                item(key = row.id) { Box(Modifier.padding(start = 20.dp, end = 20.dp, top = 13.dp)) { AgentRowView(row) } }
            }
            item(key = "end") {
                Box(Modifier.padding(start = 20.dp, end = 20.dp, top = 13.dp, bottom = 21.dp)) {
                    when {
                        state == Stand.WAITING && !mine -> TurnNote(L("Another approval is ahead of this one; it shows here when its turn comes."))
                        state == Stand.FAILED -> FailedCard(L("It failed, and stopped here"), emptyList(), agent.error?.message ?: "") {}
                        state == Stand.STOPPED -> TurnNote(L("Stopped"))
                        state == Stand.DONE -> Box(Modifier.testTag("progress-done")) { DoneLine(L("Done; its last words went back to %@ as its report.", name)) }
                        else -> {}
                    }
                }
            }
        }
        Column(
            Modifier.align(Alignment.BottomCenter).fillMaxWidth().onSizeChangedHeight { bottomHeight = it }.navigationBarsPadding().imePadding(),
        ) {
            // What it asks is answered here, as under Her's conversation.
            if (asking != null && mine) {
                androidx.compose.runtime.key(asking.approval.callID) { HerApprovalPanel(chat, asking.approval, asking.agent, asking.waiting) }
            } else if (agent.status == "running" && chat.convUp) {
                LiveBar(L("Stop"), "progress-stop", stopping, {
                    stopping = true
                    scope.launch {
                        if (chat.op(JSON.obj("type" to "agent_interrupt", "agent" to agent.id))) model.show(L("Asked “%@” to stop", title))
                        stopping = false
                    }
                }) {
                    HerAvatar(20.dp, busy = true)
                    if (state == Stand.WAITING) {
                        T(L("Needs your approval"), style = Type.subheadline.semibold, maxLines = 1)
                    } else {
                        T(L("The sub-agent is working"), style = Type.subheadline.semibold, maxLines = 1)
                        Timer(agent.since, Type.subheadline.monospacedDigits, p.secondaryLabel)
                    }
                }
            }
        }
    }
}

private fun Modifier.onSizeChangedHeight(set: (Int) -> Unit): Modifier = this.then(Modifier.onSizeChanged { set(it.height) })

/** A running clock from since (ms), as iOS's Text(date, style: .timer): it ticks each second. */
@Composable
private fun Timer(since: Double, style: androidx.compose.ui.text.TextStyle, color: androidx.compose.ui.graphics.Color) {
    var now by remember { mutableStateOf(System.currentTimeMillis()) }
    LaunchedEffect(since) {
        while (true) {
            kotlinx.coroutines.delay(1000 - System.currentTimeMillis() % 1000)
            now = System.currentTimeMillis()
        }
    }
    T(timerText((now - since) / 1000), style = style, color = color, maxLines = 1)
}

/** The bar at the bottom while work goes on: what goes on, and Stop. As iOS's LiveBar. */
@Composable
private fun LiveBar(stop: String, stopID: String, disabled: Boolean, action: () -> Unit, content: @Composable () -> Unit) {
    val p = colors
    Row(
        Modifier.padding(start = 16.dp, end = 16.dp, bottom = 4.dp).fillMaxWidth().glass(Capsule).padding(start = 16.dp, end = 8.dp, top = 8.dp, bottom = 8.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        content()
        Spacer(Modifier.weight(1f))
        Row(
            Modifier.height(36.dp).glass(Capsule).tap(enabled = !disabled, id = stopID, label = stop, onClick = action).padding(horizontal = 14.dp).alpha(if (disabled) 0.4f else 1f),
            horizontalArrangement = Arrangement.spacedBy(5.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym("stop.fill", 12.dp, color = p.label)
            T(stop, style = Type.subheadline.medium)
        }
    }
}

/** A row of a sub-agent's record: a message to it or its own words, how a task ended, or its thoughts and calls in a row. */
private sealed class AgentRow {
    abstract val id: String

    data class Step(val step: HerStep, val copyText: String?) : AgentRow() {
        override val id: String get() = step.key
    }

    data class Work(val key: String, val items: List<HerStep>) : AgentRow() {
        override val id: String get() = key
    }
}

/** The rows of a sub-agent's record: its first message is the task, shown as what Her asked; a failure it stopped on is told once, under it all. */
private fun agentRows(all: List<HerStep>, running: Boolean, failed: Boolean): List<AgentRow> {
    val steps = if (all.firstOrNull()?.kind is HerStep.Kind.Said) all.drop(1) else all
    val last = if (failed) steps.indexOfLast { it.kind is HerStep.Kind.Ended }.takeIf { it >= 0 } else null
    val out = mutableListOf<AgentRow>()
    val roundTexts = mutableListOf<String>()
    var roundLastIdx: Int? = null
    fun flushRound() {
        val idx = roundLastIdx
        if (idx != null && roundTexts.isNotEmpty()) {
            (out[idx] as? AgentRow.Step)?.let { out[idx] = it.copy(copyText = roundTexts.joinToString("\n\n")) }
        }
        roundTexts.clear()
        roundLastIdx = null
    }
    steps.forEachIndexed { i, s ->
        if (i == last) return@forEachIndexed
        when (val k = s.kind) {
            is HerStep.Kind.Thinking, is HerStep.Kind.Tool -> {
                val prev = out.lastOrNull()
                if (prev is AgentRow.Work) out[out.size - 1] = prev.copy(items = prev.items + s) else out += AgentRow.Work(s.key, listOf(s))
            }
            is HerStep.Kind.Said -> {
                flushRound()
                out += AgentRow.Step(s, null)
            }
            is HerStep.Kind.Text -> {
                val trimmed = k.text.trim('\n')
                if (trimmed.isNotBlank()) {
                    roundTexts += trimmed
                    roundLastIdx = out.size
                }
                out += AgentRow.Step(s, null)
            }
            else -> out += AgentRow.Step(s, null)
        }
    }
    if (!running) flushRound()
    return out
}

@Composable
private fun AgentRowView(row: AgentRow) {
    when (row) {
        is AgentRow.Work -> if (row.items.size == 1) {
            WorkLine(row.items[0])
        } else {
            ToolFold(herWorkSummary(row.items), row.items.any { (it.kind as? HerStep.Kind.Tool)?.step?.state == HerToolState.LIVE }, row.items.map { it.key }) { key ->
                row.items.firstOrNull { it.key == key }?.let { WorkLine(it, inCard = true) }
            }
        }
        is AgentRow.Step -> when (val k = row.step.kind) {
            // What Her told it after it began: as what was sent to it.
            is HerStep.Kind.Said -> PromptBubble(k.text, null)
            is HerStep.Kind.Text -> Column(Modifier.padding(bottom = if (row.copyText != null) 2.dp else 8.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                MarkdownText(k.text, Modifier.fillMaxWidth())
                if (!row.copyText.isNullOrEmpty()) ReplyCopyButton(row.copyText)
            }
            is HerStep.Kind.Ended -> if (k.outcome == "failed") {
                FailLine(L("It failed, and stopped here"), k.error?.message ?: "")
            } else {
                TurnNote(L("This round was interrupted"))
            }
            else -> {}
        }
    }
}

/** "Read 3 files · Ran 2 commands": a run of thoughts and calls in one line, as a session's group of calls says it. Calls only, if there are any. */
private fun herWorkSummary(items: List<HerStep>): String {
    val tools = items.mapNotNull { (it.kind as? HerStep.Kind.Tool)?.step }
    val keys = if (tools.isEmpty()) items.map { "thinking" } else tools.map { if (it.state == HerToolState.DENIED) "denied" else it.category }
    val counts = LinkedHashMap<String, Int>()
    for (k in keys) counts[k] = (counts[k] ?: 0) + 1
    return counts.entries.joinToString(L("step-summary-separator")) { (k, n) ->
        val l = n.toLong()
        when (k) {
            "read" -> if (n == 1) L("Read 1 file") else L("Read %lld files", l)
            "edit" -> if (n == 1) L("Edited 1 file") else L("Edited %lld files", l)
            "delete" -> if (n == 1) L("Deleted 1 file") else L("Deleted %lld files", l)
            "move" -> if (n == 1) L("Moved 1 file") else L("Moved %lld files", l)
            "search" -> if (n == 1) L("Searched once") else L("Searched %lld times", l)
            "execute" -> if (n == 1) L("Ran 1 command") else L("Ran %lld commands", l)
            "fetch" -> if (n == 1) L("Fetched 1 page") else L("Fetched %lld pages", l)
            "denied" -> if (n == 1) L("Denied 1 action") else L("Denied %lld actions", l)
            "thinking" -> if (n == 1) L("Thought once") else L("Thought %lld times", l)
            else -> if (n == 1) L("Called 1 tool") else L("Called %lld tools", l)
        }
    }
}

/** A thought or a call on its line (ToolLine): a thought opens to its words, a call to its output. */
@Composable
private fun WorkLine(step: HerStep, inCard: Boolean = false) {
    var open by remember { mutableStateOf(false) }
    when (val k = step.kind) {
        is HerStep.Kind.Thinking -> {
            val words = if (k.redacted) "" else k.text.trim()
            ToolLine(
                L("Thought"), if (k.redacted) L("The provider keeps this reasoning private") else firstLine(words),
                shell = false, running = false, failed = false, output = words, inCard = inCard, open = open, setOpen = { open = it },
            )
        }
        is HerStep.Kind.Tool -> {
            val tool = k.step
            ToolLine(
                herStepVerb(tool), tool.obj, shell = tool.category == "execute", running = tool.state == HerToolState.LIVE,
                failed = tool.state == HerToolState.FAILED || tool.state == HerToolState.DENIED, input = tool.input, output = tool.output,
                inCard = inCard, open = open, setOpen = { open = it },
            )
        }
        else -> {}
    }
}

private fun firstLine(text: String): String = text.split('\n').map { it.trim() }.firstOrNull { it.isNotEmpty() } ?: ""

/**
 * A sub-agent's info, as a session's is: who sent it out, how it stands, how long it has worked or took, its tokens
 * and steps; and what set it off, which opens over the page.
 */
@Composable
private fun AgentInfoSheet(shown: Boolean, name: String, group: HerProgressGroup, launch: HerLaunch, agent: HerAgent, close: () -> Unit, source: () -> Unit) {
    val model = LocalModel.current
    val state = Stand.of(herAgentState(launch))
    val running = agent.status == "running"
    val now = model.now.toEpochMilli().toDouble()
    val took = herAgentElapsed(agent, now)
    PresentedSheet(shown, close, id = "progress-info-sheet", height = SheetHeight.MEDIUM) {
        SheetBar(L("Sub-agent Info"), close)
        Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState())) {
            Section(modifier = Modifier.testTag("progress-facts")) {
                LabeledRow(L("Sent out by"), name)
                LabeledRow(L("Status")) {
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                        StandMark(state)
                        T(state.words, Modifier.shimmer(state.atWork))
                    }
                }
                if (running) {
                    LabeledRow(L("Running for")) { Timer(agent.since, Type.body.monospacedDigits, colors.secondaryLabel) }
                } else {
                    LabeledRow(L("Took"), if (took > 0) tookText(took) else "—")
                }
                LabeledRow(L("Tokens"), tokensText(herAgentTokens(agent).toLong()))
                LabeledRow(L("Steps"), herAgentCalls(agent).toString())
            }
            Section(L("Set off by")) { FromLine(group, source) }
            Spacer(Modifier.height(24.dp))
        }
    }
}

/** A step of a routine's run. */
@Composable
fun StepRow(step: HerStep, open: Boolean, setOpen: (Boolean) -> Unit) {
    val p = colors
    @Composable
    fun Fold(openable: Boolean, words: @Composable () -> Unit) {
        Row(
            Modifier.fillMaxWidth().heightIn(min = 44.dp).tap(enabled = openable) { setOpen(!open) }
                .semantics { if (openable) stateDescription = if (open) L("Expanded") else L("Collapsed") }.padding(horizontal = 4.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(Modifier.weight(1f)) { words() }
            if (openable) Caret(open)
        }
    }
    when (val k = step.kind) {
        is HerStep.Kind.Thinking -> Column {
            Fold(!k.redacted) {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    T(L("Thought"), style = Type.subheadline, color = p.secondaryLabel, maxLines = 1)
                    T(if (k.redacted) L("The provider keeps this reasoning private") else firstLine(k.text), style = Type.subheadline, color = if (k.redacted) p.secondaryLabel else p.label, maxLines = 1)
                }
            }
            if (open && !k.redacted) {
                SelectionContainer {
                    T(k.text.trim(), Modifier.padding(bottom = 4.dp).fillMaxWidth().background(p.secondaryGroupedBackground, Rounded(12.dp)).padding(horizontal = 12.dp, vertical = 10.dp), style = Type.subheadline)
                }
            }
        }
        is HerStep.Kind.Tool -> {
            val tool = k.step
            val expandable = tool.input.isNotEmpty() || tool.output.isNotEmpty()
            Column {
                Fold(expandable) { StepWords(tool) }
                if (open && expandable) {
                    OutputText(
                        tool.input, tool.output, tool.state == HerToolState.LIVE, 320,
                        Modifier.padding(bottom = 4.dp).fillMaxWidth().background(p.code, Rounded(10.dp)).padding(10.dp).testTag("progress-output"),
                    )
                }
            }
        }
        is HerStep.Kind.Text -> Box(Modifier.padding(horizontal = 4.dp)) { MarkdownText(k.text) }
        is HerStep.Kind.Said -> Column(
            Modifier.fillMaxWidth().background(p.secondaryGroupedBackground, Rounded(20.dp)).padding(horizontal = 14.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            T(L("Her added"), style = Type.footnote, color = p.secondaryLabel)
            SelectionContainer { T(k.text, style = Type.callout) }
        }
        is HerStep.Kind.Ended -> if (k.outcome == "failed") {
            Column(
                Modifier.fillMaxWidth().background(p.secondaryGroupedBackground, Rounded(20.dp)).padding(14.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    Box(Modifier.size(8.dp).background(p.red, CircleShape))
                    T(L("It failed, and stopped here"), style = Type.footnote, color = p.red)
                }
                k.error?.let { SelectionContainer { T(it.message, style = Type.callout) } }
            }
        } else {
            T(L("This round was interrupted"), Modifier.padding(horizontal = 4.dp), style = Type.footnote, color = p.secondaryLabel)
        }
    }
}
