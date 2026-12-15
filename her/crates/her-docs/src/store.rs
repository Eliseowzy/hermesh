//! DocStore (design §5.2): one per service, one entry per file, shared by every session that
//! opened it. A document's directory is `<docs>/<doc_id>/`: `base.<ext>` (the file as opened or
//! last saved), `current.<ext>` (the working copy), `meta.json`, and for a workbook
//! `revisions.jsonl` (its edits, spreadsheet-design §6). Sessions only keep what they look at.
//!
//! PDFs are read only: opening a file that changed on disk takes the new contents. Workbooks
//! are edited in the working copy and saved back on request; a workbook with unsaved edits is
//! kept even when its file changes on disk, and saving over that change needs `force`.

use her_protocol::doc::Anchor;
use her_protocol::doc::Capability;
use her_protocol::doc::DocInfo;
use her_protocol::doc::DocViewing;
use her_protocol::doc::Impact;
use her_protocol::doc::Rect;
use her_protocol::doc::SheetOp;
use her_protocol::doc::{XlsxBranch, XlsxConflict, XlsxMerged};
mod branches;
use branches::{Baseline, Merge};
use her_protocol::doc::SheetStructure;
use her_protocol::doc::TextBlock;
use parking_lot::Mutex;
use serde::Deserialize;
use serde::Serialize;
use std::collections::HashMap;
use std::path::Path;
use std::path::PathBuf;
use std::sync::Arc;

use crate::engine::Opened;
use crate::engine::Rendered;
use crate::engine::Request;
use crate::atomic;
use crate::kind::DocKind;
use crate::kind::Unopenable;
use crate::layout;
use crate::layout::PageChars;
use crate::sheet::Applied;
use crate::sheet::Cells;
use crate::sheet::Direction;
use crate::sheet::Found;
use crate::sheet::REFUSED;
use crate::sheet::SheetOpened;
use crate::worker::Launcher;
use crate::worker::Worker;
use crate::worker::WorkerError;

/// The largest file opened (design §11).
pub const MAX_FILE_BYTES: u64 = 1 << 30;
/// Images for the agent: never more than this on the longer side.
pub const MAX_RENDER_SIDE: u32 = 2000;

#[derive(Debug, thiserror::Error)]
pub enum DocError {
    #[error("{0}: no such file")]
    NotFound(String),
    #[error("{0} is not a document her opens: PDF, xlsx, xlsm, xls, csv or tsv")]
    Unsupported(String),
    #[error("{0} is larger than 1 GB")]
    TooLarge(String),
    #[error("the document is encrypted: the password is missing or wrong")]
    Password,
    #[error("{0}: cannot open this document: {1}")]
    Unreadable(String, String),
    #[error("no open document {0}: open it first")]
    NotOpen(String),
    #[error("no page {page}: the document has {pages}")]
    NoPage { page: u32, pages: u32 },
    /// A workbook edit that would risk the file (spreadsheet-design §5.3.3).
    #[error("{0}")]
    Refused(String),
    #[error("the document changed: it is at revision {now}, the edit was made against {base}")]
    Stale { base: u64, now: u64 },
    #[error("{0} changed on disk since it was opened; save again with force to write over it")]
    Conflict(String),
    #[error("{0}")]
    NotEditable(String),
    #[error("{0}")]
    Io(#[from] std::io::Error),
    #[error("{0}")]
    Worker(#[from] WorkerError),
}

/// A page's text: PDFium's characters and the blocks made of them.
pub struct PageText {
    pub chars: PageChars,
    pub blocks: Vec<TextBlock>,
}

/// A hit of a search, with a little text around it.
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Hit {
    pub anchor: Anchor,
    pub block: Option<String>,
    pub context: String,
}

/// What a session's column shows of a document.
#[derive(Clone, Debug, Default)]
struct View {
    page: u32,
    selection: Option<Anchor>,
    token: String,
}

/// One edit of a workbook, as kept in `revisions.jsonl`.
#[derive(Clone, Debug, Serialize, Deserialize)]
struct Revision {
    ops: Vec<SheetOp>,
    undo: Vec<SheetOp>,
    /// Rows or columns inserted or deleted, instead of `ops`; undone by putting back
    /// `snapshot`, the working copy as it was before (a file in the document's directory).
    #[serde(default, skip_serializing_if = "Option::is_none")]
    structure: Option<SheetStructure>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    snapshot: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    merge: Option<Merge>,
    session: String,
    at_ms: u128,
}

// The cursor lives in the same atomic write as the applied edits. Older readers skip
// this line and never mistake an undone operation for an applied one.
#[derive(Serialize, Deserialize)]
struct JournalHead<T> {
    revision: u64,
    saved: Option<usize>,
    redo: T,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    offline: Option<Baseline>,
}

/// A workbook's edits: the first `applied` are in the working copy, the rest can be redone;
/// `saved` is how many were applied when it was last saved, if that state is still reachable.
#[derive(Debug, Default)]
struct History {
    offline: Option<Baseline>,
    revisions: Vec<Revision>,
    applied: usize,
    saved: Option<usize>,
}

impl History {
    fn dirty(&self) -> bool {
        self.saved != Some(self.applied)
    }
}

/// What a save put into the file that it did not hold before: the cells the edits since
/// then leave set, as formulas or values, and the ranges they leave cleared.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Written {
    pub formulas: usize,
    pub values: usize,
    pub cleared: usize,
    /// Rows or columns inserted or deleted.
    pub reshaped: usize,
}

fn removed_formulas(undo: &[SheetOp], ops: &[SheetOp]) -> Vec<String> {
    use her_sheet::cellref::{CellRef, Rect};
    let mut lost: Vec<_> = undo.iter().filter_map(|op| match op {
        SheetOp::SetFormula { sheet, cell, .. } => Some((sheet, cell)),
        _ => None,
    }).collect();
    if lost.is_empty() { return Vec::new(); }
    // An undo entry exists only for cells this batch wrote. Exclude those still formulas.
    let mut kept = std::collections::HashSet::new();
    for op in ops {
        match op {
            SheetOp::SetFormula { sheet, cell, .. } => { kept.insert((sheet, cell.to_ascii_uppercase())); }
            SheetOp::SetValue { sheet, cell, .. } => { kept.remove(&(sheet, cell.to_ascii_uppercase())); }
            SheetOp::Clear { sheet, range } => if let Some(rect) = Rect::parse(range) {
                kept.retain(|(s, c)| *s != sheet || !CellRef::parse(c).is_some_and(|cell| rect.contains(cell)));
            }
        }
    }
    lost.retain(|(s,c)| !kept.contains(&(s, c.to_ascii_uppercase())));
    lost.into_iter().map(|(s,c)| format!("{s}!{c}")).collect()
}

impl Written {
    fn of<'a>(ops: impl Iterator<Item = &'a SheetOp>) -> Self {
        use her_sheet::cellref::{CellRef, Rect};
        // The last op on a cell wins; a clear takes back the sets inside it.
        let mut set: HashMap<(String, String), bool> = HashMap::new();
        let mut cleared: Vec<(String, String)> = Vec::new();
        for op in ops {
            match op {
                SheetOp::SetValue { sheet, cell, .. } => {
                    set.insert((sheet.clone(), cell.to_ascii_uppercase()), false);
                }
                SheetOp::SetFormula { sheet, cell, .. } => {
                    set.insert((sheet.clone(), cell.to_ascii_uppercase()), true);
                }
                SheetOp::Clear { sheet, range } => {
                    if let Some(r) = Rect::parse(range) {
                        set.retain(|(s, c), _| s != sheet || !CellRef::parse(c).is_some_and(|c| r.contains(c)));
                    }
                    cleared.push((sheet.clone(), range.to_ascii_uppercase()));
                }
            }
        }
        cleared.sort();
        cleared.dedup();
        let formulas = set.values().filter(|f| **f).count();
        Self { formulas, values: set.len() - formulas, cleared: cleared.len(), reshaped: 0 }
    }
}

