// Session Info, Directory-Grouped Unified Changes, Cross-Environment Migration Stream & Resolver,
// Live Multi-User Collaboration Share / Who's Here / Accept Invite, and Web Page Publish Sheets.

import { image } from '@kit.ImageKit';
import {
  AgentLogoView,
  copyTextToClipboard,
  EnvironmentBadgeView,
  HermeshPalette,
  HermeshSymbol,
  LIGHT_PALETTE,
  SessionFileIconView,
  SharedGitDeliveryGlyphView,
  triggerLightHaptic,
} from '../design/Theme';
import {
  ArchiveCheckResultDto,
  ChangedDirGroup,
  ChangedFileEntry,
  ChangedRepoGroup,
  codingAgentTitle,
  ComposerCatalogDto,
  ComposerModelDto,
  ComposerProviderDto,
  ComposerReasoningChoiceDto,
  DiffHunk,
  DiffLine,
  formatDateOnly,
  formatDateTime,
  GroupedChangesViewDto,
  L,
  MachineDto,
  MigrationDecisionDto,
  MigrationOversizeFileDto,
  MigrationProgressDto,
  MigrationTargetOptionDto,
  ParsedFileDiff,
  PublishedViewerDto,
  RichCheckpointDto,
  RichSessionDetailDto,
  SessionCardDto,
  SessionEmailInviteDto,
  SessionPublishInfoDto,
  SessionShareEntryDto,
  SessionShareJoinRequestDto,
  sessionsL,
  SessionViewerPresenceDto,
  ShareInvitePreviewDto,
  StartMigrationParamsDto,
  StreamHandle,
} from '../gen/hermesh_sdk';
import { AppStore, createRouteEntry, createSheetEntry } from '../model/AppModel';

interface RuntimeModeItem {
  id: string;
  titleKey: string;
  descKey: string;
}

interface SessionSavedConfigDto {
  providerId: string;
  modelSlug: string;
  reasoningEffort: string;
  runtimeMode: string;
}

interface BoldTextSegment {
  text: string;
  bold: boolean;
}

const SHEET_RUNTIME_MODES: Array<RuntimeModeItem> = [
  {
    id: 'supervised',
    titleKey: 'Supervised',
    descKey: 'Asks before each file change, command or outside tool',
  },
  {
    id: 'auto_edits',
    titleKey: 'Auto-Accept Edits',
    descKey: 'Changes files in the project; asks before commands and sensitive files',
  },
  {
    id: 'auto',
    titleKey: 'Smart Auto',
    descKey: 'Changes files and runs routine builds and tests; asks before risky steps',
  },
  {
    id: 'full_access',
    titleKey: 'Full Access',
    descKey: 'Does anything, within the machine’s limit',
  },
];

const SHEET_AVATAR_PALETTE: Array<string> = [
  '#2563EB',
  '#4F46E5',
  '#7C3AED',
  '#DB2777',
  '#D97706',
  '#0891B2',
  '#16A34A',
  '#854D0E',
];

