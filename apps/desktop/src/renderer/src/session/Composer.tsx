import { memo, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type CSSProperties, type KeyboardEvent, type ReactNode, type Ref, type RefObject } from "react";
import { createPortal } from "react-dom";
import { Trans, useTranslation } from "react-i18next";
import { RuntimeMode } from "@hermesh/proto/identity";
import type { Machine, Project } from "@hermesh/proto/local";
import type { AttachmentRef, ModelSelection, ProviderInstance } from "@hermesh/proto/session";
import {
  ORDERED_RUNTIME_MODES,
  SCRATCH_PROJECT,
  findModels,
  findProviderInstance,
  isRuntimeModeAllowed,
  providerUnusable,
  reasoningOf,
  selectModel,
  selectionTitle,
  withReasoning,
  type GroupBranch,
  type Reasoning,
} from "@hermesh/core";
import { AgentLogo } from "@hermesh/ui";
import { i18n } from "../../../shared/i18n";
import { sessions as sessionApi } from "../api";
import { EnvironmentBadge, Icon } from "../icons";
import { ProjectMark } from "../ProjectMark";
import { MenuButton, menuKeys } from "../her/menus";
import { Tile, useFileDrop } from "../her/Composer";
import { ComposerInput } from "../her/ComposerInput";
import { PASTE_TEXT_MAX, PASTED_NAME, pastedFiles, pastedText, withPasted } from "../her/attachments";
import { attachmentSnapshot, attachmentUrl, isImageAttachment, loadAttachmentBlob, subscribeAttachments } from "./attachments";
import { openAttachmentLightbox } from "./files/ImageLightbox";
import { usePane, usePaneActive } from "../split/pane";
import { otherProvidersPreview, resolveActiveProvider, showAgentSwitcher, stepAgentOptionIndex } from "./modelPicker";
import "../her/her.css";

// The composer (docs/thread-composer.md §16, §17), a new session's and a
// session's: Her's box, with what the session runs with inside it (＋ for
// files and the permission mode, the model, how hard it thinks); over a new
// session's box where it works and on which branch.

/** The words of the files of pasted words attached since the app started, by their blob: what puts one back into the box. */
const pastedWords = new Map<string, string>();

/** Words pasted too long for the box, as a file of them (as Her's box does), remembered by the blob it will be. */
async function pastedFile(text: string): Promise<File> {
  const bytes = new TextEncoder().encode(text);
  const sum = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
  pastedWords.set(Array.from(sum, (b) => b.toString(16).padStart(2, "0")).join(""), text);
  return new File([bytes], PASTED_NAME, { type: "text/plain" });
}

/** Memoized hidden file input so React 19's `updateInput` does not mutate its attributes on unrelated composer re-renders. */
const HiddenFileInput = memo(function HiddenFileInput({
  ref,
  onFiles,
}: {
  ref: Ref<HTMLInputElement>;
  onFiles: RefObject<(files: File[]) => void>;
}) {
  return <input ref={ref} type="file" multiple hidden onChange={(e) => (e.target.files && onFiles.current([...e.target.files]), (e.target.value = ""))} />;
});

/**
 * The box (docs/thread-composer.md §17): the text, growing with what is written, over a row that holds ＋, the model
 * and how hard it thinks, Stop and Send. It is always both: it does not fold to one line while empty.
 */
