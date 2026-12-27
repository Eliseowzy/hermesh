// Central reactive store for Hermesh HarmonyOS Stage application:
//   - Manages boot lifecycle (Starting -> Onboarding | Ready | Failed) and post-setup Guide (Guide.ON/LATER/DONE)
//   - Full 1:1 Android/iOS navigation architecture: Root + Route stack (53 routes) + SheetKind host (23+ sheets)
//     + Account Settings stack + adaptive Drawer (< 600vp) / Rail (600..721vp) / Expanded Sidebar (>= 722vp)
//   - Anti-flicker Sync status bar (400ms show delay, 500ms min dwell)
//   - Persistent JSON preferences (prefs.json) and per-session composer drafts/quotes (drafts.json)
//   - Hosted OAuth PKCE browser flow, Universal/App Linking router, @kit.ScanKit QR scan & generate,
//     Photo/Document pickers, notification tap & inline quick-reply, and HUKS + UserIAM signing queue.

import { common, Want } from '@kit.AbilityKit';
import { util } from '@kit.ArkTS';
import { window } from '@kit.ArkUI';
import { fileIo, picker } from '@kit.CoreFileKit';
import { cryptoFramework } from '@kit.CryptoArchitectureKit';
import { image } from '@kit.ImageKit';
import { photoAccessHelper } from '@kit.MediaLibraryKit';
import { connection, http } from '@kit.NetworkKit';
import { generateBarcode, scanBarcode, scanCore } from '@kit.ScanKit';
import * as napi from 'libhermesh_napi.so';
import {
  AttachmentRefDto,
  buildHostedLoginUrl,
  createEmptyWorldSnapshot,
  createPkcePair,
  FfiTransport,
  HerConsoleHttpResponseDto,
  HerMainStateDto,
  HermeshEngine,
  JoinMatchResult,
  L,
  MessageQuoteDto,
  ParsedDeepLinkDto,
  parseHermeshDeepLink,
  QuestionStepAnswerInputDto,
  resolveConnectUrlFromWellKnown,
  SessionCardDto,
  SessionListOptionsDto,
  SigningBatchDto,
  WorldSnapshotDto,
} from '../gen/hermesh_sdk';
import { runWithTransientBackgroundTask, setupNotificationSlotsAndPush } from '../push/PushManager';
import {
  confirmLocalDeviceOwner,
  deleteAllHuksKeys,
  ensureMasterFileKey,
  readBinaryFile,
  signBatchWithHuks,
  writeBinaryFileAtomic,
} from '../security/HuksSigner';

interface CoreStartJson {
  screenSocket?: string;
  token?: string;
  error?: string;
}

class NativeFfiTransport implements FfiTransport {
  unary(method: string, reqBytes: Uint8Array, timeoutMs: number): Promise<ArrayBuffer> {
    return napi.coreUnary(method, reqBytes, timeoutMs);
  }

  openStream(
    method: string,
    reqBytes: Uint8Array,
    onFrame: (frame: ArrayBuffer) => void,
    onEnd: (err: string) => void
  ): number {
    return napi.coreStreamOpen(method, reqBytes, onFrame, onEnd);
  }

  closeStream(streamId: number): void {
    napi.coreStreamClose(streamId);
  }
}

export interface UndoToastState {
  message: string;
  canUndo: boolean;
  onUndo: () => void;
}

export interface ActiveScreenConfig {
  machineId: string;
  machineName: string;
  isLinux?: boolean;
}

export interface AppRouteEntry {
  kind: string;
  id: string;
  machineId: string;
  projectId: string;
  providerId: string;
  sessionId: string;
  turnId: string;
  path: string;
  line: number;
  endLine: number;
  extra: string;
  attachmentBlobSha256: string;
  attachmentName: string;
  attachmentMimeType: string;
  attachmentSizeBytes: number;
}

export interface AppSheetEntry {
  kind: string;
  id: string;
  machineId: string;
  sessionId: string;
  turn: number;
  flag: boolean;
  extra: string;
  secondExtra: string;
}

export interface ComposerDraftDto {
  text: string;
  planMode: boolean;
  quotes: Array<MessageQuoteDto>;
  attachments: Array<AttachmentRefDto>;
}

export interface PickedLocalFileDto {
  name: string;
  localPath: string;
  mimeType: string;
  bytes: Uint8Array;
}

export interface NotificationPrefsDto {
  herReplies: boolean;
  results: boolean;
  sessionsStarted: boolean;
  herRequests: boolean;
  questions: boolean;
}

export interface LaunchAutomationParams {
  autoDemo: boolean;
  e2eSetupRelay: string;
  e2eSetupClaim: string;
  e2eJoinRelay: string;
  e2eJoinOwner: string;
  e2eApproveMachine: string;
  e2eAllowNoPin: boolean;
  deepLinkUri: string;
  notifySessionId: string;
  notifyMachineId: string;
  notifyPairingCode: string;
  notifyQuestionId: string;
  notifyItemId: string;
  notifyAnswerOption: string;
}

export function createRouteEntry(kind: string, id: string = '', machineId: string = ''): AppRouteEntry {
  return {
    kind: kind,
    id: id,
    machineId: machineId,
    projectId: '',
    providerId: '',
    sessionId: '',
    turnId: '',
    path: '',
    line: 0,
    endLine: 0,
    extra: '',
    attachmentBlobSha256: '',
    attachmentName: '',
    attachmentMimeType: '',
    attachmentSizeBytes: 0,
  };
}

export function createSheetEntry(kind: string, id: string = '', machineId: string = ''): AppSheetEntry {
  return {
    kind: kind,
    id: id,
    machineId: machineId,
    sessionId: '',
    turn: 0,
    flag: false,
    extra: '',
    secondExtra: '',
  };
}

function emptyHerMainState(): HerMainStateDto {
  return {
    machineId: '',
    machineName: '',
    availableMachines: [],
    hasHerMachine: false,
    statusPhase: 'firstRun',
    statusDetail: '',
    botId: '',
    botName: 'Her',
    muted: false,
    capsuleText: 'Her',
    capsuleKind: 'quiet',
    capsuleTasks: [],
    busyText: '',
    busyAgentIds: [],
    rows: [],
    pendingApproval: null,
    onboardingNeeded: false,
    hasMoreHistory: false,
    loadingHistory: false,
    currentModel: '',
    currentThinking: '',
    permissionMode: 'auto',
    newDeliveriesCount: 0,
    routinesDot: '',
    liveBrowserFrame: null,
  };
}

function guessMimeFromName(name: string): string {
  const lower = name.toLowerCase();
  if (lower.endsWith('.png')) return 'image/png';
  if (lower.endsWith('.jpg') || lower.endsWith('.jpeg')) return 'image/jpeg';
  if (lower.endsWith('.webp')) return 'image/webp';
  if (lower.endsWith('.gif')) return 'image/gif';
  if (lower.endsWith('.pdf')) return 'application/pdf';
  if (lower.endsWith('.json')) return 'application/json';
  if (lower.endsWith('.md') || lower.endsWith('.txt')) return 'text/plain';
  if (lower.endsWith('.zip') || lower.endsWith('.skill')) return 'application/zip';
  if (lower.endsWith('.docx')) return 'application/vnd.openxmlformats-officedocument.wordprocessingml.document';
  if (lower.endsWith('.pptx')) return 'application/vnd.openxmlformats-officedocument.presentationml.presentation';
  if (lower.endsWith('.xlsx')) return 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet';
  return 'application/octet-stream';
}

