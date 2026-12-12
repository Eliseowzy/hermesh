package io.hermesh.sessions

// Footnotes in a reply, read as the Mac app reads them (remark-gfm): `[^label]` refers to a note written as
// `[^label]: …` on a line of its own, with the lines indented under it. The notes come out of the source before it is
// parsed: each reference becomes its number in superscript, numbered in the order the notes are first referred to,
// and the notes, in that order, show after the reply. A note nothing refers to is left out, a reference to no note
// stays as written, and code keeps what was written. A port of HermeshSessions/Footnotes.swift.

data class LiftedFootnotes(val text: String, val notes: List<String>)

private val reNoteLine = Regex("^ {0,3}\\[\\^([^\\]\\s]+)\\]:[ \\t]?(.*)$")
private val reNoteRef = Regex("\\[\\^([^\\]\\s]+)\\]")

/** The text with its notes taken out and its references numbered, and the notes' text in that order. */
fun liftFootnotes(text: String): LiftedFootnotes {
    if (!text.contains("[^")) return LiftedFootnotes(text, emptyList())
    val lines = text.split("\n").toMutableList()
    val inCode = codeLines(lines).toMutableList()

    // The notes, by label: the first written for a label counts. Their lines leave the text.
    val defined = HashMap<String, String>()
    var i = 0
    while (i < lines.size) {
        val m = if (inCode[i]) null else reNoteLine.find(lines[i])
        if (m == null) {
            i += 1
            continue
        }
        val body = mutableListOf(m.groupValues[2])
        var end = i + 1
        // The lines indented under it, and blank lines between them.
        while (end < lines.size) {
            val rest = indented(lines[end])
            if (rest != null) {
                body += rest
            } else if (lines[end].isBlank() && end + 1 < lines.size && indented(lines[end + 1]) != null) {
                body += ""
            } else {
                break
            }
            end += 1
        }
        val label = m.groupValues[1].lowercase()
        if (defined[label] == null) defined[label] = body.joinToString("\n")
        lines.subList(i, end).clear()
        inCode.subList(i, end).clear()
    }
    if (defined.isEmpty()) return LiftedFootnotes(text, emptyList())

    val order = mutableListOf<String>()
    val out = lines.indices.map { n ->
        if (inCode[n]) {
            lines[n]
        } else {
            outsideCodeSpans(lines[n]) { part ->
                reNoteRef.replace(part) { m ->
                    val label = m.groupValues[1].lowercase()
                    if (defined[label] == null) return@replace m.value
                    if (label !in order) order += label
                    superscript(order.indexOf(label) + 1)
                }
            }
        }
    }
    return LiftedFootnotes(out.joinToString("\n"), order.map { defined.getValue(it) })
}

/** A number in superscript digits, as a reference to its note shows. */
private fun superscript(n: Int): String {
    val digits = "⁰¹²³⁴⁵⁶⁷⁸⁹"
    return n.toString().map { digits[it - '0'] }.joinToString("")
}

/** A line indented under a note (four spaces or a tab), without its indent; null for one that is not. */
private fun indented(line: String): String? = when {
    line.startsWith("    ") -> line.substring(4)
    line.startsWith("\t") -> line.substring(1)
    else -> null
}

/** Which lines are in a fenced block, its fences with them. */
private fun codeLines(lines: List<String>): List<Boolean> {
    var fenceMark: Char? = null
    var fenceCount = 0
    return lines.map { line ->
        val body = line.trimStart(' ')
        val mark = body.firstOrNull()
        if (line.length - body.length > 3 || (mark != '`' && mark != '~')) return@map fenceMark != null
        val run = body.takeWhile { it == mark }.length
        if (fenceMark != null) {
            if (mark == fenceMark && run >= fenceCount && body.substring(run).isBlank()) fenceMark = null
            return@map true
        }
        if (run >= 3) {
            fenceMark = mark
            fenceCount = run
            return@map true
        }
        false
    }
}

/** The line with `change` made to what is outside its code spans (a run of backticks up to the next as long). */
private fun outsideCodeSpans(line: String, change: (String) -> String): String {
    val out = StringBuilder()
    var rest = 0
    while (true) {
        val open = line.indexOf('`', rest)
        if (open < 0) break
        var runEnd = open
        while (runEnd < line.length && line[runEnd] == '`') runEnd++
        val ticks = line.substring(open, runEnd)
        // The closing run: as many backticks, not part of a longer run.
        var close = runEnd
        var found = -1
        while (true) {
            val r = line.indexOf(ticks, close)
            if (r < 0) break
            val upper = r + ticks.length
            val longer = (upper < line.length && line[upper] == '`') || (r > runEnd && line[r - 1] == '`')
            if (!longer) {
                found = upper
                break
            }
            close = upper
            while (close < line.length && line[close] == '`') close++
        }
        if (found < 0) break
        out.append(change(line.substring(rest, open))).append(line, open, found)
        rest = found
    }
    return out.append(change(line.substring(rest))).toString()
}
