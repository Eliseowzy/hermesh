import { officeFormat } from "../../../shared/office";
import { PdfContext, usePdfWorkspace } from "../PdfChat";
import { ReadingPanel, readingRoom } from "./preview/ReadingPanel";
import { ReadingContext, useReadingPlaces } from "./reading";
import { sideYieldFor, useSidebarYield } from "../layout";
import { OfficeChatProvider } from "../OfficeChat";
import { useNoticeTarget } from "../useNoticeTarget";
import { useCallback, useEffect, useMemo, useState } from "react";
import { RpcError, runningAgents } from "@hermesh/her-client";
import { useTranslation } from "react-i18next";
import type { Methods, Op } from "@hermesh/her-protocol";
import type { Machine } from "@hermesh/proto/local";
import type { Session } from "@hermesh/proto/session";
import { Mark } from "@hermesh/ui";
import { usePane } from "../split/pane";
import { errorText, useStore, type ProgressTaskRef } from "../store";
import type { SendOp } from "./Approval";
import { AssistantPanel } from "./AssistantPanel";
import { useConversation, useEnvironment, useKept, useWaiting } from "./connection";
import { carry, takeCarried } from "./carried";
import { HerContext, useHer, type Her, type HerSheet, type Panel } from "./context";
import { Conversation, putInComposer, showRun } from "./Conversation";
import { DeliveriesPanel } from "./Deliveries";
import { EnvPlace } from "./EnvPlace";
import { Progress } from "./Progress";
import { environments, envState, pickEnvironment, showEnvStatusPlace } from "./environments";
import { takeEntering, useEnvSwitching } from "./envSwitch";
import { RoutinesPanel } from "./RoutinesPanel";
import { AccountPage, AddChannelPage, ChannelsPage, PlacePage } from "./ChannelPages";
import { BrowserPage, ComputerUsePage, EnvironmentPage, ModelPage, ProviderPage, SearchPage, SkillPage, SkillsPage, StoragePage } from "./HerPages";
import { FirstRun, Setup } from "./Setup";
import { AccessSheet, ChromeSheet, ComputerSheet, HerDialog } from "./sheets";
import { TopBar } from "./TopBar";
import "./her.css";

// The Her entry (docs/her-server.md §9): a conversation with Her, the
// environment's one assistant the apps show for now, full width; its
// environments one at a time, chosen beside its name when there are several.
// The first run while Her runs nowhere. Connections to her are open only
// while this page shows.

/** The environment shown last. */
function rememberedEnv(): string | undefined {
  try {
    return localStorage.getItem("her-env") ?? undefined;
  } catch {
    return undefined;
  }
}

function rememberEnv(machine: string) {
  try {
    localStorage.setItem("her-env", machine);
  } catch {
    // A convenience: without storage the first environment shows.
  }
}

export default function HerPage() {
  const st = useStore();
  const envs = useMemo(() => environments(st.machines), [st.machines]);
  const wanted = st.selection.kind === "her" || st.selection.kind === "progress" ? st.selection.machine : undefined;
  // What was picked just now is shown as picked; what was only remembered gives way to a reached environment.
  const machine = pickEnvironment(envs, wanted ?? rememberedEnv(), wanted !== undefined);
  useEffect(() => {
    if (machine) rememberEnv(machine.machineId);
  }, [machine?.machineId]);
  const { set } = st;
  // Another environment: of the page shown, Her's conversation or what she sent out.
  const progress = st.selection.kind === "progress";
  const choose = useCallback((machineId: string) => set({ selection: { kind: progress ? "progress" : "her", machine: machineId } }), [set, progress]);
  if (!machine) return <FirstRun onDone={choose} />;
  return <Environment key={machine.machineId} machine={machine} envs={envs} choose={choose} />;
}

/**
 * A conversation of the owner's with Her besides her main one, opened from the task list (docs/her-conversations.md
 * §3.2): her page's chat, on that conversation, under the task's title.
 */
export function HerConversationPage({ session }: { session: Session }) {
  const st = useStore();
  const envs = useMemo(() => environments(st.machines), [st.machines]);
  const machine = st.machines.find((m) => m.machineId === session.machineId);
  const { set } = st;
  const choose = useCallback((machineId: string) => set({ selection: { kind: "her", machine: machineId } }), [set]);
  if (!machine) return <div className="ctool drag" />;
  return <Environment key={`${machine.machineId}/${session.sessionId}`} machine={machine} envs={envs} choose={choose} task={session} />;
}


