package io.hermesh.her

import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import java.net.URI
import java.time.Instant

// What the environment's console manages (docs/her-server.md §10), as Her's own pages on the phone show it: her skills
// (skills/*), web search (web_search/*), the browsers (browser/status and `[browser]` of config/read), where her data is
// (storage/usage), and the model sign-ins (chatgpt/*, auth/*, models/*). The console's pages read the same answers
// (her/apps/console): what each row says follows them.

// Skills

/** A skill as skills/list gives it (her's SkillEntry). */
data class HerSkill(
    val name: String,
    val description: String,
    /** Its SKILL.md. */
    val path: String,
    /** Its folder on the Her Server: what skills/set_enabled and skills/remove take. */
    val dir: String,
    val group: Group,
    val on: Boolean,
    /** In `~/.her/skills`, so skills/remove takes it. */
    val removable: Boolean,
    /** False when only the owner may call it (`disable-model-invocation`). */
    val modelInvocable: Boolean,
    val argumentHint: String?,
    val source: Source,
    /** Why it did not load, for a broken one. */
    val problem: String?,
) {
    enum class Group(val raw: String) { USER("user"), EXTRA("extra"), SYSTEM("system") }

    /** Where her installed it from (`.her-source.json`). */
    enum class Source { SYSTEM, CATALOG, UPLOAD, LOCAL, EXTRA }

    val id: String get() = dir

    /** What typing it in the conversation looks like. */
    val command: String get() = "/skill:$name"

    companion object {
        fun of(j: JSON): HerSkill? {
            val name = j["name"].string ?: return null
            val path = j["path"].string ?: return null
            val scope = j["scope"].string ?: return null
            val state = j["state"].string ?: "active"
            val (group, source) = when (scope) {
                "system" -> Group.SYSTEM to Source.SYSTEM
                "extra" -> Group.EXTRA to Source.EXTRA
                else -> Group.USER to when (j["source"]["kind"].string) {
                    "catalog" -> Source.CATALOG
                    "upload" -> Source.UPLOAD
                    else -> Source.LOCAL
                }
            }
            return HerSkill(
                name, j["description"].string ?: "", path, herSkillDir(path), group, state != "disabled", j["removable"].bool ?: false,
                j["model_invocable"].bool ?: true, j["argument_hint"].text, source, if (state == "invalid") j["detail"].text else null,
            )
        }
    }
}

/** A skill's folder from its SKILL.md. */
fun herSkillDir(path: String): String {
    for (suffix in listOf("/SKILL.md", "\\SKILL.md", "/skill.md")) {
        if (path.lowercase().endsWith(suffix.lowercase())) return path.dropLast(suffix.length)
    }
    return path
}

/**
 * skills/list as the pages show it: the skills a conversation here would find, by group, those turned off included;
 * and those that did not load. A project's own skills are not the environment's, and a copy another one shadows is not
 * listed.
 */
data class HerSkills(val enabled: Boolean, val skills: List<HerSkill>, val broken: List<HerSkill>) {
    fun group(g: HerSkill.Group): List<HerSkill> = skills.filter { it.group == g }
    val onCount: Int get() = skills.count { it.on }

    companion object {
        val none = HerSkills(true, emptyList(), emptyList())

        fun of(j: JSON): HerSkills {
            val all = (j["skills"].array ?: emptyList()).filter { it["scope"].string != "project" }
            return HerSkills(
                j["enabled"].bool ?: true,
                all.filter { it["state"].string != "invalid" && it["state"].string != "shadowed" }.mapNotNull(HerSkill::of),
                all.filter { it["state"].string == "invalid" }.mapNotNull(HerSkill::of),
            )
        }
    }
}

/** A file of a skill's folder (skills/files). */
data class HerSkillFile(
    /** Relative to the skill's folder. */
    val path: String,
    val dir: Boolean,
    val size: Long,
) {
    val id: String get() = path
}

fun herSkillFiles(j: JSON): List<HerSkillFile> =
    (j["files"].array ?: emptyList()).mapNotNull { f -> f["path"].string?.let { HerSkillFile(it, f["dir"].bool ?: false, f["size"].long ?: 0) } }

