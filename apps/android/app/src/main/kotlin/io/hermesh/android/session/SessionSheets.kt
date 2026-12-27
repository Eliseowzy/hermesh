package io.hermesh.android.session

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.net.Uri
import android.provider.OpenableColumns
import android.webkit.MimeTypeMap
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.scale
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.ProgressBarRangeInfo
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.progressBarRangeInfo
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.setProgress
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import hermesh.session.v1.SessionOuterClass.ModelCatalogEntry
import hermesh.session.v1.SessionOuterClass.ModelSelection
import hermesh.session.v1.SessionOuterClass.ProviderInstance
import hermesh.session.v1.SessionOuterClass.RunStatus
import hermesh.session.v1.SessionOuterClass.SessionProjection
import io.hermesh.android.Haptic
import io.hermesh.android.LocalModel
import io.hermesh.android.SessionChoices
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.DoneButton
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.GroupCard
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.SECTION_MARGIN
import io.hermesh.android.ui.Section
import io.hermesh.android.ui.SheetBar
import io.hermesh.android.ui.Styled
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.ToggleRow
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.EffortChange
import io.hermesh.sessions.HER_AGENT
import io.hermesh.sessions.ProviderUnusable
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.clampRuntimeMode
import io.hermesh.sessions.findModels
import io.hermesh.sessions.isRuntimeModeAllowed
import io.hermesh.sessions.orderedRuntimeModes
import io.hermesh.sessions.providerUnusable
import io.hermesh.sessions.providersForRole
import io.hermesh.sessions.reasoningOf
import io.hermesh.sessions.selectModel
import io.hermesh.sessions.withReasoning
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.ByteArrayOutputStream
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt

// The composer's sheets: the model and how hard it thinks, photos, files and the permission mode, and the branch a new
// session starts from. A port of SessionPage.swift's ModelSheet, ThinkingSlider, AttachSheet and BranchSheet.

/** The search field a list sheet shows under its bar (SwiftUI's searchable). */
@Composable
fun SearchField(query: String, onChange: (String) -> Unit, placeholder: String, id: String = "search-field") {
    val p = colors
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 16.dp).height(40.dp).background(p.tertiaryFill, Capsule).padding(horizontal = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(7.dp),
    ) {
        Sym("magnifyingglass", 17.dp, color = p.secondaryLabel)
        Styled(Type.body, p.label) {
            Field(query, onChange, placeholder, Modifier.weight(1f), id = id, corrections = false)
        }
        if (query.isNotEmpty()) {
            Box(Modifier.size(24.dp).tap(id = "$id-clear", label = L("Clear")) { onChange("") }, contentAlignment = Alignment.Center) {
                Sym("xmark.circle.fill", 17.dp, color = p.tertiaryLabel)
            }
        }
    }
}

