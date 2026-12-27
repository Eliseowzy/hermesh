// Onboarding & 6-Step Post-Setup Guide for Hermesh on HarmonyOS NEXT:
//   - OnboardingView: Forced dark Ink aesthetic (#09090B + soft radial aurora lights), Top bar with Hermesh mark + Try It,
//     ErasedNote banner (local vs remote + pending offline machines), animated HerStory agent team preview card,
//     fresh-device & signed-out resume CTAs, QR scan, Hosted OAuth PKCE -> Key step, Install & OwnServer
//     (join vs claim + HTTP warning), Join -> pollWaitJoin -> 2-digit Digits -> Joined -> Notifications steps.
//   - PostSetupGuideView: Multi-step post-setup walkthrough (computer -> mac / linux -> agents -> connect -> try)
//     persisted via AppStore.instance.setGuideState('on', step).

import { common, Want } from '@kit.AbilityKit';
import { notificationManager } from '@kit.NotificationKit';
import {
  AgentLogoView,
  copyTextToClipboard,
  DARK_PALETTE,
  EnvironmentBadgeView,
  HermeshMarkView,
  HermeshPalette,
  HermeshSymbol,
  HerSmallCatView,
  LIGHT_PALETTE,
  MovingMarkView,
  triggerLightHaptic,
  TrustedShieldGlyphView,
} from '../design/Theme';
import {
  AgentProviderDto,
  ClientGrantDto,
  codingAgentTitle,
  currentLanguage,
  formatDateOnly,
  isPlainHttpAddress,
  JoinPollResultDto,
  L,
  MachineDto,
  PairingDto,
  ParsedDeepLinkDto,
  parseRelayConnectAddress,
  RelayConnectAddressDto,
  SessionCardDto,
  SessionDetailDto,
  StreamHandle,
  WaitJoinResultDto,
  WorldSnapshotDto,
} from '../gen/hermesh_sdk';
import { AppRouteEntry, AppStore, createRouteEntry, createSheetEntry } from '../model/AppModel';
import { EnvironmentsGrantsRouteView } from './EnvironmentsGrantsAccountView';

// Forced Dark Obsidian Ink Palette Constants (matching iOS Ink.swift)
const INK_BG: string = '#09090B';
const INK_SURFACE: string = '#131316';
const INK_SURFACE_ELEVATED: string = '#1C1C21';
const INK_SHEET_BG: string = '#0E0E11';
const INK_HAIRLINE: string = '#18FFFFFF';
const INK_TEXT: string = '#F5F5F7';
const INK_TEXT_SECONDARY: string = '#A1A1AA';
const INK_TEXT_TERTIARY: string = '#71717A';
const INK_ACCENT: string = '#9DB0FF';
const INK_ACCENT_SOFT: string = '#295B79FF';
const INK_SOLID: string = '#3D5BFF';
const INK_GREEN: string = '#34D399';
const INK_ORANGE: string = '#FBBF24';
const INK_ORANGE_SOFT: string = '#24FBBF24';
const INK_RED: string = '#F87171';
const INK_CTA_BG: string = '#FFFFFF';
const INK_CTA_FG: string = '#0A0A0B';

const OFFICIAL_CENTER_URL: string = 'https://hermesh.io';
const DESKTOP_DOWNLOAD_URL: string = 'https://hermesh.io/download';
const MAC_DOWNLOAD_URL: string = 'https://hermesh.io/download/mac';
const LINUX_INSTALL_CMD: string =
  'curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh';
const DEVICE_LABEL: string = 'HUAWEI HarmonyOS';

const SUPPORTED_CODING_AGENT_IDS: Array<string> = [
  'claude',
  'codex',
  'antigravity',
  'cursor',
  'copilot',
  'opencode',
  'qwen',
  'qwenpaw',
  'goose',
  'omp',
  'auggie',
  'kimi',
  'kiro',
  'qoder',
  'qoder-cn',
  'deepseek',
  'codebuddy',
  'minimax',
  'grok',
];

interface HerStoryCardSpec {
  agentId: string;
  agentName: string;
  machine: string;
  titleKey: string;
  tools: Array<string>;
  files: number;
  insertions: number;
  deletions: number;
}

const HER_STORY_CARDS: Array<HerStoryCardSpec> = [
  {
    agentId: 'claude',
    agentName: 'Claude Code',
    machine: 'MacBook Pro',
    titleKey: 'Whisper transcription & local vector search',
    tools: ['Read', 'Edit', 'Write'],
    files: 9,
    insertions: 642,
    deletions: 18,
  },
  {
    agentId: 'antigravity',
    agentName: 'Antigravity',
    machine: 'Mac mini',
    titleKey: 'Frosted recorder UI & live waveform',
    tools: ['Write', 'Edit'],
    files: 6,
    insertions: 418,
    deletions: 12,
  },
  {
    agentId: 'codex',
    agentName: 'Codex',
    machine: 'Linux Server',
    titleKey: 'End-to-end tests & preview deployment',
    tools: ['Bash', 'pytest'],
    files: 4,
    insertions: 165,
    deletions: 0,
  },
];

interface PersonalAgentChipSpec {
  id: string;
  cliName: string;
  logoAgentId: string;
}

const PERSONAL_AGENT_CHIPS: Array<PersonalAgentChipSpec> = [
  { id: 'claude', cliName: 'Claude Code', logoAgentId: 'claude' },
  { id: 'grok', cliName: 'Grok Bot', logoAgentId: 'grokbot' },
  { id: 'muse', cliName: 'Muse', logoAgentId: 'muse' },
  { id: 'hermes', cliName: 'Hermes Agent', logoAgentId: '' },
];

interface InlineMarkdownSegment {
  kind: string; // 'plain' | 'bold' | 'code'
  text: string;
}

interface LockNoticeItemSpec {
  id: string;
  when: string;
  title: string;
  body: string;
  hasActions: boolean;
}

interface AuroraOrbSpec {
  offsetX: number;
  offsetY: number;
  radius: number;
  r: number;
  g: number;
  b: number;
  peakAlpha: number;
}

function extractHostLabel(rawUrl: string): string {
  const trimmed: string = rawUrl.trim();
  if (trimmed.length === 0) return 'hermesh.io';
  let rest: string = trimmed;
  const schemeIdx: number = rest.indexOf('://');
  if (schemeIdx >= 0) rest = rest.slice(schemeIdx + 3);
  const slashIdx: number = rest.indexOf('/');
  if (slashIdx >= 0) rest = rest.slice(0, slashIdx);
  return rest.length > 0 ? rest : trimmed;
}

function isLikelyIpHost(host: string): boolean {
  if (host.length === 0) return false;
  if (/^(\d{1,3}\.){3}\d{1,3}(:\d+)?$/.test(host)) return true;
  return host.startsWith('[') || host.indexOf(':') !== host.lastIndexOf(':');
}

function normalizeServerCenterInput(rawAddress: string): string {
  const trimmed: string = rawAddress.trim();
  if (trimmed.length === 0) return '';
  if (trimmed.indexOf('://') >= 0) return trimmed;
  const host: string = extractHostLabel(trimmed);
  return `${isLikelyIpHost(host) ? 'http://' : 'https://'}${trimmed}`;
}

function stripInlineMarkdown(rawText: string): string {
  return rawText.replace(/\*\*([^*]+)\*\*/g, '$1').replace(/`([^`]+)`/g, '$1');
}

function parseInlineMarkdownSegments(rawText: string): Array<InlineMarkdownSegment> {
  const out: Array<InlineMarkdownSegment> = [];
  let idx: number = 0;
  while (idx < rawText.length) {
    const boldPos: number = rawText.indexOf('**', idx);
    const codePos: number = rawText.indexOf('`', idx);
    let nextPos: number = -1;
    let marker: string = '';
    if (boldPos >= 0 && (codePos < 0 || boldPos < codePos)) {
      nextPos = boldPos;
      marker = '**';
    } else if (codePos >= 0) {
      nextPos = codePos;
      marker = '`';
    }
    if (nextPos < 0) {
      out.push({ kind: 'plain', text: rawText.slice(idx) });
      break;
    }
    if (nextPos > idx) {
      out.push({ kind: 'plain', text: rawText.slice(idx, nextPos) });
    }
    const closePos: number = rawText.indexOf(marker, nextPos + marker.length);
    if (closePos < 0) {
      out.push({ kind: 'plain', text: rawText.slice(nextPos) });
      break;
    }
    const inner: string = rawText.slice(nextPos + marker.length, closePos);
    if (inner.length > 0) {
      out.push({ kind: marker === '**' ? 'bold' : 'code', text: inner });
    }
    idx = closePos + marker.length;
  }
  return out;
}

function formatListItems(items: Array<string>): string {
  if (items.length === 0) return '';
  let acc: string = items[0];
  for (let i: number = 1; i < items.length; i++) {
    acc = L('%@, %@', acc, items[i]);
  }
  return acc;
}

function formatClockHoursMinutes(): string {
  const now: Date = new Date();
  const h: number = now.getHours();
  const m: number = now.getMinutes();
  return `${h < 10 ? `0${h}` : `${h}`}:${m < 10 ? `0${m}` : `${m}`}`;
}

function formatTodayLockDate(): string {
  return formatDateOnly(Math.floor(Date.now() / 1000));
}

function chunkAgentGridRows(items: Array<string>, cols: number): Array<Array<string>> {
  const rows: Array<Array<string>> = [];
  for (let i: number = 0; i < items.length; i += cols) {
    const row: Array<string> = [];
    for (let j: number = 0; j < cols; j++) {
      row.push(i + j < items.length ? items[i + j] : '');
    }
    rows.push(row);
  }
  return rows;
}

function formatStoryClock(ticks: number): string {
  const mins: number = Math.floor(ticks / 60);
  const secs: number = ticks % 60;
  return `${mins}:${secs < 10 ? `0${secs}` : `${secs}`}`;
}

function sleepMs(ms: number): Promise<void> {
  return new Promise<void>((resolve: () => void) => {
    setTimeout(() => {
      resolve();
    }, ms);
  });
}

async function shareTextOrUrl(text: string): Promise<void> {
  copyTextToClipboard(text);
  const ctx: common.UIAbilityContext | null = AppStore.instance.getAbilityContext();
  if (ctx !== null && text.length > 0) {
    try {
      const wantParams: Record<string, Object> = {};
      wantParams['android.intent.extra.TEXT'] = text;
      wantParams['ohos.extra.param.key.shareAbstract'] = text;
      wantParams['ability.picker.text'] = text;
      const want: Want = {
        action: 'ohos.want.action.sendData',
        type: 'text/plain',
        parameters: wantParams,
      };
      await ctx.startAbility(want);
      return;
    } catch {
      // Fallback to clipboard toast when system share target is unavailable
    }
  }
  AppStore.instance.showToast(L('Copied'));
}

// --- Soft Radial Aurora Background matching iOS InkBackground (Ink.swift) ---

@Component
struct InkAuroraBackgroundView {
  @Prop @Watch('redraw') spot: string = 'welcome';

  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private ready: boolean = false;
  private canvasW: number = 390;
  private canvasH: number = 844;

  redraw(): void {
    if (this.ready) {
      this.drawAurora();
    }
  }

  private orbsForSpot(): Array<AuroraOrbSpec> {
    if (this.spot === 'top') {
      return [
        { offsetX: -150, offsetY: -330, radius: 220, r: 8, g: 145, b: 178, peakAlpha: 0.17 },
        { offsetX: 160, offsetY: -300, radius: 220, r: 109, g: 60, b: 240, peakAlpha: 0.14 },
      ];
    }
    if (this.spot === 'join') {
      return [
        { offsetX: -145, offsetY: 270, radius: 235, r: 8, g: 145, b: 178, peakAlpha: 0.18 },
        { offsetX: 145, offsetY: 310, radius: 235, r: 109, g: 60, b: 240, peakAlpha: 0.16 },
      ];
    }
    if (this.spot === 'wait') {
      return [
        { offsetX: -70, offsetY: -140, radius: 200, r: 8, g: 145, b: 178, peakAlpha: 0.19 },
        { offsetX: 80, offsetY: -110, radius: 200, r: 109, g: 60, b: 240, peakAlpha: 0.19 },
      ];
    }
    if (this.spot === 'joined') {
      return [
        { offsetX: -80, offsetY: -40, radius: 275, r: 47, g: 107, b: 240, peakAlpha: 0.25 },
        { offsetX: 90, offsetY: -10, radius: 275, r: 109, g: 60, b: 240, peakAlpha: 0.24 },
      ];
    }
    if (this.spot === 'notify') {
      return [
        { offsetX: -150, offsetY: -330, radius: 220, r: 8, g: 145, b: 178, peakAlpha: 0.11 },
        { offsetX: 160, offsetY: -300, radius: 220, r: 109, g: 60, b: 240, peakAlpha: 0.1 },
      ];
    }
    // Default: 'welcome'
    return [
      { offsetX: -120, offsetY: -300, radius: 240, r: 8, g: 145, b: 178, peakAlpha: 0.22 },
      { offsetX: 140, offsetY: -235, radius: 240, r: 109, g: 60, b: 240, peakAlpha: 0.22 },
    ];
  }

  private drawAurora(): void {
    const w: number = Math.max(100, this.ctx.width > 0 ? this.ctx.width : this.canvasW);
    const h: number = Math.max(100, this.ctx.height > 0 ? this.ctx.height : this.canvasH);
    this.ctx.clearRect(0, 0, w, h);
    this.ctx.fillStyle = '#09090B';
    this.ctx.fillRect(0, 0, w, h);

    const cx: number = w * 0.5;
    const cy: number = h * 0.5;
    const orbs: Array<AuroraOrbSpec> = this.orbsForSpot();
    for (let i: number = 0; i < orbs.length; i++) {
      const orb: AuroraOrbSpec = orbs[i];
      const ox: number = cx + orb.offsetX;
      const oy: number = cy + orb.offsetY;
      const rad: number = orb.radius;
      const grad = this.ctx.createRadialGradient(ox, oy, 0, ox, oy, rad);
      const midAlpha: string = (orb.peakAlpha * 0.45).toFixed(3);
      grad.addColorStop(0.0, `rgba(${orb.r}, ${orb.g}, ${orb.b}, ${orb.peakAlpha.toFixed(3)})`);
      grad.addColorStop(0.45, `rgba(${orb.r}, ${orb.g}, ${orb.b}, ${midAlpha})`);
      grad.addColorStop(1.0, `rgba(${orb.r}, ${orb.g}, ${orb.b}, 0)`);
      this.ctx.fillStyle = grad;
      this.ctx.beginPath();
      this.ctx.arc(ox, oy, rad, 0, Math.PI * 2);
      this.ctx.fill();
    }
  }

  build() {
    Canvas(this.ctx)
      .width('100%')
      .height('100%')
      .hitTestBehavior(HitTestMode.None)
      .onReady(() => {
        if (this.ctx.width > 0) this.canvasW = this.ctx.width;
        if (this.ctx.height > 0) this.canvasH = this.ctx.height;
        this.ready = true;
        this.drawAurora();
      })
      .onAreaChange((_oldVal: Area, newVal: Area) => {
        const nw: number = Number(newVal.width);
        const nh: number = Number(newVal.height);
        if (nw > 0 && nh > 0) {
          this.canvasW = nw;
          this.canvasH = nh;
          this.redraw();
        }
      })
  }
}

// --- Lock Screen Preview Night-Blue Aurora Wallpaper (GuidePieces.swift Aurora) ---

@Component
struct LockScreenAuroraWallpaperView {
  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private ready: boolean = false;
  private canvasW: number = 340;
  private canvasH: number = 420;

  private drawWallpaper(): void {
    const w: number = Math.max(80, this.ctx.width > 0 ? this.ctx.width : this.canvasW);
    const h: number = Math.max(80, this.ctx.height > 0 ? this.ctx.height : this.canvasH);
    this.ctx.clearRect(0, 0, w, h);
    this.ctx.fillStyle = '#0A0F21';
    this.ctx.fillRect(0, 0, w, h);

    // Top-left bright teal glow
    const g1 = this.ctx.createRadialGradient(w * 0.15, h * 0.12, 0, w * 0.15, h * 0.12, 220);
    g1.addColorStop(0.0, 'rgba(33, 224, 201, 0.48)');
    g1.addColorStop(1.0, 'rgba(33, 224, 201, 0)');
    this.ctx.fillStyle = g1;
    this.ctx.fillRect(0, 0, w, h);

    // Upper-right violet glow
    const g2 = this.ctx.createRadialGradient(w * 0.92, h * 0.3, 0, w * 0.92, h * 0.3, 260);
    g2.addColorStop(0.0, 'rgba(122, 97, 255, 0.62)');
    g2.addColorStop(1.0, 'rgba(122, 97, 255, 0)');
    this.ctx.fillStyle = g2;
    this.ctx.fillRect(0, 0, w, h);

    // Bottom-center royal blue glow
    const g3 = this.ctx.createRadialGradient(w * 0.5, h, 0, w * 0.5, h, 320);
    g3.addColorStop(0.0, 'rgba(61, 122, 255, 0.68)');
    g3.addColorStop(1.0, 'rgba(61, 122, 255, 0)');
    this.ctx.fillStyle = g3;
    this.ctx.fillRect(0, 0, w, h);
  }

