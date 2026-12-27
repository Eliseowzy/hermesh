import AppKit
import ApplicationServices
/// typing textedit|rich|terminal|silent|secure: types into a window opened here and nowhere else, as the product does,
/// and compares where a phone 300 ms away would have drawn each letter with where the app put it.
let what = CommandLine.arguments[1], dir = CommandLine.arguments[2], away = 0.3
func locked() -> Bool { ((CGSessionCopyCurrentDictionary() as? [String: Any])?["CGSSessionScreenIsLocked"] as? Bool) ?? false }
func stop(_ s: String) -> Never { print(what, "stopped:", s); mine?.terminate(); exit(1) }
var mine: NSRunningApplication?
if locked() { stop("the screen is locked") }
let front = NSWorkspace.shared.frontmostApplication
func open(_ app: String, _ file: String) -> NSRunningApplication {
    let c = NSWorkspace.OpenConfiguration(); c.createsNewApplicationInstance = true; c.activates = true; c.arguments = ["-ApplePersistenceIgnoreState", "YES"] // no windows from before
    var r: NSRunningApplication?, done = false
    NSWorkspace.shared.open([URL(fileURLWithPath: file)], withApplicationAt: URL(fileURLWithPath: app), configuration: c) { a, e in r = a; if let e { print(e) }; done = true }
    while !done { RunLoop.main.run(until: Date(timeIntervalSinceNow: 0.05)) }
    guard let r else { stop("could not open \(app)") }
    return r
}
func run(_ s: Double) { RunLoop.main.run(until: Date(timeIntervalSinceNow: s)) }
var window: NSWindow?
switch what {
case "textedit": try! "".write(toFile: dir + "/plain.txt", atomically: true, encoding: .utf8); mine = open("/System/Applications/TextEdit.app", dir + "/plain.txt")
case "rich":
    let a = NSAttributedString(string: "Written before. ", attributes: [.font: NSFont(name: "Helvetica", size: 18)!])
    try! a.rtf(from: NSRange(location: 0, length: a.length), documentAttributes: [:])!.write(to: URL(fileURLWithPath: dir + "/rich.rtf")); mine = open("/System/Applications/TextEdit.app", dir + "/rich.rtf")
case "terminal", "silent":
    let f = dir + "/\(what).command"
    try! "#!/bin/sh\nclear\n\(what == "silent" ? "stty -echo\n" : "")exec cat\n".write(toFile: f, atomically: true, encoding: .utf8); chmod(f, 0o755); mine = open("/System/Applications/Utilities/Terminal.app", f)
case "secure":
    NSApplication.shared.setActivationPolicy(.regular)
    let w = NSWindow(contentRect: NSRect(x: 300, y: 300, width: 400, height: 80), styleMask: [.titled], backing: .buffered, defer: false), f = NSSecureTextField(frame: NSRect(x: 20, y: 25, width: 360, height: 28))
    w.contentView!.addSubview(f); w.makeKeyAndOrderFront(nil); w.makeFirstResponder(f); NSApp.activate(ignoringOtherApps: true); window = w
default: exit(2)
}
let pid = mine?.processIdentifier ?? getpid()
run(2.5)
func check() { if locked() { stop("the screen was locked") }; if NSWorkspace.shared.frontmostApplication?.processIdentifier != pid { stop("another app is in front") } }
check()
func field() -> AXUIElement? { AX.get(AXUIElementCreateApplication(pid), kAXFocusedUIElementAttribute).map { $0 as! AXUIElement } }
let input = Input(logPath: nil, clipboard: nil)
var typing = ScreenTyping(), reports = 0, okays = 0, guessed: [UInt32: (Double, Double)] = [:]
input.caret = Caret { r, _ in
    var r = r; r.behind = [255, 255, 255]; r.ink = [0, 0, 0]
    let now = Stamps.now(); var m = Data([UInt8(ascii: "c")]); for s in stride(from: 56, through: 0, by: -8) { m.append(UInt8(now >> UInt64(s) & 255)) }
    let c = ScreenCaret(message: m + [0, 0, 0, 0] + (try! JSONEncoder().encode(r)))!
    DispatchQueue.main.asyncAfter(deadline: .now() + away / 2) { reports += 1; if c.ok { okays += 1 }; typing.take(c, now: ProcessInfo.processInfo.systemUptime); note() }
}
func note() { for l in typing.letters where guessed[l.number] == nil { guessed[l.number] = (l.x, l.width) } }
run(0.4)
func say(_ when: String) {
    let app = AXUIElementCreateApplication(pid), f = field()
    print(" ", when, "| front", NSWorkspace.shared.frontmostApplication?.localizedName ?? "-", "| field", f.map { AX.get($0, kAXRoleAttribute) as? String ?? "?" } ?? "none", "chars", f.flatMap { AX.get($0, kAXNumberOfCharactersAttribute) as? Int } ?? -1, "| windows", (AX.get(app, kAXWindowsAttribute) as? [AXUIElement] ?? []).map { "\(AX.get($0, kAXSubroleAttribute) as? String ?? "?")" })
}
if what == "rich", CommandLine.arguments.count > 3 { check(); input.handle(try! JSONSerialization.data(withJSONObject: ["key": ["key": "NAMED_KEY_DOWN", "command": true]])); run(0.5) } // to the end
say("before")
let text = (ProcessInfo.processInfo.environment["TEXT"]?.components(separatedBy: "|")) ?? "hello world, typing far away 123".map { String($0) }, start = field().flatMap { AX.range(AX.get($0, kAXSelectedTextRangeAttribute))?.location } ?? 0
for (i, ch) in text.enumerated() {
    let n = UInt32(i + 1)
    typing.typed(ch, number: n, now: ProcessInfo.processInfo.systemUptime); note()
    DispatchQueue.main.asyncAfter(deadline: .now() + away / 2) { check(); input.handle(try! JSONSerialization.data(withJSONObject: ["text": ["text": ch], "number": n])) }
    run(0.13)
}
run(1.2)
say("after")
var exact = 0, near = 0, off: [String] = []
if let f = field(), what != "silent", what != "secure" {
    for (n, g) in guessed.sorted(by: { $0.key < $1.key }) {
        var r = CFRange(location: start + text[..<(Int(n) - 1)].joined().utf16.count, length: 1)
        guard let b = AX.rect(AX.ask(f, kAXBoundsForRangeParameterizedAttribute, AXValueCreate(.cfRange, &r)!)) else { continue }
        let d = abs(b.minX - g.0)
        if d < 0.5 { exact += 1 } else if d < 2 { near += 1 } else { off.append("\(n):\(String(format: "%.1f", g.0))/\(String(format: "%.1f", b.minX))") }
    }
}
print(what, "letters", text.count, "reports", reports, "of them ok", okays, "drawn ahead", guessed.count, "exact", exact, "within 2 pt", near, "off", off)
if what != "secure" { let t = Date(), w = Words.front(); print(what, "words", w.count, "in", Int(Date().timeIntervalSince(t) * 1000), "ms:", w.map(\.text).filter { $0.lowercased().contains("hello") }.prefix(1)) }
if what == "terminal" || what == "silent" { mine?.forceTerminate() } else { mine?.forceTerminate() }
front?.activate()
