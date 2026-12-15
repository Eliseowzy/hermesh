//! Deterministic Excel fill-handle series inference and range autofill.

use xlsx_model::{Cell, CellRange, CellRef, CellValue, DateSystem, SheetId};
use xlsx_ops::{CellState, Op};

use crate::error::Error;
use crate::simulate::effective_num_fmt_code;
use crate::sort::PlannedCellWrite;
use crate::types::{CalculationOptions, MutationResult};
use crate::workbook::Workbook;

type Result<T> = std::result::Result<T, Error>;

/// How a number format code classifies a numeric cell for autofill stepping.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum NumberFormatClass {
    Plain,
    Date,
    Time,
}

/// Classifies an Excel number format code as date, time, or plain numeric.
pub fn classify_number_format(code: &str) -> NumberFormatClass {
    let section = code.split(';').next().unwrap_or(code);
    let mut in_quotes = false;
    let mut escaped = false;
    let mut in_bracket = false;
    let mut bracket = String::new();
    let mut has_date = false;
    let mut has_time = false;
    let mut has_m = false;
    for ch in section.chars() {
        if escaped {
            escaped = false;
            continue;
        }
        if ch == '\\' && !in_quotes {
            escaped = true;
            continue;
        }
        if ch == '"' {
            in_quotes = !in_quotes;
            continue;
        }
        if in_quotes {
            continue;
        }
        if ch == '[' {
            in_bracket = true;
            bracket.clear();
            continue;
        }
        if ch == ']' {
            in_bracket = false;
            let b = bracket.to_ascii_lowercase();
            if b.starts_with('h') || b.starts_with('m') || b.starts_with('s') {
                has_time = true;
            }
            continue;
        }
        if in_bracket {
            bracket.push(ch);
            continue;
        }
        match ch.to_ascii_lowercase() {
            'y' | 'd' => has_date = true,
            'h' | 's' => has_time = true,
            'm' => has_m = true,
            _ => {}
        }
    }
    if has_date || (has_m && !has_time) {
        NumberFormatClass::Date
    } else if has_time {
        NumberFormatClass::Time
    } else {
        NumberFormatClass::Plain
    }
}

/// One source cell read along a fill line.
#[derive(Clone, Debug, PartialEq)]
pub enum AutofillSource {
    Empty,
    Number {
        value: f64,
        class: NumberFormatClass,
    },
    Text(String),
    Other,
}

/// One generated entry along a fill line.
#[derive(Clone, Debug, PartialEq)]
pub enum AutofillFilled {
    Copy(usize),
    Number(f64),
    Text(String),
}

/// Options for [`Workbook::plan_autofill`] and [`Workbook::autofill_range`].
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct AutofillOptions {
    pub source: CellRange,
    pub target: CellRange,
    pub switch_mode: bool,
    pub custom_lists: Vec<Vec<String>>,
}

/// Extends a single line of `source` cells by `count` entries using deterministic Excel rules.
pub fn extend_series(
    source: &[AutofillSource],
    count: usize,
    switch_mode: bool,
    date1904: bool,
    custom_lists: &[Vec<String>],
) -> Vec<AutofillFilled> {
    let copy = || {
        (0..count)
            .map(|k| AutofillFilled::Copy(k % source.len()))
            .collect()
    };
    if source.is_empty() || count == 0 {
        return Vec::new();
    }
    let single = source.len() == 1;
    let counts = if single { switch_mode } else { !switch_mode };

    if let Some(numbers) = all_numbers(source) {
        let class = numbers[0].1;
        if numbers.iter().any(|n| n.1 != class) {
            return copy();
        }
        let values: Vec<f64> = numbers.iter().map(|n| n.0).collect();
        let counts = if single && class != NumberFormatClass::Plain {
            !switch_mode
        } else {
            counts
        };
        if !counts {
            return copy();
        }
        if single {
            let step = if class == NumberFormatClass::Time {
                1.0 / 24.0
            } else {
                1.0
            };
            return (1..=count)
                .map(|k| AutofillFilled::Number(tidy(values[0] + step * k as f64)))
                .collect();
        }
        if class == NumberFormatClass::Date
            && let Some(months) = by_months(&values, count, date1904)
        {
            return months.into_iter().map(AutofillFilled::Number).collect();
        }
        return trend(&values, count)
            .into_iter()
            .map(|v| AutofillFilled::Number(tidy(v)))
            .collect();
    }
    if switch_mode {
        return copy();
    }
    if let Some(series) = numbered(source) {
        let values: Vec<f64> = series.iter().map(|n| n.number as f64).collect();
        let next = if single {
            (1..=count).map(|k| values[0] + k as f64).collect()
        } else {
            trend(&values, count)
        };
        let first = &series[0];
        return next
            .into_iter()
            .map(|v| AutofillFilled::Text(first.with((v.round() as i64).unsigned_abs())))
            .collect();
    }
    if let Some((list, at, case)) = listed(source, custom_lists) {
        let len = list.len() as i64;
        let step = if single {
            1
        } else {
            let step = (at[1] - at[0]).rem_euclid(len);
            if at.windows(2).any(|w| (w[1] - w[0]).rem_euclid(len) != step) {
                return copy();
            }
            step
        };
        let last = *at.last().unwrap_or(&0);
        return (1..=count as i64)
            .map(|k| {
                AutofillFilled::Text(case.apply(&list[(last + step * k).rem_euclid(len) as usize]))
            })
            .collect();
    }
    copy()
}

