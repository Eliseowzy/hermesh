//! Objective cache-mismatch detection and write-protection for formula cells.

use std::collections::BTreeSet;

use xlsx_calc::{IterationPolicy, RecalcOptions, rebuild_and_recalc_all_with_options};
use xlsx_model::{CellRef, CellValue, SheetId};

use crate::simulate::{IterationReport, values_close};
use crate::types::{CalculationResult, CellAddress, UnevaluatedCell};
use crate::workbook::Workbook;

pub(crate) const CACHE_MISMATCH_TAG: &str = "__cache_mismatch__";

/// Options for [`Workbook::audit_cache`].
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct CacheAuditOptions {
    pub tolerance: f64,
    pub iteration: IterationPolicy,
    pub now_serial: Option<f64>,
    pub protect_mismatched: bool,
}

impl Default for CacheAuditOptions {
    fn default() -> Self {
        Self {
            tolerance: 1e-9,
            iteration: IterationPolicy::Converge {
                max_iterations: None,
                max_change: None,
                from_zero: false,
            },
            now_serial: None,
            protect_mismatched: true,
        }
    }
}

/// One formula cell whose engine-computed value differs from the file's cached `<v>`.
#[derive(Debug, Clone, PartialEq)]
pub struct CacheMismatch {
    pub address: CellAddress,
    pub cached: CellValue,
    pub computed: CellValue,
}

/// Objective result of auditing a workbook's cached formula values.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct CacheAuditResult {
    pub mismatched: Vec<CacheMismatch>,
    pub protected_cells: Vec<CellAddress>,
    pub held_external_or_addin: Vec<UnevaluatedCell>,
    pub calculation: CalculationResult,
    pub iteration: IterationReport,
}

impl Workbook {
    /// Audits cached `<v>` values against engine evaluation on a clone; optionally protects mismatches.
    pub fn audit_cache(&mut self, options: CacheAuditOptions) -> CacheAuditResult {
        let mut probe = self.model.clone();
        let (graph, recalc) = rebuild_and_recalc_all_with_options(
            &mut probe,
            None,
            RecalcOptions {
                now_serial: options.now_serial,
                rand_seed: self.rand_seed,
                iteration: options.iteration,
            },
        );

        let unevaluated_set: BTreeSet<(SheetId, u32, u32)> = recalc
            .unevaluated_cells
            .iter()
            .map(|u| (u.sheet, u.cell.row, u.cell.col))
            .collect();

        let held_external_or_addin: Vec<UnevaluatedCell> = recalc
            .unevaluated_cells
            .iter()
            .filter(|u| {
                !u.functions.is_empty() && !u.functions.iter().any(|f| f == CACHE_MISMATCH_TAG)
            })
            .map(|u| UnevaluatedCell {
                address: CellAddress {
                    sheet: u.sheet,
                    cell: u.cell,
                },
                functions: u.functions.clone(),
            })
            .collect();

        let mut mismatched = Vec::new();
        for (sheet_idx, orig_sheet) in self.model.sheets.iter().enumerate() {
            let sid = SheetId(sheet_idx as u32);
            let Some(probe_sheet) = probe.sheet(sid) else {
                continue;
            };
            for (at, orig_cell) in orig_sheet.iter_cells() {
                if orig_cell.formula.is_none() || matches!(orig_cell.value, CellValue::Empty) {
                    continue;
                }
                if unevaluated_set.contains(&(sid, at.row, at.col)) {
                    continue;
                }
                let computed = probe_sheet
                    .cell(at)
                    .map(|c| c.value.clone())
                    .unwrap_or(CellValue::Empty);
                if !values_close(&orig_cell.value, &computed, options.tolerance) {
                    mismatched.push(CacheMismatch {
                        address: CellAddress {
                            sheet: sid,
                            cell: at,
                        },
                        cached: orig_cell.value.clone(),
                        computed,
                    });
                }
            }
        }

        let mut protected_set: BTreeSet<(SheetId, u32, u32)> = BTreeSet::new();
        if options.protect_mismatched {
            for m in &mismatched {
                protected_set.insert((m.address.sheet, m.address.cell.row, m.address.cell.col));
                for step in graph.trace_dependents((m.address.sheet, m.address.cell), 128, 50_000) {
                    protected_set.insert((step.sheet, step.cell.row, step.cell.col));
                }
            }
            self.protected_cache_cells = protected_set.clone();
            self.ensure_current_graph();
            if let Some(g) = self.graph.as_ref() {
                g.adopt_unevaluated(&graph);
                let tags: Vec<xlsx_calc::UnevaluatedCell> = self
                    .protected_cache_cells
                    .iter()
                    .map(|&(sheet, row, col)| xlsx_calc::UnevaluatedCell {
                        sheet,
                        cell: CellRef::new(row, col),
                        functions: vec![CACHE_MISMATCH_TAG.to_owned()],
                    })
                    .collect();
                if !tags.is_empty() {
                    g.assume_unevaluated(tags);
                }
            }
        }

        let protected_cells: Vec<CellAddress> = protected_set
            .into_iter()
            .map(|(sheet, r, c)| CellAddress {
                sheet,
                cell: CellRef::new(r, c),
            })
            .collect();

        let calculation = CalculationResult {
            changed: recalc
                .changed
                .iter()
                .map(|&(sheet, cell)| CellAddress { sheet, cell })
                .collect(),
            cycle_cells: recalc
                .cycle_cells
                .iter()
                .map(|&(sheet, cell)| CellAddress { sheet, cell })
                .collect(),
            limited_cells: recalc
                .limited_cells
                .iter()
                .map(|&(sheet, cell)| CellAddress { sheet, cell })
                .collect(),
            budget_exhausted: recalc.budget_exhausted,
            unevaluated_cells: recalc
                .unevaluated_cells
                .iter()
                .map(|u| UnevaluatedCell {
                    address: CellAddress {
                        sheet: u.sheet,
                        cell: u.cell,
                    },
                    functions: u.functions.clone(),
                })
                .collect(),
        };

        CacheAuditResult {
            mismatched,
            protected_cells,
            held_external_or_addin,
            calculation,
            iteration: IterationReport::from_recalc(&recalc),
        }
    }

