package io.hermesh.her

import java.time.Instant

// Her's chat channels as the app sees them (docs/her-channels.md §4.6, §6.8), as the Mac's channels.ts and the
// iPhone's Channels.swift do: hermeshd answers the channels/* calls on her environment's connection; nothing is
// pushed, so a page open on them reads again every two seconds.

/** A chat channel her can be on. */
enum class HerChannelKind(val id: String) {
    Feishu("feishu"), Lark("lark"), Telegram("telegram"), Weixin("weixin");

    companion object {
        fun of(id: String?): HerChannelKind? = entries.firstOrNull { it.id == id }
    }
}

/** An account's state in a few words. */
sealed class HerChannelState {
    /** Connected, waiting for the owner to send the claim code. */
    data object Claim : HerChannelState()
    /** The channel no longer takes the token or the secret. */
    data object Unauthorized : HerChannelState()
    /** It does not work, and why when the channel said. */
    data class Failed(val reason: String?) : HerChannelState()
    data object Connected : HerChannelState()
    data object Connecting : HerChannelState()

    /** Whether the owner has something to do. */
    val warns: Boolean get() = this is Claim || this is Unauthorized || this is Failed
}

/** An account on a channel: a Feishu or Lark app, or a Telegram bot (channels/list). */
data class HerChannelAccount(
    val id: String,
    val kind: HerChannelKind,
    /** The bot's name on its channel. */
    val name: String,
    val ownerName: String,
    /** "connecting", "connected", "reconnecting", "unauthorized" or "failed". */
    val state: String,
    val reason: String?,
    val places: Int,
    val claimed: Boolean,
    /** What the owner has to do for the account to work: "claim", "unauthorized" or "failed". */
    val problem: String?,
    /** Telegram: the bot hears only commands in groups. */
    val groupPrivacy: Boolean,
    /** Telegram's @handle, without the @. */
    val username: String?,
) {
    /** The account's state, and whether the owner has something to do. */
    val look: HerChannelState
        get() = when {
            problem == "claim" -> HerChannelState.Claim
            problem == "unauthorized" || state == "unauthorized" -> HerChannelState.Unauthorized
            problem == "failed" || state == "failed" -> HerChannelState.Failed(reason)
            state == "connected" -> HerChannelState.Connected
            else -> HerChannelState.Connecting
        }

    companion object {
        fun of(j: JSON): HerChannelAccount? {
            val id = j["id"].string ?: return null
            val kind = HerChannelKind.of(j["kind"].string) ?: return null
            return HerChannelAccount(
                id = id, kind = kind, name = j["name"].string ?: "", ownerName = j["owner"]["name"].string ?: "",
                state = j["status"]["state"].string ?: "connecting", reason = j["status"]["reason"].text,
                places = j["places"].int ?: 0, claimed = j["claimed"].bool ?: false, problem = j["problem"].text,
                groupPrivacy = j["group_privacy"].bool ?: false, username = j["username"].text,
            )
        }
    }
}

/** One who asked Her in a place. */
data class HerChannelAsker(val id: String, val name: String, val blocked: Boolean, val owner: Boolean, val last: Instant?) {
    companion object {
        fun of(j: JSON): HerChannelAsker? {
            val id = j["id"].string ?: return null
            return HerChannelAsker(id, j["name"].string ?: id, j["blocked"].bool ?: false, j["owner"].bool ?: false, herDate(j["last"]))
        }
    }
}

/** A place Her is in on an account: a group, or a direct chat (channels/places). */
data class HerChannelPlace(
    /** The place's key in her's calls. */
    val id: String,
    val name: String,
    val group: Boolean,
    /** The owner's direct chat: Her's main conversation. */
    val main: Boolean,
    /** The place's conversation, once someone asked there. */
    val conversation: String?,
    val paused: Boolean,
    /** Her is no longer in the group. */
    val gone: Boolean,
    val askers: List<HerChannelAsker>,
    val updated: Instant?,
) {
    /** Who asked, the owner aside: the people the owner may block. */
    val others: List<HerChannelAsker> get() = askers.filter { !it.owner }

    companion object {
        fun of(j: JSON): HerChannelPlace? {
            val key = j["key"].string ?: return null
            return HerChannelPlace(
                id = key, name = j["place"]["name"].string ?: "", group = j["place"]["kind"].string == "group",
                main = j["main"].bool ?: false, conversation = j["conv"].text, paused = j["paused"].bool ?: false,
                gone = j["gone"].bool ?: false, askers = (j["askers"].array ?: emptyList()).mapNotNull(HerChannelAsker::of),
                updated = herDate(j["updated"]),
            )
        }
    }
}

/** What a Feishu or Lark app made by hand needs, as a scan sets it up. */
data class HerChannelManual(
    /** The permissions, as the developer console's import takes them. */
    val scopes: String,
    /** The events and callbacks to subscribe to, one a line. */
    val events: String,
) {
    companion object {
        fun of(j: JSON): HerChannelManual? {
            if (j.obj == null) return null
            val events = ((j["events"].array ?: emptyList()) + (j["callbacks"].array ?: emptyList())).mapNotNull { it.string }
            return HerChannelManual(j["scopes"].prettyObjectString, events.joinToString("\n"))
        }
    }
}

/** What the Channels card says: how many need the owner, none yet, or how many are in. */
sealed class HerChannelsCard {
    data class Attention(val count: Int) : HerChannelsCard()
    data object Empty : HerChannelsCard()
    data class On(val count: Int) : HerChannelsCard()
}