function formatTransferBytes(bytes: number): string {
  const safe = Math.max(0, Math.round(bytes));
  if (safe < 1024) {
    return `${safe} B`;
  }
  if (safe < 1024 * 1024) {
    return `${(safe / 1024).toFixed(1)} KB`;
  }
  if (safe < 1024 * 1024 * 1024) {
    return `${(safe / (1024 * 1024)).toFixed(1)} MB`;
  }
  return `${(safe / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

function sheetBaseName(path: string): string {
  const clean = path.replace(/[\\/]+$/, '');
  const parts = clean.split(/[\\/]/);
  const last = parts.length > 0 ? parts[parts.length - 1] : '';
  return last.length > 0 ? last : path;
}

function sheetDirName(path: string): string {
  const slash = path.lastIndexOf('/');
  return slash > 0 ? path.slice(0, slash) : '';
}

function sheetFileStem(baseName: string): string {
  const dot = baseName.lastIndexOf('.');
  if (dot > 0 && dot < baseName.length - 1) {
    return baseName.slice(0, dot);
  }
  return baseName;
}

function sheetFileExt(baseName: string): string {
  const dot = baseName.lastIndexOf('.');
  if (dot > 0 && dot < baseName.length - 1) {
    return baseName.slice(dot);
  }
  return '';
}

function findWorldMachine(machineId: string): MachineDto | null {
  if (machineId.length === 0) {
    return null;
  }
  const machines = AppStore.instance.world.machines;
  for (let i = 0; i < machines.length; i++) {
    if (machines[i].machineId === machineId) {
      return machines[i];
    }
  }
  return null;
}

function avatarColor(seed: string): string {
  let sum = 0;
  for (let i = 0; i < seed.length; i++) {
    sum = (sum * 31 + seed.charCodeAt(i)) & 0xffff;
  }
  return SHEET_AVATAR_PALETTE[sum % SHEET_AVATAR_PALETTE.length];
}

function avatarInitial(name: string): string {
  const t = name.trim();
  return t.length > 0 ? t.slice(0, 1).toUpperCase() : '?';
}

function looksLikeValidEmail(raw: string): boolean {
  const clean = raw.trim();
  const at = clean.indexOf('@');
  const dot = clean.lastIndexOf('.');
  return clean.length >= 5 && at > 0 && dot > at + 1 && dot + 1 < clean.length && !clean.includes(' ');
}

function resolveMachineForSession(propMachineId: string, sessionId: string): string {
  if (propMachineId.length > 0) {
    return propMachineId;
  }
  const sessions = AppStore.instance.world.sessions;
  for (let i = 0; i < sessions.length; i++) {
    if (sessions[i].sessionId === sessionId && sessions[i].machineId.length > 0) {
      return sessions[i].machineId;
    }
  }
  return AppStore.instance.selectedMachineId;
}

function findWorldSessionCard(sessionId: string): SessionCardDto | null {
  const sessions = AppStore.instance.world.sessions;
  for (let i = 0; i < sessions.length; i++) {
    if (sessions[i].sessionId === sessionId) {
      return sessions[i];
    }
  }
  return null;
}

function effortDisplayLabel(id: string, fallbackLabel: string): string {
  if (id === 'minimal') return L('Minimal');
  if (id === 'low') return L('Low');
  if (id === 'medium') return L('Medium');
  if (id === 'high') return L('High');
  if (id === 'xhigh') return L('Extra High');
  if (id === 'max') return L('Max');
  return fallbackLabel.length > 0 ? fallbackLabel : id;
}

function runtimeModeDisplayTitle(mode: string): string {
  const norm = mode.trim().toLowerCase();
  if (norm === 'supervised') return L('Supervised');
  if (norm === 'auto_edits') return L('Auto-Accept Edits');
  if (norm === 'full_access') return L('Full Access');
  return L('Smart Auto');
}

function shareRoleDisplayName(role: string): string {
  const norm = role.trim().toLowerCase();
  if (norm === 'collaborator_direct') return `${L('Collaborator')} · ${L('Send Directly')}`;
  if (norm === 'collaborator') return `${L('Collaborator')} · ${L('I Confirm')}`;
  return L('Observer');
}

function formatRelativeSeenTime(unixSec: number): string {
  if (unixSec <= 0) {
    return '';
  }
  const now = new Date();
  const d = new Date(unixSec * 1000);
  const diffSec = Math.max(0, Math.floor(now.getTime() / 1000) - Math.floor(unixSec));
  if (diffSec < 60) {
    return sessionsL('just now');
  }
  if (diffSec < 3600) {
    return sessionsL('%lld min ago', Math.max(1, Math.trunc(diffSec / 60)));
  }
  const sameDay =
    d.getFullYear() === now.getFullYear() &&
    d.getMonth() === now.getMonth() &&
    d.getDate() === now.getDate();
  if (sameDay) {
    return sessionsL('%lld hr ago', Math.max(1, Math.trunc(diffSec / 3600)));
  }
  const yest = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1);
  const isYesterday =
    d.getFullYear() === yest.getFullYear() &&
    d.getMonth() === yest.getMonth() &&
    d.getDate() === yest.getDate();
  if (isYesterday) {
    return sessionsL('Yesterday');
  }
  return formatDateOnly(unixSec);
}

function computeDaysLeft(expiresAtSec: number): number {
  if (expiresAtSec <= 0) {
    return 7;
  }
  const diff = expiresAtSec - Math.floor(Date.now() / 1000);
  return Math.max(1, Math.ceil(diff / 86400));
}

function stripHttpScheme(url: string): string {
  return url.replace(/^https?:\/\//i, '');
}

function splitBoldMarkdownSegments(raw: string): Array<BoldTextSegment> {
  const parts = raw.split('**');
  const out: Array<BoldTextSegment> = [];
  for (let i = 0; i < parts.length; i++) {
    if (parts[i].length > 0) {
      out.push({
        text: parts[i],
        bold: i % 2 === 1,
      });
    }
  }
  return out;
}

function readJsonConfigPref(key: string): SessionSavedConfigDto | null {
  const raw = AppStore.instance.getPref(key, '');
  if (raw.length === 0) {
    return null;
  }
  try {
    const parsed = JSON.parse(raw) as SessionSavedConfigDto;
    return {
      providerId: parsed.providerId ?? '',
      modelSlug: parsed.modelSlug ?? '',
      reasoningEffort: parsed.reasoningEffort ?? '',
      runtimeMode: parsed.runtimeMode ?? '',
    };
  } catch {
    return null;
  }
}

function readSavedSessionConfig(sessionId: string): SessionSavedConfigDto | null {
  if (sessionId.length === 0) return null;
  return readJsonConfigPref(`session.cfg.${sessionId}`);
}

function writeSavedSessionConfig(sessionId: string, cfg: SessionSavedConfigDto): void {
  if (sessionId.length === 0) return;
  AppStore.instance.setPref(`session.cfg.${sessionId}`, JSON.stringify(cfg));
}

function readRememberedProjectChoice(machineId: string, projectId: string): SessionSavedConfigDto | null {
  if (machineId.length === 0 || projectId.length === 0) return null;
  return readJsonConfigPref(`composer.choice.${machineId}.${projectId}`);
}

function groupChangedEntriesByDir(entries: Array<ChangedFileEntry>, rawQuery: string): Array<ChangedDirGroup> {
  const q = rawQuery.trim().toLowerCase();
  const byDir = new Map<string, Array<ChangedFileEntry>>();
  for (let i = 0; i < entries.length; i++) {
    const f = entries[i];
    if (q.length > 0 && !f.path.toLowerCase().includes(q)) {
      continue;
    }
    const slash = f.path.lastIndexOf('/');
    const dir = slash > 0 ? f.path.slice(0, slash) : '.';
    let bucket = byDir.get(dir);
    if (bucket === undefined) {
      bucket = [];
      byDir.set(dir, bucket);
    }
    bucket.push(f);
  }
  const dirKeys: Array<string> = [];
  byDir.forEach((_v: Array<ChangedFileEntry>, k: string) => {
    dirKeys.push(k);
  });
  dirKeys.sort((a: string, b: string): number => {
    if (a === '.' && b !== '.') return -1;
    if (b === '.' && a !== '.') return 1;
    return a.localeCompare(b);
  });
  const out: Array<ChangedDirGroup> = [];
  for (let i = 0; i < dirKeys.length; i++) {
    const dir = dirKeys[i];
    const list = (byDir.get(dir) ?? []).slice();
    list.sort((a: ChangedFileEntry, b: ChangedFileEntry): number => {
      return sheetBaseName(a.path).localeCompare(sheetBaseName(b.path));
    });
    let add = 0;
    let del = 0;
    for (let j = 0; j < list.length; j++) {
      add += list[j].additions;
      del += list[j].deletions;
    }
    out.push({
      dir: dir,
      files: list,
      additions: add,
      deletions: del,
    });
  }
  return out;
}

function groupChangedEntriesByRepo(entries: Array<ChangedFileEntry>, rawQuery: string): Array<ChangedRepoGroup> {
  let hasRepoTag = false;
  for (let i = 0; i < entries.length; i++) {
    const pid = entries[i].projectId ?? '';
    if (pid.length > 0) {
      hasRepoTag = true;
      break;
    }
  }
  if (!hasRepoTag) {
    return [];
  }
  const q = rawQuery.trim().toLowerCase();
  const repoOrder: Array<string> = [];
  const byRepo = new Map<string, Array<ChangedFileEntry>>();
  for (let i = 0; i < entries.length; i++) {
    const f = entries[i];
    if (q.length > 0 && !f.path.toLowerCase().includes(q)) {
      continue;
    }
    const repoId = f.projectId ?? '';
    let bucket = byRepo.get(repoId);
    if (bucket === undefined) {
      bucket = [];
      byRepo.set(repoId, bucket);
      repoOrder.push(repoId);
    }
    bucket.push(f);
  }
  const out: Array<ChangedRepoGroup> = [];
  for (let i = 0; i < repoOrder.length; i++) {
    const repoId = repoOrder[i];
    const repoFiles = byRepo.get(repoId) ?? [];
    if (repoFiles.length === 0) continue;
    let add = 0;
    let del = 0;
    const strippedForDir: Array<ChangedFileEntry> = [];
    const prefix = repoId.length > 0 ? `${repoId}/` : '';
    for (let j = 0; j < repoFiles.length; j++) {
      const rf = repoFiles[j];
      add += rf.additions;
      del += rf.deletions;
      strippedForDir.push({
        path: rf.path,
        status: rf.status,
        additions: rf.additions,
        deletions: rf.deletions,
        projectId: rf.projectId,
      });
      if (prefix.length > 0 && rf.path.startsWith(prefix)) {
        // Preserve full path in entry so tapping drills into exact diff path
      }
    }
    out.push({
      projectId: repoId,
      mount: repoId,
      files: repoFiles,
      byDir: groupChangedEntriesByDir(strippedForDir, ''),
      additions: add,
      deletions: del,
    });
  }
  return out;
}

@Component
struct SheetPersonAvatar {
  @Prop name: string = '';
  @Prop avatarUrl: string = '';
  @Prop seed: string = '';
  @Prop sizeVp: number = 32;
  @Prop showOnlineDot: boolean = false;
  @Prop online: boolean = false;
  @Prop fadeWhenOffline: boolean = false;
  @Prop dotBorderColor: string = '#FFFFFF';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State failedUrl: string = '';

  private cleanHttpsUrl(): string {
    const trimmed = this.avatarUrl.trim();
    if (trimmed.startsWith('https://') && this.failedUrl !== trimmed) {
      return trimmed;
    }
    return '';
  }

  build() {
    Stack({ alignContent: Alignment.BottomEnd }) {
      Stack() {
        Row() {
          Text(avatarInitial(this.name))
            .fontSize(Math.round(this.sizeVp * 0.42))
            .fontWeight(FontWeight.Bold)
            .fontColor('#FFFFFF')
        }
        .width(this.sizeVp)
        .height(this.sizeVp)
        .borderRadius(this.sizeVp / 2)
        .justifyContent(FlexAlign.Center)
        .backgroundColor(avatarColor(this.seed.length > 0 ? this.seed : this.name))

        if (this.cleanHttpsUrl().length > 0) {
          Image(this.cleanHttpsUrl())
            .width(this.sizeVp)
            .height(this.sizeVp)
            .borderRadius(this.sizeVp / 2)
            .objectFit(ImageFit.Cover)
            .onError(() => {
              this.failedUrl = this.avatarUrl.trim();
            })
        }
      }
      .width(this.sizeVp)
      .height(this.sizeVp)
      .opacity(this.fadeWhenOffline && !this.online ? 0.48 : 1.0)

      if (this.showOnlineDot && this.online) {
        Row()
          .width(Math.max(9, Math.round(this.sizeVp * 0.32)))
          .height(Math.max(9, Math.round(this.sizeVp * 0.32)))
          .borderRadius(Math.max(5, Math.round(this.sizeVp * 0.16)))
          .backgroundColor(this.palette.success)
          .border({ width: 1.5, color: this.dotBorderColor })
      }
    }
    .width(this.sizeVp)
    .height(this.sizeVp)
  }
}

@Component
struct OfficialOnlyNoticeView {
  @Prop isPublish: boolean = false;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  build() {
    Scroll() {
      Column({ space: 14 }) {
        Row() {
          HermeshSymbol({
            name: this.isPublish ? 'square.and.arrow.up' : 'person.badge.plus',
            sizeVp: 22,
            color: this.palette.brandAccent,
          })
        }
        .width(56)
        .height(56)
        .borderRadius(28)
        .justifyContent(FlexAlign.Center)
        .backgroundColor(this.palette.brandAccentSoft)

        Text(
          this.isPublish
            ? L('Sharing needs the Hermesh service')
            : L('Inviting people needs the Hermesh service')
        )
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)

        Text(
          this.isPublish
            ? L(
                'Turning a session into a web page takes accounts, a website and storage, which your own server doesn’t have. With a hermesh.io account you can share sessions. What you share is stored on Hermesh’s servers, and they can read it.'
              )
            : L(
                'Collaborating takes a server that several people use, and your own server serves only you. With a hermesh.io account you can invite others, and sessions stay end-to-end encrypted.'
              )
        )
          .fontSize(13.5)
          .lineHeight(20)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)

        Text(
          L(
            'A hermesh.io account is separate from your own server: you connect your environments and agents to it anew.'
          )
        )
          .fontSize(13)
          .lineHeight(19)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)

        Button(L('About the Hermesh Service'))
          .height(42)
          .padding({ left: 22, right: 22 })
          .fontSize(14)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(21)
          .margin({ top: 4 })
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.openExternalUrl('https://hermesh.io/');
          })
      }
      .width('100%')
      .padding({ left: 24, right: 24, top: 32, bottom: 28 })
      .alignItems(HorizontalAlign.Center)
    }
    .align(Alignment.Top)
    .width('100%')
    .layoutWeight(1)
  }
}

// ============================================================================
// 1. SessionInfoSheetView
// ============================================================================

@Component
export struct SessionInfoSheetView {
  @Prop sessionId: string = '';
  @Prop machineId: string = '';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State detail: RichSessionDetailDto | null = null;
  @State catalog: ComposerCatalogDto | null = null;
  @State titleInput: string = '';
  @State titleDirty: boolean = false;
  @State isEditingTitle: boolean = false;
  @State modelPickerOpen: boolean = false;
  @State modePickerOpen: boolean = false;
  @State selectedProviderId: string = '';
  @State selectedModelSlug: string = '';
  @State selectedEffort: string = '';
  @State selectedRuntimeMode: string = '';
  @State userChangedSelection: boolean = false;
  @State selectedRewindMode: string = 'conversation_and_code';
  @State archiveCheck: ArchiveCheckResultDto | null = null;
  @State archiveConfirmOpen: boolean = false;
  @State archiveDeleteLocalFiles: boolean = false;
  @State archiveShowAllLocalFiles: boolean = false;
  @State deleteConfirmOpen: boolean = false;
  @State busy: boolean = false;

  private subHandle: StreamHandle | null = null;

  aboutToAppear(): void {
    this.initializeSelectionsFromSessionState();
    this.bindInfoStream();
  }

  aboutToDisappear(): void {
    if (this.subHandle !== null) {
      this.subHandle.close();
      this.subHandle = null;
    }
  }

  private effectiveMachineId(): string {
    if (this.detail !== null && this.detail.session !== null && this.detail.session.machineId.length > 0) {
      return this.detail.session.machineId;
    }
    return resolveMachineForSession(this.machineId, this.sessionId);
  }

  private latestSwitchedProviderAndModel(d: RichSessionDetailDto | null): Array<string> {
    if (d === null) return ['', ''];
    for (let i = d.steps.length - 1; i >= 0; i--) {
      const st = d.steps[i];
      if (st.kind === 'modelSwitch') {
        return [st.switchToInstanceId, st.switchToModel];
      }
    }
    return ['', ''];
  }

  private initializeSelectionsFromSessionState(): void {
    const saved = readSavedSessionConfig(this.sessionId);
    const card = findWorldSessionCard(this.sessionId);
    const mid = card !== null && card.machineId.length > 0 ? card.machineId : resolveMachineForSession(this.machineId, this.sessionId);
    const pid = card !== null ? card.projectId : '';
    const remembered = readRememberedProjectChoice(mid, pid);

    if (saved !== null) {
      if (saved.providerId.length > 0) this.selectedProviderId = saved.providerId;
      if (saved.modelSlug.length > 0) this.selectedModelSlug = saved.modelSlug;
      if (saved.reasoningEffort.length > 0) this.selectedEffort = saved.reasoningEffort;
      if (saved.runtimeMode.length > 0) this.selectedRuntimeMode = saved.runtimeMode;
    }
    if (card !== null) {
      if (this.selectedProviderId.length === 0 && card.agent.length > 0) {
        this.selectedProviderId = card.agent;
      }
      if (this.selectedModelSlug.length === 0 && card.model.length > 0) {
        this.selectedModelSlug = card.model;
      }
    }
    if (remembered !== null) {
      const sameProvider =
        this.selectedProviderId.length === 0 ||
        remembered.providerId.length === 0 ||
        remembered.providerId === this.selectedProviderId;
      if (this.selectedEffort.length === 0 && sameProvider && remembered.reasoningEffort.length > 0) {
        this.selectedEffort = remembered.reasoningEffort;
      }
      if (this.selectedRuntimeMode.length === 0 && remembered.runtimeMode.length > 0) {
        this.selectedRuntimeMode = remembered.runtimeMode;
      }
    }
    const eng = AppStore.instance.getEngine();
    if (this.selectedEffort.length === 0 && eng !== null && mid.length > 0 && this.selectedProviderId.length > 0) {
      const md = eng.getMachineDetail(mid);
      if (md !== null) {
        for (let i = 0; i < md.providers.length; i++) {
          if (md.providers[i].name === this.selectedProviderId && md.providers[i].defaultEffort.length > 0) {
            this.selectedEffort = md.providers[i].defaultEffort;
            break;
          }
        }
      }
    }
  }

  private syncSelectionsWithDetailAndCatalog(d: RichSessionDetailDto | null, cat: ComposerCatalogDto | null): void {
    if (this.userChangedSelection) {
      return;
    }
    const saved = readSavedSessionConfig(this.sessionId);
    const card = findWorldSessionCard(this.sessionId);
    const switched = this.latestSwitchedProviderAndModel(d);
    const sess = d !== null ? d.session : null;
    const mid = sess !== null && sess.machineId.length > 0 ? sess.machineId : this.effectiveMachineId();
    const pid = sess !== null ? sess.projectId : card !== null ? card.projectId : '';
    const remembered = readRememberedProjectChoice(mid, pid);

    // 1. Provider ID: saved override -> latest modelSwitch -> session.agent -> card.agent -> catalog default
    let nextProv = '';
    if (saved !== null && saved.providerId.length > 0) {
      nextProv = saved.providerId;
    } else if (switched[0].length > 0) {
      nextProv = switched[0];
    } else if (sess !== null && sess.agent.length > 0) {
      nextProv = sess.agent;
    } else if (card !== null && card.agent.length > 0) {
      nextProv = card.agent;
    } else if (cat !== null && cat.selectedProviderId.length > 0) {
      nextProv = cat.selectedProviderId;
    }
    if (nextProv.length > 0) {
      this.selectedProviderId = nextProv;
    }

    // 2. Model slug: saved override -> latest modelSwitch -> card.model (raw slug) -> match sess.model in catalog -> catalog fallback only if empty
    let nextSlug = '';
    if (saved !== null && saved.modelSlug.length > 0) {
      nextSlug = saved.modelSlug;
    } else if (switched[1].length > 0) {
      nextSlug = switched[1];
    } else if (card !== null && card.model.length > 0) {
      nextSlug = card.model;
    }
    const provModels = this.modelsForProviderInCatalog(cat, this.selectedProviderId);
    if (nextSlug.length > 0 && provModels.length > 0) {
      let exactHit = false;
      for (let i = 0; i < provModels.length; i++) {
        if (provModels[i].slug === nextSlug) {
          exactHit = true;
          break;
        }
      }
      if (!exactHit) {
        const lower = nextSlug.toLowerCase();
        for (let i = 0; i < provModels.length; i++) {
          if (
            provModels[i].name.toLowerCase() === lower ||
            provModels[i].shortName.toLowerCase() === lower
          ) {
            nextSlug = provModels[i].slug;
            break;
          }
        }
      }
    } else if (nextSlug.length === 0 && sess !== null && sess.model.length > 0) {
      if (provModels.length > 0) {
        const targetLower = sess.model.toLowerCase();
        for (let i = 0; i < provModels.length; i++) {
          const pm = provModels[i];
          if (
            pm.slug.toLowerCase() === targetLower ||
            pm.name.toLowerCase() === targetLower ||
            pm.shortName.toLowerCase() === targetLower
          ) {
            nextSlug = pm.slug;
            break;
          }
        }
      }
      if (nextSlug.length === 0) {
        nextSlug = sess.model;
      }
    }
    if (nextSlug.length === 0 && cat !== null) {
      for (let i = 0; i < cat.providers.length; i++) {
        if (cat.providers[i].instanceId === this.selectedProviderId && cat.providers[i].defaultModelSlug.length > 0) {
          nextSlug = cat.providers[i].defaultModelSlug;
          break;
        }
      }
      if (nextSlug.length === 0) {
        nextSlug = cat.selectedModelSlug;
      }
    }
    if (nextSlug.length > 0) {
      this.selectedModelSlug = nextSlug;
    }

    // 3. Reasoning effort: saved override -> project choice (same provider) -> machine provider default -> model/catalog fallback only if empty
    let nextEffort = '';
    if (saved !== null && saved.reasoningEffort.length > 0) {
      nextEffort = saved.reasoningEffort;
    } else if (
      remembered !== null &&
      remembered.reasoningEffort.length > 0 &&
      (remembered.providerId.length === 0 || remembered.providerId === this.selectedProviderId)
    ) {
      nextEffort = remembered.reasoningEffort;
    } else {
      const eng = AppStore.instance.getEngine();
      if (eng !== null && mid.length > 0 && this.selectedProviderId.length > 0) {
        const md = eng.getMachineDetail(mid);
        if (md !== null) {
          for (let i = 0; i < md.providers.length; i++) {
            if (md.providers[i].name === this.selectedProviderId && md.providers[i].defaultEffort.length > 0) {
              nextEffort = md.providers[i].defaultEffort;
              break;
            }
          }
        }
      }
    }
    if (cat !== null) {
      let matchedModel: ComposerModelDto | null = null;
      for (let i = 0; i < provModels.length; i++) {
        if (provModels[i].slug === this.selectedModelSlug) {
          matchedModel = provModels[i];
          break;
        }
      }
      if (matchedModel !== null) {
        if (matchedModel.reasoningChoices.length === 0) {
          nextEffort = '';
        } else if (nextEffort.length === 0) {
          nextEffort =
            matchedModel.defaultReasoning.length > 0
              ? matchedModel.defaultReasoning
              : cat.selectedReasoningEffort;
        }
      } else if (nextEffort.length === 0 && cat.reasoningEfforts.length > 0) {
        nextEffort = cat.selectedReasoningEffort;
      }
    }
    this.selectedEffort = nextEffort;

    // 4. Runtime mode: saved override -> remembered project choice -> catalog default only if empty
    let nextMode = this.selectedRuntimeMode;
    if (saved !== null && saved.runtimeMode.length > 0) {
      nextMode = saved.runtimeMode;
    } else if (nextMode.length === 0 && remembered !== null && remembered.runtimeMode.length > 0) {
      nextMode = remembered.runtimeMode;
    } else if (nextMode.length === 0 && cat !== null && cat.defaultRuntimeMode.length > 0) {
      nextMode = cat.defaultRuntimeMode;
    }
    if (cat !== null && cat.supportedRuntimeModes.length > 0 && nextMode.length > 0) {
      if (!cat.supportedRuntimeModes.includes(nextMode)) {
        nextMode =
          cat.defaultRuntimeMode.length > 0 && cat.supportedRuntimeModes.includes(cat.defaultRuntimeMode)
            ? cat.defaultRuntimeMode
            : cat.supportedRuntimeModes[0];
      }
    }
    if (nextMode.length === 0) {
      nextMode = 'auto';
    }
    this.selectedRuntimeMode = nextMode;
  }

  private modelsForProviderInCatalog(
    cat: ComposerCatalogDto | null,
    providerId: string
  ): Array<ComposerModelDto> {
    if (cat === null) return [];
    for (let i = 0; i < cat.providers.length; i++) {
      if (cat.providers[i].instanceId === providerId) {
        return cat.providers[i].models;
      }
    }
    return cat.providers.length > 0 ? cat.providers[0].models : [];
  }

  private persistCurrentSessionConfig(): void {
    writeSavedSessionConfig(this.sessionId, {
      providerId: this.selectedProviderId,
      modelSlug: this.selectedModelSlug,
      reasoningEffort: this.selectedEffort,
      runtimeMode: this.selectedRuntimeMode.length > 0 ? this.selectedRuntimeMode : 'auto',
    });
  }

  private bindInfoStream(): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.sessionId.length === 0) return;
    const mid = resolveMachineForSession(this.machineId, this.sessionId);
    this.subHandle = eng.subscribeRichSessionDetail(mid, this.sessionId, (d: RichSessionDetailDto) => {
      const firstLoad = this.detail === null;
      this.detail = d;
      if (d.session !== null) {
        if (!this.titleDirty) {
          this.titleInput = d.session.title;
        }
        this.syncSelectionsWithDetailAndCatalog(d, this.catalog);
        if (firstLoad) {
          this.loadCatalog(d.session.machineId, d.session.projectId, d.session.isHer);
        }
      }
    });
  }

  private async loadCatalog(mid: string, projectId: string, isHer: boolean): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || mid.length === 0) return;
    try {
      const cat = await eng.getComposerCatalog(mid, projectId, isHer, false);
      this.catalog = cat;
      this.syncSelectionsWithDetailAndCatalog(this.detail, cat);
    } catch {
      // Best-effort catalog load when machine is offline
    }
  }

  private resolveStartedByLabel(): string {
    const d = this.detail;
    const card = findWorldSessionCard(this.sessionId);
    const createdBy = card !== null ? card.createdBy.trim() : '';
    if (createdBy === 'owner' || createdBy.length === 0) {
      if (d !== null && d.shareInfo.isSharedWithMe) {
        return d.shareInfo.sharedByName.length > 0 ? d.shareInfo.sharedByName : L('You');
      }
      if (card === null && d !== null) {
        for (let i = 0; i < d.steps.length; i++) {
          const st = d.steps[i];
          if (st.kind === 'turn' || st.kind === 'user') {
            if (st.actorKind !== 'owner' && st.actorLabel.length > 0) {
              return st.actorLabel;
            }
            break;
          }
        }
      }
      return L('You');
    }
    const clients = AppStore.instance.world.clients;
    for (let i = 0; i < clients.length; i++) {
      if (clients[i].clientId === createdBy || clients[i].grantId === createdBy) {
        if (clients[i].label.trim().length > 0) {
          return clients[i].label.trim();
        }
        if (clients[i].herMachineId.length > 0) {
          return 'Her';
        }
      }
    }
    if (d !== null) {
      for (let i = 0; i < d.steps.length; i++) {
        const st = d.steps[i];
        if ((st.kind === 'turn' || st.kind === 'user') && st.actorLabel.length > 0) {
          return st.actorLabel;
        }
      }
    }
    return L('Disconnected agent');
  }

  private resolveStartedAtText(): string {
    const d = this.detail;
    let earliestSec = 0;
    if (d !== null) {
      for (let i = 0; i < d.steps.length; i++) {
        const sec = d.steps[i].atSec;
        if (sec > 0 && (earliestSec === 0 || sec < earliestSec)) {
          earliestSec = sec;
          if (d.steps[i].turn === 1) {
            break;
          }
        }
      }
      if (earliestSec === 0) {
        for (let i = 0; i < d.checkpoints.length; i++) {
          const cpSec = d.checkpoints[i].createdAtSec;
          if (cpSec > 0 && (earliestSec === 0 || cpSec < earliestSec)) {
            earliestSec = cpSec;
          }
        }
      }
    }
    if (earliestSec === 0) {
      const card = findWorldSessionCard(this.sessionId);
      if (card !== null) {
        earliestSec = card.updatedAtSec > 0 ? card.updatedAtSec : card.turnStartedAtSec;
      }
    }
    return earliestSec > 0 ? formatDateTime(earliestSec) : '';
  }

  private resolveDisplayModelLabel(): string {
    const sess = this.detail?.session ?? null;
    const sameAs = L('Same as %@', sess !== null ? sess.agentTitle : L('Agent'));
    if (this.selectedModelSlug.length > 0) {
      const models = this.activeProviderModels();
      for (let i = 0; i < models.length; i++) {
        if (models[i].slug === this.selectedModelSlug) {
          return models[i].name;
        }
      }
    }
    if (sess !== null && sess.model.length > 0) {
      return sess.model;
    }
    if (this.selectedModelSlug.length > 0) {
      return this.selectedModelSlug;
    }
    return sameAs;
  }

  private resolveDisplayEffortLabel(): string {
    const sess = this.detail?.session ?? null;
    const sameAs = L('Same as %@', sess !== null ? sess.agentTitle : L('Agent'));
    if (this.selectedEffort.length === 0) {
      return sameAs;
    }
    const choices = this.activeReasoningChoices();
    for (let i = 0; i < choices.length; i++) {
      if (choices[i].id === this.selectedEffort) {
        return effortDisplayLabel(choices[i].id, choices[i].label);
      }
    }
    if (this.catalog !== null && choices.length === 0) {
      return sameAs;
    }
    return effortDisplayLabel(this.selectedEffort, '');
  }

  private buildDeleteConsequenceMessage(): string {
    const d = this.detail;
    const sess = d?.session ?? null;
    if (sess === null) {
      return L('This can’t be undone');
    }
    const parts: Array<string> = [];
    if (sess.branch.length === 0) {
      parts.push(L('Its record and conversation are deleted for good.'));
    } else {
      parts.push(
        L(
          'Its record, conversation and worktree are deleted for good. The agent’s changes stay on the branch %@.',
          sess.branch
        )
      );
    }
    if (sess.isActive || sess.status === 'running') {
      parts.push(L('Its turn in progress is interrupted first.'));
    }
    if (sess.isHer) {
      parts.push(L('The tasks it sent are kept.'));
    }
    const sharedCount = d !== null ? d.shareInfo.shares.length : 0;
    if (sharedCount > 0) {
      parts.push(L('%lld people it’s shared with will lose access.', sharedCount));
    }
    if (d !== null && d.publishInfo.published) {
      parts.push(L('It also stops being shared, and its link stops working.'));
    }
    return parts.join(' ');
  }

  private visibleArchiveLocalFiles(): Array<string> {
    if (this.archiveCheck === null) return [];
    if (this.archiveShowAllLocalFiles || this.archiveCheck.localFiles.length <= 3) {
      return this.archiveCheck.localFiles;
    }
    return this.archiveCheck.localFiles.slice(0, 3);
  }

  private activeProviderModels(): Array<ComposerModelDto> {
    return this.modelsForProviderInCatalog(this.catalog, this.selectedProviderId);
  }

  private activeReasoningChoices(): Array<ComposerReasoningChoiceDto> {
    const models = this.activeProviderModels();
    for (let i = 0; i < models.length; i++) {
      if (models[i].slug === this.selectedModelSlug) {
        return models[i].reasoningChoices;
      }
    }
    return this.catalog !== null ? this.catalog.reasoningEfforts : [];
  }

  private async saveRenamedTitle(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const clean = this.titleInput.trim();
    if (eng === null || clean.length === 0 || this.busy) return;
    this.busy = true;
    triggerLightHaptic();
    try {
      await eng.updateSessionConfig(this.effectiveMachineId(), this.sessionId, clean);
      this.titleDirty = false;
      this.isEditingTitle = false;
      AppStore.instance.showToast(L('Save'));
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.busy = false;
    }
  }

  private sessionMachinePlatform(): string {
    const m = findWorldMachine(this.effectiveMachineId());
    return m !== null && m.platform.length > 0 ? m.platform : 'macos';
  }

  private isSessionMachineOnline(): boolean {
    const m = findWorldMachine(this.effectiveMachineId());
    return m !== null ? m.online || m.local : true;
  }

  private isSessionEditable(): boolean {
    return (
      this.catalog !== null &&
      this.detail !== null &&
      !this.detail.shareInfo.isSharedWithMe &&
      this.detail.session?.status !== 'archived'
    );
  }

  private beginTitleEdit(): void {
    triggerLightHaptic();
    this.titleInput = this.detail?.session?.title ?? '';
    this.titleDirty = false;
    this.isEditingTitle = true;
  }

  private cancelTitleEdit(): void {
    triggerLightHaptic();
    this.titleInput = this.detail?.session?.title ?? '';
    this.titleDirty = false;
    this.isEditingTitle = false;
  }

  private selectModelFromList(m: ComposerModelDto): void {
    const nextEffort =
      m.reasoningChoices.length === 0
        ? ''
        : this.selectedEffort.length > 0
          ? this.selectedEffort
          : m.defaultReasoning;
    this.applyModelAndEffort(this.selectedProviderId, m.slug, nextEffort);
  }

  private openContinueOnSheet(): void {
    const firstTarget =
      this.detail !== null && this.detail.migrationTargets.length > 0
        ? this.detail.migrationTargets[0].machineId
        : '';
    const s = createSheetEntry('MigrateSession', this.sessionId, firstTarget);
    s.sessionId = this.sessionId;
    s.extra = firstTarget;
    AppStore.instance.openSheet(s);
  }

  private openInviteCollaborateSheet(): void {
    const s = createSheetEntry('Share', this.sessionId, this.effectiveMachineId());
    s.sessionId = this.sessionId;
    AppStore.instance.openSheet(s);
  }

  private openPublishSheet(): void {
    const s = createSheetEntry('Publish', this.sessionId, this.effectiveMachineId());
    s.sessionId = this.sessionId;
    AppStore.instance.openSheet(s);
  }

  private openWhosHereSheet(): void {
    const s = createSheetEntry('ShareWho', this.sessionId, this.effectiveMachineId());
    s.sessionId = this.sessionId;
    s.flag = true;
    AppStore.instance.openSheet(s);
  }

  private confirmArchiveFromCard(): void {
    const del =
      this.archiveDeleteLocalFiles && this.archiveCheck !== null
        ? this.archiveCheck.localFiles
        : [];
    this.commitArchive(del);
  }

  private async togglePinned(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const sess = this.detail?.session ?? null;
    if (eng === null || sess === null || this.busy) return;
    this.busy = true;
    triggerLightHaptic();
    try {
      await eng.setSessionPinned(this.effectiveMachineId(), this.sessionId, !sess.pinned);
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.busy = false;
    }
  }

  private async applyModelAndEffort(providerId: string, modelSlug: string, effort: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.userChangedSelection = true;
    this.selectedProviderId = providerId;
    this.selectedModelSlug = modelSlug;
    this.selectedEffort = effort;
    this.persistCurrentSessionConfig();
    this.busy = true;
    triggerLightHaptic();
    try {
      await eng.updateSessionConfig(
        this.effectiveMachineId(),
        this.sessionId,
        undefined,
        providerId,
        modelSlug,
        effort,
        undefined
      );
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.busy = false;
    }
  }

  private async applyRuntimeMode(modeId: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.userChangedSelection = true;
    this.selectedRuntimeMode = modeId;
    this.persistCurrentSessionConfig();
    this.busy = true;
    triggerLightHaptic();
    try {
      await eng.updateSessionConfig(
        this.effectiveMachineId(),
        this.sessionId,
        undefined,
        undefined,
        undefined,
        undefined,
        modeId
      );
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.busy = false;
    }
  }

  private async rewindCheckpoint(cp: RichCheckpointDto): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.busy = true;
    triggerLightHaptic();
    try {
      await eng.rewindToCheckpoint(
        this.effectiveMachineId(),
        this.sessionId,
        cp.checkpointId,
        this.selectedRewindMode
      );
      AppStore.instance.closeSheet();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.busy = false;
    }
  }

  private async forkAtTurn(turnOrdinal: number): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.busy = true;
    triggerLightHaptic();
    try {
      const mid = this.effectiveMachineId();
      const newId = await eng.forkFromTurn(mid, this.sessionId, turnOrdinal, '');
      AppStore.instance.closeSheet();
      if (newId.length > 0) {
        AppStore.instance.openSessionById(newId, mid);
      }
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.busy = false;
    }
  }

  private async beginArchiveFlow(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const sess = this.detail?.session ?? null;
    if (eng === null || sess === null || this.busy) return;
    const mid = this.effectiveMachineId();

    if (sess.status === 'archived') {
      this.busy = true;
      try {
        await eng.archiveSessionTree(mid, this.sessionId, false);
        AppStore.instance.closeSheet();
      } catch (err) {
        AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
      } finally {
        this.busy = false;
      }
      return;
    }

    this.busy = true;
    try {
      const chk = await eng.checkSessionArchive(mid, this.sessionId);
      if (chk.hasWarning || chk.uncommittedFiles > 0 || chk.localFiles.length > 0 || chk.childCount > 0) {
        this.archiveCheck = chk;
        this.archiveDeleteLocalFiles = false;
        this.archiveShowAllLocalFiles = false;
        this.archiveConfirmOpen = true;
      } else {
        await this.commitArchive([]);
      }
    } catch {
      await this.commitArchive([]);
    } finally {
      this.busy = false;
    }
  }

  private async commitArchive(deleteFiles: Array<string>): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    const mid = this.effectiveMachineId();
    const sid = this.sessionId;
    try {
      await eng.archiveSessionTree(mid, sid, true, 6, deleteFiles);
      this.archiveConfirmOpen = false;
      AppStore.instance.closeSheet();
      AppStore.instance.showToast(sessionsL('Archived'), () => {
        const e = AppStore.instance.getEngine();
        if (e !== null) {
          e.archiveSessionTree(mid, sid, false).catch(() => {});
        }
      });
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private async commitDeleteSession(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.busy = true;
    triggerLightHaptic();
    try {
      await eng.deleteSession(this.effectiveMachineId(), this.sessionId);
      this.deleteConfirmOpen = false;
      AppStore.instance.closeSheet();
      if (AppStore.instance.selectedSessionId === this.sessionId) {
        AppStore.instance.closeSession();
      }
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.busy = false;
    }
  }

  build() {
    Column() {
      // Standardized sheet drag grabber
      Row() {
        Row()
          .width(36)
          .height(4)
          .borderRadius(2)
          .backgroundColor(this.palette.border)
      }
      .width('100%')
      .padding({ top: 8, bottom: 2 })
      .justifyContent(FlexAlign.Center)

      // Mathematically centered 48vp sheet header
      Stack({ alignContent: Alignment.Center }) {
        Text(L('Session Info'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .constraintSize({ maxWidth: '68%' })

        Row() {
          Row() {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: this.palette.inkSecondary,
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
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
      }
      .width('100%')
      .height(48)
      .padding({ left: 16, right: 16 })
      .border({ width: { bottom: 0.5 }, color: this.palette.border })

      Scroll() {
        Column({ space: 18 }) {
          // 1. Single Clean Session Title + Inline Rename + Pin Card
          if (this.detail !== null && this.detail.session !== null) {
            Column() {
              if (this.isEditingTitle && !this.detail.shareInfo.isSharedWithMe) {
                Column({ space: 10 }) {
                  TextInput({ text: this.titleInput, placeholder: L('Rename Session') })
                    .width('100%')
                    .height(38)
                    .fontSize(14.5)
                    .fontColor(this.palette.ink)
                    .placeholderColor(this.palette.inkTertiary)
                    .backgroundColor(this.palette.surfaceElevated)
                    .borderRadius(10)
                    .onChange((v: string) => {
                      this.titleInput = v;
                      this.titleDirty = true;
                    })
                    .onSubmit(() => {
                      this.saveRenamedTitle();
                    })

                  Row({ space: 8 }) {
                    Blank()

                    Button(L('Cancel'))
                      .height(32)
                      .padding({ left: 14, right: 14 })
                      .fontSize(13)
                      .fontWeight(FontWeight.Medium)
                      .backgroundColor(this.palette.surfaceElevated)
                      .fontColor(this.palette.inkSecondary)
                      .borderRadius(16)
                      .onClick(() => {
                        this.cancelTitleEdit();
                      })

                    Button(L('Save'))
                      .height(32)
                      .padding({ left: 16, right: 16 })
                      .fontSize(13)
                      .fontWeight(FontWeight.Medium)
                      .backgroundColor(this.palette.brandAccent)
                      .fontColor('#FFFFFF')
                      .borderRadius(16)
                      .enabled(this.titleInput.trim().length > 0 && !this.busy)
                      .onClick(() => {
                        this.saveRenamedTitle();
                      })
                  }
                  .width('100%')
                }
                .width('100%')
                .padding(14)
              } else {
                Row({ space: 10 }) {
                  Text(this.detail.session.title)
                    .fontSize(15.5)
                    .lineHeight(21)
                    .fontWeight(FontWeight.Bold)
                    .fontColor(this.palette.ink)
                    .copyOption(CopyOptions.LocalDevice)
                    .layoutWeight(1)

                  if (!this.detail.shareInfo.isSharedWithMe) {
                    Row() {
                      HermeshSymbol({
                        name: 'pencil',
                        sizeVp: 14,
                        color: this.palette.inkSecondary,
                      })
                    }
                    .width(30)
                    .height(30)
                    .borderRadius(15)
                    .backgroundColor(this.palette.surfaceElevated)
                    .justifyContent(FlexAlign.Center)
                    .accessibilityDescription(L('Rename Session'))
                    .onClick(() => {
                      this.beginTitleEdit();
                    })
                  }
                }
                .width('100%')
                .padding(14)
                .alignItems(VerticalAlign.Center)
              }

              if (!this.detail.shareInfo.isSharedWithMe) {
                Divider()
                  .color(this.palette.borderSubtle)
                  .strokeWidth(0.5)
                  .margin({ left: 14 })

                Row({ space: 10 }) {
                  HermeshSymbol({
                    name: this.detail.session.pinned ? 'pin.fill' : 'pin',
                    sizeVp: 16,
                    color: this.detail.session.pinned
                      ? this.palette.brandAccent
                      : this.palette.inkSecondary,
                  })

                  Text(this.detail.session.pinned ? L('Unpin') : L('Pin'))
                    .fontSize(14.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)
                }
                .width('100%')
                .height(46)
                .padding({ left: 14, right: 14 })
                .alignItems(VerticalAlign.Center)
                .onClick(() => {
                  this.togglePinned();
                })
              }
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.border })
          }

          // 2. Environment Inset-Grouped Card
          if (this.detail !== null && this.detail.session !== null) {
            this.renderEnvironmentCard()
          }

          // 3. Context Card + Compact 48vp Collapsible Model & Permission Mode Disclosures
          if (this.detail !== null && this.detail.session !== null) {
            this.renderContextAndSwitchersCard()
          }

          // 4. Checkpoints & Fork
          if (this.detail !== null && !this.detail.shareInfo.isSharedWithMe) {
            this.renderCheckpointsSection()
          }

          // 5. Consolidated Continue On / Invite to Collaborate / Share / Who's Here Card
          if (this.detail !== null && this.detail.session !== null && !this.detail.session.isHer) {
            this.renderCollaborationActionsCard()
          }

          // 6. Archive & Delete
          if (this.detail !== null && !this.detail.shareInfo.isSharedWithMe) {
            this.renderArchiveAndDeleteSection()
          }
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 14, bottom: 28 })
      }
      .align(Alignment.Top)
      .width('100%')
      .layoutWeight(1)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }

  @Builder
  renderEnvironmentCard() {
    if (this.detail !== null && this.detail.session !== null) {
      Column({ space: 7 }) {
        Text(L('Environment'))
          .fontSize(12)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 4 })

        Column() {
          // Machine row with inline EnvironmentBadgeView (sizeVp: 18, tiled: false)
          Row({ space: 8 }) {
            Text(L('Machine'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
            Blank()
            Row({ space: 6 }) {
              EnvironmentBadgeView({
                platform: this.sessionMachinePlatform(),
                machineName: this.detail.session.machineName,
                online: this.isSessionMachineOnline(),
                sizeVp: 18,
                tiled: false,
                showDot: true,
                isDark: this.palette.isDark,
              })
              Text(this.detail.session.machineName)
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
            .constraintSize({ maxWidth: '64%' })
            .alignItems(VerticalAlign.Center)
          }
          .width('100%')
          .height(44)
          .padding({ left: 14, right: 14 })
          .alignItems(VerticalAlign.Center)

          // Folder / Project row
          if (!this.detail.session.isHer) {
            Divider()
              .color(this.palette.borderSubtle)
              .strokeWidth(0.5)
              .margin({ left: 14 })

            Row({ space: 8 }) {
              Text(L('Project'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
              Blank()
              Row({ space: 6 }) {
                HermeshSymbol({
                  name: 'folder',
                  sizeVp: 14,
                  color: this.palette.inkSecondary,
                })
                Text(
                  this.detail.session.projectId === 'scratch' ||
                    this.detail.session.projectId.length === 0
                    ? L('Temporary Workspace')
                    : this.detail.session.projectId
                )
                  .fontSize(13.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
              .constraintSize({ maxWidth: '64%' })
              .alignItems(VerticalAlign.Center)
            }
            .width('100%')
            .height(44)
            .padding({ left: 14, right: 14 })
            .alignItems(VerticalAlign.Center)
          }

          // Coding agent row with 16vp AgentLogoView
          Divider()
            .color(this.palette.borderSubtle)
            .strokeWidth(0.5)
            .margin({ left: 14 })

          Row({ space: 8 }) {
            Text(L('Coding agent'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
            Blank()
            Row({ space: 6 }) {
              AgentLogoView({
                agentId: this.detail.session.isHer ? 'her' : this.detail.session.agent,
                sizeVp: 16,
                isDark: this.palette.isDark,
              })
              Text(this.detail.session.agentTitle)
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
            .constraintSize({ maxWidth: '64%' })
            .alignItems(VerticalAlign.Center)
          }
          .width('100%')
          .height(44)
          .padding({ left: 14, right: 14 })
          .alignItems(VerticalAlign.Center)

          // Branch row in monospace 12.5fp
          if (this.detail.session.branch.length > 0) {
            Divider()
              .color(this.palette.borderSubtle)
              .strokeWidth(0.5)
              .margin({ left: 14 })

            Row({ space: 8 }) {
              Text(L('Branch'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
              Blank()
              Row({ space: 5 }) {
                SharedGitDeliveryGlyphView({
                  state: 'branch',
                  sizeVp: 13,
                  color: this.palette.inkSecondary,
                  isDark: this.palette.isDark,
                })
                Text(this.detail.session.branch)
                  .fontFamily('monospace')
                  .fontSize(12.5)
                  .fontColor(this.palette.ink)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
              .constraintSize({ maxWidth: '66%' })
              .alignItems(VerticalAlign.Center)
            }
            .width('100%')
            .height(44)
            .padding({ left: 14, right: 14 })
            .alignItems(VerticalAlign.Center)
          }

          // Started by (when shared or started by an agent/grant)
          if (this.resolveStartedByLabel() !== L('You')) {
            Divider()
              .color(this.palette.borderSubtle)
              .strokeWidth(0.5)
              .margin({ left: 14 })

            Row({ space: 8 }) {
              Text(L('Started by'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
              Blank()
              Text(this.resolveStartedByLabel())
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
                .maxLines(1)
                .constraintSize({ maxWidth: '64%' })
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
            .width('100%')
            .height(44)
            .padding({ left: 14, right: 14 })
            .alignItems(VerticalAlign.Center)
          }

          // Started timestamp row
          if (this.resolveStartedAtText().length > 0) {
            Divider()
              .color(this.palette.borderSubtle)
              .strokeWidth(0.5)
              .margin({ left: 14 })

            Row({ space: 8 }) {
              Text(L('Started'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
              Blank()
              Text(this.resolveStartedAtText())
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
                .maxLines(1)
                .constraintSize({ maxWidth: '64%' })
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
            .width('100%')
            .height(44)
            .padding({ left: 14, right: 14 })
            .alignItems(VerticalAlign.Center)
          }
        }
        .width('100%')
        .backgroundColor(this.palette.surface)
        .borderRadius(16)
        .border({ width: 0.5, color: this.palette.border })
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder
  renderContextAndSwitchersCard() {
    Column({ space: 7 }) {
      Text(L('Context'))
        .fontSize(12)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.palette.inkSecondary)
        .padding({ left: 4 })

      Column() {
        // 1. Model Row (48vp disclosure when editable; calm read-only row otherwise)
        Row({ space: 8 }) {
          Text(L('Model'))
            .fontSize(14)
            .fontColor(this.isSessionEditable() ? this.palette.ink : this.palette.inkSecondary)
          Blank()
          Row({ space: 6 }) {
            Text(this.resolveDisplayModelLabel())
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.isSessionEditable() ? this.palette.inkSecondary : this.palette.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })

            if (this.isSessionEditable()) {
              HermeshSymbol({
                name: this.modelPickerOpen ? 'chevron.down' : 'chevron.right',
                sizeVp: 13,
                color: this.palette.inkTertiary,
              })
            }
          }
          .constraintSize({ maxWidth: '66%' })
          .alignItems(VerticalAlign.Center)
        }
        .width('100%')
        .height(48)
        .padding({ left: 14, right: 14 })
        .alignItems(VerticalAlign.Center)
        .onClick(() => {
          if (this.isSessionEditable()) {
            triggerLightHaptic();
            this.modelPickerOpen = !this.modelPickerOpen;
          }
        })

        // Collapsible Model + Provider + Reasoning Effort Drawer
        if (this.isSessionEditable() && this.modelPickerOpen && this.catalog !== null) {
          Column() {
          Column({ space: 10 }) {
            if (this.catalog.providers.length > 1) {
              Scroll() {
                Row({ space: 4 }) {
                  ForEach(
                    this.catalog.providers,
                    (prov: ComposerProviderDto) => {
                      Text(prov.displayName)
                        .fontSize(12)
                        .fontWeight(
                          this.selectedProviderId === prov.instanceId
                            ? FontWeight.Medium
                            : FontWeight.Regular
                        )
                        .fontColor(
                          this.selectedProviderId === prov.instanceId
                            ? this.palette.ink
                            : this.palette.inkSecondary
                        )
                        .padding({ left: 11, right: 11, top: 6, bottom: 6 })
                        .backgroundColor(
                          this.selectedProviderId === prov.instanceId
                            ? this.palette.surface
                            : 'transparent'
                        )
                        .borderRadius(7)
                        .shadow(
                          this.selectedProviderId === prov.instanceId
                            ? {
                                radius: 4,
                                color: this.palette.isDark ? '#33000000' : '#14000000',
                                offsetX: 0,
                                offsetY: 1,
                              }
                            : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
                        )
                        .onClick(() => {
                          this.selectedProviderId = prov.instanceId;
                          if (prov.defaultModelSlug.length > 0) {
                            this.applyModelAndEffort(
                              prov.instanceId,
                              prov.defaultModelSlug,
                              this.selectedEffort
                            );
                          }
                        })
                    },
                    (prov: ComposerProviderDto) =>
                      `cprov-${prov.instanceId}-${this.selectedProviderId === prov.instanceId}`
                  )
                }
                .padding(3)
                .backgroundColor(this.palette.bg)
                .borderRadius(10)
              }
              .scrollable(ScrollDirection.Horizontal)
              .scrollBar(BarState.Off)
              .width('100%')
            }

            if (this.activeProviderModels().length > 0) {
              Column() {
                ForEach(
                  this.activeProviderModels(),
                  (m: ComposerModelDto, idx: number) => {
                    Column() {
                      if (idx > 0) {
                        Divider()
                          .color(this.palette.borderSubtle)
                          .strokeWidth(0.5)
                          .margin({ left: 12 })
                      }
                      Row({ space: 8 }) {
                        Text(m.name)
                          .fontSize(13.5)
                          .fontWeight(
                            this.selectedModelSlug === m.slug
                              ? FontWeight.Medium
                              : FontWeight.Regular
                          )
                          .fontColor(this.palette.ink)
                          .layoutWeight(1)
                        if (this.selectedModelSlug === m.slug) {
                          HermeshSymbol({
                            name: 'checkmark',
                            sizeVp: 15,
                            color: this.palette.brandAccent,
                          })
                        }
                      }
                      .width('100%')
                      .padding({ left: 12, right: 12, top: 10, bottom: 10 })
                      .alignItems(VerticalAlign.Center)
                      .onClick(() => {
                        this.selectModelFromList(m);
                      })
                    }
                  },
                  (m: ComposerModelDto) =>
                    `cmod-${this.selectedProviderId}-${m.slug}-${this.selectedModelSlug === m.slug}`
                )
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(12)
              .border({ width: 0.5, color: this.palette.borderSubtle })
            }

            if (this.activeReasoningChoices().length > 1) {
              Column({ space: 6 }) {
                Text(L('Reasoning Effort'))
                  .fontSize(11.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.inkSecondary)
                  .padding({ left: 2 })

                Scroll() {
                  Row({ space: 2 }) {
                    ForEach(
                      this.activeReasoningChoices(),
                      (rc: ComposerReasoningChoiceDto) => {
                        Text(effortDisplayLabel(rc.id, rc.label))
                          .fontSize(12)
                          .fontWeight(
                            this.selectedEffort === rc.id ? FontWeight.Medium : FontWeight.Regular
                          )
                          .fontColor(
                            this.selectedEffort === rc.id
                              ? this.palette.ink
                              : this.palette.inkSecondary
                          )
                          .padding({ left: 11, right: 11, top: 6, bottom: 6 })
                          .backgroundColor(
                            this.selectedEffort === rc.id ? this.palette.surface : 'transparent'
                          )
                          .borderRadius(7)
                          .shadow(
                            this.selectedEffort === rc.id
                              ? {
                                  radius: 4,
                                  color: this.palette.isDark ? '#33000000' : '#14000000',
                                  offsetX: 0,
                                  offsetY: 1,
                                }
                              : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
                          )
                          .onClick(() => {
                            this.applyModelAndEffort(
                              this.selectedProviderId,
                              this.selectedModelSlug,
                              rc.id
                            );
                          })
                      },
                      (rc: ComposerReasoningChoiceDto) =>
                        `reff-${rc.id}-${this.selectedEffort === rc.id}`
                    )
                  }
                  .padding(3)
                  .backgroundColor(this.palette.bg)
                  .borderRadius(10)
                }
                .scrollable(ScrollDirection.Horizontal)
                .scrollBar(BarState.Off)
                .width('100%')
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
            }
          }
          .width('100%')
          .padding(10)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(12)
          .alignItems(HorizontalAlign.Start)
        }
          .width('100%')
          .padding({ left: 12, right: 12, bottom: 10 })
        }

        // 2. Reasoning Effort Summary Row
        Divider()
          .color(this.palette.borderSubtle)
          .strokeWidth(0.5)
          .margin({ left: 14 })

        Row({ space: 8 }) {
          Text(L('Reasoning Effort'))
            .fontSize(13.5)
            .fontColor(this.palette.inkSecondary)
          Blank()
          Text(this.resolveDisplayEffortLabel())
            .fontSize(13.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
            .maxLines(1)
            .constraintSize({ maxWidth: '64%' })
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .width('100%')
        .height(44)
        .padding({ left: 14, right: 14 })
        .alignItems(VerticalAlign.Center)
        .onClick(() => {
          if (this.isSessionEditable() && this.activeReasoningChoices().length > 1) {
            triggerLightHaptic();
            this.modelPickerOpen = !this.modelPickerOpen;
          }
        })

        // 3. Compact 48vp Permission Mode Disclosure Row (when editable)
        if (this.isSessionEditable()) {
          Divider()
            .color(this.palette.borderSubtle)
            .strokeWidth(0.5)
            .margin({ left: 14 })

          Row({ space: 8 }) {
            Text(L('Permission Mode'))
              .fontSize(14)
              .fontColor(this.palette.ink)
            Blank()
            Row({ space: 6 }) {
              Text(
                runtimeModeDisplayTitle(
                  this.selectedRuntimeMode.length > 0 ? this.selectedRuntimeMode : 'auto'
                )
              )
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })

              HermeshSymbol({
                name: this.modePickerOpen ? 'chevron.down' : 'chevron.right',
                sizeVp: 13,
                color: this.palette.inkTertiary,
              })
            }
            .constraintSize({ maxWidth: '62%' })
            .alignItems(VerticalAlign.Center)
          }
          .width('100%')
          .height(48)
          .padding({ left: 14, right: 14 })
          .alignItems(VerticalAlign.Center)
          .onClick(() => {
            triggerLightHaptic();
            this.modePickerOpen = !this.modePickerOpen;
          })

          if (this.modePickerOpen) {
            Column() {
              Column() {
                ForEach(
                  SHEET_RUNTIME_MODES,
                  (rm: RuntimeModeItem, idx: number) => {
                    Column() {
                      if (idx > 0) {
                        Divider()
                          .color(this.palette.borderSubtle)
                          .strokeWidth(0.5)
                          .margin({ left: 12 })
                      }
                      Row({ space: 10 }) {
                        Column({ space: 2 }) {
                          Text(L(rm.titleKey))
                            .fontSize(13.5)
                            .fontWeight(FontWeight.Medium)
                            .fontColor(
                              rm.id === 'full_access' ? this.palette.warning : this.palette.ink
                            )
                          Text(L(rm.descKey))
                            .fontSize(11.5)
                            .fontColor(this.palette.inkSecondary)
                        }
                        .layoutWeight(1)
                        .alignItems(HorizontalAlign.Start)

                        if (
                          (this.selectedRuntimeMode.length > 0
                            ? this.selectedRuntimeMode
                            : 'auto') === rm.id
                        ) {
                          HermeshSymbol({
                            name: 'checkmark',
                            sizeVp: 15,
                            color: this.palette.brandAccent,
                          })
                        }
                      }
                      .width('100%')
                      .padding(12)
                      .alignItems(VerticalAlign.Center)
                      .onClick(() => {
                        this.applyRuntimeMode(rm.id);
                      })
                    }
                  },
                  (rm: RuntimeModeItem) => `srm-${rm.id}-${this.selectedRuntimeMode}`
                )
              }
              .width('100%')
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(12)
            }
            .width('100%')
            .padding({ left: 12, right: 12, bottom: 10 })
          }
        }
      }
      .width('100%')
      .backgroundColor(this.palette.surface)
      .borderRadius(16)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderCollaborationActionsCard() {
    if (this.detail !== null && this.detail.session !== null) {
      Column() {
        if (this.detail.migrationTargets.length > 0 && !this.detail.shareInfo.isSharedWithMe) {
          Row({ space: 12 }) {
            HermeshSymbol({
              name: 'arrow.left.arrow.right',
              sizeVp: 16,
              color: this.palette.inkSecondary,
            })
            Text(L('Continue On'))
              .fontSize(14.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 13,
              color: this.palette.inkTertiary,
            })
          }
          .width('100%')
          .height(48)
          .padding({ left: 14, right: 14 })
          .alignItems(VerticalAlign.Center)
          .onClick(() => {
            triggerLightHaptic();
            this.openContinueOnSheet();
          })

          Divider()
            .color(this.palette.borderSubtle)
            .strokeWidth(0.5)
            .margin({ left: 42 })
        }

        if (!this.detail.shareInfo.isSharedWithMe) {
          Row({ space: 12 }) {
            HermeshSymbol({
              name: 'person.badge.plus',
              sizeVp: 16,
              color: this.palette.inkSecondary,
            })
            Text(L('Invite to Collaborate…'))
              .fontSize(14.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 13,
              color: this.palette.inkTertiary,
            })
          }
          .width('100%')
          .height(48)
          .padding({ left: 14, right: 14 })
          .alignItems(VerticalAlign.Center)
          .onClick(() => {
            triggerLightHaptic();
            this.openInviteCollaborateSheet();
          })

          Divider()
            .color(this.palette.borderSubtle)
            .strokeWidth(0.5)
            .margin({ left: 42 })

          Row({ space: 12 }) {
            HermeshSymbol({
              name: 'square.and.arrow.up',
              sizeVp: 16,
              color: this.palette.inkSecondary,
            })
            Text(L('Share…'))
              .fontSize(14.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 13,
              color: this.palette.inkTertiary,
            })
          }
          .width('100%')
          .height(48)
          .padding({ left: 14, right: 14 })
          .alignItems(VerticalAlign.Center)
          .onClick(() => {
            triggerLightHaptic();
            this.openPublishSheet();
          })
        } else {
          Row({ space: 12 }) {
            HermeshSymbol({
              name: 'person.2',
              sizeVp: 16,
              color: this.palette.inkSecondary,
            })
            Text(L('Who’s Here'))
              .fontSize(14.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 13,
              color: this.palette.inkTertiary,
            })
          }
          .width('100%')
          .height(48)
          .padding({ left: 14, right: 14 })
          .alignItems(VerticalAlign.Center)
          .onClick(() => {
            triggerLightHaptic();
            this.openWhosHereSheet();
          })
        }
      }
      .width('100%')
      .backgroundColor(this.palette.surface)
      .borderRadius(16)
      .border({ width: 0.5, color: this.palette.border })
    }
  }

  @Builder
  renderCheckpointsSection() {
    if (this.detail !== null) {
      Column({ space: 8 }) {
        Row() {
          Text(sessionsL('Checkpoints'))
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
          Blank()
          Text(L('Fork Session'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .onClick(() => {
              this.forkAtTurn(0);
            })
        }
        .width('100%')
        .padding({ left: 4, right: 4 })

        if (this.detail.checkpoints.length > 0) {
          // Neutral concentric rewind mode segmented control
          Row({ space: 2 }) {
            this.renderRewindModeChip('conversation_and_code', L('Code and Conversation'))
            this.renderRewindModeChip('conversation_only', L('Conversation Only'))
            this.renderRewindModeChip('code_only', L('Code Only'))
          }
          .width('100%')
          .padding(3)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(10)

          ForEach(
            this.detail.checkpoints,
            (cp: RichCheckpointDto) => {
              Column({ space: 8 }) {
                Row({ space: 8 }) {
                  Text(`#${cp.turn}`)
                    .fontFamily('monospace')
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Bold)
                    .fontColor(this.palette.ink)
                  Text(cp.createdText)
                    .fontSize(11.5)
                    .fontColor(this.palette.inkSecondary)
                    .layoutWeight(1)
                  if (cp.filesCount > 0) {
                    Row({ space: 5 }) {
                      Text(`+${cp.additions}`)
                        .fontFamily('monospace')
                        .fontSize(11.5)
                        .fontColor(this.palette.gitAdd)
                      if (cp.deletions > 0) {
                        Text(`−${cp.deletions}`)
                          .fontFamily('monospace')
                          .fontSize(11.5)
                          .fontColor(this.palette.gitDel)
                      }
                    }
                  }
                }
                .width('100%')

                Row({ space: 8 }) {
                  Button(this.selectedRewindMode === 'code_only' ? L('Restore Code') : L('Rewind'))
                    .layoutWeight(1)
                    .height(34)
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Medium)
                    .backgroundColor(this.palette.surfaceElevated)
                    .fontColor(this.palette.ink)
                    .borderRadius(9)
                    .enabled(!this.busy)
                    .onClick(() => {
                      this.rewindCheckpoint(cp);
                    })

                  Button(L('Fork from Here'))
                    .layoutWeight(1)
                    .height(34)
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Medium)
                    .backgroundColor(this.palette.surfaceElevated)
                    .fontColor(this.palette.ink)
                    .borderRadius(9)
                    .enabled(!this.busy)
                    .onClick(() => {
                      this.forkAtTurn(cp.turn);
                    })
                }
                .width('100%')
              }
              .width('100%')
              .padding(12)
              .backgroundColor(this.palette.surface)
              .borderRadius(14)
              .border({ width: 0.5, color: this.palette.border })
            },
            (cp: RichCheckpointDto) => `cp-${cp.checkpointId}-${cp.turn}-${this.selectedRewindMode}`
          )
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder
  renderRewindModeChip(modeId: string, label: string) {
    Text(label)
      .fontSize(11.5)
      .fontWeight(this.selectedRewindMode === modeId ? FontWeight.Medium : FontWeight.Regular)
      .fontColor(this.selectedRewindMode === modeId ? this.palette.ink : this.palette.inkSecondary)
      .padding({ left: 8, right: 8, top: 6, bottom: 6 })
      .backgroundColor(
        this.selectedRewindMode === modeId ? this.palette.surface : 'transparent'
      )
      .borderRadius(7)
      .shadow(
        this.selectedRewindMode === modeId
          ? {
              radius: 4,
              color: this.palette.isDark ? '#33000000' : '#14000000',
              offsetX: 0,
              offsetY: 1,
            }
          : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
      )
      .maxLines(1)
      .textOverflow({ overflow: TextOverflow.Ellipsis })
      .layoutWeight(1)
      .textAlign(TextAlign.Center)
      .onClick(() => {
        if (this.selectedRewindMode !== modeId) {
          triggerLightHaptic();
          this.selectedRewindMode = modeId;
        }
      })
  }

  @Builder
  renderArchiveAndDeleteSection() {
    Column({ space: 10 }) {
      if (this.archiveConfirmOpen && this.archiveCheck !== null) {
        Column({ space: 10 }) {
          Text(
            this.archiveCheck.childCount > 0
              ? this.archiveCheck.childCount === 1
                ? L('Archive “%@” and %lld task?', this.detail?.session?.title ?? '', 1)
                : L(
                    'Archive “%@” and %lld tasks?',
                    this.detail?.session?.title ?? '',
                    this.archiveCheck.childCount
                  )
              : L('Archive “%@”?', this.detail?.session?.title ?? '')
          )
            .fontSize(14.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)

          if (this.archiveCheck.childCount > 0) {
            Text(
              this.archiveCheck.childCount === 1
                ? L(
                    'The %lld task it sent will be archived too, releasing its worktree while keeping changes on its branch. You can unarchive them later.',
                    1
                  )
                : L(
                    'The %lld tasks it sent will be archived too, releasing their worktrees while keeping changes on their branches. You can unarchive them later.',
                    this.archiveCheck.childCount
                  )
            )
              .fontSize(12.5)
              .lineHeight(18)
              .fontColor(this.palette.inkSecondary)

            if (this.archiveCheck.uncommittedFiles > 0) {
              Text(
                L(
                  '%lld of these tasks have uncommitted changes, which will be saved.',
                  this.archiveCheck.uncommittedFiles
                )
              )
                .fontSize(12.5)
                .lineHeight(18)
                .fontColor(this.palette.inkSecondary)
            }
          } else if (this.archiveCheck.uncommittedFiles > 0) {
            Text(
              L(
                '%lld files are not committed. Archiving saves these changes; unarchive to restore them.',
                this.archiveCheck.uncommittedFiles
              )
            )
              .fontSize(12.5)
              .lineHeight(18)
              .fontColor(this.palette.inkSecondary)
          }

          if (this.archiveCheck.localFiles.length > 0) {
            Text(L('%lld items may not be temporary', this.archiveCheck.localFiles.length))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)

            if (this.visibleArchiveLocalFiles().length > 6) {
              Scroll() {
                Column({ space: 4 }) {
                  ForEach(
                    this.visibleArchiveLocalFiles(),
                    (fp: string, idx: number) => {
                      Text(fp)
                        .fontFamily('monospace')
                        .fontSize(11.5)
                        .fontColor(this.palette.inkSecondary)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                        .width('100%')
                    },
                    (fp: string, idx: number) => `alf-${idx}-${fp}`
                  )
                }
                .width('100%')
                .alignItems(HorizontalAlign.Start)
              }
              .align(Alignment.Top)
              .width('100%')
              .constraintSize({ maxHeight: 148 })
              .padding(10)
              .backgroundColor(this.palette.surfaceCode)
              .borderRadius(10)
            } else {
              Column({ space: 4 }) {
                ForEach(
                  this.visibleArchiveLocalFiles(),
                  (fp: string, idx: number) => {
                    Text(fp)
                      .fontFamily('monospace')
                      .fontSize(11.5)
                      .fontColor(this.palette.inkSecondary)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .width('100%')
                  },
                  (fp: string, idx: number) => `alfs-${idx}-${fp}`
                )
              }
              .width('100%')
              .padding(10)
              .backgroundColor(this.palette.surfaceCode)
              .borderRadius(10)
              .alignItems(HorizontalAlign.Start)
            }

            if (!this.archiveShowAllLocalFiles && this.archiveCheck.localFiles.length > 3) {
              Text(L('%lld more items', this.archiveCheck.localFiles.length - 3))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.brandAccent)
                .padding({ top: 2, bottom: 2 })
                .onClick(() => {
                  triggerLightHaptic();
                  this.archiveShowAllLocalFiles = true;
                })
            }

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
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Toggle({ type: ToggleType.Switch, isOn: this.archiveDeleteLocalFiles })
                .selectedColor(this.palette.brandAccent)
                .onChange((isOn: boolean) => {
                  this.archiveDeleteLocalFiles = isOn;
                })
            }
            .width('100%')
            .padding({ top: 2, bottom: 2 })
            .alignItems(VerticalAlign.Center)
          }

          Row({ space: 8 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(38)
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(10)
              .onClick(() => {
                this.archiveConfirmOpen = false;
              })
            Button(
              this.archiveDeleteLocalFiles
                ? L('Archive and Delete')
                : this.archiveCheck.childCount > 0
                  ? L('Archive All')
                  : L('Archive')
            )
              .layoutWeight(1)
              .height(38)
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(
                this.archiveDeleteLocalFiles ? this.palette.danger : this.palette.brandAccent
              )
              .fontColor('#FFFFFF')
              .borderRadius(10)
              .onClick(() => {
                this.confirmArchiveFromCard();
              })
          }
          .width('100%')
        }
        .width('100%')
        .padding(14)
        .backgroundColor(this.palette.surface)
        .borderRadius(16)
        .border({ width: 0.5, color: this.palette.border })
        .alignItems(HorizontalAlign.Start)
      } else {
        Button(
          this.detail?.session?.status === 'archived'
            ? L('Unarchive')
            : (this.detail?.session?.childCount ?? 0) > 0
              ? L('Archive…')
              : L('Archive')
        )
          .width('100%')
          .height(46)
          .fontSize(14.5)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.surface)
          .fontColor(this.palette.ink)
          .borderRadius(14)
          .border({ width: 0.5, color: this.palette.border })
          .enabled(!this.busy)
          .onClick(() => {
            this.beginArchiveFlow();
          })
      }

      if (this.deleteConfirmOpen) {
        Column({ space: 10 }) {
          Text(
            this.detail?.session?.isChannelPlace === true
              ? L('Clear the conversation in “%@”?', this.detail?.session?.title ?? '')
              : L('Delete “%@”?', this.detail?.session?.title ?? '')
          )
            .fontSize(14.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.danger)
          Text(this.buildDeleteConsequenceMessage())
            .fontSize(12.5)
            .lineHeight(18)
            .fontColor(this.palette.inkSecondary)
          Row({ space: 8 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(38)
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.surface)
              .fontColor(this.palette.ink)
              .borderRadius(10)
              .onClick(() => {
                this.deleteConfirmOpen = false;
              })
            Button(
              this.detail?.session?.isChannelPlace === true ? L('Clear Conversation') : L('Delete')
            )
              .layoutWeight(1)
              .height(38)
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.danger)
              .fontColor('#FFFFFF')
              .borderRadius(10)
              .enabled(!this.busy)
              .onClick(() => {
                this.commitDeleteSession();
              })
          }
          .width('100%')
        }
        .width('100%')
        .padding(14)
        .backgroundColor(this.palette.dangerSoft)
        .borderRadius(16)
        .alignItems(HorizontalAlign.Start)
      } else {
        Button(L('Delete…'))
          .width('100%')
          .height(46)
          .fontSize(14.5)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.surface)
          .fontColor(this.palette.danger)
          .borderRadius(14)
          .border({ width: 0.5, color: this.palette.border })
          .enabled(!this.busy)
          .onClick(() => {
            this.deleteConfirmOpen = true;
          })
      }
    }
    .width('100%')
  }
}

