import Foundation
import Testing
@testable import HermeshSessions

// The cases her-client runs too (packages/her-client/testdata/file-refs.json): the Mac and the
// iPhone read a reply's files, and open them, the same way.
private let shared: [String: Any] = {
    let url = URL(fileURLWithPath: #filePath).deletingLastPathComponent().appendingPathComponent("../../../her-client/testdata/file-refs.json")
    return try! JSONSerialization.jsonObject(with: Data(contentsOf: url)) as! [String: Any]
}()

private func ref(_ any: Any?) -> FileRef? {
    guard let d = any as? [String: Any] else { return nil }
    return FileRef(path: d["path"] as! String, line: d["line"] as? Int, endLine: d["endLine"] as? Int)
}

@Test func linksAreFilesWithTheirLinesAsTheMacReadsThem() {
    for c in shared["links"] as! [[String: Any]] {
        let href = c["href"] as! String
        #expect(fileOfLink(href, windows: c["windows"] as? Bool ?? false) == ref(c["ref"]), "\(href)")
    }
}

@Test func inlineCodeIsAFileOnlyWhenPlainlyAPath() {
    for c in shared["code"] as! [[String: Any]] {
        let text = c["text"] as! String
        #expect(fileOfCode(text) == ref(c["ref"]), "\(text)")
    }
}

@Test func aFileShowsAndOpensByItsName() {
    for (name, view) in shared["views"] as! [String: String] {
        #expect(fileView(name).rawValue == view, "\(name)")
    }
    for c in shared["opens"] as! [[String: Any]] {
        let path = c["path"] as! String
        #expect(fileOpens(path, line: c["line"] as? Int).rawValue == c["to"] as! String, "\(path)")
    }
    for c in shared["images"] as! [[String: Any]] {
        let href = c["href"] as! String
        #expect(sessionImageRef(href) == c["path"] as? String, "\(href)")
    }
    for c in shared["sameImage"] as! [[String: Any]] {
        let a = c["a"] as! String, b = c["b"] as! String
        #expect(sameImagePath(a, b) == (c["same"] as! Bool), "\(a) vs \(b)")
    }
    for c in shared["pageTitle"] as! [[String: Any]] {
        let path = c["path"] as! String
        let title = c["title"] as? String
        #expect(pageTabTitle(path, pageTitle: title) == c["label"] as! String, "\(path) (\(title ?? "nil"))")
    }
    for c in shared["appearances"] as! [[String: Any]] {
        let name = c["name"] as! String
        let dir = c["dir"] as! Bool
        let got = fileAppearance(name, dir: dir)
        #expect(got.glyph.rawValue == c["glyph"] as! String, "\(name) glyph")
        #expect(got.tone.rawValue == c["tone"] as! String, "\(name) tone")
        #expect(got.dimmed == c["dimmed"] as! Bool, "\(name) dimmed")
    }
    for c in shared["nameParts"] as! [[String: Any]] {
        let name = c["name"] as! String
        let dir = c["dir"] as! Bool
        let got = splitFileName(name, dir: dir)
        #expect(got == FileNameParts(stem: c["stem"] as! String, sub: c["sub"] as! String, ext: c["ext"] as! String), "\(name)")
        #expect(got.stem + got.sub + got.ext == name, "\(name) roundtrip")
    }
}

@Test func resolveDocPathResolvesRelativePathsInsideMarkdownDocuments() {
    #expect(resolveDocPath("", "imgs/a.png") == "imgs/a.png")
    #expect(resolveDocPath("docs/guide", "./shot.png") == "docs/guide/shot.png")
    #expect(resolveDocPath("docs/guide", "../assets/a.png") == "docs/assets/a.png")
    #expect(resolveDocPath("/Users/me/.gemini/antigravity-cli/brain/123", "dark.png") == "/Users/me/.gemini/antigravity-cli/brain/123/dark.png")
    #expect(resolveDocPath("/Users/me/docs", "../../etc/a.png") == "/Users/etc/a.png")
    #expect(resolveDocPath("/Users/me/docs", "../../../etc/a.png") == "/etc/a.png")
    #expect(resolveDocPath("docs/guide", "/tmp/shot.png") == "/tmp/shot.png")
    #expect(resolveDocPath("/Users/me/docs", "~/shot.png") == "~/shot.png")
}

@Test func explicitReplyDeliverablesAndLabelsMatchMacRules() {
    let reply = [
        "方案文档 [network_proxy_technical_spec.md](file:///Users/me/work/docs/network_proxy_technical_spec.md) 与原型 [network-proxy-settings-demo.html](docs/network-proxy-settings-demo.html) 已生成。",
        "顺手同步了 `AGENTS.md`、[README.zh-CN.md](README.zh-CN.md)、内置提示词 [bot.md](her/crates/her-core/src/prompts/bot.md)、未改动的背景规范 [windows.md](docs/windows.md) 与 [SessionView.swift](apps/ios/SessionView.swift#L873)，截图 ![预览](docs/shot.png) 如下。",
        "另外导出了 `docs/extra-demo.html` 和未改动的 `docs/untouched.html`。",
        "```markdown",
        "[ignored.html](docs/ignored.html)",
        "```",
    ].joined(separator: "\n")
    let got = scanReplyDeliverables(reply, changedPaths: [
        "docs/network_proxy_technical_spec.md",
        "docs/network-proxy-settings-demo.html",
        "AGENTS.md",
        "README.zh-CN.md",
        "her/crates/her-core/src/prompts/bot.md",
        "docs/extra-demo.html",
    ])
    #expect(got == [
        ReplyDeliverable(path: "/Users/me/work/docs/network_proxy_technical_spec.md", kind: .md),
        ReplyDeliverable(path: "docs/network-proxy-settings-demo.html", kind: .html),
        ReplyDeliverable(path: "docs/extra-demo.html", kind: .html),
    ])
    let htmlTitled = deliverableLabel("docs/network-proxy-settings-demo.html", resolvedTitle: "Agent 提供方设置重设计 Demo")
    #expect(htmlTitled.text == "Agent 提供方设置重设计 Demo" && !htmlTitled.mono)
    let htmlUntitled = deliverableLabel("docs/network-proxy-settings-demo.html", resolvedTitle: "")
    #expect(htmlUntitled.text == "network-proxy-settings-demo.html" && htmlUntitled.mono)
    let mdLabel = deliverableLabel("docs/network_proxy_technical_spec.md", resolvedTitle: "Ignored")
    #expect(mdLabel.text == "network_proxy_technical_spec.md" && mdLabel.mono)
}
