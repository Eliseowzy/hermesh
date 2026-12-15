//! A deck's update log and snapshot (presentation-kernel-authority §7.1).
//!
//! `updates.log` holds one record per accepted update: `len u32 | crc32 u32 | revision u64 |
//! update`, little endian, the CRC over revision and update. Each record is synced before the
//! update is acknowledged. `snapshot.yupd` holds `revision u64 | full state` and replaces the
//! records up to its revision; records at or below it, left by a compaction cut short, are
//! skipped on replay. A record cut short or corrupted ends the log there.

use her_protocol::doc::OfficeActivity;
use std::fs::File;
use std::fs::OpenOptions;
use std::io::{self, Read, Write};
use std::path::{Path, PathBuf};

pub const SOURCE: &str = "source.pptx";
/// A Word document's source, in place of [`SOURCE`]: what the worker opens it as.
pub const WORD_SOURCE: &str = "source.docx";
pub const LOG: &str = "updates.log";
pub const SNAPSHOT: &str = "snapshot.yupd";
const ACTIVITY: &str = "activity";
pub const ENGINE: &str = "engine.txt";

/// Compact once the log passes either.
const COMPACT_BYTES: u64 = 8 * 1024 * 1024;
const COMPACT_RECORDS: u64 = 2_000;
pub const UNDO_WINDOW: usize = 200;
const PENDING: &str = "next-snapshot.yupd";
const HEADER: usize = 16;

/// What a directory held when it was opened.
#[derive(Default)]
pub struct Recovered {
    pub snapshot: Option<(u64, Vec<u8>)>,
    /// Records past the snapshot, in order.
    pub records: Vec<(u64, Vec<u8>)>,
    /// Bytes dropped from a torn or corrupt tail.
    pub dropped_bytes: u64,
    /// The engine that wrote them, when it is recorded.
    pub engine: Option<String>,
}

impl Recovered {
    pub fn revision(&self) -> u64 {
        self.records.last().map(|(r, _)| *r).or(self.snapshot.as_ref().map(|(r, _)| *r)).unwrap_or(0)
    }

    pub fn is_empty(&self) -> bool {
        self.snapshot.is_none() && self.records.is_empty()
    }
}

pub struct Journal {
    dir: PathBuf,
    log: File,
    bytes: u64,
    records: u64,
    pending: Option<Pending>,
}

struct Pending {
    digest: String,
    offset: u64,
    records: u64,
}

/// Cuts the file at `path` to `len` bytes. Through a handle of its own: Windows lets one that
/// may only append change no length.
fn cut(path: &Path, len: u64) -> io::Result<()> {
    let file = OpenOptions::new().write(true).open(path)?;
    file.set_len(len)?;
    file.sync_all()
}

impl Journal {
    /// Opens the directory's log for appending, after reading what it holds.
    pub fn open(dir: &Path) -> io::Result<(Self, Recovered)> {
        let mut recovered = Recovered {
            snapshot: read_snapshot(&dir.join(SNAPSHOT))?,
            engine: std::fs::read_to_string(dir.join(ENGINE)).ok().map(|s| s.trim().to_owned()),
            ..Recovered::default()
        };
        let floor = recovered.snapshot.as_ref().map_or(0, |(r, _)| *r);
        let path = dir.join(LOG);
        let bytes = std::fs::read(&path).or_else(|e| if e.kind() == io::ErrorKind::NotFound { Ok(Vec::new()) } else { Err(e) })?;
        let (records, good) = parse(&bytes);
        recovered.dropped_bytes = (bytes.len() - good) as u64;
        let count = records.len() as u64;
        recovered.records = records.into_iter().filter(|(rev, _)| *rev > floor).collect();
        let activity = dir.join(ACTIVITY);
        if activity.exists() {
            for entry in std::fs::read_dir(activity)? {
                let entry = entry?;
                if let Some(n) = entry.file_name().to_str().and_then(|name| name.parse::<u64>().ok())
                    && n > recovered.revision() {
                    std::fs::rename(entry.path(), entry.path().with_extension("uncommitted"))?;
                }
            }
        }
        let log = OpenOptions::new().create(true).append(true).read(true).open(&path)?;
        if recovered.dropped_bytes > 0 {
            cut(&path, good as u64)?;
        }
        Ok((Self { dir: dir.to_owned(), log, bytes: good as u64, records: count, pending: None }, recovered))
    }

    /// Records the engine about to write here.
    pub fn stamp_engine(&self, engine: &str) -> io::Result<()> {
        crate::atomic::write(&self.dir.join(ENGINE), engine.as_bytes())
    }

