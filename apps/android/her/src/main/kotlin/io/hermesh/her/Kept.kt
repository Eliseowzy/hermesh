package io.hermesh.her

import hermesh.local.v1.Local

// What this phone keeps of an environment's Her (docs/her-server.md §5.5, §7): Her and the end of her conversation as
// the phone last followed it (GetHerConversation), shown until her answers and, read-only, while the machine is
// offline; and the messages written meanwhile, kept here until the machine is back (HerSend, ListHerWaiting), shown
// after what was said.

/** Her and her conversation as this device keeps them. */
data class HerKept(
    val bot: HerBot,
    val session: HerSession?,
    /** The first page of the files Her sent, as deliveries/list last answered it here (docs/her-deliverables.md §4.4). */
    val deliveries: HerDeliveries? = null,
)

/** What hermeshd keeps, or null for nothing. */
fun herKept(r: Local.GetHerConversationResponse): HerKept? {
    val bot = JSON.parseOrNull(r.bot.toByteArray())?.let(HerBot::of) ?: return null
    return HerKept(
        bot,
        JSON.parseOrNull(r.snapshot.toByteArray())?.let(HerSession::snapshot),
        JSON.parseOrNull(r.deliveries.toByteArray())?.let(HerDeliveries::of),
    )
}

/** A message this app sent that HerSend has not answered for yet, or refused (docs/her-sending.md §5.2). */
data class HerOutgoing(
    /** Its id, the outbox's and her's. */
    val id: String,
    val text: String,
    val images: List<HerImage> = emptyList(),
    /** Its files' names. */
    val files: List<String> = emptyList(),
    /** When it was sent (ms). */
    val ts: Double,
    /** Why it was not sent: null while it is being sent. */
    val refused: String? = null,
    /** HerSend answered that her took it: it shows as sent until the conversation does. */
    val delivered: Boolean = false,
    /** What it replies to or marks, in order. */
    val replies: List<HerReply> = emptyList(),
) {
    /** The first of them. */
    val reply: HerReply? get() = replies.firstOrNull()

    /** With one reply, or none. */
    fun withReply(reply: HerReply?): HerOutgoing = copy(replies = listOfNotNull(reply))
}

/**
 * The messages still being sent once the conversation is `said` (docs/her-sending.md §5.2): one it shows goes, by its
 * id or her's own by its words (`herOutbox`), so that it is the conversation's from then on; and so does one her took
 * that it doesn't show and won't (`lost`: a command such as /context, which her takes without it joining the
 * conversation, or the conversation opened afresh without it).
 */
fun herStillSending(sending: List<HerOutgoing>, said: List<HerItem>, lost: (HerOutgoing) -> Boolean = { false }): List<HerOutgoing> {
    val unshown = herOutbox(sending = sending, waiting = emptyList(), botID = "", said = said).map { it.key }.toSet()
    return sending.filter { it.id in unshown && !(it.delivered && lost(it)) }
}

/**
 * What an assistant was sent that its conversation (`said`: its rows, its queue among them) doesn't show yet, as rows
 * after it: the messages kept in the outbox (`waiting`), oldest first, then those this app is sending, or couldn't
 * (`sending`). A message is shown once, in the conversation, the outbox or here, and keeps its id as its row's key from
 * one to the next. It is in the conversation when a message there has its id; one that her gave an id of her own (an
 * older her) when a message there has the same words, sent at or after it was written (less a minute, for the clocks).
 */
fun herOutbox(
    sending: List<HerOutgoing> = emptyList(),
    waiting: List<Local.HerWaiting>,
    botID: String,
    conversation: String = "",
    said: List<HerItem>,
): List<HerItem> {
    val ids = said.map { it.key }.toSet()
    val left = said.mapNotNull {
        val k = it.kind
        if (it.key.startsWith("hw_") || k !is HerItem.Kind.User) null else k.text.trim() to it.ts
    }.toMutableList()
    fun shown(id: String, text: String, ts: Double): Boolean {
        if (id in ids) return true
        val t = text.trim()
        val i = left.indexOfFirst { it.first == t && it.second >= ts - 60_000 }
        if (i < 0) return false
        left.removeAt(i)
        return true
    }
    val out = ArrayList<HerItem>()
    val kept = waiting.filter { it.botId == botID && it.conversation == conversation }.sortedBy(::millis)
    for (w in kept) {
        if (shown(w.id, w.text, millis(w))) continue
        out += HerItem(
            w.id, millis(w), HerItem.Kind.Waiting(w.id, w.text, w.localPathsList.map(::baseName), w.error),
            replies = if (w.quotesCount > 0) w.quotesList.map { it.toHer() } else if (w.hasReply()) listOf(w.reply.toHer()) else emptyList(),
        )
    }
    val inOutbox = kept.map { it.id }.toSet()
    for (m in sending.sortedBy { it.ts }) {
        if (m.id in inOutbox || shown(m.id, m.text, m.ts)) continue
        out += HerItem(m.id, m.ts, HerItem.Kind.Sending(m.id, m.text, m.images, m.files, m.refused), replies = m.replies)
    }
    return out
}

/** A reply as HerSend takes it and the outbox keeps it. */
fun Local.HerReply.toHer(): HerReply = HerReply(ref, own, text, partial, note, mark)

val HerReply.proto: Local.HerReply
    get() = Local.HerReply.newBuilder().setRef(ref).setOwn(own).setText(text).setPartial(partial).setNote(note).setMark(mark).build()

private fun millis(w: Local.HerWaiting): Double =
    if (w.hasCreatedAt()) w.createdAt.seconds * 1000.0 + w.createdAt.nanos / 1e6 else 0.0
