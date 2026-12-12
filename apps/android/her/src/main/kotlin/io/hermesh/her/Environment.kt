package io.hermesh.her

import hermesh.local.v1.Local
import hermesh.machine.v1.Machine
import io.hermesh.kit.localizedStandardCompare
import java.net.URI
import java.time.Instant

// Her's environments as the phone shows them (docs/her-server.md §9): the machines Her is on for, each as its
// Machine.her last said, the machines the first run offers, and what an environment's connection follows: its
// assistants (bots/subscribe, bots/changed) and models (models/list). Her is the environment's default assistant;
// others her may hold are left alone.

typealias HerMachine = Local.Machine

/**
 * Whether the owner's devices can call `method` of her's protocol on this machine (docs/version-skew.md §6.1): null
 * while unknown (her not running there, or a machine too old to list its methods), which callers take as yes.
 */
fun herAnswers(her: Machine.HerStatus, method: String): Boolean? = if (her.methodsList.isEmpty()) null else method in her.methodsList

/** An assistant as bots/subscribe lists it (her's BotSummary). */
data class HerBot(
    val id: String,
    val name: String,
    /** The assistant every environment has: Her. */
    val isDefault: Boolean,
    /** Messages and approvals since the owner last looked (bots/read). */
    val unread: Int,
    val muted: Boolean,
    /** Its conversation, once there is one: a cleared conversation is a new one. */
    val sessionID: String?,
    /** It is answering: its conversation runs a task. */
    val typing: Boolean,
    /** Its routines, oldest first. */
    val routines: List<HerRoutine>,
    /** Why routines cannot be used now; `routines` is then empty. */
    val routinesError: String?,
    /**
     * The files it sent that the owner has not seen in their list (docs/her-deliverables.md §4.2), and the latest send
     * there: the list changed when it moves.
     */
    val newDeliveries: Int,
    val deliveriesLatest: Int,
) {
    companion object {
        fun of(j: JSON): HerBot? {
            val id = j["id"].string ?: return null
            return HerBot(
                id, j["name"].string ?: "", j["default"].bool ?: false, j["unread"].int ?: 0, j["muted"].bool ?: false,
                j["session_id"].string, j["typing"].bool ?: false, (j["routines"].array ?: emptyList()).mapNotNull(HerRoutine::of),
                j["routines_error"].text, j["new_deliveries"].int ?: 0, j["deliveries_latest"].int ?: 0,
            )
        }
    }
}

/** The list with bots/changed applied: each bot replaces its earlier row or joins; deleted ones leave. */
fun mergeBots(list: List<HerBot>, changed: JSON): List<HerBot> {
    val deleted = (changed["deleted"].array ?: emptyList()).mapNotNull { it.string }.toSet()
    val new = (changed["bots"].array ?: emptyList()).mapNotNull(HerBot::of)
    val ids = new.map { it.id }.toSet()
    return list.filter { it.id !in deleted && it.id !in ids } + new.filter { it.id !in deleted }
}

/** A model of the environment's (models/list). */
data class HerModel(
    /** provider/model-id */
    val id: String,
    val name: String,
    val provider: String,
    /** Its provider's credentials work. */
    val available: Boolean,
    /** In the model menu. */
    val shown: Boolean,
    /**
     * The provider's own thinking levels it offers ("off" when thinking can be switched off); "default" is always
     * possible and not listed. Empty: no control.
     */
    val thinkingLevels: List<String> = emptyList(),
    /** The level a conversation starts with on it. */
    val defaultThinking: String = "default",
)

/** A provider of models, with how it is signed in to. */
data class HerProvider(
    val id: String,
    val name: String,
    val names: Map<String, String>,
    /** "api_key", "connection", "command" or "none". */
    val auth: String,
    /** A Token Plan: a model plan the owner subscribes to, with a key of its own. */
    val plan: Boolean,
    /** A Token Plan's page for its key. */
    val keyPage: URI? = null,
) {
    /** Its name in the app's language (zh-Hans takes `zh`), else its own. */
    fun name(language: String): String = names[language] ?: names[language.substringBefore('-')] ?: name
}

/** What models/list says: the models and the providers. */
data class HerModels(val models: List<HerModel>, val providers: List<HerProvider>, val defaultModel: String? = null) {
    /** The models a menu offers: those the environment can use, and first the current one when it is not. */
    fun menu(current: String?): List<HerModel> {
        val list = models.filter { it.available && it.shown }
        if (current == null || list.any { it.id == current }) return list
        return listOf(models.firstOrNull { it.id == current } ?: HerModel(current, herModelName(current), "", false, false)) + list
    }

    /** A model as people read it: its name, else its id without the provider. */
    fun title(ref: String): String = models.firstOrNull { it.id == ref }?.name ?: herModelName(ref)

    fun provider(id: String): HerProvider? = providers.firstOrNull { it.id == id }

    /** The thinking levels a model offers besides "default" (the Mac's thinking menu); none: no control. */
    fun thinkingLevels(ref: String): List<String> = models.firstOrNull { it.id == ref }?.thinkingLevels ?: emptyList()

    /**
     * The thinking level that goes with a model (the Mac's thinkingFor): `current` when the model offers it, else off
     * when offered, else default.
     */
    fun thinking(ref: String, current: String): String {
        val m = models.firstOrNull { it.id == ref }
        if (current != "default" && m?.thinkingLevels?.contains(current) == true) return current
        return if (m?.thinkingLevels?.contains("off") == true) "off" else "default"
    }

