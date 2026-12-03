import { useEffect, useRef, useState } from "react";
import { Trans, useTranslation } from "react-i18next";
import { ProxyMode } from "@hermesh/proto/identity";
import type { Machine } from "@hermesh/proto/local";
import type { AgentStatus } from "@hermesh/proto/machine";
import { codingAgentTitle } from "@hermesh/core";
import { AgentTile } from "@hermesh/ui";
import { sortAgents } from "../AgentList";
import { local } from "../api";
import { Icon } from "../icons";
import { machineAnswers } from "../skew";
import { errorText, useStore } from "../store";
import { Switch, useDismiss } from "./common";
import { envTitle } from "./Environment";
import {
  commitBypassInput,
  defaultEnvRouteLabel,
  DOMESTIC_DIRECT_AGENTS,
  draftFromStatus,
  machineProviderOverrides,
  toProxyConfigInit,
  type NetworkProxyConfigInput,
  type ProxyDraft,
} from "./networkModel";

type TestState =
  | { kind: "idle" }
  | { kind: "running" }
  | { kind: "ok"; millis: number; detail: string }
  | { kind: "bad"; message: string };

/** The ? button in the Network title bar: priority flow and three concise notes. */
export function NetworkHelp() {
  const { t } = useTranslation("settings");
  const [open, setOpen] = useState(false);
  const wrap = useRef<HTMLSpanElement>(null);
  useDismiss(open, wrap, () => setOpen(false));
  return (
    <span className="proj-help-wrap no-drag" ref={wrap}>
      <button
        type="button"
        className={`proj-qbtn ${open ? "on" : ""}`}
        aria-label={t("network.helpLabel")}
        aria-expanded={open}
        title={t("network.helpLabel")}
        onClick={() => setOpen((v) => !v)}
      >
        <Icon name="q" />
      </button>
      {open && (
        <div className="proj-pop p-help grant-help-pop" role="dialog" aria-label={t("network.helpLabel")}>
          <div className="proj-help-mock" aria-hidden="true">
            <span className="grant-ftag">{t("network.helpFlowExceptions")}</span>
            <span>＞</span>
            <span className="grant-ftag">{t("network.helpFlowDefault")}</span>
          </div>
          <div className="proj-plist">
            <div>
              <b>{t("network.helpPriorityTitle")}</b>
              <span>{t("network.helpPriorityDesc")}</span>
            </div>
            <div>
              <b>{t("network.helpSocksTitle")}</b>
              <span>{t("network.helpSocksDesc")}</span>
            </div>
            <div>
              <b>{t("network.helpLinkTitle")}</b>
              <span>{t("network.helpLinkDesc")}</span>
            </div>
          </div>
        </div>
      )}
    </span>
  );
}

