// Strict hardware-signing preview & unknown-field refusal engine (1:1 port of SigningPreview.swift / SigningPreview.kt).
// Parses the exact bytes to be signed with @bufbuild/protobuf v2, refuses any message containing unknown fields
// ($unknown) or non-canonical wire encoding, and builds human-verifiable confirmation cards.

import { fromBinary, toBinary, type DescMessage, type MessageShape } from "@bufbuild/protobuf";
import {
  AdminCommandSchema,
  AgentSpeed,
  CustodialPolicy,
  EraseOrderSchema,
  GrantSchema,
  MachineCertSchema,
  OwnerDeviceCertSchema,
  PairingKind,
  PairingRequestSchema,
  ProxyMode,
  RootCertSchema,
  RuntimeMode,
  ShareRole,
  ShareSchema,
  TaskVisibility,
  Workspace,
  type AdminCommand,
  type Grant,
  type MachineCert,
  type RootCert,
  type Share,
} from "@hermesh/proto/identity";
import type { Client, SigningRequest } from "@hermesh/proto/local";
import {
  BASE32_CROCKFORD,
  base32Encode,
  bytesEqual,
  concatBytes,
  sha256,
  utf8Bytes,
} from "./sha256.ts";
import { formatDateOnly, formatDateTime, kitL } from "./strings.ts";

export const SIGNING_TYPES = {
  OWNER_DEVICE_CERT: "hermesh.identity.v1.OwnerDeviceCert",
  ROOT_CERT: "hermesh.identity.v1.RootCert",
  PAIRING_REQUEST: "hermesh.identity.v1.PairingRequest",
  MACHINE_CERT: "hermesh.identity.v1.MachineCert",
  GRANT: "hermesh.identity.v1.Grant",
  ADMIN_COMMAND: "hermesh.identity.v1.AdminCommand",
  ERASE_ORDER: "hermesh.identity.v1.EraseOrder",
  SHARE: "hermesh.identity.v1.Share",
} as const;

export type SigningCardRowKind =
  | "Project"
  | "Machine"
  | "CodingAgent"
  | "Expires"
  | "Device"
  | "TrustedDevices"
  | "Extra";

export interface SigningCardRow {
  kind: SigningCardRowKind;
  label: string;
  value: string;
}

export interface SigningCard {
  type: string;
  title: string;
  who: string;
  code: string | null;
  lines: string[];
  rows: SigningCardRow[];
  why: string;
  warning: string | null;
  ids: string[];
}

export interface SigningCallerInfo {
  program: string | null;
  path: string;
}

export interface SigningHints {
  machineNames?: Record<string, string>;
  clients?: Record<string, Client>;
  devices?: Record<string, string> | null;
}

export interface JoinMatchInfo {
  label: string | null;
  digits: string;
  machine: boolean;
}

export type RefusalKind =
  | "MessageMismatch"
  | "UnknownType"
  | "Unparseable"
  | "UnknownFields"
  | "Unsupported";

export class SigningRefusalError extends Error {
  readonly kind: RefusalKind;
  readonly requestType: string;

  constructor(kind: RefusalKind, requestType: string) {
    super(refusalMessage(kind, requestType));
    this.name = "SigningRefusalError";
    this.kind = kind;
    this.requestType = requestType;
  }
}

export class SigningRefusalBatchError extends Error {
  readonly refusals: SigningRefusalError[];

  constructor(refusals: SigningRefusalError[]) {
    super(refusals.map((r) => r.message).join("\n"));
    this.name = "SigningRefusalBatchError";
    this.refusals = refusals;
  }
}

function refusalMessage(kind: RefusalKind, type: string): string {
  switch (kind) {
    case "MessageMismatch":
      return kitL("What would be signed doesn’t match what would be shown (%@).", type);
    case "UnknownType":
      return kitL("Hermesh doesn’t recognize this kind of request (%@).", type);
    case "Unparseable":
      return kitL("The request can’t be parsed (%@).", type);
    case "UnknownFields":
      return kitL("The request contains something Hermesh doesn’t recognize (%@). Hermesh may need an update.", type);
    case "Unsupported":
      return kitL("Hermesh can’t show this request in full (%@).", type);
  }
}

function makeRow(kind: SigningCardRowKind, value: string): SigningCardRow {
  let label: string;
  switch (kind) {
    case "Project":
      label = kitL("Projects");
      break;
    case "Machine":
      label = kitL("Machines");
      break;
    case "CodingAgent":
      label = kitL("Coding agents");
      break;
    case "Expires":
      label = kitL("Expires");
      break;
    case "Device":
      label = kitL("Device");
      break;
    case "TrustedDevices":
      label = kitL("Trusted devices");
      break;
    case "Extra":
      label = kitL("Also");
      break;
  }
  return { kind, label, value };
}

export function signingInput(type: string, body: Uint8Array): Uint8Array {
  return concatBytes(utf8Bytes("hermesh-sig-v1\x00"), utf8Bytes(type), new Uint8Array([0]), body);
}

export function keyId(spki: Uint8Array): string {
  return base32Encode(sha256(spki)).toLowerCase();
}

export function fingerprint(spki: Uint8Array): string {
  const b = keyId(spki);
  return `${b.slice(0, 4)} ${b.slice(4, 8)}`;
}

export function verificationCode(kind: PairingKind, spki: Uint8Array, ownerId: string): string {
  const d = concatBytes(
    utf8Bytes("hermesh-enroll-v1\x00"),
    new Uint8Array([kind & 0xff]),
    spki,
    utf8Bytes(ownerId),
  );
  const c = base32Encode(sha256(d), BASE32_CROCKFORD).slice(0, 12);
  return `${c.slice(0, 4)}-${c.slice(4, 8)}-${c.slice(8, 12)}`;
}

export function joinMatch(certBody: Uint8Array): string {
  const h = sha256(concatBytes(utf8Bytes("hermesh-join-match-v1\x00"), certBody));
  const num = (((h[0] & 0xff) << 8) | (h[1] & 0xff)) % 100;
  return String(num).padStart(2, "0");
}

