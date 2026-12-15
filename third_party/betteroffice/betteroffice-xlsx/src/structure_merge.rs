//! Offline workbook edits against one immutable XLSX baseline.
//! This journal has its own wire format. Never feed it to a Yrs room.

mod sheets;
pub use sheets::SheetKey;
use sheets::Sheets;

use std::collections::{BTreeMap, BTreeSet};

use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};

use crate::{
    CalculationOptions, CellInput, CellRef, Error, MAX_COLLABORATION_BYTES, MAX_COLS, MAX_ROWS, Op,
    Result, SheetId, Workbook,
};

#[derive(Clone, Copy, Debug, Eq, PartialEq, Ord, PartialOrd, Serialize, Deserialize)]
pub struct Id {
    pub actor: u64,
    pub sequence: u32,
}

#[derive(Clone, Copy, Debug, Eq, PartialEq, Ord, PartialOrd, Serialize, Deserialize)]
pub enum Axis {
    Row,
    Column,
}

impl Axis {
    fn limit(self) -> u32 {
        match self {
            Self::Row => MAX_ROWS,
            Self::Column => MAX_COLS,
        }
    }

    fn op(self, sheet: SheetId, insert: bool, at: u32, count: u32) -> Op {
        match (self, insert) {
            (Self::Row, true) => Op::InsertRows { sheet, at, count },
            (Self::Row, false) => Op::DeleteRows { sheet, at, count },
            (Self::Column, true) => Op::InsertCols { sheet, at, count },
            (Self::Column, false) => Op::DeleteCols { sheet, at, count },
        }
    }
}

/// Zero-based positions in the author's visible workbook.
#[derive(Clone, Debug, Eq, PartialEq, Serialize, Deserialize)]
pub enum Change {
    Insert {
        axis: Axis,
        at: u32,
        count: u32,
    },
    Delete {
        axis: Axis,
        at: u32,
        count: u32,
    },
    Input {
        at: CellRef,
        input: String,
    },
    RenameSheet {
        name: String,
    },
    AddSheet {
        name: String,
    },
    MoveSheet {
        to: u32,
    },
    DeleteSheet,
    Chart {
        frame: String,
        edit: crate::ChartEdit,
    },
    MoveChart {
        frame: String,
        dx: i32,
        dy: i32,
    },
    ResizeChart {
        frame: String,
        edges: [i32; 4],
    },
    Undo {
        sequence: u32,
    },
}

#[derive(Clone, Debug, Default, Eq, PartialEq, Serialize, Deserialize)]
pub struct StateVector(BTreeMap<u64, u32>);

impl StateVector {
    fn contains(&self, id: Id) -> bool {
        self.0.get(&id.actor).is_some_and(|&n| n >= id.sequence)
    }

    fn covers(&self, deps: &Self) -> bool {
        deps.0
            .iter()
            .all(|(&actor, &sequence)| self.contains(Id { actor, sequence }))
    }
}

#[derive(Clone, Debug, Eq, PartialEq, Serialize, Deserialize)]
struct Record {
    id: Id,
    seen: StateVector,
    sheet: SheetId,
    change: Change,
}

#[derive(Serialize, Deserialize)]
struct Update {
    version: u8,
    source: [u8; 32],
    calculation: CalculationOptions,
    records: Vec<Record>,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord, Serialize)]
pub struct Track {
    pub insertion: Option<Id>,
    pub offset: u32,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord, Serialize)]
pub struct Target {
    pub sheet: SheetId,
    pub inserted_sheet: Option<Id>,
    pub row: Track,
    pub column: Track,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize)]
pub enum Reason {
    Deleted(Id),
    Overwritten(Id),
    UnrewritableFormula,
    LastSheet,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize)]
pub struct Conflict {
    pub target: Target,
    pub author: Id,
    pub seen: StateVector,
    pub input: String,
    pub reason: Reason,
}

#[derive(Clone)]
struct Span {
    first: Track,
    len: u32,
    removed: BTreeMap<Id, Option<Id>>,
}

