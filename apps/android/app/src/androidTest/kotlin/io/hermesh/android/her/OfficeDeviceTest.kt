package io.hermesh.android.her

import android.content.ContextWrapper
import android.util.Base64
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import io.hermesh.her.JSON
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File
import java.nio.file.Files

@RunWith(AndroidJUnit4::class)
class OfficeDeviceTest {
    private fun fixture(name: String): JSON {
        val context = InstrumentationRegistry.getInstrumentation().context
        val bytes = context.assets.open(name).use { it.readBytes() }
        return JSON.Str(Base64.encodeToString(bytes, Base64.NO_WRAP))
    }

    private suspend fun state(source: JSON, docx: Boolean) =
        OfficeDevice.preview(source, JSON.obj("format" to "open_document", "docx" to docx))["state"]

    @Test fun offlineWorkbookRoundTrip() = runBlocking {
        val edits = JSON.arr(
            JSON.obj("op" to "input", "sheet" to "Model", "cell" to "B3", "input" to "offline"),
            JSON.obj("op" to "structure", "change" to JSON.obj("sheet" to "Model", "kind" to "insert_rows", "at" to 2, "count" to 1)),
        )
        val copy = OfficeDevice.preview(fixture("structure_model.xlsx"), JSON.obj("format" to "export_xlsx", "edits" to edits))
        val tile = OfficeDevice.preview(copy["xlsx"], JSON.obj("format" to "xlsx", "sheet" to "Model", "range" to "A1:B5", "edits" to JSON.arr()))
        assertEquals("offline", tile["cells"].array.orEmpty().single { it["cell"].string == "B4" }["text"].string)
    }

    @Test fun staleWindowCannotOverwriteReopenedTextDraft() = runBlocking {
        val target = InstrumentationRegistry.getInstrumentation().targetContext
        val dir = Files.createTempDirectory(target.cacheDir.toPath(), "text-draft").toFile()
        val context = object : ContextWrapper(target) {
            override fun getNoBackupFilesDir(): File = dir
        }
        fun window() = WorkbookDraft(context, "host", "session", "report.docx", textDraft = true)
        val source = fixture("report.docx")
        val opened = JSON.obj("source" to source, "state" to state(source, true), "epoch" to "test")
        try {
            window().replace(opened, true, "百分之十", "First draft")
            val first = requireNotNull(window().restore())
            window().replace(first, true, "First draft", "Second draft")
            val second = requireNotNull(window().restore())
            assertTrue(first["update"] != second["update"])
            val stale = officeResult { window().replace(first, true, "First draft", "Stale") }
            assertEquals("Workbook draft changed", stale.exceptionOrNull()?.message)
            assertEquals(second, window().restore())
        } finally {
            dir.deleteRecursively()
        }
    }

    @Test fun localPagesAndTextReplacement() = runBlocking {
        for ((file, format) in listOf("report.docx" to "docx", "editor.pptx" to "pptx")) {
            val docx = format == "docx"
            val source = fixture(file)
            val initial = state(source, docx)
            val page = OfficeDevice.preview(source, JSON.obj("format" to format, "state" to initial, "page" to 1))
            assertTrue(page["png"].string.orEmpty().startsWith("iVBOR"))
            val find = if (docx) "百分之十" else "Quarterly review"
            val edited = OfficeDevice.preview(
                source,
                JSON.obj("format" to "replace", "docx" to docx, "state" to initial, "client" to 8376, "find" to find, "text" to "Recovered draft"),
            )
            assertTrue(edited["update"].string.orEmpty().isNotEmpty())
            val copy = OfficeDevice.preview(source, JSON.obj("format" to "export_document", "docx" to docx, "state" to edited["state"]))
            val restored = state(copy["document"], docx)
            val reopened = OfficeDevice.preview(
                copy["document"],
                JSON.obj("format" to "replace", "docx" to docx, "state" to restored, "client" to 4791, "find" to "Recovered draft", "text" to "Reopened"),
            )
            assertTrue(reopened["update"].string.orEmpty().isNotEmpty())
        }
    }
}
