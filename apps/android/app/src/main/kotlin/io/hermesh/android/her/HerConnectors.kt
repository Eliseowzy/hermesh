package io.hermesh.android.her

import android.annotation.SuppressLint
import android.graphics.BitmapFactory
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.hermesh.android.AppModel
import io.hermesh.android.Haptic
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.tap
import io.hermesh.her.HerConnectWay
import io.hermesh.her.HerConnector
import io.hermesh.her.HerConnectorCalls
import io.hermesh.her.HerConnectorLook
import io.hermesh.her.HerConnectorProbe
import io.hermesh.her.HerConnectorSignIn
import io.hermesh.her.HerConnectorTool
import io.hermesh.her.HerMachine
import io.hermesh.her.HerSignInEnd
import io.hermesh.her.herConnectorLook
import io.hermesh.her.herEnvironments
import io.hermesh.her.herPick
import io.hermesh.kit.L
import kotlinx.coroutines.launch
import java.net.URI

// Her's connectors on the phone (docs/her-connectors-v2-demo.html): the apps and services Her can use, kept in her
// environment's configuration and shared by its assistants. One page lists the ones connected and, under them, the
// ones offered (HerConnectorsPage); a row has one thing to do: connect, view, sign in, or try again. Connecting is
// one sheet with one button (HerConnectSheet): her asks the address how it signs in, and an account comes before a
// token. Each connector has a page of its own (HerConnectorPage); an account is signed in to in this phone's
// browser, the tokens staying on the machine. Her's conversation takes up a change from her next step. They open
// from Her's settings, from the plus beside the composer, and from a connect card once it is done. As iOS's
// HerConnectors.swift.
//
// Here: what the pages hold of an environment's connectors, and the pieces they share.

// The pages' state

/**
 * One environment's connectors as a page holds them: read with mcp/list, again whenever her says they changed and
 * after each change made here; what is being connected, checked or signed in to.
 */
@Stable
class HerConnectorsState(val chat: HerChat) {
    var list by mutableStateOf<List<HerConnector>?>(null)
        private set
    var failed by mutableStateOf<String?>(null)
        private set
    val checking = mutableStateMapOf<String, Unit>()
    val signingIn = mutableStateMapOf<String, Unit>()

    /** The offered ones connecting where their rows stand. */
    val connecting = mutableStateMapOf<String, Unit>()

    /** Switches turned here, shown at once until the list says so too. */
    val switching = mutableStateMapOf<String, Boolean>()

    val calls: HerConnectorCalls get() = HerConnectorCalls { method, params -> chat.call(method, params) }

    val shown: List<HerConnector>
        get() = (list ?: emptyList()).map { c -> switching[c.name]?.let { c.copy(enabled = it) } ?: c }

    fun look(c: HerConnector): HerConnectorLook =
        if (c.name in signingIn) HerConnectorLook.Checking else herConnectorLook(c, checking = c.name in checking)

    suspend fun load() {
        try {
            val l = calls.list()
            list = l
            failed = null
            for ((k, v) in switching.toMap()) if (l.firstOrNull { it.name == k }?.enabled == v) switching.remove(k)
        } catch (e: Exception) {
            failed = e.message
        }
    }

    /**
     * Connects an offered service that needs no sign-in where its row stands. What her found instead, when it could
     * not be reached or wants a sign-in after all: its sheet goes on from there.
     */
    suspend fun connectOpen(e: HerCatalogEntry, model: AppModel): HerConnectorProbe? {
        connecting[e.id] = Unit
        try {
            val found = calls.probe(e.id, e.url)
            if (found.error != null || HerConnectWay.of(found) != HerConnectWay.Open) return found
            calls.add(e.id, e.url, HerConnectorSignIn.None)
            load()
            Haptic.SUCCESS.play()
            model.show(L("%@ is connected: Her can use it from her next step", e.name))
        } catch (ex: Exception) {
            model.show(ex.message ?: "")
        } finally {
            connecting.remove(e.id)
        }
        return null
    }

    /** Turns a connector on or off; says how it went. */
    suspend fun setEnabled(c: HerConnector, on: Boolean, model: AppModel) {
        switching[c.name] = on
        try {
            calls.setEnabled(c, on)
            load()
            val title = herConnectorTitle(c.name)
            model.show(if (on) L("%@ is on: Her can use it from her next step", title) else L("%@ is off: Her stops using it from her next step", title))
            if (on && c.state != HerConnector.State.OK) check(c.name, model)
        } catch (e: Exception) {
            switching.remove(c.name)
            model.show(e.message ?: "")
        }
    }

