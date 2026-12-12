package io.hermesh.sessions

import io.hermesh.kit.trimSpaces

// Math in a reply, read as the Mac app reads it (its session/markdown/tex.ts and remark-math): \( … \) within a line,
// \[ … \] within a paragraph, and $$ … $$ within a line or as a block between two lines of $$, all outside code.
// Markdown would take the backslashes and read _ and * inside as emphasis, so the spans are lifted out of the source
// before it is parsed and put back after. A port of HermeshSessions/Math.swift: Swift walks Characters, so this walks
// code points with "\r\n" as one, which is the same for every delimiter it looks for.

data class MathSpan(
    val tex: String,
    /** Set apart from the text (\[ … \], a $$ block), not in its line. */
    val display: Boolean,
    /** As it was written, delimiters and all: what shows where math cannot (in code). */
    val raw: String,
)

/** TeX longer than this stays text, as on the Mac. */
const val MAX_MATH_LENGTH = 5000

/** Around a lifted span's number: private-use characters, which Markdown passes through as text. */
private const val MARK_OPEN = ''
private const val MARK_CLOSE = ''

/** A piece of text that had math lifted out of it. */
sealed class MathPiece {
    data class Text(val text: String) : MathPiece()

    /** A span, by its place in what liftMath returned. */
    data class Math(val index: Int) : MathPiece()
}

data class LiftedMath(val text: String, val spans: List<MathSpan>)

private fun units(text: String): List<String> {
    val out = ArrayList<String>(text.length)
    var i = 0
    while (i < text.length) {
        val n = if (text[i] == '\r' && i + 1 < text.length && text[i + 1] == '\n') 2 else Character.charCount(text.codePointAt(i))
        out += text.substring(i, i + n)
        i += n
    }
    return out
}

private fun isNewlineUnit(u: String) = u == "\r\n" || (u.length == 1 && u[0] in "\n\r\u000B\u000C\u0085  ")

