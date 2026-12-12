package io.hermesh.sessions

import io.hermesh.kit.trimSpaces

// Pure helpers for terminal code blocks, command prompt stripping, secret masking, runnable shell script checks, and
// ANSI SGR / unified diff output parsing. A port of HermeshSessions/TerminalText.swift.

private val shellLanguages = setOf(
    "bash", "sh", "zsh", "shell", "shellscript", "console", "terminal",
    "fish", "ksh", "csh", "tcsh", "powershell", "pwsh", "ps1", "cmd", "bat", "batch",
)

private val cliHeads = setOf(
    "git", "npm", "pnpm", "yarn", "bun", "npx", "bunx", "node", "deno",
    "python", "python3", "pip", "pip3", "uv", "poetry", "cargo", "rustc", "rustup",
    "go", "gofmt", "make", "cmake", "docker", "docker-compose", "kubectl", "helm",
    "terraform", "aws", "gcloud", "az", "gh", "brew", "apt", "apt-get", "dnf", "pacman",
    "systemctl", "journalctl", "launchctl", "curl", "wget", "ssh", "scp", "rsync",
    "tar", "unzip", "grep", "rg", "find", "fd", "jq", "sed", "awk", "chmod", "chown",
    "mkdir", "rm", "cp", "mv", "ls", "cd", "cat", "head", "tail", "echo", "printf",
    "export", "source", "which", "ps", "kill", "pkill", "lsof", "swift", "xcodebuild",
    "playwright", "vitest", "jest", "pytest", "hermesh", "hermeshd", "claude", "codex",
)

private val interactiveTuis = setOf(
    "vim", "nvim", "vi", "nano", "emacs", "htop", "top", "btop",
    "less", "more", "man", "tmux", "screen", "ssh", "sftp", "ftp", "telnet",
)

private val bareRepls = setOf("python", "python3", "node", "deno", "bun", "irb", "pry", "psql", "mysql", "sqlite3", "bash", "zsh", "sh", "fish")

data class EffectiveCodeLang(val lang: String, val shell: Boolean, val sniffed: Boolean)

data class RunnableShellPlan(val command: String, val destructive: Boolean)

fun isShellLanguage(lang: String) = lang.trim().lowercase() in shellLanguages

/**
 * Whether text holds characters that do not show but change what runs or reads: controls (except tab/newline/CR),
 * zero-width chars, and bidirectional overrides.
 */
fun hiddenChars(text: String): Boolean = text.codePoints().anyMatch { v ->
    v <= 0x0008 || v == 0x000B || v == 0x000C || v in 0x000E..0x001F || v == 0x007F || v in 0x200B..0x200F ||
        v in 0x202A..0x202E || v in 0x2060..0x2064 || v in 0x2066..0x2069 || v == 0xFEFF
}

private val promptPrefix = Regex("^[$%]\\s+")
private val envAssignPrefix = Regex("^[A-Za-z_][A-Za-z0-9_]*=\\S*\\s+")
private val wrapperPrefix = Regex("^(?:sudo|env|command|time|nohup)\\s+(?:-\\S+\\s+)*")
private val hasPromptLine = Regex("^[$%]\\s+[A-Za-z0-9_./~-]")
private val proseFollower = Regex("^(?:sure|to|the|a|an|it|this|that|your|our)\\b", RegexOption.IGNORE_CASE)
private val shellPunct = Regex("[-|>&;$=]")
private val promptExtract = Regex("^\\s*[$%]\\s+(.*)$")

private fun stripLeading(re: Regex, text: String): String = re.find(text)?.let { text.substring(it.range.last + 1) } ?: text

private fun stripCommandWrappers(line: String): String {
    var s = stripLeading(promptPrefix, line.trim())
    while (envAssignPrefix.containsMatchIn(s)) s = stripLeading(envAssignPrefix, s)
    while (wrapperPrefix.containsMatchIn(s)) s = stripLeading(wrapperPrefix, s)
    return s
}

private fun firstCommandToken(line: String): String {
    val s = stripCommandWrappers(line)
    val tok = s.takeWhile { !it.isWhitespace() && it !in "|;&()<>" }
    return tok.substringAfterLast('/')
}

/** Sniffs untagged or `text` fences that clearly contain CLI commands. */
fun sniffShellCommand(text: String): Boolean {
    val trimmed = text.trim()
    val firstChar = trimmed.firstOrNull() ?: return false
    if (firstChar in "{[<") return false
    val lines = trimmed.replace("\r\n", "\n").split("\n")
    if (lines.size > 12) return false
    val first = lines.map { trimSpaces(it) }.firstOrNull { it.isNotEmpty() && !it.startsWith("#") } ?: return false
    val hasPrompt = hasPromptLine.containsMatchIn(first)
    val head = firstCommandToken(first)
    if (!hasPrompt && head !in cliHeads) return false
    if (!hasPrompt && head in setOf("make", "go", "find", "time", "more")) {
        val rest = trimSpaces(first.drop(head.length))
        if (rest.isEmpty() || (proseFollower.containsMatchIn(rest) && !shellPunct.containsMatchIn(first))) return false
    }
    return true
}

