//! Maps BetterOffice chart spaces and anchors to `her_protocol::doc::SheetChart`.

use betteroffice_xlsx::drawing_chart::ChartSpace;
use betteroffice_xlsx::{
    CellRange, CellRef, CellValue, ChartAnchor, ChartRefKind, SheetChart as BoSheetChart, SheetId,
    Workbook,
};
use her_protocol::doc::{
    SheetChart, SheetChartCorner, SheetChartGrouping, SheetChartKind, SheetChartSeries,
};

use crate::heuristics::{format_cell_display, format_hex_color};

const EMU_PER_PX: f64 = 9525.0;

pub fn load_sheet_charts(wb: &Workbook, sheet: SheetId) -> Vec<SheetChart> {
    let Some(s) = wb.model().sheet(sheet) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for (idx, chart) in s.charts.iter().enumerate() {
        let Ok(space) = wb.chart_space(sheet, idx) else {
            continue;
        };
        if let Some(mapped) = map_chart(wb, sheet, chart, &space) {
            out.push(mapped);
        }
    }
    out
}

fn map_chart(
    wb: &Workbook,
    owner: SheetId,
    chart: &BoSheetChart,
    space: &ChartSpace,
) -> Option<SheetChart> {
    let (kind, horizontal) = match space.chart_type.as_str() {
        "bar" => (SheetChartKind::Bar, true),
        "column" => (SheetChartKind::Bar, false),
        "line" => (SheetChartKind::Line, false),
        "area" => (SheetChartKind::Area, false),
        "pie" | "ofPie" => (SheetChartKind::Pie, false),
        "doughnut" => (SheetChartKind::Doughnut, false),
        "scatter" | "bubble" => (SheetChartKind::Scatter, false),
        "radar" => (SheetChartKind::Radar, false),
        _ => return None,
    };

    let raw_grouping = space
        .plot_groups
        .first()
        .and_then(|g| g.grouping.as_deref())
        .or_else(|| space.series.first().and_then(|s| s.grouping.as_deref()));
    let grouping = match raw_grouping {
        Some("stacked") => SheetChartGrouping::Stacked,
        Some("percentStacked") => SheetChartGrouping::Percent,
        _ => SheetChartGrouping::Clustered,
    };

    let group_labels = space
        .plot_groups
        .first()
        .and_then(|g| g.data_labels.as_ref())
        .and_then(|d| d.show_value)
        .unwrap_or(false);
    let labels = group_labels
        || space
            .series
            .iter()
            .any(|s| s.data_labels.as_ref().and_then(|d| d.show_value).unwrap_or(false));

    let legend = space.legend.as_ref().and_then(|l| {
        if !l.visible {
            return None;
        }
        Some(match l.position.as_deref().unwrap_or("r") {
            "bottom" | "b" => "b".to_owned(),
            "top" | "t" => "t".to_owned(),
            "left" | "l" => "l".to_owned(),
            "topRight" | "tr" => "tr".to_owned(),
            "right" | "r" => "r".to_owned(),
            other => other.to_owned(),
        })
    });

    let categories = space
        .series
        .iter()
        .find(|s| !s.categories.is_empty())
        .map(|s| s.categories.clone())
        .or_else(|| {
            space
                .axes
                .as_ref()
                .and_then(|a| a.category.as_ref())
                .and_then(|c| c.labels.as_ref())
                .filter(|labels| !labels.is_empty())
                .cloned()
        })
        .or_else(|| {
            space
                .series
                .iter()
                .find_map(|s| s.category_formula.as_deref())
                .or_else(|| {
                    chart
                        .refs
                        .iter()
                        .find(|r| r.kind == ChartRefKind::Categories)
                        .map(|r| r.formula.as_str())
                })
                .and_then(|f| resolve_formula_texts(wb, owner, f))
        })
        .unwrap_or_default();

    let series_name_formulas: Vec<&str> = chart
        .refs
        .iter()
        .filter(|r| r.kind == ChartRefKind::SeriesName)
        .map(|r| r.formula.as_str())
        .collect();
    let series_value_formulas: Vec<&str> = chart
        .refs
        .iter()
        .filter(|r| r.kind == ChartRefKind::Values)
        .map(|r| r.formula.as_str())
        .collect();
    let series: Vec<SheetChartSeries> = space
        .series
        .iter()
        .enumerate()
        .map(|(idx, s)| {
            let name = s
                .name
                .clone()
                .filter(|n| !n.is_empty())
                .or_else(|| {
                    series_name_formulas
                        .get(idx)
                        .and_then(|f| resolve_formula_texts(wb, owner, f))
                        .and_then(|vals| vals.into_iter().next())
                        .filter(|n| !n.is_empty())
                });
            let values: Vec<Option<f64>> = if !s.values.is_empty() {
                s.values
                    .iter()
                    .map(|v| v.is_finite().then_some(*v))
                    .collect()
            } else {
                series_value_formulas
                    .get(idx)
                    .and_then(|f| resolve_formula_numbers(wb, owner, f))
                    .unwrap_or_default()
            };
            SheetChartSeries {
                name,
                color: format_hex_color(&s.color),
                values,
                x: s.x_values
                    .as_ref()
                    .map(|xs| xs.iter().map(|v| v.is_finite().then_some(*v)).collect())
                    .unwrap_or_default(),
            }
        })
        .collect();

    let (min, max) = value_axis_bounds(space);
    let (from, to, width, height) = map_anchor(chart.anchor);

    Some(SheetChart {
        kind,
        horizontal,
        grouping,
        title: space.title.clone(),
        legend,
        labels,
        categories,
        series,
        min,
        max,
        from,
        to,
        width,
        height,
    })
}

