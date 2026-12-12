// Baseline: exactly what the iOS app calls — Document(parsing:) from swift-markdown 0.9.0 — printed as a tree.
import Foundation
import Markdown
func esc(_ s: String) -> String {
    var o = "\""
    for u in s.utf8 {
        switch u {
        case 0x22: o += "\\\""; case 0x5c: o += "\\\\"; case 0x0a: o += "\\n"; case 0x0d: o += "\\r"; case 0x09: o += "\\t"
        default: if u < 0x20 { o += String(format: "\\u%04x", u) } else { o.unicodeScalars.append(Unicode.Scalar(u)) }
        }
    }
    return o + "\""
}
func escBytes(_ s: String) -> [UInt8] {
    var o: [UInt8] = [0x22]
    for u in s.utf8 {
        switch u {
        case 0x22: o += [0x5c, 0x22]; case 0x5c: o += [0x5c, 0x5c]; case 0x0a: o += Array("\\n".utf8); case 0x0d: o += Array("\\r".utf8); case 0x09: o += Array("\\t".utf8)
        default: if u < 0x20 { o += Array(String(format: "\\u%04x", u).utf8) } else { o.append(u) }
        }
    }
    o.append(0x22); return o
}
var out: [UInt8] = []
func put(_ s: String) { out += Array(s.utf8) }
func kids(_ m: Markup) { if m.childCount == 0 { return }; put("("); var i = 0; for c in m.children { if i > 0 { put(",") }; dump(c); i += 1 }; put(")") }
func dump(_ m: Markup) {
    switch m {
    case is Document: put("document"); kids(m)
    case let h as Heading: put("heading[\(h.level)]"); kids(m)
    case is Paragraph: put("paragraph"); kids(m)
    case is BlockQuote: put("block_quote"); kids(m)
    case let l as OrderedList: put("list[o,\(l.startIndex)]"); kids(m)
    case is UnorderedList: put("list[b]"); kids(m)
    case let i as ListItem: if let c = i.checkbox { put("tasklist[\(c == .checked ? 1 : 0)]") } else { put("item") }; kids(m)
    case let c as CodeBlock: put("code_block["); out += escBytes(c.language ?? ""); put(","); out += escBytes(c.code); put("]")
    case let h as HTMLBlock: put("html_block["); out += escBytes(h.rawHTML); put("]")
    case is ThematicBreak: put("thematic_break")
    case let t as Text: put("text["); out += escBytes(t.string); put("]")
    case is SoftBreak: put("softbreak")
    case is LineBreak: put("linebreak")
    case let c as InlineCode: put("code["); out += escBytes(c.code); put("]")
    case let h as InlineHTML: put("html_inline["); out += escBytes(h.rawHTML); put("]")
    case is Emphasis: put("emph"); kids(m)
    case is Strong: put("strong"); kids(m)
    case is Strikethrough: put("strikethrough"); kids(m)
    case let l as Link: put("link["); out += escBytes(l.destination ?? ""); put("]"); kids(m)
    case let i as Image: put("image["); out += escBytes(i.source ?? ""); put("]"); kids(m)
    case let t as Table:
        put("table["); for a in t.columnAlignments { put(a == nil ? "-" : (a! == .left ? "l" : (a! == .center ? "c" : "r"))) }; put("](")
        put("table_header"); kids(t.head)
        for r in t.body.rows { put(",table_row"); kids(r) }
        put(")")
    case is Table.Cell: put("table_cell"); kids(m)
    default: put("?\(type(of: m))"); kids(m)
    }
}
let data = try! Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1]))
var p = 0; let bytes = [UInt8](data)
while p < bytes.count {
    guard bytes[p] == 0x4c else { break }
    var q = p + 4; var n = 0
    while bytes[q] != 0x0a { n = n * 10 + Int(bytes[q] - 0x30); q += 1 }
    q += 1
    let s = String(decoding: bytes[q..<(q + n)], as: UTF8.self)
    p = q + n + 1
    dump(Document(parsing: s)); out.append(0x0a)
}
FileHandle.standardOutput.write(Data(out))
