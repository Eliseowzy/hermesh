//! Advisory, version-bound checks for Office saves and attachments, including script outputs.
//! These do not replace the stores' conflict and file validity checks.
use her_tools::ToolCtx;
use serde_json::{Value, json};
use std::path::Path;
use std::time::Duration;

pub(crate) const GUIDANCE: &str = "For Office work use office_visual (doc group) for saved page or range checks. Prefer native creation tools and explicit save requirements. Derive hard checks from the user before editing, never from the result. Keep the user's scope, exclusions, template and still-active earlier instructions. Locate and change the smallest unique field, keeping surrounding wording, units and formatting. For a new file or report, compute derived figures once from the source and use the same results in the prose, tables and charts. Preserve uncertainty. Re-read the actual output, including script outputs, against the requested structure, facts, exclusions and affected areas. Report material warnings and any checks you could not perform. A successful file check alone says nothing about visual quality.";

// Bound extra work on the interactive path. Never pass a partial file to a parser.
const MAX_BYTES: u64 = 32 * 1024 * 1024;

pub(crate) fn report(format: &str, check: &str, status: &str, message: &str) -> Value {
    json!({"format":format,"status":status,"checks":[{"name":check,"status":status,"message":message}]})
}

pub(crate) fn summary(result: &Value) -> String {
    result["checks"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|c| c["message"].as_str())
        .collect::<Vec<_>>()
        .join(" ")
}

fn inspect(format: &str, bytes: Vec<u8>) -> Result<Value, String> {
    let zip = zip::ZipArchive::new(std::io::Cursor::new(&bytes))
        .map_err(|_| "Invalid Office package.".to_string())?;
    if zip.len() > 4096
        || zip
            .decompressed_size()
            .is_none_or(|size| size > 128 * 1024 * 1024)
    {
        return Ok(report(
            format,
            "structure",
            "not_checked",
            "Package exceeds the inspection budget.",
        ));
    }
    drop(zip);
    let mut result = match format {
        "docx" => {
            let word = her_word::Word::open(bytes).map_err(|e| e.to_string())?;
            let outline = word.outline().map_err(|e| e.to_string())?;
            let mut r = report(
                format,
                "structure",
                "passed",
                "Reopened the Word document and read its outline.",
            );
            r["paragraphs"] = json!(outline.len());
            r["comments"] = json!(word.comments().map_err(|e| e.to_string())?.len());
            r["revisions"] = json!(word.revisions().map_err(|e| e.to_string())?.len());
            r
        }
        "pptx" => {
            let deck = her_slide::Deck::open(bytes).map_err(|e| e.to_string())?;
            let diagnostics = deck.check().map_err(|e| e.to_string())?;
            let mut r = if diagnostics.is_empty() {
                report(
                    format,
                    "slide_bounds_and_alt_text",
                    "passed",
                    "Reopened slides and checked supported bounds and alternative text.",
                )
            } else {
                report(
                    format,
                    "slide_bounds_and_alt_text",
                    "warning",
                    &format!(
                        "Slide {}: {} ({} findings).",
                        diagnostics[0].index,
                        diagnostics[0].message,
                        diagnostics.len()
                    ),
                )
            };
            r["diagnostics"] = json!(diagnostics.iter().take(12).collect::<Vec<_>>());
            r
        }
        "xlsx" | "xlsm" => {
            use her_sheet::betteroffice_xlsx::{CellValue, SheetId, Workbook};
            let wb = Workbook::open(&bytes).map_err(|e| e.to_string())?;
            let mut errors = vec![];
            let mut uncached = 0;
            let mut formulas = 0;
            for (i, entry) in wb.sheet_entries().iter().enumerate() {
                let Some(s) = wb.model().sheet(SheetId(i as u32)) else {
                    continue;
                };
                for (at, c) in s.iter_cells() {
                    if c.formula.is_some() {
                        formulas += 1;
                        if matches!(c.value, CellValue::Empty) {
                            uncached += 1;
                        }
                    }
                    if matches!(c.value, CellValue::Error { .. }) && errors.len() < 12 {
                        errors.push(format!(
                            "{}!{}",
                            entry.name,
                            her_sheet::coords::from_bo_cell(at)
                        ));
                    }
                }
            }
            let mut r = if errors.is_empty() && uncached == 0 {
                report(
                    format,
                    "stored_results",
                    "passed",
                    "Reopened the workbook and checked stored cells. Formulas were not recalculated.",
                )
            } else {
                report(
                    format,
                    "stored_results",
                    "warning",
                    &format!(
                        "Stored cell errors: {errors:?}. {uncached} formulas lack cached results. Check recalculation in Excel."
                    ),
                )
            };
            r["formula_count"] = json!(formulas);
            r["needs_recalculation"] = json!(uncached);
            r["error_cells"] = json!(errors);
            r
        }
        _ => return Err("Unsupported extension".into()),
    };
    result["checks"]
        .as_array_mut()
        .unwrap()
        .push(json!({"name":"visual_layout","status":"not_checked"}));
    Ok(result)
}