    /** Connects once and lists the tools again. */
    suspend fun check(name: String, model: AppModel): List<HerConnectorTool>? {
        checking[name] = Unit
        return try {
            val r = calls.check(name)
            load()
            r.second
        } catch (e: Exception) {
            model.show(e.message ?: "")
            null
        } finally {
            checking.remove(name)
        }
    }

    /** Signs in to a connector added already, in the browser, then checks it. */
    suspend fun signIn(name: String, model: AppModel) {
        signingIn[name] = Unit
        val end = chat.signIn(name)
        signingIn.remove(name)
        when (end) {
            is HerSignInEnd.Connected -> {
                model.show(L("Signed in to %@", herConnectorTitle(name)))
                check(name, model)
            }
            HerSignInEnd.Cancelled -> {}
            is HerSignInEnd.Failed -> model.show(end.why.ifEmpty { L("Couldn’t sign in to %@", herConnectorTitle(name)) })
        }
    }

    suspend fun remove(c: HerConnector, model: AppModel): Boolean = try {
        calls.remove(c)
        load()
        model.show(L("Removed %@, and what was saved for it", herConnectorTitle(c.name)))
        true
    } catch (e: Exception) {
        model.show(e.message ?: "")
        false
    }

    /** Fixes what the row says is wrong: signs in, or tries again. */
    suspend fun fix(c: HerConnector, model: AppModel) {
        if (look(c) == HerConnectorLook.NeedsLogin) signIn(c.name, model) else check(c.name, model)
    }
}

/** The environment's Her these pages are about, with her connections kept while they show. */
@Composable
fun HerEnvironmentPage(content: @Composable (HerChat, HerMachine) -> Unit) {
    val model = LocalModel.current
    val machine = herPick(herEnvironments(model.machines), model.her.machine) ?: return
    val chat = model.her.chat(machine.machineId, model = model)
    HerConnections(chat, machine)
    content(chat, machine)
}

/** Reads the connectors once the environment's connection is up, and again whenever her says they changed. */
@Composable
fun HerLoadsConnectors(state: HerConnectorsState) {
    LaunchedEffect(state.chat.envUp, state.chat.connectorsChanged) {
        if (state.chat.envUp) state.load()
    }
}

// Starting to connect

/** What a connect sheet opens for: an offered entry, with what her found of it when its row asked already; or, with none, an address of the owner's own. */
class HerConnectTarget(val entry: HerCatalogEntry? = null, val found: HerConnectorProbe? = null) {
    val id: String = java.util.UUID.randomUUID().toString()
}

/** What a row calls to connect its entry. */
class HerConnectAction(val start: (HerCatalogEntry) -> Unit = {})

val LocalHerConnect = staticCompositionLocalOf { HerConnectAction() }

/**
 * Starts connecting the offered entries of a page: one that needs no sign-in where its row stands, the others in
 * the sheet this presents.
 */
@Composable
fun HerStartsConnecting(state: HerConnectorsState, machine: HerMachine, target: HerConnectTarget?, setTarget: (HerConnectTarget?) -> Unit, content: @Composable () -> Unit) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val action = remember(state) {
        HerConnectAction { e ->
            if (!e.open) {
                setTarget(HerConnectTarget(e))
            } else {
                scope.launch { state.connectOpen(e, model)?.let { setTarget(HerConnectTarget(e, it)) } }
            }
        }
    }
    CompositionLocalProvider(LocalHerConnect provides action) { content() }
    // Kept while the sheet goes down.
    var shown by remember { mutableStateOf(target) }
    if (target != null) shown = target
    shown?.let { t ->
        androidx.compose.runtime.key(t.id) { HerConnectSheet(state, machine, t.entry, t.found, target != null) { setTarget(null) } }
    }
}

// Pieces

@SuppressLint("DiscouragedApi") // the services' icons are named by their ids, as iOS's asset catalogue
@Composable
private fun connectorDrawable(id: String): Int {
    val context = LocalContext.current
    return remember(id) { context.resources.getIdentifier("connector_" + id.replace('-', '_'), "drawable", context.packageName) }
}

