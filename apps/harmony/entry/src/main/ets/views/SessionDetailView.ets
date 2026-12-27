// Full Rich SessionDetailView, File/Folder/Attachment Route Viewers, Persistent Drafts & Quoting,
// Inline Expandable Tool Timeline with ANSI SGR & Unified Diff Rendering,
// BackgroundTasksSheet, QueuedStreamBar, Collaborator Proposals, and Multi-Step Runtime Requests.

import { util } from '@kit.ArkTS';
import { webview } from '@kit.ArkWeb';
import { image } from '@kit.ImageKit';
import {
  AgentLogoView,
  copyTextToClipboard,
  EnvironmentBadgeView,
  HermeshMarkView,
  HermeshPalette,
  HermeshSymbol,
  LIGHT_PALETTE,
  MovingMarkView,
  SessionFileIconView,
  SharedGitDeliveryGlyphView,
  triggerLightHaptic,
} from '../design/Theme';
import {
  ArchiveCheckResultDto,
  AttachmentRefDto,
  BackgroundTaskDto,
  base64Decode,
  codingAgentTitle,
  ComposerCatalogDto,
  ComposerModelDto,
  ComposerProviderDto,
  ComposerReasoningChoiceDto,
  DeliverableItemDto,
  DiffFile,
  DiffHunk,
  DiffLine,
  FailedWorkspaceSwitchDto,
  kitL,
  L,
  maskSecrets,
  MessageProposalDto,
  MessageQuoteDto,
  parseTerminalLines,
  parseUnifiedDiff,
  PlanReviewDetailDto,
  QuestionStepAnswerInputDto,
  QueuedRunDto,
  RichPendingRequestDto,
  RichQuestionOptionDto,
  RichQuestionStepDto,
  RichSessionDetailDto,
  RichSessionFailureBannerDto,
  RichTranscriptStepDto,
  SCRATCH_PROJECT,
  SecretInputDetailDto,
  SessionFileDetailDto,
  SessionFolderEntryDto,
  SessionFolderViewDto,
  sessionsL,
  SessionTreeRowDto,
  SessionViewerPresenceDto,
  SettledQuestionChoiceDto,
  SettledQuestionRowDto,
  StartRichSessionParamsDto,
  StreamHandle,
  stripTerminalEscapes,
  TerminalColor,
  TerminalLine,
  TerminalSpan,
  TodoStepView,
  ToolApprovalDetailDto,
  ToolCallDetailDto,
  TransientRetryDto,
  WorkspaceDetailItemDto,
} from '../gen/hermesh_sdk';
import {
  AppRouteEntry,
  AppStore,
  ComposerDraftDto,
  createRouteEntry,
  createSheetEntry,
  PickedLocalFileDto,
} from '../model/AppModel';
import { MarkdownView } from '../render/MarkdownView';
import { HighlightedCode, HighlightToken, RenderBridgeManager } from '../render/RenderEngines';

interface NumberedCodeLine {
  lineNo: number;
  text: string;
  highlighted: boolean;
  tokens: Array<HighlightToken>;
}

interface RuntimeModeSpec {
  id: string;
  labelKey: string;
  hintKey: string;
}

interface RememberedComposerChoice {
  providerId?: string;
  modelSlug?: string;
  reasoningEffort?: string;
  runtimeMode?: string;
}

interface PendingCrossProviderSwitch {
  providerId: string;
  modelSlug: string;
  effort: string;
  fromName: string;
  toName: string;
}

interface GitQuickActionSpec {
  id: string;
  titleKey: string;
  askKey: string;
}

const RUNTIME_MODES: Array<RuntimeModeSpec> = [
  {
    id: 'supervised',
    labelKey: 'Supervised',
    hintKey: 'Asks before each file change, command or outside tool',
  },
  {
    id: 'auto_edits',
    labelKey: 'Auto-Accept Edits',
    hintKey: 'Changes files in the project; asks before commands and sensitive files',
  },
  {
    id: 'auto',
    labelKey: 'Smart Auto',
    hintKey: 'Changes files and runs routine builds and tests; asks before risky steps',
  },
  {
    id: 'full_access',
    labelKey: 'Full Access',
    hintKey: 'Does anything, within the machine’s limit',
  },
];

const AVATAR_COLORS: Array<string> = [
  '#2563EB',
  '#4F46E5',
  '#7C3AED',
  '#DB2777',
  '#D97706',
  '#0891B2',
  '#16A34A',
  '#854D0E',
];

function formatByteCount(bytes: number): string {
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

function fileBaseNameOf(path: string): string {
  const clean = path.replace(/[\\/]+$/, '');
  const parts = clean.split(/[\\/]/);
  const last = parts.length > 0 ? parts[parts.length - 1] : '';
  return last.length > 0 ? last : path;
}

function fileDirOf(path: string): string {
  const idx = path.lastIndexOf('/');
  return idx > 0 ? path.slice(0, idx) : '';
}

function fileExtLang(path: string): string {
  const base = fileBaseNameOf(path);
  const dot = base.lastIndexOf('.');
  if (dot > 0 && dot + 1 < base.length) {
    return base.slice(dot + 1).toLowerCase();
  }
  return base.toLowerCase();
}

function fileNameStemPart(name: string): string {
  const base = fileBaseNameOf(name);
  const dot = base.lastIndexOf('.');
  if (dot > 0 && dot < base.length - 1) {
    return base.slice(0, dot);
  }
  return base;
}

function fileNameExtPart(name: string): string {
  const base = fileBaseNameOf(name);
  const dot = base.lastIndexOf('.');
  if (dot > 0 && dot < base.length - 1) {
    return base.slice(dot);
  }
  return '';
}

function deliverableWellBgHex(kind: string, isDark: boolean): string {
  if (kind === 'html') {
    return isDark ? '#24F78C45' : '#1CD4590F';
  }
  if (kind === 'md') {
    return isDark ? '#2478B8FF' : '#1C2E69C4';
  }
  if (kind === 'pdf') {
    return isDark ? '#24F06B73' : '#1CCF333D';
  }
  return isDark ? '#24B58AF2' : '#1C7D45C4';
}

function isRasterImagePathOrMime(name: string, mime: string): boolean {
  const lowerMime = mime.toLowerCase();
  if (lowerMime.startsWith('image/') && !lowerMime.includes('svg')) {
    return true;
  }
  const lower = name.toLowerCase();
  return (
    lower.endsWith('.png') ||
    lower.endsWith('.jpg') ||
    lower.endsWith('.jpeg') ||
    lower.endsWith('.gif') ||
    lower.endsWith('.webp') ||
    lower.endsWith('.bmp')
  );
}

function isMarkdownPath(name: string): boolean {
  const lower = name.toLowerCase();
  return lower.endsWith('.md') || lower.endsWith('.markdown');
}

function isHtmlPathOrMime(name: string, mime: string): boolean {
  const lowerMime = mime.toLowerCase();
  if (lowerMime.includes('text/html') || lowerMime.includes('application/xhtml')) {
    return true;
  }
  const lower = name.toLowerCase();
  return lower.endsWith('.html') || lower.endsWith('.htm');
}

function isSvgPathOrMime(name: string, mime: string): boolean {
  const lowerMime = mime.toLowerCase();
  if (lowerMime.includes('image/svg')) {
    return true;
  }
  return name.toLowerCase().endsWith('.svg');
}

function runtimeModeRank(mode: string): number {
  const norm = mode.trim().toLowerCase();
  if (norm === 'supervised') return 0;
  if (norm === 'auto_edits') return 1;
  if (norm === 'auto') return 2;
  if (norm === 'full_access') return 3;
  return 2;
}

function isRuntimeModeWithinCeiling(mode: string, maxMode: string): boolean {
  const cleanMax = maxMode.trim().toLowerCase();
  if (cleanMax.length === 0 || cleanMax === 'unspecified') {
    return true;
  }
  return runtimeModeRank(mode) <= runtimeModeRank(cleanMax);
}

function clampRuntimeModeToCeiling(mode: string, maxMode: string): string {
  const clean = mode.trim().toLowerCase();
  const base =
    clean === 'supervised' || clean === 'auto_edits' || clean === 'auto' || clean === 'full_access'
      ? clean
      : 'auto';
  if (isRuntimeModeWithinCeiling(base, maxMode)) {
    return base;
  }
  const cleanMax = maxMode.trim().toLowerCase();
  if (
    cleanMax === 'supervised' ||
    cleanMax === 'auto_edits' ||
    cleanMax === 'auto' ||
    cleanMax === 'full_access'
  ) {
    return cleanMax;
  }
  return 'auto';
}

function runtimeModeHint(mode: string): string {
  const norm = mode.trim().toLowerCase();
  if (norm === 'supervised') return L('Asks before each file change, command or outside tool');
  if (norm === 'auto_edits') return L('Changes files in the project; asks before commands and sensitive files');
  if (norm === 'full_access') return L('Does anything, within the machine’s limit');
  return L('Changes files and runs routine builds and tests; asks before risky steps');
}

function effortDisplayTitle(id: string, fallback: string = ''): string {
  const clean = id.trim().toLowerCase();
  if (clean === 'minimal') return L('Minimal');
  if (clean === 'low') return L('Low');
  if (clean === 'medium') return L('Medium');
  if (clean === 'high') return L('High');
  if (clean === 'xhigh') return L('Extra High');
  if (clean === 'max') return L('Max');
  return fallback.length > 0 ? fallback : id;
}

function formatElapsedDurationSec(totalSec: number): string {
  const safe = Math.max(0, Math.floor(totalSec));
  if (safe < 60) {
    return `${safe}s`;
  }
  const mins = Math.floor(safe / 60);
  const secs = safe % 60;
  if (mins < 60) {
    return secs > 0 ? `${mins}m ${secs}s` : `${mins}m`;
  }
  const hrs = Math.floor(mins / 60);
  const remMins = mins % 60;
  return remMins > 0 ? `${hrs}h ${remMins}m` : `${hrs}h`;
}

function byteToHex2(n: number): string {
  const clamped = Math.max(0, Math.min(255, Math.round(n)));
  const hex = clamped.toString(16).toUpperCase();
  return hex.length === 1 ? `0${hex}` : hex;
}

function applyAlphaToHex(hexColor: string, alphaHex: string): string {
  if (hexColor.startsWith('#') && hexColor.length === 7) {
    return `#${alphaHex}${hexColor.slice(1)}`;
  }
  return hexColor;
}

function resolveTerminalSpanColor(
  c: TerminalColor | null,
  diffKind: string | null,
  dim: boolean,
  isDark: boolean,
  defaultHex: string
): string {
  let baseHex = defaultHex;
  if (c !== null) {
    if (c.kind === 'gray') {
      baseHex = isDark ? '#A3A19A' : '#595853';
    } else if (c.kind === 'red') {
      baseHex = isDark ? '#F87171' : '#DC2626';
    } else if (c.kind === 'green') {
      baseHex = isDark ? '#4ADE80' : '#16A34A';
    } else if (c.kind === 'yellow') {
      baseHex = isDark ? '#FBBF24' : '#CA8A04';
    } else if (c.kind === 'blue') {
      baseHex = isDark ? '#60A5FA' : '#2563EB';
    } else if (c.kind === 'magenta') {
      baseHex = isDark ? '#C084FC' : '#9333EA';
    } else if (c.kind === 'cyan') {
      baseHex = isDark ? '#22D3EE' : '#0891B2';
    } else if (c.kind === 'fg') {
      baseHex = isDark ? '#F3F2EE' : '#171717';
    } else if (c.kind === 'rgb') {
      const r = c.r ?? 160;
      const g = c.g ?? 160;
      const b = c.b ?? 160;
      baseHex = `#${byteToHex2(r)}${byteToHex2(g)}${byteToHex2(b)}`;
    }
  } else if (diffKind === 'add') {
    baseHex = isDark ? '#4ADE80' : '#16A34A';
  } else if (diffKind === 'del') {
    baseHex = isDark ? '#F87171' : '#DC2626';
  } else if (diffKind === 'hunk') {
    baseHex = isDark ? '#22D3EE' : '#0891B2';
  } else if (diffKind === 'meta') {
    baseHex = isDark ? '#6E6D67' : '#8E8C84';
  }
  return dim ? applyAlphaToHex(baseHex, '99') : baseHex;
}

function resolveTerminalLineBg(diffKind: string | null, isDark: boolean): string {
  if (diffKind === 'add') {
    return isDark ? '#1F4ADE80' : '#1416A34A';
  }
  if (diffKind === 'del') {
    return isDark ? '#1FF87171' : '#14DC2626';
  }
  return 'transparent';
}

function buildSandboxedWebIntercept(
  event: OnInterceptRequestEvent | undefined,
  bodyText: string,
  isSvg: boolean
): WebResourceResponse | null {
  if (!event) {
    return null;
  }
  const reqUrl = event.request.getRequestUrl();
  if (reqUrl === 'https://sandbox.invalid/preview' || reqUrl === 'https://sandbox.invalid/preview/') {
    const resp = new WebResourceResponse();
    resp.setResponseData(bodyText);
    resp.setResponseEncoding('utf-8');
    resp.setResponseMimeType(isSvg ? 'image/svg+xml' : 'text/html');
    resp.setResponseCode(200);
    resp.setReasonMessage('OK');
    return resp;
  }
  const blocked = new WebResourceResponse();
  blocked.setResponseData('');
  blocked.setResponseEncoding('utf-8');
  blocked.setResponseMimeType('text/plain');
  blocked.setResponseCode(403);
  blocked.setReasonMessage('Blocked');
  return blocked;
}

@Component
struct AnsiTerminalTextView {
  @Prop rawText: string = '';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;
  @Prop forceDark: boolean = false;
  @Prop fontSizeVp: number = 11.5;

  private effectiveDark(): boolean {
    return this.forceDark || this.palette.isDark;
  }

  private defaultFg(): string {
    if (this.forceDark) {
      return '#D6D5CE';
    }
    return this.palette.inkSecondary;
  }

  private parsedLines(): Array<TerminalLine> {
    const masked = maskSecrets(this.rawText);
    return parseTerminalLines(masked);
  }

  build() {
    if (this.rawText.length > 32768) {
      Text(stripTerminalEscapes(maskSecrets(this.rawText)))
        .fontFamily('monospace')
        .fontSize(this.fontSizeVp)
        .lineHeight(Math.round(this.fontSizeVp * 1.48))
        .fontColor(this.defaultFg())
        .width('100%')
        .copyOption(CopyOptions.LocalDevice)
    } else {
      Column({ space: 1 }) {
        ForEach(
          this.parsedLines(),
          (ln: TerminalLine, lIdx: number) => {
            Text() {
              ForEach(
                ln.spans,
                (sp: TerminalSpan, sIdx: number) => {
                  Span(sp.text.length > 0 ? sp.text : lIdx < this.parsedLines().length - 1 && ln.spans.length === 1 ? ' ' : '')
                    .fontColor(
                      resolveTerminalSpanColor(
                        sp.style !== null ? sp.style.color : null,
                        ln.diff,
                        sp.style !== null && sp.style.dim,
                        this.effectiveDark(),
                        this.defaultFg()
                      )
                    )
                    .fontWeight(sp.style !== null && sp.style.bold ? FontWeight.Bold : FontWeight.Regular)
                    .fontStyle(sp.style !== null && sp.style.italic ? FontStyle.Italic : FontStyle.Normal)
                    .decoration({
                      type:
                        sp.style !== null && sp.style.underline
                          ? TextDecorationType.Underline
                          : TextDecorationType.None,
                    })
                },
                (_sp: TerminalSpan, sIdx: number) => `ts-${lIdx}-${sIdx}`
              )
            }
            .fontFamily('monospace')
            .fontSize(this.fontSizeVp)
            .lineHeight(Math.round(this.fontSizeVp * 1.48))
            .width('100%')
            .backgroundColor(resolveTerminalLineBg(ln.diff, this.effectiveDark()))
            .copyOption(CopyOptions.LocalDevice)
          },
          (_ln: TerminalLine, lIdx: number) => `tl-${lIdx}-${this.rawText.length}-${this.forceDark}`
        )
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
  }
}

function decodeUtf8Safe(bytes: Uint8Array): string | null {
  if (bytes.byteLength === 0) {
    return '';
  }
  const checkLen = Math.min(bytes.byteLength, 4096);
  for (let i = 0; i < checkLen; i++) {
    if (bytes[i] === 0) {
      return null;
    }
  }
  try {
    const dec = new util.TextDecoder('utf-8');
    return dec.decodeToString(bytes);
  } catch {
    return null;
  }
}

function avatarColorForSeed(seed: string): string {
  let sum = 0;
  for (let i = 0; i < seed.length; i++) {
    sum = (sum * 31 + seed.charCodeAt(i)) & 0xffff;
  }
  return AVATAR_COLORS[sum % AVATAR_COLORS.length];
}

function avatarInitialForName(name: string): string {
  const trimmed = name.trim();
  if (trimmed.length === 0) {
    return '?';
  }
  return trimmed.slice(0, 1).toUpperCase();
}

function runtimeModeTitle(mode: string): string {
  const norm = mode.trim().toLowerCase();
  if (norm === 'supervised') return L('Supervised');
  if (norm === 'auto_edits') return L('Auto-Accept Edits');
  if (norm === 'full_access') return L('Full Access');
  return L('Smart Auto');
}

function resolveSessionMachineId(propMachineId: string, sessionId: string): string {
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

@Component
struct VectorChoiceIndicator {
  @Prop selected: boolean = false;
  @Prop multiSelect: boolean = false;
  @Prop accentHex: string = '#3D5BFF';
  @Prop borderHex: string = '#8E8E93';

  build() {
    if (this.multiSelect) {
      if (this.selected) {
        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'checkmark',
            sizeVp: 11.5,
            color: '#FFFFFF',
            strokeWidth: 2.4,
          })
        }
        .width(18)
        .height(18)
        .borderRadius(5)
        .backgroundColor(this.accentHex)
      } else {
        Row()
          .width(18)
          .height(18)
          .borderRadius(5)
          .border({ width: 1.5, color: this.borderHex })
      }
    } else {
      if (this.selected) {
        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'checkmark',
            sizeVp: 11,
            color: '#FFFFFF',
            strokeWidth: 2.4,
          })
        }
        .width(18)
        .height(18)
        .borderRadius(9)
        .backgroundColor(this.accentHex)
      } else {
        Row()
          .width(18)
          .height(18)
          .borderRadius(9)
          .border({ width: 1.5, color: this.borderHex })
      }
    }
  }
}

@Component
struct UnifiedDiffFileCard {
  @Prop diffFile: DiffFile = {
    path: '',
    insertions: 0,
    deletions: 0,
    binary: false,
    hunks: [],
  };
  @Prop showHeader: boolean = true;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  build() {
    Column({ space: 4 }) {
      if (this.showHeader && this.diffFile.path.length > 0) {
        Row({ space: 8 }) {
          SessionFileIconView({
            name: this.diffFile.path,
            isDir: false,
            sizeVp: 15,
            isDark: this.palette.isDark,
          })
          Text(this.diffFile.path)
            .fontFamily('monospace')
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
          if (this.diffFile.insertions > 0) {
            Text(`+${this.diffFile.insertions}`)
              .fontFamily('monospace')
              .fontSize(11.5)
              .fontColor(this.palette.gitAdd)
          }
          if (this.diffFile.deletions > 0) {
            Text(`−${this.diffFile.deletions}`)
              .fontFamily('monospace')
              .fontSize(11.5)
              .fontColor(this.palette.gitDel)
          }
        }
        .width('100%')
        .padding({ left: 10, right: 10, top: 8, bottom: 6 })
        .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })
      }

      if (this.diffFile.binary) {
        Text(L('A binary file'))
          .fontSize(12)
          .fontColor(this.palette.inkSecondary)
          .padding(10)
      } else {
        Scroll() {
          Column({ space: 1 }) {
            ForEach(
              this.diffFile.hunks,
              (hunk: DiffHunk, hIdx: number) => {
                Column({ space: 1 }) {
                  Text(hunk.header)
                    .fontFamily('monospace')
                    .fontSize(11)
                    .fontColor(this.palette.inkTertiary)
                    .padding({ left: 10, right: 10, top: 4, bottom: 3 })

                  ForEach(
                    hunk.lines,
                    (ln: DiffLine, lIdx: number) => {
                      Row({ space: 8 }) {
                        Text(
                          ln.new !== undefined
                            ? `${ln.new}`
                            : ln.old !== undefined
                              ? `${ln.old}`
                              : ''
                        )
                          .width(34)
                          .textAlign(TextAlign.End)
                          .fontFamily('monospace')
                          .fontSize(11)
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
                          .fontFamily('monospace')
                          .fontSize(11.5)
                          .fontColor(
                            ln.kind === 'added'
                              ? this.palette.diffAddFg
                              : ln.kind === 'removed'
                                ? this.palette.diffDelFg
                                : this.palette.ink
                          )
                      }
                      .padding({ left: 6, right: 12, top: 1.5, bottom: 1.5 })
                      .backgroundColor(
                        ln.kind === 'added'
                          ? this.palette.diffAddBg
                          : ln.kind === 'removed'
                            ? this.palette.diffDelBg
                            : 'transparent'
                      )
                    },
                    (_ln: DiffLine, lIdx: number) => `dl-${hIdx}-${lIdx}`
                  )
                }
                .alignItems(HorizontalAlign.Start)
              },
              (_h: DiffHunk, hIdx: number) => `hk-${hIdx}`
            )
          }
          .alignItems(HorizontalAlign.Start)
          .padding({ top: 4, bottom: 6 })
        }
        .scrollable(ScrollDirection.Horizontal)
        .align(Alignment.TopStart)
        .width('100%')
      }
    }
    .width('100%')
    .backgroundColor(this.palette.surfaceCode)
    .borderRadius(10)
    .border({ width: 0.5, color: this.palette.border })
    .alignItems(HorizontalAlign.Start)
  }
}

@Component
export struct SessionDetailView {
  @Prop machineId: string = '';
  @Prop @Watch('onSessionPropChanged') sessionId: string = '';
  @Prop showBackButton: boolean = true;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State detail: RichSessionDetailDto | null = null;
  @State syncText: string = AppStore.instance.syncText;
  @State syncOffline: boolean = AppStore.instance.syncOffline;
  @State sidebarExpanded: boolean = AppStore.instance.isSidebarExpanded();
  @State railVisible: boolean = AppStore.instance.isRailVisible();
  @State attentionBadgeCount: number = AppStore.instance.attentionCount();
  @State isDemoMode: boolean = AppStore.instance.isDemo;
  @State liveNowSec: number = Math.floor(Date.now() / 1000);

  @State pendingMigrationPref: string = '';
  @State loadingEarlier: boolean = false;
  @State abortingMigration: boolean = false;
  @State expandedStepIds: Array<string> = [];
  @State syncedMigrationStepIds: Array<string> = [];
  @State syncingMigrationStepId: string = '';
  @State copiedReplyStepId: string = '';
  @State flashedItemId: string = '';
  @State reasoningExpanded: boolean = false;

  // Header More Popover & Action Modals (Rename / Archive / Delete / Remove Share / Git Popover)
  @State moreMenuOpen: boolean = false;
  @State gitPopoverOpen: boolean = false;
  @State gitActionsExpanded: boolean = false;
  @State failureDetailsExpanded: boolean = false;
  @State renameModalOpen: boolean = false;
  @State renameDraft: string = '';
  @State archiveCheck: ArchiveCheckResultDto | null = null;
  @State archiveModalOpen: boolean = false;
  @State archiveDeleteFiles: boolean = false;
  @State deleteModalOpen: boolean = false;
  @State removeShareModalOpen: boolean = false;
  @State actionModalBusy: boolean = false;

  // Mid-Session Catalog, Model / Effort Switcher & Runtime Mode
  @State catalog: ComposerCatalogDto | null = null;
  @State selectedProviderId: string = '';
  @State selectedModelSlug: string = '';
  @State selectedEffort: string = '';
  @State maxRuntimeMode: string = '';
  @State modelSheetOpen: boolean = false;
  @State modelSearchQuery: string = '';
  @State pendingProviderSwitch: PendingCrossProviderSwitch | null = null;

  // Persistent composer draft state & image thumbnails
  @State composerText: string = '';
  @State planMode: boolean = false;
  @State runtimeMode: string = 'auto';
  @State draftQuotes: Array<MessageQuoteDto> = [];
  @State draftAttachments: Array<AttachmentRefDto> = [];
  @State attachmentThumbMap: Record<string, image.PixelMap> = {};
  @State attachmentThumbVersion: number = 0;
  @State uploadingCount: number = 0;
  @State sendingMessage: boolean = false;
  @State attachSheetOpen: boolean = false;
  @State quotesListExpanded: boolean = false;
  @State inlinePromptFocused: boolean = false;

  // Mark / Quote note modal
  @State markModalOpen: boolean = false;
  @State markTargetQuote: MessageQuoteDto | null = null;
  @State markEditIndex: number = -1;
  @State markNoteDraft: string = '';

  // Inline Tool Expansion & On-Demand Full Blob Cache
  @State expandedToolIds: Array<string> = [];
  @State toolFullInputMap: Record<string, string> = {};
  @State toolFullOutputMap: Record<string, string> = {};
  @State toolBlobLoadingIds: Array<string> = [];
  @State toolBlobFailedIds: Array<string> = [];
  @State copiedToolId: string = '';

  // BackgroundTasksSheet state
  @State bgSheetOpen: boolean = false;
  @State selectedBgTaskId: string = '';
  @State bgFoldRunning: boolean = false;
  @State bgFoldCompleted: boolean = false;
  @State confirmStopAllBg: boolean = false;

  // QueuedStreamBar inline editor state
  @State editingQueueRunId: string = '';
  @State editingQueueText: string = '';
  @State queueBusy: boolean = false;

  // Collaborator Proposals state
  @State expandedProposalId: string = '';
  @State editingProposalId: string = '';
  @State editingProposalRevision: number = 0;
  @State editingProposalText: string = '';
  @State proposalBusyId: string = '';

  // Runtime Request (Multi-step QuestionSteps / PlanReview / SecretInput / ToolApproval) state
  @State activeRequestId: string = '';
  @State questionStepIdx: number = 0;
  @State questionPickedMap: Record<string, Array<string>> = {};
  @State questionCustomMap: Record<string, string> = {};
  @State questionRevealSecret: boolean = false;
  @State approvalScope: string = 'once';
  @State approvalShowingModes: boolean = false;
  @State approvalPickedFullInModes: boolean = false;
  @State approvalModeNotice: string = '';
  @State planRevising: boolean = false;
  @State planFeedbackText: string = '';
  @State secretInputText: string = '';
  @State secretInputRevealed: boolean = false;
  @State requestSubmitting: boolean = false;

  // Rewind / Fork modal state
  @State rewindModalOpen: boolean = false;
  @State rewindTurnOrdinal: number = 0;
  @State rewindPromptText: string = '';
  @State rewindCheckpointId: string = '';
  @State rewindMode: string = 'conversation_and_code';
  @State rewindBusy: boolean = false;

  // Destructive-guarded Workspace Shell modal state
  @State shellModalOpen: boolean = false;
  @State pendingShellCmd: string = '';
  @State pendingShellDestructive: boolean = false;
  @State shellRawOutput: string = '';
  @State shellRunning: boolean = false;
  @State shellStopped: boolean = false;
  @State shellExitCode: number = 0;
  @State shellStartedAtMs: number = 0;
  @State shellDurationMs: number = 0;
  @State shellSentToChat: boolean = false;

  private subHandle: StreamHandle | null = null;
  private shellHandle: StreamHandle | null = null;
  private storeUnsub: (() => void) | null = null;
  private liveClockTimer: number = -1;
  private boundSessionId: string = '';
  private catalogLoadedForKey: string = '';
  private runtimeModeUserPicked: boolean = false;
  private initialScrolledSessionId: string = '';
  private readonly thumbInFlight: Set<string> = new Set<string>();
  private readonly listScroller: Scroller = new Scroller();

  aboutToAppear(): void {
    this.syncFromAppStore();
    this.storeUnsub = AppStore.instance.subscribe(() => {
      this.syncFromAppStore();
    });
    this.liveClockTimer = setInterval(() => {
      if (this.isSessionRunning() || this.bgSheetOpen || this.shellRunning) {
        this.liveNowSec = Math.floor(Date.now() / 1000);
      }
    }, 1000);
    this.bindSession();
  }

  aboutToDisappear(): void {
    if (this.liveClockTimer >= 0) {
      clearInterval(this.liveClockTimer);
      this.liveClockTimer = -1;
    }
    if (this.storeUnsub !== null) {
      this.storeUnsub();
      this.storeUnsub = null;
    }
    if (this.subHandle !== null) {
      this.subHandle.close();
      this.subHandle = null;
    }
    if (this.shellHandle !== null) {
      this.shellHandle.close();
      this.shellHandle = null;
    }
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      eng.stopViewingSession();
    }
    this.boundSessionId = '';
  }

  onSessionPropChanged(): void {
    if (this.sessionId === this.boundSessionId) {
      return;
    }
    this.resetTransientSessionState();
    this.bindSession();
  }

  private resetTransientSessionState(): void {
    if (this.shellHandle !== null) {
      this.shellHandle.close();
      this.shellHandle = null;
    }
    this.moreMenuOpen = false;
    this.gitPopoverOpen = false;
    this.gitActionsExpanded = false;
    this.failureDetailsExpanded = false;
    this.renameModalOpen = false;
    this.archiveModalOpen = false;
    this.archiveCheck = null;
    this.deleteModalOpen = false;
    this.removeShareModalOpen = false;
    this.modelSheetOpen = false;
    this.modelSearchQuery = '';
    this.pendingProviderSwitch = null;
    this.attachSheetOpen = false;
    this.markModalOpen = false;
    this.rewindModalOpen = false;
    this.shellModalOpen = false;
    this.shellRunning = false;
    this.bgSheetOpen = false;
    this.selectedBgTaskId = '';
    this.confirmStopAllBg = false;
    this.inlinePromptFocused = false;
    this.reasoningExpanded = false;
    this.expandedStepIds = [];
    this.expandedToolIds = [];
    this.toolFullInputMap = {};
    this.toolFullOutputMap = {};
    this.toolBlobLoadingIds = [];
    this.toolBlobFailedIds = [];
    this.editingQueueRunId = '';
    this.editingQueueText = '';
    this.editingProposalId = '';
    this.editingProposalText = '';
    this.catalog = null;
    this.selectedProviderId = '';
    this.selectedModelSlug = '';
    this.selectedEffort = '';
    this.maxRuntimeMode = '';
    this.catalogLoadedForKey = '';
    this.runtimeModeUserPicked = false;
  }

  private effectiveMachineId(): string {
    if (this.detail !== null && this.detail.session !== null && this.detail.session.machineId.length > 0) {
      return this.detail.session.machineId;
    }
    return resolveSessionMachineId(this.machineId, this.sessionId);
  }

  private syncFromAppStore(): void {
    this.syncText = AppStore.instance.syncText;
    this.syncOffline = AppStore.instance.syncOffline;
    this.sidebarExpanded = AppStore.instance.isSidebarExpanded();
    this.railVisible = AppStore.instance.isRailVisible();
    this.attentionBadgeCount = AppStore.instance.attentionCount();
    this.isDemoMode = AppStore.instance.isDemo;
    if (this.sessionId.length > 0) {
      this.pendingMigrationPref = AppStore.instance.getPref(`pendingMigration.${this.sessionId}`, '');
    }
  }

  private noteInteraction(): void {
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      eng.recordSessionInteraction();
    }
  }

  private bindSession(): void {
    if (this.sessionId.length === 0 || this.sessionId === this.boundSessionId) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (this.subHandle !== null) {
      this.subHandle.close();
      this.subHandle = null;
    }
    if (this.boundSessionId.length > 0 && eng !== null) {
      eng.stopViewingSession();
    }
    this.boundSessionId = this.sessionId;
    this.detail = null;
    this.loadDraftFromStore(this.sessionId);
    this.pendingMigrationPref = AppStore.instance.getPref(`pendingMigration.${this.sessionId}`, '');

    if (eng === null) {
      return;
    }
    eng.beginViewingSession(this.sessionId);
    const mid = resolveSessionMachineId(this.machineId, this.sessionId);
    const targetSid = this.sessionId;
    this.subHandle = eng.subscribeRichSessionDetail(mid, targetSid, (d: RichSessionDetailDto) => {
      if (this.sessionId !== targetSid) {
        return;
      }
      const wasNull = this.detail === null;
      this.detail = d;
      this.liveNowSec = Math.floor(Date.now() / 1000);
      this.syncSessionConfigAndCatalog(d);
      this.preloadTranscriptImageThumbs(d);
      if (d.activeBackgroundCount <= 1 && this.confirmStopAllBg) {
        this.confirmStopAllBg = false;
      }
      if (d.pendingRequests.length > 0) {
        const reqId = d.pendingRequests[0].requestId;
        if (reqId !== this.activeRequestId) {
          this.activeRequestId = reqId;
          this.questionStepIdx = 0;
          this.questionPickedMap = {};
          this.questionCustomMap = {};
          this.questionRevealSecret = false;
          this.approvalScope = 'once';
          this.approvalShowingModes = false;
          this.approvalPickedFullInModes = false;
          this.approvalModeNotice = '';
          this.planRevising = false;
          this.planFeedbackText = '';
          this.secretInputText = '';
          this.secretInputRevealed = false;
          this.requestSubmitting = false;
          this.inlinePromptFocused = false;
        }
      } else {
        this.activeRequestId = '';
        this.inlinePromptFocused = false;
      }
      if (wasNull && d.steps.length > 0 && this.initialScrolledSessionId !== targetSid) {
        this.initialScrolledSessionId = targetSid;
        setTimeout(() => {
          this.scrollToTranscriptEnd(false);
        }, 40);
      }
    });
  }

  private scrollToTranscriptEnd(smooth: boolean): void {
    if (this.detail === null) {
      return;
    }
    const totalCount = this.transcriptHeaderCount() + this.detail.steps.length + this.transcriptTrailingCount();
    if (totalCount > 0) {
      this.listScroller.scrollToIndex(totalCount - 1, smooth, ScrollAlign.END);
    }
  }

  private syncSessionConfigAndCatalog(d: RichSessionDetailDto): void {
    const sess = d.session;
    if (sess === null) {
      return;
    }
    if (this.selectedProviderId.length === 0 && sess.agent.length > 0) {
      this.selectedProviderId = sess.agent;
    }
    if (!this.runtimeModeUserPicked) {
      const savedSessionMode = AppStore.instance.getPref(`session.runtimeMode.${sess.sessionId}`, '');
      if (savedSessionMode.length > 0) {
        this.runtimeMode = clampRuntimeModeToCeiling(savedSessionMode, this.maxRuntimeMode);
      } else {
        const pid = sess.projectId.length > 0 ? sess.projectId : SCRATCH_PROJECT;
        const rawChoice = AppStore.instance.getPref(`composer.choice.${sess.machineId}.${pid}`, '');
        if (rawChoice.length > 0) {
          try {
            const parsed = JSON.parse(rawChoice) as RememberedComposerChoice;
            if (parsed.runtimeMode !== undefined && parsed.runtimeMode.length > 0) {
              this.runtimeMode = clampRuntimeModeToCeiling(parsed.runtimeMode, this.maxRuntimeMode);
            }
          } catch {
            // Ignore malformed remembered choice
          }
        }
      }
    }
    const catKey = `${sess.machineId}:${sess.projectId}:${sess.isHer}`;
    if (this.catalogLoadedForKey !== catKey && sess.machineId.length > 0) {
      this.catalogLoadedForKey = catKey;
      this.fetchComposerCatalog(sess.machineId, sess.projectId, sess.isHer, sess.sessionId);
    }
  }

  private async fetchComposerCatalog(mid: string, projectId: string, isHer: boolean, forSid: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || mid.length === 0) {
      return;
    }
    try {
      const cat = await eng.getComposerCatalog(mid, projectId, isHer, false);
      if (this.sessionId !== forSid) {
        return;
      }
      this.catalog = cat;
      this.maxRuntimeMode = cat.maxRuntimeMode;
      if (this.selectedProviderId.length === 0) {
        this.selectedProviderId = cat.selectedProviderId;
      }
      const sessModelLabel = this.detail?.session?.model ?? '';
      if (this.selectedModelSlug.length === 0) {
        let matchedSlug = '';
        for (let p = 0; p < cat.providers.length; p++) {
          if (cat.providers[p].instanceId === this.selectedProviderId) {
            const models = cat.providers[p].models;
            for (let m = 0; m < models.length; m++) {
              if (
                models[m].slug === sessModelLabel ||
                models[m].name === sessModelLabel ||
                models[m].shortName === sessModelLabel
              ) {
                matchedSlug = models[m].slug;
                break;
              }
            }
            if (matchedSlug.length === 0 && cat.providers[p].defaultModelSlug.length > 0) {
              matchedSlug = cat.providers[p].defaultModelSlug;
            }
            break;
          }
        }
        this.selectedModelSlug = matchedSlug.length > 0 ? matchedSlug : cat.selectedModelSlug;
      }
      if (this.selectedEffort.length === 0) {
        this.selectedEffort = cat.selectedReasoningEffort;
      }
      const savedSessionMode = AppStore.instance.getPref(`session.runtimeMode.${forSid}`, '');
      if (!this.runtimeModeUserPicked && savedSessionMode.length === 0 && cat.defaultRuntimeMode.length > 0) {
        this.runtimeMode = clampRuntimeModeToCeiling(cat.defaultRuntimeMode, cat.maxRuntimeMode);
      } else {
        this.runtimeMode = clampRuntimeModeToCeiling(this.runtimeMode, cat.maxRuntimeMode);
      }
    } catch {
      // Offline machine uses cached world agents
    }
  }

  private loadDraftFromStore(sid: string): void {
    const d = AppStore.instance.getComposerDraft(sid);
    this.composerText = d.text;
    this.planMode = d.planMode;
    this.draftQuotes = d.quotes.slice();
    this.draftAttachments = d.attachments.slice();
    for (let i = 0; i < this.draftAttachments.length; i++) {
      this.ensureAttachmentThumb(this.draftAttachments[i]);
    }
  }

  private persistDraftToStore(): void {
    if (this.sessionId.length === 0) {
      return;
    }
    const draft: ComposerDraftDto = {
      text: this.composerText,
      planMode: this.planMode,
      quotes: this.draftQuotes.slice(),
      attachments: this.draftAttachments.slice(),
    };
    AppStore.instance.saveComposerDraft(this.sessionId, draft);
  }

  private preloadTranscriptImageThumbs(d: RichSessionDetailDto): void {
    const start = Math.max(0, d.steps.length - 20);
    for (let i = start; i < d.steps.length; i++) {
      const st = d.steps[i];
      if (st.attachments.length > 0) {
        for (let a = 0; a < st.attachments.length; a++) {
          this.ensureAttachmentThumb(st.attachments[a]);
        }
      }
    }
  }

  private async decodeAndStoreThumb(sha: string, bytes: Uint8Array): Promise<void> {
    if (sha.length === 0 || bytes.byteLength === 0) {
      return;
    }
    try {
      const ab = bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength);
      const src = image.createImageSource(ab);
      const pm = await src.createPixelMap();
      const next: Record<string, image.PixelMap> = {};
      const keys = Object.keys(this.attachmentThumbMap);
      const keepFrom = Math.max(0, keys.length - 28);
      for (let i = keepFrom; i < keys.length; i++) {
        next[keys[i]] = this.attachmentThumbMap[keys[i]];
      }
      next[sha] = pm;
      this.attachmentThumbMap = next;
      this.attachmentThumbVersion += 1;
    } catch {
      // Unreadable raster image falls back to chip
    }
  }

  private ensureAttachmentThumb(att: AttachmentRefDto): void {
    const sha = att.blobSha256;
    if (
      sha.length === 0 ||
      !isRasterImagePathOrMime(att.name, att.mimeType) ||
      this.attachmentThumbMap[sha] !== undefined ||
      this.thumbInFlight.has(sha)
    ) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    this.thumbInFlight.add(sha);
    eng
      .downloadBlobBytes(this.effectiveMachineId(), this.sessionId, sha)
      .then((bytes: Uint8Array) => {
        return this.decodeAndStoreThumb(sha, bytes);
      })
      .catch(() => {})
      .finally(() => {
        this.thumbInFlight.delete(sha);
      });
  }

  private sessionTitle(): string {
    if (this.detail !== null && this.detail.session !== null && this.detail.session.title.length > 0) {
      return this.detail.session.title;
    }
    const list = AppStore.instance.world.sessions;
    for (let i = 0; i < list.length; i++) {
      if (list[i].sessionId === this.sessionId && list[i].title.length > 0) {
        return list[i].title;
      }
    }
    return sessionsL('Tasks');
  }

  private agentDisplayName(): string {
    if (this.detail !== null && this.detail.session !== null && this.detail.session.agentTitle.length > 0) {
      return this.detail.session.agentTitle;
    }
    return L('Agent');
  }

  private agentRawId(): string {
    if (this.selectedProviderId.length > 0) {
      return this.selectedProviderId;
    }
    if (this.detail !== null && this.detail.session !== null && this.detail.session.agent.length > 0) {
      return this.detail.session.agent;
    }
    return '';
  }

  private isSessionMachineOnline(sess: SessionTreeRowDto): boolean {
    const machines = AppStore.instance.world.machines;
    for (let i = 0; i < machines.length; i++) {
      if (machines[i].machineId === sess.machineId) {
        return machines[i].online || machines[i].local;
      }
    }
    if (this.detail !== null && this.detail.shareInfo.isSharedWithMe) {
      const eng = AppStore.instance.getEngine();
      if (eng !== null) {
        const shared = eng.getSharingOverview().sharedWithMe;
        for (let i = 0; i < shared.length; i++) {
          if (shared[i].sessionId === sess.sessionId) {
            return shared[i].machineOnline;
          }
        }
      }
    }
    return true;
  }

  private machineSupportsScreen(mid: string): boolean {
    const machines = AppStore.instance.world.machines;
    for (let i = 0; i < machines.length; i++) {
      if (machines[i].machineId === mid) {
        return machines[i].screenAvailable && (machines[i].online || machines[i].local);
      }
    }
    return false;
  }

  private openMachineRemoteDesktop(mid: string): void {
    const machines = AppStore.instance.world.machines;
    for (let i = 0; i < machines.length; i++) {
      if (machines[i].machineId === mid) {
        const isLinux = machines[i].platform.toLowerCase().includes('linux');
        AppStore.instance.openRemoteDesktopWithAuth(machines[i].machineId, machines[i].name, isLinux);
        return;
      }
    }
  }

  private sessionTurnCount(): number {
    const list = AppStore.instance.world.sessions;
    for (let i = 0; i < list.length; i++) {
      if (list[i].sessionId === this.sessionId && list[i].turnCount > 0) {
        return list[i].turnCount;
      }
    }
    let maxTurn = 0;
    if (this.detail !== null) {
      for (let i = 0; i < this.detail.steps.length; i++) {
        if (this.detail.steps[i].turn > maxTurn) {
          maxTurn = this.detail.steps[i].turn;
        }
      }
    }
    return maxTurn;
  }

  private currentTurnStartedAtSec(): number {
    const list = AppStore.instance.world.sessions;
    for (let i = 0; i < list.length; i++) {
      if (list[i].sessionId === this.sessionId && list[i].turnStartedAtSec > 0) {
        return list[i].turnStartedAtSec;
      }
    }
    if (this.detail !== null) {
      for (let i = this.detail.steps.length - 1; i >= 0; i--) {
        if (this.detail.steps[i].kind === 'turn' && this.detail.steps[i].atSec > 0) {
          return this.detail.steps[i].atSec;
        }
      }
    }
    return 0;
  }

  private sessionHasChanges(sess: SessionTreeRowDto): boolean {
    return sess.filesChanged > 0 || sess.insertions > 0 || sess.deletions > 0;
  }

  private shouldShowGitCapsule(): boolean {
    if (this.detail === null || this.detail.session === null) {
      return false;
    }
    const sess = this.detail.session;
    return (
      !this.isObserverOnly() &&
      !sess.isHer &&
      !this.isSessionRunning() &&
      this.detail.pendingRequests.length === 0 &&
      this.detail.steps.length > 0 &&
      (sess.branch.length > 0 || sess.gitPrNumber > 0 || this.sessionHasChanges(sess))
    );
  }

  private isSessionRunning(): boolean {
    if (this.detail === null || this.detail.session === null) {
      return false;
    }
    return this.detail.session.isActive || this.detail.session.status === 'running';
  }

  private hasPendingMigration(): boolean {
    if (this.pendingMigrationPref.length > 0) {
      return true;
    }
    if (this.detail !== null && this.detail.session !== null && this.detail.session.status === 'migrating') {
      return true;
    }
    return false;
  }

  private isObserverOnly(): boolean {
    if (this.detail === null) {
      return false;
    }
    return this.detail.shareInfo.isSharedWithMe && this.detail.shareInfo.myRole === 'observer';
  }

  private isStepExpanded(id: string): boolean {
    return this.expandedStepIds.includes(id);
  }

  private toggleStepExpanded(id: string): void {
    this.noteInteraction();
    if (this.expandedStepIds.includes(id)) {
      this.expandedStepIds = this.expandedStepIds.filter((x: string) => x !== id);
    } else {
      const next = this.expandedStepIds.slice();
      next.push(id);
      this.expandedStepIds = next;
    }
  }

  private isMigrationSynced(stepId: string): boolean {
    return this.syncedMigrationStepIds.includes(stepId);
  }

  private isLongUserPrompt(text: string): boolean {
    if (text.length > 360) {
      return true;
    }
    let lines = 1;
    for (let i = 0; i < text.length; i++) {
      if (text.charCodeAt(i) === 10) {
        lines += 1;
        if (lines > 6) {
          return true;
        }
      }
    }
    return false;
  }

  // --- Navigation, Header More Menu & Sheet Openers ---

  private openSessionInfoSheet(): void {
    this.moreMenuOpen = false;
    triggerLightHaptic();
    this.noteInteraction();
    const s = createSheetEntry('SessionInfo', this.sessionId, this.effectiveMachineId());
    s.sessionId = this.sessionId;
    AppStore.instance.openSheet(s);
  }

  private openSessionChangesSheet(turn: number): void {
    this.moreMenuOpen = false;
    this.gitPopoverOpen = false;
    this.gitActionsExpanded = false;
    this.failureDetailsExpanded = false;
    triggerLightHaptic();
    this.noteInteraction();
    const s = createSheetEntry('SessionChanges', this.sessionId, this.effectiveMachineId());
    s.sessionId = this.sessionId;
    s.turn = turn;
    AppStore.instance.openSheet(s);
  }

  private openShareWhoSheet(): void {
    this.moreMenuOpen = false;
    triggerLightHaptic();
    this.noteInteraction();
    const s = createSheetEntry('ShareWho', this.sessionId, this.effectiveMachineId());
    s.sessionId = this.sessionId;
    s.flag = true;
    AppStore.instance.openSheet(s);
  }

  private openCollaborateInviteSheet(): void {
    this.moreMenuOpen = false;
    triggerLightHaptic();
    this.noteInteraction();
    const s = createSheetEntry('Share', this.sessionId, this.effectiveMachineId());
    s.sessionId = this.sessionId;
    AppStore.instance.openSheet(s);
  }

  private openPublishWebSheet(): void {
    this.moreMenuOpen = false;
    triggerLightHaptic();
    this.noteInteraction();
    const s = createSheetEntry('Publish', this.sessionId, this.effectiveMachineId());
    s.sessionId = this.sessionId;
    AppStore.instance.openSheet(s);
  }

  private openMigrateSessionSheet(): void {
    this.moreMenuOpen = false;
    triggerLightHaptic();
    this.noteInteraction();
    const firstTarget =
      this.detail !== null && this.detail.migrationTargets.length > 0
        ? this.detail.migrationTargets[0].machineId
        : '';
    const s = createSheetEntry('MigrateSession', this.sessionId, firstTarget);
    s.sessionId = this.sessionId;
    s.extra = firstTarget;
    AppStore.instance.openSheet(s);
  }

  private pushFolderRoute(dir: string = ''): void {
    this.moreMenuOpen = false;
    triggerLightHaptic();
    this.noteInteraction();
    const r = createRouteEntry('SessionFolder', dir, this.effectiveMachineId());
    r.sessionId = this.sessionId;
    r.path = dir;
    AppStore.instance.pushRoute(r);
  }

  private pushFileRoute(path: string, turnRunId: string, line: number = 0, endLine: number = 0): void {
    triggerLightHaptic();
    this.noteInteraction();
    const r = createRouteEntry('SessionFile', path, this.effectiveMachineId());
    r.sessionId = this.sessionId;
    r.turnId = turnRunId;
    r.path = path;
    r.line = line;
    r.endLine = endLine > 0 ? endLine : line;
    AppStore.instance.pushRoute(r);
  }

  private pushAttachmentRoute(att: AttachmentRefDto): void {
    triggerLightHaptic();
    this.noteInteraction();
    const r = createRouteEntry('SessionAttachment', att.blobSha256, this.effectiveMachineId());
    r.sessionId = this.sessionId;
    r.attachmentBlobSha256 = att.blobSha256;
    r.attachmentName = att.name;
    r.attachmentMimeType = att.mimeType;
    r.attachmentSizeBytes = att.sizeBytes;
    AppStore.instance.pushRoute(r);
  }

  private async toggleSessionPinnedFromMenu(): Promise<void> {
    this.moreMenuOpen = false;
    const eng = AppStore.instance.getEngine();
    const sess = this.detail?.session ?? null;
    if (eng === null || sess === null || this.actionModalBusy) return;
    this.actionModalBusy = true;
    triggerLightHaptic();
    try {
      await eng.setSessionPinned(this.effectiveMachineId(), this.sessionId, !sess.pinned);
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.actionModalBusy = false;
    }
  }

  private openInlineRenameModal(): void {
    this.moreMenuOpen = false;
    triggerLightHaptic();
    this.renameDraft = this.sessionTitle();
    this.renameModalOpen = true;
  }

  private async commitRenameSession(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const clean = this.renameDraft.trim();
    if (eng === null || clean.length === 0 || this.actionModalBusy) return;
    this.actionModalBusy = true;
    triggerLightHaptic();
    try {
      await eng.updateSessionConfig(this.effectiveMachineId(), this.sessionId, clean);
      this.renameModalOpen = false;
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.actionModalBusy = false;
    }
  }

  private async forkWholeSessionFromMenu(): Promise<void> {
    this.moreMenuOpen = false;
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.actionModalBusy) return;
    const turn = Math.max(1, this.sessionTurnCount());
    this.actionModalBusy = true;
    triggerLightHaptic();
    try {
      const mid = this.effectiveMachineId();
      const newId = await eng.forkFromTurn(mid, this.sessionId, turn, '');
      if (newId.length > 0) {
        AppStore.instance.openSessionById(newId, mid);
      }
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.actionModalBusy = false;
    }
  }

  private async beginArchiveFromMenu(): Promise<void> {
    this.moreMenuOpen = false;
    const eng = AppStore.instance.getEngine();
    const sess = this.detail?.session ?? null;
    if (eng === null || sess === null || this.actionModalBusy) return;
    const mid = this.effectiveMachineId();
    triggerLightHaptic();
    if (sess.status === 'archived') {
      this.actionModalBusy = true;
      try {
        await eng.archiveSessionTree(mid, this.sessionId, false);
      } catch (err) {
        AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
      } finally {
        this.actionModalBusy = false;
      }
      return;
    }
    this.actionModalBusy = true;
    try {
      const chk = await eng.checkSessionArchive(mid, this.sessionId);
      if (chk.hasWarning || chk.uncommittedFiles > 0 || chk.localFiles.length > 0 || chk.childCount > 0) {
        this.archiveCheck = chk;
        this.archiveDeleteFiles = false;
        this.archiveModalOpen = true;
      } else {
        await this.commitArchiveSession([]);
      }
    } catch {
      await this.commitArchiveSession([]);
    } finally {
      this.actionModalBusy = false;
    }
  }

  private async commitArchiveSession(deleteFiles: Array<string>): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    const mid = this.effectiveMachineId();
    const sid = this.sessionId;
    try {
      await eng.archiveSessionTree(mid, sid, true, 6, deleteFiles);
      this.archiveModalOpen = false;
      AppStore.instance.showToast(L('Archived'), () => {
        const e = AppStore.instance.getEngine();
        if (e !== null) {
          e.archiveSessionTree(mid, sid, false).catch(() => {});
        }
      });
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private async commitDeleteSessionFromMenu(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.actionModalBusy) return;
    this.actionModalBusy = true;
    triggerLightHaptic();
    try {
      await eng.deleteSession(this.effectiveMachineId(), this.sessionId);
      this.deleteModalOpen = false;
      AppStore.instance.closeSession();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.actionModalBusy = false;
    }
  }

  private async commitRemoveThisShare(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.actionModalBusy) return;
    this.actionModalBusy = true;
    triggerLightHaptic();
    try {
      const overview = eng.getSharingOverview();
      let targetShareId = '';
      for (let i = 0; i < overview.sharedWithMe.length; i++) {
        if (overview.sharedWithMe[i].sessionId === this.sessionId) {
          targetShareId = overview.sharedWithMe[i].shareId;
          break;
        }
      }
      if (targetShareId.length > 0) {
        await eng.leaveSharedSession(targetShareId);
      }
      AppStore.instance.clearComposerDraft(this.sessionId);
      this.removeShareModalOpen = false;
      AppStore.instance.showToast(L('Removed the share'));
      AppStore.instance.closeSession();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.actionModalBusy = false;
    }
  }

  private async sendQuickPrompt(promptText: string): Promise<void> {
    this.gitPopoverOpen = false;
    const eng = AppStore.instance.getEngine();
    const clean = promptText.trim();
    if (eng === null || clean.length === 0) return;
    triggerLightHaptic();
    this.noteInteraction();
    try {
      await eng.sendRichMessage(
        this.effectiveMachineId(),
        this.sessionId,
        clean,
        [],
        [],
        'code',
        this.runtimeMode
      );
      setTimeout(() => {
        this.scrollToTranscriptEnd(true);
      }, 60);
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  // --- Earlier Pagination, Migration Abort & Sync Ignored Files ---

  private async loadEarlierMessages(): Promise<void> {
    if (this.detail === null || !this.detail.hasEarlierItems || this.loadingEarlier) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    this.loadingEarlier = true;
    this.noteInteraction();
    try {
      const updated = await eng.loadRichSessionDetail(
        this.effectiveMachineId(),
        this.sessionId,
        this.detail.earliestItemSeq
      );
      this.detail = updated;
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.loadingEarlier = false;
    }
  }

  private async abortStuckMigration(): Promise<void> {
    if (this.abortingMigration) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    this.abortingMigration = true;
    try {
      await eng.abortPendingMigration(
        this.effectiveMachineId(),
        this.sessionId,
        this.pendingMigrationPref.length > 0 ? this.pendingMigrationPref : undefined
      );
      AppStore.instance.setPref(`pendingMigration.${this.sessionId}`, '');
      this.pendingMigrationPref = '';
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.abortingMigration = false;
    }
  }

  private async syncMigrationFilesForStep(step: RichTranscriptStepDto): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.syncingMigrationStepId.length > 0) {
      return;
    }
    this.syncingMigrationStepId = step.id;
    try {
      await eng.syncIgnoredMigrationFiles(
        this.effectiveMachineId(),
        this.sessionId,
        step.migrationFromMachineId,
        step.migrationFromSessionId
      );
      const next = this.syncedMigrationStepIds.slice();
      next.push(step.id);
      this.syncedMigrationStepIds = next;
      AppStore.instance.showToast(L('Synced local files'));
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.syncingMigrationStepId = '';
    }
  }

  // --- Quoting & Scroll-to-Quoted-Step ---

  private transcriptHeaderCount(): number {
    if (this.detail === null) {
      return 0;
    }
    let count = 0;
    if (this.detail.hasEarlierItems) count += 1;
    if (this.hasPendingMigration()) count += 1;
    if (this.detail.session !== null && this.detail.session.status === 'archived') count += 1;
    return count;
  }

  private transcriptTrailingCount(): number {
    const d = this.detail;
    if (d === null) {
      return 0;
    }
    let count = 0;
    if (
      d.pendingRequests.length > 0 &&
      (d.pendingRequests[0].kind === 'question' || d.pendingRequests[0].kind === 'plan_review')
    ) {
      count += 1;
    }
    if (
      d.todos.length > 0 ||
      this.isSessionRunning() ||
      d.reasoningText.length > 0 ||
      d.activeBackgroundCount > 0 ||
      d.transientRetry !== null
    ) {
      count += 1;
    }
    if (d.failedWorkspaceSwitch !== null || d.sessionFailure !== null) {
      count += 1;
    }
    if (this.shouldShowGitCapsule()) {
      count += 1;
    }
    if (d.queuedRuns.length > 0 || d.queuePaused) {
      count += 1;
    }
    return count;
  }

  private scrollToQuotedItem(itemId: string): void {
    if (this.detail === null || itemId.length === 0) {
      return;
    }
    triggerLightHaptic();
    this.noteInteraction();
    const steps = this.detail.steps;
    let foundIdx = -1;
    let matchedKey = itemId;
    for (let i = 0; i < steps.length; i++) {
      const st = steps[i];
      if (st.itemId === itemId || st.seq === itemId || st.id === itemId) {
        foundIdx = i;
        matchedKey = st.id;
        break;
      }
    }
    if (foundIdx >= 0) {
      const listIndex = this.transcriptHeaderCount() + foundIdx;
      this.listScroller.scrollToIndex(listIndex, true, ScrollAlign.CENTER);
      this.flashedItemId = matchedKey;
      setTimeout(() => {
        if (this.flashedItemId === matchedKey) {
          this.flashedItemId = '';
        }
      }, 1800);
    }
  }

  private handleQuoteSelection(step: RichTranscriptStepDto, selectedText: string, annotate: boolean, own: boolean): void {
    const clean = selectedText.trim();
    if (clean.length === 0) {
      return;
    }
    triggerLightHaptic();
    this.noteInteraction();
    const refId = step.itemId.length > 0 ? step.itemId : step.seq.length > 0 ? step.seq : step.id;
    const isPartial = clean !== step.text.trim();
    const quote: MessageQuoteDto = {
      itemId: refId,
      own: own,
      text: clean,
      partial: isPartial,
      note: '',
      mark: annotate,
    };
    if (annotate) {
      this.markTargetQuote = quote;
      this.markEditIndex = -1;
      this.markNoteDraft = '';
      this.markModalOpen = true;
    } else {
      const next = this.draftQuotes.slice();
      next.push(quote);
      this.draftQuotes = next;
      this.persistDraftToStore();
    }
  }

  private openEditQuoteNote(idx: number): void {
    if (idx < 0 || idx >= this.draftQuotes.length) {
      return;
    }
    const existing = this.draftQuotes[idx];
    this.markTargetQuote = existing;
    this.markEditIndex = idx;
    this.markNoteDraft = existing.note;
    this.markModalOpen = true;
  }

  private saveMarkModal(): void {
    if (this.markTargetQuote === null) {
      this.markModalOpen = false;
      return;
    }
    const updated: MessageQuoteDto = {
      itemId: this.markTargetQuote.itemId,
      own: this.markTargetQuote.own,
      text: this.markTargetQuote.text,
      partial: this.markTargetQuote.partial,
      note: this.markNoteDraft.trim(),
      mark: true,
    };
    const next = this.draftQuotes.slice();
    if (this.markEditIndex >= 0 && this.markEditIndex < next.length) {
      next[this.markEditIndex] = updated;
    } else {
      next.push(updated);
    }
    this.draftQuotes = next;
    this.markModalOpen = false;
    this.markTargetQuote = null;
    this.markEditIndex = -1;
    this.markNoteDraft = '';
    this.persistDraftToStore();
  }

  private removeDraftQuoteAt(idx: number): void {
    const next: Array<MessageQuoteDto> = [];
    for (let i = 0; i < this.draftQuotes.length; i++) {
      if (i !== idx) {
        next.push(this.draftQuotes[i]);
      }
    }
    this.draftQuotes = next;
    if (this.draftQuotes.length < 2) {
      this.quotesListExpanded = false;
    }
    this.persistDraftToStore();
  }

  // --- Inline Tool Expansion & Automatic On-Demand Full Blob Download ---

  private isToolExpandable(tc: ToolCallDetailDto): boolean {
    const denied = tc.decision === 'deny';
    return (
      denied ||
      tc.input.length > 0 ||
      tc.output.length > 0 ||
      tc.diff.length > 0 ||
      tc.inputBlobSha256.length > 0 ||
      tc.outputBlobSha256.length > 0
    );
  }

  private isToolExpanded(callId: string): boolean {
    return this.expandedToolIds.includes(callId);
  }

  private toggleToolInlineExpanded(tc: ToolCallDetailDto): void {
    if (!this.isToolExpandable(tc)) {
      return;
    }
    triggerLightHaptic();
    this.noteInteraction();
    if (this.expandedToolIds.includes(tc.callId)) {
      this.expandedToolIds = this.expandedToolIds.filter((id: string) => id !== tc.callId);
      return;
    }
    const next = this.expandedToolIds.slice();
    next.push(tc.callId);
    this.expandedToolIds = next;
    if (tc.inputTruncated && tc.inputBlobSha256.length > 0) {
      this.fetchToolBlobIfNeeded(tc.callId, tc.inputBlobSha256, true);
    }
    if (tc.decision !== 'deny' && tc.outputTruncated && tc.outputBlobSha256.length > 0) {
      this.fetchToolBlobIfNeeded(tc.callId, tc.outputBlobSha256, false);
    }
  }

  private async fetchToolBlobIfNeeded(callId: string, sha: string, isInput: boolean): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || sha.length === 0) {
      return;
    }
    const key = `${isInput ? 'in' : 'out'}:${callId}`;
    if (this.toolBlobLoadingIds.includes(key)) {
      return;
    }
    if (isInput && this.toolFullInputMap[callId] !== undefined) {
      return;
    }
    if (!isInput && this.toolFullOutputMap[callId] !== undefined) {
      return;
    }
    const nextLoading = this.toolBlobLoadingIds.slice();
    nextLoading.push(key);
    this.toolBlobLoadingIds = nextLoading;
    const targetSid = this.sessionId;
    try {
      const bytes = await eng.downloadBlobBytes(this.effectiveMachineId(), targetSid, sha);
      if (this.sessionId !== targetSid) {
        return;
      }
      const dec = new util.TextDecoder('utf-8');
      const text = dec.decodeToString(bytes);
      if (isInput) {
        const nextIn: Record<string, string> = {};
        const inKeys = Object.keys(this.toolFullInputMap);
        for (let i = 0; i < inKeys.length; i++) {
          nextIn[inKeys[i]] = this.toolFullInputMap[inKeys[i]];
        }
        nextIn[callId] = text;
        this.toolFullInputMap = nextIn;
      } else {
        const nextOut: Record<string, string> = {};
        const outKeys = Object.keys(this.toolFullOutputMap);
        for (let i = 0; i < outKeys.length; i++) {
          nextOut[outKeys[i]] = this.toolFullOutputMap[outKeys[i]];
        }
        nextOut[callId] = text;
        this.toolFullOutputMap = nextOut;
      }
    } catch {
      if (this.sessionId === targetSid && !this.toolBlobFailedIds.includes(key)) {
        const nextFailed = this.toolBlobFailedIds.slice();
        nextFailed.push(key);
        this.toolBlobFailedIds = nextFailed;
      }
    } finally {
      this.toolBlobLoadingIds = this.toolBlobLoadingIds.filter((x: string) => x !== key);
    }
  }

  private resolvedToolInputText(tc: ToolCallDetailDto): string {
    const full = this.toolFullInputMap[tc.callId];
    const base = full !== undefined && full.length > 0 ? full : tc.input;
    const failed = this.toolBlobFailedIds.includes(`in:${tc.callId}`);
    if (base.length === 0) {
      return failed ? L('… (the rest can’t be read now)') : '';
    }
    if (failed) {
      return `${base}\n${L('… (the rest can’t be read now)')}`;
    }
    if (tc.inputTruncated && tc.inputBlobSha256.length === 0 && full === undefined) {
      return `${base}\n${L('… (truncated)')}`;
    }
    return base;
  }

  private resolvedToolOutputText(tc: ToolCallDetailDto): string {
    if (tc.decision === 'deny') {
      return tc.output.trim().length > 0 ? tc.output : L('Denied');
    }
    const full = this.toolFullOutputMap[tc.callId];
    const base = full !== undefined && full.length > 0 ? full : tc.output;
    const failed = this.toolBlobFailedIds.includes(`out:${tc.callId}`);
    if (base.length === 0) {
      return failed ? L('… (the rest can’t be read now)') : '';
    }
    if (failed) {
      return `${base}\n${L('… (the rest can’t be read now)')}`;
    }
    if (tc.outputTruncated && tc.outputBlobSha256.length === 0 && full === undefined) {
      return `${base}\n${L('… (truncated)')}`;
    }
    return base;
  }

  private isToolBodyLoading(tc: ToolCallDetailDto): boolean {
    return (
      this.toolBlobLoadingIds.includes(`in:${tc.callId}`) ||
      this.toolBlobLoadingIds.includes(`out:${tc.callId}`)
    );
  }

  // --- Rewind & Fork From Turn ---

  private openRewindForTurn(step: RichTranscriptStepDto): void {
    triggerLightHaptic();
    this.noteInteraction();
    let cpId = '';
    if (this.detail !== null) {
      const cps = this.detail.checkpoints;
      for (let i = cps.length - 1; i >= 0; i--) {
        if (cps[i].turn < step.turn || (cps[i].turn === step.turn && cpId.length === 0)) {
          cpId = cps[i].checkpointId;
          if (cps[i].turn < step.turn) {
            break;
          }
        }
      }
    }
    this.rewindTurnOrdinal = step.turn;
    this.rewindPromptText = step.text;
    this.rewindCheckpointId = cpId;
    this.rewindMode = cpId.length > 0 ? 'conversation_and_code' : 'conversation_only';
    this.rewindModalOpen = true;
  }

  private async executeRewind(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.rewindBusy) {
      return;
    }
    this.rewindBusy = true;
    try {
      await eng.rewindToCheckpoint(
        this.effectiveMachineId(),
        this.sessionId,
        this.rewindCheckpointId,
        this.rewindMode
      );
      if (this.rewindMode !== 'code_only' && this.rewindPromptText.trim().length > 0) {
        this.composerText = this.rewindPromptText;
        this.persistDraftToStore();
      }
      this.rewindModalOpen = false;
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.rewindBusy = false;
    }
  }

  private async executeForkFromTurn(turn: number, restorePrompt: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.rewindBusy) {
      return;
    }
    this.rewindBusy = true;
    try {
      const mid = this.effectiveMachineId();
      const newId = await eng.forkFromTurn(mid, this.sessionId, turn, '');
      this.rewindModalOpen = false;
      if (newId.length > 0) {
        if (restorePrompt.trim().length > 0) {
          const forkedDraft: ComposerDraftDto = {
            text: restorePrompt,
            planMode: false,
            quotes: [],
            attachments: [],
          };
          AppStore.instance.saveComposerDraft(newId, forkedDraft);
        }
        AppStore.instance.openSessionById(newId, mid);
      }
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.rewindBusy = false;
    }
  }

  // --- Destructive-Guarded Workspace Shell (Stop, ANSI Output & Send to Chat) ---

  private triggerShellRun(cmd: string, destructive: boolean): void {
    this.noteInteraction();
    this.pendingShellCmd = cmd;
    this.pendingShellDestructive = destructive;
    this.shellRawOutput = '';
    this.shellRunning = false;
    this.shellStopped = false;
    this.shellExitCode = 0;
    this.shellDurationMs = 0;
    this.shellSentToChat = false;
    this.shellModalOpen = true;
    if (!destructive) {
      this.executeConfirmedShell();
    }
  }

  private executeConfirmedShell(): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.pendingShellCmd.length === 0) {
      return;
    }
    if (this.shellHandle !== null) {
      this.shellHandle.close();
      this.shellHandle = null;
    }
    this.shellRunning = true;
    this.shellStopped = false;
    this.shellSentToChat = false;
    this.shellExitCode = 0;
    this.shellStartedAtMs = Date.now();
    this.shellDurationMs = 0;
    this.pendingShellDestructive = false;
    this.shellRawOutput = '';
    this.shellHandle = eng.runWorkspaceShell(
      this.effectiveMachineId(),
      this.sessionId,
      this.pendingShellCmd,
      (chunk: string, done: boolean, exitCode: number) => {
        if (chunk.length > 0) {
          this.shellRawOutput += chunk;
        }
        if (done) {
          this.shellRunning = false;
          this.shellExitCode = exitCode;
          this.shellDurationMs = Math.max(1, Date.now() - this.shellStartedAtMs);
        }
      }
    );
  }

  private stopRunningShell(): void {
    if (this.shellHandle !== null) {
      this.shellHandle.close();
      this.shellHandle = null;
    }
    if (this.shellRunning) {
      triggerLightHaptic();
      this.shellRunning = false;
      this.shellStopped = true;
      this.shellExitCode = -1;
      this.shellDurationMs = Math.max(1, Date.now() - this.shellStartedAtMs);
    }
  }

  private async sendShellOutputToChat(): Promise<void> {
    if (this.shellSentToChat || this.shellRunning) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      return;
    }
    const plain = stripTerminalEscapes(maskSecrets(this.shellRawOutput)).trim();
    const header = `$ ${this.pendingShellCmd}`;
    const resultLine = this.shellStopped
      ? L('Stopped')
      : L('Command result (exit code %lld):', this.shellExitCode);
    const body =
      plain.length > 0
        ? `\`\`\`console\n${header}\n${plain}\n\`\`\`\n${resultLine}`
        : `\`\`\`console\n${header}\n\`\`\`\n${resultLine}`;
    triggerLightHaptic();
    this.shellSentToChat = true;
    try {
      await eng.sendRichMessage(
        this.effectiveMachineId(),
        this.sessionId,
        body,
        [],
        [],
        this.planMode ? 'plan' : 'code',
        this.runtimeMode
      );
      this.shellModalOpen = false;
      setTimeout(() => {
        this.scrollToTranscriptEnd(true);
      }, 60);
    } catch (err) {
      this.shellSentToChat = false;
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  // --- Failed Workspace Switch Recovery ---

  private async retryFailedWorkspaceSwitch(sw: FailedWorkspaceSwitchDto): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    const text = sw.prompt.trim().length > 0 ? sw.prompt : L('Continue the interrupted task.');
    try {
      await eng.sendRichMessage(this.effectiveMachineId(), this.sessionId, text);
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private async continueInCurrentFolder(sw: FailedWorkspaceSwitchDto): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    const sess = this.detail?.session ?? null;
    const mid = this.effectiveMachineId();
    const promptText = sw.prompt.trim().length > 0 ? sw.prompt : L('Continue the interrupted task.');
    try {
      if (sess !== null && sess.projectId.length > 0) {
        const params: StartRichSessionParamsDto = {
          machineId: mid,
          projectId: sess.projectId,
          providerId: sess.agent,
          modelSlug: '',
          useWorktree: false,
          branch: sw.currentBranch,
          prompt: promptText,
        };
        const created = await eng.startRichSession(params);
        if (created.sessionId.length > 0) {
          AppStore.instance.openSessionById(created.sessionId, created.machineId);
          return;
        }
      }
      await eng.sendRichMessage(mid, this.sessionId, promptText);
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  // --- Background Tasks, Queue Management (Withdraw + Undo, Merge, Steer All) & Collaborator Proposals ---

  private async stopBgTask(taskId: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    triggerLightHaptic();
    try {
      await eng.stopSessionBackgroundTask(
        this.effectiveMachineId(),
        this.sessionId,
        taskId.length > 0 ? taskId : undefined
      );
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private async runQueueOp(operation: string, runId: string = '', beforeRunId: string = '', text: string = ''): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.queueBusy) return;
    this.queueBusy = true;
    triggerLightHaptic();
    try {
      await eng.manageSessionQueue(this.effectiveMachineId(), this.sessionId, operation, runId, beforeRunId, text);
      if (operation === 'EDIT') {
        this.editingQueueRunId = '';
        this.editingQueueText = '';
      }
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.queueBusy = false;
    }
  }

  private async withdrawQueuedRunWithUndo(qr: QueuedRunDto): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.queueBusy) return;
    const savedText = qr.text;
    const sid = this.sessionId;
    const mid = this.effectiveMachineId();
    const rMode = this.runtimeMode;
    const iMode = this.planMode ? 'plan' : 'code';
    this.queueBusy = true;
    triggerLightHaptic();
    try {
      await eng.manageSessionQueue(mid, sid, 'CANCEL', qr.runId);
      AppStore.instance.showToast(L('Withdrawn'), () => {
        const e = AppStore.instance.getEngine();
        if (e !== null && savedText.trim().length > 0) {
          e.sendRichMessage(mid, sid, savedText, [], [], iMode, rMode).catch(() => {});
        }
      });
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.queueBusy = false;
    }
  }

  private async mergeAllQueuedRuns(runs: Array<QueuedRunDto>): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.queueBusy || runs.length < 2) return;
    const parts: Array<string> = [];
    for (let i = 0; i < runs.length; i++) {
      const clean = runs[i].text.trim();
      if (clean.length > 0) {
        parts.push(clean);
      }
    }
    const mergedText = parts.join('\n');
    const mid = this.effectiveMachineId();
    this.queueBusy = true;
    triggerLightHaptic();
    try {
      await eng.manageSessionQueue(mid, this.sessionId, 'EDIT', runs[0].runId, '', mergedText);
      for (let i = 1; i < runs.length; i++) {
        await eng.manageSessionQueue(mid, this.sessionId, 'CANCEL', runs[i].runId);
      }
      AppStore.instance.showToast(L('Merged into one message'));
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.queueBusy = false;
    }
  }

  private async steerAllQueuedRuns(runs: Array<QueuedRunDto>): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.queueBusy || runs.length === 0) return;
    const mid = this.effectiveMachineId();
    let allOwner = true;
    for (let i = 0; i < runs.length; i++) {
      if (runs[i].sender.length > 0) {
        allOwner = false;
        break;
      }
    }
    this.queueBusy = true;
    triggerLightHaptic();
    try {
      if (!allOwner) {
        for (let i = 0; i < runs.length; i++) {
          await eng.manageSessionQueue(mid, this.sessionId, 'PROMOTE_TO_STEER', runs[i].runId);
        }
        return;
      }
      if (runs.length > 1) {
        const parts: Array<string> = [];
        for (let i = 0; i < runs.length; i++) {
          const clean = runs[i].text.trim();
          if (clean.length > 0) {
            parts.push(clean);
          }
        }
        await eng.manageSessionQueue(mid, this.sessionId, 'EDIT', runs[0].runId, '', parts.join('\n'));
        for (let i = 1; i < runs.length; i++) {
          await eng.manageSessionQueue(mid, this.sessionId, 'CANCEL', runs[i].runId);
        }
      }
      await eng.manageSessionQueue(mid, this.sessionId, 'PROMOTE_TO_STEER', runs[0].runId);
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.queueBusy = false;
    }
  }

  private async actProposal(p: MessageProposalDto, action: string, editedText?: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.proposalBusyId.length > 0) return;
    this.proposalBusyId = p.proposalId;
    triggerLightHaptic();
    try {
      await eng.actOnProposal(
        this.effectiveMachineId(),
        this.sessionId,
        p.proposalId,
        p.revision,
        action,
        editedText
      );
      if (action === 'edit') {
        this.editingProposalId = '';
        this.editingProposalText = '';
      }
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.proposalBusyId = '';
    }
  }

  // --- Multi-Step QuestionSteps (Wrap-Around & Swipe), ToolApproval Trust-Ladder, PlanReview & SecretInput ---

  private isQuestionOptionPicked(stepId: string, rawLabel: string): boolean {
    const arr = this.questionPickedMap[stepId];
    return arr !== undefined && arr.includes(rawLabel);
  }

  private getQuestionCustomText(stepId: string): string {
    const v = this.questionCustomMap[stepId];
    return v !== undefined ? v : '';
  }

  private isQuestionStepAnswered(step: RichQuestionStepDto): boolean {
    const picked = this.questionPickedMap[step.id] ?? [];
    const custom = (this.questionCustomMap[step.id] ?? '').trim();
    return picked.length > 0 || custom.length > 0;
  }

  private areAllRequiredQuestionsAnswered(steps: Array<RichQuestionStepDto>): boolean {
    for (let i = 0; i < steps.length; i++) {
      if (!steps[i].optional && !this.isQuestionStepAnswered(steps[i])) {
        return false;
      }
    }
    return steps.length > 0;
  }

  private nextUnansweredQuestionStep(steps: Array<RichQuestionStepDto>, fromIdx: number): number {
    const count = steps.length;
    if (count <= 1) {
      return -1;
    }
    for (let offset = 1; offset < count; offset++) {
      const candidate = (fromIdx + offset) % count;
      if (!this.isQuestionStepAnswered(steps[candidate]) && !steps[candidate].optional) {
        return candidate;
      }
    }
    for (let offset = 1; offset < count; offset++) {
      const candidate = (fromIdx + offset) % count;
      if (!this.isQuestionStepAnswered(steps[candidate])) {
        return candidate;
      }
    }
    return -1;
  }

  private toggleQuestionOption(req: RichPendingRequestDto, step: RichQuestionStepDto, opt: RichQuestionOptionDto): void {
    if (this.requestSubmitting) return;
    triggerLightHaptic();
    this.noteInteraction();
    const nextMap: Record<string, Array<string>> = {};
    const keys = Object.keys(this.questionPickedMap);
    for (let i = 0; i < keys.length; i++) {
      nextMap[keys[i]] = this.questionPickedMap[keys[i]].slice();
    }
    const existing = nextMap[step.id] ?? [];
    if (step.multiSelect) {
      if (existing.includes(opt.rawLabel)) {
        nextMap[step.id] = existing.filter((x: string) => x !== opt.rawLabel);
      } else {
        const copy = existing.slice();
        copy.push(opt.rawLabel);
        nextMap[step.id] = copy;
      }
      this.questionPickedMap = nextMap;
    } else {
      nextMap[step.id] = [opt.rawLabel];
      this.questionPickedMap = nextMap;
      // Clear custom text when a radio option is selected
      const nextCustom: Record<string, string> = {};
      const cKeys = Object.keys(this.questionCustomMap);
      for (let i = 0; i < cKeys.length; i++) {
        if (cKeys[i] !== step.id) {
          nextCustom[cKeys[i]] = this.questionCustomMap[cKeys[i]];
        }
      }
      this.questionCustomMap = nextCustom;
      // Auto-advance with wrap-around to next unanswered step in multi-step wizard
      if (req.questionSteps.length > 1) {
        const nextTarget = this.nextUnansweredQuestionStep(req.questionSteps, this.questionStepIdx);
        if (nextTarget >= 0 && nextTarget !== this.questionStepIdx) {
          setTimeout(() => {
            this.questionStepIdx = nextTarget;
          }, 160);
        }
      }
    }
  }

  private updateQuestionCustomText(step: RichQuestionStepDto, val: string): void {
    const nextCustom: Record<string, string> = {};
    const keys = Object.keys(this.questionCustomMap);
    for (let i = 0; i < keys.length; i++) {
      nextCustom[keys[i]] = this.questionCustomMap[keys[i]];
    }
    nextCustom[step.id] = val;
    this.questionCustomMap = nextCustom;
    if (!step.multiSelect && val.trim().length > 0) {
      const nextPicked: Record<string, Array<string>> = {};
      const pKeys = Object.keys(this.questionPickedMap);
      for (let i = 0; i < pKeys.length; i++) {
        if (pKeys[i] !== step.id) {
          nextPicked[pKeys[i]] = this.questionPickedMap[pKeys[i]];
        }
      }
      this.questionPickedMap = nextPicked;
    }
  }

  private async submitQuestionWizard(req: RichPendingRequestDto, decline: boolean): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.requestSubmitting) return;
    this.requestSubmitting = true;
    this.inlinePromptFocused = false;
    triggerLightHaptic();
    try {
      const answers: Array<QuestionStepAnswerInputDto> = [];
      let secretVal = '';
      if (!decline) {
        for (let i = 0; i < req.questionSteps.length; i++) {
          const st = req.questionSteps[i];
          const picked = this.questionPickedMap[st.id] ?? [];
          const custom = (this.questionCustomMap[st.id] ?? '').trim();
          if (st.secret && custom.length > 0) {
            secretVal = custom;
          }
          if (picked.length > 0 || custom.length > 0) {
            const ans: QuestionStepAnswerInputDto = {
              itemId: st.id,
              selectedOptions: picked,
              customText: custom,
            };
            answers.push(ans);
          }
        }
      }
      await eng.answerMultiStepQuestions(
        this.effectiveMachineId(),
        this.sessionId,
        req.requestId,
        answers,
        secretVal.length > 0 ? secretVal : undefined,
        decline
      );
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.requestSubmitting = false;
    }
  }

  private async submitSecretInputRequest(req: RichPendingRequestDto, decline: boolean): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.requestSubmitting) return;
    if (!decline && this.secretInputText.trim().length === 0) return;
    this.requestSubmitting = true;
    triggerLightHaptic();
    try {
      await eng.answerMultiStepQuestions(
        this.effectiveMachineId(),
        this.sessionId,
        req.requestId,
        [],
        decline ? '' : this.secretInputText.trim(),
        decline
      );
      this.secretInputText = '';
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.requestSubmitting = false;
    }
  }

  private availableApprovalScopes(ap: ToolApprovalDetailDto): Array<string> {
    if (ap.toolCategory === 'qwenpaw') {
      return ['once'];
    }
    const scopes: Array<string> = ['once', 'always'];
    if (
      this.runtimeMode !== 'full_access' &&
      isRuntimeModeWithinCeiling('full_access', this.maxRuntimeMode)
    ) {
      scopes.push('full_access');
    }
    return scopes;
  }

  private effectiveApprovalScope(ap: ToolApprovalDetailDto): string {
    const scopes = this.availableApprovalScopes(ap);
    if (scopes.includes(this.approvalScope)) {
      return this.approvalScope;
    }
    return 'once';
  }

  private async approveToolWithScope(req: RichPendingRequestDto, ap: ToolApprovalDetailDto): Promise<void> {
    const scope = this.effectiveApprovalScope(ap);
    if (scope === 'full_access') {
      await this.applyRuntimeMode('full_access');
      await this.submitRuntimeDecision(req, 'accept_for_session');
    } else if (scope === 'always') {
      await this.submitRuntimeDecision(req, 'accept_for_session');
    } else {
      await this.submitRuntimeDecision(req, 'accept_once');
    }
  }

  private async submitRuntimeDecision(req: RichPendingRequestDto, decision: string, feedback: string = ''): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.requestSubmitting) return;
    this.requestSubmitting = true;
    this.inlinePromptFocused = false;
    triggerLightHaptic();
    try {
      await eng.decideRuntimeApproval(
        this.effectiveMachineId(),
        this.sessionId,
        req.requestId,
        decision,
        feedback.length > 0 ? feedback : undefined
      );
      if (decision === 'approve_plan' && this.planMode) {
        this.planMode = false;
        this.persistDraftToStore();
      }
      this.planRevising = false;
      this.planFeedbackText = '';
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.requestSubmitting = false;
    }
  }

  // --- Mid-Session Model / Effort Picker & Persistent Composer ---

  private currentModelDisplayLabel(): string {
    if (this.catalog !== null && this.selectedModelSlug.length > 0) {
      for (let p = 0; p < this.catalog.providers.length; p++) {
        const prov = this.catalog.providers[p];
        if (this.selectedProviderId.length === 0 || prov.instanceId === this.selectedProviderId) {
          for (let m = 0; m < prov.models.length; m++) {
            const mod = prov.models[m];
            if (mod.slug === this.selectedModelSlug) {
              return mod.shortName.length > 0 ? mod.shortName : mod.name;
            }
          }
        }
      }
    }
    if (this.detail !== null && this.detail.session !== null && this.detail.session.model.length > 0) {
      return this.detail.session.model;
    }
    if (this.catalog !== null && this.catalog.selectedModelTitle.length > 0) {
      return this.catalog.selectedModelTitle;
    }
    return L('Model');
  }

  private currentReasoningChoices(): Array<ComposerReasoningChoiceDto> {
    if (this.catalog === null) {
      return [];
    }
    for (let p = 0; p < this.catalog.providers.length; p++) {
      const prov = this.catalog.providers[p];
      if (this.selectedProviderId.length === 0 || prov.instanceId === this.selectedProviderId) {
        for (let m = 0; m < prov.models.length; m++) {
          if (prov.models[m].slug === this.selectedModelSlug) {
            return prov.models[m].reasoningChoices;
          }
        }
      }
    }
    return this.catalog.reasoningEfforts;
  }

  private currentEffortDisplayLabel(): string {
    if (this.selectedEffort.length === 0) {
      return '';
    }
    const choices = this.currentReasoningChoices();
    for (let i = 0; i < choices.length; i++) {
      if (choices[i].id === this.selectedEffort) {
        return effortDisplayTitle(choices[i].id, choices[i].label);
      }
    }
    return effortDisplayTitle(this.selectedEffort, '');
  }

  private providerDisplayNameById(providerId: string): string {
    if (this.catalog !== null) {
      for (let i = 0; i < this.catalog.providers.length; i++) {
        if (this.catalog.providers[i].instanceId === providerId && this.catalog.providers[i].displayName.length > 0) {
          return this.catalog.providers[i].displayName;
        }
      }
    }
    return codingAgentTitle(providerId);
  }

  private pickModelFromSheet(prov: ComposerProviderDto, mod: ComposerModelDto): void {
    triggerLightHaptic();
    let nextEffort = this.selectedEffort;
    if (mod.reasoningChoices.length > 0) {
      let valid = false;
      for (let i = 0; i < mod.reasoningChoices.length; i++) {
        if (mod.reasoningChoices[i].id === nextEffort) {
          valid = true;
          break;
        }
      }
      if (!valid) {
        nextEffort = mod.defaultReasoning.length > 0 ? mod.defaultReasoning : mod.reasoningChoices[0].id;
      }
    } else {
      nextEffort = '';
    }

    const curProvider = this.agentRawId();
    if (
      curProvider.length > 0 &&
      prov.instanceId !== curProvider &&
      this.sessionTurnCount() > 0 &&
      !(this.detail?.shareInfo.isSharedWithMe ?? false)
    ) {
      this.pendingProviderSwitch = {
        providerId: prov.instanceId,
        modelSlug: mod.slug,
        effort: nextEffort,
        fromName: this.providerDisplayNameById(curProvider),
        toName: prov.displayName.length > 0 ? prov.displayName : codingAgentTitle(prov.instanceId),
      };
      return;
    }
    this.commitModelAndEffortSelection(prov.instanceId, mod.slug, nextEffort, true);
  }

  private async commitModelAndEffortSelection(
    providerId: string,
    modelSlug: string,
    effort: string,
    closeModal: boolean
  ): Promise<void> {
    this.selectedProviderId = providerId;
    this.selectedModelSlug = modelSlug;
    this.selectedEffort = effort;
    this.pendingProviderSwitch = null;
    if (closeModal) {
      this.modelSheetOpen = false;
    }
    const eng = AppStore.instance.getEngine();
    if (eng !== null && this.sessionId.length > 0 && !(this.detail?.shareInfo.isSharedWithMe ?? false)) {
      try {
        await eng.updateSessionConfig(
          this.effectiveMachineId(),
          this.sessionId,
          undefined,
          providerId,
          modelSlug,
          effort.length > 0 ? effort : undefined,
          undefined
        );
      } catch (err) {
        AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
      }
    }
  }

  private async pickAndUploadAttachments(photos: boolean): Promise<void> {
    this.attachSheetOpen = false;
    if (this.isDemoMode) {
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    const picked: Array<PickedLocalFileDto> = photos
      ? await AppStore.instance.pickPhotosFromLibrary(6)
      : await AppStore.instance.pickDocumentsFromSystem(5);
    if (picked.length === 0) return;
    const mid = this.effectiveMachineId();
    this.uploadingCount += picked.length;
    for (let i = 0; i < picked.length; i++) {
      const item = picked[i];
      try {
        const ref = await eng.uploadPromptAttachment(mid, item.name, item.mimeType, item.bytes);
        if (isRasterImagePathOrMime(item.name, item.mimeType)) {
          await this.decodeAndStoreThumb(ref.blobSha256, item.bytes);
        }
        const next = this.draftAttachments.slice();
        next.push(ref);
        this.draftAttachments = next;
        this.persistDraftToStore();
      } catch (err) {
        AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
      } finally {
        this.uploadingCount = Math.max(0, this.uploadingCount - 1);
      }
    }
  }

  private removeDraftAttachmentAt(idx: number): void {
    const next: Array<AttachmentRefDto> = [];
    for (let i = 0; i < this.draftAttachments.length; i++) {
      if (i !== idx) {
        next.push(this.draftAttachments[i]);
      }
    }
    this.draftAttachments = next;
    this.persistDraftToStore();
  }

  private async applyRuntimeMode(modeId: string): Promise<void> {
    if (!isRuntimeModeWithinCeiling(modeId, this.maxRuntimeMode)) {
      return;
    }
    this.runtimeMode = modeId;
    this.runtimeModeUserPicked = true;
    this.attachSheetOpen = false;
    if (!this.isDemoMode && this.sessionId.length > 0) {
      AppStore.instance.setPref(`session.runtimeMode.${this.sessionId}`, modeId);
    }
    triggerLightHaptic();
    const eng = AppStore.instance.getEngine();
    if (eng !== null && this.sessionId.length > 0 && !(this.detail?.shareInfo.isSharedWithMe ?? false)) {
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
      } catch {
        // Applied on next sendRichMessage as well
      }
    }
  }

  private quotesCanSendAlone(): boolean {
    for (let i = 0; i < this.draftQuotes.length; i++) {
      if (this.draftQuotes[i].mark) {
        return true;
      }
    }
    return false;
  }

  private canSendComposer(): boolean {
    if (this.sendingMessage || this.uploadingCount > 0) {
      return false;
    }
    return (
      this.composerText.trim().length > 0 ||
      this.draftAttachments.length > 0 ||
      this.quotesCanSendAlone()
    );
  }

  private isDirectShellDraft(): boolean {
    const trimmed = this.composerText.replace(/^[ \t]+/, '');
    return trimmed.startsWith('!');
  }

  private async sendComposerMessage(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || !this.canSendComposer()) {
      return;
    }
    const text = this.composerText.trim();
    const atts = this.draftAttachments.slice();
    const quotes = this.draftQuotes.slice();
    const interaction = this.planMode ? 'plan' : 'code';
    const rMode = this.detail?.shareInfo.isSharedWithMe ? undefined : this.runtimeMode;

    this.sendingMessage = true;
    this.composerText = '';
    this.draftAttachments = [];
    this.draftQuotes = [];
    this.quotesListExpanded = false;
    AppStore.instance.clearComposerDraft(this.sessionId);
    triggerLightHaptic();
    this.noteInteraction();

    try {
      await eng.sendRichMessage(
        this.effectiveMachineId(),
        this.sessionId,
        text,
        atts,
        quotes,
        interaction,
        rMode
      );
      setTimeout(() => {
        this.scrollToTranscriptEnd(true);
      }, 60);
    } catch (err) {
      // Restore draft on failure so user loses zero work
      this.composerText = text;
      this.draftAttachments = atts;
      this.draftQuotes = quotes;
      this.persistDraftToStore();
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.sendingMessage = false;
    }
  }

  private isPlanModeActive(): boolean {
    return this.planMode;
  }

  private currentMachinePlatform(): string {
    const mid = this.effectiveMachineId();
    const machines = AppStore.instance.world.machines;
    for (let i = 0; i < machines.length; i++) {
      if (machines[i].machineId === mid) {
        return machines[i].platform;
      }
    }
    return 'macos';
  }

  private uploadingPlaceholderIndices(): Array<number> {
    const out: Array<number> = [];
    for (let i = 0; i < this.uploadingCount; i++) {
      out.push(i);
    }
    return out;
  }

  private foldedMarksPreviewLine(): string {
    if (this.draftQuotes.length === 0) {
      return '';
    }
    const latest = this.draftQuotes[this.draftQuotes.length - 1];
    if (latest.note.trim().length > 0) {
      return `${latest.note.trim()} — “${latest.text}”`;
    }
    return `“${latest.text}”`;
  }

  private visibleTodoSteps(): Array<TodoStepView> {
    if (this.detail === null) {
      return [];
    }
    if (this.detail.todoWindow !== null && this.detail.todoWindow.visible.length > 0) {
      return this.detail.todoWindow.visible;
    }
    return this.detail.todos;
  }

  private todoTotalCount(): number {
    if (this.detail === null) {
      return 0;
    }
    if (this.detail.todoWindow !== null && this.detail.todoWindow.totalCount > 0) {
      return this.detail.todoWindow.totalCount;
    }
    return this.detail.todos.length;
  }

  private todoActiveStepNumber(visibleIdx: number): string {
    if (this.detail === null) {
      return '';
    }
    const total = this.todoTotalCount();
    if (total <= 0) {
      return '';
    }
    const offset = this.detail.todoWindow !== null ? this.detail.todoWindow.hiddenBeforeCount : 0;
    return `${offset + visibleIdx + 1}/${total}`;
  }

  private activeWorkHeadline(): string {
    if (this.detail === null) {
      return L('Working…');
    }
    if (this.detail.focusText.length > 0) {
      return this.detail.focusText;
    }
    if (this.detail.workState === 'tool') return L('Running tools…');
    if (this.detail.workState === 'thinking') return L('Thinking…');
    if (this.detail.workState === 'replying') return L('Replying…');
    if (this.detail.workState === 'waiting') return L('Waiting for model response…');
    return L('Working…');
  }

  private hasParsedToolDiff(tc: ToolCallDetailDto): boolean {
    return tc.diff.length > 0 && parseUnifiedDiff(tc.diff).length > 0;
  }

  private pendingProposals(): Array<MessageProposalDto> {
    if (this.detail === null) {
      return [];
    }
    return this.detail.proposals.filter((p: MessageProposalDto) => p.status === 'pending');
  }

  private unacknowledgedDeclinedProposals(): Array<MessageProposalDto> {
    if (this.detail === null) {
      return [];
    }
    const myId = AppStore.instance.world.status.ownerId;
    return this.detail.proposals.filter(
      (p: MessageProposalDto) => p.status === 'declined' && !p.acknowledged && p.authorId === myId
    );
  }

  private proposalAuthorLabel(prop: MessageProposalDto): string {
    const myId = AppStore.instance.world.status.ownerId;
    if (myId.length > 0 && prop.authorId === myId) {
      return `${prop.authorName} (${L('You')})`;
    }
    return prop.authorName;
  }

  private proposalOneLinePreview(prop: MessageProposalDto): string {
    const clean = prop.text.replace(/\s+/g, ' ').trim();
    if (prop.approvePlan && clean.length === 0) {
      return L('Approve & Start');
    }
    if (prop.requestId.length > 0 && clean.length > 0) {
      return `${L('Answer')}: ${clean}`;
    }
    if (clean.length > 0) {
      return clean;
    }
    if (prop.attachmentsCount > 0) {
      return `${prop.attachmentsCount} ${L('Files')}`;
    }
    return L('Message');
  }

  private resolvedBaseBranch(sess: SessionTreeRowDto): string {
    if (this.catalog !== null && this.catalog.defaultBranch.trim().length > 0) {
      return this.catalog.defaultBranch.trim();
    }
    const projs = AppStore.instance.world.projects;
    for (let i = 0; i < projs.length; i++) {
      if (
        projs[i].machineId === sess.machineId &&
        projs[i].projectId === sess.projectId &&
        projs[i].defaultBranch.trim().length > 0
      ) {
        return projs[i].defaultBranch.trim();
      }
    }
    if (sess.branch.length > 0 && sess.branch !== 'main' && sess.branch !== 'master') {
      return 'main';
    }
    return '';
  }

  private gitGlyphState(sess: SessionTreeRowDto): string {
    if (sess.gitPrNumber > 0) {
      const st = sess.gitPrState.trim().toLowerCase();
      if (st === 'merged') return 'merged';
      if (st === 'closed') return 'closed';
      return 'pr_open';
    }
    if (this.sessionHasChanges(sess) && sess.gitMarkKind.length === 0) {
      return 'branch';
    }
    return 'branch';
  }

  private gitToneHex(sess: SessionTreeRowDto): string {
    if (sess.gitPrNumber > 0) {
      const st = sess.gitPrState.trim().toLowerCase();
      if (st === 'merged') return this.palette.gitMerged;
      if (st === 'closed') return this.palette.gitDel;
      if (st === 'draft') return this.palette.inkSecondary;
      return this.palette.gitAdd;
    }
    if (this.sessionHasChanges(sess)) {
      return this.palette.gitDirty;
    }
    if (sess.gitMarkKind === 'branch') {
      return this.palette.gitAdd;
    }
    return this.palette.inkSecondary;
  }

  private gitPrimaryActionBgHex(sess: SessionTreeRowDto): string {
    return applyAlphaToHex(this.gitToneHex(sess), this.palette.isDark ? '2E' : '1F');
  }

  private gitPrimaryActionBorderHex(sess: SessionTreeRowDto): string {
    return applyAlphaToHex(this.gitToneHex(sess), this.palette.isDark ? '54' : '42');
  }

  private gitDeliveryHeadline(sess: SessionTreeRowDto): string {
    if (sess.gitPrNumber > 0) {
      const st = sess.gitPrState.trim().toLowerCase();
      const stateWord =
        st === 'merged'
          ? L('Merged')
          : st === 'draft'
            ? 'Draft'
            : st === 'closed'
              ? 'Closed'
              : L('Open');
      return `#${sess.gitPrNumber} · ${stateWord}`;
    }
    if (this.sessionHasChanges(sess)) {
      return L('Uncommitted changes');
    }
    if (sess.gitMarkKind === 'branch') {
      return L('Branch');
    }
    return L('Branch');
  }

  private availableGitQuickActions(sess: SessionTreeRowDto): Array<GitQuickActionSpec> {
    if (sess.branch.length === 0) {
      return [];
    }
    const prSt = sess.gitPrState.trim().toLowerCase();
    if (prSt === 'merged') {
      return [];
    }
    const hasOpenPr = sess.gitPrNumber > 0 && prSt !== 'closed';
    if (this.sessionHasChanges(sess)) {
      if (hasOpenPr) {
        return [
          {
            id: 'commitPush',
            titleKey: 'Commit & Push',
            askKey: 'Commit and push the current changes',
          },
          {
            id: 'commitOnly',
            titleKey: 'Commit Only',
            askKey: 'Commit the current changes without pushing',
          },
        ];
      }
      return [
        {
          id: 'commitPushPr',
          titleKey: 'Commit, Push & Create PR',
          askKey: 'Commit and push the current changes, then open a pull request',
        },
        {
          id: 'commitPushDraft',
          titleKey: 'Commit, Push & Create Draft PR',
          askKey: 'Commit and push the current changes, then open a draft pull request',
        },
        {
          id: 'commitPush',
          titleKey: 'Commit & Push',
          askKey: 'Commit and push the current changes',
        },
        {
          id: 'commitOnly',
          titleKey: 'Commit Only',
          askKey: 'Commit the current changes without pushing',
        },
      ];
    }
    if (!hasOpenPr) {
      return [
        {
          id: 'createPr',
          titleKey: 'Create PR',
          askKey: 'Open a pull request for this branch',
        },
        {
          id: 'createDraft',
          titleKey: 'Create Draft PR',
          askKey: 'Open a draft pull request for this branch',
        },
      ];
    }
    return [];
  }

  private handleMoreRemoteDesktop(): void {
    const mid = this.detail?.session?.machineId ?? '';
    this.moreMenuOpen = false;
    triggerLightHaptic();
    if (mid.length > 0) {
      this.openMachineRemoteDesktop(mid);
    }
  }

  private handleUnarchiveCurrentSession(): void {
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      eng.archiveSessionTree(this.effectiveMachineId(), this.sessionId, false).catch(() => {});
    }
  }

  private copyAgentStepReply(step: RichTranscriptStepDto): void {
    const payload = step.copyableTurnReply.length > 0 ? step.copyableTurnReply : step.text;
    copyTextToClipboard(payload);
    triggerLightHaptic();
    this.copiedReplyStepId = step.id;
    setTimeout(() => {
      if (this.copiedReplyStepId === step.id) {
        this.copiedReplyStepId = '';
      }
    }, 1500);
  }

  private handleInterruptCurrentSession(): void {
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      eng.interruptSession(this.effectiveMachineId(), this.sessionId);
    }
  }

  private handleContinueInCurrentFolder(): void {
    const sw = this.detail?.failedWorkspaceSwitch ?? null;
    if (sw !== null) {
      this.continueInCurrentFolder(sw);
    }
  }

  private handleRetryWorkspaceSwitch(): void {
    const sw = this.detail?.failedWorkspaceSwitch ?? null;
    if (sw !== null) {
      this.retryFailedWorkspaceSwitch(sw);
    }
  }

  private handleRetrySessionFailure(): void {
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      eng
        .sendRichMessage(
          this.effectiveMachineId(),
          this.sessionId,
          L('Continue the interrupted task.')
        )
        .catch(() => {});
    }
  }

  private handleMoveQueuedRunUp(runId: string, idx: number): void {
    const runs = this.detail?.queuedRuns ?? [];
    if (idx > 0 && idx < runs.length) {
      this.runQueueOp('REORDER', runId, runs[idx - 1].runId);
    }
  }

  private handleMergeAllQueuedRuns(): void {
    const runs = this.detail?.queuedRuns ?? [];
    this.mergeAllQueuedRuns(runs);
  }

  private handleResumeOrSteerQueue(): void {
    if (this.detail !== null && this.detail.queuePaused) {
      this.runQueueOp('RESUME_QUEUE');
    } else {
      const runs = this.detail?.queuedRuns ?? [];
      this.steerAllQueuedRuns(runs);
    }
  }

  private stepQuestionDelta(delta: number): void {
    const total = this.detail?.pendingRequests[0]?.questionSteps.length ?? 0;
    const cur = this.clampedQuestionIdx(total);
    const nextIdx = cur + delta;
    if (nextIdx >= 0 && nextIdx < total) {
      triggerLightHaptic();
      this.inlinePromptFocused = false;
      this.questionStepIdx = nextIdx;
    }
  }

  private handleQuestionInputSubmit(): void {
    const req = this.detail?.pendingRequests[0] ?? null;
    if (req === null) {
      return;
    }
    if (this.areAllRequiredQuestionsAnswered(req.questionSteps)) {
      this.submitQuestionWizard(req, false);
    } else if (req.questionSteps.length > 1) {
      const nxt = this.nextUnansweredQuestionStep(req.questionSteps, this.questionStepIdx);
      if (nxt >= 0) {
        this.questionStepIdx = nxt;
      }
    }
  }

  private handleQuestionAction(dismiss: boolean): void {
    const req = this.detail?.pendingRequests[0] ?? null;
    if (req !== null) {
      this.submitQuestionWizard(req, dismiss);
    }
  }

  private advanceToNextUnansweredQuestion(): void {
    const req = this.detail?.pendingRequests[0] ?? null;
    if (req !== null) {
      const nxt = this.nextUnansweredQuestionStep(
        req.questionSteps,
        this.clampedQuestionIdx(req.questionSteps.length)
      );
      if (nxt >= 0) {
        triggerLightHaptic();
        this.inlinePromptFocused = false;
        this.questionStepIdx = nxt;
      }
    }
  }

  private handleQuestionHorizontalSwipe(offsetX: number): void {
    const total = this.detail?.pendingRequests[0]?.questionSteps.length ?? 0;
    if (total <= 1 || this.inlinePromptFocused || this.requestSubmitting) {
      return;
    }
    const cur = this.clampedQuestionIdx(total);
    if (offsetX < -36 && cur + 1 < total) {
      triggerLightHaptic();
      this.questionStepIdx = cur + 1;
    } else if (offsetX > 36 && cur > 0) {
      triggerLightHaptic();
      this.questionStepIdx = cur - 1;
    }
  }

  private handleGrantFullAccessApproval(): void {
    const req = this.detail?.pendingRequests[0] ?? null;
    if (req !== null) {
      this.approvalScope = 'full_access';
      this.approvalPickedFullInModes = false;
      this.approvalShowingModes = false;
      this.applyRuntimeMode('full_access').then(() => {
        this.submitRuntimeDecision(req, 'accept_for_session');
      });
    }
  }

  private handleApproveActiveTool(): void {
    const req = this.detail?.pendingRequests[0] ?? null;
    const ap = req?.toolApproval ?? null;
    if (req !== null && ap !== null) {
      this.approveToolWithScope(req, ap);
    }
  }

  private handleDeclineActiveRequest(): void {
    const req = this.detail?.pendingRequests[0] ?? null;
    if (req !== null && !this.requestSubmitting) {
      this.submitRuntimeDecision(req, 'decline');
    }
  }

  private handleReviseActivePlan(): void {
    const req = this.detail?.pendingRequests[0] ?? null;
    if (req !== null && this.planFeedbackText.trim().length > 0) {
      this.submitRuntimeDecision(req, 'revise_plan', this.planFeedbackText.trim());
    }
  }

  private handleApproveActivePlan(): void {
    const req = this.detail?.pendingRequests[0] ?? null;
    if (req !== null) {
      this.submitRuntimeDecision(req, 'approve_plan');
    }
  }

  private handleSecretInputAction(dismiss: boolean): void {
    const req = this.detail?.pendingRequests[0] ?? null;
    if (req !== null) {
      this.submitSecretInputRequest(req, dismiss);
    }
  }

  private handleStopSelectedBgTask(): void {
    const id = this.selectedBackgroundTask()?.taskId ?? '';
    if (id.length > 0) {
      this.stopBgTask(id);
    }
  }

  private copyCurrentGitBranch(): void {
    const b = this.detail?.session?.branch ?? '';
    if (b.length > 0) {
      copyTextToClipboard(b);
      triggerLightHaptic();
      AppStore.instance.showToast(L('Copied'));
    }
  }

  private openCurrentGitPrUrl(): void {
    const url = this.detail?.session?.gitPrUrl ?? '';
    if (url.length > 0) {
      this.gitPopoverOpen = false;
      AppStore.instance.openExternalUrl(url);
    }
  }

  private triggerPrimaryGitDeliveryAction(): void {
    const sess = this.detail?.session ?? null;
    if (sess !== null) {
      const acts = this.availableGitQuickActions(sess);
      if (acts.length > 0) {
        this.sendQuickPrompt(L(acts[0].askKey));
      }
    }
  }

  private confirmPendingProviderSwitch(): void {
    const sw = this.pendingProviderSwitch;
    if (sw !== null) {
      this.commitModelAndEffortSelection(sw.providerId, sw.modelSlug, sw.effort, true);
    }
  }

  private confirmArchiveCurrentSession(): void {
    const del =
      this.archiveDeleteFiles && this.archiveCheck !== null
        ? this.archiveCheck.localFiles.slice()
        : [];
    this.commitArchiveSession(del);
  }

  build() {
    Stack() {
      Column() {
        // Top Bar (0 params, reads this.detail directly)
        this.renderTopBar()

        if (this.detail === null) {
          Column({ space: 12 }) {
            MovingMarkView({
              sizeVp: 28,
              motion: 'pulse',
              isDark: this.palette.isDark,
            })
            Text(L('Reading the session…'))
              .fontSize(13)
              .fontColor(this.palette.inkSecondary)
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
        } else {
          // Main Scrollable Transcript List (includes inline active spine, git capsule, queue, question & plan review)
          this.renderTranscriptList()

          // Pinned Bottom Stack: ONLY Collaborator Proposals + ToolApproval / SecretInput
          this.renderBottomPinnedStack()

          // Persistent Composer (hidden while inline question/plan feedback TextInput is focused) or ObserverBar
          this.renderComposerArea()
        }
      }
      .width('100%')
      .height('100%')
      .backgroundColor(this.palette.bg)

      // Anchored Top-Right More Action Menu Popover
      if (this.moreMenuOpen) {
        this.renderMoreActionMenuOverlay()
      }

      // SessionGitPopoverCard Modal
      if (this.gitPopoverOpen) {
        this.renderSessionGitPopoverModal()
      }

      // Mid-Session Model & Reasoning Effort Picker Modal
      if (this.modelSheetOpen) {
        this.renderModelPickerModal()
      }

      // Inline Rename / Archive / Delete / Remove Share Modals
      if (this.renameModalOpen) {
        this.renderRenameSessionModal()
      }
      if (this.archiveModalOpen) {
        this.renderArchiveConfirmModal()
      }
      if (this.deleteModalOpen) {
        this.renderDeleteConfirmModal()
      }
      if (this.removeShareModalOpen) {
        this.renderRemoveShareConfirmModal()
      }

      // Background Tasks, Mark Note, Rewind/Fork, Shell & Attach/Permission Modals
      if (this.bgSheetOpen && this.detail !== null) {
        this.renderBackgroundTasksSheet()
      }
      if (this.markModalOpen) {
        this.renderMarkNoteModal()
      }
      if (this.rewindModalOpen) {
        this.renderRewindForkModal()
      }
      if (this.shellModalOpen) {
        this.renderShellModal()
      }
      if (this.attachSheetOpen) {
        this.renderAttachAndModeModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  // --- Top Bar, Collaborator Faces & Anchored Action Menu ---

  @Builder
  renderAgentIcon(agentIdOrName: string, sizeVp: number) {
    AgentLogoView({
      agentId: agentIdOrName,
      sizeVp: sizeVp,
      isDark: this.palette.isDark,
    })
  }

  @Builder
  renderTopBar() {
    Stack({ alignContent: Alignment.Center }) {
      // Layer 1: Left & Right 40vp circular vector action buttons
      Row({ space: 8 }) {
        if (this.showBackButton) {
          Row() {
            HermeshSymbol({
              name: 'chevron.left',
              sizeVp: 18,
              color: this.palette.ink,
              strokeWidth: 2.0,
            })
          }
          .width(40)
          .height(40)
          .borderRadius(20)
          .justifyContent(FlexAlign.Center)
          .backgroundColor(this.palette.surface)
          .border({ width: 0.5, color: this.palette.border })
          .shadow({
            radius: 6,
            color: this.palette.isDark ? '#26000000' : '#0D000000',
            offsetX: 0,
            offsetY: 2,
          })
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.closeSession();
          })
        } else if (!this.sidebarExpanded && !this.railVisible) {
          Stack({ alignContent: Alignment.TopEnd }) {
            Row() {
              HermeshSymbol({
                name: 'sidebar.left',
                sizeVp: 18,
                color: this.palette.ink,
                strokeWidth: 1.9,
              })
            }
            .width(40)
            .height(40)
            .borderRadius(20)
            .justifyContent(FlexAlign.Center)
            .backgroundColor(this.palette.surface)
            .border({ width: 0.5, color: this.palette.border })
            .shadow({
              radius: 6,
              color: this.palette.isDark ? '#26000000' : '#0D000000',
              offsetX: 0,
              offsetY: 2,
            })

            if (this.attentionBadgeCount > 0) {
              Row()
                .width(8.5)
                .height(8.5)
                .borderRadius(4.25)
                .backgroundColor(this.palette.indicatorOrange)
                .border({ width: 1.5, color: this.palette.surface })
            }
          }
          .width(40)
          .height(40)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.setDrawerOpen(true);
          })
        } else {
          Row()
            .width(40)
            .height(40)
        }

        Blank()

        Row({ space: 6 }) {
          if (this.detail !== null && this.detail.presence.length > 0 && !this.isObserverOnly()) {
            this.renderPresenceCircles()
          }

          Row() {
            HermeshSymbol({
              name: 'ellipsis',
              sizeVp: 18,
              color: this.palette.ink,
            })
          }
          .width(40)
          .height(40)
          .borderRadius(20)
          .justifyContent(FlexAlign.Center)
          .backgroundColor(this.palette.surface)
          .border({ width: 0.5, color: this.palette.border })
          .shadow({
            radius: 6,
            color: this.palette.isDark ? '#26000000' : '#0D000000',
            offsetX: 0,
            offsetY: 2,
          })
          .onClick(() => {
            triggerLightHaptic();
            this.moreMenuOpen = !this.moreMenuOpen;
          })
        }
      }
      .width('100%')

      // Layer 2: Mathematically centered 42vp Title Capsule -> SessionInfoSheet
      Column({ space: 1 }) {
        Text(this.sessionTitle())
          .fontSize(14)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })

        if (this.syncText.length > 0) {
          Text(this.syncText)
            .fontSize(10.5)
            .fontColor(this.syncOffline ? this.palette.warning : this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        } else if (this.detail !== null && this.detail.session !== null) {
          Row({ space: 4 }) {
            if (!this.isSessionMachineOnline(this.detail.session)) {
              Row()
                .width(5.5)
                .height(5.5)
                .borderRadius(3)
                .backgroundColor(this.palette.indicatorOrange)
            }
            Text(
              `${
                this.detail.shareInfo.isSharedWithMe && this.detail.shareInfo.sharedByName.length > 0
                  ? `${this.detail.shareInfo.sharedByName} · `
                  : ''
              }${this.detail.session.machineName}/${this.detail.session.projectId}`
            )
              .fontSize(10.5)
              .fontColor(this.palette.inkSecondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }
      }
      .height(42)
      .padding({ left: 16, right: 16 })
      .constraintSize({
        maxWidth:
          this.detail !== null && this.detail.presence.length > 0 && !this.isObserverOnly()
            ? 166
            : 220,
      })
      .justifyContent(FlexAlign.Center)
      .alignItems(HorizontalAlign.Center)
      .backgroundColor(this.palette.surface)
      .borderRadius(21)
      .border({ width: 0.5, color: this.palette.border })
      .shadow({
        radius: 8,
        color: this.palette.isDark ? '#28000000' : '#0E000000',
        offsetX: 0,
        offsetY: 2,
      })
      .onClick(() => {
        this.openSessionInfoSheet();
      })
    }
    .width('100%')
    .padding({ left: 14, right: 14, top: 6, bottom: 6 })
    .backgroundColor(this.palette.bg)
  }

  @Builder
  renderPresenceCircles() {
    if (this.detail !== null && this.detail.presence.length > 0) {
      Row({ space: -6 }) {
        ForEach(
          this.detail.presence.slice(0, 2),
          (v: SessionViewerPresenceDto, idx: number) => {
            Stack({ alignContent: Alignment.BottomEnd }) {
              Stack() {
                Row() {
                  Text(avatarInitialForName(v.name))
                    .fontSize(11)
                    .fontWeight(FontWeight.Bold)
                    .fontColor('#FFFFFF')
                }
                .width(24)
                .height(24)
                .borderRadius(12)
                .justifyContent(FlexAlign.Center)
                .backgroundColor(avatarColorForSeed(v.ownerId.length > 0 ? v.ownerId : v.name))

                if (v.avatarUrl.trim().startsWith('https://')) {
                  Image(v.avatarUrl.trim())
                    .width(24)
                    .height(24)
                    .borderRadius(12)
                    .objectFit(ImageFit.Cover)
                }
              }
              .width(24)
              .height(24)
              .borderRadius(12)
              .clip(true)
              .opacity(v.online ? 1.0 : 0.48)
              .border({ width: 1.5, color: this.palette.surface })

              if (v.online) {
                Row()
                  .width(8)
                  .height(8)
                  .borderRadius(4)
                  .backgroundColor(this.palette.success)
                  .border({ width: 1.2, color: this.palette.surface })
              }
            }
            .zIndex(10 - idx)
          },
          (v: SessionViewerPresenceDto, idx: number) => `pres-${v.ownerId}-${v.online}-${v.avatarUrl}-${idx}`
        )
      }
      .height(40)
      .padding({ left: 8, right: 8 })
      .alignItems(VerticalAlign.Center)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.border })
      .shadow({
        radius: 6,
        color: this.palette.isDark ? '#26000000' : '#0D000000',
        offsetX: 0,
        offsetY: 2,
      })
      .onClick(() => {
        this.openShareWhoSheet();
      })
    }
  }

  @Builder
  renderMoreMenuRow(iconName: string, label: string, subtitle: string, destructive: boolean, action: () => void) {
    Row({ space: 10 }) {
      HermeshSymbol({
        name: iconName,
        sizeVp: 17,
        color: destructive ? this.palette.danger : this.palette.inkSecondary,
      })
      Column({ space: 1 }) {
        Text(label)
          .fontSize(14)
          .fontWeight(FontWeight.Medium)
          .fontColor(destructive ? this.palette.danger : this.palette.ink)
        if (subtitle.length > 0) {
          Text(subtitle)
            .fontSize(11)
            .fontColor(this.palette.inkSecondary)
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
    .padding({ left: 14, right: 14, top: 10, bottom: 10 })
    .onClick(() => {
      action();
    })
  }

  @Builder
  renderMoreActionMenuOverlay() {
    Stack({ alignContent: Alignment.TopEnd }) {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('rgba(0,0,0,0.02)')
        .onClick(() => {
          this.moreMenuOpen = false;
        })

      if (this.detail !== null && this.detail.session !== null) {
        Column() {
          if (this.detail.shareInfo.isSharedWithMe) {
            this.renderMoreMenuRow('plusminus', L('Changes'), '', false, () => {
              this.openSessionChangesSheet(0);
            })
            if (this.detail.presence.length > 0) {
              this.renderMoreMenuRow('person.2', L('Who’s Here'), '', false, () => {
                this.openShareWhoSheet();
              })
            }
            Divider()
              .color(this.palette.borderSubtle)
              .strokeWidth(0.5)
            this.renderMoreMenuRow('trash', L('Remove This Share…'), '', true, () => {
              this.moreMenuOpen = false;
              triggerLightHaptic();
              this.removeShareModalOpen = true;
            })
          } else {
            this.renderMoreMenuRow('folder', L('Project Files'), '', false, () => {
              this.pushFolderRoute('');
            })

            if (this.sessionHasChanges(this.detail.session)) {
              this.renderMoreMenuRow('plusminus', L('Changes'), '', false, () => {
                this.openSessionChangesSheet(0);
              })
            }

            if (this.detail.backgroundTasks.length > 0) {
              this.renderMoreMenuRow(
                'terminal',
                L('Background Tasks'),
                this.detail.activeBackgroundCount > 0 ? L('%lld running', this.detail.activeBackgroundCount) : '',
                false,
                () => {
                  this.moreMenuOpen = false;
                  triggerLightHaptic();
                  this.selectedBgTaskId = '';
                  this.confirmStopAllBg = false;
                  this.bgSheetOpen = true;
                }
              )
            }

            if (
              !this.detail.session.isHer ||
              this.machineSupportsScreen(this.detail.session.machineId)
            ) {
              Divider()
                .color(this.palette.borderSubtle)
                .strokeWidth(0.5)
            }

            if (!this.detail.session.isHer) {
              this.renderMoreMenuRow('person.badge.plus', L('Invite to Collaborate…'), '', false, () => {
                this.openCollaborateInviteSheet();
              })

              if (this.detail.shareInfo.shares.length > 0 || this.detail.presence.length > 0) {
                this.renderMoreMenuRow('person.2', L('Who’s Here'), '', false, () => {
                  this.openShareWhoSheet();
                })
              }

              this.renderMoreMenuRow('square.and.arrow.up', L('Share…'), '', false, () => {
                this.openPublishWebSheet();
              })

              if (this.sessionTurnCount() > 0 && this.isSessionMachineOnline(this.detail.session)) {
                this.renderMoreMenuRow('git.branch', L('Fork Session'), '', false, () => {
                  this.forkWholeSessionFromMenu();
                })
              }

              if (this.detail.migrationTargets.length > 0) {
                this.renderMoreMenuRow('arrow.left.arrow.right', L('Continue On'), '', false, () => {
                  this.openMigrateSessionSheet();
                })
              }
            }

            if (this.machineSupportsScreen(this.detail.session.machineId)) {
              this.renderMoreMenuRow('display', L('Remote Desktop'), '', false, () => {
                this.handleMoreRemoteDesktop();
              })
            }

            Divider()
              .color(this.palette.borderSubtle)
              .strokeWidth(0.5)

            this.renderMoreMenuRow(
              this.detail.session.pinned ? 'pin.slash' : 'pin',
              this.detail.session.pinned ? L('Unpin') : L('Pin'),
              '',
              false,
              () => {
                this.toggleSessionPinnedFromMenu();
              }
            )

            this.renderMoreMenuRow('pencil', L('Rename'), '', false, () => {
              this.openInlineRenameModal();
            })

            this.renderMoreMenuRow(
              this.detail.session.status === 'archived' ? 'tray.and.arrow.up' : 'archivebox',
              this.detail.session.status === 'archived' ? L('Unarchive') : L('Archive'),
              '',
              false,
              () => {
                this.beginArchiveFromMenu();
              }
            )

            Divider()
              .color(this.palette.borderSubtle)
              .strokeWidth(0.5)

            this.renderMoreMenuRow('trash', L('Delete…'), '', true, () => {
              this.moreMenuOpen = false;
              triggerLightHaptic();
              this.deleteModalOpen = true;
            })
          }
        }
        .width(236)
        .margin({ top: 54, right: 14 })
        .backgroundColor(this.palette.surface)
        .borderRadius(16)
        .clip(true)
        .border({ width: 0.5, color: this.palette.border })
        .shadow({
          radius: 28,
          color: this.palette.isDark ? '#58000000' : '#26000000',
          offsetX: 0,
          offsetY: 10,
        })
      }
    }
    .width('100%')
    .height('100%')
  }

  // --- Scrollable Transcript List (Steps + Inline Active Spine, Git Capsule, Queue, Question & Plan Review) ---

  private toolRowReactiveStamp(step: RichTranscriptStepDto): string {
    if (step.toolCalls.length === 0) {
      return '';
    }
    const parts: Array<string> = [];
    for (let i = 0; i < step.toolCalls.length; i++) {
      const cid = step.toolCalls[i].callId;
      const open = this.expandedToolIds.includes(cid) ? '1' : '0';
      const loading = this.isToolBodyLoading(step.toolCalls[i]) ? 'L' : '';
      const inLen = this.toolFullInputMap[cid] !== undefined ? this.toolFullInputMap[cid].length : 0;
      const outLen = this.toolFullOutputMap[cid] !== undefined ? this.toolFullOutputMap[cid].length : 0;
      const cp = this.copiedToolId === cid ? 'C' : '';
      parts.push(`${cid}:${open}${loading}:${inLen}:${outLen}${cp}`);
    }
    return parts.join(',');
  }

  @Builder
  renderTranscriptList() {
    if (this.detail !== null) {
      List({ space: 13, scroller: this.listScroller }) {
        // Earlier history pagination button
        if (this.detail.hasEarlierItems) {
          ListItem() {
            Row({ space: 8 }) {
              if (this.loadingEarlier) {
                LoadingProgress()
                  .width(15)
                  .height(15)
                  .color(this.palette.inkSecondary)
              }
              Text(L('Load More'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
            }
            .padding({ left: 14, right: 14, top: 7, bottom: 7 })
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(16)
            .onClick(() => {
              this.loadEarlierMessages();
            })
          }
          .width('100%')
        }

        // Stuck migration banner
        if (this.hasPendingMigration()) {
          ListItem() {
            Row({ space: 10 }) {
              LoadingProgress()
                .width(16)
                .height(16)
                .color(this.palette.warning)
              Text(L('Moving…'))
                .fontSize(13)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
                .layoutWeight(1)
              Text(L('Cancel'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.danger)
                .onClick(() => {
                  this.abortStuckMigration();
                })
            }
            .width('100%')
            .padding(12)
            .backgroundColor(this.palette.warningSoft)
            .borderRadius(10)
            .border({ width: 0.5, color: this.palette.warning })
          }
        }

        // Archived read-only banner with leading 'archivebox' icon
        if (this.detail.session !== null && this.detail.session.status === 'archived') {
          ListItem() {
            Row({ space: 8 }) {
              HermeshSymbol({
                name: 'archivebox',
                sizeVp: 15,
                color: this.palette.inkSecondary,
              })
              Text(L('Archived: read-only.'))
                .fontSize(12.5)
                .fontColor(this.palette.inkSecondary)
                .layoutWeight(1)
              if (!this.detail.shareInfo.isSharedWithMe) {
                Text(L('Unarchive'))
                  .fontSize(12.5)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.brandAccent)
                  .onClick(() => {
                    this.handleUnarchiveCurrentSession();
                  })
              }
            }
            .width('100%')
            .padding({ left: 12, right: 12, top: 9, bottom: 9 })
            .backgroundColor(this.palette.fill)
            .borderRadius(10)
          }
        }

        // Transcript steps
        ForEach(
          this.detail.steps,
          (step: RichTranscriptStepDto) => {
            ListItem() {
              this.renderTranscriptStep(step)
            }
          },
          (step: RichTranscriptStepDto) =>
            `${step.id}-${step.text.length}-${step.streaming}-${step.isMine}-${step.runningToolCount}-${step.ignoredFilesSynced}-${this.isStepExpanded(step.id)}-${this.isStepExpanded('up-' + step.id)}-${this.isMigrationSynced(step.id)}-${this.syncingMigrationStepId === step.id}-${this.copiedReplyStepId === step.id}-${this.flashedItemId === step.id}-${this.attachmentThumbVersion}-${this.toolRowReactiveStamp(step)}`
        )

        // Trailing Item 1: Inline QuestionSteps or PlanReview
        if (
          this.detail.pendingRequests.length > 0 &&
          (this.detail.pendingRequests[0].kind === 'question' ||
            this.detail.pendingRequests[0].kind === 'plan_review')
        ) {
          ListItem() {
            this.renderInlineQuestionOrPlanItem()
          }
          .width('100%')
        }

        // Trailing Item 2: De-boxed TodoSpine + Live WorkStatus + Borderless Thinking + Background tasks + Transient retry
        if (
          this.detail.todos.length > 0 ||
          this.isSessionRunning() ||
          this.detail.reasoningText.length > 0 ||
          this.detail.activeBackgroundCount > 0 ||
          this.detail.transientRetry !== null
        ) {
          ListItem() {
            this.renderActiveSpineAndWorkState()
          }
          .width('100%')
        }

        // Trailing Item 3: Failure / Workspace Switch Recovery Card
        if (this.detail.failedWorkspaceSwitch !== null || this.detail.sessionFailure !== null) {
          ListItem() {
            this.renderFailureRecoveryItem()
          }
          .width('100%')
        }

        // Trailing Item 4: Settled Workspace Footer SessionGitCapsule [ #42 (or branch) | +14 −2 ]
        if (this.shouldShowGitCapsule()) {
          ListItem() {
            this.renderSessionGitCapsule()
          }
          .width('100%')
        }

        // Trailing Item 5: Right-Aligned QueuedStreamBar
        if (this.detail.queuedRuns.length > 0 || this.detail.queuePaused) {
          ListItem() {
            this.renderQueuedStreamBar()
          }
          .width('100%')
        }
      }
      .width('100%')
      .layoutWeight(1)
      .padding({ left: 18, right: 18, top: 10, bottom: 16 })
      .onScrollIndex(() => {
        this.noteInteraction();
      })
    }
  }

  @Builder
  renderTranscriptStep(step: RichTranscriptStepDto) {
    if (step.kind === 'turnEnd' && !step.isInterruption && step.turnTimeLine.length === 0) {
      Column()
        .width(0)
        .height(0)
    } else if (step.kind === 'turn' && step.wakeReason.length === 0 && step.turnTimeLine.length === 0) {
      Column()
        .width(0)
        .height(0)
    } else {
      Column({ space: 6 }) {
        // Centered muted time divider when turnTimeLine is non-empty
        if (step.turnTimeLine.length > 0) {
          Text(step.turnTimeLine)
            .fontSize(11.5)
            .fontColor(this.palette.inkTertiary)
            .width('100%')
            .textAlign(TextAlign.Center)
            .padding({ top: 4, bottom: 2 })
        }

        if (step.kind === 'turn') {
          if (step.wakeReason.length > 0) {
            Row({ space: 6 }) {
              Text(L('%@ finished', step.wakeReason))
                .fontSize(13)
                .fontColor(this.palette.inkSecondary)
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
              this.selectedBgTaskId = step.wakeReason;
              this.confirmStopAllBg = false;
              this.bgSheetOpen = true;
            })
          }
        } else if (step.kind === 'user') {
          this.renderUserPromptStep(step)
        } else if (step.kind === 'agent') {
          this.renderAgentStep(step)
        } else if (step.kind === 'tools') {
          this.renderToolsStep(step)
        } else if (step.kind === 'question') {
          this.renderSettledQuestionStep(step)
        } else if (step.kind === 'settledPlanReview') {
          this.renderSettledPlanReviewStep(step)
        } else if (step.kind === 'message') {
          this.renderMailMessageStep(step)
        } else if (step.kind === 'modelSwitch') {
          this.renderModelSwitchStep(step)
        } else if (step.kind === 'workspace') {
          this.renderWorkspaceStep(step)
        } else if (step.kind === 'migration') {
          this.renderMigrationStep(step)
        } else if (step.kind === 'turnEnd') {
          this.renderTurnEndStep(step)
        } else if (step.kind === 'error') {
          this.renderErrorStep(step)
        }
      }
      .width('100%')
      .padding(this.flashedItemId === step.id ? 6 : 0)
      .backgroundColor(this.flashedItemId === step.id ? this.palette.warningSoft : 'transparent')
      .borderRadius(12)
    }
  }

  private isHumanSenderStep(step: RichTranscriptStepDto): boolean {
    if (step.person.length > 0 || step.actorKind === 'person') {
      return true;
    }
    if (
      this.detail !== null &&
      this.detail.shareInfo.isSharedWithMe &&
      (step.actorKind === 'owner' || step.actorKind.length === 0)
    ) {
      return true;
    }
    return false;
  }

  @Builder
  renderUserBubbleContextMenu(step: RichTranscriptStepDto) {
    Column() {
      if (!this.isObserverOnly() && step.text.length > 0) {
        this.renderMoreMenuRow('arrowshape.turn.up.left', L('Reply'), '', false, () => {
          this.handleQuoteSelection(step, step.text, false, step.isMine);
        })
        this.renderMoreMenuRow('pencil', L('Mark'), '', false, () => {
          this.handleQuoteSelection(step, step.text, true, step.isMine);
        })
      }
      if (step.text.length > 0) {
        this.renderMoreMenuRow('doc.on.doc', L('Copy'), '', false, () => {
          copyTextToClipboard(step.text);
          triggerLightHaptic();
          AppStore.instance.showToast(L('Copied'));
        })
      }
      if (
        !this.isObserverOnly() &&
        step.turn > 0 &&
        this.detail?.session?.status !== 'archived' &&
        !(this.detail?.session?.isHer ?? false)
      ) {
        Divider()
          .color(this.palette.borderSubtle)
          .strokeWidth(0.5)
        this.renderMoreMenuRow('arrow.uturn.backward', L('Rewind to Here…'), '', false, () => {
          this.openRewindForTurn(step);
        })
        this.renderMoreMenuRow('git.branch', L('Fork from Here'), '', false, () => {
          this.executeForkFromTurn(step.turn, step.text);
        })
      }
    }
    .width(206)
    .backgroundColor(this.palette.surface)
    .borderRadius(14)
    .clip(true)
  }

  @Builder
  renderUserPromptStep(step: RichTranscriptStepDto) {
    Column({ space: 5 }) {
      // Non-owner sender header: human person avatar OR external agent / Her logo via AgentLogoView
      if (!step.isMine) {
        Row({ space: 5 }) {
          if (this.isHumanSenderStep(step)) {
            Row() {
              Text(
                avatarInitialForName(
                  step.person.length > 0
                    ? step.person
                    : step.actorLabel.length > 0
                      ? step.actorLabel
                      : this.detail?.shareInfo.sharedByName ?? '?'
                )
              )
                .fontSize(9.5)
                .fontWeight(FontWeight.Bold)
                .fontColor('#FFFFFF')
            }
            .width(16)
            .height(16)
            .borderRadius(8)
            .justifyContent(FlexAlign.Center)
            .backgroundColor(
              avatarColorForSeed(
                step.person.length > 0
                  ? step.person
                  : step.actorLabel.length > 0
                    ? step.actorLabel
                    : this.detail?.shareInfo.sharedByName ?? '?'
              )
            )
          } else {
            AgentLogoView({
              agentId: step.actorLabel.length > 0 ? step.actorLabel : 'Agent',
              sizeVp: 16,
              isDark: this.palette.isDark,
            })
          }

          Text(
            step.person.length > 0
              ? step.person
              : step.actorLabel.length > 0
                ? step.actorLabel
                : this.detail?.shareInfo.sharedByName ?? L('Agent')
          )
            .fontSize(11.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
        }
      }

      // Attachments: 72x72 photo thumbnails when cached, or vector SessionFileIconView chips -> pushRoute(SessionAttachment)
      if (step.attachments.length > 0) {
        Flex({ wrap: FlexWrap.Wrap, justifyContent: FlexAlign.End }) {
          ForEach(
            step.attachments,
            (att: AttachmentRefDto, aIdx: number) => {
              if (
                isRasterImagePathOrMime(att.name, att.mimeType) &&
                this.attachmentThumbMap[att.blobSha256] !== undefined
              ) {
                Image(this.attachmentThumbMap[att.blobSha256])
                  .width(72)
                  .height(72)
                  .borderRadius(12)
                  .objectFit(ImageFit.Cover)
                  .margin({ left: 6, bottom: 4 })
                  .border({ width: 0.5, color: this.palette.border })
                  .onClick(() => {
                    this.pushAttachmentRoute(att);
                  })
              } else {
                Row({ space: 6 }) {
                  SessionFileIconView({
                    name: att.name,
                    isDir: false,
                    sizeVp: 15,
                    isDark: this.palette.isDark,
                  })
                  Text(fileBaseNameOf(att.name))
                    .fontSize(12.5)
                    .fontColor(this.palette.ink)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                    .constraintSize({ maxWidth: 180 })
                }
                .height(32)
                .padding({ left: 10, right: 11 })
                .margin({ left: 6, bottom: 4 })
                .backgroundColor(this.palette.surfaceElevated)
                .borderRadius(16)
                .onClick(() => {
                  this.pushAttachmentRoute(att);
                })
              }
            },
            (att: AttachmentRefDto, aIdx: number) =>
              `uatt-${step.id}-${att.blobSha256}-${this.attachmentThumbMap[att.blobSha256] !== undefined}-${aIdx}`
          )
        }
        .width('100%')
      }

      // Right-aligned prompt bubble: brand blue (this.palette.bubble) for owner, borderless surfaceElevated for non-owner
      if (step.text.length > 0 || step.quotes.length > 0) {
        Column({ space: 7 }) {
          // Quoted snippets inside bubble -> tap scrolls to quoted step
          if (step.quotes.length > 0) {
            ForEach(
              step.quotes,
              (q: MessageQuoteDto, qIdx: number) => {
                Row({ space: 8 }) {
                  Column()
                    .width(3)
                    .borderRadius(1.5)
                    .alignSelf(ItemAlign.Stretch)
                    .backgroundColor(
                      q.mark
                        ? (this.palette.isDark ? '#FFC400' : '#E8A000')
                        : (step.isMine ? this.palette.bubbleText : this.palette.brandAccent)
                    )
                  Column({ space: 2 }) {
                    Text(q.own ? L('You') : this.agentDisplayName())
                      .fontSize(11)
                      .fontWeight(FontWeight.Bold)
                      .fontColor(step.isMine ? this.palette.bubbleText : this.palette.ink)
                      .opacity(step.isMine ? 0.92 : 1.0)
                    Text(`“${q.text}”`)
                      .fontSize(12)
                      .fontColor(step.isMine ? this.palette.bubbleText : this.palette.inkSecondary)
                      .opacity(step.isMine ? 0.86 : 1.0)
                      .maxLines(2)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                    if (q.note.length > 0) {
                      Text(q.note)
                        .fontSize(12)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(step.isMine ? this.palette.bubbleText : this.palette.ink)
                    }
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)
                }
                .width('100%')
                .padding(8)
                .backgroundColor(step.isMine ? 'rgba(255,255,255,0.16)' : this.palette.bg)
                .borderRadius(9)
                .onClick(() => {
                  this.scrollToQuotedItem(q.itemId);
                })
              },
              (_q: MessageQuoteDto, qIdx: number) => `uq-${step.id}-${qIdx}`
            )
          }

          if (step.text.length > 0) {
            if (this.isLongUserPrompt(step.text)) {
              Column({ space: 5 }) {
                Text(step.text)
                  .fontSize(15)
                  .lineHeight(22)
                  .fontColor(step.isMine ? this.palette.bubbleText : this.palette.ink)
                  .maxLines(this.isStepExpanded(`up-${step.id}`) ? 999 : 6)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .copyOption(CopyOptions.LocalDevice)

                Row({ space: 4 }) {
                  Text(
                    this.isStepExpanded(`up-${step.id}`)
                      ? L('Collapse')
                      : L('Expand')
                  )
                    .fontSize(12)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(step.isMine ? 'rgba(255,255,255,0.88)' : this.palette.brandAccent)
                  HermeshSymbol({
                    name: this.isStepExpanded(`up-${step.id}`) ? 'chevron.up' : 'chevron.down',
                    sizeVp: 11,
                    color: step.isMine ? '#E0FFFFFF' : this.palette.brandAccent,
                    strokeWidth: 2.0,
                  })
                }
                .padding({ top: 2 })
                .onClick(() => {
                  triggerLightHaptic();
                  this.toggleStepExpanded(`up-${step.id}`);
                })
              }
              .alignItems(HorizontalAlign.Start)
            } else {
              Text(step.text)
                .fontSize(15)
                .lineHeight(22)
                .fontColor(step.isMine ? this.palette.bubbleText : this.palette.ink)
                .copyOption(CopyOptions.LocalDevice)
            }
          }
        }
        .margin({ left: 48 })
        .constraintSize({ maxWidth: '86%' })
        .padding({ left: 14, right: 14, top: 9, bottom: 9 })
        .backgroundColor(step.isMine ? this.palette.bubble : this.palette.surfaceElevated)
        .borderRadius(18)
        .alignItems(HorizontalAlign.Start)
        .bindContextMenu(this.renderUserBubbleContextMenu(step), ResponseType.LongPress)
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.End)
  }

  @Builder
  renderAgentStep(step: RichTranscriptStepDto) {
    Column({ space: 6 }) {
      MarkdownView({
        markdown: step.text,
        streaming: step.streaming,
        palette: this.palette,
        onQuoteReply: (selectedText: string, annotate: boolean) => {
          this.handleQuoteSelection(step, selectedText, annotate, false);
        },
        onOpenFileRef: (path: string, line: number | null, endLine?: number | null) => {
          this.pushFileRoute(path, step.runId, line ?? 0, endLine ?? 0);
        },
        onRunShell: (command: string, destructive: boolean) => {
          this.triggerShellRun(command, destructive);
        },
      })

      // Deliverable preview chips with 22x22 borderRadius(6) tinted DeliverableIconWell + SessionFileIconView
      if (step.deliverables.length > 0) {
        Flex({ wrap: FlexWrap.Wrap }) {
          ForEach(
            step.deliverables,
            (deliv: DeliverableItemDto, dIdx: number) => {
              Row({ space: 8 }) {
                Stack({ alignContent: Alignment.Center }) {
                  if (deliv.kind === 'html') {
                    HermeshSymbol({
                      name: 'globe',
                      sizeVp: 14,
                      color: this.palette.isDark ? '#F78C45' : '#D4590F',
                    })
                  } else {
                    SessionFileIconView({
                      name: deliv.path.length > 0 ? deliv.path : deliv.label,
                      isDir: false,
                      sizeVp: 14,
                      isDark: this.palette.isDark,
                    })
                  }
                }
                .width(22)
                .height(22)
                .borderRadius(6)
                .backgroundColor(deliverableWellBgHex(deliv.kind, this.palette.isDark))

                Text(deliv.label)
                  .fontFamily(deliv.mono ? 'monospace' : 'sans-serif')
                  .fontSize(deliv.mono ? 12.5 : 13.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
                  .maxLines(2)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
              .padding({ left: 6.5, right: 11.5, top: 5.5, bottom: 5.5 })
              .margin({ right: 7, bottom: 7 })
              .backgroundColor(this.palette.surface)
              .borderRadius(10)
              .border({ width: 0.5, color: this.palette.border })
              .shadow({
                radius: 3,
                color: this.palette.isDark ? '#28000000' : '#0E000000',
                offsetX: 0,
                offsetY: 1,
              })
              .onClick(() => {
                this.pushFileRoute(deliv.path, step.runId, 0, 0);
              })
            },
            (deliv: DeliverableItemDto, dIdx: number) => `deliv-${step.id}-${deliv.path}-${dIdx}`
          )
        }
        .width('100%')
        .padding({ top: 3 })
      }

      // Quiet 28x28 icon-only Copy Reply button aligned with leading prose edge
      if (step.isReplyEnd && !step.streaming) {
        Row() {
          Row() {
            HermeshSymbol({
              name: this.copiedReplyStepId === step.id ? 'checkmark' : 'doc.on.doc',
              sizeVp: 14,
              color: this.copiedReplyStepId === step.id ? this.palette.success : this.palette.inkTertiary,
              strokeWidth: this.copiedReplyStepId === step.id ? 2.2 : 1.75,
            })
          }
          .width(28)
          .height(28)
          .borderRadius(7)
          .justifyContent(FlexAlign.Center)
          .onClick(() => {
            this.copyAgentStepReply(step);
          })
        }
        .width('100%')
        .margin({ left: -6 })
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderToolsStep(step: RichTranscriptStepDto) {
    if (step.toolCalls.length === 1) {
      this.renderSingleToolRow(step.toolCalls[0], false)
    } else if (step.toolCalls.length > 1) {
      Column({ space: 6 }) {
        // Folded multi-call summary header (no LoadingProgress spinner; rotating vector chevron)
        Row({ space: 6 }) {
          Text(step.stepSummary)
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
            .opacity(step.runningToolCount > 0 ? (this.liveNowSec % 2 === 0 ? 1.0 : 0.65) : 1.0)
            .animation({ duration: 600, curve: Curve.EaseInOut })
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          HermeshSymbol({
            name: 'chevron.right',
            sizeVp: 11,
            color: this.palette.inkTertiary,
            strokeWidth: 2.0,
          })
          .rotate({ angle: this.isStepExpanded(step.id) ? 90 : 0 })
          .animation({ duration: 180, curve: Curve.FastOutSlowIn })
        }
        .padding({ top: 2, bottom: 2 })
        .onClick(() => {
          this.toggleStepExpanded(step.id);
        })

        // Expanded individual ToolCallDetailDto rows indented with a clean 1.5vp left hairline
        if (this.isStepExpanded(step.id)) {
          Scroll() {
            Column({ space: 2 }) {
              ForEach(
                step.toolCalls,
                (tc: ToolCallDetailDto, tIdx: number) => {
                  this.renderSingleToolRow(tc, true)
                },
                (tc: ToolCallDetailDto, tIdx: number) =>
                  `tc-${step.id}-${tc.callId}-${tc.running}-${tc.output.length}-${this.isToolExpanded(tc.callId)}-${this.isToolBodyLoading(tc)}-${this.toolFullInputMap[tc.callId]?.length ?? 0}-${this.toolFullOutputMap[tc.callId]?.length ?? 0}-${tIdx}`
              )
            }
            .width('100%')
            .padding({ left: 11, top: 1, bottom: 1 })
            .border({ width: { left: 1.5 }, color: this.palette.border })
          }
          .align(Alignment.Top)
          .constraintSize({ maxHeight: 260 })
          .width('100%')
          .margin({ left: 3, top: 1 })
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder
  renderSingleToolRow(tc: ToolCallDetailDto, inGroupList: boolean) {
    Column({ space: 0 }) {
      Row({ space: 5 }) {
        Text(tc.toolVerb.length > 0 ? tc.toolVerb : tc.toolName)
          .fontSize(inGroupList ? 12.5 : 13)
          .fontWeight(FontWeight.Medium)
          .fontColor(tc.isError || tc.decision === 'deny' ? this.palette.danger : this.palette.inkSecondary)
          .opacity(tc.running && !tc.isError ? (this.liveNowSec % 2 === 0 ? 1.0 : 0.65) : 1.0)
          .animation({ duration: 600, curve: Curve.EaseInOut })
        if (tc.toolObject.length > 0) {
          Text(tc.toolObject)
            .fontFamily(tc.toolKind === 'shell' ? 'monospace' : 'sans-serif')
            .fontSize(inGroupList ? 11.5 : 12)
            .fontColor(this.palette.inkSecondary)
            .opacity(tc.toolKind === 'shell' ? 0.92 : 0.85)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .flexShrink(1)
        }
        if (this.isToolExpandable(tc)) {
          HermeshSymbol({
            name: 'chevron.right',
            sizeVp: 10.5,
            color: this.palette.inkTertiary,
            strokeWidth: 2.0,
          })
          .rotate({ angle: this.isToolExpanded(tc.callId) ? 90 : 0 })
          .animation({ duration: 180, curve: Curve.FastOutSlowIn })
        }
        Blank()
      }
      .width('100%')
      .padding({
        top: inGroupList ? 4.5 : 3,
        bottom: inGroupList ? 4.5 : 3,
      })
      .onClick(() => {
        this.toggleToolInlineExpanded(tc);
      })

      // Inline expanded Diff / Input / ANSI-colored Output right under the row
      if (this.isToolExpanded(tc.callId) && this.isToolExpandable(tc)) {
        Scroll() {
          Column({ space: 8 }) {
            if (this.hasParsedToolDiff(tc)) {
              ForEach(
                parseUnifiedDiff(tc.diff),
                (df: DiffFile, dIdx: number) => {
                  UnifiedDiffFileCard({
                    diffFile: df,
                    showHeader: true,
                    palette: this.palette,
                  })
                },
                (df: DiffFile, dIdx: number) => `ildf-${tc.callId}-${df.path}-${dIdx}`
              )
            }

            // Do not duplicate raw JSON Input when structured unified diff is already shown
            if (!this.hasParsedToolDiff(tc) && this.resolvedToolInputText(tc).length > 0) {
              Column({ space: 3 }) {
                Text(L('Input'))
                  .fontSize(10.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.inkTertiary)
                AnsiTerminalTextView({
                  rawText: this.resolvedToolInputText(tc),
                  palette: this.palette,
                  forceDark: false,
                  fontSizeVp: 11.5,
                })
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
            }

            if (!this.hasParsedToolDiff(tc) || tc.decision === 'deny') {
              Column({ space: 3 }) {
                if (this.resolvedToolInputText(tc).length > 0 || this.resolvedToolOutputText(tc).length > 0) {
                  Row() {
                    if (this.resolvedToolInputText(tc).length > 0) {
                      Text(L('Output'))
                        .fontSize(10.5)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.palette.inkTertiary)
                    }
                    Blank()
                    if (!this.isToolBodyLoading(tc) && this.resolvedToolOutputText(tc).length > 0) {
                      Row({ space: 4 }) {
                        HermeshSymbol({
                          name: this.copiedToolId === tc.callId ? 'checkmark' : 'doc.on.doc',
                          sizeVp: 11,
                          color:
                            this.copiedToolId === tc.callId
                              ? this.palette.success
                              : this.palette.inkTertiary,
                        })
                        Text(this.copiedToolId === tc.callId ? L('Copied') : L('Copy Output'))
                          .fontSize(10.5)
                          .fontColor(
                            this.copiedToolId === tc.callId
                              ? this.palette.success
                              : this.palette.inkTertiary
                          )
                      }
                      .onClick(() => {
                        copyTextToClipboard(stripTerminalEscapes(this.resolvedToolOutputText(tc)));
                        triggerLightHaptic();
                        this.copiedToolId = tc.callId;
                        setTimeout(() => {
                          if (this.copiedToolId === tc.callId) {
                            this.copiedToolId = '';
                          }
                        }, 1400);
                      })
                    }
                  }
                  .width('100%')
                }

                if (tc.decision === 'deny') {
                  Text(this.resolvedToolOutputText(tc))
                    .fontFamily('monospace')
                    .fontSize(11.5)
                    .fontColor(this.palette.danger)
                    .width('100%')
                } else if (this.resolvedToolOutputText(tc).length > 0) {
                  AnsiTerminalTextView({
                    rawText: this.resolvedToolOutputText(tc),
                    palette: this.palette,
                    forceDark: false,
                    fontSizeVp: 11.5,
                  })
                } else {
                  Text(
                    tc.running || this.isToolBodyLoading(tc)
                      ? L('Waiting for output…')
                      : L('(no output)')
                  )
                    .fontFamily('monospace')
                    .fontSize(11.5)
                    .fontColor(this.palette.inkTertiary)
                }
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
            }
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }
        .align(Alignment.Top)
        .constraintSize({ maxHeight: inGroupList ? 180 : 320 })
        .width('100%')
        .padding(this.hasParsedToolDiff(tc) && tc.decision !== 'deny' ? 0 : { left: 10, right: 10, top: 8, bottom: 8 })
        .margin({ top: 4, bottom: 5 })
        .backgroundColor(
          this.hasParsedToolDiff(tc) && tc.decision !== 'deny'
            ? Color.Transparent
            : this.palette.surfaceCode
        )
        .borderRadius(8)
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderSettledQuestionStep(step: RichTranscriptStepDto) {
    if (step.settledQuestionRows.length > 0) {
      Column({ space: 9 }) {
        if (step.questionResolutionTitle.length > 0) {
          Text(step.questionResolutionTitle)
            .fontSize(11.5)
            .fontColor(this.palette.inkSecondary)
        }
        ForEach(
          step.settledQuestionRows,
          (qr: SettledQuestionRowDto, qIdx: number) => {
            Column({ space: 5 }) {
              if (qr.prompt.length > 0) {
                Text(qr.prompt)
                  .fontSize(12.5)
                  .fontColor(this.palette.inkSecondary)
              }
              if (qr.choices.length > 0) {
                Column({ space: 0 }) {
                  ForEach(
                    qr.choices,
                    (ch: SettledQuestionChoiceDto, cIdx: number) => {
                      Column() {
                        if (cIdx > 0) {
                          Divider().color(this.palette.borderSubtle).strokeWidth(0.5)
                        }
                        Row({ space: 8 }) {
                          Row() {
                            HermeshSymbol({
                              name: 'checkmark',
                              sizeVp: 9.5,
                              color: this.palette.inkSecondary,
                              strokeWidth: 2.2,
                            })
                          }
                          .width(15)
                          .height(15)
                          .borderRadius(7.5)
                          .justifyContent(FlexAlign.Center)
                          .backgroundColor(this.palette.fill2)

                          Text(ch.text)
                            .fontSize(13.5)
                            .fontColor(this.palette.ink)
                          if (ch.recommended) {
                            Text(L('Recommended'))
                              .fontSize(10.5)
                              .fontColor(this.palette.inkSecondary)
                              .padding({ left: 6, right: 6, top: 1, bottom: 1 })
                              .borderRadius(5)
                              .border({ width: 0.5, color: this.palette.border })
                          }
                        }
                        .padding({ left: 10, right: 12, top: 7, bottom: 7 })
                      }
                    },
                    (_c: SettledQuestionChoiceDto, cIdx: number) => `sqc-${step.id}-${qIdx}-${cIdx}`
                  )
                }
                .backgroundColor(this.palette.surface)
                .borderRadius(9)
                .border({ width: 0.5, color: this.palette.border })
                .shadow({
                  radius: 2,
                  color: this.palette.isDark ? '#22000000' : '#0A000000',
                  offsetX: 0,
                  offsetY: 1,
                })
              } else if (qr.statusText.length > 0) {
                Row({ space: 8 }) {
                  Row() {
                    HermeshSymbol({
                      name: qr.status === 'timedOut' ? 'clock' : 'minus',
                      sizeVp: 9.5,
                      color: qr.status === 'timedOut' ? this.palette.indicatorOrange : this.palette.inkSecondary,
                      strokeWidth: 2.0,
                    })
                  }
                  .width(15)
                  .height(15)
                  .borderRadius(7.5)
                  .justifyContent(FlexAlign.Center)
                  .backgroundColor(qr.status === 'timedOut' ? this.palette.warningSoft : this.palette.fill2)

                  Text(qr.statusText)
                    .fontSize(12.5)
                    .fontColor(this.palette.inkSecondary)
                }
                .padding({ left: 10, right: 12, top: 7, bottom: 7 })
                .borderRadius(9)
                .border({ width: 0.5, color: this.palette.border })
              }
            }
            .alignItems(HorizontalAlign.Start)
          },
          (_qr: SettledQuestionRowDto, qIdx: number) => `sqr-${step.id}-${qIdx}`
        )
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder
  renderSettledPlanReviewStep(step: RichTranscriptStepDto) {
    Row({ space: 9 }) {
      Row() {
        HermeshSymbol({
          name: step.settledPlanApproved ? 'checkmark' : 'pencil',
          sizeVp: 10.5,
          color: step.settledPlanApproved ? this.palette.success : this.palette.inkSecondary,
          strokeWidth: 2.1,
        })
      }
      .width(18)
      .height(18)
      .borderRadius(9)
      .justifyContent(FlexAlign.Center)
      .backgroundColor(step.settledPlanApproved ? this.palette.successSoft : this.palette.fill2)
      .border({
        width: step.settledPlanApproved ? 0.5 : 0,
        color: this.palette.success,
      })

      Column({ space: 3 }) {
        Row({ space: 4 }) {
          Text(
            step.questionResolutionTitle.length > 0
              ? step.questionResolutionTitle
              : step.settledPlanApproved
                ? L('Plan approved')
                : L('Plan revision requested')
          )
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(step.settledPlanApproved ? this.palette.ink : this.palette.inkSecondary)

          if (step.settledPlanApproved && step.actorKind === 'owner') {
            Text('·')
              .fontSize(12)
              .fontColor(this.palette.inkTertiary)
            Text(L('Starting code'))
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
          }
        }

        if (!step.settledPlanApproved && step.settledPlanFeedback.trim().length > 0) {
          Text(step.settledPlanFeedback.trim())
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
        } else if (step.text.trim().length > 0) {
          Text(step.text.trim())
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
    .padding({ left: 12, right: 12, top: 10, bottom: 10 })
    .backgroundColor(this.palette.fill)
    .borderRadius(14)
    .border({ width: 0.5, color: this.palette.border })
    .alignItems(VerticalAlign.Top)
  }

  @Builder
  renderMailMessageStep(step: RichTranscriptStepDto) {
    Column({ space: 6 }) {
      Row({ space: 6 }) {
        HermeshSymbol({
          name: 'envelope',
          sizeVp: 13,
          color: this.palette.inkSecondary,
        })
        Text(
          step.mailDirection === 'incoming'
            ? L('Message from %@', step.mailName)
            : L('Message to %@', step.mailName)
        )
          .fontSize(11.5)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.inkSecondary)
      }

      MarkdownView({
        markdown: step.text,
        streaming: false,
        palette: this.palette,
      })
    }
    .width('100%')
    .padding({ left: 12, right: 12, top: 10, bottom: 10 })
    .backgroundColor(this.palette.fill)
    .borderRadius(12)
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderModelSwitchStep(step: RichTranscriptStepDto) {
    Row({ space: 10 }) {
      Row()
        .height(0.5)
        .backgroundColor(this.palette.separator)
        .layoutWeight(1)

      Row({ space: 5 }) {
        if (step.switchFromInstanceId.length > 0) {
          AgentLogoView({
            agentId: step.switchFromInstanceId,
            sizeVp: 14,
            isDark: this.palette.isDark,
          })
        }
        Text(step.switchFromLabel)
          .fontSize(11.5)
          .fontColor(this.palette.inkSecondary)
          .maxLines(1)

        HermeshSymbol({
          name: 'arrow.right',
          sizeVp: 10.5,
          color: this.palette.inkTertiary,
          strokeWidth: 2.0,
        })

        if (step.switchCrossProvider && step.switchToInstanceId.length > 0) {
          AgentLogoView({
            agentId: step.switchToInstanceId,
            sizeVp: 14,
            isDark: this.palette.isDark,
          })
        }
        Text(step.switchToLabel)
          .fontSize(11.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
          .maxLines(1)
      }

      Row()
        .height(0.5)
        .backgroundColor(this.palette.separator)
        .layoutWeight(1)
    }
    .width('100%')
    .padding({ top: 4, bottom: 4 })
  }

  @Builder
  renderWorkspaceStep(step: RichTranscriptStepDto) {
    Column({ space: 6 }) {
      Row({ space: 6 }) {
        HermeshSymbol({
          name: step.workspaceState === 'failed' ? 'exclamationmark.triangle' : 'git.branch',
          sizeVp: 13,
          color: step.workspaceState === 'failed' ? this.palette.danger : this.palette.inkTertiary,
        })
        Text(step.workspaceTitleText)
          .fontSize(13)
          .fontColor(step.workspaceState === 'failed' ? this.palette.danger : this.palette.inkSecondary)
        if (step.workspaceTitleCode.length > 0) {
          Text(step.workspaceTitleCode)
            .fontFamily('monospace')
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .flexShrink(1)
        }
        if (step.workspaceDetails.length > 0 || step.workspaceFailure.length > 0) {
          HermeshSymbol({
            name: 'chevron.right',
            sizeVp: 10.5,
            color: this.palette.inkTertiary,
            strokeWidth: 2.0,
          })
          .rotate({ angle: this.isStepExpanded(step.id) ? 90 : 0 })
          .animation({ duration: 180, curve: Curve.FastOutSlowIn })
        }
        Blank()
      }
      .width('100%')
      .onClick(() => {
        if (step.workspaceDetails.length > 0 || step.workspaceFailure.length > 0) {
          this.toggleStepExpanded(step.id);
        }
      })

      if (this.isStepExpanded(step.id)) {
        Column({ space: 4 }) {
          ForEach(
            step.workspaceDetails,
            (item: WorkspaceDetailItemDto, wIdx: number) => {
              Row({ space: 12 }) {
                Text(item.label)
                  .fontSize(11.5)
                  .fontColor(this.palette.inkTertiary)
                  .width(84)
                Text(item.value)
                  .fontFamily('monospace')
                  .fontSize(11.5)
                  .fontColor(this.palette.inkSecondary)
                  .layoutWeight(1)
                  .copyOption(CopyOptions.LocalDevice)
              }
              .width('100%')
            },
            (_item: WorkspaceDetailItemDto, wIdx: number) => `wsd-${step.id}-${wIdx}`
          )
          if (step.workspaceFailure.length > 0) {
            Text(step.workspaceFailure)
              .fontFamily('monospace')
              .fontSize(11.5)
              .fontColor(this.palette.danger)
          }
        }
        .width('100%')
        .padding({ left: 12, right: 12, top: 9, bottom: 9 })
        .backgroundColor(this.palette.fill)
        .borderRadius(12)
        .alignItems(HorizontalAlign.Start)
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderMigrationStep(step: RichTranscriptStepDto) {
    Column({ space: 6 }) {
      Row({ space: 10 }) {
        Row()
          .height(0.5)
          .backgroundColor(this.palette.separator)
          .layoutWeight(1)
        Text(
          `${L(
            'Moved from “%@” to “%@”',
            step.migrationFromMachineName.length > 0 ? step.migrationFromMachineName : step.migrationFromMachineId,
            step.migrationToMachineName.length > 0 ? step.migrationToMachineName : step.migrationToMachineId
          )}${
            step.migrationToAgent.length > 0 && step.migrationFromAgent !== step.migrationToAgent
              ? ` · ${codingAgentTitle(step.migrationToAgent)}`
              : ''
          }`
        )
          .fontSize(11.5)
          .fontColor(this.palette.inkSecondary)
        Row()
          .height(0.5)
          .backgroundColor(this.palette.separator)
          .layoutWeight(1)
      }
      .width('100%')

      if (step.skippedIgnoredFiles.length > 0) {
        if (step.ignoredFilesSynced || this.isMigrationSynced(step.id)) {
          Text(L('Synced local files'))
            .fontSize(11.5)
            .fontColor(this.palette.inkTertiary)
        } else {
          Row({ space: 8 }) {
            Text(L('Not synced: %@', step.skippedIgnoredFiles.join(', ')))
              .fontSize(11.5)
              .fontColor(this.palette.inkTertiary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .constraintSize({ maxWidth: '68%' })

            Text(this.syncingMigrationStepId === step.id ? L('Syncing…') : L('Sync now'))
              .fontSize(11.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .padding({ left: 8, right: 8, top: 3, bottom: 3 })
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(6)
              .onClick(() => {
                this.syncMigrationFilesForStep(step);
              })
          }
        }
      }
    }
    .width('100%')
    .padding({ top: 4, bottom: 4 })
    .alignItems(HorizontalAlign.Center)
  }

  @Builder
  renderTurnEndStep(step: RichTranscriptStepDto) {
    if (step.isInterruption) {
      Column() {
        Text(
          step.interruptedByName.length > 0
            ? L('%@ interrupted this turn', step.interruptedByName)
            : L('This turn was interrupted')
        )
          .fontSize(12)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 12, right: 12, top: 5, bottom: 5 })
          .backgroundColor(this.palette.fill)
          .borderRadius(14)
      }
      .width('100%')
      .alignItems(HorizontalAlign.Center)
    }
  }

  @Builder
  renderErrorStep(step: RichTranscriptStepDto) {
    if (step.isInterruption) {
      Column() {
        Text(
          step.interruptedByName.length > 0
            ? L('%@ interrupted this turn', step.interruptedByName)
            : L('This turn was interrupted')
        )
          .fontSize(12)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 12, right: 12, top: 5, bottom: 5 })
          .backgroundColor(this.palette.fill)
          .borderRadius(14)
      }
      .width('100%')
      .alignItems(HorizontalAlign.Center)
    } else {
      // De-boxed compact red error row matching iOS FailLine
      Column({ space: 5 }) {
        Row({ space: 7 }) {
          HermeshSymbol({
            name: 'exclamationmark.circle',
            sizeVp: 14,
            color: this.palette.danger,
          })
          Text(
            step.failureHeadline.length > 0
              ? step.failureHeadline
              : step.failureTitle.length > 0
                ? step.failureTitle
                : L('Failed')
          )
            .fontSize(12.5)
            .fontColor(this.palette.danger)
            .flexShrink(1)

          if (step.text.length > 0 || step.failureAdvice.length > 0) {
            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 10.5,
              color: this.palette.danger,
              strokeWidth: 2.0,
            })
            .rotate({ angle: this.isStepExpanded(step.id) ? 90 : 0 })
            .animation({ duration: 180, curve: Curve.FastOutSlowIn })
          }
        }
        .onClick(() => {
          if (step.text.length > 0 || step.failureAdvice.length > 0) {
            this.toggleStepExpanded(step.id);
          }
        })

        if (this.isStepExpanded(step.id) && (step.text.length > 0 || step.failureAdvice.length > 0)) {
          Column({ space: 5 }) {
            if (step.failureAdvice.length > 0) {
              Text(step.failureAdvice)
                .fontSize(12)
                .fontColor(this.palette.inkSecondary)
            }
            if (step.text.length > 0) {
              Text(step.text)
                .fontFamily('monospace')
                .fontSize(11.5)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 10, right: 10, top: 8, bottom: 8 })
                .width('100%')
                .backgroundColor(this.palette.surfaceCode)
                .borderRadius(8)
                .border({ width: 0.5, color: this.palette.border })
                .copyOption(CopyOptions.LocalDevice)
            }
          }
          .width('100%')
          .padding({ left: 21 })
          .alignItems(HorizontalAlign.Start)
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
  }

  // --- In-Stream Trailing Active Items (Question/Plan, De-boxed TodoSpine+WorkStatus, Failure, GitCapsule, Queue) ---

  @Builder
  renderObserverWaitingHeader() {
    if (this.detail !== null && this.detail.shareInfo.isSharedWithMe) {
      Row({ space: 6 }) {
        HermeshSymbol({
          name: 'eye',
          sizeVp: 13.5,
          color: this.palette.inkSecondary,
        })
        Text(
          L(
            'Waiting for %@',
            this.detail.shareInfo.sharedByName.length > 0 ? this.detail.shareInfo.sharedByName : L('Owner')
          )
        )
          .fontSize(11.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
      }
      .padding({ left: 4, bottom: 2 })
    }
  }

  @Builder
  renderInlineQuestionOrPlanItem() {
    if (this.detail !== null && this.detail.pendingRequests.length > 0) {
      Column({ space: 4 }) {
        if (this.isObserverOnly()) {
          this.renderObserverWaitingHeader()
        }
        if (
          this.detail.pendingRequests[0].kind === 'question' &&
          this.detail.pendingRequests[0].questionSteps.length > 0
        ) {
          this.renderQuestionStepsWizard()
        } else if (
          this.detail.pendingRequests[0].kind === 'plan_review' &&
          this.detail.pendingRequests[0].planReview !== null
        ) {
          this.renderPlanReviewCard()
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder
  renderActiveSpineAndWorkState() {
    if (this.detail !== null) {
      Column({ space: 8 }) {
        if (this.detail.transientRetry !== null) {
          this.renderTransientRetryBanner()
        }

        // De-boxed TodoSpine directly on the page canvas (zero outer card, zero "Plan Progress" header)
        if (this.visibleTodoSteps().length > 0) {
          Column({ space: 0 }) {
            ForEach(
              this.visibleTodoSteps(),
              (td: TodoStepView, idx: number) => {
                Row({ space: 9 }) {
                  // 18vp glyph column with 1vp vertical spine connector below
                  Column({ space: 0 }) {
                    Stack({ alignContent: Alignment.Center }) {
                      if (td.status === 'completed') {
                        HermeshSymbol({
                          name: 'checkmark',
                          sizeVp: 11.5,
                          color: this.palette.gitAdd,
                          strokeWidth: 2.2,
                        })
                      } else if (td.status === 'in_progress') {
                        Stack({ alignContent: Alignment.Center }) {
                          Row()
                            .width(14)
                            .height(14)
                            .borderRadius(7)
                            .backgroundColor(this.palette.brandAccentSoft)
                            .border({ width: 1, color: this.palette.brandAccent })
                            .opacity(this.liveNowSec % 2 === 0 ? 0.88 : 0.42)
                            .animation({ duration: 900, curve: Curve.EaseInOut })
                          Row()
                            .width(6)
                            .height(6)
                            .borderRadius(3)
                            .backgroundColor(this.palette.brandAccent)
                        }
                        .width(18)
                        .height(20)
                      } else if (td.status === 'failed') {
                        HermeshSymbol({
                          name: 'xmark',
                          sizeVp: 11,
                          color: this.palette.danger,
                          strokeWidth: 2.2,
                        })
                      } else if (td.status === 'skipped') {
                        HermeshSymbol({
                          name: 'minus',
                          sizeVp: 11,
                          color: this.palette.inkTertiary,
                          strokeWidth: 2.0,
                        })
                      } else {
                        Row()
                          .width(9.5)
                          .height(9.5)
                          .borderRadius(4.75)
                          .border({ width: 1.35, color: this.palette.inkTertiary })
                          .opacity(0.6)
                      }
                    }
                    .width(18)
                    .height(20)

                    if (idx < this.visibleTodoSteps().length - 1) {
                      Column()
                        .width(1)
                        .height(12)
                        .backgroundColor(td.status === 'completed' ? this.palette.gitAdd : this.palette.separator)
                        .opacity(td.status === 'completed' ? 0.42 : 0.85)
                    }
                  }
                  .width(18)
                  .alignItems(HorizontalAlign.Center)

                  // Step text + inline step index / skipped tag
                  Row({ space: 6 }) {
                    Text(td.content)
                      .fontSize(13.5)
                      .lineHeight(19)
                      .fontWeight(td.status === 'in_progress' ? FontWeight.Medium : FontWeight.Regular)
                      .fontColor(
                        td.status === 'failed'
                          ? this.palette.danger
                          : td.status === 'in_progress'
                            ? this.palette.ink
                            : td.status === 'pending'
                              ? this.palette.inkSecondary
                              : this.palette.inkTertiary
                      )
                      .layoutWeight(1)

                    if (td.status === 'in_progress' && this.todoActiveStepNumber(idx).length > 0) {
                      Text(this.todoActiveStepNumber(idx))
                        .fontFamily('monospace')
                        .fontSize(11.5)
                        .fontColor(this.palette.inkTertiary)
                    } else if (td.status === 'skipped') {
                      Text(L('Skipped'))
                        .fontSize(10.5)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.palette.inkTertiary)
                        .padding({ left: 5, right: 5, top: 1, bottom: 1 })
                        .backgroundColor(this.palette.fill2)
                        .borderRadius(4)
                    }
                  }
                  .layoutWeight(1)
                  .padding({ top: 0.5, bottom: idx < this.visibleTodoSteps().length - 1 ? 8 : 2 })
                  .alignItems(VerticalAlign.Top)
                }
                .width('100%')
                .alignItems(VerticalAlign.Top)
              },
              (td: TodoStepView, idx: number) => `todo-${idx}-${td.status}-${td.content}`
            )
          }
          .width('100%')
          .padding({ top: 2 })
        }

        // De-boxed Working line with 3-Beam MovingMarkView + borderless liveThinking below
        if (this.isSessionRunning() || this.detail.reasoningText.trim().length > 0) {
          Column({ space: 5 }) {
            Row({ space: 9 }) {
              if (this.isSessionRunning()) {
                MovingMarkView({
                  sizeVp: 18,
                  motion: 'pulse',
                  isDark: this.palette.isDark,
                })
              } else {
                HermeshMarkView({
                  sizeVp: 18,
                  mono: true,
                  monoHex: this.palette.inkTertiary,
                  isDark: this.palette.isDark,
                })
              }

              Text(this.activeWorkHeadline())
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .flexShrink(1)

              if (
                this.isSessionRunning() &&
                this.currentTurnStartedAtSec() > 0 &&
                this.liveNowSec >= this.currentTurnStartedAtSec()
              ) {
                Text(formatElapsedDurationSec(this.liveNowSec - this.currentTurnStartedAtSec()))
                  .fontFamily('monospace')
                  .fontSize(12)
                  .fontColor(this.palette.inkTertiary)
              }

              Blank()

              if (this.detail.reasoningText.trim().length > 0) {
                Row() {
                  HermeshSymbol({
                    name: this.reasoningExpanded ? 'chevron.up' : 'chevron.down',
                    sizeVp: 11.5,
                    color: this.palette.inkTertiary,
                    strokeWidth: 2.0,
                  })
                }
                .width(24)
                .height(24)
                .justifyContent(FlexAlign.Center)
                .onClick(() => {
                  triggerLightHaptic();
                  this.reasoningExpanded = !this.reasoningExpanded;
                })
              }
            }
            .width('100%')

            // Borderless liveThinking trace directly on page canvas aligned with working text
            if (this.detail.reasoningText.trim().length > 0) {
              if (this.reasoningExpanded) {
                Scroll() {
                  Text(this.detail.reasoningText.trim())
                    .fontSize(12.5)
                    .lineHeight(18.5)
                    .fontColor(this.palette.inkSecondary)
                    .width('100%')
                }
                .align(Alignment.Top)
                .constraintSize({ maxHeight: 170 })
                .width('100%')
                .padding({ left: 27, top: 1, bottom: 2 })
              } else {
                Text(this.detail.reasoningText.trim())
                  .fontSize(12.5)
                  .lineHeight(18)
                  .fontColor(this.palette.inkTertiary)
                  .maxLines(3)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .width('100%')
                  .padding({ left: 27, top: 1, bottom: 2 })
                  .onClick(() => {
                    triggerLightHaptic();
                    this.reasoningExpanded = true;
                  })
              }
            }
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }

        if (this.detail.activeBackgroundCount > 0) {
          Row({ space: 5 }) {
            Text(L('%lld background tasks running', this.detail.activeBackgroundCount))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.accentText)
            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 11,
              color: this.palette.accentText,
              strokeWidth: 2.0,
            })
          }
          .padding({ left: 10, right: 10, top: 6, bottom: 6 })
          .backgroundColor(this.palette.brandAccentSoft)
          .borderRadius(8)
          .onClick(() => {
            triggerLightHaptic();
            this.selectedBgTaskId = '';
            this.confirmStopAllBg = false;
            this.bgSheetOpen = true;
          })
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder
  renderTransientRetryBanner() {
    if (this.detail !== null && this.detail.transientRetry !== null) {
      Row({ space: 10 }) {
        MovingMarkView({
          sizeVp: 18,
          motion: 'wait',
          mono: true,
          monoHex: this.palette.warning,
          isDark: this.palette.isDark,
        })
        Column({ space: 2 }) {
          Text(
            this.detail.transientRetry.reason.length > 0
              ? this.detail.transientRetry.reason
              : L('Retrying…')
          )
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.warning)
            .maxLines(2)
          if (
            this.detail.transientRetry.retryInSeconds > 0 ||
            this.detail.transientRetry.maxAttempts > 0
          ) {
            Text(
              this.detail.transientRetry.maxAttempts > 0
                ? `${this.detail.transientRetry.attempt}/${this.detail.transientRetry.maxAttempts}${
                    this.detail.transientRetry.retryInSeconds > 0
                      ? ` · ${this.detail.transientRetry.retryInSeconds}s`
                      : ''
                  }`
                : `${this.detail.transientRetry.retryInSeconds}s`
            )
              .fontFamily('monospace')
              .fontSize(11)
              .fontColor(this.palette.inkSecondary)
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        if (!this.isObserverOnly()) {
          Button(L('Interrupt'))
            .height(30)
            .fontSize(12)
            .backgroundColor(this.palette.dangerSoft)
            .fontColor(this.palette.danger)
            .borderRadius(8)
            .onClick(() => {
              this.handleInterruptCurrentSession();
            })
        }
      }
      .width('100%')
      .padding(10)
      .backgroundColor(this.palette.warningSoft)
      .borderRadius(10)
      .border({ width: 0.5, color: this.palette.warning })
    }
  }

  @Builder
  renderFailureRecoveryItem() {
    if (this.detail !== null) {
      if (this.detail.failedWorkspaceSwitch !== null) {
        Row({ space: 10 }) {
          HermeshSymbol({
            name: 'exclamationmark.circle',
            sizeVp: 16,
            color: this.palette.danger,
          })
          Column({ space: 6 }) {
            Text(this.detail.failedWorkspaceSwitch.headline)
              .fontSize(14)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            if (this.detail.failedWorkspaceSwitch.hint.length > 0) {
              Text(this.detail.failedWorkspaceSwitch.hint)
                .fontSize(12.5)
                .fontColor(this.palette.inkSecondary)
            }
            if (!this.isObserverOnly()) {
              Row({ space: 14 }) {
                if (!this.detail.failedWorkspaceSwitch.busy) {
                  Text(
                    this.detail.failedWorkspaceSwitch.stayLabel.length > 0
                      ? this.detail.failedWorkspaceSwitch.stayLabel
                      : L('Continue')
                  )
                    .fontSize(13)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.brandAccent)
                    .onClick(() => {
                      this.handleContinueInCurrentFolder();
                    })
                }
                Row({ space: 4 }) {
                  HermeshSymbol({
                    name: 'arrow.clockwise',
                    sizeVp: 12,
                    color: !this.detail.failedWorkspaceSwitch.busy
                      ? this.palette.inkSecondary
                      : this.palette.brandAccent,
                    strokeWidth: 2.0,
                  })
                  Text(L('Retry'))
                    .fontSize(13)
                    .fontWeight(
                      !this.detail.failedWorkspaceSwitch.busy ? FontWeight.Regular : FontWeight.Medium
                    )
                    .fontColor(
                      !this.detail.failedWorkspaceSwitch.busy
                        ? this.palette.inkSecondary
                        : this.palette.brandAccent
                    )
                }
                .onClick(() => {
                  this.handleRetryWorkspaceSwitch();
                })
              }
              .padding({ top: 3 })
            }
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .padding({ left: 14, right: 14, top: 12, bottom: 12 })
        .backgroundColor(this.palette.fill)
        .borderRadius(13)
        .border({ width: 0.5, color: this.palette.border })
        .alignItems(VerticalAlign.Top)
      } else if (this.detail.sessionFailure !== null) {
        Row({ space: 10 }) {
          HermeshSymbol({
            name: 'exclamationmark.circle',
            sizeVp: 16,
            color: this.palette.danger,
          })
          Column({ space: 5 }) {
            Text(
              this.detail.sessionFailure.headline.length > 0
                ? this.detail.sessionFailure.headline
                : this.detail.sessionFailure.title
            )
              .fontSize(14)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)

            if (this.detail.sessionFailure.advice.length > 0) {
              Text(this.detail.sessionFailure.advice)
                .fontSize(12.5)
                .fontColor(this.palette.inkSecondary)
            }

            Row({ space: 14 }) {
              if (this.detail.sessionFailure.message.trim().length > 0) {
                Row({ space: 3 }) {
                  Text(L('Details'))
                    .fontSize(12.5)
                    .fontColor(this.palette.inkSecondary)
                  HermeshSymbol({
                    name: 'chevron.right',
                    sizeVp: 10.5,
                    color: this.palette.inkSecondary,
                    strokeWidth: 2.0,
                  })
                  .rotate({ angle: this.failureDetailsExpanded ? 90 : 0 })
                  .animation({ duration: 180, curve: Curve.FastOutSlowIn })
                }
                .onClick(() => {
                  triggerLightHaptic();
                  this.failureDetailsExpanded = !this.failureDetailsExpanded;
                })
              }

              if (!this.isObserverOnly()) {
                Row({ space: 4 }) {
                  HermeshSymbol({
                    name: 'arrow.clockwise',
                    sizeVp: 12,
                    color: this.palette.brandAccent,
                    strokeWidth: 2.0,
                  })
                  Text(L('Retry'))
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.brandAccent)
                }
                .onClick(() => {
                  this.handleRetrySessionFailure();
                })
              }
            }
            .padding({ top: 3 })

            if (this.failureDetailsExpanded && this.detail.sessionFailure.message.trim().length > 0) {
              Text(this.detail.sessionFailure.message.trim())
                .fontFamily('monospace')
                .fontSize(11.5)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 10, right: 10, top: 8, bottom: 8 })
                .width('100%')
                .backgroundColor(this.palette.surfaceCode)
                .borderRadius(8)
                .border({ width: 0.5, color: this.palette.border })
                .copyOption(CopyOptions.LocalDevice)
            }
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .padding({ left: 14, right: 14, top: 12, bottom: 12 })
        .backgroundColor(this.palette.fill)
        .borderRadius(13)
        .border({ width: 0.5, color: this.palette.border })
        .alignItems(VerticalAlign.Top)
      }
    }
  }

  @Builder
  renderSessionGitCapsule() {
    if (this.detail !== null && this.detail.session !== null) {
      Row({ space: 0 }) {
        // Left segment: #PR (in palette.ink) or branch name or Project Files -> opens SessionGitPopoverModal
        Row({ space: 6 }) {
          if (this.detail.session.gitPrNumber > 0) {
            SharedGitDeliveryGlyphView({
              state: this.gitGlyphState(this.detail.session),
              sizeVp: 15,
              color: this.gitToneHex(this.detail.session),
              isDark: this.palette.isDark,
            })
            Text(`#${this.detail.session.gitPrNumber}`)
              .fontFamily('monospace')
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
            if (this.sessionHasChanges(this.detail.session)) {
              Row()
                .width(6)
                .height(6)
                .borderRadius(3)
                .backgroundColor(this.palette.gitDirty)
            }
          } else if (this.detail.session.branch.length > 0) {
            SharedGitDeliveryGlyphView({
              state: 'branch',
              sizeVp: 15,
              color: this.gitToneHex(this.detail.session),
              isDark: this.palette.isDark,
            })
            Text(this.detail.session.branch)
              .fontFamily('monospace')
              .fontSize(13)
              .fontColor(this.gitPopoverOpen ? this.palette.ink : this.palette.inkSecondary)
              .constraintSize({ maxWidth: 216 })
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          } else {
            HermeshSymbol({
              name: 'folder',
              sizeVp: 14,
              color: this.palette.inkSecondary,
            })
            Text(L('Project Files'))
              .fontSize(13)
              .fontColor(this.palette.inkSecondary)
          }
        }
        .height(30)
        .padding({ left: 11, right: 11 })
        .backgroundColor(this.gitPopoverOpen ? this.palette.fill2 : Color.Transparent)
        .borderRadius(15)
        .onClick(() => {
          triggerLightHaptic();
          if (
            this.detail !== null &&
            this.detail.session !== null &&
            this.detail.session.branch.length === 0 &&
            this.detail.session.gitPrNumber === 0
          ) {
            this.pushFolderRoute('');
          } else {
            this.gitActionsExpanded = false;
            this.gitPopoverOpen = true;
          }
        })

        // Right segment (only when hasChanges): +ins (gitAdd) −del (gitDel) -> SessionChanges
        if (this.sessionHasChanges(this.detail.session)) {
          Row()
            .width(0.5)
            .height(13)
            .backgroundColor(this.palette.separator)

          Row({ space: 4.5 }) {
            if (this.detail.session.insertions > 0 || this.detail.session.deletions > 0) {
              if (this.detail.session.insertions > 0 || this.detail.session.deletions === 0) {
                Text(`+${this.detail.session.insertions}`)
                  .fontFamily('monospace')
                  .fontSize(13)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.gitAdd)
              }
              if (this.detail.session.deletions > 0) {
                Text(`−${this.detail.session.deletions}`)
                  .fontFamily('monospace')
                  .fontSize(13)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.gitDel)
              }
            } else {
              Text(
                this.detail.session.filesChanged === 1
                  ? L('Changed 1 file')
                  : L('Changed %lld files', this.detail.session.filesChanged)
              )
                .fontSize(13)
                .fontColor(this.palette.inkSecondary)
            }
          }
          .height(30)
          .padding({ left: 11, right: 11 })
          .borderRadius(15)
          .onClick(() => {
            this.openSessionChangesSheet(0);
          })
        }
      }
      .padding(2)
      .backgroundColor(this.palette.fill)
      .borderRadius(17)
      .border({ width: 0.5, color: this.palette.border })
    }
  }

  @Builder
  renderQueuedStreamBar() {
    if (this.detail !== null && (this.detail.queuedRuns.length > 0 || this.detail.queuePaused)) {
      Column({ space: 10 }) {
        if (this.detail.queuedRuns.length === 0 && this.detail.queuePaused) {
          Row({ space: 8 }) {
            Text(L('Queue paused'))
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.indicatorOrange)
            if (!this.detail.shareInfo.isSharedWithMe) {
              Text('·')
                .fontSize(12)
                .fontColor(this.palette.inkTertiary)
              Text(L('Resume queue'))
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.brandAccent)
                .onClick(() => {
                  this.runQueueOp('RESUME_QUEUE');
                })
            }
          }
        }

        ForEach(
          this.detail.queuedRuns,
          (qr: QueuedRunDto, idx: number) => {
            Column({ space: 5 }) {
              if (this.editingQueueRunId === qr.runId) {
                Column({ space: 8 }) {
                  TextArea({ text: this.editingQueueText })
                    .width('100%')
                    .constraintSize({ minHeight: 40, maxHeight: 110 })
                    .fontSize(14)
                    .fontColor(this.palette.ink)
                    .backgroundColor(this.palette.bg)
                    .borderRadius(10)
                    .onChange((v: string) => {
                      this.editingQueueText = v;
                    })
                  Row({ space: 14 }) {
                    Blank()
                    Text(L('Cancel'))
                      .fontSize(12.5)
                      .fontColor(this.palette.inkSecondary)
                      .onClick(() => {
                        this.editingQueueRunId = '';
                        this.editingQueueText = '';
                      })
                    Text(L('Save'))
                      .fontSize(12.5)
                      .fontWeight(FontWeight.Bold)
                      .fontColor(
                        this.editingQueueText.trim().length > 0
                          ? this.palette.brandAccent
                          : this.palette.inkTertiary
                      )
                      .onClick(() => {
                        if (this.editingQueueText.trim().length > 0) {
                          this.runQueueOp('EDIT', qr.runId, '', this.editingQueueText.trim());
                        }
                      })
                  }
                  .width('100%')
                }
                .constraintSize({ maxWidth: '84%' })
                .padding({ left: 13, right: 13, top: 9, bottom: 9 })
                .backgroundColor(this.palette.surface)
                .borderRadius(16)
                .border({ width: 1, color: this.palette.brandAccent })
              } else {
                // Right-aligned pending bubble
                Column({ space: 4 }) {
                  if (qr.sender.length > 0) {
                    Text(L('Message from %@', qr.sender))
                      .fontSize(11)
                      .fontWeight(FontWeight.Bold)
                      .fontColor(this.palette.inkSecondary)
                  }
                  Text(qr.text)
                    .fontSize(14.5)
                    .lineHeight(21)
                    .fontColor(this.palette.ink)
                }
                .constraintSize({ maxWidth: '84%' })
                .padding({ left: 14, right: 14, top: 9, bottom: 9 })
                .backgroundColor(this.palette.surfaceElevated)
                .borderRadius(18)
                .border({ width: 0.5, color: this.palette.border })
                .alignItems(HorizontalAlign.Start)
                .onClick(() => {
                  if (!this.isObserverOnly() && qr.sender.length === 0) {
                    this.editingQueueRunId = qr.runId;
                    this.editingQueueText = qr.text;
                  }
                })

                // Action caption line under pending bubble
                Row({ space: 6 }) {
                  Text(
                    this.detail !== null && this.detail.queuePaused && idx === 0
                      ? L('Queue paused')
                      : this.detail !== null && this.detail.queuedRuns.length > 1
                        ? L('Next #%lld', idx + 1)
                        : L('Next turn')
                  )
                    .fontSize(11.5)
                    .fontColor(
                      this.detail !== null && this.detail.queuePaused && idx === 0
                        ? this.palette.indicatorOrange
                        : this.palette.inkTertiary
                    )

                  if (!this.isObserverOnly()) {
                    if (!(this.detail?.shareInfo.isSharedWithMe ?? false)) {
                      Text('·')
                        .fontSize(11.5)
                        .fontColor(this.palette.inkTertiary)
                      Text(
                        this.detail !== null && this.detail.queuePaused && !this.isSessionRunning()
                          ? L('Resume')
                          : L('Steer')
                      )
                        .fontSize(11.5)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.palette.brandAccent)
                        .onClick(() => {
                          if (this.detail !== null && this.detail.queuePaused && !this.isSessionRunning()) {
                            this.runQueueOp('RESUME_QUEUE');
                          } else {
                            this.runQueueOp('PROMOTE_TO_STEER', qr.runId);
                          }
                        })
                    }

                    if (qr.sender.length === 0) {
                      Text('·')
                        .fontSize(11.5)
                        .fontColor(this.palette.inkTertiary)
                      Text(L('Edit'))
                        .fontSize(11.5)
                        .fontColor(this.palette.inkSecondary)
                        .onClick(() => {
                          this.editingQueueRunId = qr.runId;
                          this.editingQueueText = qr.text;
                        })
                    }

                    if (idx > 0 && !(this.detail?.shareInfo.isSharedWithMe ?? false)) {
                      Text('·')
                        .fontSize(11.5)
                        .fontColor(this.palette.inkTertiary)
                      Text(L('Move up'))
                        .fontSize(11.5)
                        .fontColor(this.palette.inkSecondary)
                        .onClick(() => {
                          this.handleMoveQueuedRunUp(qr.runId, idx);
                        })
                    }

                    Text('·')
                      .fontSize(11.5)
                      .fontColor(this.palette.inkTertiary)
                    Text(L('Withdraw'))
                      .fontSize(11.5)
                      .fontColor(this.palette.inkSecondary)
                      .onClick(() => {
                        this.withdrawQueuedRunWithUndo(qr);
                      })
                  }
                }
                .padding({ right: 2 })
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.End)
          },
          (qr: QueuedRunDto, idx: number) =>
            `qr-${qr.runId}-${qr.queueOrder}-${qr.text.length}-${this.editingQueueRunId === qr.runId}-${idx}`
        )

        // Batch Footer when >= 2 queued items: Merge into one · Steer all / Resume queue
        if (this.detail.queuedRuns.length >= 2 && !this.detail.shareInfo.isSharedWithMe) {
          Row({ space: 6 }) {
            Text(L('%lld queued', this.detail.queuedRuns.length))
              .fontSize(11.5)
              .fontColor(this.palette.inkTertiary)

            Text('·')
              .fontSize(11.5)
              .fontColor(this.palette.inkTertiary)

            Text(L('Merge into one'))
              .fontSize(11.5)
              .fontColor(this.palette.inkSecondary)
              .onClick(() => {
                this.handleMergeAllQueuedRuns();
              })

            Text('·')
              .fontSize(11.5)
              .fontColor(this.palette.inkTertiary)

            Text(this.detail.queuePaused ? L('Resume queue') : L('Steer all'))
              .fontSize(11.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.brandAccent)
              .onClick(() => {
                this.handleResumeOrSteerQueue();
              })
          }
          .padding({ right: 2 })
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.End)
    }
  }

  // --- Pinned Bottom Stack (ONLY Collaborator Proposals + ToolApproval / SecretInput) ---

  @Builder
  renderBottomPinnedStack() {
    if (
      this.detail !== null &&
      (this.pendingProposals().length > 0 ||
        this.unacknowledgedDeclinedProposals().length > 0 ||
        (this.detail.pendingRequests.length > 0 &&
          (this.detail.pendingRequests[0].kind === 'tool_approval' ||
            this.detail.pendingRequests[0].kind === 'secret_input')))
    ) {
      Column() {
        Column({ space: 8 }) {
          if (this.pendingProposals().length > 0 || this.unacknowledgedDeclinedProposals().length > 0) {
            this.renderProposalsCard()
          }
          if (
            this.detail.pendingRequests.length > 0 &&
            (this.detail.pendingRequests[0].kind === 'tool_approval' ||
              this.detail.pendingRequests[0].kind === 'secret_input')
          ) {
            this.renderPinnedRuntimeApprovalCard()
          }
        }
        .width('100%')
        .constraintSize({ maxWidth: 768 })
        .alignItems(HorizontalAlign.Start)
      }
      .width('100%')
      .padding({ left: 12, right: 12, top: 4, bottom: 2 })
      .alignItems(HorizontalAlign.Center)
    }
  }

  @Builder
  renderProposalsCard() {
    if (this.detail !== null) {
      Column({ space: 6 }) {
        // Grouped pending proposals inside ONE borderRadius(18) card with "Waiting for ..." header
        if (this.pendingProposals().length > 0) {
          Column({ space: 2 }) {
            Row({ space: 6 }) {
              Text(
                !(this.detail.shareInfo.isSharedWithMe)
                  ? L('Waiting for You')
                  : L('Waiting for %@ to confirm', this.detail.shareInfo.sharedByName)
              )
                .fontSize(12)
                .fontWeight(FontWeight.Bold)
                .fontColor(
                  !(this.detail.shareInfo.isSharedWithMe)
                    ? this.palette.indicatorOrange
                    : this.palette.inkSecondary
                )
              Text(`${this.pendingProposals().length}`)
                .fontFamily('monospace')
                .fontSize(12)
                .fontColor(this.palette.inkTertiary)
              Blank()
            }
            .width('100%')
            .padding({ left: 10, right: 10, top: 4, bottom: 2 })

            ForEach(
              this.pendingProposals(),
              (prop: MessageProposalDto) => {
                if (this.expandedProposalId === prop.proposalId || this.editingProposalId === prop.proposalId) {
                  // Expanded proposal view
                  Column({ space: 8 }) {
                    Row({ space: 8 }) {
                      Row() {
                        Text(avatarInitialForName(prop.authorName))
                          .fontSize(10)
                          .fontWeight(FontWeight.Bold)
                          .fontColor('#FFFFFF')
                      }
                      .width(20)
                      .height(20)
                      .borderRadius(10)
                      .justifyContent(FlexAlign.Center)
                      .backgroundColor(avatarColorForSeed(prop.authorId))

                      Text(this.proposalAuthorLabel(prop))
                        .fontSize(13.5)
                        .fontWeight(FontWeight.Bold)
                        .fontColor(this.palette.ink)
                        .maxLines(1)

                      if (prop.revision > 1) {
                        Text(L('Edited'))
                          .fontSize(11)
                          .fontColor(this.palette.inkTertiary)
                      }

                      Blank()

                      HermeshSymbol({
                        name: 'chevron.down',
                        sizeVp: 11.5,
                        color: this.palette.inkTertiary,
                        strokeWidth: 2.0,
                      })
                    }
                    .width('100%')
                    .onClick(() => {
                      triggerLightHaptic();
                      if (this.editingProposalId === prop.proposalId) {
                        this.editingProposalId = '';
                        this.editingProposalText = '';
                      }
                      this.expandedProposalId = '';
                    })

                    if (this.editingProposalId === prop.proposalId) {
                      Column({ space: 8 }) {
                        TextInput({ text: this.editingProposalText })
                          .width('100%')
                          .height(38)
                          .fontSize(13.5)
                          .fontColor(this.palette.ink)
                          .backgroundColor(this.palette.surface)
                          .borderRadius(10)
                          .border({ width: 1, color: this.palette.brandAccent })
                          .onChange((v: string) => {
                            this.editingProposalText = v;
                          })
                        Row({ space: 12 }) {
                          Blank()
                          Text(L('Cancel'))
                            .fontSize(12.5)
                            .fontColor(this.palette.inkSecondary)
                            .onClick(() => {
                              this.editingProposalId = '';
                              this.editingProposalText = '';
                            })
                          Text(L('Save'))
                            .fontSize(12.5)
                            .fontWeight(FontWeight.Bold)
                            .fontColor(this.palette.brandAccent)
                            .onClick(() => {
                              this.actProposal(prop, 'edit', this.editingProposalText.trim());
                            })
                        }
                        .width('100%')
                      }
                      .width('100%')
                      .padding({ left: 28 })
                    } else {
                      Text(prop.text.trim().length > 0 ? prop.text : this.proposalOneLinePreview(prop))
                        .fontSize(13.5)
                        .lineHeight(19.5)
                        .fontColor(this.palette.ink)
                        .width('100%')
                        .padding({ left: 28 })
                        .copyOption(CopyOptions.LocalDevice)

                      Row({ space: 8 }) {
                        Text(
                          !(this.detail?.shareInfo.isSharedWithMe ?? false)
                            ? L('Runs in “%@” once sent', runtimeModeTitle(this.runtimeMode))
                            : L('Waiting for %@ to confirm', this.detail?.shareInfo.sharedByName ?? '')
                        )
                          .fontSize(11)
                          .fontColor(this.palette.inkTertiary)
                          .maxLines(2)
                          .layoutWeight(1)

                        if (!(this.detail?.shareInfo.isSharedWithMe ?? false)) {
                          Button(L('Decline'))
                            .height(30)
                            .fontSize(12)
                            .backgroundColor(this.palette.surfaceElevated)
                            .fontColor(this.palette.danger)
                            .borderRadius(9)
                            .enabled(this.proposalBusyId !== prop.proposalId)
                            .onClick(() => {
                              this.actProposal(prop, 'decline');
                            })
                          Button(L('Send'))
                            .height(30)
                            .fontSize(12)
                            .fontWeight(FontWeight.Bold)
                            .backgroundColor(this.palette.brandAccent)
                            .fontColor('#FFFFFF')
                            .borderRadius(9)
                            .enabled(this.proposalBusyId !== prop.proposalId)
                            .onClick(() => {
                              this.actProposal(prop, 'send');
                            })
                        } else if (prop.authorId === AppStore.instance.world.status.ownerId) {
                          if (prop.requestId.length === 0) {
                            Button(L('Edit'))
                              .height(30)
                              .fontSize(12)
                              .backgroundColor(this.palette.surfaceElevated)
                              .fontColor(this.palette.ink)
                              .borderRadius(9)
                              .enabled(this.proposalBusyId !== prop.proposalId)
                              .onClick(() => {
                                this.editingProposalId = prop.proposalId;
                                this.editingProposalRevision = prop.revision;
                                this.editingProposalText = prop.text;
                              })
                          }
                          Button(L('Withdraw'))
                            .height(30)
                            .fontSize(12)
                            .backgroundColor(this.palette.surfaceElevated)
                            .fontColor(this.palette.danger)
                            .borderRadius(9)
                            .enabled(this.proposalBusyId !== prop.proposalId)
                            .onClick(() => {
                              this.actProposal(prop, 'withdraw');
                            })
                        }
                      }
                      .width('100%')
                      .padding({ left: 28 })
                    }
                  }
                  .width('100%')
                  .padding(10)
                  .backgroundColor(this.palette.fill)
                  .borderRadius(12)
                } else {
                  // Compact collapsed sender row
                  Row({ space: 8 }) {
                    Row() {
                      Text(avatarInitialForName(prop.authorName))
                        .fontSize(10)
                        .fontWeight(FontWeight.Bold)
                        .fontColor('#FFFFFF')
                    }
                    .width(20)
                    .height(20)
                    .borderRadius(10)
                    .justifyContent(FlexAlign.Center)
                    .backgroundColor(avatarColorForSeed(prop.authorId))

                    Text(this.proposalAuthorLabel(prop))
                      .fontSize(13.5)
                      .fontWeight(FontWeight.Bold)
                      .fontColor(this.palette.ink)
                      .maxLines(1)

                    Text(this.proposalOneLinePreview(prop))
                      .fontSize(13.5)
                      .fontColor(this.palette.inkSecondary)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .layoutWeight(1)

                    HermeshSymbol({
                      name: 'chevron.right',
                      sizeVp: 11.5,
                      color: this.palette.inkTertiary,
                      strokeWidth: 2.0,
                    })
                  }
                  .width('100%')
                  .constraintSize({ minHeight: 36 })
                  .padding({ left: 10, right: 10, top: 6, bottom: 6 })
                  .onClick(() => {
                    triggerLightHaptic();
                    this.expandedProposalId = prop.proposalId;
                  })
                }
              },
              (prop: MessageProposalDto) =>
                `pwait-${prop.proposalId}-${prop.revision}-${this.expandedProposalId === prop.proposalId}-${this.editingProposalId === prop.proposalId}-${this.proposalBusyId === prop.proposalId}`
            )
          }
          .width('100%')
          .padding(6)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })
          .shadow({
            radius: 12,
            color: this.palette.isDark ? '#30000000' : '#10000000',
            offsetX: 0,
            offsetY: 3,
          })
        }

        // Unacknowledged declined proposal notices
        ForEach(
          this.unacknowledgedDeclinedProposals(),
          (prop: MessageProposalDto) => {
            Row({ space: 8 }) {
              Row() {
                Text(avatarInitialForName(this.detail?.shareInfo.sharedByName ?? ''))
                  .fontSize(10)
                  .fontWeight(FontWeight.Bold)
                  .fontColor('#FFFFFF')
              }
              .width(20)
              .height(20)
              .borderRadius(10)
              .justifyContent(FlexAlign.Center)
              .backgroundColor(avatarColorForSeed(this.detail?.shareInfo.sharedByName ?? 'owner'))

              Text(L('%@ didn’t send this message', this.detail?.shareInfo.sharedByName ?? ''))
                .fontSize(13)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
                .maxLines(1)

              Text(this.proposalOneLinePreview(prop))
                .fontSize(13)
                .fontColor(this.palette.inkSecondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .layoutWeight(1)

              Button(L('Got it'))
                .height(28)
                .fontSize(11.5)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(9)
                .enabled(this.proposalBusyId !== prop.proposalId)
                .onClick(() => {
                  this.actProposal(prop, 'acknowledge');
                })
            }
            .width('100%')
            .padding({ left: 12, right: 12, top: 9, bottom: 9 })
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
          },
          (prop: MessageProposalDto) => `pdecl-${prop.proposalId}-${prop.revision}-${prop.acknowledged}`
        )
      }
      .width('100%')
    }
  }

  @Builder
  renderPinnedRuntimeApprovalCard() {
    if (this.detail !== null && this.detail.pendingRequests.length > 0) {
      Column({ space: 4 }) {
        if (this.isObserverOnly()) {
          this.renderObserverWaitingHeader()
        }
        if (
          this.detail.pendingRequests[0].kind === 'tool_approval' &&
          this.detail.pendingRequests[0].toolApproval !== null
        ) {
          this.renderToolApprovalCard()
        } else if (
          this.detail.pendingRequests[0].kind === 'secret_input' &&
          this.detail.pendingRequests[0].secretInput !== null
        ) {
          this.renderSecretInputCard()
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
  }

  // --- QuestionSteps Wizard, ToolApproval Trust-Ladder, PlanReview & SecretInput ---

  private clampedQuestionIdx(total: number): number {
    if (total <= 0) {
      return 0;
    }
    return Math.min(Math.max(0, this.questionStepIdx), total - 1);
  }

  @Builder
  renderQuestionStepsWizard() {
    if (
      this.detail !== null &&
      this.detail.pendingRequests.length > 0 &&
      this.detail.pendingRequests[0].questionSteps.length > 0
    ) {
      Column({ space: 11 }) {
        // Header: AgentLogoView + "%@ asks" + expiry + 1/N vector stepper
        Row({ space: 6 }) {
          AgentLogoView({
            agentId: this.agentRawId().length > 0 ? this.agentRawId() : this.agentDisplayName(),
            sizeVp: 18,
            isDark: this.palette.isDark,
          })
          Text(L('%@ asks', this.agentDisplayName()))
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)

          if (this.detail.pendingRequests[0].expiresLeftText.length > 0) {
            Text('·')
              .fontSize(12)
              .fontColor(this.palette.inkTertiary)
            Text(this.detail.pendingRequests[0].expiresLeftText)
              .fontFamily('monospace')
              .fontSize(11.5)
              .fontColor(this.palette.indicatorOrange)
          }

          Blank()

          if (this.detail.pendingRequests[0].questionSteps.length > 1) {
            Row({ space: 2 }) {
              Row() {
                HermeshSymbol({
                  name: 'chevron.left',
                  sizeVp: 12,
                  color:
                    this.clampedQuestionIdx(this.detail.pendingRequests[0].questionSteps.length) > 0
                      ? this.palette.ink
                      : this.palette.inkTertiary,
                  strokeWidth: 2.1,
                })
              }
              .width(26)
              .height(24)
              .justifyContent(FlexAlign.Center)
              .onClick(() => {
                this.stepQuestionDelta(-1);
              })

              Text(
                `${this.clampedQuestionIdx(this.detail.pendingRequests[0].questionSteps.length) + 1}/${
                  this.detail.pendingRequests[0].questionSteps.length
                }`
              )
                .fontFamily('monospace')
                .fontSize(12)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
                .padding({ left: 3, right: 3 })

              Row() {
                HermeshSymbol({
                  name: 'chevron.right',
                  sizeVp: 12,
                  color:
                    this.clampedQuestionIdx(this.detail.pendingRequests[0].questionSteps.length) + 1 <
                      this.detail.pendingRequests[0].questionSteps.length
                      ? this.palette.ink
                      : this.palette.inkTertiary,
                  strokeWidth: 2.1,
                })
              }
              .width(26)
              .height(24)
              .justifyContent(FlexAlign.Center)
              .onClick(() => {
                this.stepQuestionDelta(1);
              })
            }
            .padding({ left: 4, right: 4, top: 2, bottom: 2 })
            .backgroundColor(this.palette.fill2)
            .borderRadius(14)
          }
        }
        .width('100%')

        ForEach(
          [
            this.detail.pendingRequests[0].questionSteps[
              this.clampedQuestionIdx(this.detail.pendingRequests[0].questionSteps.length)
            ],
          ],
          (step: RichQuestionStepDto) => {
            Column({ space: 9 }) {
              if (step.header.trim().length > 0 && step.header.trim() !== step.text.trim()) {
                Text(step.header.trim())
                  .fontSize(11.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.inkSecondary)
              }

              Text(
                `${step.text}${step.multiSelect ? ` ${L('Select multiple')}` : ''}${
                  step.optional ? L(' (optional)') : ''
                }`
              )
                .fontSize(14.5)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)

              if (step.options.length > 0) {
                Column({ space: 7 }) {
                  ForEach(
                    step.options,
                    (opt: RichQuestionOptionDto) => {
                      Row({ space: 10 }) {
                        Column() {
                          VectorChoiceIndicator({
                            selected: this.isQuestionOptionPicked(step.id, opt.rawLabel),
                            multiSelect: step.multiSelect,
                            accentHex: this.palette.brandAccent,
                            borderHex: this.palette.inkTertiary,
                          })
                        }
                        .padding({ top: 1 })

                        Column({ space: 3 }) {
                          Row({ space: 6 }) {
                            Text(opt.label)
                              .fontSize(13.5)
                              .fontWeight(FontWeight.Medium)
                              .fontColor(this.palette.ink)
                              .layoutWeight(1)
                            if (opt.recommended) {
                              Text(L('Recommended'))
                                .fontSize(10.5)
                                .fontWeight(FontWeight.Bold)
                                .fontColor(
                                  this.isQuestionOptionPicked(step.id, opt.rawLabel)
                                    ? '#FFFFFF'
                                    : this.palette.brandAccent
                                )
                                .padding({ left: 6, right: 6, top: 2, bottom: 2 })
                                .backgroundColor(
                                  this.isQuestionOptionPicked(step.id, opt.rawLabel)
                                    ? this.palette.brandAccent
                                    : this.palette.brandAccentSoft
                                )
                                .borderRadius(5)
                            }
                          }
                          .width('100%')

                          if (opt.description.length > 0) {
                            Text(opt.description)
                              .fontSize(12)
                              .fontColor(this.palette.inkSecondary)
                          }
                        }
                        .layoutWeight(1)
                        .alignItems(HorizontalAlign.Start)
                      }
                      .width('100%')
                      .padding({ left: 12, right: 12, top: 10, bottom: 10 })
                      .alignItems(VerticalAlign.Top)
                      .backgroundColor(
                        this.isQuestionOptionPicked(step.id, opt.rawLabel)
                          ? this.palette.brandAccentSoft
                          : this.palette.fill
                      )
                      .borderRadius(15)
                      .border({
                        width: this.isQuestionOptionPicked(step.id, opt.rawLabel) ? 1.3 : 0.5,
                        color: this.isQuestionOptionPicked(step.id, opt.rawLabel)
                          ? this.palette.brandAccent
                          : this.palette.border,
                      })
                      .onClick(() => {
                        if (!this.isObserverOnly() && this.detail !== null && this.detail.pendingRequests.length > 0) {
                          this.toggleQuestionOption(this.detail.pendingRequests[0], step, opt);
                        }
                      })
                    },
                    (opt: RichQuestionOptionDto) =>
                      `qopt-${step.id}-${opt.id}-${opt.rawLabel}-${this.isQuestionOptionPicked(step.id, opt.rawLabel)}`
                  )
                }
                .width('100%')
              }

              // Custom text or secret field with leading 'lock' / 'square.and.pencil' & 'eye' / 'eye.slash'
              if (step.allowOther || step.options.length === 0) {
                Row({ space: 8 }) {
                  HermeshSymbol({
                    name: step.secret ? 'lock' : 'square.and.pencil',
                    sizeVp: 14.5,
                    color:
                      this.getQuestionCustomText(step.id).trim().length > 0
                        ? this.palette.brandAccent
                        : this.palette.inkSecondary,
                  })

                  TextInput({
                    text: this.getQuestionCustomText(step.id),
                    placeholder: step.secret
                      ? L('Your answer (secret: only the agent gets it, nothing records it)')
                      : step.options.length === 0
                        ? L('Write your answer…')
                        : L('Or write your own answer…'),
                  })
                    .type(step.secret && !this.questionRevealSecret ? InputType.Password : InputType.Normal)
                    .showPasswordIcon(false)
                    .layoutWeight(1)
                    .height(38)
                    .fontSize(13.5)
                    .fontColor(this.palette.ink)
                    .placeholderColor(this.palette.inkTertiary)
                    .backgroundColor(Color.Transparent)
                    .padding({ left: 0, right: 0 })
                    .enabled(!this.isObserverOnly())
                    .onEditChange((editing: boolean) => {
                      this.inlinePromptFocused = editing;
                    })
                    .onChange((v: string) => {
                      this.updateQuestionCustomText(step, v);
                    })
                    .onSubmit(() => {
                      this.handleQuestionInputSubmit();
                    })

                  if (step.secret) {
                    Row() {
                      HermeshSymbol({
                        name: this.questionRevealSecret ? 'eye.slash' : 'eye',
                        sizeVp: 16,
                        color: this.palette.inkSecondary,
                      })
                    }
                    .width(28)
                    .height(28)
                    .justifyContent(FlexAlign.Center)
                    .onClick(() => {
                      triggerLightHaptic();
                      this.questionRevealSecret = !this.questionRevealSecret;
                    })
                  }
                }
                .width('100%')
                .padding({ left: 12, right: 10, top: 2, bottom: 2 })
                .backgroundColor(
                  this.getQuestionCustomText(step.id).trim().length > 0 && !this.inlinePromptFocused
                    ? this.palette.brandAccentSoft
                    : this.palette.fill
                )
                .borderRadius(14)
                .border({
                  width: this.getQuestionCustomText(step.id).trim().length > 0 || this.inlinePromptFocused ? 1.1 : 0.5,
                  color:
                    this.getQuestionCustomText(step.id).trim().length > 0 || this.inlinePromptFocused
                      ? this.palette.brandAccent
                      : this.palette.border,
                })
              }

              // 2-Button Footer: Don't Answer + dynamic Continue / Skip / Answer
              if (!this.isObserverOnly() && this.detail !== null && this.detail.pendingRequests.length > 0) {
                Row({ space: 10 }) {
                  Button(L('Don’t Answer'))
                    .layoutWeight(1)
                    .height(38)
                    .fontSize(13)
                    .backgroundColor(this.palette.surfaceElevated)
                    .fontColor(this.palette.ink)
                    .borderRadius(12)
                    .enabled(!this.requestSubmitting)
                    .onClick(() => {
                      this.handleQuestionAction(true);
                    })

                  if (
                    !this.areAllRequiredQuestionsAnswered(this.detail.pendingRequests[0].questionSteps) &&
                    this.detail.pendingRequests[0].questionSteps.length > 1 &&
                    this.isQuestionStepAnswered(step) &&
                    this.nextUnansweredQuestionStep(
                      this.detail.pendingRequests[0].questionSteps,
                      this.clampedQuestionIdx(this.detail.pendingRequests[0].questionSteps.length)
                    ) >= 0
                  ) {
                    Button(L('Continue'))
                      .layoutWeight(1)
                      .height(38)
                      .fontSize(13)
                      .fontWeight(FontWeight.Bold)
                      .backgroundColor(this.palette.brandAccent)
                      .fontColor('#FFFFFF')
                      .borderRadius(12)
                      .onClick(() => {
                        this.advanceToNextUnansweredQuestion();
                      })
                  } else if (
                    !this.areAllRequiredQuestionsAnswered(this.detail.pendingRequests[0].questionSteps) &&
                    this.detail.pendingRequests[0].questionSteps.length > 1 &&
                    step.optional &&
                    this.nextUnansweredQuestionStep(
                      this.detail.pendingRequests[0].questionSteps,
                      this.clampedQuestionIdx(this.detail.pendingRequests[0].questionSteps.length)
                    ) >= 0
                  ) {
                    Button(L('Skip'))
                      .layoutWeight(1)
                      .height(38)
                      .fontSize(13)
                      .backgroundColor(this.palette.surfaceElevated)
                      .fontColor(this.palette.ink)
                      .borderRadius(12)
                      .onClick(() => {
                        this.advanceToNextUnansweredQuestion();
                      })
                  } else {
                    Button(L('Answer'))
                      .layoutWeight(1)
                      .height(38)
                      .fontSize(13)
                      .fontWeight(FontWeight.Bold)
                      .backgroundColor(this.palette.brandAccent)
                      .fontColor('#FFFFFF')
                      .opacity(
                        !this.requestSubmitting &&
                          this.areAllRequiredQuestionsAnswered(this.detail.pendingRequests[0].questionSteps)
                          ? 1.0
                          : 0.42
                      )
                      .borderRadius(12)
                      .enabled(
                        !this.requestSubmitting &&
                          this.areAllRequiredQuestionsAnswered(this.detail.pendingRequests[0].questionSteps)
                      )
                      .onClick(() => {
                        this.handleQuestionAction(false);
                      })
                  }
                }
                .width('100%')
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          },
          (st: RichQuestionStepDto) =>
            `qstep-${st.id}-${this.questionStepIdx}-${(this.questionPickedMap[st.id] ?? []).join(',')}-${this.getQuestionCustomText(st.id)}-${this.questionRevealSecret}-${this.requestSubmitting}`
        )
      }
      .width('100%')
      .padding(14)
      .backgroundColor(this.palette.surface)
      .borderRadius(22)
      .border({ width: 0.5, color: this.palette.border })
      .shadow({
        radius: 12,
        color: this.palette.isDark ? '#2E000000' : '#0E000000',
        offsetX: 0,
        offsetY: 3,
      })
      .alignItems(HorizontalAlign.Start)
      .gesture(
        PanGesture({ fingers: 1, direction: PanDirection.Horizontal, distance: 32 }).onActionEnd(
          (ev: GestureEvent) => {
            this.handleQuestionHorizontalSwipe(ev.offsetX);
          }
        )
      )
    }
  }

  @Builder
  renderToolApprovalCard() {
    if (
      this.detail !== null &&
      this.detail.pendingRequests.length > 0 &&
      this.detail.pendingRequests[0].toolApproval !== null
    ) {
      Column({ space: 10 }) {
        if (this.approvalShowingModes && !this.isObserverOnly()) {
          // In-card Permission Mode Picker
          Row() {
            Row({ space: 4 }) {
              HermeshSymbol({
                name: 'chevron.left',
                sizeVp: 14,
                color: this.palette.brandAccent,
                strokeWidth: 2.1,
              })
              Text(L('Back'))
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.brandAccent)
            }
            .onClick(() => {
              triggerLightHaptic();
              this.approvalPickedFullInModes = false;
              this.approvalShowingModes = false;
            })
            Blank()
            Text(L('Permission Mode'))
              .fontSize(14)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            Blank()
            Row().width(48).height(18)
          }
          .width('100%')

          ForEach(
            RUNTIME_MODES,
            (spec: RuntimeModeSpec) => {
              Row({ space: 10 }) {
                Stack({ alignContent: Alignment.Center }) {
                  if (spec.id === 'full_access') {
                    HermeshSymbol({
                      name: 'bolt.fill',
                      sizeVp: 14,
                      color: this.palette.indicatorOrange,
                    })
                  } else if (!this.approvalPickedFullInModes && this.runtimeMode === spec.id) {
                    HermeshSymbol({
                      name: 'checkmark',
                      sizeVp: 14,
                      color: this.palette.brandAccent,
                      strokeWidth: 2.2,
                    })
                  }
                }
                .width(18)
                .height(18)

                Column({ space: 2 }) {
                  Text(L(spec.labelKey))
                    .fontSize(13.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(spec.id === 'full_access' ? this.palette.indicatorOrange : this.palette.ink)
                  Text(
                    isRuntimeModeWithinCeiling(spec.id, this.maxRuntimeMode)
                      ? L(spec.hintKey)
                      : L('Above the limit this machine or grant allows')
                  )
                    .fontSize(11.5)
                    .fontColor(this.palette.inkSecondary)
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)
              }
              .width('100%')
              .padding({ left: 11, right: 11, top: 9, bottom: 9 })
              .opacity(isRuntimeModeWithinCeiling(spec.id, this.maxRuntimeMode) ? 1.0 : 0.45)
              .backgroundColor(
                spec.id === 'full_access' && this.approvalPickedFullInModes
                  ? this.palette.warningSoft
                  : !this.approvalPickedFullInModes && this.runtimeMode === spec.id
                    ? this.palette.brandAccentSoft
                    : this.palette.fill
              )
              .borderRadius(12)
              .border({
                width:
                  (spec.id === 'full_access' && this.approvalPickedFullInModes) ||
                  (!this.approvalPickedFullInModes && this.runtimeMode === spec.id)
                    ? 1.1
                    : 0.5,
                color:
                  spec.id === 'full_access' && this.approvalPickedFullInModes
                    ? this.palette.indicatorOrange
                    : !this.approvalPickedFullInModes && this.runtimeMode === spec.id
                      ? this.palette.brandAccent
                      : this.palette.border,
              })
              .onClick(() => {
                if (!isRuntimeModeWithinCeiling(spec.id, this.maxRuntimeMode) || this.requestSubmitting) {
                  return;
                }
                triggerLightHaptic();
                if (spec.id === 'full_access') {
                  this.approvalPickedFullInModes = true;
                  return;
                }
                this.applyRuntimeMode(spec.id);
                this.approvalModeNotice = L('Switched to %@', runtimeModeTitle(spec.id));
                this.approvalPickedFullInModes = false;
                this.approvalShowingModes = false;
              })
            },
            (spec: RuntimeModeSpec) =>
              `aprm-${spec.id}-${this.runtimeMode}-${this.approvalPickedFullInModes}-${this.maxRuntimeMode}`
          )

          if (this.approvalPickedFullInModes) {
            Text(
              L(
                'All commands and file edits in this session will run without asking, including this one.'
              )
            )
              .fontSize(11.5)
              .fontColor(this.palette.inkSecondary)
              .padding(10)
              .width('100%')
              .backgroundColor(this.palette.warningSoft)
              .borderRadius(11)
              .border({ width: 0.5, color: this.palette.indicatorOrange })

            Row({ space: 6 }) {
              HermeshSymbol({
                name: 'bolt.fill',
                sizeVp: 15,
                color: '#FFFFFF',
              })
              Text(L('Turn On Full Access & Allow'))
                .fontSize(13.5)
                .fontWeight(FontWeight.Bold)
                .fontColor('#FFFFFF')
            }
            .width('100%')
            .height(44)
            .justifyContent(FlexAlign.Center)
            .backgroundColor(this.palette.indicatorOrange)
            .borderRadius(14)
            .opacity(this.requestSubmitting ? 0.5 : 1.0)
            .enabled(!this.requestSubmitting)
            .onClick(() => {
              this.handleGrantFullAccessApproval();
            })
          }
        } else {
          // Main Approval Card Body
          Row({ space: 8 }) {
            AgentLogoView({
              agentId: this.agentRawId().length > 0 ? this.agentRawId() : this.agentDisplayName(),
              sizeVp: 20,
              isDark: this.palette.isDark,
            })
            Text(this.detail.pendingRequests[0].title)
              .fontSize(14)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .maxLines(2)
              .layoutWeight(1)
            if (this.detail.pendingRequests[0].toolApproval.outsideWorkspace) {
              Text(L('Outside the project'))
                .fontSize(11)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.indicatorOrange)
                .padding({ left: 8, right: 8, top: 3, bottom: 3 })
                .backgroundColor(this.palette.warningSoft)
                .borderRadius(10)
            }
          }
          .width('100%')

          if (this.detail.pendingRequests[0].toolApproval.reason.length > 0) {
            Text(this.detail.pendingRequests[0].toolApproval.reason)
              .fontSize(12.5)
              .fontColor(this.palette.inkSecondary)
          }

          if (this.approvalModeNotice.length > 0) {
            Row({ space: 5 }) {
              HermeshSymbol({
                name: 'checkmark.circle.fill',
                sizeVp: 13.5,
                color: this.palette.success,
              })
              Text(this.approvalModeNotice)
                .fontSize(11.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.success)
            }
            .padding({ left: 9, right: 10, top: 4, bottom: 4 })
            .backgroundColor(this.palette.successSoft)
            .borderRadius(12)
          }

          if (
            this.detail.pendingRequests[0].toolApproval.command.length > 0 ||
            this.detail.pendingRequests[0].toolApproval.targetPath.length > 0
          ) {
            Scroll() {
              Text(
                this.detail.pendingRequests[0].toolApproval.command.length > 0
                  ? this.detail.pendingRequests[0].toolApproval.command
                  : this.detail.pendingRequests[0].toolApproval.targetPath
              )
                .fontFamily('monospace')
                .fontSize(12)
                .fontColor(this.palette.ink)
                .width('100%')
                .copyOption(CopyOptions.LocalDevice)
            }
            .align(Alignment.Top)
            .constraintSize({ maxHeight: 128 })
            .padding({ left: 11, right: 11, top: 9, bottom: 9 })
            .width('100%')
            .backgroundColor(this.palette.surfaceCode)
            .borderRadius(13)
            .border({ width: 0.5, color: this.palette.borderSubtle })
          }

          if (this.detail.pendingRequests[0].toolApproval.diffPreview.length > 0) {
            this.renderDiffPreviewSnippet(
              this.detail.pendingRequests[0].toolApproval.diffPreview,
              parseUnifiedDiff(this.detail.pendingRequests[0].toolApproval.diffPreview)
            )
          }

          if (!this.isObserverOnly()) {
            // Trust-ladder concentric segmented scope selector [Once | Always Allow | Full Access]
            if (this.availableApprovalScopes(this.detail.pendingRequests[0].toolApproval).length > 1) {
              Row({ space: 2 }) {
                ForEach(
                  this.availableApprovalScopes(this.detail.pendingRequests[0].toolApproval),
                  (sc: string) => {
                    Row() {
                      Text(
                        sc === 'full_access'
                          ? L('Full Access')
                          : sc === 'always'
                            ? L('Always Allow')
                            : L('Once')
                      )
                        .fontSize(12)
                        .fontWeight(
                          this.effectiveApprovalScope(this.detail!.pendingRequests[0].toolApproval!) === sc
                            ? FontWeight.Bold
                            : FontWeight.Medium
                        )
                        .fontColor(
                          this.effectiveApprovalScope(this.detail!.pendingRequests[0].toolApproval!) === sc
                            ? sc === 'full_access'
                              ? this.palette.indicatorOrange
                              : this.palette.ink
                            : this.palette.inkSecondary
                        )
                        .maxLines(1)
                    }
                    .layoutWeight(1)
                    .padding({ top: 7, bottom: 7, left: 6, right: 6 })
                    .justifyContent(FlexAlign.Center)
                    .backgroundColor(
                      this.effectiveApprovalScope(this.detail!.pendingRequests[0].toolApproval!) === sc
                        ? sc === 'full_access'
                          ? this.palette.warningSoft
                          : this.palette.surface
                        : Color.Transparent
                    )
                    .borderRadius(10)
                    .border({
                      width:
                        this.effectiveApprovalScope(this.detail!.pendingRequests[0].toolApproval!) === sc
                          ? 0.5
                          : 0,
                      color:
                        sc === 'full_access' ? this.palette.indicatorOrange : this.palette.border,
                    })
                    .onClick(() => {
                      if (!this.requestSubmitting) {
                        triggerLightHaptic();
                        this.approvalScope = sc;
                      }
                    })
                  },
                  (sc: string) => `sc-${sc}-${this.approvalScope}-${this.runtimeMode}`
                )
              }
              .width('100%')
              .padding(3)
              .backgroundColor(this.palette.fill2)
              .borderRadius(13)
              .border({ width: 0.5, color: this.palette.borderSubtle })
            }

            // Scope hint caption
            Text(
              this.effectiveApprovalScope(this.detail.pendingRequests[0].toolApproval) === 'full_access'
                ? L('Switch to Full Access — stop asking for this session.')
                : this.effectiveApprovalScope(this.detail.pendingRequests[0].toolApproval) === 'always'
                  ? L('Don’t ask again for similar actions in this session.')
                  : L('Allow this once and ask again next time.')
            )
              .fontSize(11.5)
              .fontColor(
                this.effectiveApprovalScope(this.detail.pendingRequests[0].toolApproval) === 'full_access'
                  ? this.palette.indicatorOrange
                  : this.palette.inkSecondary
              )

            // Full-width Primary Confirm Button (vector bolt.fill when full_access)
            Row({ space: 6 }) {
              if (this.effectiveApprovalScope(this.detail.pendingRequests[0].toolApproval) === 'full_access') {
                HermeshSymbol({
                  name: 'bolt.fill',
                  sizeVp: 15,
                  color: '#FFFFFF',
                })
              }
              Text(
                this.effectiveApprovalScope(this.detail.pendingRequests[0].toolApproval) === 'full_access'
                  ? L('Turn On Full Access & Allow')
                  : this.effectiveApprovalScope(this.detail.pendingRequests[0].toolApproval) === 'always'
                    ? L('Always Allow')
                    : L('Allow Once')
              )
                .fontSize(14)
                .fontWeight(FontWeight.Bold)
                .fontColor('#FFFFFF')
            }
            .width('100%')
            .height(44)
            .justifyContent(FlexAlign.Center)
            .backgroundColor(
              this.effectiveApprovalScope(this.detail.pendingRequests[0].toolApproval) === 'full_access'
                ? this.palette.indicatorOrange
                : this.palette.brandAccent
            )
            .borderRadius(14)
            .opacity(this.requestSubmitting ? 0.5 : 1.0)
            .enabled(!this.requestSubmitting)
            .onClick(() => {
              this.handleApproveActiveTool();
            })

            // Footer Bar: Deny + Mode: ...
            Row({ space: 8 }) {
              Text(L('Deny'))
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.danger)
                .padding({ left: 10, right: 10, top: 6, bottom: 6 })
                .onClick(() => {
                  this.handleDeclineActiveRequest();
                })

              Blank()

              if (
                this.detail.pendingRequests[0].toolApproval.toolCategory !== 'qwenpaw' &&
                !this.detail.shareInfo.isSharedWithMe
              ) {
                Row({ space: 5 }) {
                  HermeshSymbol({
                    name: this.runtimeMode === 'full_access' ? 'bolt.fill' : 'shield',
                    sizeVp: 13,
                    color:
                      this.runtimeMode === 'full_access'
                        ? this.palette.indicatorOrange
                        : this.palette.inkSecondary,
                  })
                  Text(L('Mode: %@', runtimeModeTitle(this.runtimeMode)))
                    .fontSize(12)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.inkSecondary)
                  HermeshSymbol({
                    name: 'chevron.right',
                    sizeVp: 10.5,
                    color: this.palette.inkTertiary,
                    strokeWidth: 2.0,
                  })
                }
                .height(32)
                .padding({ left: 10, right: 10 })
                .backgroundColor(this.palette.fill)
                .borderRadius(10)
                .border({ width: 0.5, color: this.palette.border })
                .onClick(() => {
                  triggerLightHaptic();
                  this.approvalPickedFullInModes = false;
                  this.approvalShowingModes = true;
                })
              }
            }
            .width('100%')
          }
        }
      }
      .width('100%')
      .padding(14)
      .backgroundColor(this.palette.surface)
      .borderRadius(24)
      .border({ width: 0.5, color: this.palette.border })
      .shadow({
        radius: 16,
        color: this.palette.isDark ? '#38000000' : '#12000000',
        offsetX: 0,
        offsetY: 4,
      })
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder
  renderDiffPreviewSnippet(rawPreview: string, parsed: Array<DiffFile>) {
    Scroll() {
      if (parsed.length > 0) {
        Column({ space: 6 }) {
          ForEach(
            parsed,
            (df: DiffFile, idx: number) => {
              UnifiedDiffFileCard({
                diffFile: df,
                showHeader: true,
                palette: this.palette,
              })
            },
            (df: DiffFile, idx: number) => `apdf-${df.path}-${idx}`
          )
        }
        .width('100%')
      } else {
        Text(rawPreview)
          .fontFamily('monospace')
          .fontSize(11.5)
          .fontColor(this.palette.ink)
          .padding(10)
          .width('100%')
          .backgroundColor(this.palette.surfaceCode)
          .borderRadius(8)
      }
    }
    .align(Alignment.Top)
    .constraintSize({ maxHeight: 140 })
    .width('100%')
  }

  @Builder
  renderPlanReviewCard() {
    if (
      this.detail !== null &&
      this.detail.pendingRequests.length > 0 &&
      this.detail.pendingRequests[0].planReview !== null
    ) {
      Column({ space: 11 }) {
        // Header: AgentLogoView + "%@ · Plan ready" + gated "Plan -> Code" badge
        Row({ space: 6 }) {
          AgentLogoView({
            agentId: this.agentRawId().length > 0 ? this.agentRawId() : this.agentDisplayName(),
            sizeVp: 18,
            isDark: this.palette.isDark,
          })
          Text(L('%@ · Plan ready', this.agentDisplayName()))
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
            .layoutWeight(1)

          if (this.isPlanModeActive()) {
            Row({ space: 4 }) {
              Text('Plan')
                .fontSize(11)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
              HermeshSymbol({
                name: 'arrow.right',
                sizeVp: 10,
                color: this.palette.inkTertiary,
                strokeWidth: 2.0,
              })
              Text('Code')
                .fontSize(11)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
            }
            .padding({ left: 8, right: 8, top: 3, bottom: 3 })
            .backgroundColor(this.palette.fill2)
            .borderRadius(10)
          }
        }
        .width('100%')

        Text(
          this.detail.pendingRequests[0].planReview.title.trim().length > 0
            ? this.detail.pendingRequests[0].planReview.title.trim()
            : L('Start on this plan?')
        )
          .fontSize(14.5)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)

        if (!this.isObserverOnly()) {
          if (this.planRevising) {
            Row({ space: 8 }) {
              HermeshSymbol({
                name: 'square.and.pencil',
                sizeVp: 14.5,
                color:
                  this.planFeedbackText.trim().length > 0 || this.inlinePromptFocused
                    ? this.palette.brandAccent
                    : this.palette.inkSecondary,
              })
              TextInput({
                text: this.planFeedbackText,
                placeholder: L('Tell %@ what to adjust…', this.agentDisplayName()),
              })
                .layoutWeight(1)
                .height(38)
                .fontSize(13.5)
                .fontColor(this.palette.ink)
                .placeholderColor(this.palette.inkTertiary)
                .backgroundColor(Color.Transparent)
                .padding({ left: 0, right: 0 })
                .onEditChange((editing: boolean) => {
                  this.inlinePromptFocused = editing;
                })
                .onChange((v: string) => {
                  this.planFeedbackText = v;
                })
                .onSubmit(() => {
                  this.handleReviseActivePlan();
                })
            }
            .width('100%')
            .padding({ left: 12, right: 12, top: 2, bottom: 2 })
            .backgroundColor(
              this.planFeedbackText.trim().length > 0 && !this.inlinePromptFocused
                ? this.palette.brandAccentSoft
                : this.palette.fill
            )
            .borderRadius(14)
            .border({
              width: this.planFeedbackText.trim().length > 0 || this.inlinePromptFocused ? 1.1 : 0.5,
              color:
                this.planFeedbackText.trim().length > 0 || this.inlinePromptFocused
                  ? this.palette.brandAccent
                  : this.palette.border,
            })

            Row({ space: 10 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(12)
                .onClick(() => {
                  this.inlinePromptFocused = false;
                  this.planRevising = false;
                  this.planFeedbackText = '';
                })
              Button(L('Send Feedback'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13)
                .fontWeight(FontWeight.Bold)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .opacity(!this.requestSubmitting && this.planFeedbackText.trim().length > 0 ? 1.0 : 0.42)
                .borderRadius(12)
                .enabled(!this.requestSubmitting && this.planFeedbackText.trim().length > 0)
                .onClick(() => {
                  this.handleReviseActivePlan();
                })
            }
            .width('100%')
          } else {
            Row({ space: 10 }) {
              Button(L('Request Changes'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(12)
                .enabled(!this.requestSubmitting)
                .onClick(() => {
                  triggerLightHaptic();
                  this.planRevising = true;
                })
              Button(L('Approve & Start'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13)
                .fontWeight(FontWeight.Bold)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(12)
                .enabled(!this.requestSubmitting)
                .onClick(() => {
                  this.handleApproveActivePlan();
                })
            }
            .width('100%')
          }
        }
      }
      .width('100%')
      .padding(14)
      .backgroundColor(this.palette.surface)
      .borderRadius(22)
      .border({ width: 0.5, color: this.palette.border })
      .shadow({
        radius: 12,
        color: this.palette.isDark ? '#2E000000' : '#0E000000',
        offsetX: 0,
        offsetY: 3,
      })
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder
  renderSecretInputCard() {
    if (
      this.detail !== null &&
      this.detail.pendingRequests.length > 0 &&
      this.detail.pendingRequests[0].secretInput !== null
    ) {
      Column({ space: 10 }) {
        Row({ space: 8 }) {
          AgentLogoView({
            agentId: this.agentRawId().length > 0 ? this.agentRawId() : this.agentDisplayName(),
            sizeVp: 20,
            isDark: this.palette.isDark,
          })
          Text(
            this.detail.pendingRequests[0].secretInput.label.length > 0
              ? this.detail.pendingRequests[0].secretInput.label
              : sessionsL('Needs a secret')
          )
            .fontSize(14)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
        }
        .width('100%')

        if (this.detail.pendingRequests[0].secretInput.reason.length > 0) {
          Text(this.detail.pendingRequests[0].secretInput.reason)
            .fontSize(12.5)
            .fontColor(this.palette.inkSecondary)
        }

        if (this.detail.pendingRequests[0].secretInput.delivery.length > 0) {
          Text(this.detail.pendingRequests[0].secretInput.delivery)
            .fontFamily('monospace')
            .fontSize(11.5)
            .fontColor(this.palette.inkTertiary)
        }

        if (!this.isObserverOnly()) {
          Row({ space: 8 }) {
            HermeshSymbol({
              name: 'lock',
              sizeVp: 15,
              color:
                this.secretInputText.trim().length > 0
                  ? this.palette.brandAccent
                  : this.palette.inkSecondary,
            })

            TextInput({
              text: this.secretInputText,
              placeholder:
                this.detail.pendingRequests[0].secretInput.placeholder.length > 0
                  ? this.detail.pendingRequests[0].secretInput.placeholder
                  : L('Your answer (secret: only the agent gets it, nothing records it)'),
            })
              .type(this.secretInputRevealed ? InputType.Normal : InputType.Password)
              .showPasswordIcon(false)
              .layoutWeight(1)
              .height(38)
              .fontSize(13.5)
              .fontColor(this.palette.ink)
              .placeholderColor(this.palette.inkTertiary)
              .backgroundColor(Color.Transparent)
              .padding({ left: 0, right: 0 })
              .onChange((v: string) => {
                this.secretInputText = v;
              })

            Row() {
              HermeshSymbol({
                name: this.secretInputRevealed ? 'eye.slash' : 'eye',
                sizeVp: 16,
                color: this.palette.inkSecondary,
              })
            }
            .width(30)
            .height(30)
            .justifyContent(FlexAlign.Center)
            .onClick(() => {
              triggerLightHaptic();
              this.secretInputRevealed = !this.secretInputRevealed;
            })
          }
          .width('100%')
          .padding({ left: 12, right: 10, top: 2, bottom: 2 })
          .backgroundColor(this.palette.fill)
          .borderRadius(14)
          .border({
            width: this.secretInputText.trim().length > 0 ? 1 : 0.5,
            color: this.secretInputText.trim().length > 0 ? this.palette.brandAccent : this.palette.border,
          })

          Row({ space: 10 }) {
            Button(L('Don’t Answer'))
              .layoutWeight(1)
              .height(38)
              .fontSize(13)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(12)
              .enabled(!this.requestSubmitting)
              .onClick(() => {
                this.handleSecretInputAction(true);
              })
            Button(L('Send'))
              .layoutWeight(1)
              .height(38)
              .fontSize(13)
              .fontWeight(FontWeight.Bold)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .opacity(!this.requestSubmitting && this.secretInputText.trim().length > 0 ? 1.0 : 0.42)
              .borderRadius(12)
              .enabled(!this.requestSubmitting && this.secretInputText.trim().length > 0)
              .onClick(() => {
                this.handleSecretInputAction(false);
              })
          }
          .width('100%')
        }
      }
      .width('100%')
      .padding(14)
      .backgroundColor(this.palette.surface)
      .borderRadius(24)
      .border({ width: 0.5, color: this.palette.border })
      .shadow({
        radius: 16,
        color: this.palette.isDark ? '#38000000' : '#12000000',
        offsetX: 0,
        offsetY: 4,
      })
      .alignItems(HorizontalAlign.Start)
    }
  }

  // --- Unified Floating Bottom Composer Card & Floating ObserverBar ---

  @Builder
  renderComposerArea() {
    if (this.detail !== null) {
      if (this.isObserverOnly()) {
        // Floating ObserverBar with crisp vector 'eye' symbol
        Column() {
          Row({ space: 10 }) {
            HermeshSymbol({
              name: 'eye',
              sizeVp: 16,
              color: this.palette.inkSecondary,
            })
            Column({ space: 2 }) {
              Text(L('Observing only'))
                .fontSize(13)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
              Text(L('This is %@’s session. You can’t send messages.', this.detail.shareInfo.sharedByName))
                .fontSize(11.5)
                .fontColor(this.palette.inkSecondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)

            if (this.detail.presence.length > 0) {
              this.renderPresenceCircles()
            }
          }
          .width('100%')
          .constraintSize({ maxWidth: 768 })
          .padding({ left: 16, right: 12, top: 10, bottom: 10 })
          .backgroundColor(this.palette.surface)
          .borderRadius(24)
          .border({ width: 0.5, color: this.palette.border })
          .shadow({
            radius: 16,
            color: this.palette.isDark ? '#38000000' : '#12000000',
            offsetX: 0,
            offsetY: 4,
          })
        }
        .width('100%')
        .margin({ left: 0, right: 0, top: 4, bottom: 8 })
        .padding({ left: 12, right: 12 })
        .alignItems(HorizontalAlign.Center)
      } else if (
        (this.detail.session !== null && this.detail.session.status === 'archived') ||
        this.inlinePromptFocused
      ) {
        Column()
          .width(0)
          .height(0)
      } else {
        // Outer wrapper on page bg; inside is ONE unified floating Column({ space: 6 }) card
        Column() {
          Column({ space: 6 }) {
            // 1. DraftQuotesTray directly inside card top (zero nested grey box)
            if (this.draftQuotes.length > 0) {
              this.renderDraftQuotesTray()
            }

            // 2. AttachmentsStrip: 54x54 borderRadius(10) thumbs + 20x20 vector xmark; 32vp SessionFileIconView capsules; looped uploading placeholders
            if (this.draftAttachments.length > 0 || this.uploadingCount > 0) {
              Scroll() {
                Row({ space: 6 }) {
                  ForEach(
                    this.draftAttachments,
                    (att: AttachmentRefDto, idx: number) => {
                      if (
                        isRasterImagePathOrMime(att.name, att.mimeType) &&
                        this.attachmentThumbMap[att.blobSha256] !== undefined
                      ) {
                        Stack({ alignContent: Alignment.TopEnd }) {
                          Image(this.attachmentThumbMap[att.blobSha256])
                            .width(54)
                            .height(54)
                            .borderRadius(10)
                            .objectFit(ImageFit.Cover)
                            .border({ width: 0.5, color: this.palette.border })
                            .onClick(() => {
                              this.pushAttachmentRoute(att);
                            })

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
                          .margin(3)
                          .justifyContent(FlexAlign.Center)
                          .backgroundColor('#99000000')
                          .onClick(() => {
                            this.removeDraftAttachmentAt(idx);
                          })
                        }
                        .width(54)
                        .height(54)
                      } else {
                        Row({ space: 6 }) {
                          SessionFileIconView({
                            name: att.name,
                            isDir: false,
                            sizeVp: 15,
                            isDark: this.palette.isDark,
                          })
                          Text(fileBaseNameOf(att.name))
                            .fontSize(12.5)
                            .fontColor(this.palette.ink)
                            .maxLines(1)
                            .constraintSize({ maxWidth: 150 })
                            .textOverflow({ overflow: TextOverflow.Ellipsis })
                            .onClick(() => {
                              this.pushAttachmentRoute(att);
                            })
                          Row() {
                            HermeshSymbol({
                              name: 'xmark.circle.fill',
                              sizeVp: 15,
                              color: this.palette.inkTertiary,
                            })
                          }
                          .width(18)
                          .height(18)
                          .justifyContent(FlexAlign.Center)
                          .onClick(() => {
                            this.removeDraftAttachmentAt(idx);
                          })
                        }
                        .height(32)
                        .padding({ left: 10, right: 8 })
                        .backgroundColor(this.palette.surfaceElevated)
                        .borderRadius(16)
                      }
                    },
                    (att: AttachmentRefDto, idx: number) =>
                      `datt-${att.blobSha256}-${this.attachmentThumbMap[att.blobSha256] !== undefined}-${idx}`
                  )

                  ForEach(
                    this.uploadingPlaceholderIndices(),
                    (uIdx: number) => {
                      Row() {
                        LoadingProgress()
                          .width(18)
                          .height(18)
                          .color(this.palette.inkSecondary)
                      }
                      .width(54)
                      .height(54)
                      .justifyContent(FlexAlign.Center)
                      .backgroundColor(this.palette.surfaceElevated)
                      .borderRadius(10)
                    },
                    (uIdx: number) => `upl-${uIdx}-${this.uploadingCount}`
                  )
                }
                .padding({ left: 4, right: 4, top: 4 })
              }
              .scrollable(ScrollDirection.Horizontal)
              .scrollBar(BarState.Off)
              .width('100%')
            }

            // 3. Seamless Transparent Auto-Growing TextArea
            TextArea({
              text: this.composerText,
              placeholder: this.isSessionRunning()
                ? this.catalog !== null && !this.catalog.supportsLiveSteer
                  ? L('Say more; it goes to the next turn')
                  : L('Say more to steer this turn')
                : L('Keep going'),
            })
              .width('100%')
              .constraintSize({ minHeight: 36, maxHeight: 168 })
              .fontFamily(this.isDirectShellDraft() ? 'monospace' : 'sans-serif')
              .fontSize(15)
              .placeholderFont({ size: 15 })
              .placeholderColor(this.palette.inkTertiary)
              .fontColor(this.palette.ink)
              .backgroundColor(Color.Transparent)
              .borderRadius(0)
              .padding({ left: 10, right: 10, top: 6, bottom: 4 })
              .onChange((v: string) => {
                this.composerText = v;
                this.persistDraftToStore();
              })

            // 4. Unified 36vp Bottom Toolbar Row
            Row({ space: 6 }) {
              // 36x36 circular 'plus' button (disabled in Demo Mode)
              Stack({ alignContent: Alignment.BottomEnd }) {
                Row() {
                  HermeshSymbol({
                    name: 'plus',
                    sizeVp: 17,
                    color: this.palette.ink,
                    strokeWidth: 1.9,
                  })
                }
                .width(36)
                .height(36)
                .borderRadius(18)
                .justifyContent(FlexAlign.Center)
                .backgroundColor(this.palette.surfaceElevated)

                if (this.runtimeMode === 'full_access') {
                  Row()
                    .width(8.5)
                    .height(8.5)
                    .borderRadius(4.25)
                    .backgroundColor(this.palette.indicatorOrange)
                    .border({ width: 1.2, color: this.palette.surface })
                }
              }
              .width(36)
              .height(36)
              .opacity(this.isDemoMode ? 0.42 : 1.0)
              .enabled(!this.isDemoMode)
              .onClick(() => {
                if (!this.isDemoMode) {
                  triggerLightHaptic();
                  this.attachSheetOpen = true;
                }
              })

              // 36vp Agent · Model · Effort capsule
              if (!(this.detail.session?.isHer ?? false)) {
                Row({ space: 5 }) {
                  AgentLogoView({
                    agentId: this.agentRawId().length > 0 ? this.agentRawId() : this.agentDisplayName(),
                    sizeVp: 16,
                    isDark: this.palette.isDark,
                  })
                  Text(this.currentModelDisplayLabel())
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.ink)
                    .constraintSize({ maxWidth: 118 })
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                  if (this.currentEffortDisplayLabel().length > 0) {
                    Text(this.currentEffortDisplayLabel())
                      .fontSize(12)
                      .fontColor(this.palette.inkSecondary)
                      .maxLines(1)
                  }
                  HermeshSymbol({
                    name: 'chevron.down',
                    sizeVp: 10,
                    color: this.palette.inkTertiary,
                    strokeWidth: 2.0,
                  })
                }
                .height(36)
                .padding({ left: 10, right: 10 })
                .backgroundColor(this.palette.surfaceElevated)
                .borderRadius(18)
                .onClick(() => {
                  triggerLightHaptic();
                  this.pendingProviderSwitch = null;
                  this.modelSearchQuery = '';
                  this.modelSheetOpen = true;
                })
              }

              // 36vp Plan capsule (brandAccentSoft + brandAccent when active, surfaceElevated + inkSecondary inactive)
              if (!(this.detail.session?.isHer ?? false)) {
                Row() {
                  Text(L('Plan'))
                    .fontSize(12.5)
                    .fontWeight(this.planMode ? FontWeight.Bold : FontWeight.Medium)
                    .fontColor(this.planMode ? this.palette.brandAccent : this.palette.inkSecondary)
                }
                .height(36)
                .padding({ left: 12, right: 12 })
                .backgroundColor(this.planMode ? this.palette.brandAccentSoft : this.palette.surfaceElevated)
                .borderRadius(18)
                .onClick(() => {
                  triggerLightHaptic();
                  this.planMode = !this.planMode;
                  this.persistDraftToStore();
                })
              }

              // Tappable 36vp Direct shell capsule ('terminal' icon + brandAccent on brandAccentSoft)
              if (this.isDirectShellDraft()) {
                Row({ space: 5 }) {
                  HermeshSymbol({
                    name: 'terminal',
                    sizeVp: 13,
                    color: this.palette.brandAccent,
                  })
                  Text(L('Direct shell'))
                    .fontSize(12)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.brandAccent)
                }
                .height(36)
                .padding({ left: 10, right: 10 })
                .backgroundColor(this.palette.brandAccentSoft)
                .borderRadius(18)
                .onClick(() => {
                  triggerLightHaptic();
                  this.composerText = this.composerText.replace(/^[ \t]*![ \t]?/, '');
                  this.persistDraftToStore();
                })
              }

              Blank()

              // 36x36 circular Stop ('stop.fill')
              if (this.isSessionRunning()) {
                Row() {
                  HermeshSymbol({
                    name: 'stop.fill',
                    sizeVp: 14,
                    color: this.palette.ink,
                  })
                }
                .width(36)
                .height(36)
                .borderRadius(18)
                .justifyContent(FlexAlign.Center)
                .backgroundColor(this.palette.surfaceElevated)
                .onClick(() => {
                  triggerLightHaptic();
                  this.handleInterruptCurrentSession();
                })
              }

              // 36vp Submit capsule (collaborator) or 36x36 circular Send ('arrow.up')
              if (this.detail.shareInfo.isSharedWithMe && this.detail.shareInfo.myRole === 'collaborator') {
                Row() {
                  Text(L('Submit'))
                    .fontSize(13)
                    .fontWeight(FontWeight.Bold)
                    .fontColor(this.canSendComposer() ? '#FFFFFF' : this.palette.inkTertiary)
                }
                .height(36)
                .padding({ left: 14, right: 14 })
                .borderRadius(18)
                .backgroundColor(this.canSendComposer() ? this.palette.brandAccent : this.palette.surfaceElevated)
                .enabled(this.canSendComposer())
                .onClick(() => {
                  this.sendComposerMessage();
                })
              } else {
                Row() {
                  HermeshSymbol({
                    name: 'arrow.up',
                    sizeVp: 16,
                    color: this.canSendComposer() ? '#FFFFFF' : this.palette.inkTertiary,
                    strokeWidth: 2.2,
                  })
                }
                .width(36)
                .height(36)
                .borderRadius(18)
                .justifyContent(FlexAlign.Center)
                .backgroundColor(this.canSendComposer() ? this.palette.brandAccent : this.palette.surfaceElevated)
                .enabled(this.canSendComposer())
                .onClick(() => {
                  this.sendComposerMessage();
                })
              }
            }
            .width('100%')
          }
          .width('100%')
          .constraintSize({ maxWidth: 768 })
          .padding(6)
          .backgroundColor(this.palette.surface)
          .borderRadius(24)
          .border({ width: 0.5, color: this.palette.border })
          .shadow({
            radius: 16,
            color: this.palette.isDark ? '#38000000' : '#12000000',
            offsetX: 0,
            offsetY: 4,
          })
        }
        .width('100%')
        .padding({ left: 12, right: 12, top: 4, bottom: 8 })
        .alignItems(HorizontalAlign.Center)
      }
    }
  }

  @Builder
  renderDraftQuotesTray() {
    if (this.draftQuotes.length === 1 && !this.draftQuotes[0].mark) {
      // Single reply quote directly inside card top (no nested grey box)
      Row({ space: 8 }) {
        Column()
          .width(3)
          .borderRadius(1.5)
          .alignSelf(ItemAlign.Stretch)
          .backgroundColor(this.palette.brandAccent)

        Column({ space: 2 }) {
          Text(
            this.draftQuotes[0].own
              ? L('Quoting your own message')
              : L('Replying to %@', this.agentDisplayName())
          )
            .fontSize(11.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.brandAccent)
          Text(`“${this.draftQuotes[0].text}”`)
            .fontSize(12.5)
            .fontColor(this.palette.inkSecondary)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)
        .onClick(() => {
          this.openEditQuoteNote(0);
        })

        Row() {
          HermeshSymbol({
            name: 'xmark.circle.fill',
            sizeVp: 18,
            color: this.palette.inkTertiary,
          })
        }
        .width(26)
        .height(26)
        .justifyContent(FlexAlign.Center)
        .onClick(() => {
          this.removeDraftQuoteAt(0);
        })
      }
      .width('100%')
      .padding({ left: 6, right: 4, top: 4, bottom: 2 })
    } else if (!this.quotesListExpanded) {
      // Folded marks bar with 3vp full-height amber bar + 2nd preview line + xmark.circle.fill
      Row({ space: 8 }) {
        Column()
          .width(3)
          .borderRadius(1.5)
          .alignSelf(ItemAlign.Stretch)
          .backgroundColor(this.palette.isDark ? '#FFC400' : '#E8A000')

        Column({ space: 2 }) {
          Row({ space: 5 }) {
            Text(L('%lld Marked', this.draftQuotes.length))
              .fontSize(12)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.isDark ? '#FFC400' : '#C88400')
            HermeshSymbol({
              name: 'chevron.down',
              sizeVp: 10.5,
              color: this.palette.inkTertiary,
              strokeWidth: 2.0,
            })
          }
          Text(this.foldedMarksPreviewLine())
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)
        .onClick(() => {
          triggerLightHaptic();
          this.quotesListExpanded = true;
        })

        Row() {
          HermeshSymbol({
            name: 'xmark.circle.fill',
            sizeVp: 18,
            color: this.palette.inkTertiary,
          })
        }
        .width(26)
        .height(26)
        .justifyContent(FlexAlign.Center)
        .onClick(() => {
          triggerLightHaptic();
          this.draftQuotes = [];
          this.quotesListExpanded = false;
          this.persistDraftToStore();
        })
      }
      .width('100%')
      .padding({ left: 6, right: 4, top: 4, bottom: 2 })
    } else {
      // Expanded marks list directly inside card top
      Column({ space: 6 }) {
        Row({ space: 5 }) {
          Text(L('%lld Marked', this.draftQuotes.length))
            .fontSize(12)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.isDark ? '#FFC400' : '#C88400')
          HermeshSymbol({
            name: 'chevron.up',
            sizeVp: 10.5,
            color: this.palette.inkTertiary,
            strokeWidth: 2.0,
          })
          Blank()
        }
        .width('100%')
        .onClick(() => {
          triggerLightHaptic();
          this.quotesListExpanded = false;
        })

        ForEach(
          this.draftQuotes,
          (q: MessageQuoteDto, idx: number) => {
            Row({ space: 8 }) {
              Column()
                .width(3)
                .borderRadius(1.5)
                .alignSelf(ItemAlign.Stretch)
                .backgroundColor(
                  q.mark ? (this.palette.isDark ? '#FFC400' : '#E8A000') : this.palette.brandAccent
                )

              Column({ space: 2 }) {
                Text(`“${q.text}”`)
                  .fontSize(12)
                  .fontColor(this.palette.ink)
                  .maxLines(2)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                if (q.note.length > 0) {
                  Text(q.note)
                    .fontSize(11.5)
                    .fontColor(this.palette.inkSecondary)
                }
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)
              .onClick(() => {
                this.openEditQuoteNote(idx);
              })

              Row() {
                HermeshSymbol({
                  name: 'xmark.circle.fill',
                  sizeVp: 18,
                  color: this.palette.inkTertiary,
                })
              }
              .width(24)
              .height(24)
              .justifyContent(FlexAlign.Center)
              .onClick(() => {
                this.removeDraftQuoteAt(idx);
              })
            }
            .width('100%')
            .padding({ top: 3, bottom: 3 })
          },
          (_q: MessageQuoteDto, idx: number) => `dq-${idx}`
        )
      }
      .width('100%')
      .padding({ left: 6, right: 4, top: 4, bottom: 2 })
    }
  }

  // --- Shared Sub-Sheet Grabber & Circular Close Button ---

  @Builder
  renderSheetGrabber() {
    Row()
      .width(36)
      .height(4)
      .borderRadius(2)
      .backgroundColor(this.palette.fill3)
      .alignSelf(ItemAlign.Center)
  }

  @Builder
  renderSheetCloseButton(action: () => void) {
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
    .justifyContent(FlexAlign.Center)
    .backgroundColor(this.palette.fill2)
    .onClick(() => {
      triggerLightHaptic();
      action();
    })
  }

  // --- Modal Sub-Sheets ---

  private runningBackgroundTasks(): Array<BackgroundTaskDto> {
    if (this.detail === null) {
      return [];
    }
    return this.detail.backgroundTasks.filter((bt: BackgroundTaskDto) => bt.status === 'running');
  }

  private finishedBackgroundTasks(): Array<BackgroundTaskDto> {
    if (this.detail === null) {
      return [];
    }
    return this.detail.backgroundTasks.filter((bt: BackgroundTaskDto) => bt.status !== 'running');
  }

  private selectedBackgroundTask(): BackgroundTaskDto | null {
    if (this.detail === null || this.selectedBgTaskId.length === 0) {
      return null;
    }
    for (let i = 0; i < this.detail.backgroundTasks.length; i++) {
      if (this.detail.backgroundTasks[i].taskId === this.selectedBgTaskId) {
        return this.detail.backgroundTasks[i];
      }
    }
    return null;
  }

  @Builder
  renderBackgroundTaskCard(bt: BackgroundTaskDto) {
    Row({ space: 11 }) {
      Column() {
        HermeshSymbol({
          name:
            bt.kind === 'subagent'
              ? 'sparkles'
              : bt.kind === 'schedule'
                ? 'clock'
                : bt.kind === 'daemon'
                  ? 'waveform'
                  : 'terminal',
          sizeVp: 16,
          color: bt.status === 'running' ? this.palette.ink : this.palette.inkSecondary,
        })
      }
      .padding({ top: 1 })

      Column({ space: 5 }) {
        Text(bt.title.length > 0 ? bt.title : bt.command.length > 0 ? bt.command : bt.taskId)
          .fontSize(14)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })

        Row({ space: 8 }) {
          Text(
            bt.kind === 'subagent'
              ? L('Sub-agent')
              : bt.kind === 'schedule'
                ? L('Schedule')
                : bt.kind === 'daemon'
                  ? L('Service')
                  : 'Shell'
          )
            .fontSize(11.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)

          Text(
            bt.status === 'running'
              ? L('Running')
              : bt.status === 'completed'
                ? L('Completed')
                : bt.status === 'failed'
                  ? L('Failed')
                  : L('Stopped')
          )
            .fontSize(11.5)
            .fontColor(
              bt.status === 'running'
                ? this.palette.success
                : bt.status === 'failed'
                  ? this.palette.danger
                  : this.palette.inkTertiary
            )

          if (bt.startedAtSec > 0) {
            Text(
              formatElapsedDurationSec(
                bt.status === 'running'
                  ? Math.max(0, this.liveNowSec - bt.startedAtSec)
                  : Math.max(0, (bt.completedAtSec > 0 ? bt.completedAtSec : this.liveNowSec) - bt.startedAtSec)
              )
            )
              .fontFamily('monospace')
              .fontSize(11)
              .fontColor(this.palette.inkTertiary)
          }
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      if (bt.status === 'running' && !this.isObserverOnly()) {
        Button(L('Stop'))
          .height(28)
          .fontSize(11.5)
          .backgroundColor(this.palette.dangerSoft)
          .fontColor(this.palette.danger)
          .borderRadius(9)
          .onClick(() => {
            this.stopBgTask(bt.taskId);
          })
      } else {
        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 13,
          color: this.palette.inkTertiary,
          strokeWidth: 2.0,
        })
      }
    }
    .width('100%')
    .padding({ left: 14, right: 14, top: 12, bottom: 12 })
    .backgroundColor(this.palette.surface)
    .borderRadius(18)
    .border({ width: 0.5, color: this.palette.border })
    .alignItems(VerticalAlign.Center)
    .onClick(() => {
      triggerLightHaptic();
      this.selectedBgTaskId = bt.taskId;
    })
  }

  @Builder
  renderBackgroundTasksSheet() {
    Column() {
      Blank()
        .onClick(() => {
          this.confirmStopAllBg = false;
          this.selectedBgTaskId = '';
          this.bgSheetOpen = false;
        })

      Column({ space: 12 }) {
        this.renderSheetGrabber()

        if (this.selectedBackgroundTask() !== null) {
          // Dark #0A0B0F terminal output detail view for selected background task
          Row({ space: 8 }) {
            Row({ space: 4 }) {
              HermeshSymbol({
                name: 'chevron.left',
                sizeVp: 15,
                color: this.palette.ink,
                strokeWidth: 2.1,
              })
            }
            .width(30)
            .height(30)
            .borderRadius(15)
            .justifyContent(FlexAlign.Center)
            .backgroundColor(this.palette.fill2)
            .onClick(() => {
              triggerLightHaptic();
              this.selectedBgTaskId = '';
            })

            Text(
              (this.selectedBackgroundTask()?.title ?? '').length > 0
                ? (this.selectedBackgroundTask()?.title ?? '')
                : (this.selectedBackgroundTask()?.command ?? '')
            )
              .fontSize(15.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)

            if (this.selectedBackgroundTask()?.status === 'running' && !this.isObserverOnly()) {
              Button(L('Stop'))
                .height(28)
                .fontSize(11.5)
                .backgroundColor(this.palette.dangerSoft)
                .fontColor(this.palette.danger)
                .borderRadius(9)
                .onClick(() => {
                  this.handleStopSelectedBgTask();
                })
            }

            this.renderSheetCloseButton(() => {
              this.selectedBgTaskId = '';
              this.bgSheetOpen = false;
            })
          }
          .width('100%')

          if ((this.selectedBackgroundTask()?.command ?? '').length > 0) {
            Text(`$ ${this.selectedBackgroundTask()?.command ?? ''}`)
              .fontFamily('monospace')
              .fontSize(11.5)
              .fontColor('#A3A19A')
              .padding(11)
              .width('100%')
              .backgroundColor('#14151B')
              .borderRadius(12)
              .copyOption(CopyOptions.LocalDevice)
          }

          Scroll() {
            Column({ space: 6 }) {
              if ((this.selectedBackgroundTask()?.outputTail ?? '').trim().length > 0) {
                AnsiTerminalTextView({
                  rawText: this.selectedBackgroundTask()?.outputTail ?? '',
                  palette: this.palette,
                  forceDark: true,
                  fontSizeVp: 11.5,
                })
              } else {
                Text(L('No output yet'))
                  .fontFamily('monospace')
                  .fontSize(11.5)
                  .fontColor('#8E8C84')
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }
          .align(Alignment.Top)
          .width('100%')
          .constraintSize({ minHeight: 160, maxHeight: 380 })
          .padding(12)
          .backgroundColor('#0A0B0F')
          .borderRadius(16)
        } else {
          // Grouped Running (N) / Completed (N) list with 2-tap Stop All confirmation
          Row({ space: 10 }) {
            Text(L('Background Tasks'))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .layoutWeight(1)

            if (this.detail !== null && this.detail.activeBackgroundCount > 1 && !this.isObserverOnly()) {
              if (this.confirmStopAllBg) {
                Row({ space: 6 }) {
                  Text(L('Cancel'))
                    .fontSize(12)
                    .fontColor(this.palette.inkSecondary)
                    .onClick(() => {
                      this.confirmStopAllBg = false;
                    })
                  Button(L('Stop All'))
                    .height(28)
                    .fontSize(11.5)
                    .backgroundColor(this.palette.danger)
                    .fontColor('#FFFFFF')
                    .borderRadius(9)
                    .onClick(() => {
                      this.confirmStopAllBg = false;
                      this.stopBgTask('');
                    })
                }
              } else {
                Button(L('Stop All'))
                  .height(30)
                  .fontSize(12)
                  .backgroundColor(this.palette.dangerSoft)
                  .fontColor(this.palette.danger)
                  .borderRadius(15)
                  .onClick(() => {
                    triggerLightHaptic();
                    this.confirmStopAllBg = true;
                  })
              }
            }

            this.renderSheetCloseButton(() => {
              this.confirmStopAllBg = false;
              this.bgSheetOpen = false;
            })
          }
          .width('100%')

          Scroll() {
            Column({ space: 12 }) {
              if (this.runningBackgroundTasks().length > 0) {
                Column({ space: 8 }) {
                  Row({ space: 6 }) {
                    Text(L('Running'))
                      .fontSize(12.5)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.inkSecondary)
                    Text(`${this.runningBackgroundTasks().length}`)
                      .fontFamily('monospace')
                      .fontSize(12)
                      .fontColor(this.palette.inkTertiary)
                    HermeshSymbol({
                      name: 'chevron.down',
                      sizeVp: 11,
                      color: this.palette.inkTertiary,
                      strokeWidth: 2.0,
                    })
                    .rotate({ angle: this.bgFoldRunning ? -90 : 0 })
                    .animation({ duration: 180, curve: Curve.FastOutSlowIn })
                    Blank()
                  }
                  .width('100%')
                  .padding({ left: 4, right: 4 })
                  .onClick(() => {
                    this.bgFoldRunning = !this.bgFoldRunning;
                  })

                  if (!this.bgFoldRunning) {
                    ForEach(
                      this.runningBackgroundTasks(),
                      (bt: BackgroundTaskDto) => {
                        this.renderBackgroundTaskCard(bt)
                      },
                      (bt: BackgroundTaskDto) => `btr-${bt.taskId}-${bt.status}-${bt.outputTail.length}`
                    )
                  }
                }
                .width('100%')
              }

              if (this.finishedBackgroundTasks().length > 0) {
                Column({ space: 8 }) {
                  Row({ space: 6 }) {
                    Text(L('Completed'))
                      .fontSize(12.5)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.inkSecondary)
                    Text(`${this.finishedBackgroundTasks().length}`)
                      .fontFamily('monospace')
                      .fontSize(12)
                      .fontColor(this.palette.inkTertiary)
                    HermeshSymbol({
                      name: 'chevron.down',
                      sizeVp: 11,
                      color: this.palette.inkTertiary,
                      strokeWidth: 2.0,
                    })
                    .rotate({ angle: this.bgFoldCompleted ? -90 : 0 })
                    .animation({ duration: 180, curve: Curve.FastOutSlowIn })
                    Blank()
                  }
                  .width('100%')
                  .padding({ left: 4, right: 4 })
                  .onClick(() => {
                    this.bgFoldCompleted = !this.bgFoldCompleted;
                  })

                  if (!this.bgFoldCompleted) {
                    ForEach(
                      this.finishedBackgroundTasks(),
                      (bt: BackgroundTaskDto) => {
                        this.renderBackgroundTaskCard(bt)
                      },
                      (bt: BackgroundTaskDto) => `btf-${bt.taskId}-${bt.status}-${bt.outputTail.length}`
                    )
                  }
                }
                .width('100%')
              }
            }
            .width('100%')
          }
          .align(Alignment.Top)
          .width('100%')
          .constraintSize({ maxHeight: '70%' })
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 10, bottom: 20 })
      .backgroundColor(this.palette.bg)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5 }, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
    .backgroundColor('rgba(0,0,0,0.42)')
  }

  @Builder
  renderMarkNoteModal() {
    Column() {
      Blank()
        .onClick(() => {
          this.markModalOpen = false;
        })

      Column({ space: 12 }) {
        this.renderSheetGrabber()

        Row({ space: 8 }) {
          this.renderSheetCloseButton(() => {
            this.markModalOpen = false;
          })
          Blank()
          Text(L('Mark'))
            .fontSize(16)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Blank()
          Text(L('Done'))
            .fontSize(14.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.brandAccent)
            .onClick(() => {
              this.saveMarkModal();
            })
        }
        .width('100%')

        if (this.markTargetQuote !== null) {
          Row({ space: 10 }) {
            Column()
              .width(3)
              .borderRadius(1.5)
              .alignSelf(ItemAlign.Stretch)
              .backgroundColor(this.palette.isDark ? '#FFC400' : '#E8A000')

            Text(`“${this.markTargetQuote.text}”`)
              .fontSize(13)
              .lineHeight(19)
              .fontColor(this.palette.inkSecondary)
              .maxLines(4)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)
          }
          .padding(11)
          .width('100%')
          .backgroundColor(this.palette.fill)
          .borderRadius(12)
        }

        TextInput({
          text: this.markNoteDraft,
          placeholder: L('Ask, or Say Something (Optional)'),
        })
          .width('100%')
          .height(44)
          .fontSize(14.5)
          .fontColor(this.palette.ink)
          .placeholderColor(this.palette.inkTertiary)
          .backgroundColor(this.palette.fill)
          .borderRadius(12)
          .border({ width: 0.5, color: this.palette.border })
          .onChange((v: string) => {
            this.markNoteDraft = v;
          })
          .onSubmit(() => {
            this.saveMarkModal();
          })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 10, bottom: 20 })
      .backgroundColor(this.palette.surface)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5 }, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
    .backgroundColor('rgba(0,0,0,0.42)')
  }

  @Builder
  renderRewindForkModal() {
    Column() {
      Blank()
        .onClick(() => {
          if (!this.rewindBusy) {
            this.rewindModalOpen = false;
          }
        })

      Column({ space: 12 }) {
        this.renderSheetGrabber()

        Row({ space: 8 }) {
          Text(L('Rewind to Here?'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .layoutWeight(1)

          this.renderSheetCloseButton(() => {
            if (!this.rewindBusy) {
              this.rewindModalOpen = false;
            }
          })
        }
        .width('100%')

        if (this.rewindPromptText.length > 0) {
          Text(`#${this.rewindTurnOrdinal} · ${this.rewindPromptText}`)
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .padding(11)
            .width('100%')
            .backgroundColor(this.palette.fill)
            .borderRadius(12)
        }

        if (this.rewindCheckpointId.length > 0) {
          Column({ space: 8 }) {
            this.renderRewindOptionRow(
              'conversation_and_code',
              L('Code and Conversation'),
              L('Restore workspace files to before this message and rewind later turns.')
            )
            this.renderRewindOptionRow(
              'conversation_only',
              L('Conversation Only'),
              L('Keep current workspace files untouched and rewind later turns.')
            )
            this.renderRewindOptionRow(
              'code_only',
              L('Code Only'),
              L('Restore workspace files to before this message while keeping the conversation.')
            )
          }
          .width('100%')
        } else {
          // Non-Git folder explanation
          Row({ space: 10 }) {
            HermeshSymbol({
              name: 'info.circle',
              sizeVp: 16,
              color: this.palette.inkSecondary,
            })
            Text(
              L(
                'This folder has no Git checkpoints. Messages from here onward will be rewound and this prompt will return to the composer.'
              )
            )
              .fontSize(12.5)
              .lineHeight(18)
              .fontColor(this.palette.inkSecondary)
              .layoutWeight(1)
          }
          .padding(12)
          .width('100%')
          .backgroundColor(this.palette.fill)
          .borderRadius(12)
          .border({ width: 0.5, color: this.palette.borderSubtle })
        }

        Row({ space: 10 }) {
          Button(L('Fork from Here'))
            .layoutWeight(1)
            .height(42)
            .fontSize(13.5)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(12)
            .enabled(!this.rewindBusy)
            .onClick(() => {
              this.executeForkFromTurn(this.rewindTurnOrdinal, this.rewindPromptText);
            })

          Button(
            this.rewindCheckpointId.length > 0 && this.rewindMode === 'code_only'
              ? L('Restore Code')
              : L('Rewind')
          )
            .layoutWeight(1)
            .height(42)
            .fontSize(13.5)
            .fontWeight(FontWeight.Bold)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(12)
            .enabled(!this.rewindBusy)
            .onClick(() => {
              this.executeRewind();
            })
        }
        .width('100%')
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 10, bottom: 20 })
      .backgroundColor(this.palette.surface)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5 }, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
    .backgroundColor('rgba(0,0,0,0.42)')
  }

  @Builder
  renderRewindOptionRow(modeId: string, title: string, subtitle: string) {
    Row({ space: 10 }) {
      Column() {
        VectorChoiceIndicator({
          selected: this.rewindMode === modeId,
          multiSelect: false,
          accentHex: this.palette.brandAccent,
          borderHex: this.palette.inkTertiary,
        })
      }
      .padding({ top: 1 })

      Column({ space: 2 }) {
        Text(title)
          .fontSize(13.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
        Text(subtitle)
          .fontSize(11.5)
          .fontColor(this.palette.inkSecondary)
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
    .padding(11)
    .alignItems(VerticalAlign.Top)
    .backgroundColor(this.rewindMode === modeId ? this.palette.brandAccentSoft : this.palette.fill)
    .borderRadius(12)
    .border({
      width: this.rewindMode === modeId ? 1.1 : 0.5,
      color: this.rewindMode === modeId ? this.palette.brandAccent : this.palette.border,
    })
    .onClick(() => {
      triggerLightHaptic();
      this.rewindMode = modeId;
    })
  }

  @Builder
  renderShellModal() {
    Column() {
      Blank()
        .onClick(() => {
          if (!this.shellRunning) {
            this.shellModalOpen = false;
          }
        })

      Column({ space: 12 }) {
        this.renderSheetGrabber()

        Row({ space: 8 }) {
          HermeshSymbol({
            name: 'terminal',
            sizeVp: 17,
            color: this.palette.inkSecondary,
          })
          Text(L('Workspace Command'))
            .fontSize(16.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .layoutWeight(1)

          if (this.shellRunning) {
            Button(L('Stop'))
              .height(28)
              .fontSize(12)
              .backgroundColor(this.palette.dangerSoft)
              .fontColor(this.palette.danger)
              .borderRadius(9)
              .onClick(() => {
                this.stopRunningShell();
              })
          } else if (!this.pendingShellDestructive && this.shellDurationMs > 0) {
            Row({ space: 4 }) {
              if (!this.shellStopped && this.shellExitCode === 0) {
                HermeshSymbol({
                  name: 'checkmark',
                  sizeVp: 11.5,
                  color: this.palette.success,
                  strokeWidth: 2.2,
                })
              }
              Text(
                this.shellStopped
                  ? L('Stopped')
                  : `${this.shellExitCode === 0 ? '0' : `exit ${this.shellExitCode}`} · ${(this.shellDurationMs / 1000).toFixed(1)}s`
              )
                .fontFamily('monospace')
                .fontSize(11.5)
                .fontColor(
                  this.shellStopped
                    ? this.palette.warning
                    : this.shellExitCode === 0
                      ? this.palette.success
                      : this.palette.danger
                )
            }
          }

          this.renderSheetCloseButton(() => {
            this.stopRunningShell();
            this.shellModalOpen = false;
          })
        }
        .width('100%')

        Text(`$ ${this.pendingShellCmd}`)
          .fontFamily('monospace')
          .fontSize(12.5)
          .fontColor(this.palette.ink)
          .padding(11)
          .width('100%')
          .backgroundColor(this.palette.surfaceCode)
          .borderRadius(11)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .copyOption(CopyOptions.LocalDevice)

        if (this.pendingShellDestructive) {
          Column({ space: 8 }) {
            Row({ space: 6 }) {
              HermeshSymbol({
                name: 'exclamationmark.triangle',
                sizeVp: 15,
                color: this.palette.warning,
              })
              Text(L('Run this command?'))
                .fontSize(14)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.warning)
            }
            Text(kitL('Approve only if you know this command and trust where it comes from.'))
              .fontSize(12.5)
              .fontColor(this.palette.inkSecondary)
            Row({ space: 10 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(38)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(11)
                .onClick(() => {
                  this.shellModalOpen = false;
                })
              Button(L('Run'))
                .layoutWeight(1)
                .height(38)
                .backgroundColor(this.palette.warning)
                .fontColor('#FFFFFF')
                .borderRadius(11)
                .onClick(() => {
                  this.executeConfirmedShell();
                })
            }
            .width('100%')
          }
          .width('100%')
          .padding(12)
          .backgroundColor(this.palette.warningSoft)
          .borderRadius(12)
          .alignItems(HorizontalAlign.Start)
        } else {
          Scroll() {
            Column({ space: 4 }) {
              if (this.shellRawOutput.length > 0) {
                AnsiTerminalTextView({
                  rawText: this.shellRawOutput,
                  palette: this.palette,
                  forceDark: true,
                  fontSizeVp: 12,
                })
              } else {
                Text(this.shellRunning ? L('Waiting for output…') : L('(no output)'))
                  .fontFamily('monospace')
                  .fontSize(12)
                  .fontColor('#8E8C84')
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }
          .align(Alignment.Top)
          .width('100%')
          .constraintSize({ minHeight: 110, maxHeight: 260 })
          .padding(12)
          .backgroundColor('#0A0B0F')
          .borderRadius(14)

          if (!this.shellRunning && (this.shellRawOutput.length > 0 || this.shellDurationMs > 0)) {
            Row({ space: 10 }) {
              Button(L('Copy Output'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(11)
                .onClick(() => {
                  copyTextToClipboard(stripTerminalEscapes(this.shellRawOutput));
                  triggerLightHaptic();
                  AppStore.instance.showToast(L('Copied'));
                })
              if (!this.isObserverOnly()) {
                Button(L('Send to Chat'))
                  .layoutWeight(1)
                  .height(38)
                  .fontSize(13)
                  .fontWeight(FontWeight.Bold)
                  .backgroundColor(this.palette.brandAccent)
                  .fontColor('#FFFFFF')
                  .borderRadius(11)
                  .enabled(!this.shellSentToChat)
                  .onClick(() => {
                    this.sendShellOutputToChat();
                  })
              }
            }
            .width('100%')
          }
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 10, bottom: 20 })
      .backgroundColor(this.palette.surface)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5 }, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
    .backgroundColor('rgba(0,0,0,0.42)')
  }

  @Builder
  renderAttachAndModeModal() {
    Column() {
      Blank()
        .onClick(() => {
          this.attachSheetOpen = false;
        })

      Column({ space: 14 }) {
        this.renderSheetGrabber()

        Row() {
          Text(L('Add Photos or Files'))
            .fontSize(16)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
          this.renderSheetCloseButton(() => {
            this.attachSheetOpen = false;
          })
        }
        .width('100%')

        // Two crisp borderRadius(16) surface tiles with 22vp brandAccent 'photo' & 'folder' vector icons
        if (!this.isDemoMode) {
          Row({ space: 10 }) {
            Column({ space: 10 }) {
              HermeshSymbol({
                name: 'photo',
                sizeVp: 22,
                color: this.palette.brandAccent,
              })
              Text(L('Photos'))
                .fontSize(15)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
            }
            .layoutWeight(1)
            .padding(14)
            .alignItems(HorizontalAlign.Start)
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.border })
            .onClick(() => {
              triggerLightHaptic();
              this.pickAndUploadAttachments(true);
            })

            Column({ space: 10 }) {
              HermeshSymbol({
                name: 'folder',
                sizeVp: 22,
                color: this.palette.brandAccent,
              })
              Text(L('Files'))
                .fontSize(15)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
            }
            .layoutWeight(1)
            .padding(14)
            .alignItems(HorizontalAlign.Start)
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .border({ width: 0.5, color: this.palette.border })
            .onClick(() => {
              triggerLightHaptic();
              this.pickAndUploadAttachments(false);
            })
          }
          .width('100%')
        }

        // Inset-grouped Permission Mode card
        if (!(this.detail?.session?.isHer ?? false) && !(this.detail?.shareInfo.isSharedWithMe ?? false)) {
          Column({ space: 6 }) {
            Text(L('Permission mode'))
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 6 })

            Column() {
              ForEach(
                RUNTIME_MODES,
                (spec: RuntimeModeSpec, idx: number) => {
                  Column() {
                    if (idx > 0) {
                      Divider()
                        .color(this.palette.borderSubtle)
                        .strokeWidth(0.5)
                        .margin({ left: 40 })
                    }
                    Row({ space: 10 }) {
                      Stack({ alignContent: Alignment.Center }) {
                        if (this.runtimeMode === spec.id) {
                          HermeshSymbol({
                            name: 'checkmark',
                            sizeVp: 15,
                            color: this.palette.brandAccent,
                            strokeWidth: 2.2,
                          })
                        }
                      }
                      .width(18)
                      .height(18)

                      Column({ space: 2 }) {
                        Text(L(spec.labelKey))
                          .fontSize(14)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(
                            spec.id === 'full_access' ? this.palette.indicatorOrange : this.palette.ink
                          )
                        Text(
                          isRuntimeModeWithinCeiling(spec.id, this.maxRuntimeMode)
                            ? L(spec.hintKey)
                            : L('Above the limit this machine or grant allows')
                        )
                          .fontSize(12)
                          .fontColor(this.palette.inkSecondary)
                      }
                      .layoutWeight(1)
                      .alignItems(HorizontalAlign.Start)
                    }
                    .width('100%')
                    .padding({ left: 14, right: 14, top: 11, bottom: 11 })
                    .opacity(isRuntimeModeWithinCeiling(spec.id, this.maxRuntimeMode) ? 1.0 : 0.42)
                    .onClick(() => {
                      if (isRuntimeModeWithinCeiling(spec.id, this.maxRuntimeMode)) {
                        this.applyRuntimeMode(spec.id);
                      }
                    })
                  }
                },
                (spec: RuntimeModeSpec, idx: number) =>
                  `rm-${spec.id}-${this.runtimeMode}-${this.maxRuntimeMode}-${idx}`
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(16)
            .clip(true)
            .border({ width: 0.5, color: this.palette.border })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 10, bottom: 22 })
      .backgroundColor(this.palette.bg)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5 }, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
    .backgroundColor('rgba(0,0,0,0.42)')
  }

  private filteredCatalogProviders(): Array<ComposerProviderDto> {
    if (this.catalog === null) {
      return [];
    }
    const q = this.modelSearchQuery.trim().toLowerCase();
    if (q.length === 0) {
      return this.catalog.providers;
    }
    const out: Array<ComposerProviderDto> = [];
    for (let p = 0; p < this.catalog.providers.length; p++) {
      const prov = this.catalog.providers[p];
      const matchedModels = prov.models.filter(
        (m: ComposerModelDto) =>
          m.name.toLowerCase().includes(q) ||
          m.shortName.toLowerCase().includes(q) ||
          m.slug.toLowerCase().includes(q) ||
          prov.displayName.toLowerCase().includes(q)
      );
      if (matchedModels.length > 0) {
        const copy: ComposerProviderDto = {
          instanceId: prov.instanceId,
          displayName: prov.displayName,
          driver: prov.driver,
          enabled: prov.enabled,
          installed: prov.installed,
          authenticated: prov.authenticated,
          unusableReason: prov.unusableReason,
          version: prov.version,
          supportsImages: prov.supportsImages,
          supportsFiles: prov.supportsFiles,
          supportsLiveSteer: prov.supportsLiveSteer,
          supportedRuntimeModes: prov.supportedRuntimeModes,
          defaultModelSlug: prov.defaultModelSlug,
          models: matchedModels,
        };
        out.push(copy);
      }
    }
    return out;
  }

  @Builder
  renderSessionGitPopoverModal() {
    Column() {
      Blank()
        .onClick(() => {
          this.gitPopoverOpen = false;
        })

      Column({ space: 12 }) {
        this.renderSheetGrabber()

        if (this.detail !== null && this.detail.session !== null) {
          // 1. Status Headline + Copy-Branch / Open-PR Icon Buttons + Close Button
          Row({ space: 8 }) {
            SharedGitDeliveryGlyphView({
              state: this.gitGlyphState(this.detail.session),
              sizeVp: 18,
              color: this.gitToneHex(this.detail.session),
              isDark: this.palette.isDark,
            })

            Text(this.gitDeliveryHeadline(this.detail.session))
              .fontSize(16.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)

            if (this.detail.session.branch.length > 0) {
              Row() {
                HermeshSymbol({
                  name: 'doc.on.doc',
                  sizeVp: 15,
                  color: this.palette.inkSecondary,
                })
              }
              .width(32)
              .height(32)
              .borderRadius(16)
              .justifyContent(FlexAlign.Center)
              .backgroundColor(this.palette.fill)
              .onClick(() => {
                this.copyCurrentGitBranch();
              })
            }

            if (this.detail.session.gitPrUrl.startsWith('http')) {
              Row() {
                HermeshSymbol({
                  name: 'arrow.up.right',
                  sizeVp: 15,
                  color: this.gitToneHex(this.detail.session),
                  strokeWidth: 2.0,
                })
              }
              .width(32)
              .height(32)
              .borderRadius(16)
              .justifyContent(FlexAlign.Center)
              .backgroundColor(this.gitPrimaryActionBgHex(this.detail.session))
              .onClick(() => {
                this.openCurrentGitPrUrl();
              })
            }

            this.renderSheetCloseButton(() => {
              this.gitPopoverOpen = false;
            })
          }
          .width('100%')

          // 2. Delivery Card Box: Branch -> Base Row & Optional Diff Changes Row
          Column({ space: 0 }) {
            if (this.detail.session.branch.length > 0) {
              Row({ space: 7 }) {
                SharedGitDeliveryGlyphView({
                  state: 'branch',
                  sizeVp: 14,
                  color: this.palette.inkSecondary,
                  isDark: this.palette.isDark,
                })
                Text(this.detail.session.branch)
                  .fontFamily('monospace')
                  .fontSize(13)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .flexShrink(1)

                if (
                  this.resolvedBaseBranch(this.detail.session).length > 0 &&
                  this.resolvedBaseBranch(this.detail.session) !== this.detail.session.branch
                ) {
                  HermeshSymbol({
                    name: 'arrow.right',
                    sizeVp: 11,
                    color: this.palette.inkTertiary,
                    strokeWidth: 2.0,
                  })
                  Text(this.resolvedBaseBranch(this.detail.session))
                    .fontFamily('monospace')
                    .fontSize(12.5)
                    .fontColor(this.palette.inkSecondary)
                    .maxLines(1)
                }

                Blank()
              }
              .width('100%')
              .padding({ left: 13, right: 13, top: 11, bottom: 11 })
            }

            if (this.sessionHasChanges(this.detail.session)) {
              if (this.detail.session.branch.length > 0) {
                Divider()
                  .color(this.palette.borderSubtle)
                  .strokeWidth(0.5)
              }
              Row({ space: 8 }) {
                HermeshSymbol({
                  name: 'plusminus',
                  sizeVp: 14,
                  color: this.palette.inkSecondary,
                })
                Text(L('Changes'))
                  .fontSize(13.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
                  .layoutWeight(1)
                if (this.detail.session.insertions > 0 || this.detail.session.deletions === 0) {
                  Text(`+${this.detail.session.insertions}`)
                    .fontFamily('monospace')
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.gitAdd)
                }
                if (this.detail.session.deletions > 0) {
                  Text(`−${this.detail.session.deletions}`)
                    .fontFamily('monospace')
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.gitDel)
                }
                HermeshSymbol({
                  name: 'chevron.right',
                  sizeVp: 12,
                  color: this.palette.inkTertiary,
                  strokeWidth: 2.0,
                })
              }
              .width('100%')
              .padding({ left: 13, right: 13, top: 11, bottom: 11 })
              .onClick(() => {
                this.openSessionChangesSheet(0);
              })
            }
          }
          .width('100%')
          .backgroundColor(this.palette.fill)
          .borderRadius(14)
          .border({ width: 0.5, color: this.palette.border })

          // 3. State-Tinted Primary Delivery Action + Expandable Secondary Delivery Choices
          if (
            !this.isObserverOnly() &&
            this.isSessionMachineOnline(this.detail.session) &&
            this.detail.session.status !== 'archived' &&
            this.availableGitQuickActions(this.detail.session).length > 0
          ) {
            Row({ space: 0 }) {
              Row({ space: 7 }) {
                SharedGitDeliveryGlyphView({
                  state:
                    this.availableGitQuickActions(this.detail.session)[0].id === 'commitPush'
                      ? 'unpushed'
                      : 'pr_open',
                  sizeVp: 15,
                  color: this.gitToneHex(this.detail.session),
                  isDark: this.palette.isDark,
                })
                Text(L(this.availableGitQuickActions(this.detail.session)[0].titleKey))
                  .fontSize(13.5)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.ink)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
              .layoutWeight(1)
              .height(42)
              .padding({ left: 13, right: 10 })
              .justifyContent(FlexAlign.Center)
              .onClick(() => {
                this.triggerPrimaryGitDeliveryAction();
              })

              if (this.availableGitQuickActions(this.detail.session).length > 1) {
                Row()
                  .width(0.5)
                  .height(42)
                  .backgroundColor(this.gitPrimaryActionBorderHex(this.detail.session))

                Row() {
                  HermeshSymbol({
                    name: this.gitActionsExpanded ? 'chevron.up' : 'chevron.down',
                    sizeVp: 13,
                    color: this.palette.inkSecondary,
                    strokeWidth: 2.0,
                  })
                }
                .width(44)
                .height(42)
                .justifyContent(FlexAlign.Center)
                .onClick(() => {
                  triggerLightHaptic();
                  this.gitActionsExpanded = !this.gitActionsExpanded;
                })
              }
            }
            .width('100%')
            .height(42)
            .backgroundColor(this.gitPrimaryActionBgHex(this.detail.session))
            .borderRadius(12)
            .clip(true)
            .border({ width: 0.5, color: this.gitPrimaryActionBorderHex(this.detail.session) })

            if (this.gitActionsExpanded && this.availableGitQuickActions(this.detail.session).length > 1) {
              Column() {
                ForEach(
                  this.availableGitQuickActions(this.detail.session).slice(1),
                  (act: GitQuickActionSpec, aIdx: number) => {
                    Column() {
                      if (aIdx > 0) {
                        Divider()
                          .color(this.palette.borderSubtle)
                          .strokeWidth(0.5)
                      }
                      Row({ space: 8 }) {
                        SharedGitDeliveryGlyphView({
                          state: act.id === 'commitOnly' || act.id === 'commitPush' ? 'unpushed' : 'pr_open',
                          sizeVp: 14,
                          color: this.palette.inkSecondary,
                          isDark: this.palette.isDark,
                        })
                        Text(L(act.titleKey))
                          .fontSize(13.5)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(this.palette.ink)
                          .layoutWeight(1)
                      }
                      .width('100%')
                      .padding({ left: 13, right: 13, top: 10, bottom: 10 })
                      .onClick(() => {
                        this.gitActionsExpanded = false;
                        this.sendQuickPrompt(L(act.askKey));
                      })
                    }
                  },
                  (act: GitQuickActionSpec) => `gqa-${act.id}`
                )
              }
              .width('100%')
              .backgroundColor(this.palette.fill)
              .borderRadius(12)
              .border({ width: 0.5, color: this.palette.border })
            }
          } else if (this.detail.session.gitPrUrl.startsWith('http')) {
            Row({ space: 6 }) {
              Text(L('Open'))
                .fontSize(13.5)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
              HermeshSymbol({
                name: 'arrow.up.right',
                sizeVp: 13,
                color: this.gitToneHex(this.detail.session),
                strokeWidth: 2.0,
              })
            }
            .width('100%')
            .height(40)
            .justifyContent(FlexAlign.Center)
            .backgroundColor(this.gitPrimaryActionBgHex(this.detail.session))
            .borderRadius(12)
            .border({ width: 0.5, color: this.gitPrimaryActionBorderHex(this.detail.session) })
            .onClick(() => {
              this.openCurrentGitPrUrl();
            })
          }
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 10, bottom: 20 })
      .backgroundColor(this.palette.surface)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5 }, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
    .backgroundColor('rgba(0,0,0,0.42)')
  }

  @Builder
  renderModelPickerModal() {
    Column() {
      Blank()
        .onClick(() => {
          this.pendingProviderSwitch = null;
          this.modelSheetOpen = false;
        })

      Column({ space: 12 }) {
        this.renderSheetGrabber()

        Row({ space: 8 }) {
          if (this.detail !== null && this.detail.session !== null) {
            EnvironmentBadgeView({
              platform: this.currentMachinePlatform(),
              machineName: this.detail.session.machineName,
              online: this.isSessionMachineOnline(this.detail.session),
              sizeVp: 22,
              tiled: false,
              showDot: false,
              isDark: this.palette.isDark,
            })
          }
          Text(L('Model'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
          this.renderSheetCloseButton(() => {
            this.pendingProviderSwitch = null;
            this.modelSheetOpen = false;
          })
        }
        .width('100%')

        if (this.pendingProviderSwitch !== null) {
          Column({ space: 12 }) {
            Row({ space: 6 }) {
              Text(this.pendingProviderSwitch.fromName)
                .fontSize(15)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
              HermeshSymbol({
                name: 'arrow.right',
                sizeVp: 13,
                color: this.palette.inkSecondary,
                strokeWidth: 2.0,
              })
              Text(this.pendingProviderSwitch.toName)
                .fontSize(15)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
            }
            Row({ space: 10 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(40)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(12)
                .onClick(() => {
                  this.pendingProviderSwitch = null;
                })
              Button(L('Continue'))
                .layoutWeight(1)
                .height(40)
                .fontWeight(FontWeight.Bold)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(12)
                .onClick(() => {
                  this.confirmPendingProviderSwitch();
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
          // Vector Search Bar
          Row({ space: 8 }) {
            HermeshSymbol({
              name: 'magnifyingglass',
              sizeVp: 15,
              color: this.palette.inkTertiary,
            })
            TextInput({ text: this.modelSearchQuery, placeholder: L('Search') })
              .layoutWeight(1)
              .height(36)
              .fontSize(13.5)
              .fontColor(this.palette.ink)
              .placeholderColor(this.palette.inkTertiary)
              .backgroundColor(Color.Transparent)
              .padding({ left: 0, right: 0 })
              .onChange((v: string) => {
                this.modelSearchQuery = v;
              })
            if (this.modelSearchQuery.length > 0) {
              Row() {
                HermeshSymbol({
                  name: 'xmark.circle.fill',
                  sizeVp: 15,
                  color: this.palette.inkTertiary,
                })
              }
              .width(26)
              .height(26)
              .justifyContent(FlexAlign.Center)
              .onClick(() => {
                triggerLightHaptic();
                this.modelSearchQuery = '';
              })
            }
          }
          .width('100%')
          .padding({ left: 11, right: 8 })
          .backgroundColor(this.palette.surface)
          .borderRadius(12)
          .border({ width: 0.5, color: this.palette.border })

          // Concentric Segmented Reasoning Effort Track
          if (this.currentReasoningChoices().length > 0) {
            Column({ space: 8 }) {
              Row({ space: 6 }) {
                HermeshSymbol({
                  name: 'gauge',
                  sizeVp: 14,
                  color: this.palette.inkSecondary,
                })
                Text(L('Reasoning Effort'))
                  .fontSize(12)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.inkSecondary)
              }
              .padding({ left: 4 })

              Row({ space: 2 }) {
                ForEach(
                  this.currentReasoningChoices(),
                  (ch: ComposerReasoningChoiceDto) => {
                    Row() {
                      Text(effortDisplayTitle(ch.id, ch.label))
                        .fontSize(12)
                        .fontWeight(this.selectedEffort === ch.id ? FontWeight.Bold : FontWeight.Medium)
                        .fontColor(this.selectedEffort === ch.id ? this.palette.ink : this.palette.inkSecondary)
                        .maxLines(1)
                    }
                    .layoutWeight(1)
                    .height(34)
                    .padding({ left: 4, right: 4 })
                    .justifyContent(FlexAlign.Center)
                    .backgroundColor(
                      this.selectedEffort === ch.id ? this.palette.surface : Color.Transparent
                    )
                    .borderRadius(11)
                    .border({
                      width: this.selectedEffort === ch.id ? 0.5 : 0,
                      color: this.palette.border,
                    })
                    .shadow(
                      this.selectedEffort === ch.id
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
                      this.commitModelAndEffortSelection(
                        this.selectedProviderId,
                        this.selectedModelSlug,
                        ch.id,
                        false
                      );
                    })
                  },
                  (ch: ComposerReasoningChoiceDto) => `eff-${ch.id}-${this.selectedEffort}`
                )
              }
              .width('100%')
              .padding(3)
              .backgroundColor(this.palette.fill2)
              .borderRadius(14)
              .border({ width: 0.5, color: this.palette.borderSubtle })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }

          Scroll() {
            Column({ space: 12 }) {
              ForEach(
                this.filteredCatalogProviders(),
                (prov: ComposerProviderDto) => {
                  Column({ space: 6 }) {
                    Row({ space: 6 }) {
                      AgentLogoView({
                        agentId: prov.driver.length > 0 ? prov.driver : prov.instanceId,
                        sizeVp: 16,
                        isDark: this.palette.isDark,
                      })
                      Text(prov.displayName.length > 0 ? prov.displayName : codingAgentTitle(prov.instanceId))
                        .fontSize(12)
                        .fontWeight(FontWeight.Bold)
                        .fontColor(this.palette.inkSecondary)
                    }
                    .width('100%')
                    .padding({ left: 4 })

                    Column() {
                      ForEach(
                        prov.models,
                        (mod: ComposerModelDto, mIdx: number) => {
                          Column() {
                            if (mIdx > 0) {
                              Divider()
                                .color(this.palette.borderSubtle)
                                .strokeWidth(0.5)
                                .margin({ left: 38 })
                            }
                            Row({ space: 10 }) {
                              Stack({ alignContent: Alignment.Center }) {
                                if (
                                  this.selectedProviderId === prov.instanceId &&
                                  this.selectedModelSlug === mod.slug
                                ) {
                                  HermeshSymbol({
                                    name: 'checkmark',
                                    sizeVp: 14.5,
                                    color: this.palette.brandAccent,
                                    strokeWidth: 2.2,
                                  })
                                }
                              }
                              .width(18)
                              .height(18)

                              Column({ space: 2 }) {
                                Text(mod.name.length > 0 ? mod.name : mod.slug)
                                  .fontSize(14)
                                  .fontWeight(FontWeight.Medium)
                                  .fontColor(this.palette.ink)
                                if (mod.badge.length > 0) {
                                  Text(mod.badge)
                                    .fontSize(11)
                                    .fontColor(this.palette.brandAccent)
                                    .maxLines(1)
                                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                                }
                              }
                              .layoutWeight(1)
                              .alignItems(HorizontalAlign.Start)
                            }
                            .width('100%')
                            .padding({ left: 12, right: 12, top: 10, bottom: 10 })
                            .onClick(() => {
                              this.pickModelFromSheet(prov, mod);
                            })
                          }
                        },
                        (mod: ComposerModelDto) => `pm-${prov.instanceId}-${mod.slug}-${this.selectedModelSlug}`
                      )
                    }
                    .width('100%')
                    .backgroundColor(this.palette.surface)
                    .borderRadius(16)
                    .clip(true)
                    .border({ width: 0.5, color: this.palette.border })
                  }
                  .width('100%')
                },
                (prov: ComposerProviderDto) => `prov-${prov.instanceId}-${prov.models.length}`
              )
            }
            .width('100%')
          }
          .align(Alignment.Top)
          .width('100%')
          .constraintSize({ maxHeight: 360 })
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 10, bottom: 20 })
      .backgroundColor(this.palette.bg)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5 }, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
    .backgroundColor('rgba(0,0,0,0.42)')
  }

  @Builder
  renderRenameSessionModal() {
    Column() {
      Blank()
        .onClick(() => {
          if (!this.actionModalBusy) {
            this.renameModalOpen = false;
          }
        })

      Column({ space: 12 }) {
        this.renderSheetGrabber()

        Row({ space: 8 }) {
          this.renderSheetCloseButton(() => {
            if (!this.actionModalBusy) {
              this.renameModalOpen = false;
            }
          })
          Blank()
          Text(L('Rename Session'))
            .fontSize(16)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Blank()
          Text(L('Save'))
            .fontSize(14.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.renameDraft.trim().length > 0 ? this.palette.brandAccent : this.palette.inkTertiary)
            .onClick(() => {
              this.commitRenameSession();
            })
        }
        .width('100%')

        TextInput({ text: this.renameDraft, placeholder: L('Rename Session') })
          .width('100%')
          .height(42)
          .fontSize(14.5)
          .fontColor(this.palette.ink)
          .placeholderColor(this.palette.inkTertiary)
          .backgroundColor(this.palette.fill)
          .borderRadius(12)
          .border({ width: 0.5, color: this.palette.border })
          .onChange((v: string) => {
            this.renameDraft = v;
          })
          .onSubmit(() => {
            this.commitRenameSession();
          })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 10, bottom: 20 })
      .backgroundColor(this.palette.surface)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5 }, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
    .backgroundColor('rgba(0,0,0,0.42)')
  }

  @Builder
  renderArchiveConfirmModal() {
    Column() {
      Blank()
        .onClick(() => {
          if (!this.actionModalBusy) {
            this.archiveModalOpen = false;
          }
        })

      Column({ space: 12 }) {
        this.renderSheetGrabber()

        Row({ space: 8 }) {
          Text(L('Archive'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
          this.renderSheetCloseButton(() => {
            if (!this.actionModalBusy) {
              this.archiveModalOpen = false;
            }
          })
        }
        .width('100%')

        if (this.archiveCheck !== null) {
          if (this.archiveCheck.uncommittedFiles > 0) {
            Text(`${L('Uncommitted changes')} (${this.archiveCheck.uncommittedFiles})`)
              .fontSize(13)
              .fontColor(this.palette.inkSecondary)
          }
          if (this.archiveCheck.localFiles.length > 0) {
            Row({ space: 10 }) {
              VectorChoiceIndicator({
                selected: this.archiveDeleteFiles,
                multiSelect: true,
                accentHex: this.palette.brandAccent,
                borderHex: this.palette.inkTertiary,
              })
              Text(`${L('Delete')} (${this.archiveCheck.localFiles.length})`)
                .fontSize(13.5)
                .fontColor(this.palette.ink)
                .layoutWeight(1)
            }
            .width('100%')
            .padding(12)
            .backgroundColor(this.palette.fill)
            .borderRadius(12)
            .onClick(() => {
              triggerLightHaptic();
              this.archiveDeleteFiles = !this.archiveDeleteFiles;
            })
          }
        }

        Row({ space: 10 }) {
          Button(L('Cancel'))
            .layoutWeight(1)
            .height(42)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(12)
            .enabled(!this.actionModalBusy)
            .onClick(() => {
              this.archiveModalOpen = false;
            })
          Button(L('Archive'))
            .layoutWeight(1)
            .height(42)
            .fontWeight(FontWeight.Bold)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(12)
            .enabled(!this.actionModalBusy)
            .onClick(() => {
              this.confirmArchiveCurrentSession();
            })
        }
        .width('100%')
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 10, bottom: 20 })
      .backgroundColor(this.palette.surface)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5 }, color: this.palette.border })
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
    .height('100%')
    .backgroundColor('rgba(0,0,0,0.42)')
  }

  @Builder
  renderDeleteConfirmModal() {
    Column() {
      Blank()
        .onClick(() => {
          if (!this.actionModalBusy) {
            this.deleteModalOpen = false;
          }
        })

      Column({ space: 12 }) {
        this.renderSheetGrabber()

        Row({ space: 8 }) {
          Text(L('Delete…'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
          this.renderSheetCloseButton(() => {
            if (!this.actionModalBusy) {
              this.deleteModalOpen = false;
            }
          })
        }
        .width('100%')

        Text(this.sessionTitle())
          .fontSize(13.5)
          .fontColor(this.palette.inkSecondary)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })

        Row({ space: 10 }) {
          Button(L('Cancel'))
            .layoutWeight(1)
            .height(42)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(12)
            .enabled(!this.actionModalBusy)
            .onClick(() => {
              this.deleteModalOpen = false;
            })
          Button(L('Delete'))
            .layoutWeight(1)
            .height(42)
            .fontWeight(FontWeight.Bold)
            .backgroundColor(this.palette.danger)
            .fontColor('#FFFFFF')
            .borderRadius(12)
            .enabled(!this.actionModalBusy)
            .onClick(() => {
              this.commitDeleteSessionFromMenu();
            })
        }
        .width('100%')
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 10, bottom: 20 })
      .backgroundColor(this.palette.surface)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5 }, color: this.palette.border })
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
    .height('100%')
    .backgroundColor('rgba(0,0,0,0.42)')
  }

  @Builder
  renderRemoveShareConfirmModal() {
    Column() {
      Blank()
        .onClick(() => {
          if (!this.actionModalBusy) {
            this.removeShareModalOpen = false;
          }
        })

      Column({ space: 12 }) {
        this.renderSheetGrabber()

        Row({ space: 8 }) {
          Text(L('Remove This Share…'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
          this.renderSheetCloseButton(() => {
            if (!this.actionModalBusy) {
              this.removeShareModalOpen = false;
            }
          })
        }
        .width('100%')

        Text(this.sessionTitle())
          .fontSize(13.5)
          .fontColor(this.palette.inkSecondary)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })

        Row({ space: 10 }) {
          Button(L('Cancel'))
            .layoutWeight(1)
            .height(42)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(12)
            .enabled(!this.actionModalBusy)
            .onClick(() => {
              this.removeShareModalOpen = false;
            })
          Button(L('Remove'))
            .layoutWeight(1)
            .height(42)
            .fontWeight(FontWeight.Bold)
            .backgroundColor(this.palette.danger)
            .fontColor('#FFFFFF')
            .borderRadius(12)
            .enabled(!this.actionModalBusy)
            .onClick(() => {
              this.commitRemoveThisShare();
            })
        }
        .width('100%')
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 10, bottom: 20 })
      .backgroundColor(this.palette.surface)
      .borderRadius({ topLeft: 26, topRight: 26 })
      .border({ width: { top: 0.5 }, color: this.palette.border })
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
    .height('100%')
    .backgroundColor('rgba(0,0,0,0.42)')
  }
}

// ============================================================================
// 2. SessionFileRouteView
// ============================================================================

@Component
export struct SessionFileRouteView {
  @Prop route: AppRouteEntry = createRouteEntry('SessionFile');
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State fileDetail: SessionFileDetailDto | null = null;
  @State activeTurnId: string = '';
  @State loading: boolean = true;
  @State errorText: string = '';
  @State showRawSource: boolean = false;
  @State moreMenuOpen: boolean = false;
  @State imagePixelMap: image.PixelMap | null = null;
  @State zoomScale: number = 1.0;
  @State exporting: boolean = false;
  @State codeLines: Array<NumberedCodeLine> = [];

  private readonly codeScroller: Scroller = new Scroller();
  private readonly webPreviewCtrl: webview.WebviewController = new webview.WebviewController();

  aboutToAppear(): void {
    this.activeTurnId = this.route.turnId;
    this.loadFile(this.activeTurnId);
  }

  private resolvedSessionId(): string {
    return this.route.sessionId.length > 0 ? this.route.sessionId : AppStore.instance.selectedSessionId;
  }

  private resolvedMachineId(): string {
    return resolveSessionMachineId(this.route.machineId, this.resolvedSessionId());
  }

  private resolvedPath(): string {
    return this.route.path.length > 0 ? this.route.path : this.route.id;
  }

  private hasRichPreview(): boolean {
    const d = this.fileDetail;
    if (d === null || d.kind !== 'text') {
      return false;
    }
    return (
      d.viewKind === 'markdown' ||
      isHtmlPathOrMime(d.path, '') ||
      isSvgPathOrMime(d.path, '')
    );
  }

  private async loadFile(turnRunId: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const sid = this.resolvedSessionId();
    const mid = this.resolvedMachineId();
    const path = this.resolvedPath();
    if (eng === null || sid.length === 0 || path.length === 0) {
      this.loading = false;
      this.errorText = L('File not found');
      return;
    }
    this.loading = true;
    this.errorText = '';
    this.imagePixelMap = null;
    this.codeLines = [];
    try {
      const detail = await eng.readSessionFileDetail(mid, sid, turnRunId, path);
      this.fileDetail = detail;
      if (detail.imageBase64.length > 0) {
        await this.decodeBase64Image(detail.imageBase64);
      } else if (detail.kind === 'text') {
        this.prepareCodeLines(detail.text, detail.path);
      }
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.loading = false;
    }
  }

  private async decodeBase64Image(b64: string): Promise<void> {
    try {
      const bytes = base64Decode(b64);
      const ab = bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength);
      const src = image.createImageSource(ab);
      this.imagePixelMap = await src.createPixelMap();
      this.zoomScale = 1.0;
    } catch {
      this.imagePixelMap = null;
    }
  }

  private prepareCodeLines(rawText: string, path: string): void {
    const normalized = rawText.replace(/\r\n/g, '\n');
    const rawLines = normalized.split('\n');
    const startLine = this.route.line > 0 ? this.route.line : 0;
    const endLine = this.route.endLine >= startLine && startLine > 0 ? this.route.endLine : startLine;
    const lang = fileExtLang(path);
    const cached =
      normalized.length <= 48000
        ? RenderBridgeManager.instance.getCachedHighlight(lang, normalized, this.palette.isDark)
        : null;

    this.codeLines = this.buildNumberedLines(rawLines, startLine, endLine, cached);

    if (normalized.length <= 48000) {
      RenderBridgeManager.instance.requestShikiHighlight(
        lang,
        normalized,
        this.palette.isDark,
        (hl: HighlightedCode) => {
          this.codeLines = this.buildNumberedLines(rawLines, startLine, endLine, hl);
        }
      );
    }

    if (startLine > 0) {
      const scrollTarget = Math.max(0, startLine - 5);
      setTimeout(() => {
        this.codeScroller.scrollToIndex(scrollTarget, false, ScrollAlign.START);
      }, 60);
    }
  }

  private buildNumberedLines(
    rawLines: Array<string>,
    startLine: number,
    endLine: number,
    hl: HighlightedCode | null
  ): Array<NumberedCodeLine> {
    const out: Array<NumberedCodeLine> = [];
    for (let i = 0; i < rawLines.length; i++) {
      const no = i + 1;
      const inRange = startLine > 0 && no >= startLine && no <= endLine;
      const toks: Array<HighlightToken> =
        hl !== null && i < hl.lines.length ? hl.lines[i] : [];
      const row: NumberedCodeLine = {
        lineNo: no,
        text: rawLines[i],
        highlighted: inRange,
        tokens: toks,
      };
      out.push(row);
    }
    return out;
  }

  private quoteFileInSession(): void {
    this.moreMenuOpen = false;
    const sid = this.resolvedSessionId();
    const detail = this.fileDetail;
    if (sid.length === 0 || detail === null) return;
    const lines = detail.text.replace(/\r\n/g, '\n').split('\n');
    const sLine = this.route.line > 0 ? this.route.line : 1;
    const eLine =
      this.route.line > 0
        ? Math.min(lines.length, Math.max(this.route.line, this.route.endLine))
        : Math.min(lines.length, 24);
    const snippet = lines.slice(Math.max(0, sLine - 1), Math.max(sLine, eLine)).join('\n');
    const label =
      this.route.line > 0 ? `${detail.path}:${sLine}-${eLine}` : detail.path;
    const quote: MessageQuoteDto = {
      itemId: '',
      own: false,
      text: `${label}\n${snippet}`,
      partial: true,
      note: '',
      mark: false,
    };
    const existing = AppStore.instance.getComposerDraft(sid);
    const nextQuotes = existing.quotes.slice();
    nextQuotes.push(quote);
    const updated: ComposerDraftDto = {
      text: existing.text,
      planMode: existing.planMode,
      quotes: nextQuotes,
      attachments: existing.attachments,
    };
    AppStore.instance.saveComposerDraft(sid, updated);
    triggerLightHaptic();
    AppStore.instance.popRoute();
  }

  private copyFullFilePath(): void {
    this.moreMenuOpen = false;
    const full =
      this.fileDetail !== null && this.fileDetail.folder.length > 0
        ? `${this.fileDetail.folder}/${this.fileDetail.path}`
        : this.resolvedPath();
    copyTextToClipboard(full);
    triggerLightHaptic();
    AppStore.instance.showToast(L('Copied'));
  }

  private openReferencedFile(targetPath: string, ln: number | null, endLn?: number | null): void {
    const r = createRouteEntry('SessionFile', targetPath, this.resolvedMachineId());
    r.sessionId = this.resolvedSessionId();
    r.turnId = this.activeTurnId;
    r.path = targetPath;
    r.line = ln ?? 0;
    r.endLine = endLn ?? (ln ?? 0);
    AppStore.instance.pushRoute(r);
  }

  private async exportWholeFile(): Promise<void> {
    this.moreMenuOpen = false;
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.exporting) return;
    this.exporting = true;
    try {
      const path = this.resolvedPath();
      const bytes = await eng.readWholeSessionFileBytes(
        this.resolvedMachineId(),
        this.resolvedSessionId(),
        this.activeTurnId,
        path
      );
      await AppStore.instance.saveBytesWithDocumentPicker(fileBaseNameOf(path), bytes);
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.exporting = false;
    }
  }

  build() {
    Stack() {
      Column() {
        // Clean Top Navigation Bar (Back + File Icon + Stem/Ext Title + Dir + Preview/Source Toggle + More Menu)
        Row({ space: 10 }) {
          Row() {
            HermeshSymbol({
              name: 'chevron.left',
              sizeVp: 18,
              color: this.palette.ink,
              strokeWidth: 2.1,
            })
          }
          .width(40)
          .height(40)
          .borderRadius(20)
          .justifyContent(FlexAlign.Center)
          .backgroundColor(this.palette.surface)
          .border({ width: 0.5, color: this.palette.border })
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.popRoute();
          })

          Row({ space: 8 }) {
            SessionFileIconView({
              name: fileBaseNameOf(this.resolvedPath()),
              isDir: false,
              sizeVp: 18,
              isDark: this.palette.isDark,
            })

            Column({ space: 1.5 }) {
              Text() {
                Span(fileNameStemPart(this.resolvedPath()))
                  .fontColor(this.palette.ink)
                  .fontWeight(FontWeight.Bold)
                if (fileNameExtPart(this.resolvedPath()).length > 0) {
                  Span(fileNameExtPart(this.resolvedPath()))
                    .fontColor(this.palette.inkTertiary)
                    .fontWeight(FontWeight.Medium)
                }
              }
              .fontSize(15)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })

              if (fileDirOf(this.resolvedPath()).length > 0) {
                Text(fileDirOf(this.resolvedPath()))
                  .fontFamily('monospace')
                  .fontSize(11)
                  .fontColor(this.palette.inkSecondary)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)
          }
          .layoutWeight(1)
          .alignItems(VerticalAlign.Center)

          if (this.hasRichPreview() && this.route.line <= 0) {
            Row({ space: 5 }) {
              HermeshSymbol({
                name: this.showRawSource ? 'eye' : 'code',
                sizeVp: 13.5,
                color: this.palette.ink,
                strokeWidth: 1.9,
              })
              Text(this.showRawSource ? L('Preview') : L('Source'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
            }
            .height(34)
            .padding({ left: 11, right: 11 })
            .alignItems(VerticalAlign.Center)
            .backgroundColor(this.palette.surface)
            .borderRadius(17)
            .border({ width: 0.5, color: this.palette.border })
            .onClick(() => {
              triggerLightHaptic();
              this.showRawSource = !this.showRawSource;
            })
          }

          Row() {
            HermeshSymbol({
              name: 'ellipsis',
              sizeVp: 18,
              color: this.palette.ink,
              strokeWidth: 2.0,
            })
          }
          .width(40)
          .height(40)
          .borderRadius(20)
          .justifyContent(FlexAlign.Center)
          .backgroundColor(this.palette.surface)
          .border({ width: 0.5, color: this.palette.border })
          .onClick(() => {
            triggerLightHaptic();
            this.moreMenuOpen = !this.moreMenuOpen;
          })
        }
        .width('100%')
        .padding({ left: 14, right: 14, top: 8, bottom: 8 })
        .backgroundColor(this.palette.bg)

        // Body
        if (this.loading) {
          Column() {
            MovingMarkView({
              sizeVp: 26,
              motion: 'pulse',
              isDark: this.palette.isDark,
            })
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
        } else if (this.errorText.length > 0 || this.fileDetail === null) {
          Column({ space: 12 }) {
            Row() {
              SessionFileIconView({
                name: fileBaseNameOf(this.resolvedPath()),
                isDir: false,
                sizeVp: 26,
                isDark: this.palette.isDark,
              })
            }
            .width(52)
            .height(52)
            .borderRadius(14)
            .justifyContent(FlexAlign.Center)
            .backgroundColor(this.palette.surfaceElevated)

            Text() {
              Span(fileNameStemPart(this.resolvedPath()))
                .fontColor(this.palette.ink)
                .fontWeight(FontWeight.Bold)
              if (fileNameExtPart(this.resolvedPath()).length > 0) {
                Span(fileNameExtPart(this.resolvedPath()))
                  .fontColor(this.palette.inkTertiary)
                  .fontWeight(FontWeight.Medium)
              }
            }
            .fontSize(15)

            Text(this.errorText.length > 0 ? this.errorText : L('File not found'))
              .fontSize(13)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)
          }
          .width('100%')
          .layoutWeight(1)
          .padding(24)
          .justifyContent(FlexAlign.Center)
        } else {
          this.renderFileContentBody()
          this.renderVersionBar()
        }
      }
      .width('100%')
      .height('100%')
      .backgroundColor(this.palette.bg)

      if (this.moreMenuOpen) {
        Stack({ alignContent: Alignment.TopEnd }) {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('rgba(0,0,0,0.02)')
            .onClick(() => {
              this.moreMenuOpen = false;
            })

          Column() {
            if (this.fileDetail !== null && this.fileDetail.kind === 'text') {
              Row({ space: 10 }) {
                HermeshSymbol({
                  name: 'arrowshape.turn.up.left',
                  sizeVp: 17,
                  color: this.palette.ink,
                  strokeWidth: 1.85,
                })
                Text(L('Quote in chat'))
                  .fontSize(14.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
                  .layoutWeight(1)
              }
              .width('100%')
              .padding({ left: 14, right: 14, top: 11, bottom: 11 })
              .alignItems(VerticalAlign.Center)
              .onClick(() => {
                this.quoteFileInSession();
              })

              Divider().color(this.palette.borderSubtle).strokeWidth(0.5)
            }

            Row({ space: 10 }) {
              HermeshSymbol({
                name: 'doc.on.doc',
                sizeVp: 17,
                color: this.palette.ink,
                strokeWidth: 1.85,
              })
              Text(L('Copy Path'))
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
                .layoutWeight(1)
            }
            .width('100%')
            .padding({ left: 14, right: 14, top: 11, bottom: 11 })
            .alignItems(VerticalAlign.Center)
            .onClick(() => {
              this.copyFullFilePath();
            })

            Divider().color(this.palette.borderSubtle).strokeWidth(0.5)

            Row({ space: 10 }) {
              HermeshSymbol({
                name: 'square.and.arrow.up',
                sizeVp: 17,
                color: this.palette.ink,
                strokeWidth: 1.85,
              })
              Text(L('Share…'))
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
                .layoutWeight(1)
            }
            .width('100%')
            .padding({ left: 14, right: 14, top: 11, bottom: 11 })
            .alignItems(VerticalAlign.Center)
            .onClick(() => {
              this.exportWholeFile();
            })
          }
          .width(226)
          .margin({ top: 54, right: 14 })
          .backgroundColor(this.palette.surface)
          .borderRadius(16)
          .border({ width: 0.5, color: this.palette.border })
          .shadow({
            radius: 26,
            color: this.palette.isDark ? '#54000000' : '#24000000',
            offsetX: 0,
            offsetY: 10,
          })
        }
        .width('100%')
        .height('100%')
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderFileContentBody() {
    if (this.fileDetail !== null) {
      if (this.imagePixelMap !== null) {
        Column({ space: 10 }) {
          Scroll() {
            Image(this.imagePixelMap)
              .width(`${Math.round(this.zoomScale * 100)}%`)
              .objectFit(ImageFit.Contain)
              .gesture(
                PinchGesture().onActionUpdate((event: GestureEvent) => {
                  this.zoomScale = Math.min(4.0, Math.max(0.5, event.scale));
                })
              )
          }
          .scrollable(ScrollDirection.Free)
          .layoutWeight(1)
          .width('100%')

          Row({ space: 12 }) {
            Row() {
              HermeshSymbol({
                name: 'minus',
                sizeVp: 14,
                color: this.palette.ink,
                strokeWidth: 2.1,
              })
            }
            .width(32)
            .height(32)
            .borderRadius(16)
            .justifyContent(FlexAlign.Center)
            .backgroundColor(this.palette.surface)
            .border({ width: 0.5, color: this.palette.border })
            .onClick(() => {
              this.zoomScale = Math.max(0.5, this.zoomScale - 0.25);
            })

            Text(`${Math.round(this.zoomScale * 100)}%`)
              .fontFamily('monospace')
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .onClick(() => {
                this.zoomScale = 1.0;
              })

            Row() {
              HermeshSymbol({
                name: 'plus',
                sizeVp: 14,
                color: this.palette.ink,
                strokeWidth: 2.1,
              })
            }
            .width(32)
            .height(32)
            .borderRadius(16)
            .justifyContent(FlexAlign.Center)
            .backgroundColor(this.palette.surface)
            .border({ width: 0.5, color: this.palette.border })
            .onClick(() => {
              this.zoomScale = Math.min(4.0, this.zoomScale + 0.25);
            })
          }
          .alignItems(VerticalAlign.Center)
          .padding({ bottom: 12 })
        }
        .width('100%')
        .layoutWeight(1)
      } else if (this.fileDetail.viewKind === 'markdown' && !this.showRawSource && this.route.line <= 0) {
        Scroll() {
          Column() {
            MarkdownView({
              markdown: this.fileDetail.text,
              streaming: false,
              palette: this.palette,
              onOpenFileRef: (targetPath: string, ln: number | null, endLn?: number | null) => {
                this.openReferencedFile(targetPath, ln, endLn);
              },
            })
          }
          .width('100%')
          .padding({ left: 18, right: 18, top: 14, bottom: 24 })
        }
        .align(Alignment.Top)
        .width('100%')
        .layoutWeight(1)
      } else if (
        this.fileDetail.kind === 'text' &&
        (isHtmlPathOrMime(this.fileDetail.path, '') || isSvgPathOrMime(this.fileDetail.path, '')) &&
        !this.showRawSource &&
        this.route.line <= 0
      ) {
        // Sandboxed live Web preview for HTML / SVG files (zero external network access)
        Web({ src: 'https://sandbox.invalid/preview', controller: this.webPreviewCtrl })
          .javaScriptAccess(!isSvgPathOrMime(this.fileDetail.path, ''))
          .fileAccess(false)
          .domStorageAccess(false)
          .onInterceptRequest((event: OnInterceptRequestEvent | undefined) => {
            return buildSandboxedWebIntercept(
              event,
              this.fileDetail?.text ?? '',
              isSvgPathOrMime(this.fileDetail?.path ?? '', '')
            );
          })
          .width('100%')
          .layoutWeight(1)
      } else if (
        this.fileDetail.kind === 'binary' ||
        this.fileDetail.kind === 'too_large' ||
        this.fileDetail.kind === 'image'
      ) {
        Column({ space: 12 }) {
          Row() {
            SessionFileIconView({
              name: fileBaseNameOf(this.fileDetail.path),
              isDir: false,
              sizeVp: 28,
              isDark: this.palette.isDark,
            })
          }
          .width(56)
          .height(56)
          .borderRadius(16)
          .justifyContent(FlexAlign.Center)
          .backgroundColor(this.palette.surface)
          .border({ width: 0.5, color: this.palette.border })

          Text() {
            Span(fileNameStemPart(this.fileDetail.path))
              .fontColor(this.palette.ink)
              .fontWeight(FontWeight.Bold)
            if (fileNameExtPart(this.fileDetail.path).length > 0) {
              Span(fileNameExtPart(this.fileDetail.path))
                .fontColor(this.palette.inkTertiary)
                .fontWeight(FontWeight.Medium)
            }
          }
          .fontSize(15.5)

          Text(
            this.fileDetail.kind === 'too_large'
              ? L('This file is %@, too large to show here', formatByteCount(this.fileDetail.sizeBytes))
              : L('This file isn’t text, so it isn’t shown here')
          )
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)

          Text(formatByteCount(this.fileDetail.sizeBytes))
            .fontFamily('monospace')
            .fontSize(12)
            .fontColor(this.palette.inkTertiary)

          Row({ space: 7 }) {
            HermeshSymbol({
              name: 'square.and.arrow.up',
              sizeVp: 15,
              color: '#FFFFFF',
              strokeWidth: 2.0,
            })
            Text(this.exporting ? L('Reading the session…') : L('Share…'))
              .fontSize(14)
              .fontWeight(FontWeight.Medium)
              .fontColor('#FFFFFF')
          }
          .height(40)
          .padding({ left: 18, right: 18 })
          .alignItems(VerticalAlign.Center)
          .backgroundColor(this.palette.brandAccent)
          .borderRadius(20)
          .opacity(this.exporting ? 0.65 : 1.0)
          .onClick(() => {
            if (!this.exporting) {
              this.exportWholeFile();
            }
          })
        }
        .width('100%')
        .layoutWeight(1)
        .padding(24)
        .justifyContent(FlexAlign.Center)
      } else {
        // Line-numbered monospace code/text with 2.5vp amber highlight bar & 0.5vp gutter separator
        Scroll() {
          List({ space: 0, scroller: this.codeScroller }) {
            ForEach(
              this.codeLines,
              (ln: NumberedCodeLine) => {
                ListItem() {
                  Row({ space: 0 }) {
                    Column()
                      .width(2.5)
                      .alignSelf(ItemAlign.Stretch)
                      .backgroundColor(
                        ln.highlighted
                          ? this.palette.isDark
                            ? '#FBBF24'
                            : '#E8A000'
                          : Color.Transparent
                      )

                    Text(`${ln.lineNo}`)
                      .width(46)
                      .padding({ right: 8, top: 1.5, bottom: 1.5 })
                      .textAlign(TextAlign.End)
                      .fontFamily('monospace')
                      .fontSize(12)
                      .lineHeight(19)
                      .fontColor(ln.highlighted ? this.palette.warning : this.palette.inkTertiary)

                    Column()
                      .width(0.5)
                      .alignSelf(ItemAlign.Stretch)
                      .backgroundColor(this.palette.borderSubtle)

                    if (ln.tokens.length > 0) {
                      Text() {
                        ForEach(
                          ln.tokens,
                          (tok: HighlightToken, tIdx: number) => {
                            Span(tok.text).fontColor(tok.color)
                          },
                          (_tok: HighlightToken, tIdx: number) => `ft-${ln.lineNo}-${tIdx}`
                        )
                      }
                      .padding({ left: 11, right: 16, top: 1.5, bottom: 1.5 })
                      .fontFamily('monospace')
                      .fontSize(12.5)
                      .lineHeight(19)
                      .copyOption(CopyOptions.LocalDevice)
                    } else {
                      Text(ln.text.length > 0 ? ln.text : ' ')
                        .padding({ left: 11, right: 16, top: 1.5, bottom: 1.5 })
                        .fontFamily('monospace')
                        .fontSize(12.5)
                        .lineHeight(19)
                        .fontColor(this.palette.ink)
                        .copyOption(CopyOptions.LocalDevice)
                    }
                  }
                  .constraintSize({ minWidth: '100%' })
                  .backgroundColor(ln.highlighted ? this.palette.warningSoft : Color.Transparent)
                }
              },
              (ln: NumberedCodeLine) => `cl-${ln.lineNo}-${ln.highlighted}-${ln.tokens.length}`
            )
          }
          .height('100%')
          .padding({ top: 8, bottom: 8 })
          .backgroundColor(this.palette.surfaceCode)
        }
        .scrollable(ScrollDirection.Horizontal)
        .align(Alignment.TopStart)
        .width('100%')
        .layoutWeight(1)
      }
    }
  }

  @Builder
  renderVersionBar() {
    if (this.fileDetail !== null) {
      if (this.activeTurnId.length > 0 && this.fileDetail.turn > 0 && this.fileDetail.nowState === 'changed') {
        Row({ space: 10 }) {
          Text(L('This is the file as turn %u left it; it has changed since', this.fileDetail.turn))
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .layoutWeight(1)
          Text(L('Show Current Version'))
            .fontSize(12)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .padding({ left: 10, right: 10, top: 6, bottom: 6 })
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(12)
            .onClick(() => {
              triggerLightHaptic();
              this.activeTurnId = '';
              this.loadFile('');
            })
        }
        .width('100%')
        .padding({ left: 14, right: 14, top: 10, bottom: 10 })
        .backgroundColor(this.palette.surface)
        .border({ width: { top: 0.5 }, color: this.palette.border })
      } else if (this.activeTurnId.length > 0 && this.fileDetail.turn > 0 && this.fileDetail.nowState === 'gone') {
        Row() {
          Text(L('This is the file as turn %u left it; it has since been deleted', this.fileDetail.turn))
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
        }
        .width('100%')
        .padding({ left: 14, right: 14, top: 10, bottom: 10 })
        .backgroundColor(this.palette.surface)
        .border({ width: { top: 0.5 }, color: this.palette.border })
      } else if (this.activeTurnId.length > 0 && this.fileDetail.turn > 0 && this.fileDetail.nowState === 'unknown') {
        Row() {
          Text(L('The workspace was released; this is the file as turn %u left it', this.fileDetail.turn))
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
        }
        .width('100%')
        .padding({ left: 14, right: 14, top: 10, bottom: 10 })
        .backgroundColor(this.palette.surface)
        .border({ width: { top: 0.5 }, color: this.palette.border })
      } else if (this.activeTurnId.length === 0 && this.route.turnId.length > 0) {
        Row({ space: 10 }) {
          Text(L('This is the current version'))
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .layoutWeight(1)
          Text(L('Show Version at Reply'))
            .fontSize(12)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .padding({ left: 10, right: 10, top: 6, bottom: 6 })
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(12)
            .onClick(() => {
              triggerLightHaptic();
              this.activeTurnId = this.route.turnId;
              this.loadFile(this.route.turnId);
            })
        }
        .width('100%')
        .padding({ left: 14, right: 14, top: 10, bottom: 10 })
        .backgroundColor(this.palette.surface)
        .border({ width: { top: 0.5 }, color: this.palette.border })
      }
    }
  }
}

// ============================================================================
// 3. SessionFolderRouteView
// ============================================================================

@Component
export struct SessionFolderRouteView {
  @Prop route: AppRouteEntry = createRouteEntry('SessionFolder');
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State currentDir: string = '';
  @State folderView: SessionFolderViewDto | null = null;
  @State loading: boolean = true;
  @State errorText: string = '';
  @State filterQuery: string = '';

  aboutToAppear(): void {
    this.currentDir = this.route.path.length > 0 ? this.route.path : this.route.extra;
    this.loadDirectory(this.currentDir);
  }

  private resolvedSessionId(): string {
    return this.route.sessionId.length > 0 ? this.route.sessionId : AppStore.instance.selectedSessionId;
  }

  private resolvedMachineId(): string {
    return resolveSessionMachineId(this.route.machineId, this.resolvedSessionId());
  }

  private workspaceRootLabel(): string {
    if (this.folderView !== null && this.folderView.folder.length > 0) {
      return fileBaseNameOf(this.folderView.folder);
    }
    const sid = this.resolvedSessionId();
    const sessions = AppStore.instance.world.sessions;
    for (let i = 0; i < sessions.length; i++) {
      if (sessions[i].sessionId === sid && sessions[i].projectId.length > 0) {
        return fileBaseNameOf(sessions[i].projectId);
      }
    }
    return L('Project Files');
  }

  private async loadDirectory(dir: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const sid = this.resolvedSessionId();
    const mid = this.resolvedMachineId();
    if (eng === null || sid.length === 0) {
      this.loading = false;
      return;
    }
    this.currentDir = dir;
    this.loading = true;
    this.errorText = '';
    try {
      this.folderView = await eng.listSessionDirectory(
        mid,
        sid,
        dir,
        this.route.turnId.length > 0 ? this.route.turnId : undefined
      );
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.loading = false;
    }
  }

  private normalizedEntries(): Array<SessionFolderEntryDto> {
    if (this.folderView === null) {
      return [];
    }
    const cleanDir = this.currentDir.replace(/^\/+|\/+$/g, '');
    const dirPrefix = cleanDir.length > 0 ? `${cleanDir}/` : '';
    const out: Array<SessionFolderEntryDto> = [];
    for (let i = 0; i < this.folderView.entries.length; i++) {
      const e = this.folderView.entries[i];
      let relName = e.name.replace(/^\/+|\/+$/g, '');
      if (dirPrefix.length > 0 && relName.startsWith(dirPrefix)) {
        relName = relName.slice(dirPrefix.length);
      }
      if (relName.length === 0) {
        continue;
      }
      const rawPath = e.path.replace(/^\/+|\/+$/g, '');
      const fullPath =
        rawPath.length > 0
          ? rawPath
          : dirPrefix.length > 0
            ? `${dirPrefix}${relName}`
            : relName;
      const item: SessionFolderEntryDto = {
        name: relName,
        path: fullPath,
        isDir: e.isDir,
        isLink: e.isLink,
        isCopy: e.isCopy,
        sizeBytes: e.sizeBytes,
      };
      out.push(item);
    }
    return out;
  }

  private immediateEntries(): Array<SessionFolderEntryDto> {
    const norm = this.normalizedEntries();
    const childDirs = new Set<string>();
    for (let i = 0; i < norm.length; i++) {
      const ne = norm[i];
      if (ne.isDir && !ne.name.includes('/')) {
        childDirs.add(ne.name);
      }
    }
    return norm.filter((ne: SessionFolderEntryDto) => {
      const slashIdx = ne.name.indexOf('/');
      if (slashIdx > 0) {
        const firstSeg = ne.name.slice(0, slashIdx);
        if (childDirs.has(firstSeg)) {
          return false;
        }
      }
      return true;
    });
  }

  private activeEntries(): Array<SessionFolderEntryDto> {
    const q = this.filterQuery.trim().toLowerCase();
    if (q.length === 0) {
      return this.immediateEntries();
    }
    return this.normalizedEntries().filter((e: SessionFolderEntryDto) =>
      e.name.toLowerCase().includes(q)
    );
  }

  private shouldShowFilterBar(): boolean {
    return this.immediateEntries().length >= 5 || this.filterQuery.length > 0;
  }

  private filteredDirs(): Array<SessionFolderEntryDto> {
    return this.activeEntries().filter((e: SessionFolderEntryDto) => e.isDir);
  }

  private filteredFiles(): Array<SessionFolderEntryDto> {
    return this.activeEntries().filter((e: SessionFolderEntryDto) => !e.isDir);
  }

  private entryStemText(name: string): string {
    const slash = name.lastIndexOf('/');
    const prefix = slash >= 0 ? name.slice(0, slash + 1) : '';
    return `${prefix}${fileNameStemPart(name)}`;
  }

  private folderCountsSummary(): string {
    const dCount = this.filteredDirs().length;
    const fCount = this.filteredFiles().length;
    if (dCount > 0 && fCount > 0) {
      return `${dCount} ${L('Folders')} · ${fCount} ${L('Files')}`;
    }
    if (dCount > 0) {
      return `${dCount} ${L('Folders')}`;
    }
    return `${fCount} ${L('Files')}`;
  }

  private dirSegments(): Array<string> {
    if (this.currentDir.length === 0) return [];
    return this.currentDir.split('/').filter((s: string) => s.length > 0);
  }

  private jumpToBreadcrumbIndex(idx: number): void {
    const target = this.dirSegments().slice(0, idx + 1).join('/');
    if (target !== this.currentDir) {
      this.loadDirectory(target);
    }
  }

  private openFolderEntry(entry: SessionFolderEntryDto): void {
    triggerLightHaptic();
    const nextPath =
      entry.path.length > 0
        ? entry.path
        : this.currentDir.length > 0
          ? `${this.currentDir}/${entry.name}`
          : entry.name;
    this.loadDirectory(nextPath);
  }

  private openFileEntry(entry: SessionFolderEntryDto): void {
    triggerLightHaptic();
    const filePath =
      entry.path.length > 0
        ? entry.path
        : this.currentDir.length > 0
          ? `${this.currentDir}/${entry.name}`
          : entry.name;
    const r = createRouteEntry('SessionFile', filePath, this.resolvedMachineId());
    r.sessionId = this.resolvedSessionId();
    r.turnId = this.route.turnId;
    r.path = filePath;
    AppStore.instance.pushRoute(r);
  }

  private handleBack(): void {
    const initialDir = this.route.path.length > 0 ? this.route.path : this.route.extra;
    if (this.currentDir !== initialDir && this.currentDir.length > 0) {
      const parent = fileDirOf(this.currentDir);
      this.loadDirectory(parent);
      return;
    }
    AppStore.instance.popRoute();
  }

  build() {
    Column() {
      // Top Bar
      Row({ space: 10 }) {
        Row() {
          HermeshSymbol({
            name: 'chevron.left',
            sizeVp: 18,
            color: this.palette.ink,
            strokeWidth: 2.1,
          })
        }
        .width(40)
        .height(40)
        .borderRadius(20)
        .justifyContent(FlexAlign.Center)
        .backgroundColor(this.palette.surface)
        .border({ width: 0.5, color: this.palette.border })
        .onClick(() => {
          triggerLightHaptic();
          this.handleBack();
        })

        Row({ space: 8 }) {
          HermeshSymbol({
            name: 'folder',
            sizeVp: 18,
            color: this.palette.brandAccent,
            strokeWidth: 1.9,
          })

          Column({ space: 1.5 }) {
            Text(this.currentDir.length === 0 ? this.workspaceRootLabel() : fileBaseNameOf(this.currentDir))
              .fontSize(15.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            if (!this.loading && this.folderView !== null) {
              Text(this.folderCountsSummary())
                .fontSize(11)
                .fontColor(this.palette.inkSecondary)
            }
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)
        }
        .layoutWeight(1)
        .alignItems(VerticalAlign.Center)
      }
      .width('100%')
      .padding({ left: 14, right: 14, top: 8, bottom: 8 })
      .backgroundColor(this.palette.bg)

      // Breadcrumb + Conditional Filter (>= 5 immediate entries or active query) + folderGone banner
      Column({ space: 8 }) {
        Row({ space: 8 }) {
          Scroll() {
            Row({ space: 4 }) {
              Text(this.workspaceRootLabel())
                .fontFamily('monospace')
                .fontSize(12)
                .fontWeight(this.currentDir.length === 0 ? FontWeight.Bold : FontWeight.Regular)
                .fontColor(this.currentDir.length === 0 ? this.palette.ink : this.palette.inkSecondary)
                .onClick(() => {
                  if (this.currentDir.length > 0) {
                    this.loadDirectory('');
                  }
                })

              ForEach(
                this.dirSegments(),
                (seg: string, idx: number) => {
                  Row({ space: 4 }) {
                    Text('/')
                      .fontFamily('monospace')
                      .fontSize(12)
                      .fontColor(this.palette.inkTertiary)
                    Text(seg)
                      .fontFamily('monospace')
                      .fontSize(12)
                      .fontWeight(idx === this.dirSegments().length - 1 ? FontWeight.Bold : FontWeight.Regular)
                      .fontColor(idx === this.dirSegments().length - 1 ? this.palette.ink : this.palette.inkSecondary)
                      .onClick(() => {
                        this.jumpToBreadcrumbIndex(idx);
                      })
                  }
                },
                (seg: string, idx: number) => `crumb-${idx}-${seg}`
              )
            }
          }
          .scrollable(ScrollDirection.Horizontal)
          .align(Alignment.TopStart)
          .scrollBar(BarState.Off)
          .layoutWeight(1)
        }
        .width('100%')
        .padding({ left: 4, right: 4 })

        if (this.shouldShowFilterBar()) {
          Row({ space: 8 }) {
            HermeshSymbol({
              name: 'magnifyingglass',
              sizeVp: 15,
              color: this.palette.inkTertiary,
              strokeWidth: 1.9,
            })

            TextInput({ text: this.filterQuery, placeholder: L('Filter files') })
              .layoutWeight(1)
              .height(36)
              .padding({ left: 0, right: 0 })
              .fontSize(14)
              .placeholderFont({ size: 14 })
              .placeholderColor(this.palette.inkTertiary)
              .fontColor(this.palette.ink)
              .backgroundColor(Color.Transparent)
              .onChange((v: string) => {
                this.filterQuery = v;
              })

            if (this.filterQuery.length > 0) {
              Row() {
                HermeshSymbol({
                  name: 'xmark.circle.fill',
                  sizeVp: 16,
                  color: this.palette.inkTertiary,
                })
              }
              .width(30)
              .height(30)
              .justifyContent(FlexAlign.Center)
              .onClick(() => {
                triggerLightHaptic();
                this.filterQuery = '';
              })
            }
          }
          .width('100%')
          .padding({ left: 12, right: 6 })
          .alignItems(VerticalAlign.Center)
          .backgroundColor(this.palette.surface)
          .borderRadius(12)
          .border({ width: 0.5, color: this.palette.border })
        }

        if (this.folderView !== null && this.folderView.folderGone) {
          Text(L('The workspace was released; these are the files as turn %u left them', this.folderView.turn))
            .fontSize(12)
            .fontColor(this.palette.warning)
            .padding(10)
            .width('100%')
            .backgroundColor(this.palette.warningSoft)
            .borderRadius(10)
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 4, bottom: 6 })

      if (this.loading) {
        Column() {
          MovingMarkView({
            sizeVp: 26,
            motion: 'pulse',
            isDark: this.palette.isDark,
          })
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
      } else if (this.errorText.length > 0) {
        Column() {
          Text(this.errorText)
            .fontSize(13)
            .fontColor(this.palette.danger)
            .textAlign(TextAlign.Center)
        }
        .width('100%')
        .layoutWeight(1)
        .padding(24)
        .justifyContent(FlexAlign.Center)
      } else {
        Scroll() {
          Column({ space: 14 }) {
            if (this.filteredDirs().length === 0 && this.filteredFiles().length === 0) {
              Column() {
                Text(L('Nothing Found'))
                  .fontSize(13.5)
                  .fontColor(this.palette.inkSecondary)
              }
              .width('100%')
              .padding(20)
              .backgroundColor(this.palette.surface)
              .borderRadius(14)
              .border({ width: 0.5, color: this.palette.border })
            }

            if (this.filteredDirs().length > 0) {
              Column() {
                if (this.filteredFiles().length > 0) {
                  Row() {
                    Text(L('Folders'))
                      .fontSize(12)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.inkSecondary)
                    Blank()
                    Text(`${this.filteredDirs().length}`)
                      .fontFamily('monospace')
                      .fontSize(12)
                      .fontColor(this.palette.inkTertiary)
                  }
                  .width('100%')
                  .padding({ left: 6, right: 6, bottom: 6 })
                }

                Column() {
                  ForEach(
                    this.filteredDirs(),
                    (entry: SessionFolderEntryDto, idx: number) => {
                      Column() {
                        if (idx > 0) {
                          Divider()
                            .color(this.palette.borderSubtle)
                            .strokeWidth(0.5)
                            .margin({ left: 47 })
                        }
                        Row({ space: 11 }) {
                          Row() {
                            SessionFileIconView({
                              name: entry.name,
                              isDir: true,
                              sizeVp: 19,
                              isDark: this.palette.isDark,
                            })
                          }
                          .width(22)
                          .justifyContent(FlexAlign.Center)

                          Text(entry.name)
                            .fontSize(15)
                            .fontWeight(FontWeight.Medium)
                            .fontColor(this.palette.ink)
                            .maxLines(1)
                            .textOverflow({ overflow: TextOverflow.Ellipsis })
                            .layoutWeight(1)

                          HermeshSymbol({
                            name: 'chevron.right',
                            sizeVp: 13,
                            color: this.palette.inkTertiary,
                            strokeWidth: 2.0,
                          })
                        }
                        .width('100%')
                        .alignItems(VerticalAlign.Center)
                        .padding({ left: 14, right: 14, top: 11.5, bottom: 11.5 })
                        .onClick(() => {
                          this.openFolderEntry(entry);
                        })
                      }
                    },
                    (entry: SessionFolderEntryDto) => `dir-${entry.path}-${entry.name}`
                  )
                }
                .width('100%')
                .backgroundColor(this.palette.surface)
                .borderRadius(14)
                .border({ width: 0.5, color: this.palette.border })
              }
              .width('100%')
            }

            if (this.filteredFiles().length > 0) {
              Column() {
                if (this.filteredDirs().length > 0) {
                  Row() {
                    Text(L('Files'))
                      .fontSize(12)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.inkSecondary)
                    Blank()
                    Text(`${this.filteredFiles().length}`)
                      .fontFamily('monospace')
                      .fontSize(12)
                      .fontColor(this.palette.inkTertiary)
                  }
                  .width('100%')
                  .padding({ left: 6, right: 6, bottom: 6 })
                }

                Column() {
                  ForEach(
                    this.filteredFiles(),
                    (entry: SessionFolderEntryDto, idx: number) => {
                      Column() {
                        if (idx > 0) {
                          Divider()
                            .color(this.palette.borderSubtle)
                            .strokeWidth(0.5)
                            .margin({ left: 47 })
                        }
                        Row({ space: 11 }) {
                          Row() {
                            SessionFileIconView({
                              name: entry.name,
                              isDir: false,
                              sizeVp: 19,
                              isDark: this.palette.isDark,
                            })
                          }
                          .width(22)
                          .justifyContent(FlexAlign.Center)

                          Text() {
                            Span(this.entryStemText(entry.name))
                              .fontColor(this.palette.ink)
                            if (fileNameExtPart(entry.name).length > 0) {
                              Span(fileNameExtPart(entry.name))
                                .fontColor(this.palette.inkTertiary)
                            }
                          }
                          .fontSize(15)
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                          .layoutWeight(1)

                          Text(formatByteCount(entry.sizeBytes))
                            .fontFamily('monospace')
                            .fontSize(11.5)
                            .fontColor(this.palette.inkTertiary)
                        }
                        .width('100%')
                        .alignItems(VerticalAlign.Center)
                        .padding({ left: 14, right: 14, top: 11.5, bottom: 11.5 })
                        .onClick(() => {
                          this.openFileEntry(entry);
                        })
                      }
                    },
                    (entry: SessionFolderEntryDto) => `file-${entry.path}-${entry.name}`
                  )
                }
                .width('100%')
                .backgroundColor(this.palette.surface)
                .borderRadius(14)
                .border({ width: 0.5, color: this.palette.border })
              }
              .width('100%')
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
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }
}

// ============================================================================
// 4. SessionAttachmentRouteView
// ============================================================================

@Component
export struct SessionAttachmentRouteView {
  @Prop route: AppRouteEntry = createRouteEntry('SessionAttachment');
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State loading: boolean = true;
  @State errorText: string = '';
  @State rawBytes: Uint8Array | null = null;
  @State pixelMap: image.PixelMap | null = null;
  @State utf8Text: string | null = null;
  @State showRawSource: boolean = false;
  @State codeLines: Array<NumberedCodeLine> = [];
  @State zoomScale: number = 1.0;

  private readonly webPreviewCtrl: webview.WebviewController = new webview.WebviewController();

  aboutToAppear(): void {
    this.loadAttachment();
  }

  private resolvedSessionId(): string {
    return this.route.sessionId.length > 0 ? this.route.sessionId : AppStore.instance.selectedSessionId;
  }

  private resolvedMachineId(): string {
    return resolveSessionMachineId(this.route.machineId, this.resolvedSessionId());
  }

  private resolvedBlobSha(): string {
    return this.route.attachmentBlobSha256.length > 0 ? this.route.attachmentBlobSha256 : this.route.id;
  }

  private resolvedName(): string {
    return this.route.attachmentName.length > 0 ? this.route.attachmentName : fileBaseNameOf(this.route.path);
  }

  private hasRichAttachmentPreview(): boolean {
    if (this.utf8Text === null) {
      return false;
    }
    const name = this.resolvedName();
    return (
      isMarkdownPath(name) ||
      isHtmlPathOrMime(name, this.route.attachmentMimeType) ||
      isSvgPathOrMime(name, this.route.attachmentMimeType)
    );
  }

  private prepareHighlightedLines(rawText: string, fileName: string): void {
    const normalized = rawText.replace(/\r\n/g, '\n');
    const rawLines = normalized.split('\n');
    const lang = fileExtLang(fileName);
    const cached =
      normalized.length <= 48000
        ? RenderBridgeManager.instance.getCachedHighlight(lang, normalized, this.palette.isDark)
        : null;
    this.codeLines = this.buildNumberedLines(rawLines, cached);
    if (normalized.length <= 48000) {
      RenderBridgeManager.instance.requestShikiHighlight(
        lang,
        normalized,
        this.palette.isDark,
        (hl: HighlightedCode) => {
          this.codeLines = this.buildNumberedLines(rawLines, hl);
        }
      );
    }
  }

  private buildNumberedLines(rawLines: Array<string>, hl: HighlightedCode | null): Array<NumberedCodeLine> {
    const out: Array<NumberedCodeLine> = [];
    for (let i = 0; i < rawLines.length; i++) {
      const row: NumberedCodeLine = {
        lineNo: i + 1,
        text: rawLines[i],
        highlighted: false,
        tokens: hl !== null && i < hl.lines.length ? hl.lines[i] : [],
      };
      out.push(row);
    }
    return out;
  }

  private async loadAttachment(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const sha = this.resolvedBlobSha();
    if (eng === null || sha.length === 0) {
      this.loading = false;
      this.errorText = L('File not found');
      return;
    }
    this.loading = true;
    this.errorText = '';
    this.pixelMap = null;
    this.utf8Text = null;
    this.codeLines = [];
    try {
      const bytes = await eng.downloadBlobBytes(this.resolvedMachineId(), this.resolvedSessionId(), sha);
      this.rawBytes = bytes;
      if (isRasterImagePathOrMime(this.resolvedName(), this.route.attachmentMimeType)) {
        try {
          const ab = bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength);
          const src = image.createImageSource(ab);
          this.pixelMap = await src.createPixelMap();
        } catch {
          this.pixelMap = null;
        }
      }
      if (this.pixelMap === null) {
        const decoded = decodeUtf8Safe(bytes);
        this.utf8Text = decoded;
        if (decoded !== null) {
          this.prepareHighlightedLines(decoded, this.resolvedName());
        }
      }
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.loading = false;
    }
  }

  private async exportAttachment(): Promise<void> {
    if (this.rawBytes === null) return;
    triggerLightHaptic();
    const name = this.resolvedName().length > 0 ? this.resolvedName() : 'attachment';
    await AppStore.instance.saveBytesWithDocumentPicker(name, this.rawBytes);
  }

  build() {
    Column() {
      // Top Bar
      Row({ space: 10 }) {
        Row() {
          HermeshSymbol({
            name: 'chevron.left',
            sizeVp: 18,
            color: this.palette.ink,
            strokeWidth: 2.1,
          })
        }
        .width(40)
        .height(40)
        .borderRadius(20)
        .justifyContent(FlexAlign.Center)
        .backgroundColor(this.palette.surface)
        .border({ width: 0.5, color: this.palette.border })
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.popRoute();
        })

        Row({ space: 8 }) {
          SessionFileIconView({
            name: fileBaseNameOf(this.resolvedName()),
            isDir: false,
            sizeVp: 18,
            isDark: this.palette.isDark,
          })

          Column({ space: 1.5 }) {
            Text() {
              Span(fileNameStemPart(this.resolvedName()))
                .fontColor(this.palette.ink)
                .fontWeight(FontWeight.Bold)
              if (fileNameExtPart(this.resolvedName()).length > 0) {
                Span(fileNameExtPart(this.resolvedName()))
                  .fontColor(this.palette.inkTertiary)
                  .fontWeight(FontWeight.Medium)
              }
            }
            .fontSize(15)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })

            Text(
              L(
                'Attachment · %@',
                formatByteCount(
                  this.rawBytes !== null ? this.rawBytes.byteLength : this.route.attachmentSizeBytes
                )
              )
            )
              .fontSize(11)
              .fontColor(this.palette.inkSecondary)
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)
        }
        .layoutWeight(1)
        .alignItems(VerticalAlign.Center)

        if (this.hasRichAttachmentPreview()) {
          Row({ space: 5 }) {
            HermeshSymbol({
              name: this.showRawSource ? 'eye' : 'code',
              sizeVp: 13.5,
              color: this.palette.ink,
              strokeWidth: 1.9,
            })
            Text(this.showRawSource ? L('Preview') : L('Source'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
          }
          .height(34)
          .padding({ left: 11, right: 11 })
          .alignItems(VerticalAlign.Center)
          .backgroundColor(this.palette.surface)
          .borderRadius(17)
          .border({ width: 0.5, color: this.palette.border })
          .onClick(() => {
            triggerLightHaptic();
            this.showRawSource = !this.showRawSource;
          })
        }

        if (this.rawBytes !== null) {
          Row() {
            HermeshSymbol({
              name: 'square.and.arrow.up',
              sizeVp: 17,
              color: this.palette.ink,
              strokeWidth: 1.95,
            })
          }
          .width(40)
          .height(40)
          .borderRadius(20)
          .justifyContent(FlexAlign.Center)
          .backgroundColor(this.palette.surface)
          .border({ width: 0.5, color: this.palette.border })
          .onClick(() => {
            this.exportAttachment();
          })
        }
      }
      .width('100%')
      .padding({ left: 14, right: 14, top: 8, bottom: 8 })
      .backgroundColor(this.palette.bg)

      if (this.loading) {
        Column() {
          MovingMarkView({
            sizeVp: 26,
            motion: 'pulse',
            isDark: this.palette.isDark,
          })
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
      } else if (this.errorText.length > 0) {
        Column({ space: 12 }) {
          Row() {
            SessionFileIconView({
              name: fileBaseNameOf(this.resolvedName()),
              isDir: false,
              sizeVp: 26,
              isDark: this.palette.isDark,
            })
          }
          .width(52)
          .height(52)
          .borderRadius(14)
          .justifyContent(FlexAlign.Center)
          .backgroundColor(this.palette.surfaceElevated)

          Text() {
            Span(fileNameStemPart(this.resolvedName()))
              .fontColor(this.palette.ink)
              .fontWeight(FontWeight.Bold)
            if (fileNameExtPart(this.resolvedName()).length > 0) {
              Span(fileNameExtPart(this.resolvedName()))
                .fontColor(this.palette.inkTertiary)
                .fontWeight(FontWeight.Medium)
            }
          }
          .fontSize(15)

          Text(this.errorText)
            .fontSize(13)
            .fontColor(this.palette.danger)
            .textAlign(TextAlign.Center)
        }
        .width('100%')
        .layoutWeight(1)
        .padding(24)
        .justifyContent(FlexAlign.Center)
      } else if (this.pixelMap !== null) {
        Column({ space: 10 }) {
          Scroll() {
            Image(this.pixelMap)
              .width(`${Math.round(this.zoomScale * 100)}%`)
              .objectFit(ImageFit.Contain)
              .gesture(
                PinchGesture().onActionUpdate((event: GestureEvent) => {
                  this.zoomScale = Math.min(4.0, Math.max(0.5, event.scale));
                })
              )
          }
          .scrollable(ScrollDirection.Free)
          .layoutWeight(1)
          .width('100%')

          Row({ space: 12 }) {
            Row() {
              HermeshSymbol({
                name: 'minus',
                sizeVp: 14,
                color: this.palette.ink,
                strokeWidth: 2.1,
              })
            }
            .width(32)
            .height(32)
            .borderRadius(16)
            .justifyContent(FlexAlign.Center)
            .backgroundColor(this.palette.surface)
            .border({ width: 0.5, color: this.palette.border })
            .onClick(() => {
              this.zoomScale = Math.max(0.5, this.zoomScale - 0.25);
            })

            Text(`${Math.round(this.zoomScale * 100)}%`)
              .fontFamily('monospace')
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .onClick(() => {
                this.zoomScale = 1.0;
              })

            Row() {
              HermeshSymbol({
                name: 'plus',
                sizeVp: 14,
                color: this.palette.ink,
                strokeWidth: 2.1,
              })
            }
            .width(32)
            .height(32)
            .borderRadius(16)
            .justifyContent(FlexAlign.Center)
            .backgroundColor(this.palette.surface)
            .border({ width: 0.5, color: this.palette.border })
            .onClick(() => {
              this.zoomScale = Math.min(4.0, this.zoomScale + 0.25);
            })
          }
          .alignItems(VerticalAlign.Center)
          .padding({ bottom: 12 })
        }
        .width('100%')
        .layoutWeight(1)
      } else if (this.utf8Text !== null) {
        if (isMarkdownPath(this.resolvedName()) && !this.showRawSource) {
          Scroll() {
            Column() {
              MarkdownView({
                markdown: this.utf8Text,
                streaming: false,
                palette: this.palette,
              })
            }
            .width('100%')
            .padding({ left: 18, right: 18, top: 14, bottom: 24 })
          }
          .align(Alignment.Top)
          .width('100%')
          .layoutWeight(1)
        } else if (
          (isHtmlPathOrMime(this.resolvedName(), this.route.attachmentMimeType) ||
            isSvgPathOrMime(this.resolvedName(), this.route.attachmentMimeType)) &&
          !this.showRawSource
        ) {
          Web({ src: 'https://sandbox.invalid/preview', controller: this.webPreviewCtrl })
            .javaScriptAccess(!isSvgPathOrMime(this.resolvedName(), this.route.attachmentMimeType))
            .fileAccess(false)
            .domStorageAccess(false)
            .onInterceptRequest((event: OnInterceptRequestEvent | undefined) => {
              return buildSandboxedWebIntercept(
                event,
                this.utf8Text ?? '',
                isSvgPathOrMime(this.resolvedName(), this.route.attachmentMimeType)
              );
            })
            .width('100%')
            .layoutWeight(1)
        } else {
          // Shiki syntax-highlighted code lines with 0.5vp gutter separator & horizontal scrolling
          Scroll() {
            List({ space: 0 }) {
              ForEach(
                this.codeLines,
                (ln: NumberedCodeLine) => {
                  ListItem() {
                    Row({ space: 0 }) {
                      Text(`${ln.lineNo}`)
                        .width(46)
                        .padding({ right: 8, top: 1.5, bottom: 1.5 })
                        .textAlign(TextAlign.End)
                        .fontFamily('monospace')
                        .fontSize(12)
                        .lineHeight(19)
                        .fontColor(this.palette.inkTertiary)

                      Column()
                        .width(0.5)
                        .alignSelf(ItemAlign.Stretch)
                        .backgroundColor(this.palette.borderSubtle)

                      if (ln.tokens.length > 0) {
                        Text() {
                          ForEach(
                            ln.tokens,
                            (tok: HighlightToken, tIdx: number) => {
                              Span(tok.text).fontColor(tok.color)
                            },
                            (_tok: HighlightToken, tIdx: number) => `aft-${ln.lineNo}-${tIdx}`
                          )
                        }
                        .padding({ left: 11, right: 16, top: 1.5, bottom: 1.5 })
                        .fontFamily('monospace')
                        .fontSize(12.5)
                        .lineHeight(19)
                        .copyOption(CopyOptions.LocalDevice)
                      } else {
                        Text(ln.text.length > 0 ? ln.text : ' ')
                          .padding({ left: 11, right: 16, top: 1.5, bottom: 1.5 })
                          .fontFamily('monospace')
                          .fontSize(12.5)
                          .lineHeight(19)
                          .fontColor(this.palette.ink)
                          .copyOption(CopyOptions.LocalDevice)
                      }
                    }
                    .constraintSize({ minWidth: '100%' })
                  }
                },
                (ln: NumberedCodeLine) => `acl-${ln.lineNo}-${ln.tokens.length}`
              )
            }
            .height('100%')
            .padding({ top: 8, bottom: 8 })
            .backgroundColor(this.palette.surfaceCode)
          }
          .scrollable(ScrollDirection.Horizontal)
          .align(Alignment.TopStart)
          .width('100%')
          .layoutWeight(1)
        }
      } else {
        Column({ space: 12 }) {
          Row() {
            SessionFileIconView({
              name: fileBaseNameOf(this.resolvedName()),
              isDir: false,
              sizeVp: 28,
              isDark: this.palette.isDark,
            })
          }
          .width(56)
          .height(56)
          .borderRadius(16)
          .justifyContent(FlexAlign.Center)
          .backgroundColor(this.palette.surface)
          .border({ width: 0.5, color: this.palette.border })

          Text() {
            Span(fileNameStemPart(this.resolvedName()))
              .fontColor(this.palette.ink)
              .fontWeight(FontWeight.Bold)
            if (fileNameExtPart(this.resolvedName()).length > 0) {
              Span(fileNameExtPart(this.resolvedName()))
                .fontColor(this.palette.inkTertiary)
                .fontWeight(FontWeight.Medium)
            }
          }
          .fontSize(15.5)

          Text(L('This file isn’t text, so it isn’t shown here'))
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)

          Row({ space: 7 }) {
            HermeshSymbol({
              name: 'square.and.arrow.up',
              sizeVp: 15,
              color: '#FFFFFF',
              strokeWidth: 2.0,
            })
            Text(L('Share…'))
              .fontSize(14)
              .fontWeight(FontWeight.Medium)
              .fontColor('#FFFFFF')
          }
          .height(40)
          .padding({ left: 18, right: 18 })
          .alignItems(VerticalAlign.Center)
          .backgroundColor(this.palette.brandAccent)
          .borderRadius(20)
          .onClick(() => {
            this.exportAttachment();
          })
        }
        .width('100%')
        .layoutWeight(1)
        .padding(24)
        .justifyContent(FlexAlign.Center)
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }
}
