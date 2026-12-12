package io.hermesh.android.session

import io.hermesh.sessions.GfmInlineTag
import io.hermesh.sessions.MAX_MATH_LENGTH
import io.hermesh.sessions.MathPiece
import io.hermesh.sessions.MathSpan
import io.hermesh.sessions.ParsedInlineHtml
import io.hermesh.sessions.detailsNetDelta
import io.hermesh.sessions.fileOfCode
import io.hermesh.sessions.fileOfLink
import io.hermesh.sessions.isHtmlThematicBreak
import io.hermesh.sessions.isIgnorableHtmlBlock
import io.hermesh.sessions.liftFootnotes
import io.hermesh.sessions.liftMath
import io.hermesh.sessions.loweringMath
import io.hermesh.sessions.mathPieces
import io.hermesh.sessions.parseDetailsStartBlock
import io.hermesh.sessions.parseHtmlAttribute
import io.hermesh.sessions.parseHtmlTableBlock
import io.hermesh.sessions.parseInlineHtml
import io.hermesh.sessions.resolveDocPath
import io.hermesh.sessions.sameImagePath
import io.hermesh.sessions.sessionImageRef
import io.hermesh.sessions.startsWithKnownHtmlBlockTag
import io.hermesh.sessions.unwrapCarousels
import io.hermesh.sessions.unwrapHtmlProseBlock

// A reply's Markdown as blocks, as iOS's Markdown.swift reads it from swift-markdown: the same swift-cmark tree
// (CMark.kt), the same blocks, and inline text as runs that carry what they are (emphasis, code, links, file tags,
// math), set in a face and colour only when drawn.

/** A path a reply wrote, in a link or in inline code (fileOfLink, fileOfCode). */
data class FileRefMark(val path: String, val line: Int?, val endLine: Int?, val code: Boolean)

/** What a run of inline text is. */
data class Inline(
    val emph: Boolean = false,
    val strong: Boolean = false,
    val strike: Boolean = false,
    val code: Boolean = false,
    /** `<mark>`: an orange ground. */
    val mark: Boolean = false,
    val underline: Boolean = false,
    /** `<sup>` 1, `<sub>` -1. */
    val script: Int = 0,
    /** An http or https link. */
    val link: String? = null,
    val file: FileRefMark? = null,
    val math: MathSpan? = null,
)

data class Run(val text: String, val a: Inline)

/** Inline text, as AttributedString holds it on iOS: runs of text with what each is. */
class Rich(val runs: List<Run>) {
    val text: String by lazy { runs.joinToString("") { it.text } }
    val isEmpty: Boolean get() = runs.all { it.text.isEmpty() }

    operator fun plus(o: Rich) = Rich(runs + o.runs)

    fun map(f: (Inline) -> Inline) = Rich(runs.map { Run(it.text, f(it.a)) })

    /** The text from one place to another, in UTF-16 units of `text`. */
    fun slice(from: Int, to: Int): Rich {
        val out = ArrayList<Run>()
        var at = 0
        for (r in runs) {
            val s = maxOf(from, at)
            val e = minOf(to, at + r.text.length)
            if (s < e) out += Run(r.text.substring(s - at, e - at), r.a)
            at += r.text.length
        }
        return Rich(out)
    }

    /** Without the line ends and spaces around it. */
    fun trimmed(): Rich {
        val t = text
        var s = 0
        var e = t.length
        while (s < e && t[s].isWhitespace()) s++
        while (e > s && t[e - 1].isWhitespace()) e--
        return slice(s, e)
    }

    override fun equals(other: Any?) = other is Rich && other.runs == runs
    override fun hashCode() = runs.hashCode()

    companion object {
        val Empty = Rich(emptyList())
        fun of(s: String, a: Inline = Inline()) = Rich(if (s.isEmpty()) emptyList() else listOf(Run(s, a)))
    }
}

enum class CalloutKind { Note, Tip, Important, Warning, Caution }

data class ReplyImageItem(val path: String, val caption: String)

data class ReplyImages(val explicit: List<String>, val gallery: List<ReplyImageItem>)

