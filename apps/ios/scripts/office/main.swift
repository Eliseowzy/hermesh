import Foundation
import HermeshOffice

func render(_ file: String, _ params: [String: Any]) throws -> [String: Any] {
    let source = try Data(contentsOf: URL(fileURLWithPath: file))
    let request = try JSONSerialization.data(withJSONObject: params)
    return try source.withUnsafeBytes { doc in
        try request.withUnsafeBytes { req in
            guard let response = hermesh_office_preview(doc.bindMemory(to: UInt8.self).baseAddress, source.count,
                                                        req.bindMemory(to: UInt8.self).baseAddress, request.count)
            else { throw URLError(.cannotDecodeContentData) }
            defer { hermesh_office_free(response) }
            let data = Data(bytes: response, count: strlen(response))
            let result = try JSONSerialization.jsonObject(with: data) as! [String: Any]
            if let error = result["error"] { fatalError("\(error)") }
            return result
        }
    }
}

let dir = CommandLine.arguments[1]
let edits: [[String: Any]] = [
    ["op": "input", "sheet": "Model", "cell": "B3", "input": "offline"],
    ["op": "structure", "change": ["kind": "insert_rows", "sheet": "Model", "at": 2, "count": 1]]
]
let grid = try render(dir + "/her-sheet/tests/fixtures/structure_model.xlsx",
                      ["format": "xlsx", "range": "A1:B5", "sheet": "Model", "edits": edits])
let cells = grid["cells"] as! [[String: Any]]
precondition(cells.contains { ($0["cell"] as? String) == "B4" && ($0["text"] as? String) == "offline" })
let exported = try render(dir + "/her-sheet/tests/fixtures/structure_model.xlsx", ["format": "export_xlsx", "edits": edits])
let saved = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString + ".xlsx")
try Data(base64Encoded: exported["xlsx"] as! String)!.write(to: saved, options: .withoutOverwriting)
defer { try? FileManager.default.removeItem(at: saved) }
let recovered = try render(saved.path, ["format": "xlsx", "range": "A1:B5", "sheet": "Model", "edits": []])
precondition((recovered["cells"] as! [[String: Any]]).contains { ($0["cell"] as? String) == "B4" && ($0["text"] as? String) == "offline" })
print("XLSX moved B3 to B4 and reopened offline export")
for (file, docx, find) in [(dir + "/her-word/tests/fixtures/report.docx", true, "百分之十"),
                           (dir + "/her-slide/tests/fixtures/editor.pptx", false, "Quarterly review")] {
    let format = docx ? "docx" : "pptx"
    let opened = try render(file, ["format": "open_document", "docx": docx])
    let page = try render(file, ["format": format, "page": 1, "state": opened["state"] as! String])
    precondition((page["total"] as? Int ?? 0) > 0 && (page["png"] as? String)?.hasPrefix("iVBOR") == true)
    let result = try render(file, ["format": "replace", "docx": docx, "client": 1038,
                                   "state": opened["state"] as! String, "find": find, "text": "Recovered draft"])
    precondition(!(Data(base64Encoded: result["update"] as! String)?.isEmpty ?? true))
    let replay = try render(file, ["format": format, "page": 1, "state": result["state"] as! String])
    precondition((replay["png"] as? String)?.hasPrefix("iVBOR") == true)
    let copy = try render(file, ["format": "export_document", "docx": docx, "state": result["state"] as! String])
    let destination = FileManager.default.temporaryDirectory.appendingPathComponent(docx ? "recovered.docx" : "recovered.pptx")
    try Data(base64Encoded: copy["document"] as! String)!.write(to: destination)
    let restored = try render(destination.path, ["format": "open_document", "docx": docx])
    _ = try render(destination.path, ["format": "replace", "docx": docx, "client": 8724,
                                      "state": restored["state"] as! String, "find": "Recovered draft", "text": "Reopened"])
    print("Reopened \(destination.lastPathComponent) and located offline edit")
}
