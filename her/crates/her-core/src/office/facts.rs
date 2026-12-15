//! Grounded conditions supplied by the caller, evaluated against reopened text.
//! A source label is provenance, not evidence that a claim is true.
use schemars::JsonSchema;
use serde::Deserialize;
use serde_json::{Value, json};

#[derive(Debug, Deserialize, JsonSchema)]
#[serde(rename_all = "snake_case")]
enum Operation {
    Sum,
    Difference,
    Product,
    Ratio,
    Percent,
    GrowthPercent,
    ElapsedMinutes,
}

#[derive(Debug, Deserialize, JsonSchema)]
#[serde(deny_unknown_fields)]
struct Calculation {
    /// Actual source locator (file + row, section or message).
    source: String,
    op: Operation,
    /// Difference = first minus rest. Growth = [old,new]. Elapsed = [start,end,pause] in minutes, crossing midnight allowed.
    inputs: Vec<f64>,
    #[serde(default)]
    decimals: usize,
    /// Required text patterns with {} for the result. Tab separates cells in a row.
    patterns: Vec<String>,
}
impl Calculation {
    fn result(&self) -> Result<String, String> {
        use Operation::*;
        let x = &self.inputs;
        if self.source.trim().is_empty()
            || x.is_empty()
            || self.decimals > 8
            || self.patterns.is_empty()
            || self.patterns.iter().any(|p| !p.contains("{}"))
        {
            return Err(
                "A calculation needs a source, inputs, precision 0–8 and {} patterns".into(),
            );
        }
        let v = match (&self.op, x.as_slice()) {
            (Sum, _) => x.iter().sum(),
            (Difference, [a, b, rest @ ..]) => a - b - rest.iter().sum::<f64>(),
            (Product, _) => x.iter().product(),
            (Ratio, [a, b]) => a / b,
            (Percent, [a, b]) => 100. * a / b,
            (GrowthPercent, [a, b]) => 100. * (b - a) / a,
            (ElapsedMinutes, [a, b, p])
                if (0.0..1440.).contains(a) && (0.0..1440.).contains(b) && *p >= 0. =>
            {
                let minutes = (b - a).rem_euclid(1440.) - p;
                if minutes < 0. {
                    return Err("Pause exceeds interval".into());
                }
                minutes
            }
            _ => return Err(format!("Invalid inputs for {:?}", self.op)),
        };
        if !v.is_finite() {
            return Err("Undefined calculation".into());
        }
        Ok(format!("{v:.prec$}", prec = self.decimals))
    }
}

#[derive(Debug, Deserialize, JsonSchema, Default)]
#[serde(default, deny_unknown_fields)]
pub(super) struct Facts {
    /// Literal, case-sensitive phrases including units and uncertainty qualifiers.
    required: Vec<String>,
    /// Explicit exclusions, obsolete values or unsupported assertions.
    forbidden: Vec<String>,
    calculations: Vec<Calculation>,
}

impl Facts {
    pub(super) fn check(&self, text: &str, issues: &mut Vec<String>) -> Result<Vec<Value>, String> {
        for phrase in &self.required {
            if phrase.trim().is_empty() || !text.contains(phrase) {
                issues.push(format!("Missing: {phrase}"));
            }
        }
        for phrase in &self.forbidden {
            if text.contains(phrase) {
                issues.push(format!("Excluded text: {phrase}"));
            }
        }
        let mut computed = Vec::new();
        for c in &self.calculations {
            let result = c.result()?;
            for p in &c.patterns {
                let wanted = p.replace("{}", &result);
                if !text.match_indices(&wanted).any(|(i, _)| {
                    let numeric = |c: char| c.is_ascii_digit() || matches!(c, '.' | '-');
                    !(p.starts_with("{}") && text[..i].ends_with(numeric)
                        || p.ends_with("{}") && text[i + wanted.len()..].starts_with(numeric))
                }) {
                    issues.push(format!("{}: expected {wanted}", c.source));
                }
            }
            computed.push(json!({"source":c.source,"result":result}));
        }
        Ok(computed)
    }
}
