//! The built-in permission policy (registered as the last `before_tool` hook).
//!
//! In every mode deny rules deny, while deleting a critical path, scripts nested too deeply
//! to check, and ask rules ask. Rules see every command a line may run (see
//! [`rules::analyze`]). Then:
//! - manual: read-only commands and commands matching an allow rule run; the rest asks.
//! - accept-edits: file changes and `mkdir`/`touch`/`cp`/`mv` inside the workspace run too,
//!   unless they touch a protected path.
//! - auto: commands run inside the OS workspace sandbox without asking (with safe local git
//!   commits and narrow allow rules exempted), while protected paths, outside-workspace writes,
//!   privilege escalation and `escalate: true` ask the person.
//! - bypass-permissions: everything else runs, protected paths and paths outside the
//!   workspace included.

use async_trait::async_trait;
use her_llm::ToolCall;
use her_protocol::CommandRule;
use her_protocol::PermissionMode;
use her_protocol::RuleDecision;
use her_tools::ApprovalWords;
use her_tools::Authority;
use her_tools::Tool;
use her_tools::ToolKind;
use her_tools::ToolOrigin;
use std::path::Component;
use std::path::Path;
use std::path::PathBuf;

use crate::hooks::Gate;
use crate::hooks::Hooks;
use crate::hooks::SessionView;
use crate::protected;
use crate::protected::canonical_lossy;
use crate::rules;
use crate::rules::Analysis;
use crate::rules::Cwds;
use crate::rules::FileCommand;
use crate::rules::Found;
use crate::rules::ShellContext;
use crate::rules::Target;

const OUTSIDE_WORKSPACE: &str = "The path is outside the workspace.";
const OTHERS_MEMORY: &str = "This is a bot's memory, and only the bot itself writes it. Say in your reply what it should know.";
const TOO_DEEP: &str = "The command nests scripts too deeply to check.";
const HARD_LINK: &str = "The copy would write into a file that has other hard links, which may be outside the workspace.";

pub struct ApprovalPolicy;

#[async_trait]
impl Hooks for ApprovalPolicy {
    async fn before_tool(&self, call: &ToolCall, tool: &dyn Tool, authorities: &[Authority], view: &SessionView) -> Gate {
        // A built-in tool run through call_tool is judged as itself.
        if tool.origin_for(&call.arguments.to_value()) == ToolOrigin::Mcp {
            return evaluate_mcp(call, tool, view);
        }
        // Tools that say what they do on which site are judged by that (browser-design §7.1).
        if !authorities.is_empty() {
            return crate::site_policy::evaluate(authorities, view).await;
        }
        let kind = tool.kind_for(&call.arguments.to_value());
        // A change by a tool whose host says what the call would do (the `mesh` group): judged by
        // the host's words. Without them it asks as any other change does.
        if kind == ToolKind::Mutating
            && view.permission_mode != PermissionMode::BypassPermissions
            && let Some(words) = tool.approval_words(&call.arguments.to_value()).await
        {
            return evaluate_described(words, view);
        }
        match through_call_tool(call) {
            Some(inner) => evaluate(&inner, kind, view),
            None => evaluate(call, kind, view),
        }
    }
}

/// A call its host described: a deny rule with the host's rule words denies it and an allow rule
/// lets it run; otherwise the user is asked in the host's words, and approving for the session
/// keeps the rule.
fn evaluate_described(words: ApprovalWords, view: &SessionView) -> Gate {
    let rules: Vec<CommandRule> = view.config_rules.iter().chain(view.session_rules.iter()).cloned().collect();
    if let Some(prefix) = &words.rule {
        if let Some(rule) = rules::first_match(&rules, prefix, RuleDecision::Deny) {
            return Gate::Deny(format!(
                "The tool is blocked by the rule `{}`{}",
                rule.prefix.join(" "),
                rule.reason.as_deref().map(|r| format!(": {r}")).unwrap_or_default()
            ));
        }
        if let Some(rule) = rules::first_match(&rules, prefix, RuleDecision::Ask) {
            return ask(words.summary, Some(rule_reason(rule)));
        }
        if rules::first_match(&rules, prefix, RuleDecision::Allow).is_some() {
            return Gate::Allow;
        }
    }
    Gate::Ask {
        summary: words.summary,
        reason: None,
        proposed_rule: words.rule.map(|prefix| CommandRule { prefix, decision: RuleDecision::Allow, reason: None }),
        proposed_mode: None,
        proposed_grants: Vec::new(),
        own_browser: false,
    }
}

/// A built-in tool run through call_tool, as the call it stands for: judged by its own rule,
/// not as an unknown change (a deferred deck_edit is still a deck edit).
fn through_call_tool(call: &ToolCall) -> Option<ToolCall> {
    if call.name != crate::mcp::tools::CALL_TOOL {
        return None;
    }
    let args = call.arguments.to_value();
    let name = args.get("name")?.as_str()?.to_owned();
    let inner = args.get("arguments").cloned().unwrap_or(serde_json::Value::Object(Default::default()));
    Some(ToolCall { id: call.id.clone(), name, arguments: inner.into(), arguments_error: None, provider_data: None })
}

/// The kernel cannot tell what a tool from outside does (standalone-cli-design §8.5). So it asks,
/// unless the tool says it only reads and its server is the user's own, the user trusts the
/// server, or every action runs. Rules name such a tool by its full name, as a command's first
/// word; that is also how "don't ask again" is kept for the session.
fn evaluate_mcp(call: &ToolCall, tool: &dyn Tool, view: &SessionView) -> Gate {
    let args = call.arguments.to_value();
    let through_call_tool = call.name == crate::mcp::tools::CALL_TOOL;
    let name = match args.get("name").and_then(|v| v.as_str()) {
        Some(name) if through_call_tool => name.to_string(),
        _ => call.name.clone(),
    };
    let rules: Vec<CommandRule> = view.config_rules.iter().chain(view.session_rules.iter()).cloned().collect();
    let words = [name.clone()];
    if let Some(rule) = rules::first_match(&rules, &words, RuleDecision::Deny) {
        return Gate::Deny(format!(
            "The tool is blocked by the rule `{}`{}",
            rule.prefix.join(" "),
            rule.reason.as_deref().map(|r| format!(": {r}")).unwrap_or_default()
        ));
    }
    if let Some(rule) = rules::first_match(&rules, &words, RuleDecision::Ask) {
        return ask(mcp_summary(&name, &args, through_call_tool), Some(rule_reason(rule)));
    }
    if view.permission_mode == PermissionMode::BypassPermissions
        || tool.runs_unasked(&args)
        || rules::first_match(&rules, &words, RuleDecision::Allow).is_some()
    {
        return Gate::Allow;
    }
    Gate::Ask {
        summary: mcp_summary(&name, &args, through_call_tool),
        reason: None,
        proposed_rule: Some(CommandRule { prefix: vec![name], decision: RuleDecision::Allow, reason: None }),
        proposed_mode: None,
        proposed_grants: Vec::new(),
        own_browser: false,
    }
}

fn mcp_summary(name: &str, args: &serde_json::Value, through_call_tool: bool) -> String {
    let shown = if through_call_tool { args.get("arguments").unwrap_or(&serde_json::Value::Null) } else { args };
    format!("{name} {shown}")
}

pub fn evaluate(call: &ToolCall, kind: ToolKind, view: &SessionView) -> Gate {
    let args = call.arguments.to_value();
    let arg = |key: &str| args.get(key).and_then(|v| v.as_str()).unwrap_or("");
    match call.name.as_str() {
        "bash" => {
            let escalate = args.get("escalate").and_then(|v| v.as_bool()).unwrap_or(false);
            let justification = args
                .get("justification")
                .and_then(|v| v.as_str())
                .map(str::trim)
                .filter(|s| !s.is_empty());
            evaluate_bash(arg("command"), escalate, justification, view)
        }
        "write" | "edit" => evaluate_file_change(call, &args, arg("path"), view),
        "doc_edit" => evaluate_doc_edit(&args, arg("doc"), view),
        "doc_save" => evaluate_doc_save(arg("doc"), arg("path"), view),
        "deck_edit" => evaluate_deck_edit(&args, arg("deck"), view),
        "deck_save" => evaluate_doc_save(arg("deck"), arg("path"), view),
        // Tracked changes are the user's review in the document itself (word-design §11-2).
        "docx_edit" if args.get("mode").and_then(|v| v.as_str()).unwrap_or("suggest") == "suggest" => Gate::Allow,
        "docx_edit" | "docx_review" => evaluate_edit_in_kernel(docx_edit_summary(&args, arg("docx")), view),
        "docx_create" | "docx_insert_content" | "deck_compose" => evaluate_doc_save("", arg("path"), view),
        "docx_save" => evaluate_doc_save(arg("docx"), arg("path"), view),
        _ => match (kind, view.permission_mode) {
            (ToolKind::ReadOnly, _) | (ToolKind::Mutating, PermissionMode::BypassPermissions) => Gate::Allow,
            (ToolKind::Mutating, _) if call.name == crate::routine::MANAGE_ROUTINE => ask(crate::routine::approval_summary(&args), None),
            (ToolKind::Mutating, _) => ask(format!("{} {}", call.name, call.arguments), None),
        },
    }
}

/// A workbook edit lands in its working copy, where it can be undone (spreadsheet-design §5.3,
/// document-editor-design §5.3): it runs without asking when file edits do.
fn evaluate_doc_edit(args: &serde_json::Value, doc: &str, view: &SessionView) -> Gate {
    let n = args.get("ops").and_then(|v| v.as_array()).map_or(0, Vec::len);
    let label = crate::docs::structure_label(args).unwrap_or_else(|| format!("{n} change(s)"));
    let note = args.get("note").and_then(|v| v.as_str()).map(|n| format!(": {n}")).unwrap_or_default();
    match view.permission_mode {
        PermissionMode::AcceptEdits | PermissionMode::Auto | PermissionMode::BypassPermissions => Gate::Allow,
        PermissionMode::Manual => Gate::Ask {
            summary: format!("edit {doc} ({label}){note}"),
            reason: None,
            proposed_rule: None,
            proposed_mode: Some(PermissionMode::AcceptEdits),
            proposed_grants: Vec::new(),
            own_browser: false,
        },
    }
}

/// A deck edit lands in the kernel's deck, not the file, and can be taken back
/// (presentation-deck-edit §5): asked like a workbook edit, with each step in the question.
fn evaluate_deck_edit(args: &serde_json::Value, deck: &str, view: &SessionView) -> Gate {
    evaluate_edit_in_kernel(deck_edit_summary(args, deck), view)
}

/// An edit of a document the kernel holds, which the user can take back: asked only in manual mode.
fn evaluate_edit_in_kernel(summary: String, view: &SessionView) -> Gate {
    match view.permission_mode {
        PermissionMode::AcceptEdits | PermissionMode::Auto | PermissionMode::BypassPermissions => Gate::Allow,
        PermissionMode::Manual => Gate::Ask {
            summary,
            reason: None,
            proposed_rule: None,
            proposed_mode: Some(PermissionMode::AcceptEdits),
            proposed_grants: Vec::new(),
            own_browser: false,
        },
    }
}

