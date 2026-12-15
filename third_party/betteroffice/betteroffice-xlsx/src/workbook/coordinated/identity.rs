//! Coordinated rooms issue sheet keys once. The sidecar travels with the
//! workspace baseline, never as a private part in the user's OOXML package.
use super::*;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct ObjectKeys {
    /// Namespace of this baseline lineage. The application also scopes by document ID.
    pub workbook: [u8; 32],
    /// In current sheet order.
    pub sheets: Vec<u64>,
    /// In sheet order, then frame order. Two frames can share one chart part.
    pub charts: Vec<Vec<(u64, String)>>,
    /// In model order, scoped to their owning sheet.
    pub tables: Vec<(u64, String)>,
    pub names: Vec<(Option<u64>, String)>,
}

#[derive(Clone, Serialize, Deserialize)]
pub(super) struct Identity {
    workbook: [u8; 32],
    pub(super) sheets: Vec<u64>,
    next: u64,
}

fn invalid() -> Error {
    Error::CollaborativeState("invalid or mismatched workspace identity".into())
}

impl Identity {
    pub(super) fn new(bytes: &[u8], book: &Workbook) -> Self {
        let next = book.sheet_count() as u64;
        Self {
            workbook: Sha256::digest(bytes).into(),
            sheets: (0..next).collect(),
            next,
        }
    }

    pub(super) fn advance(&mut self, ops: &[Op]) -> Result<()> {
        for op in ops {
            match *op {
                Op::AddSheet { index, .. } => {
                    self.sheets.insert(index.min(self.sheets.len()), self.next);
                    self.next = self.next.checked_add(1).ok_or_else(invalid)?;
                }
                Op::RemoveSheet { index } if index < self.sheets.len() => {
                    self.sheets.remove(index);
                }
                Op::MoveSheet { from, to }
                    if from < self.sheets.len() && to < self.sheets.len() =>
                {
                    let id = self.sheets.remove(from);
                    self.sheets.insert(to, id);
                }
                Op::RemoveSheet { .. } | Op::MoveSheet { .. } => return Err(invalid()),
                _ => {}
            }
        }
        Ok(())
    }

    fn keys(&self, book: &Workbook) -> Result<ObjectKeys> {
        if self.sheets.len() != book.sheet_count() {
            return Err(invalid());
        }
        let model = book.model();
        let key = |id: crate::SheetId| self.sheets.get(id.0 as usize).copied().ok_or_else(invalid);
        let charts = model
            .sheets
            .iter()
            .zip(&self.sheets)
            .map(|(s, id)| {
                s.charts
                    .iter()
                    .map(|chart| (*id, chart.frame_id()))
                    .collect()
            })
            .collect();
        let tables = model
            .tables
            .iter()
            .map(|t| Ok((key(t.sheet)?, t.name.to_ascii_lowercase())))
            .collect::<Result<_>>()?;
        let names = model
            .defined_names
            .iter()
            .map(|n| {
                Ok((
                    n.local_sheet.map(key).transpose()?,
                    n.name.to_ascii_lowercase(),
                ))
            })
            .collect::<Result<_>>()?;
        Ok(ObjectKeys {
            workbook: self.workbook,
            sheets: self.sheets.clone(),
            charts,
            tables,
            names,
        })
    }

    pub(super) fn encode(&self, baseline: &[u8]) -> Result<Vec<u8>> {
        let payload = serde_json::to_vec(self).map_err(|_| invalid())?;
        let mut bytes = Self::digest(baseline, &payload).to_vec();
        bytes.extend(payload);
        Ok(bytes)
    }

    fn digest(baseline: &[u8], payload: &[u8]) -> [u8; 32] {
        Sha256::new()
            .chain_update(b"XLSX-IDENTITY-1")
            .chain_update(Sha256::digest(baseline))
            .chain_update(payload)
            .finalize()
            .into()
    }

    fn decode(bytes: &[u8], baseline: &[u8], book: &Workbook) -> Result<Self> {
        let (digest, payload) = bytes.split_at_checked(32).ok_or_else(invalid)?;
        if digest != Self::digest(baseline, payload) {
            return Err(invalid());
        }
        let ids: Self = serde_json::from_slice(payload).map_err(|_| invalid())?;
        if ids.sheets.len() != book.sheet_count()
            || ids.sheets.iter().any(|id| *id >= ids.next)
            || ids.sheets.iter().collect::<BTreeSet<_>>().len() != ids.sheets.len()
        {
            return Err(invalid());
        }
        Ok(ids)
    }
}

impl StructureBarrier {
    /// Pass the sidecar returned by the last commit when resuming that baseline.
    /// A restarted room has a fresh epoch but retains its object identities.
    pub fn open_room(
        baseline: &[u8],
        client_id: u64,
        sidecar: Option<&[u8]>,
    ) -> Result<(Workbook, Self)> {
        let book = Workbook::open_collaborative(baseline, client_id)?;
        let identity = match sidecar {
            Some(bytes) => Identity::decode(bytes, baseline, &book)?,
            None => Identity::new(baseline, &book),
        };
        let epoch = book.collaboration_epoch()?.to_owned();
        Ok((
            book,
            Self {
                identity: Some((epoch, identity)),
                ..Self::default()
            },
        ))
    }

    /// Reopen the previous checkpoint of a committed structural change.
    pub fn restore_room(checkpoint: &[u8], sidecar: &[u8]) -> Result<(Workbook, Self)> {
        let (book, ..) = Workbook::restore_recovery_checkpoint(checkpoint)?;
        let identity = Identity::decode(sidecar, checkpoint, &book)?;
        let epoch = book.collaboration_epoch()?.to_owned();
        Ok((
            book,
            Self {
                identity: Some((epoch, identity)),
                ..Self::default()
            },
        ))
    }

    pub fn object_keys(&self, book: &Workbook) -> Result<ObjectKeys> {
        let (epoch, identity) = self.identity.as_ref().ok_or_else(invalid)?;
        if epoch != book.collaboration_epoch()? {
            return Err(invalid());
        }
        identity.keys(book)
    }
}