export function hasUnknownFields(val: object | null | undefined): boolean {
  if (!val || typeof val !== "object") return false;
  if (Array.isArray(val)) {
    return val.some((item) => typeof item === "object" && item !== null && hasUnknownFields(item as object));
  }
  if (val instanceof Uint8Array) return false;
  const rec = val as Record<string, object | undefined>;
  if (Array.isArray(rec.$unknown) && rec.$unknown.length > 0) {
    return true;
  }
  for (const [k, v] of Object.entries(rec)) {
    if (k === "$typeName" || k === "$unknown" || !v || typeof v !== "object") continue;
    if (v instanceof Uint8Array) continue;
    if (hasUnknownFields(v)) return true;
  }
  return false;
}

export function strictDecode<Desc extends DescMessage>(
  req: SigningRequest,
  schema: Desc,
): MessageShape<Desc> {
  let msg: MessageShape<Desc>;
  try {
    msg = fromBinary(schema, req.body);
  } catch {
    throw new SigningRefusalError("Unparseable", req.type);
  }
  if (hasUnknownFields(msg as object)) {
    throw new SigningRefusalError("UnknownFields", req.type);
  }
  const canonical = toBinary(schema, msg);
  if (!bytesEqual(canonical, req.body)) {
    throw new SigningRefusalError("UnknownFields", req.type);
  }
  return msg;
}

export function codingAgentTitle(name: string): string {
  const map: Record<string, string> = {
    claude: "Claude Code",
    codex: "Codex",
    gemini: "Gemini CLI",
    antigravity: "Antigravity",
    cursor: "Cursor",
    copilot: "Copilot CLI",
    opencode: "OpenCode",
    qwen: "Qwen Code",
    goose: "Goose",
    omp: "OMP",
    auggie: "Augment",
    kimi: "Kimi",
    kiro: "Kiro",
    qoder: "Qoder",
    "qoder-cn": "Qoder CN",
    deepseek: "DeepSeek Harness",
    codebuddy: "CodeBuddy Code",
    minimax: "MiniMax Code",
    grok: "Grok",
  };
  return map[name] ?? name;
}

export function sanitizeSigningLabel(raw: string, fallback: string): string {
  let out = "";
  for (const ch of raw) {
    const cp = ch.codePointAt(0) ?? 0;
    if (cp === 0x09 || cp === 0x0a || cp === 0x0b || cp === 0x0c || cp === 0x0d || cp === 0x85 || cp === 0x2028 || cp === 0x2029) {
      out += " ";
      continue;
    }
    const isBidi =
      cp === 0x061c ||
      cp === 0x200e ||
      cp === 0x200f ||
      (cp >= 0x202a && cp <= 0x202e) ||
      (cp >= 0x2066 && cp <= 0x2069) ||
      cp === 0xfeff;
    const isCtrl = cp <= 0x1f || (cp >= 0x7f && cp <= 0x9f);
    if (isBidi || isCtrl) continue;
    out += ch;
  }
  const collapsed = out.trim().split(/\s+/).filter((p) => p.length > 0).join(" ");
  return collapsed.length > 0 ? collapsed : fallback;
}

function listItems(items: readonly string[]): string {
  return items.join(kitL(", "));
}

function isAllScope(ids: readonly string[]): boolean {
  return ids.length === 0 || ids.includes("*");
}

function formatScope(ids: readonly string[]): string {
  return isAllScope(ids) ? kitL("All") : listItems(ids);
}

function machineLabel(id: string, hints: SigningHints): string {
  const known = hints.machineNames?.[id];
  return known ? kitL("machine “%@”", known) : kitL("machine %@…", id.slice(0, 12));
}

function machineScope(ids: readonly string[], hints: SigningHints): string {
  return formatScope(ids.map((id) => (id === "*" ? "*" : (hints.machineNames?.[id] ?? id.slice(0, 12)))));
}

