//! One interrupted batch per session. Never serialize tool arguments, refs or page data.
use std::io;
use std::path::Path;

#[derive(serde::Serialize, serde::Deserialize, Debug, PartialEq)]
pub(super) struct Checkpoint {
    pub completed: usize,
    pub total: usize,
    pub in_flight: bool,
}

const FILE: &str = "browser-batch.json";

impl Checkpoint {
    pub fn save(&self, dir: &Path) -> io::Result<()> {
        std::fs::create_dir_all(dir)?;
        let tmp = tempfile::NamedTempFile::new_in(dir)?;
        serde_json::to_writer(tmp.as_file(), self)?;
        tmp.as_file().sync_all()?;
        tmp.persist(dir.join(FILE)).map_err(|err| err.error)?;
        Ok(())
    }

    pub fn load(dir: &Path) -> io::Result<Option<Self>> {
        match std::fs::File::open(dir.join(FILE)) {
            Ok(file) => Ok(Some(serde_json::from_reader(file)?)),
            Err(err) if err.kind() == io::ErrorKind::NotFound => Ok(None),
            Err(err) => Err(err),
        }
    }

    pub fn clear(dir: &Path) -> io::Result<()> {
        std::fs::remove_file(dir.join(FILE))
    }

    pub fn note(&self) -> String {
        let mut note = format!("Previous browser batch: {} of {} steps returned successfully.", self.completed, self.total);
        if self.in_flight {
            note.push_str(&format!(" Step {} may have taken effect. Verify its outcome before retrying.", self.completed.saturating_add(1)));
        }
        note.push_str(" Check the current page and continue only the remaining work with fresh refs.");
        note
    }
}

#[test]
fn reload_after_interruption_distinguishes_dispatched_and_completed_steps() {
    let dir = tempfile::tempdir().unwrap();
    let dir = dir.path();
    let mut cp = Checkpoint { completed: 1, total: 3, in_flight: true };
    cp.save(dir).unwrap();
    let recovered = Checkpoint::load(dir).unwrap().unwrap();
    assert_eq!(recovered, cp);
    assert!(recovered.note().contains("Step 2 may have taken effect"));
    cp.completed += 1;
    cp.in_flight = false;
    cp.save(dir).unwrap();
    assert_eq!(Checkpoint::load(dir).unwrap().unwrap(), cp);
    Checkpoint::clear(dir).unwrap();
    assert_eq!(Checkpoint::load(dir).unwrap(), None);
}
