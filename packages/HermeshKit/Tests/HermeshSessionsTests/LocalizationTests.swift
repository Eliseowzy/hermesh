import Foundation
import Testing
@testable import HermeshSessions

/// Every string the code looks up has its Chinese, Japanese, and Korean translations, with the same format specifiers.
@Test func everyStringHasAChineseTranslation() throws {
    let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
    func loadStrings(_ locale: String) throws -> [String: String] {
        let strings = root.appendingPathComponent("Sources/HermeshSessions/Resources/\(locale).lproj/Localizable.strings")
        return try #require(PropertyListSerialization.propertyList(from: Data(contentsOf: strings), format: nil) as? [String: String])
    }
    let zh = try loadStrings("zh-Hans")
    let ja = try loadStrings("ja")
    let ko = try loadStrings("ko")
    let de = try loadStrings("de")
    #expect(Set(ja.keys) == Set(zh.keys))
    #expect(Set(ko.keys) == Set(zh.keys))
    #expect(Set(de.keys) == Set(zh.keys))
    #expect(ja[", "] == "、")
    #expect(ko[", "] == ", ")
    #expect(de[", "] == ", ")

    let sources = try FileManager.default.contentsOfDirectory(at: root.appendingPathComponent("Sources/HermeshSessions"), includingPropertiesForKeys: nil)
        .filter { $0.pathExtension == "swift" }
    var keys: Set<String> = []
    for url in sources {
        let src = try String(contentsOf: url, encoding: .utf8)
        for m in src.matches(of: #/String\(localized: "((?:[^"\\]|\\.)*)"/#) {
            // \(…) becomes a specifier: whole numbers are %lld, anything else %@.
            var key = String(m.output.1)
            key = key.replacing(#/\\\((Int\([^)]*\)|s|m|n|m / 60|m % 60|s % 60)\)/#) { _ in "%lld" }
            key = key.replacing(#/\\\(([^()]|\([^()]*\))*\)/#) { _ in "%@" }
            keys.insert(key)
        }
    }
    #expect(keys.count > 80)
    func specifiers(_ s: String) -> [String] { s.matches(of: #/%(?:\d+\$)?(@|lld)/#).map { String($0.output.1) }.sorted() }
    for (locale, table) in [("zh-Hans", zh), ("ja", ja), ("ko", ko), ("de", de)] {
        for k in keys {
            guard let t = table[k] else { Issue.record("no \(locale) for \(k)"); continue }
            #expect(!t.isEmpty, "\(locale): \(k)")
            #expect(specifiers(t) == specifiers(k), "\(locale): \(k)")
        }
    }
}

@Test func theBundleSpeaksChinese() throws {
    func bundle(for locale: String) throws -> Bundle {
        let lang = try #require(Bundle.module.localizations.first { $0.lowercased() == locale.lowercased() })
        let path = try #require(Bundle.module.path(forResource: lang, ofType: "lproj"))
        return try #require(Bundle(path: path))
    }
    let zh = try bundle(for: "zh-Hans")
    #expect(zh.localizedString(forKey: "verb.running", value: nil, table: nil) == "正在运行")
    #expect(zh.localizedString(forKey: "Running", value: nil, table: nil) == "运行中")

    let ja = try bundle(for: "ja")
    #expect(ja.localizedString(forKey: "verb.running", value: nil, table: nil) == "実行中")
    #expect(ja.localizedString(forKey: "Running", value: nil, table: nil) == "実行中")

    let ko = try bundle(for: "ko")
    #expect(ko.localizedString(forKey: "verb.running", value: nil, table: nil) == "실행 중")
    #expect(ko.localizedString(forKey: "Running", value: nil, table: nil) == "실행 중")

    let de = try bundle(for: "de")
    #expect(de.localizedString(forKey: "verb.running", value: nil, table: nil) == "Läuft")
    #expect(de.localizedString(forKey: "Running", value: nil, table: nil) == "Läuft")
}
