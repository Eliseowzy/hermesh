//! Immutable, resumable plans. A partial export can never pass for a finished slide deck.
use super::{err, facts::Facts, package::*, require};
use async_trait::async_trait;
use her_slide::outline::Outline;
use her_tools::{
    Environment, ToolCategory, ToolCtx, ToolDescription, ToolError, ToolKind, ToolOutput, TypedTool,
};
use schemars::JsonSchema;
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};

#[derive(Debug, Deserialize, JsonSchema, Default)]
#[serde(default, deny_unknown_fields)]
pub(crate) struct Requirements {
    slide_count: Option<usize>,
    pages: Vec<Expected>,
    facts: Facts,
}
#[derive(Debug, Deserialize, JsonSchema)]
#[serde(deny_unknown_fields)]
struct Expected {
    slide: usize,
    title: Option<String>,
    #[serde(default)]
    notes: bool,
    #[serde(default)]
    chart: bool,
    /// Required nonempty table rows and columns, counted from the top left.
    table: Option<[usize; 2]>,
}

fn luminance(s: &str) -> Option<f64> {
    let v = s.strip_prefix('#')?;
    if v.len() != 6 {
        return None;
    }
    let rgb = u32::from_str_radix(v, 16).ok()?;
    let channel = |n: u32| {
        let c = ((rgb >> n) & 255) as f64 / 255.;
        if c <= 0.04045 {
            c / 12.92
        } else {
            ((c + 0.055) / 1.055).powf(2.4)
        }
    };
    Some(0.2126 * channel(16) + 0.7152 * channel(8) + 0.0722 * channel(0))
}
fn contrast(a: f64, b: f64) -> f64 {
    (a.max(b) + 0.05) / (a.min(b) + 0.05)
}

