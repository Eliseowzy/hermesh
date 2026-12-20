//! Where the owner left off in the files a bot sent (docs/her-reading.md §3): one place per
//! file for every device, so a report read halfway on the Mac opens there on the iPhone, and its
//! card in the conversation says how far it was read.
//!
//! A device writes the place when it leaves the file, not while it is read; the last one left
//! is the place. A file is its content: the same report sent twice is read once, and a new
//! version of it is read from its start.

use her_protocol::bot::BotIdParams;
use her_protocol::bot::ReadingListResult;
use her_protocol::bot::ReadingPlace;
use her_protocol::bot::ReadingSetParams;
use her_rpc::RpcError;
use rusqlite::Connection;
use rusqlite::params;

use crate::server::Server;

/// The fourth step of the database. Writing a file's place again takes a new `seq` (REPLACE
/// deletes the old row), so the latest `seq` says the places changed.
pub(crate) const SCHEMA_V4: &str = "
CREATE TABLE reading (
  seq     INTEGER PRIMARY KEY AUTOINCREMENT,
  bot_id  TEXT NOT NULL,
  file    TEXT NOT NULL,
  path    TEXT NOT NULL,
  sha256  TEXT,
  at      INTEGER NOT NULL,
  page    INTEGER,
  left_at TEXT NOT NULL,
  UNIQUE (bot_id, file)
) STRICT;
CREATE INDEX reading_by_bot ON reading(bot_id, seq DESC);
";

/// The places `reading/list` answers with: the latest, as a conversation shows only so many files.
const LISTED: i64 = 500;

/// The end of a file, in ten-thousandths.
const END: u32 = 10_000;

/// What a file is known by: its content, or where it was when nothing else is known.
fn file_key(path: &str, sha256: Option<&str>) -> String {
    match sha256 {
        Some(sha) if !sha.is_empty() => format!("sha256:{sha}"),
        _ => format!("path:{path}"),
    }
}

fn set(conn: &Connection, p: &ReadingSetParams) -> rusqlite::Result<()> {
    conn.execute(
        "INSERT OR REPLACE INTO reading (bot_id, file, path, sha256, at, page, left_at) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)",
        params![
            p.bot_id,
            file_key(&p.path, p.sha256.as_deref()),
            p.path,
            p.sha256,
            p.at.min(END),
            p.page,
            jiff::Timestamp::now().to_string(),
        ],
    )?;
    Ok(())
}

fn list(conn: &Connection, bot: &str) -> rusqlite::Result<Vec<ReadingPlace>> {
    let mut stmt = conn.prepare("SELECT path, sha256, at, page, seq FROM reading WHERE bot_id = ?1 ORDER BY seq DESC LIMIT ?2")?;
    stmt.query_map(params![bot, LISTED], |row| {
        Ok(ReadingPlace {
            path: row.get(0)?,
            sha256: row.get(1)?,
            at: row.get::<_, i64>(2)? as u32,
            page: row.get::<_, Option<i64>>(3)?.map(|p| p as u32),
            seq: row.get::<_, i64>(4)? as u64,
        })
    })?
    .collect()
}

/// The latest place left in one of the bot's files: what its row says.
pub(crate) fn latest(conn: &Connection, bot: &str) -> rusqlite::Result<u64> {
    conn.query_row("SELECT COALESCE(MAX(seq), 0) FROM reading WHERE bot_id = ?1", params![bot], |row| row.get::<_, i64>(0).map(|n| n as u64))
}

fn unavailable(why: impl std::fmt::Display) -> RpcError {
    RpcError::internal(format!("the places left in files cannot be kept: {why}"))
}

impl Server {
    /// `reading/set`: kept where every device reads it, and the bot's row says it moved. Nothing
    /// is kept by a her that keeps no database (one that is not the service).
    pub async fn reading_set(&self, p: ReadingSetParams) -> Result<(), RpcError> {
        self.bot_exists(&p.bot_id)?;
        if p.path.is_empty() {
            return Err(RpcError::invalid_params("path is empty"));
        }
        let Some(db) = self.0.routines.database_for_new().await else {
            return Ok(());
        };
        let bot = p.bot_id.clone();
        let latest = db
            .call(move |conn| {
                set(conn, &p)?;
                latest(conn, &p.bot_id)
            })
            .await
            .map_err(unavailable)?;
        self.0.bots.set_reading(&bot, latest);
        Ok(())
    }

