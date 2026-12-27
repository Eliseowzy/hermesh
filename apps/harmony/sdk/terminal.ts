// Pure helpers for terminal code blocks, command prompt stripping, secret masking,
// runnable shell script guards (hidden bidi/zero-width + destructive commands), and ANSI SGR / diff parsing.
// 1:1 port of apps/android/sessions/.../TerminalText.kt & HermeshSessions/TerminalText.swift.

const SHELL_LANGUAGES = new Set([
  "bash",
  "sh",
  "zsh",
  "shell",
  "shellscript",
  "console",
  "terminal",
  "fish",
  "ksh",
  "csh",
  "tcsh",
  "powershell",
  "pwsh",
  "ps1",
  "cmd",
  "bat",
  "batch",
]);

const CLI_HEADS = new Set([
  "git", "npm", "pnpm", "yarn", "bun", "npx", "bunx", "node", "deno",
  "python", "python3", "pip", "pip3", "uv", "poetry", "cargo", "rustc", "rustup",
  "go", "gofmt", "make", "cmake", "docker", "docker-compose", "kubectl", "helm",
  "terraform", "aws", "gcloud", "az", "gh", "brew", "apt", "apt-get", "dnf", "pacman",
  "systemctl", "journalctl", "launchctl", "curl", "wget", "ssh", "scp", "rsync",
  "tar", "unzip", "grep", "rg", "find", "fd", "jq", "sed", "awk", "chmod", "chown",
  "mkdir", "rm", "cp", "mv", "ls", "cd", "cat", "head", "tail", "echo", "printf",
  "export", "source", "which", "ps", "kill", "pkill", "lsof", "swift", "xcodebuild",
  "playwright", "vitest", "jest", "pytest", "hermesh", "hermeshd", "claude", "codex",
]);

const INTERACTIVE_TUIS = new Set([
  "vim", "nvim", "vi", "nano", "emacs", "htop", "top", "btop",
  "less", "more", "man", "tmux", "screen", "ssh", "sftp", "ftp", "telnet",
]);

const BARE_REPLS = new Set([
  "python", "python3", "node", "deno", "bun", "irb", "pry",
  "psql", "mysql", "sqlite3", "bash", "zsh", "sh", "fish",
]);

export interface EffectiveCodeLang {
  lang: string;
  shell: boolean;
  sniffed: boolean;
}

export interface RunnableShellPlan {
  command: string;
  destructive: boolean;
}

export function isShellLanguage(lang: string): boolean {
  return SHELL_LANGUAGES.has(lang.trim().toLowerCase());
}

export function hasHiddenBidiChars(text: string): boolean {
  for (const ch of text) {
    const v = ch.codePointAt(0) ?? 0;
    if (
      v <= 0x0008 ||
      v === 0x000b ||
      v === 0x000c ||
      (v >= 0x000e && v <= 0x001f) ||
      v === 0x007f ||
      (v >= 0x200b && v <= 0x200f) ||
      (v >= 0x202a && v <= 0x202e) ||
      (v >= 0x2060 && v <= 0x2064) ||
      (v >= 0x2066 && v <= 0x2069) ||
      v === 0xfeff
    ) {
      return true;
    }
  }
  return false;
}

const PROMPT_PREFIX = /^[$%]\s+/;
const ENV_ASSIGN_PREFIX = /^[A-Za-z_][A-Za-z0-9_]*=\S*\s+/;
const WRAPPER_PREFIX = /^(?:sudo|env|command|time|nohup)\s+(?:-\S+\s+)*/;
const HAS_PROMPT_LINE = /^[$%]\s+[A-Za-z0-9_./~-]/;
const PROSE_FOLLOWER = /^(?:sure|to|the|a|an|it|this|that|your|our)\b/i;
const SHELL_PUNCT = /[-|>&;$=]/;
const PROMPT_EXTRACT = /^\s*[$%]\s+(.*)$/;

function stripCommandWrappers(line: string): string {
  let s = line.trim().replace(PROMPT_PREFIX, "");
  while (ENV_ASSIGN_PREFIX.test(s)) s = s.replace(ENV_ASSIGN_PREFIX, "");
  while (WRAPPER_PREFIX.test(s)) s = s.replace(WRAPPER_PREFIX, "");
  return s;
}

function firstCommandToken(line: string): string {
  const s = stripCommandWrappers(line);
  const m = /^[^\s|;&()<>]+/.exec(s);
  const tok = m ? m[0] : "";
  const slash = tok.lastIndexOf("/");
  return slash >= 0 ? tok.slice(slash + 1) : tok;
}