/// The worker replaces current.* by rename. A hard link keeps the prior bytes
/// until the journal is durable, without copying a large workbook per edit.
struct Rollback {
    path: PathBuf,
    keep: bool,
}

impl Rollback {
    fn new(doc: &Doc) -> Result<Self, DocError> {
        let path = doc.dir.join(format!("rollback-{}.{}", uuid::Uuid::new_v4().simple(), doc.kind.ext()));
        let source = doc.current();
        std::fs::hard_link(&source, &path).or_else(|_| atomic::copy(&source, &path))?;
        Ok(Self { path, keep: false })
    }
}

impl Drop for Rollback {
    fn drop(&mut self) {
        if !self.keep {
            let _ = std::fs::remove_file(&self.path);
        }
    }
}

pub struct Doc {
    /// Identity of the exact PDF opened by the worker (even after its path is replaced).
    pub pdf_sha256: Option<String>,
    pub epoch: String,
    changes: tokio::sync::Notify,
    pub id: String,
    pub path: PathBuf,
    dir: PathBuf,
    kind: DocKind,
    handle: u64,
    /// The password it was opened with, in memory only: the pages of every session need it.
    password: Option<String>,
    info: Mutex<DocInfo>,
    pages: Mutex<HashMap<u32, Arc<PageText>>>,
    /// The sessions that have it open, and what each shows.
    views: Mutex<HashMap<String, View>>,
    history: Mutex<History>,
    /// One edit at a time: revisions stay in order.
    editing: tokio::sync::Mutex<()>,
}

impl Doc {
    /// Inspect only the current edit's undo records. Recalculated dependents aren't edits.
    pub async fn removed_formulas(&self, revision: u64) -> Option<Vec<String>> {
        let _one = self.editing.lock().await;
        if self.info.lock().revision != revision { return None; }
        let history = self.history.lock();
        let edit = history.revisions.get(history.applied.checked_sub(1)?)?;
        Some(removed_formulas(&edit.undo, &edit.ops))
    }

    fn check_revision(&self, expected: Option<u64>) -> Result<(), DocError> {
        let now = self.info.lock().revision;
        if let Some(base) = expected && base != now {
            return Err(DocError::Stale { base, now });
        }
        Ok(())
    }

    /// Register before checking so that an edit racing the request also wakes it.
    pub async fn wait_for_change(&self, revision: u64, dirty: bool) -> bool {
        let notified = self.changes.notified();
        let changed = || {
            let info = self.info.lock();
            info.revision != revision || info.dirty != dirty
        };
        if !changed() {
            let _ = tokio::time::timeout(std::time::Duration::from_secs(10), notified).await;
        }
        changed()
    }

    pub async fn chunk(&self, revision: u64, offset: u64, limit: u32) -> Result<(u64, Vec<u8>), DocError> {
        use std::io::{Read, Seek, SeekFrom};
        let _one = self.editing.lock().await;
        self.check_revision(Some(revision))?;
        let mut file = std::fs::File::open(self.current())?;
        let size = file.metadata()?.len();
        if offset > size {
            return Err(DocError::Refused("offset past workbook end".into()));
        }
        file.seek(SeekFrom::Start(offset))?;
        let mut bytes = vec![0; (size - offset).min(u64::from(limit)) as usize];
        file.read_exact(&mut bytes)?;
        Ok((size, bytes))
    }

    /// Host-command clients may step through their session's edits only at the history cursor.
    pub async fn session_history(&self, session: &str) -> (DocInfo, bool, bool, Option<String>, Vec<XlsxConflict>) {
        let _one = self.editing.lock().await;
        let info = self.info();
        let editable = info.save_in_place && self.kind == DocKind::Xlsx;
        if editable && self.history.lock().offline.is_none() {
            let checkpoint = Baseline::capture(self, info.revision).await.ok();
            self.history.lock().offline = checkpoint;
        }
        let h = self.history.lock();
        let can_undo = h.applied.checked_sub(1).and_then(|i| h.revisions.get(i)).is_some_and(|r| r.session == session);
        let can_redo = h.revisions.get(h.applied).is_some_and(|r| r.session == session);
        let offline = h.offline.as_ref().filter(|_| editable).map(|b| b.token(self));
        let conflicts = h.revisions[..h.applied].iter().rev().find_map(|r| r.merge.as_ref()).map(|m| m.conflicts.clone()).unwrap_or_default();
        (info, can_undo, can_redo, offline, conflicts)
    }

    pub fn info(&self) -> DocInfo {
        self.info.lock().clone()
    }

    pub fn password(&self) -> Option<&str> {
        self.password.as_deref()
    }

    pub fn pages(&self) -> u32 {
        self.info.lock().pages.unwrap_or(0)
    }

    /// The working copy.
    pub fn current(&self) -> PathBuf {
        self.dir.join(format!("current.{}", self.kind.ext()))
    }

