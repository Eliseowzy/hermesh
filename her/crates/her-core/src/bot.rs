//! Bots (bot-design): a bot is a name, an avatar and one session. Its session has one tool
//! of its own, `send_to_user`, the only way what it writes reaches the user: words, files and
//! images, a question with answers to tap (§3.12), or a secure card a tool prepared
//! (docs/her-secure-cards.md §2.1).

use async_trait::async_trait;
use her_llm::Message;
use her_llm::ToolCall;
use her_protocol::AgentStatus;
use her_protocol::card::Card;
use her_tools::Environment;
use her_tools::Tool;
use her_tools::ToolCategory;
use her_tools::ToolCtx;
use her_tools::ToolDescription;
use her_tools::ToolError;
use her_tools::ToolOutput;
use her_tools::Typed;
use her_tools::TypedTool;
use her_tools::builtin::read::find_path_variant;
use her_tools::image::ImageFormat;
use schemars::JsonSchema;
use serde::Deserialize;
use serde_json::Value;
use serde_json::json;
use std::collections::HashSet;
use std::io;
use std::io::Read;
use std::path::Path;
use std::path::PathBuf;
use std::sync::Arc;

use crate::cards::Cards;
use crate::files::MAX_IMAGE;
use crate::history::History;
use crate::store::EntryKind;
use her_protocol::MailKind;

/// The bot a session is started for: its id, and its name now.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct BotIdentity {
    pub id: String,
    pub name: String,
    /// Where the conversation is, when it is a place on a chat channel (docs/her-channels.md).
    pub place: Option<Place>,
}

/// A place on a chat channel a bot's conversation is: a group, or someone's direct chat.
#[derive(Clone, Debug, PartialEq, Eq, serde::Serialize, serde::Deserialize)]
pub struct Place {
    /// What the place is called where a search of her conversations names it (飞书群「前端组」).
    pub label: String,
    /// What the bot is told of the place, after its system prompt.
    pub note: String,
    /// Host tool scopes activated for this place (e.g. `["channel:feishu:group"]`).
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub scopes: Vec<String>,
}

pub const SEND_TO_USER: &str = "send_to_user";

/// The tools a bot's session gets on top of a session's. Its sub-agents have a `send_to_user` of
/// their own (agent-messaging-design §17).
pub(crate) fn tools() -> Vec<Arc<dyn Tool>> {
    vec![Arc::new(Typed::new(SendToUser)), crate::routine::tool(), crate::lookup::tool()]
}

/// What a bot about to end its turn still owes its owner.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Owed {
    Nothing,
    /// Nothing reached them since their latest message (bot-design §3.11). The message may be an
    /// earlier task's, as when a failed task is retried.
    Reply,
    /// Nothing reached them since a routine's report, which they asked for, unless the bot's reply
    /// says it holds nothing to tell (routine-design §2.4, D-441).
    RoutineReport,
    /// Something came of its work since its last message: a sub-agent's report or message, or the
    /// results of its tools (bot-turn-design §6). It may have nothing worth telling.
    Delivery,
}

impl Owed {
    /// The reminder for what must not go unanswered.
    pub(crate) fn reminder(self) -> Option<EntryKind> {
        match self {
            Owed::Reply => Some(EntryKind::Unanswered { routine: false }),
            Owed::RoutineReport => Some(EntryKind::Unanswered { routine: true }),
            Owed::Nothing | Owed::Delivery => None,
        }
    }
}

