//! The recalculation is on a private copy. A cached value alone is never proof.
use super::{err, require};
use async_trait::async_trait;
use betteroffice_xlsx::{CacheAuditOptions, CellAddress, CellValue, Workbook};
use her_sheet::{
    cellref::CellRef,
    coords::{from_bo_cell, to_bo_cell},
};
use her_tools::{
    Environment, ToolCategory, ToolCtx, ToolDescription, ToolError, ToolOutput, TypedTool,
};
use schemars::JsonSchema;
use serde::Deserialize;
use serde_json::{Value, json};

#[derive(Debug, Deserialize, JsonSchema)]
#[serde(deny_unknown_fields)]
struct Evidence {
    /// Sheet!A1, including the sheet name.
    cell: String,
    /// Source file/row, message or workbook dependency.
    source: String,
    /// Exact expected text, number or boolean from that source.
    value: Value,
    /// Expected formula, if any, with or without leading =.
    formula: Option<String>,
}
#[derive(Debug, Deserialize, JsonSchema, Default)]
#[serde(default, deny_unknown_fields)]
pub(crate) struct Requirements {
    cells: Vec<Evidence>,
    /// Reject errors, stale or absent caches, cycles and unsupported results on save.
    strict_formulas: bool,
}

fn audit(bytes: &[u8], requirements: &Requirements) -> Result<Value, String> {
    super::package::open(bytes)?;
    let mut wb = Workbook::open(bytes).map_err(err)?;
    let checked = wb.audit_cache(CacheAuditOptions {
        protect_mismatched: false,
        ..Default::default()
    });
    let entries = wb.sheet_entries();
    let address = |a: &CellAddress| {
        format!(
            "{}!{}",
            entries[a.sheet.0 as usize].name,
            from_bo_cell(a.cell)
        )
    };
    let mut issues = Vec::new();
    let mut sources = Vec::new();
    for e in &requirements.cells {
        let (name, at) = e.cell.rsplit_once('!').ok_or("Expected Sheet!A1")?;
        let id = wb
            .sheet_id(name)
            .ok_or_else(|| format!("No worksheet {name}"))?;
        let pos = to_bo_cell(CellRef::parse(at).ok_or("Expected an A1 address")?);
        if e.source.trim().is_empty() {
            return Err("Missing source".into());
        }
        let Some(c) = wb.sheet(id).map_err(err)?.cell(pos) else {
            issues.push(format!("Missing {}", e.cell));
            continue;
        };
        let actual = match &c.value {
            CellValue::Number { value } => json!(value),
            CellValue::Text { value } => json!(value),
            CellValue::Bool { value } => json!(value),
            _ => Value::Null,
        };
        let equal = match (actual.as_f64(), e.value.as_f64()) {
            (Some(a), Some(b)) => (a - b).abs() < 1e-9,
            _ => !actual.is_null() && actual == e.value,
        };
        if !equal
            || e.formula
                .as_ref()
                .is_some_and(|f| c.formula.as_deref() != Some(f.trim_start_matches('=')))
        {
            issues.push(format!("Source mismatch at {} ({})", e.cell, e.source));
        }
        sources.push(json!({"cell":e.cell,"source":e.source,"actual":actual,"formula":c.formula}));
    }
    let mut bad = Vec::new();
    let mut formulas = 0;
    for (i, entry) in entries.iter().enumerate() {
        if let Some(sheet) = wb.model().sheet(betteroffice_xlsx::SheetId(i as u32)) {
            for (at, c) in sheet.iter_cells() {
                formulas += usize::from(c.formula.is_some());
                if matches!(c.value, CellValue::Error { .. })
                    || c.formula.is_some() && matches!(c.value, CellValue::Empty)
                {
                    bad.push(format!("{}!{}", entry.name, from_bo_cell(at)));
                }
            }
        }
    }
    let calc = &checked.calculation;
    let mut unknown = calc
        .unevaluated_cells
        .iter()
        .chain(&checked.held_external_or_addin)
        .map(|v| address(&v.address))
        .collect::<Vec<_>>();
    unknown.extend(calc.limited_cells.iter().map(address));
    unknown.sort();
    unknown.dedup();
    let stale = checked
        .mismatched
        .iter()
        .map(|m| address(&m.address))
        .collect::<Vec<_>>();
    let cycles = calc.cycle_cells.iter().map(address).collect::<Vec<_>>();
    let warning = !bad.is_empty()
        || !unknown.is_empty()
        || !stale.is_empty()
        || !cycles.is_empty()
        || calc.budget_exhausted;
    if requirements.strict_formulas && warning {
        issues.push(
            "Formula audit incomplete or inconsistent. Inspect sheet_check before saving.".into(),
        );
    }
    let first = |list: Vec<String>| json!({"count":list.len(),"addresses":list.into_iter().take(20).collect::<Vec<_>>()});
    Ok(
        json!({"issues":issues,"sources":sources,"formulas":formulas,"stale":first(stale),"errors_or_missing":first(bad),"unsupported_or_limited":first(unknown),"cycles":first(cycles),"budget_exhausted":calc.budget_exhausted,"status":if !issues.is_empty(){"failed"}else if warning{"warning"}else{"passed"}}),
    )
}
pub(crate) fn guard(req: Option<Requirements>) -> her_docs::deck::SaveCheck {
    let req = req?;
    Some(Box::new(move |bytes| {
        require(audit(bytes, &req)?).map(drop)
    }))
}
#[derive(Debug, Deserialize, JsonSchema)]
pub(crate) struct Args {
    doc: String,
    #[serde(default)]
    requirements: Requirements,
}
pub(crate) struct Check;
#[async_trait]
impl TypedTool for Check {
    type Args = Args;
    const NAME: &'static str = "sheet_check";
    const DESCRIPTION: &'static str = "Independently recalculate XLSX/XLSM caches on a copy. Report stale, missing, cyclic or unsupported values and verify declarations of source cells against the workbook. No macros run.";
    fn describe(&self, args: &Value, env: &dyn Environment) -> ToolDescription {
        ToolDescription::for_path(
            ToolCategory::Read,
            "check",
            &json!({"path":args["doc"]}),
            env,
            None,
        )
    }
    async fn run(&self, args: Args, ctx: ToolCtx) -> Result<ToolOutput, ToolError> {
        let path = crate::docs::current_book(&ctx, &args.doc).await?;
        let bytes = super::read(&ctx, &path).await?;
        let result = super::blocking(move || audit(&bytes, &args.requirements)).await?;
        Ok(super::report_check(std::path::Path::new(&args.doc), result))
    }
}
