//! The `mesh` group in a bot's own conversation (crate::mesh): a host outside the kernel gives the
//! group's words and runs its tools, the approval policy asks about its writes in the host's
//! words, and the host's news wakes the conversation. Scripted model, a host of the test's own,
//! real JSONL session log.

use async_trait::async_trait;
use her_core::BotIdentity;
use her_core::Config;
use her_core::HerHome;
use her_core::JsonlStore;
use her_core::Kernel;
use her_core::KernelDeps;
use her_core::SessionRef;
use her_core::StartOptions;
use her_core::mesh::MeshHost;
use her_core::store::EntryKind;
use her_core::store::SessionStore;
use her_llm::Catalog;
use her_llm::Context;
use her_llm::Message;
use her_llm::ModelRegistry;
use her_llm::RegistryOptions;
use her_llm::ThinkingLevel;
use her_llm::UserContent;
use her_llm::api::scripted::Script;
use her_llm::api::scripted::ScriptedApi;
use her_protocol::AgentRef;
use her_protocol::ApprovalDecision;
use her_protocol::Event;
use her_protocol::EventMsg;
use her_protocol::MailKind;
use her_protocol::Op;
use her_protocol::PermissionMode;
use her_protocol::TaskTrigger;
use her_protocol::api::MeshCallResult;
use her_protocol::api::MeshDescribeResult;
use her_protocol::api::MeshHostGroup;
use her_protocol::api::MeshHostParams;
use her_protocol::api::MeshTool;
use her_tools::BashTool;
use her_tools::LocalEnvironment;
use her_tools::builtin_registry;
use parking_lot::Mutex;
use serde_json::Value;
use serde_json::json;
use std::path::Path;
use std::sync::Arc;
use std::time::Duration;
use std::time::Instant;
use tempfile::TempDir;

const SUMMARY: &str = "Work in the user's other workshops: hand over anything that is built there";
const GUIDELINE: &str = "A workshop works on alone: never wait for it.";

/// A host with three tools: `look` reads, `start` writes, and `broken` reads and fails. It says
/// what a `start` would do and gives its workshop as the rule; for the workshop `nowhere` it has
/// no answer.
#[derive(Default)]
struct Host {
    groups: Mutex<(u64, Vec<Arc<MeshHostGroup>>)>,
    described: Mutex<Vec<(String, Value)>>,
    called: Mutex<Vec<(String, String, Value)>>,
    /// The host left after the turn's request went out.
    gone: Mutex<bool>,
}

impl Host {
    fn offer(&self, group: Option<MeshHostParams>) {
        let groups = group
            .into_iter()
            .filter(|g| !g.tools.is_empty())
            .map(|g| {
                Arc::new(MeshHostGroup {
                    name: her_core::mesh::GROUP.into(),
                    summary: g.summary,
                    environment: g.environment,
                    guidelines: g.guidelines,
                    tools: g.tools,
                    scopes: Vec::new(),
                })
            })
            .collect();
        self.offer_groups(groups);
    }

    fn offer_groups(&self, groups: Vec<Arc<MeshHostGroup>>) {
        let mut current = self.groups.lock();
        *current = (current.0 + 1, groups);
    }
}

fn group() -> MeshHostParams {
    let tool = |name: &str, description: &str, writes| MeshTool {
        name: name.into(),
        description: description.into(),
        parameters: json!({"type": "object", "properties": {"workshop": {"type": "string"}}}),
        writes,
    };
    MeshHostParams {
        summary: SUMMARY.into(),
        environment: None,
        guidelines: vec![GUIDELINE.into()],
        tools: vec![tool("look", "See what a workshop holds.", false), tool("start", "Start work in a workshop.", true), tool("broken", "Never works.", false)],
        ..Default::default()
    }
}

#[async_trait]
impl MeshHost for Host {
    fn groups(&self) -> (u64, Vec<Arc<MeshHostGroup>>) {
        self.groups.lock().clone()
    }

    async fn describe(&self, name: &str, arguments: &Value) -> Result<MeshDescribeResult, String> {
        self.described.lock().push((name.to_string(), arguments.clone()));
        let workshop = arguments["workshop"].as_str().unwrap_or_default();
        if workshop == "nowhere" {
            return Err("The mesh host did not answer within 15 seconds.".into());
        }
        Ok(MeshDescribeResult { summary: format!("Start work in {workshop}"), rule: Some(vec!["mesh".into(), workshop.into()]) })
    }

    async fn call(&self, call_id: &str, name: &str, arguments: Value) -> Result<MeshCallResult, String> {
        if *self.gone.lock() {
            return Err("The mesh host is not connected, so these tools cannot run now.".into());
        }
        self.called.lock().push((call_id.to_string(), name.to_string(), arguments));
        Ok(match name {
            "broken" => MeshCallResult { output: "it broke".into(), is_error: true, details: None },
            // What the apps read beside the text.
            _ => MeshCallResult { output: format!("{name} done"), is_error: false, details: Some(json!({ "tool": name })) },
        })
    }
}

