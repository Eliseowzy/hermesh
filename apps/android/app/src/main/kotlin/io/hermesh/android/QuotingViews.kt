package io.hermesh.android

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.contextmenu.builder.item
import androidx.compose.foundation.text.contextmenu.data.TextContextMenuItem
import androidx.compose.foundation.text.contextmenu.data.TextContextMenuKeys
import androidx.compose.foundation.text.contextmenu.modifier.appendTextContextMenuComponents
import androidx.compose.foundation.text.contextmenu.modifier.filterTextContextMenuComponents
import androidx.compose.foundation.text.selection.LocalTextSelectionColors
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.text.selection.TextSelectionColors
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.ClipEntry
import androidx.compose.ui.platform.Clipboard
import androidx.compose.ui.platform.LocalClipboard
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.SheetBar
import io.hermesh.android.ui.SheetHeight
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import kotlinx.coroutines.delay

// The views of quoting (docs/message-select-reply.md, iOS's Quoting.swift): Reply and 标记 on words selected in place,
// what the next message quotes above the composer, and 标记's sheet.

// MARK: Selecting in place

/** Something done to a whole message from its selection's menu (iOS's 整条消息 ›, flat in Android's toolbar). */
class MessageAction(val title: String, val run: () -> Unit)

private class SelectionMenu {
    var copy: TextContextMenuItem? = null
    var selectAll: TextContextMenuItem? = null

    /** Takes the next copy's words instead of the clipboard. */
    var capture: ((String) -> Unit)? = null
}

/** The selection's copy goes here: to the system's clipboard, or to Reply or 标记 when they asked for the words. */
private class CapturingClipboard(private val real: Clipboard, private val menu: SelectionMenu) : Clipboard {
    override suspend fun getClipEntry(): ClipEntry? = real.getClipEntry()

    override suspend fun setClipEntry(clipEntry: ClipEntry?) {
        val take = menu.capture
        if (take == null) {
            real.setClipEntry(clipEntry)
            return
        }
        menu.capture = null
        take(clipEntry?.clipData?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.text?.toString() ?: "")
    }

    override val nativeClipboard get() = real.nativeClipboard
}

/** The letters and figures of a message, as its words show: Markdown's marks and links' addresses left out. */
private fun shownLetters(s: String): String =
    s.replace(Regex("\\]\\([^)]*\\)"), "").filter { it.isLetterOrDigit() }

private enum class QuoteMenuKey { Reply, Mark, Aside, Copy, SelectAll }

/**
 * Words selectable where they are, the selection's menu as iOS's edit menu: Reply and 标记 (where given) on the
 * selected words, Copy, Select All, then what is done to the whole message. whole: the message as written, to tell a
 * selection of all of it from part of it. tint: the handles' and the selection's color where not the app's (white on
 * the owner's bubble, as iOS's).
 */
@Composable
fun QuotingSelection(
    whole: String,
    reply: ((words: String, partial: Boolean) -> Unit)?,
    mark: ((words: String, partial: Boolean) -> Unit)?,
    /** 旁问: asks about the words in the session's side chat. */
    aside: ((words: String, partial: Boolean) -> Unit)? = null,
    message: List<MessageAction> = emptyList(),
    tint: Color? = null,
    content: @Composable () -> Unit,
) {
    val real = LocalClipboard.current
    val menu = remember { SelectionMenu() }
    val clipboard = remember(real) { CapturingClipboard(real, menu) }
    val letters = remember(whole) { shownLetters(whole) }
    fun take(act: (String, Boolean) -> Unit, session: androidx.compose.foundation.text.contextmenu.data.TextContextMenuSession) {
        val copy = menu.copy ?: return
        menu.capture = { words -> if (words.isNotBlank()) act(words.trim(), shownLetters(words) != letters) }
        copy.onClick(session)
        session.close()
    }
    val selectionColors = tint?.let { TextSelectionColors(it, it.copy(alpha = 0.35f)) } ?: LocalTextSelectionColors.current
    CompositionLocalProvider(LocalClipboard provides clipboard, LocalTextSelectionColors provides selectionColors) {
        SelectionContainer(
            Modifier
                .filterTextContextMenuComponents { c ->
                    val item = c as? TextContextMenuItem ?: return@filterTextContextMenuComponents true
                    when (item.key) {
                        TextContextMenuKeys.CopyKey -> {
                            menu.copy = item
                            false
                        }
                        TextContextMenuKeys.SelectAllKey -> {
                            menu.selectAll = item
                            false
                        }
                        else -> true
                    }
                }
                .appendTextContextMenuComponents {
                    if (reply != null) item(QuoteMenuKey.Reply, L("Reply")) { take(reply, this) }
                    if (mark != null) item(QuoteMenuKey.Mark, L("Mark")) { take(mark, this) }
                    if (aside != null) item(QuoteMenuKey.Aside, L("Ask Aside")) { take(aside, this) }
                    item(QuoteMenuKey.Copy, L("Copy")) {
                        menu.copy?.onClick?.invoke(this)
                        close()
                    }
                    item(QuoteMenuKey.SelectAll, L("Select All")) { menu.selectAll?.onClick?.invoke(this) }
                    for ((i, a) in message.withIndex()) {
                        item("message-$i", a.title) {
                            close()
                            a.run()
                        }
                    }
                },
        ) { content() }
    }
}

