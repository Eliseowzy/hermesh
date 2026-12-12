package io.hermesh.sessions

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import java.io.File
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull
import kotlin.test.assertTrue

class DraftTest {
    @Test fun splitBlocksCutsAtBlankLinesBeforeUnindentedText() {
        assertEquals(listOf("## Title\n", "One\ntwo\n", "- a\n- b"), splitBlocks("## Title\n\nOne\ntwo\n\n- a\n- b"))
        assertEquals(listOf("- item\n\n  more of it\n", "Next"), splitBlocks("- item\n\n  more of it\n\nNext"))
    }

    @Test fun splitBlocksNeverCutsInsideACodeFence() {
        assertEquals(listOf("```go\na\n\nb\n```\n", "After"), splitBlocks("```go\na\n\nb\n```\n\nAfter"))
        assertEquals(listOf("Text\n", "~~~\na\n\nb"), splitBlocks("Text\n\n~~~\na\n\nb"))
    }

    @Test fun splitBlocksPutBackTogetherAsTheyWere() {
        val text = "A\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n```\nx\n\ny\n```\n\n1. one\n\n2. two"
        assertEquals(text, splitBlocks(text).joinToString("\n"))
    }

    @Test fun withoutOpenTableHoldsATableBackUntilItsDelimiterRow() {
        assertEquals("Results:", withoutOpenTable("Results:\n| a | b |"))
        assertEquals("", withoutOpenTable("| a | b |\n|---|"))
        assertEquals("| a | b |\n|---|:--:|", withoutOpenTable("| a | b |\n|---|:--:|"))
        assertEquals("| a | b |\n|---|---|\n| 1 |", withoutOpenTable("| a | b |\n|---|---|\n| 1 |"))
        assertEquals("No table | here", withoutOpenTable("No table | here"))
    }

    @Test fun closingOpenMarksClosesWhatIsStillOpen() {
        assertEquals("Some **bold**", closingOpenMarks("Some **bold"))
        assertEquals("Run `go te`", closingOpenMarks("Run `go te"))
        assertEquals("an *aside*", closingOpenMarks("an *aside"))
        assertEquals("**bold *both***", closingOpenMarks("**bold *both"))
        assertEquals("~~gone~~", closingOpenMarks("~~gone"))
        assertEquals("See the docs", closingOpenMarks("See [the docs](https://exa"))
        assertEquals("See the do", closingOpenMarks("See [the do"))
    }

    @Test fun closingOpenMarksLeavesFinishedTextAlone() {
        for (s in listOf("* one\n* two **done**", "`a*b` and \\*", "See [the docs](https://example.com) now", "```go\nfmt.Println(\"**\")")) {
            assertEquals(s, closingOpenMarks(s))
        }
    }

    @Test fun nextStreamRowEndReleasesFullRowsAndProtectsInlineSyntax() {
        val multi = "## 标题\n\n第一行\n第二行"
        val first = nextStreamRowEnd(multi, 0, false)!!
        assertEquals("## 标题\n", multi.substring(0, first))
        val second = nextStreamRowEnd(multi, first, false)!!
        assertEquals("\n第一行\n", multi.substring(first, second))

        val short = "还没攒够一整排"
        assertNull(nextStreamRowEnd(short, 0, false))
        assertEquals(short.length, nextStreamRowEnd(short, 0, true))

        val prose = "这是一整排在手机宽度下已经超过二十八个汉字的流式输出测试内容，用来确认按整排蓄水切分时不会截断行内代码。"
        val cut = nextStreamRowEnd(prose, 0, false)!!
        assertTrue(cut >= 22)
        assertTrue(cut < prose.length)
    }

