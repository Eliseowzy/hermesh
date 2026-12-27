// HarmonyOS NEXT ArkUI Stage Views for:
//   1. SessionsHubView — grouped/sorted collapsible session tree with Her nesting, flush borderless rows,
//      brandAccent running wave, muted Git/PR delivery marks, Shared with Me, CheckArchive flow, and 6s Undo toast.
//   2. NewSessionView — centered NewSessionPresence Agent vs Her switcher, 26fp hero prompt, placeRow pills,
//      collapsible 24vp composer card with photo thumbnails, AttachSheet + Permission Mode, and crash-safe draft handoff.
//   3. SessionSearchSheetView — auto-focused debounced search with single-row filters, keyword highlights,
//      archived match count footer, and conditional matched excerpts.
//   4. ImportSessionsSheetView — CLI history browser per machine & agent instance, auto-import toggle,
//      multi-folder batch checklist, and 800ms polled import job progress bar with Stop support.

import {
  AgentLogoView,
  copyTextToClipboard,
  EnvironmentBadgeView,
  FolderBadgeIconView,
  HermeshMarkView,
  HermeshPalette,
  HermeshSymbol,
  HerSmallCatView,
  LIGHT_PALETTE,
  MovingMarkView,
  RunningWaveDotsView,
  SharedGitDeliveryGlyphView,
  triggerLightHaptic,
} from '../design/Theme';
import { HerAvatarView } from './HerAndOfficeView';
import {
  ArchiveCheckResultDto,
  AttachmentRefDto,
  base64Encode,
  codingAgentTitle,
  ComposerBranchDto,
  ComposerCatalogDto,
  ComposerModelDto,
  ComposerProjectMemberDto,
  ComposerProviderDto,
  ComposerReasoningChoiceDto,
  currentLanguage,
  ImportableFolderDto,
  ImportableSessionItemDto,
  ImportableSessionsViewDto,
  ImportJobDto,
  ImportStatusItemDto,
  L,
  MachineDto,
  PendingAcceptedShareDto,
  ProjectDto,
  SCRATCH_PROJECT,
  SessionListOptionsDto,
  SessionSearchHitDto,
  SessionSectionDto,
  sessionsL,
  SessionTreeRowDto,
  SharedWithMeItemDto,
  SharingOverviewDto,
  StartRichSessionParamsDto,
  WorldSnapshotDto,
} from '../gen/hermesh_sdk';
import {
  AppRouteEntry,
  AppSheetEntry,
  AppStore,
  ComposerDraftDto,
  createRouteEntry,
  createSheetEntry,
  PickedLocalFileDto,
} from '../model/AppModel';

interface GroupOptionSpec {
  id: string;
  labelKey: string;
}

interface SortOptionSpec {
  id: string;
}

interface RuntimeModeSpec {
  id: string;
  titleKey: string;
  hintKey: string;
}

interface StatusFilterSpec {
  id: string;
  labelKey: string;
  fromSessionsBundle: boolean;
}

interface ArchiveDialogState {
  row: SessionTreeRowDto;
  check: ArchiveCheckResultDto;
  showAllLocalFiles: boolean;
  alsoDeleteFiles: boolean;
}

interface RememberedProjectChoiceDto {
  providerId: string;
  modelSlug: string;
  reasoningEffort: string;
  runtimeMode: string;
  useWorktree: boolean;
  baseRef: string;
  fromRemote: boolean;
  branch: string;
}

interface RememberedTargetDto {
  machineId: string;
  projectId: string;
  roleIsHer: boolean;
}

interface PendingUploadDto {
  id: string;
  name: string;
  sizeBytes: number;
  localPath: string;
  mimeType: string;
  imageUri: string;
}

interface AttachmentPreviewDto {
  blobSha256: string;
  localPath: string;
  mimeType: string;
  imageUri: string;
}

interface CliAgentChoiceDto {
  instanceId: string;
  title: string;
}

interface ProviderModelSectionDto {
  provider: ComposerProviderDto;
  models: Array<ComposerModelDto>;
}

interface HighlightSegmentDto {
  key: string;
  text: string;
  matched: boolean;
}

interface PendingImportBatchItemDto {
  nativeIds: Array<string>;
  folder: string;
}

interface RowActionItemSpec {
  id: string;
  label: string;
  icon: string;
  destructive: boolean;
}

interface FilterChipSpecDto {
  id: string;
  label: string;
  active: boolean;
  hasChevron: boolean;
  dotColor: string;
  leadingIcon: string;
  machinePlatform: string;
  machineName: string;
  machineOnline: boolean;
  hasMachineBadge: boolean;
  renderKey: string;
}

interface FacetOptionSpecDto {
  id: string;
  label: string;
  selected: boolean;
  dotColor: string;
  agentId: string;
  machinePlatform: string;
  machineName: string;
  machineOnline: boolean;
  hasMachineBadge: boolean;
  isFolder: boolean;
  renderKey: string;
}

const GROUP_OPTIONS: Array<GroupOptionSpec> = [
  { id: 'status', labelKey: 'By Status' },
  { id: 'date', labelKey: 'By Date' },
  { id: 'project', labelKey: 'By Project' },
  { id: 'agent', labelKey: 'By Agent' },
  { id: 'machine', labelKey: 'By Machine' },
];

const SORT_OPTIONS: Array<SortOptionSpec> = [
  { id: 'default' },
  { id: 'created' },
  { id: 'updated' },
];

const RUNTIME_MODES: Array<RuntimeModeSpec> = [
  {
    id: 'supervised',
    titleKey: 'Supervised',
    hintKey: 'Asks before each file change, command or outside tool',
  },
  {
    id: 'auto_edits',
    titleKey: 'Auto-Accept Edits',
    hintKey: 'Changes files in the project; asks before commands and sensitive files',
  },
  {
    id: 'auto',
    titleKey: 'Smart Auto',
    hintKey: 'Changes files and runs routine builds and tests; asks before risky steps',
  },
  {
    id: 'full_access',
    titleKey: 'Full Access',
    hintKey: 'Does anything, within the machine’s limit',
  },
];

const SEARCH_STATUS_FILTERS: Array<StatusFilterSpec> = [
  { id: 'all', labelKey: 'All', fromSessionsBundle: false },
  { id: 'waiting', labelKey: 'Needs You', fromSessionsBundle: false },
  { id: 'active', labelKey: 'In Progress', fromSessionsBundle: false },
  { id: 'failed', labelKey: 'Failed', fromSessionsBundle: false },
  { id: 'done', labelKey: 'Done', fromSessionsBundle: false },
];

const FALLBACK_CLI_AGENTS: Array<string> = ['claude', 'codex', 'gemini', 'cursor', 'antigravity'];

function formatByteSize(bytes: number): string {
  const safe = Math.max(0, Math.trunc(bytes));
  if (safe < 1024) {
    return `${safe} B`;
  }
  if (safe < 1024 * 1024) {
    return `${(safe / 1024).toFixed(1)} KB`;
  }
  return `${(safe / (1024 * 1024)).toFixed(1)} MB`;
}

function reasoningLevelTitle(id: string, fallbackLabel: string): string {
  const norm = id.trim().toLowerCase();
  if (norm === 'minimal') return L('Minimal');
  if (norm === 'low') return L('Low');
  if (norm === 'medium') return L('Medium');
  if (norm === 'high') return L('High');
  if (norm === 'xhigh') return L('Extra High');
  if (norm === 'max') return L('Max');
  return fallbackLabel.length > 0 ? fallbackLabel : id;
}

function projectDisplayTitle(projectId: string): string {
  if (projectId.length === 0 || projectId === SCRATCH_PROJECT) {
    return L('Temporary Workspace');
  }
  return projectId;
}

function isImageMimeOrName(mimeType: string, fileName: string): boolean {
  const lowerMime = mimeType.trim().toLowerCase();
  if (lowerMime.startsWith('image/')) return true;
  const lowerName = fileName.trim().toLowerCase();
  return (
    lowerName.endsWith('.png') ||
    lowerName.endsWith('.jpg') ||
    lowerName.endsWith('.jpeg') ||
    lowerName.endsWith('.webp') ||
    lowerName.endsWith('.gif') ||
    lowerName.endsWith('.heic') ||
    lowerName.endsWith('.heif')
  );
}

function buildPickedImageUri(file: PickedLocalFileDto): string {
  if (!isImageMimeOrName(file.mimeType, file.name)) {
    return '';
  }
  if (file.bytes.byteLength > 0) {
    const mime = file.mimeType.trim().toLowerCase().startsWith('image/') ? file.mimeType.trim() : 'image/jpeg';
    return `data:${mime};base64,${base64Encode(file.bytes)}`;
  }
  const cleanPath = file.localPath.trim();
  if (cleanPath.length === 0) return '';
  if (cleanPath.startsWith('file://') || cleanPath.startsWith('data:')) {
    return cleanPath;
  }
  return `file://${cleanPath}`;
}

function splitHighlightSegments(text: string, rawQuery: string): Array<HighlightSegmentDto> {
  if (text.length === 0) return [];
  const cleanQuery = rawQuery.trim().toLowerCase();
  if (cleanQuery.length === 0) {
    const single: HighlightSegmentDto = { key: 'seg-0', text: text, matched: false };
    return [single];
  }
  const lowerText = text.toLowerCase();
  const out: Array<HighlightSegmentDto> = [];
  let cursor = 0;
  let segIdx = 0;
  while (cursor < text.length) {
    const hitPos = lowerText.indexOf(cleanQuery, cursor);
    if (hitPos < 0) {
      const tail: HighlightSegmentDto = {
        key: `seg-${segIdx++}`,
        text: text.slice(cursor),
        matched: false,
      };
      out.push(tail);
      break;
    }
    if (hitPos > cursor) {
      const before: HighlightSegmentDto = {
        key: `seg-${segIdx++}`,
        text: text.slice(cursor, hitPos),
        matched: false,
      };
      out.push(before);
    }
    const matchSeg: HighlightSegmentDto = {
      key: `seg-${segIdx++}`,
      text: text.slice(hitPos, hitPos + cleanQuery.length),
      matched: true,
    };
    out.push(matchSeg);
    cursor = hitPos + cleanQuery.length;
  }
  return out;
}

function toggleStringInList(list: Array<string>, target: string): Array<string> {
  const out: Array<string> = [];
  let found = false;
  for (let i = 0; i < list.length; i++) {
    if (list[i] === target) {
      found = true;
    } else {
      out.push(list[i]);
    }
  }
  if (!found) {
    out.push(target);
  }
  return out;
}

function addUniqueString(list: Array<string>, target: string): Array<string> {
  const out: Array<string> = [];
  let exists = false;
  for (let i = 0; i < list.length; i++) {
    out.push(list[i]);
    if (list[i] === target) {
      exists = true;
    }
  }
  if (!exists) {
    out.push(target);
  }
  return out;
}

function removeStringFromList(list: Array<string>, target: string): Array<string> {
  const out: Array<string> = [];
  for (let i = 0; i < list.length; i++) {
    if (list[i] !== target) {
      out.push(list[i]);
    }
  }
  return out;
}

function herAccentColor(palette: HermeshPalette): string {
  return palette.isDark ? '#B3BCF2' : '#5362CC';
}

function gitPushedTone(palette: HermeshPalette): string {
  return palette.isDark ? '#70A365' : '#2F7D4A';
}

function gitMergedTone(palette: HermeshPalette): string {
  return palette.isDark ? '#907EC0' : '#6E59A5';
}

function gitMarkStrokeHex(gitMarkKind: string, gitPrState: string, palette: HermeshPalette): string {
  if (gitMarkKind === 'pr') {
    if (gitPrState === 'merged') return gitMergedTone(palette);
    if (gitPrState === 'draft' || gitPrState === 'closed') return palette.inkSecondary;
    return gitPushedTone(palette);
  }
  return gitPushedTone(palette);
}

function gitGlyphStateForMark(gitMarkKind: string, gitPrState: string): string {
  if (gitMarkKind === 'pr' && gitPrState === 'merged') {
    return 'merged';
  }
  return 'pr_open';
}

// --- Soft Ambient NewSessionAurora (PresenceView.swift:175-258) ---

@Component
struct NewSessionAuroraView {
  @Prop @Watch('redraw') roleProgress: number = 0;
  @Prop @Watch('redraw') mood: string = 'agent'; // 'agent' | 'her' | 'empty' | 'signedOut'
  @Prop @Watch('redraw') isDark: boolean = false;

  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private ready: boolean = false;
  private canvasW: number = 0;
  private canvasH: number = 0;
  private driftTimer: number = -1;
  private startMs: number = 0;

  aboutToAppear(): void {
    this.startMs = Date.now();
    this.stopTimer();
    this.driftTimer = setInterval(() => {
      if (this.ready) {
        this.drawAurora();
      }
    }, 240);
  }

  aboutToDisappear(): void {
    this.stopTimer();
  }

  private stopTimer(): void {
    if (this.driftTimer !== -1) {
      clearInterval(this.driftTimer);
      this.driftTimer = -1;
    }
  }

  redraw(): void {
    if (this.ready) {
      this.drawAurora();
    }
  }

  private drawAurora(): void {
    const w: number = this.canvasW > 0 ? this.canvasW : (this.ctx.width > 0 ? this.ctx.width : 390);
    const h: number = this.canvasH > 0 ? this.canvasH : (this.ctx.height > 0 ? this.ctx.height : 420);
    this.ctx.clearRect(0, 0, w, h);

    const t: number = Math.min(1, Math.max(0, this.roleProgress));
    const baseAlpha: number = this.isDark ? 0.21 : 0.16;
    const alpha: number = this.mood === 'empty' || this.mood === 'signedOut' ? baseAlpha * 0.72 : baseAlpha;

    let a1r: number = 8;
    let a1g: number = 145;
    let a1b: number = 178;
    let a2r: number = 109;
    let a2g: number = 60;
    let a2b: number = 240;
    if (this.mood === 'empty') {
      a1r = 120; a1g = 136; a1b = 168;
      a2r = 152; a2g = 150; a2b = 200;
    } else if (this.mood === 'signedOut') {
      a1r = 217; a1g = 138; a1b = 43;
      a2r = 109; a2g = 124; a2b = 160;
    }

    const r1: number = Math.round(a1r + (179 - a1r) * t);
    const g1: number = Math.round(a1g + (188 - a1g) * t);
    const b1: number = Math.round(a1b + (242 - a1b) * t);

    const r2: number = Math.round(a2r + (255 - a2r) * t);
    const g2: number = Math.round(a2g + (163 - a2g) * t);
    const b2: number = Math.round(a2b + (190 - a2b) * t);

    const elapsedSec: number = Math.max(0, (Date.now() - this.startMs) / 1000);
    const turn: number = (elapsedSec / 12.0) % 2.0;
    const xPhase: number = turn > 1.0 ? 2.0 - turn : turn;
    const drift: number = xPhase < 0.5 ? 2.0 * xPhase * xPhase : 1.0 - 2.0 * (1.0 - xPhase) * (1.0 - xPhase);
    const driftX: number = -12.0 + 24.0 * drift;
    const driftY: number = 6.0 - 12.0 * drift;

    const cx1: number = w * 0.5 - 96.0 + 42.0 * t + driftX;
    const cy1: number = h * 0.44 - 28.0 - 26.0 * t + driftY;
    const rad1: number = 225.0;
    const grad1 = this.ctx.createRadialGradient(cx1, cy1, 0, cx1, cy1, rad1);
    grad1.addColorStop(0, `rgba(${r1}, ${g1}, ${b1}, ${alpha.toFixed(3)})`);
    grad1.addColorStop(0.52, `rgba(${r1}, ${g1}, ${b1}, ${(alpha * 0.38).toFixed(3)})`);
    grad1.addColorStop(1, `rgba(${r1}, ${g1}, ${b1}, 0)`);
    this.ctx.fillStyle = grad1;
    this.ctx.beginPath();
    this.ctx.arc(cx1, cy1, rad1, 0, Math.PI * 2);
    this.ctx.fill();

    const cx2: number = w * 0.5 + 96.0 - 24.0 * t + driftX * 0.7;
    const cy2: number = h * 0.44 - 48.0 + 6.0 * t + driftY * 0.7;
    const rad2: number = 210.0;
    const grad2 = this.ctx.createRadialGradient(cx2, cy2, 0, cx2, cy2, rad2);
    grad2.addColorStop(0, `rgba(${r2}, ${g2}, ${b2}, ${alpha.toFixed(3)})`);
    grad2.addColorStop(0.52, `rgba(${r2}, ${g2}, ${b2}, ${(alpha * 0.38).toFixed(3)})`);
    grad2.addColorStop(1, `rgba(${r2}, ${g2}, ${b2}, 0)`);
    this.ctx.fillStyle = grad2;
    this.ctx.beginPath();
    this.ctx.arc(cx2, cy2, rad2, 0, Math.PI * 2);
    this.ctx.fill();
  }

  build() {
    Canvas(this.ctx)
      .width('100%')
      .height('100%')
      .onAreaChange((_oldArea: Area, newArea: Area) => {
        this.canvasW = Number(newArea.width);
        this.canvasH = Number(newArea.height);
        this.redraw();
      })
      .onReady(() => {
        this.ready = true;
        this.drawAurora();
      })
  }
}

// ============================================================================
// 1. SessionsHubView
// ============================================================================

@Component
export struct SessionsHubView {
  @Prop @Watch('onWorldChanged') world: WorldSnapshotDto = AppStore.instance.world;
  @Prop isPushed: boolean = false;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State grouping: string = 'status';
  @State sort: string = 'default';
  @State newestFirst: boolean = true;
  @State showMetadata: boolean = true;
  @State nest: boolean = true;
  @State showArchived: boolean = false;
  @State machineFilter: string = '';

  @State collapsedSections: Array<string> = [];
  @State expandedSections: Array<string> = [];
  @State expandedParents: Array<string> = [];
  @State sections: Array<SessionSectionDto> = [];
  @State sharingOverview: SharingOverviewDto | null = null;

  @State showViewMenu: boolean = false;
  @State actionMenuRow: SessionTreeRowDto | null = null;
  @State renameRow: SessionTreeRowDto | null = null;
  @State renameTitle: string = '';
  @State deleteConfirmRow: SessionTreeRowDto | null = null;
  @State archiveDialog: ArchiveDialogState | null = null;
  @State checkingArchiveId: string = '';
  @State loadingOlder: boolean = false;

  @State syncText: string = AppStore.instance.syncText;
  @State syncOffline: boolean = AppStore.instance.syncOffline;
  @State selectedSessionId: string = AppStore.instance.selectedSessionId;

  private unsubscribe: (() => void) | null = null;

  aboutToAppear(): void {
    this.loadSavedPrefs();
    this.syncFromStore();
    this.unsubscribe = AppStore.instance.subscribe(() => {
      this.syncFromStore();
    });
  }

  aboutToDisappear(): void {
    if (this.unsubscribe !== null) {
      this.unsubscribe();
      this.unsubscribe = null;
    }
  }

  private onWorldChanged(): void {
    if (this.machineFilter.length > 0 && !this.hasMachineInWorld(this.machineFilter)) {
      this.machineFilter = '';
    }
    this.refreshSections();
  }

