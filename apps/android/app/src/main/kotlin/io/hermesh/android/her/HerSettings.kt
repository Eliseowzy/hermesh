package io.hermesh.android.her

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.ExitTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.blur
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.LifecycleResumeEffect
import hermesh.local.v1.Local
import io.hermesh.android.AppPrefs
import io.hermesh.android.Expectation
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.links.effortName
import io.hermesh.android.links.hasRemoteDesktop
import io.hermesh.android.signingTimeout
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.BadgeSize
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.ConfirmAnchor
import io.hermesh.android.ui.EnvironmentBadge
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Segmented
import io.hermesh.android.ui.Switch
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.bold
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.confirmAnchor
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.section
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.her.HerAbilityCalls
import io.hermesh.her.HerMachine
import io.hermesh.her.HerRoutineDot
import io.hermesh.her.JSON
import io.hermesh.her.herAnswers
import io.hermesh.her.herBusy
import io.hermesh.her.herLacksGrant
import io.hermesh.her.herReachable
import io.hermesh.her.herRoutineDot
import io.hermesh.kit.L
import io.hermesh.kit.SigningPreview
import kotlinx.coroutines.launch

/** The calls of the console's pages, on the environment's connection, each on a request of its own (callAlone): a page asks at once, not after the environment's connection has opened through the relay. */
val HerChat.abilities: HerAbilityCalls get() = HerAbilityCalls { m, p -> callAlone(m, p) }

/** A thinking level as the Mac's thinking menu names it. */
fun herThinkingName(l: String): String = when (l) {
    "default" -> L("Default")
    "off" -> L("No Thinking")
    "on" -> L("Thinking On")
    "minimal" -> L("Minimal")
    else -> effortName(l)
}

/** The three tabs of Her's page. */
enum class HerTab(val raw: String) { WORK("work"), ABILITIES("abilities"), SETTINGS("settings") }

/**
 * Her's page (docs/her-panel-demo.html), from her mark: her name, and under it three tabs, one kind of thing in each.
 * Work: what she is doing (Progress), the files she sent and her scheduled tasks. Abilities: what she remembers, her
 * skills, the apps and services she is connected to, and whether she searches the web and uses browsers. Settings:
 * her model, whether she asks before acting, her notifications, her environment, and clearing her conversation. Each
 * card is only a way in, with at most a word of how it stands; what it holds is on its page. Remote Desktop, used
 * often, is the glass button at the top right. A Her that is on without her grant (docs/her-mesh.md §3.4) has one
 * more row, which signs it. As iOS's HerSettings.swift.
 */
@Composable
fun HerSettings() {
    val model = LocalModel.current
    if (model.isDemo) {
        Page(L("Her")) {
            section("demo", L("Demo Mode")) {
                ListRow { T(L("Her uses preset sample tasks in this demo. No model, account, computer or service is connected."), style = Type.body) }
                ButtonRow(L("Progress")) { model.path = model.path + Route.Progress }
            }
            section("own") {
                ListRow {
                    T(L("In your own workspace, Her can use memory, files, scheduled tasks and connected tools on your Mac or Linux computer. Exit the demo to configure them."), style = Type.body)
                }
            }
            listEnd()
        }
        return
    }
    HerEnvironmentPage { chat, machine -> androidx.compose.runtime.key(chat) { HerPageBody(chat, machine) } }
}

