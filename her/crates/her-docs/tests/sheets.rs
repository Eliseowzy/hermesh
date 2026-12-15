//! Workbooks through the DocStore (spreadsheet-design §6, §10): a CSV read a range at a time,
//! edited, taken back and forward, saved; a change on disk guarded; a legacy .xls read only.

use std::path::Path;

use her_docs::DocError;
use her_docs::DocStore;
use her_docs::Launcher;
use her_protocol::doc::CellInput;
use her_protocol::doc::DocFormat;
use her_protocol::doc::SheetOp;

fn store(dir: &Path) -> DocStore {
    DocStore::new(dir.join("docs"), Launcher::Thread)
}

fn set(cell: &str, text: &str) -> SheetOp {
    SheetOp::SetValue { sheet: "people".into(), cell: cell.into(), value: CellInput::Text(text.into()) }
}

#[tokio::test]
async fn a_csv_is_read_by_range_edited_undone_and_saved() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("people.csv");
    let mut body = String::from("name,code\r\n");
    for i in 1..=500 {
        body.push_str(&format!("n{i},{i:06}\r\n"));
    }
    std::fs::write(&path, &body).unwrap();
    let docs = store(dir.path());
    let (doc, _token) = docs.open(&path, None, "s1").await.unwrap();
    let info = doc.info();
    assert_eq!(info.format, DocFormat::Csv);
    assert_eq!(info.sheets[0].used.as_deref(), Some("A1:B501"));

    // Only the rows asked for, leading zeros kept.
    let cells = docs.cells(&doc, "people", "A300:B301").await.unwrap();
    let shown: Vec<(String, String)> = cells.cells.iter().map(|c| (c.cell.clone(), c.text.clone())).collect();
    assert_eq!(shown, [("A300".into(), "n299".into()), ("B300".into(), "000299".into()), ("A301".into(), "n300".into()), ("B301".into(), "000300".into())]);

    // An edit, its control characters dropped; then undone and redone.
    let (rev, impact, dirty) = docs.apply(&doc, "s1", vec![set("A2", "Ann\u{7}e")], Some(0), false).await.unwrap();
    assert_eq!((rev, dirty), (1, true));
    assert_eq!(impact.edited[0].after_text, "Anne");
    assert!(matches!(docs.apply(&doc, "s1", vec![set("A3", "x")], Some(0), false).await, Err(DocError::Stale { base: 0, now: 1 })));
    let text_at = |cells: her_docs::sheet::Cells| cells.cells.first().map(|c| c.text.clone());
    docs.undo(&doc).await.unwrap();
    assert_eq!(text_at(docs.cells(&doc, "people", "A2").await.unwrap()).as_deref(), Some("n1"));
    assert!(!doc.info().dirty);
    docs.redo(&doc).await.unwrap();
    assert_eq!(text_at(docs.cells(&doc, "people", "A2").await.unwrap()).as_deref(), Some("Anne"));
    assert!(matches!(docs.redo(&doc).await, Err(DocError::NotEditable(m)) if m == "nothing to redo"));

    // Formulas are refused in a CSV.
    let formula = SheetOp::SetFormula { sheet: "people".into(), cell: "C1".into(), formula: "=1+1".into() };
    assert!(matches!(docs.apply(&doc, "s1", vec![formula], None, false).await, Err(DocError::Refused(_))));

    // Saved in place: only the edited row changed, line endings and all.
    let (info, written) = docs.save(&doc, None, false).await.unwrap();
    assert!(!info.dirty);
    assert_eq!(written.values, 1);
    let saved = std::fs::read_to_string(&path).unwrap();
    assert_eq!(saved, body.replacen("n1,000001", "Anne,000001", 1));
    let beside: Vec<_> = std::fs::read_dir(dir.path()).unwrap().map(|e| e.unwrap().file_name().into_string().unwrap()).filter(|n| n.contains("partial")).collect();
    assert!(beside.is_empty(), "{beside:?}");

    // Changed on disk since: saving over it needs force; saving as another kind is refused.
    docs.apply(&doc, "s1", vec![set("A3", "Bob")], None, false).await.unwrap();
    std::thread::sleep(std::time::Duration::from_millis(20));
    std::fs::write(&path, "name,code\r\nother,1\r\n").unwrap();
    assert!(matches!(docs.save(&doc, None, false).await, Err(DocError::Conflict(_))));
    assert!(matches!(docs.save(&doc, Some(&dir.path().join("people.xlsx")), false).await, Err(DocError::Refused(_))));
    docs.save(&doc, None, true).await.unwrap();
    assert!(std::fs::read_to_string(&path).unwrap().contains("Bob,000002"));
}

