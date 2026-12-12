package io.hermesh.android.main

import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.PathMeasure
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.hermesh.android.LocalModel
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.BadgeSize
import io.hermesh.android.ui.EnvironmentBadge
import io.hermesh.android.ui.GrantAvatar
import io.hermesh.android.ui.Mark
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.clockSeconds
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.environmentState
import io.hermesh.android.ui.reduceMotion
import io.hermesh.android.ui.size
import io.hermesh.android.ui.tap
import io.hermesh.android.ui.weight
import io.hermesh.kit.L
import io.hermesh.sessions.EnvironmentConnectionState
import io.hermesh.sessions.LinkMap
import io.hermesh.sessions.LinkMapLayout
import io.hermesh.sessions.MapCurve
import io.hermesh.sessions.agentTitle
import kotlinx.coroutines.delay

/** What is at work on the overview: the map's lines and dots, a tile's bar. */
val liveColor: Color
    @Composable get() = if (colors.dark) Color(0.655f, 0.694f, 0.78f) else Color(0.373f, 0.42f, 0.522f)

/**
 * The link map (docs/overview-usage.md §4.2), in a card of the overview's: who may use the owner's environments down
 * the left, Hermesh in the middle, the environments down the right, and one weighted line for each (sender,
 * environment) pair with sessions that have not finished, with dots moving along those at work.
 *
 * A node picked keeps what goes through it (lit) and dims the rest; the node picked again, or Hermesh, shows all. When
 * the deck's card in front changes (spot moves), all but what it is about (mine) dips for a moment.
 */