/// Looks back from the end of the history to the last message that reached the owner.
/// `own_notes` says which calls only kept the bot's memory: their results are nothing the owner
/// waits for (docs/her-memory.md §5).
pub(crate) fn owed(history: &History, own_notes: impl Fn(&ToolCall) -> bool) -> Owed {
    let mut worked = false;
    // The calls whose results came after that message, and of the calls made since, the notes.
    let mut results: Vec<&str> = Vec::new();
    let mut notes: Vec<&str> = Vec::new();
    let mut last_reply = None;
    let mut sent = false;
    for entry in history.branch_back() {
        match &entry.kind {
            // The step that sent: calls made beside the send may have finished after it.
            EntryKind::Message {
                message: Message::Assistant(reply),
                ..
            } if sent => {
                notes.extend(reply.tool_calls().into_iter().filter(|call| own_notes(call)).map(|call| call.id.as_str()));
                break;
            }
            _ if sent => {}
            EntryKind::Message {
                message: Message::ToolResult(result),
                ..
            } => {
                if result.tool_name == SEND_TO_USER && !result.is_error {
                    sent = true;
                    continue;
                }
                // Starting an agent, telling it something, or looking up tool definitions gives
                // the owner nothing to hear, and a message the tool refused is nothing that came
                // of the work.
                if !matches!(
                    result.tool_name.as_str(),
                    "spawn_agent" | "send_message" | crate::mcp::tools::SEARCH_TOOL | SEND_TO_USER
                ) {
                    results.push(&result.call_id);
                }
            }
            EntryKind::Message {
                message: Message::User(_), ..
            } => return Owed::Reply,
            EntryKind::Message {
                message: Message::Assistant(reply),
                ..
            } => {
                notes.extend(reply.tool_calls().into_iter().filter(|call| own_notes(call)).map(|call| call.id.as_str()));
                if last_reply.is_none() {
                    last_reply = Some(reply);
                }
            }
            EntryKind::Mail { mail, .. } if mail.kind == MailKind::Routine => {
                if !last_reply.is_some_and(|reply| crate::routine::quiet_note(&reply.text()).is_some()) {
                    return Owed::RoutineReport;
                }
            }
            // A stopped agent's report wakes nobody, and nobody waits for it.
            EntryKind::Mail { mail, .. } => worked |= mail.status != AgentStatus::Interrupted,
            EntryKind::AgentMessage { .. } | EntryKind::CardResolved(_) => worked = true,
            _ => {}
        }
    }
    worked |= results.iter().any(|id| !notes.contains(id));
    // Its reply can say there is nothing to tell (routine-design D-441).
    let settled = last_reply.is_some_and(|reply| crate::routine::quiet_note(&reply.text()).is_some());
    if worked && !settled { Owed::Delivery } else { Owed::Nothing }
}

/// The words a call sends the owner: no blank ones, and not the phrase that is between the kernel
/// and the model, which the tool refuses (routine-design D-441).
pub fn words_of(args: &Value) -> Option<&str> {
    args.get("text")
        .and_then(Value::as_str)
        .filter(|text| !text.trim().is_empty() && crate::routine::quiet_note(text).is_none())
}

/// The words a sub-agent told the owner, from what the bot's model reads of them
/// (agent-messaging-design §17).
pub fn told_words(text: &str) -> &str {
    text.strip_prefix("<sent_to_user")
        .and_then(|rest| rest.split_once(">\n"))
        .and_then(|(_, rest)| rest.strip_suffix("\n</sent_to_user>"))
        .unwrap_or(text)
}

/// Whether a call sends files: by its type, or without one by what it carries (bot-design §3.12).
pub fn sends_files(args: &Value) -> bool {
    match args.get("type").and_then(Value::as_str) {
        Some(kind) => kind == "attachment",
        None => args.get("files").and_then(Value::as_array).is_some_and(|files| !files.is_empty()),
    }
}

/// The card a message showed and the words above it, from its result's details. None for any
/// other message.
pub fn shown_card(details: &str) -> Option<(Card, Option<String>)> {
    let mut details: Value = serde_json::from_str(details).ok()?;
    let card = serde_json::from_value(details.get_mut("card")?.take()).ok()?;
    Some((card, details.get("text").and_then(Value::as_str).map(str::to_string)))
}