/** Wrapping token/tag chips input for proxy bypass rules (hosts, wildcards, IPs, CIDRs). */
export function BypassTokenField({
  items,
  disabled,
  draftText,
  onDraftTextChange,
  onChange,
}: {
  items: string[];
  disabled?: boolean;
  draftText?: string;
  onDraftTextChange?: (next: string) => void;
  onChange: (next: string[]) => void;
}) {
  const { t } = useTranslation("settings");
  const [innerText, setInnerText] = useState("");
  const text = draftText !== undefined ? draftText : innerText;
  const setText = (v: string) => {
    if (onDraftTextChange) onDraftTextChange(v);
    else setInnerText(v);
  };
  const [flashed, setFlashed] = useState("");
  const inpRef = useRef<HTMLInputElement>(null);
  const flashTimer = useRef<ReturnType<typeof setTimeout>>(undefined);

  useEffect(() => () => clearTimeout(flashTimer.current), []);

  const triggerFlash = (token: string) => {
    if (!token) return;
    clearTimeout(flashTimer.current);
    setFlashed(token);
    flashTimer.current = setTimeout(() => setFlashed(""), 400);
  };

  const commit = (raw: string) => {
    if (!raw.trim()) {
      setText("");
      return;
    }
    const res = commitBypassInput(items, raw);
    setText("");
    triggerFlash(res.flashed);
    if (res.nextList.length !== items.length || res.nextList.some((v, i) => v !== items[i])) {
      onChange(res.nextList);
    }
  };

  return (
    <div
      className={`net-tag-box ${disabled ? "off" : ""}`}
      data-testid="bypass-token-box"
      onClick={() => !disabled && inpRef.current?.focus()}
    >
      <span
        className={`net-chip builtin ${flashed === "__builtin__" ? "flash" : ""}`}
        title="localhost, 127.0.0.1, ::1"
      >
        <span className="tx">localhost · 127.0.0.1</span>
      </span>
      {items.map((item, idx) => (
        <span
          key={item}
          className={`net-chip ${flashed === item ? "flash" : ""}`}
          title={t("network.doubleClickEdit")}
          onDoubleClick={(e) => {
            if (disabled) return;
            e.stopPropagation();
            const next = items.filter((_, i) => i !== idx);
            onChange(next);
            setText(item);
            requestAnimationFrame(() => {
              inpRef.current?.focus();
              inpRef.current?.select();
            });
          }}
        >
          <span className="tx">{item}</span>
          {!disabled && (
            <button
              type="button"
              aria-label={t("network.removeBypass", { item })}
              onClick={(e) => {
                e.stopPropagation();
                onChange(items.filter((_, i) => i !== idx));
              }}
            >
              ✕
            </button>
          )}
        </span>
      ))}
      <input
        ref={inpRef}
        className="net-tag-inp"
        value={text}
        disabled={disabled}
        placeholder={items.length === 0 ? t("network.bypassPlaceholder") : t("network.bypassPlaceholderMore")}
        spellCheck={false}
        onChange={(e) => setText(e.target.value)}
        onBlur={() => commit(text)}
        onPaste={(e) => {
          const pasted = e.clipboardData.getData("text");
          if (/[,，;\s\n]/.test(pasted)) {
            e.preventDefault();
            commit(`${text} ${pasted}`);
          }
        }}
        onKeyDown={(e) => {
          if (e.nativeEvent.isComposing) return;
          if (e.key === "Enter" || e.key === "," || e.key === "，" || e.key === ";" || e.key === " ") {
            if (text.trim()) {
              e.preventDefault();
              commit(text);
            } else if (e.key !== "Enter") {
              e.preventDefault();
            }
            return;
          }
          if (e.key === "Backspace" && text === "" && items.length > 0) {
            e.preventDefault();
            onChange(items.slice(0, -1));
          }
        }}
      />
    </div>
  );
}

function ProxyTestButton({
  state,
  disabled,
  onTest,
}: {
  state: TestState;
  disabled?: boolean;
  onTest: () => void;
}) {
  const { t } = useTranslation("settings");
  if (state.kind === "running") {
    return (
      <button type="button" className="net-in-btn" disabled aria-label={t("network.testing")}>
        <span className="net-spin" />
      </button>
    );
  }
  if (state.kind === "ok") {
    return (
      <button
        type="button"
        className="net-in-btn ok"
        disabled={disabled}
        title={state.detail || undefined}
        onClick={onTest}
      >
        <span className="net-dot-ok" />
        {t("network.testMs", { ms: state.millis })}
      </button>
    );
  }
  if (state.kind === "bad") {
    return (
      <button
        type="button"
        className="net-in-btn bad"
        disabled={disabled}
        title={state.message}
        onClick={onTest}
      >
        {state.message}
      </button>
    );
  }
  return (
    <button type="button" className="net-in-btn" disabled={disabled} onClick={onTest}>
      {t("network.test")}
    </button>
  );
}

/**
 * Shared 4-row proxy configuration block used across:
 * 1) Environment Default Connection (Proxy mode)
 * 2) Provider Exception modal Sheet
 * 3) Agent Provider detail page (Custom Proxy mode)
 */
