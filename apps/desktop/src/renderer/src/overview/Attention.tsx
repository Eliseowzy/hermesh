import { useEffect, useState, type ReactNode } from "react";
import { Trans, useTranslation } from "react-i18next";
import type { Client, PairingDetails } from "@hermesh/proto/local";
import { PairingKind } from "@hermesh/proto/identity";
import { asksOf, dateOf, displayTitle, pendingQuestion } from "@hermesh/core";
import { i18n } from "../../../shared/i18n";
import { opensActivityMonitor, problemBody, problemsOf, problemTitle, severe } from "../health";
import { Icon } from "../icons";
import { placeLine } from "../Sidebar";
import { useStore, type Store } from "../store";
import { QuickAnswer, questionWords, useTeam } from "../team";
import { openPublishPanel, openSharePanel } from "../commands";
import { personName } from "../share/model";
import { viewerPerson } from "../share/published";

const day = 86_400_000;

/** Grants that run out within a week. */
export function expiringClients(st: Store, now: Date): Client[] {
  return st.clients.filter((c) => {
    const d = !c.revoked && dateOf(c.expiresAt);
    return d && d.getTime() - now.getTime() < 7 * day;
  });
}

/**
 * "Needs You": what waits on the owner, in the iPhone deck's order
 * (docs/overview-usage.md §4.1). Machines kept from working first; then who
 * waits: the sessions that ask a question, answered here when one click can
 * (docs/her-team.md §14.4), and pairing requests; then the sessions whose
 * turn failed; then grants about to expire, and an older signer than the app's
 * (Windows).
 * A machine only has only its own health here.
 */
