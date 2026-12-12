//! Inserts rows into a sheet and writes the result: `cargo run -p her-sheet --example reshape -- <in> <sheet> <at> <count> <out>`.
use her_sheet::betteroffice_xlsx::{CalculationOptions, Op, Workbook};

fn main() {
    let a: Vec<String> = std::env::args().collect();
    let mut wb = Workbook::open(&std::fs::read(&a[1]).unwrap()).unwrap();
    let (sid, _) = wb.model().sheet_by_name(&a[2]).unwrap();
    let at1: u32 = a[3].parse().unwrap();
    let count: u32 = a[4].parse().unwrap();
    wb.apply_ops(
        vec![Op::InsertRows {
            sheet: sid,
            at: at1.saturating_sub(1),
            count,
        }],
        CalculationOptions::default(),
    )
    .unwrap();
    std::fs::write(&a[5], wb.save().unwrap()).unwrap();
}
