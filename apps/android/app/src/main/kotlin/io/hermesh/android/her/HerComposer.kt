package io.hermesh.android.her

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import hermesh.local.v1.Local
import io.hermesh.android.HermeshApp
import io.hermesh.android.LocalModel
import io.hermesh.android.hideKeyboard
import io.hermesh.android.session.ApprovalPrimaryButton
import io.hermesh.android.session.ApprovalScopeBar
import io.hermesh.android.session.HerChip
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.Mark
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.her.HerAgent
import io.hermesh.her.HerApproval
import io.hermesh.her.HerApprovalPreview
import io.hermesh.her.HerEnvState
import io.hermesh.her.HerMachine
import io.hermesh.her.JSON
import io.hermesh.her.herAnswers
import io.hermesh.her.herApprovalOp
import io.hermesh.her.herApprovalPreview
import io.hermesh.her.herCallTarget
import io.hermesh.her.herLongPaste
import io.hermesh.her.herMeshProject
import io.hermesh.her.herPasteTextMax
import io.hermesh.her.herPastedName
import io.hermesh.her.herSummaryParts
import io.hermesh.her.herToolCategory
import io.hermesh.her.herToolObject
import io.hermesh.her.herWithPasted
import io.hermesh.kit.L
import io.hermesh.sessions.ApprovalScope
import io.hermesh.sessions.availableApprovalScopes
import io.hermesh.sessions.clampedApprovalScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.ByteArrayOutputStream
import java.io.File
import java.util.UUID
import kotlin.math.max
import kotlin.math.min

// The composer under Her's conversation: words, photos and files, and only Send; every message goes in as it is sent,
// and the composer is free at once (docs/her-sending.md §5.1). Words pasted too long for it are attached as a file of
// them, which Insert as Text puts back while it is short enough. As iOS's HerComposer.swift.

