import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { BrowserLiveFrame, BrowserLiveInputEvent } from "@hermesh/her-protocol";
import { useHer } from "./context";

/** Maps a pointer position inside a rendered element to CSS pixel coordinates of the remote page. */
export function mapCanvasPoint(
  clientX: number,
  clientY: number,
  rect: { left: number; top: number; width: number; height: number },
  pageWidth: number,
  pageHeight: number,
): { x: number; y: number } {
  if (rect.width <= 0 || rect.height <= 0 || pageWidth <= 0 || pageHeight <= 0) {
    return { x: 0, y: 0 };
  }
  const rx = Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
  const ry = Math.max(0, Math.min(1, (clientY - rect.top) / rect.height));
  return { x: Math.round(rx * pageWidth), y: Math.round(ry * pageHeight) };
}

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
  const activeTab = useRef<string | undefined>(tab);
  const [frame, setFrame] = useState<BrowserLiveFrame | null>(null);
  const [url, setUrl] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [connecting, setConnecting] = useState(true);

  useEffect(() => {
    if (!rpc) {
      setError(t("liveBrowser.disconnected"));
      setConnecting(false);
      return;
    }
    let cancelled = false;
    const unsub = rpc.on("browser/live_frame", (f) => {
      if (cancelled || f.session_id !== sessionId) return;
      if (activeTab.current && f.tab !== activeTab.current) return;
      setFrame(f);
      if (f.url) setUrl(f.url);
    });
    rpc
      .request("browser/live_start", {
        session_id: sessionId,
        tab,
        max_width: 1280,
        max_height: 800,
        quality: 70,
      })
      .then((res) => {
        if (cancelled) return;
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
      unsub();
      void rpc.request("browser/live_stop", { session_id: sessionId, tab: activeTab.current }).catch(() => {});
    };
  }, [rpc, sessionId, tab, t]);

  const sendInput = (event: BrowserLiveInputEvent) => {
    if (!rpc) return;
    void rpc.request("browser/live_input", { session_id: sessionId, tab: activeTab.current, event }).catch(() => {});
  };

  const pointOf = (e: { clientX: number; clientY: number }) => {
    const el = imgRef.current;
    if (!el || !frame) return null;
    return mapCanvasPoint(e.clientX, e.clientY, el.getBoundingClientRect(), frame.width || 1280, frame.height || 800);
  };

  const finish = () => {
    if (rpc) {
      void rpc.request("browser/live_stop", { session_id: sessionId, tab: activeTab.current }).catch(() => {});
    }
    onDone();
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
            <button type="button" className="btn primary" onClick={finish} data-testid="live-browser-done">
              {t("liveBrowser.done")}
            </button>
          </div>
        </div>
        <div
          className="live-browser-stage"
          tabIndex={0}
          onKeyDown={(e) => {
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
            if (e.key === "Escape" || (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey)) return;
            e.preventDefault();
            sendInput({ type: "key_up", key: e.key, code: e.code, modifiers: keyModifiers(e) });
          }}
        >
          {error ? (
            <div className="live-browser-msg warn">{error}</div>
          ) : !frame ? (
            <div className="live-browser-msg">{connecting ? t("liveBrowser.connecting") : t("liveBrowser.waitingFrame")}</div>
          ) : (
            <img
              ref={imgRef}
              className="live-browser-img"
              src={`data:image/jpeg;base64,${frame.data}`}
              alt={frame.title || url}
              draggable={false}
              onMouseDown={(e) => {
                e.currentTarget.parentElement?.focus();
                const pt = pointOf(e);
                if (!pt) return;
                sendInput({ type: "mouse_down", x: pt.x, y: pt.y, button: mouseButtonName(e.button), click_count: e.detail || 1 });
              }}
              onMouseUp={(e) => {
                const pt = pointOf(e);
                if (!pt) return;
                sendInput({ type: "mouse_up", x: pt.x, y: pt.y, button: mouseButtonName(e.button), click_count: e.detail || 1 });
              }}
              onMouseMove={(e) => {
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
