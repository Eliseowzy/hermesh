import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { BrowserLiveFrame, BrowserLiveInputEvent } from "@hermesh/her-protocol";
import { useHer } from "./context";
import { mergeLiveMotion } from "./liveMotion";
import { mapCanvasPoint } from "./livePoint";

function mouseButtonName(button: number): string {
  if (button === 1) return "middle";
  if (button === 2) return "right";
  return "left";
}

function keyModifiers(e: { altKey: boolean; ctrlKey: boolean; metaKey: boolean; shiftKey: boolean }): number {
  return (e.altKey ? 1 : 0) | (e.ctrlKey ? 2 : 0) | (e.metaKey ? 4 : 0) | (e.shiftKey ? 8 : 0);
}

export function LiveBrowserModal({
  sessionId,
  tab,
  taskLabel,
  onDone,
  onClose,
}: {
  sessionId: string;
  tab?: string;
  taskLabel?: string;
  onDone: () => void;
  onClose: () => void;
}) {
  const { t } = useTranslation("her");
  const her = useHer();
  const rpc = her.env.rpc;
  const imgRef = useRef<HTMLImageElement>(null);
  const lastMove = useRef(0);
  const pressed = useRef<string | null>(null);
  const activeTab = useRef<string | undefined>(tab);
  const [frame, setFrame] = useState<BrowserLiveFrame | null>(null);
  const [url, setUrl] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [connecting, setConnecting] = useState(true);
  const [attempt, setAttempt] = useState(0);
  const tail = useRef<BrowserLiveInputEvent | null>(null);
  const pending = useRef(Promise.resolve());
  const generation = useRef(0);
  const stopped = useRef(false);

  useEffect(() => {
    if (!rpc) {
      setFrame(null);
      setUrl("");
      setError(t("liveBrowser.disconnected"));
      setConnecting(false);
      return;
    }
    let cancelled = false;
    const epoch = generation.current;
    const release = (id?: string) => {
      void rpc.request("browser/live_stop", { session_id: sessionId, tab: id }).catch(() => {
        console.warn("Live View disconnected before the browser acknowledged stop");
      });
    };
    stopped.current = false;
    pressed.current = null;
    tail.current = null;
    pending.current = Promise.resolve();
    const requestedTab = tab ?? activeTab.current;
    setFrame(null);
    setUrl("");
    setError(null);
    setConnecting(true);
    const offClose = rpc.onClose(() => {
      generation.current++;
      setFrame(null);
      setUrl("");
      setError(t("liveBrowser.disconnected"));
      setConnecting(false);
    });
    const unsub = rpc.on("browser/live_frame", (f) => {
      if (cancelled || f.session_id !== sessionId) return;
      if (activeTab.current && f.tab !== activeTab.current) return;
      setFrame(f);
      if (f.url) setUrl(f.url);
    });
    rpc
      .request("browser/live_start", {
        session_id: sessionId,
        tab: requestedTab,
        max_width: 1280,
        max_height: 800,
        quality: 70,
      })
      .then((res) => {
        if (cancelled || rpc.isClosed) {
          if (!rpc.isClosed) release(res.tab);
          return;
        }
        activeTab.current = res.tab;
        setUrl(res.url);
        setConnecting(false);
      })
      .catch((err: unknown) => {
        if (cancelled) return;
        setError(err instanceof Error ? err.message : String(err));
        setConnecting(false);
      });
    return () => {
      cancelled = true;
      generation.current = epoch + 1;
      unsub();
      offClose();
      if (!stopped.current && !rpc.isClosed && activeTab.current) release(activeTab.current);
    };
  }, [rpc, sessionId, tab, t, attempt]);

  useEffect(() => {
    if (connecting || frame || error) return;
    const timer = window.setTimeout(() => setError(t("liveBrowser.disconnected")), 15000);
    return () => window.clearTimeout(timer);
  }, [connecting, frame, error, t]);

  const sendInput = (event: BrowserLiveInputEvent) => {
    if (!rpc || !frame || connecting || error) return;
    const current = generation.current;
    // Only the last unsent event can be replaced. Never cross a click or key boundary.
    if (tail.current && mergeLiveMotion(tail.current, event)) return;
    tail.current = event;
    pending.current = pending.current.then(async () => {
      if (current !== generation.current) return;
      if (tail.current === event) tail.current = null;
      try {
        await rpc.request("browser/live_input", { session_id: sessionId, tab: activeTab.current, event });
      } catch {
        if (current === generation.current) {
          generation.current++;
          setError(t("liveBrowser.disconnected"));
        }
      }
    });
  };

  const pointOf = (e: { clientX: number; clientY: number }) => {
    const el = imgRef.current;
    if (!el || !frame) return null;
    return mapCanvasPoint(e.clientX, e.clientY, el.getBoundingClientRect(), frame.width, frame.height);
  };

  const finish = async () => {
    if (!rpc || connecting) return;
    const current = generation.current;
    setConnecting(true);
    try {
      await pending.current;
      if (current !== generation.current) {
        setConnecting(false);
        return;
      }
      await rpc.request("browser/live_stop", { session_id: sessionId, tab: activeTab.current });
      if (current !== generation.current) return;
      stopped.current = true;
      onDone();
    } catch {
      setError(t("liveBrowser.disconnected"));
      setConnecting(false);
    }
  };

  return (
    <div className="live-browser-backdrop" role="dialog" aria-modal="true" aria-label={t("liveBrowser.title")}>
      <div className="live-browser-modal">
        <div className="live-browser-bar">
          <div className="live-browser-meta">
            <strong>{t("liveBrowser.title")}</strong>
            {taskLabel && <span className="live-browser-task">{taskLabel}</span>}
          </div>
          <div className="live-browser-url" title={url}>
            {url || t("liveBrowser.connecting")}
          </div>
          <div className="live-browser-acts">
            <button type="button" className="btn" onClick={onClose}>
              {t("approval.cancel")}
            </button>
            <button type="button" className="btn primary" onClick={() => void finish()} disabled={connecting || !frame || !!error} data-testid="live-browser-done">
              {t("liveBrowser.done")}
            </button>
          </div>
        </div>
        <div
          className="live-browser-stage"
          tabIndex={0}
          onPaste={(e) => {
            e.preventDefault();
            const text = e.clipboardData.getData("text/plain");
            if (text) sendInput({ type: "insert_text", text });
          }}
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "v") return;
            if (e.key === "Escape") {
              e.preventDefault();
              onClose();
              return;
            }
            e.preventDefault();
            const modifiers = keyModifiers(e);
            if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) {
              sendInput({ type: "insert_text", text: e.key });
            } else {
              sendInput({ type: "key_down", key: e.key, code: e.code, modifiers });
            }
          }}
          onKeyUp={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "v") return;
            if (e.key === "Escape" || (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey)) return;
            e.preventDefault();
            sendInput({ type: "key_up", key: e.key, code: e.code, modifiers: keyModifiers(e) });
          }}
        >
          {error ? (
            <div className="live-browser-msg warn" role="alert">
              {error} <button type="button" className="btn" onClick={() => setAttempt((n) => n + 1)}>{t("chat.retry")}</button>
            </div>
          ) : !frame ? (
            <div className="live-browser-msg">{connecting ? t("liveBrowser.connecting") : t("liveBrowser.waitingFrame")}</div>
          ) : (
            <img
              ref={imgRef}
              className="live-browser-img"
              src={`data:image/jpeg;base64,${frame.data}`}
              alt={frame.title || url}
              draggable={false}
              onError={() => setError(t("liveBrowser.disconnected"))}
              onContextMenu={(e) => e.preventDefault()}
              onPointerDown={(e) => {
                if (!e.isPrimary) return;
                e.currentTarget.parentElement?.focus();
                const pt = pointOf(e);
                if (!pt) return;
                e.currentTarget.setPointerCapture(e.pointerId);
                pressed.current = mouseButtonName(e.button);
                sendInput({ type: "mouse_down", x: pt.x, y: pt.y, button: pressed.current, click_count: e.detail || 1 });
              }}
              onPointerUp={(e) => {
                if (!e.isPrimary || !pressed.current) return;
                const pt = pointOf(e);
                sendInput({ type: "mouse_up", x: pt?.x ?? -1, y: pt?.y ?? -1, button: pressed.current, click_count: e.detail || 1 });
                pressed.current = null;
              }}
              onLostPointerCapture={(e) => {
                if (!e.isPrimary || !pressed.current) return;
                sendInput({ type: "mouse_up", x: -1, y: -1, button: pressed.current, click_count: 1 });
                pressed.current = null;
              }}
              onPointerMove={(e) => {
                const now = Date.now();
                if (now - lastMove.current < 50) return;
                lastMove.current = now;
                const pt = pointOf(e);
                if (!pt) return;
                sendInput({ type: "mouse_move", x: pt.x, y: pt.y });
              }}
              onWheel={(e) => {
                const pt = pointOf(e);
                if (!pt) return;
                sendInput({ type: "wheel", x: pt.x, y: pt.y, delta_x: e.deltaX, delta_y: e.deltaY });
              }}
            />
          )}
        </div>
      </div>
    </div>
  );
}