function Environment({ machine, envs, choose: go, task }: { machine: Machine; envs: Machine[]; choose: (machineId: string) => void; task?: Session }) {
  const { t } = useTranslation("her");
  const st = useStore();
  const { show, set } = st;
  const env = useEnvironment(machine);
  const kept = useKept(machine.machineId);
  const allWaiting = useWaiting(machine);
  // A task's conversation is Her's once she has made it: until then nothing opens, and never her main one.
  const conversation = task ? task.providerSessionRef || "" : undefined;
  const mine = conversation ?? "";
  const waiting = useMemo(() => ({ ...allWaiting, list: allWaiting.list.filter((w) => w.conversation === mine) }), [allWaiting, mine]);
  const [panel, setPanel] = useState<Panel>(takeCarried);
  // To another environment: her page, open on its first view, stays open there, showing that one's.
  const choose = useCallback(
    (machineId: string) => {
      carry(machineId !== machine.machineId && panel?.kind === "settings" && !panel.page ? panel : null);
      go(machineId);
    },
    [go, machine.machineId, panel],
  );
  const [sheet, setSheet] = useState<HerSheet>(null);
  const [convProgress, setConvProgress] = useState<{ task?: ProgressTaskRef } | null>(null);
  const [greeted, setGreeted] = useState(false);
  const finishGreet = useCallback(() => setGreeted(true), []);
  // Come by ⇧⌘[ ⇧⌘]: the conversation comes in from that side.
  const [entering] = useState(takeEntering);
  const id = machine.machineId;
  // Until her answers, and while the machine is offline: Her and the conversation as this Mac keeps them.
  const bot = env.bots.find((b) => b.default) ?? (task ? undefined : kept?.bot);
  const live = useConversation(machine, conversation === "" ? undefined : bot, show, conversation);
  const conv = live.view || !kept?.view || task ? live : { ...live, view: kept.view, session: kept.session };
  // Her's sub-agents that wait and that work, for the Progress button on her page, while her conversation is followed here.
  const followed = live.rpc && !task ? live.view : null;
  const agentsWaiting = followed ? runningAgents(followed).filter((a) => (a.view.live?.approvals.length ?? 0) > 0).length : -1;
  const agentsRunning = followed ? runningAgents(followed).length - agentsWaiting : -1;
  useEffect(() => {
    if (!task) set({ herAgents: agentsWaiting < 0 ? null : { waits: agentsWaiting, running: agentsRunning } });
  }, [agentsWaiting, agentsRunning, set]);
  useEffect(() => () => void (!task && set({ herAgents: null })), [set]);
  // Delivered meanwhile: what waits is asked for again as Her changes.
  const refreshWaiting = waiting.refresh;
  const anyWaiting = waiting.list.length > 0;
  useEffect(() => {
    if (anyWaiting) refreshWaiting();
  }, [bot, anyWaiting, refreshWaiting, live.connectionId, live.view?.entries.length]);
  const rpc = env.rpc;
  const call = useCallback(
    <M extends keyof Methods & string>(method: M, params: Methods[M][0]): Promise<Methods[M][1]> =>
      rpc ? rpc.request(method, params) : Promise.reject(new Error(t("env.notConnected", { name: machine.machineName }))),
    [rpc, machine.machineName],
  );
  const run = useCallback(
    async (action: () => Promise<unknown>, done?: string) => {
      try {
        await action();
        if (done) show(done);
        return true;
      } catch (e) {
        show(errorText(e));
        return false;
      }
    },
    [show],
  );
  const openConsole = useCallback((page?: string) => {
    window.hermesh?.openHerConsole(id, page).catch((e: unknown) => show(errorText(e)));
  }, [id, show]);
  const openProgress = useCallback(
    (ref?: ProgressTaskRef) => {
      if (task) setConvProgress({ task: ref });
      else set({ selection: { kind: "progress", machine: id, ...(ref && { task: ref }) } });
    },
    [task, set, id],
  );
  const closeProgress = useCallback(() => {
    if (task) setConvProgress(null);
    else set({ selection: { kind: "her", machine: id } });
  }, [task, set, id]);
  // Her's conversation, as the page and the panels beside it act on it.
  const op: SendOp = useCallback(
    async (o: Op) => {
      if (!conv.rpc || !conv.session) {
        show(t("env.notConnected", { name: machine.machineName }));
        return false;
      }
      try {
        await conv.rpc.request("session/op", { session_id: conv.session, op: o });
        return true;
      } catch (e) {
        if ((o.type === "approval" || o.type === "agent_approval") && e instanceof RpcError && e.kind === "approval_not_pending") {
          return true;
        }
        show(errorText(e));
        return false;
      }
    },
    [conv.rpc, conv.session, machine.machineName, show],
  );
  const key = conversation ? `${id}#${conversation}` : id;
  const her = useMemo<Her>(
    () => ({ machine, conversation: conversation || undefined, source: task?.herSource, key, envs, choose, env, bot, panel, setPanel, sheet, setSheet, call, run, openConsole, openProgress, closeProgress }),
    [machine, conversation, task?.herSource, key, envs, choose, env, bot, panel, sheet, call, run, openConsole, openProgress, closeProgress],
  );
  // Progress (docs/her-team.md §15) is this page too: the same connections, so going from one to the other reads nothing again.
  const sel = st.selection;
  const progress = !!bot && (task ? !!convProgress : sel.kind === "progress");
  const progressTask = task ? convProgress?.task : sel.kind === "progress" ? sel.task : undefined;
  const shown = bot && !progress ? panel : null;
  const pdf = usePdfWorkspace(key, id, { session: conv.session ?? "", rpc: conv.rpc, visible: shown?.kind === "reading", show: () => setPanel({ kind: "reading" }) });
  // Files read beside the conversation (docs/her-reading.md §2): enlarged, or where the window has no room for both,
  // the file has the window; else the sidebar gives way where the three don't fit.
  const [max, setMax] = useState(false);
  const readingOpen = shown?.kind === "reading" || (shown?.kind === "files" && !!shown.preview && !!officeFormat(shown.preview.file.name));
  // In one of several panes, by the pane's own width; the window's sidebar is then no matter of this page.
  const pane = usePane();
  const narrow = pane.split ? !pane.roomy : st.width < readingRoom.conversation + readingRoom.least;
  useSidebarYield(st, sideYieldFor(st, readingOpen, max || narrow, readingRoom.conversation, readingRoom.panel), !pane.split);
  useEffect(() => {
    if (!readingOpen) setMax(false);
  }, [readingOpen]);
  const places = useReadingPlaces(call, id, bot?.id, bot?.reading_latest ?? 0);
  const chatVisible = !pane.away && !progress && !sheet && !st.sheet && !st.searching && !st.peek && !!conv.view;
  useNoticeTarget(chatVisible && bot ? (task ? `session:${task.sessionId}` : `her:${id}:${bot.id}`) : undefined);
  useEnvSwitching(envs, id, choose, !task && !progress && envs.length > 1);
  // Back to Her's page, from a page it opened.
  const home = () => setPanel({ kind: "settings" });
  return (
    <HerContext.Provider value={her}>
      <PdfContext.Provider value={pdf}>
      <OfficeChatProvider conv={conv} op={op} quote={text => putInComposer(key, text)}>
      <ReadingContext.Provider value={places}>
      <div className={`her ${shown ? "bgopen" : ""} ${readingOpen && (max || narrow) ? "reading-whole" : ""} ${entering ? `enter-${entering}` : ""}`}>
        <div className="scol">
          {progress ? (
            <Progress bot={bot} conv={conv} op={op} task={progressTask} />
          ) : (
            <>
              <TopBar view={conv.view} task={task} greet={!greeted} onGreetEnd={finishGreet} />
              {bot && conversation !== "" ? <Conversation visible={chatVisible} bot={bot} conv={conv} op={op} waiting={waiting.list} onWaiting={refreshWaiting} /> : <EnvStatus machine={machine} isTask={!!task} />}
            </>
          )}
        </div>
        {bot && shown?.kind === "settings" && (
          <AssistantPanel bot={bot} view={conv.view} files={{ rpc: conv.rpc, session: conv.session ?? "", bot: bot.id }} onClose={() => setPanel(null)} />
        )}
        {bot && shown?.kind === "routines" && (
          <RoutinesPanel
            bot={bot}
            view={conv.view}
            route={shown.route}
            onDraft={(text) => {
              setPanel(null);
              putInComposer(key, text);
            }}
            onShowBubble={(runId) => showRun(key, runId)}
            onBack={home}
            onClose={() => setPanel(null)}
          />
        )}
        {bot && shown?.kind === "reading" && <ReadingPanel bot={bot.id} max={max} takesPage={narrow} onMax={setMax} close={() => setPanel(null)} />}
        {bot && shown?.kind === "files" && <DeliveriesPanel max={max} takesPage={narrow} onMax={setMax} bot={bot} kept={kept?.deliveries ?? null} onBack={home} onClose={() => setPanel(null)} />}
        {bot && shown?.kind === "skills" && <SkillsPage onBack={home} onClose={() => setPanel(null)} />}
        {bot && shown?.kind === "skill" && <SkillPage key={shown.dir} dir={shown.dir} onBack={() => setPanel({ kind: "skills" })} onClose={() => setPanel(null)} />}
        {bot && shown?.kind === "search" && <SearchPage onBack={home} onClose={() => setPanel(null)} />}
        {bot && shown?.kind === "browser" && <BrowserPage onBack={home} onClose={() => setPanel(null)} />}
        {bot && shown?.kind === "computer" && <ComputerUsePage onBack={home} onClose={() => setPanel(null)} />}
        {bot && shown?.kind === "model" && <ModelPage view={conv.view} op={op} onBack={home} onClose={() => setPanel(null)} />}
        {bot && shown?.kind === "provider" && <ProviderPage key={shown.id} id={shown.id} onBack={() => setPanel({ kind: "model" })} onClose={() => setPanel(null)} />}
        {bot && shown?.kind === "environment" && <EnvironmentPage onBack={home} onClose={() => setPanel(null)} />}
        {bot && shown?.kind === "storage" && <StoragePage onBack={() => setPanel({ kind: "environment" })} onClose={() => setPanel(null)} />}
        {bot && shown?.kind === "channels" && <ChannelsPage onBack={home} onClose={() => setPanel(null)} />}
        {bot && shown?.kind === "channelAdd" && <AddChannelPage key={shown.channel} channel={shown.channel} onClose={() => setPanel(null)} />}
        {bot && shown?.kind === "channelAccount" && <AccountPage key={shown.id} id={shown.id} onClose={() => setPanel(null)} />}
        {bot && shown?.kind === "channelPlace" && <PlacePage key={shown.place} account={shown.account} placeKey={shown.place} onClose={() => setPanel(null)} />}
        {sheet?.kind === "access" && <AccessSheet bot={sheet.bot} onApproved={sheet.onApproved} />}
        {sheet?.kind === "chrome" && <ChromeSheet recommendFullSites={conv.view?.info.permission_mode === "bypass-permissions"} />}
        {sheet?.kind === "computer" && <ComputerSheet />}
        {sheet?.kind === "add" && <AddEnvironmentSheet />}
      </div>
      </ReadingContext.Provider>
      </OfficeChatProvider>
      </PdfContext.Provider>
    </HerContext.Provider>
  );
}

