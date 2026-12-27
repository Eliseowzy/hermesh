// Deep links, OAuth PKCE (pure sync SHA-256 for ArkJS), relay/proxy/wake parsers,
// and Overview NeedsDeck, GuideStep, LinkMap, AgentLimits & Usage projections.

import type { MessageInitShape } from "@bufbuild/protobuf";
import { PairingKind } from "@hermesh/proto/identity";
import type {
  Client,
  Machine,
  QueryWorkRequestSchema,
  QueryWorkResponse,
} from "@hermesh/proto/local";
import type { Session } from "@hermesh/proto/session";
import { agentLimits, limitLow, type LimitShown } from "@hermesh/core/limits";
import { pairingCheckCode, pairingTitle } from "@hermesh/core/notices";
import { asksOf } from "@hermesh/core/published";
import {
  dateOf,
  displayTitle,
  isActive,
  isHerConversation,
  pendingQuestion,
  updatedDate,
} from "@hermesh/core/sessions";
import { agoText, listTime } from "@hermesh/core/text";
import {
  appLoginURL,
  connectURLFrom,
  parseAppLink,
  parseConnectAddress,
} from "@hermesh/core/signin";
import { quickChoice, teamState, type TeamState } from "@hermesh/core/team";
import {
  usageChoices,
  usageMenusRequest,
  usagePage,
  usagePageRequest,
  usageParts,
  usageWeeksRequest,
  usageYear,
  type UsageChoice,
  type UsageFilter,
  type UsageGroup,
  type UsageRange,
} from "@hermesh/core/usage";
import { withKnownState, type World } from "@hermesh/core/world";
import { tokensText } from "@hermesh/her-client";
import { base64Decode, base64Encode, sha256, utf8Bytes } from "./sha256.ts";
import { codingAgentTitle } from "./signingPreview.ts";
import {
  L,
  currentBcp47Locale,
  currentLanguage,
  formatDateTime,
  sessionsL,
} from "./strings.ts";

// --- 1. Deep Links, OAuth PKCE & Connection Parsers ---

export type ParsedDeepLinkKind =
  | "pairing"
  | "shareInvite"
  | "joinInvite"
  | "oauthLink"
  | "oauthJoin"
  | "wake"
  | "unknown";

export interface ParsedDeepLinkDto {
  kind: ParsedDeepLinkKind;
  code: string;
  url: string;
  relay: string;
  owner: string;
  key: string;
  name: string;
  account: string;
}

export interface PkcePairDto {
  verifier: string;
  challenge: string;
}

export interface RelayConnectAddressDto {
  relay: string;
  owner: string;
}

export interface NormalizedProxyUrlDto {
  ok: boolean;
  url: string;
  username: string;
  password: string;
  hasEmbeddedAuth: boolean;
  error: string;
}

export interface WakeWebhookPartsDto {
  url: string;
  bearerKey: string;
}

