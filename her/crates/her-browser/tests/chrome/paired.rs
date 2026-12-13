//! Paired, warm session benchmark. No model, per-command CLI spawn or external sites.
use super::*;
use serde_json::{Value, json};
use std::io::{BufRead, BufReader, Write};
use std::os::unix::net::UnixStream;
use std::process::Command;
use std::time::Instant;

struct Reference {
    bin: std::ffi::OsString,
    dir: tempfile::TempDir,
}

impl Reference {
    fn launch(&self) -> Command {
        let mut cmd = Command::new(&self.bin);
        cmd.env("AGENT_BROWSER_SOCKET_DIR", self.dir.path())
            .args(["--session", "paired", "--no-auto-connect", "--executable-path"])
            .arg(her_browser::launch::find_executable().unwrap());
        cmd
    }

    fn send(&self, mut cmd: Value) -> Result<Value, String> {
        cmd["id"] = json!("paired");
        let mut socket = UnixStream::connect(self.dir.path().join("paired.sock")).unwrap();
        socket.set_read_timeout(Some(Duration::from_secs(25))).unwrap();
        writeln!(socket, "{cmd}").unwrap();
        let mut line = String::new();
        BufReader::new(socket).read_line(&mut line).unwrap();
        let mut response: Value = serde_json::from_str(&line).unwrap();
        if response["success"] != true {
            return Err(response["error"].to_string());
        }
        Ok(response["data"].take())
    }
}

impl Drop for Reference {
    fn drop(&mut self) {
        let _ = self.launch().arg("close").output();
    }
}