export class AppStore {
  static readonly instance: AppStore = new AppStore();

  phase: string = 'Starting'; // 'Starting' | 'Onboarding' | 'Ready' | 'Failed'
  bootError: string = '';
  isDemo: boolean = false;
  systemDarkMode: boolean = false;
  appearanceMode: string = 'system'; // 'system' | 'light' | 'dark'
  darkMode: boolean = false;
  wideLayout: boolean = false;
  windowWidthVp: number = 390;
  topInsetVp: number = 36;
  bottomInsetVp: number = 24;

  // Navigation shell: Root + Route stack + Sheet host + Account Settings sheet + Drawer/Rail
  root: string = 'Overview'; // 'Her' | 'Overview' | 'Sessions' | 'Grants' | 'Machines' | 'NewSession' | 'Session'
  activeTab: string = 'Overview'; // kept in sync with root for compatibility
  selectedSessionId: string = '';
  selectedMachineId: string = '';
  rootSessionId: string = '';
  rootMachineId: string = '';
  demoAppearanceMode: string = '';
  eraseInProgress: boolean = false;
  sheetBackHandler: (() => boolean) | null = null;
  newSessionTargetMachineId: string = '';
  newSessionTargetProjectId: string = '';
  newSessionTargetAgent: string = '';
  newSessionRoleIsHer: boolean = false;

  routeStack: Array<AppRouteEntry> = [];
  activeSheet: AppSheetEntry | null = null;
  accountSheetOpen: boolean = false;
  accountRouteStack: Array<AppRouteEntry> = [];
  drawerOpen: boolean = false;
  menuRail: boolean = false;

  // Post-setup Guide & Top Sync status bar
  guideState: string = 'done'; // 'on' | 'later' | 'done'
  guideStep: string = '';
  syncText: string = '';
  syncOffline: boolean = false;

  // World, Her, Signing, Screen, Toast, Deep Links & OAuth PKCE
  world: WorldSnapshotDto = createEmptyWorldSnapshot();
  herState: HerMainStateDto = emptyHerMainState();
  signingBatch: SigningBatchDto | null = null;
  signingBusy: boolean = false;
  signingError: string = '';
  joinMatchOverlay: JoinMatchResult | null = null;
  activeScreen: ActiveScreenConfig | null = null;
  toast: UndoToastState | null = null;
  problemAlert: string = '';
  pendingDeepLink: string = '';
  onboardingJoinInvite: ParsedDeepLinkDto | null = null;
  onboardingOAuthLinkCode: string = '';
  onboardingOAuthRelay: string = '';
  pendingOAuthVerifier: string = '';
  pendingOAuthCenter: string = 'https://hermesh.io';
  pendingOAuthResuming: boolean = false;

  backgroundEpoch: number = 0;
  screenSocket: string = '';
  coreToken: string = '';
  bundleLibDir: string = '';
  el2FilesDir: string = '';
  tempDir: string = '';
  e2eAllowNoPin: boolean = false;
  e2eJoinTicketJson: string = '';

  private engine: HermeshEngine | null = null;
  private herUnsub: (() => void) | null = null;
  private abilityCtx: common.UIAbilityContext | null = null;
  private mainWindow: window.Window | null = null;
  private netConn: connection.NetConnection | null = null;
  private toastTimer: number = -1;
  private prefsMap: Record<string, string> = {};
  private draftsMap: Record<string, ComposerDraftDto> = {};
  private relayDownSinceMs: number = 0;
  private syncVisibleSinceMs: number = 0;
  private syncShowTimer: number = -1;
  private syncHideTimer: number = -1;
  private expectedSigningUntilMs: number = 0;
  private signingQueue: Array<SigningBatchDto> = [];
  private dismissedPairingCodes: Set<string> = new Set<string>();
  private readonly listeners: Set<() => void> = new Set<() => void>();

  subscribe(fn: () => void): () => void {
    this.listeners.add(fn);
    return () => {
      this.listeners.delete(fn);
    };
  }

  notify(): void {
    this.listeners.forEach((fn: () => void) => {
      fn();
    });
  }

  getEngine(): HermeshEngine | null {
    return this.engine;
  }

  getAbilityContext(): common.UIAbilityContext | null {
    return this.abilityCtx;
  }

  attachWindow(win: window.Window): void {
    this.mainWindow = win;
  }

  setPrivacyScreen(enabled: boolean): void {
    if (this.mainWindow === null) {
      return;
    }
    try {
      this.mainWindow.setWindowPrivacyMode(enabled).catch(() => {});
    } catch {
      // Ignore if device restricts privacy mode
    }
  }

  setKeepScreenOn(enabled: boolean): void {
    if (this.mainWindow === null) {
      return;
    }
    try {
      this.mainWindow.setWindowKeepScreenOn(enabled).catch(() => {});
    } catch {
      // Best-effort keep-screen-on
    }
  }

  setLayoutMetrics(wide: boolean, topVp: number, bottomVp: number, widthVp: number = 390): void {
    this.wideLayout = wide;
    this.windowWidthVp = widthVp > 0 ? widthVp : wide ? 800 : 390;
    this.topInsetVp = topVp;
    this.bottomInsetVp = bottomVp;
    this.notify();
  }

  isSidebarExpanded(): boolean {
    return this.wideLayout && this.windowWidthVp >= 722 && !this.menuRail;
  }

  isRailVisible(): boolean {
    return this.wideLayout && !this.isSidebarExpanded();
  }

  setSystemColorMode(isDark: boolean): void {
    this.systemDarkMode = isDark;
    this.applyAppearanceMode();
  }

  setAppearanceMode(mode: string): void {
    if (this.isDemo) {
      this.demoAppearanceMode = mode;
      this.applyAppearanceMode();
      this.notify();
      return;
    }
    this.appearanceMode = mode;
    this.setPref('appearance', mode);
    this.applyAppearanceMode();
    this.notify();
  }

  effectiveAppearanceMode(): string {
    if (this.isDemo && this.demoAppearanceMode.length > 0) {
      return this.demoAppearanceMode;
    }
    return this.appearanceMode;
  }

  toggleDarkMode(): void {
    const next = this.darkMode ? 'light' : 'dark';
    this.setAppearanceMode(next);
  }

  private applyAppearanceMode(): void {
    const active = this.effectiveAppearanceMode();
    if (active === 'dark') {
      this.darkMode = true;
    } else if (active === 'light') {
      this.darkMode = false;
    } else {
      this.darkMode = this.systemDarkMode;
    }
  }

  // --- Preferences & Persistent Composer Drafts ---

  getPref(key: string, fallback: string = ''): string {
    const v = this.prefsMap[key];
    return v !== undefined ? v : fallback;
  }

  setPref(key: string, value: string): void {
    this.prefsMap[key] = value;
    if (key === 'guide') {
      this.guideState = value;
    } else if (key === 'guide.step') {
      this.guideStep = value;
    }
    this.persistPrefs();
  }

  getBoolPref(key: string, fallback: boolean = false): boolean {
    const v = this.prefsMap[key];
    if (v === undefined) return fallback;
    return v === 'true' || v === '1';
  }

  setBoolPref(key: string, value: boolean): void {
    this.setPref(key, value ? 'true' : 'false');
  }

