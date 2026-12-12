package io.hermesh.her

import java.time.Instant
import java.time.OffsetDateTime

// Secure cards (docs/her-secure-cards.md §3, §4): what her made for the owner to answer, as send_to_user's result
// carries it, how each stands, and the answer that goes back (cards/answer). What the owner types goes into the
// answer and nowhere else.

data class HerCard(
    val id: String,
    val kind: String,
    /** "her": nothing the owner said began the task that asks. */
    val askedBy: String,
    val expiresAt: Instant?,
    /** Console calls made when the owner agrees; a value goes where a string is "<value:FIELD_ID>". */
    val ops: JSON,
    /** A `connect` card's: a connector added by its address, signed in to again, or having its key updated. */
    val connect: Connect? = null,
    /** A `site_login` card's: verified login fields inspected from an isolated browser page. */
    val siteLogin: SiteLogin? = null,
) {
    data class Connect(
        val name: String,
        val url: String,
        val host: String,
        val command: String?,
        val args: List<String>,
        val env: Map<String, String>,
        /** Signing in again or updating a stored key. */
        val reconnect: Boolean,
        val signIn: String,
        /** A header's or secret env's value for each, masked. */
        val fields: List<Field>,
    ) {
        val isKeyRotate: Boolean get() = reconnect && signIn == "none" && fields.isNotEmpty()
        val isCommand: Boolean get() = command != null
        val commandLine: String?
            get() {
                if (command.isNullOrEmpty()) return null
                return (listOf(command) + args).joinToString(" ") { part ->
                    if (part.isEmpty() || part.any { it.isWhitespace() || it == '"' || it == '\'' || it == '\\' }) swiftQuoted(part) else part
                }
            }
        val isPackageRunner: Boolean
            get() {
                val command = command ?: return false
                val base = (command.split('/', '\\').lastOrNull { it.isNotEmpty() } ?: command).lowercase()
                return base in setOf("npx", "uvx", "pnpx", "bunx")
            }
    }

    data class SiteLogin(
        val mode: String,
        val origin: String,
        val host: String,
        val title: String?,
        val browser: String?,
        val tab: String?,
        val fields: List<SiteLoginField>,
    ) {
        val isChromeTakeover: Boolean get() = mode == "chrome_takeover"
        val isAppFill: Boolean get() = mode == "app_fill"
        val isVerifyOnly: Boolean get() = fields.isNotEmpty() && fields.all { it.kind == "one_time_code" }
    }

    data class Field(val id: String, val label: String)

    data class SiteLoginField(val id: String, val label: String, val kind: String, val secret: Boolean)

    /** The answer that approves: the ops with each "<value:ID>" filled with the owner's value for that field. */
    fun approve(values: Map<String, String>): JSON = JSON.obj("decision" to "approve", "ops" to herFilled(ops, values))

    /** The answer that fills a `site_login` card once without auto-submitting or saving credentials. */
    fun fill(values: Map<String, String>): JSON = JSON.obj("decision" to "fill", "fields" to JSON.Obj(values.mapValues { JSON.Str(it.value) }))

    companion object {
        val takeoverStart: JSON = JSON.obj("decision" to "takeover_start")
        val takeoverDone: JSON = JSON.obj("decision" to "takeover_done")
        val decline: JSON = JSON.obj("decision" to "decline")

        fun of(c: JSON): HerCard? {
            val id = c["id"].string ?: return null
            val kind = c["kind"].string ?: return null
            if (c["expires_at"].string == null || c["ops"].array == null || c["body"].obj == null) return null
            val b = c["body"]
            var connect: Connect? = null
            var siteLogin: SiteLogin? = null
            val name = b["name"].string
            val fields = b["fields"].array
            val origin = b["origin"].string
            val host = b["host"].string
            if (kind == "connect" && name != null && fields != null) {
                val h = host ?: ""
                val cmd = b["command"].string?.takeIf { it.isNotEmpty() }
                if (h.isNotEmpty() || cmd != null) {
                    connect = Connect(
                        name, b["url"].string ?: "", h, cmd, (b["args"].array ?: emptyList()).mapNotNull { it.string },
                        (b["env"].obj ?: emptyMap()).mapNotNull { (k, v) -> v.string?.let { k to it } }.toMap(),
                        b["reconnect"].bool ?: false, b["sign_in"].string ?: "none",
                        fields.mapNotNull { f -> f["id"].string?.let { Field(it, f["label"].string ?: it) } },
                    )
                }
            } else if (kind == "site_login" && origin != null && host != null) {
                val mode = b["mode"].string ?: "fill"
                if (mode == "chrome_takeover") {
                    val tab = b["tab"].string
                    if (!tab.isNullOrEmpty()) siteLogin = SiteLogin(mode, origin, host, b["title"].string, b["browser"].string, tab, emptyList())
                } else if (!fields.isNullOrEmpty()) {
                    val parsed = fields.mapNotNull { f ->
                        val fid = f["id"].string ?: return@mapNotNull null
                        SiteLoginField(fid, f["label"].string ?: fid, f["kind"].string ?: "password", f["secret"].bool ?: true)
                    }
                    if (parsed.isNotEmpty()) siteLogin = SiteLogin(mode, origin, host, b["title"].string, b["browser"].string, b["tab"].string, parsed)
                }
            }
            return HerCard(id, kind, c["asked_by"].string ?: "owner", c["expires_at"].string?.let(::rfc3339), c["ops"], connect, siteLogin)
        }
    }
}

