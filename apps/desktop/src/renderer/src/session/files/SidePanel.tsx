import { officeFormat } from "../../../../shared/office.ts";
import { useEffect, useRef, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { fileView, pageTabTitle } from "@hermesh/her-client";
import type { Checkpoint } from "@hermesh/proto/session";
import { FileIcon, Icon } from "../../icons";
import { machineName } from "../../Sidebar";
import { sideYieldFor, useSidebarYield } from "../../layout";
import { PanelOwner, usePane } from "../../split/pane";
import { useStore } from "../../store";
import { ChangesBar, ChangesBody, useChangesState } from "./ChangesView";
import { FilesHomeContext, FilesRunContext, sizeText, type FilesHome } from "./files";
import { AttachmentBody, Card, fileError, Loading, PageBody, BinaryBody, preloadCodeView, TextBody, VersionBar } from "./FileView";
import { fileMenu } from "./open";
import { activate, closeTab, markOrRefreshTree, openChanges, openProject, refreshTab, refreshTree, setMax, setOpen, setPageTitle, setPreview, setTree, switchRun, usePanel, type Panel, type Tab } from "./panel";
import { usePanelWidth } from "./panelWidth";
import { Tree } from "./Tree";

// The side panel (docs/session-files.md §3.4): the session's right, as tabs, each of a kind. A files
// tab is a file with the folder's tree beside it, shown or not (with no file, the tree alone: 项目文件);
// a page tab is a .html running. The strip: the tabs, ＋ for a new one, ⤢ to take the window, and the
// panel's toggle at its right end to put it away. Under it, the tab's own bar; at its foot, the version
// bar of a reply's file. The toolbar's button shows it while closed.

/** What the conversation keeps beside the panel at least. */
const conversationRoom = () => 320;
/** The panel's own least width as it opens (files.css): the sidebar gives way where the three would not fit. */
const panelOpening = 420;

const isPageTab = (x: Tab) => x.kind === "page" || (x.kind === "attachment" && fileView(x.file.path) === "page");
const tabLabel = (x: Tab, treeLabel: string, changesLabel: string, sideLabel: string) =>
  x.kind === "changes" ? changesLabel : x.kind === "side" ? sideLabel : !x.file.path ? treeLabel : isPageTab(x) ? pageTabTitle(x.name, x.pageTitle) : x.name;

export function SidePanel({
  home,
  running,
  ready = true,
  checkpoints,
  changesOnly = false,
  side,
}: {
  home: FilesHome;
  running: boolean;
  ready?: boolean;
  checkpoints?: readonly Checkpoint[];
  /** Only the session's changes: someone observing another's session can't browse its files (docs/collaboration.md §3.2). */
  changesOnly?: boolean;
  /** The session's side chat (docs/side-chat.md), where it can have one. */
  side?: { open: () => void; asked: number; unread: boolean; page: ReactNode };
}) {
  const { t } = useTranslation("session");
  const p = usePanel(home.session);
  const tab = p.tabs.find((x) => x.key === p.active) ?? null;
  const pane = usePane();
  const { panel, width, resizing, style, grip } = usePanelWidth("hermesh.filePanelWidth", () => (pane.split ? pane.room : conversationRoom()));
  const add = useRef<HTMLButtonElement>(null);
  const wasRunning = useRef(running);
  const st = useStore();
  // Enlarged, the window holds the panel alone; beside the conversation, the sidebar gives way where all three can't fit.
  useSidebarYield(st, sideYieldFor(st, p.open, p.max, conversationRoom(), panelOpening), !pane.split);

  // The folder read again when a turn ends, and when the window comes back (deferred while hidden or while a cold remote tunnel opens).
  useEffect(() => {
    const ended = wasRunning.current && !running;
    wasRunning.current = running;
    if (!ended) return;
    if (ready) {
      markOrRefreshTree(p);
      const chg = p.tabs.find((x) => x.kind === "changes");
      if (chg && p.open) refreshTab(p, chg);
    } else if (p.dirs.size > 0) p.staleTree = true;
  }, [running, ready, p]);
  useEffect(() => {
    if (ready && p.open && p.staleTree) {
      markOrRefreshTree(p);
    }
  }, [ready, p.open, p]);
  useEffect(() => {
    const back = () => {
      if (ready) markOrRefreshTree(p);
      else if (p.dirs.size > 0) p.staleTree = true;
    };
    window.addEventListener("focus", back);
    return () => window.removeEventListener("focus", back);
  }, [p, ready]);
  useEffect(() => {
    if (p.open) preloadCodeView();
  }, [p.open]);

  if (!p.open && p.tabs.length === 0) return null;
  // A new tab, of a kind there is one of: 改动, 项目文件 or 旁聊. One that is open is not offered again, as if there could be a second.
  const kinds = [
    !p.tabs.some((x) => x.kind === "changes") && { id: "changes", label: t("files.changes") },
    !p.tabs.some((x) => x.kind === "files" && !x.file.path) && { id: "files", label: t("files.tree") },
    side && !p.tabs.some((x) => x.kind === "side") && { id: "side", label: side.asked > 0 ? t("side.titleAsked", { count: side.asked }) : t("side.title"), accelerator: "CmdOrCtrl+;" },
  ].filter((x) => !!x);
  const newTab = async () => {
    const r = add.current?.getBoundingClientRect();
    const id = await window.hermesh?.popupMenu(
      kinds,
      r ? { x: Math.round(r.left), y: Math.round(r.bottom + 4) } : undefined,
    );
    if (id === "changes") openChanges(p);
    else if (id === "files") openProject(p);
    else if (id === "side") side?.open();
  };
  const baseStyle = style(p.max);
  return (
    <aside
      ref={panel}
      className={`sfp ${p.max ? "max" : width !== null ? "sized" : ""} ${resizing ? "resizing" : ""}`}
      style={p.open ? baseStyle : { ...baseStyle, display: "none" }}
      hidden={!p.open}
      aria-hidden={!p.open || undefined}
      aria-label={t("panel.title")}
      data-testid="side-panel"
    >
      <div className="sfp-strip drag">
        <PanelOwner session={p.session} />
        <div className="sfp-tabs" role="tablist">
          {p.tabs.map((x) => {
            const label = tabLabel(x, t("files.tree"), t("files.changes"), t("side.title"));
            return (
              <div
                key={x.key}
                role="tab"
                aria-selected={x === tab}
                className={`sfp-tab no-drag ${x === tab ? "on" : ""}`}
                title={x.file.path || label}
                data-path={x.file.path}
                data-kind={x.kind}
                onClick={() => activate(p, x.key)}
              >
                {x.kind === "changes" ? (
                  <Icon name="diff" className="chg-tab-ic" />
                ) : x.kind === "side" ? (
                  <Icon name="chat" />
                ) : x.file.path ? (
                  <FileIcon name={isPageTab(x) ? "page.html" : x.name || x.file.path} />
                ) : (
                  <Icon name="tree" />
                )}
                <span className="sfp-tab-t">{label}</span>
                {x.kind === "side" && x !== tab && side?.unread && <span className="dot-u" role="img" aria-label={t("side.unread")} data-testid="side-unread" />}
                <button
                  className="sfp-tab-x"
                  aria-label={t("files.closeTab", { name: label })}
                  title={t("files.closeTab", { name: label })}
                  onClick={(e) => {
                    e.stopPropagation();
                    closeTab(p, x.key);
                  }}
                >
                  <Icon name="x" />
                </button>
              </div>
            );
          })}
        </div>
        {!changesOnly && kinds.length > 0 && (
          <button ref={add} className="tb sfp-add" aria-label={t("panel.newTab")} title={t("panel.newTab")} onClick={() => void newTab()} data-testid="side-panel-new">
            <Icon name="plus" />
          </button>
        )}
        <span className="sfp-fill" />
        <button className="tb" aria-label={p.max ? t("files.restore") : t("files.maximize")} title={p.max ? t("files.restore") : t("files.maximize")} onClick={() => setMax(p, !p.max)}>
          <Icon name={p.max ? "shrink" : "expand"} />
        </button>
        <button
          className="tb on"
          title={t("page.hidePanel")}
          aria-label={t("panel.title")}
          aria-pressed
          data-testid={p.open ? "toolbar-panel-btn" : undefined}
          onClick={() => setOpen(p, false)}
        >
          <Icon name="panelRight" />
        </button>
      </div>
      {tab?.kind === "changes" ? (
        <FilesHomeContext.Provider value={home}>
          <ChangesPane home={home} p={p} tab={tab} checkpoints={checkpoints} />
        </FilesHomeContext.Provider>
      ) : tab?.kind === "side" ? (
        p.open && side?.page
      ) : (
        <>
          {tab && <Bar home={home} p={p} tab={tab} />}
          <FilesHomeContext.Provider value={home}>
            <FilesRunContext.Provider value={tab?.file.run ?? ""}>
              <div className="sfp-body">{tab && <Body home={home} p={p} tab={tab} />}</div>
            </FilesRunContext.Provider>
          </FilesHomeContext.Provider>
          {tab?.file.path && tab.kind !== "attachment" && tab.read && "res" in tab.read && (
            <VersionBar res={tab.read.res} run={tab.file.run} turnRun={tab.replyRun} onRun={(run) => switchRun(p, tab, run)} />
          )}
        </>
      )}
      {!p.max && <div className="sfp-grip" role="separator" aria-orientation="vertical" aria-label={t("files.resize")} tabIndex={0} {...grip} />}
    </aside>
  );
}

function ChangesPane({
  home,
  p,
  tab,
  checkpoints,
}: {
  home: FilesHome;
  p: Panel;
  tab: Tab;
  checkpoints?: readonly Checkpoint[];
}) {
  const state = useChangesState(home, tab, checkpoints);
  return (
    <>
      <ChangesBar home={home} p={p} tab={tab} state={state} />
      <div className="sfp-body">
        <ChangesBody home={home} p={p} tab={tab} state={state} />
      </div>
    </>
  );
}

/** The tab's own bar: what it is, and its tools. */
function Bar({ home, p, tab }: { home: FilesHome; p: Panel; tab: Tab }) {
  const { t } = useTranslation("session");
  const st = useStore();
  const path = tab.file.path;
  const folder = p.dirs.get("")?.list?.folder ?? "";
  if (!path) {
    return (
      <div className="sfp-bar">
        <span className="sfp-path" title={folder}><span dir="ltr">{folder}</span></span>
        <button className="tb" aria-label={t("files.refresh")} title={t("files.refresh")} onClick={() => refreshTree(p)}>
          <Icon name="retry" />
        </button>
      </div>
    );
  }
  const view = fileView(path);
  if (tab.kind === "attachment") {
    return (
      <div className="sfp-bar">
        <span className="sfp-path" data-testid="attachment-bar">
          <span dir="ltr">{t("files.attachment", { size: sizeText(tab.size ?? 0n) })}</span>
        </span>
        {view === "page" && (
          <button className="tb" aria-label={t("files.openBrowser")} title={t("files.openBrowser")} onClick={() => void window.hermesh?.openSessionPageInBrowser(tab.file)}>
            <Icon name="web" />
          </button>
        )}
        <button
          className="tb"
          aria-label={t("files.more")}
          title={t("files.more")}
          onClick={async () => {
            const id = await window.hermesh?.popupMenu([{ id: "save", label: t("files.save") }]);
            if (id === "save") void window.hermesh?.saveSessionFile(tab.file, tab.name).then(() => st.show(t("files.saved")));
          }}
        >
          <Icon name="more" />
        </button>
      </div>
    );
  }
  // Cut at the start when it is long: the file's name is what matters.
  const where = (
    <span dir="ltr">
      {path.slice(0, path.lastIndexOf("/") + 1)}
      <b>{tab.name}</b>
    </span>
  );
  const refresh = (
    <button className="tb" aria-label={t("files.refresh")} title={t("files.refresh")} disabled={tab.read === null} onClick={() => refreshTab(p, tab)}>
      <Icon name="retry" />
    </button>
  );
  const more = (
    <button className="tb" aria-label={t("files.more")} title={t("files.more")} onClick={() => void fileMenu(st, home, tab.file, tab.read && "res" in tab.read ? tab.read.res.folder : "", { line: tab.target?.line })}>
      <Icon name="more" />
    </button>
  );
  if (tab.kind === "page") {
    return (
      <div className="sfp-bar">
        <span className="sfp-addr" title={path}>{where}</span>
        {refresh}
        <button className="tb" aria-label={t("files.openBrowser")} title={t("files.openBrowser")} onClick={() => void window.hermesh?.openSessionPageInBrowser(tab.file)}>
          <Icon name="web" />
        </button>
        {more}
      </div>
    );
  }
  return (
    <div className="sfp-bar">
      <span className="sfp-path" title={path}>{where}</span>
      {refresh}
      {(view === "markdown" || view === "svg") && (
        <button className={`tb ${tab.preview ? "" : "on"}`} aria-label={t("files.source")} title={tab.preview ? t("files.source") : t("files.preview")} aria-pressed={!tab.preview} onClick={() => setPreview(p, tab, !tab.preview)}>
          <Icon name="code" />
        </button>
      )}
      {!home.shared && (
        <button className={`tb ${tab.tree ? "on" : ""}`} aria-label={t("files.toggleTree")} title={t("files.toggleTree")} aria-pressed={tab.tree} onClick={() => setTree(p, tab, !tab.tree)}>
          <Icon name="tree" />
        </button>
      )}
      {more}
    </div>
  );
}

/** The tab: 项目文件's tree; a file, the tree beside it if shown; a page running. */
function Body({ home, p, tab }: { home: FilesHome; p: Panel; tab: Tab }) {
  const onTitle = (title: string) => setPageTitle(p, tab, title);
  if (!tab.file.path) return <Tree p={p} activePath={null} wide />;
  if (tab.kind === "attachment") return <AttachmentBody key={tab.key} file={tab.file} open={p.open} onTitle={onTitle} />;
  if (tab.kind === "page") return <FileBody home={home} tab={tab} open={p.open} onTitle={onTitle} />;
  return (
    <>
      <div className="sfp-main">
        <FileBody home={home} tab={tab} open={p.open} onTitle={onTitle} />
      </div>
      {tab.tree && <Tree p={p} activePath={tab.file.path} />}
    </>
  );
}

/** The open file: its code, what it looks like (Markdown, SVG, a picture, a PDF, a page), or why it is not shown. */
function FileBody({ home, tab, open, onTitle }: { home: FilesHome; tab: Tab; open: boolean; onTitle?: (title: string) => void }) {
  const st = useStore();
  if (!tab.read) return <Loading />;
  if ("error" in tab.read) return <Card name={tab.name} text={fileError(tab.read.error, machineName(st, home.machine), home)} />;
  const view = fileView(tab.file.path);
  if (officeFormat(tab.name) || view === "pdf") return <BinaryBody key={`${tab.file.run}\0${tab.file.path}\0${tab.reload}`} file={tab.file} name={tab.name} />;
  if (view === "page") return <PageBody key={tab.reload} file={tab.file} open={open} onTitle={onTitle} />;
  return (
    <div className="sfp-file" key={`${tab.file.run}\0${tab.file.path}\0${tab.reload}\0${tab.target?.seq ?? 0}`}>
      <TextBody res={tab.read.res} file={tab.file} name={tab.name} line={tab.target?.line} endLine={tab.target?.endLine} source={!tab.preview} />
    </div>
  );
}
