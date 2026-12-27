import { useLayoutEffect, useMemo } from "react";
import { useTranslation } from "react-i18next";
import { AddDeviceSheet, AddMachineSheet } from "./sheets/Add";
import { AddProjectSheet } from "./sheets/AddProject";
import { ConfirmSheet } from "./sheets/Confirm";
import { RewindSheet } from "./sheets/Rewind";
import { ImportSessionsSheet } from "./sheets/ImportSessions";
import { NeedSignInSheet } from "./sheets/NeedSignIn";
import { SignInFlow, type Way } from "./firstrun/SignInFlow";
import { EraseSheet } from "./sheets/Erase";
import { ArchiveSheet } from "./sheets/Archive";
import { HerOffSheet } from "./sheets/HerOff";
import { McpOnSheet } from "./sheets/McpOn";
import { MigrateSheet } from "./sheets/Migrate";
import { ProjectGroupSheet } from "./sheets/ProjectGroup";
import { NewGrantSheet } from "./sheets/NewGrant";
import { EnterCodeSheet, PairingSheet } from "./sheets/Pairing";
import { ScopeSheet } from "./sheets/Scope";
import { WakeSheet } from "./sheets/Wake";
import { canShare } from "./share/model";
import { OfficialOnly } from "./share/OfficialOnly";
import { PublishSheet } from "./share/Publish";
import { AcceptShareSheet, ShareSheet } from "./share/Share";
import { InstallProviderSheet } from "./settings/ProviderMaintenance";
import { ProviderProxySheet } from "./settings/Network";
import { UsageLimitsSheet } from "./overview/UsageLimits";
import { useLeaving } from "./components";
import { useStore, type Sheet, type Store } from "./store";
import "./sheets/sheets.css";

// Sheets over the window: connect an agent, add machine/project/device, pairing code,
// pairing approval, scope, an agent's wake, confirm, erase everything, turning Her off. One at a time, in st.sheet (the app
// menu's commands open them through commands.ts).

const widths: Record<Sheet["kind"], number> = { newGrant: 620, mcpOn: 500, addMachine: 560, addProject: 540, projectGroup: 560, addDevice: 520, enterCode: 420, pairing: 500, scope: 560, wake: 480, confirm: 440, archive: 440, rewind: 480, importSessions: 680, installProvider: 440, providerProxy: 476, erase: 520, herOff: 460, needSignIn: 300, signIn: 480, migrate: 460, share: 480, shareAccept: 420, publish: 480, usageLimits: 880 };

/** Whether this computer belongs to an owner and is signed in. */
export function signedIn(st: Store): boolean {
  const s = st.status;
  return !!s && (s.initialized || s.machineOnly) && !s.signedOut;
}

/** What needs an account, without one, says so instead (docs/cold-start-prd.md §6.2). */
function gate(sheet: Sheet | null, inside: boolean): Sheet | null {
  if (sheet && !inside && (sheet.kind === "newGrant" || sheet.kind === "addMachine" || sheet.kind === "enterCode")) return { kind: "needSignIn", what: sheet.kind };
  return sheet;
}

export function SheetHost() {
  const st = useStore();
  const { set } = st;
  const inside = signedIn(st);
  const sheet = useMemo(() => gate(st.sheet, inside), [st.sheet, inside]);
  // Before the sheet is painted: an Escape pressed as soon as it shows closes it.
  useLayoutEffect(() => {
    if (!sheet) return;
    // Erasing everything is not left half way: its sheet has its own Cancel.
    const esc = (e: KeyboardEvent) => e.key === "Escape" && sheet.kind !== "erase" && sheet.kind !== "signIn" && set({ sheet: null });
    window.addEventListener("keydown", esc);
    return () => window.removeEventListener("keydown", esc);
  }, [sheet, set]);
  // Closed, it fades out as it was.
  const { shown, leaving } = useLeaving(sheet);
  if (!shown) return null;
  return (
    <>
      {/* Usage and Limits is only read: a click outside closes it, as nothing is lost. */}
      <div className={`sheet-scrim ${leaving ? "leaving" : ""}`} onClick={shown.kind === "usageLimits" ? () => set({ sheet: null }) : undefined} />
      <div className={`sheet ${shown.kind === "usageLimits" ? "usageLimits" : ""} ${leaving ? "leaving" : ""}`} inert={leaving} role="dialog" aria-modal="true" aria-labelledby="sheet-title" style={{ width: widths[shown.kind], ...(shown.kind === "signIn" || shown.kind === "importSessions" ? { padding: 0 } : {}) }}>
        <Body key={shown.kind === "pairing" ? `pairing:${shown.code}` : shown.kind} sheet={shown} />
      </div>
    </>
  );
}

