//! End-to-end: the user's own Chrome through the Hermesh extension (browser-design §8.4).
//! A real Chrome loads apps/chrome-extension, starts the real `her browser native-host`
//! through the manifest that `her browser extension install` wrote, and that host lends the
//! browser to a real `her serve`, whose session (driven by the mock model) opens a page and
//! clicks on it. Then the built-in browser is turned on while the session is open, and the
//! session uses both (connectors-entry-design §9.2, §9.4). Skipped when no Chromium-family
//! browser is installed. Another test stands in for the extension to check the bridge versions
//! (D-219) without a browser.

// Unix only: the extension's host, not installed on Windows yet.
#![cfg(unix)]

mod common;

use common::Demux;
use common::TestEnv;
use common::native_init;
use common::native_prompt;
use her_browser::launch::LaunchOptions;
use her_browser::launch::Launcher;
use her_browser::launch::ManagedLauncher;
use her_rpc::Client;
use serde_json::Value;
use serde_json::json;
use std::path::Path;
use std::time::Duration;
use tokio::io::AsyncWriteExt;
use tokio::net::TcpListener;
use tokio::net::UnixStream;

const EXTENSION_ID: &str = "igeolfcjdhlfopmimahmhleloehmfkdc";

async fn serve_page(body: &'static str) -> String {
    let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let port = listener.local_addr().unwrap().port();
    tokio::spawn(async move {
        while let Ok((mut stream, _)) = listener.accept().await {
            let mut buf = vec![0u8; 4096];
            let _ = tokio::io::AsyncReadExt::read(&mut stream, &mut buf).await;
            let response = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: text/html\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                body.len()
            );
            let _ = stream.write_all(response.as_bytes()).await;
        }
    });
    format!("http://127.0.0.1:{port}/")
}

