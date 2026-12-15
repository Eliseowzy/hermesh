//! Sign in with OpenCode Console (Device Authorization Grant, RFC 8628) for OpenCode Go.
//! The profile is public; access and refresh tokens stay in the kernel credential store and never
//! cross RPC or enter models.toml.
use crate::{ConnectionError, Result};
use async_trait::async_trait;
use her_llm::connection::{Authorization, ConnectionRequest};
use her_llm::credentials::CredentialStore;
use her_llm::{AuthConfig, Credentials, LlmError, ModelRegistry, ProviderConfig};
use her_protocol::api::{ConnectionState, ConnectionView, OpenCodeLoginState, OpenCodeStatus};
use parking_lot::{Mutex, RwLock};
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::{
    fs::File,
    io::Write,
    path::{Path, PathBuf},
    sync::{Arc, Weak},
    time::{Duration, Instant},
};
use tokio_util::sync::CancellationToken;
use url::Url;

pub const ID: &str = "opencode-go";
const CLIENT_ID: &str = "hermesh";
const DEFAULT_CONSOLE: &str = "https://opencode.ai/console";
const DEFAULT_INFERENCE: &str = "https://opencode.ai/inference/go";
const REQUEST_TIMEOUT: Duration = Duration::from_secs(30);
const MAX_POLL_INTERVAL: Duration = Duration::from_secs(60);

#[derive(Clone)]
struct Endpoints {
    console: String,
    inference: String,
    overridden: bool,
}

impl Default for Endpoints {
    fn default() -> Self {
        // A debug-build-only loopback fixture. Distribution builds cannot redirect credentials.
        #[cfg(debug_assertions)]
        if std::env::var("HER_CREDENTIAL_STORE").as_deref() == Ok("file")
            && let Ok(base) = std::env::var("HER_TEST_OPENCODE_BASE")
            && let Ok(u) = Url::parse(&base)
            && u.scheme() == "http"
            && u.host_str() == Some("127.0.0.1")
            && u.username().is_empty()
            && u.password().is_none()
        {
            let root = base.trim_end_matches('/');
            return Self {
                console: format!("{root}/console"),
                inference: format!("{root}/inference/go"),
                overridden: true,
            };
        }
        Self {
            console: DEFAULT_CONSOLE.into(),
            inference: DEFAULT_INFERENCE.into(),
            overridden: false,
        }
    }
}

#[derive(Default, Clone, Serialize, Deserialize)]
struct Profile {
    enabled: bool,
    #[serde(default)]
    needs_login: bool,
    #[serde(default)]
    org_id: Option<String>,
    #[serde(default)]
    fetched_at: Option<String>,
}

#[derive(Serialize, Deserialize)]
struct Tokens {
    access: String,
    refresh: String,
    expires_at: i64,
}

struct Login {
    id: String,
    url: String,
    user_code: String,
    expires_in: u64,
    state: OpenCodeLoginState,
    message: Option<String>,
    cancel: CancellationToken,
}

pub struct OpenCodeGo {
    dir: PathBuf,
    credential_key: String,
    registry: Weak<ModelRegistry>,
    endpoints: Endpoints,
    login: Mutex<Option<Login>>,
    seen: Mutex<Option<Vec<u8>>>,
    changed: RwLock<Option<crate::Changed>>,
    cancellation: RwLock<CancellationToken>,
}

fn failure(code: &str, message: &str) -> ConnectionError {
    ConnectionError::new(code, message)
}

fn storage() -> ConnectionError {
    failure(
        "credential_storage",
        "Cannot read or save the OpenCode Go connection securely",
    )
}

fn login_required() -> ConnectionError {
    failure("connection_login_required", "Sign in to OpenCode Go again")
}

fn now() -> i64 {
    chrono::Utc::now().timestamp()
}

fn extract_error_message(body: &Value) -> Option<String> {
    body.pointer("/error/message")
        .or_else(|| body.get("message"))
        .or_else(|| body.get("error_description"))
        .and_then(Value::as_str)
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(str::to_string)
}

impl OpenCodeGo {
    pub(crate) fn new(home: &Path, registry: &Arc<ModelRegistry>) -> Arc<Self> {
        let key = crate::platform::digest(home.to_string_lossy().as_bytes());
        Arc::new(Self {
            dir: home.join("connections/opencode-go"),
            credential_key: format!("opencode-go-{}", &key[..16]),
            registry: Arc::downgrade(registry),
            endpoints: Endpoints::default(),
            login: Mutex::new(None),
            seen: Mutex::new(None),
            changed: RwLock::new(None),
            cancellation: RwLock::new(CancellationToken::new()),
        })
    }

