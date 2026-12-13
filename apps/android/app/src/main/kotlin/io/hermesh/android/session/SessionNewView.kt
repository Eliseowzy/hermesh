package io.hermesh.android.session

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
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
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.draw.scale
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ColorMatrix
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.positionChange
import androidx.compose.ui.input.pointer.util.VelocityTracker
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.IntRect
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Popup
import androidx.compose.ui.window.PopupPositionProvider
import androidx.compose.ui.window.PopupProperties
import androidx.compose.ui.zIndex
import hermesh.local.v1.Local
import io.hermesh.android.AppLocale
import io.hermesh.android.Haptic
import io.hermesh.android.LocalModel
import io.hermesh.android.SheetKind
import io.hermesh.android.her.HerAvatar
import io.hermesh.android.hideKeyboard
import io.hermesh.android.isGroup
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.BadgeSize
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.EnvironmentBadge
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.clockSeconds
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.environmentState
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.reduceMotion
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.AgentPresence
import io.hermesh.sessions.RoleSwipeMath
import io.hermesh.sessions.SCRATCH_PROJECT
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.listText
import kotlinx.coroutines.launch
import kotlin.math.abs
import kotlin.math.max
import kotlin.math.min

// A port of the new session's page (SessionPage.swift's newSession and PresenceView.swift): who the session goes to,
// an agent on the left and Her on the right, swiped or tapped between; what it asks (the project and environment for
// an agent, Her's environment for her); the light behind, tinted by who is chosen; and the composer under it.

private val HER_TINT = Color(0xFFB3BCF2)

@Composable
internal fun NewSessionPage(st: SessionPageState) {
    val model = LocalModel.current
    val still = reduceMotion()
    val scope = rememberCoroutineScope()
    val f = st.fresh
    val her = st.herAt
    val who = st.who
    val bothEmpty = st.bothEmpty
    val agentEmpty = st.agentEmpty
    val presence = st.agentPresence
    val signedOutAgentID = if (agentEmpty) presence.signedOut.firstOrNull() else null
    val mood = when {
        bothEmpty -> NewSessionMood.Empty
        who == NewSessionWho.Her && her != null -> NewSessionMood.Her
        agentEmpty -> if (signedOutAgentID != null) NewSessionMood.SignedOut else NewSessionMood.Empty
        else -> NewSessionMood.Agent
    }
    // Who is chosen, as the switcher shows it: settles with a spring, follows the finger while dragged.
    val progress = remember { Animatable(f.roleProgress) }
    LaunchedEffect(f.roleProgress, f.isDraggingRole) {
        if (f.isDraggingRole || !f.rise || still) progress.snapTo(f.roleProgress)
        else progress.animateTo(f.roleProgress, spring(dampingRatio = 0.72f, stiffness = 130f))
    }
    LaunchedEffect(who) {
        if (f.isDraggingRole) return@LaunchedEffect
        f.roleProgress = if (who == NewSessionWho.Her) 1f else 0f
    }
    LaunchedEffect(presence) { st.autoSelectHerIfNeeded() }
    LaunchedEffect(st.isNew, st.initialized, st.starting == null, bothEmpty, her != null, who, presence.known, agentEmpty) { st.evaluateHerTip() }

    fun tapWho(next: NewSessionWho) {
        if (f.isDraggingRole || next == who || (next == NewSessionWho.Her && her == null)) return
        Haptic.SELECTION.play()
        st.chooseWho(next)
        f.roleProgress = if (next == NewSessionWho.Her) 1f else 0f
    }

    val tipOpen = f.herTipVisible && her != null && who == NewSessionWho.Agent && !agentEmpty && st.starting == null && !bothEmpty
    SessionScaffold(st, null, bottom = if (bothEmpty) null else ({
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            AnimatedVisibility(who == NewSessionWho.Agent && !agentEmpty, enter = fadeIn(tween(200)), exit = fadeOut(tween(200))) { PlaceRow(st) }
            SessionComposer(st, halo = if (!agentEmpty) (if (who == NewSessionWho.Her) HER_TINT else colors.accent) else null)
        }
    })) { pad ->
        Box(Modifier.fillMaxSize()) {
            NewSessionAurora(if (her != null) progress.value else 0f, mood, Modifier.fillMaxSize())
            BoxWithConstraints(
                Modifier.fillMaxSize().padding(pad).clickable(remember { MutableInteractionSource() }, indication = null) {
                    st.focused = false
                    hideKeyboard()
                },
                contentAlignment = Alignment.Center,
            ) {
                var askHeight by remember { mutableStateOf(0) }
                val room = constraints.maxHeight
                val gap = with(LocalDensity.current) { 24.dp.roundToPx() }
                val fits = room <= 0 || askHeight <= 0 || room >= askHeight + gap
                Box(
                    Modifier.fillMaxWidth().onSizeChanged { askHeight = it.height }.alpha(if (fits) 1f else 0f)
                        .roleSwipe(enabled = her != null && !bothEmpty && fits, canSwipeRight = who == NewSessionWho.Her, st = st, progress = progress, still = still, scope = scope),
                    contentAlignment = Alignment.Center,
                ) {
                    Ask(st, progress.value, tipOpen, ::tapWho)
                }
            }
        }
    }
}

