package io.hermesh.android.session

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.hermesh.android.LocalModel
import io.hermesh.android.downloadBlob
import io.hermesh.android.ui.Delayed
import io.hermesh.android.ui.Palette
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Styled
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.shimmer
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.TerminalAnsiColor
import io.hermesh.sessions.TerminalDiffKind
import io.hermesh.sessions.ToolItem
import io.hermesh.sessions.WorkspaceRow
import io.hermesh.sessions.parseTerminalLines
import io.hermesh.sessions.partialInput
import io.hermesh.sessions.partialOutput
import io.hermesh.sessions.stepSummary
import io.hermesh.sessions.stripTerminalEscapes
import io.hermesh.sessions.toolObject
import io.hermesh.sessions.toolSummary
import io.hermesh.sessions.toolVerb
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/** Tool calls in a row as one grey line ("Read 3 files · Ran 1 command"), opened to a hairline card with a row for
 * each; folded until the owner opens it, as on the Mac. */
@Composable
fun ToolGroup(calls: List<ToolItem>, sessionID: String) {
    ToolFold(stepSummary(calls), calls.any { it.running }, calls.map { it.seq }) { seq ->
        calls.firstOrNull { it.seq == seq }?.let { ToolRow(it, sessionID, inCard = true) }
    }
}

/**
 * Steps in a row as one grey line (summary), opened to a hairline card with a row for each (row, in the card's size);
 * folded until the owner opens it. A session's tool calls, and a sub-agent's thoughts and calls, are shown so.
 */
@Composable
fun <ID : Any> ToolFold(summary: String, running: Boolean, ids: List<ID>, row: @Composable (ID) -> Unit) {
    var open by remember { mutableStateOf(false) }
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Styled(Type.subheadline, colors.secondaryLabel) {
            Row(
                Modifier
                    .tap(id = "tool-steps-summary") { open = !open }
                    .semantics { stateDescription = if (open) L("Expanded") else L("Collapsed") },
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                T(summary, Modifier.weight(1f, fill = false).shimmer(running), maxLines = 1)
                Caret(open)
            }
        }
        AnimatedVisibility(open, enter = fadeIn(tween(250)), exit = fadeOut(tween(150))) { StepsCard(ids, running, row) }
    }
}

/** What a step in an opened card calls to bring itself (its output, just opened) into view in the card. */
val LocalRevealStep = compositionLocalOf<(() -> Unit)?> { null }

/**
 * An opened group's card: a row per step. Past seven and a half rows it stops growing and scrolls inside (the half row
 * says there is more), laying out only the rows near what is in sight, so a turn of hundreds of steps opens at once. It
 * opens at the newest step and, while the turn runs, stays there as steps come, until the owner scrolls up or opens a
 * step; then a small arrow takes them back. Where there is more above or below, that edge fades into the page.
 */
@Composable
private fun <ID : Any> StepsCard(ids: List<ID>, running: Boolean, row: @Composable (ID) -> Unit) {
    val p = colors
    // Seven and a half rows of a step's line, growing with the text.
    val cap = with(LocalDensity.current) { (238f * fontScale).dp }
    val list = rememberLazyListState(initialFirstVisibleItemIndex = (ids.size - 1).coerceAtLeast(0))
    val scope = rememberCoroutineScope()
    var follow by remember { mutableStateOf(true) }
    val moreAbove by remember { derivedStateOf { list.canScrollBackward } }
    val moreBelow by remember { derivedStateOf { list.canScrollForward } }
    // At the newest step it follows again; scrolled up from it by the owner, it stays where they leave it.
    LaunchedEffect(list) {
        snapshotFlow { list.isScrollInProgress to list.canScrollForward }.collect { (dragging, below) ->
            if (!below) follow = true else if (dragging) follow = false
        }
    }
    LaunchedEffect(ids.size) { if (running && follow && ids.isNotEmpty()) list.scrollToItem(ids.size - 1, Int.MAX_VALUE) }
    val shape = Rounded(10.dp)
    Box(Modifier.fillMaxWidth().clip(shape).border(1.dp, p.separator, shape).testTag("tool-steps")) {
        LazyColumn(Modifier.fillMaxWidth().heightIn(max = cap), state = list) {
            itemsIndexed(ids, key = { _, id -> id }) { i, id ->
                Box(Modifier.drawWithContent {
                    drawContent()
                    if (i > 0) drawRect(p.separator, size = size.copy(height = 0.5.dp.toPx()))
                }) {
                    CompositionLocalProvider(LocalRevealStep provides {
                        follow = false
                        scope.launch { list.animateScrollToItem(i) }
                    }) { row(id) }
                }
            }
        }
        Edge(top = true, shown = moreAbove, height = 22, Modifier.align(Alignment.TopCenter))
        Edge(top = false, shown = moreBelow, height = 28, Modifier.align(Alignment.BottomCenter))
        AnimatedVisibility(running && !follow && moreBelow, Modifier.align(Alignment.BottomEnd).padding(8.dp), enter = fadeIn(tween(180)), exit = fadeOut(tween(180))) {
            Box(
                Modifier.size(30.dp).glass(CircleShape).tap(id = "steps-to-end", label = L("Back to the Bottom")) {
                    follow = true
                    scope.launch { list.animateScrollToItem((ids.size - 1).coerceAtLeast(0), Int.MAX_VALUE) }
                },
                contentAlignment = Alignment.Center,
            ) { Sym("arrow.down", 13.dp) }
        }
    }
}

