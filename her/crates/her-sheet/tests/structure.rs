//! Inserting and deleting rows and columns over the fixture corpus via BetterOffice XLSX.

use std::io::{Cursor, Read as _};

use her_sheet::betteroffice_xlsx::{
    CalculationOptions, CellRef as BoCellRef, CellValue as BoValue, Op, SheetId, Workbook,
    XlsxSheetKind,
};
use zip::ZipArchive;

fn corpus() -> Vec<(String, Vec<u8>)> {
    let dir = format!("{}/tests/fixtures", env!("CARGO_MANIFEST_DIR"));
    let mut out: Vec<(String, Vec<u8>)> = std::fs::read_dir(&dir)
        .unwrap()
        .filter_map(|e| e.ok())
        .map(|e| e.path())
        .filter(|p| p.extension().is_some_and(|x| x == "xlsx" || x == "xlsm"))
        .map(|p| {
            (
                p.file_name().unwrap().to_string_lossy().into_owned(),
                std::fs::read(&p).unwrap(),
            )
        })
        .collect();
    out.sort();
    out
}

fn part(bytes: &[u8], name: &str) -> String {
    let mut zip = ZipArchive::new(Cursor::new(bytes)).unwrap();
    let mut f = zip.by_name(name).unwrap();
    let mut s = String::new();
    f.read_to_string(&mut s).unwrap();
    s
}

#[test]
fn corpus_is_written_or_refused() {
    let (mut written, mut refused) = (0usize, 0usize);
    for (name, data) in corpus() {
        let Ok(wb) = Workbook::open(&data) else {
            continue;
        };
        let entries = wb.sheet_entries();
        for (idx, entry) in entries.iter().enumerate() {
            if entry.kind.unwrap_or(XlsxSheetKind::Worksheet) != XlsxSheetKind::Worksheet {
                continue;
            }
            let sid = SheetId(idx as u32);
            for op in [
                Op::InsertRows {
                    sheet: sid,
                    at: 1,
                    count: 3,
                },
                Op::DeleteRows {
                    sheet: sid,
                    at: 1,
                    count: 1,
                },
                Op::InsertCols {
                    sheet: sid,
                    at: 1,
                    count: 2,
                },
                Op::DeleteCols {
                    sheet: sid,
                    at: 0,
                    count: 1,
                },
            ] {
                let Ok(mut copy) = Workbook::open(&data) else {
                    continue;
                };
                match copy
                    .apply_ops(vec![op], CalculationOptions::default())
                    .and_then(|_| copy.save())
                {
                    Ok(out) => {
                        Workbook::open(&out)
                            .unwrap_or_else(|e| panic!("{name} {}: reopen failed: {e}", entry.name));
                        written += 1;
                    }
                    Err(_) => refused += 1,
                }
            }
        }
    }
    assert!(written > 0, "written={written}, refused={refused}");
}