/// Whether a call asks the user to decide: by its type, or without one by the answers it offers
/// (bot-design §3.12).
pub fn asks(args: &Value) -> bool {
    match args.get("type").and_then(Value::as_str) {
        Some(kind) => kind == "question",
        None => args.get("options").and_then(Value::as_array).is_some_and(|options| !options.is_empty()),
    }
}

/// What a message of files carried, from its result's details (bot-design §3.12): its words, how
/// many images, and the name of its first other file. None for any other message.
pub fn attachment_summary(details: &str) -> Option<(String, u32, Option<String>)> {
    let details: Value = serde_json::from_str(details).ok()?;
    let files = details.get("files")?.as_array()?;
    let text = details.get("text").and_then(Value::as_str).unwrap_or_default().to_string();
    let images = files.iter().filter(|f| f.get("image").is_some()).count();
    let file = files
        .iter()
        .find(|f| f.get("image").is_none())
        .and_then(|f| Path::new(f.get("path")?.as_str()?).file_name()?.to_str())
        .map(str::to_string);
    Some((text, images as u32, file))
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Deserialize, JsonSchema)]
#[serde(rename_all = "lowercase")]
enum MessageType {
    Text,
    Attachment,
    Question,
    Card,
}

#[derive(Debug, Deserialize, JsonSchema)]
struct FileArg {
    /// A file on this computer, absolute or relative to your folder. Save anything from the web to a file first.
    path: String,
}

#[derive(Debug, Deserialize, JsonSchema)]
struct OptionArg {
    /// The answer.
    label: String,
}

#[derive(Debug, Deserialize, JsonSchema)]
pub(crate) struct SendArgs {
    /// What this message is. text (the default): words, rendered as Markdown. attachment: one or more files or images, with a short message that goes with them. question: a question, when you need the user to decide; it ends your turn and their answer comes back as their next message; send any background first as a text message. card: a card a tool prepared for the user to answer, with your words above it; it ends your turn, and you hear how it ends.
    #[serde(default, rename = "type")]
    kind: Option<MessageType>,
    /// The message. For attachment, the message shown above the files. For question, the question in one sentence.
    #[serde(default)]
    text: Option<String>,
    /// For attachment, the files to hand over, in order.
    #[serde(default)]
    files: Option<Vec<FileArg>>,
    /// For question, answers the user can tap, each worded the way they would say it. Leave it out when the answers cannot be listed.
    #[serde(default)]
    options: Option<Vec<OptionArg>>,
    /// For card, the card's id, as the tool that prepared it gave.
    #[serde(default)]
    card: Option<String>,
    /// True on your last message, once your work for now is done: the turn ends right after it. Leave it out for a first reply or an update while you keep working.
    #[serde(default)]
    end_turn: bool,
    /// In a chat channel's place, the number of the message you answer, as its first line gives it (m12), when it is not the latest one. Leave it out elsewhere.
    #[serde(default)]
    #[allow(dead_code, reason = "the channel hub reads it from the call's arguments")]
    reply_to: Option<String>,
}

/// What the model hears of a card it showed: the owner's answer comes later, as a `<card>` message.
const CARD_SHOWN: &str = "Shown to the owner. You will hear how it ends; until then, don't say it is done.";

/// Enough of a file for an image's size in its header.
const IMAGE_HEAD: u64 = 256 * 1024;

fn invalid(message: impl Into<String>) -> ToolError {
    ToolError::InvalidArgs(message.into())
}

/// Where a bot's session keeps a copy of each file it sends, `bots/<id>/sent`
/// (docs/her-deliverables.md §4.1).
pub(crate) struct SentDir(pub(crate) PathBuf);

/// The largest file a copy is kept of. Where the disk cannot clone a file the copy is a real
/// one, and a larger file would stall the turn and fill the disk: it is sent without one.
const MAX_COPY: u64 = 100 * 1024 * 1024;