  getNotificationPrefs(): NotificationPrefsDto {
    const raw = this.getPref('notificationPrefs', '');
    if (raw.length > 0) {
      try {
        const p = JSON.parse(raw) as NotificationPrefsDto;
        return {
          herReplies: p.herReplies !== false,
          results: p.results !== false,
          sessionsStarted: p.sessionsStarted === true,
          herRequests: p.herRequests !== false,
          questions: p.questions !== false,
        };
      } catch {
        // Use defaults
      }
    }
    return {
      herReplies: true,
      results: true,
      sessionsStarted: false,
      herRequests: true,
      questions: true,
    };
  }

  setNotificationPrefs(prefs: NotificationPrefsDto): void {
    this.setPref('notificationPrefs', JSON.stringify(prefs));
    this.notify();
  }

  getComposerDraft(key: string): ComposerDraftDto {
    const hit = this.draftsMap[key];
    if (hit !== undefined) {
      return {
        text: hit.text ?? '',
        planMode: hit.planMode === true,
        quotes: hit.quotes ?? [],
        attachments: hit.attachments ?? [],
      };
    }
    return { text: '', planMode: false, quotes: [], attachments: [] };
  }

  saveComposerDraft(key: string, draft: ComposerDraftDto): void {
    if (
      draft.text.trim().length === 0 &&
      !draft.planMode &&
      draft.quotes.length === 0 &&
      draft.attachments.length === 0
    ) {
      this.clearComposerDraft(key);
      return;
    }
    this.draftsMap[key] = {
      text: draft.text,
      planMode: draft.planMode,
      quotes: draft.quotes,
      attachments: draft.attachments,
    };
    this.persistDrafts();
  }

  clearComposerDraft(key: string): void {
    const next: Record<string, ComposerDraftDto> = {};
    const keys = Object.keys(this.draftsMap);
    for (let i = 0; i < keys.length; i++) {
      const k = keys[i];
      if (k !== key) {
        next[k] = this.draftsMap[k];
      }
    }
    this.draftsMap = next;
    this.persistDrafts();
  }

  private loadPrefsAndDrafts(): void {
    if (this.el2FilesDir.length === 0) return;
    const dec = new util.TextDecoder('utf-8');
    try {
      const rawP = readBinaryFile(`${this.el2FilesDir}/prefs.json`);
      if (rawP !== null && rawP.length > 1) {
        this.prefsMap = JSON.parse(dec.decodeToString(rawP)) as Record<string, string>;
      }
    } catch {
      this.prefsMap = {};
    }
    this.appearanceMode = this.getPref('appearance', 'system');
    this.applyAppearanceMode();
    this.guideState = this.getPref('guide', 'done');
    this.guideStep = this.getPref('guide.step', '');

    try {
      const rawD = readBinaryFile(`${this.el2FilesDir}/drafts.json`);
      if (rawD !== null && rawD.length > 1) {
        this.draftsMap = JSON.parse(dec.decodeToString(rawD)) as Record<string, ComposerDraftDto>;
      }
    } catch {
      this.draftsMap = {};
    }
  }

  private persistPrefs(): void {
    if (this.el2FilesDir.length === 0) return;
    try {
      const enc = new util.TextEncoder();
      writeBinaryFileAtomic(`${this.el2FilesDir}/prefs.json`, enc.encodeInto(JSON.stringify(this.prefsMap)));
    } catch {
      // Best-effort persistence
    }
  }

  private persistDrafts(): void {
    if (this.el2FilesDir.length === 0) return;
    try {
      const enc = new util.TextEncoder();
      writeBinaryFileAtomic(`${this.el2FilesDir}/drafts.json`, enc.encodeInto(JSON.stringify(this.draftsMap)));
    } catch {
      // Best-effort persistence
    }
  }

  // --- Navigation Actions (Root / Route Stack / Sheets / Drawer / Back) ---

  openRoot(
    rootName: string,
    machineId: string = '',
    projectId: string = '',
    agent: string = '',
    roleIsHer: boolean = false
  ): void {
    this.root = rootName;
    this.activeTab = rootName === 'Machines' ? 'Environments' : rootName;
    this.routeStack = [];
    this.drawerOpen = false;
    this.accountSheetOpen = false;
    this.accountRouteStack = [];
    this.activeSheet = null;
    this.sheetBackHandler = null;
    if (rootName === 'NewSession') {
      this.newSessionTargetMachineId = machineId;
      this.newSessionTargetProjectId = projectId;
      this.newSessionTargetAgent = agent;
      this.newSessionRoleIsHer = roleIsHer;
      this.selectedSessionId = '';
      this.rootSessionId = '';
      this.rootMachineId = '';
    } else if (rootName === 'Session') {
      this.selectedMachineId = machineId;
      this.selectedSessionId = projectId;
      this.rootMachineId = machineId;
      this.rootSessionId = projectId;
    } else {
      this.selectedSessionId = '';
      this.rootSessionId = '';
      this.rootMachineId = '';
    }
    this.notify();
  }

  private isPrimaryHerConversation(sessionId: string): boolean {
    if (this.engine === null || sessionId.length === 0) {
      return false;
    }
    const opts: SessionListOptionsDto = {
      grouping: 'none',
      sort: 'recent',
      nest: false,
      showArchived: true,
    };
    const sections = this.engine.getSessionSections(opts, [], []);
    for (let s = 0; s < sections.length; s++) {
      const rows = sections[s].rows;
      for (let i = 0; i < rows.length; i++) {
        if (rows[i].sessionId === sessionId) {
          return rows[i].isHer && !rows[i].isChannelPlace && rows[i].parentSessionId.length === 0;
        }
      }
    }
    return false;
  }

  openSessionById(sessionId: string, machineId: string = '', asRoot: boolean = false): void {
    if (sessionId.length === 0) return;
    let resolvedMachine = machineId;
    let matchedSession: SessionCardDto | null = null;
    for (let i = 0; i < this.world.sessions.length; i++) {
      if (this.world.sessions[i].sessionId === sessionId) {
        matchedSession = this.world.sessions[i];
        if (resolvedMachine.length === 0) {
          resolvedMachine = matchedSession.machineId;
        }
        break;
      }
    }
    if (matchedSession !== null && matchedSession.isHer && this.isPrimaryHerConversation(sessionId)) {
      if (this.engine !== null && resolvedMachine.length > 0) {
        this.engine.her.selectMachine(resolvedMachine);
      }
      this.openRoot('Her');
      return;
    }
    this.drawerOpen = false;
    this.accountSheetOpen = false;
    this.accountRouteStack = [];
    this.activeSheet = null;
    this.sheetBackHandler = null;
    this.selectedMachineId = resolvedMachine;
    this.selectedSessionId = sessionId;
    if (asRoot) {
      this.root = 'Session';
      this.rootSessionId = sessionId;
      this.rootMachineId = resolvedMachine;
      this.routeStack = [];
    } else {
      if (
        this.routeStack.length === 0 &&
        this.root === 'Session' &&
        this.rootSessionId === sessionId
      ) {
        this.notify();
        return;
      }
      if (this.routeStack.length > 0) {
        const top = this.routeStack[this.routeStack.length - 1];
        const topSid = top.sessionId.length > 0 ? top.sessionId : top.id;
        if (top.kind === 'Session' && topSid === sessionId) {
          this.notify();
          return;
        }
      }
      const r = createRouteEntry('Session', sessionId, resolvedMachine);
      r.sessionId = sessionId;
      this.routeStack = [...this.routeStack, r];
    }
    this.notify();
  }

