package io.hermesh.android.her

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.contextmenu.builder.item
import androidx.compose.foundation.text.contextmenu.modifier.appendTextContextMenuComponents
import androidx.compose.foundation.text.contextmenu.modifier.filterTextContextMenuComponents
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.unit.dp
import io.hermesh.android.session.CodePage
import io.hermesh.android.session.MarkdownText
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.SheetBar
import io.hermesh.android.ui.SheetHeight
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.shareFile
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import kotlinx.coroutines.delay

/**
 * A file Her sent, on a page of its own: Markdown as the conversation renders it, or code in numbered lines, each
 * wrapped to the page. Share saves it or sends it on. As iOS's HerFilePage.swift.
 */
@Composable
fun HerFilePage(file: HerFileText, close: () -> Unit) {
    var shown by remember(file) { mutableStateOf(true) }
    val context = LocalContext.current
    // Gone from the page once it has gone down.
    LaunchedEffect(shown) { if (!shown) { delay(300); close() } }
    PresentedSheet(shown, { shown = false }, id = "her-file-page") {
        SheetBar(file.file.name, { shown = false }) {
            Box(
                Modifier.size(44.dp).glass(CircleShape).tap(id = "her-file-share", label = L("Share")) {
                    shareFile(context, sharedCopy(file.file), android.webkit.MimeTypeMap.getSingleton().getMimeTypeFromExtension(file.file.extension.lowercase()) ?: "text/plain")
                },
                contentAlignment = Alignment.Center,
            ) { Sym("square.and.arrow.up", 17.dp, color = colors.label) }
        }
        if (file.markdown) {
            Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(start = 20.dp, end = 20.dp, top = 13.dp, bottom = 34.dp)) {
                MarkdownText(file.text, Modifier.fillMaxWidth())
            }
        } else {
            CodePage(file.text, file.file.name, null)
        }
    }
}

/**
 * A message's words on a sheet, to select a part of and reply to it: the system's own selection, with its handles,
 * and Reply in its menu after Copy. As iOS's HerSelectText (HerReplying.swift).
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun HerSelectText(text: String, close: () -> Unit, reply: (String) -> Unit) {
    var shown by remember { mutableStateOf(true) }
    var value by remember(text) { mutableStateOf(TextFieldValue(text)) }
    val context = LocalContext.current
    val model = io.hermesh.android.LocalModel.current
    fun done() {
        shown = false
    }
    LaunchedEffect(shown) { if (!shown) { delay(300); close() } }
    PresentedSheet(shown, { done() }, id = "her-select", height = SheetHeight.MEDIUM) {
        SheetBar(L("Select Text"), null) {
            T(L("Done"), Modifier.tap(id = "her-select-done") { done() }.padding(horizontal = 8.dp, vertical = 10.dp), style = Type.body.semibold, color = colors.accent)
        }
        BasicTextField(
            value,
            { value = it.copy(text = text) },
            Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(start = 16.dp, end = 16.dp, top = 12.dp, bottom = 32.dp).testTag("her-select-text")
                // Reply first, then Copy and Select All, as iOS's edit menu has them; the rest of the system's left out.
                .appendTextContextMenuComponents {
                    item(HerMenuKey.Reply, L("Reply")) {
                        val r = value.selection
                        val picked = if (r.collapsed) "" else text.substring(r.min, r.max)
                        close()
                        if (picked.isNotBlank()) {
                            value = value.copy(selection = TextRange(r.max))
                            reply(picked)
                            done()
                        }
                    }
                    item(HerMenuKey.Copy, L("Copy")) {
                        val r = value.selection
                        if (!r.collapsed) copyText(context, text.substring(r.min, r.max), model)
                        value = value.copy(selection = TextRange(r.max))
                        close()
                    }
                    item(HerMenuKey.SelectAll, L("Select All")) {
                        value = value.copy(selection = TextRange(0, text.length))
                    }
                }
                .filterTextContextMenuComponents { it.key is HerMenuKey },
            readOnly = true,
            textStyle = Type.body.copy(color = colors.label),
        )
    }
}

private sealed class HerMenuKey {
    data object Reply : HerMenuKey()
    data object Copy : HerMenuKey()
    data object SelectAll : HerMenuKey()
}