/** What the new session asks, under who it goes to. */
@Composable
private fun Ask(st: SessionPageState, progress: Float, tipOpen: Boolean, tapWho: (NewSessionWho) -> Unit) {
    val model = LocalModel.current
    val f = st.fresh
    val (pm, pp) = st.agentPreviewTarget
    val previewMachineName = model.machines.firstOrNull { it.machineId == pm }?.machineName ?: pm
    val presence = st.agentPresence
    val agentPreviewEmpty = presence.known && presence.ready.isEmpty()
    val her = st.herAt
    val who = st.who
    Column(Modifier.padding(horizontal = 28.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(14.dp)) {
        when {
            st.bothEmpty -> BothEmptyAsk(st::openAgentSetup, st::openHerSetup) { MachinePicker(st, st.machineID, true) }
            her != null -> {
                val tipMuted = st.draft.isNotBlank() || f.isDraggingRole || progress > 0.02f
                Box(contentAlignment = Alignment.TopCenter) {
                    NewSessionPresence(who, progress, presence, hasHer = true, perkHer = tipOpen && !tipMuted, onWho = tapWho)
                    // Over Her's avatar, its caret pointing at her.
                    TipOverHer(tipOpen, Modifier.align(Alignment.TopCenter)) {
                        HerSwitchTipCard(tipMuted, onTryHer = { tapWho(NewSessionWho.Her) }, onDismiss = st::dismissHerTip)
                    }
                }
                Box(contentAlignment = Alignment.TopCenter) {
                    Box(Modifier.rolePrompt(progress, isHer = false).then(if (who != NewSessionWho.Agent) Modifier.blockTouches() else Modifier)) {
                        if (agentPreviewEmpty) {
                            AgentEmptyAsk(presence, previewMachineName, hasHer = true, isActive = who == NewSessionWho.Agent, st::openAgentSetup, st::openAgentLogin, { tapWho(NewSessionWho.Her) }, st::openHerSetup) {
                                MachinePicker(st, pm, who == NewSessionWho.Agent)
                            }
                        } else {
                            AgentAsk(st, pm, pp, who == NewSessionWho.Agent)
                        }
                    }
                    val herTarget = (if (who == NewSessionWho.Her) st.herEnvs.firstOrNull { it.machineId == st.machineID } else null) ?: her
                    Box(Modifier.rolePrompt(progress, isHer = true).then(if (who != NewSessionWho.Her) Modifier.blockTouches() else Modifier)) {
                        HerAsk(herTarget, st.herEnvs, st.reachable, who == NewSessionWho.Her) { st.pickHerMachine(it) }
                    }
                }
            }
            else -> {
                NewSessionPresence(NewSessionWho.Agent, 0f, presence, hasHer = false, onWho = tapWho)
                if (agentPreviewEmpty) {
                    AgentEmptyAsk(presence, previewMachineName, hasHer = false, isActive = true, st::openAgentSetup, st::openAgentLogin, {}, st::openHerSetup) {
                        MachinePicker(st, st.machineID, true)
                    }
                } else {
                    AgentAsk(st, st.machineID, st.projectID, true)
                }
            }
        }
    }
}

/** The tip, standing over the switcher (it takes no room). */
@Composable
private fun TipOverHer(shown: Boolean, modifier: Modifier, content: @Composable () -> Unit) {
    AnimatedVisibility(
        shown,
        modifier.offset(x = 6.dp).graphicsLayer { translationY = -size.height - 2.dp.toPx() },
        enter = fadeIn(tween(180)) + scaleIn(initialScale = 0.92f, transformOrigin = androidx.compose.ui.graphics.TransformOrigin(0.78f, 1f)),
        exit = fadeOut(tween(160)),
    ) { content() }
}

/** Swiping between the agent and Her: left toward Her, right back; a right swipe on the agent is the menu's. */
private fun Modifier.roleSwipe(
    enabled: Boolean,
    canSwipeRight: Boolean,
    st: SessionPageState,
    progress: Animatable<Float, *>,
    still: Boolean,
    scope: kotlinx.coroutines.CoroutineScope,
): Modifier = if (!enabled) this else pointerInput(canSwipeRight) {
    val slop = viewConfiguration.touchSlop
    val spacing = RoleSwipeMath.SPACING.dp.toPx()
    awaitEachGesture {
        val down = awaitFirstDown(requireUnconsumed = false)
        var dx = 0f
        var dy = 0f
        val tracker = VelocityTracker()
        tracker.addPosition(down.uptimeMillis, down.position)
        while (true) {
            val e = awaitPointerEvent()
            val c = e.changes.firstOrNull { it.id == down.id } ?: return@awaitEachGesture
            if (!c.pressed || c.isConsumed) return@awaitEachGesture
            val d = c.positionChange()
            dx += d.x
            dy += d.y
            tracker.addPosition(c.uptimeMillis, c.position)
            if (abs(dx) > slop || abs(dy) > slop) {
                if (abs(dx) <= abs(dy) * 1.25f) return@awaitEachGesture
                if (!canSwipeRight && dx > 0) return@awaitEachGesture
                c.consume()
                break
            }
        }
        val f = st.fresh
        f.isDraggingRole = true
        val start = if (st.who == NewSessionWho.Her) 1.0 else 0.0
        var lastDetent = st.who
        var x = dx
        fun track() {
            val next = RoleSwipeMath.dragProgress(start, (x / spacing * RoleSwipeMath.SPACING))
            f.roleProgress = next.toFloat()
            val detent = if (RoleSwipeMath.hapticDetent(next, lastDetent == NewSessionWho.Her)) NewSessionWho.Her else NewSessionWho.Agent
            if (detent != lastDetent) {
                lastDetent = detent
                Haptic.SELECTION.play()
            }
        }
        track()
        var completed = true
        while (true) {
            val e = awaitPointerEvent()
            val c = e.changes.firstOrNull { it.id == down.id }
            if (c == null) {
                completed = false
                break
            }
            if (!c.pressed) break
            x += c.positionChange().x
            tracker.addPosition(c.uptimeMillis, c.position)
            c.consume()
            track()
        }
        val v = if (completed) tracker.calculateVelocity().x / spacing * RoleSwipeMath.SPACING.toFloat() else 0f
        val tx = x / spacing * RoleSwipeMath.SPACING
        val target = if (completed && RoleSwipeMath.landsOnHer(start, tx, v.toDouble())) NewSessionWho.Her else if (completed) NewSessionWho.Agent else st.who
        f.isDraggingRole = false
        if (target != st.who) {
            if (lastDetent != target) Haptic.SELECTION.play()
            st.chooseWho(target)
        }
        val targetProgress = if (target == NewSessionWho.Her) 1f else 0f
        val velocity = RoleSwipeMath.initialSpringVelocity(progress.value.toDouble(), targetProgress.toDouble(), v.toDouble()).toFloat()
        f.rise = true
        scope.launch {
            if (still) progress.snapTo(targetProgress)
            else progress.animateTo(targetProgress, spring(dampingRatio = 0.62f, stiffness = 220f), initialVelocity = velocity * abs(targetProgress - progress.value))
        }
        f.roleProgress = targetProgress
    }
}

private fun Modifier.blockTouches() = pointerInput(Unit) {
    awaitEachGesture {
        val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
        down.consume()
    }
}

/** The ask under the switcher crossfading and sliding as who is chosen moves between the agent (0) and Her (1). */
private fun Modifier.rolePrompt(progress: Float, isHer: Boolean): Modifier = graphicsLayer {
    val clamped = progress.coerceIn(0f, 1f)
    alpha = if (isHer) max(0f, (clamped - 0.45f) / 0.55f) else max(0f, 1 - clamped / 0.55f)
    val s = if (isHer) 0.97f + 0.03f * clamped else 1 - 0.03f * clamped
    scaleX = s
    scaleY = s
    translationX = (if (isHer) 56 * (1 - progress) else -56 * progress).dp.toPx()
}

// Who it goes to

enum class NewSessionMood { Agent, Her, Empty, SignedOut }

/** Soft light behind the new session's ask, tinted by who is chosen (0 the agent, 1 Her), calmer while nothing is set up. */
@Composable
private fun NewSessionAurora(progress: Float, mood: NewSessionMood, modifier: Modifier) {
    val p = colors
    val still = reduceMotion()
    // Two points a second, 12 s each way, on the slow loops' clock (iOS places it ten times a second); read in the
    // draw step, so only the light is drawn again.
    val clock by clockSeconds(running = !still, slow = true)
    val base = if (p.dark) 0.20f else 0.16f
    val opacity = if (mood == NewSessionMood.Empty || mood == NewSessionMood.SignedOut) base * 0.72f else base
    val t = progress.coerceIn(0f, 1f)
    val overshoot = progress - t
    val a1 = when (mood) {
        NewSessionMood.Empty -> Triple(120f, 136f, 168f)
        NewSessionMood.SignedOut -> Triple(217f, 138f, 43f)
        else -> Triple(8f, 145f, 178f)
    }
    val a2 = when (mood) {
        NewSessionMood.Empty -> Triple(152f, 150f, 200f)
        NewSessionMood.SignedOut -> Triple(109f, 124f, 160f)
        else -> Triple(109f, 60f, 240f)
    }
    val c1 = Color((a1.first + (179 - a1.first) * t) / 255, (a1.second + (188 - a1.second) * t) / 255, (a1.third + (242 - a1.third) * t) / 255)
    val c2 = Color((a2.first + (255 - a2.first) * t) / 255, (a2.second + (163 - a2.second) * t) / 255, (a2.third + (190 - a2.third) * t) / 255)
    Canvas(modifier) {
        val turn = (clock / 12.0) % 2
        val x = if (turn > 1) 2 - turn else turn
        val drift = if (still) 0.5f else (if (x < 0.5) 2 * x * x else 1 - 2 * (1 - x) * (1 - x)).toFloat()
        val dx = (-12 + 24 * drift).dp.toPx()
        val dy = (6 - 12 * drift).dp.toPx()
        val center = Offset(size.width / 2 + dx, size.height / 2 + dy)
        val o1 = center + Offset((-110 + 45 * t - overshoot * 28).dp.toPx(), (-55 - 40 * t).dp.toPx())
        val o2 = center + Offset((105 - 25 * t - overshoot * 28).dp.toPx(), (-80 + 5 * t).dp.toPx())
        drawCircle(Brush.radialGradient(listOf(c1.copy(alpha = opacity), Color.Transparent), o1, 240.dp.toPx()), 240.dp.toPx(), o1)
        drawCircle(Brush.radialGradient(listOf(c2.copy(alpha = opacity), Color.Transparent), o2, 220.dp.toPx()), 220.dp.toPx(), o2)
    }
}

/** The agent and Her, the chosen one in the middle with its name under it, the other small beside it. */
@Composable
private fun NewSessionPresence(who: NewSessionWho, progress: Float, presence: AgentPresence, hasHer: Boolean, perkHer: Boolean = false, onWho: (NewSessionWho) -> Unit) {
    val p = colors
    val badge: Pair<String, Boolean>? = if (who == NewSessionWho.Agent && presence.known && presence.ready.isEmpty()) {
        if (presence.signedOut.isNotEmpty()) L("Sign in") to true else L("Not connected") to false
    } else null
    @Composable
    fun AgentName() = Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
        T(L("Agent"), style = Type.footnote, color = p.secondaryLabel)
        if (badge != null) {
            T(
                badge.first,
                Modifier.background(if (badge.second) p.orange.copy(alpha = 0.16f) else p.fill2, Capsule).padding(horizontal = 6.dp, vertical = 1.5.dp),
                style = Type.caption2.medium, color = if (badge.second) p.orange else p.secondaryLabel,
            )
        }
    }
    Column(Modifier.testTag("presence"), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(2.dp)) {
        if (hasHer) {
            Box(Modifier.width(248.dp).height(86.dp), contentAlignment = Alignment.Center) {
                Box(Modifier.roleIcon(progress, isHer = false, perked = false).tap(id = "presence-agent", label = L("Agent")) { onWho(NewSessionWho.Agent) }) {
                    AgentPresenceTiles(presence, progress)
                }
                Box(
                    Modifier.roleIcon(progress, isHer = true, perked = perkHer).size(82.dp).tap(id = "presence-her", label = L("Her")) { onWho(NewSessionWho.Her) },
                    contentAlignment = Alignment.Center,
                ) {
                    HerAvatar(72.dp, Modifier.shadow(10.dp, CircleShape, ambientColor = HER_TINT.copy(alpha = 0.35f), spotColor = HER_TINT.copy(alpha = 0.35f)), greet = who == NewSessionWho.Her)
                }
            }
            Box(Modifier.testTag("presence-name"), contentAlignment = Alignment.Center) {
                Box(Modifier.roleLabel(progress, isHer = false)) { AgentName() }
                Box(Modifier.roleLabel(progress, isHer = true)) { T(L("Her"), style = Type.footnote, color = p.secondaryLabel) }
            }
        } else {
            Box(Modifier.height(86.dp).testTag("presence-agent"), contentAlignment = Alignment.Center) { AgentPresenceTiles(presence, 0f) }
            Box(Modifier.testTag("presence-name")) { AgentName() }
        }
    }
}