fn all_numbers(source: &[AutofillSource]) -> Option<Vec<(f64, NumberFormatClass)>> {
    source
        .iter()
        .map(|s| match s {
            AutofillSource::Number { value, class } => Some((*value, *class)),
            _ => None,
        })
        .collect()
}

fn trend(values: &[f64], count: usize) -> Vec<f64> {
    let n = values.len() as f64;
    let mean_x = (n - 1.0) / 2.0;
    let mean_y = values.iter().sum::<f64>() / n;
    let (mut sxy, mut sxx) = (0.0, 0.0);
    for (i, y) in values.iter().enumerate() {
        let dx = i as f64 - mean_x;
        sxy += dx * (y - mean_y);
        sxx += dx * dx;
    }
    let slope = if sxx == 0.0 { 0.0 } else { sxy / sxx };
    (0..count)
        .map(|k| mean_y + slope * ((values.len() + k) as f64 - mean_x))
        .collect()
}

fn tidy(v: f64) -> f64 {
    if v == 0.0 || !v.is_finite() {
        return v;
    }
    format!("{v:.14e}").parse().unwrap_or(v)
}

fn by_months(values: &[f64], count: usize, date1904: bool) -> Option<Vec<f64>> {
    let dates: Vec<(i64, i64, i64, f64)> = values
        .iter()
        .map(|v| {
            let (y, m, d) = to_civil(v.floor() as i64, date1904)?;
            Some((y, m, d, v - v.floor()))
        })
        .collect::<Option<_>>()?;
    let day = dates[0].2;
    let month_of = |d: &(i64, i64, i64, f64)| d.0 * 12 + d.1 - 1;
    let step = month_of(&dates[1]) - month_of(&dates[0]);
    let same_day = dates
        .iter()
        .all(|d| d.2 == day || d.2 == days_in_month(d.0, d.1).min(day));
    if step == 0
        || !same_day
        || dates
            .windows(2)
            .any(|w| month_of(&w[1]) - month_of(&w[0]) != step)
    {
        return None;
    }
    let (last, time) = (month_of(dates.last()?), dates[0].3);
    (1..=count as i64)
        .map(|k| {
            let m = last + step * k;
            let (y, m) = (m.div_euclid(12), m.rem_euclid(12) + 1);
            Some(from_civil(y, m, day.min(days_in_month(y, m)), date1904)? as f64 + time)
        })
        .collect()
}

fn days_in_month(y: i64, m: i64) -> i64 {
    match m {
        2 if (y % 4 == 0 && y % 100 != 0) || y % 400 == 0 => 29,
        2 => 28,
        4 | 6 | 9 | 11 => 30,
        _ => 31,
    }
}

fn days_from_civil(y: i64, m: i64, d: i64) -> i64 {
    let y = if m <= 2 { y - 1 } else { y };
    let era = y.div_euclid(400);
    let yoe = y - era * 400;
    let doy = (153 * (if m > 2 { m - 3 } else { m + 9 }) + 2) / 5 + d - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    era * 146097 + doe - 719468
}

