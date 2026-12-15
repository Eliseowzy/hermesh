//! Deterministic range sorting with Excel value order and relative formula translation.

use std::cmp::Ordering;

use xlsx_model::{Cell, CellRange, CellRef, CellValue, ColId, SheetId};
use xlsx_ops::{CellState, Op};

use crate::error::Error;
use crate::types::{CalculationOptions, MutationResult};
use crate::workbook::Workbook;

type Result<T> = std::result::Result<T, Error>;

/// Options for sorting a rectangular range by one column.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct SortOptions {
    pub range: CellRange,
    pub by_col: ColId,
    pub descending: bool,
    pub has_header: bool,
}

/// One planned cell write emitted by deterministic range transforms.
#[derive(Debug, Clone, PartialEq)]
pub struct PlannedCellWrite {
    pub cell: CellRef,
    pub value: CellValue,
    pub formula: Option<String>,
    pub style: Option<u32>,
}

fn value_rank(v: &CellValue) -> u8 {
    match v {
        CellValue::Number { .. } => 0,
        CellValue::Text { .. } => 1,
        CellValue::Bool { .. } => 2,
        CellValue::Error { .. } => 3,
        CellValue::Empty => 4,
    }
}

fn compare_values(a: &CellValue, b: &CellValue, descending: bool) -> Ordering {
    let empty_a = matches!(a, CellValue::Empty);
    let empty_b = matches!(b, CellValue::Empty);
    if empty_a || empty_b {
        return empty_a.cmp(&empty_b);
    }
    let ord = match (a, b) {
        (CellValue::Number { value: x }, CellValue::Number { value: y }) => x.total_cmp(y),
        (CellValue::Text { value: x }, CellValue::Text { value: y }) => {
            x.to_lowercase().cmp(&y.to_lowercase())
        }
        (CellValue::Bool { value: x }, CellValue::Bool { value: y }) => x.cmp(y),
        (CellValue::Error { value: x }, CellValue::Error { value: y }) => {
            x.as_str().cmp(y.as_str())
        }
        _ => value_rank(a).cmp(&value_rank(b)),
    };
    if descending { ord.reverse() } else { ord }
}

fn ranges_intersect(a: CellRange, b: CellRange) -> bool {
    a.start.row <= b.end.row
        && a.end.row >= b.start.row
        && a.start.col <= b.end.col
        && a.end.col >= b.start.col
}

impl Workbook {
    /// Plans cell writes to sort `options.range` without mutating `self`.
    pub fn plan_sort_range(
        &self,
        sheet: SheetId,
        options: SortOptions,
    ) -> Result<Vec<PlannedCellWrite>> {
        let s = self
            .model
            .sheet(sheet)
            .ok_or(Error::SheetOutOfRange(sheet))?;
        let r = options.range;
        if options.by_col < r.start.col || options.by_col > r.end.col {
            return Err(Error::InvalidOperation(
                "sort column is outside the target range".to_owned(),
            ));
        }
        let first_data_row = r.start.row + u32::from(options.has_header);
        if first_data_row >= r.end.row {
            return Err(Error::InvalidOperation(
                "need at least two rows to sort".to_owned(),
            ));
        }
        for &m in &s.merges {
            if ranges_intersect(r, m) {
                return Err(Error::InvalidOperation(format!(
                    "{} holds merged cells ({}); Excel cannot sort them either",
                    r.to_a1(),
                    m.to_a1()
                )));
            }
        }
        for (anchor, spill) in s.array_formulas() {
            if ranges_intersect(r, spill) || ranges_intersect(r, CellRange::new(anchor, anchor)) {
                return Err(Error::InvalidOperation(
                    "sort cannot safely move array formulas".to_owned(),
                ));
            }
        }

        let rows: Vec<u32> = (first_data_row..=r.end.row).collect();
        let keys: Vec<CellValue> = rows
            .iter()
            .map(|&row| {
                s.cell(CellRef::new(row, options.by_col))
                    .map(|c| c.value.clone())
                    .unwrap_or(CellValue::Empty)
            })
            .collect();

        let mut order: Vec<usize> = (0..rows.len()).collect();
        order.sort_by(|&i, &j| compare_values(&keys[i], &keys[j], options.descending));

        let mut writes = Vec::new();
        for (dst_idx, &src_idx) in order.iter().enumerate() {
            if dst_idx == src_idx {
                continue;
            }
            let src_row = rows[src_idx];
            let dst_row = rows[dst_idx];
            for col in r.start.col..=r.end.col {
                let from = CellRef::new(src_row, col);
                let to = CellRef::new(dst_row, col);
                let src_cell = s.cell(from);
                let dst_cell = s.cell(to);

                let src_formula = src_cell.and_then(|c| c.formula.as_deref());
                let src_value = src_cell
                    .map(|c| c.value.clone())
                    .unwrap_or(CellValue::Empty);
                let src_style = src_cell.and_then(|c| c.style);

                if src_formula.is_none()
                    && dst_cell.is_none_or(|c| c.formula.is_none())
                    && dst_cell.map(|c| &c.value).unwrap_or(&CellValue::Empty) == &src_value
                {
                    continue;
                }

                let translated = match src_formula {
                    Some(f) => Some(
                        xlsx_parse::translate_formula(f, from, to)
                            .map_err(|e| Error::InvalidOperation(e.to_string()))?,
                    ),
                    None => None,
                };
                if translated.is_none() && matches!(src_value, CellValue::Error { .. }) {
                    return Err(Error::InvalidOperation(format!(
                        "{} holds an error value",
                        from.to_a1()
                    )));
                }
                writes.push(PlannedCellWrite {
                    cell: to,
                    value: if translated.is_some() {
                        CellValue::Empty
                    } else {
                        src_value
                    },
                    formula: translated,
                    style: src_style,
                });
            }
        }

        if writes.is_empty() {
            return Err(Error::InvalidOperation(
                "the rows are already in that order".to_owned(),
            ));
        }
        Ok(writes)
    }

