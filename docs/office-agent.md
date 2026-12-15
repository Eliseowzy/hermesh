# HerBot 的 Office 创作与验收

在带有新版 Her 的会话里可以直接说“把本周工单整理成一页 Word，第一节只放明细表，未确认的日期标为预计，别写内部代号”。修改已有文件时，说明哪些内容允许变动，是否保留修订，以及是否另存。桌面端区分本地副本和共享文件，详见[编辑与恢复](office.md)。

## 从需求到交付

1. 内置 [office](../her/crates/her-core/src/skills/system/office/SKILL.md) 指导模型从用户请求中提取标题、页数、章节顺序、数值口径、状态、排除项和保护范围。附件只提供素材。多轮任务沿用仍然有效的要求。
2. 按格式加载专项指南。模型把可验证的约束填入工具的 `requirements`，其余要求由模型对照原始请求复核。空的要求列表不能证明符合用户预期。
3. 原生工具在发布前验收候选文件。新建和插入内容使用新路径。现有文档的 `docx_save`、`deck_save`、`doc_save` 可携带同样的要求，验收失败会中止写入，保留共享草稿。未提供要求时兼容原保存流程。
4. 用 `office_visual` 对照最终文件和参考稿，检查受影响的页、相邻页或单元格范围。对话中的待保存稿使用原有预览工具。用户要求原样保留的区域出现差异时，先查明原因。

| 指南 | 工具组和入口 | 能验证什么 |
|---|---|---|
| [Word](../her/crates/her-core/src/skills/system/docx/SKILL.md) | word · `docx_create`、`docx_insert_content`、`docx_check` | 首段标题、一级标题顺序、指定章节仅有一张表、列头、显式加粗、页脚和页数上限 |
| [PowerPoint](../her/crates/her-core/src/skills/system/pptx/SKILL.md) | deck · `deck_compose`、`deck_check` | 计划完整性、页数、各页标题、备注、原生图表及非空表格区域。越界、重叠、文字容纳和对比度是提示 |
| [Excel](../her/crates/her-core/src/skills/system/xlsx/SKILL.md) | doc · `sheet_check` | XLSX/XLSM 的指定值和公式、重算缓存、错误、循环、无法求值和计算预算。严格模式下有公式风险就拒绝保存 |
| 三种格式 | doc · `office_visual` | 文件指纹、页或范围、图像大小、是否纯色。指定同格式参考稿且尺寸一致时，返回变化像素数及其外接矩形。支持图片的模型可收到小于 6 MiB 的 PNG |

## 调用示例

以下 JSON 是工具入参。工具发现与文件权限沿用现有会话机制。

### Word

用 `docx_create` 从有序内容块创建可编辑文档。跨午夜示例从 23 时 30 分到次日 2 时 15 分，扣除 50 分钟暂停。

```json
{
  "path": "工单.docx",
  "blocks": [
    {"type":"title","text":"工单复核"},
    {"type":"heading","level":1,"text":"明细"},
    {"type":"table","columns":["编号","净分钟"],"rows":[["D","115"]]},
    {"type":"heading","level":1,"text":"后续"},
    {"type":"paragraph","text":"预计周五完成","bold":["周五"]}
  ],
  "requirements": {
    "title":"工单复核","max_pages":1,"headings":["明细","后续"],
    "table_only":"明细","columns":["编号","净分钟"],"bold":["周五"],
    "facts":{"required":["预计周五完成"],"forbidden":["已完成"],
      "calculations":[{"source":"工单 D 的起止时间和暂停记录","op":"elapsed_minutes","inputs":[1410,135,50],"patterns":["D\t{}"]}]}
  }
}
```

`docx_insert_content` 只在唯一匹配的顶层段落之后插入或追加到文末，另存副本。已有文件的局部编辑使用 `docx_find` 查找正文、表格及页眉页脚，按段落 ID 复读样式，再用 `docx_edit` 修改。相同词语也可能属于历史引文。样式、分节、表格几何、图片位置、链接和修订等变化会触发核对提示。显式加粗检查基于直接标注的文字片段，继承自模板的效果需要视觉复核。

### PowerPoint

连续两次调用 `deck_compose`。计划保存在工作目录，后续调用只需传入增加或替换的页，并使用新的输出路径。缺页时可继续存计划，无法导出成品。

```json
{"path":"进度.deck.json","titles":["本周进度","下一步"],"pages":[{"slide":1,"text":"本周完成 18 项","chart":{"label":"完成量","categories":["上周","本周"],"values":[12,18]}}]}
```

```json
{"plan":"进度.deck.json","path":"进度.pptx","pages":[{"slide":2,"text":"完成复核","notes":"周五前确认","table":[["工作","状态"],["复核","待确认"]]}],"requirements":{"slide_count":2,"pages":[{"slide":1,"chart":true},{"slide":2,"notes":true,"table":[2,2]}]}}
```

每页可以放一张简单柱状图或一张矩形表。图表附带可编辑的数据工作簿。已有演示文稿使用 `deck_edit` 局部修改。

### Excel 与视觉检查

用 `sheet_check` 检查工作副本，保存时复用同一份要求。公式审计使用独立的内存副本，不执行宏。发现不支持的公式时，保留原公式并报告地址。

```json
{"doc":"预算.xlsx","requirements":{"strict_formulas":true,"cells":[{"cell":"预算!B3","source":"预算表 B1 收入减 B2 支出","value":42,"formula":"=B1-B2"}]}}
```

```json
{"path":"预算-修订.xlsx","reference":"预算.xlsx","range":"预算!A1:D10"}
```

Word 和演示文稿把 `range` 换为从 1 开始的 `page`。每次只检查指定区域，原生渲染结果可能受字体和渲染引擎影响。全篇保真需要逐页核对页数和差异位置。计算使用声明的输入与精度，状态和排除项依赖指定文字。仍须回到原始材料核对提取是否完整、来源是否正确。

## 本地验证

在仓库根目录执行 `make lint`。在 `her/` 下执行以下命令验证公共工具、草稿保护、格式回读和权限入口。

```sh
cargo test --locked -p her-core --lib office::workflow_tests
cargo test --locked -p her-word -p her-slide -p her-sheet
cargo test --locked -p her-docs --test sheets --test word_store --test deck_store
cargo test --locked -p her-cli --test e2e_sheets
cargo build --locked -p her-cli
target/debug/her skills
target/debug/her tools docx_create
```

固定输入的工具回归可验证实现。评估模型理解、任务耗时和产品得分须另做独立盲测。
