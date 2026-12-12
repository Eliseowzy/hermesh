package io.hermesh.kit

import kotlin.math.sign
import kotlin.test.Test
import kotlin.test.assertEquals

class CompareTest {
    /**
     * standard_compare.tsv: pairs of names, and how Foundation's localizedStandardCompare orders them in English and
     * in Chinese, as macOS answers.
     */
    @Test fun namesSortAsFinderSortsThem() {
        val pairs = javaClass.getResource("/standard_compare.tsv")!!.readText().lines().filter { it.isNotEmpty() }.map { it.split('\t') }
        try {
            for ((column, lang) in listOf(2 to "en", 3 to "zh-Hans")) {
                Strings.use(listOf(lang))
                val wrong = pairs.mapNotNull { p ->
                    val (a, b) = p
                    val got = localizedStandardCompare(a, b).sign
                    val back = localizedStandardCompare(b, a).sign
                    if (got == p[column].toInt() && back == -got) null else "'$a' '$b': want ${p[column]}, got $got (back $back)"
                }
                // Apple's ICU orders a pinyin vowel with its tone mark against the plain one otherwise than ICU's own
                // Chinese tailoring, which Android ships.
                val known = if (lang == "zh-Hans") listOf("'e' 'é': want -1, got 1 (back -1)") else emptyList()
                assertEquals(known, wrong, lang)
            }
        } finally {
            Strings.use(listOf("en"))
        }
    }
}