// MARK: Above the composer

/** The words a quote's card shows, cut as the core cuts them. */
private fun quoteLine(s: String) = s.replace("\n", " ")

/**
 * What the next message quotes, above its words: one reply as a reply's bar; marks, or more than one, as a line that
 * opens into their list. wholeAsReply: a whole message is pointed at (Her), not quoted (a coding session).
 */
@Composable
fun QuotesAbove(
    quotes: List<QuoteDraft>,
    setQuotes: (List<QuoteDraft>) -> Unit,
    name: String,
    wholeAsReply: Boolean = true,
    /** Said over a lone quote in place of whose words they are. */
    head: String? = null,
    barID: String = "quote-bar",
    cancelID: String = "quote-remove",
    edit: (QuoteDraft) -> Unit,
) {
    var open by remember { mutableStateOf(false) }
    LaunchedEffect(quotes.size) { if (quotes.size < 2 && quotes.none { it.mark }) open = false }
    if (quotes.isEmpty()) return
    val single = quotes.first().takeIf { !quotesAreMarks(quotes) }
    AnimatedContent(Triple(single != null, open, quotes.size), transitionSpec = { fadeIn(tween(200)) togetherWith fadeOut(tween(150)) }, label = "quotes") { (isReply, isOpen, _) ->
        when {
            isReply && single != null -> ReplyBar(single, name, wholeAsReply, head, barID, cancelID) { setQuotes(emptyList()) }
            isOpen -> QuoteList(quotes, name, { open = false }, edit) { q -> setQuotes(quotes.filter { it.id != q.id }) }
            else -> QuoteLine(quotes) { open = true }
        }
    }
}

@Composable
private fun ReplyBar(q: QuoteDraft, name: String, wholeAsReply: Boolean, said: String?, barID: String, cancelID: String, cancel: () -> Unit) {
    val p = colors
    val whole = !q.partial && wholeAsReply
    val head = said ?: when {
        q.side -> L("From the side chat")
        whole && !q.own -> L("Replying to %@", name)
        whole -> L("Replying to Your Message")
        !q.own && q.partial -> L("Quoting Part of %@’s Message", name)
        q.own && q.partial -> L("Quoting Part of Your Message")
        !q.own -> L("Quoting %@’s Message", name)
        else -> L("Quoting your own message")
    }
    Row(
        Modifier.fillMaxWidth().height(IntrinsicSize.Min).padding(start = 10.dp, top = 4.dp).testTag(barID),
        horizontalArrangement = Arrangement.spacedBy(9.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (!whole) Box(Modifier.width(3.dp).fillMaxHeight().background(p.accent, Rounded(1.5.dp)))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
            Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                if (whole) Sym("arrowshape.turn.up.left", 12.dp, color = p.accent)
                T(head, style = Type.footnote.semibold, color = p.accent, maxLines = 1)
            }
            if (whole) {
                T(quoteLine(q.text), style = Type.subheadline, color = p.secondaryLabel, maxLines = 1)
            } else {
                T("“${q.text}”", style = Type.subheadline, color = p.label, maxLines = 2)
            }
        }
        RemoveButton(L("Cancel Reply"), cancelID, cancel)
    }
}

@Composable
private fun QuoteLine(quotes: List<QuoteDraft>, open: () -> Unit) {
    val p = colors
    val last = quotes.last()
    Row(
        Modifier.fillMaxWidth().height(IntrinsicSize.Min).tap(id = "quote-tray", onClick = open).padding(start = 10.dp, top = 4.dp),
        horizontalArrangement = Arrangement.spacedBy(9.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.width(3.dp).fillMaxHeight().background(p.markLine, Rounded(1.5.dp)))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
            Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                Sym("highlighter", 12.dp, color = p.markLine)
                T(L("%lld Marked", quotes.size), style = Type.footnote.semibold, color = p.label, maxLines = 1)
            }
            T(last.note.ifEmpty { "“${quoteLine(last.text)}”" }, style = Type.subheadline, color = p.secondaryLabel, maxLines = 1)
        }
        Box(Modifier.size(36.dp), contentAlignment = Alignment.Center) { Sym("chevron.up", 12.dp, color = p.secondaryLabel) }
    }
}

