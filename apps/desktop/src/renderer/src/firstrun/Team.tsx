import { useEffect, useState, type CSSProperties } from "react";
import { useTranslation } from "react-i18next";
import { codingAgentIds, codingAgentTitle } from "@hermesh/core";
import type { Machine } from "@hermesh/proto/local";
import { AgentLogo, Mark } from "@hermesh/ui";
import { logins, ready, sortAgents, useMissingAgentList } from "../AgentList";
import { noteLoginStarted, useCheckAgents, useRecheckAgents } from "../agents";
import { Icon } from "../icons";
import { ImportCards } from "./ImportCard";
import { rise } from "./Stage";

// 2 Agent providers (docs/cold-start-prd.md §5.4): this Mac's, looked for (at least 2.2s, the
// sweep once and a little), then listed: the installed ones, signed in or not.

/** Long enough for the sweep to be seen once, whatever the check takes. */
const SEARCH_MS = 2200;

/** Whether the step (once active) is still looking: the check has not answered, or the sweep has not played. */
export function useSearching(m: Machine | undefined, active: boolean): boolean {
  const searching = sortAgents(m?.status?.agents).searching;
  const [held, setHeld] = useState(true);
  useCheckAgents(active);
  useEffect(() => {
    if (!active) return;
    setHeld(true);
    const timer = setTimeout(() => setHeld(false), SEARCH_MS);
    return () => clearTimeout(timer);
  }, [active]);
  return held || searching || !m;
}

export function Searching() {
  const { t } = useTranslation("firstrun");
  return (
    <div className="fr-main">
      <div className="fr-center">
        <Mark size={52} variant="draw" delay={200} />
        <h2 className="fr-title in" style={{ marginTop: 24, fontSize: 19 }}>
          {t("team.searching")}
        </h2>
        <div className="fr-sweep in" style={rise(1)} aria-hidden="true">
          {codingAgentIds.filter((id) => id !== "gemini").map((id, i) => (
            <span key={id} style={{ "--i": i } as CSSProperties}>
              <AgentLogo agent={id} size={32} />
            </span>
          ))}
        </div>
      </div>
    </div>
  );
}

export function Team({ m, next }: { m: Machine; next: () => void }) {
  const { t } = useTranslation("firstrun");
  const agents = sortAgents(m.status?.agents);
  const missingList = useMissingAgentList(agents);
  const readyCount = agents.installed.filter(ready).length;
  const [ran, setRan] = useState(false);
  useRecheckAgents(ran && agents.installed.some((a) => !a.loggedIn));
  const canGo = readyCount > 0;
  const none = agents.installed.length === 0;
  const tall = none || agents.installed.length > 5;

  return (
    <>
      <div className={tall ? "fr-main" : "fr-main mid"} style={tall ? { paddingTop: 26 } : undefined}>
        <h2 className="fr-title in" style={rise(0)}>
          {none ? t("team.none") : t("team.found", { count: agents.installed.length })}
        </h2>
        <p className="fr-text in" style={rise(1)}>
          {none ? t("team.noneBody") : t("team.sub")}
        </p>
        <div className="fr-grp fr-team" role="list" aria-label={t("team.agents")}>
          {(none ? missingList.names.map((name) => ({ name, available: false, loggedIn: false, version: "" })) : agents.installed).map((a, i) => (
            <div key={a.name} className="fr-row lead in" role="listitem" style={rise(i + 2)} aria-label={codingAgentTitle(a.name)}>
              <AgentLogo agent={a.name} size={30} />
              <div className="t">
                <div className="n">{codingAgentTitle(a.name)}</div>
                {a.version && <div className="d mono">{a.version}</div>}
              </div>
              {!a.available ? (
                <span className="v">{t("team.notInstalled")}</span>
              ) : a.loggedIn ? (
                <span className="v ok">
                  <span className="fr-pop" style={{ animationDelay: `${(i + 2) * 80 + 500}ms` }}>
                    <Icon name="check" />
                  </span>
                  {t("team.signedIn")}
                </span>
              ) : (
                <>
                  <span className="v warn">{t("team.notSignedIn")}</span>
                  {logins[a.name] && (
                    <button className="btn" onClick={() => (window.hermesh?.runInTerminal(logins[a.name].key), noteLoginStarted(a.name), setRan(true))}>
                      {t("team.runInTerminal")}
                    </button>
                  )}
                </>
              )}
            </div>
          ))}
        </div>
        {none && missingList.toggle}
        {!none && <ImportCards m={m} />}
      </div>
      <div className="fr-end in" style={rise(5)}>
        <p className="fr-note">
          <Icon name="shield" />
          {t("prepare.promise")}
        </p>
        {!canGo && (
          <button className="link" onClick={next}>
            {t("team.later")}
          </button>
        )}
        <button className="btn primary md" disabled={!canGo} onClick={next}>
          {t("team.next")}
        </button>
      </div>
    </>
  );
}
