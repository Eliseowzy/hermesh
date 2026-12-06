import Testing
@testable import HermeshSessions

@Test func splitBlocksCutsAtBlankLinesBeforeUnindentedText() {
    #expect(splitBlocks("## Title\n\nOne\ntwo\n\n- a\n- b") == ["## Title\n", "One\ntwo\n", "- a\n- b"])
    #expect(splitBlocks("- item\n\n  more of it\n\nNext") == ["- item\n\n  more of it\n", "Next"])
}

@Test func splitBlocksNeverCutsInsideACodeFence() {
    #expect(splitBlocks("```go\na\n\nb\n```\n\nAfter") == ["```go\na\n\nb\n```\n", "After"])
    #expect(splitBlocks("Text\n\n~~~\na\n\nb") == ["Text\n", "~~~\na\n\nb"])
}

@Test func splitBlocksPutBackTogetherAsTheyWere() {
    let text = "A\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n```\nx\n\ny\n```\n\n1. one\n\n2. two"
    #expect(splitBlocks(text).joined(separator: "\n") == text)
}

@Test func withoutOpenTableHoldsATableBackUntilItsDelimiterRow() {
    #expect(withoutOpenTable("Results:\n| a | b |") == "Results:")
    #expect(withoutOpenTable("| a | b |\n|---|") == "")
    #expect(withoutOpenTable("| a | b |\n|---|:--:|") == "| a | b |\n|---|:--:|")
    #expect(withoutOpenTable("| a | b |\n|---|---|\n| 1 |") == "| a | b |\n|---|---|\n| 1 |")
    #expect(withoutOpenTable("No table | here") == "No table | here")
}

@Test func closingOpenMarksClosesWhatIsStillOpen() {
    #expect(closingOpenMarks("Some **bold") == "Some **bold**")
    #expect(closingOpenMarks("Run `go te") == "Run `go te`")
    #expect(closingOpenMarks("an *aside") == "an *aside*")
    #expect(closingOpenMarks("**bold *both") == "**bold *both***")
    #expect(closingOpenMarks("~~gone") == "~~gone~~")
    #expect(closingOpenMarks("See [the docs](https://exa") == "See the docs")
    #expect(closingOpenMarks("See [the do") == "See the do")
}

@Test func closingOpenMarksLeavesFinishedTextAlone() {
    #expect(closingOpenMarks("* one\n* two **done**") == "* one\n* two **done**")
    #expect(closingOpenMarks("`a*b` and \\*") == "`a*b` and \\*")
    #expect(closingOpenMarks("See [the docs](https://example.com) now") == "See [the docs](https://example.com) now")
    #expect(closingOpenMarks("```go\nfmt.Println(\"**\")") == "```go\nfmt.Println(\"**\")")
}

@Test func nextStreamRowEndReleasesFullRowsAndProtectsInlineSyntax() {
    let multi = "## 标题\n\n第一行\n第二行"
    let first = nextStreamRowEnd(multi, from: multi.startIndex, flushTail: false)!
    #expect(String(multi[..<first]) == "## 标题\n")
    let second = nextStreamRowEnd(multi, from: first, flushTail: false)!
    #expect(String(multi[first..<second]) == "\n第一行\n")

    let short = "还没攒够一整排"
    #expect(nextStreamRowEnd(short, from: short.startIndex, flushTail: false) == nil)
    #expect(nextStreamRowEnd(short, from: short.startIndex, flushTail: true) == short.endIndex)

    let prose = "这是一整排在手机宽度下已经超过二十八个汉字的流式输出测试内容，用来确认按整排蓄水切分时不会截断行内代码。"
    let cut = nextStreamRowEnd(prose, from: prose.startIndex, flushTail: false)!
    #expect(prose.distance(from: prose.startIndex, to: cut) >= 22)
    #expect(cut < prose.endIndex)
}

