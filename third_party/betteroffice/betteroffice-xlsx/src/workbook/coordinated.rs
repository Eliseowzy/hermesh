mod identity;
use super::{CalculationOptions, DocumentVersion, Error, MutationResult, Op, Result, Workbook};
use identity::Identity;
pub use identity::ObjectKeys;

impl Workbook {
    /// Host-issued room identity. Peers must echo it, not their own local nonce.
    pub fn collaboration_epoch(&self) -> Result<&str> {
        if !self.is_collaborative() {
            return Err(Error::NotCollaborative);
        }
        Ok(&self.room_epoch)
    }

    /// Reject updates from a retired room before decoding their cell addresses.
    pub fn apply_epoch_update_v1(
        &mut self,
        epoch: &str,
        update: &[u8],
        options: CalculationOptions,
    ) -> Result<MutationResult> {
        if self.collaboration_epoch()? != epoch {
            return Err(Error::CollaborativeStructureChanged);
        }
        self.apply_update_v1(update, options)
    }

    /// After draining peers, atomically start a new room from a structural batch.
    /// Returns its XLSX baseline. Reattach observers and reopen peers; undo history resets.
    pub fn restructure_collaborative(
        &mut self,
        expected: &DocumentVersion,
        ops: Vec<Op>,
        options: CalculationOptions,
    ) -> Result<Vec<u8>> {
        validate_structure(&ops)?;
        self.rebuild_collaborative(expected, |staged| staged.apply_ops(ops, options))
    }

    /// Host-only chart edits with the same barrier and reset as `restructure_collaborative`.
    pub fn edit_charts_coordinated(
        &mut self,
        expected: &DocumentVersion,
        edits: Vec<crate::ChartMutation>,
        options: CalculationOptions,
    ) -> Result<Vec<u8>> {
        self.rebuild_collaborative(expected, |staged| staged.edit_charts(edits, options))
    }

    fn rebuild_collaborative(
        &mut self,
        expected: &DocumentVersion,
        edit: impl FnOnce(&mut Workbook) -> Result<MutationResult>,
    ) -> Result<Vec<u8>> {
        let (next, bytes) = self.stage_structure(expected, edit)?;
        *self = next;
        Ok(bytes)
    }

    fn stage_structure(
        &self,
        expected: &DocumentVersion,
        edit: impl FnOnce(&mut Workbook) -> Result<MutationResult>,
    ) -> Result<(Self, Vec<u8>)> {
        self.collaboration_epoch()?;
        if &self.version() != expected {
            return Err(Error::CollaborativeStructureChanged);
        }
        if !self.pending_remote_updates.is_empty() || self.authority.has_pending_updates() {
            return Err(Error::CollaborativeState("pending remote updates".into()));
        }
        if !self.proposals().is_empty() {
            return Err(Error::CollaborativeState(
                "resolve proposals before restructuring".into(),
            ));
        }
        let mut staged = Self::open(&self.checked_baseline()?)?;
        if !edit(&mut staged)?.applied {
            return Err(Error::InvalidOperation("no structural change".into()));
        }
        let bytes = staged.checked_baseline()?;
        drop(staged);
        let next = Self::open_collaborative(&bytes, self.try_client_id()?)?;
        next.try_encode_state_vector_v1()?;
        Ok((next, bytes))
    }

    fn checked_baseline(&self) -> Result<Vec<u8>> {
        let (bytes, warnings) = self.save_with_warnings()?;
        if !warnings.is_empty() {
            return Err(Error::CollaborativeState(format!(
                "unsafe baseline: {warnings:?}"
            )));
        }
        Ok(bytes)
    }
}

fn validate_structure(ops: &[Op]) -> Result<()> {
    if ops.is_empty()
        || !ops.iter().all(|op| {
            matches!(
                op,
                Op::InsertRows { .. }
                    | Op::DeleteRows { .. }
                    | Op::InsertCols { .. }
                    | Op::DeleteCols { .. }
                    | Op::AddSheet { .. }
                    | Op::RemoveSheet { .. }
                    | Op::RenameSheet { .. }
                    | Op::MoveSheet { .. }
            )
        })
    {
        return Err(Error::InvalidOperation(
            "expected a structural batch".into(),
        ));
    }
    Ok(())
}

use std::collections::BTreeSet;
use std::time::Duration;

pub enum CoordinatedChange {
    Structure(Vec<Op>),
    Charts(Vec<crate::ChartMutation>),
}

#[derive(Debug)]
pub enum CoordinationError {
    Busy,
    Stale,
    TimedOut,
    WaitingForPeers,
    UnknownPeer,
    Engine(Error),
}

impl From<Error> for CoordinationError {
    fn from(error: Error) -> Self {
        Self::Engine(error)
    }
}

