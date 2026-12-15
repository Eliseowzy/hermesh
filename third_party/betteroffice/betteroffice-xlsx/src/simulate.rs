//! Zero-side-effect dry-run simulation and detailed recalculation reporting.

use std::collections::BTreeSet;

use xlsx_calc::graph::DepGraph;
use xlsx_calc::{
    RecalcOptions, RecalcResult, rebuild_and_recalc_all_with_options, recalc_after_with_options,
};
use xlsx_model::numfmt::{builtin_format_code, format_value};
use xlsx_model::{CellRef, CellValue, SheetId, Workbook as WorkbookModel};
use xlsx_ops::Op;

use crate::cache_audit::CACHE_MISMATCH_TAG;
use crate::error::Error;
use crate::types::{CalculationOptions, CalculationResult, CellAddress, UnevaluatedCell};
use crate::workbook::Workbook;

type Result<T> = std::result::Result<T, Error>;

/// One cell whose value or formula changed during simulation or recalculation.
#[derive(Debug, Clone, PartialEq)]
pub struct SimulatedCellDelta {
    pub address: CellAddress,
    pub before: CellValue,
    pub after: CellValue,
    pub before_text: String,
    pub after_text: String,
    pub after_formula: Option<String>,
}

/// Convergence telemetry from iterative circular recalculation.
#[derive(Debug, Clone, PartialEq)]
pub struct IterationReport {
    pub iterations: u32,
    pub converged: bool,
    pub max_delta: f64,
    pub unconverged_cells: Vec<CellAddress>,
}

impl Default for IterationReport {
    fn default() -> Self {
        Self {
            iterations: 0,
            converged: true,
            max_delta: 0.0,
            unconverged_cells: Vec::new(),
        }
    }
}

impl IterationReport {
    pub(crate) fn from_recalc(recalc: &RecalcResult) -> Self {
        Self {
            iterations: recalc.iterations,
            converged: recalc.converged,
            max_delta: recalc.max_delta,
            unconverged_cells: recalc
                .unconverged_cells
                .iter()
                .map(|&(sheet, cell)| CellAddress { sheet, cell })
                .collect(),
        }
    }
}

/// Objective diff and calculation outcome of simulated or applied edits.
#[derive(Debug, Clone, PartialEq)]
pub struct SimulationResult {
    pub edited: Vec<SimulatedCellDelta>,
    pub changed: Vec<SimulatedCellDelta>,
    pub calculation: CalculationResult,
    pub iteration: IterationReport,
}

pub(crate) fn format_cell_text(model: &WorkbookModel, sheet: SheetId, cell: CellRef) -> String {
    let Some(s) = model.sheet(sheet) else {
        return String::new();
    };
    let Some(c) = s.cell(cell) else {
        return String::new();
    };
    let code = effective_num_fmt_code(model, s, cell);
    format_value(&c.value, code, model.date_system).text
}

pub(crate) fn effective_num_fmt_code<'a>(
    model: &'a WorkbookModel,
    sheet: &xlsx_model::Sheet,
    cell: CellRef,
) -> &'a str {
    let style_idx = sheet.effective_style(cell).unwrap_or(0) as usize;
    let Some(xf) = model.styles.cell_xfs.get(style_idx) else {
        return "General";
    };
    let Some(num_fmt_id) = xf.num_fmt_id else {
        return "General";
    };
    if let Some((_, custom)) = model
        .styles
        .num_fmts
        .iter()
        .find(|(id, _)| *id == num_fmt_id)
    {
        return custom.as_str();
    }
    builtin_format_code(num_fmt_id).unwrap_or("General")
}

pub(crate) fn values_close(a: &CellValue, b: &CellValue, tol: f64) -> bool {
    match (a, b) {
        (CellValue::Number { value: x }, CellValue::Number { value: y }) => {
            if x == y {
                true
            } else if x.is_finite() && y.is_finite() {
                (x - y).abs() <= tol * x.abs().max(y.abs()).max(1.0)
            } else {
                x.is_nan() && y.is_nan()
            }
        }
        (CellValue::Empty, CellValue::Text { value })
        | (CellValue::Text { value }, CellValue::Empty) => value.is_empty(),
        _ => a == b,
    }
}

fn calc_result_from(recalc: &RecalcResult) -> CalculationResult {
    CalculationResult {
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
    }
}

fn edited_targets(ops: &[Op]) -> Vec<(SheetId, CellRef)> {
    let mut seen = BTreeSet::new();
    let mut out = Vec::new();
    for op in ops {
        let Op::SetCell { sheet, at, .. } = op else {
            continue;
        };
        if seen.insert((*sheet, at.row, at.col)) {
            out.push((*sheet, *at));
        }
    }
    out
}

