package io.hermesh.sessions

import io.hermesh.kit.trimSpaces
import java.nio.ByteBuffer
import java.nio.charset.CharacterCodingException
import java.nio.charset.CodingErrorAction

// What a session's reply points at (docs/session-files.md §3) and how a file opens (§4). A port of
// HermeshSessions/FileRefs.swift; it runs the cases in packages/her-client/testdata/file-refs.json, so every app reads
// a reply alike.

/** A file or folder as a reply names it: the path as written, and the lines it points to. */
data class FileRef(val path: String, val line: Int? = null, val endLine: Int? = null)

/** Lines at a path's end: `:42`, `:42:7` (the column is not used), `:42-60`, `#L42`, `#L42-L60`. */
private val linesAtEnd = Regex("(?::(\\d+)(?::\\d+|-(\\d+))?|#L(\\d+)(?:-L?(\\d+))?)$")

/** A scheme before a colon: `mailto:`, `javascript:`; a path's own colons come after a slash. */
private val scheme = Regex("^[A-Za-z][A-Za-z0-9+.-]*:")
private val drive = Regex("^[A-Za-z]:[\\\\/]")
private val extensionAtEnd = Regex("\\.[A-Za-z0-9]{1,8}$")
private val slashDrive = Regex("^/[A-Za-z]:/")

private fun withLines(text: String): FileRef {
    val m = linesAtEnd.find(text) ?: return FileRef(text)
    fun group(i: Int) = m.groups[i]?.value?.toIntOrNull()
    val line = group(1) ?: group(3)
    if (line == null || line < 1) return FileRef(text)
    val end = group(2) ?: group(4)
    return FileRef(text.substring(0, m.range.first), line, end?.takeIf { it > line })
}

/** Swift's removingPercentEncoding: null when a % is not followed by two hex digits or the bytes are not UTF-8. */
internal fun removingPercentEncoding(s: String): String? {
    if ('%' !in s) return s
    val out = java.io.ByteArrayOutputStream()
    var i = 0
    while (i < s.length) {
        if (s[i] == '%') {
            val hex = s.substring(i + 1, minOf(i + 3, s.length))
            if (hex.length != 2 || !hex.all { it in '0'..'9' || it.lowercaseChar() in 'a'..'f' }) return null
            out.write(hex.toInt(16))
            i += 3
        } else {
            val cp = s.codePointAt(i)
            out.write(String(Character.toChars(cp)).toByteArray())
            i += Character.charCount(cp)
        }
    }
    return try {
        Charsets.UTF_8.newDecoder().onMalformedInput(CodingErrorAction.REPORT).onUnmappableCharacter(CodingErrorAction.REPORT)
            .decode(ByteBuffer.wrap(out.toByteArray())).toString()
    } catch (_: CharacterCodingException) {
        null
    }
}

private fun decoded(path: String) = removingPercentEncoding(path) ?: path

/** Files that have no extension and are still plainly files. */
private val bareNames = setOf("Makefile", "Dockerfile", "LICENSE", "Gemfile", "Rakefile", "Procfile", "Justfile", "Brewfile", "Vagrantfile", "CODEOWNERS", "Containerfile", "Jenkinsfile")

/** A name with an extension, or a well-known one without. */
private fun fileName(name: String) = extensionAtEnd.containsMatchIn(name) || name in bareNames

private fun isWeb(s: String): Boolean {
    val lower = s.lowercase()
    return (lower.startsWith("http://") || lower.startsWith("https://")) && runCatching { java.net.URI(s) }.isSuccess
}

/**
 * A link's target as a file: a path (relative, absolute, `~/`, a `file://` address), with the lines it points to.
 * Null for a web address, another scheme (`mailto:`), an anchor, nothing. windows: a drive's path (`C:\`) is a path.
 */