impl Span {
    fn visible(&self, seen: &StateVector) -> bool {
        self.first.insertion.is_none_or(|id| seen.contains(id))
            && !self
                .removed
                .iter()
                .any(|(&id, undo)| seen.contains(id) && !undo.is_some_and(|u| seen.contains(u)))
    }

    fn deleted_by(&self) -> Option<Id> {
        self.removed
            .iter()
            .find_map(|(&id, undo)| undo.is_none().then_some(id))
    }
}

/// The implicit blank tail supplies fresh identities when deletions expose more of the grid.
struct Tracks(Vec<Span>);

impl Default for Tracks {
    fn default() -> Self {
        Self(vec![Span {
            first: Track {
                insertion: None,
                offset: 0,
            },
            len: u32::MAX,
            removed: BTreeMap::new(),
        }])
    }
}

impl Tracks {
    fn locate(&self, seen: &StateVector, mut at: u32) -> Result<(usize, u32)> {
        for (i, run) in self.0.iter().enumerate() {
            if run.visible(seen) {
                if at < run.len {
                    return Ok((i, at));
                }
                at -= run.len;
            }
        }
        Err(invalid("track identity space exhausted"))
    }

    fn split(&mut self, seen: &StateVector, at: u32) -> Result<usize> {
        let (i, offset) = self.locate(seen, at)?;
        if offset == 0 {
            return Ok(i);
        }
        let mut right = self.0[i].clone();
        right.first.offset += offset;
        right.len -= offset;
        self.0[i].len = offset;
        self.0.insert(i + 1, right);
        Ok(i + 1)
    }

    fn resolve(&self, seen: &StateVector, at: u32) -> Result<Track> {
        let (i, offset) = self.locate(seen, at)?;
        let mut track = self.0[i].first;
        track.offset += offset;
        Ok(track)
    }

    fn position(&self, track: Track, limit: u32) -> Result<std::result::Result<u32, Id>> {
        let mut rank = 0_u64;
        for span in &self.0 {
            if span.first.insertion == track.insertion
                && let Some(delta) = track.offset.checked_sub(span.first.offset)
                && delta < span.len
            {
                if let Some(by) = span.deleted_by() {
                    return Ok(Err(by));
                }
                let at = rank + u64::from(delta);
                if at >= u64::from(limit) {
                    return Err(invalid("edited cell moved beyond the sheet edge"));
                }
                return Ok(Ok(at as u32));
            }
            if span.deleted_by().is_none() {
                rank += u64::from(span.len);
            }
        }
        Err(invalid("unknown track"))
    }
}

#[derive(Default)]
struct Grid(BTreeMap<(SheetId, Axis), Tracks>);

impl Grid {
    // Keep both causal views. A concurrent writer may have seen the original
    // operation but not its inverse, even when the inverse arrived first.
    fn invert(&mut self, id: Id, undo: Id) {
        for tracks in self.0.values_mut() {
            for span in &mut tracks.0 {
                if span.first.insertion == Some(id) {
                    span.removed.insert(undo, None);
                }
                if let Some(restored) = span.removed.get_mut(&id) {
                    *restored = Some(undo);
                }
            }
        }
    }

    fn apply(&mut self, r: &Record) -> Result<()> {
        let (axis, at, count) = match r.change {
            Change::Insert { axis, at, count } | Change::Delete { axis, at, count } => {
                (axis, at, count)
            }
            _ => return Ok(()),
        };
        if count == 0 || at >= axis.limit() || count > axis.limit() - at {
            return Err(invalid("invalid structural range"));
        }
        let tracks = self.0.entry((r.sheet, axis)).or_default();
        let first = tracks.split(&r.seen, at)?;
        if matches!(r.change, Change::Insert { .. }) {
            tracks.0.insert(
                first,
                Span {
                    first: Track {
                        insertion: Some(r.id),
                        offset: 0,
                    },
                    len: count,
                    removed: BTreeMap::new(),
                },
            );
        } else {
            let end = tracks.split(&r.seen, at + count)?;
            for span in &mut tracks.0[first..end] {
                if span.visible(&r.seen) {
                    span.removed.insert(r.id, None);
                }
            }
        }
        Ok(())
    }