async fn wait_for(what: &str, mut check: impl FnMut() -> bool) {
    for _ in 0..300 {
        if check() {
            return;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    panic!("timed out waiting for {what}");
}

fn logs(home: &Path) -> String {
    let mut text = String::new();
    for entry in std::fs::read_dir(home.join("logs")).into_iter().flatten().flatten() {
        text.push_str(&std::fs::read_to_string(entry.path()).unwrap_or_default());
    }
    text
}

/// The URLs of the browser's pages, as Chrome itself lists them.
async fn pages(chrome: &her_browser::cdp::Conn) -> Vec<String> {
    let targets = chrome.send(None, "Target.getTargets", json!({})).await.unwrap();
    targets["targetInfos"]
        .as_array()
        .unwrap()
        .iter()
        .filter(|t| t["type"] == "page")
        .map(|t| t["url"].as_str().unwrap_or_default().to_string())
        .collect()
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn a_session_drives_the_users_chrome_through_the_extension() {
    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };
    // Only the user's own browser: there is no desktop app, so the built-in one stays off.
    let env = TestEnv::new("bypass-permissions", "[browser]\nextension = true\n").await;
    let profile = env.work().join("chrome-profile");
    let socket = env.home.path().join("run").join("her.sock");

    // The service, as the desktop app starts it.
    let mut service = env
        .her(&["serve", "--listen", &format!("unix://{}", socket.display())])
        .spawn()
        .unwrap();
    for _ in 0..1200 {
        if UnixStream::connect(&socket).await.is_ok() {
            break;
        }
        tokio::time::sleep(Duration::from_millis(25)).await;
    }
    let stream = UnixStream::connect(&socket).await.expect("the service listens");
    let (read, write) = stream.into_split();
    let (client, incoming) = Client::connect(read, write);
    native_init(&client).await;
    let demux = Demux::spawn(incoming);

    // Without the extension, the browser tools say how to get it.
    let cwd = env.workspace("ext");
    let new = client.request("session/new", json!({"cwd": cwd})).await.unwrap();
    let session = new["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);
    let missing = native_prompt(&client, &mut events, &session, "[[mock:browser:http://127.0.0.1:9/]] open it", true).await;
    let results = serde_json::to_string(&missing.events).unwrap();
    assert!(results.contains("extension is not connected"), "{results}");

    // Register the host for this profile, the way a user does for their Chrome.
    let installed = env
        .her(&["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap()])
        .output()
        .await
        .unwrap();
    assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
    let manifest: Value =
        serde_json::from_str(&std::fs::read_to_string(profile.join("NativeMessagingHosts/com.hermesh.browser.json")).unwrap())
            .unwrap();
    assert_eq!(manifest["allowed_origins"], json!([format!("chrome-extension://{EXTENSION_ID}/")]));

    // Chrome, with the extension loaded (branded Chrome only lets CDP load one, behind a flag).
    let wrapper = env.work().join("chrome.sh");
    std::fs::write(
        &wrapper,
        format!("#!/bin/sh\nexec '{}' --enable-unsafe-extension-debugging \"$@\"\n", chrome_exe.display()),
    )
    .unwrap();
    std::fs::set_permissions(&wrapper, std::os::unix::fs::PermissionsExt::from_mode(0o755)).unwrap();
    let launched = ManagedLauncher
        .launch(&LaunchOptions {
            executable: Some(wrapper),
            user_data_dir: profile.clone(),
            headless: true,
            no_sandbox: false,
        })
        .await
        .expect("Chrome starts");
    let chrome = launched.conn.clone();
    let _child = launched.child;
    let extension = Path::new(env!("CARGO_MANIFEST_DIR")).join("../../apps/chrome-extension");
    let loaded = chrome
        .send(None, "Extensions.loadUnpacked", json!({"path": dunce::canonicalize(extension).unwrap()}))
        .await
        .expect("the extension loads");
    assert_eq!(loaded["id"], EXTENSION_ID, "the key in manifest.json fixes the ID");

    // The extension starts the host, and the host reaches the service.
    let home = env.home.path().to_path_buf();
    wait_for("the extension host to connect", || logs(&home).contains("extension host connected")).await;

    // A tab the user had open stays out of the agent's reach.
    let mine = serve_page("<title>Mine</title><p>the user's own page</p>").await;
    chrome.send(None, "Target.createTarget", json!({"url": mine})).await.unwrap();

    // The session opens a page and clicks its button, in the user's Chrome.
    let page = serve_page(
        "<title>Lent</title><h1>In the user's Chrome</h1>\
         <button onclick=\"document.body.insertAdjacentHTML('beforeend','<p>clicked it</p>')\">Go</button>",
    )
    .await;
    let turn = native_prompt(&client, &mut events, &session, &format!("[[mock:browser:{page}]] open it"), true).await;
    assert_eq!(turn.end["type"], "task_completed", "{:?}", turn.events);
    assert!(turn.text.contains("clicked it"), "{}", turn.text);
    let opened = turn
        .events
        .iter()
        .find(|e| e["type"] == "tool_completed" && e["result"].to_string().contains("In the user's Chrome"))
        .unwrap_or_else(|| panic!("the navigation's result: {:?}", turn.events));
    let opened = opened["result"].to_string();
    assert!(opened.contains("the user's own browser"), "the model is told whose browser it is: {opened}");
    assert!(!opened.contains("the user's own page"), "{opened}");
    let urls = pages(&chrome).await;
    assert!(urls.contains(&page) && urls.contains(&mine), "{urls:?}");

    // The built-in browser, turned on while the session is open, is there from its next request:
    // a page opens in it, another in the user's Chrome, and the tabs of both are listed.
    let written = client
        .request(
            "config/write",
            json!({"layer": "user", "edits": [
                {"key_path": "browser.enabled", "value": true},
                {"key_path": "browser.headless", "value": true},
                {"key_path": "browser.executable", "value": chrome_exe.display().to_string()},
            ]}),
        )
        .await
        .expect("the configuration is written");
    assert_eq!(written["status"], "ok", "{written}");
    let builtin_page = serve_page("<title>Built in</title><h1>In the built-in browser</h1>").await;
    let yours_page = serve_page("<title>Yours</title><h1>Again in the user's Chrome</h1>").await;
    let mut both = None;
    // The service hands the new settings to the session a moment after the write: until then
    // the session has the user's browser alone, and the tabs say so.
    for _ in 0..50 {
        let turn = native_prompt(&client, &mut events, &session, &format!("[[mock:browsers:{builtin_page} {yours_page}]] both"), true).await;
        if turn.text.contains("in the built-in browser") {
            both = Some(turn);
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    let both = both.expect("the session takes up the new settings");
    assert_eq!(both.end["type"], "task_completed", "{:?}", both.events);
    let results: Vec<String> = both
        .events
        .iter()
        .filter(|e| e["type"] == "tool_completed")
        .map(|e| e["result"].to_string())
        .collect();
    assert!(results[0].contains("In the built-in browser"), "{results:?}");
    assert!(results[1].contains("Again in the user's Chrome"), "{results:?}");
    assert!(both.text.contains("in the built-in browser") && both.text.contains("in the user's own browser"), "{}", both.text);
    assert!(both.text.contains("tab y"), "the user's tabs are told apart: {}", both.text);
    let urls = pages(&chrome).await;
    assert!(urls.contains(&yours_page) && !urls.contains(&builtin_page), "the built-in page is not in the user's Chrome: {urls:?}");

    // The user's own browser made the default: a page opened without naming a browser goes there.
    let written = client
        .request("config/write", json!({"layer": "user", "edits": [{"key_path": "browser.default", "value": "yours"}]}))
        .await
        .expect("the default is written");
    assert_eq!(written["status"], "ok", "{written}");
    let default_page = serve_page("<title>Default</title><h1>Where the default sends it</h1>").await;
    let mut opened = false;
    for _ in 0..50 {
        let turn = native_prompt(&client, &mut events, &session, &format!("[[mock:default_browser:{default_page}]] default"), true).await;
        assert_eq!(turn.end["type"], "task_completed", "{:?}", turn.events);
        if pages(&chrome).await.contains(&default_page) {
            opened = true;
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    assert!(opened, "the page did not open in the user's Chrome: {:?}", pages(&chrome).await);

    // Closing the session lets the agent's tabs go: they are the user's, and stay open (§8.4.7).
    client.request("session/close", json!({"session_id": session})).await.unwrap();
    tokio::time::sleep(Duration::from_secs(1)).await;
    let urls = pages(&chrome).await;
    assert!(urls.contains(&default_page) && urls.contains(&mine), "{urls:?}");

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// One Native Messaging frame, as Chrome writes it.
fn frame(message: &Value) -> Vec<u8> {
    let json = message.to_string();
    let mut out = (json.len() as u32).to_ne_bytes().to_vec();
    out.extend_from_slice(json.as_bytes());
    out
}

/// The host's next message with a `status`, skipping CDP.
async fn next_status(out: &mut tokio::process::ChildStdout) -> Value {
    use tokio::io::AsyncReadExt as _;
    loop {
        let mut length = [0u8; 4];
        tokio::time::timeout(Duration::from_secs(20), out.read_exact(&mut length)).await.expect("the host answers").unwrap();
        let mut body = vec![0u8; u32::from_ne_bytes(length) as usize];
        out.read_exact(&mut body).await.unwrap();
        let message: Value = serde_json::from_slice(&body).unwrap();
        if message.get("status").is_some() {
            return message;
        }
    }
}

/// Stands in for the extension: starts the real host, says hello, and returns its first status.
async fn hello(env: &TestEnv, hello: Value) -> (tokio::process::Child, Value) {
    let mut host = env
        .her(&["browser", "native-host"])
        .stdin(std::process::Stdio::piped())
        .stdout(std::process::Stdio::piped())
        .spawn()
        .unwrap();
    host.stdin.as_mut().unwrap().write_all(&frame(&json!({"hello": hello}))).await.unwrap();
    let status = next_status(host.stdout.as_mut().unwrap()).await;
    (host, status)
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn the_native_host_exits_cleanly_when_chrome_closes_its_read_end_first() {
    let env = TestEnv::new("manual", "[browser]\nextension = true\n").await;
    let home = env.home.path();
    let socket = home.join("run/her.sock");
    let (mut service, client, _demux) = serve(&env, &socket, None).await;
    let mut host = env
        .her(&["browser", "native-host"])
        .stdin(std::process::Stdio::piped())
        .stdout(std::process::Stdio::piped())
        .spawn()
        .unwrap();

    // Chrome can stop reading before closing its write end, even if a message is in flight.
    drop(host.stdout.take().unwrap());
    let mut input = host.stdin.take().unwrap();
    let message = json!({"hello": {"browser": "Chrome", "extension_version": "0.2.2", "bridge": {"min": 1, "max": 2}}});
    input.write_all(&frame(&message)).await.unwrap();
    let exited = tokio::time::timeout(Duration::from_secs(5), host.wait()).await.expect("the host exits").unwrap();
    drop(input);
    assert!(exited.success(), "the host exits cleanly: {exited}");
    let written = logs(home);
    assert!(written.contains("extension host stopped"), "{written}");
    assert!(!written.contains("Hermesh stopped"), "{written}");
    status_until(&client, "the extension disconnected", |s| s.get("extension").is_none()).await;

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn the_extension_and_her_agree_on_a_bridge_version_or_say_which_to_update() {
    let env = TestEnv::new("manual", "").await;
    let socket = env.home.path().join("run").join("her.sock");
    let mut service = env
        .her(&["serve", "--listen", &format!("unix://{}", socket.display())])
        .spawn()
        .unwrap();
    for _ in 0..1200 {
        if UnixStream::connect(&socket).await.is_ok() {
            break;
        }
        tokio::time::sleep(Duration::from_millis(25)).await;
    }
    let stream = UnixStream::connect(&socket).await.expect("the service listens");
    let (read, write) = stream.into_split();
    let (client, incoming) = Client::connect(read, write);
    native_init(&client).await;
    let _demux = Demux::spawn(incoming);
    let status = || async { client.request("browser/status", json!({})).await.unwrap() };

    // An extension newer than this her: held, not used, and the app is told to update.
    let future = her_browser::methods::BRIDGE + 1;
    let (mut host, said) =
        hello(&env, json!({"browser": "Google Chrome 999", "extension_version": "9.0.0", "bridge": {"min": future, "max": future}}))
            .await;
    assert_eq!(said["status"], "outdated", "{said}");
    assert_eq!(said["update"], "her", "{said}");
    let now = status().await;
    assert_eq!(now["extension"]["problem"], "update_her", "{now}");
    assert_eq!(now["extension"]["extension_version"], "9.0.0", "{now}");
    host.kill().await.unwrap();
    let _ = host.wait().await;
    let mut gone = Value::Null;
    for _ in 0..100 {
        gone = status().await;
        if gone.get("extension").is_none() {
            break;
        }
        tokio::time::sleep(Duration::from_millis(50)).await;
    }
    assert!(gone.get("extension").is_none(), "its status goes with it: {gone}");

    // An extension from before bridge versions speaks version 1, which this her still drives.
    let (mut host, said) = hello(&env, json!({"browser": "Google Chrome 141", "extension_version": "0.1.0"})).await;
    assert_eq!(said, json!({"status": "connected", "bridge": 1}), "{said}");
    let now = status().await;
    assert!(now["extension"].get("problem").is_none(), "{now}");
    host.kill().await.unwrap();

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// A service on a socket of its own, as Hermesh runs her: the host that `install --socket`
/// registered, started as Chrome starts it (the manifest's program, with the extension's origin
/// and none of our environment), reaches that service. Nothing listens on the home's socket.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn a_host_registered_for_a_socket_of_its_own_reaches_that_service() {
    let env = TestEnv::new("manual", "").await;
    let profile = env.work().join("chrome-profile");
    let sockets = tempfile::tempdir().unwrap();
    let socket = sockets.path().join("her.sock");
    let installed = env
        .her(&["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap(), "--socket", socket.to_str().unwrap()])
        .output()
        .await
        .unwrap();
    assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
    let manifest: Value =
        serde_json::from_str(&std::fs::read_to_string(profile.join("NativeMessagingHosts/com.hermesh.browser.json")).unwrap()).unwrap();
    let launcher = manifest["path"].as_str().unwrap().to_string();
    assert!(std::fs::read_to_string(&launcher).unwrap().contains(&format!("--socket '{}'", socket.display())));

    let mut service = env.her(&["serve", "--listen", &format!("unix://{}", socket.display())]).spawn().unwrap();
    for _ in 0..1200 {
        if UnixStream::connect(&socket).await.is_ok() {
            break;
        }
        tokio::time::sleep(Duration::from_millis(25)).await;
    }
    let stream = UnixStream::connect(&socket).await.expect("the service listens");
    let (read, write) = stream.into_split();
    let (client, incoming) = Client::connect(read, write);
    native_init(&client).await;
    let _demux = Demux::spawn(incoming);
    assert!(!env.home.path().join("run").join("her.sock").exists());

    let mut host = tokio::process::Command::new(&launcher)
        .arg(format!("chrome-extension://{EXTENSION_ID}/"))
        .env_clear()
        .env("HOME", env.user_home())
        .env("PATH", "/usr/bin:/bin")
        .stdin(std::process::Stdio::piped())
        .stdout(std::process::Stdio::piped())
        .kill_on_drop(true)
        .spawn()
        .unwrap();
    let hello = json!({"hello": {"browser": "Google Chrome 141", "extension_version": "0.2.1", "bridge": {"min": 1, "max": 2}}});
    host.stdin.as_mut().unwrap().write_all(&frame(&hello)).await.unwrap();
    let said = next_status(host.stdout.as_mut().unwrap()).await;
    assert_eq!(said["status"], "connected", "{said}");
    let status = status_until(&client, "the extension", |s| s.get("extension").is_some()).await;
    assert_eq!(status["extension"]["browser"], "Google Chrome 141", "{status}");
    assert_eq!(status["extension"]["extension_version"], "0.2.1", "{status}");

    host.kill().await.unwrap();
    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// Where no app brings the extension, as on a Linux machine: `install --folder` writes the one
/// her carries, a real Chrome loads it from that folder with the ID the host allows, and it
/// reaches the service through the host registered in the same step. The status names the
/// system, which the guide to adding the extension goes by.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn chrome_loads_the_extension_her_wrote_and_it_connects() {
    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };
    let env = TestEnv::new("manual", "").await;
    let socket = env.home.path().join("run").join("her.sock");
    let profile = env.work().join("chrome-profile");
    let folder = env.work().join("share").join("hermesh").join("chrome-extension");
    let (mut service, client, _demux) = serve(&env, &socket, None).await;
    let installed = env
        .her(&["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap(), "--folder", folder.to_str().unwrap()])
        .output()
        .await
        .unwrap();
    assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
    assert!(String::from_utf8_lossy(&installed.stdout).contains(&format!("extension: {}", folder.display())));
    let manifest: Value = serde_json::from_str(&std::fs::read_to_string(folder.join("manifest.json")).unwrap()).unwrap();

    let (_chrome, _chrome_process) = chrome_with_folder(&env, &profile, &chrome_exe, &folder).await;
    let status = status_until(&client, "the extension", |s| s.get("extension").is_some()).await;
    assert_eq!(status["extension"]["extension_version"], manifest["version"], "{status}");
    assert!(status["extension"].get("problem").is_none(), "{status}");
    assert_eq!(status["os"], std::env::consts::OS, "{status}");

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// her as Hermesh runs it on a machine, with no desktop app: the built-in browser stays off
/// until the console's switch turns it on (`browser.enabled = true`, through config/write), and
/// then a session opens a page in a Chrome of her own, here without a window, as on a server
/// without a display. browser/status names the program, for the console to show. The switch
/// off writes no `false`: the setting goes.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn the_consoles_switch_turns_the_built_in_browser_on_and_a_session_uses_it() {
    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };
    let env = TestEnv::new("bypass-permissions", "[browser]\nheadless = true\n").await;
    let socket = env.home.path().join("run").join("her.sock");
    let (mut service, client, demux) = serve(&env, &socket, None).await;
    let status = client.request("browser/status", json!({})).await.unwrap();
    assert_eq!(status["program"], chrome_exe.to_str().unwrap(), "{status}");
    let page = serve_page(
        "<title>Own</title><h1>In her own browser</h1>\
         <button onclick=\"document.body.insertAdjacentHTML('beforeend','<p>clicked it</p>')\">Go</button>",
    )
    .await;
    let cwd = env.workspace("builtin");
    let prompt = format!("[[mock:browser:{page}]] open it");

    // Off: no browser to open it in.
    let created = client.request("session/new", json!({"cwd": cwd})).await.unwrap();
    let session = created["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);
    let off = native_prompt(&client, &mut events, &session, &prompt, true).await;
    assert!(!off.text.contains("clicked it"), "{}", off.text);

    // The console's switch, on.
    let edit = |value: Value| json!({"layer": "user", "edits": [{"key_path": "browser.enabled", "value": value}]});
    client.request("config/write", edit(json!(true))).await.unwrap();
    let created = client.request("session/new", json!({"cwd": cwd})).await.unwrap();
    let session = created["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);
    let on = native_prompt(&client, &mut events, &session, &prompt, true).await;
    assert_eq!(on.end["type"], "task_completed", "{:?}", on.events);
    assert!(on.text.contains("clicked it"), "{}", on.text);
    let opened = tool_results(&on);
    assert!(opened.contains("In her own browser") && !opened.contains("the user's own browser"), "{opened}");

    // Off again: the setting goes, and the file keeps the rest.
    client.request("config/write", edit(Value::Null)).await.unwrap();
    let file = std::fs::read_to_string(env.home.path().join("config.toml")).unwrap();
    assert!(!file.contains("enabled") && file.contains("headless = true"), "{file}");

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// The user's own browser is the default, but its extension is not connected: a page opened
/// without naming a browser opens in the built-in one at once, instead of waiting for it.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn the_default_falls_back_to_the_built_in_browser_until_the_users_connects() {
    if her_browser::launch::find_executable().is_none() {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    }
    let env = TestEnv::new(
        "bypass-permissions",
        "[browser]\nheadless = true\nenabled = true\nextension = true\ndefault = \"yours\"\n",
    )
    .await;
    let socket = env.home.path().join("run").join("her.sock");
    let (mut service, client, demux) = serve(&env, &socket, None).await;
    let page = serve_page("<title>Fallback</title><h1>Opened in the built-in browser</h1>").await;
    let created = client.request("session/new", json!({"cwd": env.workspace("fallback")})).await.unwrap();
    let session = created["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);
    let turn = tokio::time::timeout(
        Duration::from_secs(60),
        native_prompt(&client, &mut events, &session, &format!("[[mock:default_browser:{page}]] default"), true),
    )
    .await
    .expect("the page opened without waiting for the user's browser");
    assert_eq!(turn.end["type"], "task_completed", "{:?}", turn.events);
    let opened = tool_results(&turn);
    assert!(opened.contains("Opened in the built-in browser") && !opened.contains("the user's own browser"), "{opened}");
    let status = client.request("browser/status", json!({})).await.unwrap();
    assert!(status["waiting"].as_array().is_none_or(|w| w.is_empty()), "nothing waits: {status}");

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// her on a Linux computer with a desktop, started as Hermesh starts it there: by a service of
/// the user's that began at boot, before anyone logged in, so her's own environment names no
/// display. Once someone logs in to the desktop, which puts its display in the user's systemd,
/// the built-in browser has a window to show, without her starting again.
#[cfg(target_os = "linux")]
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn the_built_in_browser_gets_a_window_once_someone_logs_in_to_the_desktop() {
    use std::os::unix::fs::PermissionsExt as _;
    let env = TestEnv::new("manual", "").await;
    // The user's systemd, standing in: its environment is the file beside it.
    let bin = env.home.path().join("bin");
    std::fs::create_dir_all(&bin).unwrap();
    let session = bin.join("session-environment");
    std::fs::write(&session, "HOME=/home/someone\n").unwrap();
    let systemctl = bin.join("systemctl");
    std::fs::write(&systemctl, format!("#!/bin/sh\n[ \"$1 $2\" = \"--user show-environment\" ] && cat '{}'\n", session.display())).unwrap();
    std::fs::set_permissions(&systemctl, std::fs::Permissions::from_mode(0o755)).unwrap();

    let socket = env.home.path().join("run").join("her.sock");
    let listen = format!("unix://{}", socket.display());
    let mut command = env.her(&["serve", "--listen", &listen]);
    command.env("PATH", format!("{}:{}", bin.display(), std::env::var("PATH").unwrap()));
    for name in ["DISPLAY", "WAYLAND_DISPLAY", "SSH_CONNECTION", "SSH_TTY"] {
        command.env_remove(name);
    }
    let mut service = command.spawn().unwrap();
    for _ in 0..1200 {
        if UnixStream::connect(&socket).await.is_ok() {
            break;
        }
        tokio::time::sleep(Duration::from_millis(25)).await;
    }
    let (read, write) = UnixStream::connect(&socket).await.expect("the service listens").into_split();
    let (client, incoming) = Client::connect(read, write);
    native_init(&client).await;
    let _demux = Demux::spawn(incoming);

    let status = client.request("browser/status", json!({})).await.unwrap();
    assert_eq!(status["window"], false, "nobody is logged in: {status}");
    std::fs::write(&session, "HOME=/home/someone\nDISPLAY=:0\nXAUTHORITY=/run/user/1000/gdm/Xauthority\n").unwrap();
    let status = client.request("browser/status", json!({})).await.unwrap();
    assert_eq!(status["window"], true, "someone logged in: {status}");

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

// ---- The tabs' lifetime and the connection's (browser-design §8.4.7) ----

/// A service on `socket`, and a client that follows the browsers' status.
async fn serve(env: &TestEnv, socket: &Path, program: Option<&Path>) -> (tokio::process::Child, Client, Demux) {
    let (service, client, demux) = serve_unwatched(env, socket, program).await;
    client.request("browser/status", json!({})).await.unwrap();
    (service, client, demux)
}

/// The same, with a client that has not asked about the browsers.
async fn serve_unwatched(env: &TestEnv, socket: &Path, program: Option<&Path>) -> (tokio::process::Child, Client, Demux) {
    let listen = format!("unix://{}", socket.display());
    let mut command = with_program(env, program, &["serve", "--listen", &listen]);
    let service = command.spawn().unwrap();
    for _ in 0..1200 {
        if UnixStream::connect(socket).await.is_ok() {
            break;
        }
        tokio::time::sleep(Duration::from_millis(25)).await;
    }
    let stream = UnixStream::connect(socket).await.expect("the service listens");
    let (read, write) = stream.into_split();
    let (client, incoming) = Client::connect(read, write);
    native_init(&client).await;
    (service, client, Demux::spawn(incoming))
}

/// `her args` from another copy of the program, as an update leaves one, or the usual one.
fn with_program(env: &TestEnv, program: Option<&Path>, args: &[&str]) -> tokio::process::Command {
    let usual = env.her(args);
    let Some(program) = program else { return usual };
    let mut command = tokio::process::Command::new(program);
    command.args(args);
    for (key, value) in usual.as_std().get_envs() {
        match value {
            Some(value) => command.env(key, value),
            None => command.env_remove(key),
        };
    }
    command.current_dir(env.work());
    command.kill_on_drop(true);
    command
}

/// A real Chrome on `profile` with the extension loaded from the repository.
async fn chrome_with_extension(env: &TestEnv, profile: &Path, chrome_exe: &Path) -> (std::sync::Arc<her_browser::cdp::Conn>, tokio::process::Child) {
    chrome_with_folder(env, profile, chrome_exe, &Path::new(env!("CARGO_MANIFEST_DIR")).join("../../apps/chrome-extension")).await
}

/// The same with the extension loaded from `folder`.
async fn chrome_with_folder(env: &TestEnv, profile: &Path, chrome_exe: &Path, folder: &Path) -> (std::sync::Arc<her_browser::cdp::Conn>, tokio::process::Child) {
    let wrapper = env.work().join("chrome-wrapped.sh");
    std::fs::write(&wrapper, format!("#!/bin/sh\nexec '{}' --enable-unsafe-extension-debugging \"$@\"\n", chrome_exe.display())).unwrap();
    std::fs::set_permissions(&wrapper, std::os::unix::fs::PermissionsExt::from_mode(0o755)).unwrap();
    let launched = ManagedLauncher
        .launch(&LaunchOptions {
            executable: Some(wrapper),
            user_data_dir: profile.to_path_buf(),
            headless: true,
            no_sandbox: false,
        })
        .await
        .expect("Chrome starts");
    let loaded = launched
        .conn
        .send(None, "Extensions.loadUnpacked", json!({"path": dunce::canonicalize(folder).unwrap()}))
        .await
        .expect("the extension loads");
    assert_eq!(loaded["id"], EXTENSION_ID);
    (launched.conn.clone(), launched.child.expect("a child process"))
}

/// Runs `expression` in a target of the extension: its worker, or a page of it.
async fn evaluate_in(chrome: &her_browser::cdp::Conn, target: &str, expression: &str) -> Value {
    let attached = chrome.send(None, "Target.attachToTarget", json!({"targetId": target, "flatten": true})).await.unwrap();
    let session = attached["sessionId"].as_str().unwrap().to_string();
    let result = chrome
        .send(Some(&session), "Runtime.evaluate", json!({"expression": expression, "awaitPromise": true, "returnByValue": true}))
        .await
        .unwrap();
    let _ = chrome.send(None, "Target.detachFromTarget", json!({"sessionId": session})).await;
    assert!(result.get("exceptionDetails").is_none(), "{expression}: {result}");
    result["result"]["value"].clone()
}

async fn worker(chrome: &her_browser::cdp::Conn, expression: &str) -> Value {
    // Right after the first attach to a worker, an evaluation can run before `chrome` is there.
    for _ in 0..100 {
        if worker_now(chrome, "typeof chrome").await == Some(json!("object")) {
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    let mut target = None;
    for _ in 0..100 {
        let targets = chrome.send(None, "Target.getTargets", json!({})).await.unwrap();
        target = targets["targetInfos"].as_array().unwrap().iter().find(|t| t["type"] == "service_worker" && t["url"].as_str().unwrap_or_default().contains(EXTENSION_ID)).cloned();
        if target.is_some() {
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    evaluate_in(chrome, target.expect("the extension's worker")["targetId"].as_str().unwrap(), expression).await
}

/// Runs `expression` in a target that may be coming or going: nothing until it answers.
async fn evaluate_now(chrome: &her_browser::cdp::Conn, target: &Value, expression: &str) -> Option<Value> {
    let attached = chrome.send(None, "Target.attachToTarget", json!({"targetId": target, "flatten": true})).await.ok()?;
    let session = attached["sessionId"].as_str()?.to_string();
    let result = chrome.send(Some(&session), "Runtime.evaluate", json!({"expression": expression, "awaitPromise": true, "returnByValue": true})).await.ok();
    let _ = chrome.send(None, "Target.detachFromTarget", json!({"sessionId": session})).await;
    let result = result?;
    if result.get("exceptionDetails").is_some() {
        return None;
    }
    Some(result["result"]["value"].clone())
}

/// The same in the worker, which may be restarting.
async fn worker_now(chrome: &her_browser::cdp::Conn, expression: &str) -> Option<Value> {
    let targets = chrome.send(None, "Target.getTargets", json!({})).await.ok()?;
    let target = targets["targetInfos"].as_array()?.iter().find(|t| t["type"] == "service_worker" && t["url"].as_str().unwrap_or_default().contains(EXTENSION_ID))?.clone();
    evaluate_now(chrome, &target["targetId"], expression).await
}

/// Developer mode on, as loading an extension from a folder has it for a user: without it, Chrome
/// disables an extension from a folder when it reloads.
async fn developer_mode(chrome: &her_browser::cdp::Conn) {
    let page = chrome.send(None, "Target.createTarget", json!({"url": "chrome://extensions", "background": true})).await.unwrap();
    let mut on = None;
    for _ in 0..100 {
        on = evaluate_now(chrome, &page["targetId"], "chrome.developerPrivate.updateProfileConfiguration({inDeveloperMode: true}).then(() => chrome.developerPrivate.getProfileConfiguration()).then(c => c.inDeveloperMode)").await;
        if on == Some(json!(true)) {
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    assert_eq!(on, Some(json!(true)), "developer mode");
    let _ = chrome.send(None, "Target.closeTarget", json!({"targetId": page["targetId"]})).await;
}

/// A copy of the extension's files, as the app keeps them in its own folder.
fn copy_extension(env: &TestEnv, name: &str) -> std::path::PathBuf {
    fn copy(from: &Path, to: &Path) {
        std::fs::create_dir_all(to).unwrap();
        for entry in std::fs::read_dir(from).unwrap() {
            let entry = entry.unwrap();
            let target = to.join(entry.file_name());
            if entry.file_type().unwrap().is_dir() {
                copy(&entry.path(), &target);
            } else {
                std::fs::copy(entry.path(), &target).unwrap();
            }
        }
    }
    let from = Path::new(env!("CARGO_MANIFEST_DIR")).join("../../apps/chrome-extension");
    let folder = env.work().join(name);
    std::fs::create_dir_all(&folder).unwrap();
    std::fs::copy(from.join("manifest.json"), folder.join("manifest.json")).unwrap();
    for part in ["_locales", "icons", "src"] {
        copy(&from.join(part), &folder.join(part));
    }
    folder
}

/// Sends a prompt without waiting for its turn.
async fn start_prompt(client: &Client, session: &str, text: &str) {
    let op = json!({"session_id": session, "op": {"type": "prompt", "input": [{"type": "text", "text": text}]}});
    client.request("session/op", op).await.unwrap();
}

/// What the model said until the task ended.
async fn said_until_done(events: &mut tokio::sync::mpsc::UnboundedReceiver<her_rpc::Incoming>) -> String {
    let mut said = String::new();
    loop {
        let incoming = common::recv(events).await;
        let event = incoming.params()["event"].clone();
        if event["type"] == "message_delta" {
            said.push_str(event["delta"]["text"].as_str().unwrap_or(""));
        }
        if event["type"] == "task_completed" {
            return said;
        }
        assert_ne!(event["type"], "task_failed", "{event}");
    }
}

/// Waits until the browsers' status passes `check`, and returns it.
async fn status_until(client: &Client, what: &str, check: impl Fn(&Value) -> bool) -> Value {
    let mut now = Value::Null;
    for _ in 0..300 {
        now = client.request("browser/status", json!({})).await.unwrap();
        if check(&now) {
            return now;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    panic!("timed out waiting for {what}: {now}");
}

fn tool_results(turn: &common::NativeTurn) -> String {
    turn.events.iter().filter(|e| e["type"] == "tool_completed").map(|e| e["result"].to_string()).collect::<Vec<_>>().join("\n")
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn the_agent_lets_go_of_its_tabs_and_finds_them_again() {
    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };
    let env = TestEnv::new("bypass-permissions", "[browser]\nextension = true\n").await;
    let socket = env.home.path().join("run").join("her.sock");
    let profile = env.work().join("chrome-profile");
    let (mut service, client, demux) = serve(&env, &socket, None).await;
    let installed = env.her(&["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap()]).output().await.unwrap();
    assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
    let (chrome, chrome_process) = chrome_with_extension(&env, &profile, &chrome_exe).await;
    let now = status_until(&client, "the extension", |s| s["extension"]["in_use"] == true).await;
    assert!(now["extension"]["browser"].as_str().unwrap().contains("Chrome"), "{now}");
    assert!(now["extension"]["instance"].is_string(), "{now}");

    let cwd = env.workspace("ext");
    let new = client.request("session/new", json!({"cwd": cwd})).await.unwrap();
    let session = new["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);
    let page = serve_page("<title>Kept</title><h1>Kept in the user's Chrome</h1>").await;
    let attached_now = |chrome: std::sync::Arc<her_browser::cdp::Conn>, url: String| async move {
        let targets = chrome.send(None, "Target.getTargets", json!({})).await.unwrap();
        targets["targetInfos"].as_array().unwrap().iter().find(|t| t["url"] == url.as_str()).map(|t| t["attached"] == true)
    };

    // A task opens a page. When it ends, the tab stays, with the session, and the debugger lets
    // go, so Chrome's bar goes.
    let turn = native_prompt(&client, &mut events, &session, &format!("[[mock:yours:{page}]] open"), true).await;
    assert_eq!(turn.end["type"], "task_completed", "{:?}", turn.events);
    assert!(turn.text.contains("Kept in the user's Chrome"), "{}", turn.text);
    let now = status_until(&client, "the tab, let go", |s| s["tabs"][&session][0]["url"] == page.as_str() && s["tabs"][&session][0].get("attached").is_none()).await;
    assert_eq!(now["tabs"][&session][0]["title"], "Kept", "{now}");
    for _ in 0..50 {
        if attached_now(chrome.clone(), page.clone()).await == Some(false) {
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    assert_eq!(attached_now(chrome.clone(), page.clone()).await, Some(false), "the debugger let go");

    // The next task finds it, under the same number, and is told that refs are gone.
    let turn = native_prompt(&client, &mut events, &session, "[[mock:yours_read:y1]] read", true).await;
    let results = tool_results(&turn);
    assert!(results.contains("Kept in the user's Chrome"), "{results}");
    assert!(results.contains("still open"), "{results}");

    // The host dies under the session: the extension starts another by itself, and the session
    // goes on with its tab.
    let hosts = std::process::Command::new("/usr/bin/pgrep").args(["-P", &chrome_process.id().unwrap().to_string(), "-f", "native-host"]).output().unwrap();
    let host = String::from_utf8_lossy(&hosts.stdout).lines().next().expect("the extension's host runs").to_string();
    let died = std::time::Instant::now();
    std::process::Command::new("/bin/kill").args(["-9", &host]).status().unwrap();
    status_until(&client, "the extension gone", |s| s.get("extension").is_none()).await;
    status_until(&client, "the extension back", |s| s["extension"]["in_use"] == true && s["tabs"][&session][0]["url"] == page.as_str()).await;
    eprintln!("the extension was back {} ms after its host died", died.elapsed().as_millis());
    assert!(died.elapsed() < Duration::from_secs(10), "{:?}", died.elapsed());
    let turn = native_prompt(&client, &mut events, &session, "[[mock:yours_read:y1]] read", true).await;
    assert!(tool_results(&turn).contains("Kept in the user's Chrome"), "{}", tool_results(&turn));

    // The app asks to see the tab: it comes to the front in its window.
    client.request("browser/reveal", json!({"session_id": session})).await.unwrap();
    let active = format!("chrome.tabs.query({{url: {}}}).then(t => t[0].active)", json!(page));
    let mut in_front = Value::Null;
    for _ in 0..50 {
        in_front = worker(&chrome, &active).await;
        if in_front == true {
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    assert_eq!(in_front, true);

    // The user closes Chrome's debugging bar: the agent keeps its hands off until allowed again.
    let tab = worker(&chrome, &format!("chrome.tabs.query({{url: {}}}).then(t => t[0].id)", json!(page))).await;
    worker(&chrome, &format!("chrome.debugger.onDetach.dispatch({{tabId: {tab}}}, 'canceled_by_user')")).await;
    status_until(&client, "the session revoked", |s| s["revoked"][0] == session.as_str()).await;
    let turn = native_prompt(&client, &mut events, &session, "[[mock:yours_read:y1]] read", true).await;
    assert!(tool_results(&turn).contains("took back control"), "{}", tool_results(&turn));
    client.request("browser/allow", json!({"session_id": session})).await.unwrap();
    let turn = native_prompt(&client, &mut events, &session, "[[mock:yours_read:y1]] read", true).await;
    assert!(tool_results(&turn).contains("Kept in the user's Chrome"), "{}", tool_results(&turn));

    // The extension's page: a task hands the page to the user, who says they are done there.
    let origin = format!("chrome-extension://{EXTENSION_ID}");
    let opened = chrome.send(None, "Target.createTarget", json!({"url": format!("{origin}/src/popup.html"), "background": true})).await.unwrap();
    let popup = opened["targetId"].as_str().unwrap().to_string();
    // A new target starts on a blank document: its page comes next.
    tokio::time::sleep(Duration::from_secs(1)).await;
    let op = json!({"session_id": session, "op": {"type": "prompt", "input": [{"type": "text", "text": "[[mock:handoff:sign in]] your turn"}]}});
    client.request("session/op", op).await.unwrap();
    loop {
        let incoming = common::recv(&mut events).await;
        let event = incoming.params()["event"].clone();
        if event["type"] == "approval_requested" {
            assert_eq!(event["own_browser"], true, "{event}");
            assert_eq!(event["summary"], "sign in", "{event}");
            assert_eq!(event["name"], "call_tool", "as a model runs the browser's tools: {event}");
            break;
        }
    }
    let waits = status_until(&client, "the session told to the extension", |_| true).await;
    assert!(waits["tabs"][&session].is_array(), "{waits}");
    let mut state = Value::Null;
    for _ in 0..50 {
        state = evaluate_in(&chrome, &popup, "chrome.runtime.sendMessage({get: 'state'})").await;
        if state["sessions"][0]["handoff"] == "sign in" {
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    assert_eq!(state["sessions"][0]["handoff"], "sign in", "{state}");
    assert_eq!(state["sessions"][0]["state"], "awaiting_approval", "{state}");
    assert_eq!(state["host"], "connected", "{state}");
    // The page was opened before the task asked: it says so by itself, and its button does it.
    let mut shown = Value::Null;
    for _ in 0..50 {
        shown = evaluate_in(
            &chrome,
            &popup,
            "({head: document.querySelector('.head')?.textContent === chrome.i18n.getMessage('waitingOne'), what: document.querySelector('.line.whole')?.textContent, done: document.querySelector('button.primary')?.textContent === chrome.i18n.getMessage('done')})",
        )
        .await;
        if shown == json!({"head": true, "what": "sign in", "done": true}) {
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    assert_eq!(shown, json!({"head": true, "what": "sign in", "done": true}));
    evaluate_in(&chrome, &popup, "document.querySelector('button.primary').click()").await;
    let mut said = String::new();
    loop {
        let incoming = common::recv(&mut events).await;
        let event = incoming.params()["event"].clone();
        if event["type"] == "message_delta" {
            said.push_str(event["delta"]["text"].as_str().unwrap_or(""));
        }
        if event["type"] == "task_completed" {
            break;
        }
        assert_ne!(event["type"], "task_failed", "{event}");
    }
    assert!(said.contains("handoff done") && said.contains("The user says they are done") && said.contains("Kept in the user's Chrome"), "{said}");

    // Another connection follows: the user offers a tab of their own from the extension, and the
    // app gives it to the session.
    let other = UnixStream::connect(&socket).await.unwrap();
    let (read, write) = other.into_split();
    let (app, mut requests) = Client::connect(read, write);
    native_init(&app).await;
    app.request("browser/status", json!({})).await.unwrap();
    let mine = serve_page("<title>Mine</title><h1>A page of the user's own</h1>").await;
    let created = chrome.send(None, "Target.createTarget", json!({"url": mine})).await.unwrap();
    chrome.send(None, "Target.activateTarget", json!({"targetId": created["targetId"]})).await.unwrap();
    tokio::time::sleep(Duration::from_millis(500)).await;
    evaluate_in(&chrome, &popup, "chrome.runtime.sendMessage({do: 'offer'})").await;
    let offered = loop {
        let incoming = common::next(&mut requests).await;
        if incoming.method() == "browser/request" {
            break incoming.params().clone();
        }
    };
    assert_eq!(offered["kind"], "tab_offered", "{offered}");
    assert_eq!(offered["title"], "Mine", "{offered}");
    client.request("browser/assign_tab", json!({"target_id": offered["target_id"], "session_id": session})).await.unwrap();
    status_until(&client, "the offered tab", |s| s["tabs"][&session].as_array().is_some_and(|t| t.iter().any(|t| t["title"] == "Mine"))).await;
    let turn = native_prompt(&client, &mut events, &session, "[[mock:yours_tabs:]] list", true).await;
    let listed = tool_results(&turn);
    assert!(listed.contains("Mine") && listed.contains("Kept"), "{listed}");
    assert!(listed.contains("tab y1") && listed.contains("tab y2"), "both, numbered: {listed}");

    // Back to the conversation, from the extension.
    evaluate_in(&chrome, &popup, &format!("chrome.runtime.sendMessage({{do: 'back', session: {}}})", json!(session))).await;
    let back = loop {
        let incoming = common::next(&mut requests).await;
        if incoming.method() == "browser/request" {
            break incoming.params().clone();
        }
    };
    assert_eq!(back, json!({"kind": "open_session", "session_id": session}));

    // The app closes them all.
    client.request("browser/close_tabs", json!({"session_id": session})).await.unwrap();
    status_until(&client, "no tabs", |s| s["tabs"].get(&session).is_none()).await;
    let urls = pages(&chrome).await;
    assert!(!urls.contains(&page) && !urls.contains(&mine), "{urls:?}");

    // The session is deleted: its tabs stay open, and are the user's now, out of its group.
    native_prompt(&client, &mut events, &session, &format!("[[mock:yours:{page}]] open"), true).await;
    status_until(&client, "the tab, let go", |s| s["tabs"][&session][0]["url"] == page.as_str() && s["tabs"][&session][0].get("attached").is_none()).await;
    let group = format!("chrome.tabs.query({{url: {}}}).then(t => t[0].groupId)", json!(page));
    assert_ne!(worker(&chrome, &group).await, -1, "in a group while the session has it");
    client.request("session/delete", json!({"session_id": session})).await.unwrap();
    status_until(&client, "no tabs", |s| s["tabs"].get(&session).is_none()).await;
    let mut grouped = Value::Null;
    for _ in 0..50 {
        grouped = worker(&chrome, &group).await;
        if grouped == -1 {
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    assert_eq!(grouped, -1, "out of the group");
    assert!(pages(&chrome).await.contains(&page), "the tab stays");

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// What the extension's page says, read until it says `title`; and what its one button is.
async fn page_says(chrome: &her_browser::cdp::Conn, popup: &str, title: &str, within: Duration) -> Value {
    let expression = format!(
        "({{head: document.querySelector('.head')?.textContent === chrome.i18n.getMessage({title:?}), button: document.querySelector('button.primary')?.textContent ?? null}})"
    );
    let deadline = std::time::Instant::now() + within;
    loop {
        let shown = evaluate_in(chrome, popup, &expression).await;
        if shown["head"] == true {
            return shown["button"].clone();
        }
        assert!(std::time::Instant::now() < deadline, "the page never said {title}: {shown}");
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
}

/// The toolbar's "!" is only worth it if the page explains it: a host that cannot start is quiet at
/// first, then asks for the user with one button, and that button brings the connection back.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn the_extensions_page_says_what_is_wrong_and_what_to_do() {
    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };
    let env = TestEnv::new("bypass-permissions", "[browser]\nextension = true\n").await;
    let profile = env.work().join("chrome-profile");
    let installed = env
        .her(&["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap()])
        .output()
        .await
        .unwrap();
    assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
    let manifest: Value =
        serde_json::from_str(&std::fs::read_to_string(profile.join("NativeMessagingHosts/com.hermesh.browser.json")).unwrap()).unwrap();
    let script = std::path::PathBuf::from(manifest["path"].as_str().unwrap());
    let working = std::fs::read(&script).unwrap();

    // No service runs: the host starts and says Hermesh is not open, which is not a problem.
    let (chrome, chrome_process) = chrome_with_extension(&env, &profile, &chrome_exe).await;
    let opened = chrome.send(None, "Target.createTarget", json!({"url": format!("chrome-extension://{EXTENSION_ID}/src/popup.html"), "background": true})).await.unwrap();
    let popup = opened["targetId"].as_str().unwrap().to_string();
    tokio::time::sleep(Duration::from_secs(1)).await;
    let button = page_says(&chrome, &popup, "statusNotOpen", Duration::from_secs(20)).await;
    assert_eq!(evaluate_in(&chrome, &popup, "chrome.i18n.getMessage('openApp')").await, button);
    assert_eq!(worker(&chrome, "chrome.action.getBadgeText({})").await, "", "nothing on the icon");

    // The host cannot start any more, and the one running dies.
    std::fs::write(&script, "#!/bin/sh\nexit 1\n").unwrap();
    let hosts = std::process::Command::new("/usr/bin/pgrep").args(["-P", &chrome_process.id().unwrap().to_string(), "-f", "native-host"]).output().unwrap();
    let host = String::from_utf8_lossy(&hosts.stdout).lines().next().expect("the extension's host runs").to_string();
    std::process::Command::new("/bin/kill").args(["-9", &host]).status().unwrap();

    // Quiet while reconnecting would still be normal.
    assert_eq!(page_says(&chrome, &popup, "statusConnecting", Duration::from_secs(5)).await, Value::Null);
    assert_eq!(worker(&chrome, "chrome.action.getBadgeText({})").await, "", "too early for the icon");

    // Past that, it asks: on the icon, and on the page with one button.
    let button = page_says(&chrome, &popup, "statusStuck", Duration::from_secs(15)).await;
    assert_eq!(evaluate_in(&chrome, &popup, "chrome.i18n.getMessage('retry')").await, button);
    assert_eq!(worker(&chrome, "chrome.action.getBadgeText({})").await, "!");

    // Repaired, and tried again: back to normal, with the icon clear.
    std::fs::write(&script, &working).unwrap();
    evaluate_in(&chrome, &popup, "document.querySelector('button.primary').click()").await;
    page_says(&chrome, &popup, "statusNotOpen", Duration::from_secs(20)).await;
    assert_eq!(worker(&chrome, "chrome.action.getBadgeText({})").await, "", "the icon clears");
}

/// The bug behind "the extension is not connected": the app was replaced while Chrome kept a host
/// of the old program, which the service of the new one refuses. The old host exits, the extension
/// starts the current one, and nobody has to do anything.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn replacing_the_program_restarts_the_host_by_itself() {
    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };
    let env = TestEnv::new("bypass-permissions", "[browser]\nextension = true\n").await;
    let socket = env.home.path().join("run").join("her.sock");
    let profile = env.work().join("chrome-profile");
    let usual = env.her(&[]).as_std().get_program().to_owned();
    let copy = |name: &str| {
        let dir = env.work().join(name);
        std::fs::create_dir_all(&dir).unwrap();
        let program = dir.join("her");
        std::fs::copy(&usual, &program).unwrap();
        program
    };
    let (old, new) = (copy("old"), copy("new"));
    let (mut service, client, demux) = serve(&env, &socket, Some(&old)).await;
    let install = |program: std::path::PathBuf| {
        let args = ["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap()];
        let mut command = with_program(&env, Some(&program), &args);
        async move {
            let installed = command.output().await.unwrap();
            assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
        }
    };
    install(old.clone()).await;
    let (chrome, _chrome_process) = chrome_with_extension(&env, &profile, &chrome_exe).await;
    status_until(&client, "the extension", |s| s["extension"]["in_use"] == true).await;
    let cwd = env.workspace("ext");
    let created = client.request("session/new", json!({"cwd": cwd})).await.unwrap();
    let session = created["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);
    let page = serve_page("<title>Through it</title><h1>Still here after the update</h1>").await;
    let turn = native_prompt(&client, &mut events, &session, &format!("[[mock:yours:{page}]] open"), true).await;
    assert!(turn.text.contains("Still here after the update"), "{}", turn.text);

    // The update: the old service stops, the launcher points at the new program, and the new
    // program's service starts. Chrome keeps the old host running meanwhile.
    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
    install(new.clone()).await;
    let updated = std::time::Instant::now();
    let (mut service, client, demux) = serve(&env, &socket, Some(&new)).await;

    // Nobody touches anything: it reconnects, and through the new program.
    let now = status_until(&client, "the extension back", |s| s["extension"]["in_use"] == true && s["tabs"][&session][0]["url"] == page.as_str()).await;
    eprintln!("the extension was back {} ms after the update", updated.elapsed().as_millis());
    assert!(updated.elapsed() < Duration::from_secs(20), "{:?}", updated.elapsed());
    assert!(now.get("refused").is_none(), "cleared once a host connects: {now}");
    let log = logs(env.home.path());
    assert_eq!(log.matches("refused an extension host").count(), 1, "the old host was refused, once: {log}");
    assert!(log.contains("exiting for the extension to start the current one"), "{log}");

    // The session comes back and finds its tab.
    client.request("session/resume", json!({"session_id": session})).await.unwrap();
    let mut events = demux.subscribe(&session);
    let turn = native_prompt(&client, &mut events, &session, "[[mock:yours_read:y1]] read", true).await;
    assert!(tool_results(&turn).contains("Still here after the update"), "{}", tool_results(&turn));
    assert!(pages(&chrome).await.contains(&page));

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn a_refused_host_exits_and_several_extensions_stay_apart() {
    let env = TestEnv::new("manual", "").await;
    let socket = env.home.path().join("run").join("her.sock");
    let (mut service, client, _demux) = serve(&env, &socket, None).await;
    let hello_as = |instance: &str, account: &str| json!({"browser": "Google Chrome 141", "extension_version": "0.2.0", "bridge": {"min": 1, "max": 2}, "instance": instance, "account": account});

    // A host of another program: refused, it exits, and the status says why until one connects.
    let usual = env.her(&[]).as_std().get_program().to_owned();
    let dir = env.work().join("old");
    std::fs::create_dir_all(&dir).unwrap();
    let old = dir.join("her");
    std::fs::copy(&usual, &old).unwrap();
    let mut stale = with_program(&env, Some(&old), &["browser", "native-host"])
        .stdin(std::process::Stdio::piped())
        .stdout(std::process::Stdio::piped())
        .spawn()
        .unwrap();
    stale.stdin.as_mut().unwrap().write_all(&frame(&json!({"hello": hello_as("stale", "")}))).await.unwrap();
    // Not `wait`, which closes stdin: the host must exit by itself, with Chrome still attached.
    let mut code = None;
    for _ in 0..1200 {
        code = stale.try_wait().unwrap();
        if code.is_some() {
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    assert_eq!(code.expect("the host exits").code(), Some(3), "the code of a refused host");
    let now = status_until(&client, "the reason", |s| s["refused"].is_string()).await;
    assert!(now["refused"].as_str().unwrap().contains("not her's extension host"), "{now}");

    // Two browsers or profiles: the first stays in use, the second never moves the agent.
    let (mut first, said) = hello(&env, hello_as("first", "me@work.example")).await;
    assert_eq!(said["status"], "connected", "{said}");
    let now = status_until(&client, "one extension", |s| s["extension"]["instance"] == "first").await;
    assert!(now.get("refused").is_none(), "{now}");
    assert_eq!(now["extension"]["account"], "me@work.example", "{now}");
    let (mut second, said) = hello(&env, hello_as("second", "me@home.example")).await;
    assert_eq!(said["status"], "connected", "{said}");
    let now = status_until(&client, "two extensions", |s| s["extensions"].as_array().is_some_and(|e| e.len() == 2)).await;
    assert_eq!(now["extension"]["instance"], "first", "{now}");
    assert_eq!(now["extensions"][1]["instance"], "second", "{now}");
    assert!(now["extensions"][1].get("in_use").is_none(), "{now}");

    // The user chooses the second, and it is kept. While it is away, the agent does not fall back
    // to the other account: nothing is in use, and the first is still listed.
    client.request("browser/use_extension", json!({"instance": "second"})).await.unwrap();
    let now = status_until(&client, "the second in use", |s| s["extension"]["instance"] == "second").await;
    assert_eq!(now["extensions"][1]["in_use"], true, "{now}");
    second.kill().await.unwrap();
    let _ = second.wait().await;
    let now = status_until(&client, "the second gone", |s| s.get("extension").is_none()).await;
    assert_eq!(now["extensions"][0]["instance"], "first", "{now}");
    assert!(env.home.path().join("browser/extension-in-use").exists());
    client.request("browser/use_extension", json!({"instance": "first"})).await.unwrap();
    status_until(&client, "the first in use", |s| s["extension"]["instance"] == "first").await;
    first.kill().await.unwrap();
    let _ = first.wait().await;

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// A host only waits for the service: it does not keep it running after the app quit.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn an_extension_host_does_not_keep_the_service_running() {
    let env = TestEnv::new("manual", "").await;
    let socket = env.home.path().join("run").join("her.sock");
    let mut service = env.her(&["serve", "--listen", &format!("unix://{}", socket.display()), "--idle-exit", "1"]).spawn().unwrap();
    for _ in 0..1200 {
        if UnixStream::connect(&socket).await.is_ok() {
            break;
        }
        tokio::time::sleep(Duration::from_millis(25)).await;
    }
    let (mut host, said) = hello(&env, json!({"browser": "Google Chrome 141", "extension_version": "0.2.0", "bridge": {"min": 1, "max": 2}})).await;
    assert_eq!(said["status"], "connected", "{said}");
    let exited = tokio::time::timeout(Duration::from_secs(30), service.wait()).await;
    assert!(exited.is_ok(), "the service stays up for a host");
    // The host says so, and waits for the next one.
    let said = next_status(host.stdout.as_mut().unwrap()).await;
    assert_eq!(said["status"], "waiting", "{said}");
    host.kill().await.unwrap();
}

/// The service stops under a connected browser, without warning: the host waits for the next one,
/// and the session finds its tab there.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn the_service_stopping_leaves_the_tabs_with_their_session() {
    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };
    let env = TestEnv::new("bypass-permissions", "[browser]\nextension = true\n").await;
    let socket = env.home.path().join("run").join("her.sock");
    let profile = env.work().join("chrome-profile");
    let (mut service, client, demux) = serve(&env, &socket, None).await;
    let installed = env.her(&["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap()]).output().await.unwrap();
    assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
    let (chrome, _chrome_process) = chrome_with_extension(&env, &profile, &chrome_exe).await;
    status_until(&client, "the extension", |s| s["extension"]["in_use"] == true).await;
    let cwd = env.workspace("ext");
    let created = client.request("session/new", json!({"cwd": cwd})).await.unwrap();
    let session = created["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);
    let page = serve_page("<title>Through it</title><h1>Still here after the restart</h1>").await;
    native_prompt(&client, &mut events, &session, &format!("[[mock:yours:{page}]] open"), true).await;

    service.kill().await.unwrap();
    let _ = service.wait().await;
    let stopped = std::time::Instant::now();
    let (mut service, client, demux) = serve(&env, &socket, None).await;
    status_until(&client, "the extension back", |s| s["extension"]["in_use"] == true && s["tabs"][&session][0]["url"] == page.as_str()).await;
    eprintln!("the extension was back {} ms after the service stopped", stopped.elapsed().as_millis());
    assert!(stopped.elapsed() < Duration::from_secs(20), "{:?}", stopped.elapsed());

    client.request("session/resume", json!({"session_id": session})).await.unwrap();
    let mut events = demux.subscribe(&session);
    let turn = native_prompt(&client, &mut events, &session, "[[mock:yours_read:y1]] read", true).await;
    let results = tool_results(&turn);
    assert!(results.contains("Still here after the restart") && results.contains("still open"), "{results}");
    assert!(pages(&chrome).await.contains(&page));

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// The connection drops during a call: what it did is not known, so it is not repeated by itself,
/// and the agent hears that.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn a_connection_lost_during_a_call_says_it_may_have_happened() {
    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };
    let env = TestEnv::new("bypass-permissions", "[browser]\nextension = true\n").await;
    let socket = env.home.path().join("run").join("her.sock");
    let profile = env.work().join("chrome-profile");
    let (mut service, client, demux) = serve(&env, &socket, None).await;
    let installed = env.her(&["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap()]).output().await.unwrap();
    assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
    let (chrome, chrome_process) = chrome_with_extension(&env, &profile, &chrome_exe).await;
    status_until(&client, "the extension", |s| s["extension"]["in_use"] == true).await;
    let cwd = env.workspace("ext");
    let created = client.request("session/new", json!({"cwd": cwd})).await.unwrap();
    let session = created["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);

    // A page that never finishes loading keeps the call open.
    let busy = serve_page("<title>Busy</title><script>for(;;);</script>").await;
    start_prompt(&client, &session, &format!("[[mock:yours:{busy}]] open")).await;
    for _ in 0..200 {
        if pages(&chrome).await.contains(&busy) {
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    tokio::time::sleep(Duration::from_millis(500)).await;
    let hosts = std::process::Command::new("/usr/bin/pgrep").args(["-P", &chrome_process.id().unwrap().to_string(), "-f", "native-host"]).output().unwrap();
    let host = String::from_utf8_lossy(&hosts.stdout).lines().next().expect("the extension's host runs").to_string();
    std::process::Command::new("/bin/kill").args(["-9", &host]).status().unwrap();
    let said = said_until_done(&mut events).await;
    assert!(said.contains("may or may not have taken effect"), "{said}");

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// A call for the user's browser while it is not connected: it waits while a client can tell the
/// user, who can say not this time; with nobody to tell, and no browser ever seen, it says so.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn a_task_waits_for_the_users_browser_while_someone_can_tell_them() {
    let env = TestEnv::new("bypass-permissions", "[browser]\nextension = true\n").await;
    let socket = env.home.path().join("run").join("her.sock");
    let (mut service, client, demux) = serve_unwatched(&env, &socket, None).await;
    let cwd = env.workspace("ext");
    let created = client.request("session/new", json!({"cwd": cwd})).await.unwrap();
    let session = created["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);
    let turn = native_prompt(&client, &mut events, &session, "[[mock:yours:http://127.0.0.1:9/]] open", true).await;
    assert!(tool_results(&turn).contains("is not connected"), "{}", tool_results(&turn));

    // Now the client follows the browsers: the same call waits, and the user is the one to end it.
    client.request("browser/status", json!({})).await.unwrap();
    start_prompt(&client, &session, "[[mock:yours:http://127.0.0.1:9/]] open").await;
    status_until(&client, "the session waiting", |s| s["waiting"][0] == session.as_str()).await;
    tokio::time::sleep(Duration::from_secs(1)).await;
    let now = client.request("browser/status", json!({})).await.unwrap();
    assert_eq!(now["waiting"][0], session.as_str(), "it goes on waiting: {now}");
    client.request("browser/cancel_wait", json!({"session_id": session})).await.unwrap();
    let said = said_until_done(&mut events).await;
    assert!(said.contains("chose not to use"), "{said}");
    status_until(&client, "nothing waiting", |s| s.get("waiting").is_none()).await;

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// The app updates the extension's folder, and Chrome runs the old code until told: the extension
/// sees the new build and reloads, not while the agent uses a tab, and the tabs stay their session's.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn a_new_build_in_the_folder_reloads_the_extension_once_nothing_is_in_use() {
    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };
    let env = TestEnv::new("bypass-permissions", "[browser]\nextension = true\n").await;
    let socket = env.home.path().join("run").join("her.sock");
    let profile = env.work().join("chrome-profile");
    let folder = copy_extension(&env, "extension");
    std::fs::write(folder.join("build.json"), r#"{"build":"one"}"#).unwrap();
    let (mut service, client, demux) = serve(&env, &socket, None).await;
    let installed = env.her(&["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap()]).output().await.unwrap();
    assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
    let (chrome, _chrome_process) = chrome_with_folder(&env, &profile, &chrome_exe, &folder).await;
    developer_mode(&chrome).await;
    status_until(&client, "the extension", |s| s["extension"]["in_use"] == true).await;
    let cwd = env.workspace("ext");
    let created = client.request("session/new", json!({"cwd": cwd})).await.unwrap();
    let session = created["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);
    let page = serve_page("<title>Kept</title><h1>Kept across the update</h1>").await;
    native_prompt(&client, &mut events, &session, &format!("[[mock:yours:{page}]] open"), true).await;
    status_until(&client, "the tab, let go", |s| s["tabs"][&session][0].get("attached").is_none() && s["tabs"][&session][0]["url"] == page.as_str()).await;
    // Marks this worker; a new one does not have it.
    worker(&chrome, "globalThis.herBefore = true").await;

    // A task uses the tab: the new build waits.
    start_prompt(&client, &session, "[[mock:yours_hold:6000]] hold").await;
    status_until(&client, "the tab in use", |s| s["tabs"][&session][0]["attached"] == true).await;
    // Replaced whole, as the app does it.
    let fresh = copy_extension(&env, "extension.new");
    std::fs::write(fresh.join("build.json"), r#"{"build":"two"}"#).unwrap();
    std::fs::rename(&folder, env.work().join("extension.old")).unwrap();
    std::fs::rename(&fresh, &folder).unwrap();
    worker(&chrome, "chrome.alarms.onAlarm.dispatch({name: 'her-connect'})").await;
    tokio::time::sleep(Duration::from_millis(1500)).await;
    assert_eq!(worker(&chrome, "globalThis.herBefore === true").await, true, "reloaded with a tab in use");
    assert!(said_until_done(&mut events).await.contains("held"));

    // The task ended, and the extension's next look takes the update, by itself.
    let waited = std::time::Instant::now();
    let mut reloaded = false;
    // A slow runner can take well over the usual alarm period before the next look.
    while waited.elapsed() < Duration::from_secs(90) {
        if worker_now(&chrome, "globalThis.herBefore === undefined").await == Some(json!(true)) {
            reloaded = true;
            break;
        }
        tokio::time::sleep(Duration::from_millis(200)).await;
    }
    assert!(reloaded, "the worker never reloaded");
    eprintln!("reloaded {} ms after the task ended", waited.elapsed().as_millis());
    status_until(&client, "the extension back, with the tab", |s| s["extension"]["in_use"] == true && s["tabs"][&session][0]["url"] == page.as_str()).await;
    assert_eq!(worker(&chrome, "chrome.storage.local.get('herCarried').then(v => v.herCarried === undefined)").await, true);
    let turn = native_prompt(&client, &mut events, &session, "[[mock:yours_read:y1]] read", true).await;
    assert!(tool_results(&turn).contains("Kept across the update"), "{}", tool_results(&turn));

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// Chrome restarts a stopped worker from the new files, under the manifest it loaded before: no
/// storage, and no identity. It still works, and reloads into the new manifest.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn new_code_under_an_older_manifest_reloads_into_the_new_one() {
    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };
    let env = TestEnv::new("bypass-permissions", "[browser]\nextension = true\n").await;
    let socket = env.home.path().join("run").join("her.sock");
    let profile = env.work().join("chrome-profile");
    let folder = copy_extension(&env, "extension");
    let current = std::fs::read_to_string(folder.join("manifest.json")).unwrap();
    let mut older: Value = serde_json::from_str(&current).unwrap();
    older["version"] = json!("0.1.0");
    older["permissions"] = json!(["debugger", "nativeMessaging", "tabs", "tabGroups", "alarms"]);
    older.as_object_mut().unwrap().remove("default_locale");
    older["action"].as_object_mut().unwrap().remove("default_popup");
    std::fs::write(folder.join("manifest.json"), older.to_string()).unwrap();
    let locales = env.work().join("locales-later");
    std::fs::rename(folder.join("_locales"), &locales).unwrap();

    let (mut service, client, _demux) = serve(&env, &socket, None).await;
    let installed = env.her(&["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap()]).output().await.unwrap();
    assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
    let (chrome, _chrome_process) = chrome_with_folder(&env, &profile, &chrome_exe, &folder).await;
    developer_mode(&chrome).await;
    let now = status_until(&client, "the extension", |s| s["extension"]["in_use"] == true).await;
    assert_eq!(now["extension"]["extension_version"], "0.1.0", "{now}");
    assert_eq!(worker(&chrome, "typeof chrome.storage").await, "undefined");

    // The update arrives: the next look finds it, without storage to carry anything in.
    std::fs::rename(&locales, folder.join("_locales")).unwrap();
    std::fs::write(folder.join("manifest.json"), &current).unwrap();
    worker(&chrome, "chrome.alarms.onAlarm.dispatch({name: 'her-connect'})").await;
    let version = serde_json::from_str::<Value>(&current).unwrap()["version"].clone();
    let now = status_until(&client, "the new version", |s| s["extension"]["extension_version"] == version && s["extension"]["in_use"] == true).await;
    assert!(now["extension"]["instance"].is_string(), "{now}");
    let mut ready = None;
    for _ in 0..50 {
        ready = worker_now(&chrome, "typeof chrome.storage").await;
        if ready == Some(json!("object")) {
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    assert_eq!(ready, Some(json!("object")));

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// A sub-agent works for the conversation: its tabs are the conversation's in the user's browser,
/// stay when it ends, and the conversation finds them.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn a_sub_agents_tabs_stay_with_the_conversation() {
    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };
    let env = TestEnv::new("bypass-permissions", "[browser]\nextension = true\n").await;
    let socket = env.home.path().join("run").join("her.sock");
    let profile = env.work().join("chrome-profile");
    let (mut service, client, demux) = serve(&env, &socket, None).await;
    let installed = env.her(&["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap()]).output().await.unwrap();
    assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
    let (chrome, _chrome_process) = chrome_with_extension(&env, &profile, &chrome_exe).await;
    status_until(&client, "the extension", |s| s["extension"]["in_use"] == true).await;
    let cwd = env.workspace("ext");
    let created = client.request("session/new", json!({"cwd": cwd})).await.unwrap();
    let session = created["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);
    let page = serve_page("<title>From the agent</title><h1>Opened by a sub-agent</h1>").await;

    let turn = native_prompt(&client, &mut events, &session, &format!("[[mock:yours_agent:{page}]] delegate"), true).await;
    assert!(turn.text.contains("Opened by a sub-agent"), "{}", turn.text);
    let now = status_until(&client, "the tab, let go, under the conversation", |s| s["tabs"][&session][0]["url"] == page.as_str() && s["tabs"][&session][0].get("attached").is_none()).await;
    assert_eq!(now["tabs"].as_object().unwrap().len(), 1, "{now}");
    assert!(pages(&chrome).await.contains(&page));

    let turn = native_prompt(&client, &mut events, &session, "[[mock:yours_tabs:]] list", true).await;
    assert!(tool_results(&turn).contains("From the agent"), "{}", tool_results(&turn));

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// The name of the tab group `url`'s tab is in, read until it is `name`.
async fn group_named(chrome: &her_browser::cdp::Conn, url: &str, name: &str) {
    let read = format!("chrome.tabs.query({{url: {}}}).then(t => t[0] && t[0].groupId !== -1 ? chrome.tabGroups.get(t[0].groupId).then(g => g.title) : null)", json!(url));
    let mut now = Value::Null;
    for _ in 0..100 {
        now = worker(chrome, &read).await;
        if now == name {
            return;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    panic!("the group of {url} was never named {name:?}: {now}");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn a_tab_group_is_named_for_the_users_latest_words() {
    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };
    let env = TestEnv::new("bypass-permissions", "[browser]\nextension = true\n").await;
    let socket = env.home.path().join("run").join("her.sock");
    let profile = env.work().join("chrome-profile");
    let (mut service, client, demux) = serve(&env, &socket, None).await;
    let installed = env.her(&["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap()]).output().await.unwrap();
    assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
    let (chrome, _chrome_process) = chrome_with_extension(&env, &profile, &chrome_exe).await;
    status_until(&client, "the extension", |s| s["extension"]["in_use"] == true).await;

    // A session goes on from one task to the next in the same tab: its group follows.
    let cwd = env.workspace("ext");
    let created = client.request("session/new", json!({"cwd": cwd})).await.unwrap();
    let session = created["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);
    let page = serve_page("<title>Flights</title><h1>Flights</h1>").await;
    native_prompt(&client, &mut events, &session, &format!("查一下去东京的机票\n[[mock:yours:{page}]]"), true).await;
    group_named(&chrome, &page, "查一下去东京的机票").await;
    native_prompt(&client, &mut events, &session, "再看看那边的酒店\n[[mock:yours_read:y1]]", true).await;
    group_named(&chrome, &page, "再看看那边的酒店").await;

    // So does the group of a conversation with an assistant, which the session list leaves out.
    let bot = client.request("bots/create", json!({"name": "助手", "avatar": {"kind": "mono", "hue": "teal"}})).await.unwrap();
    let opened = client.request("bots/open", json!({"bot_id": bot["bot"]["id"]})).await.unwrap();
    let chat = opened["session_id"].as_str().unwrap().to_string();
    let mut chat_events = demux.subscribe(&chat);
    let other = serve_page("<title>Weather</title><h1>Weather</h1>").await;
    native_prompt(&client, &mut chat_events, &chat, &format!("明天天气怎么样\n[[mock:yours:{other}]]"), true).await;
    group_named(&chrome, &other, "明天天气怎么样").await;
    native_prompt(&client, &mut chat_events, &chat, "那后天呢\n[[mock:yours_read:y1]]", true).await;
    group_named(&chrome, &other, "那后天呢").await;
    group_named(&chrome, &page, "再看看那边的酒店").await;

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// Unwatched tasks survive a service restart once an extension has been seen, browser activity
/// pulls the extension out of exponential backoff, and a real Chrome exit logs cleanly and
/// still reports the extension as disconnected without launching Chrome.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn extension_reconnects_after_restart_and_activity_and_reports_true_chrome_exit() {
    use std::os::unix::fs::PermissionsExt as _;

    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };
    let env = TestEnv::new("manual", "[browser]\nextension = true\n").await;
    let home = env.home.path().to_path_buf();
    let socket = home.join("run").join("her.sock");
    let profile = env.work().join("chrome-profile");
    let (mut service, client, demux) = serve_unwatched(&env, &socket, None).await;
    let installed = env.her(&["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap()]).output().await.unwrap();
    assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
    let (chrome, mut chrome_process) = chrome_with_extension(&env, &profile, &chrome_exe).await;
    wait_for("the extension host to connect", || logs(&home).contains("extension host connected")).await;

    let cwd = env.workspace("ext");
    let created = client.request("session/new", json!({"cwd": cwd})).await.unwrap();
    let session = created["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);
    let page1 = serve_page("<title>First</title><h1>Before restart</h1>").await;
    let turn = native_prompt(&client, &mut events, &session, &format!("[[mock:yours:{page1}]] open"), true).await;
    assert!(tool_results(&turn).contains("Before restart"), "{}", tool_results(&turn));
    assert!(home.join("browser/extension-seen").exists());

    // 1. Service restarts while unwatched: the next call waits for the extension instead of failing immediately.
    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
    let (mut service, client, demux) = serve_unwatched(&env, &socket, None).await;
    let created = client.request("session/new", json!({"cwd": cwd})).await.unwrap();
    let session = created["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);
    let page2 = serve_page("<title>Second</title><h1>After restart</h1>").await;
    let turn = native_prompt(&client, &mut events, &session, &format!("[[mock:yours:{page2}]] open"), true).await;
    assert!(tool_results(&turn).contains("After restart"), "{}", tool_results(&turn));

    // 2. Native host fails repeatedly into exponential backoff (1s + 2s + 4s -> 8s): new tab wakes it up quickly.
    let launcher = home.join("browser/native-host");
    let real_launcher = std::fs::read(&launcher).unwrap();
    let broken = home.join("browser/native-host.broken");
    std::fs::write(&broken, "#!/bin/sh\nexit 1\n").unwrap();
    std::fs::set_permissions(&broken, std::fs::Permissions::from_mode(0o755)).unwrap();
    std::fs::rename(&broken, &launcher).unwrap();
    let hosts = std::process::Command::new("/usr/bin/pgrep")
        .args(["-P", &chrome_process.id().unwrap().to_string(), "-f", "native-host"])
        .output()
        .unwrap();
    let stdout = String::from_utf8_lossy(&hosts.stdout);
    let pids: Vec<&str> = stdout.lines().filter(|s| !s.is_empty()).collect();
    assert!(!pids.is_empty(), "the extension's host runs");
    for pid in pids {
        let _ = std::process::Command::new("/bin/kill").args(["-9", pid]).status();
    }
    tokio::time::sleep(Duration::from_secs(9)).await;

    let restored = home.join("browser/native-host.restored");
    std::fs::write(&restored, &real_launcher).unwrap();
    std::fs::set_permissions(&restored, std::fs::Permissions::from_mode(0o755)).unwrap();
    std::fs::rename(&restored, &launcher).unwrap();
    let before_connects = logs(&home).matches("extension host connected").count();
    let wake_page = serve_page("<title>Wake</title><p>activity</p>").await;
    let woken = std::time::Instant::now();
    chrome.send(None, "Target.createTarget", json!({"url": wake_page})).await.unwrap();
    let mut reconnected = false;
    while woken.elapsed() < Duration::from_secs(4) {
        if logs(&home).matches("extension host connected").count() > before_connects {
            reconnected = true;
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    assert!(reconnected, "browser activity did not reconnect out of backoff within 4s");
    let recovered = serve_page("<title>Recovered</title><h1>After browser activity</h1>").await;
    let turn = native_prompt(&client, &mut events, &session, &format!("[[mock:yours:{recovered}]] open"), true).await;
    assert!(tool_results(&turn).contains("After browser activity"), "{}", tool_results(&turn));

    // 3. Real Chrome exit: native-host stops cleanly without false "Hermesh stopped", and unwatched calls report NO_EXTENSION.
    let before_stopped = logs(&home).matches("extension host stopped").count();
    let before_hermesh_stopped = logs(&home).matches("Hermesh stopped").count();
    let _ = chrome.send(None, "Browser.close", json!({})).await;
    let exited = tokio::time::timeout(Duration::from_secs(10), chrome_process.wait()).await.expect("Chrome quits").unwrap();
    assert!(exited.success(), "Chrome exits cleanly: {exited}");
    wait_for("extension host stopped after Chrome exit", || {
        logs(&home).matches("extension host stopped").count() > before_stopped
    })
    .await;
    let all_logs = logs(&home);
    assert_eq!(
        all_logs.matches("Hermesh stopped").count(),
        before_hermesh_stopped,
        "Chrome exit must not log Hermesh stopped: {all_logs}"
    );

    let page3 = serve_page("<title>Gone</title>").await;
    let turn = native_prompt(&client, &mut events, &session, &format!("[[mock:yours:{page3}]] open"), true).await;
    assert!(tool_results(&turn).contains("extension is not connected"), "{}", tool_results(&turn));

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

/// Real isolated temporary Chrome profile + real Her conversation (`bots/open`) E2E test for
/// `site_login` **input card** filling directly into a bound local Chrome login form:
/// - Does NOT switch `browser.default` (`builtin` stays `builtin`).
/// - Shows trusted `site_login` input card with verified origin, Chrome browser label, bound tab,
///   and DOM-inspected fields (no takeover substitute, no new model-callable collection APIs).
/// - Blocks snapshot, screenshot, script (`browser_eval`), console, wait, and act both while the
///   card is open AND after filling while the filled document stays loaded.
/// - Fills bound Chrome inputs once with zero auto-submit (`submits == 0`) and one-time consumption.
/// - Invalidates immediately on cancel (`decline`), navigation, SPA `pushState` jump, and disconnect.
/// - Rejects cross-origin iframes, generic non-login forms, and CAPTCHA pages explicitly.
/// - Leaks ZERO dummy credentials across all RPC events, session history, and all files under `HER_HOME`.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn chrome_site_login_input_card_fills_once_with_isolation_and_zero_leakage() {
    use std::sync::Arc;
    use std::sync::atomic::{AtomicUsize, Ordering};

    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };

    const DUMMY_EMAIL: &str = "dummy-chrome-card@example.test";
    const DUMMY_PASS: &str = "DUMMY_CHROME_PASS_CANARY_9x4q2m";

    let submits = Arc::new(AtomicUsize::new(0));
    let submits_srv = submits.clone();
    let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let port = listener.local_addr().unwrap().port();
    let origin = format!("http://127.0.0.1:{port}");
    let localhost_origin = format!("http://localhost:{port}");

    tokio::spawn(async move {
        while let Ok((mut stream, _)) = listener.accept().await {
            let submits_srv = submits_srv.clone();
            let localhost_origin = localhost_origin.clone();
            tokio::spawn(async move {
                let mut buf = vec![0u8; 8192];
                let n = tokio::io::AsyncReadExt::read(&mut stream, &mut buf).await.unwrap_or(0);
                let req = String::from_utf8_lossy(&buf[..n]);
                let path = req.split_whitespace().nth(1).unwrap_or("/");
                if path.starts_with("/submit") {
                    submits_srv.fetch_add(1, Ordering::SeqCst);
                }
                let body = match path {
                    "/login" => r#"<!doctype html><html><head><title>Fixture Chrome Sign In</title></head><body>
                        <form id="f" action="/submit" method="post">
                          <label for="u">Email</label><input id="u" name="email" type="email" autocomplete="username">
                          <label for="p">Password</label><input id="p" name="password" type="password" autocomplete="current-password">
                          <button type="submit">Sign In</button>
                        </form>
                        <script>
                          window.__inputEvents = [];
                          for (const id of ['u', 'p']) {
                            document.getElementById(id).addEventListener('input', () => window.__inputEvents.push(id));
                          }
                        </script>
                      </body></html>"#.to_string(),
                    "/after" | "/submit" => "<!doctype html><html><head><title>Signed In Home</title></head><body><h1>Welcome Dashboard</h1></body></html>".to_string(),
                    "/login-stay" => r#"<!doctype html><html><head><title>Fixture Stay Sign In</title></head><body>
                        <form id="f" onsubmit="event.preventDefault(); document.getElementById('err').textContent='Invalid password';">
                          <label for="u">Email</label><input id="u" name="email" type="email" autocomplete="username">
                          <label for="p">Password</label><input id="p" name="password" type="password" autocomplete="current-password">
                          <button type="submit">Sign In</button>
                          <p id="err"></p>
                        </form>
                        <script>
                          window.__inputEvents = [];
                          for (const id of ['u', 'p']) {
                            document.getElementById(id).addEventListener('input', () => window.__inputEvents.push(id));
                            document.getElementById(id).addEventListener('change', () => window.__inputEvents.push(id + ':change'));
                          }
                        </script>
                      </body></html>"#.to_string(),
                    "/captcha" => r#"<!doctype html><html><head><title>Captcha Gate</title></head><body>
                        <div class="g-recaptcha" data-sitekey="dummy-sitekey"></div>
                        <form><label for="p">Password</label><input id="p" type="password"></form>
                      </body></html>"#.to_string(),
                    "/generic" => r#"<!doctype html><html><head><title>Notes</title></head><body>
                        <form><label for="n">Feedback</label><input id="n" name="note" type="text"></form>
                      </body></html>"#.to_string(),
                    "/iframe" => format!(r#"<!doctype html><html><head><title>Iframe Host</title></head><body>
                        <iframe src="{localhost_origin}/login" width="400" height="300"></iframe>
                      </body></html>"#),
                    _ => "<!doctype html><html><head><title>Other</title></head><body>OK</body></html>".to_string(),
                };
                let resp = format!(
                    "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                    body.len()
                );
                let _ = stream.write_all(resp.as_bytes()).await;
            });
        }
    });

    // Built-in browser stays the default (`default = "builtin"`): never switch default browser!
    let cfg = format!(
        "[browser]\nenabled = true\nheadless = true\nexecutable = {:?}\nextension = true\ndefault = \"builtin\"\nscript_enabled = true\n",
        chrome_exe.display().to_string()
    );
    let env = TestEnv::new("bypass-permissions", &cfg).await;
    let home = env.home.path().to_path_buf();
    let socket = home.join("run").join("her.sock");
    let profile = env.work().join("chrome-profile");
    let (mut service, client, demux) = serve(&env, &socket, None).await;
    let installed = env
        .her(&["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap()])
        .output()
        .await
        .unwrap();
    assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
    let (chrome, mut chrome_process) = chrome_with_extension(&env, &profile, &chrome_exe).await;
    status_until(&client, "the extension", |s| s["extension"]["in_use"] == true).await;

    // Open the real Her conversation entry point (`bots/subscribe` -> `bots/open`).
    let listed = client.request("bots/subscribe", Value::Null).await.unwrap();
    let bot_id = listed["bots"][0]["id"].as_str().unwrap().to_string();
    let opened = client
        .request(
            "bots/open",
            json!({"bot_id": bot_id, "events": {"exclude": ["text_delta", "thinking_delta", "tool_call_delta", "tool_progress"]}}),
        )
        .await
        .unwrap();
    let session = opened["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);
    let mut all_events: Vec<Value> = Vec::new();
    let schema = common::SchemaCheck::new(&["Card"]);

    async fn read_turn(
        events: &mut her_rpc::IncomingRx,
        all_events: &mut Vec<Value>,
    ) -> Vec<Value> {
        let mut turn = Vec::new();
        loop {
            let msg = tokio::time::timeout(Duration::from_secs(30), events.recv())
                .await
                .expect("timed out waiting for turn event")
                .expect("event stream closed");
            let ev = msg.params()["event"].clone();
            all_events.push(ev.clone());
            let done = matches!(ev["type"].as_str(), Some("task_completed" | "task_failed" | "task_interrupted"));
            turn.push(ev);
            if done {
                return turn;
            }
        }
    }

    async fn send_bot(
        client: &Client,
        events: &mut her_rpc::IncomingRx,
        all_events: &mut Vec<Value>,
        session: &str,
        text: &str,
    ) -> Vec<Value> {
        client
            .request("session/op", json!({"session_id": session, "op": {"type": "prompt", "input": [{"type": "text", "text": text}]}}))
            .await
            .unwrap();
        read_turn(events, all_events).await
    }

    fn shown_card(turn: &[Value]) -> Value {
        turn.iter()
            .find_map(|e| {
                (e["type"] == "tool_completed"
                    && e["result"]["tool_name"] == "send_to_user"
                    && e["result"]["is_error"] == false
                    && e["result"]["details"]["card"].is_object())
                    .then(|| e["result"]["details"]["card"].clone())
            })
            .unwrap_or_else(|| panic!("expected a card in turn: {turn:#?}"))
    }

    fn sent_texts(turn: &[Value]) -> Vec<String> {
        turn.iter()
            .filter(|e| e["type"] == "tool_started" && e["name"] == "send_to_user")
            .filter_map(|e| e["args"]["text"].as_str().map(str::to_string))
            .collect()
    }

    async fn page_target_for(chrome: &her_browser::cdp::Conn, url: &str) -> String {
        let targets = chrome.send(None, "Target.getTargets", json!({})).await.unwrap();
        targets["targetInfos"]
            .as_array()
            .unwrap()
            .iter()
            .find(|t| t["type"] == "page" && t["url"].as_str() == Some(url))
            .and_then(|t| t["targetId"].as_str())
            .map(str::to_string)
            .unwrap_or_else(|| panic!("no Chrome page target for {url}: {targets}"))
    }

    async fn wait_card_state(
        events: &mut her_rpc::IncomingRx,
        all_events: &mut Vec<Value>,
        card_id: &str,
        want: &str,
    ) -> Value {
        loop {
            let msg = tokio::time::timeout(Duration::from_secs(20), events.recv())
                .await
                .unwrap_or_else(|_| panic!("timed out waiting for card {card_id} -> {want}"))
                .expect("event stream closed");
            let ev = msg.params()["event"].clone();
            all_events.push(ev.clone());
            if ev["type"] == "card_changed" && ev["card_id"] == card_id && ev["state"] == want {
                return ev;
            }
        }
    }

    let read_default = || async {
        let cfg = client.request("config/read", json!({})).await.unwrap();
        cfg["config"]["browser"]["default"].as_str().unwrap_or("").to_string()
    };
    assert_eq!(read_default().await, "builtin");

    // 1. Cross-origin iframe, generic form, and CAPTCHA must fail explicitly (no card shown).
    let iframe_turn = send_bot(&client, &mut events, &mut all_events, &session, &format!("[[mock:chrome_site_login_iframe:{origin}/iframe]] iframe")).await;
    assert!(sent_texts(&iframe_turn).iter().any(|t| t.starts_with("拒绝：")), "cross-origin iframe must be rejected: {iframe_turn:#?}");
    assert!(!iframe_turn.iter().any(|e| e["type"] == "card_changed"), "no card for cross-origin iframe");

    let generic_turn = send_bot(&client, &mut events, &mut all_events, &session, &format!("[[mock:chrome_site_login:{origin}/generic]] generic")).await;
    assert!(sent_texts(&generic_turn).iter().any(|t| t.starts_with("拒绝：")), "generic form must be rejected: {generic_turn:#?}");
    assert!(!generic_turn.iter().any(|e| e["type"] == "card_changed"), "no card for generic form");

    let captcha_turn = send_bot(&client, &mut events, &mut all_events, &session, &format!("[[mock:chrome_site_login:{origin}/captcha]] captcha")).await;
    assert!(sent_texts(&captcha_turn).iter().any(|t| t.starts_with("拒绝：")), "CAPTCHA must be rejected: {captcha_turn:#?}");
    assert!(!captcha_turn.iter().any(|e| e["type"] == "card_changed"), "no card for CAPTCHA");

    // 2. Real login page in local Chrome: card appears with verified origin, Chrome browser label,
    //    bound tab `y1`, and DOM-inspected fields.
    let login_url = format!("{origin}/login");
    let turn = send_bot(&client, &mut events, &mut all_events, &session, &format!("[[mock:chrome_site_login:{login_url}]] sign in")).await;
    let card = shown_card(&turn);
    schema.check("Card", &card);
    let card_id = card["id"].as_str().unwrap().to_string();
    assert_eq!(card["kind"], "site_login", "{card}");
    assert_eq!(card["ops"], json!([]), "{card}");
    assert_eq!(card["body"]["origin"], origin, "{card}");
    assert_eq!(card["body"]["host"], format!("127.0.0.1:{port}"), "{card}");
    assert!(card["body"]["browser"].as_str().is_some_and(|b| !b.is_empty()), "must identify Chrome: {card}");
    assert_eq!(card["body"]["tab"], "y1", "{card}");
    let fields = card["body"]["fields"].as_array().unwrap();
    assert_eq!(fields.len(), 2, "{card}");
    assert_eq!(fields[0]["secret"], false);
    assert_eq!(fields[1]["secret"], true);
    assert_eq!(read_default().await, "builtin", "browser.default must stay builtin");

    // 3. While card is Open: snapshot, screenshot, eval, console, wait, and act MUST ALL BE BLOCKED.
    let probe_open = send_bot(&client, &mut events, &mut all_events, &session, "[[mock:chrome_probe_blocked:y1]] probe").await;
    let probe_results: Vec<&Value> = probe_open
        .iter()
        .filter(|e| e["type"] == "tool_completed" && e["result"]["tool_name"] == "call_tool")
        .collect();
    assert_eq!(probe_results.len(), 6, "expected 6 blocked probe tool calls: {probe_open:#?}");
    for r in &probe_results {
        assert_eq!(r["result"]["is_error"], true, "must be blocked while card is Open: {r}");
    }

    // 4. Owner enters dummy credentials in the trusted card (`cards/answer { decision: "fill" }`).
    //    Card fills and submits the bound form once, navigates to `/submit` ("Welcome Dashboard"),
    //    and unlocks observation automatically!
    let answer = client
        .request(
            "cards/answer",
            json!({
                "session_id": session,
                "card_id": card_id,
                "answer": { "decision": "fill", "fields": { "f1": DUMMY_EMAIL, "f2": DUMMY_PASS } }
            }),
        )
        .await
        .unwrap();
    assert_eq!(answer["state"], "done", "{answer}");
    let woke = read_turn(&mut events, &mut all_events).await;
    let woke_text = sent_texts(&woke).join("\n");
    assert!(woke_text.contains("卡片结果：done|"), "{woke_text}");
    assert!(!woke_text.contains(DUMMY_PASS) && !woke_text.contains(DUMMY_EMAIL), "secret leaked to Her: {woke_text}");
    assert_eq!(submits.load(Ordering::SeqCst), 1, "Fill & Sign In must submit once");

    // One-time consumption: answering the done card again must fail with `card_ended`.
    let replay = client
        .request(
            "cards/answer",
            json!({
                "session_id": session,
                "card_id": card_id,
                "answer": { "decision": "fill", "fields": { "f1": DUMMY_EMAIL, "f2": DUMMY_PASS } }
            }),
        )
        .await;
    assert!(replay.is_err(), "one-time card must reject replay: {replay:?}");

    // Observation is automatically unlocked after submitting & navigating to `/submit`!
    let read_after = send_bot(&client, &mut events, &mut all_events, &session, "[[mock:chrome_read_tab:y1]] read after").await;
    assert!(sent_texts(&read_after).join("\n").contains("Welcome Dashboard"), "auto-submit recovery failed: {read_after:#?}");

    // 5. When submission stays on the login page (e.g. wrong password), verify DOM values + events
    //    AND verify ALL 6 tools REMAIN BLOCKED until the page navigates away!
    let stay_url = format!("{origin}/login-stay");
    let stay_turn = send_bot(&client, &mut events, &mut all_events, &session, &format!("[[mock:chrome_site_login:{stay_url}]] stay")).await;
    let stay_card_id = shown_card(&stay_turn)["id"].as_str().unwrap().to_string();
    let stay_ans = client
        .request(
            "cards/answer",
            json!({
                "session_id": session,
                "card_id": stay_card_id,
                "answer": { "decision": "fill", "fields": { "f1": DUMMY_EMAIL, "f2": DUMMY_PASS } }
            }),
        )
        .await
        .unwrap();
    assert_eq!(stay_ans["state"], "done", "{stay_ans}");
    let _ = read_turn(&mut events, &mut all_events).await;
    let target_id = page_target_for(&chrome, &stay_url).await;
    let dom = evaluate_in(
        &chrome,
        &target_id,
        "({email: document.getElementById('u').value, pass: document.getElementById('p').value, events: window.__inputEvents})",
    )
    .await;
    assert_eq!(dom["email"], DUMMY_EMAIL, "{dom}");
    assert_eq!(dom["pass"], DUMMY_PASS, "{dom}");
    assert_eq!(dom["events"], json!(["u", "u:change", "p", "p:change"]), "{dom}");
    let probe_filled = send_bot(&client, &mut events, &mut all_events, &session, "[[mock:chrome_probe_blocked:y1]] probe after fill").await;
    let probe_results: Vec<&Value> = probe_filled
        .iter()
        .filter(|e| e["type"] == "tool_completed" && e["result"]["tool_name"] == "call_tool")
        .collect();
    assert_eq!(probe_results.len(), 6, "{probe_filled:#?}");
    for r in &probe_results {
        assert_eq!(r["result"]["is_error"], true, "must remain blocked when stayed on login page: {r}");
    }

    // Safe recovery: once Chrome navigates away to `/after`, observation resumes safely.
    let after_url = format!("{origin}/after");
    let _ = evaluate_in(&chrome, &target_id, &format!("location.href = {}", json!(after_url))).await;
    for _ in 0..50 {
        if pages(&chrome).await.contains(&after_url) {
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    let mut read_after = Vec::new();
    for _ in 0..20 {
        read_after = send_bot(&client, &mut events, &mut all_events, &session, "[[mock:chrome_read_tab:y1]] read after").await;
        if sent_texts(&read_after).join("\n").contains("Welcome Dashboard") {
            break;
        }
        tokio::time::sleep(Duration::from_millis(150)).await;
    }
    assert!(sent_texts(&read_after).join("\n").contains("Welcome Dashboard"), "recovery failed: {read_after:#?}");

    // 6. Cancel (`decline`): inputs remain empty, observation resumes immediately.
    let cancel_turn = send_bot(&client, &mut events, &mut all_events, &session, &format!("[[mock:chrome_site_login:{login_url}]] cancel test")).await;
    let cancel_card = shown_card(&cancel_turn);
    let cancel_id = cancel_card["id"].as_str().unwrap().to_string();
    let declined = client
        .request("cards/answer", json!({"session_id": session, "card_id": cancel_id, "answer": {"decision": "decline"}}))
        .await
        .unwrap();
    assert_eq!(declined["state"], "declined", "{declined}");
    let woke_cancel = read_turn(&mut events, &mut all_events).await;
    assert!(sent_texts(&woke_cancel).join("\n").contains("卡片结果：declined|"), "{woke_cancel:#?}");
    let target_id = page_target_for(&chrome, &login_url).await;
    let dom = evaluate_in(&chrome, &target_id, "({email: document.getElementById('u').value, pass: document.getElementById('p').value})").await;
    assert_eq!(dom, json!({"email": "", "pass": ""}), "cancel must write nothing: {dom}");
    let read_resumed = send_bot(&client, &mut events, &mut all_events, &session, "[[mock:chrome_read_tab:y1]] read after cancel").await;
    assert!(sent_texts(&read_resumed).join("\n").contains("Fixture Chrome Sign In"), "cancel must lift guard: {read_resumed:#?}");

    // 7. Target change (full navigation): invalidates open card immediately, zero fill.
    let nav_turn = send_bot(&client, &mut events, &mut all_events, &session, &format!("[[mock:chrome_site_login:{login_url}]] nav invalidation")).await;
    let nav_card_id = shown_card(&nav_turn)["id"].as_str().unwrap().to_string();
    let target_id = page_target_for(&chrome, &login_url).await;
    let _ = evaluate_in(&chrome, &target_id, &format!("location.href = {}", json!(after_url))).await;
    let failed_ev = wait_card_state(&mut events, &mut all_events, &nav_card_id, "failed").await;
    assert!(failed_ev["note"].as_str().unwrap_or("").contains("changed"), "{failed_ev}");
    let _ = read_turn(&mut events, &mut all_events).await;
    let after_nav_fill = client
        .request("cards/answer", json!({"session_id": session, "card_id": nav_card_id, "answer": {"decision": "fill", "fields": {"f1": DUMMY_EMAIL, "f2": DUMMY_PASS}}}))
        .await;
    assert!(after_nav_fill.is_err(), "navigated card must reject fill: {after_nav_fill:?}");

    // 8. Target change (same-origin SPA `history.pushState` jump): invalidates open card immediately, zero fill.
    let spa_turn = send_bot(&client, &mut events, &mut all_events, &session, &format!("[[mock:chrome_site_login:{login_url}]] spa invalidation")).await;
    let spa_card_id = shown_card(&spa_turn)["id"].as_str().unwrap().to_string();
    let target_id = page_target_for(&chrome, &login_url).await;
    let _ = evaluate_in(&chrome, &target_id, "history.pushState({}, '', '/settings')").await;
    let failed_spa = wait_card_state(&mut events, &mut all_events, &spa_card_id, "failed").await;
    assert!(failed_spa["note"].as_str().unwrap_or("").contains("changed"), "{failed_spa}");
    let _ = read_turn(&mut events, &mut all_events).await;
    let dom = evaluate_in(&chrome, &target_id, "({email: document.getElementById('u').value, pass: document.getElementById('p').value})").await;
    assert_eq!(dom, json!({"email": "", "pass": ""}), "SPA jump must leave inputs empty: {dom}");

    // 8b. Tab close invalidation: closing the bound tab invalidates the open card immediately.
    let close_turn = send_bot(&client, &mut events, &mut all_events, &session, &format!("[[mock:chrome_site_login:{login_url}]] tab close test")).await;
    let close_card_id = shown_card(&close_turn)["id"].as_str().unwrap().to_string();
    let target_id = page_target_for(&chrome, &login_url).await;
    let _ = chrome.send(None, "Target.closeTarget", json!({"targetId": target_id})).await;
    let failed_close = wait_card_state(&mut events, &mut all_events, &close_card_id, "failed").await;
    assert!(failed_close["note"].as_str().unwrap_or("").contains("disconnected"), "{failed_close}");
    let _ = read_turn(&mut events, &mut all_events).await;

    // 8c. Mid-flight config disable (`browser.extension = false` while session is idle):
    // invalidates open card immediately and blocks fill; re-enabling restores normal behavior.
    let cfg_turn = send_bot(&client, &mut events, &mut all_events, &session, &format!("[[mock:chrome_site_login:{login_url}]] config disable test")).await;
    let cfg_card_id = shown_card(&cfg_turn)["id"].as_str().unwrap().to_string();
    client
        .request(
            "config/write",
            json!({"layer": "user", "edits": [{"key_path": "browser.extension", "value": false, "merge": "replace"}]}),
        )
        .await
        .unwrap();
    let failed_cfg = wait_card_state(&mut events, &mut all_events, &cfg_card_id, "failed").await;
    assert!(failed_cfg["note"].as_str().unwrap_or("").contains("turned off"), "{failed_cfg}");
    let _ = read_turn(&mut events, &mut all_events).await;
    let after_cfg_fill = client
        .request("cards/answer", json!({"session_id": session, "card_id": cfg_card_id, "answer": {"decision": "fill", "fields": {"f1": DUMMY_EMAIL, "f2": DUMMY_PASS}}}))
        .await;
    assert!(after_cfg_fill.is_err(), "disabled-browser card must reject fill: {after_cfg_fill:?}");
    client
        .request(
            "config/write",
            json!({"layer": "user", "edits": [{"key_path": "browser.extension", "value": true, "merge": "replace"}]}),
        )
        .await
        .unwrap();

    // 9. Disconnect invalidation: Chrome closes while card is open -> card invalidates to `failed`.
    // (`config/write` pushes `SystemSettings` to hubs asynchronously; wait if the previous disable is still in flight.)
    let mut disc_turn = Vec::new();
    for _ in 0..20 {
        disc_turn = send_bot(&client, &mut events, &mut all_events, &session, &format!("[[mock:chrome_site_login:{login_url}]] disconnect invalidation")).await;
        if disc_turn.iter().any(|e| {
            e["type"] == "tool_completed"
                && e["result"]["tool_name"] == "send_to_user"
                && e["result"]["is_error"] == false
                && e["result"]["details"]["card"].is_object()
        }) {
            break;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    let disc_card_id = shown_card(&disc_turn)["id"].as_str().unwrap().to_string();
    let _ = chrome.send(None, "Browser.close", json!({})).await;
    let _ = tokio::time::timeout(Duration::from_secs(10), chrome_process.wait()).await;
    let failed_disc = wait_card_state(&mut events, &mut all_events, &disc_card_id, "failed").await;
    assert!(failed_disc["note"].as_str().unwrap_or("").contains("disconnected"), "{failed_disc}");
    let _ = read_turn(&mut events, &mut all_events).await;
    let after_disc_fill = client
        .request("cards/answer", json!({"session_id": session, "card_id": disc_card_id, "answer": {"decision": "fill", "fields": {"f1": DUMMY_EMAIL, "f2": DUMMY_PASS}}}))
        .await;
    assert!(after_disc_fill.is_err(), "disconnected card must reject fill: {after_disc_fill:?}");

    assert_eq!(submits.load(Ordering::SeqCst), 1, "exactly one submit from Fill & Sign In across entire test");
    assert_eq!(read_default().await, "builtin", "browser.default must NEVER be switched");

    let snapshot = client.request("bots/open", json!({"bot_id": bot_id, "history_limit": 1000})).await.unwrap();
    let history_dump = serde_json::to_string(&snapshot).unwrap();
    assert!(!history_dump.contains(DUMMY_PASS), "password leaked into session history!");
    assert!(!history_dump.contains(DUMMY_EMAIL), "email leaked into session history!");

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;

    // 10. Zero secret leakage across all RPC events AND every file under HER_HOME.
    let dumped_events = serde_json::to_string(&all_events).unwrap();
    assert!(!dumped_events.contains(DUMMY_PASS), "password leaked into RPC events!");
    assert!(!dumped_events.contains(DUMMY_EMAIL), "email leaked into RPC events!");

    fn walk_files(dir: &Path, out: &mut Vec<std::path::PathBuf>) {
        for e in std::fs::read_dir(dir).into_iter().flatten().flatten() {
            let p = e.path();
            if p.is_dir() {
                walk_files(&p, out);
            } else {
                out.push(p);
            }
        }
    }
    let mut disk_files = Vec::new();
    walk_files(&home, &mut disk_files);
    for path in disk_files {
        let bytes = std::fs::read(&path).unwrap_or_default();
        let text = String::from_utf8_lossy(&bytes);
        assert!(!text.contains(DUMMY_PASS), "password leaked into {}", path.display());
        assert!(!text.contains(DUMMY_EMAIL), "email leaked into {}", path.display());
    }
}

/// Complete isolated temporary Chrome profile interactive regression for local Chrome `site_login`
/// (`chrome_takeover`) cards in Her's conversation:
/// - Does NOT switch `browser.default` (stays `"builtin"`).
/// - Uses ONLY an isolated temporary Chrome profile and local harmless loopback fixture with
///   fictional dummy credentials and a fictional HttpOnly cookie.
/// - Verifies verified origin & target tab binding, debugger detachment before sensitive steps,
///   model unobservability across all browser tools while `Open` and `SignIn`, no auto-submit,
///   safe post-login recovery, cancellation, page/origin change invalidation, extension disconnect
///   invalidation, and zero secret/cookie leakage in events, transcripts, session logs, and disk.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn chrome_login_card_isolated_takeover_in_temp_profile() {
    use std::sync::Arc;
    use std::sync::atomic::{AtomicUsize, Ordering};
    use tokio::io::AsyncReadExt;

    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };

    const DUMMY_USER: &str = "fictional-user-e2e@example.test";
    const DUMMY_PASS: &str = "FICTIONAL_PASS_CANARY_9x4k7m2q";
    const DUMMY_COOKIE: &str = "FICTIONAL_COOKIE_8p3z5w1v";

    // Local harmless fixture server: login form -> sets HttpOnly dummy cookie -> dashboard.
    let submits = Arc::new(AtomicUsize::new(0));
    let submits_srv = submits.clone();
    let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let port = listener.local_addr().unwrap().port();
    let origin = format!("http://127.0.0.1:{port}");
    let alt_origin = format!("http://localhost:{port}");

    tokio::spawn(async move {
        while let Ok((mut stream, _)) = listener.accept().await {
            let submits_srv = submits_srv.clone();
            tokio::spawn(async move {
                let mut buf = vec![0u8; 8192];
                let n = stream.read(&mut buf).await.unwrap_or(0);
                let req = String::from_utf8_lossy(&buf[..n]);
                let mut lines = req.lines();
                let first = lines.next().unwrap_or("");
                let mut parts = first.split_whitespace();
                let method = parts.next().unwrap_or("GET");
                let path = parts.next().unwrap_or("/");
                let has_cookie = req.contains(&format!("session_canary={DUMMY_COOKIE}"));
                let resp = if method == "POST" && path == "/login" {
                    submits_srv.fetch_add(1, Ordering::SeqCst);
                    format!(
                        "HTTP/1.1 302 Found\r\nLocation: /dashboard\r\nSet-Cookie: session_canary={DUMMY_COOKIE}; HttpOnly; Path=/\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
                    )
                } else if path == "/dashboard" {
                    let body = if has_cookie {
                        "<!doctype html><html><head><title>Signed In Home</title></head><body><h1>Signed In Dashboard</h1><p>Welcome fictional account</p></body></html>"
                    } else {
                        "<!doctype html><html><head><title>Not Signed In</title></head><body><h1>Please Sign In</h1></body></html>"
                    };
                    format!(
                        "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                        body.len()
                    )
                } else if path == "/other" {
                    let body = "<!doctype html><html><head><title>Other Page</title></head><body><h1>Redirected Elsewhere</h1></body></html>";
                    format!(
                        "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                        body.len()
                    )
                } else {
                    let body = r#"<!doctype html><html><head><title>Fixture Chrome Sign In</title></head><body>
                        <h1>Fixture Sign In</h1>
                        <form id="login-form" action="/login" method="post">
                          <label for="u">Email</label><input id="u" name="email" type="email" autocomplete="username">
                          <label for="p">Password</label><input id="p" name="password" type="password" autocomplete="current-password">
                          <button id="submit-btn" type="submit">Sign In</button>
                        </form>
                      </body></html>"#;
                    format!(
                        "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                        body.len()
                    )
                };
                let _ = stream.write_all(resp.as_bytes()).await;
            });
        }
    });

    // Keep default = "builtin" (never switch the default browser!).
    let env = TestEnv::new(
        "bypass-permissions",
        &format!(
            "[browser]\nenabled = true\nextension = true\ndefault = \"builtin\"\nheadless = true\nexecutable = {:?}\n",
            chrome_exe.display().to_string()
        ),
    )
    .await;
    let socket = env.home.path().join("run").join("her.sock");
    let profile = env.work().join("chrome-profile");
    let (mut service, client, demux) = serve(&env, &socket, None).await;
    let installed = env
        .her(&["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap()])
        .output()
        .await
        .unwrap();
    assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
    let (chrome, chrome_process) = chrome_with_extension(&env, &profile, &chrome_exe).await;
    status_until(&client, "extension connected", |s| s["extension"]["in_use"] == true).await;

    // Open Her's bot conversation (where secure cards live).
    let bots = client.request("bots/subscribe", Value::Null).await.unwrap();
    let bot = bots["bots"][0]["id"].as_str().unwrap().to_string();
    let opened = client
        .request("bots/open", json!({"bot_id": bot, "events": {"exclude": ["text_delta", "thinking_delta", "tool_call_delta", "tool_progress"]}}))
        .await
        .unwrap();
    let session = opened["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);
    let schema = common::SchemaCheck::new(&["Card", "CardsAnswerResult", "Event"]);
    let mut all_events: Vec<Value> = Vec::new();

    async fn wait_events(
        rx: &mut tokio::sync::mpsc::UnboundedReceiver<her_rpc::Incoming>,
        all: &mut Vec<Value>,
        stop: impl Fn(&Value) -> bool,
    ) -> Vec<Value> {
        let mut seen = Vec::new();
        loop {
            let incoming = common::recv(rx).await;
            let event = incoming.params()["event"].clone();
            all.push(event.clone());
            let done = stop(&event);
            seen.push(event);
            if done {
                return seen;
            }
        }
    }

    let ended = |e: &Value| matches!(e["type"].as_str(), Some("task_completed" | "task_failed" | "task_interrupted"));

    // Confirm default browser is still "builtin".
    let cfg_before = client.request("config/read", json!({})).await.unwrap();
    assert_eq!(cfg_before["config"]["browser"]["default"], "builtin", "{cfg_before}");

    // ---- 1. Happy path: verified origin & tab, debugger detached, model blocked during Open & SignIn, native sign-in, safe recovery ----
    start_prompt(&client, &session, &format!("[[mock:chrome_login:{origin}/login]] sign in")).await;
    let turn = wait_events(&mut events, &mut all_events, ended).await;
    let card = turn
        .iter()
        .find(|e| e["type"] == "tool_completed" && e["result"]["tool_name"] == "send_to_user" && e["result"]["is_error"] == false)
        .map(|e| e["result"]["details"]["card"].clone())
        .unwrap_or_else(|| panic!("expected chrome takeover card: {turn:#?}"));
    schema.check("Card", &card);
    assert_eq!(card["kind"], "site_login");
    assert_eq!(card["ops"], json!([]));
    assert_eq!(card["asked_by"], "owner");
    assert_eq!(card["body"]["mode"], "chrome_takeover");
    assert_eq!(card["body"]["origin"], origin);
    assert_eq!(card["body"]["tab"], "y1");
    assert_eq!(card["body"]["fields"], json!([]));
    assert!(card["body"]["browser"].as_str().is_some_and(|b| b.contains("Chrome")), "{card}");

    // Debugger must ALREADY be detached before the user even touches the card.
    status_until(&client, "tab detached before takeover", |s| {
        s["tabs"][&session]
            .as_array()
            .and_then(|arr| arr.first())
            .is_some_and(|t| t["url"] == format!("{origin}/login") && t.get("attached").is_none())
    })
    .await;
    let target_id_for = |url_sub: &str, chrome: std::sync::Arc<her_browser::cdp::Conn>| {
        let url_sub = url_sub.to_string();
        async move {
            let targets = chrome.send(None, "Target.getTargets", json!({})).await.unwrap();
            targets["targetInfos"]
                .as_array()
                .unwrap()
                .iter()
                .find(|t| t["type"] == "page" && t["url"].as_str().unwrap_or("").contains(&url_sub))
                .cloned()
        }
    };
    let cdp_target = target_id_for("/login", chrome.clone()).await.expect("login tab in Chrome");
    assert_eq!(cdp_target["attached"], false, "Chrome debugger must be detached while card is Open: {cdp_target}");

    // Model attempts to observe/act while card is Open -> ALL blocked, debugger stays detached!
    start_prompt(&client, &session, "[[mock:chrome_probe:y1]] probe open").await;
    let probe_open = wait_events(&mut events, &mut all_events, ended).await;
    let probe_results: Vec<&Value> = probe_open
        .iter()
        .filter(|e| e["type"] == "tool_completed" && e["result"]["tool_name"] == "call_tool")
        .collect();
    assert_eq!(probe_results.len(), 6, "{probe_results:#?}");
    for r in &probe_results[..5] {
        assert_eq!(r["result"]["is_error"], true, "observation/action must be blocked while Open: {r}");
        assert!(r["result"]["content"][0]["text"].as_str().unwrap_or("").contains("paused"), "{r}");
    }
    assert!(
        probe_results[5]["result"]["content"][0]["text"].as_str().unwrap_or("").contains("paused"),
        "browser_tabs must report Chrome paused without attaching: {}",
        probe_results[5]
    );
    assert_eq!(target_id_for("/login", chrome.clone()).await.unwrap()["attached"], false);

    // User confirms verified origin & target tab -> Open -> SignIn, tab brought to front, zero auto-submit!
    let started = client
        .request("cards/answer", json!({"session_id": session, "card_id": card["id"], "answer": {"decision": "takeover_start"}}))
        .await
        .unwrap();
    schema.check("CardsAnswerResult", &started);
    assert_eq!(started["state"], "sign_in", "{started}");
    let sign_in_ev = wait_events(&mut events, &mut all_events, |e| e["type"] == "card_changed" && e["state"] == "sign_in").await;
    schema.check("Event", sign_in_ev.last().unwrap());
    assert_eq!(submits.load(Ordering::SeqCst), 0, "must never auto-submit on takeover_start");
    let active_deadline = tokio::time::Instant::now() + Duration::from_secs(5);
    let mut active_in_chrome = Value::Bool(false);
    while tokio::time::Instant::now() < active_deadline {
        active_in_chrome = worker(&chrome, &format!("chrome.tabs.query({{url: {}}}).then(t => t[0]?.active)", json!(format!("{origin}/login")))).await;
        if active_in_chrome == true {
            break;
        }
        tokio::time::sleep(Duration::from_millis(50)).await;
    }
    assert_eq!(active_in_chrome, true, "takeover_start must bring bound tab to front");

    // Model attempts to observe/act while card is SignIn -> STILL blocked, debugger STILL detached!
    start_prompt(&client, &session, "[[mock:chrome_probe:y1]] probe signin").await;
    let probe_signin = wait_events(&mut events, &mut all_events, ended).await;
    let probe_results2: Vec<&Value> = probe_signin
        .iter()
        .filter(|e| e["type"] == "tool_completed" && e["result"]["tool_name"] == "call_tool")
        .collect();
    for r in &probe_results2[..5] {
        assert_eq!(r["result"]["is_error"], true, "observation/action must be blocked while SignIn: {r}");
    }
    assert_eq!(target_id_for("/login", chrome.clone()).await.unwrap()["attached"], false);

    // Simulate user signing in natively in Chrome (completely outside Her, using fictional data).
    let login_target = target_id_for("/login", chrome.clone()).await.unwrap()["targetId"].as_str().unwrap().to_string();
    evaluate_in(
        &chrome,
        &login_target,
        &format!(
            "document.getElementById('u').value = {}; document.getElementById('p').value = {}; document.getElementById('login-form').submit(); true",
            json!(DUMMY_USER),
            json!(DUMMY_PASS)
        ),
    )
    .await;
    status_until(&client, "native Chrome sign-in reached dashboard", |s| {
        s["tabs"][&session]
            .as_array()
            .and_then(|arr| arr.first())
            .is_some_and(|t| t["url"] == format!("{origin}/dashboard") && t.get("attached").is_none())
    })
    .await;
    assert_eq!(submits.load(Ordering::SeqCst), 1);

    // User clicks "I'm Signed In" -> SignIn -> Done with fixed status only -> Her wakes & safely reads dashboard!
    let completed = client
        .request("cards/answer", json!({"session_id": session, "card_id": card["id"], "answer": {"decision": "takeover_done"}}))
        .await
        .unwrap();
    schema.check("CardsAnswerResult", &completed);
    assert_eq!(completed["state"], "done", "{completed}");
    let note = completed["note"].as_str().unwrap();
    assert_eq!(note, format!("The owner completed native Chrome sign-in on {origin} (tab y1)."));
    let resumed = wait_events(&mut events, &mut all_events, ended).await;
    let sent_text: String = resumed
        .iter()
        .filter(|e| e["type"] == "tool_started" && e["name"] == "send_to_user")
        .filter_map(|e| e["args"]["text"].as_str())
        .collect::<Vec<_>>()
        .join("\n");
    assert!(sent_text.contains("Signed In Dashboard"), "Her must safely resume reading signed-in page: {sent_text}");

    // Default browser STILL untouched!
    let cfg_after = client.request("config/read", json!({})).await.unwrap();
    assert_eq!(cfg_after["config"]["browser"]["default"], "builtin", "{cfg_after}");

    // ---- 2. Cancel (decline) invalidates cleanly and falls back to manual login ----
    start_prompt(&client, &session, &format!("[[mock:chrome_login:{origin}/login|y1]] cancel test")).await;
    let turn = wait_events(&mut events, &mut all_events, ended).await;
    let card_cancel = turn
        .iter()
        .find(|e| e["type"] == "tool_completed" && e["result"]["tool_name"] == "send_to_user" && e["result"]["is_error"] == false)
        .map(|e| e["result"]["details"]["card"].clone())
        .unwrap();
    let declined = client
        .request("cards/answer", json!({"session_id": session, "card_id": card_cancel["id"], "answer": {"decision": "decline"}}))
        .await
        .unwrap();
    assert_eq!(declined["state"], "declined");
    assert!(declined["note"].as_str().unwrap_or("").contains("manual login"), "{declined}");
    let _ = wait_events(&mut events, &mut all_events, ended).await;

    // ---- 3. Page/URL change while Open immediately invalidates card ----
    start_prompt(&client, &session, &format!("[[mock:chrome_login:{origin}/login|y1]] page change")).await;
    let turn = wait_events(&mut events, &mut all_events, ended).await;
    let card_nav = turn
        .iter()
        .find(|e| e["type"] == "tool_completed" && e["result"]["tool_name"] == "send_to_user" && e["result"]["is_error"] == false)
        .map(|e| e["result"]["details"]["card"].clone())
        .unwrap();
    status_until(&client, "detached before redirect", |s| {
        s["tabs"][&session]
            .as_array()
            .and_then(|arr| arr.first())
            .is_some_and(|t| t["url"] == format!("{origin}/login") && t.get("attached").is_none())
    })
    .await;
    let tab_id_num = worker(&chrome, &format!("chrome.tabs.query({{url: {}}}).then(t => t[0].id)", json!(format!("{origin}/login")))).await;
    worker(&chrome, &format!("chrome.tabs.update({tab_id_num}, {{url: {}}})", json!(format!("{origin}/other")))).await;
    let failed_nav = wait_events(&mut events, &mut all_events, |e| {
        e["type"] == "card_changed" && e["card_id"] == card_nav["id"] && e["state"] == "failed"
    })
    .await;
    assert!(failed_nav.last().unwrap()["note"].as_str().unwrap_or("").contains("manual login"));
    let _ = wait_events(&mut events, &mut all_events, ended).await;
    let stale_err = client
        .request("cards/answer", json!({"session_id": session, "card_id": card_nav["id"], "answer": {"decision": "takeover_start"}}))
        .await
        .unwrap_err();
    assert_eq!(stale_err.data.as_ref().and_then(|d| d["kind"].as_str()), Some("card_ended"));

    // ---- 4. Origin changed while SignIn invalidates on takeover_done (no URL leak) ----
    start_prompt(&client, &session, &format!("[[mock:chrome_login:{origin}/login|y1]] origin swap")).await;
    let turn = wait_events(&mut events, &mut all_events, ended).await;
    let card_origin = turn
        .iter()
        .find(|e| e["type"] == "tool_completed" && e["result"]["tool_name"] == "send_to_user" && e["result"]["is_error"] == false)
        .map(|e| e["result"]["details"]["card"].clone())
        .unwrap();
    status_until(&client, "detached before origin swap", |s| {
        s["tabs"][&session]
            .as_array()
            .and_then(|arr| arr.first())
            .is_some_and(|t| t["url"] == format!("{origin}/login") && t.get("attached").is_none())
    })
    .await;
    let started2 = client
        .request("cards/answer", json!({"session_id": session, "card_id": card_origin["id"], "answer": {"decision": "takeover_start"}}))
        .await
        .unwrap();
    assert_eq!(started2["state"], "sign_in");
    let tab_id_num = worker(&chrome, &format!("chrome.tabs.query({{url: {}}}).then(t => t[0].id)", json!(format!("{origin}/login")))).await;
    worker(&chrome, &format!("chrome.tabs.update({tab_id_num}, {{url: {}}})", json!(format!("{alt_origin}/other")))).await;
    status_until(&client, "tab moved to alt origin", |s| {
        s["tabs"][&session]
            .as_array()
            .and_then(|arr| arr.first())
            .is_some_and(|t| t["url"] == format!("{alt_origin}/other"))
    })
    .await;
    let bad_done = client
        .request("cards/answer", json!({"session_id": session, "card_id": card_origin["id"], "answer": {"decision": "takeover_done"}}))
        .await
        .unwrap();
    assert_eq!(bad_done["state"], "failed", "{bad_done}");
    assert!(bad_done["note"].as_str().unwrap_or("").contains("manual login"), "{bad_done}");
    assert!(!bad_done["note"].as_str().unwrap_or("").contains(&alt_origin), "note must not leak new origin: {bad_done}");
    let _ = wait_events(&mut events, &mut all_events, ended).await;

    // ---- 5. Extension disconnect while card is SignIn immediately invalidates card ----
    start_prompt(&client, &session, &format!("[[mock:chrome_login:{origin}/login|y1]] disconnect")).await;
    let turn = wait_events(&mut events, &mut all_events, ended).await;
    let card_disc = turn
        .iter()
        .find(|e| e["type"] == "tool_completed" && e["result"]["tool_name"] == "send_to_user" && e["result"]["is_error"] == false)
        .map(|e| e["result"]["details"]["card"].clone())
        .unwrap();
    status_until(&client, "detached before disconnect", |s| {
        s["tabs"][&session]
            .as_array()
            .and_then(|arr| arr.first())
            .is_some_and(|t| t["url"] == format!("{origin}/login") && t.get("attached").is_none())
    })
    .await;
    let started3 = client
        .request("cards/answer", json!({"session_id": session, "card_id": card_disc["id"], "answer": {"decision": "takeover_start"}}))
        .await
        .unwrap();
    assert_eq!(started3["state"], "sign_in");
    let hosts = std::process::Command::new("/usr/bin/pgrep")
        .args(["-P", &chrome_process.id().unwrap().to_string(), "-f", "native-host"])
        .output()
        .unwrap();
    for pid in String::from_utf8_lossy(&hosts.stdout).lines().filter(|s| !s.is_empty()) {
        let _ = std::process::Command::new("/bin/kill").args(["-9", pid]).status();
    }
    let failed_disc = wait_events(&mut events, &mut all_events, |e| {
        e["type"] == "card_changed" && e["card_id"] == card_disc["id"] && e["state"] == "failed"
    })
    .await;
    assert!(failed_disc.last().unwrap()["note"].as_str().unwrap_or("").contains("disconnected"));
    let _ = wait_events(&mut events, &mut all_events, ended).await;

    // ---- 6. Confidentiality: zero leakage of fictional password, cookie, or email anywhere ----
    let _ = chrome.send(None, "Browser.close", json!({})).await;
    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;

    let dumped_events = serde_json::to_string(&all_events).unwrap();
    for secret in [DUMMY_PASS, DUMMY_COOKIE, DUMMY_USER] {
        assert!(!dumped_events.contains(secret), "RPC events leaked {secret}");
    }
    fn walk_files(dir: &Path, out: &mut Vec<std::path::PathBuf>) {
        for e in std::fs::read_dir(dir).into_iter().flatten().flatten() {
            let p = e.path();
            if p.is_dir() { walk_files(&p, out); } else { out.push(p); }
        }
    }
    let mut disk_files = Vec::new();
    walk_files(env.home.path(), &mut disk_files);
    for path in disk_files {
        let text = String::from_utf8_lossy(&std::fs::read(&path).unwrap_or_default()).into_owned();
        for secret in [DUMMY_PASS, DUMMY_COOKIE, DUMMY_USER] {
            assert!(!text.contains(secret), "disk file {} leaked {secret}", path.display());
        }
    }
}

/// Real Chrome + real Hermesh extension E2E: an agent tab pushed into the background by another
/// active tab keeps `autoDiscardable: false`, emulates document focus for actions, activates
/// reliably for click & screenshot, and persists the connected browser label for auto-relaunch.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn extension_controls_inactive_tab_with_auto_discardable_and_focus_emulation() {
    let Some(chrome_exe) = her_browser::launch::find_executable() else {
        eprintln!("no Chromium-family browser installed; skipping");
        return;
    };
    let env = TestEnv::new("bypass-permissions", "[browser]\nextension = true\n").await;
    let home = env.home.path().to_path_buf();
    let socket = home.join("run").join("her.sock");
    let profile = env.work().join("chrome-profile");
    let (mut service, client, demux) = serve(&env, &socket, None).await;
    let installed = env
        .her(&["browser", "extension", "install", "--user-data-dir", profile.to_str().unwrap()])
        .output()
        .await
        .unwrap();
    assert!(installed.status.success(), "{}", String::from_utf8_lossy(&installed.stderr));
    let (chrome, _chrome_process) = chrome_with_extension(&env, &profile, &chrome_exe).await;
    status_until(&client, "the extension", |s| s["extension"]["in_use"] == true).await;

    // Connected browser display label is persisted so a closed Chrome can be relaunched later.
    let saved_browser = std::fs::read_to_string(home.join("browser/extension-browser")).unwrap_or_default();
    assert!(!saved_browser.trim().is_empty(), "expected extension-browser label to be persisted");

    let cwd = env.workspace("ext");
    let created = client.request("session/new", json!({"cwd": cwd})).await.unwrap();
    let session = created["session_id"].as_str().unwrap().to_string();
    let mut events = demux.subscribe(&session);

    let target_page = serve_page(
        "<title>Background Target</title><h1>Inactive tab test</h1>\
         <button onclick=\"document.body.insertAdjacentHTML('beforeend','<p>clicked focus=' + document.hasFocus() + '</p>')\">Trigger</button>",
    )
    .await;
    let turn = native_prompt(&client, &mut events, &session, &format!("[[mock:yours:{target_page}]] open"), true).await;
    assert_eq!(turn.end["type"], "task_completed", "{:?}", turn.events);
    assert!(tool_results(&turn).contains("Inactive tab test"), "{}", tool_results(&turn));

    // Check autoDiscardable === false on the agent tab, then open a foreground decoy tab in the
    // same window so the agent tab becomes an inactive background tab.
    let decoy = serve_page("<title>Decoy</title><p>user switched here</p>").await;
    let setup = worker(
        &chrome,
        &format!(
            "(async () => {{ \
                const all = await chrome.tabs.query({{}}); \
                const agent = all.find(t => t.url === {}); \
                if (!agent) return {{ error: 'agent tab not found' }}; \
                const autoDiscardable = agent.autoDiscardable; \
                await chrome.tabs.create({{ windowId: agent.windowId, url: {}, active: true }}); \
                const after = await chrome.tabs.get(agent.id); \
                return {{ id: agent.id, autoDiscardable, activeAfterSwitch: after.active }}; \
            }})()",
            json!(target_page),
            json!(decoy),
        ),
    )
    .await;
    assert_eq!(setup["autoDiscardable"], json!(false), "agent tab must disable Memory Saver discarding: {setup}");
    assert_eq!(setup["activeAfterSwitch"], json!(false), "agent tab should be inactive before acting: {setup}");
    let agent_tab_id = setup["id"].as_i64().unwrap();

    // Acting and screenshotting on the inactive tab must activate it, emulate focus, and succeed.
    let turn = native_prompt(&client, &mut events, &session, "[[mock:yours_inactive_act:y1]] act on inactive tab", true).await;
    assert_eq!(turn.end["type"], "task_completed", "{:?}", turn.events);
    let results = tool_results(&turn);
    assert!(results.contains("clicked focus=true"), "expected click with focus emulation: {results}");
    // A viewport screenshot is a JPEG (an element's stays PNG).
    assert!(results.contains("Saved to ") && results.contains(".jpg"), "expected screenshot saved: {results}");

    let after_act = worker(
        &chrome,
        &format!("(async () => (await chrome.tabs.get({agent_tab_id})).active)()"),
    )
    .await;
    assert_eq!(after_act, json!(true), "agent tab should be activated by act/screenshot");

    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn browser_paths_are_managed_per_origin_via_the_native_service() {
    let env = TestEnv::new("bypass-permissions", "").await;
    let socket = env.home.path().join("run").join("her.sock");
    let (mut service, client, _demux) = serve(&env, &socket, None).await;
    let method = "browser/paths";
    let origin = "https://example.test";
    let empty = json!({"sites":[]});
    assert_eq!(client.request(method, json!({"action":"list"})).await.unwrap(), empty);
    assert!(client.request(method, json!({"action":"enable","origin":"https://example.test/private"})).await.is_err());
    for (action, enabled) in [("enable", true), ("pause", false), ("enable", true)] {
        let changed = client.request(method, json!({"action":action,"origin":origin})).await.unwrap();
        assert_eq!(changed, json!({"sites":[{"origin":origin,"enabled":enabled,"paths":[]}]}));
        assert_eq!(client.request(method, json!({"action":"list"})).await.unwrap(), changed);
    }
    client.request(method, json!({"action":"enable","origin":"http://example.test"})).await.unwrap();
    let remaining = client.request(method, json!({"action":"forget","origin":origin})).await.unwrap();
    assert_eq!(remaining["sites"].as_array().unwrap().len(), 1);
    assert_eq!(remaining["sites"][0]["origin"], "http://example.test");
    assert_eq!(client.request(method, json!({"action":"clear"})).await.unwrap(), empty);
    client.request("server/shutdown", json!({})).await.unwrap();
    let _ = tokio::time::timeout(Duration::from_secs(20), service.wait()).await;
}
