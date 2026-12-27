// Drawer/Rail Navigation, Overview Hub (NeedsDeck, RunningTiles, Canvas LinkMapView, Recently Finished / Through),
// Usage & Limits Sheet (Agent Limits + Stacked Bar Charts + 18x7 Weeks Heatmap), and Sessions Hub for HarmonyOS NEXT.

import { notificationManager } from '@kit.NotificationKit';
import {
  AgentLogoView,
  EnvironmentBadgeView,
  HermeshMarkView,
  HermeshPalette,
  HermeshSymbol,
  HerSmallCatView,
  LIGHT_PALETTE,
  MovingMarkView,
  rawfileIconForAgent,
  RunningWaveDotsView,
  SharedGitDeliveryGlyphView,
  triggerLightHaptic,
} from '../design/Theme';
import {
  AgentLimitBarDto,
  AgentLimitCardDto,
  ArchiveCheckResultDto,
  codingAgentTitle,
  currentBcp47Locale,
  currentLanguage,
  L,
  LinkMapBezierDto,
  LinkMapDto,
  LinkMapEdgeDto,
  LinkMapNodeDto,
  MachineDto,
  NeedCardDto,
  OverviewNeedsOptionsDto,
  PendingAcceptedShareDto,
  QuestionStepAnswerInputDto,
  SCRATCH_PROJECT,
  SessionCardDto,
  SessionListOptionsDto,
  SessionSectionDto,
  sessionsL,
  SessionTreeRowDto,
  SharedWithMeItemDto,
  SharingOverviewDto,
  UnreachableBannerDto,
  UsageBucketDto,
  UsageChoiceItemDto,
  UsageFactDto,
  UsageHeatmapCellDto,
  UsageMachineChoiceDto,
  UsageMeasureDto,
  UsagePartDto,
  UsageViewDto,
  WorldSnapshotDto,
} from '../gen/hermesh_sdk';
import {
  AppRouteEntry,
  AppSheetEntry,
  AppStore,
  createRouteEntry,
  createSheetEntry,
} from '../model/AppModel';

interface StringChoiceSpec {
  id: string;
  labelKey: string;
}

interface DrawerArchiveDialogState {
  row: SessionTreeRowDto;
  check: ArchiveCheckResultDto;
  showAllLocalFiles: boolean;
}

interface TokenUnitScale {
  scale: number;
  suffix: string;
}

const ZH_TOKEN_UNITS: Array<TokenUnitScale> = [
  { scale: 1000, suffix: '千' },
  { scale: 10000, suffix: '万' },
  { scale: 100000000, suffix: '亿' },
  { scale: 1000000000000, suffix: '万亿' },
];

const JA_TOKEN_UNITS: Array<TokenUnitScale> = [
  { scale: 1000, suffix: '千' },
  { scale: 10000, suffix: '万' },
  { scale: 100000000, suffix: '億' },
  { scale: 1000000000000, suffix: '兆' },
];

const KO_TOKEN_UNITS: Array<TokenUnitScale> = [
  { scale: 10000, suffix: '만' },
  { scale: 100000000, suffix: '억' },
  { scale: 1000000000000, suffix: '조' },
];

const DE_TOKEN_UNITS: Array<TokenUnitScale> = [
  { scale: 1000000, suffix: ' Mio.' },
  { scale: 1000000000, suffix: ' Mrd.' },
  { scale: 1000000000000, suffix: ' Bio.' },
];

const EN_TOKEN_UNITS: Array<TokenUnitScale> = [
  { scale: 1000000, suffix: 'M' },
  { scale: 1000000000, suffix: 'B' },
  { scale: 1000000000000, suffix: 'T' },
];

const SESSION_GROUP_SPECS: Array<StringChoiceSpec> = [
  { id: 'status', labelKey: 'By Status' },
  { id: 'date', labelKey: 'By Date' },
  { id: 'project', labelKey: 'By Project' },
  { id: 'agent', labelKey: 'By Agent' },
  { id: 'machine', labelKey: 'By Machine' },
];

const USAGE_RANGE_SPECS: Array<StringChoiceSpec> = [
  { id: 'today', labelKey: 'Today' },
  { id: 'week', labelKey: '7 Days' },
  { id: 'month', labelKey: '30 Days' },
];

const HOUR_AXIS_MARKS: Array<number> = [0, 6, 12, 18, 24];

interface ActiveAgentRailGroup {
  agent: string;
  title: string;
  monogram: string;
  hasWaiting: boolean;
  hasFailed: boolean;
  hasRunning: boolean;
  isSelected: boolean;
  sessions: Array<SessionCardDto>;
}

interface SessionGridRowPair {
  key: string;
  first: SessionCardDto;
  second: SessionCardDto | null;
}

interface BezierPoint2D {
  x: number;
  y: number;
}

interface ActiveFilterChipSpec {
  id: string;
  label: string;
}

interface StackedSegmentSpec {
  id: string;
  colorHex: string;
  heightVp: number;
}

function monogramForAgent(agent: string): string {
  const clean: string = agent.trim().toLowerCase();
  if (clean === 'claude' || clean === 'claude-code') return 'C';
  if (clean === 'codex') return 'Cx';
  if (clean === 'antigravity') return 'A';
  if (clean === 'cursor') return 'Cu';
  if (clean === 'opencode') return 'Oc';
  if (clean === 'her') return 'H';
  return agent.trim().length > 0 ? agent.trim().slice(0, 1).toUpperCase() : 'H';
}

function resolveAgentIconPath(rawIdOrLabel: string): string {
  const trimmed: string = rawIdOrLabel.trim();
  if (trimmed.length === 0) {
    return '';
  }
  const direct: string = rawfileIconForAgent(trimmed);
  if (direct.length > 0) {
    return direct;
  }
  const firstWord: string = trimmed.split(/[\s/._-]+/)[0] ?? '';
  if (firstWord.length > 0) {
    return rawfileIconForAgent(firstWord);
  }
  return '';
}

function formatLocalizedTokensText(rawCount: number): string {
  const n: number = Math.max(0, Math.trunc(rawCount));
  if (n < 1000) {
    return `${n}`;
  }
  const rawLang: string = currentLanguage().toLowerCase();
  const dashIdx: number = rawLang.search(/[-_]/);
  const lang: string = dashIdx > 0 ? rawLang.slice(0, dashIdx) : rawLang;
  if (lang === 'ko' && n < 10000) {
    return `${Math.trunc(n / 1000)},${`${n % 1000}`.padStart(3, '0')}`;
  }
  let cjkUnits: Array<TokenUnitScale> | null = null;
  if (lang === 'zh') {
    cjkUnits = ZH_TOKEN_UNITS;
  } else if (lang === 'ja') {
    cjkUnits = JA_TOKEN_UNITS;
  } else if (lang === 'ko') {
    cjkUnits = KO_TOKEN_UNITS;
  }
  if (cjkUnits === null && n < 1000000) {
    return `${Math.trunc(n / 1000)}K`;
  }
  const units: Array<TokenUnitScale> =
    cjkUnits !== null ? cjkUnits : lang === 'de' ? DE_TOKEN_UNITS : EN_TOKEN_UNITS;
  let chosen: TokenUnitScale = units[0];
  for (let i: number = 0; i < units.length; i++) {
    const next: TokenUnitScale = units[i];
    if (n < next.scale - Math.trunc(chosen.scale / 20)) {
      break;
    }
    chosen = next;
  }
  if (chosen.suffix === 'M' || chosen.suffix === ' Mio.') {
    const numStr: string = (
      n % 1000000 === 250000 ? `${Math.trunc(n / 1000000)}.2` : (n / 1000000).toFixed(1)
    ).replace(/\.0$/, '');
    return `${lang === 'de' ? numStr.replace('.', ',') : numStr}${chosen.suffix}`;
  }
  const tenths: number = Math.trunc(
    (n + Math.trunc(chosen.scale / 20)) / Math.trunc(chosen.scale / 10)
  );
  const formatted: string = `${tenths / 10}`;
  return `${lang === 'de' ? formatted.replace('.', ',') : formatted}${chosen.suffix}`;
}

function formatDayAxisMonthDay(
  bucketIdx: number,
  totalBuckets: number,
  fallbackLabel: string
): string {
  const now: Date = new Date();
  const d: Date = new Date(
    now.getFullYear(),
    now.getMonth(),
    now.getDate() - (Math.max(1, totalBuckets) - 1 - bucketIdx)
  );
  try {
    return new Intl.DateTimeFormat(currentBcp47Locale(), {
      month: 'short',
      day: 'numeric',
    }).format(d);
  } catch {
    const commaIdx: number = fallbackLabel.indexOf(',');
    if (commaIdx > 0) {
      return fallbackLabel.slice(0, commaIdx).trim();
    }
    return fallbackLabel;
  }
}

function formatSessionPlaceLine(projectId: string, machineName: string): string {
  const projLabel: string =
    projectId === SCRATCH_PROJECT ? L('Temporary Workspace') : projectId.trim();
  if (projLabel.length > 0 && machineName.trim().length > 0) {
    return `${projLabel} · ${machineName}`;
  }
  if (projLabel.length > 0) {
    return projLabel;
  }
  return machineName;
}

function fillRoundedRect(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  w: number,
  h: number,
  r: number
): void {
  const radius: number = Math.max(0, Math.min(r, w / 2, h / 2));
  ctx.beginPath();
  ctx.moveTo(x + radius, y);
  ctx.lineTo(x + w - radius, y);
  ctx.arcTo(x + w, y, x + w, y + radius, radius);
  ctx.lineTo(x + w, y + h - radius);
  ctx.arcTo(x + w, y + h, x + w - radius, y + h, radius);
  ctx.lineTo(x + radius, y + h);
  ctx.arcTo(x, y + h, x, y + h - radius, radius);
  ctx.lineTo(x, y + radius);
  ctx.arcTo(x, y, x + radius, y, radius);
  ctx.closePath();
  ctx.fill();
}

function formatTimerClock(totalSeconds: number): string {
  const safe: number = Math.max(0, Math.floor(totalSeconds));
  const hrs: number = Math.floor(safe / 3600);
  const mins: number = Math.floor((safe % 3600) / 60);
  const secs: number = safe % 60;
  const secStr: string = secs < 10 ? `0${secs}` : `${secs}`;
  if (hrs > 0) {
    const minStr: string = mins < 10 ? `0${mins}` : `${mins}`;
    return `${hrs}:${minStr}:${secStr}`;
  }
  return `${mins}:${secStr}`;
}

function evalCubicBezier(curve: LinkMapBezierDto, t: number): BezierPoint2D {
  const u: number = 1 - t;
  const tt: number = t * t;
  const uu: number = u * u;
  const uuu: number = uu * u;
  const ttt: number = tt * t;
  const x: number =
    uuu * curve.fromX + 3 * uu * t * curve.c1X + 3 * u * tt * curve.c2X + ttt * curve.toX;
  const y: number =
    uuu * curve.fromY + 3 * uu * t * curve.c1Y + 3 * u * tt * curve.c2Y + ttt * curve.toY;
  const pt: BezierPoint2D = { x: x, y: y };
  return pt;
}

function evalWayPoint(toHub: LinkMapBezierDto, fromHub: LinkMapBezierDto, phase: number): BezierPoint2D {
  const clamped: number = Math.max(0, Math.min(1, phase));
  if (clamped < 0.46) {
    return evalCubicBezier(toHub, clamped / 0.46);
  }
  if (clamped <= 0.54) {
    const k: number = (clamped - 0.46) / 0.08;
    const pt: BezierPoint2D = {
      x: toHub.toX + (fromHub.fromX - toHub.toX) * k,
      y: toHub.toY + (fromHub.fromY - toHub.toY) * k,
    };
    return pt;
  }
  return evalCubicBezier(fromHub, (clamped - 0.54) / 0.46);
}

function hexWithAlpha(hexColor: string, alpha: number): string {
  const clean: string = hexColor.startsWith('#') ? hexColor.slice(1) : hexColor;
  const rgb: string = clean.length === 8 ? clean.slice(2) : clean;
  if (rgb.length !== 6) {
    return hexColor;
  }
  const r: number = Number.parseInt(rgb.slice(0, 2), 16);
  const g: number = Number.parseInt(rgb.slice(2, 4), 16);
  const b: number = Number.parseInt(rgb.slice(4, 6), 16);
  const a: number = Math.max(0, Math.min(1, alpha));
  return `rgba(${r}, ${g}, ${b}, ${a.toFixed(3)})`;
}

function hasAnyHerMachine(world: WorldSnapshotDto): boolean {
  for (let i: number = 0; i < world.machines.length; i++) {
    if (world.machines[i].herEnabled) {
      return true;
    }
  }
  return false;
}

function computeHerUnreadCount(): number {
  const opts = AppStore.instance.herState.availableMachines;
  let total: number = 0;
  for (let i: number = 0; i < opts.length; i++) {
    total += opts[i].unreadCount;
  }
  return total;
}

function accountSubtitleLine(world: WorldSnapshotDto): string {
  const who: string =
    world.status.hosted && world.status.account.length > 0
      ? world.status.account
      : world.status.hosted
        ? L('Hermesh service')
        : L('Your own server');
  const conn: string = world.status.relayConnected ? L('Connected') : L('Not connected');
  return `${who} · ${conn}`;
}

function lowestAgentLimitSubtitle(): string {
  const eng = AppStore.instance.getEngine();
  if (eng === null) {
    return '';
  }
  const cards: Array<AgentLimitCardDto> = eng.getAgentLimits();
  let bestCard: AgentLimitCardDto | null = null;
  for (let i: number = 0; i < cards.length; i++) {
    if (cards[i].hasLowWindow) {
      if (bestCard === null || cards[i].lowestLeftPercent < bestCard.lowestLeftPercent) {
        bestCard = cards[i];
      }
    }
  }
  if (bestCard === null) {
    return '';
  }
  return L('%@ %lld%% left', bestCard.agentTitle, bestCard.lowestLeftPercent);
}

function hostedAccountInitial(world: WorldSnapshotDto): string {
  const acc: string = world.status.account.trim();
  if (acc.length > 0) {
    return acc.slice(0, 1).toUpperCase();
  }
  return '';
}

function personInitialText(name: string): string {
  const trimmed: string = name.trim();
  if (trimmed.length > 0) {
    return trimmed.slice(0, 1).toUpperCase();
  }
  return '?';
}

@Component
struct AccountAvatarBadgeView {
  @Prop world: WorldSnapshotDto = AppStore.instance.world;
  @Prop sizeVp: number = 44;

  build() {
    Stack({ alignContent: Alignment.Center }) {
      // iOS AccountPicture 3-stop cyan-blue-purple linear gradient (#0891B2 -> #2E6BF0 -> #6E3DF0)
      Row()
        .width(this.sizeVp)
        .height(this.sizeVp)
        .borderRadius(this.sizeVp / 2)
        .linearGradient({
          direction: GradientDirection.RightBottom,
          colors: [
            ['#0891B2', 0.0],
            ['#2E6BF0', 0.5],
            ['#6E3DF0', 1.0],
          ],
        })

      if (this.world.status.hosted) {
        if (hostedAccountInitial(this.world).length > 0) {
          Text(hostedAccountInitial(this.world))
            .fontSize(Math.round(this.sizeVp * 0.4))
            .fontWeight(FontWeight.Bold)
            .fontColor('#FFFFFF')
        } else {
          HermeshSymbol({
            name: 'person.fill',
            sizeVp: Math.round(this.sizeVp * 0.46),
            color: '#FFFFFF',
          })
        }

        if (this.world.status.accountAvatarUrl.startsWith('https://')) {
          Image(this.world.status.accountAvatarUrl)
            .width(this.sizeVp)
            .height(this.sizeVp)
            .borderRadius(this.sizeVp / 2)
            .objectFit(ImageFit.Cover)
        }
      } else {
        HermeshSymbol({
          name: 'server.rack',
          sizeVp: Math.round(this.sizeVp * 0.46),
          color: '#FFFFFF',
        })
      }
    }
    .width(this.sizeVp)
    .height(this.sizeVp)
    .borderRadius(this.sizeVp / 2)
    .clip(true)
  }
}

// ============================================================================
// 1. DrawerSidebarView
// ============================================================================

@Component
export struct DrawerSidebarView {
  @Prop world: WorldSnapshotDto = AppStore.instance.world;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State rootName: string = AppStore.instance.root;
  @State routeDepth: number = AppStore.instance.routeStack.length;
  @State selectedSessionId: string = AppStore.instance.selectedSessionId;
  @State wideLayout: boolean = AppStore.instance.wideLayout;
  @State sidebarExpanded: boolean = AppStore.instance.isSidebarExpanded();
  @State herUnreadCount: number = computeHerUnreadCount();
  @State attentionCount: number = AppStore.instance.attentionCount();

  // View Options persisted in AppStore prefs (unified with SessionsHubView)
  @State grouping: string = 'status';
  @State sortBase: string = 'default';
  @State newestFirst: boolean = true;
  @State showMetadata: boolean = false;
  @State nestSubtasks: boolean = true;
  @State showArchived: boolean = false;
  @State viewMenuOpen: boolean = false;
  @State accountMenuOpen: boolean = false;

  @State collapsedSections: Array<string> = [];
  @State expandedSections: Array<string> = [];
  @State expandedParents: Array<string> = [];
  @State loadingOlder: boolean = false;

  // Long-press / context menu & confirmation dialogs for Drawer session rows
  @State actionMenuRow: SessionTreeRowDto | null = null;
  @State renameModalRow: SessionTreeRowDto | null = null;
  @State renameDraftTitle: string = '';
  @State archiveDialog: DrawerArchiveDialogState | null = null;
  @State checkingArchiveId: string = '';
  @State deleteConfirmRow: SessionTreeRowDto | null = null;

  private unsubscribeStore: (() => void) | null = null;

  aboutToAppear(): void {
    const legacyGroup: string = AppStore.instance.getPref('sessions.group', 'status');
    const unifiedGroup: string = AppStore.instance.getPref('sessions.grouping', legacyGroup);
    if (
      unifiedGroup === 'status' ||
      unifiedGroup === 'date' ||
      unifiedGroup === 'project' ||
      unifiedGroup === 'agent' ||
      unifiedGroup === 'machine'
    ) {
      this.grouping = unifiedGroup;
    }
    this.parseSavedSort(AppStore.instance.getPref('sessions.sort', 'default'));
    this.showMetadata = AppStore.instance.getBoolPref('sessions.drawerMetadata', false);
    this.nestSubtasks = AppStore.instance.getBoolPref('sessions.nest', true);
    this.showArchived = AppStore.instance.getBoolPref('sessions.showArchived', false);
    this.syncStoreState();
    this.unsubscribeStore = AppStore.instance.subscribe(() => {
      this.syncStoreState();
    });
  }

  aboutToDisappear(): void {
    if (this.unsubscribeStore !== null) {
      this.unsubscribeStore();
      this.unsubscribeStore = null;
    }
  }

  private drawerBgHex(): string {
    return this.palette.isDark ? '#121212' : '#FFFFFF';
  }

  private openSearchSheet(): void {
    triggerLightHaptic();
    const searchSheet: AppSheetEntry = createSheetEntry('Search');
    AppStore.instance.openSheet(searchSheet);
  }

  private openUsageLimitsSheet(): void {
    triggerLightHaptic();
    this.accountMenuOpen = false;
    const sheet: AppSheetEntry = createSheetEntry('UsageLimits');
    AppStore.instance.openSheet(sheet);
  }

  private requestDeleteFromActionMenu(row: SessionTreeRowDto): void {
    const target: SessionTreeRowDto = row;
    this.actionMenuRow = null;
    this.deleteConfirmRow = target;
  }

  private expandArchiveLocalFiles(dlg: DrawerArchiveDialogState): void {
    const expanded: DrawerArchiveDialogState = {
      row: dlg.row,
      check: dlg.check,
      showAllLocalFiles: true,
    };
    this.archiveDialog = expanded;
  }

  private parseSavedSort(raw: string): void {
    const clean: string = raw.trim().toLowerCase();
    const isAsc: boolean = clean.endsWith('_asc');
    const base: string = clean.replace(/_(asc|desc)$/, '');
    if (base === 'created' || base === 'updated' || base === 'default') {
      this.sortBase = base;
    } else {
      this.sortBase = 'default';
    }
    this.newestFirst = !isAsc;
  }

  private effectiveSortPrefValue(): string {
    return this.newestFirst ? this.sortBase : `${this.sortBase}_asc`;
  }

  private syncStoreState(): void {
    const s: AppStore = AppStore.instance;
    this.rootName = s.root;
    this.routeDepth = s.routeStack.length;
    this.selectedSessionId = s.selectedSessionId;
    this.wideLayout = s.wideLayout;
    this.sidebarExpanded = s.isSidebarExpanded();
    this.herUnreadCount = computeHerUnreadCount();
    this.attentionCount = s.attentionCount();
    const latestGroup: string = s.getPref('sessions.grouping', this.grouping);
    if (
      (latestGroup === 'status' ||
        latestGroup === 'date' ||
        latestGroup === 'project' ||
        latestGroup === 'agent' ||
        latestGroup === 'machine') &&
      latestGroup !== this.grouping
    ) {
      this.grouping = latestGroup;
    }
  }

  private setGroupingMode(mode: string): void {
    this.grouping = mode;
    this.expandedSections = [];
    AppStore.instance.setPref('sessions.grouping', mode);
  }

  private setSortBaseMode(mode: string): void {
    this.sortBase = mode;
    AppStore.instance.setPref('sessions.sort', this.effectiveSortPrefValue());
  }

  private setSortNewestFirst(newest: boolean): void {
    this.newestFirst = newest;
    AppStore.instance.setPref('sessions.sort', this.effectiveSortPrefValue());
  }

  private toggleDrawerMetadata(): void {
    const next: boolean = !this.showMetadata;
    this.showMetadata = next;
    AppStore.instance.setBoolPref('sessions.drawerMetadata', next);
  }

  private toggleNestSubtasks(): void {
    const next: boolean = !this.nestSubtasks;
    this.nestSubtasks = next;
    AppStore.instance.setBoolPref('sessions.nest', next);
  }

  private toggleShowArchived(): void {
    const next: boolean = !this.showArchived;
    this.showArchived = next;
    AppStore.instance.setBoolPref('sessions.showArchived', next);
  }

  private sortLabel(id: string): string {
    if (id === 'created') return L('Created');
    if (id === 'updated') return L('Last Active');
    return this.grouping === 'status'
      ? L('Default (In Progress by Created)')
      : L('Default (by Last Active)');
  }