sealed class MdBlock {
    data class Paragraph(val s: Rich) : MdBlock()
    data class Images(val items: List<ReplyImageItem>, val fromLinks: Boolean) : MdBlock()
    data class Heading(val level: Int, val s: Rich) : MdBlock()
    data class Listing(val ordered: Boolean, val start: Int, val items: List<MdItem>) : MdBlock()
    data class Code(val lang: String, val text: String) : MdBlock()
    data class Quote(val blocks: List<MdBlock>) : MdBlock()
    data class Callout(val kind: CalloutKind, val blocks: List<MdBlock>) : MdBlock()
    data class Details(val open: Boolean, val summary: Rich, val blocks: List<MdBlock>) : MdBlock()

    /** Its rows as wide as its head, each column set as its delimiter row says ('l', 'c', 'r' or null). */
    data class Table(val head: List<Rich>, val rows: List<List<Rich>>, val align: List<Char?>) : MdBlock()
    data object Rule : MdBlock()

    /** Math set apart from the text: its TeX. */
    data class Math(val tex: String) : MdBlock()

    /** A Mermaid diagram: its source. */
    data class Diagram(val source: String) : MdBlock()

    /** The notes its references point to, in their order, after the reply. */
    data class Footnotes(val notes: List<List<MdBlock>>) : MdBlock()

    val isHeading get() = this is Heading
    val isList get() = this is Listing

    /** Words laid out in a single selectable text run: paragraphs, headings and lists. */
    val isWords: Boolean
        get() = when (this) {
            is Paragraph -> !s.isEmpty
            is Heading -> !s.isEmpty
            is Listing -> items.isNotEmpty() && items.all { it.blocks.isNotEmpty() && it.blocks.all { b -> b.isWords } }
            else -> false
        }
}

/** A list's item: a task list item's box (checked or not; null for a plain item) and its blocks. */
data class MdItem(val checked: Boolean?, val blocks: List<MdBlock>)

class ParsedReply(val blocks: List<MdBlock>, val images: ReplyImages, val filePaths: List<String>)

/** Parsed replies, so a row laid out again parses nothing. */
object MarkdownCache {
    private val held = LinkedHashMap<String, ParsedReply>(256, 0.75f, false)

    @Synchronized
    fun reply(text: String, basePath: String = ""): ParsedReply {
        val key = if (basePath.isEmpty()) text else "$basePath\u0000$text"
        held[key]?.let { return it }
        // Footnotes come out of the source before Markdown reads it, which has none of its own, and show after it.
        val notes = liftFootnotes(unwrapCarousels(text))
        val blocks = markdownBlocks(notes.text, basePath).toMutableList()
        if (notes.notes.isNotEmpty()) blocks += MdBlock.Footnotes(notes.notes.map { markdownBlocks(it, basePath) })
        val entry = ParsedReply(blocks, replyImagesOf(blocks), fileRefPaths(blocks))
        if (held.size >= 1200) {
            val keys = held.keys.iterator()
            repeat(240) {
                keys.next()
                keys.remove()
            }
        }
        held[key] = entry
        return entry
    }

    @Synchronized
    fun clear() = held.clear()
}

/** Whether parsed Markdown has at least one text block for in-place selection. */
fun markdownHasSelectableWords(text: String) = MarkdownCache.reply(text).blocks.any { it.isWords }

fun markdownBlocks(text: String, basePath: String = ""): List<MdBlock> {
    // Math comes out of the source before Markdown reads it, and goes back in after (Math.kt).
    val lifted = liftMath(text)
    val doc = CMark.parse(lifted.text)
    val claimed = collectExplicitImages(doc, basePath).toMutableList()
    return Converter(basePath, claimed).children(doc.children, topLevel = true).flatMap { withMath(it, lifted.spans) }
}

