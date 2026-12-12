package io.hermesh.android.session

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.tween
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.InlineTextContent
import androidx.compose.foundation.text.appendInlineContent
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.composed
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.FirstBaseline
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.Placeholder
import androidx.compose.ui.text.PlaceholderVerticalAlign
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.TextMeasurer
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.BaselineShift
import androidx.compose.ui.text.style.LineHeightStyle
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.withLink
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.session.v1.SessionOuterClass.FileRefKind
import hermesh.session.v1.SessionOuterClass.ResolvedFile
import io.hermesh.android.ui.LocalContentColor
import io.hermesh.android.ui.Palette
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Styled
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.reduceMotion
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.MathSpan
import io.hermesh.sessions.cleanShellCommand
import io.hermesh.sessions.closingOpenMarks
import io.hermesh.sessions.effectiveCodeLang
import io.hermesh.sessions.hasSecrets
import io.hermesh.sessions.hiddenChars
import io.hermesh.sessions.maskSecrets
import io.hermesh.sessions.nextStreamRowEnd
import io.hermesh.sessions.splitBlocks
import io.hermesh.sessions.unwrapCarousels
import io.hermesh.sessions.withoutOpenTable
import kotlinx.coroutines.delay
import kotlin.math.ceil
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt

// An agent's reply as GitHub Markdown, as iOS's Markdown.swift shows it (and the Mac before it): raw HTML stays text,
// images show their alt text outside a session, and only http and https links open, so a reply never loads anything.
// Agents write for chat: a single newline breaks the line, and a bare link stops where Chinese text starts.

/**
 * The type a reply is set in: an agent's own (the body), Her's in her bubble, or a message between agents (a size
 * down, as on the Mac).
 */
data class MarkdownStyle(
    val font: TextStyle,
    val code: TextStyle,
    val table: TextStyle,
    val gap: Dp,
    /** What a fenced block is set on. */
    val codeGround: (Palette) -> Color = { it.code },
) {
    companion object {
        val reply = MarkdownStyle(Type.body, Type.subheadline.monospaced, Type.subheadline, 12.dp)

        /** In Her's bubble, as on the Mac: blocks closer, and code on the page's own ground so it stands out. */
        val bubble = MarkdownStyle(Type.body, Type.subheadline.monospaced, Type.subheadline, 9.dp, { it.background })
        val small = MarkdownStyle(Type.subheadline, Type.footnote.monospaced, Type.footnote, 9.dp)
    }
}

/** Words of the message the owner marked, waiting to be sent: an amber underline. */
val LocalMessageMarks = compositionLocalOf { emptyList<String>() }

/** A quote's words, brought into view from the quote: yellow a moment. */
val LocalMessageFlash = compositionLocalOf<String?> { null }

/** A reply, parsed once and kept. */
@Composable
fun MarkdownText(text: String, modifier: Modifier = Modifier, style: MarkdownStyle = MarkdownStyle.reply, basePath: String = "") {
    val entry = remember(text, basePath) { MarkdownCache.reply(text, basePath) }
    val files = LocalSessionFiles.current
    val run = LocalFilesRun.current
    // In a session's reply, which of the paths it writes are files is asked of its machine once.
    if (files != null) LaunchedEffect(files, run, basePath, text) {
        files.registerGallery(run, entry.images.gallery)
        files.want(run, entry.filePaths)
    }
    CompositionLocalProvider(LocalReplyImages provides entry.images) { MarkdownBlocks(entry.blocks, style, modifier) }
}

/** The pictures of the reply being drawn: the Lightbox's gallery for each of them. */
val LocalReplyImages = compositionLocalOf<ReplyImages?> { null }

/** Whether the block being drawn is the one the agent is still writing (no file tags, a picture's place held). */
private val LocalDraftBlock = compositionLocalOf { false }

/**
 * A reply the agent is still writing (docs/reply-streaming.md): its finished blocks as they will stay, each parsed
 * once, then the last one with what is still open closed, or without a table that has no delimiter row yet, so nothing
 * shows as raw Markdown on its way.
 */
@Composable
fun DraftMarkdownText(text: String, modifier: Modifier = Modifier, animatedFromBlock: Int = Int.MAX_VALUE) {
    val blocks = remember(text) { splitBlocks(unwrapCarousels(text)) }
    val settled = blocks.dropLast(1)
    val last = remember(blocks.last()) { closingOpenMarks(withoutOpenTable(blocks.last())) }
    Column(modifier, verticalArrangement = Arrangement.spacedBy(MarkdownStyle.reply.gap)) {
        settled.forEachIndexed { i, b ->
            val parsed = remember(b) { MarkdownCache.reply(b).blocks }
            MarkdownBlocks(parsed, MarkdownStyle.reply, Modifier.silkWipe(i >= animatedFromBlock))
        }
        if (last.isNotBlank()) {
            val parsed = remember(last) { MarkdownCache.reply(last).blocks }
            MarkdownBlocks(parsed, MarkdownStyle.reply, draft = true, wipeTail = settled.size >= animatedFromBlock || animatedFromBlock < Int.MAX_VALUE)
        }
    }
}