  openSession(session: SessionCardDto): void {
    if (session.isHer && this.isPrimaryHerConversation(session.sessionId)) {
      if (this.engine !== null) {
        this.engine.her.selectMachine(session.machineId);
      }
      this.openRoot('Her');
      return;
    }
    this.openSessionById(session.sessionId, session.machineId, false);
  }

  closeSession(): void {
    if (this.routeStack.length > 0 && this.routeStack[this.routeStack.length - 1].kind === 'Session') {
      this.popRoute();
      return;
    }
    this.selectedSessionId = '';
    this.rootSessionId = '';
    this.rootMachineId = '';
    if (this.root === 'Session') {
      this.root = 'Overview';
      this.activeTab = 'Overview';
    }
    this.notify();
  }

  pushRoute(entry: AppRouteEntry): void {
    this.drawerOpen = false;
    if (this.accountSheetOpen) {
      this.accountRouteStack = [...this.accountRouteStack, entry];
    } else {
      this.routeStack = [...this.routeStack, entry];
    }
    this.notify();
  }

  pushMainRoute(entry: AppRouteEntry): void {
    this.drawerOpen = false;
    this.accountSheetOpen = false;
    this.accountRouteStack = [];
    this.routeStack = [...this.routeStack, entry];
    this.notify();
  }

  popRoute(): boolean {
    if (this.accountSheetOpen) {
      if (this.eraseInProgress) {
        return true;
      }
      if (this.accountRouteStack.length > 0) {
        this.accountRouteStack = this.accountRouteStack.slice(0, this.accountRouteStack.length - 1);
        this.notify();
        return true;
      }
      this.closeAccountSettings();
      return true;
    }
    if (this.routeStack.length > 0) {
      if (this.eraseInProgress) {
        return true;
      }
      this.routeStack = this.routeStack.slice(0, this.routeStack.length - 1);
      if (this.routeStack.length === 0) {
        this.selectedSessionId = this.root === 'Session' ? this.rootSessionId : '';
        this.selectedMachineId = this.root === 'Session' ? this.rootMachineId : '';
      } else {
        const top = this.routeStack[this.routeStack.length - 1];
        if (top.kind === 'Session') {
          this.selectedSessionId = top.sessionId.length > 0 ? top.sessionId : top.id;
          this.selectedMachineId = top.machineId;
        }
      }
      this.notify();
      return true;
    }
    return false;
  }

  openAccountSettings(): void {
    this.drawerOpen = false;
    this.accountRouteStack = [];
    this.accountSheetOpen = true;
    this.notify();
  }

  closeAccountSettings(): void {
    if (this.eraseInProgress) {
      return;
    }
    this.accountSheetOpen = false;
    this.accountRouteStack = [];
    this.notify();
  }

  openSheet(entry: AppSheetEntry): void {
    if (entry.kind === 'Account') {
      this.openAccountSettings();
      return;
    }
    this.sheetBackHandler = null;
    this.activeSheet = entry;
    this.notify();
  }

  closeSheet(): void {
    this.sheetBackHandler = null;
    this.activeSheet = null;
    this.notify();
  }

  setSheetBackHandler(handler: (() => boolean) | null): void {
    this.sheetBackHandler = handler;
  }

  dismissPairingCode(code: string): void {
    if (code.length > 0) {
      this.dismissedPairingCodes.add(code);
      this.notify();
    }
  }

  isPairingDismissed(code: string): boolean {
    return this.dismissedPairingCodes.has(code);
  }

  expectInAppSigning(durationMs: number = 15000): void {
    this.expectedSigningUntilMs = Date.now() + durationMs;
  }

  reconnectNetworkNow(): void {
    try {
      napi.coreNetworkChanged();
    } catch {
      // Ignore in Demo mode
    }
    if (this.engine !== null) {
      this.engine.her.reconnectNow();
    }
  }

  setDrawerOpen(open: boolean): void {
    this.drawerOpen = open;
    this.notify();
  }

  setMenuRail(rail: boolean): void {
    this.menuRail = rail;
    this.notify();
  }

  setGuideState(state: string, step: string = ''): void {
    this.guideState = state;
    this.guideStep = step;
    this.setPref('guide', state);
    this.setPref('guide.step', step);
    this.notify();
  }

  handleBackPress(): boolean {
    if (this.problemAlert.length > 0) {
      this.dismissProblem();
      return true;
    }
    if (this.signingBatch !== null) {
      if (!this.signingBusy) {
        this.cancelCurrentSigningBatch();
      }
      return true;
    }
    if (this.joinMatchOverlay !== null) {
      this.dismissJoinMatchOverlay();
      return true;
    }
    if (this.activeScreen !== null) {
      this.closeScreenControl();
      return true;
    }
    if (this.activeSheet !== null) {
      if (this.sheetBackHandler !== null && this.sheetBackHandler()) {
        return true;
      }
      this.closeSheet();
      return true;
    }
    if (this.eraseInProgress) {
      return true;
    }
    if (this.accountSheetOpen) {
      if (this.accountRouteStack.length > 0) {
        this.popRoute();
      } else {
        this.closeAccountSettings();
      }
      return true;
    }
    if (this.drawerOpen) {
      this.setDrawerOpen(false);
      return true;
    }
    if (this.popRoute()) {
      return true;
    }
    if (this.selectedSessionId.length > 0) {
      this.closeSession();
      return true;
    }
    return false;
  }

  attentionCount(): number {
    let count = 0;
    for (let i = 0; i < this.world.pairings.length; i++) {
      if (!this.isPairingDismissed(this.world.pairings[i].code)) {
        count += 1;
      }
    }
    for (let i = 0; i < this.world.sessions.length; i++) {
      if (this.world.sessions[i].needsAttention) {
        count += 1;
      }
    }
    return count;
  }

  // --- Anti-flicker Sync Status Bar Evaluation ---

  private evaluateSyncLine(snapshot: WorldSnapshotDto): void {
    if (this.phase !== 'Ready' || this.isDemo) {
      this.clearSyncBannerImmediate();
      return;
    }
    let nextText = '';
    let nextOffline = false;
    if (!snapshot.loaded) {
      nextText = L('Connecting to Hermesh…');
    } else if (!snapshot.status.relayConnected) {
      const now = Date.now();
      if (this.relayDownSinceMs === 0) {
        this.relayDownSinceMs = now;
      }
      if (now - this.relayDownSinceMs > 10000) {
        nextText = L('Can’t reach Hermesh');
        nextOffline = true;
      } else {
        nextText = L('Connecting to Hermesh…');
      }
    } else {
      this.relayDownSinceMs = 0;
    }

    if (nextText.length > 0) {
      if (this.syncHideTimer >= 0) {
        clearTimeout(this.syncHideTimer);
        this.syncHideTimer = -1;
      }
      if (this.syncText.length > 0) {
        this.syncText = nextText;
        this.syncOffline = nextOffline;
      } else if (this.syncShowTimer < 0) {
        const pendingText = nextText;
        const pendingOffline = nextOffline;
        this.syncShowTimer = setTimeout(() => {
          this.syncShowTimer = -1;
          this.syncText = pendingText;
          this.syncOffline = pendingOffline;
          this.syncVisibleSinceMs = Date.now();
          this.notify();
        }, 400);
      }
    } else {
      if (this.syncShowTimer >= 0) {
        clearTimeout(this.syncShowTimer);
        this.syncShowTimer = -1;
      }
      if (this.syncText.length > 0 && this.syncHideTimer < 0) {
        const elapsed = Date.now() - this.syncVisibleSinceMs;
        const waitMs = Math.max(0, 500 - elapsed);
        if (waitMs === 0) {
          this.syncText = '';
          this.syncOffline = false;
        } else {
          this.syncHideTimer = setTimeout(() => {
            this.syncHideTimer = -1;
            this.syncText = '';
            this.syncOffline = false;
            this.notify();
          }, waitMs);
        }
      }
    }
  }