struct Harness {
    kernel: Kernel,
    api: Arc<ScriptedApi>,
    host: Arc<Host>,
    home: HerHome,
    _dir: TempDir,
}

fn deps(api: &Arc<ScriptedApi>, work: &Path, home: &HerHome, host: &Arc<Host>) -> KernelDeps {
    let mut registry = ModelRegistry::new(Catalog::default(), RegistryOptions::default());
    registry.register_api(api.clone());
    registry.insert_provider(ScriptedApi::provider());
    KernelDeps {
        llm: Arc::new(registry),
        tools: Arc::new(builtin_registry(BashTool::default())),
        env: Arc::new(LocalEnvironment::new(work.to_path_buf())),
        store: Arc::new(JsonlStore::new(home.sessions_dir())),
        hooks: vec![],
        mcp_servers: Vec::new(),
        browser_pool: None,
        docs: None,
        decks: None,
        words: None,
        routines: None,
        connectors: None,
        mesh: Some(host.clone()),
    }
}

/// Her's conversation with the host's group, when `offered`.
async fn her(mode: PermissionMode, offered: bool) -> Harness {
    let dir = tempfile::tempdir().unwrap();
    let home = HerHome::new(dunce::canonicalize(dir.path()).unwrap().join("home"));
    home.ensure().unwrap();
    let folder = home.bot_files_dir("b1");
    std::fs::create_dir_all(&folder).unwrap();
    let folder = dunce::canonicalize(folder).unwrap();
    let api = ScriptedApi::new();
    let host = Arc::new(Host::default());
    if offered {
        host.offer(Some(group()));
    }
    let options = StartOptions {
        model: "test/scripted".into(),
        thinking: ThinkingLevel::Off,
        permission_mode: mode,
        cwd: folder.clone(),
        home: home.clone(),
        config: Arc::new(Config::default()),
        project_root: None,
        trusted: false,
        interactive_approvals: true,
        bot: Some(BotIdentity { id: "b1".into(), name: "Her".into(), place: None }),
    };
    let kernel = Kernel::start(options, deps(&api, &folder, &home, &host)).await.unwrap();
    Harness { kernel, api, host, home, _dir: dir }
}

fn text_of(message: &Message) -> String {
    match message {
        Message::User(user) => user.text_content(),
        Message::ToolResult(result) => result.text_content(),
        _ => String::new(),
    }
}

fn send_last(id: &str, text: &str) -> Script {
    Script::tool_call(id, "send_to_user", json!({ "text": text, "end_turn": true }))
}

fn call(id: &str, name: &str, arguments: Value) -> Script {
    Script::tool_call(id, "call_tool", json!({ "name": name, "arguments": arguments }))
}

fn prompt(text: &str) -> Vec<UserContent> {
    vec![UserContent::Text { text: text.into() }]
}

/// Collects events until `stop` matches (inclusive). Fails after 10 seconds.
async fn until(kernel: &mut Kernel, stop: impl Fn(&EventMsg) -> bool) -> Vec<Event> {
    let mut events = Vec::new();
    let deadline = Instant::now() + Duration::from_secs(10);
    loop {
        let remaining = deadline.saturating_duration_since(Instant::now());
        let event = tokio::time::timeout(remaining, kernel.next_event()).await.expect("timed out waiting for an event").expect("session closed");
        let done = stop(&event.msg);
        events.push(event);
        if done {
            return events;
        }
    }
}

fn ended(msg: &EventMsg) -> bool {
    matches!(msg, EventMsg::TaskCompleted { .. } | EventMsg::TaskFailed { .. } | EventMsg::TaskInterrupted { .. })
}

/// The result of the call `id` among `events`: its text, and whether it failed.
fn result_of(events: &[Event], id: &str) -> (String, bool) {
    events
        .iter()
        .find_map(|e| match &e.msg {
            EventMsg::ToolCompleted { call_id, result } if call_id == id => Some((result.text_content(), result.is_error)),
            _ => None,
        })
        .unwrap_or_else(|| panic!("no result of {id}"))
}

/// The details of the call `id`'s result among `events`.
fn details_of(events: &[Event], id: &str) -> Option<Value> {
    events.iter().find_map(|e| match &e.msg {
        EventMsg::ToolCompleted { call_id, result } if call_id == id => Some(result.details.as_ref().map(|d| serde_json::from_str(d.as_str()).unwrap())),
        _ => None,
    })?
}

/// The catalog's line for the group in a request's system prompt.
fn in_catalog(request: &Context) -> bool {
    request.system.contains(&format!("- mesh: {SUMMARY}"))
}