fun fileOfLink(href: String, windows: Boolean = false): FileRef? {
    val target = href.trim()
    if (target.isEmpty() || target.startsWith("#") || isWeb(target)) return null
    if (target.lowercase().startsWith("file:")) {
        var rest = target.drop(5)
        if (rest.startsWith("//")) {
            rest = rest.drop(2)
            val host = rest.takeWhile { it != '/' }
            if (host.isNotEmpty() && host.lowercase() != "localhost") return null
            rest = rest.drop(host.length)
        }
        val hashAt = rest.indexOf('#')
        val (pathPart, hash) = if (hashAt >= 0) rest.substring(0, hashAt) to rest.substring(hashAt) else rest to ""
        val path = decoded(pathPart.takeWhile { it != '?' })
        val ref = withLines(path + hash)
        var outPath = ref.path
        if (windows && slashDrive.containsMatchIn(ref.path)) outPath = ref.path.drop(1)
        // A fragment that is not lines is a place in the file.
        if (ref.line == null && '#' in outPath) outPath = outPath.substringBefore('#')
        return if (outPath.isEmpty()) null else ref.copy(path = outPath)
    }
    val ref = withLines(target)
    // "tel:123" has a scheme; "README.md:12" and "Makefile:3" are files with a line.
    if (scheme.containsMatchIn(target) && !(windows && drive.containsMatchIn(target))) {
        val before = target.substringBefore(':')
        if (!(ref.line != null && ref.path == before && fileName(before))) return null
    }
    // A fragment that is not lines (`#usage`) is a place in the file, which opens at its start.
    var path = ref.path
    if (ref.line == null && '#' in path) path = path.substringBefore('#')
    if (path.isEmpty()) return null
    return FileRef(decoded(path), ref.line, ref.endLine)
}

private val letterOrNumber = Regex("[\\p{L}\\p{N}]")
private val whitespace = Regex("\\s")
private val explicitPath = Regex("^(/|~/|\\.\\.?/)")
private val shellChars = Regex("[*?<>|\"`]")
private val leadingSigil = Regex("^[-$@#!]")

/**
 * Inline code that names a file or folder plainly enough to look it up: one line, no shell or glob characters, a slash
 * or an extension (or a well-known name), spaces only in an explicit path. Whether it exists is for the machine to say.
 */
fun fileOfCode(text: String, windows: Boolean = false): FileRef? {
    val code = text.trim()
    if (code.isEmpty() || code.length > 300 || '\n' in code || "://" in code) return null
    if (shellChars.containsMatchIn(code) || leadingSigil.containsMatchIn(code)) return null
    val ref = withLines(code)
    val path = ref.path
    if (!letterOrNumber.containsMatchIn(path)) return null
    if (whitespace.containsMatchIn(path) && !explicitPath.containsMatchIn(path) && !(windows && drive.containsMatchIn(path))) return null
    val slash = '/' in path || (windows && '\\' in path)
    if (!slash && !fileName(path)) return null
    if (scheme.containsMatchIn(path) && !(windows && drive.containsMatchIn(path))) return null
    return ref
}

/** What shows a file. */
enum class FileView(val raw: String) {
    Markdown("markdown"), Svg("svg"), Image("image"), Pdf("pdf"), Page("page"), Media("media"), Office("office"), Other("other"), Text("text"), Code("code")
}

/** Where a click takes a file: over the window, the file panel, or the system's viewer. */
enum class FileOpen(val raw: String) { Preview("preview"), Panel("panel"), Quicklook("quicklook") }

private val views = listOf(
    Regex("(?i)\\.(md|markdown)$") to FileView.Markdown,
    Regex("(?i)\\.svg$") to FileView.Svg,
    Regex("(?i)\\.(png|jpe?g|gif|webp|bmp|ico|heic|tiff?)$") to FileView.Image,
    Regex("(?i)\\.pdf$") to FileView.Pdf,
    Regex("(?i)\\.html?$") to FileView.Page,
    Regex("(?i)\\.(mp3|m4a|wav|aac|flac|mp4|mov|m4v|avi|mkv|webm)$") to FileView.Media,
    Regex("(?i)\\.(docx?|xlsx?|xlsm|pptx?|key|numbers|pages|rtf|odt|ods|odp|epub)$") to FileView.Office,
    Regex("(?i)\\.(zip|rar|7z|tar|gz|tgz|dmg|pkg|app|ipa|apk|exe|bin)$") to FileView.Other,
    Regex("(?i)\\.(txt|text|log|csv|tsv)$") to FileView.Text,
)

