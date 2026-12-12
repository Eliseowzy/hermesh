package io.hermesh.her

import java.time.Instant
import java.time.ZoneId
import java.time.temporal.ChronoUnit

// The files Her sent, in a list of their own (docs/her-deliverables.md §3.1, §4.3): what the phone reads of
// deliveries/list. her answers the pages; here they are joined, grouped by when each was last sent, marked new, and
// turned into what to read and the quote a reply carries. her-client's deliveries.ts does the same, and both run the
// cases in packages/her-client/testdata/deliveries.json.

/** Where a file came from: a routine's report or a coding session's news Her passed on. */
data class HerDeliverySource(
    val kind: Kind,
    val id: String,
    val name: String,
    /** The routine's run it came from, when known. */
    val run: String?,
) {
    enum class Kind(val raw: String) { ROUTINE("routine"), SESSION("session") }

    companion object {
        fun of(j: JSON): HerDeliverySource? {
            val kind = Kind.entries.firstOrNull { it.raw == j["kind"].string } ?: return null
            val id = j["id"].string ?: return null
            return HerDeliverySource(kind, id, j["name"].string ?: "", j["run"].string)
        }
    }
}

/**
 * Which source's files the list shows (deliveries/list's `source`): what the owner asked for in the conversation, a
 * routine's by its id, or coding sessions' by their name.
 */
sealed class HerSourceFilter {
    data object Conversation : HerSourceFilter()
    data class Routine(val id: String) : HerSourceFilter()
    data class Session(val name: String) : HerSourceFilter()

    /** As deliveries/list takes it. */
    val json: JSON
        get() = when (this) {
            Conversation -> JSON.obj("kind" to "conversation")
            is Routine -> JSON.obj("kind" to "routine", "id" to id)
            is Session -> JSON.obj("kind" to "session", "name" to name)
        }

    companion object {
        fun of(j: JSON): HerSourceFilter? = when (j["kind"].string) {
            "conversation" -> Conversation
            "routine" -> j["id"].string?.let(::Routine)
            "session" -> j["name"].string?.let(::Session)
            else -> null
        }
    }
}

/** A source of Her's files, as deliveries/sources lists it: those whose latest send came from it. */
data class HerDeliverySourceCount(
    val filter: HerSourceFilter,
    /** A routine's name now, or a session's; null for the conversation. */
    val name: String?,
    val files: Int,
    val media: Int,
    val latest: Int,
    /** A deleted routine: the files it sent stay. */
    val gone: Boolean,
) {
    val id: HerSourceFilter get() = filter

    /** How many of its files a tab shows: all (null), only media, or only documents. */
    fun count(media: Boolean?): Int = when (media) {
        null -> files
        true -> this.media
        false -> files - this.media
    }

    companion object {
        fun of(j: JSON): HerDeliverySourceCount? {
            val filter = HerSourceFilter.of(j["filter"]) ?: return null
            return HerDeliverySourceCount(filter, j["name"].string, j["files"].int ?: 0, j["media"].int ?: 0, j["latest"].int ?: 0, j["gone"].bool ?: false)
        }
    }
}

/** deliveries/sources: where Her's files came from, the latest first, and how many routines sent none. */
data class HerDeliverySources(val sources: List<HerDeliverySourceCount>, val silent: Int) {
    /** The sources as the filter lists them. */
    data class Groups(val conversation: HerDeliverySourceCount?, val routines: List<HerDeliverySourceCount>, val sessions: List<HerDeliverySourceCount>)

    /** The source a filter names, when it is listed. */
    fun source(filter: HerSourceFilter): HerDeliverySourceCount? = sources.firstOrNull { it.filter == filter }

    /** As the filter lists them: each kind apart, the latest first; a search keeps those with it in their name. */
    fun groups(query: String): Groups {
        val q = io.hermesh.kit.trimSpaces(query).lowercase()
        val kept = sources.filter { q.isEmpty() || (it.name ?: "").lowercase().contains(q) }
        return Groups(
            kept.firstOrNull { it.filter == HerSourceFilter.Conversation },
            kept.filter { it.filter is HerSourceFilter.Routine },
            kept.filter { it.filter is HerSourceFilter.Session },
        )
    }

    companion object {
        fun of(j: JSON): HerDeliverySources? {
            val sources = j["sources"].array ?: return null
            return HerDeliverySources(sources.mapNotNull(HerDeliverySourceCount::of), j["silent"].int ?: 0)
        }
    }
}

/** One send of a file. */
data class HerDelivery(
    val seq: Int,
    val sessionID: String,
    /** The send_to_user call that sent it: its message in the conversation. */
    val callID: String,
    val size: Long,
    val width: Int?,
    val height: Int?,
    val sha256: String?,
    /** The copy her kept of it as it was sent; null when none was kept. */
    val snapshot: String?,
    /** Her's words with it. */
    val text: String?,
    val sentAt: Instant,
    val source: HerDeliverySource?,
) {
    val id: Int get() = seq

    companion object {
        fun of(j: JSON): HerDelivery? {
            val seq = j["seq"].int ?: return null
            val call = j["call_id"].string ?: return null
            return HerDelivery(
                seq, j["session_id"].string ?: "", call, j["size"].long ?: 0, j["width"].int, j["height"].int, j["sha256"].text,
                j["snapshot"].text, j["text"].text, j["sent_at"].string?.let(::herDate) ?: distantPast, HerDeliverySource.of(j["source"]),
            )
        }
    }
}