  build() {
    Canvas(this.ctx)
      .width('100%')
      .height('100%')
      .hitTestBehavior(HitTestMode.None)
      .onReady(() => {
        if (this.ctx.width > 0) this.canvasW = this.ctx.width;
        if (this.ctx.height > 0) this.canvasH = this.ctx.height;
        this.ready = true;
        this.drawWallpaper();
      })
      .onAreaChange((_oldVal: Area, newVal: Area) => {
        const nw: number = Number(newVal.width);
        const nh: number = Number(newVal.height);
        if (nw > 0 && nh > 0) {
          this.canvasW = nw;
          this.canvasH = nh;
          if (this.ready) this.drawWallpaper();
        }
      })
  }
}

// --- Reactive Ink Guide Info / Choice Row (@Component so @Props update reactively) ---

@Component
struct InkInfoRowView {
  @Prop symbolName: string = 'lock';
  @Prop title: string = '';
  @Prop detail: string = '';
  @Prop showChevron: boolean = false;

  build() {
    Row({ space: 12 }) {
      Row() {
        HermeshSymbol({
          name: this.symbolName,
          sizeVp: 16,
          color: INK_ACCENT,
        })
      }
      .width(32)
      .height(32)
      .borderRadius(9)
      .backgroundColor(INK_ACCENT_SOFT)
      .justifyContent(FlexAlign.Center)

      Column({ space: 2 }) {
        Text(this.title)
          .fontSize(15)
          .fontWeight(FontWeight.Medium)
          .fontColor(INK_TEXT)
        if (this.detail.length > 0) {
          Text(this.detail)
            .fontSize(13)
            .lineHeight(18)
            .fontColor(INK_TEXT_SECONDARY)
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      if (this.showChevron) {
        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 14,
          color: INK_TEXT_TERTIARY,
          strokeWidth: 2.0,
        })
      }
    }
    .width('100%')
    .padding({ left: 12, right: 16, top: 13, bottom: 13 })
  }
}

// --- Ink Join Relay Diagram Card matching iOS JoinDiagram (GuidePieces.swift) ---

@Component
struct InkJoinDiagramCardView {
  @Prop serverHost: string = 'hermesh.io';
  @Prop approverName: string = '';
  @Prop approved: boolean = false;

