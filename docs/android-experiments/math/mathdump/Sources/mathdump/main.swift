// Baseline: what the iOS app shows — SwiftMath 1.7.3, Latin Modern, same label modes — rendered to PNG.
import AppKit
import Foundation
import SwiftMath
struct F: Decodable { let tex: String; let display: Bool }
let list = try! JSONDecoder().decode([F].self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
let outDir = CommandLine.arguments[2]; let size = CGFloat(Double(CommandLine.arguments[3])!)
var rows: [[String: Any]] = []
for (i, f) in list.enumerated() {
    let img = MTMathImage(latex: f.tex, fontSize: size, textColor: .black, labelMode: f.display ? .display : .text)
    let (err, image) = img.asImage()
    var row: [String: Any] = ["i": i, "ok": err == nil && image != nil]
    if let err { row["err"] = err.localizedDescription }
    if let image, let tiff = image.tiffRepresentation, let rep = NSBitmapImageRep(data: tiff), let png = rep.representation(using: .png, properties: [:]) {
        try! png.write(to: URL(fileURLWithPath: "\(outDir)/\(i).png")); row["w"] = image.size.width; row["h"] = image.size.height; row["px"] = [rep.pixelsWide, rep.pixelsHigh]
    }
    rows.append(row)
}
try! JSONSerialization.data(withJSONObject: rows).write(to: URL(fileURLWithPath: "\(outDir)/result.json"))
print("SwiftMath ok", rows.filter { $0["ok"] as! Bool }.count, "of", rows.count)
