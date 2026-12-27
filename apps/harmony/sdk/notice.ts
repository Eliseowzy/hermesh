// RFC 9180 HPKE Base Mode Notice decryption (DHKEM(X25519, HKDF-SHA256) + HKDF-SHA256 + AES-128-GCM,
// info = "hermesh-notice-v1", aad = "") + localized NoticeText formatter for HarmonyOS Push Kit
// RemoteNotificationExtensionAbility.
//
// Because RFC 9180's HKDF LabeledExtract / LabeledExpand schedule is implemented purely in sha256.ts,
// callers only provide two low-level platform crypto primitives (X25519 scalar multiplication + AES-128-GCM
// decrypt), backed by @kit.CryptoArchitectureKit on HarmonyOS and node:crypto in unit tests.

import { fromBinary } from "@bufbuild/protobuf";
import { PairingKind } from "@hermesh/proto/identity";
import { FailureKind, NoticeSchema, type Notice, type Question } from "@hermesh/proto/session";
import { concatBytes, hkdfExpandSha256, hkdfExtractSha256, utf8Bytes } from "./sha256.ts";
import { sessionsL as L, joinSentences } from "./strings.ts";

export { joinSentences };

const KEM_SUITE_ID = new Uint8Array([0x4b, 0x45, 0x4d, 0x00, 0x20]); // "KEM\x00\x20"
const HPKE_SUITE_ID = new Uint8Array([
  0x48, 0x50, 0x4b, 0x45, 0x00, 0x20, 0x00, 0x01, 0x00, 0x01,
]); // "HPKE\x00\x20\x00\x01\x00\x01"
const HPKE_VERSION = utf8Bytes("HPKE-v1");
const NOTICE_INFO = utf8Bytes("hermesh-notice-v1");

function labeledExtract(suiteId: Uint8Array, salt: Uint8Array, label: string, ikm: Uint8Array): Uint8Array {
  return hkdfExtractSha256(salt, concatBytes(HPKE_VERSION, suiteId, utf8Bytes(label), ikm));
}

function labeledExpand(
  suiteId: Uint8Array,
  prk: Uint8Array,
  label: string,
  info: Uint8Array,
  length: number,
): Uint8Array {
  const lenBe = new Uint8Array([(length >>> 8) & 0xff, length & 0xff]);
  return hkdfExpandSha256(prk, concatBytes(lenBe, HPKE_VERSION, suiteId, utf8Bytes(label), info), length);
}

export interface HpkeKeyNonce {
  key: Uint8Array;   // 16-byte AES-128 key
  nonce: Uint8Array; // 12-byte GCM IV (seq = 0 -> base_nonce)
}

export function deriveNoticeHpkeKeyNonce(
  dhShared: Uint8Array,
  encEphemeralPub: Uint8Array,
  recipientPub: Uint8Array,
): HpkeKeyNonce {
  const kemContext = concatBytes(encEphemeralPub, recipientPub);
  const eaePrk = labeledExtract(KEM_SUITE_ID, new Uint8Array(0), "eae_prk", dhShared);
  const sharedSecret = labeledExpand(KEM_SUITE_ID, eaePrk, "shared_secret", kemContext, 32);

  const pskIdHash = labeledExtract(HPKE_SUITE_ID, new Uint8Array(0), "psk_id_hash", new Uint8Array(0));
  const infoHash = labeledExtract(HPKE_SUITE_ID, new Uint8Array(0), "info_hash", NOTICE_INFO);
  const ksContext = concatBytes(new Uint8Array([0x00]), pskIdHash, infoHash);

  const secret = labeledExtract(HPKE_SUITE_ID, sharedSecret, "secret", new Uint8Array(0));
  const key = labeledExpand(HPKE_SUITE_ID, secret, "key", ksContext, 16);
  const nonce = labeledExpand(HPKE_SUITE_ID, secret, "base_nonce", ksContext, 12);
  return { key, nonce };
}

export interface NoticeCryptoProvider {
  x25519PublicFromPrivate(priv32: Uint8Array): Promise<Uint8Array> | Uint8Array;
  x25519Dh(priv32: Uint8Array, peerPub32: Uint8Array): Promise<Uint8Array> | Uint8Array;
  aes128GcmOpen(
    key16: Uint8Array,
    nonce12: Uint8Array,
    ciphertextAndTag: Uint8Array,
  ): Promise<Uint8Array> | Uint8Array;
}

export async function openSealedNotice(
  sealed: Uint8Array,
  recipientPriv32: Uint8Array,
  crypto: NoticeCryptoProvider,
): Promise<Notice> {
  if (sealed.length <= 48 || recipientPriv32.length !== 32) {
    throw new Error("invalid sealed notice length");
  }
  const enc = sealed.subarray(0, 32);
  const ctAndTag = sealed.subarray(32);
  const pkRm = await crypto.x25519PublicFromPrivate(recipientPriv32);
  const dh = await crypto.x25519Dh(recipientPriv32, enc);
  const { key, nonce } = deriveNoticeHpkeKeyNonce(dh, enc, pkRm);
  const plain = await crypto.aes128GcmOpen(key, nonce, ctAndTag);
  return fromBinary(NoticeSchema, plain);
}