  private hasMachineInWorld(mid: string): boolean {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === mid) {
        return true;
      }
    }
    return false;
  }

  private loadSavedPrefs(): void {
    const g = AppStore.instance.getPref('sessions.grouping', 'status');
    if (g === 'status' || g === 'date' || g === 'project' || g === 'agent' || g === 'machine') {
      this.grouping = g;
    }
    const rawSort = AppStore.instance.getPref('sessions.sort', 'default').trim().toLowerCase();
    const hasAscSuffix = rawSort.endsWith('_asc');
    const baseSort = rawSort.replace(/_(asc|desc)$/, '');
    if (baseSort === 'default' || baseSort === 'updated' || baseSort === 'created') {
      this.sort = baseSort;
    }
    this.newestFirst = hasAscSuffix ? false : AppStore.instance.getBoolPref('sessions.newestFirst', true);
    this.showMetadata = AppStore.instance.getBoolPref('sessions.hubMetadata', true);
    this.nest = AppStore.instance.getBoolPref('sessions.nest', true);
    this.showArchived = AppStore.instance.getBoolPref('sessions.showArchived', false);
  }

  private syncFromStore(): void {
    this.syncText = AppStore.instance.syncText;
    this.syncOffline = AppStore.instance.syncOffline;
    this.selectedSessionId = AppStore.instance.selectedSessionId;
    if (this.machineFilter.length > 0 && !this.hasMachineInWorld(this.machineFilter)) {
      this.machineFilter = '';
    }
    this.refreshSections();
  }

  private hasAnyActiveInWorld(): boolean {
    for (let i = 0; i < this.world.sessions.length; i++) {
      const st = this.world.sessions[i].status;
      if (st === 'running' || st === 'preparing' || st === 'queued') {
        return true;
      }
    }
    return false;
  }

  private effectiveSortKey(): string {
    return this.newestFirst ? this.sort : `${this.sort}_asc`;
  }

  private persistSortPrefs(): void {
    if (!AppStore.instance.isDemo) {
      AppStore.instance.setPref('sessions.sort', this.effectiveSortKey());
      AppStore.instance.setBoolPref('sessions.newestFirst', this.newestFirst);
    }
  }

  private setGrouping(next: string): void {
    this.grouping = next;
    this.expandedSections = [];
    if (!AppStore.instance.isDemo) {
      AppStore.instance.setPref('sessions.grouping', next);
    }
    this.refreshSections();
  }

  private setSort(next: string): void {
    this.sort = next;
    this.persistSortPrefs();
    this.refreshSections();
  }

  private setNewestFirst(next: boolean): void {
    if (this.newestFirst === next) return;
    this.newestFirst = next;
    this.persistSortPrefs();
    this.refreshSections();
  }

  private setShowMetadata(next: boolean): void {
    if (this.showMetadata === next) return;
    this.showMetadata = next;
    if (!AppStore.instance.isDemo) {
      AppStore.instance.setBoolPref('sessions.hubMetadata', this.showMetadata);
    }
  }

  private setNest(next: boolean): void {
    if (this.nest === next) return;
    this.nest = next;
    if (!AppStore.instance.isDemo) {
      AppStore.instance.setBoolPref('sessions.nest', this.nest);
    }
    this.refreshSections();
  }

  private toggleShowArchived(): void {
    this.showArchived = !this.showArchived;
    if (!AppStore.instance.isDemo) {
      AppStore.instance.setBoolPref('sessions.showArchived', this.showArchived);
    }
    this.refreshSections();
  }

  private refreshSections(): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      this.sections = [];
      this.sharingOverview = null;
      return;
    }
    this.sections = this.computeSections();
    try {
      const ov = eng.getSharingOverview();
      this.sharingOverview =
        ov.sharedWithMe.length > 0 || ov.pendingAccepted.length > 0 ? ov : null;
    } catch {
      this.sharingOverview = null;
    }
  }

  private computeSections(): Array<SessionSectionDto> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return [];
    }
    const sortKey = this.effectiveSortKey();
    const opts: SessionListOptionsDto = {
      grouping: this.grouping,
      sort: sortKey,
      sortMode: sortKey,
      newestFirst: this.newestFirst,
      nest: this.nest,
      showArchived: this.showArchived,
    };
    const raw = eng.getSessionSections(opts, this.expandedSections, this.expandedParents, this.selectedSessionId);
    if (this.machineFilter.length === 0) {
      return raw;
    }
    const filtered: Array<SessionSectionDto> = [];
    for (let i = 0; i < raw.length; i++) {
      const sec = raw[i];
      const matchingRows: Array<SessionTreeRowDto> = [];
      for (let j = 0; j < sec.rows.length; j++) {
        if (sec.rows[j].machineId === this.machineFilter) {
          matchingRows.push(sec.rows[j]);
        }
      }
      if (matchingRows.length > 0 || sec.targetMachineId === this.machineFilter) {
        const copy: SessionSectionDto = {
          key: sec.key,
          title: sec.title,
          grouping: sec.grouping,
          totalCount: matchingRows.length,
          hiddenCount: sec.targetMachineId === this.machineFilter ? sec.hiddenCount : 0,
          urgentMark: sec.urgentMark,
          canStartScoped: sec.canStartScoped,
          targetMachineId: sec.targetMachineId.length > 0 ? sec.targetMachineId : this.machineFilter,
          targetProjectId: sec.targetProjectId,
          targetAgent: sec.targetAgent,
          rows: matchingRows,
        };
        filtered.push(copy);
      }
    }
    return filtered;
  }

  private isSectionCollapsed(secKey: string): boolean {
    return this.collapsedSections.includes(secKey);
  }

  private toggleSectionCollapsed(secKey: string): void {
    triggerLightHaptic();
    this.collapsedSections = toggleStringInList(this.collapsedSections, secKey);
  }

  private expandSectionMore(secKey: string): void {
    triggerLightHaptic();
    this.expandedSections = addUniqueString(this.expandedSections, secKey);
    this.refreshSections();
  }

  private isParentCollapsed(sessionId: string): boolean {
    return this.expandedParents.includes(`collapsed:${sessionId}`);
  }

  private toggleParentTwist(sessionId: string): void {
    triggerLightHaptic();
    const collapsedKey = `collapsed:${sessionId}`;
    if (this.expandedParents.includes(collapsedKey)) {
      this.expandedParents = removeStringFromList(this.expandedParents, collapsedKey);
    } else {
      const withoutExpand = removeStringFromList(this.expandedParents, sessionId);
      this.expandedParents = addUniqueString(withoutExpand, collapsedKey);
    }
    this.refreshSections();
  }

  private expandParentChildren(sessionId: string): void {
    triggerLightHaptic();
    const withoutCollapse = removeStringFromList(this.expandedParents, `collapsed:${sessionId}`);
    this.expandedParents = addUniqueString(withoutCollapse, sessionId);
    this.refreshSections();
  }

  private sortLabel(sortId: string): string {
    if (sortId === 'created') return L('Created');
    if (sortId === 'updated') return L('Last Active');
    return this.grouping === 'status' ? L('Default (In Progress by Created)') : L('Default (by Last Active)');
  }

  private urgentDotColor(mark: string): string {
    if (mark === 'waiting') return this.palette.indicatorOrange;
    if (mark === 'failed') return this.palette.danger;
    if (mark === 'running') return this.palette.brandAccent;
    if (mark === 'unread') return this.palette.brandAccent;
    return this.palette.inkTertiary;
  }

  private isRowRunning(row: SessionTreeRowDto): boolean {
    return (
      row.collapsedMark.length === 0 &&
      !row.needsAttention &&
      !row.isFailed &&
      row.status !== 'waiting' &&
      row.status !== 'failed' &&
      (row.isActive || row.status === 'running')
    );
  }

  private selectedOfflineMachine(): MachineDto | null {
    if (this.machineFilter.length === 0 || !this.world.status.relayConnected) {
      return null;
    }
    for (let i = 0; i < this.world.machines.length; i++) {
      const m = this.world.machines[i];
      if (m.machineId === this.machineFilter && !m.local) {
        if (!m.online || m.unreachableError.length > 0 || m.tunnelPhase === 'unreachable') {
          return m;
        }
      }
    }
    return null;
  }

  private openNetworkDiagnostics(targetMid: string = ''): void {
    triggerLightHaptic();
    const mid = targetMid.length > 0 ? targetMid : this.machineFilter;
    const entry: AppRouteEntry = createRouteEntry('NetworkDiagnostics', mid, mid);
    AppStore.instance.pushMainRoute(entry);
  }

  private syncSubtitleDisplay(): string {
    if (this.syncText.length === 0) return '';
    if (this.syncOffline && !this.syncText.includes(L('Reconnecting'))) {
      return `${this.syncText} · ${L('Reconnecting')}`;
    }
    return this.syncText;
  }

  private handleRowTap(row: SessionTreeRowDto): void {
    triggerLightHaptic();
    if (row.isHer && row.parentSessionId.length === 0) {
      const eng = AppStore.instance.getEngine();
      if (eng !== null && row.machineId.length > 0) {
        eng.her.selectMachine(row.machineId);
      }
      AppStore.instance.openRoot('Her');
      return;
    }
    AppStore.instance.openSessionById(row.sessionId, row.machineId, false);
  }

  private openScopedNewSession(sec: SessionSectionDto): void {
    triggerLightHaptic();
    const isHer = sec.targetAgent === 'her' || sec.targetProjectId === 'her';
    const targetMid = sec.targetMachineId.length > 0 ? sec.targetMachineId : this.machineFilter;
    AppStore.instance.openRoot('NewSession', targetMid, isHer ? '' : sec.targetProjectId, sec.targetAgent, isHer);
  }

  private openRowSheet(kind: string, row: SessionTreeRowDto): void {
    this.actionMenuRow = null;
    const entry: AppSheetEntry = createSheetEntry(kind, row.sessionId, row.machineId);
    entry.sessionId = row.sessionId;
    AppStore.instance.openSheet(entry);
  }

  private openRenameModal(row: SessionTreeRowDto): void {
    this.actionMenuRow = null;
    this.renameRow = row;
    this.renameTitle = row.title;
  }

  private async submitRenameSession(): Promise<void> {
    const target = this.renameRow;
    const nextTitle = this.renameTitle.trim();
    this.renameRow = null;
    if (target === null || nextTitle.length === 0 || nextTitle === target.title) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    triggerLightHaptic();
    try {
      await eng.updateSessionConfig(target.machineId, target.sessionId, nextTitle);
      this.refreshSections();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private async toggleRowPin(row: SessionTreeRowDto): Promise<void> {
    this.actionMenuRow = null;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    triggerLightHaptic();
    try {
      await eng.setSessionPinned(row.machineId, row.sessionId, !row.pinned);
      this.refreshSections();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private async interruptRowSession(row: SessionTreeRowDto): Promise<void> {
    this.actionMenuRow = null;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    triggerLightHaptic();
    try {
      await eng.interruptSession(row.machineId, row.sessionId);
      this.refreshSections();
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
        this.refreshSections();
        const targetMachineId = row.machineId;
        const targetSessionId = row.sessionId;
        AppStore.instance.showToast(L('Unarchived “%@”', row.title), () => {
          const liveEng = AppStore.instance.getEngine();
          if (liveEng !== null) {
            liveEng.archiveSessionTree(targetMachineId, targetSessionId, true, 0, []).then(() => {
              this.refreshSections();
            });
          }
        });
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
      const check = await eng.checkSessionArchive(row.machineId, row.sessionId);
      this.checkingArchiveId = '';
      const childCount = Math.max(row.childCount, check.childCount);
      if (childCount > 0 || check.localFiles.length > 0 || check.uncommittedFiles > 0) {
        const dlg: ArchiveDialogState = {
          row: row,
          check: check,
          showAllLocalFiles: false,
          alsoDeleteFiles: false,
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
      this.refreshSections();
      const targetMachineId = row.machineId;
      const targetSessionId = row.sessionId;
      AppStore.instance.showToast(L('Archived “%@”', row.title), () => {
        const liveEng = AppStore.instance.getEngine();
        if (liveEng !== null) {
          liveEng.archiveSessionTree(targetMachineId, targetSessionId, false, 0, []).then(() => {
            this.refreshSections();
          });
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
    const deletedTitle = row.title;
    try {
      await eng.deleteSession(row.machineId, row.sessionId);
      this.refreshSections();
      AppStore.instance.showToast(L('Deleted “%@”', deletedTitle));
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private async handleLoadOlder(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.loadingOlder) return;
    triggerLightHaptic();
    this.loadingOlder = true;
    try {
      await eng.loadOlderSessions();
      this.refreshSections();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.loadingOlder = false;
    }
  }

  private visibleLocalFiles(dlg: ArchiveDialogState): Array<string> {
    if (dlg.showAllLocalFiles) {
      return dlg.check.localFiles;
    }
    return dlg.check.localFiles.slice(0, 3);
  }

  private deleteDialogBody(row: SessionTreeRowDto): string {
    const parts: Array<string> = [];
    if (row.branch.length > 0) {
      parts.push(
        L(
          'Its record, conversation and worktree are deleted for good. The agent’s changes stay on the branch %@.',
          row.branch
        )
      );
    } else {
      parts.push(L('Its record and conversation are deleted for good.'));
    }
    if (row.isActive) {
      parts.push(L('Its turn in progress is interrupted first.'));
    }
    if (row.isHer && row.parentSessionId.length === 0) {
      parts.push(L('The tasks it sent are kept.'));
    }
    const lang = currentLanguage();
    const sep = lang.startsWith('zh') || lang.startsWith('ja') ? '' : ' ';
    return parts.join(sep);
  }

  private archiveChildDialogTitle(row: SessionTreeRowDto, count: number): string {
    if (count === 1) {
      return L('Archive “%@” and %lld task?', row.title, 1);
    }
    return L('Archive “%@” and %lld tasks?', row.title, count);
  }

  private archiveChildDialogBody(count: number, uncommittedCount: number): string {
    const parts: Array<string> = [];
    if (count === 1) {
      parts.push(
        L(
          'The %lld task it sent will be archived too, releasing its worktree while keeping changes on its branch. You can unarchive them later.',
          1
        )
      );
    } else {
      parts.push(
        L(
          'The %lld tasks it sent will be archived too, releasing their worktrees while keeping changes on their branches. You can unarchive them later.',
          count
        )
      );
    }
    if (uncommittedCount > 0) {
      parts.push(L('%lld of these tasks have uncommitted changes, which will be saved.', uncommittedCount));
    }
    const lang = currentLanguage();
    const sep = lang.startsWith('zh') || lang.startsWith('ja') ? '' : ' ';
    return parts.join(sep);
  }

  private shouldShowDrawerButton(): boolean {
    return (
      !this.isPushed &&
      AppStore.instance.routeStack.length === 0 &&
      !AppStore.instance.isSidebarExpanded() &&
      !AppStore.instance.isRailVisible()
    );
  }

  private openUnreachableBannerDiagnostics(): void {
    const b = this.world.unreachableBanner;
    this.openNetworkDiagnostics(b !== null ? b.targetMachineId : '');
  }

  private openSelectedOfflineDiagnostics(): void {
    const m = this.selectedOfflineMachine();
    this.openNetworkDiagnostics(m !== null ? m.machineId : '');
  }

  private isFirstChildInSection(sec: SessionSectionDto, rowIdx: number): boolean {
    return rowIdx > 0 && sec.rows[rowIdx].indentLevel > 0 && sec.rows[rowIdx - 1].indentLevel === 0;
  }

  private isLastChildInSection(sec: SessionSectionDto, rowIdx: number): boolean {
    return (
      sec.rows[rowIdx].indentLevel > 0 &&
      (rowIdx + 1 >= sec.rows.length || sec.rows[rowIdx + 1].indentLevel === 0)
    );
  }

  private parentRowForIndex(sec: SessionSectionDto, rowIdx: number): SessionTreeRowDto | null {
    for (let i = rowIdx; i >= 0; i--) {
      if (sec.rows[i].indentLevel === 0) {
        return sec.rows[i];
      }
    }
    return null;
  }

  private trailingHiddenChildrenForRow(sec: SessionSectionDto, rowIdx: number): number {
    const row = sec.rows[rowIdx];
    if (row.indentLevel === 0) {
      const hasVisibleChildAfter = rowIdx + 1 < sec.rows.length && sec.rows[rowIdx + 1].indentLevel > 0;
      if (!hasVisibleChildAfter && !this.isParentCollapsed(row.sessionId) && row.hiddenChildCount > 0) {
        return row.hiddenChildCount;
      }
      return 0;
    }
    if (!this.isLastChildInSection(sec, rowIdx)) {
      return 0;
    }
    const parent = this.parentRowForIndex(sec, rowIdx);
    if (parent !== null && !this.isParentCollapsed(parent.sessionId) && parent.hiddenChildCount > 0) {
      return parent.hiddenChildCount;
    }
    return 0;
  }

  private parentIdForTrailingShowMore(sec: SessionSectionDto, rowIdx: number): string {
    const parent = this.parentRowForIndex(sec, rowIdx);
    return parent !== null ? parent.sessionId : sec.rows[rowIdx].parentSessionId;
  }

  private hasRowGitPreview(row: SessionTreeRowDto): boolean {
    return (
      row.branch.length > 0 ||
      row.gitMarkKind.length > 0 ||
      row.gitPrNumber > 0 ||
      row.filesChanged > 0 ||
      row.insertions > 0 ||
      row.deletions > 0
    );
  }

  private rowGitGlyphState(row: SessionTreeRowDto): string {
    if (row.gitMarkKind === 'pr' && row.gitPrState === 'merged') {
      return 'merged';
    }
    if (row.gitMarkKind === 'pr' || row.gitMarkKind === 'pushed') {
      return 'pr_open';
    }
    if (row.filesChanged > 0 || row.insertions > 0 || row.deletions > 0) {
      return 'dirty';
    }
    return 'branch';
  }

  private rowGitTone(row: SessionTreeRowDto): string {
    if (row.gitMarkKind === 'pr') {
      if (row.gitPrState === 'merged') return gitMergedTone(this.palette);
      if (row.gitPrState === 'draft' || row.gitPrState === 'closed') return this.palette.inkSecondary;
      return gitPushedTone(this.palette);
    }
    if (row.gitMarkKind === 'pushed') {
      return gitPushedTone(this.palette);
    }
    if (row.filesChanged > 0 || row.insertions > 0 || row.deletions > 0) {
      return this.palette.gitDirty;
    }
    return this.palette.inkSecondary;
  }

  private rowGitBoxBg(row: SessionTreeRowDto): string {
    if (row.gitMarkKind === 'pr' && row.gitPrState === 'merged') {
      return this.palette.isDark ? '#1F907EC0' : '#146E59A5';
    }
    if (row.gitMarkKind === 'pushed' || (row.gitMarkKind === 'pr' && row.gitPrState !== 'draft' && row.gitPrState !== 'closed')) {
      return this.palette.isDark ? '#1F70A365' : '#142F7D4A';
    }
    if (row.filesChanged > 0 || row.insertions > 0 || row.deletions > 0) {
      return this.palette.isDark ? '#1FE29D46' : '#14B56812';
    }
    return this.palette.surfaceElevated;
  }

  private rowGitBoxBorder(row: SessionTreeRowDto): string {
    if (row.gitMarkKind === 'pr' && row.gitPrState === 'merged') {
      return this.palette.isDark ? '#38907EC0' : '#2E6E59A5';
    }
    if (row.gitMarkKind === 'pushed' || (row.gitMarkKind === 'pr' && row.gitPrState !== 'draft' && row.gitPrState !== 'closed')) {
      return this.palette.isDark ? '#3870A365' : '#2E2F7D4A';
    }
    if (row.filesChanged > 0 || row.insertions > 0 || row.deletions > 0) {
      return this.palette.isDark ? '#38E29D46' : '#2EB56812';
    }
    return this.palette.borderSubtle;
  }

  private rowGitHeadline(row: SessionTreeRowDto): string {
    if (row.gitPrNumber > 0) {
      if (row.gitPrState === 'merged') {
        return `PR #${row.gitPrNumber} · ${L('Merged')}`;
      }
      if (row.gitPrState === 'closed') {
        return `PR #${row.gitPrNumber} · Closed`;
      }
      if (row.gitPrState === 'draft') {
        return `PR #${row.gitPrNumber} · ${L('Draft PR')}`;
      }
      return `PR #${row.gitPrNumber} · Open`;
    }
    if (row.gitMarkKind === 'pushed') {
      return L('Committed & pushed');
    }
    if (row.filesChanged > 0) {
      return row.filesChanged === 1
        ? L('1 uncommitted file')
        : L('%lld uncommitted files', row.filesChanged);
    }
    if (row.insertions > 0 || row.deletions > 0) {
      return L('Changes');
    }
    return L('No code changes');
  }

  private diffBlockColor(block: string): string {
    if (block === 'add' || block === '+') {
      return this.palette.gitAdd;
    }
    if (block === 'del' || block === '-') {
      return this.palette.gitDel;
    }
    return this.palette.fill3;
  }

  private copyActionRowBranch(): void {
    const row = this.actionMenuRow;
    if (row !== null && row.branch.length > 0) {
      triggerLightHaptic();
      copyTextToClipboard(row.branch);
      AppStore.instance.showToast(L('Copied'));
    }
  }

  private openActionRowPrUrl(): void {
    const row = this.actionMenuRow;
    if (row !== null && row.gitPrUrl.length > 0) {
      triggerLightHaptic();
      AppStore.instance.openExternalUrl(row.gitPrUrl);
    }
  }

  private rowPrimaryActionSpecs(row: SessionTreeRowDto): Array<RowActionItemSpec> {
    const items: Array<RowActionItemSpec> = [];
    if (row.indentLevel === 0 && !row.isHer) {
      const migSpec: RowActionItemSpec = {
        id: 'migrate',
        label: L('Continue On'),
        icon: 'arrow.left.arrow.right',
        destructive: false,
      };
      items.push(migSpec);
    }
    if (row.status !== 'archived' && row.indentLevel === 0) {
      const pinSpec: RowActionItemSpec = {
        id: 'pin',
        label: row.pinned ? L('Unpin') : L('Pin'),
        icon: row.pinned ? 'pin.slash' : 'pin',
        destructive: false,
      };
      items.push(pinSpec);
    }
    const renSpec: RowActionItemSpec = {
      id: 'rename',
      label: L('Rename'),
      icon: 'pencil',
      destructive: false,
    };
    items.push(renSpec);
    if (row.isActive) {
      const intSpec: RowActionItemSpec = {
        id: 'interrupt',
        label: L('Interrupt'),
        icon: 'stop.circle',
        destructive: false,
      };
      items.push(intSpec);
    }
    if (!row.isHer) {
      const colSpec: RowActionItemSpec = {
        id: 'collaborate',
        label: L('Invite to Collaborate'),
        icon: 'person.badge.plus',
        destructive: false,
      };
      items.push(colSpec);
      const shrSpec: RowActionItemSpec = {
        id: 'share',
        label: L('Share'),
        icon: 'square.and.arrow.up',
        destructive: false,
      };
      items.push(shrSpec);
    }
    if (row.status === 'archived') {
      const unarchSpec: RowActionItemSpec = {
        id: 'archive',
        label: L('Unarchive'),
        icon: 'tray.and.arrow.up',
        destructive: false,
      };
      items.push(unarchSpec);
    } else if (row.isArchivable) {
      const archSpec: RowActionItemSpec = {
        id: 'archive',
        label: row.childCount > 0 ? L('Archive…') : L('Archive'),
        icon: 'archivebox',
        destructive: false,
      };
      items.push(archSpec);
    }
    return items;
  }

  private handleRowActionSpecTap(actionId: string): void {
    const target = this.actionMenuRow;
    if (target === null) return;
    triggerLightHaptic();
    if (actionId === 'migrate') {
      this.openRowSheet('MigrateSession', target);
    } else if (actionId === 'pin') {
      this.toggleRowPin(target);
    } else if (actionId === 'rename') {
      this.openRenameModal(target);
    } else if (actionId === 'interrupt') {
      this.interruptRowSession(target);
    } else if (actionId === 'collaborate') {
      this.openRowSheet('Share', target);
    } else if (actionId === 'share') {
      this.openRowSheet('Publish', target);
    } else if (actionId === 'archive') {
      this.handleArchiveRequest(target);
    } else if (actionId === 'delete') {
      this.actionMenuRow = null;
      this.deleteConfirmRow = target;
    }
  }

  private expandArchiveDialogLocalFiles(): void {
    const cur = this.archiveDialog;
    if (cur !== null) {
      const expanded: ArchiveDialogState = {
        row: cur.row,
        check: cur.check,
        showAllLocalFiles: true,
        alsoDeleteFiles: cur.alsoDeleteFiles,
      };
      this.archiveDialog = expanded;
    }
  }

  private setArchiveDialogAlsoDelete(isOn: boolean): void {
    const cur = this.archiveDialog;
    if (cur !== null && cur.alsoDeleteFiles !== isOn) {
      const updated: ArchiveDialogState = {
        row: cur.row,
        check: cur.check,
        showAllLocalFiles: cur.showAllLocalFiles,
        alsoDeleteFiles: isOn,
      };
      this.archiveDialog = updated;
    }
  }

  private confirmArchiveFromModal(respectDeleteToggle: boolean): void {
    const dlg = this.archiveDialog;
    if (dlg !== null) {
      this.executeArchive(dlg.row, respectDeleteToggle && dlg.alsoDeleteFiles ? dlg.check.localFiles : []);
    }
  }

  private confirmDeleteFromModal(): void {
    const target = this.deleteConfirmRow;
    if (target !== null) {
      this.confirmDeleteSession(target);
    }
  }

  build() {
    Stack() {
      Column({ space: 0 }) {
        this.renderTopBar()

        if (this.world.unreachableBanner !== null) {
          this.renderUnreachableBanner()
        }

        if (this.world.machines.length >= 1) {
          this.renderEnvironmentFilterStrip()
        }

        if (this.selectedOfflineMachine() !== null) {
          this.renderSelectedMachineOfflineBanner()
        }

        this.renderSectionsList()
      }
      .width('100%')
      .height('100%')
      .backgroundColor(this.palette.bg)

      if (this.showViewMenu) {
        this.renderViewOptionsModal()
      }

      if (this.actionMenuRow !== null) {
        this.renderRowActionModal()
      }

      if (this.renameRow !== null) {
        this.renderRenameModal()
      }

      if (this.archiveDialog !== null) {
        this.renderArchiveConfirmModal()
      }

      if (this.deleteConfirmRow !== null) {
        this.renderDeleteConfirmModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderSheetGrabber() {
    Row()
      .width(36)
      .height(4)
      .borderRadius(2)
      .backgroundColor(this.palette.fill3)
      .margin({ bottom: 4 })
  }

  @Builder
  renderTopBar() {
    Column({ space: 4 }) {
      Row({ space: 8 }) {
        if (this.isPushed || AppStore.instance.routeStack.length > 0) {
          Row() {
            HermeshSymbol({
              name: 'chevron.left',
              sizeVp: 18,
              color: this.palette.ink,
              strokeWidth: 2.0,
            })
          }
          .width(36)
          .height(36)
          .borderRadius(18)
          .backgroundColor(this.palette.surface)
          .border({ width: 0.5, color: this.palette.border })
          .justifyContent(FlexAlign.Center)
          .accessibilityDescription(L('Back'))
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.popRoute();
          })
        } else if (this.shouldShowDrawerButton()) {
          Row() {
            HermeshSymbol({
              name: 'sidebar.left',
              sizeVp: 18,
              color: this.palette.ink,
              strokeWidth: 1.85,
            })
          }
          .width(36)
          .height(36)
          .borderRadius(18)
          .backgroundColor(this.palette.surface)
          .border({ width: 0.5, color: this.palette.border })
          .justifyContent(FlexAlign.Center)
          .accessibilityDescription(L('Menu'))
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.setDrawerOpen(true);
          })
        }

        Text(L('Sessions'))
          .fontSize(26)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)

        // Search button
        Row() {
          HermeshSymbol({
            name: 'magnifyingglass',
            sizeVp: 17,
            color: this.palette.ink,
            strokeWidth: 1.85,
          })
        }
        .width(36)
        .height(36)
        .borderRadius(18)
        .backgroundColor(this.palette.surface)
        .border({ width: 0.5, color: this.palette.border })
        .justifyContent(FlexAlign.Center)
        .accessibilityDescription(L('Search'))
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.openSheet(createSheetEntry('Search'));
        })

        // View / Grouping Options button
        Row() {
          HermeshSymbol({
            name: 'arrow.up.arrow.down',
            sizeVp: 16,
            color: this.palette.ink,
            strokeWidth: 1.85,
          })
        }
        .width(36)
        .height(36)
        .borderRadius(18)
        .backgroundColor(this.showViewMenu ? this.palette.surfaceElevated : this.palette.surface)
        .border({ width: 0.5, color: this.palette.border })
        .justifyContent(FlexAlign.Center)
        .accessibilityDescription(L('View Options'))
        .onClick(() => {
          triggerLightHaptic();
          this.showViewMenu = !this.showViewMenu;
        })
      }
      .width('100%')

      if (this.syncText.length > 0) {
        Row({ space: 6 }) {
          if (this.syncOffline || !this.world.status.relayConnected) {
            HermeshSymbol({
              name: 'wifi.slash',
              sizeVp: 13.5,
              color: this.palette.indicatorOrange,
              strokeWidth: 1.9,
            })
          } else {
            MovingMarkView({
              sizeVp: 13,
              motion: 'seq',
              isDark: this.palette.isDark,
              mono: true,
              monoHex: this.palette.inkSecondary,
            })
          }

          Text(this.syncSubtitleDisplay())
            .fontSize(12.5)
            .fontColor(this.syncOffline || !this.world.status.relayConnected ? this.palette.indicatorOrange : this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })

          HermeshSymbol({
            name: 'chevron.right',
            sizeVp: 11,
            color: this.palette.inkTertiary,
            strokeWidth: 2.0,
          })
        }
        .padding({ top: 2, bottom: 2 })
        .onClick(() => {
          this.openNetworkDiagnostics();
        })
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding({ left: 16, right: 16, top: 10, bottom: 8 })
  }

  @Builder
  renderUnreachableBanner() {
    if (this.world.unreachableBanner !== null) {
      Row({ space: 8 }) {
        HermeshSymbol({
          name: 'wifi.slash',
          sizeVp: 14,
          color: this.palette.warning,
          strokeWidth: 1.9,
        })

        Column({ space: 2 }) {
          Text(this.world.unreachableBanner.headline)
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.warning)
          if (this.world.unreachableBanner.detail.length > 0) {
            Text(this.world.unreachableBanner.detail)
              .fontSize(11.5)
              .fontColor(this.palette.inkSecondary)
          }
        }
        .alignItems(HorizontalAlign.Start)
        .layoutWeight(1)

        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 13,
          color: this.palette.warning,
          strokeWidth: 2.0,
        })
      }
      .width('92%')
      .padding({ left: 12, right: 12, top: 8, bottom: 8 })
      .margin({ bottom: 6 })
      .backgroundColor(this.palette.warningSoft)
      .borderRadius(12)
      .border({ width: 0.5, color: this.palette.warning })
      .onClick(() => {
        this.openUnreachableBannerDiagnostics();
      })
    }
  }

  @Builder
  renderEnvironmentFilterStrip() {
    Column({ space: 6 }) {
      Row() {
        Text(L('Environments'))
          .fontSize(12)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkTertiary)
        Blank()
        Row() {
          HermeshSymbol({
            name: 'plus',
            sizeVp: 14,
            color: this.palette.inkSecondary,
            strokeWidth: 2.0,
          })
        }
        .width(32)
        .height(28)
        .justifyContent(FlexAlign.Center)
        .accessibilityDescription(L('Add Environment…'))
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.openSheet(createSheetEntry('AddMachine'));
        })
      }
      .width('100%')
      .padding({ left: 22, right: 14 })

      Scroll() {
        Row({ space: 8 }) {
          Row() {
            Text(L('All'))
              .fontSize(13)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
          }
          .height(35)
          .padding({ left: 14, right: 14 })
          .borderRadius(17.5)
          .backgroundColor(this.machineFilter.length === 0 ? this.palette.surfaceElevated : 'transparent')
          .border({
            width: 1,
            color: this.machineFilter.length === 0 ? this.palette.brandAccent : this.palette.border,
          })
          .onClick(() => {
            triggerLightHaptic();
            this.machineFilter = '';
            this.refreshSections();
          })

          ForEach(
            this.world.machines,
            (m: MachineDto) => {
              Row({ space: 7 }) {
                EnvironmentBadgeView({
                  platform: m.platform,
                  machineName: m.name,
                  online: m.online || m.local,
                  sizeVp: 19,
                  tiled: false,
                  showDot: true,
                  isDark: this.palette.isDark,
                })
                Text(m.name)
                  .fontSize(13)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(m.online || m.local || this.machineFilter === m.machineId ? this.palette.ink : this.palette.inkSecondary)
                  .maxLines(1)
                if ((m.online || m.local) && m.runningSessions > 0) {
                  Text(`· ${m.runningSessions}`)
                    .fontSize(11.5)
                    .fontFeature('"tnum" 1')
                    .fontColor(this.palette.inkSecondary)
                }
              }
              .height(35)
              .padding({ left: 12, right: 13 })
              .borderRadius(17.5)
              .backgroundColor(this.machineFilter === m.machineId ? this.palette.surfaceElevated : 'transparent')
              .border({
                width: 1,
                color: this.machineFilter === m.machineId ? this.palette.brandAccent : this.palette.border,
              })
              .onClick(() => {
                triggerLightHaptic();
                this.machineFilter = this.machineFilter === m.machineId ? '' : m.machineId;
                this.refreshSections();
              })
            },
            (m: MachineDto) =>
              `hub-env-${m.machineId}-${m.online}-${m.paused}-${m.runningSessions}-${this.machineFilter === m.machineId}`
          )
        }
        .padding({ left: 20, right: 20, bottom: 6 })
      }
      .scrollable(ScrollDirection.Horizontal)
      .scrollBar(BarState.Off)
      .width('100%')
    }
    .width('100%')
  }

  @Builder
  renderSelectedMachineOfflineBanner() {
    if (this.selectedOfflineMachine() !== null) {
      Row({ space: 10 }) {
        Row() {
          HermeshSymbol({
            name: !this.selectedOfflineMachine()!.online ? 'wifi.slash' : 'arrow.clockwise',
            sizeVp: 13,
            color: !this.selectedOfflineMachine()!.online ? this.palette.inkSecondary : this.palette.indicatorOrange,
            strokeWidth: 1.9,
          })
        }
        .width(24)
        .height(24)
        .borderRadius(12)
        .backgroundColor(
          !this.selectedOfflineMachine()!.online ? this.palette.fill2 : this.palette.warningSoft
        )
        .justifyContent(FlexAlign.Center)

        Text(
          !this.selectedOfflineMachine()!.online
            ? L('Offline')
            : `${L('Not responding')} · ${L('Retrying')}`
        )
          .fontSize(12.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)

        Row({ space: 3 }) {
          Text(L('Diagnostics'))
            .fontSize(11)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
          HermeshSymbol({
            name: 'chevron.right',
            sizeVp: 9.5,
            color: this.palette.inkSecondary,
            strokeWidth: 2.1,
          })
        }
        .padding({ left: 8, right: 7, top: 4, bottom: 4 })
        .borderRadius(11)
        .backgroundColor(this.palette.surfaceElevated)
      }
      .width('90%')
      .padding({ left: 12, right: 12, top: 8, bottom: 8 })
      .margin({ bottom: 6 })
      .borderRadius(14)
      .backgroundColor(this.palette.surface)
      .border({ width: 0.5, color: this.palette.border })
      .onClick(() => {
        this.openSelectedOfflineDiagnostics();
      })
    }
  }

  @Builder
  renderSectionsList() {
    if (!this.world.loaded && this.sections.length === 0) {
      Column({ space: 10 }) {
        MovingMarkView({
          sizeVp: 28,
          motion: 'pulse',
          isDark: this.palette.isDark,
        })
        Text(L('Reading your sessions…'))
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')
      .layoutWeight(1)
      .justifyContent(FlexAlign.Center)
    } else if (this.sections.length === 0 && this.sharingOverview === null) {
      Column({ space: 10 }) {
        HermeshMarkView({
          sizeVp: 30,
          mono: true,
          monoHex: this.palette.inkTertiary,
          isDark: this.palette.isDark,
        })
        Text(L('No sessions yet'))
          .fontSize(15.5)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.inkSecondary)
        Text(L('Give Her something to do. The sessions she sends to agents show up here.'))
          .fontSize(13)
          .fontColor(this.palette.inkTertiary)
          .textAlign(TextAlign.Center)
        this.renderPaginationFooter()
      }
      .width('100%')
      .layoutWeight(1)
      .justifyContent(FlexAlign.Center)
      .padding(28)
    } else {
      List({ space: 0 }) {
        ForEach(
          this.sections,
          (sec: SessionSectionDto) => {
            ListItem() {
              this.renderSectionHeader(sec)
            }

            if (!this.isSectionCollapsed(sec.key)) {
              if (sec.rows.length === 0) {
                ListItem() {
                  Text(L('None right now'))
                    .fontSize(13)
                    .fontColor(this.palette.inkTertiary)
                    .padding({ left: 26, right: 16, top: 6, bottom: 8 })
                }
              }

              ForEach(
                sec.rows,
                (row: SessionTreeRowDto, rowIdx: number) => {
                  ListItem() {
                    Column({ space: 0 }) {
                      this.renderSessionTreeRow(sec, row, rowIdx)
                      if (this.trailingHiddenChildrenForRow(sec, rowIdx) > 0) {
                        this.renderNestedShowMore(
                          this.parentIdForTrailingShowMore(sec, rowIdx),
                          this.trailingHiddenChildrenForRow(sec, rowIdx)
                        )
                      }
                    }
                    .width('100%')
                  }
                  .swipeAction({
                    end: this.renderRowSwipeActions(row),
                  })
                },
                (row: SessionTreeRowDto, rowIdx: number) =>
                  `row-${sec.key}-${rowIdx}-${row.sessionId}-${row.title}-${row.status}-${row.unread}-${row.pinned}-${row.timeText}-${row.gitMarkKind}-${row.gitPrState}-${row.hiddenChildCount}-${row.collapsedMark}-${this.showMetadata}-${this.selectedSessionId === row.sessionId}-${this.trailingHiddenChildrenForRow(sec, rowIdx)}`
              )

              if (sec.hiddenCount > 0) {
                ListItem() {
                  this.renderSectionShowMore(sec)
                }
              }
            }
          },
          (sec: SessionSectionDto) =>
            `sec-${sec.key}-${sec.totalCount}-${sec.hiddenCount}-${sec.urgentMark}-${this.isSectionCollapsed(sec.key)}-${this.showMetadata}`
        )

        if (this.machineFilter.length === 0 && this.sharingOverview !== null) {
          ListItem() {
            this.renderSharedWithMeSection()
          }
        }

        ListItem() {
          this.renderPaginationFooter()
        }
      }
      .width('100%')
      .layoutWeight(1)
      .padding({ bottom: 20 })
    }
  }

  @Builder
  renderSectionHeader(sec: SessionSectionDto) {
    Row({ space: 4 }) {
      Row({ space: 5 }) {
        Text(sec.title)
          .fontSize(12)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkTertiary)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })

        HermeshSymbol({
          name: this.isSectionCollapsed(sec.key) ? 'chevron.right' : 'chevron.down',
          sizeVp: 11,
          color: this.palette.inkTertiary,
          strokeWidth: 2.0,
        })

        if (this.isSectionCollapsed(sec.key) && sec.urgentMark.length > 0) {
          Blank()
          if (sec.urgentMark === 'running') {
            RunningWaveDotsView({
              widthVp: 15,
              heightVp: 11,
              dotSizeVp: 3.3,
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
      .padding({ left: 26, right: sec.canStartScoped ? 6 : 22, top: 12, bottom: 5 })
      .onClick(() => {
        this.toggleSectionCollapsed(sec.key);
      })

      if (sec.canStartScoped) {
        Row() {
          HermeshSymbol({
            name: 'plus',
            sizeVp: 14,
            color: this.palette.inkSecondary,
            strokeWidth: 2.0,
          })
        }
        .width(36)
        .height(30)
        .justifyContent(FlexAlign.Center)
        .margin({ top: 7, right: 10 })
        .accessibilityDescription(L('New Session'))
        .onClick(() => {
          this.openScopedNewSession(sec);
        })
      }
    }
    .width('100%')
  }

  @Builder
  renderRowStatusMark(row: SessionTreeRowDto) {
    if (this.checkingArchiveId === row.sessionId) {
      LoadingProgress()
        .width(14)
        .height(14)
        .color(this.palette.inkSecondary)
    } else if (row.collapsedMark.length > 0) {
      Row()
        .width(9)
        .height(9)
        .borderRadius(4.5)
        .backgroundColor(this.urgentDotColor(row.collapsedMark))
    } else if (row.status === 'waiting' || row.needsAttention) {
      Row()
        .width(9)
        .height(9)
        .borderRadius(4.5)
        .backgroundColor(this.palette.indicatorOrange)
    } else if (row.isFailed || row.status === 'failed') {
      Row()
        .width(9)
        .height(9)
        .borderRadius(4.5)
        .backgroundColor(this.palette.danger)
    } else if (this.isRowRunning(row)) {
      RunningWaveDotsView({
        widthVp: row.indentLevel > 0 ? 15 : 18,
        heightVp: 12,
        dotSizeVp: row.indentLevel > 0 ? 3.3 : 3.8,
        color: this.palette.brandAccent,
      })
    } else if (row.unread) {
      Row()
        .width(9)
        .height(9)
        .borderRadius(4.5)
        .backgroundColor(this.palette.brandAccent)
    } else if (row.gitMarkKind.length > 0) {
      SharedGitDeliveryGlyphView({
        state: gitGlyphStateForMark(row.gitMarkKind, row.gitPrState),
        sizeVp: 15,
        color: gitMarkStrokeHex(row.gitMarkKind, row.gitPrState, this.palette),
        isDark: this.palette.isDark,
      })
        .opacity(row.status === 'archived' ? 0.52 : 0.78)
    }
  }

  @Builder
  renderSessionTreeRow(sec: SessionSectionDto, row: SessionTreeRowDto, rowIdx: number) {
    Row({ space: 0 }) {
      Row({ space: 0 }) {
        Column({ space: 2 }) {
          // Line 1: (HerSmallCatView in 1-line mode), title (regular weight; unread dot signals unread), proposals pill, status/git mark
          Row({ space: 8 }) {
            if (row.isHer && !this.showMetadata) {
              HerSmallCatView({
                sizeVp: row.indentLevel > 0 ? 17 : 19,
                strokeHex: this.palette.inkSecondary,
              })
            }

            Text(row.title)
              .fontSize(row.indentLevel > 0 ? 14 : 15.5)
              .fontWeight(FontWeight.Regular)
              .fontColor(row.status === 'archived' ? this.palette.inkSecondary : this.palette.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)

            if (row.pendingProposals > 0) {
              Text(`${row.pendingProposals}`)
                .fontSize(11)
                .fontWeight(FontWeight.Bold)
                .fontFeature('"tnum" 1')
                .fontColor(this.palette.indicatorOrange)
                .backgroundColor(this.palette.warningSoft)
                .borderRadius(10)
                .padding({ left: 7, right: 7, top: 2, bottom: 2 })
            }

            this.renderRowStatusMark(row)
          }
          .width('100%')

          // Line 2 (shown when Metadata is enabled): (HerSmallCatView on Her rows) + subtitle + time
          if (this.showMetadata) {
            Row({ space: 8 }) {
              Row({ space: 5 }) {
                if (row.isHer) {
                  HerSmallCatView({
                    sizeVp: 14,
                    strokeHex: this.palette.inkSecondary,
                  })
                }
                Text(row.subtitle)
                  .fontSize(12.5)
                  .fontColor(row.isFailed ? this.palette.danger : this.palette.inkSecondary)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .layoutWeight(1)
              }
              .layoutWeight(1)

              Text(row.timeText)
                .fontSize(12)
                .fontFeature('"tnum" 1')
                .fontColor(this.palette.inkSecondary)
            }
            .width('100%')
          }
        }
        .layoutWeight(1)
        .padding({
          left: row.indentLevel > 0 ? 12 : 16,
          right: row.indentLevel === 0 && row.childCount > 0 ? 4 : 16,
          top: this.showMetadata ? (row.indentLevel > 0 ? 6 : 8) : (row.indentLevel > 0 ? 8 : 11),
          bottom: this.showMetadata ? (row.indentLevel > 0 ? 6 : 8) : (row.indentLevel > 0 ? 8 : 11),
        })
        .onClick(() => {
          this.handleRowTap(row);
        })
        .gesture(
          LongPressGesture().onAction(() => {
            triggerLightHaptic();
            this.actionMenuRow = row;
          })
        )

        if (row.indentLevel === 0 && row.childCount > 0) {
          Row() {
            HermeshSymbol({
              name: this.isParentCollapsed(row.sessionId) ? 'chevron.right' : 'chevron.down',
              sizeVp: 12,
              color: this.palette.inkSecondary,
              strokeWidth: 2.0,
            })
          }
          .width(34)
          .height(this.showMetadata ? 38 : 42)
          .justifyContent(FlexAlign.Center)
          .onClick(() => {
            this.toggleParentTwist(row.sessionId);
          })
        }
      }
      .layoutWeight(1)
      .borderRadius(row.indentLevel > 0 ? 18 : 22)
      .backgroundColor(this.selectedSessionId === row.sessionId ? this.palette.surfaceElevated : 'transparent')
      .margin({ left: row.indentLevel > 0 ? 8 : 0 })
    }
    .width('100%')
    .border({
      width: { left: row.indentLevel > 0 ? 1.5 : 0 },
      color: this.palette.separator,
    })
    .margin({
      top: this.isFirstChildInSection(sec, rowIdx) ? 4 : 0,
      bottom:
        this.isLastChildInSection(sec, rowIdx) && this.trailingHiddenChildrenForRow(sec, rowIdx) === 0
          ? 4
          : 0,
    })
    .padding({
      left: row.indentLevel > 0 ? 28 : 10,
      right: 10,
    })
  }

  @Builder
  renderSharedWithMeSection() {
    if (this.sharingOverview !== null) {
      Column({ space: 2 }) {
        Text(L('Shared with Me'))
          .fontSize(12)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkTertiary)
          .padding({ left: 26, right: 16, top: 14, bottom: 4 })

        ForEach(
          this.sharingOverview.sharedWithMe,
          (item: SharedWithMeItemDto) => {
            Column({ space: 2 }) {
              Text(item.title.length > 0 ? item.title : L('%@’s session', item.sharerName))
                .fontSize(15)
                .fontWeight(FontWeight.Regular)
                .fontColor(this.palette.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .width('100%')

              if (this.showMetadata) {
                Text(item.online ? item.sharerName : `${item.sharerName} · ${L('Offline')}`)
                  .fontSize(12.5)
                  .fontColor(this.palette.inkSecondary)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .width('100%')
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
            .padding({ left: 16, right: 16, top: 8, bottom: 8 })
            .borderRadius(22)
            .backgroundColor(this.selectedSessionId === item.sessionId ? this.palette.surfaceElevated : 'transparent')
            .onClick(() => {
              triggerLightHaptic();
              AppStore.instance.openSessionById(item.sessionId, item.machineId, false);
            })
          },
          (item: SharedWithMeItemDto) =>
            `hub-shared-${item.shareId}-${item.online}-${this.showMetadata}-${this.selectedSessionId === item.sessionId}`
        )

        ForEach(
          this.sharingOverview.pendingAccepted,
          (pend: PendingAcceptedShareDto) => {
            Column({ space: 2 }) {
              Text(L('%@’s session', pend.sharerName))
                .fontSize(15)
                .fontColor(this.palette.inkSecondary)
                .maxLines(1)
                .width('100%')
              if (this.showMetadata) {
                Text(L('Waiting for %@ to confirm', pend.sharerName))
                  .fontSize(12.5)
                  .fontColor(this.palette.inkTertiary)
                  .maxLines(1)
                  .width('100%')
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
            .padding({ left: 16, right: 16, top: 8, bottom: 8 })
          },
          (pend: PendingAcceptedShareDto) => `hub-pend-share-${pend.offerId}-${this.showMetadata}`
        )
      }
      .width('100%')
      .padding({ left: 10, right: 10 })
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder
  renderRowSwipeActions(row: SessionTreeRowDto) {
    Row({ space: 6 }) {
      if (row.status !== 'archived' && row.indentLevel === 0) {
        Button(row.pinned ? L('Unpin') : L('Pin'))
          .height(36)
          .fontSize(12)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(8)
          .onClick(() => {
            this.toggleRowPin(row);
          })
      }

      Button(L('Rename'))
        .height(36)
        .fontSize(12)
        .backgroundColor(this.palette.surfaceElevated)
        .fontColor(this.palette.ink)
        .borderRadius(8)
        .onClick(() => {
          triggerLightHaptic();
          this.openRenameModal(row);
        })

      if (row.status === 'archived' || row.isArchivable) {
        Button(row.status === 'archived' ? L('Unarchive') : L('Archive'))
          .height(36)
          .fontSize(12)
          .backgroundColor(this.palette.warningSoft)
          .fontColor(this.palette.warning)
          .borderRadius(8)
          .onClick(() => {
            this.handleArchiveRequest(row);
          })
      }

      Button(L('Delete'))
        .height(36)
        .fontSize(12)
        .backgroundColor(this.palette.dangerSoft)
        .fontColor(this.palette.danger)
        .borderRadius(8)
        .onClick(() => {
          triggerLightHaptic();
          this.deleteConfirmRow = row;
        })
    }
    .padding({ left: 8, right: 4 })
  }

  @Builder
  renderNestedShowMore(parentId: string, hiddenCount: number) {
    Row({ space: 0 }) {
      Row() {
        Text(L('Show more (%lld)', hiddenCount))
          .fontSize(12.5)
          .fontFeature('"tnum" 1')
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 20, right: 16, top: 6, bottom: 6 })
          .onClick(() => {
            this.expandParentChildren(parentId);
          })
      }
      .layoutWeight(1)
      .border({ width: { left: 1.5 }, color: this.palette.separator })
    }
    .width('100%')
    .margin({ bottom: 4 })
    .padding({ left: 28, right: 10 })
  }

  @Builder
  renderSectionShowMore(sec: SessionSectionDto) {
    Row() {
      Text(L('Show more (%lld)', sec.hiddenCount))
        .fontSize(12.5)
        .fontFeature('"tnum" 1')
        .fontColor(this.palette.inkSecondary)
    }
    .width('100%')
    .padding({ left: 26, right: 16, top: 8, bottom: 8 })
    .onClick(() => {
      this.expandSectionMore(sec.key);
    })
  }

  @Builder
  renderPaginationFooter() {
    Column({ space: 10 }) {
      if (this.world.hasMoreSessions) {
        if (this.loadingOlder) {
          Row({ space: 8 }) {
            LoadingProgress()
              .width(16)
              .height(16)
              .color(this.palette.inkSecondary)
            Text(L('Loading earlier sessions…'))
              .fontSize(12.5)
              .fontColor(this.palette.inkSecondary)
          }
        } else {
          Text(L('Load earlier tasks'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .padding({ top: 4, bottom: 4 })
            .onClick(() => {
              this.handleLoadOlder();
            })
        }
      }

      Row({ space: 4 }) {
        if (!this.world.hasMoreSessions) {
          Text(L('No earlier sessions ·'))
            .fontSize(12.5)
            .fontColor(this.palette.inkSecondary)
        }
        Text(this.showArchived ? L('Hide Archived') : L('Show Archived'))
          .fontSize(12.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.brandAccent)
          .onClick(() => {
            triggerLightHaptic();
            this.toggleShowArchived();
          })
      }
    }
    .width('100%')
    .padding({ top: 14, bottom: 16 })
    .alignItems(HorizontalAlign.Center)
  }

  @Builder
  renderViewOptionsModal() {
    Column() {
      Column({ space: 12 }) {
        this.renderSheetGrabber()

        Row() {
          Text(L('View Options'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Blank()
          Row() {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 13,
              color: this.palette.inkSecondary,
              strokeWidth: 2.1,
            })
          }
          .width(30)
          .height(30)
          .borderRadius(15)
          .backgroundColor(this.palette.fill2)
          .justifyContent(FlexAlign.Center)
          .accessibilityDescription(L('Close'))
          .onClick(() => {
            triggerLightHaptic();
            this.showViewMenu = false;
          })
        }
        .width('100%')
        .padding({ left: 4, right: 2 })

        Scroll() {
          Column({ space: 16 }) {
            // Group options inset card
            Column({ space: 6 }) {
              Text(L('Group'))
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 12 })

              Column({ space: 0 }) {
                ForEach(
                  GROUP_OPTIONS,
                  (opt: GroupOptionSpec, idx: number) => {
                    if (idx > 0) {
                      Row()
                        .width('100%')
                        .height(0.5)
                        .backgroundColor(this.palette.separator)
                        .margin({ left: 14 })
                    }
                    Row() {
                      Text(L(opt.labelKey))
                        .fontSize(14.5)
                        .fontColor(this.palette.ink)
                      Blank()
                      if (this.grouping === opt.id) {
                        HermeshSymbol({
                          name: 'checkmark',
                          sizeVp: 14,
                          color: this.palette.brandAccent,
                          strokeWidth: 2.2,
                        })
                      }
                    }
                    .width('100%')
                    .padding({ left: 14, right: 14, top: 11, bottom: 11 })
                    .onClick(() => {
                      triggerLightHaptic();
                      this.setGrouping(opt.id);
                    })
                  },
                  (opt: GroupOptionSpec, idx: number) => `grp-${idx}-${opt.id}-${this.grouping}`
                )
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(16)
              .border({ width: 0.5, color: this.palette.borderSubtle })
              .clip(true)
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)

            // Sort & Order inset card
            Column({ space: 6 }) {
              Text(L('Sort'))
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 12 })

              Column({ space: 0 }) {
                ForEach(
                  SORT_OPTIONS,
                  (opt: SortOptionSpec, idx: number) => {
                    if (idx > 0) {
                      Row()
                        .width('100%')
                        .height(0.5)
                        .backgroundColor(this.palette.separator)
                        .margin({ left: 14 })
                    }
                    Row() {
                      Text(this.sortLabel(opt.id))
                        .fontSize(14.5)
                        .fontColor(this.palette.ink)
                        .layoutWeight(1)
                      if (this.sort === opt.id) {
                        HermeshSymbol({
                          name: 'checkmark',
                          sizeVp: 14,
                          color: this.palette.brandAccent,
                          strokeWidth: 2.2,
                        })
                      }
                    }
                    .width('100%')
                    .padding({ left: 14, right: 14, top: 11, bottom: 11 })
                    .onClick(() => {
                      triggerLightHaptic();
                      this.setSort(opt.id);
                    })
                  },
                  (opt: SortOptionSpec, idx: number) => `srt-${idx}-${opt.id}-${this.sort}-${this.grouping}`
                )

                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)

                Row() {
                  Text(L('Newest First'))
                    .fontSize(14.5)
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
                .padding({ left: 14, right: 14, top: 11, bottom: 11 })
                .onClick(() => {
                  triggerLightHaptic();
                  this.setNewestFirst(true);
                })

                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ left: 14 })

                Row() {
                  Text(L('Oldest First'))
                    .fontSize(14.5)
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
                .padding({ left: 14, right: 14, top: 11, bottom: 11 })
                .onClick(() => {
                  triggerLightHaptic();
                  this.setNewestFirst(false);
                })
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(16)
              .border({ width: 0.5, color: this.palette.borderSubtle })
              .clip(true)
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)

            // Show toggles inset card
            Column({ space: 6 }) {
              Text(L('Show'))
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 12 })

              Column({ space: 0 }) {
                Row() {
                  Text(L('Metadata'))
                    .fontSize(14.5)
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)
                  Toggle({ type: ToggleType.Switch, isOn: this.showMetadata })
                    .selectedColor(this.palette.brandAccent)
                    .onChange((isOn: boolean) => {
                      this.setShowMetadata(isOn);
                    })
                }
                .width('100%')
                .padding({ left: 14, right: 14, top: 8, bottom: 8 })

                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ left: 14 })

                Row() {
                  Text(L('Nest subtasks'))
                    .fontSize(14.5)
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)
                  Toggle({ type: ToggleType.Switch, isOn: this.nest })
                    .selectedColor(this.palette.brandAccent)
                    .onChange((isOn: boolean) => {
                      this.setNest(isOn);
                    })
                }
                .width('100%')
                .padding({ left: 14, right: 14, top: 8, bottom: 8 })
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(16)
              .border({ width: 0.5, color: this.palette.borderSubtle })
              .clip(true)
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }
          .width('100%')
          .padding({ bottom: 6 })
        }
        .width('100%')
        .constraintSize({ maxHeight: 500 })
        .scrollBar(BarState.Off)
        .align(Alignment.Top)
      }
      .width('100%')
      .constraintSize({ maxWidth: 540 })
      .padding({ left: 16, right: 16, top: 10, bottom: 24 })
      .backgroundColor(this.palette.bg)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5, left: 0.5, right: 0.5 }, color: this.palette.border })
      .shadow({ radius: 28, color: '#33000000', offsetX: 0, offsetY: -6 })
      .onClick(() => {})
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#52000000')
    .justifyContent(FlexAlign.End)
    .onClick(() => {
      this.showViewMenu = false;
    })
  }

  @Builder
  renderRowActionModal() {
    if (this.actionMenuRow !== null) {
      Column() {
        Column({ space: 12 }) {
          this.renderSheetGrabber()

          // Rich Session & Git/PR Delivery Preview Header Card (matching iOS SessionGitPreviewCard)
          Column({ space: 10 }) {
            Row({ space: 10 }) {
              Column() {
                AgentLogoView({
                  agentId: this.actionMenuRow.isHer ? 'her' : this.actionMenuRow.agent,
                  sizeVp: 24,
                  isDark: this.palette.isDark,
                  running: this.isRowRunning(this.actionMenuRow),
                })
              }
              .padding({ top: 1 })

              Column({ space: 3 }) {
                Text(this.actionMenuRow.title)
                  .fontSize(15)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
                  .maxLines(3)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .width('100%')

                Text(
                  this.actionMenuRow.timeText.length > 0
                    ? `${this.actionMenuRow.subtitle} · ${this.actionMenuRow.timeText}`
                    : this.actionMenuRow.subtitle
                )
                  .fontSize(12)
                  .fontFeature('"tnum" 1')
                  .fontColor(this.palette.inkSecondary)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .width('100%')
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Row() {
                HermeshSymbol({
                  name: 'xmark',
                  sizeVp: 13,
                  color: this.palette.inkSecondary,
                  strokeWidth: 2.1,
                })
              }
              .width(30)
              .height(30)
              .borderRadius(15)
              .backgroundColor(this.palette.fill2)
              .justifyContent(FlexAlign.Center)
              .accessibilityDescription(L('Close'))
              .onClick(() => {
                triggerLightHaptic();
                this.actionMenuRow = null;
              })
            }
            .width('100%')
            .alignItems(VerticalAlign.Top)

            if (this.hasRowGitPreview(this.actionMenuRow)) {
              Column({ space: 7 }) {
                Row({ space: 6 }) {
                  SharedGitDeliveryGlyphView({
                    state: this.rowGitGlyphState(this.actionMenuRow),
                    sizeVp: 14,
                    color: this.rowGitTone(this.actionMenuRow),
                    isDark: this.palette.isDark,
                  })

                  Text(this.rowGitHeadline(this.actionMenuRow))
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.rowGitTone(this.actionMenuRow))
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                    .layoutWeight(1)

                  if (this.actionMenuRow.gitPrUrl.length > 0) {
                    Row() {
                      HermeshSymbol({
                        name: 'arrow.up.right',
                        sizeVp: 12,
                        color: this.rowGitTone(this.actionMenuRow),
                        strokeWidth: 2.0,
                      })
                    }
                    .width(24)
                    .height(22)
                    .justifyContent(FlexAlign.Center)
                    .onClick(() => {
                      this.openActionRowPrUrl();
                    })
                  }

                  if (this.actionMenuRow.insertions > 0 || this.actionMenuRow.deletions > 0) {
                    Row({ space: 4 }) {
                      Text(`+${this.actionMenuRow.insertions}`)
                        .fontSize(11.5)
                        .fontWeight(FontWeight.Medium)
                        .fontFeature('"tnum" 1')
                        .fontColor(this.palette.gitAdd)
                      Text(`−${this.actionMenuRow.deletions}`)
                        .fontSize(11.5)
                        .fontWeight(FontWeight.Medium)
                        .fontFeature('"tnum" 1')
                        .fontColor(this.palette.gitDel)

                      if (this.actionMenuRow.diffBlocks.length > 0) {
                        Row({ space: 1.5 }) {
                          ForEach(
                            this.actionMenuRow.diffBlocks,
                            (blk: string, bIdx: number) => {
                              Row()
                                .width(6)
                                .height(6)
                                .borderRadius(1.5)
                                .backgroundColor(this.diffBlockColor(blk))
                            },
                            (blk: string, bIdx: number) => `db-${bIdx}-${blk}`
                          )
                        }
                        .padding({ left: 1 })
                      }
                    }
                  }
                }
                .width('100%')

                if (this.actionMenuRow.branch.length > 0) {
                  Row({ space: 6 }) {
                    HermeshSymbol({
                      name: 'git.branch',
                      sizeVp: 12.5,
                      color: this.palette.inkTertiary,
                      strokeWidth: 1.8,
                    })

                    Text(this.actionMenuRow.branch)
                      .fontFamily('monospace')
                      .fontSize(11.5)
                      .fontColor(this.palette.ink)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .backgroundColor(this.palette.fill2)
                      .borderRadius(5)
                      .padding({ left: 6, right: 6, top: 2, bottom: 2 })
                      .constraintSize({ maxWidth: '78%' })

                    Blank()

                    Row() {
                      HermeshSymbol({
                        name: 'doc.on.doc',
                        sizeVp: 12.5,
                        color: this.palette.inkSecondary,
                        strokeWidth: 1.8,
                      })
                    }
                    .width(26)
                    .height(24)
                    .borderRadius(7)
                    .backgroundColor(this.palette.fill)
                    .justifyContent(FlexAlign.Center)
                    .accessibilityDescription(L('Copy'))
                    .onClick(() => {
                      this.copyActionRowBranch();
                    })
                  }
                  .width('100%')
                }
              }
              .width('100%')
              .padding({ left: 10, right: 10, top: 9, bottom: 9 })
              .borderRadius(11)
              .backgroundColor(this.rowGitBoxBg(this.actionMenuRow))
              .border({ width: 0.5, color: this.rowGitBoxBorder(this.actionMenuRow) })
            }
          }
          .width('100%')
          .padding(14)
          .backgroundColor(this.palette.surface)
          .borderRadius(16)
          .border({ width: 0.5, color: this.palette.borderSubtle })

          // Grouped primary actions card
          Column({ space: 0 }) {
            ForEach(
              this.rowPrimaryActionSpecs(this.actionMenuRow),
              (spec: RowActionItemSpec, idx: number) => {
                if (idx > 0) {
                  Row()
                    .width('100%')
                    .height(0.5)
                    .backgroundColor(this.palette.separator)
                    .margin({ left: 42 })
                }
                Row({ space: 12 }) {
                  HermeshSymbol({
                    name: spec.icon,
                    sizeVp: 17,
                    color: this.palette.ink,
                    strokeWidth: 1.85,
                  })
                  Text(spec.label)
                    .fontSize(15)
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)
                }
                .width('100%')
                .padding({ left: 14, right: 14, top: 12, bottom: 12 })
                .onClick(() => {
                  this.handleRowActionSpecTap(spec.id);
                })
              },
              (spec: RowActionItemSpec, idx: number) => `act-${idx}-${spec.id}-${spec.label}`
            )
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(16)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .clip(true)

          // Destructive Delete card
          Row({ space: 12 }) {
            HermeshSymbol({
              name: 'trash',
              sizeVp: 17,
              color: this.palette.danger,
              strokeWidth: 1.85,
            })
            Text(L('Delete…'))
              .fontSize(15)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.danger)
              .layoutWeight(1)
          }
          .width('100%')
          .padding({ left: 14, right: 14, top: 12, bottom: 12 })
          .backgroundColor(this.palette.surface)
          .borderRadius(16)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .onClick(() => {
            this.handleRowActionSpecTap('delete');
          })
        }
        .width('100%')
        .constraintSize({ maxWidth: 540 })
        .padding({ left: 16, right: 16, top: 10, bottom: 24 })
        .backgroundColor(this.palette.bg)
        .borderRadius({ topLeft: 26, topRight: 26 })
        .border({ width: { top: 0.5, left: 0.5, right: 0.5 }, color: this.palette.border })
        .shadow({ radius: 28, color: '#33000000', offsetX: 0, offsetY: -6 })
        .onClick(() => {})
      }
      .width('100%')
      .height('100%')
      .backgroundColor('#52000000')
      .justifyContent(FlexAlign.End)
      .onClick(() => {
        this.actionMenuRow = null;
      })
    }
  }

  @Builder
  renderRenameModal() {
    if (this.renameRow !== null) {
      Column() {
        Column({ space: 14 }) {
          this.renderSheetGrabber()

          Row() {
            Text(L('Rename Session'))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            Blank()
            Row() {
              HermeshSymbol({
                name: 'xmark',
                sizeVp: 13,
                color: this.palette.inkSecondary,
                strokeWidth: 2.1,
              })
            }
            .width(30)
            .height(30)
            .borderRadius(15)
            .backgroundColor(this.palette.fill2)
            .justifyContent(FlexAlign.Center)
            .onClick(() => {
              this.renameRow = null;
            })
          }
          .width('100%')

          TextInput({ text: this.renameTitle, placeholder: L('Session title') })
            .defaultFocus(true)
            .width('100%')
            .height(44)
            .fontSize(15)
            .fontColor(this.palette.ink)
            .backgroundColor(this.palette.surface)
            .borderRadius(12)
            .border({ width: 0.5, color: this.palette.border })
            .onChange((v: string) => {
              this.renameTitle = v;
            })
            .onSubmit(() => {
              this.submitRenameSession();
            })

          Row({ space: 10 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(42)
              .fontSize(14)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(21)
              .onClick(() => {
                this.renameRow = null;
              })

            Button(L('Rename'))
              .layoutWeight(1)
              .height(42)
              .fontSize(14)
              .fontWeight(FontWeight.Bold)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(21)
              .opacity(this.renameTitle.trim().length > 0 ? 1.0 : 0.4)
              .enabled(this.renameTitle.trim().length > 0)
              .onClick(() => {
                this.submitRenameSession();
              })
          }
          .width('100%')
        }
        .width('100%')
        .constraintSize({ maxWidth: 540 })
        .padding({ left: 16, right: 16, top: 10, bottom: 24 })
        .backgroundColor(this.palette.bg)
        .borderRadius({ topLeft: 26, topRight: 26 })
        .border({ width: { top: 0.5, left: 0.5, right: 0.5 }, color: this.palette.border })
        .shadow({ radius: 28, color: '#33000000', offsetX: 0, offsetY: -6 })
        .onClick(() => {})
      }
      .width('100%')
      .height('100%')
      .backgroundColor('#52000000')
      .justifyContent(FlexAlign.End)
      .onClick(() => {
        this.renameRow = null;
      })
    }
  }

  @Builder
  renderArchiveConfirmModal() {
    if (this.archiveDialog !== null) {
      Column() {
        Column({ space: 14 }) {
          this.renderSheetGrabber()

          // Check childCount > 0 FIRST (matching iOS ArchiveDialogs.ask)
          if (Math.max(this.archiveDialog.row.childCount, this.archiveDialog.check.childCount) > 0) {
            Row() {
              Text(
                this.archiveChildDialogTitle(
                  this.archiveDialog.row,
                  Math.max(this.archiveDialog.row.childCount, this.archiveDialog.check.childCount)
                )
              )
                .fontSize(17)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
                .layoutWeight(1)

              Row() {
                HermeshSymbol({
                  name: 'xmark',
                  sizeVp: 13,
                  color: this.palette.inkSecondary,
                  strokeWidth: 2.1,
                })
              }
              .width(30)
              .height(30)
              .borderRadius(15)
              .backgroundColor(this.palette.fill2)
              .justifyContent(FlexAlign.Center)
              .onClick(() => {
                this.archiveDialog = null;
              })
            }
            .width('100%')

            Text(
              this.archiveChildDialogBody(
                Math.max(this.archiveDialog.row.childCount, this.archiveDialog.check.childCount),
                this.archiveDialog.check.uncommittedFiles
              )
            )
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .width('100%')

            Button(L('Archive All'))
              .width('100%')
              .height(44)
              .fontSize(14.5)
              .fontWeight(FontWeight.Bold)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(22)
              .onClick(() => {
                this.confirmArchiveFromModal(false);
              })
          } else if (this.archiveDialog.check.localFiles.length > 0) {
            Row() {
              Text(L('Archive “%@”?', this.archiveDialog.row.title))
                .fontSize(17)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
                .layoutWeight(1)

              Row() {
                HermeshSymbol({
                  name: 'xmark',
                  sizeVp: 13,
                  color: this.palette.inkSecondary,
                  strokeWidth: 2.1,
                })
              }
              .width(30)
              .height(30)
              .borderRadius(15)
              .backgroundColor(this.palette.fill2)
              .justifyContent(FlexAlign.Center)
              .onClick(() => {
                this.archiveDialog = null;
              })
            }
            .width('100%')

            if (this.archiveDialog.check.uncommittedFiles > 0) {
              Text(
                L(
                  '%lld files are not committed. Archiving saves these changes; unarchive to restore them.',
                  this.archiveDialog.check.uncommittedFiles
                )
              )
                .fontSize(13)
                .fontColor(this.palette.inkSecondary)
                .width('100%')
            }

            Column({ space: 0 }) {
              Column({ space: 6 }) {
                Text(L('%lld items may not be temporary', this.archiveDialog.check.localFiles.length))
                  .fontSize(13.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
                  .width('100%')

                if (this.visibleLocalFiles(this.archiveDialog).length > 6) {
                  Scroll() {
                    Column({ space: 4 }) {
                      ForEach(
                        this.visibleLocalFiles(this.archiveDialog),
                        (filePath: string, fIdx: number) => {
                          Text(filePath)
                            .fontFamily('monospace')
                            .fontSize(11.5)
                            .fontColor(this.palette.inkSecondary)
                            .maxLines(1)
                            .textOverflow({ overflow: TextOverflow.Ellipsis })
                            .width('100%')
                        },
                        (filePath: string, fIdx: number) => `lf-scr-${fIdx}-${filePath}`
                      )
                    }
                    .width('100%')
                  }
                  .width('100%')
                  .constraintSize({ maxHeight: 150 })
                  .align(Alignment.Top)
                } else {
                  Column({ space: 4 }) {
                    ForEach(
                      this.visibleLocalFiles(this.archiveDialog),
                      (filePath: string, fIdx: number) => {
                        Text(filePath)
                          .fontFamily('monospace')
                          .fontSize(11.5)
                          .fontColor(this.palette.inkSecondary)
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                          .width('100%')
                      },
                      (filePath: string, fIdx: number) => `lf-${fIdx}-${filePath}`
                    )
                  }
                  .width('100%')
                }

                if (!this.archiveDialog.showAllLocalFiles && this.archiveDialog.check.localFiles.length > 3) {
                  Text(L('%lld more items', this.archiveDialog.check.localFiles.length - 3))
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.brandAccent)
                    .padding({ top: 2 })
                    .onClick(() => {
                      this.expandArchiveDialogLocalFiles();
                    })
                }
              }
              .width('100%')
              .padding({ left: 14, right: 14, top: 12, bottom: 12 })
              .alignItems(HorizontalAlign.Start)

              Row()
                .width('100%')
                .height(0.5)
                .backgroundColor(this.palette.separator)

              Row({ space: 10 }) {
                Column({ space: 2 }) {
                  Text(L('Also delete these files'))
                    .fontSize(13.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.ink)
                  Text(L('This can’t be undone'))
                    .fontSize(11.5)
                    .fontColor(this.palette.inkSecondary)
                }
                .alignItems(HorizontalAlign.Start)
                .layoutWeight(1)

                Toggle({ type: ToggleType.Switch, isOn: this.archiveDialog.alsoDeleteFiles })
                  .selectedColor(this.palette.danger)
                  .onChange((isOn: boolean) => {
                    this.setArchiveDialogAlsoDelete(isOn);
                  })
              }
              .width('100%')
              .padding({ left: 14, right: 14, top: 10, bottom: 10 })
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.borderSubtle })

            Button(this.archiveDialog.alsoDeleteFiles ? L('Archive and Delete') : L('Archive'))
              .width('100%')
              .height(44)
              .fontSize(14.5)
              .fontWeight(FontWeight.Bold)
              .backgroundColor(this.archiveDialog.alsoDeleteFiles ? this.palette.danger : this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(22)
              .onClick(() => {
                this.confirmArchiveFromModal(true);
              })
          } else {
            Row() {
              Text(L('Archive “%@”?', this.archiveDialog.row.title))
                .fontSize(17)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
                .layoutWeight(1)

              Row() {
                HermeshSymbol({
                  name: 'xmark',
                  sizeVp: 13,
                  color: this.palette.inkSecondary,
                  strokeWidth: 2.1,
                })
              }
              .width(30)
              .height(30)
              .borderRadius(15)
              .backgroundColor(this.palette.fill2)
              .justifyContent(FlexAlign.Center)
              .onClick(() => {
                this.archiveDialog = null;
              })
            }
            .width('100%')

            Text(
              L(
                '%lld files are not committed. Archiving saves these changes; unarchive to restore them.',
                this.archiveDialog.check.uncommittedFiles
              )
            )
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .width('100%')

            Button(L('Archive'))
              .width('100%')
              .height(44)
              .fontSize(14.5)
              .fontWeight(FontWeight.Bold)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(22)
              .onClick(() => {
                this.confirmArchiveFromModal(false);
              })
          }

          Button(L('Cancel'))
            .width('100%')
            .height(42)
            .fontSize(14)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.inkSecondary)
            .borderRadius(21)
            .onClick(() => {
              this.archiveDialog = null;
            })
        }
        .width('100%')
        .constraintSize({ maxWidth: 540 })
        .padding({ left: 16, right: 16, top: 10, bottom: 24 })
        .backgroundColor(this.palette.bg)
        .borderRadius({ topLeft: 26, topRight: 26 })
        .border({ width: { top: 0.5, left: 0.5, right: 0.5 }, color: this.palette.border })
        .shadow({ radius: 28, color: '#33000000', offsetX: 0, offsetY: -6 })
        .onClick(() => {})
      }
      .width('100%')
      .height('100%')
      .backgroundColor('#52000000')
      .justifyContent(FlexAlign.End)
      .onClick(() => {
        this.archiveDialog = null;
      })
    }
  }

  @Builder
  renderDeleteConfirmModal() {
    if (this.deleteConfirmRow !== null) {
      Column() {
        Column({ space: 14 }) {
          this.renderSheetGrabber()

          Row() {
            Text(
              this.deleteConfirmRow.isChannelPlace
                ? L('Clear the conversation in “%@”?', this.deleteConfirmRow.title)
                : L('Delete “%@”?', this.deleteConfirmRow.title)
            )
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .layoutWeight(1)

            Row() {
              HermeshSymbol({
                name: 'xmark',
                sizeVp: 13,
                color: this.palette.inkSecondary,
                strokeWidth: 2.1,
              })
            }
            .width(30)
            .height(30)
            .borderRadius(15)
            .backgroundColor(this.palette.fill2)
            .justifyContent(FlexAlign.Center)
            .onClick(() => {
              this.deleteConfirmRow = null;
            })
          }
          .width('100%')

          Text(this.deleteDialogBody(this.deleteConfirmRow))
            .fontSize(13.5)
            .fontColor(this.palette.inkSecondary)
            .width('100%')

          Row({ space: 10 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(42)
              .fontSize(14)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(21)
              .onClick(() => {
                this.deleteConfirmRow = null;
              })

            Button(this.deleteConfirmRow.isChannelPlace ? L('Clear Conversation') : L('Delete'))
              .layoutWeight(1)
              .height(42)
              .fontSize(14)
              .fontWeight(FontWeight.Bold)
              .backgroundColor(this.palette.danger)
              .fontColor('#FFFFFF')
              .borderRadius(21)
              .onClick(() => {
                this.confirmDeleteFromModal();
              })
          }
          .width('100%')
        }
        .width('100%')
        .constraintSize({ maxWidth: 540 })
        .padding({ left: 16, right: 16, top: 10, bottom: 24 })
        .backgroundColor(this.palette.bg)
        .borderRadius({ topLeft: 26, topRight: 26 })
        .border({ width: { top: 0.5, left: 0.5, right: 0.5 }, color: this.palette.border })
        .shadow({ radius: 28, color: '#33000000', offsetX: 0, offsetY: -6 })
        .onClick(() => {})
      }
      .width('100%')
      .height('100%')
      .backgroundColor('#52000000')
      .justifyContent(FlexAlign.End)
      .onClick(() => {
        this.deleteConfirmRow = null;
      })
    }
  }
}