@Test func unwrapCarouselsMergesPureImageSlidesAndSeparatesMixedSlides() {
    let pure = "Before\n\n````carousel\n![Dark](/tmp/dark.png)\n<!-- slide -->\n![Light](/tmp/light.png)\n````\n\nAfter"
    #expect(unwrapCarousels(pure) == "Before\n\n![Dark](/tmp/dark.png)\n![Light](/tmp/light.png)\n\nAfter")

    let mixed = "````carousel\n![Shot](/tmp/a.png)\n<!-- slide -->\n```python\nprint('<!-- slide -->')\n```\n````"
    #expect(unwrapCarousels(mixed) == "![Shot](/tmp/a.png)\n\n---\n\n```python\nprint('<!-- slide -->')\n```")

    let quoted = "`````markdown\n````carousel\n![Literal](/tmp/a.png)\n````\n`````"
    #expect(unwrapCarousels(quoted) == quoted)

    let streaming = "````carousel\n![One](/tmp/1.png)\n<!-- slide -->\n![Two](/tmp/2.png)"
    #expect(unwrapCarousels(streaming) == "![One](/tmp/1.png)\n![Two](/tmp/2.png)")

    let spaced = "See ![shot](/Users/me/Library/Application Support/Hermesh/shot.png) and `[raw](/Application Support/x.png)`"
    #expect(unwrapCarousels(spaced) == "See ![shot](/Users/me/Library/Application%20Support/Hermesh/shot.png) and `[raw](/Application Support/x.png)`")

    let nested = "````carousel\n![方案 A [推荐 1]](/Users/me/Library/Application Support/demo (1).png)\n<!-- slide -->\n![方案 B [推荐 2]](/tmp/demo (2).png)\n````"
    #expect(unwrapCarousels(nested) == "![方案 A [推荐 1]](/Users/me/Library/Application%20Support/demo%20(1).png)\n![方案 B [推荐 2]](/tmp/demo%20(2).png)")

    #expect(shortImageTag("0 · 现状对照：桌面端双黑砖碰撞", fileName: "demo.png") == "现状对照")
    #expect(shortImageTag("方案 A（默认收起 · 推荐 1）：连体抽屉托盘", fileName: "demo-a.png") == "方案 A")
    #expect(shortImageTag("方案一 [默认收起]：连体抽屉托盘", fileName: "stage_1.png") == "方案一 [默认收起]")
    #expect(shortImageTag("stage_1.png", fileName: "stage_1.png") == "")

    #expect(isTallStageImage(width: 1206, height: 2622) == true)
    #expect(isTallStageImage(width: 1000, height: 1000) == true)
    #expect(isTallStageImage(width: 2544, height: 1390) == false)
    #expect(isTallStageImage(width: 0, height: 200) == false)

    #expect(isUltraLongImage(width: 750, height: 3150) == true)
    #expect(isUltraLongImage(width: 1206, height: 2622) == false)
    #expect(isUltraLongImage(width: 2544, height: 1390) == false)
}

@Test func gfmHTMLClassificationAndStreamingPreserveGenericsAndRenderSemantics() {
    #expect(parseInlineHTML("<br>") == .lineBreak)
    #expect(parseInlineHTML("<br/>") == .lineBreak)
    #expect(parseInlineHTML("<BR />") == .lineBreak)
    #expect(parseInlineHTML("<!-- hidden comment -->") == .comment)
    #expect(parseInlineHTML("<kbd>") == .styleOpen(.kbd, href: nil))
    #expect(parseInlineHTML("</kbd>") == .styleClose(.kbd))
    #expect(parseInlineHTML("<sub>") == .styleOpen(.subscriptTag, href: nil))
    #expect(parseInlineHTML("<sup>") == .styleOpen(.superscript, href: nil))
    #expect(parseInlineHTML("<mark>") == .styleOpen(.mark, href: nil))
    #expect(parseInlineHTML("<u>") == .styleOpen(.underline, href: nil))
    #expect(parseInlineHTML(#"<a href="https://hermesh.io">"#) == .styleOpen(.link, href: "https://hermesh.io"))
    #expect(parseInlineHTML("<script>") == .ignoredKnownTag)
    #expect(parseInlineHTML("<User>") == .literal("<User>"))
    #expect(parseInlineHTML("<branch-name>") == .literal("<branch-name>"))
    #expect(parseInlineHTML("<task>") == .literal("<task>"))

    // Multi-block <details> stays in one slice during streaming and reassembly.
    let detailsDoc = "Intro\n\n<details open>\n<summary><b>FAQ</b></summary>\n\nBody paragraph.\n\n</details>\n\nAfter"
    let blocks = splitBlocks(detailsDoc)
    #expect(blocks.count == 3)
    #expect(blocks[1].contains("<details open>") && blocks[1].contains("</details>"))
    #expect(blocks.joined(separator: "\n") == detailsDoc)

    let parsed = parseDetailsStartBlock("<details open>\n<summary><b>FAQ</b></summary>\n\nBody\n</details>")
    #expect(parsed == ParsedDetailsStart(isOpen: true, summary: "<b>FAQ</b>", body: "Body", closedInSameBlock: true))

    // Streaming hides incomplete trailing HTML tags (`<br`, `<!--`) without touching `< ` comparisons or inline code.
    #expect(closingOpenMarks("速度快<br") == "速度快")
    #expect(closingOpenMarks("Note <!-- half") == "Note ")
    #expect(closingOpenMarks("if a < b") == "if a < b")
    #expect(closingOpenMarks("`raw <br`") == "`raw <br`")

    let htmlTable = parseHTMLTableBlock("<table><tr><td><b>A</b><br>1</td><td>B</td></tr><tr><td>C</td><td>D</td></tr></table>")
    #expect(htmlTable?.head == ["<b>A</b><br>1", "B"])
    #expect(htmlTable?.rows == [["C", "D"]])
}
