package io.hermesh.android.her

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import hermesh.session.v1.SessionOuterClass.SessionStatus
import io.hermesh.android.LocalModel
import io.hermesh.android.main.timerText
import io.hermesh.android.session.sceneActive
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.BadgeSize
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.ContextMenu
import io.hermesh.android.ui.Divider
import io.hermesh.android.ui.EnvironmentBadge
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.environmentState
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.shimmer
import io.hermesh.android.ui.tap
import io.hermesh.her.HerEnvState
import io.hermesh.her.HerItem
import io.hermesh.her.HerMachine
import io.hermesh.her.HerStatus
import io.hermesh.her.herChat
import io.hermesh.her.herState
import io.hermesh.her.herStatus
import io.hermesh.kit.L
import io.hermesh.sessions.ConversationTasks
import io.hermesh.sessions.EnvironmentConnectionState
import io.hermesh.sessions.Session
import io.hermesh.sessions.TeamState
import io.hermesh.sessions.agentShortTitle
import io.hermesh.sessions.agoText
import io.hermesh.sessions.conversationTasks
import io.hermesh.sessions.createdDate
import io.hermesh.sessions.displayTitle
import io.hermesh.sessions.isActive
import io.hermesh.sessions.isFailed
import io.hermesh.sessions.turnStartedDate
import io.hermesh.sessions.updatedDate
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.Duration
import java.time.Instant

// The capsule under Her's avatar (docs/her-team.md §17, docs/her-task-capsule-demo.html), and ⌄'s list of the
// conversation's tasks. As iOS's HerCapsule.swift.

/** The sessions the conversation holds a card of: Her started them there, or asked more of them there. */
fun herCardSessions(chat: HerChat): List<String> =
    (chat.session?.let(::herChat) ?: emptyList()).mapNotNull { (it.kind as? HerItem.Kind.Session)?.started?.sessionID }

private val CAPSULE_HEIGHT = 36.dp

/**
 * One thing at a time, the first that holds: Her's machine offline; Her's own status while she types, compacts or
 * retries; the most urgent state of the tasks this conversation holds a card of; her name while nothing goes on. Only
 * a state of the tasks is pressed: the state goes to the most urgent card (each tap within 5 seconds to the next), ⌄
 * lists them all.
 */
