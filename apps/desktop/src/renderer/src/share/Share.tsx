import { useEffect, useState } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import { useTranslation } from "react-i18next";
import { agoText, dateOf, language } from "@hermesh/core";
import { grantColor } from "@hermesh/ui";
import type { Share, SharePerson } from "@hermesh/proto/local";
import { local } from "../api";
import { Icon } from "../icons";
import { ErrorLine, SignerWaiting, useAction } from "../sheets/common";
import { QR } from "../sheets/Add";
import { errorText, useStore } from "../store";
import { i18n } from "../../../shared/i18n";
import { inviteErrorKey } from "../skew";
import { avatarSrc, emailInvitesOf, facesFor, looksLikeEmail, mailLocale, personName, presenceOf, requestsOf, sharedSession, sharesOf, tooOldToShare, viewerOf, type Face } from "./model";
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

/** The people who can see a session, in its top bar: lit while they have it open. Only pictures, no words (§3.4). */
export function Faces({ faces, onOpen }: { faces: Face[]; onOpen: () => void }) {
  const { t } = useTranslation("share");
  if (faces.length === 0) return null;
  const n = faces.filter((f) => f.online).length;
  const label = n ? t("presence.some", { count: n }) : t("presence.none");
  return (
    <button type="button" className="pres no-drag" title={label} aria-label={label} data-testid="share-faces" onClick={onOpen}>
      <span className="pvs">
        {faces.map((f) => (
          <span key={f.person.ownerId} className={`pv ${f.online ? "on" : ""}`} data-testid="share-face" data-online={f.online}>
            <PersonAvatar person={f.person} />
          </span>
        ))}
      </span>
    </button>
  );
}

/** The faces of a session's top bar, from the store. */
export function useFaces(sessionId: string | undefined): Face[] {
  const st = useStore();
  return sessionId ? facesFor(st.sharing, sessionId, st.status?.ownerId ?? "") : [];
}

function Row({ person, me, role, status, live, children }: { person: SharePerson | undefined; me?: boolean; role: string; status?: string; live?: boolean; children?: React.ReactNode }) {
  const { t } = useTranslation("share");
  return (
    <div className="prow" data-testid="share-person">
      <PersonAvatar person={person} size="md" />
      <div className="pt">
        <div className="pn">{me ? t("you", { name: personName(person) }) : personName(person)}</div>
        {status && <div className={`pd ${live ? "live" : ""}`}>{status}</div>}
      </div>
      <span className="role">{role}</span>
      {children}
    </div>
  );
}

const nickShownKey = "share.nickShown";