// Advisory only. Do not reject intentional layering or guess an inherited colour.
pub(crate) fn layout(o: &Outline, selected: &[usize]) -> Vec<String> {
    let mut warnings = vec![];
    for s in &o.slides {
        if !selected.contains(&s.index) {
            continue;
        }
        for (i, a) in s.objects.iter().enumerate() {
            if a.text.is_empty() || a.kind == "table" {
                continue;
            }
            let [x, y, w, h] = a.rect;
            let label = format!("Slide {} object {}", s.index, a.shape_id);
            if let Some(size) = a.looks.iter().filter_map(|l| l.size_pt).reduce(f64::max)
                && w > 0.
                && h > 0.
            {
                let lines: f64 = a
                    .text
                    .lines()
                    .map(|line| {
                        let units: f64 = line
                            .chars()
                            .map(|c| if c.is_ascii() { 0.53 } else { 1. })
                            .sum();
                        (units * size / w).ceil().max(1.)
                    })
                    .sum();
                if lines * size * 1.12 > h + 1. {
                    warnings.push(format!("{label}: possible text overflow"));
                }
            }
            if let Some(bg) = a
                .fill
                .as_ref()
                .or(s.background.as_ref())
                .and_then(|c| luminance(c))
                && a.looks.iter().any(|l| {
                    l.color
                        .as_ref()
                        .and_then(|c| luminance(c))
                        .is_some_and(|fg| contrast(fg, bg) < 3.)
                })
            {
                warnings.push(format!("{label}: text contrast below 3:1"));
            }
            for b in &s.objects[i + 1..] {
                if b.depth != a.depth || b.text.is_empty() && b.kind != "picture" {
                    continue;
                }
                let [u, v, bw, bh] = b.rect;
                let overlap = ((x + w).min(u + bw) - x.max(u)).max(0.)
                    * ((y + h).min(v + bh) - y.max(v)).max(0.);
                if overlap > 0.12 * (w * h).min(bw * bh) {
                    warnings.push(format!("{label}: possible overlap with {}", b.shape_id));
                }
                if warnings.len() >= 64 {
                    return warnings;
                }
            }
        }
    }
    warnings
}
pub(crate) fn validate(o: &Outline, r: &Requirements) -> Result<Value, String> {
    let mut issues = Vec::new();
    if r.slide_count.is_some_and(|n| n != o.slides.len()) {
        issues.push(format!("Actual slide count: {}", o.slides.len()))
    }
    for e in &r.pages {
        let Some(s) = o.slides.iter().find(|s| s.index == e.slide) else {
            issues.push(format!("Slide {} missing", e.slide));
            continue;
        };
        if let Some(t) = &e.title
            && s.title.as_ref() != Some(t)
        {
            issues.push(format!("Slide {} title mismatch", e.slide))
        }
        if e.notes && s.notes.trim().is_empty() {
            issues.push(format!("Slide {} needs speaker notes", e.slide))
        }
        if e.chart && !s.has("chart") {
            issues.push(format!("Slide {} needs a native chart", e.slide))
        }
        if let Some([rows, cols]) = e.table
            && (rows == 0
                || cols == 0
                || !s.objects.iter().filter_map(|a| a.table.as_ref()).any(|t| {
                    t.len() >= rows
                        && t.iter().take(rows).all(|row| {
                            row.len() >= cols && row.iter().take(cols).all(|v| !v.trim().is_empty())
                        })
                }))
        {
            issues.push(format!(
                "Slide {} needs a populated {rows}x{cols} table",
                e.slide
            ))
        }
    }
    let text = o
        .slides
        .iter()
        .flat_map(|s| {
            s.objects
                .iter()
                .map(|a| a.text.as_str())
                .chain([s.notes.as_str()])
        })
        .collect::<Vec<_>>()
        .join("\n");
    let calculations = r.facts.check(&text, &mut issues)?;
    Ok(
        json!({"slides":o.slides.len(),"issues":issues,"calculations":calculations,"status":if issues.is_empty(){"passed"}else{"failed"}}),
    )
}
pub(crate) fn guard(req: Option<Requirements>) -> her_docs::deck::SaveCheck {
    let req = req?;
    Some(Box::new(move |bytes| {
        super::package::open(bytes)?;
        let o = her_slide::Deck::open(bytes.to_vec())
            .map_err(err)?
            .outline()
            .map_err(err)?;
        require(validate(&o, &req)?).map(drop)
    }))
}
#[derive(Debug, Deserialize, Serialize, JsonSchema)]
#[serde(deny_unknown_fields)]
struct Chart {
    label: String,
    categories: Vec<String>,
    values: Vec<f64>,
}
#[derive(Debug, Deserialize, Serialize, JsonSchema)]
#[serde(deny_unknown_fields)]
struct Page {
    /// 1-based plan position. Supplied pages replace only that position.
    slide: usize,
    text: String,
    notes: Option<String>,
    table: Option<Vec<Vec<String>>>,
    chart: Option<Chart>,
    source: Option<String>,
}
#[derive(Debug, Deserialize, Serialize)]
#[serde(deny_unknown_fields)]
struct Plan {
    titles: Vec<String>,
    accent: String,
    pages: std::collections::BTreeMap<usize, Page>,
}
#[derive(Debug, Deserialize, JsonSchema)]
#[serde(deny_unknown_fields)]
pub(crate) struct ComposeArgs {
    /// A NEW .deck.json checkpoint, or a NEW .pptx for final export.
    path: String,
    /// An earlier .deck.json checkpoint. Carry unchanged pages forward.
    plan: Option<String>,
    /// Full ordered slide titles for a new plan.
    titles: Option<Vec<String>>,
    /// Six hexadecimal digits. Default 15536A.
    accent: Option<String>,
    #[serde(default)]
    pages: Vec<Page>,
    #[serde(default)]
    requirements: Requirements,
}
pub(crate) struct Compose;
#[async_trait]
impl TypedTool for Compose {
    type Args = ComposeArgs;
    const NAME: &'static str = "deck_compose";
    const DESCRIPTION: &'static str = "Plan and create editable presentations. Write a .deck.json checkpoint with titles, optionally pages. Resume from plan, supplying just the pages to add/replace. Export a complete plan to .pptx. All outputs use new paths.";
    fn kind(&self) -> ToolKind {
        ToolKind::Mutating
    }
    fn describe(&self, args: &Value, env: &dyn Environment) -> ToolDescription {
        ToolDescription::for_path(ToolCategory::Edit, "compose", args, env, None)
    }
    async fn run(&self, args: ComposeArgs, ctx: ToolCtx) -> Result<ToolOutput, ToolError> {
        let path = ctx.env.resolve(&args.path);
        let name = path.to_string_lossy().to_ascii_lowercase();
        let checkpoint = name.ends_with(".deck.json");
        if !checkpoint && !name.ends_with(".pptx") {
            return Err(ToolError::InvalidArgs(
                "Expected .deck.json or .pptx".into(),
            ));
        }
        let source = if let Some(src) = &args.plan {
            Some(super::read(&ctx, &ctx.env.resolve(src)).await?)
        } else {
            None
        };
        let (bytes, report) = super::blocking(move || {
            let mut plan: Plan = if let Some(src) = source {
                if args.titles.is_some() || args.accent.is_some() {
                    return Err("Use a new plan to change titles or theme".into());
                }
                serde_json::from_slice(&src).map_err(err)?
            } else {
                Plan {
                    titles: args.titles.ok_or("Missing titles")?,
                    accent: args.accent.unwrap_or_else(|| "15536A".into()),
                    pages: Default::default(),
                }
            };
            if !(1..=200).contains(&plan.titles.len())
                || plan.titles.iter().any(|t| t.trim().is_empty())
                || plan.accent.len() != 6
                || !plan.accent.bytes().all(|c| c.is_ascii_hexdigit())
            {
                return Err("Supply 1–200 titles and a six-digit RGB accent".into());
            }
            let mut seen = std::collections::HashSet::new();
            for page in args.pages {
                if !seen.insert(page.slide) {
                    return Err("Duplicate page update".into());
                }
                plan.pages.insert(page.slide, page);
            }
            for (&n, p) in &plan.pages {
                if n != p.slide
                    || n == 0
                    || n > plan.titles.len()
                    || p.table.is_some() && p.chart.is_some()
                {
                    return Err(format!(
                        "Invalid slide {n} or two visual objects in one layout"
                    ));
                }
                if let Some(t) = &p.table
                    && (t.is_empty()
                        || t.len() > 12
                        || t[0].is_empty()
                        || t[0].len() > 8
                        || t.iter().any(|row| row.len() != t[0].len()))
                {
                    return Err("Table requires 1–12 matching rows, 1–8 columns".into());
                }
                if let Some(c) = &p.chart
                    && (c.categories.len() != c.values.len() || !(1..=24).contains(&c.values.len()))
                {
                    return Err("Supply 1–24 matching chart labels and values".into());
                }
            }
            let missing: Vec<_> = (1..=plan.titles.len())
                .filter(|n| !plan.pages.contains_key(n))
                .collect();
            if checkpoint {
                return Ok((
                    serde_json::to_vec_pretty(&plan).map_err(err)?,
                    json!({"draft":true,"missing":missing,"completed":plan.pages.len()}),
                ));
            }
            if !missing.is_empty() {
                return Err(format!("Incomplete plan. Missing {missing:?}"));
            }
            let bytes = compose(&plan)?;
            super::package::open(&bytes)?;
            let deck = her_slide::Deck::open(bytes.clone()).map_err(err)?;
            let outline = deck.outline().map_err(err)?;
            let expected = Requirements {
                slide_count: Some(plan.titles.len()),
                pages: plan
                    .pages
                    .iter()
                    .map(|(&slide, p)| Expected {
                        slide,
                        title: Some(plan.titles[slide - 1].clone()),
                        notes: p.notes.is_some(),
                        chart: p.chart.is_some(),
                        table: None,
                    })
                    .collect(),
                ..Default::default()
            };
            require(validate(&outline, &expected)?)?;
            for (&slide, page) in &plan.pages {
                if let Some(rows) = &page.table
                    && !outline.slides[slide - 1]
                        .objects
                        .iter()
                        .any(|o| o.table.as_ref() == Some(rows))
                {
                    return Err(format!("Slide {slide} table did not round-trip"));
                }
            }
            let mut report = require(validate(&outline, &args.requirements)?)?;
            report["warnings"] = json!(layout(
                &outline,
                &(1..=outline.slides.len()).collect::<Vec<_>>()
            ));
            Ok((bytes, report))
        })
        .await?;
        super::publish(&ctx, path, bytes, report).await
    }
}