    fn target(&self, seen: &StateVector, sheet: SheetId, at: CellRef) -> Result<Target> {
        let track = |axis: Axis, index| {
            if index >= axis.limit() {
                return Err(invalid("cell outside sheet"));
            }
            match self.0.get(&(sheet, axis)) {
                Some(tracks) => tracks.resolve(seen, index),
                None => Ok(Track {
                    insertion: None,
                    offset: index,
                }),
            }
        };
        Ok(Target {
            sheet,
            inserted_sheet: None,
            row: track(Axis::Row, at.row)?,
            column: track(Axis::Column, at.col)?,
        })
    }

    fn position(&self, target: Target) -> Result<std::result::Result<CellRef, Id>> {
        let position = |axis: Axis, track: Track| match self.0.get(&(target.sheet, axis)) {
            Some(tracks) => tracks.position(track, axis.limit()),
            None => Ok(Ok(track.offset)),
        };
        Ok(
            match (
                position(Axis::Row, target.row)?,
                position(Axis::Column, target.column)?,
            ) {
                (Ok(row), Ok(col)) => Ok(CellRef::new(row, col)),
                (Err(by), _) | (_, Err(by)) => Err(by),
            },
        )
    }

    /// Sparse edit script from an author's view to the merged grid.
    fn difference(&self, seen: &StateVector) -> Vec<Op> {
        let mut ops = Vec::new();
        for (&(sheet, axis), tracks) in &self.0 {
            let mut at = 0;
            for span in &tracks.0 {
                if at >= axis.limit() {
                    break;
                }
                let present = span.deleted_by().is_none();
                if span.visible(seen) != present {
                    ops.push(axis.op(sheet, present, at, span.len.min(axis.limit() - at)));
                }
                if present {
                    at = at.saturating_add(span.len);
                }
            }
        }
        ops
    }
}

fn invalid(message: &str) -> Error {
    Error::InvalidUpdate(message.into())
}

type Journal = BTreeMap<Id, Record>;

impl Target {
    fn with_key(mut self, key: SheetKey) -> Self {
        match key {
            SheetKey::Base(id) => self.sheet = id,
            SheetKey::Inserted(id) => {
                self.sheet = SheetId(0);
                self.inserted_sheet = Some(id);
            }
        }
        self
    }
}

struct Projection {
    order: Vec<SheetKey>,
    slots: Vec<SheetKey>,
    workbook: Workbook,
    grid: Grid,
    vector: StateVector,
    conflicts: Vec<Conflict>,
}

