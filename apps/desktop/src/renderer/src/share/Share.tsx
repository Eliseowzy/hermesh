import { useCallback, useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { createPortal } from "react-dom";
import { Code, ConnectError } from "@connectrpc/connect";
import { useTranslation } from "react-i18next";
import { agoText, dateOf, language } from "@hermesh/core";
import { grantColor } from "@hermesh/ui";
import { RuntimeMode, ShareRole } from "@hermesh/proto/identity";
import type { Share, SharePerson } from "@hermesh/proto/local";
import { local } from "../api";
import { Icon } from "../icons";
import { ErrorLine, useAction } from "../sheets/common";
import { QR } from "../sheets/Add";
import { errorText, useStore } from "../store";
import { i18n } from "../../../shared/i18n";
import { inviteErrorKey } from "../skew";
import { avatarSrc, emailInvitesOf, facesFor, looksLikeEmail, mailLocale, personName, presenceOf, requestsOf, sharedSession, sharesOf, tooOldToShare, viewerOf, type Face } from "./model";
import { roleKey, shareRoles } from "./roles";
import "./share.css";

// Sharing a session with another person to observe (docs/collaboration.md §3):
// the owner's share panel, the invite's acceptance, who is here, and the
// observer's read-only bar.

/** A person's picture, else their initial on a colour of their own. */
export function PersonAvatar({ person, size = "" }: { person: SharePerson | undefined; size?: "" | "xs" | "md" | "lg" }) {
  const [broken, setBroken] = useState("");
  const src = avatarSrc(person);
  return (
    <span className={size ? `av pav pav-${size}` : "av pav"} style={{ background: grantColor(person?.ownerId ?? "") }} aria-hidden="true">
      {src && broken !== src ? <img src={src} alt="" onError={() => setBroken(src)} /> : personName(person).slice(0, 1).toUpperCase()}
    </span>
  );
}

/** The people who can see a session, in its top bar: lit while they have it open. Only pictures, no words; a click says who they are (§3.4). */
export function Faces({ faces, sessionId, onManage }: { faces: Face[]; sessionId: string; onManage?: () => void }) {
  const { t } = useTranslation("share");
  const [open, setOpen] = useState<{ anchor: HTMLElement; keyboard: boolean } | null>(null);
  const close = useCallback(() => setOpen(null), []);
  if (faces.length === 0) return null;
  const n = faces.filter((f) => f.online).length;
  const label = n ? t("presence.some", { count: n }) : t("presence.none");
  return (
    <>
      <button
        type="button"
        className="pres no-drag"
        title={label}
        aria-label={label}
        aria-haspopup="dialog"
        aria-expanded={Boolean(open)}
        data-testid="share-faces"
        onClick={(e) => setOpen(open ? null : { anchor: e.currentTarget, keyboard: e.detail === 0 })}
      >
        <span className="pvs">
          {faces.map((f, i) => (
            // Each lies over the next, so none hides another's dot.
            <span key={f.person.ownerId} className={`pv ${f.online ? "on" : ""}`} style={{ zIndex: faces.length - i }} data-testid="share-face" data-online={f.online}>
              <PersonAvatar person={f.person} />
            </span>
          ))}
        </span>
      </button>
      {open && <WhoPopover faces={faces} label={label} sessionId={sessionId} {...open} onManage={onManage} onClose={close} />}
    </>
  );
}

/** Who the faces are, under them, as docs/share-who-popover-demo.html draws it: read only. Its owner goes on from it to the share panel. */
function WhoPopover({ faces, label, sessionId, anchor, keyboard, onManage, onClose }: { faces: Face[]; label: string; sessionId: string; anchor: HTMLElement; keyboard: boolean; onManage?: () => void; onClose: () => void }) {
  const { t } = useTranslation("share");
  const sh = useStore().sharing;
  const ref = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState({ right: 8, top: 0 });
  const shared = sharedSession(sh, sessionId);
  const presence = presenceOf(sh, sessionId);
  const shares = sharesOf(sh, sessionId);
  const waiting = requestsOf(sh, sessionId).length;

  useLayoutEffect(() => {
    const el = ref.current!;
    const r = anchor.getBoundingClientRect();
    setPos({ right: Math.max(8, Math.min(innerWidth - r.right - 8, innerWidth - 8 - el.offsetWidth)), top: r.bottom + 6 });
    ((keyboard && el.querySelector("button")) || el).focus();
  }, [anchor, keyboard]);

  useEffect(() => {
    // The faces toggle it themselves (on click), so a press there isn't outside.
    const outside = (e: MouseEvent) => !ref.current?.contains(e.target as Node) && !anchor.contains(e.target as Node) && onClose();
    document.addEventListener("mousedown", outside);
    window.addEventListener("blur", onClose);
    window.addEventListener("resize", onClose);
    return () => {
      document.removeEventListener("mousedown", outside);
      window.removeEventListener("blur", onClose);
      window.removeEventListener("resize", onClose);
    };
  }, [anchor, onClose]);

  const onKeyDown = (e: ReactKeyboardEvent) => {
    e.stopPropagation();
    const manage = ref.current?.querySelector("button");
    if (e.key === "Escape" || (e.key === "Tab" && (!manage || document.activeElement === manage))) {
      e.preventDefault();
      onClose();
      anchor.focus();
    }
  };

  return createPortal(
    <div className="who" role="dialog" aria-label={t("who.title")} tabIndex={-1} ref={ref} style={pos} data-testid="share-who" onKeyDown={onKeyDown}>
      <div className="who-h">{label}</div>
      <div className="who-l">
        {faces.map(({ person, online }) => {
          // Others' roles, and when they last looked, only the owner holds.
          const share = shares.find((s) => s.person?.ownerId === person.ownerId);
          const role = share ? t(`role.${roleKey(share.role)}`) : person.ownerId === shared?.sharer?.ownerId ? t("role.owner") : "";
          return (
            <Row key={person.ownerId} person={person} online={online} status={share ? seenText(viewerOf(presence, person.ownerId)) : online && t("online")}>
              {role && <span className="sp-end">{role}</span>}
            </Row>
          );
        })}
      </div>
      {onManage && (
        <button
          type="button"
          className="who-f"
          data-testid="share-manage"
          onClick={() => {
            onClose();
            onManage();
          }}
        >
          {t("who.manage")}
          {waiting > 0 && <span>{t("who.waiting", { count: waiting })}</span>}
          <Icon name="chevR" className="xs" />
        </button>
      )}
    </div>,
    document.body,
  );
}

/** The faces of a session's top bar, from the store. */
export function useFaces(sessionId: string | undefined): Face[] {
  const st = useStore();
  return sessionId ? facesFor(st.sharing, sessionId, st.status?.ownerId ?? "") : [];
}

/** A person on a sharing list: their picture, lit while they have the session open, their name and what is said beside it, a line under it, and what stands at the row's end. With mail, only an address is known of them. */
export function Row({ person, me, note, status, online, fresh, mail, testid = "share-person", children }: { person: SharePerson | undefined; me?: boolean; note?: string; status?: React.ReactNode; online?: boolean; fresh?: boolean; mail?: boolean; testid?: string; children?: React.ReactNode }) {
  const { t } = useTranslation("share");
  const beside = me ? t("me") : note;
  return (
    <div className={`sp-row ${fresh ? "fresh" : ""} ${mail ? "wait" : ""}`} data-testid={testid}>
      {mail ? <span className="sp-mail"><Icon name="mail" className="sm" /></span> : <span className={`sp-face ${online ? "on" : ""}`}><PersonAvatar person={person} /></span>}
      <div className="sp-t">
        <div className="sp-n"><span>{personName(person)}</span>{beside && <small>{beside}</small>}</div>
        {status && <div className="sp-d">{status}</div>}
      </div>
      {children}
    </div>
  );
}

/** Whether a person a session is shared with has it open, else when they last did. */
function seenText(v: ReturnType<typeof viewerOf>): string {
  const seen = dateOf(v?.lastSeen);
  return v?.online ? i18n.t("share:online") : seen ? i18n.t("share:lastSeen", { when: agoText(seen, new Date()) }) : i18n.t("share:notOpened");
}

const nickShownKey = "share.nickShown";
/** The words of a session's permission mode, as its composer says it. */
const modeKeys = {
  [RuntimeMode.SUPERVISED]: "thread:mode.supervised",
  [RuntimeMode.AUTO_EDITS]: "thread:mode.autoEdits",
  [RuntimeMode.AUTO]: "thread:mode.auto",
  [RuntimeMode.FULL_ACCESS]: "thread:mode.fullAccess",
} as const satisfies Partial<Record<RuntimeMode, string>>;
export function modeName(m: RuntimeMode | undefined): string {
  const k = m === undefined ? undefined : modeKeys[m as keyof typeof modeKeys];
  return k ? i18n.t(k) : "";
}

/** The roles a share gives, as a menu, and for a share already given Remove; it gives the role picked, or "remove". */
export async function pickRole(now: ShareRole, at: HTMLElement, removable = true): Promise<ShareRole | "remove" | null> {
  const r = at.getBoundingClientRect();
  const id = await window.hermesh?.popupMenu(
    [
      ...shareRoles.map((x) => ({ id: String(x), label: i18n.t(`share:role.${roleKey(x)}`), detail: i18n.t(`share:roleNote.${roleKey(x)}`), checked: x === now })),
      ...(removable ? [{ separator: true as const }, { id: "remove", label: i18n.t("share:panel.remove") }] : []),
    ],
    { x: Math.round(r.left), y: Math.round(r.bottom + 4) },
  );
  if (id == null) return null;
  return id === "remove" ? "remove" : (Number(id) as ShareRole);
}

/** How long an invite lasts, in days, as the panel says it before one is made. */
const inviteDays = 7;
const daysLeft = (at: Date | undefined) => (at ? Math.max(1, Math.round((at.getTime() - Date.now()) / 86_400_000)) : inviteDays);

/**
 * The owner's share panel for one of their sessions (§3.1), as docs/share-panel-refine-demo.html draws it: one box
 * to invite with, whose role is for both the email and the link, then one list of people: requests to answer, this
 * owner, who it is shared with, and emailed invites nobody took yet.
 */
export function ShareSheet({ machineId, sessionId, title }: { machineId: string; sessionId: string; title: string }) {
  const { t } = useTranslation("share");
  const ts = useTranslation("sheets").t;
  const st = useStore();
  const sh = st.sharing;
  const shares = sharesOf(sh, sessionId);
  const requests = requestsOf(sh, sessionId);
  const emailed = emailInvitesOf(sh, sessionId);
  const presence = presenceOf(sh, sessionId);
  const old = tooOldToShare(sh, machineId);
  const me: SharePerson = { $typeName: "hermesh.local.v1.SharePerson", ownerId: st.status?.ownerId ?? "", name: sh?.accountName ?? "", avatarUrl: st.status?.accountAvatarUrl ?? "", accountHint: "", provider: "" };
  const act = useAction();
  const [invite, setInvite] = useState<{ link: string } | null>(null);
  const [qr, setQr] = useState(false);
  const [copied, setCopied] = useState(false);
  const [nick, setNick] = useState<string | null>(null);
  // What the nickname asked first was for: a link, or the email typed.
  const [then, setThen] = useState<"link" | "email">("link");
  const [email, setEmail] = useState("");
  // The request or share whose change the signer is asked for.
  const [signing, setSigning] = useState("");
  const [revoking, setRevoking] = useState<Share | null>(null);
  const [role, setRole] = useState<ShareRole>(ShareRole.OBSERVER);
  // Who was listed when the panel opened: whoever comes later fades in.
  const [listed] = useState(() => new Set([...shares.map((s) => s.shareId), ...emailed.map((e) => e.offerId)]));
  const mode = modeName(st.sessions.find((x) => x.sessionId === sessionId)?.effectiveRuntimeMode);
  const close = () => st.set({ sheet: null });
  const changeRole = async (s: Share, el: HTMLElement) => {
    const picked = await pickRole(s.role, el);
    if (picked === null || picked === s.role) return;
    if (picked === "remove") return setRevoking(s);
    const name = personName(s.person);
    setSigning(s.shareId);
    let applied = false;
    const ok = await act.go(async () => {
      applied = (await local.changeShare({ shareId: s.shareId, role: picked })).applied;
    });
    setSigning("");
    if (ok) st.show(t(applied ? "change.done" : "change.later", { name, role: t(`role.${roleKey(picked)}`) }));
  };

  // A link gives the role it was made with: another role needs another link.
  const pickInviteRole = async (el: HTMLElement) => {
    const picked = await pickRole(role, el, false);
    if (picked === null || picked === "remove" || picked === role) return;
    setRole(picked);
    setInvite(null);
  };
  const copyLink = (link: string) => navigator.clipboard.writeText(link).then(() => true, () => false);

  const makeInvite = () =>
    act.go(async () => {
      const r = await local.createShareInvite({ machineId, sessionId, role });
      setInvite({ link: r.link });
      setQr(false);
      // Made to be sent on: copied at once. If the clipboard refuses, the link stays on screen to copy.
      setCopied(await copyLink(r.link));
    });
  const sendEmail = () =>
    act.go(async () => {
      const to = email.trim().toLowerCase();
      try {
        const r = await local.inviteShareByEmail({ machineId, sessionId, email: to, locale: mailLocale(language()), role });
        st.show(t(r.already ? "email.already" : "email.sent", { email: to }));
        setEmail("");
      } catch (e) {
        const k = emailErrorKeys.get(ConnectError.from(e).code);
        throw k ? new Error(t(k)) : e;
      }
    });
  // The first invite says once that the other person sees this account's nickname, and lets it be changed (§3.1); one is needed.
  const inviteAsked = (what: "link" | "email") => {
    setThen(what);
    if (!sh?.accountName || localStorage.getItem(nickShownKey) !== "1") setNick(sh?.accountName ?? "");
    else void (what === "email" ? sendEmail() : makeInvite());
  };
  const nickGo = async () => {
    const name = (nick ?? "").trim();
    if (!name) return;
    const ok = await act.go(async () => {
      if (name !== sh?.accountName) await local.setAccountName({ name });
    });
    if (!ok) return;
    localStorage.setItem(nickShownKey, "1");
    setNick(null);
    void (then === "email" ? sendEmail() : makeInvite());
  };

  if (revoking) {
    const name = personName(revoking.person);
    return (
      <>
        <h3 id="sheet-title">{t("revoke.title", { name })}</h3>
        <p className="sub">{t("revoke.body")}</p>
        <ErrorLine text={act.error} />
        <div className="sheet-foot">
          <button className="btn" disabled={act.busy} onClick={() => setRevoking(null)}>{ts("cancel")}</button>
          <button
            className="btn primary destructive"
            disabled={act.busy}
            data-testid="share-revoke-go"
            onClick={() =>
              void act.go(() => local.revokeShare({ shareId: revoking.shareId })).then((ok) => {
                if (!ok) return;
                st.show(t("revoke.done", { name }));
                setRevoking(null);
              })
            }
          >
            {t("revoke.button")}
          </button>
        </div>
      </>
    );
  }

  const busy = act.busy;
  const naming = nick !== null;
  const roleButton = (
    <button type="button" className="rolebtn" disabled={busy} aria-label={t("invite.role", { role: t(`role.${roleKey(role)}`) })} data-testid="share-role" onClick={(e) => void pickInviteRole(e.currentTarget)}>
      {t(`role.${roleKey(role)}`)}
      <Icon name="chevD" className="sm" />
    </button>
  );
  const facts = t("panel.waiting", { count: inviteDays });
  // What the role lets them do, or what the nickname is for. Each takes the same room, so the panel keeps its height from one to another.
  const hints: [string, React.ReactNode][] = [
    ["observer", t("hint.observer")],
    ["collabReview", t("hint.collabReview")],
    ["collabDirect", <><b>{t("hint.directNow")}</b>{t("hint.directRest")}{mode && t("hint.directMode", { mode })}</>],
    ["nick", t(then === "email" ? "nick.withEmail" : "nick.title")],
  ];
  const hint = naming ? "nick" : roleKey(role);
  return (
    <div className="share-panel" data-testid="share-panel">
      <div className="sp-head">
        <div>
          <h3 id="sheet-title">{t("panel.title")}</h3>
          <div className="sp-ses">{title}</div>
        </div>
        <button type="button" className="tb" aria-label={ts("close")} title={ts("close")} data-testid="share-close" onClick={close}>
          <Icon name="x" />
        </button>
      </div>
      {old ? (
        <p className="note" data-testid="share-outdated">{t("panel.outdated", { machine: st.machines.find((m) => m.machineId === machineId)?.machineName ?? "" })}</p>
      ) : (
        <div className="sp-card">
          <div className="sp-in">
            {naming ? (
              <>
                <input
                  value={nick}
                  maxLength={32}
                  placeholder={t("nick.placeholder")}
                  aria-label={t("nick.placeholder")}
                  autoFocus
                  data-testid="share-nick"
                  onChange={(e) => {
                    setNick(e.target.value);
                    act.clear();
                  }}
                  onKeyDown={(e) => e.key === "Enter" && !busy && void nickGo()}
                />
                <button type="button" className={`btn sp-go ${nick.trim() ? "primary" : ""}`} disabled={busy || !nick.trim()} data-testid="share-nick-go" onClick={() => void nickGo()}>{t("nick.continue")}</button>
              </>
            ) : sh?.byEmail ? (
              <>
                <input
                  type="email"
                  value={email}
                  placeholder={t("email.placeholder")}
                  aria-label={t("email.placeholder")}
                  data-testid="share-email"
                  onChange={(e) => {
                    setEmail(e.target.value);
                    act.clear();
                  }}
                  onKeyDown={(e) => e.key === "Enter" && looksLikeEmail(email) && !busy && inviteAsked("email")}
                />
                {roleButton}
                <button type="button" className={`btn sp-go ${looksLikeEmail(email) ? "primary" : ""}`} disabled={busy || !looksLikeEmail(email)} data-testid="share-email-go" onClick={() => inviteAsked("email")}>{t("email.send")}</button>
              </>
            ) : (
              <>
                <span className="sp-lead">{facts}</span>
                {roleButton}
              </>
            )}
          </div>
          <div className="sp-hint">
            {hints.map(([k, text]) => <span key={k} className={k === hint ? "on" : ""} aria-hidden={k !== hint}>{text}</span>)}
          </div>
          <div className="sp-link">
            {invite ? (
              <>
                {copied ? (
                  <button type="button" className="sp-ok" title={invite.link} data-testid="share-link" onClick={() => void copyLink(invite.link).then(setCopied)}>
                    <Icon name="check" className="sm tick-in" />
                    {t("panel.linkCopied")}
                  </button>
                ) : (
                  // The clipboard refused it: on screen, to copy by hand.
                  <>
                    <span className="sp-url" data-testid="share-link">{invite.link}</span>
                    <button type="button" onClick={() => void copyLink(invite.link).then(setCopied)}>{t("panel.copy")}</button>
                  </>
                )}
                <span className="sp-more">
                  <button type="button" onClick={() => setQr(!qr)}>{qr ? t("panel.hideQr") : t("panel.qr")}</button>
                  <button type="button" disabled={busy} data-testid="share-invite" onClick={() => inviteAsked("link")}>{t("panel.again")}</button>
                </span>
              </>
            ) : (
              <>
                <button type="button" className="sp-copy" disabled={busy || naming} data-testid="share-invite" onClick={() => inviteAsked("link")}>
                  <Icon name="link" className="sm" />
                  {t("panel.invite")}
                </button>
                {sh?.byEmail && <span className="sp-more">{facts}</span>}
              </>
            )}
          </div>
          {invite && qr && <div className="sp-qr"><QR text={invite.link} /></div>}
        </div>
      )}
      <ErrorLine text={act.error} />
      <div className="sp-list">
        {requests.map((r) => {
          const name = personName(r.requester);
          const waits = signing === r.offerId;
          return (
            <Row
              key={r.offerId}
              person={r.requester}
              note={[r.requester?.provider, r.requester?.accountHint].filter(Boolean).join(" · ")}
              testid="share-request"
              status={waits ? t("panel.signing") : (
                <>
                  <span title={r.email || undefined}>{r.email ? t("panel.tookEmail", { email: r.email }) : t("panel.took")}</span>
                  <span data-testid="share-request-role">{t("panel.becomes", { role: t(`role.${roleKey(r.role)}`) })}</span>
                </>
              )}
            >
              {waits ? <span className="im-spin" /> : (
                <div className="sp-acts">
                  <button
                    type="button"
                    className="sp-quiet"
                    disabled={busy}
                    data-testid="share-decline"
                    onClick={() =>
                      void act.go(() => local.declineShareRequest({ offerId: r.offerId })).then((ok) => ok && st.show(t("panel.declined", { name })))
                    }
                  >
                    {t("panel.decline")}
                  </button>
                  <button
                    type="button"
                    className="btn primary sp-go"
                    disabled={busy}
                    data-testid="share-approve"
                    onClick={() => {
                      setSigning(r.offerId);
                      void act.go(() => local.approveShareRequest({ offerId: r.offerId })).then((ok) => {
                        if (ok) st.show(t("panel.approved", { name }));
                        setSigning("");
                      });
                    }}
                  >
                    {t("panel.confirm")}
                  </button>
                </div>
              )}
            </Row>
          );
        })}
        <Row person={me} me><span className="sp-end">{t("role.owner")}</span></Row>
        {shares.map((s) => {
          const waits = signing === s.shareId;
          return (
            <Row key={s.shareId} person={s.person} fresh={!listed.has(s.shareId)} online={viewerOf(presence, s.person?.ownerId ?? "")?.online} status={waits ? t("panel.signing") : seenText(viewerOf(presence, s.person?.ownerId ?? ""))}>
              {waits ? <span className="im-spin" /> : (
                <button type="button" className="rolebtn" disabled={busy} data-testid="share-role-menu" onClick={(e) => void changeRole(s, e.currentTarget)}>
                  {t(`role.${roleKey(s.role)}`)}
                  <Icon name="chevD" className="sm" />
                </button>
              )}
            </Row>
          );
        })}
        {emailed.map((e) => (
          <div key={e.offerId} className={`sp-row wait ${listed.has(e.offerId) ? "" : "fresh"}`} data-testid="share-emailed">
            <span className="sp-mail" aria-hidden="true"><Icon name="mail" className="sm" /></span>
            <div className="sp-t">
              <div className="sp-n"><span title={e.email}>{e.email}</span></div>
              <div className="sp-d">{t("email.waiting", { count: daysLeft(dateOf(e.expiresAt)), role: t(`role.${roleKey(e.role)}`) })}</div>
            </div>
            <button
              type="button"
              className="sp-quiet"
              disabled={busy}
              data-testid="share-withdraw"
              onClick={() => void act.go(() => local.declineShareRequest({ offerId: e.offerId })).then((ok) => ok && st.show(t("email.withdrawn", { email: e.email })))}
            >
              {t("email.withdraw")}
            </button>
          </div>
        ))}
      </div>
    </div>
  );
}

/** What went wrong sending an invite by email, as a key of the app's words where the center's are English. */
const emailErrorKeys = new Map<Code, "email.tooMany" | "email.bad" | "email.paused" | "email.stopped">([
  [Code.ResourceExhausted, "email.tooMany"],
  [Code.InvalidArgument, "email.bad"],
  [Code.Unavailable, "email.paused"],
  [Code.PermissionDenied, "email.stopped"],
]);

/** What went wrong with an invite link: one used by someone else, withdrawn or expired is not found; the refusals hermeshd and the center word in English are said in the app's words. */
function inviteError(e: unknown, gone: string): string {
  if (ConnectError.from(e).code === Code.NotFound) return gone;
  const k = inviteErrorKey(e);
  return k ? i18n.t(`share:accept.${k}`) : errorText(e);
}

/** An invite link opened on this device (§3.2): who made it, as the center knows them (a link names nobody), what they will see of this account, Accept; then the wait for the owner. */
export function AcceptShareSheet({ url }: { url: string }) {
  const { t } = useTranslation("share");
  const st = useStore();
  const act = useAction();
  const [nick, setNick] = useState(st.sharing?.accountName ?? "");
  const [sharer, setSharer] = useState<SharePerson>();
  const [failed, setFailed] = useState("");
  const [accepted, setAccepted] = useState(false);
  useEffect(() => {
    let live = true;
    local.previewShareInvite({ link: url }).then(
      (p) => live && setSharer(p.sharer),
      (e) => live && setFailed(inviteError(e, t("accept.gone"))),
    );
    return () => {
      live = false;
    };
  }, [url, t]);
  const close = () => st.set({ sheet: null });
  if (failed) {
    return (
      <div className="share-center" data-testid="share-accept-failed">
        <h3 id="sheet-title">{t("accept.failedTitle")}</h3>
        <p className="sub">{failed}</p>
        <div className="sheet-foot">
          <button className="btn primary" onClick={close}>{t("accept.ok")}</button>
        </div>
      </div>
    );
  }
  if (!sharer) {
    return (
      <div className="share-center" data-testid="share-accept-loading">
        <p className="sub" id="sheet-title">{t("accept.loading")}</p>
      </div>
    );
  }
  const who = personName(sharer);
  if (accepted) {
    return (
      <div className="share-center" data-testid="share-accepted">
        <PersonAvatar person={sharer} size="lg" />
        <h3 id="sheet-title">{t("accept.waitingTitle", { name: who })}</h3>
        <p className="sub">{t("accept.waitingBody")}</p>
        <div className="sheet-foot">
          <button className="btn primary" onClick={close}>{t("accept.ok")}</button>
        </div>
      </div>
    );
  }
  const accept = async () => {
    const n = nick.trim();
    if (!n) return;
    const ok = await act.go(async () => {
      if (n !== st.sharing?.accountName) await local.setAccountName({ name: n });
      try {
        await local.acceptShareInvite({ link: url });
      } catch (e) {
        throw new Error(inviteError(e, t("accept.gone")));
      }
    });
    if (ok) {
      localStorage.setItem(nickShownKey, "1");
      setAccepted(true);
    }
  };
  return (
    <div className="share-center" data-testid="share-accept">
      <PersonAvatar person={sharer} size="lg" />
      <h3 id="sheet-title">{t("accept.title", { name: who })}</h3>
      <p className="from" data-testid="share-accept-from">{t("accept.fromCenter")}</p>
      <p className="sub">{t("accept.body", { name: who })}</p>
      <div className="facts">
        <div className="fact">
          <span className="k">{t("accept.seen")}</span>
          <span className="v">
            <input
              className="field"
              value={nick}
              maxLength={32}
              placeholder={t("nick.placeholder")}
              data-testid="share-accept-nick"
              onChange={(e) => {
                setNick(e.target.value);
                act.clear();
              }}
            />
            <small>{t("accept.nickNote")}</small>
          </span>
        </div>
      </div>
      <ErrorLine text={act.error} />
      <div className="sheet-foot">
        <button className="btn" disabled={act.busy} onClick={close}>{t("accept.later")}</button>
        <button className="btn primary" disabled={act.busy || !nick.trim()} data-testid="share-accept-go" onClick={() => void accept()}>{t("accept.button")}</button>
      </div>
    </div>
  );
}

/** In the composer's place on a shared session: it can only be watched (§3.2). */
export function ObserverBar({ name }: { name: string }) {
  const { t } = useTranslation("share");
  return (
    <div className="obs-bar" data-testid="observer-bar">
      <Icon name="eye" />
      <span>
        <b>{t("observer.bar")}</b> · {t("observer.barText", { name })}
      </span>
    </div>
  );
}

/** A shared session its owner stopped sharing, while it was open (§3.2). */
export function SharedGone({ name, onOk }: { name: string; onOk: () => void }) {
  const { t } = useTranslation("share");
  return (
    <div className="share-gone" data-testid="share-gone">
      <Icon name="link" />
      <b>{t("observer.goneTitle", { name })}</b>
      <p>{t("observer.goneBody", { name })}</p>
      <button className="btn" onClick={onOk}>{t("observer.goneOk")}</button>
    </div>
  );
}
