package io.hermesh.android.her

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.her.HerFile
import io.hermesh.her.JSON
import io.hermesh.her.herWithPasted
import io.hermesh.kit.L
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

@Composable
internal fun rememberOfficeExport(
    subtype: String,
    setBusy: (Boolean) -> Unit,
    onError: (String) -> Unit,
): (String, suspend () -> ByteArray) -> Unit {
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    var pending by remember { mutableStateOf<ByteArray?>(null) }
    val launcher = rememberLauncherForActivityResult(
        ActivityResultContracts.CreateDocument("application/vnd.openxmlformats-officedocument.$subtype"),
    ) { uri ->
        val bytes = pending
        pending = null
        scope.launch {
            officeResult {
                if (uri != null) {
                    checkNotNull(bytes) { "Export interrupted" }
                    withContext(Dispatchers.IO) {
                        checkNotNull(context.contentResolver.openOutputStream(uri)).use { it.write(bytes) }
                    }
                }
            }.onFailure { onError(it.message ?: it.toString()) }
            setBusy(false)
        }
    }
    return { name, generate ->
        setBusy(true)
        scope.launch {
            officeResult {
                pending = generate()
                launcher.launch(name)
            }.onFailure {
                pending = null
                setBusy(false)
                onError(it.message ?: it.toString())
            }
        }
    }
}

private fun column(index: Int): String {
    var n = index
    var result = ""
    while (n > 0) {
        n--
        result = ('A' + n % 26) + result
        n /= 26
    }
    return result
}

private data class Tile(val sheet: String = "", val row: Int = 1, val col: Int = 1) {
    val lastRow get() = minOf(row + 99, 1048576)
    val range get() = "${column(col)}$row:${column(col + 31)}$lastRow"
}

private data class AxisTarget(val index: Int, val isRow: Boolean, val version: JSON, val sheet: String)

private val numeric = Regex("-?(0|[1-9][0-9]*)([.][0-9]+)?")

private fun cellEdit(sheet: String, cell: String, input: String): JSON {
    if (input.startsWith("=")) return JSON.obj("op" to "set_formula", "sheet" to sheet, "cell" to cell, "formula" to input)
    val number = input.toDoubleOrNull()?.takeIf { it.isFinite() && input.count(Char::isDigit) <= 15 && numeric.matches(input) }
    return JSON.obj("op" to "set_value", "sheet" to sheet, "cell" to cell, "value" to (number ?: input.removePrefix("'")))
}

@Composable
internal fun HerWorkbook(chat: HerChat, session: String, file: HerFile, close: () -> Unit) {
    key(session, file.path) {
        Dialog(onDismissRequest = close, properties = DialogProperties(usePlatformDefaultWidth = false)) {
            WorkbookGrid(chat, session, file, close)
        }
    }
}