/** A section whose header carries more than words (an agent's logo and name). */
@Composable
private fun HeaderSection(header: @Composable () -> Unit, rows: @Composable () -> Unit) {
    Column(Modifier.fillMaxWidth().padding(horizontal = SECTION_MARGIN).padding(top = 18.dp)) {
        Row(Modifier.padding(start = 20.dp, end = 20.dp, bottom = 7.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            Styled(Type.headline, colors.secondaryLabel) { header() }
        }
        GroupCard { rows() }
    }
}

// MARK: Model

/**
 * The provider a session's history is bound to, when the next selection would leave it: the next message then carries a
 * summary over to the other provider. Null when nothing would be carried over.
 */
fun crossProviderSwitchFrom(proj: SessionProjection?, current: ModelSelection, next: ModelSelection): String? {
    if (proj == null || !proj.hasSession() || next.instanceId.isEmpty() || next.instanceId == current.instanceId) return null
    val s = proj.session
    val hasHistory = s.activeProviderSessionId.isNotEmpty() || s.progress.turnCount > 0
    if (!hasHistory) return null
    var bound = proj.runsList.lastOrNull {
        it.status != RunStatus.RUN_STATUS_QUEUED && it.status != RunStatus.RUN_STATUS_ROLLED_BACK && it.modelSelection.instanceId.isNotEmpty()
    }?.modelSelection?.instanceId ?: ""
    if (bound.isEmpty()) bound = current.instanceId.ifEmpty { s.modelSelection.instanceId.ifEmpty { s.agent } }
    if (bound.isEmpty() || next.instanceId == bound) return null
    return bound
}

private data class PendingProviderSwitch(val fromName: String, val toName: String, val selection: ModelSelection, val changed: EffortChange?)

/** The model sheet: the models each agent offers, how hard the chosen one thinks, and a search over them. */
@Composable
fun ColumnScope.ModelSheet(st: SessionPageState, dismiss: () -> Unit) {
    val model = LocalModel.current
    val continuing = st.pickingContinuation
    val forHer = st.who == NewSessionWho.Her
    ModelSheet(
        providers = if (continuing) st.recoveryProviders else providersForRole(st.providers, forHer),
        selection = if (continuing) st.failedSelection else st.selection,
        projection = if (st.isNew) null else st.activeProjection,
        hasActiveBackgroundTasks = st.activeBgTasks.isNotEmpty(),
        continuing = continuing,
        stale = st.providersStale,
        preferredEffort = if (st.isNew && !forHer) SessionChoices.effort else null,
        machineName = st.machine?.machineName ?: "",
        projectAgents = if (forHer) emptyList() else st.projectAgents,
        onExplicitEffort = { if (st.isNew && !forHer && !model.isDemo) SessionChoices.rememberEffort(it) },
        pickModel = st::pickModel,
        dismiss = dismiss,
    )
}

@Composable
fun ColumnScope.ModelSheet(
    providers: List<ProviderInstance>,
    selection: ModelSelection,
    projection: SessionProjection?,
    hasActiveBackgroundTasks: Boolean,
    continuing: Boolean,
    stale: Boolean,
    preferredEffort: String?,
    machineName: String,
    projectAgents: List<String>,
    onExplicitEffort: (String) -> Unit,
    pickModel: (ModelSelection) -> Unit,
    dismiss: () -> Unit,
) {
    val model = LocalModel.current
    val p = colors
    var query by remember { mutableStateOf("") }
    var pendingSwitch by remember { mutableStateOf<PendingProviderSwitch?>(null) }

    fun changed(c: EffortChange, to: ModelSelection) {
        model.show(L("%@ has no “%@” level; thinking is now “%@”", modelTitle(providers, to), levelTitle(c.from), levelTitle(c.to)))
    }
    fun accept(sw: PendingProviderSwitch) {
        pendingSwitch = null
        pickModel(sw.selection)
        sw.changed?.let { changed(it, sw.selection) }
        dismiss()
    }
    fun pick(inst: ProviderInstance, m: ModelCatalogEntry) {
        val r = selectModel(providers, selection, inst.instanceId, m.slug, preferredEffort)
        val crossFrom = if (continuing) {
            selection.instanceId.takeIf { inst.instanceId != it && it.isNotEmpty() }
        } else crossProviderSwitchFrom(projection, selection, r.selection)
        if (crossFrom != null) {
            val fromName = providers.firstOrNull { it.instanceId == crossFrom }?.let { it.displayName.ifEmpty { crossFrom } } ?: agentTitle(crossFrom)
            pendingSwitch = PendingProviderSwitch(fromName, inst.displayName.ifEmpty { inst.instanceId }, r.selection, r.changed)
            return
        }
        pickModel(r.selection)
        r.changed?.let { changed(it, r.selection) }
        dismiss()
    }

    val sw = pendingSwitch
    if (continuing && sw != null) {
        SheetBar(L("Switch to %@?", sw.toName), close = null)
        LazyColumn(Modifier.weight(1f)) {
            item("switch") {
                Section {
                    ListRow { T(L("The workspace keeps your file changes. %@ will use a summary of this conversation to continue the task.", sw.toName), style = Type.body) }
                    if (hasActiveBackgroundTasks) ListRow { T(L("Background tasks in %@ will stop.", sw.fromName), style = Type.body) }
                    ButtonRow(L("Continue with %@", sw.toName), id = "model-switch-continue") { accept(sw) }
                    ButtonRow(L("Cancel"), id = "model-switch-cancel", medium = true) { pendingSwitch = null }
                }
            }
            listEnd()
        }
        return
    }

    val usable = providers.filter { inst ->
        providerUnusable(inst, if (inst.instanceId == HER_AGENT) emptyList() else projectAgents).let { it == null || it == ProviderUnusable.SignedOut }
    }
    val groups = if (query.isBlank()) usable.map { it to it.modelsList } else findModels(usable, query).map { it.provider to it.models }
    SheetBar(L("Model"), close = null) { DoneButton(id = "model-done", onClick = dismiss) }
    SearchField(query, { query = it }, L("Search models or Agents"), id = "model-search")
    LazyColumn(Modifier.weight(1f)) {
        if (stale) item("stale") {
            T(L("%@ is offline: these are the models last read there", machineName), Modifier.padding(start = 36.dp, end = 36.dp, top = 16.dp), style = Type.footnote, color = p.secondaryLabel)
        }
        if (usable.isEmpty()) item("none") {
            Section { ListRow { T(L("No models on %@ yet", machineName), style = Type.body, color = p.secondaryLabel) } }
        }
        val r = if (!continuing && query.isEmpty()) reasoningOf(providers, selection) else null
        if (r != null && r.choices.size > 1) item("thinking") {
            Section {
                ThinkingSlider(r.choices.map { it.id to levelTitle(it.id, it.label) }, r.value) { next ->
                    onExplicitEffort(next)
                    pickModel(withReasoning(selection, r.id, next))
                }
            }
        }
        for ((inst, models) in groups) item("provider-${inst.instanceId}") {
            HeaderSection(header = {
                Row(Modifier.testTag("provider-${inst.instanceId}"), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    AgentLogo(inst.instanceId, 16.dp)
                    T(inst.displayName)
                    if (providerUnusable(inst, projectAgents) == ProviderUnusable.SignedOut) T("· " + L("Signed out"))
                }
            }) {
                for (m in models) {
                    ListRow(onClick = { pick(inst, m) }, id = "model-${m.slug}") {
                        T(m.name, style = Type.body)
                        if (inst.instanceId == HER_AGENT && m.isDefault) T(L("Default"), style = Type.caption2, color = p.secondaryLabel)
                        else if (m.badge.isNotEmpty()) T(L("New"), style = Type.caption2, color = p.accent)
                        Spacer(Modifier.weight(1f))
                        if (selection.instanceId == inst.instanceId && selection.model == m.slug) Sym("checkmark", 17.dp, color = p.accent)
                    }
                }
            }
        }
        if (usable.isNotEmpty() && groups.isEmpty()) item("no-match") {
            Section { ListRow { T(L("No matching models"), style = Type.body, color = p.secondaryLabel) } }
        }
        listEnd()
    }
    if (!continuing && sw != null) {
        Alert(
            L("Switch to %@?", sw.toName),
            if (hasActiveBackgroundTasks) {
                L("Workspace file changes are kept. On your next message, running background tasks in %@ will stop and earlier conversation will be summarized for %@.", sw.fromName, sw.toName)
            } else {
                L("Workspace file changes are kept. On your next message, earlier conversation with %@ will be summarized for %@ without full raw tool outputs.", sw.fromName, sw.toName)
            },
            dismiss = { pendingSwitch = null },
            buttons = listOf(AlertButton(L("Switch to %@", sw.toName), id = "model-switch-confirm") { accept(sw) }, AlertButton(L("Cancel"), AlertButton.Role.CANCEL)),
        )
    }
}

/** How hard the model thinks: its levels side by side, a glass knob on the chosen one that drags along them. */
@Composable
private fun ThinkingSlider(levels: List<Pair<String, String>>, value: String, set: (String) -> Unit) {
    val p = colors
    val density = LocalDensity.current
    val last = levels.size - 1
    val chosen = levels.indexOfFirst { it.first == value }.coerceAtLeast(0)
    val pad = with(density) { 4.dp.toPx() }
    var width by remember { mutableIntStateOf(0) }
    var dragged by remember { mutableStateOf<Float?>(null) }
    val column = if (width > 0) (width - pad * 2) / levels.size else 1f
    val x = dragged ?: (chosen * column)
    val shown = (x / column).roundToInt().coerceIn(0, last)
    val drawnX by animateFloatAsState(
        x,
        if (dragged != null) spring(stiffness = Spring.StiffnessHigh) else spring(dampingRatio = 0.62f, stiffness = 300f),
        label = "thinking-x",
    )
    val grow by animateFloatAsState(if (dragged != null) 1f else 0f, spring(dampingRatio = 0.7f, stiffness = 500f), label = "thinking-grow")
    val currentSet by rememberUpdatedState(set)
    var firstShown by remember { mutableStateOf(true) }
    LaunchedEffect(shown) {
        if (firstShown) firstShown = false else Haptic.SELECTION.play()
    }
    Column(
        Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 17.dp).testTag("model-thinking").semantics(mergeDescendants = true) {
            contentDescription = L("Reasoning Effort")
            stateDescription = levels[chosen].second
            progressBarRangeInfo = ProgressBarRangeInfo(chosen.toFloat(), 0f..last.toFloat(), steps = max(0, last - 1))
            setProgress { target ->
                currentSet(levels[target.roundToInt().coerceIn(0, last)].first)
                true
            }
        },
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Sym("gauge.with.dots.needle.67percent", 17.dp, color = p.secondaryLabel)
            T(L("Reasoning Effort"), style = Type.subheadline)
        }
        Box(
            Modifier.fillMaxWidth().height(46.dp).background(p.fill2, Capsule).onSizeChanged { width = it.width }
                .pointerInput(levels.size, width) {
                    fun along(px: Float) = min(max(px - pad - column / 2, 0f), column * last)
                    awaitEachGesture {
                        val down = awaitFirstDown()
                        dragged = along(down.position.x)
                        var lastX = down.position.x
                        while (true) {
                            val e = awaitPointerEvent()
                            val c = e.changes.firstOrNull { it.id == down.id } ?: break
                            if (!c.pressed) break
                            c.consume()
                            lastX = c.position.x
                            dragged = along(lastX)
                        }
                        currentSet(levels[(along(lastX) / column).roundToInt().coerceIn(0, last)].first)
                        dragged = null
                    }
                },
        ) {
            if (width > 0) {
                val knobW = with(density) { column.toDp() }
                Box(
                    Modifier.offset { IntOffset((pad + drawnX).roundToInt(), 0) }.width(knobW).fillMaxHeight().padding(vertical = 4.dp)
                        .graphicsLayer {
                            scaleX = 1f + 0.14f * grow
                            scaleY = 1f + 0.22f * grow
                        }
                        .shadow(3.dp, Capsule)
                        .background(if (p.dark) Color(0xFF636366) else Color.White, Capsule),
                )
            }
            Row(Modifier.fillMaxWidth().fillMaxHeight().padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                levels.forEachIndexed { i, (_, title) ->
                    T(
                        title,
                        Modifier.weight(1f).scale(if (i == shown) 1f + 0.1f * grow else 1f),
                        style = if (i == shown) Type.subheadline.semibold else Type.subheadline,
                        color = if (i == shown) p.label else p.secondaryLabel,
                        maxLines = 1,
                        align = TextAlign.Center,
                    )
                }
            }
        }
    }
}