    /// Cells currently protected from cache overwrite due to cache-mismatch audit.
    pub fn protected_cache_cells(&self) -> Vec<CellAddress> {
        self.protected_cache_cells
            .iter()
            .map(|&(sheet, row, col)| CellAddress {
                sheet,
                cell: CellRef::new(row, col),
            })
            .collect()
    }
}

#[cfg(test)]
mod tests {
    use xlsx_calc::RecalcOptions;
    use xlsx_model::{Cell, CellRef, CellValue, Sheet, SheetId, Workbook as Model};
    use xlsx_ops::{CellState, Op};

    use super::*;
    use crate::Workbook;

    #[test]
    fn audit_cache_protects_mismatched_cell_and_downstream() {
        let mut s = Sheet::new("S");
        s.set_cell(
            CellRef::parse_a1("A1").unwrap(),
            Cell {
                value: CellValue::Number { value: 1.0 },
                formula: None,
                style: None,
            },
        );
        s.set_cell(
            CellRef::parse_a1("B1").unwrap(),
            Cell {
                value: CellValue::Number { value: 999.0 },
                formula: Some("A1+1".into()),
                style: None,
            },
        );
        s.set_cell(
            CellRef::parse_a1("C1").unwrap(),
            Cell {
                value: CellValue::Number { value: 1998.0 },
                formula: Some("B1*2".into()),
                style: None,
            },
        );
        let bytes = Workbook::from_model(Model {
            sheets: vec![s],
            ..Model::default()
        })
        .unwrap()
        .save()
        .unwrap();

        let mut wb = Workbook::open(&bytes).unwrap();
        let audit = wb.audit_cache(CacheAuditOptions::default());
        assert_eq!(audit.mismatched.len(), 2);
        assert_eq!(audit.protected_cells.len(), 2);

        let ops = vec![Op::SetCell {
            sheet: SheetId(0),
            at: CellRef::parse_a1("A1").unwrap(),
            cell: CellState::from(Cell {
                value: CellValue::Number { value: 2.0 },
                formula: None,
                style: None,
            }),
        }];
        let _ = wb
            .apply_ops_with_report(ops, RecalcOptions::default())
            .unwrap();
        let saved = wb.save().unwrap();
        let reopened = Workbook::open(&saved).unwrap();
        assert_eq!(
            reopened.model().sheets[0]
                .cell(CellRef::parse_a1("B1").unwrap())
                .unwrap()
                .value,
            CellValue::Number { value: 999.0 }
        );
        assert_eq!(
            reopened.model().sheets[0]
                .cell(CellRef::parse_a1("C1").unwrap())
                .unwrap()
                .value,
            CellValue::Number { value: 1998.0 }
        );
    }
}