export function ThreadComposer({ value, onChange, onSend, onSteer, onQueue, onStop, running, liveSteer = false, waitingInput = false, sending, placeholder, attachments, onAttach, onRemove, offline, blocked = false, mode, maxCeiling, onMode, model, quoted, sendsAlone = false, modeNote, submitText, note, side = false }: {
  value: string;
  onChange: (v: string) => void;
  onSend: () => void;
  onSteer?: () => void;
  onQueue?: () => void;
  onStop?: () => void;
  running: boolean;
  /** Running turn supports steering directly, with Queue available in the Send menu. */
  liveSteer?: boolean;
  /** Session is paused on a question or plan; Enter sends immediately while Queue remains available. */
  waitingInput?: boolean;
  sending: boolean;
  placeholder: string;
  attachments: AttachmentRef[];
  /** Files picked from ＋, pasted into the box or dropped on the window. */
  onAttach: (files: File[]) => void;
  onRemove: (sha: string) => void;
  /** The machine is offline: Send queues it. */
  offline: boolean;
  /** Nothing can be sent there (its Hermesh needs an update). */
  blocked?: boolean;
  /** The permission mode, chosen from ＋. */
  mode?: RuntimeMode;
  maxCeiling?: RuntimeMode;
  onMode?: (m: RuntimeMode) => void;
  /** The model and how hard it thinks (ModelButtons). */
  model: ReactNode;
  /** What the message replies to or marks (docs/message-select-reply.md §4), above the text: QuotesTray. */
  quoted?: ReactNode;
  /** Marks are a message by themselves: Send with no words. */
  sendsAlone?: boolean;
  /** Set for a collaborator: the modes are shown, none can be picked, and this says why (docs/collaboration-collaborator.md §3.3). */
  modeNote?: string;
  /** The send button in words instead of the arrow: Submit for a message that waits for the owner, Save while one is edited. */
  submitText?: string;
  /** A line in the bar beside Send, such as who the message waits for. */
  note?: string;
  /** A side chat's (docs/side-chat.md): it has no permission mode to choose, and what is typed or dropped elsewhere in the window goes to the conversation's box. */
  side?: boolean;
}) {
  const { t } = useTranslation("thread");
  const area = useRef<HTMLDivElement>(null);
  const file = useRef<HTMLInputElement>(null);
  const attachRef = useRef(onAttach);
  attachRef.current = onAttach;
  const urls = useSyncExternalStore(subscribeAttachments, attachmentSnapshot);
  useEffect(() => {
    for (const a of attachments) {
      if (isImageAttachment(a) && urls[a.blobSha256] === undefined) {
        void loadAttachmentBlob(a, (sha256) => sessionApi.downloadBlob({ blobSha256: sha256 }));
      }
    }
  }, [attachments.map((a) => a.blobSha256).join("\0")]);
  const ready = !sending && !blocked && (value.trim() !== "" || attachments.length > 0 || sendsAlone);
  const shellShortcut = !side && /^[\t ]*!(?!\[)/.test(value);
  const isMac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);
  const steerKeys = isMac ? "⌘↩" : "Ctrl+Enter";
  const queueKeys = isMac ? "⌥↩" : "Alt+Enter";
  // Files dragged anywhere over the window come here, as to Her's box.
  const dropping = useFileDrop((files) => (onAttach(files), area.current?.focus()), side ? ".side-chat" : undefined);
  // Typing anywhere on the page (not in another field, no shortcut) goes into the box, of the current pane while split.
  const { root } = usePane();
  const active = usePaneActive();
  useEffect(() => {
    const type = (e: globalThis.KeyboardEvent) => {
      if (!active.current || side) return;
      const el = document.activeElement;
      if (e.metaKey || e.ctrlKey || e.altKey || e.key.length !== 1 || e.isComposing) return;
      if (/^[1-9]$/.test(e.key) && (root.current ?? document).querySelector('[data-testid="pending-question-banner"]')) return;
      if (el && el !== document.body && (el.closest("input,textarea,select,[contenteditable],[role=menu],[role=dialog]") || el.matches("input,textarea"))) return;
      area.current?.focus();
    };
    window.addEventListener("keydown", type, true);
    return () => window.removeEventListener("keydown", type, true);
  }, [active, root, side]);
  const sendLabel = offline
    ? t("composer.queueOffline")
    : running && !waitingInput && !shellShortcut
      ? (liveSteer ? t("composer.steer") : t("composer.queue"))
      : t("composer.send");
  const alternateSend = liveSteer ? onQueue : onSteer;
  const canAltSend = ready && !offline && !shellShortcut && running && !waitingInput && Boolean(alternateSend);
  const sendTitle = canAltSend
    ? (liveSteer ? t("composer.sendSteerTitle", { keys: queueKeys }) : t("composer.sendQueueTitle", { keys: steerKeys }))
    : sendLabel;
  const [sendMenuAt, setSendMenuAt] = useState<{ x: number; y: number } | null>(null);
  const sendBtn = useRef<HTMLButtonElement>(null);
  const sendMenu = useRef<HTMLDivElement>(null);
  const holdTimer = useRef<number | null>(null);
  const heldOpen = useRef(false);
  const cancelHold = () => {
    if (holdTimer.current !== null) window.clearTimeout(holdTimer.current);
    holdTimer.current = null;
  };
  const openSendMenu = () => {
    const r = sendBtn.current?.getBoundingClientRect();
    if (!r || !canAltSend) return;
    setSendMenuAt({ x: innerWidth - r.right, y: innerHeight - r.top + 6 });
  };
  useEffect(() => {
    if (!canAltSend) setSendMenuAt(null);
    return cancelHold;
  }, [canAltSend]);
  useLayoutEffect(() => {
    if (!sendMenuAt || !sendMenu.current) return;
    const m = sendMenu.current;
    const r = m.getBoundingClientRect();
    if (r.left < 8) m.style.right = `${Math.max(8, innerWidth - 8 - r.width)}px`;
    m.focus();
  }, [sendMenuAt]);
  useEffect(() => {
    if (!sendMenuAt) return;
    const closeSendMenu = () => setSendMenuAt(null);
    const outside = (e: PointerEvent) => ![sendBtn, sendMenu].some((r) => r.current?.contains(e.target as Node)) && closeSendMenu();
    document.addEventListener("pointerdown", outside);
    window.addEventListener("blur", closeSendMenu);
    return () => {
      document.removeEventListener("pointerdown", outside);
      window.removeEventListener("blur", closeSendMenu);
    };
  }, [sendMenuAt]);
  const plus = side ? (
    <button type="button" className="cmp-plus" title={t("composer.attach")} aria-label={t("composer.attach")} onClick={() => file.current?.click()}>
      <Icon name="plus" />
    </button>
  ) : (
    <MenuButton
      className="cmp-plus"
      title={t("composer.attach")}
      label={<Icon name="plus" />}
    >
      {(close) => (
        <div className="th-modes" data-testid="composer-plus-menu">
          <Item icon={<Icon name="doc" />} label={t("composer.addAttachment")} testId="composer-attach" onClick={() => (close(), file.current?.click())} />
          <div className="msep" role="separator" />
          <div className="mgh">{t("mode.title")}</div>
          {ORDERED_RUNTIME_MODES.map((m) => {
            const allowed = isRuntimeModeAllowed(m, maxCeiling ?? RuntimeMode.UNSPECIFIED);
            return (
              <Item
                key={m}
                checked={mode === m}
                label={t(`mode.${modeKey(m)}`)}
                desc={allowed ? t(`mode.${modeKey(m)}Hint`) : t("mode.ceilingMachine")}
                disabled={!allowed || modeNote !== undefined}
                testId={`runtime-mode-${m}`}
                onClick={() => (close(), onMode?.(m))}
              />
            );
          })}
          {modeNote && <div className="mfoot" data-testid="composer-mode-note">{modeNote}</div>}
        </div>
      )}
    </MenuButton>
  );
  return (
    <div
      className={`cmp th-cmp ${dropping ? "dropping" : ""} ${shellShortcut ? "shell-mode" : ""} ${blocked ? "locked" : ""}`}
      data-testid={side ? "side-composer" : "thread-composer"}
      onMouseDown={(e) => e.target instanceof HTMLElement && e.target.matches(".cmp,.cmp-row,.cmp-att,.th-bar") && (e.preventDefault(), area.current?.focus())}
      // A screenshot, a picture or files copied in Finder are attached, as from ＋; words paste as words, and words
      // too long for the box as a file of them (as Her's).
      onPasteCapture={(e) => {
        const files = pastedFiles(e.clipboardData);
        const long = files.length ? null : pastedText(e.clipboardData.getData("text/plain"));
        if (!files.length && long?.kind !== "text") return;
        e.preventDefault();
        e.stopPropagation();
        if (long?.kind === "text") void pastedFile(long.text).then((f) => onAttach([f]));
        else onAttach(files);
      }}
    >
      {dropping && (
        <div className="cmp-drop" aria-hidden="true">
          <b>{t("composer.dropTitle")}</b>
          <span className="cmp-drop-hint">{t("composer.dropHint")}</span>
        </div>
      )}
      <HiddenFileInput ref={file} onFiles={attachRef} />
      {quoted}
      {attachments.length > 0 && (
        <div className="cmp-att">
          {attachments.map((a) => {
            const src = attachmentUrl(a);
            // Only pictures already here: nothing in the composer is read from a machine.
            const pictures = attachments.filter((x) => attachmentUrl(x));
            // A file of pasted words: a click puts it back into the box while it is short enough.
            const words = pastedWords.get(a.blobSha256);
            const asText = words !== undefined && words.length <= PASTE_TEXT_MAX;
            return (
              <Tile
                key={a.blobSha256}
                name={a.name}
                src={src}
                meta={words !== undefined ? t(asText ? "composer.pastedAsText" : "composer.pasted", { ns: "her", n: words.length.toLocaleString() }) : undefined}
                label={asText ? t("composer.asText", { ns: "her" }) : undefined}
                onOpen={src ? () => openAttachmentLightbox("", "", pictures, pictures.indexOf(a)) : asText ? () => (onRemove(a.blobSha256), onChange(withPasted(value, words)), area.current?.focus()) : undefined}
                onRemove={() => onRemove(a.blobSha256)}
              />
            );
          })}
        </div>
      )}
      <div className="cmp-row">
        <ComposerInput
          ref={area}
          value={value}
          placeholder={placeholder}
          label={placeholder}
          testId={side ? "side-composer-input" : "thread-composer-input"}
          onChange={onChange}
          onKeyDown={(e) => {
            if (e.key !== "Enter" || e.shiftKey || e.nativeEvent.isComposing) return;
            if ((e.metaKey || e.ctrlKey) && !e.altKey) {
              e.preventDefault();
              if (!ready) return;
              if (running && !shellShortcut && !offline && onSteer) onSteer();
              else onSend();
              return;
            }
            if (e.altKey && !e.metaKey && !e.ctrlKey) {
              e.preventDefault();
              if (!ready) return;
              if ((running || waitingInput) && !shellShortcut && !offline && onQueue) onQueue();
              else onSend();
              return;
            }
            if (e.metaKey || e.ctrlKey || e.altKey) return;
            e.preventDefault();
            if (ready) onSend();
          }}
        />
      </div>
      <div className="th-bar" data-testid="composer-bar">
        {plus}
        {model}
        {shellShortcut && (
          <span className="cmp-shell-pill" data-testid="composer-shell-badge" title={t("composer.shellHint")}>
            <Icon name="terminal" />
            <span>{t("composer.shellBadge")}</span>
          </span>
        )}
        <span className="th-grow" />
        {note && <span className="cmp-note" data-testid="composer-note">{note}</span>}
        {running && onStop && (
          <button className="th-stop" title={t("composer.stop")} aria-label={t("composer.stop")} data-testid={side ? "side-stop" : "composer-stop-btn"} onClick={onStop}>
            <Icon name="stop" />
          </button>
        )}
        <button
          ref={sendBtn}
          type="button"
          className={submitText ? "send txt" : "send"}
          disabled={!ready}
          title={sendTitle}
          aria-label={sendLabel}
          aria-haspopup={canAltSend ? "menu" : undefined}
          aria-expanded={canAltSend ? !!sendMenuAt : undefined}
          data-testid={side ? "side-submit" : "composer-submit-btn"}
          onPointerDown={(e) => {
            if (e.button !== 0) return;
            heldOpen.current = false;
            if (!canAltSend || sendMenuAt) return;
            cancelHold();
            holdTimer.current = window.setTimeout(() => {
              holdTimer.current = null;
              heldOpen.current = true;
              openSendMenu();
            }, 280);
          }}
          onPointerUp={cancelHold}
          onPointerLeave={cancelHold}
          onPointerCancel={cancelHold}
          onKeyDown={(e) => {
            if (!canAltSend || (e.key !== "ContextMenu" && !(e.shiftKey && e.key === "F10"))) return;
            e.preventDefault();
            openSendMenu();
          }}
          onContextMenu={(e) => {
            if (!canAltSend) return;
            e.preventDefault();
            openSendMenu();
          }}
          onClick={(e) => {
            if (e.detail > 0 && heldOpen.current) {
              heldOpen.current = false;
              return;
            }
            if (sendMenuAt) {
              setSendMenuAt(null);
              return;
            }
            onSend();
          }}
        >
          {submitText ?? <Icon name="arrowUp" />}
        </button>
        {canAltSend && sendMenuAt &&
          createPortal(
            <div
              className="vmenu her-menu"
              role="menu"
              aria-label={sendLabel}
              data-testid="composer-send-menu"
              tabIndex={-1}
              ref={sendMenu}
              style={{ right: sendMenuAt.x, bottom: sendMenuAt.y, maxHeight: innerHeight - sendMenuAt.y - 8 }}
              onKeyDown={(e) => menuKeys(e, sendMenu.current, () => (setSendMenuAt(null), sendBtn.current?.focus()))}
            >
              <Item
                icon={<Icon name={liveSteer ? "arrowUp" : "clock"} />}
                label={t(liveSteer ? "composer.steerThisTurn" : "composer.queueNext")}
                value="↩"
                testId={liveSteer ? "composer-send-steer" : "composer-send-queue"}
                onClick={() => (setSendMenuAt(null), onSend())}
              />
              <Item
                icon={<Icon name={liveSteer ? "clock" : "bolt"} />}
                label={t(liveSteer ? "composer.queueNext" : "composer.steerNow")}
                value={liveSteer ? queueKeys : steerKeys}
                testId={liveSteer ? "composer-send-queue" : "composer-send-steer"}
                onClick={() => (setSendMenuAt(null), alternateSend?.())}
              />
            </div>,
            document.body,
          )}
      </div>
    </div>
  );
}