    pub fn is_sheet(&self) -> bool {
        self.kind.is_sheet()
    }

    fn dirty(&self) -> bool {
        self.is_sheet() && self.history.lock().dirty()
    }

    fn check_page(&self, page: u32) -> Result<(), DocError> {
        let pages = self.pages();
        if page == 0 || page > pages {
            return Err(DocError::NoPage { page, pages });
        }
        Ok(())
    }
}

#[derive(Serialize, Deserialize)]
struct Meta {
    path: PathBuf,
    size: u64,
    modified_ms: u128,
}

/// Told what a document is after it changed.
type Listener = Box<dyn Fn(&DocInfo) + Send + Sync>;

pub struct DocStore {
    listeners: Mutex<Vec<Listener>>,
    root: PathBuf,
    worker: Worker,
    docs: Mutex<HashMap<String, Arc<Doc>>>,
    /// One open at a time: two sessions opening the same file get the same entry.
    opening: tokio::sync::Mutex<()>,
}

/// A document's id: from its canonical path, the same in every session and every run.
pub fn doc_id(canonical: &Path) -> String {
    let digest = ring::digest::digest(&ring::digest::SHA256, canonical.as_os_str().as_encoded_bytes());
    digest.as_ref()[..8].iter().map(|b| format!("{b:02x}")).collect()
}

impl DocStore {
    /// A store keeping its documents in `root` (`$HER_HOME/docs`). Tokens of an earlier run are
    /// dropped: no page holds them any more.
    pub fn new(root: PathBuf, launcher: Launcher) -> Self {
        let _ = std::fs::remove_dir_all(root.join(".tokens"));
        Self { listeners: Mutex::default(), root, worker: Worker::new(launcher), docs: Mutex::default(), opening: tokio::sync::Mutex::new(()) }
    }

    /// Called after every change to a document, from any session or tool.
    pub fn on_change(&self, f: impl Fn(&DocInfo) + Send + Sync + 'static) {
        self.listeners.lock().push(Box::new(f));
    }

    fn changed(&self, doc: &Doc) {
        doc.changes.notify_waiters();
        let info = doc.info();
        for f in self.listeners.lock().iter() {
            f(&info);
        }
    }

    pub fn root(&self) -> &Path {
        &self.root
    }

    pub fn get(&self, doc_id: &str) -> Result<Arc<Doc>, DocError> {
        self.docs.lock().get(doc_id).cloned().ok_or_else(|| DocError::NotOpen(doc_id.to_string()))
    }

    /// The open document of a file, if any.
    pub fn by_path(&self, path: &Path) -> Option<Arc<Doc>> {
        let canonical = dunce::canonicalize(path).ok()?;
        self.docs.lock().get(&doc_id(&canonical)).cloned()
    }

    /// The file a document id was opened from, as its directory remembers it.
    pub fn path_of(&self, doc_id: &str) -> Result<PathBuf, DocError> {
        if !doc_id.chars().all(|c| c.is_ascii_hexdigit()) || doc_id.is_empty() {
            return Err(DocError::NotOpen(doc_id.to_string()));
        }
        if let Ok(doc) = self.get(doc_id) {
            return Ok(doc.path.clone());
        }
        let text = std::fs::read_to_string(self.root.join(doc_id).join("meta.json")).map_err(|_| DocError::NotOpen(doc_id.to_string()))?;
        let meta: Meta = serde_json::from_str(&text).map_err(|_| DocError::NotOpen(doc_id.to_string()))?;
        Ok(meta.path)
    }

    /// Opens a file for a session, or joins the entry another session opened (§6 `doc/open`).
    /// Returns the document and the session's token for its bytes.
    pub async fn open(&self, path: &Path, password: Option<String>, session: &str) -> Result<(Arc<Doc>, String), DocError> {
        let _one = self.opening.lock().await;
        let canonical = dunce::canonicalize(path).map_err(|_| DocError::NotFound(path.display().to_string()))?;
        let meta = std::fs::metadata(&canonical)?;
        if !meta.is_file() {
            return Err(DocError::NotFound(path.display().to_string()));
        }
        if meta.len() > MAX_FILE_BYTES {
            return Err(DocError::TooLarge(path.display().to_string()));
        }
        let id = doc_id(&canonical);
        let stamp = Meta { path: canonical.clone(), size: meta.len(), modified_ms: modified_ms(&meta) };
        let existing = self.docs.lock().get(&id).cloned();
        let doc = match existing {
            // Unsaved edits are not dropped because the file changed: saving says so (`Conflict`).
            Some(doc) if doc.dirty() || (self.unchanged(&doc.dir, doc.kind, &stamp) && (!doc.is_sheet() || same_contents(&doc.dir.join(format!("base.{}", doc.kind.ext())), &canonical)?)) => doc,
            stale => {
                if let Some(doc) = stale {
                    self.worker.close(doc.handle).await;
                }
                let doc = Arc::new(self.load(&canonical, &id, stamp, password).await?);
                self.docs.lock().insert(id.clone(), doc.clone());
                doc
            }
        };
        let token = self.attach(&doc, session)?;
        Ok((doc, token))
    }

    fn unchanged(&self, dir: &Path, kind: DocKind, stamp: &Meta) -> bool {
        let Ok(text) = std::fs::read_to_string(dir.join("meta.json")) else { return false };
        let Ok(meta) = serde_json::from_str::<Meta>(&text) else { return false };
        meta.size == stamp.size && meta.modified_ms == stamp.modified_ms && dir.join(format!("current.{}", kind.ext())).is_file()
    }