// ============================================================================
// 2. NewSessionView
// ============================================================================

@Component
export struct NewSessionView {
  @Prop @Watch('onWorldChanged') world: WorldSnapshotDto = AppStore.instance.world;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State roleIsHer: boolean = false;
  @State roleProgress: number = 0;
  @State machineId: string = '';
  @State projectId: string = '';
  @State preferredAgent: string = '';

  @State catalog: ComposerCatalogDto | null = null;
  @State loadingCatalog: boolean = false;

  @State providerId: string = '';
  @State modelSlug: string = '';
  @State reasoningOptionId: string = '';
  @State reasoningEffort: string = '';
  @State runtimeMode: string = 'auto';

  @State useWorktree: boolean = true;
  @State baseRef: string = '';
  @State fromRemote: boolean = false;
  @State selectedGroupMembers: Array<string> = [];

  @State draftText: string = '';
  @State composerFocused: boolean = false;
  @State attachments: Array<AttachmentRefDto> = [];
  @State attachmentPreviews: Array<AttachmentPreviewDto> = [];
  @State pendingUploads: Array<PendingUploadDto> = [];
  @State sending: boolean = false;
  @State showHerConsentModal: boolean = false;

  // '' | 'project' | 'environment' | 'her_environment' | 'group_repos' | 'model' | 'branch' | 'attach'
  @State activePicker: string = '';
  @State modelQuery: string = '';
  @State branchQuery: string = '';

  private unsubscribe: (() => void) | null = null;
  private lastTargetSig: string = '';
  private catalogReqSeq: number = 0;
  private savedAgentMachineId: string = '';
  private savedAgentProjectId: string = '';
  private dragStartProgress: number = 0;
  private isRoleDragging: boolean = false;

  aboutToAppear(): void {
    this.restoreNewDraft();
    this.initializeTargetFromStore();
    this.unsubscribe = AppStore.instance.subscribe(() => {
      const sig = this.computeStoreTargetSig();
      if (sig !== this.lastTargetSig) {
        this.initializeTargetFromStore();
      }
    });
  }

  aboutToDisappear(): void {
    if (this.unsubscribe !== null) {
      this.unsubscribe();
      this.unsubscribe = null;
    }
  }

  private onWorldChanged(): void {
    if (this.roleIsHer && !this.hasHer()) {
      this.roleIsHer = false;
      this.roleProgress = 0;
      this.machineId = this.resolveInitialMachineId(this.savedAgentMachineId, false);
      this.projectId = this.resolveInitialProjectId(this.machineId, this.savedAgentProjectId);
      this.loadCatalog();
    } else if (this.roleIsHer && !this.isHerReadyOnSelectedMachine() && this.hasHer()) {
      this.machineId = this.resolveInitialMachineId('', true);
      this.loadCatalog();
    }
  }

  private computeStoreTargetSig(): string {
    const s = AppStore.instance;
    return `${s.newSessionTargetMachineId}|${s.newSessionTargetProjectId}|${s.newSessionTargetAgent}|${s.newSessionRoleIsHer}`;
  }

  private restoreNewDraft(): void {
    let draft = AppStore.instance.getComposerDraft('new');
    if (draft.text.length === 0 && draft.attachments.length === 0) {
      const backup = AppStore.instance.getComposerDraft('new.backup');
      if (backup.text.length > 0 || backup.attachments.length > 0) {
        draft = backup;
        AppStore.instance.saveComposerDraft('new', backup);
        AppStore.instance.clearComposerDraft('new.backup');
      }
    }
    this.draftText = draft.text;
    this.attachments = draft.attachments;
  }

  private persistNewDraft(): void {
    const draft: ComposerDraftDto = {
      text: this.draftText,
      planMode: false,
      quotes: [],
      attachments: this.attachments,
    };
    AppStore.instance.saveComposerDraft('new', draft);
  }

  private hasHer(): boolean {
    return this.herMachines().length > 0;
  }

  private readRememberedTarget(): RememberedTargetDto | null {
    if (AppStore.instance.isDemo) {
      return null;
    }
    const rawTarget = AppStore.instance.getPref('composer.lastTarget', '');
    if (rawTarget.length === 0) return null;
    try {
      return JSON.parse(rawTarget) as RememberedTargetDto;
    } catch {
      return null;
    }
  }

  private initializeTargetFromStore(): void {
    this.lastTargetSig = this.computeStoreTargetSig();
    const s = AppStore.instance;
    const hasExplicit =
      s.newSessionTargetMachineId.length > 0 ||
      s.newSessionTargetProjectId.length > 0 ||
      s.newSessionTargetAgent.length > 0 ||
      s.newSessionRoleIsHer;

    const rememberedTarget = this.readRememberedTarget();
    const herAvailable = this.hasHer();

    if (hasExplicit) {
      const wantsHer = (s.newSessionRoleIsHer || s.newSessionTargetAgent === 'her') && herAvailable;
      this.roleIsHer = wantsHer;
      this.roleProgress = wantsHer ? 1 : 0;
      this.preferredAgent = s.newSessionTargetAgent === 'her' ? '' : s.newSessionTargetAgent;
      this.machineId = this.resolveInitialMachineId(s.newSessionTargetMachineId, wantsHer);
      this.projectId = wantsHer
        ? SCRATCH_PROJECT
        : this.resolveInitialProjectId(this.machineId, s.newSessionTargetProjectId);
    } else if (rememberedTarget !== null) {
      const wantsHer = rememberedTarget.roleIsHer === true && herAvailable;
      this.roleIsHer = wantsHer;
      this.roleProgress = wantsHer ? 1 : 0;
      this.preferredAgent = '';
      this.machineId = this.resolveInitialMachineId(rememberedTarget.machineId, wantsHer);
      this.projectId = wantsHer
        ? SCRATCH_PROJECT
        : this.resolveInitialProjectId(this.machineId, rememberedTarget.projectId);
    } else {
      this.roleIsHer = false;
      this.roleProgress = 0;
      this.preferredAgent = '';
      this.machineId = this.resolveInitialMachineId('', false);
      this.projectId = this.resolveInitialProjectId(this.machineId, '');
    }

    if (!this.roleIsHer) {
      this.savedAgentMachineId = this.machineId;
      this.savedAgentProjectId = this.projectId;
    } else {
      const fallbackAgentMid = this.resolveInitialMachineId('', false);
      this.savedAgentMachineId = fallbackAgentMid;
      this.savedAgentProjectId = this.resolveInitialProjectId(fallbackAgentMid, '');
    }

    this.loadCatalog();
  }