/**
 * Releases a live reply one visual row at a time with a left-to-right silk wipe, and settles to a static MarkdownText
 * once the reply is done.
 */
@Composable
fun StreamingMarkdownText(text: String, streaming: Boolean, modifier: Modifier = Modifier) {
    val source = remember(text) { unwrapCarousels(text) }
    val still = reduceMotion
    val latest by rememberUpdatedState(source)
    val live by rememberUpdatedState(streaming)
    var shownCount by remember { mutableIntStateOf(0) }
    var animating by remember { mutableStateOf(false) }
    var startBlock by remember { mutableIntStateOf(Int.MAX_VALUE) }
    var initialized by remember { mutableStateOf(false) }

    fun firstRowCount(s: String) = nextStreamRowEnd(s, 0, false) ?: 0

    if (!streaming && !animating) {
        LaunchedEffect(Unit) {
            snapshotFlow { live }.collect { now ->
                if (now && !still) {
                    shownCount = firstRowCount(latest)
                    startBlock = 0
                    animating = true
                }
            }
        }
        MarkdownText(source, modifier)
        return
    }
    if (!initialized) {
        initialized = true
        if (streaming && !still) {
            val first = firstRowCount(source)
            if (first > 0 && first < source.length) {
                // Re-entering an already-streaming multi-row reply: all text so far at once, only new rows wiped.
                shownCount = source.length
                startBlock = Int.MAX_VALUE
            } else {
                shownCount = first
                startBlock = 0
            }
            animating = true
        } else {
            shownCount = source.length
        }
    }
    LaunchedEffect(streaming) {
        if (!streaming) {
            shownCount = latest.length
            delay(720)
            if (!live) animating = false
        }
    }
    LaunchedEffect(streaming && !still) {
        if (!streaming || still) return@LaunchedEffect
        while (live) {
            val cur = latest
            if (shownCount >= cur.length) {
                delay(50)
                continue
            }
            val ready = nextStreamRowEnd(cur, min(shownCount, cur.length), false)
            delay(if (ready != null) (if (cur.length - shownCount > 220) 55L else 120L) else 160L)
            if (!live) return@LaunchedEffect
            val now = latest
            val cut = nextStreamRowEnd(now, min(shownCount, now.length), ready == null) ?: continue
            if (cut > shownCount) {
                if (startBlock == Int.MAX_VALUE) startBlock = max(0, splitBlocks(now.take(shownCount)).size - 1)
                shownCount = cut
            }
        }
    }
    val visible = if (streaming && !still) source.take(min(shownCount, source.length)) else source
    DraftMarkdownText(visible, modifier, if (still) Int.MAX_VALUE else startBlock)
}

private const val WIPE_MS = 680

/**
 * The wipe a new row comes in with, as `.md-wipe` on the Mac: a band three times the row's width, opaque over its
 * first third and clear over its last, drawn from the left until its opaque third lies over the row; once, from when
 * the row first shows. The row is drawn into its own layer only while it moves.
 */
private fun Modifier.silkWipe(active: Boolean): Modifier = if (!active) this else this.then(
    Modifier.composed {
        if (reduceMotion) return@composed Modifier
        val x = remember { Animatable(-2f) }
        LaunchedEffect(Unit) { x.animateTo(0f, tween(WIPE_MS, easing = CubicBezierEasing(0.24f, 0.86f, 0.28f, 1f))) }
        val moving = x.value < 0f
        Modifier
            .graphicsLayer { compositingStrategy = if (moving) CompositingStrategy.Offscreen else CompositingStrategy.Auto }
            .drawWithContent {
                drawContent()
                if (!moving) return@drawWithContent
                val w = size.width
                val start = x.value * w
                drawRect(
                    Brush.horizontalGradient(
                        0f to Color.Black, 0.335f to Color.Black, 0.43f to Color.Black.copy(alpha = 0.72f),
                        0.56f to Color.Black.copy(alpha = 0.22f), 0.665f to Color.Transparent, 1f to Color.Transparent,
                        startX = start, endX = start + 3 * w,
                    ),
                    blendMode = BlendMode.DstIn,
                )
            }
    },
)

@Composable
private fun MarkdownBlocks(blocks: List<MdBlock>, style: MarkdownStyle, modifier: Modifier = Modifier, draft: Boolean = false, wipeTail: Boolean = false) {
    Column(modifier, verticalArrangement = Arrangement.spacedBy(style.gap)) {
        CompositionLocalProvider(LocalDraftBlock provides draft) {
            blocks.forEachIndexed { i, b ->
                // A heading after other blocks starts a part: more room above it, as on the Mac.
                BlockView(
                    b, style, draft,
                    Modifier.padding(top = if (i > 0 && b.isHeading) 8.dp else 0.dp).silkWipe(wipeTail && i == blocks.size - 1),
                )
            }
        }
    }
}