/** A connector's tile: the service's icon for one the page offers, else the logo her found, else its first letters. command: it runs as a command on the machine. */
@Composable
fun HerConnectorTile(name: String, icon: io.hermesh.her.Bytes? = null, command: Boolean = false, size: Dp = 44.dp) {
    val p = colors
    val shape = Rounded(size * 0.23f)
    val entry = herCatalogEntry(name)
    val picture = remember(icon) { icon?.let { runCatching { BitmapFactory.decodeByteArray(it.bytes, 0, it.bytes.size)?.asImageBitmap() }.getOrNull() } }
    Box(Modifier.size(size).clip(shape).border(0.5.dp, p.label.copy(alpha = 0.1f), shape), contentAlignment = Alignment.Center) {
        when {
            entry != null && connectorDrawable(entry.id) != 0 -> Image(
                painterResource(connectorDrawable(entry.id)), null,
                Modifier.fillMaxSize().background(Color.White).padding(if (entry.fills) 0.dp else size * 0.14f), contentScale = ContentScale.Fit,
            )
            picture != null -> Image(picture, null, Modifier.fillMaxSize().background(Color.White).padding(size * 0.12f), contentScale = ContentScale.Fit)
            command -> Box(Modifier.fillMaxSize().background(Color(0xFF171717)), contentAlignment = Alignment.Center) {
                Sym("terminal", size * 0.42f, color = Color(0xFF34C759))
            }
            else -> Box(Modifier.fillMaxSize().background(p.fill2), contentAlignment = Alignment.Center) {
                T(monogram(name), style = Type.body.copy(fontSize = (size.value * 0.36f).sp, fontWeight = FontWeight.Bold), color = p.secondaryLabel)
            }
        }
    }
}

private fun monogram(name: String): String {
    val parts = name.split('-', '_', ' ').filter { it.isNotEmpty() }
    val letters = if (parts.size > 1) "${parts[0].take(1)}${parts[1].take(1)}" else name.take(2)
    return letters.uppercase()
}

/** What a connector is up to, in a word or two. */
fun herConnectorWords(look: HerConnectorLook): String = when (look) {
    HerConnectorLook.Off -> L("Turned off")
    HerConnectorLook.Checking -> L("Checking…")
    is HerConnectorLook.Ok -> L("Available · %lld tools", look.tools.toLong())
    is HerConnectorLook.Failed -> L("Couldn’t connect")
    HerConnectorLook.NeedsLogin -> L("Needs sign-in")
    HerConnectorLook.Unknown -> L("Not checked yet")
}

/** What a connector is up to, in a word or two, with its colour. */
@Composable
fun HerConnectorStatusLine(look: HerConnectorLook) {
    val p = colors
    val color = when (look) {
        is HerConnectorLook.Ok -> p.green
        is HerConnectorLook.Failed -> p.red
        HerConnectorLook.NeedsLogin -> p.orange
        else -> p.secondaryLabel.copy(alpha = 0.5f)
    }
    Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
        if (look == HerConnectorLook.Checking) ActivityIndicator(size = 11.dp) else Box(Modifier.size(7.dp).background(color, CircleShape))
        T(herConnectorWords(look), style = Type.footnote, color = p.secondaryLabel, maxLines = 1)
    }
}

/** What a connected one is, in a line: the service's own line, where a command runs, or the address's host. */
fun herConnectorAbout(c: HerConnector, machine: HerMachine): String {
    herCatalogEntry(c.name)?.let { return L(it.about) }
    if (c.curated != null) return L("Built in · managed by Her")
    if (c.command) return L("Runs on %@", machine.machineName)
    return herHost(c.summary)
}

/** Said when the machine can't be reached: what shows is what was read last. */
@Composable
fun HerOfflineNote(machine: HerMachine) {
    Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        Sym("wifi.slash", 13.dp, color = colors.secondaryLabel)
        T(L("%@ is offline. This is how things were last; changes can be made once it is back.", machine.machineName), style = Type.footnote, color = colors.secondaryLabel)
    }
}

// Rows

/** A row's one thing to do, as a borderless button in a list: its title in the tint. */
@Composable
fun HerRowAction(title: String, id: String, tint: Color = colors.accent, enabled: Boolean = true, onClick: () -> Unit) {
    Box(Modifier.heightIn(min = 44.dp).tap(enabled = enabled, id = id, label = title, onClick = onClick).padding(horizontal = 4.dp), contentAlignment = Alignment.Center) {
        T(title, style = Type.body, color = if (enabled) tint else colors.tertiaryLabel)
    }
}