private fun replyImagesOf(blocks: List<MdBlock>): ReplyImages {
    val explicit = ArrayList<String>()
    val gallery = ArrayList<ReplyImageItem>()
    fun walk(b: MdBlock) {
        when (b) {
            is MdBlock.Images -> for (it in b.items) {
                if (!b.fromLinks && explicit.none { e -> sameImagePath(e, it.path) }) explicit += it.path
                if (gallery.none { g -> sameImagePath(g.path, it.path) }) gallery += it
            }
            is MdBlock.Listing -> b.items.forEach { it.blocks.forEach(::walk) }
            is MdBlock.Quote -> b.blocks.forEach(::walk)
            is MdBlock.Callout -> b.blocks.forEach(::walk)
            is MdBlock.Details -> b.blocks.forEach(::walk)
            is MdBlock.Footnotes -> b.notes.forEach { it.forEach(::walk) }
            else -> {}
        }
    }
    blocks.forEach(::walk)
    return ReplyImages(explicit, gallery)
}

/** The paths a reply's blocks write, to ask the machine about. */
fun fileRefPaths(blocks: List<MdBlock>): List<String> {
    val out = ArrayList<String>()
    fun text(s: Rich) {
        for (r in s.runs) r.a.file?.let { if (it.path !in out) out += it.path }
    }
    fun walk(b: MdBlock) {
        when (b) {
            is MdBlock.Paragraph -> text(b.s)
            is MdBlock.Heading -> text(b.s)
            is MdBlock.Images -> for (it in b.items) if (it.path !in out) out += it.path
            is MdBlock.Listing -> b.items.forEach { it.blocks.forEach(::walk) }
            is MdBlock.Quote -> b.blocks.forEach(::walk)
            is MdBlock.Callout -> b.blocks.forEach(::walk)
            is MdBlock.Table -> {
                b.head.forEach(::text)
                b.rows.forEach { it.forEach(::text) }
            }
            is MdBlock.Footnotes -> b.notes.forEach { it.forEach(::walk) }
            else -> {}
        }
    }
    blocks.forEach(::walk)
    return out
}

private val imgTag = Regex("<img(\\b[^<>]*)/?>", RegexOption.IGNORE_CASE)

private fun collectExplicitImages(root: MdNode, basePath: String): List<String> {
    val out = ArrayList<String>()
    fun addPath(src: String) {
        val raw = sessionImageRef(src) ?: return
        val p = resolveDocPath(basePath, raw)
        if (out.none { sameImagePath(it, p) }) out += p
    }
    fun walk(m: MdNode) {
        when (m.kind) {
            MdNode.Kind.IMAGE -> return addPath(m.extra ?: "")
            MdNode.Kind.HTML_INLINE -> {
                val h = parseInlineHtml(m.literal ?: "")
                if (h is ParsedInlineHtml.Image) return addPath(h.src)
            }
            MdNode.Kind.HTML_BLOCK -> {
                for (hit in imgTag.findAll(m.literal ?: "")) parseHtmlAttribute(hit.groupValues[1], "src")?.let(::addPath)
                return
            }
            else -> {}
        }
        m.children.forEach(::walk)
    }
    walk(root)
    return out
}

private val calloutHead = Regex("^\\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\\](?:[ \\t]+|\\n|$)", RegexOption.IGNORE_CASE)

private fun parseCallout(blocks: List<MdBlock>): Pair<CalloutKind, List<MdBlock>>? {
    val first = blocks.firstOrNull() as? MdBlock.Paragraph ?: return null
    val m = calloutHead.find(first.s.text) ?: return null
    val kind = CalloutKind.entries.first { it.name.equals(m.groupValues[1], ignoreCase = true) }
    val rest = first.s.slice(m.range.last + 1, first.s.text.length).trimmed()
    val tail = blocks.drop(1).toMutableList()
    if (!rest.isEmpty) tail.add(0, MdBlock.Paragraph(rest))
    return kind to tail
}

private fun appendBlock(b: MdBlock, out: MutableList<MdBlock>) {
    val prev = out.lastOrNull()
    if (b is MdBlock.Images && !b.fromLinks && prev is MdBlock.Images && !prev.fromLinks) {
        val items = prev.items.toMutableList()
        for (it in b.items) if (items.none { p -> sameImagePath(p.path, it.path) }) items += it
        out[out.size - 1] = MdBlock.Images(items, false)
    } else {
        out += b
    }
}