/** A paragraph's type: its lines 3 points apart, as on iOS. */
internal fun prose(style: TextStyle, extra: Float = 3f) = style.copy(
    lineHeight = ((style.lineHeight.takeIf { it.isSp }?.value ?: (style.fontSize.value * 1.2f)) + extra).sp,
    lineHeightStyle = LineHeightStyle(LineHeightStyle.Alignment.Center, LineHeightStyle.Trim.None),
)

private fun headingStyle(level: Int) = when (level) {
    1 -> Type.title2.semibold
    2 -> Type.title3.semibold
    3 -> Type.headline
    else -> Type.subheadline.semibold
}

private val tabular = "tnum"

@Composable
private fun BlockView(block: MdBlock, style: MarkdownStyle, draft: Boolean, modifier: Modifier = Modifier) {
    val p = colors
    when (block) {
        is MdBlock.Paragraph -> RichText(block.s, prose(style.font), style, modifier)
        is MdBlock.Images -> if (LocalSessionFiles.current != null) {
            Box(modifier) { SessionImageStrip(block.items, block.fromLinks, draft) }
        } else if (!block.fromLinks) {
            // Outside a session's reply there is no machine to show them from: their words.
            val alt = block.items.map { it.caption }.filter { it.isNotEmpty() }.joinToString(" ")
            if (alt.isNotEmpty()) T(alt, modifier, style = style.font)
        }
        is MdBlock.Heading -> RichText(block.s, headingStyle(block.level), style, modifier.semantics { heading() })
        is MdBlock.Listing -> Column(modifier.padding(start = 4.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            block.items.forEachIndexed { i, it ->
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Box(Modifier.alignBy(FirstBaseline).defaultMinSize(minWidth = 14.dp)) {
                        val checked = it.checked
                        if (checked != null) {
                            Box(Modifier.symbolBaseline()) {
                                Sym(if (checked) "checkmark.square" else "square", size = (style.font.fontSize.value + 2).dp, color = p.secondaryLabel)
                            }
                        } else {
                            T(if (block.ordered) "${block.start + i}." else "•", style = style.font.copy(fontFeatureSettings = tabular), color = p.tertiaryLabel)
                        }
                    }
                    Column(Modifier.alignBy(FirstBaseline).weight(1f), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        for (b in it.blocks) BlockView(b, style, draft)
                    }
                }
            }
        }
        is MdBlock.Code -> FencedCode(block.text, block.lang, style.code, style.codeGround(p), modifier)
        is MdBlock.Quote -> Box(
            modifier.drawBehind { drawRect(p.fill3, size = size.copy(width = 2.dp.toPx())) }.padding(start = 12.dp),
        ) {
            Styled(color = p.secondaryLabel) { MarkdownBlocks(block.blocks, style, draft = draft) }
        }
        is MdBlock.Callout -> {
            val shape = Rounded(10.dp)
            val bar = calloutColor(block.kind, p)
            Box(
                modifier
                    .fillMaxWidth()
                    .clip(shape)
                    .background(p.fill)
                    .drawBehind { drawRect(bar, size = size.copy(width = 3.dp.toPx())) }
                    .border(0.5.dp, p.separator, shape)
                    .padding(start = 14.dp, end = 12.dp, top = 10.dp, bottom = 10.dp)
                    .testTag("markdown-callout-${block.kind.name.lowercase()}"),
            ) { MarkdownBlocks(block.blocks, style, draft = draft) }
        }
        is MdBlock.Details -> DisclosureBlock(block.open, block.summary, block.blocks, style, draft, modifier)
        is MdBlock.Table -> MarkdownTable(block, style, modifier)
        MdBlock.Rule -> Box(modifier.fillMaxWidth().height(0.5.dp).background(p.separator))
        // A diagram still being written shows its source; a finished one is drawn, as on iOS.
        is MdBlock.Math -> MathBlock(block.tex, style, modifier)
        is MdBlock.Diagram -> if (draft) FencedCode(block.source, "mermaid", style.code, style.codeGround(p), modifier) else DiagramBlock(block.source, style, modifier)
        is MdBlock.Footnotes -> {
            // As on the Mac: a size down and muted, under a hairline, each by its number.
            val small = MarkdownStyle(Type.subheadline, Type.footnote.monospaced, Type.footnote, 6.dp, style.codeGround)
            Column(
                modifier
                    .fillMaxWidth()
                    .drawBehind { drawRect(p.separator, size = size.copy(height = 0.5.dp.toPx())) }
                    .padding(top = 10.dp)
                    .testTag("footnotes"),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Styled(color = p.secondaryLabel) {
                    block.notes.forEachIndexed { i, blocks ->
                        Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            T(
                                "${i + 1}.", Modifier.alignBy(FirstBaseline).defaultMinSize(minWidth = 14.dp),
                                style = small.font.copy(fontFeatureSettings = tabular), color = p.tertiaryLabel,
                            )
                            MarkdownBlocks(blocks, small, Modifier.alignBy(FirstBaseline).weight(1f), draft = draft)
                        }
                    }
                }
            }
        }
    }
}