/** In place of the conversation while the environment has none to show: Her starting there, failing to, or the machine away. */
function EnvStatus({ machine, isTask }: { machine: Machine; isTask?: boolean }) {
  const { t } = useTranslation("her");
  const her = useHer();
  const state = envState(machine);
  const name = machine.machineName;
  const body = (() => {
    switch (state.kind) {
      case "offline":
        return (
          <div className="empty" role="status">
            <Mark size={40} variant="wait" />
            <b>{t("env.offline", { name })}</b>
            <span>{t("chat.unread", { name })}</span>
            {showEnvStatusPlace(her.envs, machine, isTask) && <EnvPlace below />}
          </div>
        );
      case "failed":
        return (
          <div className="empty" role="alert">
            <Mark size={40} variant="fail" />
            <b>{t("env.failed", { name })}</b>
            <span className="sel-text">{state.error}</span>
          </div>
        );
      case "starting":
        return (
          <div className="empty" role="status">
            <Mark size={40} variant="pulse" />
            <b>{t("env.starting", { name })}</b>
          </div>
        );
      default:
        return (
          <div className="empty">
            <span className="mini-spin" />
          </div>
        );
    }
  })();
  return <div className="dwrap">{body}</div>;
}

/** Another environment: the first run's choices, in a sheet. */
function AddEnvironmentSheet() {
  const { t } = useTranslation("her");
  const st = useStore();
  const her = useHer();
  const close = () => her.setSheet(null);
  return (
    <HerDialog label={t("setup.addTitle")} width={520} onClose={close}>
      <h3 id="sheet-title">{t("setup.addTitle")}</h3>
      <p className="sub">{t("setup.sub")}</p>
      <Setup
        onDone={(id) => {
          close();
          her.choose(id);
        }}
        onNewServer={() => {
          close();
          st.set({ sheet: { kind: "addMachine" } });
        }}
      />
      <div className="sheet-foot">
        <button className="btn" onClick={close}>
          {t("sheet.cancel")}
        </button>
      </div>
    </HerDialog>
  );
}
