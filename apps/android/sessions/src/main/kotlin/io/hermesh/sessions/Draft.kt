package io.hermesh.sessions

import io.hermesh.kit.trimSpaces

// A reply the agent is still writing, cut into blocks that render the same alone (docs/reply-streaming.md): the
// finished ones are parsed once, and only the last one changes as the reply grows. A port of HermeshSessions/Draft.swift
// (itself of @hermesh/core's draft.ts). Indices are UTF-16 offsets where Swift's are characters.

private val fence = Regex("^ {0,3}(```|~~~)")
private val blockHtmlContainerTag = Regex("<!--[\\s\\S]*?-->|<(/?)([A-Za-z][A-Za-z0-9:-]*)\\b[^<>]*?(/?)>")
private val blockHtmlContainers = setOf("details", "table", "blockquote", "div", "ul", "ol", "dl", "section")

private fun updateBlockHtmlStack(line: String, stack: MutableList<String>) {
    if ('<' !in line) return
    for (m in blockHtmlContainerTag.findAll(line)) {
        val rawName = m.groups[2]?.value?.lowercase() ?: continue
        if (rawName !in blockHtmlContainers) continue
        if (m.groups[3]?.value == "/") continue
        if (m.groups[1]?.value == "/") {
            val idx = stack.lastIndexOf(rawName)
            if (idx >= 0) stack.removeAt(idx)
        } else {
            stack += rawName
        }
    }
}

private fun fenceOf(line: String) = fence.find(line)?.groupValues?.get(1)

/**
 * Splits Markdown into blocks that parse the same alone: at a blank line followed by an unindented line, outside code
 * fences and open HTML block containers (an indented line may go on a list item).
 */
fun splitBlocks(text: String): List<String> {
    val blocks = mutableListOf<String>()
    var cur = mutableListOf<String>()
    var open = ""
    val htmlStack = mutableListOf<String>()
    var blank = false
    for (line in text.split("\n")) {
        val f = fenceOf(line)
        if (open.isEmpty() && htmlStack.isEmpty() && blank && trimSpaces(line).isNotEmpty() && !(line.firstOrNull()?.isWhitespace() ?: false) &&
            cur.isNotEmpty()
        ) {
            blocks += cur.joinToString("\n")
            cur = mutableListOf()
        }
        if (f != null) open = if (open.isEmpty()) f else if (f == open) "" else open
        else if (open.isEmpty()) updateBlockHtmlStack(line, htmlStack)
        blank = open.isEmpty() && htmlStack.isEmpty() && trimSpaces(line).isEmpty()
        cur += line
    }
    blocks += cur.joinToString("\n")
    return blocks
}

private fun cells(row: String): List<String> {
    var r = trimSpaces(row)
    if (r.startsWith("|")) r = r.drop(1)
    if (r.endsWith("|")) r = r.dropLast(1)
    return r.split("|")
}

private val delimiterCell = Regex("\\s*:?-+:?\\s*")

/** The block without a table at its end whose delimiter row (|---|---|) has not come yet. */
fun withoutOpenTable(block: String): String {
    val lines = block.split("\n")
    var start = lines.size
    while (start > 0 && lines[start - 1].trimStart(' ', '\t').startsWith("|")) start--
    val rows = lines.subList(start, lines.size)
    if (rows.isEmpty()) return block
    val ready = rows.size >= 2 && cells(rows[1]).size == cells(rows[0]).size && cells(rows[1]).all { delimiterCell.matches(it) }
    return if (ready) block else lines.subList(0, start).joinToString("\n")
}

private val openLinkWithUrl = Regex("\\[([^\\[\\]]*)\\]\\([^)]*\\z")
private val openLinkText = Regex("\\[([^\\[\\]]*)\\z")
private val openHtmlTail = Regex("(?:<!--(?!-->)[^<]*|</?[A-Za-z][^>\\n]*)\\z")