/** A symbol stood on the text's baseline, as an Image in a firstTextBaseline stack is: a little of it below. */
private fun Modifier.symbolBaseline(): Modifier = layout { m, c ->
    val pl = m.measure(c)
    layout(pl.width, pl.height, mapOf(FirstBaseline to (pl.height * 0.85f).roundToInt())) { pl.place(0, 0) }
}

private fun calloutColor(kind: CalloutKind, p: Palette) = when (kind) {
    CalloutKind.Note, CalloutKind.Important -> p.accent
    CalloutKind.Tip -> p.green
    CalloutKind.Warning -> p.orange
    CalloutKind.Caution -> p.red
}

/**
 * A line of text: inline code in its face on a grey ground, links in the accent, math drawn at the size of the text
 * beside it (its source in the code face when it cannot be typeset); words the owner marked, or a quote's words
 * brought here, marked.
 */
@Composable
private fun RichText(s: Rich, type: TextStyle, style: MarkdownStyle, modifier: Modifier = Modifier, align: TextAlign? = null) {
    val p = colors
    val marks = LocalMessageMarks.current
    val flash = LocalMessageFlash.current
    val density = LocalDensity.current
    val mathSize = MathSetter.size(type, density)
    val spans = remember(s) { s.runs.mapNotNull { it.a.math }.distinct() }
    val pictures = remember(spans, mathSize) { spans.map { MathSetter.picture(it.tex, false, mathSize) } }
    val files = LocalSessionFiles.current.takeIf { !LocalDraftBlock.current }
    val run = LocalFilesRun.current
    // What the machine said of the paths it names, so the line is set again when it answers.
    val infos = if (files == null) emptyList() else s.runs.mapNotNull { r -> r.a.file?.let { files.info(run, it.path) } }
    val text = remember(s, p, marks, flash, style.code, pictures, infos) {
        annotated(s, p, style.code, marks, flash, spans, pictures, files?.let { f -> { path: String -> f.info(run, path) } }, run)
    }
    val color = if (type.color != Color.Unspecified) type.color else LocalContentColor.current
    val inline = remember(pictures, color, density) {
        pictures.withIndex().filter { it.value != null }.associate { (i, pic) ->
            pic!!
            val placeholder = with(density) {
                Placeholder(pic.image.width.toSp(), (pic.image.height - pic.baseline).toSp(), PlaceholderVerticalAlign.AboveBaseline)
            }
            "math$i" to InlineTextContent(placeholder) { MathImage(pic, color, Modifier.mathBaseline(pic)) }
        }
    }
    T(text, modifier, style = type, align = align, inline = inline)
}