    async fn load(&self, canonical: &Path, id: &str, stamp: Meta, password: Option<String>) -> Result<Doc, DocError> {
        let shown = || canonical.display().to_string();
        let mut head = [0u8; 1024];
        let n = std::io::Read::read(&mut std::fs::File::open(canonical)?, &mut head)?;
        let kind = DocKind::detect(&head[..n], canonical.extension().and_then(|e| e.to_str())).map_err(|e| match e {
            Unopenable::Unsupported => DocError::Unsupported(shown()),
            Unopenable::EncryptedWorkbook => DocError::Unreadable(shown(), "the workbook is encrypted: remove its password in Excel to open it here".into()),
        })?;
        let ext = kind.ext();
        let dir = self.root.join(id);
        std::fs::create_dir_all(&dir)?;
        let base = dir.join(format!("base.{ext}"));
        let current = dir.join(format!("current.{ext}"));
        // An external change must never replace an unsaved spreadsheet on restart.
        let draft = kind.is_sheet() && current.try_exists()? && (!base.try_exists()? || !same_contents(&base, &current)?);
        let kept = draft || (self.unchanged(&dir, kind, &stamp) && (!kind.is_sheet() || same_contents(&base, canonical)?));
        if !kept {
            atomic::copy(canonical, &base)?;
            atomic::copy(canonical, &current)?;
            atomic::write(&dir.join("meta.json"), &serde_json::to_vec_pretty(&stamp).map_err(std::io::Error::other)?)?;
            let _ = std::fs::remove_file(dir.join("revisions.jsonl"));
            for e in std::fs::read_dir(&dir).into_iter().flatten().flatten() {
                if e.file_name().to_string_lossy().starts_with("snapshot-") {
                    let _ = std::fs::remove_file(e.path());
                }
            }
        }
        let read_only = kind.read_only() || std::fs::metadata(canonical).map(|m| m.permissions().readonly()).unwrap_or(true);
        let mut info = DocInfo {
            doc_id: id.to_string(),
            path: shown(),
            format: kind.format(),
            layout: kind.layout(),
            pages: None,
            outline: Vec::new(),
            capabilities: Vec::new(),
            revision: 0,
            dirty: false,
            save_in_place: !read_only,
            scanned: false,
            encrypted: false,
            sheets: Vec::new(),
        };
        let mut history = History::default();
        let pdf_sha256 = if kind.is_sheet() {
            None
        } else {
            Some(atomic::file_hash(&current).await?)
        };
        let (handle, password) = if kind.is_sheet() {
            // A working copy kept from an earlier run keeps its edits, to undo or save.
            let journal = dir.join("revisions.jsonl");
            if kept && journal.try_exists()? {
                let text = std::fs::read_to_string(journal)?;
                let mut lines = text.lines().peekable();
                let head = lines.peek().and_then(|l| serde_json::from_str::<JournalHead<Vec<Revision>>>(l).ok());
                if head.is_some() {
                    lines.next();
                }
                history.revisions = lines.map(serde_json::from_str).collect::<Result<_, _>>().map_err(std::io::Error::other)?;
                history.applied = history.revisions.len();
                info.revision = history.applied as u64;
                if let Some(head) = head {
                    info.revision = head.revision;
                    history.offline = head.offline;
                    history.revisions.extend(head.redo);
                    history.saved = head.saved.filter(|&n| n != history.applied && n <= history.revisions.len());
                }
            }
            if !draft {
                history.saved = Some(history.applied);
            }
            let (handle, opened): (u64, SheetOpened) = self.worker.open_sheet(current, canonical.file_stem().map(|s| s.to_string_lossy().into_owned())).await.map_err(|e| match e {
                WorkerError::Failed(m) => DocError::Unreadable(shown(), m),
                e => DocError::Worker(e),
            })?;
            info.capabilities = kind.sheet_capabilities();
            if opened.calc_unavailable.is_none() {
                info.capabilities.push(Capability::Calc);
            }
            info.dirty = history.dirty();
            info.sheets = opened.sheets;
            (handle, None)
        } else {
            let (handle, opened): (u64, Opened) = self.worker.open(current, password.clone()).await.map_err(|e| match e {
                WorkerError::Failed(m) if m.starts_with("password") => DocError::Password,
                WorkerError::Failed(m) => DocError::Unreadable(shown(), m),
                e => DocError::Worker(e),
            })?;
            // A password that opened it means it is encrypted, whatever PDFium makes of its security
            // handler (it may not tell an AES-256 one's revision): pdf.js needs it to show the pages.
            let encrypted = opened.encrypted || password.is_some();
            info.capabilities = vec![Capability::View];
            if opened.has_text {
                info.capabilities.extend([Capability::Text, Capability::Search]);
            }
            if !opened.outline.is_empty() {
                info.capabilities.push(Capability::Outline);
            }
            info.pages = Some(opened.pages);
            info.scanned = !opened.has_text && opened.pages > 0;
            info.outline = opened.outline;
            info.encrypted = encrypted;
            (handle, if encrypted { password } else { None })
        };
        Ok(Doc {
            pdf_sha256,
            changes: tokio::sync::Notify::new(),
            epoch: uuid::Uuid::new_v4().to_string(),
            id: id.to_string(),
            path: canonical.to_path_buf(),
            dir,
            kind,
            handle,
            password,
            info: Mutex::new(info),
            pages: Mutex::default(),
            views: Mutex::default(),
            history: Mutex::new(history),
            editing: tokio::sync::Mutex::new(()),
        })
    }

    /// A session joins a document: its token for the bytes (`herdoc://<token>/current.pdf`),
    /// kept as `<docs>/.tokens/<token>` holding the document's id, where the app looks it up.
    fn attach(&self, doc: &Doc, session: &str) -> Result<String, DocError> {
        if let Some(view) = doc.views.lock().get(session)
            && self.root.join(".tokens").join(&view.token).is_file()
        {
            return Ok(view.token.clone());
        }
        let token = uuid::Uuid::new_v4().simple().to_string();
        let tokens = self.root.join(".tokens");
        std::fs::create_dir_all(&tokens)?;
        std::fs::write(tokens.join(&token), &doc.id)?;
        doc.views.lock().insert(session.to_string(), View { page: 1, selection: None, token: token.clone() });
        Ok(token)
    }

    /// A session stops showing a document. Its state stays on disk; with no session left the
    /// worker lets it go.
    pub async fn close(&self, doc_id: &str, session: &str) -> Result<(), DocError> {
        let doc = self.get(doc_id)?;
        let (view, left) = {
            let mut views = doc.views.lock();
            (views.remove(session), views.len())
        };
        if let Some(view) = view {
            let _ = std::fs::remove_file(self.root.join(".tokens").join(view.token));
        }
        if left == 0 {
            self.docs.lock().remove(doc_id);
            self.worker.close(doc.handle).await;
        }
        Ok(())
    }

    /// A session is gone: it shows nothing any more.
    pub async fn forget_session(&self, session: &str) {
        let ids: Vec<String> = self.docs.lock().values().filter(|d| d.views.lock().contains_key(session)).map(|d| d.id.clone()).collect();
        for id in ids {
            let _ = self.close(&id, session).await;
        }
    }

