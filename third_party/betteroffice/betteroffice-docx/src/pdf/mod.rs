mod options;
#[cfg(feature = "raster")]
mod raster;

#[cfg(test)]
mod tests;

use std::sync::PoisonError;

use betteroffice_fonts::{FontPolicy, FontSubstitution};
use docx_layout::pdf::{PdfAdapterError, PdfPainter};

use crate::font::BackstopFonts;
use crate::render_layout::display_font_chains;
use crate::{DisplayList, Document, Error, Result};

pub use options::{PdfExport, PdfOptions, PdfWarning, PdfWarningKind};

#[doc(hidden)]
pub type PdfAgreementData = (
    Vec<u8>,
    Vec<(String, Vec<[i64; 5]>)>,
    usize,
    usize,
    Vec<[usize; 4]>,
);

type PdfModel = (
    ooxml_pdf::Document,
    Vec<PdfWarning>,
    Vec<(String, Vec<[i64; 5]>)>,
    usize,
    usize,
    Vec<[usize; 4]>,
);

impl Document {
    #[doc(hidden)]
    pub fn pdf_agreement_data(&self, options: &PdfOptions) -> Result<PdfAgreementData> {
        docx_parse::nesting::with_nesting_stack(self.nesting_depth, || {
            self.with_pdf_display_list(options, |list, aliases, report| {
                let (document, _, agreement, unmapped_runs, unmapped_pages, text_counts) =
                    self.pdf_model(list, options, aliases, report, true)?;
                let output = write_pdf(document, options)?;
                Ok((
                    output.bytes,
                    agreement,
                    unmapped_runs,
                    unmapped_pages,
                    text_counts,
                ))
            })
        })
    }

    /// Exports pages using the document's native layout and font registry.
    pub fn export_pdf(&self, options: &PdfOptions) -> Result<PdfExport> {
        docx_parse::nesting::with_nesting_stack(self.nesting_depth, || {
            self.with_pdf_display_list(options, |list, aliases, report| {
                let (document, mut warnings, ..) =
                    self.pdf_model(list, options, aliases, report, false)?;
                let output = write_pdf(document, options)?;
                let pages: Vec<_> = (0..list.pages.len())
                    .filter(|&index| options.selects(index))
                    .collect();
                for warning in output.warnings {
                    let warning = docx_layout::pdf::warning(
                        warning
                            .page
                            .and_then(|index| pages.get(index as usize))
                            .map(|&index| index as u32),
                        PdfWarningKind::from_writer(warning.kind),
                    );
                    if !warnings.contains(&warning) {
                        warnings.push(warning);
                    }
                }
                Ok(PdfExport {
                    bytes: output.bytes,
                    warnings,
                })
            })
        })
    }

    fn with_pdf_display_list<T>(
        &self,
        options: &PdfOptions,
        consume: impl FnOnce(&DisplayList, BackstopFonts, Vec<FontSubstitution>) -> Result<T>,
    ) -> Result<T> {
        options.validate_selection()?;
        let policy = FontPolicy::default();
        if self.renders_from_model() {
            let (display, aliases, report) =
                self.model_display_list(policy, &|index| options.selects(index))?;
            if let Some((display, unreadable)) = display
                && unreadable.is_empty()
            {
                return consume(&display, aliases, report);
            }
        }
        self.with_saved_display_list(policy, consume)
    }

