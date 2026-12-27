package io.hermesh.sessions

import io.hermesh.kit.Pt
import io.hermesh.kit.Rect
import io.hermesh.kit.Sz
import kotlin.math.log2
import kotlin.math.max
import kotlin.math.min

// The overview (docs/overview-usage.md §4): what needs the owner, as a deck; the link map of who may use which
// environment and what goes between them now; under it what runs and what finished. A port of
// HermeshSessions/Overview.swift.

/** A thing that needs the owner, by what it is about. */
sealed class Need {
    abstract val id: String

    /** A session waits for an answer. */
    data class Question(val sessionId: String) : Need() {
        override val id get() = "q:$sessionId"
    }

    /** A request to connect, by its code. */
    data class Pairing(val code: String) : Need() {
        override val id get() = "p:$code"
    }

    /** Someone asks to observe a session this device shared (docs/collaboration.md §3.1), by the offer's id. */
    data class ShareRequest(val offerId: String) : Need() {
        override val id get() = "sr:$offerId"
    }

    /** Someone asks to see a session shared as a web page (docs/session-web-share.md), by their id on its list. */
    data class PageAsk(val viewerId: String) : Need() {
        override val id get() = "pa:$viewerId"
    }

    /** A session has collaborator messages waiting for the owner (docs/collaboration-collaborator.md §3.5). */
    data class Proposals(val sessionId: String) : Need() {
        override val id get() = "pr:$sessionId"
    }

    /** An invite to someone's session, sent to this account's email address (§4.10), by the offer's id. */
    data class ShareInvite(val offerId: String) : Need() {
        override val id get() = "si:$offerId"
    }

    /** A session's last turn failed. */
    data class Failed(val sessionId: String) : Need() {
        override val id get() = "f:$sessionId"
    }

    /** A grant about to end, by its id. */
    data class Expiring(val grantId: String) : Need() {
        override val id get() = "g:$grantId"
    }

    /** The guide put off has a step left. */
    data object Guide : Need() {
        override val id get() = "guide"
    }

    /** Her runs nowhere yet. */
    data object HerOff : Need() {
        override val id get() = "her"
    }

    data object NotificationsOff : Need() {
        override val id get() = "notifications"
    }

    /** This phone is the only device that can approve. */
    data object SecondDevice : Need() {
        override val id get() = "device"
    }
}

/** What needs the owner, the most pressing first: questions (the latest first), requests to connect, failures, reminders. */
fun needs(
    team: TeamState,
    pairings: List<String>,
    expiring: List<String>,
    guide: Boolean,
    herOff: Boolean,
    notificationsOff: Boolean,
    secondDevice: Boolean,
    shareRequests: List<String> = emptyList(),
    shareInvites: List<String> = emptyList(),
    pageAsks: List<String> = emptyList(),
): List<Need> {
    val seenProposals = HashSet<String>()
    val proposed = (team.waiting + team.running + team.failed + team.finished)
        .filter { it.pendingProposals > 0 && seenProposals.add(it.sessionId) }
        .sortedByDescending { it.updatedDate }
        .map { Need.Proposals(it.sessionId) }
    return team.waiting.map { Need.Question(it.sessionId) } + pairings.map { Need.Pairing(it) } + shareRequests.map { Need.ShareRequest(it) } +
        pageAsks.map { Need.PageAsk(it) } + proposed + shareInvites.map { Need.ShareInvite(it) } + team.failed.map { Need.Failed(it.sessionId) } +
        expiring.map { Need.Expiring(it) } + listOfNotNull(
            Need.Guide.takeIf { guide }, Need.HerOff.takeIf { herOff },
            Need.NotificationsOff.takeIf { notificationsOff }, Need.SecondDevice.takeIf { secondDevice },
        )
}

/**
 * Which of the needs is in front of the deck: the one that was, while it is still there; else the one that took its
 * place (the next, or the last when it was the last); the first when there was none.
 */
fun deckFront(needs: List<Need>, was: String?, at: Int): Int {
    if (was != null) needs.indexOfFirst { it.id == was }.let { if (it >= 0) return it }
    return max(0, min(at, needs.size - 1))
}

/** What just came that waits on the owner (a question, a request to connect or to share): it goes in front of the deck. */
fun arrived(needs: List<Need>, before: List<String>): Need? =
    needs.firstOrNull {
        (it is Need.Question || it is Need.Pairing || it is Need.ShareRequest || it is Need.PageAsk || it is Need.Proposals || it is Need.ShareInvite) && it.id !in before
    }