  private resolveInitialMachineId(askedMachineId: string, forHer: boolean): string {
    if (forHer) {
      if (askedMachineId.length > 0) {
        for (let i = 0; i < this.world.machines.length; i++) {
          const m = this.world.machines[i];
          if (m.machineId === askedMachineId && (m.herEnabled || m.herRunning)) {
            return m.machineId;
          }
        }
      }
      if (!AppStore.instance.isDemo) {
        const rememberedHerEnv = AppStore.instance.getPref('her-env', '');
        if (rememberedHerEnv.length > 0) {
          for (let i = 0; i < this.world.machines.length; i++) {
            const m = this.world.machines[i];
            if (m.machineId === rememberedHerEnv && (m.herEnabled || m.herRunning)) {
              return m.machineId;
            }
          }
        }
      }
      const liveHerMid = AppStore.instance.herState.machineId;
      if (liveHerMid.length > 0) {
        for (let i = 0; i < this.world.machines.length; i++) {
          const m = this.world.machines[i];
          if (m.machineId === liveHerMid && (m.herEnabled || m.herRunning)) {
            return m.machineId;
          }
        }
      }
      for (let i = 0; i < this.world.machines.length; i++) {
        const m = this.world.machines[i];
        if ((m.herEnabled || m.herRunning) && (m.online || m.local)) {
          return m.machineId;
        }
      }
      for (let i = 0; i < this.world.machines.length; i++) {
        const m = this.world.machines[i];
        if (m.herEnabled || m.herRunning) {
          return m.machineId;
        }
      }
      return this.world.machines.length > 0 ? this.world.machines[0].machineId : askedMachineId;
    }

    if (askedMachineId.length > 0) {
      for (let i = 0; i < this.world.machines.length; i++) {
        if (this.world.machines[i].machineId === askedMachineId) {
          return askedMachineId;
        }
      }
    }
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].online || this.world.machines[i].local) {
        return this.world.machines[i].machineId;
      }
    }
    return this.world.machines.length > 0 ? this.world.machines[0].machineId : askedMachineId;
  }

  private resolveInitialProjectId(targetMid: string, askedProjectId: string): string {
    if (askedProjectId === SCRATCH_PROJECT) {
      return SCRATCH_PROJECT;
    }
    if (askedProjectId.length > 0) {
      for (let i = 0; i < this.world.projects.length; i++) {
        const p = this.world.projects[i];
        if (p.machineId === targetMid && p.projectId === askedProjectId) {
          return askedProjectId;
        }
      }
    }
    for (let i = 0; i < this.world.projects.length; i++) {
      if (this.world.projects[i].machineId === targetMid) {
        return this.world.projects[i].projectId;
      }
    }
    return SCRATCH_PROJECT;
  }

  private readRememberedChoice(mid: string, pid: string): RememberedProjectChoiceDto | null {
    if (AppStore.instance.isDemo) return null;
    const raw = AppStore.instance.getPref(`composer.choice.${mid}.${pid}`, '');
    if (raw.length === 0) return null;
    try {
      return JSON.parse(raw) as RememberedProjectChoiceDto;
    } catch {
      return null;
    }
  }

  private saveRememberedChoice(): void {
    if (AppStore.instance.isDemo || this.machineId.length === 0) {
      return;
    }
    if (this.roleIsHer) {
      AppStore.instance.setPref('her-env', this.machineId);
      const t: RememberedTargetDto = {
        machineId: this.machineId,
        projectId: SCRATCH_PROJECT,
        roleIsHer: true,
      };
      AppStore.instance.setPref('composer.lastTarget', JSON.stringify(t));
      return;
    }
    const pid = this.projectId.length > 0 ? this.projectId : SCRATCH_PROJECT;
    const choice: RememberedProjectChoiceDto = {
      providerId: this.providerId,
      modelSlug: this.modelSlug,
      reasoningEffort: this.reasoningEffort,
      runtimeMode: this.runtimeMode,
      useWorktree: this.useWorktree,
      baseRef: this.baseRef,
      fromRemote: this.fromRemote,
      branch: '',
    };
    AppStore.instance.setPref(`composer.choice.${this.machineId}.${pid}`, JSON.stringify(choice));
    const t: RememberedTargetDto = {
      machineId: this.machineId,
      projectId: pid,
      roleIsHer: false,
    };
    AppStore.instance.setPref('composer.lastTarget', JSON.stringify(t));
  }

  private async loadCatalog(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    const seq = ++this.catalogReqSeq;
    this.loadingCatalog = true;
    try {
      const cat = await eng.getComposerCatalog(this.machineId, this.projectId, this.roleIsHer);
      if (seq !== this.catalogReqSeq) return;
      this.catalog = cat;
      if (cat.machineId.length > 0) {
        this.machineId = cat.machineId;
      }
      if (!this.roleIsHer && cat.projectId.length > 0) {
        this.projectId = cat.projectId;
      }
      this.reconcileChoicesWithCatalog(cat);
    } catch (err) {
      if (seq === this.catalogReqSeq) {
        AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
      }
    } finally {
      if (seq === this.catalogReqSeq) {
        this.loadingCatalog = false;
      }
    }
  }

  private isProviderUsable(p: ComposerProviderDto): boolean {
    if (this.roleIsHer) {
      return p.enabled;
    }
    return p.enabled && p.installed && p.authenticated && p.unusableReason.length === 0;
  }

  private reconcileChoicesWithCatalog(cat: ComposerCatalogDto): void {
    const remembered = this.roleIsHer
      ? null
      : this.readRememberedChoice(cat.machineId, this.projectId.length > 0 ? this.projectId : SCRATCH_PROJECT);

    let chosenProvider: ComposerProviderDto | null = null;
    if (this.roleIsHer) {
      chosenProvider = this.findProviderInCatalog(cat, 'her');
      if (chosenProvider === null && cat.providers.length > 0) {
        chosenProvider = cat.providers[0];
      }
    } else {
      if (this.preferredAgent.length > 0) {
        const cand = this.findProviderInCatalog(cat, this.preferredAgent);
        if (cand !== null && this.isProviderUsable(cand)) {
          chosenProvider = cand;
        }
      }
      if (chosenProvider === null && remembered !== null && remembered.providerId.length > 0) {
        const cand = this.findProviderInCatalog(cat, remembered.providerId);
        if (cand !== null && this.isProviderUsable(cand)) {
          chosenProvider = cand;
        }
      }
      if (chosenProvider === null && cat.selectedProviderId.length > 0) {
        const cand = this.findProviderInCatalog(cat, cat.selectedProviderId);
        if (cand !== null && this.isProviderUsable(cand)) {
          chosenProvider = cand;
        }
      }
      if (chosenProvider === null) {
        for (let i = 0; i < cat.providers.length; i++) {
          if (this.isProviderUsable(cat.providers[i])) {
            chosenProvider = cat.providers[i];
            break;
          }
        }
      }
      if (chosenProvider === null && cat.providers.length > 0) {
        chosenProvider = cat.providers[0];
      }
    }

    if (chosenProvider !== null) {
      this.providerId = chosenProvider.instanceId;
      let chosenModel: ComposerModelDto | null = null;
      if (remembered !== null && remembered.providerId === chosenProvider.instanceId && remembered.modelSlug.length > 0) {
        chosenModel = this.findModelInProvider(chosenProvider, remembered.modelSlug);
      }
      if (chosenModel === null && chosenProvider.instanceId === cat.selectedProviderId && cat.selectedModelSlug.length > 0) {
        chosenModel = this.findModelInProvider(chosenProvider, cat.selectedModelSlug);
      }
      if (chosenModel === null && chosenProvider.defaultModelSlug.length > 0) {
        chosenModel = this.findModelInProvider(chosenProvider, chosenProvider.defaultModelSlug);
      }
      if (chosenModel === null && chosenProvider.models.length > 0) {
        chosenModel = chosenProvider.models[0];
      }

      if (chosenModel !== null) {
        this.modelSlug = chosenModel.slug;
        this.reasoningOptionId = chosenModel.reasoningOptionId;
        if (
          remembered !== null &&
          remembered.reasoningEffort.length > 0 &&
          this.hasReasoningChoice(chosenModel.reasoningChoices, remembered.reasoningEffort)
        ) {
          this.reasoningEffort = remembered.reasoningEffort;
        } else {
          this.reasoningEffort = chosenModel.defaultReasoning;
        }
      } else {
        this.modelSlug = cat.selectedModelSlug;
        this.reasoningOptionId = cat.reasoningOptionId;
        this.reasoningEffort = cat.selectedReasoningEffort;
      }
    } else {
      this.providerId = this.roleIsHer ? 'her' : cat.selectedProviderId;
      this.modelSlug = cat.selectedModelSlug;
      this.reasoningOptionId = cat.reasoningOptionId;
      this.reasoningEffort = cat.selectedReasoningEffort;
    }

    const allowedModes = this.currentSupportedRuntimeModes(cat);
    const desiredMode =
      remembered !== null && remembered.runtimeMode.length > 0 ? remembered.runtimeMode : cat.defaultRuntimeMode;
    this.runtimeMode = this.clampModeToSupported(desiredMode, allowedModes, cat.defaultRuntimeMode);

    if (!this.roleIsHer && cat.canUseWorktree) {
      if (cat.isProjectGroup && !cat.canGroupInPlace) {
        this.useWorktree = true;
      } else if (remembered !== null) {
        this.useWorktree = remembered.useWorktree;
      } else {
        this.useWorktree = cat.defaultUseWorktree;
      }
      if (remembered !== null && remembered.baseRef.length > 0 && this.hasBranchInCatalog(cat, remembered.baseRef)) {
        this.baseRef = remembered.baseRef;
      } else {
        this.baseRef = cat.isProjectGroup ? '' : cat.defaultBranch;
      }
      this.fromRemote = remembered !== null ? remembered.fromRemote : false;
    } else {
      this.useWorktree = false;
      this.baseRef = '';
      this.fromRemote = false;
    }

    if (!this.roleIsHer && cat.isProjectGroup) {
      if (cat.defaultGroupMembers.length > 0) {
        this.selectedGroupMembers = cat.defaultGroupMembers.slice();
      } else if (cat.projectGroupMembers.length > 0) {
        const defaults: Array<string> = [];
        for (let i = 0; i < cat.projectGroupMembers.length; i++) {
          if (cat.projectGroupMembers[i].defaultIncluded) {
            defaults.push(cat.projectGroupMembers[i].projectId);
          }
        }
        if (defaults.length === 0) {
          defaults.push(cat.projectGroupMembers[0].projectId);
        }
        this.selectedGroupMembers = defaults;
      }
    } else {
      this.selectedGroupMembers = [];
    }
  }

  private findProviderInCatalog(cat: ComposerCatalogDto, instanceId: string): ComposerProviderDto | null {
    for (let i = 0; i < cat.providers.length; i++) {
      if (cat.providers[i].instanceId === instanceId) {
        return cat.providers[i];
      }
    }
    return null;
  }

  private findModelInProvider(prov: ComposerProviderDto, slug: string): ComposerModelDto | null {
    for (let i = 0; i < prov.models.length; i++) {
      if (prov.models[i].slug === slug) {
        return prov.models[i];
      }
    }
    return null;
  }

  private hasReasoningChoice(choices: Array<ComposerReasoningChoiceDto>, id: string): boolean {
    for (let i = 0; i < choices.length; i++) {
      if (choices[i].id === id) return true;
    }
    return false;
  }

  private hasBranchInCatalog(cat: ComposerCatalogDto, branchName: string): boolean {
    for (let i = 0; i < cat.branches.length; i++) {
      if (cat.branches[i].name === branchName) return true;
    }
    return false;
  }

  private currentSupportedRuntimeModes(cat: ComposerCatalogDto | null): Array<string> {
    if (cat === null) return ['supervised', 'auto_edits', 'auto', 'full_access'];
    const prov = this.findProviderInCatalog(cat, this.providerId);
    if (prov !== null && prov.supportedRuntimeModes.length > 0) {
      return prov.supportedRuntimeModes;
    }
    if (cat.supportedRuntimeModes.length > 0) {
      return cat.supportedRuntimeModes;
    }
    return [cat.defaultRuntimeMode];
  }

  private clampModeToSupported(desired: string, allowed: Array<string>, fallback: string): string {
    if (allowed.includes(desired)) return desired;
    if (allowed.includes(fallback)) return fallback;
    if (allowed.includes('auto')) return 'auto';
    if (allowed.includes('auto_edits')) return 'auto_edits';
    if (allowed.includes('supervised')) return 'supervised';
    return allowed.length > 0 ? allowed[0] : 'auto';
  }

  private switchRole(nextIsHer: boolean): void {
    if (nextIsHer && !this.hasHer()) return;
    if (this.roleIsHer === nextIsHer) {
      this.roleProgress = nextIsHer ? 1 : 0;
      return;
    }
    triggerLightHaptic();
    this.preferredAgent = '';
    if (nextIsHer) {
      this.savedAgentMachineId = this.machineId;
      this.savedAgentProjectId = this.projectId;
      this.roleIsHer = true;
      this.roleProgress = 1;
      const remHer = !AppStore.instance.isDemo ? AppStore.instance.getPref('her-env', '') : '';
      this.machineId = this.resolveInitialMachineId(remHer.length > 0 ? remHer : this.machineId, true);
      this.projectId = SCRATCH_PROJECT;
    } else {
      this.roleIsHer = false;
      this.roleProgress = 0;
      this.machineId = this.resolveInitialMachineId(this.savedAgentMachineId, false);
      this.projectId = this.resolveInitialProjectId(this.machineId, this.savedAgentProjectId);
    }
    this.saveRememberedChoice();
    this.loadCatalog();
  }

  private onRolePanStart(): void {
    if (!this.hasHer()) return;
    this.isRoleDragging = true;
    this.dragStartProgress = this.roleIsHer ? 1 : 0;
  }

  private onRolePanUpdate(offsetX: number): void {
    if (!this.hasHer() || !this.isRoleDragging) return;
    // Swiping left (negative offsetX) moves toward Her (1); swiping right moves toward Agent (0)
    const raw = this.dragStartProgress - offsetX / 110.0;
    this.roleProgress = Math.min(1, Math.max(0, raw));
  }

  private onRolePanEnd(offsetX: number, velocityX: number): void {
    if (!this.hasHer() || !this.isRoleDragging) return;
    this.isRoleDragging = false;
    const projected = this.roleProgress - velocityX / 900.0;
    const nextIsHer = Math.abs(offsetX) > 22 ? projected >= 0.5 : this.roleProgress >= 0.5;
    if (nextIsHer !== this.roleIsHer) {
      this.switchRole(nextIsHer);
    } else {
      this.roleProgress = this.roleIsHer ? 1 : 0;
    }
  }

  private selectProjectOnCurrentMachine(pid: string): void {
    triggerLightHaptic();
    this.projectId = pid;
    this.savedAgentMachineId = this.machineId;
    this.savedAgentProjectId = pid;
    this.preferredAgent = '';
    this.activePicker = '';
    this.saveRememberedChoice();
    this.loadCatalog();
  }

  private selectAgentEnvironment(mid: string): void {
    triggerLightHaptic();
    this.machineId = mid;
    this.projectId = this.resolveInitialProjectId(mid, this.projectId);
    this.savedAgentMachineId = mid;
    this.savedAgentProjectId = this.projectId;
    this.preferredAgent = '';
    this.activePicker = '';
    this.saveRememberedChoice();
    this.loadCatalog();
  }

  private selectHerEnvironment(mid: string): void {
    triggerLightHaptic();
    this.machineId = mid;
    this.activePicker = '';
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      eng.her.selectMachine(mid);
    }
    this.saveRememberedChoice();
    this.loadCatalog();
  }

  private toggleWorktreeImmediate(): void {
    const cat = this.catalog;
    if (cat === null || !cat.canUseWorktree) return;
    if (cat.isProjectGroup && !cat.canGroupInPlace) return;
    triggerLightHaptic();
    this.useWorktree = !this.useWorktree;
    this.saveRememberedChoice();
  }

  private toggleGroupMember(memberProjectId: string): void {
    if (this.selectedGroupMembers.includes(memberProjectId)) {
      if (this.selectedGroupMembers.length <= 1) {
        return;
      }
      triggerLightHaptic();
      this.selectedGroupMembers = removeStringFromList(this.selectedGroupMembers, memberProjectId);
    } else {
      triggerLightHaptic();
      this.selectedGroupMembers = addUniqueString(this.selectedGroupMembers, memberProjectId);
    }
  }

  private selectProviderModel(prov: ComposerProviderDto, model: ComposerModelDto): void {
    triggerLightHaptic();
    this.providerId = prov.instanceId;
    this.modelSlug = model.slug;
    this.reasoningOptionId = model.reasoningOptionId;
    if (!this.hasReasoningChoice(model.reasoningChoices, this.reasoningEffort)) {
      this.reasoningEffort = model.defaultReasoning;
    }
    const allowed = this.currentSupportedRuntimeModes(this.catalog);
    this.runtimeMode = this.clampModeToSupported(
      this.runtimeMode,
      allowed,
      this.catalog !== null ? this.catalog.defaultRuntimeMode : 'auto'
    );
    this.saveRememberedChoice();
    this.activePicker = '';
  }

  private selectReasoningEffort(choiceId: string): void {
    triggerLightHaptic();
    this.reasoningEffort = choiceId;
    this.saveRememberedChoice();
  }

  private selectRuntimeMode(modeId: string): void {
    const allowed = this.currentSupportedRuntimeModes(this.catalog);
    if (!allowed.includes(modeId)) return;
    triggerLightHaptic();
    this.runtimeMode = modeId;
    this.saveRememberedChoice();
    this.activePicker = '';
  }

  private currentMachine(): MachineDto | null {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.machineId) {
        return this.world.machines[i];
      }
    }
    return this.world.machines.length > 0 ? this.world.machines[0] : null;
  }

  private agentTargetMachine(): MachineDto | null {
    const targetId = this.roleIsHer && this.savedAgentMachineId.length > 0 ? this.savedAgentMachineId : this.machineId;
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === targetId) {
        return this.world.machines[i];
      }
    }
    return this.currentMachine();
  }

  private herMachines(): Array<MachineDto> {
    const out: Array<MachineDto> = [];
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].herEnabled || this.world.machines[i].herRunning) {
        out.push(this.world.machines[i]);
      }
    }
    return out;
  }

  private isHerReadyOnSelectedMachine(): boolean {
    const m = this.currentMachine();
    return m !== null && (m.herEnabled || m.herRunning);
  }

  private projectsOnCurrentMachine(): Array<ProjectDto> {
    const out: Array<ProjectDto> = [];
    for (let i = 0; i < this.world.projects.length; i++) {
      if (this.world.projects[i].machineId === this.machineId) {
        out.push(this.world.projects[i]);
      }
    }
    return out;
  }

  private readyAgentIds(): Array<string> {
    if (!this.roleIsHer && this.catalog !== null) {
      if (this.catalog.readyAgents.length > 0) {
        const ordered: Array<string> = [];
        if (this.providerId.length > 0 && this.catalog.readyAgents.includes(this.providerId)) {
          ordered.push(this.providerId);
        }
        for (let i = 0; i < this.catalog.readyAgents.length; i++) {
          const id = this.catalog.readyAgents[i];
          if (!ordered.includes(id)) {
            ordered.push(id);
          }
        }
        return ordered;
      }
      if (!this.loadingCatalog) {
        return [];
      }
    }
    const m = this.agentTargetMachine();
    if (m === null) return [];
    const out: Array<string> = [];
    for (let i = 0; i < m.agents.length; i++) {
      const ag = m.agents[i];
      if (ag.name.length > 0 && ag.name !== 'her' && ag.available && ag.loggedIn) {
        out.push(ag.name);
      }
    }
    return out;
  }

  private signedOutAgentIds(): Array<string> {
    if (!this.roleIsHer && this.catalog !== null) {
      if (this.catalog.signedOutAgents.length > 0) {
        return this.catalog.signedOutAgents;
      }
      if (!this.loadingCatalog) {
        return [];
      }
    }
    const m = this.agentTargetMachine();
    if (m === null) return [];
    const out: Array<string> = [];
    for (let i = 0; i < m.agents.length; i++) {
      const ag = m.agents[i];
      if (ag.name.length > 0 && ag.name !== 'her' && ag.available && !ag.loggedIn) {
        out.push(ag.name);
      }
    }
    return out;
  }

  private isAgentEmpty(): boolean {
    if (this.roleIsHer) return false;
    if (this.loadingCatalog && this.catalog === null) return false;
    return this.readyAgentIds().length === 0;
  }

  private hasUsableProvider(): boolean {
    if (this.roleIsHer) {
      return this.isHerReadyOnSelectedMachine();
    }
    const cat = this.catalog;
    if (cat !== null) {
      const prov = this.findProviderInCatalog(cat, this.providerId);
      if (prov !== null) {
        return this.isProviderUsable(prov);
      }
      for (let i = 0; i < cat.providers.length; i++) {
        if (this.isProviderUsable(cat.providers[i])) {
          return true;
        }
      }
      return false;
    }
    return this.readyAgentIds().length > 0 && this.providerId.length > 0;
  }

  private openAgentSetup(): void {
    triggerLightHaptic();
    this.composerFocused = false;
    if (this.machineId.length > 0) {
      AppStore.instance.pushMainRoute(createRouteEntry('Providers', this.machineId, this.machineId));
    } else {
      AppStore.instance.openRoot('Machines');
    }
  }

  private openAgentLogin(agentId: string): void {
    triggerLightHaptic();
    this.composerFocused = false;
    if (this.machineId.length > 0 && agentId.length > 0) {
      const route = createRouteEntry('MachineAgent', agentId, this.machineId);
      route.providerId = agentId;
      AppStore.instance.pushMainRoute(route);
    } else {
      this.openAgentSetup();
    }
  }

  private activeReasoningChoices(): Array<ComposerReasoningChoiceDto> {
    const cat = this.catalog;
    if (cat === null) return [];
    const prov = this.findProviderInCatalog(cat, this.providerId);
    if (prov !== null) {
      const model = this.findModelInProvider(prov, this.modelSlug);
      if (model !== null && model.reasoningChoices.length > 0) {
        return model.reasoningChoices;
      }
    }
    return cat.reasoningEfforts;
  }

  private filteredProviderSections(): Array<ProviderModelSectionDto> {
    const cat = this.catalog;
    if (cat === null) return [];
    const q = this.modelQuery.trim().toLowerCase();
    const out: Array<ProviderModelSectionDto> = [];
    for (let i = 0; i < cat.providers.length; i++) {
      const p = cat.providers[i];
      if (!this.roleIsHer && (!p.enabled || !p.installed || p.unusableReason === 'notForProject')) {
        continue;
      }
      if (q.length === 0) {
        const sec: ProviderModelSectionDto = { provider: p, models: p.models };
        out.push(sec);
      } else {
        const provMatch = p.displayName.toLowerCase().includes(q) || p.instanceId.toLowerCase().includes(q);
        const matchedModels: Array<ComposerModelDto> = [];
        for (let j = 0; j < p.models.length; j++) {
          const m = p.models[j];
          if (provMatch || m.name.toLowerCase().includes(q) || m.slug.toLowerCase().includes(q)) {
            matchedModels.push(m);
          }
        }
        if (matchedModels.length > 0 || (provMatch && p.models.length === 0)) {
          const sec: ProviderModelSectionDto = { provider: p, models: matchedModels };
          out.push(sec);
        }
      }
    }
    return out;
  }

  private filteredBranches(): Array<ComposerBranchDto> {
    const cat = this.catalog;
    if (cat === null) return [];
    const q = this.branchQuery.trim().toLowerCase();
    const out: Array<ComposerBranchDto> = [];
    for (let i = 0; i < cat.branches.length; i++) {
      const br = cat.branches[i];
      if (br.name.length === 0 || br.name.startsWith('hermesh/')) {
        continue;
      }
      if (q.length === 0 || br.name.toLowerCase().includes(q)) {
        out.push(br);
      }
    }
    return out;
  }

  private currentModelShortTitle(): string {
    const cat = this.catalog;
    if (cat !== null) {
      const prov = this.findProviderInCatalog(cat, this.providerId);
      if (prov !== null) {
        const model = this.findModelInProvider(prov, this.modelSlug);
        if (model !== null) {
          return model.shortName.length > 0 ? model.shortName : model.name;
        }
      }
      if (cat.selectedModelTitle.length > 0) {
        return cat.selectedModelTitle;
      }
    }
    if (this.modelSlug.length > 0) {
      const slashIdx = this.modelSlug.indexOf('/');
      return slashIdx >= 0 ? this.modelSlug.slice(slashIdx + 1) : this.modelSlug;
    }
    return L('Model');
  }

  private currentEffortChipLabel(): string {
    if (this.reasoningEffort.length === 0) return '';
    const choices = this.activeReasoningChoices();
    for (let i = 0; i < choices.length; i++) {
      if (choices[i].id === this.reasoningEffort) {
        return reasoningLevelTitle(choices[i].id, choices[i].label);
      }
    }
    return reasoningLevelTitle(this.reasoningEffort, '');
  }

  private shouldShowPlaceRow(): boolean {
    if (this.roleIsHer || this.isAgentEmpty()) return false;
    const cat = this.catalog;
    if (cat === null) return false;
    if (this.projectId === SCRATCH_PROJECT || this.projectId.length === 0) return false;
    return cat.canUseWorktree || cat.isProjectGroup;
  }

  private effectiveBranchDisplayName(): string {
    if (this.baseRef.length > 0) {
      return this.baseRef;
    }
    const cat = this.catalog;
    if (cat !== null && !cat.isProjectGroup) {
      if (cat.defaultBranch.length > 0) return cat.defaultBranch;
      if (cat.branches.length > 0) return cat.branches[0].name;
    }
    return '';
  }

  private busyInPlaceBannerText(): string {
    const cat = this.catalog;
    if (cat === null || !cat.canUseWorktree || this.useWorktree) {
      return '';
    }
    if (cat.busyInPlaceSessionTitle.length > 0) {
      return L(
        '“%@” is working in this folder now; switch branches once it finishes, or use a separate worktree.',
        cat.busyInPlaceSessionTitle
      );
    }
    if (cat.busyInPlaceSessionId.length > 0) {
      return L('A session is working in this folder now; switch branches once it finishes, or use a separate worktree.');
    }
    return '';
  }

  private providerStatusBadge(p: ComposerProviderDto): string {
    if (!p.installed || p.unusableReason === 'notInstalled') {
      return L('Not installed');
    }
    if (!p.authenticated || p.unusableReason === 'signedOut') {
      return L('Signed out');
    }
    return p.version;
  }

  private findPreviewUriForAttachment(att: AttachmentRefDto): string {
    for (let i = 0; i < this.attachmentPreviews.length; i++) {
      if (this.attachmentPreviews[i].blobSha256 === att.blobSha256) {
        return this.attachmentPreviews[i].imageUri;
      }
    }
    return '';
  }

  private async pickAndUploadAttachments(fromPhotos: boolean): Promise<void> {
    this.activePicker = '';
    if (AppStore.instance.isDemo) return;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    const targetMachineId = this.machineId;
    const picked: Array<PickedLocalFileDto> = fromPhotos
      ? await AppStore.instance.pickPhotosFromLibrary(6)
      : await AppStore.instance.pickDocumentsFromSystem(5);
    if (picked.length === 0) return;

    for (let i = 0; i < picked.length; i++) {
      const f = picked[i];
      const pendingId = `${Date.now()}-${i}-${f.name}`;
      const previewUri = buildPickedImageUri(f);
      const pendingItem: PendingUploadDto = {
        id: pendingId,
        name: f.name,
        sizeBytes: f.bytes.byteLength,
        localPath: f.localPath,
        mimeType: f.mimeType,
        imageUri: previewUri,
      };
      this.pendingUploads = this.pendingUploads.concat([pendingItem]);
      try {
        const uploaded = await eng.uploadPromptAttachment(targetMachineId, f.name, f.mimeType, f.bytes);
        this.removePendingUploadById(pendingId);
        this.attachments = this.attachments.concat([uploaded]);
        if (previewUri.length > 0 || f.localPath.length > 0) {
          const prev: AttachmentPreviewDto = {
            blobSha256: uploaded.blobSha256,
            localPath: f.localPath,
            mimeType: f.mimeType,
            imageUri: previewUri,
          };
          this.attachmentPreviews = this.attachmentPreviews.concat([prev]);
        }
        this.persistNewDraft();
      } catch (err) {
        this.removePendingUploadById(pendingId);
        AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
      }
    }
  }

  private removePendingUploadById(id: string): void {
    const next: Array<PendingUploadDto> = [];
    for (let i = 0; i < this.pendingUploads.length; i++) {
      if (this.pendingUploads[i].id !== id) {
        next.push(this.pendingUploads[i]);
      }
    }
    this.pendingUploads = next;
  }

  private removeAttachmentAt(index: number): void {
    triggerLightHaptic();
    const removed = this.attachments[index];
    const next: Array<AttachmentRefDto> = [];
    for (let i = 0; i < this.attachments.length; i++) {
      if (i !== index) {
        next.push(this.attachments[i]);
      }
    }
    this.attachments = next;
    if (removed !== undefined) {
      const keptPreviews: Array<AttachmentPreviewDto> = [];
      for (let i = 0; i < this.attachmentPreviews.length; i++) {
        if (this.attachmentPreviews[i].blobSha256 !== removed.blobSha256) {
          keptPreviews.push(this.attachmentPreviews[i]);
        }
      }
      this.attachmentPreviews = keptPreviews;
    }
    this.persistNewDraft();
  }

  private isComposerOpen(): boolean {
    return (
      this.composerFocused ||
      this.draftText.length > 0 ||
      this.attachments.length > 0 ||
      this.pendingUploads.length > 0 ||
      this.activePicker === 'attach' ||
      this.activePicker === 'model'
    );
  }

  private composerPlaceholder(): string {
    if (this.roleIsHer) {
      return L('Message Her');
    }
    const signedOut = this.signedOutAgentIds();
    if (this.readyAgentIds().length === 0 && signedOut.length > 0) {
      return L('Sign in to %@ to start a task…', codingAgentTitle(signedOut[0]));
    }
    if (this.isAgentEmpty()) {
      return L('Connect a coding agent to start a task…');
    }
    return L('Describe what to build, debug or plan');
  }

  private canSend(): boolean {
    if (this.sending || this.pendingUploads.length > 0) return false;
    if (!this.hasUsableProvider()) return false;
    return this.draftText.trim().length > 0 || this.attachments.length > 0;
  }

  private herConsentBodyText(): string {
    const slug = this.modelSlug.trim();
    const slashIdx = slug.indexOf('/');
    const provLabel = slashIdx > 0 ? slug.slice(0, slashIdx) : '';
    const modelLabel = this.currentModelShortTitle();
    if (provLabel.length > 0 && modelLabel.length > 0) {
      return L(
        'Provider: %@\nModel: %@\n\nData: messages, chat history, images, attachment contents, memory, and tool results, which may include data from connected services.\n\nPurpose: generate replies and perform Her’s tasks, including scheduled tasks on your computer.\n\nNote: Her sends data through your computer to the AI model service configured there, including any custom provider or gateway.',
        provLabel,
        modelLabel
      );
    }
    return L(
      'Data: messages, chat history, images, attachment contents, memory, and tool results, which may include data from connected services.\n\nPurpose: generate replies and perform Her’s tasks, including scheduled tasks on your computer.\n\nNote: Her sends data through your computer to the AI model service configured there, including any custom provider or gateway.'
    );
  }

  private async handleSend(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || !this.canSend()) return;

    if (
      this.roleIsHer &&
      !AppStore.instance.isDemo &&
      !AppStore.instance.getBoolPref('her-ai-consent', false)
    ) {
      triggerLightHaptic();
      this.composerFocused = false;
      this.showHerConsentModal = true;
      return;
    }

    triggerLightHaptic();
    this.composerFocused = false;

    const promptText = this.draftText.trim();
    const sentAttachments = this.attachments.slice();
    const sentPreviews = this.attachmentPreviews.slice();
    const backupDraft: ComposerDraftDto = {
      text: this.draftText,
      planMode: false,
      quotes: [],
      attachments: sentAttachments,
    };

    // Atomic handoff step 1: persist backup draft & clear 'new'
    AppStore.instance.saveComposerDraft('new.backup', backupDraft);
    AppStore.instance.clearComposerDraft('new');
    this.draftText = '';
    this.attachments = [];
    this.attachmentPreviews = [];
    this.sending = true;

    try {
      if (this.roleIsHer) {
        const herParams: StartRichSessionParamsDto = {
          machineId: this.machineId,
          projectId: SCRATCH_PROJECT,
          providerId: 'her',
          modelSlug: this.modelSlug,
          reasoningOptionId: this.reasoningOptionId,
          reasoningEffort: this.reasoningEffort,
          runtimeMode: this.runtimeMode,
          interactionMode: 'code',
          useWorktree: false,
          baseRef: '',
          branch: '',
          memberProjectIds: [],
          prompt: promptText,
          attachments: sentAttachments,
        };
        const createdHer = await eng.startRichSession(herParams);
        AppStore.instance.clearComposerDraft('new.backup');
        this.saveRememberedChoice();
        AppStore.instance.openSessionById(createdHer.sessionId, createdHer.machineId, true);
        return;
      }

      const cat = this.catalog;
      const canWt = cat !== null && cat.canUseWorktree && this.projectId !== SCRATCH_PROJECT;
      const effectiveWt =
        cat !== null && cat.isProjectGroup && !cat.canGroupInPlace ? true : canWt ? this.useWorktree : false;
      let effectiveBaseRef = '';
      let effectiveBranch = '';
      if (canWt && effectiveWt && this.baseRef.length > 0) {
        effectiveBaseRef =
          this.fromRemote && !this.baseRef.startsWith('origin/') ? `origin/${this.baseRef}` : this.baseRef;
      } else if (canWt && !effectiveWt && this.baseRef.length > 0) {
        effectiveBranch = this.baseRef;
      }

      const params: StartRichSessionParamsDto = {
        machineId: this.machineId,
        projectId: this.projectId.length > 0 ? this.projectId : SCRATCH_PROJECT,
        providerId: this.providerId,
        modelSlug: this.modelSlug,
        reasoningOptionId: this.reasoningOptionId,
        reasoningEffort: this.reasoningEffort,
        runtimeMode: this.runtimeMode,
        interactionMode: 'code',
        useWorktree: effectiveWt,
        baseRef: effectiveBaseRef,
        branch: effectiveBranch,
        memberProjectIds: cat !== null && cat.isProjectGroup ? this.selectedGroupMembers : [],
        prompt: promptText,
        attachments: sentAttachments,
      };

      const created = await eng.startRichSession(params);
      AppStore.instance.clearComposerDraft('new.backup');
      this.saveRememberedChoice();
      AppStore.instance.openSessionById(created.sessionId, created.machineId, true);
    } catch (err) {
      // Restore draft on failure
      this.draftText = backupDraft.text;
      this.attachments = backupDraft.attachments;
      this.attachmentPreviews = sentPreviews;
      AppStore.instance.saveComposerDraft('new', backupDraft);
      AppStore.instance.clearComposerDraft('new.backup');
      const msg = err instanceof Error ? err.message : String(err);
      AppStore.instance.showProblem(msg);
    } finally {
      this.sending = false;
    }
  }

  private shouldShowDrawerButton(): boolean {
    return (
      AppStore.instance.routeStack.length === 0 &&
      !AppStore.instance.isSidebarExpanded() &&
      !AppStore.instance.isRailVisible()
    );
  }

  private currentAuroraMood(): string {
    if (this.roleIsHer) {
      return 'her';
    }
    if (this.isAgentEmpty()) {
      return this.signedOutAgentIds().length > 0 ? 'signedOut' : 'empty';
    }
    return 'agent';
  }

  private openPrimarySignedOutLogin(): void {
    const signedOut = this.signedOutAgentIds();
    if (signedOut.length > 0) {
      this.openAgentLogin(signedOut[0]);
    } else {
      this.openAgentSetup();
    }
  }

  private isHerEnvironmentPicker(): boolean {
    return this.activePicker === 'her_environment';
  }

  private environmentPickerMachines(): Array<MachineDto> {
    return this.isHerEnvironmentPicker() ? this.herMachines() : this.world.machines;
  }

  private isCjkPromptSuffix(): boolean {
    const suffix = L('What should we build in · end').trim();
    if (suffix.length === 0) {
      return false;
    }
    return suffix.charCodeAt(0) > 127;
  }

  private isWorktreeBranchMode(): boolean {
    return (
      this.useWorktree ||
      (this.catalog !== null && this.catalog.isProjectGroup && !this.catalog.canGroupInPlace)
    );
  }

  private formattedBranchRef(): string {
    const branchName = this.effectiveBranchDisplayName();
    if (branchName.length === 0) {
      return '';
    }
    if (this.isWorktreeBranchMode() && this.fromRemote && !branchName.startsWith('origin/')) {
      return `origin/${branchName}`;
    }
    return branchName;
  }

  private hasBranchPill(): boolean {
    return this.isWorktreeBranchMode() || this.effectiveBranchDisplayName().length > 0;
  }

  private branchFromPrefix(): string {
    const tmpl = L('From %@', '\u0000');
    const idx = tmpl.indexOf('\u0000');
    if (idx < 0) {
      return `${tmpl} `;
    }
    return tmpl.slice(0, idx);
  }

  private branchFromSuffix(): string {
    const tmpl = L('From %@', '\u0000');
    const idx = tmpl.indexOf('\u0000');
    if (idx < 0) {
      return '';
    }
    return tmpl.slice(idx + 1);
  }

  private composerBorderColor(): string {
    if (this.composerFocused && !this.isAgentEmpty()) {
      return this.roleIsHer ? herAccentColor(this.palette) : this.palette.brandAccent;
    }
    return this.palette.border;
  }

  private composerShadowColor(): string {
    if (this.composerFocused && !this.isAgentEmpty()) {
      if (this.roleIsHer) {
        return this.palette.isDark ? '#4DB3BCF2' : '#336874D6';
      }
      return this.palette.isDark ? '#4D4A66FF' : '#2E3D5BFF';
    }
    return this.palette.isDark ? '#38000000' : '#12000000';
  }

  private thinkingThumbBg(): string {
    return this.palette.isDark ? '#303038' : this.palette.surface;
  }

  build() {
    Stack({ alignContent: Alignment.Top }) {
      // Soft ambient NewSessionAurora orbs behind top bar & hero prompt
      NewSessionAuroraView({
        roleProgress: this.hasHer() ? this.roleProgress : 0,
        mood: this.currentAuroraMood(),
        isDark: this.palette.isDark,
      })
        .width('100%')
        .height('78%')
        .hitTestBehavior(HitTestMode.None)

      Column({ space: 0 }) {
        this.renderTopBar()

        // Vertically centered hero container between top bar and bottom composer
        Scroll() {
          Column({ space: 18 }) {
            this.renderNewSessionPresence()

            if (this.roleIsHer) {
              this.renderHerHeroSection()
            } else {
              this.renderCodingAgentHeroSection()
            }
          }
          .width('100%')
          .padding({ left: 24, right: 24, top: 16, bottom: 20 })
          .alignItems(HorizontalAlign.Center)
        }
        .width('100%')
        .layoutWeight(1)
        .align(Alignment.Center)
        .scrollBar(BarState.Off)
        .onClick(() => {
          this.composerFocused = false;
        })
        .gesture(
          PanGesture({ direction: PanDirection.Horizontal, distance: 10 })
            .onActionStart(() => {
              this.onRolePanStart();
            })
            .onActionUpdate((event: GestureEvent) => {
              this.onRolePanUpdate(event.offsetX);
            })
            .onActionEnd((event: GestureEvent) => {
              this.onRolePanEnd(event.offsetX, event.velocityX);
            })
            .onActionCancel(() => {
              this.onRolePanEnd(0, 0);
            })
        )

        if (!this.roleIsHer && this.busyInPlaceBannerText().length > 0) {
          this.renderBusyInPlaceWarning()
        }

        Column({ space: 6 }) {
          if (this.shouldShowPlaceRow()) {
            this.renderPlaceRow()
          }
          this.renderBottomComposer()
        }
        .width('100%')
        .alignItems(HorizontalAlign.Center)
      }
      .width('100%')
      .height('100%')

      if (this.activePicker === 'project') {
        this.renderProjectPickerModal()
      } else if (this.activePicker === 'environment' || this.activePicker === 'her_environment') {
        this.renderEnvironmentPickerModal()
      } else if (this.activePicker === 'group_repos') {
        this.renderGroupReposModal()
      } else if (this.activePicker === 'model') {
        this.renderModelPickerModal()
      } else if (this.activePicker === 'branch') {
        this.renderBranchPickerModal()
      } else if (this.activePicker === 'attach') {
        this.renderAttachPickerModal()
      }

      if (this.showHerConsentModal) {
        this.renderHerAiConsentModal()
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }

  @Builder
  renderSheetGrabber() {
    Row()
      .width(36)
      .height(4)
      .borderRadius(2)
      .backgroundColor(this.palette.fill3)
      .margin({ bottom: 4 })
  }

  @Builder
  renderTopBar() {
    Row({ space: 10 }) {
      if (AppStore.instance.routeStack.length > 0) {
        Row() {
          HermeshSymbol({
            name: 'chevron.left',
            sizeVp: 18,
            color: this.palette.ink,
            strokeWidth: 2.0,
          })
        }
        .width(36)
        .height(36)
        .borderRadius(18)
        .backgroundColor(this.palette.surface)
        .border({ width: 0.5, color: this.palette.border })
        .justifyContent(FlexAlign.Center)
        .accessibilityDescription(L('Back'))
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.popRoute();
        })
      } else if (this.shouldShowDrawerButton()) {
        Row() {
          HermeshSymbol({
            name: 'sidebar.left',
            sizeVp: 18,
            color: this.palette.ink,
            strokeWidth: 1.85,
          })
        }
        .width(36)
        .height(36)
        .borderRadius(18)
        .backgroundColor(this.palette.surface)
        .border({ width: 0.5, color: this.palette.border })
        .justifyContent(FlexAlign.Center)
        .accessibilityDescription(L('Menu'))
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.setDrawerOpen(true);
        })
      } else {
        Row()
          .width(36)
          .height(36)
      }

      Text(L('New Session'))
        .fontSize(17)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.ink)
        .textAlign(TextAlign.Center)
        .maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
        .layoutWeight(1)

      Row()
        .width(36)
        .height(36)
    }
    .width('100%')
    .padding({ left: 14, right: 14, top: 10, bottom: 8 })
  }

  @Builder
  renderAgentPresenceTiles() {
    Stack() {
      if (this.readyAgentIds().length === 0 && this.signedOutAgentIds().length > 0) {
        Row() {
          AgentLogoView({
            agentId: this.signedOutAgentIds()[0],
            sizeVp: 48,
            isDark: this.palette.isDark,
            elevatedShadow: true,
          })
        }
        .opacity(0.72)

        Row() {
          HermeshSymbol({
            name: 'exclamationmark.circle.fill',
            sizeVp: 17,
            color: this.palette.indicatorOrange,
          })
        }
        .width(19)
        .height(19)
        .borderRadius(9.5)
        .backgroundColor('#FFFFFF')
        .border({ width: 1.5, color: this.palette.bg })
        .justifyContent(FlexAlign.Center)
        .translate({ x: 18, y: 18 })
      } else if (this.readyAgentIds().length === 0) {
        Row()
          .width(40)
          .height(40)
          .borderRadius(11)
          .backgroundColor(this.palette.surfaceElevated)
          .border({ width: 1.2, color: this.palette.border, style: BorderStyle.Dashed })
          .rotate({ angle: -11 })
          .translate({ x: -13, y: 4 })

        Row() {
          HermeshSymbol({
            name: 'plus',
            sizeVp: 15,
            color: this.palette.inkSecondary,
            strokeWidth: 2.0,
          })
        }
        .width(40)
        .height(40)
        .borderRadius(11)
        .backgroundColor(this.palette.surfaceElevated)
        .border({ width: 1.2, color: this.palette.border, style: BorderStyle.Dashed })
        .justifyContent(FlexAlign.Center)
        .rotate({ angle: 10 })
        .translate({ x: 13, y: -4 })
      } else if (this.readyAgentIds().length === 1) {
        AgentLogoView({
          agentId: this.readyAgentIds()[0],
          sizeVp: 50,
          isDark: this.palette.isDark,
          elevatedShadow: true,
        })
      } else if (this.readyAgentIds().length === 2) {
        Stack() {
          AgentLogoView({
            agentId: this.readyAgentIds()[1],
            sizeVp: 40,
            isDark: this.palette.isDark,
            elevatedShadow: true,
          })
        }
        .rotate({ angle: -11 })
        .translate({ x: -14, y: 4 })

        Stack() {
          AgentLogoView({
            agentId: this.readyAgentIds()[0],
            sizeVp: 40,
            isDark: this.palette.isDark,
            elevatedShadow: true,
          })
        }
        .rotate({ angle: 10 })
        .translate({ x: 14, y: -4 })
      } else {
        Stack() {
          AgentLogoView({
            agentId: this.readyAgentIds()[1],
            sizeVp: 36,
            isDark: this.palette.isDark,
            elevatedShadow: true,
          })
        }
        .rotate({ angle: -15 })
        .translate({ x: -24, y: 7 })

        Stack() {
          AgentLogoView({
            agentId: this.readyAgentIds()[2],
            sizeVp: 36,
            isDark: this.palette.isDark,
            elevatedShadow: true,
          })
        }
        .rotate({ angle: 15 })
        .translate({ x: 24, y: 7 })

        Stack() {
          AgentLogoView({
            agentId: this.readyAgentIds()[0],
            sizeVp: 42,
            isDark: this.palette.isDark,
            elevatedShadow: true,
          })
        }
        .translate({ x: 0, y: -7 })

        if (this.readyAgentIds().length > 3) {
          Row() {
            Text(`+${this.readyAgentIds().length - 3}`)
              .fontSize(10.5)
              .fontWeight(FontWeight.Bold)
              .fontFeature('"tnum" 1')
              .fontColor(this.palette.ink)
          }
          .height(19)
          .padding({ left: 6, right: 6 })
          .borderRadius(9.5)
          .backgroundColor(this.palette.surface)
          .border({ width: 0.75, color: this.palette.border })
          .shadow({ radius: 5, color: '#28000000', offsetX: 0, offsetY: 2 })
          .translate({ x: 26, y: 24 })
        }
      }
    }
    .width(82)
    .height(82)
  }

  @Builder
  renderHerPresenceAvatar() {
    Stack({ alignContent: Alignment.Center }) {
      HerAvatarView({
        sizeVp: 72,
        greet: this.roleIsHer,
      })
    }
    .width(82)
    .height(82)
  }

  @Builder
  renderNewSessionPresence() {
    Column({ space: 4 }) {
      if (this.hasHer()) {
        Stack() {
          // Agent emblem (left / active when roleProgress === 0)
          Stack() {
            this.renderAgentPresenceTiles()
          }
          .width(82)
          .height(82)
          .scale({
            x: 0.48 + 0.52 * (1 - Math.min(1, Math.max(0, this.roleProgress))),
            y: 0.48 + 0.52 * (1 - Math.min(1, Math.max(0, this.roleProgress))),
          })
          .opacity(0.50 + 0.50 * (1 - Math.min(1, Math.max(0, this.roleProgress))))
          .translate({ x: -72 * Math.min(1, Math.max(0, this.roleProgress)), y: 0 })
          .zIndex(this.roleProgress < 0.5 ? 2 : 1)
          .animation({ duration: this.isRoleDragging ? 0 : 220, curve: Curve.EaseOut })
          .onClick(() => {
            this.switchRole(false);
          })

          // Her waving lavender plush cat avatar (right / active when roleProgress === 1; NO wireframe circle!)
          Stack() {
            this.renderHerPresenceAvatar()
          }
          .width(82)
          .height(82)
          .scale({
            x: 0.48 + 0.52 * Math.min(1, Math.max(0, this.roleProgress)),
            y: 0.48 + 0.52 * Math.min(1, Math.max(0, this.roleProgress)),
          })
          .opacity(0.50 + 0.50 * Math.min(1, Math.max(0, this.roleProgress)))
          .translate({ x: 72 * (1 - Math.min(1, Math.max(0, this.roleProgress))), y: 0 })
          .zIndex(this.roleProgress >= 0.5 ? 2 : 1)
          .animation({ duration: this.isRoleDragging ? 0 : 220, curve: Curve.EaseOut })
          .onClick(() => {
            this.switchRole(true);
          })
        }
        .width(248)
        .height(86)

        // Role caption below active emblem ('Agent' vs 'Her')
        if (this.roleProgress >= 0.5) {
          Text('Her')
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
        } else {
          Row({ space: 5 }) {
            Text(L('Agent'))
              .fontSize(13)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)

            if (this.isAgentEmpty()) {
              Text(this.signedOutAgentIds().length > 0 ? L('Sign in') : L('Not connected'))
                .fontSize(11)
                .fontWeight(FontWeight.Medium)
                .fontColor(
                  this.signedOutAgentIds().length > 0 ? this.palette.indicatorOrange : this.palette.inkSecondary
                )
                .backgroundColor(
                  this.signedOutAgentIds().length > 0 ? this.palette.warningSoft : this.palette.surfaceElevated
                )
                .borderRadius(9)
                .padding({ left: 6, right: 6, top: 1.5, bottom: 1.5 })
            }
          }
        }
      } else {
        this.renderAgentPresenceTiles()

        Row({ space: 5 }) {
          Text(L('Agent'))
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)

          if (this.isAgentEmpty()) {
            Text(this.signedOutAgentIds().length > 0 ? L('Sign in') : L('Not connected'))
              .fontSize(11)
              .fontWeight(FontWeight.Medium)
              .fontColor(
                this.signedOutAgentIds().length > 0 ? this.palette.indicatorOrange : this.palette.inkSecondary
              )
              .backgroundColor(
                this.signedOutAgentIds().length > 0 ? this.palette.warningSoft : this.palette.surfaceElevated
              )
              .borderRadius(9)
              .padding({ left: 6, right: 6, top: 1.5, bottom: 1.5 })
          }
        }
      }
    }
    .alignItems(HorizontalAlign.Center)
  }

  @Builder
  renderHerHeroSection() {
    Column({ space: 14 }) {
      Text(L('What should Her do?'))
        .fontSize(26)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.ink)
        .textAlign(TextAlign.Center)

      if (this.herMachines().length > 1) {
        Row({ space: 6 }) {
          if (this.currentMachine() !== null) {
            EnvironmentBadgeView({
              platform: this.currentMachine()!.platform,
              machineName: this.currentMachine()!.name,
              online: this.currentMachine()!.online || this.currentMachine()!.local,
              sizeVp: 19,
              tiled: false,
              showDot: true,
              isDark: this.palette.isDark,
            })
          }

          Text(L('Her on %@', this.currentMachine() !== null ? this.currentMachine()!.name : this.machineId))
            .fontSize(14.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)

          HermeshSymbol({
            name: 'chevron.right',
            sizeVp: 12,
            color: this.palette.inkTertiary,
            strokeWidth: 2.0,
          })
        }
        .padding({ left: 12, right: 12, top: 5, bottom: 5 })
        .borderRadius(16)
        .backgroundColor(this.palette.fill)
        .onClick(() => {
          triggerLightHaptic();
          this.activePicker = 'her_environment';
        })
      } else {
        Row({ space: 6 }) {
          if (this.currentMachine() !== null) {
            EnvironmentBadgeView({
              platform: this.currentMachine()!.platform,
              machineName: this.currentMachine()!.name,
              online: this.currentMachine()!.online || this.currentMachine()!.local,
              sizeVp: 19,
              tiled: false,
              showDot: true,
              isDark: this.palette.isDark,
            })
          }

          Text(L('Her on %@', this.currentMachine() !== null ? this.currentMachine()!.name : this.machineId))
            .fontSize(14.5)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
        }
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Center)
  }

  @Builder
  renderProjectPromptLine() {
    Row({ space: 0 }) {
      Row() {
        Text(projectDisplayTitle(this.projectId))
          .fontSize(26)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
      .constraintSize({ maxWidth: '78%' })
      .padding({ left: 2, right: 2, bottom: 3 })
      .border({ width: { bottom: 2 }, color: this.palette.brandAccent })
      .margin({ right: this.isCjkPromptSuffix() ? 5 : 2 })
      .onClick(() => {
        triggerLightHaptic();
        this.composerFocused = false;
        this.activePicker = 'project';
      })

      Text(L('What should we build in · end'))
        .fontSize(26)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.ink)
        .padding({ bottom: 5 })
    }
    .alignItems(VerticalAlign.Bottom)
    .justifyContent(FlexAlign.Center)
  }

  @Builder
  renderEnvironmentButton() {
    if (this.world.machines.length > 0) {
      Row({ space: 6 }) {
        if (this.currentMachine() !== null) {
          EnvironmentBadgeView({
            platform: this.currentMachine()!.platform,
            machineName: this.currentMachine()!.name,
            online: this.currentMachine()!.online || this.currentMachine()!.local,
            sizeVp: 19,
            tiled: false,
            showDot: true,
            isDark: this.palette.isDark,
          })
        }

        Text(this.currentMachine() !== null ? this.currentMachine()!.name : this.machineId)
          .fontSize(14.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .maxLines(1)

        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 12,
          color: this.palette.inkTertiary,
          strokeWidth: 2.0,
        })
      }
      .padding({ left: 12, right: 12, top: 5, bottom: 5 })
      .borderRadius(16)
      .backgroundColor(this.palette.fill)
      .onClick(() => {
        triggerLightHaptic();
        this.composerFocused = false;
        this.activePicker = 'environment';
      })
    }
  }

  @Builder
  renderCodingAgentHeroSection() {
    if (this.isAgentEmpty()) {
      Column({ space: 16 }) {
        Column({ space: 10 }) {
          Text(
            this.signedOutAgentIds().length > 0
              ? L('Sign in to %@ to start', codingAgentTitle(this.signedOutAgentIds()[0]))
              : L('No coding agent connected')
          )
            .fontSize(22)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .textAlign(TextAlign.Center)

          Text(
            this.signedOutAgentIds().length > 0
              ? L(
                  '%@ is installed on %@. Sign in or add an API key to start sessions.',
                  codingAgentTitle(this.signedOutAgentIds()[0]),
                  this.currentMachine() !== null ? this.currentMachine()!.name : this.machineId
                )
              : L(
                  'Connect Claude Code, Codex, Cursor, or another provider on %@ to start coding sessions.',
                  this.currentMachine() !== null ? this.currentMachine()!.name : this.machineId
                )
          )
            .fontSize(13.5)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)

          Row({ space: 10 }) {
            if (this.signedOutAgentIds().length > 0) {
              Button(L('Sign in to %@', codingAgentTitle(this.signedOutAgentIds()[0])))
                .height(38)
                .fontSize(13.5)
                .fontWeight(FontWeight.Bold)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(19)
                .padding({ left: 16, right: 16 })
                .onClick(() => {
                  this.openPrimarySignedOutLogin();
                })

              Button(L('Manage Agents'))
                .height(38)
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(19)
                .padding({ left: 14, right: 14 })
                .onClick(() => {
                  this.openAgentSetup();
                })
            } else {
              Button(L('Connect Coding Agent'))
                .height(38)
                .fontSize(13.5)
                .fontWeight(FontWeight.Bold)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(19)
                .padding({ left: 16, right: 16 })
                .onClick(() => {
                  this.openAgentSetup();
                })

              if (this.hasHer()) {
                Button(L('Chat with Her'))
                  .height(38)
                  .fontSize(13.5)
                  .fontWeight(FontWeight.Medium)
                  .backgroundColor(this.palette.surfaceElevated)
                  .fontColor(this.palette.ink)
                  .borderRadius(19)
                  .padding({ left: 14, right: 14 })
                  .onClick(() => {
                    this.switchRole(true);
                  })
              } else {
                Button(L('Turn On Her'))
                  .height(38)
                  .fontSize(13.5)
                  .fontWeight(FontWeight.Medium)
                  .backgroundColor(this.palette.surfaceElevated)
                  .fontColor(this.palette.ink)
                  .borderRadius(19)
                  .padding({ left: 14, right: 14 })
                  .onClick(() => {
                    triggerLightHaptic();
                    AppStore.instance.openRoot('Her');
                  })
              }
            }
          }
        }
        .width('100%')
        .alignItems(HorizontalAlign.Center)

        this.renderEnvironmentButton()
      }
      .width('100%')
      .alignItems(HorizontalAlign.Center)
    } else {
      Column({ space: 16 }) {
        Column({ space: 4 }) {
          if (currentLanguage() === 'ja' || currentLanguage() === 'ko') {
            this.renderProjectPromptLine()
            Text(L('What should we build in'))
              .fontSize(26)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .textAlign(TextAlign.Center)
          } else {
            Text(L('What should we build in'))
              .fontSize(26)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .textAlign(TextAlign.Center)
            this.renderProjectPromptLine()
          }
        }
        .width('100%')
        .alignItems(HorizontalAlign.Center)

        this.renderEnvironmentButton()
      }
      .width('100%')
      .alignItems(HorizontalAlign.Center)
    }
  }

  @Builder
  renderBusyInPlaceWarning() {
    Row({ space: 8 }) {
      HermeshSymbol({
        name: 'exclamationmark.circle.fill',
        sizeVp: 15,
        color: this.palette.warning,
      })
      Text(this.busyInPlaceBannerText())
        .fontSize(12)
        .fontColor(this.palette.warning)
        .layoutWeight(1)
    }
    .width('92%')
    .padding({ left: 12, right: 12, top: 8, bottom: 8 })
    .margin({ bottom: 6 })
    .backgroundColor(this.palette.warningSoft)
    .borderRadius(12)
    .border({ width: 0.5, color: this.palette.warning })
  }

  @Builder
  renderPlaceRow() {
    Scroll() {
      Row({ space: 6 }) {
        // 1. One-tap worktree toggle pill (32vp height)
        Row({ space: 5 }) {
          HermeshSymbol({
            name: this.isWorktreeBranchMode() ? 'git.branch' : 'folder',
            sizeVp: 13.5,
            color: this.palette.inkSecondary,
            strokeWidth: 1.85,
          })

          Text(this.isWorktreeBranchMode() ? L('Separate worktree') : L('Current checkout'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
            .maxLines(1)

          if (this.catalog === null || !this.catalog.isProjectGroup || this.catalog.canGroupInPlace) {
            HermeshSymbol({
              name: 'arrow.left.arrow.right',
              sizeVp: 11.5,
              color: this.palette.inkTertiary,
              strokeWidth: 1.9,
            })
          }
        }
        .height(32)
        .padding({ left: 11, right: 11 })
        .borderRadius(16)
        .backgroundColor(this.palette.surfaceElevated)
        .onClick(() => {
          this.toggleWorktreeImmediate();
        })

        // 2. (When isProjectGroup): Repositories X/Y pill (32vp)
        if (
          this.catalog !== null &&
          this.catalog.isProjectGroup &&
          this.catalog.projectGroupMembers.length > 0
        ) {
          Row({ space: 5 }) {
            HermeshSymbol({
              name: 'folder',
              sizeVp: 13,
              color: this.palette.inkSecondary,
              strokeWidth: 1.85,
            })
            Text(
              L(
                'Repositories %lld/%lld',
                this.selectedGroupMembers.length,
                this.catalog.projectGroupMembers.length
              )
            )
              .fontSize(12)
              .fontFeature('"tnum" 1')
              .fontColor(this.palette.inkSecondary)
              .maxLines(1)
            HermeshSymbol({
              name: 'chevron.down',
              sizeVp: 10.5,
              color: this.palette.inkTertiary,
              strokeWidth: 2.0,
            })
          }
          .height(32)
          .padding({ left: 11, right: 11 })
          .borderRadius(16)
          .backgroundColor(this.palette.surface)
          .border({ width: 0.5, color: this.palette.border })
          .onClick(() => {
            triggerLightHaptic();
            this.composerFocused = false;
            this.activePicker = 'group_repos';
          })
        }

        // 3. Branch pill (proportional "From " + monospace ink <branch>, 32vp)
        if (this.hasBranchPill()) {
          Row({ space: 5 }) {
            HermeshSymbol({
              name: 'git.branch',
              sizeVp: 12.5,
              color: this.palette.inkTertiary,
              strokeWidth: 1.85,
            })

            if (this.isWorktreeBranchMode() && this.formattedBranchRef().length === 0) {
              Text(L('From default branch'))
                .fontSize(12.5)
                .fontColor(this.palette.inkSecondary)
                .maxLines(1)
            } else if (this.isWorktreeBranchMode()) {
              Text() {
                if (this.branchFromPrefix().length > 0) {
                  Span(this.branchFromPrefix())
                    .fontSize(12.5)
                    .fontColor(this.palette.inkSecondary)
                }
                Span(this.formattedBranchRef())
                  .fontFamily('monospace')
                  .fontSize(12)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
                if (this.branchFromSuffix().length > 0) {
                  Span(this.branchFromSuffix())
                    .fontSize(12.5)
                    .fontColor(this.palette.inkSecondary)
                }
              }
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            } else {
              Text(this.formattedBranchRef())
                .fontFamily('monospace')
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
                .maxLines(1)
            }

            if (this.catalog !== null && (this.catalog.branches.length > 0 || this.catalog.isProjectGroup)) {
              HermeshSymbol({
                name: 'chevron.right',
                sizeVp: 11,
                color: this.palette.inkTertiary,
                strokeWidth: 2.0,
              })
            }
          }
          .height(32)
          .padding({ left: 11, right: 11 })
          .borderRadius(16)
          .backgroundColor(this.palette.surface)
          .border({ width: 0.5, color: this.palette.border })
          .onClick(() => {
            if (this.catalog !== null && (this.catalog.branches.length > 0 || this.catalog.isProjectGroup)) {
              triggerLightHaptic();
              this.composerFocused = false;
              this.branchQuery = '';
              this.activePicker = 'branch';
            }
          })
        }
      }
      .padding({ left: 18, right: 18 })
    }
    .scrollable(ScrollDirection.Horizontal)
    .scrollBar(BarState.Off)
    .width('100%')
  }

  @Builder
  renderModelButton() {
    if (!this.roleIsHer && this.readyAgentIds().length === 0 && this.signedOutAgentIds().length > 0) {
      Row({ space: 5 }) {
        Text(L('%@ · Sign in', codingAgentTitle(this.signedOutAgentIds()[0])))
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.indicatorOrange)
          .maxLines(1)
        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 11,
          color: this.palette.indicatorOrange,
          strokeWidth: 2.0,
        })
      }
      .height(36)
      .padding({ left: 11, right: 11 })
      .borderRadius(18)
      .backgroundColor(this.palette.warningSoft)
      .onClick(() => {
        this.openPrimarySignedOutLogin();
      })
    } else if (!this.roleIsHer && this.isAgentEmpty()) {
      Row({ space: 5 }) {
        Text(L('No Agent · Set up'))
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.brandAccent)
          .maxLines(1)
        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 11,
          color: this.palette.brandAccent,
          strokeWidth: 2.0,
        })
      }
      .height(36)
      .padding({ left: 11, right: 11 })
      .borderRadius(18)
      .backgroundColor(this.palette.brandAccentSoft)
      .onClick(() => {
        this.openAgentSetup();
      })
    } else {
      Row({ space: 6 }) {
        if (this.roleIsHer || this.providerId === 'her') {
          AgentLogoView({
            agentId: 'her',
            sizeVp: 17,
            isDark: this.palette.isDark,
          })
        } else if (this.providerId.length > 0) {
          AgentLogoView({
            agentId: this.providerId,
            sizeVp: 17,
            isDark: this.palette.isDark,
          })
        }

        Text(this.currentModelShortTitle())
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .constraintSize({ maxWidth: 150 })

        if (this.currentEffortChipLabel().length > 0) {
          Text(this.currentEffortChipLabel())
            .fontSize(12.5)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
        }

        HermeshSymbol({
          name: 'chevron.down',
          sizeVp: 10.5,
          color: this.palette.inkTertiary,
          strokeWidth: 2.0,
        })
      }
      .height(36)
      .padding({ left: 11, right: 11 })
      .borderRadius(18)
      .backgroundColor(this.palette.surfaceElevated)
      .onClick(() => {
        triggerLightHaptic();
        this.composerFocused = false;
        this.modelQuery = '';
        this.activePicker = 'model';
      })
    }
  }

  @Builder
  renderBottomComposer() {
    Column({ space: this.isComposerOpen() ? 6 : 2 }) {
      // Attachment thumbnails (56x56 for images) + file chips + upload spinners
      if (this.attachments.length > 0 || this.pendingUploads.length > 0) {
        Scroll() {
          Row({ space: 8 }) {
            ForEach(
              this.attachments,
              (att: AttachmentRefDto, idx: number) => {
                if (isImageMimeOrName(att.mimeType, att.name) && this.findPreviewUriForAttachment(att).length > 0) {
                  Stack({ alignContent: Alignment.TopEnd }) {
                    Image(this.findPreviewUriForAttachment(att))
                      .width(56)
                      .height(56)
                      .borderRadius(12)
                      .objectFit(ImageFit.Cover)

                    Row() {
                      HermeshSymbol({
                        name: 'xmark',
                        sizeVp: 10.5,
                        color: '#FFFFFF',
                        strokeWidth: 2.2,
                      })
                    }
                    .width(20)
                    .height(20)
                    .borderRadius(10)
                    .backgroundColor('#AA000000')
                    .justifyContent(FlexAlign.Center)
                    .margin(3)
                    .onClick(() => {
                      this.removeAttachmentAt(idx);
                    })
                  }
                  .width(56)
                  .height(56)
                } else if (isImageMimeOrName(att.mimeType, att.name)) {
                  Stack({ alignContent: Alignment.TopEnd }) {
                    Column({ space: 3 }) {
                      HermeshSymbol({
                        name: 'photo',
                        sizeVp: 18,
                        color: this.palette.inkSecondary,
                        strokeWidth: 1.8,
                      })
                      Text(att.name)
                        .fontSize(9.5)
                        .fontColor(this.palette.inkSecondary)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                        .padding({ left: 4, right: 4 })
                    }
                    .width(56)
                    .height(56)
                    .borderRadius(12)
                    .backgroundColor(this.palette.surfaceElevated)
                    .border({ width: 0.5, color: this.palette.border })
                    .justifyContent(FlexAlign.Center)

                    Row() {
                      HermeshSymbol({
                        name: 'xmark',
                        sizeVp: 10.5,
                        color: '#FFFFFF',
                        strokeWidth: 2.2,
                      })
                    }
                    .width(20)
                    .height(20)
                    .borderRadius(10)
                    .backgroundColor('#AA000000')
                    .justifyContent(FlexAlign.Center)
                    .margin(3)
                    .onClick(() => {
                      this.removeAttachmentAt(idx);
                    })
                  }
                  .width(56)
                  .height(56)
                } else {
                  Row({ space: 6 }) {
                    HermeshSymbol({
                      name: 'doc',
                      sizeVp: 13.5,
                      color: this.palette.inkSecondary,
                      strokeWidth: 1.8,
                    })
                    Text(att.name)
                      .fontSize(12)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.ink)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .constraintSize({ maxWidth: 140 })
                    Text(formatByteSize(att.sizeBytes))
                      .fontSize(11)
                      .fontFeature('"tnum" 1')
                      .fontColor(this.palette.inkTertiary)
                    Row() {
                      HermeshSymbol({
                        name: 'xmark',
                        sizeVp: 11,
                        color: this.palette.inkSecondary,
                        strokeWidth: 2.0,
                      })
                    }
                    .width(20)
                    .height(20)
                    .justifyContent(FlexAlign.Center)
                    .onClick(() => {
                      this.removeAttachmentAt(idx);
                    })
                  }
                  .height(32)
                  .padding({ left: 10, right: 6 })
                  .borderRadius(16)
                  .backgroundColor(this.palette.surfaceElevated)
                  .border({ width: 0.5, color: this.palette.border })
                }
              },
              (att: AttachmentRefDto, idx: number) => `att-${idx}-${att.blobSha256}-${att.name}`
            )

            ForEach(
              this.pendingUploads,
              (up: PendingUploadDto) => {
                if (up.imageUri.length > 0 || isImageMimeOrName(up.mimeType, up.name)) {
                  Stack() {
                    if (up.imageUri.length > 0) {
                      Image(up.imageUri)
                        .width(56)
                        .height(56)
                        .borderRadius(12)
                        .objectFit(ImageFit.Cover)
                        .opacity(0.55)
                    } else {
                      Row()
                        .width(56)
                        .height(56)
                        .borderRadius(12)
                        .backgroundColor(this.palette.surfaceElevated)
                    }

                    LoadingProgress()
                      .width(22)
                      .height(22)
                      .color(this.palette.brandAccent)
                  }
                  .width(56)
                  .height(56)
                  .borderRadius(12)
                  .backgroundColor(this.palette.surfaceElevated)
                } else {
                  Row({ space: 6 }) {
                    LoadingProgress()
                      .width(14)
                      .height(14)
                      .color(this.palette.inkSecondary)
                    Text(up.name)
                      .fontSize(12)
                      .fontColor(this.palette.inkSecondary)
                      .maxLines(1)
                      .constraintSize({ maxWidth: 120 })
                    Text(formatByteSize(up.sizeBytes))
                      .fontSize(11)
                      .fontFeature('"tnum" 1')
                      .fontColor(this.palette.inkTertiary)
                    Row() {
                      HermeshSymbol({
                        name: 'xmark',
                        sizeVp: 11,
                        color: this.palette.inkTertiary,
                        strokeWidth: 2.0,
                      })
                    }
                    .width(20)
                    .height(20)
                    .justifyContent(FlexAlign.Center)
                    .onClick(() => {
                      this.removePendingUploadById(up.id);
                    })
                  }
                  .height(32)
                  .padding({ left: 10, right: 6 })
                  .borderRadius(16)
                  .backgroundColor(this.palette.surfaceElevated)
                }
              },
              (up: PendingUploadDto) => `pend-${up.id}`
            )
          }
          .padding({ left: 4, right: 4, top: 4 })
        }
        .scrollable(ScrollDirection.Horizontal)
        .scrollBar(BarState.Off)
        .width('100%')
      }

      TextArea({
        text: this.draftText,
        placeholder: this.composerPlaceholder(),
      })
        .width('100%')
        .constraintSize({
          minHeight: this.isComposerOpen() ? 64 : 36,
          maxHeight: 152,
        })
        .fontSize(15)
        .fontColor(this.palette.ink)
        .backgroundColor('transparent')
        .enabled(!this.isAgentEmpty())
        .padding({ left: 8, right: 8, top: this.isComposerOpen() ? 6 : 4, bottom: 2 })
        .animation({ duration: 180, curve: Curve.EaseOut })
        .onEditChange((editing: boolean) => {
          this.composerFocused = editing;
        })
        .onChange((val: string) => {
          this.draftText = val;
          this.persistNewDraft();
        })

      Row({ space: 6 }) {
        // Plus Photos & Files + Permission Mode button (36x36, disabled in Demo Mode)
        Row() {
          HermeshSymbol({
            name: 'plus',
            sizeVp: 17,
            color: this.palette.ink,
            strokeWidth: 2.0,
          })
        }
        .width(36)
        .height(36)
        .borderRadius(18)
        .backgroundColor(this.palette.surfaceElevated)
        .justifyContent(FlexAlign.Center)
        .opacity(AppStore.instance.isDemo ? 0.4 : 1.0)
        .enabled(!AppStore.instance.isDemo)
        .accessibilityDescription(L('Add Photos or Files'))
        .onClick(() => {
          triggerLightHaptic();
          this.composerFocused = false;
          this.activePicker = 'attach';
        })

        // Model button ([AgentLogo(17) + modelShortName + effort + chevron.down]) in both Agent & Her modes
        this.renderModelButton()

        Blank()

        // 36x36 circular send arrow.up button in brandAccent
        Row() {
          HermeshSymbol({
            name: 'arrow.up',
            sizeVp: 17,
            color: '#FFFFFF',
            strokeWidth: 2.2,
          })
        }
        .width(36)
        .height(36)
        .borderRadius(18)
        .backgroundColor(this.palette.brandAccent)
        .justifyContent(FlexAlign.Center)
        .opacity(this.canSend() ? 1.0 : 0.4)
        .enabled(this.canSend())
        .accessibilityDescription(L('Send'))
        .onClick(() => {
          this.handleSend();
        })
      }
      .width('100%')
    }
    .width('94%')
    .constraintSize({ maxWidth: 680 })
    .padding(6)
    .margin({ bottom: 12 })
    .backgroundColor(this.palette.surface)
    .borderRadius(24)
    .opacity(this.isAgentEmpty() ? 0.76 : 1.0)
    .border({
      width: this.composerFocused && !this.isAgentEmpty() ? 1.25 : 0.75,
      color: this.composerBorderColor(),
    })
    .shadow({
      radius: this.composerFocused && !this.isAgentEmpty() ? 22 : 16,
      color: this.composerShadowColor(),
      offsetX: 0,
      offsetY: 5,
    })
    .animation({ duration: 180, curve: Curve.EaseOut })
  }

  @Builder
  renderProjectPickerModal() {
    Column() {
      Column({ space: 12 }) {
        this.renderSheetGrabber()

        Row() {
          Text(
            L(
              'Projects on %@',
              this.currentMachine() !== null ? this.currentMachine()!.name : this.machineId
            )
          )
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)

          Row() {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 13,
              color: this.palette.inkSecondary,
              strokeWidth: 2.1,
            })
          }
          .width(30)
          .height(30)
          .borderRadius(15)
          .backgroundColor(this.palette.fill2)
          .justifyContent(FlexAlign.Center)
          .accessibilityDescription(L('Close'))
          .onClick(() => {
            triggerLightHaptic();
            this.activePicker = '';
          })
        }
        .width('100%')
        .padding({ left: 4, right: 2 })

        Scroll() {
          Column({ space: 12 }) {
            Column({ space: 0 }) {
              ForEach(
                this.projectsOnCurrentMachine(),
                (proj: ProjectDto, idx: number) => {
                  if (idx > 0) {
                    Row()
                      .width('100%')
                      .height(0.5)
                      .backgroundColor(this.palette.separator)
                      .margin({ left: 46 })
                  }
                  Row({ space: 12 }) {
                    FolderBadgeIconView({
                      sizeVp: 22,
                      color: this.palette.brandAccent,
                      badge: proj.isGroup ? '' : (proj.repoUrl.length > 0 || proj.useWorktree ? 'git' : ''),
                      cutoutHex: this.palette.surface,
                    })

                    Column({ space: 2 }) {
                      Text(proj.projectId)
                        .fontSize(14.5)
                        .fontWeight(proj.isGroup ? FontWeight.Bold : FontWeight.Medium)
                        .fontColor(this.palette.ink)
                      if (proj.isGroup) {
                        Text(L('Project group of %lld repositories', proj.memberIds.length))
                          .fontSize(11.5)
                          .fontFeature('"tnum" 1')
                          .fontColor(this.palette.inkSecondary)
                      } else if (proj.path.length > 0) {
                        Text(proj.path)
                          .fontFamily('monospace')
                          .fontSize(11)
                          .fontColor(this.palette.inkTertiary)
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                      }
                    }
                    .alignItems(HorizontalAlign.Start)
                    .layoutWeight(1)

                    if (this.projectId === proj.projectId) {
                      HermeshSymbol({
                        name: 'checkmark',
                        sizeVp: 15,
                        color: this.palette.brandAccent,
                        strokeWidth: 2.2,
                      })
                    }
                  }
                  .width('100%')
                  .padding({ left: 14, right: 14, top: 11, bottom: 11 })
                  .onClick(() => {
                    this.selectProjectOnCurrentMachine(proj.projectId);
                  })
                },
                (proj: ProjectDto, idx: number) => `pk-prj-${idx}-${this.machineId}-${proj.projectId}-${this.projectId}`
              )

              if (this.projectsOnCurrentMachine().length > 0) {
                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ left: 46 })
              }

              // Temporary Workspace (SCRATCH_PROJECT)
              Row({ space: 12 }) {
                FolderBadgeIconView({
                  sizeVp: 22,
                  color: this.palette.inkSecondary,
                  badge: '',
                  cutoutHex: this.palette.surface,
                })

                Text(L('Temporary Workspace'))
                  .fontSize(14.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
                  .layoutWeight(1)

                if (this.projectId === SCRATCH_PROJECT || this.projectId.length === 0) {
                  HermeshSymbol({
                    name: 'checkmark',
                    sizeVp: 15,
                    color: this.palette.brandAccent,
                    strokeWidth: 2.2,
                  })
                }
              }
              .width('100%')
              .padding({ left: 14, right: 14, top: 12, bottom: 12 })
              .onClick(() => {
                this.selectProjectOnCurrentMachine(SCRATCH_PROJECT);
              })
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.borderSubtle })
            .clip(true)

            Column({ space: 0 }) {
              Row({ space: 10 }) {
                HermeshSymbol({
                  name: 'plus',
                  sizeVp: 15,
                  color: this.palette.brandAccent,
                  strokeWidth: 2.0,
                })
                Text(L('Add Project…'))
                  .fontSize(14.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.brandAccent)
                  .layoutWeight(1)
              }
              .width('100%')
              .padding({ left: 14, right: 14, top: 12, bottom: 12 })
              .opacity(
                this.currentMachine() === null ||
                  this.currentMachine()!.online ||
                  this.currentMachine()!.local
                  ? 1.0
                  : 0.45
              )
              .enabled(
                this.currentMachine() === null ||
                  this.currentMachine()!.online ||
                  this.currentMachine()!.local
              )
              .onClick(() => {
                triggerLightHaptic();
                this.activePicker = '';
                AppStore.instance.openSheet(createSheetEntry('AddProject', '', this.machineId));
              })

              Row()
                .width('100%')
                .height(0.5)
                .backgroundColor(this.palette.separator)
                .margin({ left: 39 })

              Row({ space: 10 }) {
                HermeshSymbol({
                  name: 'folder',
                  sizeVp: 15,
                  color: this.palette.brandAccent,
                  strokeWidth: 1.9,
                })
                Text(L('New Project Group…'))
                  .fontSize(14.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.brandAccent)
                  .layoutWeight(1)
              }
              .width('100%')
              .padding({ left: 14, right: 14, top: 12, bottom: 12 })
              .opacity(
                this.currentMachine() === null ||
                  this.currentMachine()!.online ||
                  this.currentMachine()!.local
                  ? 1.0
                  : 0.45
              )
              .enabled(
                this.currentMachine() === null ||
                  this.currentMachine()!.online ||
                  this.currentMachine()!.local
              )
              .onClick(() => {
                triggerLightHaptic();
                this.activePicker = '';
                AppStore.instance.openSheet(createSheetEntry('AddGroup', '', this.machineId));
              })
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.borderSubtle })
            .clip(true)
          }
          .width('100%')
        }
        .width('100%')
        .constraintSize({ maxHeight: 440 })
        .scrollBar(BarState.Off)
        .align(Alignment.Top)
      }
      .width('100%')
      .constraintSize({ maxWidth: 540 })
      .padding({ left: 16, right: 16, top: 10, bottom: 24 })
      .backgroundColor(this.palette.bg)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5, left: 0.5, right: 0.5 }, color: this.palette.border })
      .shadow({ radius: 28, color: '#33000000', offsetX: 0, offsetY: -6 })
      .onClick(() => {})
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#52000000')
    .justifyContent(FlexAlign.End)
    .onClick(() => {
      this.activePicker = '';
    })
  }

  @Builder
  renderEnvironmentPickerModal() {
    Column() {
      Column({ space: 12 }) {
        this.renderSheetGrabber()

        Row() {
          Text(L('Environment'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Blank()
          Row() {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 13,
              color: this.palette.inkSecondary,
              strokeWidth: 2.1,
            })
          }
          .width(30)
          .height(30)
          .borderRadius(15)
          .backgroundColor(this.palette.fill2)
          .justifyContent(FlexAlign.Center)
          .accessibilityDescription(L('Close'))
          .onClick(() => {
            triggerLightHaptic();
            this.activePicker = '';
          })
        }
        .width('100%')
        .padding({ left: 4, right: 2 })

        Scroll() {
          Column({ space: 12 }) {
            Column({ space: 0 }) {
              ForEach(
                this.environmentPickerMachines(),
                (m: MachineDto, idx: number) => {
                  if (idx > 0) {
                    Row()
                      .width('100%')
                      .height(0.5)
                      .backgroundColor(this.palette.separator)
                      .margin({ left: 58 })
                  }
                  Row({ space: 12 }) {
                    EnvironmentBadgeView({
                      platform: m.platform,
                      machineName: m.name,
                      online: m.online || m.local,
                      sizeVp: 34,
                      tiled: true,
                      showDot: true,
                      isDark: this.palette.isDark,
                    })

                    Column({ space: 2 }) {
                      Text(m.name)
                        .fontSize(14.5)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.palette.ink)
                      Text(
                        m.online || m.local
                          ? m.paused
                            ? L('Paused')
                            : L('Online')
                          : L('Offline')
                      )
                        .fontSize(12)
                        .fontColor(this.palette.inkSecondary)
                    }
                    .alignItems(HorizontalAlign.Start)
                    .layoutWeight(1)

                    if (this.machineId === m.machineId) {
                      HermeshSymbol({
                        name: 'checkmark',
                        sizeVp: 15,
                        color: this.palette.brandAccent,
                        strokeWidth: 2.2,
                      })
                    }
                  }
                  .width('100%')
                  .padding({ left: 14, right: 14, top: 10, bottom: 10 })
                  .onClick(() => {
                    if (this.isHerEnvironmentPicker()) {
                      this.selectHerEnvironment(m.machineId);
                    } else {
                      this.selectAgentEnvironment(m.machineId);
                    }
                  })
                },
                (m: MachineDto, idx: number) =>
                  `env-pk-${idx}-${this.isHerEnvironmentPicker()}-${m.machineId}-${m.online}-${this.machineId}`
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.borderSubtle })
            .clip(true)

            if (!this.isHerEnvironmentPicker()) {
              Row({ space: 10 }) {
                HermeshSymbol({
                  name: 'plus',
                  sizeVp: 15,
                  color: this.palette.brandAccent,
                  strokeWidth: 2.0,
                })
                Text(L('Add Environment…'))
                  .fontSize(14.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.brandAccent)
                  .layoutWeight(1)
              }
              .width('100%')
              .padding({ left: 14, right: 14, top: 12, bottom: 12 })
              .backgroundColor(this.palette.surface)
              .borderRadius(16)
              .border({ width: 0.5, color: this.palette.borderSubtle })
              .onClick(() => {
                triggerLightHaptic();
                this.activePicker = '';
                AppStore.instance.openSheet(createSheetEntry('AddMachine'));
              })
            }
          }
          .width('100%')
        }
        .width('100%')
        .constraintSize({ maxHeight: 400 })
        .scrollBar(BarState.Off)
        .align(Alignment.Top)
      }
      .width('100%')
      .constraintSize({ maxWidth: 540 })
      .padding({ left: 16, right: 16, top: 10, bottom: 24 })
      .backgroundColor(this.palette.bg)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5, left: 0.5, right: 0.5 }, color: this.palette.border })
      .shadow({ radius: 28, color: '#33000000', offsetX: 0, offsetY: -6 })
      .onClick(() => {})
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#52000000')
    .justifyContent(FlexAlign.End)
    .onClick(() => {
      this.activePicker = '';
    })
  }

  @Builder
  renderGroupReposModal() {
    Column() {
      Column({ space: 12 }) {
        this.renderSheetGrabber()

        Row() {
          Text(L('Repositories in This Session'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .layoutWeight(1)

          Row() {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 13,
              color: this.palette.inkSecondary,
              strokeWidth: 2.1,
            })
          }
          .width(30)
          .height(30)
          .borderRadius(15)
          .backgroundColor(this.palette.fill2)
          .justifyContent(FlexAlign.Center)
          .accessibilityDescription(L('Close'))
          .onClick(() => {
            triggerLightHaptic();
            this.activePicker = '';
          })
        }
        .width('100%')
        .padding({ left: 4, right: 2 })

        if (this.catalog !== null && this.catalog.projectGroupMembers.length > 0) {
          Scroll() {
            Column({ space: 0 }) {
              ForEach(
                this.catalog.projectGroupMembers,
                (mem: ComposerProjectMemberDto, idx: number) => {
                  if (idx > 0) {
                    Row()
                      .width('100%')
                      .height(0.5)
                      .backgroundColor(this.palette.separator)
                      .margin({ left: 46 })
                  }
                  Row({ space: 12 }) {
                    FolderBadgeIconView({
                      sizeVp: 21,
                      color: this.palette.brandAccent,
                      badge: 'git',
                      cutoutHex: this.palette.surface,
                    })

                    Column({ space: 2 }) {
                      Text(mem.projectId)
                        .fontSize(14.5)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.palette.ink)
                      if (mem.path.length > 0) {
                        Text(mem.path)
                          .fontFamily('monospace')
                          .fontSize(11)
                          .fontColor(this.palette.inkTertiary)
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                      }
                    }
                    .alignItems(HorizontalAlign.Start)
                    .layoutWeight(1)

                    if (this.selectedGroupMembers.includes(mem.projectId)) {
                      HermeshSymbol({
                        name: 'checkmark',
                        sizeVp: 15,
                        color: this.palette.brandAccent,
                        strokeWidth: 2.2,
                      })
                    }
                  }
                  .width('100%')
                  .padding({ left: 14, right: 14, top: 11, bottom: 11 })
                  .opacity(
                    this.selectedGroupMembers.includes(mem.projectId) && this.selectedGroupMembers.length <= 1
                      ? 0.65
                      : 1.0
                  )
                  .onClick(() => {
                    this.toggleGroupMember(mem.projectId);
                  })
                },
                (mem: ComposerProjectMemberDto, idx: number) =>
                  `grp-repo-${idx}-${mem.projectId}-${this.selectedGroupMembers.includes(mem.projectId)}-${this.selectedGroupMembers.length}`
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.borderSubtle })
            .clip(true)
          }
          .width('100%')
          .constraintSize({ maxHeight: 380 })
          .scrollBar(BarState.Off)
          .align(Alignment.Top)
        }
      }
      .width('100%')
      .constraintSize({ maxWidth: 540 })
      .padding({ left: 16, right: 16, top: 10, bottom: 24 })
      .backgroundColor(this.palette.bg)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5, left: 0.5, right: 0.5 }, color: this.palette.border })
      .shadow({ radius: 28, color: '#33000000', offsetX: 0, offsetY: -6 })
      .onClick(() => {})
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#52000000')
    .justifyContent(FlexAlign.End)
    .onClick(() => {
      this.activePicker = '';
    })
  }

  @Builder
  renderModelPickerModal() {
    Column() {
      Column({ space: 12 }) {
        this.renderSheetGrabber()

        Row() {
          Text(L('Model'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Blank()
          Row() {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 13,
              color: this.palette.inkSecondary,
              strokeWidth: 2.1,
            })
          }
          .width(30)
          .height(30)
          .borderRadius(15)
          .backgroundColor(this.palette.fill2)
          .justifyContent(FlexAlign.Center)
          .accessibilityDescription(L('Close'))
          .onClick(() => {
            triggerLightHaptic();
            this.activePicker = '';
          })
        }
        .width('100%')
        .padding({ left: 4, right: 2 })

        // Search input bar
        Row({ space: 8 }) {
          HermeshSymbol({
            name: 'magnifyingglass',
            sizeVp: 15,
            color: this.palette.inkSecondary,
            strokeWidth: 1.85,
          })

          TextInput({ text: this.modelQuery, placeholder: L('Search models or Agents') })
            .layoutWeight(1)
            .height(38)
            .fontSize(14)
            .fontColor(this.palette.ink)
            .backgroundColor('transparent')
            .padding({ left: 0, right: 0 })
            .onChange((v: string) => {
              this.modelQuery = v;
            })

          if (this.modelQuery.length > 0) {
            Row() {
              HermeshSymbol({
                name: 'xmark.circle.fill',
                sizeVp: 16,
                color: this.palette.inkTertiary,
              })
            }
            .width(24)
            .height(24)
            .justifyContent(FlexAlign.Center)
            .onClick(() => {
              this.modelQuery = '';
            })
          }
        }
        .width('100%')
        .padding({ left: 12, right: 8 })
        .backgroundColor(this.palette.surface)
        .borderRadius(12)
        .border({ width: 0.5, color: this.palette.borderSubtle })

        // Concentric Segmented Capsule Track (`ThinkingSlider`: surfaceElevated track padding(3) borderRadius(11) + elevated surface active thumb with shadow)
        if (this.modelQuery.trim().length === 0 && this.activeReasoningChoices().length > 1) {
          Column({ space: 10 }) {
            Row({ space: 6 }) {
              HermeshSymbol({
                name: 'gauge',
                sizeVp: 15,
                color: this.palette.inkSecondary,
                strokeWidth: 1.85,
              })
              Text(L('Reasoning Effort'))
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
            }
            .width('100%')

            Row({ space: 2 }) {
              ForEach(
                this.activeReasoningChoices(),
                (ch: ComposerReasoningChoiceDto) => {
                  Row() {
                    Text(reasoningLevelTitle(ch.id, ch.label))
                      .fontSize(13)
                      .fontWeight(this.reasoningEffort === ch.id ? FontWeight.Bold : FontWeight.Regular)
                      .fontColor(this.reasoningEffort === ch.id ? this.palette.ink : this.palette.inkSecondary)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                  }
                  .layoutWeight(1)
                  .height(32)
                  .borderRadius(8.5)
                  .backgroundColor(this.reasoningEffort === ch.id ? this.thinkingThumbBg() : 'transparent')
                  .border({
                    width: this.reasoningEffort === ch.id ? 0.5 : 0,
                    color: this.palette.border,
                  })
                  .shadow(
                    this.reasoningEffort === ch.id
                      ? {
                          radius: 6,
                          color: this.palette.isDark ? '#45000000' : '#1A000000',
                          offsetX: 0,
                          offsetY: 2,
                        }
                      : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
                  )
                  .justifyContent(FlexAlign.Center)
                  .animation({ duration: 180, curve: Curve.EaseOut })
                  .onClick(() => {
                    this.selectReasoningEffort(ch.id);
                  })
                },
                (ch: ComposerReasoningChoiceDto) => `eff-${ch.id}-${this.reasoningEffort}`
              )
            }
            .width('100%')
            .padding(3)
            .borderRadius(11)
            .backgroundColor(this.palette.surfaceElevated)
          }
          .width('100%')
          .padding(14)
          .backgroundColor(this.palette.surface)
          .borderRadius(16)
          .border({ width: 0.5, color: this.palette.borderSubtle })
        }

        Scroll() {
          Column({ space: 16 }) {
            if (this.catalog === null || this.catalog.providers.length === 0) {
              Text(L('No models on %@ yet', this.catalog !== null ? this.catalog.machineName : this.machineId))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
                .padding(14)
            } else if (this.filteredProviderSections().length === 0) {
              Text(L('No matching models'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
                .padding(14)
            } else {
              ForEach(
                this.filteredProviderSections(),
                (sec: ProviderModelSectionDto) => {
                  Column({ space: 6 }) {
                    Row({ space: 7 }) {
                      AgentLogoView({
                        agentId: sec.provider.instanceId,
                        sizeVp: 18,
                        isDark: this.palette.isDark,
                      })
                      Text(sec.provider.displayName)
                        .fontSize(13)
                        .fontWeight(FontWeight.Bold)
                        .fontColor(this.palette.inkSecondary)
                      if (this.providerStatusBadge(sec.provider).length > 0) {
                        Text(this.providerStatusBadge(sec.provider))
                          .fontSize(11)
                          .fontColor(
                            !sec.provider.installed || !sec.provider.authenticated
                              ? this.palette.warning
                              : this.palette.inkTertiary
                          )
                          .backgroundColor(
                            !sec.provider.installed || !sec.provider.authenticated
                              ? this.palette.warningSoft
                              : this.palette.surfaceElevated
                          )
                          .borderRadius(6)
                          .padding({ left: 6, right: 6, top: 2, bottom: 2 })
                      }
                    }
                    .width('100%')
                    .padding({ left: 8 })

                    Column({ space: 0 }) {
                      ForEach(
                        sec.models,
                        (m: ComposerModelDto, idx: number) => {
                          if (idx > 0) {
                            Row()
                              .width('100%')
                              .height(0.5)
                              .backgroundColor(this.palette.separator)
                              .margin({ left: 14 })
                          }
                          Row({ space: 8 }) {
                            Text(m.name)
                              .fontSize(14.5)
                              .fontColor(this.palette.ink)
                              .layoutWeight(1)

                            if (m.isDefault) {
                              Text(L('Default'))
                                .fontSize(11.5)
                                .fontColor(this.palette.inkTertiary)
                            } else if (m.badge.length > 0) {
                              Text(L('New'))
                                .fontSize(11.5)
                                .fontWeight(FontWeight.Medium)
                                .fontColor(this.palette.brandAccent)
                            }

                            if (this.providerId === sec.provider.instanceId && this.modelSlug === m.slug) {
                              HermeshSymbol({
                                name: 'checkmark',
                                sizeVp: 14.5,
                                color: this.palette.brandAccent,
                                strokeWidth: 2.2,
                              })
                            }
                          }
                          .width('100%')
                          .padding({ left: 14, right: 14, top: 11, bottom: 11 })
                          .opacity(
                            this.roleIsHer || (sec.provider.installed && sec.provider.authenticated) ? 1.0 : 0.6
                          )
                          .onClick(() => {
                            if (!this.roleIsHer && (!sec.provider.installed || !sec.provider.authenticated)) {
                              this.activePicker = '';
                              this.openAgentLogin(sec.provider.instanceId);
                              return;
                            }
                            this.selectProviderModel(sec.provider, m);
                          })
                        },
                        (m: ComposerModelDto, idx: number) =>
                          `mdl-${idx}-${sec.provider.instanceId}-${m.slug}-${this.providerId}-${this.modelSlug}`
                      )
                    }
                    .width('100%')
                    .backgroundColor(this.palette.surface)
                    .borderRadius(16)
                    .border({ width: 0.5, color: this.palette.borderSubtle })
                    .clip(true)
                  }
                  .width('100%')
                  .alignItems(HorizontalAlign.Start)
                },
                (sec: ProviderModelSectionDto) =>
                  `prov-${sec.provider.instanceId}-${sec.models.length}-${this.providerId}-${this.modelSlug}`
              )
            }
          }
          .width('100%')
          .padding({ bottom: 6 })
        }
        .width('100%')
        .constraintSize({ maxHeight: 380 })
        .scrollBar(BarState.Off)
        .align(Alignment.Top)
      }
      .width('100%')
      .constraintSize({ maxWidth: 540 })
      .padding({ left: 16, right: 16, top: 10, bottom: 24 })
      .backgroundColor(this.palette.bg)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5, left: 0.5, right: 0.5 }, color: this.palette.border })
      .shadow({ radius: 28, color: '#33000000', offsetX: 0, offsetY: -6 })
      .onClick(() => {})
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#52000000')
    .justifyContent(FlexAlign.End)
    .onClick(() => {
      this.activePicker = '';
    })
  }

  @Builder
  renderBranchPickerModal() {
    Column() {
      Column({ space: 12 }) {
        this.renderSheetGrabber()

        Row() {
          Text(this.useWorktree ? L('Base branch') : L('Branch to work on'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Blank()
          Row() {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 13,
              color: this.palette.inkSecondary,
              strokeWidth: 2.1,
            })
          }
          .width(30)
          .height(30)
          .borderRadius(15)
          .backgroundColor(this.palette.fill2)
          .justifyContent(FlexAlign.Center)
          .accessibilityDescription(L('Close'))
          .onClick(() => {
            triggerLightHaptic();
            this.saveRememberedChoice();
            this.activePicker = '';
          })
        }
        .width('100%')
        .padding({ left: 4, right: 2 })

        if (this.useWorktree) {
          Row({ space: 10 }) {
            Column({ space: 2 }) {
              Text(L('Start from remote'))
                .fontSize(14)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
              Text(L('Fetches the latest commits first, then branches from them'))
                .fontSize(12)
                .fontColor(this.palette.inkSecondary)
            }
            .alignItems(HorizontalAlign.Start)
            .layoutWeight(1)

            Toggle({ type: ToggleType.Switch, isOn: this.fromRemote })
              .selectedColor(this.palette.brandAccent)
              .onChange((isOn: boolean) => {
                this.fromRemote = isOn;
                this.saveRememberedChoice();
              })
          }
          .width('100%')
          .padding({ left: 14, right: 14, top: 11, bottom: 11 })
          .borderRadius(16)
          .backgroundColor(this.palette.surface)
          .border({ width: 0.5, color: this.palette.borderSubtle })
        } else if (this.busyInPlaceBannerText().length > 0) {
          Row({ space: 8 }) {
            HermeshSymbol({
              name: 'exclamationmark.circle.fill',
              sizeVp: 15,
              color: this.palette.warning,
            })
            Text(this.busyInPlaceBannerText())
              .fontSize(12)
              .fontColor(this.palette.warning)
              .layoutWeight(1)
          }
          .width('100%')
          .padding(12)
          .backgroundColor(this.palette.warningSoft)
          .borderRadius(14)
          .border({ width: 0.5, color: this.palette.warning })
        }

        // Branch search bar
        Row({ space: 8 }) {
          HermeshSymbol({
            name: 'magnifyingglass',
            sizeVp: 15,
            color: this.palette.inkSecondary,
            strokeWidth: 1.85,
          })

          TextInput({ text: this.branchQuery, placeholder: L('Search branches') })
            .layoutWeight(1)
            .height(38)
            .fontSize(14)
            .fontColor(this.palette.ink)
            .backgroundColor('transparent')
            .padding({ left: 0, right: 0 })
            .onChange((v: string) => {
              this.branchQuery = v;
            })

          if (this.branchQuery.length > 0) {
            Row() {
              HermeshSymbol({
                name: 'xmark.circle.fill',
                sizeVp: 16,
                color: this.palette.inkTertiary,
              })
            }
            .width(24)
            .height(24)
            .justifyContent(FlexAlign.Center)
            .onClick(() => {
              this.branchQuery = '';
            })
          }
        }
        .width('100%')
        .padding({ left: 12, right: 8 })
        .backgroundColor(this.palette.surface)
        .borderRadius(12)
        .border({ width: 0.5, color: this.palette.borderSubtle })

        Scroll() {
          Column({ space: 0 }) {
            if (this.useWorktree && this.catalog !== null && this.catalog.isProjectGroup) {
              Row({ space: 10 }) {
                HermeshSymbol({
                  name: 'git.branch',
                  sizeVp: 14,
                  color: this.palette.inkSecondary,
                  strokeWidth: 1.85,
                })

                Column({ space: 2 }) {
                  Text(L('Default Branch'))
                    .fontSize(14)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.ink)
                  Text(L('Each repository from its own default base branch'))
                    .fontSize(11.5)
                    .fontColor(this.palette.inkSecondary)
                }
                .alignItems(HorizontalAlign.Start)
                .layoutWeight(1)

                if (this.baseRef.length === 0) {
                  HermeshSymbol({
                    name: 'checkmark',
                    sizeVp: 14.5,
                    color: this.palette.brandAccent,
                    strokeWidth: 2.2,
                  })
                }
              }
              .width('100%')
              .padding({ left: 14, right: 14, top: 11, bottom: 11 })
              .onClick(() => {
                triggerLightHaptic();
                this.baseRef = '';
                this.saveRememberedChoice();
                this.activePicker = '';
              })

              if (this.filteredBranches().length > 0) {
                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ left: 38 })
              }
            }

            if (this.filteredBranches().length === 0) {
              Text(L('No matching branches'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
                .padding(14)
                .width('100%')
            } else {
              ForEach(
                this.filteredBranches(),
                (br: ComposerBranchDto, idx: number) => {
                  if (idx > 0) {
                    Row()
                      .width('100%')
                      .height(0.5)
                      .backgroundColor(this.palette.separator)
                      .margin({ left: 38 })
                  }
                  Row({ space: 10 }) {
                    HermeshSymbol({
                      name: 'git.branch',
                      sizeVp: 14,
                      color: this.palette.inkSecondary,
                      strokeWidth: 1.85,
                    })
                    Text(br.name)
                      .fontFamily('monospace')
                      .fontSize(14)
                      .fontColor(this.palette.ink)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .layoutWeight(1)
                    if (br.isDefault) {
                      Text(L('Default'))
                        .fontSize(11.5)
                        .fontColor(this.palette.inkTertiary)
                    }
                    if (
                      this.effectiveBranchDisplayName() === br.name &&
                      (this.catalog === null || !this.catalog.isProjectGroup || this.baseRef.length > 0)
                    ) {
                      HermeshSymbol({
                        name: 'checkmark',
                        sizeVp: 14.5,
                        color: this.palette.brandAccent,
                        strokeWidth: 2.2,
                      })
                    }
                  }
                  .width('100%')
                  .padding({ left: 14, right: 14, top: 11, bottom: 11 })
                  .opacity(!this.useWorktree && this.busyInPlaceBannerText().length > 0 && !br.isDefault ? 0.45 : 1.0)
                  .onClick(() => {
                    if (!this.useWorktree && this.busyInPlaceBannerText().length > 0 && !br.isDefault) {
                      return;
                    }
                    triggerLightHaptic();
                    this.baseRef = br.name;
                    this.saveRememberedChoice();
                    this.activePicker = '';
                  })
                },
                (br: ComposerBranchDto, idx: number) =>
                  `br-${idx}-${br.name}-${this.baseRef}-${this.effectiveBranchDisplayName()}`
              )
            }
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(16)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .clip(true)
        }
        .width('100%')
        .constraintSize({ maxHeight: 340 })
        .scrollBar(BarState.Off)
        .align(Alignment.Top)
      }
      .width('100%')
      .constraintSize({ maxWidth: 540 })
      .padding({ left: 16, right: 16, top: 10, bottom: 24 })
      .backgroundColor(this.palette.bg)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5, left: 0.5, right: 0.5 }, color: this.palette.border })
      .shadow({ radius: 28, color: '#33000000', offsetX: 0, offsetY: -6 })
      .onClick(() => {})
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#52000000')
    .justifyContent(FlexAlign.End)
    .onClick(() => {
      this.activePicker = '';
    })
  }

  @Builder
  renderAttachPickerModal() {
    Column() {
      Column({ space: 14 }) {
        this.renderSheetGrabber()

        Row() {
          Text(L('Add Photos or Files'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Blank()
          Row() {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 13,
              color: this.palette.inkSecondary,
              strokeWidth: 2.1,
            })
          }
          .width(30)
          .height(30)
          .borderRadius(15)
          .backgroundColor(this.palette.fill2)
          .justifyContent(FlexAlign.Center)
          .accessibilityDescription(L('Close'))
          .onClick(() => {
            triggerLightHaptic();
            this.activePicker = '';
          })
        }
        .width('100%')
        .padding({ left: 4, right: 2 })

        Scroll() {
          Column({ space: 16 }) {
            Row({ space: 10 }) {
              Column({ space: 10 }) {
                HermeshSymbol({
                  name: 'photo',
                  sizeVp: 22,
                  color: this.palette.brandAccent,
                  strokeWidth: 1.85,
                })
                Text(L('Photos'))
                  .fontSize(15)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
              }
              .layoutWeight(1)
              .padding(15)
              .borderRadius(16)
              .backgroundColor(this.palette.surface)
              .border({ width: 0.5, color: this.palette.borderSubtle })
              .alignItems(HorizontalAlign.Start)
              .onClick(() => {
                triggerLightHaptic();
                this.pickAndUploadAttachments(true);
              })

              Column({ space: 10 }) {
                HermeshSymbol({
                  name: 'folder',
                  sizeVp: 22,
                  color: this.palette.brandAccent,
                  strokeWidth: 1.85,
                })
                Text(L('Files'))
                  .fontSize(15)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
              }
              .layoutWeight(1)
              .padding(15)
              .borderRadius(16)
              .backgroundColor(this.palette.surface)
              .border({ width: 0.5, color: this.palette.borderSubtle })
              .alignItems(HorizontalAlign.Start)
              .onClick(() => {
                triggerLightHaptic();
                this.pickAndUploadAttachments(false);
              })
            }
            .width('100%')

            // Permission Mode inset grouped card inside AttachSheet (matching iOS AttachSheet)
            Column({ space: 6 }) {
              Text(L('Permission mode'))
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 12 })

              Column({ space: 0 }) {
                ForEach(
                  RUNTIME_MODES,
                  (spec: RuntimeModeSpec, idx: number) => {
                    if (idx > 0) {
                      Row()
                        .width('100%')
                        .height(0.5)
                        .backgroundColor(this.palette.separator)
                        .margin({ left: 40 })
                    }
                    Row({ space: 10 }) {
                      Row() {
                        if (this.runtimeMode === spec.id) {
                          HermeshSymbol({
                            name: 'checkmark',
                            sizeVp: 14.5,
                            color: this.palette.brandAccent,
                            strokeWidth: 2.2,
                          })
                        }
                      }
                      .width(16)
                      .height(18)
                      .justifyContent(FlexAlign.Center)
                      .margin({ top: 1 })

                      Column({ space: 2 }) {
                        Text(L(spec.titleKey))
                          .fontSize(14.5)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(this.palette.ink)
                        Text(
                          this.currentSupportedRuntimeModes(this.catalog).includes(spec.id)
                            ? L(spec.hintKey)
                            : L('Above the limit this machine or grant allows')
                        )
                          .fontSize(12)
                          .fontColor(this.palette.inkSecondary)
                      }
                      .alignItems(HorizontalAlign.Start)
                      .layoutWeight(1)
                    }
                    .width('100%')
                    .alignItems(VerticalAlign.Top)
                    .padding({ left: 14, right: 14, top: 11, bottom: 11 })
                    .opacity(this.currentSupportedRuntimeModes(this.catalog).includes(spec.id) ? 1.0 : 0.45)
                    .onClick(() => {
                      this.selectRuntimeMode(spec.id);
                    })
                  },
                  (spec: RuntimeModeSpec, idx: number) =>
                    `att-rm-${idx}-${spec.id}-${this.runtimeMode}-${this.currentSupportedRuntimeModes(this.catalog).includes(spec.id)}`
                )
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(16)
              .border({ width: 0.5, color: this.palette.borderSubtle })
              .clip(true)
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }
          .width('100%')
          .padding({ bottom: 6 })
        }
        .width('100%')
        .constraintSize({ maxHeight: 460 })
        .scrollBar(BarState.Off)
        .align(Alignment.Top)
      }
      .width('100%')
      .constraintSize({ maxWidth: 540 })
      .padding({ left: 16, right: 16, top: 10, bottom: 24 })
      .backgroundColor(this.palette.bg)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5, left: 0.5, right: 0.5 }, color: this.palette.border })
      .shadow({ radius: 28, color: '#33000000', offsetX: 0, offsetY: -6 })
      .onClick(() => {})
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#52000000')
    .justifyContent(FlexAlign.End)
    .onClick(() => {
      this.activePicker = '';
    })
  }

  @Builder
  renderHerAiConsentModal() {
    Column() {
      Column({ space: 14 }) {
        this.renderSheetGrabber()

        Row() {
          Text(L('Share data with third-party AI?'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .layoutWeight(1)

          Row() {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 13,
              color: this.palette.inkSecondary,
              strokeWidth: 2.1,
            })
          }
          .width(30)
          .height(30)
          .borderRadius(15)
          .backgroundColor(this.palette.fill2)
          .justifyContent(FlexAlign.Center)
          .onClick(() => {
            this.showHerConsentModal = false;
          })
        }
        .width('100%')

        Text(this.herConsentBodyText())
          .fontSize(13.5)
          .lineHeight(20)
          .fontColor(this.palette.inkSecondary)
          .width('100%')
          .padding(14)
          .backgroundColor(this.palette.surface)
          .borderRadius(16)
          .border({ width: 0.5, color: this.palette.borderSubtle })

        Row({ space: 10 }) {
          Button(L('Don’t Allow'))
            .layoutWeight(1)
            .height(42)
            .fontSize(14)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(21)
            .onClick(() => {
              this.showHerConsentModal = false;
            })

          Button(L('Allow AI Sharing'))
            .layoutWeight(1)
            .height(42)
            .fontSize(14)
            .fontWeight(FontWeight.Bold)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(21)
            .onClick(() => {
              AppStore.instance.setBoolPref('her-ai-consent', true);
              this.showHerConsentModal = false;
              this.handleSend();
            })
        }
        .width('100%')
      }
      .width('100%')
      .constraintSize({ maxWidth: 540 })
      .padding({ left: 16, right: 16, top: 10, bottom: 24 })
      .backgroundColor(this.palette.bg)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5, left: 0.5, right: 0.5 }, color: this.palette.border })
      .shadow({ radius: 28, color: '#33000000', offsetX: 0, offsetY: -6 })
      .onClick(() => {})
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#52000000')
    .justifyContent(FlexAlign.End)
    .onClick(() => {
      this.showHerConsentModal = false;
    })
  }
}

