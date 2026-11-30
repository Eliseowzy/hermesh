use parking_lot::Mutex;
use rquickjs::AsyncContext;
use rquickjs::AsyncRuntime;
use rquickjs::CatchResultExt;
use rquickjs::Ctx;
use rquickjs::Function;
use rquickjs::Promise;
use rquickjs::Value as JsValue;
use rquickjs::function::Async;
use serde_json::Value;
use serde_json::json;
use std::collections::HashMap;
use std::sync::Arc;
use std::sync::atomic::AtomicBool;
use std::sync::atomic::AtomicU64;
use std::sync::atomic::AtomicUsize;
use std::sync::atomic::Ordering;
use std::time::Duration;
use tokio::io::AsyncRead;
use tokio::io::AsyncWrite;
use tokio::sync::mpsc;
use tokio::sync::oneshot;

use crate::protocol::ExecError;
use crate::protocol::HostError;
use crate::protocol::HostToWorker;
use crate::protocol::WorkerToHost;
use crate::protocol::read_frame;
use crate::protocol::write_frame;

const SDK_JS: &str = include_str!("sdk.js");
const MEMORY_LIMIT_BYTES: usize = 64 << 20;
const STACK_LIMIT_BYTES: usize = 2 << 20;
const MAX_OUTPUT_BYTES: usize = 64 << 10;
const MAX_OUTPUT_IMAGES: usize = 4;

type PendingMap = Arc<Mutex<HashMap<u64, oneshot::Sender<(Option<Value>, Option<HostError>)>>>>;

struct BridgeState {
    out_tx: mpsc::UnboundedSender<WorkerToHost>,
    pending: PendingMap,
    next_call_id: AtomicU64,
    text_bytes: AtomicUsize,
    text_truncated: AtomicBool,
    image_count: AtomicUsize,
}

impl BridgeState {
    fn new(out_tx: mpsc::UnboundedSender<WorkerToHost>, pending: PendingMap) -> Self {
        Self {
            out_tx,
            pending,
            next_call_id: AtomicU64::new(1),
            text_bytes: AtomicUsize::new(0),
            text_truncated: AtomicBool::new(false),
            image_count: AtomicUsize::new(0),
        }
    }

    fn reset_limits(&self) {
        self.text_bytes.store(0, Ordering::Relaxed);
        self.text_truncated.store(false, Ordering::Relaxed);
        self.image_count.store(0, Ordering::Relaxed);
    }
}

/// Runs the QuickJS worker over stdin/stdout (used by `her browser repl-worker`).
pub async fn run_stdio_worker() -> std::io::Result<()> {
    run_worker(tokio::io::stdin(), tokio::io::stdout()).await
}

