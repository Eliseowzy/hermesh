import { useCallback, useEffect, useRef, useState, type ClipboardEvent, type CompositionEvent, type KeyboardEvent, type MouseEvent } from "react";
import { useTranslation } from "react-i18next";
import { i18n } from "../../../shared/i18n";
import { local } from "../api";
import { EnvironmentBadge, Icon } from "../icons";
import { screenState } from "../screenModel";
import { panelOf, setOpen as setPanelOpen } from "../session/files/panel";
import { usePanelWidth } from "../session/files/panelWidth";
import { errorText, useStore, type Store } from "../store";
import { H264CanvasDecoder } from "./h264";
import { KIND_INPUT, KIND_KEYFRAME, KIND_MOVE, mapKeyEvent, normalizedPoint } from "./input";
import {
  Paste,
  decodeScreenEvent,
  encodeButton,
  encodeClipboard,
  encodeKeyAction,
  encodeMove,
  encodeShowPointer,
  encodeText,
  encodeWheel,
} from "./proto";
import "./screen.css";

type ScreenLink = {
  phase: "connecting" | "connected" | "reconnecting" | "failed";
  path?: string;
  rtt_ms?: number;
  nearby?: boolean;
  error?: string;
};

const conversationRoom = () => 280;

/**
 * Opens Remote Desktop for `machineId` inside the main window's right-side split panel.
 * If Remote Desktop policy is currently turned off on that environment, asks to enable
 * it and connect in one step.
 */
export function openRemoteDesktop(st: Store, machineId: string) {
  if (!machineId || st.status?.machineOnly) return;
  const m = st.machines.find((x) => x.machineId === machineId);
  if (m?.local) return;
  const sc = screenState(m);
  if (sc.kind === "off" && m) {
    st.set({
      sheet: {
        kind: "confirm",
        safe: true,
        title: i18n.t("computer:viewer.offTitle", { name: m.machineName }),
        message: i18n.t("computer:viewer.offBody", { name: m.machineName }),
        button: i18n.t("computer:viewer.turnOnAndConnect"),
        run: async () => {
          await local.setScreenPolicy({ machineId, enabled: true });
          if (st.selection.kind === "session") setPanelOpen(panelOf(st.selection.id), false);
          st.set({ screenMachineId: machineId });
        },
      },
    });
    return;
  }
  if (st.selection.kind === "session") {
    setPanelOpen(panelOf(st.selection.id), false);
  }
  st.set({ screenMachineId: machineId });
}

export function ScreenWindow({ machineId }: { machineId: string }) {
  const st = useStore();
  const machineName = st.machines.find((m) => m.machineId === machineId)?.machineName ?? machineId;
  useEffect(() => {
    document.title = i18n.t("main:screenWindow", { name: machineName });
  }, [machineName]);
  return <ScreenPanel machineId={machineId} standalone onClose={() => setTimeout(() => window.close(), 0)} />;
}