#[test]
fn deleting_rows_moves_everything_that_points_at_them() {
    let data = std::fs::read(format!(
        "{}/tests/fixtures/structure_model.xlsx",
        env!("CARGO_MANIFEST_DIR")
    ))
    .unwrap();
    let mut wb = Workbook::open(&data).unwrap();
    let (m, _) = wb.model().sheet_by_name("Model").unwrap();
    let (o, _) = wb.model().sheet_by_name("Out").unwrap();
    wb.apply_ops(
        vec![Op::DeleteRows {
            sheet: m,
            at: 2,
            count: 2,
        }],
        CalculationOptions::default(),
    )
    .unwrap();
    let out = wb.save().unwrap();
    let reopened = Workbook::open(&out).unwrap();
    let f = |s: SheetId, c: &str| {
        reopened
            .model()
            .sheet(s)
            .unwrap()
            .cell(BoCellRef::parse_a1(c).unwrap())
            .and_then(|c| c.formula.as_deref())
            .map(str::to_owned)
    };
    assert_eq!(f(m, "D1").as_deref(), Some("SUM(B1:B8)"));
    assert_eq!(f(m, "D2").as_deref(), Some("B3+$B$7"));
    assert_eq!(f(m, "C3").as_deref(), Some("B3*2"));
    assert_eq!(f(o, "A1").as_deref(), Some("Model!B4+SUM(Model!B1:B8)"));
    assert!(matches!(
        f(o, "A2").as_deref(),
        Some("#REF!" | "Model!#REF!")
    ));
    assert!(matches!(
        reopened
            .model()
            .sheet(o)
            .unwrap()
            .cell(BoCellRef::parse_a1("A2").unwrap())
            .unwrap()
            .value,
        BoValue::Error { .. }
    ));

    let mut wb2 = Workbook::open(&data).unwrap();
    wb2.apply_ops(
        vec![Op::InsertCols {
            sheet: m,
            at: 1,
            count: 1,
        }],
        CalculationOptions::default(),
    )
    .unwrap();
    let wide = wb2.save().unwrap();
    let reopened2 = Workbook::open(&wide).unwrap();
    let f2 = |s: SheetId, c: &str| {
        reopened2
            .model()
            .sheet(s)
            .unwrap()
            .cell(BoCellRef::parse_a1(c).unwrap())
            .and_then(|c| c.formula.as_deref())
            .map(str::to_owned)
    };
    assert_eq!(f2(m, "D5").as_deref(), Some("C5*2"));
    assert_eq!(f2(o, "A1").as_deref(), Some("Model!C6+SUM(Model!C1:C10)"));
}

#[test]
fn comments_move_with_their_cells() {
    let data = std::fs::read(format!(
        "{}/tests/fixtures/gen/dcf_model.xlsx",
        env!("CARGO_MANIFEST_DIR")
    ))
    .unwrap();
    let mut wb = Workbook::open(&data).unwrap();
    let (sid, _) = wb.model().sheet_by_name("假设").unwrap();
    wb.apply_ops(
        vec![Op::InsertRows {
            sheet: sid,
            at: 1,
            count: 3,
        }],
        CalculationOptions::default(),
    )
    .unwrap();
    let out = wb.save().unwrap();
    assert!(part(&out, "xl/comments1.xml").contains("<comment ref=\"B9\""));
    let vml = part(&out, "xl/drawings/vmlDrawing1.vml");
    assert!(
        vml.contains("<x:Row>8</x:Row>") && vml.contains("<x:Column>1</x:Column>"),
        "{vml}"
    );
    Workbook::open(&out).unwrap();

    let mut wb_del = Workbook::open(&data).unwrap();
    wb_del
        .apply_ops(
            vec![Op::DeleteRows {
                sheet: sid,
                at: 5,
                count: 1,
            }],
            CalculationOptions::default(),
        )
        .unwrap();
    let gone = wb_del.save().unwrap();
    assert!(!part(&gone, "xl/comments1.xml").contains("<comment "));
    assert!(!part(&gone, "xl/drawings/vmlDrawing1.vml").contains("<v:shape "));
    Workbook::open(&gone).unwrap();
}

#[test]
fn tables_remain_attached_to_their_sheet_across_a_room_reset() {
    use her_sheet::betteroffice_xlsx::{CoordinatedChange, StructureBarrier};
    use std::time::Duration;

    let bytes = include_bytes!("fixtures/inventory-table.xlsx");
    let (mut book, mut barrier) = StructureBarrier::open_room(bytes, 1, None).unwrap();
    let original = barrier.object_keys(&book).unwrap();
    assert!(!original.tables.is_empty());
    let change = CoordinatedChange::Structure(vec![Op::AddSheet {
        index: 0,
        name: "Notes".into(),
    }]);
    barrier
        .prepare(&book, "add", &book.version(), [], change, Duration::ZERO)
        .unwrap();
    barrier
        .commit(&mut book, "add", Duration::ZERO, CalculationOptions::default(), |commit| {
            let (peer, room) = StructureBarrier::open_room(&commit.baseline, 2, Some(&commit.identity))?;
            assert_eq!(room.object_keys(&peer)?.tables, original.tables);
            Ok(())
        })
        .unwrap();
    assert_eq!(barrier.object_keys(&book).unwrap().tables, original.tables);
}
