package io.hermesh.android.sheets

import android.Manifest
import android.content.Intent
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.clipRect
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import hermesh.local.v1.Local
import io.hermesh.android.AppPrefs
import io.hermesh.android.BuildConfig
import io.hermesh.android.LocalModel
import io.hermesh.android.Notifications
import io.hermesh.android.Root
import io.hermesh.android.Route
import io.hermesh.android.SheetKind
import io.hermesh.android.canShare
import io.hermesh.android.links.EnvironmentRows
import io.hermesh.android.main.RoutePage
import io.hermesh.android.main.herPathLabel
import io.hermesh.android.main.networkDiagnosticsList
import io.hermesh.android.onboarding.openURL
import io.hermesh.android.ui.AccountPicture
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.LabeledRow
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.Mark
import io.hermesh.android.ui.NavRow
import io.hermesh.android.ui.NavStack
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.SettingsIcon
import io.hermesh.android.ui.SwipeAction
import io.hermesh.android.ui.SwipeRow
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.ToggleRow
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.bold
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.privacyPolicyURL
import io.hermesh.android.ui.section
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.separatorInset
import io.hermesh.android.ui.tap
import io.hermesh.her.herEnvironments
import io.hermesh.her.herPick
import io.hermesh.kit.HostedAccountDeletion
import io.hermesh.kit.L
import io.hermesh.sessions.listText
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import org.json.JSONObject
import java.net.URI

// A port of AccountSheet.swift and EraseView.swift: Settings, from the account picture (docs/settings-environments.md
// §4.2), laid out as Android's and iOS's Settings: the account at the top, the app's own settings, every environment,
// about; and the pages it opens.

/** Which notifications the owner wants (connection requests always come). */
data class NotificationPrefs(
    val sessionsStarted: Boolean = false,
    val questions: Boolean = true,
    val results: Boolean = true,
    val herReplies: Boolean = true,
    val herRequests: Boolean = true,
) {
    fun save() = AppPrefs.set(
        KEY,
        JSONObject().put("sessionsStarted", sessionsStarted).put("questions", questions).put("results", results)
            .put("herReplies", herReplies).put("herRequests", herRequests).toString(),
    )

    companion object {
        private const val KEY = "notificationPrefs"

        /** What was saved; a kind it lacks takes its default. */
        val current: NotificationPrefs
            get() {
                val o = AppPrefs.string(KEY)?.let { runCatching { JSONObject(it) }.getOrNull() } ?: return NotificationPrefs()
                val d = NotificationPrefs()
                return NotificationPrefs(
                    o.optBoolean("sessionsStarted", d.sessionsStarted), o.optBoolean("questions", d.questions), o.optBoolean("results", d.results),
                    o.optBoolean("herReplies", d.herReplies), o.optBoolean("herRequests", d.herRequests),
                )
            }
    }
}

/** Settings: its own stack of pages, over the app. */
@Composable
fun AccountSheet() {
    val model = LocalModel.current
    val entries: List<Any> = listOf(SettingsRoot) + model.accountPath
    NavStack(entries, pop = { model.accountPath = model.accountPath.dropLast(1) }) { e ->
        when (e) {
            SettingsRoot -> SettingsPage()
            is Route -> RoutePage(e)
        }
    }
}

private object SettingsRoot