// Web search

/** A search service (her's WebSearchSource). */
data class HerSearchSource(
    val id: String,
    val name: String,
    /** It has what it needs. */
    val configured: Boolean,
    /** Its switch: searches skip it when off. */
    val enabled: Boolean,
    val needs: Needs,
    val key: Key?,
    val keyEnv: String?,
    val keyPage: URI?,
    /** Its last search, when that failed: why, and when. */
    val failure: Failure?,
) {
    /** What it needs before it can be used. */
    enum class Needs(val raw: String) { KEY("key"), NOTHING("nothing"), ACCOUNT("account") }

    /** Where its key comes from. */
    enum class Key(val raw: String) { SAVED("saved"), ENV("env"), ACCOUNT("account") }

    data class Failure(val kind: String, val at: Instant)

    val wantsKey: Boolean get() = needs == Needs.KEY && !configured

    /** Its row says to connect an account under Models first. */
    val wantsAccount: Boolean get() = needs == Needs.ACCOUNT && !configured

    companion object {
        fun of(j: JSON): HerSearchSource? {
            val id = j["id"].string ?: return null
            return HerSearchSource(
                id, j["name"].string ?: id, j["configured"].bool ?: false, j["enabled"].bool ?: true,
                Needs.entries.firstOrNull { it.raw == j["needs"].string } ?: Needs.NOTHING,
                Key.entries.firstOrNull { it.raw == j["key"].string }, j["key_env"].text,
                j["key_url"].string?.let { runCatching { URI(it) }.getOrNull() },
                j["failure"]["kind"].string?.let { Failure(it, Instant.ofEpochMilli((j["failure"]["at_ms"].number ?: 0.0).toLong())) },
            )
        }
    }
}

/** web_search/status: whether the model may search, the service it uses now, and the services in order. */
data class HerSearch(val enabled: Boolean, val current: String?, val sources: List<HerSearchSource>) {
    fun source(id: String?): HerSearchSource? = sources.firstOrNull { it.id == id }

    /** Every service turned off: the model can't search. */
    val noneLeft: Boolean get() = sources.none { it.enabled }

    /** The writes that turn one service on or off: `web_search.disabled` lists those off. */
    fun switchEdits(id: String, on: Boolean): JSON {
        val off = sources.filter { if (it.id == id) !on else !it.enabled }.map { it.id }
        return JSON.arr(JSON.obj("key_path" to "web_search.disabled", "value" to off))
    }

    /** The services moved as a list's drag moves them (SwiftUI's onMove: the offsets, and where they go). */
    fun moved(from: Set<Int>, to: Int): List<String> {
        val ids = sources.map { it.id }.toMutableList()
        val sorted = from.sorted()
        val moving = sorted.map { ids[it] }
        val before = from.count { it < to }
        for (i in sorted.reversed()) ids.removeAt(i)
        ids.addAll(to - before, moving)
        return ids
    }

    companion object {
        fun of(j: JSON) = HerSearch(j["enabled"].bool ?: false, j["current"].text, (j["sources"].array ?: emptyList()).mapNotNull(HerSearchSource::of))

        /** The writes that turn the model's searching on or off. */
        fun enabledEdits(on: Boolean): JSON = JSON.arr(JSON.obj("key_path" to "web_search.enabled", "value" to on))

        /** The writes that put the services in `order`. */
        fun orderEdits(order: List<String>): JSON = JSON.arr(JSON.obj("key_path" to "web_search.order", "value" to order))
    }
}

/** web_search/test: whether a search worked, with how many results in how long, or why not. */
data class HerSearchTest(val ok: Boolean, val count: Int, val seconds: Double, val error: String?) {
    companion object {
        fun of(j: JSON) = HerSearchTest(j["ok"].bool ?: false, j["count"].int ?: 0, (j["elapsed_ms"].number ?: 0.0) / 1000, j["error"].text)
    }
}

// Browser

/** How a site may be used: opened and acted on, only opened, asked about, or never. */
enum class HerSiteLevel(val raw: String) { ACT("act"), NAVIGATE("navigate"), ASK("ask"), DENY("deny") }