    /// Activity records survive state compaction. A staged record past the
    /// recovered frontier is never shown or attributed to the next writer.
    pub fn activity(&self, revision: u64) -> io::Result<Vec<OfficeActivity>> {
        let dir = self.dir.join(ACTIVITY);
        if !dir.exists() { return Ok(Vec::new()); }
        let mut ids = Vec::new();
        for entry in std::fs::read_dir(&dir)? {
            if let Some(n) = entry?.file_name().to_str().and_then(|name| name.parse::<u64>().ok())
                && n <= revision {
                ids.push(n);
            }
        }
        ids.sort_unstable();
        ids.into_iter().rev().take(200).map(|n| {
            let bytes = std::fs::read(dir.join(n.to_string()))?;
            let item: OfficeActivity = serde_json::from_slice(&bytes)?;
            if item.revision != n { return Err(io::Error::other("invalid activity revision")); }
            Ok(item)
        }).collect()
    }

    // Private replay fields stay on disk. The history RPC only decodes OfficeActivity.
    pub fn replay_entry(&self, revision: u64, update: &[u8]) -> Option<serde_json::Value> {
        let bytes = std::fs::read(self.dir.join(ACTIVITY).join(revision.to_string())).ok()?;
        let entry: serde_json::Value = serde_json::from_slice(&bytes).ok()?;
        (entry["revision"] == revision && entry["update_hash"] == super::sha256_hex(update)).then_some(entry)
    }

    pub fn stage_activity(&self, item: &OfficeActivity, update: &[u8], proposal: Option<&serde_json::Value>) -> io::Result<()> {
        let dir = self.dir.join(ACTIVITY);
        std::fs::create_dir_all(&dir)?;
        let mut entry = serde_json::to_value(item)?;
        entry["update_hash"] = super::sha256_hex(update).into();
        if let Some(edits) = proposal {
            entry["proposal"] = edits.clone();
        }
        crate::atomic::write(&dir.join(item.revision.to_string()), &serde_json::to_vec(&entry)?)
    }

    /// Appends a record and syncs it to disk.
    pub fn append(&mut self, revision: u64, update: &[u8]) -> io::Result<()> {
        let mut record = Vec::with_capacity(HEADER + update.len());
        record.extend_from_slice(&(update.len() as u32).to_le_bytes());
        record.extend_from_slice(&[0; 4]);
        record.extend_from_slice(&revision.to_le_bytes());
        record.extend_from_slice(update);
        let crc = crc32(&record[8..]);
        record[4..8].copy_from_slice(&crc.to_le_bytes());
        self.log.write_all(&record)?;
        self.log.sync_data()?;
        self.bytes += record.len() as u64;
        self.records += 1;
        Ok(())
    }

    /// Stage a checkpoint, then keep the following local undo window in the
    /// binary journal. A crash before promotion leaves the full log authoritative.
    pub fn maintain(&mut self, revision: u64, encode: impl FnOnce() -> Vec<u8>) -> io::Result<()> {
        if let Some(pending) = &self.pending {
            if self.records - pending.records >= UNDO_WINDOW as u64 || self.bytes - pending.offset >= COMPACT_BYTES {
                self.promote()?;
            }
        } else if self.bytes > COMPACT_BYTES || self.records > COMPACT_RECORDS {
            self.stage_snapshot(revision, &encode())?;
        }
        Ok(())
    }

    fn stage_snapshot(&mut self, revision: u64, state: &[u8]) -> io::Result<()> {
        let mut snapshot = Vec::with_capacity(8 + state.len());
        snapshot.extend_from_slice(&revision.to_le_bytes());
        snapshot.extend_from_slice(state);
        crate::atomic::write(&self.dir.join(PENDING), &snapshot)?;
        OpenOptions::new().write(true).open(self.dir.join(PENDING))?.sync_all()?;
        self.pending = Some(Pending { digest: super::sha256_hex(&snapshot), offset: self.bytes, records: self.records });
        Ok(())
    }

    fn promote(&mut self) -> io::Result<()> {
        use std::io::{Seek, SeekFrom};
        let Pending { digest, offset, records } = self.pending.take().ok_or_else(|| io::Error::other("no staged snapshot"))?;
        if super::sha256_hex(&std::fs::read(self.dir.join(PENDING))?) != digest {
            return Err(io::Error::other("damaged staged snapshot"));
        }
        let mut old = File::open(self.dir.join(LOG))?;
        old.seek(SeekFrom::Start(offset))?;
        let tmp = self.dir.join("updates.next");
        let mut tail = OpenOptions::new().create(true).truncate(true).write(true).open(&tmp)?;
        if io::copy(&mut old, &mut tail)? != self.bytes - offset {
            return Err(io::Error::other("incomplete journal tail"));
        }
        tail.sync_all()?;
        drop(tail);
        let next = OpenOptions::new().read(true).append(true).open(&tmp)?;
        // Publish the snapshot first. Recovery skips any duplicate records if
        // the process exits between the two renames.
        std::fs::rename(self.dir.join(PENDING), self.dir.join(SNAPSHOT))?;
        if let Ok(dir) = File::open(&self.dir) {
            dir.sync_all()?;
        }
        std::fs::rename(tmp, self.dir.join(LOG))?;
        self.log = next;
        self.bytes -= offset;
        self.records -= records;
        Ok(())
    }

