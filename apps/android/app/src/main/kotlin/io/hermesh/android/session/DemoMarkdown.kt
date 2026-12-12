package io.hermesh.android.session

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.foundation.lazy.items
import androidx.compose.ui.unit.dp

// Replies that put the Markdown renderer to the test, the same as iOS's DemoMarkdown.swift (MarkdownUITests), for a
// debug build launched with -HerDemoMarkdown: tables of every shape, nested lists and quotes, code, math, diagrams and
// what an agent writes that Markdown leaves alone. Each is one turn, so each can be looked at by itself.

/** (ask, reply) pairs. */
val herMarkdownCases: List<Pair<String, String>> = listOf(
    "表格：两列，第二列很长" to
        "有，最贴近你描述的是 **Fluxmail**：把已有的多种邮箱接起来，直接提供 MCP，不需要复杂邮件客户端。\n\n| 产品 | 接入与 MCP |\n| --- | --- |\n| [Fluxmail](https://fluxmail.ai) | Gmail、Outlook、iCloud 及通用 IMAP/SMTP；原生 MCP，接入后 Agent 可以直接读写邮件 |\n| [Nylas Connect](https://www.nylas.com) | 多供应商统一邮件接口，或自托管邮件 webhook |\n| [Composio](https://composio.dev) | 已核实 Gmail、Outlook，代管 OAuth，也能连接其他上百种工具 |\n| [EmailEngine](https://emailengine.app) | Gmail、Microsoft Graph 与 IMAP；官方 MCP 仍为 beta，有自托管成本 |\n| [AgentMail](https://agentmail.to) | 给 Agent 新建邮箱，官方 MCP，不是聚合现有邮箱 |\n\n我的建议：先试 Fluxmail；如果需要收到邮件后主动唤醒 Agent，再重点评估 Nylas。",
    "Table: wide, aligned numbers" to
        "| Region | Q1 | Q2 | Q3 | Q4 | YoY | Status |\n| :--- | ---: | ---: | ---: | ---: | :---: | :--- |\n| North America | 1,204,500 | 1,388,020 | 1,402,910 | 1,610,330 | +18.4% | On track |\n| Europe | 880,100 | 912,430 | 870,010 | 1,002,880 | +6.1% | Watch |\n| Asia Pacific | 640,000 | 702,550 | 811,940 | 930,120 | +31.0% | Ahead |\n| Latin America | 98,400 | 101,220 | 99,870 | 120,010 | −2.3% | Behind |\n| **Total** | **2,823,000** | **3,104,220** | **3,184,730** | **3,663,340** | **+16.2%** | |",
    "表格：单元格里的各种格式" to
        "| 项 | 写法 | 说明 |\n| --- | :---: | --- |\n| 行内代码 | `git rebase -i HEAD~3` | 代码里有竖线也要转义：`a \\| b` |\n| 强调 | **粗体**、*斜体*、~~删除线~~ | ***粗斜体*** 混在中文里 |\n| 链接 | [文档](https://example.com/docs) | 裸链接 https://example.com/a/very/long/path?with=query&and=more 之后是中文 |\n| 公式 | ${"$"}E = mc^2${"$"} | 行内 ${"$"}\\sum_{i=1}^{n} x_i${"$"} 与文字同一行 |\n| 表情 | ✅ ⚠️ ❌ | 🚀 发布、🐛 修复 |\n| 空的 |  | 中间一格是空的 |\n| 换行 | 第一行<br>第二行 | HTML 换行原样显示 |\n| 少一格 | 只有两格 |\n| 多一格 | 一 | 二 | 三（多出来的） |",
    "Table: edge shapes" to
        "A table of one column:\n\n| Steps |\n| --- |\n| Clone the repository |\n| Run `make setup` |\n\nA table with only its header:\n\n| Name | Owner | Due |\n| --- | --- | --- |\n\nA cell with nothing to break on:\n\n| Key | Value |\n| --- | --- |\n| digest | sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08 |\n| url | https://storage.example.com/buckets/hermesh-artifacts/releases/2026-11-17/hermesh-ios-universal.ipa |\n\nA table two words wide:\n\n| A | B |\n| - | - |\n| 1 | 2 |",
    "列表：多层嵌套" to
        "## 发布前检查\n\n1. 准备工作\n   - 拉取最新 `main`\n   - 确认 CI 全绿\n     - 单元测试\n     - 端到端测试：iPhone、Mac、Linux 三个平台都要跑一遍，失败的用例要单独记录原因\n2. 打包\n   1. 生成版本号\n   2. 签名\n\n      ```bash\n      ./scripts/testflight.sh --build 214\n      ```\n\n   3. 上传\n3. 发布后\n   > 观察 24 小时崩溃率，超过 0.5% 就回滚。\n\n   - [x] 通知团队\n   - [ ] 更新文档\n     - [ ] 中文\n     - [x] English\n\n7. 从 7 开始的编号\n8. 下一项\n\n- 列表里的表格：\n\n  | 平台 | 状态 |\n  | --- | --- |\n  | iOS | 通过 |\n  | Mac | 失败 |",
    "Quotes and headings" to
        "# Heading one\n## Heading two\n### Heading three\n#### Heading four\n##### Heading five\n###### Heading six\n\nA line ending in two spaces\nbreaks here, and this one\nbreaks on its single newline.\n\n---\n\n> **Note**\n> A quote with a list:\n> - first\n> - second\n>\n> > A quote inside a quote, with `code` and a [link](https://example.com).\n>\n> ```json\n> { \"retry\": 3, \"backoff\": \"exponential\" }\n> ```",
    "代码块" to
        "```swift\nfunc retry<T>(times: Int = 3, delay: Duration = .seconds(1), _ body: () async throws -> T) async throws -> T { for attempt in 1...times { do { return try await body() } catch where attempt < times { try await Task.sleep(for: delay) } }; fatalError() }\n```\n\n```diff\n- let seconds = min(30, 1 << failures)\n+ let seconds = min(30, 1 << min(5, max(0, failures - 1)))\n```\n\n```\n没有语言的代码块\n    缩进保留\n```\n\n````markdown\n```python\nprint(\"fences inside fences\")\n```\n````",
    "公式、图和其它" to
        "行内公式 ${"$"}a^2 + b^2 = c^2${"$"}，以及独立公式：\n\n${"$"}${"$"}\n\\int_0^\\infty e^{-x^2} \\, dx = \\frac{\\sqrt{\\pi}}{2}\n${"$"}${"$"}\n\n```mermaid\ngraph LR\n  A[收到邮件] --> B{需要回复?}\n  B -- 是 --> C[唤醒 Agent]\n  B -- 否 --> D[归档]\n```\n\n![架构图](https://example.com/arch.png)\n\n<details>\n<summary>HTML 块</summary>\n原样显示\n</details>\n\n脚注[^1]和转义字符 \\*不是斜体\\*。A second note[^why], and the first again[^1].\n\n[^1]: 这是脚注的内容。\n[^why]: A note with **bold**, `code` and a [link](https://example.com).\n    Its second line, indented under it.",
)

/** The cases one after another, each under its ask: until Her's conversation shows them, as iOS's does. */
@androidx.compose.runtime.Composable
fun MarkdownGallery() {
    val p = io.hermesh.android.ui.colors
    androidx.compose.foundation.lazy.LazyColumn(
        androidx.compose.ui.Modifier.fillMaxSize().background(p.background).systemBarsPadding(),
        contentPadding = androidx.compose.foundation.layout.PaddingValues(16.dp),
        verticalArrangement = androidx.compose.foundation.layout.Arrangement.spacedBy(28.dp),
    ) {
        items(herMarkdownCases.size) { i ->
            val (ask, reply) = herMarkdownCases[i]
            androidx.compose.foundation.layout.Column(verticalArrangement = androidx.compose.foundation.layout.Arrangement.spacedBy(12.dp)) {
                io.hermesh.android.ui.T(ask, style = io.hermesh.android.ui.Type.footnote, color = p.secondaryLabel)
                MarkdownText(reply)
            }
        }
    }
}