export function sniffShellCommand(text: string): boolean {
  const trimmed = text.trim();
  if (trimmed.length === 0 || "{[<".includes(trimmed[0])) return false;
  const lines = trimmed.replace(/\r\n/g, "\n").split("\n");
  if (lines.length > 12) return false;
  const first = lines.map((l) => l.trim()).find((l) => l.length > 0 && !l.startsWith("#"));
  if (!first) return false;
  const hasPrompt = HAS_PROMPT_LINE.test(first);
  const head = firstCommandToken(first);
  if (!hasPrompt && !CLI_HEADS.has(head)) return false;
  if (!hasPrompt && (head === "make" || head === "go" || head === "find" || head === "time" || head === "more")) {
    const rest = first.slice(head.length).trim();
    if (rest.length === 0 || (PROSE_FOLLOWER.test(rest) && !SHELL_PUNCT.test(first))) return false;
  }
  return true;
}

export function effectiveCodeLang(lang: string, text: string): EffectiveCodeLang {
  const norm = lang.trim();
  if (isShellLanguage(norm)) return { lang: norm, shell: true, sniffed: false };
  const lower = norm.toLowerCase();
  if ((lower === "" || lower === "text" || lower === "plaintext") && sniffShellCommand(text)) {
    return { lang: "bash", shell: true, sniffed: true };
  }
  return { lang: norm, shell: false, sniffed: false };
}

export function cleanShellCommand(text: string): string {
  const rawLines = text.replace(/\r\n/g, "\n").split("\n");
  if (!rawLines.some((l) => PROMPT_EXTRACT.test(l))) return text.trim();
  const out: string[] = [];
  let continuing = false;
  for (const line of rawLines) {
    if (continuing) {
      const trimmed = line.replace(/[ \t\r]+$/, "");
      out.push(trimmed);
      continuing = trimmed.endsWith("\\");
      continue;
    }
    const m = PROMPT_EXTRACT.exec(line);
    if (m) {
      const cmd = m[1].replace(/[ \t\r]+$/, "");
      out.push(cmd);
      continuing = cmd.endsWith("\\");
    }
  }
  return out.join("\n").trim();
}