@Composable
private fun SettingsPage() {
    val model = LocalModel.current
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    var notificationsOn by remember { mutableStateOf(Notifications.allowed()) }
    // Again when back from Android's settings.
    LaunchedEffect(lifecycle) { lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) { notificationsOn = Notifications.allowed() } }
    val appearance = if (model.isDemo) model.demoAppearance else io.hermesh.android.ui.Appearance.value
    Page(L("Settings"), leading = { BarButton("xmark", L("Close"), "close") { model.accountPresented = false } }) {
        section("account") {
            NavRow("", id = "account-card", titleContent = { AccountCard() }) { model.push(Route.Account) }
        }
        // What is this phone's own: as Settings › General on the Mac.
        section("settings", header = L("This iPhone")) {
            if (!model.isDemo) {
                NavRow(L("Notifications"), Modifier.separatorInset(61.dp), value = if (notificationsOn) L("On") else L("Off"), id = "notifications", leading = { SettingsIcon("bell") }) {
                    model.push(Route.Notifications)
                }
            }
            NavRow(
                L("Appearance"), Modifier.separatorInset(61.dp), id = "account-appearance",
                value = when (appearance) {
                    "light" -> L("Light")
                    "dark" -> L("Dark")
                    else -> L("System")
                },
                leading = { SettingsIcon("circle.lefthalf.filled") },
            ) { model.push(Route.Appearance) }
        }
        // What holds for the whole account, in the Mac's sidebar order.
        section("account-wide") {
            // Her's settings where she runs; while she runs nowhere, her page, which turns her on.
            val her = herPick(herEnvironments(model.machines), model.her.machine)
            NavRow(L("Her"), Modifier.separatorInset(61.dp), value = her?.machineName ?: L("Not on"), id = "account-her", leading = { SettingsIcon("hermesh.cat") }) {
                if (her != null) {
                    model.push(Route.HerSettings)
                } else {
                    model.accountPresented = false
                    model.open(Root.Her)
                }
            }
            NavRow(L("Devices"), Modifier.separatorInset(61.dp), value = "${model.devices.size}", id = "account-devices", leading = { SettingsIcon("laptopcomputer.and.iphone") }) {
                model.push(Route.Devices)
            }
            NavRow(
                L("Access"), Modifier.separatorInset(61.dp), value = "${model.clients.count { !it.revoked }}", id = "account-grants",
                leading = { SettingsIcon("key") },
            ) { model.push(Route.Grants) }
            if (model.canShare) {
                NavRow(
                    L("Sharing"), Modifier.separatorInset(61.dp), value = "${model.sharing.sharesCount + model.sharing.sharedWithMeCount}", id = "account-sharing",
                    leading = { SettingsIcon("square.and.arrow.up") },
                ) { model.push(Route.Sharing) }
            }
        }
        section("environments", header = L("Environments")) {
            EnvironmentRows(trusted = model.devices.map { it.machineId }.filter { it.isNotEmpty() }.toSet())
            ButtonRow(L("Add Environment…"), id = "add-environment") { model.sheet = SheetKind.AddMachine }
        }
        section("about", header = L("About")) {
            LabeledRow(L("Version"), model.status.version)
            NavRow(L("Network Diagnostics"), value = networkSummary(), id = "account-network-diagnostics") { model.push(Route.NetworkDiagnostics) }
            val context = LocalContext.current
            ButtonRow(L("Privacy Policy"), id = "account-privacy-policy") { openURL(context, privacyPolicyURL()) }
        }
        listEnd()
    }
}

@Composable
private fun networkSummary(): String {
    val model = LocalModel.current
    if (model.networkKind == "offline") return L("Offline")
    val active = model.machines.firstOrNull { it.machineId == model.her.machine } ?: model.machines.firstOrNull { it.online }
    if (active != null && active.online && active.hasTunnel() && active.tunnel.phase == "ready") {
        val path = herPathLabel(active.tunnel.path)
        return if (active.tunnel.rttMs > 0) "$path · ${active.tunnel.rttMs} ms" else path
    }
    if (model.status.relayConnected) {
        val rtt = model.status.relayHealth.rttMs
        return if (rtt > 0) "$rtt ms" else L("Connected")
    }
    return L("Connecting…")
}

/** The account at the top of Settings: its picture, name, service and whether it is reached. */
@Composable
private fun AccountCard() {
    val model = LocalModel.current
    val s = model.status
    val account = s.hosted && s.account.isNotEmpty()
    Row(Modifier.padding(vertical = 4.dp), horizontalArrangement = Arrangement.spacedBy(14.dp), verticalAlignment = Alignment.CenterVertically) {
        if (account) {
            AccountPicture(s, Modifier.size(56.dp))
        } else {
            Box(Modifier.size(56.dp).background(colors.tertiaryFill, Rounded(14.dp)), contentAlignment = Alignment.Center) { Mark(34.dp) }
        }
        Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
            T(
                if (account) s.account else if (s.hosted) L("Hermesh service") else L("Your own server"),
                style = Type.title3.semibold, maxLines = 1, overflow = TextOverflow.MiddleEllipsis,
            )
            T(
                L("%@ · %@", if (s.hosted) L("Hermesh service") else L("Your own server"), if (s.relayConnected) L("Connected") else L("Not connected")),
                style = Type.subheadline, color = colors.secondaryLabel,
            )
        }
    }
}