/**
 * Who may use the owner's environments, the environments, and one line per (sender, environment) pair that has
 * sessions not finished (at work, waiting or failed), weighted by how many there are.
 */
data class LinkMap(val senders: List<Node>, val environments: List<Node>, val lines: List<Line>) {
    sealed class Kind {
        data object Sender : Kind()
        data object Environment : Kind()

        /** The ones a side has no room for. */
        data class More(val count: Int) : Kind()
    }

    data class Node(
        val id: String,
        val kind: Kind,
        val title: String = "",
        /** An environment's coding agents that can be used. */
        val agents: List<String> = emptyList(),
        /** An environment that is offline. */
        val offline: Boolean = false,
    )

    data class Line(
        val sender: String,
        val environment: String,
        /** Unsettled sessions between this sender and environment. */
        val count: Int = 1,
        val atWork: Boolean,
    ) {
        val id get() = line(sender, environment)

        /** Stroke width: 1.5 pt for a single session, gently stepped up to a 2.8 pt cap. */
        val strokeWidth get() = strokeWidth(count)
    }

    /** Every node a picked node's sessions touch, itself included. */
    fun touched(node: String, sessions: List<Session>): Set<String> {
        val out = linkedSetOf(node)
        for (s in sessions) {
            if (sender(s.createdBy) == node || environment(s.machineId) == node) {
                out += sender(s.createdBy)
                out += environment(s.machineId)
            }
        }
        return out
    }

    companion object {
        fun strokeWidth(count: Int): Double = min(2.8, 1.5 + 0.55 * log2(max(count, 1).toDouble()))

        /** A side shows at most this many; one more is "N more". */
        const val MOST = 6

        /** The owner as a sender (`Session.created_by` of a session the owner started). */
        const val OWNER = "owner"

        fun sender(clientId: String) = "s:$clientId"
        fun environment(machineId: String) = "e:$machineId"
        fun line(sender: String, environment: String) = "$sender|$environment"
    }
}

/** A grant as the map draws it. */
data class MapSender(val clientId: String, val title: String)

/** An environment as the map draws it. */
data class MapEnvironment(
    val machineId: String,
    val title: String,
    /** This device's own. */
    val local: Boolean = false,
    val online: Boolean = true,
    val agents: List<String> = emptyList(),
)

/**
 * The map of the grants in use and the environments: the senders the busiest first, the owner among them while a
 * session of the owner's has not finished; the environments this device's own first, then those online.
 * owner: what the owner is called.
 */
fun linkMap(senders: List<MapSender>, environments: List<MapEnvironment>, team: TeamState, owner: String): LinkMap {
    val live = team.running + team.waiting + team.failed
    val count = HashMap<String, Int>()
    for (s in live) count[s.createdBy] = (count[s.createdBy] ?: 0) + 1
    val from = senders.toMutableList()
    if (count[LinkMap.OWNER] != null && from.none { it.clientId == LinkMap.OWNER }) from += MapSender(LinkMap.OWNER, owner)
    // Stable: grants with as many keep the order they came in.
    val ranked = from.sortedByDescending { count[it.clientId] ?: 0 }
    val placed = environments.sortedWith(compareBy<MapEnvironment> { !it.local }.thenBy { !it.online })

    // Adding a grant or an environment is rare: the map draws no place for one (the menu and New have them).
    fun side(nodes: List<LinkMap.Node>, more: String): List<LinkMap.Node> =
        if (nodes.size <= LinkMap.MOST) nodes else nodes.take(LinkMap.MOST - 1) + LinkMap.Node(more, LinkMap.Kind.More(nodes.size - LinkMap.MOST + 1))
    val left = side(ranked.map { LinkMap.Node(LinkMap.sender(it.clientId), LinkMap.Kind.Sender, it.title) }, "s:…")
    val right = side(
        placed.map { LinkMap.Node(LinkMap.environment(it.machineId), LinkMap.Kind.Environment, it.title, it.agents, !it.online) },
        "e:…",
    )
    val shown = (left + right).map { it.id }.toSet()
    val seen = HashSet<String>()
    val byPair = HashMap<String, Int>()
    val lines = mutableListOf<LinkMap.Line>()
    for (s in live) {
        if (!seen.add(s.sessionId)) continue
        val a = LinkMap.sender(s.createdBy)
        val b = LinkMap.environment(s.machineId)
        if (a !in shown || b !in shown) continue
        val key = LinkMap.line(a, b)
        val i = byPair[key]
        if (i != null) {
            lines[i] = lines[i].copy(count = lines[i].count + 1, atWork = lines[i].atWork || s.isActive)
        } else {
            byPair[key] = lines.size
            lines += LinkMap.Line(a, b, 1, s.isActive)
        }
    }
    return LinkMap(left, right, lines)
}

