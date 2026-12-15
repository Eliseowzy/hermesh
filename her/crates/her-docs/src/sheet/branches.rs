//! Validate typed branch operations inside the document worker. Clients cannot
//! supply OOXML, paths, internal actor numbers or a forged causal vector.
use super::*;
use bo::structure_merge::{Axis as Track, Branch, Change, Replica, SheetKey};
use her_protocol::doc::{XlsxBranch, XlsxConflict, XlsxEdit};
use ring::digest::{SHA256, digest};

pub(crate) fn baseline_digest(source: &[u8]) -> String {
    digest(&SHA256, source)
        .as_ref()
        .iter()
        .map(|b| format!("{b:02x}"))
        .collect()
}

// Sheet protection and workbook structure protection are independent in Excel.
// Refuse rearranging tabs if the package cannot prove that it is unlocked.
fn tabs_unlocked(bytes: &[u8]) -> Result<bool, String> {
    use quick_xml::{Reader, events::Event};
    use std::io::{Cursor, Read};
    let invalid = || format!("{REFUSED}cannot verify workbook protection");
    let mut archive = zip::ZipArchive::new(Cursor::new(bytes)).map_err(|_| invalid())?;
    let mut part = archive.by_name("xl/workbook.xml").map_err(|_| invalid())?;
    if part.size() > 8 * 1024 * 1024 {
        return Err(invalid());
    }
    let mut xml = Vec::new();
    part.read_to_end(&mut xml).map_err(|_| invalid())?;
    let mut reader = Reader::from_reader(xml.as_slice());
    loop {
        match reader.read_event().map_err(|_| invalid())? {
            Event::Start(e) | Event::Empty(e)
                if e.local_name().as_ref() == "workbookProtection" =>
            {
                for attribute in e.attributes() {
                    let attribute = attribute.map_err(|_| invalid())?;
                    if attribute.key.as_ref() == "lockStructure"
                        && !matches!(attribute.value.as_ref(), "false" | "0")
                    {
                        return Ok(false);
                    }
                }
            }
            Event::Eof => return Ok(true),
            _ => (),
        }
    }
}

fn operation(
    book: &Workbook,
    edit: &XlsxEdit,
    named: bool,
    selectors: &mut Vec<Option<String>>,
) -> Result<(SheetId, Change), String> {
    let sheet = match edit {
        XlsxEdit::Input { sheet, .. }
        | XlsxEdit::RenameSheet { sheet, .. }
        | XlsxEdit::DeleteSheet { sheet }
        | XlsxEdit::MoveSheet { sheet, .. } => sheet,
        XlsxEdit::Structure { change } => &change.sheet,
        XlsxEdit::AddSheet { at, name } => {
            selectors.push(None);
            return Ok((SheetId(*at), Change::AddSheet { name: name.clone() }));
        }
    };
    let sid = if named {
        selectors.push(Some(sheet.clone()));
        SheetId(0) // replay_named binds it against the author's visible sheets.
    } else {
        let (sid, kind) = resolve_sheet(book, sheet)?;
        if kind != XlsxSheetKind::Worksheet || book.is_sheet_protected(sid) {
            return Err(format!("{REFUSED}not an editable worksheet: {sheet}"));
        }
        sid
    };
    let op = match edit {
        XlsxEdit::AddSheet { .. } => unreachable!(),
        XlsxEdit::RenameSheet { name, .. } => Change::RenameSheet { name: name.clone() },
        XlsxEdit::DeleteSheet { .. } => Change::DeleteSheet,
        XlsxEdit::MoveSheet { to, .. } => Change::MoveSheet { to: *to },
        XlsxEdit::Input { cell, input, .. } => {
            let at = CellRef::parse(cell).ok_or_else(|| format!("{REFUSED}invalid cell {cell}"))?;
            if input.len() > 131072 || input != &clean_text(input) {
                return Err(format!("{REFUSED}invalid cell content"));
            }
            Change::Input {
                at: to_bo_cell(at),
                input: input.clone(),
            }
        }
        XlsxEdit::Structure { change } => {
            let at = change
                .at
                .checked_sub(1)
                .ok_or_else(|| format!("{REFUSED}expected a 1-based position"))?;
            let count = change.count;
            if !(1..=MAX_STRUCTURE).contains(&count) {
                return Err(format!("{REFUSED}invalid structure count"));
            }
            match change.kind {
                StructureKind::InsertRows => Change::Insert {
                    axis: Track::Row,
                    at,
                    count,
                },
                StructureKind::InsertColumns => Change::Insert {
                    axis: Track::Column,
                    at,
                    count,
                },
                StructureKind::DeleteRows => Change::Delete {
                    axis: Track::Row,
                    at,
                    count,
                },
                StructureKind::DeleteColumns => Change::Delete {
                    axis: Track::Column,
                    at,
                    count,
                },
            }
        }
    };
    Ok((sid, op))
}