/** One line of a connectors list: the tile, a name over a line about it, and the one thing to do with it. A tap on the rest of the line does `open`. */
@Composable
private fun HerConnectorLine(id: String, name: String, icon: io.hermesh.her.Bytes?, command: Boolean, title: String, detail: String, detailColor: Color, open: () -> Unit, trailing: @Composable () -> Unit) {
    ListRow(Modifier.padding(vertical = 0.dp)) {
        Row(
            Modifier.weight(1f).tap(id = "connector-$id", onClick = open),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            HerConnectorTile(name, icon, command)
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                T(title, style = Type.body, maxLines = 1)
                T(detail, style = Type.footnote, color = detailColor, maxLines = 1)
            }
        }
        trailing()
    }
}

/** A connected one in a list: what it is, or what is wrong with it, and View, Sign In or Retry. */
@Composable
fun HerConnectedRow(state: HerConnectorsState, c: HerConnector, machine: HerMachine, offline: Boolean) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    val look = state.look(c)
    val (detail, color) = when (look) {
        HerConnectorLook.NeedsLogin -> herConnectorWords(look) to p.orange
        is HerConnectorLook.Failed -> herConnectorWords(look) to p.red
        HerConnectorLook.Off, HerConnectorLook.Checking -> herConnectorWords(look) to p.secondaryLabel
        else -> herConnectorAbout(c, machine) to p.secondaryLabel
    }
    HerConnectorLine(c.name, c.name, c.icon, c.command, herConnectorTitle(c.name), detail, color, { model.path = model.path + Route.HerConnector(c.name) }) {
        when {
            look == HerConnectorLook.Checking -> ActivityIndicator()
            look.needsOwner && c.enabled -> HerRowAction(
                if (look == HerConnectorLook.NeedsLogin) L("Sign In") else L("Retry"), "connector-fix-${c.name}", p.orange, enabled = !offline,
            ) { scope.launch { state.fix(c, model) } }
            else -> HerRowAction(L("View"), "connector-view-${c.name}") { model.path = model.path + Route.HerConnector(c.name) }
        }
    }
}

/** An offered one in a list: what it is for, and Connect. */
@Composable
fun HerOfferedRow(state: HerConnectorsState, e: HerCatalogEntry, offline: Boolean) {
    val connect = LocalHerConnect.current
    val busy = e.id in state.connecting
    HerConnectorLine(e.id, e.id, null, false, e.name, L(e.about), colors.secondaryLabel, { if (!offline && !busy) connect.start(e) }) {
        if (busy) ActivityIndicator() else HerRowAction(L("Connect"), "connector-connect-${e.id}", enabled = !offline) { connect.start(e) }
    }
}

/** An entry's row wherever the whole of a group shows: connected, or offered. */
@Composable
fun HerEntryRow(state: HerConnectorsState, e: HerCatalogEntry, machine: HerMachine, offline: Boolean) {
    val c = state.shown.firstOrNull { it.name == e.id }
    if (c != null) HerConnectedRow(state, c, machine, offline) else HerOfferedRow(state, e, offline)
}

// The connectors the page offers (docs/her-connectors-v2-demo.html), as iOS's HerConnectorCatalog.swift.

/**
 * A connector the page offers: an address put to her's own check and reached. about: its line, a localization key.
 * open: it needs no sign-in, and connects where its row stands; the others sign in with an account. fills: its icon
 * is a full square of its own, edge to edge. tokenPage: where the service makes a token, for an owner who would
 * sooner use one.
 */
data class HerCatalogEntry(
    val id: String,
    val name: String,
    val url: String,
    val about: String,
    val open: Boolean = false,
    val fills: Boolean = false,
    val tokenPage: String? = null,
) {
    /** The way it signed in when it was checked: what its sheet says before her has asked again. */
    val way: HerConnectWay get() = if (open) HerConnectWay.Open else HerConnectWay.Account
}

/** title: a localization key. */
data class HerCatalogGroup(val id: String, val title: String, val entries: List<HerCatalogEntry>)

/**
 * What the page offers. Each was put to her's own check (`her mcp add`) on 2026-11-16, and one step further: one that
 * signs in with an account is one whose sign-in page took her's client (GitHub: her's built-in app); one that needs
 * no sign-in answered a call to one of its tools.
 */
