package io.hermesh.android

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Log
import io.hermesh.kit.APIError
import io.hermesh.kit.LocalAPI
import io.hermesh.kit.LocalFFITransport
import org.json.JSONObject
import java.io.File
import java.security.KeyStore
import java.security.SecureRandom
import java.util.concurrent.Executors
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/** The C functions of libhermeshcore.so, through native/hermesh_jni.c. Text is UTF-8 bytes both ways. */
internal object CoreJNI {
    init {
        System.loadLibrary("hermeshjni")
    }

    @JvmStatic external fun start(dataDir: ByteArray): ByteArray?
    @JvmStatic external fun setFileKey(key: ByteArray): Int
    @JvmStatic external fun resume()
    @JvmStatic external fun pause()
    @JvmStatic external fun networkChanged()
    @JvmStatic external fun pathChanged()
    @JvmStatic external fun setCellular(cellular: Boolean)
    @JvmStatic external fun unary(method: ByteArray, request: ByteArray, timeoutMs: Int): ByteArray
    @JvmStatic external fun streamOpen(method: ByteArray, request: ByteArray): Long
    @JvmStatic external fun streamNext(id: Long): ByteArray?
    @JvmStatic external fun streamClose(id: Long)
}

/** An error the core returned, as the JNI shim throws it (code and message as UTF-8). */
class CoreError(code: ByteArray, message: ByteArray) : Exception() {
    val code = String(code)
    override val message = String(message)
}

/**
 * The owner role (Go, libhermeshcore.so) running in this process. It serves LocalService to this app only (calls go
 * straight to it through JNI; Computer Control uses a Unix socket with a token minted per launch).
 */
object Core {
    private const val TAG = "hermesh.core"

    /**
     * Where the owner keeps its data: the app's own storage, left out of backups and of moving to a new phone
     * (docs/android-plan.md §6.3). HERMESH_DATA_DIR, for tests, names another.
     */
    fun dataDirectory(context: Context): File =
        System.getenv("HERMESH_DATA_DIR")?.takeIf { it.isNotEmpty() }?.let(::File) ?: File(context.noBackupFilesDir, "Hermesh")

    /** Starts the core (once per process) and returns a client for it. Call off the main thread: it loads 40 MB. */
    fun start(context: Context): LocalAPI {
        val dir = dataDirectory(context).apply { mkdirs() }
        // The key files (keys/device.key and the others) are sealed with a key only this device's keystore opens
        // (docs/android-plan.md §6.2): copied off the phone, they are of no use.
        val key = FileKey.get(context)
        try {
            check(CoreJNI.setFileKey(key) == 0) { "the core refused the file key" }
        } finally {
            key.fill(0)
        }
        val raw = CoreJNI.start(dir.path.toByteArray()) ?: throw APIError("unavailable", "The Hermesh core did not start")
        val started = JSONObject(String(raw))
        val screenSocket = started.optString("screenSocket", "")
        val token = started.optString("token", "")
        if (screenSocket.isEmpty() || token.isEmpty()) throw APIError("unavailable", started.optString("error").ifEmpty { "The Hermesh core did not start" })
        return LocalAPI(CoreFFITransport, screenSocket, token)
    }

    /**
     * Runs the calls below off the main thread (pausing waits for the core), one after another, in the order made: a
     * quick trip to the background and back must not resume before it paused.
     */
    private val lifecycle = Executors.newSingleThreadExecutor { r -> Thread(r, "hermesh-core-lifecycle") }

    /** Serves LocalService again and keeps the relay connection up (the app is in front); then `then`. */
    fun resume(then: (() -> Unit)? = null) {
        val queued = System.nanoTime()
        lifecycle.execute {
            val start = System.nanoTime()
            CoreJNI.resume()
            Log.i(TAG, "core.resume queue_ms=${(start - queued) / 1_000_000} resume_ms=${(System.nanoTime() - start) / 1_000_000}")
            then?.invoke()
        }
    }

    /**
     * Stops following the machines and keeps the relay connection to try again first (the app went to the background).
     * Android does it at once, where iOS waits 15 s: a process frozen right after it leaves loses its TCP connections,
     * and resuming then races the thaw (docs/android-plan.md §5.3).
     */
    fun pause() {
        lifecycle.execute {
            val start = System.nanoTime()
            CoreJNI.pause()
            Log.i(TAG, "core.pause pause_ms=${(System.nanoTime() - start) / 1_000_000}")
        }
    }

    /** Runs body after queued lifecycle transitions settle (on the lifecycle thread). */
    fun whenReady(body: () -> Unit) = lifecycle.execute(body)

    /** Connects again over the network now in use (Wi-Fi to cellular, say). */
    fun networkChanged() = lifecycle.execute { CoreJNI.networkChanged() }

    /** The network changed in some way that left its interfaces as they were: the core connects again if the addresses differ. */
    fun pathChanged() = lifecycle.execute { CoreJNI.pathChanged() }

    /** Whether only cellular is active (no Wi-Fi or wired), so direct dialing skips unreachable LAN addresses. */
    fun setCellularOnly(cellular: Boolean) = lifecycle.execute { CoreJNI.setCellular(cellular) }
}

/** LocalService in this process, through JNI: binary protobuf in and out, no sockets. */
private object CoreFFITransport : LocalFFITransport {
    private fun failed(e: CoreError) = APIError.received(e.code, e.message)

    override fun unary(method: String, request: ByteArray, timeoutSeconds: Int): ByteArray =
        try {
            CoreJNI.unary(method.toByteArray(), request, timeoutSeconds * 1000)
        } catch (e: CoreError) {
            throw failed(e)
        }

    override fun openStream(method: String, request: ByteArray): Long = CoreJNI.streamOpen(method.toByteArray(), request)

    override fun nextFrame(streamId: Long): ByteArray? =
        try {
            CoreJNI.streamNext(streamId)
        } catch (e: CoreError) {
            throw failed(e)
        }

    override fun closeStream(streamId: Long) = CoreJNI.streamClose(streamId)
}

/**
 * The 32-byte key the core seals its key files with: random, kept on disk wrapped by an AES-GCM key that never leaves
 * this device's keystore. No user authentication: the core needs it to start, even for a notification on a locked
 * phone after the first unlock.
 */
private object FileKey {
    private const val ALIAS = "hermesh.file-key"
    private const val FILE = "file-key.bin"

    fun get(context: Context): ByteArray {
        val file = File(context.noBackupFilesDir, FILE)
        val wrap = wrappingKey()
        if (file.exists()) {
            val blob = file.readBytes()
            val c = Cipher.getInstance("AES/GCM/NoPadding")
            c.init(Cipher.DECRYPT_MODE, wrap, GCMParameterSpec(128, blob, 0, 12))
            return c.doFinal(blob, 12, blob.size - 12)
        }
        val key = ByteArray(32).also { SecureRandom().nextBytes(it) }
        val c = Cipher.getInstance("AES/GCM/NoPadding")
        c.init(Cipher.ENCRYPT_MODE, wrap)
        val sealed = c.iv + c.doFinal(key)
        val tmp = File(file.path + ".tmp")
        tmp.writeBytes(sealed)
        check(tmp.renameTo(file))
        return key
    }

    private fun wrappingKey(): SecretKey {
        val ks = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (ks.getKey(ALIAS, null) as SecretKey?)?.let { return it }
        val gen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
        gen.init(
            KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build(),
        )
        return gen.generateKey()
    }
}
