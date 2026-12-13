//! End-to-end tests for the QuickJS browser REPL (`her browser repl-worker` + real headless Chrome).

use her_browser::Backend;
use her_browser::BrowserConfig;
use her_browser::BrowserPool;
use her_browser::BrowserSession;
use her_browser::Headless;
use her_browser::SessionOptions;
use her_browser::router::OpenGuard;
use her_browser::session::Action;
use her_browser::session::AxFilter;
use her_browser::session::Place;
use her_browser::session::SettleMode;
use her_browser_repl::HostError;
use her_browser_repl::HostHandler;
use her_browser_repl::Launcher;
use her_browser_repl::ReplClient;
use serde_json::Value;
use serde_json::json;
use std::path::PathBuf;
use std::process::Command;
use std::sync::Arc;
use std::time::Duration;
use tokio::io::AsyncReadExt;
use tokio::io::AsyncWriteExt;
use tokio::net::TcpListener;
use tokio_util::sync::CancellationToken;
use url::Url;

fn her_bin() -> PathBuf {
    PathBuf::from(env!("CARGO_BIN_EXE_her"))
}

/// Spawns a local multi-page HTTP server (3 paginated pages + a password input).
async fn start_paginated_server() -> String {
    let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let port = listener.local_addr().unwrap().port();
    tokio::spawn(async move {
        while let Ok((mut stream, _)) = listener.accept().await {
            let mut buf = vec![0u8; 4096];
            let n = stream.read(&mut buf).await.unwrap_or(0);
            let req = String::from_utf8_lossy(&buf[..n]);
            let path = req
                .lines()
                .next()
                .and_then(|l| l.split_whitespace().nth(1))
                .unwrap_or("/");
            let body = match path {
                "/page/2" => r#"<!doctype html><html><head><title>Page 2</title></head><body>
                    <h1>Page 2</h1>
                    <ul><li class="item">Gamma</li><li class="item">Delta</li></ul>
                    <button onclick="location.href='/page/3'">Next</button>
                </body></html>"#,
                "/page/3" => r#"<!doctype html><html><head><title>Page 3</title></head><body>
                    <h1>Page 3</h1>
                    <ul><li class="item">Epsilon</li></ul>
                    <span hidden id="hidden">Hidden</span>
                    <button onclick="document.body.style.background='blue';this.textContent='Done'">Change</button>
                    <input type="password" id="secret" value="s3cr3t-token" />
                </body></html>"#,
                _ => r#"<!doctype html><html><head><title>Page 1</title></head><body>
                    <h1>Page 1</h1>
                    <ul><li class="item">Alpha</li><li class="item">Beta</li></ul>
                    <button onclick="location.href='/page/2'">Next</button>
                </body></html>"#,
            };
            let resp = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                body.len()
            );
            let _ = stream.write_all(resp.as_bytes()).await;
        }
    });
    format!("http://127.0.0.1:{port}")
}

struct LiveBrowserHost {
    session: Arc<BrowserSession>,
    cancel: CancellationToken,
}