/** The appearance, as Display & Brightness shows it. */
@Composable
fun AppearanceView() {
    val model = LocalModel.current
    val selection = if (model.isDemo) model.demoAppearance else io.hermesh.android.ui.Appearance.value
    val set = { v: String -> if (model.isDemo) model.demoAppearance = v else io.hermesh.android.ui.Appearance.set(v) }
    Page(L("Appearance")) {
        section("options") {
            Row(Modifier.fillMaxWidth().padding(vertical = 16.dp)) {
                for ((tag, title) in listOf("system" to L("System"), "light" to L("Light"), "dark" to L("Dark"))) {
                    AppearanceOption(tag, title, selection == tag, Modifier.weight(1f)) { set(tag) }
                }
            }
        }
        listEnd()
    }
}

/** One appearance to choose: the top of a small phone in it (System half light, half dark), its name and a check. */
@Composable
private fun AppearanceOption(tag: String, title: String, on: Boolean, modifier: Modifier, choose: () -> Unit) {
    val p = colors
    val ring by animateFloatAsState(if (on) 1f else 0f, label = "ring")
    Column(
        modifier.tap(id = "appearance-$tag", onClick = choose).semantics(mergeDescendants = true) {
            contentDescription = title
            role = Role.RadioButton
            selected = on
        },
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(7.dp),
    ) {
        Box(
            Modifier.size(62.dp, 72.dp).clip(Rounded(12.dp))
                .border(if (on) 2.5.dp else 1.dp, if (ring > 0.5f) p.accent else p.label.copy(alpha = 0.12f), Rounded(12.dp)),
        ) {
            when (tag) {
                "light" -> PhoneScreen(false)
                "dark" -> PhoneScreen(true)
                else -> {
                    PhoneScreen(false)
                    PhoneScreen(true, rightHalf = true)
                }
            }
        }
        T(title, style = Type.subheadline)
        Sym(if (on) "checkmark.circle.fill" else "circle", 20.dp, color = if (on) p.accent else p.secondaryLabel.copy(alpha = 0.5f))
    }
}

/** A screen, its top: a title, and two rows on cards. rightHalf: only its right half (System's dark side). */
@Composable
private fun PhoneScreen(dark: Boolean, rightHalf: Boolean = false) {
    val bg = if (dark) Color.Black else Color(0xFFF2F2F2)
    val card = if (dark) Color(0xFF2B2B2B) else Color.White
    val ink = if (dark) Color(0xFF8C8C8C) else Color(0xFFB8B8B8)
    Canvas(Modifier.size(62.dp, 72.dp)) {
        val k = density
        clipRect(left = if (rightHalf) size.width / 2 else 0f) {
            drawRect(bg)
            val left = 7 * k
            drawRoundRect(ink, Offset(left, 10 * k), Size(24 * k, 5 * k), CornerRadius(2.5f * k))
            var y = 20 * k
            for (i in 0..1) {
                val h = (if (i == 0) 26 else 18) * k
                drawRoundRect(card, Offset(left, y), Size(size.width - 14 * k, h), CornerRadius(4 * k))
                drawRoundRect(ink, Offset(left + 5 * k, y + h / 2 - 1.5f * k), Size((if (i == 0) 26 else 20) * k, 3 * k), CornerRadius(1.5f * k))
                y += h + 5 * k
            }
        }
    }
}

/**
 * The account: who and where; the web console and addresses; signing out, erasing everything, deleting the account.
 * Its trusted devices are a page of their own (DevicesView).
 */
