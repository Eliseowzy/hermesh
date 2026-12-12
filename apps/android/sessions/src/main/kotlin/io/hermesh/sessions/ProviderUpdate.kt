package io.hermesh.sessions

/**
 * Whether target is an approved semver upgrade over current on the same major release line (matches
 * `newerProviderVersion` in internal/machine/provider_maintenance.go). A port of HermeshSessions/ProviderUpdate.swift.
 */
fun hasProviderUpdate(current: String?, target: String?): Boolean {
    if (current == null || target == null) return false
    val a = parseStableSemver(current) ?: return false
    val b = parseStableSemver(target) ?: return false
    if (a[0] != b[0]) return false
    val minor = compareDecimal(b[1], a[1])
    if (minor != 0) return minor > 0
    return compareDecimal(b[2], a[2]) > 0
}

private fun parseStableSemver(version: String): List<String>? {
    if (version.isEmpty()) return null
    val plus = version.indexOf('+')
    val core = if (plus >= 0) {
        val build = version.substring(plus + 1)
        if (build.isEmpty()) return null
        if (build.split(".").any { seg -> seg.isEmpty() || !seg.all { it in '0'..'9' || it in 'A'..'Z' || it in 'a'..'z' || it == '-' } }) return null
        version.substring(0, plus)
    } else {
        version
    }
    val parts = core.split(".")
    if (parts.size !in 1..3 || !parts.all(::isCanonicalDecimal)) return null
    return listOf(parts[0], parts.getOrElse(1) { "0" }, parts.getOrElse(2) { "0" })
}

private fun isCanonicalDecimal(s: String): Boolean {
    if (s.isEmpty() || (s.length > 1 && s[0] == '0')) return false
    return s.all { it in '0'..'9' }
}

private fun compareDecimal(lhs: String, rhs: String): Int = if (lhs.length != rhs.length) lhs.length.compareTo(rhs.length) else lhs.compareTo(rhs).coerceIn(-1, 1)