/**
 * What the Browser page shows (browser/status and `[browser]` of config/read): whether Her controls browsers, where
 * new pages open, the owner's own Chrome, the built-in browser, and the sites.
 */
data class HerBrowsers(
    /** `browser.enabled` as set, null when not. */
    val control: Boolean?,
    /** `browser.default` is "yours". */
    val prefersYours: Boolean,
    /** `browser.extension`, null when not set. */
    val extensionUsed: Boolean?,
    /** `backend = "extension"`: the old way of choosing the owner's Chrome, rewritten on the next write. */
    val legacyBackend: Boolean,
    /** A desktop app shows embedded browsers there. */
    val embedded: Boolean,
    /** The built-in browser shows a window. */
    val window: Boolean,
    /** "macos" or "linux". */
    val os: String,
    /** CPU architecture (`x86_64`, `aarch64`, etc.). */
    val arch: String,
    /** Whether `browser/install` has a Chrome for Testing build for this machine. */
    val canInstall: Boolean,
    /** The browser the built-in browser starts, when there is one. */
    val program: String?,
    /** A Chromium-family browser installed on this machine (excluding Her's own Chrome for Testing). */
    val systemProgram: String?,
    /** Download progress while `browser/install` is running. */
    val installReceived: Long?,
    val installTotal: Long?,
    /** The connected Chrome, as it named itself ("Google Chrome 141.0.7390.54"). */
    val chrome: String?,
    val yours: Yours,
    /** "All sites": ask, navigate or act. */
    val allSites: HerSiteLevel,
    /** The sites set apart from "All sites", by origin. */
    val exceptions: List<Pair<String, HerSiteLevel>>,
) {
    /**
     * The owner's Chrome: not connected and not used; connected, not used yet; used; used but not connected now;
     * connected but too old on one side.
     */
    enum class Yours { OFF, READY, ON, LOST, OUTDATED }

    /** Whether Her controls browsers: as set, else where a desktop app shows them or the owner's Chrome is used. */
    val controlling: Boolean get() = control ?: (embedded || extensionUsed == true)

    /** Where new pages open: the owner's Chrome only while Her uses it and it is connected. */
    val opensInYours: Boolean get() = prefersYours && yours == Yours.ON

    /** Her uses the owner's Chrome, or stops. */
    fun extensionEdits(on: Boolean): JSON {
        val edits = mutableListOf(JSON.obj("key_path" to "browser.extension", "value" to on))
        if (legacyBackend) edits += JSON.obj("key_path" to "browser.backend", "value" to null)
        return JSON.Arr(edits)
    }

    companion object {
        /** From browser/status and config/read's `config`. */
        fun of(status: JSON, config: JSON): HerBrowsers {
            val b = config["browser"]
            val legacyBackend = b["backend"].string == "extension"
            val extensionUsed = b["extension"].bool ?: if (legacyBackend) true else null
            val inst = status["install"].obj
            val ext = status["extension"]
            // "update_extension" or "update_her": connected, but one side must be updated before it can be used.
            val problem = ext["problem"].string != null
            val connected = ext.obj != null && !problem
            val used = extensionUsed == true
            val sites = (b["sites"].obj ?: emptyMap()).mapNotNull { (k, v) -> HerSiteLevel.entries.firstOrNull { it.raw == v.string }?.let { k to it } }.toMap()
            val all = sites["*"]
            return HerBrowsers(
                control = b["enabled"].bool,
                prefersYours = b["default"].string == "yours",
                extensionUsed = extensionUsed,
                legacyBackend = legacyBackend,
                embedded = status["embedded"].bool ?: false,
                window = status["window"].bool ?: false,
                os = if (status["os"].string == "linux") "linux" else "macos",
                arch = status["arch"].string ?: "",
                canInstall = status["can_install"].bool ?: true,
                program = status["program"].text,
                systemProgram = status["system_program"].text,
                installReceived = inst?.get("received")?.number?.toLong(),
                installTotal = inst?.get("total")?.number?.toLong(),
                chrome = if (connected) ext["browser"].text else null,
                yours = when {
                    problem -> Yours.OUTDATED
                    connected -> if (used) Yours.ON else Yours.READY
                    used -> Yours.LOST
                    else -> Yours.OFF
                },
                allSites = if (all == HerSiteLevel.NAVIGATE || all == HerSiteLevel.ACT) all else HerSiteLevel.ASK,
                exceptions = sites.filterKeys { it != "*" }.toSortedMap().map { (k, v) -> k to v },
            )
        }

        fun controlEdits(on: Boolean): JSON = JSON.arr(JSON.obj("key_path" to "browser.enabled", "value" to on))

        fun defaultEdits(yours: Boolean): JSON = JSON.arr(JSON.obj("key_path" to "browser.default", "value" to if (yours) "yours" else "builtin"))

        /** "All sites" set: asking is no `"*"` at all. */
        fun allSitesEdits(level: HerSiteLevel): JSON =
            JSON.arr(JSON.obj("key_path" to siteKey("*"), "value" to if (level == HerSiteLevel.ASK) null else level.raw))

        /** A site set apart, or (null) taken out. */
        fun siteEdits(origin: String, level: HerSiteLevel?): JSON = JSON.arr(JSON.obj("key_path" to siteKey(origin), "value" to level?.raw))

        /** A site as `browser.sites` keys it: an origin is quoted, as it has dots and a colon. */
        fun siteKey(origin: String): String = "browser.sites.${JSON.Str(origin).encoded()}"
    }
}