@Composable
fun AccountView() {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    var signingOut by remember { mutableStateOf(false) }
    var console by remember { mutableStateOf<String?>(null) }
    val s = model.status
    val deletion = if (!model.isDemo && s.initialized && s.hosted && !s.signedOut && !s.removed) {
        HostedAccountDeletion.browserUrl(s.consoleUrl, BuildConfig.ACCOUNT_DELETION_ORIGINS)
    } else {
        null
    }
    Page(L("Account")) {
        item(key = "service") { Service() }
        section("links", footer = if (s.consoleUrl.isNotEmpty()) L("View environments and access in any browser, or revoke access in an emergency.") else null) {
            if (s.consoleUrl.isNotEmpty()) {
                ButtonRow(L("Web Console"), id = "web-console") {
                    if (AppPrefs.bool(CONSOLE_OPENED)) openURL(context, s.consoleUrl) else console = s.consoleUrl
                }
            }
            // The official service shows no connection address: agents pair by a link, machines by the Add a Machine command.
            if (!s.hosted) {
                CopyAddressRow(L("Connection address"), s.connectAddress)
                // An own server's MCP address carries its key; the official one is in Connect Your Agent.
                if (s.mcpUrl.isNotEmpty()) CopyAddressRow(L("MCP address"), s.mcpUrl, "mcpAddress")
            }
        }
        // What ends: signing this phone out, and erasing everything (its own page).
        if (!model.isDemo) {
            section(
                "actions", header = L("Actions"),
                footer = if (deletion != null) L("Delete Account opens the hosted account page in your browser. Erase Everything resets your workspace and its devices.") else null,
            ) {
                EndRow(L("Sign Out…"), "sign-out") { signingOut = true }
                if (!s.removed) EndRow(L("Erase Everything…"), "erase-everything") { model.push(Route.Erase) }
                if (deletion != null) EndRow(L("Delete Account…"), "delete-hosted-account") { openURL(context, deletion.toString()) }
            }
        }
        listEnd()
    }
    console?.let { url ->
        val host = runCatching { URI(url).host }.getOrNull() ?: url
        Alert(
            L("Open the web console?"),
            L("Safari opens %@, the web console: your machines and grants in any browser, and revoking access in an emergency.", host),
            dismiss = { console = null },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Open")) {
                    AppPrefs.set(CONSOLE_OPENED, "true")
                    openURL(context, url)
                },
            ),
        )
    }
    if (signingOut) {
        Alert(
            L("Sign this iPhone out?"),
            if (s.removed) L("This iPhone is no longer in your Hermesh account. After signing out, you can set it up again or join your account again.")
            else L("Notifications and connections on this iPhone will stop until you sign in again. Your management key stays on this iPhone, so signing back in won’t need another device."),
            dismiss = { signingOut = false },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Sign Out"), AlertButton.Role.DESTRUCTIVE) { scope.launch { if (s.removed) model.leave() else model.signOut() } },
            ),
        )
    }
}

/** The trusted devices: this phone first, the others removed with a swipe. */
@Composable
fun DevicesView() {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var removing by remember { mutableStateOf<Local.Device?>(null) }
    Page(L("Devices")) {
        section(
            "devices", header = L("Trusted Devices"),
            footer = L("Every trusted device can approve requests to connect. If one gets lost, remove it from another (swipe left on it)."),
        ) {
            for (d in model.devices.sortedBy { if (it.thisDevice) 0 else 1 }) {
                val actions = if (d.thisDevice) emptyList() else listOf(SwipeAction(L("Remove"), destructive = true) { removing = d })
                SwipeRow(actions, Modifier.separatorInset(60.dp)) {
                    ListRow(Modifier.semantics(mergeDescendants = true) {}, id = "device-${if (d.thisDevice) "this" else d.label}") {
                        Box(Modifier.size(28.dp), contentAlignment = Alignment.Center) {
                            Sym(if (d.platform == "ios" || d.platform == "android") "iphone" else "laptopcomputer", 22.dp, color = colors.secondaryLabel)
                        }
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            T(if (d.thisDevice) L("This iPhone") else d.label)
                            val online = model.machines.firstOrNull { it.machineId == d.machineId }?.online == true
                            T(
                                if (d.machineId.isEmpty()) L("Approves; doesn’t run tasks") else L("Also runs tasks · %@", if (online) L("Online") else L("Offline")),
                                style = Type.subheadline, color = colors.secondaryLabel,
                            )
                        }
                    }
                }
            }
        }
        listEnd()
    }
    removing?.let { d ->
        Alert(
            L("Remove the trusted device “%@”?", d.label),
            L("This device will immediately lose approval rights and its own machine will be removed. Machines and agents it previously approved will be re-signed by this iPhone so they keep working (requires Face ID)."),
            dismiss = { removing = null },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Remove"), AlertButton.Role.DESTRUCTIVE) { scope.launch { model.removeDevice(d) } },
            ),
        )
    }
}

