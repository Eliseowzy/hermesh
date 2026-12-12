//! Excel fill-handle series inference, backed by `betteroffice_xlsx`.

use her_sheet::betteroffice_xlsx::{
    AutofillFilled, AutofillSource, NumberFormatClass, extend_series,
};

#[derive(Clone, Debug, PartialEq)]
pub enum Source {
    Empty,
    Number { value: f64, shown: Shown },
    Text(String),
    Other,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Shown {
    Plain,
    Date,
    Time,
}

#[derive(Clone, Debug, PartialEq)]
pub enum Filled {
    Copy(usize),
    Number(f64),
    Text(String),
}

pub fn extend(source: &[Source], count: usize, switch: bool, date1904: bool) -> Vec<Filled> {
    let mapped: Vec<AutofillSource> = source
        .iter()
        .map(|s| match s {
            Source::Empty => AutofillSource::Empty,
            Source::Number { value, shown } => AutofillSource::Number {
                value: *value,
                class: match shown {
                    Shown::Plain => NumberFormatClass::Plain,
                    Shown::Date => NumberFormatClass::Date,
                    Shown::Time => NumberFormatClass::Time,
                },
            },
            Source::Text(t) => AutofillSource::Text(t.clone()),
            Source::Other => AutofillSource::Other,
        })
        .collect();

    extend_series(&mapped, count, switch, date1904, &[])
        .into_iter()
        .map(|f| match f {
            AutofillFilled::Copy(i) => Filled::Copy(i),
            AutofillFilled::Number(v) => Filled::Number(v),
            AutofillFilled::Text(t) => Filled::Text(t),
        })
        .collect()
}