@Composable
fun HerComposer(chat: HerChat, machine: HerMachine, state: HerEnvState, noModel: Boolean) {
    val model = LocalModel.current
    val p = colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val focus = remember { FocusRequester() }
    val focusManager = LocalFocusManager.current
    var focused by remember { mutableStateOf(false) }
    var loadingPhotos by remember { mutableIntStateOf(0) }
    var adding by remember { mutableStateOf(false) }
    var connectors by remember { mutableStateOf(false) }
    // The words Insert as Text just put into the field: no paste, though as long as one.
    var putBack by remember { mutableStateOf<String?>(null) }
    val draft = chat.draft
    val canSend = !noModel && loadingPhotos == 0 && !draft.isEmpty
    val note = when (state) {
        HerEnvState.Starting -> L("Her is starting on %@…", machine.machineName)
        is HerEnvState.Failed -> L("Her couldn’t start on %@", machine.machineName)
        else -> null
    }
    val photos = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(10)) { uris ->
        if (uris.isEmpty()) return@rememberLauncherForActivityResult
        loadingPhotos += uris.size
        scope.launch {
            for (uri in uris) {
                val jpeg = withContext(Dispatchers.IO) { herJPEG(context, uri) }
                if (jpeg != null) chat.draft = chat.draft.copy(photos = chat.draft.photos + HerDraft.Photo(L("Photo") + ".jpg", jpeg))
                loadingPhotos -= 1
            }
        }
    }
    val documents = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris ->
        scope.launch {
            for (uri in uris) {
                val copy = withContext(Dispatchers.IO) { keepPicked(context, uri) } ?: continue
                chat.draft = chat.draft.copy(files = chat.draft.files + HerDraft.FileRef(copy.path, copy.name))
            }
        }
    }
    // End focus as navigation starts.
    LaunchedEffect(model.path) { if (focused) focusManager.clearFocus() }
    // Words put here for the owner to finish: the keyboard comes up once the page above has gone.
    LaunchedEffect(chat.wantsFocus) {
        if (!chat.wantsFocus) return@LaunchedEffect
        delay(500)
        runCatching { focus.requestFocus() }
        // Only now: the effect is keyed on it, and setting it first would cancel the wait above.
        chat.wantsFocus = false
    }
    fun add(photo: Boolean) {
        adding = false
        focusManager.clearFocus()
        hideKeyboard()
        if (photo) photos.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)) else documents.launch(arrayOf("*/*"))
    }
    fun send() {
        focusManager.clearFocus()
        hideKeyboard()
        if (canSend) chat.send()
    }
    Column(Modifier.fillMaxWidth().padding(start = 12.dp, end = 12.dp, bottom = 6.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (note != null) {
            Row(Modifier.padding(horizontal = 12.dp), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                Sym("clock", 13.dp, color = p.secondaryLabel)
                T(note, style = Type.footnote, color = p.secondaryLabel)
            }
        }
        Column(
            Modifier.fillMaxWidth().glass(Rounded(24.dp)).alpha(if (noModel) 0.6f else 1f).padding(6.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            // What the message replies to or marks (docs/message-select-reply.md §4): above its words, until it is sent or taken away.
            if (draft.quotes.isNotEmpty()) {
                io.hermesh.android.QuotesAbove(
                    draft.quotes, { chat.draft = chat.draft.copy(quotes = it) }, chat.bot?.name ?: "Her",
                    barID = "her-reply-bar", cancelID = "her-reply-cancel",
                ) { chat.marking = it }
            }
            if (draft.photos.isNotEmpty() || draft.files.isNotEmpty() || loadingPhotos > 0) {
                Row(
                    Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(start = 6.dp, end = 6.dp, top = 6.dp),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    for (ph in draft.photos) {
                        val picture = remember(ph.id) { BitmapFactory.decodeByteArray(ph.data, 0, ph.data.size)?.asImageBitmap() }
                        Box(Modifier.size(56.dp)) {
                            if (picture != null) Image(picture, ph.name, Modifier.size(56.dp).clip(Rounded(12.dp)), contentScale = ContentScale.Crop)
                            Box(
                                Modifier.align(Alignment.TopEnd).padding(3.dp).size(20.dp).background(Color.Black.copy(alpha = 0.55f), CircleShape)
                                    .tap(label = L("Remove %@", ph.name)) { chat.draft = chat.draft.copy(photos = chat.draft.photos.filter { it.id != ph.id }) },
                                contentAlignment = Alignment.Center,
                            ) { Sym("xmark", 9.dp, color = Color.White) }
                        }
                    }
                    repeat(loadingPhotos) {
                        Box(Modifier.size(56.dp).background(p.fill2, Rounded(12.dp)).testTag("her-photo-loading"), contentAlignment = Alignment.Center) { ActivityIndicator() }
                    }
                    for (f in draft.files) {
                        HerChip(f.name) { chat.draft = chat.draft.copy(files = chat.draft.files.filter { it.id != f.id }) }
                        val count = f.pasted
                        if (count != null && count <= herPasteTextMax) {
                            T(
                                L("Insert as Text"),
                                Modifier.heightIn(min = 32.dp).tap(id = "her-pasted-as-text") {
                                    val words = runCatching { File(f.path).readText() }.getOrNull() ?: return@tap
                                    val text = herWithPasted(chat.draft.text, words)
                                    putBack = text
                                    chat.draft = chat.draft.copy(text = text, files = chat.draft.files.filter { it.id != f.id })
                                }.padding(top = 7.dp),
                                style = Type.footnote.medium, color = p.accent,
                            )
                        }
                    }
                }
            }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.Bottom) {
                Box {
                    Box(
                        Modifier.size(36.dp).background(p.fill2, CircleShape).tap(enabled = !model.isDemo && !noModel, id = "her-attach", label = L("Add Photos or Files")) { adding = true },
                        contentAlignment = Alignment.Center,
                    ) { Sym("plus", 17.dp, color = if (model.isDemo) p.tertiaryLabel else p.label) }
                    if (adding) {
                        HerAddPopover({ adding = false }) {
                            HerPopoverRow(L("Photos"), "photo.on.rectangle", "her-add-photos") { add(true) }
                            HerPopoverRow(L("Files"), "folder", "her-add-files") { add(false) }
                            io.hermesh.android.ui.Divider(Modifier.padding(vertical = 4.dp))
                            // The connectors' switches, and managing them, a sheet of their own.
                            HerPopoverRow(L("Connectors"), "powerplug", "her-connectors-menu") {
                                adding = false
                                focusManager.clearFocus()
                                hideKeyboard()
                                connectors = true
                            }
                        }
                    }
                }
                val style = Type.body.copy(color = p.label)
                BasicTextField(
                    draft.text,
                    { now ->
                        val was = chat.draft.text
                        if (now == putBack) {
                            putBack = null
                            chat.draft = chat.draft.copy(text = now)
                            return@BasicTextField
                        }
                        // A paste too long for the field: out of it again, and attached as a file of the words.
                        val paste = herLongPaste(was, now)
                        val file = paste?.let { keepPasted(it.second) }
                        chat.draft = if (paste != null && file != null) {
                            chat.draft.copy(text = paste.first, files = chat.draft.files + HerDraft.FileRef(file.path, herPastedName, paste.second.length))
                        } else {
                            chat.draft.copy(text = now)
                        }
                    },
                    Modifier.weight(1f).heightIn(min = 36.dp).focusRequester(focus).onFocusChanged { focused = it.isFocused }.testTag("her-composer"),
                    enabled = !noModel,
                    textStyle = style,
                    cursorBrush = SolidColor(p.accent),
                    maxLines = 6,
                    decorationBox = { inner ->
                        Box(Modifier.padding(vertical = 8.dp)) {
                            if (draft.text.isEmpty()) {
                                T(
                                    if (noModel) L("I can reply once a model is connected") else herComposerPlaceholder(model, chat),
                                    style = style, color = p.tertiaryLabel, maxLines = 1, overflow = TextOverflow.Ellipsis,
                                )
                            }
                            inner()
                        }
                    },
                )
                Box(
                    Modifier.size(36.dp).background(p.accent.copy(alpha = if (canSend) 1f else 0.4f), CircleShape).tap(enabled = canSend, id = "her-send", label = L("Send")) { send() },
                    contentAlignment = Alignment.Center,
                ) { Sym("arrow.up", 17.dp, color = Color.White) }
            }
        }
    }
    // Mounted once first opened, so that it can go down.
    var connectorsMounted by remember { mutableStateOf(false) }
    if (connectors) connectorsMounted = true
    if (connectorsMounted) HerConnectorsSheet(chat, machine, connectors) { connectors = false }
}

