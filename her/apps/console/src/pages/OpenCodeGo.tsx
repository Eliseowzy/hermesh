import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { OpenCodeStatus } from "@hermesh/her-protocol";
import { errorText } from "../format";
import { useHer } from "../her";
import { openPage } from "../signin";
import { ManageModels, useModelCounts } from "./ManageModels";
import { Brand } from "./providers";

/**
 * The OpenCode Go subscription (OAuth 2.0 Device Authorization Grant).
 * Tokens stay in the kernel's credential store; only public login progress crosses RPC.
 */
export function OpenCodeGoConnection() {
  const { t } = useTranslation("settings");
  const her = useHer();
  const { rpc, call } = her;
  const [status, setStatus] = useState<OpenCodeStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [managing, setManaging] = useState(false);
  const alive = useRef(true);
  const prevState = useRef<OpenCodeStatus["state"] | null>(null);
  const connection = status?.connection;
  const pending = status?.state === "pending";
  const ready = connection?.state === "ready";
  const { count, shown } = useModelCounts(connection?.provider_id);

  const refresh = useCallback(async () => {
    try {
      const next = await call("opencode/status", {});
      if (!alive.current) return;
      if (prevState.current === "pending" && next.state === "connected") {
        her.show(t("models.opencode.signedIn"));
        await her.refreshModels();
      }
      prevState.current = next.state;
      setStatus(next);
    } catch (e) {
      if (alive.current) setError(errorText(e));
    }
  }, [call, her, t]);

  useEffect(() => {
    alive.current = true;
    if (rpc) void refresh();
    const off = rpc?.on("models/changed", () => void refresh());
    return () => {
      alive.current = false;
      off?.();
    };
  }, [rpc, refresh]);

  useEffect(() => {
    if (!pending) return;
    const timer = window.setInterval(() => void refresh(), 2000);
    return () => window.clearInterval(timer);
  }, [pending, refresh]);

  const signIn = async () => {
    setBusy(true);
    setError("");
    try {
      const started = await call("opencode/login", {});
      if (!alive.current) return;
      prevState.current = started.state;
      setStatus(started);
      if (started.authorize_url) openPage(started.authorize_url);
      else if (started.message) setError(started.message);
    } catch (e) {
      if (alive.current) setError(errorText(e));
      await refresh();
    } finally {
      if (alive.current) setBusy(false);
    }
  };

  const act = async (action: "cancel" | "logout" | "models") => {
    setBusy(true);
    setError("");
    try {
      let next: OpenCodeStatus;
      if (action === "models") {
        await call("connections/models", { connection_id: "opencode-go" });
        next = await call("opencode/status", {});
      } else if (action === "cancel") {
        next = await call("opencode/cancel", { login_id: status!.login_id! });
      } else {
        next = await call("opencode/logout", {});
      }
      if (!alive.current) return;
      prevState.current = next.state;
      setStatus(next);
      await her.refreshModels();
    } catch (e) {
      if (alive.current) setError(errorText(e));
    } finally {
      if (alive.current) setBusy(false);
    }
  };

  const line = pending
    ? status?.user_code
      ? t("models.opencode.waitingCode", { code: status.user_code })
      : t("models.opencode.waiting")
    : ready
      ? t("models.state.readyShown", { shown, count })
      : connection?.state === "needs_login"
        ? t("models.opencode.expired")
        : t("models.opencode.note");

  return (
    <>
      <div className="frow mrow" data-testid="opencode-connection">
        <Brand id="opencode-go" name="OpenCode Go" />
        <div className="ft">
          <div className="fn">OpenCode Go</div>
          <div className="fdesc" aria-live="polite">
            {line}
          </div>
        </div>
        {pending ? (
          <>
            <button className="btn" disabled={!status?.authorize_url} onClick={() => status?.authorize_url && openPage(status.authorize_url)}>
              {t("models.opencode.openBrowser")}
            </button>
            <button className="btn" disabled={busy || !status?.login_id} onClick={() => void act("cancel")}>
              {t("models.cancel")}
            </button>
          </>
        ) : (
          <>
            {ready ? (
              <button className="btn" disabled={busy} onClick={() => setManaging(true)}>
                {t("models.manage.open")}
              </button>
            ) : (
              <button className="btn primary" disabled={busy || !rpc || !status} onClick={() => void signIn()}>
                {t("models.connect")}
              </button>
            )}
            {connection && (
              <button className="btn" disabled={busy} onClick={() => void act("logout")}>
                {t("models.disconnect")}
              </button>
            )}
          </>
        )}
      </div>
      {(error || (status?.state !== "cancelled" && status?.message)) && (
        <p className="mrow-err" role="status">
          {error || status?.message}
        </p>
      )}
      {managing && connection && (
        <ManageModels
          source={{
            id: connection.provider_id,
            name: "OpenCode Go",
            mark: <Brand id="opencode-go" name="OpenCode Go" />,
            origin: t("models.opencode.origin"),
            fetchedAt: connection.models_fetched_at,
            refresh: () => act("models"),
          }}
          onClose={() => setManaging(false)}
        />
      )}
    </>
  );
}