    fn pdf_model(
        &self,
        list: &DisplayList,
        options: &PdfOptions,
        aliases: BackstopFonts,
        report: Vec<FontSubstitution>,
        collect_agreement: bool,
    ) -> Result<PdfModel> {
        options.validate(list.pages.len())?;
        #[cfg(feature = "raster")]
        let registered_images = Some(&self.images.entries);
        #[cfg(not(feature = "raster"))]
        let registered_images = None;
        #[cfg(feature = "raster")]
        let mut raster_impl = raster::PdfPictureRaster::new();
        #[cfg(feature = "raster")]
        let raster: Option<&mut dyn docx_layout::pdf::PictureRaster> = Some(&mut raster_impl);
        #[cfg(not(feature = "raster"))]
        let raster: Option<&mut dyn docx_layout::pdf::PictureRaster> = None;
        let mut painter = PdfPainter::new(
            self.default_pdf_language().map(str::to_owned),
            registered_images,
            raster,
        );
        let destinations = bookmark_destinations(self.body(), list, options, &mut painter);
        if collect_agreement {
            painter.collect_agreement();
        }
        if !report.is_empty() {
            painter.add_warning(docx_layout::pdf::warning(
                None,
                PdfWarningKind::FontSubstituted,
            ));
        }
        let mut fonts = self.fonts.lock().unwrap_or_else(PoisonError::into_inner);
        for (index, page) in list
            .pages
            .iter()
            .enumerate()
            .filter(|(index, _)| options.selects(*index))
        {
            let mut aliases = aliases.clone();
            let page_report = self.prepare_display_fonts(
                &mut fonts,
                list,
                index,
                FontPolicy::default(),
                true,
                &mut aliases,
            )?;
            if page_report.iter().any(|page| {
                !report.iter().any(|layout| {
                    page.requested.eq_ignore_ascii_case(&layout.requested)
                        && page.used == layout.used
                })
            }) {
                painter.add_warning(docx_layout::pdf::warning(
                    Some(index as u32),
                    PdfWarningKind::FontSubstituted,
                ));
            }
            let chains = display_font_chains(&fonts.chains, aliases);
            painter
                .paint_page(page, index as u32, &fonts.store, &chains)
                .map_err(pdf_adapter_error)?;
        }
        let mut agreement = Vec::new();
        let mut text_counts = Vec::new();
        for (index, _) in list
            .pages
            .iter()
            .enumerate()
            .filter(|(index, _)| options.selects(*index))
        {
            text_counts.push(painter.text_counts().get(index).copied().unwrap_or([0; 4]));
            let entries: &[docx_layout::pdf::AgreementRun] = painter
                .agreement()
                .get(index)
                .map(Vec::as_slice)
                .unwrap_or(&[]);
            let mut text = String::new();
            let mut previous: Option<&docx_layout::pdf::AgreementRun> = None;
            for entry in entries {
                let filtered: String = entry
                    .text
                    .chars()
                    .filter(|char| !matches!(char, '\u{ad}' | '\u{fffc}'))
                    .collect();
                if filtered.is_empty() {
                    continue;
                }
                if let Some(previous) = previous {
                    let gap = (entry.left - previous.right).max(previous.left - entry.right);
                    let raised_mark = (previous.note_ref || entry.note_ref)
                        && previous.top < entry.bottom
                        && entry.top < previous.bottom
                        && gap > -0.01;
                    if previous.baseline != entry.baseline && !raised_mark {
                        text.push('\n');
                    } else if gap > 0.15 * (previous.bottom - previous.top)
                        && (previous.note_ref
                            || entry.note_ref
                            || (previous.list_marker && !entry.list_marker)
                            || (previous.cell.is_some() && previous.cell != entry.cell))
                        && !text.ends_with(char::is_whitespace)
                        && !filtered.starts_with(char::is_whitespace)
                    {
                        text.push(' ');
                    }
                }
                text.push_str(&filtered);
                previous = Some(entry);
            }
            let ink = entries.iter().filter_map(|entry| entry.ink).collect();
            agreement.push((text, ink));
        }
        let unmapped_pages = painter.unmapped_pages();
        let unmapped_runs = painter.unmapped_runs();
        let (mut document, warnings) = painter.finish();
        for (page, op) in destinations {
            document.pages[page].ops.push(op);
        }
        document.metadata = options.metadata();
        Ok((
            document,
            warnings,
            agreement,
            unmapped_runs,
            unmapped_pages,
            text_counts,
        ))
    }

    fn default_pdf_language(&self) -> Option<&str> {
        let language = self
            .model()
            .styles
            .as_ref()?
            .doc_defaults
            .as_ref()?
            .r_pr
            .as_ref()?
            .language
            .as_ref()?;
        language
            .latin
            .as_deref()
            .or(language.east_asia.as_deref())
            .or(language.bidi.as_deref())
    }
}

fn pdf_adapter_error(error: PdfAdapterError) -> Error {
    match error {
        PdfAdapterError::Render(message) => Error::Render(message),
        PdfAdapterError::ResourceLimit(message) => Error::ResourceLimit(message),
        PdfAdapterError::Font(message) => Error::Font(message),
    }
}

fn pdf_error(error: ooxml_pdf::PdfError) -> Error {
    match error {
        ooxml_pdf::PdfError::MaxBytesExceeded { .. }
        | ooxml_pdf::PdfError::MemoryBudgetExceeded { .. } => {
            Error::ResourceLimit(error.to_string())
        }
        ooxml_pdf::PdfError::FontNotEmbeddable { .. }
        | ooxml_pdf::PdfError::MalformedFont { .. } => Error::Font(error.to_string()),
        _ => Error::Render(error.to_string()),
    }
}

fn write_pdf(
    mut document: ooxml_pdf::Document,
    options: &PdfOptions,
) -> Result<ooxml_pdf::PdfOutput> {
    for page in &mut document.pages {
        merge_link_rects(&mut page.ops);
    }
    ooxml_pdf::write(&document, &options.write_options()).map_err(pdf_error)
}

