package io.hermesh.android.her

import android.content.Context
import android.util.AtomicFile
import android.util.Base64
import io.hermesh.her.JSON
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import java.io.ByteArrayOutputStream
import java.io.File
import java.security.MessageDigest
import java.util.UUID

// RPC, codec and storage failures become recoverable UI errors. Propagate
// cancellation and fatal JVM errors without converting them into a fallback.
internal inline fun <T> officeResult(block: () -> T): Result<T> = runCatching(block).onFailure {
    if (it !is Exception || it is CancellationException) throw it
}

internal object OfficeDevice {
    init { System.loadLibrary("hermeshjni") }
    private external fun render(source: ByteArray, request: ByteArray): ByteArray?
    private val gate = Mutex()

    suspend fun preview(source: JSON, request: JSON): JSON = withContext(Dispatchers.Default) {
        gate.withLock {
            val data = Base64.decode(requireNotNull(source.string), Base64.DEFAULT)
            val result = JSON.parse(requireNotNull(render(data, request.data())))
            check(result["error"].isNull) { result["error"].string.orEmpty() }
            result
        }
    }
}

internal class WorkbookDraft(context: Context, machine: String, session: String, path: String, private val textDraft: Boolean = false) {
    private val location = JSON.obj("session_id" to session, "path" to path)
    private val key = if (textDraft) JSON.arr("text", machine, session, path) else JSON.arr(machine, session, path)
    private val digest = MessageDigest.getInstance("SHA-256").digest(key.data())
    private val file = AtomicFile(File(context.noBackupFilesDir, "office-" + digest.joinToString("") { "%02x".format(it) }))

    companion object {
        private val lock = Mutex()
    }

    private fun read(): JSON? {
        if (!file.baseFile.exists()) return null
        val value = JSON.parse(file.readFully())
        require(value["source"].string != null)
        if (textDraft) {
            require(listOf("state", "update", "base", "state_vector", "epoch").all { value[it].string != null })
        } else {
            require(value["branch"]["edits"].array != null && value["branch"]["batch_id"].string != null)
        }
        return value
    }

    suspend fun restore(): JSON? = withContext(Dispatchers.IO) { lock.withLock { read() } }

    private suspend fun write(previous: JSON?, next: JSON?) = withContext(Dispatchers.IO) {
        lock.withLock {
            check(read() == previous) { "Workbook draft changed" }
            if (next == null) {
                file.delete()
            } else {
                val stream = file.startWrite()
                var committed = false
                try {
                    stream.write(next.data())
                    file.finishWrite(stream)
                    committed = true
                } finally {
                    if (!committed) file.failWrite(stream)
                }
            }
        }
    }

    suspend fun replace(opened: JSON, docx: Boolean, find: String, text: String) {
        val client = java.security.SecureRandom().nextLong().ushr(15) + 2
        val result = OfficeDevice.preview(
            opened["source"],
            JSON.obj(
                "format" to "replace", "docx" to docx, "client" to client,
                "state" to opened["state"], "base" to opened["base"], "find" to find, "text" to text,
            ),
        )
        val next = JSON.Obj(requireNotNull(opened.obj) + requireNotNull(result.obj))
        write(opened.takeUnless { it["update"].isNull }, next)
    }

    suspend fun syncText(chat: HerChat, copy: JSON) {
        val opened = chat.call("office/open", location)
        check(opened["epoch"] == copy["epoch"] && opened["engine"] == copy["engine"]) { "Document baseline changed" }
        val target = JSON.Obj(requireNotNull(location.obj) + ("epoch" to copy["epoch"]))
        chat.call("office/sync", JSON.obj("target" to target, "state_vector" to copy["state_vector"], "update" to copy["update"]))
        write(copy, null)
    }

    suspend fun export(copy: JSON): ByteArray = withContext(Dispatchers.Default) {
        val result = OfficeDevice.preview(copy["source"], JSON.obj("format" to "export_xlsx", "edits" to copy["branch"]["edits"]))
        Base64.decode(requireNotNull(result["xlsx"].string), Base64.DEFAULT)
    }

    suspend fun tile(copy: JSON, sheet: String, range: String): JSON = OfficeDevice.preview(
        copy["source"], JSON.obj("format" to "xlsx", "sheet" to sheet, "range" to range, "edits" to copy["branch"]["edits"]),
    )

    suspend fun download(chat: HerChat, state: JSON, version: JSON, sheet: String, range: String) {
        val buffer = ByteArrayOutputStream()
        var total = 0
        do {
            val part = chat.call("xlsx/reset", JSON.obj("version" to version, "offset" to buffer.size()))
            val size = requireNotNull(part["size"].int)
            require(size in 1..16777216 && (total == 0 || total == size))
            total = size
            val data = Base64.decode(requireNotNull(part["data_base64"].string), Base64.DEFAULT)
            require(data.isNotEmpty() && buffer.size() + data.size <= total)
            buffer.write(data)
        } while (buffer.size() < total)
        val branch = JSON.obj(
            "offline_base" to state["offline_base"], "base_revision" to version["base_revision"],
            "batch_id" to UUID.randomUUID().toString(), "edits" to JSON.arr(),
        )
        val copy = JSON.obj("state" to state, "source" to Base64.encodeToString(buffer.toByteArray(), Base64.NO_WRAP), "branch" to branch)
        tile(copy, sheet, range)
        write(null, copy)
    }

    suspend fun append(copy: JSON, edit: JSON, sheet: String, range: String) {
        check(copy["sealed"].bool != true)
        val edits = JSON.Arr(requireNotNull(copy["branch"]["edits"].array) + edit)
        val branch = JSON.Obj(requireNotNull(copy["branch"].obj) + ("edits" to edits))
        val next = JSON.Obj(requireNotNull(copy.obj) + ("branch" to branch))
        tile(next, sheet, range)
        write(copy, next)
    }

    suspend fun sync(chat: HerChat, copy: JSON) {
        val opened = chat.call("xlsx/open", location)
        var previous = copy
        if (!copy["branch"]["edits"].array.isNullOrEmpty()) {
            check(opened["can_edit"].bool == true && opened["offline_base"] == copy["branch"]["offline_base"]) { "Workbook baseline changed" }
            previous = JSON.Obj(requireNotNull(copy.obj) + ("sealed" to JSON.Bool(true)))
            write(copy, previous)
            val version = JSON.Obj(requireNotNull(location.obj) + mapOf("epoch" to opened["epoch"], "base_revision" to opened["info"]["revision"]))
            chat.call("xlsx/merge", JSON.obj("version" to version, "branch" to copy["branch"]))
        }
        write(previous, null)
    }
}