/// Keeps `from` as it is now: `dir/<the SHA-256 of its content>/<its name>`, read-only. The
/// same content is kept once. Gives the copy, the hash and the copy's size. Blocking I/O.
fn keep_copy(dir: &Path, from: &Path) -> io::Result<(PathBuf, String, u64)> {
    let name = from.file_name().ok_or_else(|| io::Error::other("the file has no name"))?;
    std::fs::create_dir_all(dir)?;
    // To a name nothing has yet, so the disk may clone the file instead of copying it; and the
    // hash is the copy's, so it names the bytes kept whatever happens to the file meanwhile.
    let work = tempfile::Builder::new().prefix(".copy-").tempdir_in(dir)?;
    let copy = work.path().join(name);
    std::fs::copy(from, &copy)?;
    let (sha256, size) = sha256_of(&copy)?;
    let kept = dir.join(&sha256).join(name);
    if !kept.is_file() {
        std::fs::create_dir_all(dir.join(&sha256))?;
        std::fs::rename(&copy, &kept)?;
        let mut permissions = std::fs::metadata(&kept)?.permissions();
        permissions.set_readonly(true);
        std::fs::set_permissions(&kept, permissions)?;
    }
    Ok((kept, sha256, size))
}

/// The SHA-256 of a file's content, in hex, and its size. Blocking I/O.
fn sha256_of(path: &Path) -> io::Result<(String, u64)> {
    let mut digest = ring::digest::Context::new(&ring::digest::SHA256);
    let (mut file, mut buf, mut size) = (std::fs::File::open(path)?, vec![0; 64 * 1024], 0);
    loop {
        let n = file.read(&mut buf)?;
        if n == 0 {
            break;
        }
        digest.update(&buf[..n]);
        size += n as u64;
    }
    Ok((digest.finish().as_ref().iter().map(|b| format!("{b:02x}")).collect(), size))
}

/// How many entries of a folder `written_since` looks at, at most.
const MAX_WALK: usize = 20_000;

/// The files under `dir` changed since `since`, each with the SHA-256 of its content now: what a
/// routine's run wrote in the bot's folder, so that a file the bot sends with that content is
/// known to come from the run (docs/her-deliverables.md §4.11). Hidden files and folders are
/// passed over, as are links and files too large to keep a copy of. Blocking I/O.
pub fn written_since(dir: &Path, since: std::time::SystemTime) -> Vec<(PathBuf, String)> {
    let (mut out, mut dirs, mut seen) = (Vec::new(), vec![dir.to_path_buf()], 0);
    while let Some(dir) = dirs.pop() {
        let Ok(entries) = std::fs::read_dir(&dir) else {
            continue;
        };
        for entry in entries.flatten() {
            seen += 1;
            if seen > MAX_WALK {
                return out;
            }
            if entry.file_name().to_string_lossy().starts_with('.') {
                continue;
            }
            let Ok(kind) = entry.file_type() else {
                continue;
            };
            if kind.is_dir() {
                dirs.push(entry.path());
            } else if kind.is_file()
                && let Ok(meta) = entry.metadata()
                && meta.len() <= MAX_COPY
                && meta.modified().is_ok_and(|at| at >= since)
                && let Ok((sha256, _)) = sha256_of(&entry.path())
            {
                out.push((entry.path(), sha256));
            }
        }
    }
    out
}