export function ProxyConfigRows({
  draft,
  urlError,
  testState,
  disabled,
  placeholder = "http://127.0.0.1:7890",
  autoFocusUrl,
  bypassDraft,
  onBypassDraftChange,
  onChange,
  onCommit,
  onTest,
}: {
  draft: ProxyDraft;
  urlError?: boolean;
  testState: TestState;
  disabled?: boolean;
  placeholder?: string;
  autoFocusUrl?: boolean;
  bypassDraft?: string;
  onBypassDraftChange?: (v: string) => void;
  onChange: (next: ProxyDraft) => void;
  onCommit?: (next: ProxyDraft) => void;
  onTest: (current: ProxyDraft) => void;
}) {
  const { t } = useTranslation("settings");
  const urlRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (autoFocusUrl) urlRef.current?.focus();
  }, [autoFocusUrl]);

  return (
    <>
      <div className="frow net-row">
        <span className="net-lbl">{t("network.server")}</span>
        <div className={`net-url-box ${urlError ? "err" : ""}`}>
          <input
            ref={urlRef}
            aria-label={t("network.server")}
            value={draft.url}
            disabled={disabled}
            placeholder={placeholder}
            spellCheck={false}
            onChange={(e) => onChange({ ...draft, url: e.target.value })}
            onBlur={() => onCommit?.(draft)}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing) return;
              if (e.key === "Enter") (e.target as HTMLInputElement).blur();
            }}
          />
          <ProxyTestButton state={testState} disabled={disabled} onTest={() => onTest(draft)} />
        </div>
      </div>

      <div className="frow net-row">
        <span className="net-lbl">{t("network.authentication")}</span>
        <Switch
          on={draft.auth}
          label={t("network.authentication")}
          disabled={disabled}
          set={(on) => {
            const next: ProxyDraft = on
              ? { ...draft, auth: true }
              : { ...draft, auth: false, username: "", password: "", hasPassword: false };
            onChange(next);
            if (!on) onCommit?.(next);
          }}
        />
      </div>

      {draft.auth && (
        <div className="frow net-row">
          <span className="net-lbl">{t("network.credentials")}</span>
          <div className="net-auth-pair">
            <input
              className="net-plain-inp mono"
              aria-label={t("network.username")}
              value={draft.username}
              disabled={disabled}
              placeholder={t("network.username")}
              spellCheck={false}
              onChange={(e) => onChange({ ...draft, username: e.target.value })}
              onBlur={() => onCommit?.(draft)}
              onKeyDown={(e) => {
                if (e.nativeEvent.isComposing) return;
                if (e.key === "Enter") (e.target as HTMLInputElement).blur();
              }}
            />
            <input
              className="net-plain-inp mono"
              type="password"
              aria-label={t("network.password")}
              value={draft.password}
              disabled={disabled}
              placeholder={draft.hasPassword ? "••••••••" : t("network.password")}
              onChange={(e) => onChange({ ...draft, password: e.target.value })}
              onBlur={() => onCommit?.(draft)}
              onKeyDown={(e) => {
                if (e.nativeEvent.isComposing) return;
                if (e.key === "Enter") (e.target as HTMLInputElement).blur();
              }}
            />
          </div>
        </div>
      )}

      <div className="frow net-row net-align-top">
        <span className="net-lbl">{t("network.bypass")}</span>
        <BypassTokenField
          items={draft.bypassList}
          disabled={disabled}
          draftText={bypassDraft}
          onDraftTextChange={onBypassDraftChange}
          onChange={(bypassList) => {
            const next = { ...draft, bypassList };
            onChange(next);
            onCommit?.(next);
          }}
        />
      </div>
    </>
  );
}

async function runProxyTest(
  machineId: string,
  agent: string,
  config: NetworkProxyConfigInput,
  invalidLabel: string,
  failedLabel: string,
  setState: (s: TestState) => void,
) {
  setState({ kind: "running" });
  try {
    const res = await local.testNetworkProxy({ machineId, agent, config });
    if (res.ok) {
      setState({ kind: "ok", millis: res.millis, detail: res.detail });
    } else {
      setState({ kind: "bad", message: res.detail ? failedLabel : invalidLabel });
    }
  } catch (e) {
    setState({ kind: "bad", message: errorText(e) || failedLabel });
  }
}

