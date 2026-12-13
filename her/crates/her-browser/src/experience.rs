//! Explicitly opted-in site timing. No URLs beyond origins, selectors or action data.
use std::collections::BTreeMap;
use std::fs::File;
use std::io;
use std::path::Path;

#[derive(Default, serde::Serialize, serde::Deserialize)]
pub struct Timing {
    pub enabled: bool,
    pub slow_requests: u64,
    pub settled_with_extra_time: u64,
}

const FILE: &str = "site-timing.json";

pub fn list(root: &Path) -> io::Result<BTreeMap<String, Timing>> {
    read_sites(root, FILE)
}

pub(crate) fn read_sites<T: serde::de::DeserializeOwned>(root: &Path, file: &str) -> io::Result<BTreeMap<String, T>> {
    match File::open(root.join(file)) {
        Ok(file) => Ok(serde_json::from_reader(file)?),
        Err(err) if err.kind() == io::ErrorKind::NotFound => Ok(BTreeMap::new()),
        Err(err) => Err(err),
    }
}

fn change(root: &Path, apply: impl FnOnce(&mut BTreeMap<String, Timing>)) -> io::Result<()> {
    update_sites(root, FILE, apply)
}

pub(crate) fn update_sites<T: serde::Serialize + serde::de::DeserializeOwned>(
    root: &Path, name: &str, apply: impl FnOnce(&mut BTreeMap<String, T>),
) -> io::Result<()> {
    std::fs::create_dir_all(root)?;
    let lock = File::options().create(true).truncate(false).read(true).write(true).open(root.join("site-timing.lock"))?;
    lock.try_lock().map_err(io::Error::from)?;
    let mut sites = read_sites(root, name)?;
    apply(&mut sites);
    let file = tempfile::NamedTempFile::new_in(root)?;
    serde_json::to_writer(file.as_file(), &sites)?;
    file.persist(root.join(name)).map_err(|err| err.error)?;
    Ok(())
}

pub fn set(root: &Path, site: &str, enabled: Option<bool>) -> io::Result<()> {
    let origin = exact_origin(site)?;
    change(root, |sites| match enabled {
        Some(value) => sites.entry(origin).or_default().enabled = value,
        None => { sites.remove(&origin); }
    })
}

pub(crate) fn exact_origin(site: &str) -> io::Result<String> {
    crate::policy::normalize_origin(site)
        .filter(|origin| origin == site.trim_end_matches('/'))
        .ok_or_else(|| io::Error::new(io::ErrorKind::InvalidInput, "Expected a plain origin such as https://example.com"))
}

pub fn clear(root: &Path) -> io::Result<()> {
    change(root, BTreeMap::clear)
}

// Called only when a request has already exceeded the usual settling window.
pub(crate) fn extra_wait(root: &Path, origin: &str) -> Option<bool> {
    let sites = list(root).ok()?;
    let timing = sites.get(origin).filter(|t| t.enabled)?;
    Some(timing.slow_requests > 0)
}

pub(crate) fn record(root: &Path, origin: &str, settled: bool) -> io::Result<()> {
    change(root, |sites| {
        // Never recreate a forgotten site if a user disabled it mid-action.
        if let Some(timing) = sites.get_mut(origin).filter(|t| t.enabled) {
            timing.slow_requests = timing.slow_requests.saturating_add(1);
            if settled {
                timing.settled_with_extra_time = timing.settled_with_extra_time.saturating_add(1);
            }
        }
    })
}

#[test]
fn opt_in_is_origin_scoped_and_forgetting_wins_over_late_reports() {
    let tmp = tempfile::tempdir().unwrap();
    let root = tmp.path();
    let site = "https://example.com";
    assert!(set(root, "https://example.com/?token=private", Some(true)).is_err());
    assert_eq!(extra_wait(root, site), None);
    set(root, site, Some(true)).unwrap();
    assert_eq!(extra_wait(root, site), Some(false));
    record(root, site, false).unwrap();
    assert_eq!(extra_wait(root, site), Some(true));
    assert_eq!(extra_wait(root, "https://other.example.com"), None);
    set(root, site, Some(false)).unwrap();
    assert_eq!(extra_wait(root, site), None);
    set(root, site, None).unwrap();
    record(root, site, true).unwrap();
    assert!(list(root).unwrap().is_empty());
}
