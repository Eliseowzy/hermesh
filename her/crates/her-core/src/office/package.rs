//! Bounded OPC parts. In a copy, unrelated members are raw-copied.
use super::err;
use std::io::{Cursor, Read, Write};
use zip::{ZipArchive, ZipWriter, write::SimpleFileOptions};

pub type Parts<'a> = ZipArchive<Cursor<&'a [u8]>>;
pub fn open(bytes: &[u8]) -> Result<Parts<'_>, String> {
    let z = ZipArchive::new(Cursor::new(bytes)).map_err(err)?;
    if bytes.len() > super::MAX_BYTES as usize
        || z.len() > 4096
        || z.decompressed_size().is_none_or(|s| s > 128 * 1024 * 1024)
    {
        return Err("Office inspection budget exceeded".into());
    }
    Ok(z)
}
pub fn xml(z: &mut Parts<'_>, name: &str) -> Result<String, String> {
    let mut s = String::new();
    z.by_name(name)
        .map_err(err)?
        .read_to_string(&mut s)
        .map_err(err)?;
    Ok(s)
}
pub fn escape(s: &str) -> String {
    quick_xml::escape::escape(s).into_owned()
}
pub const REL: &str = "http://schemas.openxmlformats.org/officeDocument/2006/relationships";
pub fn rels(items: &[(&str, String)]) -> String {
    let mut s = String::from(
        r#"<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">"#,
    );
    for (i, (kind, target)) in items.iter().enumerate() {
        s.push_str(&format!(
            r#"<Relationship Id="rId{}" Type="{REL}/{kind}" Target="{target}"/>"#,
            i + 1
        ));
    }
    s + "</Relationships>"
}
pub struct Package(ZipWriter<Cursor<Vec<u8>>>);
impl Package {
    pub fn new() -> Self {
        Self(ZipWriter::new(Cursor::new(Vec::new())))
    }
    pub fn add(&mut self, name: &str, body: impl AsRef<[u8]>) -> Result<(), String> {
        self.0
            .start_file(name, SimpleFileOptions::default())
            .map_err(err)?;
        self.0.write_all(body.as_ref()).map_err(err)
    }
    pub fn copy_except(&mut self, z: &mut Parts<'_>, skip: &str) -> Result<(), String> {
        for i in 0..z.len() {
            let f = z.by_index_raw(i).map_err(err)?;
            if f.name().map_err(err)? != skip {
                self.0.raw_copy_file(f).map_err(err)?;
            }
        }
        Ok(())
    }
    pub fn finish(self) -> Result<Vec<u8>, String> {
        Ok(self.0.finish().map_err(err)?.into_inner())
    }
}
pub fn types(parts: &[(String, String)]) -> String {
    let mut s = String::from(
        r#"<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/>"#,
    );
    if parts.iter().any(|(_, kind)| kind == "drawingml.chart") {
        s.push_str(r#"<Default Extension="xlsx" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"/>"#);
    }
    for (name, kind) in parts {
        s.push_str(&format!(r#"<Override PartName="/{name}" ContentType="application/vnd.openxmlformats-officedocument.{kind}+xml"/>"#))
    }
    s + "</Types>"
}
