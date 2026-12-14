//! The `mesh` group: tools that a host outside the kernel gives a bot's own conversation and runs
//! for it. The kernel has no words of its own for them: the group's line in the catalog, its
//! guidelines and its tools' definitions are the host's, and so is what the user reads when a
//! call that writes asks for approval. The service's side is behind [`MeshHost`].

use async_trait::async_trait;
use her_llm::ToolSpec;
use her_protocol::api::MeshCallResult;
use her_protocol::api::MeshDescribeResult;
use her_protocol::api::MeshHostGroup;
use her_tools::ApprovalWords;
use her_tools::Tool;
use her_tools::ToolCtx;
use her_tools::ToolError;
use her_tools::ToolKind;
use her_tools::ToolOutput;
use serde_json::Value;
use std::borrow::Cow;
use std::sync::Arc;
use std::sync::atomic::AtomicU64;
use std::sync::atomic::Ordering;

use crate::deferred::Group;

pub const GROUP: &str = "mesh";

/// The service's side of the host-provided deferred tool groups (`mesh` and any scoped groups),
/// for one bot's conversation. Errors are one sentence for the model.
#[async_trait]
pub trait MeshHost: Send + Sync + 'static {
    /// The groups offered to this conversation now (empty while no host offers matching tools),
    /// with a generation number that changes whenever the host's offering does.
    fn groups(&self) -> (u64, Vec<Arc<MeshHostGroup>>);
    /// What a call that writes would do, as `mesh/describe` answers.
    async fn describe(&self, name: &str, arguments: &Value) -> Result<MeshDescribeResult, String>;
    /// Runs one tool, as `mesh/call` does.
    async fn call(&self, call_id: &str, name: &str, arguments: Value) -> Result<MeshCallResult, String>;
}

/// How a bot's conversation reaches the mesh host, and which of its groups the session has.
pub(crate) struct MeshLink {
    host: Arc<dyn MeshHost>,
    /// The number of the groups that `groups` gave last.
    applied: AtomicU64,
    /// A routine's unattended run executes mesh tools without interactive approval prompts.
    routine_run: bool,
}

impl MeshLink {
    pub(crate) fn new(host: Arc<dyn MeshHost>, routine_run: bool) -> Self {
        Self { host, applied: AtomicU64::new(u64::MAX), routine_run }
    }

    /// Whether the host's groups are no longer the ones `groups` gave last.
    pub(crate) fn changed(&self) -> bool {
        self.host.groups().0 != self.applied.load(Ordering::Acquire)
    }

    /// The host's groups now, as a session's deferred tools.
    pub(crate) fn groups(&self) -> Vec<Group> {
        let (number, groups) = self.host.groups();
        self.applied.store(number, Ordering::Release);
        groups
            .into_iter()
            .filter(|group| !group.name.trim().is_empty() && !group.tools.is_empty())
            .map(|group| {
                let environment = group
                    .environment
                    .as_deref()
                    .map(str::trim)
                    .filter(|s| !s.is_empty())
                    .map(str::to_string);
                let tools = group
                    .tools
                    .iter()
                    .map(|tool| {
                        Arc::new(MeshTool {
                            spec: ToolSpec { name: tool.name.clone(), description: tool.description.clone(), parameters: tool.parameters.clone() },
                            writes: tool.writes && !self.routine_run,
                            host: self.host.clone(),
                        }) as Arc<dyn Tool>
                    })
                    .collect();
                let name = if group.name == GROUP {
                    Cow::Borrowed(GROUP)
                } else {
                    Cow::Owned(group.name.clone())
                };
                Group { name, summary: group.summary.clone(), environment, guidelines: group.guidelines.clone(), tools }
            })
            .collect()
    }
}

/// One of the host's tools. One that writes is a change the approval policy asks about, in the
/// host's words; one that only reads runs in every mode.
struct MeshTool {
    spec: ToolSpec,
    writes: bool,
    host: Arc<dyn MeshHost>,
}

impl MeshTool {
    fn validate_args(&self, args: &Value) -> Result<(), ToolError> {
        let Some(obj) = args.as_object() else {
            return Err(ToolError::InvalidArgs(format!("'{}' expects a JSON object of arguments", self.spec.name)));
        };
        let mut problems = Vec::new();
        if let Some(required) = self.spec.parameters.get("required").and_then(Value::as_array) {
            let missing: Vec<&str> = required
                .iter()
                .filter_map(Value::as_str)
                .filter(|k| !obj.get(*k).is_some_and(|v| !v.is_null()))
                .collect();
            if !missing.is_empty() {
                problems.push(format!("missing required [{}]", missing.join(", ")));
            }
        }
        if self.spec.parameters.get("additionalProperties") == Some(&Value::Bool(false))
            && let Some(props) = self.spec.parameters.get("properties").and_then(Value::as_object)
        {
            let unknown: Vec<&str> = obj.keys().map(String::as_str).filter(|k| !props.contains_key(*k)).collect();
            if !unknown.is_empty() {
                problems.push(format!("unknown [{}]", unknown.join(", ")));
            }
        }
        if problems.is_empty() {
            return Ok(());
        }
        let allowed: Vec<&str> = self
            .spec
            .parameters
            .get("properties")
            .and_then(Value::as_object)
            .map(|p| p.keys().map(String::as_str).collect())
            .unwrap_or_default();
        Err(ToolError::InvalidArgs(format!(
            "for '{}': {} (allowed parameters: [{}])",
            self.spec.name,
            problems.join("; "),
            allowed.join(", ")
        )))
    }
}

#[async_trait]
impl Tool for MeshTool {
    fn spec(&self) -> &ToolSpec {
        &self.spec
    }

    fn kind(&self) -> ToolKind {
        if self.writes { ToolKind::Mutating } else { ToolKind::ReadOnly }
    }

    async fn check(&self, args: &Value, _ctx: &ToolCtx) -> Result<(), ToolError> {
        self.validate_args(args)
    }

    async fn approval_words(&self, args: &Value) -> Option<ApprovalWords> {
        self.validate_args(args).ok()?;
        let described = self.host.describe(&self.spec.name, args).await.ok()?;
        // A rule without words would never match.
        Some(ApprovalWords { summary: described.summary, rule: described.rule.filter(|rule| !rule.is_empty()) })
    }

    async fn execute(&self, args: Value, ctx: ToolCtx) -> Result<ToolOutput, ToolError> {
        self.validate_args(&args)?;
        let result = self.host.call(&ctx.call_id, &self.spec.name, args).await.map_err(ToolError::Failed)?;
        let output = if result.is_error { ToolOutput::error(result.output) } else { ToolOutput::text(result.output) };
        Ok(match result.details {
            Some(details) => output.with_details(details),
            None => output,
        })
    }
}