/** An address's user info, host and port (-1 for none), as Swift's URLComponents reads them; null when it has no authority. */
private data class Authority(val user: String?, val host: String, val port: Int)

private fun authority(uri: URI): Authority? {
    if (uri.host != null) return Authority(uri.userInfo, uri.host, uri.port)
    // A host Java's URI won't name (an underscore in it): read it from the authority.
    val raw = uri.rawAuthority ?: return null
    val user = raw.substringBeforeLast('@', "").ifEmpty { null }
    val rest = raw.substringAfterLast('@')
    val colon = if (rest.startsWith("[")) rest.indexOf("]:").let { if (it < 0) -1 else it + 1 } else rest.lastIndexOf(':')
    val host = if (colon < 0) rest else rest.substring(0, colon)
    val port = if (colon < 0) -1 else rest.substring(colon + 1).toIntOrNull() ?: return null
    return Authority(user, host, port)
}

private val reScheme = Regex("^[a-zA-Z][a-zA-Z0-9+.-]*://")

/**
 * A site as the owner types it, as her keeps it: the origin of an http(s) address, a bare host being https. Null when
 * it is none.
 */
fun herSiteOrigin(text: String): String? {
    val t = text.trim()
    if (t.isEmpty()) return null
    val full = if (reScheme.containsMatchIn(t)) t else "https://$t"
    val u = runCatching { URI(full) }.getOrNull() ?: return null
    val scheme = u.scheme?.lowercase() ?: return null
    if (scheme != "https" && scheme != "http") return null
    val a = authority(u) ?: return null
    val host = a.host.lowercase()
    if (host.isEmpty() || a.user != null) return null
    val port = if (a.port < 0 || (scheme == "https" && a.port == 443) || (scheme == "http" && a.port == 80)) "" else ":${a.port}"
    return "$scheme://$host$port"
}

/** One JPEG frame received from `browser/live_frame` during a remote headless Live View session. */
data class HerLiveFrame(
    val sessionID: String,
    val tab: String,
    val data: String,
    val width: Int,
    val height: Int,
    val url: String,
    val title: String,
) {
    companion object {
        fun of(j: JSON): HerLiveFrame? {
            val sessionID = j["session_id"].string ?: return null
            val tab = j["tab"].string ?: return null
            val data = j["data"].string ?: return null
            return HerLiveFrame(sessionID, tab, data, (j["width"].number ?: 0.0).toInt(), (j["height"].number ?: 0.0).toInt(), j["url"].string ?: "", j["title"].string ?: "")
        }
    }
}

/** Swift's rounded(): half away from zero. */
private fun rounded(d: Double): Double = if (d < 0) -Math.floor(-d + 0.5) else Math.floor(d + 0.5)