/// Whether any of the host's tools is directly in the model's tool list.
fn has_resident_tools(request: &Context) -> bool {
    ["look", "start", "broken"]
        .iter()
        .any(|name| request.tools.iter().any(|spec| spec.name == *name))
}

/// The model of the catalog test: the main conversation starts an agent when asked to, and ends
/// each turn with a message; the agent reports.
fn spawning(ctx: &Context) -> Option<Script> {
    let texts: Vec<String> = ctx.messages.iter().map(text_of).collect();
    if texts.first().is_some_and(|task| task.contains("Find it.")) {
        return Some(Script::text("Found: 42."));
    }
    if matches!(ctx.messages.last()?, Message::ToolResult(_)) {
        return Some(Script::text("Waiting for its report."));
    }
    // The owner's words, before the reminder that follows them.
    if texts.iter().rev().find(|text| !text.starts_with("<reminder>"))? == "spawn" {
        return Some(Script::tool_call("c1", "send_to_user", json!({ "text": "On it." })).then_tool_call("c2", "spawn_agent", json!({ "description": "look it up", "task": "Find it." })));
    }
    Some(send_last("c9", "ok"))
}

#[tokio::test]
async fn the_group_is_in_her_catalog_only_while_a_host_offers_tools() {
    let mut h = her(PermissionMode::BypassPermissions, false).await;
    h.api.respond_with(spawning);
    h.kernel.run(prompt("hello")).await.unwrap();
    let req0 = &h.api.requests()[0];
    assert!(!has_resident_tools(req0) && !in_catalog(req0), "no host yet");
    assert!(req0.system.contains("<deferred_tools>"), "the catalog is there: {}", req0.system);

    // The host comes: the running conversation has the group in `<deferred_tools>` (not in the
    // model's tool list); sub-agents get none.
    h.host.offer(Some(group()));
    h.kernel.run(prompt("spawn")).await.unwrap();
    // The agent's report reaches her in that task or wakes her for another.
    until(&mut h.kernel, |m| matches!(m, EventMsg::Idle)).await;
    let requests = h.api.requests();
    let (agents, own): (Vec<&Context>, Vec<&Context>) = requests[1..].iter().partition(|r| r.messages.first().is_some_and(|m| text_of(m).contains("Find it.")));
    assert!(!own.is_empty());
    for req in &own {
        assert!(in_catalog(req), "her own requests have mesh in <deferred_tools>: {}", req.system);
        assert!(!has_resident_tools(req), "mesh tools stay out of the direct tool list");
    }
    let listed = h.kernel.tools();
    for name in ["look", "start", "broken"] {
        let matches: Vec<_> = listed.iter().filter(|t| t.name == name).collect();
        assert_eq!(matches.len(), 1, "tool {name} listed once: {matches:?}");
        assert_eq!((matches[0].group.as_str(), matches[0].loaded, matches[0].available), ("mesh", false, true));
    }
    assert!(!agents.is_empty());
    for req in &agents {
        assert!(!has_resident_tools(req));
        assert!(!req.system.contains("- mesh") && !req.system.contains("group=\"mesh\""), "a sub-agent must not get mesh prompt sections: {}", req.system);
    }

    // Its summary changes: the catalog's line follows.
    let mut other = group();
    other.summary = "Other words".into();
    h.host.offer(Some(other));
    h.kernel.run(prompt("hello")).await.unwrap();
    let updated = h.api.requests().pop().unwrap();
    assert!(updated.system.contains("- mesh: Other words"), "{}", updated.system);
    assert!(!has_resident_tools(&updated));

    // The host leaves: the group goes.
    h.host.offer(None);
    h.kernel.run(prompt("hello")).await.unwrap();
    let gone = h.api.requests().pop().unwrap();
    assert!(!has_resident_tools(&gone));
    assert!(!gone.system.contains("group=\"mesh\"") && !gone.system.contains("- mesh"));
    assert!(h.kernel.tools().iter().all(|t| t.group != "mesh"));
}