// ============================================================================
// 3. SessionSearchSheetView
// ============================================================================

@Component
export struct SessionSearchSheetView {
  @Prop @Watch('onWorldChanged') world: WorldSnapshotDto = AppStore.instance.world;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State query: string = '';
  @State statusFilter: string = 'all';
  @State projectFilter: string = '';
  @State agentFilter: string = '';
  @State machineFilter: string = '';
  @State includeArchived: boolean = false;

  @State hits: Array<SessionSearchHitDto> = [];
  @State hiddenArchivedMatches: number = 0;
  @State searching: boolean = false;
  @State recentSearches: Array<string> = [];

  // '' | 'project' | 'agent' | 'status' | 'machine'
  @State activeFacetModal: string = '';

  private debounceTimer: number = -1;
  private searchSeq: number = 0;

  aboutToAppear(): void {
    this.loadRecentSearches();
    this.runSearchImmediate();
  }

  aboutToDisappear(): void {
    if (this.debounceTimer >= 0) {
      clearTimeout(this.debounceTimer);
      this.debounceTimer = -1;
    }
  }

  private onWorldChanged(): void {
    this.runSearchImmediate();
  }

  private loadRecentSearches(): void {
    if (AppStore.instance.isDemo) {
      this.recentSearches = [];
      return;
    }
    const raw = AppStore.instance.getPref('sessions.recentSearches', '[]');
    try {
      const parsed = JSON.parse(raw) as Array<string>;
      this.recentSearches = Array.isArray(parsed) ? parsed.slice(0, 8) : [];
    } catch {
      this.recentSearches = [];
    }
  }