const PAIRING_CODE_RE = /^[0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4}$/;
const BASE64URL_RE = /^[A-Za-z0-9_-]+={0,2}$/;
const IPV4_RE = /^((25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)$/;
const IPV6_CHARS_RE = /^[0-9a-fA-F:.%]+$/;
const SCHEME_RE = /^[A-Za-z][A-Za-z0-9+.-]*$/;
const BYPASS_ALLOWED_RE = /^[A-Za-z0-9._:*\-[\]/]+$/;
const WEBHOOK_URL_RE = /https?:\/\/[^\s"'<>]+/;
const WEBHOOK_LABELS = new Set([
  "post",
  "to",
  "key",
  "header",
  "authorization:",
  "authorization",
  "bearer",
]);
const BUILTIN_LOOPBACK_HOSTS = new Set(["localhost", "127.0.0.1", "::1", "[::1]"]);
const REPORTING_LIMIT_AGENTS = new Set(["claude", "codex", "antigravity"]);
const GOOGLE_HARNESS_AGENTS = new Set(["gemini"]);
const CODING_AGENT_ORDER = ["claude", "codex", "antigravity", "cursor", "opencode", "gemini"] as const;

const USAGE_PART_HEX_LIGHT = ["#2A78D6", "#EB6834", "#1BAF7A", "#EDA100", "#E87BA4", "#008300"] as const;
const USAGE_PART_HEX_DARK = ["#3987E5", "#D95926", "#199E70", "#C98500", "#D55181", "#0CA30C"] as const;

function base64UrlNoPad(bytes: Uint8Array): string {
  return base64Encode(bytes).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function emptyDeepLink(rawUrl: string): ParsedDeepLinkDto {
  return {
    kind: "unknown",
    code: "",
    url: rawUrl,
    relay: "",
    owner: "",
    key: "",
    name: "",
    account: "",
  };
}

function normalizeBarePairingCode(input: string): string | null {
  const upper = input.trim().toUpperCase();
  return PAIRING_CODE_RE.test(upper) ? upper : null;
}

function safePercentDecode(raw: string): string {
  if (!raw.includes("%")) return raw;
  try {
    return decodeURIComponent(raw);
  } catch {
    const bytes: number[] = [];
    let i = 0;
    while (i < raw.length) {
      if (raw[i] === "%" && i + 2 < raw.length && /^[0-9a-fA-F]{2}$/.test(raw.slice(i + 1, i + 3))) {
        bytes.push(Number.parseInt(raw.slice(i + 1, i + 3), 16));
        i += 3;
      } else {
        const enc = utf8Bytes(raw[i] ?? "");
        for (const b of enc) bytes.push(b);
        i += 1;
      }
    }
    return new TextDecoder().decode(new Uint8Array(bytes));
  }
}

function parseQueryMap(rawQuery: string): Map<string, string> {
  const out = new Map<string, string>();
  const clean = rawQuery.replace(/^[?#]/, "");
  if (!clean) return out;
  for (const part of clean.split("&")) {
    if (!part) continue;
    const eq = part.indexOf("=");
    const rawKey = eq < 0 ? part : part.slice(0, eq);
    const rawVal = eq < 0 ? "" : part.slice(eq + 1);
    const key = safePercentDecode(rawKey.replace(/\+/g, " "));
    const val = safePercentDecode(rawVal.replace(/\+/g, " "));
    if (!out.has(key)) {
      out.set(key, val);
    }
  }
  return out;
}

interface RawUriParts {
  scheme: string;
  host: string;
  path: string;
  query: string;
  fragment: string;
}

function splitRawUri(s: string): RawUriParts | null {
  const colonSlash = s.indexOf("://");
  if (colonSlash <= 0) return null;
  const scheme = s.slice(0, colonSlash).toLowerCase();
  if (!SCHEME_RE.test(scheme)) return null;
  let rest = s.slice(colonSlash + 3);
  let fragment = "";
  const hashIdx = rest.indexOf("#");
  if (hashIdx >= 0) {
    fragment = rest.slice(hashIdx + 1);
    rest = rest.slice(0, hashIdx);
  }
  let query = "";
  const qIdx = rest.indexOf("?");
  if (qIdx >= 0) {
    query = rest.slice(qIdx + 1);
    rest = rest.slice(0, qIdx);
  }
  const slashIdx = rest.indexOf("/");
  const host = slashIdx >= 0 ? rest.slice(0, slashIdx) : rest;
  const path = slashIdx >= 0 ? rest.slice(slashIdx) : "";
  return { scheme, host, path, query, fragment };
}

function decodeJoinInviteParams(rawParams: string, originalUrl: string): ParsedDeepLinkDto | null {
  if (!rawParams) return null;
  const items = parseQueryMap(rawParams);
  const relay = (items.get("relay") ?? "").trim();
  const owner = (items.get("owner") ?? "").trim();
  const rawKey = (items.get("key") ?? "").trim();
  const name = items.get("name") ?? "";
  if (!relay || !owner.startsWith("o_") || !rawKey || !BASE64URL_RE.test(rawKey)) {
    return null;
  }
  const keyBytes = base64Decode(rawKey);
  if (keyBytes.length < 16) {
    return null;
  }
  return {
    kind: "joinInvite",
    code: "",
    url: originalUrl,
    relay,
    owner,
    key: base64UrlNoPad(keyBytes),
    name,
    account: "",
  };
}

export function parseHermeshDeepLink(rawUri: string): ParsedDeepLinkDto {
  const trimmed = rawUri.trim();
  if (!trimmed) {
    return emptyDeepLink("");
  }

  const bareCode = normalizeBarePairingCode(trimmed);
  if (bareCode) {
    return {
      ...emptyDeepLink(trimmed),
      kind: "pairing",
      code: bareCode,
    };
  }

  const parts = splitRawUri(trimmed);
  if (!parts) {
    return emptyDeepLink(trimmed);
  }

  if (parts.scheme === "hermesh") {
    const host = parts.host.toLowerCase();
    const query = parseQueryMap(parts.query);

    if (host === "pair") {
      const code = normalizeBarePairingCode(query.get("code") ?? "");
      if (code) {
        return { ...emptyDeepLink(trimmed), kind: "pairing", code };
      }
      return emptyDeepLink(trimmed);
    }

    if (host === "invite") {
      return decodeJoinInviteParams(parts.query, trimmed) ?? emptyDeepLink(trimmed);
    }

    if (host === "share") {
      if (parts.query.length > 0) {
        return { ...emptyDeepLink(trimmed), kind: "shareInvite" };
      }
      return emptyDeepLink(trimmed);
    }

    const appLink = parseAppLink(trimmed);
    if (appLink) {
      switch (appLink.kind) {
        case "link":
          return {
            ...emptyDeepLink(trimmed),
            kind: "oauthLink",
            code: appLink.code,
            owner: appLink.owner ?? "",
            account: appLink.account ?? "",
          };
        case "join":
          if (!appLink.owner.startsWith("o_")) return emptyDeepLink(trimmed);
          return {
            ...emptyDeepLink(trimmed),
            kind: "oauthJoin",
            owner: appLink.owner,
            account: appLink.account ?? "",
          };
        case "wake":
          return {
            ...emptyDeepLink(trimmed),
            kind: "wake",
            code: appLink.code,
          };
        case "share":
          return {
            ...emptyDeepLink(trimmed),
            kind: "shareInvite",
          };
      }
    }

    // Fallback for custom scheme hosts when global URL treats non-special schemes differently
    if (host === "link") {
      const code = query.get("code") ?? "";
      if (code) {
        return {
          ...emptyDeepLink(trimmed),
          kind: "oauthLink",
          code,
          owner: query.get("owner") ?? "",
          account: query.get("account") ?? "",
        };
      }
    } else if (host === "join") {
      const owner = query.get("owner") ?? "";
      if (owner.startsWith("o_")) {
        return {
          ...emptyDeepLink(trimmed),
          kind: "oauthJoin",
          owner,
          account: query.get("account") ?? "",
        };
      }
    } else if (host === "wake") {
      const code = query.get("code") ?? "";
      if (code) {
        return { ...emptyDeepLink(trimmed), kind: "wake", code };
      }
    }
    return emptyDeepLink(trimmed);
  }

  if (parts.scheme === "https" || parts.scheme === "http") {
    if (!parts.host) {
      return emptyDeepLink(trimmed);
    }
    const pathSegments = parts.path.split("/").filter((seg) => seg.length > 0);
    if (pathSegments.length === 2 && pathSegments[0] === "p") {
      const code = normalizeBarePairingCode(pathSegments[1] ?? "");
      if (code) {
        return { ...emptyDeepLink(trimmed), kind: "pairing", code };
      }
    }
    if (parts.scheme === "https" && pathSegments.length === 1 && pathSegments[0] === "s" && parts.fragment.length > 0) {
      return { ...emptyDeepLink(trimmed), kind: "shareInvite" };
    }
    if (parts.scheme === "https" && pathSegments.length === 1 && pathSegments[0] === "j") {
      return decodeJoinInviteParams(parts.fragment, trimmed) ?? emptyDeepLink(trimmed);
    }
  }

  return emptyDeepLink(trimmed);
}

export function createPkcePair(randomBytes32: Uint8Array): PkcePairDto {
  const seed = randomBytes32.length >= 32 ? randomBytes32 : sha256(randomBytes32);
  const verifier = base64UrlNoPad(seed);
  const challenge = base64UrlNoPad(sha256(utf8Bytes(verifier)));
  return { verifier, challenge };
}

export function buildHostedLoginUrl(
  center: string,
  challenge: string,
  resumeOwners?: readonly string[],
  another?: boolean,
): string {
  return appLoginURL(center, challenge, resumeOwners ? [...resumeOwners] : [], another === true);
}

export function resolveConnectUrlFromWellKnown(center: string, httpStatus: number, body: string): string {
  return connectURLFrom(center, httpStatus, body);
}

export function parseRelayConnectAddress(input: string): RelayConnectAddressDto | null {
  return parseConnectAddress(input);
}

function extractAddressHost(address: string): string {
  let s = address.trim();
  const schemeIdx = s.indexOf("://");
  if (schemeIdx >= 0) {
    s = s.slice(schemeIdx + 3);
  }
  const slashIdx = s.indexOf("/");
  if (slashIdx >= 0) {
    s = s.slice(0, slashIdx);
  }
  if (s.startsWith("[")) {
    const end = s.indexOf("]");
    if (end > 0) {
      return s.slice(1, end);
    }
  }
  const colon = s.lastIndexOf(":");
  return colon >= 0 ? s.slice(0, colon) : s;
}

function isIpLiteral(host: string): boolean {
  if (!host) return false;
  if (IPV4_RE.test(host)) return true;
  if (!host.includes(":") || !IPV6_CHARS_RE.test(host)) return false;
  const zoneStripped = host.split("%")[0] ?? "";
  const parts = zoneStripped.split(":");
  return parts.length >= 3 && parts.length <= 8;
}

export function isPlainHttpAddress(input: string): boolean {
  const s = input.trim().toLowerCase();
  if (!s) return false;
  const host = extractAddressHost(s);
  if (!(s.startsWith("http://") || (!s.includes("://") && isIpLiteral(host)))) {
    return false;
  }
  return !(host === "localhost" || host.startsWith("127.") || host === "::1");
}

export function buildJoinInviteUrl(
  relayUrl: string,
  ownerId: string,
  inviteKeyBase64Url: string,
  deviceName: string,
  consoleUrl?: string,
): string {
  const cleanKey = inviteKeyBase64Url.trim().replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  const pairs: Array<[string, string]> = [
    ["key", cleanKey],
    ...(deviceName ? [["name", deviceName] as [string, string]] : []),
    ["owner", ownerId.trim()],
    ["relay", relayUrl.trim()],
  ];
  const encoded = pairs
    .map(([k, v]) => `${encodeURIComponent(k)}=${encodeURIComponent(v)}`)
    .join("&");

  if (consoleUrl) {
    const parsedConsole = splitRawUri(consoleUrl.trim());
    if (parsedConsole && parsedConsole.scheme === "https" && parsedConsole.host.length > 0) {
      return `https://${parsedConsole.host}/j#${encoded}`;
    }
  }
  return `hermesh://invite?${encoded}`;
}

interface SplitProxyUrlParts {
  scheme: string;
  user: string | null;
  password: string | null;
  host: string;
  port: number | null;
  rest: string;
}

function splitProxyUrl(s: string): SplitProxyUrlParts | null {
  const idx = s.indexOf("://");
  if (idx <= 0) return null;
  const scheme = s.slice(0, idx);
  if (!SCHEME_RE.test(scheme)) return null;
  const after = s.slice(idx + 3);
  let end = after.length;
  for (let i = 0; i < after.length; i++) {
    const ch = after[i];
    if (ch === "/" || ch === "?" || ch === "#") {
      end = i;
      break;
    }
  }
  const authority = after.slice(0, end);
  const at = authority.lastIndexOf("@");
  const userinfo = at >= 0 ? authority.slice(0, at) : null;
  const hostport = authority.slice(at + 1);

  let user: string | null = null;
  let password: string | null = null;
  if (userinfo !== null) {
    const colon = userinfo.indexOf(":");
    if (colon >= 0) {
      user = safePercentDecode(userinfo.slice(0, colon));
      password = safePercentDecode(userinfo.slice(colon + 1));
    } else {
      user = safePercentDecode(userinfo);
    }
  }

  let host = "";
  let portText: string | null = null;
  if (hostport.startsWith("[")) {
    const close = hostport.indexOf("]");
    if (close < 0) return null;
    host = hostport.slice(1, close);
    const tail = hostport.slice(close + 1);
    if (tail.length === 0) {
      portText = null;
    } else if (tail.startsWith(":")) {
      portText = tail.slice(1);
    } else {
      return null;
    }
  } else {
    let colons = 0;
    for (let i = 0; i < hostport.length; i++) {
      if (hostport[i] === ":") colons++;
    }
    if (colons > 1) return null;
    const colon = hostport.indexOf(":");
    if (colon >= 0) {
      host = hostport.slice(0, colon);
      portText = hostport.slice(colon + 1);
    } else {
      host = hostport;
    }
  }

  if (!host) return null;

  let port: number | null = null;
  if (portText !== null && portText.length > 0) {
    if (!/^\d+$/.test(portText)) return null;
    port = portText.length > 6 ? 999999 : Number.parseInt(portText, 10);
  }

  return {
    scheme: scheme.toLowerCase(),
    user,
    password,
    host,
    port,
    rest: after.slice(end),
  };
}

export function normalizeNetworkProxyUrl(rawUrl: string): NormalizedProxyUrlDto {
  const fail = (msg: string): NormalizedProxyUrlDto => ({
    ok: false,
    url: "",
    username: "",
    password: "",
    hasEmbeddedAuth: false,
    error: msg,
  });

  const s = rawUrl.trim();
  if (!s || utf8Bytes(s).length > 2048) {
    return fail(L("Enter a valid proxy server URL"));
  }
  for (let i = 0; i < s.length; i++) {
    const code = s.charCodeAt(i);
    if (code <= 0x20 || code === 0x7f) {
      return fail(L("Proxy URL contains invalid characters"));
    }
  }

  const hadScheme = s.includes("://");
  const u = splitProxyUrl(hadScheme ? s : `http://${s}`);
  if (!u) {
    return fail(L("Enter a valid proxy server URL"));
  }

  let defaultPort = 0;
  switch (u.scheme) {
    case "http":
      defaultPort = 80;
      break;
    case "https":
      defaultPort = 443;
      break;
    case "socks5":
    case "socks5h":
      defaultPort = 1080;
      break;
    default:
      return fail(L("Unsupported proxy protocol"));
  }

  const pathPart = u.rest.split("?")[0]?.split("#")[0] ?? "";
  if ((pathPart.length > 0 && pathPart !== "/") || u.rest.includes("?") || u.rest.includes("#")) {
    return fail(L("Proxy URL must not contain a path or query"));
  }

  const port = u.port ?? (hadScheme ? defaultPort : null);
  if (port === null || port < 1 || port > 65535) {
    return fail(L("Proxy URL must include a valid port (1–65535)"));
  }

  const formattedHost = u.host.includes(":") ? `[${u.host}]` : u.host;
  const username = u.user ?? "";
  const password = u.password ?? "";
  return {
    ok: true,
    url: `${u.scheme}://${formattedHost}:${port}`,
    username,
    password,
    hasEmbeddedAuth: username.length > 0 || password.length > 0,
    error: "",
  };
}

function sanitizeBypassEntry(raw: string): string {
  let s = raw.trim();
  if (!s) return "";
  if (s.includes("://")) {
    const parsed = splitProxyUrl(s);
    if (parsed) {
      const host = parsed.host.includes(":") ? `[${parsed.host}]` : parsed.host;
      s = parsed.port !== null ? `${host}:${parsed.port}` : parsed.host;
    }
  }
  s = s.replace(/\/+$/, "");
  if (!s || !BYPASS_ALLOWED_RE.test(s)) {
    return "";
  }
  return s;
}

export function parseProxyBypassEntries(rawText: string, existing?: readonly string[]): string[] {
  const out = [...(existing ?? [])];
  const tokens = rawText.split(/[,，;\n\r\t ]+/);
  for (const part of tokens) {
    const item = sanitizeBypassEntry(part);
    if (!item) continue;
    const lower = item.toLowerCase();
    if (BUILTIN_LOOPBACK_HOSTS.has(lower)) continue;
    if (out.some((x) => x.toLowerCase() === lower)) continue;
    if (out.length < 64) {
      out.push(item);
    }
  }
  return out;
}

export function splitWakeWebhookPaste(rawText: string): WakeWebhookPartsDto {
  const match = WEBHOOK_URL_RE.exec(rawText);
  if (!match || match.index === undefined) {
    return { url: "", bearerKey: rawText.trim() };
  }
  const url = match[0];
  const withoutUrl = `${rawText.slice(0, match.index)} ${rawText.slice(match.index + url.length)}`;
  const rest = withoutUrl
    .split(/\s+/)
    .filter((tok) => tok.length > 0)
    .filter((tok) => !WEBHOOK_LABELS.has(tok.toLowerCase()) && !/^[:：\-]+$/.test(tok));
  return {
    url,
    bearerKey: rest.at(-1) ?? "",
  };
}

// --- 2. Overview NeedsDeck, GuideStep, LinkMap & UsageLimits Projections ---

export interface NeedCardDto {
  id: string;
  kind: string;
  badge: string;
  title: string;
  subtitle: string;
  detail: string;
  primaryActionLabel: string;
  secondaryActionLabel: string;
  sessionId: string;
  machineId: string;
  pairingCode: string;
  grantId: string;
  shareLink: string;
  quickOptions: string[];
  questionRequestId: string;
  questionItemId: string;
  urgent: boolean;
  dotTone: string;
  prominent: boolean;
}

export interface OverviewNeedsOptionsDto {
  guideState: string;
  notificationsAllowed: boolean;
  hideSecondDevice: boolean;
  isDemo: boolean;
  nowMs?: number;
}

export interface GuideStepDto {
  stepIndex: number;
  totalSteps: number;
  key: string;
  title: string;
}

export function computeNextGuideStep(world: World): GuideStepDto | null {
  const steps: Array<{ key: string; title: string; done: boolean }> = [
    {
      key: "computer",
      title: L("Connect your computer"),
      done: world.machines.length > 0,
    },
    {
      key: "project",
      title: L("Add a project"),
      done: world.projects.length > 0,
    },
    {
      key: "connect",
      title: L("Connect your agent"),
      done: world.clients.some((c) => !c.revoked),
    },
    {
      key: "tryIt",
      title: L("Try it"),
      done: world.sessions.some(
        (s) => world.clients.some((c) => c.clientId === s.createdBy) && !isActive(s),
      ),
    },
  ];

  for (let i = 0; i < steps.length; i++) {
    if (!steps[i].done) {
      return {
        stepIndex: i,
        totalSteps: steps.length,
        key: steps[i].key,
        title: steps[i].title,
      };
    }
  }
  return null;
}

const VERIFIED_OAUTH_DOMAINS: Record<string, readonly string[]> = {
  Muse: ["meta.ai"],
  ChatGPT: ["chatgpt.com"],
  Claude: ["claude.ai"],
  "Grok Bot": ["cursor.com", "anysphere.cursor-mcp"],
  Cursor: ["cursor.com"],
};

export function cleanClientDisplayLabel(label: string): string {
  if (!label.endsWith(")")) return label;
  const openIdx = label.lastIndexOf(" (");
  if (openIdx <= 0) return label;
  const baseName = label.slice(0, openIdx);
  const host = label.slice(openIdx + 2, -1).toLowerCase();
  const allowed = VERIFIED_OAUTH_DOMAINS[baseName];
  if (!allowed) return label;
  if (allowed.some((d) => host === d || host.endsWith(`.${d}`))) {
    return baseName;
  }
  return label;
}

const PROMINENT_NEED_KINDS = new Set(["pairing", "proposals", "guide", "pageAsk", "question"]);

function needDotToneForKind(kind: string): "orange" | "red" | "neutral" {
  if (kind === "question" || kind === "proposals") return "orange";
  if (kind === "failed") return "red";
  return "neutral";
}

function emptyNeedCard(init: Partial<NeedCardDto> & Pick<NeedCardDto, "id" | "kind">): NeedCardDto {
  const dotTone = init.dotTone ?? needDotToneForKind(init.kind);
  const prominent = init.prominent ?? PROMINENT_NEED_KINDS.has(init.kind);
  return {
    badge: "",
    title: "",
    subtitle: "",
    detail: "",
    primaryActionLabel: "",
    secondaryActionLabel: "",
    sessionId: "",
    machineId: "",
    pairingCode: "",
    grantId: "",
    shareLink: "",
    quickOptions: [],
    questionRequestId: "",
    questionItemId: "",
    ...init,
    dotTone,
    prominent,
    urgent: dotTone !== "neutral",
  };
}

export function resolveSenderLabel(createdBy: string, clients: readonly Client[]): string {
  if (!createdBy || createdBy === "owner") return L("You");
  if (createdBy === "her") return "Her";
  const found = clients.find((c) => c.clientId === createdBy);
  if (found && found.herMachineId && found.herMachineId.length > 0) return "Her";
  const raw = found?.label || found?.spec?.label || "";
  if (raw.length > 0) return cleanClientDisplayLabel(raw);
  return createdBy.slice(0, 12);
}

function resolveMachineLabel(machineId: string, world: World): string {
  const m = world.machines.find((x) => x.machineId === machineId);
  if (m) return m.machineName || m.status?.name || machineId.slice(0, 12);
  const shared = world.sharing?.sharedWithMe.find((s) => s.machineId === machineId && s.machineName.length > 0);
  if (shared) return shared.machineName;
  return machineId.slice(0, 12);
}

function sessionListLine(s: Session, world: World): string {
  const machineName = resolveMachineLabel(s.machineId, world);
  if (isHerConversation(s)) {
    const place = s.herSource?.placeName ?? "";
    return place.length > 0 ? `${place} · ${machineName}` : machineName;
  }
  return s.projectId ? `${s.projectId} · ${machineName}` : machineName;
}

function grantDaysLeft(c: Client, nowMs: number): number {
  const exp = dateOf(c.expiresAt);
  if (!exp) return 0;
  return Math.max(0, Math.trunc((exp.getTime() - nowMs) / 86_400_000));
}

export function computeOverviewNeeds(world: World, options: OverviewNeedsOptionsDto): NeedCardDto[] {
  if (!world.loaded) return [];
  const nowMs = options.nowMs ?? Date.now();
  const nowDate = new Date(nowMs);
  const knownSessions = withKnownState(world.sessions, world.machines);
  const team = teamState(knownSessions, 0);
  const cards: NeedCardDto[] = [];

  // 1. Sessions waiting for an answer (latest first, as ordered by teamState)
  for (const s of team.waiting) {
    const q = pendingQuestion(s);
    const choice = q ? quickChoice(q) : undefined;
    const firstItem = choice ?? q?.items[0];
    const promptTitle = (firstItem ? (firstItem.text || firstItem.header) : "") || displayTitle(s);
    cards.push(
      emptyNeedCard({
        id: `q:${s.sessionId}`,
        kind: "question",
        badge: sessionsL("Waiting for you"),
        title: promptTitle,
        subtitle: displayTitle(s),
        detail: sessionListLine(s, world),
        primaryActionLabel: choice ? "" : L("Answer"),
        sessionId: s.sessionId,
        machineId: s.machineId,
        quickOptions: choice ? choice.options.map((o) => o.label) : [],
        questionRequestId: q?.questionId || s.pendingRequestId,
        questionItemId: choice?.id ?? firstItem?.id ?? "",
        dotTone: "orange",
        prominent: true,
      }),
    );
  }

  // 2. Pending pairing requests
  for (const p of world.pairings) {
    const fallbackTitle =
      p.kind === PairingKind.CLIENT
        ? L("%@ wants to connect", p.label || p.code)
        : L("%@ wants to join", p.label || p.code);
    const rawTitle = pairingTitle(p);
    cards.push(
      emptyNeedCard({
        id: `p:${p.code}`,
        kind: "pairing",
        badge: L("Pairing"),
        title: rawTitle && !rawTitle.startsWith("pairing.") ? rawTitle : fallbackTitle,
        subtitle: p.label,
        detail: L("Verification code %@", pairingCheckCode(p)),
        primaryActionLabel: L("Verify"),
        pairingCode: p.code,
        urgent: true,
      }),
    );
  }

  // 3. Collaboration share requests originated on this device
  for (const r of world.sharing?.requests ?? []) {
    if (!r.here) continue;
    const person = r.requester?.name || r.requester?.accountHint || L("Collaborator");
    const targetSession = world.sessions.find((s) => s.sessionId === r.sessionId);
    const sTitle = targetSession ? displayTitle(targetSession) : "";
    cards.push(
      emptyNeedCard({
        id: `sr:${r.offerId}`,
        kind: "shareRequest",
        badge: L("Sharing"),
        title: L("%@ accepted your invite to “%@” and waits for you to confirm", person, sTitle),
        detail: r.email ? L("Invited by email · %@", r.email) : "",
        primaryActionLabel: L("Review"),
        sessionId: r.sessionId,
        machineId: r.machineId,
        urgent: true,
      }),
    );
  }

  // 4. Published web-page view requests
  for (const page of world.published?.sessions ?? []) {
    const targetSession = world.sessions.find((s) => s.sessionId === page.sessionId);
    const sTitle = targetSession ? displayTitle(targetSession) : "";
    for (const viewer of asksOf(page)) {
      const person = viewer.name || viewer.email || viewer.accountHint || L("Viewer");
      cards.push(
        emptyNeedCard({
          id: `pa:${viewer.viewerId}`,
          kind: "pageAsk",
          badge: L("Share"),
          title: L("%@ asks to view “%@”", person, sTitle),
          detail: L("Once you allow it, they can open the page."),
          primaryActionLabel: L("Review"),
          sessionId: page.sessionId,
          machineId: page.machineId,
          urgent: true,
        }),
      );
    }
  }

  // 5. Collaborator proposals waiting on the owner (sorted by updatedDate desc)
  const seenProposalIds = new Set<string>();
  const proposalSessions = [...team.waiting, ...team.running, ...team.failed, ...team.finished]
    .filter((s) => s.pendingProposals > 0 && !seenProposalIds.has(s.sessionId) && (seenProposalIds.add(s.sessionId), true))
    .sort((a, b) => updatedDate(b).getTime() - updatedDate(a).getTime());
  for (const s of proposalSessions) {
    const sTitle = displayTitle(s);
    const authors = s.pendingProposalAuthors.join(", ");
    cards.push(
      emptyNeedCard({
        id: `pr:${s.sessionId}`,
        kind: "proposals",
        badge: L("Waiting for You"),
        title: L("%lld messages wait for you", s.pendingProposals),
        subtitle: listTime(updatedDate(s), nowDate),
        detail: authors.length > 0 ? `${authors} · ${sTitle}` : sTitle,
        primaryActionLabel: L("Review"),
        sessionId: s.sessionId,
        machineId: s.machineId,
        dotTone: "orange",
        prominent: true,
      }),
    );
  }

  // 6. Incoming email share invites for this account
  for (const inv of world.sharing?.invitesForMe ?? []) {
    const person = inv.sharer?.name || inv.sharer?.accountHint || L("Someone");
    cards.push(
      emptyNeedCard({
        id: `si:${inv.offerId}`,
        kind: "shareInvite",
        badge: L("Sharing"),
        title: L("%@ invited you to collaborate on a session", person),
        detail: L("Sent to your email address. They confirm after you accept."),
        primaryActionLabel: L("Review"),
        shareLink: inv.link,
        dotTone: "neutral",
        prominent: false,
      }),
    );
  }

  // 7. Failed sessions
  for (const s of team.failed) {
    cards.push(
      emptyNeedCard({
        id: `f:${s.sessionId}`,
        kind: "failed",
        badge: L("Failed"),
        title: displayTitle(s),
        subtitle: listTime(updatedDate(s), nowDate),
        detail: sessionListLine(s, world),
        primaryActionLabel: L("View"),
        sessionId: s.sessionId,
        machineId: s.machineId,
        dotTone: "red",
        prominent: false,
      }),
    );
  }

  // 8. Expiring client grants (< 7 days remaining)
  for (const c of world.clients) {
    if (c.revoked) continue;
    const exp = dateOf(c.expiresAt);
    if (!exp) continue;
    const diffSec = (exp.getTime() - nowMs) / 1000;
    if (diffSec < 7 * 86400) {
      const days = grantDaysLeft(c, nowMs);
      const label = c.label || c.spec?.label || c.clientId.slice(0, 12);
      cards.push(
        emptyNeedCard({
          id: `g:${c.grantId}`,
          kind: "expiring",
          badge: L("Grants"),
          title:
            days === 0
              ? L("“%@”’s grant ends today", label)
              : L("“%@”’s grant ends in %lld days", label, days),
          detail: L("Then it can no longer use your machines"),
          primaryActionLabel: L("Renew…"),
          grantId: c.grantId,
          urgent: false,
        }),
      );
    }
  }

  // 9. Deferred onboarding guide step
  const nextStep = options.guideState.toLowerCase() === "later" ? computeNextGuideStep(world) : null;
  if (nextStep) {
    cards.push(
      emptyNeedCard({
        id: "guide",
        kind: "guide",
        badge: L("Get Started"),
        title: nextStep.title,
        subtitle: L("Step %lld of %lld", nextStep.stepIndex + 1, nextStep.totalSteps),
        primaryActionLabel: L("Continue"),
        secondaryActionLabel: L("Hide"),
        urgent: false,
      }),
    );
  }

  // 10. Her assistant not enabled on any machine yet
  const hasHerEnv = world.machines.some((m) => m.her?.enabled === true || m.status?.her?.enabled === true);
  if (!hasHerEnv) {
    cards.push(
      emptyNeedCard({
        id: "her",
        kind: "herOff",
        badge: "Her",
        title: L("Her isn’t on"),
        detail: L("She runs on a computer of yours and leads these agents for you"),
        primaryActionLabel: L("Open"),
        urgent: false,
      }),
    );
  }

  // 11. System notifications disabled
  if (!options.isDemo && !options.notificationsAllowed) {
    cards.push(
      emptyNeedCard({
        id: "notifications",
        kind: "notificationsOff",
        badge: L("Notifications"),
        title: L("Notifications are off"),
        detail: L("You’ll see requests and questions only while Hermesh is open."),
        primaryActionLabel: L("Turn On…"),
        urgent: false,
      }),
    );
  }

  // 12. Only one trusted signing device
  const onlyDevice =
    !options.isDemo &&
    !options.hideSecondDevice &&
    world.machines.length > 0 &&
    world.devices.length === 1 &&
    world.devices[0]?.thisDevice === true;
  if (onlyDevice) {
    cards.push(
      emptyNeedCard({
        id: "device",
        kind: "secondDevice",
        badge: L("Device"),
        title: "",
        detail: L(
          "Only this device can approve. If you lose it, you’ll set up again and pair your machines and agents again.",
        ),
        primaryActionLabel: L("Add Another…"),
        secondaryActionLabel: L("Hide"),
        urgent: false,
      }),
    );
  }

  return cards;
}

// --- LinkMap 3-Column Topology & Geometry ---

export interface LinkMapBezierDto {
  fromX: number;
  fromY: number;
  c1X: number;
  c1Y: number;
  c2X: number;
  c2Y: number;
  toX: number;
  toY: number;
}

export interface LinkMapNodeDto {
  id: string;
  rawId: string;
  column: "sender" | "environment";
  kind: "sender" | "environment" | "more";
  title: string;
  moreCount: number;
  agents: string[];
  offline: boolean;
  x: number;
  y: number;
  centerY: number;
  width: number;
  height: number;
  selected: boolean;
  lit: boolean;
  activeLit: boolean;
  hubCurve: LinkMapBezierDto;
  activeCount: number;
  activeStrokeWidth: number;
}

export interface LinkMapEdgeDto {
  id: string;
  senderId: string;
  environmentId: string;
  count: number;
  strokeWidth: number;
  atWork: boolean;
  lit: boolean;
  toHub: LinkMapBezierDto;
  fromHub: LinkMapBezierDto;
}

export interface LinkMapDto {
  widthVp: number;
  heightVp: number;
  hubX: number;
  hubY: number;
  hubRadius: number;
  anyAtWork: boolean;
  pickedNodeId: string;
  pickedNodeTitle: string;
  senders: LinkMapNodeDto[];
  environments: LinkMapNodeDto[];
  nodes: LinkMapNodeDto[];
  edges: LinkMapEdgeDto[];
  filteredSessionIds: string[];
}

const LINK_MAP_MAX_SIDE = 6;
const LINK_MAP_OWNER = "owner";

function linkMapStrokeWidth(count: number): number {
  return Math.min(2.8, 1.5 + 0.55 * Math.log2(Math.max(count, 1)));
}

function roundHalfAway(v: number): number {
  return v < 0 ? -Math.floor(-v + 0.5) : Math.floor(v + 0.5);
}

function makeBezier(fromX: number, fromY: number, toX: number, toY: number): LinkMapBezierDto {
  const k = (toX - fromX) * 0.55;
  return {
    fromX,
    fromY,
    c1X: fromX + k,
    c1Y: fromY,
    c2X: toX - k,
    c2Y: toY,
    toX,
    toY,
  };
}

function senderNodeId(clientId: string): string {
  return `s:${clientId}`;
}

function envNodeId(machineId: string): string {
  return `e:${machineId}`;
}

function sessionsThroughNode(nodeId: string, team: TeamState): Session[] {
  const ordered = [...team.waiting, ...team.failed, ...team.running, ...team.finished];
  return ordered.filter(
    (s) => senderNodeId(s.createdBy) === nodeId || envNodeId(s.machineId) === nodeId,
  );
}

export function computeLinkMap(world: World, widthVp: number, pickedNodeId: string): LinkMapDto {
  const safeWidth = Math.max(240, widthVp);
  const knownSessions = withKnownState(world.sessions, world.machines);
  const team = teamState(knownSessions, 0);
  const unsettled = [...team.running, ...team.waiting, ...team.failed];

  const countBySender = new Map<string, number>();
  for (const s of unsettled) {
    countBySender.set(s.createdBy, (countBySender.get(s.createdBy) ?? 0) + 1);
  }

  const rawSenders: Array<{ clientId: string; title: string; idx: number }> = world.clients
    .filter((c) => !c.revoked)
    .map((c, idx) => ({
      clientId: c.clientId,
      title: resolveSenderLabel(c.clientId, world.clients),
      idx,
    }));

  if ((countBySender.get(LINK_MAP_OWNER) ?? 0) > 0 && !rawSenders.some((x) => x.clientId === LINK_MAP_OWNER)) {
    rawSenders.push({ clientId: LINK_MAP_OWNER, title: L("You"), idx: rawSenders.length });
  }

  rawSenders.sort(
    (a, b) => (countBySender.get(b.clientId) ?? 0) - (countBySender.get(a.clientId) ?? 0) || a.idx - b.idx,
  );

  const rawEnvs = world.machines
    .map((m, idx) => ({
      machineId: m.machineId,
      title: m.machineName || m.status?.name || m.machineId.slice(0, 12),
      local: m.local,
      online: m.online || m.local,
      agents: (m.status?.agents ?? []).filter((a) => a.available && !a.disabled).map((a) => a.name),
      idx,
    }))
    .sort((a, b) => Number(b.local) - Number(a.local) || Number(b.online) - Number(a.online) || a.idx - b.idx);

  interface RawNodeSpec {
    id: string;
    rawId: string;
    column: "sender" | "environment";
    kind: "sender" | "environment" | "more";
    title: string;
    moreCount: number;
    agents: string[];
    offline: boolean;
  }

  const capSide = (items: RawNodeSpec[], moreId: string, col: "sender" | "environment"): RawNodeSpec[] => {
    if (items.length <= LINK_MAP_MAX_SIDE) return items;
    const moreCount = items.length - LINK_MAP_MAX_SIDE + 1;
    return [
      ...items.slice(0, LINK_MAP_MAX_SIDE - 1),
      {
        id: moreId,
        rawId: "",
        column: col,
        kind: "more",
        title: L("%lld more", moreCount),
        moreCount,
        agents: [],
        offline: false,
      },
    ];
  };

  const leftSpecs = capSide(
    rawSenders.map((s) => ({
      id: senderNodeId(s.clientId),
      rawId: s.clientId,
      column: "sender" as const,
      kind: "sender" as const,
      title: s.title,
      moreCount: 0,
      agents: [],
      offline: false,
    })),
    "s:…",
    "sender",
  );

  const rightSpecs = capSide(
    rawEnvs.map((e) => ({
      id: envNodeId(e.machineId),
      rawId: e.machineId,
      column: "environment" as const,
      kind: "environment" as const,
      title: e.title,
      moreCount: 0,
      agents: e.agents,
      offline: !e.online,
    })),
    "e:…",
    "environment",
  );

  const shownIds = new Set([...leftSpecs, ...rightSpecs].map((n) => n.id));
  const validPicked = pickedNodeId && shownIds.has(pickedNodeId) && !pickedNodeId.endsWith(":…") ? pickedNodeId : "";

  // Aggregate unsettled edges
  const seenSessionIds = new Set<string>();
  const edgeIndexByKey = new Map<string, number>();
  const rawEdges: Array<{ id: string; senderId: string; environmentId: string; count: number; atWork: boolean }> = [];
  for (const s of unsettled) {
    if (seenSessionIds.has(s.sessionId)) continue;
    seenSessionIds.add(s.sessionId);
    const sId = senderNodeId(s.createdBy);
    const eId = envNodeId(s.machineId);
    if (!shownIds.has(sId) || !shownIds.has(eId)) continue;
    const key = `${sId}|${eId}`;
    const existingIdx = edgeIndexByKey.get(key);
    const working = isActive(s);
    if (existingIdx !== undefined) {
      rawEdges[existingIdx].count += 1;
      rawEdges[existingIdx].atWork = rawEdges[existingIdx].atWork || working;
    } else {
      edgeIndexByKey.set(key, rawEdges.length);
      rawEdges.push({ id: key, senderId: sId, environmentId: eId, count: 1, atWork: working });
    }
  }

  // Geometry matching LinkMapLayout
  const senderWidth = Math.min(158, roundHalfAway(safeWidth * 0.325));
  const environmentWidth = Math.min(170, roundHalfAway(safeWidth * 0.34));
  const senderGap = leftSpecs.length > 2 ? 48 : 54;
  const environmentGap = 60;
  const heightVp = Math.max(leftSpecs.length * senderGap, rightSpecs.length * environmentGap, 132);
  const hubRadius = 25;
  const hubX = senderWidth + (safeWidth - senderWidth - environmentWidth) / 2;
  const hubY = heightVp / 2 - 10;
  const hubLeft = hubX - hubRadius - 3;
  const hubRight = hubX + hubRadius + 3;

  const centerYOf = (i: number, total: number, gap: number): number =>
    heightVp / 2 + (i - (total - 1) / 2) * gap;

  const allTeamSessions = [...team.waiting, ...team.failed, ...team.running, ...team.finished];
  const touchedNodes = new Set<string>();
  if (validPicked) {
    touchedNodes.add(validPicked);
    for (const s of allTeamSessions) {
      const sId = senderNodeId(s.createdBy);
      const eId = envNodeId(s.machineId);
      if (sId === validPicked || eId === validPicked) {
        touchedNodes.add(sId);
        touchedNodes.add(eId);
      }
    }
  }

  const senderYMap = new Map<string, number>();
  const envYMap = new Map<string, number>();

  const buildNodeDto = (spec: RawNodeSpec, index: number, total: number, gap: number): LinkMapNodeDto => {
    const cy = centerYOf(index, total, gap);
    const isSenderCol = spec.column === "sender";
    const w = isSenderCol ? senderWidth : environmentWidth;
    const h = spec.kind === "sender" ? 40 : spec.kind === "environment" ? 50 : 34;
    const x = isSenderCol ? 0 : safeWidth - environmentWidth;
    const y = cy - h / 2;
    const hubCurve = isSenderCol
      ? makeBezier(senderWidth, cy, hubLeft, hubY)
      : makeBezier(hubRight, hubY, safeWidth - environmentWidth, cy);

    if (isSenderCol) senderYMap.set(spec.id, cy);
    else envYMap.set(spec.id, cy);

    const touching = rawEdges.filter((e) => e.senderId === spec.id || e.environmentId === spec.id);
    const focused = touching.filter(
      (e) => !validPicked || e.senderId === validPicked || e.environmentId === validPicked,
    );
    const activeEdges = focused.length > 0 ? focused : touching;
    const activeCount = activeEdges.reduce((acc, e) => acc + e.count, 0);

    return {
      ...spec,
      x,
      y,
      centerY: cy,
      width: w,
      height: h,
      selected: validPicked === spec.id,
      lit: !validPicked || touchedNodes.has(spec.id),
      activeLit: focused.length > 0,
      hubCurve,
      activeCount,
      activeStrokeWidth: touching.length > 0 ? linkMapStrokeWidth(activeCount) : 0,
    };
  };

  const senders = leftSpecs.map((spec, i) => buildNodeDto(spec, i, leftSpecs.length, senderGap));
  const environments = rightSpecs.map((spec, i) => buildNodeDto(spec, i, rightSpecs.length, environmentGap));
  const nodes = [...senders, ...environments];

  const edges: LinkMapEdgeDto[] = [];
  for (const e of rawEdges) {
    const sy = senderYMap.get(e.senderId);
    const ey = envYMap.get(e.environmentId);
    if (sy === undefined || ey === undefined) continue;
    edges.push({
      id: e.id,
      senderId: e.senderId,
      environmentId: e.environmentId,
      count: e.count,
      strokeWidth: linkMapStrokeWidth(e.count),
      atWork: e.atWork,
      lit: !validPicked || e.senderId === validPicked || e.environmentId === validPicked,
      toHub: makeBezier(senderWidth, sy, hubLeft, hubY),
      fromHub: makeBezier(hubRight, hubY, safeWidth - environmentWidth, ey),
    });
  }

  const pickedNode = validPicked ? nodes.find((n) => n.id === validPicked) : undefined;
  const filteredSessionIds = validPicked
    ? sessionsThroughNode(validPicked, team).map((s) => s.sessionId)
    : [];

  return {
    widthVp: safeWidth,
    heightVp,
    hubX,
    hubY,
    hubRadius,
    anyAtWork: edges.some((e) => e.atWork),
    pickedNodeId: validPicked,
    pickedNodeTitle: pickedNode?.title ?? "",
    senders,
    environments,
    nodes,
    edges,
    filteredSessionIds,
  };
}

// --- Agent Rate Limits Projection ---

export interface AgentLimitBarDto {
  id: string;
  group: string;
  minutes: number;
  windowLabel: string;
  leftPercent: number;
  timeLeftPercent: number;
  resetsAtSec: number;
  resetLabel: string;
  low: boolean;
}

export interface AgentLimitCardDto {
  agent: string;
  agentTitle: string;
  machineId: string;
  machineName: string;
  observedAtSec: number;
  observedText: string;
  reportedByLine: string;
  plan: string;
  stale: boolean;
  lowestLeftPercent: number;
  hasLowWindow: boolean;
  emptyHint: string;
  bars: AgentLimitBarDto[];
}

function formatLimitWindowName(minutes: number): string {
  if (minutes === 300) return L("5-Hour Window");
  if (minutes === 10080) return L("Weekly Window");
  if (minutes < 1440) return L("%lld-Hour Window", Math.max(1, Math.trunc(minutes / 60)));
  return L("%lld-Day Window", Math.max(1, Math.trunc(minutes / 1440)));
}

function padTwo(n: number): string {
  return String(n).padStart(2, "0");
}

function sameLocalDay(a: Date, b: Date): boolean {
  return (
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate()
  );
}

function formatLimitResetText(w: LimitShown, now: Date): string {
  if (!w.resetsAt) {
    return L("Starts counting when first used");
  }
  const hhmm = `${padTwo(w.resetsAt.getHours())}:${padTwo(w.resetsAt.getMinutes())}`;
  let atText: string;
  if (sameLocalDay(w.resetsAt, now)) {
    atText = L("Resets at %@", hhmm);
  } else {
    let weekday = "";
    try {
      weekday = new Intl.DateTimeFormat(currentBcp47Locale(), { weekday: "short" }).format(w.resetsAt);
    } catch {
      weekday = w.resetsAt.toDateString().slice(0, 3);
    }
    atText = L("Resets %@ %@", weekday, hhmm);
  }
  if (w.minutes > 1440) {
    return atText;
  }
  const minsLeft = Math.max(1, Math.ceil((w.resetsAt.getTime() - now.getTime()) / 60_000));
  let leftText: string;
  if (minsLeft < 60) {
    leftText = L("%lld min left", minsLeft);
  } else if (minsLeft % 60 === 0) {
    leftText = L("%lld hr left", Math.trunc(minsLeft / 60));
  } else {
    leftText = L("%lld hr %lld min left", Math.trunc(minsLeft / 60), minsLeft % 60);
  }
  return `${atText} · ${leftText}`;
}

export function computeAgentLimits(machines: readonly Machine[], nowSec?: number): AgentLimitCardDto[] {
  const nowDate = nowSec !== undefined ? new Date(nowSec * 1000) : new Date();
  const machineNames = new Map<string, string>();
  for (const m of machines) {
    machineNames.set(m.machineId, m.machineName || m.status?.name || m.machineId.slice(0, 12));
  }

  const rawCards = agentLimits([...machines], nowDate);
  return rawCards.map((c): AgentLimitCardDto => {
    const bars: AgentLimitBarDto[] = c.windows.map((w) => ({
      id: `${w.group}/${w.minutes}`,
      group: w.group,
      minutes: w.minutes,
      windowLabel: formatLimitWindowName(w.minutes),
      leftPercent: w.left,
      timeLeftPercent: w.timeLeft,
      resetsAtSec: w.resetsAt ? Math.trunc(w.resetsAt.getTime() / 1000) : 0,
      resetLabel: formatLimitResetText(w, nowDate),
      low: w.left <= limitLow,
    }));
    const lowest = bars.length > 0 ? Math.min(...bars.map((b) => b.leftPercent)) : 101;
    const obsSec = c.observedAt ? Math.trunc(c.observedAt.getTime() / 1000) : 0;
    let emptyHint = "";
    if (bars.length === 0) {
      if (GOOGLE_HARNESS_AGENTS.has(c.agent)) {
        emptyHint = L("No official compliant quota query supported yet");
      } else if (c.stale) {
        emptyHint = L("Its windows have reset; updates after the next check or run");
      } else if (REPORTING_LIMIT_AGENTS.has(c.agent)) {
        emptyHint = L("Not read yet; shows once it’s signed in with a subscription");
      } else {
        emptyHint = L("It doesn’t report its limits");
      }
    }
    const formattedPlan = c.plan ? `${c.plan.slice(0, 1).toUpperCase()}${c.plan.slice(1)}` : "";
    const machineName = c.machineId ? (machineNames.get(c.machineId) ?? c.machineId.slice(0, 12)) : "";
    const suppressReported = GOOGLE_HARNESS_AGENTS.has(c.agent) && bars.length === 0;
    const showReported = obsSec > 0 && !suppressReported;
    const relativeAgo = showReported ? agoText(new Date(obsSec * 1000), nowDate) : "";
    const reportedByLine =
      showReported && machineName.length > 0 ? L("Reported by %@ · %@", machineName, relativeAgo) : "";
    return {
      agent: c.agent,
      agentTitle: codingAgentTitle(c.agent),
      machineId: c.machineId,
      machineName,
      observedAtSec: showReported ? obsSec : 0,
      observedText: relativeAgo,
      reportedByLine,
      plan: formattedPlan,
      stale: c.stale,
      lowestLeftPercent: lowest,
      hasLowWindow: bars.some((b) => b.low),
      emptyHint,
      bars,
    };
  });
}

// --- Usage Statistics Queries & View Projections ---

export type UsageWorkRequestInit = MessageInitShape<typeof QueryWorkRequestSchema>;

export interface UsageQueriesDto {
  pageReq: UsageWorkRequestInit;
  menusReq: UsageWorkRequestInit;
  weeksReq: UsageWorkRequestInit;
}

export interface UsageBucketDto {
  index: number;
  label: string;
  sessions: number;
  tokens: number;
  tokensText: string;
  isCurrent: boolean;
  isFuture: boolean;
}

export interface UsagePartDto {
  id: string;
  name: string;
  colorIndex: number;
  lightHex: string;
  darkHex: string;
  isOther: boolean;
  sessions: number;
  tokens: number;
  tokensText: string;
  sessionsSharePercent: number;
  tokensSharePercent: number;
  bucketSessions: number[];
  bucketTokens: number[];
}

export interface UsageFactDto {
  label: string;
  value: string;
}

export interface UsageMeasureDto {
  kind: "sessions" | "tokens";
  heading: string;
  bigValue: string;
  unitLabel: string;
  totalValue: number;
  deltaPercent: number | null;
  deltaText: string;
  nowBucketIndex: number;
  buckets: UsageBucketDto[];
  parts: UsagePartDto[];
  facts: UsageFactDto[];
}

export interface UsageHeatmapCellDto {
  col: number;
  row: number;
  dateKey: string;
  tokens: number;
  tokensText: string;
  sessions: number;
  level: number;
  inFuture: boolean;
}

export interface UsageChoiceItemDto {
  id: string;
  label: string;
  sessions: number;
  tokens: number;
  subtitle: string;
}

export interface UsageMachineChoiceDto {
  id: string;
  label: string;
  sessions: number;
  tokens: number;
  subtitle: string;
  projects: UsageChoiceItemDto[];
}

export interface UsageFilterChoicesDto {
  agents: UsageChoiceItemDto[];
  machines: UsageMachineChoiceDto[];
  clients: UsageChoiceItemDto[];
}

export interface UsageViewDto {
  range: UsageRange;
  group: UsageGroup;
  byProject: boolean;
  sessionsMeasure: UsageMeasureDto;
  tokensMeasure: UsageMeasureDto;
  weeksCount: number;
  activeDays: number;
  streakDays: number;
  total18WeeksTokens: number;
  heatmapCells: UsageHeatmapCellDto[];
  choices: UsageFilterChoicesDto;
  footerText: string;
}

export function buildUsageQueries(
  range: "today" | "week" | "month",
  group: "total" | "agent" | "place",
  filter: { agent: string; machineId: string; projectId: string; client: string },
  now?: Date,
): UsageQueriesDto {
  const today = now ?? new Date();
  const normalizedFilter: UsageFilter = {
    agent: filter.agent,
    machineId: filter.machineId,
    projectId: filter.projectId,
    client: filter.client,
  };
  return {
    pageReq: usagePageRequest(range, normalizedFilter, group, today),
    menusReq: usageMenusRequest(range, today),
    weeksReq: usageWeeksRequest(normalizedFilter, today, 18),
  };
}

function formatBusyDuration(seconds: number): string {
  const mins = Math.round(seconds / 60);
  if (mins < 1) return L("Under 1 min");
  if (mins < 60) return L("%lld min", mins);
  const h = Math.trunc(mins / 60);
  const rem = mins % 60;
  return rem === 0 ? L("%lld hr", h) : L("%lld hr %lld min", h, rem);
}

function formatDeltaLabel(range: UsageRange, delta: number | null): string {
  if (delta === null) return "";
  const prefix =
    range === "today"
      ? L("Than yesterday at this time")
      : range === "week"
        ? L("Than the 7 days before")
        : L("Than the 30 days before");
  const arrow = delta >= 0 ? "↑" : "↓";
  return `${prefix} ${arrow} ${Math.abs(delta)}%`;
}

function formatBucketLabel(index: number, totalBuckets: number, range: UsageRange, today: Date): string {
  if (range === "today") {
    return `${index}:00–${index + 1}:00`;
  }
  const d = new Date(today.getFullYear(), today.getMonth(), today.getDate() - (totalBuckets - 1 - index));
  try {
    return new Intl.DateTimeFormat(currentBcp47Locale(), {
      month: "short",
      day: "numeric",
      weekday: "short",
    }).format(d);
  } catch {
    return d.toISOString().slice(0, 10);
  }
}

function resolvePartColors(colorIndex: number): { lightHex: string; darkHex: string } {
  if (colorIndex < 0) {
    return { lightHex: "#A1A1A8", darkHex: "#6E6E75" };
  }
  const idx = colorIndex % USAGE_PART_HEX_LIGHT.length;
  return {
    lightHex: USAGE_PART_HEX_LIGHT[idx] ?? "#2A78D6",
    darkHex: USAGE_PART_HEX_DARK[idx] ?? "#3987E5",
  };
}

function formatChoiceSubtitle(c: UsageChoice, lang: string): string {
  if (c.sessions === 0 && c.tokens === 0) {
    return L("No sessions");
  }
  return L("%lld sessions · %@ token", c.sessions, tokensText(c.tokens, lang));
}

export function projectUsageView(
  pageRes: QueryWorkResponse | null | undefined,
  menusRes: QueryWorkResponse | null | undefined,
  weeksRes: QueryWorkResponse | null | undefined,
  range: "today" | "week" | "month",
  group: "total" | "agent" | "place",
  filter: { agent: string; machineId: string; projectId: string; client: string },
  machineNames: Readonly<Record<string, string>>,
  clientNames: Readonly<Record<string, string>>,
  now?: Date,
): UsageViewDto {
  const today = now ?? new Date();
  const lang = currentLanguage();
  const normalizedFilter: UsageFilter = {
    agent: filter.agent,
    machineId: filter.machineId,
    projectId: filter.projectId,
    client: filter.client,
  };

  const page = usagePage(pageRes, range, today);
  const rawParts = usageParts(pageRes, range, group, normalizedFilter, {
    agents: CODING_AGENT_ORDER,
    machines: Object.keys(machineNames),
  });
  const rawChoices = usageChoices(menusRes, normalizedFilter);
  const weeks = usageYear(weeksRes, today, 18);

  const totalTokens = page.inputTokens + page.outputTokens;
  const buckets: UsageBucketDto[] = page.buckets.map((b, idx) => ({
    index: idx,
    label: formatBucketLabel(idx, page.buckets.length, range, today),
    sessions: b.sessions,
    tokens: b.tokens,
    tokensText: tokensText(b.tokens, lang),
    isCurrent: idx === page.now,
    isFuture: idx > page.now,
  }));

  const resolvePartName = (id: string, by: "agent" | "machine" | "project"): string => {
    if (!id) return L("Other");
    switch (by) {
      case "agent":
        return codingAgentTitle(id);
      case "machine":
        return machineNames[id] ?? id.slice(0, 12);
      case "project":
        return id;
    }
  };

  const mappedParts: UsagePartDto[] = rawParts
    ? rawParts.parts.map((p) => {
        const colors = resolvePartColors(p.color);
        return {
          id: p.id,
          name: resolvePartName(p.id, rawParts.by),
          colorIndex: p.color,
          lightHex: colors.lightHex,
          darkHex: colors.darkHex,
          isOther: p.id === "",
          sessions: p.sessions,
          tokens: p.tokens,
          tokensText: tokensText(p.tokens, lang),
          sessionsSharePercent: page.sessions > 0 ? Math.round((p.sessions / page.sessions) * 100) : 0,
          tokensSharePercent: totalTokens > 0 ? Math.round((p.tokens / totalTokens) * 100) : 0,
          bucketSessions: p.buckets.map((b) => b.sessions),
          bucketTokens: p.buckets.map((b) => b.tokens),
        };
      })
    : [];

  const sessionsMeasure: UsageMeasureDto = {
    kind: "sessions",
    heading: L("Sessions"),
    bigValue: String(page.sessions),
    unitLabel: L("sessions worked"),
    totalValue: page.sessions,
    deltaPercent: page.sessionsDelta,
    deltaText: formatDeltaLabel(range, page.sessionsDelta),
    nowBucketIndex: page.now,
    buckets,
    parts: mappedParts,
    facts: [
      { label: L("Done"), value: String(page.done) },
      { label: L("Failed"), value: L("%lld turns", page.failedTurns) },
      { label: L("Time at work"), value: formatBusyDuration(page.busySeconds) },
    ],
  };

  const tokensMeasure: UsageMeasureDto = {
    kind: "tokens",
    heading: "Token",
    bigValue: tokensText(totalTokens, lang),
    unitLabel: "token",
    totalValue: totalTokens,
    deltaPercent: page.tokensDelta,
    deltaText: formatDeltaLabel(range, page.tokensDelta),
    nowBucketIndex: page.now,
    buckets,
    parts: mappedParts,
    facts: [
      { label: L("Input"), value: tokensText(page.inputTokens, lang) },
      { label: L("Output"), value: tokensText(page.outputTokens, lang) },
    ],
  };

  const heatmapCells: UsageHeatmapCellDto[] = [];
  for (let col = 0; col < weeks.weeks; col++) {
    for (let row = 0; row < 7; row++) {
      const cell = weeks.cells[col * 7 + row] ?? null;
      heatmapCells.push({
        col,
        row,
        dateKey: cell?.key ?? "",
        tokens: cell?.tokens ?? 0,
        tokensText: tokensText(cell?.tokens ?? 0, lang),
        sessions: cell?.sessions ?? 0,
        level: cell?.level ?? 0,
        inFuture: cell === null,
      });
    }
  }

  const resolveClientLabel = (id: string): string => {
    if (!id || id === "owner") return L("You");
    if (id === "her") return "Her";
    const named = clientNames[id];
    return named ? cleanClientDisplayLabel(named) : id.slice(0, 12);
  };

  const choices: UsageFilterChoicesDto = {
    agents: rawChoices.agents.map((a) => ({
      id: a.id,
      label: codingAgentTitle(a.id),
      sessions: a.sessions,
      tokens: a.tokens,
      subtitle: formatChoiceSubtitle(a, lang),
    })),
    machines: rawChoices.machines.map((m) => ({
      id: m.id,
      label: machineNames[m.id] ?? m.id.slice(0, 12),
      sessions: m.sessions,
      tokens: m.tokens,
      subtitle: formatChoiceSubtitle(m, lang),
      projects: m.projects.map((p) => ({
        id: p.id,
        label: p.id,
        sessions: p.sessions,
        tokens: p.tokens,
        subtitle: formatChoiceSubtitle(p, lang),
      })),
    })),
    clients: rawChoices.clients.map((c) => ({
      id: c.id,
      label: resolveClientLabel(c.id),
      sessions: c.sessions,
      tokens: c.tokens,
      subtitle: formatChoiceSubtitle(c, lang),
    })),
  };

  let footerText = L("Input includes each provider’s cache reads and writes.");
  const sources = pageRes?.sources ?? [];
  const syncingNames = sources
    .filter((s) => s.syncing)
    .map((s) => machineNames[s.machineId] ?? s.machineId.slice(0, 12));
  const behindSources = sources.filter((s) => !s.live && !s.syncing && s.syncedAt !== undefined);
  if (syncingNames.length > 0) {
    footerText += ` ${L("Syncing %@’s work…", syncingNames.join(", "))}`;
  } else if (behindSources.length > 0) {
    let oldestSec = Infinity;
    for (const s of behindSources) {
      const sec = Number(s.syncedAt?.seconds ?? 0n);
      if (sec > 0 && sec < oldestSec) oldestSec = sec;
    }
    if (Number.isFinite(oldestSec)) {
      const behindNames = behindSources
        .map((s) => machineNames[s.machineId] ?? s.machineId.slice(0, 12))
        .join(", ");
      footerText += ` ${L("%@ counted up to %@", behindNames, formatDateTime(oldestSec))}`;
    }
  }

  return {
    range,
    group,
    byProject: filter.machineId.length > 0 || rawChoices.machines.length === 1,
    sessionsMeasure,
    tokensMeasure,
    weeksCount: weeks.weeks,
    activeDays: weeks.active,
    streakDays: weeks.streak,
    total18WeeksTokens: weeks.total,
    heatmapCells,
    choices,
    footerText,
  };
}
