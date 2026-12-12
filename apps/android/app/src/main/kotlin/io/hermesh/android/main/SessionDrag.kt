package io.hermesh.android.main

import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.scrollBy
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Modifier
import androidx.compose.ui.composed
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass.Session
import io.hermesh.android.AppModel
import io.hermesh.android.Haptic
import io.hermesh.android.LocalModel
import io.hermesh.android.SessionDropHighlight
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.medium
import io.hermesh.sessions.SessionBucket
import io.hermesh.sessions.SessionGrouping
import io.hermesh.sessions.SessionSection
import io.hermesh.sessions.agentShortTitle
import io.hermesh.sessions.displayTitle
import io.hermesh.sessions.isHerConversation
import io.hermesh.sessions.naturalSectionKey
import java.time.Instant
import kotlin.math.max

// Dragging a session in the menu and the hub (SessionMigrationViews.swift's drag and drop): long-press a row and move
// it to drag it. Over a row of its own section it is put there in the custom order; over an environment's section or
// pill it moves there; over Pinned's heading it is pinned. The row's long press starts it; the list it is in follows
// the finger from then on (the row may scroll away under it), scrolling at its edges, and drops it where it is let go.

/** What a place in a list takes a dragged session as. */
internal sealed class DropTarget {
    var bounds = Rect.Zero

    /** A top-level row: dropped on, the session goes before or after it, or moves to its environment's section. */
    class SessionRow(var session: Session, var section: SessionSection?, var visibleTopIDs: List<String>, var dayMidpoint: Instant) : DropTarget()

    /** A section's heading or its empty line: an environment's moves the session there, Pinned's pins it. */
    class Section(var section: SessionSection) : DropTarget()

    /** An environment's pill in the hub: the session moves there. */
    class MachinePill(var machine: Local.Machine) : DropTarget()
}

/** What letting go over a target does. */
private sealed class DropAction {
    abstract val highlight: SessionDropHighlight?

    class Migrate(val machineID: String, override val highlight: SessionDropHighlight) : DropAction()
    class Reorder(val section: SessionSection, val visibleTopIDs: List<String>, val slot: Int, override val highlight: SessionDropHighlight?) : DropAction()
}

/** The one drag there can be: the session, where the finger is in the window, and the places it can go. */
internal object SessionDrag {
    var session by mutableStateOf<Session?>(null)
        private set
    var at by mutableStateOf(Offset.Zero)
        private set

    /** The list the drag started in: only its targets take it, only it scrolls. */
    var host: Any? = null
        private set
    private val targets = HashMap<Any, Pair<Any, DropTarget>>()

    fun register(host: Any, key: Any, target: DropTarget) {
        targets[key] = host to target
    }

    fun unregister(key: Any) {
        targets.remove(key)
    }

    fun start(model: AppModel, host: Any, s: Session, at: Offset) {
        this.host = host
        session = s
        this.at = at
        model.draggingSessionID = s.sessionId
        model.sessionDropHighlight = null
        Haptic.ARMED.play()
    }

    fun move(model: AppModel, to: Offset) {
        at = to
        val dragged = session ?: return
        val next = action(model, dragged)?.highlight
        if (model.sessionDropHighlight != next) model.sessionDropHighlight = next
    }

    fun drop(model: AppModel) {
        val dragged = session ?: return
        val act = action(model, dragged)
        end(model)
        when (act) {
            is DropAction.Migrate -> model.requestMigrateSession(dragged, act.machineID)
            is DropAction.Reorder -> {
                Haptic.ARMED.play()
                model.reorderSession(dragged.sessionId, act.section, act.visibleTopIDs, act.slot)
            }
            null -> {}
        }
    }

    fun end(model: AppModel) {
        session = null
        host = null
        model.draggingSessionID = null
        model.sessionDropHighlight = null
    }

    private fun action(model: AppModel, dragged: Session): DropAction? {
        val target = targets.values.firstOrNull { (h, t) -> h === host && t.bounds.contains(at) }?.second ?: return null
        val current = model.session(dragged.sessionId) ?: dragged
        return when (target) {
            is DropTarget.SessionRow -> rowAction(model, target, current)
            is DropTarget.Section -> {
                val section = target.section
                when {
                    section.grouping == SessionGrouping.Machine && section.key != current.machineId -> migrate(model, current, section.key, pill = false)
                    section.key == SessionBucket.Pinned.raw && !current.pinned ->
                        DropAction.Reorder(section, section.sessions.map { it.sessionId }, 0, SessionDropHighlight.PinHeader)
                    else -> null
                }
            }
            is DropTarget.MachinePill ->
                if (target.machine.machineId == current.machineId) null else migrate(model, current, target.machine.machineId, pill = true)
        }
    }

    private fun migrate(model: AppModel, s: Session, machineID: String, pill: Boolean): DropAction {
        val allowed = model.preflightMigration(s, machineID).isAllowed
        return DropAction.Migrate(
            machineID,
            if (pill) SessionDropHighlight.MachinePill(machineID, allowed) else SessionDropHighlight.MachineSection(machineID, allowed),
        )
    }