#[tokio::test]
async fn a_legacy_xls_is_read_only_and_other_files_are_refused() {
    let dir = tempfile::tempdir().unwrap();
    let fixture = Path::new(env!("CARGO_MANIFEST_DIR")).join("../her-sheet/tests/fixtures/legacy.xls");
    let path = dir.path().join("legacy.xls");
    std::fs::copy(fixture, &path).unwrap();
    let docs = store(dir.path());
    let (doc, _) = docs.open(&path, None, "s1").await.unwrap();
    let info = doc.info();
    assert_eq!(info.format, DocFormat::Xls);
    assert!(!info.save_in_place);
    let sheet = info.sheets[0].name.clone();
    assert!(!docs.cells(&doc, &sheet, "A1:Z100").await.unwrap().cells.is_empty());
    let op = SheetOp::SetValue { sheet: sheet.clone(), cell: "A1".into(), value: CellInput::Number(1.0) };
    assert!(matches!(docs.apply(&doc, "s1", vec![op], None, false).await, Err(DocError::Refused(_))));
    assert!(matches!(docs.save(&doc, None, true).await, Err(DocError::Refused(_))));

    let fake = dir.path().join("fake.xls");
    std::fs::write(&fake, "not a workbook").unwrap();
    assert!(matches!(docs.open(&fake, None, "s1").await, Err(DocError::Unsupported(_))));
}

/// Rows and columns inserted and deleted, undone back to the copy before, redone; a range sorted.
#[tokio::test]
async fn structure_and_sort_go_through_the_history() {
    use her_protocol::doc::SheetStructure;
    use her_protocol::doc::StructureKind;
    let dir = tempfile::tempdir().unwrap();
    let csv = dir.path().join("people.csv");
    std::fs::write(&csv, "name,n\nb,2\na,3\nc,1\n").unwrap();
    let wb = dir.path().join("model.xlsx");
    std::fs::copy(format!("{}/../her-sheet/tests/fixtures/structure_model.xlsx", env!("CARGO_MANIFEST_DIR")), &wb).unwrap();
    let docs = store(dir.path());
    let texts = |c: her_docs::sheet::Cells| c.cells.iter().map(|c| c.text.clone()).collect::<Vec<_>>();

    let (doc, _) = docs.open(&csv, None, "s1").await.unwrap();
    let ops = docs.sort_ops(&doc, "people", "A1:B4", "B", false, true).await.unwrap();
    docs.apply(&doc, "s1", ops, None, false).await.unwrap();
    assert_eq!(texts(docs.cells(&doc, "people", "A1:A4").await.unwrap()), ["name", "c", "b", "a"]);
    let change = SheetStructure { sheet: "people".into(), kind: StructureKind::DeleteRows, at: 2, count: 1 };
    docs.structure(&doc, "s1", change, None).await.unwrap();
    assert_eq!(texts(docs.cells(&doc, "people", "A1:A4").await.unwrap()), ["name", "b", "a"]);
    assert_eq!(doc.info().sheets[0].used.as_deref(), Some("A1:B3"));
    docs.undo(&doc).await.unwrap();
    assert_eq!(texts(docs.cells(&doc, "people", "A1:A4").await.unwrap()), ["name", "c", "b", "a"]);
    docs.redo(&doc).await.unwrap();
    assert_eq!(texts(docs.cells(&doc, "people", "A1:A4").await.unwrap()), ["name", "b", "a"]);

    let (doc, _) = docs.open(&wb, None, "s1").await.unwrap();
    let change = SheetStructure { sheet: "Model".into(), kind: StructureKind::InsertRows, at: 1, count: 2 };
    docs.structure(&doc, "s1", change, None).await.unwrap();
    let out = docs.cells(&doc, "Out", "A1").await.unwrap();
    assert_eq!(out.cells[0].formula.as_deref(), Some("=Model!B8+SUM(Model!B3:B12)"));
    docs.undo(&doc).await.unwrap();
    let out = docs.cells(&doc, "Out", "A1").await.unwrap();
    assert_eq!(out.cells[0].formula.as_deref(), Some("=Model!B6+SUM(Model!B1:B10)"));
    let (_, written) = { docs.redo(&doc).await.unwrap(); docs.save(&doc, None, false).await.unwrap() };
    assert_eq!(written.reshaped, 1);
}