/** The owner's share panel for one of their sessions (§3.1): who it is shared with, requests to answer, and invite links. */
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
  const [invite, setInvite] = useState<{ link: string; days: number } | null>(null);
  const [qr, setQr] = useState(false);
  const [copied, setCopied] = useState(false);
  const [nick, setNick] = useState<string | null>(null);
  // What the nickname asked first was for: a link, or the email typed.
  const [then, setThen] = useState<"link" | "email">("link");
  const [email, setEmail] = useState("");
  const [signing, setSigning] = useState("");
  const [revoking, setRevoking] = useState<Share | null>(null);
  const close = () => st.set({ sheet: null });

  const makeInvite = () =>
    act.go(async () => {
      const r = await local.createShareInvite({ machineId, sessionId });
      const until = dateOf(r.expiresAt);
      setInvite({ link: r.link, days: until ? Math.max(1, Math.round((until.getTime() - Date.now()) / 86_400_000)) : 7 });
      setQr(false);
      // Made to be sent on: copied at once. If the clipboard refuses, the link stays on screen to copy.
      setCopied(await navigator.clipboard.writeText(r.link).then(() => true, () => false));
    });
  const sendEmail = () =>
    act.go(async () => {
      const to = email.trim().toLowerCase();
      try {
        const r = await local.inviteShareByEmail({ machineId, sessionId, email: to, locale: mailLocale(language()) });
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

  const status = (person: SharePerson | undefined) => {
    const v = viewerOf(presence, person?.ownerId ?? "");
    if (v?.online) return { text: t("online"), live: true };
    const seen = dateOf(v?.lastSeen);
    return { text: seen ? t("lastSeen", { when: agoText(seen, new Date()) }) : t("notOpened"), live: false };
  };
  const busy = act.busy;
  return (
    <div className="share-panel" data-testid="share-panel">
      <div>
        <h3 id="sheet-title">{t("panel.title", { title })}</h3>
        <p className="sub">{t("panel.sub")}</p>
      </div>
      {old && <p className="note" data-testid="share-outdated">{t("panel.outdated", { machine: st.machines.find((m) => m.machineId === machineId)?.machineName ?? "" })}</p>}
      {sh?.byEmail && nick === null && !old && (
        <div className="mailinv">
          <div className="rowx">
            <input
              className="field"
              type="email"
              value={email}
              placeholder={t("email.placeholder")}
              data-testid="share-email"
              onChange={(e) => {
                setEmail(e.target.value);
                act.clear();
              }}
              onKeyDown={(e) => e.key === "Enter" && looksLikeEmail(email) && !busy && inviteAsked("email")}
            />
            <button className={`btn ${looksLikeEmail(email) ? "primary" : ""}`} disabled={busy || !looksLikeEmail(email)} data-testid="share-email-go" onClick={() => inviteAsked("email")}>{t("email.send")}</button>
          </div>
          <p className="note">{t("email.note")}</p>
        </div>
      )}
      <div className="plist">
        <Row person={me} me role={t("role.owner")} />
        {shares.map((s) => {
          const x = status(s.person);
          return (
            <Row key={s.shareId} person={s.person} role={t("role.observer")} status={x.text} live={x.live}>
              <button className="btn sm" disabled={busy} data-testid="share-revoke" onClick={() => setRevoking(s)}>{t("panel.remove")}</button>
            </Row>
          );
        })}
      </div>
      {requests.length > 0 && (
        <>
          <div className="sub-h">{t("panel.requests")}</div>
          <div className="plist">
            {requests.map((r) => {
              const name = personName(r.requester);
              const hint = [r.requester?.provider, r.requester?.accountHint].filter(Boolean).join(" · ");
              return (
                <div key={r.offerId} className="prow reqrow" data-testid="share-request">
                  <PersonAvatar person={r.requester} size="md" />
                  <div className="pt">
                    <div className="pn">{t("panel.asks", { name })}</div>
                    {hint && <div className="pd">{hint}</div>}
                    {r.email && <div className="pd" data-testid="share-request-email">{t("email.took", { email: r.email })}</div>}
                  </div>
                  <div className="racts">
                    <button
                      className="btn sm primary"
                      disabled={busy}
                      data-testid="share-approve"
                      onClick={() => {
                        setSigning(name);
                        void act.go(() => local.approveShareRequest({ offerId: r.offerId })).then((ok) => {
                          if (ok) st.show(t("panel.approved", { name }));
                          setSigning("");
                        });
                      }}
                    >
                      {t("panel.confirm")}
                    </button>
                    <button
                      className="btn sm"
                      disabled={busy}
                      data-testid="share-decline"
                      onClick={() =>
                        void act.go(() => local.declineShareRequest({ offerId: r.offerId })).then((ok) => ok && st.show(t("panel.declined", { name })))
                      }
                    >
                      {t("panel.decline")}
                    </button>
                  </div>
                </div>
              );
            })}
          </div>
        </>
      )}
      {emailed.length > 0 && (
        <>
          <div className="sub-h">{t("email.waitingHead")}</div>
          <div className="plist">
            {emailed.map((e) => {
              const until = dateOf(e.expiresAt);
              const days = until ? Math.max(1, Math.round((until.getTime() - Date.now()) / 86_400_000)) : 7;
              return (
                <div key={e.offerId} className="prow" data-testid="share-emailed">
                  <span className="av pav pav-md mailav" aria-hidden="true"><Icon name="mail" /></span>
                  <div className="pt">
                    <div className="pn">{e.email}</div>
                    <div className="pd">{t("email.waiting", { count: days })}</div>
                  </div>
                  <button
                    className="btn sm"
                    disabled={busy}
                    data-testid="share-withdraw"
                    onClick={() => void act.go(() => local.declineShareRequest({ offerId: e.offerId })).then((ok) => ok && st.show(t("email.withdrawn", { email: e.email })))}
                  >
                    {t("email.withdraw")}
                  </button>
                </div>
              );
            })}
          </div>
        </>
      )}
      {signing && busy && <SignerWaiting detail={t("panel.signing")} />}
      {nick !== null && (
        <div className="nick">
          <b>{t("nick.title")}</b>
          <div className="rowx">
            <input
              className="field"
              value={nick}
              maxLength={32}
              placeholder={t("nick.placeholder")}
              autoFocus
              data-testid="share-nick"
              onChange={(e) => {
                setNick(e.target.value);
                act.clear();
              }}
              onKeyDown={(e) => e.key === "Enter" && void nickGo()}
            />
            <button className="btn primary" disabled={busy || !nick.trim()} data-testid="share-nick-go" onClick={() => void nickGo()}>{t("nick.continue")}</button>
          </div>
        </div>
      )}
      {invite && (
        <>
          <div className="sub-h">{t("panel.link")}</div>
          <div className="inv">
            <div className="inv-l">
              <span className="inv-url" data-testid="share-link">{invite.link}</span>
              <button
                className="btn sm"
                onClick={() => {
                  navigator.clipboard.writeText(invite.link).catch(() => {
                    // The link stays on screen, selectable, to copy by hand.
                  });
                  setCopied(true);
                }}
              >
                {copied ? t("panel.copied") : t("panel.copy")}
              </button>
            </div>
            {qr && <div className="qr"><QR text={invite.link} /></div>}
            <div className="inv-s">
              <span>{t("panel.waiting", { count: invite.days })}</span>
              <span className="sp">
                <button className="link" onClick={() => setQr(!qr)}>{qr ? t("panel.hideQr") : t("panel.qr")}</button>
              </span>
            </div>
          </div>
        </>
      )}
      <ErrorLine text={act.error} />
      <div className="sheet-foot">
        {nick === null && !invite && !old && (
          <button className="btn linkbtn left" disabled={busy} data-testid="share-invite" onClick={() => inviteAsked("link")}>
            <Icon name="link" className="sm" />
            {t("panel.invite")}
          </button>
        )}
        <button className="btn" onClick={close}>{ts("done")}</button>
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

/** For an observer: who can see the session, and who has it open now (§3.4). */
export function ShareWhoSheet({ sessionId }: { sessionId: string }) {
  const { t } = useTranslation("share");
  const ts = useTranslation("sheets").t;
  const st = useStore();
  const sh = st.sharing;
  const shared = sharedSession(sh, sessionId);
  const presence = presenceOf(sh, sessionId);
  const myId = st.status?.ownerId ?? "";
  const me: SharePerson = { $typeName: "hermesh.local.v1.SharePerson", ownerId: myId, name: sh?.accountName ?? "", avatarUrl: st.status?.accountAvatarUrl ?? "", accountHint: "", provider: "" };
  const line = (online: boolean) => (online ? t("online") : undefined);
  return (
    <div className="share-panel" data-testid="share-who">
      <div>
        <h3 id="sheet-title">{t("who.title")}</h3>
        <p className="sub">{t("who.sub")}</p>
      </div>
      <div className="plist">
        <Row person={shared?.sharer} role={t("role.owner")} status={line(presence?.ownerOnline === true)} live />
        <Row person={me} me role={t("role.observer")} />
        {presence?.viewers
          .filter((v) => v.person && v.person.ownerId !== myId)
          .map((v) => <Row key={v.person!.ownerId} person={v.person} role={t("role.observer")} status={line(v.online)} live />)}
      </div>
      <div className="sheet-foot">
        <span className="hint">{t("who.foot")}</span>
        <button className="btn" onClick={() => st.set({ sheet: null })}>{ts("done")}</button>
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