export function Attention({ now }: { now: Date }) {
  const { t } = useTranslation("overview");
  const tsh = useTranslation("share").t;
  const { t: tc } = useTranslation("common");
  const st = useStore();
  const owner = !st.status?.machineOnly;
  const expiring = owner ? expiringClients(st, now) : [];
  const sick = st.machines.flatMap((m) => problemsOf(m).map((p) => ({ m, p })));
  const team = useTeam();
  // The signer the app carries, newer than the one set up: it signs what the old one can't show.
  const [signer, setSigner] = useState<string>();
  useEffect(() => {
    if (owner) window.hermesh?.signerUpdate().then(setSigner, () => {});
  }, [owner]);
  // Requests to observe a session, on the device that made the link: only it can confirm them (docs/collaboration.md §3.1).
  const shareAsks = owner ? (st.sharing?.requests ?? []).filter((r) => r.here) : [];
  // People who ask to see a session shared on the web (docs/session-web-share.md §5.4).
  const pageAsks = (st.published?.sessions ?? []).flatMap((p) => asksOf(p).map((v) => ({ p, v })));
  // Invites by email to this account's own address (§4.10).
  const invited = owner ? (st.sharing?.invitesForMe ?? []) : [];
  // Messages people a session is shared with wrote, waiting for this owner (docs/collaboration-collaborator.md §3.5).
  const proposed = st.sessions.filter((s) => s.pendingProposals > 0);
  const count = sick.length + team.waiting.length + team.failed.length + st.pairings.length + shareAsks.length + pageAsks.length + invited.length + proposed.length + expiring.length + (signer ? 1 : 0);
  if (count === 0) return null;
  return (
    <section aria-label={t("attention.title")}>
      <div className="sec-h">{t("attention.title")}<span className="n">{count}</span></div>
      <div className="card attn" role="list">
        {sick.map(({ m, p }) => (
          <Row key={`${m.machineId}:${p.kind}`} icon="warn" tint={severe(p) ? "r" : "y"} title={problemTitle(m, p)} detail={problemBody(p)} wrap>
            {opensActivityMonitor(m, p) ? (
              <button className="btn" onClick={() => window.hermesh?.openActivityMonitor()}>{i18n.t("common:health.openActivityMonitor")}</button>
            ) : (
              <button className="btn" onClick={() => window.hermesh?.openSettings(`env/${m.machineId}`)}>{i18n.t("common:health.view")}</button>
            )}
          </Row>
        ))}
        {team.waiting.map((s) => {
          const words = questionWords(pendingQuestion(s), tc);
          return (
            <Row key={s.sessionId} icon="q" tint="y" title={displayTitle(s)} detail={words ? `${placeLine(st, s)} · ${words}` : placeLine(st, s)}>
              <QuickAnswer s={s} />
              <button className="btn" onClick={() => st.select(s.sessionId)}>{t("attention.open")}</button>
            </Row>
          );
        })}
        {st.pairings.map((p) => (
          <Row
            key={p.code}
            icon="key"
            tint="a"
            title={pairingTitle(p)}
            detail={
              p.confirmed ? (
                p.platform || p.hostname
              ) : (
                <Trans
                  t={t}
                  i18nKey="attention.pairingDetail"
                  values={{ device: p.platform || p.hostname, code: p.verificationCode }}
                  components={{ code: <code className="mono" /> }}
                />
              )
            }
          >
            <button className="btn primary" onClick={() => st.set({ sheet: { kind: "pairing", code: p.code } })}>{t(p.confirmed ? "attention.review" : "attention.verify")}</button>
          </Row>
        ))}
        {shareAsks.map((r) => {
          const s = st.sessions.find((x) => x.sessionId === r.sessionId);
          const hint = [r.requester?.provider, r.requester?.accountHint].filter(Boolean).join(" · ");
          return (
            <Row key={r.offerId} icon="persons" tint="a" title={tsh("attention.asks", { name: personName(r.requester), title: s ? displayTitle(s) : r.sessionId })} detail={hint}>
              <button className="btn primary" data-testid="attention-share" onClick={() => openSharePanel(st, r.sessionId)}>{tsh("attention.open")}</button>
            </Row>
          );
        })}
        {pageAsks.map(({ p, v }) => {
          const s = st.sessions.find((x) => x.sessionId === p.sessionId);
          return (
            <Row key={v.viewerId} icon="globe" tint="a" title={tsh("web.attention", { name: personName(viewerPerson(v)), title: s ? displayTitle(s) : "" })} detail={[v.provider, v.name && v.accountHint].filter(Boolean).join(" · ")}>
              <button className="btn primary" data-testid="attention-publish" onClick={() => openPublishPanel(st, p.sessionId)}>{tsh("attention.open")}</button>
            </Row>
          );
        })}
        {proposed.map((s) => (
          <Row
            key={`proposals:${s.sessionId}`}
            icon="persons"
            tint="y"
            title={tsh("attention.proposals", { name: s.pendingProposalAuthors.join(tsh("attention.and")), count: s.pendingProposals })}
            detail={displayTitle(s)}
          >
            <button className="btn primary" data-testid="attention-proposals" onClick={() => st.select(s.sessionId)}>{t("attention.open")}</button>
          </Row>
        ))}
        {invited.map((v) => (
          <Row key={v.offerId} icon="mail" tint="a" title={tsh("attention.invited", { name: personName(v.sharer) })} detail={tsh("attention.invitedDetail")}>
            <button className="btn primary" data-testid="attention-invite" onClick={() => st.set({ sheet: { kind: "shareAccept", url: v.link } })}>{tsh("attention.open")}</button>
          </Row>
        ))}
        {team.failed.map((s) => (
          <Row key={s.sessionId} icon="alert" tint="r" title={displayTitle(s)} detail={`${placeLine(st, s)} · ${s.progress?.lastFailure?.message || i18n.t("common:team.lastTurnFailed")}`}>
            <button className="btn" onClick={() => st.select(s.sessionId)}>{t("attention.open")}</button>
          </Row>
        ))}
        {expiring.map((c) => {
          const days = Math.max(0, Math.ceil(((dateOf(c.expiresAt)?.getTime() ?? 0) - now.getTime()) / day));
          return (
            <Row key={c.clientId} icon="clock" tint="y" title={t("attention.expires", { label: c.label, count: days })} detail={t("attention.expiresDetail")}>
              <button className="btn" onClick={() => st.set({ sheet: { kind: "scope", clientId: c.clientId, renew: true } })}>{t("attention.renew")}</button>
            </Row>
          );
        })}
        {signer && (
          <Row icon="shield" tint="a" title={t("attention.signer")} detail={t("attention.signerDetail", { version: signer })}>
            <button
              className="btn"
              onClick={() =>
                st.run(async () => {
                  await window.hermesh?.updateSigner();
                  setSigner(await window.hermesh?.signerUpdate());
                }, t("attention.signerUpdated"))
              }
            >
              {t("attention.updateSigner")}
            </button>
          </Row>
        )}
      </div>
    </section>
  );
}

function pairingTitle(p: PairingDetails): string {
  switch (p.kind) {
    case PairingKind.DEVICE:
      return i18n.t("overview:attention.pairingDevice", { label: p.label });
    case PairingKind.CLIENT:
      return i18n.t("overview:attention.pairingClient", { label: p.label });
    default:
      return i18n.t("overview:attention.pairingMachine", { label: p.label });
  }
}

function Row({ icon, tint, title, detail, wrap, children }: { icon: string; tint: string; title: string; detail: ReactNode; wrap?: boolean; children: ReactNode }) {
  return (
    <div className="arow" role="listitem">
      <span className={`ai ${tint}`}><Icon name={icon} /></span>
      <div className="at">
        <b>{title}</b>
        <span className={wrap ? "wrap" : undefined} title={!wrap && typeof detail === "string" ? detail : undefined}>{detail}</span>
      </div>
      {children}
    </div>
  );
}
