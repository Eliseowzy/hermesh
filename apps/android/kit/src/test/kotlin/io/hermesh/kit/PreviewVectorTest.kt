package io.hermesh.kit

import com.google.protobuf.ByteString
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import java.io.File
import java.util.Base64
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertTrue

/** Repository root, from the test's working directory (apps/android/kit). */
internal val repoRoot: File = generateSequence(File("").absoluteFile) { it.parentFile }.first { File(it, "go.mod").exists() }

/**
 * The preview vectors every signer passes, written by the Go signer's tests (internal/preview/vectors_test.go):
 * whether a batch is refused, each card's verification code, and the values from the signed bytes each card shows.
 */
class PreviewVectorTest {
    @Test
    fun thePreviewVectors() {
        Strings.use(listOf("en"))
        val vs = Json.parseToJsonElement(File(repoRoot, "internal/preview/testdata/vectors.json").readText()) as JsonArray
        assertTrue(vs.size > 10)
        SigningPreview.device = DeviceKind.Mac
        for (v in vs.map { it.jsonObject }) {
            val name = v["name"]!!.jsonPrimitive.content
            val reqs = v["requests"]!!.jsonArray.map { it.jsonObject }.map { r ->
                val type = r["type"]!!.jsonPrimitive.content
                val body = Base64.getDecoder().decode(r["body"]!!.jsonPrimitive.content)
                val message = r["message"]?.let { Base64.getDecoder().decode(it.jsonPrimitive.content) } ?: SigningPreview.signingInput(type, body)
                SigningRequest.newBuilder().setType(type).setBody(ByteString.copyFrom(body)).setMessage(ByteString.copyFrom(message))
                    .setConfirmed(r["confirmed"]?.jsonPrimitive?.boolean ?: false).build()
            }
            val h = v["hints"]!!.jsonObject
            val hints = SigningPreview.Hints(
                machineNames = (h["machineNames"] as JsonObject?)?.mapValues { it.value.jsonPrimitive.content } ?: emptyMap(),
                devices = (h["devices"] as JsonObject?)?.mapValues { it.value.jsonPrimitive.content },
            )
            if (v["refused"]?.jsonPrimitive?.boolean == true) {
                assertFailsWith<SigningPreview.RefusalList>(name) { SigningPreview.cards(reqs, hints) }
                continue
            }
            val cards = SigningPreview.cards(reqs, hints)
            val want = v["cards"]?.jsonArray?.map { it.jsonObject } ?: emptyList()
            assertEquals(want.size, cards.size, name)
            for ((c, w) in cards.zip(want)) {
                assertEquals(w["code"]?.jsonPrimitive?.content, c.code, "$name: code")
                val text = (listOf(c.title, c.who, c.why, c.warning ?: "") + c.lines + c.rows.map { it.value } + c.ids).joinToString("\n")
                for (s in w["shows"]!!.jsonArray.map { it.jsonPrimitive.content }) assertTrue(s in text, "$name doesn't show “$s”:\n$text")
            }
        }
    }
}