@Composable
private fun WorkbookGrid(chat: HerChat, session: String, file: HerFile, close: () -> Unit) {
    val p = colors
    val context = LocalContext.current
    val local = remember(chat.machineID, session, file.path) { WorkbookDraft(context, chat.machineID, session, file.path) }
    var reconnect by remember { mutableStateOf(false) }
    var draft by remember { mutableStateOf<JSON?>(null) }
    var tile by remember { mutableStateOf(Tile()) }
    var sheets by remember { mutableStateOf(emptyList<String>()) }
    var state by remember { mutableStateOf<JSON>(JSON.Null) }
    var cells by remember { mutableStateOf(emptyMap<String, JSON>()) }
    var axis by remember { mutableStateOf<AxisTarget?>(null) }
    var selected by remember { mutableStateOf("") }
    var input by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(true) }
    var error by remember { mutableStateOf("") }
    val scope = rememberCoroutineScope()
    val export = rememberOfficeExport("spreadsheetml.sheet", { busy = it }, { error = it })
    var reload by remember { mutableIntStateOf(0) }
    var command by remember { mutableStateOf<Pair<String, JSON>?>(null) }
    val version = JSON.obj("session_id" to session, "path" to file.path, "epoch" to state["epoch"], "base_revision" to state["info"]["revision"])
    fun load(next: Tile, write: Pair<String, JSON>? = null) {
        busy = true
        tile = next
        command = write
        reload++
    }

    LaunchedEffect(reload) {
        officeResult {
            val copy = draft
            command?.let { (method, params) ->
                when {
                    method == "download" -> local.download(chat, state, version, tile.sheet, tile.range)
                    method == "merge" -> local.sync(chat, requireNotNull(copy))
                    copy == null -> chat.call(method, params)
                    method == "xlsx/structure" -> local.append(copy, JSON.obj("op" to "structure", "change" to params["change"]), tile.sheet, tile.range)
                    method == "xlsx/sync" -> {
                        val raw = params["ops"][0]["value"].string?.let { "'$it" } ?: input
                        local.append(copy, JSON.obj("op" to "input", "sheet" to tile.sheet, "cell" to selected, "input" to raw), tile.sheet, tile.range)
                    }
                    else -> kotlin.error("Working offline")
                }
            }
            val saved = local.restore()
            draft = saved
            selected = ""
            error = ""
            state = saved?.get("state") ?: chat.call("xlsx/open", JSON.obj("session_id" to session, "path" to file.path))
            val info = state["info"]
            sheets = info["sheets"].array.orEmpty().filter { it["hidden"].bool != true && it["chart"].bool != true }.mapNotNull { it["name"].string }
            if (tile.sheet !in sheets) tile = tile.copy(sheet = sheets.first())
            val current = JSON.obj("session_id" to session, "path" to file.path, "epoch" to state["epoch"], "base_revision" to info["revision"])
            val result = if (saved != null) local.tile(saved, tile.sheet, tile.range) else chat.call("xlsx/cells", JSON.obj("version" to current, "sheet" to tile.sheet, "range" to tile.range))
            cells = result["cells"].array.orEmpty().associateBy { it["cell"].string.orEmpty() }
        }.onFailure { e ->
            error = e.message ?: e.toString()
        }
        command = null
        busy = false
    }

    LaunchedEffect(chat.reconnecting, busy, selected, axis) {
        if (chat.reconnecting) reconnect = true
        else if (!busy && selected.isEmpty() && axis == null && reconnect && !draft?.get("branch")?.get("edits")?.array.isNullOrEmpty()) {
            reconnect = false
            load(tile, "merge" to JSON.Null)
        }
    }

    if (draft == null && !busy && error.isEmpty() && selected.isEmpty() && axis == null) {
        LaunchedEffect(reload) {
            val generation = reload
            officeResult {
                while (generation == reload && selected.isEmpty() && axis == null) {
                    val response = chat.call("xlsx/watch", JSON.obj("version" to version, "dirty" to state["info"]["dirty"]))
                    if (response["changed"].bool == true) {
                        if (generation == reload && selected.isEmpty() && axis == null) load(tile)
                        break
                    }
                }
            }.onFailure { e ->
                if (generation == reload && selected.isEmpty() && axis == null) error = e.message ?: e.toString()
            }
        }
    }

    axis?.let { target ->
        fun structure(kind: String) {
            val change = JSON.obj("sheet" to target.sheet, "kind" to kind, "at" to target.index, "count" to 1)
            axis = null
            load(tile, "xlsx/structure" to JSON.obj("version" to target.version, "change" to change))
        }

        Dialog(onDismissRequest = { axis = null }) {
            Column(Modifier.background(p.background).padding(16.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
                T(target.sheet + " · " + if (target.isRow) target.index.toString() else column(target.index))
                if (target.isRow) {
                    T(L("Insert row above"), Modifier.clickable { structure("insert_rows") }, color = p.accent)
                    T(L("Delete entire row"), Modifier.clickable { structure("delete_rows") }, color = p.red)
                } else {
                    T(L("Insert column to the left"), Modifier.clickable { structure("insert_columns") }, color = p.accent)
                    T(L("Delete entire column"), Modifier.clickable { structure("delete_columns") }, color = p.red)
                }
                T(L("Cancel"), Modifier.clickable { axis = null })
            }
        }
    }

    Column(Modifier.fillMaxSize().background(p.background).padding(12.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            T(L("Close"), Modifier.clickable { close() }, color = p.accent)
            T(file.name, Modifier.weight(1f).padding(horizontal = 12.dp), maxLines = 1)
            T(L("Refresh workbook"), Modifier.clickable(enabled = !busy) { load(tile) }, color = p.accent)
        }
        draft?.let { copy ->
            T(L("Export offline copy"), Modifier.clickable(enabled = !busy && selected.isEmpty()) {
                export(file.name.substringBeforeLast('.') + "-offline.xlsx") { local.export(copy) }
            }, color = p.accent)
        }
        when {
            busy -> ActivityIndicator()
            error.isNotEmpty() -> T(error, color = p.red)
            else -> {
                val writable = state["can_edit"].bool == true
                if (draft != null) {
                    T(L("Sync") + " · " + L("On device · %lld", draft?.get("branch")?.get("edits")?.array.orEmpty().size), Modifier.clickable(enabled = selected.isEmpty()) { load(tile, "merge" to JSON.Null) }, color = p.accent)
                } else if (writable && !state["offline_base"].isNull) {
                    T(L("Work offline"), Modifier.clickable(enabled = selected.isEmpty()) { load(tile, "download" to JSON.Null) }, color = p.accent)
                }
                val editable = writable && draft?.get("sealed")?.bool != true && state["info"]["sheets"].array.orEmpty().any {
                    it["name"].string == tile.sheet && it["protected"].bool != true
                }
                Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                    sheets.forEach { name ->
                        T(name, Modifier.clickable { load(Tile(name)) }, color = if (tile.sheet == name) p.accent else p.label)
                    }
                }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                    T("←", Modifier.clickable(enabled = tile.col > 1) { load(tile.copy(col = tile.col - 32)) })
                    T("→", Modifier.clickable(enabled = tile.col + 32 <= 16384) { load(tile.copy(col = tile.col + 32)) })
                    T(tile.range)
                    T("↑", Modifier.clickable(enabled = tile.row > 1) { load(tile.copy(row = tile.row - 100)) })
                    T("↓", Modifier.clickable(enabled = tile.lastRow < 1048576) { load(tile.copy(row = tile.row + 100)) })
                }
                if (selected.isNotEmpty()) {
                    val selectedCell = cells[selected]
                    if (draft == null && input == (selectedCell?.get("formula")?.string ?: selectedCell?.get("text")?.string.orEmpty())) {
                        T(L("Quote in chat"), Modifier.clickable {
                            val revision = state["info"]["revision"].int ?: 0
                            val reference = "${file.path} · ${tile.sheet}!$selected · v$revision"
                            chat.draft = chat.draft.copy(text = herWithPasted(chat.draft.text, reference))
                            close()
                        }, color = p.accent)
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        T(selected)
                        T(L("Cancel"), Modifier.clickable { selected = "" }, color = p.accent)
                        Field(input, { input = it }, L("Value or formula"), Modifier.weight(1f))
                        T(L("Set cell"), Modifier.clickable(enabled = input.isNotEmpty()) {
                            val ops = JSON.arr(cellEdit(tile.sheet, selected, input))
                            load(tile, "xlsx/sync" to JSON.obj("version" to version, "ops" to ops))
                        }, color = p.accent)
                    }
                }
                if (draft == null && state["info"]["dirty"].bool == true) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                        T(L("Shared draft"), color = p.secondaryLabel)
                        if (writable) T(L("Save original"), Modifier.clickable { load(tile, "xlsx/save" to version) }, color = p.accent)
                    }
                }
                LazyColumn(Modifier.horizontalScroll(rememberScrollState()).weight(1f)) {
                    items(tile.lastRow - tile.row + 2) { index ->
                        val row = tile.row + index - 1
                        Row {
                            val header = Modifier.width(56.dp).clickable(enabled = editable && index > 0 && selected.isEmpty()) {
                                axis = AxisTarget(row, true, version, tile.sheet)
                            }
                            T(if (index == 0) "" else row.toString(), header.padding(6.dp), style = Type.caption)
                            for (col in tile.col until tile.col + 32) {
                                val address = column(col) + row
                                val cell = cells[address]
                                val text = if (index == 0) column(col) else cell?.get("text")?.string.orEmpty()
                                val box = Modifier.width(112.dp).padding(1.dp).background(p.fill).clickable(enabled = editable && selected.isEmpty()) {
                                    if (index == 0) {
                                        axis = AxisTarget(col, false, version, tile.sheet)
                                    } else {
                                        selected = address
                                        input = cell?.get("formula")?.string ?: text
                                    }
                                }
                                T(text, box.padding(8.dp), style = Type.caption, maxLines = 1)
                            }
                        }
                    }
                }
            }
        }
    }
}