const MODEL: &[u8] = include_bytes!("../../her-sheet/tests/fixtures/structure_model.xlsx");

fn insert_rows() -> her_protocol::doc::SheetStructure {
    her_protocol::doc::SheetStructure { sheet: "Model".into(), kind: her_protocol::doc::StructureKind::InsertRows, at: 1, count: 2 }
}

#[tokio::test]
async fn an_external_change_does_not_replace_a_structural_draft_on_restart() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("model.xlsx");
    std::fs::write(&path, MODEL).unwrap();
    {
        let docs = store(dir.path());
        let (doc, _) = docs.open(&path, None, "desktop").await.unwrap();
        let (other, _) = docs.open(&path, None, "phone").await.unwrap();
        let (revision, _, dirty) = docs.structure(&doc, "desktop", insert_rows(), Some(0)).await.unwrap();
        assert_eq!((revision, dirty), (1, true));
        assert!(matches!(docs.structure(&other, "phone", insert_rows(), Some(0)).await, Err(DocError::Stale { base: 0, now: 1 })));
        assert_eq!(std::fs::read(&path).unwrap(), MODEL);
        assert_ne!(std::fs::read(doc.current()).unwrap(), MODEL);
    }
    let external = [MODEL, &[0]].concat();
    std::fs::write(&path, &external).unwrap();
    let docs = store(dir.path());
    let (doc, _) = docs.open(&path, None, "phone").await.unwrap();
    assert!(doc.info().dirty);
    assert_eq!(docs.cells(&doc, "Out", "A1").await.unwrap().cells[0].formula.as_deref(), Some("=Model!B8+SUM(Model!B3:B12)"));
    docs.undo(&doc).await.unwrap();
    assert_eq!(std::fs::read(doc.current()).unwrap(), MODEL);
    docs.redo(&doc).await.unwrap();
    assert!(matches!(docs.save(&doc, None, false).await, Err(DocError::Conflict(_))));
    assert_eq!(std::fs::read(&path).unwrap(), external);
    let (info, written) = docs.save(&doc, None, true).await.unwrap();
    assert!(!info.dirty);
    assert_eq!(written.reshaped, 1);
    let reopened = store(dir.path());
    let (doc, _) = reopened.open(&path, None, "desktop").await.unwrap();
    assert!(!doc.info().dirty);
    assert_eq!(reopened.cells(&doc, "Out", "A1").await.unwrap().cells[0].formula.as_deref(), Some("=Model!B8+SUM(Model!B3:B12)"));
}

#[test]
fn worker_retries_are_idempotent_and_failed_writes_leave_the_live_workbook_intact() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("current.xlsx");
    let snapshot = dir.path().join("before.xlsx");
    let blocked = dir.path().join(".current.xlsx.her-partial");
    std::fs::write(&path, MODEL).unwrap();
    std::fs::write(&snapshot, MODEL).unwrap();
    let mut sheets = her_docs::sheet::Sheets::default();
    sheets.open(1, &path, None).unwrap();
    std::fs::create_dir(&blocked).unwrap();
    assert!(sheets.structure(1, &insert_rows(), &snapshot).is_err());
    let edit = SheetOp::SetValue { sheet: "Out".into(), cell: "A1".into(), value: CellInput::Number(99.0) };
    assert!(sheets.apply(1, &[edit], false).is_err());
    assert_eq!(std::fs::read(&path).unwrap(), MODEL);
    assert_eq!(sheets.cells(1, "Out", "A1").unwrap().cells[0].formula.as_deref(), Some("=Model!B6+SUM(Model!B1:B10)"));
    std::fs::remove_dir(&blocked).unwrap();
    for _ in 0..2 {
        sheets.structure(1, &insert_rows(), &snapshot).unwrap();
        assert_eq!(sheets.cells(1, "Out", "A1").unwrap().cells[0].formula.as_deref(), Some("=Model!B8+SUM(Model!B3:B12)"));
    }
    let saved = std::fs::read(&path).unwrap();
    std::fs::write(&snapshot, b"corrupt").unwrap();
    assert!(sheets.restore(1, &snapshot).is_err());
    assert_eq!(std::fs::read(&path).unwrap(), saved);
}