/** A menu row: a check, its words (and a line under them), a value at its right. */
function Item({ checked, label, desc, value, title, disabled, testId, icon, onClick }: {
  checked?: boolean;
  label: ReactNode;
  desc?: string;
  value?: ReactNode;
  title?: string;
  disabled?: boolean;
  testId?: string;
  icon?: ReactNode;
  onClick: () => void;
}) {
  return (
    <button
      className="mi"
      role={checked === undefined ? "menuitem" : "menuitemradio"}
      aria-checked={checked}
      title={title}
      tabIndex={-1}
      disabled={disabled}
      data-testid={testId}
      onMouseMove={(e) => e.currentTarget.focus()}
      onClick={onClick}
    >
      {checked !== undefined && <span className="ck">{checked && <Icon name="check" className="sm" />}</span>}
      {icon}
      {desc ? (
        <span className="two">
          {label}
          <span>{desc}</span>
        </span>
      ) : (
        <span>{label}</span>
      )}
      {value !== undefined && <span className="val">{value}</span>}
    </button>
  );
}

/** The thinking level's name: ours for the levels we know, else the provider's. */
function levelTitle(id: string, label: string): string {
  return i18n.t(`thread:picker.level.${id}`, { defaultValue: label });
}

export interface Choice {
  machineId: string;
  projectId: string;
  worktree: boolean;
  sel: ModelSelection;
  mode: RuntimeMode;
  plan: boolean;
}

type Pickers = {
  machines: Machine[];
  projects: Project[];
  /** The machine is offline: its projects (and models) are those last read there. */
  projectsStale?: boolean;
  choice: Choice;
  onMachine: (id: string) => void;
  onProject: (id: string) => void;
  onAddProject: () => void;
  /** Agents keeping conversations of their own that the project's folder has: importing them (docs/session-import.md). */
  importFrom?: { count: number; open: () => void };
};