/// Runs the QuickJS worker over arbitrary async streams (used by both stdio and in-process tests).
pub async fn run_worker<R, W>(mut reader: R, mut writer: W) -> std::io::Result<()>
where
    R: AsyncRead + Send + Unpin + 'static,
    W: AsyncWrite + Send + Unpin + 'static,
{
    let (out_tx, mut out_rx) = mpsc::unbounded_channel::<WorkerToHost>();
    let writer_task = tokio::spawn(async move {
        while let Some(msg) = out_rx.recv().await {
            if write_frame(&mut writer, &msg).await.is_err() {
                break;
            }
        }
    });

    let pending: PendingMap = Arc::new(Mutex::new(HashMap::new()));
    let (cmd_tx, mut cmd_rx) = mpsc::unbounded_channel::<HostToWorker>();
    let pending_reader = pending.clone();
    let reader_task = tokio::spawn(async move {
        while let Ok(Some(msg)) = read_frame::<_, HostToWorker>(&mut reader).await {
            match msg {
                HostToWorker::HostResponse { call_id, result, error } => {
                    if let Some(tx) = pending_reader.lock().remove(&call_id) {
                        let _ = tx.send((result, error));
                    }
                }
                HostToWorker::Shutdown => {
                    let _ = cmd_tx.send(HostToWorker::Shutdown);
                    break;
                }
                other => {
                    if cmd_tx.send(other).is_err() {
                        break;
                    }
                }
            }
        }
        // Fail any inflight host calls when host disconnects.
        let drained: Vec<_> = pending_reader.lock().drain().map(|(_, tx)| tx).collect();
        for tx in drained {
            let _ = tx.send((None, Some(HostError::failed("host connection closed"))));
        }
    });

    let deadline: Arc<Mutex<Option<std::time::Instant>>> = Arc::new(Mutex::new(None));
    let interrupted = Arc::new(AtomicBool::new(false));
    let bridge = Arc::new(BridgeState::new(out_tx.clone(), pending));
    let (mut rt, mut ctx) = build_context(bridge.clone(), deadline.clone(), interrupted.clone())
        .await
        .map_err(std::io::Error::other)?;

    while let Some(cmd) = cmd_rx.recv().await {
        match cmd {
            HostToWorker::Exec { id, code, timeout_ms } => {
                bridge.reset_limits();
                interrupted.store(false, Ordering::SeqCst);
                *deadline.lock() = Some(std::time::Instant::now() + Duration::from_millis(timeout_ms.max(10)));
                let result = exec_code(&ctx, &code).await;
                *deadline.lock() = None;
                let was_interrupted = interrupted.swap(false, Ordering::SeqCst);
                let done = match result {
                    Ok(value) => WorkerToHost::ExecDone { id, value, error: None },
                    Err(mut err) => {
                        if was_interrupted {
                            err.message = format!("Script timed out after {timeout_ms}ms");
                        }
                        WorkerToHost::ExecDone {
                            id,
                            value: None,
                            error: Some(err),
                        }
                    }
                };
                if out_tx.send(done).is_err() {
                    break;
                }
            }
            HostToWorker::Reset { id } => {
                drop(ctx);
                drop(rt);
                let rebuilt = build_context(bridge.clone(), deadline.clone(), interrupted.clone())
                    .await
                    .map_err(std::io::Error::other)?;
                rt = rebuilt.0;
                ctx = rebuilt.1;
                if out_tx.send(WorkerToHost::ResetDone { id }).is_err() {
                    break;
                }
            }
            HostToWorker::Shutdown | HostToWorker::HostResponse { .. } => break,
        }
    }

    drop(ctx);
    drop(rt);
    drop(out_tx);
    reader_task.abort();
    let _ = writer_task.await;
    Ok(())
}

