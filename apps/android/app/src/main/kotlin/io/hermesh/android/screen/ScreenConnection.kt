package io.hermesh.android.screen

import android.net.LocalSocket
import android.net.LocalSocketAddress
import android.os.Process
import hermesh.screen.v1.Screen
import org.json.JSONObject
import java.io.InputStream
import java.io.OutputStream
import java.net.URLEncoder
import java.util.concurrent.Executors

/** The connection's state, as the core reports it (internal/owner/screen.go). */
data class ScreenLink(
    /** "connecting", "connected", "reconnecting", "failed". */
    val phase: String = "connecting",
    /** "direct", or "relay" when the packets go through the relay. */
    val path: String? = null,
    val rttMs: Int? = null,
    /** Relayed though both ends look to be on one network, where a direct path should have worked. */
    val nearby: Boolean? = null,
    /** Why the session ended, with phase "failed". */
    val error: String? = null,
) {
    companion object {
        fun parse(json: ByteArray): ScreenLink? = runCatching {
            val o = JSONObject(String(json, Charsets.UTF_8))
            ScreenLink(
                phase = o.optString("phase", "connecting"),
                path = o.optString("path").takeIf { o.has("path") && !o.isNull("path") },
                rttMs = if (o.has("rtt_ms") && !o.isNull("rtt_ms")) o.optInt("rtt_ms") else null,
                nearby = if (o.has("nearby") && !o.isNull("nearby")) o.optBoolean("nearby") else null,
                error = o.optString("error").takeIf { o.has("error") && !o.isNull("error") },
            )
        }.getOrNull()
    }
}

/**
 * One Computer Control session with a machine (docs/computer-control.md): a connection to the core's
 * /screen/<machine> on its Unix socket, which becomes messages both ways. Frames, the machine's reports and the
 * connection's state come in on a thread of its own and are handed to the callbacks there; input goes out from any
 * thread. Closing it ends the session.
 */
class ScreenConnection {
    private object Kind {
        const val INPUT: Byte = 0x69
        const val MOVE: Byte = 0x6D
        const val KEYFRAME: Byte = 0x6B
        const val VIDEO: Byte = 0x76
        const val STATE: Byte = 0x65
        const val STATUS: Byte = 0x70
    }

    @Volatile var onFrame: ((key: Boolean, annexB: ByteArray) -> Unit)? = null
    @Volatile var onEvent: ((Screen.ScreenEvent) -> Unit)? = null
    @Volatile var onLink: ((ScreenLink) -> Unit)? = null

    // stateLock only guards socket, closed and the callbacks; never held across I/O so close() never blocks.
    private val stateLock = Any()
    private val writeLock = Any()
    private var socket: LocalSocket? = null
    private var out: OutputStream? = null
    private var closed = false

    /** Opens the session and reads until it ends; onLink gets "failed" last, unless close ended it. */
    fun start(socketName: String, token: String, machineID: String, name: String, pointer: Boolean) {
        Thread({
            val reason = runCatching { run(socketName, token, machineID, name, pointer) }.getOrElse { "" }
            val linkCB: ((ScreenLink) -> Unit)?
            val s: LocalSocket?
            synchronized(stateLock) {
                val wasClosed = closed
                linkCB = if (wasClosed) null else onLink
                closed = true
                s = socket
                socket = null
                out = null
                onFrame = null
                onEvent = null
                onLink = null
            }
            runCatching { s?.close() }
            writer.shutdown()
            linkCB?.invoke(ScreenLink(phase = "failed", error = reason))
        }, "screen-connection").start()
    }

    /** Ends the session from any thread without waiting for in-flight I/O. */
    fun close() {
        writer.shutdown()
        val s: LocalSocket?
        synchronized(stateLock) {
            closed = true
            s = socket
            onFrame = null
            onEvent = null
            onLink = null
        }
        runCatching { s?.shutdownInput() }
        runCatching { s?.close() }
    }

    fun send(input: Screen.Input) {
        write(if (input.eventCase == Screen.Input.EventCase.MOVE) Kind.MOVE else Kind.INPUT, input.toByteArray())
    }

    /** The frames can't be shown: ask for one that needs none before it. */
    fun requestKeyframe() = write(Kind.KEYFRAME, ByteArray(0))

    /** Input goes out in order on a thread of its own: Android refuses network I/O on the main thread. */
    private val writer = Executors.newSingleThreadExecutor { Thread(it, "screen-input") }

    private fun write(kind: Byte, payload: ByteArray) {
        val n = payload.size + 1
        val msg = ByteArray(payload.size + 5)
        msg[0] = (n ushr 24).toByte(); msg[1] = (n ushr 16).toByte(); msg[2] = (n ushr 8).toByte(); msg[3] = n.toByte()
        msg[4] = kind
        System.arraycopy(payload, 0, msg, 5, payload.size)
        if (synchronized(stateLock) { closed }) return
        runCatching {
            writer.execute {
                synchronized(writeLock) {
                    val o = synchronized(stateLock) { if (closed) null else out } ?: return@execute
                    runCatching { o.write(msg); o.flush() }
                }
            }
        }
    }