// ============================================================================
// 2. SessionChangesSheetView
// ============================================================================

@Component
export struct SessionChangesSheetView {
  @Prop sessionId: string = '';
  @Prop machineId: string = '';
  @Prop turnOrdinal: number = 0;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State turnScoped: boolean = false;
  @State resolvedTurnOrdinal: number = 0;
  @State query: string = '';
  @State allChanges: GroupedChangesViewDto | null = null;
  @State turnChanges: GroupedChangesViewDto | null = null;
  @State checkpoints: Array<RichCheckpointDto> = [];
  @State loadingAll: boolean = true;
  @State loadingTurn: boolean = false;
  @State failedAll: boolean = false;
  @State failedTurn: boolean = false;
  @State collapsedDirs: Array<string> = [];
  @State selectedFilePath: string = '';

  private unmounted: boolean = false;

  aboutToAppear(): void {
    this.unmounted = false;
    this.turnScoped = this.turnOrdinal > 0;
    this.resolvedTurnOrdinal = this.turnOrdinal;
    this.selectedFilePath = '';
    this.updateSheetBackHandler();
    this.loadBothScopesConcurrently();
  }

  aboutToDisappear(): void {
    this.unmounted = true;
    AppStore.instance.sheetBackHandler = null;
  }

  private updateSheetBackHandler(): void {
    if (this.selectedFilePath.length > 0) {
      AppStore.instance.sheetBackHandler = (): boolean => {
        if (this.selectedFilePath.length > 0) {
          this.selectedFilePath = '';
          this.updateSheetBackHandler();
          return true;
        }
        return false;
      };
    } else {
      AppStore.instance.sheetBackHandler = null;
    }
  }

  private selectFileForDiff(path: string): void {
    triggerLightHaptic();
    this.selectedFilePath = path;
    this.updateSheetBackHandler();
  }

  private backToFilesList(): void {
    triggerLightHaptic();
    this.selectedFilePath = '';
    this.updateSheetBackHandler();
  }

  private effectiveTurnRunArg(): string {
    if (this.turnScoped && this.resolvedTurnOrdinal > 0) {
      return `${this.resolvedTurnOrdinal}`;
    }
    return '';
  }

  private async loadBothScopesConcurrently(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.sessionId.length === 0) {
      this.loadingAll = false;
      this.loadingTurn = false;
      return;
    }
    const mid = resolveMachineForSession(this.machineId, this.sessionId);
    this.loadingAll = true;
    this.failedAll = false;
    if (this.turnOrdinal > 0) {
      this.loadingTurn = true;
      this.failedTurn = false;
    }

    const allTask = eng
      .loadGroupedSessionDiff(mid, this.sessionId)
      .then((res: GroupedChangesViewDto) => {
        if (!this.unmounted) {
          this.allChanges = res;
        }
      })
      .catch(() => {
        if (!this.unmounted) {
          this.failedAll = true;
        }
      })
      .finally(() => {
        if (!this.unmounted) {
          this.loadingAll = false;
        }
      });

    const detailTask = eng
      .loadRichSessionDetail(mid, this.sessionId)
      .then(async (d: RichSessionDetailDto) => {
        if (this.unmounted) return;
        this.checkpoints = d.checkpoints;
        if (this.resolvedTurnOrdinal === 0 && d.checkpoints.length > 0) {
          let maxTurn = 0;
          for (let i = 0; i < d.checkpoints.length; i++) {
            if (d.checkpoints[i].turn > maxTurn) {
              maxTurn = d.checkpoints[i].turn;
            }
          }
          if (maxTurn > 0) {
            this.resolvedTurnOrdinal = maxTurn;
            this.loadingTurn = true;
            this.failedTurn = false;
            try {
              const tRes = await eng.loadGroupedSessionDiff(mid, this.sessionId, `${maxTurn}`);
              if (!this.unmounted) {
                this.turnChanges = tRes;
              }
            } catch {
              if (!this.unmounted) {
                this.failedTurn = true;
              }
            } finally {
              if (!this.unmounted) {
                this.loadingTurn = false;
              }
            }
          }
        }
      })
      .catch(() => {
        // Optional checkpoint metadata
      });

