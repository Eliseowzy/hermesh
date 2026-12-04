import Foundation
import Testing
@testable import HermeshSigner
import HermeshKit

/// A strings file by locale: English key → localized text.
private func strings(_ locale: String) throws -> [String: String] {
    let url = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        .appendingPathComponent("Sources/HermeshSigner/Resources/\(locale).lproj/Localizable.strings")
    return try #require(PropertyListSerialization.propertyList(from: Data(contentsOf: url), format: nil) as? [String: String])
}

private func chinese() throws -> [String: String] { try strings("zh-Hans") }

/// The format specifiers of s (%@, %lld, positional or not), sorted.
private func specifiers(_ s: String) -> [String] {
    s.matches(of: #/%(?:\d+\$)?(@|lld)/#).map { String($0.output.1) }.sorted()
}

@Test func everyStringHasAChineseTranslation() throws {
    let entries = try chinese()
    #expect(!entries.isEmpty)
    for locale in ["zh-Hans", "ja", "ko", "de"] {
        let localized = try strings(locale)
        #expect(Set(localized.keys) == Set(entries.keys), "\(locale)")
        for (key, text) in localized {
            #expect(!text.isEmpty, "\(locale): \(key)")
            #expect(specifiers(text) == specifiers(key), "\(locale): \(key)")
        }
    }
}

private func localizedBundle(_ parent: Bundle, _ locale: String) throws -> Bundle {
    let lang = try #require(parent.localizations.first { $0.lowercased() == locale.lowercased() })
    let path = try #require(parent.path(forResource: lang, ofType: "lproj"))
    return try #require(Bundle(path: path))
}

@Test func theBundleHasTheChineseStrings() throws {
    // Its folder is zh-Hans.lproj, or zh-hans.lproj from SwiftPM's older build system; Foundation takes either.
    let zh = try localizedBundle(.signer, "zh-Hans")
    #expect(zh.localizedString(forKey: "Deny", value: nil, table: nil) == "拒绝")
    let ja = try localizedBundle(.signer, "ja")
    #expect(ja.localizedString(forKey: "Deny", value: nil, table: nil) == "拒否")
    let ko = try localizedBundle(.signer, "ko")
    #expect(ko.localizedString(forKey: "Deny", value: nil, table: nil) == "거부")
    let de = try localizedBundle(.signer, "de")
    #expect(de.localizedString(forKey: "Deny", value: nil, table: nil) == "Ablehnen")

    // The cards' text comes from HermeshKit's bundle, which the signer app carries too.
    let kit = HermeshKitResources.bundle
    let kitZh = try localizedBundle(kit, "zh-Hans")
    #expect(String(format: kitZh.localizedString(forKey: "Add project “%@” to %@", value: nil, table: nil), "demo", "环境「box」") == "在环境「box」上添加项目「demo」")
    let kitJa = try localizedBundle(kit, "ja")
    #expect(String(format: kitJa.localizedString(forKey: "Add project “%@” to %@", value: nil, table: nil), "demo", "環境「box」") == "環境「box」にプロジェクト「demo」を追加")
    let kitKo = try localizedBundle(kit, "ko")
    #expect(String(format: kitKo.localizedString(forKey: "Add project “%@” to %@", value: nil, table: nil), "demo", "환경 ‘box’") == "환경 ‘box’에 프로젝트 ‘demo’ 추가")
    let kitDe = try localizedBundle(kit, "de")
    #expect(String(format: kitDe.localizedString(forKey: "Add project “%@” to %@", value: nil, table: nil), "demo", "Umgebung „box“") == "Projekt „demo“ zu Umgebung „box“ hinzufügen")
}