/** Maps a touch point inside a container rendering an aspect-fit frame to CSS pixel coordinates of the remote page. */
fun herMapLivePoint(x: Double, y: Double, containerWidth: Double, containerHeight: Double, pageWidth: Int, pageHeight: Int): Pair<Double, Double>? {
    if (containerWidth <= 0 || containerHeight <= 0 || pageWidth <= 0 || pageHeight <= 0) return null
    val pw = pageWidth.toDouble()
    val ph = pageHeight.toDouble()
    val scale = minOf(containerWidth / pw, containerHeight / ph)
    val renderedW = pw * scale
    val renderedH = ph * scale
    val offsetX = (containerWidth - renderedW) / 2
    val offsetY = (containerHeight - renderedH) / 2
    if (x < offsetX || y < offsetY || x >= offsetX + renderedW || y >= offsetY + renderedH) return null
    return minOf(pw - 1, rounded((x - offsetX) / scale)) to minOf(ph - 1, rounded((y - offsetY) / scale))
}

// Storage

/** Where her data is on the Her Server, and how much of each kind (storage/usage). Only to read. */
data class HerStorage(
    val home: String,
    /** HER_HOME put it somewhere other than `~/.her`. */
    val custom: Boolean,
    val total: Long,
    val parts: List<Part>,
) {
    data class Part(
        /** files, sent, conversations, trash, memory, browser, cache or other. */
        val kind: String,
        val bytes: Long,
    ) {
        val id: String get() = kind
    }

    /** The parts by size, the largest first: a bar's segments and the list under it. */
    val bySize: List<Part> get() = parts.sortedByDescending { it.bytes }

    companion object {
        fun of(j: JSON) = HerStorage(
            j["home"].string ?: "", j["custom"].bool ?: false, (j["total"].number ?: 0.0).toLong(),
            (j["parts"].array ?: emptyList()).mapNotNull { p -> p["kind"].string?.let { Part(it, (p["bytes"].number ?: 0.0).toLong()) } },
        )
    }
}

// Models

/** The ChatGPT subscription's sign-in (chatgpt/status). */
data class HerChatGPT(
    /** idle, pending, connected, failed or cancelled: the sign-in. */
    val state: String,
    val account: String?,
    /** The connection her keeps, when there is one: ready, needs_login… */
    val connection: String?,
    /** The provider its models are under. */
    val provider: String?,
) {
    val ready: Boolean get() = connection == "ready"

    /** Signed in once, and the sign-in no longer works. */
    val expired: Boolean get() = connection == "needs_login"
    val pending: Boolean get() = state == "pending"

    companion object {
        fun of(j: JSON) = HerChatGPT(j["state"].string ?: "idle", j["account"].text, j["connection"]["state"].string, j["connection"]["provider_id"].string)
    }
}

/** The OpenCode Go subscription's sign-in (opencode/status). */
data class HerOpenCode(
    val state: String,
    val loginId: String?,
    val authorizeUrl: String?,
    val userCode: String?,
    val message: String?,
    val connection: String?,
    val provider: String?,
) {
    val ready: Boolean get() = connection == "ready"
    val expired: Boolean get() = connection == "needs_login"
    val pending: Boolean get() = state == "pending"

    companion object {
        fun of(j: JSON) = HerOpenCode(
            j["state"].string ?: "idle",
            j["login_id"].text,
            j["authorize_url"].text,
            j["user_code"].text,
            j["message"].text,
            j["connection"]["state"].string,
            j["connection"]["provider_id"].string,
        )
    }
}

