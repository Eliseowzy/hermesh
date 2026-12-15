use async_trait::async_trait;
use serde_json::Value;
use std::path::PathBuf;
use std::process::Stdio;
use std::sync::Arc;
use std::sync::atomic::AtomicU64;
use std::sync::atomic::Ordering;
use std::time::Duration;
use tokio::io::AsyncRead;
use tokio::io::AsyncWrite;
use tokio::process::Child;
use tokio::process::Command;
use tokio::sync::Mutex;
use tokio::sync::mpsc;
use tokio::task::JoinHandle;
use tokio_util::sync::CancellationToken;

use crate::protocol::ExecError;
use crate::protocol::HostError;
use crate::protocol::HostToWorker;
use crate::protocol::WorkerToHost;
use crate::protocol::read_frame;
use crate::protocol::write_frame;

const IN_PROCESS_BUFFER: usize = 4 << 20;

#[derive(Clone, Debug)]
pub enum Launcher {
    Process { program: PathBuf, args: Vec<String> },
    InProcess,
}

impl Launcher {
    pub fn this_program() -> Self {
        let program = std::env::current_exe().unwrap_or_else(|_| PathBuf::from("her"));
        Self::Process {
            program,
            args: vec!["browser".into(), "repl-worker".into()],
        }
    }
}

#[async_trait]
pub trait HostHandler: Send + Sync + 'static {
    async fn call(&self, method: &str, params: Value) -> Result<Value, HostError>;
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ImageOutput {
    pub base64: String,
    pub mime: String,
}

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct ExecOutput {
    pub texts: Vec<String>,
    pub images: Vec<ImageOutput>,
    pub return_value: Option<String>,
    pub error: Option<ExecError>,
    pub restarted: bool,
}

#[derive(Debug, thiserror::Error)]
pub enum ReplError {
    #[error("cannot start browser REPL worker: {0}")]
    Start(String),
    #[error("browser REPL worker stopped unexpectedly: {0}")]
    Died(String),
    #[error("browser REPL execution timed out after {0}ms")]
    Timeout(u64),
    #[error("browser REPL execution was cancelled")]
    Cancelled,
}

struct Running {
    write_tx: mpsc::UnboundedSender<HostToWorker>,
    read_rx: mpsc::UnboundedReceiver<WorkerToHost>,
    writer_task: JoinHandle<()>,
    reader_task: JoinHandle<()>,
    child: Option<Child>,
    in_process: Option<JoinHandle<()>>,
}

impl Drop for Running {
    fn drop(&mut self) {
        self.writer_task.abort();
        self.reader_task.abort();
        if let Some(handle) = &self.in_process {
            handle.abort();
        }
        if let Some(child) = &mut self.child {
            let _ = child.start_kill();
        }
    }
}

pub struct ReplClient {
    launcher: Launcher,
    state: Mutex<Option<Running>>,
    ever_started: std::sync::atomic::AtomicBool,
    next_id: AtomicU64,
}

impl ReplClient {
    pub fn new(launcher: Launcher) -> Self {
        Self {
            launcher,
            state: Mutex::new(None),
            ever_started: std::sync::atomic::AtomicBool::new(false),
            next_id: AtomicU64::new(1),
        }
    }