fun effectiveCodeLang(lang: String, text: String): EffectiveCodeLang {
    val norm = lang.trim()
    if (isShellLanguage(norm)) return EffectiveCodeLang(norm, true, false)
    val lower = norm.lowercase()
    if ((lower.isEmpty() || lower == "text" || lower == "plaintext") && sniffShellCommand(text)) return EffectiveCodeLang("bash", true, true)
    return EffectiveCodeLang(norm, false, false)
}

private fun trimTrailingSpaces(s: String) = s.trimEnd(' ', '\t', '\r')

/**
 * Strips leading `$ ` / `% ` shell prompts when copying or running a shell block. If prompt lines are mixed with sample
 * output lines (as in `console` blocks), keeps only the commands.
 */
fun cleanShellCommand(text: String): String {
    val rawLines = text.replace("\r\n", "\n").split("\n")
    if (rawLines.none { promptExtract.containsMatchIn(it) }) return text.trim()
    val out = mutableListOf<String>()
    var continuing = false
    for (line in rawLines) {
        if (continuing) {
            val trimmed = trimTrailingSpaces(line)
            out += trimmed
            continuing = trimmed.endsWith("\\")
            continue
        }
        promptExtract.find(line)?.let {
            val cmd = trimTrailingSpaces(it.groupValues[1])
            out += cmd
            continuing = cmd.endsWith("\\")
        }
    }
    return out.joinToString("\n").trim()
}

// Each pattern captures the secret token itself in group 1.
private val secretPatterns = listOf(
    "\\b(sk-(?:ant-|proj-|live-|test-)?[A-Za-z0-9_-]{16,})\\b",
    "\\b((?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,})\\b",
    "\\b(github_pat_[A-Za-z0-9_]{22,})\\b",
    "\\b(AKIA[0-9A-Z]{16})\\b",
    "\\b(xox[baprs]-[A-Za-z0-9-]{16,})\\b",
    "\\b(AIza[0-9A-Za-z_-]{32,})\\b",
    "\\bBearer\\s+([A-Za-z0-9._~+/=-]{20,})",
    "\\b[A-Z0-9_]*(?:API_KEY|SECRET_KEY|ACCESS_TOKEN|AUTH_TOKEN|PRIVATE_KEY|CLIENT_SECRET)\\s*=\\s*[\"']?([A-Za-z0-9._~+/=-]{12,})",
).map { Regex(it) }

fun findSecretRanges(text: String): List<IntRange> {
    val ranges = secretPatterns.flatMap { re -> re.findAll(text).mapNotNull { it.groups[1]?.range?.takeIf { r -> !r.isEmpty() } }.toList() }
        .sortedWith(compareBy<IntRange> { it.first }.thenBy { it.last })
    if (ranges.isEmpty()) return emptyList()
    val merged = mutableListOf(ranges[0])
    for (cur in ranges.drop(1)) {
        val prev = merged.last()
        if (cur.first <= prev.last + 1) merged[merged.size - 1] = prev.first..maxOf(prev.last, cur.last) else merged += cur
    }
    return merged
}

fun hasSecrets(text: String) = findSecretRanges(text).isNotEmpty()

fun maskSecrets(text: String): String {
    val ranges = findSecretRanges(text)
    if (ranges.isEmpty()) return text
    val out = StringBuilder()
    var pos = 0
    for (r in ranges) {
        out.append(text, pos, r.first)
        val raw = text.substring(r.first, r.last + 1)
        val keep = minOf(4, maxOf(2, raw.length / 5))
        out.append(raw.take(keep)).append("••••••••")
        pos = r.last + 1
    }
    out.append(text, pos, text.length)
    return out.toString()
}

private val destructivePatterns = listOf(
    "\\brm\\s+(?:-[A-Za-z]*[rf][A-Za-z]*\\b|--recursive\\b|--force\\b)",
    "(?:^|[;&|\\n]\\s*)sudo\\s+",
    "\\bgit\\s+(?:reset\\s+--hard\\b|clean\\s+-[A-Za-z]*f|push\\s+(?:--force|-f)\\b|checkout\\s+--\\s*\\.)",
    "\\b(?:mkfs(?:\\.\\w+)?|fdisk|dd\\s+if=|diskutil\\s+erase\\w*)\\b",
    "\\b(?:curl|wget)\\b[^\\n|]*\\|\\s*(?:sudo\\s+)?(?:ba|z|k)?sh\\b",
).map { Regex(it) }