// MARK: Attach

/** Photos and files for the next message, and the permission mode the session runs in. */
@Composable
fun ColumnScope.AttachSheet(st: SessionPageState, add: (photos: Boolean) -> Unit) {
    val p = colors
    Column(Modifier.testTag("thread-attach-sheet").padding(top = 10.dp, bottom = 16.dp)) {
        // The sheet's grabber stands for its bar, as on iOS (presentationDragIndicator).
        Box(Modifier.align(Alignment.CenterHorizontally).padding(bottom = 10.dp).size(36.dp, 5.dp).background(p.tertiaryLabel, Capsule))
        Row(Modifier.fillMaxWidth().padding(horizontal = SECTION_MARGIN), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            AttachTile(L("Photos"), "photo.on.rectangle", "thread-attach-photos", Modifier.weight(1f)) { add(true) }
            AttachTile(L("Files"), "folder", "thread-attach-files", Modifier.weight(1f)) { add(false) }
        }
        val current = clampRuntimeMode(st.mode, st.ceiling)
        Section(L("Permission mode")) {
            for (m in orderedRuntimeModes) {
                val allowed = isRuntimeModeAllowed(m, st.ceiling)
                ListRow(Modifier.alpha(if (allowed) 1f else 0.45f), onClick = { st.setMode(m) }, id = "thread-mode-${m.number}", enabled = allowed) {
                    Sym("checkmark", 15.dp, Modifier.align(Alignment.Top).padding(top = 3.dp).alpha(if (current == m) 1f else 0f), color = p.accent)
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        T(modeTitle(m), style = Type.body)
                        T(if (allowed) modeHint(m) else L("Above the limit this machine or grant allows"), style = Type.footnote, color = p.secondaryLabel)
                    }
                }
            }
        }
    }
}