/**
 * The last block of a draft with what is still open closed, so nothing shows as raw Markdown on its way: an unfinished
 * link as its text, then inline code, bold, italic and strikethrough. A code fence needs nothing (it runs to the end).
 */
fun closingOpenMarks(block: String): String {
    var open = ""
    for (line in block.split("\n")) {
        val f = fenceOf(line) ?: continue
        open = if (open.isEmpty()) f else if (f == open) "" else open
    }
    if (open.isNotEmpty()) return block
    var s = block
    // [text](https://exa… → text; [text… → text
    (openLinkWithUrl.find(s) ?: openLinkText.find(s))?.let { m -> s = s.replaceRange(m.range, m.groupValues[1]) }
    // Hide an unfinished trailing HTML tag or comment (`速度快<br`, `<!-- note`) outside inline code.
    openHtmlTail.find(s)?.let { m ->
        if (s.substring(0, m.range.first).count { it == '`' } % 2 == 0) s = s.removeRange(m.range)
    }
    var code = false
    var stars = 0
    var singles = 0
    var tildes = 0
    var i = 0
    var lineStart = true
    while (i < s.length) {
        val c = s[i]
        if (c == '\\') {
            i += 2
            lineStart = false
            continue
        }
        if (c == '`') code = !code
        if (!code) {
            if (c == '*') {
                var n = 0
                var j = i
                while (j < s.length && s[j] == '*') {
                    n++
                    j++
                }
                // "* " at the start of a line is a list item.
                val item = lineStart && n == 1 && j < s.length && s[j] == ' '
                if (!item) {
                    stars += n / 2
                    singles += n % 2
                }
                i = j
                lineStart = false
                continue
            }
            if (c == '~' && i + 1 < s.length && s[i + 1] == '~') {
                tildes++
                i += 2
                lineStart = false
                continue
            }
        }
        lineStart = c == '\n' || (lineStart && (c == ' ' || c == '\t'))
        i++
    }
    if (code) s += "`"
    if (singles % 2 == 1) s += "*"
    if (stars % 2 == 1) s += "**"
    if (tildes % 2 == 1) s += "~~"
    return s
}

private const val BREAK_PUNCT = "，。、；：！？）》」』】,.!?;:)"

private fun isWide(v: Int) = v in 0x2E80..0x9FFF || v in 0xAC00..0xD7AF || v in 0xF900..0xFAFF || v in 0xFE30..0xFE6F || v in 0xFF01..0xFF60 || v >= 0x20000

private fun isAsciiWord(c: Char) = c.code < 128 && (c.isLetterOrDigit() || c == '_')

private val markupOnly = Regex("([*`~|#>-]+|\\|[^|\\n]*)")

/**
 * The end offset in text of the next full visual row starting at from (~28 CJK or ~56 ASCII units on a phone), or null
 * until a newline or full row arrives unless flushTail is true.
 */