#[async_trait::async_trait]
impl HostHandler for LiveBrowserHost {
    async fn call(&self, method: &str, params: Value) -> Result<Value, HostError> {
        match method {
            "sleep" => {
                let ms = params["ms"].as_u64().unwrap_or(0).min(10_000);
                tokio::time::sleep(Duration::from_millis(ms)).await;
                Ok(json!({}))
            }
            "navigate" => {
                let raw = params["url"].as_str().unwrap_or("");
                let url = Url::parse(raw).map_err(|e| HostError::failed(e.to_string()))?;
                let report = her_browser::session::brief(self.session.navigate(params["tab"].as_str(), &url, false))
                    .await
                    .map_err(|e| HostError::failed(e.to_string()))?;
                Ok(json!({ "tab": report.tab, "url": report.url, "title": report.title }))
            }
            "snapshot" => {
                let report = self.session.snapshot(&her_browser::session::SnapshotRequest {
                    tab: params["tab"].as_str().map(str::to_string),
                    query: params["query"].as_str().map(str::to_string),
                    ..Default::default()
                }).await.map_err(|e| HostError::failed(e.to_string()))?;
                Ok(json!({"tab": report.tab, "url": report.url, "text": report.text}))
            }
            "screenshot" if params["visual_sample"] == true => {
                let page = self.session.page(params["tab"].as_str()).map_err(|e| HostError::failed(e.to_string()))?;
                self.session.visual_sample(&page).await.map_err(|e| HostError::failed(e.to_string()))
            }
            "query_ax" => {
                let filter = AxFilter {
                    role: params["role"].as_str().map(str::to_string),
                    name: params["name"].as_str().map(str::to_string),
                    text: params["text"].as_str().map(str::to_string),
                    exact: params["exact"].as_bool().unwrap_or(false),
                    root_ref: params["root_ref"].as_str().map(str::to_string),
                };
                let list = self
                    .session
                    .query_ax(params["tab"].as_str(), params["frame"].as_str(), &filter)
                    .await
                    .map_err(|e| HostError::failed(e.to_string()))?;
                Ok(Value::Array(
                    list.into_iter()
                        .map(|e| {
                            json!({
                                "ref": e.reference,
                                "role": e.role,
                                "name": e.name,
                                "value": e.value,
                                "text": e.text,
                                "label": e.label,
                                "visible": e.visible,
                            })
                        })
                        .collect(),
                ))
            }
            "query_css" => {
                let selector = params["selector"].as_str().unwrap_or("");
                let list = self
                    .session
                    .query_css(
                        params["tab"].as_str(),
                        params["frame"].as_str(),
                        params["root_ref"].as_str(),
                        selector,
                    )
                    .await
                    .map_err(|e| HostError::failed(e.to_string()))?;
                Ok(Value::Array(
                    list.into_iter()
                        .map(|e| {
                            json!({
                                "ref": e.reference,
                                "role": e.role,
                                "name": e.name,
                                "value": e.value,
                                "text": e.text,
                                "label": e.label,
                                "visible": e.visible,
                            })
                        })
                        .collect(),
                ))
            }
            "element_text" => {
                let r = params["ref"].as_str().unwrap_or("");
                let el = self.session.element(r).await.map_err(|e| HostError::failed(e.to_string()))?;
                let txt = self.session.element_text(&el).await.map_err(|e| HostError::failed(e.to_string()))?;
                Ok(Value::String(txt))
            }
            "act" => {
                let r = params["ref"].as_str().ok_or_else(|| HostError::failed("missing ref"))?;
                let el = self.session.element(r).await.map_err(|e| HostError::failed(e.to_string()))?;
                let action = match params["action"].as_str().unwrap_or("") {
                    "click" => Action::Click,
                    other => return Err(HostError::failed(format!("unsupported action {other}"))),
                };
                let settle = match params["settle"].as_str() {
                    Some("none") => SettleMode::None,
                    Some("fast") => SettleMode::Fast,
                    _ => SettleMode::Full,
                };
                let place = Place::Element(el);
                let run = self.session.act_with_settle(&action, &place, &self.cancel, settle);
                let observe = params["observe"] == true;
                let report = if observe { run.await } else { her_browser::session::brief(run).await }
                    .map_err(|e| HostError::failed(e.to_string()))?;
                Ok(json!({ "ok": true, "tab": report.tab, "url": report.url, "title": report.title,
                    "observation": observe.then_some(report.text) }))
            }
            other => Err(HostError::failed(format!("unhandled {other}"))),
        }
    }
}