private fun pureImageListItems(items: List<MdItem>): List<ReplyImageItem>? {
    val out = ArrayList<ReplyImageItem>()
    for (it in items) {
        val only = it.blocks.singleOrNull() as? MdBlock.Images
        if (it.checked != null || only == null || only.fromLinks || only.items.isEmpty()) return null
        for (img in only.items) if (out.none { o -> sameImagePath(o.path, img.path) }) out += img
    }
    return if (out.size >= 2) out else null
}

private val web = Regex("^https?://", RegexOption.IGNORE_CASE)

/** CJK and Hangul text and punctuation: a bare link ends before them. */
private val wide = Regex("[\\u3000-\\u30FF\\u3130-\\u318F\\u3400-\\u9FFF\\uAC00-\\uD7AF\\uFF00-\\uFFEF]")
private val bareLink = Regex(
    "(?:https?://|www\\.)[^\\s<>\\u3000-\\u30FF\\u3130-\\u318F\\u3400-\\u9FFF\\uAC00-\\uD7AF\\uFF00-\\uFFEF]+",
    RegexOption.IGNORE_CASE,
)
private val detailsClose = Regex("</details>\\s*$", RegexOption.IGNORE_CASE)

private class Converter(val basePath: String, val claimed: MutableList<String>) {
    private fun parse(text: String) = CMark.parse(text).children

    fun children(nodes: List<MdNode>, topLevel: Boolean): List<MdBlock> {
        val out = ArrayList<MdBlock>()
        var idx = 0
        while (idx < nodes.size) {
            val m = nodes[idx++]
            when (m.kind) {
                MdNode.Kind.HTML_BLOCK -> {
                    val raw = m.literal ?: ""
                    val det = parseDetailsStartBlock(raw)
                    if (det == null) {
                        for (hb in htmlFragmentBlocks(raw)) appendBlock(hb, out)
                        continue
                    }
                    val summary = inlineFragment(det.summary)
                    val body = ArrayList<MdBlock>()
                    if (det.body.isNotBlank()) body += children(parse(det.body), false)
                    if (!det.closedInSameBlock) {
                        var depth = maxOf(1, detailsNetDelta(raw))
                        val middle = ArrayList<MdNode>()
                        while (idx < nodes.size && depth > 0) {
                            val next = nodes[idx++]
                            if (next.kind == MdNode.Kind.HTML_BLOCK) {
                                val nraw = next.literal ?: ""
                                val delta = detailsNetDelta(nraw)
                                if (depth + delta <= 0) {
                                    val beforeClose = nraw.replace(detailsClose, "").trim()
                                    if (beforeClose.isNotEmpty()) middle += parse(beforeClose)
                                    depth = 0
                                    break
                                }
                                depth += delta
                            }
                            middle += next
                        }
                        if (middle.isNotEmpty()) body += children(middle, false)
                    }
                    out += MdBlock.Details(det.isOpen, summary, body)
                }
                MdNode.Kind.PARAGRAPH -> {
                    for (pb in paragraphBlocks(m)) appendBlock(pb, out)
                    if (topLevel) linkedImages(m).takeIf { it.isNotEmpty() }?.let { out += MdBlock.Images(it, true) }
                }
                MdNode.Kind.LIST -> {
                    val mapped = m.children.map(::item)
                    val linked = if (topLevel) linkedImages(m) else emptyList()
                    val pure = if (linked.isEmpty()) pureImageListItems(mapped) else null
                    if (pure != null) appendBlock(MdBlock.Images(pure, false), out)
                    else out += MdBlock.Listing(m.a == 1, if (m.a == 1) m.b else 1, mapped)
                    if (linked.isNotEmpty()) out += MdBlock.Images(linked, true)
                }
                MdNode.Kind.BLOCK_QUOTE -> {
                    val inner = children(m.children, false)
                    val callout = parseCallout(inner)
                    out += if (callout != null && callout.second.isNotEmpty()) MdBlock.Callout(callout.first, callout.second) else MdBlock.Quote(inner)
                    if (topLevel) linkedImages(m).takeIf { it.isNotEmpty() }?.let { out += MdBlock.Images(it, true) }
                }
                else -> block(m)?.let { out += it }
            }
        }
        return out
    }

