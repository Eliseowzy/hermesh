//! Task-local browser feedback. Neither page content nor tool output can set the answer contract.
use her_llm::{
    AssistantContent, AssistantMessage, Context, StopReason, ToolCall, ToolResultMessage,
};
use serde_json::Value;
use std::hash::{DefaultHasher, Hash, Hasher};

#[derive(Default)]
pub(crate) struct Progress {
    used: bool,
    write_tab: Option<String>,
    last_read: Option<u64>,
    last_error: Option<(u64, u64)>,
    repeated_error: bool,
    failed_turns: u8,
    blocked_retries: u8,
    finish_check: bool,
    format: Option<Format>,
    rewrite: bool,
}

impl Progress {
    pub(crate) fn new(prompt: &str) -> Self {
        Self {
            format: Format::requested(prompt),
            ..Self::default()
        }
    }

    pub(crate) fn observe(&mut self, call: &ToolCall, result: &ToolResultMessage) {
        let args;
        let name = if call.name == "call_tool" {
            args = call.arguments.to_value();
            match args["name"].as_str() {
                None | Some("call_tool") => args["arguments"]["name"].as_str().unwrap_or("call_tool"),
                Some(name) => name,
            }
        } else {
            &call.name
        };
        self.used |= name.starts_with("browser_");
        let error = (result.is_error
            && (name.starts_with("browser_") || (self.used && name == "call_tool")))
            .then(|| (call_key(call), fingerprint(result.text_content())));
        self.repeated_error = error.is_some() && error == self.last_error;
        self.last_error = error;
        if !name.starts_with("browser_") {
            self.last_read = None;
            self.finish_check = false;
            return;
        }
        let tab = result.details.as_ref().map(|d| d.to_value());
        let read = tab.as_ref().and_then(|details| {
            let id = details["tab_id"].as_str()?;
            if details["write_observed"] == true {
                self.write_tab = Some(id.to_owned());
            }
            (name == "browser_snapshot"
                && !result.is_error
                && details["browser_steps"][0]["readiness"] == "loaded"
                && self.write_tab.as_deref() == Some(id))
            .then(|| fingerprint((call.arguments.as_str(), result.text_content())))
        });
        self.finish_check = read.is_some() && read == self.last_read;
        self.last_read = read;
    }

    pub(crate) fn retry_blocked(&self, calls: &[ToolCall]) -> bool {
        self.repeated_error
            && self.last_error.is_some_and(|(key, _)| calls.iter().all(|call| key == call_key(call)))
    }

    /// Count failed turns, not individual calls in a parallel batch. A blocked
    /// retry has no new observation but must still advance the loop guard.
    pub(crate) fn end_batch(&mut self, all_failed: bool, blocked: bool) {
        if all_failed && self.last_error.is_some() {
            self.failed_turns = self.failed_turns.saturating_add(1);
        } else {
            self.failed_turns = 0;
        }
        self.blocked_retries = if blocked { self.blocked_retries.saturating_add(1) } else { 0 };
    }

    /// Only unwrap a provider envelope or a single code fence if the entire
    /// remaining reply satisfies the explicit contract.
    pub(crate) fn clean_reply(&self, message: &mut AssistantMessage) {
        if !self.used
            || message.stop_reason != StopReason::Stop
            || self.format.is_none()
            || !message.tool_calls().is_empty()
        {
            return;
        }
        let mut parts = message.content.iter_mut().filter_map(|c| match c {
            AssistantContent::Text { text } => Some(text),
            _ => None,
        });
        if let Some(text) = parts.next()
            && parts.next().is_none()
            && let Some(value) = self.format.and_then(|format| format.unwrap_reply(text))
        {
            *text = value.to_owned();
        }
    }

    pub(crate) fn needs_rewrite(&self, answer: &str) -> bool {
        self.used
            && !self.rewrite
            && !answer.trim().is_empty()
            && self.format.is_some_and(|fmt| !fmt.valid(answer.trim()))
    }

    pub(crate) fn rewrite(&mut self) {
        self.rewrite = true;
    }