export type NoticeInterruption = "Passive" | "Active" | "TimeSensitive";

export interface FormattedNoticeContent {
  title: string;
  subtitle: string;
  body: string;
  threadId: string;
  category: string;
  interruption: NoticeInterruption;
  silent: boolean;
  info: Record<string, string>;
  options: string[];
}

export function noticeExcerpt(raw: string, maxChars: number = 360): string {
  let s = raw.replace(/\u0000/g, "").replace(/\r\n/g, "\n");
  s = s.replace(/^\s*```[^\n]*\n?/gm, "");
  s = s.replace(/^\s*#{1,6}\s+/gm, "");
  s = s.replace(/^\s*>\s?/gm, "");
  s = s.replace(/!\[([^\]]*)\]\([^)]+\)/g, "$1");
  s = s.replace(/\[([^\]]+)\]\([^)]+\)/g, "$1");
  s = s.replace(/(\*\*|__)([^*_\n]+)(\*\*|__)/g, "$2");
  s = s.replace(/`([^`\n]+)`/g, "$1");
  s = s
    .split("\n")
    .map((line) => line.replace(/[ \t]+$/, ""))
    .join("\n")
    .replace(/\n[ \t]*\n+/g, "\n")
    .trim();
  if (s.length === 0) return "";
  const chars = Array.from(s);
  if (chars.length <= maxChars) return s;
  return chars.slice(0, maxChars).join("").trim() + "…";
}

export function noticeBrief(raw: string, units: number = 80): string {
  const line = noticeExcerpt(raw, 100000).replace(/\s*\n\s*/g, " ");
  let width = 0;
  let out = "";
  for (const ch of line) {
    const cp = ch.codePointAt(0) ?? 0;
    width += cp >= 0x2e80 ? 2 : 1;
    if (width > units) {
      return out.trim() + "…";
    }
    out += ch;
  }
  return line;
}

function failureReasonTitle(kind: FailureKind): string {
  switch (kind) {
    case FailureKind.RATE_LIMIT:
      return L("Rate limited");
    case FailureKind.AUTH:
      return L("Not signed in");
    case FailureKind.QUOTA:
      return L("Out of quota");
    case FailureKind.CONTEXT_OVERFLOW:
      return L("Context is full");
    case FailureKind.NETWORK:
      return L("Network error");
    case FailureKind.AGENT_CRASHED:
    case FailureKind.BASE_REF_UNAVAILABLE:
    case FailureKind.INTERRUPTED:
    case FailureKind.INVALID_REQUEST:
    case FailureKind.LIMIT_REACHED:
    case FailureKind.MODEL_UNAVAILABLE:
    case FailureKind.PROVIDER_ERROR:
    case FailureKind.REFUSED:
    case FailureKind.RESUME_REJECTED:
    case FailureKind.STALLED:
    case FailureKind.START_FAILED:
    case FailureKind.TIMEOUT:
    case FailureKind.UNKNOWN:
    case FailureKind.UNSPECIFIED:
    case FailureKind.WORKSPACE:
      return L("Failed");
  }
}

export function quickAnswerable(q: Question | undefined): boolean {
  if (!q || q.items.length === 0) return false;
  const first = q.items[0];
  return (
    first.options.length > 0 &&
    !first.multiSelect &&
    !first.secret &&
    q.items.slice(1).every((item) => item.optional)
  );
}

export function formatNoticeContent(n: Notice, herEnvironments: number = 1): FormattedNoticeContent {
  const info: Record<string, string> = { session: n.sessionId };
  const c: FormattedNoticeContent = {
    title: "",
    subtitle: "",
    body: "",
    threadId: n.kind === "pairing" ? "pairing" : n.sessionId,
    category: "",
    interruption: "Active",
    silent: false,
    info,
    options: [],
  };

  switch (n.kind) {
    case "question": {
      const items = n.question?.items ?? [];
      const reqItems = items.filter((it) => !it.optional);
      const shown = reqItems.length > 0 ? reqItems : items;
      const qText = noticeExcerpt(shown.map((it) => it.text).join("\n"));
      const first = items[0];
      info.question = n.question?.questionId ?? "";
      info.item = first?.id ?? "";
      c.title = L("Waiting for your answer");
      c.subtitle = n.title;
      c.body = qText.length > 0 ? qText : L("Open the session to review the request.");
      c.category = "question";
      c.interruption = "TimeSensitive";
      c.options = first ? first.options.map((o) => o.label) : [];
      break;
    }
    case "session_request": {
      switch (n.requestKind) {
        case "tool_cmd":
          c.title = L("Wants to run a command");
          break;
        case "tool":
          c.title = L("Needs tool permission");
          break;
        case "plan":
          c.title = L("Plan ready for review");
          break;
        case "secret":
          c.title = L("Needs a secret");
          break;
        case "proposal":
          c.title = L("%@’s message waits for you", n.person.length > 0 ? n.person : L("Someone"));
          break;
        default:
          c.title = L("Needs your review");
          break;
      }
      c.subtitle = n.title;
      const summary = noticeExcerpt(n.text, 240);
      c.body = summary.length > 0 ? summary : L("Open the session to review the request.");
      c.interruption = "TimeSensitive";
      break;
    }
    case "failure": {
      const failed = L("Failed");
      const reason = failureReasonTitle(n.failure);
      const msg = noticeExcerpt(n.failureMessage, 240);
      c.title = reason === failed ? failed : `${failed} · ${reason}`;
      c.subtitle = n.title;
      c.body = msg.length > 0 ? msg : L("Open the session for details.");
      break;
    }
    case "turn_done": {
      const done = L("notice.done");
      const said = noticeBrief(n.prompt, 34);
      const ds = n.diffStat;
      c.title = ds && ds.filesChanged > 0 ? `${done} · +${ds.insertions} −${ds.deletions}` : done;
      c.subtitle = n.title;
      c.body = [noticeBrief(n.text), said.length > 0 ? L("You: %@", said) : ""]
        .filter((p) => p.length > 0)
        .join("\n");
      break;
    }
    case "session_started":
      c.title = n.grant.length === 0 ? L("New task") : L("New task · started by %@", n.grant);
      c.subtitle = n.title;
      c.interruption = "Passive";
      c.silent = true;
      break;
    case "pairing": {
      switch (n.pairingKind) {
        case PairingKind.DEVICE:
          c.title = L("Wants to become a trusted device");
          break;
        case PairingKind.MACHINE:
          c.title = L("Wants to join as an environment");
          break;
        case PairingKind.CLIENT:
        case PairingKind.UNSPECIFIED:
          c.title = L("Wants to connect");
          break;
      }
      const code = n.verificationCode.length > 0 ? n.verificationCode : n.pairingCode;
      info.pairing = n.pairingCode;
      c.subtitle = L("%@ · Code %@", n.pairingLabel, code);
      c.body = L("Approve only if the code matches; deny if you don’t recognize it.");
      c.interruption = "TimeSensitive";
      break;
    }
    case "her": {
      const name = n.botName.length > 0 ? n.botName : "Her";
      const multi = herEnvironments > 1 && n.machine.length > 0;
      if (n.herKind === "approval") {
        c.title = `${name} · ${L("Waiting for your approval")}`;
        c.subtitle = multi ? n.machine : "";
        c.interruption = "TimeSensitive";
      } else if (n.herKind === "question") {
        c.title = `${name} · ${L("Waiting for your answer")}`;
        c.subtitle = multi ? n.machine : "";
        c.interruption = "TimeSensitive";
      } else {
        c.title = multi ? `${name} · ${n.machine}` : name;
      }
      const cleaned =
        n.herKind === "approval" || n.herKind === "question" ? noticeExcerpt(n.text) : noticeBrief(n.text);
      info.her = n.machineId;
      info.bot = n.botId;
      c.body = cleaned.length > 0 ? cleaned : n.text.trim();
      c.threadId = `her:${n.machineId}:${n.botId}`;
      break;
    }
    case "machine_updated": {
      const name = n.machine.length > 0 ? n.machine : "Hermesh";
      info.machine = n.machineId;
      c.title = L("%@ updated", name);
      c.body = L("Now running Hermesh %@.", n.text);
      c.threadId = `machine:${n.machineId}`;
      break;
    }
    case "machine_update_failed": {
      const name = n.machine.length > 0 ? n.machine : "Hermesh";
      info.machine = n.machineId;
      c.title = L("%@ update failed", name);
      c.body = noticeExcerpt(n.text, 240);
      c.threadId = `machine:${n.machineId}`;
      break;
    }
    case "share_request":
    case "share_invite":
    case "share_ready": {
      const person = n.person.length > 0 ? n.person : L("Someone");
      if (n.kind === "share_request") {
        c.title = L("%@ accepted your invite", person);
        c.body = L("They see the session only after you confirm.");
        c.interruption = "TimeSensitive";
      } else if (n.kind === "share_invite") {
        c.title = L("%@ invited you to collaborate on a session", person);
        c.body = L("You’ll see it once you accept and they confirm.");
      } else {
        c.title = L("%@ confirmed the share", person);
        c.body = L("You can now open the session.");
      }
      c.threadId = "share";
      if (n.offerId.length > 0) info.shareOffer = n.offerId;
      break;
    }
    case "publish_request": {
      info.publish = n.sessionId;
      c.title = L("%@ asks to view what you shared", n.person.length > 0 ? n.person : L("Someone"));
      c.body = L("Once you allow it, they can open the page.");
      c.interruption = "TimeSensitive";
      c.threadId = "share";
      break;
    }
    default:
      c.title = "Hermesh";
      c.body = noticeBrief(n.text);
      break;
  }
  return c;
}