@Composable
private fun AttachTile(title: String, symbol: String, id: String, modifier: Modifier, onClick: () -> Unit) {
    val p = colors
    Column(
        modifier.background(p.secondaryGroupedBackground, Rounded(16.dp)).tap(id = id, label = title, onClick = onClick).padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Sym(symbol, 22.dp, color = p.accent)
        T(title, style = Type.body)
    }
}

/**
 * The system's photo and file pickers for the composer, and what they pick uploaded to the session's machine. Returns
 * what opens one: Photos, or (false) Files, after the attach sheet has gone down.
 */
@Composable
fun rememberAttachPickers(st: SessionPageState): (Boolean) -> Unit {
    val context = LocalContext.current
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    fun uploadAll(uris: List<Uri>, photos: Boolean) {
        if (uris.isEmpty()) return
        val targetKey = st.draftKey
        val targetMachineID = st.effectiveMachineID
        st.uploading += uris.size
        scope.launch {
            for (uri in uris) {
                val picked = withContext(Dispatchers.IO) { readPicked(context, uri, photos) }
                if (picked != null) {
                    st.upload(picked.name, picked.mime, picked.data, targetKey, targetMachineID)
                } else {
                    model.show(L("Couldn’t read %@", displayName(context, uri) ?: uri.lastPathSegment.orEmpty()))
                }
                st.uploading -= 1
            }
        }
    }
    val photos = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(10)) { uploadAll(it, photos = true) }
    val files = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uploadAll(it, photos = false) }
    return { wantPhotos ->
        st.attaching = false
        scope.launch {
            delay(400)
            if (wantPhotos) photos.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly))
            else files.launch(arrayOf("*/*"))
        }
    }
}

