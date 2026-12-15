package io.hermesh.android.her

import android.graphics.BitmapFactory
import android.util.Base64
import android.util.LruCache
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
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
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.T
import io.hermesh.android.ui.colors
import io.hermesh.her.HerFile
import io.hermesh.her.JSON
import io.hermesh.her.herWithPasted
import io.hermesh.kit.L
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

@Composable
internal fun HerOfficePage(chat: HerChat, session: String, file: HerFile, close: () -> Unit) {
    key(chat.machineID, session, file.path) {
        Dialog(onDismissRequest = close, properties = DialogProperties(usePlatformDefaultWidth = false)) {
            val p = colors
            var page by remember { mutableIntStateOf(1) }
            var total by remember { mutableIntStateOf(1) }
            var revision by remember { mutableIntStateOf(0) }
            var reload by remember { mutableIntStateOf(0) }
            var review by remember(reload) { mutableStateOf(false) }
            var local by remember(reload) { mutableStateOf<JSON?>(null) }
            val pages = remember(reload) {
                object : LruCache<Int, ImageBitmap>(16 * 1024 * 1024) {
                    override fun sizeOf(key: Int, value: ImageBitmap): Int = value.width * value.height * 4
                }
            }
            var picture by remember(page, reload) { mutableStateOf<ImageBitmap?>(null) }
            var error by remember(page, reload) { mutableStateOf("") }
            val context = LocalContext.current
            val draft = remember { WorkbookDraft(context, chat.machineID, session, file.path, textDraft = true) }
            val scope = rememberCoroutineScope()
            val pending = local?.get("update")?.string != null
            var editing by remember { mutableStateOf(false) }
            var working by remember { mutableStateOf(false) }
            val docx = file.name.endsWith(".docx", true)
            val export = rememberOfficeExport(
                if (docx) "wordprocessingml.document" else "presentationml.presentation",
                { working = it },
                { error = it },
            )
            var disconnected by remember { mutableStateOf(false) }
            var find by remember { mutableStateOf("") }
            var replacement by remember { mutableStateOf("") }
            fun submit(sync: Boolean) {
                val opened = local ?: return
                if (working) return
                working = true
                scope.launch {
                    officeResult {
                        if (sync) draft.syncText(chat, opened)
                        else draft.replace(opened, docx, find, replacement)
                        find = ""
                        replacement = ""
                        editing = false
                        reload++
                    }.onFailure { e ->
                        error = e.message ?: e.toString()
                    }
                    working = false
                }
            }
            LaunchedEffect(chat.reconnecting, pending) {
                if (chat.reconnecting) disconnected = true
                else if (disconnected && pending && !editing && !working) {
                    disconnected = false
                    submit(true)
                }
            }
            LaunchedEffect(page, reload) {
                val requested = page
                if (local != null) {
                    pages.get(requested)?.let {
                        picture = it
                        return@LaunchedEffect
                    }
                }
                officeResult {
                    if (local == null) local = draft.restore()
                    val result = officeResult {
                        val opened = local ?: chat.call("office/open", JSON.obj("session_id" to session, "path" to file.path))
                        require((opened["source"].string?.length ?: Int.MAX_VALUE) <= 22369624)
                        local = opened
                        val format = if (docx) "docx" else "pptx"
                        val rendered = OfficeDevice.preview(opened["source"], JSON.obj("format" to format, "page" to requested, "state" to opened["state"]))
                        JSON.Obj(requireNotNull(rendered.obj) + ("revision" to opened["status"]["revision"]))
                    }.getOrElse { e ->
                        if (local?.get("update")?.string != null) throw e
                        local = null
                        pages.evictAll()
                        chat.call("office/page", JSON.obj("session_id" to session, "path" to file.path, "page" to requested))
                    }
                    val image = withContext(Dispatchers.Default) {
                        val data = Base64.decode(result["png"].string.orEmpty(), Base64.DEFAULT)
                        requireNotNull(BitmapFactory.decodeByteArray(data, 0, data.size)).asImageBitmap()
                    }
                    if (page == requested) {
                        if (local != null) pages.put(requested, image)
                        picture = image
                        total = result["total"].int ?: requested
                        revision = result["revision"].int ?: 0
                    }
                }.onFailure { e ->
                    error = e.message ?: e.toString()
                }
            }
            Column(Modifier.fillMaxSize().background(p.background).padding(16.dp), verticalArrangement = Arrangement.SpaceBetween) {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                    T(L("Close"), Modifier.clickable { close() }, color = p.accent)
                    T(file.name, Modifier.weight(1f).padding(horizontal = 12.dp), maxLines = 1)
                    T(L("Refresh"), Modifier.clickable(enabled = !working && !editing) { reload++ }, color = p.accent)
                }
                val image = picture
                when {
                    image != null -> Image(image, file.name, Modifier.weight(1f).fillMaxWidth())
                    error.isNotEmpty() -> T(error, color = p.red)
                    else -> ActivityIndicator()
                }
                if (image != null && error.isNotEmpty()) T(error, color = p.red)
                if (working) ActivityIndicator()
                if (image != null && local != null && !review && !working) {
                    if (editing) {
                        Field(find, { find = it }, L("Find"), Modifier.fillMaxWidth())
                        Field(replacement, { replacement = it }, L("Replace"), Modifier.fillMaxWidth())
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                            T(L("Cancel"), Modifier.clickable { editing = false })
                            T(L("Replace"), Modifier.clickable(enabled = find.isNotEmpty() && replacement.isNotEmpty() && find != replacement) { submit(false) }, color = p.accent)
                        }
                    } else {
                        T(L("Replace"), Modifier.clickable { editing = true }.padding(12.dp), color = p.accent)
                    }
                }
                if (pending && !editing && !working) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                        T(L("Sync"), Modifier.clickable { submit(true) }.padding(12.dp), color = p.accent)
                        T(L("Export offline copy"), Modifier.clickable {
                            val copy = local ?: return@clickable
                            val extension = if (docx) "docx" else "pptx"
                            export(file.name.substringBeforeLast('.') + "-offline.$extension") {
                                val request = JSON.obj("format" to "export_document", "docx" to docx, "state" to copy["state"])
                                val data = OfficeDevice.preview(copy["source"], request)
                                withContext(Dispatchers.Default) {
                                    Base64.decode(requireNotNull(data["document"].string), Base64.DEFAULT)
                                }
                            }
                        }.padding(12.dp), color = p.accent)
                    }
                } else if (image != null && local != null && !editing && !working) {
                    T(L("Review"), Modifier.clickable { review = true }.padding(12.dp), color = p.accent)
                    if (review) {
                        val target = JSON.obj("session_id" to session, "path" to file.path, "epoch" to local?.get("epoch"))
                        val status = local?.get("status") ?: JSON.Null
                        val canSave = status["dirty"].bool == true && status["conflict"].bool == false
                        OfficeReview(chat, target, revision, canSave, close = { review = false }, refresh = { reload++ })
                    }
                }
                if (image != null && !pending && !editing && !working) {
                    T(L("Quote in chat"), Modifier.clickable {
                        val reference = "${file.path} · p.$page · v$revision"
                        chat.draft = chat.draft.copy(text = herWithPasted(chat.draft.text, reference))
                        close()
                    }.padding(12.dp), color = p.accent)
                }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                    T(L("Previous"), Modifier.clickable(enabled = page > 1) { page-- }, color = if (page > 1) p.accent else p.secondaryLabel)
                    T("$page / $total · v$revision")
                    T(L("Next"), Modifier.clickable(enabled = page < total) { page++ }, color = if (page < total) p.accent else p.secondaryLabel)
                }
            }
        }
    }
}