/// Store both buffers atomically before publishing the new room.
pub struct StructureCommit {
    pub request_id: String,
    pub epoch: String,
    pub previous_checkpoint: Vec<u8>,
    /// Persist atomically with baseline. Previous keys bind the undo checkpoint.
    pub identity: Vec<u8>,
    pub previous_identity: Vec<u8>,
    pub baseline: Vec<u8>,
}

struct Pending {
    request_id: String,
    epoch: String,
    version: DocumentVersion,
    deadline: Duration,
    writers: BTreeSet<u64>,
    change: CoordinatedChange,
}

/// One per workbook. Times are from the host's monotonic clock.
#[derive(Default)]
pub struct StructureBarrier {
    identity: Option<(String, Identity)>,
    pending: Option<Pending>,
    committed: Option<(String, String)>,
}

impl StructureBarrier {
    pub fn committed_epoch(&self, request_id: &str) -> Option<&str> {
        self.committed
            .as_ref()
            .filter(|(id, _)| id == request_id)
            .map(|(_, e)| e.as_str())
    }

    pub fn prepare(
        &mut self,
        book: &Workbook,
        request_id: &str,
        expected: &DocumentVersion,
        writers: impl IntoIterator<Item = u64>,
        change: CoordinatedChange,
        now: Duration,
    ) -> std::result::Result<(), CoordinationError> {
        if self.pending.as_ref().is_some_and(|p| now < p.deadline) {
            return Err(CoordinationError::Busy);
        }
        if request_id.is_empty()
            || self.committed_epoch(request_id).is_some()
            || &book.version() != expected
        {
            return Err(CoordinationError::Stale);
        }
        if let CoordinatedChange::Structure(ops) = &change {
            validate_structure(ops)?;
        }
        self.pending = Some(Pending {
            request_id: request_id.into(),
            epoch: book.collaboration_epoch()?.to_owned(),
            version: expected.clone(),
            deadline: now.saturating_add(Duration::from_secs(10)),
            writers: writers.into_iter().collect(),
            change,
        });
        Ok(())
    }

    fn transaction(
        &mut self,
        id: &str,
        now: Duration,
    ) -> std::result::Result<&mut Pending, CoordinationError> {
        let Some(p) = self.pending.as_ref().filter(|p| p.request_id == id) else {
            return Err(CoordinationError::Stale);
        };
        if now >= p.deadline {
            self.pending = None;
            return Err(CoordinationError::TimedOut);
        }
        self.pending.as_mut().ok_or(CoordinationError::Stale)
    }

    /// Acknowledge only after the writer's final update has been merged.
    pub fn acknowledge(
        &mut self,
        id: &str,
        writer: u64,
        now: Duration,
    ) -> std::result::Result<(), CoordinationError> {
        if !self.transaction(id, now)?.writers.remove(&writer) {
            return Err(CoordinationError::UnknownPeer);
        }
        Ok(())
    }

    pub fn cancel(&mut self, id: &str) -> bool {
        self.pending.take_if(|p| p.request_id == id).is_some()
    }

    /// A revision change during drain requires revalidation and a fresh request.
    pub fn commit(
        &mut self,
        book: &mut Workbook,
        id: &str,
        now: Duration,
        options: CalculationOptions,
        persist: impl FnOnce(&StructureCommit) -> Result<()>,
    ) -> std::result::Result<(), CoordinationError> {
        if self.committed_epoch(id) == Some(book.collaboration_epoch()?) {
            return Ok(());
        }
        if !self.transaction(id, now)?.writers.is_empty() {
            return Err(CoordinationError::WaitingForPeers);
        }
        let p = self.pending.take().ok_or(CoordinationError::Stale)?;
        if p.epoch != book.collaboration_epoch()? || p.version != book.version() {
            return Err(CoordinationError::Stale);
        }
        let mut identity = match &self.identity {
            Some((epoch, ids)) if *epoch == p.epoch => ids.clone(),
            Some(_) => return Err(CoordinationError::Stale),
            None => Identity::new(&book.checked_baseline()?, book),
        };
        let previous_checkpoint = book.recovery_checkpoint(0, Some(options))?;
        let previous_identity = identity.encode(&previous_checkpoint)?;
        if let CoordinatedChange::Structure(ops) = &p.change {
            identity.advance(ops)?;
        }
        let (candidate, baseline) = book.stage_structure(&p.version, |staged| match p.change {
            CoordinatedChange::Structure(ops) => staged.apply_ops(ops, options),
            CoordinatedChange::Charts(edits) => staged.edit_charts(edits, options),
        })?;
        if identity.sheets.len() != candidate.sheet_count() {
            return Err(CoordinationError::Stale);
        }
        let commit = StructureCommit {
            identity: identity.encode(&baseline)?,
            previous_identity,
            request_id: p.request_id,
            epoch: candidate.collaboration_epoch()?.to_owned(),
            previous_checkpoint,
            baseline,
        };
        persist(&commit)?;
        self.identity = Some((commit.epoch.clone(), identity));
        self.committed = Some((commit.request_id, commit.epoch));
        *book = candidate;
        Ok(())
    }
}