    /// Sorts `options.range` as a single undoable transaction and recalculates.
    pub fn sort_range(
        &mut self,
        sheet: SheetId,
        options: SortOptions,
        calc: CalculationOptions,
    ) -> Result<MutationResult> {
        let writes = self.plan_sort_range(sheet, options)?;
        let ops: Vec<Op> = writes
            .into_iter()
            .map(|w| Op::SetCell {
                sheet,
                at: w.cell,
                cell: CellState::from(Cell {
                    value: w.value,
                    formula: w.formula,
                    style: w.style,
                }),
            })
            .collect();
        self.apply_ops(ops, calc)
    }
}

#[cfg(test)]
mod tests {
    use xlsx_model::{Cell, CellRange, CellRef, CellValue, Sheet, SheetId, Workbook as Model};

    use super::*;
    use crate::Workbook;

    #[test]
    fn sort_keeps_empty_last_and_translates_formulas() {
        let mut s = Sheet::new("S");
        s.set_cell(
            CellRef::parse_a1("A1").unwrap(),
            Cell {
                value: CellValue::Text {
                    value: "Name".into(),
                },
                formula: None,
                style: None,
            },
        );
        s.set_cell(
            CellRef::parse_a1("B1").unwrap(),
            Cell {
                value: CellValue::Text {
                    value: "Val".into(),
                },
                formula: None,
                style: None,
            },
        );
        s.set_cell(
            CellRef::parse_a1("A2").unwrap(),
            Cell {
                value: CellValue::Number { value: 30.0 },
                formula: None,
                style: None,
            },
        );
        s.set_cell(
            CellRef::parse_a1("B2").unwrap(),
            Cell {
                value: CellValue::Number { value: 60.0 },
                formula: Some("A2*2".into()),
                style: None,
            },
        );
        s.set_cell(
            CellRef::parse_a1("A4").unwrap(),
            Cell {
                value: CellValue::Number { value: 10.0 },
                formula: None,
                style: None,
            },
        );
        s.set_cell(
            CellRef::parse_a1("B4").unwrap(),
            Cell {
                value: CellValue::Number { value: 20.0 },
                formula: Some("A4*2".into()),
                style: None,
            },
        );

        let mut wb = Workbook::from_model(Model {
            sheets: vec![s],
            ..Model::default()
        })
        .unwrap();
        wb.sort_range(
            SheetId(0),
            SortOptions {
                range: CellRange::parse_a1("A1:B4").unwrap(),
                by_col: 0,
                descending: false,
                has_header: true,
            },
            CalculationOptions::default(),
        )
        .unwrap();
        let sheet = wb.model().sheet(SheetId(0)).unwrap();
        assert_eq!(
            sheet.cell(CellRef::parse_a1("A2").unwrap()).unwrap().value,
            CellValue::Number { value: 10.0 }
        );
        assert_eq!(
            sheet
                .cell(CellRef::parse_a1("B2").unwrap())
                .unwrap()
                .formula
                .as_deref(),
            Some("A2*2")
        );
        assert_eq!(
            sheet.cell(CellRef::parse_a1("A3").unwrap()).unwrap().value,
            CellValue::Number { value: 30.0 }
        );
        assert!(
            sheet
                .cell(CellRef::parse_a1("A4").unwrap())
                .is_none_or(|c| matches!(c.value, CellValue::Empty))
        );
    }
}
