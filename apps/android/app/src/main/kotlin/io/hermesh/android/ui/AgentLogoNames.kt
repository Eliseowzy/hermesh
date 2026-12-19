package io.hermesh.android.ui

/** Which logo a coding agent or personal agent wears, and the name a grant is shown by (iOS AgentLogo's statics). */
object AgentLogo {
    private val known = setOf("claude", "codex", "gemini", "antigravity", "cursor", "copilot", "opencode", "qwen", "goose", "omp", "auggie", "kimi", "kiro",
        "qoder", "deepseek", "codebuddy", "minimax", "grok", "grokbot", "muse", "openclaw")
    private val byName = mapOf("Claude" to "claude", "Claude Code" to "claude", "ChatGPT" to "codex", "Codex" to "codex", "Grok Bot" to "grokbot",
        "Grok" to "grok", "Muse" to "muse", "OpenClaw" to "openclaw", "Cursor" to "cursor", "Gemini" to "gemini")

    /** Where each app's hosted MCP connector signs in; matches personal.ts in packages/ui (Grok Bot signs in as Cursor). */
    val domains = mapOf("Muse" to listOf("meta.ai"), "ChatGPT" to listOf("chatgpt.com"), "Claude" to listOf("claude.ai"),
        "Grok Bot" to listOf("cursor.com", "anysphere.cursor-mcp"), "Cursor" to listOf("cursor.com"))

    /** The logo asset for a coding agent id or a personal agent's name. */
    fun asset(id: String): String? {
        if (id in known) return id
        if (id == "qoder-cn") return "qoder" // Qoder's China edition wears Qoder's logo
        // A hosted connection is "Name (host)": its app's logo only from the app's own domain, as any app can call itself Muse.
        if (id.endsWith(")")) {
            val open = id.lastIndexOf(" (")
            if (open >= 0) {
                val name = id.substring(0, open)
                val host = id.substring(open + 2, id.length - 1)
                if ((domains[name] ?: emptyList()).none { host == it || host.endsWith(".$it") }) return null
                return byName[name]
            }
        }
        return byName[id]
    }

    /** The name a grant is shown by: a hosted app's own name ("Claude"), without where it signs in, once that is its app's domain. */
    fun name(label: String): String {
        if (asset(label) == null || !label.endsWith(")")) return label
        val open = label.lastIndexOf(" (")
        return if (open < 0) label else label.substring(0, open)
    }

    /** A hue for a name without a logo, the same every time (0–360). */
    fun hue(s: String): Int {
        var h = 0
        s.codePoints().forEach { h = (h * 31 + it) and 0xffff }
        return h % 360
    }
}
