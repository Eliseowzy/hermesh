//! Hermesh-specific spreadsheet heuristics: label inference, workbook summary, and impact assembly.

use std::collections::BTreeSet;
use std::fmt::Write as _;

use betteroffice_xlsx::{
    CacheAuditResult, CellAddress, CellRef as BoCellRef, CellValue as BoCellValue, SheetId,
    SimulationResult, Workbook, XlsxSheetKind, builtin_format_code, format_value,
};
use her_protocol::doc::{CellChange, CellValue, Impact};

use crate::coords::{from_bo_cell, from_bo_range};

const MAX_AFFECTED: usize = 5_000;

/// Strips Excel's internal `_xlfn.`, `_xlws.`, and `_xlpm.` prefixes for display.
pub fn strip_formula_prefixes(formula: &str) -> String {
    let mut out = String::with_capacity(formula.len());
    let bytes = formula.as_bytes();
    let mut i = 0;
    let mut in_str = false;
    while i < bytes.len() {
        if bytes[i] == b'"' {
            in_str = !in_str;
            out.push('"');
            i += 1;
            continue;
        }
        if !in_str {
            let matched = ["_xlfn.", "_xlws.", "_xlpm."].iter().find(|p| {
                let pb = p.as_bytes();
                bytes.len() - i >= pb.len() && bytes[i..i + pb.len()].eq_ignore_ascii_case(pb)
            });
            if let Some(prefix) = matched {
                i += prefix.len();
                continue;
            }
        }
        let ch = formula[i..].chars().next().unwrap_or('\0');
        out.push(ch);
        i += ch.len_utf8();
    }
    out
}

/// Normalizes a hex color string (`#RRGGBB`, `AARRGGBB`, or `RRGGBB`) to 6-char uppercase `RRGGBB`.
pub fn format_hex_color(raw: &str) -> Option<String> {
    let s = raw.trim().trim_start_matches('#');
    let rgb = match s.len() {
        6 => s,
        8 => &s[2..],
        _ => return None,
    };
    if rgb.bytes().all(|b| b.is_ascii_hexdigit()) {
        Some(rgb.to_ascii_uppercase())
    } else {
        None
    }
}

pub fn to_protocol_value(v: &BoCellValue) -> Option<CellValue> {
    match v {
        BoCellValue::Number { value } => Some(CellValue::Number(*value)),
        BoCellValue::Text { value } => Some(CellValue::Text(value.clone())),
        BoCellValue::Bool { value } => Some(CellValue::Bool(*value)),
        BoCellValue::Error { value } => Some(CellValue::Error(value.as_str().to_owned())),
        BoCellValue::Empty => None,
    }
}

pub fn format_cell_display(wb: &Workbook, sheet: SheetId, cell: BoCellRef) -> (String, Option<String>) {
    let model = wb.model();
    let Some(s) = model.sheet(sheet) else {
        return (String::new(), None);
    };
    let Some(c) = s.cell(cell) else {
        return (String::new(), None);
    };
    let style_idx = s.effective_style(cell).unwrap_or(0) as usize;
    let code = model
        .styles
        .cell_xfs
        .get(style_idx)
        .and_then(|xf| xf.num_fmt_id)
        .and_then(|id| {
            model
                .styles
                .num_fmts
                .iter()
                .find(|(k, _)| *k == id)
                .map(|(_, v)| v.as_str())
                .or_else(|| builtin_format_code(id))
        })
        .unwrap_or("General");
    let formatted = format_value(&c.value, code, model.date_system);
    (formatted.text, formatted.color.as_deref().and_then(format_hex_color))
}

/// Scans up to 20 columns left on the same row, else 20 rows up in the same column, for a text label.
pub fn infer_label(wb: &Workbook, sheet: SheetId, cell: BoCellRef) -> Option<String> {
    let s = wb.model().sheet(sheet)?;
    let text_at = |at: BoCellRef| -> Option<String> {
        let BoCellValue::Text { value } = &s.cell(at)?.value else {
            return None;
        };
        let trimmed = value
            .trim()
            .trim_end_matches(['=', ':', '：'])
            .trim();
        (trimmed.chars().any(char::is_alphabetic)).then(|| trimmed.to_owned())
    };
    let min_col = cell.col.saturating_sub(20);
    for col in (min_col..cell.col).rev() {
        if let Some(label) = text_at(BoCellRef::new(cell.row, col)) {
            return Some(label);
        }
    }
    let min_row = cell.row.saturating_sub(20);
    for row in (min_row..cell.row).rev() {
        if let Some(label) = text_at(BoCellRef::new(row, cell.col)) {
            return Some(label);
        }
    }
    None
}

