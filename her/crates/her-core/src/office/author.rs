//! Native Word composition. Inserts produce a new document and retain the source package.
use super::{err, facts::Facts, package::*, require};
use async_trait::async_trait;
use her_tools::{
    Environment, ToolCategory, ToolCtx, ToolDescription, ToolError, ToolKind, ToolOutput, TypedTool,
};
use roxmltree::{Document, Node};
use schemars::JsonSchema;
use serde::Deserialize;
use serde_json::{Value, json};
use std::path::Path;

const W: &str = "http://schemas.openxmlformats.org/wordprocessingml/2006/main";
const BODY: &str = "word/document.xml";
#[derive(Debug, Deserialize, JsonSchema)]
#[serde(tag = "type", rename_all = "snake_case", deny_unknown_fields)]
enum Block {
    Title {
        text: String,
    },
    Heading {
        level: u8,
        text: String,
    },
    Paragraph {
        text: String,
        #[serde(default)]
        bold: Vec<String>,
    },
    Table {
        columns: Vec<String>,
        rows: Vec<Vec<String>>,
    },
    PageBreak,
}
fn run(text: &str, bold: bool) -> String {
    let b = if bold { "<w:b/>" } else { "" };
    let content = text
        .split('\n')
        .map(escape)
        .collect::<Vec<_>>()
        .join("</w:t><w:br/><w:t xml:space=\"preserve\">");
    format!(r#"<w:r><w:rPr>{b}</w:rPr><w:t xml:space="preserve">{content}</w:t></w:r>"#)
}
fn para(style: &str, runs: &str) -> String {
    format!(r#"<w:p><w:pPr><w:pStyle w:val="{style}"/></w:pPr>{runs}</w:p>"#)
}
fn table(columns: &[String], rows: &[Vec<String>]) -> Result<String, String> {
    let n = columns.len();
    if !(1..=32).contains(&n) || rows.iter().any(|r| r.len() != n) {
        return Err("A table needs 1–32 headers and matching rows".into());
    }
    let width = 9000 / n;
    let borders = ["top", "bottom", "left", "right", "insideH", "insideV"]
        .map(|side| format!(r#"<w:{side} w:val="single" w:sz="4" w:color="C7D6E0"/>"#))
        .join("");
    let mut s = format!(
        r#"<w:tbl><w:tblPr><w:tblW w:type="dxa" w:w="9000"/><w:tblBorders>{borders}</w:tblBorders><w:tblCellMar><w:top w:w="75" w:type="dxa"/><w:left w:w="100" w:type="dxa"/><w:bottom w:w="75" w:type="dxa"/><w:right w:w="100" w:type="dxa"/></w:tblCellMar></w:tblPr><w:tblGrid>{}</w:tblGrid>"#,
        format!(r#"<w:gridCol w:w="{width}"/>"#).repeat(n)
    );
    for (i, row) in std::iter::once(columns)
        .chain(rows.iter().map(Vec::as_slice))
        .enumerate()
    {
        s.push_str(if i == 0 {
            "<w:tr><w:trPr><w:tblHeader/></w:trPr>"
        } else {
            "<w:tr>"
        });
        let fill = if i == 0 {
            "D9EAF1"
        } else if i % 2 == 0 {
            "F4F8FA"
        } else {
            "FFFFFF"
        };
        for cell in row {
            s.push_str(&format!(r#"<w:tc><w:tcPr><w:tcW w:type="dxa" w:w="{width}"/><w:shd w:fill="{fill}"/></w:tcPr>{}</w:tc>"#,para("Cell",&run(cell,i==0))));
        }
        s.push_str("</w:tr>");
    }
    Ok(s + "</w:tbl>")
}

fn content(blocks: Vec<Block>) -> Result<String, String> {
    if blocks.is_empty() {
        return Err("Provide at least one block".into());
    }
    let mut s = String::new();
    for block in blocks {
        let xml = match block {
            Block::Title { text } => para("Title", &run(&text, false)),
            Block::Heading { level, text } if (1..=6).contains(&level) => {
                para(&format!("Heading{level}"), &run(&text, false))
            }
            Block::Heading { .. } => return Err("Heading level must be 1–6".into()),
            Block::PageBreak => r#"<w:p><w:r><w:br w:type="page"/></w:r></w:p>"#.into(),
            Block::Table { columns, rows } => table(&columns, &rows)?,
            Block::Paragraph { text, bold } => {
                let mut spans = vec![];
                for b in bold {
                    if b.is_empty() || !text.contains(&b) {
                        return Err(format!("Bold target missing: {b}"));
                    }
                    spans.extend(text.match_indices(&b).map(|(i, v)| (i, i + v.len())));
                }
                spans.sort_unstable();
                let mut runs = String::new();
                let mut at = 0;
                for (i, j) in spans {
                    if i < at {
                        return Err("Overlapping bold targets".into());
                    }
                    if i > at {
                        runs.push_str(&run(&text[at..i], false))
                    }
                    runs.push_str(&run(&text[i..j], true));
                    at = j;
                }
                if at < text.len() {
                    runs.push_str(&run(&text[at..], false))
                }
                para("Normal", &runs)
            }
        };
        s.push_str(&xml);
    }
    Ok(s)
}

fn styles() -> String {
    let mut s = format!(
        r#"<w:styles xmlns:w="{W}"><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:pPr><w:widowControl/><w:spacing w:after="130" w:line="320" w:lineRule="auto"/></w:pPr><w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri" w:eastAsia="宋体"/><w:color w:val="23374A"/><w:sz w:val="22"/></w:rPr></w:style>"#
    );
    for (id, props, size) in [
        (
            "Title",
            r#"<w:keepNext/><w:spacing w:after="260"/><w:jc w:val="center"/>"#,
            38,
        ),
        (
            "Cell",
            r#"<w:spacing w:after="0" w:line="270" w:lineRule="auto"/>"#,
            20,
        ),
        ("Footer", r#"<w:jc w:val="center"/>"#, 18),
    ] {
        let bold = if id == "Title" { "<w:b/>" } else { "" };
        s.push_str(&format!(r#"<w:style w:type="paragraph" w:styleId="{id}"><w:name w:val="{id}"/><w:basedOn w:val="Normal"/><w:pPr>{props}</w:pPr><w:rPr>{bold}<w:sz w:val="{size}"/></w:rPr></w:style>"#))
    }
    for level in 1..=6 {
        s.push_str(&format!(r#"<w:style w:type="paragraph" w:styleId="Heading{level}"><w:name w:val="heading {level}"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/><w:pPr><w:keepNext/><w:keepLines/><w:spacing w:before="180" w:after="100"/><w:outlineLvl w:val="{}"/></w:pPr><w:rPr><w:b/><w:color w:val="12536B"/><w:sz w:val="{}"/></w:rPr></w:style>"#,level-1,if level==1{28}else{24}));
    }
    s + "</w:styles>"
}
fn create(blocks: Vec<Block>, footer: Option<String>) -> Result<Vec<u8>, String> {
    let mut z = Package::new();
    let mut entries = vec![
        (BODY.into(), "wordprocessingml.document.main".into()),
        ("word/styles.xml".into(), "wordprocessingml.styles".into()),
    ];
    let mut rel = vec![("styles", "styles.xml".into())];
    let foot = if let Some(t) = footer {
        z.add(
            "word/footer1.xml",
            format!(
                r#"<w:ftr xmlns:w="{W}">{}</w:ftr>"#,
                para("Footer", &run(&t, false))
            ),
        )?;
        entries.push(("word/footer1.xml".into(), "wordprocessingml.footer".into()));
        rel.push(("footer", "footer1.xml".into()));
        r#"<w:footerReference w:type="default" r:id="rId2"/>"#
    } else {
        ""
    };
    z.add("[Content_Types].xml", types(&entries))?;
    z.add("_rels/.rels", rels(&[("officeDocument", BODY.into())]))?;
    z.add("word/_rels/document.xml.rels", rels(&rel))?;
    z.add("word/styles.xml", styles())?;
    z.add(BODY,format!(r#"<w:document xmlns:w="{W}" xmlns:r="{REL}"><w:body>{}<w:sectPr>{foot}<w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1300" w:right="1453" w:bottom="1300" w:left="1453" w:header="600" w:footer="600" w:gutter="0"/></w:sectPr></w:body></w:document>"#,content(blocks)?))?;
    z.finish()
}

fn is(n: Node<'_, '_>, tag: &str) -> bool {
    n.has_tag_name((W, tag))
}
fn text(n: Node<'_, '_>) -> String {
    n.descendants()
        .filter(|e| is(*e, "t") && !e.ancestors().any(|a| is(a, "del") || is(a, "moveFrom")))
        .filter_map(|e| e.text())
        .collect()
}
fn body<'a>(doc: &'a Document<'a>) -> Result<Node<'a, 'a>, String> {
    doc.descendants()
        .find(|n| is(*n, "body"))
        .ok_or_else(|| "Word body missing".into())
}
fn insert(bytes: &[u8], blocks: Vec<Block>, after: Option<&str>) -> Result<Vec<u8>, String> {
    let mut original = open(bytes)?;
    let mut source = xml(&mut original, BODY)?;
    let doc = Document::parse(&source).map_err(err)?;
    let parent = body(&doc)?;
    let at = if let Some(key) = after {
        let mut found = parent.children().filter(|n| is(*n, "p") && text(*n) == key);
        let node = found
            .next()
            .ok_or("Expected an exact top-level anchor paragraph")?;
        if found.next().is_some() {
            return Err("Ambiguous insertion anchor".into());
        }
        node.range().end
    } else if let Some(n) = parent.children().find(|n| is(*n, "sectPr")) {
        n.range().start
    } else {
        parent.range().start + source[parent.range()].rfind("</").ok_or("Empty body")?
    };
    if parent.lookup_namespace_uri(Some("w")) != Some(W) {
        return Err("Unsupported Word namespace for block insertion".into());
    }
    source.insert_str(at, &content(blocks)?);
    let mut out = Package::new();
    out.copy_except(&mut original, BODY)?;
    out.add(BODY, &source)?;
    out.finish()
}

#[derive(Debug, Deserialize, JsonSchema, Default)]
#[serde(default, deny_unknown_fields)]
pub(crate) struct Requirements {
    title: Option<String>,
    max_pages: Option<u32>,
    /// Required level-one headings, in exact order.
    headings: Option<Vec<String>>,
    /// Section headed by this text must contain just one table.
    table_only: Option<String>,
    /// Exact header of the section table (or first table).
    columns: Option<Vec<String>>,
    footer: Option<String>,
    /// Explicitly bold phrases.
    bold: Vec<String>,
    facts: Facts,
}

fn check(bytes: &[u8], req: &Requirements) -> Result<Value, String> {
    let mut z = open(bytes)?;
    let source = xml(&mut z, BODY)?;
    let doc = Document::parse(&source).map_err(err)?;
    let nodes: Vec<_> = body(&doc)?
        .children()
        .filter(|n| n.is_element() && !is(*n, "sectPr"))
        .collect();
    let mut issues = Vec::new();
    let mut headings = vec![];
    let mut lines = vec![];
    let mut tables = vec![];
    let mut levels = std::collections::HashMap::new();
    if let Ok(styles) = xml(&mut z, "word/styles.xml") {
        let styles = Document::parse(&styles).map_err(err)?;
        for style in styles.descendants().filter(|n| is(*n, "style")) {
            if let Some(id) = style.attribute((W, "styleId"))
                && let Some(level) = style
                    .descendants()
                    .find(|n| is(*n, "outlineLvl"))
                    .and_then(|n| n.attribute((W, "val")))
            {
                levels.insert(id.to_owned(), level.to_owned());
            }
        }
    }
    for (i, n) in nodes.iter().copied().enumerate() {
        if is(n, "tbl") {
            let rows: Vec<Vec<String>> = n
                .children()
                .filter(|r| is(*r, "tr"))
                .map(|r| r.children().filter(|c| is(*c, "tc")).map(text).collect())
                .collect();
            lines.extend(rows.iter().map(|r| r.join("\t")));
            tables.push((i, rows));
        } else {
            let t = text(n);
            let style = n
                .descendants()
                .find(|a| is(*a, "pStyle"))
                .and_then(|a| a.attribute((W, "val")))
                .unwrap_or("");
            if style == "Heading1"
                || levels.get(style).is_some_and(|x| x == "0")
                || n.descendants()
                    .any(|a| is(a, "outlineLvl") && a.attribute((W, "val")) == Some("0"))
            {
                headings.push((i, t.clone()));
            }
            lines.push(t);
        }
    }
    if req
        .title
        .as_ref()
        .is_some_and(|s| nodes.first().is_none_or(|n| !is(*n, "p") || text(*n) != *s))
    {
        issues.push("First paragraph differs from title".into());
    }
    let names: Vec<_> = headings.iter().map(|(_, t)| t.clone()).collect();
    if req.headings.as_ref().is_some_and(|h| *h != names) {
        issues.push(format!("Level-one headings: {names:?}"));
    }
    let mut target = tables.first();
    if let Some(h) = &req.table_only {
        let found: Vec<_> = headings
            .iter()
            .enumerate()
            .filter(|(_, (_, t))| t == h)
            .collect();
        target = None;
        if let [(idx, (pos, _))] = found.as_slice() {
            let end = headings.get(idx + 1).map_or(nodes.len(), |p| p.0);
            if end == pos + 2 {
                target = tables.iter().find(|(i, _)| *i == pos + 1)
            }
        }
        if target.is_none() {
            issues.push(format!(
                "Section {h} must contain exactly one native table and no other blocks"
            ))
        }
    }
    if let Some(cols) = &req.columns
        && target.and_then(|(_, t)| t.first()) != Some(cols)
    {
        issues.push("Incorrect table header".into());
    }
    let mut footer = Vec::new();
    let stories: Vec<_> = z
        .file_names()
        .flatten()
        .filter(|s| {
            (s.starts_with("word/footer") || s.starts_with("word/header")) && s.ends_with(".xml")
        })
        .map(|s| s.into_owned())
        .collect();
    for name in stories {
        let story = xml(&mut z, &name)?;
        let value = text(Document::parse(&story).map_err(err)?.root());
        if name.starts_with("word/footer") {
            footer.push(value.clone())
        }
        lines.push(value);
    }
    if req.footer.as_ref().is_some_and(|s| !footer.contains(s)) {
        issues.push("Missing required footer".into());
    }
    for phrase in &req.bold {
        if !doc.descendants().any(|r| {
            is(r, "r")
                && text(r).contains(phrase)
                && r.descendants().any(|e| {
                    is(e, "b") && !matches!(e.attribute((W, "val")), Some("false" | "off" | "0"))
                })
        }) {
            issues.push(format!("Explicit bold missing: {phrase}"))
        }
    }
    let calculations = req.facts.check(&lines.join("\n"), &mut issues)?;
    let word = her_word::Word::open(bytes.to_vec()).map_err(err)?;
    let count = word.outline().map_err(err)?.len();
    let pages = req
        .max_pages
        .map(|_| her_word::page_count(bytes).map_err(err))
        .transpose()?;
    if let (Some(actual), Some(max)) = (pages, req.max_pages)
        && actual > max
    {
        issues.push(format!("{actual} pages, maximum {max}"))
    }
    Ok(
        json!({"issues":issues,"headings":names,"paragraphs":count,"tables":tables.len(),"pages":pages,"calculations":calculations,"status":if issues.is_empty(){"passed"}else{"failed"}}),
    )
}
pub(crate) fn guard(req: Option<Requirements>) -> her_docs::deck::SaveCheck {
    let req = req?;
    Some(Box::new(move |bytes| {
        require(check(bytes, &req)?).map(drop)
    }))
}

#[derive(Debug, Deserialize, JsonSchema)]
#[serde(deny_unknown_fields)]
pub(crate) struct CreateArgs {
    path: String,
    blocks: Vec<Block>,
    footer: Option<String>,
    #[serde(default)]
    requirements: Requirements,
}
#[derive(Debug, Deserialize, JsonSchema)]
#[serde(deny_unknown_fields)]
pub(crate) struct InsertArgs {
    docx: String,
    path: String,
    after_paragraph: Option<String>,
    blocks: Vec<Block>,
    #[serde(default)]
    requirements: Requirements,
}
#[derive(Debug, Deserialize, JsonSchema)]
#[serde(deny_unknown_fields)]
pub(crate) struct CheckArgs {
    docx: String,
    #[serde(default)]
    requirements: Requirements,
}
fn target(ctx: &ToolCtx, raw: &str) -> Result<std::path::PathBuf, ToolError> {
    let path = ctx.env.resolve(raw);
    if !path
        .extension()
        .is_some_and(|x| x.eq_ignore_ascii_case("docx"))
    {
        return Err(ToolError::InvalidArgs("Choose a new .docx path".into()));
    }
    Ok(path)
}
pub(crate) struct Create;
#[async_trait]
impl TypedTool for Create {
    type Args = CreateArgs;
    const NAME: &'static str = "docx_create";
    const DESCRIPTION: &'static str = "Create a new editable DOCX from native blocks. Does not overwrite. Pass requirements from the request, including source calculations and exclusions. Reopens and checks before publishing.";
    fn kind(&self) -> ToolKind {
        ToolKind::Mutating
    }
    fn describe(&self, args: &Value, env: &dyn Environment) -> ToolDescription {
        ToolDescription::for_path(ToolCategory::Edit, "create", args, env, None)
    }
    async fn run(&self, args: CreateArgs, ctx: ToolCtx) -> Result<ToolOutput, ToolError> {
        let path = target(&ctx, &args.path)?;
        let (bytes, report) = super::blocking(move || {
            let bytes = create(args.blocks, args.footer)?;
            let report = require(check(&bytes, &args.requirements)?)?;
            Ok((bytes, report))
        })
        .await?;
        super::publish(&ctx, path, bytes, report).await
    }
}
pub(crate) struct Insert;
#[async_trait]
impl TypedTool for Insert {
    type Args = InsertArgs;
    const NAME: &'static str = "docx_insert_content";
    const DESCRIPTION: &'static str = "Insert native blocks after a unique top-level paragraph or append. Export current Word content to a NEW .docx path. For edits to shared text use docx_edit.";
    fn kind(&self) -> ToolKind {
        ToolKind::Mutating
    }
    fn describe(&self, args: &Value, env: &dyn Environment) -> ToolDescription {
        ToolDescription::for_path(ToolCategory::Edit, "insert", args, env, None)
    }
    async fn run(&self, args: InsertArgs, ctx: ToolCtx) -> Result<ToolOutput, ToolError> {
        let path = target(&ctx, &args.path)?;
        let source = crate::word::current(&ctx, &args.docx).await?;
        let (bytes, report) = super::blocking(move || {
            let bytes = insert(&source, args.blocks, args.after_paragraph.as_deref())?;
            let report = require(check(&bytes, &args.requirements)?)?;
            Ok((bytes, report))
        })
        .await?;
        super::publish(&ctx, path, bytes, report).await
    }
}
pub(crate) struct Check;
#[async_trait]
impl TypedTool for Check {
    type Args = CheckArgs;
    const NAME: &'static str = "docx_check";
    const DESCRIPTION: &'static str = "Check current Word content against required structure, facts, exact exclusions and arithmetic. Returns localized issues. Only a max_pages request triggers pagination.";
    fn describe(&self, args: &Value, env: &dyn Environment) -> ToolDescription {
        ToolDescription::for_path(
            ToolCategory::Read,
            "check",
            &json!({"path":args["docx"]}),
            env,
            None,
        )
    }
    async fn run(&self, args: CheckArgs, ctx: ToolCtx) -> Result<ToolOutput, ToolError> {
        let bytes = crate::word::current(&ctx, &args.docx).await?;
        let report = super::blocking(move || check(&bytes, &args.requirements)).await?;
        Ok(super::report_check(Path::new(&args.docx), report))
    }
}

// Ignore XML prefix choices and volatile revision ids. A modified signature is
// advisory: a user may have asked for a table, format or section change.
pub(super) fn layout_signatures(xml: &str) -> Option<super::Protected> {
    let document = Document::parse(xml).ok()?;
    let mut groups = std::collections::BTreeMap::<&str, String>::new();
    for n in document.descendants().filter(Node::is_element) {
        let tag = n.tag_name().name();
        let group = match tag {
            "pgSz" | "pgMar" | "cols" | "sectPr" | "headerReference" | "footerReference"
            | "pgNumType" => "sections",
            "tblW" | "tblHeader" | "tblLayout" | "gridCol" | "gridSpan" | "vMerge" | "hMerge"
            | "tcW" | "cantSplit" => "table geometry",
            "anchor" | "inline" | "extent" | "wrapTight" | "wrapSquare" | "wrapNone"
            | "wrapTopAndBottom" | "wrapThrough" | "positionH" | "positionV" | "posOffset" => {
                "drawing positions"
            }
            "hyperlink" | "instrText" | "fldSimple" | "fldChar" | "bookmarkStart"
            | "bookmarkEnd" => "links and fields",
            "commentReference" | "commentRangeStart" | "commentRangeEnd" | "ins" | "del"
            | "moveFrom" | "moveTo" => "review marks",
            "pStyle" | "keepNext" | "keepLines" | "spacing" | "ind" | "pageBreakBefore"
            | "numId" | "ilvl" | "rStyle" | "b" | "i" | "u" | "color" | "highlight" | "sz"
            | "rFonts" => "styles",
            _ => continue,
        };
        let mut attrs = n
            .attributes()
            .map(|a| (a.name(), a.value()))
            .collect::<Vec<_>>();
        attrs.sort_unstable();
        use std::fmt::Write;
        let content = if matches!(tag, "posOffset" | "instrText") {
            n.text()
        } else {
            None
        };
        let _ = write!(
            groups.entry(group).or_default(),
            "{tag}{attrs:?}{content:?}"
        );
    }
    Some(
        groups
            .into_iter()
            .map(|(k, v)| (format!("Word {k}"), crate::files::hash(v.as_bytes())))
            .collect(),
    )
}
