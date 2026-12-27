package io.hermesh.android.main

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import hermesh.session.v1.SessionOuterClass.ArchiveCheck
import hermesh.session.v1.SessionOuterClass.Session
import io.hermesh.android.AppModel
import io.hermesh.android.LocalModel
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.CardButton
import io.hermesh.android.ui.CardCloseButton
import io.hermesh.android.ui.ConfirmAnchor
import io.hermesh.android.ui.Divider
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.SheetHeight
import io.hermesh.android.ui.T
import io.hermesh.android.ui.ToggleRow
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.bold
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.kit.joinSentences
import io.hermesh.sessions.displayTitle
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * Archives a session, asking first when there is something to know about: the tasks it sent, changes not committed, or
 * files in its worktree that may not be temporary. Build output goes without a word (ArchiveDialogs.swift).
 */
@Composable
fun ArchiveDialogs(s: Session, end: () -> Unit, from: ConfirmAnchor? = null) {
    val model = LocalModel.current
    var checks by remember { mutableStateOf<List<ArchiveCheck>?>(null) }
    LaunchedEffect(Unit) {
        // The model's scope: with nothing to ask, it is archived even if this has left the screen meanwhile.
        model.scope.launch {
            val found = model.checkArchive(s)
            val nothing = found.none { it.uncommittedFiles > 0 || it.localFilesCount > 0 }
            if (nothing && model.sentFrom(s).isEmpty()) {
                end()
                model.setArchived(s, true)
            } else {
                checks = found
            }
        }
    }
    val found = checks ?: return
    val n = model.sentFrom(s).size
    val cancel = AlertButton(L("Cancel"), AlertButton.Role.CANCEL)
    if (n > 0) {
        val changed = found.count { it.uncommittedFiles > 0 }
        val parts = mutableListOf(
            if (n == 1) L("The %lld task it sent will be archived too, releasing its worktree while keeping changes on its branch. You can unarchive them later.", n)
            else L("The %lld tasks it sent will be archived too, releasing their worktrees while keeping changes on their branches. You can unarchive them later.", n),
        )
        if (changed > 0) parts += L("%lld of these tasks have uncommitted changes, which will be saved.", changed)
        Alert(
            if (n == 1) L("Archive “%@” and %lld task?", s.displayTitle, n) else L("Archive “%@” and %lld tasks?", s.displayTitle, n),
            joinSentences(parts),
            dismiss = end,
            buttons = listOf(AlertButton(L("Archive All"), id = "archive-confirm") { model.scope.launch { model.setArchived(s, true) } }, cancel),
            from = from,
        )
        return
    }
    val check = found.firstOrNull() ?: return
    if (check.localFilesCount > 0) {
        ArchiveSheet(s, check, end)
    } else {
        Alert(
            L("Archive “%@”?", s.displayTitle), uncommittedLine(check.uncommittedFiles), dismiss = end,
            buttons = listOf(cancel, AlertButton(L("Archive"), id = "archive-confirm") { model.scope.launch { model.setArchived(s, true) } }),
        )
    }
}

private fun uncommittedLine(count: Int) = L("%lld files are not committed. Archiving saves these changes; unarchive to restore them.", count)

/** How many of the files are listed before the rest are asked for. */
private const val LISTED = 3

/** Files in the worktree that may not be temporary: kept with it, unless the owner has them deleted too. */
@Composable
private fun ArchiveSheet(s: Session, check: ArchiveCheck, end: () -> Unit) {
    val model = LocalModel.current
    val p = colors
    var up by remember { mutableStateOf(true) }
    var all by remember { mutableStateOf(false) }
    var remove by remember { mutableStateOf(false) }
    LaunchedEffect(up) {
        if (!up) {
            delay(300) // it goes down first
            end()
        }
    }
    PresentedSheet(up, { up = false }, id = "archive-sheet", height = SheetHeight.FITTED) {
        Box(Modifier.fillMaxWidth()) {
            Column(Modifier.fillMaxWidth().padding(start = 22.dp, end = 22.dp, top = 24.dp, bottom = 12.dp)) {
                T(L("Archive “%@”?", s.displayTitle), Modifier.padding(end = 44.dp), style = Type.title3.bold)
                if (check.uncommittedFiles > 0) {
                    T(uncommittedLine(check.uncommittedFiles), Modifier.padding(top = 8.dp), style = Type.subheadline, color = p.secondaryLabel)
                }
                Column(Modifier.padding(top = 18.dp).fillMaxWidth().background(p.secondaryGroupedBackground, Rounded(20.dp))) {
                    val files = if (all) check.localFilesList else check.localFilesList.take(LISTED)
                    Column(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 12.dp)) {
                        T(L("%lld items may not be temporary", check.localFilesCount), style = Type.body)
                        Spacer(Modifier.height(6.dp))
                        // Past six they scroll, so the card keeps its switch and button on the screen.
                        Column(Modifier.fillMaxWidth().heightIn(max = 156.dp).verticalScroll(rememberScrollState())) {
                            for (f in files) {
                                Box(Modifier.height(24.dp), contentAlignment = Alignment.CenterStart) {
                                    T(f, Modifier.testTag("archive-file"), style = Type.footnote.monospaced, color = p.secondaryLabel, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                                }
                            }
                        }
                        if (files.size < check.localFilesCount) {
                            T(L("%lld more items", check.localFilesCount - files.size), Modifier.padding(top = 6.dp).tap(id = "archive-more") { all = true }, style = Type.subheadline, color = p.accent)
                        }
                    }
                    Divider(inset = 20.dp)
                    ToggleRow(L("Also delete these files"), remove, { remove = it }, id = "archive-delete-files", subtitle = L("This can’t be undone"))
                }
                CardButton(if (remove) L("Archive and Delete") else L("Archive"), Modifier.padding(top = 18.dp), id = "archive-confirm", destructive = remove) {
                    up = false
                    model.scope.launch { model.setArchived(s, true, asked = AppModel.AskedFiles(check.localFilesList, remove)) }
                }
            }
            CardCloseButton(Modifier.align(Alignment.TopEnd).padding(16.dp)) { up = false }
        }
    }
}