fun nextStreamRowEnd(text: String, from: Int, flushTail: Boolean, rowUnits: Int = 56): Int? {
    if (from >= text.length) return null
    var lead = from
    while (lead < text.length && (text[lead] == '\n' || text[lead] == '\r')) lead++
    if (lead >= text.length) return if (flushTail) text.length else null

    val nl = text.indexOf('\n', lead)
    if (nl >= 0) return nl + 1

    var units = 0
    var inCode = false
    var inLinkUrl = false
    var lastGood: Int? = null
    var reached: Int? = null
    var i = lead
    while (i < text.length) {
        val cp = text.codePointAt(i)
        val ch = text[i]
        val next = i + Character.charCount(cp)
        if (ch == '`') {
            inCode = !inCode
            i = next
            if (!inCode && units >= rowUnits - 14) lastGood = i
            continue
        }
        if (!inCode) {
            if (inLinkUrl) {
                i = next
                if (ch == ')') {
                    inLinkUrl = false
                    if (units >= rowUnits - 14) lastGood = i
                }
                continue
            }
            if (ch == ']' && next < text.length && text[next] == '(') {
                inLinkUrl = true
                i = next + 1
                continue
            }
            if (ch == '*' || ch == '~' || ch == '[') {
                i = next
                continue
            }
        }
        val wide = isWide(cp)
        units += if (wide) 2 else 1
        i = next
        if (!inCode && !inLinkUrl) {
            if (ch == ' ' || ch == '\t' || ch in BREAK_PUNCT) {
                lastGood = i
            } else if (wide && units >= rowUnits - 14 && (i == text.length || text[i] !in BREAK_PUNCT)) {
                lastGood = i
            }
        }
        if (units >= rowUnits && !inCode && !inLinkUrl && reached == null) {
            if (ch == '*' && i < text.length && text[i] == '*') continue
            val prevAscii = isAsciiWord(ch)
            val nextAscii = i < text.length && isAsciiWord(text[i])
            val good = lastGood
            if (!(prevAscii && nextAscii)) {
                reached = if (good != null && good - lead >= 6 && i - good <= 12) good else i
                break
            } else if (good != null && good - lead >= 6) {
                reached = good
                break
            }
        }
    }
    reached?.let {
        var cut = it
        while (cut < text.length && text[cut] == '*') cut++
        if (cut < text.length && text[cut] in BREAK_PUNCT) cut++
        return cut
    }
    if (!flushTail) return null
    val trimmed = trimSpaces(text.substring(lead))
    if (trimmed.isEmpty() || markupOnly.matches(trimmed)) return null
    var end = text.length
    val beforeEnd = end - 1
    if (beforeEnd > lead && text[beforeEnd] == '*' && text[beforeEnd - 1] != '*') end = beforeEnd
    return if (end > lead) end else null
}

private val anyFence = Regex("^ {0,3}(`{3,}|~{3,})(.*)$")
private val standaloneImg = Regex("^!\\[(?:[^\\[\\]\\n]|\\[[^\\[\\]\\n]*\\])*\\]\\((?:<[^>\\n]+>|(?:[^()\\n]|\\([^()\\n]*\\))+)\\)$")
private val slideMarker = Regex("<!--\\s*slide\\s*-->", RegexOption.IGNORE_CASE)
private val localDestPrefix = Regex("^(?:/|~/|\\.\\.?/|file://|[A-Za-z]:[\\\\/])", RegexOption.IGNORE_CASE)
private val linkTitleQuote = Regex("\\s+[\"']")

private fun findClosingParen(line: String, start: Int): Int? {
    var depth = 1
    var j = start
    while (j < line.length) {
        if (line[j] == '(') {
            depth++
        } else if (line[j] == ')') {
            depth--
            if (depth == 0) return j
        }
        j++
    }
    return null
}

private fun encodeLocalLinkSpaces(line: String): String {
    if ("](" !in line || ' ' !in line) return line
    val out = StringBuilder()
    var i = 0
    while (i < line.length) {
        if (line[i] == '`') {
            var j = i
            while (j < line.length && line[j] == '`') j++
            val close = line.indexOf("`".repeat(j - i), j)
            if (close >= 0) {
                out.append(line, i, close + (j - i))
                i = close + (j - i)
                continue
            }
        }
        if (line[i] == ']' && i + 1 < line.length && line[i + 1] == '(') {
            val start = i + 2
            val close = findClosingParen(line, start)
            if (close != null && close > start) {
                val trimmed = trimSpaces(line.substring(start, close))
                if (' ' in trimmed && !trimmed.startsWith("<") && localDestPrefix.containsMatchIn(trimmed) && !linkTitleQuote.containsMatchIn(trimmed)) {
                    out.append("](").append(trimmed.replace(" ", "%20")).append(")")
                    i = close + 1
                    continue
                }
            }
        }
        out.append(line[i])
        i++
    }
    return out.toString()
}

private fun closesFence(m: MatchResult?, fence: String) =
    m != null && m.groupValues[1].first() == fence.first() && m.groupValues[1].length >= fence.length && trimSpaces(m.groupValues[2]).isEmpty()