    if (this.turnOrdinal > 0) {
      const turnTask = eng
        .loadGroupedSessionDiff(mid, this.sessionId, `${this.turnOrdinal}`)
        .then((tRes: GroupedChangesViewDto) => {
          if (!this.unmounted) {
            this.turnChanges = tRes;
          }
        })
        .catch(() => {
          if (!this.unmounted) {
            this.failedTurn = true;
          }
        })
        .finally(() => {
          if (!this.unmounted) {
            this.loadingTurn = false;
          }
        });
      await Promise.all([allTask, detailTask, turnTask]);
    } else {
      await Promise.all([allTask, detailTask]);
    }
  }

  private findTurnCheckpoint(): RichCheckpointDto | null {
    if (this.resolvedTurnOrdinal <= 0) return null;
    for (let i = 0; i < this.checkpoints.length; i++) {
      if (this.checkpoints[i].turn === this.resolvedTurnOrdinal) {
        return this.checkpoints[i];
      }
    }
    return null;
  }

  private turnChangedCount(): number {
    if (this.turnChanges !== null) {
      return this.turnChanges.files.length;
    }
    const cp = this.findTurnCheckpoint();
    if (cp !== null) {
      return cp.files.length > 0 ? cp.files.length : cp.filesCount;
    }
    return 0;
  }

  private allChangedCount(): number {
    if (this.allChanges !== null) {
      return this.allChanges.files.length;
    }
    return 0;
  }

  private resolveRepoIdMap(): Map<string, string> {
    const out = new Map<string, string>();
    for (let i = 0; i < this.checkpoints.length; i++) {
      const files = this.checkpoints[i].files;
      for (let j = 0; j < files.length; j++) {
        const pid = files[j].projectId ?? '';
        if (pid.length > 0) {
          out.set(files[j].path, pid);
        }
      }
    }
    return out;
  }

  private resolveGroupMemberIds(): Array<string> {
    const card = findWorldSessionCard(this.sessionId);
    if (card === null || card.projectId.length === 0) return [];
    const projs = AppStore.instance.world.projects;
    for (let i = 0; i < projs.length; i++) {
      if (
        projs[i].machineId === card.machineId &&
        projs[i].projectId === card.projectId &&
        projs[i].isGroup
      ) {
        return projs[i].memberIds;
      }
    }
    return [];
  }

  private activeUnfilteredEntries(): Array<ChangedFileEntry> {
    const repoMap = this.resolveRepoIdMap();
    const members = this.resolveGroupMemberIds();
    const inferRepo = (path: string): string => {
      const tagged = repoMap.get(path) ?? '';
      if (tagged.length > 0) return tagged;
      for (let i = 0; i < members.length; i++) {
        const m = members[i];
        if (m.length > 0 && path.startsWith(`${m}/`)) {
          return m;
        }
      }
      return '';
    };

    if (this.turnScoped && this.resolvedTurnOrdinal > 0) {
      if (this.turnChanges !== null) {
        const list: Array<ChangedFileEntry> = [];
        for (let i = 0; i < this.turnChanges.files.length; i++) {
          const f = this.turnChanges.files[i];
          const repoId = inferRepo(f.path);
          list.push({
            path: f.path,
            status: f.status,
            additions: f.additions,
            deletions: f.deletions,
            projectId: repoId.length > 0 ? repoId : undefined,
          });
        }
        return list;
      }
      const cp = this.findTurnCheckpoint();
      if (cp !== null) {
        return cp.files;
      }
      return [];
    }

    if (this.allChanges !== null) {
      const list: Array<ChangedFileEntry> = [];
      for (let i = 0; i < this.allChanges.files.length; i++) {
        const f = this.allChanges.files[i];
        const repoId = inferRepo(f.path);
        list.push({
          path: f.path,
          status: f.status,
          additions: f.additions,
          deletions: f.deletions,
          projectId: repoId.length > 0 ? repoId : undefined,
        });
      }
      return list;
    }
    return [];
  }

  private isActiveScopeLoading(): boolean {
    if (this.turnScoped && this.resolvedTurnOrdinal > 0) {
      return this.loadingTurn && this.turnChanges === null && this.findTurnCheckpoint() === null;
    }
    return this.loadingAll && this.allChanges === null;
  }

  private isActiveScopeFailed(): boolean {
    if (this.turnScoped && this.resolvedTurnOrdinal > 0) {
      return this.failedTurn && this.turnChanges === null && this.findTurnCheckpoint() === null;
    }
    return this.failedAll && this.allChanges === null;
  }

  private totalAdditions(entries: Array<ChangedFileEntry>): number {
    let sum = 0;
    for (let i = 0; i < entries.length; i++) {
      sum += entries[i].additions;
    }
    return sum;
  }

  private totalDeletions(entries: Array<ChangedFileEntry>): number {
    let sum = 0;
    for (let i = 0; i < entries.length; i++) {
      sum += entries[i].deletions;
    }
    return sum;
  }

  private findSelectedParsedFileDiff(): ParsedFileDiff | null {
    const src =
      this.turnScoped && this.resolvedTurnOrdinal > 0 ? this.turnChanges : this.allChanges;
    if (src === null) return null;
    for (let i = 0; i < src.files.length; i++) {
      if (src.files[i].path === this.selectedFilePath) {
        return src.files[i];
      }
    }
    return null;
  }

  private isDirCollapsed(dirKey: string): boolean {
    return this.query.trim().length === 0 && this.collapsedDirs.includes(dirKey);
  }

  private toggleDir(dirKey: string): void {
    if (this.collapsedDirs.includes(dirKey)) {
      this.collapsedDirs = this.collapsedDirs.filter((d: string) => d !== dirKey);
    } else {
      const next = this.collapsedDirs.slice();
      next.push(dirKey);
      this.collapsedDirs = next;
    }
  }

  private openFileAndCloseSheet(path: string): void {
    triggerLightHaptic();
    const mid = resolveMachineForSession(this.machineId, this.sessionId);
    const r = createRouteEntry('SessionFile', path, mid);
    r.sessionId = this.sessionId;
    r.turnId = this.effectiveTurnRunArg();
    r.path = path;
    AppStore.instance.sheetBackHandler = null;
    AppStore.instance.closeSheet();
    AppStore.instance.pushRoute(r);
  }

  build() {
    Column() {
      // Standardized sheet drag grabber
      Row() {
        Row()
          .width(36)
          .height(4)
          .borderRadius(2)
          .backgroundColor(this.palette.border)
      }
      .width('100%')
      .padding({ top: 8, bottom: 2 })
      .justifyContent(FlexAlign.Center)

      if (this.selectedFilePath.length > 0) {
        this.renderSingleFileDiffLevel()
      } else {
        this.renderChangesListLevel()
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }

  @Builder
  renderChangesListLevel() {
    // Level 1 Mathematically Centered 48vp Sheet Header
    Stack({ alignContent: Alignment.Center }) {
      Text(L('Changes'))
        .fontSize(17)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.ink)
        .maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
        .constraintSize({ maxWidth: '68%' })

      Row() {
        Row() {
          HermeshSymbol({
            name: 'xmark',
            sizeVp: 14,
            color: this.palette.inkSecondary,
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
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .height(48)
    .padding({ left: 16, right: 16 })
    .border({ width: { bottom: 0.5 }, color: this.palette.border })

    // Neutral concentric Segmented Control (left) + inline +add −del monospace stats (right) + filter bar
    Column({ space: 10 }) {
      Row({ space: 8 }) {
        if (this.resolvedTurnOrdinal > 0) {
          Row({ space: 2 }) {
            Text(L('This turn (%lld)', this.turnChangedCount()))
              .fontSize(12.5)
              .fontWeight(this.turnScoped ? FontWeight.Medium : FontWeight.Regular)
              .fontColor(this.turnScoped ? this.palette.ink : this.palette.inkSecondary)
              .padding({ left: 11, right: 11, top: 6, bottom: 6 })
              .backgroundColor(this.turnScoped ? this.palette.surface : 'transparent')
              .borderRadius(7)
              .shadow(
                this.turnScoped
                  ? {
                      radius: 4,
                      color: this.palette.isDark ? '#33000000' : '#14000000',
                      offsetX: 0,
                      offsetY: 1,
                    }
                  : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
              )
              .onClick(() => {
                if (!this.turnScoped) {
                  triggerLightHaptic();
                  this.turnScoped = true;
                }
              })

            Text(L('All (%lld)', this.allChangedCount()))
              .fontSize(12.5)
              .fontWeight(!this.turnScoped ? FontWeight.Medium : FontWeight.Regular)
              .fontColor(!this.turnScoped ? this.palette.ink : this.palette.inkSecondary)
              .padding({ left: 11, right: 11, top: 6, bottom: 6 })
              .backgroundColor(!this.turnScoped ? this.palette.surface : 'transparent')
              .borderRadius(7)
              .shadow(
                !this.turnScoped
                  ? {
                      radius: 4,
                      color: this.palette.isDark ? '#33000000' : '#14000000',
                      offsetX: 0,
                      offsetY: 1,
                    }
                  : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
              )
              .onClick(() => {
                if (this.turnScoped) {
                  triggerLightHaptic();
                  this.turnScoped = false;
                }
              })
          }
          .padding(3)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(10)
        } else if (!this.isActiveScopeLoading()) {
          Text(L('All (%lld)', this.allChangedCount()))
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
        }

        Blank()

        if (this.activeUnfilteredEntries().length > 0) {
          Row({ space: 6 }) {
            Text(`+${this.totalAdditions(this.activeUnfilteredEntries())}`)
              .fontFamily('monospace')
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.gitAdd)
            if (this.totalDeletions(this.activeUnfilteredEntries()) > 0) {
              Text(`−${this.totalDeletions(this.activeUnfilteredEntries())}`)
                .fontFamily('monospace')
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.gitDel)
            }
          }
          .alignItems(VerticalAlign.Center)
        }
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      if (this.activeUnfilteredEntries().length > 0 || this.query.length > 0) {
        Row({ space: 6 }) {
          HermeshSymbol({
            name: 'magnifyingglass',
            sizeVp: 15,
            color: this.palette.inkTertiary,
          })

          TextInput({ text: this.query, placeholder: L('Filter changed files…') })
            .layoutWeight(1)
            .height(36)
            .fontSize(13.5)
            .fontColor(this.palette.ink)
            .placeholderColor(this.palette.inkTertiary)
            .backgroundColor('transparent')
            .padding({ left: 2, right: 4 })
            .onChange((v: string) => {
              // Client-side in-memory filtering on every keystroke (no GetDiff re-fetch)
              this.query = v;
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
              triggerLightHaptic();
              this.query = '';
            })
          }
        }
        .width('100%')
        .height(36)
        .padding({ left: 11, right: 8 })
        .alignItems(VerticalAlign.Center)
        .backgroundColor(this.palette.surface)
        .borderRadius(10)
        .border({ width: 0.5, color: this.palette.border })
      }
    }
    .width('100%')
    .padding({ left: 16, right: 16, top: 10, bottom: 8 })

    // Level 1 Body
    if (this.isActiveScopeLoading()) {
      Column({ space: 8 }) {
        LoadingProgress()
          .width(24)
          .height(24)
          .color(this.palette.inkSecondary)
        Text(L('Reading the changes…'))
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')
      .layoutWeight(1)
      .justifyContent(FlexAlign.Center)
    } else if (this.isActiveScopeFailed()) {
      Column({ space: 10 }) {
        HermeshSymbol({
          name: 'exclamationmark.circle',
          sizeVp: 26,
          color: this.palette.inkTertiary,
        })
        Text(L('The changes can’t be fetched right now.'))
          .fontSize(13.5)
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')
      .layoutWeight(1)
      .justifyContent(FlexAlign.Center)
    } else if (this.activeUnfilteredEntries().length === 0) {
      Column({ space: 10 }) {
        HermeshSymbol({
          name: 'checkmark.circle',
          sizeVp: 28,
          color: this.palette.inkTertiary,
        })
        Text(L('No changes'))
          .fontSize(14)
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')
      .layoutWeight(1)
      .justifyContent(FlexAlign.Center)
    } else if (groupChangedEntriesByDir(this.activeUnfilteredEntries(), this.query).length === 0) {
      Column({ space: 10 }) {
        HermeshSymbol({
          name: 'magnifyingglass',
          sizeVp: 24,
          color: this.palette.inkTertiary,
        })
        Text(L('No matching files'))
          .fontSize(13.5)
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')
      .layoutWeight(1)
      .justifyContent(FlexAlign.Center)
    } else {
      Scroll() {
        Column({ space: 14 }) {
          if (groupChangedEntriesByRepo(this.activeUnfilteredEntries(), this.query).length > 0) {
            ForEach(
              groupChangedEntriesByRepo(this.activeUnfilteredEntries(), this.query),
              (repo: ChangedRepoGroup) => {
                Column({ space: 8 }) {
                  // Repository Header
                  Row({ space: 6 }) {
                    HermeshSymbol({
                      name: 'square.stack.3d.up',
                      sizeVp: 15,
                      color: this.palette.brandAccent,
                    })
                    Text(repo.projectId)
                      .fontSize(13.5)
                      .fontWeight(FontWeight.Bold)
                      .fontColor(this.palette.ink)
                      .layoutWeight(1)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                    Text(`+${repo.additions}`)
                      .fontFamily('monospace')
                      .fontSize(11.5)
                      .fontColor(this.palette.gitAdd)
                    if (repo.deletions > 0) {
                      Text(`−${repo.deletions}`)
                        .fontFamily('monospace')
                        .fontSize(11.5)
                        .fontColor(this.palette.gitDel)
                    }
                  }
                  .width('100%')
                  .alignItems(VerticalAlign.Center)
                  .padding({ left: 4, right: 4, top: 4, bottom: 2 })

                  ForEach(
                    repo.byDir,
                    (grp: ChangedDirGroup) => {
                      this.renderDirGroupSection(grp, `${repo.projectId}:`)
                    },
                    (grp: ChangedDirGroup) =>
                      `rgdir-${repo.projectId}-${grp.dir}-${grp.files.length}-${this.isDirCollapsed(`${repo.projectId}:${grp.dir}`)}`
                  )
                }
                .width('100%')
              },
              (repo: ChangedRepoGroup) => `crepo-${repo.projectId}-${repo.files.length}`
            )
          } else {
            ForEach(
              groupChangedEntriesByDir(this.activeUnfilteredEntries(), this.query),
              (grp: ChangedDirGroup) => {
                this.renderDirGroupSection(grp, '')
              },
              (grp: ChangedDirGroup) =>
                `gdir-${grp.dir}-${grp.files.length}-${this.isDirCollapsed(grp.dir)}`
            )
          }
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 6, bottom: 28 })
      }
      .align(Alignment.Top)
      .width('100%')
      .layoutWeight(1)
    }
  }

  @Builder
  renderDirGroupSection(grp: ChangedDirGroup, keyPrefix: string) {
    Column({ space: 6 }) {
      Row({ space: 6 }) {
        HermeshSymbol({
          name: this.isDirCollapsed(`${keyPrefix}${grp.dir}`) ? 'chevron.right' : 'chevron.down',
          sizeVp: 12,
          color: this.palette.inkTertiary,
        })
        SessionFileIconView({
          name: grp.dir === '.' || grp.dir.length === 0 ? '' : sheetBaseName(grp.dir),
          isDir: true,
          sizeVp: 16,
          isDark: this.palette.isDark,
        })
        Text(grp.dir === '.' || grp.dir.length === 0 ? L('Root') : grp.dir)
          .fontFamily('monospace')
          .fontSize(12)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .layoutWeight(1)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
        Text(`${grp.files.length}`)
          .fontFamily('monospace')
          .fontSize(11)
          .fontColor(this.palette.inkTertiary)
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)
      .padding({ left: 4, right: 4, top: 3, bottom: 3 })
      .onClick(() => {
        triggerLightHaptic();
        this.toggleDir(`${keyPrefix}${grp.dir}`);
      })

      if (!this.isDirCollapsed(`${keyPrefix}${grp.dir}`)) {
        Column() {
          ForEach(
            grp.files,
            (f: ChangedFileEntry, idx: number) => {
              Column() {
                if (idx > 0) {
                  Divider()
                    .color(this.palette.borderSubtle)
                    .strokeWidth(0.5)
                    .margin({ left: 38 })
                }
                Row({ space: 8 }) {
                  SessionFileIconView({
                    name: sheetBaseName(f.path),
                    isDir: false,
                    sizeVp: 16,
                    isDark: this.palette.isDark,
                  })

                  Text() {
                    Span(sheetFileStem(sheetBaseName(f.path)))
                      .fontSize(13.5)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.ink)
                    if (sheetFileExt(sheetBaseName(f.path)).length > 0) {
                      Span(sheetFileExt(sheetBaseName(f.path)))
                        .fontSize(13.5)
                        .fontWeight(FontWeight.Regular)
                        .fontColor(this.palette.inkTertiary)
                    }
                  }
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .layoutWeight(1)

                  if (f.additions > 0 || f.deletions === 0) {
                    Text(`+${f.additions}`)
                      .fontFamily('monospace')
                      .fontSize(11.5)
                      .fontColor(this.palette.gitAdd)
                  }

                  if (f.deletions > 0) {
                    Text(`−${f.deletions}`)
                      .fontFamily('monospace')
                      .fontSize(11.5)
                      .fontColor(this.palette.gitDel)
                  }

                  HermeshSymbol({
                    name: 'chevron.right',
                    sizeVp: 12,
                    color: this.palette.inkTertiary,
                  })
                }
                .width('100%')
                .constraintSize({ minHeight: 42 })
                .alignItems(VerticalAlign.Center)
                .padding({ left: 12, right: 12, top: 9, bottom: 9 })
                .onClick(() => {
                  this.selectFileForDiff(f.path);
                })
              }
            },
            (f: ChangedFileEntry) => `cfrow-${f.path}-${f.additions}-${f.deletions}`
          )
        }
        .width('100%')
        .backgroundColor(this.palette.surface)
        .borderRadius(14)
        .border({ width: 0.5, color: this.palette.border })
      }
    }
    .width('100%')
  }

  @Builder
  renderSingleFileDiffLevel() {
    // Level 2 In-Sheet SingleFileDiff Mathematically Centered 48vp Navigation Bar
    Stack({ alignContent: Alignment.Center }) {
      Column({ space: 1 }) {
        Text() {
          Span(sheetFileStem(sheetBaseName(this.selectedFilePath)))
            .fontSize(15)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          if (sheetFileExt(sheetBaseName(this.selectedFilePath)).length > 0) {
            Span(sheetFileExt(sheetBaseName(this.selectedFilePath)))
              .fontSize(15)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
          }
        }
        .maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis })

        if (sheetDirName(this.selectedFilePath).length > 0) {
          Text(sheetDirName(this.selectedFilePath))
            .fontFamily('monospace')
            .fontSize(10.5)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .ellipsisMode(EllipsisMode.CENTER)
            .wordBreak(WordBreak.BREAK_ALL)
        }
      }
      .constraintSize({ maxWidth: '48%' })
      .alignItems(HorizontalAlign.Center)

      Row({ space: 8 }) {
        Row() {
          HermeshSymbol({
            name: 'chevron.left',
            sizeVp: 15,
            color: this.palette.ink,
          })
        }
        .width(30)
        .height(30)
        .borderRadius(15)
        .backgroundColor(this.palette.surfaceElevated)
        .justifyContent(FlexAlign.Center)
        .accessibilityDescription(L('Changes'))
        .onClick(() => {
          this.backToFilesList();
        })

        Blank()

        Row() {
          Text(L('Open'))
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
        }
        .height(30)
        .padding({ left: 12, right: 12 })
        .borderRadius(15)
        .backgroundColor(this.palette.surfaceElevated)
        .alignItems(VerticalAlign.Center)
        .onClick(() => {
          this.openFileAndCloseSheet(this.selectedFilePath);
        })

        Row() {
          HermeshSymbol({
            name: 'xmark',
            sizeVp: 14,
            color: this.palette.inkSecondary,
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
          AppStore.instance.sheetBackHandler = null;
          AppStore.instance.closeSheet();
        })
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .height(48)
    .padding({ left: 16, right: 16 })
    .border({ width: { bottom: 0.5 }, color: this.palette.border })

    // Level 2 SingleFileDiff Body
    if (
      (this.turnScoped && this.loadingTurn && this.turnChanges === null) ||
      (!this.turnScoped && this.loadingAll && this.allChanges === null)
    ) {
      Column({ space: 8 }) {
        LoadingProgress()
          .width(24)
          .height(24)
          .color(this.palette.inkSecondary)
        Text(L('Reading the changes…'))
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')
      .layoutWeight(1)
      .justifyContent(FlexAlign.Center)
    } else if (this.findSelectedParsedFileDiff() === null) {
      Column({ space: 10 }) {
        HermeshSymbol({
          name: 'exclamationmark.circle',
          sizeVp: 26,
          color: this.palette.inkTertiary,
        })
        Text(L('The changes can’t be fetched right now.'))
          .fontSize(13.5)
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')
      .layoutWeight(1)
      .justifyContent(FlexAlign.Center)
    } else {
      Scroll() {
        Column({ space: 8 }) {
          if (this.findSelectedParsedFileDiff()?.binary === true) {
            Row({ space: 8 }) {
              HermeshSymbol({
                name: 'doc',
                sizeVp: 16,
                color: this.palette.inkSecondary,
              })
              Text(L('A binary file'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
            }
            .width('100%')
            .padding(16)
            .backgroundColor(this.palette.surface)
            .borderRadius(14)
            .border({ width: 0.5, color: this.palette.border })
          } else {
            Scroll() {
              Column({ space: 0 }) {
                ForEach(
                  this.findSelectedParsedFileDiff()?.hunks ?? [],
                  (hunk: DiffHunk, hIdx: number) => {
                    Column({ space: 0 }) {
                      Row() {
                        Text(hunk.header)
                          .fontFamily('monospace')
                          .fontSize(11.5)
                          .fontColor(this.palette.inkSecondary)
                      }
                      .constraintSize({ minWidth: '100%' })
                      .padding({ left: 12, right: 14, top: 6, bottom: 6 })
                      .backgroundColor(this.palette.surfaceCode)

                      ForEach(
                        hunk.lines,
                        (ln: DiffLine, lIdx: number) => {
                          Row() {
                            Text(
                              ln.new !== undefined
                                ? `${ln.new}`
                                : ln.old !== undefined
                                  ? `${ln.old}`
                                  : ''
                            )
                              .width(42)
                              .padding({ right: 8 })
                              .textAlign(TextAlign.End)
                              .fontFamily('monospace')
                              .fontSize(11.5)
                              .lineHeight(18)
                              .fontColor(this.palette.inkTertiary)

                            Text(
                              `${
                                ln.kind === 'added'
                                  ? '+'
                                  : ln.kind === 'removed'
                                    ? '-'
                                    : ln.kind === 'context'
                                      ? ' '
                                      : ''
                              }${ln.text}`
                            )
                              .padding({ left: 6, right: 16 })
                              .fontFamily('monospace')
                              .fontSize(12)
                              .lineHeight(18)
                              .copyOption(CopyOptions.LocalDevice)
                              .fontColor(
                                ln.kind === 'added'
                                  ? this.palette.diffAddFg
                                  : ln.kind === 'removed'
                                    ? this.palette.diffDelFg
                                    : this.palette.ink
                              )
                          }
                          .constraintSize({ minWidth: '100%' })
                          .padding({ top: 1.5, bottom: 1.5 })
                          .backgroundColor(
                            ln.kind === 'added'
                              ? this.palette.diffAddBg
                              : ln.kind === 'removed'
                                ? this.palette.diffDelBg
                                : 'transparent'
                          )
                        },
                        (_ln: DiffLine, lIdx: number) => `sdl-${this.selectedFilePath}-${hIdx}-${lIdx}`
                      )
                    }
                    .alignItems(HorizontalAlign.Start)
                  },
                  (_h: DiffHunk, hIdx: number) => `shk-${this.selectedFilePath}-${hIdx}`
                )
              }
              .alignItems(HorizontalAlign.Start)
            }
            .scrollable(ScrollDirection.Horizontal)
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(14)
            .clip(true)
            .border({ width: 0.5, color: this.palette.border })
          }
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 12, bottom: 28 })
        .alignItems(HorizontalAlign.Start)
      }
      .align(Alignment.Top)
      .width('100%')
      .layoutWeight(1)
    }
  }
}

// ============================================================================
// 3. MigrateSessionSheetView
// ============================================================================

@Component
export struct MigrateSessionSheetView {
  @Prop sessionId: string = '';
  @Prop targetMachineId: string = '';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State detail: RichSessionDetailDto | null = null;
  @State loading: boolean = true;
  @State chosenMachineId: string = '';
  @State chosenProviderId: string = '';
  @State chosenModelSlug: string = '';
  @State targetCatalog: ComposerCatalogDto | null = null;
  @State runningPolicy: string = 'WAIT_TURN_END';
  @State queuedPrompt: string = '';
  @State excludedPaths: Array<string> = [];
  @State progress: MigrationProgressDto | null = null;
  @State streamRunning: boolean = false;
  @State streamError: string = '';

  private migHandle: StreamHandle | null = null;

  aboutToAppear(): void {
    this.chosenMachineId = this.targetMachineId;
    this.loadMigrationContext();
  }

  aboutToDisappear(): void {
    if (this.migHandle !== null) {
      this.migHandle.close();
      this.migHandle = null;
    }
  }

  private async loadMigrationContext(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.sessionId.length === 0) {
      this.loading = false;
      return;
    }
    this.loading = true;
    try {
      const mid = resolveMachineForSession('', this.sessionId);
      const d = await eng.loadRichSessionDetail(mid, this.sessionId);
      this.detail = d;
      if (this.chosenMachineId.length === 0 && d.migrationTargets.length > 0) {
        let bestId = d.migrationTargets[0].machineId;
        for (let i = 0; i < d.migrationTargets.length; i++) {
          if (d.migrationTargets[i].level !== 'blocked') {
            bestId = d.migrationTargets[i].machineId;
            break;
          }
        }
        this.chosenMachineId = bestId;
      }
      this.syncFallbackForTarget();
    } catch (err) {
      this.streamError = err instanceof Error ? err.message : String(err);
    } finally {
      this.loading = false;
    }
  }

  private selectedTarget(): MigrationTargetOptionDto | null {
    if (this.detail === null) return null;
    for (let i = 0; i < this.detail.migrationTargets.length; i++) {
      if (this.detail.migrationTargets[i].machineId === this.chosenMachineId) {
        return this.detail.migrationTargets[i];
      }
    }
    return this.detail.migrationTargets.length > 0 ? this.detail.migrationTargets[0] : null;
  }

  private syncFallbackForTarget(): void {
    const tgt = this.selectedTarget();
    if (tgt === null) return;
    if (tgt.needsAgentSwitch && tgt.fallbackAgents.length > 0) {
      if (!tgt.fallbackAgents.includes(this.chosenProviderId)) {
        this.chosenProviderId = tgt.fallbackAgents[0];
      }
      this.loadTargetCatalog(tgt.machineId, tgt.targetProjectId);
    } else {
      this.chosenProviderId = '';
      this.chosenModelSlug = '';
      this.targetCatalog = null;
    }
  }

  private async loadTargetCatalog(targetMid: string, targetProj: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || targetMid.length === 0) return;
    try {
      this.targetCatalog = await eng.getComposerCatalog(targetMid, targetProj, false, false);
    } catch {
      this.targetCatalog = null;
    }
  }

  private targetProviderModels(): Array<ComposerModelDto> {
    if (this.targetCatalog === null || this.chosenProviderId.length === 0) return [];
    for (let i = 0; i < this.targetCatalog.providers.length; i++) {
      if (this.targetCatalog.providers[i].instanceId === this.chosenProviderId) {
        return this.targetCatalog.providers[i].models;
      }
    }
    return [];
  }

  private sourceDisplayName(): string {
    if (this.detail !== null && this.detail.session !== null && this.detail.session.machineName.length > 0) {
      return this.detail.session.machineName;
    }
    const card = findWorldSessionCard(this.sessionId);
    if (card !== null && card.machineName.length > 0) {
      return card.machineName;
    }
    return resolveMachineForSession('', this.sessionId);
  }

  private isSourceMachineOnline(): boolean {
    const srcId =
      this.detail !== null && this.detail.session !== null
        ? this.detail.session.machineId
        : resolveMachineForSession('', this.sessionId);
    const m = findWorldMachine(srcId);
    return m !== null ? m.online || m.local : true;
  }

  private sourceMachinePlatform(): string {
    const srcId =
      this.detail !== null && this.detail.session !== null
        ? this.detail.session.machineId
        : resolveMachineForSession('', this.sessionId);
    const m = findWorldMachine(srcId);
    return m !== null && m.platform.length > 0 ? m.platform : 'macos';
  }

  private machinePlatformById(mid: string): string {
    const m = findWorldMachine(mid);
    return m !== null && m.platform.length > 0 ? m.platform : 'macos';
  }

  private isTargetMachineOnline(): boolean {
    const tgt = this.selectedTarget();
    if (tgt !== null) {
      return tgt.online || tgt.local;
    }
    const m = findWorldMachine(this.chosenMachineId);
    return m !== null ? m.online || m.local : true;
  }

  private confirmOversizeMove(): void {
    const dec = this.progress?.decision ?? null;
    if (dec === null) return;
    const fits = this.computeRemainingBytes(dec) <= dec.effectiveLimitBytes;
    const paths = fits
      ? this.excludedPaths.slice()
      : dec.oversizeFiles.map((x: MigrationOversizeFileDto) => x.path);
    this.startMigration(true, paths);
  }

  private targetDisplayName(): string {
    const tgt = this.selectedTarget();
    if (tgt !== null && tgt.machineName.length > 0) {
      return tgt.machineName;
    }
    const machines = AppStore.instance.world.machines;
    for (let i = 0; i < machines.length; i++) {
      if (machines[i].machineId === this.chosenMachineId && machines[i].name.length > 0) {
        return machines[i].name;
      }
    }
    return this.chosenMachineId;
  }

  private clampedProgressPercent(prog: MigrationProgressDto): number {
    if (prog.phase === 'completed') {
      return 100;
    }
    let rawPct = prog.progressPercent;
    if (prog.phase === 'transferring' && prog.bytesTotal > 0) {
      rawPct = Math.round((prog.bytesTransferred / Math.max(1, prog.bytesTotal)) * 100);
    } else if (prog.phase === 'restoring' || prog.phase === 'finalizing') {
      rawPct = Math.max(rawPct, 90);
    }
    return Math.min(92, Math.max(5, Math.round(rawPct)));
  }

  private liveProgressSubtitle(prog: MigrationProgressDto): string {
    if (prog.phase === 'waiting') {
      return L('Waiting for current reply to finish before moving to “%@”…', this.targetDisplayName());
    }
    if (prog.phase === 'transferring') {
      return L(
        'Transferring to “%@” · %lld%%',
        this.targetDisplayName(),
        this.clampedProgressPercent(prog)
      );
    }
    if (prog.phase === 'restoring' || prog.phase === 'finalizing') {
      return L('Restoring workspace on “%@”…', this.targetDisplayName());
    }
    return L('Preparing workspace changes…');
  }

  private isOversizeExcluded(path: string): boolean {
    return this.excludedPaths.includes(path);
  }

  private toggleOversizePath(path: string): void {
    if (this.excludedPaths.includes(path)) {
      this.excludedPaths = this.excludedPaths.filter((p: string) => p !== path);
    } else {
      const next = this.excludedPaths.slice();
      next.push(path);
      this.excludedPaths = next;
    }
  }

  private computeRemainingBytes(dec: MigrationDecisionDto): number {
    let remaining = dec.baseChangesBytes;
    for (let i = 0; i < dec.oversizeFiles.length; i++) {
      const f = dec.oversizeFiles[i];
      if (!this.excludedPaths.includes(f.path)) {
        remaining += f.sizeBytes;
      }
    }
    return Math.max(0, remaining);
  }

  private startMigration(allowLarge: boolean, customExcluded: Array<string>): void {
    const eng = AppStore.instance.getEngine();
    const tgt = this.selectedTarget();
    if (eng === null || tgt === null || tgt.level === 'blocked') return;

    if (this.migHandle !== null) {
      this.migHandle.close();
      this.migHandle = null;
    }

    this.streamError = '';
    this.streamRunning = true;
    const params: StartMigrationParamsDto = {
      sourceSessionId: this.sessionId,
      targetMachineId: tgt.machineId,
      targetProjectId: tgt.targetProjectId,
      targetProviderId:
        tgt.needsAgentSwitch && this.chosenProviderId.length > 0 ? this.chosenProviderId : undefined,
      targetModelSlug:
        tgt.needsAgentSwitch && this.chosenModelSlug.length > 0 ? this.chosenModelSlug : undefined,
      runningPolicy: tgt.isRunning || tgt.isWaitingInput ? this.runningPolicy : undefined,
      queuedPrompt: this.queuedPrompt.trim().length > 0 ? this.queuedPrompt.trim() : undefined,
      excludePaths: customExcluded.length > 0 ? customExcluded : undefined,
      allowLargeTransfer: allowLarge,
    };

    const destMachineId = tgt.machineId;
    this.migHandle = eng.startSessionMigrationStream(
      params,
      (prog: MigrationProgressDto) => {
        this.progress = prog;
        if (prog.migrationId.length > 0) {
          AppStore.instance.setPref(`pendingMigration.${this.sessionId}`, prog.migrationId);
        }
        if (prog.phase === 'needs_decision') {
          this.streamRunning = false;
          AppStore.instance.setPref(`pendingMigration.${this.sessionId}`, '');
        } else if (prog.phase === 'completed') {
          this.streamRunning = false;
          AppStore.instance.setPref(`pendingMigration.${this.sessionId}`, '');
          AppStore.instance.closeSheet();
          if (prog.newSessionId.length > 0) {
            AppStore.instance.openSessionById(prog.newSessionId, destMachineId);
          }
        } else if (prog.phase === 'failed' || prog.phase === 'cancelled') {
          this.streamRunning = false;
          AppStore.instance.setPref(`pendingMigration.${this.sessionId}`, '');
          if (prog.error.length > 0) {
            this.streamError = prog.error;
          }
        }
      },
      (err: string) => {
        this.streamRunning = false;
        if (err.length > 0 && (this.progress === null || this.progress.phase !== 'completed')) {
          this.streamError = err;
          AppStore.instance.setPref(`pendingMigration.${this.sessionId}`, '');
        }
      }
    );
  }

  private async cancelActiveMigration(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const migId = this.progress?.migrationId ?? '';
    if (this.migHandle !== null) {
      this.migHandle.close();
      this.migHandle = null;
    }
    this.streamRunning = false;
    AppStore.instance.setPref(`pendingMigration.${this.sessionId}`, '');
    if (eng !== null && migId.length > 0) {
      try {
        await eng.cancelMigration(migId);
      } catch {
        // Best-effort cancel
      }
    }
  }

  build() {
    Column() {
      // Standardized sheet drag grabber
      Row() {
        Row()
          .width(36)
          .height(4)
          .borderRadius(2)
          .backgroundColor(this.palette.border)
      }
      .width('100%')
      .padding({ top: 8, bottom: 2 })
      .justifyContent(FlexAlign.Center)

      // Mathematically centered 48vp sheet header (no hacky trailing spacer!)
      Stack({ alignContent: Alignment.Center }) {
        Text(L('Continue On'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .constraintSize({ maxWidth: '64%' })

        Row() {
          Text(L('Cancel'))
            .fontSize(15)
            .fontColor(this.palette.inkSecondary)
            .padding({ top: 6, bottom: 6, right: 8 })
            .onClick(() => {
              triggerLightHaptic();
              if (this.streamRunning) {
                this.cancelActiveMigration();
              }
              AppStore.instance.closeSheet();
            })

          Blank()
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
      }
      .width('100%')
      .height(48)
      .padding({ left: 16, right: 16 })
      .border({ width: { bottom: 0.5 }, color: this.palette.border })

      if (this.loading) {
        Column() {
          LoadingProgress()
            .width(26)
            .height(26)
            .color(this.palette.inkSecondary)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
      } else if (this.detail === null || this.detail.session === null) {
        Column({ space: 10 }) {
          HermeshSymbol({
            name: 'exclamationmark.circle',
            sizeVp: 28,
            color: this.palette.inkTertiary,
          })
          Text(L('Session Not Found'))
            .fontSize(14)
            .fontColor(this.palette.inkSecondary)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
      } else if (
        this.progress !== null &&
        this.progress.phase === 'needs_decision' &&
        this.progress.decision !== null
      ) {
        this.renderDecisionResolver()
      } else if (this.streamRunning && this.progress !== null) {
        this.renderLiveMigrationProgress()
      } else {
        this.renderMigrationConfigForm()
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }

  @Builder
  renderLiveMigrationProgress() {
    if (this.progress !== null) {
      Column({ space: 16 }) {
        LoadingProgress()
          .width(34)
          .height(34)
          .color(this.palette.brandAccent)

        Text(L('Moving to “%@”', this.targetDisplayName()))
          .fontSize(16)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)

        Text(this.liveProgressSubtitle(this.progress))
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)

        // Clamped 5%..92% visual progress bar while running
        Column({ space: 6 }) {
          Stack({ alignContent: Alignment.Start }) {
            Row()
              .width('100%')
              .height(8)
              .borderRadius(4)
              .backgroundColor(this.palette.surfaceElevated)
            Row()
              .width(`${this.clampedProgressPercent(this.progress)}%`)
              .height(8)
              .borderRadius(4)
              .backgroundColor(this.palette.brandAccent)
          }
          .width('100%')

          if (this.progress.bytesTotal > 0) {
            Text(
              `${formatTransferBytes(this.progress.bytesTransferred)} / ${formatTransferBytes(this.progress.bytesTotal)}`
            )
              .fontFamily('monospace')
              .fontSize(11.5)
              .fontColor(this.palette.inkTertiary)
          }
        }
        .width('85%')

        if (this.progress.phase !== 'finalizing') {
          Button(L('Cancel'))
            .height(38)
            .padding({ left: 24, right: 24 })
            .backgroundColor(this.palette.dangerSoft)
            .fontColor(this.palette.danger)
            .borderRadius(19)
            .onClick(() => {
              this.cancelActiveMigration();
            })
        }
      }
      .width('100%')
      .layoutWeight(1)
      .padding(24)
      .justifyContent(FlexAlign.Center)
    }
  }

  @Builder
  renderDecisionResolver() {
    if (this.progress !== null && this.progress.decision !== null) {
      Scroll() {
        Column({ space: 16 }) {
          if (this.progress.decision.kind === 'disk_full') {
            Column({ space: 14 }) {
              Row() {
                HermeshSymbol({
                  name: 'externaldrive',
                  sizeVp: 22,
                  color: this.palette.indicatorOrange,
                })
              }
              .width(50)
              .height(50)
              .borderRadius(25)
              .justifyContent(FlexAlign.Center)
              .backgroundColor(this.palette.warningSoft)

              Text(
                L(
                  'Not enough space on “%@”',
                  this.progress.decision.diskMachineName.length > 0
                    ? this.progress.decision.diskMachineName
                    : this.targetDisplayName()
                )
              )
                .fontSize(16.5)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
                .textAlign(TextAlign.Center)

              Text(
                L(
                  'About %@ of free space is needed to move this task.',
                  formatTransferBytes(
                    this.progress.decision.diskRequiredBytes > this.progress.decision.diskFreeBytes
                      ? this.progress.decision.diskRequiredBytes - this.progress.decision.diskFreeBytes
                      : this.progress.decision.diskRequiredBytes
                  )
                )
              )
                .fontSize(13.5)
                .lineHeight(20)
                .fontColor(this.palette.inkSecondary)
                .textAlign(TextAlign.Center)

              Button(L('Close'))
                .width('100%')
                .height(46)
                .fontSize(14.5)
                .fontWeight(FontWeight.Bold)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(14)
                .onClick(() => {
                  AppStore.instance.closeSheet();
                })
            }
            .width('100%')
            .padding(22)
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.border })
            .alignItems(HorizontalAlign.Center)
          } else if (this.progress.decision.kind === 'oversize_files') {
            Column({ space: 12 }) {
              Text(
                L(
                  'Skip large files below to stay within the %@ limit for “%@”. Skipped files stay untouched on the original environment.',
                  formatTransferBytes(this.progress.decision.effectiveLimitBytes),
                  this.targetDisplayName()
                )
              )
                .fontSize(13)
                .lineHeight(19)
                .fontColor(this.palette.inkSecondary)

              Text(L('Large Files'))
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4 })

              Column() {
                ForEach(
                  this.progress.decision.oversizeFiles,
                  (f: MigrationOversizeFileDto, idx: number) => {
                    Column() {
                      if (idx > 0) {
                        Divider()
                          .color(this.palette.borderSubtle)
                          .strokeWidth(0.5)
                          .margin({ left: 14 })
                      }
                      Row({ space: 10 }) {
                        Column({ space: 2 }) {
                          Text(f.path)
                            .fontFamily('monospace')
                            .fontSize(12)
                            .fontColor(
                              this.isOversizeExcluded(f.path) ? this.palette.inkTertiary : this.palette.ink
                            )
                            .decoration({
                              type: this.isOversizeExcluded(f.path)
                                ? TextDecorationType.LineThrough
                                : TextDecorationType.None,
                            })
                          Text(formatTransferBytes(f.sizeBytes))
                            .fontFamily('monospace')
                            .fontSize(11)
                            .fontColor(this.palette.inkSecondary)
                        }
                        .layoutWeight(1)
                        .alignItems(HorizontalAlign.Start)

                        Text(this.isOversizeExcluded(f.path) ? L('Keep') : L('Skip'))
                          .fontSize(12)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(this.palette.brandAccent)
                          .padding({ left: 12, right: 12, top: 6, bottom: 6 })
                          .backgroundColor(this.palette.brandAccentSoft)
                          .borderRadius(12)
                      }
                      .width('100%')
                      .padding({ left: 14, right: 14, top: 12, bottom: 12 })
                      .alignItems(VerticalAlign.Center)
                      .onClick(() => {
                        triggerLightHaptic();
                        this.toggleOversizePath(f.path);
                      })
                    }
                  },
                  (f: MigrationOversizeFileDto) => `ovf-${f.path}-${this.isOversizeExcluded(f.path)}`
                )
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(16)
              .border({ width: 0.5, color: this.palette.border })

              Text(
                L(
                  'Remaining to move: %@ (limit %@)',
                  formatTransferBytes(this.computeRemainingBytes(this.progress.decision)),
                  formatTransferBytes(this.progress.decision.effectiveLimitBytes)
                )
              )
                .fontSize(12)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4 })

              Button(
                this.computeRemainingBytes(this.progress.decision) <=
                  this.progress.decision.effectiveLimitBytes
                  ? L(
                      'Move remaining changes (%@)',
                      formatTransferBytes(this.computeRemainingBytes(this.progress.decision))
                    )
                  : L('Skip %lld files and move', this.progress.decision.oversizeFiles.length)
              )
                .width('100%')
                .height(46)
                .fontSize(14.5)
                .fontWeight(FontWeight.Bold)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(14)
                .onClick(() => {
                  this.confirmOversizeMove();
                })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          } else {
            // LARGE_TRANSFER confirmation card
            Column({ space: 14 }) {
              Row() {
                HermeshSymbol({
                  name: 'arrow.left.arrow.right',
                  sizeVp: 22,
                  color: this.palette.brandAccent,
                })
              }
              .width(52)
              .height(52)
              .borderRadius(26)
              .justifyContent(FlexAlign.Center)
              .backgroundColor(this.palette.brandAccentSoft)

              Text(L('Move to “%@”?', this.targetDisplayName()))
                .fontSize(16.5)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
                .textAlign(TextAlign.Center)

              Text(
                L(
                  'About %@ of workspace changes will be transferred. Stay on this screen while it finishes.',
                  formatTransferBytes(this.progress.decision.totalTransferBytes)
                )
              )
                .fontSize(13.5)
                .lineHeight(20)
                .fontColor(this.palette.inkSecondary)
                .textAlign(TextAlign.Center)

              Button(L('Continue'))
                .width('100%')
                .height(46)
                .fontSize(14.5)
                .fontWeight(FontWeight.Bold)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(14)
                .onClick(() => {
                  this.startMigration(true, this.excludedPaths.slice());
                })
            }
            .width('100%')
            .padding(22)
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.border })
            .alignItems(HorizontalAlign.Center)
          }
        }
        .width('100%')
        .padding(16)
      }
      .align(Alignment.Top)
      .width('100%')
      .layoutWeight(1)
    }
  }

  @Builder
  renderMigrationConfigForm() {
    Scroll() {
      Column({ space: 18 }) {
        // Clean Inline Source -> Target Machine Summary Card (no loud blue box!)
        if (this.detail !== null && this.detail.session !== null) {
          Column({ space: 10 }) {
            Text(this.detail.session.title)
              .fontSize(15.5)
              .lineHeight(21)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .width('100%')

            Row({ space: 8 }) {
              Row({ space: 5 }) {
                EnvironmentBadgeView({
                  platform: this.sourceMachinePlatform(),
                  machineName: this.sourceDisplayName(),
                  online: this.isSourceMachineOnline(),
                  sizeVp: 18,
                  tiled: false,
                  showDot: true,
                  isDark: this.palette.isDark,
                })
                Text(this.sourceDisplayName())
                  .fontSize(13.5)
                  .fontColor(this.palette.inkSecondary)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
              .alignItems(VerticalAlign.Center)
              .constraintSize({ maxWidth: '43%' })

              HermeshSymbol({
                name: 'arrow.right',
                sizeVp: 13,
                color: this.palette.inkTertiary,
              })

              Row({ space: 5 }) {
                EnvironmentBadgeView({
                  platform: this.machinePlatformById(this.chosenMachineId),
                  machineName: this.targetDisplayName(),
                  online: this.isTargetMachineOnline(),
                  sizeVp: 18,
                  tiled: false,
                  showDot: true,
                  isDark: this.palette.isDark,
                })
                Text(this.targetDisplayName())
                  .fontSize(13.5)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.ink)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
              .alignItems(VerticalAlign.Center)
              .constraintSize({ maxWidth: '47%' })
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)
          }
          .width('100%')
          .padding(14)
          .backgroundColor(this.palette.surface)
          .borderRadius(16)
          .border({ width: 0.5, color: this.palette.border })
          .alignItems(HorizontalAlign.Start)
        }

        if (this.streamError.length > 0) {
          Column({ space: 4 }) {
            Text(L('Couldn’t move to “%@”', this.targetDisplayName()))
              .fontSize(13)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.danger)
            Text(this.streamError)
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
          }
          .width('100%')
          .padding(12)
          .backgroundColor(this.palette.dangerSoft)
          .borderRadius(12)
          .alignItems(HorizontalAlign.Start)
        }

        // Target Machine Picker
        if (this.detail !== null && this.detail.migrationTargets.length > 0) {
          Column({ space: 7 }) {
            Text(L('Environment'))
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4 })

            Column() {
              ForEach(
                this.detail.migrationTargets,
                (tgt: MigrationTargetOptionDto, idx: number) => {
                  Column() {
                    if (idx > 0) {
                      Divider()
                        .color(this.palette.borderSubtle)
                        .strokeWidth(0.5)
                        .margin({ left: 44 })
                    }
                    Row({ space: 10 }) {
                      EnvironmentBadgeView({
                        platform: this.machinePlatformById(tgt.machineId),
                        machineName: tgt.machineName,
                        online: tgt.online || tgt.local,
                        sizeVp: 20,
                        tiled: false,
                        showDot: true,
                        isDark: this.palette.isDark,
                      })

                      Column({ space: 2 }) {
                        Text(tgt.machineName)
                          .fontSize(14)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(tgt.level === 'blocked' ? this.palette.inkTertiary : this.palette.ink)
                        if (tgt.blockReason.length > 0) {
                          Text(tgt.blockReason)
                            .fontSize(11.5)
                            .fontColor(this.palette.inkTertiary)
                        }
                      }
                      .layoutWeight(1)
                      .alignItems(HorizontalAlign.Start)

                      if (this.chosenMachineId === tgt.machineId) {
                        HermeshSymbol({
                          name: 'checkmark',
                          sizeVp: 15,
                          color: this.palette.brandAccent,
                        })
                      }
                    }
                    .width('100%')
                    .padding({ left: 14, right: 14, top: 12, bottom: 12 })
                    .alignItems(VerticalAlign.Center)
                    .onClick(() => {
                      if (tgt.level !== 'blocked') {
                        triggerLightHaptic();
                        this.chosenMachineId = tgt.machineId;
                        this.syncFallbackForTarget();
                      }
                    })
                  }
                },
                (tgt: MigrationTargetOptionDto) =>
                  `mtgt-${tgt.machineId}-${this.chosenMachineId === tgt.machineId}`
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.border })

            Text(
              L(
                'Conversation history and workspace changes move to “%@”, and the original session is archived.',
                this.targetDisplayName()
              )
            )
              .fontSize(11.5)
              .lineHeight(17)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4, right: 4 })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }

        // Running Policy & Fallback Agent Pickers
        this.renderTargetSpecificPickers()

        // Optional Follow-up Prompt (Auto-growing TextArea minHeight: 42, maxHeight: 104)
        Column({ space: 7 }) {
          Text(L('Next Instruction (Optional)'))
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4 })

          TextArea({
            text: this.queuedPrompt,
            placeholder: L('Send a message once ready on %@…', this.targetDisplayName()),
          })
            .width('100%')
            .constraintSize({ minHeight: 42, maxHeight: 104 })
            .fontSize(14)
            .lineHeight(20)
            .fontColor(this.palette.ink)
            .placeholderColor(this.palette.inkTertiary)
            .backgroundColor(this.palette.surface)
            .padding({ left: 14, right: 14, top: 10, bottom: 10 })
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.border })
            .onChange((v: string) => {
              this.queuedPrompt = v;
            })
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)

        // Start Migration Button
        Button(L('Continue on “%@”', this.targetDisplayName()))
          .width('100%')
          .height(48)
          .fontSize(15)
          .fontWeight(FontWeight.Bold)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(14)
          .enabled(
            this.selectedTarget() !== null &&
              this.selectedTarget()?.level !== 'blocked' &&
              !(this.selectedTarget()?.needsAgentSwitch === true && this.chosenProviderId.length === 0)
          )
          .onClick(() => {
            triggerLightHaptic();
            this.startMigration(false, []);
          })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 14, bottom: 28 })
    }
    .align(Alignment.Top)
    .width('100%')
    .layoutWeight(1)
  }

  @Builder
  renderTargetSpecificPickers() {
    if (this.selectedTarget() !== null) {
      // Running policy
      if (
        this.selectedTarget()?.isRunning === true ||
        this.selectedTarget()?.isWaitingInput === true
      ) {
        Column({ space: 7 }) {
          Text(L('When to Move'))
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4 })

          Column() {
            this.renderRunningPolicyRow(
              'WAIT_TURN_END',
              L('Wait for current reply to finish'),
              L('Moves automatically as soon as this reply settles.')
            )
            Divider()
              .color(this.palette.borderSubtle)
              .strokeWidth(0.5)
              .margin({ left: 14 })
            this.renderRunningPolicyRow(
              'INTERRUPT_NOW',
              L('Stop now and move'),
              L('Stops the current reply right away and moves saved progress.')
            )
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(16)
          .border({ width: 0.5, color: this.palette.border })
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
      }

      // Fallback Coding Agent & Model Picker
      if (
        this.selectedTarget()?.needsAgentSwitch === true &&
        (this.selectedTarget()?.fallbackAgents.length ?? 0) > 0
      ) {
        Column({ space: 8 }) {
          Text(L('Agent'))
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4 })

          Column() {
            ForEach(
              this.selectedTarget()?.fallbackAgents ?? [],
              (ag: string, idx: number) => {
                Column() {
                  if (idx > 0) {
                    Divider()
                      .color(this.palette.borderSubtle)
                      .strokeWidth(0.5)
                      .margin({ left: 44 })
                  }
                  Row({ space: 10 }) {
                    AgentLogoView({
                      agentId: ag,
                      sizeVp: 20,
                      isDark: this.palette.isDark,
                    })
                    Text(codingAgentTitle(ag))
                      .fontSize(14)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.ink)
                      .layoutWeight(1)
                    if (this.chosenProviderId === ag) {
                      HermeshSymbol({
                        name: 'checkmark',
                        sizeVp: 15,
                        color: this.palette.brandAccent,
                      })
                    }
                  }
                  .width('100%')
                  .padding({ left: 14, right: 14, top: 12, bottom: 12 })
                  .alignItems(VerticalAlign.Center)
                  .onClick(() => {
                    triggerLightHaptic();
                    this.chosenProviderId = ag;
                    this.chosenModelSlug = '';
                  })
                }
              },
              (ag: string) => `fag-${ag}-${this.chosenProviderId === ag}`
            )
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(16)
          .border({ width: 0.5, color: this.palette.border })

          Text(
            L(
              '%@ isn’t available on “%@”. Choose an agent to continue with.',
              this.detail?.session?.agentTitle ?? L('Agent'),
              this.targetDisplayName()
            )
          )
            .fontSize(11.5)
            .lineHeight(17)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4, right: 4 })

          if (this.targetProviderModels().length > 0) {
            Text(L('Model'))
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4, top: 2 })

            Scroll() {
              Row({ space: 2 }) {
                ForEach(
                  this.targetProviderModels(),
                  (m: ComposerModelDto) => {
                    Text(m.shortName.length > 0 ? m.shortName : m.name)
                      .fontSize(12)
                      .fontWeight(
                        this.chosenModelSlug === m.slug ? FontWeight.Medium : FontWeight.Regular
                      )
                      .fontColor(
                        this.chosenModelSlug === m.slug ? this.palette.ink : this.palette.inkSecondary
                      )
                      .padding({ left: 11, right: 11, top: 6, bottom: 6 })
                      .backgroundColor(
                        this.chosenModelSlug === m.slug ? this.palette.surface : 'transparent'
                      )
                      .borderRadius(7)
                      .shadow(
                        this.chosenModelSlug === m.slug
                          ? {
                              radius: 4,
                              color: this.palette.isDark ? '#33000000' : '#14000000',
                              offsetX: 0,
                              offsetY: 1,
                            }
                          : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
                      )
                      .onClick(() => {
                        triggerLightHaptic();
                        this.chosenModelSlug = m.slug;
                      })
                  },
                  (m: ComposerModelDto) => `tmod-${m.slug}-${this.chosenModelSlug === m.slug}`
                )
              }
              .padding(3)
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(10)
            }
            .scrollable(ScrollDirection.Horizontal)
            .scrollBar(BarState.Off)
            .width('100%')
          }
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
      }
    }
  }

  @Builder
  renderRunningPolicyRow(policyId: string, title: string, subtitle: string) {
    Row({ space: 10 }) {
      Column({ space: 2 }) {
        Text(title)
          .fontSize(14)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
        Text(subtitle)
          .fontSize(11.5)
          .fontColor(this.palette.inkSecondary)
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      if (this.runningPolicy === policyId) {
        HermeshSymbol({
          name: 'checkmark',
          sizeVp: 15,
          color: this.palette.brandAccent,
        })
      }
    }
    .width('100%')
    .padding({ left: 14, right: 14, top: 12, bottom: 12 })
    .alignItems(VerticalAlign.Center)
    .onClick(() => {
      triggerLightHaptic();
      this.runningPolicy = policyId;
    })
  }
}