@Composable
fun LinkMapView(map: LinkMap, lit: Set<String>?, mine: Set<String>, mineLine: String?, spot: Int, awake: Boolean, picked: String?, setPicked: (String?) -> Unit) {
    val model = LocalModel.current
    val still = reduceMotion()
    var dipped by remember { mutableStateOf(false) }
    LaunchedEffect(spot) {
        if (spot == 0 || mine.isEmpty() || still) return@LaunchedEffect
        dipped = true
        delay(900)
        dipped = false
    }
    val live = liveColor
    val primary = colors.label
    fun shownNode(id: String, own: Boolean): Float =
        (if (lit?.contains(id) ?: true) 1f else 0.14f) * (if (dipped && !(own && id in mine)) 0.2f else 1f)
    fun shownLine(line: LinkMap.Line): Float =
        (if (picked == null || line.sender == picked || line.environment == picked) 1f else 0.14f) * (if (dipped && line.id != mineLine) 0.2f else 1f)

    Box(
        Modifier.fillMaxWidth().background(colors.secondaryGroupedBackground, Rounded(26.dp)).padding(12.dp)
            .testTag("link-map"),
    ) {
        BoxWithConstraints(Modifier.fillMaxWidth().height(LinkMapLayout.height(map).dp)) {
            val width = maxWidth.value.toDouble()
            val layout = remember(map, width) { LinkMapLayout.of(map, width) }
            val nodes = map.senders + map.environments
            // Each node's share of the light, eased as picks and dips change.
            val nodeAlpha = nodes.associate { n -> n.id to key(n.id) { animateFloatAsState(shownNode(n.id, true), tween(300), label = "n").value } }
            val linkAlpha = nodes.associate { n -> n.id to key(n.id) { animateFloatAsState(shownNode(n.id, mineLine == null), tween(300), label = "l").value } }
            val lineAlpha = map.lines.associate { l -> l.id to key(l.id) { animateFloatAsState(shownLine(l), tween(300), label = "w").value } }
            val atWork = map.lines.filter { it.atWork && shownLine(it) == 1f }.mapNotNull { layout.ways[it.id] }
            val t by clockSeconds(running = atWork.isNotEmpty() && awake && !still)
            Canvas(Modifier.fillMaxSize()) {
                val k = density
                if (map.lines.any { it.atWork }) {
                    val c = Offset(layout.hub.x.toFloat() * k, layout.hub.y.toFloat() * k)
                    drawCircle(Brush.radialGradient(listOf(live.copy(alpha = 0.22f), Color.Transparent), c, 52 * k), 52 * k, c)
                }
                for (n in nodes) {
                    val link = layout.links[n.id] ?: continue
                    val path = curves(listOf(link), k)
                    val plain = n.kind == LinkMap.Kind.Sender || n.kind == LinkMap.Kind.Environment
                    drawPath(
                        path, primary.copy(alpha = 0.13f * (linkAlpha[n.id] ?: 1f)),
                        style = Stroke(1 * k, pathEffect = if (plain) null else PathEffect.dashPathEffect(floatArrayOf(2 * k, 5 * k))),
                    )
                    // The node's half of its lines, summed, so that a shared run is drawn once.
                    val touching = map.lines.filter { it.sender == n.id || it.environment == n.id }
                    if (touching.isEmpty()) continue
                    val focused = touching.filter { shownLine(it) == 1f }
                    val active = focused.ifEmpty { touching }
                    val total = active.sumOf { it.count }
                    val a = minOf(0.8, 0.58 + 0.06 * maxOf(total - 1, 0)).toFloat()
                    val o = if (focused.isEmpty()) touching.maxOf { lineAlpha[it.id] ?: 0.14f } else 1f
                    drawPath(path, live.copy(alpha = a * o), style = Stroke(LinkMap.strokeWidth(total).toFloat() * k, cap = StrokeCap.Round))
                }
                if (!still && awake) comets(atWork, t, live, k)
            }
            Hub(Modifier.offset((layout.hub.x - 25).dp, (layout.hub.y - 25).dp)) { setPicked(null) }
            val sideMax = (map.senders.mapNotNull { layout.frames[it.id]?.width }.maxOrNull() ?: 0.0) + (map.environments.mapNotNull { layout.frames[it.id]?.width }.maxOrNull() ?: 0.0)
            val centerSpan = maxOf(72.0, layout.size.width - sideMax - 12)
            Column(
                Modifier.offset((layout.hub.x - centerSpan / 2).dp, (layout.hub.y + layout.hubRadius + 20 - 14).dp).width(centerSpan.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(1.5.dp),
            ) {
                T("Hermesh", style = Type.caption.weight(FontWeight.SemiBold), maxLines = 1)
                T(L("End-to-end encrypted"), style = Type.caption.size(10.sp), color = colors.secondaryLabel, maxLines = 1, align = TextAlign.Center)
            }
            for (n in nodes) {
                val f = layout.frames[n.id] ?: continue
                Box(Modifier.offset(f.x.dp, f.y.dp).size(f.width.dp, f.height.dp).alpha(nodeAlpha[n.id] ?: 1f)) {
                    Node(n, picked, setPicked, model)
                }
            }
        }
    }
}

/** A line's curves as one path: its two, joined by a straight run through the hub. */
private fun curves(cs: List<MapCurve>, k: Float): Path = Path().apply {
    cs.forEachIndexed { i, c ->
        if (i == 0) moveTo(c.from.x.toFloat() * k, c.from.y.toFloat() * k) else lineTo(c.from.x.toFloat() * k, c.from.y.toFloat() * k)
        cubicTo(c.control1.x.toFloat() * k, c.control1.y.toFloat() * k, c.control2.x.toFloat() * k, c.control2.y.toFloat() * k, c.to.x.toFloat() * k, c.to.y.toFloat() * k)
    }
}

/** The dots along the sessions at work: two comets a way, half a lap apart, each a dot and three fainter ones after it. */
private fun DrawScope.comets(ways: List<List<MapCurve>>, t: Double, color: Color, k: Float) {
    ways.forEachIndexed { i, way ->
        val measure = PathMeasure().apply { setPath(curves(way, k), false) }
        val length = measure.length
        val lap = 4.2 + i * 0.6
        for (comet in 0 until 2) {
            for (tail in 0 until 4) {
                val r = (2.6f - 0.32f * tail) * k
                val base = if (tail == 0) 1f else 0.45f - 0.1f * tail
                val phase = (((t - tail * 0.05 + comet * lap / 2) % lap) + lap) % lap / lap
                val alpha = when {
                    phase < 0.1 -> base * (phase / 0.1).toFloat()
                    phase > 0.9 -> base * ((1 - phase) / 0.1).toFloat()
                    else -> base
                }
                drawCircle(color.copy(alpha = color.alpha * alpha), r, measure.getPosition((phase * length).toFloat()))
            }
        }
    }
}

@Composable
private fun Hub(modifier: Modifier, onClick: () -> Unit) {
    val p = colors
    Box(
        modifier.size(50.dp).shadow(7.dp, CircleShape, ambientColor = Color.Black.copy(alpha = 0.14f), spotColor = Color.Black.copy(alpha = 0.14f))
            .background(if (p.dark) p.tertiaryGroupedBackground else Color.White, CircleShape)
            .border(0.8.dp, p.label.copy(alpha = 0.1f), CircleShape)
            .tap(id = "map-hub", label = "Hermesh", onClick = onClick),
        contentAlignment = Alignment.Center,
    ) { Mark(29.dp) }
}

@Composable
private fun Node(n: LinkMap.Node, picked: String?, setPicked: (String?) -> Unit, model: io.hermesh.android.AppModel) {
    when (val kind = n.kind) {
        is LinkMap.Kind.More -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            T(L("%lld more", kind.count), style = Type.caption, color = colors.secondaryLabel)
        }
        LinkMap.Kind.Sender -> NodeBox(n, picked, setPicked) {
            Row(horizontalArrangement = Arrangement.spacedBy(7.dp), verticalAlignment = Alignment.CenterVertically) {
                val c = model.clients.firstOrNull { LinkMap.sender(it.clientId) == n.id }
                if (c != null) {
                    GrantAvatar(c, 24.dp)
                } else {
                    Box(Modifier.size(24.dp).background(colors.tertiaryFill, Rounded(6.5.dp)), contentAlignment = Alignment.Center) {
                        Sym("person.fill", 12.dp, color = colors.secondaryLabel)
                    }
                }
                T(n.title, Modifier.weight(1f), style = Type.subheadline.weight(FontWeight.Medium), maxLines = 1)
            }
        }
        LinkMap.Kind.Environment -> {
            val machine = model.machines.firstOrNull { LinkMap.environment(it.machineId) == n.id }
            NodeBox(n, picked, setPicked, label = (listOf(n.title) + n.agents.map(::agentTitle)).joinToString(", ")) {
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                        EnvironmentBadge(
                            machine, BadgeSize.SM, tiled = false,
                            state = if (machine == null) (if (n.offline) EnvironmentConnectionState.Offline else EnvironmentConnectionState.Online) else model.environmentState(machine),
                        )
                        T(n.title, style = Type.subheadline.weight(FontWeight.Medium), color = if (n.offline) colors.secondaryLabel else colors.label, maxLines = 1)
                    }
                    if (n.agents.isNotEmpty()) {
                        Row(Modifier.height(15.dp), horizontalArrangement = Arrangement.spacedBy(3.5.dp)) { for (a in n.agents.take(5)) AgentLogo(a, 15.dp) }
                    }
                }
            }
        }
    }
}

@Composable
private fun NodeBox(n: LinkMap.Node, picked: String?, setPicked: (String?) -> Unit, label: String? = null, content: @Composable () -> Unit) {
    val p = colors
    val on = picked == n.id
    val shape = Rounded(14.dp)
    Box(
        Modifier.fillMaxSize()
            .background(if (on) p.accent.copy(alpha = 0.14f) else if (p.dark) p.tertiaryGroupedBackground else Color(0.96f, 0.965f, 0.98f), shape)
            .border(if (on) 1.5.dp else 0.8.dp, if (on) p.accent else p.label.copy(alpha = 0.08f), shape)
            .tap(id = "map-${n.title}") { setPicked(if (on) null else n.id) }
            .semantics(mergeDescendants = label == null) {
                selected = on
                if (label != null) contentDescription = label
            }
            .padding(horizontal = 9.dp),
        contentAlignment = Alignment.CenterStart,
    ) { content() }
}