  private clearSyncBannerImmediate(): void {
    if (this.syncShowTimer >= 0) {
      clearTimeout(this.syncShowTimer);
      this.syncShowTimer = -1;
    }
    if (this.syncHideTimer >= 0) {
      clearTimeout(this.syncHideTimer);
      this.syncHideTimer = -1;
    }
    this.syncText = '';
    this.syncOffline = false;
  }

  showToast(message: string, onUndo: (() => void) | null = null): void {
    if (this.toastTimer >= 0) {
      clearTimeout(this.toastTimer);
      this.toastTimer = -1;
    }
    this.toast = {
      message: message,
      canUndo: onUndo !== null,
      onUndo: onUndo ?? (() => {}),
    };
    this.notify();
    const durationMs: number = onUndo !== null ? 5000 : 2400;
    this.toastTimer = setTimeout(() => {
      this.toast = null;
      this.toastTimer = -1;
      this.notify();
    }, durationMs);
  }

  dismissToast(): void {
    if (this.toastTimer >= 0) {
      clearTimeout(this.toastTimer);
      this.toastTimer = -1;
    }
    this.toast = null;
    this.notify();
  }

  showProblem(message: string): void {
    this.problemAlert = message;
    this.notify();
  }

  dismissProblem(): void {
    this.problemAlert = '';
    this.notify();
  }

  // --- Boot & Engine Lifecycle ---

  async boot(
    ctx: common.UIAbilityContext,
    bundleLibDir: string,
    el2FilesDir: string,
    params: LaunchAutomationParams,
    tempDir: string = ''
  ): Promise<void> {
    this.abilityCtx = ctx;
    this.bundleLibDir = bundleLibDir;
    this.el2FilesDir = el2FilesDir;
    this.tempDir = tempDir.length > 0 ? tempDir : `${el2FilesDir}/tmp`;
    this.e2eAllowNoPin = params.e2eAllowNoPin;

    this.loadPrefsAndDrafts();

    if (params.deepLinkUri.length > 0) {
      this.pendingDeepLink = params.deepLinkUri;
    }

    if (params.autoDemo) {
      this.enterDemoMode();
      return;
    }

    this.loadCachedWorld();

    try {
      const masterKey = await ensureMasterFileKey(el2FilesDir);
      try {
        const rc = napi.coreSetFileKey(masterKey);
        if (rc !== 0) {
          throw new Error(`HermeshCoreSetFileKey returned ${rc}`);
        }
      } finally {
        for (let i = 0; i < masterKey.length; i++) {
          masterKey[i] = 0;
        }
      }

      const rawStart = napi.coreStart(bundleLibDir, `${el2FilesDir}/hermesh`);
      const parsed = JSON.parse(rawStart) as CoreStartJson;
      if (parsed.error && parsed.error.length > 0) {
        throw new Error(parsed.error);
      }
      this.screenSocket = parsed.screenSocket ?? '';
      this.coreToken = parsed.token ?? '';

      this.startNetworkMonitor();
      this.connectLiveEngine();

      if (params.e2eSetupRelay.length > 0 && this.engine !== null) {
        await this.engine.setupNewAccount(params.e2eSetupRelay, params.e2eSetupClaim);
      } else if (params.e2eJoinRelay.length > 0 && this.engine !== null) {
        const ticket = await this.engine.startJoinExisting(
          params.e2eJoinRelay,
          params.e2eJoinOwner,
          'HUAWEI HarmonyOS'
        );
        this.e2eJoinTicketJson = JSON.stringify(ticket);
        const enc = new util.TextEncoder();
        writeBinaryFileAtomic(`${el2FilesDir}/e2e-join-ticket.json`, enc.encodeInto(this.e2eJoinTicketJson));
      }

      this.dispatchLaunchNotificationParams(params);
      if (this.pendingDeepLink.length > 0) {
        const link = this.pendingDeepLink;
        this.pendingDeepLink = '';
        await this.handleDeepLinkUri(link);
      }
    } catch (err) {
      this.phase = 'Failed';
      this.bootError = err instanceof Error ? err.message : JSON.stringify(err);
      this.notify();
    }
  }

  private connectLiveEngine(): void {
    this.detachEngine();
    this.isDemo = false;
    const live = HermeshEngine.createLive(new NativeFfiTransport());
    this.engine = live;
    this.bindEngineStreams(live);
  }

  enterDemoMode(): void {
    this.detachEngine();
    this.isDemo = true;
    this.demoAppearanceMode = '';
    this.applyAppearanceMode();
    const demo = HermeshEngine.createDemo();
    this.engine = demo;
    this.phase = 'Ready';
    this.root = 'Her';
    this.activeTab = 'Her';
    this.selectedSessionId = '';
    this.rootSessionId = '';
    this.rootMachineId = '';
    this.routeStack = [];
    this.activeSheet = null;
    this.sheetBackHandler = null;
    this.accountSheetOpen = false;
    this.accountRouteStack = [];
    this.bindEngineStreams(demo);
    this.notify();
  }

  exitDemoMode(openScanner: boolean = false): void {
    if (!this.isDemo) {
      return;
    }
    this.detachEngine();
    this.isDemo = false;
    this.selectedSessionId = '';
    this.routeStack = [];
    this.activeSheet = null;
    this.accountSheetOpen = false;
    this.world = createEmptyWorldSnapshot();
    if (this.coreToken.length > 0) {
      this.connectLiveEngine();
      if (openScanner) {
        this.scanAndRouteQr();
      }
    } else if (this.abilityCtx !== null) {
      const emptyParams: LaunchAutomationParams = {
        autoDemo: false,
        e2eSetupRelay: '',
        e2eSetupClaim: '',
        e2eJoinRelay: '',
        e2eJoinOwner: '',
        e2eApproveMachine: '',
        e2eAllowNoPin: this.e2eAllowNoPin,
        deepLinkUri: '',
        notifySessionId: '',
        notifyMachineId: '',
        notifyPairingCode: '',
        notifyQuestionId: '',
        notifyItemId: '',
        notifyAnswerOption: '',
      };
      this.boot(this.abilityCtx, this.bundleLibDir, this.el2FilesDir, emptyParams, this.tempDir).then(() => {
        if (openScanner) {
          this.scanAndRouteQr();
        }
      });
    } else {
      this.phase = 'Onboarding';
      this.notify();
    }
  }

  private detachEngine(): void {
    if (this.herUnsub !== null) {
      this.herUnsub();
      this.herUnsub = null;
    }
    if (this.engine !== null) {
      this.engine.stop();
      this.engine = null;
    }
  }