    pub(crate) fn on_change(&self, callback: crate::Changed) {
        *self.changed.write() = Some(callback);
    }

    fn notify(&self) {
        if let Some(callback) = self.changed.read().clone() {
            callback();
        }
    }

    fn store(&self) -> Result<Box<dyn CredentialStore>> {
        #[cfg(test)]
        {
            Ok(Box::new(her_llm::credentials::FileStore {
                path: self.dir.join("tokens.toml"),
            }))
        }
        #[cfg(not(test))]
        {
            her_llm::credentials::default_store(self.dir.join("tokens.toml")).ok_or_else(storage)
        }
    }

    fn http(&self) -> Result<reqwest::Client> {
        self.registry
            .upgrade()
            .and_then(|r| r.http_client().ok())
            .ok_or_else(|| failure("network", "HTTP client is unavailable"))
    }

    fn read(&self) -> Result<Profile> {
        match std::fs::read(self.dir.join("profile.json")) {
            Ok(data) => serde_json::from_slice(&data).map_err(|_| storage()),
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(Profile::default()),
            Err(_) => Err(storage()),
        }
    }

    fn save(&self, p: &Profile) -> Result<()> {
        std::fs::create_dir_all(&self.dir).map_err(|_| storage())?;
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            std::fs::set_permissions(&self.dir, std::fs::Permissions::from_mode(0o700))
                .map_err(|_| storage())?;
        }
        let mut opts = std::fs::OpenOptions::new();
        opts.write(true).create(true).truncate(true);
        #[cfg(unix)]
        {
            use std::os::unix::fs::OpenOptionsExt;
            opts.mode(0o600);
        }
        let path = self.dir.join("profile.tmp");
        let mut file = opts.open(&path).map_err(|_| storage())?;
        file.write_all(&serde_json::to_vec(p).map_err(|_| storage())?)
            .map_err(|_| storage())?;
        file.sync_all().map_err(|_| storage())?;
        std::fs::rename(path, self.dir.join("profile.json")).map_err(|_| storage())
    }

    fn lock_file(&self, name: &str) -> Result<File> {
        std::fs::create_dir_all(&self.dir).map_err(|_| storage())?;
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            std::fs::set_permissions(&self.dir, std::fs::Permissions::from_mode(0o700))
                .map_err(|_| storage())?;
        }
        let mut opts = std::fs::OpenOptions::new();
        opts.read(true).write(true).create(true).truncate(false);
        #[cfg(unix)]
        {
            use std::os::unix::fs::OpenOptionsExt;
            opts.mode(0o600);
        }
        opts.open(self.dir.join(name)).map_err(|_| storage())
    }

    async fn lock(&self) -> Result<File> {
        let file = self.lock_file("state.lock")?;
        tokio::time::timeout(Duration::from_secs(90), async {
            loop {
                match file.try_lock() {
                    Ok(()) => return Ok(file),
                    Err(std::fs::TryLockError::WouldBlock) => {
                        tokio::time::sleep(Duration::from_millis(50)).await
                    }
                    Err(_) => return Err(storage()),
                }
            }
        })
        .await
        .map_err(|_| {
            failure(
                "connection_busy",
                "OpenCode Go connection is busy; retry shortly",
            )
        })?
    }

    fn tokens(&self) -> Result<Tokens> {
        let raw = self
            .store()?
            .get(&self.credential_key)
            .map_err(|_| storage())?
            .ok_or_else(login_required)?;
        serde_json::from_str(&raw).map_err(|_| storage())
    }

    fn save_tokens(&self, t: &Tokens) -> Result<()> {
        self.store()?
            .set(
                &self.credential_key,
                &serde_json::to_string(t).map_err(|_| storage())?,
            )
            .map_err(|_| storage())
    }

    fn overlay_provider(&self, registry: &ModelRegistry) -> Option<ProviderConfig> {
        let mut p = registry.builtin_provider(ID)?;
        p.auth = AuthConfig::Managed;
        p.plan = None;
        if self.endpoints.overridden {
            p.base_url = format!("{}/openai/v1", self.endpoints.inference);
            if let Some(ep) = p.endpoints.get_mut("anthropic-messages") {
                ep.base_url = format!("{}/anthropic", self.endpoints.inference);
            }
        }
        Some(p)
    }

    fn view(p: &Profile) -> Option<ConnectionView> {
        if !p.enabled {
            return None;
        }
        Some(ConnectionView {
            connection_id: ID.into(),
            provider_id: ID.into(),
            adapter_id: ID.into(),
            display_name: "OpenCode Go".into(),
            state: if p.needs_login {
                ConnectionState::NeedsLogin
            } else {
                ConnectionState::Ready
            },
            reason_code: p.needs_login.then(|| "connection_login_required".into()),
            diagnostic: None,
            models: Vec::new(),
            models_fetched_at: p.fetched_at.clone(),
        })
    }

    /// Reload public configuration, including changes made by another her process.
    pub fn sync(&self) -> Result<Option<ConnectionView>> {
        let p = self.read()?;
        let bytes = serde_json::to_vec(&p).map_err(|_| storage())?;
        let mut seen = self.seen.lock();
        if seen.as_ref() != Some(&bytes) {
            if let Some(registry) = self.registry.upgrade() {
                if p.enabled && !p.needs_login {
                    if let Some(provider) = self.overlay_provider(&registry) {
                        registry
                            .replace_builtin_source(ID, Some(provider))
                            .map_err(|_| storage())?;
                    }
                } else {
                    self.cancellation.read().cancel();
                    let _ = registry.replace_builtin_source(ID, None);
                }
            }
            {
                let mut login = self.login.lock();
                if login
                    .as_ref()
                    .is_some_and(|l| !matches!(l.state, OpenCodeLoginState::Pending))
                {
                    *login = None;
                }
            }
            *seen = Some(bytes);
            drop(seen);
            self.notify();
        }
        Ok(Self::view(&p))
    }

    pub fn status(&self) -> Result<OpenCodeStatus> {
        let connection = self.sync()?;
        let login = self.login.lock();
        if let Some(l) = login.as_ref() {
            return Ok(OpenCodeStatus {
                state: l.state.clone(),
                login_id: Some(l.id.clone()),
                authorize_url: matches!(l.state, OpenCodeLoginState::Pending)
                    .then(|| l.url.clone()),
                user_code: matches!(l.state, OpenCodeLoginState::Pending)
                    .then(|| l.user_code.clone()),
                expires_in: matches!(l.state, OpenCodeLoginState::Pending).then_some(l.expires_in),
                message: l.message.clone(),
                connection,
            });
        }
        let state = if connection
            .as_ref()
            .is_some_and(|c| matches!(c.state, ConnectionState::Ready))
        {
            OpenCodeLoginState::Connected
        } else {
            OpenCodeLoginState::Idle
        };
        Ok(OpenCodeStatus {
            state,
            login_id: None,
            authorize_url: None,
            user_code: None,
            expires_in: None,
            message: None,
            connection,
        })
    }

    /// Starts an OpenCode Console Device Authorization Grant and polls for approval in the background.
    pub async fn start(self: &Arc<Self>) -> Result<OpenCodeStatus> {
        // Cancel any previous pending sign-in before starting a new one.
        if let Some(prev) = self.login.lock().take() {
            prev.cancel.cancel();
        }
        let http = self.http()?;
        let url = format!("{}/auth/device/code", self.endpoints.console);
        let response = http
            .post(&url)
            .timeout(REQUEST_TIMEOUT)
            .header(reqwest::header::ACCEPT, "application/json")
            .json(&json!({ "client_id": CLIENT_ID, "supports_org_scope": true }))
            .send()
            .await
            .map_err(|_| {
                failure(
                    "network",
                    "Could not reach OpenCode Console to start sign-in",
                )
            })?;
        let status = response.status();
        let body: Value = response.json().await.map_err(|_| {
            failure(
                "protocol",
                "OpenCode Console returned an invalid sign-in response",
            )
        })?;
        if !status.is_success() {
            let msg = extract_error_message(&body).unwrap_or_else(|| {
                format!(
                    "OpenCode Console sign-in request failed (HTTP {})",
                    status.as_u16()
                )
            });
            return Err(failure("oauth_start_failed", &msg));
        }

        let device_code = body["device_code"]
            .as_str()
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .ok_or_else(|| {
                failure(
                    "protocol",
                    "OpenCode Console did not return a device code",
                )
            })?
            .to_string();
        let user_code = body["user_code"]
            .as_str()
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .ok_or_else(|| {
                failure("protocol", "OpenCode Console did not return a user code")
            })?
            .to_string();
        let raw_link = body["verification_uri_complete"]
            .as_str()
            .or_else(|| body["verification_uri"].as_str())
            .ok_or_else(|| {
                failure(
                    "protocol",
                    "OpenCode Console did not return a verification URL",
                )
            })?;
        let base_console = Url::parse(&format!("{}/", self.endpoints.console))
            .map_err(|_| failure("protocol", "Invalid OpenCode Console base URL"))?;
        let verify_url = base_console.join(raw_link).map_err(|_| {
            failure(
                "protocol",
                "OpenCode Console returned an invalid verification URL",
            )
        })?;
        if verify_url.origin() != base_console.origin()
            || !verify_url.username().is_empty()
            || verify_url.password().is_some()
        {
            return Err(failure(
                "protocol",
                "OpenCode Console returned an untrusted verification URL",
            ));
        }
        let expires_in = body["expires_in"].as_u64().filter(|&n| n > 0).unwrap_or(600);
        let interval_secs = body["interval"].as_u64().filter(|&n| n > 0).unwrap_or(5);

        let login_id = uuid::Uuid::new_v4().to_string();
        let cancel = CancellationToken::new();
        {
            let mut slot = self.login.lock();
            *slot = Some(Login {
                id: login_id.clone(),
                url: verify_url.to_string(),
                user_code: user_code.clone(),
                expires_in,
                state: OpenCodeLoginState::Pending,
                message: None,
                cancel: cancel.clone(),
            });
        }
        self.notify();

        let this = Arc::clone(self);
        let poll_id = login_id.clone();
        tokio::spawn(async move {
            this.poll_device(
                poll_id,
                device_code,
                Duration::from_secs(interval_secs),
                Duration::from_secs(expires_in),
                cancel,
            )
            .await;
        });

        self.status()
    }

    async fn poll_device(
        self: Arc<Self>,
        login_id: String,
        device_code: String,
        mut interval: Duration,
        lifetime: Duration,
        cancel: CancellationToken,
    ) {
        let deadline = Instant::now() + lifetime;
        loop {
            let now_instant = Instant::now();
            if now_instant >= deadline {
                self.finish_login(
                    &login_id,
                    OpenCodeLoginState::Failed,
                    Some("OpenCode Go sign-in code expired. Start sign-in again.".into()),
                );
                return;
            }
            let wait = interval.min(deadline.saturating_duration_since(now_instant));
            tokio::select! {
                biased;
                _ = cancel.cancelled() => {
                    self.finish_login(&login_id, OpenCodeLoginState::Cancelled, Some("OpenCode Go sign-in cancelled".into()));
                    return;
                }
                () = tokio::time::sleep(wait) => {}
            }
            if cancel.is_cancelled() {
                self.finish_login(
                    &login_id,
                    OpenCodeLoginState::Cancelled,
                    Some("OpenCode Go sign-in cancelled".into()),
                );
                return;
            }
            match self.exchange_device_code(&device_code).await {
                PollOutcome::Pending => continue,
                PollOutcome::SlowDown => {
                    interval = (interval + Duration::from_secs(5)).min(MAX_POLL_INTERVAL);
                    continue;
                }
                PollOutcome::Token { tokens, org_id } => {
                    if cancel.is_cancelled() {
                        self.finish_login(
                            &login_id,
                            OpenCodeLoginState::Cancelled,
                            Some("OpenCode Go sign-in cancelled".into()),
                        );
                        return;
                    }
                    match self.complete_login(tokens, org_id).await {
                        Ok(()) => {
                            self.finish_login(&login_id, OpenCodeLoginState::Connected, None);
                        }
                        Err(err) => {
                            self.finish_login(
                                &login_id,
                                OpenCodeLoginState::Failed,
                                Some(err.into_message()),
                            );
                        }
                    }
                    return;
                }
                PollOutcome::Failed(message) => {
                    self.finish_login(&login_id, OpenCodeLoginState::Failed, Some(message));
                    return;
                }
            }
        }
    }

    fn finish_login(&self, login_id: &str, state: OpenCodeLoginState, message: Option<String>) {
        let mut changed = false;
        {
            let mut slot = self.login.lock();
            if let Some(current) = slot.as_mut()
                && current.id == login_id
            {
                current.state = state;
                current.message = message;
                changed = true;
            }
        }
        if changed {
            self.notify();
        }
    }

    async fn exchange_device_code(&self, device_code: &str) -> PollOutcome {
        let Ok(http) = self.http() else {
            return PollOutcome::Failed("HTTP client is unavailable".into());
        };
        let url = format!("{}/auth/device/token", self.endpoints.console);
        let response = match http
            .post(&url)
            .timeout(REQUEST_TIMEOUT)
            .header(reqwest::header::ACCEPT, "application/json")
            .json(&json!({
                "client_id": CLIENT_ID,
                "grant_type": "urn:ietf:params:oauth:grant-type:device_code",
                "device_code": device_code,
            }))
            .send()
            .await
        {
            Ok(r) => r,
            Err(_) => return PollOutcome::Pending,
        };
        let status = response.status();
        let body: Value = match response.json().await {
            Ok(v) => v,
            Err(_) => {
                return PollOutcome::Failed(format!(
                    "OpenCode Console returned an invalid token response (HTTP {})",
                    status.as_u16()
                ));
            }
        };
        if let Some(code) = body["error"].as_str() {
            return match code {
                "authorization_pending" => PollOutcome::Pending,
                "slow_down" => PollOutcome::SlowDown,
                "access_denied" => {
                    PollOutcome::Failed("OpenCode Go sign-in was denied.".into())
                }
                "expired_token" => {
                    PollOutcome::Failed("OpenCode Go sign-in code expired. Start sign-in again.".into())
                }
                other => PollOutcome::Failed(
                    extract_error_message(&body)
                        .unwrap_or_else(|| format!("OpenCode Go sign-in failed ({other}).")),
                ),
            };
        }
        if !status.is_success() {
            return PollOutcome::Failed(extract_error_message(&body).unwrap_or_else(|| {
                format!("OpenCode Go sign-in failed (HTTP {})", status.as_u16())
            }));
        }
        match parse_tokens(&body) {
            Ok((tokens, org_id)) => PollOutcome::Token { tokens, org_id },
            Err(e) => PollOutcome::Failed(e.into_message()),
        }
    }

    async fn verify_entitlement(&self, access_token: &str) -> Result<()> {
        let http = self.http()?;
        let url = format!("{}/v1/usage", self.endpoints.inference);
        let response = http
            .get(&url)
            .timeout(REQUEST_TIMEOUT)
            .header(reqwest::header::ACCEPT, "application/json")
            .bearer_auth(access_token)
            .send()
            .await
            .map_err(|_| {
                failure(
                    "network",
                    "Could not verify OpenCode Go subscription status",
                )
            })?;
        let status = response.status();
        if status.is_success() {
            return Ok(());
        }
        let body: Value = response.json().await.unwrap_or(Value::Null);
        let message = extract_error_message(&body).unwrap_or_else(|| match status.as_u16() {
            403 => "OpenCode Go subscription required for this workspace.".into(),
            401 => "OpenCode Go sign-in was rejected.".into(),
            code => format!("Could not verify OpenCode Go subscription (HTTP {code})."),
        });
        Err(failure(
            if status.as_u16() == 403 {
                "subscription_required"
            } else {
                "connection_login_required"
            },
            &message,
        ))
    }

    async fn complete_login(&self, tokens: Tokens, org_id: Option<String>) -> Result<()> {
        self.verify_entitlement(&tokens.access).await?;
        let _lock = self.lock().await?;
        self.save_tokens(&tokens)?;
        let mut p = self.read()?;
        p.enabled = true;
        p.needs_login = false;
        p.org_id = org_id.or(p.org_id);
        self.save(&p)?;
        *self.cancellation.write() = CancellationToken::new();
        self.sync()?;
        if let Some(registry) = self.registry.upgrade()
            && registry
                .refresh_list(ID, Some(tokens.access.clone()))
                .await
                .is_ok()
        {
            p.fetched_at = Some(her_llm::discovery::now());
            let _ = self.save(&p);
            let _ = self.sync();
        }
        Ok(())
    }

    pub fn cancel(&self, login_id: &str) -> Result<OpenCodeStatus> {
        let mut slot = self.login.lock();
        if let Some(l) = slot.as_mut()
            && l.id == login_id
            && matches!(l.state, OpenCodeLoginState::Pending)
        {
            l.state = OpenCodeLoginState::Cancelled;
            l.message = Some("OpenCode Go sign-in cancelled".into());
            l.cancel.cancel();
        }
        drop(slot);
        self.notify();
        self.status()
    }

    pub async fn logout(&self) -> Result<OpenCodeStatus> {
        if let Some(prev) = self.login.lock().take() {
            prev.cancel.cancel();
        }
        let _lock = self.lock().await?;
        let _ = self.store()?.delete(&self.credential_key);
        let mut p = self.read()?;
        p.enabled = false;
        p.needs_login = false;
        p.org_id = None;
        p.fetched_at = None;
        self.save(&p)?;
        self.cancellation.read().cancel();
        self.sync()?;
        self.status()
    }

    pub async fn forget(&self) -> Result<OpenCodeStatus> {
        self.logout().await
    }

    pub async fn refresh(&self) -> Result<()> {
        let tokens = self.access(None).await?;
        self.verify_entitlement(&tokens.access).await?;
        if let Some(registry) = self.registry.upgrade() {
            registry
                .refresh_list(ID, Some(tokens.access))
                .await
                .map_err(|e| failure("catalog", &e.message))?;
        }
        let _lock = self.lock().await?;
        let mut p = self.read()?;
        p.fetched_at = Some(her_llm::discovery::now());
        self.save(&p)?;
        self.sync()?;
        Ok(())
    }

    async fn access(&self, rejected: Option<&str>) -> Result<Tokens> {
        let _lock = self.lock().await?;
        let mut p = self.read()?;
        if !p.enabled || p.needs_login {
            return Err(login_required());
        }
        let tokens = self.tokens()?;
        if tokens.expires_at > now() + 60 && rejected.is_none_or(|r| r != tokens.access) {
            return Ok(tokens);
        }
        let http = self.http()?;
        let url = format!("{}/auth/device/token", self.endpoints.console);
        let response = http
            .post(&url)
            .timeout(REQUEST_TIMEOUT)
            .header(reqwest::header::ACCEPT, "application/json")
            .json(&json!({
                "client_id": CLIENT_ID,
                "grant_type": "refresh_token",
                "refresh_token": tokens.refresh,
            }))
            .send()
            .await
            .map_err(|_| {
                ConnectionError::new("network_error", "Could not refresh OpenCode Go session")
            })?;
        let status = response.status();
        let body: Value = response.json().await.unwrap_or(Value::Null);
        if !status.is_success() || body.get("error").is_some() {
            let permanent = status.as_u16() == 400
                || status.as_u16() == 401
                || body["error"].as_str() == Some("invalid_grant");
            if permanent {
                p.needs_login = true;
                let _ = self.save(&p);
                let _ = self.store().and_then(|s| {
                    s.delete(&self.credential_key).map_err(|_| storage())
                });
                let _ = self.sync();
                return Err(login_required());
            }
            let msg = extract_error_message(&body).unwrap_or_else(|| {
                format!(
                    "OpenCode Go session refresh failed (HTTP {})",
                    status.as_u16()
                )
            });
            return Err(ConnectionError::new("service_unavailable", &msg));
        }
        let (refreshed, org_id) = parse_tokens(&body)?;
        self.save_tokens(&refreshed)?;
        if org_id.is_some() && org_id != p.org_id {
            p.org_id = org_id;
            let _ = self.save(&p);
        }
        Ok(refreshed)
    }

    pub(crate) async fn begin(
        self: &Arc<Self>,
        provider: &str,
        _model: &str,
    ) -> std::result::Result<Box<dyn ConnectionRequest>, LlmError> {
        if provider != ID {
            return Err(failure("not_found", "Connection not found").llm());
        }
        let p = self.read().map_err(|e| e.llm())?;
        if !p.enabled || p.needs_login {
            return Err(login_required().llm());
        }
        Ok(Box::new(OpenCodeRequest {
            opencode: Arc::clone(self),
            last: Mutex::new(None),
            cancellation: self.cancellation.read().clone(),
        }))
    }
}