private fun annotated(
    s: Rich, p: Palette, code: TextStyle, marks: List<String>, flash: String?, spans: List<MathSpan>, pictures: List<MathPicture?>,
    info: ((String) -> ResolvedFile?)? = null, fileRun: String = "",
): AnnotatedString = buildAnnotatedString {
    for (r in s.runs) {
        val a = r.a
        // A file tag (fileText): an explicit link shows as a tag at once (grey once the machine says nothing is
        // there), inline code becomes one once found; tapped, the session page opens it.
        val mark = a.file
        if (info != null && mark != null) {
            val found = info(mark.path)
            val isThere = found?.kind == FileRefKind.FILE_REF_KIND_FILE || found?.kind == FileRefKind.FILE_REF_KIND_FOLDER
            if (!(mark.code && !isThere)) {
                val gone = found?.kind == FileRefKind.FILE_REF_KIND_MISSING || found?.kind == FileRefKind.FILE_REF_KIND_OUTSIDE
                val opens = if (found == null) !mark.code else isThere
                val folder = found?.let { it.kind == FileRefKind.FILE_REF_KIND_FOLDER } ?: (mark.path.endsWith("/") || mark.path.endsWith("\\"))
                val path = if (found != null && !gone && found.path.isNotEmpty()) found.path else mark.path
                val tag = SpanStyle(
                    fontWeight = if (a.strong) FontWeight.Bold else null,
                    fontFamily = if (a.code) FontFamily.Monospace else null,
                    fontSize = if (a.code) code.fontSize else androidx.compose.ui.unit.TextUnit.Unspecified,
                    background = p.fill2,
                    color = if (opens) p.accent else p.secondaryLabel,
                )
                val lineText = if (mark.line != null && !mark.code) ":${mark.line}" + (mark.endLine?.let { "-$it" } ?: "") else ""
                val body: AnnotatedString.Builder.() -> Unit = {
                    withStyle(tag) {
                        append("\u2009")
                        append(r.text)
                        if (lineText.isNotEmpty()) withStyle(SpanStyle(fontFamily = FontFamily.Monospace, fontSize = code.fontSize, color = p.secondaryLabel)) { append(lineText) }
                        append("\u2009")
                    }
                }
                if (opens) withLink(LinkAnnotation.Url(FileRefLink.url(fileRun, path, mark.line, mark.endLine, folder)), body) else body()
                continue
            }
        }
        val math = a.math
        if (math != null) {
            val i = spans.indexOf(math)
            if (pictures.getOrNull(i) != null) appendInlineContent("math$i", math.tex)
            else withStyle(SpanStyle(fontFamily = FontFamily.Monospace, fontSize = code.fontSize)) { append(math.raw) }
            continue
        }
        val span = SpanStyle(
            fontWeight = if (a.strong) FontWeight.Bold else null,
            fontStyle = if (a.emph) FontStyle.Italic else null,
            fontFamily = if (a.code) FontFamily.Monospace else null,
            fontSize = when {
                a.script != 0 -> Type.caption2.fontSize
                a.code -> code.fontSize
                else -> androidx.compose.ui.unit.TextUnit.Unspecified
            },
            background = when {
                a.code -> p.fill2
                a.mark -> p.orange.copy(alpha = 0.22f)
                else -> Color.Unspecified
            },
            textDecoration = when {
                a.strike && a.underline -> TextDecoration.combine(listOf(TextDecoration.LineThrough, TextDecoration.Underline))
                a.strike -> TextDecoration.LineThrough
                a.underline -> TextDecoration.Underline
                else -> null
            },
            baselineShift = when (a.script) {
                1 -> BaselineShift(4f / 11f)
                -1 -> BaselineShift(-3f / 11f)
                else -> null
            },
        )
        val link = a.link
        if (link != null) {
            withLink(LinkAnnotation.Url(link, TextLinkStyles(span.merge(SpanStyle(color = p.accent))))) { append(r.text) }
        } else {
            withStyle(span) { append(r.text) }
        }
    }
    if (marks.isEmpty() && flash == null) return@buildAnnotatedString
    val plain = s.text
    for ((words, flashing) in marks.map { it to false } + listOfNotNull(flash?.let { it to true })) {
        for (line in words.split('\n')) {
            val l = line.trim()
            if (l.isEmpty()) continue
            val at = plain.indexOf(l)
            if (at < 0) continue
            addStyle(
                if (flashing) SpanStyle(background = p.yellow.copy(alpha = 0.35f))
                else SpanStyle(background = p.mark, textDecoration = TextDecoration.Underline),
                at, at + l.length,
            )
        }
    }
}

@Composable
private fun DisclosureBlock(initiallyOpen: Boolean, summary: Rich, blocks: List<MdBlock>, style: MarkdownStyle, draft: Boolean, modifier: Modifier) {
    val p = colors
    var expanded by remember { mutableStateOf(initiallyOpen) }
    val shape = Rounded(10.dp)
    Column(
        modifier
            .fillMaxWidth()
            .border(0.5.dp, p.separator, shape)
            .padding(horizontal = 12.dp, vertical = 10.dp)
            .testTag("markdown-details"),
    ) {
        Row(Modifier.fillMaxWidth().tap { expanded = !expanded }, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            Box(Modifier.alignBy(FirstBaseline).width(12.dp).symbolBaseline()) {
                Sym(if (expanded) "chevron.down" else "chevron.right", size = 12.dp, color = p.secondaryLabel)
            }
            val head = style.font.semibold.copy(color = p.accent)
            if (summary.isEmpty) T(L("Details"), Modifier.alignBy(FirstBaseline), style = head)
            else RichText(summary, head, style, Modifier.alignBy(FirstBaseline))
        }
        AnimatedVisibility(
            expanded && blocks.isNotEmpty(),
            enter = fadeIn(tween(180)) + expandVertically(tween(180)),
            exit = fadeOut(tween(180)) + shrinkVertically(tween(180)),
        ) {
            MarkdownBlocks(blocks, style, Modifier.padding(top = 8.dp), draft = draft)
        }
    }
}

// MARK: Tables

/** How narrow a column that wraps may get (the Mac's 104px), unless a word in it is wider, up to WIDEST_WORD. */
private val NARROWEST = 104.dp

/** A word wider than this (a hash, a long link) breaks rather than widen its column. */
private val WIDEST_WORD = 180.dp