  private bindEngineStreams(eng: HermeshEngine): void {
    const savedReadJson = this.getPref('sessions.readState', '');
    if (savedReadJson.length > 0) {
      eng.readTracker.loadFromJson(savedReadJson);
    }
    const rememberedHerEnv = this.getPref('her-env', '');
    if (rememberedHerEnv.length > 0) {
      eng.her.selectMachine(rememberedHerEnv);
    }
    this.herState = eng.her.getState();
    this.herUnsub = eng.her.subscribe((st: HerMainStateDto) => {
      this.herState = st;
      if (st.machineId.length > 0 && st.machineId !== this.getPref('her-env', '')) {
        this.setPref('her-env', st.machineId);
      }
      this.notify();
    });

    let initialRootPicked = false;
    eng.startWatching(
      (snapshot: WorldSnapshotDto) => {
        this.world = snapshot;
        const readJson = eng.readTracker.toJson();
        if (readJson.length > 2) {
          this.setPref('sessions.readState', readJson);
        }
        const readyNow = this.isDemo || (snapshot.status.initialized && !snapshot.status.signedOut);
        if (readyNow) {
          const wasOnboarding = this.phase !== 'Ready';
          this.phase = 'Ready';
          if (!initialRootPicked && !this.isDemo) {
            initialRootPicked = true;
            let anyHer = false;
            for (let i = 0; i < snapshot.machines.length; i++) {
              if (snapshot.machines[i].herEnabled) {
                anyHer = true;
                break;
              }
            }
            const herLater = this.getBoolPref('herLater', false);
            if (anyHer || !herLater) {
              this.root = 'Her';
              this.activeTab = 'Her';
            } else {
              this.root = 'Overview';
              this.activeTab = 'Overview';
            }
          }
          if (!this.isDemo && this.abilityCtx !== null) {
            setupNotificationSlotsAndPush(this.abilityCtx, this.el2FilesDir, eng);
            this.saveCachedWorld(snapshot);
          }
          if (wasOnboarding && this.pendingDeepLink.length > 0) {
            const link = this.pendingDeepLink;
            this.pendingDeepLink = '';
            this.handleDeepLinkUri(link);
          }
        } else {
          this.phase = 'Onboarding';
        }
        this.evaluateSyncLine(snapshot);
        this.notify();
      },
      (batch: SigningBatchDto) => {
        if (batch.refusalError.length > 0) {
          eng.rejectSigningBatch(batch.requestIds).catch(() => {});
          this.showProblem(batch.refusalError);
          return;
        }
        if (this.signingBusy || this.signingBatch !== null) {
          this.signingQueue.push(batch);
          return;
        }
        this.presentOrAutoApproveSigningBatch(batch);
      },
      (cancelledBatchId: string) => {
        const filtered: Array<SigningBatchDto> = [];
        for (let i = 0; i < this.signingQueue.length; i++) {
          if (this.signingQueue[i].batchId !== cancelledBatchId) {
            filtered.push(this.signingQueue[i]);
          }
        }
        this.signingQueue = filtered;
        if (this.signingBatch !== null && this.signingBatch.batchId === cancelledBatchId && !this.signingBusy) {
          this.signingBatch = null;
          this.signingError = '';
          this.setPrivacyScreen(false);
          this.notify();
        }
      }
    );
  }

  private isBatchCreateRootOnly(batch: SigningBatchDto): boolean {
    const eng = this.engine;
    if (eng === null || batch.requestIds.length === 0) return false;
    const payloads = eng.getSigningPayloads(batch.requestIds);
    if (payloads.length === 0) return false;
    for (let i = 0; i < payloads.length; i++) {
      if (!payloads[i].createRootKey || payloads[i].deleteRootKey === true) {
        return false;
      }
    }
    return true;
  }

  private presentOrAutoApproveSigningBatch(batch: SigningBatchDto): void {
    const silentRootCreate = this.isBatchCreateRootOnly(batch);
    const expectedNow = Date.now() <= this.expectedSigningUntilMs;
    if (silentRootCreate || batch.deleteOnly === true || this.e2eAllowNoPin || expectedNow) {
      this.signingBatch = batch;
      this.signingError = '';
      this.approveCurrentSigningBatch(silentRootCreate);
      return;
    }
    this.signingBatch = batch;
    this.signingError = '';
    this.setPrivacyScreen(true);
    this.notify();
  }

  async approveCurrentSigningBatch(silentNoPrompt: boolean = false): Promise<void> {
    const batch = this.signingBatch;
    const eng = this.engine;
    if (batch === null || eng === null || this.signingBusy) {
      return;
    }
    if (batch.refusalError.length > 0) {
      await this.cancelCurrentSigningBatch();
      return;
    }
    const activeBatchId = batch.batchId;
    this.signingBusy = true;
    this.signingError = '';
    if (!silentNoPrompt) {
      this.notify();
    }
    try {
      const payloads = eng.getSigningPayloads(batch.requestIds);
      const matchInfo =
        batch.deleteOnly === true || silentNoPrompt ? null : eng.computeBatchJoinMatch(batch.requestIds);
      const signed = await signBatchWithHuks(
        payloads,
        batch.reason,
        this.e2eAllowNoPin || batch.deleteOnly === true || silentNoPrompt
      );
      await eng.submitSignatures(signed);
      if (this.signingBatch !== null && this.signingBatch.batchId === activeBatchId) {
        this.signingBatch = null;
      }
      this.signingBusy = false;
      if (matchInfo !== null) {
        this.joinMatchOverlay = matchInfo;
      } else if (this.signingQueue.length === 0) {
        this.setPrivacyScreen(false);
      }
      if (this.signingQueue.length > 0 && this.signingBatch === null) {
        const nextBatch = this.signingQueue.shift()!;
        this.presentOrAutoApproveSigningBatch(nextBatch);
        return;
      }
      this.notify();
    } catch (err) {
      this.signingBusy = false;
      const msg = err instanceof Error ? err.message : JSON.stringify(err);
      this.signingError =
        msg === 'DEVICE_LOCK_REQUIRED'
          ? L('Set a screen lock PIN or biometric in HarmonyOS Settings to protect your Hermesh owner key.')
          : msg;
      this.notify();
    }
  }

  async cancelCurrentSigningBatch(): Promise<void> {
    const batch = this.signingBatch;
    const eng = this.engine;
    this.signingBatch = null;
    this.signingBusy = false;
    this.signingError = '';
    this.setPrivacyScreen(false);
    this.notify();
    if (batch !== null && eng !== null) {
      await eng.rejectSigningBatch(batch.requestIds);
    }
  }

  dismissJoinMatchOverlay(): void {
    this.joinMatchOverlay = null;
    this.setPrivacyScreen(false);
    this.notify();
  }

  async confirmOwnerBiometric(promptTitle: string): Promise<boolean> {
    if (this.isDemo) {
      return true;
    }
    try {
      return await confirmLocalDeviceOwner(promptTitle, this.e2eAllowNoPin);
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      this.showProblem(
        msg === 'DEVICE_LOCK_REQUIRED'
          ? L('Set a screen lock PIN or biometric in HarmonyOS Settings to protect your Hermesh owner key.')
          : msg
      );
      return false;
    }
  }

  openScreenControl(machineId: string, machineName: string, isLinux: boolean = false): void {
    this.activeScreen = { machineId: machineId, machineName: machineName, isLinux: isLinux };
    this.setKeepScreenOn(true);
    this.notify();
  }

  async openRemoteDesktopWithAuth(machineId: string, machineName: string, isLinux: boolean = false): Promise<void> {
    const ok = await this.confirmOwnerBiometric(L('Control %@', machineName));
    if (!ok) return;
    this.openScreenControl(machineId, machineName, isLinux);
  }

  closeScreenControl(): void {
    this.activeScreen = null;
    this.setKeepScreenOn(false);
    this.notify();
  }