    /// `reading/list`: none where there is no database.
    pub async fn reading_list(&self, p: BotIdParams) -> Result<ReadingListResult, RpcError> {
        self.bot_exists(&p.bot_id)?;
        let Some(db) = self.0.routines.database().map_err(unavailable)? else {
            return Ok(ReadingListResult { places: Vec::new() });
        };
        let places = db.call(move |conn| list(conn, &p.bot_id)).await.map_err(unavailable)?;
        Ok(ReadingListResult { places })
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::db::Db;

    fn db(dir: &tempfile::TempDir) -> Db {
        Db::open(&dir.path().join("her.db")).unwrap()
    }

    fn place(path: &str, sha: Option<&str>, at: u32, page: Option<u32>) -> ReadingSetParams {
        ReadingSetParams { bot_id: "b1".into(), path: path.into(), sha256: sha.map(String::from), at, page }
    }

    #[tokio::test]
    async fn the_last_place_left_is_the_place_and_moves_the_latest() {
        let dir = tempfile::tempdir().unwrap();
        let db = db(&dir);
        let (first, second, read) = db
            .call(|conn| {
                set(conn, &place("/w/q3.md", Some("aa"), 7000, None))?;
                let first = latest(conn, "b1")?;
                // Read again from further back: the later leaving wins, not the furthest.
                set(conn, &place("/w/q3.md", Some("aa"), 3000, None))?;
                let second = latest(conn, "b1")?;
                Ok((first, second, list(conn, "b1")?))
            })
            .await
            .unwrap();
        assert!(second > first, "a new place moves the latest: {first} then {second}");
        assert_eq!(read.len(), 1, "one file, one place: {read:?}");
        assert_eq!((read[0].at, read[0].seq), (3000, second));
    }

    #[tokio::test]
    async fn a_file_is_its_content() {
        let dir = tempfile::tempdir().unwrap();
        let db = db(&dir);
        let read = db
            .call(|conn| {
                // The same content sent from two places is one file to read.
                set(conn, &place("/w/a/q3.md", Some("aa"), 2000, None))?;
                set(conn, &place("/w/b/q3.md", Some("aa"), 4000, None))?;
                // A new version of it is another, and so is a file whose content is not known, by its path.
                set(conn, &place("/w/b/q3.md", Some("bb"), 100, None))?;
                set(conn, &place("/w/notes.txt", None, 5000, None))?;
                set(conn, &place("/w/notes.txt", Some(""), 6000, None))?;
                list(conn, "b1")
            })
            .await
            .unwrap();
        let got: Vec<(&str, Option<&str>, u32)> = read.iter().map(|p| (p.path.as_str(), p.sha256.as_deref(), p.at)).collect();
        assert_eq!(got, vec![("/w/notes.txt", Some(""), 6000), ("/w/b/q3.md", Some("bb"), 100), ("/w/b/q3.md", Some("aa"), 4000)]);
    }

    #[tokio::test]
    async fn the_end_is_the_most_and_a_page_is_kept() {
        let dir = tempfile::tempdir().unwrap();
        let db = db(&dir);
        let read = db
            .call(|conn| {
                set(conn, &place("/w/paper.pdf", Some("cc"), 99_999, Some(12)))?;
                list(conn, "b1")
            })
            .await
            .unwrap();
        assert_eq!((read[0].at, read[0].page), (END, Some(12)));
    }

    #[tokio::test]
    async fn each_bot_has_its_own_places() {
        let dir = tempfile::tempdir().unwrap();
        let db = db(&dir);
        let (mine, theirs, none) = db
            .call(|conn| {
                set(conn, &place("/w/q3.md", Some("aa"), 1000, None))?;
                Ok((list(conn, "b1")?, list(conn, "b2")?, latest(conn, "b2")?))
            })
            .await
            .unwrap();
        assert_eq!((mine.len(), theirs.len(), none), (1, 0, 0));
    }
}
