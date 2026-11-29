import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { RewindMode, type DiffStat } from "@hermesh/proto/session";
import { sessions as sessionApi } from "../api";
import { Icon } from "../icons";
import { useStore, type Sheet } from "../store";

export function RewindSheet({ sheet }: { sheet: Extract<Sheet, { kind: "rewind" }> }) {
  const { t } = useTranslation("sheets");
  const st = useStore();
  const [busy, setBusy] = useState(false);
  const [selectedTurn, setSelectedTurn] = useState<number>(sheet.turn);
  const [mode, setMode] = useState<RewindMode>(
    sheet.hasGitCheckpoint ? RewindMode.CONVERSATION_AND_CODE : RewindMode.CONVERSATION_ONLY,
  );
  const [diffState, setDiffState] = useState<{
    key: string;
    loaded: boolean;
    failed: boolean;
    stat?: DiffStat;
  }>({ key: "", loaded: false, failed: false });

  const activeChoice = useMemo(() => {
    const hit = sheet.turns?.find((x) => x.turn === selectedTurn);
    if (hit) return hit;
    return {
      turn: sheet.turn,
      text: sheet.promptText,
      attachments: sheet.attachments,
      checkpointId: sheet.checkpointId,
      hasGitCheckpoint: sheet.hasGitCheckpoint,
    };
  }, [sheet, selectedTurn]);

  const diffKey = `${sheet.sessionId}\0${activeChoice.turn}\0${activeChoice.checkpointId ?? ""}`;
  useEffect(() => {
    if (!activeChoice.hasGitCheckpoint) {
      setDiffState({ key: diffKey, loaded: true, failed: false });
      return;
    }
    let cancelled = false;
    setDiffState({ key: diffKey, loaded: false, failed: false });
    sessionApi
      .getDiff({
        sessionId: sheet.sessionId,
        machineId: sheet.machineId ?? "",
        checkpointId: activeChoice.checkpointId ?? "",
        statOnly: true,
      })
      .then((res) => {
        if (cancelled) return;
        setDiffState({ key: diffKey, loaded: true, failed: false, stat: res.stat });
      })
      .catch(() => {
        if (cancelled) return;
        setDiffState({ key: diffKey, loaded: true, failed: true });
      });
    return () => {
      cancelled = true;
    };
  }, [diffKey, activeChoice.hasGitCheckpoint, activeChoice.checkpointId, sheet.sessionId, sheet.machineId]);

  const curDiff = diffState.key === diffKey ? diffState : { key: diffKey, loaded: false, failed: false };
  const filesChanged = curDiff.stat?.filesChanged ?? 0;
  const hasCodeChanges =
    activeChoice.hasGitCheckpoint && (!curDiff.loaded || curDiff.failed || filesChanged > 0);
  const effectiveMode = hasCodeChanges ? mode : RewindMode.CONVERSATION_ONLY;

  const previewText =
    activeChoice.text.trim() ||
    activeChoice.attachments.map((a) => a.name).filter(Boolean).join(", ");

  const go = async () => {
    setBusy(true);
    const doneMsg =
      effectiveMode === RewindMode.CODE_ONLY ? t("rewind.doneCodeOnly") : t("rewind.done");
    const ok = await st.run(
      () =>
        sessionApi.rollbackCheckpoint({
          commandId: crypto.randomUUID(),
          sessionId: sheet.sessionId,
          checkpointId: activeChoice.checkpointId ?? "",
          beforeRunOrdinal: activeChoice.turn,
          mode: effectiveMode,
          restoreFiles: effectiveMode !== RewindMode.CONVERSATION_ONLY,
          interruptActive: true,
        }),
      doneMsg,
    );
    setBusy(false);
    if (ok) {
      st.set({ sheet: null });
      sheet.onDone?.(effectiveMode, {
        turn: activeChoice.turn,
        text: activeChoice.text,
        attachments: activeChoice.attachments,
      });
    }
  };

  const modes: { value: RewindMode; title: string; desc: string }[] = [
    {
      value: RewindMode.CONVERSATION_AND_CODE,
      title: t("rewind.modeBoth"),
      desc: t("rewind.modeBothDesc"),
    },
    {
      value: RewindMode.CONVERSATION_ONLY,
      title: t("rewind.modeConversation"),
      desc: t("rewind.modeConversationDesc"),
    },
    {
      value: RewindMode.CODE_ONLY,
      title: t("rewind.modeCode"),
      desc: t("rewind.modeCodeDesc"),
    },
  ];

  return (
    <div data-testid="rewind-sheet">
      <h3 id="sheet-title">{t("rewind.title")}</h3>
      {sheet.turns && sheet.turns.length > 1 ? (
        <div className="rw-turns" role="listbox" aria-label={t("rewind.pickTurn")}>
          {sheet.turns.map((item) => {
            const on = item.turn === activeChoice.turn;
            const label =
              item.text.trim() || item.attachments.map((a) => a.name).filter(Boolean).join(", ");
            return (
              <button
                key={item.turn}
                type="button"
                role="option"
                aria-selected={on}
                className={`rw-turn ${on ? "on" : ""}`}
                disabled={busy}
                onClick={() => {
                  setSelectedTurn(item.turn);
                  if (!item.hasGitCheckpoint && mode !== RewindMode.CONVERSATION_ONLY) {
                    setMode(RewindMode.CONVERSATION_ONLY);
                  } else if (item.hasGitCheckpoint && mode === RewindMode.CONVERSATION_ONLY && !activeChoice.hasGitCheckpoint) {
                    setMode(RewindMode.CONVERSATION_AND_CODE);
                  }
                }}
              >
                <span className="rw-turn-n">#{item.turn}</span>
                <span className="rw-turn-t">{label}</span>
              </button>
            );
          })}
        </div>
      ) : (
        previewText && <div className="rw-quote">{previewText}</div>
      )}

      {!activeChoice.hasGitCheckpoint ? (
        <p className="sub">{t("rewind.noGitSub")}</p>
      ) : curDiff.loaded && !curDiff.failed && filesChanged === 0 ? (
        <p className="sub">{t("rewind.noCodeChanges")}</p>
      ) : (
        <>
          <div className="rw-diff" data-testid="rewind-diff-summary">
            <Icon name="code" className="sm" />
            {!curDiff.loaded ? (
              <span>{t("rewind.checkingDiff")}</span>
            ) : curDiff.failed ? (
              <span>{t("rewind.diffUnavailable")}</span>
            ) : (
              <>
                <span>{t("rewind.filesChanged", { count: filesChanged })}</span>
                {(curDiff.stat?.insertions || curDiff.stat?.deletions) ? (
                  <span className="rw-stat">
                    {curDiff.stat?.insertions ? <b className="add">+{curDiff.stat.insertions}</b> : null}
                    {curDiff.stat?.deletions ? <b className="del">-{curDiff.stat.deletions}</b> : null}
                  </span>
                ) : null}
              </>
            )}
          </div>
          <div className="rw-modes" role="radiogroup" aria-label={t("rewind.restoreLabel")}>
            {modes.map((m) => {
              const checked = effectiveMode === m.value;
              return (
                <button
                  key={m.value}
                  type="button"
                  role="radio"
                  aria-checked={checked}
                  data-testid={`rewind-mode-${m.value}`}
                  className={`rw-mode ${checked ? "on" : ""}`}
                  disabled={busy}
                  onClick={() => setMode(m.value)}
                >
                  <span className={`rw-dot ${checked ? "on" : ""}`} aria-hidden="true" />
                  <span className="rw-mode-body">
                    <b>{m.title}</b>
                    <span>{m.desc}</span>
                  </span>
                </button>
              );
            })}
          </div>
        </>
      )}

      {(sheet.running ||
        (sheet.activeBgCount > 0 && effectiveMode !== RewindMode.CODE_ONLY) ||
        (sheet.hasDraft && effectiveMode !== RewindMode.CODE_ONLY)) && (
        <div className="rw-notes">
          {sheet.running && <p className="sheet-note">{t("rewind.interruptNote")}</p>}
          {sheet.activeBgCount > 0 && effectiveMode !== RewindMode.CODE_ONLY && (
            <p className="sheet-note">{t("rewind.bgNote")}</p>
          )}
          {sheet.hasDraft && effectiveMode !== RewindMode.CODE_ONLY && (
            <p className="sheet-note">{t("rewind.draftNote")}</p>
          )}
        </div>
      )}

      <div className="sheet-foot">
        <button className="btn" disabled={busy} onClick={() => st.set({ sheet: null })}>
          {t("cancel")}
        </button>
        <button
          className="btn primary destructive"
          data-testid="rewind-confirm-btn"
          disabled={busy}
          onClick={go}
        >
          {effectiveMode === RewindMode.CODE_ONLY ? t("rewind.buttonCodeOnly") : t("rewind.button")}
        </button>
      </div>
    </div>
  );
}