    pub fn set_view(&self, doc_id: &str, session: &str, page: u32, selection: Option<Anchor>) -> Result<(), DocError> {
        let doc = self.get(doc_id)?;
        doc.check_page(page)?;
        let mut views = doc.views.lock();
        let view = views.get_mut(session).ok_or_else(|| DocError::NotOpen(doc_id.to_string()))?;
        view.page = page;
        view.selection = selection;
        Ok(())
    }

    /// What a session's column shows, for the context block sent with its messages (§7.4).
    pub fn viewing(&self, session: &str) -> Vec<DocViewing> {
        let mut out: Vec<DocViewing> = self
            .docs
            .lock()
            .values()
            .filter_map(|d| d.views.lock().get(session).map(|v| DocViewing { doc_id: d.id.clone(), path: d.path.display().to_string(), page: v.page }))
            .collect();
        out.sort_by(|a, b| a.path.cmp(&b.path));
        out
    }

    /// A page's text, read once and kept.
    pub async fn page(&self, doc: &Doc, page: u32) -> Result<Arc<PageText>, DocError> {
        doc.check_page(page)?;
        if let Some(text) = doc.pages.lock().get(&page) {
            return Ok(text.clone());
        }
        let chars: PageChars = self.worker.request(Request::Chars { handle: doc.handle, page }).await?;
        let blocks = layout::blocks(page, &chars);
        let text = Arc::new(PageText { chars, blocks });
        doc.pages.lock().insert(page, text.clone());
        Ok(text)
    }

    /// Up to `limit` hits of `query`, in page order.
    pub async fn find(&self, doc: &Doc, query: &str, limit: usize) -> Result<Vec<Hit>, DocError> {
        let mut hits = Vec::new();
        for page in 1..=doc.pages() {
            let text = self.page(doc, page).await?;
            for (a, b) in layout::find(&text.chars, query) {
                let block = layout::block_at(&text.blocks, &text.chars, a);
                let found: String = text.chars.chars[a..=b].iter().map(|c| c.c).collect();
                hits.push(Hit {
                    anchor: Anchor::Text { page, quads: layout::span_rects(&text.chars, a, b), text: found.trim().to_string(), block: block.map(|b| b.id.clone()) },
                    block: block.map(|b| b.id.clone()),
                    context: block.map(|b| context(&b.text, query)).unwrap_or_default(),
                });
                if hits.len() >= limit {
                    return Ok(hits);
                }
            }
        }
        Ok(hits)
    }

    /// A citation's target: `p12.b3`, a block, as a text anchor over its lines; `p12`, the page.
    pub async fn locate(&self, doc: &Doc, target: &str) -> Result<Anchor, DocError> {
        let bad = || DocError::NotOpen(format!("{} has no {target}", doc.id));
        let rest = target.trim().strip_prefix('p').ok_or_else(bad)?;
        let (page, block) = match rest.split_once('.') {
            Some((p, b)) => (p.parse::<u32>().map_err(|_| bad())?, Some(b)),
            None => (rest.parse::<u32>().map_err(|_| bad())?, None),
        };
        doc.check_page(page)?;
        let Some(_) = block else { return Ok(Anchor::Page { page }) };
        let text = self.page(doc, page).await?;
        let found = text.blocks.iter().find(|b| b.id == target.trim()).ok_or_else(bad)?;
        let taken = layout::take(&text.chars, &[found.rect]);
        Ok(Anchor::Text { page, quads: taken.lines, text: found.text.clone(), block: Some(found.id.clone()) })
    }

    /// Reads the text at a selection or in a region of a page (`doc/resolve`, §9.4.1).
    pub async fn resolve(&self, doc: &Doc, page: u32, quads: &[Rect], rect: Option<Rect>) -> Result<(Anchor, String, Vec<Rect>, Option<String>), DocError> {
        let text = self.page(doc, page).await?;
        let rects: Vec<Rect> = rect.into_iter().chain(quads.iter().copied()).collect();
        let taken = layout::take(&text.chars, &rects);
        let block = taken.first.and_then(|i| layout::block_at(&text.blocks, &text.chars, i)).map(|b| b.id.clone());
        let anchor = match rect {
            Some(rect) if quads.is_empty() => Anchor::Region { page, rect },
            _ => Anchor::Text { page, quads: taken.lines, text: taken.text.clone(), block: block.clone() },
        };
        Ok((anchor, taken.text, taken.boxes, block))
    }

    /// A page, or the part of it an anchor covers, as PNG.
    pub async fn render(&self, doc: &Doc, anchor: &Anchor, dpi: u32) -> Result<Rendered, DocError> {
        let page = anchor.page();
        doc.check_page(page)?;
        let clip = match anchor {
            Anchor::Page { .. } => None,
            Anchor::Region { rect, .. } => Some(*rect),
            // The lines, with a margin around them.
            Anchor::Text { quads, .. } => quads.iter().copied().reduce(|a, b| a.union(&b)).map(|r| Rect { x0: r.x0 - 24.0, y0: r.y0 - 24.0, x1: r.x1 + 24.0, y1: r.y1 + 24.0 }),
        };
        Ok(self.worker.request(Request::Render { handle: doc.handle, page, clip, dpi, max_side: MAX_RENDER_SIDE }).await?)
    }
}

/// Workbooks (spreadsheet-design §6, §7).
impl DocStore {
    fn sheet(doc: &Doc) -> Result<(), DocError> {
        if doc.is_sheet() { Ok(()) } else { Err(DocError::NotEditable(format!("{} is not a workbook", doc.path.display()))) }
    }

    /// Read a tile only from the revision its coordinates refer to.
    pub async fn cells_at(&self, doc: &Doc, sheet: &str, range: &str, revision: u64) -> Result<Cells, DocError> {
        let _one = doc.editing.lock().await;
        doc.check_revision(Some(revision))?;
        self.cells(doc, sheet, range).await
    }

    /// A range's cells, as the grid shows them.
    pub async fn cells(&self, doc: &Doc, sheet: &str, range: &str) -> Result<Cells, DocError> {
        Self::sheet(doc)?;
        self.worker.request(crate::engine::Request::SheetCells { handle: doc.handle, sheet: sheet.into(), range: range.into() }).await.map_err(worker_error)
    }

    /// What the agent reads first (spreadsheet-design §9.1).
    pub async fn summary(&self, doc: &Doc) -> Result<String, DocError> {
        Self::sheet(doc)?;
        self.worker.request(Request::SheetSummary { handle: doc.handle }).await.map_err(worker_error)
    }

