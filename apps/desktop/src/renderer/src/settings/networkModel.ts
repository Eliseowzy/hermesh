import type { MessageInitShape } from "@bufbuild/protobuf";
import type { TFunction } from "i18next";
import type { NetworkProxyConfigSchema, ProxyMode } from "@hermesh/proto/identity";
import type { Machine } from "@hermesh/proto/local";
import type { NetworkProxyStatus } from "@hermesh/proto/machine";

export type NetworkProxyConfigInput = MessageInitShape<typeof NetworkProxyConfigSchema>;

// Typed numeric constants matching ProxyMode so Node's strip-only test runner does not load TS enums.
export const PROXY_MODE = {
  UNSPECIFIED: 0 as ProxyMode.UNSPECIFIED,
  SYSTEM: 1 as ProxyMode.SYSTEM,
  CUSTOM: 2 as ProxyMode.CUSTOM,
  DIRECT: 3 as ProxyMode.DIRECT,
} as const;

export const BUILTIN_LOOPBACK = new Set(["localhost", "127.0.0.1", "::1", "[::1]"]);
export const DOMESTIC_DIRECT_AGENTS = new Set(["deepseek", "kimi", "qwen", "qwenpaw", "codebuddy", "minimax"]);

const BYPASS_TOKEN_RE = /^[A-Za-z0-9._:*\-[\]/]+$/;

export type NormalizedProxyUrl =
  | { ok: true; url: string; username: string; password: string }
  | { ok: false };

/**
 * Validates and normalizes a proxy server URL using the exact rules of Go's
 * netproxy.ParseServerURL: bare host:port defaults to http://, embedded
 * user:pass@ credentials are extracted and stripped, and paths/queries/fragments
 * or missing bare ports are rejected.
 */
export function normalizeProxyUrl(raw: string): NormalizedProxyUrl {
  const s = (raw ?? "").trim();
  if (!s || s.length > 2048 || /[\s\x00-\x1f\x7f]/.test(s)) return { ok: false };

  const hadScheme = /^[A-Za-z][A-Za-z0-9+.-]*:\/\//.test(s);
  const full = hadScheme ? s : `http://${s}`;

  let u: URL;
  try {
    u = new URL(full);
  } catch {
    return { ok: false };
  }

  const scheme = u.protocol.slice(0, -1).toLowerCase();
  let defaultPort = "";
  switch (scheme) {
    case "http":
      defaultPort = "80";
      break;
    case "https":
      defaultPort = "443";
      break;
    case "socks5":
    case "socks5h":
      defaultPort = "1080";
      break;
    default:
      return { ok: false };
  }

  if (!u.hostname) return { ok: false };
  if ((u.pathname && u.pathname !== "/") || u.search || u.hash) return { ok: false };

  // In WHATWG URL, explicit default ports (:80 on http:, :443 on https:) collapse u.port to "".
  const hostPart = full.replace(/^[A-Za-z][A-Za-z0-9+.-]*:\/\/(?:[^@/]*@)?/, "").replace(/\/$/, "");
  const explicitPortMatch = hostPart.match(/(?:\]:|:)(\d+)$/);
  const portStr = u.port || explicitPortMatch?.[1] || (hadScheme ? defaultPort : "");
  if (!portStr) return { ok: false };

  const portNum = Number(portStr);
  if (!Number.isInteger(portNum) || portNum < 1 || portNum > 65535) return { ok: false };

  let username = "";
  let password = "";
  try {
    username = u.username ? decodeURIComponent(u.username) : "";
    password = u.password ? decodeURIComponent(u.password) : "";
  } catch {
    username = u.username;
    password = u.password;
  }

  const hostWithBrackets = u.hostname.startsWith("[")
    ? u.hostname
    : u.hostname.includes(":")
      ? `[${u.hostname}]`
      : u.hostname;

  return {
    ok: true,
    url: `${scheme}://${hostWithBrackets}:${portNum}`,
    username,
    password,
  };
}

export function sanitizeBypassToken(raw: string): string {
  let s = (raw ?? "").trim();
  if (!s) return "";
  if (/^[A-Za-z][A-Za-z0-9+.-]*:\/\//.test(s)) {
    try {
      const u = new URL(s);
      if (u.host) s = u.host;
    } catch {
      // Keep original string so validation can handle it.
    }
  }
  s = s.replace(/\/+$/, "");
  if (!s || !BYPASS_TOKEN_RE.test(s)) return "";
  return s;
}

export type BypassCommitResult = {
  nextList: string[];
  flashed: "__builtin__" | string | "";
};

export function commitBypassInput(currentList: readonly string[], rawText: string): BypassCommitResult {
  const parts = String(rawText ?? "").split(/[,，;\s\n]+/);
  const nextList = [...currentList];
  let flashed = "";

  for (const part of parts) {
    const item = sanitizeBypassToken(part);
    if (!item) continue;
    const lower = item.toLowerCase();
    if (BUILTIN_LOOPBACK.has(lower)) {
      flashed = "__builtin__";
      continue;
    }
    const existing = nextList.find((x) => x.toLowerCase() === lower);
    if (existing) {
      flashed = existing;
      continue;
    }
    if (nextList.length < 64) {
      nextList.push(item);
    }
  }

  return { nextList, flashed };
}