/** A provider as the Models page lists it (her's ProviderSummary). */
data class HerProviderRow(
    val id: String,
    val name: String,
    val names: Map<String, String>,
    /** api_key, connection, command or none. */
    val auth: String,
    /** stored, env, config, command, connection, not_required or missing. */
    val credential: String,
    /** The variable the key comes from, when `credential` is env. */
    val credentialSource: String?,
    val plan: Boolean,
    val keyPage: URI?,
    /** Its models in models/list, and those in the model menu; null while it has no credentials. */
    val models: Int?,
    val shown: Int?,
    /** A refresh of its list runs, or the last one failed. */
    val refreshing: Boolean,
    val listingError: String?,
    val fetchedAt: Instant?,
    /** Where its list came from: provider, catalog, unsupported or config. */
    val listingSource: String?,
    /** Its Token Plan's list can be asked for again. */
    val dynamicModels: Boolean,
    /** A service added by its address: its host (custom-endpoint-design §11). */
    val customHost: String?,
) {
    fun name(language: String): String = names[language] ?: names[language.substringBefore('-')] ?: name

    /** Its key is kept in her's credential store, or it is a service added by its address, so it can be removed here. */
    val removable: Boolean get() = credential == "stored" || customHost != null

    companion object {
        fun of(p: JSON): HerProviderRow? {
            val id = p["id"].string ?: return null
            val l = p["listing"]
            return HerProviderRow(
                id, p["name"].string ?: id, (p["names"].obj ?: emptyMap()).mapNotNull { (k, v) -> v.string?.let { k to it } }.toMap(),
                p["auth"].string ?: "", p["credential"].string ?: "missing", p["credential_source"].text,
                !p["plan"].isNull && p["plan"].obj != null, p["plan"]["key_url"].string?.let { runCatching { URI(it) }.getOrNull() },
                l["models"].int, l["shown"].int, l["refreshing"].bool ?: false, l["error"]["message"].text,
                l["fetched_at"].string?.let(::rfc3339), l["source"].string, p["plan"]["dynamic_models"].bool ?: false,
                p["custom"]["base_url"].string?.let { u ->
                    runCatching { URI(u) }.getOrNull()?.let { uri -> authority(uri)?.let { a -> if (a.port >= 0) "${a.host}:${a.port}" else a.host } } ?: u
                },
            )
        }
    }
}

/** The order the Token Plans are offered in; one not named here comes after them, by name. */
private val herPlanOrder = listOf("bailian-token-plan", "tencent-token-plan", "volcengine-agent-plan", "volcengine-coding-plan", "zai-coding-plan", "zhipu-coding-plan", "opencode-go")

/** models/list's providers as the Models page groups them. */
data class HerProviders(val all: List<HerProviderRow>) {
    private fun planRank(p: HerProviderRow) = herPlanOrder.indexOf(p.id).let { if (it < 0) herPlanOrder.size else it }

    /** The Token Plans, in their order. */
    val plans: List<HerProviderRow> get() = all.filter { it.plan }.sortedWith(compareBy({ planRank(it) }, { it.name }))

    /** The Token Plans with a key. */
    val addedPlans: List<HerProviderRow> get() = plans.filter { it.credential != "missing" }

    /** The Token Plans without one, to connect. */
    val plansLeft: List<HerProviderRow> get() = plans.filter { it.credential == "missing" }

    /** Providers with a key from somewhere, and every service added by its address (a local one takes no key); the built-in keyless ones need nothing. */
    val keyed: List<HerProviderRow> get() = all.filter { it.customHost != null || (!it.plan && it.auth == "api_key" && it.credential != "missing") }

    /** Providers that take a key and have none yet: what adding one offers. */
    val keyChoices: List<HerProviderRow>
        get() = all.filter { !it.plan && it.customHost == null && it.auth == "api_key" && it.credential == "missing" && it.id != "deepseek-anthropic" }

    companion object {
        fun of(j: JSON) = HerProviders((j["providers"].array ?: emptyList()).mapNotNull(HerProviderRow::of))
    }
}

/** A model as a provider's list shows it, with whether it is in the model menu. */
fun herProviderModels(j: JSON, provider: String): List<HerModel> = HerModels.of(j).models.filter { it.provider == provider }

// Calls

/** What an uploaded skill would be, from installSkill. */
data class HerSkillInstall(val skill: HerSkill?, val target: String, val conflict: String?)

/** The calls the console's pages make here, through a function that calls her. */
class HerAbilityCalls(val call: suspend (method: String, params: JSON) -> JSON) {
    suspend fun skills(): HerSkills = HerSkills.of(call("skills/list", JSON.obj()))
    suspend fun setSkill(s: HerSkill, on: Boolean) { call("skills/set_enabled", JSON.obj("path" to s.dir, "enabled" to on)) }
    suspend fun removeSkill(s: HerSkill) { call("skills/remove", JSON.obj("path" to s.dir)) }
    suspend fun skillFiles(s: HerSkill): List<HerSkillFile> = herSkillFiles(call("skills/files", JSON.obj("path" to s.dir)))