enum Driver<'a> {
    Her(&'a BrowserSession),
    Agent(&'a Reference),
}

impl Driver<'_> {
    async fn snapshot(&self) -> String {
        match self {
            Self::Her(s) => s.snapshot(&SnapshotRequest::default()).await.unwrap().text,
            Self::Agent(r) => r.send(json!({"action":"snapshot"})).unwrap()["snapshot"]
                .as_str()
                .unwrap()
                .to_owned(),
        }
    }

    async fn title(&self) -> String {
        match self {
            Self::Her(s) => s.tab_summary(None).await.unwrap().title,
            Self::Agent(r) => r.send(json!({"action":"title"})).unwrap()["title"]
                .as_str()
                .unwrap()
                .to_owned(),
        }
    }

    async fn run(&self, fx: &Fixture, kind: &str, i: usize) -> bool {
        // The replay case keeps a stable entry URL while varying every filename.
        let url = if kind == "replay" {
            fx.url("/workflows?office-0")
        } else {
            fx.url(&format!("/workflows?{kind}-{i}"))
        };
        if kind == "replay"
            && let Self::Her(s) = self
        {
            s.navigate(None, &url, false).await.unwrap();
            let value = format!("Topic {i}");
            let plan = s
                .plan_task(
                    &s.page(None).unwrap(),
                    "rename",
                    std::collections::BTreeMap::from([("filename".into(), vec![value.clone()])]),
                )
                .unwrap();
            for index in 0..plan.actions().len() {
                s.replay_step(&s.page(None).unwrap(), &plan, index, &CancellationToken::new())
                    .await
                    .unwrap();
            }
            return self.title().await == value;
        }
        match self {
            Self::Her(s) => {
                her_browser::session::brief(s.navigate(None, &url, false)).await.unwrap();
            }
            Self::Agent(r) => {
                r.send(json!({"action":"navigate","url":url.as_str()})).unwrap();
            }
        }
        let value = format!("Topic {i}");
        let row = format!("Record [{i}]");
        let resume = format!("Resume {i}");
        let (steps, expected) = match kind {
            "search" => (vec![("fill", "Search"), ("click", "Read")], value.clone()),
            "office" | "replay" => (
                vec![("fill", "Filename"), ("click", "Rename"), ("click", "Confirm")],
                value.clone(),
            ),
            "draft" => (vec![("fill", "Subject"), ("click", "Save draft")], value.clone()),
            "form" => (vec![("check", "Agree"), ("fill", "Code"), ("click", "Submit")], value.clone()),
            "cart" => (vec![("click", row.as_str())], format!("cart{i}/34")),
            "issues" => (vec![("click", row.as_str())], format!("issues{i}/35")),
            "sheet" => (vec![("click", row.as_str())], format!("Row {i}")),
            "recovery" => (
                vec![("click", "Continue"), ("click", resume.as_str())],
                format!("Recovered {i}"),
            ),
            _ => unreachable!(),
        };
        let mut page = self.snapshot().await;
        for (op, label) in steps {
            let lines: Vec<_> = page
                .lines()
                .filter(|line| {
                    line.contains(label)
                        && line.contains("ref=")
                        && ["button ", "textbox ", "checkbox "].iter().any(|role| line.contains(role))
                })
                .collect();
            assert_eq!(lines.len(), 1, "{label}: {page}");
            let target = lines[0].rsplit_once("ref=").unwrap().1.split([']', ',']).next().unwrap();
            let result = match self {
                Self::Her(s) => {
                    let action = match op {
                        "fill" => Action::Fill(value.clone()),
                        "check" => Action::Check(true),
                        _ => Action::Click,
                    };
                    her_browser::session::brief(act(s, action, target))
                        .await
                        .map(|_| ())
                        .map_err(|e| e.to_string())
                }
                Self::Agent(r) => {
                    let mut cmd = json!({"action":op, "selector":format!("@{target}")});
                    if op == "fill" {
                        cmd["value"] = json!(value);
                    }
                    r.send(cmd).map(|_| ())
                }
            };
            page = self.snapshot().await;
            if label == "Continue" {
                let title = self.title().await;
                if result.is_ok() || title != "Pending" {
                    eprintln!("recovery refused={}, observed={title}", result.is_err());
                    return false;
                }
            } else {
                result.unwrap();
            }
        }
        self.title().await == expected
    }
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
#[ignore = "paired local benchmark requires AGENT_BROWSER_BIN"]
async fn paired_workflows() {
    let fx = Fixture::new().await.unwrap();
    let session = fx.session().await;
    let reference = Reference {
        bin: std::env::var_os("AGENT_BROWSER_BIN").expect("set AGENT_BROWSER_BIN"),
        dir: tempfile::tempdir_in("/tmp").unwrap(),
    };
    let url = fx.url("/workflows?draft-0");
    session.navigate(None, &url, false).await.unwrap();
    let size = session
        .eval(
            &session.page(None).unwrap(),
            "document.title = innerWidth + 'x' + innerHeight",
        )
        .await
        .unwrap();
    let (w, h) = size.title.split_once('x').unwrap();
    let start = reference.launch().arg("open").arg(url.as_str()).output().unwrap();
    assert!(start.status.success(), "{}", String::from_utf8_lossy(&start.stderr));
    reference
        .send(json!({"action":"viewport","width":w.parse::<u32>().unwrap(),"height":h.parse::<u32>().unwrap()}))
        .unwrap();
    eprintln!(
        "paired viewport {} executable {:?}",
        size.title,
        her_browser::launch::find_executable().unwrap()
    );
    let drivers = [Driver::Her(&session), Driver::Agent(&reference)];
    let mut failures = [0, 0];
    for (kind, count) in [
        ("search", 30),
        ("cart", 35),
        ("office", 30),
        ("draft", 25),
        ("issues", 25),
        ("sheet", 25),
        ("form", 35),
        ("recovery", 25),
        ("replay", 30),
    ] {
        if kind == "replay" {
            let root = fx.dir.path().join("browser");
            her_browser::paths::set(&root, &fx.base, Some(true)).unwrap();
            session.navigate(None, &fx.url("/workflows?office-0"), false).await.unwrap();
            for (label, action) in [
                ("Filename", Action::Fill("Example".into())),
                ("Rename", Action::Click),
                ("Confirm", Action::Click),
            ] {
                let page = session.snapshot(&SnapshotRequest::default()).await.unwrap();
                act(&session, action, &ref_of(&page.text, label)).await.unwrap();
            }
            assert_eq!(drivers[0].title().await, "Example");
            session
                .remember_task(&session.page(None).unwrap(), "rename", 3, vec!["filename".into()])
                .await
                .unwrap();
        }
        let mut times = [Vec::new(), Vec::new()];
        let mut passed = [0, 0];
        for driver in &drivers {
            driver.run(&fx, kind, 0).await;
        }
        for i in 0..count {
            for j in [i % 2, 1 - i % 2] {
                let start = Instant::now();
                let ok = drivers[j].run(&fx, kind, i).await;
                times[j].push(start.elapsed().as_micros());
                if ok {
                    passed[j] += 1;
                } else {
                    failures[j] += 1;
                }
            }
        }
        for (j, name) in ["her", "agent"].iter().enumerate() {
            let samples = &mut times[j];
            samples.sort_unstable();
            eprintln!(
                "paired {}",
                json!({"kind":kind,"driver":name,"passed":passed[j],"count":count,
                "p50_us":samples[(count-1)/2],"p95_us":samples[(count*95).div_ceil(100)-1],"total_us":samples.iter().sum::<u128>()})
            );
        }
    }
    eprintln!(
        "Unverified workflows (exclude affected groups from latency comparisons): Hermesh {}, agent-browser {}",
        failures[0], failures[1]
    );
    assert_eq!(failures, [0, 0], "unverified results cannot be ranked");
}
