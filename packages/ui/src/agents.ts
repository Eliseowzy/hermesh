/** The coding agents a grant can name; matches machine.AgentNames in hermeshd. */
export const codingAgentIds: readonly string[] = [
  "claude",
  "codex",
  "gemini",
  "antigravity",
  "cursor",
  "copilot",
  "opencode",
  "qwen",
  "qwenpaw",
  "goose",
  "omp",
  "auggie",
  "kimi",
  "kiro",
  "qoder",
  "qoder-cn",
  "deepseek",
  "codebuddy",
  "minimax",
  "grok",
];

const titles = new Map([
  ["claude", "Claude Code"],
  ["codex", "Codex"],
  ["gemini", "Gemini CLI"],
  ["antigravity", "Antigravity"],
  ["cursor", "Cursor"],
  ["copilot", "Copilot CLI"],
  ["opencode", "OpenCode"],
  ["qwen", "Qwen Code"],
  ["qwenpaw", "QwenPaw"],
  ["goose", "Goose"],
  ["omp", "OMP"],
  ["auggie", "Augment"],
  ["kimi", "Kimi"],
  ["kiro", "Kiro"],
  ["qoder", "Qoder"],
  ["qoder-cn", "Qoder CN"],
  ["deepseek", "DeepSeek Harness"],
  ["codebuddy", "CodeBuddy Code"],
  ["minimax", "MiniMax Code"],
  ["grok", "Grok"],
  // Her, a provider of her own conversations (docs/her-conversations.md).
  ["her", "Her"],
]);

const shortTitles = new Map([
  ["claude", "Claude"],
  ["copilot", "Copilot"],
  ["codebuddy", "CodeBuddy"],
  ["deepseek", "DeepSeek"],
  ["gemini", "Gemini"],
  ["minimax", "MiniMax"],
]);

/** A coding agent's name, by the id a grant names; an unknown id as it is. */
export function codingAgentTitle(name: string): string {
  return titles.get(name) ?? name;
}

/** The short name of a coding agent, for dense lines. */
export function codingAgentShort(name: string): string {
  return shortTitles.get(name) ?? codingAgentTitle(name);
}