    @Test fun unwrapCarouselsMergesPureImageSlidesAndSeparatesMixedSlides() {
        val pure = "Before\n\n````carousel\n![Dark](/tmp/dark.png)\n<!-- slide -->\n![Light](/tmp/light.png)\n````\n\nAfter"
        assertEquals("Before\n\n![Dark](/tmp/dark.png)\n![Light](/tmp/light.png)\n\nAfter", unwrapCarousels(pure))
        val mixed = "````carousel\n![Shot](/tmp/a.png)\n<!-- slide -->\n```python\nprint('<!-- slide -->')\n```\n````"
        assertEquals("![Shot](/tmp/a.png)\n\n---\n\n```python\nprint('<!-- slide -->')\n```", unwrapCarousels(mixed))
        val quoted = "`````markdown\n````carousel\n![Literal](/tmp/a.png)\n````\n`````"
        assertEquals(quoted, unwrapCarousels(quoted))
        val streaming = "````carousel\n![One](/tmp/1.png)\n<!-- slide -->\n![Two](/tmp/2.png)"
        assertEquals("![One](/tmp/1.png)\n![Two](/tmp/2.png)", unwrapCarousels(streaming))
        val spaced = "See ![shot](/Users/me/Library/Application Support/Hermesh/shot.png) and `[raw](/Application Support/x.png)`"
        assertEquals("See ![shot](/Users/me/Library/Application%20Support/Hermesh/shot.png) and `[raw](/Application Support/x.png)`", unwrapCarousels(spaced))
        val nested = "````carousel\n![方案 A [推荐 1]](/Users/me/Library/Application Support/demo (1).png)\n<!-- slide -->\n![方案 B [推荐 2]](/tmp/demo (2).png)\n````"
        assertEquals("![方案 A [推荐 1]](/Users/me/Library/Application%20Support/demo%20(1).png)\n![方案 B [推荐 2]](/tmp/demo%20(2).png)", unwrapCarousels(nested))

        assertEquals("现状对照", shortImageTag("0 · 现状对照：桌面端双黑砖碰撞", "demo.png"))
        assertEquals("方案 A", shortImageTag("方案 A（默认收起 · 推荐 1）：连体抽屉托盘", "demo-a.png"))
        assertEquals("方案一 [默认收起]", shortImageTag("方案一 [默认收起]：连体抽屉托盘", "stage_1.png"))
        assertEquals("", shortImageTag("stage_1.png", "stage_1.png"))

        assertTrue(isTallStageImage(1206, 2622))
        assertTrue(isTallStageImage(1000, 1000))
        assertTrue(!isTallStageImage(2544, 1390))
        assertTrue(!isTallStageImage(0, 200))
        assertTrue(isUltraLongImage(750, 3150))
        assertTrue(!isUltraLongImage(1206, 2622))
        assertTrue(!isUltraLongImage(2544, 1390))
    }