    pub async fn exec(
        &self,
        code: &str,
        timeout: Duration,
        cancel: &CancellationToken,
        handler: Arc<dyn HostHandler>,
    ) -> Result<ExecOutput, ReplError> {
        let mut guard = self.state.lock().await;
        let mut restarted = false;
        if guard.is_none() {
            let had_before = self.ever_started.swap(true, Ordering::Relaxed);
            *guard = Some(spawn_worker(&self.launcher)?);
            restarted = had_before;
        }
        let id = self.next_id.fetch_add(1, Ordering::Relaxed);
        let timeout_ms = timeout.as_millis().clamp(10, 120_000) as u64;
        let running = guard.as_mut().expect("started above");
        if running
            .write_tx
            .send(HostToWorker::Exec {
                id,
                code: code.to_string(),
                timeout_ms,
            })
            .is_err()
        {
            *guard = Some(spawn_worker(&self.launcher)?);
            restarted = true;
            let running = guard.as_mut().expect("restarted");
            running
                .write_tx
                .send(HostToWorker::Exec {
                    id,
                    code: code.to_string(),
                    timeout_ms,
                })
                .map_err(|_| ReplError::Died("worker stdin closed immediately".into()))?;
        }

        let running = guard.as_mut().expect("running");
        let mut output = ExecOutput {
            restarted,
            ..Default::default()
        };
        // Give the worker's internal interrupt handler a short grace margin before hard-killing.
        let hard_deadline = tokio::time::Instant::now() + Duration::from_millis(timeout_ms + 500);
        let write_tx = running.write_tx.clone();
        let mut inflight: Vec<JoinHandle<()>> = Vec::new();

        let outcome: Result<(), ReplError> = loop {
            tokio::select! {
                _ = cancel.cancelled() => {
                    break Err(ReplError::Cancelled);
                }
                _ = tokio::time::sleep_until(hard_deadline) => {
                    break Err(ReplError::Timeout(timeout_ms));
                }
                msg = running.read_rx.recv() => {
                    let Some(msg) = msg else {
                        break Err(ReplError::Died("worker exited before finishing".into()));
                    };
                    match msg {
                        WorkerToHost::HostCall { call_id, method, params } => {
                            let h = handler.clone();
                            let tx = write_tx.clone();
                            inflight.push(tokio::spawn(async move {
                                let resp = match h.call(&method, params).await {
                                    Ok(result) => HostToWorker::HostResponse {
                                        call_id,
                                        result: Some(result),
                                        error: None,
                                    },
                                    Err(err) => HostToWorker::HostResponse {
                                        call_id,
                                        result: None,
                                        error: Some(err),
                                    },
                                };
                                let _ = tx.send(resp);
                            }));
                        }
                        WorkerToHost::OutputText { text } => {
                            output.texts.push(text);
                        }
                        WorkerToHost::OutputImage { base64, mime } => {
                            output.images.push(ImageOutput { base64, mime });
                        }
                        WorkerToHost::ExecDone { id: done_id, value, error } if done_id == id => {
                            output.return_value = value;
                            output.error = error;
                            break Ok(());
                        }
                        WorkerToHost::ExecDone { .. } | WorkerToHost::ResetDone { .. } => {}
                    }
                }
            }
        };

        for task in &inflight {
            task.abort();
        }
        // Do not let a cancelled host action race the next script's checkpoint.
        for task in inflight {
            let _ = task.await;
        }

        if let Err(err) = outcome {
            // Kill and drop the worker so the next call starts fresh.
            guard.take();
            return Err(err);
        }
        Ok(output)
    }

    pub async fn reset(&self) -> Result<(), ReplError> {
        let mut guard = self.state.lock().await;
        let Some(running) = guard.as_mut() else {
            return Ok(());
        };
        let id = self.next_id.fetch_add(1, Ordering::Relaxed);
        if running.write_tx.send(HostToWorker::Reset { id }).is_err() {
            guard.take();
            return Ok(());
        }
        let deadline = tokio::time::Instant::now() + Duration::from_secs(5);
        loop {
            match tokio::time::timeout_at(deadline, running.read_rx.recv()).await {
                Ok(Some(WorkerToHost::ResetDone { id: done_id })) if done_id == id => return Ok(()),
                Ok(Some(_)) => {}
                Ok(None) | Err(_) => {
                    guard.take();
                    return Ok(());
                }
            }
        }
    }
}

fn spawn_worker(launcher: &Launcher) -> Result<Running, ReplError> {
    match launcher {
        Launcher::Process { program, args } => {
            let mut cmd = Command::new(program);
            cmd.args(args)
                .stdin(Stdio::piped())
                .stdout(Stdio::piped())
                .stderr(Stdio::null())
                .kill_on_drop(true);
            let mut child = cmd
                .spawn()
                .map_err(|e| ReplError::Start(format!("{} {}: {e}", program.display(), args.join(" "))))?;
            let stdin = child
                .stdin
                .take()
                .ok_or_else(|| ReplError::Start("worker stdin unavailable".into()))?;
            let stdout = child
                .stdout
                .take()
                .ok_or_else(|| ReplError::Start("worker stdout unavailable".into()))?;
            Ok(wire_streams(stdout, stdin, Some(child), None))
        }
        Launcher::InProcess => {
            let (host_side, worker_side) = tokio::io::duplex(IN_PROCESS_BUFFER);
            let (host_read, host_write) = tokio::io::split(host_side);
            let (worker_read, worker_write) = tokio::io::split(worker_side);
            let task = tokio::spawn(async move {
                let _ = crate::runtime::run_worker(worker_read, worker_write).await;
            });
            Ok(wire_streams(host_read, host_write, None, Some(task)))
        }
    }
}