/** An edge fading into the page where there is more past it. */
@Composable
private fun Edge(top: Boolean, shown: Boolean, height: Int, modifier: Modifier) {
    val ground = colors.background
    val a by animateFloatAsState(if (shown) 1f else 0f, tween(150), label = "edge")
    Box(
        modifier.fillMaxWidth().height(height.dp).clearAndSetSemantics {}.background(
            Brush.verticalGradient(if (top) listOf(ground.copy(alpha = a), ground.copy(alpha = 0f)) else listOf(ground.copy(alpha = 0f), ground.copy(alpha = a))),
        ),
    )
}

/**
 * One tool call: what it did, and its input and output when opened, read whole then when the conversation holds only
 * their start. Folded until opened, failed ones too; the one running shimmers. A command reads as code.
 */
@Composable
fun ToolRow(item: ToolItem, sessionID: String, inCard: Boolean = false) {
    val model = LocalModel.current
    var open by remember { mutableStateOf(false) }
    var wholeIn by remember { mutableStateOf<ToolOutput?>(null) }
    var whole by remember { mutableStateOf<ToolOutput?>(null) }
    val call = item.call
    val denied = call.decision == "deny"
    val failed = denied || item.result?.isError == true
    val partialIn = partialInput(call)
    val partial = item.result?.let(::partialOutput) ?: false
    val inKey = "$sessionID/in/${call.callId}"
    val key = "$sessionID/${call.callId}"
    val doneIn = wholeIn ?: ToolOutputs.read[inKey]?.let { ToolOutput(it, done = true, failed = false) }
    val done = whole ?: ToolOutputs.read[key]?.let { ToolOutput(it, done = true, failed = false) }
    val readingIn = open && partialIn && doneIn?.done != true && doneIn?.failed != true
    val reading = open && partial && done?.done != true && done?.failed != true
    val cantRead = L("… (the rest can’t be read now)")

    val inputText = run {
        val text = if (partialIn) doneIn?.text?.takeIf { it.isNotEmpty() } ?: call.input else call.input
        if (text.isEmpty()) {
            if (doneIn?.failed == true) cantRead else ""
        } else {
            val note = if (doneIn?.failed == true) cantRead else if (!partialIn && call.inputTruncated) L("… (truncated)") else ""
            if (note.isEmpty()) text else "$text\n$note"
        }
    }
    // What opens under the row: why it was denied, or the output (with a note when the rest can't be read).
    val output = run {
        if (denied) return@run call.reason
        val r = item.result ?: return@run ""
        val text = if (partial) done?.text?.takeIf { it.isNotEmpty() } ?: r.summary else r.summary
        if (text.isEmpty()) {
            if (done?.failed == true) cantRead else ""
        } else {
            // A machine from before whole outputs kept only their start.
            val note = if (done?.failed == true) cantRead else if (!partial && r.truncated) L("… (truncated)") else ""
            if (note.isEmpty()) text else "$text\n$note"
        }
    }
    ToolLine(
        toolVerb(call, item.running), toolSummary(toolObject(call), sessionID), call.kind == "shell", item.running,
        loadingBody = readingIn || reading, failed = failed, input = inputText, output = output,
        hasDeferredBody = partialIn || (!denied && partial), inCard = inCard, open = open, setOpen = { open = it },
    )
    LaunchedEffect(open) {
        if (!open) return@LaunchedEffect
        val api = model.api ?: return@LaunchedEffect
        launch {
            val sha = call.inputBlobSha256
            if (partialIn && sha.isNotEmpty() && doneIn?.done != true && doneIn?.failed != true) {
                wholeIn = runCatching { String(api.downloadBlob(sessionID, sha), Charsets.UTF_8) }
                    .onSuccess { ToolOutputs.keep(inKey, it) }
                    .fold({ ToolOutput(it, done = true, failed = false) }, { ToolOutput("", done = false, failed = true) })
            }
        }
        launch {
            val r = item.result
            if (partial && r != null && r.blobSha256.isNotEmpty() && done?.done != true && done?.failed != true) {
                whole = runCatching { String(api.downloadBlob(sessionID, r.blobSha256), Charsets.UTF_8) }
                    .onSuccess { ToolOutputs.keep(key, it) }
                    .fold({ ToolOutput(it, done = true, failed = false) }, { ToolOutput("", done = false, failed = true) })
            }
        }
    }
}

