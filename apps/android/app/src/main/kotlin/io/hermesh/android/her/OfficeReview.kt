package io.hermesh.android.her

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.T
import io.hermesh.android.ui.colors
import io.hermesh.her.JSON
import io.hermesh.kit.L
import kotlinx.coroutines.launch

@Composable
internal fun OfficeReview(chat: HerChat, target: JSON, revision: Int, canSave: Boolean, close: () -> Unit, refresh: () -> Unit) {
    val p = colors
    val scope = rememberCoroutineScope()
    var history by remember(target) { mutableStateOf<JSON?>(null) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    LaunchedEffect(target) {
        officeResult {
            history = chat.call("office/history", target)
        }.onFailure { e ->
            error = e.message ?: e.toString()
        }
    }

    fun commit(method: String, params: JSON) {
        if (busy) return
        busy = true
        scope.launch {
            officeResult {
                chat.call(method, params)
                refresh()
            }.onFailure { e ->
                error = e.message ?: e.toString()
            }
            busy = false
        }
    }

    Dialog(onDismissRequest = { if (!busy) close() }) {
        Column(Modifier.fillMaxSize().background(p.background).padding(16.dp).verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            T(L("Close"), Modifier.clickable(enabled = !busy) { close() }, color = p.accent)
            if (error.isNotEmpty()) T(error, color = p.red)
            val data = history
            when {
                data == null -> if (error.isEmpty()) ActivityIndicator()
                data["revision"].int != revision -> T(L("Refresh"), Modifier.clickable { refresh() }, color = p.accent)
                else -> {
                    if (canSave) {
                        T(L("Save original"), Modifier.clickable(enabled = !busy) { commit("office/save", target) }, color = p.accent)
                    }
                    val last = data["edits"].array?.lastOrNull()
                    if (last != null) {
                        T(L("Undo") + " v" + last.int, Modifier.clickable(enabled = !busy) {
                            commit("office/undo", JSON.obj("target" to target, "edit" to last))
                        }, color = p.accent)
                    }
                    val groups = data["changes"].array.orEmpty().groupBy { it["id"].string }
                    for ((id, changes) in groups) {
                        for (change in changes) {
                            val label = listOf("author", "paragraph", "date").mapNotNull { change[it].text }.joinToString(" · ")
                            T(label)
                            val sign = when (change["kind"].string) {
                                "deletion" -> "− "
                                "insertion" -> "+ "
                                else -> ""
                            }
                            T(sign + change["text"].string.orEmpty())
                        }
                        val number = id?.toLongOrNull()?.takeIf { it in 0L..9007199254740991L } ?: continue
                        Row(horizontalArrangement = Arrangement.spacedBy(20.dp)) {
                            for (action in listOf("accept", "reject")) {
                                T(if (action == "accept") L("Accept") else L("Reject"), Modifier.clickable(enabled = !busy) {
                                    commit("office/review", JSON.obj("target" to target, "ids" to JSON.arr(number), "action" to action))
                                }, color = if (action == "accept") p.accent else p.red)
                            }
                        }
                    }
                    val activity = data["activity"].array.orEmpty()
                    if (groups.isEmpty() && last == null && activity.isEmpty()) T(L("No changes"))
                    for (item in activity) {
                        val action = when (item["action"].string) {
                            "peer" -> L("Edited")
                            "accept" -> L("Accept")
                            "reject" -> L("Reject")
                            "undo" -> L("Undo")
                            else -> item["author"].string.orEmpty()
                        }
                        T("v" + item["revision"].int + " · " + action + " " + item["note"].string.orEmpty())
                        SelectionContainer { T(item["targets"].array.orEmpty().mapNotNull { it.string }.joinToString(" · ")) }
                    }
                }
            }
        }
    }
}