#[test]
fn her_tools_lists_browser_repl_tools_behind_config_flag() {
    let dir = tempfile::tempdir().unwrap();
    let out_off = Command::new(her_bin())
        .env("HER_HOME", dir.path())
        .args(["tools", "--all", "--json"])
        .output()
        .unwrap();
    assert!(out_off.status.success(), "{}", String::from_utf8_lossy(&out_off.stderr));
    let list_off: Value = serde_json::from_slice(&out_off.stdout).unwrap();
    let js_off = list_off["tools"]
        .as_array()
        .unwrap()
        .iter()
        .find(|t| t["name"] == "browser_js")
        .expect("browser_js should be listed in --all");
    assert_eq!(js_off["available"], json!(false));
    assert_eq!(js_off["needs"], json!("browser.repl_enabled = true"));

    let out_on = Command::new(her_bin())
        .env("HER_HOME", dir.path())
        .args([
            "-c",
            "browser.enabled=true",
            "-c",
            "browser.repl_enabled=true",
            "tools",
            "--all",
            "--json",
        ])
        .output()
        .unwrap();
    assert!(out_on.status.success(), "{}", String::from_utf8_lossy(&out_on.stderr));
    let list_on: Value = serde_json::from_slice(&out_on.stdout).unwrap();
    let js_on = list_on["tools"]
        .as_array()
        .unwrap()
        .iter()
        .find(|t| t["name"] == "browser_js")
        .expect("browser_js should be present");
    assert_eq!(js_on["available"], json!(true));
}