  // --- External Browser, HTTP Loopback/Discovery, Hosted OAuth PKCE, Deep Links & Notification Actions ---

  async openExternalUrl(targetUrl: string): Promise<void> {
    if (this.abilityCtx === null || targetUrl.length === 0) return;
    try {
      const want: Want = {
        action: 'ohos.want.action.viewData',
        entities: ['entity.system.browsable'],
        uri: targetUrl,
      };
      await this.abilityCtx.startAbility(want);
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      this.showToast(msg);
    }
  }

  async fetchConsoleHttp(
    targetUrl: string,
    method: string = 'GET',
    headers: Record<string, string> = {},
    bodyBytes?: Uint8Array
  ): Promise<HerConsoleHttpResponseDto> {
    const client = http.createHttp();
    try {
      const reqMethod =
        method === 'POST'
          ? http.RequestMethod.POST
          : method === 'DELETE'
            ? http.RequestMethod.DELETE
            : http.RequestMethod.GET;
      const opts: http.HttpRequestOptions = {
        method: reqMethod,
        header: headers,
        expectDataType: http.HttpDataType.STRING,
        connectTimeout: 15000,
        readTimeout: 30000,
      };
      if (bodyBytes !== undefined && bodyBytes.byteLength > 0) {
        opts.extraData = bodyBytes.buffer.slice(bodyBytes.byteOffset, bodyBytes.byteOffset + bodyBytes.byteLength);
      }
      const res = await client.request(targetUrl, opts);
      const bodyStr = typeof res.result === 'string' ? res.result : JSON.stringify(res.result ?? '');
      return {
        status: res.responseCode,
        body: bodyStr,
      };
    } finally {
      client.destroy();
    }
  }

  async resolveCenterConnectUrl(centerUrl: string): Promise<string> {
    const clean = centerUrl.trim().replace(/\/+$/, '');
    try {
      const wellKnown = `${clean}/.well-known/hermesh.json`;
      const res = await this.fetchConsoleHttp(wellKnown, 'GET');
      return resolveConnectUrlFromWellKnown(clean, res.status, res.body);
    } catch {
      return clean;
    }
  }

  async startHostedOAuthSignIn(center: string = 'https://hermesh.io', resumeOwnerId: string = ''): Promise<void> {
    const rand = cryptoFramework.createRandom();
    const seed = new Uint8Array(rand.generateRandomSync(32).data);
    const pkce = createPkcePair(seed);
    this.pendingOAuthVerifier = pkce.verifier;
    this.pendingOAuthCenter = center.trim().length > 0 ? center.trim() : 'https://hermesh.io';
    this.pendingOAuthResuming = resumeOwnerId.length > 0;
    const owners: Array<string> = resumeOwnerId.length > 0 ? [resumeOwnerId] : [];
    const loginUrl = buildHostedLoginUrl(this.pendingOAuthCenter, pkce.challenge, owners, false);
    await this.openExternalUrl(loginUrl);
  }

  async handleDeepLinkUri(rawUri: string): Promise<void> {
    if (rawUri.trim().length === 0) return;
    const parsed = parseHermeshDeepLink(rawUri.trim());
    const eng = this.engine;
    if (eng === null) {
      this.pendingDeepLink = rawUri;
      return;
    }

    if (parsed.kind === 'pairing') {
      if (this.phase === 'Ready') {
        try {
          await eng.lookupPairingCode(parsed.code);
        } catch {
          // Lookup best-effort before opening pairing sheet
        }
        this.openSheet(createSheetEntry('Pairing', parsed.code));
      } else {
        this.pendingDeepLink = rawUri;
      }
      return;
    }

    if (parsed.kind === 'shareInvite') {
      if (this.phase === 'Ready') {
        const s = createSheetEntry('AcceptShare', parsed.url);
        s.extra = parsed.url;
        this.openSheet(s);
      } else {
        this.pendingDeepLink = rawUri;
      }
      return;
    }

    if (parsed.kind === 'wake') {
      if (this.phase === 'Ready') {
        try {
          await eng.openWakeLinkCode(parsed.code);
          this.openRoot('Grants');
        } catch (err) {
          this.showProblem(err instanceof Error ? err.message : String(err));
        }
      }
      return;
    }

    if (parsed.kind === 'joinInvite') {
      if (this.phase === 'Ready') {
        this.showToast(L('This iPhone has already joined'));
        return;
      }
      const switched = await this.tryResumeExistingProfile(parsed.owner);
      if (!switched) {
        this.onboardingJoinInvite = parsed;
        this.notify();
      }
      return;
    }

    if (parsed.kind === 'oauthJoin') {
      if (this.phase === 'Ready') return;
      const switched = await this.tryResumeExistingProfile(parsed.owner);
      if (!switched) {
        const relay = await this.resolveCenterConnectUrl(this.pendingOAuthCenter);
        this.onboardingJoinInvite = {
          kind: 'joinInvite',
          code: '',
          url: rawUri,
          relay: relay,
          owner: parsed.owner,
          key: '',
          name: '',
          account: parsed.account,
        };
        this.notify();
      }
      return;
    }

    if (parsed.kind === 'oauthLink') {
      if (this.phase === 'Ready') return;
      const relay = await this.resolveCenterConnectUrl(this.pendingOAuthCenter);
      if (this.pendingOAuthResuming) {
        try {
          await eng.signInAccount(parsed.code, this.pendingOAuthVerifier);
          this.phase = 'Ready';
          this.notify();
        } catch (err) {
          this.showProblem(err instanceof Error ? err.message : String(err));
        }
      } else {
        this.onboardingOAuthLinkCode = parsed.code;
        this.onboardingOAuthRelay = relay;
        this.notify();
      }
    }
  }

  private async tryResumeExistingProfile(ownerId: string): Promise<boolean> {
    if (this.engine === null || ownerId.length === 0) return false;
    try {
      const profiles = await this.engine.listProfiles();
      for (let i = 0; i < profiles.length; i++) {
        if (profiles[i].ownerId === ownerId) {
          const st = profiles[i].current ? this.world.status : await this.engine.switchProfile(profiles[i].id);
          if (!st.signedOut) {
            this.phase = 'Ready';
            this.notify();
            return true;
          }
          if (!st.hosted) {
            await this.engine.signInAccount();
            this.phase = 'Ready';
            this.notify();
            return true;
          }
          await this.startHostedOAuthSignIn(this.pendingOAuthCenter, ownerId);
          return true;
        }
      }
    } catch {
      // Fall back to fresh join flow
    }
    return false;
  }

  dispatchLaunchNotificationParams(params: LaunchAutomationParams): void {
    const eng = this.engine;
    if (eng === null) return;

    if (
      params.notifySessionId.length > 0 &&
      params.notifyQuestionId.length > 0 &&
      params.notifyAnswerOption.length > 0
    ) {
      const ans: QuestionStepAnswerInputDto = {
        itemId: params.notifyItemId,
        selectedOptions: [params.notifyAnswerOption],
        customText: '',
      };
      runWithTransientBackgroundTask('HermeshQuickAnswer', async () => {
        await eng.answerMultiStepQuestions(
          params.notifyMachineId,
          params.notifySessionId,
          params.notifyQuestionId,
          [ans],
          '',
          false
        );
      }).catch(() => {});
      return;
    }

    if (params.notifyPairingCode.length > 0) {
      this.openSheet(createSheetEntry('Pairing', params.notifyPairingCode));
    } else if (params.notifySessionId.length > 0) {
      this.openSessionById(params.notifySessionId, params.notifyMachineId, false);
    } else if (params.notifyMachineId.length > 0) {
      eng.her.selectMachine(params.notifyMachineId);
      this.openRoot('Her');
    }
  }

