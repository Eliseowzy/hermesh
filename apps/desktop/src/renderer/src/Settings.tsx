import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { Machine } from "@hermesh/proto/local";
import { dateOf, parseAppLink } from "@hermesh/core";
import { useSidebarVibrant } from "./appearance";
import { useWatchPendingAgents } from "./agents";
import { EnvironmentBadge, Icon } from "./icons";
import { ToastView } from "./MainWindow";
import { remoteDesktopItem } from "./machineMenu";
import { openRemoteDesktop } from "./screen/ScreenPanel";
import { openPairing } from "./sheets/Pairing";
import { SheetHost } from "./Sheets";
import { localEnvItem, localPages, settingsRoute, settingsUp, type SettingsPage } from "./settingsRoute";
import { useNow, useStore, type Store } from "./store";
import { Account } from "./settings/Account";
import { Devices } from "./settings/Devices";
import { Environment, NoLocalMachine, envItemTitle, useDaemon } from "./settings/Environment";
import { Explore } from "./settings/Explore";
import { General } from "./settings/General";
import { Grants, GrantsConnect, GrantsHelp } from "./settings/Grants";
import { Notifications } from "./settings/Notifications";
import { NetworkHelp } from "./settings/Network";
import { ProjectsHelp } from "./settings/Projects";
import { RemoteControl } from "./settings/RemoteControl";
import { StorageRefresh } from "./settings/Storage";
import { canShare } from "./share/model";
import { SharingSettings } from "./share/SettingsShare";
import "./settings/settings.css";

/** The other environments in the sidebar, by name: this computer's own settings are pages of their own. */
export function sidebarEnvs(st: Store): Machine[] {
  if (st.status?.machineOnly) return [];
  return st.machines.filter((m) => !m.local).sort((a, b) => a.machineName.localeCompare(b.machineName));
}

/**
 * The settings window (#settings or #settings/<page>[/<item>], settingsRoute.ts), laid out as
 * System Settings (docs/settings-environments.md §4.1): the account at the top of the sidebar,
 * the app's own pages and this computer's (its agent providers, projects, Her, Remote Control),
 * then the other environments; the page on the right with back and forward in its title bar.
 */