    #[cfg(test)]
    fn compact(&mut self, revision: u64, state: &[u8]) -> io::Result<()> {
        self.stage_snapshot(revision, state)?;
        self.promote()
    }

    /// Moves the log and snapshot aside as `<name>.<tag>`: kept, no longer replayed.
    pub fn set_aside(dir: &Path, tag: &str) -> io::Result<()> {
        for name in [LOG, SNAPSHOT, ACTIVITY, PENDING] {
            let from = dir.join(name);
            if from.exists() {
                std::fs::rename(&from, dir.join(format!("{name}.{tag}")))?;
            }
        }
        Ok(())
    }
}

fn read_snapshot(path: &Path) -> io::Result<Option<(u64, Vec<u8>)>> {
    let mut bytes = Vec::new();
    match File::open(path) {
        Ok(mut f) => f.read_to_end(&mut bytes)?,
        Err(e) if e.kind() == io::ErrorKind::NotFound => return Ok(None),
        Err(e) => return Err(e),
    };
    if bytes.len() < 8 {
        return Err(io::Error::new(io::ErrorKind::InvalidData, "snapshot too short"));
    }
    let revision = u64::from_le_bytes(bytes[..8].try_into().expect("8 bytes"));
    Ok(Some((revision, bytes.split_off(8))))
}

/// The whole records at the start of `bytes`, and how many bytes they take.
fn parse(bytes: &[u8]) -> (Vec<(u64, Vec<u8>)>, usize) {
    let mut records = Vec::new();
    let mut at = 0;
    while bytes.len() - at >= HEADER {
        let len = u32::from_le_bytes(bytes[at..at + 4].try_into().expect("4 bytes")) as usize;
        let crc = u32::from_le_bytes(bytes[at + 4..at + 8].try_into().expect("4 bytes"));
        let end = at + HEADER + len;
        if end > bytes.len() || crc32(&bytes[at + 8..end]) != crc {
            break;
        }
        let revision = u64::from_le_bytes(bytes[at + 8..at + 16].try_into().expect("8 bytes"));
        records.push((revision, bytes[at + HEADER..end].to_vec()));
        at = end;
    }
    (records, at)
}

