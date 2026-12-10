import Foundation

// CJK-friendly flanking delimiter support for cmark-gfm / swift-markdown (mirrors desktop cjk.ts):
// CommonMark §6.2 rejects `的**“...”**` and `**“...”**的` because CJK characters are neither
// whitespace nor punctuation. Outside code and link destinations, we bracket affected `*`/`~~`
// runs with a Private-Use + Hair-Space (U+200A, Zs) sentinel so cmark-gfm treats them as flanking,
// then strip the sentinels out of parsed text nodes.

private let cjkOpenMark = "\u{E002}\u{200A}"
private let cjkCloseMark = "\u{200A}\u{E002}"

private func isSpace(_ ch: Character?) -> Bool {
    guard let ch else { return true }
    return ch.isWhitespace || ch.isNewline
}

private func isPunct(_ ch: Character?) -> Bool {
    guard let ch, let s = ch.unicodeScalars.first else { return false }
    let v = s.value
    // ASCII punctuation & symbols (matching cmark_ispunct + micromark unicodePunctuation).
    if v < 128 {
        return (v >= 33 && v <= 47) || (v >= 58 && v <= 64) || (v >= 91 && v <= 96) || (v >= 123 && v <= 126)
    }
    switch s.properties.generalCategory {
    case .connectorPunctuation, .dashPunctuation, .openPunctuation, .closePunctuation,
         .initialPunctuation, .finalPunctuation, .otherPunctuation,
         .mathSymbol, .currencySymbol, .modifierSymbol, .otherSymbol:
        return true
    default:
        return false
    }
}

private func isCjk(_ ch: Character?) -> Bool {
    guard let ch, let s = ch.unicodeScalars.first else { return false }
    let v = s.value
    return (v >= 0x1100 && v <= 0x11FF) ||
        (v >= 0x2E80 && v <= 0x2FDF) ||
        (v >= 0x3040 && v <= 0x31FF) ||
        (v >= 0x3400 && v <= 0x9FFF) ||
        (v >= 0xAC00 && v <= 0xD7AF) ||
        (v >= 0xF900 && v <= 0xFAFF) ||
        (v >= 0xFF65 && v <= 0xFF9F) ||
        (v >= 0x20000 && v <= 0x2FA1F)
}

private func isCjkPunct(_ ch: Character?) -> Bool {
    guard let ch, let s = ch.unicodeScalars.first else { return false }
    let v = s.value
    return v == 0x2014 || v == 0x2026 ||
        (v >= 0x2018 && v <= 0x201F) ||
        (v >= 0x3000 && v <= 0x303F) ||
        (v >= 0xFE10 && v <= 0xFE1F) ||
        (v >= 0xFE30 && v <= 0xFE6F) ||
        (v >= 0xFF01 && v <= 0xFF64) ||
        (v >= 0xFFE0 && v <= 0xFFE6)
}

/// Inserts invisible CJK flanking sentinels around `*`/`~~` delimiter runs adjacent to CJK/punctuation
/// so `swift-markdown` (`cmark-gfm`) parses `的**“...”**` and `**“...”**的` as emphasis/strong/strikethrough.
public func insertCjkFlankMarks(_ text: String) -> String {
    guard text.contains("*") || text.contains("~") else { return text }
    let c = Array(text)
    var out = ""
    out.reserveCapacity(text.count + 16)
    var fence: (mark: Character, count: Int)?
    var lineStart = true
    var i = 0

    func lineEnd(_ from: Int) -> Int { c[from...].firstIndex(where: \.isNewline) ?? c.count }
    func blank(_ from: Int, _ to: Int) -> Bool { c[from..<to].allSatisfy { $0 == " " || $0 == "\t" } }

    while i < c.count {
        if lineStart {
            lineStart = false
            let end = lineEnd(i)
            var j = i
            while j < end, j - i < 3, c[j] == " " { j += 1 }
            var run = j
            while run < end, c[run] == c[j] { run += 1 }
            let isFence = j < end && (c[j] == "`" || c[j] == "~") && run - j >= 3
            if let open = fence {
                if isFence, c[j] == open.mark, run - j >= open.count, blank(run, end) { fence = nil }
                out += String(c[i..<end])
                i = end
                continue
            }
            if isFence {
                fence = (c[j], run - j)
                out += String(c[i..<end])
                i = end
                continue
            }
        }
        let ch = c[i]
        if ch.isNewline {
            out.append(ch)
            i += 1
            lineStart = true
            continue
        }
        if ch == "`" {
            var n = i
            while n < c.count, c[n] == "`" { n += 1 }
            var j = n
            var close: Int?
            while j < c.count {
                if c[j].isNewline, blank(j + 1, lineEnd(j + 1)) { break }
                if c[j] == "`" {
                    var k = j
                    while k < c.count, c[k] == "`" { k += 1 }
                    if k - j == n - i { close = k; break }
                    j = k
                } else {
                    j += 1
                }
            }
            let to = close ?? n
            out += String(c[i..<to])
            i = to
            continue
        }
        if ch == "\\", i + 1 < c.count, !c[i + 1].isNewline {
            out.append(ch)
            out.append(c[i + 1])
            i += 2
            continue
        }
        // Skip inline link/image destinations `](...)` so URLs with `*` or `~` stay untouched.
        if ch == "]", i + 1 < c.count, c[i + 1] == "(" {
            var j = i + 2
            var depth = 1
            var found = false
            while j < c.count, !c[j].isNewline {
                if c[j] == "\\" && j + 1 < c.count { j += 2; continue }
                if c[j] == "(" { depth += 1 }
                else if c[j] == ")" {
                    depth -= 1
                    if depth == 0 { found = true; j += 1; break }
                }
                j += 1
            }
            if found {
                out += String(c[i..<j])
                i = j
                continue
            }
        }
        if ch == "*" || ch == "~" {
            var run = i
            while run < c.count, c[run] == ch { run += 1 }
            let count = run - i
            let eligible = (ch == "*") || (ch == "~" && count == 2)
            if eligible {
                let before: Character? = i > 0 ? c[i - 1] : nil
                let after: Character? = run < c.count ? c[run] : nil
                let needsOpen = !isSpace(before) && !isPunct(before) && isPunct(after) && (isCjk(before) || isCjkPunct(after))
                let needsClose = isPunct(before) && !isSpace(after) && !isPunct(after) && (isCjk(after) || isCjkPunct(before))
                if needsOpen { out += cjkOpenMark }
                out += String(c[i..<run])
                if needsClose { out += cjkCloseMark }
                i = run
                continue
            }
            out += String(c[i..<run])
            i = run
            continue
        }
        out.append(ch)
        i += 1
    }
    return out
}

/// Removes sentinels added by `insertCjkFlankMarks` after Markdown parsing.
public func stripCjkFlankMarks(_ text: String) -> String {
    guard text.contains("\u{E002}") else { return text }
    return text.replacingOccurrences(of: cjkOpenMark, with: "").replacingOccurrences(of: cjkCloseMark, with: "")
}