export function ScreenPanel({
  machineId,
  standalone = false,
  onClose,
}: {
  machineId: string;
  standalone?: boolean;
  onClose: () => void;
}) {
  const { t } = useTranslation("computer");
  const st = useStore();
  const machine = st.machines.find((m) => m.machineId === machineId);
  const machineName = machine?.machineName ?? machineId;
  const linux = Boolean(machine?.status?.platform && !machine.status.platform.startsWith("darwin"));

  const [max, setMax] = useState(false);
  const { panel, width, resizing, style, grip } = usePanelWidth("hermesh.screenPanelWidth", conversationRoom);

  const stageRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const sessionKeyRef = useRef<string>("");
  const draggingRef = useRef(false);
  const videoSizeRef = useRef({ width: 0, height: 0 });

  const [attempt, setAttempt] = useState(0);
  const [link, setLink] = useState<ScreenLink>({ phase: "connecting" });
  const [live, setLive] = useState(false);
  const [ended, setEnded] = useState<string | null>(null);
  const [machineError, setMachineError] = useState("");
  const [machineDetail, setMachineDetail] = useState("");
  const [canControl, setCanControl] = useState(true);
  const [flashed, setFlashed] = useState<string | null>(null);
  const flashTimer = useRef<ReturnType<typeof setTimeout>>(undefined);

  const flash = useCallback((msg: string) => {
    clearTimeout(flashTimer.current);
    setFlashed(msg);
    flashTimer.current = setTimeout(() => setFlashed(null), 2200);
  }, []);

  useEffect(() => () => clearTimeout(flashTimer.current), []);

  const sendRaw = useCallback((kind: number, payload: Uint8Array) => {
    const key = sessionKeyRef.current;
    if (key) window.hermesh?.sendScreenMessage(key, kind, payload);
  }, []);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas || !window.hermesh) return;

    let cancelled = false;
    let activeKey = "";
    setLink({ phase: "connecting" });
    setLive(false);
    setEnded(null);
    setMachineError("");
    setMachineDetail("");
    setCanControl(true);
    videoSizeRef.current = { width: 0, height: 0 };

    const decoder = new H264CanvasDecoder(canvas, {
      onFrame: (w, h) => {
        videoSizeRef.current = { width: w, height: h };
        setLive((prev) => (prev ? prev : true));
      },
      onNeedKeyframe: () => {
        if (activeKey) window.hermesh?.sendScreenMessage(activeKey, KIND_KEYFRAME, new Uint8Array(0));
      },
    });

    const off = window.hermesh.onScreenStream((ev) => {
      if (cancelled || !activeKey || ev.sessionKey !== activeKey) return;
      if (ev.kind === "video") {
        decoder.push(ev.key, ev.data);
      } else if (ev.kind === "state") {
        try {
          const msg = decodeScreenEvent(ev.data);
          if (msg.event.case === "format") {
            videoSizeRef.current = { width: msg.event.value.width, height: msg.event.value.height };
          } else if (msg.event.case === "state") {
            const s = msg.event.value;
            setMachineError(s.error === "ended" ? "" : s.error);
            setMachineDetail(s.detail);
            setCanControl(s.canControl);
            // Show the remote cursor when watch-only; hide it when local cursor drives 1:1.
            window.hermesh?.sendScreenMessage(activeKey, KIND_INPUT, encodeShowPointer(!s.canControl));
          } else if (msg.event.case === "clipboard") {
            const text = msg.event.value.text;
            if (text) {
              void navigator.clipboard.writeText(text).catch(() => {});
              flash(t("viewer.copiedFrom", { name: machineName }));
            }
          }
        } catch {}
      } else if (ev.kind === "status") {
        try {
          const next = JSON.parse(ev.data) as ScreenLink;
          if (next.phase === "failed") {
            setEnded(next.error ?? "");
          } else {
            setLink(next);
          }
        } catch {}
      } else if (ev.kind === "closed") {
        setEnded((cur) => cur ?? (ev.reason || "the connection to the machine was lost"));
      }
    });

    void (async () => {
      try {
        const compName = (await window.hermesh?.computerName().catch(() => "")) || window.hermesh?.userName || "Hermesh";
        if (cancelled) return;
        const key = await window.hermesh!.startScreenStream(machineId, compName);
        if (cancelled) {
          window.hermesh?.stopScreenStream(key);
          return;
        }
        activeKey = key;
        sessionKeyRef.current = key;
        stageRef.current?.focus();
      } catch (e) {
        if (cancelled) return;
        const msg = errorText(e);
        if (!standalone && String(e).includes("the owner declined to sign")) {
          st.show(msg, undefined, true);
          onClose();
          return;
        }
        setEnded(msg);
      }
    })();

    return () => {
      cancelled = true;
      off();
      decoder.close();
      if (activeKey) {
        window.hermesh?.stopScreenStream(activeKey);
        if (sessionKeyRef.current === activeKey) sessionKeyRef.current = "";
      }
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [machineId, attempt]);

  // Non-passive wheel handler so trackpad/mouse scrolling forwards cleanly to the remote desktop.
  useEffect(() => {
    const stage = stageRef.current;
    if (!stage) return;
    const onWheel = (e: WheelEvent) => {
      if (!live || ended !== null || !canControl || !canvasRef.current) return;
      const pt = normalizedPoint(
        e.clientX,
        e.clientY,
        canvasRef.current.getBoundingClientRect(),
        videoSizeRef.current.width,
        videoSizeRef.current.height,
        false,
      );
      if (!pt) return;
      e.preventDefault();
      sendRaw(KIND_INPUT, encodeWheel(pt.x, pt.y, e.deltaX, e.deltaY));
    };
    stage.addEventListener("wheel", onWheel, { passive: false });
    return () => stage.removeEventListener("wheel", onWheel);
  }, [live, ended, canControl, sendRaw]);

  const pointOf = (clientX: number, clientY: number, clamp: boolean) => {
    const canvas = canvasRef.current;
    if (!canvas) return null;
    return normalizedPoint(clientX, clientY, canvas.getBoundingClientRect(), videoSizeRef.current.width, videoSizeRef.current.height, clamp);
  };

  const interactive = live && ended === null && machineError === "" && canControl;

  const handleMouseMove = (e: MouseEvent<HTMLCanvasElement>) => {
    if (!interactive) return;
    const pt = pointOf(e.clientX, e.clientY, draggingRef.current);
    if (pt) sendRaw(KIND_MOVE, encodeMove(pt.x, pt.y));
  };

  const handleMouseDown = (e: MouseEvent<HTMLCanvasElement>) => {
    stageRef.current?.focus();
    if (!interactive || (e.button !== 0 && e.button !== 2)) return;
    const pt = pointOf(e.clientX, e.clientY, false);
    if (!pt) return;
    e.preventDefault();
    draggingRef.current = true;
    sendRaw(KIND_INPUT, encodeButton(pt.x, pt.y, e.button === 2 ? "right" : "left", true, e.detail || 1));
  };

  const handleMouseUp = (e: MouseEvent<HTMLCanvasElement>) => {
    if (!interactive || (e.button !== 0 && e.button !== 2)) return;
    const wasDragging = draggingRef.current;
    draggingRef.current = false;
    const pt = pointOf(e.clientX, e.clientY, wasDragging);
    if (!pt) return;
    e.preventDefault();
    sendRaw(KIND_INPUT, encodeButton(pt.x, pt.y, e.button === 2 ? "right" : "left", false, e.detail || 1));
  };

  const handleKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (!interactive) return;
    const mapped = mapKeyEvent({
      key: e.key,
      metaKey: e.metaKey,
      altKey: e.altKey,
      ctrlKey: e.ctrlKey,
      shiftKey: e.shiftKey,
      isComposing: e.nativeEvent.isComposing,
    });
    if (!mapped || mapped.kind === "paste") {
      return;
    }
    e.preventDefault();
    e.stopPropagation();
    sendRaw(KIND_INPUT, encodeKeyAction(mapped));
  };

  const handleCompositionEnd = (e: CompositionEvent<HTMLDivElement>) => {
    if (!interactive || !e.data) return;
    sendRaw(KIND_INPUT, encodeText(e.data));
  };

  const handlePaste = (e: ClipboardEvent<HTMLDivElement>) => {
    if (!interactive) return;
    const text = e.clipboardData?.getData("text/plain");
    if (!text) return;
    e.preventDefault();
    e.stopPropagation();
    sendRaw(KIND_INPUT, encodeClipboard(text, Paste.APP));
  };

  const popOut = () => {
    window.hermesh?.openScreenWindow(machineId, i18n.t("main:screenWindow", { name: machineName }));
    onClose();
  };

  const qualityText = (() => {
    if (link.phase === "connected") {
      const ms = Math.max(1, link.rtt_ms ?? 1);
      return link.path === "relay" ? t("viewer.relayedMs", { ms }) : t("viewer.directMs", { ms });
    }
    if (link.phase === "reconnecting") return t("viewer.reconnecting");
    return live ? "" : t("viewer.connecting", { name: machineName });
  })();

  const dotClass =
    link.phase === "connected" && live
      ? link.path === "relay" || (link.rtt_ms ?? 0) > 150
        ? "warn"
        : "ok"
      : "";

  const endedReason = (raw: string) => {
    if (raw === "the machine ended the session") return t("viewer.endedTakenOver", { name: machineName });
    if (raw === "the connection to the machine was lost") return t("viewer.endedLost", { name: machineName });
    return raw;
  };

  const notice = (() => {
    if (machineError === "locked" || ended === "the screen is locked") {
      return { title: t("viewer.lockedTitle", { name: machineName }), body: t("viewer.lockedBody") };
    }
    if (ended !== null) {
      return { title: t("viewer.endedTitle"), body: endedReason(ended) };
    }
    if (machineError === "screen_recording") {
      return { title: t("viewer.permTitle", { name: machineName }), body: t("viewer.permBodyMac", { name: machineName }) };
    }
    if (machineError === "consent") {
      return { title: t("viewer.consentTitle", { name: machineName }), body: t("viewer.consentBody", { name: machineName }) };
    }
    if (machineError === "no_display") {
      return { title: t("viewer.noDisplayTitle", { name: machineName }), body: t("viewer.noDisplayBody") };
    }
    if (machineError !== "") {
      return { title: t("viewer.errorTitle", { name: machineName }), body: machineDetail || machineError };
    }
    return null;
  })();

  const panelClass = standalone
    ? "scr-panel standalone"
    : `scr-panel ${max ? "max" : width !== null ? "sized" : ""} ${resizing ? "resizing" : ""}`;

  return (
    <aside
      ref={standalone ? undefined : panel}
      className={panelClass}
      style={standalone ? undefined : style(max)}
      aria-label={machineName}
      data-testid="screen-panel"
    >
      <div className="scr-strip drag" data-testid="screen-header">
        <div className="scr-title">
          <EnvironmentBadge machine={machine} size="sm" />
          <b title={machineName}>{machineName}</b>
        </div>
        {qualityText && (
          <span className="scr-quality" data-testid="screen-quality">
            <i className={`scr-dot ${dotClass}`} />
            {qualityText}
          </span>
        )}
        <span className="scr-fill" />
        {!standalone && (
          <>
            <button
              type="button"
              className="tb"
              title={t("viewer.popOut")}
              aria-label={t("viewer.popOut")}
              data-testid="screen-popout-btn"
              onClick={popOut}
            >
              <Icon name="ext" />
            </button>
            <button
              type="button"
              className="tb"
              title={max ? t("viewer.restore") : t("viewer.maximize")}
              aria-label={max ? t("viewer.restore") : t("viewer.maximize")}
              data-testid="screen-max-btn"
              onClick={() => setMax((v) => !v)}
            >
              <Icon name={max ? "shrink" : "expand"} />
            </button>
          </>
        )}
        <button
          type="button"
          className="tb"
          title={t("viewer.close")}
          aria-label={t("viewer.close")}
          data-testid="screen-close-btn"
          onClick={onClose}
        >
          <Icon name="x" />
        </button>
      </div>

      <div
        ref={stageRef}
        className="scr-stage"
        tabIndex={0}
        data-testid="screen-stage"
        data-live={live ? "1" : "0"}
        onKeyDown={handleKeyDown}
        onCompositionEnd={handleCompositionEnd}
        onPaste={handlePaste}
      >
        <canvas
          ref={canvasRef}
          className={`scr-canvas ${!live || notice ? "hidden" : ""}`}
          data-testid="screen-canvas"
          onMouseMove={handleMouseMove}
          onMouseDown={handleMouseDown}
          onMouseUp={handleMouseUp}
          onContextMenu={(e) => {
            if (interactive) e.preventDefault();
          }}
        />

        <div className="scr-pills">
          {live && !notice && link.phase === "reconnecting" && (
            <div className="scr-pill" data-testid="screen-reconnecting">
              <span className="mini-spin" />
              {t("viewer.reconnecting")}
            </div>
          )}
          {live && !notice && !canControl && (
            <div className="scr-pill" data-testid="screen-watch-only">
              {linux ? t("viewer.watchOnlyLinux", { name: machineName }) : t("viewer.watchOnlyMac", { name: machineName })}
            </div>
          )}
          {flashed && (
            <div className="scr-pill" data-testid="screen-clipboard-copied">
              {flashed}
            </div>
          )}
        </div>

        {notice ? (
          <div className="scr-overlay" role="status" data-testid="screen-notice">
            <Icon name="display" />
            <b>{notice.title}</b>
            {notice.body && <p>{notice.body}</p>}
            <div className="scr-overlay-acts">
              <button type="button" className="btn primary" data-testid="screen-reconnect-btn" onClick={() => setAttempt((n) => n + 1)}>
                {t("viewer.reconnect")}
              </button>
              <button type="button" className="btn" onClick={() => window.hermesh?.openSettings(`env/${machineId}/screen`)}>
                {t("viewer.envSettings")}
              </button>
            </div>
          </div>
        ) : !live ? (
          <div className="scr-overlay" role="status" data-testid="screen-connecting">
            <span className="mini-spin" />
            <p>{t("viewer.connecting", { name: machineName })}</p>
          </div>
        ) : null}
      </div>

      {!standalone && !max && <div className="sfp-grip" role="separator" aria-orientation="vertical" aria-label={t("viewer.resize")} tabIndex={0} {...grip} />}
    </aside>
  );
}