/// "edit a.pptx (2 change(s)): note", then a line a step, as the person reads them.
fn deck_edit_summary(args: &serde_json::Value, deck: &str) -> String {
    const SHOWN: usize = 12;
    let edits = args.get("edits").and_then(|v| v.as_array()).map(Vec::as_slice).unwrap_or_default();
    let note = args.get("note").and_then(|v| v.as_str()).map(|n| format!(": {n}")).unwrap_or_default();
    let name = Path::new(deck).file_name().and_then(|n| n.to_str()).unwrap_or(deck);
    let mut out = format!("edit {name} ({} change(s)){note}", edits.len());
    let s = |e: &serde_json::Value, k: &str| e.get(k).and_then(|v| v.as_str()).map(|t| t.chars().take(80).collect::<String>());
    for e in edits.iter().take(SHOWN) {
        let line = match e.get("op").and_then(|v| v.as_str()).unwrap_or("") {
            "replace_text" => format!("replace \"{}\" with \"{}\"", s(e, "find").unwrap_or_default(), s(e, "text").unwrap_or_default()),
            "set_paragraphs" => {
                let texts: Vec<String> = e.get("paragraphs").and_then(|v| v.as_array()).map(|ps| ps.iter().filter_map(|p| s(p, "text")).collect()).unwrap_or_default();
                format!("set the text to \"{}\"", texts.join(" / "))
            }
            "format_text" => format!("format {}", s(e, "find").map(|f| format!("\"{f}\"")).unwrap_or_else(|| "the text".into())),
            "set_alignment" => format!("align {}", s(e, "find").map(|f| format!("\"{f}\"")).unwrap_or_else(|| "the text".into())),
            "add_text_box" => format!("add a text box \"{}\"", s(e, "text").unwrap_or_default()),
            "remove_shape" => "remove an object".into(),
            "set_shape_rect" => "move or resize an object".into(),
            "insert_slide" => "insert a slide".into(),
            "duplicate_slide" => "duplicate a slide".into(),
            "delete_slide" => "delete a slide".into(),
            "move_slide" => "move a slide".into(),
            "set_slide_layout" => format!("set a slide's layout to {}", s(e, "layout").unwrap_or_default()),
            "set_notes" => format!("set the speaker notes to \"{}\"", s(e, "text").unwrap_or_default()),
            "set_fill" => format!("fill an object with {}", s(e, "color").unwrap_or_default()),
            "set_background" => format!("set a slide's background to {}", s(e, "color").unwrap_or_default()),
            other => other.replace('_', " "),
        };
        out.push_str("\n- ");
        out.push_str(&line);
    }
    if edits.len() > SHOWN {
        out.push_str(&format!("\n- and {} more", edits.len() - SHOWN));
    }
    out
}

/// "edit a.docx directly (2 change(s)): note", then a line a step; or what a review settles.
fn docx_edit_summary(args: &serde_json::Value, docx: &str) -> String {
    const SHOWN: usize = 12;
    let name = Path::new(docx).file_name().and_then(|n| n.to_str()).unwrap_or(docx);
    let s = |e: &serde_json::Value, k: &str| e.get(k).and_then(|v| v.as_str()).map(|t| t.chars().take(80).collect::<String>()).unwrap_or_default();
    if let Some(action) = args.get("action").and_then(|v| v.as_str()) {
        let which = match args.get("ids").and_then(|v| v.as_array()) {
            Some(ids) => format!("{} tracked change(s)", ids.len()),
            None => "all tracked changes".into(),
        };
        return format!("{action} {which} in {name}");
    }
    let edits = args.get("edits").and_then(|v| v.as_array()).map(Vec::as_slice).unwrap_or_default();
    let note = args.get("note").and_then(|v| v.as_str()).map(|n| format!(": {n}")).unwrap_or_default();
    let mut out = format!("edit {name} directly ({} change(s)){note}", edits.len());
    for e in edits.iter().take(SHOWN) {
        let line = match e.get("op").and_then(|v| v.as_str()).unwrap_or("") {
            "replace_text" => format!("replace \"{}\" with \"{}\"", s(e, "find"), s(e, "replace")),
            "insert_text" => format!("insert \"{}\"", s(e, "text")),
            "delete_text" => format!("delete \"{}\"", s(e, "find")),
            "insert_paragraphs" => {
                let texts: Vec<String> = e.get("paragraphs").and_then(|v| v.as_array()).map(|ps| ps.iter().map(|p| s(p, "text")).collect()).unwrap_or_default();
                format!("insert \"{}\"", texts.join(" / "))
            }
            "set_cell_text" => format!("set a cell to \"{}\"", s(e, "text")),
            "add_comment" | "reply_comment" => format!("comment \"{}\"", s(e, "text")),
            other => other.replace('_', " "),
        };
        out.push_str("\n- ");
        out.push_str(&line);
    }
    if edits.len() > SHOWN {
        out.push_str(&format!("\n- and {} more", edits.len() - SHOWN));
    }
    out
}

/// Saving writes the user's file: judged like `write` when the call names the file by its
/// path; a document named by its id is asked about unless every action runs.
fn evaluate_doc_save(doc: &str, path: &str, view: &SessionView) -> Gate {
    if view.permission_mode == PermissionMode::BypassPermissions {
        return Gate::Allow;
    }
    let target = if path.is_empty() { doc } else { path };
    let summary = format!("save {target}");
    if !target.contains(['/', '.']) {
        return ask(summary, None);
    }
    let resolved = canonical_lossy(&view.env.resolve(target));
    if !workspace_roots(view).iter().any(|root| resolved.starts_with(root)) {
        return ask(summary, Some(OUTSIDE_WORKSPACE.into()));
    }
    if let Some(name) = protected::protected(&resolved, view) {
        return ask(summary, Some(protected_reason(&name)));
    }
    match view.permission_mode {
        PermissionMode::AcceptEdits | PermissionMode::Auto | PermissionMode::BypassPermissions => Gate::Allow,
        PermissionMode::Manual => Gate::Ask {
            summary,
            reason: None,
            proposed_rule: None,
            proposed_mode: Some(PermissionMode::AcceptEdits),
            proposed_grants: Vec::new(),
            own_browser: false,
        },
    }
}

/// A question whose answer applies to this call only.
fn ask(summary: String, reason: Option<String>) -> Gate {
    Gate::Ask {
        summary,
        reason,
        proposed_rule: None,
        proposed_mode: None,
        proposed_grants: Vec::new(),
        own_browser: false,
    }
}

fn evaluate_bash(
    command: &str,
    escalate: bool,
    justification: Option<&str>,
    view: &SessionView,
) -> Gate {
    let rules: Vec<CommandRule> = view
        .config_rules
        .iter()
        .chain(view.session_rules.iter())
        .cloned()
        .collect();
    let home = std::env::home_dir();
    let ctx = ShellContext {
        cwd: view.env.cwd(),
        home: home.as_deref(),
        cdpath: std::env::var_os("CDPATH").is_some_and(|value| !value.is_empty()),
    };
    // The analysis reads a POSIX shell's words. PowerShell takes a backslash as part of a
    // path, where a POSIX shell takes it for an escape: as slashes, the paths stay paths.
    let powershell = her_tools::local_env::is_powershell(&view.env.os().shell);
    let analyzed = if powershell { command.replace('\\', "/") } else { command.to_string() };
    let analysis = rules::analyze(&analyzed, &ctx);
    // Deny and ask rules see every command the line may run: behind wrappers, inside
    // scripts, under an absolute path, and past git's global options.
    let matching = |decision: RuleDecision| {
        analysis.found.iter().find_map(|found| {
            rules::rule_forms(found)
                .iter()
                .find_map(|form| rules::first_match(&rules, form, decision))
        })
    };
    if let Some(rule) = matching(RuleDecision::Deny) {
        return Gate::Deny(format!(
            "The command is blocked by the rule `{}`{}",
            rule.prefix.join(" "),
            rule.reason.as_deref().map(|r| format!(": {r}")).unwrap_or_default()
        ));
    }
    if analysis.too_deep {
        return ask(command.to_string(), Some(TOO_DEEP.into()));
    }
    let mode = view.permission_mode;
    let sandboxed_auto =
        mode == PermissionMode::Auto && !powershell && her_tools::sandbox::is_supported();
    let waived = mode == PermissionMode::BypassPermissions
        && std::env::var("HER_DANGEROUSLY_WAIVE_CRITICAL_CHECKS").as_deref() == Ok("1");
    if !waived {
        if let Some(reason) = critical_deletion(
            &analysis,
            mode == PermissionMode::BypassPermissions || sandboxed_auto,
            view,
            home.as_deref(),
        ) {
            return ask(command.to_string(), Some(reason));
        }
        if powershell && let Some(reason) = powershell_deletion(command, view, home.as_deref()) {
            return ask(command.to_string(), Some(reason));
        }
    }
    if let Some(rule) = matching(RuleDecision::Ask) {
        return ask(command.to_string(), Some(rule_reason(rule)));
    }
    if mode == PermissionMode::BypassPermissions {
        return Gate::Allow;
    }
    if analysis.found.iter().any(rules::is_privilege_escalation) {
        return ask(
            command.to_string(),
            Some("The command runs with elevated host privileges.".into()),
        );
    }
    let top_level: Vec<&Found> = analysis.found.iter().filter(|found| found.top_level).collect();
    if sandboxed_auto {
        if escalate {
            if runs_unsandboxed_in_auto_analysis(&analysis, &rules, view, home.as_deref()) {
                return Gate::Allow;
            }
            let proposed_rule = if analysis.simple && !top_level.is_empty() {
                let need: Vec<&[String]> = top_level
                    .iter()
                    .filter(|f| {
                        rules::strip_benign_assignments(&f.words)
                            .is_none_or(|w| !rules::is_read_only(w, view.trusted))
                    })
                    .map(|f| f.words.as_slice())
                    .collect();
                need.first()
                    .and_then(|first| rules::propose_rule(first))
                    .filter(|rule| need.iter().all(|words| rules::rule_matches(rule, words)))
            } else {
                None
            };
            return Gate::Ask {
                summary: command.to_string(),
                reason: Some(
                    justification
                        .map(str::to_owned)
                        .unwrap_or_else(|| "Requested access outside the workspace sandbox.".into()),
                ),
                proposed_rule,
                proposed_mode: None,
                proposed_grants: Vec::new(),
                own_browser: false,
            };
        }
        for found in &analysis.found {
            for redirect in &found.redirects {
                if let rules::Redirect::Write(target) = redirect
                    && let Err(Some(reason)) =
                        check_write_redirect(target, &found.cwds, true, view, home.as_deref())
                {
                    return ask(command.to_string(), Some(reason));
                }
            }
            if let Some(effective_words) = rules::strip_benign_assignments(&found.words)
                && let Some(fc) = rules::file_command(effective_words)
                    .or_else(|| rules::rm_command(effective_words))
                && let Err(Some(reason)) =
                    check_workspace_operands(&fc, &found.cwds, true, view, home.as_deref())
            {
                return ask(command.to_string(), Some(reason));
            }
        }
        return Gate::Allow;
    }
    // Without an OS sandbox (or in manual / accept-edits), only simple commands run unasked.
    if !analysis.simple || top_level.is_empty() || (mode == PermissionMode::Auto && escalate) {
        let reason = (mode == PermissionMode::Auto && escalate).then(|| {
            justification
                .map(str::to_owned)
                .unwrap_or_else(|| "Requested escalated execution.".into())
        });
        return ask(command.to_string(), reason);
    }
    let mut pending: Vec<&[String]> = Vec::new();
    for found in top_level {
        let mut has_write_redirect = false;
        for redirect in &found.redirects {
            if let rules::Redirect::Write(target) = redirect {
                has_write_redirect = true;
                match check_write_redirect(target, &found.cwds, false, view, home.as_deref()) {
                    Ok(()) => {}
                    Err(Some(reason)) => {
                        return if mode == PermissionMode::Manual {
                            ask(command.to_string(), None)
                        } else {
                            ask(command.to_string(), Some(reason))
                        };
                    }
                    Err(None) => return ask(command.to_string(), None),
                }
            }
        }
        if mode == PermissionMode::Manual && has_write_redirect {
            return ask(command.to_string(), None);
        }
        if found.inner.is_empty() {
            if found.words.is_empty() && has_write_redirect {
                continue;
            }
            if mode == PermissionMode::Auto && !has_write_redirect {
                continue;
            }
            return ask(command.to_string(), None);
        }
        let Some(effective_words) = rules::strip_benign_assignments(&found.words) else {
            return ask(command.to_string(), None);
        };
        if rules::is_read_only(effective_words, view.trusted) {
            continue;
        }
        if let Some(rule) = rules::first_match(&rules, &found.words, RuleDecision::Allow)
            .or_else(|| rules::first_match(&rules, effective_words, RuleDecision::Allow))
        {
            let rest_words = if rules::rule_matches(rule, &found.words) {
                &found.words[rule.prefix.len()..]
            } else {
                &effective_words[rule.prefix.len()..]
            };
            // An allow rule never covers writing a protected path named on the command line.
            if let Some(name) = protected_operand(rest_words, &found.cwds, view, home.as_deref()) {
                return ask(command.to_string(), Some(protected_reason(&name)));
            }
            if mode != PermissionMode::Auto || !rules::is_broad_allow_rule(rule) {
                continue;
            }
        }
        // `mkdir`, `cp` and `mv` are other commands in PowerShell, with other options.
        if matches!(mode, PermissionMode::AcceptEdits | PermissionMode::Auto)
            && !powershell
            && let Some(file_command) = rules::file_command(effective_words)
        {
            match check_workspace_operands(&file_command, &found.cwds, false, view, home.as_deref()) {
                Ok(()) => continue,
                Err(Some(reason)) => return ask(command.to_string(), Some(reason)),
                Err(None) => {}
            }
        }
        if mode == PermissionMode::Auto && !powershell {
            if let Some(rm_cmd) = rules::rm_command(effective_words) {
                match check_workspace_operands(&rm_cmd, &found.cwds, false, view, home.as_deref()) {
                    Ok(()) => continue,
                    Err(Some(reason)) => return ask(command.to_string(), Some(reason)),
                    Err(None) => {}
                }
            }
            if let Some(points) = rules::find_scoped_delete_points(effective_words)
                && check_find_delete_points(&points, &found.cwds, view, home.as_deref()).is_ok()
            {
                continue;
            }
            if rules::is_auto_safe_command(effective_words) {
                if let Some(name) = protected_operand(&effective_words[1..], &found.cwds, view, home.as_deref()) {
                    return ask(command.to_string(), Some(protected_reason(&name)));
                }
                continue;
            }
        }
        pending.push(&found.words);
    }
    if pending.is_empty() {
        return Gate::Allow;
    }
    // "Always allow" adds one prefix rule, so it is offered only when that rule covers every
    // command that asks.
    let proposed_rule = rules::propose_rule(pending[0])
        .filter(|rule| pending.iter().all(|words| rules::rule_matches(rule, words)));
    Gate::Ask {
        summary: command.to_string(),
        reason: None,
        proposed_rule,
        proposed_mode: None,
        proposed_grants: Vec::new(),
        own_browser: false,
    }
}