enum PollOutcome {
    Pending,
    SlowDown,
    Token {
        tokens: Tokens,
        org_id: Option<String>,
    },
    Failed(String),
}

fn parse_tokens(body: &Value) -> Result<(Tokens, Option<String>)> {
    let access = body["access_token"]
        .as_str()
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .ok_or_else(|| failure("protocol", "OpenCode Console returned no access token"))?
        .to_string();
    let refresh = body["refresh_token"]
        .as_str()
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .ok_or_else(|| failure("protocol", "OpenCode Console returned no refresh token"))?
        .to_string();
    let expires_in = body["expires_in"].as_i64().filter(|&n| n > 0).unwrap_or(3600);
    let org_id = body["org_id"]
        .as_str()
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(str::to_string);
    Ok((
        Tokens {
            access,
            refresh,
            expires_at: now() + expires_in,
        },
        org_id,
    ))
}

struct OpenCodeRequest {
    opencode: Arc<OpenCodeGo>,
    last: Mutex<Option<String>>,
    cancellation: CancellationToken,
}

#[async_trait]
impl ConnectionRequest for OpenCodeRequest {
    async fn authorize(&self, rejected: bool) -> std::result::Result<Authorization, LlmError> {
        let prev = if rejected {
            self.last.lock().clone()
        } else {
            None
        };
        let tokens = self
            .opencode
            .access(prev.as_deref())
            .await
            .map_err(|e| e.llm())?;
        *self.last.lock() = Some(tokens.access.clone());
        Ok(Authorization {
            // Empty base_url preserves each model's resolved endpoint (openai-chat vs anthropic-messages).
            base_url: String::new(),
            credentials: Credentials::with_key(tokens.access),
            transport: None,
        })
    }