private const val CONSOLE_OPENED = "consoleOpened"

/** One of the buttons at the end: its title in the middle of the row, the separator across it. */
@Composable
private fun EndRow(title: String, id: String, onClick: () -> Unit) {
    Box(Modifier.separatorInset(0.dp)) { ButtonRow(title, id = id, destructive = true, center = true, onClick = onClick) }
}

/**
 * The service this phone belongs to: on the official service the account, its picture and the service; on a server
 * of one's own the mark and where it is; whether it is reached.
 */
@Composable
private fun Service() {
    val model = LocalModel.current
    val s = model.status
    val account = s.hosted && s.account.isNotEmpty()
    Column(
        Modifier.fillMaxWidth().padding(top = 16.dp, bottom = 4.dp).semantics(mergeDescendants = true) {},
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        if (account) {
            AccountPicture(s, Modifier.size(72.dp))
        } else {
            Box(Modifier.size(72.dp).background(colors.tertiaryFill, Rounded(18.dp)), contentAlignment = Alignment.Center) { Mark(44.dp) }
        }
        if (account) {
            T(s.account, Modifier.padding(horizontal = 20.dp), style = Type.title2.bold, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
            T(L("Hermesh service"), style = Type.subheadline, color = colors.secondaryLabel)
        } else {
            T(if (s.hosted) L("Hermesh service") else L("Your own server"), style = Type.title2.bold)
            T(runCatching { URI(s.relayUrl).host }.getOrNull() ?: s.relayUrl, style = Type.subheadline, color = colors.secondaryLabel, maxLines = 1)
        }
        Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(7.dp).background(if (s.relayConnected) colors.green else colors.secondaryLabel, CircleShape))
            T(if (s.relayConnected) L("Connected") else L("Not connected"), style = Type.footnote, color = colors.secondaryLabel)
        }
    }
}

/** An address shown in Account, copied with a tap. */
@Composable
private fun CopyAddressRow(title: String, address: String, id: String? = null) {
    val model = LocalModel.current
    val context = LocalContext.current
    ListRow(id = id, onClick = { copyText(context, address, model) }) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(title)
            T(address, style = Type.footnote.monospaced, color = colors.secondaryLabel, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
        }
        Sym("doc.on.doc", 15.dp, color = colors.tertiaryLabel)
    }
}