@Composable
private fun HerPageBody(chat: HerChat, machine: HerMachine) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    val tab = HerTab.entries.firstOrNull { it.raw == AppPrefs.string("herTab") } ?: HerTab.WORK
    // What the Abilities tab's cards say of web search and the browsers, once read.
    var searching by remember { mutableStateOf<Boolean?>(null) }
    var browsing by remember { mutableStateOf<Boolean?>(null) }
    // Her remembers nothing yet: the Memory card says so, as her settings' row did.
    var memoryEmpty by remember { mutableStateOf<Boolean?>(null) }
    // Her's chat channels, for their card.
    var channels by remember { mutableStateOf<io.hermesh.her.HerChannels?>(null) }
    // Moves each time the page shows again, back from one of its pages: what the cards say is read again.
    var shown by remember { mutableIntStateOf(0) }
    val connectors = remember { HerConnectorsState(chat) }
    var fullAccess by remember { mutableStateOf(false) }
    var clearing by remember { mutableStateOf(false) }
    val clearFrom = remember { ConfirmAnchor() }
    var granting by remember { mutableStateOf(false) }
    LifecycleResumeEffect(Unit) {
        shown += 1
        onPauseOrDispose {}
    }
    LaunchedEffect(model.path.size) { if (model.path.lastOrNull() == Route.HerSettings) shown += 1 }
    HerLoadsConnectors(connectors)
    LaunchedEffect(herReachable(machine), chat.envUp, chat.settingsChanged, tab == HerTab.ABILITIES, shown) {
        if (!herReachable(machine) || tab != HerTab.ABILITIES) return@LaunchedEffect
        // Web search and the browsers at once, on requests of their own; her memory on her connection, as its page reads it.
        if (herAnswers(machine.her, "web_search/status") != false) searching = runCatching { chat.abilities.search() }.getOrNull()?.enabled
        if (herAnswers(machine.her, "browser/status") != false) browsing = runCatching { chat.abilities.browser() }.getOrNull()?.controlling
        val bot = chat.bot
        if (chat.envUp && bot != null && herAnswers(machine.her, "bots/memory") != false) memoryEmpty = runCatching { HerMemory.load(chat, bot.id) }.getOrNull()?.isEmpty
        // The channels again every ten seconds while the tab shows: nothing says when they change.
        while (herAnswers(machine.her, "channels/list") != false) {
            runCatching { chat.channels.list() }.getOrNull()?.let { channels = it }
            kotlinx.coroutines.delay(10_000)
        }
    }
    val name = chat.bot?.name ?: "Her"

    /** How freely Her acts (SetHerAssistantMode): her conversation says so once it is set. */
    fun setMode(mode: String) {
        val bot = chat.bot ?: return
        val api = model.api ?: return
        val r = Local.SetHerAssistantModeRequest.newBuilder().setMachineId(machine.machineId).setBotId(bot.id).setPermissionMode(mode).build()
        scope.launch {
            try {
                api.call("SetHerAssistantMode", r, Local.SetHerAssistantModeResponse.parser(), 30)
                model.her.notePermissionMode(machine.machineId, mode)
                if (mode == "bypass-permissions") model.show(L("%@ has full access", bot.name))
            } catch (e: Exception) {
                model.report(e)
            }
        }
    }

    Page(
        "",
        Modifier.testTag("her-settings"),
        trailing = {
            if (machine.hasRemoteDesktop && !machine.status.screen.off && model.api?.live != null) {
                Row(
                    Modifier.height(44.dp).glass(Capsule).tap(enabled = machine.online, id = "her-computer-control", label = L("Remote Desktop")) { model.openRemoteDesktop(machine) }
                        .padding(horizontal = 14.dp).alpha(if (machine.online) 1f else 0.4f),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Sym("display", 15.dp, color = p.label)
                    T(L("Remote Desktop"), style = Type.subheadline.medium)
                }
            }
        },
    ) {
        item(key = "head") {
            Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
                HerAvatar(88.dp, busy = chat.live?.let { herBusy(it) } ?: false)
                T(name, style = Type.title2.semibold)
                Box(Modifier.offset(y = (-4).dp)) { HerRunsOn(machine) }
            }
        }
        item(key = "tabs") {
            val bot = chat.bot
            val dot = bot?.let { herRoutineDot(it.routines, model.her.seenFailures(machine.machineId, it.id)) }
            Box(Modifier.padding(horizontal = 16.dp).padding(top = 8.dp)) { HerTabs(tab, dot == HerRoutineDot.FAILED) { AppPrefs.set("herTab", it.raw) } }
        }
        item(key = "tab") {
            // The tab left goes at once; the one chosen comes in.
            AnimatedContent(
                tab,
                Modifier.padding(horizontal = 16.dp).padding(top = 4.dp, bottom = 32.dp),
                transitionSpec = { (fadeIn(tween(280)) + slideInVertically(tween(280)) { 18 }) togetherWith ExitTransition.None },
                label = "tab",
            ) { t ->
                when (t) {
                    HerTab.WORK -> WorkTab(chat, machine)
                    HerTab.ABILITIES -> AbilitiesTab(machine, connectors, searching, browsing, memoryEmpty, channels)
                    HerTab.SETTINGS -> SettingsTab(chat, machine, granting, { granting = it }, { fullAccess = true }, ::setMode, clearFrom) { clearing = true }
                }
            }
        }
        listEnd()
    }
    // What full access means, before it is turned on (the Mac's AccessSheet).
    if (fullAccess) {
        Alert(
            L("Give “%@” full access?", name),
            L("It acts on %@ without asking you, and so do the agents and scheduled tasks it starts. Her reads web pages and messages from anyone, so turn this on only if you trust everything on that machine to it.", machine.machineName),
            { fullAccess = false },
            buttons = listOf(AlertButton(L("Cancel"), AlertButton.Role.CANCEL), AlertButton(L("Turn On Full Access"), AlertButton.Role.DESTRUCTIVE) { setMode("bypass-permissions") }),
        )
    }
    if (clearing) {
        Alert(
            L("Clear your chat with “%@”?", name), L("The chat history is cleared and the work it is doing stops. What it remembers, its files, scheduled tasks and settings stay."), { clearing = false },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Clear"), AlertButton.Role.DESTRUCTIVE) {
                    val bot = chat.bot
                    if (bot != null) scope.launch {
                        try {
                            chat.callAlone("bots/clear", JSON.obj("bot_id" to JSON.Str(bot.id)))
                            model.show(L("Chat cleared"))
                        } catch (e: Exception) {
                            model.show(e.message ?: "")
                        }
                    }
                },
            ),
            from = clearFrom,
        )
    }
}

