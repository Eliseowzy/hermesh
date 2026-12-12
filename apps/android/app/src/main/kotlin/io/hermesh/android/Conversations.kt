package io.hermesh.android

import hermesh.session.v1.SessionOuterClass.SessionProjection
import io.hermesh.sessions.Session
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import java.io.File

/**
 * The last session projections opened, kept in memory and on the phone: going back to one, or opening it again after a
 * launch, shows it at once while GetSession / SubscribeSession brings it up to date.
 */
class Conversations(private val persistent: Boolean = true, private val directoryOverride: File? = null) {
    /** How many are kept. */
    private val keeps = 10
    private val held = HashMap<String, SessionProjection>()

    /** Most recently opened last. */
    private val order = mutableListOf<String>()
    private val writeGen = HashMap<String, Long>()

    private val directory: File get() = directoryOverride ?: File(Core.dataDirectory(HermeshApp.instance), "conversations")

    private fun file(id: String) = File(directory, id.replace("/", "_") + ".pb")

    /** Side-effect-free memory lookup for the first frame. */
    fun peek(id: String): SessionProjection? = held[id]

    /** A kept projection from memory at once, or from disk off the main thread. */
    suspend fun load(id: String): SessionProjection? {
        held[id]?.let {
            touch(id)
            return it
        }
        if (!persistent) return null
        val f = file(id)
        val gen = writeGen[id] ?: 0
        val p = Disk.read(f) ?: return null
        if (held[id] == null && (writeGen[id] ?: 0) == gen) {
            held[id] = p
            touch(id)
        }
        return held[id] ?: p
    }

    /** Keeps a session projection as its page last showed it. */
    fun keep(id: String, proj: SessionProjection) {
        if (proj.itemsCount == 0 && !proj.hasSession()) return
        try {
            val kept = held[id]
            if (kept != null &&
                kept.session.progress.lastEventSeq == proj.session.progress.lastEventSeq &&
                kept.session.status == proj.session.status &&
                kept.session.title == proj.session.title &&
                kept.hasEarlierItems == proj.hasEarlierItems &&
                kept.itemsList.lastOrNull()?.streaming == proj.itemsList.lastOrNull()?.streaming &&
                kept.itemsCount == proj.itemsCount
            ) return
            held[id] = proj
            persist(id, proj)
        } finally {
            touch(id)
        }
    }

    /** Updates a kept projection's session metadata (archived or renamed) at once. */
    fun updateSession(s: Session) {
        val proj = held[s.sessionId] ?: return
        val next = proj.toBuilder().setSession(s).build()
        held[s.sessionId] = next
        persist(s.sessionId, next)
    }

    private fun persist(id: String, proj: SessionProjection) {
        if (!persistent) return
        writeGen[id] = (writeGen[id] ?: 0) + 1
        val dir = directory
        val f = file(id)
        Disk.scope.launch { Disk.write(proj, dir, f) }
    }

    /** Forgets a session deleted. */
    fun forget(id: String) {
        writeGen[id] = (writeGen[id] ?: 0) + 1
        held.remove(id)
        order.remove(id)
        if (persistent) {
            val f = file(id)
            Disk.scope.launch { Disk.remove(f) }
        }
    }

    /** Forgets them all: the phone left the owner. */
    fun forgetAll() {
        writeGen.clear()
        held.clear()
        order.clear()
        if (persistent) {
            val dir = directory
            Disk.scope.launch { Disk.remove(dir) }
        }
    }

    fun touch(id: String) {
        order.remove(id)
        order.add(id)
        while (order.size > keeps) forget(order[0])
    }

    /** One writer for every file kept, in the order asked. */
    private object Disk {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO.limitedParallelism(1))
        private val lock = Mutex()

        suspend fun read(f: File): SessionProjection? = withContext(Dispatchers.IO) {
            lock.withLock { runCatching { SessionProjection.parseFrom(f.readBytes()) }.getOrNull()?.takeIf { it.hasSession() } }
        }

        suspend fun write(proj: SessionProjection, dir: File, f: File) = lock.withLock {
            runCatching {
                dir.mkdirs()
                val tmp = File(f.path + ".tmp")
                tmp.writeBytes(proj.toByteArray())
                tmp.renameTo(f)
            }
        }

        suspend fun remove(f: File) = lock.withLock { f.deleteRecursively() }
    }
}