/** Which notifications this phone shows. */
@Composable
fun NotificationsView() {
    val model = LocalModel.current
    val context = LocalContext.current
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    var allowed by remember { mutableStateOf(Notifications.allowed()) }
    var prefs by remember { mutableStateOf(NotificationPrefs.current) }
    LaunchedEffect(lifecycle) { lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) { allowed = Notifications.allowed() } }
    val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        allowed = Notifications.allowed()
        model.scope.launch { model.askForNotifications() }
    }
    fun set(next: NotificationPrefs) {
        prefs = next
        next.save()
        model.notificationPrefsChanged()
    }
    Page(L("Notifications")) {
        section("sessions", header = L("notificationSettings.sessions"), footer = L("When a turn ends, show the reply or the reason it failed.")) {
            ToggleRow(L("Her replies"), prefs.herReplies, { set(prefs.copy(herReplies = it)) }, id = "notify-her-replies")
            ToggleRow(L("Session results"), prefs.results, { set(prefs.copy(results = it)) }, id = "notify-results")
            ToggleRow(L("New sessions"), prefs.sessionsStarted, { set(prefs.copy(sessionsStarted = it)) }, id = "notify-started")
        }
        section("attention", header = L("Needs your attention"), footer = L("Includes tool approvals, plan reviews, and requests for sensitive input.")) {
            ToggleRow(L("Her questions and approvals"), prefs.herRequests, { set(prefs.copy(herRequests = it)) }, id = "notify-her-requests")
            ToggleRow(L("Session questions and permissions"), prefs.questions, { set(prefs.copy(questions = it)) }, id = "notify-questions")
            LabeledRow(L("Requests to connect"), L("Always"))
        }
        section("system", footer = L("These settings apply to this device. Notifications stay quiet while you’re viewing the conversation.")) {
            if (!allowed) {
                ListRow {
                    Sym("bell.slash", 17.dp, color = colors.secondaryLabel)
                    T(L("Notifications are off for Hermesh"), Modifier.weight(1f), color = colors.secondaryLabel)
                }
            }
            ButtonRow(L("Notification settings on this iPhone")) {
                val asked = AppPrefs.bool(ASKED_NOTIFICATIONS)
                if (!allowed && !asked && Build.VERSION.SDK_INT >= 33) {
                    AppPrefs.set(ASKED_NOTIFICATIONS, "true")
                    ask.launch(Manifest.permission.POST_NOTIFICATIONS)
                } else {
                    context.startActivity(
                        Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
                    )
                }
            }
        }
        listEnd()
    }
}

private const val ASKED_NOTIFICATIONS = "notificationsAsked"

/** Settings' Network Diagnostics: the full chain, always there. */
@Composable
fun NetworkDiagnosticsView() {
    val model = LocalModel.current
    Page(L("Network Diagnostics")) {
        networkDiagnosticsList(model, null, null, null, "settings-diagnostics-reconnect", onReconnect = null)
    }
}

/**
 * Erase Everything (docs/erase-everything.md), from the account: what it erases, by name, and what stays, confirmed
 * by typing the account's email (a server of one's own: its address) and approved; then each device, machine and
 * agent ticked as it reports, and this phone erased last. Those offline are reset (or paired again) when next used.
 */