  private rememberQuery(q: string): void {
    const clean = q.trim();
    if (clean.length === 0) return;
    const next: Array<string> = [clean];
    for (let i = 0; i < this.recentSearches.length; i++) {
      if (this.recentSearches[i] !== clean && next.length < 8) {
        next.push(this.recentSearches[i]);
      }
    }
    this.recentSearches = next;
    if (!AppStore.instance.isDemo) {
      AppStore.instance.setPref('sessions.recentSearches', JSON.stringify(next));
    }
  }

  private forgetRecentQuery(q: string): void {
    triggerLightHaptic();
    this.recentSearches = removeStringFromList(this.recentSearches, q);
    if (!AppStore.instance.isDemo) {
      AppStore.instance.setPref('sessions.recentSearches', JSON.stringify(this.recentSearches));
    }
  }

  private clearRecentSearches(): void {
    triggerLightHaptic();
    this.recentSearches = [];
    if (!AppStore.instance.isDemo) {
      AppStore.instance.setPref('sessions.recentSearches', '[]');
    }
  }

  private onQueryTyped(next: string): void {
    this.query = next;
    if (this.debounceTimer >= 0) {
      clearTimeout(this.debounceTimer);
      this.debounceTimer = -1;
    }
    this.debounceTimer = setTimeout(() => {
      this.debounceTimer = -1;
      this.runSearchImmediate();
    }, 250);
  }