export function shortProxyEndpoint(url?: string): string {
  return (url ?? "").replace(/^https?:\/\//i, "");
}

export type ProxyDraft = {
  mode: ProxyMode;
  url: string;
  auth: boolean;
  username: string;
  password: string;
  hasPassword: boolean;
  bypassList: string[];
};

export function draftFromStatus(st: NetworkProxyStatus | undefined, fallbackMode: ProxyMode, fallbackUrl = ""): ProxyDraft {
  const mode = !st || st.mode === PROXY_MODE.UNSPECIFIED ? fallbackMode : st.mode;
  const username = st?.username ?? "";
  const hasPassword = st?.hasPassword ?? false;
  return {
    mode,
    url: st?.url || fallbackUrl,
    auth: Boolean(username || hasPassword),
    username,
    password: "",
    hasPassword,
    bypassList: [...(st?.bypassList ?? [])],
  };
}

export function toProxyConfigInit(draft: ProxyDraft): { ok: true; config: NetworkProxyConfigInput; cleanUrl: string; normalized: ProxyDraft } | { ok: false } {
  if (draft.mode !== PROXY_MODE.CUSTOM) {
    return {
      ok: true,
      cleanUrl: "",
      normalized: { ...draft, password: "" },
      config: { mode: draft.mode },
    };
  }
  const parsed = normalizeProxyUrl(draft.url);
  if (!parsed.ok) return { ok: false };

  let auth = draft.auth;
  let username = draft.username.trim();
  let password = draft.password;
  let hasPassword = draft.hasPassword;

  if (parsed.username || parsed.password) {
    auth = true;
    if (parsed.username) username = parsed.username;
    if (parsed.password) {
      password = parsed.password;
      hasPassword = true;
    }
  }

  if (!auth) {
    username = "";
    password = "";
    hasPassword = false;
  }

  const keepPassword = Boolean(auth && !password && hasPassword && username);
  return {
    ok: true,
    cleanUrl: parsed.url,
    normalized: {
      ...draft,
      url: parsed.url,
      auth,
      username,
      password: "",
      hasPassword: Boolean(auth && username && (password || hasPassword)),
    },
    config: {
      mode: PROXY_MODE.CUSTOM,
      url: parsed.url,
      username,
      password,
      keepPassword,
      bypassList: [...draft.bypassList],
    },
  };
}

export function machineProviderOverrides(m: Machine) {
  return (m.status?.agents ?? []).filter(
    (a) => a.networkProxy && a.networkProxy.mode !== PROXY_MODE.UNSPECIFIED,
  );
}

/** Compact summary shown on the Environment home page's "Network" row. */
export function networkEntrySummary(t: TFunction<"settings">, m: Machine): string {
  const np = m.status?.networkProxy;
  const mode = !np || np.mode === PROXY_MODE.UNSPECIFIED ? PROXY_MODE.SYSTEM : np.mode;
  const overrides = machineProviderOverrides(m).length;
  const tail = overrides > 0 ? ` · ${t("network.exceptionsShort", { count: overrides })}` : "";

  if (mode === PROXY_MODE.DIRECT) return t("network.modeDirect") + tail;
  if (mode === PROXY_MODE.CUSTOM) return (shortProxyEndpoint(np?.url) || t("network.modeProxy")) + tail;
  if (np?.detectedSystemUrl) {
    return `${t("network.modeSystem")} (${shortProxyEndpoint(np.detectedSystemUrl)})` + tail;
  }
  return t("network.modeSystem") + tail;
}

/** Label inside Provider detail's "Follow Default (...)" menu choice. */
export function defaultEnvRouteLabel(t: TFunction<"settings">, m: Machine): string {
  const np = m.status?.networkProxy;
  const mode = !np || np.mode === PROXY_MODE.UNSPECIFIED ? PROXY_MODE.SYSTEM : np.mode;
  if (mode === PROXY_MODE.DIRECT) return t("network.modeDirect");
  if (mode === PROXY_MODE.CUSTOM) return shortProxyEndpoint(np?.url) || t("network.modeProxy");
  if (np?.detectedSystemUrl) return `${t("network.systemShort")} ${shortProxyEndpoint(np.detectedSystemUrl)}`;
  return t("network.modeSystem");
}

/** Short badge appended to an installed provider's subtitle in Agent Providers when overridden. */
export function providerOverrideBadge(t: TFunction<"settings">, st?: NetworkProxyStatus): string {
  if (!st || st.mode === PROXY_MODE.UNSPECIFIED) return "";
  if (st.mode === PROXY_MODE.DIRECT) return t("network.alwaysDirect");
  if (st.mode === PROXY_MODE.CUSTOM) return shortProxyEndpoint(st.url) || t("network.customProxyShort");
  return "";
}