private fun opensFence(m: MatchResult) = !(m.groupValues[1].first() == '`' && '`' in m.groupValues[2])

private fun splitCarouselSlides(lines: List<String>): List<String> {
    val slides = mutableListOf(mutableListOf<String>())
    var inner = ""
    for (line in lines) {
        val m = anyFence.matchEntire(line)
        if (m != null && inner.isEmpty() && opensFence(m)) {
            inner = m.groupValues[1]
            slides.last() += line
            continue
        }
        if (inner.isNotEmpty()) {
            if (closesFence(m, inner)) inner = ""
            slides.last() += line
            continue
        }
        if (slideMarker.containsMatchIn(line)) {
            var rest = line
            while (true) {
                val hit = slideMarker.find(rest) ?: break
                slides.last() += encodeLocalLinkSpaces(rest.substring(0, hit.range.first))
                slides += mutableListOf<String>()
                rest = rest.substring(hit.range.last + 1)
            }
            slides.last() += encodeLocalLinkSpaces(rest)
            continue
        }
        slides.last() += encodeLocalLinkSpaces(line)
    }
    return slides.map { it.joinToString("\n").trim() }.filter { it.isNotEmpty() }
}

private fun imageLines(s: String) = s.split("\n").map { trimSpaces(it) }.filter { it.isNotEmpty() }

/**
 * Unwraps Antigravity ````carousel ... <!-- slide --> ... ```` blocks into standard Markdown and percent-encodes
 * unescaped spaces in local file/image destinations: pure-image slides merge into one paragraph (an inline carousel
 * strip); mixed slides separate with horizontal rules.
 */
fun unwrapCarousels(text: String): String {
    if (!text.contains("carousel", ignoreCase = true) && !("](" in text && ' ' in text)) return text
    val out = mutableListOf<String>()
    var outer = ""
    var carouselFence = ""
    val buf = mutableListOf<String>()

    fun flushCarousel() {
        val slides = splitCarouselSlides(buf)
        buf.clear()
        if (slides.isEmpty()) return
        if (slides.all { s -> imageLines(s).all { standaloneImg.matches(it) } }) {
            out += slides.flatMap { imageLines(it) }.joinToString("\n")
        } else {
            out += slides.joinToString("\n\n---\n\n")
        }
    }

    for (line in text.split("\n")) {
        val m = anyFence.matchEntire(line)
        if (carouselFence.isNotEmpty()) {
            if (closesFence(m, carouselFence)) {
                carouselFence = ""
                flushCarousel()
            } else {
                buf += line
            }
            continue
        }
        if (outer.isNotEmpty()) {
            if (closesFence(m, outer)) outer = ""
            out += line
            continue
        }
        if (m != null && opensFence(m)) {
            if (trimSpaces(m.groupValues[2]).lowercase() == "carousel") {
                carouselFence = m.groupValues[1]
                buf.clear()
                continue
            }
            outer = m.groupValues[1]
            out += line
            continue
        }
        out += encodeLocalLinkSpaces(line)
    }
    if (carouselFence.isNotEmpty()) flushCarousel()
    return out.joinToString("\n")
}

private val tagClauseCut = Regex("\\s*(?:[：:—–]| - )\\s*")
private val tagLeadNum = Regex("^(?:第\\s*\\d+\\s*[张页步帧]?|0?\\d+\\s*[.、·\\-:])\\s*")
private val tagTrailingParen = Regex("\\s*(?:（[^）]*）|\\([^)]*\\)|\\[[^\\]]*\\])\\s*\\z")