/// Whether a `bash` call in `PermissionMode::Auto` should skip the `.git` / network OS sandbox
/// because every command in the chain is authorized for unsandboxed execution (safe local `git`
/// commits or explicit narrow `allow` rules) and at least one segment requires it.
pub(crate) fn runs_unsandboxed_in_auto(call: &ToolCall, view: &SessionView) -> bool {
    if call.name != "bash" || her_tools::local_env::is_powershell(&view.env.os().shell) {
        return false;
    }
    let args = call.arguments.to_value();
    let Some(command) = args.get("command").and_then(|v| v.as_str()) else {
        return false;
    };
    let rules: Vec<CommandRule> = view
        .config_rules
        .iter()
        .chain(view.session_rules.iter())
        .cloned()
        .collect();
    let home = std::env::home_dir();
    let ctx = ShellContext {
        cwd: view.env.cwd(),
        home: home.as_deref(),
        cdpath: std::env::var_os("CDPATH").is_some_and(|value| !value.is_empty()),
    };
    let analysis = rules::analyze(command, &ctx);
    runs_unsandboxed_in_auto_analysis(&analysis, &rules, view, home.as_deref())
}

fn runs_unsandboxed_in_auto_analysis(
    analysis: &Analysis,
    rules: &[CommandRule],
    view: &SessionView,
    home: Option<&Path>,
) -> bool {
    let top_level: Vec<&Found> = analysis.found.iter().filter(|f| f.top_level).collect();
    if !analysis.simple || analysis.too_deep || top_level.is_empty() {
        return false;
    }
    let mut needs_unsandboxed = false;
    for found in top_level {
        for redirect in &found.redirects {
            match redirect {
                rules::Redirect::Safe | rules::Redirect::Read(_) => {}
                rules::Redirect::Write(target) => {
                    if check_write_redirect(target, &found.cwds, true, view, home).is_err() {
                        return false;
                    }
                }
                rules::Redirect::Complex => return false,
            }
        }
        if found.inner.is_empty() {
            if !found.words.is_empty() {
                return false;
            }
            continue;
        }
        let Some(effective_words) = rules::strip_benign_assignments(&found.words) else {
            return false;
        };
        if rules::is_read_only(effective_words, view.trusted) {
            continue;
        }
        if rules::is_safe_local_git_mutation(effective_words, view.auto_permissions.network) {
            if protected_operand(&effective_words[1..], &found.cwds, view, home).is_some() {
                return false;
            }
            needs_unsandboxed = true;
            continue;
        }
        if let Some(rule) = rules::first_match(rules, &found.words, RuleDecision::Allow)
            .or_else(|| rules::first_match(rules, effective_words, RuleDecision::Allow))
            && !rules::is_broad_allow_rule(rule)
        {
            let rest_words = if rules::rule_matches(rule, &found.words) {
                &found.words[rule.prefix.len()..]
            } else {
                &effective_words[rule.prefix.len()..]
            };
            if protected_operand(rest_words, &found.cwds, view, home).is_some() {
                return false;
            }
            needs_unsandboxed = true;
            continue;
        }
        return false;
    }
    needs_unsandboxed
}

fn rule_reason(rule: &CommandRule) -> String {
    rule.reason
        .clone()
        .unwrap_or_else(|| format!("matches the rule `{}`", rule.prefix.join(" ")))
}

fn protected_reason(name: &str) -> String {
    format!("The path is protected ({name}).")
}

/// Command-position PowerShell deletion check. Ignores words inside quoted strings and
/// non-command arguments (`Write-Host "rm"`, `git commit -m "del old"`), and in
/// `bypass-permissions` asks only when a PowerShell deletion targets a critical path or formats
/// a volume / recycle bin.
fn powershell_deletion(command: &str, view: &SessionView, home: Option<&Path>) -> Option<String> {
    const DELETE_VERBS: &[&str] = &["remove-item", "ri", "rm", "rmdir", "rd", "del", "erase"];
    const CRITICAL_VERBS: &[&str] = &["clear-recyclebin", "format-volume"];
    let bypass = view.permission_mode == PermissionMode::BypassPermissions;

    for (method, first_arg) in powershell_dotnet_deletes(command) {
        if !bypass {
            return Some(format!(
                "`{method}` deletes files in PowerShell, where her cannot check what it removes."
            ));
        }
        let Some(arg) = first_arg else {
            return Some(format!(
                "Deleting with `{method}` cannot be checked before the command runs."
            ));
        };
        if let Some(what) = powershell_path_critical(&arg, view, home) {
            return Some(format!("Deleting `{arg}` would remove {what}."));
        }
    }

    for tokens in powershell_statements(command) {
        let mut idx = 0;
        while let Some(tok) = tokens.get(idx) {
            let low = tok.to_ascii_lowercase();
            if low == "&" {
                idx += 1;
            } else if low == "cmd" || low == "cmd.exe" {
                idx += 1;
                while tokens
                    .get(idx)
                    .is_some_and(|a| a.starts_with('/') && a.len() <= 3)
                {
                    idx += 1;
                }
            } else {
                break;
            }
        }
        let Some(head) = tokens.get(idx) else {
            continue;
        };
        let verb = rules::program_name(&head.replace('\\', "/")).to_ascii_lowercase();
        if CRITICAL_VERBS.contains(&verb.as_str()) {
            return Some(format!("`{verb}` removes system or volume data in PowerShell."));
        }
        if !DELETE_VERBS.contains(&verb.as_str()) {
            continue;
        }
        if !bypass {
            return Some(format!(
                "`{verb}` deletes files in PowerShell, where her cannot check what it removes."
            ));
        }
        let operands = powershell_delete_operands(&tokens[idx + 1..]);
        for operand in operands {
            if let Some(what) = powershell_path_critical(&operand, view, home) {
                return Some(format!("Deleting `{operand}` would remove {what}."));
            }
        }
    }
    None
}

fn powershell_path_critical(raw: &str, view: &SessionView, home: Option<&Path>) -> Option<&'static str> {
    let normalized = raw.replace('\\', "/");
    let lower = normalized.to_ascii_lowercase();
    if lower == "$home"
        || lower.starts_with("$home/*")
        || lower == "$env:userprofile"
        || lower == "$env:home"
    {
        return Some("the home directory");
    }
    if lower == "$pwd" || lower.starts_with("$pwd/*") {
        return Some("the workspace or a directory that contains it");
    }
    // Windows drive paths (`C:/`, `C:/Windows`) even when checked on Unix hosts.
    if let [drive, b':', rest @ ..] = normalized.as_bytes()
        && drive.is_ascii_alphabetic()
    {
        let tail = std::str::from_utf8(rest).unwrap_or("").trim_matches('/');
        if tail.is_empty() || tail.chars().all(|c| c == '*' || c == '?') {
            return Some("the file system root");
        }
        let parts: Vec<&str> = tail.split('/').filter(|p| !p.is_empty() && *p != ".").collect();
        if parts.len() == 1 {
            return Some("a top-level directory");
        }
        return None;
    }
    if normalized.contains('$') {
        if !normalized.contains('/') {
            return None;
        }
        let collapsed = collapse_shell_path(&normalized, view.env.cwd(), home);
        let judged = emptied_directory(&collapsed).unwrap_or(collapsed);
        return protected::critical(&rules::resolve_in(view.env.cwd(), &judged, home), view);
    }
    let judged = emptied_directory(&normalized).unwrap_or(normalized);
    protected::critical(&rules::resolve_in(view.env.cwd(), &judged, home), view)
}

fn powershell_delete_operands(args: &[String]) -> Vec<String> {
    const VALUE_SWITCHES: &[&str] = &[
        "-path", "-literalpath", "-filter", "-include", "-exclude", "-erroraction", "-ea",
    ];
    const PATH_SWITCHES: &[&str] = &["-path", "-literalpath"];
    let mut out = Vec::new();
    let mut i = 0;
    while let Some(arg) = args.get(i) {
        let low = arg.to_ascii_lowercase();
        if VALUE_SWITCHES.contains(&low.as_str()) {
            if PATH_SWITCHES.contains(&low.as_str())
                && let Some(val) = args.get(i + 1)
            {
                out.push(val.clone());
            }
            i += 2;
            continue;
        }
        if arg.starts_with('-') || (arg.starts_with('/') && arg.len() <= 3) {
            i += 1;
            continue;
        }
        for part in arg.split(',').map(str::trim).filter(|p| !p.is_empty()) {
            out.push(part.trim_matches(|c| c == '\'' || c == '"').to_string());
        }
        i += 1;
    }
    out
}

/// Splits a PowerShell line into statements outside quotes so only command-position verbs count.
fn powershell_statements(command: &str) -> Vec<Vec<String>> {
    let mut statements = Vec::new();
    let mut tokens = Vec::new();
    let mut cur = String::new();
    let mut chars = command.chars().peekable();
    let flush_tok = |tokens: &mut Vec<String>, cur: &mut String| {
        if !cur.is_empty() {
            tokens.push(std::mem::take(cur));
        }
    };
    let flush_stmt = |statements: &mut Vec<Vec<String>>, tokens: &mut Vec<String>, cur: &mut String| {
        flush_tok(tokens, cur);
        if !tokens.is_empty() {
            statements.push(std::mem::take(tokens));
        }
    };
    while let Some(c) = chars.next() {
        match c {
            '\'' => {
                while let Some(ch) = chars.next() {
                    if ch == '\'' {
                        if chars.peek() == Some(&'\'') {
                            cur.push('\'');
                            chars.next();
                        } else {
                            break;
                        }
                    } else {
                        cur.push(ch);
                    }
                }
            }
            '"' => {
                while let Some(ch) = chars.next() {
                    if ch == '"' {
                        break;
                    } else if ch == '`' {
                        if let Some(esc) = chars.next() {
                            cur.push(esc);
                        }
                    } else {
                        cur.push(ch);
                    }
                }
            }
            '#' if cur.is_empty() => {
                for ch in chars.by_ref() {
                    if ch == '\n' {
                        break;
                    }
                }
                flush_stmt(&mut statements, &mut tokens, &mut cur);
            }
            ';' | '|' | '\n' | '(' | ')' | '{' | '}' => {
                flush_stmt(&mut statements, &mut tokens, &mut cur);
            }
            '&' if chars.peek() == Some(&'&') => {
                chars.next();
                flush_stmt(&mut statements, &mut tokens, &mut cur);
            }
            c if c.is_whitespace() => flush_tok(&mut tokens, &mut cur),
            other => cur.push(other),
        }
    }
    flush_stmt(&mut statements, &mut tokens, &mut cur);
    statements
}