function Body({ sheet }: { sheet: Sheet }) {
  const { status, sharing, published } = useStore();
  switch (sheet.kind) {
    case "newGrant":
      return <NewGrantSheet method={sheet.method} />;
    case "mcpOn":
      return <McpOnSheet then={sheet.then} />;
    case "addMachine":
      return <AddMachineSheet />;
    case "addProject":
      return <AddProjectSheet machineId={sheet.machineId} agent={sheet.agent} then={sheet.then} kind={sheet.group ? "group" : "project"} root={sheet.group?.root} groupId={sheet.group?.id} />;
    case "projectGroup":
      return <ProjectGroupSheet machineId={sheet.machineId} projectId={sheet.projectId} />;
    case "addDevice":
      return <AddDeviceSheet />;
    case "enterCode":
      return <EnterCodeSheet />;
    case "pairing":
      return <PairingSheet code={sheet.code} details={sheet.details} />;
    case "scope":
      return <ScopeSheet clientId={sheet.clientId} renew={sheet.renew} />;
    case "wake":
      return <WakeSheet sheet={sheet} />;
    case "confirm":
      return <ConfirmSheet sheet={sheet} />;
    case "rewind":
      return <RewindSheet sheet={sheet} />;
    case "importSessions":
      return <ImportSessionsSheet sheet={sheet} />;
    case "installProvider":
      return <InstallProviderSheet machineId={sheet.machineId} agent={sheet.agent} />;
    case "providerProxy":
      return <ProviderProxySheet machineId={sheet.machineId} agent={sheet.agent} />;
    case "erase":
      return <EraseSheet />;
    case "archive":
      return <ArchiveSheet sheet={sheet} />;
    case "herOff":
      return <HerOffSheet sheet={sheet} />;
    case "needSignIn":
      return <NeedSignInSheet what={sheet.what} />;
    case "signIn":
      return <SignInSheet way={sheet.way} link={sheet.link} then={sheet.then} />;
    case "migrate":
      return <MigrateSheet sheet={sheet} />;
    case "share":
      if (status?.selfHosted && !canShare(sharing)) return <OfficialOnly what="share" />;
      return <ShareSheet machineId={sheet.machineId} sessionId={sheet.sessionId} title={sheet.title} />;
    case "usageLimits":
      return <UsageLimitsSheet />;
    case "shareAccept":
      return <AcceptShareSheet url={sheet.url} />;
    case "publish":
      if (status?.selfHosted && !published?.available) return <OfficialOnly what="publish" />;
      return <PublishSheet sessionId={sheet.sessionId} title={sheet.title} />;
  }
}

/** Signing in from the main window or Settings: the first run's pages, in a sheet; a toast once done, and the sheet it was for. */
function SignInSheet({ way, link, then }: { way: Way; link?: string; then?: "addDevice" }) {
  const st = useStore();
  const { t } = useTranslation("settings");
  return <SignInFlow way={way} link={link} close={() => st.set({ sheet: null })} done={(kind) => (st.set({ sheet: then ? { kind: then } : null }), st.show(kind === "official" ? t("account.signedInToast") : t("account.ownToast")))} />;
}