/**
 * In a box with its header shaded and its numbers in columns, as on the Mac; as wide as it is, its text wrapping to
 * fit the page, and scrolling sideways once its columns are as narrow as they go. The box is the page's part the
 * table shows in: a table scrolled sideways keeps both its edges.
 */
@Composable
private fun MarkdownTable(t: MdBlock.Table, style: MarkdownStyle, modifier: Modifier) {
    val p = colors
    val shape = Rounded(10.dp)
    val type = style.table.copy(fontFeatureSettings = tabular)
    val measurer = rememberTextMeasurer()
    val unwrapped = t.align.indices.filter { t.align[it] == 'r' }.toSet()
    val cells = t.head.map { it to true } + t.rows.flatten().map { it to false }
    val words = remember(t, type) { cells.map { (s, head) -> longestWord(measurer, s.text, if (head) type.semibold else type) } }
    BoxWithConstraints(modifier.fillMaxWidth()) {
        val page = constraints.maxWidth
        Box(Modifier.widthIn(max = maxWidth).clip(shape).border(0.5.dp, p.separator, shape).horizontalScroll(rememberScrollState())) {
            TableLayout(t.head.size, unwrapped, words, page) {
                cells.forEachIndexed { i, (s, head) ->
                    val c = i % t.head.size
                    val last = if (head) t.rows.isEmpty() else i / t.head.size == t.rows.size
                    Cell(s, t.align.getOrNull(c), head, last, type, style, p)
                }
            }
        }
    }
}

/**
 * A cell of a table: its ground, filling its place in the row with a hairline under it but in the last row; then its
 * words, which the table stands on the row's baseline (Latin and Chinese lines are set by different fonts here).
 */
@Composable
private fun Cell(s: Rich, align: Char?, head: Boolean, last: Boolean, type: TextStyle, style: MarkdownStyle, p: Palette) {
    Box(
        Modifier
            .then(if (head) Modifier.background(p.fill) else Modifier)
            .drawBehind { if (!last) drawRect(p.separator, Offset(0f, size.height - 0.5.dp.toPx()), size.copy(height = 0.5.dp.toPx())) },
    )
    RichText(
        s, prose(if (head) type.semibold else type, 2f), style,
        Modifier.padding(horizontal = 12.dp, vertical = 7.dp),
        align = when (align) {
            'r' -> TextAlign.End
            'c' -> TextAlign.Center
            else -> TextAlign.Start
        },
    )
}

private val cjk = Regex("[\\s\\u3000-\\u9FFF\\uAC00-\\uD7AF\\uFF00-\\uFFEF]+")

/** How wide a cell's longest word is in the table's type, with the cell's padding: a run of letters between spaces;
 * a Chinese character is where a line may break, so it counts for none. */
private fun longestWord(m: TextMeasurer, plain: String, type: TextStyle): Float {
    val widest = plain.split(cjk).filter { it.isNotEmpty() }.maxOfOrNull { m.measure(it, type, maxLines = 1).size.width.toFloat() } ?: 0f
    return widest
}

/**
 * A table's cells, a row at a time, laid out as a browser lays out the Mac's: each column as wide as its widest cell
 * when the table fits the page; else each narrowed, the most where there is most to wrap, but none under its floor;
 * past that, every column at its floor and the table scrolls. A row is as tall as its tallest cell.
 */
@Composable
private fun TableLayout(columns: Int, unwrapped: Set<Int>, words: List<Float>, page: Int, content: @Composable () -> Unit) {
    Layout(content) { parts, _ ->
        // Each cell is two parts: its ground, then its words.
        val grounds = parts.filterIndexed { i, _ -> i % 2 == 0 }
        val cells = parts.filterIndexed { i, _ -> i % 2 == 1 }
        val cols = max(columns, 1)
        val rows = cells.size / cols
        val pad = 24.dp.toPx()
        val most = FloatArray(cols)
        val word = FloatArray(cols)
        cells.forEachIndexed { i, cell ->
            most[i % cols] = max(most[i % cols], ceil(cell.maxIntrinsicWidth(Constraints.Infinity).toFloat()))
            word[i % cols] = max(word[i % cols], words.getOrElse(i) { 0f } + pad)
        }
        val least = FloatArray(cols) { c ->
            if (c in unwrapped) most[c] else min(most[c], max(NARROWEST.toPx(), min(word[c], WIDEST_WORD.toPx())))
        }
        val room = page - least.sum()
        val give = FloatArray(cols) { most[it] - least[it] }
        val wanted = give.sum()
        val widths = FloatArray(cols) { c -> if (room > 0 && wanted > 0) least[c] + give[c] * min(1f, room / wanted) else least[c] }
        // Whole pixels, each column's edge where the sum so far puts it.
        val edges = IntArray(cols + 1)
        var sum = 0f
        for (c in 0 until cols) {
            sum += widths[c]
            edges[c + 1] = ceil(sum - 0.01f).toInt()
        }
        val w = IntArray(cols) { edges[it + 1] - edges[it] }
        val texts = cells.mapIndexed { i, cell -> cell.measure(Constraints(minWidth = w[i % cols], maxWidth = w[i % cols])) }
        val base = IntArray(rows) { r -> (0 until cols).maxOf { c -> texts[r * cols + c][FirstBaseline].coerceAtLeast(0) } }
        fun drop(i: Int) = base[i / cols] - texts[i][FirstBaseline].coerceAtLeast(0)
        val heights = IntArray(rows) { r -> (0 until cols).maxOf { c -> drop(r * cols + c) + texts[r * cols + c].height } }
        val backs = grounds.mapIndexed { i, g -> g.measure(Constraints.fixed(w[i % cols], heights[i / cols])) }
        layout(edges[cols], heights.sum()) {
            var y = 0
            for (r in 0 until rows) {
                for (c in 0 until cols) {
                    val i = r * cols + c
                    backs[i].place(edges[c], y)
                    texts[i].place(edges[c], y + drop(i))
                }
                y += heights[r]
            }
        }
    }
}