    pub async fn find_cells(&self, doc: &Doc, query: &str, limit: usize) -> Result<Vec<Found>, DocError> {
        Self::sheet(doc)?;
        self.worker.request(Request::SheetFind { handle: doc.handle, query: query.into(), limit }).await.map_err(worker_error)
    }

    pub async fn trace(&self, doc: &Doc, sheet: &str, cell: &str, direction: Direction, depth: u32) -> Result<Vec<Found>, DocError> {
        Self::sheet(doc)?;
        self.worker
            .request(Request::SheetTrace { handle: doc.handle, sheet: sheet.into(), cell: cell.into(), direction, depth })
            .await
            .map_err(worker_error)
    }

    /// The edits that fill `range` down or right (Excel's ⌘D, ⌘R), to apply as one revision.
    pub async fn fill_ops(&self, doc: &Doc, sheet: &str, range: &str, direction: crate::sheet::FillDirection) -> Result<Vec<SheetOp>, DocError> {
        Self::sheet(doc)?;
        self.worker
            .request(Request::SheetFill { handle: doc.handle, sheet: sheet.into(), range: range.into(), direction })
            .await
            .map_err(worker_error)
    }

    /// The edits the fill handle makes dragged from `source` to `target`, to apply as one revision.
    pub async fn autofill_ops(&self, doc: &Doc, sheet: &str, source: &str, target: &str, switch: bool) -> Result<Vec<SheetOp>, DocError> {
        Self::sheet(doc)?;
        self.worker
            .request(Request::SheetAutofill { handle: doc.handle, sheet: sheet.into(), source: source.into(), target: target.into(), switch })
            .await
            .map_err(worker_error)
    }

    async fn send(&self, doc: &Doc, ops: Vec<SheetOp>, preview: bool) -> Result<Applied, DocError> {
        self.worker.request(Request::SheetApply { handle: doc.handle, ops, preview }).await.map_err(worker_error)
    }

    fn record(&self, doc: &Doc, append: Option<Revision>) -> Result<(u64, bool), DocError> {
        let mut h = doc.history.lock();
        let revision = doc.info.lock().revision + 1;
        // Do not discard redo snapshots until the replacement history is durable.
        let redo = if append.is_some() { &[][..] } else { &h.revisions[h.applied..] };
        let saved = h.saved.filter(|&n| append.is_none() || n <= h.applied);
        // A cursor change retires the causal prefix. Never reuse coordinates on another branch.
        let offline = append.as_ref().and(h.offline.clone());
        let head = JournalHead { revision, saved, redo, offline };
        let mut lines = serde_json::to_string(&head).map_err(std::io::Error::other)?;
        lines.push('\n');
        for r in h.revisions[..h.applied].iter().chain(&append) {
            lines.push_str(&serde_json::to_string(r).map_err(std::io::Error::other)?);
            lines.push('\n');
        }
        atomic::write(&doc.dir.join("revisions.jsonl"), lines.as_bytes())?;
        h.offline = head.offline;
        if let Some(edit) = append {
            Self::drop_redo(doc, &mut h);
            h.revisions.push(edit);
            h.applied += 1;
        }
        let mut info = doc.info.lock();
        info.revision = revision;
        info.dirty = h.dirty();
        Ok((info.revision, info.dirty))
    }

    /// Edits a workbook (`preview`: only works out the impact). One revision per call.
    pub async fn apply(&self, doc: &Doc, session: &str, ops: Vec<SheetOp>, base: Option<u64>, preview: bool) -> Result<(u64, Impact, bool), DocError> {
        Self::sheet(doc)?;
        let _one = doc.editing.lock().await;
        let now = doc.info.lock().revision;
        if let Some(base) = base
            && base != now
        {
            return Err(DocError::Stale { base, now });
        }
        if preview {
            let applied = self.send(doc, ops, true).await?;
            return Ok((now, applied.impact, doc.dirty()));
        }
        let rollback = Rollback::new(doc)?;
        let applied = self.send(doc, ops.clone(), false).await?;
        let edit = Revision { merge: None, ops, undo: applied.undo, structure: None, snapshot: None, session: session.to_string(), at_ms: now_ms() };
        let (revision, dirty) = match self.record(doc, Some(edit)) {
            Ok(result) => result,
            Err(e) => {
                self.rollback(doc, rollback).await?;
                return Err(e);
            }
        };
        self.changed(doc);
        Ok((revision, applied.impact, dirty))
    }

    /// Takes back the last edit, whoever made it, in whichever session.
    pub async fn undo(&self, doc: &Doc) -> Result<(u64, Impact, bool), DocError> {
        self.step(doc, Step::Undo, None).await
    }

    pub async fn redo(&self, doc: &Doc) -> Result<(u64, Impact, bool), DocError> {
        self.step(doc, Step::Redo, None).await
    }

    pub async fn step_at(&self, doc: &Doc, session: &str, revision: u64, redo: bool) -> Result<(u64, Impact, bool), DocError> {
        self.step(doc, if redo { Step::Redo } else { Step::Undo }, Some((session, revision))).await
    }

    /// One step back or forward through the history: its ops sent (or, for rows or columns
    /// inserted or deleted, the change made again or the copy before it put back), and the
    /// history moved.
    async fn step(&self, doc: &Doc, step: Step, expected: Option<(&str, u64)>) -> Result<(u64, Impact, bool), DocError> {
        Self::sheet(doc)?;
        let _one = doc.editing.lock().await;
        doc.check_revision(expected.map(|(_, revision)| revision))?;
        let revision = {
            let h = doc.history.lock();
            let found = match step {
                Step::Undo => h.applied.checked_sub(1).map(|i| h.revisions[i].clone()),
                Step::Redo => h.revisions.get(h.applied).cloned(),
            };
            found.ok_or_else(|| DocError::NotEditable(format!("nothing to {}", step.name())))?
        };
        if expected.is_some_and(|(session, _)| revision.session != session) {
            return Err(DocError::Refused("this change belongs to another session".into()));
        }
        let rollback = Rollback::new(doc)?;
        let previous = doc.history.lock().applied;
        let impact = match (&revision.structure, &revision.snapshot, step) {
            (_, Some(snapshot), Step::Undo) => {
                self.restore(doc, doc.dir.join(snapshot)).await?;
                Impact { converged: true, ..Default::default() }
            }
            (None, Some(_), Step::Redo) if revision.merge.is_some() => {
                self.restore(doc, doc.dir.join(&revision.merge.as_ref().unwrap().after)).await?;
                Impact { converged: true, ..Default::default() }
            }
            (Some(change), Some(snapshot), Step::Redo) => self.reshape(doc, change, snapshot).await?,
            _ => {
                let ops = match step {
                    Step::Undo => revision.undo,
                    Step::Redo => revision.ops,
                };
                self.send(doc, ops, false).await?.impact
            }
        };
        {
            let mut h = doc.history.lock();
            match step {
                Step::Undo => h.applied -= 1,
                Step::Redo => h.applied += 1,
            }
        }
        let (revision, dirty) = match self.record(doc, None) {
            Ok(result) => result,
            Err(e) => {
                doc.history.lock().applied = previous;
                self.rollback(doc, rollback).await?;
                return Err(e);
            }
        };
        self.changed(doc);
        Ok((revision, impact, dirty))
    }

