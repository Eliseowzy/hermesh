import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { useTranslation } from "react-i18next";
import type { StarCheck } from "../../shared/bridge";
import { Icon } from "./icons";
import { useAboveBottomBar } from "./RequestCards";
import {
  ARCHIVE_STAR_IDLE_MS,
  canPersistStarDismissal,
  canShowStarPromptNow,
  DEFAULT_STAR_IDLE_MS,
  dismissStarPrompt,
  hasStarArchiveSignal,
  isStarDismissed,
  onStarArchiveChange,
  qualifiesForStarPrompt,
  THANKS_VISIBLE_MS,
} from "./starModel";
import { useStore } from "./store";
import { isWindowHidden } from "./visibility";

const ACTIVITY_EVENTS = ["pointerdown", "keydown", "wheel"] as const;

type StarWindowConfig = Window & {
  __hermeshStarIdleMs?: number;
  __hermeshStarArchiveIdleMs?: number;
  __hermeshStarThanksMs?: number;
};

function hasDraftFocus(): boolean {
  const el = document.activeElement;
  if (!el) return false;
  if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) {
    return el.value.trim().length > 0;
  }
  if (el instanceof HTMLElement && (el.isContentEditable || el.closest("[contenteditable='true']"))) {
    return (el.textContent ?? "").trim().length > 0;
  }
  return false;
}

export function StarPromptCard() {
  const { t } = useTranslation("sheets");
  const st = useStore();
  const bottom = useAboveBottomBar();
  const archived = useSyncExternalStore(onStarArchiveChange, hasStarArchiveSignal, () => false);

  const [checkState, setCheckState] = useState<StarCheck | "unchecked">("unchecked");
  const checkingRef = useRef(false);
  const [phase, setPhase] = useState<"waiting" | "asking" | "thanks" | "done">(() =>
    typeof window !== "undefined" && isStarDismissed(window.localStorage) ? "done" : "waiting",
  );
  const [starring, setStarring] = useState(false);

  const qualifies =
    phase === "waiting" &&
    qualifiesForStarPrompt({
      sessions: st.sessions,
      clients: st.clients,
      machines: st.machines,
      localMachineId: st.status?.localMachineId,
    });

  const canShow = canShowStarPromptNow({
    status: st.status,
    sessions: st.sessions,
    pairingsCount: st.pairings.length,
    hasSheet: st.sheet !== null,
    searching: st.searching,
    hasScreenPanel: st.screenMachineId !== null,
    herWaits: st.herAgents?.waits ?? 0,
  });

  useEffect(() => {
    if (phase !== "waiting" || checkState !== "unchecked" || checkingRef.current || !qualifies || !canShow) return;
    if (!window.hermesh?.checkGitHubStar || isStarDismissed(window.localStorage) || !canPersistStarDismissal(window.localStorage)) {
      setPhase("done");
      return;
    }
    checkingRef.current = true;
    void window.hermesh
      .checkGitHubStar()
      .then((res) => {
        if (res === "starred") {
          dismissStarPrompt(window.localStorage);
          setCheckState("starred");
          setPhase("done");
          return;
        }
        setCheckState(res);
        if (res === "offline") setPhase("done");
      })
      .catch(() => {
        setCheckState("offline");
        setPhase("done");
      });
  }, [phase, checkState, qualifies, canShow]);

  useEffect(() => {
    if (phase !== "waiting" || (checkState !== "canStar" && checkState !== "openWeb") || !canShow) return;
    const win = window as StarWindowConfig;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const restart = () => {
      clearTimeout(timer);
      const delay = archived ? (win.__hermeshStarArchiveIdleMs ?? ARCHIVE_STAR_IDLE_MS) : (win.__hermeshStarIdleMs ?? DEFAULT_STAR_IDLE_MS);
      timer = setTimeout(() => {
        const backgrounded = win.__hermeshStarIdleMs === undefined && (isWindowHidden() || document.documentElement.classList.contains("blurred"));
        if (backgrounded || hasDraftFocus()) {
          restart();
          return;
        }
        if (isStarDismissed(window.localStorage)) {
          setPhase("done");
          return;
        }
        setPhase("asking");
      }, delay);
    };
    for (const ev of ACTIVITY_EVENTS) window.addEventListener(ev, restart, { capture: true, passive: true });
    restart();
    return () => {
      clearTimeout(timer);
      for (const ev of ACTIVITY_EVENTS) window.removeEventListener(ev, restart, true);
    };
  }, [phase, checkState, canShow, archived]);

  useEffect(() => {
    if (phase !== "thanks") return;
    const ms = (window as StarWindowConfig).__hermeshStarThanksMs ?? THANKS_VISIBLE_MS;
    const timer = setTimeout(() => setPhase("done"), ms);
    return () => clearTimeout(timer);
  }, [phase]);

  if ((phase !== "asking" && phase !== "thanks") || !canShow) return null;

  const close = () => {
    dismissStarPrompt(window.localStorage);
    setPhase("done");
  };

  const star = async () => {
    setStarring(true);
    dismissStarPrompt(window.localStorage);
    try {
      const res = await window.hermesh?.starGitHubRepo(checkState === "openWeb");
      if (res === "starred") {
        setPhase("thanks");
        return;
      }
    } catch {
      window.hermesh?.openExternal("https://github.com/hermeshai/hermesh");
    }
    setPhase("done");
  };

  const cliReady = checkState === "canStar";

  return (
    <section className="reqs" style={{ bottom }} aria-label={t("star.label")} data-testid="github-star-card">
      <div className="req">
        <div className="req-h">
          <span className={`req-i ${phase === "thanks" ? "ok" : "star"}`}>
            <Icon name={phase === "thanks" ? "starFill" : "star"} />
          </span>
          <div className="req-t">
            <b>{t(phase === "thanks" ? "star.thanksTitle" : "star.title")}</b>
            <span>{t(phase === "thanks" ? "star.thanksBody" : cliReady ? "star.bodyCli" : "star.bodyWeb")}</span>
          </div>
        </div>
        {phase === "asking" && (
          <div className="req-acts">
            <button className="btn" disabled={starring} onClick={close}>
              {t("star.dismiss")}
            </button>
            <button className="btn primary" disabled={starring} onClick={() => void star()}>
              {t(starring ? "star.starring" : cliReady ? "star.starCli" : "star.starWeb")}
            </button>
          </div>
        )}
      </div>
    </section>
  );
}