private fun Modifier.roleIcon(progress: Float, isHer: Boolean, perked: Boolean): Modifier = zIndex(
    if ((if (isHer) progress.coerceIn(0f, 1f) else 1 - progress.coerceIn(0f, 1f)) >= 0.5f) 1f else 0f,
).graphicsLayer {
    val clamped = progress.coerceIn(0f, 1f)
    val active = if (isHer) clamped else 1 - clamped
    val spacing = RoleSwipeMath.SPACING.toFloat()
    translationX = (if (isHer) spacing * (1 - progress) else -spacing * progress).dp.toPx()
    val minScale = if (isHer && perked) 0.56f else 0.46f
    val minOpacity = if (isHer && perked) 0.95f else 0.50f
    val s = minScale + (1 - minScale) * active
    scaleX = s
    scaleY = s
    alpha = minOpacity + (1 - minOpacity) * active
}.saturation(if (isHer && perked) 1f else 0.40f + 0.60f * (if (isHer) progress.coerceIn(0f, 1f) else 1 - progress.coerceIn(0f, 1f)))

private fun Modifier.roleLabel(progress: Float, isHer: Boolean): Modifier = graphicsLayer {
    val clamped = progress.coerceIn(0f, 1f)
    alpha = if (isHer) max(0f, 1 - (1 - clamped) * 2.2f) else max(0f, 1 - clamped * 2.2f)
    translationX = (if (isHer) 16 * (1 - progress) else -16 * progress).dp.toPx()
}

