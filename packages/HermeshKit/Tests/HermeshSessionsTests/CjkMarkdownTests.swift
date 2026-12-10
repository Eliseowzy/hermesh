import Testing
@testable import HermeshSessions

@Test func cjkFlankMarksBracketCjkPunctuationAdjacentDelimiters() {
    let shot = "指出你在点金构建的**“独立冻结回放环境 + 确定性代码 Grader（`numeric_grounding`、`tool_protocol`、`side_effect_state`）”本质上就是一个生产级 Verifiable Reward RL 环境（Gym）**!"
    let marked = insertCjkFlankMarks(shot)
    #expect(marked.contains("的\u{E002}\u{200A}**“"))
    // Inline code and closing `）**!` (already right-flanking) are not touched.
    #expect(marked.contains("`numeric_grounding`"))
    #expect(marked.hasSuffix("环境（Gym）**!"))
    #expect(stripCjkFlankMarks(marked) == shot)

    let symmetric = "的**（括号）**和**「引号」**结束，v2**（推荐）**版本，的**`code`**的，的*“斜体”*的，的~~“删除”~~的。"
    let symMarked = insertCjkFlankMarks(symmetric)
    #expect(symMarked.contains("的\u{E002}\u{200A}**（"))
    #expect(symMarked.contains("）**\u{200A}\u{E002}和"))
    #expect(symMarked.contains("v2\u{E002}\u{200A}**（"))
    #expect(symMarked.contains("的\u{E002}\u{200A}**`code`**\u{200A}\u{E002}的"))
    #expect(symMarked.contains("的\u{E002}\u{200A}*“斜体”*\u{200A}\u{E002}的"))
    #expect(symMarked.contains("的\u{E002}\u{200A}~~“删除”~~\u{200A}\u{E002}的"))
    #expect(stripCjkFlankMarks(symMarked) == symmetric)
}

@Test func cjkFlankMarksSkipCodeLinksAndPlainAscii() {
    let untouched = [
        "foo_bar_baz and a*\"b\"* and ** spaced **",
        "约 ~100~ 保持原文",
        "`的**“代码内”**的`",
        "```md\n的**“代码块”**的\n```",
        "[链接](https://example.com/的**“url”**的)",
        "转义 \\*\\*“不加粗”\\*\\*的",
    ]
    for sample in untouched {
        #expect(insertCjkFlankMarks(sample) == sample, "unexpected change for: \(sample)")
    }
}
