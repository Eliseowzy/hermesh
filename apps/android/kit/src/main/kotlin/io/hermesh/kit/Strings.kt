package io.hermesh.kit

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.jsonPrimitive
import java.util.Locale

/**
 * The app's text, keyed by its English as on iOS (`String(localized:)`), in the languages iOS has. The tables are made
 * at build time from the iOS string catalogs (kit/build.gradle.kts), so a string is written once for both apps.
 */
object Strings {
    /** The languages there is text for, besides English. */
    val languages = listOf("de", "ja", "ko", "zh-Hans")

    /** The iOS bundles a string is looked up in: each words some of the same English its own way. */
    const val APP = "app"
    const val NOTIFICATIONS = "notifications"
    const val KIT = "HermeshKit"
    const val SESSIONS = "HermeshSessions"
    const val HER = "HermeshHer"

    @Volatile
    var language: String = "en"
        private set

    /** bundle/language → its table, loaded when first asked for. */
    private val tables = java.util.concurrent.ConcurrentHashMap<String, Map<String, Any>>()

    /** Picks the first of the user's languages (BCP 47 tags, in order) that there is text for; English otherwise. */
    fun use(preferred: List<String>) {
        language = choose(preferred)
    }

    fun choose(preferred: List<String>): String {
        for (tag in preferred) {
            val l = Locale.forLanguageTag(tag)
            when (l.language) {
                "en" -> return "en"
                "de", "ja", "ko" -> return l.language
                // Only Simplified Chinese is translated; Traditional Chinese goes on to the next language, as on iOS.
                "zh" -> if (l.script == "Hans" || (l.script.isEmpty() && l.country !in setOf("TW", "HK", "MO"))) return "zh-Hans"
            }
        }
        return "en"
    }

    /** The locale of the language in use, for the system's formatters. */
    val locale: Locale get() = Locale.forLanguageTag(if (language == "zh-Hans") "zh-CN" else language)

    private fun table(bundle: String, lang: String): Map<String, Any> = tables.getOrPut("$bundle/$lang") {
        val text = Strings::class.java.getResourceAsStream("/io/hermesh/strings/$bundle/$lang.json")?.use { it.readBytes().decodeToString() }
            ?: return@getOrPut emptyMap()
        Json.parseToJsonElement(text).let { it as JsonObject }.mapValues { (_, v) ->
            if (v is JsonPrimitive) v.content else (v as JsonObject).mapValues { it.value.jsonPrimitive.content }
        }
    }

    /** The text for key (its English, in Swift's format, e.g. "Changed %lld files") in bundle, with args put in. */
    fun get(key: String, args: Array<out Any?>, bundle: String = APP): String {
        val entry = table(bundle, language)[key] ?: table(bundle, "en")[key] ?: key
        val text = when (entry) {
            is String -> entry
            is Map<*, *> -> {
                val n = args.firstOrNull { it is Number } as Number?
                (if (n != null && n.toLong() == 1L) entry["one"] else null) as String? ?: entry["other"] as String? ?: key
            }
            else -> key
        }
        return if (args.isEmpty()) text else format(text, args)
    }

    private val spec = Regex("%(\\d+\\$)?([-+ 0#]*)(\\d*)(\\.\\d+)?(ll|l|hh|h|q|z|t|j)?([@dDiuUxXoOfFeEgGcCsSaAp%])")

    /** Formats Swift's format string (%@, %lld, %1$@ …) with Java's formatter. */
    fun format(swift: String, args: Array<out Any?>): String {
        val java = spec.replace(swift) { m ->
            val (pos, flags, width, precision, _, conv) = m.destructured
            val c = when (conv) {
                "@", "S" -> "s"
                "u", "U", "D", "i" -> "d"
                "O" -> "o"
                "C" -> "c"
                "F" -> "f"
                else -> conv
            }
            "%$pos$flags$width$precision$c"
        }
        val normalized = args.map { if (it is Int || it is Long || it is Short || it is Byte) (it as Number).toLong() else it }.toTypedArray()
        return try {
            String.format(locale, java, *normalized)
        } catch (_: java.util.IllegalFormatException) {
            swift
        }
    }
}

/** The text for key, its English as the iOS app writes it (`String(localized: "…")`), in the user's language. */
@Suppress("ktlint:standard:function-naming", "FunctionNaming") // as iOS names it
fun L(key: String, vararg args: Any?): String = Strings.get(key, args)

/** The same, worded as the HermeshKit module words it (`bundle: .module` there). */
internal fun kitL(key: String, vararg args: Any?): String = Strings.get(key, args, Strings.KIT)

/** Sentences one after another: with a space between them, but for Chinese and Japanese. */
fun joinSentences(parts: List<String>): String = parts.joinToString(if (Strings.language == "zh-Hans" || Strings.language == "ja") "" else " ")