/** The text with each math span replaced by a mark, and the spans the marks stand for. */
fun liftMath(text: String): LiftedMath {
    if (!(text.contains("\\(") || text.contains("\\[") || text.contains("$$"))) return LiftedMath(text, emptyList())
    val c = units(text)
    val out = StringBuilder()
    val spans = mutableListOf<MathSpan>()
    var fenceMark: String? = null
    var fenceCount = 0
    var lineStart = true
    var i = 0

    fun str(from: Int, to: Int) = c.subList(from, to).joinToString("")
    fun lineEnd(from: Int): Int {
        var k = from
        while (k < c.size && !isNewlineUnit(c[k])) k++
        return k
    }
    fun blank(from: Int, to: Int) = (from until to).all { c[it] == " " || c[it] == "\t" }
    fun lift(tex: String, display: Boolean, raw: String) {
        spans += MathSpan(tex, display, raw)
        out.append(MARK_OPEN).append(spans.size - 1).append(MARK_CLOSE)
    }

    /** Where the `\)` or `\]` that closes a span opened before `from` starts. */
    fun closer(from: Int, close: String, lines: Boolean): Int? {
        var j = from
        while (j + 1 < c.size && j - from <= MAX_MATH_LENGTH) {
            if (isNewlineUnit(c[j])) {
                // \( … \) stays in its line; \[ … \] stays in its paragraph.
                if (!lines || blank(j + 1, lineEnd(j + 1))) return null
            } else if (c[j] == "\\") {
                if (c[j + 1] == close) return j
                j += 1
            }
            j += 1
        }
        return null
    }

    while (i < c.size) {
        if (lineStart) {
            lineStart = false
            val end = lineEnd(i)
            var j = i
            while (j < end && j - i < 3 && c[j] == " ") j++
            var run = j
            while (run < end && c[run] == c[j]) run++
            val isFence = j < end && (c[j] == "`" || c[j] == "~") && run - j >= 3
            if (fenceMark != null) {
                if (isFence && c[j] == fenceMark && run - j >= fenceCount && blank(run, end)) fenceMark = null
                out.append(str(i, end))
                i = end
                continue
            }
            if (isFence) {
                fenceMark = c[j]
                fenceCount = run - j
                out.append(str(i, end))
                i = end
                continue
            }
            // A block: a line of $$, the math, a line of $$.
            if (run - j == 2 && c[j] == "$" && blank(run, end)) {
                var from = end + 1
                while (from <= c.size) {
                    val to = if (from < c.size) lineEnd(from) else c.size
                    val line = trimSpaces(str(minOf(from, c.size), to))
                    if (line == "$$") {
                        val tex = str(minOf(end + 1, from), maxOf(end + 1, from - 1)).trim()
                        if (tex.isNotEmpty() && units(tex).size <= MAX_MATH_LENGTH) {
                            out.append(str(i, j))
                            lift(tex, true, str(j, to))
                            i = to
                        }
                        break
                    }
                    from = to + 1
                }
                if (i >= end) continue
            }
        }
        val ch = c[i]
        if (isNewlineUnit(ch)) {
            out.append(ch)
            i += 1
            lineStart = true
            continue
        }
        if (ch == "`") {
            // A code span: up to the next run of as many backticks, in this paragraph.
            var n = i
            while (n < c.size && c[n] == "`") n++
            var j = n
            var close: Int? = null
            while (j < c.size) {
                if (isNewlineUnit(c[j]) && blank(j + 1, lineEnd(j + 1))) break
                if (c[j] == "`") {
                    var k = j
                    while (k < c.size && c[k] == "`") k++
                    if (k - j == n - i) {
                        close = k
                        break
                    }
                    j = k
                } else {
                    j += 1
                }
            }
            val to = close ?: n
            out.append(str(i, to))
            i = to
            continue
        }
        if (ch == "\\" && i + 1 < c.size && !isNewlineUnit(c[i + 1])) {
            val next = c[i + 1]
            if (next == "(" || next == "[") {
                val at = closer(i + 2, if (next == "(") ")" else "]", next == "[")
                if (at != null) {
                    val tex = str(i + 2, at).trim()
                    if (tex.isNotEmpty()) {
                        lift(tex, next == "[", str(i, at + 2))
                        i = at + 2
                        continue
                    }
                }
            }
            // An escape, the backslash's own included: kept as written.
            out.append(ch).append(next)
            i += 2
            continue
        }
        if (ch == "$" && i + 1 < c.size && c[i + 1] == "$") {
            var j = i + 2
            var close: Int? = null
            while (j + 1 < c.size && !isNewlineUnit(c[j]) && j - i <= MAX_MATH_LENGTH) {
                if (c[j] == "$" && c[j + 1] == "$") {
                    close = j
                    break
                }
                j += 1
            }
            if (close != null) {
                val tex = trimSpaces(str(i + 2, close))
                if (tex.isNotEmpty()) {
                    lift(tex, false, str(i, close + 2))
                    i = close + 2
                    continue
                }
            }
            out.append("$$")
            i += 2
            continue
        }
        out.append(ch)
        i += 1
    }
    return LiftedMath(out.toString(), spans)
}

/** Text that had math lifted out, cut at the marks. */
fun mathPieces(text: String): List<MathPiece> {
    val pieces = mutableListOf<MathPiece>()
    var rest = 0
    while (true) {
        val open = text.indexOf(MARK_OPEN, rest)
        if (open < 0) break
        val close = text.indexOf(MARK_CLOSE, open)
        if (close < 0) break
        if (open > rest) pieces += MathPiece.Text(text.substring(rest, open))
        text.substring(open + 1, close).toIntOrNull()?.let { pieces += MathPiece.Math(it) }
        rest = close + 1
    }
    if (rest < text.length) pieces += MathPiece.Text(text.substring(rest))
    return pieces
}

/** The text as it was written, each mark replaced by its span's source. */
fun loweringMath(text: String, spans: List<MathSpan>): String {
    if (MARK_OPEN !in text) return text
    return mathPieces(text).joinToString("") { p ->
        when (p) {
            is MathPiece.Text -> p.text
            is MathPiece.Math -> spans.getOrNull(p.index)?.raw ?: ""
        }
    }
}
