//! Edit -> impact -> write -> reopen on BetterOffice XLSX.

use std::path::Path;

use her_sheet::betteroffice_xlsx::{
    CacheAuditOptions, Cell, CellRef as BoCellRef, CellState, CellValue as BoValue,
    IterationPolicy, Op, RecalcOptions, SheetId, Workbook,
};
use her_sheet::cellref::CellRef;
use her_sheet::coords::to_bo_cell;
use her_sheet::heuristics::build_impact;

fn converge() -> RecalcOptions {
    RecalcOptions {
        iteration: IterationPolicy::Converge {
            max_iterations: None,
            max_change: None,
            from_zero: false,
        },
        ..RecalcOptions::default()
    }
}

fn cell_num(wb: &Workbook, sid: SheetId, cell: &str) -> f64 {
    let at = to_bo_cell(CellRef::parse(cell).unwrap());
    match &wb.model().sheet(sid).unwrap().cell(at).unwrap().value {
        BoValue::Number { value } => *value,
        other => panic!("expected number at {cell}, got {other:?}"),
    }
}

#[test]
fn changing_wacc_moves_the_valuation_and_the_file_keeps_up() {
    let original = std::fs::read(
        Path::new(env!("CARGO_MANIFEST_DIR")).join("tests/fixtures/gen/dcf_settled.xlsx"),
    )
    .unwrap();
    let mut wb = Workbook::open(&original).unwrap();
    let audit = wb.audit_cache(CacheAuditOptions::default());

    let (assump_sid, _) = wb.model().sheet_by_name("假设").unwrap();
    let (val_sid, _) = wb.model().sheet_by_name("估值").unwrap();
    let wacc_at = to_bo_cell(CellRef::parse("B6").unwrap());
    let before = cell_num(&wb, val_sid, "D15");
    let style = wb
        .model()
        .sheet(assump_sid)
        .unwrap()
        .cell(wacc_at)
        .and_then(|c| c.style);

    let ops = vec![Op::SetCell {
        sheet: assump_sid,
        at: wacc_at,
        cell: CellState::from(Cell {
            value: BoValue::Number { value: 0.09 },
            formula: None,
            style,
        }),
    }];

    let preview = wb.simulate_ops(&ops, converge()).unwrap();
    assert!((cell_num(&wb, assump_sid, "B6") - 0.085).abs() < 1e-12);
    assert!((cell_num(&wb, val_sid, "D15") - before).abs() < 1e-12);

    let applied = wb.apply_ops_with_report(ops, converge()).unwrap();
    assert_eq!(preview.edited, applied.edited);
    assert_eq!(preview.changed, applied.changed);

    let after = cell_num(&wb, val_sid, "D15");
    assert!(after < before, "higher WACC lowers EV: {before} -> {after}");

    let impact = build_impact(&mut wb, &applied, &audit, None);
    assert!(
        impact
            .key_outputs
            .iter()
            .any(|o| o.sheet == "估值" && o.cell == "D15"),
        "{:?}",
        impact.key_outputs
    );
    assert!(impact.affected_count >= 20, "{}", impact.affected_count);

    let saved = wb.save().unwrap();
    let reopened = Workbook::open(&saved).unwrap();
    assert!((cell_num(&reopened, assump_sid, "B6") - 0.09).abs() < 1e-12);
    assert!((cell_num(&reopened, val_sid, "D15") - after).abs() < 1e-9);
}

#[test]
fn a_new_formula_is_written_with_its_result() {
    let original = std::fs::read(
        Path::new(env!("CARGO_MANIFEST_DIR")).join("tests/fixtures/gen/dcf_settled.xlsx"),
    )
    .unwrap();
    let mut wb = Workbook::open(&original).unwrap();
    let (val_sid, _) = wb.model().sheet_by_name("估值").unwrap();
    let ev = cell_num(&wb, val_sid, "D15");
    let f20 = BoCellRef::parse_a1("F20").unwrap();
    let ops = vec![Op::SetCell {
        sheet: val_sid,
        at: f20,
        cell: CellState {
            value: BoValue::Empty,
            formula: Some("D15/1000".to_owned()),
            style: None,
        },
    }];
    let _ = wb.apply_ops_with_report(ops, converge()).unwrap();
    let saved = wb.save().unwrap();
    let reopened = Workbook::open(&saved).unwrap();
    assert!((cell_num(&reopened, val_sid, "F20") - ev / 1000.0).abs() < 1e-9);
}