impl Projection {
    fn build(source: &[u8], journal: &Journal, options: CalculationOptions) -> Result<Self> {
        let mut workbook = Workbook::open(source)?;
        let mut vector = StateVector::default();
        let mut grid = Grid::default();
        let mut records: Vec<_> = journal.values().cloned().collect();
        records
            .sort_by_cached_key(|r| (r.seen.0.values().copied().map(u64::from).sum::<u64>(), r.id));
        let mut sheets = Sheets::new(&workbook);
        let mut withdrawn = BTreeSet::new();
        for record in &records {
            let previous = record.seen.0.get(&record.id.actor).copied().unwrap_or(0);
            if previous.checked_add(1) != Some(record.id.sequence)
                || record.seen.0.values().any(|n| *n == 0)
            {
                return Err(invalid("invalid operation sequence"));
            }
            for (&actor, &sequence) in &record.seen.0 {
                if let Some(parent) = journal.get(&Id { actor, sequence })
                    && (!record.seen.covers(&parent.seen) || parent.seen.contains(record.id))
                {
                    return Err(invalid("inconsistent causal dependencies"));
                }
            }
            if !vector.covers(&record.seen) {
                continue;
            }
            if let Change::Undo { sequence } = record.change {
                let id = Id {
                    actor: record.id.actor,
                    sequence,
                };
                if sequence == 0
                    || !record.seen.contains(id)
                    || !withdrawn.insert(id)
                    || matches!(journal[&id].change, Change::Undo { .. })
                    || records.iter().any(|r| {
                        r.id != record.id
                            && r.seen.contains(id)
                            && !r.seen.contains(record.id)
                            && (record.seen.contains(r.id)
                                || !matches!(
                                    journal[&id].change,
                                    Change::Insert { .. } | Change::Delete { .. }
                                ))
                    })
                {
                    return Err(invalid("cannot withdraw an edit with dependents"));
                }
            }
            vector.0.insert(record.id.actor, record.id.sequence);
        }
        let mut writes: BTreeMap<Target, Vec<&Record>> = BTreeMap::new();
        let mut charts = Vec::new();
        let mut object_edits = BTreeMap::<_, Vec<&Record>>::new();
        let mut removals = Vec::new();
        for record in &mut records {
            if !vector.contains(record.id)
                || (withdrawn.contains(&record.id)
                    && !matches!(record.change, Change::Insert { .. } | Change::Delete { .. }))
            {
                continue;
            }
            if let Change::Undo { sequence } = record.change {
                grid.invert(
                    Id {
                        actor: record.id.actor,
                        sequence,
                    },
                    record.id,
                );
                continue;
            }
            sheets.bind(record)?;
            // A rename and a range edit on the same series are independent.
            // Category/value references still travel as one data binding.
            let properties = match &record.change {
                Change::RenameSheet { .. } => [Some(("name", "", None)), None],
                Change::MoveSheet { .. } => [Some(("position", "", None)), None],
                Change::Chart { frame, edit } => match edit {
                    crate::ChartEdit::SetChartTitle { .. } => {
                        [Some(("chart", frame.as_str(), None)), None]
                    }
                    crate::ChartEdit::SetSeries {
                        series,
                        name,
                        categories,
                        values,
                    } => [
                        name.is_some()
                            .then_some(("series-name", frame.as_str(), Some(*series))),
                        (categories.is_some() || values.is_some()).then_some((
                            "series-data",
                            frame.as_str(),
                            Some(*series),
                        )),
                    ],
                },
                Change::DeleteSheet => {
                    removals.push(&*record);
                    [None, None]
                }
                _ => [None, None],
            };
            for property in properties.into_iter().flatten() {
                let competing = object_edits.entry((record.sheet, property)).or_default();
                competing.retain(|r| !record.seen.contains(r.id));
                competing.push(record);
            }
            match &record.change {
                Change::Input { at, .. } => {
                    let target = grid.target(&record.seen, record.sheet, *at)?;
                    let contenders = writes.entry(target).or_default();
                    contenders.retain(|r| !record.seen.contains(r.id));
                    contenders.push(record);
                }
                Change::Chart { .. } | Change::MoveChart { .. } | Change::ResizeChart { .. } => {
                    charts.push(&*record)
                }
                _ => grid.apply(record)?,
            }
        }
        let names = sheets.prepare(&mut workbook, &vector, options)?;
        let deleted = sheets.deleted(&vector);
        let operations = grid.difference(&StateVector::default());
        if !operations.is_empty() {
            workbook.apply_ops(operations, options)?;
        }
        let mut edits: BTreeMap<SheetId, Vec<CellInput>> = BTreeMap::new();
        let mut conflicts = Vec::new();
        let object_conflict = |record: &Record, reason| -> Result<Conflict> {
            Ok(Conflict {
                target: grid
                    .target(&record.seen, record.sheet, CellRef::new(0, 0))?
                    .with_key(sheets.key(record.sheet)),
                author: record.id,
                seen: record.seen.clone(),
                input: serde_json::to_string(&record.change)
                    .map_err(|_| invalid("invalid object"))?,
                reason,
            })
        };
        for r in removals {
            if !deleted.contains_key(&r.sheet) {
                conflicts.push(object_conflict(r, Reason::LastSheet)?);
            }
        }
        let mut reported = BTreeSet::new();
        for competing in object_edits.values() {
            let (winner, others) = competing.split_last().unwrap();
            if let Some(by) = deleted.get(&winner.sheet) {
                for r in competing {
                    if !matches!(r.change, Change::Chart { .. }) && !journal[by].seen.contains(r.id)
                    {
                        conflicts.push(object_conflict(r, Reason::Deleted(*by))?);
                    }
                }
            } else {
                for r in others {
                    if reported.insert((r.id, winner.id)) {
                        conflicts.push(object_conflict(r, Reason::Overwritten(winner.id))?);
                    }
                }
            }
        }
        for (target, contenders) in writes {
            let position = match deleted.get(&target.sheet) {
                Some(by) => Err(*by),
                None => grid.position(target)?,
            };
            let target = target.with_key(sheets.key(target.sheet));
            let winner = contenders.last().unwrap().id;
            for record in contenders {
                let Change::Input { input, .. } = &record.change else {
                    unreachable!()
                };
                let conflict = |reason| Conflict {
                    target,
                    author: record.id,
                    seen: record.seen.clone(),
                    input: input.clone(),
                    reason,
                };
                let at = match position {
                    Ok(at) => at,
                    Err(by) => {
                        if !journal[&by].seen.contains(record.id) {
                            conflicts.push(conflict(Reason::Deleted(by)));
                        }
                        continue;
                    }
                };
                if record.id != winner {
                    conflicts.push(conflict(Reason::Overwritten(winner)));
                    continue;
                }
                let input = if let Some(raw) = input.strip_prefix('=') {
                    let Some(formula) = sheets.formula(&grid, record, raw, &names) else {
                        conflicts.push(conflict(Reason::UnrewritableFormula));
                        continue;
                    };
                    format!("={formula}")
                } else {
                    input.clone()
                };
                edits
                    .entry(record.sheet)
                    .or_default()
                    .push(CellInput { cell: at, input });
            }
        }
        for (sheet, inputs) in edits {
            workbook.edit_cells(sheet, &inputs, options)?;
        }
        for record in charts {
            let conflict = |reason| object_conflict(record, reason);
            if let Some(&by) = deleted.get(&record.sheet) {
                if !journal[&by].seen.contains(record.id) {
                    conflicts.push(conflict(Reason::Deleted(by))?);
                }
                continue;
            }
            let (frame, mut edit) = match &record.change {
                Change::MoveChart { frame, dx, dy } => {
                    workbook.move_chart(record.sheet, frame, *dx as f32, *dy as f32, options)?;
                    continue;
                }
                Change::ResizeChart { frame, edges } => {
                    let [left, top, right, bottom] = edges.map(|n| n as f32);
                    workbook.resize_chart(
                        record.sheet,
                        frame,
                        crate::ChartResize {
                            left,
                            top,
                            right,
                            bottom,
                        },
                        options,
                    )?;
                    continue;
                }
                Change::Chart { frame, edit } => (frame, edit.clone()),
                _ => unreachable!(),
            };
            let chart = workbook.model().sheets[record.sheet.0 as usize]
                .charts
                .iter()
                .position(|c| c.frame_id() == *frame)
                .ok_or_else(|| invalid("unknown chart frame"))?;
            if let crate::ChartEdit::SetSeries {
                name,
                categories,
                values,
                ..
            } = &mut edit
            {
                let reference = match name {
                    Some(crate::ChartSeriesName::Reference { reference }) => Some(reference),
                    _ => None,
                };
                let mut valid = true;
                for text in [reference, categories.as_mut(), values.as_mut()]
                    .into_iter()
                    .flatten()
                {
                    if let Some(mapped) = sheets.formula(&grid, record, text, &names) {
                        *text = mapped;
                    } else {
                        valid = false;
                    }
                }
                if !valid {
                    conflicts.push(conflict(Reason::UnrewritableFormula)?);
                    continue;
                }
            }
            workbook.edit_charts(
                vec![crate::ChartMutation {
                    sheet: record.sheet,
                    chart,
                    edit,
                }],
                options,
            )?;
        }
        let slots = sheets.keys.clone();
        let order = sheets.finish(&mut workbook, &vector, options)?;
        Ok(Self {
            order,
            slots,
            workbook,
            grid,
            vector,
            conflicts,
        })
    }
}