/** A concise 2–12 character label from an image caption for index chips; "" when it says no more than fileName. */
fun shortImageTag(caption: String, fileName: String): String {
    val trimmed = caption.trim()
    if (trimmed.isEmpty() || trimmed.lowercase() == fileName.trim().lowercase()) return ""
    var head = tagClauseCut.find(trimmed)?.let { trimSpaces(trimmed.substring(0, it.range.first)) } ?: trimmed
    tagLeadNum.find(head)?.let { head = trimSpaces(head.substring(it.range.last + 1)) }
    if (head.codePointCount(0, head.length) > 11) {
        tagTrailingParen.find(head)?.let {
            val stripped = trimSpaces(head.substring(0, it.range.first))
            if (stripped.codePointCount(0, stripped.length) >= 2) head = stripped
        }
    }
    if (head.codePointCount(0, head.length) > 12) return trimSpaces(head.substring(0, head.offsetByCodePoints(0, 11))) + "…"
    return head
}

const val TALL_STAGE_IMAGE_RATIO = 1.05
const val ULTRA_LONG_IMAGE_RATIO = 0.38

/** Portrait, tall or near-square (width / height <= 1.05): 3+ image groups switch to an equal-height strip. */
fun isTallStageImage(width: Int, height: Int) = width > 0 && height > 0 && width.toDouble() / height <= TALL_STAGE_IMAGE_RATIO

/** An ultra-long scroll capture (width / height < 0.38): a readable width floor, a top-aligned crop and a badge. */
fun isUltraLongImage(width: Int, height: Int) = width > 0 && height > 0 && width.toDouble() / height < ULTRA_LONG_IMAGE_RATIO

// Safe GFM HTML classification (shared with the Markdown renderer)

enum class GfmInlineTag { Bold, Italic, Strikethrough, Code, Kbd, Mark, Underline, Superscript, SubscriptTag, Link, Neutral }

sealed class ParsedInlineHtml {
    data object Comment : ParsedInlineHtml()
    data object LineBreak : ParsedInlineHtml()
    data class StyleOpen(val tag: GfmInlineTag, val href: String?) : ParsedInlineHtml()
    data class StyleClose(val tag: GfmInlineTag) : ParsedInlineHtml()
    data class Image(val src: String, val alt: String) : ParsedInlineHtml()
    data object IgnoredKnownTag : ParsedInlineHtml()
    data class Literal(val raw: String) : ParsedInlineHtml()
}

private val knownNonTextHtmlTags = setOf(
    "a", "abbr", "address", "applet", "area", "article", "aside", "audio",
    "b", "base", "bdi", "bdo", "big", "blink", "blockquote", "body", "br", "button",
    "canvas", "caption", "center", "cite", "code", "col", "colgroup",
    "data", "datalist", "dd", "del", "details", "dfn", "dialog", "div", "dl", "dt",
    "em", "embed", "fieldset", "figcaption", "figure", "font", "footer", "form", "frame", "frameset",
    "h1", "h2", "h3", "h4", "h5", "h6", "head", "header", "hgroup", "hr", "html",
    "i", "iframe", "img", "input", "ins", "kbd", "label", "legend", "li", "link",
    "main", "map", "mark", "marquee", "math", "menu", "meta", "meter", "nav", "noscript",
    "object", "ol", "optgroup", "option", "output", "p", "picture", "portal", "pre", "progress",
    "q", "rp", "rt", "ruby", "s", "samp", "script", "search", "section", "select", "slot", "small",
    "source", "span", "strike", "strong", "style", "sub", "summary", "sup", "svg",
    "table", "tbody", "td", "template", "textarea", "tfoot", "th", "thead", "time", "title", "tr", "track", "tt",
    "u", "ul", "var", "video", "wbr",
)

private val singleHtmlTag = Regex("^<(/?)([A-Za-z][A-Za-z0-9:-]*)(\\s[^<>]*?)?(/?)>$")
private val htmlAttr = Regex("([A-Za-z_:][A-Za-z0-9_.:-]*)\\s*=\\s*(?:\"([^\"]*)\"|'([^']*)'|([^\\s\"'=<>`]+))")