#[tokio::test]
async fn restart_after_undo_keeps_revision_and_redo_and_detects_same_stamp_conflicts() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("people.csv");
    std::fs::write(&path, "name\nAnne\n").unwrap();
    {
        let docs = store(dir.path());
        let (doc, _) = docs.open(&path, None, "desktop").await.unwrap();
        let mut change = insert_rows();
        change.sheet = "people".into();
        docs.structure(&doc, "desktop", change, Some(0)).await.unwrap();
        docs.undo(&doc).await.unwrap();
        assert_eq!(doc.info().revision, 2);
    }
    let docs = store(dir.path());
    let (doc, _) = docs.open(&path, None, "desktop").await.unwrap();
    assert!(!doc.info().dirty);
    assert!(matches!(docs.apply(&doc, "desktop", vec![set("A2", "stale")], Some(0), false).await, Err(DocError::Stale { base: 0, now: 2 })));
    assert_eq!(docs.redo(&doc).await.unwrap().0, 3);
    let stamp = path.metadata().unwrap().modified().unwrap();
    std::fs::write(&path, "name\nJohn\n").unwrap();
    std::fs::OpenOptions::new().write(true).open(&path).unwrap().set_modified(stamp).unwrap();
    assert!(matches!(docs.save(&doc, None, false).await, Err(DocError::Conflict(_))));
    assert_eq!(std::fs::read_to_string(&path).unwrap(), "name\nJohn\n");
}

#[tokio::test]
async fn failed_structure_journal_rolls_back_the_draft_without_losing_redo() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("model.xlsx");
    std::fs::write(&path, MODEL).unwrap();
    let docs = store(dir.path());
    let (doc, _) = docs.open(&path, None, "desktop").await.unwrap();
    docs.structure(&doc, "desktop", insert_rows(), Some(0)).await.unwrap();
    docs.undo(&doc).await.unwrap();
    let blocked = doc.current().with_file_name(".revisions.jsonl.her-partial");
    std::fs::create_dir(&blocked).unwrap();
    assert!(docs.structure(&doc, "desktop", insert_rows(), Some(2)).await.is_err());
    assert_eq!(doc.info().revision, 2);
    assert!(!doc.info().dirty);
    assert_eq!(std::fs::read(doc.current()).unwrap(), MODEL);
    assert_eq!(docs.cells(&doc, "Out", "A1").await.unwrap().cells[0].formula.as_deref(), Some("=Model!B6+SUM(Model!B1:B10)"));
    std::fs::remove_dir(&blocked).unwrap();
    assert_eq!(docs.redo(&doc).await.unwrap().0, 3);
}

#[tokio::test]
async fn failed_journal_does_not_publish_a_cell_edit_or_move_the_undo_cursor() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("people.csv");
    std::fs::write(&path, "name\nAnne\n").unwrap();
    let docs = store(dir.path());
    let (doc, _) = docs.open(&path, None, "desktop").await.unwrap();
    docs.apply(&doc, "desktop", vec![set("A2", "Bob")], Some(0), false).await.unwrap();
    let before = std::fs::read(doc.current()).unwrap();
    let blocked = doc.current().with_file_name(".revisions.jsonl.her-partial");
    std::fs::create_dir(&blocked).unwrap();
    assert!(docs.apply(&doc, "desktop", vec![set("A2", "Jack")], Some(1), false).await.is_err());
    assert_eq!(docs.cells(&doc, "people", "A2").await.unwrap().cells[0].text, "Bob");
    assert!(docs.undo(&doc).await.is_err());
    assert_eq!(doc.info().revision, 1);
    assert_eq!(std::fs::read(doc.current()).unwrap(), before);
    assert_eq!(docs.cells(&doc, "people", "A2").await.unwrap().cells[0].text, "Bob");
    std::fs::remove_dir(blocked).unwrap();
    assert_eq!(docs.undo(&doc).await.unwrap().0, 2);
    assert_eq!(docs.cells(&doc, "people", "A2").await.unwrap().cells[0].text, "Anne");
}

