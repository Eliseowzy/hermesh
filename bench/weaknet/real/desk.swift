import AppKit
/// desk <TextEdit's process> <Terminal's> <start, seconds since 1970>: works in TextEdit through the accessibility interface (no
/// keyboard, no mouse), and prints when it did what.
let a = CommandLine.arguments, edit = AXUIElementCreateApplication(pid_t(a[1])!), term = AXUIElementCreateApplication(pid_t(a[2])!), t0 = Double(a[3])!
func get(_ e: AXUIElement, _ k: String) -> AnyObject? { var v: AnyObject?; AXUIElementCopyAttributeValue(e, k as CFString, &v); return v }
func kids(_ e: AXUIElement) -> [AXUIElement] { get(e, "AXChildren") as? [AXUIElement] ?? [] }
func find(_ e: AXUIElement, _ ok: (AXUIElement) -> Bool) -> AXUIElement? { if ok(e) { return e }; for k in kids(e) { if let f = find(k, ok) { return f } }; return nil }
func place(_ w: AXUIElement, _ x: Double, _ y: Double) { var p = CGPoint(x: x, y: y); AXUIElementSetAttributeValue(w, "AXPosition" as CFString, AXValueCreate(.cgPoint, &p)!) }
func front(_ p: AXUIElement) { AXUIElementSetAttributeValue(p, "AXFrontmost" as CFString, kCFBooleanTrue) }
func at(_ t: Double) { Thread.sleep(until: Date(timeIntervalSince1970: t0 + t)) }
func mark(_ n: String) { print("{\"name\":\"\(n)\",\"at\":\(Date().timeIntervalSince1970)}"); fflush(stdout) }
func press(_ e: AXUIElement) { Thread.detachNewThread { AXUIElementPerformAction(e, "AXPress" as CFString) } }

let window = (get(edit, "AXWindows") as! [AXUIElement])[0], text = find(window) { get($0, "AXRole") as? String == "AXTextArea" }!
let bar = get(edit, "AXMenuBar") as! AXUIElement, menus = kids(bar), format = menus[4]
let panel = find(menus[2]) { get($0, "AXMenuItemCmdChar") as? String == "P" && get($0, "AXMenuItemCmdModifiers") as? Int == 2 }!
AXUIElementSetAttributeValue(text, "AXValue" as CFString, ("\n\n" + (try! String(contentsOfFile: a[4], encoding: .utf8))) as CFString)
var size = CGSize(width: 900, height: 700); AXUIElementSetAttributeValue(window, "AXSize" as CFString, AXValueCreate(.cgSize, &size)!)
place(window, 0, 40); front(edit)
var top = CFRange(location: 0, length: 0); AXUIElementSetAttributeValue(text, "AXSelectedTextRange" as CFString, AXValueCreate(.cfRange, &top)!)
// The document's properties, once, to put them where the phone looks.
AXUIElementPerformAction(panel, "AXPress" as CFString); Thread.sleep(forTimeInterval: 1)
if let p = (get(edit, "AXWindows") as! [AXUIElement]).first(where: { !CFEqual($0, window) }) { place(p, 300, 150) } else { print("no panel"); exit(1) }
AXUIElementPerformAction(panel, "AXPress" as CFString)
at(0); mark("open")
for (i, c) in "Weak network notes 弱网下的远程桌面".enumerated() {
    at(4 + Double(i) * 0.15); mark(c == " " ? "space" : "key"); AXUIElementSetAttributeValue(text, "AXSelectedText" as CFString, String(c) as CFString)
}
at(9.5); mark("menu"); press(format)
at(11.5); mark("menu gone"); if let m = kids(format).first { AXUIElementPerformAction(m, "AXCancel" as CFString) }
at(12.5); mark("dialog"); press(panel)
at(14.5); mark("dialog gone"); press(panel)
at(15.5); mark("moving")
for i in 1 ... 120 { at(15.5 + Double(i) / 60); let d = Double(i) / 120; place(window, d * 420, 40 + d * 180) }
mark("dropped")
at(19.5); mark("window"); front(term)
at(22); mark("window back"); front(edit)
at(25); mark("end")
