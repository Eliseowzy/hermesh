package io.hermesh.her

import java.text.BreakIterator

// Long words in the composer and in a bubble (the Mac's attachments.ts): words pasted too long for the composer go
// as a file of them, which can be put back as words while it is short enough; a bubble shows only the beginning of
// very long words, since a hundred thousand characters in one bubble draw nothing and a million hold the page.

/** Words pasted longer than this go as a file, not into the composer. */
const val herPasteFileOver = 5000

/** A file of pasted words no longer than this can be put back into the composer as words. */
const val herPasteTextMax = 20000

/** What a file of pasted words is called. */
const val herPastedName = "pasted-text.txt"

/** A bubble shows this much of its words, and the rest on a sheet. */
const val herBubbleMax = 3000

/** s as user-perceived characters (Swift's Array(String)). */
internal fun graphemes(s: String): List<String> {
    val it = BreakIterator.getCharacterInstance()
    it.setText(s)
    val out = ArrayList<String>()
    var start = it.first()
    var end = it.next()
    while (end != BreakIterator.DONE) {
        out += s.substring(start, end)
        start = end
        end = it.next()
    }
    return out
}

/**
 * What a paste too long for the composer leaves: the composer's words without it, and the words pasted. Null unless
 * `now` is `was` with more than `herPasteFileOver` characters put in at one place (over a selection too).
 */
fun herLongPaste(was: String, now: String): Pair<String, String>? {
    // In bytes first, which costs nothing: typing never gets past this.
    if (now.toByteArray().size - was.toByteArray().size <= herPasteFileOver) return null
    val old = graphemes(was)
    val new = graphemes(now)
    var head = 0
    while (head < old.size && head < new.size && old[head] == new[head]) head++
    var tail = 0
    while (tail < old.size - head && tail < new.size - head && old[old.size - 1 - tail] == new[new.size - 1 - tail]) tail++
    val pasted = new.subList(head, new.size - tail)
    if (pasted.size <= herPasteFileOver) return null
    return (new.subList(0, head) + new.subList(new.size - tail, new.size)).joinToString("") to pasted.joinToString("")
}

/** The composer's words with a file of pasted words put back after them. */
fun herWithPasted(text: String, pasted: String): String =
    if (text.isEmpty() || text.endsWith("\n")) text + pasted else text + "\n" + pasted

/** The beginning of words too long for a bubble; null for words it shows whole. */
fun herBubbleStart(text: String): String? {
    // A character is at least one UTF-16 unit: words this short are shown whole.
    if (text.length <= herBubbleMax) return null
    val bi = BreakIterator.getCharacterInstance()
    bi.setText(text)
    var end = bi.first()
    repeat(herBubbleMax) {
        end = bi.next()
        if (end == BreakIterator.DONE) return null
    }
    return if (end < text.length) text.substring(0, end) else null
}