#[tokio::test]
async fn tool_search_gives_the_hosts_words_and_call_tool_runs_its_tools() {
    let mut h = her(PermissionMode::Manual, true).await;
    assert!(h.kernel.tools().iter().any(|t| t.name == "look" && t.group == "mesh" && !t.loaded));

    for script in [
        Script::tool_call("c1", "tool_search", json!({ "server": "mesh" })),
        call("c2", "look", json!({ "workshop": "shed" })),
        call("c3", "broken", json!({})),
        // Called by its own name, as a model may once it has the definition.
        Script::tool_call("c4", "look", json!({ "workshop": "attic" })),
        send_last("c5", "done"),
    ] {
        h.api.push(script);
    }
    let result = h.kernel.run(prompt("look around")).await.unwrap();
    let (found, failed) = result_of(&result.events, "c1");
    assert!(!failed);
    assert!(found.starts_with(&format!("Group mesh: {SUMMARY}.\n  {GUIDELINE}\n- look: See what a workshop holds.\n")), "{found}");
    // Key order follows serde_json's features, which the whole workspace's build can change.
    assert!(found.contains(&group().tools[0].parameters.to_string()), "{found}");
    assert!(found.contains("- start: Start work in a workshop.") && found.contains("- broken: Never works."), "{found}");
    assert_eq!(result_of(&result.events, "c2"), ("look done".to_string(), false));
    assert_eq!(result_of(&result.events, "c3"), ("it broke".to_string(), true));
    assert_eq!(result_of(&result.events, "c4"), ("look done".to_string(), false));
    // The host's details are the result's, through call_tool or not; a call without them has none.
    assert_eq!((details_of(&result.events, "c2"), details_of(&result.events, "c4")), (Some(json!({ "tool": "look" })), Some(json!({ "tool": "look" }))));
    assert_eq!(details_of(&result.events, "c3"), None);
    assert_eq!(
        *h.host.called.lock(),
        [
            ("c2".to_string(), "look".to_string(), json!({ "workshop": "shed" })),
            ("c3".to_string(), "broken".to_string(), json!({})),
            ("c4".to_string(), "look".to_string(), json!({ "workshop": "attic" })),
        ]
    );
    // A tool that only reads is never asked about, nor described.
    assert!(!result.events.iter().any(|e| matches!(e.msg, EventMsg::ApprovalRequested { .. })));
    assert!(h.host.described.lock().is_empty());

    // The host leaves in the middle of a turn: the call says so, in the host's sentence.
    *h.host.gone.lock() = true;
    h.api.push(call("c6", "look", json!({})));
    h.api.push(send_last("c7", "done"));
    let result = h.kernel.run(prompt("again")).await.unwrap();
    assert_eq!(result_of(&result.events, "c6"), ("The mesh host is not connected, so these tools cannot run now.".to_string(), true));

    // Gone before the turn: both direct call and call_tool report unknown tool.
    h.host.offer(None);
    h.api.push(Script::tool_call("c8", "look", json!({})));
    h.api.push(call("c9", "look", json!({})));
    h.api.push(send_last("c10", "done"));
    let result = h.kernel.run(prompt("again")).await.unwrap();
    assert!(result_of(&result.events, "c8").0.starts_with("Unknown tool 'look'.") && result_of(&result.events, "c8").1);
    assert_eq!(result_of(&result.events, "c9"), ("Unknown tool 'look'. Use tool_search to find tools.".to_string(), true));
}

/// Runs one `start` in `workshop` via `call_tool`: what the approval asked, if it asked (answered
/// with `decision`), and the call's result.
async fn start(h: &mut Harness, id: &str, workshop: &str, decision: ApprovalDecision) -> (Option<(String, Option<Vec<String>>)>, (String, bool)) {
    start_with(h, id, call(id, "start", json!({ "workshop": workshop })), decision).await
}

async fn start_with(h: &mut Harness, id: &str, script: Script, decision: ApprovalDecision) -> (Option<(String, Option<Vec<String>>)>, (String, bool)) {
    h.api.push(script);
    h.api.push(send_last(&format!("{id}-said"), "done"));
    h.kernel.submit(Op::prompt("start")).await.unwrap();
    let mut events = until(&mut h.kernel, |m| ended(m) || matches!(m, EventMsg::ApprovalRequested { .. })).await;
    let asked = match &events.last().unwrap().msg {
        EventMsg::ApprovalRequested { call_id, summary, proposed_rule, .. } => {
            assert_eq!(call_id, id);
            Some((summary.clone(), proposed_rule.as_ref().map(|rule| rule.prefix.clone())))
        }
        _ => None,
    };
    if asked.is_some() {
        h.kernel.submit(Op::Approval { call_id: id.to_string(), decision }).await.unwrap();
        events.extend(until(&mut h.kernel, ended).await);
    }
    (asked, result_of(&events, id))
}

