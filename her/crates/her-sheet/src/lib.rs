//! Thin spreadsheet adapter for Hermesh: BetterOffice XLSX helpers, heuristics, CSV/TSV, and read-only XLS.

pub mod cellref;
pub mod charts;
pub mod coords;
pub mod csv;
pub mod heuristics;
pub mod xls;

pub use betteroffice_xlsx;
use betteroffice_xlsx::{CellValue as BoCellValue, DateSystem, format_value};

#[derive(Clone, Debug, PartialEq)]
pub enum Value {
    Number(f64),
    Text(String),
    Bool(bool),
    Error(String),
    Empty,
}

impl Value {
    pub fn close_to(&self, other: &Self, tol: f64) -> bool {
        match (self, other) {
            (Value::Number(a), Value::Number(b)) => {
                (a - b).abs() <= tol * a.abs().max(b.abs()).max(1.0)
            }
            (Value::Empty, Value::Text(s)) | (Value::Text(s), Value::Empty) => s.is_empty(),
            _ => self == other,
        }
    }
}

#[derive(Clone, Debug, PartialEq)]
pub enum NewValue {
    Number { value: f64 },
    Text { value: String },
    Bool { value: bool },
    Empty,
    Formula { text: String, cached: Option<Value> },
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Axis {
    Rows,
    Cols,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Shift {
    pub axis: Axis,
    pub at: u32,
    pub count: u32,
    pub delete: bool,
}

#[derive(Debug, thiserror::Error)]
pub enum Error {
    #[error("{0}")]
    Unsupported(String),
    #[error("formula: {0}")]
    Formula(String),
    #[error("{0}")]
    NotFound(String),
    #[error("the file is damaged: {0}")]
    Corrupt(String),
    #[error("{0}")]
    Io(#[from] std::io::Error),
    #[error("the write failed its check: {0}")]
    SelfCheck(String),
    #[error("internal: {0}")]
    Internal(String),
}

pub fn general(v: f64) -> String {
    format_value(&BoCellValue::Number { value: v }, "General", DateSystem::V1900).text
}

pub fn format_csv_number(v: f64) -> Option<String> {
    v.is_finite().then(|| general(v))
}

pub fn format_number(v: f64, code: &str, date1904: bool) -> (String, Option<String>) {
    let ds = if date1904 {
        DateSystem::V1904
    } else {
        DateSystem::V1900
    };
    let f = format_value(&BoCellValue::Number { value: v }, code, ds);
    (f.text, f.color)
}
