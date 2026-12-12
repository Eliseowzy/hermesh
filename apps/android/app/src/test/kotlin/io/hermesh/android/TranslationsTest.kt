package io.hermesh.android

import io.hermesh.kit.Strings
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import java.io.File
import kotlin.test.Test
import kotlin.test.assertEquals

/**
 * Every text the app looks up by its English (`L("…")`) has words in each language the app has. A key worded unlike
 * iOS's (`%@` where iOS has `%lld`, another bundle's key) finds none and shows in English, so it fails here.
 */
class TranslationsTest {
    /** Names and separators, the same in every language. */
    private val same = setOf("Her", "MCP", "Mac", "%@ · %@", "· %@")

    /** Each module's sources, and the iOS bundle its `L` looks in. */
    private val modules = mapOf("app" to Strings.APP, "kit" to Strings.APP, "sessions" to Strings.SESSIONS, "her" to Strings.HER)

    /** `L("…"` and `L(if (…) "…" else "…"`. */
    private val call = Regex("""(?<![\w.])L\(\s*(?:if \([^)]*\)\s*"((?:[^"\\]|\\.)*)"\s*else\s*)?"((?:[^"\\]|\\.)*)"""")

    private fun keys(bundle: String, lang: String): Set<String> =
        javaClass.getResourceAsStream("/io/hermesh/strings/$bundle/$lang.json")!!.use { Json.parseToJsonElement(it.readBytes().decodeToString()).jsonObject.keys }

    private fun unescape(s: String) = Regex("""\\(u[0-9a-fA-F]{4}|.)""").replace(s) { m ->
        val e = m.groupValues[1]
        when {
            e.length == 5 -> e.drop(1).toInt(16).toChar().toString()
            e == "n" -> "\n"
            e == "t" -> "\t"
            else -> e
        }
    }

    @Test
    fun everyLookedUpTextHasEachLanguage() {
        val missing = sortedSetOf<String>()
        var looked = 0
        for ((module, bundle) in modules) {
            val tables = Strings.languages.associateWith { keys(bundle, it) }
            File("../$module/src/main/kotlin").walk().filter { it.extension == "kt" }.forEach { f ->
                for (m in call.findAll(f.readText())) {
                    for (key in m.groupValues.drop(1).filter { it.isNotEmpty() }.map(::unescape)) {
                        looked++
                        if (key in same) continue
                        val without = Strings.languages.filter { key !in tables.getValue(it) }
                        if (without.isNotEmpty()) missing += "${f.name}: \"$key\" (no ${without.joinToString()})"
                    }
                }
            }
        }
        assert(looked > 2000) { "found only $looked lookups: the sources moved?" }
        assertEquals("", missing.joinToString("\n"))
    }
}