    fn cancellation(&self) -> CancellationToken {
        self.cancellation.clone()
    }

    fn failed(&self, error: &mut LlmError) {
        if error.status == Some(401) {
            error.message = login_required().into_message();
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use her_llm::{Catalog, Context, Message, RegistryOptions, RequestOptions, StreamEvent, UserMessage};
    use futures::StreamExt;
    use wiremock::matchers::{body_partial_json, header, header_exists, method, path};
    use wiremock::{Mock, MockServer, ResponseTemplate};

    fn test_opencode(home: &Path, base: &str) -> (Arc<ModelRegistry>, Arc<OpenCodeGo>) {
        let registry = Arc::new(ModelRegistry::new(
            Catalog::builtin().unwrap(),
            RegistryOptions {
                models_dir: Some(home.join("models")),
                ..Default::default()
            },
        ));
        let key = crate::platform::digest(home.to_string_lossy().as_bytes());
        let oc = Arc::new(OpenCodeGo {
            dir: home.join("connections/opencode-go"),
            credential_key: format!("opencode-go-{}", &key[..16]),
            registry: Arc::downgrade(&registry),
            endpoints: Endpoints {
                console: format!("{base}/console"),
                inference: format!("{base}/inference/go"),
                overridden: true,
            },
            login: Mutex::new(None),
            seen: Mutex::new(None),
            changed: RwLock::new(None),
            cancellation: RwLock::new(CancellationToken::new()),
        });
        struct Auth(Arc<OpenCodeGo>);
        #[async_trait]
        impl her_llm::connection::ConnectionAuthorizer for Auth {
            async fn begin(
                &self,
                provider: &str,
                model: &str,
                _http: reqwest::Client,
            ) -> std::result::Result<Box<dyn ConnectionRequest>, LlmError> {
                self.0.begin(provider, model).await
            }
        }
        registry.install_authorizer(Arc::new(Auth(Arc::clone(&oc))));
        (registry, oc)
    }

    #[tokio::test]
    async fn device_login_verifies_entitlement_streams_with_session_header_and_refreshes() {
        let _ = std::fs::create_dir_all(std::env::temp_dir());
        let home = tempfile::tempdir().unwrap();
        let server = MockServer::start().await;

        // 1. Device code start
        Mock::given(method("POST"))
            .and(path("/console/auth/device/code"))
            .and(body_partial_json(json!({"client_id": "hermesh", "supports_org_scope": true})))
            .respond_with(ResponseTemplate::new(200).set_body_json(json!({
                "device_code": "dev-123",
                "user_code": "ABCD-1234",
                "verification_uri_complete": "/console/device?user_code=ABCD-1234&client_id=hermesh",
                "expires_in": 60,
                "interval": 1,
            })))
            .mount(&server)
            .await;

        // 2. First poll returns pending, second returns tokens; refresh returns rotated token.
        Mock::given(method("POST"))
            .and(path("/console/auth/device/token"))
            .and(body_partial_json(json!({"grant_type": "urn:ietf:params:oauth:grant-type:device_code", "device_code": "dev-123"})))
            .respond_with(ResponseTemplate::new(200).set_body_json(json!({
                "access_token": "tok-initial",
                "refresh_token": "ref-1",
                "expires_in": 3600,
                "org_id": "org-1"
            })))
            .mount(&server)
            .await;
        Mock::given(method("POST"))
            .and(path("/console/auth/device/token"))
            .and(body_partial_json(json!({"grant_type": "refresh_token", "refresh_token": "ref-1"})))
            .respond_with(ResponseTemplate::new(200).set_body_json(json!({
                "access_token": "tok-refreshed",
                "refresh_token": "ref-2",
                "expires_in": 3600,
            })))
            .mount(&server)
            .await;

        // 3. Usage check confirms Go subscription
        Mock::given(method("GET"))
            .and(path("/inference/go/v1/usage"))
            .and(header("authorization", "Bearer tok-initial"))
            .respond_with(ResponseTemplate::new(200).set_body_json(json!({
                "usage": {"rolling": {"status": "ok", "percent": 10}}
            })))
            .mount(&server)
            .await;

        // 4. Models list
        Mock::given(method("GET"))
            .and(path("/inference/go/openai/v1/models"))
            .respond_with(ResponseTemplate::new(200).set_body_json(json!({
                "data": [{
                    "id": "kimi-k3.1-pro",
                    "owned_by": "opencode",
                    "type": "chat",
                    "name": "Kimi K3.1 Pro",
                    "limit": {"context": 262144, "output": 65536},
                    "capabilities": {"tools": {"supported": true}, "reasoning": {"supported": true, "effort": ["low", "high", "max"]}},
                    "api": {"chat-completions": {"base_url": "https://opencode.ai/inference/go/openai/v1"}}
                }]
            })))
            .mount(&server)
            .await;

        // 5. Chat inference: first token returns 401 -> triggers refresh -> refreshed token succeeds with x-opencode-session
        Mock::given(method("POST"))
            .and(path("/inference/go/openai/v1/chat/completions"))
            .and(header("authorization", "Bearer tok-initial"))
            .respond_with(ResponseTemplate::new(401).set_body_json(json!({"error": {"message": "expired"}})))
            .expect(1)
            .mount(&server)
            .await;
        let sse = "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n";
        Mock::given(method("POST"))
            .and(path("/inference/go/openai/v1/chat/completions"))
            .and(header("authorization", "Bearer tok-refreshed"))
            .and(header_exists("x-opencode-session"))
            .respond_with(ResponseTemplate::new(200).set_body_raw(sse, "text/event-stream"))
            .expect(1)
            .mount(&server)
            .await;

        let (registry, oc) = test_opencode(home.path(), &server.uri());
        // Ensure credential store uses file inside tempdir via directly testing start/poll
        // Note: OpenCodeGo::store() uses HER_CREDENTIAL_STORE; in unit tests we test with a local file store.
        let started = oc.start().await.unwrap();
        assert!(matches!(started.state, OpenCodeLoginState::Pending));
        assert_eq!(started.user_code.as_deref(), Some("ABCD-1234"));
        assert!(started.authorize_url.as_deref().unwrap().contains("ABCD-1234"));

        // Wait for background poll to finish
        for _ in 0..40 {
            if matches!(oc.status().unwrap().state, OpenCodeLoginState::Connected) {
                break;
            }
            tokio::time::sleep(Duration::from_millis(100)).await;
        }
        let st = oc.status().unwrap();
        assert!(matches!(st.state, OpenCodeLoginState::Connected), "status: {st:?}");
        assert_eq!(registry.auth_status(ID), Some(her_llm::AuthStatus::Managed));

        // Stream triggers 401 -> refresh -> succeeds with x-opencode-session
        let model = registry.resolve("opencode-go/kimi-k3.1-pro").unwrap().model;
        let ctx = Context {
            system: String::new(),
            messages: vec![Message::User(UserMessage::text("hi").into())],
            tools: vec![],
        };
        let events: Vec<_> = registry
            .stream(model, ctx, RequestOptions { cache_key: Some("ses_1".into()), ..Default::default() })
            .collect()
            .await;
        assert!(matches!(events.last(), Some(StreamEvent::Done(m)) if m.text() == "hello"));

        // Logout reverts to built-in API-key provider
        let after = oc.logout().await.unwrap();
        assert!(matches!(after.state, OpenCodeLoginState::Idle));
        assert!(registry.provider(ID).unwrap().plan.is_some());
    }
}