// Compare package parts the text/cell tools should leave alone. CRCs are used only
// for opaque embedded assets. For XML use text, not serialization or relationship ids.
type Protected = std::collections::BTreeMap<String, String>;
fn protected_parts(bytes: &[u8]) -> Option<Protected> {
    use std::io::Read;
    let mut zip = zip::ZipArchive::new(std::io::Cursor::new(bytes)).ok()?;
    if zip.len() > 4096
        || zip
            .decompressed_size()
            .is_none_or(|s| s > 128 * 1024 * 1024)
    {
        return None;
    }
    let mut parts = Protected::new();
    for i in 0..zip.len() {
        let part = zip.by_index(i).ok()?;
        let name = part.name().ok()?.into_owned();
        if name == "word/document.xml" {
            if part.size() > 8 * 1024 * 1024 {return None}
            let mut xml=String::new();
            part.take(8 * 1024 * 1024 + 1).read_to_string(&mut xml).ok()?;
            parts.extend(author::layout_signatures(&xml)?);
        } else if name.contains("/media/")
            || name.contains("/embeddings/")
            || name.ends_with("/vbaProject.bin")
            || matches!(name.as_str(),"word/styles.xml"|"word/numbering.xml"|"word/_rels/document.xml.rels")
        {
            parts.insert(name, format!("{}:{}", part.size(), part.crc32()));
        } else if name.ends_with(".xml")
            && [
                "word/header",
                "word/footer",
                "ppt/notesSlides/notesSlide",
                "ppt/slideMasters/slideMaster",
            ]
            .iter()
            .any(|p| name.starts_with(p))
        {
            let mut xml = Vec::new();
            part.take(2 * 1024 * 1024 + 1).read_to_end(&mut xml).ok()?;
            if xml.len() > 2 * 1024 * 1024 {
                return None;
            }
            let mut reader = quick_xml::Reader::from_reader(xml.as_slice());
            let mut text = String::new();
            loop {
                match reader.read_event().ok()? {
                    quick_xml::events::Event::Text(t) => text.push_str(t.trim()),
                    quick_xml::events::Event::Eof => break,
                    _ => {}
                }
            }
            parts.insert(name, crate::files::hash(text.as_bytes()));
        }
    }
    Some(parts)
}

pub(crate) async fn baseline(ctx: &ToolCtx, path: &Path) -> Option<Protected> {
    if !matches!(
        path.extension()?.to_str()?.to_ascii_lowercase().as_str(),
        "docx" | "xlsx" | "xlsm" | "pptx"
    ) {
        return None;
    }
    tokio::time::timeout(Duration::from_secs(2), async {
        let file = ctx.env.read_file(path, MAX_BYTES).await.ok()?;
        if file.truncated {
            return None;
        }
        tokio::task::spawn_blocking(move || protected_parts(&file.bytes))
            .await
            .ok()?
    })
    .await
    .ok()
    .flatten()
}