/** Names with no extension that are code all the same. */
private val codeNames = setOf("Makefile", "Dockerfile", "Gemfile", "Rakefile", "Procfile", "Justfile", "Brewfile", "Vagrantfile", "Containerfile", "Jenkinsfile")

/** A path's last part. */
fun fileBaseName(path: String): String = path.trimEnd('/', '\\').split('/', '\\').lastOrNull { it.isNotEmpty() } ?: ""

private val htmlExt = Regex("(?i)\\.html?$")
private val internalPageUrl = Regex("(?i)^(?:hermesh-file|about):")

private fun collapsed(s: String?) = (s ?: "").split(Regex("\\s+")).filter { it.isNotEmpty() }.joinToString(" ")

/** The label for an HTML page tab: the page's `<title>` when set, otherwise its filename without `.html`/`.htm`. */
fun pageTabTitle(path: String, pageTitle: String? = null): String {
    val title = collapsed(pageTitle)
    if (title.isNotEmpty() && !internalPageUrl.containsMatchIn(title)) return title
    val name = fileBaseName(path)
    return htmlExt.replace(name, "").ifEmpty { name }
}

fun fileView(path: String): FileView {
    val name = fileBaseName(path)
    for ((re, view) in views) if (re.containsMatchIn(name)) return view
    val stem = if (name.startsWith(".")) name.drop(1) else name
    if ('.' !in stem || stem.endsWith(".")) return if (name in codeNames) FileView.Code else FileView.Text
    return FileView.Code
}

/** A result to look at opens over the window; code, text and line references in the file panel; others outside. */
fun fileOpens(path: String, line: Int? = null): FileOpen {
    if (line != null) return FileOpen.Panel
    return when (fileView(path)) {
        FileView.Media, FileView.Office, FileView.Other -> FileOpen.Quicklook
        FileView.Text, FileView.Code -> FileOpen.Panel
        else -> FileOpen.Preview
    }
}

private val rasterImage = Regex("(?i)\\.(png|jpe?g|gif|webp)$")

/** Whether a session file path (without a line reference) is a raster image rendered inline and opened in the Lightbox. */
fun isSessionImage(path: String, line: Int? = null) = line == null && rasterImage.containsMatchIn(fileBaseName(path))

/** A local/session raster image path from a Markdown image or link target; null for http(s): and data: URLs. */
fun sessionImageRef(href: String): String? {
    val ref = fileOfLink(href, windows = true) ?: return null
    return if (isSessionImage(ref.path, ref.line)) ref.path else null
}

private val dotSeg = Regex("(/\\.)+(?=/|$)")
private val absDrive = Regex("^[A-Za-z]:/")

/** Normalizes a reply's image path so `![alt](/a/b.png)` and `[b.png](file:///a/b.png)` match. */
fun normalizeImagePath(path: String): String {
    var p = path.trim().replace("\\", "/")
    while (p.startsWith("./")) p = p.drop(2)
    while ("//" in p) p = p.replace("//", "/")
    p = dotSeg.replace(p, "")
    if (p.length > 1 && p.endsWith("/")) p = p.dropLast(1)
    return p
}

private fun isAbsImagePath(p: String) = p.startsWith("/") || p.startsWith("~/") || absDrive.containsMatchIn(p)

/** Whether two image references in the same reply point to the same file. */
fun sameImagePath(a: String, b: String): Boolean {
    val na = normalizeImagePath(a)
    val nb = normalizeImagePath(b)
    if (na.isEmpty() || nb.isEmpty()) return false
    if (na == nb) return true
    val aa = isAbsImagePath(na)
    val ab = isAbsImagePath(nb)
    if (aa == ab) return false
    return if (aa) na.endsWith("/$nb") else nb.endsWith("/$na")
}