    @Test fun gfmHtmlClassificationAndStreaming() {
        assertEquals(ParsedInlineHtml.LineBreak, parseInlineHtml("<br>"))
        assertEquals(ParsedInlineHtml.LineBreak, parseInlineHtml("<br/>"))
        assertEquals(ParsedInlineHtml.LineBreak, parseInlineHtml("<BR />"))
        assertEquals(ParsedInlineHtml.Comment, parseInlineHtml("<!-- hidden comment -->"))
        assertEquals(ParsedInlineHtml.StyleOpen(GfmInlineTag.Kbd, null), parseInlineHtml("<kbd>"))
        assertEquals(ParsedInlineHtml.StyleClose(GfmInlineTag.Kbd), parseInlineHtml("</kbd>"))
        assertEquals(ParsedInlineHtml.StyleOpen(GfmInlineTag.SubscriptTag, null), parseInlineHtml("<sub>"))
        assertEquals(ParsedInlineHtml.StyleOpen(GfmInlineTag.Superscript, null), parseInlineHtml("<sup>"))
        assertEquals(ParsedInlineHtml.StyleOpen(GfmInlineTag.Mark, null), parseInlineHtml("<mark>"))
        assertEquals(ParsedInlineHtml.StyleOpen(GfmInlineTag.Underline, null), parseInlineHtml("<u>"))
        assertEquals(ParsedInlineHtml.StyleOpen(GfmInlineTag.Link, "https://hermesh.io"), parseInlineHtml("<a href=\"https://hermesh.io\">"))
        assertEquals(ParsedInlineHtml.IgnoredKnownTag, parseInlineHtml("<script>"))
        for (lit in listOf("<User>", "<branch-name>", "<task>")) assertEquals(ParsedInlineHtml.Literal(lit), parseInlineHtml(lit))

        val detailsDoc = "Intro\n\n<details open>\n<summary><b>FAQ</b></summary>\n\nBody paragraph.\n\n</details>\n\nAfter"
        val blocks = splitBlocks(detailsDoc)
        assertEquals(3, blocks.size)
        assertTrue("<details open>" in blocks[1] && "</details>" in blocks[1])
        assertEquals(detailsDoc, blocks.joinToString("\n"))
        assertEquals(
            ParsedDetailsStart(true, "<b>FAQ</b>", "Body", true),
            parseDetailsStartBlock("<details open>\n<summary><b>FAQ</b></summary>\n\nBody\n</details>"),
        )
        assertEquals("速度快", closingOpenMarks("速度快<br"))
        assertEquals("Note ", closingOpenMarks("Note <!-- half"))
        assertEquals("if a < b", closingOpenMarks("if a < b"))
        assertEquals("`raw <br`", closingOpenMarks("`raw <br`"))

        val table = parseHtmlTableBlock("<table><tr><td><b>A</b><br>1</td><td>B</td></tr><tr><td>C</td><td>D</td></tr></table>")
        assertEquals(listOf("<b>A</b><br>1", "B"), table?.head)
        assertEquals(listOf(listOf("C", "D")), table?.rows)
    }
}

// The cases her-client runs too (packages/her-client/testdata/file-refs.json).
private val shared: JsonObject by lazy {
    var dir: File? = File("").absoluteFile
    while (dir != null && !File(dir, "packages/her-client/testdata/file-refs.json").exists()) dir = dir.parentFile
    Json.parseToJsonElement(File(dir!!, "packages/her-client/testdata/file-refs.json").readText()).jsonObject
}

private fun JsonObject.str(k: String) = this[k]!!.jsonPrimitive.content
private fun JsonObject.optStr(k: String) = (this[k] as? JsonElement)?.takeIf { it !is JsonNull }?.jsonPrimitive?.contentOrNull
private fun JsonObject.optInt(k: String) = (this[k] as? JsonElement)?.takeIf { it !is JsonNull }?.jsonPrimitive?.intOrNull
private fun JsonObject.bool(k: String) = this[k]!!.jsonPrimitive.boolean
private fun cases(k: String) = shared[k]!!.jsonArray.map { it.jsonObject }

private fun ref(e: JsonElement?): FileRef? {
    val d = e as? JsonObject ?: return null
    return FileRef(d.str("path"), d.optInt("line"), d.optInt("endLine"))
}

class FileRefsTest {
    @Test fun linksAreFilesWithTheirLinesAsTheMacReadsThem() {
        for (c in cases("links")) {
            val href = c.str("href")
            assertEquals(ref(c["ref"]), fileOfLink(href, c["windows"]?.jsonPrimitive?.booleanOrNull ?: false), href)
        }
    }

    @Test fun inlineCodeIsAFileOnlyWhenPlainlyAPath() {
        for (c in cases("code")) assertEquals(ref(c["ref"]), fileOfCode(c.str("text")), c.str("text"))
    }