fn civil_from_days(z: i64) -> (i64, i64, i64) {
    let z = z + 719468;
    let era = z.div_euclid(146097);
    let doe = z - era * 146097;
    let yoe = (doe - doe / 1460 + doe / 36524 - doe / 146096) / 365;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let d = doy - (153 * mp + 2) / 5 + 1;
    let m = if mp < 10 { mp + 3 } else { mp - 9 };
    (yoe + era * 400 + i64::from(m <= 2), m, d)
}

const EPOCH_1900: i64 = 25569;
const EPOCH_1904: i64 = 24107;

fn to_civil(serial: i64, date1904: bool) -> Option<(i64, i64, i64)> {
    if date1904 {
        (serial >= 0).then(|| civil_from_days(serial - EPOCH_1904))
    } else {
        (serial >= 61).then(|| civil_from_days(serial - EPOCH_1900))
    }
}

fn from_civil(y: i64, m: i64, d: i64, date1904: bool) -> Option<i64> {
    let serial = days_from_civil(y, m, d) + if date1904 { EPOCH_1904 } else { EPOCH_1900 };
    (serial >= if date1904 { 0 } else { 61 }).then_some(serial)
}

#[derive(Clone, Debug, PartialEq)]
struct Numbered<'a> {
    before: &'a str,
    number: u64,
    width: usize,
    after: &'a str,
}

impl Numbered<'_> {
    fn parse(text: &str) -> Option<Numbered<'_>> {
        let end = text
            .char_indices()
            .rev()
            .find(|(_, c)| c.is_ascii_digit())
            .map(|(i, _)| i + 1)?;
        let start = text[..end]
            .char_indices()
            .rev()
            .take_while(|(_, c)| c.is_ascii_digit())
            .last()
            .map(|(i, _)| i)?;
        let digits = &text[start..end];
        if digits.len() > 15 {
            return None;
        }
        Some(Numbered {
            before: &text[..start],
            number: digits.parse().ok()?,
            width: if digits.starts_with('0') {
                digits.len()
            } else {
                1
            },
            after: &text[end..],
        })
    }

    fn with(&self, number: u64) -> String {
        format!(
            "{}{number:0width$}{}",
            self.before,
            self.after,
            width = self.width
        )
    }
}

fn numbered(source: &[AutofillSource]) -> Option<Vec<Numbered<'_>>> {
    let series: Vec<Numbered> = source
        .iter()
        .map(|s| match s {
            AutofillSource::Text(t) => Numbered::parse(t),
            _ => None,
        })
        .collect::<Option<_>>()?;
    let first = &series[0];
    series
        .iter()
        .all(|n| n.before == first.before && n.after == first.after)
        .then_some(series)
}

const BUILTIN_LISTS: &[&[&str]] = &[
    &["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"],
    &[
        "Sunday",
        "Monday",
        "Tuesday",
        "Wednesday",
        "Thursday",
        "Friday",
        "Saturday",
    ],
    &[
        "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec",
    ],
    &[
        "January",
        "February",
        "March",
        "April",
        "May",
        "June",
        "July",
        "August",
        "September",
        "October",
        "November",
        "December",
    ],
    &[
        "星期日",
        "星期一",
        "星期二",
        "星期三",
        "星期四",
        "星期五",
        "星期六",
    ],
    &["周日", "周一", "周二", "周三", "周四", "周五", "周六"],
    &[
        "一月",
        "二月",
        "三月",
        "四月",
        "五月",
        "六月",
        "七月",
        "八月",
        "九月",
        "十月",
        "十一月",
        "十二月",
    ],
    &["第一季度", "第二季度", "第三季度", "第四季度"],
    &["第一季", "第二季", "第三季", "第四季"],
    &["甲", "乙", "丙", "丁", "戊", "己", "庚", "辛", "壬", "癸"],
    &[
        "子", "丑", "寅", "卯", "辰", "巳", "午", "未", "申", "酉", "戌", "亥",
    ],
];

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Case {
    AsListed,
    Upper,
    Lower,
}

impl Case {
    fn of(text: &str) -> Self {
        if text.chars().any(|c| c.is_ascii_alphabetic())
            && !text.chars().any(|c| c.is_ascii_lowercase())
            && text.chars().count() > 1
        {
            Case::Upper
        } else if !text.chars().any(|c| c.is_ascii_uppercase())
            && text.chars().any(|c| c.is_ascii_lowercase())
        {
            Case::Lower
        } else {
            Case::AsListed
        }
    }

    fn apply(self, item: &str) -> String {
        match self {
            Case::AsListed => item.to_string(),
            Case::Upper => item.to_uppercase(),
            Case::Lower => item.to_lowercase(),
        }
    }
}