// Work

@Composable
private fun WorkTab(chat: HerChat, machine: HerMachine) {
    val model = LocalModel.current
    val bot = chat.bot
    val older = herAnswers(machine.her, "deliveries/list") == false
    val dot = bot?.let { herRoutineDot(it.routines, model.her.seenFailures(machine.machineId, it.id)) }
    val routines = when (dot) {
        HerRoutineDot.FAILED -> HerEntryStatus.Attention(L("Last run failed"))
        HerRoutineDot.RUNNING -> HerEntryStatus.Active(L("Running…"))
        null -> null
    }
    val newFiles = bot?.newDeliveries ?: 0
    // Progress is no card here: a button over her conversation, as often as it is looked at (docs/her-team.md §15).
    HerEntryCards {
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            HerEntryCard(
                L("Files"), "tray", "her-files",
                if (older) HerEntryStatus.Attention(L("Needs Update")) else if (newFiles > 0) HerEntryStatus.Plain(L("%lld new", newFiles.toLong())) else null,
            ) { model.path = model.path + Route.HerFiles }
            HerEntryCard(L("Scheduled Tasks"), "clock", "her-routines", routines) { model.path = model.path + Route.Routines }
        }
    }
}

// Abilities

@Composable
private fun AbilitiesTab(machine: HerMachine, connectors: HerConnectorsState, searching: Boolean?, browsing: Boolean?, memoryEmpty: Boolean?, channels: io.hermesh.her.HerChannels?) {
    val model = LocalModel.current
    val lacksMemory = herAnswers(machine.her, "bots/memory") == false
    val lacksSkills = herAnswers(machine.her, "skills/list") == false
    fun onOff(on: Boolean) = HerEntryStatus.Plain(if (on) L("her.status.on") else L("her.status.off"))
    HerEntryCards {
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            HerEntryCard(
                L("Memory"), "brain", "her-memory",
                if (lacksMemory) HerEntryStatus.Attention(L("Needs Update")) else if (memoryEmpty == true) HerEntryStatus.Plain(L("Nothing Yet")) else null,
            ) { model.path = model.path + Route.HerMemory }
            HerEntryCard(L("Skills"), "book", "her-skills", if (lacksSkills) HerEntryStatus.Attention(L("Needs Update")) else null) { model.path = model.path + Route.HerSkills }
        }
        HerConnectorTray(connectors)
        if (herAnswers(machine.her, "channels/list") != false) {
            val status = when (val c = channels?.card) {
                is io.hermesh.her.HerChannelsCard.Attention -> HerEntryStatus.Attention(L("%lld need attention", c.count))
                is io.hermesh.her.HerChannelsCard.On -> HerEntryStatus.Plain(L("%lld connected", c.count))
                io.hermesh.her.HerChannelsCard.Empty -> HerEntryStatus.Plain(L("None Yet"))
                null -> null
            }
            HerEntryCardBody(Modifier.fillMaxWidth(), L("Channels"), "bubble.left.and.text.bubble.right", "her-channels", status) { model.path = model.path + Route.HerChannels }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            HerEntryCard(L("Web Search"), "magnifyingglass", "her-search", searching?.let(::onOff)) { model.path = model.path + Route.HerSearch }
            HerEntryCard(L("Browser"), "macwindow", "her-browser", browsing?.let(::onOff)) { model.path = model.path + Route.HerBrowser }
        }
    }
}