/** Foundation's Date.distantPast: year 1, January 1st, UTC. */
val distantPast: Instant = Instant.parse("0001-01-01T00:00:00Z")

/** A file Her sent: her sends from one path, newest first, each a different content. */
data class HerDeliveredFile(
    val path: String,
    val name: String,
    val kind: Kind,
    val versions: List<HerDelivery>,
) {
    enum class Kind(val raw: String) {
        DOC("doc"), SHEET("sheet"), SLIDE("slide"), IMAGE("image"), VIDEO("video"), AUDIO("audio"), CODE("code"), OTHER("other");

        /** Pictures, video and audio: what the list shows apart from documents (deliveries/list's `media`). */
        val isMedia: Boolean get() = this == IMAGE || this == VIDEO || this == AUDIO
    }

    val id: String get() = path
    val latest: HerDelivery? get() = versions.firstOrNull()

    /** Sent since the owner last looked at the list. */
    fun isNew(seen: Int): Boolean = (latest?.seq ?: 0) > seen

    /** It came from that source: its latest send did (for the page kept offline). */
    fun from(filter: HerSourceFilter): Boolean {
        val s = latest?.source
        return when (filter) {
            HerSourceFilter.Conversation -> s == null
            is HerSourceFilter.Routine -> s?.kind == HerDeliverySource.Kind.ROUTINE && s.id == filter.id
            is HerSourceFilter.Session -> s?.kind == HerDeliverySource.Kind.SESSION && s.name == filter.name
        }
    }

    /** What to read of a version: its copy, as it was sent, when there is one; else where the file is. */
    fun file(v: HerDelivery): HerFile = HerFile(path, name, v.size, kind == Kind.IMAGE, v.snapshot)

    /** The quote a reply to a version carries: its message, quoted in part as the file's name and Her's words. */
    fun quote(v: HerDelivery): HerReply = HerReply(v.callID, false, v.text?.let { "$name\n$it" } ?: name, true)

    companion object {
        fun of(j: JSON): HerDeliveredFile? {
            val path = j["path"].string ?: return null
            val versions = j["versions"].array?.mapNotNull(HerDelivery::of)
            if (versions.isNullOrEmpty()) return null
            return HerDeliveredFile(path, j["name"].string ?: baseName(path), Kind.entries.firstOrNull { it.raw == j["kind"].string } ?: Kind.OTHER, versions)
        }
    }
}

/** A page of deliveries/list, or pages joined. */
data class HerDeliveries(
    /** Newest first, by their latest send. */
    val files: List<HerDeliveredFile> = emptyList(),
    /** The last send the owner saw: a later one is new. */
    val seen: Int = 0,
    /** The `before` of the next page, when there is one. */
    val next: Int? = null,
) {
    /**
     * Only media (true) or only documents (false), or all (null): what a tab shows, whatever her answered (one older
     * than the `media` filter answers all of them).
     */
    fun only(media: Boolean?): HerDeliveries = if (media == null) this else copy(files = files.filter { it.kind.isMedia == media })

    /** The next page after this, in order: a file on both (sent again between them) stays where it was first. */
    fun joined(page: HerDeliveries): HerDeliveries {
        val have = files.map { it.path }.toSet()
        return HerDeliveries(files + page.files.filter { it.path !in have }, maxOf(seen, page.seen), page.next)
    }

    companion object {
        fun of(j: JSON): HerDeliveries? {
            val files = j["files"].array ?: return null
            return HerDeliveries(files.mapNotNull(HerDeliveredFile::of), j["seen"].int ?: 0, j["next"].int)
        }
    }
}

/** When a file was last sent, as the list groups it. */
enum class HerDeliveryDay(val raw: String) { TODAY("today"), YESTERDAY("yesterday"), WEEK("week"), EARLIER("earlier") }

/** A group of the list: the day its files were last sent. */
data class HerDeliveryGroup(val day: HerDeliveryDay, val files: List<HerDeliveredFile>) {
    val id: String get() = day.raw
}

/** The day of `sent` from the day of `now`, in `zone`. */
fun herDeliveryDay(sent: Instant, now: Instant, zone: ZoneId): HerDeliveryDay {
    val ago = ChronoUnit.DAYS.between(sent.atZone(zone).toLocalDate(), now.atZone(zone).toLocalDate())
    return when {
        ago <= 0 -> HerDeliveryDay.TODAY
        ago == 1L -> HerDeliveryDay.YESTERDAY
        ago < 7 -> HerDeliveryDay.WEEK
        else -> HerDeliveryDay.EARLIER
    }
}

/** The files by the day each was last sent, each group where its first file is (the files come newest first). */
fun herDeliveryGroups(files: List<HerDeliveredFile>, now: Instant, zone: ZoneId): List<HerDeliveryGroup> {
    val groups = LinkedHashMap<HerDeliveryDay, MutableList<HerDeliveredFile>>()
    for (f in files) groups.getOrPut(herDeliveryDay(f.latest?.sentAt ?: distantPast, now, zone)) { ArrayList() } += f
    return groups.map { (day, fs) -> HerDeliveryGroup(day, fs) }
}

/** An RFC 3339 moment, with or without fractions of a second. */
internal fun herDate(text: String): Instant? = rfc3339(text)