/// A writer's sequential edits against a prefix of a durable commit log.
/// Concurrent branches must use distinct actor IDs.
pub struct Branch {
    pub actor: u64,
    pub observed: usize,
    pub edits: Vec<(SheetId, Change)>,
}

/// A compact room boundary. Persist the previous source and journal separately
/// until every participating device has installed this checkpoint.
#[derive(Serialize, Deserialize)]
pub struct Checkpoint {
    bytes: Vec<u8>,
    parent: [u8; 32],
    frontier: StateVector,
    calculation: CalculationOptions,
    digest: [u8; 32],
}

impl Checkpoint {
    pub fn source(&self) -> &[u8] {
        &self.bytes
    }

    fn fingerprint(&self) -> Result<[u8; 32]> {
        let mut hash = Sha256::new();
        hash.update(b"betteroffice-xlsx-checkpoint-v1");
        hash.update(self.parent);
        hash.update(
            serde_json::to_vec(&(&self.frontier, self.calculation))
                .map_err(|_| invalid("invalid checkpoint"))?,
        );
        hash.update(&self.bytes);
        Ok(hash.finalize().into())
    }

    pub fn open(&self, actor: u64) -> Result<Replica> {
        if self.fingerprint()? != self.digest {
            return Err(invalid("damaged checkpoint"));
        }
        let mut peer = Replica::open(&self.bytes, actor, self.calculation)?;
        peer.hash = self.digest;
        Ok(peer)
    }
}