// Settings

@Composable
private fun SettingsTab(
    chat: HerChat,
    machine: HerMachine,
    granting: Boolean,
    setGranting: (Boolean) -> Unit,
    askFullAccess: () -> Unit,
    setMode: (String) -> Unit,
    clearFrom: ConfirmAnchor,
    clear: () -> Unit,
) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    Column(Modifier.padding(top = 10.dp)) {
        if (herLacksGrant(machine)) {
            HerGroup(herGrantNote) {
                HerRow(
                    id = "her-allow-mesh", enabled = !granting && herReachable(machine),
                    onClick = {
                        // Lets Her use the owner's computers: SetHer once more, which signs her grant alone. The row said what it gives, so verification asks at once; her machine then says she holds it, and the row goes.
                        val api = model.api
                        if (api != null) {
                            setGranting(true)
                            model.signer.expect(Expectation.Types(setOf(SigningPreview.ADMIN_COMMAND, SigningPreview.GRANT)))
                            val r = Local.SetHerRequest.newBuilder().setMachineId(machine.machineId).setEnabled(true).build()
                            scope.launch {
                                try { api.call("SetHer", r, Local.SetHerResponse.parser(), signingTimeout) } catch (e: Exception) { model.report(e) }
                                setGranting(false)
                            }
                        }
                    },
                ) { T(L("Let Her use your computers"), style = Type.body, color = p.accent) }
            }
        }
        HerGroup(L("The agents and scheduled tasks Her starts work the same way, while you are away as well. Off, no device notifies you of Her; what is unread still shows.")) {
            HerRow(id = "her-model-page", chevron = true, onClick = { model.path = model.path + Route.HerModel }) {
                T(L("Model"), style = Type.body)
                Spacer(Modifier.weight(1f).widthIn(min = 12.dp))
                T(modelLine(chat), style = Type.body, color = p.secondaryLabel, maxLines = 1)
            }
            val s = chat.live
            if (s != null) {
                HerDivider()
                HerRow(id = "her-mode") {
                    T(L("Before Acting"), Modifier.padding(end = 6.dp), style = Type.body)
                    val current = when (s.permissionMode) {
                        "bypass-permissions" -> "bypass-permissions"
                        "auto" -> "auto"
                        else -> "manual"
                    }
                    Segmented(
                        listOf("manual" to L("Ask Me"), "auto" to L("Auto"), "bypass-permissions" to L("Full Access")), current, Modifier.weight(1f),
                    ) { next -> if (next == "bypass-permissions") askFullAccess() else if (next != s.permissionMode) setMode(next) }
                }
            }
            val bot = chat.bot
            if (bot != null) {
                HerDivider()
                HerRow(id = "her-notifications", onClick = {
                    scope.launch {
                        try { chat.callAlone("bots/update", JSON.obj("bot_id" to JSON.Str(bot.id), "muted" to JSON.Bool(!bot.muted))) } catch (e: Exception) { model.show(e.message ?: "") }
                    }
                }) {
                    T(L("Notifications"), Modifier.weight(1f), style = Type.body)
                    Switch(!bot.muted)
                }
            }
        }
        HerGroup {
            HerRow(id = "her-environment", chevron = true, onClick = { model.path = model.path + Route.HerEnvironment }) {
                T(L("Environment"), style = Type.body)
                Spacer(Modifier.weight(1f).widthIn(min = 12.dp))
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    EnvironmentBadge(machine, BadgeSize.SM, tiled = false)
                    T(machine.machineName, style = Type.body, color = p.secondaryLabel, maxLines = 1)
                }
            }
        }
        if (chat.bot != null) {
            HerGroup {
                HerRow(id = "her-clear", modifier = Modifier.confirmAnchor(clearFrom), onClick = clear) { T(L("Clear Conversation"), style = Type.body, color = p.red) }
            }
        }
    }
}