// MARK: Fenced code

private class FencedAnalysis(
    val lang: String,
    val shell: Boolean,
    val secret: Boolean,
    val masked: String,
    val copyTarget: String,
    val hasHidden: Boolean,
    val runnablePlan: io.hermesh.sessions.RunnableShellPlan?,
)

private val fencedCache = object : LinkedHashMap<String, FencedAnalysis>(64, 0.75f, true) {
    override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, FencedAnalysis>?) = size > 160
}

private fun analyzeFenced(lang: String, text: String): FencedAnalysis = synchronized(fencedCache) {
    val key = "$lang\u0000$text"
    fencedCache[key]?.let { return it }
    val eff = effectiveCodeLang(lang, text)
    val secret = hasSecrets(text)
    FencedAnalysis(
        eff.lang, eff.shell, secret, if (secret) maskSecrets(text) else text,
        if (eff.shell) cleanShellCommand(text) else text, hiddenChars(text), io.hermesh.sessions.inspectRunnableShell(lang, text),
    ).also { fencedCache[key] = it }
}

/**
 * A fenced block, as on the Mac: the code as written, a Copy that leaves out a shell's prompts, and secrets masked
 * until shown.
 */
@Composable
fun FencedCode(text: String, lang: String, font: TextStyle, ground: Color, modifier: Modifier = Modifier) {
    val p = colors
    val context = LocalContext.current
    val actions = LocalSessionCodeActions.current
    val info = remember(lang, text) { analyzeFenced(lang, text) }
    var copied by remember { mutableStateOf(false) }
    var revealed by remember { mutableStateOf(false) }
    var confirming by remember { mutableStateOf(false) }
    val shown = if (info.secret && !revealed) info.masked else text
    val plan = if (!info.secret || revealed) info.runnablePlan else null
    val runState = CodeBlockRunStore.state(actions?.sessionID ?: "", text)
    val isRunning = runState?.status == InlineRunStatus.Running
    val shape = Rounded(10.dp)
    LaunchedEffect(copied) {
        if (copied) {
            delay(1500)
            copied = false
        }
    }
    Column(
        modifier
            .fillMaxWidth()
            .clip(shape)
            .background(ground)
            .border(if (isRunning) 1.dp else 0.5.dp, if (isRunning) p.accent.copy(alpha = 0.45f) else p.separator, shape)
            .testTag("code-block"),
    ) {
        Styled(Type.caption, p.secondaryLabel) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .height(30.dp)
                    .drawBehind { drawRect(p.separator, Offset(0f, size.height - 0.5.dp.toPx()), size.copy(height = 0.5.dp.toPx())) }
                    .padding(start = 12.dp),
                horizontalArrangement = Arrangement.spacedBy(5.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                if (info.lang.isNotEmpty()) {
                    if (info.shell) Sym("terminal", size = 12.dp)
                    T(info.lang, style = Type.caption.monospaced, maxLines = 1)
                }
                if (info.hasHidden) {
                    Row(horizontalArrangement = Arrangement.spacedBy(3.dp), verticalAlignment = Alignment.CenterVertically) {
                        Sym("exclamationmark.triangle.fill", size = 10.dp, color = p.orange)
                        T(L("Hidden characters"), style = Type.caption2.copy(fontWeight = FontWeight.Medium), color = p.orange, maxLines = 1)
                    }
                }
                Spacer(Modifier.weight(1f).widthIn(min = 6.dp))
                if (info.secret) {
                    Box(
                        Modifier.fillMaxHeight().tap(id = "code-secret-toggle", label = L(if (revealed) "Hide Secrets" else "Reveal Masked Secrets")) { revealed = !revealed }
                            .padding(horizontal = 8.dp),
                        contentAlignment = Alignment.Center,
                    ) { Sym(if (revealed) "eye.slash" else "eye", size = 14.dp) }
                }
                if (actions != null && isRunning) {
                    Row(
                        Modifier.fillMaxHeight().tap(id = "code-stop") { CodeBlockRunStore.stop(actions.sessionID, text) }.padding(horizontal = 8.dp),
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Sym("stop.fill", size = 12.dp, color = p.red)
                        T(L("Stop"), color = p.red)
                    }
                } else if (actions != null && plan != null) {
                    val (symbol, title, tint) = when {
                        runState != null -> Triple("arrow.clockwise", L("Rerun"), p.secondaryLabel)
                        plan.destructive -> Triple("play.fill", L("Run…"), p.orange)
                        else -> Triple("play.fill", L("Run"), p.green)
                    }
                    Row(
                        Modifier.fillMaxHeight()
                            .tap(id = "code-run", label = L(if (runState != null) "Rerun" else "Run")) {
                                if (plan.destructive) {
                                    confirming = true
                                } else {
                                    confirming = false
                                    CodeBlockRunStore.start(actions, text, plan.command)
                                }
                            }
                            .padding(horizontal = 8.dp),
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Sym(symbol, size = 12.dp, color = tint)
                        T(title, color = tint)
                    }
                }
                Row(
                    Modifier
                        .fillMaxHeight()
                        .tap(id = "code-copy", label = if (copied) L("Copied") else L(if (info.shell) "Copy Command" else "Copy Code")) {
                            (context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager).setPrimaryClip(ClipData.newPlainText("Hermesh", info.copyTarget))
                            copied = true
                        }
                        .padding(horizontal = 10.dp),
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Sym(if (copied) "checkmark" else "doc.on.doc", size = 12.dp)
                    T(L("Copy"))
                }
            }
        }
        SelectionContainer {
            Box(Modifier.horizontalScroll(rememberScrollState())) {
                CodeText(shown, info.lang, prose(font, 4f), Modifier.padding(horizontal = 12.dp, vertical = 10.dp))
            }
        }
        if (confirming && actions != null && plan != null) {
            Box(Modifier.fillMaxWidth().height(0.5.dp).background(p.separator))
            Styled(Type.caption, p.label) {
                Column(
                    Modifier.fillMaxWidth().background(p.orange.copy(alpha = 0.08f)).padding(horizontal = 12.dp, vertical = 9.dp).testTag("code-confirm-bar"),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        Sym("exclamationmark.triangle.fill", size = 12.dp, modifier = Modifier.padding(top = 2.dp), color = p.orange)
                        T(L("This script contains destructive operations. Run it in the current workspace?"))
                    }
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp, Alignment.End)) {
                        T(L("Cancel"), Modifier.tap(id = "code-confirm-cancel") { confirming = false }, color = p.secondaryLabel)
                        T(
                            L("Run Anyway"),
                            Modifier.tap(id = "code-confirm-run") {
                                confirming = false
                                CodeBlockRunStore.start(actions, text, plan.command)
                            },
                            style = Type.caption.copy(fontWeight = FontWeight.SemiBold), color = p.orange,
                        )
                    }
                }
            }
        }
        if (runState != null && actions != null) InlineTerminalDrawer(runState, actions, text)
    }
}