/// Finds unquoted `.Delete(...)` or `::Delete(...)` calls and their first literal string argument.
fn powershell_dotnet_deletes(command: &str) -> Vec<(&'static str, Option<String>)> {
    let mut unquoted = String::with_capacity(command.len());
    let mut chars = command.chars().peekable();
    while let Some(c) = chars.next() {
        match c {
            '\'' => {
                unquoted.push('\'');
                for ch in chars.by_ref() {
                    unquoted.push(ch);
                    if ch == '\'' {
                        break;
                    }
                }
            }
            '"' => {
                // Replace double-quoted string bodies that are not inside Delete(...) arguments
                // only when scanning outside; keep quotes so Delete("C:\") still exposes its path,
                // but skip when preceded by whitespace (an ordinary command argument like Write-Host "x.Delete()").
                let preceded_by_open = unquoted.trim_end().ends_with('(');
                if preceded_by_open {
                    unquoted.push('"');
                    for ch in chars.by_ref() {
                        unquoted.push(ch);
                        if ch == '"' {
                            break;
                        }
                    }
                } else {
                    unquoted.push_str("\"\"");
                    while let Some(ch) = chars.next() {
                        if ch == '`' {
                            let _ = chars.next();
                        } else if ch == '"' {
                            break;
                        }
                    }
                }
            }
            other => unquoted.push(other),
        }
    }
    // Mask single-quoted strings unless immediately after `(`.
    let mut masked = String::with_capacity(unquoted.len());
    let mut it = unquoted.chars().peekable();
    while let Some(c) = it.next() {
        if c == '\'' {
            let preceded_by_open = masked.trim_end().ends_with('(');
            if preceded_by_open {
                masked.push('\'');
                for ch in it.by_ref() {
                    masked.push(ch);
                    if ch == '\'' {
                        break;
                    }
                }
            } else {
                masked.push_str("''");
                for ch in it.by_ref() {
                    if ch == '\'' {
                        break;
                    }
                }
            }
        } else {
            masked.push(c);
        }
    }
    let lower = masked.to_ascii_lowercase();
    let mut out = Vec::new();
    for needle in ["::delete(", ".delete("] {
        let mut from = 0;
        while let Some(pos) = lower[from..].find(needle) {
            let after = &masked[from + pos + needle.len()..];
            let trimmed = after.trim_start();
            let literal_arg = if let Some(rest) = trimmed.strip_prefix('\'') {
                rest.find('\'').map(|end| rest[..end].to_string())
            } else if let Some(rest) = trimmed.strip_prefix('"') {
                rest.find('"').map(|end| rest[..end].to_string())
            } else {
                None
            };
            out.push(("Delete()", literal_arg));
            from += pos + needle.len();
        }
    }
    out
}

/// Why the command must be confirmed for what it deletes.
fn critical_deletion(
    analysis: &Analysis,
    allow_scoped_dynamic: bool,
    view: &SessionView,
    home: Option<&Path>,
) -> Option<String> {
    for target in rules::deletion_targets(analysis) {
        let (word, judged, cwds, contents) = match target {
            Target::Unknown(word) => {
                if let Some(reason) = unknown_deletion(&word, allow_scoped_dynamic, view, home) {
                    return Some(reason);
                }
                continue;
            }
            Target::Input => {
                if allow_scoped_dynamic {
                    continue;
                }
                return Some(
                    "Deleting what xargs reads from its input cannot be checked before the command runs.".into(),
                );
            }
            Target::Path { word, cwds } => (word.clone(), emptied_directory(&word).unwrap_or(word), cwds, false),
            Target::Contents { word, cwds } => (word.clone(), word, cwds, true),
        };
        for cwd in &cwds {
            if let Some(what) = protected::critical(&rules::resolve_in(cwd, &judged, home), view) {
                let reason = if contents {
                    format!("Deleting everything in {} would remove {what}.", code(&word))
                } else {
                    format!("Deleting {} would remove {what}.", code(&word))
                };
                return Some(reason);
            }
        }
    }
    for point in rules::deleting_find_points(analysis) {
        match point {
            Target::Path { word, cwds } => {
                for cwd in &cwds {
                    if let Some(what) = protected::system_root_or_os_dir(&rules::resolve_in(cwd, &word, home)) {
                        return Some(format!("Deleting inside {} would remove files from {what}.", code(&word)));
                    }
                }
            }
            Target::Unknown(word) if word.contains('/') => {
                let collapsed = collapse_shell_path(&word, view.env.cwd(), home);
                if let Some(what) = protected::system_root_or_os_dir(&rules::resolve_in(view.env.cwd(), &collapsed, home)) {
                    return Some(format!(
                        "Deleting inside {} could remove files from {what} if a variable is empty; guard it with `${{VAR:?}}` or name a fixed subdirectory.",
                        code(&word)
                    ));
                }
            }
            _ => {}
        }
    }
    None
}

fn unknown_deletion(
    word: &str,
    allow_scoped_dynamic: bool,
    view: &SessionView,
    home: Option<&Path>,
) -> Option<String> {
    let generic = || format!("Deleting {} cannot be checked before the command runs.", code(word));
    if rules::is_literal(word) {
        let judged = emptied_directory(word).unwrap_or_else(|| word.to_string());
        let normals: Vec<_> = Path::new(&judged)
            .components()
            .filter_map(|c| match c {
                Component::Normal(name) => Some(name),
                _ => None,
            })
            .collect();
        let names_anchor = normals.first().is_some_and(|first| {
            view.env
                .workspace_roots()
                .iter()
                .map(PathBuf::as_path)
                .chain([view.env.cwd()])
                .chain(home)
                .filter_map(|p| p.file_name())
                .any(|anchor_name| anchor_name == *first)
        });
        if normals.is_empty() || names_anchor {
            return Some(generic());
        }
        return if allow_scoped_dynamic { None } else { Some(generic()) };
    }

    let tilde_user = word.starts_with('~') && word != "~" && !word.starts_with("~/");
    if word.contains(rules::SUBSTITUTION) || word.contains("$(") || word == "$" || tilde_user {
        return Some(generic());
    }
    let trimmed = word.trim_end_matches(['/', '*']);
    if matches!(
        trimmed,
        "$HOME" | "${HOME}" | "$PWD" | "${PWD}" | "$OLDPWD" | "${OLDPWD}"
    ) {
        return Some(generic());
    }
    if !word.contains('/') {
        return if allow_scoped_dynamic { None } else { Some(generic()) };
    }
    let collapsed = collapse_shell_path(word, view.env.cwd(), home);
    let judged = emptied_directory(&collapsed).unwrap_or(collapsed);
    if let Some(what) = protected::critical(&rules::resolve_in(view.env.cwd(), &judged, home), view) {
        let reason = format!(
            "Deleting {} could remove {what} if a variable is empty; guard it with `${{VAR:?}}` or name a fixed subdirectory.",
            code(word)
        );
        return Some(reason);
    }
    if allow_scoped_dynamic { None } else { Some(generic()) }
}

/// Collapses unguarded parameter expansions in `word` to `""`, while preserving `${VAR:?...}`
/// guards, `${VAR:-fallback}` defaults, and `$HOME` / `$PWD` anchors.
fn collapse_shell_path(word: &str, cwd: &Path, home: Option<&Path>) -> String {
    let mut out = String::with_capacity(word.len());
    let mut rest = word;
    while let Some(pos) = rest.find('$') {
        out.push_str(&rest[..pos]);
        rest = &rest[pos + 1..];
        if let Some(after_brace) = rest.strip_prefix('{')
            && let Some(end) = find_matching_brace(after_brace)
        {
            let body = &after_brace[..end];
            rest = &after_brace[end + 1..];
            if body == "HOME" {
                out.push_str(&home.map_or_else(|| "~".into(), |h| h.display().to_string()));
            } else if body == "PWD" {
                out.push_str(&cwd.display().to_string());
            } else if body == "OLDPWD" {
                out.push('/');
            } else if body.contains(":?") || (body.contains('?') && !body.starts_with('?')) {
                out.push_str("__her_guarded__");
            } else if let Some((_, fallback)) = body.split_once(":-").or_else(|| body.split_once('-')) {
                out.push_str(&collapse_shell_path(fallback, cwd, home));
            }
            continue;
        }
        let name_len = rest
            .char_indices()
            .take_while(|&(idx, c)| {
                if idx == 0 {
                    c.is_ascii_alphabetic() || c == '_'
                } else {
                    c.is_ascii_alphanumeric() || c == '_'
                }
            })
            .map(|(idx, c)| idx + c.len_utf8())
            .last()
            .unwrap_or(0);
        if name_len > 0 {
            let name = &rest[..name_len];
            rest = &rest[name_len..];
            match name {
                "HOME" => out.push_str(&home.map_or_else(|| "~".into(), |h| h.display().to_string())),
                "PWD" => out.push_str(&cwd.display().to_string()),
                "OLDPWD" => out.push('/'),
                _ => {}
            }
        }
    }
    out.push_str(rest);
    if out.is_empty() { ".".to_string() } else { out }
}

fn find_matching_brace(text: &str) -> Option<usize> {
    let mut depth = 1usize;
    for (idx, ch) in text.char_indices() {
        match ch {
            '{' => depth += 1,
            '}' => {
                depth -= 1;
                if depth == 0 {
                    return Some(idx);
                }
            }
            _ => {}
        }
    }
    None
}

/// `word` in backticks, unless it already has some.
fn code(word: &str) -> String {
    if word.contains('`') { word.to_string() } else { format!("`{word}`") }
}

/// The directory that `dir/*` and the like empty completely. A pattern with other
/// characters, such as `*.o`, only removes some entries and is judged as a path.
fn emptied_directory(word: &str) -> Option<String> {
    let trimmed = word.trim_end_matches('/');
    let last = trimmed.rsplit('/').next()?;
    let wildcard = last.strip_prefix('.').unwrap_or(last);
    if wildcard.is_empty() || !wildcard.chars().all(|c| c == '*' || c == '?') {
        return None;
    }
    let fixed: Vec<&str> = trimmed.split('/').take_while(|part| !has_glob(part)).collect();
    let fixed = fixed.join("/");
    Some(match fixed.as_str() {
        "" if word.starts_with('/') => "/".to_string(),
        "" => ".".to_string(),
        _ => fixed,
    })
}

fn has_glob(word: &str) -> bool {
    word.contains(['*', '?', '['])
}

/// The first protected path among a command's operands, including `--option=value` values.
fn protected_operand(words: &[String], cwds: &Cwds, view: &SessionView, home: Option<&Path>) -> Option<String> {
    let operands = words
        .iter()
        .filter_map(|word| match word.strip_prefix("--") {
            Some(option) => option.split_once('=').map(|(_, value)| value),
            None => (!word.starts_with('-')).then_some(word.as_str()),
        })
        .filter(|operand| !operand.is_empty() && !has_glob(operand));
    for operand in operands {
        let anchored = operand.starts_with('/') || operand == "~" || operand.starts_with("~/");
        let found = match cwds {
            Cwds::Known(dirs) => dirs
                .iter()
                .find_map(|cwd| protected::protected(&rules::resolve_in(cwd, operand, home), view)),
            Cwds::Unknown if anchored => protected::protected(&rules::resolve_in(Path::new("/"), operand, home), view),
            // Without the directory, only the names in the path itself can be judged.
            Cwds::Unknown => protected::protected_name(Path::new(operand)),
        };
        if found.is_some() {
            return found;
        }
    }
    None
}