/** Environment › Network settings page. */
export function Network({ m }: { m: Machine }) {
  const { t } = useTranslation("settings");
  const st = useStore();
  const live = m.online || m.local;
  const supported = machineAnswers(m, "TestNetworkProxy");

  const statusProxy = m.status?.networkProxy;
  const serverSig = JSON.stringify([
    statusProxy?.mode ?? ProxyMode.SYSTEM,
    statusProxy?.url ?? "",
    statusProxy?.username ?? "",
    statusProxy?.hasPassword ?? false,
    statusProxy?.bypassList ?? [],
  ]);

  const [draft, setDraft] = useState<ProxyDraft>(() =>
    draftFromStatus(statusProxy, ProxyMode.SYSTEM, statusProxy?.detectedSystemUrl || "http://127.0.0.1:7890"),
  );
  const [urlError, setUrlError] = useState(false);
  const [testState, setTestState] = useState<TestState>({ kind: "idle" });
  const [addOpen, setAddOpen] = useState(false);
  const [openMenuAgent, setOpenMenuAgent] = useState("");
  const addWrapRef = useRef<HTMLDivElement>(null);
  const rowMenuWrapRef = useRef<HTMLDivElement>(null);
  const editSeqRef = useRef(0);
  const committedSeqRef = useRef(0);

  useDismiss(addOpen, addWrapRef, () => setAddOpen(false));
  useDismiss(Boolean(openMenuAgent), rowMenuWrapRef, () => setOpenMenuAgent(""));

  useEffect(() => {
    editSeqRef.current = 0;
    committedSeqRef.current = 0;
    setDraft(draftFromStatus(statusProxy, ProxyMode.SYSTEM, statusProxy?.detectedSystemUrl || "http://127.0.0.1:7890"));
    setUrlError(false);
  }, [m.machineId]);

  useEffect(() => {
    if (editSeqRef.current !== committedSeqRef.current) return;
    setDraft((prev) =>
      draftFromStatus(
        statusProxy,
        ProxyMode.SYSTEM,
        prev.url || statusProxy?.detectedSystemUrl || "http://127.0.0.1:7890",
      ),
    );
    setUrlError(false);
  }, [serverSig]);

  if (supported === false) {
    return (
      <div className="form">
        <p className="set-foot">{t("network.needsUpdate", { name: envTitle(t, m) })}</p>
      </div>
    );
  }

  const saveDefault = async (nextDraft: ProxyDraft) => {
    const built = toProxyConfigInit(nextDraft);
    if (!built.ok) {
      if (nextDraft.url.trim()) setUrlError(true);
      return false;
    }
    const seq = editSeqRef.current;
    committedSeqRef.current = seq;
    setUrlError(false);
    setDraft((prev) => (editSeqRef.current === seq ? built.normalized : prev));
    return st.run(() => local.setNetworkProxy({ machineId: m.machineId, agent: "", config: built.config }));
  };

  const switchMode = (mode: ProxyMode) => {
    if (mode === draft.mode) return;
    editSeqRef.current += 1;
    committedSeqRef.current = editSeqRef.current;
    setTestState({ kind: "idle" });
    setUrlError(false);
    if (mode === ProxyMode.CUSTOM) {
      const url = draft.url || statusProxy?.url || statusProxy?.detectedSystemUrl || "http://127.0.0.1:7890";
      const next: ProxyDraft = { ...draft, mode: ProxyMode.CUSTOM, url };
      setDraft(next);
      void saveDefault(next);
      return;
    }
    const next: ProxyDraft = { ...draft, mode };
    setDraft(next);
    void st.run(() => local.setNetworkProxy({ machineId: m.machineId, agent: "", config: { mode } }));
  };

  const testDefault = (cur: ProxyDraft) => {
    if (cur.mode === ProxyMode.SYSTEM) {
      void runProxyTest(
        m.machineId,
        "",
        { mode: ProxyMode.SYSTEM },
        t("network.testInvalid"),
        t("network.testFailed"),
        setTestState,
      );
      return;
    }
    const built = toProxyConfigInit(cur);
    if (!built.ok) {
      setUrlError(true);
      setTestState({ kind: "bad", message: t("network.testInvalid") });
      return;
    }
    setUrlError(false);
    setDraft(built.normalized);
    void runProxyTest(
      m.machineId,
      "",
      built.config,
      t("network.testInvalid"),
      t("network.testFailed"),
      setTestState,
    );
  };

  const overrides = machineProviderOverrides(m);
  const taken = new Set(overrides.map((a) => a.name));
  const sorted = sortAgents(m.status?.agents);
  const primaryChoices = [...sorted.installed, ...sorted.troubled].map((a) => a.name).filter((n) => !taken.has(n));
  const secondaryChoices = sorted.missing.filter((n) => !taken.has(n));
  const hasChoices = primaryChoices.length > 0 || secondaryChoices.length > 0;

  const openProviderSheet = (agent: string) => {
    setAddOpen(false);
    setOpenMenuAgent("");
    st.set({ sheet: { kind: "providerProxy", machineId: m.machineId, agent } });
  };

  const handleAddProvider = (agent: string) => {
    setAddOpen(false);
    if (DOMESTIC_DIRECT_AGENTS.has(agent)) {
      void st.run(() =>
        local.setNetworkProxy({
          machineId: m.machineId,
          agent,
          config: { mode: ProxyMode.DIRECT },
        }),
      );
      return;
    }
    openProviderSheet(agent);
  };

  const setProviderMode = (agent: string, val: "custom" | "direct" | "inherit") => {
    setOpenMenuAgent("");
    if (val === "custom") {
      openProviderSheet(agent);
      return;
    }
    const mode = val === "direct" ? ProxyMode.DIRECT : ProxyMode.UNSPECIFIED;
    void st.run(() => local.setNetworkProxy({ machineId: m.machineId, agent, config: { mode } }));
  };

  const liveSummaryKey =
    draft.mode === ProxyMode.SYSTEM
      ? overrides.length === 0
        ? "network.summarySystemNone"
        : "network.summarySystemSome"
      : draft.mode === ProxyMode.CUSTOM
        ? overrides.length === 0
          ? "network.summaryProxyNone"
          : "network.summaryProxySome"
        : overrides.length === 0
          ? "network.summaryDirectNone"
          : "network.summaryDirectSome";

  return (
    <div className="form net-pane">
      <section className="net-sec" aria-label={t("network.defaultHead")}>
        <div className="net-ghead">
          <span className="net-ghead-l">{t("network.defaultHead")}</span>
        </div>
        <div className="fgroup net-grp">
          <div className="frow net-row">
            <span className="net-lbl">{t("network.mode")}</span>
            <div className="net-mode-seg" role="radiogroup" aria-label={t("network.mode")}>
              <button
                type="button"
                role="radio"
                aria-checked={draft.mode === ProxyMode.SYSTEM}
                className={draft.mode === ProxyMode.SYSTEM ? "on" : ""}
                disabled={!live}
                onClick={() => switchMode(ProxyMode.SYSTEM)}
              >
                {t("network.modeSystem")}
              </button>
              <button
                type="button"
                role="radio"
                aria-checked={draft.mode === ProxyMode.CUSTOM}
                className={draft.mode === ProxyMode.CUSTOM ? "on" : ""}
                disabled={!live}
                onClick={() => switchMode(ProxyMode.CUSTOM)}
              >
                {t("network.modeProxy")}
              </button>
              <button
                type="button"
                role="radio"
                aria-checked={draft.mode === ProxyMode.DIRECT}
                className={draft.mode === ProxyMode.DIRECT ? "on" : ""}
                disabled={!live}
                onClick={() => switchMode(ProxyMode.DIRECT)}
              >
                {t("network.modeDirect")}
              </button>
            </div>
          </div>

          {draft.mode === ProxyMode.SYSTEM && (
            <div className="frow net-row">
              <span className="net-lbl">{t("network.detected")}</span>
              <span className="fv-side">
                <span className={statusProxy?.detectedSystemUrl ? "mono" : ""}>
                  {statusProxy?.detectedSystemUrl || t("network.detectedDirect")}
                </span>
                <ProxyTestButton
                  state={testState}
                  disabled={!live}
                  onTest={() => testDefault(draft)}
                />
              </span>
            </div>
          )}

          {draft.mode === ProxyMode.CUSTOM && (
            <ProxyConfigRows
              draft={draft}
              urlError={urlError}
              testState={testState}
              disabled={!live}
              placeholder="http://127.0.0.1:7890"
              onChange={(next) => {
                editSeqRef.current += 1;
                setDraft(next);
                setUrlError(false);
                setTestState({ kind: "idle" });
              }}
              onCommit={(next) => void saveDefault(next)}
              onTest={testDefault}
            />
          )}
        </div>
        <p className="net-live-foot">
          <Trans ns="settings" i18nKey={liveSummaryKey} values={{ count: overrides.length }} components={{ b: <b /> }} />
        </p>
      </section>

      <section className="net-sec" aria-label={t("network.exceptionsHead")}>
        <div className="net-ghead">
          <span className="net-ghead-l">
            <span>{t("network.exceptionsHead")}</span>
            <small>{t("network.exceptionsAlways")}</small>
          </span>

          <div className="net-pop-wrap" ref={addWrapRef}>
            <button
              type="button"
              className="net-add-btn"
              data-testid="add-provider-exception"
              disabled={!live || !hasChoices}
              aria-expanded={addOpen}
              onClick={() => {
                setOpenMenuAgent("");
                setAddOpen((v) => !v);
              }}
            >
              <Icon name="plus" />
              <span>{t("network.add")}</span>
            </button>
            {addOpen && hasChoices && (
              <div className="net-pop-menu add-pop" role="menu">
                {primaryChoices.map((id) => (
                  <button
                    key={id}
                    type="button"
                    role="menuitem"
                    className="net-pop-item"
                    onClick={() => handleAddProvider(id)}
                  >
                    <AgentTile agent={id} size={20} />
                    <span>{codingAgentTitle(id)}</span>
                  </button>
                ))}
                {primaryChoices.length > 0 && secondaryChoices.length > 0 && <div className="net-pop-sep" />}
                {secondaryChoices.map((id) => (
                  <button
                    key={id}
                    type="button"
                    role="menuitem"
                    className="net-pop-item"
                    onClick={() => handleAddProvider(id)}
                  >
                    <AgentTile agent={id} size={20} />
                    <span>{codingAgentTitle(id)}</span>
                  </button>
                ))}
              </div>
            )}
          </div>
        </div>

        <div className="fgroup net-grp" role="list" aria-label={t("network.exceptionsHead")}>
          {overrides.length === 0 ? (
            <div className="net-ov-empty">{t("network.exceptionsEmpty")}</div>
          ) : (
            overrides.map((a) => {
              const np = a.networkProxy!;
              const isCustom = np.mode === ProxyMode.CUSTOM;
              const hasAuth = Boolean(np.username || np.hasPassword);
              const bypassCount = np.bypassList.length;
              const title = codingAgentTitle(a.name);
              const menuOpen = openMenuAgent === a.name;

              return (
                <div
                  key={a.name}
                  className="net-ov-row"
                  role="listitem"
                  aria-label={title}
                  onDoubleClick={() => live && isCustom && openProviderSheet(a.name)}
                >
                  <AgentTile agent={a.name} size={28} />
                  <div className="ft">
                    <div className="fn">{title}</div>
                    {isCustom && (
                      <div>
                        <button
                          type="button"
                          className="net-ov-sub"
                          disabled={!live}
                          title={t("network.clickToEdit")}
                          onClick={() => openProviderSheet(a.name)}
                        >
                          {hasAuth && <Icon name="lock" />}
                          <span className="ep">{np.url}</span>
                          {bypassCount > 0 && (
                            <span className="meta">· {t("network.bypassCount", { count: bypassCount })}</span>
                          )}
                        </button>
                      </div>
                    )}
                  </div>

                  <div className="net-ov-acts">
                    {isCustom && (
                      <button
                        type="button"
                        className="net-edit-pill"
                        disabled={!live}
                        onClick={() => openProviderSheet(a.name)}
                      >
                        <Icon name="edit" />
                        <span>{t("network.edit")}</span>
                      </button>
                    )}

                    <div className="net-pop-wrap" ref={menuOpen ? rowMenuWrapRef : undefined}>
                      <button
                        type="button"
                        className={`net-pop-btn ${menuOpen ? "on" : ""}`}
                        disabled={!live}
                        aria-expanded={menuOpen}
                        onClick={() => {
                          setAddOpen(false);
                          setOpenMenuAgent(menuOpen ? "" : a.name);
                        }}
                      >
                        <span className="ptx">
                          {isCustom ? t("network.customProxyShort") : t("network.alwaysDirect")}
                        </span>
                        <span className="net-pop-chev">
                          <Icon name="chevUD" />
                        </span>
                      </button>
                      {menuOpen && (
                        <div className="net-pop-menu" role="menu">
                          <button
                            type="button"
                            role="menuitem"
                            className="net-pop-item"
                            onClick={() => setProviderMode(a.name, "custom")}
                          >
                            <span className="ck">{isCustom && <Icon name="check" />}</span>
                            <span>{t("network.customProxyEllipsis")}</span>
                          </button>
                          <button
                            type="button"
                            role="menuitem"
                            className="net-pop-item"
                            onClick={() => setProviderMode(a.name, "direct")}
                          >
                            <span className="ck">{!isCustom && <Icon name="check" />}</span>
                            <span>{t("network.alwaysDirect")}</span>
                          </button>
                          <div className="net-pop-sep" />
                          <button
                            type="button"
                            role="menuitem"
                            className="net-pop-item muted-act"
                            onClick={() => setProviderMode(a.name, "inherit")}
                          >
                            <span className="ck" />
                            <span>{t("network.followDefault")}</span>
                          </button>
                        </div>
                      )}
                    </div>

                    <button
                      type="button"
                      className="net-ov-rm"
                      disabled={!live}
                      aria-label={t("network.removeException", { agent: title })}
                      title={t("network.removeException", { agent: title })}
                      onClick={() => setProviderMode(a.name, "inherit")}
                    >
                      <Icon name="x" />
                    </button>
                  </div>
                </div>
              );
            })
          )}
        </div>
      </section>
    </div>
  );
}