/** Resolves a relative path inside a Markdown document at baseDir ("" for chat replies). */
fun resolveDocPath(baseDir: String, path: String): String {
    var base = baseDir.trim().replace("\\", "/")
    while (base.endsWith("/")) base = base.dropLast(1)
    val p = path.trim().replace("\\", "/")
    if (base.isEmpty() || p.isEmpty() || isAbsImagePath(p)) return path
    val root = when {
        base.startsWith("/") -> "/"
        base.startsWith("~/") -> "~/"
        absDrive.containsMatchIn(base) -> base.take(3)
        else -> ""
    }
    val segs = base.drop(root.length).split('/').filter { it.isNotEmpty() } + p.split('/').filter { it.isNotEmpty() }
    val out = mutableListOf<String>()
    for (s in segs) {
        if (s == ".") continue
        if (s == "..") {
            if (out.isNotEmpty() && out.last() != "..") out.removeAt(out.size - 1) else if (root.isEmpty()) out += ".."
            continue
        }
        out += s
    }
    return root + out.joinToString("/")
}

// File tree & folder browser visual semantics (Seti + Linguist + Material role priority)

enum class FileGlyph(val raw: String) {
    Folder("folder"), FolderTest("folderTest"), Go("go"), Test("test"), Swift("swift"), Code("code"), Braces("braces"), Sliders("sliders"),
    Markdown("markdown"), Page("page"), Terminal("terminal"), Cube("cube"), Lock("lock"), Git("git"), Image("image"), Pdf("pdf"), Doc("doc"),
}

enum class FileTone(val raw: String) {
    Folder("folder"), FolderTest("folderTest"), Cyan("cyan"), Blue("blue"), Orange("orange"), Green("green"), Amber("amber"), Purple("purple"),
    Doc("doc"), Red("red"), Slate("slate"),
}

data class FileAppearance(val glyph: FileGlyph, val tone: FileTone, val dimmed: Boolean)

data class FileNameParts(val stem: String, val sub: String, val ext: String)

private val lockFiles = setOf(
    "go.sum", "pnpm-lock.yaml", "package-lock.json", "yarn.lock", "cargo.lock", "podfile.lock",
    "package.resolved", "gemfile.lock", "composer.lock", "poetry.lock", "uv.lock", "bun.lock", "bun.lockb",
)
private val buildShellFiles = setOf("makefile", "justfile", "rakefile", "procfile", "brewfile", "gemfile", "vagrantfile", "jenkinsfile")
private val gitIgnoreFiles = setOf(".gitignore", ".gitattributes", ".gitmodules", ".dockerignore", ".npmignore", ".prettierignore", ".eslintignore")
private val licenseFiles = setOf("license", "license.md", "license.txt", "copying")
private val testDirPattern = Regex("(?i)^(?:testdata|tests?|e2e|__tests__|specs?)$")
private val testDirSuffix = Regex("[a-z0-9](?:UITests|Tests)$")
private val testFilePattern = Regex("(?i)(?:_(?:[a-z0-9]+_)?test\\.[a-z0-9]+|\\.(?:[a-z0-9]+\\.)?(?:test|spec)\\.[a-z0-9]+)$")
private val pascalTestFilePattern = Regex("(?:[a-z0-9](?:UITests?|Tests?)|^(?:UITests?|Tests?))\\.(?:swift|kt|java)$")
private val pyTestPrefixPattern = Regex("(?i)^test_[^.]+\\.py$")
private val splitTestPattern = Regex("(?i)^(.+?)((?:\\.[a-z0-9]+)?\\.(?:test|spec)|_(?:[a-z0-9]+_)?test)(\\.[A-Za-z0-9]+)$")
private val splitPascalTestPattern = Regex("^(.+[a-z0-9])(UITests?|Tests?)(\\.(?:swift|kt|java))$")