fn listed(
    source: &[AutofillSource],
    custom_lists: &[Vec<String>],
) -> Option<(Vec<String>, Vec<i64>, Case)> {
    let texts: Vec<&str> = source
        .iter()
        .map(|s| match s {
            AutofillSource::Text(t) => Some(t.trim()),
            _ => None,
        })
        .collect::<Option<_>>()?;
    for list in custom_lists {
        if list.is_empty() {
            continue;
        }
        if let Some(at) = texts
            .iter()
            .map(|t| {
                list.iter()
                    .position(|item| item.eq_ignore_ascii_case(t))
                    .map(|i| i as i64)
            })
            .collect::<Option<Vec<_>>>()
        {
            return Some((list.clone(), at, Case::of(texts[0])));
        }
    }
    BUILTIN_LISTS.iter().find_map(|list| {
        let at: Vec<i64> = texts
            .iter()
            .map(|t| {
                list.iter()
                    .position(|item| item.eq_ignore_ascii_case(t))
                    .map(|i| i as i64)
            })
            .collect::<Option<_>>()?;
        Some((
            list.iter().map(|s| (*s).to_owned()).collect(),
            at,
            Case::of(texts[0]),
        ))
    })
}

enum Drag {
    Down,
    Up,
    Right,
    Left,
}

fn drag_direction(source: CellRange, target: CellRange) -> Result<Drag> {
    let same_cols = source.start.col == target.start.col && source.end.col == target.end.col;
    let same_rows = source.start.row == target.start.row && source.end.row == target.end.row;
    if same_cols && target.start.row == source.start.row && target.end.row > source.end.row {
        Ok(Drag::Down)
    } else if same_cols && target.end.row == source.end.row && target.start.row < source.start.row {
        Ok(Drag::Up)
    } else if same_rows && target.start.col == source.start.col && target.end.col > source.end.col {
        Ok(Drag::Right)
    } else if same_rows && target.end.col == source.end.col && target.start.col < source.start.col {
        Ok(Drag::Left)
    } else {
        Err(Error::InvalidOperation(
            "autofill target must extend source along one side".to_owned(),
        ))
    }
}

