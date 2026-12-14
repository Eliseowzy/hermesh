//! `search_conversations`: a bot looks up what was said in its other conversations, with its
//! owner and in the places on chat channels it is in (docs/her-channels.md §6.4). Her keeps one
//! memory; what was said in one place reaches another only when she looks it up.

use async_trait::async_trait;
use her_llm::AssistantContent;
use her_llm::Message;
use her_tools::Tool;
use her_tools::ToolCtx;
use her_tools::ToolError;
use her_tools::ToolKind;
use her_tools::ToolOutput;
use her_tools::Typed;
use her_tools::TypedTool;
use schemars::JsonSchema;
use serde::Deserialize;
use std::io::BufRead;
use std::path::Path;
use std::path::PathBuf;
use std::sync::Arc;

use crate::bot::SEND_TO_USER;
use crate::store::Entry;
use crate::store::EntryKind;
use crate::store::JsonlStore;
use crate::store::SessionHeader;

pub const SEARCH_CONVERSATIONS: &str = "search_conversations";

/// The most matches one search gives.
const MAX_MATCHES: usize = 30;
/// How much of a matching message is shown, in characters.
const SNIPPET: usize = 240;

/// What a bot's session searches: the logs of its bot, besides its own.
pub(crate) struct LookupLink {
    pub(crate) sessions: PathBuf,
    pub(crate) bot: String,
    pub(crate) session: String,
}

pub(crate) fn tool() -> Arc<dyn Tool> {
    Arc::new(Typed::new(SearchConversations))
}

struct SearchConversations;

#[derive(Debug, Deserialize, JsonSchema)]
pub(crate) struct SearchArgs {
    /// Words the message has, all of them, in any case: a name, a project, a phrase. Separate words with spaces.
    query: String,
    /// The most matches to give, newest first; 10 when left out, at most 30.
    #[serde(default)]
    limit: Option<usize>,
}

#[async_trait]
impl TypedTool for SearchConversations {
    type Args = SearchArgs;
    const NAME: &'static str = SEARCH_CONVERSATIONS;
    const DESCRIPTION: &'static str = "Search your other conversations for messages that contain all the given words: those with \
        your owner, and those in the chat groups and direct chats you are in. Use it before you answer about something said, \
        asked or decided elsewhere, instead of guessing or saying you don't know. Each match says where and when it was said \
        and who said it, newest first. What you find was said somewhere else: in a place other people see, pass on only what \
        your owner has made known there.";

    fn kind(&self) -> ToolKind {
        ToolKind::ReadOnly
    }

    async fn run(&self, args: SearchArgs, ctx: ToolCtx) -> Result<ToolOutput, ToolError> {
        let link = ctx
            .session_state
            .get::<LookupLink>()
            .ok_or_else(|| ToolError::Failed("searching conversations is not available in this session".into()))?;
        let terms: Vec<String> = args.query.split_whitespace().map(str::to_lowercase).collect();
        if terms.is_empty() {
            return Err(ToolError::InvalidArgs("query needs at least one word".into()));
        }
        let limit = args.limit.unwrap_or(10).clamp(1, MAX_MATCHES);
        let (sessions, bot, session) = (link.sessions.clone(), link.bot.clone(), link.session.clone());
        let found = tokio::task::spawn_blocking(move || search(&sessions, &bot, &session, &terms, limit))
            .await
            .map_err(|e| ToolError::Failed(e.to_string()))?;
        Ok(ToolOutput::text(render(&args.query, &found)))
    }
}

/// One message found.
#[derive(Debug, PartialEq)]
pub(crate) struct Found {
    pub(crate) place: String,
    pub(crate) ts: i64,
    pub(crate) by: &'static str,
    pub(crate) text: String,
}

/// The bot's messages that have every term, newest first; the session searching is left out.
pub(crate) fn search(sessions: &Path, bot: &str, this: &str, terms: &[String], limit: usize) -> Vec<Found> {
    let mut found = Vec::new();
    for path in JsonlStore::new(sessions).logs().into_iter().rev() {
        let Some(header) = header(&path) else { continue };
        let Some(owner) = header.bot.as_ref() else { continue };
        if owner.id != bot || header.agent.is_some() || header.id == this {
            continue;
        }
        let Ok(text) = std::fs::read_to_string(&path) else { continue };
        let mut title = None;
        let mut hits = Vec::new();
        for line in text.lines().skip(1) {
            let Ok(entry) = serde_json::from_str::<Entry>(line) else { continue };
            match entry.kind {
                EntryKind::Title { title: t, .. } => title = Some(t),
                EntryKind::Message { message, .. } => {
                    for (by, said) in words(&message) {
                        let lower = said.to_lowercase();
                        if terms.iter().all(|t| lower.contains(t.as_str())) {
                            hits.push((entry.ts, by, snippet(&said, &terms[0])));
                        }
                    }
                }
                _ => {}
            }
        }
        let place = match (&owner.place, &title) {
            (Some(place), _) => place.label.clone(),
            (None, Some(title)) => format!("your conversation with your owner, \u{201c}{title}\u{201d}"),
            (None, None) => "your conversation with your owner".to_string(),
        };
        found.extend(hits.into_iter().map(|(ts, by, text)| Found { place: place.clone(), ts, by, text }));
    }
    found.sort_by_key(|f| std::cmp::Reverse(f.ts));
    found.truncate(limit);
    found
}

fn header(path: &Path) -> Option<SessionHeader> {
    let mut line = String::new();
    std::io::BufReader::new(std::fs::File::open(path).ok()?).read_line(&mut line).ok()?;
    serde_json::from_str(&line).ok()
}

