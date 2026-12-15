//! The spreadsheet side of the worker (spreadsheet-design §5.7): a workbook's working copy,
//! backed by `betteroffice_xlsx::Workbook` for `.xlsx`/`.xlsm`, plus lossless `Csv` and read-only `XlsBook`.

use std::cmp::Ordering;
use std::collections::{BTreeSet, HashMap};
use std::path::{Path, PathBuf};

use her_protocol::doc::{
    CellChange, CellData, CellInput, CellLook, CellValue, ColumnWidth, Impact, RowHeight,
    SheetInfo, SheetOp, SheetStructure, StructureKind,
};
use her_sheet::betteroffice_xlsx::{
    self as bo, AutofillOptions, CacheAuditOptions, CacheAuditResult, CalculationOptions,
    CellAddress, CellRange as BoRange, CellRef as BoCellRef, CellState, CellValue as BoValue,
    Fill, IterationPolicy, Op, RecalcOptions, SheetId, SortOptions, Workbook, XlsxSheetKind,
    XlsxSheetVisibility, translate_formula,
};
use her_sheet::cellref::{CellRef, Rect, parse_col};
use her_sheet::charts::load_sheet_charts;
use her_sheet::coords::{from_bo_cell, from_bo_range, to_bo_cell, to_bo_range};
use her_sheet::csv::Csv;
use her_sheet::heuristics::{
    build_impact, build_summary, format_cell_display, format_hex_color, infer_label,
    strip_formula_prefixes, to_protocol_value,
};
use her_sheet::xls::XlsBook;
use her_sheet::{Axis, NewValue, Shift, Value, general};
use serde::{Deserialize, Serialize};

use crate::autofill::{Filled, Shown, Source, extend};
use crate::kind::DocKind;