private class Picked(val name: String, val mime: String, val data: ByteArray)

private fun displayName(context: android.content.Context, uri: Uri): String? = runCatching {
    context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
        if (c.moveToFirst()) c.getString(0) else null
    }
}.getOrNull()

/** A picked photo as a JPEG of at most 2048 pixels a side (as iOS sends one), or a file as it is. */
private fun readPicked(context: android.content.Context, uri: Uri, photo: Boolean): Picked? {
    val data = runCatching { context.contentResolver.openInputStream(uri)?.use { it.readBytes() } }.getOrNull() ?: return null
    if (photo) {
        val jpeg = jpeg(data) ?: return null
        return Picked(L("Photo") + ".jpg", "image/jpeg", jpeg)
    }
    val name = displayName(context, uri) ?: uri.lastPathSegment ?: "file"
    val mime = context.contentResolver.getType(uri)
        ?: MimeTypeMap.getSingleton().getMimeTypeFromExtension(name.substringAfterLast('.', "").lowercase())
        ?: "application/octet-stream"
    return Picked(name, mime, data)
}

private fun jpeg(data: ByteArray): ByteArray? {
    val image = BitmapFactory.decodeByteArray(data, 0, data.size) ?: return null
    val scale = min(1f, 2048f / max(image.width, image.height))
    val sized = if (scale < 1f) Bitmap.createScaledBitmap(image, (image.width * scale).roundToInt(), (image.height * scale).roundToInt(), true) else image
    return ByteArrayOutputStream().use { out ->
        sized.compress(Bitmap.CompressFormat.JPEG, 85, out)
        out.toByteArray()
    }
}

