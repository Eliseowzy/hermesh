//! Writes every formula's computed result into a workbook, as Excel would have saved it.
//! Usage: `cargo run -p her-sheet --example settle -- <in.xlsx> <out.xlsx>`.

use betteroffice_xlsx::Workbook;

fn main() {
    let a: Vec<String> = std::env::args().collect();
    let bytes = std::fs::read(&a[1]).unwrap();
    let mut wb = Workbook::open(&bytes).unwrap();
    let _ = wb.recalculate_all(her_sheet::betteroffice_xlsx::CalculationOptions::default());
    let saved = wb.save().unwrap();
    std::fs::write(&a[2], saved).unwrap();
}