async fn build_context(
    bridge: Arc<BridgeState>,
    deadline: Arc<Mutex<Option<std::time::Instant>>>,
    interrupted: Arc<AtomicBool>,
) -> Result<(AsyncRuntime, AsyncContext), String> {
    let rt = AsyncRuntime::new().map_err(|e| format!("failed to create QuickJS runtime: {e}"))?;
    rt.set_memory_limit(MEMORY_LIMIT_BYTES).await;
    rt.set_max_stack_size(STACK_LIMIT_BYTES).await;
    rt.set_interrupt_handler(Some(Box::new(move || {
        let expired = deadline.lock().is_some_and(|d| std::time::Instant::now() >= d);
        if expired {
            interrupted.store(true, Ordering::SeqCst);
        }
        expired
    })))
    .await;
    let ctx = AsyncContext::full(&rt)
        .await
        .map_err(|e| format!("failed to create QuickJS context: {e}"))?;

    ctx.with(|ctx| -> rquickjs::Result<()> {
        let globals = ctx.globals();

        let b_call = bridge.clone();
        let call_fn = Function::new(
            ctx.clone(),
            Async(move |method: String, params_json: String| {
                let bridge = b_call.clone();
                async move {
                    let params: Value = serde_json::from_str(&params_json).unwrap_or_else(|_| json!({}));
                    let call_id = bridge.next_call_id.fetch_add(1, Ordering::Relaxed);
                    let (tx, rx) = oneshot::channel();
                    bridge.pending.lock().insert(call_id, tx);
                    if bridge
                        .out_tx
                        .send(WorkerToHost::HostCall { call_id, method, params })
                        .is_err()
                    {
                        bridge.pending.lock().remove(&call_id);
                        return json!({ "error": HostError::failed("host channel closed") }).to_string();
                    }
                    match rx.await {
                        Ok((result, None)) => json!({ "result": result.unwrap_or(Value::Null) }).to_string(),
                        Ok((_, Some(err))) => json!({ "error": err }).to_string(),
                        Err(_) => json!({ "error": HostError::failed("host call cancelled") }).to_string(),
                    }
                }
            }),
        )?;
        globals.set("__her_call", call_fn)?;

        let b_write = bridge.clone();
        let write_fn = Function::new(ctx.clone(), move |text: String| {
            let prev = b_write.text_bytes.fetch_add(text.len(), Ordering::Relaxed);
            if prev < MAX_OUTPUT_BYTES {
                let remaining = MAX_OUTPUT_BYTES - prev;
                if text.len() <= remaining {
                    let _ = b_write.out_tx.send(WorkerToHost::OutputText { text });
                } else {
                    let mut end = remaining;
                    while end > 0 && !text.is_char_boundary(end) {
                        end -= 1;
                    }
                    let mut clipped = text[..end].to_string();
                    clipped.push_str("\n...[output truncated]");
                    b_write.text_truncated.store(true, Ordering::Relaxed);
                    let _ = b_write.out_tx.send(WorkerToHost::OutputText { text: clipped });
                }
            } else if !b_write.text_truncated.swap(true, Ordering::Relaxed) {
                let _ = b_write.out_tx.send(WorkerToHost::OutputText {
                    text: "...[output truncated]".to_string(),
                });
            }
        })?;
        globals.set("__her_write", write_fn)?;

        let b_img = bridge.clone();
        let img_fn = Function::new(ctx.clone(), move |base64: String, mime: String| {
            let count = b_img.image_count.fetch_add(1, Ordering::Relaxed);
            if count < MAX_OUTPUT_IMAGES {
                let _ = b_img.out_tx.send(WorkerToHost::OutputImage { base64, mime });
            }
        })?;
        globals.set("__her_image", img_fn)?;

        ctx.eval::<(), _>(SDK_JS)?;
        Ok(())
    })
    .await
    .map_err(|e| format!("failed to initialize QuickJS SDK: {e}"))?;

    Ok((rt, ctx))
}

async fn exec_code(ctx: &AsyncContext, code: &str) -> Result<Option<String>, ExecError> {
    let wrapped = format!("(async () => {{\n{code}\n}})()");
    ctx.async_with(async |ctx| {
        let promise: Promise = match ctx.eval::<Promise, _>(wrapped).catch(&ctx) {
            Ok(p) => p,
            Err(caught) => return Err(format_caught(&ctx, caught)),
        };
        let value: JsValue = match promise.into_future::<JsValue>().await.catch(&ctx) {
            Ok(v) => v,
            Err(caught) => return Err(format_caught(&ctx, caught)),
        };
        if value.is_undefined() {
            return Ok(None);
        }
        Ok(Some(format_js_value(&ctx, value)))
    })
    .await
    .map_err(|e| ExecError {
        message: format!("JS runtime job error: {e}"),
        host_error: None,
    })?
}

fn format_js_value<'js>(ctx: &Ctx<'js>, value: JsValue<'js>) -> String {
    if let Some(s) = value.as_string().and_then(|s| s.to_string().ok()) {
        return s;
    }
    if let Ok(Some(json_str)) = ctx.json_stringify(value.clone())
        && let Ok(s) = json_str.to_string()
    {
        return s;
    }
    format!("{value:?}")
}

fn format_caught<'js>(ctx: &Ctx<'js>, caught: rquickjs::CaughtError<'js>) -> ExecError {
    match caught {
        rquickjs::CaughtError::Exception(exc) => {
            let mut host_error = None;
            if let Ok(he_val) = exc.get::<_, JsValue>("hostError")
                && !he_val.is_null()
                && !he_val.is_undefined()
                && let Ok(Some(json_str)) = ctx.json_stringify(he_val)
                && let Ok(raw) = json_str.to_string()
                && let Ok(parsed) = serde_json::from_str::<HostError>(&raw)
            {
                host_error = Some(parsed);
            }
            let message = exc
                .message()
                .filter(|m| !m.is_empty())
                .unwrap_or_else(|| format!("{exc}"));
            ExecError { message, host_error }
        }
        other => ExecError {
            message: other.to_string(),
            host_error: None,
        },
    }
}
