import { useState } from "react";
import { useTranslation } from "react-i18next";
import { agoText, dateOf } from "@hermesh/core";
import { ProposalStatus, type MessageProposal, type ModelSelection } from "@hermesh/proto/session";
import type { SharePerson } from "@hermesh/proto/local";
import { Icon } from "../icons";
import { PersonAvatar } from "../share/Share";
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

/** What a proposal says in one line: its words, else what it answers or attaches. */
export function proposalPreview(p: MessageProposal, approvesPlan: string): string {
  if (p.requestId) {
    if (p.approvePlan) return approvesPlan;
    const said = Object.values(p.answers).flatMap((a) => [...a.selectedOptions, a.customText].filter(Boolean));
    return said.join(" · ") || p.text;
  }
  return p.text || p.attachments.map((a) => a.name).join(", ");
}

export function ProposalCards({ proposals, me, isOwner, ownerName, mode, model, person, busy, act }: {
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
  /** The person behind an author's id, for their picture. */
  person: (id: string, label: string) => SharePerson;
  /** The proposal being sent, declined or changed now. */
  busy: string;
  act: ProposalActions;
}) {
  const { t } = useTranslation("share");
  const [open, setOpen] = useState("");
  const waiting = proposals.filter((p) => p.status === ProposalStatus.PENDING);
  const declined = proposals.filter((p) => p.status === ProposalStatus.DECLINED && !p.acknowledged && p.author?.id === me);
  if (waiting.length === 0 && declined.length === 0) return null;
  const name = (p: MessageProposal) => (p.author?.id === me ? t("you", { name: p.author?.label ?? "" }) : p.author?.label ?? "");
  const now = new Date();
  const plan = t("proposal.approvesPlan");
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
              if (open !== p.proposalId) {
                return (
                  <button key={p.proposalId} type="button" className="wrow" data-testid="proposal" onClick={() => setOpen(p.proposalId)}>
                    {avatar}
                    <b>{name(p)}</b>
                    <span className="wv">{p.requestId && !p.approvePlan ? t("proposal.answerPrefix") : ""}{proposalPreview(p, plan)}</span>
                    <Icon name="chevR" />
                  </button>
                );
              }
              const at = dateOf(p.updatedAt ?? p.createdAt);
              const otherModel = p.modelSelection?.model && (p.modelSelection.model !== model?.model || p.modelSelection.instanceId !== model?.instanceId);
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
                  <div className="wdet-x" data-testid="proposal-text">{proposalPreview(p, plan)}</div>
                  {(p.attachments.length > 0 || otherModel) && (
                    <div className="wdet-m">
                      {p.attachments.map((a) => (
                        <span key={a.blobSha256} className="qx-tag"><Icon name="doc" className="sm" />{a.name}</span>
                      ))}
                      {otherModel && <span className="qx-tag">{t("proposal.model", { model: p.modelSelection!.model })}</span>}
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
