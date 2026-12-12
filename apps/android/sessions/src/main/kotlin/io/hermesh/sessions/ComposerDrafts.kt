package io.hermesh.sessions

import hermesh.session.v1.SessionOuterClass.AttachmentRef
import io.hermesh.kit.MemoryPrefs
import io.hermesh.kit.Prefs
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.Json
import java.util.Base64

// A port of HermeshSessions/ComposerDrafts.swift.

/** Unsent composer text and uploaded attachment references for a session or New Session. */
data class ComposerDraft(val text: String = "", val attachments: List<AttachmentRef> = emptyList()) {
    val isEmpty get() = text.isBlank() && attachments.isEmpty()

    companion object {
        val EMPTY = ComposerDraft()
    }
}

/**
 * Remembers unsent composer drafts per session (and one shared New Session draft) in memory and in local prefs,
 * bounded by LRU eviction.
 */
class ComposerDraftStore(
    private val persistent: Boolean = true,
    private val prefs: Prefs = MemoryPrefs(),
    private val storageKey: String = DEFAULT_STORAGE_KEY,
    maxEntries: Int = DEFAULT_MAX_ENTRIES,
) {
    companion object {
        const val NEW_SESSION_KEY = "new"
        const val DEFAULT_MAX_ENTRIES = 50
        const val DEFAULT_STORAGE_KEY = "sessions.composerDrafts"

        fun key(sessionId: String) = if (sessionId.isEmpty()) NEW_SESSION_KEY else "session:$sessionId"

        private val json = Json { ignoreUnknownKeys = true }
    }

    @Serializable
    private data class StoredEntry(val key: String, val text: String, val attachments: List<String>)

    private val maxEntries = maxOf(1, maxEntries)
    private val persisted = HashMap<String, ComposerDraft>()
    private val order = mutableListOf<String>()
    private val live = HashMap<String, ComposerDraft>()

    init {
        if (persistent) load()
    }

    fun draft(key: String): ComposerDraft {
        if (key.isEmpty()) return ComposerDraft.EMPTY
        return live[key] ?: persisted[key] ?: ComposerDraft.EMPTY
    }

    fun save(next: ComposerDraft, key: String) {
        if (key.isEmpty()) return
        val normalized = ComposerDraft(next.text, deduplicate(next.attachments))
        if (draft(key) == normalized) return

        if (normalized.text.isEmpty() && normalized.attachments.isEmpty()) {
            live.remove(key)
            if (removePersisted(key)) flush()
            return
        }
        if (normalized.isEmpty) {
            // Whitespace-only input while typing: keep in live memory without persisting blank junk.
            live[key] = normalized
            if (removePersisted(key)) flush()
            return
        }
        live.remove(key)
        persisted[key] = normalized
        order.remove(key)
        order += key
        while (order.size > maxEntries) {
            val oldest = order.removeAt(0)
            persisted.remove(oldest)
            live.remove(oldest)
        }
        flush()
    }

    fun setText(text: String, key: String) = save(ComposerDraft(text, draft(key).attachments), key)

    fun addAttachment(ref: AttachmentRef, key: String) {
        if (ref.blobSha256.isEmpty()) return
        val cur = draft(key)
        if (cur.attachments.any { it.blobSha256 == ref.blobSha256 }) return
        save(ComposerDraft(cur.text, cur.attachments + ref), key)
    }

    fun removeAttachment(sha256: String, key: String) {
        val cur = draft(key)
        if (cur.attachments.none { it.blobSha256 == sha256 }) return
        save(ComposerDraft(cur.text, cur.attachments.filter { it.blobSha256 != sha256 }), key)
    }

    fun clear(key: String) {
        if (key.isEmpty()) return
        live.remove(key)
        if (removePersisted(key)) flush()
    }

    fun restore(failed: ComposerDraft, key: String): ComposerDraft {
        if (key.isEmpty() || failed.isEmpty) return draft(key)
        val cur = draft(key)
        val parts = listOf(failed.text, cur.text).filter { it.isNotBlank() }
        save(ComposerDraft(parts.joinToString("\n"), deduplicate(failed.attachments + cur.attachments)), key)
        return draft(key)
    }

    fun move(fromKey: String, toKey: String) {
        if (fromKey.isEmpty() || toKey.isEmpty() || fromKey == toKey) return
        val carried = draft(fromKey)
        clear(fromKey)
        if (carried.isEmpty) return
        val existing = draft(toKey)
        val parts = listOf(existing.text, carried.text).filter { it.isNotBlank() }
        save(ComposerDraft(parts.joinToString("\n"), deduplicate(existing.attachments + carried.attachments)), toKey)
    }

    fun forget(sessionId: String) {
        if (sessionId.isEmpty()) return
        clear(key(sessionId))
    }

    fun forgetAll() {
        live.clear()
        persisted.clear()
        order.clear()
        if (persistent) prefs.set(storageKey, null)
    }

    private fun removePersisted(key: String): Boolean {
        val existed = persisted.remove(key) != null
        order.remove(key)
        return existed
    }

    private fun deduplicate(list: List<AttachmentRef>): List<AttachmentRef> {
        val seen = HashSet<String>()
        return list.filter { it.blobSha256.isNotEmpty() && seen.add(it.blobSha256) }
    }

    private fun load() {
        val raw = prefs.string(storageKey) ?: return
        val decoded = runCatching { json.decodeFromString(ListSerializer(StoredEntry.serializer()), raw) }.getOrNull() ?: return
        for (item in decoded) {
            if (item.key.isEmpty()) continue
            val atts = item.attachments.mapNotNull { runCatching { AttachmentRef.parseFrom(Base64.getDecoder().decode(it)) }.getOrNull() }
            val d = ComposerDraft(item.text, deduplicate(atts))
            if (d.isEmpty) continue
            persisted[item.key] = d
            order.remove(item.key)
            order += item.key
        }
        while (order.size > maxEntries) persisted.remove(order.removeAt(0))
    }

    private fun flush() {
        if (!persistent) return
        if (order.isEmpty()) {
            prefs.set(storageKey, null)
            return
        }
        val entries = order.mapNotNull { k ->
            val d = persisted[k]
            if (d == null || d.isEmpty) null else StoredEntry(k, d.text, d.attachments.map { Base64.getEncoder().encodeToString(it.toByteArray()) })
        }
        prefs.set(storageKey, json.encodeToString(ListSerializer(StoredEntry.serializer()), entries))
    }
}
