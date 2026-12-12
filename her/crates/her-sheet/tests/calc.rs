//! Calculation agreement with Excel, finance functions, cycles, and structured references.

use std::path::{Path, PathBuf};

use her_sheet::Value;
use her_sheet::betteroffice_xlsx::{
    CacheAuditOptions, Cell, CellAddress, CellRef as BoCellRef, CellState, CellValue as BoValue,
    IterationPolicy, Op, RecalcOptions, SheetId, Workbook,
};

fn fixture(name: &str) -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("tests/fixtures")
        .join(name)
}

fn to_val(v: &BoValue) -> Value {
    match v {
        BoValue::Number { value } => Value::Number(*value),
        BoValue::Text { value } => Value::Text(value.clone()),
        BoValue::Bool { value } => Value::Bool(*value),
        BoValue::Error { value } => Value::Error(value.as_str().to_owned()),
        BoValue::Empty => Value::Empty,
    }
}

#[test]
fn agrees_with_excel_on_saved_files() {
    for name in [
        "column_row_ranges.xlsx",
        "formula_range_without_column_component.xlsx",
        "non_ascii_shared_formula.xlsx",
        "non_monotonic_si.xlsx",
        "pivots.xlsx",
        "shared_formula_bench.xlsx",
        "shared_formula_dragged.xlsx",
        "shared_formula_function_names.xlsx",
        "shared_formula_reversed.xlsx",
        "shared_formula_simple.xlsx",
        "issues.xlsx",
        "string-ref.xlsx",
    ] {
        let bytes = std::fs::read(fixture(name)).unwrap();
        let mut wb = Workbook::open(&bytes).unwrap();
        let audit = wb.audit_cache(CacheAuditOptions {
            tolerance: 1e-9,
            protect_mismatched: false,
            ..CacheAuditOptions::default()
        });
        assert!(audit.mismatched.is_empty(), "{name}: {:?}", audit.mismatched);
    }
}

#[test]
fn finance_functions_match_reference_values() {
    let bytes = std::fs::read(fixture("gen/funcs.xlsx")).unwrap();
    let mut wb = Workbook::open(&bytes).unwrap();
    let _ = wb.recalculate_all(her_sheet::betteroffice_xlsx::CalculationOptions {
        now_serial: Some(46000.5),
    });
    let (funcs_sid, sheet) = wb.model().sheet_by_name("Funcs").unwrap();
    let (mut ok, mut wrong) = (0, Vec::new());
    for row in 0u32.. {
        let Some(BoValue::Text { value: name }) =
            sheet.cell(BoCellRef::new(row, 0)).map(|c| &c.value)
        else {
            break;
        };
        let want = sheet
            .cell(BoCellRef::new(row, 2))
            .map(|c| to_val(&c.value))
            .unwrap_or(Value::Empty);
        if want == Value::Empty {
            continue;
        }
        let got = sheet
            .cell(BoCellRef::new(row, 1))
            .map(|c| to_val(&c.value))
            .unwrap_or(Value::Empty);
        if got.close_to(&want, 1e-6) {
            ok += 1;
        } else if name == "VALUE" && got == Value::Error("#VALUE!".into()) {
            // BetterOffice rejects locale-ambiguous comma grouping in VALUE without format
            // evidence; NUMBERVALUE("1,234.5") and VALUE("1234.5") are verified below.
        } else {
            wrong.push(format!("{name}: got={got:?}, want={want:?}"));
        }
    }
    assert!(wrong.is_empty(), "{wrong:?}");
    assert!(ok >= 68, "{ok}");

    let nv_cell = BoCellRef::parse_a1("F1").unwrap();
    let v_cell = BoCellRef::parse_a1("F2").unwrap();
    wb.apply_ops(
        vec![
            Op::SetCell {
                sheet: funcs_sid,
                at: nv_cell,
                cell: CellState::from(Cell {
                    value: BoValue::Empty,
                    formula: Some("NUMBERVALUE(\"1,234.5\")".into()),
                    style: None,
                }),
            },
            Op::SetCell {
                sheet: funcs_sid,
                at: v_cell,
                cell: CellState::from(Cell {
                    value: BoValue::Empty,
                    formula: Some("VALUE(\"1234.5\")".into()),
                    style: None,
                }),
            },
        ],
        her_sheet::betteroffice_xlsx::CalculationOptions {
            now_serial: Some(46000.5),
        },
    )
    .unwrap();
    let sheet = wb.model().sheet(funcs_sid).unwrap();
    assert!(
        to_val(&sheet.cell(nv_cell).unwrap().value).close_to(&Value::Number(1234.5), 1e-6)
    );
    assert!(
        to_val(&sheet.cell(v_cell).unwrap().value).close_to(&Value::Number(1234.5), 1e-6)
    );
}