fun isDestructiveShell(command: String): Boolean {
    val active = command.split("\n").map { trimSpaces(it) }.filter { it.isNotEmpty() && !it.startsWith("#") }.joinToString("\n")
    return destructivePatterns.any { it.containsMatchIn(active) }
}

/**
 * Whether a shell block (single-line or a script, with shebangs/comments) can run non-interactively in the session's
 * workspace, and whether it warrants an inline confirmation.
 */
fun inspectRunnableShell(lang: String, text: String): RunnableShellPlan? {
    val eff = effectiveCodeLang(lang, text)
    if (!eff.shell || hiddenChars(text)) return null
    val clean = cleanShellCommand(text)
    if (clean.isEmpty() || clean.length > 4000) return null
    val execLines = clean.split("\n").map { trimSpaces(it) }.filter { it.isNotEmpty() && !it.startsWith("#") }
    if (execLines.isEmpty()) return null
    for (line in execLines) {
        val head = firstCommandToken(line)
        if (head.isEmpty()) continue
        if (head in interactiveTuis) return null
        val withoutPrompt = trimSpaces(stripLeading(promptPrefix, line))
        val rest = if (withoutPrompt.startsWith(head)) trimSpaces(withoutPrompt.drop(head.length)) else trimSpaces(stripCommandWrappers(line).drop(head.length))
        if (head in bareRepls && rest.isEmpty()) return null
    }
    return RunnableShellPlan(clean, isDestructiveShell(clean))
}

fun runnableShellCommand(lang: String, text: String) = inspectRunnableShell(lang, text)?.command

// Lightweight ANSI SGR + unified diff output parser

sealed class TerminalAnsiColor {
    data object Gray : TerminalAnsiColor()
    data object Red : TerminalAnsiColor()
    data object Green : TerminalAnsiColor()
    data object Yellow : TerminalAnsiColor()
    data object Blue : TerminalAnsiColor()
    data object Magenta : TerminalAnsiColor()
    data object Cyan : TerminalAnsiColor()
    data object Fg : TerminalAnsiColor()
    data class Rgb(val r: Int, val g: Int, val b: Int) : TerminalAnsiColor()
}

data class TerminalSpanStyle(
    val color: TerminalAnsiColor? = null,
    val bold: Boolean = false,
    val dim: Boolean = false,
    val italic: Boolean = false,
    val underline: Boolean = false,
) {
    val isEmpty get() = color == null && !bold && !dim && !italic && !underline
}

data class TerminalSpan(val text: String, val style: TerminalSpanStyle? = null)

enum class TerminalDiffKind(val raw: String) { Add("add"), Del("del"), Hunk("hunk"), Meta("meta") }

data class TerminalLine(val diff: TerminalDiffKind? = null, val spans: List<TerminalSpan>)

private fun ansiNamedColor(code: Int): TerminalAnsiColor? = when (code) {
    30, 90 -> TerminalAnsiColor.Gray
    31, 91 -> TerminalAnsiColor.Red
    32, 92 -> TerminalAnsiColor.Green
    33, 93 -> TerminalAnsiColor.Yellow
    34, 94 -> TerminalAnsiColor.Blue
    35, 95 -> TerminalAnsiColor.Magenta
    36, 96 -> TerminalAnsiColor.Cyan
    37, 97 -> TerminalAnsiColor.Fg
    else -> null
}

private fun xterm256Color(n: Int): TerminalAnsiColor? {
    if (n !in 0..255) return null
    if (n < 8) return ansiNamedColor(30 + n)
    if (n < 16) return ansiNamedColor(90 + (n - 8))
    if (n >= 232) {
        val v = (8 + (n - 232) * 10).coerceIn(0, 255)
        return TerminalAnsiColor.Rgb(v, v, v)
    }
    val idx = n - 16
    val levels = intArrayOf(0, 95, 135, 175, 215, 255)
    return TerminalAnsiColor.Rgb(levels[idx / 36], levels[(idx % 36) / 6], levels[idx % 6])
}

private val sgrOnly = Regex("\u001B\\[([0-9;]*)m")
private val allEscapes = Regex("\u001B\\][\\s\\S]*?(?:\u0007|\u001B\\\\)|\u001B\\[[0-?]*[ -/]*[@-~]|\u001B[@-_]")
private val nonSgrEscapes = Regex("\u001B\\][\\s\\S]*?(?:\u0007|\u001B\\\\)|\u001B\\[[0-?]*[ -/]*[@-ln-~]")

private fun visibleLength(s: String) = sgrOnly.replace(s, "").length