const SECRET_PATTERNS = [
  /\b(sk-(?:ant-|proj-|live-|test-)?[A-Za-z0-9_-]{16,})\b/g,
  /\b((?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,})\b/g,
  /\b(github_pat_[A-Za-z0-9_]{22,})\b/g,
  /\b(AKIA[0-9A-Z]{16})\b/g,
  /\b(xox[baprs]-[A-Za-z0-9-]{16,})\b/g,
  /\b(AIza[0-9A-Za-z_-]{32,})\b/g,
  /\bBearer\s+([A-Za-z0-9._~+/=-]{20,})/g,
  /\b[A-Z0-9_]*(?:API_KEY|SECRET_KEY|ACCESS_TOKEN|AUTH_TOKEN|PRIVATE_KEY|CLIENT_SECRET)\s*=\s*["']?([A-Za-z0-9._~+/=-]{12,})/g,
];

export function findSecretRanges(text: string): Array<[number, number]> {
  const ranges: Array<[number, number]> = [];
  for (const pat of SECRET_PATTERNS) {
    const re = new RegExp(pat.source, pat.flags);
    let m: RegExpExecArray | null;
    while ((m = re.exec(text)) !== null) {
      const tok = m[1];
      if (!tok) continue;
      const offsetInFull = m[0].indexOf(tok);
      const start = m.index + (offsetInFull >= 0 ? offsetInFull : 0);
      ranges.push([start, start + tok.length]);
    }
  }
  if (ranges.length === 0) return [];
  ranges.sort((a, b) => a[0] - b[0] || a[1] - b[1]);
  const merged: Array<[number, number]> = [ranges[0]];
  for (let i = 1; i < ranges.length; i++) {
    const prev = merged[merged.length - 1];
    const cur = ranges[i];
    if (cur[0] <= prev[1]) {
      prev[1] = Math.max(prev[1], cur[1]);
    } else {
      merged.push([cur[0], cur[1]]);
    }
  }
  return merged;
}

export function maskSecrets(text: string): string {
  const ranges = findSecretRanges(text);
  if (ranges.length === 0) return text;
  let out = "";
  let pos = 0;
  for (const [start, end] of ranges) {
    out += text.slice(pos, start);
    const raw = text.slice(start, end);
    const keep = Math.min(4, Math.max(2, Math.floor(raw.length / 5)));
    out += raw.slice(0, keep) + "••••••••";
    pos = end;
  }
  out += text.slice(pos);
  return out;
}

const DESTRUCTIVE_PATTERNS = [
  /\brm\s+(?:-[A-Za-z]*[rf][A-Za-z]*\b|--recursive\b|--force\b)/,
  /(?:^|[;&|\n]\s*)sudo\s+/,
  /\bgit\s+(?:reset\s+--hard\b|clean\s+-[A-Za-z]*f|push\s+(?:--force|-f)\b|checkout\s+--\s*\.)/,
  /\b(?:mkfs(?:\.\w+)?|fdisk|dd\s+if=|diskutil\s+erase\w*)\b/,
  /\b(?:curl|wget)\b[^\n|]*\|\s*(?:sudo\s+)?(?:ba|z|k)?sh\b/,
];

export function isDestructiveShell(command: string): boolean {
  const active = command
    .split("\n")
    .map((l) => l.trim())
    .filter((l) => l.length > 0 && !l.startsWith("#"))
    .join("\n");
  return DESTRUCTIVE_PATTERNS.some((re) => re.test(active));
}

export function inspectRunnableShell(lang: string, text: string): RunnableShellPlan | null {
  const eff = effectiveCodeLang(lang, text);
  if (!eff.shell || hasHiddenBidiChars(text)) return null;
  const clean = cleanShellCommand(text);
  if (clean.length === 0 || clean.length > 4000) return null;
  const execLines = clean
    .split("\n")
    .map((l) => l.trim())
    .filter((l) => l.length > 0 && !l.startsWith("#"));
  if (execLines.length === 0) return null;
  for (const line of execLines) {
    const head = firstCommandToken(line);
    if (head.length === 0) continue;
    if (INTERACTIVE_TUIS.has(head)) return null;
    const withoutPrompt = line.replace(PROMPT_PREFIX, "").trim();
    const rest = withoutPrompt.startsWith(head)
      ? withoutPrompt.slice(head.length).trim()
      : stripCommandWrappers(line).slice(head.length).trim();
    if (BARE_REPLS.has(head) && rest.length === 0) return null;
  }
  return { command: clean, destructive: isDestructiveShell(clean) };
}

export type TerminalColorKind = "gray" | "red" | "green" | "yellow" | "blue" | "magenta" | "cyan" | "fg" | "rgb";

export interface TerminalColor {
  kind: TerminalColorKind;
  r?: number;
  g?: number;
  b?: number;
}

export interface TerminalSpanStyle {
  color: TerminalColor | null;
  bold: boolean;
  dim: boolean;
  italic: boolean;
  underline: boolean;
}

export interface TerminalSpan {
  text: string;
  style: TerminalSpanStyle | null;
}

export type TerminalDiffKind = "add" | "del" | "hunk" | "meta";

export interface TerminalLine {
  diff: TerminalDiffKind | null;
  spans: TerminalSpan[];
}

function ansiNamedColor(code: number): TerminalColor | null {
  switch (code) {
    case 30:
    case 90:
      return { kind: "gray" };
    case 31:
    case 91:
      return { kind: "red" };
    case 32:
    case 92:
      return { kind: "green" };
    case 33:
    case 93:
      return { kind: "yellow" };
    case 34:
    case 94:
      return { kind: "blue" };
    case 35:
    case 95:
      return { kind: "magenta" };
    case 36:
    case 96:
      return { kind: "cyan" };
    case 37:
    case 97:
      return { kind: "fg" };
    default:
      return null;
  }
}

function clampByte(n: number): number {
  return Math.max(0, Math.min(255, n));
}

function xterm256Color(n: number): TerminalColor | null {
  if (n < 0 || n > 255) return null;
  if (n < 8) return ansiNamedColor(30 + n);
  if (n < 16) return ansiNamedColor(90 + (n - 8));
  if (n >= 232) {
    const v = clampByte(8 + (n - 232) * 10);
    return { kind: "rgb", r: v, g: v, b: v };
  }
  const idx = n - 16;
  const levels = [0, 95, 135, 175, 215, 255];
  return {
    kind: "rgb",
    r: levels[Math.floor(idx / 36)],
    g: levels[Math.floor((idx % 36) / 6)],
    b: levels[idx % 6],
  };
}

const SGR_ONLY = /\u001b\[([0-9;]*)m/g;
const ALL_ESCAPES = /\u001b\][\s\S]*?(?:\u0007|\u001b\\)|\u001b\[[0-?]*[ -/]*[@-~]|\u001b[@-_]/g;
const NON_SGR_ESCAPES = /\u001b\][\s\S]*?(?:\u0007|\u001b\\)|\u001b\[[0-?]*[ -/]*[@-ln-~]/g;

function visibleLength(s: string): number {
  return s.replace(SGR_ONLY, "").length;
}

function sliceAfterVisible(s: string, skip: number): string {
  if (skip <= 0) return s;
  let seen = 0;
  let i = 0;
  while (i < s.length && seen < skip) {
    if (s[i] === "\u001b" && i + 1 < s.length && s[i + 1] === "[") {
      const m = s.indexOf("m", i + 2);
      if (m >= 0) {
        i = m + 1;
        continue;
      }
    }
    seen++;
    i++;
  }
  return s.slice(i);
}

function applyCarriageReturns(line: string): string {
  if (!line.includes("\r")) return line;
  let acc = "";
  for (const p of line.split("\r")) {
    if (p.length === 0) continue;
    const pVis = visibleLength(p);
    acc = pVis >= visibleLength(acc) ? p : p + sliceAfterVisible(acc, pVis);
  }
  return acc;
}

function emptyStyle(): TerminalSpanStyle {
  return { color: null, bold: false, dim: false, italic: false, underline: false };
}

function isStyleEmpty(s: TerminalSpanStyle): boolean {
  return s.color === null && !s.bold && !s.dim && !s.italic && !s.underline;
}

function applySgr(codes: readonly number[], current: TerminalSpanStyle): TerminalSpanStyle {
  if (codes.length === 0) return emptyStyle();
  let next: TerminalSpanStyle = { ...current };
  for (let i = 0; i < codes.length; i++) {
    const c = codes[i];
    if (c === 0) next = emptyStyle();
    else if (c === 1) next.bold = true;
    else if (c === 2) next.dim = true;
    else if (c === 3) next.italic = true;
    else if (c === 4) next.underline = true;
    else if (c === 22) {
      next.bold = false;
      next.dim = false;
    } else if (c === 23) next.italic = false;
    else if (c === 24) next.underline = false;
    else if (c === 39) next.color = null;
    else if (c === 38 && i + 2 < codes.length && codes[i + 1] === 5) {
      next.color = xterm256Color(codes[i + 2]);
      i += 2;
    } else if (c === 38 && i + 4 < codes.length && codes[i + 1] === 2) {
      next.color = {
        kind: "rgb",
        r: clampByte(codes[i + 2]),
        g: clampByte(codes[i + 3]),
        b: clampByte(codes[i + 4]),
      };
      i += 4;
    } else {
      const named = ansiNamedColor(c);
      if (named) next.color = named;
    }
  }
  return next;
}

function looksLikeUnifiedDiff(lines: readonly string[]): boolean {
  let markers = 0;
  let addOrDel = 0;
  for (const l of lines.slice(0, 80)) {
    if (l.startsWith("@@ ") || l.startsWith("diff --git ") || l.startsWith("--- ") || l.startsWith("+++ ")) {
      markers++;
    } else if ((l.startsWith("+") && !l.startsWith("+++")) || (l.startsWith("-") && !l.startsWith("---"))) {
      addOrDel++;
    }
  }
  if (markers > 0) return true;
  if (addOrDel < 2) return false;
  return lines.every((l) => l.length === 0 || " +-@\\".includes(l[0]));
}

export function stripTerminalEscapes(raw: string): string {
  return raw
    .replace(/\r\n/g, "\n")
    .replace(ALL_ESCAPES, "")
    .split("\n")
    .map((l) => applyCarriageReturns(l))
    .join("\n");
}

export function parseTerminalLines(raw: string): TerminalLine[] {
  const csiOnly = raw.replace(/\r\n/g, "\n").replace(NON_SGR_ESCAPES, "");
  const rawLines = csiOnly.split("\n").map((l) => applyCarriageReturns(l));
  const hasAnsi = csiOnly.includes("\u001b[");
  const isDiff = !hasAnsi && looksLikeUnifiedDiff(rawLines);
  let style = emptyStyle();
  return rawLines.map((line) => {
    if (!hasAnsi) {
      let diff: TerminalDiffKind | null = null;
      if (isDiff) {
        if (line.startsWith("@@ ")) diff = "hunk";
        else if (line.startsWith("+++ ") || line.startsWith("--- ") || line.startsWith("diff --git ")) diff = "meta";
        else if (line.startsWith("+")) diff = "add";
        else if (line.startsWith("-")) diff = "del";
      }
      return { diff, spans: [{ text: line, style: null }] };
    }
    const spans: TerminalSpan[] = [];
    const re = new RegExp(SGR_ONLY.source, "g");
    let pos = 0;
    let m: RegExpExecArray | null;
    while ((m = re.exec(line)) !== null) {
      if (m.index > pos) {
        spans.push({ text: line.slice(pos, m.index), style: isStyleEmpty(style) ? null : { ...style } });
      }
      const rawCodes = m[1];
      const codes =
        rawCodes.length === 0
          ? []
          : rawCodes
              .split(";")
              .map((s) => (s.length === 0 ? 0 : Number.parseInt(s, 10)))
              .filter((n) => Number.isFinite(n));
      style = applySgr(codes, style);
      pos = m.index + m[0].length;
    }
    if (pos < line.length || spans.length === 0) {
      spans.push({ text: line.slice(pos), style: isStyleEmpty(style) ? null : { ...style } });
    }
    return { diff: null, spans };
  });
}