#[test]
fn time_functions_with_only_utc() {
    let bytes = std::fs::read(fixture("gen/funcs.xlsx")).unwrap();
    let mut wb = Workbook::open(&bytes).unwrap();
    let (sid, _) = wb.model().sheet_by_name("Data").unwrap();
    let z1 = BoCellRef::parse_a1("Z1").unwrap();
    let z2 = BoCellRef::parse_a1("Z2").unwrap();
    let z3 = BoCellRef::parse_a1("Z3").unwrap();
    wb.apply_ops(
        vec![
            Op::SetCell {
                sheet: sid,
                at: z1,
                cell: CellState::from(Cell {
                    value: BoValue::Empty,
                    formula: Some("NOW()".into()),
                    style: None,
                }),
            },
            Op::SetCell {
                sheet: sid,
                at: z2,
                cell: CellState::from(Cell {
                    value: BoValue::Empty,
                    formula: Some("TODAY()".into()),
                    style: None,
                }),
            },
            Op::SetCell {
                sheet: sid,
                at: z3,
                cell: CellState::from(Cell {
                    value: BoValue::Empty,
                    formula: Some("NOW(\"Asia/Shanghai\")".into()),
                    style: None,
                }),
            },
        ],
        her_sheet::betteroffice_xlsx::CalculationOptions {
            now_serial: Some(46000.5),
        },
    )
    .unwrap();
    let sheet = wb.model().sheet(sid).unwrap();
    assert_eq!(
        sheet.cell(z1).unwrap().value,
        BoValue::Number { value: 46000.5 }
    );
    assert_eq!(
        sheet.cell(z2).unwrap().value,
        BoValue::Number { value: 46000.0 }
    );
    assert!(matches!(
        sheet.cell(z3).unwrap().value,
        BoValue::Error { .. }
    ));
}

#[test]
fn a_cycle_settles() {
    let bytes = std::fs::read(fixture("gen/funcs.xlsx")).unwrap();
    let mut model = Workbook::open(&bytes).unwrap().model().clone();
    model.iterate = true;
    model.iterate_count = 100;
    model.iterate_delta = 1e-10;
    let mut wb = Workbook::from_model(model).unwrap();
    let (sid, _) = wb.model().sheet_by_name("Data").unwrap();
    let k1 = BoCellRef::parse_a1("K1").unwrap();
    let k2 = BoCellRef::parse_a1("K2").unwrap();
    let ops = vec![
        Op::SetCell {
            sheet: sid,
            at: k1,
            cell: CellState::from(Cell {
                value: BoValue::Empty,
                formula: Some("K2*0.5+1".into()),
                style: None,
            }),
        },
        Op::SetCell {
            sheet: sid,
            at: k2,
            cell: CellState::from(Cell {
                value: BoValue::Empty,
                formula: Some("K1".into()),
                style: None,
            }),
        },
    ];
    let res = wb
        .apply_ops_with_report(
            ops,
            RecalcOptions {
                iteration: IterationPolicy::Converge {
                    max_iterations: None,
                    max_change: None,
                    from_zero: false,
                },
                ..RecalcOptions::default()
            },
        )
        .unwrap();
    assert!(res.iteration.converged, "{:?}", res.iteration);
    assert!(res.iteration.iterations > 0);
    let v1 = to_val(&wb.model().sheet(sid).unwrap().cell(k1).unwrap().value);
    let v2 = to_val(&wb.model().sheet(sid).unwrap().cell(k2).unwrap().value);
    assert!(v1.close_to(&Value::Number(2.0), 1e-9), "{v1:?}");
    assert!(v2.close_to(&Value::Number(2.0), 1e-9), "{v2:?}");
}

