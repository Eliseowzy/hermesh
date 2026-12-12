//! Random edits across all fixture workbooks, ensuring BetterOffice XLSX either saves cleanly
//! (and reopens) or refuses gracefully without panicking or corrupting the file.

use std::path::{Path, PathBuf};

use her_sheet::betteroffice_xlsx::{
    CalculationOptions, Cell, CellRef as BoCellRef, CellState, CellValue as BoValue, Op, SheetId,
    Workbook, XlsxSheetKind,
};

struct Rng(u64);

impl Rng {
    fn next(&mut self) -> u64 {
        self.0 ^= self.0 >> 12;
        self.0 ^= self.0 << 25;
        self.0 ^= self.0 >> 27;
        self.0.wrapping_mul(0x2545F4914F6CDD1D)
    }
    fn below(&mut self, n: u64) -> u64 {
        if n == 0 { 0 } else { self.next() % n }
    }
    fn pick<'a, T>(&mut self, xs: &'a [T]) -> &'a T {
        &xs[self.below(xs.len() as u64) as usize]
    }
}

const TEXTS: &[&str] = &[
    "营业收入",
    "  leading and trailing  ",
    "a<b & c>d \"quoted\" 'apos'",
    "line1\nline2",
    "000001",
    "😀",
    "",
];
const NUMBERS: &[f64] = &[0.0, 1.0, -3.5, 0.3, 1e-10, 45658.0, 123456.789];

fn fixtures() -> Vec<PathBuf> {
    let root = Path::new(env!("CARGO_MANIFEST_DIR")).join("tests/fixtures");
    let mut out = Vec::new();
    for dir in [root.clone(), root.join("gen")] {
        if let Ok(entries) = std::fs::read_dir(dir) {
            for e in entries.flatten() {
                let p = e.path();
                if p.extension().is_some_and(|x| x == "xlsx" || x == "xlsm") {
                    out.push(p);
                }
            }
        }
    }
    out.sort();
    out
}

#[test]
fn random_edits_never_break_a_file() {
    let iters: usize = std::env::var("HER_SHEET_FUZZ_ITERS")
        .ok()
        .and_then(|s| s.parse().ok())
        .unwrap_or(8);
    let seed: u64 = std::env::var("HER_SHEET_FUZZ_SEED")
        .ok()
        .and_then(|s| s.parse().ok())
        .unwrap_or(0x5eed_cafe_1234);
    let mut rng = Rng(seed);

    let mut saved_count = 0usize;
    for path in fixtures() {
        let bytes = std::fs::read(&path).unwrap();
        let Ok(base) = Workbook::open(&bytes) else {
            continue;
        };
        let entries = base.sheet_entries();
        let worksheets: Vec<SheetId> = entries
            .iter()
            .enumerate()
            .filter(|(_, e)| e.kind.unwrap_or(XlsxSheetKind::Worksheet) == XlsxSheetKind::Worksheet)
            .map(|(i, _)| SheetId(i as u32))
            .collect();
        if worksheets.is_empty() {
            continue;
        }
        for _ in 0..iters {
            let Ok(mut wb) = Workbook::open(&bytes) else {
                continue;
            };
            let sid = *rng.pick(&worksheets);
            let at = BoCellRef::new(rng.below(20) as u32, rng.below(10) as u32);
            let cell = match rng.below(5) {
                0 => Cell {
                    value: BoValue::Number {
                        value: *rng.pick(NUMBERS),
                    },
                    formula: None,
                    style: None,
                },
                1 => Cell {
                    value: BoValue::Text {
                        value: (*rng.pick(TEXTS)).to_owned(),
                    },
                    formula: None,
                    style: None,
                },
                2 => Cell {
                    value: BoValue::Bool {
                        value: rng.below(2) == 0,
                    },
                    formula: None,
                    style: None,
                },
                3 => Cell {
                    value: BoValue::Empty,
                    formula: None,
                    style: None,
                },
                _ => Cell {
                    value: BoValue::Empty,
                    formula: Some("1+2".to_owned()),
                    style: None,
                },
            };
            let op = Op::SetCell {
                sheet: sid,
                at,
                cell: CellState::from(cell),
            };
            if wb.apply_ops(vec![op], CalculationOptions::default()).is_ok()
                && let Ok(out) = wb.save()
            {
                Workbook::open(&out)
                    .unwrap_or_else(|e| panic!("{} failed to reopen after save: {e}", path.display()));
                saved_count += 1;
            }
        }
    }
    assert!(saved_count > 0);
}