/** A new session's question: the pickers, and under them what happens once it is sent (`after`, kept out of the layout). */
type LaunchAskProps = Pickers & { after?: ReactNode; /** Who it goes to, above the question (Presence.tsx). */ top?: ReactNode; /** The question rises into place: the owner just switched to the agent. */ rise?: boolean };

/** Environment picker menu shown under the new-session headline (shared by LaunchAsk and empty-state prompts). */
export function MachinePicker({
  machines,
  machineId,
  rise,
  onMachine,
}: {
  machines: Machine[];
  machineId: string;
  rise?: boolean;
  onMachine: (id: string) => void;
}) {
  const { t } = useTranslation("thread");
  const machine = machines.find((m) => m.machineId === machineId);
  const machineName = machine?.machineName ?? machineId;
  if (machines.length === 0) return null;
  return (
    <MenuButton
      className={`th-on ${rise ? "pr-rise" : ""}`}
      below
      title={t("launch.environment")}
      label={
        <>
          <EnvironmentBadge machine={machine} size="sm" />
          <span className="lbl" data-testid="launch-machine-chip">{machineName}</span>
          <Icon name="chevR" />
        </>
      }
    >
      {(close) => (
        <>
          <div className="mgh">{t("launch.environment")}</div>
          {machines.map((m) => (
            <Item
              key={m.machineId}
              checked={m.machineId === machineId}
              icon={<EnvironmentBadge machine={m} tiled />}
              label={m.machineName}
              testId={`machine-item-${m.machineName}`}
              onClick={() => (close(), onMachine(m.machineId))}
            />
          ))}
        </>
      )}
    </MenuButton>
  );
}

/**
 * A new session's question, in the middle of its page: "What should we build in <project>?", and under it the
 * environment it runs on. Both are menus (opening below), set as last time (choices.ts).
 */
export function LaunchAsk({ machines, projects, projectsStale, choice, onMachine, onProject, onAddProject, importFrom, after, top, rise }: LaunchAskProps) {
  const { t } = useTranslation("thread");
  const machine = machines.find((m) => m.machineId === choice.machineId);
  const machineName = machine?.machineName ?? choice.machineId;
  const here = projects.filter((p) => p.machineId === choice.machineId);
  const projectName = choice.projectId === SCRATCH_PROJECT ? t("launch.scratch") : choice.projectId;
  const canAdd = !!machine && (machine.online || machine.local);
  const project = (
    <MenuButton
      className="th-pick"
      below
      title={t("launch.project")}
      label={
        <>
          <ProjectMark name={choice.projectId} size={26} />
          <span className="lbl" data-testid="launch-project-chip">{projectName}</span>
          <Icon name="chevD" />
        </>
      }
    >
      {(close) => (
        <>
          <div className="mgh">
            {t("launch.projectsOn", { machine: machineName })}
            {projectsStale && ` · ${t("launch.lastKnown")}`}
          </div>
          {here.map((p) => (
            <Item
              key={p.projectId}
              checked={p.projectId === choice.projectId}
              icon={<ProjectMark name={p.projectId} size={18} />}
              label={p.projectId}
              desc={p.members.length > 0 ? t("launch.groupOf", { count: p.members.length }) : p.path}
              testId={`project-item-${p.projectId}`}
              onClick={() => (close(), onProject(p.projectId))}
            />
          ))}
          <Item checked={choice.projectId === SCRATCH_PROJECT} icon={<ProjectMark name={SCRATCH_PROJECT} size={18} />} label={t("launch.scratch")} testId="project-item-scratch" onClick={() => (close(), onProject(SCRATCH_PROJECT))} />
          <div className="msep" role="separator" />
          <Item icon={<Icon name="plus" />} label={t("launch.addProject")} disabled={!canAdd} testId="project-add" onClick={() => (close(), onAddProject())} />
          {importFrom && (
            <Item icon={<Icon name="tray" />} label={t("launch.importSessions")} value={importFrom.count || undefined} disabled={!canAdd} testId="project-import" onClick={() => (close(), importFrom.open())} />
          )}
        </>
      )}
    </MenuButton>
  );
  // Split around <project/> directly rather than passing a stateful <MenuButton> with children through <Trans>:
  // react-i18next wraps self-closing tags whose component has children in a fresh inline Componentized() each render,
  // unmounting the open menu whenever SessionPage re-renders.
  const [askBefore, askAfter = ""] = t("launch.ask").split(/<project\s*\/>/);
  return (
    <div className="th-ask">
      {top}
      <h1 key="agent" className={rise ? "pr-rise" : undefined}>
        {askBefore}
        {project}
        {askAfter}
      </h1>
      <MachinePicker machines={machines} machineId={choice.machineId} rise={rise} onMachine={onMachine} />
      {after && <div className="th-ask-after">{after}</div>}
    </div>
  );
}

const modeKey = (m: RuntimeMode) => (m === RuntimeMode.SUPERVISED ? "supervised" : m === RuntimeMode.AUTO_EDITS ? "autoEdits" : m === RuntimeMode.FULL_ACCESS ? "fullAccess" : "auto");

/** A repository's branches as its folder says (ListFolders): the one checked out, the default, those other worktrees have. */
export interface Branches {
  current: string;
  default: string;
  all: string[];
  inWorktrees: string[];
  dirty?: boolean;
}

/** Where a new session works, over the box: its folder or a worktree of its own; and on which branch. */
export interface Place {
  worktree: boolean;
  /** A worktree's base; empty: the default branch. */
  base: string;
  /** In the folder, the branch to work on; empty: the one checked out. */
  on: string;
  fromRemote: boolean;
}

/**
 * Over a new session's box (§16): the working copy, and the branch (a worktree's base, or the branch the folder works
 * on). Only for a repository; the branch only once its folder was read.
 */