/**
 * A step on its line: its verb, what it acted on (a command as code), and what it took and gave when opened (input and
 * output; nothing to open without either). The one at work shimmers; a failed one is red. In an opened group's card
 * (inCard): a size down, its output on the card's ground.
 */
@Composable
fun ToolLine(
    verb: String,
    obj: String,
    shell: Boolean,
    running: Boolean,
    loadingBody: Boolean = false,
    failed: Boolean,
    input: String = "",
    output: String,
    hasDeferredBody: Boolean = false,
    inCard: Boolean = false,
    open: Boolean,
    setOpen: (Boolean) -> Unit,
) {
    val p = colors
    val reveal = LocalRevealStep.current
    val scope = rememberCoroutineScope()
    val expandable = input.isNotEmpty() || output.isNotEmpty() || hasDeferredBody
    val type = if (inCard) Type.footnote else Type.subheadline
    Column {
        Row(
            Modifier
                .then(if (inCard) Modifier.fillMaxWidth() else Modifier)
                .background(if (inCard && open) p.fill else Color.Transparent)
                .tap(enabled = expandable) {
                    setOpen(!open)
                    // In a card that scrolls: the output just opened comes into view once it has opened.
                    if (!open && reveal != null) scope.launch { delay(300); reveal() }
                }
                .semantics { if (expandable) stateDescription = if (open) L("Expanded") else L("Collapsed") }
                .padding(vertical = if (inCard) 8.dp else 2.dp, horizontal = if (inCard) 13.dp else 0.dp),
            horizontalArrangement = Arrangement.spacedBy(5.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            T(verb, Modifier.shimmer(running && !failed), style = type, color = if (failed) p.red else p.secondaryLabel, maxLines = 1)
            if (shell) {
                CodeText(obj, "bash", (if (inCard) Type.caption else Type.footnote).monospaced, Modifier.weight(1f, fill = false).alpha(0.9f), maxLines = 1)
            } else {
                T(obj, Modifier.weight(1f, fill = false), style = type, color = p.secondaryLabel, maxLines = 1)
            }
            if (expandable) Caret(open)
        }
        if (open && expandable) {
            // In a card, less high: one output does not fill the card.
            OutputText(
                input, output, running || loadingBody, maxHeight = if (inCard) 160 else 320,
                Modifier
                    .padding(top = if (inCard) 0.dp else 4.dp, bottom = if (inCard) 0.dp else 6.dp)
                    .fillMaxWidth()
                    .background(if (inCard) p.fill else p.code, Rounded(if (inCard) 0.dp else 8.dp))
                    .padding(start = if (inCard) 13.dp else 10.dp, end = if (inCard) 13.dp else 10.dp, top = if (inCard) 0.dp else 8.dp, bottom = if (inCard) 10.dp else 8.dp)
                    .testTag("tool-output"),
            )
        }
    }
}

/**
 * Where the session works, set up by its first turn (WorkspaceRow): a line of its own, as a step's, with the branch as
 * code; opened, how, the branch, its base and the folder, or why it failed. A step under 400 ms shows by its result.
 */
@Composable
fun WorkspaceLine(row: WorkspaceRow) {
    if (row.state == WorkspaceRow.State.Running) Delayed(true) { WorkspaceLineBody(row) } else WorkspaceLineBody(row)
}

@Composable
private fun WorkspaceLineBody(row: WorkspaceRow) {
    val p = colors
    var open by remember { mutableStateOf(false) }
    val (text, code) = row.title
    val failed = row.state == WorkspaceRow.State.Failed
    val running = row.state == WorkspaceRow.State.Running
    Column {
        Row(
            Modifier
                .tap(enabled = !running, id = "thread-workspace") { open = !open }
                .semantics { if (!running) stateDescription = if (open) L("Expanded") else L("Collapsed") }
                .padding(vertical = 2.dp),
            horizontalArrangement = Arrangement.spacedBy(5.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym(if (failed) "exclamationmark.triangle" else "arrow.triangle.branch", 13.dp, color = if (failed) p.red else p.tertiaryLabel)
            T(text, Modifier.shimmer(running), style = Type.subheadline, color = if (failed) p.red else p.secondaryLabel, maxLines = 1)
            if (code.isNotEmpty()) {
                T(code, Modifier.weight(1f, fill = false), style = Type.footnote.monospaced, color = p.secondaryLabel, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
            }
            if (!running) Caret(open)
        }
        if (open) {
            SelectionContainer {
                Column(
                    Modifier
                        .padding(top = 4.dp, bottom = 6.dp)
                        .fillMaxWidth()
                        .background(p.fill, Rounded(12.dp))
                        .padding(horizontal = 12.dp, vertical = 9.dp)
                        .testTag("thread-workspace-details"),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    WorkspaceDetails(row.details)
                }
            }
        }
    }
}

/** The details as a grid: each label in the first column, as wide as the widest, its value beside it. */
@Composable
private fun WorkspaceDetails(details: List<Pair<String, String>>) {
    val p = colors
    androidx.compose.ui.layout.Layout(
        content = {
            for ((label, value) in details) {
                T(label, style = Type.caption, color = p.tertiaryLabel)
                T(value, style = Type.caption.monospaced, color = p.secondaryLabel)
            }
        },
    ) { measurables, constraints ->
        val gap = 12.dp.roundToPx()
        val vgap = 4.dp.roundToPx()
        val loose = constraints.copy(minWidth = 0, minHeight = 0)
        val labels = measurables.filterIndexed { i, _ -> i % 2 == 0 }.map { it.measure(loose) }
        val col = labels.maxOfOrNull { it.width } ?: 0
        val values = measurables.filterIndexed { i, _ -> i % 2 == 1 }.map { it.measure(loose.copy(maxWidth = (constraints.maxWidth - col - gap).coerceAtLeast(0))) }
        val heights = labels.indices.map { maxOf(labels[it].height, values[it].height) }
        val h = heights.sum() + vgap * (heights.size - 1).coerceAtLeast(0)
        layout(constraints.maxWidth, h) {
            var y = 0
            for (i in labels.indices) {
                labels[i].place(0, y)
                values[i].place(col + gap, y)
                y += heights[i] + vgap
            }
        }
    }
}

data class ToolOutput(val text: String, val done: Boolean, val failed: Boolean)

/** Whole outputs read lately, so a row opened again shows at once. */
object ToolOutputs {
    val read = HashMap<String, String>()
    private val order = ArrayList<String>()

    fun keep(key: String, text: String) {
        order.remove(key)
        order.add(key)
        read[key] = text
        if (order.size > 20) read.remove(order.removeAt(0))
    }
}

/** The small caret after a foldable line: pointing right while folded, down once open. */
@Composable
fun Caret(open: Boolean) {
    Sym("chevron.down", 9.dp, Modifier.rotate(if (open) 0f else -90f).clearAndSetSemantics {}, color = colors.tertiaryLabel)
}

/**
 * A tool's input and output: the code face, grey (with ANSI SGR and unified diff colours when present), wrapping,
 * selectable, at most maxHeight high and scrolling inside.
 */
@Composable
fun OutputText(input: String, text: String, running: Boolean, maxHeight: Int, modifier: Modifier = Modifier) {
    val p = colors
    val shown = remember(input, text, running, p) {
        val empty = SpanStyle(fontSize = 12.sp, color = p.tertiaryLabel)
        if (input.isEmpty()) {
            if (text.isEmpty() && running) AnnotatedString(L("Waiting for output…"), empty) else terminalText(text, p)
        } else {
            buildAnnotatedString {
                val label = SpanStyle(fontSize = 11.sp, fontWeight = FontWeight.Medium, color = p.tertiaryLabel)
                withStyle(label) { append(L("Input") + "\n") }
                append(terminalText(input, p))
                withStyle(label) { append("\n\n" + L("Output") + "\n") }
                if (text.isNotEmpty()) append(terminalText(text, p)) else withStyle(empty) { append(if (running) L("Waiting for output…") else L("(no output)")) }
            }
        }
    }
    Box(modifier.heightIn(max = maxHeight.dp)) {
        SelectionContainer {
            T(shown, Modifier.verticalScroll(rememberScrollState()), style = Type.caption.copy(lineHeight = 17.sp))
        }
    }
}

/** Terminal output in the app's colours: ANSI SGR runs and unified diff lines, the code face at 12 points. */
fun terminalText(raw: String, p: Palette, default: Color = p.secondaryLabel): AnnotatedString {
    val base = SpanStyle(fontFamily = FontFamily.Monospace, fontSize = 12.sp, color = default)
    if (raw.toByteArray().size > 32_768) return AnnotatedString(stripTerminalEscapes(raw), base)
    return buildAnnotatedString {
        parseTerminalLines(raw).forEachIndexed { i, line ->
            if (i > 0) withStyle(base) { append("\n") }
            var diffFg: Color? = null
            var diffBg: Color? = null
            when (line.diff) {
                TerminalDiffKind.Add -> ansiColor(TerminalAnsiColor.Green, p).let { diffFg = it; diffBg = it.copy(alpha = if (p.dark) 0.12f else 0.08f) }
                TerminalDiffKind.Del -> ansiColor(TerminalAnsiColor.Red, p).let { diffFg = it; diffBg = it.copy(alpha = if (p.dark) 0.12f else 0.08f) }
                TerminalDiffKind.Hunk -> diffFg = ansiColor(TerminalAnsiColor.Cyan, p)
                TerminalDiffKind.Meta -> diffFg = p.tertiaryLabel
                null -> {}
            }
            for (sp in line.spans) {
                val st = sp.style
                var fg = st?.color?.let { ansiColor(it, p) } ?: diffFg ?: default
                if (st?.dim == true) fg = fg.copy(alpha = fg.alpha * 0.6f)
                withStyle(
                    base.copy(
                        color = fg,
                        fontWeight = if (st?.bold == true) FontWeight.SemiBold else null,
                        fontStyle = if (st?.italic == true) FontStyle.Italic else null,
                        textDecoration = if (st?.underline == true) TextDecoration.Underline else null,
                        background = diffBg ?: Color.Unspecified,
                    ),
                ) { append(sp.text) }
            }
        }
    }
}

/** An ANSI colour as the app draws it (the Mac's terminal palette). */
fun ansiColor(c: TerminalAnsiColor, p: Palette): Color {
    val d = p.dark
    return when (c) {
        TerminalAnsiColor.Gray -> p.secondaryLabel
        TerminalAnsiColor.Red -> if (d) Color(0xFFF87171) else Color(0xFFDC2626)
        TerminalAnsiColor.Green -> if (d) Color(0xFF4ADE80) else Color(0xFF16A34A)
        TerminalAnsiColor.Yellow -> if (d) Color(0xFFFBBF24) else Color(0xFFCA8A04)
        TerminalAnsiColor.Blue -> if (d) Color(0xFF60A5FA) else Color(0xFF2563EB)
        TerminalAnsiColor.Magenta -> if (d) Color(0xFFC084FC) else Color(0xFF9333EA)
        TerminalAnsiColor.Cyan -> if (d) Color(0xFF22D3EE) else Color(0xFF0891B2)
        TerminalAnsiColor.Fg -> p.label
        is TerminalAnsiColor.Rgb -> Color(c.r, c.g, c.b)
    }
}