/** A cubic curve of the map. */
data class MapCurve(val from: Pt, val control1: Pt, val control2: Pt, val to: Pt)

/** Where the map's nodes, links and lines are in a given width: the senders down the left, Hermesh in the middle, the environments down the right. */
data class LinkMapLayout(
    val size: Sz,
    val hub: Pt,
    val hubRadius: Double,
    /** A node's frame, by its id. */
    val frames: Map<String, Rect>,
    /** A node's plain link to the hub, by its id. */
    val links: Map<String, MapCurve>,
    /** A line's way, by its id: to the hub, and from it (joined by a straight run through the hub). */
    val ways: Map<String, List<MapCurve>>,
) {
    companion object {
        fun height(map: LinkMap): Double {
            val senderGap = if (map.senders.size > 2) 48.0 else 54.0
            val environmentGap = 60.0
            return maxOf(map.senders.size * senderGap, map.environments.size * environmentGap, 132.0)
        }

        fun of(map: LinkMap, width: Double): LinkMapLayout {
            val senderWidth = min(158.0, roundAway(width * 0.325).toDouble())
            val environmentWidth = min(170.0, roundAway(width * 0.34).toDouble())
            val senderGap = if (map.senders.size > 2) 48.0 else 54.0
            val environmentGap = 60.0
            val height = height(map)
            val radius = 25.0
            val center = Pt(senderWidth + (width - senderWidth - environmentWidth) / 2, height / 2 - 10)
            val hubLeft = center.x - radius - 3
            val hubRight = center.x + radius + 3
            fun y(i: Int, n: Int, gap: Double) = height / 2 + (i - (n - 1) / 2.0) * gap
            fun curve(a: Pt, b: Pt): MapCurve {
                val k = (b.x - a.x) * 0.55
                return MapCurve(a, Pt(a.x + k, a.y), Pt(b.x - k, b.y), b)
            }
            val frames = HashMap<String, Rect>()
            val links = HashMap<String, MapCurve>()
            val senderY = HashMap<String, Double>()
            val environmentY = HashMap<String, Double>()
            map.senders.forEachIndexed { i, n ->
                val cy = y(i, map.senders.size, senderGap)
                val h = if (n.kind == LinkMap.Kind.Sender) 40.0 else 34.0
                frames[n.id] = Rect(0.0, cy - h / 2, senderWidth, h)
                links[n.id] = curve(Pt(senderWidth, cy), Pt(hubLeft, center.y))
                senderY[n.id] = cy
            }
            map.environments.forEachIndexed { i, n ->
                val cy = y(i, map.environments.size, environmentGap)
                val h = if (n.kind == LinkMap.Kind.Environment) 50.0 else 34.0
                frames[n.id] = Rect(width - environmentWidth, cy - h / 2, environmentWidth, h)
                links[n.id] = curve(Pt(hubRight, center.y), Pt(width - environmentWidth, cy))
                environmentY[n.id] = cy
            }
            val ways = HashMap<String, List<MapCurve>>()
            for (line in map.lines) {
                val a = senderY[line.sender] ?: continue
                val b = environmentY[line.environment] ?: continue
                ways[line.id] = listOf(
                    curve(Pt(senderWidth, a), Pt(hubLeft, center.y)),
                    curve(Pt(hubRight, center.y), Pt(width - environmentWidth, b)),
                )
            }
            return LinkMapLayout(Sz(width, height), center, radius, frames, links, ways)
        }
    }
}

/** The sessions through a node of the map: those that need the owner, then those at work, then those that finished. */
fun sessionsThrough(node: String, team: TeamState): List<Session> =
    (team.waiting + team.failed + team.running + team.finished).filter { LinkMap.sender(it.createdBy) == node || LinkMap.environment(it.machineId) == node }