export function SettingsWindow() {
  const { t } = useTranslation("settings");
  const st = useStore();
  const daemon = useDaemon();
  const now = useNow(60_000);
  const [start] = useState(() => settingsRoute(location.hash.replace(/^#settings\/?/, "")));
  const [page, setPage] = useState<SettingsPage>(start.page);
  const [item, setItem] = useState(start.item);
  const [forward, setForward] = useState<string[]>([]);
  // A machine only sets what is this Mac's: no devices, no grants, no sharing, no Her, and no other machine.
  const only = st.status?.machineOnly === true;
  const shown: SettingsPage = page === "explore" && !window.hermesh?.pilot ? "account" : only && (page === "grants" || page === "devices" || page === "share" || page === "her") ? "general" : page;
  const local = st.machines.find((m) => m.local);
  const localId = local?.machineId;
  useWatchPendingAgents(local);
  // A link to this Mac as an environment ("env/<its id>/projects") opens its own page, once its id is known.
  useEffect(() => {
    if (page !== "env" || !localId || item.split("/")[0] !== localId) return;
    const r = settingsRoute(`env/${item}`, localId);
    setPage(r.page);
    setItem(r.item);
  }, [page, item, localId]);
  const resolved = item;
  const envId = shown === "env" ? resolved.split("/")[0] : "";
  const isLocalPage = (localPages as readonly string[]).includes(shown) || (shown === "general" && resolved === "storage");
  const envItem = shown === "env" ? resolved : localId ? localEnvItem(shown, resolved, localId) : undefined;
  const sub = envItem?.split("/")[1];
  const nav = (hash: string) => {
    const r = settingsRoute(hash, localId);
    setPage(r.page);
    setItem(r.item);
    setForward([]);
  };
  const navTo = useRef(nav);
  navTo.current = nav;
  const open = (p: SettingsPage, it = "") => nav([p, it].filter(Boolean).join("/"));
  // An item of the page open; this Mac's pages give theirs as its environment's ("<id>/network"), which leads to its own page.
  const go = (it: string) => (isLocalPage ? nav(`env/${it}`) : (setItem(it), setForward([])));
  const up = settingsUp(shown, resolved);
  const back = () => (setForward([resolved, ...forward]), setItem(up));
  const fwd = () => (setItem(forward[0]), setForward(forward.slice(1)));
  // Grants running out within a week, said once beside Access.
  const soon = st.clients.filter((c) => {
    const d = dateOf(c.expiresAt);
    return !c.revoked && d && d.getTime() - now.getTime() <= 7 * 86_400_000;
  }).length;
  const envs = sidebarEnvs(st);
  const title = (it: string) => {
    if (shown === "env") return envItemTitle(t, it, envs.find((m) => m.machineId === it.split("/")[0]));
    if (shown === "account") return t("pages.account");
    const e = localId ? localEnvItem(shown, it, localId) : undefined;
    return e ? envItemTitle(t, e, local) : t(`pages.${shown}`);
  };
  const label = title(resolved);

  // A request's notification, while a sheet here waits for requests (main/ipc.ts).
  const latest = useRef(st);
  latest.current = st;
  useEffect(() => window.hermesh?.onCommand((c) => c.startsWith("pairing:") && openPairing(latest.current, c.slice("pairing:".length))), []);
  useEffect(() => {
    if (!st.status) return;
    return window.hermesh?.onLink((url, another) => {
      const l = parseAppLink(url);
      if (!l || l.kind === "wake" || l.kind === "share") return;
      const cur = latest.current;
      const s = cur.status;
      if (cur.sheet?.kind !== "signIn" && !s?.machineOnly && (another || !s?.initialized || s.signedOut)) {
        cur.set({ sheet: { kind: "signIn", way: another ? "another" : "official", link: url } });
      }
    });
  }, [!!st.status]);
  // A link while open: one to this Mac's environment is put right by the effect above.
  useEffect(() => window.hermesh?.onSettingsTab((hash) => navTo.current(hash)), []);
  useEffect(() => {
    document.title = label;
  }, [label]);
  // Glass themes ("light", "dark") show the window's material through the sidebar; solid themes stay opaque.
  useSidebarVibrant();
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented) return;
      if (!st.sheet) setTimeout(() => window.close(), 0);
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [st.sheet]);

  const navItem = (p: Exclude<SettingsPage, "account" | "env">, icon: string, extra?: React.ReactNode) => (
    <button className={`nav-i ${p === shown ? "sel" : ""}`} aria-current={p === shown ? "page" : undefined} onClick={() => open(p)}>
      <Icon name={icon} />
      <span className="nav-n">{t(`pages.${p}`)}</span>
      {extra}
    </button>
  );
  const user = window.hermesh?.userName || "—";
  // This Mac's background service stopped: said beside General, where this Mac's state is.
  const localStopped = Boolean(daemon?.manageable && daemon.state === "stopped");
  const out = !only && (!st.status?.initialized || st.status.signedOut);
  return (
    <div className="settings">
      <aside className="side set-side">
        <div className="set-side-top drag" />
        <nav className="side-nav" aria-label={t("title")}>
          <button className={`set-me ${shown === "account" ? "sel" : ""}`} aria-label={t("pages.account")} aria-current={shown === "account" ? "page" : undefined} onClick={() => open("account")}>
            {/* Without an account: a figure and "Not signed in" (docs/cold-start-prd.md §7.1). */}
            {out ? (
              <span className="av me out" aria-hidden="true"><Icon name="user" /></span>
            ) : (
              <span className="av me" aria-hidden="true">{user.slice(0, 1).toUpperCase()}</span>
            )}
            <span>
              <b>{out ? t("account.notSignedIn") : user}</b>
              <small>{t("pages.account")}</small>
            </span>
          </button>
          <div className="set-gap" />
          {navItem("general", "gear", localStopped && <span className="set-st">{t("env.stoppedShort")}</span>)}
          {navItem("notifications", "bell")}
          <div className="set-gap" />
          {navItem("providers", "terminal")}
          {navItem("projects", "folder")}
          {!only && navItem("her", "her")}
          <div className="set-gap" />
          {navItem("remote", "remote")}
          {!only && navItem("devices", "devices")}
          {!only && navItem("grants", "key", soon > 0 && <span className="set-soon">{t("expiringSoon", { count: soon })}</span>)}
          {!only && canShare(st.sharing) && navItem("share", "share")}
          {window.hermesh?.pilot && navItem("explore", "flask")}
          {!only && (
            <div className="set-head">
              {t("pages.envs")}
              <button className="set-add" aria-label={t("env.add")} title={t("env.add")} onClick={() => st.set({ sheet: { kind: "addMachine" } })}>
                <Icon name="plus" />
              </button>
            </div>
          )}
          {envs.map((m) => (
            <button key={m.machineId} className={`nav-i ${shown === "env" && envId === m.machineId ? "sel" : ""}`} aria-current={shown === "env" && envId === m.machineId ? "page" : undefined} onClick={() => open("env", m.machineId)} onContextMenu={(e) => (e.preventDefault(), void envMenu(st, m))}>
              <EnvironmentBadge machine={m} size="sm" />
              <span className="nav-n">{m.machineName}</span>
            </button>
          ))}
        </nav>
      </aside>
      <main className="set-main" aria-label={label}>
        <div className="set-top drag">
          <button className="set-nb" aria-label={t("back", { page: title(up) })} disabled={!item || up === resolved} onClick={back}>
            <Icon name="chevL" />
          </button>
          <button className="set-nb" aria-label={t("forward")} disabled={!forward.length} onClick={fwd}>
            <Icon name="chevR" />
          </button>
          <h1>{label}</h1>
          {sub === "network" && <NetworkHelp />}
          {sub === "projects" && <ProjectsHelp />}
          {sub === "storage" && envItem && <StorageRefresh machineId={envItem.split("/")[0]} />}
          {shown === "grants" && !item && <GrantsHelp />}
          {shown === "grants" && !item && <GrantsConnect />}
        </div>
        <div className="set-body">
          {shown === "explore" && <Explore />}
          {shown === "general" && !isLocalPage && <General go={(s) => nav(`env/this/${s}`)} />}
          {shown === "remote" && <RemoteControl />}
          {isLocalPage && (envItem ? <Environment key={`local/${shown}`} item={envItem} go={go} openGrants={only ? undefined : () => open("grants")} /> : <NoLocalMachine />)}
          {shown === "notifications" && <Notifications st={st} />}
          {shown === "grants" && <Grants open={item} select={go} />}
          {shown === "account" && <Account />}
          {shown === "devices" && <Devices />}
          {shown === "share" && <SharingSettings />}
          {shown === "env" && <Environment key={envId} item={resolved} go={go} openGrants={only ? undefined : () => open("grants")} />}
        </div>
      </main>
      <SheetHost />
      <ToastView />
    </div>
  );
}

/** An environment's context menu here: Remote Desktop (a click on it opens its settings). */
async function envMenu(st: Store, m: Machine) {
  const remote = remoteDesktopItem(st, m);
  if (remote && (await window.hermesh?.popupMenu([remote])) === remote.id) openRemoteDesktop(st, m.machineId);
}
