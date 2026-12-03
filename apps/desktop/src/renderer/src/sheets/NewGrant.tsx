import { Fragment, useState } from "react";
import { Trans, useTranslation } from "react-i18next";
import type { PairingDetails } from "@hermesh/proto/local";
import { scopeComplete } from "@hermesh/core";
import { Mark, methodBlocked, personalAgents, type ConnectMethod } from "@hermesh/ui";
import { PersonalAgentIcon } from "../components";
import { useConnect, Waiting } from "../connect";
import { Icon } from "../icons";
import { kindName, mcpServer, mcpState } from "../personal";
import "../firstrun/firstrun.css";
import { useStore } from "../store";
import { ErrorLine, SignerWaiting } from "./common";
import { SelfReport } from "./Pairing";
import { ScopeRows } from "./Scope";

/**
 * Connect Agent…: how it connects (the CLI, or MCP once the owner has turned
 * it on: docs/connect-methods.md), the app, what to send it, and once any
 * agent's request arrives, what it may use and approve (useConnect); the
 * verification code is compared in the signer's window.
 */
export function NewGrantSheet({ method }: { method?: ConnectMethod }) {
  const { t } = useTranslation("sheets");
  const st = useStore();
  const c = useConnect(method);
  const { request, act } = c;
  const [done, setDone] = useState<string>();
  const server = mcpServer(st.status);
  const mcpOn = mcpState(st.status).on;
  // An own server that serves no MCP gives no address.
  const noMcp = c.method === "mcp" && mcpOn && !st.status?.hosted && !st.status?.mcpUrl;
  const name = kindName(c.kind, c.method);

  const approve = async (p: PairingDetails) => {
    const rest = c.waiting.length;
    if (!(await c.approve(p))) return;
    if (rest) st.show(t("pairing.approvedClient", { name: p.label }));
    else setDone(p.label);
  };

  return (
    <>
      <div className="sheet-top">
        <h3 id="sheet-title">{t("newGrant.title")}</h3>
        <button type="button" className="tb" aria-label={t("close")} title={t("close")} onClick={() => st.set({ sheet: null })}>
          <Icon name="x" />
        </button>
      </div>
      {done ? (
        <div className="big-ok">
          <span className="okc"><Icon name="check" /></span>
          <b style={{ fontSize: 15 }}>{t("newGrant.connected", { name: done })}</b>
          <span className="muted" style={{ fontSize: 12.5 }}>{t("newGrant.tryIt")}</span>
        </div>
      ) : request ? (
        <Fragment key={request.code}>
          <p className="sub">{t(request.confirmed ? "newGrant.requestBodyConfirmed" : "newGrant.requestBody", { name: request.label })}</p>
          {!act.busy && <Waiting c={c} another />}
          <p className="sheet-q pa-who">
            <PersonalAgentIcon kind={c.requestKind!} size={28} />
            {t("pairing.canUse", { name: request.label })}
          </p>
          <ScopeRows scope={c.scope} onChange={c.setScope} />
          <p className="sheet-note muted">{t("pairing.scopeNote")}</p>
          <p className="sheet-note muted"><SelfReport p={request} /></p>
          <ErrorLine text={act.error} />
          {act.busy && (
            <SignerWaiting detail={request.confirmed ? t("pairing.signerConfirmed") : t("newGrant.signerDetail", { name: request.label })} />
          )}
        </Fragment>
      ) : (
        <>
          <div className="seg pa-method" role="tablist" aria-label={t("newGrant.methods")}>
            <button role="tab" aria-selected={c.method === "cli"} className={c.method === "cli" ? "on" : ""} onClick={() => c.setMethod("cli")}>
              {t("newGrant.cli")}
              <em>{t("newGrant.recommended")}</em>
            </button>
            <button role="tab" aria-selected={c.method === "mcp"} className={c.method === "mcp" ? "on" : ""} onClick={() => c.setMethod("mcp")}>
              {t("newGrant.mcp")}
              {!mcpOn && <Icon name="lock" className="sm" />}
            </button>
          </div>
          <Waiting c={c} />
          {c.method === "mcp" && !mcpOn ? (
            <div className="pa-locked" data-testid="mcp-off">
              <span className="pa-lock"><Icon name="lock" /></span>
              <b>{t("newGrant.mcpOffTitle")}</b>
              <p>{t("newGrant.mcpOffBody", { server })}</p>
              <button className="btn" onClick={() => st.set({ sheet: { kind: "mcpOn", then: "newGrant" } })}>{t("newGrant.mcpTurnOn")}</button>
            </div>
          ) : (
            <>
              <p className={`pa-trust ${c.method}`}>
                <Icon name={c.method === "cli" ? "shield" : "warn"} />
                <span><Trans t={t} i18nKey={c.method === "cli" ? "newGrant.cliTrust" : "newGrant.mcpTrust"} values={{ server }} components={{ b: <b /> }} /></span>
              </p>
              <div className="pa-pick" role="radiogroup" aria-label={t("newGrant.pick")}>
                {personalAgents.map((k) => {
                  const off = methodBlocked(k, c.method);
                  return (
                    <button key={k.id} className={`pa ${k.id === c.kind.id ? "on" : ""} ${off ? "off" : ""}`} role="radio" aria-checked={k.id === c.kind.id} aria-label={kindName(k, c.method)} onClick={() => c.pick(k.id)}>
                      <span className="pa-tile">
                        <PersonalAgentIcon kind={k} size={40} />
                        {off && <i>{t(k.only === "mcp" ? "newGrant.onlyMcp" : "newGrant.useCli")}</i>}
                      </span>
                      <b>{kindName(k, c.method)}</b>
                    </button>
                  );
                })}
              </div>
              {c.blocked ? (
                // A chat app runs no commands; an agent that does keeps its own key: nothing to send it this way.
                <div className="pa-locked" data-testid="method-blocked">
                  <b>{t(c.method === "cli" ? "newGrant.cantCliTitle" : "newGrant.useCliTitle", { name })}</b>
                  <p>{t(c.method === "cli" ? "newGrant.cantCliBody" : "newGrant.useCliBody", { name, server })}</p>
                  <button className="btn" onClick={() => c.setMethod(c.method === "cli" ? "mcp" : "cli")}>{t(c.method === "cli" ? "newGrant.switchMcp" : "newGrant.switchCli")}</button>
                </div>
              ) : noMcp ? (
                <p className="sub">{t("newGrant.mcpNone")}</p>
              ) : (
                <>
                  {c.other && (
                    <div className="pa-name">
                      <label htmlFor="cf-name">{t("newGrant.name")}</label>
                      <input id="cf-name" className="field" maxLength={64} value={c.otherName} onChange={(e) => c.rename(e.target.value)} />
                    </div>
                  )}
                  {c.method === "mcp" && c.kind.connector && (
                    <div className="seg pa-way" role="tablist">
                      <button role="tab" aria-selected={c.connector} className={c.connector ? "on" : ""} onClick={() => c.setConnector(true)}>{t("newGrant.wayConnector")}</button>
                      <button role="tab" aria-selected={!c.connector} className={c.connector ? "" : "on"} onClick={() => c.setConnector(false)}>{t("newGrant.wayMessage")}</button>
                    </div>
                  )}
                  <p className="sub">{c.method === "cli" ? t("newGrant.messageBody") : c.connector ? t("newGrant.addConnector", { name }) : t("newGrant.sendTo", { name: c.label })}</p>
                  <div className="pa-msg">
                    <div className={`msgbox sel-text ${c.connector ? "mono" : ""}`} data-testid="connect-text">{c.message}</div>
                    <button className={`btn sm ${c.copied ? "" : "primary"}`} onClick={c.copy}>
                      <Icon name={c.copied ? "check" : "copy"} />
                      {c.copied ? t("copied") : t("copy")}
                    </button>
                  </div>
                  {c.method === "cli" && c.kind.id === "claude" && (
                    <p className="pa-note">
                      {t("newGrant.cliNoteClaude")}
                      <button className="link" onClick={() => c.setMethod("mcp")}>{t("newGrant.switchMcp")}</button>
                    </p>
                  )}
                  {c.connector && <p className="pa-note">{t(c.kind.id === "chatgpt" ? "newGrant.whereChatgpt" : "newGrant.whereClaude")}</p>}
                  {c.method === "mcp" && !c.kind.only && !c.other && (
                    <p className="pa-note">
                      {c.kind.id === "claude" ? t("newGrant.preferCliClaude") : t("newGrant.preferCli", { name })}
                      <button className="link" onClick={() => c.setMethod("cli")}>{t("newGrant.switchCli")}</button>
                    </p>
                  )}
                  <div className="pa-wait">
                    <Mark size={16} variant="seq" />
                    {c.method === "mcp" ? t("newGrant.waitingMcp") : c.copied ? t("newGrant.waiting", { name: c.label }) : t("newGrant.copyHint", { name: c.label })}
                  </div>
                </>
              )}
            </>
          )}
        </>
      )}
      {(done || request) && (
        <div className="sheet-foot">
          {!done && request && !act.busy && <button className="btn left" onClick={() => c.deny(request, t("newGrant.denied"))}>{t("deny")}</button>}
          <button className="btn" onClick={() => st.set({ sheet: null })}>{done ? t("done") : t("cancel")}</button>
          {!done && request && !act.busy && <button className="btn primary" disabled={!scopeComplete(c.scope)} onClick={() => approve(request)}>
            <Icon name="lock" />
            {t("approve")}
          </button>}
        </div>
      )}
    </>
  );
}