fn wire_streams<R, W>(mut reader: R, mut writer: W, child: Option<Child>, in_process: Option<JoinHandle<()>>) -> Running
where
    R: AsyncRead + Send + Unpin + 'static,
    W: AsyncWrite + Send + Unpin + 'static,
{
    let (write_tx, mut write_rx) = mpsc::unbounded_channel::<HostToWorker>();
    let writer_task = tokio::spawn(async move {
        while let Some(msg) = write_rx.recv().await {
            if write_frame(&mut writer, &msg).await.is_err() {
                break;
            }
        }
    });
    let (read_tx, read_rx) = mpsc::unbounded_channel::<WorkerToHost>();
    let reader_task = tokio::spawn(async move {
        while let Ok(Some(msg)) = read_frame::<_, WorkerToHost>(&mut reader).await {
            if read_tx.send(msg).is_err() {
                break;
            }
        }
    });
    Running {
        write_tx,
        read_rx,
        writer_task,
        reader_task,
        child,
        in_process,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::protocol::HostErrorKind;
    use serde_json::json;
    use std::sync::atomic::AtomicUsize;

    struct MockHost {
        query_count: AtomicUsize,
        delay_show: bool,
        approval_url: Option<String>,
    }

    impl MockHost {
        fn new() -> Arc<Self> {
            Arc::new(Self {
                query_count: AtomicUsize::new(0),
                delay_show: false,
                approval_url: None,
            })
        }
    }

    #[async_trait]
    impl HostHandler for MockHost {
        async fn call(&self, method: &str, params: Value) -> Result<Value, HostError> {
            match method {
                "sleep" => {
                    let ms = params["ms"].as_u64().unwrap_or(0);
                    tokio::time::sleep(Duration::from_millis(ms)).await;
                    Ok(json!({}))
                }
                "navigate" => {
                    let url = params["url"].as_str().unwrap_or("");
                    if self.approval_url.as_deref() == Some(url) {
                        return Err(HostError::approval_required(
                            format!("open {url}"),
                            Some("First visit to this site".into()),
                        ));
                    }
                    Ok(json!({ "tab": "1", "url": url, "title": "Mock" }))
                }
                "query_ax" => {
                    let n = self.query_count.fetch_add(1, Ordering::Relaxed);
                    if self.delay_show && n == 0 {
                        return Ok(json!([]));
                    }
                    if self.delay_show && n == 1 {
                        return Ok(json!([{ "ref": "hidden", "role": "button", "name": "Next", "visible": false }]));
                    }
                    let role = params["role"].as_str().unwrap_or("");
                    if role == "listitem" {
                        return Ok(json!([
                            { "ref": "e1", "role": "listitem", "name": "Alpha", "text": "Alpha", "label": "listitem \"Alpha\"" },
                            { "ref": "e2", "role": "listitem", "name": "Beta", "text": "Beta", "label": "listitem \"Beta\"" },
                        ]));
                    }
                    Ok(json!([
                        { "ref": "e10", "role": "button", "name": "Next", "text": "Next", "label": "button \"Next\"" }
                    ]))
                }
                "act" => Ok(json!({ "ok": true, "ref": params["ref"], "action": params["action"] })),
                "element_text" => Ok(json!("Hello World")),
                _ => Ok(json!({ "echo": method, "params": params })),
            }
        }
    }

    #[tokio::test]
    async fn persists_state_across_calls_allows_redeclaring_const_and_resets() {
        let client = ReplClient::new(Launcher::InProcess);
        let host = MockHost::new();
        let cancel = CancellationToken::new();

        let r1 = client
            .exec("const x = 40; state.total = x + 2; return state.total;", Duration::from_secs(5), &cancel, host.clone())
            .await
            .unwrap();
        assert_eq!(r1.error, None);
        assert_eq!(r1.return_value.as_deref(), Some("42"));

        // Redeclaring `const x` must not fail; `state.total` persists.
        let r2 = client
            .exec("const x = 8; state.total += x; output.write(state.total);", Duration::from_secs(5), &cancel, host.clone())
            .await
            .unwrap();
        assert_eq!(r2.error, None);
        assert_eq!(r2.texts, vec!["50"]);

        client.reset().await.unwrap();
        let r3 = client
            .exec("return typeof state.total;", Duration::from_secs(5), &cancel, host)
            .await
            .unwrap();
        assert_eq!(r3.return_value.as_deref(), Some("undefined"));
    }

    #[tokio::test]
    async fn locator_strict_mode_and_filter_and_nth() {
        let client = ReplClient::new(Launcher::InProcess);
        let host = MockHost::new();
        let cancel = CancellationToken::new();

        // Strict mode error on multiple matches.
        let strict = client
            .exec(
                r#"await page.getByRole("listitem").click({ timeout: 200 });"#,
                Duration::from_secs(5),
                &cancel,
                host.clone(),
            )
            .await
            .unwrap();
        let err = strict.error.expect("strict mode should fail");
        assert!(err.message.contains("Strict mode violation"), "{err:?}");

        // Narrow with filter / nth succeeds.
        let ok = client
            .exec(
                r#"
                const count = await page.getByRole("listitem").count();
                const res = await page.getByRole("listitem").filter({ hasText: "Beta" }).click({ settle: "none" });
                return { count, ref: res.ref };
                "#,
                Duration::from_secs(5),
                &cancel,
                host,
            )
            .await
            .unwrap();
        assert_eq!(ok.error, None);
        assert_eq!(ok.return_value.as_deref(), Some(r#"{"count":2,"ref":"e2"}"#));
    }

    #[tokio::test]
    async fn locator_auto_waits_for_delayed_element() {
        let client = ReplClient::new(Launcher::InProcess);
        let host = Arc::new(MockHost {
            query_count: AtomicUsize::new(0),
            delay_show: true,
            approval_url: None,
        });
        let cancel = CancellationToken::new();

        let res = client
            .exec(
                r#"const r = await page.getByRole("button", { name: "Next" }).click({ timeout: 2000 }); return r.ref;"#,
                Duration::from_secs(5),
                &cancel,
                host,
            )
            .await
            .unwrap();
        assert_eq!(res.error, None);
        assert_eq!(res.return_value.as_deref(), Some("e10"));
    }

    #[tokio::test]
    async fn approval_required_propagates_structured_host_error() {
        let client = ReplClient::new(Launcher::InProcess);
        let host = Arc::new(MockHost {
            query_count: AtomicUsize::new(0),
            delay_show: false,
            approval_url: Some("https://blocked.example.com".into()),
        });
        let cancel = CancellationToken::new();

        let res = client
            .exec(
                r#"await page.goto("https://blocked.example.com");"#,
                Duration::from_secs(5),
                &cancel,
                host,
            )
            .await
            .unwrap();
        let err = res.error.expect("should report approval required");
        assert!(matches!(
            err.host_error.as_ref().map(|e| &e.kind),
            Some(HostErrorKind::ApprovalRequired { .. })
        ));
    }

    #[tokio::test]
    async fn supports_concurrent_promise_all_host_calls() {
        let client = ReplClient::new(Launcher::InProcess);
        let host = MockHost::new();
        let cancel = CancellationToken::new();

        let res = client
            .exec(
                r#"
                const [a, b] = await Promise.all([
                    page.getByRole("button", { name: "Next" }).click(),
                    page.getByRole("listitem").count(),
                ]);
                return { ref: a.ref, count: b };
                "#,
                Duration::from_secs(5),
                &cancel,
                host,
            )
            .await
            .unwrap();
        assert_eq!(res.error, None);
        assert_eq!(res.return_value.as_deref(), Some(r#"{"ref":"e10","count":2}"#));
    }

    #[tokio::test]
    async fn interrupts_infinite_loop_on_timeout() {
        let client = ReplClient::new(Launcher::InProcess);
        let host = MockHost::new();
        let cancel = CancellationToken::new();

        let res = client
            .exec("while (true) {}", Duration::from_millis(120), &cancel, host)
            .await;
        match res {
            Ok(out) => {
                let err = out.error.expect("loop should time out");
                assert!(err.message.contains("timed out"), "{err:?}");
            }
            Err(ReplError::Timeout(_)) => {}
            Err(other) => panic!("unexpected error: {other}"),
        }
    }
}