// Keep only the most recent checks for this session, keyed by actual file contents.
#[derive(Default)]
struct Recent(parking_lot::Mutex<std::collections::VecDeque<(String, Value)>>);

pub(crate) async fn verify(
    ctx: &ToolCtx,
    path: &Path,
    expected: Option<&str>,
    original: Option<Protected>,
) -> Option<Value> {
    let format = path.extension()?.to_str()?.to_ascii_lowercase();
    if !matches!(format.as_str(), "docx" | "xlsx" | "xlsm" | "pptx") {
        return None;
    }
    let skipped = |why: &str| report(&format, "structure", "not_checked", why);
    let recent = ctx.session_state.get_or_init(Recent::default);
    let run = async {
        let Ok(file) = ctx.env.read_file(path, MAX_BYTES).await else {
            return skipped("Cannot read the delivery for inspection.");
        };
        if file.truncated {
            return skipped("File exceeds the inspection budget.");
        }
        let ext = format.clone();
        let expected = expected.map(str::to_owned);
        tokio::task::spawn_blocking(move || {
            let hash = crate::files::hash(&file.bytes);
            if expected.as_deref().is_some_and(|sha| sha != hash) {
                return report(
                    &ext,
                    "version",
                    "not_checked",
                    "Attachment changed. The inspected bytes do not match the delivery.",
                );
            }
            if expected.is_some() && let Some((_,r))=recent.0.lock().iter().rev().find(|(key,_)|*key==hash) {
                return r.clone();
            }
            let changed = original.and_then(|prior| {
                let current=protected_parts(&file.bytes)?;
                Some(prior.into_iter().filter_map(|(k,v)| (current.get(&k)!=Some(&v)).then_some(k)).collect::<Vec<_>>())
            });
            let mut result = inspect(&ext, file.bytes).unwrap_or_else(|e| {
                report(
                    &ext,
                    "structure",
                    "failed",
                    &format!(
                        "Could not verify this file: {}",
                        e.chars().take(200).collect::<String>()
                    ),
                )
            });
            if let Some(parts)=changed {
                let warn=!parts.is_empty();
                let msg=if warn { format!("Review changed or missing protected parts: {:?}",parts.iter().take(6).collect::<Vec<_>>()) } else { String::new() };
                if warn && result["status"]=="passed" {result["status"]=json!("warning");}
                result["checks"].as_array_mut().unwrap().push(json!({"name":"protected_parts","status":if warn {"warning"} else {"passed"},"message":msg}));
            }
            result["sha256"] = json!(hash);
            let mut cache=recent.0.lock();
            if cache.len()>=16 {cache.pop_front();}
            cache.push_back((hash,result.clone()));
            result
        })
        .await
        .unwrap_or_else(|_| skipped("The document inspector stopped."))
    };
    Some(
        tokio::time::timeout(Duration::from_secs(5), run)
            .await
            .unwrap_or_else(|_| skipped("Document inspection timed out.")),
    )
}

pub(crate) async fn saved(
    ctx: &ToolCtx,
    path: &Path,
    original: Option<Protected>,
    mut text: String,
    mut details: Value,
) -> her_tools::ToolOutput {
    if let Some(check) = verify(ctx, path, None, original).await {
        text.push('\n');
        text.push_str(&summary(&check));
        details["verification"] = check;
    }
    her_tools::ToolOutput::text(text).with_details(details)
}