fn merge_link_rects(ops: &mut [ooxml_pdf::Op]) {
    use ooxml_pdf::Op;
    let mut last = None::<usize>;
    let mut vertical = false;
    for index in 0..ops.len() {
        let (head, tail) = ops.split_at_mut(index);
        let Op::Link { rects, target } = &mut tail[0] else {
            continue;
        };
        if let Some(Op::Link {
            rects: previous,
            target: prior,
        }) = last.and_then(|idx| head.get_mut(idx))
            && target == prior
            && let ([open], [rect]) = (previous.as_mut_slice(), rects.as_slice())
        {
            if !vertical
                && (open.y - rect.y).abs() < 0.01
                && (open.height - rect.height).abs() < 0.01
                && (rect.x - open.x - open.width).abs() <= rect.height * 0.25
                && rect.x >= open.x
            {
                open.width = open.width.max(rect.x + rect.width - open.x);
                rects.clear();
                continue;
            }
            if (open.x - rect.x).abs() < 0.01
                && (open.width - rect.width).abs() < 0.01
                && ((rect.y - open.y - open.height).abs() < 0.01
                    || (open.y - rect.y - rect.height).abs() < 0.01)
            {
                let bottom = (open.y + open.height).max(rect.y + rect.height);
                open.y = open.y.min(rect.y);
                open.height = bottom - open.y;
                vertical = true;
                rects.clear();
                continue;
            }
        }
        vertical = false;
        last = Some(index);
    }
}

fn bookmark_destinations(
    body: &docx_parse::document::DocumentBody,
    list: &DisplayList,
    options: &PdfOptions,
    painter: &mut PdfPainter<'_>,
) -> Vec<(usize, ooxml_pdf::Op)> {
    use docx_layout::display_list::Primitive;
    use docx_parse::{BlockContent, InlineNode, ParagraphContent};
    use ooxml_pdf::{Op, Point};
    use std::collections::{HashMap, HashSet};

    let mut referenced = HashSet::new();
    let pages = list
        .pages
        .iter()
        .enumerate()
        .filter(|(index, _)| options.selects(*index));
    for (_, page) in pages.clone() {
        for (_, item) in docx_layout::skipped_effects::page_primitives(page) {
            let attrs = match item {
                Primitive::Text(t) => &t.attrs,
                Primitive::GlyphRun(g) => &g.attrs,
                Primitive::Image(i) => &i.attrs,
                Primitive::Shape(s) => &s.attrs,
                Primitive::Rect(r) => &r.attrs,
                _ => continue,
            };
            if let Some(name) = attrs
                .href
                .as_deref()
                .and_then(|href| href.trim().strip_prefix('#'))
            {
                referenced.insert(name);
            }
        }
    }
    if referenced.is_empty() {
        return Vec::new();
    }
    let mut result = Vec::new();
    for (output, (_, page)) in pages.clone().enumerate() {
        for (name, x, y) in &page.bookmark_points {
            if referenced.remove(name.as_str()) && painter.register_destination(name) {
                result.push((
                    output,
                    Op::Dest {
                        name: name.clone(),
                        point: Point {
                            x: *x as f32 * 0.75,
                            y: (*y as f32 * 0.75).max(0.0),
                        },
                    },
                ));
            }
        }
    }
    if referenced.is_empty() {
        return result;
    }
    let mut targets: HashMap<String, Vec<&str>> = HashMap::new();
    let paragraphs = body.content.iter().filter_map(|block| match block {
        BlockContent::Paragraph(p) => Some(p),
        _ => None,
    });
    for (index, paragraph) in paragraphs.enumerate() {
        let mut names = Vec::new();
        let mut collect = |node: &'_ InlineNode| {
            if let InlineNode::BookmarkStart(mark) = node
                && let Some(&name) = referenced.get(mark.name.as_str())
            {
                names.push(name);
            }
        };
        for item in &paragraph.content {
            let ParagraphContent::Inline(node) = item else {
                continue;
            };
            collect(node);
            if let InlineNode::ComplexField(field) = node {
                for part in [&field.structured_code, &field.structured_result]
                    .into_iter()
                    .flatten()
                {
                    for child in part.inline.iter().flatten() {
                        collect(child);
                    }
                }
            }
        }
        if !names.is_empty() {
            let key = paragraph
                .para_id
                .as_ref()
                .filter(|id| !id.is_empty() && paragraph.repeated_para_id != Some(true))
                .cloned()
                .unwrap_or_else(|| format!("body:p{index}"));
            targets.insert(key, names);
        }
    }
    for (output, (_, page)) in pages.enumerate() {
        for item in &page.primitives {
            let (attrs, x, y) = match item {
                Primitive::Text(t) => (
                    &t.attrs,
                    t.x.as_f64().unwrap_or_default(),
                    t.baseline_y.as_f64().unwrap_or_default(),
                ),
                Primitive::GlyphRun(g) => {
                    let Some(first) = g.glyphs.first() else {
                        continue;
                    };
                    (&g.attrs, first.x, first.y)
                }
                _ => continue,
            };
            let Some(names) = attrs
                .para_id
                .as_ref()
                .or(attrs.block_key.as_ref())
                .and_then(|id| targets.remove(id))
            else {
                continue;
            };
            let point = Point {
                x: x as f32 * 0.75,
                y: (y as f32 * 0.75 - 24.0).max(0.0),
            };
            for name in names {
                if painter.register_destination(name) {
                    result.push((
                        output,
                        Op::Dest {
                            name: name.to_owned(),
                            point,
                        },
                    ));
                }
            }
        }
    }
    result
}