  build() {
    Column({ space: 10 }) {
      Stack({ alignContent: Alignment.Center }) {
        // Horizontal relay line connecting phone key node and approver device node
        Row()
          .width('66%')
          .height(1.8)
          .backgroundColor(this.approved ? '#9934D399' : '#999DB0FF')

        Row() {
          // Left node: This phone's Secure Enclave key
          Row() {
            HermeshSymbol({
              name: 'key',
              sizeVp: 22,
              color: '#FFFFFF',
            })
          }
          .width(52)
          .height(52)
          .borderRadius(26)
          .backgroundColor(INK_SOLID)
          .justifyContent(FlexAlign.Center)

          Blank()

          // Center server box: Only relays
          Column({ space: 2 }) {
            Text(this.serverHost)
              .fontFamily('monospace')
              .fontSize(10.5)
              .fontColor(INK_TEXT)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            Text(L('Only relays'))
              .fontSize(10.5)
              .fontColor(INK_TEXT_SECONDARY)
              .maxLines(1)
          }
          .constraintSize({ minWidth: 86, maxWidth: 126 })
          .padding({ left: 10, right: 10, top: 9, bottom: 9 })
          .backgroundColor(INK_BG)
          .borderRadius(14)
          .border({ width: 1, color: INK_HAIRLINE })
          .alignItems(HorizontalAlign.Center)

          Blank()

          // Right node: Approving trusted computer / device
          Stack({ alignContent: Alignment.TopEnd }) {
            Row() {
              HermeshSymbol({
                name: 'laptopcomputer',
                sizeVp: 20,
                color: INK_TEXT,
              })
            }
            .width(52)
            .height(52)
            .borderRadius(26)
            .backgroundColor(INK_BG)
            .border({
              width: this.approved ? 2 : 1,
              color: this.approved ? INK_GREEN : '#2A2A32',
            })
            .justifyContent(FlexAlign.Center)

            if (this.approved) {
              Row() {
                HermeshSymbol({
                  name: 'checkmark',
                  sizeVp: 10,
                  color: '#FFFFFF',
                  strokeWidth: 2.5,
                })
              }
              .width(18)
              .height(18)
              .borderRadius(9)
              .backgroundColor(INK_GREEN)
              .border({ width: 2, color: INK_SURFACE })
              .justifyContent(FlexAlign.Center)
            }
          }
          .width(54)
          .height(54)
        }
        .width('100%')
        .padding({ left: 18, right: 18 })
      }
      .width('100%')

      // Node labels
      Row() {
        Column({ space: 2 }) {
          Text(L('This iPhone'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(INK_TEXT)
            .maxLines(1)
          Text(L('Request signed'))
            .fontSize(11)
            .fontColor(INK_TEXT_SECONDARY)
            .maxLines(1)
        }
        .width(120)
        .alignItems(HorizontalAlign.Center)

        Blank()

        Column({ space: 2 }) {
          Text(this.approverName.length > 0 ? this.approverName : L('Other device'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(INK_TEXT)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          Text(this.approved ? L('Approved') : L('Waiting for your approval'))
            .fontSize(11)
            .fontColor(this.approved ? INK_GREEN : INK_TEXT_SECONDARY)
            .maxLines(1)
        }
        .width(128)
        .alignItems(HorizontalAlign.Center)
      }
      .width('100%')
      .padding({ left: 6, right: 6 })
    }
    .width('100%')
    .padding({ left: 10, right: 10, top: 18, bottom: 16 })
    .backgroundColor(INK_SURFACE)
    .borderRadius(26)
    .border({ width: 0.5, color: INK_HAIRLINE })
  }
}

@Component
export struct OnboardingView {
  @Prop palette: HermeshPalette = DARK_PALETTE;

  @State world: WorldSnapshotDto = AppStore.instance.world;
  @State step: string = 'welcome'; // 'welcome' | 'install' | 'own_server' | 'key' | 'join' | 'digits' | 'joined' | 'notifications'
  @State otherWaysOpen: boolean = false;
  @State noOtherDeviceOpen: boolean = false;
  @State learnExpanded: boolean = false;
  @State erasedSeenId: string = '';
  @State storyBeat: number = 1;
  @State notificationsGuided: boolean = false;
  @State copiedTag: string = '';

  // OwnServer state
  @State claimingOwnServer: boolean = false;
  @State ownServerAddress: string = '';
  @State claimCodeInput: string = '';

  // Key step setup state
  @State pendingSetupRelay: string = '';
  @State pendingSetupClaim: string = '';
  @State pendingSetupVerifier: string = '';
  @State serverDisplayHost: string = 'hermesh.io';

  // Join -> Digits -> Joined state
  @State joinRelay: string = '';
  @State joinOwner: string = '';
  @State joinComputerName: string = '';
  @State joinInviteKey: string = '';
  @State activeJoinCode: string = '';
  @State activeJoinVerification: string = '';
  @State approvedByLabel: string = '';
  @State matchDigits: string = '';

  @State busy: boolean = false;
  @State errorMsg: string = '';

  private unsubscribeStore: (() => void) | null = null;
  private storyIntervalId: number = -1;
  private joinedAdvanceTimerId: number = -1;
  private copiedTimerId: number = -1;
  private joinPollToken: number = 0;
  private holdOnboardingExit: boolean = false;

  aboutToAppear(): void {
    this.erasedSeenId = AppStore.instance.getPref('erasedSeen', '');
    this.syncFromAppStore();
    this.unsubscribeStore = AppStore.instance.subscribe(() => {
      this.syncFromAppStore();
    });
    this.startStoryLoop();
  }

  aboutToDisappear(): void {
    this.joinPollToken += 1;
    if (this.unsubscribeStore !== null) {
      this.unsubscribeStore();
      this.unsubscribeStore = null;
    }
    if (this.storyIntervalId >= 0) {
      clearInterval(this.storyIntervalId);
      this.storyIntervalId = -1;
    }
    if (this.joinedAdvanceTimerId >= 0) {
      clearTimeout(this.joinedAdvanceTimerId);
      this.joinedAdvanceTimerId = -1;
    }
    if (this.copiedTimerId >= 0) {
      clearTimeout(this.copiedTimerId);
      this.copiedTimerId = -1;
    }
  }

  private startStoryLoop(): void {
    if (this.storyIntervalId >= 0) clearInterval(this.storyIntervalId);
    this.storyBeat = 1;
    this.storyIntervalId = setInterval(() => {
      if (this.step === 'welcome' && !this.otherWaysOpen) {
        this.storyBeat = (this.storyBeat + 1) % 24;
      }
    }, 600);
  }

  private syncFromAppStore(): void {
    const store: AppStore = AppStore.instance;
    this.world = store.world;

    if (this.holdOnboardingExit && store.phase === 'Ready') {
      store.phase = 'Onboarding';
      store.notify();
      return;
    }

    if (store.onboardingOAuthLinkCode.length > 0) {
      const code: string = store.onboardingOAuthLinkCode;
      const relay: string =
        store.onboardingOAuthRelay.length > 0 ? store.onboardingOAuthRelay : 'https://relay.hermesh.io';
      this.pendingSetupRelay = relay;
      this.pendingSetupClaim = code;
      this.pendingSetupVerifier = store.pendingOAuthVerifier;
      this.serverDisplayHost = extractHostLabel(
        store.pendingOAuthCenter.length > 0 ? store.pendingOAuthCenter : relay
      );
      store.onboardingOAuthLinkCode = '';
      store.onboardingOAuthRelay = '';
      this.otherWaysOpen = false;
      this.learnExpanded = false;
      this.errorMsg = '';
      this.step = 'key';
    }

    if (store.onboardingJoinInvite !== null) {
      const inv: ParsedDeepLinkDto = store.onboardingJoinInvite;
      store.onboardingJoinInvite = null;
      this.joinPollToken += 1;
      this.joinRelay = inv.relay;
      this.joinOwner = inv.owner;
      this.joinComputerName = inv.name;
      this.joinInviteKey = inv.key;
      this.activeJoinCode = '';
      this.activeJoinVerification = '';
      this.approvedByLabel = '';
      this.matchDigits = '';
      this.serverDisplayHost = extractHostLabel(inv.relay);
      this.otherWaysOpen = false;
      this.learnExpanded = false;
      this.errorMsg = '';
      this.step = 'join';
    }
  }

  private auroraSpot(): string {
    if (this.step === 'welcome') return 'welcome';
    if (this.step === 'install' || this.step === 'own_server' || this.step === 'key') return 'top';
    if (this.step === 'join') return this.activeJoinCode.length > 0 ? 'wait' : 'join';
    if (this.step === 'digits') return 'wait';
    if (this.step === 'joined') return 'joined';
    return 'notify';
  }

  private markCopied(tag: string, text: string): void {
    copyTextToClipboard(text);
    this.copiedTag = tag;
    AppStore.instance.showToast(L('Copied'));
    if (this.copiedTimerId >= 0) clearTimeout(this.copiedTimerId);
    this.copiedTimerId = setTimeout(() => {
      this.copiedTimerId = -1;
      this.copiedTag = '';
    }, 1600);
  }

  private isSignedOutProfile(): boolean {
    return this.world.status.initialized && this.world.status.signedOut;
  }

  private shouldShowErasedNote(): boolean {
    return this.world.status.erased.length > 0 && this.world.status.erased !== this.erasedSeenId;
  }

  private dismissErasedNote(): void {
    const id: string = this.world.status.erased;
    this.erasedSeenId = id;
    AppStore.instance.setPref('erasedSeen', id);
  }

  private signedOutNoteText(): string {
    if (this.world.status.hosted) {
      if (this.world.status.account.length > 0) {
        return L('Signed out of %@ · Sign in again without approval on another device', this.world.status.account);
      }
      return L('Signed out · Sign in again with your Hermesh account');
    }
    return L('Signed out of %@ · Reconnect without pairing again', extractHostLabel(this.world.status.relayUrl));
  }

  private hostedCenterForResume(): string {
    const consoleUrl: string = this.world.status.consoleUrl.trim();
    if (consoleUrl.startsWith('https://') || consoleUrl.startsWith('http://')) return consoleUrl;
    return OFFICIAL_CENTER_URL;
  }

  private storyCardPhase(index: number): string {
    if (this.storyBeat === 0 && index > 0) return 'hidden';
    const startBeat: number = 1 + index;
    const doneBeat: number = 7 + index * 2;
    if (this.storyBeat < startBeat) return 'hidden';
    return this.storyBeat < doneBeat ? 'running' : 'done';
  }

  private storyCardToolLabel(card: HerStoryCardSpec, index: number): string {
    const elapsed: number = Math.max(0, this.storyBeat - (1 + index));
    return card.tools[Math.min(card.tools.length - 1, Math.floor(elapsed / 2))];
  }

  private storyCardTimerLabel(index: number): string {
    return formatStoryClock(Math.max(1, (this.storyBeat - index) * 2));
  }

  private storyReplyVisible(): boolean {
    return this.storyBeat >= 13;
  }

  private storyReplySegments(): Array<InlineMarkdownSegment> {
    return parseInlineMarkdownSegments(
      L(
        'All **18/18** tests passed and the preview is live. Changes are on branch `feat/voice-notes`, ready whenever you want to merge.'
      )
    );
  }

  private privacyPolicyUrl(): string {
    return currentLanguage() === 'zh-Hans'
      ? 'https://hermesh.io/zh/privacy'
      : 'https://hermesh.io/en/privacy';
  }

  private lockScreenNotices(): Array<LockNoticeItemSpec> {
    return [
      {
        id: 'n0',
        when: L('now'),
        title: L('ChatGPT wants to connect'),
        body: L('Tap to approve'),
        hasActions: false,
      },
      {
        id: 'n1',
        when: L('2 min ago'),
        title: 'Claude Code · app',
        body: L('Delete the 3 old migration files?'),
        hasActions: true,
      },
      {
        id: 'n2',
        when: L('8 min ago'),
        title: L('ChatGPT started a session'),
        body: L('Refactor sign-in · vps-1'),
        hasActions: false,
      },
      {
        id: 'n3',
        when: L('20 min ago'),
        title: L('Refactor sign-in is done'),
        body: L('Claude Code · 12 minutes'),
        hasActions: false,
      },
    ];
  }

  private goStep(next: string): void {
    this.errorMsg = '';
    this.learnExpanded = false;
    this.noOtherDeviceOpen = false;
    this.step = next;
  }

  private isInkActionEnabled(actionId: string): boolean {
    if (this.busy) return false;
    if (actionId === 'own_continue') {
      return (
        this.ownServerAddress.trim().length > 0 &&
        (!this.claimingOwnServer || this.claimCodeInput.trim().length > 0)
      );
    }
    return true;
  }

  private resolvedPrimaryActionSymbol(actionId: string, fallbackSymbol: string): string {
    if (actionId === 'resume_signin') {
      return this.world.status.hosted ? 'person.crop.circle' : 'arrow.clockwise';
    }
    return fallbackSymbol;
  }

  private triggerInkAction(actionId: string): void {
    if (!this.isInkActionEnabled(actionId)) return;
    if (actionId === 'resume_signin') {
      this.handleResumeSignIn();
    } else if (actionId === 'scan_qr') {
      AppStore.instance.scanAndRouteQr();
    } else if (actionId === 'fresh_signin') {
      this.handleFreshHostedSignIn();
    } else if (actionId === 'own_continue') {
      this.handleOwnServerContinue();
    } else if (actionId === 'create_key') {
      this.handleCreateManagementKey();
    } else if (actionId === 'start_join') {
      this.handleStartJoin();
    } else if (actionId === 'notifications_on') {
      this.handleTurnOnNotifications();
    }
  }

  private shouldShowInkProgress(progressMode: string): boolean {
    if (progressMode === 'account') return true;
    if (progressMode === 'guided_check') return this.notificationsGuided;
    return false;
  }

  private async handleResumeSignIn(): Promise<void> {
    if (this.busy) return;
    this.errorMsg = '';
    const eng = AppStore.instance.getEngine();
    if (!this.world.status.hosted && eng !== null) {
      this.busy = true;
      try {
        await eng.signInAccount();
        this.busy = false;
        return;
      } catch (err) {
        this.busy = false;
        if (!this.world.status.hosted) {
          this.errorMsg = err instanceof Error ? err.message : String(err);
          return;
        }
      }
    }
    await AppStore.instance.startHostedOAuthSignIn(this.hostedCenterForResume(), this.world.status.ownerId);
  }

  private async handleFreshHostedSignIn(): Promise<void> {
    if (this.busy) return;
    this.errorMsg = '';
    await AppStore.instance.startHostedOAuthSignIn(OFFICIAL_CENTER_URL, '');
  }

  private async handleOwnServerContinue(): Promise<void> {
    if (this.busy) return;
    this.errorMsg = '';
    if (this.claimingOwnServer) {
      const normalized: string = normalizeServerCenterInput(this.ownServerAddress);
      const host: string = extractHostLabel(normalized);
      const validHost: boolean =
        normalized.length > 0 &&
        (host.indexOf('.') >= 0 || isLikelyIpHost(host) || host === 'localhost' || host.startsWith('localhost:'));
      if (!validHost) {
        this.errorMsg = L('That isn’t a server address. It looks like relay.example.com');
        return;
      }
      this.busy = true;
      try {
        const resolvedRelay: string = await AppStore.instance.resolveCenterConnectUrl(normalized);
        AppStore.instance.pendingOAuthVerifier = '';
        this.pendingSetupRelay = resolvedRelay;
        this.pendingSetupClaim = this.claimCodeInput.trim();
        this.pendingSetupVerifier = '';
        this.serverDisplayHost = host;
        this.goStep('key');
      } catch (err) {
        this.errorMsg = err instanceof Error ? err.message : String(err);
      } finally {
        this.busy = false;
      }
    } else {
      const parsed: RelayConnectAddressDto | null = parseRelayConnectAddress(this.ownServerAddress.trim());
      if (parsed === null) {
        this.errorMsg = L('That isn’t a connection address. It looks like relay.example.com/o_…');
        return;
      }
      this.joinPollToken += 1;
      this.joinRelay = parsed.relay;
      this.joinOwner = parsed.owner;
      this.joinComputerName = '';
      this.joinInviteKey = '';
      this.activeJoinCode = '';
      this.activeJoinVerification = '';
      this.approvedByLabel = '';
      this.matchDigits = '';
      this.serverDisplayHost = extractHostLabel(parsed.relay);
      this.goStep('join');
    }
  }

  private async handleCreateManagementKey(): Promise<void> {
    const store: AppStore = AppStore.instance;
    const eng = store.getEngine();
    if (eng === null || this.busy) return;
    this.busy = true;
    this.errorMsg = '';
    this.holdOnboardingExit = true;
    try {
      if (this.world.status.initialized) {
        await eng.addProfile();
      }
      const verifier: string =
        this.pendingSetupVerifier.length > 0 ? this.pendingSetupVerifier : store.pendingOAuthVerifier;
      await eng.setupWithPkce(this.pendingSetupRelay, this.pendingSetupClaim, verifier, DEVICE_LABEL);
      store.onboardingOAuthLinkCode = '';
      store.onboardingOAuthRelay = '';
      store.pendingOAuthVerifier = '';
      this.notificationsGuided = true;
      this.goStep('notifications');
    } catch (err) {
      this.holdOnboardingExit = false;
      this.errorMsg = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private async handleStartJoin(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.busy = true;
    this.errorMsg = '';
    const myToken: number = this.joinPollToken + 1;
    this.joinPollToken = myToken;

    try {
      if (this.world.status.initialized) {
        await eng.addProfile();
      }
      const ticket: JoinPollResultDto = await eng.startJoinWithInvite(
        this.joinRelay,
        this.joinOwner,
        DEVICE_LABEL,
        this.joinInviteKey.length > 0 ? this.joinInviteKey : undefined
      );
      if (this.joinPollToken !== myToken) return;
      this.activeJoinCode = ticket.code;
      this.activeJoinVerification = ticket.verificationCode;
      this.busy = false;

      while (this.joinPollToken === myToken && this.activeJoinCode === ticket.code) {
        const waitRes: WaitJoinResultDto = await eng.pollWaitJoin(ticket.code);
        if (this.joinPollToken !== myToken) return;
        if (waitRes.done && !waitRes.matchRequired) {
          this.holdOnboardingExit = true;
          await eng.confirmJoinCode(ticket.code, true, '');
          this.transitionToJoined();
          return;
        }
        if (waitRes.done && waitRes.matchRequired) {
          this.approvedByLabel = waitRes.approvedBy;
          this.matchDigits = '';
          this.goStep('digits');
          return;
        }
        if (waitRes.expired) {
          this.activeJoinCode = '';
          this.activeJoinVerification = '';
          this.errorMsg = L('The request expired. Start again.');
          return;
        }
        await sleepMs(350);
      }
    } catch (err) {
      this.holdOnboardingExit = false;
      if (this.joinPollToken === myToken) {
        this.activeJoinCode = '';
        this.activeJoinVerification = '';
        this.errorMsg = err instanceof Error ? err.message : String(err);
      }
    } finally {
      if (this.joinPollToken === myToken) {
        this.busy = false;
      }
    }
  }

  private cancelActiveJoin(): void {
    this.joinPollToken += 1;
    const code: string = this.activeJoinCode;
    this.activeJoinCode = '';
    this.activeJoinVerification = '';
    this.matchDigits = '';
    this.busy = false;
    if (code.length > 0) {
      const eng = AppStore.instance.getEngine();
      if (eng !== null) {
        eng.confirmJoinCode(code, false, '').catch(() => {});
      }
    }
    this.goStep('welcome');
  }

  private onDigitsChanged(rawValue: string): void {
    const digitsOnly: string = rawValue.replace(/[^0-9]/g, '').slice(0, 2);
    this.matchDigits = digitsOnly;
    if (digitsOnly.length === 2) {
      this.handleConfirmDigits(digitsOnly);
    }
  }

  private async handleConfirmDigits(twoDigits: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy || this.activeJoinCode.length === 0 || twoDigits.length !== 2) return;
    this.busy = true;
    this.errorMsg = '';
    this.holdOnboardingExit = true;
    try {
      await eng.confirmJoinCode(this.activeJoinCode, true, twoDigits);
      this.transitionToJoined();
    } catch (err) {
      this.holdOnboardingExit = false;
      const raw: string = err instanceof Error ? err.message : String(err);
      if (raw.toLowerCase().indexOf('invalid') >= 0 || raw.toLowerCase().indexOf('match') >= 0) {
        this.errorMsg = L('Those aren’t the digits. Check the other device and try again.');
        this.matchDigits = '';
      } else {
        this.errorMsg = raw;
      }
    } finally {
      this.busy = false;
    }
  }

  private transitionToJoined(): void {
    triggerLightHaptic();
    this.notificationsGuided = false;
    this.goStep('joined');
    if (this.joinedAdvanceTimerId >= 0) clearTimeout(this.joinedAdvanceTimerId);
    this.joinedAdvanceTimerId = setTimeout(() => {
      this.joinedAdvanceTimerId = -1;
      this.goStep('notifications');
    }, 1500);
  }

  private async handleTurnOnNotifications(): Promise<void> {
    if (this.busy) return;
    this.busy = true;
    try {
      const ctx = AppStore.instance.getAbilityContext();
      if (ctx !== null) {
        await notificationManager.requestEnableNotification(ctx);
      }
    } catch {
      // Non-fatal on emulator or when already answered
    } finally {
      this.busy = false;
    }
    this.finishOnboarding();
  }

  private finishOnboarding(): void {
    const store: AppStore = AppStore.instance;
    this.holdOnboardingExit = false;
    if (this.notificationsGuided) {
      store.setGuideState('on', '');
    }
    store.phase = 'Ready';
    store.notify();
  }

  private joinHeaderTitle(): string {
    if (this.activeJoinCode.length === 0) return L('Join your Hermesh');
    return this.joinInviteKey.length > 0 ? L('Approve on your computer') : L('Approve on your other device');
  }

  private digitsHeaderTitle(): string {
    return this.approvedByLabel.length > 0
      ? L('Type the digits on %@', this.approvedByLabel)
      : L('Type the digits on your other device');
  }

  private digitAt(idx: number): string {
    return idx < this.matchDigits.length ? this.matchDigits.slice(idx, idx + 1) : '';
  }

  build() {
    Stack({ alignContent: Alignment.Top }) {
      InkAuroraBackgroundView({ spot: this.auroraSpot() })

      if (this.step === 'welcome') {
        this.renderWelcomeStep()
      } else if (this.step === 'install') {
        this.renderInstallStep()
      } else if (this.step === 'own_server') {
        this.renderOwnServerStep()
      } else if (this.step === 'key') {
        this.renderKeyStep()
      } else if (this.step === 'join') {
        this.renderJoinStep()
      } else if (this.step === 'digits') {
        this.renderDigitsStep()
      } else if (this.step === 'notifications') {
        this.renderNotificationsStep()
      } else {
        this.renderJoinedStep()
      }

      if (this.otherWaysOpen) {
        this.renderOtherWaysSheet()
      }
      if (this.noOtherDeviceOpen) {
        this.renderNoOtherDeviceModal()
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(INK_BG)
  }

  @Builder
  renderWelcomeStep() {
    Column() {
      Column() {
        Column({ space: 10 }) {
          if (this.shouldShowErasedNote()) {
            Row({ space: 10 }) {
              Row() {
                HermeshSymbol({
                  name: this.world.status.erasedBy.length === 0 ? 'checkmark.circle.fill' : 'info.circle.fill',
                  sizeVp: 17,
                  color: INK_TEXT_SECONDARY,
                })
              }
              .padding({ top: 1 })

              Column({ space: 3 }) {
                Text(
                  this.world.status.erasedBy.length === 0
                    ? L('Hermesh erased everything')
                    : L('You erased everything in Hermesh on “%@”', this.world.status.erasedBy)
                )
                  .fontSize(13.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(INK_TEXT)

                if (this.world.status.erasedBy.length > 0) {
                  Text(L('Hermesh on this iPhone is erased too.'))
                    .fontSize(12.5)
                    .lineHeight(17)
                    .fontColor(INK_TEXT_SECONDARY)
                }

                if (this.world.status.erasedPending.length > 0) {
                  Text(
                    L(
                      '%@ were offline: reset or pair each again when you next use it.',
                      formatListItems(this.world.status.erasedPending)
                    )
                  )
                    .fontSize(12.5)
                    .lineHeight(17)
                    .fontColor(INK_TEXT_SECONDARY)
                }
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Row() {
                HermeshSymbol({
                  name: 'xmark',
                  sizeVp: 13,
                  color: INK_TEXT_TERTIARY,
                  strokeWidth: 2.0,
                })
              }
              .width(24)
              .height(24)
              .justifyContent(FlexAlign.Center)
              .onClick(() => {
                this.dismissErasedNote();
              })
            }
            .width('100%')
            .alignItems(VerticalAlign.Top)
            .padding({ left: 12, right: 10, top: 11, bottom: 11 })
            .backgroundColor(INK_SURFACE)
            .borderRadius(14)
            .border({ width: 0.5, color: INK_HAIRLINE })
          }

          Row() {
            Row({ space: 8 }) {
              HermeshMarkView({ sizeVp: 26, isDark: true })
              Text('Hermesh')
                .fontSize(22)
                .fontWeight(FontWeight.Medium)
                .fontColor(INK_TEXT)
            }
            Blank()
            Row({ space: 5 }) {
              HermeshSymbol({
                name: 'play.circle',
                sizeVp: 15,
                color: '#BFFFFFFF',
              })
              Text(L('Try It'))
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .fontColor('#EBFFFFFF')
            }
            .height(32)
            .padding({ left: 13, right: 13 })
            .backgroundColor('#14FFFFFF')
            .borderRadius(16)
            .border({ width: 0.5, color: '#22FFFFFF' })
            .opacity(this.busy ? 0.5 : 1.0)
            .onClick(() => {
              if (this.busy) return;
              triggerLightHaptic();
              AppStore.instance.enterDemoMode();
            })
          }
          .width('100%')
          .padding({ top: 6 })

          Column({ space: 6 }) {
            Text(L('Welcome to Hermesh'))
              .fontSize(32)
              .lineHeight(38)
              .fontWeight(FontWeight.Bold)
              .fontColor(INK_TEXT)
            Text(
              L('A dedicated assistant and a securely connected agent team — at your command when you’re here, moving work forward when you’re not.')
            )
              .fontSize(14.5)
              .lineHeight(20.5)
              .fontColor(INK_TEXT_SECONDARY)
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')

        Column() {
          this.renderHerStoryPreview()
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .clip(true)

        if (this.errorMsg.length > 0) {
          Text(this.errorMsg)
            .fontSize(12.5)
            .fontColor(INK_RED)
            .textAlign(TextAlign.Center)
            .width('100%')
            .padding({ bottom: 8 })
        }

        Column({ space: 10 }) {
          if (this.isSignedOutProfile()) {
            Text(this.signedOutNoteText())
              .fontSize(12.5)
              .lineHeight(17)
              .fontColor(INK_TEXT_SECONDARY)
              .textAlign(TextAlign.Center)
              .width('100%')
              .padding({ left: 6, right: 6 })

            this.renderInkPrimaryButton('person.crop.circle', L('Sign In'), 'resume_signin')
            this.renderInkSecondaryButton('qrcode.viewfinder', L('Scan the QR Code on Your Computer'), 'scan_qr')
          } else {
            this.renderInkPrimaryButton('qrcode.viewfinder', L('Scan the QR Code on Your Computer'), 'scan_qr')
            this.renderInkSecondaryButton('person.crop.circle', L('Sign In with Account'), 'fresh_signin')
          }

          Row({ space: 4 }) {
            Text(
              this.isSignedOutProfile()
                ? L('Switch account, or use your own server')
                : L('Not on a computer yet, or use your own server')
            )
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .fontColor('#ADFFFFFF')
            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 12,
              color: '#6BFFFFFF',
              strokeWidth: 2.1,
            })
          }
          .width('100%')
          .height(34)
          .justifyContent(FlexAlign.Center)
          .onClick(() => {
            if (this.busy) return;
            triggerLightHaptic();
            this.otherWaysOpen = true;
          })

          Row({ space: 5 }) {
            HermeshSymbol({
              name: 'lock.fill',
              sizeVp: 11,
              color: '#52FFFFFF',
            })
            Text(L('End-to-end encrypted'))
              .fontSize(11.5)
              .fontColor('#5CFFFFFF')
            Text('·')
              .fontSize(11.5)
              .fontColor('#5CFFFFFF')
            Text(L('Privacy Policy'))
              .fontSize(11.5)
              .fontColor('#7AFFFFFF')
              .decoration({ type: TextDecorationType.Underline, color: '#7AFFFFFF' })
              .onClick(() => {
                AppStore.instance.openExternalUrl(this.privacyPolicyUrl());
              })
          }
          .width('100%')
          .justifyContent(FlexAlign.Center)
          .padding({ bottom: 2 })
        }
        .width('100%')
      }
      .width('100%')
      .height('100%')
      .constraintSize({ maxWidth: 560 })
      .padding({ left: 20, right: 20, top: 8, bottom: 10 })
    }
    .width('100%')
    .height('100%')
    .alignItems(HorizontalAlign.Center)
  }

  @Builder
  renderHerStoryPreview() {
    Column({ space: 7 }) {
      Row() {
        Blank()
        Text(
          L('Build a minimal local voice notes app with live transcription and semantic search, run the tests, and ship a preview.')
        )
          .fontSize(13)
          .lineHeight(18)
          .fontColor('#F2FFFFFF')
          .padding({ left: 13, right: 13, top: 8.5, bottom: 8.5 })
          .backgroundColor('#332F6BF0')
          .borderRadius({ topLeft: 18, topRight: 18, bottomLeft: 18, bottomRight: 6 })
          .border({ width: 0.5, color: '#752F6BF0' })
          .margin({ left: 42 })
      }
      .width('100%')
      .opacity(this.storyBeat === 0 ? 0.0 : 1.0)

      Column({ space: 6 }) {
        ForEach(
          HER_STORY_CARDS,
          (card: HerStoryCardSpec, idx: number) => {
            this.renderHerStoryCard(card, idx)
          },
          (card: HerStoryCardSpec, idx: number) => `story-${card.agentId}-${idx}`
        )
      }
      .width('100%')
      .padding({ right: 16 })

      Row({ space: 8 }) {
        HerSmallCatView({ sizeVp: 30, filled: true })

        Text() {
          ForEach(
            this.storyReplySegments(),
            (seg: InlineMarkdownSegment, sIdx: number) => {
              Span(seg.text)
                .fontWeight(seg.kind === 'bold' ? FontWeight.Bold : FontWeight.Regular)
                .fontFamily(seg.kind === 'code' ? 'monospace' : 'sans-serif')
                .fontColor(seg.kind === 'code' ? '#C7D2FE' : '#E6FFFFFF')
            },
            (seg: InlineMarkdownSegment, sIdx: number) => `reply-seg-${sIdx}-${seg.kind}-${seg.text}`
          )
        }
        .fontSize(12.5)
        .lineHeight(17.5)
        .layoutWeight(1)
        .padding({ left: 13, right: 13, top: 8.5, bottom: 8.5 })
        .backgroundColor(INK_SURFACE)
        .borderRadius({ topLeft: 18, topRight: 18, bottomLeft: 6, bottomRight: 18 })
        .border({ width: 0.5, color: INK_HAIRLINE })
      }
      .width('100%')
      .padding({ right: 16 })
      .alignItems(VerticalAlign.Bottom)
      .opacity(this.storyReplyVisible() ? 1.0 : 0.0)
    }
    .width('100%')
    .padding({ top: 4, bottom: 4 })
    .hitTestBehavior(HitTestMode.None)
  }

  @Builder
  renderHerStoryCard(card: HerStoryCardSpec, idx: number) {
    Row({ space: 10 }) {
      Row() {
        AgentLogoView({
          agentId: card.agentId,
          sizeVp: 30,
          isDark: true,
          running: this.storyCardPhase(idx) === 'running',
        })
      }
      .padding({ top: 1 })

      Column({ space: 2 }) {
        Text(L(card.titleKey))
          .fontSize(13.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(INK_TEXT)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
        Text(`${card.agentName} · ${card.machine}`)
          .fontSize(11.5)
          .fontColor(INK_TEXT_SECONDARY)
          .maxLines(1)

        if (this.storyCardPhase(idx) === 'done') {
          Row({ space: 6 }) {
            Text(L('%lld files', card.files))
              .fontSize(11.5)
              .fontFeature('"tnum" 1')
              .fontColor(INK_TEXT_SECONDARY)
            Text(`+${card.insertions}`)
              .fontSize(11.5)
              .fontFeature('"tnum" 1')
              .fontColor(INK_GREEN)
            Text(`−${card.deletions}`)
              .fontSize(11.5)
              .fontFeature('"tnum" 1')
              .fontColor(INK_RED)
          }
          .padding({ top: 1 })
        } else {
          Row({ space: 6 }) {
            Text(this.storyCardToolLabel(card, idx))
              .fontFamily('monospace')
              .fontSize(11.5)
              .fontColor('#ADFFFFFF')
            Text(this.storyCardTimerLabel(idx))
              .fontSize(11.5)
              .fontFeature('"tnum" 1')
              .fontColor(INK_TEXT_SECONDARY)
          }
          .padding({ top: 1 })
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      Row() {
        HermeshSymbol({
          name: 'checkmark.circle.fill',
          sizeVp: 17,
          color: INK_GREEN,
        })
      }
      .width(20)
      .height(20)
      .justifyContent(FlexAlign.Center)
      .opacity(this.storyCardPhase(idx) === 'done' ? 1.0 : 0.0)
    }
    .width('100%')
    .alignItems(VerticalAlign.Top)
    .padding({ left: 12, right: 12, top: 8.5, bottom: 8.5 })
    .backgroundColor(INK_SURFACE)
    .borderRadius(18)
    .border({
      width: 0.5,
      color: this.storyCardPhase(idx) === 'running' ? '#479DB0FF' : INK_HAIRLINE,
    })
    .opacity(this.storyCardPhase(idx) === 'hidden' ? 0.0 : 1.0)
  }

  @Builder
  renderOtherWaysSheet() {
    Stack({ alignContent: Alignment.Bottom }) {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#99000000')
        .onClick(() => {
          this.otherWaysOpen = false;
        })

      Column({ space: 16 }) {
        Row() {
          Row().width(32).height(32)
          Text(L('More Options'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(INK_TEXT)
            .textAlign(TextAlign.Center)
            .layoutWeight(1)
          Button({ type: ButtonType.Capsule }) {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: INK_TEXT_SECONDARY,
              strokeWidth: 2.1,
            })
          }
          .width(32)
          .height(32)
          .padding(0)
          .borderRadius(16)
          .backgroundColor(INK_SURFACE_ELEVATED)
          .border({ width: 0.5, color: INK_HAIRLINE })
          .onClick(() => {
            triggerLightHaptic();
            this.otherWaysOpen = false;
          })
        }
        .width('100%')

        Column() {
          if (this.isSignedOutProfile()) {
            Column() {
              InkInfoRowView({
                symbolName: 'person.crop.circle',
                title: L('Switch Hermesh Account'),
                detail: L('Sign in with another account'),
                showChevron: true,
              })
            }
            .width('100%')
            .onClick(() => {
              triggerLightHaptic();
              this.otherWaysOpen = false;
              this.handleFreshHostedSignIn();
            })
          } else {
            Column() {
              InkInfoRowView({
                symbolName: 'laptopcomputer',
                title: L('Not Installed on a Computer Yet'),
                detail: L('Get Mac, Windows, or Linux setup steps'),
                showChevron: true,
              })
            }
            .width('100%')
            .onClick(() => {
              triggerLightHaptic();
              this.otherWaysOpen = false;
              this.goStep('install');
            })
          }

          Divider().color(INK_HAIRLINE).strokeWidth(0.5).margin({ left: 56 })

          Column() {
            InkInfoRowView({
              symbolName: 'server.rack',
              title: L('Use Your Own Server…'),
              detail: L('Connect to or claim a self-hosted relay'),
              showChevron: true,
            })
          }
          .width('100%')
          .onClick(() => {
            triggerLightHaptic();
            this.otherWaysOpen = false;
            this.goStep('own_server');
          })
        }
        .width('100%')
        .backgroundColor(INK_SURFACE)
        .borderRadius(26)
        .border({ width: 0.5, color: INK_HAIRLINE })
      }
      .width('100%')
      .constraintSize({ maxWidth: 560 })
      .padding({ left: 16, right: 16, top: 18, bottom: 28 })
      .backgroundColor(INK_SHEET_BG)
      .borderRadius({ topLeft: 28, topRight: 28 })
      .border({ width: 0.5, color: INK_HAIRLINE })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderInstallStep() {
    Column() {
      Column() {
        this.renderInkTopBar(
          true,
          () => {
            this.goStep('welcome');
          },
          'none'
        )

        Scroll() {
          Column({ space: 20 }) {
            Column({ space: 8 }) {
              Text(L('Install Hermesh on your computer first'))
                .fontSize(28)
                .lineHeight(34)
                .fontWeight(FontWeight.Bold)
                .fontColor(INK_TEXT)
              Text(L('Her and the agents run on your computer; this iPhone is how you reach them anywhere.'))
                .fontSize(15)
                .lineHeight(21)
                .fontColor(INK_TEXT_SECONDARY)
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)

            Column() {
              Row({ space: 14 }) {
                this.renderStepNumberBadge('1')
                Column({ space: 4 }) {
                  Text(L('Open on your computer'))
                    .fontSize(15.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(INK_TEXT)
                  Text('hermesh.io/download')
                    .fontFamily('monospace')
                    .fontSize(13.5)
                    .fontColor(INK_TEXT_SECONDARY)
                  Row() {
                    this.renderInkCopyShareRow(L('Copy Link'), L('Share…'), 'install_link')
                  }
                  .width('100%')
                  .padding({ top: 6 })
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)
              }
              .width('100%')
              .alignItems(VerticalAlign.Top)
              .padding({ left: 18, right: 18, top: 16, bottom: 16 })

              Divider().color(INK_HAIRLINE).strokeWidth(0.5).margin({ left: 56 })

              Row({ space: 14 }) {
                this.renderStepNumberBadge('2')
                Text(L('Install and open it, and follow its setup'))
                  .fontSize(15.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(INK_TEXT)
                  .layoutWeight(1)
              }
              .width('100%')
              .padding({ left: 18, right: 18, top: 15, bottom: 15 })

              Divider().color(INK_HAIRLINE).strokeWidth(0.5).margin({ left: 56 })

              Row({ space: 14 }) {
                this.renderStepNumberBadge('3')
                Text(L('Choose Add a Device… there to show a QR code'))
                  .fontSize(15.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(INK_TEXT)
                  .layoutWeight(1)
              }
              .width('100%')
              .padding({ left: 18, right: 18, top: 15, bottom: 16 })
            }
            .width('100%')
            .backgroundColor(INK_SURFACE)
            .borderRadius(26)
            .border({ width: 0.5, color: INK_HAIRLINE })
          }
          .width('100%')
          .padding({ left: 20, right: 20, top: 10, bottom: 20 })
        }
        .layoutWeight(1)
        .width('100%')
        .align(Alignment.Top)

        Column({ space: 8 }) {
          if (this.errorMsg.length > 0) {
            Text(this.errorMsg)
              .fontSize(12.5)
              .fontColor(INK_RED)
              .textAlign(TextAlign.Center)
              .width('100%')
          }

          this.renderInkPrimaryButton('qrcode.viewfinder', L('Scan the QR Code on Your Computer'), 'scan_qr')

          Text(L('Only a Linux Server?'))
            .fontSize(15)
            .fontWeight(FontWeight.Medium)
            .fontColor(INK_ACCENT)
            .textAlign(TextAlign.Center)
            .width('100%')
            .padding({ top: 8, bottom: 6 })
            .opacity(this.busy ? 0.5 : 1.0)
            .onClick(() => {
              if (this.busy) return;
              triggerLightHaptic();
              this.handleFreshHostedSignIn();
            })
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 10, bottom: 12 })
      }
      .width('100%')
      .height('100%')
      .constraintSize({ maxWidth: 560 })
    }
    .width('100%')
    .height('100%')
    .alignItems(HorizontalAlign.Center)
  }

  @Builder
  renderInkCopyShareRow(copyLabel: string, shareLabel: string, tag: string) {
    Row({ space: 8 }) {
      Button({ type: ButtonType.Capsule }) {
        Row({ space: 6 }) {
          HermeshSymbol({
            name: this.copiedTag === tag ? 'checkmark' : 'doc.on.doc',
            sizeVp: 14,
            color: this.copiedTag === tag ? INK_GREEN : INK_TEXT,
            strokeWidth: 1.9,
          })
          Text(this.copiedTag === tag ? L('Copied') : copyLabel)
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.copiedTag === tag ? INK_GREEN : INK_TEXT)
        }
        .justifyContent(FlexAlign.Center)
      }
      .layoutWeight(1)
      .height(36)
      .backgroundColor('#14FFFFFF')
      .borderRadius(18)
      .border({ width: 0.5, color: '#22FFFFFF' })
      .onClick(() => {
        triggerLightHaptic();
        this.markCopied(tag, DESKTOP_DOWNLOAD_URL);
      })

      Button({ type: ButtonType.Capsule }) {
        Row({ space: 6 }) {
          HermeshSymbol({
            name: 'square.and.arrow.up',
            sizeVp: 14,
            color: INK_TEXT,
            strokeWidth: 1.9,
          })
          Text(shareLabel)
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor(INK_TEXT)
        }
        .justifyContent(FlexAlign.Center)
      }
      .layoutWeight(1)
      .height(36)
      .backgroundColor('#14FFFFFF')
      .borderRadius(18)
      .border({ width: 0.5, color: '#22FFFFFF' })
      .onClick(() => {
        triggerLightHaptic();
        shareTextOrUrl(DESKTOP_DOWNLOAD_URL);
      })
    }
    .width('100%')
  }

  @Builder
  renderOwnServerStep() {
    Column() {
      Column() {
        this.renderInkTopBar(
          true,
          () => {
            this.goStep('welcome');
          },
          'none'
        )

        Scroll() {
          Column({ space: 16 }) {
            Column({ space: 8 }) {
              Text(this.claimingOwnServer ? L('Set up your own server') : L('Join your own server'))
                .fontSize(28)
                .lineHeight(34)
                .fontWeight(FontWeight.Bold)
                .fontColor(INK_TEXT)
              Text(
                this.claimingOwnServer
                  ? L('Type your server’s address and the claim code it printed when it started. This iPhone becomes its owner.')
                  : L('Type the connection address one of your trusted devices shows (on a Mac: Settings › Account).')
              )
                .fontSize(15)
                .lineHeight(21)
                .fontColor(INK_TEXT_SECONDARY)
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)

            TextInput({
              text: this.ownServerAddress,
              placeholder: this.claimingOwnServer ? 'relay.example.com' : 'relay.example.com/o_…',
            })
              .height(50)
              .fontFamily('monospace')
              .fontSize(15)
              .fontColor(INK_TEXT)
              .placeholderColor(INK_TEXT_TERTIARY)
              .placeholderFont({ size: 15, family: 'monospace' })
              .backgroundColor(INK_SURFACE)
              .borderRadius(14)
              .border({ width: 0.5, color: INK_HAIRLINE })
              .onChange((v: string) => {
                this.ownServerAddress = v;
                this.errorMsg = '';
              })

            if (this.claimingOwnServer) {
              TextInput({ text: this.claimCodeInput, placeholder: L('Claim code') })
                .height(50)
                .fontFamily('monospace')
                .fontSize(15)
                .fontColor(INK_TEXT)
                .placeholderColor(INK_TEXT_TERTIARY)
                .placeholderFont({ size: 16, family: 'sans-serif' })
                .backgroundColor(INK_SURFACE)
                .borderRadius(14)
                .border({ width: 0.5, color: INK_HAIRLINE })
                .onChange((v: string) => {
                  this.claimCodeInput = v;
                  this.errorMsg = '';
                })
            }

            Text(
              this.claimingOwnServer
                ? L('Join a server you already use instead')
                : L('A new server? Enter its claim code…')
            )
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(INK_ACCENT)
              .width('100%')
              .padding({ top: 2, bottom: 2 })
              .onClick(() => {
                triggerLightHaptic();
                this.claimingOwnServer = !this.claimingOwnServer;
                this.errorMsg = '';
              })

            if (isPlainHttpAddress(this.ownServerAddress)) {
              Row({ space: 10 }) {
                Row() {
                  HermeshSymbol({
                    name: 'exclamationmark.triangle.fill',
                    sizeVp: 16,
                    color: INK_ORANGE,
                  })
                }
                .padding({ top: 1 })

                Text(
                  L("Not encrypted (HTTP). Your sessions stay end-to-end encrypted, but the claim code and which machines are online travel in the clear: someone on the network could see them, or claim this server before you do. Claude and ChatGPT can't connect either. Fine for trying Hermesh or on a network you trust; to keep using it, give the server a domain.")
                )
                  .fontSize(12.5)
                  .lineHeight(18)
                  .fontColor(INK_ORANGE)
                  .layoutWeight(1)
              }
              .width('100%')
              .padding(14)
              .backgroundColor(INK_ORANGE_SOFT)
              .borderRadius(16)
              .border({ width: 0.5, color: '#55FBBF24' })
              .alignItems(VerticalAlign.Top)
            }

            if (this.errorMsg.length > 0) {
              Text(this.errorMsg)
                .fontSize(12.5)
                .fontColor(INK_RED)
                .width('100%')
            }
          }
          .width('100%')
          .padding({ left: 20, right: 20, top: 10, bottom: 20 })
        }
        .layoutWeight(1)
        .width('100%')
        .align(Alignment.Top)

        Column({ space: 8 }) {
          this.renderInkPrimaryButton('', L('Continue'), 'own_continue')
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 10, bottom: 12 })
      }
      .width('100%')
      .height('100%')
      .constraintSize({ maxWidth: 560 })
    }
    .width('100%')
    .height('100%')
    .alignItems(HorizontalAlign.Center)
  }

  @Builder
  renderKeyStep() {
    Column() {
      Column() {
        this.renderInkTopBar(
          true,
          () => {
            this.goStep('welcome');
          },
          'account'
        )

        Scroll() {
          Column({ space: 20 }) {
            Column({ space: 14 }) {
              Row() {
                HermeshSymbol({
                  name: 'checkmark.shield',
                  sizeVp: 32,
                  color: INK_ACCENT,
                })
              }
              .width(64)
              .height(64)
              .borderRadius(18)
              .backgroundColor(INK_ACCENT_SOFT)
              .justifyContent(FlexAlign.Center)

              Text(L('Make this iPhone your trusted device?'))
                .fontSize(27)
                .lineHeight(33)
                .fontWeight(FontWeight.Bold)
                .fontColor(INK_TEXT)
                .textAlign(TextAlign.Center)

              Text(
                L('From now on, computers, agents and devices that want to connect need your approval here, with Face ID.')
              )
                .fontSize(15)
                .lineHeight(21)
                .fontColor(INK_TEXT_SECONDARY)
                .textAlign(TextAlign.Center)
            }
            .width('100%')
            .alignItems(HorizontalAlign.Center)
            .padding({ top: 32 })

            if (this.learnExpanded) {
              Column() {
                InkInfoRowView({
                  symbolName: 'lock',
                  title: L('Only on this iPhone'),
                  detail: L('In its Secure Enclave; it can’t be exported'),
                })
                Divider().color(INK_HAIRLINE).strokeWidth(0.5).margin({ left: 56 })
                InkInfoRowView({
                  symbolName: 'faceid',
                  title: L('Everything that joins needs you'),
                  detail: L('New computers, agents and devices need Face ID'),
                })
                Divider().color(INK_HAIRLINE).strokeWidth(0.5).margin({ left: 56 })
                InkInfoRowView({
                  symbolName: 'server.rack',
                  title: L('The server can’t approve'),
                  detail: L('%@ only relays; it can’t approve for you', this.serverDisplayHost),
                })
              }
              .width('100%')
              .backgroundColor(INK_SURFACE)
              .borderRadius(26)
              .border({ width: 0.5, color: INK_HAIRLINE })
            }
          }
          .width('100%')
          .padding({ left: 20, right: 20, top: 8, bottom: 20 })
        }
        .layoutWeight(1)
        .width('100%')
        .align(Alignment.Top)

        Column({ space: 8 }) {
          if (this.errorMsg.length > 0) {
            Text(this.errorMsg)
              .fontSize(12.5)
              .fontColor(INK_RED)
              .textAlign(TextAlign.Center)
              .width('100%')
          }

          this.renderInkPrimaryButton('faceid', L('Continue with Face ID'), 'create_key')

          Text(this.learnExpanded ? L('Show Less') : L('About the Management Key'))
            .fontSize(15)
            .fontWeight(FontWeight.Medium)
            .fontColor(INK_ACCENT)
            .textAlign(TextAlign.Center)
            .width('100%')
            .padding({ top: 8, bottom: 6 })
            .onClick(() => {
              triggerLightHaptic();
              this.learnExpanded = !this.learnExpanded;
            })
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 10, bottom: 12 })
      }
      .width('100%')
      .height('100%')
      .constraintSize({ maxWidth: 560 })
    }
    .width('100%')
    .height('100%')
    .alignItems(HorizontalAlign.Center)
  }

  @Builder
  renderJoinStep() {
    Column() {
      Column() {
        this.renderInkTopBar(
          true,
          () => {
            this.cancelActiveJoin();
          },
          'none'
        )

        Scroll() {
          Column({ space: 16 }) {
            Column({ space: 8 }) {
              Text(this.joinHeaderTitle())
                .fontSize(28)
                .lineHeight(34)
                .fontWeight(FontWeight.Bold)
                .fontColor(INK_TEXT)
              if (this.activeJoinCode.length === 0) {
                Text(
                  L('Once joined, this iPhone can see your computers and agents, and approve new devices with Face ID.')
                )
                  .fontSize(15)
                  .lineHeight(21)
                  .fontColor(INK_TEXT_SECONDARY)
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)

            if (this.activeJoinCode.length > 0) {
              InkJoinDiagramCardView({
                serverHost: this.serverDisplayHost,
                approverName: this.joinComputerName,
                approved: false,
              })

              if (this.joinInviteKey.length === 0) {
                Column({ space: 6 }) {
                  Text(L('Verification code'))
                    .fontSize(13.5)
                    .fontColor(INK_TEXT_SECONDARY)
                  Text(this.activeJoinVerification)
                    .fontFamily('monospace')
                    .fontSize(30)
                    .fontWeight(FontWeight.Bold)
                    .letterSpacing(2)
                    .fontColor(INK_TEXT)
                }
                .width('100%')
                .padding({ top: 22, bottom: 22, left: 16, right: 16 })
                .backgroundColor(INK_SURFACE)
                .borderRadius(26)
                .border({ width: 0.5, color: INK_HAIRLINE })
                .alignItems(HorizontalAlign.Center)

                Text(L('Approve when your other device shows the same code'))
                  .fontSize(13.5)
                  .fontColor(INK_TEXT_SECONDARY)
                  .textAlign(TextAlign.Center)
                  .width('100%')
              } else {
                Text(L('If your computer asks to compare a code: %@', this.activeJoinVerification))
                  .fontSize(12.5)
                  .lineHeight(18)
                  .fontColor(INK_TEXT_TERTIARY)
                  .textAlign(TextAlign.Center)
                  .width('100%')
                  .padding({ top: 6, left: 12, right: 12 })
              }
            } else {
              if (this.joinInviteKey.length > 0) {
                Column() {
                  InkInfoRowView({
                    symbolName: 'laptopcomputer',
                    title: this.joinComputerName.length > 0 ? this.joinComputerName : this.serverDisplayHost,
                    detail: L('You scanned its QR code'),
                  })
                }
                .width('100%')
                .backgroundColor(INK_SURFACE)
                .borderRadius(26)
                .border({ width: 0.5, color: INK_HAIRLINE })
              }

              if (this.learnExpanded) {
                Column() {
                  InkInfoRowView({
                    symbolName: 'key',
                    title: L('This iPhone creates a management key'),
                    detail: L('In its Secure Enclave; it can’t be exported'),
                  })
                  Divider().color(INK_HAIRLINE).strokeWidth(0.5).margin({ left: 56 })
                  InkInfoRowView({
                    symbolName: 'faceid',
                    title: L('Face ID signs the join request'),
                    detail: L('Proves it comes from this iPhone; %@ can’t pretend to be it', this.serverDisplayHost),
                  })
                  Divider().color(INK_HAIRLINE).strokeWidth(0.5).margin({ left: 56 })
                  InkInfoRowView({
                    symbolName: 'checkmark.shield',
                    title:
                      this.joinInviteKey.length > 0
                        ? L('Approve on your computer')
                        : L('Check and approve on your other device'),
                    detail:
                      this.joinInviteKey.length > 0
                        ? L('The QR code already checked it’s this iPhone')
                        : L('If both show the same code, it’s this iPhone'),
                  })
                }
                .width('100%')
                .backgroundColor(INK_SURFACE)
                .borderRadius(26)
                .border({ width: 0.5, color: INK_HAIRLINE })
              }
            }
          }
          .width('100%')
          .padding({ left: 20, right: 20, top: 10, bottom: 20 })
        }
        .layoutWeight(1)
        .width('100%')
        .align(Alignment.Top)

        Column({ space: 8 }) {
          if (this.activeJoinCode.length > 0) {
            Row({ space: 8 }) {
              MovingMarkView({ sizeVp: 18, motion: 'seq', isDark: true })
              Text(L('Waiting for approval…'))
                .fontSize(14.5)
                .fontColor(INK_TEXT_SECONDARY)
            }
            .width('100%')
            .justifyContent(FlexAlign.Center)
            .padding({ top: 10, bottom: 10 })
          } else {
            if (this.errorMsg.length > 0) {
              Text(this.errorMsg)
                .fontSize(12.5)
                .fontColor(INK_RED)
                .textAlign(TextAlign.Center)
                .width('100%')
            }

            this.renderInkPrimaryButton('faceid', L('Join with Face ID'), 'start_join')

            Text(this.learnExpanded ? L('Show Less') : L('How Joining Works'))
              .fontSize(15)
              .fontWeight(FontWeight.Medium)
              .fontColor(INK_ACCENT)
              .textAlign(TextAlign.Center)
              .width('100%')
              .padding({ top: 6, bottom: 2 })
              .onClick(() => {
                triggerLightHaptic();
                this.learnExpanded = !this.learnExpanded;
              })
          }

          if (this.joinInviteKey.length === 0) {
            Text(L('No other device?'))
              .fontSize(14)
              .fontColor(INK_ACCENT)
              .textAlign(TextAlign.Center)
              .width('100%')
              .padding({ top: 4, bottom: 6 })
              .onClick(() => {
                triggerLightHaptic();
                this.noOtherDeviceOpen = true;
              })
          }
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 10, bottom: 12 })
      }
      .width('100%')
      .height('100%')
      .constraintSize({ maxWidth: 560 })
    }
    .width('100%')
    .height('100%')
    .alignItems(HorizontalAlign.Center)
  }

  @Builder
  renderDigitsStep() {
    Column() {
      Column() {
        this.renderInkTopBar(
          true,
          () => {
            this.cancelActiveJoin();
          },
          'none'
        )

        Scroll() {
          Column({ space: 20 }) {
            Text(this.digitsHeaderTitle())
              .fontSize(27)
              .lineHeight(33)
              .fontWeight(FontWeight.Bold)
              .fontColor(INK_TEXT)
              .width('100%')

            InkJoinDiagramCardView({
              serverHost: this.serverDisplayHost,
              approverName: this.approvedByLabel,
              approved: true,
            })

            Stack({ alignContent: Alignment.Center }) {
              Row({ space: 14 }) {
                this.renderDigitBox(0)
                this.renderDigitBox(1)
              }
              .justifyContent(FlexAlign.Center)

              TextInput({ text: this.matchDigits })
                .id('onboarding-digits-input')
                .defaultFocus(true)
                .width(166)
                .height(94)
                .maxLength(2)
                .type(InputType.Number)
                .caretColor('transparent')
                .backgroundColor('transparent')
                .opacity(0.01)
                .onChange((v: string) => {
                  this.onDigitsChanged(v);
                })
            }
            .width('100%')
            .padding({ top: 4 })
            .onClick(() => {
              focusControl.requestFocus('onboarding-digits-input');
            })

            if (this.errorMsg.length > 0) {
              Text(this.errorMsg)
                .fontSize(12.5)
                .fontColor(INK_RED)
                .textAlign(TextAlign.Center)
                .width('100%')
            }
            if (this.busy) {
              MovingMarkView({ sizeVp: 22, motion: 'seq', isDark: true })
            }
          }
          .width('100%')
          .padding({ left: 20, right: 20, top: 10, bottom: 28 })
          .alignItems(HorizontalAlign.Center)
        }
        .layoutWeight(1)
        .width('100%')
        .align(Alignment.Top)
      }
      .width('100%')
      .height('100%')
      .constraintSize({ maxWidth: 560 })
    }
    .width('100%')
    .height('100%')
    .alignItems(HorizontalAlign.Center)
  }

  @Builder
  renderDigitBox(slotIndex: number) {
    Row() {
      Text(this.digitAt(slotIndex))
        .fontFamily('monospace')
        .fontSize(46)
        .fontWeight(FontWeight.Medium)
        .fontFeature('"tnum" 1')
        .fontColor(INK_TEXT)
    }
    .width(76)
    .height(94)
    .borderRadius(22)
    .backgroundColor(INK_SURFACE)
    .border({
      width: this.matchDigits.length === slotIndex ? 2 : 0.5,
      color: this.matchDigits.length === slotIndex ? INK_ACCENT : INK_HAIRLINE,
    })
    .justifyContent(FlexAlign.Center)
  }

  @Builder
  renderJoinedStep() {
    Column({ space: 18 }) {
      Stack({ alignContent: Alignment.Center }) {
        Row()
          .width(124)
          .height(124)
          .borderRadius(62)
          .border({ width: 1.2, color: '#2E34D399' })

        Row()
          .width(92)
          .height(92)
          .borderRadius(46)
          .border({ width: 1.5, color: '#5934D399' })

        Row() {
          HermeshSymbol({
            name: 'checkmark',
            sizeVp: 30,
            color: '#FFFFFF',
            strokeWidth: 2.6,
          })
        }
        .width(64)
        .height(64)
        .borderRadius(32)
        .backgroundColor(INK_GREEN)
        .justifyContent(FlexAlign.Center)
      }
      .width(128)
      .height(128)

      Text(L('Joined'))
        .fontSize(32)
        .fontWeight(FontWeight.Bold)
        .fontColor(INK_TEXT)
    }
    .width('100%')
    .height('100%')
    .justifyContent(FlexAlign.Center)
    .alignItems(HorizontalAlign.Center)
  }

  @Builder
  renderNotificationsStep() {
    Column() {
      Column() {
        this.renderInkTopBar(false, () => {}, 'guided_check')

        Scroll() {
          Column({ space: 18 }) {
            Text(L('Turn on notifications'))
              .fontSize(28)
              .lineHeight(34)
              .fontWeight(FontWeight.Bold)
              .fontColor(INK_TEXT)
              .width('100%')

            this.renderLockScreenPreview()

            Row({ space: 6 }) {
              HermeshSymbol({
                name: 'lock',
                sizeVp: 13,
                color: INK_TEXT_SECONDARY,
              })
              Text(L('Notifications are end-to-end encrypted; the server can’t read them'))
                .fontSize(12.5)
                .lineHeight(17.5)
                .fontColor(INK_TEXT_SECONDARY)
                .textAlign(TextAlign.Center)
            }
            .width('100%')
            .justifyContent(FlexAlign.Center)
            .padding({ left: 8, right: 8 })
          }
          .width('100%')
          .padding({ left: 20, right: 20, top: 8, bottom: 20 })
        }
        .layoutWeight(1)
        .width('100%')
        .align(Alignment.Top)

        Column({ space: 8 }) {
          this.renderInkPrimaryButton('', L('Turn On Notifications'), 'notifications_on')

          Text(L('Not Now'))
            .fontSize(15)
            .fontWeight(FontWeight.Medium)
            .fontColor(INK_ACCENT)
            .textAlign(TextAlign.Center)
            .width('100%')
            .padding({ top: 8, bottom: 6 })
            .onClick(() => {
              if (this.busy) return;
              triggerLightHaptic();
              this.finishOnboarding();
            })
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 10, bottom: 12 })
      }
      .width('100%')
      .height('100%')
      .constraintSize({ maxWidth: 560 })
    }
    .width('100%')
    .height('100%')
    .alignItems(HorizontalAlign.Center)
  }

  @Builder
  renderLockScreenPreview() {
    Stack({ alignContent: Alignment.Top }) {
      LockScreenAuroraWallpaperView()

      Column({ space: 8 }) {
        Text(formatTodayLockDate())
          .fontSize(13.5)
          .fontWeight(FontWeight.Medium)
          .fontColor('#E6FFFFFF')

        Text(formatClockHoursMinutes())
          .fontSize(54)
          .fontWeight(FontWeight.Bold)
          .fontFeature('"tnum" 1')
          .fontColor('#FFFFFF')
          .padding({ bottom: 6 })

        ForEach(
          this.lockScreenNotices(),
          (item: LockNoticeItemSpec) => {
            Row({ space: 10 }) {
              Row() {
                HermeshMarkView({ sizeVp: 24, isDark: false })
              }
              .width(34)
              .height(34)
              .borderRadius(9)
              .backgroundColor('#FFFFFF')
              .justifyContent(FlexAlign.Center)

              Column({ space: 2 }) {
                Row() {
                  Text('Hermesh')
                    .fontSize(11.5)
                    .fontColor('#B3FFFFFF')
                  Blank()
                  Text(item.when)
                    .fontSize(11.5)
                    .fontColor('#B3FFFFFF')
                }
                .width('100%')

                Text(item.title)
                  .fontSize(13.5)
                  .fontWeight(FontWeight.Bold)
                  .fontColor('#FFFFFF')
                Text(item.body)
                  .fontSize(13)
                  .lineHeight(17.5)
                  .fontColor('#EBFFFFFF')

                if (item.hasActions) {
                  Row({ space: 6 }) {
                    Text(L('Delete'))
                      .fontSize(12)
                      .fontWeight(FontWeight.Bold)
                      .fontColor('#FFFFFF')
                      .padding({ left: 14, right: 14, top: 5, bottom: 5 })
                      .backgroundColor('#33FFFFFF')
                      .borderRadius(14)

                    Text(L('Keep'))
                      .fontSize(12)
                      .fontWeight(FontWeight.Bold)
                      .fontColor('#FFFFFF')
                      .padding({ left: 14, right: 14, top: 5, bottom: 5 })
                      .backgroundColor('#33FFFFFF')
                      .borderRadius(14)
                  }
                  .padding({ top: 5 })
                }
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)
            }
            .width('100%')
            .alignItems(VerticalAlign.Top)
            .padding({ left: 13, right: 13, top: 11, bottom: 11 })
            .backgroundColor('#33101526')
            .backdropBlur(20)
            .borderRadius(22)
            .border({ width: 0.5, color: '#2EFFFFFF' })
          },
          (item: LockNoticeItemSpec) => `lock-n-${item.id}`
        )
      }
      .width('100%')
      .padding({ left: 11, right: 11, top: 16, bottom: 12 })
      .alignItems(HorizontalAlign.Center)
    }
    .width('100%')
    .borderRadius(30)
    .clip(true)
    .border({ width: 0.5, color: '#2EFFFFFF' })
  }

  @Builder
  renderNoOtherDeviceModal() {
    Column() {
      Column({ space: 14 }) {
        Text(L('Can’t join'))
          .fontSize(18)
          .fontWeight(FontWeight.Bold)
          .fontColor(INK_TEXT)
        Text(L('You can only set up again on this iPhone; your machines and agents then need pairing again.'))
          .fontSize(14)
          .lineHeight(20)
          .fontColor(INK_TEXT_SECONDARY)
        Button(L('OK'))
          .width('100%')
          .height(44)
          .fontSize(15)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(INK_SURFACE_ELEVATED)
          .fontColor(INK_TEXT)
          .borderRadius(22)
          .onClick(() => {
            triggerLightHaptic();
            this.noOtherDeviceOpen = false;
          })
      }
      .width('88%')
      .constraintSize({ maxWidth: 380 })
      .padding(20)
      .backgroundColor(INK_SURFACE)
      .borderRadius(26)
      .border({ width: 0.5, color: INK_HAIRLINE })
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#99000000')
    .justifyContent(FlexAlign.Center)
  }

  @Builder
  renderInkPrimaryButton(symbolName: string, label: string, actionId: string) {
    Button({ type: ButtonType.Capsule }) {
      Row({ space: 8 }) {
        if (this.resolvedPrimaryActionSymbol(actionId, symbolName).length > 0) {
          HermeshSymbol({
            name: this.resolvedPrimaryActionSymbol(actionId, symbolName),
            sizeVp: 18,
            color: INK_CTA_FG,
            strokeWidth: 1.9,
          })
        }
        Text(label)
          .fontSize(16.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(INK_CTA_FG)
      }
      .justifyContent(FlexAlign.Center)
    }
    .width('100%')
    .height(50)
    .enabled(this.isInkActionEnabled(actionId))
    .opacity(this.isInkActionEnabled(actionId) ? 1.0 : 0.55)
    .backgroundColor(INK_CTA_BG)
    .borderRadius(25)
    .shadow(
      this.isInkActionEnabled(actionId)
        ? { radius: 26, color: '#382F6BF0', offsetX: 0, offsetY: 8 }
        : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
    )
    .onClick(() => {
      triggerLightHaptic();
      this.triggerInkAction(actionId);
    })
  }

  @Builder
  renderInkSecondaryButton(symbolName: string, label: string, actionId: string) {
    Button({ type: ButtonType.Capsule }) {
      Row({ space: 8 }) {
        if (symbolName.length > 0) {
          HermeshSymbol({
            name: symbolName,
            sizeVp: 18,
            color: '#EBFFFFFF',
            strokeWidth: 1.85,
          })
        }
        Text(label)
          .fontSize(16.5)
          .fontWeight(FontWeight.Medium)
          .fontColor('#EBFFFFFF')
      }
      .justifyContent(FlexAlign.Center)
    }
    .width('100%')
    .height(50)
    .enabled(this.isInkActionEnabled(actionId))
    .opacity(this.isInkActionEnabled(actionId) ? 1.0 : 0.45)
    .backgroundColor('#14FFFFFF')
    .borderRadius(25)
    .border({ width: 0.5, color: '#22FFFFFF' })
    .onClick(() => {
      triggerLightHaptic();
      this.triggerInkAction(actionId);
    })
  }

  @Builder
  renderInkTopBar(showBack: boolean, onBack: () => void, progressMode: string) {
    Row({ space: 14 }) {
      if (showBack) {
        Button({ type: ButtonType.Capsule }) {
          HermeshSymbol({
            name: 'chevron.left',
            sizeVp: 15,
            color: INK_TEXT,
            strokeWidth: 2.1,
          })
        }
        .width(30)
        .height(30)
        .padding(0)
        .borderRadius(15)
        .backgroundColor('#14FFFFFF')
        .border({ width: 0.5, color: '#22FFFFFF' })
        .onClick(() => {
          triggerLightHaptic();
          onBack();
        })
      } else {
        Row().width(30).height(30)
      }

      if (this.shouldShowInkProgress(progressMode)) {
        Stack({ alignContent: Alignment.Start }) {
          Row().width('100%').height(5).borderRadius(2.5).backgroundColor('#1FFFFFFF')
          Row()
            .width('25%')
            .height(5)
            .borderRadius(2.5)
            .linearGradient({
              direction: GradientDirection.Right,
              colors: [
                ['#0891B2', 0.0],
                ['#2F6BF0', 0.5],
                ['#6D3CF0', 1.0],
              ],
            })
        }
        .layoutWeight(1)

        Row().width(30).height(30)
      } else {
        Blank()
      }
    }
    .width('100%')
    .height(52)
    .padding({ left: 16, right: 16 })
  }

  @Builder
  renderStepNumberBadge(numText: string) {
    Row() {
      Text(numText)
        .fontSize(12.5)
        .fontWeight(FontWeight.Bold)
        .fontColor(INK_ACCENT)
    }
    .width(24)
    .height(24)
    .borderRadius(12)
    .backgroundColor(INK_ACCENT_SOFT)
    .justifyContent(FlexAlign.Center)
  }
}

@Component
export struct PostSetupGuideView {
  @Prop @Watch('onWorldChanged') world: WorldSnapshotDto = AppStore.instance.world;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State guideActive: boolean = AppStore.instance.guideState === 'on';
  @State currentStep: string = ''; // 'computer' | 'mac' | 'linux' | 'agents:<machineId>' | 'connect' | 'try:<clientId>'
  @State selectedPersonalAgent: string = 'Claude Code';
  @State rescanning: boolean = false;
  @State approvingCode: string = '';
  @State firstSessionAnswerText: string = '';
  @State routeStack: Array<AppRouteEntry> = AppStore.instance.routeStack;
  @State copiedTag: string = '';

  private knownMachineIds: Array<string> = [];
  private knownClientIds: Array<string> = [];
  private autoScannedMachines: Array<string> = [];
  private watchedFirstSessionId: string = '';
  private firstSessionStream: StreamHandle | null = null;
  private unsubscribeStore: (() => void) | null = null;
  private copiedTimerId: number = -1;

  aboutToAppear(): void {
    this.syncGuideFromStore();
    this.unsubscribeStore = AppStore.instance.subscribe(() => {
      this.syncGuideFromStore();
    });
  }

  aboutToDisappear(): void {
    this.closeFirstSessionStream();
    if (this.unsubscribeStore !== null) {
      this.unsubscribeStore();
      this.unsubscribeStore = null;
    }
    if (this.copiedTimerId >= 0) {
      clearTimeout(this.copiedTimerId);
      this.copiedTimerId = -1;
    }
  }

  onWorldChanged(): void {
    if (this.guideActive) {
      this.evaluateLiveWatchers();
    }
  }

  private closeFirstSessionStream(): void {
    if (this.firstSessionStream !== null) {
      this.firstSessionStream.close();
      this.firstSessionStream = null;
    }
    this.watchedFirstSessionId = '';
  }

  private syncGuideFromStore(): void {
    const active: boolean = AppStore.instance.guideState === 'on';
    this.guideActive = active;
    this.routeStack = AppStore.instance.routeStack;
    if (!active) {
      this.closeFirstSessionStream();
      return;
    }
    const saved: string = AppStore.instance.guideStep;
    if (this.isValidSavedStep(saved)) {
      if (this.currentStep !== saved) {
        this.currentStep = saved;
      }
    } else if (this.currentStep.length === 0) {
      const initial: string = this.computeInitialGuideStep();
      this.currentStep = initial;
      AppStore.instance.setGuideState('on', initial);
    }
    this.evaluateLiveWatchers();
  }

  private isValidSavedStep(step: string): boolean {
    if (
      step === 'computer' ||
      step === 'mac' ||
      step === 'linux' ||
      step === 'agents' ||
      step === 'connect' ||
      step === 'try'
    ) {
      return true;
    }
    return (step.startsWith('agents:') && step.length > 7) || (step.startsWith('try:') && step.length > 4);
  }

  private computeInitialGuideStep(): string {
    if (this.world.machines.length === 0) return 'computer';
    if (this.world.projects.length === 0) return `agents:${this.world.machines[0].machineId}`;
    for (let i: number = 0; i < this.world.clients.length; i++) {
      if (!this.world.clients[i].revoked) return `try:${this.world.clients[i].clientId}`;
    }
    return 'connect';
  }

  private snapshotKnownMachines(): void {
    const ids: Array<string> = [];
    for (let i: number = 0; i < this.world.machines.length; i++) {
      ids.push(this.world.machines[i].machineId);
    }
    this.knownMachineIds = ids;
  }

  private snapshotKnownClients(): void {
    const ids: Array<string> = [];
    for (let i: number = 0; i < this.world.clients.length; i++) {
      if (!this.world.clients[i].revoked) ids.push(this.world.clients[i].clientId);
    }
    this.knownClientIds = ids;
  }

  private navigateToStep(nextStep: string, snapshotExisting: boolean = false): void {
    if (snapshotExisting) {
      if (nextStep === 'mac' || nextStep === 'linux') {
        this.snapshotKnownMachines();
      } else if (nextStep === 'connect') {
        this.snapshotKnownClients();
      }
    }
    if (!nextStep.startsWith('try')) {
      this.closeFirstSessionStream();
      this.firstSessionAnswerText = '';
    }
    this.currentStep = nextStep;
    AppStore.instance.setGuideState('on', nextStep);
    this.evaluateLiveWatchers();
  }

  private deferGuideLater(): void {
    triggerLightHaptic();
    this.closeFirstSessionStream();
    AppStore.instance.setGuideState('later', '');
  }

  private finishGuideDone(): void {
    triggerLightHaptic();
    this.closeFirstSessionStream();
    AppStore.instance.setGuideState('done', '');
  }

  private guideTextForTag(tag: string): string {
    if (tag === 'mac_link') return MAC_DOWNLOAD_URL;
    if (tag === 'linux_cmd') return this.linuxInstallCommand();
    if (tag === 'connect_cli') return this.cliConnectPrompt();
    return this.firstTaskPromptText();
  }

  private handleGuideCopy(tag: string): void {
    copyTextToClipboard(this.guideTextForTag(tag));
    this.copiedTag = tag;
    AppStore.instance.showToast(L('Copied'));
    if (this.copiedTimerId >= 0) clearTimeout(this.copiedTimerId);
    this.copiedTimerId = setTimeout(() => {
      this.copiedTimerId = -1;
      this.copiedTag = '';
    }, 1600);
  }

  private handleGuideShare(tag: string): void {
    shareTextOrUrl(this.guideTextForTag(tag));
  }

  private shouldShowGuideBack(backMode: string): boolean {
    if (backMode === 'always') return true;
    if (backMode === 'if_machine') return this.primaryMachineId().length > 0;
    return false;
  }

  private stepKind(): string {
    if (this.currentStep === 'agents' || this.currentStep.startsWith('agents:')) return 'agents';
    if (this.currentStep === 'try' || this.currentStep.startsWith('try:')) return 'try';
    return this.currentStep;
  }

  private guidePartIndex(): number {
    const kind: string = this.stepKind();
    if (kind === 'computer' || kind === 'mac' || kind === 'linux') return 1;
    if (kind === 'agents') return 2;
    return 3;
  }

  private guideProgressPercent(): string {
    const idx: number = this.guidePartIndex();
    if (idx === 1) return '50%';
    if (idx === 2) return '75%';
    return '100%';
  }

  private resolvedMachineId(): string {
    if (this.currentStep.startsWith('agents:')) {
      const target: string = this.currentStep.slice(7);
      if (this.findMachine(target) !== null) return target;
    }
    return this.world.machines.length > 0 ? this.world.machines[0].machineId : '';
  }

  private resolvedClientId(): string {
    if (this.currentStep.startsWith('try:')) {
      const target: string = this.currentStep.slice(4);
      if (target.length > 0) return target;
    }
    for (let i: number = 0; i < this.world.clients.length; i++) {
      if (!this.world.clients[i].revoked) return this.world.clients[i].clientId;
    }
    return '';
  }

  private evaluateLiveWatchers(): void {
    const kind: string = this.stepKind();
    if (kind === 'mac' || kind === 'linux') {
      for (let i: number = 0; i < this.world.machines.length; i++) {
        const mId: string = this.world.machines[i].machineId;
        if (this.knownMachineIds.indexOf(mId) < 0) {
          this.navigateToStep(`agents:${mId}`, false);
          return;
        }
      }
    } else if (kind === 'agents') {
      this.maybeAutoScanAgents(this.resolvedMachineId());
    } else if (kind === 'connect') {
      for (let i: number = 0; i < this.world.clients.length; i++) {
        const c: ClientGrantDto = this.world.clients[i];
        if (!c.revoked && this.knownClientIds.indexOf(c.clientId) < 0) {
          this.navigateToStep(`try:${c.clientId}`, false);
          return;
        }
      }
    } else if (kind === 'try') {
      this.ensureFirstSessionWatched(this.resolvedClientId());
    }
  }

  private ensureFirstSessionWatched(clientId: string): void {
    const s: SessionCardDto | null = this.firstClientSession(clientId);
    const eng = AppStore.instance.getEngine();
    if (s === null || eng === null || this.watchedFirstSessionId === s.sessionId) return;
    this.closeFirstSessionStream();
    this.watchedFirstSessionId = s.sessionId;
    this.firstSessionAnswerText = '';
    this.firstSessionStream = eng.subscribeSessionDetail(
      s.machineId,
      s.sessionId,
      (detail: SessionDetailDto) => {
        for (let i: number = detail.rows.length - 1; i >= 0; i--) {
          if (detail.rows[i].kind === 'agent' && detail.rows[i].text.trim().length > 0) {
            this.firstSessionAnswerText = stripInlineMarkdown(detail.rows[i].text.trim());
            break;
          }
        }
      }
    );
  }

  private matchingPairingsForCurrentStep(): Array<PairingDto> {
    const kind: string = this.stepKind();
    const out: Array<PairingDto> = [];
    for (let i: number = 0; i < this.world.pairings.length; i++) {
      const p: PairingDto = this.world.pairings[i];
      if (kind === 'mac' && (p.kind === 'machine' || p.kind === 'device')) {
        out.push(p);
      } else if (kind === 'linux' && p.kind === 'machine') {
        out.push(p);
      } else if (kind === 'connect' && p.kind === 'client') {
        out.push(p);
      }
    }
    return out;
  }

  private async handleInlineApprovePairing(p: PairingDto): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.approvingCode.length > 0) return;
    this.approvingCode = p.code;
    try {
      const fallbackLabel: string = p.label.length > 0 ? p.label : this.selectedPersonalAgent;
      await eng.approvePairing(p.code, p.kind, fallbackLabel);
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.approvingCode = '';
    }
  }

  private maybeAutoScanAgents(machineId: string): void {
    if (machineId.length === 0 || this.autoScannedMachines.indexOf(machineId) >= 0) return;
    const m: MachineDto | null = this.findMachine(machineId);
    if (m !== null && m.online && m.agents.length === 0) {
      this.autoScannedMachines.push(machineId);
      this.triggerRescanAgents(machineId);
    }
  }

  private handleRescanTap(): void {
    const mId: string = this.resolvedMachineId();
    if (!this.isMachineOnline(mId) || this.rescanning) return;
    triggerLightHaptic();
    this.triggerRescanAgents(mId);
  }

  private openMachineAgentRoute(agentName: string): void {
    triggerLightHaptic();
    const r: AppRouteEntry = createRouteEntry('MachineAgent', agentName, this.resolvedMachineId());
    r.providerId = agentName;
    AppStore.instance.pushRoute(r);
  }

  private async triggerRescanAgents(machineId: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.rescanning || machineId.length === 0) return;
    this.rescanning = true;
    try {
      await eng.checkMachineAgents(machineId);
    } catch {
      // Best-effort agent check
    } finally {
      this.rescanning = false;
    }
  }

  private findMachine(machineId: string): MachineDto | null {
    for (let i: number = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === machineId) return this.world.machines[i];
    }
    return null;
  }

  private isMachineOnline(machineId: string): boolean {
    const m: MachineDto | null = this.findMachine(machineId);
    return m !== null && m.online;
  }

  private machineNameFor(machineId: string): string {
    const m: MachineDto | null = this.findMachine(machineId);
    if (m !== null && m.name.length > 0) return m.name;
    return machineId.length > 0 ? machineId.slice(0, 12) : 'Mac';
  }

  private agentSortRank(agentName: string): number {
    if (agentName === 'claude') return 0;
    if (agentName === 'codex') return 1;
    return 2;
  }

  private installedAgentsFor(machineId: string): Array<AgentProviderDto> {
    const m: MachineDto | null = this.findMachine(machineId);
    if (m === null) return [];
    const list: Array<AgentProviderDto> = [];
    for (let i: number = 0; i < m.agents.length; i++) {
      if (m.agents[i].available) list.push(m.agents[i]);
    }
    list.sort((a: AgentProviderDto, b: AgentProviderDto): number => {
      if (a.loggedIn !== b.loggedIn) {
        return a.loggedIn ? -1 : 1;
      }
      const rA: number = this.agentSortRank(a.name);
      const rB: number = this.agentSortRank(b.name);
      if (rA !== rB) {
        return rA - rB;
      }
      const tA: string = a.title.length > 0 ? a.title : codingAgentTitle(a.name);
      const tB: string = b.title.length > 0 ? b.title : codingAgentTitle(b.name);
      return tA.localeCompare(tB);
    });
    return list;
  }

  private remainingSupportedAgents(machineId: string): Array<string> {
    const found: Array<AgentProviderDto> = this.installedAgentsFor(machineId);
    const out: Array<string> = [];
    for (let i: number = 0; i < SUPPORTED_CODING_AGENT_IDS.length; i++) {
      const id: string = SUPPORTED_CODING_AGENT_IDS[i];
      let exists: boolean = false;
      for (let j: number = 0; j < found.length; j++) {
        if (found[j].name === id) {
          exists = true;
          break;
        }
      }
      if (!exists) out.push(id);
    }
    return out;
  }

  private remainingSupportedAgentRows(machineId: string): Array<Array<string>> {
    return chunkAgentGridRows(this.remainingSupportedAgents(machineId), 5);
  }

  private linuxInstallCommand(): string {
    if (this.world.status.hosted || this.world.status.connectAddress.length === 0) return LINUX_INSTALL_CMD;
    return `${LINUX_INSTALL_CMD} -s -- ${this.world.status.connectAddress}`;
  }

  private cliConnectPrompt(): string {
    return L(
      'Please connect yourself to my computer (Hermesh):\n1. Install: curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh -s -- --cli\n2. Sign in: ~/.local/bin/hermesh auth login %@ --name "%@"\n3. Tell me the verification code shown on screen. Once I confirm it on my iPhone, you’re ready.\nThen use hermesh project list to see the projects you can use, hermesh session start --project <project> --prompt "…" to start working, and hermesh --help for every command.\nIf you can’t run commands, or can’t keep what you install for next time, tell me instead of connecting another way.',
      this.world.status.connectAddress,
      this.selectedPersonalAgent
    );
  }

  private clientNameFor(clientId: string): string {
    for (let i: number = 0; i < this.world.clients.length; i++) {
      if (this.world.clients[i].clientId === clientId && this.world.clients[i].label.length > 0) {
        return this.world.clients[i].label;
      }
    }
    return this.selectedPersonalAgent;
  }

  private hasSettledFirstClientSession(clientId: string): boolean {
    const hit: SessionCardDto | null = this.firstClientSession(clientId);
    return hit !== null && !this.isSessionActive(hit);
  }

  private firstTaskPromptText(): string {
    let readyAgent: string = L('a coding agent');
    for (let i: number = 0; i < this.world.machines.length; i++) {
      const agents: Array<AgentProviderDto> = this.world.machines[i].agents;
      for (let j: number = 0; j < agents.length; j++) {
        if (agents[j].available && agents[j].loggedIn) {
          readyAgent = agents[j].title.length > 0 ? agents[j].title : codingAgentTitle(agents[j].name);
          break;
        }
      }
      if (readyAgent !== L('a coding agent')) break;
    }
    if (this.world.projects.length > 0) {
      return L('Use Hermesh to have %@ say hello to me in the %@ project.', readyAgent, this.world.projects[0].projectId);
    }
    return L('Use Hermesh to have %@ say hello to me.', readyAgent);
  }

  private firstClientSession(clientId: string): SessionCardDto | null {
    let found: SessionCardDto | null = null;
    for (let i: number = 0; i < this.world.sessions.length; i++) {
      const s: SessionCardDto = this.world.sessions[i];
      if (!s.isHer && (clientId.length === 0 || s.createdBy === clientId)) {
        if (found === null || s.updatedAtSec < found.updatedAtSec) {
          found = s;
        }
      }
    }
    return found;
  }

  private firstClientSessionList(clientId: string): Array<SessionCardDto> {
    const hit: SessionCardDto | null = this.firstClientSession(clientId);
    return hit !== null ? [hit] : [];
  }

  private isSessionActive(s: SessionCardDto): boolean {
    return s.status === 'running';
  }

  private primaryMachineId(): string {
    return this.world.machines.length > 0 ? this.world.machines[0].machineId : '';
  }

  build() {
    if (!this.guideActive) {
      Column().width(0).height(0)
    } else if (this.routeStack.length > 0) {
      ForEach(
        [this.routeStack[this.routeStack.length - 1]],
        (topRoute: AppRouteEntry) => {
          EnvironmentsGrantsRouteView({
            routeKind: topRoute.kind,
            route: topRoute,
            world: this.world,
            isDemo: false,
            darkMode: this.palette.isDark,
            palette: this.palette,
          })
        },
        (r: AppRouteEntry) =>
          `guide-pushed-${this.routeStack.length}-${r.kind}-${r.id}-${r.machineId}-${r.providerId}`
      )
    } else {
      Column() {
        Column() {
          this.renderCurrentGuideTopBar()

          Scroll() {
            Column({ space: 16 }) {
              if (this.stepKind() === 'computer') {
                this.renderComputerStep()
              } else if (this.stepKind() === 'mac') {
                this.renderMacStep()
              } else if (this.stepKind() === 'linux') {
                this.renderLinuxStep()
              } else if (this.stepKind() === 'agents') {
                this.renderAgentsStep()
              } else if (this.stepKind() === 'connect') {
                this.renderConnectStep()
              } else {
                this.renderTryStep()
              }
            }
            .width('100%')
            .padding({ left: 20, right: 20, top: 8, bottom: 20 })
          }
          .layoutWeight(1)
          .width('100%')
          .align(Alignment.Top)

          this.renderCurrentGuideFooter()
        }
        .width('100%')
        .height('100%')
        .constraintSize({ maxWidth: 560 })
      }
      .width('100%')
      .height('100%')
      .backgroundColor(this.palette.bg)
      .alignItems(HorizontalAlign.Center)
    }
  }

  @Builder
  renderCurrentGuideTopBar() {
    if (this.stepKind() === 'mac' || this.stepKind() === 'linux') {
      this.renderGuideTopBar(
        'always',
        () => {
          this.navigateToStep('computer', false);
        },
        true
      )
    } else if (this.stepKind() === 'agents') {
      this.renderGuideTopBar(
        'always',
        () => {
          this.navigateToStep('computer', false);
        },
        false
      )
    } else if (this.stepKind() === 'connect') {
      this.renderGuideTopBar(
        'if_machine',
        () => {
          if (this.primaryMachineId().length > 0) {
            this.navigateToStep(`agents:${this.primaryMachineId()}`, false);
          }
        },
        true
      )
    } else {
      this.renderGuideTopBar('none', () => {}, false)
    }
  }

  @Builder
  renderGuideTopBar(backMode: string, onBack: () => void, showLater: boolean) {
    Row({ space: 14 }) {
      if (this.shouldShowGuideBack(backMode)) {
        Button({ type: ButtonType.Capsule }) {
          HermeshSymbol({
            name: 'chevron.left',
            sizeVp: 15,
            color: this.palette.ink,
            strokeWidth: 2.1,
          })
        }
        .width(30)
        .height(30)
        .padding(0)
        .borderRadius(15)
        .backgroundColor(this.palette.surfaceElevated)
        .border({ width: 0.5, color: this.palette.borderSubtle })
        .onClick(() => {
          triggerLightHaptic();
          onBack();
        })
      } else {
        Row().width(44).height(30)
      }

      Stack({ alignContent: Alignment.Start }) {
        Row().width('100%').height(5).borderRadius(2.5).backgroundColor(this.palette.fill2)
        Row()
          .width(this.guideProgressPercent())
          .height(5)
          .borderRadius(2.5)
          .backgroundColor(this.palette.brandAccent)
      }
      .layoutWeight(1)

      if (showLater) {
        Text(L('Later'))
          .fontSize(15)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.brandAccent)
          .textAlign(TextAlign.End)
          .constraintSize({ minWidth: 44 })
          .onClick(() => {
            this.deferGuideLater();
          })
      } else {
        Row().width(44).height(30)
      }
    }
    .width('100%')
    .height(52)
    .padding({ left: 16, right: 16 })
  }

  @Builder
  renderCurrentGuideFooter() {
    Column({ space: 8 }) {
      if (this.stepKind() === 'computer') {
        Text(L('Set Up Later'))
          .fontSize(15)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.brandAccent)
          .textAlign(TextAlign.Center)
          .width('100%')
          .padding({ top: 8, bottom: 6 })
          .onClick(() => {
            this.deferGuideLater();
          })
      } else if (this.stepKind() === 'mac') {
        Row({ space: 8 }) {
          MovingMarkView({ sizeVp: 18, motion: 'seq', isDark: this.palette.isDark })
          Text(L('Waiting for your Mac to sign in…'))
            .fontSize(14)
            .fontColor(this.palette.inkSecondary)
        }
        .width('100%')
        .justifyContent(FlexAlign.Center)
        .padding({ top: 10, bottom: 8 })
      } else if (this.stepKind() === 'linux') {
        if (this.world.status.hosted) {
          Button({ type: ButtonType.Capsule }) {
            Row({ space: 8 }) {
              HermeshSymbol({
                name: 'qrcode.viewfinder',
                sizeVp: 18,
                color: '#FFFFFF',
                strokeWidth: 1.9,
              })
              Text(L('Scan the QR Code'))
                .fontSize(16)
                .fontWeight(FontWeight.Medium)
                .fontColor('#FFFFFF')
            }
            .justifyContent(FlexAlign.Center)
          }
          .width('100%')
          .height(50)
          .backgroundColor(this.palette.brandAccent)
          .borderRadius(25)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.scanAndRouteQr();
          })
        } else {
          Row({ space: 8 }) {
            MovingMarkView({ sizeVp: 18, motion: 'seq', isDark: this.palette.isDark })
            Text(L('Waiting for that machine to connect…'))
              .fontSize(14)
              .fontColor(this.palette.inkSecondary)
          }
          .width('100%')
          .justifyContent(FlexAlign.Center)
          .padding({ top: 8, bottom: 6 })
        }

        Text(L('Enter the Pairing Code…'))
          .fontSize(15)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.brandAccent)
          .textAlign(TextAlign.Center)
          .width('100%')
          .padding({ top: 6, bottom: 4 })
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.openSheet(createSheetEntry('EnterCode'));
          })
      } else if (this.stepKind() === 'agents') {
        Button(L('Continue'))
          .width('100%')
          .height(50)
          .fontSize(16)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(25)
          .onClick(() => {
            triggerLightHaptic();
            this.navigateToStep('connect', true);
          })

        Row({ space: 6 }) {
          if (!this.rescanning) {
            HermeshSymbol({
              name: 'arrow.clockwise',
              sizeVp: 14,
              color:
                !this.isMachineOnline(this.resolvedMachineId()) || this.rescanning
                  ? this.palette.inkTertiary
                  : this.palette.brandAccent,
              strokeWidth: 1.9,
            })
          }
          Text(
            this.rescanning
              ? L('Scanning %@…', this.machineNameFor(this.resolvedMachineId()))
              : L('Rescan after installing on %@', this.machineNameFor(this.resolvedMachineId()))
          )
            .fontSize(14)
            .fontWeight(FontWeight.Medium)
            .fontColor(
              !this.isMachineOnline(this.resolvedMachineId()) || this.rescanning
                ? this.palette.inkTertiary
                : this.palette.brandAccent
            )
        }
        .width('100%')
        .justifyContent(FlexAlign.Center)
        .padding({ top: 6, bottom: 4 })
        .onClick(() => {
          this.handleRescanTap();
        })
      } else if (this.stepKind() === 'connect') {
        Row({ space: 8 }) {
          MovingMarkView({ sizeVp: 18, motion: 'seq', isDark: this.palette.isDark })
          Text(L('Waiting for it to connect…'))
            .fontSize(14)
            .fontColor(this.palette.inkSecondary)
        }
        .width('100%')
        .justifyContent(FlexAlign.Center)
        .padding({ top: 10, bottom: 8 })
      } else {
        if (this.firstClientSession(this.resolvedClientId()) === null) {
          Row({ space: 8 }) {
            MovingMarkView({ sizeVp: 18, motion: 'seq', isDark: this.palette.isDark })
            Text(L('Waiting for it to start…'))
              .fontSize(14)
              .fontColor(this.palette.inkSecondary)
          }
          .width('100%')
          .justifyContent(FlexAlign.Center)
          .padding({ top: 10, bottom: 8 })
        } else if (this.hasSettledFirstClientSession(this.resolvedClientId())) {
          Button(L('Done'))
            .width('100%')
            .height(50)
            .fontSize(16)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(25)
            .onClick(() => {
              this.finishGuideDone();
            })
        }
      }
    }
    .width('100%')
    .padding({ left: 16, right: 16, top: 10, bottom: 12 })
  }

  @Builder
  renderGuideNumberBadge(numText: string) {
    Row() {
      Text(numText)
        .fontSize(12.5)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.brandAccent)
    }
    .width(24)
    .height(24)
    .borderRadius(12)
    .backgroundColor(this.palette.brandAccentSoft)
    .justifyContent(FlexAlign.Center)
  }

  @Builder
  renderGuideCopyShareRow(copyLabel: string, shareLabel: string, tag: string, compact: boolean) {
    Row({ space: 10 }) {
      Button({ type: ButtonType.Capsule }) {
        Row({ space: 6 }) {
          HermeshSymbol({
            name: this.copiedTag === tag ? 'checkmark' : 'doc.on.doc',
            sizeVp: compact ? 14 : 15,
            color: this.copiedTag === tag ? this.palette.success : this.palette.ink,
            strokeWidth: 1.9,
          })
          Text(this.copiedTag === tag ? L('Copied') : copyLabel)
            .fontSize(compact ? 13 : 14)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.copiedTag === tag ? this.palette.success : this.palette.ink)
        }
        .justifyContent(FlexAlign.Center)
      }
      .layoutWeight(1)
      .height(compact ? 36 : 44)
      .backgroundColor(compact ? this.palette.surfaceElevated : this.palette.surface)
      .borderRadius(compact ? 18 : 22)
      .border({ width: 0.5, color: this.palette.border })
      .onClick(() => {
        triggerLightHaptic();
        this.handleGuideCopy(tag);
      })

      Button({ type: ButtonType.Capsule }) {
        Row({ space: 6 }) {
          HermeshSymbol({
            name: 'square.and.arrow.up',
            sizeVp: compact ? 14 : 15,
            color: this.palette.ink,
            strokeWidth: 1.9,
          })
          Text(shareLabel)
            .fontSize(compact ? 13 : 14)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
        }
        .justifyContent(FlexAlign.Center)
      }
      .layoutWeight(1)
      .height(compact ? 36 : 44)
      .backgroundColor(compact ? this.palette.surfaceElevated : this.palette.surface)
      .borderRadius(compact ? 18 : 22)
      .border({ width: 0.5, color: this.palette.border })
      .onClick(() => {
        triggerLightHaptic();
        this.handleGuideShare(tag);
      })
    }
    .width('100%')
  }

  @Builder
  renderLivePairingBanner(p: PairingDto) {
    Column({ space: 12 }) {
      Row({ space: 10 }) {
        if (p.kind === 'client') {
          AgentLogoView({
            agentId: p.label,
            sizeVp: 32,
            isDark: this.palette.isDark,
          })
        } else if (p.kind === 'device') {
          Row() {
            TrustedShieldGlyphView({
              sizeVp: 22,
              color: this.palette.brandAccent,
              checkColor: '#FFFFFF',
            })
          }
          .width(32)
          .height(32)
          .borderRadius(9)
          .backgroundColor(this.palette.brandAccentSoft)
          .justifyContent(FlexAlign.Center)
        } else {
          EnvironmentBadgeView({
            platform: this.stepKind() === 'linux' ? 'linux' : 'macos',
            machineName: p.label,
            online: true,
            sizeVp: 32,
            tiled: true,
            showDot: false,
            isDark: this.palette.isDark,
          })
        }

        Text(p.kind === 'client' ? L('%@ wants to connect', p.label) : L('%@ wants to join', p.label))
          .fontSize(15)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .layoutWeight(1)

        Text(p.verificationCode)
          .fontFamily('monospace')
          .fontSize(13)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.warning)
      }
      .width('100%')

      Row({ space: 10 }) {
        Button(L('Verify'))
          .layoutWeight(1)
          .height(38)
          .fontSize(13.5)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.surface)
          .fontColor(this.palette.ink)
          .borderRadius(19)
          .border({ width: 0.5, color: this.palette.border })
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.openSheet(createSheetEntry('Pairing', p.code));
          })

        Button({ type: ButtonType.Capsule }) {
          Row({ space: 6 }) {
            HermeshSymbol({
              name: 'faceid',
              sizeVp: 15,
              color: '#FFFFFF',
              strokeWidth: 1.9,
            })
            Text(L('Approve'))
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .fontColor('#FFFFFF')
          }
          .justifyContent(FlexAlign.Center)
        }
        .layoutWeight(1)
        .height(38)
        .enabled(this.approvingCode !== p.code)
        .backgroundColor(this.palette.brandAccent)
        .borderRadius(19)
        .onClick(() => {
          triggerLightHaptic();
          this.handleInlineApprovePairing(p);
        })
      }
      .width('100%')
    }
    .width('100%')
    .padding(16)
    .backgroundColor(this.palette.warningSoft)
    .borderRadius(26)
    .border({ width: 0.5, color: this.palette.warning })
  }

  @Builder
  renderComputerStep() {
    Column({ space: 18 }) {
      Text(L('Where does your code live?'))
        .fontSize(28)
        .lineHeight(34)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.ink)
        .width('100%')

      Column() {
        Row({ space: 12 }) {
          Row() {
            HermeshSymbol({
              name: 'laptopcomputer',
              sizeVp: 16,
              color: this.palette.inkSecondary,
            })
          }
          .width(32)
          .height(32)
          .borderRadius(9)
          .backgroundColor(this.palette.fill)
          .justifyContent(FlexAlign.Center)

          Text('Mac')
            .fontSize(16)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
            .layoutWeight(1)

          HermeshSymbol({
            name: 'chevron.right',
            sizeVp: 14,
            color: this.palette.inkTertiary,
            strokeWidth: 2.0,
          })
        }
        .width('100%')
        .constraintSize({ minHeight: 60 })
        .padding({ left: 12, right: 16, top: 14, bottom: 14 })
        .onClick(() => {
          triggerLightHaptic();
          this.navigateToStep('mac', true);
        })

        Divider().color(this.palette.border).strokeWidth(0.5).margin({ left: 56 })

        Row({ space: 12 }) {
          Row() {
            HermeshSymbol({
              name: 'server.rack',
              sizeVp: 16,
              color: this.palette.inkSecondary,
            })
          }
          .width(32)
          .height(32)
          .borderRadius(9)
          .backgroundColor(this.palette.fill)
          .justifyContent(FlexAlign.Center)

          Column({ space: 2 }) {
            Text('Linux')
              .fontSize(16)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
            Text(L('Servers, VPS'))
              .fontSize(13)
              .fontColor(this.palette.inkSecondary)
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)

          HermeshSymbol({
            name: 'chevron.right',
            sizeVp: 14,
            color: this.palette.inkTertiary,
            strokeWidth: 2.0,
          })
        }
        .width('100%')
        .constraintSize({ minHeight: 60 })
        .padding({ left: 12, right: 16, top: 13, bottom: 13 })
        .onClick(() => {
          triggerLightHaptic();
          this.navigateToStep('linux', true);
        })
      }
      .width('100%')
      .backgroundColor(this.palette.surface)
      .borderRadius(26)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
  }

  @Builder
  renderMacStep() {
    Column({ space: 16 }) {
      Text(L('Install Hermesh on your Mac'))
        .fontSize(28)
        .lineHeight(34)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.ink)
        .width('100%')

      ForEach(
        this.matchingPairingsForCurrentStep(),
        (p: PairingDto) => {
          this.renderLivePairingBanner(p)
        },
        (p: PairingDto) => `mac-pair-${p.code}`
      )

      Column() {
        Row({ space: 14 }) {
          this.renderGuideNumberBadge('1')
          Column({ space: 4 }) {
            Text(L('Download Hermesh for Mac'))
              .fontSize(15.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
            Text('hermesh.io/download/mac')
              .fontFamily('monospace')
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
            Row() {
              this.renderGuideCopyShareRow(L('Copy Link'), L('Share…'), 'mac_link', true)
            }
            .width('100%')
            .padding({ top: 6 })
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .alignItems(VerticalAlign.Top)
        .padding({ left: 18, right: 18, top: 16, bottom: 16 })

        Divider().color(this.palette.border).strokeWidth(0.5).margin({ left: 56 })

        Row({ space: 14 }) {
          this.renderGuideNumberBadge('2')
          Column({ space: 4 }) {
            if (this.world.status.hosted) {
              Text(L('Sign in with the same account'))
                .fontSize(15.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
              if (this.world.status.account.length > 0) {
                Text(this.world.status.account)
                  .fontSize(13.5)
                  .fontColor(this.palette.inkSecondary)
              }
            } else {
              Text(L('Choose Use Your Own Server… and type'))
                .fontSize(15.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
              Text(this.world.status.connectAddress)
                .fontFamily('monospace')
                .fontSize(13)
                .fontColor(this.palette.inkSecondary)
                .copyOption(CopyOptions.LocalDevice)
            }
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .alignItems(VerticalAlign.Top)
        .padding({ left: 18, right: 18, top: 15, bottom: 16 })
      }
      .width('100%')
      .backgroundColor(this.palette.surface)
      .borderRadius(26)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
  }

  @Builder
  renderLinuxStep() {
    Column({ space: 14 }) {
      Text(L('Install Hermesh on Linux'))
        .fontSize(28)
        .lineHeight(34)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.ink)
        .width('100%')

      ForEach(
        this.matchingPairingsForCurrentStep(),
        (p: PairingDto) => {
          this.renderLivePairingBanner(p)
        },
        (p: PairingDto) => `linux-pair-${p.code}`
      )

      Column() {
        Text(this.linuxInstallCommand())
          .fontFamily('monospace')
          .fontSize(13)
          .lineHeight(19)
          .fontColor(this.palette.ink)
          .copyOption(CopyOptions.LocalDevice)
          .width('100%')
      }
      .width('100%')
      .padding(16)
      .backgroundColor(this.palette.surface)
      .borderRadius(26)
      .border({ width: 0.5, color: this.palette.border })

      this.renderGuideCopyShareRow(L('Copy'), L('Share…'), 'linux_cmd', false)
    }
    .width('100%')
  }

  @Builder
  renderAgentsStep() {
    Column({ space: 14 }) {
      Text(L('Coding agents'))
        .fontSize(28)
        .lineHeight(34)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.ink)
        .width('100%')

      Text(
        L(
          'Found %lld on %@',
          this.installedAgentsFor(this.resolvedMachineId()).length,
          this.machineNameFor(this.resolvedMachineId())
        )
      )
        .fontSize(13.5)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.palette.inkSecondary)
        .width('100%')
        .padding({ left: 4, top: 2 })

      Column() {
        if (this.installedAgentsFor(this.resolvedMachineId()).length === 0) {
          Row({ space: 10 }) {
            if (this.rescanning || !this.isMachineOnline(this.resolvedMachineId())) {
              MovingMarkView({ sizeVp: 18, motion: 'seq', isDark: this.palette.isDark })
            }
            Text(
              !this.isMachineOnline(this.resolvedMachineId())
                ? L('Waiting for %@ to connect…', this.machineNameFor(this.resolvedMachineId()))
                : this.rescanning
                  ? L('Scanning %@…', this.machineNameFor(this.resolvedMachineId()))
                  : L('No coding agents yet')
            )
              .fontSize(14.5)
              .fontColor(this.palette.inkSecondary)
          }
          .width('100%')
          .constraintSize({ minHeight: 60 })
          .padding(18)
          .justifyContent(FlexAlign.Center)
        } else {
          ForEach(
            this.installedAgentsFor(this.resolvedMachineId()),
            (ag: AgentProviderDto, idx: number) => {
              Column() {
                if (idx > 0) {
                  Divider().color(this.palette.border).strokeWidth(0.5).margin({ left: 56 })
                }
                Row({ space: 12 }) {
                  AgentLogoView({
                    agentId: ag.name,
                    sizeVp: 32,
                    isDark: this.palette.isDark,
                  })

                  Column({ space: 2 }) {
                    Text(ag.title.length > 0 ? ag.title : codingAgentTitle(ag.name))
                      .fontSize(15.5)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.ink)
                    Text(ag.loggedIn ? L('Signed in') : L('Not signed in'))
                      .fontSize(13)
                      .fontColor(ag.loggedIn ? this.palette.inkSecondary : this.palette.warning)
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)

                  HermeshSymbol({
                    name: 'chevron.right',
                    sizeVp: 14,
                    color: this.palette.inkTertiary,
                    strokeWidth: 2.0,
                  })
                }
                .width('100%')
                .constraintSize({ minHeight: 60 })
                .padding({ left: 12, right: 16, top: 12, bottom: 12 })
                .onClick(() => {
                  this.openMachineAgentRoute(ag.name);
                })
              }
            },
            (ag: AgentProviderDto) => `guide-ag-${ag.name}-${ag.loggedIn}`
          )
        }
      }
      .width('100%')
      .backgroundColor(this.palette.surface)
      .borderRadius(26)
      .border({ width: 0.5, color: this.palette.border })

      if (this.remainingSupportedAgents(this.resolvedMachineId()).length > 0) {
        Text(L('Also works with'))
          .fontSize(13.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .width('100%')
          .padding({ left: 4, top: 4 })

        Column({ space: 14 }) {
          ForEach(
            this.remainingSupportedAgentRows(this.resolvedMachineId()),
            (row: Array<string>, rIdx: number) => {
              Row({ space: 6 }) {
                ForEach(
                  row,
                  (agId: string, cIdx: number) => {
                    if (agId.length > 0) {
                      Column({ space: 6 }) {
                        AgentLogoView({
                          agentId: agId,
                          sizeVp: 40,
                          isDark: this.palette.isDark,
                        })
                        Text(codingAgentTitle(agId))
                          .fontSize(11)
                          .lineHeight(14)
                          .fontColor(this.palette.inkSecondary)
                          .maxLines(2)
                          .textAlign(TextAlign.Center)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                      }
                      .layoutWeight(1)
                      .alignItems(HorizontalAlign.Center)
                    } else {
                      Column().layoutWeight(1)
                    }
                  },
                  (agId: string, cIdx: number) => `rest-ag-cell-${rIdx}-${cIdx}-${agId}`
                )
              }
              .width('100%')
              .alignItems(VerticalAlign.Top)
            },
            (_row: Array<string>, rIdx: number) => `rest-ag-row-${rIdx}`
          )
        }
        .width('100%')
        .padding({ left: 10, right: 10, top: 18, bottom: 18 })
        .backgroundColor(this.palette.surface)
        .borderRadius(26)
        .border({ width: 0.5, color: this.palette.border })
      }
    }
    .width('100%')
  }

  @Builder
  renderConnectStep() {
    Column({ space: 14 }) {
      Text(L('Connect your agent'))
        .fontSize(28)
        .lineHeight(34)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.ink)
        .width('100%')

      ForEach(
        this.matchingPairingsForCurrentStep(),
        (p: PairingDto) => {
          this.renderLivePairingBanner(p)
        },
        (p: PairingDto) => `cli-pair-${p.code}`
      )

      Scroll() {
        Row({ space: 8 }) {
          ForEach(
            PERSONAL_AGENT_CHIPS,
            (chip: PersonalAgentChipSpec) => {
              Row({ space: 8 }) {
                if (chip.logoAgentId.length > 0) {
                  AgentLogoView({
                    agentId: chip.logoAgentId,
                    sizeVp: 28,
                    isDark: this.palette.isDark,
                  })
                }
                Text(chip.cliName)
                  .fontSize(14)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
              }
              .height(44)
              .padding({ left: chip.logoAgentId.length > 0 ? 8 : 14, right: 14 })
              .backgroundColor(this.palette.surface)
              .borderRadius(22)
              .border({
                width: this.selectedPersonalAgent === chip.cliName ? 2 : 0,
                color: this.palette.brandAccent,
              })
              .onClick(() => {
                triggerLightHaptic();
                this.selectedPersonalAgent = chip.cliName;
              })
            },
            (chip: PersonalAgentChipSpec) => `p-chip-${chip.id}`
          )
        }
      }
      .scrollable(ScrollDirection.Horizontal)
      .scrollBar(BarState.Off)
      .width('100%')

      Text(L('Send this to %@', this.selectedPersonalAgent))
        .fontSize(13.5)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.palette.inkSecondary)
        .width('100%')
        .padding({ left: 4, top: 2 })

      Column() {
        Text(this.cliConnectPrompt())
          .fontSize(13.5)
          .lineHeight(20)
          .fontColor(this.palette.ink)
          .copyOption(CopyOptions.LocalDevice)
          .width('100%')
      }
      .width('100%')
      .padding(16)
      .backgroundColor(this.palette.surface)
      .borderRadius(26)
      .border({ width: 0.5, color: this.palette.border })

      this.renderGuideCopyShareRow(L('Copy'), L('Send…'), 'connect_cli', false)

      Text(
        L('End-to-end encrypted · zero trust. A chat app such as ChatGPT connects through MCP instead, which you turn on in Grants.')
      )
        .fontSize(12.5)
        .lineHeight(18)
        .fontColor(this.palette.inkSecondary)
        .width('100%')
        .padding({ left: 4, right: 4 })
    }
    .width('100%')
  }

  @Builder
  renderTryStep() {
    Column({ space: 14 }) {
      Column({ space: 6 }) {
        Text(L('Try it'))
          .fontSize(28)
          .lineHeight(34)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
        Text(L('Send this to %@', this.clientNameFor(this.resolvedClientId())))
          .fontSize(15)
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)

      if (this.world.projects.length === 0 && this.primaryMachineId().length > 0) {
        Row({ space: 12 }) {
          Row() {
            HermeshSymbol({
              name: 'folder',
              sizeVp: 16,
              color: this.palette.brandAccent,
            })
          }
          .width(32)
          .height(32)
          .borderRadius(9)
          .backgroundColor(this.palette.brandAccentSoft)
          .justifyContent(FlexAlign.Center)

          Text(L('Add a project first'))
            .fontSize(15.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
            .layoutWeight(1)

          Button(L('Add…'))
            .height(34)
            .fontSize(13.5)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(17)
            .onClick(() => {
              triggerLightHaptic();
              AppStore.instance.openSheet(createSheetEntry('AddProject', '', this.primaryMachineId()));
            })
        }
        .width('100%')
        .constraintSize({ minHeight: 60 })
        .padding({ left: 14, right: 14, top: 13, bottom: 13 })
        .backgroundColor(this.palette.surface)
        .borderRadius(26)
        .border({ width: 0.5, color: this.palette.border })
      }

      Column() {
        Text(this.firstTaskPromptText())
          .fontSize(15)
          .lineHeight(21)
          .fontColor(this.palette.ink)
          .copyOption(CopyOptions.LocalDevice)
          .width('100%')
      }
      .width('100%')
      .padding(16)
      .backgroundColor(this.palette.surface)
      .borderRadius(26)
      .border({ width: 0.5, color: this.palette.border })

      this.renderGuideCopyShareRow(L('Copy'), L('Send…'), 'try_prompt', false)

      if (this.firstClientSessionList(this.resolvedClientId()).length > 0) {
        ForEach(
          this.firstClientSessionList(this.resolvedClientId()),
          (s: SessionCardDto) => {
            this.renderFirstClientSessionCard(s)
          },
          (s: SessionCardDto) => `first-sess-${s.sessionId}-${s.status}-${s.updatedAtSec}`
        )
      }
    }
    .width('100%')
  }

  @Builder
  renderFirstClientSessionCard(s: SessionCardDto) {
    Column({ space: 10 }) {
      Row({ space: 8 }) {
        AgentLogoView({
          agentId: s.agent,
          sizeVp: 22,
          isDark: this.palette.isDark,
          running: this.isSessionActive(s),
        })

        Text(`${s.agentTitle.length > 0 ? s.agentTitle : codingAgentTitle(s.agent)} · ${s.projectId}`)
          .fontSize(13.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .layoutWeight(1)

        if (this.isSessionActive(s)) {
          MovingMarkView({ sizeVp: 18, motion: 'seq', isDark: this.palette.isDark })
        } else {
          HermeshSymbol({
            name: 'checkmark.circle.fill',
            sizeVp: 18,
            color: this.palette.success,
          })
        }
      }
      .width('100%')

      if (this.firstSessionAnswerText.length > 0) {
        Text(this.firstSessionAnswerText)
          .fontSize(14.5)
          .lineHeight(20.5)
          .fontColor(this.palette.ink)
      } else {
        Text(s.title)
          .fontSize(15)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
        if (s.currentTool.length > 0) {
          Text(s.currentTool)
            .fontSize(12.5)
            .fontColor(this.palette.inkSecondary)
        }
      }
    }
    .width('100%')
    .padding(16)
    .backgroundColor(this.palette.surface)
    .borderRadius(26)
    .border({ width: 0.5, color: this.palette.border })
    .alignItems(HorizontalAlign.Start)
    .onClick(() => {
      this.finishGuideDone();
      AppStore.instance.openSession(s);
    })
  }
}