  private runSearchImmediate(): void {
    if (this.debounceTimer >= 0) {
      clearTimeout(this.debounceTimer);
      this.debounceTimer = -1;
    }
    this.executeSearch();
  }

  private isSearching(): boolean {
    return this.query.trim().length > 0 || this.hasActiveFilters();
  }

  private async executeSearch(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    const seq = ++this.searchSeq;
    const activeSearch = this.isSearching();
    this.searching = true;
    try {
      const res = await eng.searchAllSessions(
        this.query,
        this.statusFilter,
        this.projectFilter,
        this.agentFilter,
        this.machineFilter,
        this.includeArchived
      );
      if (seq === this.searchSeq) {
        if (!activeSearch) {
          const capped: Array<SessionSearchHitDto> = [];
          for (let i = 0; i < res.length && capped.length < 12; i++) {
            if (res[i].status !== 'archived') {
              capped.push(res[i]);
            }
          }
          this.hits = capped;
          this.hiddenArchivedMatches = 0;
        } else {
          this.hits = res;
          this.hiddenArchivedMatches = !this.includeArchived
            ? eng.countArchivedSearchMatches(
                this.query,
                this.projectFilter,
                this.agentFilter,
                this.machineFilter
              )
            : 0;
        }
      }
    } catch {
      if (seq === this.searchSeq) {
        this.hits = [];
        this.hiddenArchivedMatches = 0;
      }
    } finally {
      if (seq === this.searchSeq) {
        this.searching = false;
      }
    }
  }

  private hasActiveFilters(): boolean {
    return (
      this.statusFilter !== 'all' ||
      this.projectFilter.length > 0 ||
      this.agentFilter.length > 0 ||
      this.machineFilter.length > 0 ||
      this.includeArchived
    );
  }

  private resetAllFilters(): void {
    triggerLightHaptic();
    this.statusFilter = 'all';
    this.projectFilter = '';
    this.agentFilter = '';
    this.machineFilter = '';
    this.includeArchived = false;
    this.runSearchImmediate();
  }

  private totalArchivedInWorld(): number {
    let count = 0;
    for (let i = 0; i < this.world.sessions.length; i++) {
      if (this.world.sessions[i].status === 'archived') {
        count++;
      }
    }
    return count;
  }

  private statusLabel(spec: StatusFilterSpec): string {
    return spec.fromSessionsBundle ? sessionsL(spec.labelKey) : L(spec.labelKey);
  }

  private statusFilterDisplay(): string {
    if (this.statusFilter === 'all') return L('Status');
    for (let i = 0; i < SEARCH_STATUS_FILTERS.length; i++) {
      if (SEARCH_STATUS_FILTERS[i].id === this.statusFilter) {
        return this.statusLabel(SEARCH_STATUS_FILTERS[i]);
      }
    }
    return L('Status');
  }

  private statusFilterDotColor(stId: string): string {
    if (stId === 'waiting') return this.palette.indicatorOrange;
    if (stId === 'active') return this.palette.success;
    if (stId === 'failed') return this.palette.danger;
    if (stId === 'done') return this.palette.inkTertiary;
    return '';
  }

  private projectChoices(): Array<string> {
    let out: Array<string> = [];
    for (let i = 0; i < this.world.projects.length; i++) {
      const pid = this.world.projects[i].projectId;
      if (pid.length > 0) {
        out = addUniqueString(out, pid);
      }
    }
    for (let i = 0; i < this.world.sessions.length; i++) {
      const pid = this.world.sessions[i].projectId;
      if (pid.length > 0) {
        out = addUniqueString(out, pid);
      }
    }
    return out;
  }

  private agentChoices(): Array<string> {
    let out: Array<string> = [];
    for (let i = 0; i < this.world.sessions.length; i++) {
      const ag = this.world.sessions[i].isHer ? 'her' : this.world.sessions[i].agent;
      if (ag.length > 0) {
        out = addUniqueString(out, ag);
      }
    }
    for (let i = 0; i < this.world.machines.length; i++) {
      const agents = this.world.machines[i].agents;
      for (let j = 0; j < agents.length; j++) {
        if (agents[j].name.length > 0) {
          out = addUniqueString(out, agents[j].name);
        }
      }
    }
    return out;
  }

  private agentFilterDisplay(ag: string): string {
    if (ag.length === 0) return L('Agent');
    return ag === 'her' ? 'Her' : codingAgentTitle(ag);
  }