/** Desaturates what is drawn (SwiftUI's saturation). */
private fun Modifier.saturation(s: Float): Modifier = if (s >= 0.999f) this else graphicsLayer {
    colorFilter = androidx.compose.ui.graphics.ColorFilter.colorMatrix(ColorMatrix().apply { setToSaturation(s) })
}

/**
 * The coding agents ready on the environment: one upright; two a tilted pair (the chosen in front); three or more a
 * fan with +N; a signed-out one muted with an amber badge; none, two dashed cards.
 */
@Composable
private fun AgentPresenceTiles(presence: AgentPresence, progress: Float = 0f) {
    val p = colors
    val ready = presence.ready
    val signedOut = presence.signedOut
    Box(Modifier.size(82.dp), contentAlignment = Alignment.Center) {
        when {
            ready.isEmpty() && signedOut.isNotEmpty() -> {
                AgentLogo(signedOut.first(), 48.dp, Modifier.shadow(6.dp, Rounded(12.dp), ambientColor = Color.Black.copy(alpha = 0.16f)).saturation(0.15f).alpha(0.72f))
                Box(
                    Modifier.offset(20.dp, 20.dp).size(17.dp).background(p.orange, CircleShape).border(2.dp, p.background, CircleShape),
                    contentAlignment = Alignment.Center,
                ) { T("!", style = Type.caption2.semibold, color = Color.White) }
            }
            ready.isEmpty() -> {
                val fill = p.label.copy(alpha = if (p.dark) 0.08f else 0.045f)
                val stroke = p.label.copy(alpha = if (p.dark) 0.32f else 0.24f)
                @Composable
                fun Ghost(mod: Modifier, plus: Boolean) = Box(
                    mod.size(40.dp).drawBehind {
                        val r = androidx.compose.ui.geometry.CornerRadius(11.dp.toPx())
                        drawRoundRect(fill, cornerRadius = r)
                        drawRoundRect(stroke, cornerRadius = r, style = Stroke(1.2.dp.toPx(), pathEffect = PathEffect.dashPathEffect(floatArrayOf(4.dp.toPx(), 3.dp.toPx()))))
                    },
                    contentAlignment = Alignment.Center,
                ) { if (plus) Sym("plus", 14.dp, color = p.secondaryLabel) }
                Ghost(Modifier.offset((-13).dp, 4.dp).rotate(-11f).alpha(0.72f), false)
                Ghost(Modifier.offset(13.dp, (-4).dp).rotate(10f), true)
            }
            ready.size == 1 -> AgentLogo(ready[0], 50.dp, Modifier.tileShadow(8.dp, 0.22f))
            ready.size == 2 -> {
                AgentLogo(ready[1], 40.dp, Modifier.offset((-14).dp, 4.dp).rotate(-11f).tileShadow(8.dp, 0.22f))
                AgentLogo(ready[0], 40.dp, Modifier.offset(14.dp, (-4).dp).rotate(10f).tileShadow(8.dp, 0.22f))
            }
            else -> {
                AgentLogo(ready[1], 36.dp, Modifier.offset((-24).dp, 7.dp).rotate(-15f).tileShadow(7.dp, 0.20f))
                AgentLogo(ready[2], 36.dp, Modifier.offset(24.dp, 7.dp).rotate(15f).tileShadow(7.dp, 0.20f))
                AgentLogo(ready[0], 42.dp, Modifier.offset(0.dp, (-7).dp).tileShadow(8.dp, 0.24f))
                if (ready.size > 3) {
                    Box(
                        Modifier.offset(27.dp, 24.dp).alpha(max(0f, 1 - progress.coerceIn(0f, 1f) * 2.5f)).height(19.dp).glass(Capsule).padding(horizontal = 6.dp).testTag("presence-agent-more"),
                        contentAlignment = Alignment.Center,
                    ) { T("+${ready.size - 3}", style = Type.caption2.semibold.monospacedDigits.copy(fontSize = 10.5.sp), color = p.label) }
                }
            }
        }
    }
}

private fun Modifier.tileShadow(r: androidx.compose.ui.unit.Dp, a: Float) = shadow(r, Rounded(r * 1.4f), ambientColor = Color.Black.copy(alpha = a), spotColor = Color.Black.copy(alpha = a))

