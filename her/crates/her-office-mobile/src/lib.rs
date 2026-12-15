//! Local previews, replica edits and offline workbook exports. No path, credentials, networking or file writes cross the ABI.
use std::ffi::{CString, c_char};

use base64::{Engine as _, engine::general_purpose::STANDARD as B64};
use her_protocol::doc::{StructureKind, XlsxEdit};
use her_sheet::{
    betteroffice_xlsx::{
        CalculationOptions, SheetId, XlsxSheetKind,
        structure_merge::{Axis, Branch, Change, Replica},
    },
    cellref::{CellRef, Rect},
    coords::{from_bo_cell, to_bo_cell, to_bo_range},
    heuristics::format_cell_display,
};
use serde::Deserialize;
use serde_json::{Value, json};

#[derive(Deserialize)]
#[serde(tag = "format", rename_all = "lowercase")]
enum Request {
    #[serde(rename = "open_document")]
    OpenDocument {
        docx: bool,
    },
    Replace {
        docx: bool,
        client: u64,
        state: String,
        base: Option<String>,
        find: String,
        text: String,
    },
    #[serde(rename = "export_document")]
    ExportDocument {
        docx: bool,
        state: String,
    },
    Docx {
        page: u32,
        state: String,
    },
    Pptx {
        page: u32,
        state: String,
    },
    #[serde(rename = "export_xlsx")]
    ExportXlsx {
        edits: Vec<XlsxEdit>,
    },
    Xlsx {
        sheet: String,
        range: String,
        edits: Vec<XlsxEdit>,
    },
}

fn display(e: impl std::fmt::Display) -> String {
    e.to_string()
}

