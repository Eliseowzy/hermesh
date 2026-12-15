//! Objective dependency-graph queries on [`Workbook`].

use xlsx_model::{CellRange, SheetId};

use crate::types::CellAddress;
use crate::workbook::Workbook;

/// One hop in a precedent or dependent trace.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct TraceStep {
    pub address: CellAddress,
    pub depth: u32,
    pub via: CellAddress,
}

/// Pure graph-theoretic facts about formulas and referenced non-formula inputs.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct FormulaTopology {
    pub formula_cells: Vec<CellAddress>,
    pub leaf_formulas: Vec<CellAddress>,
    pub referenced_inputs: Vec<CellAddress>,
}

impl Workbook {
    /// Forward ranges directly read by the formula at `addr`.
    pub fn precedent_ranges(&mut self, addr: CellAddress) -> Vec<(SheetId, CellRange)> {
        self.ensure_current_graph();
        self.graph
            .as_ref()
            .map(|g| g.precedent_ranges_of(addr.sheet, addr.cell).to_vec())
            .unwrap_or_default()
    }

    /// Breadth-first trace of upstream precedents from `addr`.
    pub fn trace_precedents(
        &mut self,
        addr: CellAddress,
        max_depth: u32,
        limit: usize,
    ) -> Vec<TraceStep> {
        self.ensure_current_graph();
        let Some(g) = self.graph.as_ref() else {
            return Vec::new();
        };
        g.trace_precedents(&self.model, (addr.sheet, addr.cell), max_depth, limit)
            .into_iter()
            .map(|step| TraceStep {
                address: CellAddress {
                    sheet: step.sheet,
                    cell: step.cell,
                },
                depth: step.depth,
                via: CellAddress {
                    sheet: step.via.0,
                    cell: step.via.1,
                },
            })
            .collect()
    }

    /// Breadth-first trace of downstream formula dependents from `addr`.
    pub fn trace_dependents(
        &mut self,
        addr: CellAddress,
        max_depth: u32,
        limit: usize,
    ) -> Vec<TraceStep> {
        self.ensure_current_graph();
        let Some(g) = self.graph.as_ref() else {
            return Vec::new();
        };
        g.trace_dependents((addr.sheet, addr.cell), max_depth, limit)
            .into_iter()
            .map(|step| TraceStep {
                address: CellAddress {
                    sheet: step.sheet,
                    cell: step.cell,
                },
                depth: step.depth,
                via: CellAddress {
                    sheet: step.via.0,
                    cell: step.via.1,
                },
            })
            .collect()
    }

    /// All circular strongly connected components in deterministic order.
    pub fn formula_cycles(&mut self) -> Vec<Vec<CellAddress>> {
        self.ensure_current_graph();
        let Some(g) = self.graph.as_ref() else {
            return Vec::new();
        };
        g.cycles()
            .into_iter()
            .map(|cycle| {
                cycle
                    .into_iter()
                    .map(|(sheet, cell)| CellAddress { sheet, cell })
                    .collect()
            })
            .collect()
    }

    /// Formula cells, zero-out-degree leaf formulas, and referenced non-formula inputs.
    pub fn formula_topology(&mut self) -> FormulaTopology {
        self.ensure_current_graph();
        let Some(g) = self.graph.as_ref() else {
            return FormulaTopology::default();
        };
        let topo = g.topology(&self.model);
        FormulaTopology {
            formula_cells: topo
                .formula_cells
                .into_iter()
                .map(|(sheet, cell)| CellAddress { sheet, cell })
                .collect(),
            leaf_formulas: topo
                .leaf_formulas
                .into_iter()
                .map(|(sheet, cell)| CellAddress { sheet, cell })
                .collect(),
            referenced_inputs: topo
                .referenced_inputs
                .into_iter()
                .map(|(sheet, cell)| CellAddress { sheet, cell })
                .collect(),
        }
    }
}