#[tokio::test]
async fn real_repl_worker_process_paginates_extracts_and_protects_password_in_chrome() {
    if her_browser::launch::find_executable().is_none() {
        return;
    }
    let base = start_paginated_server().await;
    let dir = tempfile::tempdir().unwrap();
    let pool = BrowserPool::new(dir.path().join("browser"), false);
    let browser = pool
        .acquire(&BrowserConfig {
            backend: Backend::Managed,
            executable: None,
            profile: "default".into(),
            headless: Headless::On,
            ..BrowserConfig::default()
        })
        .await
        .unwrap();
    let session = Arc::new(BrowserSession::new(
        browser,
        SessionOptions {
            guard: Arc::new(OpenGuard),
            downloads: dir.path().join("downloads"),
            navigation_timeout: Duration::from_secs(15),
            action_timeout: Duration::from_secs(10),
            label: None,
            prefix: "",
            numbers: Default::default(),
            note: None,
        },
    ));

    let client = ReplClient::new(Launcher::Process {
        program: her_bin(),
        args: vec!["browser".into(), "repl-worker".into()],
    });
    let cancel = CancellationToken::new();
    let host = Arc::new(LiveBrowserHost {
        session: session.clone(),
        cancel: cancel.clone(),
    });

    // 1. Single browser_js call paginates across 3 pages and stores extracted items in `state`.
    let script1 = format!(
        r#"
        await page.goto("{base}/");
        const collected = [];
        for (let i = 0; i < 3; i++) {{
            const rows = await page.locator(".item").allTextContents();
            for (const r of rows) collected.push(r);
            const next = page.getByRole("button", {{ name: "Next" }});
            if (await next.isVisible()) {{
                await next.click({{ settle: "full" }});
            }}
        }}
        state.collected = collected;
        return collected;
        "#
    );
    let r1 = client
        .exec(&script1, Duration::from_secs(20), &cancel, host.clone())
        .await
        .unwrap();
    assert_eq!(r1.error, None, "script1 failed: {r1:?}");
    assert_eq!(
        r1.return_value.as_deref(),
        Some(r#"["Alpha","Beta","Gamma","Delta","Epsilon"]"#)
    );

    // 2. Second call reads persisted `state.collected`, verifies password redaction, and checks CSS oracle block.
    let script2 = r##"
        const pwdText = await page.locator("#secret").textContent();
        let oracleBlocked = false;
        try {
            await page.locator('input[value^="s"]').count();
        } catch (e) {
            oracleBlocked = String(e).includes("blocked");
        }
        return { count: state.collected.length, pwdText, oracleBlocked };
    "##;
    let r2 = client
        .exec(script2, Duration::from_secs(15), &cancel, host.clone())
        .await
        .unwrap();
    assert_eq!(r2.error, None, "script2 failed: {r2:?}");
    assert_eq!(
        r2.return_value.as_deref(),
        Some(r#"{"count":5,"pwdText":"<hidden>","oracleBlocked":true}"#)
    );

    // The worker tracks visual and text changes independently and resets scoped queries.
    let delta = client.exec(r##"
        const hidden = page.locator("#hidden");
        await hidden.waitFor({state:"attached"});
        await hidden.waitFor({state:"hidden"});
        if (await hidden.isVisible()) throw Error("hidden target reported as visible");
        const first = await page.snapshot({delta:true});
        const again = await page.snapshot({delta:true});
        const initial = await page.visualDiff();
        const still = await page.visualDiff();
        const action = await page.getByRole("button", {name:"Change"}).click({observe:true});
        if (!action.observation.includes("Done")) throw Error("missing action outcome");
        const patch = await page.snapshot({delta:true});
        const lines = first.text.split("\n");
        lines.splice(patch.startLine, patch.deleteCount, ...patch.lines);
        const full = await page.snapshot();
        const changed = await page.visualDiff();
        const filtered = await page.snapshot({delta:true,query:"Done"});
        return [first.kind,again.kind,initial.kind,still.kind,patch.kind,patch.baseRevision,
            lines.join("\n") === full.text,changed.kind,changed.fraction > 0.5,filtered.kind];
    "##, Duration::from_secs(20), &cancel, host.clone()).await.unwrap();
    assert_eq!(delta.error, None, "{delta:?}");
    assert_eq!(delta.return_value.as_deref(),
        Some(r#"["full","unchanged","baseline","unchanged","delta",2,true,"changed",true,"full"]"#));
    // Reset clears persistent worker state.
    client.reset().await.unwrap();
    let r3 = client
        .exec("return typeof state.collected;", Duration::from_secs(5), &cancel, host)
        .await
        .unwrap();
    assert_eq!(r3.error, None);
    assert_eq!(r3.return_value.as_deref(), Some("undefined"));
}

#[test]
fn site_timing_and_paths_are_opt_in_and_can_be_disabled_forgotten_or_cleared() {
    for command in ["experience", "paths"] {
        check_site_settings(command);
    }
}

fn check_site_settings(command: &str) {
    let dir = tempfile::tempdir().unwrap();
    let experience = |args: &[&str]| {
        Command::new(her_bin())
            .env("HER_HOME", dir.path())
            .args(["browser", command])
            .args(args)
            .output()
            .unwrap()
    };
    let list = || {
        let out = experience(&["list"]);
        assert!(out.status.success(), "{}", String::from_utf8_lossy(&out.stderr));
        serde_json::from_slice::<Value>(&out.stdout).unwrap()
    };
    let site = "https://example.org";
    assert_eq!(list(), json!({}));
    assert!(!experience(&["enable", "https://example.org/path?private"]).status.success());
    assert!(experience(&["enable", site]).status.success());
    assert_eq!(list()[site]["enabled"], true);
    assert!(experience(&["disable", site]).status.success());
    assert_eq!(list()[site]["enabled"], false);
    assert!(experience(&["forget", site]).status.success());
    assert_eq!(list(), json!({}));
    assert!(experience(&["enable", site]).status.success());
    assert!(experience(&["clear"]).status.success());
    assert_eq!(list(), json!({}));
}

#[test]
fn browser_paths_list_displays_legacy_hints_without_internal_keys() {
    let dir = tempfile::tempdir().unwrap();
    let root = dir.path().join("browser");
    std::fs::create_dir_all(&root).unwrap();
    let origin = "https://example.org";
    let site = json!({"enabled":true,"routes":[{"start":"Menu","next":"Reports","result":"Preview","confirmations":3,"misses":0}]});
    std::fs::write(root.join("navigation-paths.json"), json!({(origin):site}).to_string()).unwrap();
    let output = Command::new(her_bin()).env("HER_HOME", dir.path()).args(["browser","paths","list"]).output().unwrap();
    assert!(output.status.success(), "{}", String::from_utf8_lossy(&output.stderr));
    let listed: Value = serde_json::from_slice(&output.stdout).unwrap();
    assert_eq!(listed[origin], json!({"enabled":true, "paths":["Menu → Reports → Preview (×3)"]}));
}