fn run(source: &[u8], request: &[u8]) -> Result<Value, String> {
    if source.is_empty() || source.len() > 16 * 1024 * 1024 || request.len() > 32 * 1024 * 1024 {
        return Err("Office preview exceeds device budget".into());
    }
    let params: Request = serde_json::from_slice(request).map_err(display)?;
    let (png, total) = match params {
        // A standalone file has no Host snapshot. Bootstrap the complete
        // schema before assigning a distinct Yrs writer, as office/open does.
        Request::OpenDocument { docx } => {
            let state = if docx {
                her_word::Word::open(source.to_vec())
                    .map_err(display)?
                    .encode_state()
            } else {
                her_slide::Deck::open(source.to_vec())
                    .map_err(display)?
                    .encode_state()
            };
            return Ok(json!({"state": B64.encode(state)}));
        }
        Request::Replace {
            docx,
            client,
            state,
            base,
            find,
            text,
        } => {
            if !(2..(1u64 << 53)).contains(&client)
                || find.is_empty()
                || text == find
                || find.len() > 16384
                || text.len() > 16384
                || text.chars().any(char::is_control)
            {
                return Err("invalid replacement".into());
            }
            let state = B64.decode(state).map_err(display)?;
            let base = base.map(|v| B64.decode(v)).transpose().map_err(display)?;
            let unique = "expected one matching text in the document";
            let (base, state, vector, update) = if docx {
                use her_word::{EditBatch, EditMode, WordOp};
                let doc = her_word::Word::open(source.to_vec()).map_err(display)?;
                doc.apply_update(&state).map_err(display)?;
                let matches = doc.find(&find, 2).map_err(display)?;
                let [hit] = matches.as_slice() else {
                    return Err(unique.into());
                };
                let base = base.unwrap_or_else(|| doc.state_vector());
                doc.apply_as(
                    &EditBatch {
                        mode: EditMode::Direct,
                        author: "Hermesh".into(),
                        note: String::new(),
                        edits: vec![WordOp::ReplaceText {
                            paragraph: hit.paragraph.clone(),
                            find,
                            replace: text,
                        }],
                    },
                    client,
                )
                .map_err(display)?;
                doc.save().map_err(display)?;
                let update = doc.encode_diff(&base).map_err(display)?;
                (base, doc.encode_state(), doc.state_vector(), update)
            } else {
                let deck =
                    her_slide::Deck::peer(source.to_vec(), &state, client).map_err(display)?;
                if deck.find_text(&find).map_err(display)?.len() != 1 {
                    return Err(unique.into());
                }
                let base = base.unwrap_or_else(|| deck.state_vector());
                deck.replace_text(&find, &text).map_err(display)?;
                deck.save().map_err(display)?;
                let update = deck.encode_diff(&base).map_err(display)?;
                (base, deck.encode_state(), deck.state_vector(), update)
            };
            return Ok(json!({"base":B64.encode(base), "state":B64.encode(state),
                "state_vector":B64.encode(vector), "update":B64.encode(update)}));
        }
        Request::ExportDocument { docx, state } => {
            let state = B64.decode(state).map_err(display)?;
            let bytes = if docx {
                let word = her_word::Word::open(source.to_vec()).map_err(display)?;
                word.apply_update(&state).map_err(display)?;
                word.save().map_err(display)?
            } else {
                let deck = her_slide::Deck::open(source.to_vec()).map_err(display)?;
                deck.apply_update(&state).map_err(display)?;
                deck.save().map_err(display)?
            };
            return Ok(json!({"document": B64.encode(bytes)}));
        }
        Request::Docx { page, state } => {
            let word = her_word::Word::open(source.to_vec()).map_err(display)?;
            word.apply_update(&B64.decode(state).map_err(display)?)
                .map_err(display)?;
            her_word::render_page_with_count(&word.save().map_err(display)?, page, 1.5)
                .map_err(display)?
        }
        Request::Pptx { page, state } => {
            let deck = her_slide::Deck::open(source.to_vec()).map_err(display)?;
            deck.apply_update(&B64.decode(state).map_err(display)?)
                .map_err(display)?;
            let index = page.checked_sub(1).ok_or("invalid slide")?;
            (
                deck.render_png(index as usize, 1280).map_err(display)?,
                deck.slide_count() as u32,
            )
        }
        Request::ExportXlsx { edits } => {
            let peer = replay(source, edits)?;
            let (bytes, warnings) = peer.workbook().save_with_warnings().map_err(display)?;
            if !warnings.is_empty() {
                return Err(format!("unsafe offline export: {warnings:?}"));
            }
            return Ok(json!({"xlsx": B64.encode(bytes)}));
        }
        Request::Xlsx {
            sheet,
            range,
            edits,
        } => return tile(source, &sheet, &range, edits),
    };
    Ok(json!({"png":B64.encode(png),"total":total}))
}

fn tile(source: &[u8], sheet: &str, range: &str, edits: Vec<XlsxEdit>) -> Result<Value, String> {
    let rect = Rect::parse(range).ok_or("invalid range")?;
    if u64::from(rect.last.row - rect.first.row + 1) * u64::from(rect.last.col - rect.first.col + 1)
        > 10000
    {
        return Err("tile too large".into());
    }
    let peer = replay(source, edits)?;
    let sid = peer
        .workbook()
        .sheet_entries()
        .iter()
        .position(|e| {
            e.name == sheet
                && e.kind.unwrap_or(XlsxSheetKind::Worksheet) == XlsxSheetKind::Worksheet
        })
        .map(|i| SheetId(i as u32))
        .ok_or("unknown worksheet")?;
    let book = peer.workbook();
    let model = book.model().sheet(sid).ok_or("missing worksheet")?;
    let cells:Vec<_>=model.cells_in_range(to_bo_range(rect)).map(|(at,c)|{
        let text=format_cell_display(book,sid,at).0;
        json!({"cell":from_bo_cell(at).to_string(),"text":text,"formula":c.formula.as_ref().map(|f|format!("={}",f.trim_start_matches('=')))})
    }).collect();
    Ok(json!({"cells":cells}))
}