/** A small popover out of the plus, not a menu: it leaves the composer as it is. */
@Composable
private fun HerAddPopover(dismiss: () -> Unit, content: @Composable () -> Unit) {
    val p = colors
    androidx.compose.ui.window.Popup(
        alignment = Alignment.BottomStart,
        offset = androidx.compose.ui.unit.IntOffset(0, -140),
        onDismissRequest = dismiss,
        properties = androidx.compose.ui.window.PopupProperties(focusable = true),
    ) {
        val shape = Rounded(18.dp)
        Column(
            Modifier.width(200.dp).background(if (p.dark) Color(0xFF252528) else Color(0xFFF7F7F8), shape).border(0.5.dp, p.separator, shape).padding(vertical = 6.dp),
        ) { content() }
    }
}

@Composable
private fun HerPopoverRow(title: String, symbol: String, id: String, action: () -> Unit) {
    Row(
        Modifier.fillMaxWidth().tap(id = id, onClick = action).padding(horizontal = 18.dp, vertical = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Sym(symbol, 17.dp, color = colors.label)
        T(title, style = Type.body)
    }
}

/** A photo as a model reads it: JPEG, at most 2048 pixels on its longer side, at 0.85. */
private fun herJPEG(context: android.content.Context, uri: Uri): ByteArray? {
    val bytes = context.contentResolver.openInputStream(uri)?.use { it.readBytes() } ?: return null
    val image = BitmapFactory.decodeByteArray(bytes, 0, bytes.size) ?: return null
    val scale = min(1f, 2048f / max(image.width, image.height))
    val sized = if (scale < 1f) Bitmap.createScaledBitmap(image, (image.width * scale).toInt(), (image.height * scale).toInt(), true) else image
    return ByteArrayOutputStream().use { out ->
        sized.compress(Bitmap.CompressFormat.JPEG, 85, out)
        out.toByteArray()
    }
}

/** Words pasted too long for the field, as a file where the core can read it. */
private fun keepPasted(pasted: String): File? = runCatching {
    val dir = File(HermeshApp.instance.cacheDir, "her-files/${UUID.randomUUID()}").apply { mkdirs() }
    File(dir, herPastedName).apply { writeText(pasted) }
}.getOrNull()

/** A file picked, copied where the core can read it (until it was uploaded, or delivered later). */
internal fun keepPicked(context: android.content.Context, uri: Uri): File? = runCatching {
    var name = "file"
    context.contentResolver.query(uri, arrayOf(android.provider.OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
        if (c.moveToFirst()) c.getString(0)?.let { name = it }
    }
    val dir = File(HermeshApp.instance.cacheDir, "her-files/${UUID.randomUUID()}").apply { mkdirs() }
    val copy = File(dir, name)
    context.contentResolver.openInputStream(uri)?.use { input -> copy.outputStream().use { input.copyTo(it) } } ?: return null
    copy
}.getOrNull()

/**
 * A tool call waiting for the owner (the Mac's Approval), Her's own or a sub-agent's, in place of the composer: what Her
 * wants to do and why, the command or the change itself, and the answers. Several waiting are answered in order.
 */
@Composable
fun HerApprovalPanel(chat: HerChat, approval: HerApproval, agent: HerAgent?, waiting: Int) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    var picked by remember { mutableStateOf(ApprovalScope.Once) }
    var busy by remember { mutableStateOf(false) }
    var liveSheet by remember { mutableStateOf(false) }
    // A website's grants are a site's or every site's; an app's start with this (a Mac's desktop tools).
    val site = approval.grants.firstOrNull()?.takeIf { approval.grants.none { g -> g.authority == "script" || g.origin.startsWith("app://") } }?.origin?.replace("https://", "")
    val preview = herApprovalPreview(approval)
    val said = if (preview is HerApprovalPreview.Args && site == null) herSummaryParts(approval.summary) else null
    // Allowing more than this once, when the call can be: a site from now on, a permission for the conversation, or commands like it.
    val always: Triple<String, JSON, String>? = when {
        site != null -> Triple(L("Always Allow"), JSON.obj("type" to "approve_for_session", "grant" to 0, "persist" to true), L("Browsing and acting on this site won’t ask again; kept in this environment."))
        approval.grants.isNotEmpty() -> Triple(L("Always Allow"), JSON.obj("type" to "approve_for_session", "grant" to 0), L("Won’t ask again for this in this conversation."))
        approval.rule != null -> {
            val rule = approval.rule!!
            val note = herMeshProject(rule)?.let { L("Don’t ask again for %@", it) } ?: L("Commands starting with “%@” won’t ask again in this conversation.", rule.joinToString(" "))
            Triple(L("Always Allow"), JSON.obj("type" to "approve_for_session"), note)
        }
        approval.mode != null -> Triple(L("Always Allow"), JSON.obj("type" to "approve_for_session"), L("Calls like this one won’t ask again in this conversation."))
        else -> null
    }
    val canOfferFullAccess = !model.isDemo && chat.bot != null && chat.live?.permissionMode != "bypass-permissions"
    val scopes = availableApprovalScopes(always != null, canOfferFullAccess)
    val active = clampedApprovalScope(picked, scopes)
    val target = herCallTarget(approval.name, approval.args)
    val live = (agent?.view ?: chat.live)?.live?.tools?.firstOrNull { it.callID == approval.callID }
    val category = live?.category ?: herToolCategory(target.first)
    fun give(decision: JSON) {
        busy = true
        scope.launch {
            chat.op(herApprovalOp(approval, agent, decision))
            busy = false
        }
    }
    fun question(): String {
        if (site != null) return L("Allow Her to use %@?", site)
        approval.grants.firstOrNull { it.authority == "script" }?.let { return L("Run a script on %@?", it.origin.replace("https://", "")) }
        val obj = herToolObject(target.first, live?.title ?: target.first, category)
        return when (category) {
            "execute" -> L("Run this command?")
            "read" -> L("Read %@?", obj)
            "edit" -> L("Edit %@?", obj)
            "delete" -> L("Delete %@?", obj)
            "move" -> L("Move %@?", obj)
            "search" -> L("Search %@?", obj)
            "fetch" -> L("Fetch %@?", obj)
            else -> L("Call %@?", obj)
        }
    }
    val enabled = !busy && chat.convUp
    Column(
        Modifier.padding(start = 10.dp, end = 10.dp, bottom = 4.dp).fillMaxWidth().glass(Rounded(26.dp)).padding(12.dp).testTag("her-approval"),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Row(Modifier.padding(horizontal = 2.dp), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            Mark(20.dp)
            T(said?.first ?: question(), Modifier.weight(1f), style = Type.subheadline.semibold, maxLines = 2)
            if (waiting > 1) {
                T(L("1 of %lld", waiting.toLong()), Modifier.background(p.fill2, Capsule).padding(horizontal = 8.dp, vertical = 3.dp), style = Type.caption2.semibold.monospacedDigits, color = p.secondaryLabel)
            }
        }
        if (agent != null) T(L("Sub-agent · %@", agent.description.ifEmpty { agent.name }), Modifier.padding(horizontal = 2.dp), style = Type.caption, color = p.secondaryLabel)
        approval.reason?.let { T(it, Modifier.padding(horizontal = 2.dp), style = Type.caption, color = p.secondaryLabel) }
        Box(
            // 132 for what scrolls, as iOS's frame, and its padding round it.
            Modifier.fillMaxWidth().heightIn(max = 150.dp).background(p.code, Rounded(14.dp)).border(0.5.dp, p.separator, Rounded(14.dp))
                .verticalScroll(rememberScrollState()).padding(horizontal = 11.dp, vertical = 9.dp),
        ) {
            val mono = Type.footnote.monospaced
            androidx.compose.foundation.text.selection.SelectionContainer {
                when (preview) {
                    is HerApprovalPreview.Args -> T(said?.second ?: preview.text, style = mono)
                    is HerApprovalPreview.Command -> T(preview.command, style = mono)
                    is HerApprovalPreview.Diff -> Column(verticalArrangement = Arrangement.spacedBy(1.dp)) {
                        for ((sign, text) in preview.lines) T("$sign $text", style = mono, color = if (sign == '+') p.green else p.red)
                        if (preview.more > 0) T(L("%lld more lines", preview.more.toLong()), style = mono, color = p.secondaryLabel)
                    }
                    is HerApprovalPreview.Content -> Column(verticalArrangement = Arrangement.spacedBy(1.dp)) {
                        T(preview.lines.joinToString("\n"), style = mono)
                        if (preview.more > 0) T(L("%lld more lines", preview.more.toLong()), style = mono, color = p.secondaryLabel)
                    }
                }
            }
        }
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            ApprovalScopeBar(scopes, active, { picked = it }, "her", disabled = !enabled)
            val hint = when (active) {
                ApprovalScope.Once -> L("Allow this once and ask again next time.")
                ApprovalScope.Always -> always?.third
                ApprovalScope.FullAccess -> L("Her, sub-agents, and routines will act without asking.")
            }
            if (scopes.size > 1 && hint != null) T(hint, Modifier.padding(horizontal = 3.dp), style = Type.caption, color = if (active == ApprovalScope.FullAccess) p.orange else p.secondaryLabel)
            val machine = model.machines.firstOrNull { it.machineId == chat.machineID }
            val canOpenLive = machine?.let { herAnswers(it.her, "browser/live_start") } != false
            val sid = chat.live?.sessionID
            if (target.first == "browser_wait" && target.second["user"].string != null && canOpenLive && sid != null) {
                SmallButton(L("Open Remote Page"), Modifier.fillMaxWidth(), symbol = "globe", id = "her-approval-live-browser") { liveSheet = true }
                io.hermesh.android.ui.PresentedSheet(liveSheet, { liveSheet = false }, id = "her-live-browser") {
                    HerLiveBrowserSheet(chat, sid, target.second["tab"].string, target.second["user"].string, { liveSheet = false }) { give(JSON.obj("type" to "approve")) }
                }
            }
            ApprovalPrimaryButton(
                when (active) {
                    ApprovalScope.Once -> L("Allow Once")
                    ApprovalScope.Always -> always?.first ?: L("Always Allow")
                    ApprovalScope.FullAccess -> L("Turn On Full Access & Allow")
                },
                if (active == ApprovalScope.FullAccess) "bolt.fill" else null,
                active == ApprovalScope.FullAccess,
                when (active) {
                    ApprovalScope.Once -> "her-allow-once"
                    ApprovalScope.Always -> "her-allow-always"
                    ApprovalScope.FullAccess -> "her-allow-full"
                },
                enabled = enabled,
            ) {
                when (active) {
                    ApprovalScope.Once -> give(JSON.obj("type" to "approve"))
                    ApprovalScope.Always -> give(always?.second ?: JSON.obj("type" to "approve"))
                    ApprovalScope.FullAccess -> {
                        val bot = chat.bot
                        val api = model.api
                        if (bot != null && api != null) {
                            busy = true
                            scope.launch {
                                try {
                                    val r = Local.SetHerAssistantModeRequest.newBuilder().setMachineId(chat.machineID).setBotId(bot.id).setPermissionMode("bypass-permissions").build()
                                    api.call("SetHerAssistantMode", r, Local.SetHerAssistantModeResponse.parser(), 30)
                                    model.her.notePermissionMode(chat.machineID, "bypass-permissions")
                                    model.show(L("%@ has full access", bot.name))
                                    chat.op(herApprovalOp(approval, agent, JSON.obj("type" to "approve")))
                                } catch (e: kotlinx.coroutines.CancellationException) {
                                    throw e
                                } catch (e: Exception) {
                                    model.report(e)
                                } finally {
                                    busy = false
                                }
                            }
                        }
                    }
                }
            }
            T(
                L("Deny"),
                Modifier.fillMaxWidth().heightIn(min = 34.dp).tap(enabled = enabled, id = "her-deny") { give(JSON.obj("type" to "deny")) }.padding(top = 8.dp),
                style = Type.subheadline.medium, color = p.red, align = androidx.compose.ui.text.style.TextAlign.Center,
            )
        }
    }
}

/** Where the words go: Her, or the group or person of a chat place's conversation, as they go out there. */
private fun herComposerPlaceholder(model: io.hermesh.android.AppModel, chat: HerChat): String {
    // A place's conversation is the one this chat is for (her session, the session's provider ref).
    val s = chat.conversation?.takeIf { it.isNotEmpty() }?.let { ref -> model.sessions.firstOrNull { it.providerSessionRef == ref && it.hasHerSource() } }
    if (s != null) {
        val src = s.herSource
        return if (src.placeKind == "group") L("Message “%@”", src.placeName) else L("Message %@", src.placeName)
    }
    return L("Message %@", chat.bot?.name ?: "Her")
}