@Composable
private fun QuoteList(quotes: List<QuoteDraft>, name: String, collapse: () -> Unit, edit: (QuoteDraft) -> Unit, remove: (QuoteDraft) -> Unit) {
    val p = colors
    Column(Modifier.fillMaxWidth().testTag("quote-tray-list")) {
        Row(Modifier.fillMaxWidth().padding(start = 12.dp, end = 12.dp, top = 8.dp, bottom = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            T(L("%lld Marked · Sent with This Message", quotes.size), Modifier.weight(1f), style = Type.footnote.semibold, color = p.secondaryLabel)
            T(L("Collapse"), Modifier.tap(id = "quote-tray-collapse", onClick = collapse), style = Type.subheadline.semibold, color = p.accent)
        }
        Column(Modifier.heightIn(max = 268.dp).verticalScroll(rememberScrollState())) {
            for (q in quotes) {
                Row(
                    Modifier.fillMaxWidth().height(IntrinsicSize.Min).padding(start = 12.dp, top = 7.dp, bottom = 7.dp).testTag("quote-tray-item"),
                    horizontalArrangement = Arrangement.spacedBy(9.dp),
                ) {
                    Box(Modifier.width(3.dp).fillMaxHeight().background(if (q.mark) p.markLine else p.accent, Rounded(1.5.dp)))
                    Column(Modifier.weight(1f).tap { edit(q) }, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        T(whose(q, name), style = Type.caption, color = p.secondaryLabel)
                        T("“${q.text}”", style = Type.subheadline, color = p.label, maxLines = 2)
                        if (q.note.isEmpty()) {
                            T(L("Add a Line"), style = Type.subheadline, color = p.accent)
                        } else {
                            T(q.note, style = Type.subheadline, color = p.secondaryLabel)
                        }
                    }
                    RemoveButton(L("Remove"), "quote-remove") { remove(q) }
                }
                if (q.id != quotes.last().id) Box(Modifier.padding(start = 24.dp).fillMaxWidth().height(0.5.dp).background(p.separator))
            }
        }
    }
}

private fun whose(q: QuoteDraft, name: String) = when {
    !q.own && q.partial -> L("%@’s Words", name)
    q.own && q.partial -> L("Your Words")
    !q.own -> name
    else -> L("You")
}

@Composable
private fun RemoveButton(label: String, id: String, action: () -> Unit) {
    Box(Modifier.size(36.dp).tap(id = id, label = label, onClick = action), contentAlignment = Alignment.Center) {
        Sym("xmark.circle.fill", 20.dp, color = colors.tertiaryLabel)
    }
}

// MARK: 标记's sheet

/** 标记's sheet: the words, and what the owner wants to say about them, if anything. Done keeps it. */
@Composable
fun MarkSheet(quote: QuoteDraft, name: String, close: () -> Unit, done: (String) -> Unit) {
    val p = colors
    var shown by remember { mutableStateOf(true) }
    var note by remember(quote.id) { mutableStateOf(quote.note) }
    val focus = remember { FocusRequester() }
    LaunchedEffect(shown) {
        if (!shown) {
            delay(300)
            close()
        }
    }
    LaunchedEffect(Unit) {
        delay(350)
        runCatching { focus.requestFocus() }
    }
    PresentedSheet(shown, { shown = false }, id = "mark-sheet", height = SheetHeight.MEDIUM) {
        SheetBar(L("Mark"), { shown = false }) {
            T(
                L("Done"),
                Modifier.tap(id = "mark-done") {
                    done(note.trim())
                    shown = false
                }.padding(horizontal = 8.dp, vertical = 10.dp),
                style = Type.body.semibold, color = p.accent,
            )
        }
        Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 4.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(
                Modifier.fillMaxWidth().height(IntrinsicSize.Min).background(p.background, Rounded(12.dp)).padding(10.dp),
                horizontalArrangement = Arrangement.spacedBy(9.dp),
            ) {
                Box(Modifier.width(3.dp).fillMaxHeight().background(p.markLine, Rounded(1.5.dp)))
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    T(if (quote.own) L("Your Words") else L("%@’s Words", name), style = Type.caption.semibold, color = p.secondaryLabel)
                    T(quote.text, style = Type.subheadline, color = p.label, maxLines = 4)
                }
            }
            Box(Modifier.fillMaxWidth().background(p.background, Rounded(12.dp)).padding(12.dp)) {
                if (note.isEmpty()) T(L("Ask, or Say Something (Optional)"), style = Type.body, color = p.tertiaryLabel)
                BasicTextField(
                    note, { note = it },
                    Modifier.fillMaxWidth().heightIn(min = 66.dp).focusRequester(focus).testTag("mark-note"),
                    textStyle = Type.body.copy(color = p.label),
                    cursorBrush = SolidColor(p.accent),
                    maxLines = 6,
                )
            }
        }
    }
}