  private sessionSections(): Array<SessionSectionDto> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return [];
    }
    const sortVal: string = this.effectiveSortPrefValue();
    const opts: SessionListOptionsDto = {
      grouping: this.grouping,
      sort: sortVal,
      sortMode: sortVal,
      newestFirst: this.newestFirst,
      nest: this.nestSubtasks,
      showArchived: this.showArchived,
    };
    return eng.getSessionSections(
      opts,
      this.expandedSections,
      this.expandedParents,
      this.selectedSessionId
    );
  }

  private sharingOverview(): SharingOverviewDto | null {
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return null;
    }
    const ov: SharingOverviewDto = eng.getSharingOverview();
    if (ov.sharedWithMe.length === 0 && ov.pendingAccepted.length === 0) {
      return null;
    }
    return ov;
  }

  private isSectionOpen(sectionKey: string): boolean {
    return this.collapsedSections.indexOf(sectionKey) < 0;
  }

  private toggleSectionCollapsed(sectionKey: string): void {
    const idx: number = this.collapsedSections.indexOf(sectionKey);
    if (idx >= 0) {
      const next: Array<string> = [];
      for (let i: number = 0; i < this.collapsedSections.length; i++) {
        if (i !== idx) {
          next.push(this.collapsedSections[i]);
        }
      }
      this.collapsedSections = next;
    } else {
      this.collapsedSections = this.collapsedSections.concat([sectionKey]);
    }
  }

  private expandSectionMore(sectionKey: string): void {
    if (this.expandedSections.indexOf(sectionKey) < 0) {
      this.expandedSections = this.expandedSections.concat([sectionKey]);
    }
  }

  private isParentTreeShut(sessionId: string): boolean {
    return this.expandedParents.indexOf(`collapsed:${sessionId}`) >= 0;
  }

  private toggleParentTree(sessionId: string): void {
    const tag: string = `collapsed:${sessionId}`;
    const idx: number = this.expandedParents.indexOf(tag);
    if (idx >= 0) {
      const next: Array<string> = [];
      for (let i: number = 0; i < this.expandedParents.length; i++) {
        if (i !== idx) {
          next.push(this.expandedParents[i]);
        }
      }
      this.expandedParents = next;
    } else {
      const next: Array<string> = [];
      for (let i: number = 0; i < this.expandedParents.length; i++) {
        if (this.expandedParents[i] !== sessionId) {
          next.push(this.expandedParents[i]);
        }
      }
      next.push(tag);
      this.expandedParents = next;
    }
  }

  private expandParentChildren(sessionId: string): void {
    if (this.expandedParents.indexOf(sessionId) < 0) {
      this.expandedParents = this.expandedParents.concat([sessionId]);
    }
  }

  private async handleLoadOlderSessions(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.loadingOlder) {
      return;
    }
    this.loadingOlder = true;
    try {
      await eng.loadOlderSessions();
    } catch {
      // Best-effort older page load
    } finally {
      this.loadingOlder = false;
    }
  }

  private openTreeRow(row: SessionTreeRowDto): void {
    triggerLightHaptic();
    if (row.isHer && row.parentSessionId.length === 0) {
      const eng = AppStore.instance.getEngine();
      if (eng !== null && row.machineId.length > 0) {
        eng.her.selectMachine(row.machineId);
      }
      AppStore.instance.openRoot('Her');
      return;
    }
    AppStore.instance.openSessionById(row.sessionId, row.machineId, true);
  }

  private isMachineOffline(machineId: string): boolean {
    for (let i: number = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === machineId) {
        return !this.world.machines[i].online && !this.world.machines[i].local;
      }
    }
    return true;
  }

  private urgentDotColor(mark: string): string {
    if (mark === 'waiting') return this.palette.indicatorOrange;
    if (mark === 'failed') return this.palette.danger;
    if (mark === 'unread') return this.palette.brandAccent;
    return this.palette.brandAccent;
  }

  private findMachineById(machineId: string): MachineDto | null {
    for (let i: number = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === machineId) {
        return this.world.machines[i];
      }
    }
    return null;
  }

  private machinePlatformForSection(sec: SessionSectionDto): string {
    const m: MachineDto | null = this.findMachineById(sec.key);
    return m !== null && m.platform.length > 0 ? m.platform : 'macos';
  }

  private isMachineSectionOnline(sec: SessionSectionDto): boolean {
    const m: MachineDto | null = this.findMachineById(sec.key);
    return m !== null ? m.online || m.local : false;
  }

  private rowGitGlyphState(row: SessionTreeRowDto): string {
    if (row.gitPrState === 'merged') {
      return 'merged';
    }
    if (row.gitMarkKind === 'pr') {
      return 'pr_open';
    }
    return 'pushed';
  }

  private rowGitGlyphColor(row: SessionTreeRowDto): string {
    if (row.gitPrState === 'merged') {
      return this.palette.gitMerged;
    }
    if (row.gitPrState === 'draft' || row.gitPrState === 'closed') {
      return this.palette.inkSecondary;
    }
    return this.palette.gitAdd;
  }

  private sharedItemSubtitle(item: SharedWithMeItemDto): string {
    const parts: Array<string> = [];
    if (item.sharerName.trim().length > 0) {
      parts.push(item.sharerName.trim());
    }
    if (item.projectId.trim().length > 0) {
      parts.push(
        item.projectId === SCRATCH_PROJECT ? L('Temporary Workspace') : item.projectId.trim()
      );
    }
    if (!item.online) {
      parts.push(L('Offline'));
    }
    return parts.join(' · ');
  }

  private async toggleRowPin(row: SessionTreeRowDto): Promise<void> {
    this.actionMenuRow = null;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    triggerLightHaptic();
    try {
      await eng.setSessionPinned(row.machineId, row.sessionId, !row.pinned);
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private openRenameDialog(row: SessionTreeRowDto): void {
    this.actionMenuRow = null;
    this.renameDraftTitle = row.title;
    this.renameModalRow = row;
  }

  private async submitRenameRow(): Promise<void> {
    const target: SessionTreeRowDto | null = this.renameModalRow;
    const nextTitle: string = this.renameDraftTitle.trim();
    this.renameModalRow = null;
    if (target === null || nextTitle.length === 0 || nextTitle === target.title) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    triggerLightHaptic();
    try {
      await eng.updateSessionConfig(target.machineId, target.sessionId, nextTitle);
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private async handleArchiveRequest(row: SessionTreeRowDto): Promise<void> {
    this.actionMenuRow = null;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    triggerLightHaptic();

    if (row.status === 'archived') {
      try {
        await eng.archiveSessionTree(row.machineId, row.sessionId, false, 0, []);
        AppStore.instance.showToast(L('Unarchived “%@”', row.title));
      } catch (err) {
        AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
      }
      return;
    }

    if (!row.isArchivable && row.isActive) {
      return;
    }

    this.checkingArchiveId = row.sessionId;
    try {
      const check: ArchiveCheckResultDto = await eng.checkSessionArchive(row.machineId, row.sessionId);
      this.checkingArchiveId = '';
      if (check.uncommittedFiles > 0 || check.localFiles.length > 0 || check.childCount > 0) {
        const dlg: DrawerArchiveDialogState = {
          row: row,
          check: check,
          showAllLocalFiles: false,
        };
        this.archiveDialog = dlg;
        return;
      }
      await this.executeArchive(row, []);
    } catch (err) {
      this.checkingArchiveId = '';
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private async executeArchive(row: SessionTreeRowDto, deleteFiles: Array<string>): Promise<void> {
    this.archiveDialog = null;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    try {
      await eng.archiveSessionTree(row.machineId, row.sessionId, true, 6, deleteFiles);
      const targetMachineId: string = row.machineId;
      const targetSessionId: string = row.sessionId;
      AppStore.instance.showToast(L('Archived “%@”', row.title), () => {
        const liveEng = AppStore.instance.getEngine();
        if (liveEng !== null) {
          liveEng.archiveSessionTree(targetMachineId, targetSessionId, false, 0, []);
        }
      });
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private async confirmDeleteSession(row: SessionTreeRowDto): Promise<void> {
    this.deleteConfirmRow = null;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    triggerLightHaptic();
    try {
      await eng.deleteSession(row.machineId, row.sessionId);
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private visibleLocalFiles(dlg: DrawerArchiveDialogState): Array<string> {
    if (dlg.showAllLocalFiles) {
      return dlg.check.localFiles;
    }
    return dlg.check.localFiles.slice(0, 5);
  }

  private deleteDialogBody(row: SessionTreeRowDto): string {
    if (row.branch.length > 0) {
      return L(
        'Its record, conversation and worktree are deleted for good. The agent’s changes stay on the branch %@.',
        row.branch
      );
    }
    return L('Its record and conversation are deleted for good.');
  }

  private archiveChildDialogTitle(row: SessionTreeRowDto, count: number): string {
    if (count === 1) {
      return L('Archive “%@” and %lld task?', row.title, 1);
    }
    return L('Archive “%@” and %lld tasks?', row.title, count);
  }

  private archiveChildDialogBody(count: number): string {
    if (count === 1) {
      return L(
        'The %lld task it sent will be archived too, releasing its worktree while keeping changes on its branch. You can unarchive them later.',
        1
      );
    }
    return L(
      'The %lld tasks it sent will be archived too, releasing their worktrees while keeping changes on their branches. You can unarchive them later.',
      count
    );
  }

  build() {
    Stack({ alignContent: Alignment.BottomStart }) {
      Column() {
        // Top row: Hermesh Mark + Wordmark + 44x44 Search button (+ 44x44 Collapse button on wide screens)
        Row({ space: 8 }) {
          Row({ space: 9 }) {
            HermeshMarkView({ sizeVp: 22, isDark: this.palette.isDark })
            Image($rawfile('icons/brand_wordmark.svg'))
              .width(87)
              .height(15.5)
              .fillColor(this.palette.ink)
              .objectFit(ImageFit.Contain)
          }
          .alignItems(VerticalAlign.Center)

          Blank()

          Row() {
            HermeshSymbol({
              name: 'magnifyingglass',
              sizeVp: 18,
              color: this.palette.ink,
            })
          }
          .width(44)
          .height(44)
          .borderRadius(22)
          .backgroundColor(this.palette.surfaceElevated)
          .border({ width: 0.5, color: this.palette.border })
          .justifyContent(FlexAlign.Center)
          .accessibilityDescription(L('Search'))
          .onClick(() => {
            this.openSearchSheet();
          })

          if (this.wideLayout) {
            Row() {
              HermeshSymbol({
                name: 'sidebar.left',
                sizeVp: 18,
                color: this.palette.ink,
              })
            }
            .width(44)
            .height(44)
            .borderRadius(22)
            .backgroundColor(this.palette.surfaceElevated)
            .border({ width: 0.5, color: this.palette.border })
            .justifyContent(FlexAlign.Center)
            .onClick(() => {
              triggerLightHaptic();
              if (this.sidebarExpanded) {
                AppStore.instance.setMenuRail(true);
              } else {
                AppStore.instance.setDrawerOpen(false);
              }
            })
          }
        }
        .width('100%')
        .padding({ left: 22, right: 16, top: 8, bottom: 12 })

        // Main scrollable navigation & sessions list (never bleeds behind pinned bottom footer)
        Scroll() {
          Column({ space: 2 }) {
            // Root rows: New (hidden in wide side-by-side mode where '+' lives on bottom-right footer), Her, Overview
            if (!this.sidebarExpanded) {
              Row() {
                Row({ space: 12 }) {
                  Row() {
                    HermeshSymbol({
                      name: 'plus',
                      sizeVp: 18,
                      color: this.palette.ink,
                    })
                  }
                  .width(28)
                  .justifyContent(FlexAlign.Center)

                  Text(L('New'))
                    .fontSize(16)
                    .fontWeight(FontWeight.Regular)
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)
                }
                .width('100%')
                .height(48)
                .padding({ left: 16, right: 16 })
                .backgroundColor(
                  this.rootName === 'NewSession' && this.routeDepth === 0
                    ? this.palette.surfaceElevated
                    : 'transparent'
                )
                .borderRadius(999)
                .onClick(() => {
                  triggerLightHaptic();
                  AppStore.instance.openRoot('NewSession');
                })
              }
              .width('100%')
              .padding({ left: 10, right: 10 })
            }

            // Her root row (HerSmallCatView + brandAccent unread dot)
            Row() {
              Row({ space: 12 }) {
                Row() {
                  HerSmallCatView({ sizeVp: 20, strokeHex: this.palette.ink })
                }
                .width(28)
                .justifyContent(FlexAlign.Center)

                Text('Her')
                  .fontSize(16)
                  .fontWeight(FontWeight.Regular)
                  .fontColor(this.palette.ink)
                  .layoutWeight(1)

                if (!hasAnyHerMachine(this.world)) {
                  Text(L('Not on'))
                    .fontSize(12.5)
                    .fontColor(this.palette.inkSecondary)
                } else if (this.herUnreadCount > 0) {
                  Row()
                    .width(9)
                    .height(9)
                    .borderRadius(4.5)
                    .backgroundColor(this.palette.brandAccent)
                }
              }
              .width('100%')
              .height(48)
              .padding({ left: 16, right: 16 })
              .backgroundColor(
                this.rootName === 'Her' && this.routeDepth === 0
                  ? this.palette.surfaceElevated
                  : 'transparent'
              )
              .borderRadius(999)
              .onClick(() => {
                triggerLightHaptic();
                AppStore.instance.openRoot('Her');
              })
            }
            .width('100%')
            .padding({ left: 10, right: 10 })

            // Overview root row (gauge icon + indicatorOrange attention dot)
            Row() {
              Row({ space: 12 }) {
                Row() {
                  HermeshSymbol({
                    name: 'gauge',
                    sizeVp: 19,
                    color: this.palette.ink,
                  })
                }
                .width(28)
                .justifyContent(FlexAlign.Center)

                Text(L('Overview'))
                  .fontSize(16)
                  .fontWeight(FontWeight.Regular)
                  .fontColor(this.palette.ink)
                  .layoutWeight(1)

                if (this.attentionCount > 0) {
                  Row()
                    .width(9)
                    .height(9)
                    .borderRadius(4.5)
                    .backgroundColor(this.palette.indicatorOrange)
                }
              }
              .width('100%')
              .height(48)
              .padding({ left: 16, right: 16 })
              .backgroundColor(
                this.rootName === 'Overview' && this.routeDepth === 0
                  ? this.palette.surfaceElevated
                  : 'transparent'
              )
              .borderRadius(999)
              .onClick(() => {
                triggerLightHaptic();
                AppStore.instance.openRoot('Overview');
              })
            }
            .width('100%')
            .padding({ left: 10, right: 10 })

            // Sessions heading + plain borderless/backgroundless View Options button in inkSecondary
            Row() {
              Text(L('Sessions'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .layoutWeight(1)

              Row() {
                HermeshSymbol({
                  name: 'arrow.up.arrow.down',
                  sizeVp: 15,
                  color: this.viewMenuOpen ? this.palette.brandAccent : this.palette.inkSecondary,
                })
              }
              .width(44)
              .height(44)
              .justifyContent(FlexAlign.Center)
              .accessibilityDescription(L('View Options'))
              .onClick(() => {
                triggerLightHaptic();
                this.viewMenuOpen = !this.viewMenuOpen;
                this.accountMenuOpen = false;
              })
            }
            .width('100%')
            .padding({ left: 26, right: 14, top: 4 })

            // Grouped & nested session sections
            ForEach(
              this.sessionSections(),
              (sec: SessionSectionDto) => {
                this.renderSessionSection(sec)
              },
              (sec: SessionSectionDto) =>
                `sec-${sec.key}-${sec.rows.length}-${sec.hiddenCount}-${sec.urgentMark}-${this.isSectionOpen(sec.key)}-${this.showMetadata}`
            )

            // Shared with Me section
            if (this.sharingOverview() !== null) {
              this.renderSharedWithMeSection(this.sharingOverview()!)
            }

            // Empty / Older sessions footer
            this.renderSessionsFooter()
          }
          .width('100%')
          .padding({ bottom: 12 })
        }
        .width('100%')
        .layoutWeight(1)
        .align(Alignment.Top)

        // Dedicated pinned bottom footer bar BELOW Scroll() so list rows never collide with avatar
        Row() {
          Row() {
            AccountAvatarBadgeView({ world: this.world, sizeVp: 44 })
          }
          .width(44)
          .height(44)
          .borderRadius(22)
          .onClick(() => {
            triggerLightHaptic();
            this.accountMenuOpen = !this.accountMenuOpen;
            this.viewMenuOpen = false;
          })

          Blank()

          if (this.sidebarExpanded) {
            Row() {
              HermeshSymbol({
                name: 'plus',
                sizeVp: 19,
                color:
                  this.rootName === 'NewSession' && this.routeDepth === 0
                    ? this.palette.brandAccent
                    : this.palette.ink,
                strokeWidth: 2.0,
              })
            }
            .width(44)
            .height(44)
            .borderRadius(22)
            .backgroundColor(this.palette.surfaceElevated)
            .border({ width: 0.5, color: this.palette.border })
            .justifyContent(FlexAlign.Center)
            .accessibilityDescription(L('New'))
            .onClick(() => {
              triggerLightHaptic();
              AppStore.instance.openRoot('NewSession');
            })
          }
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 8, bottom: 10 })
        .backgroundColor(this.drawerBgHex())
      }
      .width('100%')
      .height('100%')

      // Floating View Options popover card + outside-tap dismiss backdrop (never pushes scroll content down)
      if (this.viewMenuOpen) {
        Stack({ alignContent: Alignment.TopEnd }) {
          Column()
            .width('100%')
            .height('100%')
            .onClick(() => {
              this.viewMenuOpen = false;
            })

          Column() {
            this.renderViewOptionsPanel()
          }
          .margin({
            top: this.sidebarExpanded ? 172 : 222,
            left: 16,
            right: 14,
          })
        }
        .width('100%')
        .height('100%')
      }

      // Account menu popup + outside-tap backdrop
      if (this.accountMenuOpen) {
        Stack({ alignContent: Alignment.BottomStart }) {
          Column()
            .width('100%')
            .height('100%')
            .onClick(() => {
              this.accountMenuOpen = false;
            })

          Column() {
            this.renderAccountPopupMenu()
          }
          .margin({ left: 16, bottom: 62 })
        }
        .width('100%')
        .height('100%')
      }

      if (this.actionMenuRow !== null) {
        this.renderDrawerRowActionModal(this.actionMenuRow!)
      }

      if (this.renameModalRow !== null) {
        this.renderDrawerRenameModal(this.renameModalRow!)
      }

      if (this.archiveDialog !== null) {
        this.renderDrawerArchiveConfirmModal(this.archiveDialog!)
      }

      if (this.deleteConfirmRow !== null) {
        this.renderDrawerDeleteConfirmModal(this.deleteConfirmRow!)
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.drawerBgHex())
  }

  @Builder
  renderViewOptionsPanel() {
    Scroll() {
      Column({ space: 10 }) {
        Text(L('View Options'))
          .fontSize(12)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.inkSecondary)

        // Group options
        Text(L('Group'))
          .fontSize(11.5)
          .fontColor(this.palette.inkTertiary)
        Flex({ wrap: FlexWrap.Wrap }) {
          ForEach(
            SESSION_GROUP_SPECS,
            (g: StringChoiceSpec) => {
              Text(L(g.labelKey))
                .fontSize(12)
                .fontWeight(this.grouping === g.id ? FontWeight.Bold : FontWeight.Regular)
                .fontColor(this.grouping === g.id ? '#FFFFFF' : this.palette.ink)
                .backgroundColor(
                  this.grouping === g.id ? this.palette.brandAccent : this.palette.surfaceElevated
                )
                .borderRadius(999)
                .border({
                  width: 0.5,
                  color: this.grouping === g.id ? this.palette.brandAccent : this.palette.border,
                })
                .padding({ left: 10, right: 10, top: 5, bottom: 5 })
                .margin({ right: 6, bottom: 6 })
                .onClick(() => {
                  triggerLightHaptic();
                  this.setGroupingMode(g.id);
                })
            },
            (g: StringChoiceSpec) => `grp-${g.id}-${this.grouping}`
          )
        }

        // Sort By options
        Text(L('Sort By'))
          .fontSize(11.5)
          .fontColor(this.palette.inkTertiary)
        Column({ space: 2 }) {
          Row() {
            Text(this.sortLabel('default'))
              .fontSize(13)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            if (this.sortBase === 'default') {
              HermeshSymbol({
                name: 'checkmark',
                sizeVp: 14,
                color: this.palette.brandAccent,
                strokeWidth: 2.2,
              })
            }
          }
          .width('100%')
          .height(30)
          .onClick(() => {
            triggerLightHaptic();
            this.setSortBaseMode('default');
          })

          Row() {
            Text(this.sortLabel('created'))
              .fontSize(13)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            if (this.sortBase === 'created') {
              HermeshSymbol({
                name: 'checkmark',
                sizeVp: 14,
                color: this.palette.brandAccent,
                strokeWidth: 2.2,
              })
            }
          }
          .width('100%')
          .height(30)
          .onClick(() => {
            triggerLightHaptic();
            this.setSortBaseMode('created');
          })

          Row() {
            Text(this.sortLabel('updated'))
              .fontSize(13)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            if (this.sortBase === 'updated') {
              HermeshSymbol({
                name: 'checkmark',
                sizeVp: 14,
                color: this.palette.brandAccent,
                strokeWidth: 2.2,
              })
            }
          }
          .width('100%')
          .height(30)
          .onClick(() => {
            triggerLightHaptic();
            this.setSortBaseMode('updated');
          })
        }

        // Order options (Newest First / Oldest First via *_asc suffix)
        Text(L('Order'))
          .fontSize(11.5)
          .fontColor(this.palette.inkTertiary)
        Column({ space: 2 }) {
          Row() {
            Text(L('Newest First'))
              .fontSize(13)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            if (this.newestFirst) {
              HermeshSymbol({
                name: 'checkmark',
                sizeVp: 14,
                color: this.palette.brandAccent,
                strokeWidth: 2.2,
              })
            }
          }
          .width('100%')
          .height(30)
          .onClick(() => {
            triggerLightHaptic();
            this.setSortNewestFirst(true);
          })

          Row() {
            Text(L('Oldest First'))
              .fontSize(13)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            if (!this.newestFirst) {
              HermeshSymbol({
                name: 'checkmark',
                sizeVp: 14,
                color: this.palette.brandAccent,
                strokeWidth: 2.2,
              })
            }
          }
          .width('100%')
          .height(30)
          .onClick(() => {
            triggerLightHaptic();
            this.setSortNewestFirst(false);
          })
        }

        Row().width('100%').height(0.5).backgroundColor(this.palette.border)

        // Show options (Metadata default false, Nest subtasks, Show Archived)
        Text(L('Show'))
          .fontSize(11.5)
          .fontColor(this.palette.inkTertiary)

        Row() {
          Text(L('Metadata'))
            .fontSize(13)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
          if (this.showMetadata) {
            HermeshSymbol({
              name: 'checkmark',
              sizeVp: 14,
              color: this.palette.brandAccent,
              strokeWidth: 2.2,
            })
          }
        }
        .width('100%')
        .height(30)
        .onClick(() => {
          triggerLightHaptic();
          this.toggleDrawerMetadata();
        })

        Row() {
          Text(L('Nest subtasks'))
            .fontSize(13)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
          if (this.nestSubtasks) {
            HermeshSymbol({
              name: 'checkmark',
              sizeVp: 14,
              color: this.palette.brandAccent,
              strokeWidth: 2.2,
            })
          }
        }
        .width('100%')
        .height(30)
        .onClick(() => {
          triggerLightHaptic();
          this.toggleNestSubtasks();
        })

        Row() {
          Text(L('Show Archived'))
            .fontSize(13)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
          if (this.showArchived) {
            HermeshSymbol({
              name: 'checkmark',
              sizeVp: 14,
              color: this.palette.brandAccent,
              strokeWidth: 2.2,
            })
          }
        }
        .width('100%')
        .height(30)
        .onClick(() => {
          triggerLightHaptic();
          this.toggleShowArchived();
        })
      }
      .width('100%')
      .padding(14)
      .alignItems(HorizontalAlign.Start)
    }
    .width(276)
    .constraintSize({ maxHeight: 420 })
    .scrollBar(BarState.Off)
    .backgroundColor(this.palette.isDark ? '#242429' : '#FFFFFF')
    .borderRadius(16)
    .border({ width: 0.5, color: this.palette.border })
    .shadow({ radius: 22, color: 'rgba(0, 0, 0, 0.22)', offsetX: 0, offsetY: 6 })
    .onClick(() => {})
  }

  @Builder
  renderSessionSection(sec: SessionSectionDto) {
    Column({ space: 0 }) {
      // Collapsible header + scoped '+' button
      Row({ space: 6 }) {
        Row({ space: 5 }) {
          if (sec.grouping === 'machine' && this.findMachineById(sec.key) !== null) {
            EnvironmentBadgeView({
              platform: this.machinePlatformForSection(sec),
              machineName: sec.title,
              online: this.isMachineSectionOnline(sec),
              sizeVp: 16,
              tiled: false,
              showDot: true,
              isDark: this.palette.isDark,
            })
          }

          Text(sec.title)
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })

          Row() {
            HermeshSymbol({
              name: 'chevron.down',
              sizeVp: 11,
              color: this.palette.inkTertiary,
              strokeWidth: 2.1,
            })
          }
          .rotate({ angle: this.isSectionOpen(sec.key) ? 0 : -90 })
          .animation({ duration: 180, curve: Curve.FastOutSlowIn })

          if (!this.isSectionOpen(sec.key) && sec.urgentMark.length > 0) {
            Blank()
            if (sec.urgentMark === 'running') {
              RunningWaveDotsView({
                widthVp: 15,
                heightVp: 11,
                dotSizeVp: 3.2,
                color: this.palette.brandAccent,
              })
            } else {
              Row()
                .width(8)
                .height(8)
                .borderRadius(4)
                .backgroundColor(this.urgentDotColor(sec.urgentMark))
            }
          }
        }
        .layoutWeight(1)
        .height(32)
        .onClick(() => {
          triggerLightHaptic();
          this.toggleSectionCollapsed(sec.key);
        })

        if (sec.canStartScoped) {
          Row() {
            HermeshSymbol({
              name: 'plus',
              sizeVp: 13.5,
              color: this.palette.inkSecondary,
              strokeWidth: 2.0,
            })
          }
          .width(32)
          .height(32)
          .borderRadius(16)
          .justifyContent(FlexAlign.Center)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.openRoot(
              'NewSession',
              sec.targetMachineId,
              sec.targetProjectId,
              sec.targetAgent,
              sec.targetAgent === 'her'
            );
          })
        }
      }
      .width('100%')
      .padding({ left: 26, right: 12, top: 8, bottom: 2 })

      if (this.isSectionOpen(sec.key)) {
        if (sec.rows.length === 0) {
          Text(L('None right now'))
            .fontSize(13)
            .fontColor(this.palette.inkTertiary)
            .padding({ left: 26, right: 16, top: 6, bottom: 6 })
        } else {
          Column({ space: 0 }) {
            ForEach(
              sec.rows,
              (row: SessionTreeRowDto) => {
                Column({ space: 0 }) {
                  this.renderSessionTreeRow(row)
                  if (
                    row.indentLevel === 0 &&
                    row.hiddenChildCount > 0 &&
                    !this.isParentTreeShut(row.sessionId)
                  ) {
                    this.renderShowMoreRow(row.hiddenChildCount, true, () => {
                      this.expandParentChildren(row.sessionId);
                    })
                  }
                }
              },
              (row: SessionTreeRowDto) =>
                `tree-row-${sec.key}-${row.sessionId}-${row.status}-${row.unread}-${row.pinned}-${row.timeText}-${row.collapsedMark}-${row.gitMarkKind}-${row.gitPrState}-${this.showMetadata}-${this.isParentTreeShut(row.sessionId)}`
            )
          }
          .width('100%')
        }

        if (sec.hiddenCount > 0) {
          this.renderShowMoreRow(sec.hiddenCount, false, () => {
            this.expandSectionMore(sec.key);
          })
        }
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderSessionTreeRow(row: SessionTreeRowDto) {
    Flex({ direction: FlexDirection.Row, alignItems: ItemAlign.Stretch }) {
      // Continuous 100%-height 1.5vp child subtask vertical tree spine when indentLevel > 0
      if (row.indentLevel > 0) {
        Row() {
          Row()
            .width(1.5)
            .height('100%')
            .backgroundColor(hexWithAlpha(this.palette.ink, 0.14))
        }
        .width(26)
        .padding({ left: 18 })
        .flexShrink(0)
      }

      // Main session pill (titles flush-left; parent subtask twist chevron on trailing right edge)
      Stack({ alignContent: this.showMetadata ? Alignment.TopEnd : Alignment.End }) {
        Column({ space: 2 }) {
          Row({ space: 8 }) {
            if (row.isHer && !this.showMetadata) {
              HerSmallCatView({
                sizeVp: row.indentLevel > 0 ? 17 : 19,
                strokeHex:
                  row.status === 'archived' ? this.palette.inkTertiary : this.palette.inkSecondary,
              })
            }

            Text(row.title)
              .fontSize(row.indentLevel > 0 ? 14 : 15)
              .fontWeight(row.unread ? FontWeight.Medium : FontWeight.Regular)
              .fontColor(
                row.status === 'archived' ? this.palette.inkSecondary : this.palette.ink
              )
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)

            if (row.pendingProposals > 0) {
              Text(`${row.pendingProposals}`)
                .fontSize(11)
                .fontWeight(FontWeight.Bold)
                .fontFeature('"tnum" 1')
                .fontColor(this.palette.indicatorOrange)
                .padding({ left: 6, right: 6, top: 1, bottom: 1 })
                .backgroundColor(this.palette.warningSoft)
                .borderRadius(999)
            }

            if (this.checkingArchiveId === row.sessionId) {
              LoadingProgress()
                .width(14)
                .height(14)
                .color(this.palette.inkSecondary)
            } else {
              this.renderRowStatusMark(row)
            }

            if (row.indentLevel === 0 && row.childCount > 0 && this.nestSubtasks) {
              // Reserve trailing width for the right-edge twist chevron button
              Row().width(18).height(1)
            }
          }
          .width('100%')

          if (this.showMetadata) {
            Row({ space: 6 }) {
              if (row.isHer) {
                HerSmallCatView({
                  sizeVp: 13.5,
                  strokeHex: this.palette.inkSecondary,
                })
              }

              Text(row.subtitle)
                .fontSize(11.5)
                .fontColor(row.isFailed ? this.palette.danger : this.palette.inkSecondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .layoutWeight(1)

              Text(row.timeText)
                .fontSize(11)
                .fontFeature('"tnum" 1')
                .fontColor(this.palette.inkTertiary)
            }
            .width('100%')
          }
        }
        .width('100%')
        .constraintSize({ minHeight: row.indentLevel > 0 ? 38 : 44 })
        .justifyContent(FlexAlign.Center)
        .padding({
          left: row.indentLevel > 0 ? 12 : 16,
          right: 16,
          top: this.showMetadata ? 7 : 9,
          bottom: this.showMetadata ? 7 : 9,
        })
        .backgroundColor(
          this.selectedSessionId === row.sessionId ? this.palette.surfaceElevated : 'transparent'
        )
        .borderRadius(999)
        .onClick(() => {
          this.openTreeRow(row);
        })
        .gesture(
          LongPressGesture().onAction(() => {
            triggerLightHaptic();
            this.actionMenuRow = row;
          })
        )
        .onMouse((event: MouseEvent) => {
          if (event.button === MouseButton.Right && event.action === MouseAction.Press) {
            triggerLightHaptic();
            this.actionMenuRow = row;
          }
        })

        // Trailing right-edge parent subtask twist chevron
        if (row.indentLevel === 0 && row.childCount > 0 && this.nestSubtasks) {
          Row() {
            Row() {
              HermeshSymbol({
                name: 'chevron.down',
                sizeVp: 11.5,
                color: this.palette.inkSecondary,
                strokeWidth: 2.1,
              })
            }
            .rotate({ angle: this.isParentTreeShut(row.sessionId) ? -90 : 0 })
            .animation({ duration: 180, curve: Curve.FastOutSlowIn })
          }
          .width(34)
          .height(this.showMetadata ? 38 : 44)
          .justifyContent(FlexAlign.Center)
          .onClick(() => {
            triggerLightHaptic();
            this.toggleParentTree(row.sessionId);
          })
        }
      }
      .width(row.indentLevel > 0 ? 'calc(100% - 26vp)' : '100%')
    }
    .width('100%')
    .padding({ left: 10, right: 10 })
  }

  @Builder
  renderRowStatusMark(row: SessionTreeRowDto) {
    if (row.collapsedMark.length > 0) {
      Row()
        .width(9)
        .height(9)
        .borderRadius(4.5)
        .backgroundColor(this.urgentDotColor(row.collapsedMark))
    } else if (row.status === 'waiting') {
      Row()
        .width(9)
        .height(9)
        .borderRadius(4.5)
        .backgroundColor(this.palette.indicatorOrange)
    } else if (row.status === 'failed' || row.isFailed) {
      Row()
        .width(9)
        .height(9)
        .borderRadius(4.5)
        .backgroundColor(this.palette.danger)
    } else if (row.status === 'unknown') {
      HermeshSymbol({
        name: this.isMachineOffline(row.machineId) ? 'wifi.slash' : 'wifi.exclamationmark',
        sizeVp: 15,
        color: this.isMachineOffline(row.machineId)
          ? this.palette.inkSecondary
          : this.palette.indicatorOrange,
      })
    } else if (row.status === 'running' || row.isActive) {
      RunningWaveDotsView({
        widthVp: row.indentLevel > 0 ? 14 : 16,
        heightVp: row.indentLevel > 0 ? 11 : 12,
        dotSizeVp: row.indentLevel > 0 ? 3.2 : 3.8,
        color: this.palette.brandAccent,
      })
    } else if (row.unread) {
      Row()
        .width(9)
        .height(9)
        .borderRadius(4.5)
        .backgroundColor(this.palette.brandAccent)
    } else if (row.gitMarkKind === 'pr' || row.gitMarkKind === 'branch') {
      Row() {
        SharedGitDeliveryGlyphView({
          state: this.rowGitGlyphState(row),
          sizeVp: 15,
          color: this.rowGitGlyphColor(row),
          isDark: this.palette.isDark,
        })
      }
      .opacity(
        row.status === 'archived'
          ? 0.52
          : this.selectedSessionId === row.sessionId
            ? 0.88
            : 0.74
      )
    }
  }

  @Builder
  renderShowMoreRow(hiddenCount: number, isChild: boolean, onTap: () => void) {
    Flex({ direction: FlexDirection.Row, alignItems: ItemAlign.Stretch }) {
      if (isChild) {
        Row() {
          Row()
            .width(1.5)
            .height('100%')
            .backgroundColor(hexWithAlpha(this.palette.ink, 0.14))
        }
        .width(26)
        .padding({ left: 18 })
        .flexShrink(0)
      }
      Row() {
        Text(L('Show more (%lld)', hiddenCount))
          .fontSize(12.5)
          .fontFeature('"tnum" 1')
          .fontColor(this.palette.inkSecondary)
      }
      .width(isChild ? 'calc(100% - 26vp)' : '100%')
      .constraintSize({ minHeight: 34 })
      .padding({ left: isChild ? 12 : 16, right: 16, top: 7, bottom: 7 })
      .borderRadius(999)
    }
    .width('100%')
    .padding({ left: 10, right: 10 })
    .onClick(() => {
      triggerLightHaptic();
      onTap();
    })
  }

  @Builder
  renderPersonAvatar(name: string, avatarUrl: string, sizeVp: number) {
    Stack({ alignContent: Alignment.Center }) {
      Row() {
        Text(personInitialText(name))
          .fontSize(Math.max(10, Math.round(sizeVp * 0.48)))
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.inkSecondary)
      }
      .width(sizeVp)
      .height(sizeVp)
      .borderRadius(sizeVp / 2)
      .backgroundColor(this.palette.surfaceElevated)
      .border({ width: 0.5, color: this.palette.border })
      .justifyContent(FlexAlign.Center)

      if (avatarUrl.startsWith('https://')) {
        Image(avatarUrl)
          .width(sizeVp)
          .height(sizeVp)
          .borderRadius(sizeVp / 2)
          .objectFit(ImageFit.Cover)
      }
    }
    .width(sizeVp)
    .height(sizeVp)
    .borderRadius(sizeVp / 2)
    .clip(true)
  }

  @Builder
  renderSharedWithMeSection(ov: SharingOverviewDto) {
    Column({ space: 4 }) {
      Text(L('Shared with Me'))
        .fontSize(12)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.palette.inkSecondary)
        .padding({ left: 26, right: 16, top: 14, bottom: 2 })

      ForEach(
        ov.sharedWithMe,
        (item: SharedWithMeItemDto) => {
          Row() {
            Row({ space: 10 }) {
              this.renderPersonAvatar(item.sharerName, item.sharerAvatarUrl, 22)

              Column({ space: 1 }) {
                Text(item.title.length > 0 ? item.title : L('%@’s session', item.sharerName))
                  .fontSize(14.5)
                  .fontWeight(FontWeight.Regular)
                  .fontColor(this.palette.ink)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                Text(this.sharedItemSubtitle(item))
                  .fontSize(11.5)
                  .fontColor(this.palette.inkSecondary)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)
            }
            .width('100%')
            .constraintSize({ minHeight: 44 })
            .padding({ left: 16, right: 16, top: 7, bottom: 7 })
            .backgroundColor(
              this.selectedSessionId === item.sessionId ? this.palette.surfaceElevated : 'transparent'
            )
            .borderRadius(999)
            .onClick(() => {
              triggerLightHaptic();
              AppStore.instance.openSessionById(item.sessionId, item.machineId, true);
            })
          }
          .width('100%')
          .padding({ left: 10, right: 10 })
        },
        (item: SharedWithMeItemDto) =>
          `shared-${item.shareId}-${item.online}-${item.projectId}-${this.selectedSessionId === item.sessionId}`
      )

      ForEach(
        ov.pendingAccepted,
        (pend: PendingAcceptedShareDto) => {
          Row() {
            Row({ space: 10 }) {
              this.renderPersonAvatar(pend.sharerName, '', 22)

              Column({ space: 1 }) {
                Text(L('%@’s session', pend.sharerName))
                  .fontSize(14.5)
                  .fontColor(this.palette.inkSecondary)
                  .maxLines(1)
                Text(L('Waiting for %@ to confirm', pend.sharerName))
                  .fontSize(11.5)
                  .fontColor(this.palette.inkTertiary)
                  .maxLines(1)
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)
            }
            .width('100%')
            .constraintSize({ minHeight: 44 })
            .padding({ left: 16, right: 16, top: 7, bottom: 7 })
          }
          .width('100%')
          .padding({ left: 10, right: 10 })
        },
        (pend: PendingAcceptedShareDto) => `pend-sh-${pend.offerId}`
      )
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderSessionsFooter() {
    Column({ space: 6 }) {
      if (this.world.hasMoreSessions) {
        Text(this.loadingOlder ? L('Loading earlier sessions…') : L('Load earlier tasks'))
          .fontSize(12.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.loadingOlder ? this.palette.inkSecondary : this.palette.brandAccent)
          .padding({ top: 12, bottom: 8 })
          .onClick(() => {
            triggerLightHaptic();
            this.handleLoadOlderSessions();
          })
      } else if (this.sessionSections().length === 0 && this.world.loaded) {
        Column({ space: 4 }) {
          Text(L('No sessions yet'))
            .fontSize(14)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.inkSecondary)
          Text(L('Give Her something to do. The sessions she sends to agents show up here.'))
            .fontSize(12.5)
            .lineHeight(17)
            .fontColor(this.palette.inkTertiary)
            .textAlign(TextAlign.Center)
        }
        .padding({ left: 28, right: 28, top: 28 })
      } else if (this.sessionSections().length > 0) {
        Row({ space: 4 }) {
          Text(L('No earlier sessions ·'))
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
          Text(this.showArchived ? L('Hide Archived') : L('Show Archived'))
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .onClick(() => {
              triggerLightHaptic();
              this.toggleShowArchived();
            })
        }
        .padding({ top: 12, bottom: 8 })
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Center)
  }

  @Builder
  renderAccountPopupMenu() {
    Column({ space: 2 }) {
      Row({ space: 10 }) {
        Column({ space: 2 }) {
          Text(L('Usage and Limits'))
            .fontSize(14)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
          if (lowestAgentLimitSubtitle().length > 0) {
            Text(lowestAgentLimitSubtitle())
              .fontSize(11.5)
              .fontFeature('"tnum" 1')
              .fontColor(this.palette.indicatorOrange)
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        HermeshSymbol({
          name: 'chart.bar',
          sizeVp: 17,
          color: this.palette.inkSecondary,
        })
      }
      .width('100%')
      .padding({ left: 14, right: 14, top: 11, bottom: 11 })
      .onClick(() => {
        this.openUsageLimitsSheet();
      })

      Row().width('100%').height(0.5).backgroundColor(this.palette.border)

      Row({ space: 10 }) {
        Column({ space: 2 }) {
          Text(L('Settings'))
            .fontSize(14)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
          Text(accountSubtitleLine(this.world))
            .fontSize(11.5)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        HermeshSymbol({
          name: 'gearshape',
          sizeVp: 17,
          color: this.palette.inkSecondary,
        })
      }
      .width('100%')
      .padding({ left: 14, right: 14, top: 11, bottom: 11 })
      .onClick(() => {
        triggerLightHaptic();
        this.accountMenuOpen = false;
        AppStore.instance.openAccountSettings();
      })
    }
    .width(236)
    .backgroundColor(this.palette.isDark ? '#242429' : '#FFFFFF')
    .borderRadius(16)
    .border({ width: 0.5, color: this.palette.border })
    .shadow({ radius: 20, color: 'rgba(0, 0, 0, 0.20)', offsetX: 0, offsetY: 6 })
  }

  @Builder
  renderDrawerActionItem(
    symbolName: string,
    label: string,
    destructive: boolean,
    disabled: boolean,
    onTap: () => void
  ) {
    Row({ space: 12 }) {
      HermeshSymbol({
        name: symbolName,
        sizeVp: 17,
        color: disabled
          ? this.palette.inkTertiary
          : destructive
            ? this.palette.danger
            : this.palette.inkSecondary,
      })

      Text(label)
        .fontSize(15)
        .fontWeight(FontWeight.Medium)
        .fontColor(
          disabled
            ? this.palette.inkTertiary
            : destructive
              ? this.palette.danger
              : this.palette.ink
        )
        .layoutWeight(1)
    }
    .width('100%')
    .height(46)
    .padding({ left: 14, right: 14 })
    .borderRadius(13)
    .backgroundColor(destructive ? this.palette.dangerSoft : this.palette.surfaceElevated)
    .opacity(disabled ? 0.55 : 1.0)
    .onClick(() => {
      if (!disabled) {
        triggerLightHaptic();
        onTap();
      }
    })
  }

  @Builder
  renderDrawerRowActionModal(row: SessionTreeRowDto) {
    Column() {
      Column({ space: 8 }) {
        // 36x4vp top drag grabber pill
        Row() {
          Row()
            .width(36)
            .height(4)
            .borderRadius(2)
            .backgroundColor(hexWithAlpha(this.palette.ink, 0.2))
        }
        .width('100%')
        .padding({ bottom: 4 })
        .justifyContent(FlexAlign.Center)

        // Session preview header with full-bleed AgentLogoView
        Row({ space: 10 }) {
          AgentLogoView({
            agentId: row.isHer ? 'her' : row.agent,
            sizeVp: 24,
            isDark: this.palette.isDark,
          })

          Column({ space: 2 }) {
            Text(row.title)
              .fontSize(15)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .maxLines(2)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .width('100%')

            if (row.subtitle.length > 0 || row.timeText.length > 0) {
              Text(
                row.subtitle.length > 0 && row.timeText.length > 0
                  ? `${row.subtitle} · ${row.timeText}`
                  : row.subtitle.length > 0
                    ? row.subtitle
                    : row.timeText
              )
                .fontSize(12)
                .fontFeature('"tnum" 1')
                .fontColor(this.palette.inkSecondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .width('100%')
            }
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .padding({ left: 2, right: 2, bottom: 4 })
        .alignItems(VerticalAlign.Top)

        if (row.status !== 'archived' && row.indentLevel === 0) {
          this.renderDrawerActionItem(
            row.pinned ? 'pin.slash' : 'pin',
            row.pinned ? L('Unpin') : L('Pin'),
            false,
            false,
            () => {
              this.toggleRowPin(row);
            }
          )
        }

        this.renderDrawerActionItem('pencil', L('Rename'), false, false, () => {
          this.openRenameDialog(row);
        })

        if (row.status === 'archived') {
          this.renderDrawerActionItem('archivebox', L('Unarchive'), false, false, () => {
            this.handleArchiveRequest(row);
          })
        } else {
          this.renderDrawerActionItem(
            'archivebox',
            row.childCount > 0 ? L('Archive…') : L('Archive'),
            false,
            !row.isArchivable,
            () => {
              this.handleArchiveRequest(row);
            }
          )
        }

        this.renderDrawerActionItem('trash', L('Delete…'), true, false, () => {
          this.requestDeleteFromActionMenu(row);
        })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 10, bottom: 20 })
      .backgroundColor(this.palette.isDark ? '#1C1C20' : '#FFFFFF')
      .borderRadius({ topLeft: 24, topRight: 24 })
      .border({ width: { top: 0.5 }, color: this.palette.border })
      .shadow({ radius: 24, color: 'rgba(0, 0, 0, 0.24)', offsetX: 0, offsetY: -4 })
      .onClick(() => {})
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#58000000')
    .justifyContent(FlexAlign.End)
    .onClick(() => {
      this.actionMenuRow = null;
    })
  }

  @Builder
  renderDrawerRenameModal(row: SessionTreeRowDto) {
    Column() {
      Column({ space: 12 }) {
        Text(L('Rename Session'))
          .fontSize(16)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .width('100%')

        TextInput({ text: this.renameDraftTitle, placeholder: L('Session title') })
          .width('100%')
          .height(40)
          .fontSize(14)
          .fontColor(this.palette.ink)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(10)
          .border({ width: 0.5, color: this.palette.border })
          .onChange((val: string) => {
            this.renameDraftTitle = val;
          })

        Row({ space: 8 }) {
          Button(L('Cancel'))
            .layoutWeight(1)
            .height(38)
            .fontSize(13.5)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.inkSecondary)
            .borderRadius(10)
            .onClick(() => {
              this.renameModalRow = null;
            })

          Button(L('Rename'))
            .layoutWeight(1)
            .height(38)
            .fontSize(13.5)
            .fontWeight(FontWeight.Bold)
            .enabled(this.renameDraftTitle.trim().length > 0 && row.sessionId.length > 0)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(10)
            .onClick(() => {
              this.submitRenameRow();
            })
        }
        .width('100%')
      }
      .width('90%')
      .constraintSize({ maxWidth: 340 })
      .padding(16)
      .backgroundColor(this.palette.surface)
      .borderRadius(16)
      .border({ width: 0.5, color: this.palette.border })
      .onClick(() => {})
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#66000000')
    .justifyContent(FlexAlign.Center)
    .onClick(() => {
      this.renameModalRow = null;
    })
  }

  @Builder
  renderDrawerArchiveConfirmModal(dlg: DrawerArchiveDialogState) {
    Column() {
      Column({ space: 12 }) {
        if (dlg.check.localFiles.length > 0) {
          Text(L('Archive “%@”?', dlg.row.title))
            .fontSize(16)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .width('100%')

          if (dlg.check.uncommittedFiles > 0) {
            Text(
              L(
                '%lld files are not committed. Archiving saves these changes; unarchive to restore them.',
                dlg.check.uncommittedFiles
              )
            )
              .fontSize(12.5)
              .fontColor(this.palette.inkSecondary)
              .width('100%')
          }

          Column({ space: 5 }) {
            Text(L('%lld items may not be temporary', dlg.check.localFiles.length))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
              .width('100%')

            ForEach(
              this.visibleLocalFiles(dlg),
              (filePath: string, fIdx: number) => {
                Text(filePath)
                  .fontFamily('monospace')
                  .fontSize(11)
                  .fontColor(this.palette.inkSecondary)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .width('100%')
              },
              (filePath: string, fIdx: number) => `dr-lf-${fIdx}-${filePath}`
            )

            if (!dlg.showAllLocalFiles && dlg.check.localFiles.length > 5) {
              Text(L('%lld more items', dlg.check.localFiles.length - 5))
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.brandAccent)
                .onClick(() => {
                  this.expandArchiveLocalFiles(dlg);
                })
            }
          }
          .width('100%')
          .padding(10)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(10)
          .alignItems(HorizontalAlign.Start)

          Button(`${L('Archive')} · ${L('Local files kept.')}`)
            .width('100%')
            .height(38)
            .fontSize(13)
            .fontWeight(FontWeight.Bold)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(10)
            .onClick(() => {
              this.executeArchive(dlg.row, []);
            })

          Button(`${L('Archive and Delete')} (${L('This can’t be undone')})`)
            .width('100%')
            .height(38)
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.dangerSoft)
            .fontColor(this.palette.danger)
            .borderRadius(10)
            .onClick(() => {
              this.executeArchive(dlg.row, dlg.check.localFiles);
            })
        } else if (dlg.check.uncommittedFiles > 0) {
          Text(L('Archive “%@”?', dlg.row.title))
            .fontSize(16)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .width('100%')

          Text(L('Uncommitted changes'))
            .fontSize(12)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.indicatorOrange)
            .width('100%')

          Text(
            L(
              '%lld files are not committed. Archiving saves these changes; unarchive to restore them.',
              dlg.check.uncommittedFiles
            )
          )
            .fontSize(12.5)
            .fontColor(this.palette.inkSecondary)
            .width('100%')

          Button(L('Archive'))
            .width('100%')
            .height(38)
            .fontSize(13.5)
            .fontWeight(FontWeight.Bold)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(10)
            .onClick(() => {
              this.executeArchive(dlg.row, []);
            })
        } else {
          Text(this.archiveChildDialogTitle(dlg.row, dlg.check.childCount))
            .fontSize(16)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .width('100%')

          Text(this.archiveChildDialogBody(dlg.check.childCount))
            .fontSize(12.5)
            .fontColor(this.palette.inkSecondary)
            .width('100%')

          Button(L('Archive'))
            .width('100%')
            .height(38)
            .fontSize(13.5)
            .fontWeight(FontWeight.Bold)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(10)
            .onClick(() => {
              this.executeArchive(dlg.row, []);
            })
        }

        Button(L('Cancel'))
          .width('100%')
          .height(38)
          .fontSize(13.5)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.inkSecondary)
          .borderRadius(10)
          .onClick(() => {
            this.archiveDialog = null;
          })
      }
      .width('90%')
      .constraintSize({ maxWidth: 340 })
      .padding(16)
      .backgroundColor(this.palette.surface)
      .borderRadius(16)
      .border({ width: 0.5, color: this.palette.border })
      .onClick(() => {})
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#66000000')
    .justifyContent(FlexAlign.Center)
    .onClick(() => {
      this.archiveDialog = null;
    })
  }

  @Builder
  renderDrawerDeleteConfirmModal(row: SessionTreeRowDto) {
    Column() {
      Column({ space: 12 }) {
        Text(
          row.isChannelPlace
            ? L('Clear the conversation in “%@”?', row.title)
            : L('Delete “%@”?', row.title)
        )
          .fontSize(16)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .width('100%')

        Text(this.deleteDialogBody(row))
          .fontSize(12.5)
          .lineHeight(18)
          .fontColor(this.palette.inkSecondary)
          .width('100%')

        Row({ space: 8 }) {
          Button(L('Cancel'))
            .layoutWeight(1)
            .height(38)
            .fontSize(13.5)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.inkSecondary)
            .borderRadius(10)
            .onClick(() => {
              this.deleteConfirmRow = null;
            })

          Button(row.isChannelPlace ? L('Clear Conversation') : L('Delete'))
            .layoutWeight(1)
            .height(38)
            .fontSize(13.5)
            .fontWeight(FontWeight.Bold)
            .backgroundColor(this.palette.danger)
            .fontColor('#FFFFFF')
            .borderRadius(10)
            .onClick(() => {
              this.confirmDeleteSession(row);
            })
        }
        .width('100%')
      }
      .width('90%')
      .constraintSize({ maxWidth: 340 })
      .padding(16)
      .backgroundColor(this.palette.surface)
      .borderRadius(16)
      .border({ width: 0.5, color: this.palette.border })
      .onClick(() => {})
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#66000000')
    .justifyContent(FlexAlign.Center)
    .onClick(() => {
      this.deleteConfirmRow = null;
    })
  }
}

// ============================================================================
// 2. CompactRailView (74vp vertical rail for 600..721vp or collapsed wide)
// ============================================================================

@Component
export struct CompactRailView {
  @Prop world: WorldSnapshotDto = AppStore.instance.world;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State rootName: string = AppStore.instance.root;
  @State routeDepth: number = AppStore.instance.routeStack.length;
  @State selectedSessionId: string = AppStore.instance.selectedSessionId;
  @State windowWidthVp: number = AppStore.instance.windowWidthVp;
  @State herUnreadCount: number = computeHerUnreadCount();
  @State attentionCount: number = AppStore.instance.attentionCount();
  @State accountMenuOpen: boolean = false;
  @State pickerAgentKey: string = '';

  private unsubscribeStore: (() => void) | null = null;

  aboutToAppear(): void {
    this.syncFromStore();
    this.unsubscribeStore = AppStore.instance.subscribe(() => {
      this.syncFromStore();
    });
  }

  aboutToDisappear(): void {
    if (this.unsubscribeStore !== null) {
      this.unsubscribeStore();
      this.unsubscribeStore = null;
    }
  }

  private railBgHex(): string {
    return this.palette.isDark ? '#121212' : '#FFFFFF';
  }

  private popoverBgHex(): string {
    return this.palette.isDark ? '#242429' : '#FFFFFF';
  }

  private openSearchSheet(): void {
    triggerLightHaptic();
    const sheet: AppSheetEntry = createSheetEntry('Search');
    AppStore.instance.openSheet(sheet);
  }

  private openUsageLimitsSheet(): void {
    triggerLightHaptic();
    this.accountMenuOpen = false;
    const sheet: AppSheetEntry = createSheetEntry('UsageLimits');
    AppStore.instance.openSheet(sheet);
  }

  private syncFromStore(): void {
    const s: AppStore = AppStore.instance;
    this.rootName = s.root;
    this.routeDepth = s.routeStack.length;
    this.selectedSessionId = s.selectedSessionId;
    this.windowWidthVp = s.windowWidthVp;
    this.herUnreadCount = computeHerUnreadCount();
    this.attentionCount = s.attentionCount();
  }

  private handleExpandSidebar(): void {
    triggerLightHaptic();
    if (this.windowWidthVp >= 722) {
      AppStore.instance.setMenuRail(false);
    } else {
      AppStore.instance.setDrawerOpen(true);
    }
  }

  private activeAgentGroups(): Array<ActiveAgentRailGroup> {
    const mapKeys: Array<string> = [];
    const byAgent: Map<string, Array<SessionCardDto>> = new Map<string, Array<SessionCardDto>>();
    for (let i: number = 0; i < this.world.sessions.length; i++) {
      const s: SessionCardDto = this.world.sessions[i];
      if (s.status === 'archived') continue;
      if (s.isHer) continue;
      const activeOrAttn: boolean =
        s.status === 'running' || s.status === 'waiting' || s.status === 'failed' || s.needsAttention;
      if (!activeOrAttn) continue;
      const ag: string = s.agent;
      let bucket: Array<SessionCardDto> | undefined = byAgent.get(ag);
      if (bucket === undefined) {
        bucket = [];
        byAgent.set(ag, bucket);
        mapKeys.push(ag);
      }
      bucket.push(s);
    }

    const groups: Array<ActiveAgentRailGroup> = [];
    for (let i: number = 0; i < mapKeys.length; i++) {
      const ag: string = mapKeys[i];
      const list: Array<SessionCardDto> = byAgent.get(ag) ?? [];
      let hasWaiting: boolean = false;
      let hasFailed: boolean = false;
      let hasRunning: boolean = false;
      let isSelected: boolean = false;
      for (let j: number = 0; j < list.length; j++) {
        if (list[j].status === 'waiting' || list[j].needsAttention) hasWaiting = true;
        if (list[j].status === 'failed') hasFailed = true;
        if (list[j].status === 'running') hasRunning = true;
        if (list[j].sessionId === this.selectedSessionId) isSelected = true;
      }
      const g: ActiveAgentRailGroup = {
        agent: ag,
        title: codingAgentTitle(ag),
        monogram: monogramForAgent(ag),
        hasWaiting: hasWaiting,
        hasFailed: hasFailed,
        hasRunning: hasRunning,
        isSelected: isSelected,
        sessions: list,
      };
      groups.push(g);
    }

    groups.sort((a: ActiveAgentRailGroup, b: ActiveAgentRailGroup) => {
      const rankA: number = a.hasWaiting ? 0 : a.hasFailed ? 1 : 2;
      const rankB: number = b.hasWaiting ? 0 : b.hasFailed ? 1 : 2;
      return rankA - rankB;
    });
    return groups;
  }

  private pickedAgentGroup(): ActiveAgentRailGroup | null {
    if (this.pickerAgentKey.length === 0) {
      return null;
    }
    const groups: Array<ActiveAgentRailGroup> = this.activeAgentGroups();
    for (let i: number = 0; i < groups.length; i++) {
      if (groups[i].agent === this.pickerAgentKey) {
        return groups[i];
      }
    }
    return null;
  }

  private agentGroupDotColor(g: ActiveAgentRailGroup): string {
    // Only show indicatorOrange dot for waiting or danger dot for failed (no green dot on running)
    if (g.hasWaiting) return this.palette.indicatorOrange;
    if (g.hasFailed) return this.palette.danger;
    return '';
  }

  private isAgentGroupOrbiting(g: ActiveAgentRailGroup): boolean {
    return !g.hasWaiting && !g.hasFailed && g.hasRunning;
  }

  build() {
    Column() {
      Scroll() {
        Column({ space: 6 }) {
          // Expand sidebar button
          Row() {
            Row() {
              HermeshSymbol({
                name: 'sidebar.left',
                sizeVp: 19,
                color: this.palette.ink,
              })
            }
            .width(48)
            .height(48)
            .borderRadius(14)
            .justifyContent(FlexAlign.Center)
          }
          .width(74)
          .height(48)
          .justifyContent(FlexAlign.Center)
          .margin({ bottom: 4 })
          .onClick(() => {
            this.handleExpandSidebar();
          })

          // New Session place
          Stack({ alignContent: Alignment.Center }) {
            if (this.rootName === 'NewSession' && this.routeDepth === 0) {
              Row() {
                Row()
                  .width(3)
                  .height(20)
                  .borderRadius(1.5)
                  .backgroundColor(this.palette.brandAccent)
                Blank()
              }
              .width('100%')
            }
            Row() {
              HermeshSymbol({
                name: 'plus',
                sizeVp: 19,
                color: this.palette.ink,
              })
            }
            .width(48)
            .height(48)
            .borderRadius(14)
            .backgroundColor(
              this.rootName === 'NewSession' && this.routeDepth === 0
                ? this.palette.surfaceElevated
                : 'transparent'
            )
            .justifyContent(FlexAlign.Center)
          }
          .width(74)
          .height(48)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.openRoot('NewSession');
          })

          // Her place (HerSmallCatView + brandAccent unread dot or hollow off dot)
          Stack({ alignContent: Alignment.Center }) {
            if (this.rootName === 'Her' && this.routeDepth === 0) {
              Row() {
                Row()
                  .width(3)
                  .height(20)
                  .borderRadius(1.5)
                  .backgroundColor(this.palette.brandAccent)
                Blank()
              }
              .width('100%')
            }
            Stack({ alignContent: Alignment.TopEnd }) {
              Row() {
                HerSmallCatView({ sizeVp: 20, strokeHex: this.palette.ink })
              }
              .width(48)
              .height(48)
              .borderRadius(14)
              .backgroundColor(
                this.rootName === 'Her' && this.routeDepth === 0
                  ? this.palette.surfaceElevated
                  : 'transparent'
              )
              .justifyContent(FlexAlign.Center)

              if (!hasAnyHerMachine(this.world)) {
                Row()
                  .width(9)
                  .height(9)
                  .borderRadius(4.5)
                  .border({ width: 1.5, color: this.palette.inkTertiary })
                  .margin({ top: 4, right: 4 })
              } else if (this.herUnreadCount > 0) {
                Row()
                  .width(9)
                  .height(9)
                  .borderRadius(4.5)
                  .backgroundColor(this.palette.brandAccent)
                  .margin({ top: 4, right: 4 })
              }
            }
            .width(48)
            .height(48)
          }
          .width(74)
          .height(48)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.openRoot('Her');
          })

          // Overview place (gauge icon + indicatorOrange attention dot)
          Stack({ alignContent: Alignment.Center }) {
            if (this.rootName === 'Overview' && this.routeDepth === 0) {
              Row() {
                Row()
                  .width(3)
                  .height(20)
                  .borderRadius(1.5)
                  .backgroundColor(this.palette.brandAccent)
                Blank()
              }
              .width('100%')
            }
            Stack({ alignContent: Alignment.TopEnd }) {
              Row() {
                HermeshSymbol({
                  name: 'gauge',
                  sizeVp: 19,
                  color: this.palette.ink,
                })
              }
              .width(48)
              .height(48)
              .borderRadius(14)
              .backgroundColor(
                this.rootName === 'Overview' && this.routeDepth === 0
                  ? this.palette.surfaceElevated
                  : 'transparent'
              )
              .justifyContent(FlexAlign.Center)

              if (this.attentionCount > 0) {
                Row()
                  .width(9)
                  .height(9)
                  .borderRadius(4.5)
                  .backgroundColor(this.palette.indicatorOrange)
                  .margin({ top: 4, right: 4 })
              }
            }
            .width(48)
            .height(48)
          }
          .width(74)
          .height(48)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.openRoot('Overview');
          })

          // Search button
          Row() {
            Row() {
              HermeshSymbol({
                name: 'magnifyingglass',
                sizeVp: 18,
                color: this.palette.ink,
              })
            }
            .width(48)
            .height(48)
            .borderRadius(14)
            .justifyContent(FlexAlign.Center)
          }
          .width(74)
          .height(48)
          .justifyContent(FlexAlign.Center)
          .onClick(() => {
            this.openSearchSheet();
          })

          // Active coding agent tiles with full-bleed 24x24 AgentLogoView & tight 27x27 brandAccent ring
          if (this.activeAgentGroups().length > 0) {
            Row()
              .width(28)
              .height(1)
              .backgroundColor(this.palette.border)
              .margin({ top: 4, bottom: 4 })

            ForEach(
              this.activeAgentGroups(),
              (g: ActiveAgentRailGroup) => {
                this.renderActiveAgentRailTile(g)
              },
              (g: ActiveAgentRailGroup) =>
                `rail-ag-${g.agent}-${g.sessions.length}-${g.hasWaiting}-${g.hasFailed}-${g.hasRunning}-${g.isSelected}-${this.pickerAgentKey === g.agent}`
            )
          }
        }
        .width('100%')
        .padding({ top: 8, bottom: 12 })
        .alignItems(HorizontalAlign.Center)
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.Top)
      .scrollBar(BarState.Off)

      // Pinned bottom 44x44 Account avatar button with unclipped root-overlay popover & outside-tap dismiss
      Row() {
        AccountAvatarBadgeView({ world: this.world, sizeVp: 44 })
      }
      .width(44)
      .height(44)
      .borderRadius(22)
      .margin({ top: 6, bottom: 10 })
      .onClick(() => {
        triggerLightHaptic();
        this.pickerAgentKey = '';
        this.accountMenuOpen = !this.accountMenuOpen;
      })
      .bindPopup(this.accountMenuOpen, {
        builder: () => {
          this.renderRailAccountPopover();
        },
        placement: Placement.RightBottom,
        popupColor: this.popoverBgHex(),
        backgroundBlurStyle: BlurStyle.NONE,
        enableArrow: false,
        mask: true,
        autoCancel: true,
        radius: 16,
        targetSpace: 8,
        shadow: {
          radius: 20,
          color: 'rgba(0, 0, 0, 0.20)',
          offsetX: 0,
          offsetY: 6,
        },
        onStateChange: (e) => {
          if (!e.isVisible && this.accountMenuOpen) {
            this.accountMenuOpen = false;
          }
        },
      })
    }
    .width(74)
    .height('100%')
    .alignItems(HorizontalAlign.Center)
    .backgroundColor(this.railBgHex())
  }

  @Builder
  renderActiveAgentRailTile(g: ActiveAgentRailGroup) {
    Stack({ alignContent: Alignment.Center }) {
      if (g.isSelected) {
        Row() {
          Row()
            .width(3)
            .height(20)
            .borderRadius(1.5)
            .backgroundColor(this.palette.brandAccent)
          Blank()
        }
        .width('100%')
      }

      Stack({ alignContent: Alignment.TopEnd }) {
        Row() {
          Stack({ alignContent: Alignment.Center }) {
            AgentLogoView({
              agentId: g.agent,
              sizeVp: 24,
              isDark: this.palette.isDark,
            })
          }
          .width(27)
          .height(27)
          .borderRadius(8)
          .border({
            width: this.isAgentGroupOrbiting(g) ? 1.5 : 0,
            color: this.isAgentGroupOrbiting(g) ? this.palette.brandAccent : 'transparent',
          })
        }
        .width(48)
        .height(48)
        .borderRadius(14)
        .backgroundColor(g.isSelected ? this.palette.surfaceElevated : 'transparent')
        .justifyContent(FlexAlign.Center)

        if (this.agentGroupDotColor(g).length > 0) {
          Row()
            .width(9)
            .height(9)
            .borderRadius(4.5)
            .backgroundColor(this.agentGroupDotColor(g))
            .margin({ top: 4, right: 4 })
        }
      }
      .width(48)
      .height(48)
    }
    .width(74)
    .height(48)
    .onClick(() => {
      triggerLightHaptic();
      this.accountMenuOpen = false;
      if (g.sessions.length === 1) {
        this.pickerAgentKey = '';
        AppStore.instance.openSession(g.sessions[0]);
      } else {
        this.pickerAgentKey = this.pickerAgentKey === g.agent ? '' : g.agent;
      }
    })
    .bindPopup(this.pickerAgentKey === g.agent && g.sessions.length > 1, {
      builder: () => {
        this.renderAgentGroupPopover();
      },
      placement: Placement.RightTop,
      popupColor: this.popoverBgHex(),
      backgroundBlurStyle: BlurStyle.NONE,
      enableArrow: false,
      mask: true,
      autoCancel: true,
      radius: 16,
      targetSpace: 8,
      shadow: {
        radius: 20,
        color: 'rgba(0, 0, 0, 0.20)',
        offsetX: 0,
        offsetY: 6,
      },
      onStateChange: (e) => {
        if (!e.isVisible && this.pickerAgentKey === g.agent) {
          this.pickerAgentKey = '';
        }
      },
    })
  }

  @Builder
  renderAgentGroupPopover() {
    if (this.pickedAgentGroup() !== null) {
      Column({ space: 4 }) {
        Text(this.pickedAgentGroup()!.title)
          .fontSize(12)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 10, right: 10, top: 6, bottom: 2 })

        ForEach(
          this.pickedAgentGroup()!.sessions,
          (s: SessionCardDto) => {
            Row({ space: 8 }) {
              Row()
                .width(7)
                .height(7)
                .borderRadius(3.5)
                .backgroundColor(
                  s.status === 'waiting'
                    ? this.palette.indicatorOrange
                    : s.status === 'failed'
                      ? this.palette.danger
                      : this.palette.brandAccent
                )
              Text(s.title)
                .fontSize(13.5)
                .fontColor(this.palette.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .layoutWeight(1)
            }
            .width('100%')
            .padding({ left: 10, right: 10, top: 8, bottom: 8 })
            .borderRadius(10)
            .onClick(() => {
              triggerLightHaptic();
              this.pickerAgentKey = '';
              AppStore.instance.openSession(s);
            })
          },
          (s: SessionCardDto) => `rail-pick-${s.sessionId}-${s.status}`
        )
      }
      .width(224)
      .padding(6)
      .border({ width: 0.5, color: this.palette.border })
      .borderRadius(16)
    }
  }

  @Builder
  renderRailAccountPopover() {
    Column({ space: 2 }) {
      Row({ space: 10 }) {
        Column({ space: 2 }) {
          Text(L('Usage and Limits'))
            .fontSize(14)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
          if (lowestAgentLimitSubtitle().length > 0) {
            Text(lowestAgentLimitSubtitle())
              .fontSize(11.5)
              .fontFeature('"tnum" 1')
              .fontColor(this.palette.indicatorOrange)
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        HermeshSymbol({
          name: 'chart.bar',
          sizeVp: 17,
          color: this.palette.inkSecondary,
        })
      }
      .width('100%')
      .padding({ left: 14, right: 14, top: 11, bottom: 11 })
      .onClick(() => {
        this.openUsageLimitsSheet();
      })

      Row().width('100%').height(0.5).backgroundColor(this.palette.border)

      Row({ space: 10 }) {
        Column({ space: 2 }) {
          Text(L('Settings'))
            .fontSize(14)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
          Text(accountSubtitleLine(this.world))
            .fontSize(11.5)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        HermeshSymbol({
          name: 'gearshape',
          sizeVp: 17,
          color: this.palette.inkSecondary,
        })
      }
      .width('100%')
      .padding({ left: 14, right: 14, top: 11, bottom: 11 })
      .onClick(() => {
        triggerLightHaptic();
        this.accountMenuOpen = false;
        AppStore.instance.openAccountSettings();
      })
    }
    .width(232)
    .border({ width: 0.5, color: this.palette.border })
    .borderRadius(16)
  }
}

// ============================================================================
// 3. OverviewPane
// ============================================================================

@Component
export struct OverviewPane {
  @Prop @Watch('onWorldPropChanged') world: WorldSnapshotDto = AppStore.instance.world;
  @Prop isDemo: boolean = false;
  @Prop @Watch('onPaletteChanged') palette: HermeshPalette = LIGHT_PALETTE;

  @State syncText: string = AppStore.instance.syncText;
  @State syncOffline: boolean = AppStore.instance.syncOffline;
  @State guideState: string = AppStore.instance.guideState;
  @State hideMenuButton: boolean =
    AppStore.instance.isSidebarExpanded() || AppStore.instance.isRailVisible();
  @State attentionCount: number = AppStore.instance.attentionCount();
  @State notificationsAllowed: boolean = true;
  @State plusMenuOpen: boolean = false;

  @State deckIndex: number = 0;
  @State answeringNeedId: string = '';

  @State pickedNodeId: string = '';
  @State linkMapWidthVp: number = 340;
  @State storeRev: number = 0;
  @State cometClockSec: number = 0;
  @State nowEpochSec: number = Math.floor(Date.now() / 1000);
  @State sweepPercent: number = 31;

  private linkCanvasSettings: RenderingContextSettings = new RenderingContextSettings(true);
  private linkCanvasCtx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.linkCanvasSettings);
  private linkCanvasReady: boolean = false;
  private isVisibleNow: boolean = false;
  private cometIntervalId: number = -1;
  private clockIntervalId: number = -1;
  private unsubscribeStore: (() => void) | null = null;

  aboutToAppear(): void {
    this.isVisibleNow = true;
    this.syncStoreFields();
    this.refreshNotificationStatus();
    this.unsubscribeStore = AppStore.instance.subscribe(() => {
      this.syncStoreFields();
      this.drawLinkMapCanvas();
    });
    this.startLiveTimers();
  }

  aboutToDisappear(): void {
    this.isVisibleNow = false;
    if (this.unsubscribeStore !== null) {
      this.unsubscribeStore();
      this.unsubscribeStore = null;
    }
    if (this.cometIntervalId >= 0) {
      clearInterval(this.cometIntervalId);
      this.cometIntervalId = -1;
    }
    if (this.clockIntervalId >= 0) {
      clearInterval(this.clockIntervalId);
      this.clockIntervalId = -1;
    }
  }

  onWorldPropChanged(): void {
    this.storeRev += 1;
    this.clampDeckAndPickedNode();
    this.drawLinkMapCanvas();
  }

  onPaletteChanged(): void {
    this.drawLinkMapCanvas();
  }

  private refreshNotificationStatus(): void {
    if (this.isDemo) {
      this.notificationsAllowed = true;
      return;
    }
    try {
      notificationManager
        .isNotificationEnabled()
        .then((enabled: boolean) => {
          if (this.notificationsAllowed !== enabled) {
            this.notificationsAllowed = enabled;
            this.storeRev += 1;
          }
        })
        .catch(() => {
          // Keep default true on headless/unsupported environment
        });
    } catch {
      // Keep default true on headless/unsupported environment
    }
  }

  private syncStoreFields(): void {
    const s: AppStore = AppStore.instance;
    this.syncText = s.syncText;
    this.syncOffline = s.syncOffline;
    this.guideState = s.guideState;
    this.hideMenuButton = s.isSidebarExpanded() || s.isRailVisible();
    this.attentionCount = s.attentionCount();
    this.storeRev += 1;
    this.clampDeckAndPickedNode();
  }

  private startLiveTimers(): void {
    if (this.cometIntervalId < 0) {
      this.cometIntervalId = setInterval(() => {
        if (!this.isVisibleNow) return;
        const hasRunning: boolean = this.runningSessions().length > 0;
        const map: LinkMapDto = this.currentLinkMap();
        if (map.anyAtWork || hasRunning) {
          this.cometClockSec += 0.04;
          if (hasRunning) {
            // Smooth ease-in-out sweep from -38% to +100% every 1.7s matching iOS ActivityBar
            const rawPhase: number = (this.cometClockSec % 1.7) / 1.7;
            const eased: number = 0.5 - 0.5 * Math.cos(Math.PI * rawPhase);
            this.sweepPercent = Math.round(-38 + eased * 138);
          }
          if (map.anyAtWork) {
            this.drawLinkMapCanvas();
          }
        }
      }, 40);
    }

    if (this.clockIntervalId < 0) {
      this.clockIntervalId = setInterval(() => {
        if (this.isVisibleNow && this.runningSessions().length > 0) {
          this.nowEpochSec = Math.floor(Date.now() / 1000);
        }
      }, 1000);
    }
  }

  private clampDeckAndPickedNode(): void {
    const needs: Array<NeedCardDto> = this.overviewNeeds();
    if (this.deckIndex >= needs.length) {
      this.deckIndex = Math.max(0, needs.length - 1);
    }
    if (this.pickedNodeId.length > 0) {
      const map: LinkMapDto = this.currentLinkMap();
      if (map.pickedNodeId.length === 0) {
        this.pickedNodeId = '';
      }
    }
  }

  private overviewNeeds(): Array<NeedCardDto> {
    const _rev: number =
      this.storeRev +
      this.world.sessions.length +
      this.world.machines.length +
      this.world.pairings.length +
      this.world.workVersion;
    if (_rev < 0) {
      return [];
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return [];
    }
    const opts: OverviewNeedsOptionsDto = {
      guideState: this.guideState,
      notificationsAllowed: this.notificationsAllowed,
      hideSecondDevice: AppStore.instance.getBoolPref('hideSecondDevice', false),
      isDemo: this.isDemo,
    };
    const raw: Array<NeedCardDto> = eng.getOverviewNeeds(opts);
    const out: Array<NeedCardDto> = [];
    for (let i: number = 0; i < raw.length; i++) {
      const c: NeedCardDto = raw[i];
      if (
        c.kind === 'pairing' &&
        c.pairingCode.length > 0 &&
        AppStore.instance.isPairingDismissed(c.pairingCode)
      ) {
        continue;
      }
      out.push(c);
    }
    return out;
  }

  private runningSessions(): Array<SessionCardDto> {
    const out: Array<SessionCardDto> = [];
    for (let i: number = 0; i < this.world.sessions.length; i++) {
      const s: SessionCardDto = this.world.sessions[i];
      if (s.status === 'running' && !s.needsAttention) {
        out.push(s);
      }
    }
    if (out.length <= 1) {
      return out;
    }

    // Query SDK's createdAt-descending section order so tiles stay anchored and never jump on turn updates
    const createdRank: Map<string, number> = new Map<string, number>();
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      const opts: SessionListOptionsDto = {
        grouping: 'status',
        sort: 'created',
        sortMode: 'created',
        newestFirst: true,
        nest: false,
        showArchived: false,
      };
      const secs: Array<SessionSectionDto> = eng.getSessionSections(
        opts,
        ['status:active', 'pinned:pinned'],
        [],
        ''
      );
      let rank: number = 0;
      for (let i: number = 0; i < secs.length; i++) {
        for (let j: number = 0; j < secs[i].rows.length; j++) {
          const sid: string = secs[i].rows[j].sessionId;
          if (!createdRank.has(sid)) {
            createdRank.set(sid, rank);
            rank += 1;
          }
        }
      }
    }

    out.sort((a: SessionCardDto, b: SessionCardDto) => {
      const ra: number | undefined = createdRank.get(a.sessionId);
      const rb: number | undefined = createdRank.get(b.sessionId);
      if (ra !== undefined && rb !== undefined && ra !== rb) {
        return ra - rb;
      }
      if (a.turnStartedAtSec !== b.turnStartedAtSec) {
        return b.turnStartedAtSec - a.turnStartedAtSec;
      }
      return b.sessionId.localeCompare(a.sessionId);
    });
    return out;
  }

  private runningSessionRows(): Array<SessionGridRowPair> {
    const list: Array<SessionCardDto> = this.runningSessions();
    const rows: Array<SessionGridRowPair> = [];
    if (list.length === 1) {
      const single: SessionGridRowPair = {
        key: `alone-${list[0].sessionId}`,
        first: list[0],
        second: null,
      };
      rows.push(single);
      return rows;
    }
    for (let i: number = 0; i < list.length; i += 2) {
      const secondId: string = i + 1 < list.length ? list[i + 1].sessionId : 'none';
      const pair: SessionGridRowPair = {
        key: `pair-${list[i].sessionId}-${secondId}`,
        first: list[i],
        second: i + 1 < list.length ? list[i + 1] : null,
      };
      rows.push(pair);
    }
    return rows;
  }

  private runningElapsedLabel(s: SessionCardDto): string {
    if (s.turnStartedAtSec <= 0) {
      return '';
    }
    return formatTimerClock(Math.max(0, this.nowEpochSec - s.turnStartedAtSec));
  }

  private hasZeroSessionsYet(): boolean {
    if (this.world.machines.length === 0) {
      return false;
    }
    for (let i: number = 0; i < this.world.sessions.length; i++) {
      if (this.world.sessions[i].status !== 'archived') {
        return false;
      }
    }
    return true;
  }

  private recentlyFinishedSessions(): Array<SessionCardDto> {
    const list: Array<SessionCardDto> = [];
    for (let i: number = 0; i < this.world.sessions.length; i++) {
      const s: SessionCardDto = this.world.sessions[i];
      if (
        s.status !== 'archived' &&
        s.status !== 'running' &&
        s.status !== 'waiting' &&
        s.status !== 'failed' &&
        !s.needsAttention
      ) {
        list.push(s);
      }
    }
    list.sort((a: SessionCardDto, b: SessionCardDto) => b.updatedAtSec - a.updatedAtSec);
    return list.slice(0, 3);
  }

  private currentLinkMap(): LinkMapDto {
    const _rev: number =
      this.storeRev +
      this.world.machines.length +
      this.world.clients.length +
      this.world.sessions.length;
    const eng = AppStore.instance.getEngine();
    if (eng === null || _rev < 0) {
      const emptyMap: LinkMapDto = {
        widthVp: this.linkMapWidthVp,
        heightVp: 132,
        hubX: this.linkMapWidthVp / 2,
        hubY: 56,
        hubRadius: 25,
        anyAtWork: false,
        pickedNodeId: '',
        pickedNodeTitle: '',
        senders: [],
        environments: [],
        nodes: [],
        edges: [],
        filteredSessionIds: [],
      };
      return emptyMap;
    }
    return eng.getLinkMap(this.linkMapWidthVp, this.pickedNodeId);
  }

  private sessionsThroughPickedNode(map: LinkMapDto): Array<SessionCardDto> {
    const out: Array<SessionCardDto> = [];
    for (let i: number = 0; i < map.filteredSessionIds.length; i++) {
      const id: string = map.filteredSessionIds[i];
      for (let j: number = 0; j < this.world.sessions.length; j++) {
        if (this.world.sessions[j].sessionId === id) {
          out.push(this.world.sessions[j]);
          break;
        }
      }
    }
    return out;
  }

  private hubCaptionWidthVp(map: LinkMapDto): number {
    let maxSender: number = 0;
    for (let i: number = 0; i < map.senders.length; i++) {
      if (map.senders[i].width > maxSender) maxSender = map.senders[i].width;
    }
    let maxEnv: number = 0;
    for (let i: number = 0; i < map.environments.length; i++) {
      if (map.environments[i].width > maxEnv) maxEnv = map.environments[i].width;
    }
    return Math.max(72, map.widthVp - maxSender - maxEnv - 12);
  }

  private liveMapStrokeHex(): string {
    return this.palette.isDark ? '#A7B1C7' : '#5F6B85';
  }

  private drawLinkMapCanvas(): void {
    if (!this.linkCanvasReady) {
      return;
    }
    const map: LinkMapDto = this.currentLinkMap();
    const ctx: CanvasRenderingContext2D = this.linkCanvasCtx;
    ctx.clearRect(0, 0, map.widthVp + 20, map.heightVp + 20);

    const liveHex: string = this.liveMapStrokeHex();

    // Radial hub glow when any edge is actively working (matching LinkMapView.swift:36-40)
    if (map.anyAtWork) {
      ctx.save();
      const glow = ctx.createRadialGradient(map.hubX, map.hubY, 4, map.hubX, map.hubY, 52);
      glow.addColorStop(0, hexWithAlpha(liveHex, 0.22));
      glow.addColorStop(1, hexWithAlpha(liveHex, 0.0));
      ctx.beginPath();
      ctx.arc(map.hubX, map.hubY, 52, 0, Math.PI * 2);
      ctx.fillStyle = glow;
      ctx.fill();
      ctx.restore();
    }

    // Cubic Bezier lines between Senders -> Hub and Hub -> Environments
    for (let i: number = 0; i < map.nodes.length; i++) {
      const n: LinkMapNodeDto = map.nodes[i];
      const c: LinkMapBezierDto = n.hubCurve;
      const baseAlpha: number = 0.13 * (n.lit ? 1.0 : 0.14);

      ctx.save();
      ctx.beginPath();
      if (n.kind === 'more') {
        ctx.setLineDash([2, 5]);
      } else {
        ctx.setLineDash([]);
      }
      ctx.strokeStyle = hexWithAlpha(this.palette.ink, baseAlpha);
      ctx.lineWidth = 1;
      ctx.moveTo(c.fromX, c.fromY);
      ctx.bezierCurveTo(c.c1X, c.c1Y, c.c2X, c.c2Y, c.toX, c.toY);
      ctx.stroke();
      ctx.restore();

      // Weighted active session curve (checks n.activeLit for focused segment opacity matching LinkMapView.swift:114)
      if (n.activeStrokeWidth > 0) {
        const segOpacity: number = n.activeLit ? 1.0 : 0.14;
        const segAlpha: number = Math.min(0.8, 0.58 + 0.06 * Math.max(0, n.activeCount - 1));
        ctx.save();
        ctx.beginPath();
        ctx.setLineDash([]);
        ctx.lineCap = 'round';
        ctx.strokeStyle = hexWithAlpha(liveHex, segOpacity * segAlpha);
        ctx.lineWidth = n.activeStrokeWidth;
        ctx.moveTo(c.fromX, c.fromY);
        ctx.bezierCurveTo(c.c1X, c.c1Y, c.c2X, c.c2Y, c.toX, c.toY);
        ctx.stroke();
        ctx.restore();
      }
    }

    // Animated comet dots along atWork & lit edges
    let atWorkIdx: number = 0;
    for (let i: number = 0; i < map.edges.length; i++) {
      const edge: LinkMapEdgeDto = map.edges[i];
      if (!edge.atWork || !edge.lit) {
        continue;
      }
      const lap: number = 4.2 + atWorkIdx * 0.6;
      atWorkIdx += 1;
      for (let comet: number = 0; comet < 2; comet++) {
        for (let tail: number = 0; tail < 4; tail++) {
          const radius: number = 2.6 - 0.32 * tail;
          const baseOp: number = tail === 0 ? 1.0 : 0.45 - 0.1 * tail;
          const rawPhase: number =
            ((((this.cometClockSec - tail * 0.05 + (comet * lap) / 2) % lap) + lap) % lap) / lap;
          let fadeOp: number = baseOp;
          if (rawPhase < 0.1) {
            fadeOp = baseOp * (rawPhase / 0.1);
          } else if (rawPhase > 0.9) {
            fadeOp = baseOp * ((1 - rawPhase) / 0.1);
          }
          const pt: BezierPoint2D = evalWayPoint(edge.toHub, edge.fromHub, rawPhase);
          ctx.save();
          ctx.beginPath();
          ctx.arc(pt.x, pt.y, radius, 0, Math.PI * 2);
          ctx.fillStyle = hexWithAlpha(liveHex, fadeOp);
          ctx.fill();
          ctx.restore();
        }
      }
    }
  }

  private handleUnreachableTap(banner: UnreachableBannerDto): void {
    triggerLightHaptic();
    if (banner.targetMachineId.length > 0) {
      const r: AppRouteEntry = createRouteEntry('Machine', banner.targetMachineId, banner.targetMachineId);
      AppStore.instance.pushRoute(r);
    } else {
      AppStore.instance.openRoot('Machines');
    }
  }

  private async handleQuickQuestionAnswer(card: NeedCardDto, optionLabel: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.answeringNeedId.length > 0) {
      return;
    }
    triggerLightHaptic();
    this.answeringNeedId = card.id;
    try {
      const stepAns: QuestionStepAnswerInputDto = {
        itemId: card.questionItemId,
        selectedOptions: [optionLabel],
        customText: '',
      };
      await eng.answerMultiStepQuestions(
        card.machineId,
        card.sessionId,
        card.questionRequestId,
        [stepAns],
        '',
        false
      );
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.answeringNeedId = '';
    }
  }

  private handleNeedPrimaryAction(card: NeedCardDto): void {
    triggerLightHaptic();
    if (card.kind === 'pairing') {
      const sheet: AppSheetEntry = createSheetEntry('Pairing', card.pairingCode);
      AppStore.instance.openSheet(sheet);
    } else if (card.kind === 'shareRequest') {
      const sheet: AppSheetEntry = createSheetEntry('Share', card.sessionId, card.machineId);
      sheet.sessionId = card.sessionId;
      AppStore.instance.openSheet(sheet);
    } else if (card.kind === 'pageAsk') {
      const sheet: AppSheetEntry = createSheetEntry('Publish', card.sessionId, card.machineId);
      sheet.sessionId = card.sessionId;
      AppStore.instance.openSheet(sheet);
    } else if (card.kind === 'shareInvite') {
      const sheet: AppSheetEntry = createSheetEntry('AcceptShare', card.shareLink);
      sheet.extra = card.shareLink;
      AppStore.instance.openSheet(sheet);
    } else if (card.kind === 'expiring') {
      const sheet: AppSheetEntry = createSheetEntry('Renew', card.grantId);
      AppStore.instance.openSheet(sheet);
    } else if (card.kind === 'guide') {
      AppStore.instance.setGuideState('on', AppStore.instance.guideStep);
    } else if (card.kind === 'herOff') {
      AppStore.instance.openRoot('Her');
    } else if (card.kind === 'notificationsOff') {
      const ctx = AppStore.instance.getAbilityContext();
      if (ctx !== null) {
        notificationManager
          .requestEnableNotification(ctx)
          .then(() => {
            this.refreshNotificationStatus();
          })
          .catch(() => {
            AppStore.instance.openAccountSettings();
            AppStore.instance.pushRoute(createRouteEntry('Notifications'));
          });
      } else {
        AppStore.instance.openAccountSettings();
        AppStore.instance.pushRoute(createRouteEntry('Notifications'));
      }
    } else if (card.kind === 'secondDevice') {
      const sheet: AppSheetEntry = createSheetEntry('AddDevice');
      AppStore.instance.openSheet(sheet);
    } else if (card.sessionId.length > 0) {
      AppStore.instance.openSessionById(card.sessionId, card.machineId, false);
    }
  }

  private handleNeedSecondaryAction(card: NeedCardDto): void {
    triggerLightHaptic();
    if (card.kind === 'guide') {
      AppStore.instance.setGuideState('done', '');
    } else if (card.kind === 'secondDevice') {
      AppStore.instance.setBoolPref('hideSecondDevice', true);
      AppStore.instance.notify();
    }
  }

  private needDotColor(card: NeedCardDto): string {
    if (card.dotTone === 'orange') return this.palette.indicatorOrange;
    if (card.dotTone === 'red') return this.palette.danger;
    return this.palette.inkTertiary;
  }

  private showNeedTrailingSubtitle(card: NeedCardDto): boolean {
    if (card.subtitle.length === 0) return false;
    return card.kind === 'guide' || card.kind === 'proposals' || card.kind === 'failed';
  }

  private findSessionForNeed(card: NeedCardDto): SessionCardDto | null {
    if (card.sessionId.length === 0) {
      return null;
    }
    for (let i: number = 0; i < this.world.sessions.length; i++) {
      if (this.world.sessions[i].sessionId === card.sessionId) {
        return this.world.sessions[i];
      }
    }
    return null;
  }

  private needAgentId(card: NeedCardDto): string {
    if (card.kind === 'herOff') {
      return 'her';
    }
    const sess: SessionCardDto | null = this.findSessionForNeed(card);
    if (sess !== null) {
      if (sess.isHer) {
        return 'her';
      }
      if (sess.agent.trim().length > 0) {
        return sess.agent.trim();
      }
    }
    if (card.kind === 'pairing' && resolveAgentIconPath(card.subtitle).length > 0) {
      return card.subtitle.trim();
    }
    if (card.kind === 'expiring' && card.grantId.length > 0) {
      for (let i: number = 0; i < this.world.clients.length; i++) {
        if (this.world.clients[i].grantId === card.grantId) {
          const lbl: string = this.world.clients[i].label.trim();
          if (resolveAgentIconPath(lbl).length > 0) {
            return lbl;
          }
          break;
        }
      }
    }
    return '';
  }

  private needFallbackSymbolName(card: NeedCardDto): string {
    if (card.kind === 'pairing') return 'key';
    if (card.kind === 'guide') return 'gauge';
    if (card.kind === 'expiring') return 'clock';
    if (card.kind === 'notificationsOff' || card.kind === 'onlyInUse') return 'bell.slash';
    if (card.kind === 'secondDevice') return 'iphone';
    if (card.kind === 'shareRequest' || card.kind === 'shareInvite' || card.kind === 'pageAsk') {
      return 'arrow.left.arrow.right';
    }
    return 'bubble.left';
  }

  private needFallbackSymbolColor(card: NeedCardDto): string {
    if (card.kind === 'guide') return this.palette.brandAccent;
    if (card.kind === 'notificationsOff') return this.palette.indicatorOrange;
    return this.palette.inkSecondary;
  }

  private isOwnerSenderNode(node: LinkMapNodeDto): boolean {
    if (node.rawId === 'owner') {
      return true;
    }
    if (node.rawId.length > 0) {
      for (let i: number = 0; i < this.world.clients.length; i++) {
        if (this.world.clients[i].clientId === node.rawId) {
          return false;
        }
      }
    }
    return node.title === L('You') || node.title === 'You';
  }

  private senderAgentId(node: LinkMapNodeDto): string {
    if (this.isSenderHerNode(node)) {
      return 'her';
    }
    if (node.rawId.length > 0 && node.rawId !== 'owner') {
      for (let i: number = 0; i < this.world.clients.length; i++) {
        const cl = this.world.clients[i];
        if (cl.clientId === node.rawId) {
          return cl.label.trim().length > 0 ? cl.label.trim() : node.title;
        }
      }
    }
    return node.title;
  }

  private isSenderHerNode(node: LinkMapNodeDto): boolean {
    if (node.rawId === 'her' || node.title === 'Her') {
      return true;
    }
    for (let i: number = 0; i < this.world.clients.length; i++) {
      if (
        this.world.clients[i].clientId === node.rawId &&
        this.world.clients[i].herMachineId.length > 0
      ) {
        return true;
      }
    }
    return false;
  }

  private machinePlatformForNode(node: LinkMapNodeDto): string {
    for (let i: number = 0; i < this.world.machines.length; i++) {
      const m: MachineDto = this.world.machines[i];
      if (m.machineId === node.rawId || m.name === node.title) {
        return m.platform.length > 0 ? m.platform : 'macos';
      }
    }
    return 'macos';
  }

  private openPlusMenuSheet(sheetKind: string): void {
    this.plusMenuOpen = false;
    const sheet: AppSheetEntry = createSheetEntry(sheetKind);
    AppStore.instance.openSheet(sheet);
  }

  private cycleDeckNext(): void {
    const count: number = this.overviewNeeds().length;
    if (count > 1) {
      triggerLightHaptic();
      this.deckIndex = (this.deckIndex + 1) % count;
    }
  }

  private handleLinkMapAreaChange(newArea: Area): void {
    const measuredW: number = Number(newArea.width);
    if (measuredW >= 200 && Math.abs(measuredW - this.linkMapWidthVp) > 1) {
      this.linkMapWidthVp = measuredW;
      this.drawLinkMapCanvas();
    }
  }

  private openAllSessionsRoute(): void {
    triggerLightHaptic();
    const sessionsRoute: AppRouteEntry = createRouteEntry('Sessions');
    AppStore.instance.pushRoute(sessionsRoute);
  }

  private overviewRowStateText(s: SessionCardDto): string {
    if (s.status === 'waiting') return sessionsL('Waiting for you');
    if (s.status === 'failed') return L('Failed');
    if (s.status === 'preparing') return sessionsL('Preparing');
    if (s.status === 'queued') return sessionsL('Queued');
    if (s.status === 'crashed') return sessionsL('Crashed');
    return '';
  }

  private handleRunDemoTask(): void {
    triggerLightHaptic();
    const eng = AppStore.instance.getEngine();
    const sid: string = eng !== null ? eng.runDemoTask() : '';
    if (sid.length > 0) {
      AppStore.instance.openSessionById(sid, 'demo-mac', false);
    }
  }

  build() {
    Stack({ alignContent: Alignment.TopEnd }) {
      Column() {
        // Top Navigation Bar
        Row() {
          // Leading 44x44 Menu button (hidden when sidebar expanded or rail visible)
          if (!this.hideMenuButton) {
            Stack({ alignContent: Alignment.TopEnd }) {
              Row() {
                HermeshSymbol({
                  name: 'sidebar.left',
                  sizeVp: 18,
                  color: this.palette.ink,
                })
              }
              .width(44)
              .height(44)
              .borderRadius(22)
              .backgroundColor(this.palette.surface)
              .justifyContent(FlexAlign.Center)

              if (this.attentionCount > 0) {
                Row()
                  .width(9)
                  .height(9)
                  .borderRadius(4.5)
                  .backgroundColor(this.palette.indicatorOrange)
                  .margin({ top: 2, right: 2 })
              }
            }
            .width(44)
            .height(44)
            .onClick(() => {
              triggerLightHaptic();
              AppStore.instance.setDrawerOpen(true);
            })
          } else {
            Row().width(44).height(44)
          }

          // Centered SyncLine (MovingMarkView / HermeshMarkView + text) when syncing/offline, else Overview title
          if (this.syncText.length > 0) {
            Row({ space: 7 }) {
              if (this.syncOffline) {
                Row() {
                  HermeshMarkView({
                    sizeVp: 15,
                    mono: true,
                    monoHex: this.palette.inkSecondary,
                    isDark: this.palette.isDark,
                  })
                }
                .opacity(0.45)
              } else {
                MovingMarkView({
                  sizeVp: 15,
                  motion: 'seq',
                  mono: true,
                  monoHex: this.palette.inkSecondary,
                  isDark: this.palette.isDark,
                })
              }

              Text(this.syncText)
                .fontSize(13.5)
                .fontWeight(FontWeight.Regular)
                .fontColor(this.palette.inkSecondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
            .layoutWeight(1)
            .justifyContent(FlexAlign.Center)
            .padding({ left: 8, right: 8 })
          } else {
            Text(L('Overview'))
              .fontSize(18)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .textAlign(TextAlign.Center)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)
          }

          // Trailing 44x44 '+' menu button
          Row() {
            HermeshSymbol({
              name: 'plus',
              sizeVp: 19,
              color: this.palette.ink,
              strokeWidth: 2.0,
            })
          }
          .width(44)
          .height(44)
          .borderRadius(22)
          .backgroundColor(this.palette.surface)
          .justifyContent(FlexAlign.Center)
          .onClick(() => {
            triggerLightHaptic();
            this.plusMenuOpen = !this.plusMenuOpen;
          })
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 8, bottom: 8 })

        // Gate on world.loaded matching OverviewView.swift:100-115
        if (!this.world.loaded) {
          Column({ space: 14 }) {
            if (this.world.unreachableBanner !== null) {
              Row() {
                this.renderUnreachableNotice(this.world.unreachableBanner!)
              }
              .width('100%')
              .padding({ left: 16, right: 16, top: 4 })
            }

            Column({ space: 12 }) {
              MovingMarkView({
                sizeVp: 34,
                motion: 'pulse',
                isDark: this.palette.isDark,
              })
              Text(L('Reading your machines…'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
            }
            .width('100%')
            .layoutWeight(1)
            .justifyContent(FlexAlign.Center)
          }
          .width('100%')
          .layoutWeight(1)
        } else {
          // Scrollable Overview sections in exact iOS OverviewView order
          Scroll() {
            Column({ space: 22 }) {
              // 1. UnreachableNotice
              if (this.world.unreachableBanner !== null) {
                this.renderUnreachableNotice(this.world.unreachableBanner!)
              }

              // 2. Demo section when isDemo
              if (this.isDemo) {
                this.renderDemoCard()
              }

              // 3. Swipeable / stacked NeedsDeck
              if (this.overviewNeeds().length > 0) {
                this.renderNeedsDeck()
              }

              // 4. RunningTiles
              if (this.runningSessions().length > 0) {
                this.renderRunningTiles()
              }

              // 5. First dashed empty-sessions card
              if (this.hasZeroSessionsYet()) {
                this.renderFirstEmptySessionCard()
              }

              // 6. LinkMapView using ArkUI Canvas
              this.renderLinkMapCard()

              // 7. Recently Finished OR Through node-filtered sessions
              if (this.currentLinkMap().pickedNodeId.length > 0) {
                this.renderThroughNodeSection()
              } else if (this.recentlyFinishedSessions().length > 0) {
                this.renderRecentlyFinishedSection()
              }
            }
            .width('100%')
            .padding({ left: 16, right: 16, top: 6, bottom: 38 })
          }
          .width('100%')
          .layoutWeight(1)
          .align(Alignment.Top)
        }
      }
      .width('100%')
      .height('100%')

      // Trailing '+' Popover Menu with full-screen transparent outside-tap backdrop
      if (this.plusMenuOpen) {
        Stack({ alignContent: Alignment.TopEnd }) {
          Column()
            .width('100%')
            .height('100%')
            .onClick(() => {
              this.plusMenuOpen = false;
            })

          this.renderPlusDropdownMenu()
        }
        .width('100%')
        .height('100%')
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }

  @Builder
  renderPlusDropdownMenu() {
    Column({ space: 2 }) {
      this.renderPlusMenuItem('link', L('Connect an Agent…'), () => {
        this.openPlusMenuSheet('ConnectAgent');
      })
      Row().width('100%').height(0.5).backgroundColor(this.palette.border)
      this.renderPlusMenuItem('desktopcomputer', L('Add Environment…'), () => {
        this.openPlusMenuSheet('AddMachine');
      })
      Row().width('100%').height(0.5).backgroundColor(this.palette.border)
      this.renderPlusMenuItem('qrcode.viewfinder', L('Scan a Code…'), () => {
        this.openPlusMenuSheet('Scan');
      })
      Row().width('100%').height(0.5).backgroundColor(this.palette.border)
      this.renderPlusMenuItem('number', L('Enter a Pairing Code…'), () => {
        this.openPlusMenuSheet('EnterCode');
      })
    }
    .width(240)
    .margin({ top: 58, right: 16 })
    .backgroundColor(this.palette.isDark ? '#242429' : '#FFFFFF')
    .borderRadius(16)
    .border({ width: 0.5, color: this.palette.border })
    .shadow({ radius: 20, color: 'rgba(0, 0, 0, 0.20)', offsetX: 0, offsetY: 6 })
  }

  @Builder
  renderPlusMenuItem(symbolName: string, title: string, onTap: () => void) {
    Row({ space: 10 }) {
      Row() {
        HermeshSymbol({
          name: symbolName,
          sizeVp: 17,
          color: this.palette.inkSecondary,
        })
      }
      .width(20)
      .justifyContent(FlexAlign.Center)

      Text(title)
        .fontSize(14)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.palette.ink)
        .layoutWeight(1)
    }
    .width('100%')
    .padding({ left: 14, right: 14, top: 11, bottom: 11 })
    .onClick(() => {
      triggerLightHaptic();
      onTap();
    })
  }

  @Builder
  renderUnreachableNotice(banner: UnreachableBannerDto) {
    Row({ space: 12 }) {
      HermeshSymbol({
        name: 'wifi.slash',
        sizeVp: 16,
        color: this.palette.inkSecondary,
      })

      Column({ space: 2 }) {
        Text(banner.headline)
          .fontSize(14)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
        Text(banner.detail)
          .fontSize(12.5)
          .fontColor(this.palette.inkSecondary)
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      HermeshSymbol({
        name: 'chevron.right',
        sizeVp: 13,
        color: this.palette.inkTertiary,
        strokeWidth: 2.1,
      })
    }
    .width('100%')
    .padding({ left: 4, right: 4, top: 4, bottom: 4 })
    .onClick(() => {
      this.handleUnreachableTap(banner);
    })
  }

  @Builder
  renderDemoCard() {
    Column({ space: 10 }) {
      Text(L('Explore Hermesh'))
        .fontSize(22)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.ink)

      Text(
        L(
          'Try a task, answer the agent’s question, then inspect its changes. Machines, approvals and results here are simulated.'
        )
      )
        .fontSize(14)
        .lineHeight(20)
        .fontColor(this.palette.inkSecondary)

      Row({ space: 6 }) {
        HermeshSymbol({
          name: 'play.fill',
          sizeVp: 12.5,
          color: '#FFFFFF',
        })
        Text(L('Run Demo Task'))
          .fontSize(14)
          .fontWeight(FontWeight.Bold)
          .fontColor('#FFFFFF')
      }
      .height(40)
      .padding({ left: 18, right: 18 })
      .backgroundColor(this.palette.brandAccent)
      .borderRadius(20)
      .onClick(() => {
        this.handleRunDemoTask();
      })
    }
    .width('100%')
    .padding({ left: 4, right: 4 })
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderNeedsDeck() {
    Column({ space: 8 }) {
      Row() {
        Text(L('Needs You'))
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .layoutWeight(1)

        if (this.overviewNeeds().length > 1) {
          Text(
            `${Math.min(this.deckIndex + 1, this.overviewNeeds().length)} / ${this.overviewNeeds().length}`
          )
            .fontSize(13)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
        }
      }
      .width('100%')
      .padding({ left: 4, right: 4 })

      this.renderActiveNeedDeckStack()
    }
    .width('100%')
  }

  @Builder
  renderActiveNeedDeckStack() {
    Column({ space: 0 }) {
      // Stacked deck peek edges + rounded clipped Swiper reading this.overviewNeeds() reactively
      Stack({ alignContent: Alignment.Bottom }) {
        if (this.overviewNeeds().length > 2) {
          Row()
            .width('calc(100% - 52vp)')
            .height(56)
            .borderRadius(26)
            .backgroundColor(this.palette.surface)
            .border({ width: 0.5, color: hexWithAlpha(this.palette.border, 0.55) })
            .opacity(0.45)
            .offset({ x: 0, y: 15 })
        }
        if (this.overviewNeeds().length > 1) {
          Row()
            .width('calc(100% - 24vp)')
            .height(60)
            .borderRadius(26)
            .backgroundColor(this.palette.surface)
            .border({ width: 0.5, color: hexWithAlpha(this.palette.border, 0.65) })
            .opacity(0.76)
            .offset({ x: 0, y: 8 })
        }

        Swiper() {
          ForEach(
            this.overviewNeeds(),
            (card: NeedCardDto) => {
              this.renderNeedCard(card)
            },
            (card: NeedCardDto) =>
              `need-${card.id}-${card.dotTone}-${card.prominent}-${card.title}-${card.subtitle}-${card.detail}-${card.quickOptions.length}`
          )
        }
        .index(this.deckIndex)
        .loop(false)
        .indicator(false)
        .itemSpace(12)
        .width('100%')
        .borderRadius(26)
        .clip(true)
        .onChange((idx: number) => {
          this.deckIndex = idx;
        })
      }
      .width('100%')

      // Tap lower stacked edge to cycle to the next card matching NeedsDeck.swift:44-55
      if (this.overviewNeeds().length > 1) {
        Row()
          .width('calc(100% - 24vp)')
          .height(this.overviewNeeds().length > 2 ? 16 : 9)
          .onClick(() => {
            this.cycleDeckNext();
          })
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Center)
  }

  @Builder
  renderNeedCardIcon(card: NeedCardDto) {
    if (this.needAgentId(card).length > 0) {
      Row() {
        AgentLogoView({
          agentId: this.needAgentId(card),
          sizeVp: 30,
          isDark: this.palette.isDark,
        })
      }
      .opacity(card.kind === 'herOff' ? 0.68 : 1.0)
    } else {
      Row() {
        HermeshSymbol({
          name: this.needFallbackSymbolName(card),
          sizeVp: 16,
          color: this.needFallbackSymbolColor(card),
        })
      }
      .width(30)
      .height(30)
      .borderRadius(8)
      .backgroundColor(this.palette.surfaceElevated)
      .justifyContent(FlexAlign.Center)
    }
  }

  @Builder
  renderNeedCard(card: NeedCardDto) {
    Column({ space: 12 }) {
      // Badge header with dotTone + trailing subtitle on 'guide', 'proposals', and 'failed'
      Row({ space: 6 }) {
        Row()
          .width(7)
          .height(7)
          .borderRadius(3.5)
          .backgroundColor(this.needDotColor(card))
        Text(card.badge)
          .fontSize(12)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .layoutWeight(1)
        if (this.showNeedTrailingSubtitle(card)) {
          Text(card.subtitle)
            .fontSize(12)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
        }
      }
      .width('100%')

      // Icon + Title + Detail
      Row({ space: 10 }) {
        this.renderNeedCardIcon(card)

        Column({ space: 2 }) {
          if (card.title.length > 0) {
            Text(card.title)
              .fontSize(15.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .maxLines(2)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          if (card.detail.length > 0) {
            Text(card.detail)
              .fontSize(card.title.length > 0 ? 12.5 : 14)
              .lineHeight(18)
              .fontColor(card.title.length > 0 ? this.palette.inkSecondary : this.palette.ink)
              .maxLines(3)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)
      }
      .width('100%')
      .alignItems(VerticalAlign.Top)
      .onClick(() => {
        if (card.sessionId.length > 0) {
          triggerLightHaptic();
          AppStore.instance.openSessionById(card.sessionId, card.machineId, false);
        }
      })

      Blank()

      // Equal-width borderless 44vp pill CTAs for quick-choice questions OR prominent/neutral actions
      if (card.kind === 'question' && card.quickOptions.length > 0) {
        if (card.quickOptions.length <= 3) {
          Row({ space: 8 }) {
            ForEach(
              card.quickOptions,
              (opt: string) => {
                Button(opt)
                  .layoutWeight(1)
                  .height(44)
                  .fontSize(14)
                  .fontWeight(FontWeight.Medium)
                  .enabled(this.answeringNeedId !== card.id)
                  .backgroundColor(this.palette.surfaceElevated)
                  .fontColor(this.palette.ink)
                  .borderRadius(22)
                  .onClick(() => {
                    this.handleQuickQuestionAnswer(card, opt);
                  })
              },
              (opt: string) => `qopt-row-${card.id}-${opt}`
            )
          }
          .width('100%')
        } else {
          Column({ space: 8 }) {
            ForEach(
              card.quickOptions,
              (opt: string) => {
                Button(opt)
                  .width('100%')
                  .height(44)
                  .fontSize(14)
                  .fontWeight(FontWeight.Medium)
                  .enabled(this.answeringNeedId !== card.id)
                  .backgroundColor(this.palette.surfaceElevated)
                  .fontColor(this.palette.ink)
                  .borderRadius(22)
                  .onClick(() => {
                    this.handleQuickQuestionAnswer(card, opt);
                  })
              },
              (opt: string) => `qopt-col-${card.id}-${opt}`
            )
          }
          .width('100%')
        }
      } else {
        Row({ space: 8 }) {
          if (card.primaryActionLabel.length > 0) {
            Button(card.primaryActionLabel)
              .layoutWeight(1)
              .height(44)
              .fontSize(14.5)
              .fontWeight(card.prominent ? FontWeight.Bold : FontWeight.Medium)
              .backgroundColor(
                card.prominent ? this.palette.brandAccent : this.palette.surfaceElevated
              )
              .fontColor(card.prominent ? '#FFFFFF' : this.palette.ink)
              .borderRadius(22)
              .onClick(() => {
                this.handleNeedPrimaryAction(card);
              })
          }
          if (card.secondaryActionLabel.length > 0) {
            Button(card.secondaryActionLabel)
              .layoutWeight(1)
              .height(44)
              .fontSize(14.5)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(22)
              .onClick(() => {
                this.handleNeedSecondaryAction(card);
              })
          }
        }
        .width('100%')
      }
    }
    .width('100%')
    .constraintSize({ minHeight: 152 })
    .padding({ left: 16, right: 16, top: 14, bottom: 14 })
    .backgroundColor(this.palette.surface)
    .borderRadius(26)
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderRunningTiles() {
    Column({ space: 8 }) {
      Row() {
        Text(L('In Progress'))
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .layoutWeight(1)
        Text(`${this.runningSessions().length}`)
          .fontSize(13)
          .fontFeature('"tnum" 1')
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')
      .padding({ left: 4, right: 4 })

      ForEach(
        this.runningSessionRows(),
        (pair: SessionGridRowPair) => {
          Row({ space: 10 }) {
            Column() {
              this.renderSingleRunningTile(pair.first, this.runningSessions().length === 1)
            }
            .layoutWeight(1)

            if (this.runningSessions().length > 1) {
              if (pair.second !== null) {
                Column() {
                  this.renderSingleRunningTile(pair.second, false)
                }
                .layoutWeight(1)
              } else {
                Column()
                  .layoutWeight(1)
              }
            }
          }
          .width('100%')
        },
        (pair: SessionGridRowPair) => `run-row-${pair.key}`
      )
    }
    .width('100%')
  }

  @Builder
  renderSingleRunningTile(s: SessionCardDto, alone: boolean) {
    Column({ space: 0 }) {
      Row() {
        AgentLogoView({
          agentId: s.isHer ? 'her' : s.agent,
          sizeVp: 22,
          isDark: this.palette.isDark,
        })

        Blank()

        if (this.runningElapsedLabel(s).length > 0) {
          Text(this.runningElapsedLabel(s))
            .fontSize(12.5)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
        }
      }
      .width('100%')

      Text(s.title)
        .fontSize(15)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.ink)
        .maxLines(alone ? 1 : 2)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
        .width('100%')
        .margin({ top: 10 })

      Text(formatSessionPlaceLine(s.projectId, s.machineName))
        .fontSize(12)
        .fontColor(this.palette.inkSecondary)
        .maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
        .width('100%')
        .margin({ top: 3 })

      if (s.currentTool.length > 0) {
        Text(s.currentTool)
          .fontSize(11.5)
          .fontFeature('"tnum" 1')
          .fontColor(this.palette.inkSecondary)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .width('100%')
          .margin({ top: 6 })
      }

      Blank()

      // Smooth sweeping bottom activity bar
      Row() {
        Row()
          .width('38%')
          .height(3)
          .borderRadius(1.5)
          .backgroundColor(this.liveMapStrokeHex())
          .margin({ left: `${this.sweepPercent}%` })
      }
      .width('100%')
      .height(3)
      .borderRadius(1.5)
      .backgroundColor(this.palette.surfaceElevated)
      .clip(true)
      .margin({ top: 12 })
    }
    .width('100%')
    .constraintSize({ minHeight: alone ? 112 : 146 })
    .padding({ left: 14, right: 14, top: 12, bottom: 14 })
    .backgroundColor(this.palette.surface)
    .borderRadius(26)
    .alignItems(HorizontalAlign.Start)
    .onClick(() => {
      triggerLightHaptic();
      AppStore.instance.openSession(s);
    })
  }

  @Builder
  renderFirstEmptySessionCard() {
    Column({ space: 4 }) {
      Row({ space: 6 }) {
        HermeshSymbol({
          name: 'plus',
          sizeVp: 15,
          color: this.palette.brandAccent,
          strokeWidth: 2.2,
        })
        Text(L('New Session'))
          .fontSize(15)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.brandAccent)
      }

      Text(L('Sessions from Her, a connected agent or you all show here.'))
        .fontSize(12.5)
        .fontColor(this.palette.inkSecondary)
    }
    .width('100%')
    .padding({ left: 18, right: 18, top: 16, bottom: 16 })
    .borderRadius(26)
    .border({
      width: 1,
      color: this.palette.inkTertiary,
      style: BorderStyle.Dashed,
    })
    .alignItems(HorizontalAlign.Start)
    .onClick(() => {
      triggerLightHaptic();
      AppStore.instance.openRoot('NewSession');
    })
  }

  @Builder
  renderLinkMapCard() {
    Column() {
      Stack({ alignContent: Alignment.TopStart }) {
        // Bezier Curves + Radial Glow + Animated Comets Canvas (exact heightVp without dead +24 bottom space)
        Canvas(this.linkCanvasCtx)
          .width('100%')
          .height(this.currentLinkMap().heightVp)
          .onReady(() => {
            this.linkCanvasReady = true;
            this.drawLinkMapCanvas();
          })

        // Center 50x50 Hermesh Hub Circle with HermeshMarkView + soft drop shadow
        Row() {
          HermeshMarkView({
            sizeVp: 28,
            isDark: this.palette.isDark,
          })
        }
        .width(50)
        .height(50)
        .borderRadius(25)
        .backgroundColor(this.palette.isDark ? this.palette.surfaceElevated : '#FFFFFF')
        .border({ width: 0.8, color: hexWithAlpha(this.palette.ink, 0.1) })
        .shadow({ radius: 14, color: 'rgba(0, 0, 0, 0.14)', offsetX: 0, offsetY: 2 })
        .justifyContent(FlexAlign.Center)
        .offset({ x: this.currentLinkMap().hubX - 25, y: this.currentLinkMap().hubY - 25 })
        .onClick(() => {
          triggerLightHaptic();
          if (this.pickedNodeId.length > 0) {
            this.pickedNodeId = '';
            this.drawLinkMapCanvas();
          }
        })

        // Center Hub caption: Hermesh / End-to-end encrypted
        Column({ space: 1.5 }) {
          Text('Hermesh')
            .fontSize(11.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .maxLines(1)
          Text(L('End-to-end encrypted'))
            .fontSize(10)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .width(this.hubCaptionWidthVp(this.currentLinkMap()))
        .alignItems(HorizontalAlign.Center)
        .offset({
          x: this.currentLinkMap().hubX - this.hubCaptionWidthVp(this.currentLinkMap()) / 2,
          y: this.currentLinkMap().hubY + this.currentLinkMap().hubRadius + 5,
        })

        // Left Senders & Right Environments interactive nodes
        ForEach(
          this.currentLinkMap().nodes,
          (node: LinkMapNodeDto) => {
            this.renderLinkMapNodeOverlay(node)
          },
          (node: LinkMapNodeDto) =>
            `lm-node-${node.id}-${node.selected}-${node.lit}-${node.activeLit}-${node.offline}-${node.x}-${node.y}-${node.width}-${node.agents.length}-${this.palette.isDark}`
        )
      }
      .width('100%')
      .height(this.currentLinkMap().heightVp)
      .onAreaChange((_oldArea: Area, newArea: Area) => {
        this.handleLinkMapAreaChange(newArea);
      })
    }
    .width('100%')
    .padding(12)
    .backgroundColor(this.palette.surface)
    .borderRadius(26)
  }

  @Builder
  renderLinkMapNodeOverlay(node: LinkMapNodeDto) {
    Stack({ alignContent: Alignment.Center }) {
      if (node.kind === 'more') {
        Row() {
          Text(node.title)
            .fontSize(11.5)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
        }
        .width('100%')
        .height('100%')
        .justifyContent(FlexAlign.Center)
      } else if (node.kind === 'sender') {
        Row({ space: 7 }) {
          if (this.isOwnerSenderNode(node)) {
            Row() {
              HermeshSymbol({
                name: 'person.fill',
                sizeVp: 13,
                color: this.palette.inkSecondary,
              })
            }
            .width(24)
            .height(24)
            .borderRadius(6.5)
            .backgroundColor(this.palette.isDark ? '#2E2E35' : '#E9EAF1')
            .justifyContent(FlexAlign.Center)
          } else {
            AgentLogoView({
              agentId: this.senderAgentId(node),
              sizeVp: 24,
              isDark: this.palette.isDark,
            })
          }

          Text(node.title)
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
        }
        .width('100%')
        .height('100%')
        .padding({ left: 9, right: 9 })
        .backgroundColor(
          node.selected
            ? this.palette.brandAccentSoft
            : this.palette.isDark
              ? this.palette.surfaceElevated
              : '#F5F6FA'
        )
        .borderRadius(14)
        .border({
          width: node.selected ? 1.5 : 0.8,
          color: node.selected ? this.palette.brandAccent : hexWithAlpha(this.palette.ink, 0.08),
        })
        .onClick(() => {
          triggerLightHaptic();
          this.pickedNodeId = this.pickedNodeId === node.id ? '' : node.id;
          this.drawLinkMapCanvas();
        })
      } else {
        Column({ space: 4 }) {
          Row({ space: 6 }) {
            EnvironmentBadgeView({
              platform: this.machinePlatformForNode(node),
              machineName: node.title,
              online: !node.offline,
              sizeVp: 18,
              tiled: false,
              showDot: true,
              isDark: this.palette.isDark,
            })

            Text(node.title)
              .fontSize(13)
              .fontWeight(FontWeight.Medium)
              .fontColor(node.offline ? this.palette.inkSecondary : this.palette.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)
          }
          .width('100%')

          if (node.agents.length > 0) {
            Row({ space: 3.5 }) {
              ForEach(
                node.agents.slice(0, 5),
                (ag: string) => {
                  AgentLogoView({
                    agentId: ag,
                    sizeVp: 15,
                    isDark: this.palette.isDark,
                  })
                },
                (ag: string) => `env-ag-${node.id}-${ag}-${this.palette.isDark}`
              )
            }
            .height(15)
          }
        }
        .width('100%')
        .height('100%')
        .padding({ left: 9, right: 9 })
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Start)
        .backgroundColor(
          node.selected
            ? this.palette.brandAccentSoft
            : this.palette.isDark
              ? this.palette.surfaceElevated
              : '#F5F6FA'
        )
        .borderRadius(14)
        .border({
          width: node.selected ? 1.5 : 0.8,
          color: node.selected ? this.palette.brandAccent : hexWithAlpha(this.palette.ink, 0.08),
        })
        .onClick(() => {
          triggerLightHaptic();
          this.pickedNodeId = this.pickedNodeId === node.id ? '' : node.id;
          this.drawLinkMapCanvas();
        })
      }
    }
    .width(node.width)
    .height(node.height)
    .opacity(node.lit ? 1.0 : 0.14)
    .offset({ x: node.x, y: node.y })
  }

  @Builder
  renderThroughNodeSection() {
    Column({ space: 8 }) {
      Row() {
        Text(L('Sessions through %@', this.currentLinkMap().pickedNodeTitle))
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .layoutWeight(1)

        Text(L('Show All'))
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.brandAccent)
          .onClick(() => {
            triggerLightHaptic();
            this.pickedNodeId = '';
            this.drawLinkMapCanvas();
          })
      }
      .width('100%')
      .padding({ left: 4, right: 4 })

      Column() {
        if (this.sessionsThroughPickedNode(this.currentLinkMap()).length === 0) {
          Text(L('No sessions yet'))
            .fontSize(14)
            .fontColor(this.palette.inkSecondary)
            .padding(16)
            .width('100%')
        } else {
          ForEach(
            this.sessionsThroughPickedNode(this.currentLinkMap()),
            (s: SessionCardDto, idx: number) => {
              Column() {
                if (idx > 0) {
                  Row()
                    .width('100%')
                    .height(0.5)
                    .backgroundColor(this.palette.separator)
                    .margin({ left: 16 })
                }
                this.renderOverviewSessionRow(s, true)
              }
            },
            (s: SessionCardDto) => `thru-${s.sessionId}-${s.status}-${s.updatedAtSec}-${s.currentTool}`
          )
        }
      }
      .width('100%')
      .backgroundColor(this.palette.surface)
      .borderRadius(26)
      .clip(true)
    }
    .width('100%')
  }

  @Builder
  renderRecentlyFinishedSection() {
    Column({ space: 8 }) {
      Row() {
        Text(L('Recently Finished'))
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .layoutWeight(1)
      }
      .width('100%')
      .padding({ left: 4, right: 4 })

      Column() {
        ForEach(
          this.recentlyFinishedSessions(),
          (s: SessionCardDto, idx: number) => {
            Column() {
              if (idx > 0) {
                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ left: 16 })
              }
              this.renderOverviewSessionRow(s, false)
            }
          },
          (s: SessionCardDto) => `fin-${s.sessionId}-${s.updatedAtSec}`
        )

        Row()
          .width('100%')
          .height(0.5)
          .backgroundColor(this.palette.separator)

        // See All -> push createRouteEntry('Sessions') styled in brandAccent
        Row() {
          Text(L('See All'))
            .fontSize(15)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .layoutWeight(1)
          HermeshSymbol({
            name: 'chevron.right',
            sizeVp: 13,
            color: this.palette.inkTertiary,
            strokeWidth: 2.1,
          })
        }
        .width('100%')
        .height(46)
        .padding({ left: 16, right: 16 })
        .onClick(() => {
          this.openAllSessionsRoute();
        })
      }
      .width('100%')
      .backgroundColor(this.palette.surface)
      .borderRadius(26)
      .clip(true)
    }
    .width('100%')
  }

  @Builder
  renderOverviewSessionRow(s: SessionCardDto, showCurrentTool: boolean) {
    Column({ space: 3 }) {
      Row({ space: 8 }) {
        Text(s.title)
          .fontSize(15)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)

        if (this.overviewRowStateText(s).length > 0) {
          Row({ space: 6 }) {
            if (s.needsAttention || s.status === 'failed') {
              Row()
                .width(8)
                .height(8)
                .borderRadius(4)
                .backgroundColor(
                  s.status === 'waiting' ? this.palette.indicatorOrange : this.palette.danger
                )
            }
            Text(this.overviewRowStateText(s))
              .fontSize(12.5)
              .fontColor(this.palette.inkSecondary)
          }
        }
      }
      .width('100%')

      Row({ space: 8 }) {
        Text(formatSessionPlaceLine(s.projectId, s.machineName))
          .fontSize(12.5)
          .fontColor(this.palette.inkSecondary)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)

        Text(
          s.status === 'running' && this.runningElapsedLabel(s).length > 0
            ? this.runningElapsedLabel(s)
            : s.updatedText
        )
          .fontSize(12.5)
          .fontFeature('"tnum" 1')
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')

      if (showCurrentTool && s.status === 'running' && s.currentTool.length > 0) {
        Text(s.currentTool)
          .fontSize(11.5)
          .fontFeature('"tnum" 1')
          .fontColor(this.palette.inkSecondary)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
    }
    .width('100%')
    .padding({ left: 16, right: 16, top: 10, bottom: 10 })
    .alignItems(HorizontalAlign.Start)
    .onClick(() => {
      triggerLightHaptic();
      AppStore.instance.openSession(s);
    })
  }
}

// ============================================================================
// 4. UsageLimitsSheetView
// ============================================================================

@Component
export struct UsageLimitsSheetView {
  @Prop @Watch('onWorldChanged') world: WorldSnapshotDto = AppStore.instance.world;
  @Prop @Watch('onPaletteChanged') palette: HermeshPalette = LIGHT_PALETTE;

  @State activeTab: string = 'limits'; // 'limits' (default) | 'usage'
  @State usageRange: string = 'week'; // 'today' | 'week' | 'month'
  @State usageGroup: string = 'agent'; // 'total' | 'agent' (iOS default) | 'place'
  @State filterAgent: string = '';
  @State filterMachineId: string = '';
  @State filterProjectId: string = '';
  @State filterClient: string = '';

  @State rangeMenuOpen: boolean = false;
  @State filterMenuOpen: boolean = false;
  @State filterSubTab: string = 'agent'; // 'agent' | 'place' | 'client'

  @State usageView: UsageViewDto | null = null;
  @State loadingUsage: boolean = false;
  @State soloPartId: string = '';
  @State pickedSessionsBucketIdx: number = -1;
  @State pickedTokensBucketIdx: number = -1;
  @State heatmapWidthVp: number = 320;
  @State hourAxisWidthVp: number = 300;
  @State chartWidthVp: number = 300;

  private heatmapSettings: RenderingContextSettings = new RenderingContextSettings(true);
  private heatmapCtx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.heatmapSettings);
  private heatmapReady: boolean = false;
  private heatmapResizeTimerId: number = -1;
  private usageReqToken: number = 0;

  aboutToAppear(): void {
    if (!AppStore.instance.isDemo) {
      const savedPeriod: string = AppStore.instance.getPref('workPeriod', 'week');
      if (savedPeriod === 'today' || savedPeriod === 'week' || savedPeriod === 'month') {
        this.usageRange = savedPeriod;
      }
    }
    this.refreshLimitsNow();
  }

  aboutToDisappear(): void {
    if (this.heatmapResizeTimerId >= 0) {
      clearTimeout(this.heatmapResizeTimerId);
      this.heatmapResizeTimerId = -1;
    }
  }

  onWorldChanged(): void {
    if (this.activeTab === 'usage') {
      this.reloadUsageData();
    }
  }

  onPaletteChanged(): void {
    this.drawHeatmapCanvas();
  }

  private refreshLimitsNow(): void {
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      eng.refreshAgentLimits().catch(() => {});
    }
  }

  private agentLimitCards(): Array<AgentLimitCardDto> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return [];
    }
    return eng.getAgentLimits();
  }

  private switchTab(tab: string): void {
    if (this.activeTab === tab) {
      return;
    }
    triggerLightHaptic();
    this.activeTab = tab;
    if (tab === 'usage') {
      this.reloadUsageData();
    } else {
      this.refreshLimitsNow();
    }
  }

  private async reloadUsageData(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    const token: number = this.usageReqToken + 1;
    this.usageReqToken = token;
    this.loadingUsage = true;
    try {
      const data: UsageViewDto = await eng.queryUsageView(
        this.usageRange,
        this.usageGroup,
        this.filterAgent,
        this.filterMachineId,
        this.filterProjectId,
        this.filterClient
      );
      if (this.usageReqToken === token) {
        this.usageView = data;
        this.drawHeatmapCanvas();
      }
    } catch {
      // Keep prior view on transient error
    } finally {
      if (this.usageReqToken === token) {
        this.loadingUsage = false;
      }
    }
  }

  private setUsageGroup(grp: string): void {
    if (this.usageGroup === grp) {
      return;
    }
    triggerLightHaptic();
    this.usageGroup = grp;
    this.soloPartId = '';
    this.pickedSessionsBucketIdx = -1;
    this.pickedTokensBucketIdx = -1;
    this.reloadUsageData();
  }

  private setUsageRange(rng: string): void {
    triggerLightHaptic();
    this.usageRange = rng;
    if (!AppStore.instance.isDemo) {
      AppStore.instance.setPref('workPeriod', rng);
    }
    this.rangeMenuOpen = false;
    this.pickedSessionsBucketIdx = -1;
    this.pickedTokensBucketIdx = -1;
    this.reloadUsageData();
  }

  private rangeButtonTitle(): string {
    if (this.usageRange === 'today') return L('Today');
    if (this.usageRange === 'month') return L('30 Days');
    return L('7 Days');
  }

  private placeGroupLabel(): string {
    if (this.usageView !== null && this.usageView.byProject) {
      return L('Projects · bars');
    }
    return L('Machines · bars');
  }

  private activeFilterChips(): Array<ActiveFilterChipSpec> {
    const out: Array<ActiveFilterChipSpec> = [];
    if (this.filterAgent.length > 0) {
      const chip: ActiveFilterChipSpec = {
        id: 'agent',
        label: codingAgentTitle(this.filterAgent),
      };
      out.push(chip);
    }
    if (this.filterMachineId.length > 0) {
      let mName: string = this.filterMachineId.slice(0, 12);
      for (let i: number = 0; i < this.world.machines.length; i++) {
        if (this.world.machines[i].machineId === this.filterMachineId) {
          mName = this.world.machines[i].name;
          break;
        }
      }
      const label: string =
        this.filterProjectId.length > 0 ? `${mName}/${this.filterProjectId}` : mName;
      const chip: ActiveFilterChipSpec = {
        id: 'place',
        label: label,
      };
      out.push(chip);
    }
    if (this.filterClient.length > 0) {
      let cLabel: string = this.filterClient === 'owner' ? L('You') : this.filterClient;
      if (this.usageView !== null) {
        for (let i: number = 0; i < this.usageView.choices.clients.length; i++) {
          if (this.usageView.choices.clients[i].id === this.filterClient) {
            cLabel = this.usageView.choices.clients[i].label;
            break;
          }
        }
      }
      const chip: ActiveFilterChipSpec = {
        id: 'client',
        label: cLabel,
      };
      out.push(chip);
    }
    return out;
  }

  private clearActiveFilter(chipId: string): void {
    triggerLightHaptic();
    if (chipId === 'agent') {
      this.filterAgent = '';
    } else if (chipId === 'place') {
      this.filterMachineId = '';
      this.filterProjectId = '';
    } else if (chipId === 'client') {
      this.filterClient = '';
    }
    this.pickedSessionsBucketIdx = -1;
    this.pickedTokensBucketIdx = -1;
    this.reloadUsageData();
  }

  private toggleSoloPart(partId: string): void {
    triggerLightHaptic();
    this.soloPartId = this.soloPartId === partId ? '' : partId;
  }

  private partHexColor(part: UsagePartDto): string {
    if (part.isOther && this.soloPartId === part.id) {
      return this.palette.brandAccent;
    }
    return this.palette.isDark ? part.darkHex : part.lightHex;
  }

  private maxBucketValueFor(measure: UsageMeasureDto): number {
    let maxVal: number = 1;
    for (let i: number = 0; i < measure.buckets.length; i++) {
      const b: UsageBucketDto = measure.buckets[i];
      if (b.isFuture) continue;
      const v: number = this.bucketTotalValueFor(measure, i);
      if (v > maxVal) {
        maxVal = v;
      }
    }
    return maxVal;
  }

  private bucketTotalValueFor(measure: UsageMeasureDto, bucketIdx: number): number {
    const isTokens: boolean = measure.kind === 'tokens';
    if (this.soloPartId.length > 0 && measure.parts.length > 0) {
      for (let i: number = 0; i < measure.parts.length; i++) {
        if (measure.parts[i].id === this.soloPartId) {
          const arr: Array<number> = isTokens
            ? measure.parts[i].bucketTokens
            : measure.parts[i].bucketSessions;
          return bucketIdx < arr.length ? arr[bucketIdx] : 0;
        }
      }
    }
    const b: UsageBucketDto = measure.buckets[bucketIdx];
    return isTokens ? b.tokens : b.sessions;
  }

  private stackedSegmentsForBucket(
    measure: UsageMeasureDto,
    bucketIdx: number
  ): Array<StackedSegmentSpec> {
    const b: UsageBucketDto = measure.buckets[bucketIdx];
    if (b.isFuture || measure.parts.length === 0) {
      return [];
    }
    const isTokens: boolean = measure.kind === 'tokens';
    const maxVal: number = this.maxBucketValueFor(measure);
    const activeParts: Array<UsagePartDto> = [];
    let sumVal: number = 0;
    for (let i: number = 0; i < measure.parts.length; i++) {
      const pt: UsagePartDto = measure.parts[i];
      if (this.soloPartId.length > 0 && pt.id !== this.soloPartId) {
        continue;
      }
      const arr: Array<number> = isTokens ? pt.bucketTokens : pt.bucketSessions;
      const val: number = bucketIdx < arr.length ? arr[bucketIdx] : 0;
      if (val > 0) {
        activeParts.push(pt);
        sumVal += val;
      }
    }
    if (sumVal <= 0 || activeParts.length === 0) {
      return [];
    }
    const gap: number = 1.5;
    const barHeight: number = Math.max(3, Math.min(72, (sumVal / maxVal) * 72));
    const activeSegments: number = activeParts.length;
    const availH: number = Math.max(0, barHeight - gap * (activeSegments - 1));
    if (availH <= 0) {
      const dominant: UsagePartDto = activeParts[0];
      const singleSeg: StackedSegmentSpec = {
        id: dominant.id.length > 0 ? dominant.id : 'dominant-0',
        colorHex: this.partHexColor(dominant),
        heightVp: barHeight,
      };
      return [singleSeg];
    }

    const rawHeights: Array<number> = [];
    let rawTotal: number = 0;
    const minSlice: number = Math.min(1.0, availH / activeSegments);
    for (let i: number = activeParts.length - 1; i >= 0; i--) {
      const pt: UsagePartDto = activeParts[i];
      const arr: Array<number> = isTokens ? pt.bucketTokens : pt.bucketSessions;
      const val: number = bucketIdx < arr.length ? arr[bucketIdx] : 0;
      const h: number = Math.max(minSlice, (val / sumVal) * availH);
      rawHeights.push(h);
      rawTotal += h;
    }

    const scale: number = rawTotal > 0 ? availH / rawTotal : 1;
    const segs: Array<StackedSegmentSpec> = [];
    // Stack from top to bottom (reverse so busiest is at foot, never exceeding 72vp)
    let hIdx: number = 0;
    for (let i: number = activeParts.length - 1; i >= 0; i--) {
      const pt: UsagePartDto = activeParts[i];
      const seg: StackedSegmentSpec = {
        id: pt.id.length > 0 ? pt.id : `other-${i}`,
        colorHex: this.partHexColor(pt),
        heightVp: rawHeights[hIdx] * scale,
      };
      segs.push(seg);
      hIdx += 1;
    }
    return segs;
  }

  private solidBarHeightVp(measure: UsageMeasureDto, bucketIdx: number): number {
    const b: UsageBucketDto = measure.buckets[bucketIdx];
    if (b.isFuture) {
      return 3;
    }
    const v: number = this.bucketTotalValueFor(measure, bucketIdx);
    if (v <= 0) {
      return 3;
    }
    const maxVal: number = this.maxBucketValueFor(measure);
    return Math.max(3, Math.min(72, (v / maxVal) * 72));
  }

  private calloutPrimaryLine(measure: UsageMeasureDto, bucketIdx: number): string {
    if (bucketIdx < 0 || bucketIdx >= measure.buckets.length) {
      return '';
    }
    const b: UsageBucketDto = measure.buckets[bucketIdx];
    if (this.soloPartId.length > 0 && measure.parts.length > 0) {
      for (let i: number = 0; i < measure.parts.length; i++) {
        if (measure.parts[i].id === this.soloPartId) {
          const val: number = this.bucketTotalValueFor(measure, bucketIdx);
          return measure.kind === 'tokens'
            ? `${formatLocalizedTokensText(val)} token`
            : L('%lld sessions', val);
        }
      }
    }
    return measure.kind === 'tokens' ? `${b.tokensText} token` : L('%lld sessions', b.sessions);
  }

  private calloutSecondaryLine(measure: UsageMeasureDto, bucketIdx: number): string {
    if (bucketIdx < 0 || bucketIdx >= measure.buckets.length) {
      return '';
    }
    const when: string = measure.buckets[bucketIdx].label;
    if (this.soloPartId.length > 0) {
      for (let i: number = 0; i < measure.parts.length; i++) {
        if (measure.parts[i].id === this.soloPartId) {
          return `${measure.parts[i].name} · ${when}`;
        }
      }
    }
    return when;
  }

  private calloutPartsFor(measure: UsageMeasureDto, bucketIdx: number): Array<UsagePartDto> {
    if (
      this.soloPartId.length > 0 ||
      bucketIdx < 0 ||
      bucketIdx >= measure.buckets.length ||
      measure.parts.length === 0
    ) {
      return [];
    }
    const isTokens: boolean = measure.kind === 'tokens';
    const out: Array<UsagePartDto> = [];
    for (let i: number = 0; i < measure.parts.length; i++) {
      const pt: UsagePartDto = measure.parts[i];
      const arr: Array<number> = isTokens ? pt.bucketTokens : pt.bucketSessions;
      if (bucketIdx < arr.length && arr[bucketIdx] > 0) {
        out.push(pt);
      }
    }
    return out;
  }

  private calloutPartValueLabel(
    measure: UsageMeasureDto,
    pt: UsagePartDto,
    bucketIdx: number
  ): string {
    if (measure.kind === 'tokens') {
      const v: number = bucketIdx < pt.bucketTokens.length ? pt.bucketTokens[bucketIdx] : 0;
      return formatLocalizedTokensText(v);
    }
    const s: number = bucketIdx < pt.bucketSessions.length ? pt.bucketSessions[bucketIdx] : 0;
    return `${s}`;
  }

  private calloutTooltipWidthVp(): number {
    return Math.min(204, Math.max(152, Math.round(this.chartWidthVp * 0.6)));
  }

  private calloutOffsetX(isTokensCard: boolean): number {
    const measure: UsageMeasureDto = this.measureForCard(isTokensCard);
    const idx: number = this.pickedBucketForCard(isTokensCard);
    const count: number = Math.max(1, measure.buckets.length);
    const barCenterX: number = (this.chartWidthVp * (Math.max(0, idx) + 0.5)) / count;
    const tooltipW: number = this.calloutTooltipWidthVp();
    return Math.min(
      Math.max(0, barCenterX - tooltipW / 2),
      Math.max(0, this.chartWidthVp - tooltipW)
    );
  }

  private handleChartAreaChange(newArea: Area): void {
    const w: number = Number(newArea.width);
    if (w > 100 && Math.abs(w - this.chartWidthVp) > 1) {
      this.chartWidthVp = w;
    }
  }

  private handleHourAxisAreaChange(newArea: Area): void {
    const w: number = Number(newArea.width);
    if (w > 100 && Math.abs(w - this.hourAxisWidthVp) > 1) {
      this.hourAxisWidthVp = w;
    }
  }

  private handleHeatmapAreaChange(newArea: Area): void {
    const w: number = Number(newArea.width);
    if (w > 80 && Math.abs(w - this.heatmapWidthVp) > 0.5) {
      this.heatmapWidthVp = w;
      this.drawHeatmapCanvas();
      if (this.heatmapResizeTimerId >= 0) {
        clearTimeout(this.heatmapResizeTimerId);
      }
      this.heatmapResizeTimerId = setTimeout(() => {
        this.heatmapResizeTimerId = -1;
        this.drawHeatmapCanvas();
      }, 24);
    }
  }

  private dayAxisFirstLabel(isTokensCard: boolean): string {
    const buckets: Array<UsageBucketDto> = this.measureForCard(isTokensCard).buckets;
    if (buckets.length === 0) {
      return '';
    }
    return formatDayAxisMonthDay(0, buckets.length, buckets[0].label);
  }

  private dayAxisMidLabel(isTokensCard: boolean): string {
    const buckets: Array<UsageBucketDto> = this.measureForCard(isTokensCard).buckets;
    if (buckets.length === 0) {
      return '';
    }
    const midIdx: number = Math.floor(buckets.length / 2);
    return formatDayAxisMonthDay(midIdx, buckets.length, buckets[midIdx].label);
  }

  private currentHourNowX(measure: UsageMeasureDto): number {
    const rawHour: number =
      measure.nowBucketIndex >= 0 && measure.nowBucketIndex < 24
        ? measure.nowBucketIndex
        : new Date().getHours();
    const frac: number = (Math.max(0, Math.min(23, rawHour)) + 0.5) / 24.0;
    return this.hourAxisWidthVp * frac;
  }

  private hourTickOffsetX(mark: number): number {
    const rawX: number = (this.hourAxisWidthVp * mark) / 24.0;
    const clampedCenter: number = Math.min(
      Math.max(rawX, 16),
      Math.max(16, this.hourAxisWidthVp - 16)
    );
    return clampedCenter - 20;
  }

  private hourNowOffsetX(measure: UsageMeasureDto): number {
    const rawNow: number = this.currentHourNowX(measure);
    const clampedCenter: number = Math.min(
      Math.max(rawNow, 18),
      Math.max(18, this.hourAxisWidthVp - 18)
    );
    return clampedCenter - 22;
  }

  private shouldShowHourMark(mark: number, measure: UsageMeasureDto): boolean {
    const markX: number = (this.hourAxisWidthVp * mark) / 24.0;
    const nowX: number = this.currentHourNowX(measure);
    return Math.abs(markX - nowX) > 30;
  }

  private heatmapCellSizeVp(): number {
    const weeks: number = this.usageView !== null ? Math.max(1, this.usageView.weeksCount) : 18;
    const gap: number = 3;
    return Math.max(4, (this.heatmapWidthVp - gap * (weeks - 1)) / weeks);
  }

  private heatmapHeightVp(): number {
    const gap: number = 3;
    const cell: number = this.heatmapCellSizeVp();
    return cell * 7 + gap * 6;
  }

  private drawHeatmapCanvas(): void {
    if (!this.heatmapReady) {
      return;
    }
    const ctx: CanvasRenderingContext2D = this.heatmapCtx;
    const gap: number = 3;
    const cell: number = this.heatmapCellSizeVp();
    const totalH: number = cell * 7 + gap * 6;
    ctx.clearRect(0, 0, this.heatmapWidthVp + 24, totalH + 24);

    const alphas: Array<number> = [0.1, 0.3, 0.5, 0.75, 1.0];
    if (this.usageView === null) {
      for (let col: number = 0; col < 18; col++) {
        for (let row: number = 0; row < 7; row++) {
          ctx.fillStyle = hexWithAlpha(this.palette.brandAccent, 0.1);
          fillRoundedRect(ctx, col * (cell + gap), row * (cell + gap), cell, cell, 2.5);
        }
      }
      return;
    }

    const cells: Array<UsageHeatmapCellDto> = this.usageView.heatmapCells;
    for (let i: number = 0; i < cells.length; i++) {
      const c: UsageHeatmapCellDto = cells[i];
      if (c.inFuture) continue;
      const lvl: number = Math.max(0, Math.min(4, c.level));
      ctx.fillStyle = hexWithAlpha(this.palette.brandAccent, alphas[lvl]);
      fillRoundedRect(ctx, c.col * (cell + gap), c.row * (cell + gap), cell, cell, 2.5);
    }
  }

  private isFirstBarInGroup(bars: Array<AgentLimitBarDto>, index: number): boolean {
    const grp: string = bars[index].group;
    if (grp.length === 0) return false;
    for (let i: number = 0; i < index; i++) {
      if (bars[i].group === grp) return false;
    }
    return true;
  }

  private measureForCard(isTokensCard: boolean): UsageMeasureDto {
    if (isTokensCard) {
      return this.usageView!.tokensMeasure;
    }
    return this.usageView!.sessionsMeasure;
  }

  private pickedBucketForCard(isTokensCard: boolean): number {
    return isTokensCard ? this.pickedTokensBucketIdx : this.pickedSessionsBucketIdx;
  }

  private togglePickedBucketForCard(isTokensCard: boolean, idx: number): void {
    if (isTokensCard) {
      this.pickedTokensBucketIdx = this.pickedTokensBucketIdx === idx ? -1 : idx;
    } else {
      this.pickedSessionsBucketIdx = this.pickedSessionsBucketIdx === idx ? -1 : idx;
    }
  }

  private dismissPickedBucketForCard(isTokensCard: boolean): void {
    if (isTokensCard) {
      this.pickedTokensBucketIdx = -1;
    } else {
      this.pickedSessionsBucketIdx = -1;
    }
  }

  build() {
    Column() {
      // Top 36x4vp drag grabber pill
      Row() {
        Row()
          .width(36)
          .height(4)
          .borderRadius(2)
          .backgroundColor(hexWithAlpha(this.palette.ink, 0.2))
      }
      .width('100%')
      .padding({ top: 8, bottom: 2 })
      .justifyContent(FlexAlign.Center)

      // Sheet Top Bar: circular 30x30 'xmark' Close button + reactive Segmented [Limits | Usage] pill + 30x30 Refresh button
      Row({ space: 10 }) {
        Row() {
          HermeshSymbol({
            name: 'xmark',
            sizeVp: 13.5,
            color: this.palette.inkSecondary,
            strokeWidth: 2.1,
          })
        }
        .width(30)
        .height(30)
        .borderRadius(15)
        .backgroundColor(this.palette.surfaceElevated)
        .justifyContent(FlexAlign.Center)
        .accessibilityDescription(L('Close'))
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.closeSheet();
        })

        Blank()

        // Directly reactive [Limits | Usage] segmented control inside build() (no @Builder pass-by-value)
        Row({ space: 2 }) {
          Row() {
            Text(L('Limits'))
              .fontSize(13.5)
              .fontWeight(this.activeTab === 'limits' ? FontWeight.Bold : FontWeight.Medium)
              .fontColor(
                this.activeTab === 'limits' ? this.palette.ink : this.palette.inkSecondary
              )
          }
          .padding({ left: 18, right: 18, top: 6, bottom: 6 })
          .backgroundColor(this.activeTab === 'limits' ? this.palette.surface : 'transparent')
          .borderRadius(15)
          .onClick(() => {
            this.switchTab('limits');
          })

          Row() {
            Text(L('Usage'))
              .fontSize(13.5)
              .fontWeight(this.activeTab === 'usage' ? FontWeight.Bold : FontWeight.Medium)
              .fontColor(
                this.activeTab === 'usage' ? this.palette.ink : this.palette.inkSecondary
              )
          }
          .padding({ left: 18, right: 18, top: 6, bottom: 6 })
          .backgroundColor(this.activeTab === 'usage' ? this.palette.surface : 'transparent')
          .borderRadius(15)
          .onClick(() => {
            this.switchTab('usage');
          })
        }
        .padding(3)
        .backgroundColor(this.palette.surfaceElevated)
        .borderRadius(18)

        Blank()

        Row() {
          HermeshSymbol({
            name: 'arrow.clockwise',
            sizeVp: 14,
            color: this.palette.inkSecondary,
            strokeWidth: 2.0,
          })
        }
        .width(30)
        .height(30)
        .borderRadius(15)
        .backgroundColor(this.palette.surfaceElevated)
        .justifyContent(FlexAlign.Center)
        .accessibilityDescription(L('Refresh'))
        .onClick(() => {
          triggerLightHaptic();
          if (this.activeTab === 'usage') {
            this.reloadUsageData();
          } else {
            this.refreshLimitsNow();
          }
        })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 6, bottom: 10 })

      Scroll() {
        Column({ space: 14 }) {
          if (this.activeTab === 'limits') {
            this.renderLimitsTab()
          } else {
            this.renderUsageTab()
          }
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 4, bottom: 36 })
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.Top)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }

  @Builder
  renderLimitsTab() {
    Column({ space: 12 }) {
      ForEach(
        this.agentLimitCards(),
        (card: AgentLimitCardDto) => {
          this.renderAgentLimitCard(card)
        },
        (card: AgentLimitCardDto) =>
          `lim-card-${card.agent}-${card.observedAtSec}-${card.reportedByLine}-${card.lowestLeftPercent}-${card.bars.length}-${this.palette.isDark}`
      )

      Text(
        L(
          'Each provider gives its own limits: each computer asks Claude Code, Codex and Antigravity when it checks its agents, and running a task updates them too. Hermesh only passes them on and doesn’t read your accounts.'
        )
      )
        .fontSize(12)
        .lineHeight(17)
        .fontColor(this.palette.inkSecondary)
        .padding({ left: 4, right: 4, top: 2 })
    }
    .width('100%')
  }

  @Builder
  renderAgentLimitCard(card: AgentLimitCardDto) {
    Column({ space: 14 }) {
      Row({ space: 10 }) {
        AgentLogoView({
          agentId: card.agent,
          sizeVp: 30,
          isDark: this.palette.isDark,
        })

        Column({ space: 2 }) {
          Text(card.agentTitle)
            .fontSize(16)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          if (card.reportedByLine.length > 0) {
            Text(card.reportedByLine)
              .fontSize(11.5)
              .fontFeature('"tnum" 1')
              .fontColor(this.palette.inkSecondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        if (card.plan.length > 0) {
          Text(card.plan)
            .fontSize(11.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 9, right: 9, top: 4, bottom: 4 })
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(999)
        }
      }
      .width('100%')

      if (card.bars.length === 0) {
        Text(card.emptyHint)
          .fontSize(13.5)
          .fontColor(this.palette.inkSecondary)
          .width('100%')
      } else {
        ForEach(
          card.bars,
          (bar: AgentLimitBarDto, idx: number) => {
            Column({ space: 6 }) {
              if (this.isFirstBarInGroup(card.bars, idx)) {
                Text(bar.group)
                  .fontSize(13)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.ink)
                  .padding({ top: idx === 0 ? 0 : 4 })
              }

              Row({ space: 6 }) {
                Text(bar.windowLabel)
                  .fontSize(13.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
                  .layoutWeight(1)
                Text(L('Left'))
                  .fontSize(12)
                  .fontColor(this.palette.inkSecondary)
                Text(`${bar.leftPercent}%`)
                  .fontSize(17)
                  .fontWeight(FontWeight.Bold)
                  .fontFeature('"tnum" 1')
                  .fontColor(bar.low ? this.palette.indicatorOrange : this.palette.ink)
              }
              .width('100%')
              .alignItems(VerticalAlign.Bottom)

              // indicatorOrange <= 20% low-quota bar
              Row() {
                Row()
                  .width(`${Math.max(0, Math.min(100, bar.leftPercent))}%`)
                  .height(6)
                  .borderRadius(3)
                  .backgroundColor(
                    bar.low ? this.palette.indicatorOrange : hexWithAlpha(this.palette.ink, 0.4)
                  )
              }
              .width('100%')
              .height(6)
              .borderRadius(3)
              .backgroundColor(this.palette.surfaceElevated)
              .clip(true)

              Text(bar.resetLabel)
                .fontSize(12)
                .fontFeature('"tnum" 1')
                .fontColor(this.palette.inkSecondary)
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          },
          (bar: AgentLimitBarDto) => `lim-bar-${card.agent}-${bar.id}-${bar.leftPercent}-${bar.low}`
        )
      }
    }
    .width('100%')
    .padding(16)
    .backgroundColor(this.palette.surface)
    .borderRadius(26)
  }

  @Builder
  renderUsageTab() {
    Column({ space: 14 }) {
      // Top Controls Row: Group (None / Agents / Machines·Projects) + Range (Today / 7 Days / 30 Days) + Filters
      Row({ space: 6 }) {
        // Inline reactive group segmented control referencing this.usageGroup directly
        Row({ space: 2 }) {
          Text(L('None · bars'))
            .fontSize(11.5)
            .fontWeight(this.usageGroup === 'total' ? FontWeight.Bold : FontWeight.Regular)
            .fontColor(
              this.usageGroup === 'total' ? this.palette.ink : this.palette.inkSecondary
            )
            .textAlign(TextAlign.Center)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
            .padding({ left: 6, right: 6, top: 6, bottom: 6 })
            .backgroundColor(this.usageGroup === 'total' ? this.palette.surface : 'transparent')
            .borderRadius(14)
            .onClick(() => {
              this.setUsageGroup('total');
            })

          Text(L('Agents · bars'))
            .fontSize(11.5)
            .fontWeight(this.usageGroup === 'agent' ? FontWeight.Bold : FontWeight.Regular)
            .fontColor(
              this.usageGroup === 'agent' ? this.palette.ink : this.palette.inkSecondary
            )
            .textAlign(TextAlign.Center)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
            .padding({ left: 6, right: 6, top: 6, bottom: 6 })
            .backgroundColor(this.usageGroup === 'agent' ? this.palette.surface : 'transparent')
            .borderRadius(14)
            .onClick(() => {
              this.setUsageGroup('agent');
            })

          Text(this.placeGroupLabel())
            .fontSize(11.5)
            .fontWeight(this.usageGroup === 'place' ? FontWeight.Bold : FontWeight.Regular)
            .fontColor(
              this.usageGroup === 'place' ? this.palette.ink : this.palette.inkSecondary
            )
            .textAlign(TextAlign.Center)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
            .padding({ left: 6, right: 6, top: 6, bottom: 6 })
            .backgroundColor(this.usageGroup === 'place' ? this.palette.surface : 'transparent')
            .borderRadius(14)
            .onClick(() => {
              this.setUsageGroup('place');
            })
        }
        .layoutWeight(1)
        .padding(2)
        .backgroundColor(this.palette.surfaceElevated)
        .borderRadius(16)

        // Range dropdown pill
        Row({ space: 4 }) {
          Text(this.rangeButtonTitle())
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.rangeMenuOpen ? this.palette.brandAccent : this.palette.ink)
          Row() {
            HermeshSymbol({
              name: 'chevron.down',
              sizeVp: 11,
              color: this.rangeMenuOpen ? this.palette.brandAccent : this.palette.inkSecondary,
              strokeWidth: 2.1,
            })
          }
          .rotate({ angle: this.rangeMenuOpen ? 180 : 0 })
          .animation({ duration: 180, curve: Curve.FastOutSlowIn })
        }
        .height(32)
        .padding({ left: 10, right: 10 })
        .backgroundColor(
          this.rangeMenuOpen ? this.palette.brandAccentSoft : this.palette.surfaceElevated
        )
        .borderRadius(999)
        .onClick(() => {
          triggerLightHaptic();
          this.rangeMenuOpen = !this.rangeMenuOpen;
          this.filterMenuOpen = false;
        })

        // Filter menu button styled in brandAccent when filters active
        Row({ space: 4 }) {
          HermeshSymbol({
            name: 'line.3.horizontal.decrease',
            sizeVp: 14,
            color:
              this.activeFilterChips().length > 0 || this.filterMenuOpen
                ? this.palette.brandAccent
                : this.palette.ink,
            strokeWidth: 2.0,
          })
          if (this.activeFilterChips().length > 0) {
            Text(`${this.activeFilterChips().length}`)
              .fontSize(12.5)
              .fontWeight(FontWeight.Bold)
              .fontFeature('"tnum" 1')
              .fontColor(this.palette.brandAccent)
          }
        }
        .height(32)
        .padding({ left: 10, right: 10 })
        .backgroundColor(
          this.activeFilterChips().length > 0 || this.filterMenuOpen
            ? this.palette.brandAccentSoft
            : this.palette.surfaceElevated
        )
        .borderRadius(999)
        .onClick(() => {
          triggerLightHaptic();
          this.filterMenuOpen = !this.filterMenuOpen;
          this.rangeMenuOpen = false;
        })
      }
      .width('100%')

      // Range picker panel
      if (this.rangeMenuOpen) {
        Row({ space: 8 }) {
          ForEach(
            USAGE_RANGE_SPECS,
            (r: StringChoiceSpec) => {
              Text(L(r.labelKey))
                .fontSize(12.5)
                .fontWeight(this.usageRange === r.id ? FontWeight.Bold : FontWeight.Regular)
                .fontColor(this.usageRange === r.id ? '#FFFFFF' : this.palette.ink)
                .backgroundColor(
                  this.usageRange === r.id ? this.palette.brandAccent : this.palette.surface
                )
                .padding({ left: 12, right: 12, top: 6, bottom: 6 })
                .borderRadius(999)
                .onClick(() => {
                  this.setUsageRange(r.id);
                })
            },
            (r: StringChoiceSpec) => `rng-${r.id}-${this.usageRange}`
          )
        }
        .width('100%')
      }

      // Filter menus panel (Agent Provider / Environment·Project / Sender)
      if (this.filterMenuOpen && this.usageView !== null) {
        this.renderUsageFilterPanel(this.usageView!)
      }

      // Active removable filter chips styled in brandAccent + brandAccentSoft
      if (this.activeFilterChips().length > 0) {
        Scroll() {
          Row({ space: 6 }) {
            ForEach(
              this.activeFilterChips(),
              (chip: ActiveFilterChipSpec) => {
                Row({ space: 6 }) {
                  Text(chip.label)
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.brandAccent)
                  HermeshSymbol({
                    name: 'xmark',
                    sizeVp: 10.5,
                    color: this.palette.brandAccent,
                    strokeWidth: 2.3,
                  })
                }
                .height(32)
                .padding({ left: 11, right: 11 })
                .backgroundColor(this.palette.brandAccentSoft)
                .borderRadius(999)
                .onClick(() => {
                  this.clearActiveFilter(chip.id);
                })
              },
              (chip: ActiveFilterChipSpec) => `act-flt-${chip.id}-${chip.label}`
            )
          }
        }
        .scrollable(ScrollDirection.Horizontal)
        .scrollBar(BarState.Off)
        .width('100%')
      }

      if (this.usageView !== null) {
        // Sessions Measure Card (72vp stacked bar chart)
        this.renderMeasureSection(false)

        // Token Measure Card (72vp stacked bar chart)
        this.renderMeasureSection(true)

        // 18x7 Last 18 Weeks Canvas rounded-square brandAccent heatmap
        this.renderWeeksHeatmapSection(this.usageView!)

        Text(this.usageView!.footerText)
          .fontSize(12)
          .lineHeight(17)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 4, right: 4 })
      } else if (this.loadingUsage) {
        Row() {
          MovingMarkView({
            sizeVp: 30,
            motion: 'pulse',
            isDark: this.palette.isDark,
          })
        }
        .width('100%')
        .padding(32)
        .justifyContent(FlexAlign.Center)
      }
    }
    .width('100%')
  }

  @Builder
  renderUsageFilterPanel(view: UsageViewDto) {
    Column({ space: 10 }) {
      Text(L('Filters'))
        .fontSize(13)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.palette.inkSecondary)

      // Inline reactive filter sub-tabs referencing this.filterSubTab directly
      Row({ space: 4 }) {
        Text(L('Agent Provider'))
          .fontSize(11.5)
          .fontWeight(this.filterSubTab === 'agent' ? FontWeight.Bold : FontWeight.Regular)
          .fontColor(this.filterSubTab === 'agent' ? this.palette.ink : this.palette.inkSecondary)
          .textAlign(TextAlign.Center)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)
          .padding({ left: 6, right: 6, top: 6, bottom: 6 })
          .backgroundColor(this.filterSubTab === 'agent' ? this.palette.surface : 'transparent')
          .borderRadius(12)
          .onClick(() => {
            triggerLightHaptic();
            this.filterSubTab = 'agent';
          })

        Text(L('Environment / Project'))
          .fontSize(11.5)
          .fontWeight(this.filterSubTab === 'place' ? FontWeight.Bold : FontWeight.Regular)
          .fontColor(this.filterSubTab === 'place' ? this.palette.ink : this.palette.inkSecondary)
          .textAlign(TextAlign.Center)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)
          .padding({ left: 6, right: 6, top: 6, bottom: 6 })
          .backgroundColor(this.filterSubTab === 'place' ? this.palette.surface : 'transparent')
          .borderRadius(12)
          .onClick(() => {
            triggerLightHaptic();
            this.filterSubTab = 'place';
          })

        Text(L('Sender'))
          .fontSize(11.5)
          .fontWeight(this.filterSubTab === 'client' ? FontWeight.Bold : FontWeight.Regular)
          .fontColor(this.filterSubTab === 'client' ? this.palette.ink : this.palette.inkSecondary)
          .textAlign(TextAlign.Center)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)
          .padding({ left: 6, right: 6, top: 6, bottom: 6 })
          .backgroundColor(this.filterSubTab === 'client' ? this.palette.surface : 'transparent')
          .borderRadius(12)
          .onClick(() => {
            triggerLightHaptic();
            this.filterSubTab = 'client';
          })
      }
      .width('100%')
      .padding(2)
      .backgroundColor(this.palette.bg)
      .borderRadius(14)

      if (this.filterSubTab === 'agent') {
        this.renderFilterChoiceRow(L('All'), '', this.filterAgent.length === 0, () => {
          this.filterAgent = '';
          this.reloadUsageData();
        })
        ForEach(
          view.choices.agents,
          (a: UsageChoiceItemDto) => {
            this.renderFilterChoiceRow(a.label, a.subtitle, this.filterAgent === a.id, () => {
              this.filterAgent = a.id;
              this.reloadUsageData();
            })
          },
          (a: UsageChoiceItemDto) => `flt-ag-${a.id}-${this.filterAgent === a.id}`
        )
      } else if (this.filterSubTab === 'place') {
        this.renderFilterChoiceRow(L('All'), '', this.filterMachineId.length === 0, () => {
          this.filterMachineId = '';
          this.filterProjectId = '';
          this.reloadUsageData();
        })
        ForEach(
          view.choices.machines,
          (m: UsageMachineChoiceDto) => {
            Column({ space: 2 }) {
              this.renderFilterChoiceRow(
                `${m.label} · ${L('All Projects')}`,
                m.subtitle,
                this.filterMachineId === m.id && this.filterProjectId.length === 0,
                () => {
                  this.filterMachineId = m.id;
                  this.filterProjectId = '';
                  this.reloadUsageData();
                }
              )
              ForEach(
                m.projects,
                (p: UsageChoiceItemDto) => {
                  this.renderFilterChoiceRow(
                    `  ${m.label}/${p.label}`,
                    p.subtitle,
                    this.filterMachineId === m.id && this.filterProjectId === p.id,
                    () => {
                      this.filterMachineId = m.id;
                      this.filterProjectId = p.id;
                      this.reloadUsageData();
                    }
                  )
                },
                (p: UsageChoiceItemDto) =>
                  `flt-proj-${m.id}-${p.id}-${this.filterMachineId === m.id && this.filterProjectId === p.id}`
              )
            }
          },
          (m: UsageMachineChoiceDto) =>
            `flt-m-${m.id}-${this.filterMachineId}-${this.filterProjectId}`
        )
      } else {
        this.renderFilterChoiceRow(L('All'), '', this.filterClient.length === 0, () => {
          this.filterClient = '';
          this.reloadUsageData();
        })
        ForEach(
          view.choices.clients,
          (c: UsageChoiceItemDto) => {
            this.renderFilterChoiceRow(c.label, c.subtitle, this.filterClient === c.id, () => {
              this.filterClient = c.id;
              this.reloadUsageData();
            })
          },
          (c: UsageChoiceItemDto) => `flt-cl-${c.id}-${this.filterClient === c.id}`
        )
      }
    }
    .width('100%')
    .padding(14)
    .backgroundColor(this.palette.surface)
    .borderRadius(20)
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderFilterChoiceRow(title: string, subtitle: string, checked: boolean, onTap: () => void) {
    Row({ space: 8 }) {
      Column({ space: 1 }) {
        Text(title)
          .fontSize(13.5)
          .fontWeight(checked ? FontWeight.Bold : FontWeight.Regular)
          .fontColor(checked ? this.palette.brandAccent : this.palette.ink)
        if (subtitle.length > 0) {
          Text(subtitle)
            .fontSize(11.5)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      if (checked) {
        HermeshSymbol({
          name: 'checkmark',
          sizeVp: 14,
          color: this.palette.brandAccent,
          strokeWidth: 2.2,
        })
      }
    }
    .width('100%')
    .padding({ top: 6, bottom: 6 })
    .onClick(() => {
      triggerLightHaptic();
      onTap();
    })
  }

  @Builder
  renderMeasureSection(isTokensCard: boolean) {
    Column({ space: 8 }) {
      // Measure Heading + Delta vs previous period
      Row() {
        Text(this.measureForCard(isTokensCard).heading)
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .layoutWeight(1)

        if (this.measureForCard(isTokensCard).deltaText.length > 0) {
          Text(this.measureForCard(isTokensCard).deltaText)
            .fontSize(12.5)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
        }
      }
      .width('100%')
      .padding({ left: 4, right: 4 })

      // Measure Card (borderless 26vp surface card; clip(false) so floating tooltip never clips)
      Column({ space: 14 }) {
        // 48fp Bold Hero value + unit
        Row({ space: 8 }) {
          Text(this.measureForCard(isTokensCard).bigValue)
            .fontSize(48)
            .fontWeight(FontWeight.Bold)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.ink)
            .maxLines(1)
          Text(this.measureForCard(isTokensCard).unitLabel)
            .fontSize(15)
            .fontColor(this.palette.inkSecondary)
            .padding({ bottom: 8 })
        }
        .alignItems(VerticalAlign.Bottom)

        // Legend with tap-to-solo when grouped by Agent / Machine / Project
        if (this.measureForCard(isTokensCard).parts.length > 0) {
          Column({ space: 3 }) {
            ForEach(
              this.measureForCard(isTokensCard).parts,
              (pt: UsagePartDto) => {
                Row({ space: 8 }) {
                  Row()
                    .width(9)
                    .height(9)
                    .borderRadius(2.5)
                    .backgroundColor(this.partHexColor(pt))

                  Text(pt.name)
                    .fontSize(13.5)
                    .fontWeight(this.soloPartId === pt.id ? FontWeight.Bold : FontWeight.Regular)
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)

                  Text(isTokensCard ? pt.tokensText : `${pt.sessions}`)
                    .fontSize(13.5)
                    .fontWeight(FontWeight.Bold)
                    .fontFeature('"tnum" 1')
                    .fontColor(this.palette.ink)

                  Text(
                    `${isTokensCard ? pt.tokensSharePercent : pt.sessionsSharePercent}%`
                  )
                    .fontSize(12)
                    .fontFeature('"tnum" 1')
                    .fontColor(this.palette.inkSecondary)
                    .width(38)
                    .textAlign(TextAlign.End)
                }
                .width('100%')
                .padding({ left: 8, right: 8, top: 6, bottom: 6 })
                .backgroundColor(
                  this.soloPartId === pt.id ? this.palette.surfaceElevated : 'transparent'
                )
                .borderRadius(10)
                .opacity(this.soloPartId.length > 0 && this.soloPartId !== pt.id ? 0.4 : 1.0)
                .onClick(() => {
                  this.toggleSoloPart(pt.id);
                })
              },
              (pt: UsagePartDto) =>
                `leg-${isTokensCard ? 'tok' : 'ses'}-${pt.id}-${pt.tokens}-${pt.sessions}-${this.soloPartId}`
            )
          }
          .width('100%')
        }

        // 72vp Stacked Bar Chart + Floating Overlay Tooltip (ZERO layout height jump!)
        Stack({ alignContent: Alignment.BottomStart }) {
          Row({ space: this.usageRange === 'month' ? 2 : this.usageRange === 'week' ? 8 : 3 }) {
            ForEach(
              this.measureForCard(isTokensCard).buckets,
              (b: UsageBucketDto) => {
                Column() {
                  Blank()
                  if (
                    !b.isFuture &&
                    this.measureForCard(isTokensCard).parts.length > 0 &&
                    this.stackedSegmentsForBucket(this.measureForCard(isTokensCard), b.index).length >
                      0
                  ) {
                    Column({ space: 1.5 }) {
                      ForEach(
                        this.stackedSegmentsForBucket(this.measureForCard(isTokensCard), b.index),
                        (seg: StackedSegmentSpec) => {
                          Row()
                            .width('100%')
                            .height(seg.heightVp)
                            .backgroundColor(seg.colorHex)
                        },
                        (seg: StackedSegmentSpec) =>
                          `seg-${isTokensCard ? 'tok' : 'ses'}-${b.index}-${seg.id}-${seg.heightVp}`
                      )
                    }
                    .width('100%')
                    .borderRadius(this.usageRange === 'week' ? 5 : 3)
                    .clip(true)
                  } else {
                    Row()
                      .width('100%')
                      .height(this.solidBarHeightVp(this.measureForCard(isTokensCard), b.index))
                      .borderRadius(this.usageRange === 'week' ? 5 : 3)
                      .backgroundColor(
                        b.isFuture
                          ? this.palette.borderSubtle
                          : b.isCurrent
                            ? this.palette.brandAccent
                            : hexWithAlpha(this.palette.ink, 0.32)
                      )
                  }
                }
                .layoutWeight(1)
                .height(72)
                .opacity(
                  this.pickedBucketForCard(isTokensCard) >= 0 &&
                    this.pickedBucketForCard(isTokensCard) !== b.index
                    ? 0.35
                    : 1.0
                )
                .onClick(() => {
                  if (!b.isFuture) {
                    triggerLightHaptic();
                    this.togglePickedBucketForCard(isTokensCard, b.index);
                  }
                })
              },
              (b: UsageBucketDto) =>
                `bar-${isTokensCard ? 'tok' : 'ses'}-${b.index}-${b.tokens}-${b.sessions}-${this.soloPartId}-${this.pickedBucketForCard(isTokensCard)}`
            )
          }
          .width('100%')
          .height(72)

          // Floating overlay callout tooltip anchored 6vp above the 72vp bars
          if (
            this.pickedBucketForCard(isTokensCard) >= 0 &&
            this.pickedBucketForCard(isTokensCard) <
              this.measureForCard(isTokensCard).buckets.length
          ) {
            Column({ space: 3 }) {
              Text(
                this.calloutPrimaryLine(
                  this.measureForCard(isTokensCard),
                  this.pickedBucketForCard(isTokensCard)
                )
              )
                .fontSize(14)
                .fontWeight(FontWeight.Bold)
                .fontFeature('"tnum" 1')
                .fontColor(this.palette.ink)

              Text(
                this.calloutSecondaryLine(
                  this.measureForCard(isTokensCard),
                  this.pickedBucketForCard(isTokensCard)
                )
              )
                .fontSize(11.5)
                .fontFeature('"tnum" 1')
                .fontColor(this.palette.inkSecondary)

              if (
                this.calloutPartsFor(
                  this.measureForCard(isTokensCard),
                  this.pickedBucketForCard(isTokensCard)
                ).length > 0
              ) {
                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ top: 3, bottom: 3 })

                ForEach(
                  this.calloutPartsFor(
                    this.measureForCard(isTokensCard),
                    this.pickedBucketForCard(isTokensCard)
                  ),
                  (pt: UsagePartDto) => {
                    Row({ space: 6 }) {
                      Row()
                        .width(8)
                        .height(8)
                        .borderRadius(2)
                        .backgroundColor(this.partHexColor(pt))
                      Text(pt.name)
                        .fontSize(12)
                        .fontColor(this.palette.ink)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                        .layoutWeight(1)
                      Text(
                        this.calloutPartValueLabel(
                          this.measureForCard(isTokensCard),
                          pt,
                          this.pickedBucketForCard(isTokensCard)
                        )
                      )
                        .fontSize(12)
                        .fontWeight(FontWeight.Bold)
                        .fontFeature('"tnum" 1')
                        .fontColor(this.palette.ink)
                    }
                    .width('100%')
                  },
                  (pt: UsagePartDto) =>
                    `call-pt-${isTokensCard ? 'tok' : 'ses'}-${pt.id}-${this.pickedBucketForCard(isTokensCard)}`
                )
              }
            }
            .width(this.calloutTooltipWidthVp())
            .padding({ left: 11, right: 11, top: 8, bottom: 8 })
            .backgroundColor(this.palette.isDark ? '#2C2C32' : '#FFFFFF')
            .borderRadius(13)
            .border({ width: 0.5, color: this.palette.border })
            .shadow({ radius: 16, color: 'rgba(0, 0, 0, 0.20)', offsetX: 0, offsetY: 4 })
            .alignItems(HorizontalAlign.Start)
            .offset({ x: this.calloutOffsetX(isTokensCard), y: -78 })
            .onClick(() => {
              this.dismissPickedBucketForCard(isTokensCard);
            })
          }
        }
        .width('100%')
        .height(72)
        .clip(false)
        .zIndex(10)
        .onAreaChange((_oldArea: Area, newArea: Area) => {
          this.handleChartAreaChange(newArea);
        })

        // Axis labels under 72vp chart: dynamic 24h HourAxis or month+day DayAxis with brandAccent 'Now' / 'Today'
        if (this.usageRange === 'today') {
          Stack({ alignContent: Alignment.TopStart }) {
            ForEach(
              HOUR_AXIS_MARKS,
              (mark: number) => {
                if (this.shouldShowHourMark(mark, this.measureForCard(isTokensCard))) {
                  Text(mark === 0 || mark === 24 ? L('%lld h', mark) : `${mark}`)
                    .fontSize(11)
                    .fontFeature('"tnum" 1')
                    .fontColor(this.palette.inkTertiary)
                    .width(40)
                    .textAlign(TextAlign.Center)
                    .offset({ x: this.hourTickOffsetX(mark), y: 0 })
                }
              },
              (mark: number) =>
                `hr-mark-${isTokensCard ? 'tok' : 'ses'}-${mark}-${this.hourAxisWidthVp}-${this.measureForCard(isTokensCard).nowBucketIndex}`
            )

            Text(L('Now'))
              .fontSize(11)
              .fontWeight(FontWeight.Medium)
              .fontFeature('"tnum" 1')
              .fontColor(this.palette.brandAccent)
              .width(44)
              .textAlign(TextAlign.Center)
              .offset({ x: this.hourNowOffsetX(this.measureForCard(isTokensCard)), y: 0 })
          }
          .width('100%')
          .height(14)
          .onAreaChange((_oldArea: Area, newArea: Area) => {
            this.handleHourAxisAreaChange(newArea);
          })
        } else if (this.measureForCard(isTokensCard).buckets.length > 0) {
          Row() {
            Text(this.dayAxisFirstLabel(isTokensCard))
              .fontSize(11)
              .fontFeature('"tnum" 1')
              .fontColor(this.palette.inkTertiary)
            Blank()
            Text(this.dayAxisMidLabel(isTokensCard))
              .fontSize(11)
              .fontFeature('"tnum" 1')
              .fontColor(this.palette.inkTertiary)
            Blank()
            Text(L('Today'))
              .fontSize(11)
              .fontWeight(FontWeight.Medium)
              .fontFeature('"tnum" 1')
              .fontColor(this.palette.brandAccent)
          }
          .width('100%')
        }

        Row().width('100%').height(0.5).backgroundColor(this.palette.separator)

        // Facts row
        Row({ space: 8 }) {
          ForEach(
            this.measureForCard(isTokensCard).facts,
            (fact: UsageFactDto) => {
              Column({ space: 2 }) {
                Text(fact.label)
                  .fontSize(11.5)
                  .fontColor(this.palette.inkSecondary)
                Text(fact.value)
                  .fontSize(15)
                  .fontWeight(FontWeight.Bold)
                  .fontFeature('"tnum" 1')
                  .fontColor(this.palette.ink)
                  .maxLines(1)
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)
            },
            (fact: UsageFactDto) =>
              `fact-${isTokensCard ? 'tok' : 'ses'}-${fact.label}-${fact.value}`
          )
        }
        .width('100%')
      }
      .width('100%')
      .padding({ left: 18, right: 18, top: 16, bottom: 14 })
      .backgroundColor(this.palette.surface)
      .borderRadius(26)
      .clip(false)
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
  }

  @Builder
  renderWeeksHeatmapSection(view: UsageViewDto) {
    Column({ space: 8 }) {
      Row() {
        Text(L('Last 18 Weeks'))
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .layoutWeight(1)

        Text(L('%lld active days · %lld-day streak', view.activeDays, view.streakDays))
          .fontSize(12.5)
          .fontFeature('"tnum" 1')
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')
      .padding({ left: 4, right: 4 })

      Column() {
        Canvas(this.heatmapCtx)
          .width('100%')
          .height(this.heatmapHeightVp())
          .onReady(() => {
            this.heatmapReady = true;
            this.drawHeatmapCanvas();
          })
          .onAreaChange((_oldArea: Area, newArea: Area) => {
            this.handleHeatmapAreaChange(newArea);
          })
      }
      .width('100%')
      .padding(14)
      .backgroundColor(this.palette.surface)
      .borderRadius(26)
    }
    .width('100%')
  }
}