fn allowed_roots(view: &SessionView, allow_tmp: bool) -> Vec<PathBuf> {
    let mut roots = workspace_roots(view);
    if allow_tmp {
        if let Some(own) = &view.own_folder {
            roots.push(own.clone());
        }
        if let Some(mem) = &view.memory_dir {
            roots.push(mem.clone());
        }
        for tmp in [
            PathBuf::from("/tmp"),
            PathBuf::from("/private/tmp"),
            PathBuf::from("/var/tmp"),
            PathBuf::from("/private/var/tmp"),
            std::env::temp_dir(),
        ] {
            roots.push(canonical_lossy(&tmp));
            roots.push(tmp);
        }
    }
    roots
}

/// Accept-edits and `auto` run `mkdir`, `touch`, `cp`, `mv` and `rm` without asking when every
/// operand stays inside the allowed roots (`workspace` in accept-edits; `workspace` + `/tmp` in
/// sandboxed `auto`), is not a workspace root, and is not protected.
fn check_workspace_operands(
    command: &FileCommand,
    cwds: &Cwds,
    allow_tmp: bool,
    view: &SessionView,
    home: Option<&Path>,
) -> Result<(), Option<String>> {
    let Cwds::Known(dirs) = cwds else {
        return Err(None);
    };
    let ws_roots = workspace_roots(view);
    let roots = allowed_roots(view, allow_tmp);
    for operand in &command.operands {
        if has_glob(operand) {
            return Err(None);
        }
        for cwd in dirs {
            let path = canonical_lossy(&rules::resolve_in(cwd, operand, home));
            if !roots.iter().any(|root| path.starts_with(root)) {
                return Err(Some(OUTSIDE_WORKSPACE.into()));
            }
            if ws_roots.contains(&path) {
                return Err(None);
            }
            if ws_roots.iter().any(|root| path.starts_with(root))
                && let Some(name) = protected::protected(&path, view)
            {
                return Err(Some(protected_reason(&name)));
            }
        }
    }
    if command.name == "cp" && copies_into_hard_link(command, dirs, home) {
        return Err(Some(HARD_LINK.into()));
    }
    Ok(())
}

/// Validates a shell output redirection (`> path`, `>> path`) against workspace/sandbox roots,
/// protected paths and hard links.
fn check_write_redirect(
    target: &str,
    cwds: &Cwds,
    allow_tmp: bool,
    view: &SessionView,
    home: Option<&Path>,
) -> Result<(), Option<String>> {
    let Cwds::Known(dirs) = cwds else {
        return Err(None);
    };
    if has_glob(target) {
        return Err(None);
    }
    let ws_roots = workspace_roots(view);
    let roots = allowed_roots(view, allow_tmp);
    for cwd in dirs {
        let raw = rules::resolve_in(cwd, target, home);
        let path = canonical_lossy(&raw);
        if !roots.iter().any(|root| path.starts_with(root)) {
            return Err(Some(OUTSIDE_WORKSPACE.into()));
        }
        if ws_roots.contains(&path) {
            return Err(None);
        }
        if ws_roots.iter().any(|root| path.starts_with(root))
            && let Some(name) = protected::protected(&path, view)
        {
            return Err(Some(protected_reason(&name)));
        }
        if has_other_links(&raw) {
            return Err(Some(HARD_LINK.into()));
        }
    }
    Ok(())
}

/// Validates `find POINT... -name PATTERN -delete` starting points in `auto` mode.
fn check_find_delete_points(
    points: &[&str],
    cwds: &Cwds,
    view: &SessionView,
    home: Option<&Path>,
) -> Result<(), ()> {
    let Cwds::Known(dirs) = cwds else {
        return Err(());
    };
    let roots = workspace_roots(view);
    for point in points {
        if has_glob(point) || !rules::is_literal(point) {
            return Err(());
        }
        for cwd in dirs {
            let path = canonical_lossy(&rules::resolve_in(cwd, point, home));
            if !roots.iter().any(|root| path.starts_with(root)) {
                return Err(());
            }
            if protected::protected(&path, view).is_some() {
                return Err(());
            }
        }
    }
    Ok(())
}

/// Whether `cp` would write into an existing file with other hard links: the write changes
/// the file under every name it has, including names outside the workspace.
fn copies_into_hard_link(command: &FileCommand, cwds: &[PathBuf], home: Option<&Path>) -> bool {
    let Some((destination, sources)) = command.operands.split_last() else {
        return false;
    };
    cwds.iter().any(|cwd| {
        let destination = rules::resolve_in(cwd, destination, home);
        if destination.is_dir() {
            sources.iter().any(|source| {
                Path::new(source)
                    .file_name()
                    .is_some_and(|name| has_other_links(&destination.join(name)))
            })
        } else {
            has_other_links(&destination)
        }
    })
}

#[cfg(unix)]
fn has_other_links(path: &Path) -> bool {
    use std::os::unix::fs::MetadataExt;
    std::fs::metadata(path).is_ok_and(|meta| meta.is_file() && meta.nlink() > 1)
}

#[cfg(not(unix))]
fn has_other_links(_path: &Path) -> bool {
    false
}

fn workspace_roots(view: &SessionView) -> Vec<PathBuf> {
    view.env.workspace_roots().iter().map(|root| canonical_lossy(root)).collect()
}