const NS: &str = r#"xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships""#;
const TREE: &str =
    r#"<p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>"#;
const MAP: &str = r#"<p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/>"#;
fn theme(accent: &str) -> String {
    let colors = [
        ("dk1", "162539"),
        ("lt1", "FFFFFF"),
        ("dk2", "28415A"),
        ("lt2", "F2F6F8"),
        ("accent1", accent),
        ("accent2", "268673"),
        ("accent3", "CD673E"),
        ("accent4", "8870A9"),
        ("accent5", "5086C0"),
        ("accent6", "BC932E"),
        ("hlink", "0563C1"),
        ("folHlink", "744479"),
    ]
    .map(|(n, c)| format!(r#"<a:{n}><a:srgbClr val="{c}"/></a:{n}>"#))
    .join("");
    let fonts=["majorFont","minorFont"].map(|t|format!(r#"<a:{t}><a:latin typeface="Calibri"/><a:ea typeface="Microsoft YaHei"/><a:cs typeface="Arial"/></a:{t}>"#)).join("");
    let fill = r#"<a:solidFill><a:schemeClr val="phClr"/></a:solidFill>"#;
    let fills = fill.repeat(3);
    let lines = format!(r#"<a:ln w="12700">{fill}</a:ln>"#).repeat(3);
    let effects = "<a:effectStyle><a:effectLst/></a:effectStyle>".repeat(3);
    format!(
        r#"<a:theme {NS} name="Her"><a:themeElements><a:clrScheme name="Her">{colors}</a:clrScheme><a:fontScheme name="Her">{fonts}</a:fontScheme><a:fmtScheme name="Her"><a:fillStyleLst>{fills}</a:fillStyleLst><a:lnStyleLst>{lines}</a:lnStyleLst><a:effectStyleLst>{effects}</a:effectStyleLst><a:bgFillStyleLst>{fills}</a:bgFillStyleLst></a:fmtScheme></a:themeElements></a:theme>"#
    )
}
fn paragraphs(t: &str, size: u32, color: &str, bold: bool) -> String {
    t.split('\n').map(|v|format!(r#"<a:p><a:r><a:rPr lang="zh-CN" sz="{size}" b="{}"><a:solidFill><a:srgbClr val="{color}"/></a:solidFill><a:latin typeface="Calibri"/><a:ea typeface="Microsoft YaHei"/></a:rPr><a:t>{}</a:t></a:r></a:p>"#,u8::from(bold),escape(v))).collect()
}
fn textbox(id: u32, t: &str, y: u32, h: u32, size: u32, color: &str, ph: &str) -> String {
    let placeholder = if ph.is_empty() {
        String::new()
    } else {
        format!(r#"<p:ph type="{ph}"/>"#)
    };
    let content = paragraphs(t, size, color, ph == "title");
    format!(
        r#"<p:sp><p:nvSpPr><p:cNvPr id="{id}" name="Text {id}"/><p:cNvSpPr txBox="1"/><p:nvPr>{placeholder}</p:nvPr></p:nvSpPr><p:spPr><a:xfrm><a:off x="685800" y="{y}"/><a:ext cx="10820400" cy="{h}"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom><a:noFill/></p:spPr><p:txBody><a:bodyPr lIns="0" rIns="0" tIns="0" bIns="0"/><a:lstStyle/>{content}</p:txBody></p:sp>"#
    )
}
fn visual(p: &Page, accent: &str) -> String {
    let (uri, data) = if let Some(t) = &p.table {
        let width = 10820400 / t[0].len();
        let grid = format!(r#"<a:gridCol w="{width}"/>"#).repeat(t[0].len());
        let height = (3560000 / t.len()).min(710000);
        let mut rows = String::new();
        for (i, row) in t.iter().enumerate() {
            rows.push_str(&format!(r#"<a:tr h="{height}">"#));
            for name in row {
                let fg = if i == 0 { "FFFFFF" } else { "182B3F" };
                let bg = if i == 0 {
                    accent
                } else if i % 2 == 0 {
                    "E3EDF1"
                } else {
                    "F3F7F9"
                };
                let cell = paragraphs(name, if t.len() > 8 { 1200 } else { 1600 }, fg, i == 0);
                rows.push_str(&format!(r#"<a:tc><a:txBody><a:bodyPr/><a:lstStyle/>{cell}</a:txBody><a:tcPr anchor="ctr"><a:solidFill><a:srgbClr val="{bg}"/></a:solidFill></a:tcPr></a:tc>"#));
            }
            rows.push_str("</a:tr>");
        }
        (
            "http://schemas.openxmlformats.org/drawingml/2006/table",
            format!("<a:tbl><a:tblPr/><a:tblGrid>{grid}</a:tblGrid>{rows}</a:tbl>"),
        )
    } else if p.chart.is_some() {
        ("http://schemas.openxmlformats.org/drawingml/2006/chart",r#"<c:chart xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" r:id="rId2"/>"#.to_owned())
    } else {
        return String::new();
    };
    format!(
        r#"<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="5" name="Data" descr="{}"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr><p:xfrm><a:off x="685800" y="2311400"/><a:ext cx="10820400" cy="3560000"/></p:xfrm><a:graphic><a:graphicData uri="{uri}">{data}</a:graphicData></a:graphic></p:graphicFrame>"#,
        escape(&p.text)
    )
}
fn compose(plan: &Plan) -> Result<Vec<u8>, String> {
    let mut z = Package::new();
    let mut parts = vec![];
    let mut add = |z: &mut Package, name: &str, kind: &str, body: String| {
        parts.push((name.to_owned(), format!("presentationml.{kind}")));
        z.add(name, &body)
    };
    let master =
        r#"<p:sldMasterIdLst><p:sldMasterId id="2147483648" r:id="rId1"/></p:sldMasterIdLst>"#;
    let mut rel = vec![("slideMaster", "slideMasters/slideMaster1.xml".into())];
    z.add(
        "_rels/.rels",
        rels(&[("officeDocument", "ppt/presentation.xml".into())]),
    )?;
    add(
        &mut z,
        "ppt/slideMasters/slideMaster1.xml",
        "slideMaster",
        format!(
            r#"<p:sldMaster {NS}><p:cSld><p:spTree>{TREE}</p:spTree></p:cSld>{MAP}<p:sldLayoutIdLst><p:sldLayoutId id="2147483649" r:id="rId1"/></p:sldLayoutIdLst></p:sldMaster>"#
        ),
    )?;
    z.add(
        "ppt/slideMasters/_rels/slideMaster1.xml.rels",
        rels(&[
            ("slideLayout", "../slideLayouts/slideLayout1.xml".into()),
            ("theme", "../theme/theme1.xml".into()),
        ]),
    )?;
    add(
        &mut z,
        "ppt/slideLayouts/slideLayout1.xml",
        "slideLayout",
        format!(
            r#"<p:sldLayout {NS} type="blank"><p:cSld name="Blank"><p:spTree>{TREE}</p:spTree></p:cSld></p:sldLayout>"#
        ),
    )?;
    z.add(
        "ppt/slideLayouts/_rels/slideLayout1.xml.rels",
        rels(&[("slideMaster", "../slideMasters/slideMaster1.xml".into())]),
    )?;
    let mut ids = String::new();
    let mut extras = vec![];
    for (&i, p) in &plan.pages {
        let title = textbox(
            2,
            &plan.titles[i - 1],
            440000,
            750000,
            3200,
            &plan.accent,
            "title",
        );
        let vis = visual(p, &plan.accent);
        let body = textbox(
            3,
            &p.text,
            1470000,
            if vis.is_empty() { 4250000 } else { 770000 },
            if vis.is_empty() { 2300 } else { 1800 },
            "23394F",
            "",
        );
        let foot = textbox(
            4,
            &format!(
                "{:02}   /   {:02}      {}",
                i,
                plan.titles.len(),
                p.source.as_deref().unwrap_or("")
            ),
            6210000,
            320000,
            1150,
            "49637B",
            "",
        );
        let mut links = vec![("slideLayout", "../slideLayouts/slideLayout1.xml".into())];
        if let Some(c) = &p.chart {
            links.push(("chart", format!("../charts/chart{i}.xml")));
            extras.push((format!("ppt/charts/chart{i}.xml"), "drawingml.chart".into()));
            chart(&mut z, i, c, &plan.accent)?;
        }
        if let Some(notes) = &p.notes {
            links.push(("notesSlide", format!("../notesSlides/notesSlide{i}.xml")));
            let content = textbox(2, notes, 1300000, 3200000, 1600, "172A38", "body");
            add(
                &mut z,
                &format!("ppt/notesSlides/notesSlide{i}.xml"),
                "notesSlide",
                format!(
                    r#"<p:notes {NS}><p:cSld><p:spTree>{TREE}{content}</p:spTree></p:cSld></p:notes>"#
                ),
            )?;
            z.add(
                &format!("ppt/notesSlides/_rels/notesSlide{i}.xml.rels"),
                rels(&[
                    ("slide", format!("../slides/slide{i}.xml")),
                    ("notesMaster", "../notesMasters/notesMaster1.xml".into()),
                ]),
            )?;
        }
        add(
            &mut z,
            &format!("ppt/slides/slide{i}.xml"),
            "slide",
            format!(
                r#"<p:sld {NS}><p:cSld><p:bg><p:bgPr><a:solidFill><a:srgbClr val="FFFFFF"/></a:solidFill></p:bgPr></p:bg><p:spTree>{TREE}{title}{body}{foot}{vis}</p:spTree></p:cSld></p:sld>"#
            ),
        )?;
        z.add(&format!("ppt/slides/_rels/slide{i}.xml.rels"), rels(&links))?;
        rel.push(("slide", format!("slides/slide{i}.xml")));
        ids.push_str(&format!(
            r#"<p:sldId id="{}" r:id="rId{}"/>"#,
            255 + i,
            rel.len()
        ));
    }
    let mut notes = String::new();
    if plan.pages.values().any(|p| p.notes.is_some()) {
        rel.push(("notesMaster", "notesMasters/notesMaster1.xml".into()));
        notes = format!(
            r#"<p:notesMasterIdLst><p:notesMasterId r:id="rId{}"/></p:notesMasterIdLst>"#,
            rel.len()
        );
        add(
            &mut z,
            "ppt/notesMasters/notesMaster1.xml",
            "notesMaster",
            format!(
                r#"<p:notesMaster {NS}><p:cSld><p:spTree>{TREE}</p:spTree></p:cSld>{MAP}</p:notesMaster>"#
            ),
        )?;
        z.add(
            "ppt/notesMasters/_rels/notesMaster1.xml.rels",
            rels(&[("theme", "../theme/theme1.xml".into())]),
        )?;
    }
    add(
        &mut z,
        "ppt/presentation.xml",
        "presentation.main",
        format!(
            r#"<p:presentation {NS}>{master}{notes}<p:sldIdLst>{ids}</p:sldIdLst><p:sldSz cx="12192000" cy="6858000"/><p:notesSz cx="6858000" cy="9144000"/></p:presentation>"#
        ),
    )?;
    z.add("ppt/_rels/presentation.xml.rels", rels(&rel))?;
    z.add("ppt/theme/theme1.xml", theme(&plan.accent))?;
    parts.push(("ppt/theme/theme1.xml".into(), "theme".into()));
    parts.extend(extras);
    z.add("[Content_Types].xml", types(&parts))?;
    z.finish()
}

fn chart(z: &mut Package, i: usize, c: &Chart, accent: &str) -> Result<(), String> {
    let mut book = Package::new();
    book.add(
        "[Content_Types].xml",
        types(&[
            ("xl/workbook.xml".into(), "spreadsheetml.sheet.main".into()),
            (
                "xl/worksheets/sheet1.xml".into(),
                "spreadsheetml.worksheet".into(),
            ),
        ]),
    )?;
    book.add(
        "_rels/.rels",
        rels(&[("officeDocument", "xl/workbook.xml".into())]),
    )?;
    book.add(
        "xl/_rels/workbook.xml.rels",
        rels(&[("worksheet", "worksheets/sheet1.xml".into())]),
    )?;
    let ns = "http://schemas.openxmlformats.org/spreadsheetml/2006/main";
    book.add("xl/workbook.xml",format!(r#"<workbook xmlns="{ns}" xmlns:r="{REL}"><sheets><sheet name="Data" sheetId="1" r:id="rId1"/></sheets></workbook>"#))?;
    let n = c.values.len();
    let end = n + 1;
    let label = escape(&c.label);
    let mut rows =
        format!(r#"<row r="1"><c r="B1" t="inlineStr"><is><t>{label}</t></is></c></row>"#);
    let mut names = String::new();
    let mut vals = String::new();
    for (j, (name, value)) in c.categories.iter().zip(&c.values).enumerate() {
        let row = j + 2;
        let key = escape(name);
        rows.push_str(&format!(r#"<row r="{row}"><c r="A{row}" t="inlineStr"><is><t>{key}</t></is></c><c r="B{row}"><v>{value}</v></c></row>"#));
        names.push_str(&format!(r#"<c:pt idx="{j}"><c:v>{key}</c:v></c:pt>"#));
        vals.push_str(&format!(r#"<c:pt idx="{j}"><c:v>{value}</c:v></c:pt>"#));
    }
    book.add(
        "xl/worksheets/sheet1.xml",
        format!(r#"<worksheet xmlns="{ns}"><sheetData>{rows}</sheetData></worksheet>"#),
    )?;
    z.add(&format!("ppt/embeddings/data{i}.xlsx"), book.finish()?)?;
    z.add(
        &format!("ppt/charts/_rels/chart{i}.xml.rels"),
        rels(&[("package", format!("../embeddings/data{i}.xlsx"))]),
    )?;
    z.add(&format!("ppt/charts/chart{i}.xml"),format!(r#"<c:chartSpace {NS} xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart">
 <c:chart><c:autoTitleDeleted val="1"/><c:plotArea><c:layout/><c:barChart><c:barDir val="col"/><c:grouping val="clustered"/><c:ser><c:idx val="0"/><c:order val="0"/><c:tx><c:v>{label}</c:v></c:tx>
 <c:spPr><a:solidFill><a:srgbClr val="{accent}"/></a:solidFill></c:spPr>
 <c:cat><c:strRef><c:f>Data!$A$2:$A${end}</c:f><c:strCache><c:ptCount val="{n}"/>{names}</c:strCache></c:strRef></c:cat>
 <c:val><c:numRef><c:f>Data!$B$2:$B${end}</c:f><c:numCache><c:formatCode>General</c:formatCode><c:ptCount val="{n}"/>{vals}</c:numCache></c:numRef></c:val></c:ser>
 <c:axId val="10"/><c:axId val="20"/></c:barChart>
 <c:catAx><c:axId val="10"/><c:scaling><c:orientation val="minMax"/></c:scaling><c:axPos val="b"/><c:crossAx val="20"/></c:catAx>
 <c:valAx><c:axId val="20"/><c:scaling><c:orientation val="minMax"/></c:scaling><c:axPos val="l"/><c:majorGridlines/><c:crossAx val="10"/></c:valAx>
 </c:plotArea></c:chart><c:externalData r:id="rId1"><c:autoUpdate val="0"/></c:externalData></c:chartSpace>"#))
}
