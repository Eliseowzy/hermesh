package io.hermesh.android

import android.icu.text.Collator
import io.hermesh.kit.Formats

/** "v1.2.3" or "1.2.3-dev" as [1, 2, 3]; null for a build with no version. */
fun versionParts(v: String): List<Int>? {
    val core = v.trim('v').split("-").firstOrNull() ?: ""
    val parts = core.split(".").mapNotNull { it.toIntOrNull() }
    return if (parts.size >= 2) parts else null
}

/** True when `candidate` is a newer release than `current`. */
fun isNewerVersion(candidate: String, current: String): Boolean {
    val a = versionParts(candidate) ?: return false
    val b = versionParts(current) ?: return false
    if (a != b) {
        for (i in 0 until minOf(a.size, b.size)) if (a[i] != b[i]) return b[i] < a[i]
        return b.size < a.size
    }
    return !candidate.contains("-") && current.contains("-")
}

/** A machine's "darwin/arm64" as "macOS · arm64". */
fun platformText(platform: String): String {
    val parts = platform.split("/")
    val first = parts.firstOrNull() ?: ""
    val os = mapOf("darwin" to "macOS", "linux" to "Linux", "windows" to "Windows")[first] ?: first
    return (listOf(os) + parts.drop(1)).filter { it.isNotEmpty() }.joinToString(" · ")
}

/** Foundation's localizedCaseInsensitiveCompare: the current language's order, case set aside. */
fun localizedCaseInsensitiveCompare(a: String, b: String): Int =
    Collator.getInstance(Formats.locale).apply { strength = Collator.SECONDARY }.compare(a, b)