// ============================================================================
// 5. SessionsPane (retained for standalone Tasks hub & Index compatibility)
// ============================================================================

@Component
export struct SessionsPane {
  @Prop world: WorldSnapshotDto = AppStore.instance.world;
  @Prop selectedSessionId: string = '';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State query: string = '';
  @State machineFilter: string = '';
  @State showArchived: boolean = false;

  private filteredSessions(): Array<SessionCardDto> {
    const q: string = this.query.trim().toLowerCase();
    const out: Array<SessionCardDto> = [];
    for (let i: number = 0; i < this.world.sessions.length; i++) {
      const s: SessionCardDto = this.world.sessions[i];
      if (!this.showArchived && s.status === 'archived') continue;
      if (this.showArchived && s.status !== 'archived') continue;
      if (this.machineFilter.length > 0 && s.machineId !== this.machineFilter) continue;
      if (q.length > 0) {
        const hay: string =
          `${s.title} ${s.projectId} ${s.machineName} ${s.branch} ${s.agentTitle}`.toLowerCase();
        if (hay.indexOf(q) < 0) continue;
      }
      out.push(s);
    }
    return out;
  }

  private toggleCardPin(s: SessionCardDto): void {
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      eng.setSessionPinned(s.machineId, s.sessionId, !s.pinned);
    }
  }

  private toggleCardArchived(s: SessionCardDto): void {
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      const targetArchived: boolean = s.status !== 'archived';
      eng.setSessionArchived(s.machineId, s.sessionId, targetArchived);
      if (targetArchived) {
        AppStore.instance.showToast(L('Task archived'), () => {
          eng.setSessionArchived(s.machineId, s.sessionId, false);
        });
      }
    }
  }

  build() {
    Column({ space: 10 }) {
      Row() {
        Text(sessionsL('Tasks'))
          .fontSize(26)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
        Blank()
        Row({ space: 5 }) {
          HermeshSymbol({
            name: 'plus',
            sizeVp: 13,
            color: this.palette.bg,
            strokeWidth: 2.2,
          })
          Text(L('New'))
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.bg)
        }
        .height(34)
        .padding({ left: 14, right: 14 })
        .backgroundColor(this.palette.ink)
        .borderRadius(17)
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.openRoot('NewSession', this.machineFilter);
        })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12 })

      Row() {
        TextInput({ text: this.query, placeholder: L('Search tasks, branches, projects…') })
          .height(38)
          .fontSize(13.5)
          .fontColor(this.palette.ink)
          .backgroundColor(this.palette.surface)
          .borderRadius(10)
          .border({ width: 0.5, color: this.palette.border })
          .onChange((v: string) => {
            this.query = v;
          })
      }
      .width('100%')
      .padding({ left: 16, right: 16 })

      Scroll() {
        Row({ space: 8 }) {
          this.renderFilterChip(L('All'), this.machineFilter.length === 0 && !this.showArchived, () => {
            this.machineFilter = '';
            this.showArchived = false;
          })
          ForEach(
            this.world.machines,
            (m: MachineDto) => {
              this.renderFilterChip(
                m.name,
                this.machineFilter === m.machineId && !this.showArchived,
                () => {
                  this.machineFilter = m.machineId;
                  this.showArchived = false;
                }
              )
            },
            (m: MachineDto) => `sp-flt-${m.machineId}`
          )
          this.renderFilterChip(sessionsL('Archived'), this.showArchived, () => {
            this.showArchived = !this.showArchived;
          })
        }
        .padding({ left: 16, right: 16 })
      }
      .scrollable(ScrollDirection.Horizontal)
      .scrollBar(BarState.Off)
      .width('100%')

      List({ space: 8 }) {
        ForEach(
          this.filteredSessions(),
          (s: SessionCardDto) => {
            ListItem() {
              this.renderSessionCard(s)
            }
          },
          (s: SessionCardDto) => `sp-sess-${s.sessionId}-${s.status}-${s.pinned}-${s.updatedAtSec}`
        )
      }
      .width('100%')
      .layoutWeight(1)
      .padding({ left: 16, right: 16, bottom: 16 })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderFilterChip(label: string, active: boolean, onTap: () => void) {
    Text(label)
      .fontSize(12.5)
      .fontWeight(active ? FontWeight.Bold : FontWeight.Regular)
      .fontColor(active ? this.palette.bg : this.palette.inkSecondary)
      .backgroundColor(active ? this.palette.ink : this.palette.surface)
      .borderRadius(16)
      .border({ width: 0.5, color: active ? this.palette.ink : this.palette.border })
      .padding({ left: 12, right: 12, top: 6, bottom: 6 })
      .onClick(() => {
        triggerLightHaptic();
        onTap();
      })
  }

  @Builder
  renderSessionCard(s: SessionCardDto) {
    Column({ space: 6 }) {
      Row() {
        Row({ space: 6 }) {
          Row()
            .width(8)
            .height(8)
            .borderRadius(4)
            .backgroundColor(
              s.status === 'running'
                ? this.palette.success
                : s.status === 'waiting'
                  ? this.palette.warning
                  : s.status === 'failed'
                    ? this.palette.danger
                    : this.palette.inkTertiary
            )
          Text(s.title)
            .fontSize(15)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .layoutWeight(1)

        Text(s.pinned ? L('Unpin') : L('Pin'))
          .fontSize(11)
          .fontColor(this.palette.inkTertiary)
          .padding({ left: 8, right: 6, top: 2, bottom: 2 })
          .onClick(() => {
            this.toggleCardPin(s);
          })

        Text(s.status === 'archived' ? L('Unarchive') : L('Archive'))
          .fontSize(11)
          .fontColor(this.palette.inkTertiary)
          .padding({ left: 6, right: 4, top: 2, bottom: 2 })
          .onClick(() => {
            this.toggleCardArchived(s);
          })
      }
      .width('100%')

      Row({ space: 8 }) {
        Text(`${s.machineName} · ${s.projectId} · ${s.agentTitle}`)
          .fontSize(12)
          .fontColor(this.palette.inkSecondary)
        Blank()
        if (s.filesChanged > 0) {
          Text(`+${s.insertions} −${s.deletions}`)
            .fontSize(11.5)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.success)
        }
      }
      .width('100%')

      if (s.branch.length > 0) {
        Text(s.branch)
          .fontFamily('monospace')
          .fontSize(11)
          .fontColor(this.palette.inkTertiary)
      }
    }
    .width('100%')
    .padding(14)
    .backgroundColor(
      this.selectedSessionId === s.sessionId ? this.palette.surfaceElevated : this.palette.surface
    )
    .borderRadius(14)
    .border({
      width: this.selectedSessionId === s.sessionId ? 1.2 : 0.5,
      color: this.selectedSessionId === s.sessionId ? this.palette.ink : this.palette.border,
    })
    .alignItems(HorizontalAlign.Start)
    .onClick(() => {
      triggerLightHaptic();
      AppStore.instance.openSession(s);
    })
  }
}