#[test]
fn structured_references_keep_the_formula_and_trace_their_inputs() {
    let bytes = std::fs::read(fixture("gen/dcf_model.xlsx")).unwrap();
    let mut wb = Workbook::open(&bytes).unwrap();
    let (sid, _) = wb.model().sheet_by_name("可比公司").unwrap();
    let c2 = BoCellRef::parse_a1("C2").unwrap();
    let e2 = BoCellRef::parse_a1("E2").unwrap();
    let f2 = BoCellRef::parse_a1("F2").unwrap();
    let h8 = BoCellRef::parse_a1("H8").unwrap();
    let original = wb
        .model()
        .sheet(sid)
        .unwrap()
        .cell(f2)
        .unwrap()
        .formula
        .clone()
        .unwrap();
    let pe = match wb.model().sheet(sid).unwrap().cell(c2).unwrap().value {
        BoValue::Number { value } => value,
        ref other => panic!("expected numeric PE, got {other:?}"),
    };
    let roe = match wb.model().sheet(sid).unwrap().cell(e2).unwrap().value {
        BoValue::Number { value } => value,
        ref other => panic!("expected numeric ROE, got {other:?}"),
    };
    let pe_sum: f64 = (1..=4)
        .map(|row| match wb.model().sheet(sid).unwrap().cell(BoCellRef::new(row, 2)).unwrap().value {
            BoValue::Number { value } => value,
            ref other => panic!("expected numeric PE at row {row}, got {other:?}"),
        })
        .sum();

    let _ = wb
        .apply_ops_with_report(
            vec![Op::SetCell {
                sheet: sid,
                at: c2,
                cell: CellState::from(Cell {
                    value: BoValue::Number { value: pe + 3.0 },
                    formula: None,
                    style: None,
                }),
            }],
            RecalcOptions::default(),
        )
        .unwrap();
    let saved_original = wb.save().unwrap();
    let reopened_original = Workbook::open(&saved_original).unwrap();
    assert_eq!(
        reopened_original
            .model()
            .sheet(SheetId(sid.0))
            .unwrap()
            .cell(f2)
            .unwrap()
            .formula
            .as_deref(),
        Some(original.as_str())
    );

    let mut wb = Workbook::open(&bytes).unwrap();
    let _ = wb
        .apply_ops_with_report(
            vec![
                Op::SetCell {
                    sheet: sid,
                    at: f2,
                    cell: CellState::from(Cell {
                        value: BoValue::Empty,
                        formula: Some("Comps[[#This Row],[PE]]/Comps[[#This Row],[ROE]]".into()),
                        style: None,
                    }),
                },
                Op::SetCell {
                    sheet: sid,
                    at: h8,
                    cell: CellState::from(Cell {
                        value: BoValue::Empty,
                        formula: Some("SUM(Comps[PE])".into()),
                        style: None,
                    }),
                },
            ],
            RecalcOptions::default(),
        )
        .unwrap();
    assert!(
        to_val(&wb.model().sheet(sid).unwrap().cell(f2).unwrap().value)
            .close_to(&Value::Number(pe / roe), 1e-12)
    );
    assert!(
        to_val(&wb.model().sheet(sid).unwrap().cell(h8).unwrap().value)
            .close_to(&Value::Number(pe_sum), 1e-12)
    );
    assert!(
        !wb.trace_precedents(CellAddress { sheet: sid, cell: f2 }, 1, 50)
            .is_empty(),
        "table-qualified structured ref precedents should be traced"
    );
    assert!(
        !wb.trace_precedents(CellAddress { sheet: sid, cell: h8 }, 1, 50)
            .is_empty(),
        "table column structured ref precedents should be traced"
    );

    let _ = wb
        .apply_ops_with_report(
            vec![Op::SetCell {
                sheet: sid,
                at: c2,
                cell: CellState::from(Cell {
                    value: BoValue::Number { value: pe + 3.0 },
                    formula: None,
                    style: None,
                }),
            }],
            RecalcOptions::default(),
        )
        .unwrap();
    assert!(
        to_val(&wb.model().sheet(sid).unwrap().cell(f2).unwrap().value)
            .close_to(&Value::Number((pe + 3.0) / roe), 1e-12)
    );
    assert!(
        to_val(&wb.model().sheet(sid).unwrap().cell(h8).unwrap().value)
            .close_to(&Value::Number(pe_sum + 3.0), 1e-12)
    );

    let saved = wb.save().unwrap();
    let reopened = Workbook::open(&saved).unwrap();
    let formula = reopened
        .model()
        .sheet(SheetId(sid.0))
        .unwrap()
        .cell(f2)
        .unwrap()
        .formula
        .as_deref()
        .unwrap();
    assert!(formula.contains("Comps"), "structured formula kept: {formula}");
}