#[tokio::test]
async fn offline_branches_survive_restart_dedup_and_history_forks() {
    use her_protocol::doc::{XlsxBranch, XlsxEdit};
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("offline.xlsx");
    std::fs::write(&path, MODEL).unwrap();
    let docs = store(dir.path());
    let (doc, _) = docs.open(&path, None, "A").await.unwrap();
    let token = doc.session_history("A").await.3.unwrap();
    let branch = |edits| XlsxBranch { offline_base: token.clone(), base_revision: 0, batch_id: uuid::Uuid::new_v4().to_string(), edits };
    let input = |value: &str| XlsxEdit::Input { sheet: "Model".into(), cell: "B3".into(), input: value.into() };
    let rows = branch(vec![XlsxEdit::Structure { change: insert_rows() }]);
    let text = branch(vec![input("123")]);
    let mut agent = set("C3", "agent");
    if let SheetOp::SetValue { sheet, .. } = &mut agent { *sheet = "Model".into(); }
    docs.apply(&doc, "ai", vec![agent], Some(0), false).await.unwrap();
    assert_eq!(docs.merge_branch(&doc, "A", rows.clone()).await.unwrap().revision, 2);
    assert_eq!(docs.cells(&doc, "Model", "C5").await.unwrap().cells[0].text, "agent");
    drop(doc);
    drop(docs);
    let docs = store(dir.path());
    let (doc, _) = docs.open(&path, None, "B").await.unwrap();
    assert_eq!(doc.session_history("B").await.3.as_ref(), Some(&token));
    assert_eq!(docs.merge_branch(&doc, "A", rows.clone()).await.unwrap().revision, 2);
    assert!(docs.merge_branch(&doc, "B", rows).await.is_err());
    let merged = docs.merge_branch(&doc, "B", text.clone()).await.unwrap();
    assert!(merged.conflicts.is_empty());
    assert_eq!(merged.revision, 3);
    assert_eq!(docs.cells(&doc, "Model", "B5").await.unwrap().cells[0].text, "123");
    assert_eq!(docs.cells(&doc, "Out", "A1").await.unwrap().cells[0].formula.as_deref(), Some("=Model!B8+SUM(Model!B3:B12)"));
    let another = branch(vec![input("789")]);
    let merged = docs.merge_branch(&doc, "C", another).await.unwrap();
    assert_eq!(merged.conflicts.len(), 1);
    let conflict = &merged.conflicts[0];
    let value = &docs.cells(&doc, "Model", "B5").await.unwrap().cells[0].text;
    assert!(matches!((value.as_str(), conflict.input.as_str()), ("123", "789") | ("789", "123")));
    assert_eq!(std::fs::read(&path).unwrap(), MODEL);
    let bytes = std::fs::read(doc.current()).unwrap();
    docs.step_at(&doc, "C", 4, false).await.unwrap();
    assert_eq!(docs.cells(&doc, "Model", "B5").await.unwrap().cells[0].text, "123");
    docs.step_at(&doc, "C", 5, true).await.unwrap();
    assert!(docs.merge_branch(&doc, "B", text).await.is_err());
    assert_eq!(std::fs::read(doc.current()).unwrap(), bytes);
    docs.save(&doc, None, false).await.unwrap();
    assert_eq!(std::fs::read(&path).unwrap(), bytes);
}