/// CRC-32 (IEEE), bitwise: records are small and few.
fn crc32(bytes: &[u8]) -> u32 {
    let mut crc = !0u32;
    for &b in bytes {
        crc ^= b as u32;
        for _ in 0..8 {
            crc = (crc >> 1) ^ (0xEDB8_8320 & (crc & 1).wrapping_neg());
        }
    }
    !crc
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_damaged_candidate_cannot_truncate_the_working_journal() {
        let dir = tempfile::tempdir().unwrap();
        let (mut journal, _) = Journal::open(dir.path()).unwrap();
        journal.append(1, b"original").unwrap();
        journal.stage_snapshot(1, b"state").unwrap();
        let mut forged = 1u64.to_le_bytes().to_vec();
        forged.extend_from_slice(b"other");
        std::fs::write(dir.path().join(PENDING), forged).unwrap();
        assert!(journal.promote().is_err());
        journal.append(2, b"later").unwrap();
        drop(journal);
        let (_, recovered) = Journal::open(dir.path()).unwrap();
        assert!(recovered.snapshot.is_none());
        assert_eq!(recovered.records, vec![(1, b"original".to_vec()), (2, b"later".to_vec())]);
    }

    #[test]
    fn compaction_keeps_the_undo_tail_and_all_later_appends() {
        let dir = tempfile::tempdir().unwrap();
        let (mut journal, _) = Journal::open(dir.path()).unwrap();
        for rev in 1..=COMPACT_RECORDS + 1 {
            journal.append(rev, b"old").unwrap();
        }
        let anchor = COMPACT_RECORDS + 1;
        journal.maintain(anchor, || b"state".to_vec()).unwrap();
        let (_, interrupted) = Journal::open(dir.path()).unwrap();
        assert_eq!(interrupted.records.len() as u64, anchor);
        assert!(interrupted.snapshot.is_none());
        for rev in anchor + 1..=anchor + UNDO_WINDOW as u64 + 1 {
            journal.append(rev, b"recent").unwrap();
            journal.maintain(rev, || panic!("unexpected checkpoint")).unwrap();
        }
        drop(journal);
        let (_, latest) = Journal::open(dir.path()).unwrap();
        assert_eq!(latest.snapshot, Some((anchor, b"state".to_vec())));
        assert_eq!(latest.records.len(), UNDO_WINDOW + 1);
        assert_eq!(latest.records[0].0, anchor + 1);
        assert_eq!(latest.revision(), anchor + UNDO_WINDOW as u64 + 1);
    }

    #[test]
    fn review_targets_survive_compaction_without_reusing_uncommitted_activity() {
        let dir = tempfile::tempdir().unwrap();
        let (mut log, _) = Journal::open(dir.path()).unwrap();
        let mut entry = OfficeActivity { revision: 1, action: "edit".into(), author: "agent".into(),
            note: "retitle".into(), targets: vec!["slide/shape".into()] };
        log.stage_activity(&entry, b"update", None).unwrap();
        log.append(1, b"one").unwrap();
        log.compact(1, b"snapshot").unwrap();
        entry.revision = 2;
        log.stage_activity(&entry, b"update", None).unwrap();
        drop(log);
        let (mut log, recovered) = Journal::open(dir.path()).unwrap();
        assert_eq!(recovered.revision(), 1);
        log.append(2, b"device update").unwrap();
        let activities = log.activity(2).unwrap();
        assert_eq!(activities.len(), 1);
        assert_eq!(activities[0].targets, entry.targets);
    }

    #[test]
    fn crc_matches_the_standard_check_value() {
        assert_eq!(crc32(b"123456789"), 0xCBF4_3926);
    }

    #[test]
    fn records_survive_reopening_and_a_torn_tail_is_cut() {
        let dir = tempfile::tempdir().unwrap();
        let (mut j, r) = Journal::open(dir.path()).unwrap();
        assert!(r.is_empty());
        j.append(1, b"one").unwrap();
        j.append(2, b"two").unwrap();
        drop(j);
        // Half a third record, as after power loss.
        let mut f = OpenOptions::new().append(true).open(dir.path().join(LOG)).unwrap();
        f.write_all(&[9, 0, 0, 0, 1, 2]).unwrap();
        drop(f);
        let (mut j, r) = Journal::open(dir.path()).unwrap();
        assert_eq!(r.records, vec![(1, b"one".to_vec()), (2, b"two".to_vec())]);
        assert_eq!(r.dropped_bytes, 6);
        j.append(3, b"three").unwrap();
        drop(j);
        let (_, r) = Journal::open(dir.path()).unwrap();
        assert_eq!(r.revision(), 3);
        assert_eq!(r.dropped_bytes, 0);
    }

    #[test]
    fn a_corrupt_record_ends_the_log() {
        let dir = tempfile::tempdir().unwrap();
        let (mut j, _) = Journal::open(dir.path()).unwrap();
        j.append(1, b"one").unwrap();
        j.append(2, b"two").unwrap();
        drop(j);
        let path = dir.path().join(LOG);
        let mut bytes = std::fs::read(&path).unwrap();
        let last = bytes.len() - 1;
        bytes[last] ^= 0xff;
        std::fs::write(&path, bytes).unwrap();
        let (_, r) = Journal::open(dir.path()).unwrap();
        assert_eq!(r.records, vec![(1, b"one".to_vec())]);
    }

    #[test]
    fn compaction_replaces_records_and_skips_leftovers() {
        let dir = tempfile::tempdir().unwrap();
        let (mut j, _) = Journal::open(dir.path()).unwrap();
        j.append(1, b"one").unwrap();
        j.append(2, b"two").unwrap();
        j.compact(2, b"state").unwrap();
        j.append(3, b"three").unwrap();
        drop(j);
        let (_, r) = Journal::open(dir.path()).unwrap();
        assert_eq!(r.snapshot, Some((2, b"state".to_vec())));
        assert_eq!(r.records, vec![(3, b"three".to_vec())]);

        // A compaction cut short after the snapshot, before the log was emptied.
        let dir = tempfile::tempdir().unwrap();
        let (mut j, _) = Journal::open(dir.path()).unwrap();
        j.append(1, b"one").unwrap();
        j.append(2, b"two").unwrap();
        std::fs::write(dir.path().join(SNAPSHOT), [&1u64.to_le_bytes()[..], b"s"].concat()).unwrap();
        drop(j);
        let (_, r) = Journal::open(dir.path()).unwrap();
        assert_eq!(r.records, vec![(2, b"two".to_vec())]);
        assert_eq!(r.revision(), 2);
    }
}