pub fn format_sheet_cell(wb: &Workbook, addr: CellAddress) -> String {
    let name = wb
        .model()
        .sheet(addr.sheet)
        .map(|s| s.name.as_str())
        .unwrap_or("?");
    format!("{name}!{}", from_bo_cell(addr.cell))
}

/// Builds the workbook structural summary returned by `doc_open`.
pub fn build_summary(
    wb: &mut Workbook,
    audit: &CacheAuditResult,
    calc_unavailable: Option<&str>,
) -> String {
    let mut out = String::new();
    let entries = wb.sheet_entries();
    let iterate = wb.model().iterate;
    let iterate_count = wb.model().iterate_count;
    let iterate_delta = wb.model().iterate_delta;

    let _ = writeln!(
        out,
        "Iterative calculation: {}.",
        if iterate {
            format!("on ({iterate_count} rounds, {iterate_delta})")
        } else {
            "off".to_owned()
        }
    );

    let names: Vec<String> = wb
        .model()
        .defined_names
        .iter()
        .filter(|n| !n.hidden && !n.name.to_ascii_lowercase().starts_with("_xlnm."))
        .take(30)
        .map(|n| format!("{} = {}", n.name, n.formula))
        .collect();
    if !names.is_empty() {
        let _ = writeln!(out, "Names: {}", names.join("; "));
    }

    let topo = wb.formula_topology();
    let cycles = wb.formula_cycles();

    for (idx, entry) in entries.iter().enumerate() {
        let kind = entry.kind.unwrap_or(XlsxSheetKind::Worksheet);
        if !matches!(kind, XlsxSheetKind::Worksheet | XlsxSheetKind::Chartsheet) {
            continue;
        }
        let sid = SheetId(idx as u32);
        if kind == XlsxSheetKind::Chartsheet {
            let _ = writeln!(out, "\n## {} (chart sheet)", entry.name);
            continue;
        }
        let Some(sheet) = wb.model().sheet(sid) else {
            continue;
        };
        let used = sheet
            .used_range()
            .map(|r| from_bo_range(r).to_string())
            .unwrap_or_else(|| "empty".to_owned());
        let formulas = topo
            .formula_cells
            .iter()
            .filter(|a| a.sheet == sid)
            .count();
        let prot = if wb.is_sheet_protected(sid) {
            ", protected"
        } else {
            ""
        };
        let _ = writeln!(out, "\n## {} {used}: {formulas} formulas{prot}", entry.name);

        let inputs: Vec<CellAddress> = topo
            .referenced_inputs
            .iter()
            .copied()
            .filter(|a| {
                a.sheet == sid
                    && wb
                        .model()
                        .sheet(sid)
                        .and_then(|s| s.cell(a.cell))
                        .is_some_and(|c| matches!(c.value, BoCellValue::Number { .. }))
            })
            .collect();
        if !inputs.is_empty() {
            let shown: Vec<String> = inputs
                .iter()
                .take(12)
                .map(|addr| {
                    let (text, _) = format_cell_display(wb, sid, addr.cell);
                    let label = infer_label(wb, sid, addr.cell)
                        .map(|l| format!("{l} "))
                        .unwrap_or_default();
                    format!("{label}{} = {text}", from_bo_cell(addr.cell))
                })
                .collect();
            let _ = writeln!(
                out,
                "Inputs ({}): {}{}",
                inputs.len(),
                shown.join("; "),
                if inputs.len() > 12 { "; …" } else { "" }
            );
        }
    }

    if let Some(err) = calc_unavailable {
        let _ = writeln!(
            out,
            "\nNo calculation here: {err}. Edits are written without their impact."
        );
        return out;
    }

    let labelled: Vec<String> = topo
        .leaf_formulas
        .iter()
        .filter_map(|addr| {
            let label = infer_label(wb, addr.sheet, addr.cell)?;
            let (text, _) = format_cell_display(wb, addr.sheet, addr.cell);
            Some(format!("{} {label} = {text}", format_sheet_cell(wb, *addr)))
        })
        .take(15)
        .collect();
    if !labelled.is_empty() {
        let _ = writeln!(
            out,
            "\nOutputs (formulas nothing else reads, {} in all): {}",
            topo.leaf_formulas.len(),
            labelled.join("; ")
        );
    }

    let held: Vec<String> = audit
        .held_external_or_addin
        .iter()
        .filter_map(|h| {
            let formula = wb
                .model()
                .sheet(h.address.sheet)?
                .cell(h.address.cell)?
                .formula
                .as_deref()?;
            let shown = strip_formula_prefixes(formula);
            let upper = shown.to_ascii_uppercase();
            let direct = upper.contains('[')
                || h.functions
                    .iter()
                    .any(|f| upper.contains(&format!("{}(", f.to_ascii_uppercase())));
            direct.then(|| format!("{} ={shown}", format_sheet_cell(wb, h.address)))
        })
        .take(10)
        .collect();
    if !held.is_empty() {
        let _ = writeln!(
            out,
            "Held at their saved value (add-in functions or links to other files; Excel recomputes them): {}",
            held.join("; ")
        );
    }

    if !cycles.is_empty() {
        let total: usize = cycles.iter().map(Vec::len).sum();
        let first: Vec<String> = cycles[0]
            .iter()
            .take(6)
            .map(|a| format_sheet_cell(wb, *a))
            .collect();
        let _ = writeln!(
            out,
            "Circular references: {} cycles, {total} cells, e.g. {}{}",
            cycles.len(),
            first.join(" → "),
            if iterate {
                ""
            } else {
                " (iteration is off: Excel reports them as errors)"
            }
        );
    }

    out
}