function shellQuoted(s: string): string {
  if (s.length > 0 && !/[\s"'\\\u0000-\u001f\u007f-\u009f]/.test(s)) {
    return s;
  }
  let out = '"';
  for (const ch of s) {
    const cp = ch.codePointAt(0) ?? 0;
    if (ch === '"') out += '\\"';
    else if (ch === "\\") out += "\\\\";
    else if (ch === "\n") out += "\\n";
    else if (ch === "\t") out += "\\t";
    else if (ch === "\r") out += "\\r";
    else if (cp < 0x20 || (cp >= 0x7f && cp <= 0x9f)) out += `\\u{${cp.toString(16)}}`;
    else out += ch;
  }
  return out + '"';
}

export function isReissueBatch(reqs: readonly SigningRequest[], hints: SigningHints = {}): boolean {
  if (reqs.length <= 1 || !hints.devices) return false;
  const rootReq = reqs.find((r) => r.type === SIGNING_TYPES.ROOT_CERT);
  if (!rootReq) return false;
  try {
    const c = strictDecode(rootReq, RootCertSchema);
    if (c.version <= 1n) return false;
    const keySet = new Set(c.rootKeys.map((k) => keyId(k.publicKey)));
    return Object.keys(hints.devices).some((d) => !keySet.has(d));
  } catch {
    return false;
  }
}

export function isFirstSetupBatch(reqs: readonly SigningRequest[]): boolean {
  const roots = reqs.filter((r) => r.type === SIGNING_TYPES.ROOT_CERT);
  if (roots.length !== 1) return false;
  try {
    const c = strictDecode(roots[0], RootCertSchema);
    if (c.version !== 1n || c.rootKeys.length !== 1) return false;
    const kId = keyId(c.rootKeys[0].publicKey);
    return reqs.every((r) => {
      if (r.type === SIGNING_TYPES.ROOT_CERT) return true;
      if (r.type === SIGNING_TYPES.OWNER_DEVICE_CERT) {
        return strictDecode(r, OwnerDeviceCertSchema).ownerId === c.ownerId;
      }
      if (r.type === SIGNING_TYPES.MACHINE_CERT) {
        const m = strictDecode(r, MachineCertSchema);
        return m.ownerId === c.ownerId && m.deviceKeyId === kId;
      }
      return false;
    });
  } catch {
    return false;
  }
}

export function previewSigningBatch(reqs: readonly SigningRequest[], hints: SigningHints = {}): SigningCard[] {
  const reissue = isReissueBatch(reqs, hints);
  const cards: SigningCard[] = [];
  const refusals: SigningRefusalError[] = [];
  for (const r of reqs) {
    try {
      cards.push(previewSingleRequest(r, hints, reissue));
    } catch (err) {
      if (err instanceof SigningRefusalError) {
        refusals.push(err);
      } else {
        refusals.push(new SigningRefusalError("Unsupported", r.type));
      }
    }
  }
  if (refusals.length > 0) {
    throw new SigningRefusalBatchError(refusals);
  }
  return cards;
}

export function previewSingleRequest(
  r: SigningRequest,
  hints: SigningHints = {},
  reissue: boolean = false,
): SigningCard {
  if (!bytesEqual(r.message, signingInput(r.type, r.body))) {
    throw new SigningRefusalError("MessageMismatch", r.type);
  }
  switch (r.type) {
    case SIGNING_TYPES.OWNER_DEVICE_CERT: {
      const m = strictDecode(r, OwnerDeviceCertSchema);
      return {
        type: r.type,
        title: kitL("Issue this iPhone a certificate for end-to-end connections"),
        who: "",
        code: null,
        lines: [],
        rows: [],
        why: kitL(
          "Once approved, Hermesh on this iPhone uses it for end-to-end encrypted connections to your machines, to view and manage your tasks and machines.",
        ),
        warning: null,
        ids: [
          kitL("Device name: %@", m.label),
          kitL("Fingerprint: %@", fingerprint(m.devicePublicKey)),
        ],
      };
    }
    case SIGNING_TYPES.ROOT_CERT: {
      const c = describeRootCert(strictDecode(r, RootCertSchema), hints);
      return r.confirmed ? { ...c, code: null } : c;
    }
    case SIGNING_TYPES.PAIRING_REQUEST: {
      const p = strictDecode(r, PairingRequestSchema);
      if (p.kind !== PairingKind.DEVICE) {
        throw new SigningRefusalError("Unsupported", r.type);
      }
      return {
        type: r.type,
        title: kitL("Add this iPhone to your Hermesh"),
        who: "",
        code: verificationCode(PairingKind.DEVICE, p.subjectPublicKey, p.ownerId),
        lines: [],
        rows: [],
        why: kitL(
          "This sends a join request to your existing devices. Check the same code on one of them and approve, and this iPhone becomes a trusted device.",
        ),
        warning: null,
        ids: [
          kitL("Device name: %@", p.label),
          kitL("Owner identity ID: %@", p.ownerId),
        ],
      };
    }
    case SIGNING_TYPES.MACHINE_CERT: {
      const c = describeMachineCert(strictDecode(r, MachineCertSchema), hints, reissue);
      return r.confirmed ? { ...c, code: null } : c;
    }
    case SIGNING_TYPES.GRANT: {
      const g = strictDecode(r, GrantSchema);
      if (
        !(g.taskVisibility in TaskVisibility) ||
        !(g.maxRuntimeMode in RuntimeMode)
      ) {
        throw new SigningRefusalError("Unsupported", r.type);
      }
      const c = describeGrant(g, hints, reissue);
      return r.confirmed ? { ...c, code: null } : c;
    }
    case SIGNING_TYPES.ADMIN_COMMAND:
      return describeAdminCommand(strictDecode(r, AdminCommandSchema), hints);
    case SIGNING_TYPES.SHARE: {
      const s = strictDecode(r, ShareSchema);
      const validRoles = new Set<ShareRole>([
        ShareRole.OBSERVER,
        ShareRole.COLLABORATOR,
        ShareRole.COLLABORATOR_DIRECT,
      ]);
      if (
        s.grantee.case !== "personOwnerId" ||
        s.grantee.value.length === 0 ||
        s.resource.case !== "sessionId" ||
        s.resource.value.length === 0 ||
        !validRoles.has(s.role) ||
        s.viaTeamId.length > 0
      ) {
        throw new SigningRefusalError("Unsupported", r.type);
      }
      return describeShare(s, hints);
    }
    case SIGNING_TYPES.ERASE_ORDER: {
      const e = strictDecode(r, EraseOrderSchema);
      return {
        type: r.type,
        title: kitL("Erase everything in your Hermesh"),
        who: "",
        code: null,
        lines: [],
        rows: [],
        why: kitL(
          "Once approved, Hermesh on all your trusted devices and machines, this iPhone included, erases its keys, tasks and settings, and your agents are disconnected. This can’t be undone.",
        ),
        warning: kitL("Approve only if you started erasing everything yourself."),
        ids: [
          kitL("Owner identity ID: %@", e.ownerId),
          kitL("Erase ID: %@", e.eraseId),
        ],
      };
    }
    default:
      throw new SigningRefusalError("UnknownType", r.type);
  }
}

function describeRootCert(c: RootCert, hints: SigningHints): SigningCard {
  const type = SIGNING_TYPES.ROOT_CERT;
  const keys = c.rootKeys.map((k) => ({ id: keyId(k.publicKey), key: k }));
  const names = keys.map((k) => (k.key.label.length > 0 ? k.key.label : kitL("Unnamed device")));
  if (c.version === 1n) {
    return {
      type,
      title: kitL("Create your owner identity"),
      who: "",
      code: null,
      lines: [],
      rows: [],
      why: kitL(
        "Once approved, this iPhone becomes your first trusted device; any device that joins later must be approved by a trusted device.",
      ),
      warning: null,
      ids: [
        kitL("Owner identity ID: %@", c.ownerId),
        kitL("Device name: %@", names[0] ?? ""),
      ],
    };
  }
  const lines = [kitL("Your trusted devices after this: %@", listItems(names))];
  if (c.custodialPolicy === CustodialPolicy.ALLOWED) {
    lines.push(kitL("MCP connections: on"));
  } else if (c.custodialPolicy === CustodialPolicy.DENIED) {
    lines.push(kitL("MCP connections: off"));
  }
  const devices = hints.devices;
  if (!devices) {
    return {
      type,
      title: kitL("Update your list of trusted devices"),
      who: kitL("Your trusted devices"),
      code: null,
      lines,
      rows: [],
      why: kitL("Once approved, the list above becomes your trusted devices."),
      warning: null,
      ids: [],
    };
  }
  const added = keys.find((k) => devices[k.id] === undefined);
  if (added) {
    return {
      type,
      title: kitL("Add “%@” as a trusted device", added.key.label),
      who: "",
      code: verificationCode(PairingKind.DEVICE, added.key.publicKey, c.ownerId),
      lines,
      rows: [
        makeRow("Device", added.key.label),
        makeRow("TrustedDevices", kitL("%lld in all once it joins", keys.length)),
      ],
      why: kitL(
        "Uses your owner key to make it a trusted device too, able to approve agents, machines and new devices just like this iPhone.",
      ),
      warning: kitL("Approve only if that device is in your hands."),
      ids: [],
    };
  }
  const removedIds = Object.keys(devices)
    .filter((id) => !keys.some((k) => k.id === id))
    .sort();
  if (removedIds.length > 0) {
    const label = devices[removedIds[0]] ?? removedIds[0];
    return {
      type,
      title: kitL("Remove trusted device “%@”", label),
      who: kitL("Device “%@”", label),
      code: null,
      lines,
      rows: [],
      why: kitL(
        "Once approved, it can no longer approve anything, and its own machine is removed with it; this iPhone reissues the machine and personal agent credentials it signed.",
      ),
      warning: null,
      ids: [],
    };
  }
  if (c.custodialPolicy === CustodialPolicy.ALLOWED) {
    return {
      type,
      title: kitL("Turn on MCP connections"),
      who: "",
      code: null,
      lines,
      rows: [],
      why: kitL(
        "Apps such as ChatGPT and Claude can then ask to connect through a server that holds their key. You still approve each one.",
      ),
      warning: kitL(
        "That server can act as those connections within what you approve. If it is compromised, so can an attacker.",
      ),
      ids: [],
    };
  }
  if (c.custodialPolicy === CustodialPolicy.DENIED) {
    return {
      type,
      title: kitL("Turn off MCP connections"),
      who: "",
      code: null,
      lines,
      rows: [],
      why: kitL(
        "Nothing reaches your machines by MCP any more: every MCP connection is disconnected. Agents connected by the CLI are not affected.",
      ),
      warning: null,
      ids: [],
    };
  }
  return {
    type,
    title: kitL("Update your list of trusted devices"),
    who: kitL("Your trusted devices"),
    code: null,
    lines,
    rows: [],
    why: kitL("Once approved, the list above becomes your trusted devices."),
    warning: null,
    ids: [],
  };
}

function describeMachineCert(m: MachineCert, hints: SigningHints, reissue: boolean): SigningCard {
  const type = SIGNING_TYPES.MACHINE_CERT;
  const idLine = kitL("Machine ID: %@", m.machineId);
  const knownName = hints.machineNames?.[m.machineId];
  if (knownName) {
    return {
      type,
      title: kitL("Reissue the certificate of machine “%@”", knownName),
      who: kitL("Machine “%@” (already yours)", knownName),
      code: null,
      lines: [idLine],
      rows: [],
      why: reissue
        ? kitL("Once approved, this machine stays yours, unchanged, now signed by this iPhone.")
        : kitL("Once approved, this machine stays yours."),
      warning: null,
      ids: [],
    };
  }
  if (m.deviceKeyId.length > 0) {
    return {
      type,
      title: kitL("Share the agents on this Mac"),
      who: "",
      code: null,
      lines: [],
      rows: [],
      why: kitL(
        "Once approved, trusted clients you grant access can use and control the agents on this Mac, over end-to-end encrypted connections. You can turn this off in Settings at any time.",
      ),
      warning: null,
      ids: [idLine, kitL("Fingerprint: %@", fingerprint(m.machinePublicKey))],
    };
  }
  return {
    type,
    title: kitL("Approve a new machine"),
    who: kitL("Machine ID %@…", m.machineId.slice(0, 12)),
    code: verificationCode(PairingKind.MACHINE, m.machinePublicKey, m.ownerId),
    lines: [idLine, kitL("Fingerprint: %@", fingerprint(m.machinePublicKey))],
    rows: [],
    why: kitL(
      "Once approved, this machine becomes yours, and agents you grant access can start tasks and run commands on it. Approve only if you know this machine; you can remove it later from the machine list.",
    ),
    warning: kitL("If the verification code doesn’t match, this isn’t the machine in front of you."),
    ids: [],
  };
}

function describeShare(s: Share, hints: SigningHints): SigningCard {
  const personId = s.grantee.case === "personOwnerId" ? s.grantee.value : "";
  const sessionId = s.resource.case === "sessionId" ? s.resource.value : "";
  const name = sanitizeSigningLabel(s.granteeLabel, personId);
  let roleLine: string;
  let why: string;
  switch (s.role) {
    case ShareRole.COLLABORATOR:
      roleLine = kitL("Role: collaborator — each message waits for you to send it");
      why = kitL(
        "Once approved, they can read this session in full, as it goes, and write messages to its agent. Each message waits until you send it; nothing runs before. You can change this or stop sharing at any time.",
      );
      break;
    case ShareRole.COLLABORATOR_DIRECT:
      roleLine = kitL("Role: collaborator — messages run at once");
      why = kitL(
        "Once approved, they can read this session in full, as it goes, and send messages that your agent runs at once on this machine, with your model account and this machine’s access. They can’t approve permissions or change settings. You can change this or stop sharing at any time.",
      );
      break;
    case ShareRole.OBSERVER:
    case ShareRole.UNSPECIFIED:
      roleLine = kitL("Role: observer (read only)");
      why = kitL(
        "Once approved, they can read this session in full, as it goes: the conversation, command output and code changes. They can’t send messages or change anything. You can stop sharing at any time.",
      );
      break;
  }
  const lines = [roleLine];
  if (s.notBefore) lines.push(kitL("Not before: %@", formatDateTime(s.notBefore.seconds)));
  if (s.expiresAt) lines.push(kitL("Expires: %@", formatDateTime(s.expiresAt.seconds)));
  const title =
    s.version > 1n
      ? kitL("Change sharing with “%@”", name)
      : kitL("Share a session with “%@”", name);
  return {
    type: SIGNING_TYPES.SHARE,
    title,
    who: "",
    code: null,
    lines,
    rows: [makeRow("Machine", hints.machineNames?.[s.machineId] ?? s.machineId)],
    why,
    warning: kitL("Approve only if you know this person."),
    ids: [
      kitL("Person: %@", personId),
      kitL("Session: %@", sessionId),
      kitL("Machine ID: %@", s.machineId),
    ],
  };
}

function describeGrant(g: Grant, hints: SigningHints, reissue: boolean): SigningCard {
  const type = SIGNING_TYPES.GRANT;
  const name = g.clientLabel;
  const projects = formatScope(g.projectIds);
  const machines = machineScope(g.machineIds, hints);
  const agents = formatScope(g.agents.map(codingAgentTitle));
  const expSec = g.expiresAt?.seconds ?? 0n;
  const whenText = formatDateTime(expSec);
  const day = formatDateOnly(expSec);
  const fullWarning = kitL(
    "Full trust: on the chosen machines, this personal agent can do anything you can, including reading credentials and accessing the network.",
  );
  const fpLine = kitL("Fingerprint: %@", fingerprint(g.clientPublicKey));
  const limits: string[] = [];
  if (g.taskVisibility === TaskVisibility.ALL) {
    limits.push(kitL("Can also see other personal agents’ tasks in these projects"));
  }
  if (g.maxConcurrentSessions > 0) {
    limits.push(kitL("Tasks at once: up to %lld", g.maxConcurrentSessions));
  }
  switch (g.maxRuntimeMode) {
    case RuntimeMode.SUPERVISED:
      limits.push(kitL("Autonomy limit: %@", kitL("Ask before each file change and command")));
      break;
    case RuntimeMode.AUTO_EDITS:
      limits.push(kitL("Autonomy limit: %@", kitL("Change files without asking; ask before other commands")));
      break;
    case RuntimeMode.AUTO:
      limits.push(kitL("Autonomy limit: %@", kitL("Change files and run routine checks without asking")));
      break;
    case RuntimeMode.FULL_ACCESS:
      limits.push(kitL("Autonomy limit: %@", kitL("Full access: ask before nothing")));
      break;
    case RuntimeMode.UNSPECIFIED:
      break;
  }

  const rows: SigningCardRow[] = [
    makeRow("Project", projects),
    makeRow("CodingAgent", agents),
    makeRow("Expires", kitL("Until %@", day)),
  ];
  if (!isAllScope(g.machineIds)) {
    rows.splice(1, 0, makeRow("Machine", machines));
  }
  for (const lim of limits) {
    rows.push(makeRow("Extra", lim));
  }

  let custodian = g.custodian;
  if (custodian.includes("://")) {
    const afterScheme = custodian.split("://")[1] ?? "";
    custodian = afterScheme.split("/")[0] ?? custodian;
  }
  const custody: string[] = [];
  if (custodian.length > 0) {
    const cl = kitL("Connects through %@, which holds its key", custodian);
    custody.push(cl);
    rows.push(makeRow("Extra", cl));
  }

  if (g.herMachineId.length > 0) {
    const herHost = hints.machineNames?.[g.herMachineId] ?? g.herMachineId.slice(0, 12);
    const noExpiry = expSec === 253_402_300_799n;
    const until = noExpiry ? kitL("Doesn’t expire") : kitL("Until %@", day);
    const expRowIdx = rows.findIndex((row) => row.kind === "Expires");
    if (expRowIdx >= 0) rows[expRowIdx] = makeRow("Expires", until);
    return {
      type,
      title: kitL("Let Her on %@ use your computers", herHost),
      who: "",
      code: null,
      lines: [
        kitL("Projects it can use: %@", projects),
        kitL("On these machines: %@", machines),
        kitL("Coding agents it can run: %@", agents),
        ...limits,
        noExpiry ? until : kitL("Expires: %@", whenText),
        fpLine,
      ],
      rows,
      why: kitL(
        "Her becomes one of your agents: she can start coding agents in your projects, read their tasks and answer them. It ends when you turn Her off there.",
      ),
      warning: kitL("Full trust: on these machines, a coding agent she starts can do anything you can."),
      ids: [],
    };
  }

  if (g.version <= 1n) {
    return {
      type,
      title: kitL("Approve “%@” to connect to your computer", name),
      who: "",
      code: verificationCode(PairingKind.CLIENT, g.clientPublicKey, g.ownerId),
      lines: [
        kitL("Personal agent “%@” (%@)", name, fpLine),
        kitL("Projects it can use: %@", projects),
        kitL("On these machines: %@", machines),
        kitL("Coding agents it can run: %@", agents),
        ...limits,
        ...custody,
        kitL("Expires: %@", whenText),
        fullWarning,
      ],
      rows,
      why:
        custodian.length === 0
          ? kitL("Uses your owner key to issue it an end-to-end connection grant, which you can revoke at any time.")
          : kitL(
              "Uses your owner key to issue it a connection grant, which you can revoke at any time. %@ holds this agent’s key: it can act as the agent within this access, and sees the tasks it reaches.",
              custodian,
            ),
      warning: kitL("Full trust: in the chosen projects, it can do anything you can."),
      ids: [],
    };
  }

  const cur = hints.clients?.[g.grantId];
  if (reissue && cur?.spec) {
    const wasProj = formatScope(cur.spec.projectIds);
    const wasMach = machineScope(cur.spec.machineIds, hints);
    const wasAgents = formatScope(cur.spec.agents.map(codingAgentTitle));
    if (wasProj === projects && wasMach === machines && wasAgents === agents) {
      return {
        type,
        title: kitL("Reissue the grant of “%@”", name),
        who: kitL("Personal agent “%@” (%@)", name, fpLine),
        code: null,
        lines: [
          kitL("Same access: %@; %@; expires %@", projects, agents, whenText),
          ...limits,
          kitL("Version %lld", g.version),
        ],
        rows: [],
        why: kitL("Once approved, it keeps the same access, now signed by this iPhone; the old version stops working."),
        warning: null,
        ids: [],
      };
    }
  }

  return {
    type,
    title: kitL("Change the access of personal agent “%@”", name),
    who: kitL("Personal agent “%@” (%@)", name, fpLine),
    code: null,
    lines: [
      kitL("Projects: %@", projects),
      kitL("Machines: %@", machines),
      kitL("Coding agents: %@", agents),
      ...limits,
      kitL("Expires: %@", whenText),
    ],
    rows,
    why: kitL(
      "Once approved, the new settings take effect at once (version %lld) and the old ones stop working; from then on it can act only within the new settings.",
      g.version,
    ),
    warning: fullWarning,
    ids: [],
  };
}

function describeAdminCommand(c: AdminCommand, hints: SigningHints): SigningCard {
  const type = SIGNING_TYPES.ADMIN_COMMAND;
  const target = machineLabel(c.targetMachineId, hints);
  const who = kitL("Your owner key, instructing %@", target);
  switch (c.command.case) {
    case "addProject": {
      const p = c.command.value;
      let mode: string;
      switch (p.workspace) {
        case Workspace.IN_PLACE:
          mode = kitL("In place: agents change the files in this directory directly");
          break;
        case Workspace.WORKTREE:
          mode = kitL("A separate git worktree for each task; the directory itself is left alone");
          break;
        case Workspace.UNSPECIFIED:
          mode = kitL("Separate worktrees for git repositories; other directories in place");
          break;
        default:
          throw new SigningRefusalError("Unsupported", type);
      }
      const lines = [kitL("Project: %@", p.projectId), kitL("Directory: %@", p.path), kitL("Workspace: %@", mode)];
      if (p.defaultBaseRef.length > 0) lines.push(kitL("Base branch: %@", p.defaultBaseRef));
      if (p.description.length > 0) lines.push(kitL("Description: %@", p.description));
      return {
        type,
        title: kitL("Add project “%@” to %@", p.projectId, target),
        who,
        code: null,
        lines,
        rows: [],
        why: kitL(
          "Once approved, the machine registers the directory as a project, where personal agents with access can start tasks and read and write files.",
        ),
        warning: null,
        ids: [],
      };
    }
    case "setProjectGroup": {
      const g = c.command.value;
      const lines = [kitL("Repositories: %@", listItems(g.members.map((m) => m.projectId)))];
      if (g.rootPath.length > 0) lines.push(kitL("Root folder: %@", g.rootPath));
      const off = g.members.filter((m) => m.offByDefault).map((m) => m.projectId);
      if (off.length > 0) lines.push(kitL("Left out of new sessions: %@", listItems(off)));
      if (g.description.length > 0) lines.push(kitL("Description: %@", g.description));
      return {
        type,
        title: kitL("Set up project group “%@” on %@", g.projectId, target),
        who,
        code: null,
        lines,
        rows: [],
        why: kitL(
          "Once approved, new sessions in this project group work in these repositories together; the repositories themselves are not changed.",
        ),
        warning: null,
        ids: [],
      };
    }
    case "removeProject":
      return {
        type,
        title: kitL("Remove project “%@” from %@", c.command.value.projectId, target),
        who,
        code: null,
        lines: [kitL("Project: %@", c.command.value.projectId)],
        rows: [],
        why: kitL("Once approved, agents can no longer start tasks in this project; the files in the directory are not deleted."),
        warning: null,
        ids: [],
      };
    case "setPaused":
      return c.command.value.paused
        ? {
            type,
            title: kitL("Pause %@", target),
            who,
            code: null,
            lines: [],
            rows: [],
            why: kitL("Once approved, the machine accepts no new tasks until you resume it, which you can do at any time."),
            warning: null,
            ids: [],
          }
        : {
            type,
            title: kitL("Resume %@", target),
            who,
            code: null,
            lines: [],
            rows: [],
            why: kitL("Once approved, the machine accepts new tasks again."),
            warning: null,
            ids: [],
          };
    case "setWorkspacePolicy":
      return c.command.value.autoRelease
        ? {
            type,
            title: kitL("Release idle worktrees on %@ automatically", target),
            who,
            code: null,
            lines: [],
            rows: [],
            why: kitL("Once approved, tasks’ worktrees idle for 7 days with no local changes are deleted there; their branches stay."),
            warning: null,
            ids: [],
          }
        : {
            type,
            title: kitL("Stop releasing idle worktrees on %@", target),
            who,
            code: null,
            lines: [],
            rows: [],
            why: kitL("Once approved, worktrees stay until released by hand."),
            warning: null,
            ids: [],
          };
    case "setScreenPolicy":
      return c.command.value.enabled
        ? {
            type,
            title: kitL("Turn on Remote Desktop for %@", target),
            who,
            code: null,
            lines: [],
            rows: [],
            why: kitL("Your trusted devices can see and operate its screen."),
            warning: null,
            ids: [],
          }
        : {
            type,
            title: kitL("Turn off Remote Desktop for %@", target),
            who,
            code: null,
            lines: [],
            rows: [],
            why: kitL("No device can see or operate its screen until you turn it on again."),
            warning: null,
            ids: [],
          };
    case "openScreen":
      return {
        type,
        title: kitL("Control %@ with Remote Desktop", target),
        who,
        code: null,
        lines: [],
        rows: [],
        why: kitL("Opens a live view of its screen on this computer and lets you operate it."),
        warning: null,
        ids: [],
      };
    case "setName":
      return {
        type,
        title: kitL("Rename %@ to “%@”", target, c.command.value.name),
        who,
        code: null,
        lines: [],
        rows: [],
        why: kitL("The machine takes the new name; its projects and access stay the same."),
        warning: null,
        ids: [],
      };
    case "maintainProvider": {
      const op = c.command.value;
      const agent = codingAgentTitle(op.provider);
      let title: string;
      switch (op.action) {
        case "install":
          title = kitL("Install %@ on %@", agent, target);
          break;
        case "update":
          title = kitL("Update %@ on %@", agent, target);
          break;
        case "verify":
          title = kitL("Verify %@ on %@", agent, target);
          break;
        case "cancel":
          title = kitL("Cancel maintenance of %@ on %@", agent, target);
          break;
        default:
          throw new SigningRefusalError("Unsupported", type);
      }
      return {
        type,
        title,
        who,
        code: null,
        lines: op.targetVersion.length > 0 ? [op.targetVersion] : [],
        rows: [],
        why: kitL("Hermesh runs this operation as the machine’s user."),
        warning: null,
        ids: [],
      };
    }
    case "setAgentDefaults": {
      const d = c.command.value;
      const agent = codingAgentTitle(d.agent);
      const same = kitL("Same as %@", agent);
      const lines = [
        kitL("Model: %@", d.model.length > 0 ? d.model : same),
        kitL("Reasoning effort: %@", d.effort.length > 0 ? d.effort : same),
      ];
      switch (d.speed) {
        case AgentSpeed.UNSPECIFIED:
          if (d.agent === "codex") lines.push(kitL("Speed: %@", same));
          break;
        case AgentSpeed.STANDARD:
          lines.push(kitL("Speed: %@", kitL("Standard")));
          break;
        case AgentSpeed.FAST:
          lines.push(kitL("Speed: %@", kitL("Fast")));
          break;
        default:
          throw new SigningRefusalError("Unsupported", type);
      }
      return {
        type,
        title: kitL("Set the model %@ runs with on %@", agent, target),
        who,
        code: null,
        lines,
        rows: [],
        why: kitL("Once approved, its tasks there that name no model run with these; the agent’s own configuration is not changed."),
        warning: null,
        ids: [],
      };
    }
    case "setAgentEnabled": {
      const agent = codingAgentTitle(c.command.value.agent);
      return c.command.value.enabled
        ? {
            type,
            title: kitL("Enable %@ on %@", agent, target),
            who,
            code: null,
            lines: [],
            rows: [],
            why: kitL("It becomes available again in model pickers, mesh, MCP, and CLI."),
            warning: null,
            ids: [],
          }
        : {
            type,
            title: kitL("Disable %@ on %@", agent, target),
            who,
            code: null,
            lines: [],
            rows: [],
            why: kitL("It is hidden from model pickers, mesh, MCP, and CLI, and refused for new tasks."),
            warning: null,
            ids: [],
          };
    }
    case "setNetworkProxy": {
      const p = c.command.value;
      const scope = p.agent.length === 0 ? target : kitL("%@ on %@", codingAgentTitle(p.agent), target);
      const pm = p.config?.mode ?? ProxyMode.UNSPECIFIED;
      let mode: string;
      switch (pm) {
        case ProxyMode.UNSPECIFIED:
        case ProxyMode.SYSTEM:
          mode = kitL("System proxy");
          break;
        case ProxyMode.CUSTOM:
          mode = kitL("Custom proxy");
          break;
        case ProxyMode.DIRECT:
          mode = kitL("Direct connection");
          break;
        default:
          throw new SigningRefusalError("Unsupported", type);
      }
      const url = p.config?.url ?? "";
      return {
        type,
        title: kitL("Update network proxy for %@ (%@)", scope, mode),
        who,
        code: null,
        lines: url.length > 0 ? [kitL("Proxy: %@", url)] : [],
        rows: [],
        why: "",
        warning: null,
        ids: [],
      };
    }
    case "setHer": {
      const h = c.command.value;
      if (h.enabled && h.erase) throw new SigningRefusalError("Unsupported", type);
      if (h.erase) {
        return {
          type,
          title: kitL("Turn Her off for %@ and erase her data", target),
          who,
          code: null,
          lines: [],
          rows: [],
          why: kitL(
            "Once approved, Her stops on the machine, and her assistants, conversations, memory, routines, files, connectors and model logins there are deleted. This can’t be undone.",
          ),
          warning: null,
          ids: [],
        };
      }
      return h.enabled
        ? {
            type,
            title: kitL("Turn Her on for %@", target),
            who,
            code: null,
            lines: [],
            rows: [],
            why: kitL(
              "Once approved, Her runs on the machine as its user and keeps her conversations, settings and logins there. Her assistants can read and write files, run commands and reach the internet on it; new ones ask before risky steps.",
            ),
            warning: null,
            ids: [],
          }
        : {
            type,
            title: kitL("Turn Her off for %@", target),
            who,
            code: null,
            lines: [],
            rows: [],
            why: kitL("Once approved, Her stops on the machine; her conversations, settings and logins stay there."),
            warning: null,
            ids: [],
          };
    }
    case "setHerAssistantMode": {
      const m = c.command.value;
      let mode: string;
      switch (m.permissionMode) {
        case "manual":
          mode = kitL("Ask before each file change and command");
          break;
        case "accept-edits":
          mode = kitL("Change files without asking; ask before other commands");
          break;
        case "auto":
          mode = kitL("Change files and run routine checks without asking");
          break;
        case "bypass-permissions":
          mode = kitL("Full access: ask before nothing");
          break;
        default:
          throw new SigningRefusalError("Unsupported", type);
      }
      const lines = [kitL("Assistant ID: %@", m.botId), kitL("Approval mode: %@", mode)];
      return m.permissionMode !== "bypass-permissions"
        ? {
            type,
            title: kitL("Set how an assistant of Her acts on %@", target),
            who,
            code: null,
            lines,
            rows: [],
            why: kitL("Once approved, the assistant works in this approval mode from its next step."),
            warning: null,
            ids: [],
          }
        : {
            type,
            title: kitL("Give an assistant of Her full access on %@", target),
            who,
            code: null,
            lines,
            rows: [],
            why: kitL(
              "Once approved, it runs any command and changes any file on the machine without asking, protected paths included; only deny rules and deleting a critical path still stop it.",
            ),
            warning: kitL("What it reads, such as web pages and messages, can steer it. Approve only if you accept that."),
            ids: [],
          };
    }
    case "setHerCommandConnector": {
      const k = c.command.value;
      if (k.remove) {
        return {
          type,
          title: kitL("Remove Her’s connector “%@” from %@", k.name, target),
          who,
          code: null,
          lines: [],
          rows: [],
          why: kitL("Once approved, Her no longer starts it on the machine."),
          warning: null,
          ids: [],
        };
      }
      const cmdStr = [k.command, ...k.args].map(shellQuoted).join(" ");
      const envLines = Object.keys(k.env)
        .sort()
        .map((ek) => kitL("Environment: %@=%@", shellQuoted(ek), shellQuoted(k.env[ek] ?? "")));
      return {
        type,
        title: kitL("Let Her start connector “%@” on %@", k.name, target),
        who,
        code: null,
        lines: [kitL("Command: %@", cmdStr), ...envLines],
        rows: [],
        why: kitL(
          "Once approved, Her runs this command on the machine as its user whenever her assistants use the connector. It can do anything that user can: read and change files, run programs and reach the network.",
        ),
        warning: kitL("Approve only if you know this command and trust where it comes from."),
        ids: [],
      };
    }
    case "createFolder": {
      const f = c.command.value;
      const lines = [kitL("In: %@", f.parent.length > 0 ? f.parent : "~")];
      if (f.gitInit) lines.push(kitL("A git repository with one empty commit"));
      return {
        type,
        title: kitL("Create folder “%@” on %@", f.name, target),
        who,
        code: null,
        lines,
        rows: [],
        why: kitL("Once approved, the machine makes the empty folder, for a project."),
        warning: null,
        ids: [],
      };
    }
    case "setMaxRuntimeMode": {
      const m = c.command.value.mode;
      if (m === RuntimeMode.UNSPECIFIED) {
        return {
          type,
          title: kitL("Lift the permission limit of %@", target),
          who,
          code: null,
          lines: [],
          rows: [],
          why: kitL("Once approved, its threads run as their grants and you allow."),
          warning: null,
          ids: [],
        };
      }
      let mode: string;
      switch (m) {
        case RuntimeMode.SUPERVISED:
          mode = kitL("Ask before each file change and command");
          break;
        case RuntimeMode.AUTO_EDITS:
          mode = kitL("Change files without asking; ask before other commands");
          break;
        case RuntimeMode.AUTO:
          mode = kitL("Change files and run routine checks without asking");
          break;
        case RuntimeMode.FULL_ACCESS:
          mode = kitL("Full access: ask before nothing");
          break;
        default:
          throw new SigningRefusalError("Unsupported", type);
      }
      return {
        type,
        title: kitL("Limit what threads may do on %@", target),
        who,
        code: null,
        lines: [kitL("At most: %@", mode)],
        rows: [],
        why: kitL("Once approved, whoever starts them, its threads ask before anything beyond this."),
        warning: null,
        ids: [],
      };
    }
    case "updateMachine":
      return {
        type,
        title: kitL("Update Hermesh on %@", target),
        who,
        code: null,
        lines: [],
        rows: [],
        why: kitL("Downloads and installs the latest signed Hermesh release on this environment."),
        warning: null,
        ids: [],
      };
    case undefined:
    default:
      throw new SigningRefusalError("Unsupported", type);
  }
}

export function joinMatchCodeForRequest(r: SigningRequest, hints: SigningHints = {}): JoinMatchInfo | null {
  if (r.type === SIGNING_TYPES.MACHINE_CERT) {
    return r.showMatch ? { label: null, digits: joinMatch(r.body), machine: true } : null;
  }
  if (r.type !== SIGNING_TYPES.ROOT_CERT || r.invited) return null;
  try {
    const c = strictDecode(r, RootCertSchema);
    if (c.version <= 1n) return null;
    if (!hints.devices) return { label: null, digits: joinMatch(r.body), machine: false };
    const added = c.rootKeys.find((k) => hints.devices?.[keyId(k.publicKey)] === undefined);
    return added ? { label: added.label, digits: joinMatch(r.body), machine: false } : null;
  } catch {
    return null;
  }
}

export function signingAuthReason(
  cards: readonly SigningCard[],
  caller: SigningCallerInfo,
  reissue: boolean,
  firstSetup: boolean = false,
): string {
  if (cards.length === 0) return kitL("Create your owner key");
  let first = cards[0].title;
  if (cards[0].code) {
    first = kitL("%@ (verification code %@)", first, cards[0].code);
  }
  let text: string;
  if (firstSetup) {
    text = kitL("Create your owner key");
  } else if (reissue) {
    text = kitL("%@, and reissue the credentials it signed (%lld)", first, cards.length - 1);
  } else if (cards.length === 1) {
    text = first;
  } else {
    text = kitL("%@ (1 of %lld)", first, cards.length);
  }
  if (caller.program === null) return text;
  const prog = caller.program.length > 0 ? caller.program : kitL("Unknown program");
  return kitL("%@ requests: %@", prog, text);
}