    private fun item(i: MdNode) = MdItem(if (i.a < 0) null else i.a == 1, children(i.children, false))

    private fun block(m: MdNode): MdBlock? = when (m.kind) {
        MdNode.Kind.PARAGRAPH -> MdBlock.Paragraph(inlines(m))
        MdNode.Kind.HEADING -> MdBlock.Heading(m.a, inlines(m))
        MdNode.Kind.CODE_BLOCK -> MdBlock.Code(m.extra ?: "", m.code.removeSuffix("\n"))
        MdNode.Kind.TABLE -> {
            val headRow = m.children.firstOrNull { it.kind == MdNode.Kind.TABLE_HEADER }
            val head = headRow?.children?.map(::inlines) ?: emptyList()
            // A row short of cells is filled out; cells past the head's are not shown, as GitHub does.
            val rows = m.children.filter { it.kind == MdNode.Kind.TABLE_ROW }.map { r ->
                (r.children.map(::inlines) + List(head.size) { Rich.Empty }).take(head.size)
            }
            val align = m.alignments
            MdBlock.Table(head, rows, head.indices.map { align.getOrNull(it) })
        }
        MdNode.Kind.THEMATIC_BREAK -> MdBlock.Rule
        MdNode.Kind.HTML_BLOCK -> MdBlock.Paragraph(Rich.of((m.literal ?: "").trim('\n', '\r')))
        else -> null
    }

    private fun linkedImages(root: MdNode): List<ReplyImageItem> {
        val out = ArrayList<ReplyImageItem>()
        fun walk(m: MdNode) {
            if (m.kind == MdNode.Kind.CODE || m.kind == MdNode.Kind.CODE_BLOCK) return
            if (m.kind == MdNode.Kind.LINK) {
                val raw = sessionImageRef(m.extra ?: "")
                if (raw != null) {
                    val p = resolveDocPath(basePath, raw)
                    if (claimed.none { sameImagePath(it, p) } && out.none { sameImagePath(it.path, p) }) {
                        claimed += p
                        out += ReplyImageItem(p, m.plainText.trim())
                    }
                }
                return
            }
            m.children.forEach(::walk)
        }
        walk(root)
        return out
    }

    private fun inlineFragment(raw: String): Rich {
        val t = raw.trim()
        if (t.isEmpty()) return Rich.Empty
        var out = Rich.Empty
        for (child in parse(t)) {
            val piece = inlines(child)
            if (!piece.isEmpty) {
                if (!out.isEmpty) out += Rich.of("\n")
                out += piece
            }
        }
        return out
    }

    private fun htmlFragmentBlocks(raw: String): List<MdBlock> {
        if (isIgnorableHtmlBlock(raw)) return emptyList()
        if (isHtmlThematicBreak(raw)) return listOf(MdBlock.Rule)
        parseHtmlTableBlock(raw)?.let { table ->
            val cols = table.head.size
            val head = table.head.map(::inlineFragment)
            val rows = table.rows.map { r -> (r.map(::inlineFragment) + List(cols) { Rich.Empty }).take(cols) }
            return listOf(MdBlock.Table(head, rows, List(cols) { null }))
        }
        unwrapHtmlProseBlock(raw)?.let { unwrapped ->
            unwrapped.headingLevel?.let { level ->
                val s = inlineFragment(unwrapped.inner)
                return if (s.isEmpty) emptyList() else listOf(MdBlock.Heading(level, s))
            }
            // Standalone local session `<img>` items inside `<p>` / `<div>` / `<picture>`.
            val imgs = ArrayList<ReplyImageItem>()
            for (hit in imgTag.findAll(unwrapped.inner)) {
                val attrs = hit.groupValues[1]
                val src = parseHtmlAttribute(attrs, "src") ?: continue
                val rawPath = sessionImageRef(src) ?: continue
                val path = resolveDocPath(basePath, rawPath)
                val alt = (parseHtmlAttribute(attrs, "alt") ?: "").trim()
                if (imgs.none { sameImagePath(it.path, path) }) imgs += ReplyImageItem(path, alt)
            }
            val inner = children(parse(unwrapped.inner), false).toMutableList()
            if (imgs.isNotEmpty() && inner.none { it is MdBlock.Images }) inner.add(0, MdBlock.Images(imgs, false))
            return inner
        }
        if (startsWithKnownHtmlBlockTag(raw)) return emptyList()
        return listOf(MdBlock.Paragraph(Rich.of(raw.trim('\n', '\r'))))
    }