export function ComposerPlace({
  place,
  branches,
  busySession,
  onPlace,
  onOpenBranches,
}: {
  place: Place;
  branches?: Branches;
  busySession?: { title: string };
  onPlace: (p: Place) => void;
  onOpenBranches?: () => void;
}) {
  const { t } = useTranslation("thread");
  const [find, setFind] = useState("");
  const [turns, setTurns] = useState(0);
  const switchLocked = !place.worktree && Boolean(busySession || branches?.dirty);
  const chosen = branches ? (place.worktree ? place.base || branches.default || branches.current : (switchLocked ? "" : place.on) || branches.current) : "";
  const modeLabel = t(place.worktree ? "launch.worktree" : "launch.checkout");
  const modeHint = t(place.worktree ? "launch.worktreeHint" : "launch.checkoutHint");
  const switchHint = t(place.worktree ? "launch.switchToCheckout" : "launch.switchToWorktree");
  return (
    <div className="th-place">
      <div className="th-wt-wrap">
        <button
          type="button"
          className="mb th-wtbtn"
          aria-label={`${t("launch.workingCopy")}: ${modeLabel}`}
          aria-pressed={place.worktree}
          onClick={() => {
            setTurns((n) => n + 1);
            onPlace({ ...place, worktree: !place.worktree });
          }}
        >
          <span key={String(place.worktree)} className="th-wt-slot">
            <Icon name={place.worktree ? "branch" : "folder"} />
            <span className="lbl" data-testid="launch-worktree">{modeLabel}</span>
          </span>
          <span className="th-swap" style={{ transform: `rotate(${turns * 180}deg)` }} aria-hidden="true">
            <Icon name="swap" />
          </span>
        </button>
        <div className="th-wttip" role="tooltip" aria-hidden="true">
          <b>{modeHint}</b>
          <span>· {switchHint}</span>
        </div>
      </div>
      {branches ? (
        <MenuButton
          className="mb"
          title={t(place.worktree ? "branch.base" : "branch.workOn")}
          onOpen={onOpenBranches}
          label={
            <>
              <Icon name="branch" />
              <span className="lbl th-br" data-testid="branch-trigger">
                {place.worktree ? <Trans t={t} i18nKey="branch.from" values={{ branch: (place.fromRemote ? "origin/" : "") + chosen }} components={{ b: <b /> }} /> : <b>{chosen}</b>}
              </span>
              <Icon name="chevD" />
            </>
          }
        >
          {(close) => {
            const q = find.trim().toLowerCase();
            const order = (n: string) => (n === branches.current ? 0 : n === branches.default ? 1 : 2);
            const list = [...new Set([branches.current, branches.default, ...branches.all])]
              .filter((n) => n && !n.startsWith("hermesh/") && (!q || n.toLowerCase().includes(q)))
              .sort((a, b) => order(a) - order(b) || a.localeCompare(b));
            return (
              <div className="th-branches" data-testid="branch-panel">
                <label className="th-mfind">
                  <Icon name="search" className="sm" />
                  <input autoFocus value={find} placeholder={t("branch.find")} spellCheck={false} data-testid="branch-find" onChange={(e) => setFind(e.target.value)} onKeyDown={(e) => e.key === "Escape" && find && (e.stopPropagation(), setFind(""))} />
                </label>
                <div className="mgh">{t(place.worktree ? "branch.base" : "branch.workOn")}</div>
                {place.worktree && (
                  <button className="mi" role="menuitemcheckbox" aria-checked={place.fromRemote} tabIndex={-1} data-testid="branch-remote" onClick={() => onPlace({ ...place, fromRemote: !place.fromRemote })}>
                    <span className="ck" />
                    <span className="two">
                      {t("branch.remote")}
                      <span>{t("branch.remoteHint")}</span>
                    </span>
                    <span className={`sw th-sw ${place.fromRemote ? "on" : ""}`} />
                  </button>
                )}
                {!place.worktree &&
                  (() => {
                    const hasOtherBranches = list.some((n) => n !== branches.current) || branches.all.some((n) => n !== branches.current);
                    if (busySession && hasOtherBranches) {
                      const title = busySession.title.trim();
                      return (
                        <p className="th-brnote" data-testid="branch-switch-note">
                          {title ? t("branch.lockedBusyNamed", { title }) : t("branch.lockedBusy")}
                        </p>
                      );
                    }
                    if (branches.dirty && hasOtherBranches) {
                      return (
                        <p className="th-brnote" data-testid="branch-switch-note">
                          {t("branch.lockedDirty")}
                        </p>
                      );
                    }
                    if (chosen !== branches.current) {
                      return (
                        <p className="th-brnote" data-testid="branch-switch-note">
                          {t("branch.switchNote")}
                        </p>
                      );
                    }
                    return null;
                  })()}
                <div className="msep" role="separator" />
                <div className="th-brlist">
                  {list.map((n) => {
                    const tags = [n === branches.current && t("branch.current"), n === branches.default && t("branch.default"), branches.inWorktrees.includes(n) && t("branch.worktree")].filter(Boolean);
                    // In the folder, a branch another worktree has can't be checked out too, nor can any switch happen while busy or dirty.
                    const inOtherWorktree = !place.worktree && branches.inWorktrees.includes(n) && n !== branches.current;
                    const blocked = !place.worktree && n !== branches.current && (switchLocked || inOtherWorktree);
                    return (
                      <Item
                        key={n}
                        checked={n === chosen}
                        icon={<Icon name="branch" />}
                        label={<span className="th-mono">{n}</span>}
                        desc={inOtherWorktree ? t("branch.inWorktree") : tags.join(" · ") || undefined}
                        title={n}
                        disabled={blocked}
                        testId={`branch-item-${n}`}
                        onClick={() => {
                          close();
                          setFind("");
                          onPlace(place.worktree ? { ...place, base: n } : { ...place, on: n });
                        }}
                      />
                    );
                  })}
                  {list.length === 0 && <div className="mempty">{t("branch.none")}</div>}
                </div>
              </div>
            );
          }}
        </MenuButton>
      ) : place.worktree && place.base ? (
        <span className="mb" aria-disabled="true">
          <Icon name="branch" />
          <span className="lbl th-br" data-testid="branch-trigger">
            <Trans t={t} i18nKey="branch.from" values={{ branch: (place.fromRemote ? "origin/" : "") + place.base }} components={{ b: <b /> }} />
          </span>
        </span>
      ) : null}
    </div>
  );
}

/**
 * Over a new project group session's box (docs/project-groups.md §3.4): how it works (worktrees, or in the group's
 * root folder where it has one), the repositories it takes ("Repositories 2/3", this session only), and the branch the
 * worktrees start from: any branch a member has, those without it starting from their own default.
 */