/// A file's entry in the result's details, for user interfaces: where it is, how large, and for
/// an image the panel can show (by its contents, like the file panel) its size. Or why it cannot
/// be sent. Looked at when the call runs: the model may make the file in the same step. With
/// `sent`, a copy of the file as it is now is kept there, and the entry names it (`snapshot`,
/// `sha256`, and the copy's `size`); a file too large, or one that cannot be copied, goes
/// without, since delivering matters more than keeping.
async fn sent_file(env: &dyn Environment, raw: &str, sent: Option<&Path>) -> Result<Value, String> {
    if raw.starts_with("http://") || raw.starts_with("https://") {
        return Err(format!("{raw}: a web address, save it to a file first"));
    }
    let mut path = env.resolve(raw);
    let mut meta = env.metadata(&path).await;
    if matches!(&meta, Err(err) if err.kind() == io::ErrorKind::NotFound)
        && let Some(found) = find_path_variant(env, raw).await
    {
        meta = env.metadata(&found).await;
        path = found;
    }
    let meta = match meta {
        Ok(meta) => meta,
        Err(err) if err.kind() == io::ErrorKind::NotFound => return Err(format!("{raw}: no such file")),
        Err(err) => return Err(format!("{raw}: {err}")),
    };
    if !meta.is_file {
        return Err(format!("{raw}: not a file"));
    }
    let mut file = json!({ "path": path, "size": meta.size });
    if meta.size <= MAX_IMAGE
        && let Ok(head) = env.read_file(&path, IMAGE_HEAD).await
        && let Some(format) = ImageFormat::detect(&head.bytes)
    {
        file["image"] = json!(true);
        if let Some((width, height)) = format.dimensions(&head.bytes) {
            file["width"] = json!(width);
            file["height"] = json!(height);
        }
    }
    if let Some(dir) = sent
        && meta.size <= MAX_COPY
    {
        let (dir, from) = (dir.to_path_buf(), path.clone());
        match tokio::task::spawn_blocking(move || keep_copy(&dir, &from)).await {
            Ok(Ok((copy, sha256, size))) => {
                file["size"] = json!(size);
                file["sha256"] = json!(sha256);
                file["snapshot"] = json!(copy);
            }
            Ok(Err(err)) => tracing::warn!("no copy kept of {}: {err}", path.display()),
            Err(err) => tracing::warn!("no copy kept of {}: {err}", path.display()),
        }
    }
    Ok(file)
}

struct SendToUser;

#[async_trait]
impl TypedTool for SendToUser {
    type Args = SendArgs;
    const NAME: &'static str = SEND_TO_USER;
    const DESCRIPTION: &'static str = "Send a message to the user. It is the only way they see anything from you: each call \
        shows up as one message, all at once.";

    fn describe(&self, args: &Value, _env: &dyn Environment) -> ToolDescription {
        let first = args
            .get("text")
            .and_then(Value::as_str)
            .and_then(|text| text.lines().map(str::trim).find(|line| !line.is_empty()))
            .map(str::to_string);
        let files = || {
            let names: Vec<&str> = args
                .get("files")?
                .as_array()?
                .iter()
                .filter_map(|f| Path::new(f.get("path")?.as_str()?).file_name()?.to_str())
                .collect();
            (!names.is_empty()).then(|| names.join(", "))
        };
        ToolDescription {
            category: ToolCategory::Other,
            title: match first.or_else(files) {
                Some(line) => line.chars().take(80).collect(),
                None => SEND_TO_USER.to_string(),
            },
            locations: Vec::new(),
        }
    }