@Composable
fun HerCapsule(chat: HerChat, machine: HerMachine, name: String, listing: Boolean, setListing: (Boolean) -> Unit, modifier: Modifier = Modifier) {
    val model = LocalModel.current
    val p = colors
    val active = sceneActive()
    val scope = rememberCoroutineScope()
    var cursor by remember { mutableStateOf<Pair<String, Instant>?>(null) }
    var chip by remember { mutableStateOf<Pair<String, Session>?>(null) }
    var chipJob by remember { mutableStateOf<Job?>(null) }
    // Her's status ages (retrying shows after ten seconds): read each second while she retries, else each half minute.
    var now by remember { mutableStateOf(Instant.now()) }
    val retrying = chat.live?.live?.retryAt != null
    LaunchedEffect(retrying) {
        while (true) {
            delay(if (retrying) 1000 else 30_000)
            now = Instant.now()
        }
    }
    val state = herState(machine)
    val status = chat.live?.let { herStatus(it, now.toEpochMilli().toDouble()) }
    val tasks = conversationTasks(model.sessions, herCardSessions(chat), model.now)

    fun jump(t: ConversationTasks) {
        val list = t.active
        if (list.isEmpty()) return
        val was = cursor?.let { c -> if (Duration.between(c.second, Instant.now()).toMillis() < 5000) list.indexOfFirst { it.sessionId == c.first }.takeIf { it >= 0 } else null }
        val i = was?.let { (it + 1) % list.size } ?: 0
        cursor = list[i].sessionId to Instant.now()
        chat.revealMessage = "session:${list[i].sessionId}"
        chip = "${i + 1} / ${list.size}" to list[i]
        chipJob?.cancel()
        chipJob = scope.launch {
            delay(2000)
            chip = null
        }
    }

    Box(modifier, contentAlignment = Alignment.TopCenter) {
        @Composable
        fun Still(content: @Composable () -> Unit) {
            Row(
                Modifier.height(CAPSULE_HEIGHT).glass(Capsule).padding(horizontal = 14.dp).testTag("her-cap"),
                horizontalArrangement = Arrangement.spacedBy(7.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) { content() }
        }
        when {
            state is HerEnvState.Offline -> Still {
                // Offline, before anything: the machine's own icon, faded as the session list fades it, and when it was last seen.
                EnvironmentBadge(machine, BadgeSize.SM, tiled = false, showDot = false, state = EnvironmentConnectionState.Offline)
                T(state.lastSeen?.let { L("Offline · seen %@", agoText(it, model.now)) } ?: L("Offline"), style = Type.subheadline.medium, color = p.secondaryLabel, maxLines = 1)
            }
            // Her's own status, short-lived, alone: no state of the tasks, no ⌄, nothing to press.
            status != null -> Still { T(herStatusWords(status), Modifier.shimmer(true, paused = !active), style = Type.subheadline.medium, color = p.label, maxLines = 1) }
            tasks.team.tag == TeamState.Tag.Quiet -> Still { T(name, style = Type.headline, maxLines = 1) }
            else -> Row(
                Modifier.height(CAPSULE_HEIGHT).glass(Capsule).padding(3.dp).testTag("her-cap"),
                horizontalArrangement = Arrangement.spacedBy(3.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Box(
                    Modifier.height(30.dp).tap(id = "her-cap-go", label = HerTaskWords.spoken(tasks.team)) { jump(tasks) }.padding(horizontal = 11.dp),
                    contentAlignment = Alignment.Center,
                ) { HerTaskWords(tasks.team, paused = !active) }
                // ⌄: a pill of its own, tinted so it reads as a button.
                val turn by animateFloatAsState(if (listing) 180f else 0f, tween(200), label = "chevron")
                Box(
                    Modifier.size(34.dp, 30.dp).background(p.tertiaryFill, Capsule)
                        .tap(id = "her-cap-list", label = L("Tasks from This Conversation")) { setListing(!listing) },
                    contentAlignment = Alignment.Center,
                ) { Sym("chevron.down", 14.dp, Modifier.rotate(turn), color = p.label) }
            }
        }
        // "1 / 3 · title" under the capsule, a moment after a tap.
        AnimatedVisibility(chip != null, Modifier.offset(y = CAPSULE_HEIGHT + 8.dp), enter = fadeIn(tween(200)), exit = fadeOut(tween(300))) {
            val c = chip
            if (c != null) {
                Row(
                    Modifier.height(30.dp).glass(Capsule).padding(horizontal = 12.dp).testTag("her-cap-chip"),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    HerTaskMark(c.second, 15.dp)
                    T(c.first, style = Type.footnote.monospacedDigits, color = p.secondaryLabel)
                    T(c.second.displayTitle, Modifier.widthIn(max = 220.dp), style = Type.footnote.medium, maxLines = 1)
                }
            }
        }
    }
}

/** Her's status as the capsule says it. */
fun herStatusWords(status: HerStatus): String = when (status) {
    HerStatus.TYPING -> L("Typing…")
    HerStatus.COMPACTING -> L("Compacting…")
    HerStatus.RETRYING -> L("Retrying…")
}

/** The state of the tasks, the most urgent alone: what waits, what failed, or what runs. */
object HerTaskWords {
    fun spoken(team: TeamState): String = when (val t = team.tag) {
        is TeamState.Tag.Waiting -> L("%@ is waiting", agentShortTitle(t.agent))
        is TeamState.Tag.NeedYou -> L("%lld need you", t.count.toLong())
        is TeamState.Tag.Failed -> L("%lld failed", t.count.toLong())
        is TeamState.Tag.Working -> L("%lld in progress", t.count.toLong())
        TeamState.Tag.Quiet -> ""
    }
}

@Composable
fun HerTaskWords(team: TeamState, paused: Boolean) {
    val p = colors
    @Composable
    fun Dot(c: androidx.compose.ui.graphics.Color) = Box(Modifier.size(9.dp).background(c, CircleShape))
    Row(horizontalArrangement = Arrangement.spacedBy(7.dp), verticalAlignment = Alignment.CenterVertically) {
        val style = Type.subheadline.medium
        when (val t = team.tag) {
            is TeamState.Tag.Waiting -> {
                Dot(p.orange)
                T(L("%@ is waiting", agentShortTitle(t.agent)), style = style, color = p.orange, maxLines = 1)
            }
            is TeamState.Tag.NeedYou -> {
                Dot(p.orange)
                T(L("%lld need you", t.count.toLong()), style = style, color = p.orange, maxLines = 1)
            }
            is TeamState.Tag.Failed -> {
                Dot(p.red)
                T(L("%lld failed", t.count.toLong()), style = style, color = p.label, maxLines = 1)
            }
            is TeamState.Tag.Working -> {
                Row(horizontalArrangement = Arrangement.spacedBy((-5).dp)) {
                    for (a in team.runningAgents.take(3)) AgentLogo(a, 18.dp)
                }
                T(L("%lld in progress", t.count.toLong()), Modifier.shimmer(true, paused = paused), style = style, color = p.secondaryLabel, maxLines = 1)
            }
            TeamState.Tag.Quiet -> {}
        }
    }
}

/** A task's mark, as its card has it. */
@Composable
fun HerTaskMark(session: Session, size: androidx.compose.ui.unit.Dp = 18.dp) {
    val p = colors
    when {
        session.status == SessionStatus.SESSION_STATUS_WAITING_INPUT -> Box(Modifier.size(9.dp).background(p.orange, CircleShape))
        session.isFailed -> Box(Modifier.size(9.dp).background(p.red, CircleShape))
        session.isActive -> AgentLogo(session.agent, size)
        else -> Sym("checkmark.circle.fill", size * 0.9f, color = p.green)
    }
}

/**
 * ⌄: the conversation's tasks, one row each, grown from the capsule, over the conversation without dimming it: what
 * waits or failed, what runs, what finished in the last day, between hairlines. A tap goes to the card; a long press
 * offers Go to Card and Open Task.
 */
@Composable
fun HerTaskList(chat: HerChat, close: () -> Unit) {
    val model = LocalModel.current
    val p = colors
    var now by remember { mutableStateOf(Instant.now()) }
    LaunchedEffect(Unit) {
        while (true) {
            delay(1000)
            now = Instant.now()
        }
    }
    val tasks = conversationTasks(model.sessions, herCardSessions(chat), now)
    fun group(s: Session) = if (s.status == SessionStatus.SESSION_STATUS_WAITING_INPUT || s.isFailed) 0 else if (s.isActive) 1 else 2
    fun toCard(s: Session) {
        close()
        chat.revealMessage = "session:${s.sessionId}"
    }
    Column(
        Modifier.padding(start = 12.dp, end = 12.dp, bottom = 88.dp).widthIn(max = 420.dp).fillMaxWidth()
            .glass(Rounded(26.dp)).verticalScroll(rememberScrollState()).padding(bottom = 8.dp).testTag("her-tasks"),
    ) {
        Row(Modifier.padding(start = 16.dp, end = 16.dp, top = 14.dp, bottom = 6.dp), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.Bottom) {
            T(L("Tasks from This Conversation"), style = Type.headline)
            T("${tasks.list.size}", style = Type.subheadline.monospacedDigits, color = p.secondaryLabel)
        }
        tasks.list.forEachIndexed { i, s ->
            if (i > 0 && group(tasks.list[i - 1]) != group(s)) Divider(Modifier.padding(horizontal = 16.dp, vertical = 4.dp))
            ContextMenu({
                listOf(
                    MenuItem.Action(L("Go to Card"), "arrow.down.to.line") { toCard(s) },
                    MenuItem.Action(L("Open Task"), "arrow.up.right.square") {
                        close()
                        model.openSession(s.sessionId)
                    },
                )
            }, onTap = { toCard(s) }) {
                Row(
                    Modifier.fillMaxWidth().heightIn(min = 44.dp).padding(horizontal = 16.dp).testTag("her-task-${s.displayTitle}"),
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Box(Modifier.width(20.dp), contentAlignment = Alignment.Center) { HerTaskMark(s) }
                    T(s.displayTitle, Modifier.weight(1f), style = Type.body, maxLines = 1)
                    val small = Type.footnote
                    when {
                        s.status == SessionStatus.SESSION_STATUS_WAITING_INPUT -> T(L("Waiting"), style = small, color = p.orange)
                        s.isFailed -> T(L("Failed"), style = small, color = p.red)
                        s.isActive -> T(timerText(Duration.between(s.turnStartedDate ?: s.createdDate, now).toMillis() / 1000.0), style = small.monospacedDigits, color = p.secondaryLabel)
                        else -> Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                            if (s.sessionId in model.unreadSessionIDs) Box(Modifier.size(7.dp).background(p.accent, CircleShape))
                            T(agoText(s.updatedDate, now), style = small, color = p.secondaryLabel)
                        }
                    }
                }
            }
        }
    }
}

/** Where Her runs, under her name on her page (docs/her-team.md §17): "Runs on <machine>". */
@Composable
fun HerRunsOn(machine: HerMachine) {
    val model = LocalModel.current
    val p = colors
    val lit = model.environmentState(machine).isLit
    Row(
        Modifier.heightIn(min = 28.dp).semantics { contentDescription = L("Runs on") + " " + machine.machineName }.testTag("her-runs-on"),
        horizontalArrangement = Arrangement.spacedBy(6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        T(L("Runs on"), style = Type.subheadline, color = p.secondaryLabel)
        EnvironmentBadge(machine, BadgeSize.SM, tiled = false)
        T(machine.machineName, style = Type.subheadline.medium, color = if (lit) p.label else p.secondaryLabel, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
    }
}