fn build_deltas(
    before: &WorkbookModel,
    after: &WorkbookModel,
    edited_cells: &[(SheetId, CellRef)],
    candidate_changed: &[(SheetId, CellRef)],
    protected: &BTreeSet<(SheetId, u32, u32)>,
    diff_tol: f64,
) -> (Vec<SimulatedCellDelta>, Vec<SimulatedCellDelta>) {
    let edited_set: BTreeSet<(SheetId, u32, u32)> = edited_cells
        .iter()
        .map(|&(s, c)| (s, c.row, c.col))
        .collect();

    let cell_delta = |sheet: SheetId, cell: CellRef| {
        let before_val = before
            .sheet(sheet)
            .and_then(|s| s.cell(cell))
            .map(|c| c.value.clone())
            .unwrap_or(CellValue::Empty);
        let after_cell = after.sheet(sheet).and_then(|s| s.cell(cell));
        let after_val = after_cell
            .map(|c| c.value.clone())
            .unwrap_or(CellValue::Empty);
        let after_formula = after_cell.and_then(|c| c.formula.clone());
        SimulatedCellDelta {
            address: CellAddress { sheet, cell },
            before: before_val,
            after: after_val,
            before_text: format_cell_text(before, sheet, cell),
            after_text: format_cell_text(after, sheet, cell),
            after_formula,
        }
    };

    let edited: Vec<SimulatedCellDelta> = edited_cells
        .iter()
        .map(|&(s, c)| cell_delta(s, c))
        .collect();

    let mut seen_changed = BTreeSet::new();
    let mut changed = Vec::new();
    for &(sheet, cell) in candidate_changed {
        let key = (sheet, cell.row, cell.col);
        if edited_set.contains(&key) || protected.contains(&key) || !seen_changed.insert(key) {
            continue;
        }
        let delta = cell_delta(sheet, cell);
        if !values_close(&delta.before, &delta.after, diff_tol) {
            changed.push(delta);
        }
    }

    (edited, changed)
}

fn restore_protected(
    before: &WorkbookModel,
    after: &mut WorkbookModel,
    protected: &BTreeSet<(SheetId, u32, u32)>,
    exclude: &BTreeSet<(SheetId, u32, u32)>,
) {
    for &(sheet, row, col) in protected {
        if exclude.contains(&(sheet, row, col)) {
            continue;
        }
        let at = CellRef::new(row, col);
        let Some(orig_val) = before
            .sheet(sheet)
            .and_then(|s| s.cell(at))
            .map(|c| c.value.clone())
        else {
            continue;
        };
        if let Some(s) = after.sheet_mut(sheet)
            && let Some(c) = s.cell_mut(at)
        {
            c.value = orig_val;
        }
    }
}

impl Workbook {
    fn seed_protected_cells(&self, graph: &DepGraph, exclude: &BTreeSet<(SheetId, u32, u32)>) {
        if let Some(prev) = self.graph.as_ref() {
            graph.adopt_unevaluated(prev);
        }
        let protected: Vec<xlsx_calc::UnevaluatedCell> = self
            .protected_cache_cells
            .iter()
            .filter(|&&(s, r, c)| !exclude.contains(&(s, r, c)))
            .map(|&(sheet, row, col)| xlsx_calc::UnevaluatedCell {
                sheet,
                cell: CellRef::new(row, col),
                functions: vec![CACHE_MISMATCH_TAG.to_owned()],
            })
            .collect();
        if !protected.is_empty() {
            graph.assume_unevaluated(protected);
        }
    }

    /// Runs `ops` on an isolated clone of the model and recalculates without mutating `self`.
    pub fn simulate_ops(&self, ops: &[Op], options: RecalcOptions) -> Result<SimulationResult> {
        let mut model = self.stage_ops_for_simulation(ops)?;

        let edited_cells = edited_targets(ops);
        let exclude: BTreeSet<(SheetId, u32, u32)> = edited_cells
            .iter()
            .map(|&(s, c)| (s, c.row, c.col))
            .collect();

        let mut graph = DepGraph::build(&model);
        graph.computed_with_currency_of(&self.model);
        self.seed_protected_cells(&graph, &exclude);

        let recalc = if edited_cells.is_empty() {
            let (_, r) = rebuild_and_recalc_all_with_options(&mut model, Some(&graph), options);
            r
        } else {
            recalc_after_with_options(&mut model, &mut graph, &edited_cells, options)
        };
        restore_protected(
            &self.model,
            &mut model,
            &self.protected_cache_cells,
            &exclude,
        );

        let (edited, changed) = build_deltas(
            &self.model,
            &model,
            &edited_cells,
            &recalc.changed,
            &self.protected_cache_cells,
            1e-15,
        );
        Ok(SimulationResult {
            edited,
            changed,
            calculation: calc_result_from(&recalc),
            iteration: IterationReport::from_recalc(&recalc),
        })
    }