/// Converts a BetterOffice `SimulationResult` into `her_protocol::doc::Impact`.
pub fn build_impact(
    wb: &mut Workbook,
    sim: &SimulationResult,
    audit: &CacheAuditResult,
    calc_unavailable: Option<String>,
) -> Impact {
    let topo = wb.formula_topology();
    let leaf_set: BTreeSet<(SheetId, u32, u32)> = topo
        .leaf_formulas
        .iter()
        .map(|a| (a.sheet, a.cell.row, a.cell.col))
        .collect();

    let to_change = |d: &betteroffice_xlsx::SimulatedCellDelta, with_label: bool| -> CellChange {
        let sheet = wb
            .model()
            .sheet(d.address.sheet)
            .map(|s| s.name.clone())
            .unwrap_or_default();
        let label = with_label
            .then(|| infer_label(wb, d.address.sheet, d.address.cell))
            .flatten();
        CellChange {
            sheet,
            cell: from_bo_cell(d.address.cell).to_string(),
            label,
            before: to_protocol_value(&d.before),
            before_text: d.before_text.clone(),
            after: to_protocol_value(&d.after),
            after_text: d.after_text.clone(),
        }
    };

    let edited: Vec<CellChange> = sim.edited.iter().map(|d| to_change(d, false)).collect();
    let key_outputs: Vec<CellChange> = sim
        .changed
        .iter()
        .filter(|d| leaf_set.contains(&(d.address.sheet, d.address.cell.row, d.address.cell.col)))
        .map(|d| to_change(d, true))
        .collect();

    let affected_count = sim.changed.len();
    let affected: Vec<String> = sim
        .changed
        .iter()
        .take(MAX_AFFECTED)
        .map(|d| format_sheet_cell(wb, d.address))
        .collect();

    let mut needs_excel_set: BTreeSet<String> = BTreeSet::new();
    for addr in &audit.protected_cells {
        needs_excel_set.insert(format_sheet_cell(wb, *addr));
    }
    for addr in &sim.iteration.unconverged_cells {
        needs_excel_set.insert(format_sheet_cell(wb, *addr));
    }
    let needs_excel: Vec<String> = needs_excel_set.into_iter().take(MAX_AFFECTED).collect();

    Impact {
        edited,
        key_outputs,
        affected,
        affected_count,
        needs_excel,
        iterations: (sim.iteration.iterations > 0).then_some(sim.iteration.iterations),
        converged: sim.iteration.converged,
        calc_unavailable,
    }
}