// ============================================================================
// 4. SessionShareSheetView
// ============================================================================

@Component
export struct SessionShareSheetView {
  @Prop sessionId: string = '';
  @Prop machineId: string = '';
  @Prop whoOnly: boolean = false;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State detail: RichSessionDetailDto | null = null;
  @State forceManageMode: boolean = false;
  @State inviteRole: string = 'observer';
  @State emailInput: string = '';
  @State createdInviteUrl: string = '';
  @State showInviteQr: boolean = false;
  @State inviteQrPixelMap: image.PixelMap | null = null;
  @State nicknamePromptOpen: boolean = false;
  @State nicknameThenEmail: boolean = false;
  @State nicknameDraft: string = '';
  @State expandedShareId: string = '';
  @State revokingShareId: string = '';
  @State busy: boolean = false;
  @State errorText: string = '';
  @State confirmLeaveOpen: boolean = false;

  private readonly inviteValidityDays: number = 7;
  private subHandle: StreamHandle | null = null;
  private unmounted: boolean = false;

  aboutToAppear(): void {
    this.unmounted = false;
    this.forceManageMode = false;
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.sessionId.length === 0) return;
    const mid = resolveMachineForSession(this.machineId, this.sessionId);
    this.subHandle = eng.subscribeRichSessionDetail(mid, this.sessionId, (d: RichSessionDetailDto) => {
      this.detail = d;
    });
  }

  aboutToDisappear(): void {
    this.unmounted = true;
    if (this.subHandle !== null) {
      this.subHandle.close();
      this.subHandle = null;
    }
  }

  private isWhoOnlyMode(): boolean {
    if (this.detail !== null && this.detail.shareInfo.isSharedWithMe) {
      return true;
    }
    return this.whoOnly && !this.forceManageMode;
  }

  private isOfficialOnlyRequired(): boolean {
    if (this.detail === null) return false;
    if (this.detail.shareInfo.isSharedWithMe) return false;
    return AppStore.instance.world.status.selfHosted && !this.detail.shareInfo.available;
  }

  private effectiveMachineId(): string {
    if (this.detail !== null && this.detail.session !== null && this.detail.session.machineId.length > 0) {
      return this.detail.session.machineId;
    }
    return resolveMachineForSession(this.machineId, this.sessionId);
  }

  private sourceMachineDisplayName(): string {
    if (this.detail !== null && this.detail.session !== null && this.detail.session.machineName.length > 0) {
      return this.detail.session.machineName;
    }
    const mid = this.effectiveMachineId();
    const machines = AppStore.instance.world.machines;
    for (let i = 0; i < machines.length; i++) {
      if (machines[i].machineId === mid && machines[i].name.length > 0) {
        return machines[i].name;
      }
    }
    return mid;
  }

  private sessionPermissionModeLabel(): string {
    const saved = readSavedSessionConfig(this.sessionId);
    if (saved !== null && saved.runtimeMode.length > 0) {
      return runtimeModeDisplayTitle(saved.runtimeMode);
    }
    const pid = this.detail?.session?.projectId ?? '';
    const remembered = readRememberedProjectChoice(this.effectiveMachineId(), pid);
    if (remembered !== null && remembered.runtimeMode.length > 0) {
      return runtimeModeDisplayTitle(remembered.runtimeMode);
    }
    return runtimeModeDisplayTitle('auto');
  }

  private ownerDisplayName(): string {
    const d = this.detail;
    if (d !== null && d.shareInfo.isSharedWithMe) {
      return d.shareInfo.sharedByName.length > 0 ? d.shareInfo.sharedByName : L('Owner');
    }
    const acc = d?.shareInfo.accountName ?? AppStore.instance.world.accountName;
    if (acc.trim().length > 0) {
      return acc.trim();
    }
    const email = d?.shareInfo.accountEmail ?? AppStore.instance.world.accountEmail;
    if (email.trim().length > 0) {
      return email.trim();
    }
    return L('You');
  }

  private onlineFacesCount(): number {
    if (this.detail === null) return 0;
    let count = this.detail.shareInfo.ownerOnline ? 1 : 0;
    for (let i = 0; i < this.detail.presence.length; i++) {
      if (this.detail.presence[i].online) {
        count += 1;
      }
    }
    return count;
  }

  private viewerSeenStatusText(v: SessionViewerPresenceDto): string {
    if (v.online) {
      return L('Online');
    }
    if (v.lastSeenSec > 0) {
      return L('Viewed %@', formatRelativeSeenTime(v.lastSeenSec));
    }
    return L('Hasn’t opened it yet');
  }

  private shareEntrySeenStatusText(sh: SessionShareEntryDto): string {
    if (sh.online) {
      return L('Online');
    }
    if (this.detail !== null) {
      for (let i = 0; i < this.detail.presence.length; i++) {
        const pv = this.detail.presence[i];
        if (
          (pv.shareId.length > 0 && pv.shareId === sh.shareId) ||
          (pv.ownerId.length > 0 && pv.ownerId === sh.ownerId)
        ) {
          if (pv.online) {
            return L('Online');
          }
          if (pv.lastSeenSec > 0) {
            return L('Viewed %@', formatRelativeSeenTime(pv.lastSeenSec));
          }
        }
      }
    }
    return L('Hasn’t opened it yet');
  }

  private needsFirstUseNickname(): boolean {
    const currentNick = this.detail?.shareInfo.accountName ?? AppStore.instance.world.accountName;
    const shown = AppStore.instance.getBoolPref('share.nickShown', false);
    return currentNick.trim().length === 0 || !shown;
  }

  private requestInviteAction(byEmail: boolean): void {
    if (this.needsFirstUseNickname()) {
      this.nicknameThenEmail = byEmail;
      this.nicknameDraft = this.detail?.shareInfo.accountName ?? AppStore.instance.world.accountName;
      this.nicknamePromptOpen = true;
      return;
    }
    if (byEmail) {
      this.sendEmailInviteNow();
    } else {
      this.createInviteLinkNow();
    }
  }

  private async confirmNicknameAndContinue(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const clean = this.nicknameDraft.trim();
    if (eng === null || clean.length === 0 || this.busy) return;
    this.busy = true;
    this.errorText = '';
    try {
      await eng.setOwnerAccountName(clean);
      AppStore.instance.setBoolPref('share.nickShown', true);
      this.nicknamePromptOpen = false;
      this.busy = false;
      if (this.nicknameThenEmail) {
        await this.sendEmailInviteNow();
      } else {
        await this.createInviteLinkNow();
      }
    } catch (err) {
      this.busy = false;
      this.errorText = err instanceof Error ? err.message : String(err);
    }
  }

  private async createInviteLinkNow(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.busy = true;
    this.errorText = '';
    triggerLightHaptic();
    try {
      const link = await eng.createCollaboratorInviteLink(
        this.effectiveMachineId(),
        this.sessionId,
        this.inviteRole
      );
      this.createdInviteUrl = link;
      this.showInviteQr = false;
      this.inviteQrPixelMap = null;
      copyTextToClipboard(link);
      AppStore.instance.showToast(L('Copied'));
      const pm = await AppStore.instance.generateQrPixelMap(link, 440);
      if (!this.unmounted && this.createdInviteUrl === link) {
        this.inviteQrPixelMap = pm;
      }
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private async sendEmailInviteNow(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const email = this.emailInput.trim().toLowerCase();
    if (eng === null || !looksLikeValidEmail(email) || this.busy) return;
    this.busy = true;
    this.errorText = '';
    triggerLightHaptic();
    try {
      const freshlySent = await eng.inviteCollaboratorByEmail(
        this.effectiveMachineId(),
        this.sessionId,
        email,
        this.inviteRole
      );
      this.emailInput = '';
      AppStore.instance.showToast(
        freshlySent
          ? L('Invite sent to %@', email)
          : L("%@ was already invited and hasn't accepted yet", email)
      );
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private async answerJoinRequest(req: SessionShareJoinRequestDto, approve: boolean): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.busy = true;
    this.errorText = '';
    triggerLightHaptic();
    try {
      await eng.decideShareRequest(req.offerId, approve);
      AppStore.instance.showToast(
        approve ? L('Shared with %@', req.name) : L('Declined %@’s request', req.name)
      );
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private async withdrawEmailInvite(inv: SessionEmailInviteDto): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.busy = true;
    try {
      await eng.decideShareRequest(inv.offerId, false);
      AppStore.instance.showToast(L('Withdrew the invite to %@', inv.email));
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private async setCollaboratorRoleById(
    shareId: string,
    personName: string,
    currentRole: string,
    nextRole: string
  ): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy || currentRole === nextRole) return;
    this.busy = true;
    triggerLightHaptic();
    try {
      await eng.changeCollaboratorRole(shareId, nextRole);
      this.expandedShareId = '';
      AppStore.instance.showToast(L('%@ is now %@', personName, shareRoleDisplayName(nextRole)));
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private async revokeShare(entry: SessionShareEntryDto): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.busy = true;
    triggerLightHaptic();
    try {
      await eng.revokeCollaboratorShare(entry.shareId);
      this.revokingShareId = '';
      this.expandedShareId = '';
      AppStore.instance.showToast(L('Stopped sharing with %@', entry.name));
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private resolveMyShareId(): string {
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      const ov = eng.getSharingOverview();
      for (let i = 0; i < ov.sharedWithMe.length; i++) {
        if (ov.sharedWithMe[i].sessionId === this.sessionId) {
          return ov.sharedWithMe[i].shareId;
        }
      }
    }
    if (this.detail !== null) {
      const myOwnerId = AppStore.instance.world.status.ownerId;
      for (let i = 0; i < this.detail.presence.length; i++) {
        if (this.detail.presence[i].ownerId === myOwnerId && this.detail.presence[i].shareId.length > 0) {
          return this.detail.presence[i].shareId;
        }
      }
    }
    return '';
  }

  private async leaveSharedSessionNow(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const shareId = this.resolveMyShareId();
    if (eng === null || shareId.length === 0 || this.busy) return;
    this.busy = true;
    triggerLightHaptic();
    try {
      await eng.leaveSharedSession(shareId);
      this.confirmLeaveOpen = false;
      AppStore.instance.closeSheet();
      if (AppStore.instance.selectedSessionId === this.sessionId) {
        AppStore.instance.closeSession();
      }
      AppStore.instance.showToast(L('Removed the share'));
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private selectInviteRole(nextRole: string): void {
    if (this.inviteRole !== nextRole) {
      triggerLightHaptic();
      this.inviteRole = nextRole;
      this.createdInviteUrl = '';
      this.showInviteQr = false;
      this.inviteQrPixelMap = null;
    }
  }

  private copyCurrentInviteLink(): void {
    if (this.createdInviteUrl.length === 0) return;
    copyTextToClipboard(this.createdInviteUrl);
    triggerLightHaptic();
    AppStore.instance.showToast(L('Copied'));
  }

  private clearCurrentInviteLink(): void {
    triggerLightHaptic();
    this.createdInviteUrl = '';
    this.showInviteQr = false;
    this.inviteQrPixelMap = null;
  }

  private toggleExpandedCollaborator(shareId: string): void {
    triggerLightHaptic();
    if (this.revokingShareId === shareId) {
      this.revokingShareId = '';
      this.expandedShareId = '';
      return;
    }
    this.revokingShareId = '';
    this.expandedShareId = this.expandedShareId === shareId ? '' : shareId;
  }

  build() {
    Column() {
      // Standardized sheet drag grabber
      Row() {
        Row()
          .width(36)
          .height(4)
          .borderRadius(2)
          .backgroundColor(this.palette.border)
      }
      .width('100%')
      .padding({ top: 8, bottom: 2 })
      .justifyContent(FlexAlign.Center)

      // Mathematically centered 48vp sheet header
      Stack({ alignContent: Alignment.Center }) {
        Text(this.isWhoOnlyMode() ? L('Who’s Here') : L('Invite to Collaborate'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .constraintSize({ maxWidth: '62%' })

        Row() {
          Row() {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: this.palette.inkSecondary,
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

          Text(L('Done'))
            .fontSize(15)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .padding({ top: 6, bottom: 6, left: 8 })
            .onClick(() => {
              triggerLightHaptic();
              AppStore.instance.closeSheet();
            })
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
      }
      .width('100%')
      .height(48)
      .padding({ left: 16, right: 16 })
      .border({ width: { bottom: 0.5 }, color: this.palette.border })

      if (this.detail === null) {
        Column() {
          LoadingProgress()
            .width(26)
            .height(26)
            .color(this.palette.inkSecondary)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
      } else if (this.isOfficialOnlyRequired()) {
        OfficialOnlyNoticeView({
          isPublish: false,
          palette: this.palette,
        })
      } else if (this.isWhoOnlyMode()) {
        this.renderWhoOnlyAndCollaboratorView()
      } else {
        this.renderOwnerSharePanel()
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }

  @Builder
  renderWhoOnlyAndCollaboratorView() {
    if (this.detail !== null) {
      Scroll() {
        Column({ space: 14 }) {
          Row({ space: 8 }) {
            Text(L('The people who can see this session, and who has it open now.'))
              .fontSize(12.5)
              .fontColor(this.palette.inkSecondary)
              .layoutWeight(1)
            Text(
              this.onlineFacesCount() === 0
                ? L('Nobody online')
                : L('%lld online', this.onlineFacesCount())
            )
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(
                this.onlineFacesCount() > 0 ? this.palette.success : this.palette.inkTertiary
              )
          }
          .width('100%')
          .padding({ left: 4, right: 4 })

          Column() {
            // Owner row (clean 56vp height)
            Row({ space: 10 }) {
              SheetPersonAvatar({
                name: this.ownerDisplayName(),
                avatarUrl: this.detail.shareInfo.isSharedWithMe
                  ? ''
                  : AppStore.instance.world.status.accountAvatarUrl,
                seed: this.detail.shareInfo.isSharedWithMe
                  ? this.detail.shareInfo.sharedByName
                  : AppStore.instance.world.status.ownerId,
                sizeVp: 34,
                showOnlineDot: true,
                online: this.detail.shareInfo.ownerOnline,
                fadeWhenOffline: true,
                dotBorderColor: this.palette.surface,
                palette: this.palette,
              })

              Column({ space: 2 }) {
                Text(
                  this.detail.shareInfo.isSharedWithMe
                    ? this.ownerDisplayName()
                    : L('%@ (you)', this.ownerDisplayName())
                )
                  .fontSize(14)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                if (this.detail.shareInfo.ownerOnline) {
                  Text(L('Online'))
                    .fontSize(12)
                    .fontColor(this.palette.success)
                }
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Text(L('Owner'))
                .fontSize(12.5)
                .fontColor(this.palette.inkSecondary)
            }
            .width('100%')
            .constraintSize({ minHeight: 56 })
            .padding({ left: 14, right: 14, top: 8, bottom: 8 })
            .alignItems(VerticalAlign.Center)

            ForEach(
              this.detail.presence,
              (v: SessionViewerPresenceDto) => {
                Column() {
                  Divider()
                    .color(this.palette.borderSubtle)
                    .strokeWidth(0.5)
                    .margin({ left: 58 })
                  Row({ space: 10 }) {
                    SheetPersonAvatar({
                      name: v.name,
                      avatarUrl: v.avatarUrl,
                      seed: v.ownerId,
                      sizeVp: 34,
                      showOnlineDot: true,
                      online: v.online,
                      fadeWhenOffline: true,
                      dotBorderColor: this.palette.surface,
                      palette: this.palette,
                    })

                    Column({ space: 2 }) {
                      Text(v.name)
                        .fontSize(14)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.palette.ink)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                      Text(this.viewerSeenStatusText(v))
                        .fontSize(12)
                        .fontColor(v.online ? this.palette.success : this.palette.inkSecondary)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                    }
                    .layoutWeight(1)
                    .alignItems(HorizontalAlign.Start)

                    Text(shareRoleDisplayName(v.role))
                      .fontSize(12.5)
                      .fontColor(this.palette.inkSecondary)
                      .maxLines(2)
                      .textAlign(TextAlign.End)
                      .constraintSize({ maxWidth: 136 })
                  }
                  .width('100%')
                  .constraintSize({ minHeight: 56 })
                  .padding({ left: 14, right: 14, top: 8, bottom: 8 })
                  .alignItems(VerticalAlign.Center)
                }
              },
              (v: SessionViewerPresenceDto) =>
                `wpres-${v.ownerId}-${v.online}-${v.lastSeenSec}-${v.role}-${v.avatarUrl}`
            )
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(16)
          .border({ width: 0.5, color: this.palette.border })

          // Owner shortcut to switch from Who's Here -> full Invite & Manage People view
          if (!this.detail.shareInfo.isSharedWithMe) {
            Row({ space: 8 }) {
              Text(L('Manage People'))
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.brandAccent)
                .layoutWeight(1)
              if (this.detail.shareInfo.requests.length > 0) {
                Text(L('%lld to confirm', this.detail.shareInfo.requests.length))
                  .fontSize(12.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.indicatorOrange)
              }
              HermeshSymbol({
                name: 'chevron.right',
                sizeVp: 13,
                color: this.palette.inkTertiary,
              })
            }
            .width('100%')
            .height(48)
            .padding({ left: 14, right: 14 })
            .alignItems(VerticalAlign.Center)
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.border })
            .onClick(() => {
              triggerLightHaptic();
              this.forceManageMode = true;
            })
          }

          Text(L('Everyone on this list sees the same session.'))
            .fontSize(11.5)
            .fontColor(this.palette.inkTertiary)
            .padding({ left: 4 })

          if (this.detail.shareInfo.isSharedWithMe) {
            if (this.confirmLeaveOpen) {
              Column({ space: 10 }) {
                Text(L('Remove this share?'))
                  .fontSize(14.5)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.danger)
                Row({ space: 8 }) {
                  Button(L('Cancel'))
                    .layoutWeight(1)
                    .height(38)
                    .fontSize(13.5)
                    .fontWeight(FontWeight.Medium)
                    .backgroundColor(this.palette.surface)
                    .fontColor(this.palette.ink)
                    .borderRadius(10)
                    .onClick(() => {
                      this.confirmLeaveOpen = false;
                    })
                  Button(L('Remove'))
                    .layoutWeight(1)
                    .height(38)
                    .fontSize(13.5)
                    .fontWeight(FontWeight.Medium)
                    .backgroundColor(this.palette.danger)
                    .fontColor('#FFFFFF')
                    .borderRadius(10)
                    .enabled(!this.busy)
                    .onClick(() => {
                      this.leaveSharedSessionNow();
                    })
                }
                .width('100%')
              }
              .width('100%')
              .padding(14)
              .backgroundColor(this.palette.dangerSoft)
              .borderRadius(16)
            } else {
              Button(L('Remove This Share…'))
                .width('100%')
                .height(46)
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.surface)
                .fontColor(this.palette.danger)
                .borderRadius(14)
                .border({ width: 0.5, color: this.palette.border })
                .onClick(() => {
                  this.confirmLeaveOpen = true;
                })
            }
          }
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 14, bottom: 28 })
        .alignItems(HorizontalAlign.Start)
      }
      .align(Alignment.Top)
      .width('100%')
      .layoutWeight(1)
    }
  }

  @Builder
  renderRoleExplanationCaption() {
    Column() {
      if (this.inviteRole === 'collaborator_direct') {
        Text() {
          ForEach(
            splitBoldMarkdownSegments(
              L(
                '**Messages run at once**, with your model account and credentials. Permission mode: %@.',
                this.sessionPermissionModeLabel()
              )
            ),
            (seg: BoldTextSegment, idx: number) => {
              Span(seg.text)
                .fontSize(12)
                .fontWeight(seg.bold ? FontWeight.Bold : FontWeight.Regular)
                .fontColor(seg.bold ? this.palette.indicatorOrange : this.palette.inkSecondary)
            },
            (seg: BoldTextSegment, idx: number) => `rseg-${idx}-${seg.bold}-${seg.text}`
          )
        }
        .lineHeight(17)
        .width('100%')
      } else if (this.inviteRole === 'collaborator') {
        Text(
          L(
            'Messages run after you confirm them, with your model account and this environment’s credentials.'
          )
        )
          .fontSize(12)
          .lineHeight(17)
          .fontColor(this.palette.inkSecondary)
      } else {
        Text(L('Can see the conversation and code changes, but can’t send messages.'))
          .fontSize(12)
          .lineHeight(17)
          .fontColor(this.palette.inkSecondary)
      }
    }
    .width('100%')
    .constraintSize({ minHeight: 34 })
    .alignItems(HorizontalAlign.Start)
    .padding({ left: 2, right: 2 })
  }

  @Builder
  renderOwnerSharePanel() {
    if (this.detail !== null) {
      Scroll() {
        Column({ space: 18 }) {
          if (this.detail.shareInfo.machineOutdated) {
            Column({ space: 6 }) {
              Text(
                L(
                  'Hermesh on “%@” is too old to be observed. Update it to share this session.',
                  this.sourceMachineDisplayName()
                )
              )
                .fontSize(13.5)
                .lineHeight(19)
                .fontColor(this.palette.ink)
            }
            .width('100%')
            .padding(14)
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.border })
            .alignItems(HorizontalAlign.Start)
          } else {
            // Neutral Concentric Segmented Controls for "Invite as" Role Picker + minHeight: 34 caption
            Column({ space: 8 }) {
              Text(L('Invite as'))
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4 })

              Row({ space: 2 }) {
                this.renderPrimaryRoleSegment(false, L('Observer'))
                this.renderPrimaryRoleSegment(true, L('Collaborator'))
              }
              .width('100%')
              .padding(3)
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(10)

              if (this.inviteRole !== 'observer') {
                Row({ space: 2 }) {
                  this.renderSubRoleSegment('collaborator', L('I Confirm'))
                  this.renderSubRoleSegment('collaborator_direct', L('Send Directly'))
                }
                .width('100%')
                .padding(3)
                .backgroundColor(this.palette.surfaceElevated)
                .borderRadius(10)
              }

              this.renderRoleExplanationCaption()
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)

            // First-use Nickname Prompt
            if (this.nicknamePromptOpen) {
              Column({ space: 10 }) {
                TextInput({ text: this.nicknameDraft, placeholder: L('Nickname') })
                  .width('100%')
                  .height(40)
                  .fontSize(14)
                  .fontColor(this.palette.ink)
                  .placeholderColor(this.palette.inkTertiary)
                  .backgroundColor(this.palette.surfaceElevated)
                  .borderRadius(10)
                  .onChange((v: string) => {
                    this.nicknameDraft = v.slice(0, 32);
                    this.errorText = '';
                  })

                Text(
                  this.nicknameThenEmail
                    ? L('They’ll see your nickname, and the email shows your address.')
                    : L('They’ll see your nickname.')
                )
                  .fontSize(12)
                  .fontColor(this.palette.inkSecondary)

                Row({ space: 8 }) {
                  Button(L('Cancel'))
                    .layoutWeight(1)
                    .height(36)
                    .fontSize(13)
                    .fontWeight(FontWeight.Medium)
                    .backgroundColor(this.palette.surfaceElevated)
                    .fontColor(this.palette.ink)
                    .borderRadius(10)
                    .onClick(() => {
                      this.nicknamePromptOpen = false;
                    })
                  Button(L('Continue'))
                    .layoutWeight(1)
                    .height(36)
                    .fontSize(13)
                    .fontWeight(FontWeight.Medium)
                    .backgroundColor(this.palette.brandAccent)
                    .fontColor('#FFFFFF')
                    .borderRadius(10)
                    .enabled(this.nicknameDraft.trim().length > 0 && !this.busy)
                    .onClick(() => {
                      this.confirmNicknameAndContinue();
                    })
                }
                .width('100%')
              }
              .width('100%')
              .padding(14)
              .backgroundColor(this.palette.surface)
              .borderRadius(16)
              .border({ width: 0.5, color: this.palette.border })
              .alignItems(HorizontalAlign.Start)
            }

            // Email Invite
            if (this.detail.shareInfo.byEmail) {
              Row({ space: 8 }) {
                TextInput({ text: this.emailInput, placeholder: L('Their email address') })
                  .layoutWeight(1)
                  .height(42)
                  .fontSize(14)
                  .fontColor(this.palette.ink)
                  .placeholderColor(this.palette.inkTertiary)
                  .backgroundColor(this.palette.surface)
                  .borderRadius(12)
                  .border({ width: 0.5, color: this.palette.border })
                  .onChange((v: string) => {
                    this.emailInput = v;
                    this.errorText = '';
                  })
                  .onSubmit(() => {
                    if (!this.busy && looksLikeValidEmail(this.emailInput)) {
                      this.requestInviteAction(true);
                    }
                  })
                Button(L('Send invite'))
                  .height(42)
                  .padding({ left: 14, right: 14 })
                  .fontSize(13)
                  .fontWeight(FontWeight.Medium)
                  .backgroundColor(this.palette.brandAccent)
                  .fontColor('#FFFFFF')
                  .borderRadius(12)
                  .enabled(!this.busy && looksLikeValidEmail(this.emailInput))
                  .onClick(() => {
                    this.requestInviteAction(true);
                  })
              }
              .width('100%')
            }

            // Invite Link Creation / Copied Row with 32x32 Circular Vector Buttons ('doc.on.doc', 'qrcode', 'trash')
            Column({ space: 8 }) {
              if (this.createdInviteUrl.length > 0) {
                Column({ space: 12 }) {
                  Row({ space: 8 }) {
                    Column({ space: 2 }) {
                      Row({ space: 5 }) {
                        HermeshSymbol({
                          name: 'checkmark.circle.fill',
                          sizeVp: 14,
                          color: this.palette.success,
                        })
                        Text(L('Invite Link Copied'))
                          .fontSize(13.5)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(this.palette.ink)
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                      }
                      .alignItems(VerticalAlign.Center)

                      Text(stripHttpScheme(this.createdInviteUrl))
                        .fontFamily('monospace')
                        .fontSize(12)
                        .fontColor(this.palette.brandAccent)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                        .ellipsisMode(EllipsisMode.CENTER)
                        .wordBreak(WordBreak.BREAK_ALL)
                        .width('100%')
                    }
                    .layoutWeight(1)
                    .alignItems(HorizontalAlign.Start)
                    .onClick(() => {
                      this.copyCurrentInviteLink();
                    })

                    // 32x32 Copy button ('doc.on.doc')
                    Row() {
                      HermeshSymbol({
                        name: 'doc.on.doc',
                        sizeVp: 15,
                        color: this.palette.ink,
                      })
                    }
                    .width(32)
                    .height(32)
                    .borderRadius(16)
                    .backgroundColor(this.palette.surfaceElevated)
                    .justifyContent(FlexAlign.Center)
                    .accessibilityDescription(L('Copy Link'))
                    .onClick(() => {
                      this.copyCurrentInviteLink();
                    })

                    // 32x32 QR Code toggle button ('qrcode')
                    Row() {
                      HermeshSymbol({
                        name: 'qrcode',
                        sizeVp: 15,
                        color: this.showInviteQr ? this.palette.brandAccent : this.palette.ink,
                      })
                    }
                    .width(32)
                    .height(32)
                    .borderRadius(16)
                    .backgroundColor(
                      this.showInviteQr ? this.palette.brandAccentSoft : this.palette.surfaceElevated
                    )
                    .justifyContent(FlexAlign.Center)
                    .accessibilityDescription(
                      this.showInviteQr ? L('Hide QR Code') : L('QR Code')
                    )
                    .onClick(() => {
                      triggerLightHaptic();
                      this.showInviteQr = !this.showInviteQr;
                    })

                    // 32x32 Clear invite link button ('trash')
                    Row() {
                      HermeshSymbol({
                        name: 'trash',
                        sizeVp: 15,
                        color: this.palette.inkSecondary,
                      })
                    }
                    .width(32)
                    .height(32)
                    .borderRadius(16)
                    .backgroundColor(this.palette.surfaceElevated)
                    .justifyContent(FlexAlign.Center)
                    .onClick(() => {
                      this.clearCurrentInviteLink();
                    })
                  }
                  .width('100%')
                  .alignItems(VerticalAlign.Center)

                  if (this.showInviteQr && this.inviteQrPixelMap !== null) {
                    Column() {
                      Image(this.inviteQrPixelMap)
                        .width(184)
                        .height(184)
                        .objectFit(ImageFit.Contain)
                    }
                    .padding(12)
                    .backgroundColor('#FFFFFF')
                    .borderRadius(14)
                    .border({ width: 0.5, color: this.palette.borderSubtle })
                  }
                }
                .width('100%')
                .padding({ left: 14, right: 10, top: 11, bottom: 11 })
                .backgroundColor(this.palette.surface)
                .borderRadius(16)
                .border({ width: 0.5, color: this.palette.border })
                .alignItems(HorizontalAlign.Center)
              } else {
                Row({ space: 8 }) {
                  HermeshSymbol({
                    name: 'link',
                    sizeVp: 16,
                    color: '#FFFFFF',
                  })
                  Text(L('Copy Invite Link'))
                    .fontSize(14.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor('#FFFFFF')
                }
                .width('100%')
                .height(46)
                .justifyContent(FlexAlign.Center)
                .alignItems(VerticalAlign.Center)
                .backgroundColor(this.palette.brandAccent)
                .borderRadius(14)
                .opacity(this.busy ? 0.55 : 1.0)
                .onClick(() => {
                  if (!this.busy) {
                    this.requestInviteAction(false);
                  }
                })
              }

              Row() {
                Text(L('One person only · valid for %lld days', this.inviteValidityDays))
                  .fontSize(11.5)
                  .fontColor(this.palette.inkSecondary)
                Blank()
                if (this.createdInviteUrl.length > 0) {
                  Text(L('Make Another'))
                    .fontSize(12)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.brandAccent)
                    .onClick(() => {
                      if (!this.busy) {
                        this.requestInviteAction(false);
                      }
                    })
                }
              }
              .width('100%')
              .padding({ left: 4, right: 4 })
            }
            .width('100%')
          }

          // Pending Join Requests (indented [Decline]/[Confirm] by padding({ left: 44 }) inside clean 0.5vp palette.border card)
          if (this.detail.shareInfo.requests.length > 0) {
            Column({ space: 7 }) {
              Text(L('To Confirm'))
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4 })

              Column() {
                ForEach(
                  this.detail.shareInfo.requests,
                  (req: SessionShareJoinRequestDto, idx: number) => {
                    Column({ space: 10 }) {
                      if (idx > 0) {
                        Divider()
                          .color(this.palette.borderSubtle)
                          .strokeWidth(0.5)
                          .margin({ left: 44 })
                      }

                      Row({ space: 10 }) {
                        SheetPersonAvatar({
                          name: req.name,
                          avatarUrl: req.avatarUrl,
                          seed: req.ownerId,
                          sizeVp: 34,
                          palette: this.palette,
                        })

                        Column({ space: 2 }) {
                          Row({ space: 6 }) {
                            Text(req.name)
                              .fontSize(14)
                              .fontWeight(FontWeight.Medium)
                              .fontColor(this.palette.ink)
                            if (req.accountHint.length > 0) {
                              Text(req.accountHint)
                                .fontSize(12)
                                .fontColor(this.palette.inkSecondary)
                                .maxLines(1)
                                .textOverflow({ overflow: TextOverflow.Ellipsis })
                            }
                          }
                          .width('100%')

                          Text(
                            req.email.length === 0
                              ? L('Accepted your invite, joining as %@', shareRoleDisplayName(req.role))
                              : L('Invited at %@, joining as %@', req.email, shareRoleDisplayName(req.role))
                          )
                            .fontSize(12)
                            .fontColor(this.palette.inkSecondary)
                        }
                        .layoutWeight(1)
                        .alignItems(HorizontalAlign.Start)
                      }
                      .width('100%')

                      Row({ space: 8 }) {
                        Button(L('Decline'))
                          .layoutWeight(1)
                          .height(34)
                          .fontSize(13)
                          .fontWeight(FontWeight.Medium)
                          .backgroundColor(this.palette.surfaceElevated)
                          .fontColor(this.palette.ink)
                          .borderRadius(9)
                          .enabled(!this.busy)
                          .onClick(() => {
                            this.answerJoinRequest(req, false);
                          })
                        Button(L('Confirm…'))
                          .layoutWeight(1)
                          .height(34)
                          .fontSize(13)
                          .fontWeight(FontWeight.Medium)
                          .backgroundColor(this.palette.brandAccent)
                          .fontColor('#FFFFFF')
                          .borderRadius(9)
                          .enabled(!this.busy)
                          .onClick(() => {
                            this.answerJoinRequest(req, true);
                          })
                      }
                      .width('100%')
                      .padding({ left: 44 })
                    }
                    .width('100%')
                    .padding(14)
                    .alignItems(HorizontalAlign.Start)
                  },
                  (req: SessionShareJoinRequestDto) => `sreq-${req.offerId}-${req.role}`
                )
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(16)
              .border({ width: 0.5, color: this.palette.border })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }

          // Active Collaborators & Live Presence Roster (De-cluttered 56vp rows with on-demand per-person expandable role/revoke menu)
          Column({ space: 7 }) {
            Text(L('Who’s Here'))
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4 })

            Column() {
              // Owner 56vp row: "%@ (you) · Owner"
              Row({ space: 10 }) {
                SheetPersonAvatar({
                  name: this.ownerDisplayName(),
                  avatarUrl: AppStore.instance.world.status.accountAvatarUrl,
                  seed: AppStore.instance.world.status.ownerId,
                  sizeVp: 34,
                  showOnlineDot: true,
                  online: true,
                  dotBorderColor: this.palette.surface,
                  palette: this.palette,
                })

                Column({ space: 2 }) {
                  Text(L('%@ (you)', this.ownerDisplayName()))
                    .fontSize(14)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.ink)
                  Text(L('Online'))
                    .fontSize(12)
                    .fontColor(this.palette.success)
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)

                Text(L('Owner'))
                  .fontSize(12.5)
                  .fontColor(this.palette.inkSecondary)
              }
              .width('100%')
              .constraintSize({ minHeight: 56 })
              .padding({ left: 14, right: 14, top: 8, bottom: 8 })
              .alignItems(VerticalAlign.Center)

              ForEach(
                this.detail.shareInfo.shares,
                (sh: SessionShareEntryDto) => {
                  Column() {
                    Divider()
                      .color(this.palette.borderSubtle)
                      .strokeWidth(0.5)
                      .margin({ left: 58 })

                    // Clean 56vp Collaborator Row: [34x34 Avatar] [Name + Active subtitle] ... [Current Role + chevron.down]
                    Row({ space: 10 }) {
                      SheetPersonAvatar({
                        name: sh.name,
                        avatarUrl: sh.avatarUrl,
                        seed: sh.ownerId,
                        sizeVp: 34,
                        showOnlineDot: true,
                        online: sh.online,
                        fadeWhenOffline: true,
                        dotBorderColor: this.palette.surface,
                        palette: this.palette,
                      })

                      Column({ space: 2 }) {
                        Text(sh.name)
                          .fontSize(14)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(this.palette.ink)
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                        Text(this.shareEntrySeenStatusText(sh))
                          .fontSize(12)
                          .fontColor(sh.online ? this.palette.success : this.palette.inkSecondary)
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                      }
                      .layoutWeight(1)
                      .alignItems(HorizontalAlign.Start)

                      Row({ space: 4 }) {
                        Text(shareRoleDisplayName(sh.role))
                          .fontSize(12.5)
                          .fontColor(this.palette.inkSecondary)
                          .maxLines(2)
                          .textAlign(TextAlign.End)
                          .constraintSize({ maxWidth: 132 })
                        HermeshSymbol({
                          name:
                            this.expandedShareId === sh.shareId ||
                            this.revokingShareId === sh.shareId
                              ? 'chevron.up'
                              : 'chevron.down',
                          sizeVp: 12,
                          color: this.palette.inkTertiary,
                        })
                      }
                      .alignItems(VerticalAlign.Center)
                    }
                    .width('100%')
                    .constraintSize({ minHeight: 56 })
                    .padding({ left: 14, right: 14, top: 8, bottom: 8 })
                    .alignItems(VerticalAlign.Center)
                    .onClick(() => {
                      this.toggleExpandedCollaborator(sh.shareId);
                    })

                    // Per-person inline revocation confirmation (only when Stop Sharing tapped)
                    if (this.revokingShareId === sh.shareId) {
                      Column() {
                        Column({ space: 8 }) {
                          Text(L('Stop sharing with “%@”?', sh.name))
                            .fontSize(13.5)
                            .fontWeight(FontWeight.Bold)
                            .fontColor(this.palette.danger)
                          Text(
                            L(
                              'They can no longer see this session, and what their devices saved of it is cleared.'
                            )
                          )
                            .fontSize(12)
                            .lineHeight(17)
                            .fontColor(this.palette.inkSecondary)
                          Row({ space: 8 }) {
                            Button(L('Cancel'))
                              .layoutWeight(1)
                              .height(34)
                              .fontSize(12.5)
                              .fontWeight(FontWeight.Medium)
                              .backgroundColor(this.palette.surface)
                              .fontColor(this.palette.ink)
                              .borderRadius(9)
                              .onClick(() => {
                                this.revokingShareId = '';
                              })
                            Button(L('Stop Sharing'))
                              .layoutWeight(1)
                              .height(34)
                              .fontSize(12.5)
                              .fontWeight(FontWeight.Medium)
                              .backgroundColor(this.palette.danger)
                              .fontColor('#FFFFFF')
                              .borderRadius(9)
                              .enabled(!this.busy)
                              .onClick(() => {
                                this.revokeShare(sh);
                              })
                          }
                          .width('100%')
                        }
                        .width('100%')
                        .padding(12)
                        .backgroundColor(this.palette.dangerSoft)
                        .borderRadius(12)
                        .alignItems(HorizontalAlign.Start)
                      }
                      .width('100%')
                      .padding({ left: 58, right: 14, bottom: 12 })
                    } else if (this.expandedShareId === sh.shareId) {
                      // Per-person expandable role & Stop Sharing menu
                      Column() {
                        Column() {
                          this.renderCollaboratorMenuOption(sh, 'observer', L('Observer'))
                          Divider()
                            .color(this.palette.borderSubtle)
                            .strokeWidth(0.5)
                            .margin({ left: 12 })
                          this.renderCollaboratorMenuOption(
                            sh,
                            'collaborator',
                            `${L('Collaborator')} · ${L('I Confirm')}`
                          )
                          Divider()
                            .color(this.palette.borderSubtle)
                            .strokeWidth(0.5)
                            .margin({ left: 12 })
                          this.renderCollaboratorMenuOption(
                            sh,
                            'collaborator_direct',
                            `${L('Collaborator')} · ${L('Send Directly')}`
                          )
                          Divider()
                            .color(this.palette.borderSubtle)
                            .strokeWidth(0.5)

                          Row({ space: 8 }) {
                            HermeshSymbol({
                              name: 'trash',
                              sizeVp: 14,
                              color: this.palette.danger,
                            })
                            Text(L('Stop Sharing'))
                              .fontSize(13)
                              .fontWeight(FontWeight.Medium)
                              .fontColor(this.palette.danger)
                              .layoutWeight(1)
                          }
                          .width('100%')
                          .padding({ left: 12, right: 12, top: 10, bottom: 10 })
                          .alignItems(VerticalAlign.Center)
                          .onClick(() => {
                            triggerLightHaptic();
                            this.revokingShareId = sh.shareId;
                          })
                        }
                        .width('100%')
                        .backgroundColor(this.palette.surfaceElevated)
                        .borderRadius(12)
                      }
                      .width('100%')
                      .padding({ left: 58, right: 14, bottom: 12 })
                    }
                  }
                },
                (sh: SessionShareEntryDto) =>
                  `ash-${sh.shareId}-${sh.role}-${sh.online}-${this.expandedShareId === sh.shareId}-${this.revokingShareId === sh.shareId}`
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.border })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          // Pending Email Invites with 34x34 'envelope' circle badge
          if (this.detail.shareInfo.emailInvites.length > 0) {
            Column({ space: 7 }) {
              Text(L('Pending'))
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4 })

              Column() {
                ForEach(
                  this.detail.shareInfo.emailInvites,
                  (inv: SessionEmailInviteDto, idx: number) => {
                    Column() {
                      if (idx > 0) {
                        Divider()
                          .color(this.palette.borderSubtle)
                          .strokeWidth(0.5)
                          .margin({ left: 58 })
                      }
                      Row({ space: 10 }) {
                        Row() {
                          HermeshSymbol({
                            name: 'envelope',
                            sizeVp: 15,
                            color: this.palette.inkSecondary,
                          })
                        }
                        .width(34)
                        .height(34)
                        .borderRadius(17)
                        .justifyContent(FlexAlign.Center)
                        .backgroundColor(this.palette.surfaceElevated)
                        .border({ width: 0.5, color: this.palette.border })

                        Column({ space: 2 }) {
                          Text(inv.email)
                            .fontSize(13.5)
                            .fontColor(this.palette.ink)
                            .maxLines(1)
                            .textOverflow({ overflow: TextOverflow.Ellipsis })
                            .ellipsisMode(EllipsisMode.CENTER)
                            .wordBreak(WordBreak.BREAK_ALL)
                          Text(
                            L(
                              '%@, not accepted yet, %lld days left',
                              shareRoleDisplayName(inv.role),
                              computeDaysLeft(inv.expiresAtSec)
                            )
                          )
                            .fontSize(11.5)
                            .fontColor(this.palette.inkSecondary)
                        }
                        .layoutWeight(1)
                        .alignItems(HorizontalAlign.Start)

                        Text(L('Withdraw'))
                          .fontSize(13)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(this.palette.inkSecondary)
                          .padding({ left: 8, right: 4, top: 6, bottom: 6 })
                          .opacity(this.busy ? 0.5 : 1.0)
                          .onClick(() => {
                            if (!this.busy) {
                              this.withdrawEmailInvite(inv);
                            }
                          })
                      }
                      .width('100%')
                      .constraintSize({ minHeight: 56 })
                      .padding({ left: 14, right: 14, top: 8, bottom: 8 })
                      .alignItems(VerticalAlign.Center)
                    }
                  },
                  (inv: SessionEmailInviteDto) => `einv-${inv.offerId}-${inv.expiresAtSec}`
                )
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(16)
              .border({ width: 0.5, color: this.palette.border })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }

          if (this.errorText.length > 0) {
            Text(this.errorText)
              .fontSize(12.5)
              .fontColor(this.palette.danger)
          }
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 14, bottom: 28 })
        .alignItems(HorizontalAlign.Start)
      }
      .align(Alignment.Top)
      .width('100%')
      .layoutWeight(1)
    }
  }

  @Builder
  renderPrimaryRoleSegment(isCollaboratorGroup: boolean, label: string) {
    Text(label)
      .layoutWeight(1)
      .textAlign(TextAlign.Center)
      .fontSize(12.5)
      .fontWeight(
        isCollaboratorGroup === (this.inviteRole !== 'observer')
          ? FontWeight.Medium
          : FontWeight.Regular
      )
      .fontColor(
        isCollaboratorGroup === (this.inviteRole !== 'observer')
          ? this.palette.ink
          : this.palette.inkSecondary
      )
      .padding({ left: 10, right: 10, top: 6, bottom: 6 })
      .backgroundColor(
        isCollaboratorGroup === (this.inviteRole !== 'observer')
          ? this.palette.surface
          : 'transparent'
      )
      .borderRadius(7)
      .shadow(
        isCollaboratorGroup === (this.inviteRole !== 'observer')
          ? {
              radius: 4,
              color: this.palette.isDark ? '#33000000' : '#14000000',
              offsetX: 0,
              offsetY: 1,
            }
          : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
      )
      .onClick(() => {
        if (isCollaboratorGroup) {
          if (this.inviteRole === 'observer') {
            this.selectInviteRole('collaborator');
          }
        } else {
          this.selectInviteRole('observer');
        }
      })
  }

  @Builder
  renderSubRoleSegment(roleId: string, label: string) {
    Text(label)
      .layoutWeight(1)
      .textAlign(TextAlign.Center)
      .fontSize(12.5)
      .fontWeight(this.inviteRole === roleId ? FontWeight.Medium : FontWeight.Regular)
      .fontColor(this.inviteRole === roleId ? this.palette.ink : this.palette.inkSecondary)
      .padding({ left: 10, right: 10, top: 6, bottom: 6 })
      .backgroundColor(this.inviteRole === roleId ? this.palette.surface : 'transparent')
      .borderRadius(7)
      .shadow(
        this.inviteRole === roleId
          ? {
              radius: 4,
              color: this.palette.isDark ? '#33000000' : '#14000000',
              offsetX: 0,
              offsetY: 1,
            }
          : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
      )
      .onClick(() => {
        this.selectInviteRole(roleId);
      })
  }

  @Builder
  renderCollaboratorMenuOption(sh: SessionShareEntryDto, roleId: string, label: string) {
    Row({ space: 8 }) {
      Text(label)
        .fontSize(13)
        .fontWeight(sh.role === roleId ? FontWeight.Medium : FontWeight.Regular)
        .fontColor(this.palette.ink)
        .layoutWeight(1)

      if (sh.role === roleId) {
        HermeshSymbol({
          name: 'checkmark',
          sizeVp: 14,
          color: this.palette.brandAccent,
        })
      }
    }
    .width('100%')
    .padding({ left: 12, right: 12, top: 10, bottom: 10 })
    .alignItems(VerticalAlign.Center)
    .onClick(() => {
      if (sh.role === roleId) {
        triggerLightHaptic();
        this.expandedShareId = '';
      } else {
        this.setCollaboratorRoleById(sh.shareId, sh.name, sh.role, roleId);
      }
    })
  }
}

// ============================================================================
// 5. AcceptShareSheetView
// ============================================================================

@Component
export struct AcceptShareSheetView {
  @Prop inviteLink: string = '';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State loading: boolean = true;
  @State preview: ShareInvitePreviewDto | null = null;
  @State nicknameInput: string = '';
  @State acceptedWaiting: boolean = false;
  @State acceptedSharerName: string = '';
  @State busy: boolean = false;
  @State errorText: string = '';

  aboutToAppear(): void {
    this.nicknameInput = AppStore.instance.world.accountName;
    this.loadPreview();
  }

  private async loadPreview(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.inviteLink.trim().length === 0) {
      this.loading = false;
      this.errorText = L('This invite can’t be opened');
      return;
    }
    this.loading = true;
    this.errorText = '';
    try {
      this.preview = await eng.previewShareInviteLink(this.inviteLink.trim());
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.loading = false;
    }
  }

  private async acceptInviteNow(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const nick = this.nicknameInput.trim();
    if (eng === null || nick.length === 0 || this.busy) return;
    this.busy = true;
    this.errorText = '';
    triggerLightHaptic();
    try {
      // Snapshot existing sharedWithMe entries BEFORE accepting so we never jump to an older
      // session previously shared by the same sharer.
      const beforeOv = eng.getSharingOverview();
      const priorShareIds: Array<string> = [];
      const priorSessionIds: Array<string> = [];
      for (let i = 0; i < beforeOv.sharedWithMe.length; i++) {
        priorShareIds.push(beforeOv.sharedWithMe[i].shareId);
        priorSessionIds.push(beforeOv.sharedWithMe[i].sessionId);
      }

      if (nick !== AppStore.instance.world.accountName) {
        await eng.setOwnerAccountName(nick);
      }
      const sharerName = await eng.acceptShareInviteLink(this.inviteLink.trim());
      AppStore.instance.setBoolPref('share.nickShown', true);

      // Only open immediately if a genuinely new shared session entry became accessible now
      const afterOv = eng.getSharingOverview();
      let immediateSessionId = '';
      let immediateMachineId = '';
      for (let i = 0; i < afterOv.sharedWithMe.length; i++) {
        const entry = afterOv.sharedWithMe[i];
        const isBrandNewShare =
          !priorShareIds.includes(entry.shareId) && !priorSessionIds.includes(entry.sessionId);
        if (isBrandNewShare && entry.sessionId.length > 0) {
          immediateSessionId = entry.sessionId;
          immediateMachineId = entry.machineId;
          break;
        }
      }

      if (immediateSessionId.length > 0) {
        AppStore.instance.closeSheet();
        AppStore.instance.openSessionById(immediateSessionId, immediateMachineId);
      } else {
        this.acceptedSharerName =
          sharerName.length > 0
            ? sharerName
            : this.preview !== null
              ? this.preview.sharerName
              : '';
        this.acceptedWaiting = true;
      }
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  build() {
    Column() {
      // Standardized sheet drag grabber
      Row() {
        Row()
          .width(36)
          .height(4)
          .borderRadius(2)
          .backgroundColor(this.palette.border)
      }
      .width('100%')
      .padding({ top: 8, bottom: 2 })
      .justifyContent(FlexAlign.Center)

      // Mathematically centered 48vp sheet header
      Stack({ alignContent: Alignment.Center }) {
        Text(L('Join Session'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .constraintSize({ maxWidth: '68%' })

        Row() {
          Row() {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: this.palette.inkSecondary,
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
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
      }
      .width('100%')
      .height(48)
      .padding({ left: 16, right: 16 })
      .border({ width: { bottom: 0.5 }, color: this.palette.border })

      if (this.loading) {
        Column({ space: 10 }) {
          LoadingProgress()
            .width(28)
            .height(28)
            .color(this.palette.inkSecondary)
          Text(L('Checking this link…'))
            .fontSize(13.5)
            .fontColor(this.palette.inkSecondary)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
      } else if (this.preview === null) {
        Column({ space: 14 }) {
          HermeshSymbol({
            name: 'exclamationmark.circle',
            sizeVp: 32,
            color: this.palette.inkTertiary,
          })
          Text(L('This invite can’t be opened'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .textAlign(TextAlign.Center)
          if (this.errorText.length > 0) {
            Text(this.errorText)
              .fontSize(13)
              .lineHeight(19)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)
          }
          Button(L('OK'))
            .width('100%')
            .height(48)
            .fontSize(15)
            .fontWeight(FontWeight.Bold)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(24)
            .margin({ top: 6 })
            .onClick(() => {
              AppStore.instance.closeSheet();
            })
        }
        .width('100%')
        .layoutWeight(1)
        .padding(24)
        .justifyContent(FlexAlign.Center)
      } else if (this.acceptedWaiting) {
        Column({ space: 14 }) {
          SheetPersonAvatar({
            name: this.acceptedSharerName,
            avatarUrl: this.preview.sharerAvatarUrl,
            seed: this.preview.sharerOwnerId,
            sizeVp: 56,
            palette: this.palette,
          })

          Text(L('Waiting for %@ to confirm', this.acceptedSharerName))
            .fontSize(18)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .textAlign(TextAlign.Center)

          Text(L('Once they confirm, the session appears in the menu under Shared with Me.'))
            .fontSize(13.5)
            .lineHeight(20)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)

          Button(L('OK'))
            .width('100%')
            .height(48)
            .fontSize(15)
            .fontWeight(FontWeight.Bold)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(24)
            .margin({ top: 6 })
            .onClick(() => {
              AppStore.instance.closeSheet();
            })
        }
        .width('100%')
        .layoutWeight(1)
        .padding(24)
        .justifyContent(FlexAlign.Center)
      } else {
        Scroll() {
          Column({ space: 16 }) {
            SheetPersonAvatar({
              name: this.preview.sharerName,
              avatarUrl: this.preview.sharerAvatarUrl,
              seed: this.preview.sharerOwnerId,
              sizeVp: 56,
              palette: this.palette,
            })

            Text(L('%@ invites you to collaborate on a session', this.preview.sharerName))
              .fontSize(18)
              .lineHeight(24)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .textAlign(TextAlign.Center)

            Text(L('The name and picture come from their Hermesh account.'))
              .fontSize(12.5)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)

            Text(
              L(
                'Once you accept, %@ confirms on their device. You see nothing until then. While you watch, the people who can see this session see your nickname, picture and whether you’re online.',
                this.preview.sharerName
              )
            )
              .fontSize(13)
              .lineHeight(19)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)

            Column({ space: 7 }) {
              Text(L('They’ll see'))
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4 })
              TextInput({ text: this.nicknameInput, placeholder: L('Nickname') })
                .width('100%')
                .height(44)
                .fontSize(14.5)
                .fontColor(this.palette.ink)
                .placeholderColor(this.palette.inkTertiary)
                .backgroundColor(this.palette.surface)
                .borderRadius(14)
                .border({ width: 0.5, color: this.palette.border })
                .onChange((v: string) => {
                  this.nicknameInput = v.slice(0, 32);
                  this.errorText = '';
                })
              Text(
                L(
                  'You can change your nickname. They’ll also see your picture, how you sign in and your email address, partly hidden.'
                )
              )
                .fontSize(11.5)
                .lineHeight(17)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4, right: 4 })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)

            if (this.errorText.length > 0) {
              Text(this.errorText)
                .fontSize(12.5)
                .fontColor(this.palette.danger)
            }

            Column({ space: 10 }) {
              Button(L('Join Session'))
                .width('100%')
                .height(48)
                .fontSize(15)
                .fontWeight(FontWeight.Bold)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(24)
                .enabled(!this.busy && this.nicknameInput.trim().length > 0)
                .onClick(() => {
                  this.acceptInviteNow();
                })

              Button(L('Not Now'))
                .width('100%')
                .height(44)
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.inkSecondary)
                .borderRadius(22)
                .enabled(!this.busy)
                .onClick(() => {
                  AppStore.instance.closeSheet();
                })
            }
            .width('100%')
            .margin({ top: 4 })
          }
          .width('100%')
          .padding({ left: 22, right: 22, top: 20, bottom: 28 })
          .alignItems(HorizontalAlign.Center)
        }
        .align(Alignment.Top)
        .width('100%')
        .layoutWeight(1)
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }
}

// ============================================================================
// 6. PublishSessionSheetView
// ============================================================================

@Component
export struct PublishSessionSheetView {
  @Prop sessionId: string = '';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State detail: RichSessionDetailDto | null = null;
  @State localPublished: SessionPublishInfoDto | null = null;
  @State capturedAtSec: number = 0;
  @State draftPublicMode: boolean = false;
  @State viewerEmailInput: string = '';
  @State confirmPublicOpen: boolean = false;
  @State confirmUnpublishOpen: boolean = false;
  @State urlCopiedFeedback: boolean = false;
  @State busy: boolean = false;
  @State errorText: string = '';

  private subHandle: StreamHandle | null = null;
  private copyFeedbackTimerId: number = -1;

  aboutToAppear(): void {
    const savedCap = Number.parseInt(
      AppStore.instance.getPref(`publish.capturedAt.${this.sessionId}`, '0'),
      10
    );
    if (!Number.isNaN(savedCap) && savedCap > 0) {
      this.capturedAtSec = savedCap;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.sessionId.length === 0) return;
    const mid = resolveMachineForSession('', this.sessionId);
    this.subHandle = eng.subscribeRichSessionDetail(mid, this.sessionId, (d: RichSessionDetailDto) => {
      this.detail = d;
      if (d.publishInfo.published) {
        this.localPublished = d.publishInfo;
      }
    });
  }

  aboutToDisappear(): void {
    if (this.subHandle !== null) {
      this.subHandle.close();
      this.subHandle = null;
    }
    if (this.copyFeedbackTimerId !== -1) {
      clearTimeout(this.copyFeedbackTimerId);
      this.copyFeedbackTimerId = -1;
    }
  }

  private effectivePublishInfo(): SessionPublishInfoDto | null {
    if (this.detail !== null && this.detail.publishInfo.published) {
      return this.detail.publishInfo;
    }
    return this.localPublished;
  }

  private isOfficialOnlyRequired(): boolean {
    const pub = this.effectivePublishInfo();
    if (pub !== null && pub.published) {
      return false;
    }
    if (!AppStore.instance.world.status.selfHosted) {
      return false;
    }
    if (!AppStore.instance.world.publishedAvailable) {
      return true;
    }
    return this.detail !== null && !this.detail.publishInfo.canPublish;
  }

  private isCurrentlyPublic(): boolean {
    const pub = this.effectivePublishInfo();
    if (pub !== null && pub.published) {
      return pub.mode === 'public';
    }
    return this.draftPublicMode;
  }

  private ownerDisplayName(): string {
    const acc = this.detail?.shareInfo.accountName ?? AppStore.instance.world.accountName;
    if (acc.trim().length > 0) {
      return acc.trim();
    }
    const email = this.detail?.shareInfo.accountEmail ?? AppStore.instance.world.accountEmail;
    if (email.trim().length > 0) {
      return email.trim();
    }
    if (AppStore.instance.world.status.account.trim().length > 0) {
      return AppStore.instance.world.status.account.trim();
    }
    return L('You');
  }

  private viewerSeenStatusText(v: PublishedViewerDto): string {
    if (v.lastViewedAtSec > 0) {
      return L('Viewed %@', formatRelativeSeenTime(v.lastViewedAtSec));
    }
    return L('Hasn’t opened it yet');
  }

  private resolveAsOfText(pub: SessionPublishInfoDto | null): string {
    if (pub === null || !pub.published) {
      return '';
    }
    if (this.capturedAtSec > 0) {
      return formatDateTime(this.capturedAtSec);
    }
    const d = this.detail;
    if (d !== null) {
      let maxTurn = 0;
      let latestSec = 0;
      for (let i = 0; i < d.steps.length; i++) {
        if (d.steps[i].turn > maxTurn) {
          maxTurn = d.steps[i].turn;
        }
        if (d.steps[i].atSec > latestSec) {
          latestSec = d.steps[i].atSec;
        }
      }
      if (pub.newerTurns !== null && pub.newerTurns > 0 && maxTurn > 0) {
        const targetTurn = Math.max(1, maxTurn - pub.newerTurns);
        for (let i = d.steps.length - 1; i >= 0; i--) {
          if (d.steps[i].turn === targetTurn && d.steps[i].atSec > 0) {
            return formatDateTime(d.steps[i].atSec);
          }
        }
        for (let i = 0; i < d.checkpoints.length; i++) {
          if (d.checkpoints[i].turn === targetTurn && d.checkpoints[i].createdAtSec > 0) {
            return formatDateTime(d.checkpoints[i].createdAtSec);
          }
        }
      }
      if (latestSec > 0) {
        return formatDateTime(latestSec);
      }
    }
    for (let i = 0; i < pub.viewers.length; i++) {
      if (pub.viewers[i].createdAtSec > 0) {
        return formatDateTime(pub.viewers[i].createdAtSec);
      }
    }
    const card = findWorldSessionCard(this.sessionId);
    if (card !== null && card.updatedAtSec > 0) {
      return formatDateTime(card.updatedAtSec);
    }
    return '';
  }

  private async createOrUpdateWebPage(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    const wasPublished = this.effectivePublishInfo() !== null && this.effectivePublishInfo()?.published === true;
    const publicMode = this.isCurrentlyPublic();
    this.busy = true;
    this.errorText = '';
    triggerLightHaptic();
    try {
      const res = await eng.publishOrUpdateWebPage(this.sessionId, publicMode);
      if (res !== null) {
        this.localPublished = res;
        const nowSec = Math.floor(Date.now() / 1000);
        this.capturedAtSec = nowSec;
        AppStore.instance.setPref(`publish.capturedAt.${this.sessionId}`, `${nowSec}`);
        if (!wasPublished && res.url.length > 0) {
          copyTextToClipboard(res.url);
          AppStore.instance.showToast(L('Link created and copied'));
        } else {
          AppStore.instance.showToast(L('Updated to the latest'));
        }
      }
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private async switchVisibility(toPublic: boolean): Promise<void> {
    const pub = this.effectivePublishInfo();
    if (pub === null || !pub.published) {
      this.draftPublicMode = toPublic;
      return;
    }
    if (toPublic && !this.confirmPublicOpen) {
      this.confirmPublicOpen = true;
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.busy = true;
    this.errorText = '';
    triggerLightHaptic();
    try {
      await eng.setWebPageVisibility(pub.publishId, toPublic);
      this.confirmPublicOpen = false;
      const base = this.localPublished !== null ? this.localPublished : pub;
      const updated: SessionPublishInfoDto = {
        canPublish: base.canPublish,
        published: base.published,
        url: base.url,
        publishId: base.publishId,
        mode: toPublic ? 'public' : 'people',
        newerTurns: base.newerTurns,
        asks: toPublic ? [] : base.asks,
        viewers: base.viewers,
      };
      this.localPublished = updated;
      AppStore.instance.showToast(
        toPublic
          ? L('Anyone with the link can view it now')
          : L('Only people on your list can view it now')
      );
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private async addEmailViewer(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const pub = this.effectivePublishInfo();
    const email = this.viewerEmailInput.trim().toLowerCase();
    if (eng === null || pub === null || !looksLikeValidEmail(email) || this.busy) return;
    for (let i = 0; i < pub.viewers.length; i++) {
      if (pub.viewers[i].email.toLowerCase() === email) {
        AppStore.instance.showToast(L('This address is on the list already'));
        return;
      }
    }
    this.busy = true;
    this.errorText = '';
    triggerLightHaptic();
    try {
      const mailed = await eng.addWebPageViewer(pub.publishId, email);
      this.viewerEmailInput = '';
      AppStore.instance.showToast(
        mailed
          ? L('Added, and emailed %@', email)
          : L('Added %@, but no email was sent. Send them the link yourself', email)
      );
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private async removeViewer(v: PublishedViewerDto): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const pub = this.effectivePublishInfo();
    if (eng === null || pub === null || this.busy) return;
    this.busy = true;
    triggerLightHaptic();
    try {
      await eng.removeWebPageViewer(pub.publishId, v.viewerId);
      AppStore.instance.showToast(L('Removed %@', v.name.length > 0 ? v.name : v.email));
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private async answerViewerAsk(ask: PublishedViewerDto, allow: boolean): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const pub = this.effectivePublishInfo();
    if (eng === null || pub === null || this.busy) return;
    this.busy = true;
    triggerLightHaptic();
    try {
      await eng.answerWebPageAccessAsk(pub.publishId, ask.viewerId, allow);
      const display = ask.name.length > 0 ? ask.name : ask.email;
      AppStore.instance.showToast(
        allow ? L('%@ can view it now', display) : L('Declined %@’s request', display)
      );
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private async confirmUnpublishNow(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const pub = this.effectivePublishInfo();
    if (eng === null || pub === null || this.busy) return;
    this.busy = true;
    triggerLightHaptic();
    try {
      await eng.unpublishWebPage(pub.publishId);
      this.localPublished = null;
      this.capturedAtSec = 0;
      AppStore.instance.setPref(`publish.capturedAt.${this.sessionId}`, '');
      this.confirmUnpublishOpen = false;
      AppStore.instance.showToast(L('Stopped sharing'));
      AppStore.instance.closeSheet();
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private copyPublishedUrl(): void {
    const u = this.effectivePublishInfo()?.url ?? '';
    if (u.length === 0) return;
    copyTextToClipboard(u);
    triggerLightHaptic();
    AppStore.instance.showToast(L('Copied'));
    this.urlCopiedFeedback = true;
    if (this.copyFeedbackTimerId !== -1) {
      clearTimeout(this.copyFeedbackTimerId);
    }
    this.copyFeedbackTimerId = setTimeout(() => {
      this.urlCopiedFeedback = false;
      this.copyFeedbackTimerId = -1;
    }, 1800);
  }

  private openPublishedUrl(): void {
    const u = this.effectivePublishInfo()?.url ?? '';
    if (u.length === 0) return;
    triggerLightHaptic();
    AppStore.instance.openExternalUrl(u);
  }

  build() {
    Column() {
      // Standardized sheet drag grabber
      Row() {
        Row()
          .width(36)
          .height(4)
          .borderRadius(2)
          .backgroundColor(this.palette.border)
      }
      .width('100%')
      .padding({ top: 8, bottom: 2 })
      .justifyContent(FlexAlign.Center)

      // Mathematically centered 48vp sheet header (+ session title subtitle matching iOS PublishPanel.swift)
      Stack({ alignContent: Alignment.Center }) {
        Column({ space: 1 }) {
          Text(L('Share'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          if ((this.detail?.session?.title ?? '').trim().length > 0) {
            Text((this.detail?.session?.title ?? '').trim())
              .fontSize(11.5)
              .fontColor(this.palette.inkSecondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }
        .constraintSize({ maxWidth: '60%' })
        .alignItems(HorizontalAlign.Center)

        Row() {
          Row() {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: this.palette.inkSecondary,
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

          Text(L('Done'))
            .fontSize(15)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .padding({ top: 6, bottom: 6, left: 8 })
            .onClick(() => {
              triggerLightHaptic();
              AppStore.instance.closeSheet();
            })
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
      }
      .width('100%')
      .height(48)
      .padding({ left: 16, right: 16 })
      .border({ width: { bottom: 0.5 }, color: this.palette.border })

      if (this.isOfficialOnlyRequired()) {
        OfficialOnlyNoticeView({
          isPublish: true,
          palette: this.palette,
        })
      } else {
        Scroll() {
          Column({ space: 18 }) {
            this.renderPublishBody()
          }
          .width('100%')
          .padding({ left: 16, right: 16, top: 14, bottom: 28 })
          .alignItems(HorizontalAlign.Start)
        }
        .align(Alignment.Top)
        .width('100%')
        .layoutWeight(1)
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }

  @Builder
  renderPublishBody() {
    // Sleek Single-Row URL Card: [middle-ellipsized brandAccent URL] [32x32 copy -> green checkmark] [32x32 share/open]
    if (
      this.effectivePublishInfo() !== null &&
      this.effectivePublishInfo()?.published === true &&
      (this.effectivePublishInfo()?.url.length ?? 0) > 0
    ) {
      Row({ space: 8 }) {
        Text(stripHttpScheme(this.effectivePublishInfo()?.url ?? ''))
          .fontFamily('monospace')
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.brandAccent)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .ellipsisMode(EllipsisMode.CENTER)
          .wordBreak(WordBreak.BREAK_ALL)
          .layoutWeight(1)
          .onClick(() => {
            this.copyPublishedUrl();
          })

        // 32x32 Copy button -> green checkmark feedback
        Row() {
          HermeshSymbol({
            name: this.urlCopiedFeedback ? 'checkmark' : 'doc.on.doc',
            sizeVp: 15,
            color: this.urlCopiedFeedback ? this.palette.success : this.palette.ink,
          })
        }
        .width(32)
        .height(32)
        .borderRadius(16)
        .backgroundColor(
          this.urlCopiedFeedback ? this.palette.successSoft : this.palette.surfaceElevated
        )
        .justifyContent(FlexAlign.Center)
        .accessibilityDescription(L('Copy Link'))
        .onClick(() => {
          this.copyPublishedUrl();
        })

        // 32x32 Share / Open button
        Row() {
          HermeshSymbol({
            name: 'square.and.arrow.up',
            sizeVp: 15,
            color: this.palette.ink,
          })
        }
        .width(32)
        .height(32)
        .borderRadius(16)
        .backgroundColor(this.palette.surfaceElevated)
        .justifyContent(FlexAlign.Center)
        .accessibilityDescription(L('Open'))
        .onClick(() => {
          this.openPublishedUrl();
        })
      }
      .width('100%')
      .padding({ left: 14, right: 10, top: 10, bottom: 10 })
      .alignItems(VerticalAlign.Center)
      .backgroundColor(this.palette.surface)
      .borderRadius(16)
      .border({ width: 0.5, color: this.palette.border })
    }

    // Who can view: Neutral Concentric Segmented Control [Anyone with the link | Specific people]
    Column({ space: 8 }) {
      Text(L('Who can view'))
        .fontSize(12)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.palette.inkSecondary)
        .padding({ left: 4 })

      Row({ space: 2 }) {
        Text(L('Anyone'))
          .layoutWeight(1)
          .textAlign(TextAlign.Center)
          .fontSize(12.5)
          .fontWeight(this.isCurrentlyPublic() ? FontWeight.Medium : FontWeight.Regular)
          .fontColor(this.isCurrentlyPublic() ? this.palette.ink : this.palette.inkSecondary)
          .padding({ left: 10, right: 10, top: 6, bottom: 6 })
          .backgroundColor(this.isCurrentlyPublic() ? this.palette.surface : 'transparent')
          .borderRadius(7)
          .shadow(
            this.isCurrentlyPublic()
              ? {
                  radius: 4,
                  color: this.palette.isDark ? '#33000000' : '#14000000',
                  offsetX: 0,
                  offsetY: 1,
                }
              : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
          )
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .onClick(() => {
            if (!this.isCurrentlyPublic() && !this.busy) {
              triggerLightHaptic();
              this.switchVisibility(true);
            }
          })

        Text(L('Specific people'))
          .layoutWeight(1)
          .textAlign(TextAlign.Center)
          .fontSize(12.5)
          .fontWeight(!this.isCurrentlyPublic() ? FontWeight.Medium : FontWeight.Regular)
          .fontColor(!this.isCurrentlyPublic() ? this.palette.ink : this.palette.inkSecondary)
          .padding({ left: 10, right: 10, top: 6, bottom: 6 })
          .backgroundColor(!this.isCurrentlyPublic() ? this.palette.surface : 'transparent')
          .borderRadius(7)
          .shadow(
            !this.isCurrentlyPublic()
              ? {
                  radius: 4,
                  color: this.palette.isDark ? '#33000000' : '#14000000',
                  offsetX: 0,
                  offsetY: 1,
                }
              : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
          )
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .onClick(() => {
            if (this.isCurrentlyPublic() && !this.busy) {
              triggerLightHaptic();
              this.switchVisibility(false);
            }
          })
      }
      .width('100%')
      .padding(3)
      .backgroundColor(this.palette.surfaceElevated)
      .borderRadius(10)

      Text(
        this.isCurrentlyPublic()
          ? L('Anyone with the link can open it, without signing in.')
          : L('They sign in, and are on your list.')
      )
        .fontSize(12)
        .lineHeight(17)
        .fontColor(this.palette.inkSecondary)
        .padding({ left: 4, right: 4 })

      if (
        this.effectivePublishInfo() !== null &&
        this.effectivePublishInfo()?.published === true &&
        this.isCurrentlyPublic() &&
        (this.effectivePublishInfo()?.viewers.length ?? 0) > 0
      ) {
        Text(
          L(
            '%lld people on your list are kept, and have access again when you go back to “Specific people”.',
            this.effectivePublishInfo()?.viewers.length ?? 0
          )
        )
          .fontSize(11.5)
          .lineHeight(17)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 4, right: 4 })
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)

    // Public visibility confirmation card (calm surface card without harsh warning border)
    if (this.confirmPublicOpen) {
      Column({ space: 10 }) {
        Text(L('Let anyone view this?'))
          .fontSize(14.5)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
        Text(
          (this.effectivePublishInfo()?.asks.length ?? 0) > 0
            ? `${L('Anyone with the link can open it without signing in, and the link can be passed on.')} ${L(
                '%lld waiting requests will be closed.',
                this.effectivePublishInfo()?.asks.length ?? 0
              )}`
            : L('Anyone with the link can open it without signing in, and the link can be passed on.')
        )
          .fontSize(12.5)
          .lineHeight(18)
          .fontColor(this.palette.inkSecondary)
        Row({ space: 8 }) {
          Button(L('Cancel'))
            .layoutWeight(1)
            .height(38)
            .fontSize(13.5)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(10)
            .onClick(() => {
              this.confirmPublicOpen = false;
            })
          Button(L('Let Anyone View'))
            .layoutWeight(1)
            .height(38)
            .fontSize(13.5)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(10)
            .enabled(!this.busy)
            .onClick(() => {
              this.switchVisibility(true);
            })
        }
        .width('100%')
      }
      .width('100%')
      .padding(14)
      .backgroundColor(this.palette.surface)
      .borderRadius(16)
      .border({ width: 0.5, color: this.palette.border })
      .alignItems(HorizontalAlign.Start)
    }

    if (this.effectivePublishInfo() === null || this.effectivePublishInfo()?.published !== true) {
      Column({ space: 12 }) {
        Text(L('The conversation is stored on Hermesh’s servers'))
          .fontSize(14)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)

        Text(
          this.isCurrentlyPublic()
            ? L(
                'Anyone with the link can view it, and Hermesh’s servers can read it. New messages aren’t added on their own. You can stop sharing at any time.'
              )
            : L(
                'People on your list can view it, and Hermesh’s servers can read it. New messages aren’t added on their own. You can stop sharing at any time.'
              )
        )
          .fontSize(13)
          .lineHeight(19)
          .fontColor(this.palette.inkSecondary)

        Button(L('Create Link'))
          .width('100%')
          .height(46)
          .fontSize(14.5)
          .fontWeight(FontWeight.Bold)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(14)
          .enabled(!this.busy)
          .onClick(() => {
            this.createOrUpdateWebPage();
          })
      }
      .width('100%')
      .padding(16)
      .backgroundColor(this.palette.surface)
      .borderRadius(16)
      .border({ width: 0.5, color: this.palette.border })
      .alignItems(HorizontalAlign.Start)
    } else {
      // Specific people management: add email viewer, answer asks, top Owner row, viewers list
      if (!this.isCurrentlyPublic()) {
        Column({ space: 12 }) {
          Row({ space: 8 }) {
            TextInput({ text: this.viewerEmailInput, placeholder: L('Their email address') })
              .layoutWeight(1)
              .height(42)
              .fontSize(14)
              .fontColor(this.palette.ink)
              .placeholderColor(this.palette.inkTertiary)
              .backgroundColor(this.palette.surface)
              .borderRadius(12)
              .border({ width: 0.5, color: this.palette.border })
              .onChange((v: string) => {
                this.viewerEmailInput = v;
                this.errorText = '';
              })
              .onSubmit(() => {
                if (!this.busy && looksLikeValidEmail(this.viewerEmailInput)) {
                  this.addEmailViewer();
                }
              })

            Button(L('Add'))
              .height(42)
              .padding({ left: 16, right: 16 })
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(12)
              .enabled(!this.busy && looksLikeValidEmail(this.viewerEmailInput))
              .onClick(() => {
                this.addEmailViewer();
              })
          }
          .width('100%')

          // Viewer access asks (indented padding({ left: 42 }), calm 0.5vp palette.border card without orange warning border!)
          if ((this.effectivePublishInfo()?.asks.length ?? 0) > 0) {
            Column() {
              ForEach(
                this.effectivePublishInfo()?.asks ?? [],
                (ask: PublishedViewerDto, idx: number) => {
                  Column({ space: 10 }) {
                    if (idx > 0) {
                      Divider()
                        .color(this.palette.borderSubtle)
                        .strokeWidth(0.5)
                        .margin({ left: 42 })
                    }
                    Row({ space: 10 }) {
                      SheetPersonAvatar({
                        name: ask.name.length > 0 ? ask.name : ask.email,
                        avatarUrl: ask.avatarUrl,
                        seed: ask.viewerId,
                        sizeVp: 32,
                        palette: this.palette,
                      })

                      Column({ space: 2 }) {
                        Text(ask.name.length > 0 ? ask.name : ask.email)
                          .fontSize(14)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(this.palette.ink)
                        if (ask.provider.length > 0 || (ask.name.length > 0 && ask.accountHint.length > 0)) {
                          Text(
                            [ask.provider, ask.name.length > 0 ? ask.accountHint : '']
                              .filter((s: string) => s.length > 0)
                              .join(' · ')
                          )
                            .fontSize(12)
                            .fontColor(this.palette.inkSecondary)
                        }
                        Text(L('Asks to view'))
                          .fontSize(12)
                          .fontColor(this.palette.inkSecondary)
                      }
                      .layoutWeight(1)
                      .alignItems(HorizontalAlign.Start)
                    }
                    .width('100%')

                    Row({ space: 8 }) {
                      Button(L('publish.decline'))
                        .layoutWeight(1)
                        .height(34)
                        .fontSize(13)
                        .fontWeight(FontWeight.Medium)
                        .backgroundColor(this.palette.surfaceElevated)
                        .fontColor(this.palette.ink)
                        .borderRadius(9)
                        .enabled(!this.busy)
                        .onClick(() => {
                          this.answerViewerAsk(ask, false);
                        })
                      Button(L('Allow'))
                        .layoutWeight(1)
                        .height(34)
                        .fontSize(13)
                        .fontWeight(FontWeight.Medium)
                        .backgroundColor(this.palette.brandAccent)
                        .fontColor('#FFFFFF')
                        .borderRadius(9)
                        .enabled(!this.busy)
                        .onClick(() => {
                          this.answerViewerAsk(ask, true);
                        })
                    }
                    .width('100%')
                    .padding({ left: 42 })
                  }
                  .width('100%')
                  .padding(14)
                },
                (ask: PublishedViewerDto) => `pask-${ask.viewerId}`
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.border })
          }

          // People list card: always starts with "%@ (you) · Owner", followed by added viewers
          Column() {
            Row({ space: 10 }) {
              SheetPersonAvatar({
                name: this.ownerDisplayName(),
                avatarUrl: AppStore.instance.world.status.accountAvatarUrl,
                seed: AppStore.instance.world.status.ownerId,
                sizeVp: 34,
                palette: this.palette,
              })

              Text(L('%@ (you)', this.ownerDisplayName()))
                .fontSize(14)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .layoutWeight(1)

              Text(L('Owner'))
                .fontSize(12.5)
                .fontColor(this.palette.inkSecondary)
            }
            .width('100%')
            .constraintSize({ minHeight: 54 })
            .padding({ left: 14, right: 14, top: 8, bottom: 8 })
            .alignItems(VerticalAlign.Center)

            ForEach(
              this.effectivePublishInfo()?.viewers ?? [],
              (v: PublishedViewerDto) => {
                Column() {
                  Divider()
                    .color(this.palette.borderSubtle)
                    .strokeWidth(0.5)
                    .margin({ left: 58 })
                  Row({ space: 10 }) {
                    SheetPersonAvatar({
                      name: v.name.length > 0 ? v.name : v.email,
                      avatarUrl: v.avatarUrl,
                      seed: v.viewerId,
                      sizeVp: 34,
                      palette: this.palette,
                    })

                    Column({ space: 2 }) {
                      Text(v.name.length > 0 ? v.name : v.email)
                        .fontSize(14)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.palette.ink)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                        .ellipsisMode(EllipsisMode.CENTER)
                      if (v.name.length > 0 && v.email.length > 0) {
                        Text(v.email)
                          .fontSize(11.5)
                          .fontColor(this.palette.inkTertiary)
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                          .ellipsisMode(EllipsisMode.CENTER)
                      }
                      Text(this.viewerSeenStatusText(v))
                        .fontSize(12)
                        .fontColor(this.palette.inkSecondary)
                    }
                    .layoutWeight(1)
                    .alignItems(HorizontalAlign.Start)

                    Text(L('Remove'))
                      .fontSize(13)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.inkSecondary)
                      .padding({ left: 8, right: 4, top: 6, bottom: 6 })
                      .onClick(() => {
                        this.removeViewer(v);
                      })
                  }
                  .width('100%')
                  .constraintSize({ minHeight: 56 })
                  .padding({ left: 14, right: 14, top: 8, bottom: 8 })
                  .alignItems(VerticalAlign.Center)
                }
              },
              (v: PublishedViewerDto) => `pview-${v.viewerId}-${v.lastViewedAtSec}-${v.avatarUrl}`
            )
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(16)
          .border({ width: 0.5, color: this.palette.border })
        }
        .width('100%')
      }

      // Calm neutral palette.surface grouped card for newerTurns Update + Stop Sharing + "As of %@" footer
      Column({ space: 7 }) {
        Column() {
          if (
            this.effectivePublishInfo()?.newerTurns !== null &&
            this.effectivePublishInfo()?.newerTurns !== undefined
          ) {
            Row({ space: 10 }) {
              Text(L('publish.update'))
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.brandAccent)

              Blank()

              if (this.busy) {
                LoadingProgress()
                  .width(16)
                  .height(16)
                  .color(this.palette.inkSecondary)
              } else {
                Text(
                  (this.effectivePublishInfo()?.newerTurns ?? 0) > 0
                    ? L('%lld new turns since', this.effectivePublishInfo()?.newerTurns ?? 0)
                    : L('The conversation changed since')
                )
                  .fontSize(12.5)
                  .fontColor(this.palette.inkSecondary)
              }
            }
            .width('100%')
            .height(48)
            .padding({ left: 14, right: 14 })
            .alignItems(VerticalAlign.Center)
            .opacity(this.busy ? 0.55 : 1.0)
            .onClick(() => {
              if (!this.busy) {
                this.createOrUpdateWebPage();
              }
            })

            if (!this.confirmUnpublishOpen) {
              Divider()
                .color(this.palette.borderSubtle)
                .strokeWidth(0.5)
                .margin({ left: 14 })
            }
          }

          if (!this.confirmUnpublishOpen) {
            Row() {
              Text(L('Stop Sharing…'))
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.danger)
              Blank()
            }
            .width('100%')
            .height(48)
            .padding({ left: 14, right: 14 })
            .alignItems(VerticalAlign.Center)
            .opacity(this.busy ? 0.55 : 1.0)
            .onClick(() => {
              if (!this.busy) {
                triggerLightHaptic();
                this.confirmUnpublishOpen = true;
              }
            })
          }
        }
        .width('100%')
        .backgroundColor(this.palette.surface)
        .borderRadius(16)
        .border({ width: 0.5, color: this.palette.border })

        if (this.confirmUnpublishOpen) {
          Column({ space: 10 }) {
            Text(L('Stop sharing?'))
              .fontSize(14.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.danger)
            Text(
              L(
                'The link stops working and the copy on the server is deleted. What people already saw or saved can’t be taken back. Sharing again makes a new link.'
              )
            )
              .fontSize(12.5)
              .lineHeight(18)
              .fontColor(this.palette.inkSecondary)
            Row({ space: 8 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.surface)
                .fontColor(this.palette.ink)
                .borderRadius(10)
                .onClick(() => {
                  this.confirmUnpublishOpen = false;
                })
              Button(L('publish.stop'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.danger)
                .fontColor('#FFFFFF')
                .borderRadius(10)
                .enabled(!this.busy)
                .onClick(() => {
                  this.confirmUnpublishNow();
                })
            }
            .width('100%')
          }
          .width('100%')
          .padding(14)
          .backgroundColor(this.palette.dangerSoft)
          .borderRadius(16)
          .alignItems(HorizontalAlign.Start)
        }

        if (this.resolveAsOfText(this.effectivePublishInfo()).length > 0) {
          Text(L('As of %@', this.resolveAsOfText(this.effectivePublishInfo())))
            .fontSize(11.5)
            .fontColor(this.palette.inkTertiary)
            .padding({ left: 4 })
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }

    if (this.errorText.length > 0) {
      Text(this.errorText)
        .fontSize(12.5)
        .fontColor(this.palette.danger)
    }
  }
}
