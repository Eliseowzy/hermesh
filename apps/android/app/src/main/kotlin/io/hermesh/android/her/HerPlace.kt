package io.hermesh.android.her

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import io.hermesh.android.AppModel
import io.hermesh.android.AppPrefs
import kotlinx.coroutines.launch
import kotlinx.serialization.json.Json

/**
 * The Her entry while the app runs (docs/her-server.md §9): the environment shown, kept on this phone, and each
 * environment's chat, kept so that going back to one shows it at once.
 */
class HerPlace(private val persistent: Boolean) {
    private var _machine by mutableStateOf(if (persistent) AppPrefs.string("her-env") else null)

    /** The environment shown last. */
    var machine: String?
        get() = _machine
        set(v) {
            _machine = v
            if (persistent) AppPrefs.set("her-env", v)
        }

    /** The conversation on screen when it is one besides Her's main one (null on her main page), so Progress shows its sub-agents. */
    var conversation by mutableStateOf<String?>(null)

    private var consent by mutableStateOf(persistent && AppPrefs.bool("her-ai-consent"))

    /** Whether the owner accepted this phone's local first-use Her AI data-sharing disclosure. */
    var aiConsentAccepted: Boolean
        get() = consent
        set(v) {
            consent = v
            if (persistent) AppPrefs.setBool("her-ai-consent", v)
        }

    /** The latest failed routine run already viewed by the owner ("machineID:botID" -> routineID -> startedKey). */
    var seenRoutineFailures by mutableStateOf<Map<String, Map<String, String>>>(
        if (persistent) AppPrefs.string("her-seen-routine-failures")?.let { runCatching { Json.decodeFromString<Map<String, Map<String, String>>>(it) }.getOrNull() } ?: emptyMap()
        else emptyMap(),
    )
        private set

    private val chats = HashMap<String, HerChat>()

    fun seenFailures(machineID: String, botID: String): Map<String, String> = seenRoutineFailures["$machineID:$botID"] ?: emptyMap()

    fun markRoutineFailureSeen(machineID: String, botID: String, routineID: String, started: String) {
        if (machineID.isEmpty() || botID.isEmpty() || routineID.isEmpty() || started.isEmpty()) return
        val scope = "$machineID:$botID"
        val current = seenRoutineFailures[scope] ?: emptyMap()
        if (current[routineID] == started) return
        seenRoutineFailures = seenRoutineFailures + (scope to current + (routineID to started))
        if (persistent) AppPrefs.set("her-seen-routine-failures", Json.encodeToString(seenRoutineFailures))
    }

    private fun key(machineID: String, conversation: String?) = conversation?.let { "$machineID#$it" } ?: machineID

    /** An environment's chat (or a specific conversation's on it): the one kept, or a new one. */
    fun chat(machineID: String, conversation: String? = null, model: AppModel): HerChat =
        chats.getOrPut(key(machineID, conversation)) { HerChat(machineID, conversation, model) }

    /** An already-created chat, without making a new one. */
    fun existingChat(machineID: String, conversation: String? = null): HerChat? = chats[key(machineID, conversation)]

    fun peekBotID(machineID: String): String? = if (machineID.isEmpty()) null else existingChat(machineID)?.bot?.id

    fun peekPermissionMode(machineID: String): String? {
        if (machineID.isEmpty()) return null
        existingChat(machineID)?.session?.permissionMode?.takeIf { it.isNotEmpty() }?.let { return it }
        for (chat in chats.values) if (chat.machineID == machineID) chat.session?.permissionMode?.takeIf { it.isNotEmpty() }?.let { return it }
        return null
    }

    fun notePermissionMode(machineID: String, mode: String) {
        if (machineID.isEmpty() || mode.isEmpty()) return
        for (chat in chats.values) if (chat.machineID == machineID) chat.notePermissionMode(mode)
    }

    fun stop() {
        chats.values.forEach { it.stop() }
        chats.clear()
    }

    /** Pauses active Her streams while the app is in the background. */
    fun pause() = chats.values.forEach { it.pause() }

    /** Resumes active Her streams on returning to the front, clearing any retry backoff at once. */
    fun resume() = chats.values.forEach { it.resume() }

    /** Forces an immediate reconnect of active Her streams. */
    fun reconnectNow() = chats.values.forEach { it.reconnectNow() }

    /** Reloads kept Her state across created chats after encrypted delta sync. */
    fun reloadKept() = chats.values.forEach { c -> c.scope.launch { c.loadKept() } }

    /** Wakes every environment chat's (or one machine's) retry backoff after connectivity returns. */
    fun wakeRetries(machineID: String? = null) = chats.values.filter { machineID == null || it.machineID == machineID }.forEach { it.wakeRetry() }
}