/**
 * Semantic icon glyph, palette tone, and noise-dimming flag for a directory or file entry. Priority: directory role ->
 * exact filename / lockfile -> compound test role -> extension.
 */
fun fileAppearance(pathOrName: String, dir: Boolean = false): FileAppearance {
    val name = fileBaseName(pathOrName).ifEmpty { pathOrName }
    val lower = name.lowercase()
    if (dir) {
        if (lower.startsWith(".")) return FileAppearance(FileGlyph.Folder, FileTone.Slate, true)
        if (testDirPattern.containsMatchIn(lower) || testDirSuffix.containsMatchIn(name)) return FileAppearance(FileGlyph.FolderTest, FileTone.FolderTest, false)
        return FileAppearance(FileGlyph.Folder, FileTone.Folder, false)
    }
    if (lower in lockFiles) return FileAppearance(FileGlyph.Lock, FileTone.Slate, true)
    if (lower == "go.mod" || lower == "go.work") return FileAppearance(FileGlyph.Cube, FileTone.Cyan, false)
    if (lower == "cargo.toml") return FileAppearance(FileGlyph.Cube, FileTone.Orange, false)
    if (lower == "dockerfile" || lower == "containerfile" || lower.startsWith("dockerfile.") || lower.endsWith(".dockerfile")) {
        return FileAppearance(FileGlyph.Cube, FileTone.Cyan, false)
    }
    if (lower in buildShellFiles) return FileAppearance(FileGlyph.Terminal, FileTone.Green, false)
    if (lower in gitIgnoreFiles) return FileAppearance(FileGlyph.Git, FileTone.Red, true)
    if (lower in licenseFiles) return FileAppearance(FileGlyph.Doc, FileTone.Slate, true)
    if (lower == ".env" || lower.startsWith(".env.")) return FileAppearance(FileGlyph.Sliders, FileTone.Amber, true)
    if (testFilePattern.containsMatchIn(name) || pascalTestFilePattern.containsMatchIn(name) || pyTestPrefixPattern.containsMatchIn(name)) {
        return FileAppearance(FileGlyph.Test, FileTone.Green, false)
    }
    val dot = lower.lastIndexOf('.')
    val ext = if (dot > 0) lower.substring(dot + 1) else ""
    val dimmed = lower.startsWith(".")
    fun a(g: FileGlyph, t: FileTone) = FileAppearance(g, t, dimmed)
    return when (ext) {
        "go" -> a(FileGlyph.Go, FileTone.Cyan)
        "proto", "sql", "graphql", "gql" -> a(FileGlyph.Cube, FileTone.Cyan)
        "swift" -> a(FileGlyph.Swift, FileTone.Orange)
        "rs", "c", "h", "cpp", "cc", "cxx", "hpp", "zig" -> a(FileGlyph.Code, FileTone.Orange)
        "ts", "tsx", "mts", "cts", "py", "pyi", "java", "kt", "kts", "scala", "cs", "dart", "vue", "svelte" -> a(FileGlyph.Code, FileTone.Blue)
        "css", "scss", "sass", "less" -> a(FileGlyph.Braces, FileTone.Blue)
        "js", "mjs", "cjs", "jsx", "json", "jsonc", "json5" -> a(FileGlyph.Braces, FileTone.Amber)
        "yaml", "yml", "toml", "ini", "conf", "cfg", "plist", "xcconfig", "entitlements", "xml" -> a(FileGlyph.Sliders, FileTone.Purple)
        "md", "markdown", "mdx", "rst" -> a(FileGlyph.Markdown, FileTone.Doc)
        "html", "htm" -> a(FileGlyph.Page, FileTone.Orange)
        "sh", "bash", "zsh", "fish", "ps1", "bat", "cmd" -> a(FileGlyph.Terminal, FileTone.Green)
        "svg", "png", "jpg", "jpeg", "gif", "webp", "ico", "heic", "bmp", "tiff", "tif", "avif" -> a(FileGlyph.Image, FileTone.Purple)
        "pdf" -> a(FileGlyph.Pdf, FileTone.Red)
        "rb", "erb" -> a(FileGlyph.Code, FileTone.Red)
        else -> a(if (dimmed) FileGlyph.Sliders else FileGlyph.Doc, FileTone.Slate)
    }
}