    private fun rowAction(model: AppModel, row: DropTarget.SessionRow, dragged: Session): DropAction? {
        val section = row.section ?: return null
        if (section.grouping == SessionGrouping.Machine && section.key != dragged.machineId) return migrate(model, dragged, section.key, pill = false)
        val isPinned = section.key == SessionBucket.Pinned.raw
        val natural = naturalSectionKey(model.listView, dragged, row.dayMidpoint, model.sentFrom(dragged))
        if (!isPinned && section.id != natural) return null
        if (row.session.sessionId == dragged.sessionId) {
            return DropAction.Reorder(section, row.visibleTopIDs, max(0, row.visibleTopIDs.indexOf(dragged.sessionId)), null)
        }
        val minHeight = 36f * densityScale
        val after = at.y - row.bounds.top >= max(minHeight, row.bounds.height) * 0.5f
        val others = row.visibleTopIDs.filter { it != dragged.sessionId }
        val idx = others.indexOf(row.session.sessionId).takeIf { it >= 0 } ?: return null
        return DropAction.Reorder(section, row.visibleTopIDs, idx + if (after) 1 else 0, SessionDropHighlight.RowSlot(section.id, row.session.sessionId, after))
    }

    /** Pixels in a point, for the half-row rule's 36-point floor. */
    var densityScale = 1f
}

/** Which list the targets under it belong to: the one a drag started in takes it. */
internal val LocalSessionDragHost = staticCompositionLocalOf<Any?> { null }

/** Makes this place a target of a session dragged in its list. */
internal fun Modifier.sessionDropTarget(target: DropTarget): Modifier = composed {
    val host = LocalSessionDragHost.current ?: return@composed Modifier
    val key = remember { Any() }
    DisposableEffect(key) { onDispose { SessionDrag.unregister(key) } }
    onGloballyPositioned {
        target.bounds = it.boundsInWindow()
        SessionDrag.register(host, key, target)
    }
}

/**
 * The list sessions are dragged in: follows the finger once a row's long press became a drag (consuming it, so the
 * list itself does not scroll with it), scrolls near its top and bottom edges, and drops where the finger lifts.
 */
@Composable
internal fun SessionDragHost(state: LazyListState, content: @Composable (Modifier) -> Unit) {
    val model = LocalModel.current
    val host = remember { Any() }
    val density = LocalDensity.current
    SessionDrag.densityScale = density.density
    val coords = remember { arrayOfNulls<LayoutCoordinates>(1) }
    var bounds by remember { mutableStateOf(Rect.Zero) }
    val dragging = SessionDrag.session != null && SessionDrag.host === host
    LaunchedEffect(dragging) {
        if (!dragging) return@LaunchedEffect
        val zone = with(density) { 72.dp.toPx() }
        val fastest = with(density) { 14.dp.toPx() }
        while (true) {
            withFrameNanos {}
            val y = SessionDrag.at.y
            val push = when {
                y < bounds.top + zone -> -(1f - (y - bounds.top).coerceAtLeast(0f) / zone)
                y > bounds.bottom - zone -> 1f - (bounds.bottom - y).coerceAtLeast(0f) / zone
                else -> 0f
            }
            if (push != 0f) {
                state.scrollBy(push * fastest)
                SessionDrag.move(model, SessionDrag.at)
            }
        }
    }
    val modifier = Modifier
        .onGloballyPositioned {
            coords[0] = it
            bounds = it.boundsInWindow()
        }
        .pointerInput(host) {
            awaitPointerEventScope {
                while (true) {
                    val ev = awaitPointerEvent(PointerEventPass.Initial)
                    if (SessionDrag.session == null || SessionDrag.host !== host) continue
                    val c = ev.changes.firstOrNull() ?: continue
                    val at = coords[0]?.takeIf { it.isAttached }?.localToWindow(c.position) ?: c.position
                    if (c.pressed) SessionDrag.move(model, at) else SessionDrag.drop(model)
                    ev.changes.forEach { it.consume() }
                }
            }
        }
    CompositionLocalProvider(LocalSessionDragHost provides host) { content(modifier) }
}

/** What follows the finger while a session is dragged: its title, and its agent and environment (SessionDragPreview). */
@Composable
internal fun SessionDragLayer() {
    val model = LocalModel.current
    val s = SessionDrag.session ?: return
    var size by remember { mutableStateOf(IntSize.Zero) }
    val origin = remember { arrayOfNulls<LayoutCoordinates>(1) }
    Box(Modifier.fillMaxSize().onGloballyPositioned { origin[0] = it }) {
        val at = origin[0]?.takeIf { it.isAttached }?.windowToLocal(SessionDrag.at) ?: SessionDrag.at
        Row(
            Modifier
                .graphicsLayer {
                    translationX = at.x - size.width / 2f
                    translationY = at.y - size.height - 12.dp.toPx()
                }
                .onSizeChanged { size = it }
                .widthIn(max = 260.dp)
                .shadow(16.dp, Rounded(14.dp))
                .background(colors.secondaryGroupedBackground, Rounded(14.dp))
                .padding(horizontal = 14.dp, vertical = 9.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            if (s.isHerConversation) AgentLogo(s.agent, 18.dp)
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                T(s.displayTitle, style = Type.subheadline.medium, maxLines = 1)
                T("${agentShortTitle(s.agent)} · ${model.machineName(s.machineId)}", style = Type.caption, color = colors.secondaryLabel, maxLines = 1)
            }
        }
    }
}