export function GroupPlace({
  members,
  repos,
  onRepos,
  canInPlace,
  place,
  branches,
  onPlace,
  onOpenBranches,
}: {
  members: string[];
  repos?: string[];
  onRepos?: (ids: string[]) => void;
  canInPlace: boolean;
  place: Place;
  branches?: GroupBranch[];
  onPlace: (p: Place) => void;
  onOpenBranches?: () => void;
}) {
  const { t } = useTranslation("thread");
  const [find, setFind] = useState("");
  const [turns, setTurns] = useState(0);
  const modeLabel = t(place.worktree ? "launch.worktree" : "launch.checkout");
  const list = branches?.filter((b) => !find.trim() || b.name.toLowerCase().includes(find.trim().toLowerCase())) ?? [];
  const sep = t("group.sep");
  return (
    <div className="th-place" data-testid="group-place">
      {canInPlace ? (
        <div className="th-wt-wrap">
          <button
            type="button"
            className="mb th-wtbtn"
            aria-label={`${t("launch.workingCopy")}: ${modeLabel}`}
            aria-pressed={place.worktree}
            onClick={() => {
              setTurns((n) => n + 1);
              onPlace({ ...place, worktree: !place.worktree });
            }}
          >
            <span key={String(place.worktree)} className="th-wt-slot">
              <Icon name={place.worktree ? "branch" : "folder"} />
              <span className="lbl" data-testid="launch-worktree">{modeLabel}</span>
            </span>
            <span className="th-swap" style={{ transform: `rotate(${turns * 180}deg)` }} aria-hidden="true">
              <Icon name="swap" />
            </span>
          </button>
          <div className="th-wttip" role="tooltip" aria-hidden="true">
            <b>{t(place.worktree ? "group.worktreeHint" : "group.inPlaceHint")}</b>
            <span>· {t(place.worktree ? "launch.switchToCheckout" : "launch.switchToWorktree")}</span>
          </div>
        </div>
      ) : (
        <span className="mb" aria-disabled="true">
          <Icon name="branch" />
          <span className="lbl" data-testid="launch-worktree">{modeLabel}</span>
        </span>
      )}
      {repos && onRepos && (
        <MenuButton
          className="mb"
          title={t("group.repos")}
          testid="group-repos"
          label={
            <>
              <Icon name="layers" />
              <span className="lbl">{t("group.reposOf", { n: repos.length, total: members.length })}</span>
              <Icon name="chevD" />
            </>
          }
        >
          {() => (
            <>
              <div className="mgh">{t("group.reposHead")}</div>
              {members.map((id) => {
                const on = repos.includes(id);
                return (
                  <Item
                    key={id}
                    checked={on}
                    label={<span className="th-mono">{id}</span>}
                    disabled={on && repos.length <= 1}
                    testId={`group-repo-${id}`}
                    onClick={() => onRepos(on ? repos.filter((x) => x !== id) : members.filter((x) => x === id || repos.includes(x)))}
                  />
                );
              })}
            </>
          )}
        </MenuButton>
      )}
      {place.worktree && branches && (
        <MenuButton
          className="mb"
          title={t("branch.base")}
          onOpen={onOpenBranches}
          label={
            <>
              <Icon name="branch" />
              <span className="lbl th-br" data-testid="branch-trigger">
                {place.base ? (
                  <Trans t={t} i18nKey="branch.from" values={{ branch: (place.fromRemote ? "origin/" : "") + place.base }} components={{ b: <b /> }} />
                ) : (
                  <Trans t={t} i18nKey="branch.from" values={{ branch: (place.fromRemote ? "origin/" : "") + t("group.ownDefault") }} components={{ b: <b /> }} />
                )}
              </span>
              <Icon name="chevD" />
            </>
          }
        >
          {(close) => (
            <div className="th-branches" data-testid="branch-panel">
              <label className="th-mfind">
                <Icon name="search" className="sm" />
                <input autoFocus value={find} placeholder={t("branch.find")} spellCheck={false} data-testid="branch-find" onChange={(e) => setFind(e.target.value)} onKeyDown={(e) => e.key === "Escape" && find && (e.stopPropagation(), setFind(""))} />
              </label>
              <div className="mgh">{t("branch.base")}</div>
              <button className="mi" role="menuitemcheckbox" aria-checked={place.fromRemote} tabIndex={-1} data-testid="branch-remote" onClick={() => onPlace({ ...place, fromRemote: !place.fromRemote })}>
                <span className="ck" />
                <span className="two">
                  {t("branch.remote")}
                  <span>{t("branch.remoteHint")}</span>
                </span>
                <span className={`sw th-sw ${place.fromRemote ? "on" : ""}`} />
              </button>
              <p className="th-brnote" data-testid="branch-group-note">{t("group.fallbackNote")}</p>
              <div className="msep" role="separator" />
              <div className="th-brlist">
                <Item checked={!place.base} label={t("group.ownDefault")} desc={t("group.ownDefaultHint")} testId="branch-item-default" onClick={() => (close(), setFind(""), onPlace({ ...place, base: "" }))} />
                {list.map((b) => (
                  <Item
                    key={b.name}
                    checked={b.name === place.base}
                    icon={<Icon name="branch" />}
                    label={<span className="th-mono">{b.name}</span>}
                    value={b.has.length < (repos?.length ?? members.length) ? t("group.onlyIn", { repos: b.has.join(sep) }) : undefined}
                    title={b.name}
                    testId={`branch-item-${b.name}`}
                    onClick={() => (close(), setFind(""), onPlace({ ...place, base: b.name }))}
                  />
                ))}
              </div>
            </div>
          )}
        </MenuButton>
      )}
    </div>
  );
}

/**
 * In the box's bottom row: the model, its provider's logo and name, and how hard it thinks after it in grey, when it
 * has levels. One panel holds both: the level at its top, the models under it.
 */
export function ModelButtons({ providers, sel, stale, preferredEffort, machineName, projectAgents, onModel, onNotice, label }: {
  label?: string;
  providers: ProviderInstance[];
  sel: ModelSelection;
  stale?: boolean;
  preferredEffort?: string;
  machineName: string;
  projectAgents: string[];
  onModel: (sel: ModelSelection, afterApply?: () => void, explicitEffort?: string) => void;
  onNotice: (text: string) => void;
}) {
  const { t } = useTranslation("thread");
  const inst = findProviderInstance(providers, sel.instanceId);
  const reasoning = reasoningOf(providers, sel);
  const entry = inst?.models.find((m) => m.slug === sel.model);
  return (
    <MenuButton
      className={label ? "link" : "mb th-pickbtn"}
      title={label ?? t("picker.model")}
      label={label ??
        <>
          {inst && <AgentLogo agent={inst.instanceId} size={14} />}
          <span className="lbl strong" data-testid="model-picker-trigger">{entry ? entry.shortName || entry.name : inst ? selectionTitle(providers, sel) : t("picker.model")}</span>
          {reasoning && (
            <span className="th-lvl" data-testid="thinking-trigger">
              {levelTitle(reasoning.value, reasoning.choices.find((c) => c.id === reasoning.value)?.label ?? reasoning.value)}
            </span>
          )}
          <Icon name="chevD" />
        </>
      }
    >
      {(close) => (
        <ModelPanel
          providers={providers}
          sel={sel}
          stale={stale}
          preferredEffort={preferredEffort}
          hideEffort={Boolean(label)}
          machineName={machineName}
          projectAgents={projectAgents}
          onLevel={(id) => reasoning && onModel(withReasoning(sel, reasoning.id, id), undefined, id)}
          onSel={(next, changed) => {
            close();
            onModel(
              next,
              changed && next.instanceId === sel.instanceId
                ? () => onNotice(t("picker.thinkingChanged", { model: selectionTitle(providers, next), from: levelTitle(changed.from, changed.from), to: levelTitle(changed.to, changed.to) }))
                : undefined,
            );
          }}
        />
      )}
    </MenuButton>
  );
}

