//! Regression tests for edge-case workbooks round-tripping cleanly through BetterOffice XLSX.

use her_sheet::betteroffice_xlsx::{
    CalculationOptions, Cell, CellRef as BoCellRef, CellState, CellValue as BoValue, Op, SheetId,
    Workbook,
};

fn corpus(name: &str) -> Vec<u8> {
    std::fs::read(format!(
        "{}/tests/fixtures/{name}",
        env!("CARGO_MANIFEST_DIR")
    ))
    .unwrap()
}

#[test]
fn sheet_with_byte_order_mark() {
    let mut wb = Workbook::open(&corpus("missing_r_attributes.xlsx")).unwrap();
    let sid = SheetId(0);
    let merges = wb.model().sheets[0].merges.clone();
    let ops: Vec<Op> = wb.model().sheets[0]
        .iter_cells()
        .filter(|&(at, _)| !merges.iter().any(|m| m.contains(at) && m.start != at))
        .take(20)
        .map(|(at, c)| Op::SetCell {
            sheet: sid,
            at,
            cell: CellState::from(Cell {
                value: BoValue::Number { value: 7.0 },
                formula: None,
                style: c.style,
            }),
        })
        .collect();
    wb.apply_ops(ops, CalculationOptions::default()).unwrap();
    let saved = wb.save().unwrap();
    Workbook::open(&saved).unwrap();
}

#[test]
fn clearing_a_cell_keeps_the_column_of_the_cells_after_it() {
    let mut wb = Workbook::open(&corpus("missing_r_attributes.xlsx")).unwrap();
    let (sid, _) = wb.model().sheet_by_name("Some Sheet").unwrap();
    let (pos_939, _) = wb
        .model()
        .sheet(sid)
        .unwrap()
        .iter_cells()
        .find(|(_, c)| c.value == BoValue::Number { value: 939.0 })
        .unwrap();
    assert_eq!(pos_939.col, 6);
    let clear_same_row = BoCellRef::new(pos_939.row, 4);
    let ops = vec![
        Op::SetCell {
            sheet: sid,
            at: BoCellRef::parse_a1("F20").unwrap(),
            cell: CellState {
                value: BoValue::Text {
                    value: "#REF!".into(),
                },
                formula: None,
                style: None,
            },
        },
        Op::SetCell {
            sheet: sid,
            at: clear_same_row,
            cell: CellState::default(),
        },
        Op::SetCell {
            sheet: sid,
            at: BoCellRef::parse_a1("E61").unwrap(),
            cell: CellState::default(),
        },
        Op::SetCell {
            sheet: sid,
            at: BoCellRef::parse_a1("D30").unwrap(),
            cell: CellState::default(),
        },
    ];
    wb.apply_ops(ops, CalculationOptions::default()).unwrap();
    let saved = wb.save().unwrap();
    let reopened = Workbook::open(&saved).unwrap();
    let (_, s) = reopened.model().sheet_by_name("Some Sheet").unwrap();
    assert!(s.cell(clear_same_row).is_none());
    assert_eq!(
        s.cell(pos_939).unwrap().value,
        BoValue::Number { value: 939.0 }
    );
}

#[test]
fn dimension_written_as_a_pair() {
    let mut wb = Workbook::open(&corpus("non_monotonic_si.xlsx")).unwrap();
    let (sid, _) = wb.model().sheet_by_name("Sheet1").unwrap();
    wb.apply_ops(
        vec![Op::SetCell {
            sheet: sid,
            at: BoCellRef::parse_a1("Z99").unwrap(),
            cell: CellState {
                value: BoValue::Text { value: "新".into() },
                formula: None,
                style: None,
            },
        }],
        CalculationOptions::default(),
    )
    .unwrap();
    let saved = wb.save().unwrap();
    let reopened = Workbook::open(&saved).unwrap();
    assert_eq!(
        reopened.model().sheets[0]
            .cell(BoCellRef::parse_a1("Z99").unwrap())
            .unwrap()
            .value,
        BoValue::Text { value: "新".into() }
    );
}

#[test]
fn breaking_a_shared_formula() {
    let mut wb = Workbook::open(&corpus("shared_formula_bench.xlsx")).unwrap();
    let (sid, _) = wb.model().sheet_by_name("Sheet1").unwrap();
    wb.apply_ops(
        vec![Op::SetCell {
            sheet: sid,
            at: BoCellRef::parse_a1("B2").unwrap(),
            cell: CellState {
                value: BoValue::Empty,
                formula: Some("A2*3".into()),
                style: None,
            },
        }],
        CalculationOptions::default(),
    )
    .unwrap();
    let saved = wb.save().unwrap();
    let reopened = Workbook::open(&saved).unwrap();
    assert_eq!(
        reopened.model().sheets[0]
            .cell(BoCellRef::parse_a1("B2").unwrap())
            .unwrap()
            .formula
            .as_deref(),
        Some("A2*3")
    );
}
