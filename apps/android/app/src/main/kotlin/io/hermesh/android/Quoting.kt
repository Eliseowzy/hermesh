package io.hermesh.android

import hermesh.session.v1.SessionOuterClass.MessageQuote
import io.hermesh.her.HerReply
import java.util.UUID

// Selecting a message's words where they are, and quoting them in the next message: replied to, or marked with what
// the owner wants to say about them (docs/message-select-reply.md). Shared by a coding session's page and Her's.

/**
 * A quote the next message carries: words of an earlier message, replied to (Reply) or marked (标记), with what the
 * owner wrote about them.
 */
data class QuoteDraft(
    val id: String = UUID.randomUUID().toString(),
    /** The quoted message: a Her row's key, or a session's turn item. */
    val ref: String,
    val own: Boolean,
    val text: String,
    /** Words selected from the message, not all of it. */
    val partial: Boolean,
    val note: String = "",
    val mark: Boolean = false,
    /** An answer taken back from the session's side chat (docs/side-chat.md §10). */
    val side: Boolean = false,
) {
    constructor(r: HerReply) : this(ref = r.ref, own = r.own, text = r.text, partial = r.partial, note = r.note, mark = r.mark)
    constructor(q: MessageQuote) : this(ref = q.itemId, own = q.own, text = q.text, partial = q.partial, note = q.note, mark = q.mark, side = q.side)

    val herReply: HerReply get() = HerReply(ref, own, text, partial, note, mark)

    val messageQuote: MessageQuote
        get() = MessageQuote.newBuilder().setItemId(ref).setOwn(own).setText(text).setPartial(partial).setNote(note).setMark(mark).setSide(side).build()
}

/** The most quotes one message carries (the core's quotesMax). */
const val QUOTES_MAX = 20

/** One reply with nothing written about it shows as a reply; anything more is a list of marks. */
fun quotesAreMarks(list: List<QuoteDraft>): Boolean = list.size > 1 || list.any { it.mark || it.note.isNotEmpty() }

/** A message of marks alone may go with no words of the owner's own; a lone reply may not. */
fun quotesSendAlone(list: List<QuoteDraft>): Boolean = list.any { it.mark }

/**
 * The next message's quotes with one more: the same words of the same message are kept once (a reply marked after
 * becomes a mark), at most QUOTES_MAX.
 */
fun adding(q: QuoteDraft, list: List<QuoteDraft>): List<QuoteDraft> {
    val key = { d: QuoteDraft -> d.text.split(Regex("\\s+")).filter { it.isNotEmpty() }.joinToString(" ") }
    val i = list.indexOfFirst { it.ref == q.ref && key(it) == key(q) }
    if (i >= 0) {
        if (!q.mark) return list
        return list.toMutableList().also { it[i] = it[i].copy(mark = true, note = q.note) }
    }
    if (list.size >= QUOTES_MAX) return list
    return list + q
}