pub(crate) async fn inspect_path(
    ctx: &ToolCtx,
    raw: &str,
) -> Result<her_tools::ToolOutput, her_tools::ToolError> {
    let path = ctx.env.resolve(raw);
    let verification = verify(ctx, &path, None, None).await.ok_or_else(|| {
        her_tools::ToolError::InvalidArgs(
            "verify_file requires a saved DOCX, XLSX, XLSM or PPTX path".into(),
        )
    })?;
    Ok(her_tools::ToolOutput::text(summary(&verification))
        .with_details(json!({"path":path,"verification":verification})))
}
#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn corrupt_packages_never_pass_and_reopening_is_not_visual_review() {
        for fmt in ["docx", "pptx", "xlsx"] {
            assert!(inspect(fmt, vec![0; 32]).is_err());
        }
        let r = inspect(
            "docx",
            include_bytes!("../../her-word/tests/fixtures/report.docx").to_vec(),
        )
        .unwrap();
        assert_eq!(r["status"], "passed");
        assert_eq!(r["checks"][1]["status"], "not_checked");
        let r = inspect(
            "pptx",
            include_bytes!("../../her-slide/tests/fixtures/editor.pptx").to_vec(),
        )
        .unwrap();
        assert!(r["diagnostics"].is_array());
        let r = inspect("xlsx",include_bytes!("../../her-sheet/tests/fixtures/absolute_shared_formula.xlsx").to_vec()).unwrap();
        assert!(r["formula_count"].as_u64().unwrap()>0);
        assert_eq!(r["checks"][1]["status"],"not_checked");
    }
}

pub(crate) mod author;
mod facts;
mod package;
pub(crate) mod slides;
pub(crate) mod visual;
pub(crate) mod workbook;

use her_tools::{ToolError, ToolOutput};
use std::path::PathBuf;

fn err(e: impl ToString) -> String {
    e.to_string()
}

fn report_check(path: &Path, result: Value) -> ToolOutput {
    ToolOutput::text(result.to_string()).with_details(json!({"path":path,"verification":result}))
}

pub(crate) async fn read(ctx: &ToolCtx, path: &Path) -> Result<Vec<u8>, ToolError> {
    let data = ctx
        .env
        .read_file(path, MAX_BYTES)
        .await
        .map_err(|e| ToolError::Failed(err(e)))?;
    if data.truncated {
        return Err(ToolError::Failed("Office input exceeds 32 MiB".into()));
    }
    Ok(data.bytes)
}

async fn blocking<T: Send + 'static>(
    run: impl FnOnce() -> Result<T, String> + Send + 'static,
) -> Result<T, ToolError> {
    tokio::task::spawn_blocking(run)
        .await
        .map_err(|e| ToolError::Failed(err(e)))?
        .map_err(ToolError::Failed)
}

// A draft/export is a new file. Even a racing writer must not be replaced.
async fn publish(
    ctx: &ToolCtx,
    path: PathBuf,
    bytes: Vec<u8>,
    check: Value,
) -> Result<ToolOutput, ToolError> {
    ctx.env
        .check_write(&path)
        .await
        .map_err(|e| ToolError::Failed(err(e)))?;
    let target = path.clone();
    let hash = crate::files::hash(&bytes);
    blocking(move || {
        use std::io::Write;
        let parent = target.parent().ok_or("Missing output directory")?;
        std::fs::create_dir_all(parent).map_err(err)?;
        let mut tmp = tempfile::NamedTempFile::new_in(parent).map_err(err)?;
        tmp.write_all(&bytes).map_err(err)?;
        tmp.persist_noclobber(&target).map_err(err)?;
        Ok(())
    })
    .await?;
    let details = json!({"path":path,"saved":true,"sha256":hash,"verification":check});
    Ok(ToolOutput::text(details.to_string()).with_details(details))
}

fn require(result: Value) -> Result<Value, String> {
    if result["issues"].as_array().is_some_and(|v| !v.is_empty()) {
        return Err(format!(
            "Not saved. Fix the requirements in this draft: {}",
            result["issues"]
        ));
    }
    Ok(result)
}

#[cfg(test)]
mod workflow_tests;
