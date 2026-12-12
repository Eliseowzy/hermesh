//! Prints a range as the grid would show it: `cargo run -p her-sheet --example show -- <file> <sheet> <range>`.
#![allow(clippy::print_stdout, reason = "an example prints its results")]

use her_sheet::betteroffice_xlsx::Workbook;
use her_sheet::cellref::{CellRef, Rect};
use her_sheet::coords::to_bo_cell;
use her_sheet::heuristics::format_cell_display;

fn main() {
    let a: Vec<String> = std::env::args().collect();
    let wb = Workbook::open(&std::fs::read(&a[1]).unwrap()).unwrap();
    let (sid, _) = wb.model().sheet_by_name(&a[2]).unwrap();
    let r = Rect::parse(&a[3]).unwrap();
    for row in r.first.row..=r.last.row {
        let cells: Vec<String> = (r.first.col..=r.last.col)
            .map(|col| format_cell_display(&wb, sid, to_bo_cell(CellRef::new(row, col))).0)
            .collect();
        println!("{row:>4} | {}", cells.join(" | "));
    }
}