val herConnectorCatalog: List<HerCatalogGroup> = listOf(
    HerCatalogGroup(
        "development", "Development", listOf(
            HerCatalogEntry("github", "GitHub", "https://api.githubcopilot.com/mcp/", "Repositories, issues, pull requests and code search", fills = true, tokenPage = "https://github.com/settings/personal-access-tokens/new"),
            HerCatalogEntry("sentry", "Sentry", "https://mcp.sentry.dev/mcp", "Errors, performance issues and releases", fills = true),
            HerCatalogEntry("vercel", "Vercel", "https://mcp.vercel.com", "Projects, deployments and logs", fills = true),
            HerCatalogEntry("neon", "Neon", "https://mcp.neon.tech/mcp", "Postgres databases and branches", fills = true),
            HerCatalogEntry("posthog", "PostHog", "https://mcp.posthog.com/mcp", "Product analytics, dashboards and feature flags", fills = true),
            HerCatalogEntry("amplitude", "Amplitude", "https://mcp.amplitude.com/mcp", "Product analytics, charts and cohorts"),
        ),
    ),
    HerCatalogGroup(
        "work", "Work", listOf(
            HerCatalogEntry("notion", "Notion", "https://mcp.notion.com/mcp", "Pages, databases and comments"),
            HerCatalogEntry("linear", "Linear", "https://mcp.linear.app/mcp", "Issues, projects and cycles", fills = true),
            HerCatalogEntry("airtable", "Airtable", "https://mcp.airtable.com/mcp", "Bases, tables and records"),
            HerCatalogEntry("canva", "Canva", "https://mcp.canva.com/mcp", "Designs, templates and exports"),
            HerCatalogEntry("monday", "monday.com", "https://mcp.monday.com/mcp", "Boards, items and updates"),
            HerCatalogEntry("todoist", "Todoist", "https://ai.todoist.net/mcp", "Tasks, projects and due dates"),
            HerCatalogEntry("granola", "Granola", "https://mcp.granola.ai/mcp", "Meeting notes and transcripts", fills = true),
            HerCatalogEntry("fireflies", "Fireflies", "https://api.fireflies.ai/mcp", "Meeting transcripts and summaries"),
        ),
    ),
    HerCatalogGroup(
        "reference", "Search & Reference", listOf(
            HerCatalogEntry("context7", "Context7", "https://mcp.context7.com/mcp", "Up-to-date library documentation for writing code", open = true, fills = true),
            HerCatalogEntry("deepwiki", "DeepWiki", "https://mcp.deepwiki.com/mcp", "Documentation and answers for public repositories", open = true, fills = true),
            HerCatalogEntry("gitmcp", "GitMCP", "https://gitmcp.io/docs", "Documentation of any GitHub repository", open = true),
            HerCatalogEntry("exa", "Exa", "https://mcp.exa.ai/mcp", "Web search built for AI", open = true, fills = true),
            HerCatalogEntry("tavily", "Tavily", "https://mcp.tavily.com/mcp", "Web search and page extraction", fills = true),
            HerCatalogEntry("jina", "Jina", "https://mcp.jina.ai/v1", "Read web pages and search the web", open = true),
            HerCatalogEntry("apify", "Apify", "https://mcp.apify.com", "Web scrapers and crawlers"),
            HerCatalogEntry("huggingface", "Hugging Face", "https://huggingface.co/mcp", "Models, datasets and papers", open = true),
            HerCatalogEntry("microsoft-learn", "Microsoft Learn", "https://learn.microsoft.com/api/mcp", "Microsoft’s official documentation", open = true),
            HerCatalogEntry("aws-knowledge", "AWS Knowledge", "https://knowledge-mcp.global.api.aws", "AWS documentation and guidance", open = true, fills = true),
            HerCatalogEntry("cloudflare-docs", "Cloudflare Docs", "https://docs.mcp.cloudflare.com/mcp", "Cloudflare’s developer documentation", open = true),
        ),
    ),
)

fun herCatalogEntry(name: String): HerCatalogEntry? = herConnectorCatalog.asSequence().flatMap { it.entries }.firstOrNull { it.id == name }

/** The entry at this address, whatever its case or its last slash. */
fun herCatalogEntryAt(url: String): HerCatalogEntry? {
    fun plain(s: String): String {
        val t = s.trim().lowercase()
        return if (t.endsWith("/")) t.dropLast(1) else t
    }
    return herConnectorCatalog.asSequence().flatMap { it.entries }.firstOrNull { plain(it.url) == plain(url) }
}

/** A connector's name as the pages show it: the service's own, for one the page offers. */
fun herConnectorTitle(name: String): String = herCatalogEntry(name)?.name ?: name

/** The host of an address, else the address. */
fun herHost(url: String): String = runCatching { URI(url.trim()).host }.getOrNull() ?: url