#[tokio::test]
async fn offline_tabs_follow_each_authors_sheet_names() {
    use her_protocol::doc::{XlsxBranch, XlsxEdit::*};
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("tabs.xlsx");
    std::fs::write(&path, MODEL).unwrap();
    let docs = store(dir.path());
    let (doc, _) = docs.open(&path, None, "A").await.unwrap();
    let token = doc.session_history("A").await.3.unwrap();
    let branch = |base_revision, edits| XlsxBranch { offline_base: token.clone(), base_revision, batch_id: uuid::Uuid::new_v4().to_string(), edits };
    let first = branch(0, vec![
        RenameSheet { sheet:"Model".into(), name:"Revenue".into() },
        MoveSheet { sheet:"Revenue".into(), to:1 },
        AddSheet { at:0, name:"Scratch".into() },
        Input { sheet:"Scratch".into(), cell:"A1".into(), input:"=Revenue!B3".into() },
    ]);
    docs.merge_branch(&doc,"A",first).await.unwrap();
    let old = branch(0,vec![Input { sheet:"Model".into(), cell:"B3".into(), input:"789".into() }]);
    docs.merge_branch(&doc,"B",old).await.unwrap();
    assert_eq!(docs.cells(&doc,"Revenue","B3").await.unwrap().cells[0].text,"789");
    assert_eq!(docs.cells(&doc,"Scratch","A1").await.unwrap().cells[0].formula.as_deref(),Some("=Revenue!B3"));
    let remove = branch(2,vec![DeleteSheet {sheet:"Scratch".into()}]);
    docs.merge_branch(&doc,"A",remove).await.unwrap();
    let stale = branch(2,vec![Input { sheet:"Scratch".into(), cell:"A2".into(), input:"lost?".into() }]);
    let merged = docs.merge_branch(&doc,"B",stale).await.unwrap();
    assert_eq!(merged.conflicts[0].input,"lost?");
    assert_eq!(std::fs::read(&path).unwrap(),MODEL);
}

