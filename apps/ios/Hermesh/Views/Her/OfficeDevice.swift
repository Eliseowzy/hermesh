import CryptoKit
import Foundation
import HermeshHer
import HermeshOffice

/// Isolate parsing, calculation and rendering from the UI.
actor OfficeDevice {
    static let shared = OfficeDevice()

    func preview(_ source: Data, _ request: JSON) throws -> JSON {
        let data = request.data()
        return try source.withUnsafeBytes { src in
            try data.withUnsafeBytes { req in
                guard let result = hermesh_office_preview(src.bindMemory(to: UInt8.self).baseAddress, src.count,
                                                          req.bindMemory(to: UInt8.self).baseAddress, req.count)
                else { throw URLError(.cannotDecodeContentData) }
                defer { hermesh_office_free(result) }
                let response = try JSON.parse(Data(bytes: result, count: strlen(result)))
                if let error = response["error"].string {
                    throw NSError(domain: "Office", code: 1, userInfo: [NSLocalizedDescriptionKey: error])
                }
                return response
            }
        }
    }

    func exportWorkbook(_ copy: JSON) throws -> Data {
        try export(copy, ["format": "export_xlsx", "edits": copy["branch"]["edits"]], field: "xlsx")
    }

    func exportDocument(_ copy: JSON, docx: Bool) throws -> Data {
        try export(copy, ["format": "export_document", "docx": .bool(docx), "state": copy["state"]], field: "document")
    }

    private func export(_ copy: JSON, _ request: JSON, field: String) throws -> Data {
        guard let data = Data(base64Encoded: copy["source"].string ?? "") else { throw CocoaError(.fileReadCorruptFile) }
        let response = try preview(data, request)
        guard let base64 = response[field].string, let bytes = Data(base64Encoded: base64) else {
            throw CocoaError(.fileWriteUnknown)
        }
        return bytes
    }

    func replace(_ key: [String], in opened: JSON, docx: Bool, find: String, text: String) throws -> JSON {
        guard let data = Data(base64Encoded: opened["source"].string ?? ""), var draft = opened.object else {
            throw CocoaError(.fileReadCorruptFile)
        }
        let request: JSON = ["format": "replace", "docx": .bool(docx), "state": opened["state"], "base": opened["base"],
                             "client": .number(Double(UInt64.random(in: 2..<1_000_000_000_000_000))), "find": .string(find), "text": .string(text)]
        let result = try preview(data, request)
        for field in ["state", "update", "base", "state_vector"] {
            guard result[field].string != nil else { throw CocoaError(.fileReadCorruptFile) }
            draft[field] = result[field]
        }
        try write(key, previous: opened["update"].string == nil ? nil : opened, next: .object(draft))
        return .object(draft)
    }

    private func location(_ key: [String]) -> URL {
        let hash = SHA256.hash(data: JSON.array(key.map(JSON.string)).data()).map { String(format: "%02x", $0) }.joined()
        return URL.applicationSupportDirectory.appending(path: "office-drafts").appending(path: hash)
    }

    func read(_ key: [String]) throws -> JSON? {
        let file = location(key)
        guard FileManager.default.fileExists(atPath: file.path) else { return nil }
        let value = try JSON.parse(Data(contentsOf: file))
        let valid = key.first == "text" && key.count == 4
            ? ["epoch", "state", "update", "base", "state_vector"].allSatisfy { value[$0].string != nil }
            : value["branch"]["batch_id"].string != nil && value["branch"]["edits"].array != nil
        guard valid, value["source"].string != nil else { throw CocoaError(.fileReadCorruptFile) }
        return value
    }

    func write(_ key: [String], previous: JSON?, next: JSON?) throws {
        guard try read(key) == previous else { throw CocoaError(.fileWriteFileExists) }
        let file = location(key)
        guard let next else { try FileManager.default.removeItem(at: file); return }
        var dir = file.deletingLastPathComponent()
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try dir.setResourceValues(values)
        try next.data().write(to: file, options: [.atomic, .completeFileProtection])
    }
}
