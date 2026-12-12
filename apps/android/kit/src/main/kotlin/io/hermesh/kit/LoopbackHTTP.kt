package io.hermesh.kit

import kotlinx.coroutines.suspendCancellableCoroutine
import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.net.InetAddress
import java.net.Socket
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException

/**
 * Blocking HTTP/1.1 to a port on this device's loopback, on a thread of its own. A plain socket: Android's HTTP
 * clients refuse cleartext to 127.0.0.1, and the core's port takes the token it minted.
 */
object LoopbackHTTP {
    class Response(val status: Int, val headers: Map<String, String>, val body: ByteArray)

    suspend fun exchange(port: Int, token: String, method: String, path: String, body: ByteArray, contentType: String,
        headers: Map<String, String> = emptyMap(), timeout: Int = 10): Response = suspendCancellableCoroutine { k ->
        val socket = Socket()
        k.invokeOnCancellation { runCatching { socket.close() } }
        Thread({
            try {
                k.resume(roundTrip(socket, port, token, method, path, body, contentType, headers, timeout))
            } catch (e: Throwable) {
                if (k.isActive) k.resumeWithException(if (e is APIError) e else APIError("unavailable", e.message ?: "connection failed"))
            } finally {
                runCatching { socket.close() }
            }
        }, "hermesh-loopback").apply { isDaemon = true }.start()
    }

    private fun roundTrip(s: Socket, port: Int, token: String, method: String, path: String, body: ByteArray, contentType: String,
        headers: Map<String, String>, timeout: Int): Response {
        // The core listens on 127.0.0.1 (internal/mobile, internal/owner); Android's loopback address is ::1.
        s.connect(java.net.InetSocketAddress(InetAddress.getByAddress(byteArrayOf(127, 0, 0, 1)), port), 5000)
        s.tcpNoDelay = true
        s.soTimeout = timeout * 1000
        val auth = if (token.isNotEmpty()) "Authorization: Bearer $token\r\n" else ""
        val more = headers.toSortedMap().entries.joinToString("") { "${it.key}: ${it.value}\r\n" }
        val head = "$method $path HTTP/1.1\r\nHost: hermesh\r\n$auth${more}Content-Type: $contentType\r\nConnect-Protocol-Version: 1\r\n" +
            "Content-Length: ${body.size}\r\nConnection: close\r\n\r\n"
        s.getOutputStream().apply { write(head.toByteArray()); write(body); flush() }
        val input = s.getInputStream().buffered()
        val status = readLine(input).split(" ").getOrNull(1)?.toIntOrNull() ?: 0
        val answered = mutableMapOf<String, String>()
        while (true) {
            val l = readLine(input)
            if (l.isEmpty()) break
            val i = l.indexOf(':')
            if (i > 0) answered[l.substring(0, i).lowercase()] = l.substring(i + 1).trim()
        }
        val out = ByteArrayOutputStream()
        when {
            answered["transfer-encoding"].equals("chunked", ignoreCase = true) -> while (true) {
                val size = readLine(input).substringBefore(';').trim().toIntOrNull(16) ?: 0
                if (size == 0) break
                out.write(input.readNBytes(size))
                readLine(input)
            }
            answered["content-length"] != null -> out.write(input.readNBytes(answered["content-length"]!!.toInt()))
            else -> input.copyTo(out)
        }
        return Response(status, answered, out.toByteArray())
    }

    private fun readLine(input: InputStream): String {
        val b = ByteArrayOutputStream()
        while (true) {
            val c = input.read()
            if (c < 0) {
                if (b.size() == 0) throw APIError("unavailable", "connection closed")
                break
            }
            if (c == '\n'.code) break
            if (c != '\r'.code) b.write(c)
        }
        return b.toString(Charsets.UTF_8)
    }
}