/** The model and, when it offers levels, how hard it thinks: "GPT-5.5 · High". */
private fun modelLine(chat: HerChat): String {
    val s = chat.live ?: return ""
    val title = chat.models.title(s.model)
    return if (chat.models.thinkingLevels(s.model).isEmpty()) title else "$title · ${herThinkingName(s.thinking)}"
}

/** The tabs under her name: a capsule of three, the one shown filled. */
@Composable
private fun HerTabs(tab: HerTab, workAttention: Boolean, set: (HerTab) -> Unit) {
    val p = colors
    Row(Modifier.padding(vertical = 10.dp).fillMaxWidth().background(p.secondaryGroupedBackground, Capsule).padding(4.dp), horizontalArrangement = Arrangement.spacedBy(2.dp)) {
        for (t in HerTab.entries) {
            val on = t == tab
            val (title, symbol) = when (t) {
                HerTab.WORK -> L("Work") to "checklist"
                HerTab.ABILITIES -> L("Abilities") to "puzzlepiece.extension"
                HerTab.SETTINGS -> L("Settings") to "gearshape"
            }
            Row(
                Modifier.weight(1f).heightIn(min = 44.dp).then(if (on) Modifier.background(p.fill3, Capsule) else Modifier)
                    .semantics { selected = on }.tap(id = "her-tab-${t.raw}", label = title) { set(t) },
                horizontalArrangement = Arrangement.spacedBy(5.dp, Alignment.CenterHorizontally),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Sym(symbol, 15.dp, color = if (on) p.label else p.secondaryLabel)
                T(title, style = if (on) Type.subheadline.semibold else Type.subheadline.medium, color = if (on) p.label else p.secondaryLabel, maxLines = 1)
                if (t == HerTab.WORK && workAttention && tab != HerTab.WORK) Box(Modifier.size(7.dp).background(p.orange, CircleShape))
            }
        }
    }
}

/** The cards of a tab: panes of glass over a field of Her's own colours, which reaches past them. */
@Composable
private fun HerEntryCards(content: @Composable () -> Unit) {
    var area by remember { mutableStateOf<LayoutCoordinates?>(null) }
    Column(
        Modifier.padding(top = 14.dp).fillMaxWidth().onGloballyPositioned { area = it },
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) { CompositionLocalProvider(LocalHerCardsArea provides area) { content() } }
}

/** The cards' area, which their colours are drawn across. */
private val LocalHerCardsArea = compositionLocalOf<LayoutCoordinates?> { null }

/**
 * Her's colours behind a card's glass, and only there: the part of one field, drawn across the cards' area, that the
 * card covers. The page around the cards, the gaps between them included, keeps its own background.
 */
@Composable
private fun HerCardField(modifier: Modifier = Modifier) {
    val dark = colors.dark
    val area = LocalHerCardsArea.current
    var at by remember { mutableStateOf(Offset.Zero) }
    Canvas(
        modifier.onGloballyPositioned { me -> area?.takeIf { it.isAttached }?.let { at = it.localPositionOf(me, Offset.Zero) } }
            .blur(40.dp).alpha(if (dark) 0.85f else 0.75f),
    ) {
        val w = area?.size?.width?.toFloat() ?: size.width
        val h = area?.size?.height?.toFloat() ?: size.height
        val r = minOf(w, h * 1.6f)
        for ((rgb, x, y, k) in listOf(
            Quad(0x8f9bf0, 0.16f, 0.16f, 0.4f), Quad(0xf29bc0, 0.84f, 0.22f, 0.36f), Quad(0x7fc4ea, 0.56f, 0.62f, 0.42f), Quad(0xb59cf2, 0.14f, 0.9f, 0.38f),
        )) {
            drawCircle(Color(0xFF000000.toInt() or rgb), r * k, Offset(w * x, h * y) - at)
        }
    }
}