pub const MAX_CELLS: u64 = 10_000;
const MAX_STRUCTURE: u32 = 10_000;
pub const REFUSED: &str = "refused: ";
const CSV_WIDTH: f32 = 96.0;

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct SheetOpened {
    pub sheets: Vec<SheetInfo>,
    pub calc_unavailable: Option<String>,
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Cells {
    pub cells: Vec<CellData>,
    pub merges: Vec<String>,
    pub rows: Vec<RowHeight>,
}

fn width_px(chars: f64) -> f32 {
    (chars * 7.0 + 5.0).round() as f32
}

fn height_px(points: f64) -> f32 {
    (points * 4.0 / 3.0).round() as f32
}

pub use her_protocol::doc::FillDirection;
pub use her_protocol::doc::FoundCell as Found;
pub use her_protocol::doc::TraceDirection as Direction;

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Applied {
    pub impact: Impact,
    pub undo: Vec<SheetOp>,
}

struct SheetDoc {
    path: PathBuf,
    wb: Workbook,
    audit: CacheAuditResult,
}

type FlatCell = (CellRef, Value, String, Option<String>);

enum Flat {
    Csv {
        path: PathBuf,
        csv: Csv,
        name: String,
    },
    Xls(XlsBook),
}

enum Open {
    Xlsx(Box<SheetDoc>),
    Flat(Flat),
}

#[derive(Default)]
pub struct Sheets {
    docs: HashMap<u64, Open>,
}

fn flat_sheet(name: &str, rows: u32, cols: u32) -> SheetInfo {
    SheetInfo {
        name: name.to_string(),
        chart: false,
        used: (rows > 0 && cols > 0).then(|| format!("A1:{}", CellRef::new(rows, cols))),
        frozen: None,
        hidden: false,
        protected: false,
        columns: Vec::new(),
        default_width: CSV_WIDTH,
        default_height: 20.0,
        charts: Vec::new(),
    }
}

impl Flat {
    fn cells(&self, name: &str, rect: Option<Rect>) -> Option<Vec<FlatCell>> {
        let (first, last) = rect.map_or((1, u32::MAX), |r| (r.first.row, r.last.row));
        let inside = |at: CellRef| rect.is_none_or(|r| r.contains(at));
        match self {
            Flat::Csv { csv, name: n, .. } if n == name => Some(
                csv.records
                    .iter()
                    .enumerate()
                    .skip(first as usize - 1)
                    .take((last - first) as usize + 1)
                    .flat_map(|(r, rec)| {
                        rec.fields
                            .iter()
                            .enumerate()
                            .map(move |(c, f)| (CellRef::new(r as u32 + 1, c as u32 + 1), f))
                    })
                    .filter(|(at, f)| !f.text.is_empty() && inside(*at))
                    .map(|(at, f)| (at, csv.value(at), f.text.clone(), None))
                    .collect(),
            ),
            Flat::Xls(book) => book.sheets.iter().find(|s| s.name == name).map(|s| {
                s.cells
                    .range(CellRef::new(first, 0)..=CellRef::new(last, u32::MAX))
                    .filter(|(at, _)| inside(**at))
                    .map(|(at, c)| (*at, c.value.clone(), c.text.clone(), c.formula.clone()))
                    .collect()
            }),
            _ => None,
        }
    }
}

fn refusal(e: her_sheet::Error) -> String {
    match e {
        her_sheet::Error::Unsupported(m) | her_sheet::Error::Formula(m) => format!("{REFUSED}{m}"),
        other => other.to_string(),
    }
}

fn bo_refusal(e: bo::Error) -> String {
    let msg = e.to_string();
    if msg.starts_with(REFUSED) {
        msg
    } else {
        format!("{REFUSED}{msg}")
    }
}

fn protocol_flat_value(v: &Value) -> Option<CellValue> {
    match v {
        Value::Number(n) => Some(CellValue::Number(*n)),
        Value::Text(t) => Some(CellValue::Text(t.clone())),
        Value::Bool(b) => Some(CellValue::Bool(*b)),
        Value::Error(e) => Some(CellValue::Error(e.clone())),
        Value::Empty => None,
    }
}

fn formula_text(f: &str) -> String {
    if f.starts_with('=') {
        f.to_owned()
    } else {
        format!("={f}")
    }
}

pub(crate) fn clean_text(s: &str) -> String {
    s.chars()
        .filter(|&c| !c.is_control() || c == '\t' || c == '\n')
        .collect()
}

fn new_value(input: &CellInput) -> NewValue {
    match input {
        CellInput::Number(n) => NewValue::Number { value: *n },
        CellInput::Bool(b) => NewValue::Bool { value: *b },
        CellInput::Text(t) => NewValue::Text {
            value: clean_text(t),
        },
    }
}

fn ranges_intersect(a: BoRange, b: BoRange) -> bool {
    a.start.row <= b.end.row
        && a.end.row >= b.start.row
        && a.start.col <= b.end.col
        && a.end.col >= b.start.col
}

fn sheet_info_list(wb: &Workbook) -> Vec<SheetInfo> {
    let entries = wb.sheet_entries();
    let mut out = Vec::new();
    for (idx, entry) in entries.iter().enumerate() {
        let kind = entry.kind.unwrap_or(XlsxSheetKind::Worksheet);
        if !matches!(kind, XlsxSheetKind::Worksheet | XlsxSheetKind::Chartsheet) {
            continue;
        }
        let sid = SheetId(idx as u32);
        let is_chart = kind == XlsxSheetKind::Chartsheet;
        let hidden = entry.visibility != XlsxSheetVisibility::Visible;
        let Some(s) = wb.model().sheet(sid) else {
            continue;
        };
        let default_chars = s.format.default_col_width.unwrap_or(8.43);
        let default_pts = s.format.default_row_height_pt.unwrap_or(15.0);
        let used = (!is_chart)
            .then(|| s.used_range().map(|r| from_bo_range(r).to_string()))
            .flatten();
        let frozen = s
            .freeze_pane
            .map(|f| (f.rows, f.cols))
            .filter(|&(r, c)| r > 0 || c > 0);
        let protected = wb.is_sheet_protected(sid);

        let mut columns: Vec<ColumnWidth> = Vec::new();
        for (&col, &raw_w) in &s.col_widths {
            let col_hidden = s.col_hidden(col);
            let chars = if col_hidden {
                s.hidden_col_widths
                    .get(&col)
                    .copied()
                    .unwrap_or(default_chars)
            } else {
                raw_w
            };
            let px = width_px(chars);
            let col1 = col + 1;
            if let Some(last) = columns.last_mut()
                && last.last + 1 == col1
                && (last.width - px).abs() < 0.01
                && last.hidden == col_hidden
            {
                last.last = col1;
            } else {
                columns.push(ColumnWidth {
                    first: col1,
                    last: col1,
                    width: px,
                    hidden: col_hidden,
                });
            }
        }

        let charts = if is_chart {
            Vec::new()
        } else {
            load_sheet_charts(wb, sid)
        };

        out.push(SheetInfo {
            name: entry.name.clone(),
            chart: is_chart,
            used,
            frozen,
            hidden,
            protected,
            columns,
            default_width: width_px(default_chars),
            default_height: height_px(default_pts),
            charts,
        });
    }
    out
}

fn resolve_sheet(wb: &Workbook, name: &str) -> Result<(SheetId, XlsxSheetKind), String> {
    for (idx, entry) in wb.sheet_entries().into_iter().enumerate() {
        if entry.name == name {
            return Ok((
                SheetId(idx as u32),
                entry.kind.unwrap_or(XlsxSheetKind::Worksheet),
            ));
        }
    }
    Err(format!("no sheet named {name}"))
}

fn cell_look(wb: &Workbook, sid: SheetId, at: BoCellRef, format_color: Option<String>) -> CellLook {
    let model = wb.model();
    let Some(s) = model.sheet(sid) else {
        return CellLook::default();
    };
    let Some(style_idx) = s.effective_style(at) else {
        return CellLook {
            color: format_color,
            ..CellLook::default()
        };
    };
    let Some(xf) = model.styles.cell_xfs.get(style_idx as usize) else {
        return CellLook {
            color: format_color,
            ..CellLook::default()
        };
    };

    let (bold, italic, font_color) = xf
        .font
        .and_then(|fi| model.styles.fonts.get(fi as usize))
        .map(|f| {
            let c = f
                .color
                .as_ref()
                .and_then(|col| model.styles.resolve_color(col))
                .and_then(|hex| format_hex_color(&hex));
            (f.bold, f.italic, c)
        })
        .unwrap_or((false, false, None));

    let fill_color = xf
        .fill
        .and_then(|fi| model.styles.fills.get(fi as usize))
        .and_then(|fl| match fl {
            Fill::Solid(c) => model.styles.resolve_color(c),
            Fill::Pattern { fg: Some(c), .. } => model.styles.resolve_color(c),
            Fill::None | Fill::Pattern { fg: None, .. } => None,
        })
        .and_then(|hex| format_hex_color(&hex));

    let align = xf
        .alignment
        .as_ref()
        .and_then(|a| a.h)
        .map(|h| h.as_sml())
        .filter(|&a| a != "general")
        .map(str::to_owned);

    CellLook {
        bold,
        italic,
        color: format_color.or(font_color),
        fill: fill_color,
        align,
    }
}

fn check_editable_cell(
    wb: &Workbook,
    sid: SheetId,
    kind: XlsxSheetKind,
    sheet_name: &str,
    cell1: CellRef,
    at: BoCellRef,
) -> Result<(), String> {
    if kind == XlsxSheetKind::Chartsheet {
        return Err(format!("{REFUSED}{sheet_name} is a chart sheet"));
    }
    if kind != XlsxSheetKind::Worksheet {
        return Err(format!("{REFUSED}{sheet_name} is not a worksheet"));
    }
    if wb.is_sheet_protected(sid) {
        return Err(format!("{REFUSED}sheet {sheet_name} is protected"));
    }
    let Some(s) = wb.model().sheet(sid) else {
        return Err(format!("no sheet named {sheet_name}"));
    };
    for &m in &s.merges {
        if m.contains(at) && m.start != at {
            return Err(format!(
                "{REFUSED}{cell1} is inside merged range {}",
                from_bo_range(m)
            ));
        }
    }
    for t in &wb.model().tables {
        if t.sheet == sid
            && t.header_rows > 0
            && t.range.contains(at)
            && at.row < t.range.start.row + t.header_rows
        {
            return Err(format!("{REFUSED}{cell1} is a table header"));
        }
    }
    for (_, spill) in s.array_formulas() {
        if spill.contains(at) {
            return Err(format!("{REFUSED}{cell1} is part of an array formula"));
        }
    }
    Ok(())
}

fn converge_options(from_zero: bool) -> RecalcOptions {
    RecalcOptions {
        now_serial: None,
        rand_seed: None,
        iteration: IterationPolicy::Converge {
            max_iterations: None,
            max_change: None,
            from_zero,
        },
    }
}

fn planned_to_sheet_op(sheet: &str, w: bo::PlannedCellWrite) -> SheetOp {
    let at1 = from_bo_cell(w.cell).to_string();
    if let Some(f) = w.formula {
        return SheetOp::SetFormula {
            sheet: sheet.to_owned(),
            cell: at1,
            formula: formula_text(&strip_formula_prefixes(&f)),
        };
    }
    match w.value {
        BoValue::Number { value } => SheetOp::SetValue {
            sheet: sheet.to_owned(),
            cell: at1,
            value: CellInput::Number(value),
        },
        BoValue::Bool { value } => SheetOp::SetValue {
            sheet: sheet.to_owned(),
            cell: at1,
            value: CellInput::Bool(value),
        },
        BoValue::Text { value } => SheetOp::SetValue {
            sheet: sheet.to_owned(),
            cell: at1,
            value: CellInput::Text(value),
        },
        BoValue::Empty | BoValue::Error { .. } => SheetOp::Clear {
            sheet: sheet.to_owned(),
            range: at1,
        },
    }
}

fn flat_sort_order(a: &Value, b: &Value, descending: bool) -> Ordering {
    let empty_a = matches!(a, Value::Empty);
    let empty_b = matches!(b, Value::Empty);
    if empty_a || empty_b {
        return empty_a.cmp(&empty_b);
    }
    let rank = |v: &Value| match v {
        Value::Number(_) => 0u8,
        Value::Text(_) => 1,
        Value::Bool(_) => 2,
        Value::Error(_) => 3,
        Value::Empty => 4,
    };
    let ord = match (a, b) {
        (Value::Number(x), Value::Number(y)) => x.total_cmp(y),
        (Value::Text(x), Value::Text(y)) => x.to_lowercase().cmp(&y.to_lowercase()),
        (Value::Bool(x), Value::Bool(y)) => x.cmp(y),
        (Value::Error(x), Value::Error(y)) => x.cmp(y),
        _ => rank(a).cmp(&rank(b)),
    };
    if descending { ord.reverse() } else { ord }
}

fn flat_copy_op(sheet: &str, csv: &Csv, from: CellRef, to: CellRef) -> SheetOp {
    match csv.text_at(from).unwrap_or("") {
        "" => SheetOp::Clear {
            sheet: sheet.to_owned(),
            range: to.to_string(),
        },
        t => SheetOp::SetValue {
            sheet: sheet.to_owned(),
            cell: to.to_string(),
            value: CellInput::Text(t.to_owned()),
        },
    }
}

impl Sheets {
    pub fn open(
        &mut self,
        handle: u64,
        path: &Path,
        name: Option<&str>,
    ) -> Result<SheetOpened, String> {
        let bytes = std::fs::read(path).map_err(|e| e.to_string())?;
        self.open_bytes(handle, path, name, &bytes)
    }

    fn open_bytes(
        &mut self,
        handle: u64,
        path: &Path,
        name: Option<&str>,
        bytes: &[u8],
    ) -> Result<SheetOpened, String> {
        let kind = path
            .extension()
            .and_then(|e| e.to_str())
            .and_then(DocKind::from_ext);
        if let Some(kind @ (DocKind::Csv | DocKind::Tsv)) = kind {
            let csv = Csv::parse(bytes, kind == DocKind::Tsv).map_err(|e| e.to_string())?;
            let name = name
                .map(str::to_string)
                .or_else(|| path.file_stem().map(|s| s.to_string_lossy().into_owned()))
                .unwrap_or_else(|| "CSV".into());
            let sheets = vec![flat_sheet(&name, csv.rows(), csv.cols())];
            self.docs.insert(
                handle,
                Open::Flat(Flat::Csv {
                    path: path.to_path_buf(),
                    csv,
                    name,
                }),
            );
            return Ok(SheetOpened {
                sheets,
                calc_unavailable: Some("a CSV holds values only".into()),
            });
        }
        if kind == Some(DocKind::Xls) {
            let book = XlsBook::open(bytes).map_err(|e| e.to_string())?;
            let sheets = book
                .sheets
                .iter()
                .map(|s| {
                    let last = s.cells.keys().fold(CellRef::new(0, 0), |m, c| {
                        CellRef::new(m.row.max(c.row), m.col.max(c.col))
                    });
                    flat_sheet(&s.name, last.row, last.col)
                })
                .collect();
            self.docs.insert(handle, Open::Flat(Flat::Xls(book)));
            return Ok(SheetOpened {
                sheets,
                calc_unavailable: Some("a legacy .xls is read only".into()),
            });
        }

        let mut wb =
            Workbook::open(bytes).map_err(|e| format!("cannot open the workbook: {e}"))?;
        let audit = wb.audit_cache(CacheAuditOptions::default());
        let sheets = sheet_info_list(&wb);
        self.docs.insert(
            handle,
            Open::Xlsx(Box::new(SheetDoc {
                path: path.to_path_buf(),
                wb,
                audit,
            })),
        );
        Ok(SheetOpened {
            sheets,
            calc_unavailable: None,
        })
    }

    pub fn close(&mut self, handle: u64) -> bool {
        self.docs.remove(&handle).is_some()
    }

    fn flat_cells(flat: &Flat, sheet: &str, range: &str) -> Result<Cells, String> {
        let rect = Rect::parse(range).ok_or_else(|| format!("not a range: {range}"))?;
        let all = flat
            .cells(sheet, Some(rect))
            .ok_or_else(|| format!("no sheet named {sheet}"))?;
        let cells = all
            .into_iter()
            .map(|(at, value, text, formula)| CellData {
                cell: at.to_string(),
                value: protocol_flat_value(&value),
                text,
                formula: formula.map(|f| formula_text(&f)),
                look: CellLook::default(),
            })
            .collect();
        Ok(Cells {
            cells,
            merges: Vec::new(),
            rows: Vec::new(),
        })
    }

    fn flat_apply(flat: &mut Flat, ops: &[SheetOp], preview: bool) -> Result<Applied, String> {
        let Flat::Csv { path, csv, name } = flat else {
            return Err(format!(
                "{REFUSED}a legacy .xls is read only here: open it in your spreadsheet app and save it as .xlsx to edit it"
            ));
        };
        let mut edits: Vec<(CellRef, NewValue)> = Vec::new();
        for op in ops {
            let target = match op {
                SheetOp::SetValue { sheet, .. }
                | SheetOp::SetFormula { sheet, .. }
                | SheetOp::Clear { sheet, .. } => sheet,
            };
            if target != name {
                return Err(format!("no sheet named {target}"));
            }
            match op {
                SheetOp::SetValue { cell, value, .. } => {
                    let at = CellRef::parse(cell).ok_or_else(|| format!("not a cell: {cell}"))?;
                    edits.push((at, new_value(value)));
                }
                SheetOp::SetFormula { .. } => {
                    return Err(format!(
                        "{REFUSED}a CSV keeps values only, not formulas: type the value, or save the file as .xlsx"
                    ));
                }
                SheetOp::Clear { range, .. } => {
                    let r = Rect::parse(range).ok_or_else(|| format!("not a range: {range}"))?;
                    let rows = csv
                        .records
                        .iter()
                        .enumerate()
                        .skip(r.first.row as usize - 1)
                        .take((r.last.row - r.first.row) as usize + 1);
                    for (i, rec) in rows {
                        for (j, f) in rec.fields.iter().enumerate() {
                            let at = CellRef::new(i as u32 + 1, j as u32 + 1);
                            if r.contains(at) && !f.text.is_empty() {
                                edits.push((at, NewValue::Empty));
                            }
                        }
                    }
                }
            }
        }
        if edits.is_empty() || edits.len() as u64 > MAX_CELLS {
            return Err(format!(
                "{REFUSED}edit between 1 and {MAX_CELLS} cells at a time"
            ));
        }
        let shown = |v: &Value| match v {
            Value::Number(n) => general(*n),
            Value::Text(t) => t.clone(),
            Value::Bool(b) => (if *b { "TRUE" } else { "FALSE" }).into(),
            _ => String::new(),
        };
        let undo = edits
            .iter()
            .map(|(at, _)| match csv.text_at(*at).unwrap_or("") {
                "" => SheetOp::Clear {
                    sheet: name.clone(),
                    range: at.to_string(),
                },
                t => SheetOp::SetValue {
                    sheet: name.clone(),
                    cell: at.to_string(),
                    value: CellInput::Text(t.to_string()),
                },
            })
            .collect();
        let edited = edits
            .iter()
            .map(|(at, v)| {
                let after = match v {
                    NewValue::Number { value } => Value::Number(*value),
                    NewValue::Text { value } => Value::Text(value.clone()),
                    NewValue::Bool { value } => Value::Bool(*value),
                    _ => Value::Empty,
                };
                let before = csv.value(*at);
                CellChange {
                    sheet: name.clone(),
                    cell: at.to_string(),
                    before_text: shown(&before),
                    after_text: shown(&after),
                    before: protocol_flat_value(&before),
                    after: protocol_flat_value(&after),
                    label: None,
                }
            })
            .collect();
        if !preview {
            let bytes = csv.write(&edits).map_err(refusal)?;
            let next = Csv::parse(&bytes, csv.delimiter == '\t').map_err(|e| e.to_string())?;
            crate::atomic::write(path, &bytes).map_err(|e| e.to_string())?;
            *csv = next;
        }
        Ok(Applied {
            impact: Impact {
                edited,
                converged: true,
                ..Default::default()
            },
            undo,
        })
    }

    fn doc(&mut self, handle: u64) -> Result<&mut SheetDoc, String> {
        match self.docs.get_mut(&handle) {
            Some(Open::Xlsx(doc)) => Ok(doc),
            _ => Err("the document is not open".to_string()),
        }
    }

    fn flat(&mut self, handle: u64) -> Option<&mut Flat> {
        match self.docs.get_mut(&handle) {
            Some(Open::Flat(flat)) => Some(flat),
            _ => None,
        }
    }

    pub fn cells(&mut self, handle: u64, sheet: &str, range: &str) -> Result<Cells, String> {
        if let Some(flat) = self.flat(handle) {
            return Self::flat_cells(flat, sheet, range);
        }
        let doc = self.doc(handle)?;
        let (sid, kind) = resolve_sheet(&doc.wb, sheet)?;
        let rect = Rect::parse(range).ok_or_else(|| format!("not a range: {range}"))?;
        let size = (rect.last.row - rect.first.row + 1) as u64
            * (rect.last.col - rect.first.col + 1) as u64;
        if size > MAX_CELLS {
            return Err(format!(
                "{range} has {size} cells; ask for at most {MAX_CELLS} at a time"
            ));
        }
        if kind != XlsxSheetKind::Worksheet {
            return Ok(Cells {
                cells: Vec::new(),
                merges: Vec::new(),
                rows: Vec::new(),
            });
        }
        let bo_rect = to_bo_range(rect);
        let Some(s) = doc.wb.model().sheet(sid) else {
            return Ok(Cells {
                cells: Vec::new(),
                merges: Vec::new(),
                rows: Vec::new(),
            });
        };

        let mut cells = Vec::new();
        for (at, c) in s.cells_in_range(bo_rect) {
            let (text, format_color) = format_cell_display(&doc.wb, sid, at);
            let look = cell_look(&doc.wb, sid, at, format_color);
            let formula = c
                .formula
                .as_deref()
                .map(|f| formula_text(&strip_formula_prefixes(f)));
            if matches!(c.value, BoValue::Empty) && formula.is_none() && look == CellLook::default()
            {
                continue;
            }
            cells.push(CellData {
                cell: from_bo_cell(at).to_string(),
                value: to_protocol_value(&c.value),
                text,
                formula,
                look,
            });
        }

        let merges = s
            .merges
            .iter()
            .filter(|&&m| ranges_intersect(m, bo_rect))
            .map(|&m| from_bo_range(m).to_string())
            .collect();

        let rows = s
            .row_heights
            .range(bo_rect.start.row..=bo_rect.end.row)
            .map(|(&r, &pt)| {
                let hidden = s.row_hidden(r);
                let height = if hidden {
                    s.hidden_row_heights
                        .get(&r)
                        .copied()
                        .map(height_px)
                        .unwrap_or(0.0)
                } else {
                    height_px(pt)
                };
                RowHeight {
                    row: r + 1,
                    height,
                    hidden,
                }
            })
            .collect();

        Ok(Cells {
            cells,
            merges,
            rows,
        })
    }

    pub fn recalc(&mut self, handle: u64, circular_only: bool) -> Result<Impact, String> {
        if self.flat(handle).is_some() {
            return Err(format!("{REFUSED}this format has no calculation engine"));
        }
        let doc = self.doc(handle)?;
        let mut sim = doc.wb.simulate_recalc(converge_options(circular_only));
        if circular_only {
            let mut scope: BTreeSet<(SheetId, u32, u32)> = BTreeSet::new();
            let cycles = doc.wb.formula_cycles();
            for cycle in cycles {
                for addr in cycle {
                    scope.insert((addr.sheet, addr.cell.row, addr.cell.col));
                    for step in doc.wb.trace_dependents(addr, 128, 50_000) {
                        scope.insert((
                            step.address.sheet,
                            step.address.cell.row,
                            step.address.cell.col,
                        ));
                    }
                }
            }
            sim.changed.retain(|d| {
                scope.contains(&(d.address.sheet, d.address.cell.row, d.address.cell.col))
            });
        }
        Ok(build_impact(&mut doc.wb, &sim, &doc.audit, None))
    }

    pub fn apply(
        &mut self,
        handle: u64,
        ops: &[SheetOp],
        preview: bool,
    ) -> Result<Applied, String> {
        if let Some(flat) = self.flat(handle) {
            return Self::flat_apply(flat, ops, preview);
        }
        let doc = self.doc(handle)?;
        let mut bo_ops: Vec<Op> = Vec::new();
        let mut undo_seen: BTreeSet<(SheetId, u32, u32)> = BTreeSet::new();
        let mut undo: Vec<SheetOp> = Vec::new();

        let mut record_undo = |wb: &Workbook, sid: SheetId, sheet_name: &str, at: BoCellRef| {
            if !undo_seen.insert((sid, at.row, at.col)) {
                return;
            }
            let cell_str = from_bo_cell(at).to_string();
            let Some(c) = wb.model().sheet(sid).and_then(|s| s.cell(at)) else {
                undo.push(SheetOp::Clear {
                    sheet: sheet_name.to_owned(),
                    range: cell_str,
                });
                return;
            };
            if let Some(f) = c.formula.as_deref() {
                undo.push(SheetOp::SetFormula {
                    sheet: sheet_name.to_owned(),
                    cell: cell_str,
                    formula: formula_text(&strip_formula_prefixes(f)),
                });
                return;
            }
            match &c.value {
                BoValue::Number { value } => undo.push(SheetOp::SetValue {
                    sheet: sheet_name.to_owned(),
                    cell: cell_str,
                    value: CellInput::Number(*value),
                }),
                BoValue::Bool { value } => undo.push(SheetOp::SetValue {
                    sheet: sheet_name.to_owned(),
                    cell: cell_str,
                    value: CellInput::Bool(*value),
                }),
                BoValue::Text { value } => undo.push(SheetOp::SetValue {
                    sheet: sheet_name.to_owned(),
                    cell: cell_str,
                    value: CellInput::Text(value.clone()),
                }),
                BoValue::Empty | BoValue::Error { .. } => undo.push(SheetOp::Clear {
                    sheet: sheet_name.to_owned(),
                    range: cell_str,
                }),
            }
        };

        for op in ops {
            match op {
                SheetOp::SetValue { sheet, cell, value } => {
                    let (sid, kind) = resolve_sheet(&doc.wb, sheet)?;
                    let cell1 =
                        CellRef::parse(cell).ok_or_else(|| format!("not a cell: {cell}"))?;
                    let at = to_bo_cell(cell1);
                    check_editable_cell(&doc.wb, sid, kind, sheet, cell1, at)?;
                    if let CellInput::Number(n) = value
                        && !n.is_finite()
                    {
                        return Err(format!("{REFUSED}number must be finite"));
                    }
                    let style = doc
                        .wb
                        .model()
                        .sheet(sid)
                        .and_then(|s| s.cell(at))
                        .and_then(|c| c.style);
                    let val = match value {
                        CellInput::Number(n) => BoValue::Number { value: *n },
                        CellInput::Bool(b) => BoValue::Bool { value: *b },
                        CellInput::Text(t) => BoValue::Text {
                            value: clean_text(t),
                        },
                    };
                    record_undo(&doc.wb, sid, sheet, at);
                    bo_ops.push(Op::SetCell {
                        sheet: sid,
                        at,
                        cell: CellState {
                            value: val,
                            formula: None,
                            style,
                        },
                    });
                }
                SheetOp::SetFormula {
                    sheet,
                    cell,
                    formula,
                } => {
                    let (sid, kind) = resolve_sheet(&doc.wb, sheet)?;
                    let cell1 =
                        CellRef::parse(cell).ok_or_else(|| format!("not a cell: {cell}"))?;
                    let at = to_bo_cell(cell1);
                    check_editable_cell(&doc.wb, sid, kind, sheet, cell1, at)?;
                    let raw = formula.trim();
                    let body = raw.strip_prefix('=').unwrap_or(raw).trim();
                    if body.is_empty() {
                        return Err(format!("{REFUSED}empty formula"));
                    }
                    let style = doc
                        .wb
                        .model()
                        .sheet(sid)
                        .and_then(|s| s.cell(at))
                        .and_then(|c| c.style);
                    record_undo(&doc.wb, sid, sheet, at);
                    bo_ops.push(Op::SetCell {
                        sheet: sid,
                        at,
                        cell: CellState {
                            value: BoValue::Empty,
                            formula: Some(body.to_owned()),
                            style,
                        },
                    });
                }
                SheetOp::Clear { sheet, range } => {
                    let (sid, kind) = resolve_sheet(&doc.wb, sheet)?;
                    let rect =
                        Rect::parse(range).ok_or_else(|| format!("not a range: {range}"))?;
                    let bo_rect = to_bo_range(rect);
                    let targets: Vec<(BoCellRef, Option<u32>)> = doc
                        .wb
                        .model()
                        .sheet(sid)
                        .map(|s| {
                            s.cells_in_range(bo_rect)
                                .filter(|(_, c)| {
                                    c.formula.is_some() || !matches!(c.value, BoValue::Empty)
                                })
                                .map(|(at, c)| (at, c.style))
                                .collect()
                        })
                        .unwrap_or_default();
                    if targets.is_empty() {
                        check_editable_cell(
                            &doc.wb,
                            sid,
                            kind,
                            sheet,
                            rect.first,
                            bo_rect.start,
                        )?;
                    }
                    for (at, style) in targets {
                        check_editable_cell(&doc.wb, sid, kind, sheet, from_bo_cell(at), at)?;
                        record_undo(&doc.wb, sid, sheet, at);
                        bo_ops.push(Op::SetCell {
                            sheet: sid,
                            at,
                            cell: CellState {
                                value: BoValue::Empty,
                                formula: None,
                                style,
                            },
                        });
                    }
                }
            }
        }

        if bo_ops.is_empty() {
            return Err("nothing to change".to_owned());
        }
        if bo_ops.len() as u64 > MAX_CELLS {
            return Err(format!(
                "{REFUSED}edit between 1 and {MAX_CELLS} cells at a time"
            ));
        }

        let sim = if preview {
            doc.wb
                .simulate_ops(&bo_ops, converge_options(false))
                .map_err(bo_refusal)?
        } else {
            let s = doc
                .wb
                .apply_ops_with_report(bo_ops, converge_options(false))
                .map_err(bo_refusal)?;
            let persisted = doc.wb.save().map_err(bo_refusal).and_then(|saved| {
                crate::atomic::write(&doc.path, &saved).map_err(|e| e.to_string())
            });
            if let Err(error) = persisted {
                // The engine has already applied the edit. Keep the live handle at
                // the revision still on disk, even when the directory is full.
                let path = doc.path.clone();
                self.open(handle, &path, None)?;
                return Err(error);
            }
            s
        };

        let impact = build_impact(&mut doc.wb, &sim, &doc.audit, None);
        Ok(Applied { impact, undo })
    }

    pub fn find(&mut self, handle: u64, query: &str, limit: usize) -> Result<Vec<Found>, String> {
        let needle = query.to_lowercase();
        if needle.is_empty() || limit == 0 {
            return Ok(Vec::new());
        }
        if let Some(flat) = self.flat(handle) {
            let mut out = Vec::new();
            let names: Vec<String> = match flat {
                Flat::Csv { name, .. } => vec![name.clone()],
                Flat::Xls(book) => book.sheets.iter().map(|s| s.name.clone()).collect(),
            };
            for s_name in names {
                let Some(cells) = flat.cells(&s_name, None) else {
                    continue;
                };
                for (at, _, text, formula) in cells {
                    let f_shown = formula.as_deref().map(strip_formula_prefixes);
                    let matches = text.to_lowercase().contains(&needle)
                        || f_shown
                            .as_ref()
                            .is_some_and(|f| f.to_lowercase().contains(&needle));
                    if matches {
                        out.push(Found {
                            sheet: s_name.clone(),
                            cell: at.to_string(),
                            label: None,
                            text,
                            formula: f_shown.map(|f| formula_text(&f)),
                            depth: 0,
                            via: None,
                        });
                        if out.len() >= limit {
                            return Ok(out);
                        }
                    }
                }
            }
            return Ok(out);
        }

        let doc = self.doc(handle)?;
        let entries = doc.wb.sheet_entries();
        let mut out = Vec::new();
        for (idx, entry) in entries.iter().enumerate() {
            if entry.kind.unwrap_or(XlsxSheetKind::Worksheet) != XlsxSheetKind::Worksheet {
                continue;
            }
            let sid = SheetId(idx as u32);
            let Some(s) = doc.wb.model().sheet(sid) else {
                continue;
            };
            for (at, c) in s.iter_cells() {
                let (text, _) = format_cell_display(&doc.wb, sid, at);
                let f_shown = c.formula.as_deref().map(strip_formula_prefixes);
                let matches = text.to_lowercase().contains(&needle)
                    || f_shown
                        .as_ref()
                        .is_some_and(|f| f.to_lowercase().contains(&needle));
                if matches {
                    out.push(Found {
                        sheet: entry.name.clone(),
                        cell: from_bo_cell(at).to_string(),
                        label: infer_label(&doc.wb, sid, at),
                        text,
                        formula: f_shown.map(|f| formula_text(&f)),
                        depth: 0,
                        via: None,
                    });
                    if out.len() >= limit {
                        return Ok(out);
                    }
                }
            }
        }
        Ok(out)
    }

    pub fn trace(
        &mut self,
        handle: u64,
        sheet: &str,
        cell: &str,
        direction: Direction,
        depth: u32,
    ) -> Result<Vec<Found>, String> {
        if self.flat(handle).is_some() {
            return Err(format!("{REFUSED}this format has no formulas to trace"));
        }
        let doc = self.doc(handle)?;
        let (sid, kind) = resolve_sheet(&doc.wb, sheet)?;
        if kind != XlsxSheetKind::Worksheet {
            return Err(format!("{REFUSED}{sheet} is not a worksheet"));
        }
        let cell1 = CellRef::parse(cell).ok_or_else(|| format!("not a cell: {cell}"))?;
        let start = CellAddress {
            sheet: sid,
            cell: to_bo_cell(cell1),
        };
        let depth = depth.clamp(1, 10);
        let steps = match direction {
            Direction::Up => doc.wb.trace_precedents(start, depth, 500),
            Direction::Down => doc.wb.trace_dependents(start, depth, 500),
        };

        let mut out = Vec::with_capacity(steps.len());
        for step in steps {
            let s_name = doc
                .wb
                .model()
                .sheet(step.address.sheet)
                .map(|s| s.name.clone())
                .unwrap_or_default();
            let via_name = doc
                .wb
                .model()
                .sheet(step.via.sheet)
                .map(|s| s.name.as_str())
                .unwrap_or("?");
            let (text, _) = format_cell_display(&doc.wb, step.address.sheet, step.address.cell);
            let formula = doc
                .wb
                .model()
                .sheet(step.address.sheet)
                .and_then(|s| s.cell(step.address.cell))
                .and_then(|c| c.formula.as_deref())
                .map(|f| formula_text(&strip_formula_prefixes(f)));
            out.push(Found {
                sheet: s_name,
                cell: from_bo_cell(step.address.cell).to_string(),
                label: infer_label(&doc.wb, step.address.sheet, step.address.cell),
                text,
                formula,
                depth: step.depth,
                via: Some(format!("{via_name}!{}", from_bo_cell(step.via.cell))),
            });
        }
        Ok(out)
    }

    pub fn fill(
        &mut self,
        handle: u64,
        sheet: &str,
        range: &str,
        direction: FillDirection,
    ) -> Result<Vec<SheetOp>, String> {
        let rect = Rect::parse(range).ok_or_else(|| format!("not a range: {range}"))?;
        let targets = match direction {
            FillDirection::Down => {
                (rect.last.row - rect.first.row) as u64
                    * (rect.last.col - rect.first.col + 1) as u64
            }
            FillDirection::Right => {
                (rect.last.row - rect.first.row + 1) as u64
                    * (rect.last.col - rect.first.col) as u64
            }
        };
        if targets == 0 {
            return Err(format!(
                "{REFUSED}select at least two rows or columns to fill"
            ));
        }
        if targets > MAX_CELLS {
            return Err(format!(
                "{REFUSED}fill at most {MAX_CELLS} cells at a time"
            ));
        }

        if let Some(flat) = self.flat(handle) {
            let Flat::Csv { csv, name, .. } = flat else {
                return Err(format!("{REFUSED}a legacy .xls is read only"));
            };
            if sheet != name {
                return Err(format!("no sheet named {sheet}"));
            }
            let mut ops = Vec::new();
            match direction {
                FillDirection::Down => {
                    for r in (rect.first.row + 1)..=rect.last.row {
                        for c in rect.first.col..=rect.last.col {
                            ops.push(flat_copy_op(
                                sheet,
                                csv,
                                CellRef::new(rect.first.row, c),
                                CellRef::new(r, c),
                            ));
                        }
                    }
                }
                FillDirection::Right => {
                    for r in rect.first.row..=rect.last.row {
                        for c in (rect.first.col + 1)..=rect.last.col {
                            ops.push(flat_copy_op(
                                sheet,
                                csv,
                                CellRef::new(r, rect.first.col),
                                CellRef::new(r, c),
                            ));
                        }
                    }
                }
            }
            return Ok(ops);
        }

        let doc = self.doc(handle)?;
        let (sid, kind) = resolve_sheet(&doc.wb, sheet)?;
        if kind != XlsxSheetKind::Worksheet {
            return Err(format!("{REFUSED}{sheet} is not a worksheet"));
        }
        let Some(s) = doc.wb.model().sheet(sid) else {
            return Err(format!("no sheet named {sheet}"));
        };

        let copy_cell = |from1: CellRef, to1: CellRef| -> Result<SheetOp, String> {
            let from = to_bo_cell(from1);
            let to = to_bo_cell(to1);
            let Some(c) = s.cell(from) else {
                return Ok(SheetOp::Clear {
                    sheet: sheet.to_owned(),
                    range: to1.to_string(),
                });
            };
            if let Some(f) = c.formula.as_deref() {
                let moved = translate_formula(f, from, to).map_err(|e| format!("{REFUSED}{e}"))?;
                return Ok(SheetOp::SetFormula {
                    sheet: sheet.to_owned(),
                    cell: to1.to_string(),
                    formula: formula_text(&strip_formula_prefixes(&moved)),
                });
            }
            match &c.value {
                BoValue::Number { value } => Ok(SheetOp::SetValue {
                    sheet: sheet.to_owned(),
                    cell: to1.to_string(),
                    value: CellInput::Number(*value),
                }),
                BoValue::Bool { value } => Ok(SheetOp::SetValue {
                    sheet: sheet.to_owned(),
                    cell: to1.to_string(),
                    value: CellInput::Bool(*value),
                }),
                BoValue::Text { value } => Ok(SheetOp::SetValue {
                    sheet: sheet.to_owned(),
                    cell: to1.to_string(),
                    value: CellInput::Text(value.clone()),
                }),
                BoValue::Empty => Ok(SheetOp::Clear {
                    sheet: sheet.to_owned(),
                    range: to1.to_string(),
                }),
                BoValue::Error { value } => Err(format!(
                    "{REFUSED}{from1} holds the error {}; fill it in Excel",
                    value.as_str()
                )),
            }
        };

        let mut ops = Vec::new();
        match direction {
            FillDirection::Down => {
                for r in (rect.first.row + 1)..=rect.last.row {
                    for c in rect.first.col..=rect.last.col {
                        ops.push(copy_cell(
                            CellRef::new(rect.first.row, c),
                            CellRef::new(r, c),
                        )?);
                    }
                }
            }
            FillDirection::Right => {
                for r in rect.first.row..=rect.last.row {
                    for c in (rect.first.col + 1)..=rect.last.col {
                        ops.push(copy_cell(
                            CellRef::new(r, rect.first.col),
                            CellRef::new(r, c),
                        )?);
                    }
                }
            }
        }
        Ok(ops)
    }

    pub fn structure(
        &mut self,
        handle: u64,
        change: &SheetStructure,
        source: &Path,
    ) -> Result<SheetOpened, String> {
        if change.count == 0 || change.count > MAX_STRUCTURE {
            return Err(format!(
                "{REFUSED}insert or delete between 1 and {MAX_STRUCTURE} rows or columns at a time"
            ));
        }
        if change.at == 0 {
            return Err(format!("{REFUSED}row or column index is 1-based"));
        }

        // A worker may die after the rename but before replying. Retrying from the
        // same pre-edit snapshot makes a second delivery safe.
        let before = std::fs::read(source).map_err(|e| e.to_string())?;
        if let Some(flat) = self.flat(handle) {
            let Flat::Csv { path, name, .. } = flat else {
                return Err(format!("{REFUSED}a legacy .xls is read only"));
            };
            if change.sheet != *name {
                return Err(format!("no sheet named {}", change.sheet));
            }
            let shift = match change.kind {
                StructureKind::InsertRows => Shift {
                    axis: Axis::Rows,
                    at: change.at,
                    count: change.count,
                    delete: false,
                },
                StructureKind::DeleteRows => Shift {
                    axis: Axis::Rows,
                    at: change.at,
                    count: change.count,
                    delete: true,
                },
                StructureKind::InsertColumns => Shift {
                    axis: Axis::Cols,
                    at: change.at,
                    count: change.count,
                    delete: false,
                },
                StructureKind::DeleteColumns => Shift {
                    axis: Axis::Cols,
                    at: change.at,
                    count: change.count,
                    delete: true,
                },
            };
            let csv = Csv::parse(&before, path.extension().is_some_and(|e| e == "tsv"))
                .map_err(|e| e.to_string())?;
            let bytes = csv.reshape(shift).map_err(refusal)?;
            return self.replace(handle, &bytes);
        }

        let saved = {
            let mut wb = Workbook::open(&before).map_err(bo_refusal)?;
            let (sid, kind) = resolve_sheet(&wb, &change.sheet)?;
            if kind != XlsxSheetKind::Worksheet {
                return Err(format!("{REFUSED}{} is not a worksheet", change.sheet));
            }
            if wb.is_sheet_protected(sid) {
                return Err(format!("{REFUSED}sheet {} is protected", change.sheet));
            }
            let at0 = change.at - 1;
            let op = match change.kind {
                StructureKind::InsertRows => Op::InsertRows {
                    sheet: sid,
                    at: at0,
                    count: change.count,
                },
                StructureKind::DeleteRows => Op::DeleteRows {
                    sheet: sid,
                    at: at0,
                    count: change.count,
                },
                StructureKind::InsertColumns => Op::InsertCols {
                    sheet: sid,
                    at: at0,
                    count: change.count,
                },
                StructureKind::DeleteColumns => Op::DeleteCols {
                    sheet: sid,
                    at: at0,
                    count: change.count,
                },
            };
            wb
                .apply_ops(vec![op], CalculationOptions::default())
                .map_err(bo_refusal)?;
            let (bytes, warnings) = wb.save_with_warnings().map_err(bo_refusal)?;
            if !warnings.is_empty() {
                return Err(format!("{REFUSED}unsafe structural edit: {warnings:?}"));
            }
            bytes
        };
        self.replace(handle, &saved)
    }

    pub fn restore(&mut self, handle: u64, source: &Path) -> Result<SheetOpened, String> {
        let bytes = std::fs::read(source).map_err(|e| e.to_string())?;
        match self.docs.get(&handle) {
            Some(Open::Xlsx(doc)) if source == doc.path => self.open_bytes(handle, source, None, &bytes),
            Some(Open::Flat(Flat::Csv { path, name, .. })) if source == path => {
                let name = name.clone();
                self.open_bytes(handle, source, Some(&name), &bytes)
            }
            _ => self.replace(handle, &bytes),
        }
    }

    // Validate and initialize before touching either the working copy or the live handle.
    fn replace(&mut self, handle: u64, bytes: &[u8]) -> Result<SheetOpened, String> {
        let (path, name) = match self.docs.get(&handle) {
            Some(Open::Xlsx(doc)) => (doc.path.clone(), None),
            Some(Open::Flat(Flat::Csv { path, name, .. })) => {
                (path.clone(), Some(name.clone()))
            }
            Some(Open::Flat(Flat::Xls(_))) => {
                return Err(format!("{REFUSED}a legacy .xls is read only"));
            }
            None => return Err("the document is not open".to_owned()),
        };
        let mut candidate = Self::default();
        let opened = candidate.open_bytes(handle, &path, name.as_deref(), bytes)?;
        crate::atomic::write(&path, bytes).map_err(|e| e.to_string())?;
        self.docs.extend(candidate.docs);
        Ok(opened)
    }

    pub fn sort(
        &mut self,
        handle: u64,
        sheet: &str,
        range: &str,
        by: &str,
        descending: bool,
        header: bool,
    ) -> Result<Vec<SheetOp>, String> {
        let rect = Rect::parse(range).ok_or_else(|| format!("not a range: {range}"))?;
        let col1 = parse_col(by).ok_or_else(|| format!("not a column: {by}"))?;
        if col1 < rect.first.col || col1 > rect.last.col {
            return Err(format!("{REFUSED}column {by} is outside {range}"));
        }
        let size = (rect.last.row - rect.first.row + 1) as u64
            * (rect.last.col - rect.first.col + 1) as u64;
        if size > MAX_CELLS {
            return Err(format!(
                "{REFUSED}{range} has {size} cells; sort at most {MAX_CELLS} at a time"
            ));
        }

        if let Some(flat) = self.flat(handle) {
            let Flat::Csv { csv, name, .. } = flat else {
                return Err(format!("{REFUSED}a legacy .xls is read only"));
            };
            if sheet != name {
                return Err(format!("no sheet named {sheet}"));
            }
            let first_row = rect.first.row + u32::from(header);
            if first_row >= rect.last.row {
                return Err(format!("{REFUSED}need at least two rows to sort"));
            }
            let rows: Vec<u32> = (first_row..=rect.last.row).collect();
            let keys: Vec<Value> = rows
                .iter()
                .map(|&r| csv.value(CellRef::new(r, col1)))
                .collect();
            let mut order: Vec<usize> = (0..rows.len()).collect();
            order.sort_by(|&i, &j| flat_sort_order(&keys[i], &keys[j], descending));
            let mut ops = Vec::new();
            for (dst_i, &src_i) in order.iter().enumerate() {
                if dst_i == src_i {
                    continue;
                }
                let src_r = rows[src_i];
                let dst_r = rows[dst_i];
                for c in rect.first.col..=rect.last.col {
                    let from = CellRef::new(src_r, c);
                    let to = CellRef::new(dst_r, c);
                    if csv.text_at(from) == csv.text_at(to) {
                        continue;
                    }
                    ops.push(flat_copy_op(sheet, csv, from, to));
                }
            }
            if ops.is_empty() {
                return Err(format!("{REFUSED}the rows are already in that order"));
            }
            return Ok(ops);
        }

        let doc = self.doc(handle)?;
        let (sid, kind) = resolve_sheet(&doc.wb, sheet)?;
        if kind != XlsxSheetKind::Worksheet {
            return Err(format!("{REFUSED}{sheet} is not a worksheet"));
        }
        let writes = doc
            .wb
            .plan_sort_range(
                sid,
                SortOptions {
                    range: to_bo_range(rect),
                    by_col: col1 - 1,
                    descending,
                    has_header: header,
                },
            )
            .map_err(bo_refusal)?;
        Ok(writes
            .into_iter()
            .map(|w| planned_to_sheet_op(sheet, w))
            .collect())
    }

    pub fn autofill(
        &mut self,
        handle: u64,
        sheet: &str,
        source: &str,
        target: &str,
        switch: bool,
    ) -> Result<Vec<SheetOp>, String> {
        let src_rect = Rect::parse(source).ok_or_else(|| format!("not a range: {source}"))?;
        let dst_rect = Rect::parse(target).ok_or_else(|| format!("not a range: {target}"))?;

        let src_size = (src_rect.last.row - src_rect.first.row + 1) as u64
            * (src_rect.last.col - src_rect.first.col + 1) as u64;
        let dst_size = (dst_rect.last.row - dst_rect.first.row + 1) as u64
            * (dst_rect.last.col - dst_rect.first.col + 1) as u64;
        if dst_size <= src_size || (dst_size - src_size) > MAX_CELLS {
            return Err(format!(
                "{REFUSED}autofill target must extend source by 1 to {MAX_CELLS} cells"
            ));
        }

        if let Some(flat) = self.flat(handle) {
            let Flat::Csv { csv, name, .. } = flat else {
                return Err(format!("{REFUSED}a legacy .xls is read only"));
            };
            if sheet != name {
                return Err(format!("no sheet named {sheet}"));
            }
            let same_cols =
                src_rect.first.col == dst_rect.first.col && src_rect.last.col == dst_rect.last.col;
            let same_rows =
                src_rect.first.row == dst_rect.first.row && src_rect.last.row == dst_rect.last.row;
            let lines: Vec<(Vec<CellRef>, Vec<CellRef>)> = if same_cols
                && dst_rect.first.row == src_rect.first.row
                && dst_rect.last.row > src_rect.last.row
            {
                (src_rect.first.col..=src_rect.last.col)
                    .map(|c| {
                        (
                            (src_rect.first.row..=src_rect.last.row)
                                .map(|r| CellRef::new(r, c))
                                .collect(),
                            ((src_rect.last.row + 1)..=dst_rect.last.row)
                                .map(|r| CellRef::new(r, c))
                                .collect(),
                        )
                    })
                    .collect()
            } else if same_cols
                && dst_rect.last.row == src_rect.last.row
                && dst_rect.first.row < src_rect.first.row
            {
                (src_rect.first.col..=src_rect.last.col)
                    .map(|c| {
                        (
                            (src_rect.first.row..=src_rect.last.row)
                                .rev()
                                .map(|r| CellRef::new(r, c))
                                .collect(),
                            (dst_rect.first.row..src_rect.first.row)
                                .rev()
                                .map(|r| CellRef::new(r, c))
                                .collect(),
                        )
                    })
                    .collect()
            } else if same_rows
                && dst_rect.first.col == src_rect.first.col
                && dst_rect.last.col > src_rect.last.col
            {
                (src_rect.first.row..=src_rect.last.row)
                    .map(|r| {
                        (
                            (src_rect.first.col..=src_rect.last.col)
                                .map(|c| CellRef::new(r, c))
                                .collect(),
                            ((src_rect.last.col + 1)..=dst_rect.last.col)
                                .map(|c| CellRef::new(r, c))
                                .collect(),
                        )
                    })
                    .collect()
            } else if same_rows
                && dst_rect.last.col == src_rect.last.col
                && dst_rect.first.col < src_rect.first.col
            {
                (src_rect.first.row..=src_rect.last.row)
                    .map(|r| {
                        (
                            (src_rect.first.col..=src_rect.last.col)
                                .rev()
                                .map(|c| CellRef::new(r, c))
                                .collect(),
                            (dst_rect.first.col..src_rect.first.col)
                                .rev()
                                .map(|c| CellRef::new(r, c))
                                .collect(),
                        )
                    })
                    .collect()
            } else {
                return Err(format!(
                    "{REFUSED}autofill target must extend source along one side"
                ));
            };

            let mut ops = Vec::new();
            for (src_cells, dst_cells) in lines {
                let sources: Vec<Source> = src_cells
                    .iter()
                    .map(|&at| match csv.value(at) {
                        Value::Empty => Source::Empty,
                        Value::Number(v) => Source::Number {
                            value: v,
                            shown: Shown::Plain,
                        },
                        Value::Text(t) => Source::Text(t),
                        Value::Bool(_) | Value::Error(_) => Source::Other,
                    })
                    .collect();
                let filled = extend(&sources, dst_cells.len(), switch, false);
                for (to, f) in dst_cells.into_iter().zip(filled) {
                    match f {
                        Filled::Number(v) => ops.push(SheetOp::SetValue {
                            sheet: sheet.to_owned(),
                            cell: to.to_string(),
                            value: CellInput::Number(v),
                        }),
                        Filled::Text(t) => ops.push(SheetOp::SetValue {
                            sheet: sheet.to_owned(),
                            cell: to.to_string(),
                            value: CellInput::Text(t),
                        }),
                        Filled::Copy(i) => ops.push(flat_copy_op(sheet, csv, src_cells[i], to)),
                    }
                }
            }
            return Ok(ops);
        }

        let doc = self.doc(handle)?;
        let (sid, kind) = resolve_sheet(&doc.wb, sheet)?;
        if kind != XlsxSheetKind::Worksheet {
            return Err(format!("{REFUSED}{sheet} is not a worksheet"));
        }
        let writes = doc
            .wb
            .plan_autofill(
                sid,
                &AutofillOptions {
                    source: to_bo_range(src_rect),
                    target: to_bo_range(dst_rect),
                    switch_mode: switch,
                    custom_lists: Vec::new(),
                },
            )
            .map_err(bo_refusal)?;
        Ok(writes
            .into_iter()
            .map(|w| planned_to_sheet_op(sheet, w))
            .collect())
    }

    pub fn summary(&mut self, handle: u64) -> Result<String, String> {
        if let Some(flat) = self.flat(handle) {
            return Ok(match flat {
                Flat::Csv { csv, name, .. } => format!(
                    "A CSV ({}, separated by {}): sheet \"{name}\", {} rows × {} columns. Every field is text as written (leading zeros and long numbers kept); no formulas. Edits are written back in the same encoding.\n",
                    csv.encoding_name(),
                    match csv.delimiter {
                        '\t' => "tabs".to_string(),
                        d => format!("'{d}'"),
                    },
                    csv.rows(),
                    csv.cols()
                ),
                Flat::Xls(book) => {
                    let sheets: Vec<String> = book
                        .sheets
                        .iter()
                        .map(|s| {
                            format!(
                                "{} ({} cells, {} formulas)",
                                s.name,
                                s.cells.len(),
                                s.cells.values().filter(|c| c.formula.is_some()).count()
                            )
                        })
                        .collect();
                    format!(
                        "A legacy .xls, read only here (to edit it, the user saves it as .xlsx): {}.\n",
                        sheets.join("; ")
                    )
                }
            });
        }
        let doc = self.doc(handle)?;
        Ok(build_summary(&mut doc.wb, &doc.audit, None))
    }
}

mod branches;