    /** Returns why the session ended, as far as this side knows. */
    private fun run(socketName: String, token: String, machineID: String, name: String, pointer: Boolean): String {
        val s = try {
            dialScreenSocket(socketName)
        } catch (e: Exception) {
            return "The Hermesh core is not running"
        }
        synchronized(stateLock) {
            if (closed) {
                runCatching { s.close() }
                return "The Hermesh core is not running"
            }
            socket = s
            out = s.getOutputStream()
        }
        val query = "name=" + URLEncoder.encode(name, "UTF-8").replace("+", "%20") + "&pointer=" + (if (pointer) "1" else "0")
        val request = "GET /screen/$machineID?$query HTTP/1.1\r\nHost: hermesh\r\nAuthorization: Bearer $token\r\nConnection: Upgrade\r\nUpgrade: hermesh-screen\r\n\r\n"
        try {
            synchronized(writeLock) { s.getOutputStream().apply { write(request.toByteArray()); flush() } }
        } catch (e: Exception) {
            return "write"
        }
        val input: InputStream = s.getInputStream()
        val buffer = Buffer()
        val chunk = ByteArray(256 * 1024)
        fun fill(): Boolean {
            val n = try { input.read(chunk) } catch (e: Exception) { -1 }
            if (n <= 0) return false
            buffer.append(chunk, n)
            return true
        }
        // The answer's head: 101, then the messages.
        var head = -1
        while (head < 0) {
            head = buffer.indexOfHeadEnd()
            if (head < 0 && !fill()) return "The Hermesh core closed the connection"
        }
        if (!String(buffer.bytes, buffer.start, head, Charsets.ISO_8859_1).startsWith("HTTP/1.1 101")) return "The Hermesh core refused the session"
        buffer.drop(head + 4)

        var reason = ""
        while (true) {
            while (buffer.size >= 5) {
                val b = buffer.bytes
                val o = buffer.start
                val n = (b[o].toInt() and 0xFF shl 24) or (b[o + 1].toInt() and 0xFF shl 16) or (b[o + 2].toInt() and 0xFF shl 8) or (b[o + 3].toInt() and 0xFF)
                if (n < 1 || buffer.size < 4 + n) break
                val kind = b[o + 4]
                val payload = b.copyOfRange(o + 5, o + 4 + n)
                buffer.drop(4 + n)
                when (kind) {
                    Kind.VIDEO -> if (payload.size > 9) {
                        val cb = synchronized(stateLock) { if (closed) null else onFrame }
                        cb?.invoke(payload[0].toInt() == 1, payload.copyOfRange(9, payload.size))
                    }
                    Kind.STATE -> runCatching { Screen.ScreenEvent.parseFrom(payload) }.getOrNull()?.let { ev ->
                        val cb = synchronized(stateLock) { if (closed) null else onEvent }
                        cb?.invoke(ev)
                    }
                    Kind.STATUS -> ScreenLink.parse(payload)?.let { link ->
                        if (link.phase == "failed") {
                            reason = link.error ?: ""
                        } else {
                            val cb = synchronized(stateLock) { if (closed) null else onLink }
                            cb?.invoke(link)
                        }
                    }
                }
            }
            if (!fill()) return reason
        }
    }

    /** Bytes read and not yet taken, from start. */
    private class Buffer {
        var bytes = ByteArray(512 * 1024)
        var start = 0
        var end = 0
        val size get() = end - start

        fun append(src: ByteArray, n: Int) {
            if (end + n > bytes.size) {
                val keep = size
                val grown = if (keep + n > bytes.size) ByteArray(maxOf(bytes.size * 2, keep + n)) else bytes
                System.arraycopy(bytes, start, grown, 0, keep)
                bytes = grown
                start = 0
                end = keep
            }
            System.arraycopy(src, 0, bytes, end, n)
            end += n
        }

        fun drop(n: Int) {
            start += n
            if (start == end) { start = 0; end = 0 }
        }

        /** Where the head's blank line starts, relative to start, or -1. */
        fun indexOfHeadEnd(): Int {
            for (i in start until end - 3) {
                if (bytes[i] == '\r'.code.toByte() && bytes[i + 1] == '\n'.code.toByte() && bytes[i + 2] == '\r'.code.toByte() && bytes[i + 3] == '\n'.code.toByte()) return i - start
            }
            return -1
        }
    }
}

/** The bearer token must only be written to the core running in this process. */
internal fun dialScreenSocket(name: String): LocalSocket {
    val socket = LocalSocket()
    var authenticated = false
    try {
        socket.connect(LocalSocketAddress(name, LocalSocketAddress.Namespace.ABSTRACT))
        val peer = socket.peerCredentials
        check(peer.pid == Process.myPid() && peer.uid == Process.myUid())
        authenticated = true
        return socket
    } finally {
        if (!authenticated) socket.close()
    }
}