/// What a message says, and who said it: the user's words, and what the bot sent them.
fn words(message: &Message) -> Vec<(&'static str, String)> {
    match message {
        Message::User(user) => vec![("message", user.text_content())],
        Message::Assistant(reply) => reply
            .content
            .iter()
            .filter_map(|part| match part {
                AssistantContent::ToolCall(call) if call.name == SEND_TO_USER => {
                    let args: serde_json::Value = serde_json::from_str(call.arguments.as_str()).ok()?;
                    Some(("you", args.get("text")?.as_str()?.to_string()))
                }
                _ => None,
            })
            .collect(),
        Message::ToolResult(_) => Vec::new(),
    }
}

/// Up to [`SNIPPET`] characters of `text` around the first place `term` is.
fn snippet(text: &str, term: &str) -> String {
    let chars: Vec<char> = text.chars().collect();
    if chars.len() <= SNIPPET {
        return text.trim().to_string();
    }
    let lower: Vec<char> = text.to_lowercase().chars().collect();
    let term: Vec<char> = term.chars().collect();
    let at = if lower.len() == chars.len() {
        lower.windows(term.len().max(1)).position(|w| w == term.as_slice()).unwrap_or(0)
    } else {
        0
    };
    let start = at.saturating_sub(SNIPPET / 3).min(chars.len() - SNIPPET);
    let end = start + SNIPPET;
    let mut out: String = chars[start..end].iter().collect();
    out = out.trim().to_string();
    if start > 0 {
        out.insert(0, '…');
    }
    if end < chars.len() {
        out.push('…');
    }
    out
}

fn render(query: &str, found: &[Found]) -> String {
    if found.is_empty() {
        return format!("No message in your other conversations has all of: {query}");
    }
    let mut out = format!("{} matching messages, newest first:\n", found.len());
    for f in found {
        let when = chrono::DateTime::from_timestamp_millis(f.ts)
            .map(|t| t.with_timezone(&chrono::Local).format("%Y-%m-%d %H:%M").to_string())
            .unwrap_or_default();
        let by = if f.by == "you" { "you said" } else { "said to you" };
        out.push_str(&format!("\n— {} · {when} · {by}:\n{}\n", f.place, f.text));
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::store::BotRef;
    use her_llm::UserMessage;

    fn log(dir: &Path, name: &str, header: &SessionHeader, entries: &[serde_json::Value]) {
        let day = dir.join("2026/12/13");
        std::fs::create_dir_all(&day).expect("dir");
        let mut text = serde_json::to_string(header).expect("header") + "\n";
        for e in entries {
            text.push_str(&(serde_json::to_string(e).expect("entry") + "\n"));
        }
        std::fs::write(day.join(name), text).expect("write");
    }

    fn bot_header(id: &str, bot: &str, place: Option<&str>) -> SessionHeader {
        let mut h = SessionHeader::new(id.into(), "/".into());
        h.bot = Some(BotRef {
            id: bot.into(),
            name: "Her".into(),
            place: place.map(|label| crate::bot::Place { label: label.into(), note: "note".into(), scopes: Vec::new() }),
        });
        h
    }

    fn user(ts: i64, text: &str) -> serde_json::Value {
        let message = Message::from(UserMessage { content: vec![her_llm::UserContent::Text { text: text.into() }], ts });
        serde_json::json!({"id": format!("e{ts}"), "parent": null, "ts": ts, "type": "message", "message": message})
    }

    fn sent(ts: i64, text: &str) -> serde_json::Value {
        serde_json::json!({"id": format!("e{ts}"), "parent": null, "ts": ts, "type": "message", "message": {
            "role": "assistant", "provider": "p", "api": "a", "model": "m", "stop_reason": "tool_use", "ts": ts,
            "content": [{"type": "tool_call", "id": "c", "name": "send_to_user", "arguments": {"text": text}}],
        }})
    }

    #[test]
    fn finds_the_bots_messages_elsewhere_newest_first() {
        let dir = tempfile::tempdir().expect("dir");
        let s = dir.path();
        log(s, "20261213T090000-main.jsonl", &bot_header("main", "b1", None), &[
            user(1_000, "周五发版的事你记一下"),
            sent(2_000, "好的，周五发版，我记下了"),
        ]);
        log(s, "20261213T100000-g.jsonl", &bot_header("g", "b1", Some("飞书群「前端组」")), &[
            user(3_000, "[飞书群「前端组」· 来自 小周 · 消息号 m1]\n周五发版谁值班？"),
        ]);
        log(s, "20261213T110000-other.jsonl", &bot_header("other", "b2", None), &[user(4_000, "周五发版")]);
        log(s, "20261213T120000-here.jsonl", &bot_header("here", "b1", Some("飞书单聊")), &[user(5_000, "周五发版")]);

        let found = search(s, "b1", "here", &["发版".into(), "周五".into()], 10);
        let places: Vec<_> = found.iter().map(|f| (f.place.as_str(), f.by, f.ts)).collect();
        assert_eq!(places, vec![
            ("飞书群「前端组」", "message", 3_000),
            ("your conversation with your owner", "you", 2_000),
            ("your conversation with your owner", "message", 1_000),
        ]);
        assert_eq!(search(s, "b1", "here", &["值班".into()], 10).len(), 1);
        assert!(search(s, "b1", "here", &["没有的词".into()], 10).is_empty());
        assert_eq!(search(s, "b1", "here", &["发版".into()], 2).len(), 2);
    }

    #[test]
    fn a_long_message_is_cut_around_the_word() {
        let text = format!("{}关键词{}", "前".repeat(500), "后".repeat(500));
        let cut = snippet(&text, "关键词");
        assert!(cut.contains("关键词") && cut.starts_with('…') && cut.ends_with('…'), "{cut}");
        assert!(cut.chars().count() <= SNIPPET + 2);
    }
}