    /// The edits that can no longer be redone, once a new one is made: gone, with their copies.
    fn drop_redo(doc: &Doc, h: &mut History) {
        let n = h.applied;
        for r in h.revisions.drain(n..) {
            if let Some(merge) = r.merge {
                let _ = std::fs::remove_file(doc.dir.join(merge.after));
            }
            if let Some(snapshot) = r.snapshot {
                let _ = std::fs::remove_file(doc.dir.join(snapshot));
            }
        }
        if h.saved.is_some_and(|s| s > n) {
            h.saved = None;
        }
    }

    async fn rollback(&self, doc: &Doc, mut rollback: Rollback) -> Result<(), DocError> {
        // No second file write on the error path: the journal may have failed for lack of space.
        if let Err(e) = std::fs::rename(&rollback.path, doc.current()) {
            // Keep the previous bytes available for recovery.
            rollback.keep = true;
            return Err(DocError::Refused(format!("rollback failed, previous workbook at {}: {e}", rollback.path.display())));
        }
        self.restore(doc, doc.current()).await
    }

    async fn restore(&self, doc: &Doc, source: PathBuf) -> Result<(), DocError> {
        let opened: SheetOpened = self.worker.request(Request::SheetReload { handle: doc.handle, source }).await.map_err(worker_error)?;
        doc.info.lock().sheets = opened.sheets;
        Ok(())
    }

    /// Rows or columns inserted or deleted in the working copy; the sheets' shapes kept.
    async fn reshape(&self, doc: &Doc, change: &SheetStructure, snapshot: &str) -> Result<Impact, DocError> {
        let opened: SheetOpened = self.worker.request(Request::SheetStructure { handle: doc.handle, change: change.clone(), source: doc.dir.join(snapshot) }).await.map_err(worker_error)?;
        doc.info.lock().sheets = opened.sheets;
        Ok(Impact { converged: true, ..Default::default() })
    }

    /// Inserts or deletes rows or columns (Excel's 插入 / 删除) as one revision. The working
    /// copy before it is kept, so that undoing it gives back exactly what was deleted.
    pub async fn structure(&self, doc: &Doc, session: &str, change: SheetStructure, base: Option<u64>) -> Result<(u64, Impact, bool), DocError> {
        Self::sheet(doc)?;
        if doc.kind.read_only() {
            return Err(DocError::Refused("a legacy .xls is read only here: save it as .xlsx in your spreadsheet app".into()));
        }
        let _one = doc.editing.lock().await;
        let now = doc.info.lock().revision;
        if let Some(base) = base
            && base != now
        {
            return Err(DocError::Stale { base, now });
        }
        let snapshot = format!("snapshot-{}.{}", uuid::Uuid::new_v4().simple(), doc.kind.ext());
        atomic::copy(&doc.current(), &doc.dir.join(&snapshot))?;
        let impact = match self.reshape(doc, &change, &snapshot).await {
            Ok(impact) => impact,
            Err(e) => {
                let _ = std::fs::remove_file(doc.dir.join(&snapshot));
                return Err(e);
            }
        };
        let edit = Revision { merge: None, ops: Vec::new(), undo: Vec::new(), structure: Some(change), snapshot: Some(snapshot.clone()), session: session.to_string(), at_ms: now_ms() };
        let (revision, dirty) = match self.record(doc, Some(edit)) {
            Ok(result) => result,
            Err(e) => {
                self.rollback(doc, Rollback { path: doc.dir.join(snapshot), keep: false }).await?;
                return Err(e);
            }
        };
        self.changed(doc);
        Ok((revision, impact, dirty))
    }

    /// The edits that sort a range, to apply as one revision.
    pub async fn sort_ops(&self, doc: &Doc, sheet: &str, range: &str, by: &str, descending: bool, header: bool) -> Result<Vec<SheetOp>, DocError> {
        Self::sheet(doc)?;
        self.worker
            .request(Request::SheetSort { handle: doc.handle, sheet: sheet.into(), range: range.into(), by: by.into(), descending, header })
            .await
            .map_err(worker_error)
    }

    /// Reports discrepancies without changing the working copy, history or trust policy.
    pub async fn recalc(&self, doc: &Doc, circular_only: bool) -> Result<(u64, Impact, bool), DocError> {
        Self::sheet(doc)?;
        let _one = doc.editing.lock().await;
        let impact = self.worker.request(Request::SheetRecalc { handle: doc.handle, circular_only }).await.map_err(worker_error)?;
        Ok((doc.info().revision, impact, doc.dirty()))
    }

    /// Writes the working copy to its file, or to `to` (save as). Over a file that changed on
    /// disk since it was opened only with `force`.
    pub async fn save(&self, doc: &Doc, to: Option<&Path>, force: bool) -> Result<(DocInfo, Written), DocError> {
        self.save_at(doc, to, force, None).await
    }

    pub async fn save_at(&self, doc: &Doc, to: Option<&Path>, force: bool, expected: Option<u64>) -> Result<(DocInfo, Written), DocError> {
        self.save_checked(doc,to,force,expected,None).await
    }

