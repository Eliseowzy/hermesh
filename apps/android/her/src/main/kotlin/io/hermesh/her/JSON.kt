package io.hermesh.her

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlin.math.abs

/**
 * her's JSON as it comes (her/crates/her-protocol/schema.json). Her's protocol is read by its fields: what a newer her
 * adds passes by, and what this side does not know is left alone.
 */
sealed class JSON {
    data object Null : JSON()
    data class Bool(val value: Boolean) : JSON()
    data class Num(val value: Double) : JSON()
    data class Str(val value: String) : JSON()
    data class Arr(val value: List<JSON>) : JSON()
    data class Obj(val value: Map<String, JSON>) : JSON()

    /** A field of an object; null for anything else, or a field it lacks. */
    operator fun get(key: String): JSON = (this as? Obj)?.value?.get(key) ?: Null

    /** An item of an array; null past its end, or for anything else. */
    operator fun get(index: Int): JSON = (this as? Arr)?.value?.getOrNull(index) ?: Null

    val string: String? get() = (this as? Str)?.value
    val number: Double? get() = (this as? Num)?.value
    val int: Int? get() = number?.toInt()
    val long: Long? get() = number?.toLong()
    val bool: Boolean? get() = (this as? Bool)?.value
    val array: List<JSON>? get() = (this as? Arr)?.value
    val obj: Map<String, JSON>? get() = (this as? Obj)?.value
    val isNull: Boolean get() = this == Null

    /** A string with something besides spaces in it, else null. */
    val text: String? get() = string?.takeIf { it.isNotBlank() }

    /** Its bytes. */
    fun data(): ByteArray = buildString { write(this, null, 0) }.toByteArray()

    /** Its text, compact. */
    fun encoded(): String = buildString { write(this, null, 0) }

    /** Formatted JSON for non-empty object/array tool arguments (Foundation's pretty, sorted keys), else "". */
    val prettyObjectString: String
        get() = when {
            this is Obj && value.isNotEmpty() || this is Arr && value.isNotEmpty() -> buildString { write(this, "  ", 0) }
            else -> ""
        }

    private fun write(out: StringBuilder, indent: String?, depth: Int) {
        fun newline(d: Int) {
            if (indent != null) {
                out.append('\n')
                repeat(d) { out.append(indent) }
            }
        }
        when (this) {
            Null -> out.append("null")
            is Bool -> out.append(value)
            is Num -> out.append(numberText(value))
            is Str -> quote(out, value)
            is Arr -> {
                if (value.isEmpty()) { out.append("[]"); return }
                out.append('[')
                value.forEachIndexed { i, v ->
                    if (i > 0) out.append(',')
                    newline(depth + 1)
                    v.write(out, indent, depth + 1)
                }
                newline(depth)
                out.append(']')
            }
            is Obj -> {
                if (value.isEmpty()) { out.append("{}"); return }
                out.append('{')
                val keys = if (indent != null) value.keys.sorted() else value.keys.toList()
                keys.forEachIndexed { i, k ->
                    if (i > 0) out.append(',')
                    newline(depth + 1)
                    quote(out, k)
                    out.append(if (indent != null) " : " else ":")
                    value.getValue(k).write(out, indent, depth + 1)
                }
                newline(depth)
                out.append('}')
            }
        }
    }

    override fun toString(): String = encoded()

    companion object {
        /** JSON from its bytes; empty bytes are null. Throws on bytes that aren't JSON. */
        fun parse(data: ByteArray): JSON = if (data.isEmpty()) Null else parse(data.decodeToString())

        fun parse(text: String): JSON = if (text.isEmpty()) Null else of(Json.parseToJsonElement(text))

        /** JSON from its bytes, or null for bytes that aren't JSON (Swift's `try?`). */
        fun parseOrNull(data: ByteArray): JSON? = runCatching { parse(data) }.getOrNull()

        fun of(e: JsonElement): JSON = when (e) {
            JsonNull -> Null
            is JsonPrimitive -> when {
                e.isString -> Str(e.content)
                e.booleanOrNull != null -> Bool(e.booleanOrNull!!)
                else -> e.content.toDoubleOrNull()?.let(::Num) ?: Null
            }
            is JsonArray -> Arr(e.map(::of))
            is JsonObject -> Obj(e.mapValues { of(it.value) })
        }

        /**
         * JSON from Kotlin values, as Swift's literals make it: null, Boolean, Number, String, JSON, lists and maps of
         * them.
         */
        fun of(v: Any?): JSON = when (v) {
            null -> Null
            is JSON -> v
            is Boolean -> Bool(v)
            is Number -> Num(v.toDouble())
            is String -> Str(v)
            is List<*> -> Arr(v.map(::of))
            is Map<*, *> -> Obj(v.entries.associate { (k, x) -> k as String to of(x) })
            else -> error("not JSON: $v")
        }

        /** An object, as Swift's dictionary literal. */
        fun obj(vararg pairs: Pair<String, Any?>): JSON = Obj(pairs.associate { (k, v) -> k to of(v) })

        /** An array, as Swift's array literal. */
        fun arr(vararg items: Any?): JSON = Arr(items.map(::of))

        private fun numberText(n: Double): String = when {
            n.isNaN() || n.isInfinite() -> "null"
            Math.rint(n) == n && abs(n) < 1e15 -> n.toLong().toString()
            else -> n.toString()
        }

        private fun quote(out: StringBuilder, s: String) {
            out.append('"')
            for (c in s) {
                when (c) {
                    '"' -> out.append("\\\"")
                    '\\' -> out.append("\\\\")
                    '\n' -> out.append("\\n")
                    '\r' -> out.append("\\r")
                    '\t' -> out.append("\\t")
                    '\b' -> out.append("\\b")
                    '\u000C' -> out.append("\\f")
                    else -> if (c < ' ') out.append("\\u%04x".format(c.code)) else out.append(c)
                }
            }
            out.append('"')
        }
    }
}
