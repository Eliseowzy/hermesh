import { useState } from "react";
import { useTranslation } from "react-i18next";
import { local } from "../api";
import { Icon } from "../icons";
import { mcpServer } from "../personal";
import "../firstrun/firstrun.css";
import { useStore } from "../store";
import { ErrorLine, SignerWaiting, useAction } from "./common";

/**
 * Turn On MCP Connections (docs/connect-methods.md §4): the two ways to
 * connect side by side, what a compromised server could do and what bounds
 * it, a box to tick, then the signer (the next root cert says so). Asked
 * from Connect Agent…, it goes back there, to MCP.
 */
export function McpOnSheet({ then }: { then?: "newGrant" }) {
  const { t } = useTranslation("sheets");
  const st = useStore();
  const act = useAction();
  const [ack, setAck] = useState(false);
  const server = mcpServer(st.status);
  const back = () => st.set({ sheet: then ? { kind: "newGrant", method: "mcp" } : null });
  const turnOn = async () => {
    if (!(await act.go(() => local.setMCPAllowed({ allowed: true })))) return;
    await st.refresh();
    back();
    st.show(t("mcpOn.done"));
  };
  return (
    <>
      <h3 id="sheet-title">{t("mcpOn.title")}</h3>
      <p className="sub">{t("mcpOn.body")}</p>
      <div className="mcp-cmp">
        <div className="cli">
          <b><Icon name="shield" />{t("mcpOn.cliTitle")}</b>
          {t("mcpOn.cliBody")}
        </div>
        <div className="mcp">
          <b><Icon name="warn" />{t("mcpOn.mcpTitle")}</b>
          {t("mcpOn.mcpBody", { server })}
        </div>
      </div>
      <p className="pa-trust mcp">
        <Icon name="warn" />
        <span>{t("mcpOn.risk", { server })}</span>
      </p>
      <ul className="mcp-limits">
        <li>{t("mcpOn.limitApprove")}</li>
        <li>{t("mcpOn.limitExpire")}</li>
        <li>{t("mcpOn.limitOff")}</li>
        <li>{t("mcpOn.limitCli")}</li>
      </ul>
      <ErrorLine text={act.error} />
      {act.busy ? (
        <SignerWaiting detail={t("mcpOn.signerDetail")} />
      ) : (
        <label className="mcp-ack">
          <input type="checkbox" checked={ack} onChange={(e) => setAck(e.target.checked)} />
          {t("mcpOn.ack", { server })}
        </label>
      )}
      <div className="sheet-foot">
        <button className="btn" onClick={back}>{t("cancel")}</button>
        {!act.busy && (
          <button className="btn primary" disabled={!ack} onClick={turnOn}>
            <Icon name="lock" />
            {t("mcpOn.turnOn")}
          </button>
        )}
      </div>
    </>
  );
}