/** A card's glass over Her's colours: clear enough that they show through, as iOS's regular glass over them. */
@Composable
private fun Modifier.herCardGlass(shape: androidx.compose.ui.graphics.Shape): Modifier {
    val dark = colors.dark
    return glass(
        shape,
        if (dark) Color(0xFF2A2A2E).copy(alpha = 0.55f) else Color.White.copy(alpha = 0.55f),
        if (dark) Color.White.copy(alpha = 0.12f) else Color.Black.copy(alpha = 0.06f),
    )
}

private data class Quad(val rgb: Int, val x: Float, val y: Float, val k: Float)

/** What a card says of how its page stands, when it says anything. */
sealed class HerEntryStatus {
    data class Plain(val text: String) : HerEntryStatus()

    /** Something waits for the owner. */
    data class Attention(val text: String) : HerEntryStatus()

    /** Something runs now. */
    data class Active(val text: String) : HerEntryStatus()
}

/** A way in: its name, at most a word of how it stands, and its glyph, on a pane of glass. */
@Composable
private fun androidx.compose.foundation.layout.RowScope.HerEntryCard(title: String, symbol: String, id: String, status: HerEntryStatus?, action: () -> Unit) {
    HerEntryCardBody(Modifier.weight(1f), title, symbol, id, status, action)
}

@Composable
private fun HerEntryCardBody(modifier: Modifier, title: String, symbol: String, id: String, status: HerEntryStatus?, action: () -> Unit) {
    val p = colors
    val shape = Rounded(26.dp)
    Box(modifier.heightIn(min = 84.dp).clip(shape)) {
        HerCardField(Modifier.matchParentSize())
        Box(Modifier.matchParentSize().herCardGlass(shape))
        Column(
            Modifier.fillMaxWidth().heightIn(min = 84.dp).tap(id = id, label = listOfNotNull(title, status?.let(::statusText)).joinToString(", "), onClick = action)
                .padding(horizontal = 16.dp, vertical = 14.dp),
            verticalArrangement = Arrangement.spacedBy(3.dp),
        ) {
            T(title, style = Type.title3.bold)
            when (status) {
                is HerEntryStatus.Plain -> T(status.text, style = Type.subheadline, color = p.secondaryLabel)
                is HerEntryStatus.Attention -> Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    Box(Modifier.size(8.dp).background(p.orange, CircleShape))
                    T(status.text, style = Type.subheadline, color = p.orange)
                }
                is HerEntryStatus.Active -> T(status.text, style = Type.subheadline, color = p.accent)
                null -> {}
            }
        }
        Box(Modifier.align(Alignment.BottomEnd).padding(horizontal = 16.dp, vertical = 14.dp)) { Sym(symbol, 20.dp, color = p.secondaryLabel) }
    }
}

private fun statusText(s: HerEntryStatus): String = when (s) {
    is HerEntryStatus.Plain -> s.text
    is HerEntryStatus.Attention -> s.text
    is HerEntryStatus.Active -> s.text
}