    private fun paragraphBlocks(p: MdNode): List<MdBlock> {
        val out = ArrayList<MdBlock>()
        var prose = Rich.Empty
        val imgBuf = ArrayList<ReplyImageItem>()
        val stack = ArrayList<Pair<GfmInlineTag, String?>>()
        fun flushProse() {
            val part = prose.trimmed()
            prose = Rich.Empty
            if (!part.isEmpty) out += MdBlock.Paragraph(part)
        }
        fun flushImgs() {
            if (imgBuf.isNotEmpty()) {
                out += MdBlock.Images(imgBuf.toList(), false)
                imgBuf.clear()
            }
        }
        fun addImage(path: String, caption: String) {
            flushProse()
            if (imgBuf.none { sameImagePath(it.path, path) }) imgBuf += ReplyImageItem(path, caption.trim())
        }
        for (c in p.children) {
            if (c.kind == MdNode.Kind.IMAGE) {
                val raw = sessionImageRef(c.extra ?: "")
                if (raw != null) {
                    addImage(resolveDocPath(basePath, raw), c.plainText)
                    continue
                }
            }
            if (c.kind == MdNode.Kind.HTML_INLINE) {
                when (val h = parseInlineHtml(c.literal ?: "")) {
                    ParsedInlineHtml.Comment, ParsedInlineHtml.IgnoredKnownTag -> {}
                    ParsedInlineHtml.LineBreak -> if (imgBuf.isEmpty()) prose += Rich.of("\n")
                    is ParsedInlineHtml.Image -> {
                        val raw = sessionImageRef(h.src)
                        if (raw != null) {
                            addImage(resolveDocPath(basePath, raw), h.alt)
                        } else if (h.alt.isNotEmpty()) {
                            flushImgs()
                            prose += applyHtmlStack(Rich.of(h.alt), stack)
                        }
                    }
                    is ParsedInlineHtml.StyleOpen -> stack += h.tag to h.href
                    is ParsedInlineHtml.StyleClose -> stack.indexOfLast { it.first == h.tag }.takeIf { it >= 0 }?.let { stack.removeAt(it) }
                    is ParsedInlineHtml.Literal -> {
                        flushImgs()
                        prose += applyHtmlStack(Rich.of(h.raw), stack)
                    }
                }
                continue
            }
            if (imgBuf.isNotEmpty()) {
                if (c.kind == MdNode.Kind.SOFTBREAK || c.kind == MdNode.Kind.LINEBREAK) continue
                if (c.kind == MdNode.Kind.TEXT && (c.literal ?: "").isBlank()) continue
            }
            flushImgs()
            prose += applyHtmlStack(inline(c), stack)
        }
        flushImgs()
        flushProse()
        return out
    }