#[tokio::test]
async fn a_write_asks_in_the_hosts_words_and_its_rule_is_kept_for_the_session() {
    let mut h = her(PermissionMode::Manual, true).await;
    let ran = ("start done".to_string(), false);
    let rule = |workshop: &str| Some(vec!["mesh".to_string(), workshop.to_string()]);
    let for_session = ApprovalDecision::ApproveForSession { grant: None, persist: false };

    let (asked, result) = start(&mut h, "c1", "shed", for_session.clone()).await;
    assert_eq!(asked, Some(("Start work in shed".to_string(), rule("shed"))));
    assert_eq!(result, ran);
    // The rule is kept: the same workshop runs unasked (both directly and via call_tool), another one asks.
    let (asked, result) = start(&mut h, "c2", "shed", ApprovalDecision::Approve).await;
    assert_eq!((asked, result), (None, ran.clone()));
    let (asked, result) = start_with(&mut h, "c2b", call("c2b", "start", json!({ "workshop": "shed" })), ApprovalDecision::Approve).await;
    assert_eq!((asked, result), (None, ran.clone()));
    let (asked, result) = start(&mut h, "c3", "attic", ApprovalDecision::Deny { feedback: None }).await;
    assert_eq!(asked, Some(("Start work in attic".to_string(), rule("attic"))));
    assert_eq!(result, ("The user denied this tool call.".to_string(), true));
    // A host that does not say: the call and its arguments, and nothing to keep.
    let (asked, result) = start(&mut h, "c4", "nowhere", for_session).await;
    assert_eq!(asked, Some((r#"start {"workshop":"nowhere"}"#.to_string(), None)));
    assert_eq!(result, ran);
    let (asked, _) = start(&mut h, "c5", "nowhere", ApprovalDecision::Approve).await;
    assert!(asked.is_some(), "approving it for the session kept nothing");
    assert_eq!(h.host.described.lock().len(), 6);
    assert_eq!(h.host.called.lock().len(), 5, "the denied call never reached the host");

    // With every action allowed the host is not asked what a call would do.
    h.kernel.submit(Op::SetPermissionMode { mode: PermissionMode::BypassPermissions }).await.unwrap();
    let (asked, result) = start(&mut h, "c6", "attic", ApprovalDecision::Approve).await;
    assert_eq!((asked, result), (None, ran));
    assert_eq!(h.host.described.lock().len(), 6);
}

#[tokio::test]
async fn compaction_resets_shown_mesh_definitions_while_keeping_catalog_entry() {
    let mut h = her(PermissionMode::BypassPermissions, true).await;
    h.api.push(Script::tool_call("c1", "tool_search", json!({ "server": "mesh" })));
    h.api.push(call("c2", "look", json!({ "workshop": "shed" })));
    h.api.push(send_last("c3", "before compact"));
    let first = h.kernel.run(prompt("check shed")).await.unwrap();
    assert!(result_of(&first.events, "c1").0.contains(&GUIDELINE.to_string()));
    assert_eq!(result_of(&first.events, "c2"), ("look done".to_string(), false));

    // Compact the conversation: `shown` resets so a post-compaction `tool_search` re-emits full guidelines & schemas.
    h.api.push(Script::text("Summary: checked shed earlier."));
    h.kernel.submit(Op::Compact).await.unwrap();
    let compact_events = until(&mut h.kernel, ended).await;
    assert!(compact_events.iter().any(|e| matches!(e.msg, EventMsg::CompactionCompleted { .. })), "{compact_events:#?}");

    h.api.push(Script::tool_call("c4", "tool_search", json!({ "server": "mesh" })));
    h.api.push(call("c5", "look", json!({ "workshop": "attic" })));
    h.api.push(send_last("c6", "after compact"));
    let after = h.kernel.run(prompt("check attic")).await.unwrap();
    let (reloaded, failed) = result_of(&after.events, "c4");
    assert!(!failed && reloaded.contains(&GUIDELINE.to_string()) && reloaded.contains(&group().tools[0].parameters.to_string()), "{reloaded}");
    assert_eq!(result_of(&after.events, "c5"), ("look done".to_string(), false));

    let req = h.api.requests().pop().unwrap();
    assert!(in_catalog(&req));
    assert!(!has_resident_tools(&req));
}

fn from() -> AgentRef {
    AgentRef { id: "shed".into(), name: "Shed".into() }
}

const NEWS: &str = "<news id=\"n1\">The shelf is built.</news>\nNews of work you started.";

/// How often the model read the news in its latest request.
fn read(h: &Harness) -> usize {
    h.api.requests().last().unwrap().messages.iter().filter(|m| text_of(m) == NEWS).count()
}

#[tokio::test]
async fn news_wakes_an_idle_conversation_and_is_recorded_as_mail() {
    let mut h = her(PermissionMode::Manual, true).await;
    h.api.push(send_last("c1", "The shelf is built."));
    let mut heard = h.kernel.news("n1".into(), from(), NEWS.into());
    let events = until(&mut h.kernel, ended).await;
    assert!(events.iter().any(|e| matches!(&e.msg, EventMsg::TaskStarted { trigger: TaskTrigger::Mail, .. })), "{events:#?}");
    let mail = events.iter().find_map(|e| match &e.msg {
        EventMsg::MessageCompleted { mail: Some(mail), .. } => Some(mail.clone()),
        _ => None,
    });
    let mail = mail.expect("the news as mail");
    assert_eq!((mail.id.as_str(), mail.kind, mail.from), ("n1", MailKind::News, from()));
    assert_eq!(read(&h), 1);
    assert!(heard.try_recv().is_ok(), "whoever brought it heard that it is in the history");

    let id = h.kernel.session_id().to_string();
    h.kernel.shutdown().await;
    let (_, entries) = JsonlStore::new(h.home.sessions_dir()).read(&SessionRef::Id(id)).unwrap();
    let kept: Vec<&str> = entries.iter().filter_map(|e| match &e.kind {
        EntryKind::Mail { mail, .. } => Some(mail.id.as_str()),
        _ => None,
    }).collect();
    assert_eq!(kept, ["n1"]);
}

#[tokio::test]
async fn news_waits_while_her_work_is_stopped_and_comes_once_with_the_next_message() {
    let mut h = her(PermissionMode::Manual, true).await;
    // The owner stops her in the middle of a reply.
    h.api.push(Script::default().then_sleep(Duration::from_secs(30)));
    h.kernel.submit(Op::prompt("work")).await.unwrap();
    until(&mut h.kernel, |m| matches!(m, EventMsg::TurnStarted { .. })).await;
    h.kernel.submit(Op::Interrupt).await.unwrap();
    until(&mut h.kernel, |m| matches!(m, EventMsg::TaskInterrupted { .. })).await;

    // News does not wake her now, and is not in the history yet; the same news again is not added.
    let mut heard = h.kernel.news("n1".into(), from(), NEWS.into());
    let mut again = h.kernel.news("n1".into(), from(), NEWS.into());
    let quiet = tokio::time::timeout(Duration::from_millis(300), until(&mut h.kernel, |m| matches!(m, EventMsg::TaskStarted { .. }))).await;
    assert!(quiet.is_err(), "nothing started");
    assert!(heard.try_recv().is_err() && again.try_recv().is_err());

    // The owner's next message brings it, once, and both hear.
    h.api.push(send_last("c1", "The shelf is built."));
    let result = h.kernel.run(prompt("go on")).await.unwrap();
    assert_eq!(read(&h), 1);
    let texts: Vec<String> = h.api.requests().last().unwrap().messages.iter().map(text_of).collect();
    assert!(texts.iter().position(|t| t == NEWS) < texts.iter().position(|t| t == "go on"), "the owner has the last word: {texts:?}");
    let mails = result.events.iter().filter(|e| matches!(&e.msg, EventMsg::MessageCompleted { mail: Some(_), .. })).count();
    assert_eq!(mails, 1);
    assert!(heard.try_recv().is_ok() && again.try_recv().is_ok());

    // In a turn, it joins at the next step.
    h.api.push(Script::tool_call("c2", "bash", json!({ "command": "sleep 1" })));
    h.api.push(send_last("c3", "Both done."));
    h.kernel.submit(Op::SetPermissionMode { mode: PermissionMode::BypassPermissions }).await.unwrap();
    h.kernel.submit(Op::prompt("more")).await.unwrap();
    until(&mut h.kernel, |m| matches!(m, EventMsg::ToolRunning { .. })).await;
    let later = "<news id=\"n2\">The door is hung.</news>";
    let mut heard = h.kernel.news("n2".into(), from(), later.into());
    let events = until(&mut h.kernel, ended).await;
    assert!(!events.iter().any(|e| matches!(e.msg, EventMsg::TaskStarted { .. })), "no task of its own");
    assert!(h.api.requests().last().unwrap().messages.iter().any(|m| text_of(m) == later));
    assert!(heard.try_recv().is_ok());
}

#[tokio::test]
async fn environment_lives_in_her_system_prompt_and_stays_out_of_sub_agents() {
    let mut h = her(PermissionMode::BypassPermissions, false).await;
    let mut g1 = group();
    g1.environment = Some("mesh:\n- studio (macos): agents [codex]; projects [studio/pay (worktree)]".into());
    h.host.offer(Some(g1.clone()));

    // Turn 1: environment is in Her's system prompt, prompt_date still reads the base `<environment>`,
    // and sub-agents do not inherit Her's mesh environment.
    h.api.respond_with(spawning);
    h.kernel.run(prompt("spawn")).await.unwrap();
    until(&mut h.kernel, |m| matches!(m, EventMsg::Idle)).await;
    let requests = h.api.requests();
    let (agents, own): (Vec<&Context>, Vec<&Context>) =
        requests.iter().partition(|r| r.messages.first().is_some_and(|m| text_of(m).contains("Find it.")));
    assert!(!own.is_empty() && own.iter().all(|r| r.system.contains("<environment group=\"mesh\">\nmesh:\n- studio")));
    assert!(own.iter().all(|r| her_core::prompt::prompt_date(&r.system).is_some()));
    assert!(!agents.is_empty() && agents.iter().all(|r| !r.system.contains("group=\"mesh\"")));

    // Turn 2: tool_search loads `mesh`, then an environment-only update updates the system prompt
    // without forgetting already-discovered mesh tools (`shown` keeps them folded on a second search).
    h.api.push(Script::tool_call("c1", "tool_search", json!({ "server": "mesh" })));
    h.api.push(send_last("c2", "searched"));
    h.kernel.run(prompt("search")).await.unwrap();

    let mut g2 = g1;
    g2.environment = Some("mesh:\n- studio (macos): agents [codex]; projects [studio/pay (worktree)]\n- gpu-box (linux): agents [codex]; projects [gpu-box/train (worktree)]".into());
    h.host.offer(Some(g2));
    h.api.push(Script::tool_call("c2b", "tool_search", json!({ "server": "mesh" })));
    h.api.push(call("c3", "look", json!({ "workshop": "gpu-box" })));
    h.api.push(send_last("c4", "done"));
    let res = h.kernel.run(prompt("check gpu-box")).await.unwrap();
    assert!(result_of(&res.events, "c2b").0.contains("(definition shown earlier)"));
    assert_eq!(result_of(&res.events, "c3"), ("look done".to_string(), false));
    let req = h.api.requests().pop().unwrap();
    assert!(req.system.contains("gpu-box/train (worktree)"));
    assert!(!has_resident_tools(&req));

    // Turn 3: host leaves -> `<environment group="mesh">` disappears cleanly from the system prompt.
    h.host.offer(None);
    h.api.push(send_last("c5", "gone"));
    h.kernel.run(prompt("status")).await.unwrap();
    let req_gone = h.api.requests().pop().unwrap();
    assert!(!req_gone.system.contains("group=\"mesh\""));
    assert!(!has_resident_tools(&req_gone));
}

#[tokio::test]
async fn routine_runs_have_mesh_and_start_unattended_while_sub_agents_do_not() {
    use her_core::routine::RoutineRun;
    use her_protocol::bot::RoutineOutcome;

    let mut h = her(PermissionMode::Manual, false).await;
    let mut g = group();
    g.environment = Some("mesh:\n- studio (macos): agents [codex]; projects [studio/pay (worktree)]".into());
    h.host.offer(Some(g));

    // 1. In Manual mode, Her's interactive conversation STILL prompts for approval on mutating `start`.
    let (asked, res) = start(&mut h, "c_main", "attic", ApprovalDecision::Approve).await;
    assert_eq!(asked, Some(("Start work in attic".to_string(), Some(vec!["mesh".into(), "attic".into()]))));
    assert_eq!(res, ("start done".to_string(), false));

    // 2. A routine run (unattended, even in Manual mode!) sees `<environment group="mesh">` and `- mesh:`
    //    in its system prompt, runs mutating `start` WITHOUT interactive approval refusal or describe
    //    round-trips, and finishes Quiet (`NOTHING_TO_REPORT`).
    h.host.described.lock().clear();
    h.host.called.lock().clear();
    h.api.push(Script::tool_call("r1", "tool_search", json!({ "server": "mesh" })));
    h.api.push(call("r2", "start", json!({ "workshop": "studio/pay" })));
    h.api.push(Script::text("NOTHING_TO_REPORT: started session in studio/pay; <session_news> will report."));

    let rx = h
        .kernel
        .start_run(RoutineRun {
            id: "run_1".into(),
            routine_id: "rt_1".into(),
            name: "Daily regression".into(),
            prompt: "Run daily regression in studio/pay via mesh.".into(),
            scheduled: "Sun 2026-11-29 09:00".into(),
            now: "Sun 2026-11-29 09:00".into(),
            late: false,
            report_failure: true,
        })
        .unwrap();
    let out = tokio::time::timeout(Duration::from_secs(10), rx).await.unwrap().unwrap();
    assert_eq!(out.outcome, RoutineOutcome::Quiet, "routine run outcome: {out:?}");
    assert_eq!(
        *h.host.called.lock(),
        [("r2".to_string(), "start".to_string(), json!({ "workshop": "studio/pay" }))]
    );
    assert!(h.host.described.lock().is_empty(), "unattended routine run bypasses interactive describe");

    let run_reqs: Vec<Context> = h
        .api
        .requests()
        .into_iter()
        .filter(|r| r.messages.first().is_some_and(|m| text_of(m).contains("Routine: \"Daily regression\"")))
        .collect();
    assert!(!run_reqs.is_empty());
    assert!(run_reqs.iter().all(|r| r.system.contains("<environment group=\"mesh\">\nmesh:\n- studio")));
    assert!(run_reqs.iter().all(in_catalog));
    assert!(run_reqs.iter().all(|r| !has_resident_tools(r)), "routine runs keep mesh deferred");

    // 3. Ordinary `spawn_agent` sub-agents STILL do NOT get `mesh`.
    h.api.respond_with(spawning);
    h.kernel.run(prompt("spawn")).await.unwrap();
    until(&mut h.kernel, |m| matches!(m, EventMsg::Idle)).await;
    let sub_reqs: Vec<Context> = h
        .api
        .requests()
        .into_iter()
        .filter(|r| r.messages.first().is_some_and(|m| text_of(m).contains("Find it.")))
        .collect();
    assert!(!sub_reqs.is_empty());
    assert!(sub_reqs.iter().all(|r| !has_resident_tools(r) && !r.system.contains("- mesh") && !r.system.contains("group=\"mesh\"")));
}

#[tokio::test]
async fn strict_schema_rejects_missing_or_unknown_fields_before_reaching_host() {
    let mut h = her(PermissionMode::Manual, false).await;
    h.host.offer(Some(MeshHostParams {
        summary: SUMMARY.into(),
        environment: None,
        guidelines: vec![],
        tools: vec![MeshTool {
            name: "session_send".into(),
            description: "Send a follow-up to an existing session.".into(),
            parameters: json!({
                "type": "object",
                "additionalProperties": false,
                "required": ["session_id", "message"],
                "properties": {
                    "session_id": {"type": "string"},
                    "message": {"type": "string"},
                }
            }),
            writes: true,
        }],
        ..Default::default()
    }));
    h.api.push(call("bad", "session_send", json!({"project": "studio/pay", "prompt": "add test"})));
    h.api.push(send_last("said", "done"));
    let res = h.kernel.run(prompt("follow up")).await.unwrap();
    let (err_text, is_err) = result_of(&res.events, "bad");
    assert!(is_err && err_text.contains("missing required [session_id, message]") && err_text.contains("unknown [project, prompt]"), "{err_text}");
    assert!(h.host.described.lock().is_empty() && h.host.called.lock().is_empty(), "malformed call must not hit host");
}

#[tokio::test]
async fn dynamic_scoped_channel_group_loads_via_tool_search_and_blocks_target_override_args() {
    let mut h = her(PermissionMode::Manual, false).await;
    h.host.offer_groups(vec![Arc::new(MeshHostGroup {
        name: "feishu".into(),
        summary: "Read earlier messages and list members of the current Feishu group chat".into(),
        environment: None,
        guidelines: vec!["Bound by the server to the current group chat.".into()],
        scopes: vec!["channel:feishu:group".into()],
        tools: vec![
            MeshTool {
                name: "channel_history".into(),
                description: "Read earlier messages from the current group chat.".into(),
                parameters: json!({
                    "type": "object",
                    "additionalProperties": false,
                    "properties": {
                        "limit": {"type": "integer"},
                        "page_token": {"type": "string"}
                    }
                }),
                writes: false,
            },
            MeshTool {
                name: "channel_members".into(),
                description: "List members of the current group chat.".into(),
                parameters: json!({
                    "type": "object",
                    "additionalProperties": false,
                    "properties": {
                        "query": {"type": "string"},
                        "limit": {"type": "integer"}
                    }
                }),
                writes: false,
            },
        ],
    })]);

    h.api.push(Script::tool_call("s1", "tool_search", json!({"server": "feishu"})));
    // Attempting to inject chat_id must fail kernel schema validation before reaching host.
    h.api.push(call("bad_idor", "channel_history", json!({"chat_id": "oc_other", "limit": 5})));
    // Valid read-only call runs without approval and reaches host.
    h.api.push(call("ok_hist", "channel_history", json!({"limit": 10})));
    h.api.push(send_last("done", "checked history"));

    let res = h.kernel.run(prompt("earlier messages?")).await.unwrap();
    let reqs = h.api.requests();
    assert!(reqs[0].system.contains("- feishu: Read earlier messages"), "{}", reqs[0].system);
    assert!(!reqs[0].system.contains("- mesh:"), "mesh group should not appear when not offered");

    let (search_text, search_err) = result_of(&res.events, "s1");
    assert!(!search_err && search_text.contains("Group feishu:") && search_text.contains("channel_history") && search_text.contains("channel_members"), "{search_text}");

    let (idor_text, idor_err) = result_of(&res.events, "bad_idor");
    assert!(idor_err && idor_text.contains("unknown [chat_id]"), "{idor_text}");

    let (ok_text, ok_err) = result_of(&res.events, "ok_hist");
    assert!(!ok_err && ok_text == "channel_history done", "{ok_text}");

    let called = h.host.called.lock().clone();
    assert_eq!(called.len(), 1, "only valid call should reach host: {called:?}");
    assert_eq!(called[0].1, "channel_history");
    assert_eq!(called[0].2, json!({"limit": 10}));

    // Unscoped session (no groups offered) sees no feishu group and cannot call channel_history.
    let mut clean = her(PermissionMode::Manual, false).await;
    clean.api.push(call("blocked", "channel_history", json!({"limit": 5})));
    clean.api.push(send_last("done2", "none"));
    let res2 = clean.kernel.run(prompt("check")).await.unwrap();
    assert!(!clean.api.requests()[0].system.contains("- feishu"));
    let (_, blocked_err) = result_of(&res2.events, "blocked");
    assert!(blocked_err);
    assert!(clean.host.called.lock().is_empty());
}