  private machineFilterDisplay(mid: string): string {
    if (mid.length === 0) return L('Environment');
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === mid) {
        return this.world.machines[i].name;
      }
    }
    return mid;
  }

  private shouldShowEnvironmentFilter(): boolean {
    return this.world.machines.length > 1 || this.machineFilter.length > 0;
  }

  private archivedChipLabel(): string {
    const count = this.totalArchivedInWorld();
    if (!this.includeArchived && count > 0) {
      return L('Include Archived (%lld)', count);
    }
    return L('Include archived');
  }

  private hitStatusBadgeText(hit: SessionSearchHitDto): string {
    if (hit.status === 'waiting' || hit.needsAttention) return L('Needs You');
    if (hit.isFailed || hit.status === 'failed') return L('Failed');
    if (hit.isActive || hit.status === 'running') return L('In Progress');
    if (hit.status === 'archived') return sessionsL('Archived');
    return '';
  }

  private hitStatusBadgeFg(hit: SessionSearchHitDto): string {
    if (hit.status === 'waiting' || hit.needsAttention) return this.palette.indicatorOrange;
    if (hit.isFailed || hit.status === 'failed') return this.palette.danger;
    if (hit.isActive || hit.status === 'running') return this.palette.success;
    return this.palette.inkSecondary;
  }

  private hitStatusBadgeBg(hit: SessionSearchHitDto): string {
    if (hit.status === 'waiting' || hit.needsAttention) return this.palette.warningSoft;
    if (hit.isFailed || hit.status === 'failed') return this.palette.dangerSoft;
    if (hit.isActive || hit.status === 'running') return this.palette.successSoft;
    return this.palette.surfaceElevated;
  }

  private isBranchMatched(hit: SessionSearchHitDto): boolean {
    const q = this.query.trim().toLowerCase();
    return q.length > 0 && hit.branch.length > 0 && hit.branch.toLowerCase().includes(q);
  }

  private isSnippetMatched(hit: SessionSearchHitDto): boolean {
    const q = this.query.trim().toLowerCase();
    const snip = hit.snippet.trim();
    return q.length > 0 && snip.length > 0 && snip.toLowerCase().includes(q);
  }

  private openHit(hit: SessionSearchHitDto): void {
    triggerLightHaptic();
    this.rememberQuery(this.query);
    AppStore.instance.closeSheet();
    if (hit.isHer && hit.parentSessionId.length === 0) {
      const eng = AppStore.instance.getEngine();
      if (eng !== null && hit.machineId.length > 0) {
        eng.her.selectMachine(hit.machineId);
      }
      AppStore.instance.openRoot('Her');
      return;
    }
    AppStore.instance.openSessionById(hit.sessionId, hit.machineId, false);
  }

  private matchedHighlightFg(): string {
    return this.palette.isDark ? '#C4D1FF' : '#2440D4';
  }

  private findMachineById(mid: string): MachineDto | null {
    if (mid.length === 0) return null;
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === mid) {
        return this.world.machines[i];
      }
    }
    return null;
  }

  private filterChipSpecs(): Array<FilterChipSpecDto> {
    const out: Array<FilterChipSpecDto> = [];
    if (this.projectChoices().length > 0 || this.projectFilter.length > 0) {
      const active = this.projectFilter.length > 0;
      const label = active ? projectDisplayTitle(this.projectFilter) : L('Project');
      const projChip: FilterChipSpecDto = {
        id: 'project',
        label: label,
        active: active,
        hasChevron: true,
        dotColor: '',
        leadingIcon: '',
        machinePlatform: '',
        machineName: '',
        machineOnline: false,
        hasMachineBadge: false,
        renderKey: `chip-proj-${active}-${label}`,
      };
      out.push(projChip);
    }
    if (this.agentChoices().length > 0 || this.agentFilter.length > 0) {
      const active = this.agentFilter.length > 0;
      const label = this.agentFilterDisplay(this.agentFilter);
      const agChip: FilterChipSpecDto = {
        id: 'agent',
        label: label,
        active: active,
        hasChevron: true,
        dotColor: '',
        leadingIcon: '',
        machinePlatform: '',
        machineName: '',
        machineOnline: false,
        hasMachineBadge: false,
        renderKey: `chip-ag-${active}-${label}`,
      };
      out.push(agChip);
    }
    const stActive = this.statusFilter !== 'all';
    const stLabel = this.statusFilterDisplay();
    const stChip: FilterChipSpecDto = {
      id: 'status',
      label: stLabel,
      active: stActive,
      hasChevron: true,
      dotColor: this.statusFilterDotColor(this.statusFilter),
      leadingIcon: '',
      machinePlatform: '',
      machineName: '',
      machineOnline: false,
      hasMachineBadge: false,
      renderKey: `chip-st-${stActive}-${this.statusFilter}`,
    };
    out.push(stChip);

    if (this.shouldShowEnvironmentFilter()) {
      const mActive = this.machineFilter.length > 0;
      const mLabel = this.machineFilterDisplay(this.machineFilter);
      const mObj = this.findMachineById(this.machineFilter);
      const mChip: FilterChipSpecDto = {
        id: 'machine',
        label: mLabel,
        active: mActive,
        hasChevron: true,
        dotColor: '',
        leadingIcon: '',
        machinePlatform: mObj !== null ? mObj.platform : '',
        machineName: mObj !== null ? mObj.name : '',
        machineOnline: mObj !== null ? (mObj.online || mObj.local) : false,
        hasMachineBadge: mObj !== null,
        renderKey: `chip-m-${mActive}-${this.machineFilter}`,
      };
      out.push(mChip);
    }

    const archLabel = this.archivedChipLabel();
    const archChip: FilterChipSpecDto = {
      id: 'archived',
      label: archLabel,
      active: this.includeArchived,
      hasChevron: false,
      dotColor: '',
      leadingIcon: 'archivebox',
      machinePlatform: '',
      machineName: '',
      machineOnline: false,
      hasMachineBadge: false,
      renderKey: `chip-arch-${this.includeArchived}-${archLabel}`,
    };
    out.push(archChip);
    return out;
  }

  private handleFilterChipTap(chipId: string): void {
    triggerLightHaptic();
    if (chipId === 'archived') {
      this.includeArchived = !this.includeArchived;
      this.runSearchImmediate();
      return;
    }
    this.activeFacetModal = chipId;
  }

  private facetModalTitle(): string {
    if (this.activeFacetModal === 'project') return L('Project');
    if (this.activeFacetModal === 'agent') return L('Agent');
    if (this.activeFacetModal === 'status') return L('Status');
    return L('Environment');
  }

  private facetOptionSpecs(): Array<FacetOptionSpecDto> {
    const out: Array<FacetOptionSpecDto> = [];
    if (this.activeFacetModal === 'project') {
      const allProjOpt: FacetOptionSpecDto = {
        id: '',
        label: L('All'),
        selected: this.projectFilter.length === 0,
        dotColor: '',
        agentId: '',
        machinePlatform: '',
        machineName: '',
        machineOnline: false,
        hasMachineBadge: false,
        isFolder: false,
        renderKey: `fo-proj-all-${this.projectFilter.length === 0}`,
      };
      out.push(allProjOpt);
      const projects = this.projectChoices();
      for (let i = 0; i < projects.length; i++) {
        const pid = projects[i];
        const projOpt: FacetOptionSpecDto = {
          id: pid,
          label: projectDisplayTitle(pid),
          selected: this.projectFilter === pid,
          dotColor: '',
          agentId: '',
          machinePlatform: '',
          machineName: '',
          machineOnline: false,
          hasMachineBadge: false,
          isFolder: true,
          renderKey: `fo-proj-${pid}-${this.projectFilter === pid}`,
        };
        out.push(projOpt);
      }
    } else if (this.activeFacetModal === 'agent') {
      const allAgOpt: FacetOptionSpecDto = {
        id: '',
        label: L('All'),
        selected: this.agentFilter.length === 0,
        dotColor: '',
        agentId: '',
        machinePlatform: '',
        machineName: '',
        machineOnline: false,
        hasMachineBadge: false,
        isFolder: false,
        renderKey: `fo-ag-all-${this.agentFilter.length === 0}`,
      };
      out.push(allAgOpt);
      const agents = this.agentChoices();
      for (let i = 0; i < agents.length; i++) {
        const ag = agents[i];
        const agOpt: FacetOptionSpecDto = {
          id: ag,
          label: this.agentFilterDisplay(ag),
          selected: this.agentFilter === ag,
          dotColor: '',
          agentId: ag,
          machinePlatform: '',
          machineName: '',
          machineOnline: false,
          hasMachineBadge: false,
          isFolder: false,
          renderKey: `fo-ag-${ag}-${this.agentFilter === ag}`,
        };
        out.push(agOpt);
      }
    } else if (this.activeFacetModal === 'status') {
      for (let i = 0; i < SEARCH_STATUS_FILTERS.length; i++) {
        const st = SEARCH_STATUS_FILTERS[i];
        const stOpt: FacetOptionSpecDto = {
          id: st.id,
          label: this.statusLabel(st),
          selected: this.statusFilter === st.id,
          dotColor: this.statusFilterDotColor(st.id),
          agentId: '',
          machinePlatform: '',
          machineName: '',
          machineOnline: false,
          hasMachineBadge: false,
          isFolder: false,
          renderKey: `fo-st-${st.id}-${this.statusFilter === st.id}`,
        };
        out.push(stOpt);
      }
    } else {
      const allMachOpt: FacetOptionSpecDto = {
        id: '',
        label: L('All'),
        selected: this.machineFilter.length === 0,
        dotColor: '',
        agentId: '',
        machinePlatform: '',
        machineName: '',
        machineOnline: false,
        hasMachineBadge: false,
        isFolder: false,
        renderKey: `fo-m-all-${this.machineFilter.length === 0}`,
      };
      out.push(allMachOpt);
      for (let i = 0; i < this.world.machines.length; i++) {
        const m = this.world.machines[i];
        const machOpt: FacetOptionSpecDto = {
          id: m.machineId,
          label: m.name,
          selected: this.machineFilter === m.machineId,
          dotColor: '',
          agentId: '',
          machinePlatform: m.platform,
          machineName: m.name,
          machineOnline: m.online || m.local,
          hasMachineBadge: true,
          isFolder: false,
          renderKey: `fo-m-${m.machineId}-${this.machineFilter === m.machineId}-${m.online}`,
        };
        out.push(machOpt);
      }
    }
    return out;
  }

  private handleFacetOptionSelect(optId: string): void {
    triggerLightHaptic();
    if (this.activeFacetModal === 'project') {
      this.projectFilter = optId.length === 0 || this.projectFilter === optId ? '' : optId;
    } else if (this.activeFacetModal === 'agent') {
      this.agentFilter = optId.length === 0 || this.agentFilter === optId ? '' : optId;
    } else if (this.activeFacetModal === 'status') {
      this.statusFilter = optId !== 'all' && this.statusFilter === optId ? 'all' : optId;
    } else {
      this.machineFilter = optId.length === 0 || this.machineFilter === optId ? '' : optId;
    }
    this.activeFacetModal = '';
    this.runSearchImmediate();
  }

  build() {
    Stack() {
      Column({ space: 0 }) {
        // Top 36x4vp drag grabber pill
        Row()
          .width(36)
          .height(4)
          .borderRadius(2)
          .backgroundColor(this.palette.fill3)
          .margin({ top: 8, bottom: 2 })

        // Search bar + Cancel button
        Row({ space: 10 }) {
          Row({ space: 7 }) {
            HermeshSymbol({
              name: 'magnifyingglass',
              sizeVp: 15,
              color: this.palette.inkSecondary,
              strokeWidth: 1.85,
            })

            TextInput({ text: this.query, placeholder: L('Search sessions') })
              .defaultFocus(true)
              .enterKeyType(EnterKeyType.Search)
              .layoutWeight(1)
              .height(38)
              .fontSize(14.5)
              .fontColor(this.palette.ink)
              .backgroundColor('transparent')
              .padding({ left: 0, right: 0 })
              .onChange((v: string) => {
                this.onQueryTyped(v);
              })
              .onSubmit(() => {
                this.rememberQuery(this.query);
                this.runSearchImmediate();
              })

            if (this.query.length > 0) {
              Row() {
                HermeshSymbol({
                  name: 'xmark.circle.fill',
                  sizeVp: 16,
                  color: this.palette.inkTertiary,
                })
              }
              .width(26)
              .height(26)
              .justifyContent(FlexAlign.Center)
              .accessibilityDescription(L('Clear'))
              .onClick(() => {
                this.onQueryTyped('');
              })
            }
          }
          .layoutWeight(1)
          .padding({ left: 12, right: 6 })
          .borderRadius(19)
          .backgroundColor(this.palette.surfaceElevated)
          .border({ width: 0.5, color: this.palette.border })

          Text(L('Cancel'))
            .fontSize(14.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
            .padding({ left: 6, right: 4, top: 8, bottom: 8 })
            .onClick(() => {
              triggerLightHaptic();
              AppStore.instance.closeSheet();
            })
        }
        .width('100%')
        .padding({ left: 14, right: 14, top: 6, bottom: 6 })

        // Single-row essential filter bar: [Project, Agent, Status, (Environment), Include archived, Reset]
        this.renderFilterBar()

        Row()
          .width('100%')
          .height(0.5)
          .backgroundColor(this.palette.separator)

        // Recent searches strip when query is empty & no filters active
        if (!this.isSearching() && this.recentSearches.length > 0) {
          Column({ space: 6 }) {
            Row() {
              Text(L('Recent Searches'))
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
              Blank()
              Text(L('Clear'))
                .fontSize(12.5)
                .fontColor(this.palette.brandAccent)
                .onClick(() => {
                  this.clearRecentSearches();
                })
            }
            .width('100%')

            Scroll() {
              Row({ space: 8 }) {
                ForEach(
                  this.recentSearches,
                  (rq: string) => {
                    Row({ space: 5 }) {
                      HermeshSymbol({
                        name: 'clock',
                        sizeVp: 12.5,
                        color: this.palette.inkSecondary,
                        strokeWidth: 1.85,
                      })
                        .onClick(() => {
                          triggerLightHaptic();
                          this.query = rq;
                          this.runSearchImmediate();
                        })

                      Text(rq)
                        .fontSize(12.5)
                        .fontColor(this.palette.ink)
                        .maxLines(1)
                        .onClick(() => {
                          triggerLightHaptic();
                          this.query = rq;
                          this.runSearchImmediate();
                        })

                      Row() {
                        HermeshSymbol({
                          name: 'xmark',
                          sizeVp: 10.5,
                          color: this.palette.inkTertiary,
                          strokeWidth: 2.0,
                        })
                      }
                      .width(18)
                      .height(18)
                      .justifyContent(FlexAlign.Center)
                      .accessibilityDescription(L('Delete'))
                      .onClick(() => {
                        this.forgetRecentQuery(rq);
                      })
                    }
                    .height(30)
                    .padding({ left: 10, right: 7 })
                    .backgroundColor(this.palette.surfaceElevated)
                    .borderRadius(15)
                  },
                  (rq: string) => `rec-${rq}`
                )
              }
            }
            .scrollable(ScrollDirection.Horizontal)
            .scrollBar(BarState.Off)
            .width('100%')
          }
          .width('100%')
          .padding({ left: 14, right: 14, top: 8, bottom: 4 })
        }

        // Results header & list
        if (this.hits.length === 0 && !this.searching) {
          Column({ space: 10 }) {
            HermeshSymbol({
              name: 'magnifyingglass',
              sizeVp: 34,
              color: this.palette.inkTertiary,
              strokeWidth: 1.75,
            })

            Text(
              this.query.trim().length > 0
                ? L('No Results for “%@”', this.query.trim())
                : L('No Matching Tasks')
            )
              .fontSize(16)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)

            Text(
              this.query.trim().length > 0
                ? L('Check the spelling or try a new search.')
                : L('Try adjusting or clearing your filters.')
            )
              .fontSize(12.5)
              .fontColor(this.palette.inkTertiary)
              .textAlign(TextAlign.Center)

            if (this.isSearching()) {
              Row({ space: 10 }) {
                if (!this.includeArchived) {
                  Row({ space: 6 }) {
                    HermeshSymbol({
                      name: 'archivebox',
                      sizeVp: 13.5,
                      color: '#FFFFFF',
                      strokeWidth: 1.9,
                    })
                    Text(
                      this.hiddenArchivedMatches > 0
                        ? L('Include Archived (%lld)', this.hiddenArchivedMatches)
                        : L('Include archived')
                    )
                      .fontSize(12.5)
                      .fontWeight(FontWeight.Medium)
                      .fontFeature('"tnum" 1')
                      .fontColor('#FFFFFF')
                  }
                  .height(34)
                  .padding({ left: 14, right: 14 })
                  .backgroundColor(this.palette.brandAccent)
                  .borderRadius(17)
                  .onClick(() => {
                    triggerLightHaptic();
                    this.includeArchived = true;
                    this.runSearchImmediate();
                  })
                }

                if (this.hasActiveFilters()) {
                  Button(L('Reset'))
                    .height(34)
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Medium)
                    .backgroundColor(this.palette.surfaceElevated)
                    .fontColor(this.palette.ink)
                    .borderRadius(17)
                    .onClick(() => {
                      this.resetAllFilters();
                    })
                }
              }
              .padding({ top: 4 })
            }
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
          .padding(24)
        } else {
          Column({ space: 6 }) {
            Row() {
              Text(
                this.isSearching()
                  ? L('%lld results', this.hits.length)
                  : L('Recent')
              )
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontFeature('"tnum" 1')
                .fontColor(this.palette.inkSecondary)
              Blank()
              if (this.searching) {
                LoadingProgress()
                  .width(14)
                  .height(14)
                  .color(this.palette.inkSecondary)
              }
            }
            .width('100%')
            .padding({ left: 16, right: 16, top: 8 })

            List({ space: 0 }) {
              ForEach(
                this.hits,
                (hit: SessionSearchHitDto) => {
                  ListItem() {
                    this.renderSearchHitRow(hit)
                  }
                },
                (hit: SessionSearchHitDto) =>
                  `hit-${hit.sessionId}-${hit.status}-${hit.unread}-${hit.snippet}-${this.query}`
              )

              if (this.isSearching() && !this.includeArchived && this.hiddenArchivedMatches > 0) {
                ListItem() {
                  Row({ space: 8 }) {
                    HermeshSymbol({
                      name: 'archivebox',
                      sizeVp: 14,
                      color: this.palette.inkSecondary,
                      strokeWidth: 1.85,
                    })
                    Text(L('Show %lld archived matches', this.hiddenArchivedMatches))
                      .fontSize(13)
                      .fontWeight(FontWeight.Medium)
                      .fontFeature('"tnum" 1')
                      .fontColor(this.palette.brandAccent)
                    Blank()
                  }
                  .width('100%')
                  .padding({ left: 14, right: 14, top: 12, bottom: 12 })
                  .onClick(() => {
                    triggerLightHaptic();
                    this.includeArchived = true;
                    this.runSearchImmediate();
                  })
                }
              }
            }
            .width('100%')
            .layoutWeight(1)
            .padding({ left: 8, right: 8, bottom: 20 })
          }
          .width('100%')
          .layoutWeight(1)
        }
      }
      .width('100%')
      .height('100%')
      .backgroundColor(this.palette.bg)

      if (this.activeFacetModal.length > 0) {
        this.renderFacetPickerModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderFilterBar() {
    Scroll() {
      Row({ space: 7 }) {
        ForEach(
          this.filterChipSpecs(),
          (chip: FilterChipSpecDto) => {
            Row({ space: 5 }) {
              if (chip.dotColor.length > 0) {
                Row()
                  .width(6.5)
                  .height(6.5)
                  .borderRadius(3.5)
                  .backgroundColor(chip.dotColor)
              } else if (chip.hasMachineBadge) {
                EnvironmentBadgeView({
                  platform: chip.machinePlatform,
                  machineName: chip.machineName,
                  online: chip.machineOnline,
                  sizeVp: 16,
                  tiled: false,
                  showDot: false,
                  isDark: this.palette.isDark,
                })
              } else if (chip.leadingIcon.length > 0) {
                HermeshSymbol({
                  name: chip.leadingIcon,
                  sizeVp: 13.5,
                  color: chip.active ? this.palette.brandAccent : this.palette.inkSecondary,
                  strokeWidth: 1.85,
                })
              }

              Text(chip.label)
                .fontSize(12.5)
                .fontWeight(chip.active ? FontWeight.Bold : FontWeight.Medium)
                .fontFeature('"tnum" 1')
                .fontColor(chip.active ? this.palette.brandAccent : this.palette.ink)
                .maxLines(1)

              if (chip.hasChevron) {
                HermeshSymbol({
                  name: 'chevron.down',
                  sizeVp: 10,
                  color: chip.active ? this.palette.brandAccent : this.palette.inkTertiary,
                  strokeWidth: 2.0,
                })
              }
            }
            .height(30)
            .padding({ left: 11, right: 11 })
            .borderRadius(15)
            .backgroundColor(chip.active ? this.palette.brandAccentSoft : this.palette.surfaceElevated)
            .border({
              width: 0.75,
              color: chip.active ? this.palette.brandAccent : 'transparent',
            })
            .onClick(() => {
              this.handleFilterChipTap(chip.id);
            })
          },
          (chip: FilterChipSpecDto) => chip.renderKey
        )

        if (this.hasActiveFilters()) {
          Text(L('Reset'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .padding({ left: 6, right: 6, top: 5, bottom: 5 })
            .onClick(() => {
              this.resetAllFilters();
            })
        }
      }
      .padding({ left: 14, right: 14, top: 4, bottom: 8 })
    }
    .scrollable(ScrollDirection.Horizontal)
    .scrollBar(BarState.Off)
    .width('100%')
  }

  @Builder
  renderHighlightedTitle(hit: SessionSearchHitDto) {
    Text() {
      ForEach(
        splitHighlightSegments(hit.title, this.query),
        (seg: HighlightSegmentDto) => {
          Span(seg.text)
            .fontColor(
              seg.matched
                ? this.matchedHighlightFg()
                : hit.status === 'archived'
                  ? this.palette.inkSecondary
                  : this.palette.ink
            )
            .fontWeight(seg.matched ? FontWeight.Bold : FontWeight.Regular)
            .textBackgroundStyle(
              seg.matched
                ? { color: this.palette.brandAccentSoft, radius: 3.5 }
                : { color: '#00000000', radius: 0 }
            )
        },
        (seg: HighlightSegmentDto) => `ht-${seg.key}-${seg.matched}-${seg.text}`
      )
    }
    .fontSize(15)
    .maxLines(1)
    .textOverflow({ overflow: TextOverflow.Ellipsis })
  }

  @Builder
  renderHighlightedSubtitle(hit: SessionSearchHitDto) {
    Text() {
      ForEach(
        splitHighlightSegments(hit.subtitle, this.query),
        (seg: HighlightSegmentDto) => {
          Span(seg.text)
            .fontColor(seg.matched ? this.matchedHighlightFg() : this.palette.inkSecondary)
            .fontWeight(seg.matched ? FontWeight.Bold : FontWeight.Regular)
            .textBackgroundStyle(
              seg.matched
                ? { color: this.palette.brandAccentSoft, radius: 3.5 }
                : { color: '#00000000', radius: 0 }
            )
        },
        (seg: HighlightSegmentDto) => `hs-${seg.key}-${seg.matched}-${seg.text}`
      )
    }
    .fontSize(12.5)
    .maxLines(1)
    .textOverflow({ overflow: TextOverflow.Ellipsis })
  }

  @Builder
  renderHighlightedBranch(hit: SessionSearchHitDto) {
    Text() {
      ForEach(
        splitHighlightSegments(hit.branch, this.query),
        (seg: HighlightSegmentDto) => {
          Span(seg.text)
            .fontColor(seg.matched ? this.matchedHighlightFg() : this.palette.inkSecondary)
            .fontWeight(seg.matched ? FontWeight.Bold : FontWeight.Regular)
            .textBackgroundStyle(
              seg.matched
                ? { color: this.palette.brandAccentSoft, radius: 3.5 }
                : { color: '#00000000', radius: 0 }
            )
        },
        (seg: HighlightSegmentDto) => `hb-${seg.key}-${seg.matched}-${seg.text}`
      )
    }
    .fontFamily('monospace')
    .fontSize(11.5)
    .maxLines(1)
    .textOverflow({ overflow: TextOverflow.Ellipsis })
  }

  @Builder
  renderHighlightedSnippet(hit: SessionSearchHitDto) {
    Text() {
      ForEach(
        splitHighlightSegments(hit.snippet.trim(), this.query),
        (seg: HighlightSegmentDto) => {
          Span(seg.text)
            .fontColor(seg.matched ? this.matchedHighlightFg() : this.palette.inkSecondary)
            .fontWeight(seg.matched ? FontWeight.Bold : FontWeight.Regular)
            .textBackgroundStyle(
              seg.matched
                ? { color: this.palette.brandAccentSoft, radius: 3.5 }
                : { color: '#00000000', radius: 0 }
            )
        },
        (seg: HighlightSegmentDto) => `hsn-${seg.key}-${seg.matched}-${seg.text}`
      )
    }
    .fontSize(12)
    .maxLines(2)
    .textOverflow({ overflow: TextOverflow.Ellipsis })
  }

  @Builder
  renderSearchHitRow(hit: SessionSearchHitDto) {
    Row({ space: 12 }) {
      Column() {
        AgentLogoView({
          agentId: hit.isHer ? 'her' : hit.agent,
          sizeVp: 22,
          isDark: this.palette.isDark,
          running: hit.isActive && !hit.needsAttention,
        })
      }
      .width(24)
      .alignItems(HorizontalAlign.Center)
      .padding({ top: 1 })

      Column({ space: 4 }) {
        // Line 1: highlighted title + status badge pill + muted Git glyph
        Row({ space: 6 }) {
          Row() {
            this.renderHighlightedTitle(hit)
          }
          .layoutWeight(1)

          if (this.hitStatusBadgeText(hit).length > 0) {
            Text(this.hitStatusBadgeText(hit))
              .fontSize(11)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.hitStatusBadgeFg(hit))
              .backgroundColor(this.hitStatusBadgeBg(hit))
              .borderRadius(10)
              .padding({ left: 6.5, right: 6.5, top: 2, bottom: 2 })
              .maxLines(1)
          }

          if (hit.gitMarkKind.length > 0) {
            SharedGitDeliveryGlyphView({
              state: gitGlyphStateForMark(hit.gitMarkKind, hit.gitPrState),
              sizeVp: 14.5,
              color: gitMarkStrokeHex(hit.gitMarkKind, hit.gitPrState, this.palette),
              isDark: this.palette.isDark,
            })
              .opacity(hit.status === 'archived' ? 0.55 : 0.8)
          }
        }
        .width('100%')

        // Line 2: highlighted subtitle + time
        Row({ space: 8 }) {
          Row() {
            this.renderHighlightedSubtitle(hit)
          }
          .layoutWeight(1)

          Text(hit.timeText)
            .fontSize(12)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
        }
        .width('100%')

        // Line 3: ONLY shown when non-empty query matched branch or excerpt
        if (this.isBranchMatched(hit)) {
          Row({ space: 5 }) {
            HermeshSymbol({
              name: 'git.branch',
              sizeVp: 12,
              color: this.palette.inkTertiary,
              strokeWidth: 1.8,
            })
            Row() {
              this.renderHighlightedBranch(hit)
            }
            .layoutWeight(1)
          }
          .width('100%')
          .padding({ top: 1 })
        } else if (this.isSnippetMatched(hit)) {
          Row() {
            this.renderHighlightedSnippet(hit)
          }
          .width('100%')
          .padding({ left: 8, right: 8, top: 5, bottom: 5 })
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(8)
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
    .alignItems(VerticalAlign.Top)
    .padding({ left: 10, right: 10, top: 10, bottom: 10 })
    .borderRadius(12)
    .onClick(() => {
      this.openHit(hit);
    })
  }

  @Builder
  renderFacetPickerModal() {
    Column() {
      Column({ space: 12 }) {
        Row()
          .width(36)
          .height(4)
          .borderRadius(2)
          .backgroundColor(this.palette.fill3)
          .margin({ bottom: 4 })

        Row() {
          Text(this.facetModalTitle())
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Blank()
          Row() {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 13,
              color: this.palette.inkSecondary,
              strokeWidth: 2.1,
            })
          }
          .width(30)
          .height(30)
          .borderRadius(15)
          .backgroundColor(this.palette.fill2)
          .justifyContent(FlexAlign.Center)
          .accessibilityDescription(L('Close'))
          .onClick(() => {
            triggerLightHaptic();
            this.activeFacetModal = '';
          })
        }
        .width('100%')
        .padding({ left: 4, right: 2 })

        Scroll() {
          Column({ space: 0 }) {
            ForEach(
              this.facetOptionSpecs(),
              (opt: FacetOptionSpecDto, idx: number) => {
                if (idx > 0) {
                  Row()
                    .width('100%')
                    .height(0.5)
                    .backgroundColor(this.palette.separator)
                    .margin({ left: 14 })
                }
                Row({ space: 10 }) {
                  if (opt.agentId.length > 0) {
                    AgentLogoView({
                      agentId: opt.agentId,
                      sizeVp: 20,
                      isDark: this.palette.isDark,
                    })
                  } else if (opt.hasMachineBadge) {
                    EnvironmentBadgeView({
                      platform: opt.machinePlatform,
                      machineName: opt.machineName,
                      online: opt.machineOnline,
                      sizeVp: 24,
                      tiled: true,
                      showDot: true,
                      isDark: this.palette.isDark,
                    })
                  } else if (opt.isFolder) {
                    FolderBadgeIconView({
                      sizeVp: 18,
                      color: this.palette.brandAccent,
                      badge: '',
                      cutoutHex: this.palette.surface,
                    })
                  } else if (opt.dotColor.length > 0) {
                    Row()
                      .width(8)
                      .height(8)
                      .borderRadius(4)
                      .backgroundColor(opt.dotColor)
                  }

                  Text(opt.label)
                    .fontSize(14.5)
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)

                  if (opt.selected) {
                    HermeshSymbol({
                      name: 'checkmark',
                      sizeVp: 14.5,
                      color: this.palette.brandAccent,
                      strokeWidth: 2.2,
                    })
                  }
                }
                .width('100%')
                .padding({ left: 14, right: 14, top: 11, bottom: 11 })
                .onClick(() => {
                  this.handleFacetOptionSelect(opt.id);
                })
              },
              (opt: FacetOptionSpecDto) => opt.renderKey
            )
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(16)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .clip(true)
        }
        .width('100%')
        .constraintSize({ maxHeight: 380 })
        .scrollBar(BarState.Off)
        .align(Alignment.Top)
      }
      .width('100%')
      .constraintSize({ maxWidth: 540 })
      .padding({ left: 16, right: 16, top: 10, bottom: 24 })
      .backgroundColor(this.palette.bg)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5, left: 0.5, right: 0.5 }, color: this.palette.border })
      .shadow({ radius: 28, color: '#33000000', offsetX: 0, offsetY: -6 })
      .onClick(() => {})
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#52000000')
    .justifyContent(FlexAlign.End)
    .onClick(() => {
      this.activeFacetModal = '';
    })
  }
}

// ============================================================================
// 4. ImportSessionsSheetView
// ============================================================================

@Component
export struct ImportSessionsSheetView {
  @Prop world: WorldSnapshotDto = AppStore.instance.world;
  @Prop machineId: string = '';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State selectedMachineId: string = '';
  @State selectedInstanceId: string = '';
  @State query: string = '';

  @State importView: ImportableSessionsViewDto | null = null;
  @State loading: boolean = false;
  @State loadError: string = '';
  @State autoImport: boolean = false;

  @State collapsedFolders: Array<string> = [];
  @State selectedNativeIds: Array<string> = [];
  @State selectedWholeFolders: Array<string> = [];

  @State activeJob: ImportJobDto | null = null;
  @State startingImport: boolean = false;

  private searchTimer: number = -1;
  private pollTimer: number = -1;
  private loadSeq: number = 0;
  private pendingBatchQueue: Array<PendingImportBatchItemDto> = [];
  private batchCompletedDone: number = 0;
  private batchCompletedFailed: number = 0;
  private batchCompletedTotal: number = 0;
  private batchCompletedItems: Array<ImportStatusItemDto> = [];

  aboutToAppear(): void {
    this.selectedMachineId = this.resolveMachineId(this.machineId);
    const agents = this.cliAgentsForMachine(this.selectedMachineId);
    this.selectedInstanceId = agents.length > 0 ? agents[0].instanceId : 'claude';
    this.loadImportable();
  }

  aboutToDisappear(): void {
    if (this.searchTimer >= 0) {
      clearTimeout(this.searchTimer);
      this.searchTimer = -1;
    }
    this.clearPollTimer();
  }

  private clearPollTimer(): void {
    if (this.pollTimer >= 0) {
      clearTimeout(this.pollTimer);
      this.pollTimer = -1;
    }
  }

  private resolveMachineId(initialId: string): string {
    if (initialId.length > 0) {
      for (let i = 0; i < this.world.machines.length; i++) {
        if (this.world.machines[i].machineId === initialId) {
          return initialId;
        }
      }
    }
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].online || this.world.machines[i].local) {
        return this.world.machines[i].machineId;
      }
    }
    return this.world.machines.length > 0 ? this.world.machines[0].machineId : initialId;
  }

  private cliAgentsForMachine(mid: string): Array<CliAgentChoiceDto> {
    const out: Array<CliAgentChoiceDto> = [];
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === mid) {
        const agents = this.world.machines[i].agents;
        for (let j = 0; j < agents.length; j++) {
          const ag = agents[j];
          if (ag.name.length > 0 && ag.name !== 'her') {
            const item: CliAgentChoiceDto = {
              instanceId: ag.name,
              title: ag.title.length > 0 ? ag.title : codingAgentTitle(ag.name),
            };
            out.push(item);
          }
        }
        break;
      }
    }
    if (out.length === 0) {
      for (let i = 0; i < FALLBACK_CLI_AGENTS.length; i++) {
        const id = FALLBACK_CLI_AGENTS[i];
        const item: CliAgentChoiceDto = {
          instanceId: id,
          title: codingAgentTitle(id),
        };
        out.push(item);
      }
    }
    return out;
  }

  private pickMachine(mid: string): void {
    if (this.selectedMachineId === mid) return;
    triggerLightHaptic();
    this.selectedMachineId = mid;
    const agents = this.cliAgentsForMachine(mid);
    let hasCurrent = false;
    for (let i = 0; i < agents.length; i++) {
      if (agents[i].instanceId === this.selectedInstanceId) {
        hasCurrent = true;
        break;
      }
    }
    if (!hasCurrent && agents.length > 0) {
      this.selectedInstanceId = agents[0].instanceId;
    }
    this.selectedNativeIds = [];
    this.selectedWholeFolders = [];
    this.loadImportable();
  }

  private pickInstance(instId: string): void {
    if (this.selectedInstanceId === instId) return;
    triggerLightHaptic();
    this.selectedInstanceId = instId;
    this.selectedNativeIds = [];
    this.selectedWholeFolders = [];
    this.loadImportable();
  }

  private onQueryChanged(next: string): void {
    this.query = next;
    if (this.searchTimer >= 0) {
      clearTimeout(this.searchTimer);
      this.searchTimer = -1;
    }
    this.searchTimer = setTimeout(() => {
      this.searchTimer = -1;
      this.loadImportable();
    }, 250);
  }

  private async loadImportable(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.selectedMachineId.length === 0 || this.selectedInstanceId.length === 0) {
      return;
    }
    const seq = ++this.loadSeq;
    this.loading = true;
    this.loadError = '';
    try {
      const res = await eng.listImportableCliSessions(
        this.selectedMachineId,
        this.selectedInstanceId,
        this.query.trim()
      );
      if (seq !== this.loadSeq) return;
      this.importView = res;
      this.autoImport = res.autoImport;
    } catch (err) {
      if (seq === this.loadSeq) {
        this.loadError = err instanceof Error ? err.message : String(err);
      }
    } finally {
      if (seq === this.loadSeq) {
        this.loading = false;
      }
    }
  }

  private async handleToggleAutoImport(enabled: boolean): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || enabled === this.autoImport) return;
    const prev = this.autoImport;
    this.autoImport = enabled;
    try {
      await eng.setCliAutoImport(this.selectedMachineId, this.selectedInstanceId, enabled);
    } catch (err) {
      this.autoImport = prev;
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private unimportedIdsInFolder(f: ImportableFolderDto): Array<string> {
    const out: Array<string> = [];
    for (let i = 0; i < f.sessions.length; i++) {
      if (f.sessions[i].importedSessionId.length === 0) {
        out.push(f.sessions[i].nativeId);
      }
    }
    return out;
  }

  private isFolderFullySelected(f: ImportableFolderDto): boolean {
    if (this.selectedWholeFolders.includes(f.path)) return true;
    const ids = this.unimportedIdsInFolder(f);
    if (ids.length === 0) return false;
    for (let i = 0; i < ids.length; i++) {
      if (!this.selectedNativeIds.includes(ids[i])) return false;
    }
    return true;
  }

  private isFolderAllImported(f: ImportableFolderDto): boolean {
    const ids = this.unimportedIdsInFolder(f);
    return ids.length === 0 && f.count > 0 && f.imported >= f.count;
  }

  private isFolderPartiallySelected(f: ImportableFolderDto): boolean {
    if (this.isFolderFullySelected(f)) return false;
    const ids = this.unimportedIdsInFolder(f);
    for (let i = 0; i < ids.length; i++) {
      if (this.selectedNativeIds.includes(ids[i])) {
        return true;
      }
    }
    return false;
  }

  private toggleFolderCheck(f: ImportableFolderDto): void {
    if (f.missing || (this.activeJob !== null && this.activeJob.running)) return;
    triggerLightHaptic();
    const ids = this.unimportedIdsInFolder(f);
    if (ids.length === 0) {
      if (f.count > f.imported) {
        this.selectedWholeFolders = toggleStringInList(this.selectedWholeFolders, f.path);
      }
      return;
    }
    if (this.isFolderFullySelected(f)) {
      let next = this.selectedNativeIds.slice();
      for (let i = 0; i < ids.length; i++) {
        next = removeStringFromList(next, ids[i]);
      }
      this.selectedNativeIds = next;
      this.selectedWholeFolders = removeStringFromList(this.selectedWholeFolders, f.path);
    } else {
      let next = this.selectedNativeIds.slice();
      for (let i = 0; i < ids.length; i++) {
        next = addUniqueString(next, ids[i]);
      }
      this.selectedNativeIds = next;
    }
  }

  private toggleSessionCheck(item: ImportableSessionItemDto): void {
    if (item.importedSessionId.length > 0) {
      this.openImportedSession(item.importedSessionId);
      return;
    }
    const jobItem = this.findJobItem(item.nativeId);
    if (jobItem !== null && jobItem.sessionId.length > 0) {
      this.openImportedSession(jobItem.sessionId);
      return;
    }
    if (this.activeJob !== null && this.activeJob.running) return;
    triggerLightHaptic();
    this.selectedNativeIds = toggleStringInList(this.selectedNativeIds, item.nativeId);
  }

  private selectAllVisible(): void {
    const view = this.importView;
    if (view === null) return;
    triggerLightHaptic();
    let next = this.selectedNativeIds.slice();
    let nextWholeFolders = this.selectedWholeFolders.slice();
    for (let i = 0; i < view.folders.length; i++) {
      const f = view.folders[i];
      if (!f.missing) {
        const ids = this.unimportedIdsInFolder(f);
        if (ids.length === 0 && f.count > f.imported) {
          nextWholeFolders = addUniqueString(nextWholeFolders, f.path);
        } else {
          for (let j = 0; j < ids.length; j++) {
            next = addUniqueString(next, ids[j]);
          }
        }
      }
    }
    for (let i = 0; i < view.sessions.length; i++) {
      if (view.sessions[i].importedSessionId.length === 0) {
        next = addUniqueString(next, view.sessions[i].nativeId);
      }
    }
    this.selectedNativeIds = next;
    this.selectedWholeFolders = nextWholeFolders;
  }

  private clearAllSelections(): void {
    triggerLightHaptic();
    this.selectedNativeIds = [];
    this.selectedWholeFolders = [];
  }

  private totalSelectedCount(): number {
    return this.selectedNativeIds.length + this.selectedWholeFolders.length;
  }

  private singleFolderForSelectedIds(): string {
    const view = this.importView;
    if (view === null || this.selectedNativeIds.length === 0) return '';
    let detected = '';
    for (let i = 0; i < this.selectedNativeIds.length; i++) {
      const nid = this.selectedNativeIds[i];
      const folder = this.findFolderForNativeId(view, nid);
      if (folder.length === 0) return '';
      if (detected.length === 0) {
        detected = folder;
      } else if (detected !== folder) {
        return '';
      }
    }
    return detected;
  }

  private findFolderForNativeId(view: ImportableSessionsViewDto, nativeId: string): string {
    for (let i = 0; i < view.folders.length; i++) {
      const f = view.folders[i];
      for (let j = 0; j < f.sessions.length; j++) {
        if (f.sessions[j].nativeId === nativeId) {
          return f.path;
        }
      }
    }
    for (let i = 0; i < view.sessions.length; i++) {
      if (view.sessions[i].nativeId === nativeId) {
        return view.sessions[i].folder;
      }
    }
    return '';
  }

  private findJobItem(nativeId: string): ImportStatusItemDto | null {
    if (this.activeJob === null) return null;
    for (let i = 0; i < this.activeJob.items.length; i++) {
      if (this.activeJob.items[i].nativeId === nativeId) {
        return this.activeJob.items[i];
      }
    }
    return null;
  }

  private mergeBatchJobView(job: ImportJobDto, forceRunning: boolean): ImportJobDto {
    const combined: ImportJobDto = {
      jobId: job.jobId,
      instanceId: job.instanceId,
      total: this.batchCompletedTotal + job.total + this.pendingBatchQueue.length,
      done: this.batchCompletedDone + job.done,
      failed: this.batchCompletedFailed + job.failed,
      running: job.running || forceRunning,
      stopped: job.stopped,
      startedAtSec: job.startedAtSec,
      items: this.batchCompletedItems.concat(job.items),
    };
    return combined;
  }

  private recordFinishedSubJob(job: ImportJobDto): void {
    this.batchCompletedDone += job.done;
    this.batchCompletedFailed += job.failed;
    this.batchCompletedTotal += job.total;
    this.batchCompletedItems = this.batchCompletedItems.concat(job.items);
  }

  private async startImport(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.startingImport || this.totalSelectedCount() === 0) return;
    if (this.activeJob !== null && this.activeJob.running) return;
    triggerLightHaptic();

    const queue: Array<PendingImportBatchItemDto> = [];
    if (this.selectedNativeIds.length > 0) {
      const idsBatch: PendingImportBatchItemDto = {
        nativeIds: this.selectedNativeIds.slice(),
        folder: this.singleFolderForSelectedIds(),
      };
      queue.push(idsBatch);
    }
    for (let i = 0; i < this.selectedWholeFolders.length; i++) {
      const folderBatch: PendingImportBatchItemDto = {
        nativeIds: [],
        folder: this.selectedWholeFolders[i],
      };
      queue.push(folderBatch);
    }
    if (queue.length === 0) return;

    this.pendingBatchQueue = queue;
    this.batchCompletedDone = 0;
    this.batchCompletedFailed = 0;
    this.batchCompletedTotal = 0;
    this.batchCompletedItems = [];
    this.startingImport = true;
    try {
      await this.launchNextQueuedImport();
    } catch (err) {
      this.pendingBatchQueue = [];
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.startingImport = false;
    }
  }

  private async launchNextQueuedImport(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    while (this.pendingBatchQueue.length > 0) {
      const nextItem = this.pendingBatchQueue[0];
      this.pendingBatchQueue = this.pendingBatchQueue.slice(1);
      const startedJob = await eng.importCliSessions(
        this.selectedMachineId,
        this.selectedInstanceId,
        nextItem.nativeIds,
        nextItem.folder
      );
      if (startedJob.running) {
        this.activeJob = this.mergeBatchJobView(startedJob, this.pendingBatchQueue.length > 0);
        this.scheduleJobPoll();
        return;
      }
      if (startedJob.stopped || this.pendingBatchQueue.length === 0) {
        this.activeJob = this.mergeBatchJobView(startedJob, false);
        this.pendingBatchQueue = [];
        this.onJobFinished();
        return;
      }
      this.recordFinishedSubJob(startedJob);
      this.activeJob = {
        jobId: startedJob.jobId,
        instanceId: startedJob.instanceId,
        total: this.batchCompletedTotal + this.pendingBatchQueue.length,
        done: this.batchCompletedDone,
        failed: this.batchCompletedFailed,
        running: true,
        stopped: false,
        startedAtSec: startedJob.startedAtSec,
        items: this.batchCompletedItems,
      };
    }
    this.onJobFinished();
  }

  private scheduleJobPoll(): void {
    this.clearPollTimer();
    this.pollTimer = setTimeout(() => {
      this.pollTimer = -1;
      this.pollCurrentJob();
    }, 800);
  }

  private async pollCurrentJob(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const job = this.activeJob;
    if (eng === null || job === null || job.jobId.length === 0) return;
    try {
      const updated = await eng.pollImportJob(this.selectedMachineId, job.jobId);
      if (updated.running) {
        this.activeJob = this.mergeBatchJobView(updated, this.pendingBatchQueue.length > 0);
        this.scheduleJobPoll();
      } else if (!updated.stopped && this.pendingBatchQueue.length > 0) {
        this.recordFinishedSubJob(updated);
        await this.launchNextQueuedImport();
      } else {
        this.activeJob = this.mergeBatchJobView(updated, false);
        this.pendingBatchQueue = [];
        this.onJobFinished();
      }
    } catch (err) {
      this.pendingBatchQueue = [];
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private onJobFinished(): void {
    this.clearPollTimer();
    this.pendingBatchQueue = [];
    this.selectedNativeIds = [];
    this.selectedWholeFolders = [];
    this.loadImportable();
  }

  private async handleStopJob(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const job = this.activeJob;
    this.pendingBatchQueue = [];
    if (eng === null || job === null || !job.running) return;
    triggerLightHaptic();
    try {
      await eng.stopCliImportJob(this.selectedMachineId, job.jobId);
      const updated = await eng.pollImportJob(this.selectedMachineId, job.jobId);
      this.activeJob = this.mergeBatchJobView(updated, false);
      if (!updated.running) {
        this.onJobFinished();
      }
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private openImportedSession(sessionId: string): void {
    triggerLightHaptic();
    AppStore.instance.closeSheet();
    AppStore.instance.openSessionById(sessionId, this.selectedMachineId, false);
  }

  build() {
    Column({ space: 0 }) {
      // Top 36x4vp drag grabber pill
      Row()
        .width(36)
        .height(4)
        .borderRadius(2)
        .backgroundColor(this.palette.fill3)
        .margin({ top: 8, bottom: 2 })

      // Header bar with 30x30 circular xmark close button
      Row() {
        Text(L('Task History'))
          .fontSize(18)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
        Blank()
        Row() {
          HermeshSymbol({
            name: 'xmark',
            sizeVp: 13,
            color: this.palette.inkSecondary,
            strokeWidth: 2.1,
          })
        }
        .width(30)
        .height(30)
        .borderRadius(15)
        .backgroundColor(this.palette.fill2)
        .justifyContent(FlexAlign.Center)
        .accessibilityDescription(L('Close'))
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.closeSheet();
        })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 8, bottom: 10 })

      // Machine picker strip (brandAccent-bordered surface / brandAccentSoft active pills + EnvironmentBadgeView)
      if (this.world.machines.length > 0) {
        Scroll() {
          Row({ space: 8 }) {
            ForEach(
              this.world.machines,
              (m: MachineDto) => {
                Row({ space: 7 }) {
                  EnvironmentBadgeView({
                    platform: m.platform,
                    machineName: m.name,
                    online: m.online || m.local,
                    sizeVp: 18,
                    tiled: false,
                    showDot: true,
                    isDark: this.palette.isDark,
                  })
                  Text(m.name)
                    .fontSize(13)
                    .fontWeight(this.selectedMachineId === m.machineId ? FontWeight.Bold : FontWeight.Medium)
                    .fontColor(this.selectedMachineId === m.machineId ? this.palette.brandAccent : this.palette.ink)
                }
                .height(34)
                .padding({ left: 11, right: 12 })
                .borderRadius(17)
                .backgroundColor(
                  this.selectedMachineId === m.machineId ? this.palette.brandAccentSoft : this.palette.surface
                )
                .border({
                  width: this.selectedMachineId === m.machineId ? 1.25 : 0.5,
                  color: this.selectedMachineId === m.machineId ? this.palette.brandAccent : this.palette.border,
                })
                .onClick(() => {
                  this.pickMachine(m.machineId);
                })
              },
              (m: MachineDto) => `imp-m-${m.machineId}-${this.selectedMachineId}-${m.online}`
            )
          }
          .padding({ left: 16, right: 16, bottom: 8 })
        }
        .scrollable(ScrollDirection.Horizontal)
        .scrollBar(BarState.Off)
        .width('100%')
      }

      // CLI Agent instance picker strip (brandAccent-bordered surface / brandAccentSoft active pills + full-bleed AgentLogoView, NEVER dark logo on black!)
      Scroll() {
        Row({ space: 8 }) {
          ForEach(
            this.cliAgentsForMachine(this.selectedMachineId),
            (ag: CliAgentChoiceDto) => {
              Row({ space: 7 }) {
                AgentLogoView({
                  agentId: ag.instanceId,
                  sizeVp: 18,
                  isDark: this.palette.isDark,
                })
                Text(ag.title)
                  .fontSize(13)
                  .fontWeight(this.selectedInstanceId === ag.instanceId ? FontWeight.Bold : FontWeight.Medium)
                  .fontColor(this.selectedInstanceId === ag.instanceId ? this.palette.brandAccent : this.palette.ink)
              }
              .height(34)
              .padding({ left: 10, right: 12 })
              .borderRadius(17)
              .backgroundColor(
                this.selectedInstanceId === ag.instanceId ? this.palette.brandAccentSoft : this.palette.surface
              )
              .border({
                width: this.selectedInstanceId === ag.instanceId ? 1.25 : 0.5,
                color: this.selectedInstanceId === ag.instanceId ? this.palette.brandAccent : this.palette.border,
              })
              .onClick(() => {
                this.pickInstance(ag.instanceId);
              })
            },
            (ag: CliAgentChoiceDto) => `imp-ag-${ag.instanceId}-${this.selectedInstanceId}`
          )
        }
        .padding({ left: 16, right: 16, bottom: 8 })
      }
      .scrollable(ScrollDirection.Horizontal)
      .scrollBar(BarState.Off)
      .width('100%')

      // Search input + Auto-import switch
      Column({ space: 8 }) {
        Row({ space: 8 }) {
          HermeshSymbol({
            name: 'magnifyingglass',
            sizeVp: 15,
            color: this.palette.inkSecondary,
            strokeWidth: 1.85,
          })

          TextInput({ text: this.query, placeholder: L('Search sessions') })
            .layoutWeight(1)
            .height(38)
            .fontSize(13.5)
            .fontColor(this.palette.ink)
            .backgroundColor('transparent')
            .padding({ left: 0, right: 0 })
            .onChange((v: string) => {
              this.onQueryChanged(v);
            })

          if (this.query.length > 0) {
            Row() {
              HermeshSymbol({
                name: 'xmark.circle.fill',
                sizeVp: 16,
                color: this.palette.inkTertiary,
              })
            }
            .width(24)
            .height(24)
            .justifyContent(FlexAlign.Center)
            .onClick(() => {
              this.onQueryChanged('');
            })
          }
        }
        .width('100%')
        .padding({ left: 12, right: 8 })
        .backgroundColor(this.palette.surface)
        .borderRadius(12)
        .border({ width: 0.5, color: this.palette.borderSubtle })

        Row() {
          Text(`${L('Auto')} · ${L('Sync')}`)
            .fontSize(13.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
            .layoutWeight(1)

          Toggle({ type: ToggleType.Switch, isOn: this.autoImport })
            .selectedColor(this.palette.brandAccent)
            .onChange((isOn: boolean) => {
              this.handleToggleAutoImport(isOn);
            })
        }
        .width('100%')
        .padding({ left: 14, right: 12, top: 7, bottom: 7 })
        .backgroundColor(this.palette.surface)
        .borderRadius(12)
        .border({ width: 0.5, color: this.palette.borderSubtle })
      }
      .width('100%')
      .padding({ left: 16, right: 16, bottom: 8 })

      // Folder & session checklist body
      this.renderImportBody()

      // Active job progress bar OR Import action footer
      this.renderImportFooter()
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }

  @Builder
  renderImportBody() {
    if (this.loading && this.importView === null) {
      Column({ space: 10 }) {
        MovingMarkView({
          sizeVp: 26,
          motion: 'pulse',
          isDark: this.palette.isDark,
        })
        Text(L('Reading your sessions…'))
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')
      .layoutWeight(1)
      .justifyContent(FlexAlign.Center)
    } else if (this.loadError.length > 0) {
      Column({ space: 10 }) {
        HermeshSymbol({
          name: 'exclamationmark.triangle',
          sizeVp: 28,
          color: this.palette.danger,
          strokeWidth: 1.8,
        })
        Text(this.loadError)
          .fontSize(13)
          .fontColor(this.palette.danger)
          .textAlign(TextAlign.Center)
        Button(L('Retry'))
          .height(36)
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(18)
          .padding({ left: 18, right: 18 })
          .onClick(() => {
            this.loadImportable();
          })
      }
      .width('100%')
      .layoutWeight(1)
      .justifyContent(FlexAlign.Center)
      .padding(24)
    } else if (
      this.importView === null ||
      (this.importView.folders.length === 0 && this.importView.sessions.length === 0)
    ) {
      Column({ space: 8 }) {
        Text(this.query.trim().length > 0 ? L('No Results for “%@”', this.query.trim()) : L('No sessions yet'))
          .fontSize(15)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')
      .layoutWeight(1)
      .justifyContent(FlexAlign.Center)
      .padding(24)
    } else {
      Column({ space: 6 }) {
        Row({ space: 10 }) {
          Text(L('%lld sessions', this.importView.total))
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
          Blank()
          Text(L('Select All'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .onClick(() => {
              this.selectAllVisible();
            })
          if (this.totalSelectedCount() > 0) {
            Text(L('Clear'))
              .fontSize(12.5)
              .fontColor(this.palette.inkSecondary)
              .onClick(() => {
                this.clearAllSelections();
              })
          }
          Row({ space: 3 }) {
            HermeshSymbol({
              name: 'arrow.clockwise',
              sizeVp: 12,
              color: this.palette.inkSecondary,
              strokeWidth: 1.9,
            })
            Text(L('Refresh'))
              .fontSize(12.5)
              .fontColor(this.palette.inkSecondary)
          }
          .onClick(() => {
            triggerLightHaptic();
            this.loadImportable();
          })
        }
        .width('100%')
        .padding({ left: 16, right: 16 })

        List({ space: 8 }) {
          if (this.query.trim().length > 0 && this.importView.sessions.length > 0) {
            ForEach(
              this.importView.sessions,
              (item: ImportableSessionItemDto) => {
                ListItem() {
                  Column() {
                    this.renderImportableSessionRow(item, true)
                  }
                  .width('100%')
                  .backgroundColor(this.palette.surface)
                  .borderRadius(12)
                  .border({ width: 0.5, color: this.palette.borderSubtle })
                }
              },
              (item: ImportableSessionItemDto) =>
                `imp-s-${item.nativeId}-${this.selectedNativeIds.includes(item.nativeId)}-${item.importedSessionId}`
            )
          } else {
            ForEach(
              this.importView.folders,
              (f: ImportableFolderDto) => {
                ListItem() {
                  this.renderImportableFolderCard(f)
                }
              },
              (f: ImportableFolderDto) =>
                `imp-f-${f.path}-${this.isFolderFullySelected(f)}-${this.isFolderPartiallySelected(f)}-${this.collapsedFolders.includes(f.path)}-${this.selectedNativeIds.length}`
            )

            if (this.importView.folders.length === 0) {
              ForEach(
                this.importView.sessions,
                (item: ImportableSessionItemDto) => {
                  ListItem() {
                    Column() {
                      this.renderImportableSessionRow(item, true)
                    }
                    .width('100%')
                    .backgroundColor(this.palette.surface)
                    .borderRadius(12)
                    .border({ width: 0.5, color: this.palette.borderSubtle })
                  }
                },
                (item: ImportableSessionItemDto) =>
                  `imp-flat-${item.nativeId}-${this.selectedNativeIds.includes(item.nativeId)}-${item.importedSessionId}`
              )
            }
          }
        }
        .width('100%')
        .layoutWeight(1)
        .padding({ left: 16, right: 16, bottom: 8 })
      }
      .width('100%')
      .layoutWeight(1)
    }
  }

  @Builder
  renderImportableFolderCard(f: ImportableFolderDto) {
    Column({ space: 6 }) {
      Row({ space: 10 }) {
        // 3-state brandAccent rounded-square checkbox (checkmark / indeterminate minus / unchecked) or imported circle
        if (this.isFolderAllImported(f)) {
          Row() {
            HermeshSymbol({
              name: 'checkmark',
              sizeVp: 11.5,
              color: this.palette.success,
              strokeWidth: 2.3,
            })
          }
          .width(20)
          .height(20)
          .borderRadius(10)
          .backgroundColor(this.palette.successSoft)
          .justifyContent(FlexAlign.Center)
        } else {
          Row() {
            if (this.isFolderFullySelected(f)) {
              HermeshSymbol({
                name: 'checkmark',
                sizeVp: 12,
                color: '#FFFFFF',
                strokeWidth: 2.4,
              })
            } else if (this.isFolderPartiallySelected(f)) {
              HermeshSymbol({
                name: 'minus',
                sizeVp: 12,
                color: '#FFFFFF',
                strokeWidth: 2.4,
              })
            }
          }
          .width(20)
          .height(20)
          .borderRadius(6)
          .backgroundColor(
            this.isFolderFullySelected(f) || this.isFolderPartiallySelected(f)
              ? this.palette.brandAccent
              : 'transparent'
          )
          .border({
            width: 1.25,
            color:
              this.isFolderFullySelected(f) || this.isFolderPartiallySelected(f)
                ? this.palette.brandAccent
                : this.palette.border,
          })
          .justifyContent(FlexAlign.Center)
          .onClick(() => {
            this.toggleFolderCheck(f);
          })
        }

        FolderBadgeIconView({
          sizeVp: 20,
          color: f.temporary ? this.palette.inkSecondary : this.palette.brandAccent,
          badge: '',
          cutoutHex: this.palette.surface,
        })
          .onClick(() => {
            triggerLightHaptic();
            this.collapsedFolders = toggleStringInList(this.collapsedFolders, f.path);
          })

        Column({ space: 2 }) {
          Text(f.temporary ? L('Temporary Workspace') : f.name)
            .fontSize(14)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          if (f.path.length > 0) {
            Text(f.path)
              .fontFamily('monospace')
              .fontSize(11)
              .fontColor(this.palette.inkTertiary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }
        .alignItems(HorizontalAlign.Start)
        .layoutWeight(1)
        .onClick(() => {
          triggerLightHaptic();
          this.collapsedFolders = toggleStringInList(this.collapsedFolders, f.path);
        })

        Text(L('%lld sessions', f.count))
          .fontSize(11.5)
          .fontFeature('"tnum" 1')
          .fontColor(this.palette.inkSecondary)

        Row() {
          HermeshSymbol({
            name: this.collapsedFolders.includes(f.path) ? 'chevron.right' : 'chevron.down',
            sizeVp: 12,
            color: this.palette.inkTertiary,
            strokeWidth: 2.0,
          })
        }
        .width(22)
        .height(22)
        .justifyContent(FlexAlign.Center)
        .onClick(() => {
          triggerLightHaptic();
          this.collapsedFolders = toggleStringInList(this.collapsedFolders, f.path);
        })
      }
      .width('100%')

      if (!this.collapsedFolders.includes(f.path) && f.sessions.length > 0) {
        Column({ space: 0 }) {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
            .margin({ bottom: 4 })

          ForEach(
            f.sessions,
            (s: ImportableSessionItemDto, sIdx: number) => {
              if (sIdx > 0) {
                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ left: 38 })
              }
              this.renderImportableSessionRow(s, false)
            },
            (s: ImportableSessionItemDto, sIdx: number) =>
              `imp-fs-${sIdx}-${s.nativeId}-${this.selectedNativeIds.includes(s.nativeId)}-${s.importedSessionId}`
          )
        }
        .width('100%')
        .padding({ top: 4 })
      }
    }
    .width('100%')
    .padding(12)
    .backgroundColor(this.palette.surface)
    .borderRadius(16)
    .border({ width: 0.5, color: this.palette.borderSubtle })
  }

  @Builder
  renderImportableSessionRow(s: ImportableSessionItemDto, showFolder: boolean) {
    Row({ space: 10 }) {
      if (s.importedSessionId.length > 0) {
        Row() {
          HermeshSymbol({
            name: 'checkmark',
            sizeVp: 11.5,
            color: this.palette.success,
            strokeWidth: 2.3,
          })
        }
        .width(20)
        .height(20)
        .borderRadius(10)
        .backgroundColor(this.palette.successSoft)
        .justifyContent(FlexAlign.Center)
      } else {
        Row() {
          if (this.selectedNativeIds.includes(s.nativeId)) {
            HermeshSymbol({
              name: 'checkmark',
              sizeVp: 11.5,
              color: '#FFFFFF',
              strokeWidth: 2.4,
            })
          }
        }
        .width(20)
        .height(20)
        .borderRadius(6)
        .backgroundColor(this.selectedNativeIds.includes(s.nativeId) ? this.palette.brandAccent : 'transparent')
        .border({
          width: 1.25,
          color: this.selectedNativeIds.includes(s.nativeId) ? this.palette.brandAccent : this.palette.border,
        })
        .justifyContent(FlexAlign.Center)
      }

      Column({ space: 2 }) {
        Text(s.title.length > 0 ? s.title : s.preview)
          .fontSize(13.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
        if (s.preview.length > 0 && s.title.length > 0) {
          Text(s.preview)
            .fontSize(11.5)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        } else if (showFolder && s.folder.length > 0) {
          Text(s.folder)
            .fontFamily('monospace')
            .fontSize(11)
            .fontColor(this.palette.inkTertiary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
      }
      .alignItems(HorizontalAlign.Start)
      .layoutWeight(1)

      if (s.importedSessionId.length > 0) {
        Row({ space: 3 }) {
          Text(L('Open'))
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
          HermeshSymbol({
            name: 'arrow.up.right',
            sizeVp: 10.5,
            color: this.palette.brandAccent,
            strokeWidth: 2.0,
          })
        }
      } else {
        Text(s.updatedText)
          .fontSize(11.5)
          .fontFeature('"tnum" 1')
          .fontColor(this.palette.inkTertiary)
      }
    }
    .width('100%')
    .padding({ left: 8, right: 8, top: 8, bottom: 8 })
    .borderRadius(10)
    .backgroundColor(this.selectedNativeIds.includes(s.nativeId) ? this.palette.brandAccentSoft : 'transparent')
    .onClick(() => {
      this.toggleSessionCheck(s);
    })
  }

  @Builder
  renderImportFooter() {
    if (this.activeJob !== null && this.activeJob.running) {
      Column({ space: 8 }) {
        Row({ space: 10 }) {
          Text(`${L('Running')} · ${this.activeJob.done} / ${this.activeJob.total}`)
            .fontSize(13)
            .fontWeight(FontWeight.Bold)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.ink)
            .layoutWeight(1)

          if (this.activeJob.failed > 0) {
            Text(L('%lld failed', this.activeJob.failed))
              .fontSize(12)
              .fontFeature('"tnum" 1')
              .fontColor(this.palette.danger)
          }

          Button(L('Stop'))
            .height(34)
            .fontSize(12.5)
            .fontWeight(FontWeight.Bold)
            .backgroundColor(this.palette.dangerSoft)
            .fontColor(this.palette.danger)
            .borderRadius(17)
            .padding({ left: 14, right: 14 })
            .onClick(() => {
              this.handleStopJob();
            })
        }
        .width('100%')

        Progress({
          value: this.activeJob.done + this.activeJob.failed,
          total: Math.max(1, this.activeJob.total),
          type: ProgressType.Linear,
        })
          .color(this.palette.brandAccent)
          .width('100%')
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 16 })
      .backgroundColor(this.palette.surface)
      .border({ width: { top: 0.5 }, color: this.palette.border })
    } else {
      Row({ space: 10 }) {
        if (this.activeJob !== null && !this.activeJob.running) {
          Text(
            this.activeJob.stopped
              ? `${L('Stopped')} (${this.activeJob.done} / ${this.activeJob.total})`
              : this.activeJob.failed > 0
                ? `${L('Completed')} · ${L('%lld failed', this.activeJob.failed)}`
                : `${L('Completed')} (${this.activeJob.done} / ${this.activeJob.total})`
          )
            .fontSize(12.5)
            .fontFeature('"tnum" 1')
            .fontColor(this.activeJob.failed > 0 ? this.palette.warning : this.palette.inkSecondary)
            .layoutWeight(1)
        } else {
          Text(L('%lld sessions', this.totalSelectedCount()))
            .fontSize(12.5)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
            .layoutWeight(1)
        }

        Button(L('Cancel'))
          .height(38)
          .fontSize(13.5)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.inkSecondary)
          .borderRadius(19)
          .padding({ left: 16, right: 16 })
          .onClick(() => {
            AppStore.instance.closeSheet();
          })

        Button(`${L('Add')}${this.totalSelectedCount() > 0 ? ` (${this.totalSelectedCount()})` : ''}`)
          .height(38)
          .fontSize(13.5)
          .fontWeight(FontWeight.Bold)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(19)
          .padding({ left: 18, right: 18 })
          .opacity(this.totalSelectedCount() > 0 && !this.startingImport ? 1.0 : 0.4)
          .enabled(this.totalSelectedCount() > 0 && !this.startingImport)
          .onClick(() => {
            this.startImport();
          })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 16 })
      .backgroundColor(this.palette.surface)
      .border({ width: { top: 0.5 }, color: this.palette.border })
    }
  }
}