/// An offline journal for one immutable baseline. Each writer needs a unique actor ID.
pub struct Replica {
    source: Vec<u8>,
    hash: [u8; 32],
    options: CalculationOptions,
    actor: u64,
    journal: Journal,
    view: Projection,
}

impl Replica {
    pub fn open(source: &[u8], actor: u64, options: CalculationOptions) -> Result<Self> {
        if options.now_serial.is_some_and(|n| !n.is_finite()) {
            return Err(invalid("non-finite calculation date"));
        }
        let journal = Journal::new();
        Ok(Self {
            source: source.to_vec(),
            hash: Sha256::digest(source).into(),
            actor,
            options,
            view: Projection::build(source, &journal, options)?,
            journal,
        })
    }

    /// Create a new room without mutating this replica. The caller supplies one
    /// acknowledgment per member after pausing writes, including offline writers.
    pub fn checkpoint(&self, acknowledgments: &[StateVector]) -> Result<Checkpoint> {
        if acknowledgments.is_empty()
            || acknowledgments.iter().any(|v| v != self.state_vector())
            || self
                .journal
                .keys()
                .any(|id| !self.state_vector().contains(*id))
            || !self.conflicts().is_empty()
        {
            return Err(invalid("unsettled edits prevent compaction"));
        }
        let (bytes, warnings) = self.workbook().save_with_warnings()?;
        if !warnings.is_empty() {
            return Err(invalid("unsafe checkpoint save"));
        }
        let mut checkpoint = Checkpoint {
            bytes,
            parent: self.hash,
            frontier: self.state_vector().clone(),
            calculation: self.options,
            digest: [0; 32],
        };
        checkpoint.digest = checkpoint.fingerprint()?;
        checkpoint.open(self.actor)?;
        Ok(checkpoint)
    }

    /// Project a log in one pass without reopening and recalculating after each edit.
    pub fn replay(&mut self, branches: Vec<Branch>) -> Result<()> {
        self.replay_named(branches, &[])
    }