    async fn run(&self, args: SendArgs, ctx: ToolCtx) -> Result<ToolOutput, ToolError> {
        // An empty value is no value: some models fill in every optional parameter.
        let text = args.text.as_deref().filter(|text| !text.trim().is_empty());
        // Between the kernel and the model: the owner never reads it (routine-design D-441).
        if text.is_some_and(|text| crate::routine::quiet_note(text).is_some()) {
            return Err(invalid("NOTHING_TO_REPORT is not a message for the user: send nothing and write it as plain text"));
        }
        let files = args.files.unwrap_or_default();
        let options = args.options.unwrap_or_default();
        let card = args.card.as_deref().map(str::trim).filter(|id| !id.is_empty());
        let sent = ToolOutput::text("Sent.");
        // Without a type, what it carries says what it is.
        let kind = args.kind.unwrap_or(if !files.is_empty() {
            MessageType::Attachment
        } else if !options.is_empty() {
            MessageType::Question
        } else if card.is_some() {
            MessageType::Card
        } else {
            MessageType::Text
        });
        if kind != MessageType::Attachment && !files.is_empty() {
            return Err(invalid("files goes with type attachment"));
        }
        if kind != MessageType::Question && !options.is_empty() {
            return Err(invalid("options goes with type question"));
        }
        if kind != MessageType::Card && card.is_some() {
            return Err(invalid("card goes with type card"));
        }
        let output = match kind {
            MessageType::Text => {
                if text.is_none() {
                    return Err(invalid("text must not be empty"));
                }
                sent
            }
            MessageType::Attachment => {
                if files.is_empty() {
                    return Err(invalid("give at least one file"));
                }
                let mut details = Vec::with_capacity(files.len());
                let mut wrong = Vec::new();
                let copies = ctx.session_state.get::<SentDir>();
                for file in &files {
                    match sent_file(ctx.env.as_ref(), &file.path, copies.as_deref().map(|dir| dir.0.as_path())).await {
                        Ok(mut file) => {
                            if let Some(path) = file["snapshot"].as_str().or_else(|| file["path"].as_str())
                                && let Some(check) = crate::office::verify(&ctx, Path::new(path), file["sha256"].as_str(), None).await {
                                file["verification"] = check;
                            }
                            details.push(file);
                        }
                        Err(why) => wrong.push(why),
                    }
                }
                if !wrong.is_empty() {
                    return Err(ToolError::Failed(wrong.join("; ")));
                }
                let mut said = json!({ "files": details });
                if let Some(text) = text {
                    said["text"] = json!(text);
                }
                sent.with_details(said)
            }
            MessageType::Question => {
                if text.is_none() {
                    return Err(invalid("text must not be empty"));
                }
                let mut seen = HashSet::new();
                for option in &options {
                    let label = option.label.trim();
                    if label.is_empty() {
                        return Err(invalid("an option's label must not be empty"));
                    }
                    if !seen.insert(label) {
                        return Err(invalid(format!("two options have the same label: {label}")));
                    }
                }
                return Ok(sent.ending_task());
            }
            MessageType::Card => {
                let id = card.ok_or_else(|| invalid("card is required with type card: the id the tool that prepared it gave"))?;
                let cards = ctx
                    .session_state
                    .get::<Cards>()
                    .ok_or_else(|| invalid(format!("no card {id} was prepared in this task: prepare one with the tool that makes it")))?;
                let card = cards.show(id).map_err(invalid)?;
                let mut said = json!({ "card": card });
                if let Some(text) = text {
                    said["text"] = json!(text);
                }
                return Ok(ToolOutput::text(CARD_SHOWN).with_details(said).ending_task());
            }
        };
        Ok(if args.end_turn { output.ending_task() } else { output })
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_question_is_known_by_its_type_or_its_answers() {
        assert!(asks(&json!({ "type": "question", "text": "Which one?" })));
        assert!(asks(&json!({ "text": "Which one?", "options": [{ "label": "A" }] })));
        assert!(!asks(&json!({ "text": "Done.", "options": [] })));
        assert!(!asks(&json!({ "type": "text", "text": "Done.", "options": [{ "label": "A" }] })));
    }

    #[test]
    fn what_a_run_wrote_is_what_changed_in_the_folder_since_it_started() {
        let dir = tempfile::tempdir().unwrap();
        std::fs::write(dir.path().join("old.md"), "before").unwrap();
        let since = std::time::SystemTime::now();
        std::thread::sleep(std::time::Duration::from_millis(20));
        std::fs::create_dir_all(dir.path().join("reports")).unwrap();
        std::fs::write(dir.path().join("reports/brief.md"), "hello").unwrap();
        std::fs::create_dir_all(dir.path().join(".cache")).unwrap();
        std::fs::write(dir.path().join(".cache/x"), "hidden").unwrap();
        std::fs::write(dir.path().join(".notes"), "hidden").unwrap();

        let found = written_since(dir.path(), since);
        assert_eq!(
            found,
            vec![(dir.path().join("reports/brief.md"), "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824".to_string())]
        );
    }
}