fn parse_formula_range(wb: &Workbook, owner: SheetId, formula: &str) -> Option<(SheetId, CellRange)> {
    let mut s = formula.trim();
    if let Some(rest) = s.strip_prefix('=') {
        s = rest.trim();
    }
    if let Some(inner) = s.strip_prefix('(').and_then(|r| r.strip_suffix(')')) {
        s = inner.trim();
    }
    let (target_sheet, range_part) = match s.rfind('!') {
        Some(idx) => {
            let raw_sheet = s[..idx].trim();
            let sheet_name = raw_sheet
                .strip_prefix('\'')
                .and_then(|r| r.strip_suffix('\''))
                .map(|r| r.replace("''", "'"))
                .unwrap_or_else(|| raw_sheet.to_owned());
            let (sid, _) = wb.model().sheet_by_name(&sheet_name)?;
            (sid, s[idx + 1..].trim())
        }
        None => (owner, s),
    };
    let cleaned: String = range_part.chars().filter(|&c| c != '$').collect();
    let range = CellRange::parse_a1(&cleaned).ok().or_else(|| {
        CellRef::parse_a1(&cleaned)
            .ok()
            .map(|c| CellRange::new(c, c))
    })?;
    Some((target_sheet, range))
}

fn resolve_formula_texts(wb: &Workbook, owner: SheetId, formula: &str) -> Option<Vec<String>> {
    let (target_sheet, range) = parse_formula_range(wb, owner, formula)?;
    let mut out = Vec::new();
    for row in range.start.row..=range.end.row {
        for col in range.start.col..=range.end.col {
            out.push(format_cell_display(wb, target_sheet, CellRef::new(row, col)).0);
        }
    }
    (!out.is_empty()).then_some(out)
}

fn resolve_formula_numbers(
    wb: &Workbook,
    owner: SheetId,
    formula: &str,
) -> Option<Vec<Option<f64>>> {
    let (target_sheet, range) = parse_formula_range(wb, owner, formula)?;
    let sheet = wb.model().sheet(target_sheet)?;
    let mut out = Vec::new();
    for row in range.start.row..=range.end.row {
        for col in range.start.col..=range.end.col {
            let v = match sheet.cell(CellRef::new(row, col)).map(|c| &c.value) {
                Some(CellValue::Number { value }) if value.is_finite() => Some(*value),
                _ => None,
            };
            out.push(v);
        }
    }
    (!out.is_empty()).then_some(out)
}

fn value_axis_bounds(space: &ChartSpace) -> (Option<f64>, Option<f64>) {
    if let Some(axes) = space.axes.as_ref()
        && let Some(val) = axes.value.as_ref()
    {
        return (val.min, val.max);
    }
    if let Some(axes) = space.axis_list.as_ref()
        && let Some(val) = axes.iter().find(|a| a.min.is_some() || a.max.is_some())
    {
        return (val.min, val.max);
    }
    (None, None)
}

fn map_anchor(anchor: ChartAnchor) -> (SheetChartCorner, Option<SheetChartCorner>, f32, f32) {
    match anchor {
        ChartAnchor::OneCell { from, extent } => (
            SheetChartCorner {
                col: from.col + 1,
                row: from.row + 1,
                dx: (from.col_off as f64 / EMU_PER_PX) as f32,
                dy: (from.row_off as f64 / EMU_PER_PX) as f32,
            },
            None,
            (extent.cx as f64 / EMU_PER_PX) as f32,
            (extent.cy as f64 / EMU_PER_PX) as f32,
        ),
        ChartAnchor::TwoCell { from, to, .. } => (
            SheetChartCorner {
                col: from.col + 1,
                row: from.row + 1,
                dx: (from.col_off as f64 / EMU_PER_PX) as f32,
                dy: (from.row_off as f64 / EMU_PER_PX) as f32,
            },
            Some(SheetChartCorner {
                col: to.col + 1,
                row: to.row + 1,
                dx: (to.col_off as f64 / EMU_PER_PX) as f32,
                dy: (to.row_off as f64 / EMU_PER_PX) as f32,
            }),
            480.0,
            288.0,
        ),
        ChartAnchor::Absolute { pos, extent } => (
            SheetChartCorner {
                col: 1,
                row: 1,
                dx: (pos.x as f64 / EMU_PER_PX) as f32,
                dy: (pos.y as f64 / EMU_PER_PX) as f32,
            },
            None,
            (extent.cx as f64 / EMU_PER_PX) as f32,
            (extent.cy as f64 / EMU_PER_PX) as f32,
        ),
    }
}