private fun sliceAfterVisible(s: String, skip: Int): String {
    if (skip <= 0) return s
    var seen = 0
    var i = 0
    while (i < s.length && seen < skip) {
        if (s[i] == '\u001B' && i + 1 < s.length && s[i + 1] == '[') {
            val m = s.indexOf('m', i + 2)
            if (m >= 0) {
                i = m + 1
                continue
            }
        }
        seen++
        i++
    }
    return s.substring(i)
}

private fun applyCarriageReturns(line: String): String {
    if ('\r' !in line) return line
    var acc = ""
    for (p in line.split("\r")) {
        if (p.isEmpty()) continue
        val pVis = visibleLength(p)
        acc = if (pVis >= visibleLength(acc)) p else p + sliceAfterVisible(acc, pVis)
    }
    return acc
}

private fun applySgr(codes: List<Int>, current: TerminalSpanStyle): TerminalSpanStyle {
    if (codes.isEmpty()) return TerminalSpanStyle()
    var next = current
    var i = 0
    while (i < codes.size) {
        when (val c = codes[i]) {
            0 -> next = TerminalSpanStyle()
            1 -> next = next.copy(bold = true)
            2 -> next = next.copy(dim = true)
            3 -> next = next.copy(italic = true)
            4 -> next = next.copy(underline = true)
            22 -> next = next.copy(bold = false, dim = false)
            23 -> next = next.copy(italic = false)
            24 -> next = next.copy(underline = false)
            39 -> next = next.copy(color = null)
            38 -> if (i + 2 < codes.size && codes[i + 1] == 5) {
                next = next.copy(color = xterm256Color(codes[i + 2]))
                i += 2
            } else if (i + 4 < codes.size && codes[i + 1] == 2) {
                next = next.copy(color = TerminalAnsiColor.Rgb(codes[i + 2].coerceIn(0, 255), codes[i + 3].coerceIn(0, 255), codes[i + 4].coerceIn(0, 255)))
                i += 4
            }
            else -> ansiNamedColor(c)?.let { next = next.copy(color = it) }
        }
        i++
    }
    return next
}

private fun looksLikeUnifiedDiff(lines: List<String>): Boolean {
    var markers = 0
    var addOrDel = 0
    for (l in lines.take(80)) {
        if (l.startsWith("@@ ") || l.startsWith("diff --git ") || l.startsWith("--- ") || l.startsWith("+++ ")) markers++
        else if ((l.startsWith("+") && !l.startsWith("+++")) || (l.startsWith("-") && !l.startsWith("---"))) addOrDel++
    }
    if (markers > 0) return true
    if (addOrDel < 2) return false
    return lines.all { l -> l.isEmpty() || l[0] in " +-@\\" }
}

/** Strips all terminal escape sequences (for clipboard copy or sending to chat). */
fun stripTerminalEscapes(raw: String): String =
    allEscapes.replace(raw.replace("\r\n", "\n"), "").split("\n").joinToString("\n") { applyCarriageReturns(it) }

/** Parses raw command/diff output into styled lines (ANSI SGR + unified diff fallback). */
fun parseTerminalLines(raw: String): List<TerminalLine> {
    val csiOnly = nonSgrEscapes.replace(raw.replace("\r\n", "\n"), "")
    val rawLines = csiOnly.split("\n").map { applyCarriageReturns(it) }
    val hasAnsi = "\u001B[" in csiOnly
    val isDiff = !hasAnsi && looksLikeUnifiedDiff(rawLines)
    var style = TerminalSpanStyle()
    return rawLines.map { line ->
        if (!hasAnsi) {
            val diff = if (!isDiff) null else when {
                line.startsWith("@@ ") -> TerminalDiffKind.Hunk
                line.startsWith("+++ ") || line.startsWith("--- ") || line.startsWith("diff --git ") -> TerminalDiffKind.Meta
                line.startsWith("+") -> TerminalDiffKind.Add
                line.startsWith("-") -> TerminalDiffKind.Del
                else -> null
            }
            return@map TerminalLine(diff, listOf(TerminalSpan(line)))
        }
        val spans = mutableListOf<TerminalSpan>()
        var last = 0
        for (m in sgrOnly.findAll(line)) {
            if (m.range.first > last) spans += TerminalSpan(line.substring(last, m.range.first), if (style.isEmpty) null else style)
            val rawCodes = m.groupValues[1]
            val codes = if (rawCodes.isEmpty()) listOf(0) else rawCodes.split(";").map { if (it.isEmpty()) 0 else it.toIntOrNull() ?: 0 }
            style = applySgr(codes, style)
            last = m.range.last + 1
        }
        if (last < line.length || spans.isEmpty()) spans += TerminalSpan(line.substring(last), if (style.isEmpty) null else style)
        TerminalLine(spans = spans)
    }
}
