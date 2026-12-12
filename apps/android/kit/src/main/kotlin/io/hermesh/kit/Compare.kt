package io.hermesh.kit

import java.text.Normalizer
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap

/**
 * Foundation's `localizedStandardCompare`: the order Finder lists names in, case-insensitive and with numbers in
 * names compared by value ("file 2" before "file 10"). Negative, zero or positive.
 *
 * Foundation compares with ICU's collator (`.caseInsensitive, .numeric, .widthInsensitive, .forcedOrdering`), and so
 * does this: Android's own ICU on a phone, ICU4J where the JVM tests run; the two have the same API.
 */
fun localizedStandardCompare(a: String, b: String): Int {
    val (loose, strict) = collators(Formats.locale)
    loose.compare(a, b).let { if (it != 0) return it }
    // Forced ordering: names that compare the same are still put in one order, the same each time.
    strict.compare(a, b).let { if (it != 0) return it }
    if (a.length != b.length) return a.length - b.length
    return a.compareTo(b)
}

private val icu = listOf("android.icu", "com.ibm.icu").first { runCatching { Class.forName("$it.text.Collator") }.isSuccess }
private val made = ConcurrentHashMap<Locale, Pair<Comparator<Any?>, Comparator<Any?>>>()

/** A frozen (so shareable) collator comparing numbers by value, at secondary strength, and one at tertiary. */
@Suppress("UNCHECKED_CAST")
private fun collators(locale: Locale) = made.getOrPut(locale) {
    val type = Class.forName("$icu.text.Collator")
    fun make(strength: Int): Comparator<Any?> {
        val c = type.getMethod("getInstance", Locale::class.java).invoke(null, locale)
        type.getMethod("setStrength", Int::class.java).invoke(c, strength)
        Class.forName("$icu.text.RuleBasedCollator").getMethod("setNumericCollation", Boolean::class.java).invoke(c, true)
        return type.getMethod("freeze").invoke(c) as Comparator<Any?>
    }
    make(type.getField("SECONDARY").getInt(null)) to make(type.getField("TERTIARY").getInt(null))
}

val localizedStandardOrder = Comparator<String> { a, b -> localizedStandardCompare(a, b) }

/** Case- and diacritic-insensitive form of s, for searching (Foundation's `.caseInsensitive, .diacriticInsensitive`). */
fun folded(s: String): String =
    Normalizer.normalize(s, Normalizer.Form.NFD).replace(Regex("\\p{Mn}+"), "").lowercase()

/** Swift's `split(whereSeparator: \.isWhitespace).joined(separator: " ")`. */
fun collapseWhitespace(s: String): String = s.split(Regex("\\s+")).filter { it.isNotEmpty() }.joinToString(" ")

/** Whether c is in Swift's CharacterSet.whitespaces: a space separator or a tab, not a line break. */
fun isSpace(c: Char) = c == '\t' || Character.getType(c) == Character.SPACE_SEPARATOR.toInt()

/** s without spaces and tabs at either end (Swift's trimmingCharacters(in: .whitespaces)); line breaks stay. */
fun trimSpaces(s: CharSequence): String = s.trim { isSpace(it) }.toString()