fun parseHtmlAttribute(attrs: String, name: String): String? {
    val target = name.lowercase()
    for (m in htmlAttr.findAll(attrs)) {
        if (m.groupValues[1].lowercase() == target) {
            val raw = m.groups[2]?.value ?: m.groups[3]?.value ?: m.groups[4]?.value ?: ""
            return decodeBasicHtmlEntities(raw)
        }
    }
    return null
}

fun decodeBasicHtmlEntities(s: String): String {
    if ('&' !in s) return s
    return s.replace("&quot;", "\"").replace("&#39;", "'").replace("&apos;", "'").replace("&lt;", "<").replace("&gt;", ">").replace("&amp;", "&")
}

private fun classifyInlineTag(name: String): GfmInlineTag? = when (name) {
    "b", "strong" -> GfmInlineTag.Bold
    "i", "em", "cite", "dfn", "var" -> GfmInlineTag.Italic
    "s", "del", "strike" -> GfmInlineTag.Strikethrough
    "code", "tt", "samp" -> GfmInlineTag.Code
    "kbd" -> GfmInlineTag.Kbd
    "mark" -> GfmInlineTag.Mark
    "u", "ins" -> GfmInlineTag.Underline
    "sup" -> GfmInlineTag.Superscript
    "sub" -> GfmInlineTag.SubscriptTag
    "a" -> GfmInlineTag.Link
    "span", "abbr", "q", "ruby", "rt", "rp", "picture", "source", "small", "subhead" -> GfmInlineTag.Neutral
    else -> null
}

/**
 * Classifies a single inline HTML token: GFM semantic tags map to styles and breaks, comments and unsafe tags are
 * dropped, and non-HTML angle tokens (`<User>`, `<task>`) stay literal.
 */
fun parseInlineHtml(raw: String): ParsedInlineHtml {
    val trimmed = raw.trim()
    if (trimmed.startsWith("<!--") && trimmed.endsWith("-->")) return ParsedInlineHtml.Comment
    val m = singleHtmlTag.matchEntire(trimmed) ?: return ParsedInlineHtml.Literal(raw)
    val closing = m.groupValues[1] == "/"
    val name = m.groupValues[2].lowercase()
    val attrs = m.groupValues[3]
    val selfClosing = m.groupValues[4] == "/"
    if (name == "br" && !closing) return ParsedInlineHtml.LineBreak
    if (name == "img" && !closing) return ParsedInlineHtml.Image(parseHtmlAttribute(attrs, "src") ?: "", parseHtmlAttribute(attrs, "alt") ?: "")
    classifyInlineTag(name)?.let { kind ->
        if (selfClosing) return ParsedInlineHtml.IgnoredKnownTag
        if (closing) return ParsedInlineHtml.StyleClose(kind)
        return ParsedInlineHtml.StyleOpen(kind, if (kind == GfmInlineTag.Link) parseHtmlAttribute(attrs, "href") else null)
    }
    if (name in knownNonTextHtmlTags) return ParsedInlineHtml.IgnoredKnownTag
    return ParsedInlineHtml.Literal(raw)
}

private val htmlCommentsOnly = Regex("^(?:\\s*<!--[\\s\\S]*?-->\\s*)+$")
private val htmlBrOnly = Regex("^(?:\\s*<br\\s*/?>\\s*)+$", RegexOption.IGNORE_CASE)
private val htmlHrOnly = Regex("^\\s*<hr\\b[^<>]*/?>\\s*$", RegexOption.IGNORE_CASE)
private val detailsOpenHead = Regex("^\\s*<details(\\b[^<>]*)?>", RegexOption.IGNORE_CASE)
private val detailsCloseTail = Regex("</details>\\s*\\z", RegexOption.IGNORE_CASE)
private val summaryPair = Regex("^\\s*<summary\\b[^<>]*>([\\s\\S]*?)</summary>", RegexOption.IGNORE_CASE)
private val detailsOpenTag = Regex("<details\\b", RegexOption.IGNORE_CASE)
private val detailsCloseTag = Regex("</details>", RegexOption.IGNORE_CASE)
private val openAttr = Regex("\\bopen\\b", RegexOption.IGNORE_CASE)

