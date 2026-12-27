import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { DaemonInfo } from "../../shared/daemon";
import { AboutWindow, UpdatesWindow, WhatsNewWindow } from "./update";
import { FirstRun, useFirstRunMarks, useFirstRunPending } from "./FirstRun";
import { Mark } from "@hermesh/ui";
import { Join } from "./firstrun/SignIn";
import { MainWindow } from "./MainWindow";
import { ScreenWindow } from "./screen/ScreenPanel";
import { SettingsWindow } from "./Settings";
import { HermeshProvider, useStore } from "./store";
import { DragPicture } from "./split/DragPicture";
import { TrayPanel } from "./TrayPanel";
import { windowKind } from "./windowKind";

export function App() {
  // The menu bar panel gets what it shows from the main process, not from hermeshd.
  if (location.hash === "#tray") return <TrayPanel />;
  // As does the picture of a session dragged outside its window.
  if (location.hash === "#drag-session") return <DragPicture />;
  if (location.hash === "#updates") return <UpdatesWindow />;
  if (location.hash === "#about") return <AboutWindow />;
  if (location.hash === "#whats-new") return <WhatsNewWindow />;
  if (location.hash.startsWith("#screen/")) {
    const machineId = decodeURIComponent(location.hash.slice("#screen/".length));
    return (
      <HermeshProvider>
        <ScreenWindow machineId={machineId} />
      </HermeshProvider>
    );
  }
  const settings = location.hash.startsWith("#settings");
  return <HermeshProvider>{settings ? <SettingsWindow /> : <Root />}</HermeshProvider>;
}

/**
 * The first run until it is done (an account is not needed), then the main window. A session's own window shows the
 * same page, but never the first run: it closes once this device is no longer a member.
 */
function Root() {
  const st = useStore();
  const firstRun = useFirstRunPending();
  useFirstRunMarks();
  const [daemon, setDaemon] = useState<DaemonInfo | null>(null);
  useEffect(() => {
    window.hermesh?.daemonState().then(setDaemon);
    return window.hermesh?.onDaemonState(setDaemon);
  }, []);
  // A machine only has the main window too; becoming a trusted device, the join pages. Without
  // an account, this computer's own machine is enough (docs/cold-start-tech.md §3.1).
  const member = st.status?.initialized === true || st.status?.machineOnly === true || st.status?.localMachineEnabled === true;
  const upgrading = st.upgrading && st.status?.machineOnly === true;
  const own = windowKind === "session";
  const belongs = member && !st.status?.removed;
  const ready = belongs && (own || !firstRun) && !upgrading;
  // The window takes its size once hermeshd answers, and keeps it if it stops answering later.
  useEffect(() => {
    if (!st.status) return;
    if (!own) window.hermesh?.setWindowMode(ready ? "main" : "onboarding");
    else if (!belongs) setTimeout(() => window.close(), 0);
  }, [own, belongs, ready, st.status]);
  if (daemon && (daemon.state === "stopped" || daemon.state === "stopping" || daemon.state === "starting")) {
    return <DaemonUnavailable daemon={daemon} />;
  }
  if (!st.status) return <DaemonUnavailable daemon={daemon} opening={st.status === undefined} />;
  if (upgrading)
    return <Join owner={st.status.ownerId} center={st.status.relayUrl} relay={st.status.relayUrl} machine={false} cancel={() => st.set({ upgrading: false })} />;
  return ready ? <MainWindow /> : own ? null : <FirstRun />;
}

/** Until hermeshd answers. opening: it was only just asked, so the mark alone shows for the moment that usually takes. */
function DaemonUnavailable({ daemon, opening = false }: { daemon: DaemonInfo | null; opening?: boolean }) {
  const { t } = useTranslation("common");
  // The installed app's background service waits until the person allows it in System Settings › Login Items.
  const [approval, setApproval] = useState(false);
  // It usually answers within moments of starting; what is going on only if it doesn't, and then what to do.
  const [slow, setSlow] = useState(false);
  const [late, setLate] = useState(false);
  useEffect(() => {
    const ask = () => void window.hermesh?.daemonNeedsApproval().then(setApproval);
    ask();
    const asking = setInterval(ask, 1000);
    const timers = [setTimeout(() => setSlow(true), 1500), setTimeout(() => setLate(true), 8000)];
    return () => {
      clearInterval(asking);
      timers.forEach(clearTimeout);
    };
  }, []);
  if (daemon?.state === "stopped") {
    return (
      <div className="empty drag" style={{ height: "100%" }}>
        <Mark size={40} />
        <b>{t("daemon.stopped")}</b>
        <span>{t("daemon.stoppedDesc")}</span>
        <button className="btn primary" onClick={() => void window.hermesh?.startDaemon()}>{t("daemon.start")}</button>
      </div>
    );
  }
  if (daemon?.state === "stopping") {
    return (
      <div className="empty drag" style={{ height: "100%" }}>
        <Mark size={40} variant="wait" />
        <b>{t("daemon.stopping")}</b>
      </div>
    );
  }
  if (daemon?.state === "starting") {
    return (
      <div className="empty drag" style={{ height: "100%" }}>
        <Mark size={40} variant="wait" />
        <b>{t("daemon.starting")}</b>
      </div>
    );
  }
  if (opening && !slow) return <div className="empty drag"><Mark size={40} variant="seq" /></div>;
  return (
    <div className="empty drag" style={{ height: "100%" }}>
      <Mark size={40} variant="wait" />
      <b>{t("daemon.connecting")}</b>
      {approval ? (
        <>
          <span>{t("daemon.needsApproval")}</span>
          <button className="btn" onClick={() => window.hermesh?.openLoginItems()}>{t("daemon.openLoginItems")}</button>
        </>
      ) : (
        late && (
          <>
            <span>{t("daemon.noResponse")}</span>
            {daemon?.manageable && <button className="btn" onClick={() => void window.hermesh?.startDaemon()}>{t("daemon.restart")}</button>}
          </>
        )
      )}
    </div>
  );
}
