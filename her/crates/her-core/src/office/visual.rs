//! One saved-artifact preview and comparison path for all three authoring formats.
use super::err;
use async_trait::async_trait;
use base64::Engine;
use betteroffice_xlsx::{PngTarget, RenderOptions, Workbook};
use her_llm::UserContent;
use her_tools::{
    Environment, ToolCategory, ToolCtx, ToolDescription, ToolError, ToolOutput, TypedTool,
};
use schemars::JsonSchema;
use serde::Deserialize;
use serde_json::{Value, json};

#[derive(Debug, Deserialize, JsonSchema)]
#[serde(deny_unknown_fields)]
pub(crate) struct Args {
    path: String,
    /// Word page or slide, from 1.
    page: Option<u32>,
    /// XLSX/XLSM only. Sheet!A1:H20, at most 50 columns by 200 rows.
    range: Option<String>,
    /// Optional baseline file of the same format, same page or range.
    reference: Option<String>,
}
fn render(bytes: Vec<u8>, ext: &str, args: &Args) -> Result<(Vec<u8>, Value), String> {
    super::package::open(&bytes)?;
    let page = args.page.unwrap_or(1);
    if page == 0 {
        return Err("Page numbers start at 1".into());
    }
    match ext {
        "docx" if args.range.is_none() => {
            let (png, n) = her_word::render_page_with_count(&bytes, page, 1.25).map_err(err)?;
            Ok((png, json!({"page":page,"pages":n})))
        }
        "pptx" if args.range.is_none() => {
            let deck = her_slide::Deck::open(bytes).map_err(err)?;
            Ok((
                deck.render_png((page - 1) as usize, 1280).map_err(err)?,
                json!({"page":page,"pages":deck.slide_count()}),
            ))
        }
        "xlsx" | "xlsm" if args.page.is_none() => {
            let (name, area) = args
                .range
                .as_deref()
                .and_then(|r| r.rsplit_once('!'))
                .ok_or("Expected Sheet!A1:H20")?;
            let rect = her_sheet::cellref::Rect::parse(area).ok_or("Invalid range")?;
            if rect.last.row - rect.first.row >= 200 || rect.last.col - rect.first.col >= 50 {
                return Err("Choose a smaller region".into());
            }
            let wb = Workbook::open(&bytes).map_err(err)?;
            let sheet = wb.sheet_id(name).ok_or("No such worksheet")?;
            let out = wb
                .render_png(
                    PngTarget::Range {
                        sheet,
                        range: her_sheet::coords::to_bo_range(rect),
                    },
                    &RenderOptions {
                        max_width: Some(2400),
                        max_height: Some(2400),
                        ..Default::default()
                    },
                )
                .map_err(err)?;
            Ok((
                out.bytes,
                json!({"range":args.range,"font_substitutions":out.substitutions.len()}),
            ))
        }
        _ => Err("Use a Word page, PPTX slide or Excel range".into()),
    }
}
fn pixels(data: &[u8]) -> Result<image::RgbaImage, String> {
    let mut reader =
        image::ImageReader::with_format(std::io::Cursor::new(data), image::ImageFormat::Png);
    let mut limits = image::Limits::default();
    limits.max_alloc = Some(96 * 1024 * 1024);
    reader.limits(limits);
    Ok(reader.decode().map_err(err)?.into_rgba8())
}
fn compare(png: &[u8], baseline: Option<&[u8]>) -> Result<Value, String> {
    let im = pixels(png)?;
    let (w, h) = im.dimensions();
    let mut result =
        json!({"width":w,"height":h,"uniform":im.pixels().all(|p|p==im.get_pixel(0,0))});
    if let Some(data) = baseline {
        let old = pixels(data)?;
        result["same_size"] = json!(old.dimensions() == (w, h));
        if old.dimensions() == (w, h) {
            let (mut x0, mut y0, mut x1, mut y1) = (w, h, 0, 0);
            let mut changed = 0u64;
            for (x, y, p) in im.enumerate_pixels() {
                if old.get_pixel(x, y) != p {
                    changed += 1;
                    x0 = x0.min(x);
                    y0 = y0.min(y);
                    x1 = x1.max(x);
                    y1 = y1.max(y);
                }
            }
            result["changed_pixels"] = json!(changed);
            if changed > 0 {
                result["changed_bounds_xyxy"] = json!([x0, y0, x1, y1])
            }
        }
    }
    Ok(result)
}
pub(crate) struct View;
#[async_trait]
impl TypedTool for View {
    type Args = Args;
    const NAME: &'static str = "office_visual";
    const DESCRIPTION: &'static str = "Render a saved DOCX page, PPTX slide or Excel range and optionally measure changed pixels against the same region of a reference file. Not a judgement of visual quality.";
    fn describe(&self, args: &Value, env: &dyn Environment) -> ToolDescription {
        ToolDescription::for_path(ToolCategory::Read, "preview", args, env, None)
    }
    async fn run(&self, args: Args, ctx: ToolCtx) -> Result<ToolOutput, ToolError> {
        let path = ctx.env.resolve(&args.path);
        let ext = path
            .extension()
            .unwrap_or_default()
            .to_string_lossy()
            .to_ascii_lowercase();
        let bytes = super::read(&ctx, &path).await?;
        let baseline = if let Some(reference) = &args.reference {
            let file = ctx.env.resolve(reference);
            if !file
                .extension()
                .is_some_and(|v| v.eq_ignore_ascii_case(std::ffi::OsStr::new(&ext)))
            {
                return Err(ToolError::InvalidArgs("Expected same file format".into()));
            }
            Some(super::read(&ctx, &file).await?)
        } else {
            None
        };
        let (png,report)=super::blocking(move||{
       let hash=crate::files::hash(&bytes);
       let (png,scope)=render(bytes,&ext,&args)?;
       let original=baseline.map(|b|render(b,&ext,&args)).transpose()?;
       let diff=compare(&png,original.as_ref().map(|o|o.0.as_slice()))?;
       Ok((png,json!({"sha256":hash,"scope":scope,"reference_scope":original.map(|o|o.1),"pixels":diff,"visual":"rendered"})))
    }).await?;
        let mut out = super::report_check(&path, report);
        if ctx.model_accepts_images && png.len() < 6 * 1024 * 1024 {
            out.content.push(UserContent::Image {
                mime_type: "image/png".into(),
                data: base64::engine::general_purpose::STANDARD.encode(png),
            });
        }
        Ok(out)
    }
}