/**
 * How hard the model thinks, at the top of the model panel: its levels side by side, least to most, the chosen one on
 * a raised plate, as on iPhone. The plate is dragged: it follows the pointer, swells a little, and the level under it
 * is chosen as it passes; let go, it settles on that level with a small bounce. A click goes straight to a level; ← and
 * → step through them (from the panel's search while it is empty). Choosing one leaves the panel open.
 */
function Effort({ reasoning, onLevel }: { reasoning: Reasoning; onLevel: (id: string) => void }) {
  const { t } = useTranslation("thread");
  const row = useRef<HTMLDivElement>(null);
  // Where the plate's left edge is while dragged, in px from the first level's.
  const [dragged, setDragged] = useState<number | null>(null);
  const n = reasoning.choices.length;
  const labels = reasoning.choices.map((c) => levelTitle(c.id, c.label));
  const measure = useRef<HTMLDivElement>(null);
  const [compact, setCompact] = useState(false);
  // Measure equal columns at the selected weight so picking a level never changes the control.
  useLayoutEffect(() => {
    const grid = measure.current!;
    const available = grid.parentElement!;
    const check = () => setCompact(grid.getBoundingClientRect().width > available.getBoundingClientRect().width);
    check();
    const observer = new ResizeObserver(check);
    observer.observe(grid);
    observer.observe(available);
    return () => observer.disconnect();
  }, []);
  const i = Math.max(0, reasoning.choices.findIndex((c) => c.id === reasoning.value));
  const pick = (k: number) => k !== i && onLevel(reasoning.choices[k].id);
  const stepLevel = (e: KeyboardEvent) => {
    const step = e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
    if (!step) return;
    e.preventDefault();
    e.stopPropagation();
    const k = Math.min(n - 1, Math.max(0, i + step));
    pick(k);
    row.current?.querySelectorAll<HTMLElement>("[role=radio]")[k]?.focus();
  };
  const column = () => (row.current!.getBoundingClientRect().width - 4) / n;
  const along = (x: number) => {
    const r = row.current!.getBoundingClientRect();
    return Math.min(column() * (n - 1), Math.max(0, x - r.left - 2 - column() / 2));
  };
  const follow = (x: number) => {
    const at = along(x);
    setDragged(at);
    pick(Math.round(at / column()));
  };
  return (
    <div className="th-effort" data-testid="picker-effort">
      <div className="th-effort-h">
        <Icon name="gauge" className="sm" />
        {t("picker.thinking")}
      </div>
      <div className="th-effort-measure" aria-hidden="true">
        <div ref={measure} className="th-seg" style={{ "--n": n } as CSSProperties}>
          {reasoning.choices.map((c, k) => <span key={c.id}>{labels[k]}</span>)}
        </div>
      </div>
      {compact ? (
        <select
          className="psel"
          aria-label={t("picker.thinking")}
          value={reasoning.choices[i].id}
          onChange={(e) => onLevel(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== "Escape" && e.key !== "Tab") e.stopPropagation();
            stepLevel(e);
          }}
        >
          {reasoning.choices.map((c, k) => <option key={c.id} value={c.id}>{labels[k]}</option>)}
        </select>
      ) : (
        <div
          ref={row}
          className={`th-seg ${dragged !== null ? "drag" : ""}`}
          role="radiogroup"
          aria-label={t("picker.thinking")}
          style={{ "--n": n, "--i": i, ...(dragged !== null && { "--at": `${dragged}px` }) } as CSSProperties}
          onPointerDown={(e) => {
            e.preventDefault();
            e.currentTarget.setPointerCapture(e.pointerId);
            follow(e.clientX);
          }}
          onPointerMove={(e) => dragged !== null && follow(e.clientX)}
          onPointerUp={() => setDragged(null)}
          onPointerCancel={() => setDragged(null)}
          onKeyDown={stepLevel}
        >
          <span className="th-seg-plate" aria-hidden="true" />
          {reasoning.choices.map((c, k) => (
            <button key={c.id} type="button" role="radio" aria-checked={k === i} tabIndex={k === i ? 0 : -1} data-testid={`picker-level-${c.id}`}>
              {labels[k]}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

/**
 * The model (§16): a search over every provider, a quiet single-row agent switcher when multiple providers are usable
 * (expanding inline to list every provider with its model count or sign-in state), and the chosen provider's models
 * under it. Choosing a model closes the panel.
 */
function ModelPanel({ providers, sel, stale, preferredEffort, hideEffort = false, machineName, projectAgents, onSel, onLevel }: {
  providers: ProviderInstance[];
  sel: ModelSelection;
  stale?: boolean;
  preferredEffort?: string;
  hideEffort?: boolean;
  machineName: string;
  projectAgents: string[];
  onSel: (sel: ModelSelection, changed?: { from: string; to: string }) => void;
  onLevel: (id: string) => void;
}) {
  const { t } = useTranslation("thread");
  const [query, setQuery] = useState("");
  const [agentListOpen, setAgentListOpen] = useState(false);
  const find = useRef<HTMLInputElement>(null);
  const switcherBtn = useRef<HTMLButtonElement>(null);
  const agentList = useRef<HTMLDivElement>(null);
  const usable = providers.filter((p) => ["", "signedOut"].includes(providerUnusable(p, projectAgents)));
  const [tab, setTab] = useState(() => (usable.some((p) => p.instanceId === sel.instanceId) ? sel.instanceId : usable[0]?.instanceId ?? ""));
  const activeTab = resolveActiveProvider(usable, tab, sel.instanceId);
  const searching = query.trim() !== "";
  const multi = showAgentSwitcher(usable.length, query);
  const groups = searching ? findModels(usable, query) : activeTab ? [{ inst: activeTab, models: activeTab.models }] : [];
  useEffect(() => find.current?.focus(), []);
  useEffect(() => {
    if (!multi || !agentListOpen) return;
    const list = agentList.current;
    const selected = list?.querySelector<HTMLElement>('[role="option"][aria-selected="true"]') ?? list?.querySelector<HTMLElement>('[role="option"]');
    selected?.focus();
  }, [multi, agentListOpen]);
  const reasoning = providers.some((p) => p.instanceId === sel.instanceId) ? reasoningOf(providers, sel) : undefined;
  const onAgentListKey = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      setAgentListOpen(false);
      switcherBtn.current?.focus();
      return;
    }
    const opts = [...(agentList.current?.querySelectorAll<HTMLElement>('[role="option"]') ?? [])];
    if (opts.length === 0) return;
    const focused = opts.indexOf(document.activeElement as HTMLElement);
    const activeIdx = Math.max(0, usable.findIndex((p) => p.instanceId === activeTab?.instanceId));
    const next = stepAgentOptionIndex(focused >= 0 ? focused : activeIdx, opts.length, e.key);
    if (next < 0) return;
    e.preventDefault();
    e.stopPropagation();
    opts[next]?.focus();
  };
  const keys = (e: KeyboardEvent) => {
    if (e.key === "Escape" && query) {
      e.stopPropagation();
      setQuery("");
      return;
    }
    if (e.key === "Escape" && agentListOpen) {
      e.stopPropagation();
      setAgentListOpen(false);
      return;
    }
    // With nothing searched, ← and → set how hard it thinks.
    if (!hideEffort && !query && reasoning && (e.key === "ArrowLeft" || e.key === "ArrowRight")) {
      e.preventDefault();
      const i = Math.max(0, reasoning.choices.findIndex((c) => c.id === reasoning.value)) + (e.key === "ArrowRight" ? 1 : -1);
      if (i >= 0 && i < reasoning.choices.length) onLevel(reasoning.choices[i].id);
    }
  };
  const others = otherProvidersPreview(usable, activeTab?.instanceId, 3);
  return (
    <div className="th-mpanel" data-testid="model-traits-popover">
      {!hideEffort && reasoning && reasoning.choices.length > 1 && <Effort reasoning={reasoning} onLevel={onLevel} />}
      <label className="th-mfind">
        <Icon name="search" className="sm" />
        <input
          ref={find}
          value={query}
          placeholder={t("picker.find")}
          spellCheck={false}
          onChange={(e) => {
            setQuery(e.target.value);
            if (e.target.value.trim()) setAgentListOpen(false);
          }}
          onKeyDown={keys}
        />
      </label>
      {stale && <div className="th-mstale">{t("picker.lastKnown", { machine: machineName })}</div>}
      {multi && activeTab && (
        <div className="th-magents">
          <button
            ref={switcherBtn}
            type="button"
            className={`th-magent-btn ${agentListOpen ? "open" : ""}`}
            aria-expanded={agentListOpen}
            aria-haspopup="listbox"
            data-testid="model-agent-switcher"
            onClick={() => setAgentListOpen((open) => !open)}
            onKeyDown={(e) => {
              if (e.key === "ArrowDown") {
                e.preventDefault();
                e.stopPropagation();
                setAgentListOpen(true);
              } else if (e.key === "Escape" && agentListOpen) {
                e.preventDefault();
                e.stopPropagation();
                setAgentListOpen(false);
              }
            }}
          >
            <AgentLogo agent={activeTab.instanceId} size={15} />
            <span className="th-magent-cur">{activeTab.displayName}</span>
            {providerUnusable(activeTab, projectAgents) === "signedOut" && <span className="th-why">{t("picker.signedOut")}</span>}
            <span className="th-magent-trail">
              {!agentListOpen && (
                <span className="th-magent-stack" aria-hidden="true">
                  {others.map((p) => (
                    <span key={p.instanceId} className="th-magent-mini">
                      <AgentLogo agent={p.instanceId} size={12} />
                    </span>
                  ))}
                </span>
              )}
              <span className="th-magent-chev">
                <Icon name="chevUD" className="sm" />
              </span>
            </span>
          </button>
        </div>
      )}
      {multi && agentListOpen ? (
        <div
          className="th-magent-list"
          role="listbox"
          aria-label={t("picker.providers")}
          ref={agentList}
          onKeyDown={onAgentListKey}
          data-testid="model-tabs"
        >
          <div className="mgh">{t("picker.switchAgent", { n: usable.length })}</div>
          {usable.map((p) => {
            const active = p.instanceId === activeTab?.instanceId;
            const isCurrent = p.instanceId === sel.instanceId;
            const signedOut = providerUnusable(p, projectAgents) === "signedOut";
            return (
              <button
                key={p.instanceId}
                type="button"
                role="option"
                aria-selected={active}
                tabIndex={active ? 0 : -1}
                className={`mi th-magent-opt ${active ? "on" : ""} ${signedOut ? "dim" : ""}`}
                data-testid={`model-tab-${p.instanceId}`}
                onMouseMove={(e) => e.currentTarget.focus()}
                onClick={() => {
                  setTab(p.instanceId);
                  setAgentListOpen(false);
                  find.current?.focus();
                }}
              >
                <span className="ck">{active && <Icon name="check" className="sm" />}</span>
                <AgentLogo agent={p.instanceId} size={15} />
                <span className="th-magent-name">{p.displayName}</span>
                {isCurrent && !signedOut && <span className="th-magent-cur-tag">{t("picker.currentAgent")}</span>}
                <span className="val">{signedOut ? t("picker.signedOut") : t("picker.modelCount", { count: p.models.length })}</span>
              </button>
            );
          })}
        </div>
      ) : (
        <div className="th-mlist">
          {usable.length === 0 ? (
            <div className="mempty">{t("picker.none", { machine: machineName })}</div>
          ) : groups.length === 0 ? (
            <div className="mempty">{t("picker.noMatch")}</div>
          ) : (
            groups.map((g) => (
              <div key={g.inst.instanceId} role="group" aria-label={g.inst.displayName} data-testid={`picker-provider-${g.inst.instanceId}`}>
                {(searching || usable.length === 1) && (
                  <div className="mgh th-mgh">
                    <AgentLogo agent={g.inst.instanceId} size={14} />
                    {g.inst.displayName}
                    {providerUnusable(g.inst, projectAgents) === "signedOut" && <span className="th-why">· {t("picker.signedOut")}</span>}
                  </div>
                )}
                {g.models.length === 0 ? (
                  <div className="mempty">{t("picker.noneForAgent", { agent: g.inst.displayName })}</div>
                ) : (
                  g.models.map((m) => (
                    <Item
                      key={m.slug}
                      checked={sel.instanceId === g.inst.instanceId && sel.model === m.slug}
                      label={m.name}
                      value={
                        g.inst.instanceId === "her" && m.isDefault ? <span className="th-badge-new th-badge-def">{t("launch.defaultModel")}</span>
                        : m.badge ? <span className="th-badge-new">{t("picker.isNew")}</span> : undefined
                      }
                      testId={`picker-model-${m.slug}`}
                      onClick={() => {
                        const r = selectModel(providers, sel, g.inst.instanceId, m.slug, preferredEffort);
                        onSel(r.sel, r.changed);
                      }}
                    />
                  ))
                )}
              </div>
            ))
          )}
        </div>
      )}
    </div>
  );
}
