//! A branch always refers to a prefix of the current history. A save moves the
//! file baseline only. Undo, redo and external replacement retire the prefix.
use super::*;
use her_protocol::doc::{CellInput, XlsxEdit};
use uuid::Uuid;

#[derive(Clone, Debug, Serialize, Deserialize)]
pub(super) struct Baseline {
    digest: String,
    start: u64,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub(super) struct Merge {
    branch: XlsxBranch,
    pub(super) conflicts: Vec<XlsxConflict>,
    pub(super) after: String,
    // Older logs can always fall back to the original offline source.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    digest: Option<String>,
}

impl Baseline {
    pub(super) fn token(&self, doc: &Doc) -> String {
        format!("v1:{}:{}:{}", doc.id, self.start, self.digest)
    }

    /// The editing lock pins current.xlsx. Do not hold the history mutex or
    /// allocate another workbook-sized buffer while hashing a large file.
    pub(super) async fn capture(doc: &Doc, start: u64) -> Result<Self, DocError> {
        let mut copy = Rollback::new(doc)?;
        let digest = atomic::file_hash(&copy.path).await?;
        std::fs::rename(&copy.path, doc.dir.join("snapshot-offline.xlsx"))?;
        copy.keep = true;
        Ok(Self { digest, start })
    }
}

impl Revision {
    fn replay(&self, position: u64) -> Result<XlsxBranch, DocError> {
        if let Some(merge) = &self.merge {
            return Ok(merge.branch.clone());
        }
        let mut edits = Vec::new();
        if let Some(change) = &self.structure {
            edits.push(XlsxEdit::Structure {
                change: change.clone(),
            });
        }
        for op in &self.ops {
            let (sheet, cell, input) = match op {
                SheetOp::SetFormula {
                    sheet,
                    cell,
                    formula,
                } => (
                    sheet,
                    cell,
                    format!("={}", formula.trim().trim_start_matches('=')),
                ),
                SheetOp::SetValue { sheet, cell, value } => (
                    sheet,
                    cell,
                    match value {
                        CellInput::Text(t) => format!("'{}", crate::sheet::clean_text(t)),
                        CellInput::Number(n) => n.to_string(),
                        CellInput::Bool(b) => if *b { "TRUE" } else { "FALSE" }.into(),
                    },
                ),
                SheetOp::Clear { sheet, range } => {
                    let rect = her_sheet::cellref::Rect::parse(range)
                        .ok_or_else(|| DocError::Refused("invalid clear range".into()))?;
                    for row in rect.first.row..=rect.last.row {
                        for col in rect.first.col..=rect.last.col {
                            if edits.len() >= 10000 {
                                return Err(DocError::Refused(
                                    "offline clear exceeds 10000 cells".into(),
                                ));
                            }
                            edits.push(XlsxEdit::Input {
                                sheet: sheet.clone(),
                                cell: her_sheet::cellref::CellRef::new(row, col).to_string(),
                                input: String::new(),
                            });
                        }
                    }
                    continue;
                }
            };
            edits.push(XlsxEdit::Input {
                sheet: sheet.clone(),
                cell: cell.clone(),
                input,
            });
        }
        // The empty batch ID is reserved for serial Host changes (including AI).
        Ok(XlsxBranch {
            batch_id: String::new(),
            offline_base: String::new(),
            base_revision: position,
            edits,
        })
    }
}

impl DocStore {
    pub async fn merge_branch(
        &self,
        doc: &Doc,
        session: &str,
        branch: XlsxBranch,
    ) -> Result<XlsxMerged, DocError> {
        if doc.kind != DocKind::Xlsx
            || !doc.info().save_in_place
            || Uuid::parse_str(&branch.batch_id).is_err()
            || branch.edits.is_empty()
            || branch.edits.len() > 10000
        {
            return Err(DocError::Refused(
                "expected an editable XLSX and a nonempty offline batch with a UUID".into(),
            ));
        }
        let _one = doc.editing.lock().await;
        let now = doc.info().revision;
        let (source, digest, batches) = {
            let h = doc.history.lock();
            let stale = || {
                DocError::Refused(
                    "offline baseline retired; keep this branch as a separate draft".into(),
                )
            };
            let baseline = h.offline.as_ref().ok_or_else(stale)?;
            if baseline.token(doc) != branch.offline_base
                || !(baseline.start..=now).contains(&branch.base_revision)
            {
                return Err(stale());
            }
            let index = h
                .applied
                .checked_sub((now - baseline.start) as usize)
                .ok_or_else(stale)?;
            let history = &h.revisions[index..h.applied];
            // Deduplicate against the full journal, even when a retry predates the
            // checkpoint or the replay budget has been reached.
            for r in history.iter().rev() {
                if let Some(m) = &r.merge
                    && m.branch.batch_id == branch.batch_id
                {
                    if m.branch != branch || r.session != session {
                        return Err(DocError::Refused("offline batch ID already used".into()));
                    }
                    return Ok(XlsxMerged {
                        revision: now,
                        conflicts: m.conflicts.clone(),
                    });
                }
            }
            // A snapshot can replace a prefix only when every subsequent writer
            // (including the incoming one) observed it. An older offline branch
            // automatically moves the frontier back, without losing undo history.
            let mut start = baseline.start;
            let mut source = doc.dir.join("snapshot-offline.xlsx");
            let mut digest = baseline.digest.clone();
            let mut frontier = branch.base_revision;
            for (i, r) in history.iter().enumerate().rev() {
                let Some(m) = &r.merge else { continue };
                let revision = baseline.start + i as u64 + 1;
                if revision <= frontier
                    && m.conflicts.is_empty()
                    && let Some(hash) = &m.digest
                {
                    source = doc.dir.join(&m.after);
                    digest = hash.clone();
                    start = revision;
                    break;
                }
                frontier = frontier.min(m.branch.base_revision);
            }
            let mut batches = Vec::new();
            let mut edits = branch.edits.len();
            let mut branches = 1;
            for (i, r) in history[(start - baseline.start) as usize..]
                .iter()
                .enumerate()
            {
                let prior = r.replay(start + i as u64)?;
                edits += prior.edits.len();
                branches += usize::from(!prior.batch_id.is_empty());
                if edits > 50000 || branches > 256 {
                    return Err(DocError::Refused(
                        "offline history exceeds replay budget; keep the local draft".into(),
                    ));
                }
                batches.push(prior);
            }
            batches.push(branch.clone());
            for batch in &mut batches {
                batch.base_revision = batch.base_revision.checked_sub(start).ok_or_else(stale)?;
            }
            (source, digest, batches)
        };
        let key = Uuid::new_v4().simple();
        let snapshot = format!("snapshot-{key}.xlsx");
        let after = format!("snapshot-{key}-merged.xlsx");
        let mut before = Rollback {
            path: doc.dir.join(&snapshot),
            keep: false,
        };
        let mut candidate = Rollback {
            path: doc.dir.join(&after),
            keep: false,
        };
        std::fs::hard_link(doc.current(), &before.path)
            .or_else(|_| atomic::copy(&doc.current(), &before.path))?;
        let request = Request::SheetMerge {
            handle: doc.handle,
            source,
            digest,
            batches,
            after: candidate.path.clone(),
        };
        let conflicts: Vec<XlsxConflict> =
            self.worker.request(request).await.map_err(worker_error)?;
        let digest = Some(atomic::file_hash(&candidate.path).await?);
        if let Err(e) = self.restore(doc, candidate.path.clone()).await {
            self.rollback(doc, before).await?;
            return Err(e);
        }
        let merge = Merge {
            branch,
            digest,
            conflicts: conflicts.clone(),
            after,
        };
        let edit = Revision {
            ops: Vec::new(),
            undo: Vec::new(),
            structure: None,
            snapshot: Some(snapshot),
            merge: Some(merge),
            session: session.to_owned(),
            at_ms: now_ms(),
        };
        match self.record(doc, Some(edit)) {
            Ok((revision, _)) => {
                before.keep = true;
                candidate.keep = true;
                self.changed(doc);
                Ok(XlsxMerged {
                    revision,
                    conflicts,
                })
            }
            Err(e) => {
                self.rollback(doc, before).await?;
                Err(e)
            }
        }
    }
}