/** Modal sheet for adding or editing a provider's Custom Proxy exception. */
export function ProviderProxySheet({ machineId, agent }: { machineId: string; agent: string }) {
  const { t } = useTranslation("settings");
  const st = useStore();
  const m = st.machines.find((x) => x.machineId === machineId);
  const existing = m?.status?.agents.find((x) => x.name === agent)?.networkProxy;

  const [draft, setDraft] = useState<ProxyDraft>(() => {
    if (existing && existing.mode === ProxyMode.CUSTOM) {
      return draftFromStatus(existing, ProxyMode.CUSTOM, "socks5://127.0.0.1:7895");
    }
    const defaultUrl = m?.status?.networkProxy?.url || m?.status?.networkProxy?.detectedSystemUrl || "";
    return {
      mode: ProxyMode.CUSTOM,
      url: defaultUrl,
      auth: false,
      username: "",
      password: "",
      hasPassword: false,
      bypassList: [],
    };
  });
  const [bypassDraft, setBypassDraft] = useState("");
  const [urlError, setUrlError] = useState(false);
  const [testState, setTestState] = useState<TestState>({ kind: "idle" });
  const [saving, setSaving] = useState(false);

  const flushBypass = (cur: ProxyDraft): ProxyDraft => {
    if (!bypassDraft.trim()) return cur;
    const committed = commitBypassInput(cur.bypassList, bypassDraft);
    setBypassDraft("");
    return { ...cur, bypassList: committed.nextList };
  };

  const testDraft = (cur: ProxyDraft) => {
    const merged = flushBypass(cur);
    const built = toProxyConfigInit(merged);
    if (!built.ok) {
      setUrlError(true);
      setTestState({ kind: "bad", message: t("network.testInvalid") });
      return;
    }
    setUrlError(false);
    setDraft(built.normalized);
    void runProxyTest(
      machineId,
      agent,
      built.config,
      t("network.testInvalid"),
      t("network.testFailed"),
      setTestState,
    );
  };

  const save = async () => {
    const merged = flushBypass(draft);
    const built = toProxyConfigInit(merged);
    if (!built.ok) {
      setUrlError(true);
      return;
    }
    setUrlError(false);
    setSaving(true);
    try {
      const ok = await st.run(() =>
        local.setNetworkProxy({
          machineId,
          agent,
          config: built.config,
        }),
      );
      if (ok) st.set({ sheet: null });
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="net-sheet">
      <div className="net-sheet-head">
        <AgentTile agent={agent} size={28} />
        <span id="sheet-title">
          {codingAgentTitle(agent)} · {t("network.customProxy")}
        </span>
      </div>
      <div className="fgroup net-grp">
        <ProxyConfigRows
          draft={draft}
          urlError={urlError}
          testState={testState}
          disabled={saving}
          placeholder="socks5://127.0.0.1:7895"
          autoFocusUrl
          bypassDraft={bypassDraft}
          onBypassDraftChange={setBypassDraft}
          onChange={(next) => {
            setDraft(next);
            setUrlError(false);
            setTestState({ kind: "idle" });
          }}
          onTest={testDraft}
        />
      </div>
      <div className="net-sheet-foot">
        <button type="button" className="btn" disabled={saving} onClick={() => st.set({ sheet: null })}>
          {t("cancel")}
        </button>
        <button type="button" className="btn primary" disabled={saving} onClick={() => void save()}>
          {t("ok")}
        </button>
      </div>
    </div>
  );
}

/** Network section embedded directly on an Agent Provider's detail page. */
export function ProviderNetworkSection({ m, a }: { m: Machine; a?: AgentStatus }) {
  const { t } = useTranslation("settings");
  const st = useStore();
  const live = m.online || m.local;
  const supported = machineAnswers(m, "TestNetworkProxy");
  const agent = a?.name ?? "";

  const statusProxy = a?.networkProxy;
  const serverMode = statusProxy?.mode ?? ProxyMode.UNSPECIFIED;
  const serverSig = JSON.stringify([
    serverMode,
    statusProxy?.url ?? "",
    statusProxy?.username ?? "",
    statusProxy?.hasPassword ?? false,
    statusProxy?.bypassList ?? [],
  ]);

  const [draft, setDraft] = useState<ProxyDraft>(() =>
    draftFromStatus(statusProxy, ProxyMode.UNSPECIFIED, ""),
  );
  const [urlError, setUrlError] = useState(false);
  const [testState, setTestState] = useState<TestState>({ kind: "idle" });
  const [menuOpen, setMenuOpen] = useState(false);
  const menuWrapRef = useRef<HTMLDivElement>(null);
  const editSeqRef = useRef(0);
  const committedSeqRef = useRef(0);

  useDismiss(menuOpen, menuWrapRef, () => setMenuOpen(false));

  useEffect(() => {
    editSeqRef.current = 0;
    committedSeqRef.current = 0;
    setDraft(draftFromStatus(statusProxy, ProxyMode.UNSPECIFIED, ""));
    setUrlError(false);
  }, [m.machineId, agent]);

  useEffect(() => {
    if (editSeqRef.current !== committedSeqRef.current) return;
    setDraft((prev) => draftFromStatus(statusProxy, ProxyMode.UNSPECIFIED, prev.url));
    setUrlError(false);
  }, [serverSig]);

  if (!a || supported === false) return null;

  const commitCustom = async (nextDraft: ProxyDraft) => {
    const built = toProxyConfigInit({ ...nextDraft, mode: ProxyMode.CUSTOM });
    if (!built.ok) {
      if (nextDraft.url.trim()) setUrlError(true);
      return;
    }
    const seq = editSeqRef.current;
    committedSeqRef.current = seq;
    setUrlError(false);
    setDraft((prev) => (editSeqRef.current === seq ? built.normalized : prev));
    await st.run(() => local.setNetworkProxy({ machineId: m.machineId, agent, config: built.config }));
  };

  const pickMode = (mode: ProxyMode) => {
    setMenuOpen(false);
    editSeqRef.current += 1;
    committedSeqRef.current = editSeqRef.current;
    setTestState({ kind: "idle" });
    setUrlError(false);
    if (mode === ProxyMode.CUSTOM) {
      const next: ProxyDraft = { ...draft, mode: ProxyMode.CUSTOM };
      setDraft(next);
      if (next.url.trim()) void commitCustom(next);
      return;
    }
    setDraft({ ...draft, mode });
    void st.run(() => local.setNetworkProxy({ machineId: m.machineId, agent, config: { mode } }));
  };

  const testProvider = (cur: ProxyDraft) => {
    const built = toProxyConfigInit({ ...cur, mode: ProxyMode.CUSTOM });
    if (!built.ok) {
      setUrlError(true);
      setTestState({ kind: "bad", message: t("network.testInvalid") });
      return;
    }
    setUrlError(false);
    setDraft(built.normalized);
    void runProxyTest(
      m.machineId,
      agent,
      built.config,
      t("network.testInvalid"),
      t("network.testFailed"),
      setTestState,
    );
  };

  const defaultRoute = defaultEnvRouteLabel(t, m);
  const modeLabel =
    draft.mode === ProxyMode.UNSPECIFIED
      ? t("network.followDefaultWith", { route: defaultRoute })
      : draft.mode === ProxyMode.DIRECT
        ? t("network.alwaysDirect")
        : t("network.customProxy");

  return (
    <section aria-label={t("env.network")}>
      <div className="fhead">{t("env.network")}</div>
      <div className="fgroup net-grp">
        <div className="frow net-row">
          <span className="net-lbl">{t("env.network")}</span>
          <div className="net-pop-wrap" ref={menuWrapRef}>
            <button
              type="button"
              className={`net-pop-btn wide ${menuOpen ? "on" : ""}`}
              data-testid="provider-network-mode"
              disabled={!live}
              aria-expanded={menuOpen}
              onClick={() => setMenuOpen((v) => !v)}
            >
              <span className="ptx">{modeLabel}</span>
              <span className="net-pop-chev">
                <Icon name="chevUD" />
              </span>
            </button>
            {menuOpen && (
              <div className="net-pop-menu" role="menu">
                <button
                  type="button"
                  role="menuitem"
                  className="net-pop-item"
                  onClick={() => pickMode(ProxyMode.UNSPECIFIED)}
                >
                  <span className="ck">{draft.mode === ProxyMode.UNSPECIFIED && <Icon name="check" />}</span>
                  <span>{t("network.followDefaultWith", { route: defaultRoute })}</span>
                </button>
                <button
                  type="button"
                  role="menuitem"
                  className="net-pop-item"
                  onClick={() => pickMode(ProxyMode.DIRECT)}
                >
                  <span className="ck">{draft.mode === ProxyMode.DIRECT && <Icon name="check" />}</span>
                  <span>{t("network.alwaysDirect")}</span>
                </button>
                <button
                  type="button"
                  role="menuitem"
                  className="net-pop-item"
                  onClick={() => pickMode(ProxyMode.CUSTOM)}
                >
                  <span className="ck">{draft.mode === ProxyMode.CUSTOM && <Icon name="check" />}</span>
                  <span>{t("network.customProxy")}</span>
                </button>
              </div>
            )}
          </div>
        </div>
        {draft.mode === ProxyMode.CUSTOM && (
          <ProxyConfigRows
            draft={draft}
            urlError={urlError}
            testState={testState}
            disabled={!live}
            placeholder="socks5://127.0.0.1:7895"
            autoFocusUrl={!draft.url}
            onChange={(next) => {
              editSeqRef.current += 1;
              setDraft(next);
              setUrlError(false);
              setTestState({ kind: "idle" });
            }}
            onCommit={(next) => void commitCustom(next)}
            onTest={testProvider}
          />
        )}
      </div>
    </section>
  );
}