    /// Only the next request sees this instruction. New owner input resets the state.
    pub(crate) fn prepare(&self, ctx: &mut Context) -> bool {
        if self.rewrite {
            ctx.system.push_str("\nReformat the previous answer once to match the user's explicit output format. Return only the requested value, without markdown or commentary. Preserve uncertainty or a refusal if the answer is unavailable. Never guess.");
        } else if self.finish_check {
            ctx.system.push_str("\nTwo identical read-only checks after a write provided no new evidence. End verification. Report what was submitted, what the page confirmed and any unverified persistence. HTTP status alone does not prove success.");
        } else if self.blocked_retries >= 2 || self.failed_turns >= 8 {
            ctx.system.push_str("\nBrowser calls have repeatedly failed without progress. Stop retrying. Answer from verified evidence now. State what failed, what is incomplete and any uncertainty. Do not guess.");
        } else {
            if self.repeated_error || self.failed_turns >= 3 {
                ctx.system.push_str("\nBrowser calls are failing. Do not repeat a failed call. Check tool_search and correct the arguments or try a different source. Use only one call_tool wrapper, e.g. {\"name\":\"browser_wait\",\"arguments\":{\"seconds\":2,\"network_idle\":true}}. If blocked, report the limitation.");
            }
            return false;
        }
        true
    }
}

fn call_key(call: &ToolCall) -> u64 {
    fingerprint((&call.name, call.arguments.as_str()))
}

fn fingerprint(value: impl Hash) -> u64 {
    let mut hash = DefaultHasher::new();
    value.hash(&mut hash);
    hash.finish()
}

#[derive(Clone, Copy)]
enum Format {
    Integer,
    Identifier,
    Json,
    Array,
}

impl Format {
    fn requested(prompt: &str) -> Option<Self> {
        let prompt = prompt.to_ascii_lowercase();
        let only = prompt
            .rsplit_once("只回复")
            .map(|(_, s)| s.split(['。', '，', '\n']).next().unwrap_or_default());
        match only {
            Some(s) if s.contains("json") && s.contains("数组") => Some(Self::Array),
            Some(s) if s.trim() == "json" => Some(Self::Json),
            Some(s) if s.contains("整数") || s.ends_with("笔数") => Some(Self::Integer),
            Some(s) if s.trim() == "sku" => Some(Self::Identifier),
            _ if ["sku only", "status code only", "receipt code only"]
                .iter()
                .any(|p| prompt.contains(p)) =>
            {
                Some(Self::Identifier)
            }
            _ => None,
        }
    }

    fn unwrap_reply(self, raw: &str) -> Option<&str> {
        let mut value = raw.trim();
        if value.starts_with("<think>") {
            value = value.rsplit_once("</think>")?.1.trim();
        }
        if let Some(block) = value.strip_prefix("```") {
            let (language, body) = block.split_once('\n')?;
            if !matches!(language.trim(), "" | "json" | "text") {
                return None;
            }
            value = body.strip_suffix("```")?.trim();
        }
        (value != raw && self.valid(value)).then_some(value)
    }

    fn valid(self, s: &str) -> bool {
        match self {
            Self::Integer => s.parse::<i64>().is_ok(),
            Self::Identifier => {
                !s.is_empty()
                    && s.chars()
                        .all(|c| c.is_ascii_alphanumeric() || "-_.".contains(c))
            }
            Self::Json => serde_json::from_str::<Value>(s).is_ok(),
            Self::Array => serde_json::from_str::<Vec<Value>>(s).is_ok(),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn unwraps_only_a_complete_value_without_commentary() {
        let reply = "<think></think>```json\n[1,2]\n```";
        assert_eq!(Format::Array.unwrap_reply(reply), Some("[1,2]"));
        assert_eq!(Format::Array.unwrap_reply(&format!("{reply} extra")), None);
        assert_eq!(Format::Integer.unwrap_reply("<think>42"), None);
        assert_eq!(Format::Integer.unwrap_reply("12 or 34"), None);
    }

    #[test]
    fn only_explicit_browser_formats_get_a_single_rewrite() {
        for (prompt, bad, good) in [
            ("只回复交易笔数。", "42 笔", "42"),
            ("Reply with its SKU only.", "**A-01**", "A-01"),
            ("Reply with the status code only.", "Code: A-01", "A-01"),
            ("只回复 SKU 的 JSON 数组，不修改。", "{}", "[\"A\"]"),
            ("只回复 JSON，字段不限。", "```json\n{}\n```", "{}"),
        ] {
            let mut progress = Progress::new(prompt);
            assert!(!progress.needs_rewrite(bad));
            progress.used = true;
            assert!(progress.needs_rewrite(bad));
            assert!(!progress.needs_rewrite(good));
            progress.rewrite();
            assert!(!progress.needs_rewrite(bad));
        }
        assert!(Format::requested("解释一下 SKU 和 JSON").is_none());
    }
}