/**
 * Code in the Mac app's colours, light or dark with the app (Highlighter). Plain until its language has loaded; while
 * a draft grows, what was coloured stays and the rest follows plain until its turn.
 */
@Composable
internal fun CodeText(source: String, lang: String, type: TextStyle, modifier: Modifier, maxLines: Int = Int.MAX_VALUE) {
    val text = remember(source) { expandTabs(source) }
    val dark = colors.dark
    var colored by remember(lang) { mutableStateOf(Highlighter.cached(text, lang)?.let { text to it }) }
    if (lang.isNotEmpty()) {
        LaunchedEffect(lang, text) {
            if (colored?.first == text) return@LaunchedEffect
            delay(80) // a draft grows many times a second
            Highlighter.lines(text, lang)?.let { colored = text to it }
        }
    }
    val shown = remember(text, lang, colored, dark) {
        val c = colored
        if (c == null || !text.startsWith(c.first)) {
            AnnotatedString(text)
        } else {
            val base = Highlighter.text(c.first, lang, c.second, dark)
            if (text.length == c.first.length) base else base + AnnotatedString(text.substring(c.first.length))
        }
    }
    T(shown, modifier, style = type, maxLines = maxLines, overflow = if (maxLines == Int.MAX_VALUE) androidx.compose.ui.text.style.TextOverflow.Clip else androidx.compose.ui.text.style.TextOverflow.Ellipsis)
}
