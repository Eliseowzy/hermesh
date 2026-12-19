import { useContext, useState } from "react";
import { useTranslation } from "react-i18next";
import { agoText, codingAgentTitle, dateOf } from "@hermesh/core";
import {
  DispatchIntent,
  InteractionMode,
  ProposalStatus,
  type AttachmentRef,
  type MessageProposal,
  type ModelSelection,
} from "@hermesh/proto/session";
import type { SharePerson } from "@hermesh/proto/local";
import { sessions as sessionApi } from "../api";
import { Icon } from "../icons";
import { PersonAvatar } from "../share/Share";
import { isImageAttachment, opensInApp } from "./attachments";
import { QuoteShow } from "./Chat";
import { sizeText } from "./files/files";
import { openAttachmentLightbox } from "./files/ImageLightbox";
import { openAttachment } from "./files/panel";
import "./proposals.css";

// Messages a collaborator wrote that wait for the session's owner
// (docs/collaboration-collaborator.md §3.2), above the composer with the
// queue and the agent's requests. Everyone in the session sees them; the
// owner sends or declines, the author edits or withdraws.

export type ProposalActions = {
  send: (p: MessageProposal) => void;
  decline: (p: MessageProposal) => void;
  edit: (p: MessageProposal) => void;
  withdraw: (p: MessageProposal) => void;
  acknowledge: (p: MessageProposal) => void;
};

function isPurePlanApproval(p: MessageProposal): boolean {
  return Boolean(p.requestId && p.approvePlan && Object.keys(p.answers).length === 0 && !p.text.trim());
}

/** What a proposal says in one line: its words, else what it answers, quotes, or attaches. */
export function proposalPreview(p: MessageProposal, approvesPlan: string): string {
  const text = p.text.trim();
  if (p.requestId) {
    if (isPurePlanApproval(p)) return approvesPlan;
    const said = Object.keys(p.answers)
      .sort()
      .flatMap((k) => {
        const a = p.answers[k]!;
        return [...a.selectedOptions, a.customText.trim()].filter(Boolean);
      });
    if (said.length > 0) return text ? `${said.join(" · ")} · ${p.text}` : said.join(" · ");
    if (text) return p.text;
  }
  if (text) return p.text;
  for (const q of p.quotes) {
    const qText = q.note.trim() || q.text.trim();
    if (qText) return qText;
  }
  return p.attachments.map((a) => a.name).join(", ");
}

export function openProposedAttachment(p: MessageProposal, a: AttachmentRef, sessionId?: string, machineId?: string) {
  const sid = sessionId || p.sessionId;
  const mid = machineId ?? "";
  const pictures = p.attachments.filter(isImageAttachment);
  if (isImageAttachment(a)) {
    openAttachmentLightbox(sid, mid, pictures, pictures.indexOf(a));
    return;
  }
  const file = { session: sid, run: "", path: a.name, blob: { machine: mid, sha: a.blobSha256 } };
  if (opensInApp(a.name) && sid) {
    openAttachment(file, a.sizeBytes);
    return;
  }
  if (window.hermesh?.quickLookSessionFile) {
    void window.hermesh.quickLookSessionFile(file, a.name);
    return;
  }
  void sessionApi.downloadBlob({ sessionId: sid, machineId: mid, blobSha256: a.blobSha256 });
}