/** The first time, over Her's avatar: a new session can go to her too. */
@Composable
private fun HerSwitchTipCard(muted: Boolean, onTryHer: () -> Unit, onDismiss: () -> Unit) {
    val p = colors
    val border = if (p.dark) HER_TINT.copy(alpha = 0.28f) else Color(0xFF6874D6).copy(alpha = 0.24f)
    val tint = if (p.dark) Color(0xFFCFD6FF) else Color(0xFF5362CC)
    val surface = if (p.dark) Color(0.145f, 0.149f, 0.184f).copy(alpha = 0.92f) else Color.White.copy(alpha = 0.95f)
    val shape = Rounded(14.dp)
    Box(Modifier.alpha(if (muted) 0f else 1f).testTag("her-switch-tip")) {
        Column(
            Modifier.width(254.dp).shadow(14.dp, shape, ambientColor = Color.Black.copy(alpha = if (p.dark) 0.42f else 0.12f))
                .background(surface, shape).border(1.dp, border, shape).padding(start = 13.dp, end = 13.dp, top = 11.dp, bottom = 10.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                HerAvatar(16.dp)
                T(L("You can start with Her too"), Modifier.weight(1f), style = Type.subheadline.semibold)
                Box(Modifier.size(22.dp).tap(label = L("Dismiss tip"), onClick = onDismiss), contentAlignment = Alignment.Center) { Sym("xmark", 10.dp, color = p.tertiaryLabel) }
            }
            T(L("Tap Her’s avatar or swipe left to start a separate Her conversation without cluttering her main chat."), style = Type.caption, color = p.secondaryLabel)
            Box(Modifier.padding(top = 2.dp).fillMaxWidth().height(0.5.dp).background(p.label.copy(alpha = 0.08f)))
            Row(verticalAlignment = Alignment.CenterVertically) {
                Row(Modifier.tap(id = "her-switch-tip-try", onClick = onTryHer), horizontalArrangement = Arrangement.spacedBy(2.dp), verticalAlignment = Alignment.CenterVertically) {
                    T(L("Try Her"), style = Type.caption.semibold, color = tint)
                    Sym("chevron.right", 9.dp, color = tint)
                }
                Spacer(Modifier.weight(1f))
                T(L("Got it"), Modifier.tap(id = "her-switch-tip-dismiss", onClick = onDismiss), style = Type.caption, color = p.secondaryLabel)
            }
        }
        // The caret pointing down at Her's avatar.
        Box(
            Modifier.align(Alignment.BottomEnd).offset(x = (-40).dp, y = 5.dp).size(10.dp).rotate(45f).background(surface, Rounded(1.5.dp))
                .drawBehind {
                    drawLine(border, Offset(size.width, 0f), Offset(size.width, size.height), 1.dp.toPx())
                    drawLine(border, Offset(size.width, size.height), Offset(0f, size.height), 1.dp.toPx())
                },
        )
    }
}

// What it asks

/** "What should we build in <project>", the project a menu, and the environment under it. */
@Composable
private fun AgentAsk(st: SessionPageState, mid: String, pid: String, isActive: Boolean) {
    val model = LocalModel.current
    val p = colors
    val (here, stale) = st.projects(mid)
    val m = model.machines.firstOrNull { it.machineId == mid }
    val online = m?.let { it.online || it.local } ?: true
    val projectTitle = if (pid == SCRATCH_PROJECT) L("Temporary Workspace") else pid
    val projectFirst = AppLocale.current.take(2) in setOf("ja", "ko")
    val name = m?.machineName ?: ""
    fun items(): List<MenuItem> = buildList {
        add(MenuItem.Heading(if (stale) L("Projects on %@ · last known", name) else L("Projects on %@", name)))
        for (pr in here) {
            val sub = if (pr.isGroup) L("Project group of %lld repositories", pr.membersCount.toLong()) else pr.path
            add(MenuItem.Action(pr.projectId, subtitle = sub, checked = pr.projectId == pid, id = "project-${pr.projectId}") { st.selectProject(pr.projectId) })
        }
        add(MenuItem.Action(L("Temporary Workspace"), checked = pid == SCRATCH_PROJECT) { st.selectProject(SCRATCH_PROJECT) })
        add(MenuItem.Divider)
        add(MenuItem.Action(L("Add Project…"), "plus", enabled = online, id = "thread-add-project") { model.sheet = SheetKind.AddProject(mid, forSession = true) })
    }
    val style = Type.title.semibold
    @Composable
    fun ProjectRow() = Row(verticalAlignment = Alignment.CenterVertically) {
        PullDownMenu(::items, Modifier.weight(1f, fill = false)) { open ->
            T(
                buildAnnotatedString { withStyle(SpanStyle(textDecoration = TextDecoration.Underline)) { append(projectTitle) } },
                Modifier.tap(id = if (isActive) "thread-project" else null, onClick = open),
                style = style, maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
        }
        T(L("What should we build in · end"), style = style)
    }
    Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(18.dp)) {
        Column(Modifier.then(if (isActive) Modifier.testTag("new-session-title") else Modifier), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(2.dp)) {
            if (projectFirst) {
                ProjectRow()
                T(L("What should we build in"), style = style, align = TextAlign.Center)
            } else {
                T(L("What should we build in"), style = style, align = TextAlign.Center)
                ProjectRow()
            }
        }
        MachinePicker(st, mid, isActive)
    }
}

/** The environment a new session runs on, picked from a popover, and how the connection to it stands. */
@Composable
private fun MachinePicker(st: SessionPageState, mid: String, isActive: Boolean) {
    val model = LocalModel.current
    val m = model.machines.firstOrNull { it.machineId == mid }
    Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (model.machines.isNotEmpty()) {
            EnvironmentPicker(model.machines, m, mid, if (isActive) "thread-machine" else null) { st.pickMachine(it) }
        }
        ConnectionLine(m, st.reachable, centered = true, modifier = Modifier.heightIn(min = 24.dp))
    }
}

/** An environment's badge and name, with a popover of the environments to pick from. */
@Composable
private fun EnvironmentPicker(machines: List<Local.Machine>, target: Local.Machine?, targetID: String, id: String?, onPick: (String) -> Unit) {
    val p = colors
    var open by remember { mutableStateOf(false) }
    var anchor by remember { mutableStateOf(Rect.Zero) }
    Row(
        Modifier.onGloballyPositioned { anchor = it.boundsInWindow() }.tap(id = id) { open = true },
        horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically,
    ) {
        EnvironmentBadge(target, BadgeSize.SM, tiled = false)
        T(target?.machineName ?: "", style = Type.subheadline, color = p.secondaryLabel, maxLines = 1)
        Sym("chevron.right", 11.dp, color = p.tertiaryLabel)
    }
    if (open) {
        EnvironmentPopover(anchor, { open = false }) {
            T(L("Environment"), Modifier.padding(start = 14.dp, end = 14.dp, top = 8.dp, bottom = 4.dp), style = Type.caption.semibold, color = p.secondaryLabel)
            for (m in machines) {
                EnvironmentPopoverRow(m, m.machineId == targetID, "machine-${m.machineName}") {
                    open = false
                    onPick(m.machineId)
                }
            }
        }
    }
}

