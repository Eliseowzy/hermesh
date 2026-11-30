use serde::Deserialize;
use serde::Serialize;
use serde_json::Value;
use tokio::io::AsyncRead;
use tokio::io::AsyncReadExt;
use tokio::io::AsyncWrite;
use tokio::io::AsyncWriteExt;

/// Maximum single length-prefixed JSON frame (32 MiB, covers screenshots and snapshots).
pub const MAX_FRAME_BYTES: usize = 32 << 20;

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(tag = "type", rename_all = "snake_case")]
pub enum HostToWorker {
    Exec {
        id: u64,
        code: String,
        timeout_ms: u64,
    },
    Reset {
        id: u64,
    },
    HostResponse {
        call_id: u64,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        result: Option<Value>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        error: Option<HostError>,
    },
    Shutdown,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(tag = "type", rename_all = "snake_case")]
pub enum WorkerToHost {
    HostCall {
        call_id: u64,
        method: String,
        params: Value,
    },
    OutputText {
        text: String,
    },
    OutputImage {
        base64: String,
        mime: String,
    },
    ExecDone {
        id: u64,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        value: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        error: Option<ExecError>,
    },
    ResetDone {
        id: u64,
    },
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
#[serde(tag = "kind", rename_all = "snake_case")]
pub enum HostErrorKind {
    ApprovalRequired { summary: String, reason: Option<String> },
    PermissionDenied { reason: String },
    PageChanged { now: String },
    SensitiveBlocked { reason: String },
    StaleRef { reason: String },
    Failed { message: String },
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
pub struct HostError {
    pub kind: HostErrorKind,
    pub message: String,
}

impl HostError {
    pub fn approval_required(summary: String, reason: Option<String>) -> Self {
        let message = match &reason {
            Some(r) if !r.is_empty() => format!("Approval required ({summary}): {r}"),
            _ => format!("Approval required: {summary}"),
        };
        Self {
            kind: HostErrorKind::ApprovalRequired { summary, reason },
            message,
        }
    }

    pub fn permission_denied(reason: impl Into<String>) -> Self {
        let reason = reason.into();
        let message = format!("Permission denied: {reason}");
        Self {
            kind: HostErrorKind::PermissionDenied { reason },
            message,
        }
    }

    pub fn page_changed(now: impl Into<String>) -> Self {
        let now = now.into();
        let message = format!("Page changed during operation (now {now}).");
        Self {
            kind: HostErrorKind::PageChanged { now },
            message,
        }
    }

    pub fn sensitive_blocked(reason: impl Into<String>) -> Self {
        let reason = reason.into();
        Self {
            message: reason.clone(),
            kind: HostErrorKind::SensitiveBlocked { reason },
        }
    }

    pub fn stale_ref(reason: impl Into<String>) -> Self {
        let reason = reason.into();
        Self {
            message: reason.clone(),
            kind: HostErrorKind::StaleRef { reason },
        }
    }

    pub fn failed(message: impl Into<String>) -> Self {
        let message = message.into();
        Self {
            kind: HostErrorKind::Failed { message: message.clone() },
            message,
        }
    }
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
pub struct ExecError {
    pub message: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub host_error: Option<HostError>,
}

pub async fn write_frame<W, T>(writer: &mut W, msg: &T) -> std::io::Result<()>
where
    W: AsyncWrite + Unpin,
    T: Serialize,
{
    let payload = serde_json::to_vec(msg).map_err(std::io::Error::other)?;
    if payload.len() > MAX_FRAME_BYTES {
        return Err(std::io::Error::new(
            std::io::ErrorKind::InvalidData,
            format!("frame exceeds max size ({} bytes)", payload.len()),
        ));
    }
    let len = (payload.len() as u32).to_le_bytes();
    writer.write_all(&len).await?;
    writer.write_all(&payload).await?;
    writer.flush().await
}

pub async fn read_frame<R, T>(reader: &mut R) -> std::io::Result<Option<T>>
where
    R: AsyncRead + Unpin,
    T: for<'de> Deserialize<'de>,
{
    let mut len_buf = [0u8; 4];
    match reader.read_exact(&mut len_buf).await {
        Ok(_) => {}
        Err(err) if err.kind() == std::io::ErrorKind::UnexpectedEof => return Ok(None),
        Err(err) => return Err(err),
    }
    let len = u32::from_le_bytes(len_buf) as usize;
    if len > MAX_FRAME_BYTES {
        return Err(std::io::Error::new(
            std::io::ErrorKind::InvalidData,
            format!("incoming frame too large ({len} bytes)"),
        ));
    }
    let mut buf = vec![0u8; len];
    reader.read_exact(&mut buf).await?;
    let value = serde_json::from_slice(&buf).map_err(std::io::Error::other)?;
    Ok(Some(value))
}