    companion object {
        val none = HerModels(emptyList(), emptyList())

        fun of(j: JSON) = HerModels(
            defaultModel = j["defaults"]["model"].string,
            models = (j["models"].array ?: emptyList()).mapNotNull { m ->
                m["id"].string?.let {
                    HerModel(
                        it, m["name"].string ?: it, m["provider"].string ?: "", m["available"].bool ?: false, m["shown"].bool ?: false,
                        (m["thinking_levels"].array ?: emptyList()).mapNotNull { l -> l.string }, m["default_thinking"].string ?: "default",
                    )
                }
            },
            providers = (j["providers"].array ?: emptyList()).mapNotNull { p ->
                p["id"].string?.let {
                    HerProvider(
                        it, p["name"].string ?: it, (p["names"].obj ?: emptyMap()).mapNotNull { (k, v) -> v.string?.let { s -> k to s } }.toMap(),
                        p["auth"].string ?: "", !p["plan"].isNull, p["plan"]["key_url"].string?.let { u -> runCatching { URI(u) }.getOrNull() },
                    )
                }
            },
        )
    }
}

/** A model's id without its provider ("deepseek/deepseek-chat": deepseek-chat). */
fun herModelName(ref: String): String = ref.split("/", limit = 2).lastOrNull { it.isNotEmpty() } ?: ref

// Environments

/** Reached now: a machine online (the phone is never one). */
fun herReachable(m: HerMachine): Boolean = m.local || m.online

/** The environments: the machines Her is on for, by name. */
fun herEnvironments(machines: List<HerMachine>): List<HerMachine> =
    machines.filter { it.her.enabled }.sortedWith { a, b -> localizedStandardCompare(a.machineName, b.machineName) }

/**
 * Her on without her grant (docs/her-mesh.md §3.4): her machine keeps a key for her (its software knows the mesh), and
 * the owner has not let her use the computers yet, or revoked it.
 */
fun herLacksGrant(m: HerMachine): Boolean = m.her.enabled && !m.her.mesh && !m.her.clientPublicKey.isEmpty

/** The environment to show: the one remembered while it is one, else the first. */
fun herPick(envs: List<HerMachine>, remembered: String?): HerMachine? = envs.firstOrNull { it.machineId == remembered } ?: envs.firstOrNull()

/** Unread messages and approvals over the environments (her counts them). */
fun herUnread(machines: List<HerMachine>): Int = machines.sumOf { if (it.her.enabled) it.her.unread.toInt() else 0 }

/**
 * The other environments with something unread, the most first: the line above Her's box goes to the first
 * (docs/her-env-switch-demo.html).
 */
fun herUnreadElsewhere(machines: List<HerMachine>, excluding: String): List<HerMachine> =
    machines.filter { it.her.enabled && it.machineId != excluding && it.her.unread > 0 }.sortedByDescending { it.her.unread }

/** What an environment's Her is doing. */
sealed class HerEnvState {
    /** Offline, with when it was last seen. */
    data class Offline(val lastSeen: Instant?) : HerEnvState()
    data object Starting : HerEnvState()
    data class Failed(val error: String) : HerEnvState()

    /** Running, with no model connection that works. */
    data object NoModel : HerEnvState()
    data object Ready : HerEnvState()
}

fun herState(m: HerMachine): HerEnvState {
    if (!herReachable(m)) return HerEnvState.Offline(if (m.hasLastSeen()) Instant.ofEpochSecond(m.lastSeen.seconds, m.lastSeen.nanos.toLong()) else null)
    if (m.her.error.isNotEmpty()) return HerEnvState.Failed(m.her.error)
    if (!m.her.running) return HerEnvState.Starting
    return if (m.her.modelReady) HerEnvState.Ready else HerEnvState.NoModel
}

/** A machine the first run offers, and why it can't be chosen when it can't. */
data class HerChoice(val machine: HerMachine, val why: Why?) {
    sealed class Why {
        data object Windows : Why()
        data object Offline : Why()

        /** Its hermeshd is from before Her: it answers, and its status has no Her (docs/version-skew.md §6.7). */
        data object NeedsUpdate : Why()
        data class Unsupported(val reason: String) : Why()
    }
}

/**
 * Where Her can run (docs/her-server.md §9.2): the owner's machines Her is not on for yet, those that can be chosen
 * first. A machine whose Hermesh is from before Her, or a PC's from before her ran on Windows ("windows"), shows, not
 * to be chosen until it is updated; a machine offline can't be asked now. What a machine says of Her is in its status
 * while it answers: Machine.her is kept only once Her was on there.
 */
fun herChoices(machines: List<HerMachine>): List<HerChoice> = machines.filter { !it.her.enabled }.map { m ->
    if (m.hasStatus() && !m.status.hasHer()) return@map HerChoice(m, HerChoice.Why.NeedsUpdate)
    val unsupported = if (m.hasStatus()) m.status.her.unsupported else m.her.unsupported
    when {
        unsupported == "windows" -> HerChoice(m, HerChoice.Why.Windows)
        unsupported.isNotEmpty() -> HerChoice(m, HerChoice.Why.Unsupported(unsupported))
        else -> HerChoice(m, if (herReachable(m)) null else HerChoice.Why.Offline)
    }
}.sortedWith { a, b ->
    if ((a.why == null) != (b.why == null)) (if (a.why == null) -1 else 1) else localizedStandardCompare(a.machine.machineName, b.machine.machineName)
}