/** The connectors as themselves: each one on, marked where it needs the owner, then a place to add one. The tray opens the connectors page; a service opens its own. */
@Composable
private fun HerConnectorTray(state: HerConnectorsState) {
    val model = LocalModel.current
    val p = colors
    val on = state.shown.filter { it.enabled }
    val attention = on.count { state.look(it).needsOwner }
    val room = if (on.size > 4) 3 else 4
    val shape = Rounded(26.dp)
    Box(Modifier.fillMaxWidth().clip(shape)) {
        HerCardField(Modifier.matchParentSize())
        Box(Modifier.matchParentSize().herCardGlass(shape))
        Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 14.dp, bottom = 12.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Row(
                Modifier.fillMaxWidth().tap(id = "her-connectors") { model.path = model.path + Route.HerConnectors },
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                T(L("Connectors"), Modifier.weight(1f), style = Type.title3.bold)
                val list = state.list
                if (list != null) {
                    when {
                        attention > 0 -> Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                            Box(Modifier.size(8.dp).background(p.orange, CircleShape))
                            T(L("%lld need attention", attention.toLong()), style = Type.subheadline, color = p.orange)
                        }
                        list.isEmpty() -> T(L("None Yet"), style = Type.subheadline, color = p.secondaryLabel)
                        else -> T(L("%lld on", on.size.toLong()), style = Type.subheadline, color = p.secondaryLabel)
                    }
                }
                Sym("chevron.right", 12.dp, color = p.tertiaryLabel)
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.Top) {
                for (c in on.take(room)) {
                    TrayTile(herConnectorTitle(c.name), "her-tray-${c.name}", { model.path = model.path + Route.HerConnector(c.name) }) {
                        Box {
                            HerConnectorTile(c.name, c.icon, c.command, size = 46.dp)
                            if (state.look(c).needsOwner) Box(Modifier.align(Alignment.TopEnd).offset(x = 3.dp, y = (-3).dp).size(11.dp).background(p.orange, CircleShape))
                        }
                    }
                }
                if (on.size > room) {
                    TrayTile(L("More"), "her-tray-more", { model.path = model.path + Route.HerConnectors }) {
                        Box(Modifier.size(46.dp).background(p.fill2, Rounded(11.dp)), contentAlignment = Alignment.Center) {
                            T("+${on.size - room}", style = Type.headline, color = p.secondaryLabel)
                        }
                    }
                }
                TrayTile(L("Add"), "her-tray-add", { model.path = model.path + Route.HerConnectors }) {
                    Box(Modifier.size(46.dp).border(1.2.dp, p.secondaryLabel, Rounded(11.dp)), contentAlignment = Alignment.Center) { Sym("plus", 20.dp, color = p.secondaryLabel) }
                }
            }
        }
    }
}

@Composable
private fun TrayTile(name: String, id: String, action: () -> Unit, icon: @Composable () -> Unit) {
    Column(Modifier.width(60.dp).tap(id = id, label = name, onClick = action), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp)) {
        icon()
        T(name, style = Type.caption2, color = colors.secondaryLabel, maxLines = 1)
    }
}

/** A group of rows, as a grouped list draws one, with words under it. */
@Composable
private fun HerGroup(footer: String? = null, content: @Composable () -> Unit) {
    Column(Modifier.padding(top = 18.dp), verticalArrangement = Arrangement.spacedBy(7.dp)) {
        Column(Modifier.fillMaxWidth().background(colors.secondaryGroupedBackground, Rounded(26.dp)).clip(Rounded(26.dp))) { content() }
        if (footer != null) T(footer, Modifier.padding(horizontal = 16.dp), style = Type.footnote, color = colors.secondaryLabel)
    }
}

/** A row of a group: its words, and what goes at its end; shaded while pressed, as a list's row is. */
@Composable
private fun HerRow(
    id: String,
    chevron: Boolean = false,
    enabled: Boolean = true,
    modifier: Modifier = Modifier,
    onClick: (() -> Unit)? = null,
    content: @Composable androidx.compose.foundation.layout.RowScope.() -> Unit,
) {
    Row(
        modifier.fillMaxWidth().heightIn(min = 52.dp)
            .then(if (onClick != null) Modifier.tap(enabled = enabled, id = id, pressedAlpha = 0.5f, onClick = onClick) else Modifier.testTag(id))
            .alpha(if (enabled) 1f else 0.45f)
            .padding(horizontal = 16.dp),
        horizontalArrangement = Arrangement.spacedBy(6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        content()
        if (chevron) Sym("chevron.right", 13.dp, color = colors.tertiaryLabel)
    }
}

@Composable
private fun HerDivider() = io.hermesh.android.ui.Divider(inset = 16.dp)