    private fun applyHtmlStack(input: Rich, stack: List<Pair<GfmInlineTag, String?>>): Rich {
        if (stack.isEmpty() || input.isEmpty) return input
        var emph = false
        var strong = false
        var strike = false
        var code = false
        var mark = false
        var underline = false
        var script = 0
        var href: String? = null
        for ((tag, h) in stack) when (tag) {
            GfmInlineTag.Bold -> strong = true
            GfmInlineTag.Italic -> emph = true
            GfmInlineTag.Strikethrough -> strike = true
            GfmInlineTag.Code, GfmInlineTag.Kbd -> code = true
            GfmInlineTag.Mark -> mark = true
            GfmInlineTag.Underline -> underline = true
            GfmInlineTag.Superscript -> script = 1
            GfmInlineTag.SubscriptTag -> script = -1
            GfmInlineTag.Link -> if (h != null) href = h
            GfmInlineTag.Neutral -> {}
        }
        var s = input.map {
            it.copy(
                emph = it.emph || emph, strong = it.strong || strong, strike = it.strike || strike, code = it.code || code,
                mark = it.mark || mark, underline = it.underline || underline, script = if (script != 0) script else it.script,
            )
        }
        val dest = href
        if (!dest.isNullOrEmpty()) {
            val r = fileOfLink(dest)
            s = if (r != null) {
                val resolved = if (dest.lowercase().startsWith("file:")) r.path else resolveDocPath(basePath, r.path)
                s.map { it.copy(file = FileRefMark(resolved, r.line, r.endLine, false)) }
            } else {
                linked(s, dest)
            }
        }
        return s
    }

    fun inlines(m: MdNode): Rich {
        var out = Rich.Empty
        val stack = ArrayList<Pair<GfmInlineTag, String?>>()
        for (child in m.children) {
            if (child.kind != MdNode.Kind.HTML_INLINE) {
                out += applyHtmlStack(inline(child), stack)
                continue
            }
            when (val h = parseInlineHtml(child.literal ?: "")) {
                ParsedInlineHtml.Comment, ParsedInlineHtml.IgnoredKnownTag -> {}
                ParsedInlineHtml.LineBreak -> out += Rich.of("\n")
                is ParsedInlineHtml.Image -> if (h.alt.isNotEmpty()) out += applyHtmlStack(Rich.of(h.alt), stack)
                is ParsedInlineHtml.StyleOpen -> stack += h.tag to h.href
                is ParsedInlineHtml.StyleClose -> stack.indexOfLast { it.first == h.tag }.takeIf { it >= 0 }?.let { stack.removeAt(it) }
                is ParsedInlineHtml.Literal -> out += applyHtmlStack(Rich.of(h.raw), stack)
            }
        }
        return out
    }

    private fun inline(m: MdNode): Rich = when (m.kind) {
        MdNode.Kind.TEXT -> bareLinks(m.literal ?: "")
        MdNode.Kind.SOFTBREAK, MdNode.Kind.LINEBREAK -> Rich.of("\n")
        MdNode.Kind.CODE -> {
            val code = m.literal ?: ""
            // A path the session's machine may say is a file (SessionFiles): a tag once it does.
            val file = fileOfCode(code)?.let { FileRefMark(resolveDocPath(basePath, it.path), it.line, it.endLine, true) }
            Rich.of(code, Inline(code = true, file = file))
        }
        MdNode.Kind.HTML_INLINE -> Rich.of(m.literal ?: "")
        MdNode.Kind.IMAGE -> Rich.of(m.plainText)
        MdNode.Kind.LINK -> link(m)
        else -> {
            val s = inlines(m)
            when (m.kind) {
                MdNode.Kind.EMPH -> s.map { it.copy(emph = true) }
                MdNode.Kind.STRONG -> s.map { it.copy(strong = true) }
                MdNode.Kind.STRIKETHROUGH -> s.map { it.copy(strike = true) }
                else -> s
            }
        }
    }

    private fun link(l: MdNode): Rich {
        val label = l.plainText
        val dest = l.extra ?: ""
        // A bare link stops where Chinese text starts ("见 https://x.io，然后" links https://x.io).
        if (l.children.size == 1 && l.children[0].kind == MdNode.Kind.TEXT && (web.containsMatchIn(label) || label.startsWith("www."))) {
            val cut = wide.find(label)
            if (cut != null && cut.range.first > 0) {
                val shown = label.substring(0, cut.range.first)
                return linked(Rich.of(shown), if (web.containsMatchIn(shown)) shown else "http://$shown") + Rich.of(label.substring(cut.range.first))
            }
        }
        // A link to a session's file: a tag in a session's reply, its words elsewhere.
        fileOfLink(dest)?.let { r ->
            val resolved = if (dest.lowercase().startsWith("file:")) r.path else resolveDocPath(basePath, r.path)
            return inlines(l).map { it.copy(file = FileRefMark(resolved, r.line, r.endLine, false)) }
        }
        return linked(inlines(l), dest)
    }
}