/** Splits a filename into primary stem, secondary test/role suffix, and muted extension; stem + sub + ext == name. */
fun splitFileName(name: String, dir: Boolean = false): FileNameParts {
    if (dir) return FileNameParts(name, "", "")
    val m = splitTestPattern.find(name) ?: splitPascalTestPattern.find(name)
    if (m != null && m.groupValues[1].isNotEmpty()) return FileNameParts(m.groupValues[1], m.groupValues[2], m.groupValues[3])
    val dot = name.lastIndexOf('.')
    if (dot > 0 && dot + 1 < name.length) return FileNameParts(name.substring(0, dot), "", name.substring(dot))
    return FileNameParts(name, "", "")
}

// Explicit turn deliverables (docs/session-changes.md §2.1)

enum class DeliverableKind(val raw: String) { Html("html"), Md("md"), Pdf("pdf"), Office("office"), Media("media") }

data class ReplyDeliverable(val path: String, val kind: DeliverableKind)

private val repoMetaMarkdown = Regex(
    "(?i)^(?:agents|claude|gemini|skill|changelog|contributing|code_of_conduct|security|license|copying|readme(?:\\.[a-z0-9_-]+)?)\\.(?:md|markdown)$",
)
private val embeddedSourceMarkdown = Regex("(?i)(?:^|[\\\\/])src[\\\\/]")
private val outsideArtifactMarkdown = Regex("(?i)[\\\\/]\\.gemini[\\\\/]")
private val fenceLine = Regex("^ {0,3}(`{3,}|~{3,})(.*)$")

/** Whether a Markdown file is a repository convention/instruction or embedded source prompt file, not a deliverable. */
fun isRepoMetaMarkdown(path: String) = repoMetaMarkdown.containsMatchIn(fileBaseName(path)) || embeddedSourceMarkdown.containsMatchIn(path)

/** Deliverable badge kind for previewable non-code outputs, or null for code/images/meta files. */
fun deliverableKindOf(path: String): DeliverableKind? = when (fileView(path)) {
    FileView.Page -> DeliverableKind.Html
    FileView.Markdown -> if (isRepoMetaMarkdown(path)) null else DeliverableKind.Md
    FileView.Pdf -> DeliverableKind.Pdf
    FileView.Office -> DeliverableKind.Office
    FileView.Media -> DeliverableKind.Media
    else -> null
}

data class DeliverableLabel(val text: String, val mono: Boolean)

/** Single-line attachment card label: an HTML page's resolved title, else the full filename in mono. */
fun deliverableLabel(path: String, resolvedTitle: String? = null): DeliverableLabel {
    if (deliverableKindOf(path) == DeliverableKind.Html) {
        val t = collapsed(resolvedTitle)
        if (t.isNotEmpty() && !internalPageUrl.containsMatchIn(t)) return DeliverableLabel(t, false)
    }
    val name = fileBaseName(path)
    return DeliverableLabel(name.ifEmpty { path }, true)
}

private fun stripFencedCodeBlocks(markdown: String): String {
    val kept = mutableListOf<String>()
    var fence = ""
    for (line in markdown.split("\n")) {
        fenceLine.find(line)?.let { m ->
            val marker = m.groupValues[1]
            val rest = m.groupValues[2]
            if (fence.isEmpty()) {
                if (!(marker.first() == '`' && '`' in rest)) {
                    fence = marker
                    return@let true
                }
            } else if (marker.first() == fence.first() && marker.length >= fence.length && trimSpaces(rest).isEmpty()) {
                fence = ""
                return@let true
            }
            null
        }?.let { continue }
        if (fence.isEmpty()) kept += line
    }
    return kept.joinToString("\n")
}

