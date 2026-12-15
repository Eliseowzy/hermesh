// Signing in and joining (docs/desktop-app.md §5.3, docs/trusted-devices.md
// 4.1–4.2): the pure parts the app's main process and its first-run pages
// share.

import { t } from "./i18n";

/** The hosted center the app signs in to unless the person changes it. */
export const officialCenter = "https://hermesh.io";

/** A hermesh:// link the app was opened with. */
export type AppLink =
  | { kind: "link"; code: string; owner?: string; account?: string }
  | { kind: "join"; owner: string; account?: string }
  | { kind: "wake"; code: string }
  | { kind: "share"; url: string };

/**
 * hermesh://link?code=… (the browser sign-in came back with a link code),
 * hermesh://join?owner=… (the account already has an owner: join it)
 * hermesh://wake?code=… (an agent's wake link, docs/agent-names.md §7.2)
 * or hermesh://share?… (an invite to observe a session, docs/collaboration.md §3.2:
 * the owner's kernel reads the rest; name is who made it, as the link says).
 */
export function parseAppLink(s: string): AppLink | null {
  let u: URL;
  try {
    u = new URL(s);
  } catch {
    return null;
  }
  if (u.protocol !== "hermesh:") return null;
  const owner = u.searchParams.get("owner");
  const account = u.searchParams.get("account");
  if (u.host === "link") {
    const code = u.searchParams.get("code");
    return code ? { kind: "link", code, ...(owner && { owner }), ...(account && { account }) } : null;
  }
  if (u.host === "join") {
    return owner ? { kind: "join", owner, ...(account && { account }) } : null;
  }
  if (u.host === "wake") {
    const code = u.searchParams.get("code");
    return code ? { kind: "wake", code } : null;
  }
  // A name in it (older apps wrote one) is not used: who made the link is
  // what the center says (PreviewShareInvite).
  if (u.host === "share") return u.searchParams.get("offer") ? { kind: "share", url: s } : null;
  return null;
}

/** RFC 7636 S256: base64url(SHA-256(verifier)), as the center checks it. */
export async function pkceChallenge(verifier: string): Promise<string> {
  const h = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(verifier)));
  return base64url(h);
}

function base64url(b: Uint8Array): string {
  return btoa(String.fromCharCode(...b)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

/** A center's address without a trailing slash; throws if it is not an http(s) URL. */
export function centerBase(center: string): string {
  const s = center.trim().replace(/\/+$/, "");
  let u: URL;
  try {
    u = new URL(s);
  } catch {
    throw new Error(t("signin.badCenter", { center }));
  }
  if ((u.protocol !== "https:" && u.protocol !== "http:") || !u.host) throw new Error(t("signin.badCenter", { center }));
  return s;
}

/** A root key's platform, by Node's name for the OS. */
export function rootPlatform(nodePlatform: string): string {
  return nodePlatform === "darwin" ? "macos" : nodePlatform === "win32" ? "windows" : "linux";
}

/**
 * The page the browser sign-in starts on. owners: the owners a device signed out of, to sign
 * in to again (docs/trusted-devices.md §4.8): the center hands the link code straight back for one.
 */
export function appLoginURL(center: string, challenge: string, owners: string[] = [], another = false): string {
  const more = owners.length ? `&owners=${encodeURIComponent(owners.join(","))}` : "";
  return `${centerBase(center)}/app-login?challenge=${encodeURIComponent(challenge)}${more}${another ? "&another=1" : ""}`;
}

/** Where a center publishes its connect URL. */
export function discoveryURL(center: string): string {
  return `${centerBase(center)}/.well-known/hermesh.json`;
}

/**
 * Where a center's devices connect, from its answer to discoveryURL (as in
 * internal/connaddr): a center that publishes none (404, or no
 * connect_url) is its own. The answer is trusted no more than routing, but
 * it must be a bare origin, and https unless the center itself is http.
 */
export function connectURLFrom(center: string, status: number, body: string): string {
  const base = centerBase(center);
  if (status === 404) return base;
  if (status !== 200) throw new Error(t("signin.httpStatus", { url: discoveryURL(center), status }));
  let doc: { connect_url?: unknown };
  try {
    doc = JSON.parse(body);
  } catch {
    throw new Error(t("signin.notJson", { url: discoveryURL(center) }));
  }
  const s = typeof doc?.connect_url === "string" ? doc.connect_url : "";
  if (s === "") return base;
  const bad = new Error(t("signin.badConnectURL", { url: s }));
  let u: URL;
  try {
    u = new URL(s);
  } catch {
    throw bad;
  }
  const scheme = u.protocol.slice(0, -1);
  const okScheme = scheme === "https" || (scheme === "http" && base.startsWith("http://"));
  if (!okScheme || !u.host || s.includes("?") || s.includes("#") || u.pathname.replace(/\//g, "") !== "") throw bad;
  return `${scheme}://${u.host}`;
}

/**
 * A connection address, "relay.example.com/o_…": where devices connect and
 * the owner, as internal/connaddr parses it.
 */
export function parseConnectAddress(s: string): { relay: string; owner: string } | null {
  let t = s.trim();
  if (t === "") return null;
  if (!t.includes("://")) t = "https://" + t;
  let u: URL;
  try {
    u = new URL(t);
  } catch {
    return null;
  }
  if (u.protocol !== "https:" && u.protocol !== "http:") return null;
  const path = u.pathname.replace(/^\/+|\/+$/g, "");
  const i = path.lastIndexOf("/");
  const owner = path.slice(i + 1);
  if (!owner.startsWith("o_") || owner.length !== 26) return null;
  const prefix = i > 0 ? "/" + path.slice(0, i) : "";
  return { relay: `${u.protocol}//${u.host}${prefix}`, owner };
}

/** What a project id may have: letters of any script that are not upper case, with their marks, digits and ._- (as pkg/identity/projectid.go). */
const projectIdChar = /^(?!\p{Variation_Selector})[\p{Ll}\p{Lo}\p{Lm}\p{Mn}\p{Mc}\p{Nd}._-]$/u;

/**
 * A project id for a folder the person picked: its name, made safe and unique. anyScript: its machine takes letters
 * of any script (namesInAnyScript); an older one only a-z.
 */
export function projectIdFromFolder(name: string, taken: ReadonlySet<string>, anyScript: boolean): string {
  const ok = (c: string) => projectIdChar.test(c) && (anyScript || c < "\x80");
  let s = [...name.toLowerCase().normalize("NFC")].map((c) => (ok(c) ? c : "-")).join("");
  s = s.replace(/^[^\p{L}\p{Nd}]+/u, "");
  if (s === "") s = "project";
  s = [...s].slice(0, 60).join("");
  let id = s;
  // "scratch" is each machine's temporary workspace for threads (docs/thread-composer.md §3.2).
  for (let n = 2; taken.has(id) || id === "scratch"; n++) id = `${s}-${n}`;
  return id;
}
