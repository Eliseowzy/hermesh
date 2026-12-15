//! Pages of saved `.docx` bytes, drawn with the machine's own fonts (her-slide's
//! `SystemFonts`, the faces PowerPoint decks use too).

use betteroffice_docx::fonts::FontSource;
use betteroffice_docx::{Document, OpenOptions, PngTarget, RenderOptions};
use her_slide::SystemFonts;

use crate::{Result, WordError};

pub(crate) fn open(bytes: &[u8]) -> Result<Document> {
    let options = OpenOptions {
        font_source: FontSource::Provider(SystemFonts::new()?),
        ..OpenOptions::default()
    };
    Ok(Document::open_with_options(bytes, &options)?)
}

/// Page `page` (from 1) of `docx` as PNG bytes; `scale` 1 is one pixel per CSS pixel.
pub fn render_page(docx: &[u8], page: u32, scale: f32) -> Result<Vec<u8>> {
    Ok(render_page_with_count(docx, page, scale)?.0)
}

/// Return the requested page and the total from a single layout.
pub fn render_page_with_count(docx: &[u8], page: u32, scale: f32) -> Result<(Vec<u8>, u32)> {
    let ordinal = page.checked_sub(1).ok_or(WordError::NoPage(page))?;
    let document = open(docx)?;
    match document.render_png_with_page_count(
        PngTarget { page: ordinal as usize },
        &RenderOptions { scale, ..RenderOptions::default() },
    ) {
        Ok((image, total)) => Ok((image.bytes, total as u32)),
        Err(betteroffice_docx::Error::Render(message)) if message.contains("out of range") => {
            Err(WordError::NoPage(page))
        }
        Err(e) => Err(e.into()),
    }
}

pub fn page_count(docx: &[u8]) -> Result<u32> {
    count(&open(docx)?)
}

pub(crate) fn count(document: &Document) -> Result<u32> {
    Ok(document.page_count()? as u32)
}