// MARK: Branch

/** The branch a new session starts from (a worktree's base) or works on (the project folder itself). */
@Composable
fun ColumnScope.BranchSheet(st: SessionPageState, branches: SessionBranches, dismiss: () -> Unit) {
    val p = colors
    val place = st.place
    var query by remember { mutableStateOf("") }
    val chosen = place.chosen(branches)
    val q = query.trim().lowercase()
    fun order(n: String) = if (n == branches.current) 0 else if (n == branches.default) 1 else 2
    val seen = HashSet<String>()
    val list = (listOf(branches.current, branches.default) + branches.all)
        .filter { it.isNotEmpty() && !it.startsWith("hermesh/") && seen.add(it) && (q.isEmpty() || q in it.lowercase()) }
        .sortedWith(compareBy<String>({ order(it) }, { it }))
    SheetBar(if (place.worktree) L("Base branch") else L("Branch to work on"), close = null) { DoneButton(id = "branch-done", onClick = dismiss) }
    SearchField(query, { query = it }, L("Search branches"), id = "branch-search")
    LazyColumn(Modifier.weight(1f)) {
        if (place.worktree) item("remote") {
            Section {
                ToggleRow(
                    L("Start from remote"), place.fromRemote, { st.applyPlace(place.copy(fromRemote = it)) }, id = "branch-remote",
                    subtitle = L("Fetches the latest commits first, then branches from them"),
                )
            }
        } else if (chosen != branches.current) item("note") {
            T(
                L("The project folder switches to this branch before the session starts; it can’t while there are uncommitted changes."),
                Modifier.padding(start = 36.dp, end = 36.dp, top = 16.dp).testTag("branch-switch-note"), style = Type.footnote, color = p.orange,
            )
        }
        item("branches") {
            Section {
                for (n in list) {
                    val tags = listOfNotNull(
                        L("Current").takeIf { n == branches.current }, L("Default").takeIf { n == branches.default }, L("Worktree").takeIf { n in branches.inWorktrees },
                    )
                    val blocked = !place.worktree && n in branches.inWorktrees && n != branches.current
                    ListRow(Modifier.alpha(if (blocked) 0.45f else 1f), onClick = {
                        st.applyPlace(if (place.worktree) place.copy(base = n) else place.copy(on = n))
                        dismiss()
                    }, id = "branch-item-$n", enabled = !blocked) {
                        Sym("point.topleft.down.to.point.bottomright.curvepath", 17.dp, color = p.secondaryLabel)
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            T(n, style = Type.body.monospaced, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                            if (blocked) T(L("Checked out in another worktree"), style = Type.caption, color = p.secondaryLabel)
                            else if (tags.isNotEmpty()) T(tags.joinToString(" · "), style = Type.caption, color = p.secondaryLabel)
                        }
                        if (n == chosen) Sym("checkmark", 17.dp, color = p.accent)
                    }
                }
                if (list.isEmpty()) ListRow { T(L("No matching branches"), style = Type.body, color = p.secondaryLabel) }
            }
        }
        listEnd()
    }
}