impl Workbook {
    /// Plans cell writes for an autofill drag without mutating `self`.
    pub fn plan_autofill(
        &self,
        sheet: SheetId,
        options: &AutofillOptions,
    ) -> Result<Vec<PlannedCellWrite>> {
        let s = self
            .model
            .sheet(sheet)
            .ok_or(Error::SheetOutOfRange(sheet))?;
        let drag = drag_direction(options.source, options.target)?;
        let date1904 = self.model.date_system == DateSystem::V1904;

        let lines: Vec<(Vec<CellRef>, Vec<CellRef>)> = match drag {
            Drag::Down => (options.source.start.col..=options.source.end.col)
                .map(|col| {
                    let src = (options.source.start.row..=options.source.end.row)
                        .map(|row| CellRef::new(row, col))
                        .collect();
                    let dst = ((options.source.end.row + 1)..=options.target.end.row)
                        .map(|row| CellRef::new(row, col))
                        .collect();
                    (src, dst)
                })
                .collect(),
            Drag::Up => (options.source.start.col..=options.source.end.col)
                .map(|col| {
                    let src = (options.source.start.row..=options.source.end.row)
                        .rev()
                        .map(|row| CellRef::new(row, col))
                        .collect();
                    let dst = (options.target.start.row..options.source.start.row)
                        .rev()
                        .map(|row| CellRef::new(row, col))
                        .collect();
                    (src, dst)
                })
                .collect(),
            Drag::Right => (options.source.start.row..=options.source.end.row)
                .map(|row| {
                    let src = (options.source.start.col..=options.source.end.col)
                        .map(|col| CellRef::new(row, col))
                        .collect();
                    let dst = ((options.source.end.col + 1)..=options.target.end.col)
                        .map(|col| CellRef::new(row, col))
                        .collect();
                    (src, dst)
                })
                .collect(),
            Drag::Left => (options.source.start.row..=options.source.end.row)
                .map(|row| {
                    let src = (options.source.start.col..=options.source.end.col)
                        .rev()
                        .map(|col| CellRef::new(row, col))
                        .collect();
                    let dst = (options.target.start.col..options.source.start.col)
                        .rev()
                        .map(|col| CellRef::new(row, col))
                        .collect();
                    (src, dst)
                })
                .collect(),
        };

        let mut writes = Vec::new();
        for (src_cells, dst_cells) in lines {
            let sources: Vec<AutofillSource> = src_cells
                .iter()
                .map(|&at| match s.cell(at) {
                    None => AutofillSource::Empty,
                    Some(c) if c.formula.is_some() => AutofillSource::Other,
                    Some(c) => match &c.value {
                        CellValue::Empty => AutofillSource::Empty,
                        CellValue::Number { value } => AutofillSource::Number {
                            value: *value,
                            class: classify_number_format(effective_num_fmt_code(
                                &self.model,
                                s,
                                at,
                            )),
                        },
                        CellValue::Text { value } => AutofillSource::Text(value.clone()),
                        CellValue::Bool { .. } | CellValue::Error { .. } => AutofillSource::Other,
                    },
                })
                .collect();

            let filled = extend_series(
                &sources,
                dst_cells.len(),
                options.switch_mode,
                date1904,
                &options.custom_lists,
            );
            for (at, item) in dst_cells.into_iter().zip(filled) {
                match item {
                    AutofillFilled::Number(v) => writes.push(PlannedCellWrite {
                        cell: at,
                        value: CellValue::Number { value: v },
                        formula: None,
                        style: None,
                    }),
                    AutofillFilled::Text(t) => writes.push(PlannedCellWrite {
                        cell: at,
                        value: CellValue::Text { value: t },
                        formula: None,
                        style: None,
                    }),
                    AutofillFilled::Copy(i) => {
                        let from = src_cells[i];
                        let src_cell = s.cell(from);
                        let src_formula = src_cell.and_then(|c| c.formula.as_deref());
                        let src_value = src_cell
                            .map(|c| c.value.clone())
                            .unwrap_or(CellValue::Empty);
                        let translated = match src_formula {
                            Some(f) => Some(
                                xlsx_parse::translate_formula(f, from, at)
                                    .map_err(|e| Error::InvalidOperation(e.to_string()))?,
                            ),
                            None => None,
                        };
                        if translated.is_none() && matches!(src_value, CellValue::Error { .. }) {
                            return Err(Error::InvalidOperation(format!(
                                "{} holds an error value; fill it in Excel",
                                from.to_a1()
                            )));
                        }
                        writes.push(PlannedCellWrite {
                            cell: at,
                            value: if translated.is_some() {
                                CellValue::Empty
                            } else {
                                src_value
                            },
                            formula: translated,
                            style: None,
                        });
                    }
                }
            }
        }
        Ok(writes)
    }

    /// Applies an autofill drag as one undoable transaction and recalculates.
    pub fn autofill_range(
        &mut self,
        sheet: SheetId,
        options: &AutofillOptions,
        calc: CalculationOptions,
    ) -> Result<MutationResult> {
        let writes = self.plan_autofill(sheet, options)?;
        let ops: Vec<Op> = writes
            .into_iter()
            .map(|w| {
                let style = self
                    .model
                    .sheet(sheet)
                    .and_then(|s| s.cell(w.cell))
                    .and_then(|c| c.style);
                Op::SetCell {
                    sheet,
                    at: w.cell,
                    cell: CellState::from(Cell {
                        value: w.value,
                        formula: w.formula,
                        style,
                    }),
                }
            })
            .collect();
        self.apply_ops(ops, calc)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn series_trend_text_and_lists() {
        let src = [
            AutofillSource::Number {
                value: 1.0,
                class: NumberFormatClass::Plain,
            },
            AutofillSource::Number {
                value: 2.0,
                class: NumberFormatClass::Plain,
            },
        ];
        assert_eq!(
            extend_series(&src, 2, false, false, &[]),
            vec![AutofillFilled::Number(3.0), AutofillFilled::Number(4.0)]
        );
        assert_eq!(
            extend_series(&[AutofillSource::Text("Q1".into())], 2, false, false, &[]),
            vec![
                AutofillFilled::Text("Q2".into()),
                AutofillFilled::Text("Q3".into())
            ]
        );
        assert_eq!(
            extend_series(&[AutofillSource::Text("周五".into())], 2, false, false, &[]),
            vec![
                AutofillFilled::Text("周六".into()),
                AutofillFilled::Text("周日".into())
            ]
        );
    }
}