@Composable
fun EraseView() {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var items by remember { mutableStateOf<List<Local.EraseItem>?>(null) }
    var account by remember { mutableStateOf("") }
    var typed by remember { mutableStateOf("") }
    var eraseID by remember { mutableStateOf<String?>(null) }
    var working by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(Unit) {
        try {
            val r = model.eraseStatus()
            items = r.itemsList
            account = r.account
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            error = e.message
        }
    }
    val s = model.status
    val host = runCatching { URI(s.relayUrl) }.getOrNull()?.let { u -> u.host?.let { if (u.port > 0) "$it:${u.port}" else it } } ?: s.relayUrl
    val expected = if (s.hosted && account.isNotEmpty()) account else host
    val matches = expected.isNotEmpty() && typed.trim().lowercase() == expected.lowercase()
    fun name(it: Local.EraseItem): String {
        if (it.thisDevice) return L("This iPhone")
        val n = if (it.kind == "agent") io.hermesh.android.ui.AgentLogo.name(it.name) else it.name
        return if (it.online || it.kind == "agent") n else L("%@ (offline)", n)
    }
    suspend fun finish() {
        error = null
        try {
            model.finishErase()
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            error = L("This iPhone couldn’t erase itself: %@", e.message ?: "")
        }
    }
    fun erase() {
        working = true
        error = null
        scope.launch {
            try {
                val id = model.eraseEverything()
                eraseID = id
                // Ticks each one as it reports; once those online did (or after a while), this phone erases itself.
                val start = System.currentTimeMillis()
                while (true) {
                    runCatching { model.eraseStatus(id) }.getOrNull()?.let { items = it.itemsList }
                    val all = items.orEmpty().all { it.thisDevice || !it.online || it.done }
                    if (System.currentTimeMillis() - start > 15_000 || all) break
                    delay(1000)
                }
                finish()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                error = e.message
            }
            working = false
        }
    }
    Page(L("Erase Everything"), leading = if (eraseID != null || working) ({}) else null) {
        if (eraseID == null) {
            section("erases", header = L("Erases"), footer = L("Hermesh on all your devices goes back to how it was when first installed.")) {
                for ((kind, title, desc) in listOf(
                    Triple("device", L("Trusted Devices"), L("Signed out; their owner keys, sessions and settings erased, and, for one that also runs tasks, its projects list and worktrees")),
                    Triple("machine", L("Machines"), L("Unpaired; their projects lists, sessions and the worktrees Hermesh made erased")),
                    Triple("agent", L("Agents"), L("Disconnected; their pairing on their own computers erased")),
                )) {
                    val of = items.orEmpty().filter { it.kind == kind }
                    if (of.isNotEmpty()) {
                        Column(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 11.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            T(title)
                            T(listText(of.map(::name)), style = Type.subheadline)
                            T(desc, style = Type.footnote, color = colors.secondaryLabel)
                        }
                    }
                }
                Column(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 11.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    if (s.hosted) {
                        T(L("Data on %@", runCatching { URI(s.consoleUrl).host }.getOrNull() ?: host))
                        T(L("Messages, new-message alerts and connection approvals; every browser signed out"), style = Type.footnote, color = colors.secondaryLabel)
                    } else {
                        T(L("Your Server · %@", host))
                        T(L("Back to unclaimed, with a new claim code"), style = Type.footnote, color = colors.secondaryLabel)
                    }
                }
            }
            section("stays", header = L("Stays")) {
                val lines = listOfNotNull(
                    L("Your project directories and repositories, branches included"),
                    L("Worktrees with uncommitted changes: moved aside and kept, and you’re told where"),
                    if (s.hosted) L("Your account: sign in with it again for a fresh start") else null,
                    L("What offline devices hold, until each is reset"),
                )
                for (l in lines) ListRow { T(l, style = Type.subheadline, color = colors.secondaryLabel) }
            }
            section("confirm", footer = L("This can’t be undone. Type %@ to confirm.", expected)) {
                ListRow { Field(typed, { typed = it }, expected, Modifier.weight(1f), keyboard = androidx.compose.ui.text.input.KeyboardType.Uri, corrections = false, id = "erase-confirm", done = {}) }
            }
            section("erase", footerContent = error?.let { e -> { T(e, color = colors.red) } }) {
                val enabled = matches && items != null && !working
                ListRow(id = "erase-button", enabled = enabled, onClick = ::erase) {
                    Box(Modifier.weight(1f), contentAlignment = Alignment.Center) {
                        if (working) ActivityIndicator(size = 18.dp) else T(L("Erase Everything"), style = Type.body.semibold, color = if (enabled) colors.red else colors.tertiaryLabel)
                    }
                }
            }
        } else {
            section(
                "progress", header = L("Erasing…"),
                footerContent = {
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        T(L("Those online erase now; reset or pair the others again when you next use them."))
                        error?.let { e ->
                            T(e, color = colors.red)
                            T(L("Try Again"), Modifier.tap { scope.launch { finish() } }, color = colors.accent)
                        }
                    }
                },
            ) {
                for (it in items.orEmpty().sortedBy { if (it.thisDevice) 1 else 0 }) {
                    ListRow {
                        T(if (it.thisDevice) L("This iPhone") else if (it.kind == "agent") io.hermesh.android.ui.AgentLogo.name(it.name) else it.name, Modifier.weight(1f))
                        when {
                            it.done -> Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                                Sym("checkmark", 15.dp, color = colors.green)
                                T(if (it.kind == "agent") L("Disconnected") else L("Erased"), color = colors.green)
                            }
                            it.thisDevice || it.online -> Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                                ActivityIndicator(size = 14.dp)
                                T(if (it.thisDevice) L("Last") else L("Erasing"), color = colors.secondaryLabel)
                            }
                            else -> T(
                                when (it.kind) {
                                    "agent" -> L("Signs in again when next used")
                                    "machine" -> L("To pair again when next online")
                                    else -> L("Offers a reset when next opened")
                                },
                                Modifier.weight(1f, fill = false), color = colors.secondaryLabel, align = TextAlign.End,
                            )
                        }
                    }
                }
            }
        }
        listEnd()
    }
}