/** The channels: the accounts, the kinds her environment can add, and what one made by hand needs. */
data class HerChannels(val accounts: List<HerChannelAccount>, val kinds: List<HerChannelKind>, val manual: HerChannelManual?) {
    val card: HerChannelsCard
        get() {
            val problems = accounts.count { it.problem != null }
            return when {
                problems > 0 -> HerChannelsCard.Attention(problems)
                accounts.isEmpty() -> HerChannelsCard.Empty
                else -> HerChannelsCard.On(accounts.size)
            }
        }

    companion object {
        fun of(j: JSON) = HerChannels(
            (j["accounts"].array ?: emptyList()).mapNotNull(HerChannelAccount::of),
            (j["kinds"].array ?: emptyList()).mapNotNull { HerChannelKind.of(it.string) },
            HerChannelManual.of(j["manual"]),
        )
    }
}

/**
 * A Feishu or Lark app being made by a scan, or a WeChat bot signed in by one (channels/registration): "waiting",
 * "connected", "expired", "denied" or "failed"; WeChat's also "scanned" (confirm on the phone), "need_code" and
 * "bad_code" (type the digits the phone shows), and "blocked" (too many wrong digits). url: what WeChat's code says now.
 */
data class HerRegistration(val state: String, val accountId: String?, val error: String?, val url: String? = null) {
    companion object {
        fun of(j: JSON) = HerRegistration(j["state"].string ?: "waiting", j["account_id"].text, j["error"].text, j["url"].text)
    }
}

/** An account just connected by token or by hand, and the code its owner sends it. */
data class HerChannelConnected(val accountId: String, val name: String, val code: String) {
    companion object {
        fun of(j: JSON) = HerChannelConnected(j["account_id"].string ?: "", j["name"].string ?: "", j["code"].string ?: "")
    }
}

/** The channels calls (channels/list and the rest), on the environment's connection. */
class HerChannelCalls(val call: suspend (method: String, params: JSON) -> JSON) {
    suspend fun list(): HerChannels = HerChannels.of(call("channels/list", JSON.obj()))
    suspend fun places(account: String): List<HerChannelPlace> =
        (call("channels/places", JSON.obj("account_id" to account))["places"].array ?: emptyList()).mapNotNull(HerChannelPlace::of)
    suspend fun setPaused(account: String, place: String, on: Boolean) { call("channels/set_paused", JSON.obj("account_id" to account, "place" to place, "on" to on)) }
    suspend fun setBlocked(account: String, person: String, on: Boolean) { call("channels/set_blocked", JSON.obj("account_id" to account, "person" to person, "on" to on)) }
    suspend fun clear(account: String, place: String) { call("channels/clear", JSON.obj("account_id" to account, "place" to place)) }
    suspend fun claimCode(account: String): String = call("channels/claim_code", JSON.obj("account_id" to account))["code"].string ?: ""
    suspend fun remove(account: String) { call("channels/remove", JSON.obj("account_id" to account)) }
    suspend fun connectTelegram(token: String): HerChannelConnected = HerChannelConnected.of(call("channels/connect", JSON.obj("kind" to "telegram", "token" to token)))
    suspend fun connect(kind: HerChannelKind, appId: String, secret: String): HerChannelConnected =
        HerChannelConnected.of(call("channels/connect", JSON.obj("kind" to kind.id, "app_id" to appId, "app_secret" to secret)))
    /** Starts making an app by a scan: its id and the address to open in Feishu. */
    suspend fun register(kind: HerChannelKind): Pair<String, String> {
        val j = call("channels/register", JSON.obj("kind" to kind.id))
        return (j["id"].string ?: "") to (j["url"].string ?: "")
    }
    suspend fun registration(id: String): HerRegistration = HerRegistration.of(call("channels/registration", JSON.obj("id" to id)))
    suspend fun cancelRegistration(id: String) { call("channels/register_cancel", JSON.obj("id" to id)) }
    /** The digits WeChat shows on the phone, for a WeChat sign-in that asks for them. */
    suspend fun registrationCode(id: String, code: String) { call("channels/register_code", JSON.obj("id" to id, "code" to code)) }
}

/** A message a channel brought, apart: where and from whom, what was said, and the group's talk before it. */
data class HerChannelMessage(val place: String, val from: String, val number: String, val text: String, val background: String)

/** The first line of a message a channel brought (docs/her-channels.md §6.3). */
private val herChannelHeader = Regex("""^\[([^\]\n]+?) ?· 来自 ([^\]\n]+) · 消息号 (m\d+)\]$""")
private val herChannelBackground = Regex("""\n*<background>\n?([\s\S]*?)</background>\s*$""")

/** The parts of a message a channel brought; null for the owner's own words in the app. */
fun herChannelMessage(text: String): HerChannelMessage? {
    val nl = text.indexOf('\n')
    val m = herChannelHeader.matchEntire(if (nl < 0) text else text.substring(0, nl)) ?: return null
    var rest = if (nl < 0) "" else text.substring(nl + 1)
    var background = ""
    herChannelBackground.find(rest)?.let { b ->
        background = b.groupValues[1].trim()
        rest = rest.substring(0, b.range.first)
    }
    return HerChannelMessage(m.groupValues[1], m.groupValues[2], m.groupValues[3], rest.trimEnd(), background)
}