    /// Resolve optional sheet names in each writer's causal view before projecting.
    /// Entries follow the flattened branch order. None keeps the numeric index.
    pub fn replay_named(&mut self, branches: Vec<Branch>, names: &[Option<String>]) -> Result<()> {
        if !self.journal.is_empty() {
            return Err(invalid("replay requires an empty replica"));
        }
        let mut heads = vec![StateVector::default()];
        let mut records = Vec::new();
        for branch in branches {
            let mut seen = heads
                .get(branch.observed)
                .ok_or_else(|| invalid("missing branch base"))?
                .clone();
            let mut head = heads.last().unwrap().clone();
            let mut sequence = seen.0.get(&branch.actor).copied().unwrap_or_default();
            if head.0.get(&branch.actor).copied().unwrap_or_default() != sequence {
                return Err(Error::ClientIdConflict(branch.actor));
            }
            for (sheet, change) in branch.edits {
                sequence = sequence
                    .checked_add(1)
                    .ok_or_else(|| invalid("operation counter exhausted"))?;
                let id = Id {
                    actor: branch.actor,
                    sequence,
                };
                records.push(Record {
                    id,
                    seen: seen.clone(),
                    sheet,
                    change,
                });
                seen.0.insert(id.actor, sequence);
                head.0.insert(id.actor, sequence);
            }
            heads.push(head);
        }
        if !names.is_empty() {
            if names.len() != records.len() {
                return Err(invalid("missing sheet selectors"));
            }
            let mut sheets = Sheets::new(self.workbook());
            let mut ordered: Vec<_> = records.iter_mut().zip(names).collect();
            ordered.sort_by_cached_key(|(r, _)| {
                (r.seen.0.values().copied().map(u64::from).sum::<u64>(), r.id)
            });
            for (r, name) in ordered {
                if let Some(name) = name {
                    r.sheet = sheets.index(&r.seen, name)?;
                }
                if matches!(r.change, Change::Undo { .. }) {
                    return Err(invalid("named replay cannot contain undo"));
                }
                if matches!(
                    r.change,
                    Change::AddSheet { .. }
                        | Change::DeleteSheet
                        | Change::MoveSheet { .. }
                        | Change::RenameSheet { .. }
                ) {
                    sheets.bind(&mut r.clone())?;
                }
            }
        }
        self.incorporate(records)
    }

    pub fn workbook(&self) -> &Workbook {
        &self.view.workbook
    }

    pub fn state_vector(&self) -> &StateVector {
        &self.view.vector
    }

    pub fn conflicts(&self) -> &[Conflict] {
        &self.view.conflicts
    }

    pub fn target(&self, sheet: SheetId, at: CellRef) -> Result<Target> {
        if sheet.0 as usize >= self.workbook().sheet_count() {
            return Err(Error::SheetOutOfRange(sheet));
        }
        let key = self.sheet_key(sheet)?;
        let index = self
            .view
            .slots
            .iter()
            .position(|s| *s == key)
            .ok_or_else(|| invalid("unknown sheet key"))?;
        Ok(self
            .view
            .grid
            .target(self.state_vector(), SheetId(index as u32), at)?
            .with_key(key))
    }

    pub fn sheet_key(&self, sheet: SheetId) -> Result<SheetKey> {
        self.view
            .order
            .get(sheet.0 as usize)
            .copied()
            .ok_or(Error::SheetOutOfRange(sheet))
    }

    pub fn edit(&mut self, sheet: SheetId, change: Change) -> Result<Id> {
        let seen = self.state_vector().clone();
        let sequence = seen
            .0
            .get(&self.actor)
            .copied()
            .unwrap_or(0)
            .checked_add(1)
            .ok_or_else(|| invalid("operation counter exhausted"))?;
        let id = Id {
            actor: self.actor,
            sequence,
        };
        self.incorporate(vec![Record {
            id,
            seen,
            sheet,
            change,
        }])?;
        Ok(id)
    }

    /// Use the empty state vector to checkpoint the journal, including buffered records.
    pub fn update_since(&self, remote: &StateVector) -> Result<Vec<u8>> {
        let update = Update {
            version: 1,
            source: self.hash,
            calculation: self.options,
            records: self
                .journal
                .values()
                .filter(|r| !remote.contains(r.id))
                .cloned()
                .collect(),
        };
        let bytes = serde_json::to_vec(&update).map_err(|e| Error::InvalidUpdate(e.to_string()))?;
        check_size(bytes.len())?;
        Ok(bytes)
    }