/** A popover under its anchor, centred on it. */
@Composable
internal fun EnvironmentPopover(anchor: Rect, dismiss: () -> Unit, content: @Composable () -> Unit) {
    val p = colors
    val density = LocalDensity.current
    val gap = with(density) { 8.dp.roundToPx() }
    val margin = with(density) { 12.dp.roundToPx() }
    val position = remember(anchor) {
        object : PopupPositionProvider {
            override fun calculatePosition(anchorBounds: IntRect, windowSize: IntSize, layoutDirection: LayoutDirection, popupContentSize: IntSize): IntOffset {
                val x = (anchor.center.x - popupContentSize.width / 2f).toInt().coerceIn(margin, (windowSize.width - margin - popupContentSize.width).coerceAtLeast(margin))
                val below = anchor.bottom.toInt() + gap
                val y = if (below + popupContentSize.height <= windowSize.height - margin) below else (anchor.top.toInt() - gap - popupContentSize.height).coerceAtLeast(margin)
                return IntOffset(x, y)
            }
        }
    }
    Popup(popupPositionProvider = position, onDismissRequest = dismiss, properties = PopupProperties(focusable = true)) {
        val shape = Rounded(18.dp)
        Column(
            Modifier.widthIn(min = 236.dp).shadow(24.dp, shape, ambientColor = Color.Black.copy(alpha = 0.25f), spotColor = Color.Black.copy(alpha = 0.25f))
                .background(if (p.dark) Color(0xFF252528) else Color(0xFFF7F7F8), shape).border(0.5.dp, p.separator, shape).padding(vertical = 6.dp),
        ) { content() }
    }
}

@Composable
internal fun EnvironmentPopoverRow(machine: Local.Machine, selected: Boolean, id: String, trailingCount: Int? = null, action: () -> Unit) {
    val model = LocalModel.current
    val p = colors
    val st = model.environmentState(machine)
    Row(
        Modifier.heightIn(min = 40.dp).tap(id = id, onClick = action).padding(horizontal = 14.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.width(14.dp).alpha(if (selected) 1f else 0f)) { Sym("checkmark", 12.dp, color = p.accent) }
        EnvironmentBadge(machine, BadgeSize.MD, tiled = true, state = st)
        T(
            machine.machineName, Modifier.widthIn(max = 200.dp), style = if (st.isLit) Type.subheadline.medium else Type.subheadline,
            color = if (st.isLit) p.label else p.secondaryLabel, maxLines = 1, overflow = TextOverflow.MiddleEllipsis,
        )
        if (trailingCount != null) {
            Spacer(Modifier.weight(1f).widthIn(min = 6.dp))
            T("$trailingCount", style = Type.caption.monospacedDigits, color = p.tertiaryLabel)
        }
    }
}

/** "What should Her do?", and where she runs (picked when there are two or more). */
@Composable
private fun HerAsk(machine: Local.Machine, envs: List<Local.Machine>, reachable: Boolean, isActive: Boolean, onMachine: (String) -> Unit) {
    val p = colors
    var picking by remember { mutableStateOf(false) }
    var anchor by remember { mutableStateOf(Rect.Zero) }
    Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(14.dp)) {
        T(L("What should Her do?"), Modifier.then(if (isActive) Modifier.testTag("new-session-title") else Modifier), style = Type.title.semibold, align = TextAlign.Center)
        Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(
                Modifier.onGloballyPositioned { anchor = it.boundsInWindow() }
                    .then(if (envs.size > 1) Modifier.tap(id = if (isActive) "launch-her-where" else null) { picking = true } else Modifier.testTag(if (isActive) "launch-her-where" else "")),
                horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically,
            ) {
                EnvironmentBadge(machine, BadgeSize.SM, tiled = false)
                T(L("Her on %@", machine.machineName), style = Type.subheadline, color = p.secondaryLabel, maxLines = 1)
                if (envs.size > 1) Sym("chevron.right", 11.dp, color = p.tertiaryLabel)
            }
            ConnectionLine(machine, reachable, centered = true, modifier = Modifier.heightIn(min = 24.dp))
        }
    }
    if (picking) {
        EnvironmentPopover(anchor, { picking = false }) {
            T(L("Environment"), Modifier.padding(start = 14.dp, end = 14.dp, top = 8.dp, bottom = 4.dp), style = Type.caption.semibold, color = p.secondaryLabel)
            for (m in envs) {
                EnvironmentPopoverRow(m, m.machineId == machine.machineId, "machine-${m.machineName}") {
                    picking = false
                    onMachine(m.machineId)
                }
            }
        }
    }
}