  // --- QR Scan / Generate & Photo / Document Pickers ---

  async scanQrCode(): Promise<string> {
    if (this.abilityCtx === null) return '';
    try {
      const opts: scanBarcode.ScanOptions = {
        scanTypes: [scanCore.ScanType.QR_CODE],
        enableMultiMode: false,
        enableAlbum: true,
      };
      const res = await scanBarcode.startScanForResult(this.abilityCtx, opts);
      return res.originalValue ?? '';
    } catch {
      return '';
    }
  }

  async scanAndRouteQr(): Promise<void> {
    const value = await this.scanQrCode();
    if (value.length > 0) {
      await this.handleDeepLinkUri(value);
    }
  }

  async generateQrPixelMap(content: string, sizePx: number = 512): Promise<image.PixelMap | null> {
    if (content.length === 0) return null;
    try {
      const opts: generateBarcode.CreateOptions = {
        scanType: scanCore.ScanType.QR_CODE,
        width: sizePx,
        height: sizePx,
      };
      return await generateBarcode.createBarcode(content, opts);
    } catch {
      return null;
    }
  }

  private copyUriToLocalTemp(uri: string): PickedLocalFileDto | null {
    try {
      const srcFile = fileIo.openSync(uri, fileIo.OpenMode.READ_ONLY);
      try {
        const stat = fileIo.statSync(srcFile.fd);
        if (stat.size <= 0 || stat.size > 64 * 1024 * 1024) {
          return null;
        }
        const ab = new ArrayBuffer(stat.size);
        fileIo.readSync(srcFile.fd, ab);
        const rawName = decodeURIComponent(uri.split('/').pop() ?? `file-${Date.now()}`);
        const safeName = rawName.replace(/[^A-Za-z0-9._\-\u4e00-\u9fa5]/g, '_');
        const dir = `${this.tempDir}/picked`;
        try {
          fileIo.mkdirSync(dir, true);
        } catch {
          // Directory already exists
        }
        const localPath = `${dir}/${Date.now()}-${safeName}`;
        const bytes = new Uint8Array(ab);
        writeBinaryFileAtomic(localPath, bytes);
        return {
          name: safeName,
          localPath: localPath,
          mimeType: guessMimeFromName(safeName),
          bytes: bytes,
        };
      } finally {
        fileIo.closeSync(srcFile);
      }
    } catch {
      return null;
    }
  }

  async pickPhotosFromLibrary(maxCount: number = 6): Promise<Array<PickedLocalFileDto>> {
    const out: Array<PickedLocalFileDto> = [];
    try {
      const photoPicker = new photoAccessHelper.PhotoViewPicker();
      const opts = new photoAccessHelper.PhotoSelectOptions();
      opts.MIMEType = photoAccessHelper.PhotoViewMIMETypes.IMAGE_TYPE;
      opts.maxSelectNumber = maxCount;
      const result = await photoPicker.select(opts);
      const uris = result.photoUris ?? [];
      for (let i = 0; i < uris.length; i++) {
        const item = this.copyUriToLocalTemp(uris[i]);
        if (item !== null) {
          out.push(item);
        }
      }
    } catch {
      // User cancelled or picker unavailable
    }
    return out;
  }

  async pickDocumentsFromSystem(maxCount: number = 5): Promise<Array<PickedLocalFileDto>> {
    const out: Array<PickedLocalFileDto> = [];
    try {
      const docPicker = new picker.DocumentViewPicker();
      const opts = new picker.DocumentSelectOptions();
      opts.maxSelectNumber = maxCount;
      const uris = await docPicker.select(opts);
      for (let i = 0; i < uris.length; i++) {
        const item = this.copyUriToLocalTemp(uris[i]);
        if (item !== null) {
          out.push(item);
        }
      }
    } catch {
      // User cancelled or picker unavailable
    }
    return out;
  }

  async saveBytesWithDocumentPicker(suggestedName: string, bytes: Uint8Array): Promise<boolean> {
    try {
      const docPicker = new picker.DocumentViewPicker();
      const opts = new picker.DocumentSaveOptions();
      opts.newFileNames = [suggestedName];
      const uris = await docPicker.save(opts);
      if (uris.length === 0) return false;
      const dst = fileIo.openSync(uris[0], fileIo.OpenMode.WRITE_ONLY | fileIo.OpenMode.TRUNC);
      try {
        fileIo.writeSync(dst.fd, bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength));
      } finally {
        fileIo.closeSync(dst);
      }
      return true;
    } catch {
      return false;
    }
  }

  // --- App Lifecycle & Network Monitor ---

  async wipeLocalDevice(): Promise<void> {
    this.detachEngine();
    await deleteAllHuksKeys(this.el2FilesDir);
    this.world = createEmptyWorldSnapshot();
    this.phase = 'Onboarding';
    this.notify();
  }

  onForeground(): void {
    if (!this.isDemo) {
      napi.coreResume();
    }
    if (this.engine !== null) {
      this.engine.her.resume();
      this.engine.reportForegroundActivity(true, true);
    }
  }

  onBackground(): void {
    this.backgroundEpoch += 1;
    if (this.engine !== null) {
      this.engine.her.pause();
      this.engine.reportForegroundActivity(false, true);
    }
    if (!this.isDemo) {
      napi.corePause();
    }
    this.notify();
  }

  private startNetworkMonitor(): void {
    if (this.netConn !== null) {
      return;
    }
    try {
      const nc = connection.createNetConnection();
      nc.register(() => {});
      nc.on('netAvailable', () => {
        napi.coreNetworkChanged();
      });
      nc.on('netCapabilitiesChange', (data: connection.NetCapabilityInfo) => {
        const bearers = data.netCap?.bearerTypes ?? [];
        let cellular = false;
        for (let i = 0; i < bearers.length; i++) {
          if (bearers[i] === connection.NetBearType.BEARER_CELLULAR) {
            cellular = true;
          }
        }
        napi.coreSetCellular(cellular);
      });
      nc.on('netConnectionPropertiesChange', () => {
        napi.corePathChanged();
      });
      nc.on('netLost', () => {
        napi.corePathChanged();
      });
      this.netConn = nc;
    } catch {
      // Network listener unavailable in restricted sandbox
    }
  }

  private saveCachedWorld(snapshot: WorldSnapshotDto): void {
    if (this.el2FilesDir.length === 0) {
      return;
    }
    try {
      const enc = new util.TextEncoder();
      const bytes = enc.encodeInto(JSON.stringify(snapshot));
      writeBinaryFileAtomic(`${this.el2FilesDir}/world.json`, bytes);
    } catch {
      // Cache write is best-effort
    }
  }

  private loadCachedWorld(): void {
    if (this.el2FilesDir.length === 0) {
      return;
    }
    try {
      const raw = readBinaryFile(`${this.el2FilesDir}/world.json`);
      if (raw !== null && raw.length > 2) {
        const dec = new util.TextDecoder('utf-8');
        const parsed = JSON.parse(dec.decodeToString(raw)) as WorldSnapshotDto;
        if (parsed.status && parsed.status.initialized && !parsed.status.signedOut) {
          this.world = parsed;
          this.phase = 'Ready';
          this.notify();
        }
      }
    } catch {
      // Ignore stale cache
    }
  }
}