    @Test fun aFileShowsAndOpensByItsName() {
        for ((name, view) in shared["views"]!!.jsonObject) assertEquals(view.jsonPrimitive.content, fileView(name).raw, name)
        for (c in cases("opens")) assertEquals(c.str("to"), fileOpens(c.str("path"), c.optInt("line")).raw, c.str("path"))
        for (c in cases("images")) assertEquals(c.optStr("path"), sessionImageRef(c.str("href")), c.str("href"))
        for (c in cases("sameImage")) assertEquals(c.bool("same"), sameImagePath(c.str("a"), c.str("b")), "${c.str("a")} vs ${c.str("b")}")
        for (c in cases("pageTitle")) assertEquals(c.str("label"), pageTabTitle(c.str("path"), c.optStr("title")), c.str("path"))
        for (c in cases("appearances")) {
            val name = c.str("name")
            val got = fileAppearance(name, c.bool("dir"))
            assertEquals(c.str("glyph"), got.glyph.raw, "$name glyph")
            assertEquals(c.str("tone"), got.tone.raw, "$name tone")
            assertEquals(c.bool("dimmed"), got.dimmed, "$name dimmed")
        }
        for (c in cases("nameParts")) {
            val name = c.str("name")
            val got = splitFileName(name, c.bool("dir"))
            assertEquals(FileNameParts(c.str("stem"), c.str("sub"), c.str("ext")), got, name)
            assertEquals(name, got.stem + got.sub + got.ext)
        }
    }

    @Test fun resolveDocPathResolvesRelativePaths() {
        assertEquals("imgs/a.png", resolveDocPath("", "imgs/a.png"))
        assertEquals("docs/guide/shot.png", resolveDocPath("docs/guide", "./shot.png"))
        assertEquals("docs/assets/a.png", resolveDocPath("docs/guide", "../assets/a.png"))
        assertEquals("/Users/me/.gemini/antigravity-cli/brain/123/dark.png", resolveDocPath("/Users/me/.gemini/antigravity-cli/brain/123", "dark.png"))
        assertEquals("/Users/etc/a.png", resolveDocPath("/Users/me/docs", "../../etc/a.png"))
        assertEquals("/etc/a.png", resolveDocPath("/Users/me/docs", "../../../etc/a.png"))
        assertEquals("/tmp/shot.png", resolveDocPath("docs/guide", "/tmp/shot.png"))
        assertEquals("~/shot.png", resolveDocPath("/Users/me/docs", "~/shot.png"))
    }

    @Test fun explicitReplyDeliverablesAndLabelsMatchMacRules() {
        val reply = listOf(
            "方案文档 [network_proxy_technical_spec.md](file:///Users/me/work/docs/network_proxy_technical_spec.md) 与原型 [network-proxy-settings-demo.html](docs/network-proxy-settings-demo.html) 已生成。",
            "顺手同步了 `AGENTS.md`、[README.zh-CN.md](README.zh-CN.md)、内置提示词 [bot.md](her/crates/her-core/src/prompts/bot.md)、未改动的背景规范 [windows.md](docs/windows.md) 与 [SessionView.swift](apps/ios/SessionView.swift#L873)，截图 ![预览](docs/shot.png) 如下。",
            "另外导出了 `docs/extra-demo.html` 和未改动的 `docs/untouched.html`。",
            "```markdown", "[ignored.html](docs/ignored.html)", "```",
        ).joinToString("\n")
        val got = scanReplyDeliverables(
            reply,
            listOf(
                "docs/network_proxy_technical_spec.md", "docs/network-proxy-settings-demo.html", "AGENTS.md", "README.zh-CN.md",
                "her/crates/her-core/src/prompts/bot.md", "docs/extra-demo.html",
            ),
        )
        assertEquals(
            listOf(
                ReplyDeliverable("/Users/me/work/docs/network_proxy_technical_spec.md", DeliverableKind.Md),
                ReplyDeliverable("docs/network-proxy-settings-demo.html", DeliverableKind.Html),
                ReplyDeliverable("docs/extra-demo.html", DeliverableKind.Html),
            ),
            got,
        )
        assertEquals(DeliverableLabel("Agent 提供方设置重设计 Demo", false), deliverableLabel("docs/network-proxy-settings-demo.html", "Agent 提供方设置重设计 Demo"))
        assertEquals(DeliverableLabel("network-proxy-settings-demo.html", true), deliverableLabel("docs/network-proxy-settings-demo.html", ""))
        assertEquals(DeliverableLabel("network_proxy_technical_spec.md", true), deliverableLabel("docs/network_proxy_technical_spec.md", "Ignored"))
    }
}