/** A string as Swift's String(reflecting:) writes it: quoted, with its escapes. */
internal fun swiftQuoted(s: String): String = buildString {
    append('"')
    for (c in s) {
        when (c) {
            '"' -> append("\\\"")
            '\\' -> append("\\\\")
            '\n' -> append("\\n")
            '\r' -> append("\\r")
            '\t' -> append("\\t")
            '\u0000' -> append("\\0")
            else -> if (c < ' ' || c == '\u007f') append("\\u{${Integer.toHexString(c.code)}}") else append(c)
        }
    }
    append('"')
}

/** ops with each "<value:ID>" string filled with the owner's value for that field; the rest as it is. */
fun herFilled(ops: JSON, values: Map<String, String>): JSON = when (ops) {
    is JSON.Str -> {
        val s = ops.value
        val v = if (s.startsWith("<value:") && s.endsWith(">") && s.length >= 8) values[s.substring(7, s.length - 1)] else null
        if (v != null) JSON.Str(v) else ops
    }
    is JSON.Arr -> JSON.Arr(ops.value.map { herFilled(it, values) })
    is JSON.Obj -> JSON.Obj(ops.value.mapValues { herFilled(it.value, values) })
    else -> ops
}

private val ended = setOf("done", "declined", "failed", "expired", "replaced")

/** How a card stands now, from herCardNow. */
data class HerCardNow(val status: HerCardStatus, val live: Boolean)

/**
 * How a card stands now: as her last said it on this conversation (live), else as its history ended it, else as her
 * answered this device; open until then. One not ended by its expiry is expired.
 */
fun herCardNow(card: HerCard, v: HerSession, answered: HerCardStatus?, now: Instant): HerCardNow {
    val change = v.cards[card.id]
    var s = if (change != null) {
        HerCardNow(change, true)
    } else {
        val resolved = v.entries.firstNotNullOfOrNull { e -> if (e is HerEntry.CardResolved && e.id == card.id) HerCardStatus(e.outcome, e.note) else null }
        HerCardNow(resolved ?: answered ?: HerCardStatus("open"), false)
    }
    val at = card.expiresAt
    if (s.status.state !in ended && at != null && at <= now) s = s.copy(status = HerCardStatus("expired"))
    return s
}

/**
 * What a card shows on this device: its form (with her's refusal after a retry, waiting while it connects), the wait
 * while the owner signs in here, or one line once it ended. `here`: this device answered it; one another device
 * answered shows it was handled there.
 */
sealed class HerCardShown {
    data class Form(val note: String?, val busy: Boolean) : HerCardShown()
    data object SignIn : HerCardShown()

    /** "done", "declined", "failed", "expired", "replaced" or "elsewhere"; tools: how many the connector has. */
    data class Ended(val outcome: String, val tools: Int?, val note: String?) : HerCardShown()
}

fun herCardShown(s: HerCardNow, here: Boolean): HerCardShown {
    val elsewhere = HerCardShown.Ended("elsewhere", null, null)
    return when (s.status.state) {
        "open" -> HerCardShown.Form(null, false)
        "retry" -> HerCardShown.Form(s.status.note, false)
        "working" -> if (here) HerCardShown.Form(null, true) else elsewhere
        "sign_in" -> if (here) HerCardShown.SignIn else elsewhere
        "done" -> HerCardShown.Ended("done", herToolCount(s.status.note), s.status.note)
        // Ended while this device looked on, by another's answer.
        "declined" -> if (s.live && !here) elsewhere else HerCardShown.Ended("declined", null, s.status.note)
        // A failure may come from server invalidation (e.g. bound page navigated or browser disconnected) without another device answering.
        "failed" -> HerCardShown.Ended("failed", null, s.status.note)
        "replaced" -> HerCardShown.Ended("replaced", null, null)
        else -> HerCardShown.Ended("expired", null, null)
    }
}

private val reToolCount = Regex("(\\d+) tools?\\b")

/** The tools her listed once a connector connected, from its note ("Notion connected: 14 tools (…)"). */
fun herToolCount(note: String?): Int? = note?.let { reToolCount.find(it)?.groupValues?.get(1)?.toIntOrNull() }

/** A card's name for the connector: its first letter capital ("notion": Notion). */
fun herConnectorName(name: String): String {
    if (name.isEmpty()) return name
    val end = name.offsetByCodePoints(0, 1)
    return name.substring(0, end).uppercase() + name.substring(end)
}

/** An RFC 3339 moment, with or without fractions of a second (ISO8601DateFormatter's internet date-time). */
internal fun rfc3339(s: String): Instant? = runCatching { OffsetDateTime.parse(s).toInstant() }.getOrNull()