impl Sheets {
    pub fn merge(
        &self,
        handle: u64,
        source: &Path,
        expected: &str,
        batches: &[XlsxBranch],
        after: &Path,
    ) -> Result<Vec<XlsxConflict>, String> {
        if !matches!(self.docs.get(&handle), Some(Open::Xlsx(_))) {
            return Err(format!("{REFUSED}not an open workbook"));
        }
        let bytes = std::fs::read(source).map_err(|e| e.to_string())?;
        if baseline_digest(&bytes) != expected {
            return Err(format!("{REFUSED}damaged offline checkpoint"));
        }
        let mut peer =
            Replica::open(&bytes, 0, CalculationOptions::default()).map_err(bo_refusal)?;
        let mut branches = Vec::new();
        let mut authors = HashMap::new();
        let mut origin = HashMap::new();
        let mut selectors = Vec::new();
        let sheet_changes = batches
            .iter()
            .flat_map(|b| &b.edits)
            .filter(|e| !matches!(e, XlsxEdit::Input { .. } | XlsxEdit::Structure { .. }))
            .count();
        let named = sheet_changes > 0;
        // Moving tabs can expose a different sheet at a previously editable index.
        if named
            && (sheet_changes > 256
                || !tabs_unlocked(&bytes)?
                || peer
                    .workbook()
                    .sheet_entries()
                    .iter()
                    .enumerate()
                    .any(|(i, s)| {
                        s.kind.is_some_and(|k| k != XlsxSheetKind::Worksheet)
                            || peer.workbook().is_sheet_protected(SheetId(i as u32))
                    }))
        {
            return Err(format!(
                "{REFUSED}unsupported sheet layout or too many sheet changes"
            ));
        }
        for batch in batches {
            let actor = if batch.batch_id.is_empty() {
                0
            } else {
                let hash = digest(&SHA256, batch.batch_id.as_bytes());
                let id = u64::from_be_bytes(hash.as_ref()[..8].try_into().unwrap());
                if id == 0 || authors.insert(id, &batch.batch_id).is_some() {
                    return Err(format!("{REFUSED}duplicate actor"));
                }
                id
            };
            if actor != 0 {
                origin.insert(actor, &batch.edits);
            }
            let edits = batch
                .edits
                .iter()
                .map(|e| operation(peer.workbook(), e, named, &mut selectors))
                .collect::<Result<Vec<_>, _>>()?;
            branches.push(Branch {
                actor,
                observed: batch.base_revision as usize,
                edits,
            });
        }
        peer.replay_named(branches, &selectors)
            .map_err(bo_refusal)?;
        let conflicts = peer
            .conflicts()
            .iter()
            .map(|c| {
                let key = c
                    .target
                    .inserted_sheet
                    .map_or(SheetKey::Base(c.target.sheet), SheetKey::Inserted);
                let sheet = peer
                    .workbook()
                    .model()
                    .sheets
                    .iter()
                    .enumerate()
                    .find(|(i, _)| peer.sheet_key(SheetId(*i as u32)).ok() == Some(key))
                    .map(|(_, s)| s.name.clone())
                    .unwrap_or_else(|| format!("#REF! {key:?}"));
                let edit = origin
                    .get(&c.author.actor)
                    .and_then(|edits| edits.get(c.author.sequence as usize - 1));
                let cell = match (c.target.row.insertion, c.target.column.insertion) {
                    _ if edit.is_some_and(|e| !matches!(e, XlsxEdit::Input { .. })) => {
                        String::new()
                    }
                    (None, None) => {
                        CellRef::new(c.target.row.offset + 1, c.target.column.offset + 1)
                            .to_string()
                    }
                    _ => format!("#{}:{}", c.target.row.offset, c.target.column.offset),
                };
                let evidence_json = serde_json::to_string(&(c, authors.get(&c.author.actor), edit))
                    .map_err(|e| e.to_string())?;
                Ok::<_, String>(XlsxConflict {
                    sheet,
                    cell,
                    input: c.input.clone(),
                    evidence_json,
                })
            })
            .collect::<Result<Vec<_>, _>>()?;
        let (saved, warnings) = peer.workbook().save_with_warnings().map_err(bo_refusal)?;
        if !warnings.is_empty() {
            return Err(format!("{REFUSED}unsafe offline merge: {warnings:?}"));
        }
        crate::atomic::write(after, &saved).map_err(|e| e.to_string())?;
        Ok(conflicts)
    }
}

#[cfg(test)]
mod tests {
    use std::io::{Cursor, Write};

    #[test]
    fn tab_edits_refuse_workbook_protection_even_with_unprotected_sheets() {
        let mut zip = zip::ZipWriter::new(Cursor::new(Vec::new()));
        zip.start_file("xl/workbook.xml", zip::write::SimpleFileOptions::default())
            .unwrap();
        zip.write_all(br#"<x:workbook xmlns:x="urn:example"><x:workbookProtection lockStructure="1"/></x:workbook>"#).unwrap();
        assert!(!super::tabs_unlocked(&zip.finish().unwrap().into_inner()).unwrap());
        assert!(super::tabs_unlocked(b"corrupt").is_err());
    }
}