fn replay(source: &[u8], edits: Vec<XlsxEdit>) -> Result<Replica, String> {
    if edits.len() > 10000 {
        return Err("draft too large".into());
    }
    let mut peer = Replica::open(source, 1, CalculationOptions::default()).map_err(display)?;
    let entries = peer.workbook().sheet_entries();
    let resolve = |name: &str| {
        entries
            .iter()
            .position(|e| {
                e.name == name
                    && e.kind.unwrap_or(XlsxSheetKind::Worksheet) == XlsxSheetKind::Worksheet
            })
            .map(|i| SheetId(i as u32))
            .ok_or("unknown worksheet")
    };
    let mut changes = Vec::new();
    for edit in edits {
        let (target, change) = match edit {
            XlsxEdit::Input { sheet, cell, input } => {
                let at = to_bo_cell(CellRef::parse(&cell).ok_or("invalid cell")?);
                if input.len() > 131072
                    || input
                        .chars()
                        .any(|c| c.is_control() && !matches!(c, '\t' | '\n'))
                {
                    return Err("invalid input".into());
                }
                (resolve(&sheet)?, Change::Input { at, input })
            }
            XlsxEdit::Structure { change } => {
                use StructureKind::*;
                let axis = if matches!(change.kind, InsertRows | DeleteRows) {
                    Axis::Row
                } else {
                    Axis::Column
                };
                let at = change.at.checked_sub(1).ok_or("invalid position")?;
                let count = change.count;
                if !(1..=10000).contains(&count) {
                    return Err("invalid count".into());
                }
                let op = if matches!(change.kind, InsertRows | InsertColumns) {
                    Change::Insert { axis, at, count }
                } else {
                    Change::Delete { axis, at, count }
                };
                (resolve(&change.sheet)?, op)
            }
            _ => return Err("unsupported mobile edit".into()),
        };
        if peer.workbook().is_sheet_protected(target) {
            return Err("protected worksheet".into());
        }
        changes.push((target, change));
    }
    if !changes.is_empty() {
        peer.replay(vec![Branch {
            actor: 1,
            observed: 0,
            edits: changes,
        }])
        .map_err(display)?;
        if !peer.conflicts().is_empty() {
            return Err("unresolved references in draft".into());
        }
    }
    Ok(peer)
}

/// # Safety
/// Both input buffers must be readable for their stated lengths for this call.
/// Release the returned UTF-8 JSON exactly once with hermesh_office_free.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn hermesh_office_preview(
    source: *const u8,
    len: usize,
    request: *const u8,
    size: usize,
) -> *mut c_char {
    if source.is_null() || request.is_null() {
        return std::ptr::null_mut();
    }
    let result = std::panic::catch_unwind(|| {
        // SAFETY: the platform adapter pins the input buffers until return.
        unsafe {
            run(
                std::slice::from_raw_parts(source, len),
                std::slice::from_raw_parts(request, size),
            )
        }
    })
    .unwrap_or_else(|_| Err("Office preview failed".into()))
    .unwrap_or_else(|e| json!({"error":e}));
    CString::new(result.to_string()).map_or(std::ptr::null_mut(), CString::into_raw)
}