    pub async fn save_checked(&self, doc: &Doc, to: Option<&Path>, force: bool, expected: Option<u64>, check: crate::deck::SaveCheck) -> Result<(DocInfo, Written), DocError> {
        Self::sheet(doc)?;
        if doc.kind.read_only() {
            return Err(DocError::Refused("a legacy .xls is read only here: save it as .xlsx in your spreadsheet app".into()));
        }
        let _one = doc.editing.lock().await;
        doc.check_revision(expected)?;
        let target = to.map(Path::to_path_buf).unwrap_or_else(|| doc.path.clone());
        let ext = doc.kind.ext();
        crate::deck::check_candidate(&doc.current(),check).await.map_err(DocError::Refused)?;
        if target.extension().and_then(|e| e.to_str()).is_none_or(|e| !e.eq_ignore_ascii_case(ext)) {
            return Err(DocError::Refused(format!("save as .{ext}; converting spreadsheet formats is not supported")));
        }
        let in_place = target == doc.path;
        if in_place && !force {
            let text = std::fs::read_to_string(doc.dir.join("meta.json"))?;
            let meta: Meta = serde_json::from_str(&text).map_err(std::io::Error::other)?;
            let disk = std::fs::metadata(&doc.path);
            let same = disk.as_ref().is_ok_and(|d| d.len() == meta.size && modified_ms(d) == meta.modified_ms);
            if !same || !same_contents(&doc.path, &doc.dir.join(format!("base.{ext}")))? {
                return Err(DocError::Conflict(doc.path.display().to_string()));
            }
        }
        // In place, the file already holds the state last saved, when that is still in the
        // history; anywhere else (or if not), it holds the file as opened.
        let written = {
            let h = doc.history.lock();
            let from = if in_place { h.saved.filter(|&n| n <= h.applied).unwrap_or(0) } else { 0 };
            let since = &h.revisions[from..h.applied];
            Written { reshaped: since.iter().filter(|r| r.structure.is_some()).count(), ..Written::of(since.iter().flat_map(|r| r.ops.iter())) }
        };
        // Never half written; the original's permissions carry over to the new file.
        atomic::copy(&doc.current(), &target)?;
        if in_place {
            atomic::copy(&doc.current(), &doc.dir.join(format!("base.{ext}")))?;
            let m = std::fs::metadata(&doc.path)?;
            let stamp = Meta { path: doc.path.clone(), size: m.len(), modified_ms: modified_ms(&m) };
            atomic::write(&doc.dir.join("meta.json"), &serde_json::to_vec_pretty(&stamp).map_err(std::io::Error::other)?)?;
            let mut h = doc.history.lock();
            h.saved = Some(h.applied);
            doc.info.lock().dirty = false;
        }
        self.changed(doc);
        Ok((doc.info(), written))
    }
}

#[derive(Clone, Copy)]
enum Step {
    Undo,
    Redo,
}

impl Step {
    fn name(self) -> &'static str {
        match self {
            Step::Undo => "undo",
            Step::Redo => "redo",
        }
    }
}

fn worker_error(e: WorkerError) -> DocError {
    match e {
        WorkerError::Failed(m) if m.starts_with(REFUSED) => DocError::Refused(m[REFUSED.len()..].to_string()),
        WorkerError::Failed(m) => DocError::NotEditable(m),
        e => DocError::Worker(e),
    }
}

fn now_ms() -> u128 {
    std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map(|d| d.as_millis()).unwrap_or(0)
}

// Compare large workbooks without loading two additional copies into memory.
fn same_contents(a: &Path, b: &Path) -> std::io::Result<bool> {
    use std::io::Read;
    let mut a = std::fs::File::open(a)?;
    let mut b = std::fs::File::open(b)?;
    let mut left = a.metadata()?.len();
    if left != b.metadata()?.len() {
        return Ok(false);
    }
    let mut x = [0; 16384];
    let mut y = [0; 16384];
    while left > 0 {
        let n = left.min(x.len() as u64) as usize;
        a.read_exact(&mut x[..n])?;
        b.read_exact(&mut y[..n])?;
        if x[..n] != y[..n] {
            return Ok(false);
        }
        left -= n as u64;
    }
    Ok(true)
}

fn modified_ms(meta: &std::fs::Metadata) -> u128 {
    meta.modified().ok().and_then(|t| t.duration_since(std::time::UNIX_EPOCH).ok()).map(|d| d.as_millis()).unwrap_or(0)
}

/// About 80 characters of `text` around the first loose match of `query`.
fn context(text: &str, query: &str) -> String {
    let chars: Vec<char> = text.chars().collect();
    let folded = layout::fold(chars.iter().copied().enumerate());
    let needle: Vec<char> = layout::fold(query.chars().enumerate()).into_iter().map(|(_, c)| c).collect();
    if needle.is_empty() {
        return String::new();
    }
    let at = (0..folded.len().saturating_sub(needle.len() - 1).max(1))
        .find(|&i| folded.len() >= i + needle.len() && folded[i..i + needle.len()].iter().map(|(_, c)| *c).eq(needle.iter().copied()))
        .map(|i| folded[i].0)
        .unwrap_or(0);
    let start = at.saturating_sub(40);
    let end = (at + 40 + query.chars().count()).min(chars.len());
    let mut out: String = chars[start..end].iter().collect();
    if start > 0 {
        out.insert(0, '…');
    }
    if end < chars.len() {
        out.push('…');
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;
    use her_protocol::doc::CellInput;

    #[test]
    fn written_counts_what_the_edits_leave() {
        let value = |c: &str| SheetOp::SetValue { sheet: "S".into(), cell: c.into(), value: CellInput::Number(1.0) };
        let formula = |c: &str| SheetOp::SetFormula { sheet: "S".into(), cell: c.into(), formula: "=A1".into() };
        let ops = [
            value("B1"),
            formula("b1"), // the same cell, now a formula
            formula("C1"),
            value("D5"),
            SheetOp::Clear { sheet: "S".into(), range: "D1:D9".into() }, // takes D5 back
            value("E1"),
        ];
        assert_eq!(Written::of(ops.iter()), Written { formulas: 2, values: 1, cleared: 1, reshaped: 0 });
        assert_eq!(Written::of([].iter()), Written::default());
    }
}

#[cfg(test)]
mod formula_checks {
    use super::*;
    #[test]
    fn only_report_formulas_actually_removed_by_the_batch() {
        let original = SheetOp::SetFormula { sheet: "Inputs".into(), cell: "C2".into(), formula: "=2*A2".into() };
        let clear = SheetOp::Clear { sheet: "Inputs".into(), range: "B1:D5".into() };
        let undo = std::slice::from_ref(&original);
        assert!(removed_formulas(undo, &[clear.clone(), original.clone()]).is_empty());
        assert_eq!(removed_formulas(undo, &[original.clone(), clear]), ["Inputs!C2"]);
    }
}