    /** A file of a skill as text, or null when it is not text. */
    suspend fun skillFile(s: HerSkill, file: String): String? {
        val j = call("skills/read", JSON.obj("path" to s.dir, "file" to file))
        return if (j["binary"].bool == true) null else j["text"].string
    }

    /** Checks an uploaded skill (`dryRun`) or installs it; what it found, where it goes, and a skill of the same name there. */
    suspend fun installSkill(from: String, dryRun: Boolean, replace: Boolean = false): HerSkillInstall {
        val j = call("skills/install", JSON.obj("from" to from, "dry_run" to dryRun, "replace" to replace))
        return HerSkillInstall(HerSkill.of(j["skill"]), j["target"].string ?: "", j["conflict"].text)
    }

    suspend fun search(): HerSearch = HerSearch.of(call("web_search/status", JSON.obj()))
    suspend fun testSearch(id: String): HerSearchTest = HerSearchTest.of(call("web_search/test", JSON.obj("source" to id)))

    /** Saves a key for a search service; whether her took it, and its test. */
    suspend fun setSearchKey(id: String, key: String): Pair<Boolean, HerSearchTest> {
        val j = call("web_search/set_key", JSON.obj("source" to id, "key" to key.trim()))
        return (j["saved"].bool ?: false) to HerSearchTest.of(j["test"])
    }

    suspend fun removeSearchKey(id: String) { call("credentials/delete", JSON.obj("name" to "web-search.$id")) }

    suspend fun browser(): HerBrowsers = coroutineScope {
        val status = async { call("browser/status", JSON.obj()) }
        val config = async { call("config/read", JSON.obj()) }
        HerBrowsers.of(status.await(), config.await()["config"])
    }

    suspend fun installBrowser() { call("browser/install", JSON.obj()) }

    suspend fun storage(): HerStorage = HerStorage.of(call("storage/usage", JSON.obj()))

    /** Writes to her's user file. */
    suspend fun write(edits: JSON) { call("config/write", JSON.obj("layer" to "user", "edits" to edits)) }

    suspend fun chatGPT(): HerChatGPT = HerChatGPT.of(call("chatgpt/status", JSON.obj()))

    /** Forgets the ChatGPT account: its connection goes. */
    suspend fun forgetChatGPT(): HerChatGPT {
        call("connections/remove", JSON.obj("connection_id" to "chatgpt-api"))
        return chatGPT()
    }

    suspend fun openCode(): HerOpenCode = HerOpenCode.of(call("opencode/status", JSON.obj()))
    suspend fun openCodeLogin(): HerOpenCode = HerOpenCode.of(call("opencode/login", JSON.obj()))
    suspend fun openCodeCancel(loginId: String): HerOpenCode = HerOpenCode.of(call("opencode/cancel", JSON.obj("login_id" to loginId)))
    suspend fun openCodeLogout(): HerOpenCode = HerOpenCode.of(call("opencode/logout", JSON.obj()))

    suspend fun providers(): Pair<HerProviders, HerModels> {
        val j = call("models/list", JSON.obj())
        return HerProviders.of(j) to HerModels.of(j)
    }

    /** Saves a provider's key; whether her could check it with the provider. */
    suspend fun setKey(provider: String, key: String): Boolean =
        call("auth/set", JSON.obj("provider" to provider, "api_key" to key.trim()))["verified"].bool ?: false

    suspend fun removeKey(provider: String) { call("auth/delete", JSON.obj("provider" to provider)) }

    /** Removes a service added by its address, its saved key with it. */
    suspend fun removeProvider(id: String) { call("providers/remove", JSON.obj("id" to id)) }
    suspend fun refreshModels(provider: String) { call("models/refresh", JSON.obj("provider" to provider)) }
    suspend fun showModel(id: String, shown: Boolean) { call("models/show", JSON.obj("model" to id, "shown" to shown)) }
}