/// # Safety
/// ptr must be null or a live string returned by hermesh_office_preview.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn hermesh_office_free(ptr: *mut c_char) {
    if !ptr.is_null() {
        // SAFETY: ownership is returned to Rust exactly once.
        drop(unsafe { CString::from_raw(ptr) });
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn device_replacements_survive_restart_and_sync_to_host() {
        let source = include_bytes!("../../her-word/tests/fixtures/report.docx");
        let slides = include_bytes!("../../her-slide/tests/fixtures/editor.pptx");
        let word = her_word::Word::open(source.to_vec()).unwrap();
        let deck = her_slide::Deck::open(slides.to_vec()).unwrap();
        for (bytes, docx, state, find) in [
            (source.as_slice(), true, word.encode_state(), "百分之十"),
            (
                slides.as_slice(),
                false,
                deck.encode_state(),
                "Quarterly review",
            ),
        ] {
            let mut req = json!({"format":"replace","docx":docx,"client":42784,"state":B64.encode(state),"find":find,"text":"Offline"});
            let first = run(bytes, req.to_string().as_bytes()).unwrap();
            req["state"] = first["state"].clone();
            req["base"] = first["base"].clone();
            assert!(run(bytes, req.to_string().as_bytes()).is_err());
            req["find"] = json!("Offline");
            req["text"] = json!("Reopened");
            let second = run(bytes, req.to_string().as_bytes()).unwrap();
            let export = json!({"format":"export_document","docx":docx,"state":second["state"]});
            let result = run(bytes, export.to_string().as_bytes()).unwrap();
            let copy = B64.decode(result["document"].as_str().unwrap()).unwrap();
            let init = json!({"format":"open_document","docx":docx});
            let restored = run(&copy, init.to_string().as_bytes()).unwrap();
            let edit = json!({"format":"replace","state":restored["state"],"docx":docx,"client":15973,"find":"Reopened","text":"Third"});
            assert!(run(&copy, edit.to_string().as_bytes()).is_ok());
            let update = B64.decode(second["update"].as_str().unwrap()).unwrap();
            if docx {
                let exported = her_word::Word::open(copy).unwrap();
                assert_eq!(exported.find("Reopened", 2).unwrap().len(), 1);
                for _ in 0..2 {
                    word.apply_update(&update).unwrap();
                }
                let saved = her_word::Word::open(word.save().unwrap()).unwrap();
                assert_eq!(saved.find("Reopened", 2).unwrap().len(), 1);
            } else {
                let exported = her_slide::Deck::open(copy).unwrap();
                assert_eq!(exported.find_text("Reopened").unwrap().len(), 1);
                for _ in 0..2 {
                    deck.apply_update(&update).unwrap();
                }
                let saved = her_slide::Deck::open(deck.save().unwrap()).unwrap();
                assert_eq!(saved.find_text("Reopened").unwrap().len(), 1);
            }
        }
    }

    #[test]
    fn device_pages_render_recovered_host_state() {
        let doc = include_bytes!("../../her-word/tests/fixtures/report.docx");
        let deck = include_bytes!("../../her-slide/tests/fixtures/editor.pptx");
        let word = her_word::Word::open(doc.to_vec()).unwrap();
        let slides = her_slide::Deck::open(deck.to_vec()).unwrap();
        for (source, format, state) in [
            (doc.as_slice(), "docx", word.encode_state()),
            (deck.as_slice(), "pptx", slides.encode_state()),
        ] {
            let params = json!({"format":format,"page":1,"state":B64.encode(state)});
            let value = run(source, params.to_string().as_bytes()).unwrap();
            assert!(value["total"].as_u64().unwrap() > 0);
            assert!(value["png"].as_str().unwrap().starts_with("iVBOR"));
        }
    }
    #[test]
    fn renders_replayed_device_draft_through_abi() {
        let bytes = include_bytes!("../../her-sheet/tests/fixtures/structure_model.xlsx");
        let params = json!({"format":"xlsx","sheet":"Model","range":"A1:B5","edits":[
            {"op":"input","sheet":"Model","cell":"B3","input":"offline"},
            {"op":"structure","change":{"sheet":"Model","kind":"insert_rows","at":2,"count":1}}
        ]})
        .to_string();
        let mut export: Value = serde_json::from_str(&params).unwrap();
        export["format"] = json!("export_xlsx");
        let copy = run(bytes, export.to_string().as_bytes()).unwrap();
        let saved = B64.decode(copy["xlsx"].as_str().unwrap()).unwrap();
        let reopened = tile(&saved, "Model", "A1:B5", vec![]).unwrap();
        assert!(
            reopened["cells"]
                .as_array()
                .unwrap()
                .iter()
                .any(|c| c["cell"] == "B4" && c["text"] == "offline")
        );
        // SAFETY: input slices stay alive until the call finishes.
        unsafe {
            let p =
                hermesh_office_preview(bytes.as_ptr(), bytes.len(), params.as_ptr(), params.len());
            assert!(!p.is_null());
            let value: Value =
                serde_json::from_slice(std::ffi::CStr::from_ptr(p).to_bytes()).unwrap();
            hermesh_office_free(p);
            assert!(
                value["cells"]
                    .as_array()
                    .unwrap()
                    .iter()
                    .any(|c| c["cell"] == "B4" && c["text"] == "offline")
            );
        }
    }
}