    /// Recomputes all formulas on an isolated clone and diffs against current cached values.
    pub fn simulate_recalc(&self, options: RecalcOptions) -> SimulationResult {
        let mut model = self.model.clone();
        let graph = DepGraph::build(&model);
        graph.computed_with_currency_of(&self.model);
        let exclude = BTreeSet::new();
        self.seed_protected_cells(&graph, &exclude);

        let (_, recalc) = rebuild_and_recalc_all_with_options(&mut model, Some(&graph), options);
        restore_protected(
            &self.model,
            &mut model,
            &self.protected_cache_cells,
            &exclude,
        );
        let (_, changed) = build_deltas(
            &self.model,
            &model,
            &[],
            &recalc.changed,
            &self.protected_cache_cells,
            1e-9,
        );
        SimulationResult {
            edited: Vec::new(),
            changed,
            calculation: calc_result_from(&recalc),
            iteration: IterationReport::from_recalc(&recalc),
        }
    }

    /// Applies `ops` to `self` and recalculates with `options`, returning full before/after deltas.
    pub fn apply_ops_with_report(
        &mut self,
        ops: Vec<Op>,
        options: RecalcOptions,
    ) -> Result<SimulationResult> {
        let before = self.model.clone();
        let edited_cells = edited_targets(&ops);
        let exclude: BTreeSet<(SheetId, u32, u32)> = edited_cells
            .iter()
            .map(|&(s, c)| (s, c.row, c.col))
            .collect();
        for &(s, c) in &edited_cells {
            self.protected_cache_cells.remove(&(s, c.row, c.col));
        }

        let mutation = self.apply_ops(
            ops,
            CalculationOptions {
                now_serial: options.now_serial,
            },
        )?;

        let mut candidate_changed: Vec<(SheetId, CellRef)> =
            mutation.changed.iter().map(|a| (a.sheet, a.cell)).collect();
        let mut calculation = self.last_calculation.clone();
        let mut iteration = IterationReport::default();

        if self.model.iterate
            && matches!(
                options.iteration,
                xlsx_calc::IterationPolicy::Converge { .. }
            )
        {
            let mut graph = DepGraph::build(&self.model);
            graph.computed_with_currency_of(&before);
            self.seed_protected_cells(&graph, &exclude);
            let recalc = if edited_cells.is_empty() {
                let (g, r) =
                    rebuild_and_recalc_all_with_options(&mut self.model, Some(&graph), options);
                graph = g;
                r
            } else {
                recalc_after_with_options(&mut self.model, &mut graph, &edited_cells, options)
            };
            candidate_changed.extend(recalc.changed.iter().copied());
            calculation = calc_result_from(&recalc);
            iteration = IterationReport::from_recalc(&recalc);
            self.graph = Some(graph);
            self.mark_graph_current();
            self.last_calculation = calculation.clone();
        }

        restore_protected(
            &before,
            &mut self.model,
            &self.protected_cache_cells,
            &exclude,
        );

        let (edited, changed) = build_deltas(
            &before,
            &self.model,
            &edited_cells,
            &candidate_changed,
            &self.protected_cache_cells,
            1e-15,
        );

        Ok(SimulationResult {
            edited,
            changed,
            calculation,
            iteration,
        })
    }
}

#[cfg(test)]
mod tests {
    use xlsx_calc::{IterationPolicy, RecalcOptions};
    use xlsx_model::{Cell, CellRef, CellValue, Sheet, SheetId, Workbook as Model};
    use xlsx_ops::{CellState, Op};

    use crate::Workbook;

    #[test]
    fn simulate_matches_apply_without_mutating_state_or_undo() {
        let mut s = Sheet::new("S");
        s.set_cell(
            CellRef::parse_a1("A1").unwrap(),
            Cell {
                value: CellValue::Number { value: 10.0 },
                formula: None,
                style: None,
            },
        );
        s.set_cell(
            CellRef::parse_a1("B1").unwrap(),
            Cell {
                value: CellValue::Number { value: 20.0 },
                formula: Some("A1*2".into()),
                style: None,
            },
        );
        let mut wb = Workbook::from_model(Model {
            sheets: vec![s],
            ..Model::default()
        })
        .unwrap();
        let ops = vec![Op::SetCell {
            sheet: SheetId(0),
            at: CellRef::parse_a1("A1").unwrap(),
            cell: CellState::from(Cell {
                value: CellValue::Number { value: 25.0 },
                formula: None,
                style: None,
            }),
        }];
        let opts = RecalcOptions {
            iteration: IterationPolicy::Converge {
                max_iterations: None,
                max_change: None,
                from_zero: false,
            },
            ..RecalcOptions::default()
        };
        let sim = wb.simulate_ops(&ops, opts).unwrap();
        assert_eq!(sim.edited.len(), 1);
        assert_eq!(sim.changed.len(), 1);
        assert_eq!(sim.changed[0].after, CellValue::Number { value: 50.0 });
        assert_eq!(
            wb.model().sheets[0]
                .cell(CellRef::parse_a1("A1").unwrap())
                .unwrap()
                .value,
            CellValue::Number { value: 10.0 }
        );
        assert!(!wb.history_state().can_undo);

        let applied = wb.apply_ops_with_report(ops, opts).unwrap();
        assert_eq!(sim.edited, applied.edited);
        assert_eq!(sim.changed, applied.changed);
        assert!(wb.history_state().can_undo);
    }
}