    /// Stages the union. Incomplete chains await their missing predecessors.
    pub fn receive(&mut self, bytes: &[u8]) -> Result<()> {
        check_size(bytes.len())?;
        let update: Update =
            serde_json::from_slice(bytes).map_err(|e| Error::InvalidUpdate(e.to_string()))?;
        if update.version != 1 || update.source != self.hash || update.calculation != self.options {
            return Err(invalid("incompatible baseline or calculation context"));
        }
        self.incorporate(update.records)
    }

    fn incorporate(&mut self, incoming: Vec<Record>) -> Result<()> {
        if incoming.iter().all(|r| self.journal.get(&r.id) == Some(r)) {
            return Ok(());
        }
        if let [record] = incoming.as_slice()
            && (record.seen == self.view.vector
                || (record.seen.0.is_empty()
                    && !self.view.vector.0.contains_key(&record.id.actor)
                    && matches!(record.change, Change::Input { .. })
                    && self.journal.values().all(|r| {
                        matches!(r.change, Change::Insert { .. } | Change::Delete { .. })
                    })))
            && !self.journal.contains_key(&record.id)
            && record.id.sequence > 0
            && record
                .seen
                .0
                .get(&record.id.actor)
                .copied()
                .unwrap_or(0)
                .checked_add(1)
                == Some(record.id.sequence)
            && self.journal.len() as u64
                == self
                    .view
                    .vector
                    .0
                    .values()
                    .map(|n| u64::from(*n))
                    .sum::<u64>()
            && self.view.conflicts.is_empty()
        {
            let applied = match &record.change {
                Change::Input { at, input } if !input.starts_with('=') => {
                    self.sheet_key(record.sheet)?;
                    let position = if record.seen == self.view.vector {
                        self.target(record.sheet, *at)?;
                        Some(*at)
                    } else {
                        // A remote input on the original grid commutes with structural
                        // edits if both target tracks survive and there are no other writes.
                        let target = self.view.grid.target(&record.seen, record.sheet, *at)?;
                        self.view.grid.position(target)?.ok()
                    };
                    if let Some(at) = position {
                        self.view
                            .workbook
                            .edit_cell(record.sheet, at, input, self.options)?;
                        true
                    } else {
                        false
                    }
                }
                Change::Insert { axis, at, count } | Change::Delete { axis, at, count }
                    if self.journal.is_empty() =>
                {
                    self.sheet_key(record.sheet)?;
                    let mut grid = Grid::default();
                    grid.apply(record)?;
                    self.view.workbook.apply_ops(
                        vec![axis.op(
                            record.sheet,
                            matches!(record.change, Change::Insert { .. }),
                            *at,
                            *count,
                        )],
                        self.options,
                    )?;
                    self.view.grid = grid;
                    true
                }
                _ => false,
            };
            if applied {
                self.view
                    .vector
                    .0
                    .insert(record.id.actor, record.id.sequence);
                self.journal.insert(record.id, record.clone());
                return Ok(());
            }
        }
        let mut next = self.journal.clone();
        for record in incoming {
            if let Some(existing) = next.get(&record.id) {
                if existing != &record {
                    return Err(Error::ClientIdConflict(record.id.actor));
                }
            } else {
                next.insert(record.id, record);
            }
        }
        if next.len() != self.journal.len() {
            let view = Projection::build(&self.source, &next, self.options)?;
            self.view = view;
            self.journal = next;
        }
        Ok(())
    }
}

fn check_size(bytes: usize) -> Result<()> {
    if bytes > MAX_COLLABORATION_BYTES {
        return Err(Error::CollaborationDataTooLarge {
            bytes,
            max: MAX_COLLABORATION_BYTES,
        });
    }
    Ok(())
}