export function ProposalCards({ proposals, me, isOwner, ownerName, mode, model, agent, interactionMode, sessionId, machineId, initialOpen, person, busy, act }: {
  proposals: MessageProposal[];
  /** This owner's id: whose own proposals these may be. */
  me: string;
  /** This device's owner owns the session: Send and Decline are theirs. */
  isOwner: boolean;
  /** The session owner's name, as the others call them. */
  ownerName: string;
  /** The session's permission mode now, in words: what a message sent now runs with. */
  mode: string;
  /** The session's model now: a proposal names its own only when it differs. */
  model: ModelSelection | undefined;
  /** Fallback session provider id when `model` has no `instanceId`. */
  agent?: string;
  /** The session's current interaction mode (`CODE` or `PLAN`). */
  interactionMode?: InteractionMode;
  /** Session and machine ids for inspecting proposal attachments. */
  sessionId?: string;
  machineId?: string;
  /** Initial expanded proposal id (used by tests). */
  initialOpen?: string;
  /** The person behind an author's id, for their picture. */
  person: (id: string, label: string) => SharePerson;
  /** The proposal being sent, declined or changed now. */
  busy: string;
  act: ProposalActions;
}) {
  const { t } = useTranslation("share");
  const { t: tt } = useTranslation("thread");
  const { t: ts } = useTranslation("session");
  const showQuote = useContext(QuoteShow);
  const [open, setOpen] = useState(initialOpen ?? "");
  const waiting = proposals.filter((p) => p.status === ProposalStatus.PENDING);
  const declined = proposals.filter((p) => p.status === ProposalStatus.DECLINED && !p.acknowledged && p.author?.id === me);
  if (waiting.length === 0 && declined.length === 0) return null;
  const name = (p: MessageProposal) => (p.author?.id === me ? t("you", { name: p.author?.label ?? "" }) : p.author?.label ?? "");
  const now = new Date();
  const plan = t("proposal.approvesPlan");
  const curInstance = model?.instanceId || agent || "";
  const curModel = model?.model ?? "";

  return (
    <>
      {waiting.length > 0 && (
        <div className={`knote wait ${isOwner ? "ask" : ""}`} data-testid="proposals">
          <div className="wh">
            <b>{isOwner ? t("proposal.forYou") : t("proposal.forOwner", { name: ownerName })}</b>
            <span>{waiting.length}</span>
          </div>
          <div className={`wrows ${waiting.some((p) => p.proposalId === open) ? "has-open" : ""}`}>
            {waiting.map((p) => {
              const mine = p.author?.id === me;
              const avatar = <PersonAvatar person={person(p.author?.id ?? "", p.author?.label ?? "")} size="xs" />;
              const purePlan = isPurePlanApproval(p);
              if (open !== p.proposalId) {
                return (
                  <button key={p.proposalId} type="button" className="wrow" data-testid="proposal" onClick={() => setOpen(p.proposalId)}>
                    {avatar}
                    <b>{name(p)}</b>
                    <span className="wv">{p.requestId && !purePlan ? t("proposal.answerPrefix") : ""}{proposalPreview(p, plan)}</span>
                    <Icon name="chevR" />
                  </button>
                );
              }
              const at = dateOf(p.updatedAt ?? p.createdAt);
              const sel = p.modelSelection;
              const providerChanged = Boolean(sel?.instanceId && sel.instanceId !== curInstance);
              const modelChanged = Boolean(sel?.model && sel.model !== curModel);
              const modelBadge = providerChanged
                ? (sel!.model ? `${codingAgentTitle(sel!.instanceId)} · ${sel!.model}` : codingAgentTitle(sel!.instanceId))
                : modelChanged
                  ? t("proposal.model", { model: sel!.model })
                  : "";
              const curInteractionMode = interactionMode !== undefined && interactionMode !== InteractionMode.UNSPECIFIED ? interactionMode : InteractionMode.CODE;
              const modeBadge =
                p.interactionMode !== InteractionMode.UNSPECIFIED && p.interactionMode !== curInteractionMode
                  ? tt(p.interactionMode === InteractionMode.PLAN ? "mode.plan" : "mode.code")
                  : "";
              const intentBadge =
                p.intent === DispatchIntent.STEER
                  ? tt("composer.steerThisTurn")
                  : p.intent === DispatchIntent.FRESH_CONTEXT
                    ? t("proposal.freshContext")
                    : "";
              const bodyText = p.requestId
                ? proposalPreview(p, plan)
                : p.text.trim()
                  ? p.text
                  : p.quotes.length === 0
                    ? proposalPreview(p, plan)
                    : "";
              const hasTags = p.attachments.length > 0 || Boolean(modelBadge || modeBadge || intentBadge);
              const off = busy === p.proposalId;
              return (
                <div key={p.proposalId} className="wdet" data-testid="proposal-open">
                  <button type="button" className="wrow" title={t("proposal.collapse")} onClick={() => setOpen("")}>
                    {avatar}
                    <b>{name(p)}</b>
                    <span className="wt">
                      {[p.requestId ? t("proposal.answers") : "", at ? agoText(at, now) : "", p.revision > 1 ? t("proposal.edited") : ""].filter(Boolean).join(" · ")}
                    </span>
                    <Icon name="chevD" />
                  </button>
                  <div className="wdet-x" data-testid="proposal-text">
                    {p.quotes.map((q, i) => {
                      const whoLabel = q.own ? ts("chat.quoteOwn") : ts("chat.quoteAgent");
                      return showQuote && q.itemId ? (
                        <button
                          key={`${q.itemId}:${i}`}
                          type="button"
                          className="wdet-q"
                          data-testid="proposal-quote"
                          onClick={() => showQuote({ ref: q.itemId, own: q.own, text: q.text, partial: q.partial })}
                        >
                          <span className="wdet-qw">{whoLabel}: “{q.text}”</span>
                          {q.note && <span className="wdet-qn">{q.note}</span>}
                        </button>
                      ) : (
                        <div key={`${q.itemId}:${i}`} className="wdet-q" data-testid="proposal-quote">
                          <span className="wdet-qw">{whoLabel}: “{q.text}”</span>
                          {q.note && <span className="wdet-qn">{q.note}</span>}
                        </div>
                      );
                    })}
                    {bodyText !== "" && <div>{bodyText}</div>}
                  </div>
                  {hasTags && (
                    <div className="wdet-m">
                      {p.attachments.map((a) => {
                        const meta = [a.sizeBytes > 0n ? sizeText(a.sizeBytes) : "", a.mimeType].filter(Boolean).join(" · ");
                        return (
                          <button
                            key={a.blobSha256 || a.name}
                            type="button"
                            className="qx-tag"
                            data-testid="proposal-attachment"
                            title={[a.name, meta].filter(Boolean).join(" · ")}
                            onClick={() => openProposedAttachment(p, a, sessionId, machineId)}
                          >
                            <Icon name="doc" className="sm" />
                            {meta ? `${a.name} · ${meta}` : a.name}
                          </button>
                        );
                      })}
                      {modelBadge && <span className="qx-tag">{modelBadge}</span>}
                      {modeBadge && <span className="qx-tag">{modeBadge}</span>}
                      {intentBadge && <span className="qx-tag">{intentBadge}</span>}
                    </div>
                  )}
                  <div className="wdet-f">
                    <span>{isOwner ? (mode ? t("proposal.runsAs", { mode }) : "") : t("proposal.forOwner", { name: ownerName })}</span>
                    {isOwner ? (
                      <>
                        <button className="btn wbtn" disabled={off} data-testid="proposal-decline" onClick={() => act.decline(p)}>{t("proposal.decline")}</button>
                        <button className="btn wbtn primary" disabled={off} data-testid="proposal-send" onClick={() => act.send(p)}>{t("proposal.send")}</button>
                      </>
                    ) : mine ? (
                      <>
                        {!p.requestId && <button className="btn wbtn" disabled={off} data-testid="proposal-edit" onClick={() => act.edit(p)}>{t("proposal.edit")}</button>}
                        <button className="btn wbtn" disabled={off} data-testid="proposal-withdraw" onClick={() => act.withdraw(p)}>{t("proposal.withdraw")}</button>
                      </>
                    ) : null}
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      )}
      {declined.map((p) => (
        <div key={p.proposalId} className="knote wait" data-testid="proposal-declined">
          <div className="wrow still">
            <PersonAvatar person={person(p.resolvedBy?.id ?? "", ownerName)} size="xs" />
            <b>{t("proposal.declined", { name: ownerName })}</b>
            <span className="wv" title={proposalPreview(p, plan)}>{proposalPreview(p, plan)}</span>
            <button className="btn wbtn" disabled={busy === p.proposalId} data-testid="proposal-ack" onClick={() => act.acknowledge(p)}>{t("proposal.ok")}</button>
          </div>
        </div>
      ))}
    </>
  );
}