fun isIgnorableHtmlBlock(raw: String) = htmlCommentsOnly.matches(raw) || htmlBrOnly.matches(raw)

fun isHtmlThematicBreak(raw: String) = htmlHrOnly.matches(raw)

data class ParsedDetailsStart(val isOpen: Boolean, val summary: String, val body: String, val closedInSameBlock: Boolean)

fun parseDetailsStartBlock(raw: String): ParsedDetailsStart? {
    val head = detailsOpenHead.find(raw) ?: return null
    val isOpen = openAttr.containsMatchIn(head.groups[1]?.value ?: "")
    var rest = raw.substring(head.range.last + 1)
    var closed = false
    detailsCloseTail.find(rest)?.let { close ->
        // Only treat trailing </details> as closing this block when inner <details> are balanced.
        val inner = rest.substring(0, close.range.first)
        if (detailsOpenTag.findAll(inner).count() == detailsCloseTag.findAll(inner).count()) {
            rest = inner
            closed = true
        }
    }
    var summary = ""
    summaryPair.find(rest)?.let { sum ->
        summary = sum.groupValues[1].trim()
        rest = rest.substring(sum.range.last + 1)
    }
    return ParsedDetailsStart(isOpen, summary, rest.trim('\n', '\r'), closed)
}

fun detailsNetDelta(raw: String) = detailsOpenTag.findAll(raw).count() - detailsCloseTag.findAll(raw).count()

private val tableStart = Regex("^\\s*<table\\b", RegexOption.IGNORE_CASE)
private val tableEnd = Regex("</table>\\s*\\z", RegexOption.IGNORE_CASE)
private val trRe = Regex("<tr\\b[^<>]*>([\\s\\S]*?)</tr>", RegexOption.IGNORE_CASE)
private val cellRe = Regex("<(th|td)\\b[^<>]*>([\\s\\S]*?)</\\1>", RegexOption.IGNORE_CASE)

data class HtmlTable(val head: List<String>, val rows: List<List<String>>)

fun parseHtmlTableBlock(raw: String): HtmlTable? {
    if (!tableStart.containsMatchIn(raw) || !tableEnd.containsMatchIn(raw)) return null
    var head = emptyList<String>()
    val rows = mutableListOf<List<String>>()
    for (tr in trRe.findAll(raw)) {
        val cells = cellRe.findAll(tr.groupValues[1]).map { (it.groupValues[1].lowercase() == "th") to it.groupValues[2].trim() }.toList()
        if (cells.isEmpty()) continue
        if (head.isEmpty() && (cells.all { it.first } || rows.isEmpty())) head = cells.map { it.second } else rows += cells.map { it.second }
    }
    if (head.isEmpty()) return null
    return HtmlTable(head, rows)
}

private val headingRe = Regex("^\\s*<h([1-6])\\b[^<>]*>([\\s\\S]*?)</h\\1>\\s*$", RegexOption.IGNORE_CASE)
private val containerRe = Regex("^\\s*<(p|div|picture)\\b[^<>]*>([\\s\\S]*?)</\\1>\\s*$", RegexOption.IGNORE_CASE)

data class HtmlProse(val headingLevel: Int?, val inner: String)

fun unwrapHtmlProseBlock(raw: String): HtmlProse? {
    headingRe.matchEntire(raw)?.let { m -> m.groupValues[1].toIntOrNull()?.let { return HtmlProse(it, m.groupValues[2].trim()) } }
    containerRe.matchEntire(raw)?.let { return HtmlProse(null, it.groupValues[2].trim()) }
    return null
}

private val leadingTag = Regex("^\\s*</?([A-Za-z][A-Za-z0-9:-]*)\\b")

fun startsWithKnownHtmlBlockTag(raw: String): Boolean {
    val m = leadingTag.find(raw) ?: return false
    return m.groupValues[1].lowercase() in knownNonTextHtmlTags
}