/** Bare links in text, as GitHub links them ("https://…", "www.…"): up to a space or Chinese text, without the
 * punctuation that ends a sentence. */
private fun bareLinks(text: String): Rich {
    var out = Rich.Empty
    var at = 0
    while (true) {
        val m = bareLink.find(text, at) ?: break
        var url = m.value
        while (url.isNotEmpty() && url.last() in ".,:;!?'\")*_~") url = url.dropLast(1)
        out += Rich.of(text.substring(at, m.range.first))
        out += linked(Rich.of(url), if (web.containsMatchIn(url)) url else "http://$url")
        at = m.range.first + url.length
    }
    return out + Rich.of(text.substring(at))
}

/** Text that opens its link in the browser when it is http or https; else plain. */
private fun linked(text: Rich, destination: String): Rich {
    if (!web.containsMatchIn(destination) || runCatching { java.net.URI(destination) }.isFailure) return text
    return text.map { it.copy(link = destination) }
}

/**
 * A block with its math and diagrams in place: the marks liftMath left become runs that carry their TeX, math set
 * apart leaves its paragraph for a block of its own, and a fenced block of math or Mermaid becomes one. Code keeps
 * what was written.
 */
private fun withMath(block: MdBlock, spans: List<MathSpan>): List<MdBlock> = when (block) {
    is MdBlock.Paragraph -> {
        val text = withMath(block.s, spans)
        if (text.runs.none { it.a.math?.display == true }) {
            listOf(MdBlock.Paragraph(text))
        } else {
            val out = ArrayList<MdBlock>()
            var cur = ArrayList<Run>()
            fun flush() {
                val part = Rich(cur).trimmed()
                if (!part.isEmpty) out += MdBlock.Paragraph(part)
                cur = ArrayList()
            }
            for (r in text.runs) {
                val span = r.a.math
                if (span != null && span.display) {
                    flush()
                    out += MdBlock.Math(span.tex)
                } else {
                    cur += r
                }
            }
            flush()
            out
        }
    }
    is MdBlock.Heading -> listOf(MdBlock.Heading(block.level, withMath(block.s, spans)))
    is MdBlock.Listing -> listOf(block.copy(items = block.items.map { MdItem(it.checked, it.blocks.flatMap { b -> withMath(b, spans) }) }))
    is MdBlock.Code -> {
        val source = loweringMath(block.text, spans)
        listOf(
            when (block.lang.lowercase()) {
                "mermaid" -> MdBlock.Diagram(source)
                "math" -> if (source.length <= MAX_MATH_LENGTH) MdBlock.Math(source) else MdBlock.Code("latex", source)
                else -> MdBlock.Code(block.lang, source)
            },
        )
    }
    is MdBlock.Quote -> listOf(MdBlock.Quote(block.blocks.flatMap { withMath(it, spans) }))
    is MdBlock.Callout -> listOf(MdBlock.Callout(block.kind, block.blocks.flatMap { withMath(it, spans) }))
    is MdBlock.Details -> listOf(MdBlock.Details(block.open, withMath(block.summary, spans), block.blocks.flatMap { withMath(it, spans) }))
    is MdBlock.Table -> listOf(MdBlock.Table(block.head.map { withMath(it, spans) }, block.rows.map { r -> r.map { withMath(it, spans) } }, block.align))
    else -> listOf(block)
}

private fun withMath(text: Rich, spans: List<MathSpan>): Rich {
    val pieces = mathPieces(text.text)
    if (pieces.none { it is MathPiece.Math }) return text
    var out = Rich.Empty
    var at = 0
    for (piece in pieces) when (piece) {
        is MathPiece.Text -> {
            out += text.slice(at, at + piece.text.length)
            at += piece.text.length
        }
        is MathPiece.Math -> {
            // The mark: its two ends and its number.
            at += piece.index.toString().length + 2
            spans.getOrNull(piece.index)?.let { out += Rich.of(it.tex, Inline(math = it)) }
        }
    }
    return out
}