/** No coding agent ready on the environment: sign in to the one there, or set one up (or talk with Her). */
@Composable
private fun AgentEmptyAsk(
    presence: AgentPresence,
    machineName: String,
    hasHer: Boolean,
    isActive: Boolean,
    onSetupAgent: () -> Unit,
    onLoginAgent: (String) -> Unit,
    onTryHer: () -> Unit,
    onEnableHer: () -> Unit,
    machinePicker: @Composable () -> Unit,
) {
    val p = colors
    val signedOutID = presence.signedOut.firstOrNull()
    val signedOutName = signedOutID?.let { agentTitle(it) } ?: ""
    @Composable
    fun Prominent(title: String, id: String, symbol: String? = null, action: () -> Unit) = Row(
        Modifier.height(38.dp).background(p.accent, Capsule).tap(id = if (isActive) id else null, onClick = action).padding(horizontal = 16.dp),
        horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically,
    ) {
        if (symbol != null) Sym(symbol, 13.dp, color = Color.White)
        T(title, style = Type.subheadline.semibold, color = Color.White, maxLines = 1)
    }
    @Composable
    fun Plain(title: String, id: String, action: () -> Unit) = Box(
        Modifier.height(38.dp).background(p.fill2, Capsule).tap(id = if (isActive) id else null, onClick = action).padding(horizontal = 14.dp),
        contentAlignment = Alignment.Center,
    ) { T(title, style = Type.subheadline.medium, maxLines = 1) }
    Column(
        Modifier.testTag(if (isActive) (if (signedOutID != null) "agent-signedout-ask" else "agent-empty-ask") else ""),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        T(
            if (signedOutID != null) L("Sign in to %@ to start", signedOutName) else L("No coding agent connected"),
            Modifier.then(if (isActive) Modifier.testTag("new-session-title") else Modifier), style = Type.title2.semibold, align = TextAlign.Center,
        )
        T(
            if (signedOutID != null) L("%@ is installed on %@. Sign in or add an API key to start sessions.", signedOutName, machineName)
            else L("Connect Claude Code, Codex, Cursor, or another provider on %@ to start coding sessions.", machineName),
            style = Type.subheadline, color = p.secondaryLabel, align = TextAlign.Center,
        )
        Row(Modifier.padding(top = 2.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            if (signedOutID != null) {
                Prominent(L("Sign in to %@", signedOutName), "launch-login-agent") { onLoginAgent(signedOutID) }
                Plain(L("Manage Agents"), "launch-manage-agents", onSetupAgent)
            } else {
                Prominent(L("Connect Coding Agent"), "launch-setup-agent", "plus", onSetupAgent)
                if (hasHer) Plain(L("Chat with Her"), "launch-try-her", onTryHer) else Plain(L("Turn on Her"), "launch-enable-her", onEnableHer)
            }
        }
        machinePicker()
    }
}

/** Neither a coding agent nor Her: a card to set up each. */
@Composable
private fun BothEmptyAsk(onSetupAgent: () -> Unit, onEnableHer: () -> Unit, machinePicker: @Composable () -> Unit) {
    val p = colors
    val empty = AgentPresence(emptyList(), emptyList(), true)
    @Composable
    fun Card(id: String, action: () -> Unit, icon: @Composable () -> Unit, cta: String, title: String, text: String, extra: (@Composable () -> Unit)? = null) = Column(
        Modifier.fillMaxWidth().glass(Rounded(16.dp)).tap(id = id, onClick = action).padding(13.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            icon()
            Spacer(Modifier.weight(1f))
            Row(horizontalArrangement = Arrangement.spacedBy(2.dp), verticalAlignment = Alignment.CenterVertically) {
                T(cta, style = Type.caption.semibold, color = p.accent)
                Sym("chevron.right", 9.dp, color = p.accent)
            }
        }
        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(title, style = Type.subheadline.semibold)
            T(text, style = Type.caption, color = p.secondaryLabel)
        }
        extra?.invoke()
    }
    Column(Modifier.testTag("launch-both-empty"), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(14.dp)) {
        Row(Modifier.height(82.dp).testTag("presence"), horizontalArrangement = Arrangement.spacedBy(14.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(74.dp).tap(label = L("Connect Coding Agent"), onClick = onSetupAgent), contentAlignment = Alignment.Center) {
                Box(Modifier.scale(0.86f)) { AgentPresenceTiles(empty) }
            }
            Box(Modifier.size(74.dp).tap(label = L("Turn on Her"), onClick = onEnableHer), contentAlignment = Alignment.Center) {
                HerAvatar(66.dp, Modifier.saturation(0.82f), asleep = true)
            }
        }
        T(L("Connect an assistant to start"), Modifier.testTag("new-session-title"), style = Type.title2.semibold, align = TextAlign.Center)
        T(L("Connect a coding agent to build here, or turn on Her as your personal assistant."), style = Type.subheadline, color = p.secondaryLabel, align = TextAlign.Center)
        Column(Modifier.widthIn(max = 340.dp).padding(top = 2.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Card(
                "setup-card-agent", onSetupAgent,
                { Box(Modifier.size(34.dp).background(p.fill2, Rounded(10.dp)), contentAlignment = Alignment.Center) { Sym("terminal", 15.dp, color = p.label) } },
                L("Set up"), L("Connect Coding Agent"), L("Run coding and debugging tasks on this machine or a remote host"),
            ) {
                Row(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                    for (id in listOf("claude", "codex", "cursor", "gemini")) AgentLogo(id, 16.dp, Modifier.alpha(0.85f))
                    T(L("& 15+ more"), Modifier.padding(start = 2.dp), style = Type.caption2, color = p.tertiaryLabel)
                }
            }
            Card(
                "setup-card-her", onEnableHer,
                { Box(Modifier.size(34.dp).background(HER_TINT.copy(alpha = 0.18f), Rounded(10.dp)), contentAlignment = Alignment.Center) { HerAvatar(26.dp, asleep = true) } },
                L("Turn on"), L("Turn on Her"), L("Your personal assistant across devices—chats, remembers, and dispatches agents"),
            )
        }
        machinePicker()
    }
}

// Where an agent's session works

/** A repository's project: its own worktree or the current checkout, and the branch it starts from or works on. */
@Composable
private fun PlaceRow(st: SessionPageState) {
    val p = colors
    st.groupProject?.let { return GroupPlaceRow(st, it) }
    val project = st.projects(st.machineID).first.firstOrNull { it.projectId == st.projectID }
    if (project?.repo != true && project?.workspace != hermesh.identity.v1.Identity.Workspace.WORKSPACE_WORKTREE) return
    val place = st.place
    val turns = remember { Animatable(0f) }
    LaunchedEffect(st.fresh.worktreeTurns) {
        if (st.fresh.worktreeTurns > 0) Haptic.SELECTION.play()
        turns.animateTo(st.fresh.worktreeTurns * 180f, spring(dampingRatio = 0.75f, stiffness = Spring.StiffnessMediumLow))
    }
    Row(Modifier.fillMaxWidth().padding(horizontal = 18.dp), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
        io.hermesh.android.ui.ContextMenu({
            listOf(
                MenuItem.Heading(L("Working copy")),
                MenuItem.Action(L("Current checkout"), if (!place.worktree) "checkmark" else "folder", L("Works on the project’s own folder")) { st.setWorktree(false) },
                MenuItem.Action(L("Separate worktree"), if (place.worktree) "checkmark" else "arrow.triangle.branch", L("A branch of its own; your files are left alone")) { st.setWorktree(true) },
            )
        }, onTap = { st.setWorktree(!place.worktree) }) {
            Row(
                Modifier.height(32.dp).background(p.fill2, Capsule).padding(horizontal = 10.dp).testTag("thread-worktree"),
                horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically,
            ) {
                Sym(if (place.worktree) "arrow.triangle.branch" else "folder", 13.dp, color = p.label)
                T(if (place.worktree) L("Separate worktree") else L("Current checkout"), style = Type.footnote, maxLines = 1)
                Sym("arrow.left.arrow.right", 10.dp, Modifier.rotate(turns.value), color = p.tertiaryLabel)
            }
        }
        val branches = st.branches
        val from: String? = when {
            branches != null -> place.chosen(branches)
            place.worktree && place.base.isNotEmpty() -> place.base
            else -> null
        }
        if (from != null) {
            Row(
                Modifier.height(30.dp).background(p.fill, Capsule)
                    .then(if (branches != null) Modifier.tap(id = "thread-branch") { st.focused = false; hideKeyboard(); st.pickingBranch = true } else Modifier.testTag("thread-branch"))
                    .padding(horizontal = 10.dp),
                horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically,
            ) {
                Sym("point.topleft.down.to.point.bottomright.curvepath", 12.dp, color = p.secondaryLabel)
                val name = (if (place.fromRemote && place.worktree) "origin/" else "") + from
                if (place.worktree) {
                    val words = L("From %@", "\u0000")
                    val (before, after) = words.split("\u0000").let { it[0] to it.getOrElse(1) { "" } }
                    T(
                        buildAnnotatedString {
                            append(before)
                            withStyle(SpanStyle(fontFamily = androidx.compose.ui.text.font.FontFamily.Monospace, color = p.label)) { append(name) }
                            append(after)
                        },
                        style = Type.footnote, color = p.secondaryLabel, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.widthIn(max = 200.dp),
                    )
                } else {
                    T(name, Modifier.widthIn(max = 200.dp), style = Type.footnote.monospaced, color = p.secondaryLabel, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                if (branches != null) Sym("chevron.right", 9.dp, color = p.tertiaryLabel)
            }
        }
        Spacer(Modifier.weight(1f))
    }
}

/**
 * A project group's new session (docs/project-groups.md §3.3, §3.4): a worktree in each repository (or each in place,
 * when the group has a root folder and its machine can), which repositories it takes, and the branch they start from.
 */
@Composable
private fun GroupPlaceRow(st: SessionPageState, g: hermesh.local.v1.Local.Project) {
    val p = colors
    val place = st.place
    val total = g.membersCount
    val taken = st.groupTaken
    val canInPlace = st.groupCanInPlace
    val worktree = place.worktree || !canInPlace
    val scope = androidx.compose.runtime.rememberCoroutineScope()
    val turns = remember { Animatable(0f) }
    LaunchedEffect(st.fresh.worktreeTurns) {
        if (st.fresh.worktreeTurns > 0) Haptic.SELECTION.play()
        turns.animateTo(st.fresh.worktreeTurns * 180f, spring(dampingRatio = 0.75f, stiffness = Spring.StiffnessMediumLow))
    }
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 18.dp),
        horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically,
    ) {
        Row(
            Modifier.height(32.dp).background(p.fill2, Capsule)
                .then(if (canInPlace) Modifier.tap(id = "thread-worktree") { st.setWorktree(!place.worktree) } else Modifier.testTag("thread-worktree"))
                .padding(horizontal = 10.dp),
            horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym(if (worktree) "arrow.triangle.branch" else "folder", 13.dp, color = p.label)
            T(if (worktree) L("Separate worktree") else L("Current checkout"), style = Type.footnote, maxLines = 1)
            if (canInPlace) Sym("arrow.left.arrow.right", 10.dp, Modifier.rotate(turns.value), color = p.tertiaryLabel)
        }
        if (st.groupCanPick) {
            PullDownMenu({
                listOf<MenuItem>(MenuItem.Heading(L("Repositories in This Session"))) + g.membersList.map { m ->
                    val on = m.projectId in st.groupRepos
                    // At least one stays.
                    MenuItem.Action(m.projectId, checked = on, enabled = !(on && st.groupRepos.size <= 1), id = "group-repo-${m.projectId}") {
                        st.groupRepos = if (on) st.groupRepos - m.projectId else g.membersList.map { it.projectId }.filter { it == m.projectId || it in st.groupRepos }
                        scope.launch { st.loadGroupBranches() }
                    }
                }
            }) { open ->
                Row(
                    Modifier.height(30.dp).background(p.fill, Capsule).tap(id = "group-repos", onClick = open).padding(horizontal = 10.dp),
                    horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically,
                ) {
                    Sym("square.stack.3d.up", 12.dp, color = p.secondaryLabel)
                    T(L("Repositories %lld/%lld", st.groupRepos.size.toLong(), total.toLong()), style = Type.footnote, color = p.secondaryLabel, maxLines = 1)
                    Sym("chevron.down", 9.dp, color = p.tertiaryLabel)
                }
            }
        }
        if (worktree) {
            PullDownMenu({
                buildList {
                    add(MenuItem.Action(L("Start from Remote"), checked = place.fromRemote) { st.place = st.place.copy(fromRemote = !st.place.fromRemote) })
                    add(MenuItem.Divider)
                    add(MenuItem.Heading(L("A repository without the branch starts from its own default base branch.")))
                    add(MenuItem.Action(L("Default Branch"), subtitle = L("Each repository from its own default base branch"), checked = place.base.isEmpty()) { st.place = st.place.copy(base = "") })
                    for (b in st.groupBranchList ?: emptyList()) {
                        val only = if (b.has.size < taken.size) L("Only in %@", listText(b.has)) else null
                        add(MenuItem.Action(b.name, subtitle = only, checked = place.base == b.name) { st.place = st.place.copy(base = b.name) })
                    }
                }
            }) { open ->
                Row(
                    Modifier.height(30.dp).background(p.fill, Capsule).tap(id = "thread-branch", onClick = open).padding(horizontal = 10.dp),
                    horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically,
                ) {
                    Sym("point.topleft.down.to.point.bottomright.curvepath", 12.dp, color = p.secondaryLabel)
                    if (place.base.isEmpty()) {
                        T(L("From default branch"), style = Type.footnote, color = p.secondaryLabel, maxLines = 1)
                    } else {
                        val (before, after) = L("From %@", "\u0000").split("\u0000").let { it[0] to it.getOrElse(1) { "" } }
                        T(
                            buildAnnotatedString {
                                append(before)
                                withStyle(SpanStyle(fontFamily = androidx.compose.ui.text.font.FontFamily.Monospace, color = p.label)) {
                                    append((if (place.fromRemote) "origin/" else "") + place.base)
                                }
                                append(after)
                            },
                            style = Type.footnote, color = p.secondaryLabel, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.widthIn(max = 200.dp),
                        )
                    }
                    Sym("chevron.down", 9.dp, color = p.tertiaryLabel)
                }
            }
        }
        Spacer(Modifier.weight(1f))
    }
}