#[tokio::test]
async fn two_offline_finance_branches_and_agent_relocate_chart_name_and_formula() {
    use her_protocol::doc::{SheetStructure, StructureKind::*, XlsxBranch, XlsxEdit::*};
    use std::io::{Cursor, Read, Write};

    let bytes = include_bytes!("../../her-sheet/tests/fixtures/embedded_bar_chart.xlsx");
    let mut source = zip::ZipArchive::new(Cursor::new(bytes)).unwrap();
    let mut out = zip::ZipWriter::new(Cursor::new(Vec::new()));
    for i in 0..source.len() {
        let mut entry = source.by_index(i).unwrap();
        if entry.name().unwrap() == "xl/workbook.xml" {
            let mut xml = String::new();
            entry.read_to_string(&mut xml).unwrap();
            let with_name = xml.replace("<definedNames />", r#"<definedNames><definedName name="RevenueRange">'对比图'!$C$5:$C$14</definedName></definedNames>"#);
            assert_ne!(xml, with_name);
            out.start_file(
                entry.name().unwrap(),
                zip::write::SimpleFileOptions::default(),
            )
            .unwrap();
            out.write_all(with_name.as_bytes()).unwrap();
        } else {
            out.raw_copy_file(entry).unwrap();
        }
    }
    let original = out.finish().unwrap().into_inner();
    let ids = [
        uuid::Uuid::new_v4().to_string(),
        uuid::Uuid::new_v4().to_string(),
    ];
    for mobile_first in [false, true] {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("finance.xlsx");
        std::fs::write(&path, &original).unwrap();
        let docs = store(dir.path());
        let (doc, _) = docs.open(&path, None, "desktop").await.unwrap();
        let token = doc.session_history("desktop").await.3.unwrap();
        let branch = |batch_id, edits| XlsxBranch {
            offline_base: token.clone(),
            base_revision: 0,
            batch_id,
            edits,
        };
        let axis = |kind, at, count| Structure {
            change: SheetStructure {
                sheet: "对比图".into(),
                kind,
                at,
                count,
            },
        };
        let desktop = branch(
            ids[0].clone(),
            vec![
                axis(InsertRows, 5, 3),
                Input {
                    sheet: "摘要".into(),
                    cell: "M3".into(),
                    input: "=SUM('对比图'!C8:C17)".into(),
                },
                RenameSheet {
                    sheet: "对比图".into(),
                    name: "Forecast".into(),
                },
            ],
        );
        let mobile = branch(
            ids[1].clone(),
            vec![
                Input {
                    sheet: "对比图".into(),
                    cell: "C5".into(),
                    input: "10086".into(),
                },
                axis(InsertColumns, 3, 2),
                axis(DeleteRows, 12, 1),
            ],
        );
        let agent = SheetOp::SetValue {
            sheet: "摘要".into(),
            cell: "M2".into(),
            value: CellInput::Text("Agent".into()),
        };
        docs.apply(&doc, "ai", vec![agent], Some(0), false)
            .await
            .unwrap();
        let mut batches = [("desktop", desktop), ("mobile", mobile)];
        if mobile_first {
            batches.reverse();
        }
        for (author, batch) in batches {
            assert!(
                docs.merge_branch(&doc, author, batch.clone())
                    .await
                    .unwrap()
                    .conflicts
                    .is_empty()
            );
            docs.merge_branch(&doc, author, batch).await.unwrap();
        }
        assert_eq!(std::fs::read(&path).unwrap(), original);
        docs.save(&doc, None, false).await.unwrap();
        drop(doc);
        drop(docs);
        let saved = std::fs::read(&path).unwrap();
        let mut package = zip::ZipArchive::new(Cursor::new(&saved)).unwrap();
        for part in ["xl/charts/chart1.xml", "xl/workbook.xml"] {
            let mut xml = String::new();
            package
                .by_name(part)
                .unwrap()
                .read_to_string(&mut xml)
                .unwrap();
            assert!(
                xml.replace('\'', "").contains("Forecast!$E$8:$E$16"),
                "stale references in {part}"
            );
        }
        let reopened = store(dir.path());
        let (doc, _) = reopened.open(&path, None, "other").await.unwrap();
        assert_eq!(
            reopened.cells(&doc, "摘要", "M2").await.unwrap().cells[0].text,
            "Agent"
        );
        assert_eq!(
            reopened.cells(&doc, "摘要", "M3").await.unwrap().cells[0]
                .formula
                .as_ref()
                .unwrap()
                .replace('\'', "")
                .to_uppercase(),
            "=SUM(FORECAST!E8:E16)"
        );
        assert_eq!(
            reopened.cells(&doc, "Forecast", "E8").await.unwrap().cells[0].value,
            Some(her_protocol::doc::CellValue::Number(10086.0))
        );
        if !mobile_first && let Some(output) = std::env::var_os("OFFICE_EXPORT_DIR") {
            std::fs::OpenOptions::new()
                .write(true)
                .create_new(true)
                .open(Path::new(&output).join("finance.xlsx"))
                .unwrap()
                .write_all(&saved)
                .unwrap();
        }
    }
}

#[tokio::test]
async fn serial_merges_cross_replay_limit_without_retiring_delayed_branches() {
    use her_protocol::doc::{XlsxBranch, XlsxEdit};
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("long.xlsx");
    std::fs::write(&path, MODEL).unwrap();
    let docs = store(dir.path());
    let (doc, _) = docs.open(&path, None, "A").await.unwrap();
    let token = doc.session_history("A").await.3.unwrap();
    let batch = |base_revision, edit| XlsxBranch {
        offline_base: token.clone(),
        base_revision,
        batch_id: uuid::Uuid::new_v4().to_string(),
        edits: vec![edit],
    };
    let input = |cell: &str, value: String| XlsxEdit::Input {
        sheet: "Model".into(), cell: cell.into(), input: value,
    };
    let first = batch(0, input("C1", "first".into()));
    docs.merge_branch(&doc, "A", first.clone()).await.unwrap();
    for n in 1..257 {
        docs.merge_branch(&doc, "A", batch(n, input("C1", n.to_string()))).await.unwrap();
    }
    let insert = batch(257, XlsxEdit::Structure { change: insert_rows() });
    docs.merge_branch(&doc, "A", insert).await.unwrap();
    drop(doc);
    drop(docs);
    let docs = store(dir.path());
    let (doc, _) = docs.open(&path, None, "B").await.unwrap();
    let old = batch(256, input("B3", "delayed".into()));
    let result = docs.merge_branch(&doc, "B", old).await.unwrap();
    assert!(result.conflicts.is_empty());
    assert_eq!(docs.cells(&doc, "Model", "B5").await.unwrap().cells[0].text, "delayed");
    assert_eq!(docs.merge_branch(&doc, "A", first).await.unwrap().revision, 259);
    assert_eq!(docs.cells(&doc, "Model", "C3").await.unwrap().cells[0].text, "256");
    assert_eq!(std::fs::read(&path).unwrap(), MODEL);
}