private fun isImageLinkBefore(chars: String, closeBracketIdx: Int): Boolean {
    var depth = 1
    var p = closeBracketIdx - 1
    while (p >= 0) {
        val ch = chars[p]
        if (ch == '\n') return false
        val escaped = p > 0 && chars[p - 1] == '\\'
        if (ch == ']' && !escaped) {
            depth++
        } else if (ch == '[' && !escaped) {
            depth--
            if (depth == 0) return p > 0 && chars[p - 1] == '!'
        }
        p--
    }
    return false
}

/** Extracts explicit non-code deliverables presented by the model in an assistant reply. */
fun scanReplyDeliverables(markdown: String, changedPaths: List<String>? = null): List<ReplyDeliverable> {
    if (markdown.isEmpty()) return emptyList()
    val chars = stripFencedCodeBlocks(markdown)
    val out = mutableListOf<ReplyDeliverable>()

    fun push(rawPath: String, fromLink: Boolean, line: Int?) {
        if (line != null) return
        val kind = deliverableKindOf(rawPath) ?: return
        if (!fromLink) {
            if (kind == DeliverableKind.Md) return
            if (changedPaths == null || changedPaths.none { sameImagePath(it, rawPath) }) return
        } else if (kind == DeliverableKind.Md && changedPaths != null) {
            val norm = normalizeImagePath(rawPath)
            if (!outsideArtifactMarkdown.containsMatchIn(norm) && !isAbsImagePath(norm) && changedPaths.none { sameImagePath(it, rawPath) }) return
        }
        if (out.any { sameImagePath(it.path, rawPath) }) return
        out += ReplyDeliverable(rawPath, kind)
    }

    var i = 0
    while (i < chars.length) {
        val ch = chars[i]
        if (ch == '`') {
            if (i + 1 < chars.length && chars[i + 1] == '`') {
                var ticks = 0
                while (i + ticks < chars.length && chars[i + ticks] == '`') ticks++
                var close = i + ticks
                var found = false
                while (close + ticks <= chars.length) {
                    if ((close until close + ticks).all { chars[it] == '`' }) {
                        i = close + ticks - 1
                        found = true
                        break
                    }
                    close++
                }
                if (!found) i += ticks - 1
                i++
                continue
            }
            var end = i + 1
            while (end < chars.length && chars[end] != '`' && chars[end] != '\n' && end - (i + 1) <= 300) end++
            if (end < chars.length && chars[end] == '`' && end > i + 1) {
                fileOfCode(chars.substring(i + 1, end), windows = true)?.let { push(it.path, false, it.line) }
                i = end + 1
                continue
            }
            i++
            continue
        }
        if (ch == ']' && i + 1 < chars.length && chars[i + 1] == '(') {
            val isImg = isImageLinkBefore(chars, i)
            var j = i + 2
            while (j < chars.length && (chars[j] == ' ' || chars[j] == '\t')) j++
            var target = ""
            var nextIdx = i
            if (j < chars.length && chars[j] == '<') {
                val gt = chars.indexOf('>', j + 1)
                val close = if (gt >= 0) chars.indexOf(')', gt + 1) else -1
                if (gt >= 0 && close >= 0) {
                    target = chars.substring(j + 1, gt)
                    nextIdx = close
                }
            } else {
                var depth = 1
                var k = j
                while (k < chars.length && chars[k] != '\n' && depth > 0) {
                    if (chars[k] == '(') depth++ else if (chars[k] == ')') depth--
                    if (depth > 0) k++
                }
                if (depth == 0) {
                    target = trimSpaces(chars.substring(j, k))
                    val sp = target.indexOfFirst { it == ' ' || it == '\t' }
                    if (sp >= 0) {
                        val after = target.substring(sp + 1)
                        if (after.startsWith("\"") || after.startsWith("'")) target = trimSpaces(target.substring(0, sp))
                    }
                    nextIdx = k
                }
            }
            if (target.isNotEmpty() && !isImg) fileOfLink(target, windows = true)?.let { push(it.path, true, it.line) }
            i = nextIdx + 1
            continue
        }
        i++
    }
    return out
}