fn evaluate_file_change(call: &ToolCall, args: &serde_json::Value, raw_path: &str, view: &SessionView) -> Gate {
    // A bot's memory is its own notes: it keeps them without asking, and no other session
    // writes them, whatever the mode (docs/her-memory.md §6).
    match protected::memory(&canonical_lossy(&view.env.resolve(raw_path)), view) {
        Some(true) => return Gate::Allow,
        Some(false) => return Gate::Deny(OTHERS_MEMORY.into()),
        None => {}
    }
    if view.permission_mode == PermissionMode::BypassPermissions {
        return Gate::Allow;
    }
    let summary = match call.name.as_str() {
        "write" => {
            let bytes = args.get("content").and_then(|v| v.as_str()).map_or(0, str::len);
            format!("write {raw_path} ({bytes} bytes)")
        }
        _ => {
            let changes = args.get("edits").and_then(|v| v.as_array()).map_or(0, Vec::len);
            format!("edit {raw_path} ({changes} change(s))")
        }
    };
    let path = canonical_lossy(&view.env.resolve(raw_path));
    if !workspace_roots(view).iter().any(|root| path.starts_with(root)) {
        return ask(summary, Some(OUTSIDE_WORKSPACE.into()));
    }
    if let Some(name) = protected::protected(&path, view) {
        return ask(summary, Some(protected_reason(&name)));
    }
    match view.permission_mode {
        PermissionMode::Manual => Gate::Ask {
            summary,
            reason: None,
            proposed_rule: None,
            proposed_mode: Some(PermissionMode::AcceptEdits),
            proposed_grants: Vec::new(),
            own_browser: false,
        },
        PermissionMode::AcceptEdits | PermissionMode::Auto | PermissionMode::BypassPermissions => Gate::Allow,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use her_tools::LocalEnvironment;
    use serde_json::json;
    use std::sync::Arc;

    fn view(dir: &Path, mode: PermissionMode) -> SessionView {
        SessionView {
            permission_mode: mode,
            config_rules: vec![
                rule(&["git", "push"], RuleDecision::Ask, Some("Confirm before pushing")),
                rule(&["rm", "-rf"], RuleDecision::Deny, None),
                rule(&["cargo", "test"], RuleDecision::Allow, None),
            ],
            session_rules: vec![],
            trusted: false,
            env: Arc::new(LocalEnvironment::new(dir.to_path_buf())),
            data_dir: canonical_lossy(&dir.join("her-home")),
            own_folder: None,
            skill_roots: Arc::from([]),
            memory_dir: None,
            site_grants: vec![],
            browser: Arc::default(),
            desktop: Default::default(),
            auto_permissions: Default::default(),
        }
    }

    fn rule(prefix: &[&str], decision: RuleDecision, reason: Option<&str>) -> CommandRule {
        CommandRule {
            prefix: prefix.iter().map(|w| w.to_string()).collect(),
            decision,
            reason: reason.map(str::to_string),
        }
    }

    fn bash(command: &str) -> ToolCall {
        ToolCall {
            id: "c".into(),
            name: "bash".into(),
            arguments: json!({ "command": command }).into(),
            arguments_error: None,
            provider_data: None,
        }
    }

    fn write(path: &str) -> ToolCall {
        ToolCall {
            id: "c".into(),
            name: "write".into(),
            arguments: json!({ "path": path, "content": "x" }).into(),
            arguments_error: None,
            provider_data: None,
        }
    }

    fn gate(command: &str, view: &SessionView) -> Gate {
        evaluate(&bash(command), ToolKind::Mutating, view)
    }

    /// In PowerShell every deletion asks, whatever the mode and however it is written; file
    /// commands do not run unasked in accept-edits; other commands keep their rules.
    #[test]
    fn powershell_deletions_check_command_position_and_critical_paths() {
        let dir = tempfile::tempdir().unwrap();
        let mut bypass = view(dir.path(), PermissionMode::BypassPermissions);
        bypass.env = Arc::new(LocalEnvironment::new(dir.path().to_path_buf()).with_shell("C:\\Program Files\\PowerShell\\7\\pwsh.exe"));
        let asked = |command: &str, view: &SessionView| match gate(command, view) {
            Gate::Ask { reason, .. } => reason.unwrap_or_default(),
            other => panic!("{command}: {other:?}"),
        };
        // Critical paths and volume/recycle-bin deletions still ask in bypass.
        for command in [
            "Remove-Item -Recurse -Force C:\\",
            "Remove-Item -Recurse -Force C:\\Windows",
            "Remove-Item -Recurse -Force .",
            "cmd /c rd /s /q C:\\tmp",
            "[System.IO.Directory]::Delete('C:\\', $true)",
            "[System.IO.Directory]::Delete('C:\\Users', $true)",
            "Clear-RecycleBin -Force",
            "Format-Volume -DriveLetter D",
        ] {
            assert!(!asked(command, &bypass).is_empty(), "{command}");
        }
        // Non-command-position mentions and non-critical workspace deletions run in bypass.
        for allowed in [
            "Write-Host \"Use rm, del or Remove-Item to clean up\"",
            "git commit -m \"del old code and ri helper\"",
            "Get-ChildItem *.log | Remove-Item",
            "ri build",
            "RM -r out",
            "del /q notes.txt",
            "[System.IO.Directory]::Delete('C:\\Users\\me\\proj\\build', $true)",
            "Get-ChildItem C:\\Users",
            "git status",
        ] {
            assert_eq!(gate(allowed, &bypass), Gate::Allow, "{allowed}");
        }
        // Deny rules still read the words.
        assert!(matches!(gate("rm -rf build", &bypass), Gate::Deny(_)));

        // Non-bypass modes still confirm every PowerShell deletion in command position.
        let mut edits = view(dir.path(), PermissionMode::AcceptEdits);
        edits.env = bypass.env.clone();
        for (command, verb) in [
            ("Remove-Item -Recurse -Force build", "remove-item"),
            ("Get-ChildItem *.log | Remove-Item", "remove-item"),
            ("ri build", "ri"),
            ("del /q notes.txt", "del"),
            ("[System.IO.Directory]::Delete('C:\\Users\\me\\proj\\build', $true)", "Delete()"),
        ] {
            assert!(asked(command, &edits).contains(&format!("`{verb}` deletes")), "{command}");
        }
        assert!(matches!(gate("mkdir docs", &edits), Gate::Ask { .. }), "mkdir is New-Item there");
        let mut bash_edits = view(dir.path(), PermissionMode::AcceptEdits);
        bash_edits.env = Arc::new(LocalEnvironment::new(dir.path().to_path_buf()).with_shell("/bin/bash"));
        assert_eq!(gate("mkdir docs", &bash_edits), Gate::Allow);
    }

    fn doc_call(name: &str, args: serde_json::Value) -> ToolCall {
        ToolCall { id: "c".into(), name: name.into(), arguments: args.into(), arguments_error: None, provider_data: None }
    }

    /// A bot's memory (docs/her-memory.md §6): its own session writes it in every mode, and no
    /// other session's file tools do, full access included. The rest of a bot's directory is
    /// her's data as before.
    #[test]
    fn a_bots_memory_is_written_by_the_bot_alone() {
        let dir = tempfile::tempdir().unwrap();
        let memory = canonical_lossy(&dir.path().join("her-home/bots/b1/memory"));
        let line = memory.join("MEMORY.md").display().to_string();
        let page = memory.join("pages/trip.md").display().to_string();
        let mut own = view(dir.path(), PermissionMode::Manual);
        own.memory_dir = Some(memory.clone());
        for path in [&line, &page] {
            assert_eq!(evaluate(&write(path), ToolKind::Mutating, &own), Gate::Allow, "{path}");
        }
        for mode in PermissionMode::ALL {
            let other = view(dir.path(), mode);
            for path in [&line, &page] {
                assert!(matches!(evaluate(&write(path), ToolKind::Mutating, &other), Gate::Deny(_)), "{mode:?} {path}");
            }
            let mut another = view(dir.path(), mode);
            another.memory_dir = Some(canonical_lossy(&dir.path().join("her-home/bots/b2/memory")));
            assert!(matches!(evaluate(&write(&line), ToolKind::Mutating, &another), Gate::Deny(_)), "another bot's, {mode:?}");
        }
        let settings = dir.path().join("her-home/bots/b1/bot.json").display().to_string();
        assert!(matches!(evaluate(&write(&settings), ToolKind::Mutating, &own), Gate::Ask { .. }));
        assert_eq!(evaluate(&write(&settings), ToolKind::Mutating, &view(dir.path(), PermissionMode::BypassPermissions)), Gate::Allow);
    }

    #[test]
    fn workbook_edits_ask_only_when_file_edits_do() {
        let dir = tempfile::tempdir().unwrap();
        let edit = doc_call("doc_edit", json!({"doc": "model.xlsx", "ops": [{"op": "set_value", "sheet": "S", "cell": "B6", "value": 0.09}], "note": "WACC 9%"}));
        match evaluate(&edit, ToolKind::Mutating, &view(dir.path(), PermissionMode::Manual)) {
            Gate::Ask { summary, proposed_mode, .. } => {
                assert_eq!(summary, "edit model.xlsx (1 change(s)): WACC 9%");
                assert_eq!(proposed_mode, Some(PermissionMode::AcceptEdits));
            }
            other => panic!("{other:?}"),
        }
        assert!(matches!(evaluate(&edit, ToolKind::Mutating, &view(dir.path(), PermissionMode::AcceptEdits)), Gate::Allow));

        let rows = doc_call("doc_edit", json!({"doc": "model.xlsx", "structure": {"kind": "delete_rows", "sheet": "Model", "at": 2, "count": 3}, "base_revision": 1}));
        assert!(matches!(evaluate(&rows, ToolKind::Mutating, &view(dir.path(), PermissionMode::Manual)),
            Gate::Ask { summary, .. } if summary == "edit model.xlsx (delete_rows on Model at 2, count 3)"));

        // Saving is writing the file: inside the workspace like `write`, outside always asked.
        let save = doc_call("doc_save", json!({"doc": "model.xlsx"}));
        assert!(matches!(evaluate(&save, ToolKind::Mutating, &view(dir.path(), PermissionMode::AcceptEdits)), Gate::Allow));
        let outside = doc_call("doc_save", json!({"doc": "/elsewhere/model.xlsx"}));
        assert!(matches!(evaluate(&outside, ToolKind::Mutating, &view(dir.path(), PermissionMode::AcceptEdits)), Gate::Ask { .. }));
        let by_id = doc_call("doc_save", json!({"doc": "3f2a9c0d1e2b4a5c"}));
        assert!(matches!(evaluate(&by_id, ToolKind::Mutating, &view(dir.path(), PermissionMode::AcceptEdits)), Gate::Ask { .. }));
        assert!(matches!(evaluate(&by_id, ToolKind::Mutating, &view(dir.path(), PermissionMode::BypassPermissions)), Gate::Allow));
    }

    #[test]
    fn deck_edits_ask_only_when_file_edits_do_and_saves_like_files() {
        let dir = tempfile::tempdir().unwrap();
        let edit = doc_call("deck_edit", json!({"deck": "/w/a.pptx", "note": "改标题", "edits": [{"op": "replace_text", "slide_id": "s", "shape_id": "t", "find": "Quarterly", "text": "年度"}, {"op": "delete_slide", "slide_id": "s2"}]}));
        match evaluate(&edit, ToolKind::Mutating, &view(dir.path(), PermissionMode::Manual)) {
            Gate::Ask { summary, proposed_mode, .. } => {
                assert_eq!(summary, "edit a.pptx (2 change(s)): 改标题\n- replace \"Quarterly\" with \"年度\"\n- delete a slide");
                assert_eq!(proposed_mode, Some(PermissionMode::AcceptEdits));
            }
            other => panic!("{other:?}"),
        }
        for mode in [PermissionMode::AcceptEdits, PermissionMode::BypassPermissions] {
            assert!(matches!(evaluate(&edit, ToolKind::Mutating, &view(dir.path(), mode)), Gate::Allow));
        }
        // Deferred, through call_tool: judged as itself, not as an unknown change.
        let deferred = doc_call(crate::mcp::tools::CALL_TOOL, json!({"name": "deck_edit", "arguments": {"deck": "a.pptx", "edits": []}}));
        let inner = through_call_tool(&deferred).unwrap();
        assert_eq!(inner.name, "deck_edit");
        assert!(matches!(evaluate(&inner, ToolKind::Mutating, &view(dir.path(), PermissionMode::Manual)), Gate::Ask { .. }));
        assert!(matches!(evaluate(&inner, ToolKind::Mutating, &view(dir.path(), PermissionMode::AcceptEdits)), Gate::Allow));
        let save = doc_call("deck_save", json!({"deck": "a.pptx"}));
        assert!(matches!(evaluate(&save, ToolKind::Mutating, &view(dir.path(), PermissionMode::AcceptEdits)), Gate::Allow));
        assert!(matches!(evaluate(&save, ToolKind::Mutating, &view(dir.path(), PermissionMode::Manual)), Gate::Ask { .. }));
        let outside = doc_call("deck_save", json!({"deck": "/elsewhere/a.pptx"}));
        assert!(matches!(evaluate(&outside, ToolKind::Mutating, &view(dir.path(), PermissionMode::AcceptEdits)), Gate::Ask { .. }));
    }

    #[test]
    fn suggested_docx_edits_never_ask_direct_ones_and_reviews_ask_like_deck_edits() {
        let dir = tempfile::tempdir().unwrap();
        let edits = json!([{"op": "replace_text", "paragraph": "10000002", "find": "百分之十", "replace": "一成"}]);
        let suggest = doc_call("docx_edit", json!({"docx": "/w/a.docx", "edits": edits, "note": "润色"}));
        let explicit = doc_call("docx_edit", json!({"docx": "/w/a.docx", "edits": edits, "mode": "suggest"}));
        let direct = doc_call("docx_edit", json!({"docx": "/w/a.docx", "edits": edits, "mode": "direct", "note": "润色"}));
        let review = doc_call("docx_review", json!({"docx": "/w/a.docx", "action": "accept", "ids": [3]}));
        for mode in [PermissionMode::Manual, PermissionMode::AcceptEdits, PermissionMode::BypassPermissions] {
            assert!(matches!(evaluate(&suggest, ToolKind::Mutating, &view(dir.path(), mode)), Gate::Allow));
            assert!(matches!(evaluate(&explicit, ToolKind::Mutating, &view(dir.path(), mode)), Gate::Allow));
        }
        match evaluate(&direct, ToolKind::Mutating, &view(dir.path(), PermissionMode::Manual)) {
            Gate::Ask { summary, proposed_mode, .. } => {
                assert_eq!(summary, "edit a.docx directly (1 change(s)): 润色\n- replace \"百分之十\" with \"一成\"");
                assert_eq!(proposed_mode, Some(PermissionMode::AcceptEdits));
            }
            other => panic!("{other:?}"),
        }
        match evaluate(&review, ToolKind::Mutating, &view(dir.path(), PermissionMode::Manual)) {
            Gate::Ask { summary, .. } => assert_eq!(summary, "accept 1 tracked change(s) in a.docx"),
            other => panic!("{other:?}"),
        }
        for mode in [PermissionMode::AcceptEdits, PermissionMode::BypassPermissions] {
            assert!(matches!(evaluate(&direct, ToolKind::Mutating, &view(dir.path(), mode)), Gate::Allow));
            assert!(matches!(evaluate(&review, ToolKind::Mutating, &view(dir.path(), mode)), Gate::Allow));
        }
        // Deferred, through call_tool: judged as itself.
        let deferred = doc_call(crate::mcp::tools::CALL_TOOL, json!({"name": "docx_edit", "arguments": {"docx": "a.docx", "edits": []}}));
        assert!(matches!(evaluate(&through_call_tool(&deferred).unwrap(), ToolKind::Mutating, &view(dir.path(), PermissionMode::Manual)), Gate::Allow));
        // Saving as deck_save does.
        let save = doc_call("docx_save", json!({"docx": "a.docx"}));
        assert!(matches!(evaluate(&save, ToolKind::Mutating, &view(dir.path(), PermissionMode::AcceptEdits)), Gate::Allow));
        assert!(matches!(evaluate(&save, ToolKind::Mutating, &view(dir.path(), PermissionMode::Manual)), Gate::Ask { .. }));
        let outside = doc_call("docx_save", json!({"docx": "/elsewhere/a.docx"}));
        assert!(matches!(evaluate(&outside, ToolKind::Mutating, &view(dir.path(), PermissionMode::AcceptEdits)), Gate::Ask { .. }));
    }

    #[test]
    fn a_call_its_host_described_is_judged_by_the_hosts_rule_words() {
        let dir = tempfile::tempdir().unwrap();
        let words = |rule: Option<&[&str]>| ApprovalWords { summary: "Start work in shed".into(), rule: rule.map(|r| r.iter().map(|w| w.to_string()).collect()) };
        let mut manual = view(dir.path(), PermissionMode::Manual);
        match evaluate_described(words(Some(&["mesh", "shed"])), &manual) {
            Gate::Ask { summary, proposed_rule, proposed_mode: None, .. } => {
                assert_eq!(summary, "Start work in shed");
                assert_eq!(proposed_rule, Some(rule(&["mesh", "shed"], RuleDecision::Allow, None)));
            }
            other => panic!("{other:?}"),
        }
        // Kept for the session, the rule lets that call run; other words still ask, and so does
        // a call the host gives no rule for.
        manual.session_rules.push(rule(&["mesh", "shed"], RuleDecision::Allow, None));
        assert_eq!(evaluate_described(words(Some(&["mesh", "shed"])), &manual), Gate::Allow);
        assert_eq!(proposal(evaluate_described(words(Some(&["mesh", "attic"])), &manual)).as_deref(), Some("mesh attic"));
        assert_eq!(proposal(evaluate_described(words(None), &manual)), None);
        // A deny rule wins over an allow rule.
        manual.config_rules.push(rule(&["mesh"], RuleDecision::Deny, Some("Not from here")));
        assert_eq!(evaluate_described(words(Some(&["mesh", "shed"])), &manual), Gate::Deny("The tool is blocked by the rule `mesh`: Not from here".into()));
    }

    /// The reason of an `Ask` that offers nothing for the rest of the session.
    fn one_time_reason(gate: Gate) -> String {
        match gate {
            Gate::Ask {
                reason: Some(reason),
                proposed_rule: None,
                proposed_mode: None,
                ..
            } => reason,
            other => panic!("expected a one-time question, got {other:?}"),
        }
    }

    fn proposal(gate: Gate) -> Option<String> {
        match gate {
            Gate::Ask { proposed_rule, .. } => proposed_rule.map(|rule| rule.prefix.join(" ")),
            other => panic!("expected a question, got {other:?}"),
        }
    }

    fn is_deny(gate: &Gate) -> bool {
        matches!(gate, Gate::Deny(_))
    }

    /// A workspace `a/proj` inside a temporary directory, so that `..` and `../..` stay inside
    /// it too: the temporary directory itself may sit right under a top-level one, as in `/tmp`.
    fn workspace() -> (tempfile::TempDir, PathBuf) {
        let dir = tempfile::tempdir().unwrap();
        let workspace = dir.path().join("a").join("proj");
        std::fs::create_dir_all(&workspace).unwrap();
        (dir, workspace)
    }

    #[test]
    fn manual_mode_commands() {
        let dir = tempfile::tempdir().unwrap();
        let manual = view(dir.path(), PermissionMode::Manual);
        assert_eq!(gate("ls -la", &manual), Gate::Allow);
        assert_eq!(gate("cargo test --all", &manual), Gate::Allow);
        assert_eq!(gate("cd src && cargo test", &manual), Gate::Allow, "cd changes nothing by itself");
        assert_eq!(proposal(gate("npm install", &manual)).as_deref(), Some("npm install"));
        assert_eq!(proposal(gate("ls > out.txt", &manual)), None);
        assert!(matches!(gate("mkdir src/new", &manual), Gate::Ask { .. }));
        assert!(is_deny(&gate("cd x && rm -rf /", &manual)));
        assert!(is_deny(&gate("echo $(rm -rf /)", &manual)));
        assert_eq!(one_time_reason(gate("git push origin main", &manual)), "Confirm before pushing");

        let mut session_allowed = view(dir.path(), PermissionMode::Manual);
        session_allowed
            .session_rules
            .push(rules::propose_rule(&["npm".into(), "install".into()]).unwrap());
        session_allowed.session_rules.push(rule(&["cp"], RuleDecision::Allow, None));
        assert_eq!(gate("npm install left-pad", &session_allowed), Gate::Allow);
        assert_eq!(gate("cp a.txt b.txt", &session_allowed), Gate::Allow);
        assert!(one_time_reason(gate("cp hook .git/hooks/pre-commit", &session_allowed)).contains(".git"));
        assert!(one_time_reason(gate("cp x ~/.bashrc", &session_allowed)).contains(".bashrc"));
        assert!(one_time_reason(gate("cd .git && cp x hooks/pre-commit", &session_allowed)).contains(".git"));
        assert!(one_time_reason(gate("cd - && cp x .bashrc", &session_allowed)).contains(".bashrc"));
        assert!(one_time_reason(gate("cd - && cp x /etc/.profile", &session_allowed)).contains(".profile"));
        assert!(one_time_reason(gate("cp --target=.npmrc x", &session_allowed)).contains(".npmrc"));
    }

    #[test]
    fn rules_see_every_command_the_line_runs() {
        let dir = tempfile::tempdir().unwrap();
        let mut bypass = view(dir.path(), PermissionMode::BypassPermissions);
        bypass.config_rules.push(rule(&["curl"], RuleDecision::Deny, Some("No network")));
        for denied in [
            "sudo rm -rf build",
            "/bin/rm -rf build",
            "env A=1 rm -rf build",
            "bash -c 'rm -rf build'",
            "sh -c \"cd x && rm -rf $Y\"",
            "eval rm -rf build",
            "trap 'rm -rf build' EXIT",
            "find . -name x -exec rm -rf {} +",
            "ls | xargs rm -rf",
            "/usr/bin/curl https://example.com",
            "timeout 5 curl x",
        ] {
            assert!(is_deny(&gate(denied, &bypass)), "{denied}");
        }
        for asked in [
            "/usr/bin/git push",
            "git -C .. push --force",
            "git --no-pager -c a=b push",
            "bash -lc 'git push'",
            "sudo git push",
            "cd sub; git push",
        ] {
            assert_eq!(one_time_reason(gate(asked, &bypass)), "Confirm before pushing", "{asked}");
        }
        // Allow rules match the words as written only.
        let manual = view(dir.path(), PermissionMode::Manual);
        assert!(matches!(gate("sudo cargo test", &manual), Gate::Ask { .. }));
        assert!(matches!(gate("/usr/bin/cargo test", &manual), Gate::Ask { .. }));
        assert!(matches!(gate("bash -c 'cargo test'", &manual), Gate::Ask { .. }));
    }

    #[test]
    fn accept_edits_runs_file_commands_in_the_workspace() {
        let (_dir, workspace) = workspace();
        std::fs::create_dir(workspace.join("src")).unwrap();
        let edits = view(&workspace, PermissionMode::AcceptEdits);
        assert_eq!(gate("mkdir -p src/new && touch src/new/a.rs", &edits), Gate::Allow);
        assert_eq!(gate("cp -r src backup && mv backup old", &edits), Gate::Allow);
        assert_eq!(gate("cd src && mkdir new && cd new && touch a.rs", &edits), Gate::Allow);
        assert!(one_time_reason(gate("mkdir /tmp/her-elsewhere", &edits)).contains("outside"));
        assert!(one_time_reason(gate("cp -r src ../copy", &edits)).contains("outside"));
        assert!(one_time_reason(gate("cd .. && mkdir x", &edits)).contains("outside"));
        assert!(one_time_reason(gate("cd src && mkdir ../../x", &edits)).contains("outside"));
        assert!(one_time_reason(gate("mkdir .git/hooks", &edits)).contains(".git"));
        assert!(one_time_reason(gate("touch .envrc", &edits)).contains(".envrc"));
        assert!(one_time_reason(gate("mkdir -p .aws && touch .aws/config", &edits)).contains(".aws"));
        assert!(matches!(gate("mv src .", &edits), Gate::Ask { reason: None, .. }), "the root itself");
        assert!(matches!(gate("cd src && mv x ..", &edits), Gate::Ask { reason: None, .. }), "the root from src");
        assert!(matches!(gate("touch *.rs", &edits), Gate::Ask { reason: None, .. }));
        assert!(matches!(gate("mkdir -m 700 x", &edits), Gate::Ask { reason: None, .. }));
        assert!(matches!(gate("cd $X && touch a", &edits), Gate::Ask { reason: None, .. }));
        assert!(matches!(gate("npm install", &edits), Gate::Ask { .. }));
    }

    #[cfg(unix)]
    #[test]
    fn accept_edits_does_not_copy_into_hard_links() {
        let (dir, workspace) = workspace();
        let outside = dir.path().join("outside.txt");
        std::fs::write(&outside, "keep").unwrap();
        std::fs::hard_link(&outside, workspace.join("linked.txt")).unwrap();
        std::fs::create_dir(workspace.join("dest")).unwrap();
        std::fs::hard_link(&outside, workspace.join("dest/new.txt")).unwrap();
        std::fs::write(workspace.join("new.txt"), "x").unwrap();
        std::fs::write(workspace.join("plain.txt"), "x").unwrap();
        let edits = view(&workspace, PermissionMode::AcceptEdits);
        assert!(one_time_reason(gate("cp new.txt linked.txt", &edits)).contains("hard links"));
        assert!(one_time_reason(gate("cp new.txt dest", &edits)).contains("hard links"));
        assert_eq!(gate("cp new.txt plain.txt", &edits), Gate::Allow);
        assert_eq!(gate("cp new.txt fresh.txt", &edits), Gate::Allow);
        assert_eq!(gate("mv new.txt linked.txt", &edits), Gate::Allow, "mv replaces the name");
    }

    #[test]
    fn bypass_stops_only_for_rules_and_critical_deletions() {
        let (dir, workspace) = workspace();
        let bypass = view(&workspace, PermissionMode::BypassPermissions);
        for allowed in [
            "npm install",
            "rm -r build",
            "rm -f *.o",
            "rm -r build/*",
            "cd build && rm -r *",
            "find . -name '*.pyc' -delete",
            "find . -type d -empty -delete",
            "find . -type d -exec rmdir {} +",
            "find /tmp -name '*.tmp' -delete",
            "find build -delete",
            "echo hi > .git/description",
            "cd /tmp && rm -r her-scratch",
            "rm -r \"$TARGET\"",
            "for f in *.tmp; do rm -f \"$f\"; done",
            "rm -r \"$BUILD_DIR/dist\"",
            "rm -r \"/tmp/${SUBDIR:?}\"",
            "rm -r \"${BUILD_DIR:-build}/\"",
            "BUILD_DIR=/tmp/her-build && rm -r \"$BUILD_DIR/\"",
            "cd \"$PKG\" && rm -r dist",
            "cd /tmp && rm -r proj 2>&1",
            "find . -name '*.pyc' | xargs rm -f",
            "rm -r /scratch-container-temp",
        ] {
            assert_eq!(gate(allowed, &bypass), Gate::Allow, "{allowed}");
        }
        assert!(is_deny(&gate("rm -rf build", &bypass)), "deny rules apply in every mode");
        assert_eq!(one_time_reason(gate("git push", &bypass)), "Confirm before pushing");

        let critical = |command: &str| one_time_reason(gate(command, &bypass));
        assert!(critical("rm -r /").contains("file system root"));
        assert!(critical("rm -r /usr").contains("top-level"));
        assert!(critical("rm -r /*").contains("file system root"));
        assert!(critical("sudo rm -r ~").contains("home directory"));
        assert!(critical("rm -r ~/*").contains("home directory"));
        assert!(critical("rm -r .").contains("workspace"));
        assert!(critical("rm -r *").contains("workspace"));
        assert!(critical("rm -r ..").contains("workspace"));
        // As a shell takes it: a backslash there escapes what follows.
        assert!(critical(&format!("rmdir {}", dir.path().display().to_string().replace('\\', "/"))).contains("workspace"));
        assert!(critical("bash -c 'rm -r ../..'").contains("workspace"));
        // Empty-collapse catches unguarded dynamic paths that collapse to `/`, `/tmp`, `~` or `.`.
        assert!(critical("rm -r \"$UNSET/\"").contains("file system root"));
        assert!(critical("rm -r \"/tmp/$UNSET\"").contains("top-level"));
        assert!(critical("rm -r \"./$UNSET\"").contains("workspace"));
        assert!(critical("rm -r \"~/$UNSET\"").contains("home directory"));
        assert!(critical("rm -r \"$HOME\"").contains("cannot be checked"));
        assert!(critical("rm -r \"$PWD\"").contains("cannot be checked"));
        assert!(critical("DIR=/ && rm -r \"$DIR\"").contains("file system root"));
        assert_eq!(critical("rm -r `pwd`"), "Deleting `…` cannot be checked before the command runs.");
        // Following cd and its relatives.
        assert!(critical("cd .. && rm -r proj").contains("workspace"));
        assert!(critical("cd build; rm -r *").contains("workspace"), "if the cd fails, * is the workspace");
        assert!(critical("cd build || rm -r *").contains("workspace"));
        assert!(critical("cd ..; rmdir proj").contains("workspace"));
        assert!(critical("(cd .. && rm -r proj)").contains("workspace"));
        assert!(critical("pushd .. && rm -r proj").contains("workspace"));
        assert!(critical("env -C .. rm -r proj").contains("workspace"));
        assert!(critical("sh -c 'cd .. && rm -r proj'").contains("workspace"));
        assert!(critical("cd && rm -r *").contains("home directory"));
        assert!(critical("cd - && rm -r proj").contains("cannot be checked"));
        assert!(critical("cd - && rm -r *").contains("cannot be checked"));
        // Scripts and find.
        assert!(critical("trap 'rm -r ..' EXIT").contains("workspace"));
        assert!(critical("eval 'rm -r ..'").contains("workspace"));
        assert!(critical("find . -delete").contains("everything in `.`"));
        assert!(critical("find ~ -type f -exec rm {} +").contains("home directory"));
        assert!(critical("find . ! -name keep -delete").contains("workspace"));
        assert!(critical("find / -name '*.tmp' -delete").contains("file system root"));
        assert!(critical("find /etc -name '*.conf' -delete").contains("system directory"));
        assert!(critical("find \"/$UNSET\" -name '*.tmp' -delete").contains("file system root"));
        // Non-bypass modes still confirm dynamic and xargs deletions.
        let mut manual = view(&workspace, PermissionMode::Manual);
        assert!(one_time_reason(gate("ls | xargs rm -r", &manual)).contains("xargs"));
        assert!(one_time_reason(gate("rm -r \"$TARGET\"", &manual)).contains("cannot be checked"));
        manual.session_rules.push(rule(&["rm"], RuleDecision::Allow, None));
        assert_eq!(gate("rm -r build", &manual), Gate::Allow);
        assert!(one_time_reason(gate("rm -r ~", &manual)).contains("home directory"));
        assert!(one_time_reason(gate("cd .. && rm -r proj", &manual)).contains("workspace"));
    }

    #[test]
    fn deeply_nested_scripts_ask_in_every_mode() {
        let dir = tempfile::tempdir().unwrap();
        let mut command = "echo hi".to_string();
        for _ in 0..9 {
            command = format!("eval '{}'", command.replace('\'', r"'\''"));
        }
        for mode in PermissionMode::ALL {
            assert_eq!(one_time_reason(gate(&command, &view(dir.path(), mode))), TOO_DEEP, "{mode}");
        }
    }

    #[test]
    fn always_allow_is_narrow_and_covers_the_whole_command() {
        let dir = tempfile::tempdir().unwrap();
        let manual = view(dir.path(), PermissionMode::Manual);
        let offered = |command: &str| proposal(gate(command, &manual));
        assert_eq!(offered("npm run build").as_deref(), Some("npm run build"));
        assert_eq!(offered("python3 -m pytest -x").as_deref(), Some("python3 -m pytest"));
        assert_eq!(offered("cd web && npm install").as_deref(), Some("npm install"));
        assert_eq!(offered("npm install && cargo test").as_deref(), Some("npm install"));
        assert_eq!(offered("npm install && npm install x").as_deref(), Some("npm install"));
        // One rule cannot cover two different commands.
        assert_eq!(offered("npm install && make"), None);
        // Rules that would allow any code are never offered.
        for broad in [
            "python3 -c 'print(1)'",
            "bash -lc 'make'",
            "node -e 'x'",
            "npm run",
            "sudo make install",
            "env FOO=1 make",
            "git -c core.pager=less log",
            "xargs touch",
            "find . -newer x -exec touch {} +",
        ] {
            assert_eq!(offered(broad), None, "{broad}");
        }
    }

    #[cfg(unix)]
    #[test]
    fn file_changes() {
        let dir = tempfile::tempdir().unwrap();
        let manual = view(dir.path(), PermissionMode::Manual);
        match evaluate(&write("src/a.rs"), ToolKind::Mutating, &manual) {
            Gate::Ask {
                reason: None,
                proposed_mode: Some(PermissionMode::AcceptEdits),
                ..
            } => {}
            other => panic!("unexpected {other:?}"),
        }
        let edits = view(dir.path(), PermissionMode::AcceptEdits);
        assert_eq!(evaluate(&write("src/a.rs"), ToolKind::Mutating, &edits), Gate::Allow);
        let outside = one_time_reason(evaluate(&write("/etc/hosts"), ToolKind::Mutating, &edits));
        assert!(outside.contains("outside the workspace"));
        assert!(one_time_reason(evaluate(&write("../escape.txt"), ToolKind::Mutating, &edits)).contains("outside"));
        for protected in [
            ".git/hooks/pre-commit",
            ".vscode/settings.json",
            "web/.npmrc",
            ".mcp.json",
            ".aws/config",
            ".ssh/authorized_keys",
            ".kube/config",
            ".agents/skills/x.md",
            "her-home/config.toml",
        ] {
            let reason = one_time_reason(evaluate(&write(protected), ToolKind::Mutating, &edits));
            assert!(reason.contains("protected"), "{protected}: {reason}");
        }
        // A write through a dangling link creates its target, so the target is what is checked.
        let (_root, workspace) = workspace();
        let edits = view(&workspace, PermissionMode::AcceptEdits);
        std::fs::create_dir_all(workspace.join(".git/hooks")).unwrap();
        std::os::unix::fs::symlink("../outside/new.txt", workspace.join("escape")).unwrap();
        std::os::unix::fs::symlink(".git/hooks/pre-commit", workspace.join("hook")).unwrap();
        std::os::unix::fs::symlink("hook", workspace.join("chain")).unwrap();
        std::os::unix::fs::symlink("docs/new.md", workspace.join("inside")).unwrap();
        assert!(one_time_reason(evaluate(&write("escape"), ToolKind::Mutating, &edits)).contains("outside"));
        assert!(one_time_reason(evaluate(&write("hook"), ToolKind::Mutating, &edits)).contains("protected"));
        assert!(one_time_reason(evaluate(&write("chain"), ToolKind::Mutating, &edits)).contains("protected"));
        assert_eq!(evaluate(&write("inside"), ToolKind::Mutating, &edits), Gate::Allow);

        let bypass = view(dir.path(), PermissionMode::BypassPermissions);
        assert_eq!(evaluate(&write("/etc/hosts"), ToolKind::Mutating, &bypass), Gate::Allow);
        assert_eq!(evaluate(&write(".git/config"), ToolKind::Mutating, &bypass), Gate::Allow);
        let read = ToolCall {
            id: "c".into(),
            name: "read".into(),
            arguments: json!({"path": "/etc/hosts"}).into(),
            arguments_error: None,
            provider_data: None,
        };
        assert_eq!(evaluate(&read, ToolKind::ReadOnly, &manual), Gate::Allow);
    }

    #[test]
    fn emptied_directories() {
        assert_eq!(emptied_directory("*").as_deref(), Some("."));
        assert_eq!(emptied_directory("/*").as_deref(), Some("/"));
        assert_eq!(emptied_directory("/*/*").as_deref(), Some("/"));
        assert_eq!(emptied_directory("~/*").as_deref(), Some("~"));
        assert_eq!(emptied_directory("build/.*").as_deref(), Some("build"));
        assert_eq!(emptied_directory("*/").as_deref(), Some("."));
        assert_eq!(emptied_directory("*.o"), None);
        assert_eq!(emptied_directory("build"), None);
        assert_eq!(emptied_directory("/"), None);
    }

    #[test]
    fn redirections_and_benign_assignments_in_accept_edits_and_manual() {
        let (_dir, workspace) = workspace();
        std::fs::create_dir(workspace.join("src")).unwrap();
        let manual = view(&workspace, PermissionMode::Manual);
        assert_eq!(gate("RUST_BACKTRACE=1 cargo test 2>&1", &manual), Gate::Allow);
        assert_eq!(gate("ls 2>/dev/null", &manual), Gate::Allow);
        assert!(matches!(gate("LD_PRELOAD=/tmp/x.so cargo test", &manual), Gate::Ask { proposed_rule: None, .. }));
        assert_eq!(proposal(gate("ls > src/out.txt", &manual)), None, "manual still asks before writing");

        let edits = view(&workspace, PermissionMode::AcceptEdits);
        assert_eq!(gate("echo hi > src/out.txt", &edits), Gate::Allow);
        assert!(matches!(
            gate("echo hi > .git/hooks/pre-commit", &edits),
            Gate::Ask { .. }
        ));
        assert!(matches!(
            gate("echo hi > /tmp/her-out.txt", &edits),
            Gate::Ask { .. }
        ));
    }

    #[test]
    fn auto_mode_sandbox_and_escalation_invariants() {
        let (_dir, workspace) = workspace();
        #[cfg(unix)]
        let outside = PathBuf::from("/opt/her-outside-test-sandbox");
        #[cfg(windows)]
        let outside = PathBuf::from(r"C:\her-outside-test-sandbox");
        std::fs::create_dir_all(workspace.join("src")).unwrap();
        std::fs::create_dir_all(workspace.join("build")).unwrap();
        let mut auto = view(&workspace, PermissionMode::Auto);
        auto.config_rules.retain(|r| r.prefix != ["rm", "-rf"]);

        for allowed in [
            "cargo check --workspace 2>&1",
            "RUST_BACKTRACE=1 cargo test",
            "git status",
            "git add src && git commit -m 'fix'",
            "npm run typecheck",
            "python3 -m pytest",
            "mkdir -p build/out && rm -rf build/out",
            "find . -name '*.pyc' -delete",
            "echo ok > src/generated.rs",
            "DIR=build && cargo build",
        ] {
            assert_eq!(gate(allowed, &auto), Gate::Allow, "{allowed}");
        }
        if her_tools::sandbox::is_supported() {
            assert_eq!(gate("python3 repro.py", &auto), Gate::Allow);
            assert_eq!(gate("rm -rf /tmp/her-scratch", &auto), Gate::Allow);
            assert_eq!(gate("find . -name '*.tmp' | xargs rm -f", &auto), Gate::Allow);
            assert!(!runs_unsandboxed_in_auto(&bash("python3 repro.py"), &auto));
            assert!(runs_unsandboxed_in_auto(&bash("git add src && git commit -m 'fix'"), &auto));
            assert!(!runs_unsandboxed_in_auto(&bash("python3 sneaky.py && git commit -m 'fix'"), &auto));
            assert!(!runs_unsandboxed_in_auto(&bash("git fetch origin"), &auto), "network is off by default");
            auto.auto_permissions.network = true;
            assert!(runs_unsandboxed_in_auto(&bash("git fetch origin"), &auto));
            auto.auto_permissions.network = false;
        }
        assert_eq!(evaluate(&write("src/lib.rs"), ToolKind::Mutating, &auto), Gate::Allow);

        let out_file = outside.join("leak.txt").display().to_string();
        for must_ask in [
            "sudo apt-get update".to_string(),
            "doas ls".to_string(),
            "rm -r /".to_string(),
            "rm -r \"$UNSET/\"".to_string(),
            "git push origin main".to_string(),
            "echo x > .claude/settings.json".to_string(),
            "rm -rf .git/hooks".to_string(),
            format!("echo x > '{out_file}'"),
            format!("rm -rf '{}'", outside.display()),
        ] {
            assert!(
                matches!(gate(&must_ask, &auto), Gate::Ask { .. }),
                "{must_ask}: expected Ask"
            );
        }
        for protected_file in [".git/config", ".her/config.toml", ".ssh/config", ".bashrc"] {
            assert!(
                matches!(evaluate(&write(protected_file), ToolKind::Mutating, &auto), Gate::Ask { .. }),
                "{protected_file}"
            );
        }
        assert!(matches!(evaluate(&write(&out_file), ToolKind::Mutating, &auto), Gate::Ask { .. }));

        let escalated = ToolCall {
            id: "e1".into(),
            name: "bash".into(),
            arguments: json!({
                "command": "npm install zod",
                "escalate": true,
                "justification": "Install zod from npm registry"
            })
            .into(),
            arguments_error: None,
            provider_data: None,
        };
        if !her_tools::sandbox::is_supported() {
            // No OS sandbox (Windows, a Linux without one): auto mode runs nothing unsandboxed on a rule, so an
            // escalation asks every time, with its justification and no rule to keep.
            auto.session_rules.push(rule(&["npm", "install"], RuleDecision::Allow, None));
            match evaluate(&escalated, ToolKind::Mutating, &auto) {
                Gate::Ask { reason, proposed_rule, .. } => {
                    assert_eq!(reason.as_deref(), Some("Install zod from npm registry"));
                    assert_eq!(proposed_rule, None);
                }
                other => panic!("expected Ask for escalated call, got {other:?}"),
            }
            return;
        }
        match evaluate(&escalated, ToolKind::Mutating, &auto) {
            Gate::Ask { reason, proposed_rule, .. } => {
                assert_eq!(reason.as_deref(), Some("Install zod from npm registry"));
                assert_eq!(proposed_rule.unwrap().prefix, ["npm", "install"]);
            }
            other => panic!("expected Ask for escalated call, got {other:?}"),
        }
        auto.session_rules.push(rule(&["npm", "install"], RuleDecision::Allow, None));
        assert_eq!(evaluate(&escalated, ToolKind::Mutating, &auto), Gate::Allow);
        assert!(runs_unsandboxed_in_auto(&escalated, &auto));
    }
}
