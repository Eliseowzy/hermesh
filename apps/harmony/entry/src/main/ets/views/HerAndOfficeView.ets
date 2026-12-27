// Full Her 24x7 Personal Assistant Conversation Hub (`HerPane`):
//   - Animated vector Canvas `HerAvatarView` (lavender cat: breathing, blinking, busy eye movement, greeting wave, asleep)
//   - `HerFirstRun` environment chooser (`enableHerOnMachine`, `Not Now` -> `herLater` + `Overview`)
//   - Header with Menu button, 72vp `HerAvatar`, overlapping `HerCapsule` + `HerTaskList` overlay,
//     `Progress` button (orange/blue badge), and `⋯` More menu (`Remote Desktop`, `Manage Configuration`, `Her’s Settings`)
//   - `starting` / `offline` / `failed` gates + conversational `HerOnboardingCardView` (ChatGPT OAuth, 7 Token Plans, 7 API Key providers)
//   - Full 11-kind `HerConversationRowDto` stream (`user`, `waiting`, `sending`, `bot`, `attachment` with live `HerOffice`/`HerWorkbook` sheets,
//     `question`, `card` `HerSecureCardView` with `@Watch` background password re-masking, `session`, `work`, `routine`, `failure`)
//   - Multi-environment switcher pill, `HerApprovalPanel` (with `Open Remote Page` live browser takeover), and `HerComposer`
//     (quote/mark banner, staged photos/files, `+` popover, >5000-char `pasted-text.txt` auto-attachment + `Insert as Text`, `/skill:` pills).

import { util } from '@kit.ArkTS';
import { fileIo } from '@kit.CoreFileKit';
import * as napi from 'libhermesh_napi.so';
import {
  AgentLogoView,
  copyTextToClipboard,
  EnvironmentBadgeView,
  HermeshMarkView,
  HermeshPalette,
  HermeshSymbol,
  HerSmallCatView,
  LIGHT_PALETTE,
  MovingMarkView,
  rawfileIconForConnector,
  RunningWaveDotsView,
  SessionFileIconView,
  triggerLightHaptic,
} from '../design/Theme';
import {
  createEmptyWorldSnapshot,
  HerApprovalCardDto,
  HerApprovalDiffLineDto,
  HerAttachmentFileDto,
  HerConnectorItemDto,
  HerConsoleHttpResponseDto,
  HerConsoleLoopbackFetcher,
  HerConversationRowDto,
  HerDelegatedSessionCardDto,
  HerDelegatedTaskRowDto,
  HerInlineImageDto,
  herL,
  HerMachineOptionDto,
  HerMainStateDto,
  HerPictureInputDto,
  HerProgressPostDto,
  HerProviderRowDto,
  HerReplyQuoteDto,
  HerRoutineEventDto,
  HerRoutineSourceDto,
  HerSecureCardDto,
  HerSecureCardFieldDto,
  HerSendMessageOptionsDto,
  HerSkillSegmentDto,
  HerTeamWorkCardDto,
  L,
  MachineDto,
  MessageQuoteDto,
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
import { MarkdownView } from '../render/MarkdownView';
import { readBinaryFile, writeBinaryFileAtomic } from '../security/HuksSigner';

function createDefaultHerMainState(): HerMainStateDto {
  const st: HerMainStateDto = {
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
  return st;
}

class PaneConsoleLoopbackFetcher implements HerConsoleLoopbackFetcher {
  async request(
    url: string,
    method: string,
    body?: string,
    headers?: Record<string, string>
  ): Promise<HerConsoleHttpResponseDto> {
    let bodyBytes: Uint8Array | undefined = undefined;
    if (body !== undefined && body.length > 0) {
      const enc = new util.TextEncoder();
      bodyBytes = enc.encodeInto(body);
    }
    const emptyHeaders: Record<string, string> = {};
    const reqHeaders: Record<string, string> = headers !== undefined ? headers : emptyHeaders;
    return await AppStore.instance.fetchConsoleHttp(url, method, reqHeaders, bodyBytes);
  }

  async openExternalUrl(url: string): Promise<void> {
    await AppStore.instance.openExternalUrl(url);
  }
}

interface OnboardingProviderSpec {
  id: string;
  titleKey: string;
  noteKey: string;
  isPlan: boolean;
  useOpenCodeOAuth: boolean;
  defaultKeyUrl: string;
}

const ONBOARDING_PLAN_SPECS: Array<OnboardingProviderSpec> = [
  {
    id: 'bailian-token-plan',
    titleKey: 'Bailian Token Plan',
    noteKey: 'Alibaba Cloud · multi-model',
    isPlan: true,
    useOpenCodeOAuth: false,
    defaultKeyUrl: 'https://bailian.console.aliyun.com/cn-beijing/subscription/overview',
  },
  {
    id: 'tencent-token-plan',
    titleKey: 'Tencent Cloud Token Plan',
    noteKey: 'General and Hy share a key',
    isPlan: true,
    useOpenCodeOAuth: false,
    defaultKeyUrl: 'https://console.cloud.tencent.com/tokenhub',
  },
  {
    id: 'volcengine-agent-plan',
    titleKey: 'Volcengine Ark Agent Plan',
    noteKey: 'Agent Plan key only',
    isPlan: true,
    useOpenCodeOAuth: false,
    defaultKeyUrl: 'https://ark.volcengine.com/region:cn-beijing/openManagement',
  },
  {
    id: 'volcengine-coding-plan',
    titleKey: 'Volcengine Ark Coding Plan',
    noteKey: 'Coding Plan key only',
    isPlan: true,
    useOpenCodeOAuth: false,
    defaultKeyUrl: 'https://ark.volcengine.com/region:cn-beijing/openManagement',
  },
  {
    id: 'zai-coding-plan',
    titleKey: 'Z.ai GLM Coding Plan',
    noteKey: 'International account',
    isPlan: true,
    useOpenCodeOAuth: false,
    defaultKeyUrl: 'https://z.ai/manage-apikey/apikey-list',
  },
  {
    id: 'zhipu-coding-plan',
    titleKey: 'Zhipu GLM Coding Plan',
    noteKey: 'China account',
    isPlan: true,
    useOpenCodeOAuth: false,
    defaultKeyUrl: 'https://www.bigmodel.cn/glm-coding',
  },
  {
    id: 'opencode-go',
    titleKey: 'OpenCode Go',
    noteKey: 'OpenCode subscription · multi-model',
    isPlan: true,
    useOpenCodeOAuth: true,
    defaultKeyUrl: 'https://opencode.ai/console',
  },
];

const ONBOARDING_KEY_SPECS: Array<OnboardingProviderSpec> = [
  {
    id: 'deepseek',
    titleKey: 'DeepSeek',
    noteKey: 'API Key',
    isPlan: false,
    useOpenCodeOAuth: false,
    defaultKeyUrl: 'https://platform.deepseek.com/api_keys',
  },
  {
    id: 'openai',
    titleKey: 'OpenAI',
    noteKey: 'API Key',
    isPlan: false,
    useOpenCodeOAuth: false,
    defaultKeyUrl: 'https://platform.openai.com/api-keys',
  },
  {
    id: 'anthropic',
    titleKey: 'Anthropic',
    noteKey: 'API Key',
    isPlan: false,
    useOpenCodeOAuth: false,
    defaultKeyUrl: 'https://console.anthropic.com/settings/keys',
  },
  {
    id: 'gemini',
    titleKey: 'Gemini',
    noteKey: 'API Key',
    isPlan: false,
    useOpenCodeOAuth: false,
    defaultKeyUrl: 'https://aistudio.google.com/apikey',
  },
  { id: 'kimi', titleKey: 'Kimi', noteKey: 'API Key', isPlan: false, useOpenCodeOAuth: false, defaultKeyUrl: '' },
  { id: 'qwen', titleKey: 'Qwen', noteKey: 'API Key', isPlan: false, useOpenCodeOAuth: false, defaultKeyUrl: '' },
  { id: 'glm', titleKey: 'GLM', noteKey: 'API Key', isPlan: false, useOpenCodeOAuth: false, defaultKeyUrl: '' },
];

interface StagedComposerPhoto {
  id: string;
  name: string;
  base64Data: string;
  bytes: Uint8Array;
}

interface StagedComposerFile {
  id: string;
  name: string;
  localPath: string;
  isPasted: boolean;
  pastedLength: number;
}

interface PendingSendPayload {
  text: string;
  options: HerSendMessageOptionsDto;
}

interface KeyframeStop {
  t: number;
  v: number;
}

function sampleCatCurve(u: number, stops: Array<KeyframeStop>): number {
  if (stops.length === 0) return 0;
  if (u <= stops[0].t) return stops[0].v;
  const last = stops[stops.length - 1];
  if (u >= last.t) return last.v;
  for (let i = 0; i < stops.length - 1; i++) {
    const s0 = stops[i];
    const s1 = stops[i + 1];
    if (u <= s1.t) {
      const span = Math.max(0.000001, s1.t - s0.t);
      const p = (u - s0.t) / span;
      return s0.v + ((s1.v - s0.v) * (1 - Math.cos(Math.PI * p))) / 2;
    }
  }
  return last.v;
}

function formatByteCount(bytes: number): string {
  if (bytes <= 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

function extractSkillMentions(text: string): Array<string> {
  const out: Array<string> = [];
  const parts = text.split(/\s+/);
  for (let i = 0; i < parts.length; i++) {
    const token = parts[i];
    if (token.startsWith('/skill:') && token.length > 7) {
      const clean = token.replace(/[^A-Za-z0-9_:\-]/g, '');
      if (clean.length > 7 && !out.includes(clean)) {
        out.push(clean);
      }
    }
  }
  return out;
}

const PASTE_ATTACH_THRESHOLD: number = 5000;
const PASTE_TEXT_RESTORE_MAX: number = 40000;
const HER_GREET_DURATION_SEC: number = 1.26;

function transparentHexOf(hex: string): string {
  const clean = hex.startsWith('#') ? hex.slice(1) : hex;
  if (clean.length === 6) {
    return `#00${clean}`;
  }
  if (clean.length === 8) {
    return `#00${clean.slice(2)}`;
  }
  return '#00000000';
}

interface ToeBeanSpec {
  tx: number;
  ty: number;
  rotDeg: number;
  rx: number;
  ry: number;
}

const WAVE_PAW_TOE_BEANS: Array<ToeBeanSpec> = [
  { tx: -3.3, ty: -2.0, rotDeg: -18.0, rx: 1.3, ry: 1.6 },
  { tx: 0.0, ty: -3.2, rotDeg: 0.0, rx: 1.35, ry: 1.7 },
  { tx: 3.3, ty: -2.0, rotDeg: 18.0, rx: 1.3, ry: 1.6 },
];

// --- Crisp `waveform.path.ecg` Progress Icon (`HerEcgIconView`) ---

@Component
struct HerEcgIconView {
  @Prop sizeVp: number = 20;
  @Prop @Watch('onIconPropsChanged') strokeHex: string = '#171717';

  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private ready: boolean = false;

  onIconPropsChanged(): void {
    if (this.ready) {
      this.drawEcg();
    }
  }

  private drawEcg(): void {
    const s: number = Math.max(12, this.sizeVp);
    this.ctx.clearRect(0, 0, s, s);
    const scale: number = s / 20.0;
    this.ctx.save();
    this.ctx.scale(scale, scale);
    this.ctx.strokeStyle = this.strokeHex;
    this.ctx.lineWidth = 1.85;
    this.ctx.lineCap = 'round';
    this.ctx.lineJoin = 'round';
    this.ctx.beginPath();
    this.ctx.moveTo(1.8, 10.5);
    this.ctx.lineTo(5.6, 10.5);
    this.ctx.lineTo(8.0, 3.8);
    this.ctx.lineTo(10.6, 16.2);
    this.ctx.lineTo(13.0, 7.8);
    this.ctx.lineTo(14.6, 10.5);
    this.ctx.lineTo(18.2, 10.5);
    this.ctx.stroke();
    this.ctx.restore();
  }

  build() {
    Canvas(this.ctx)
      .width(this.sizeVp)
      .height(this.sizeVp)
      .onReady(() => {
        this.ready = true;
        this.drawEcg();
      })
  }
}

// --- Animated Vector Lavender Cat Avatar (`HerAvatarView`) ---

@Component
export struct HerAvatarView {
  @Prop sizeVp: number = 72;
  @Prop @Watch('onAvatarPropsChanged') busy: boolean = false;
  @Prop @Watch('onAvatarPropsChanged') asleep: boolean = false;
  @Prop @Watch('onAvatarPropsChanged') greet: boolean = false;

  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private animTimer: number = -1;
  private currentIntervalMs: number = -1;
  private startMs: number = 0;
  private greetStartMs: number = 0;
  private greetedOnce: boolean = false;
  private wasGreet: boolean = false;
  private canvasReady: boolean = false;

  aboutToAppear(): void {
    const now = Date.now();
    this.startMs = now;
    this.wasGreet = this.greet;
    if (this.greet && !this.asleep) {
      this.greetedOnce = true;
      this.greetStartMs = now;
    }
    this.syncTimerRate(now);
  }

  aboutToDisappear(): void {
    if (this.animTimer >= 0) {
      clearInterval(this.animTimer);
      this.animTimer = -1;
      this.currentIntervalMs = -1;
    }
  }

  onAvatarPropsChanged(): void {
    const now = Date.now();
    if (!this.greet) {
      this.greetedOnce = false;
      this.greetStartMs = 0;
    } else if (this.asleep) {
      this.greetStartMs = 0;
    } else if (!this.wasGreet || !this.greetedOnce) {
      this.greetedOnce = true;
      this.greetStartMs = now;
    }
    this.wasGreet = this.greet;
    this.syncTimerRate(now);
    if (this.canvasReady) {
      this.drawCatFrame();
    }
  }

  private desiredIntervalMs(nowMs: number): number {
    if (this.asleep) {
      return 110;
    }
    if (this.greetStartMs > 0 && (nowMs - this.greetStartMs) / 1000 < HER_GREET_DURATION_SEC) {
      return 33;
    }
    if (this.busy) {
      return 33;
    }
    const elapsedSec = Math.max(0, (nowMs - this.startMs) / 1000);
    const blinkPhase = (elapsedSec / 4.8) % 1.0;
    if (blinkPhase >= 0.38 && blinkPhase <= 0.54) {
      return 33;
    }
    return 66;
  }

  private syncTimerRate(nowMs: number): void {
    const nextMs = this.desiredIntervalMs(nowMs);
    if (this.animTimer >= 0 && this.currentIntervalMs === nextMs) {
      return;
    }
    if (this.animTimer >= 0) {
      clearInterval(this.animTimer);
    }
    this.currentIntervalMs = nextMs;
    this.animTimer = setInterval(() => {
      if (this.canvasReady) {
        this.drawCatFrame();
      }
    }, nextMs);
  }

  private drawOval(x: number, y: number, w: number, h: number): void {
    this.ctx.beginPath();
    this.ctx.ellipse(x + w / 2, y + h / 2, Math.max(0.5, w / 2), Math.max(0.5, h / 2), 0, 0, Math.PI * 2);
    this.ctx.fill();
  }

  private drawSoftRadialEllipse(
    cx: number,
    cy: number,
    rx: number,
    ry: number,
    rotDeg: number,
    innerRgba: string,
    midRgba: string,
    outerRgba: string
  ): void {
    const safeRx = Math.max(0.5, rx);
    const safeRy = Math.max(0.5, ry);
    this.ctx.save();
    this.ctx.translate(cx, cy);
    if (Math.abs(rotDeg) > 0.01) {
      this.ctx.rotate((rotDeg * Math.PI) / 180);
    }
    this.ctx.scale(1.0, safeRy / safeRx);
    const grad = this.ctx.createRadialGradient(0, 0, 0.2, 0, 0, safeRx);
    grad.addColorStop(0.0, innerRgba);
    grad.addColorStop(0.55, midRgba);
    grad.addColorStop(1.0, outerRgba);
    this.ctx.fillStyle = grad;
    this.ctx.beginPath();
    this.ctx.arc(0, 0, safeRx, 0, Math.PI * 2);
    this.ctx.fill();
    this.ctx.restore();
  }

  private drawEar(rightSide: boolean, angleDeg: number): void {
    this.ctx.save();
    const effectiveAngleDeg: number = rightSide ? -angleDeg : angleDeg;
    if (rightSide) {
      this.ctx.translate(120, 0);
      this.ctx.scale(-1, 1);
    }
    if (Math.abs(effectiveAngleDeg) > 0.01) {
      this.ctx.translate(40, 45);
      this.ctx.rotate((effectiveAngleDeg * Math.PI) / 180);
      this.ctx.translate(-40, -45);
    }
    this.ctx.fillStyle = '#CBD3FB';
    this.ctx.strokeStyle = '#CBD3FB';
    this.ctx.lineWidth = 7.5;
    this.ctx.lineJoin = 'round';
    this.ctx.beginPath();
    this.ctx.moveTo(30, 53);
    this.ctx.lineTo(26, 25);
    this.ctx.lineTo(50, 37);
    this.ctx.closePath();
    this.ctx.fill();
    this.ctx.stroke();

    this.ctx.fillStyle = 'rgba(255, 163, 190, 0.55)';
    this.ctx.strokeStyle = 'rgba(255, 163, 190, 0.55)';
    this.ctx.lineWidth = 2.6;
    this.ctx.beginPath();
    this.ctx.moveTo(33, 45);
    this.ctx.lineTo(31.5, 33);
    this.ctx.lineTo(42.5, 38.5);
    this.ctx.closePath();
    this.ctx.fill();
    this.ctx.stroke();
    this.ctx.restore();
  }

  private drawOpenEye(): void {
    this.ctx.fillStyle = '#3C2F3A';
    this.drawOval(-4.1, -4.7, 8.2, 9.4);
    this.ctx.fillStyle = '#FFFFFF';
    this.drawOval(0.05, -2.85, 2.5, 2.5);
  }

  private drawCatFrame(): void {
    const nowMs = Date.now();
    const side = this.sizeVp > 0 ? this.sizeVp : 72;
    const elapsedSec = Math.max(0, (nowMs - this.startMs) / 1000);
    let wave: number = -1;
    if (this.greet && !this.asleep && this.greetStartMs > 0) {
      const greetElapsedSec = (nowMs - this.greetStartMs) / 1000;
      if (greetElapsedSec >= 0 && greetElapsedSec < HER_GREET_DURATION_SEC) {
        wave = greetElapsedSec / HER_GREET_DURATION_SEC;
      } else if (greetElapsedSec >= HER_GREET_DURATION_SEC) {
        this.greetStartMs = 0;
      }
    }
    this.syncTimerRate(nowMs);

    this.ctx.clearRect(0, 0, side, side);
    this.ctx.save();
    const k = side / 104;
    this.ctx.scale(k, k);
    this.ctx.translate(-8, -16);

    // Soft feathered ground shadow
    this.drawSoftRadialEllipse(
      60.0,
      111.0,
      35.5,
      4.2,
      0,
      'rgba(75, 70, 96, 0.14)',
      'rgba(75, 70, 96, 0.08)',
      'rgba(75, 70, 96, 0.0)'
    );

    // Breathing / greeting body transform with squash-and-stretch (`sx`, `sy`)
    if (wave >= 0) {
      const dyStops: Array<KeyframeStop> = [
        { t: 0.0, v: 0.0 },
        { t: 0.1, v: 0.0 },
        { t: 0.24, v: -3.7 },
        { t: 0.44, v: -2.5 },
        { t: 0.62, v: -3.2 },
        { t: 0.82, v: 0.0 },
        { t: 1.0, v: 0.0 },
      ];
      const rotStops: Array<KeyframeStop> = [
        { t: 0.0, v: 0.0 },
        { t: 0.1, v: 0.0 },
        { t: 0.24, v: -4.2 },
        { t: 0.44, v: -2.8 },
        { t: 0.62, v: -4.0 },
        { t: 0.82, v: 0.8 },
        { t: 1.0, v: 0.0 },
      ];
      const sxStops: Array<KeyframeStop> = [
        { t: 0.0, v: 1.0 },
        { t: 0.1, v: 1.03 },
        { t: 0.24, v: 0.985 },
        { t: 0.62, v: 1.0 },
        { t: 0.82, v: 1.02 },
        { t: 1.0, v: 1.0 },
      ];
      const syStops: Array<KeyframeStop> = [
        { t: 0.0, v: 1.0 },
        { t: 0.1, v: 0.96 },
        { t: 0.24, v: 1.02 },
        { t: 0.62, v: 1.0 },
        { t: 0.82, v: 0.98 },
        { t: 1.0, v: 1.0 },
      ];
      const dy = sampleCatCurve(wave, dyStops);
      const rot = sampleCatCurve(wave, rotStops);
      const sx = sampleCatCurve(wave, sxStops);
      const sy = sampleCatCurve(wave, syStops);
      this.ctx.translate(60, 110 + dy);
      this.ctx.rotate((rot * Math.PI) / 180);
      this.ctx.scale(sx, sy);
      this.ctx.translate(-60, -110);
    } else {
      const period = this.busy ? 0.8 : this.asleep ? 5.0 : 3.4;
      const breath = (1 - Math.cos((2 * Math.PI * elapsedSec) / period)) / 2;
      const sx = 1 + (this.busy ? 0.03 : 0.02) * breath;
      const sy = 1 - (this.busy ? 0.04 : 0.025) * breath;
      this.ctx.translate(60, 110);
      this.ctx.scale(sx, sy);
      this.ctx.translate(-60, -110);
    }

    // Ears
    let earL = 0;
    let earR = 0;
    if (wave >= 0) {
      const earLStops: Array<KeyframeStop> = [
        { t: 0.0, v: 0.0 },
        { t: 0.22, v: -5.0 },
        { t: 0.58, v: -3.0 },
        { t: 0.8, v: 0.0 },
        { t: 1.0, v: 0.0 },
      ];
      const earRStops: Array<KeyframeStop> = [
        { t: 0.0, v: 0.0 },
        { t: 0.2, v: 7.0 },
        { t: 0.38, v: -3.0 },
        { t: 0.56, v: 6.0 },
        { t: 0.76, v: 0.0 },
        { t: 1.0, v: 0.0 },
      ];
      earL = sampleCatCurve(wave, earLStops);
      earR = sampleCatCurve(wave, earRStops);
    }
    this.drawEar(false, earL);
    this.drawEar(true, earR);

    // Coat radial gradient
    const coatGrad = this.ctx.createRadialGradient(44, 50, 4, 44, 50, 72);
    coatGrad.addColorStop(0.0, '#F1F3FF');
    coatGrad.addColorStop(0.55, '#D7DDFF');
    coatGrad.addColorStop(1.0, '#B3BCF2');
    this.ctx.fillStyle = coatGrad;

    // Paws
    this.drawOval(8.5, 78.5, 15, 15);
    let tuck = 0;
    if (wave >= 0) {
      const tuckStops: Array<KeyframeStop> = [
        { t: 0.0, v: 0.0 },
        { t: 0.12, v: -8.8 },
        { t: 0.84, v: -8.8 },
        { t: 1.0, v: 0.0 },
      ];
      tuck = sampleCatCurve(wave, tuckStops);
    }
    this.drawOval(96.5 + tuck, 78.5, 15, 15);

    // Cat body
    this.ctx.beginPath();
    this.ctx.moveTo(60, 30);
    this.ctx.bezierCurveTo(84, 30, 100, 48, 103, 72);
    this.ctx.bezierCurveTo(106, 96, 92, 110, 60, 110);
    this.ctx.bezierCurveTo(28, 110, 14, 96, 17, 72);
    this.ctx.bezierCurveTo(20, 48, 36, 30, 60, 30);
    this.ctx.closePath();
    this.ctx.fill();

    // Soft radial forehead sheen (feathered to 0 alpha without harsh edges)
    this.drawSoftRadialEllipse(
      37.0,
      47.0,
      8.0,
      4.3,
      -30.0,
      'rgba(255, 255, 255, 0.54)',
      'rgba(255, 255, 255, 0.26)',
      'rgba(255, 255, 255, 0.0)'
    );

    // Face patch
    this.ctx.fillStyle = '#FAFBFF';
    this.ctx.beginPath();
    this.ctx.moveTo(46, 47);
    this.ctx.lineTo(74, 47);
    this.ctx.bezierCurveTo(86, 47, 92, 55, 92, 65.5);
    this.ctx.bezierCurveTo(92, 80, 82, 88, 60, 88);
    this.ctx.bezierCurveTo(38, 88, 28, 80, 28, 65.5);
    this.ctx.bezierCurveTo(28, 55, 34, 47, 46, 47);
    this.ctx.closePath();
    this.ctx.fill();

    // Soft radial blush cheeks (feathered smoothly without hard oval edges)
    let blushAlpha: number = 0.6;
    if (wave >= 0) {
      const blushStops: Array<KeyframeStop> = [
        { t: 0.0, v: 0.6 },
        { t: 0.22, v: 0.85 },
        { t: 0.74, v: 0.85 },
        { t: 1.0, v: 0.6 },
      ];
      blushAlpha = sampleCatCurve(wave, blushStops);
    }
    const blushInner = `rgba(255, 163, 190, ${blushAlpha.toFixed(3)})`;
    const blushMid = `rgba(255, 163, 190, ${(blushAlpha * 0.52).toFixed(3)})`;
    const blushOuter = 'rgba(255, 163, 190, 0.0)';
    this.drawSoftRadialEllipse(37.0, 73.0, 8.6, 6.1, 0, blushInner, blushMid, blushOuter);
    this.drawSoftRadialEllipse(83.0, 73.0, 8.6, 6.1, 0, blushInner, blushMid, blushOuter);

    // Mouth
    this.ctx.strokeStyle = '#3C2F3A';
    this.ctx.lineWidth = 2.1;
    this.ctx.lineCap = 'round';
    this.ctx.lineJoin = 'round';
    this.ctx.beginPath();
    this.ctx.moveTo(55.2, 71.2);
    this.ctx.quadraticCurveTo(57.6, 74.5, 60, 71.2);
    this.ctx.quadraticCurveTo(62.4, 74.5, 64.8, 71.2);
    this.ctx.stroke();

    // Eyes
    const eyeXs: Array<number> = [48.5, 71.5];
    if (wave >= 0) {
      const smiling = wave >= 0.1 && wave < 0.84;
      const arcScaleStops: Array<KeyframeStop> = [
        { t: 0.1, v: 0.35 },
        { t: 0.19, v: 1.0 },
        { t: 0.75, v: 1.0 },
        { t: 0.83, v: 0.35 },
      ];
      const preSmileStops: Array<KeyframeStop> = [
        { t: 0.0, v: 1.0 },
        { t: 0.09, v: 0.12 },
      ];
      const postSmileStops: Array<KeyframeStop> = [
        { t: 0.84, v: 0.12 },
        { t: 0.94, v: 1.0 },
        { t: 1.0, v: 1.0 },
      ];
      const arcScale = sampleCatCurve(wave, arcScaleStops);
      const openScale = wave < 0.1 ? sampleCatCurve(wave, preSmileStops) : sampleCatCurve(wave, postSmileStops);
      for (let i = 0; i < eyeXs.length; i++) {
        const ex = eyeXs[i];
        this.ctx.save();
        this.ctx.translate(ex, 64);
        if (smiling) {
          this.ctx.scale(1, arcScale);
          this.ctx.strokeStyle = '#3C2F3A';
          this.ctx.lineWidth = 2.35;
          this.ctx.lineCap = 'round';
          this.ctx.beginPath();
          this.ctx.moveTo(-4.4, 1.2);
          this.ctx.quadraticCurveTo(0, -4.6, 4.4, 1.2);
          this.ctx.stroke();
        } else {
          this.ctx.scale(1, openScale);
          this.drawOpenEye();
        }
        this.ctx.restore();
      }
    } else {
      const blinkPhase = (elapsedSec / 4.8) % 1.0;
      const blinkDist = Math.abs(blinkPhase - 0.47);
      const eyeOpen = blinkDist < 0.02 ? 0.1 + (0.9 * blinkDist) / 0.02 : 1.0;
      const lookX = this.busy && !this.asleep ? -2.5 * Math.cos((2 * Math.PI * elapsedSec) / 2.4) : 0;
      const lookY = this.busy && !this.asleep ? -2.5 : 0;
      for (let i = 0; i < eyeXs.length; i++) {
        const ex = eyeXs[i];
        if (this.asleep) {
          this.ctx.strokeStyle = '#3C2F3A';
          this.ctx.lineWidth = 2.1;
          this.ctx.lineCap = 'round';
          this.ctx.beginPath();
          this.ctx.moveTo(ex - 4.4, 63.4);
          this.ctx.quadraticCurveTo(ex, 68.2, ex + 4.4, 63.4);
          this.ctx.stroke();
        } else {
          this.ctx.save();
          this.ctx.translate(ex + lookX, 64 + lookY);
          this.ctx.scale(1, eyeOpen);
          this.drawOpenEye();
          this.ctx.restore();
        }
      }
    }

    // Raised waving right paw during greeting: smooth alpha, dx/dy/sc, pawCoat gradient, palm pad + 3 rotated toe beans
    if (wave >= 0) {
      const alphaStops: Array<KeyframeStop> = [
        { t: 0.0, v: 0.0 },
        { t: 0.09, v: 1.0 },
        { t: 0.85, v: 1.0 },
        { t: 0.93, v: 0.0 },
        { t: 1.0, v: 0.0 },
      ];
      const pawAlpha = sampleCatCurve(wave, alphaStops);
      if (pawAlpha > 0.005) {
        const pawDxStops: Array<KeyframeStop> = [
          { t: 0.0, v: -6.8 },
          { t: 0.21, v: 0.0 },
          { t: 0.37, v: 1.45 },
          { t: 0.53, v: 0.0 },
          { t: 0.69, v: 1.25 },
          { t: 0.84, v: -2.1 },
          { t: 0.93, v: -6.8 },
          { t: 1.0, v: -6.8 },
        ];
        const pawDyStops: Array<KeyframeStop> = [
          { t: 0.0, v: 12.5 },
          { t: 0.21, v: 0.0 },
          { t: 0.37, v: 0.6 },
          { t: 0.53, v: 0.0 },
          { t: 0.69, v: 0.5 },
          { t: 0.84, v: 4.2 },
          { t: 0.93, v: 12.5 },
          { t: 1.0, v: 12.5 },
        ];
        const pawRotStops: Array<KeyframeStop> = [
          { t: 0.0, v: 34.0 },
          { t: 0.21, v: -9.0 },
          { t: 0.37, v: 20.0 },
          { t: 0.53, v: -8.0 },
          { t: 0.69, v: 18.0 },
          { t: 0.84, v: 20.0 },
          { t: 0.93, v: 34.0 },
          { t: 1.0, v: 34.0 },
        ];
        const pawScStops: Array<KeyframeStop> = [
          { t: 0.0, v: 0.72 },
          { t: 0.21, v: 1.0 },
          { t: 0.84, v: 0.92 },
          { t: 0.93, v: 0.72 },
          { t: 1.0, v: 0.72 },
        ];
        const pawDx = sampleCatCurve(wave, pawDxStops);
        const pawDy = sampleCatCurve(wave, pawDyStops);
        const pawRot = sampleCatCurve(wave, pawRotStops);
        const pawSc = sampleCatCurve(wave, pawScStops);

        this.ctx.save();
        this.ctx.globalAlpha = pawAlpha;
        this.ctx.translate(94 + pawDx, 79 + pawDy);
        this.ctx.rotate((pawRot * Math.PI) / 180);
        this.ctx.scale(pawSc, pawSc);
        this.ctx.translate(-94, -79);

        // Soft subtle shadow behind raised arm
        this.drawSoftRadialEllipse(
          97.5,
          59.5,
          4.8,
          7.4,
          24.0,
          'rgba(75, 70, 96, 0.10)',
          'rgba(75, 70, 96, 0.05)',
          'rgba(75, 70, 96, 0.0)'
        );

        // Linear gradient `pawCoat` matching iOS HerCat.pawCoat + feathered lower shoulder seam into coat
        const pawCoat = this.ctx.createLinearGradient(106, 50, 91.5, 83.5);
        pawCoat.addColorStop(0.0, 'rgba(236, 239, 255, 1.0)');
        pawCoat.addColorStop(0.52, 'rgba(212, 220, 255, 1.0)');
        pawCoat.addColorStop(0.74, 'rgba(199, 207, 248, 0.94)');
        pawCoat.addColorStop(0.88, 'rgba(195, 203, 246, 0.42)');
        pawCoat.addColorStop(1.0, 'rgba(195, 203, 246, 0.0)');
        this.ctx.fillStyle = pawCoat;
        this.ctx.beginPath();
        this.ctx.moveTo(88.5, 77.5);
        this.ctx.bezierCurveTo(90, 69, 94.5, 59, 97.4, 54.4);
        this.ctx.bezierCurveTo(100.4, 49.4, 108, 48.8, 111.8, 53.6);
        this.ctx.bezierCurveTo(115.4, 58.2, 113.3, 65.6, 108.6, 72.6);
        this.ctx.bezierCurveTo(105.2, 77.6, 101.4, 82.5, 96.4, 83.5);
        this.ctx.bezierCurveTo(91.4, 84.5, 87.5, 82.4, 88.5, 77.5);
        this.ctx.closePath();
        this.ctx.fill();

        // Pink palm pad + 3 rotated toe beans matching iOS HerCat.draw
        this.ctx.save();
        this.ctx.translate(104.8, 59.4);
        this.ctx.rotate((22 * Math.PI) / 180);
        this.ctx.fillStyle = 'rgba(255, 163, 190, 0.82)';
        this.drawOval(-3.4, -0.2, 6.8, 5.0);
        for (let b = 0; b < WAVE_PAW_TOE_BEANS.length; b++) {
          const bean = WAVE_PAW_TOE_BEANS[b];
          this.ctx.save();
          this.ctx.translate(bean.tx, bean.ty);
          if (Math.abs(bean.rotDeg) > 0.01) {
            this.ctx.rotate((bean.rotDeg * Math.PI) / 180);
          }
          this.drawOval(-bean.rx, -bean.ry, bean.rx * 2, bean.ry * 2);
          this.ctx.restore();
        }
        this.ctx.restore();

        this.ctx.restore();
      }
    }

    this.ctx.restore();
  }

  build() {
    Canvas(this.ctx)
      .width(this.sizeVp)
      .height(this.sizeVp)
      .onReady(() => {
        this.canvasReady = true;
        this.drawCatFrame();
      })
  }
}

// --- Secure Credential & MCP Authorization Card (`HerSecureCardView`) ---

@Component
struct HerSecureCardView {
  @Prop card: HerSecureCardDto = {
    cardId: '',
    kind: 'connect',
    askedByOwner: true,
    phase: 'form',
    endedOutcome: '',
    endedSummary: '',
    note: '',
    headerLabel: '',
    title: '',
    target: '',
    url: '',
    description: '',
    primaryButtonLabel: '',
    secondaryButtonLabel: '',
    connectorName: '',
    isCommand: false,
    isKeyRotate: false,
    reconnect: false,
    isChromeTakeover: false,
    isAppFill: false,
    isVerifyOnly: false,
    isHttps: true,
    fields: [],
  };
  @Prop machineName: string = '';
  @Prop @Watch('onConvOnlineChanged') convOnline: boolean = true;
  @Prop @Watch('onBackgroundEpochChanged') backgroundEpoch: number = 0;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State fieldValues: Record<string, string> = {};
  @State revealedIds: Array<string> = [];
  @State submitting: boolean = false;

  onConvOnlineChanged(): void {
    if (!this.convOnline) {
      this.wipeSecrets();
    }
  }

  onBackgroundEpochChanged(): void {
    // Re-mask any revealed secret fields immediately when app enters background
    this.revealedIds = [];
  }

  aboutToDisappear(): void {
    this.wipeSecrets();
  }

  private wipeSecrets(): void {
    const empty: Record<string, string> = {};
    this.fieldValues = empty;
    this.revealedIds = [];
  }

  private fieldValue(id: string): string {
    const v = this.fieldValues[id];
    return v !== undefined ? v : '';
  }

  private setFieldValue(id: string, val: string): void {
    const next: Record<string, string> = {};
    const keys = Object.keys(this.fieldValues);
    for (let i = 0; i < keys.length; i++) {
      const k = keys[i];
      next[k] = this.fieldValues[k];
    }
    next[id] = val;
    this.fieldValues = next;
  }

  private isRevealed(id: string): boolean {
    return this.revealedIds.includes(id);
  }

  private toggleRevealed(id: string): void {
    if (this.revealedIds.includes(id)) {
      this.revealedIds = this.revealedIds.filter((x: string) => x !== id);
    } else {
      const next = this.revealedIds.slice();
      next.push(id);
      this.revealedIds = next;
    }
  }

  private canSubmitForm(): boolean {
    if (this.submitting || !this.convOnline) return false;
    for (let i = 0; i < this.card.fields.length; i++) {
      const f = this.card.fields[i];
      const v = this.fieldValue(f.id);
      if (f.secret ? v.length === 0 : v.trim().length === 0) {
        return false;
      }
    }
    return true;
  }

  private async reopenConnectSignIn(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.submitting || !this.convOnline) return;
    triggerLightHaptic();
    try {
      if (this.card.connectorName.length > 0) {
        await eng.her.startProviderOAuth(`mcp:${this.card.connectorName}`, new PaneConsoleLoopbackFetcher());
      } else if (this.card.url.length > 0) {
        await AppStore.instance.openExternalUrl(this.card.url);
      }
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private async submitDecision(decision: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.submitting) return;
    if (!this.convOnline && decision !== 'decline') return;
    const snapshot: Record<string, string> = {};
    for (let i = 0; i < this.card.fields.length; i++) {
      const f = this.card.fields[i];
      const raw = this.fieldValue(f.id);
      snapshot[f.id] = f.secret ? raw : raw.trim();
    }
    // Immediately wipe transient values & reveal state from UI memory before RPC
    this.wipeSecrets();
    this.submitting = true;
    triggerLightHaptic();
    try {
      await eng.her.answerSecureCard(this.card.cardId, decision, snapshot);
      if (decision === 'approve' && this.card.kind === 'connect' && this.card.fields.length === 0 && !this.card.isCommand) {
        await eng.her.startProviderOAuth(`mcp:${this.card.connectorName}`, new PaneConsoleLoopbackFetcher());
      }
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.submitting = false;
    }
  }

  build() {
    if (this.card.phase === 'ended') {
      Row({ space: 8 }) {
        HermeshSymbol({
          name: this.card.endedOutcome === 'done' ? 'checkmark.circle.fill' : 'lock.fill',
          sizeVp: 15,
          color: this.card.endedOutcome === 'done' ? this.palette.success : this.palette.inkSecondary,
        })
        Text(this.card.endedSummary)
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
          .layoutWeight(1)
        if (this.card.kind === 'connect' && this.card.endedOutcome === 'done' && this.card.connectorName.length > 0) {
          Text(L('Manage'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .padding({ left: 10, right: 10, top: 5, bottom: 5 })
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(12)
            .onClick(() => {
              AppStore.instance.pushRoute(createRouteEntry('HerConnector', this.card.connectorName));
            })
        }
      }
      .width('100%')
      .padding({ left: 12, right: 12, top: 9, bottom: 9 })
      .backgroundColor(this.palette.surface)
      .borderRadius(14)
      .border({ width: 0.5, color: this.palette.border })
    } else {
      Column() {
        Column({ space: 11 }) {
          if (this.card.kind === 'site_login' && !this.card.isChromeTakeover) {
            // Direct site / app login header matching iOS HerSecureCard.siteLoginForm
            Row({ space: 10 }) {
              Row() {
                HermeshSymbol({
                  name: this.card.isAppFill
                    ? 'macwindow'
                    : this.card.isHttps
                      ? 'checkmark.shield'
                      : 'lock.fill',
                  sizeVp: 18,
                  color:
                    this.card.isHttps || this.card.isAppFill
                      ? this.palette.success
                      : this.palette.inkSecondary,
                })
              }
              .width(36)
              .height(36)
              .borderRadius(10)
              .backgroundColor(
                this.card.isHttps || this.card.isAppFill
                  ? this.palette.successSoft
                  : this.palette.surfaceElevated
              )
              .justifyContent(FlexAlign.Center)

              Column({ space: 2 }) {
                Row({ space: 6 }) {
                  Text(this.card.target)
                    .fontSize(15.5)
                    .fontWeight(FontWeight.Bold)
                    .fontColor(this.palette.ink)
                    .maxLines(1)
                    .copyOption(CopyOptions.LocalDevice)
                  if (this.card.isHttps || this.card.isAppFill) {
                    Text(this.card.isAppFill ? L('App') : 'HTTPS')
                      .fontSize(10.5)
                      .fontWeight(FontWeight.Bold)
                      .fontColor(this.palette.success)
                      .backgroundColor(this.palette.successSoft)
                      .borderRadius(8)
                      .padding({ left: 6, right: 6, top: 2, bottom: 2 })
                  }
                }
                Text(this.card.headerLabel.length > 0 ? this.card.headerLabel : this.card.title)
                  .fontSize(12)
                  .fontColor(this.palette.inkSecondary)
                  .maxLines(1)
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)
            }
            .width('100%')
          } else {
            // MCP Connect & Chrome Takeover header line
            Row({ space: 6 }) {
              HermeshSymbol({
                name: 'lock.fill',
                sizeVp: 13,
                color: this.palette.inkSecondary,
              })
              Text(this.card.headerLabel)
                .fontSize(12)
                .fontColor(this.palette.inkSecondary)
                .maxLines(1)
                .layoutWeight(1)
              if (this.card.isHttps || this.card.isAppFill) {
                Text(this.card.isAppFill ? L('App') : 'HTTPS')
                  .fontSize(10.5)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.success)
                  .backgroundColor(this.palette.successSoft)
                  .borderRadius(8)
                  .padding({ left: 6, right: 6, top: 2, bottom: 2 })
              }
            }
            .width('100%')

            // Title & target host / command
            Column({ space: 3 }) {
              Text(this.card.title)
                .fontSize(13)
                .fontColor(this.palette.inkSecondary)
              Text(this.card.target)
                .fontSize(15.5)
                .fontWeight(FontWeight.Bold)
                .fontFamily(this.card.isCommand ? 'monospace' : 'sans-serif')
                .fontColor(this.palette.ink)
                .copyOption(CopyOptions.LocalDevice)
              if (this.card.url.length > 0 && this.card.url !== this.card.target) {
                Text(this.card.url)
                  .fontSize(11.5)
                  .fontColor(this.palette.inkTertiary)
                  .maxLines(1)
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }

          if (!this.card.askedByOwner) {
            Row({ space: 6 }) {
              HermeshSymbol({
                name: 'exclamationmark.triangle.fill',
                sizeVp: 14,
                color: this.palette.warning,
              })
              Text(L('You didn’t request this'))
                .fontSize(12)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.warning)
            }
            .width('100%')
            .padding({ left: 10, right: 10, top: 6, bottom: 6 })
            .backgroundColor(this.palette.warningSoft)
            .borderRadius(10)
          }

          if (this.card.description.length > 0 && (this.card.kind !== 'site_login' || this.card.isChromeTakeover)) {
            Text(this.card.description)
              .fontSize(12.5)
              .lineHeight(18)
              .fontColor(this.palette.inkSecondary)
              .width('100%')
          }

          if (this.card.phase === 'signIn') {
            Row({ space: 8 }) {
              LoadingProgress()
                .width(18)
                .height(18)
                .color(this.palette.inkSecondary)
              Text(
                this.card.isChromeTakeover
                  ? herL('Sign in natively in Chrome. Model access is paused.')
                  : herL('Waiting for you to sign in and authorize in your browser…')
              )
                .fontSize(12.5)
                .fontColor(this.palette.inkSecondary)
                .layoutWeight(1)
            }
            .width('100%')

            if (!this.convOnline) {
              Text(
                this.card.isChromeTakeover
                  ? L('%@ is offline. Secrets are not queued offline.', this.machineName)
                  : L('%@ is offline. Credentials aren’t saved or queued offline.', this.machineName)
              )
                .fontSize(12)
                .fontColor(this.palette.inkSecondary)
                .width('100%')
            }

            Row({ space: 8 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13)
                .enabled(this.convOnline && !this.submitting)
                .opacity(this.convOnline && !this.submitting ? 1.0 : 0.45)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(12)
                .onClick(() => {
                  this.submitDecision('decline');
                })
              if (this.card.kind === 'connect') {
                Button(L('Open Sign-In Page Again'))
                  .layoutWeight(1)
                  .height(38)
                  .fontSize(12.5)
                  .enabled(this.convOnline && !this.submitting)
                  .opacity(this.convOnline && !this.submitting ? 1.0 : 0.45)
                  .backgroundColor(this.palette.surfaceElevated)
                  .fontColor(this.palette.ink)
                  .borderRadius(12)
                  .onClick(() => {
                    this.reopenConnectSignIn();
                  })
              } else if (this.card.isChromeTakeover) {
                Button(herL('Bring Tab to Front'))
                  .layoutWeight(1)
                  .height(38)
                  .fontSize(12.5)
                  .enabled(this.convOnline && !this.submitting)
                  .opacity(this.convOnline && !this.submitting ? 1.0 : 0.45)
                  .backgroundColor(this.palette.surfaceElevated)
                  .fontColor(this.palette.ink)
                  .borderRadius(12)
                  .onClick(() => {
                    this.submitDecision('takeover_start');
                  })
                Button(herL('I’m Signed In'))
                  .layoutWeight(1)
                  .height(38)
                  .fontSize(12.5)
                  .fontWeight(FontWeight.Medium)
                  .enabled(this.convOnline && !this.submitting)
                  .opacity(this.convOnline && !this.submitting ? 1.0 : 0.45)
                  .backgroundColor(this.palette.brandAccent)
                  .fontColor('#FFFFFF')
                  .borderRadius(12)
                  .onClick(() => {
                    this.submitDecision('takeover_done');
                  })
              }
            }
            .width('100%')
          } else {
            // Transient credential fields with inline 28x28 eye/eye.slash button inside input row
            ForEach(
              this.card.fields,
              (f: HerSecureCardFieldDto) => {
                Row({ space: 4 }) {
                  TextInput({
                    text: this.fieldValue(f.id),
                    placeholder: f.label,
                  })
                    .type(
                      f.secret && !this.isRevealed(f.id)
                        ? InputType.Password
                        : InputType.Normal
                    )
                    .showPasswordIcon(false)
                    .layoutWeight(1)
                    .height(40)
                    .fontSize(14)
                    .fontColor(this.palette.ink)
                    .placeholderColor(this.palette.inkTertiary)
                    .backgroundColor('transparent')
                    .padding({ left: 0, right: 0 })
                    .enabled(!this.submitting && this.convOnline)
                    .onChange((v: string) => {
                      this.setFieldValue(f.id, v);
                    })

                  if (f.secret) {
                    Row() {
                      HermeshSymbol({
                        name: this.isRevealed(f.id) ? 'eye.slash' : 'eye',
                        sizeVp: 16,
                        color: this.palette.inkSecondary,
                      })
                    }
                    .width(28)
                    .height(28)
                    .borderRadius(8)
                    .justifyContent(FlexAlign.Center)
                    .enabled(!this.submitting && this.convOnline)
                    .opacity(this.convOnline ? 1.0 : 0.45)
                    .onClick(() => {
                      if (!this.convOnline || this.submitting) return;
                      triggerLightHaptic();
                      this.toggleRevealed(f.id);
                    })
                  }
                }
                .width('100%')
                .height(42)
                .padding({ left: 12, right: f.secret ? 6 : 12 })
                .backgroundColor(this.palette.surfaceElevated)
                .borderRadius(12)
                .alignItems(VerticalAlign.Center)
              },
              (f: HerSecureCardFieldDto) =>
                `scf-${this.card.cardId}-${f.id}-${this.isRevealed(f.id) ? '1' : '0'}-${this.convOnline ? 'up' : 'dn'}`
            )

            if (!this.convOnline) {
              Text(
                this.card.isChromeTakeover
                  ? L('%@ is offline. Secrets are not queued offline.', this.machineName)
                  : L('%@ is offline. Credentials aren’t saved or queued offline.', this.machineName)
              )
                .fontSize(12)
                .fontColor(this.palette.inkSecondary)
                .width('100%')
            }

            if (this.card.note.length > 0) {
              Text(this.card.note)
                .fontSize(12)
                .fontColor(this.palette.danger)
                .width('100%')
            }

            Row({ space: 8 }) {
              Button(this.card.secondaryButtonLabel)
                .layoutWeight(1)
                .height(40)
                .fontSize(13)
                .enabled(this.convOnline && !this.submitting)
                .opacity(this.convOnline && !this.submitting ? 1.0 : 0.45)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(12)
                .onClick(() => {
                  this.submitDecision('decline');
                })

              Row({ space: 5 }) {
                if (this.card.kind === 'site_login' && !this.card.isChromeTakeover) {
                  HermeshSymbol({
                    name: 'lock.fill',
                    sizeVp: 13,
                    color: '#FFFFFF',
                  })
                }
                Text(this.submitting ? L('Connecting…') : this.card.primaryButtonLabel)
                  .fontSize(13.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor('#FFFFFF')
                  .maxLines(1)
              }
              .layoutWeight(1)
              .height(40)
              .padding({ left: 10, right: 10 })
              .backgroundColor(this.palette.brandAccent)
              .borderRadius(12)
              .justifyContent(FlexAlign.Center)
              .enabled(this.canSubmitForm())
              .opacity(this.canSubmitForm() ? 1.0 : 0.45)
              .onClick(() => {
                if (!this.canSubmitForm()) return;
                if (this.card.kind === 'connect') {
                  this.submitDecision('approve');
                } else if (this.card.isChromeTakeover) {
                  this.submitDecision('takeover_start');
                } else {
                  this.submitDecision('fill');
                }
              })
            }
            .width('100%')
          }
        }
        .width('100%')
        .padding(14)
        .alignItems(HorizontalAlign.Start)

        if (this.card.kind === 'site_login' && !this.card.isChromeTakeover) {
          Divider()
            .color(this.palette.borderSubtle)
            .strokeWidth(0.5)

          Row({ space: 6 }) {
            HermeshSymbol({
              name: 'lock.fill',
              sizeVp: 12,
              color: this.palette.success,
            })
            Text(
              this.card.isAppFill
                ? L('Filled directly into app · never saved or seen by AI')
                : L('Filled directly · never saved or seen by AI')
            )
              .fontSize(11.5)
              .fontColor(this.palette.inkSecondary)
              .maxLines(2)
              .layoutWeight(1)
          }
          .width('100%')
          .padding({ left: 14, right: 14, top: 9, bottom: 9 })
          .backgroundColor(this.palette.surfaceElevated)
        }
      }
      .width('100%')
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .clip(true)
      .border({ width: 0.5, color: this.palette.border })
      .alignItems(HorizontalAlign.Start)
    }
  }
}

// --- Conversational No-Model Onboarding (`HerOnboardingCardView`) ---

@Component
struct HerOnboardingCardView {
  @Prop botName: string = 'Her';
  @Prop machineName: string = '';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State mode: string = 'ways'; // 'ways' | 'chatgpt' | 'plans' | 'providers' | 'key'
  @State triedAnotherWay: boolean = false;
  @State selectedProviderId: string = '';
  @State selectedProviderTitle: string = '';
  @State selectedIsPlan: boolean = false;
  @State selectedKeyUrl: string = '';
  @State liveKeyUrls: Record<string, string> = {};
  @State keyInput: string = '';
  @State busy: boolean = false;
  @State errorMessage: string = '';

  aboutToAppear(): void {
    this.loadLiveProviderKeyUrls();
  }

  private async loadLiveProviderKeyUrls(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    try {
      const m = await eng.her.loadModelsAndProviders();
      const map: Record<string, string> = {};
      const allRows: Array<HerProviderRowDto> = m.availablePlans
        .concat(m.addedPlans)
        .concat(m.availableKeyProviders)
        .concat(m.configuredProviders);
      for (let i = 0; i < allRows.length; i++) {
        const row = allRows[i];
        if (row.keyUrl.length > 0) {
          map[row.id] = row.keyUrl;
        }
      }
      this.liveKeyUrls = map;
    } catch {
      // Fall back to static catalog key URLs
    }
  }

  private resolvedKeyUrl(): string {
    const live = this.liveKeyUrls[this.selectedProviderId];
    if (live !== undefined && live.length > 0) {
      return live;
    }
    return this.selectedKeyUrl;
  }

  private chooseAnotherWay(): void {
    triggerLightHaptic();
    this.busy = false;
    this.keyInput = '';
    this.errorMessage = '';
    this.triedAnotherWay = true;
    this.mode = 'ways';
  }

  private async startChatGptSignIn(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.mode = 'chatgpt';
    this.busy = true;
    this.errorMessage = '';
    triggerLightHaptic();
    try {
      const res = await eng.her.startProviderOAuth('chatgpt', new PaneConsoleLoopbackFetcher());
      if (res.state === 'failed') {
        this.errorMessage =
          res.errorMessage.length > 0
            ? res.errorMessage
            : herL('I couldn’t connect to ChatGPT this time. You can try again, or pick another way.');
        this.mode = 'ways';
      }
    } catch (err) {
      this.errorMessage = err instanceof Error ? err.message : String(err);
      this.mode = 'ways';
    } finally {
      this.busy = false;
    }
  }

  private async pickPlanOrProvider(spec: OnboardingProviderSpec): Promise<void> {
    triggerLightHaptic();
    this.errorMessage = '';
    if (spec.useOpenCodeOAuth) {
      const eng = AppStore.instance.getEngine();
      if (eng === null || this.busy) return;
      this.busy = true;
      try {
        const res = await eng.her.startProviderOAuth('opencode', new PaneConsoleLoopbackFetcher());
        if (res.state === 'failed' && res.errorMessage.length > 0) {
          this.errorMessage = res.errorMessage;
        }
      } catch (err) {
        this.errorMessage = err instanceof Error ? err.message : String(err);
      } finally {
        this.busy = false;
      }
      return;
    }
    this.selectedProviderId = spec.id;
    this.selectedProviderTitle = spec.isPlan ? herL(spec.titleKey) : spec.titleKey;
    this.selectedIsPlan = spec.isPlan;
    this.selectedKeyUrl = spec.defaultKeyUrl;
    this.keyInput = '';
    this.mode = 'key';
  }

  private async submitApiKey(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const rawKey = this.keyInput.trim();
    // Wipe API key from component state immediately upon submit
    this.keyInput = '';
    if (eng === null || rawKey.length === 0 || this.busy || this.selectedProviderId.length === 0) {
      return;
    }
    this.busy = true;
    this.errorMessage = '';
    triggerLightHaptic();
    try {
      const res = await eng.her.setOnboardingApiKey(this.selectedProviderId, rawKey);
      if (res.verified) {
        AppStore.instance.showToast(L('Connected to %@', this.selectedProviderTitle));
      } else if (this.selectedIsPlan) {
        AppStore.instance.showToast(L('Saved. A plan’s key can only be checked on the first reply.'));
      } else {
        AppStore.instance.showToast(
          L('Saved. I couldn’t check the key with %@ yet, so let’s carry on.', this.selectedProviderTitle)
        );
      }
    } catch (err) {
      this.errorMessage = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  @Builder
  renderOnboardingOwnerBubble(text: string) {
    Row() {
      Blank()
      Row() {
        Text(text)
          .fontSize(15)
          .lineHeight(21)
          .fontColor(this.palette.bubbleText)
      }
      .padding({ left: 14, right: 14, top: 9, bottom: 9 })
      .backgroundColor(this.palette.bubble)
      .borderRadius(18)
      .constraintSize({ maxWidth: '84%' })
    }
    .width('100%')
  }

  @Builder
  renderOnboardingHerBubble(text: string, showError: boolean) {
    Column({ space: 6 }) {
      Text(text)
        .fontSize(15)
        .lineHeight(22)
        .fontColor(this.palette.ink)

      if (showError && this.errorMessage.length > 0) {
        Text(this.errorMessage)
          .fontSize(12.5)
          .fontColor(this.palette.danger)
      }
    }
    .padding({ left: 14, right: 14, top: 10, bottom: 10 })
    .backgroundColor(this.palette.surface)
    .borderRadius(18)
    .border({ width: 0.5, color: this.palette.border })
    .constraintSize({ maxWidth: '92%' })
    .alignItems(HorizontalAlign.Start)
  }

  build() {
    Column({ space: 10 }) {
      // Her's initial conversational greeting bubble
      this.renderOnboardingHerBubble(
        herL(
          'Hi, I’m %@. I work on %@. Before we start, I need a model to think and answer with. Pick a way to connect one.',
          this.botName,
          this.machineName
        ),
        this.mode === 'ways' && !this.triedAnotherWay
      )

      if (this.mode === 'ways') {
        if (this.triedAnotherWay) {
          this.renderOnboardingOwnerBubble(herL('Try Another Way'))
          this.renderOnboardingHerBubble(L('Sure. Which way instead?'), true)
        }

        Column() {
          this.renderChoiceRow(
            herL('Sign In with ChatGPT'),
            herL('Use your ChatGPT subscription; you sign in in your browser'),
            false,
            true,
            () => {
              this.startChatGptSignIn();
            }
          )
          this.renderChoiceRow(
            herL('Connect a Token Plan'),
            herL('A model plan you subscribe to, such as Bailian, Volcengine Ark or GLM'),
            false,
            true,
            () => {
              triggerLightHaptic();
              this.errorMessage = '';
              this.mode = 'plans';
            }
          )
          this.renderChoiceRow(
            herL('Enter an API Key'),
            herL('A key from DeepSeek, OpenAI, Anthropic and others'),
            false,
            false,
            () => {
              triggerLightHaptic();
              this.errorMessage = '';
              this.mode = 'providers';
            }
          )
        }
        .width('100%')
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .border({ width: 0.5, color: this.palette.border })

        if (!this.triedAnotherWay) {
          Text(herL('Keys and sign-ins stay on %@', this.machineName))
            .fontSize(12)
            .fontColor(this.palette.inkTertiary)
            .padding({ left: 4 })
        }
      } else if (this.mode === 'chatgpt') {
        this.renderOnboardingOwnerBubble(herL('Sign In with ChatGPT'))

        Column({ space: 10 }) {
          Row({ space: 8 }) {
            LoadingProgress()
              .width(18)
              .height(18)
              .color(this.palette.inkSecondary)
            Text(herL('I’ve opened ChatGPT’s sign-in page. Come back here once you’ve signed in.'))
              .fontSize(14.5)
              .lineHeight(21)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
          }
          .width('100%')
          .padding(14)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })

          Text(herL('Try Another Way'))
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .padding({ left: 14, right: 14, top: 8, bottom: 8 })
            .backgroundColor(this.palette.surface)
            .borderRadius(17)
            .border({ width: 0.5, color: this.palette.border })
            .onClick(() => {
              this.chooseAnotherWay();
            })
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
      } else if (this.mode === 'plans') {
        this.renderOnboardingOwnerBubble(herL('Connect a Token Plan'))
        this.renderOnboardingHerBubble(herL('Which plan?'), true)

        Column({ space: 8 }) {
          Column() {
            ForEach(
              ONBOARDING_PLAN_SPECS,
              (spec: OnboardingProviderSpec, idx: number) => {
                this.renderChoiceRow(
                  herL(spec.titleKey),
                  herL(spec.noteKey),
                  spec.id === this.selectedProviderId,
                  idx < ONBOARDING_PLAN_SPECS.length - 1,
                  () => {
                    this.pickPlanOrProvider(spec);
                  }
                )
              },
              (spec: OnboardingProviderSpec) =>
                `plan-${spec.id}-${spec.id === this.selectedProviderId ? 'sel' : ''}`
            )
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })

          Text(herL('Try Another Way'))
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .padding({ left: 4, top: 4, bottom: 4 })
            .onClick(() => {
              this.chooseAnotherWay();
            })
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
      } else if (this.mode === 'providers') {
        this.renderOnboardingOwnerBubble(herL('Enter an API Key'))
        this.renderOnboardingHerBubble(herL('Which provider?'), true)

        Column({ space: 8 }) {
          Column() {
            ForEach(
              ONBOARDING_KEY_SPECS,
              (spec: OnboardingProviderSpec, idx: number) => {
                this.renderChoiceRow(
                  spec.titleKey,
                  herL(spec.noteKey),
                  spec.id === this.selectedProviderId,
                  idx < ONBOARDING_KEY_SPECS.length - 1,
                  () => {
                    this.pickPlanOrProvider(spec);
                  }
                )
              },
              (spec: OnboardingProviderSpec) =>
                `prov-${spec.id}-${spec.id === this.selectedProviderId ? 'sel' : ''}`
            )
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })

          Text(herL('Try Another Way'))
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .padding({ left: 4, top: 4, bottom: 4 })
            .onClick(() => {
              this.chooseAnotherWay();
            })
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
      } else if (this.mode === 'key') {
        this.renderOnboardingOwnerBubble(
          this.selectedIsPlan ? herL('Connect a Token Plan') : herL('Enter an API Key')
        )
        this.renderOnboardingHerBubble(
          this.selectedIsPlan ? herL('Which plan?') : herL('Which provider?'),
          false
        )
        this.renderOnboardingOwnerBubble(this.selectedProviderTitle)
        this.renderOnboardingHerBubble(
          herL(
            'Paste your %@ API key below. It’s kept only in %@’s credential store: it won’t show in our conversation, and it’s never sent to the model.',
            this.selectedProviderTitle,
            this.machineName
          ),
          true
        )

        Column({ space: 10 }) {
          Row({ space: 8 }) {
            TextInput({
              text: this.keyInput,
              placeholder: L('API Key'),
            })
              .type(InputType.Password)
              .showPasswordIcon(false)
              .layoutWeight(1)
              .height(40)
              .fontSize(14)
              .fontColor(this.palette.ink)
              .placeholderColor(this.palette.inkTertiary)
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(12)
              .enabled(!this.busy)
              .onChange((v: string) => {
                this.keyInput = v;
              })
              .onSubmit(() => {
                this.submitApiKey();
              })

            Button(this.busy ? herL('Checking…') : L('Save'))
              .height(40)
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .enabled(!this.busy && this.keyInput.trim().length > 0)
              .opacity(!this.busy && this.keyInput.trim().length > 0 ? 1.0 : 0.45)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(12)
              .onClick(() => {
                this.submitApiKey();
              })
          }
          .width('100%')

          if (this.resolvedKeyUrl().length > 0) {
            Row({ space: 4 }) {
              Text(L('Get a key from %@', this.selectedProviderTitle))
                .fontSize(13)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.brandAccent)
              HermeshSymbol({
                name: 'arrow.up.right',
                sizeVp: 13,
                color: this.palette.brandAccent,
                strokeWidth: 2.0,
              })
            }
            .padding({ top: 2, bottom: 2 })
            .onClick(() => {
              const url = this.resolvedKeyUrl();
              if (url.length > 0) {
                triggerLightHaptic();
                AppStore.instance.openExternalUrl(url);
              }
            })
          }

          Text(herL('Try Another Way'))
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .padding({ top: 2, bottom: 2 })
            .onClick(() => {
              this.chooseAnotherWay();
            })
        }
        .width('100%')
        .padding(14)
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .border({ width: 0.5, color: this.palette.border })
        .alignItems(HorizontalAlign.Start)
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderChoiceRow(
    title: string,
    subtitle: string,
    isSelected: boolean,
    showDivider: boolean,
    onTap: () => void
  ) {
    Column() {
      Row({ space: 10 }) {
        Column({ space: 2 }) {
          Text(title)
            .fontSize(15)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
          if (subtitle.length > 0) {
            Text(subtitle)
              .fontSize(12.5)
              .fontColor(this.palette.inkSecondary)
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        HermeshSymbol({
          name: isSelected ? 'checkmark' : 'chevron.right',
          sizeVp: 14,
          color: isSelected ? this.palette.brandAccent : this.palette.inkTertiary,
          strokeWidth: isSelected ? 2.1 : 1.75,
        })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 12 })
      .onClick(() => {
        onTap();
      })

      if (showDivider) {
        Divider()
          .color(this.palette.borderSubtle)
          .strokeWidth(0.5)
          .margin({ left: 16 })
      }
    }
    .width('100%')
  }
}

// --- Main Exported `HerPane` Component ---

@Component
export struct HerPane {
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop herState: HerMainStateDto = createDefaultHerMainState();
  @Prop backgroundEpoch: number = 0;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State turningOnMachineId: string = '';
  @State taskListOpen: boolean = false;
  @State moreMenuOpen: boolean = false;
  @State envPickerOpen: boolean = false;
  @State addEnvSheetOpen: boolean = false;
  @State attachPopoverOpen: boolean = false;
  @State connectorsSheetOpen: boolean = false;
  @State connectorsLoading: boolean = false;
  @State quickConnectors: Array<HerConnectorItemDto> = [];
  @State aiConsentDialogOpen: boolean = false;
  @State pendingConsentPayload: PendingSendPayload | null = null;

  @State composerText: string = '';
  @State suppressNextPasteCheck: boolean = false;
  @State stagedQuotes: Array<HerReplyQuoteDto> = [];
  @State stagedPhotos: Array<StagedComposerPhoto> = [];
  @State stagedFiles: Array<StagedComposerFile> = [];
  @State markSheetQuote: HerReplyQuoteDto | null = null;
  @State markNoteDraft: string = '';
  @State editingStagedQuoteIndex: number = -1;

  @State approvalScope: string = 'once';
  @State approvalSubmitting: boolean = false;

  @State capsuleJumpCursor: number = 0;
  @State capsuleJumpBanner: string = '';
  @State highlightedRowKey: string = '';
  @State activeActionRowKey: string = '';

  @State previewSheetOpen: boolean = false;
  @State previewTitle: string = '';
  @State previewMarkdown: string = '';
  @State previewImageBase64: string = '';
  @State previewImageMime: string = 'image/png';
  @State previewLocalBytes: Uint8Array | null = null;

  private chatScroller: Scroller = new Scroller();
  private storeUnsub: (() => void) | null = null;
  private rowYOffsets: Record<string, number> = {};
  private lastCapsuleTapMs: number = 0;
  private lastCapsuleSessionId: string = '';

  aboutToAppear(): void {
    this.consumeStoredHerDraft();
    this.storeUnsub = AppStore.instance.subscribe(() => {
      this.consumeStoredHerDraft();
    });
  }

  aboutToDisappear(): void {
    if (this.storeUnsub !== null) {
      this.storeUnsub();
      this.storeUnsub = null;
    }
  }

  private consumeStoredHerDraft(): void {
    const saved: ComposerDraftDto = AppStore.instance.getComposerDraft('her-main');
    if (saved.text.length > 0 || saved.quotes.length > 0) {
      if (saved.text.length > 0) {
        this.suppressNextPasteCheck = true;
        this.composerText = saved.text;
      }
      if (saved.quotes.length > 0) {
        const nextQuotes: Array<HerReplyQuoteDto> = this.stagedQuotes.slice();
        for (let i = 0; i < saved.quotes.length; i++) {
          const mq: MessageQuoteDto = saved.quotes[i];
          const hq: HerReplyQuoteDto = {
            ref: mq.itemId,
            own: mq.own,
            text: mq.text,
            partial: mq.partial,
            note: mq.note,
            mark: mq.mark,
          };
          nextQuotes.push(hq);
        }
        this.stagedQuotes = nextQuotes;
      }
      AppStore.instance.clearComposerDraft('her-main');
    }
  }

  private shouldShowMenuButton(): boolean {
    return !AppStore.instance.isSidebarExpanded() && !AppStore.instance.isRailVisible();
  }

  private activeMachineDto(): MachineDto | null {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.herState.machineId) {
        return this.world.machines[i];
      }
    }
    return null;
  }

  private canOpenRemoteDesktop(): boolean {
    const m = this.activeMachineDto();
    if (m === null) return false;
    return !m.local && m.online && m.screenAvailable && !m.screenOff;
  }

  private isHerConvOnline(): boolean {
    if (this.herState.statusPhase === 'offline') return false;
    for (let i = 0; i < this.herState.availableMachines.length; i++) {
      const hm = this.herState.availableMachines[i];
      if (hm.machineId === this.herState.machineId) {
        if (!hm.online) return false;
        break;
      }
    }
    const m = this.activeMachineDto();
    if (m !== null) {
      if (!m.online) return false;
      if (!m.local && !AppStore.instance.isDemo && !this.world.status.relayConnected) return false;
    }
    return true;
  }

  private canManageHerConfiguration(): boolean {
    if (!this.isHerConvOnline()) return false;
    for (let i = 0; i < this.herState.availableMachines.length; i++) {
      const hm = this.herState.availableMachines[i];
      if (hm.machineId === this.herState.machineId) {
        if (!hm.herRunning) return false;
        break;
      }
    }
    const m = this.activeMachineDto();
    if (m !== null && !m.herRunning) return false;
    return true;
  }

  private workingCapsuleAgents(): Array<string> {
    const out: Array<string> = [];
    for (let i = 0; i < this.herState.capsuleTasks.length; i++) {
      const t = this.herState.capsuleTasks[i];
      if (t.status === 'running' && t.agent.length > 0 && !out.includes(t.agent)) {
        out.push(t.agent);
        if (out.length >= 3) return out;
      }
    }
    for (let i = 0; i < this.herState.busyAgentIds.length; i++) {
      const aid = this.herState.busyAgentIds[i];
      if (aid.length > 0 && !out.includes(aid)) {
        out.push(aid);
        if (out.length >= 3) return out;
      }
    }
    return out;
  }

  private openConnectorsQuickSheet(): void {
    this.attachPopoverOpen = false;
    this.connectorsSheetOpen = true;
    this.reloadQuickConnectors();
  }

  private async reloadQuickConnectors(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    this.connectorsLoading = true;
    try {
      const view = await eng.her.loadConnectors();
      this.quickConnectors = view.connected;
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.connectorsLoading = false;
    }
  }

  private async toggleQuickConnector(item: HerConnectorItemDto, isOn: boolean): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || !this.isHerConvOnline() || !item.editable) return;
    triggerLightHaptic();
    const updated: Array<HerConnectorItemDto> = [];
    for (let i = 0; i < this.quickConnectors.length; i++) {
      const cur = this.quickConnectors[i];
      if (cur.name === item.name) {
        const copy: HerConnectorItemDto = {
          name: cur.name,
          title: cur.title,
          curatedId: cur.curatedId,
          editable: cur.editable,
          enabled: isOn,
          disabledBy: cur.disabledBy,
          isCommand: cur.isCommand,
          summary: cur.summary,
          about: cur.about,
          authKind: cur.authKind,
          signedIn: cur.signedIn,
          account: cur.account,
          statusLook: isOn ? cur.statusLook : 'off',
          statusLabel: isOn ? cur.statusLabel : L('Turned off'),
          needsOwnerAction: cur.needsOwnerAction,
          toolsCount: cur.toolsCount,
          errorMessage: cur.errorMessage,
          checkedAt: cur.checkedAt,
          iconDataUri: cur.iconDataUri,
        };
        updated.push(copy);
      } else {
        updated.push(cur);
      }
    }
    this.quickConnectors = updated;
    try {
      await eng.her.setConnectorEnabled(item.name, isOn, item.disabledBy);
      await this.reloadQuickConnectors();
      AppStore.instance.showToast(
        isOn
          ? L('%@ is on: Her can use it from her next step', item.title)
          : L('%@ is off: Her stops using it from her next step', item.title)
      );
    } catch (err) {
      await this.reloadQuickConnectors();
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private herEnabledMachines(): Array<HerMachineOptionDto> {
    return this.herState.availableMachines.filter((m: HerMachineOptionDto) => m.herEnabled);
  }

  private unreadOtherMachine(): HerMachineOptionDto | null {
    let best: HerMachineOptionDto | null = null;
    for (let i = 0; i < this.herState.availableMachines.length; i++) {
      const m = this.herState.availableMachines[i];
      if (m.herEnabled && m.machineId !== this.herState.machineId && m.unreadCount > 0) {
        if (best === null || m.unreadCount > best.unreadCount) {
          best = m;
        }
      }
    }
    return best;
  }

  private progressDotKind(): string {
    if (this.herState.pendingApproval !== null) return 'orange';
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      const posts: Array<HerProgressPostDto> = eng.her.getProgressPosts();
      let hasNow = false;
      for (let i = 0; i < posts.length; i++) {
        if (posts[i].bucket === 'needsYou') return 'orange';
        if (posts[i].bucket === 'now') hasNow = true;
      }
      if (hasNow) return 'blue';
    }
    if (this.herState.busyAgentIds.length > 0) return 'blue';
    return '';
  }

  private hasCapsuleTaskDropdown(): boolean {
    return (
      this.herState.capsuleTasks.length > 0 &&
      (this.herState.capsuleKind === 'waiting' ||
        this.herState.capsuleKind === 'needYou' ||
        this.herState.capsuleKind === 'failed' ||
        this.herState.capsuleKind === 'working')
    );
  }

  private cycleCapsuleTask(): void {
    const tasks = this.herState.capsuleTasks;
    if (tasks.length === 0) return;
    triggerLightHaptic();
    const nowMs = Date.now();
    let idx = 0;
    if (nowMs - this.lastCapsuleTapMs < 5000 && this.lastCapsuleSessionId.length > 0) {
      let prevIdx = -1;
      for (let i = 0; i < tasks.length; i++) {
        if (tasks[i].sessionId === this.lastCapsuleSessionId) {
          prevIdx = i;
          break;
        }
      }
      idx = prevIdx >= 0 ? (prevIdx + 1) % tasks.length : this.capsuleJumpCursor % tasks.length;
    }
    this.capsuleJumpCursor = (idx + 1) % tasks.length;
    const picked = tasks[idx];
    this.lastCapsuleTapMs = nowMs;
    this.lastCapsuleSessionId = picked.sessionId;
    this.capsuleJumpBanner = `${idx + 1} / ${tasks.length} · ${picked.title}`;
    this.scrollToSessionRow(picked.sessionId);
    setTimeout(() => {
      this.capsuleJumpBanner = '';
    }, 2200);
  }

  private scrollToSessionRow(sessionId: string): void {
    let targetIdx = -1;
    let targetKey = '';
    for (let i = 0; i < this.herState.rows.length; i++) {
      const r = this.herState.rows[i];
      if (r.kind === 'session' && r.delegatedSession !== null && r.delegatedSession.sessionId === sessionId) {
        targetIdx = i;
        targetKey = r.key;
        break;
      }
    }
    if (targetIdx < 0) return;
    this.highlightedRowKey = targetKey;
    const recordedY = this.rowYOffsets[targetKey];
    try {
      if (recordedY !== undefined && Number.isFinite(recordedY)) {
        this.chatScroller.scrollTo({
          xOffset: 0,
          yOffset: Math.max(0, recordedY - 116),
          animation: { duration: 260, curve: Curve.EaseOut },
        });
      } else if (targetIdx === 0) {
        this.chatScroller.scrollEdge(Edge.Top);
      } else if (targetIdx >= this.herState.rows.length - 1) {
        this.chatScroller.scrollEdge(Edge.Bottom);
      } else {
        this.chatScroller.scrollToIndex(targetIdx, true, ScrollAlign.CENTER);
      }
    } catch {
      // Best-effort scroll when scroller layout is pending
    }
    setTimeout(() => {
      if (this.highlightedRowKey === targetKey) {
        this.highlightedRowKey = '';
      }
    }, 1800);
  }

  private async turnOnHer(machineId: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.turningOnMachineId.length > 0) return;
    this.turningOnMachineId = machineId;
    triggerLightHaptic();
    try {
      await eng.her.enableHerOnMachine(machineId);
      this.addEnvSheetOpen = false;
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.turningOnMachineId = '';
    }
  }

  private stageQuoteFromRow(refKey: string, own: boolean, fullText: string, snippet: string, mark: boolean): void {
    const clean = snippet.trim().length > 0 ? snippet.trim() : fullText.trim();
    this.activeActionRowKey = '';
    if (clean.length === 0) return;
    const partial = snippet.trim().length > 0 && snippet.trim() !== fullText.trim();
    const q: HerReplyQuoteDto = {
      ref: refKey,
      own: own,
      text: clean.length > 320 ? `${clean.slice(0, 320)}…` : clean,
      partial: partial,
      note: '',
      mark: mark,
    };
    triggerLightHaptic();
    if (mark) {
      this.editingStagedQuoteIndex = -1;
      this.markSheetQuote = q;
      this.markNoteDraft = '';
    } else {
      const next = this.stagedQuotes.slice();
      next.push(q);
      this.stagedQuotes = next;
    }
  }

  private commitMarkNote(): void {
    const q = this.markSheetQuote;
    if (q === null) return;
    const annotated: HerReplyQuoteDto = {
      ref: q.ref,
      own: q.own,
      text: q.text,
      partial: q.partial,
      note: this.markNoteDraft.trim(),
      mark: true,
    };
    const next = this.stagedQuotes.slice();
    if (this.editingStagedQuoteIndex >= 0 && this.editingStagedQuoteIndex < next.length) {
      next[this.editingStagedQuoteIndex] = annotated;
    } else {
      next.push(annotated);
    }
    this.stagedQuotes = next;
    this.editingStagedQuoteIndex = -1;
    this.markSheetQuote = null;
    this.markNoteDraft = '';
  }

  private handleComposerTextChange(nextText: string): void {
    const prev = this.composerText;
    if (this.suppressNextPasteCheck) {
      this.suppressNextPasteCheck = false;
      this.composerText = nextText;
      return;
    }
    const delta = nextText.length - prev.length;
    if (delta > PASTE_ATTACH_THRESHOLD) {
      // Long paste (> 5000 chars): extract pasted segment and attach as `pasted-text.txt`
      let prefixLen = 0;
      const minPrefix = Math.min(prev.length, nextText.length);
      while (prefixLen < minPrefix && prev.charCodeAt(prefixLen) === nextText.charCodeAt(prefixLen)) {
        prefixLen++;
      }
      let suffixLen = 0;
      while (
        suffixLen < prev.length - prefixLen &&
        suffixLen < nextText.length - prefixLen &&
        prev.charCodeAt(prev.length - 1 - suffixLen) === nextText.charCodeAt(nextText.length - 1 - suffixLen)
      ) {
        suffixLen++;
      }
      const pastedChunk = nextText.slice(prefixLen, nextText.length - suffixLen);
      const remaining = prev.slice(0, prefixLen) + prev.slice(prev.length - suffixLen);
      const savedPath = this.savePastedTextFile(pastedChunk);
      if (savedPath.length > 0) {
        const nextFiles = this.stagedFiles.slice();
        const item: StagedComposerFile = {
          id: `paste-${Date.now()}`,
          name: 'pasted-text.txt',
          localPath: savedPath,
          isPasted: true,
          pastedLength: pastedChunk.length,
        };
        nextFiles.push(item);
        this.stagedFiles = nextFiles;
        this.composerText = remaining;
        return;
      }
    }
    this.composerText = nextText;
  }

  private savePastedTextFile(content: string): string {
    try {
      const dir = `${AppStore.instance.tempDir}/her-pasted-${Date.now()}`;
      try {
        fileIo.mkdirSync(dir, true);
      } catch {
        // Directory already exists
      }
      const filePath = `${dir}/pasted-text.txt`;
      const enc = new util.TextEncoder();
      writeBinaryFileAtomic(filePath, enc.encodeInto(content));
      return filePath;
    } catch {
      return '';
    }
  }

  private insertPastedFileAsText(fileItem: StagedComposerFile): void {
    const raw = readBinaryFile(fileItem.localPath);
    if (raw === null) return;
    const dec = new util.TextDecoder('utf-8');
    const restored = dec.decodeToString(raw);
    const merged = this.composerText.length > 0 ? `${this.composerText}\n${restored}` : restored;
    this.suppressNextPasteCheck = true;
    this.composerText = merged;
    this.stagedFiles = this.stagedFiles.filter((f: StagedComposerFile) => f.id !== fileItem.id);
    triggerLightHaptic();
  }

  private async pickAndStagePhotos(): Promise<void> {
    this.attachPopoverOpen = false;
    const picked: Array<PickedLocalFileDto> = await AppStore.instance.pickPhotosFromLibrary(6);
    if (picked.length === 0) return;
    const helper = new util.Base64Helper();
    const next = this.stagedPhotos.slice();
    for (let i = 0; i < picked.length; i++) {
      const p = picked[i];
      const item: StagedComposerPhoto = {
        id: `ph-${Date.now()}-${i}`,
        name: p.name,
        base64Data: helper.encodeToStringSync(p.bytes),
        bytes: p.bytes,
      };
      next.push(item);
    }
    this.stagedPhotos = next;
  }

  private async pickAndStageFiles(): Promise<void> {
    this.attachPopoverOpen = false;
    const picked: Array<PickedLocalFileDto> = await AppStore.instance.pickDocumentsFromSystem(5);
    if (picked.length === 0) return;
    const next = this.stagedFiles.slice();
    for (let i = 0; i < picked.length; i++) {
      const p = picked[i];
      const item: StagedComposerFile = {
        id: `fi-${Date.now()}-${i}`,
        name: p.name,
        localPath: p.localPath,
        isPasted: false,
        pastedLength: 0,
      };
      next.push(item);
    }
    this.stagedFiles = next;
  }

  private canSendComposer(): boolean {
    if (this.herState.statusPhase === 'noModel') return false;
    return (
      this.composerText.trim().length > 0 ||
      this.stagedPhotos.length > 0 ||
      this.stagedFiles.length > 0 ||
      this.stagedQuotes.length > 0
    );
  }

  private requestSendComposer(): void {
    if (!this.canSendComposer()) return;
    const localPaths: Array<string> = [];
    for (let i = 0; i < this.stagedFiles.length; i++) {
      localPaths.push(this.stagedFiles[i].localPath);
    }
    const pictures: Array<HerPictureInputDto> = [];
    for (let i = 0; i < this.stagedPhotos.length; i++) {
      const ph = this.stagedPhotos[i];
      const pic: HerPictureInputDto = {
        name: ph.name,
        data: ph.bytes,
      };
      pictures.push(pic);
    }
    const quotes: Array<HerReplyQuoteDto> = this.stagedQuotes.slice();
    const opts: HerSendMessageOptionsDto = {
      localPaths: localPaths,
      pictures: pictures,
      quotes: quotes,
    };
    const payload: PendingSendPayload = {
      text: this.composerText.trim(),
      options: opts,
    };

    if (!AppStore.instance.isDemo && !AppStore.instance.getBoolPref('her-ai-consent', false)) {
      this.pendingConsentPayload = payload;
      this.aiConsentDialogOpen = true;
      return;
    }

    this.composerText = '';
    this.stagedPhotos = [];
    this.stagedFiles = [];
    this.stagedQuotes = [];
    this.executeSendPayload(payload);
  }

  private async executeSendPayload(payload: PendingSendPayload): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    triggerLightHaptic();
    try {
      await eng.her.sendMessage(payload.text, payload.options);
      this.chatScroller.scrollEdge(Edge.Bottom);
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private openInlineFileRef(rawPath: string): void {
    const clean: string = rawPath.trim();
    if (clean.length === 0) return;
    const slashIdx: number = clean.lastIndexOf('/');
    const baseName: string = slashIdx >= 0 ? clean.slice(slashIdx + 1) : clean;
    const fullPath: string = clean.includes('/') ? clean : `deliverables/${clean}`;
    const lower: string = baseName.toLowerCase();
    const isWb: boolean = lower.endsWith('.xlsx') || lower.endsWith('.xls') || lower.endsWith('.ods');
    const isDocx: boolean = lower.endsWith('.docx') || lower.endsWith('.doc');
    const isPptx: boolean = lower.endsWith('.pptx') || lower.endsWith('.ppt');
    const isOffice: boolean = isDocx || isPptx;
    const synthetic: HerAttachmentFileDto = {
      path: fullPath,
      name: baseName,
      sizeBytes: 0,
      isImage: false,
      width: 0,
      height: 0,
      snapshotPath: fullPath,
      sha256: '',
      verification: '',
      isLiveOfficeDoc: isOffice,
      isDocx: isDocx,
      isPptx: isPptx,
      isLiveWorkbook: isWb,
      officeSessionId: `demo-office-${baseName}`,
    };
    if (isWb) {
      this.openLiveWorkbookSheet(synthetic);
    } else if (isOffice) {
      this.openLiveOfficeSheet(synthetic);
    } else {
      this.downloadAndPreviewFile(synthetic);
    }
  }

  private openLiveOfficeSheet(file: HerAttachmentFileDto): void {
    triggerLightHaptic();
    const s: AppSheetEntry = createSheetEntry('HerOffice', file.path, this.herState.machineId);
    s.machineId = this.herState.machineId;
    s.sessionId = file.officeSessionId;
    s.extra = file.path;
    s.secondExtra = file.name;
    AppStore.instance.openSheet(s);
  }

  private openLiveWorkbookSheet(file: HerAttachmentFileDto): void {
    triggerLightHaptic();
    const s: AppSheetEntry = createSheetEntry('HerWorkbook', file.path, this.herState.machineId);
    s.machineId = this.herState.machineId;
    s.sessionId = file.officeSessionId;
    s.extra = file.path;
    s.secondExtra = file.name;
    AppStore.instance.openSheet(s);
  }

  private async downloadAndPreviewFile(file: HerAttachmentFileDto): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    triggerLightHaptic();
    this.previewTitle = file.name;
    this.previewMarkdown = L('Loading preview…');
    this.previewImageBase64 = '';
    this.previewLocalBytes = null;
    this.previewSheetOpen = true;
    try {
      const targetPath = file.snapshotPath.length > 0 ? file.snapshotPath : file.path;
      if (AppStore.instance.isDemo) {
        this.previewMarkdown = `# ${file.name}\n\n\`${file.path}\`\n\n${formatByteCount(file.sizeBytes)}`;
        return;
      }
      const localPath = await eng.downloadHerDeliverableToDir(
        this.herState.machineId,
        this.herState.botId,
        targetPath,
        AppStore.instance.tempDir
      );
      const bytes = readBinaryFile(localPath);
      if (bytes === null) {
        this.previewMarkdown = L('Can’t Open This File');
        return;
      }
      this.previewLocalBytes = bytes;
      const lower = file.name.toLowerCase();
      if (
        file.isImage ||
        lower.endsWith('.png') ||
        lower.endsWith('.jpg') ||
        lower.endsWith('.jpeg') ||
        lower.endsWith('.webp') ||
        lower.endsWith('.gif')
      ) {
        const helper = new util.Base64Helper();
        this.previewImageMime = lower.endsWith('.png') ? 'image/png' : 'image/jpeg';
        this.previewImageBase64 = helper.encodeToStringSync(bytes);
        this.previewMarkdown = '';
        return;
      }
      if (lower.endsWith('.docx') || lower.endsWith('.pptx') || lower.endsWith('.xlsx')) {
        const enc = new util.TextEncoder();
        const inspectJson = await napi.officePreview(bytes, enc.encodeInto('{"kind":"inspect"}'));
        this.previewMarkdown = '```json\n' + inspectJson + '\n```';
        return;
      }
      if (bytes.byteLength <= 512 * 1024) {
        const dec = new util.TextDecoder('utf-8');
        const text = dec.decodeToString(bytes);
        if (lower.endsWith('.md') || lower.endsWith('.markdown')) {
          this.previewMarkdown = text;
        } else {
          const ext = lower.includes('.') ? lower.split('.').pop() ?? '' : '';
          this.previewMarkdown = '```' + ext + '\n' + text + '\n```';
        }
      } else {
        this.previewMarkdown = `**${file.name}** (${formatByteCount(bytes.byteLength)})`;
      }
    } catch (err) {
      this.previewMarkdown = err instanceof Error ? err.message : String(err);
    }
  }

  private async submitApprovalDecision(scope: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.approvalSubmitting) return;
    this.approvalSubmitting = true;
    triggerLightHaptic();
    try {
      await eng.her.decideApproval(scope);
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.approvalSubmitting = false;
    }
  }

  private routineEventText(ev: HerRoutineEventDto): string {
    const timePart = ev.nextRun.length > 0 ? ev.nextRun : ev.when;
    if (ev.action === 'create') {
      return herL('Created the scheduled task “%@” · %@', ev.name, timePart);
    }
    if (ev.action === 'update') {
      return herL('Changed the scheduled task “%@” · %@', ev.name, timePart);
    }
    if (ev.action === 'pause') {
      return herL('Paused the scheduled task “%@”', ev.name);
    }
    if (ev.action === 'resume') {
      return herL('Resumed the scheduled task “%@” · %@', ev.name, timePart);
    }
    if (ev.action === 'delete') {
      return herL('Deleted the scheduled task “%@”', ev.name);
    }
    return ev.name;
  }

  private maxWorkBucket(card: HerTeamWorkCardDto): number {
    let top = 1;
    for (let i = 0; i < card.buckets.length; i++) {
      if (card.buckets[i] > top) {
        top = card.buckets[i];
      }
    }
    return top;
  }

  private machinePlatformForId(machineId: string): string {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === machineId) {
        return this.world.machines[i].platform;
      }
    }
    return 'macos';
  }

  private scrollToRowKey(targetKey: string): void {
    if (targetKey.length === 0) return;
    let targetIdx = -1;
    for (let i = 0; i < this.herState.rows.length; i++) {
      if (this.herState.rows[i].key === targetKey) {
        targetIdx = i;
        break;
      }
    }
    if (targetIdx < 0) return;
    this.highlightedRowKey = targetKey;
    const recordedY = this.rowYOffsets[targetKey];
    try {
      if (recordedY !== undefined && Number.isFinite(recordedY)) {
        this.chatScroller.scrollTo({
          xOffset: 0,
          yOffset: Math.max(0, recordedY - 116),
          animation: { duration: 260, curve: Curve.EaseOut },
        });
      } else {
        this.chatScroller.scrollToIndex(targetIdx, true, ScrollAlign.CENTER);
      }
    } catch {
      // Best-effort scroll when scroller layout is pending
    }
    setTimeout(() => {
      if (this.highlightedRowKey === targetKey) {
        this.highlightedRowKey = '';
      }
    }, 1800);
  }

  private openInlineImagePreview(img: HerInlineImageDto, title: string): void {
    triggerLightHaptic();
    this.previewTitle = title;
    this.previewImageMime = img.mimeType.length > 0 ? img.mimeType : 'image/png';
    this.previewImageBase64 = img.base64Data;
    this.previewMarkdown = '';
    this.previewLocalBytes = null;
    this.previewSheetOpen = true;
  }

  private rowSide(kind: string): string {
    if (kind === 'user' || kind === 'waiting' || kind === 'sending') {
      return 'owner';
    }
    if (
      kind === 'bot' ||
      kind === 'attachment' ||
      kind === 'question' ||
      kind === 'card' ||
      kind === 'session' ||
      kind === 'work'
    ) {
      return 'her';
    }
    return 'neutral';
  }

  private rowTopMarginForKey(key: string): number {
    for (let idx = 0; idx < this.herState.rows.length; idx++) {
      if (this.herState.rows[idx].key === key) {
        if (idx === 0) return 0;
        const cur = this.herState.rows[idx];
        const prev = this.herState.rows[idx - 1];
        if (cur.timeText.length > 0) return 18;
        const curSide = this.rowSide(cur.kind);
        const prevSide = this.rowSide(prev.kind);
        return curSide !== 'neutral' && curSide === prevSide ? 6 : 18;
      }
    }
    return 12;
  }

  private typingTopMarginVp(): number {
    if (this.herState.rows.length === 0) return 0;
    const last = this.herState.rows[this.herState.rows.length - 1];
    return this.rowSide(last.kind) === 'her' ? 6 : 18;
  }

  private toggleBubbleActionBar(rowKey: string): void {
    triggerLightHaptic();
    this.activeActionRowKey = this.activeActionRowKey === rowKey ? '' : rowKey;
  }

  private approvalScopeCount(ap: HerApprovalCardDto): number {
    let count: number = 1;
    if (ap.canAlwaysAllow) count++;
    if (ap.canFullAccess && !AppStore.instance.isDemo) count++;
    return count;
  }

  private effectiveApprovalScope(ap: HerApprovalCardDto): string {
    if (this.approvalScope === 'always' && !ap.canAlwaysAllow) return 'once';
    if (this.approvalScope === 'fullAccess' && (!ap.canFullAccess || AppStore.instance.isDemo)) return 'once';
    return this.approvalScope;
  }

  private approvalPrimaryLabel(scope: string): string {
    if (scope === 'always') return herL('Always Allow');
    if (scope === 'fullAccess') return herL('Turn On Full Access & Allow');
    return herL('Allow Once');
  }

  private approvalScopeHint(ap: HerApprovalCardDto, scope: string): string {
    if (scope === 'always') return ap.alwaysAllowNote;
    if (scope === 'fullAccess') return herL('Her, sub-agents, and routines will act without asking.');
    return herL('Allow this once and ask again next time.');
  }

  build() {
    if (!this.herState.hasHerMachine || this.herState.statusPhase === 'firstRun') {
      this.renderFirstRun()
    } else {
      this.renderMainConversationStage()
    }
  }

  // --- First Run (`HerFirstRun`) ---

  @Builder
  renderFirstRun() {
    Stack({ alignContent: Alignment.TopStart }) {
      Scroll() {
        Column({ space: 14 }) {
          HerAvatarView({
            sizeVp: 112,
            busy: false,
            asleep: true,
            greet: false,
          })

          Text(L('Choose where Her runs'))
            .fontSize(24)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .textAlign(TextAlign.Center)

          Text(
            L(
              'She runs on a computer of yours and leads the coding agents on all of them. Her conversations, files and model keys stay on that machine.'
            )
          )
            .fontSize(14)
            .lineHeight(20)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)
            .margin({ bottom: 6 })

          this.renderMachineChoicesList()

          Text(L('Not Now'))
            .fontSize(14.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 20, right: 20, top: 12, bottom: 12 })
            .onClick(() => {
              triggerLightHaptic();
              AppStore.instance.setBoolPref('herLater', true);
              AppStore.instance.openRoot('Overview');
            })
        }
        .width('100%')
        .constraintSize({ maxWidth: 520 })
        .padding({ left: 20, right: 20, top: 56, bottom: 28 })
        .alignItems(HorizontalAlign.Center)
      }
      .align(Alignment.Top)
      .width('100%')
      .height('100%')

      if (this.shouldShowMenuButton()) {
        Row() {
          this.renderMenuButton()
        }
        .padding({ left: 16, top: 8 })
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }

  @Builder
  renderMachineChoicesList() {
    if (this.herState.availableMachines.length === 0) {
      Text(L('Her runs on one of your Macs or Linux servers. Add one in Machines first.'))
        .fontSize(13.5)
        .fontColor(this.palette.inkSecondary)
        .textAlign(TextAlign.Center)
        .padding(16)
    } else {
      Column({ space: 10 }) {
        ForEach(
          this.herState.availableMachines,
          (m: HerMachineOptionDto) => {
            Row({ space: 12 }) {
              EnvironmentBadgeView({
                platform: this.machinePlatformForId(m.machineId),
                machineName: m.machineName,
                online: m.online,
                sizeVp: 36,
                isDark: this.palette.isDark,
              })

              Column({ space: 2 }) {
                Text(m.machineName)
                  .fontSize(15)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.ink)
                if (m.unavailableReason.length > 0) {
                  Text(m.unavailableReason)
                    .fontSize(12)
                    .fontColor(this.palette.inkSecondary)
                    .maxLines(2)
                } else {
                  Text(m.online ? L('Online') : L('Offline'))
                    .fontSize(12)
                    .fontColor(this.palette.inkSecondary)
                }
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              if (this.turningOnMachineId === m.machineId) {
                LoadingProgress()
                  .width(22)
                  .height(22)
                  .color(this.palette.brandAccent)
              } else {
                Button(L('Turn On Her'))
                  .height(34)
                  .fontSize(13)
                  .fontWeight(FontWeight.Medium)
                  .enabled(m.canEnable && this.turningOnMachineId.length === 0)
                  .opacity(m.canEnable ? 1.0 : 0.45)
                  .backgroundColor(this.palette.brandAccent)
                  .fontColor('#FFFFFF')
                  .borderRadius(17)
                  .onClick(() => {
                    this.turnOnHer(m.machineId);
                  })
              }
            }
            .width('100%')
            .padding(14)
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
          },
          (m: HerMachineOptionDto) => `her-choice-${m.machineId}-${m.online ? 'up' : 'dn'}`
        )

        Text(
          L(
            'Her can use all your computers: start coding agents in any project, read their sessions and answer them. This doesn’t expire. Turn Her off to end it.'
          )
        )
          .fontSize(12)
          .lineHeight(17)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 4, right: 4, top: 2 })
      }
      .width('100%')
    }
  }

  // --- Main Her Stage ---

  @Builder
  renderMainConversationStage() {
    Stack({ alignContent: Alignment.Top }) {
      Column() {
        // Conversation Body or Status Gate
        if (
          (this.herState.statusPhase === 'starting' ||
            this.herState.statusPhase === 'offline' ||
            this.herState.statusPhase === 'failed') &&
          this.herState.rows.length === 0
        ) {
          this.renderStatusGate()
        } else {
          this.renderConversationScroll()
        }

        // Multi-Environment Switcher Pill (when >1 Her-enabled machine and no pending approval)
        if (this.herEnabledMachines().length > 1 && this.herState.pendingApproval === null) {
          this.renderEnvironmentSwitcherBar()
        }

        // Approval Panel vs Composer
        if (this.herState.pendingApproval !== null) {
          this.renderApprovalPanel()
        } else {
          this.renderComposer()
        }
      }
      .width('100%')
      .height('100%')

      // Floating Top Header: Menu Button | 72vp HerAvatar + Overlapping HerCapsule | Progress + More
      this.renderTopHeader()

      // HerTaskList Overlay (from HerCapsule chevron)
      if (this.taskListOpen) {
        this.renderTaskListOverlay()
      }

      // Header More Menu Overlay
      if (this.moreMenuOpen) {
        this.renderMoreMenuOverlay()
      }

      // Floating `+` Attachment Menu Popover
      if (this.attachPopoverOpen) {
        this.renderAttachPopoverOverlay()
      }

      // Environment Switcher Popover
      if (this.envPickerOpen) {
        this.renderEnvPickerOverlay()
      }

      // Add Environment Sheet
      if (this.addEnvSheetOpen) {
        this.renderAddEnvironmentModal()
      }

      // Inline Connectors Quick-Toggle Sheet (from `+` menu)
      if (this.connectorsSheetOpen) {
        this.renderConnectorsQuickSheet()
      }

      // First-Use AI Data Sharing Consent Alert
      if (this.aiConsentDialogOpen) {
        this.renderAiSharingConsentModal()
      }

      // Mark / Annotation Note Modal
      if (this.markSheetQuote !== null) {
        this.renderMarkNoteModal()
      }

      // Deliverable File Preview Modal
      if (this.previewSheetOpen) {
        this.renderDeliverablePreviewModal()
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }

  @Builder
  renderMenuButton() {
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
      .border({ width: 0.5, color: this.palette.border })
      .shadow({
        radius: 12,
        color: this.palette.isDark ? '#38000000' : '#12000000',
        offsetX: 0,
        offsetY: 3,
      })
      .justifyContent(FlexAlign.Center)

      if (AppStore.instance.attentionCount() > 0) {
        Row()
          .width(8)
          .height(8)
          .borderRadius(4)
          .backgroundColor(this.palette.indicatorOrange)
          .margin({ top: 7, right: 6 })
      }
    }
    .width(44)
    .height(44)
    .onClick(() => {
      triggerLightHaptic();
      AppStore.instance.setDrawerOpen(true);
    })
  }

  @Builder
  renderCapsuleBodyContent() {
    if (this.herState.capsuleKind === 'offline') {
      EnvironmentBadgeView({
        platform: this.machinePlatformForId(this.herState.machineId),
        machineName: this.herState.machineName,
        online: false,
        sizeVp: 18,
        tiled: false,
        showDot: false,
        isDark: this.palette.isDark,
      })
    } else if (this.herState.capsuleKind === 'waiting' || this.herState.capsuleKind === 'needYou') {
      Row()
        .width(8)
        .height(8)
        .borderRadius(4)
        .backgroundColor(this.palette.indicatorOrange)
    } else if (this.herState.capsuleKind === 'failed') {
      Row()
        .width(8)
        .height(8)
        .borderRadius(4)
        .backgroundColor(this.palette.danger)
    } else if (this.herState.capsuleKind === 'working') {
      if (this.workingCapsuleAgents().length > 0) {
        Row() {
          ForEach(
            this.workingCapsuleAgents(),
            (ag: string, idx: number) => {
              Row() {
                AgentLogoView({
                  agentId: ag,
                  sizeVp: 18,
                  isDark: this.palette.isDark,
                })
              }
              .margin({ left: idx > 0 ? -5 : 0 })
            },
            (ag: string, idx: number) => `cap-ag-${idx}-${ag}-${this.palette.isDark ? 'd' : 'l'}`
          )
        }
      } else {
        Row()
          .width(8)
          .height(8)
          .borderRadius(4)
          .backgroundColor(this.palette.brandAccent)
      }
    }

    Text(this.herState.capsuleText)
      .fontSize(13.5)
      .fontWeight(this.herState.capsuleKind === 'quiet' ? FontWeight.Bold : FontWeight.Medium)
      .fontColor(
        this.herState.capsuleKind === 'waiting' || this.herState.capsuleKind === 'needYou'
          ? this.palette.indicatorOrange
          : this.herState.capsuleKind === 'offline' || this.herState.capsuleKind === 'working'
            ? this.palette.inkSecondary
            : this.palette.ink
      )
      .maxLines(1)
  }

  @Builder
  renderTopHeader() {
    Column() {
      Stack({ alignContent: Alignment.Top }) {
        // Left & Right Action Buttons
        Row() {
          if (this.shouldShowMenuButton()) {
            this.renderMenuButton()
          }
          Blank()
          Row({ space: 8 }) {
            // Progress button (`waveform.path.ecg` icon + 8x8 orange/brandAccent badge), hidden when botId is empty
            if (this.herState.botId.length > 0) {
              Stack({ alignContent: Alignment.TopEnd }) {
                Row() {
                  HerEcgIconView({
                    sizeVp: 20,
                    strokeHex: this.palette.ink,
                  })
                }
                .width(44)
                .height(44)
                .borderRadius(22)
                .backgroundColor(this.palette.surface)
                .border({ width: 0.5, color: this.palette.border })
                .shadow({
                  radius: 12,
                  color: this.palette.isDark ? '#38000000' : '#12000000',
                  offsetX: 0,
                  offsetY: 3,
                })
                .justifyContent(FlexAlign.Center)

                if (this.progressDotKind().length > 0) {
                  Row()
                    .width(8)
                    .height(8)
                    .borderRadius(4)
                    .backgroundColor(
                      this.progressDotKind() === 'orange'
                        ? this.palette.indicatorOrange
                        : this.palette.brandAccent
                    )
                    .margin({ top: 9, right: 8 })
                }
              }
              .width(44)
              .height(44)
              .onClick(() => {
                triggerLightHaptic();
                this.taskListOpen = false;
                this.moreMenuOpen = false;
                AppStore.instance.pushRoute(createRouteEntry('Progress'));
              })
            }

            // More button (`44x44vp`)
            Row() {
              HermeshSymbol({
                name: 'ellipsis',
                sizeVp: 18,
                color: this.palette.ink,
              })
            }
            .width(44)
            .height(44)
            .borderRadius(22)
            .backgroundColor(this.palette.surface)
            .border({ width: 0.5, color: this.palette.border })
            .shadow({
              radius: 12,
              color: this.palette.isDark ? '#38000000' : '#12000000',
              offsetX: 0,
              offsetY: 3,
            })
            .justifyContent(FlexAlign.Center)
            .onClick(() => {
              triggerLightHaptic();
              this.taskListOpen = false;
              this.moreMenuOpen = !this.moreMenuOpen;
            })
          }
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 8 })

        // Center 72vp HerAvatar + Overlapping HerCapsule
        Column() {
          Row() {
            HerAvatarView({
              sizeVp: 72,
              busy: this.herState.busyText.length > 0 || this.herState.busyAgentIds.length > 0,
              asleep: this.herState.statusPhase === 'offline',
              greet: true,
            })
          }
          .onClick(() => {
            triggerLightHaptic();
            if (this.taskListOpen) {
              this.taskListOpen = false;
            } else {
              AppStore.instance.pushRoute(createRouteEntry('HerSettings'));
            }
          })

          // Overlapping HerCapsule: only task states (`hasCapsuleTaskDropdown()`) are interactive;
          // `quiet`, `offline`, and `status` (`Typing…`) are non-tappable matching HerCapsule.swift.
          if (this.hasCapsuleTaskDropdown()) {
            Row({ space: 4 }) {
              Row({ space: 7 }) {
                this.renderCapsuleBodyContent()
              }
              .height(30)
              .padding({ left: 11, right: 10 })
              .borderRadius(15)
              .onClick(() => {
                this.cycleCapsuleTask();
              })

              Row() {
                HermeshSymbol({
                  name: this.taskListOpen ? 'chevron.up' : 'chevron.down',
                  sizeVp: 12,
                  color: this.palette.ink,
                  strokeWidth: 2.0,
                })
              }
              .width(34)
              .height(30)
              .borderRadius(15)
              .backgroundColor(this.palette.surfaceElevated)
              .justifyContent(FlexAlign.Center)
              .onClick(() => {
                triggerLightHaptic();
                this.taskListOpen = !this.taskListOpen;
              })
            }
            .height(36)
            .padding({ left: 3, right: 3 })
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
            .shadow({
              radius: 12,
              color: this.palette.isDark ? '#38000000' : '#12000000',
              offsetX: 0,
              offsetY: 3,
            })
            .margin({ top: -16 })
          } else {
            Row({ space: 7 }) {
              this.renderCapsuleBodyContent()
            }
            .height(36)
            .padding({ left: 14, right: 14 })
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
            .shadow({
              radius: 12,
              color: this.palette.isDark ? '#38000000' : '#12000000',
              offsetX: 0,
              offsetY: 3,
            })
            .margin({ top: -16 })
          }

          if (this.capsuleJumpBanner.length > 0) {
            Text(this.capsuleJumpBanner)
              .fontSize(11.5)
              .fontColor(this.palette.inkSecondary)
              .backgroundColor(this.palette.surface)
              .borderRadius(14)
              .border({ width: 0.5, color: this.palette.border })
              .shadow({
                radius: 10,
                color: this.palette.isDark ? '#34000000' : '#12000000',
                offsetX: 0,
                offsetY: 2,
              })
              .padding({ left: 12, right: 12, top: 5, bottom: 5 })
              .margin({ top: 6 })
              .maxLines(1)
          }
        }
        .padding({ top: 4 })
        .alignItems(HorizontalAlign.Center)
      }
      .width('100%')
    }
    .width('100%')
    .padding({ bottom: 18 })
    .hitTestBehavior(HitTestMode.Transparent)
    .linearGradient({
      direction: GradientDirection.Bottom,
      colors: [
        [this.palette.bg, 0.0],
        [this.palette.bg, 0.72],
        [transparentHexOf(this.palette.bg), 1.0],
      ],
    })
  }

  // --- Status Gates (`starting` | `offline` | `failed`) ---

  @Builder
  renderStatusGate() {
    Column({ space: 14 }) {
      if (this.herState.statusPhase === 'starting') {
        MovingMarkView({
          sizeVp: 42,
          motion: 'pulse',
          isDark: this.palette.isDark,
        })
        Text(L('Her is starting on %@…', this.herState.machineName))
          .fontSize(16)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
        Text(
          L(
            'This is taking longer than usual. You can keep waiting, look at Her’s settings, or run her on another machine.'
          )
        )
          .fontSize(13)
          .lineHeight(19)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)
      } else if (this.herState.statusPhase === 'offline') {
        HermeshSymbol({
          name: 'wifi.slash',
          sizeVp: 36,
          color: this.palette.inkSecondary,
        })
        Text(L('%@ is offline', this.herState.machineName))
          .fontSize(18)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
        Text(
          L('Her’s conversation is kept on that machine; it shows here once the machine is back.')
        )
          .fontSize(13.5)
          .lineHeight(20)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)
      } else {
        HermeshSymbol({
          name: 'exclamationmark.triangle',
          sizeVp: 36,
          color: this.palette.inkSecondary,
        })
        Text(L('Her couldn’t start on %@', this.herState.machineName))
          .fontSize(18)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
        if (this.herState.statusDetail.length > 0) {
          Text(this.herState.statusDetail)
            .fontSize(13.5)
            .lineHeight(20)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)
            .copyOption(CopyOptions.LocalDevice)
        }
      }

      Column({ space: 10 }) {
        Button(L('Her’s Settings'))
          .height(38)
          .fontSize(13.5)
          .fontWeight(FontWeight.Medium)
          .padding({ left: 18, right: 18 })
          .backgroundColor(this.palette.surface)
          .fontColor(this.palette.ink)
          .borderRadius(19)
          .border({ width: 0.5, color: this.palette.border })
          .onClick(() => {
            AppStore.instance.pushRoute(createRouteEntry('HerSettings'));
          })

        Button(L('Turn On Her on Another Machine…'))
          .height(38)
          .fontSize(13.5)
          .fontWeight(FontWeight.Medium)
          .padding({ left: 18, right: 18 })
          .backgroundColor(this.palette.surface)
          .fontColor(this.palette.ink)
          .borderRadius(19)
          .border({ width: 0.5, color: this.palette.border })
          .onClick(() => {
            this.addEnvSheetOpen = true;
          })
      }
      .margin({ top: 4 })
      .alignItems(HorizontalAlign.Center)
    }
    .width('100%')
    .layoutWeight(1)
    .padding({ left: 28, right: 28, top: 104 })
    .justifyContent(FlexAlign.Center)
    .alignItems(HorizontalAlign.Center)
  }

  // --- Conversation Stream ---

  @Builder
  renderConversationScroll() {
    Scroll(this.chatScroller) {
      Column() {
        // Load earlier history trigger
        if (this.herState.hasMoreHistory) {
          Row() {
            if (this.herState.loadingHistory) {
              LoadingProgress()
                .width(20)
                .height(20)
                .color(this.palette.inkSecondary)
            } else {
              Text(L('Earlier'))
                .fontSize(13)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.brandAccent)
                .padding({ left: 14, right: 14, top: 6, bottom: 6 })
                .backgroundColor(this.palette.surface)
                .borderRadius(14)
                .border({ width: 0.5, color: this.palette.border })
                .onClick(() => {
                  const eng = AppStore.instance.getEngine();
                  if (eng !== null) {
                    eng.her.loadEarlierHistory();
                  }
                })
            }
          }
          .width('100%')
          .margin({ bottom: 16 })
          .justifyContent(FlexAlign.Center)
        }

        // Empty state when ready and no rows yet (HermeshMarkView 56vp matching iOS HerEmpty)
        if (
          this.herState.rows.length === 0 &&
          !this.herState.onboardingNeeded &&
          this.herState.busyText.length === 0 &&
          this.herState.busyAgentIds.length === 0
        ) {
          Column({ space: 10 }) {
            HermeshMarkView({
              sizeVp: 56,
              isDark: this.palette.isDark,
            })
            Text(this.herState.botName)
              .fontSize(18)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            Text(
              herL(
                'Hi, I’m %@. I work on %@. Tell me what you need, several things at once if you like.',
                this.herState.botName,
                this.herState.machineName
              )
            )
              .fontSize(14)
              .lineHeight(20)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)
          }
          .width('100%')
          .padding({ left: 32, right: 32, top: 48, bottom: 32 })
          .alignItems(HorizontalAlign.Center)
        }

        // All 11 Conversation Row Kinds with sender-aware spacing & centered timestamps
        ForEach(
          this.herState.rows,
          (row: HerConversationRowDto) => {
            this.renderConversationRow(row)
          },
          (row: HerConversationRowDto) =>
            `${row.key}-${row.kind}-${row.timeText}-${row.text.length}-${row.queued ? 'q' : ''}-${row.deliveryError}-${row.questionOpen}-${row.secureCard?.phase ?? ''}-${row.secureCard?.note ?? ''}-${row.delegatedSession?.status ?? ''}-${this.highlightedRowKey === row.key ? 'hl' : ''}-${this.activeActionRowKey === row.key ? 'act' : ''}`
        )

        // Conversational No-Model Onboarding
        if (this.herState.onboardingNeeded && this.herState.statusPhase === 'noModel') {
          Column() {
            HerOnboardingCardView({
              botName: this.herState.botName,
              machineName: this.herState.machineName,
              palette: this.palette,
            })
          }
          .width('100%')
          .margin({ top: this.herState.rows.length > 0 ? 18 : 0 })
        }

        // Typing / Busy Indicator Bubble (`HerTyping` parity: pure wave dots when Her types alone, agent label + chevron when sub-agents run)
        if (this.herState.busyText.length > 0 || this.herState.busyAgentIds.length > 0) {
          Row() {
            if (this.herState.busyAgentIds.length > 0) {
              Row({ space: 8 }) {
                RunningWaveDotsView({
                  widthVp: 20,
                  heightVp: 14,
                  dotSizeVp: 4.2,
                  color: this.palette.ink,
                })
                Text(
                  this.herState.busyText.length > 0
                    ? this.herState.busyText
                    : this.herState.busyAgentIds[0]
                )
                  .fontSize(13.5)
                  .fontColor(this.palette.ink)
                  .maxLines(1)
                HermeshSymbol({
                  name: 'chevron.right',
                  sizeVp: 12,
                  color: this.palette.inkTertiary,
                })
              }
              .height(40)
              .padding({ left: 15, right: 13 })
              .backgroundColor(this.palette.surface)
              .borderRadius(20)
              .border({ width: 0.5, color: this.palette.border })
              .onClick(() => {
                triggerLightHaptic();
                if (this.herState.busyAgentIds.length === 1) {
                  AppStore.instance.pushRoute(createRouteEntry('ProgressAgent', this.herState.busyAgentIds[0]));
                } else {
                  AppStore.instance.pushRoute(createRouteEntry('Progress'));
                }
              })
            } else {
              Row() {
                RunningWaveDotsView({
                  widthVp: 22,
                  heightVp: 14,
                  dotSizeVp: 4.5,
                  color: this.palette.ink,
                })
              }
              .height(40)
              .padding({ left: 16, right: 16 })
              .backgroundColor(this.palette.surface)
              .borderRadius(20)
              .border({ width: 0.5, color: this.palette.border })
            }
            Blank()
          }
          .width('100%')
          .margin({ top: this.typingTopMarginVp() })
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 102, bottom: 18 })
      .onClick(() => {
        if (this.activeActionRowKey.length > 0) {
          this.activeActionRowKey = '';
        }
      })
    }
    .align(Alignment.Top)
    .layoutWeight(1)
    .width('100%')
  }

  @Builder
  renderRoutineSourceHeader(src: HerRoutineSourceDto) {
    Row({ space: 5 }) {
      HermeshSymbol({
        name: 'clock',
        sizeVp: 12,
        color: this.palette.inkSecondary,
      })
      Text(src.name)
        .fontSize(12)
        .fontColor(this.palette.inkSecondary)
        .maxLines(1)
      HermeshSymbol({
        name: 'chevron.right',
        sizeVp: 11,
        color: this.palette.inkTertiary,
      })
    }
    .padding({ top: 2, bottom: 2 })
    .onClick(() => {
      const r: AppRouteEntry = createRouteEntry('RoutineRun', src.routineId, this.herState.machineId);
      r.extra = src.runId;
      AppStore.instance.pushRoute(r);
    })
  }

  @Builder
  renderBubbleActionBar(rowKey: string, fullText: string, own: boolean) {
    if (this.activeActionRowKey === rowKey && fullText.trim().length > 0) {
      Row({ space: 2 }) {
        Row({ space: 5 }) {
          HermeshSymbol({
            name: 'arrowshape.turn.up.left',
            sizeVp: 13,
            color: this.palette.inkSecondary,
          })
          Text(L('Reply'))
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
        }
        .height(28)
        .padding({ left: 9, right: 9 })
        .borderRadius(14)
        .onClick(() => {
          this.stageQuoteFromRow(rowKey, own, fullText, '', false);
        })

        Row({ space: 5 }) {
          HermeshSymbol({
            name: 'highlighter',
            sizeVp: 13,
            color: '#E8A000',
          })
          Text(L('Mark'))
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
        }
        .height(28)
        .padding({ left: 9, right: 9 })
        .borderRadius(14)
        .onClick(() => {
          this.stageQuoteFromRow(rowKey, own, fullText, '', true);
        })

        Row({ space: 5 }) {
          HermeshSymbol({
            name: 'doc.on.doc',
            sizeVp: 13,
            color: this.palette.inkSecondary,
          })
          Text(L('Copy'))
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
        }
        .height(28)
        .padding({ left: 9, right: 9 })
        .borderRadius(14)
        .onClick(() => {
          this.activeActionRowKey = '';
          copyTextToClipboard(fullText);
          triggerLightHaptic();
          AppStore.instance.showToast(L('Copied'));
        })
      }
      .padding({ left: 4, right: 4, top: 2, bottom: 2 })
      .backgroundColor(this.palette.surface)
      .borderRadius(16)
      .border({ width: 0.5, color: this.palette.border })
      .shadow({
        radius: 10,
        color: this.palette.isDark ? '#38000000' : '#14000000',
        offsetX: 0,
        offsetY: 3,
      })
    }
  }

  @Builder
  renderConversationRow(row: HerConversationRowDto) {
    Column({ space: 4 }) {
      if (row.timeText.length > 0) {
        Row() {
          Text(row.timeText)
            .fontSize(11.5)
            .fontColor(this.palette.inkTertiary)
            .textAlign(TextAlign.Center)
        }
        .width('100%')
        .padding({ top: 4, bottom: 6 })
        .justifyContent(FlexAlign.Center)
      }

      if (row.routineSource !== null) {
        this.renderRoutineSourceHeader(row.routineSource)
      }

      if (row.kind === 'user' || row.kind === 'waiting' || row.kind === 'sending') {
        this.renderOwnerBubbleRow(row)
      } else if (row.kind === 'bot') {
        this.renderBotMarkdownRow(row)
      } else if (row.kind === 'attachment') {
        this.renderAttachmentRow(row)
      } else if (row.kind === 'question') {
        this.renderQuestionRow(row)
      } else if (row.kind === 'card' && row.secureCard !== null) {
        Column({ space: 6 }) {
          if (row.text.length > 0) {
            this.renderBotMarkdownRow(row)
          }
          HerSecureCardView({
            card: row.secureCard,
            machineName: this.herState.machineName,
            convOnline: this.isHerConvOnline(),
            backgroundEpoch: this.backgroundEpoch,
            palette: this.palette,
          })
        }
        .width('100%')
        .padding({ right: 20 })
      } else if (row.kind === 'session' && row.delegatedSession !== null) {
        this.renderDelegatedSessionRow(row.delegatedSession, row.key)
      } else if (row.kind === 'work' && row.workSummaryCard !== null) {
        this.renderTeamWorkRow(row.workSummaryCard)
      } else if (row.kind === 'routine' && row.routineEvent !== null) {
        this.renderRoutineEventRow(row.routineEvent)
      } else if (row.kind === 'failure') {
        this.renderFailureRow(row)
      }
    }
    .width('100%')
    .margin({ top: this.rowTopMarginForKey(row.key) })
    .padding(this.highlightedRowKey === row.key && row.kind !== 'session' ? 4 : 0)
    .backgroundColor(
      this.highlightedRowKey === row.key && row.kind !== 'session'
        ? '#33FBBF24'
        : 'transparent'
    )
    .borderRadius(16)
    .onAreaChange((_oldArea: Area, newArea: Area) => {
      const yVal = Number(newArea.position.y);
      if (Number.isFinite(yVal)) {
        this.rowYOffsets[row.key] = yVal;
      }
    })
    .alignItems(
      row.kind === 'user' || row.kind === 'waiting' || row.kind === 'sending'
        ? HorizontalAlign.End
        : HorizontalAlign.Start
    )
  }

  @Builder
  renderOwnerBubbleRow(row: HerConversationRowDto) {
    Column({ space: 6 }) {
      // Inline raster images sent by owner
      if (row.images.length > 0) {
        Row({ space: 6 }) {
          ForEach(
            row.images,
            (img: HerInlineImageDto, idx: number) => {
              Image(`data:${img.mimeType.length > 0 ? img.mimeType : 'image/jpeg'};base64,${img.base64Data}`)
                .width(76)
                .height(76)
                .borderRadius(12)
                .objectFit(ImageFit.Cover)
                .onClick(() => {
                  this.openInlineImagePreview(img, L('You'));
                })
            },
            (_img: HerInlineImageDto, idx: number) => `${row.key}-img-${idx}`
          )
        }
      }

      // Attached file chips sent by owner
      if (row.files.length > 0) {
        Row({ space: 6 }) {
          ForEach(
            row.files,
            (f: HerAttachmentFileDto, idx: number) => {
              Row({ space: 5 }) {
                HermeshSymbol({
                  name: 'doc',
                  sizeVp: 13,
                  color: this.palette.inkSecondary,
                })
                Text(f.name)
                  .fontSize(12.5)
                  .fontColor(this.palette.ink)
                  .maxLines(1)
              }
              .padding({ left: 10, right: 12, top: 6, bottom: 6 })
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(14)
              .constraintSize({ maxWidth: 220 })
              .onClick(() => {
                this.downloadAndPreviewFile(f);
              })
            },
            (f: HerAttachmentFileDto, idx: number) => `${row.key}-uf-${idx}-${f.name}`
          )
        }
      }

      // Signature brand-blue user bubble (`this.palette.bubble`) with `#29FFFFFF` translucent quoted blocks
      if (row.text.length > 0 || row.replies.length > 0) {
        Column({ space: 6 }) {
          ForEach(
            row.replies,
            (q: HerReplyQuoteDto, qIdx: number) => {
              if (!q.mark && !q.partial) {
                Row({ space: 6 }) {
                  HermeshSymbol({
                    name: 'arrowshape.turn.up.left',
                    sizeVp: 11.5,
                    color: '#E0E7FF',
                  })
                  Text(q.own ? L('You') : this.herState.botName)
                    .fontSize(12)
                    .fontWeight(FontWeight.Bold)
                    .fontColor(this.palette.bubbleText)
                  Text(q.text)
                    .fontSize(12)
                    .fontColor('#D9FFFFFF')
                    .maxLines(1)
                    .layoutWeight(1)
                }
                .width('100%')
                .padding({ left: 8, right: 8, top: 5, bottom: 5 })
                .backgroundColor('#29FFFFFF')
                .borderRadius(10)
                .onClick(() => {
                  if (q.ref.length > 0) {
                    this.scrollToRowKey(q.ref);
                  }
                })
              } else {
                Row({ space: 7 }) {
                  Column()
                    .width(2.5)
                    .height(30)
                    .borderRadius(1.5)
                    .backgroundColor(q.mark ? '#FBBF24' : '#FFFFFF')
                  Column({ space: 2 }) {
                    Text(q.own ? L('You') : this.herState.botName)
                      .fontSize(11)
                      .fontWeight(FontWeight.Bold)
                      .fontColor('#E0E7FF')
                    Text(q.text)
                      .fontSize(12)
                      .fontColor('#F3F6FF')
                      .maxLines(2)
                    if (q.note.length > 0) {
                      Text(q.note)
                        .fontSize(11.5)
                        .fontColor(this.palette.bubbleText)
                    }
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)
                }
                .width('100%')
                .padding({ left: 8, right: 8, top: 6, bottom: 6 })
                .backgroundColor('#29FFFFFF')
                .borderRadius(10)
                .onClick(() => {
                  if (q.ref.length > 0) {
                    this.scrollToRowKey(q.ref);
                  }
                })
              }
            },
            (_q: HerReplyQuoteDto, qIdx: number) => `${row.key}-rq-${qIdx}`
          )

          if (row.segments.length > 0) {
            Text() {
              ForEach(
                row.segments,
                (seg: HerSkillSegmentDto, sIdx: number) => {
                  Span(seg.text)
                    .fontColor(seg.skill.length > 0 ? '#FEF08A' : this.palette.bubbleText)
                    .fontFamily(seg.skill.length > 0 ? 'monospace' : 'sans-serif')
                    .fontWeight(seg.skill.length > 0 ? FontWeight.Bold : FontWeight.Regular)
                },
                (_seg: HerSkillSegmentDto, sIdx: number) => `${row.key}-seg-${sIdx}`
              )
            }
            .fontSize(15)
            .lineHeight(21)
          } else if (row.text.length > 0) {
            Text(row.text)
              .fontSize(15)
              .lineHeight(21)
              .fontColor(this.palette.bubbleText)
          }
        }
        .padding({ left: 14, right: 14, top: 9, bottom: 9 })
        .backgroundColor(this.palette.bubble)
        .borderRadius(18)
        .opacity(row.kind === 'waiting' || row.kind === 'sending' || row.queued ? 0.64 : 1.0)
        .constraintSize({ maxWidth: '84%' })
        .alignItems(HorizontalAlign.Start)
        .onClick(() => {
          if (row.text.trim().length > 0) {
            this.toggleBubbleActionBar(row.key);
          }
        })
        .gesture(
          LongPressGesture().onAction(() => {
            if (row.text.trim().length > 0) {
              triggerLightHaptic();
              this.activeActionRowKey = row.key;
            }
          })
        )

        this.renderBubbleActionBar(row.key, row.text, true)
      }

      // Outbox status line for `waiting` & `sending`
      if (row.kind === 'waiting') {
        Row({ space: 8 }) {
          if (row.deliveryError.length > 0 && row.deliveryError !== 'offline') {
            HermeshSymbol({
              name: 'exclamationmark.triangle',
              sizeVp: 12,
              color: this.palette.inkTertiary,
            })
          }
          Text(
            row.deliveryError.length === 0 || row.deliveryError === 'offline'
              ? herL('Delivered when %@ is back', this.herState.machineName)
              : herL('Not delivered: %@', row.deliveryError)
          )
            .fontSize(11.5)
            .fontColor(this.palette.inkTertiary)
            .maxLines(2)

          Text(L('Discard'))
            .fontSize(11.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.inkSecondary)
            .onClick(() => {
              const eng = AppStore.instance.getEngine();
              if (eng !== null) {
                triggerLightHaptic();
                eng.her.discardWaiting(row.key);
              }
            })
        }
      } else if (row.kind === 'sending') {
        Row({ space: 8 }) {
          if (row.deliveryError.length > 0) {
            HermeshSymbol({
              name: 'exclamationmark.triangle',
              sizeVp: 12,
              color: this.palette.danger,
            })
            Text(herL('Not delivered: %@', row.deliveryError))
              .fontSize(11.5)
              .fontColor(this.palette.danger)
              .maxLines(2)
            Text(L('Discard'))
              .fontSize(11.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .onClick(() => {
                const eng = AppStore.instance.getEngine();
                if (eng !== null) {
                  triggerLightHaptic();
                  eng.her.discardWaiting(row.key);
                }
              })
          } else {
            Text(L('Sending…'))
              .fontSize(11.5)
              .fontColor(this.palette.inkTertiary)
          }
        }
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.End)
  }

  @Builder
  renderBotMarkdownRow(row: HerConversationRowDto) {
    Column({ space: 5 }) {
      Column() {
        Column() {
          MarkdownView({
            markdown: row.text,
            streaming: false,
            palette: this.palette,
            onOpenFileRef: (path: string, _line: number | null, _endLine?: number | null) => {
              this.openInlineFileRef(path);
            },
            onQuoteReply: (selectedText: string, annotate: boolean) => {
              this.stageQuoteFromRow(row.key, false, row.text, selectedText, annotate);
            },
          })
        }
        .constraintSize({ maxWidth: '100%' })
        .padding({ left: 14, right: 14, top: 10, bottom: 10 })
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .clip(true)
        .border({ width: 0.5, color: this.palette.border })
        .alignItems(HorizontalAlign.Start)
        .onClick(() => {
          if (row.text.trim().length > 0) {
            this.toggleBubbleActionBar(row.key);
          }
        })
      }
      .width('100%')
      .padding({ right: 28 })
      .alignItems(HorizontalAlign.Start)
      .gesture(
        LongPressGesture().onAction(() => {
          if (row.text.trim().length > 0) {
            triggerLightHaptic();
            this.activeActionRowKey = row.key;
          }
        })
      )

      this.renderBubbleActionBar(row.key, row.text, false)
    }
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderAttachmentRow(row: HerConversationRowDto) {
    Column({ space: 8 }) {
      if (row.text.length > 0) {
        this.renderBotMarkdownRow(row)
      }

      if (row.images.length > 0) {
        ForEach(
          row.images,
          (img: HerInlineImageDto, idx: number) => {
            Image(`data:${img.mimeType.length > 0 ? img.mimeType : 'image/png'};base64,${img.base64Data}`)
              .width(248)
              .constraintSize({ maxHeight: 300 })
              .borderRadius(18)
              .objectFit(ImageFit.Contain)
              .border({ width: 0.5, color: this.palette.border })
              .onClick(() => {
                this.openInlineImagePreview(img, this.herState.botName);
              })
          },
          (_img: HerInlineImageDto, idx: number) => `${row.key}-aimg-${idx}`
        )
      }

      if (row.files.length > 0) {
        Column() {
          ForEach(
            row.files,
            (file: HerAttachmentFileDto, idx: number) => {
              Column() {
                if (idx > 0) {
                  Divider()
                    .color(this.palette.borderSubtle)
                    .strokeWidth(0.5)
                    .margin({ left: 56 })
                }

                Row({ space: 10 }) {
                  Row() {
                    SessionFileIconView({
                      name: file.name,
                      isDir: false,
                      sizeVp: 20,
                      isDark: this.palette.isDark,
                    })
                  }
                  .width(34)
                  .height(40)
                  .borderRadius(8)
                  .backgroundColor(this.palette.surfaceElevated)
                  .justifyContent(FlexAlign.Center)

                  Column({ space: 2 }) {
                    Text(file.name)
                      .fontSize(14)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.ink)
                      .maxLines(1)
                    Text(formatByteCount(file.sizeBytes))
                      .fontSize(12)
                      .fontColor(this.palette.inkSecondary)
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)
                }
                .width('100%')
                .padding({ left: 12, right: 12, top: 10, bottom: 10 })
                .onClick(() => {
                  this.downloadAndPreviewFile(file);
                })

                if (file.isLiveOfficeDoc) {
                  Row({ space: 5 }) {
                    Text(herL('View current document'))
                      .fontSize(13)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.brandAccent)
                  }
                  .width('100%')
                  .padding({ left: 56, right: 12, top: 0, bottom: 10 })
                  .onClick(() => {
                    this.openLiveOfficeSheet(file);
                  })
                } else if (file.isLiveWorkbook) {
                  Row({ space: 5 }) {
                    Text(herL('Open current workbook'))
                      .fontSize(13)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.brandAccent)
                  }
                  .width('100%')
                  .padding({ left: 56, right: 12, top: 0, bottom: 10 })
                  .onClick(() => {
                    this.openLiveWorkbookSheet(file);
                  })
                }
              }
              .width('100%')
            },
            (file: HerAttachmentFileDto, idx: number) => `${row.key}-af-${idx}-${file.path}`
          )
        }
        .width('90%')
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .border({ width: 0.5, color: this.palette.border })
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderQuestionRow(row: HerConversationRowDto) {
    Column({ space: 5 }) {
      Column() {
        Column() {
          MarkdownView({
            markdown: row.text,
            streaming: false,
            palette: this.palette,
            onQuoteReply: (selectedText: string, annotate: boolean) => {
              this.stageQuoteFromRow(row.key, false, row.text, selectedText, annotate);
            },
          })
        }
        .width('100%')
        .padding({ left: 14, right: 14, top: 10, bottom: 10 })
        .onClick(() => {
          if (row.text.trim().length > 0) {
            this.toggleBubbleActionBar(row.key);
          }
        })
        .gesture(
          LongPressGesture().onAction(() => {
            if (row.text.trim().length > 0) {
              triggerLightHaptic();
              this.activeActionRowKey = row.key;
            }
          })
        )

        if (row.questionOpen && row.questionOptions.length > 0) {
          ForEach(
            row.questionOptions,
            (opt: string, oIdx: number) => {
              Column() {
                Divider()
                  .color(this.palette.borderSubtle)
                  .strokeWidth(0.5)
                Row({ space: 8 }) {
                  Text(opt)
                    .fontSize(14.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)
                  HermeshSymbol({
                    name: 'chevron.right',
                    sizeVp: 14,
                    color: this.palette.inkTertiary,
                  })
                }
                .width('100%')
                .padding({ left: 14, right: 14, top: 11, bottom: 11 })
                .onClick(() => {
                  const eng = AppStore.instance.getEngine();
                  if (eng !== null) {
                    triggerLightHaptic();
                    eng.her.answerQuickQuestion(opt);
                  }
                })
              }
              .width('100%')
            },
            (opt: string, oIdx: number) => `${row.key}-qo-${oIdx}-${opt}`
          )
        }
      }
      .width('90%')
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })

      this.renderBubbleActionBar(row.key, row.text, false)
    }
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderDelegatedSessionRow(ds: HerDelegatedSessionCardDto, rowKey: string) {
    Row({ space: 10 }) {
      AgentLogoView({
        agentId: ds.agent.length > 0 ? ds.agent : ds.agentTitle,
        sizeVp: 32,
        isDark: this.palette.isDark,
      })

      Column({ space: 2 }) {
        Text(ds.title)
          .fontSize(14.5)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .maxLines(1)
        Text(`${ds.agentTitle} · ${ds.machine}`)
          .fontSize(12)
          .fontColor(this.palette.inkSecondary)
          .maxLines(1)
        Text(
          ds.status === 'waiting'
            ? L('Waiting for an answer')
            : ds.status === 'failed'
              ? L('Failed')
              : ds.status === 'running'
                ? herL('In progress')
                : L('Done')
        )
          .fontSize(12)
          .fontColor(
            ds.status === 'waiting'
              ? this.palette.indicatorOrange
              : ds.status === 'failed'
                ? this.palette.danger
                : ds.status === 'running'
                  ? this.palette.brandAccent
                  : this.palette.inkSecondary
          )
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      if (ds.status === 'waiting') {
        Row().width(9).height(9).borderRadius(5).backgroundColor(this.palette.indicatorOrange)
      } else if (ds.status === 'failed') {
        Row().width(9).height(9).borderRadius(5).backgroundColor(this.palette.danger)
      } else if (ds.status === 'done') {
        HermeshSymbol({
          name: 'checkmark.circle.fill',
          sizeVp: 17,
          color: this.palette.success,
        })
      }
    }
    .width('90%')
    .padding(12)
    .backgroundColor(this.palette.surface)
    .borderRadius(18)
    .border({
      width: this.highlightedRowKey === rowKey ? 2 : 0.5,
      color: this.highlightedRowKey === rowKey ? this.palette.brandAccent : this.palette.border,
    })
    .onClick(() => {
      triggerLightHaptic();
      AppStore.instance.openSessionById(ds.sessionId, '');
    })
  }

  @Builder
  renderTeamWorkRow(work: HerTeamWorkCardDto) {
    Column({ space: 10 }) {
      Row({ space: 6 }) {
        Text(`${work.sessions}`)
          .fontSize(30)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
        Text(work.days === 1 ? herL('sessions today') : herL('sessions in %lld days', work.days))
          .fontSize(14)
          .fontColor(this.palette.inkSecondary)
          .margin({ top: 8 })
        Blank()
        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 14,
          color: this.palette.inkTertiary,
        })
      }
      .width('100%')

      Text(herL('Done %@ · %lld turns · %@ tokens', `${work.done}`, work.turns, work.tokensLabel))
        .fontSize(12)
        .fontColor(this.palette.inkSecondary)

      if (work.buckets.length > 0) {
        Row({ space: 2 }) {
          ForEach(
            work.buckets,
            (val: number, bIdx: number) => {
              Column() {
                Blank()
                Row()
                  .width('100%')
                  .height(Math.max(3, Math.round((val / this.maxWorkBucket(work)) * 32)))
                  .borderRadius(2)
                  .backgroundColor(val > 0 ? this.palette.inkSecondary : this.palette.borderSubtle)
              }
              .layoutWeight(1)
              .height(32)
            },
            (_v: number, bIdx: number) => `wb-${bIdx}`
          )
        }
        .width('100%')
        .height(32)
      }

      if (work.topAgents.length > 0) {
        Row({ space: 10 }) {
          ForEach(
            work.topAgents,
            (ag: string, aIdx: number) => {
              Row({ space: 5 }) {
                AgentLogoView({
                  agentId: ag,
                  sizeVp: 16,
                  isDark: this.palette.isDark,
                })
                Text(ag)
                  .fontSize(12)
                  .fontColor(this.palette.inkSecondary)
              }
            },
            (ag: string, aIdx: number) => `wa-${aIdx}-${ag}`
          )
        }
      }
    }
    .width('90%')
    .padding(14)
    .backgroundColor(this.palette.surface)
    .borderRadius(18)
    .border({ width: 0.5, color: this.palette.border })
    .alignItems(HorizontalAlign.Start)
    .onClick(() => {
      triggerLightHaptic();
      AppStore.instance.openRoot('Overview');
    })
  }

  @Builder
  renderRoutineEventRow(ev: HerRoutineEventDto) {
    Row() {
      Row({ space: 6 }) {
        HermeshSymbol({
          name: 'clock',
          sizeVp: 13,
          color: this.palette.inkSecondary,
        })
        Text(this.routineEventText(ev))
          .fontSize(12.5)
          .fontColor(this.palette.inkSecondary)
          .maxLines(2)
        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 11,
          color: this.palette.inkTertiary,
        })
      }
      .padding({ left: 12, right: 12, top: 7, bottom: 7 })
      .backgroundColor(this.palette.surfaceElevated)
      .borderRadius(16)
      .onClick(() => {
        triggerLightHaptic();
        if (ev.action === 'delete') {
          AppStore.instance.pushRoute(createRouteEntry('Routines'));
        } else {
          AppStore.instance.pushRoute(createRouteEntry('Routine', ev.routineId));
        }
      })
    }
    .width('100%')
    .justifyContent(FlexAlign.Center)
  }

  @Builder
  renderFailureRow(row: HerConversationRowDto) {
    Column({ space: 4 }) {
      Text(L('This task didn’t finish'))
        .fontSize(13.5)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.danger)
      if (row.failureMessage.length > 0) {
        Text(row.failureMessage)
          .fontSize(12.5)
          .fontColor(this.palette.inkSecondary)
      }
    }
    .width('90%')
    .padding(12)
    .backgroundColor(this.palette.dangerSoft)
    .borderRadius(14)
    .alignItems(HorizontalAlign.Start)
  }

  // --- Multi-Environment Switcher Bar ---

  @Builder
  renderEnvironmentSwitcherBar() {
    Row({ space: 8 }) {
      Row({ space: 6 }) {
        EnvironmentBadgeView({
          platform: this.machinePlatformForId(this.herState.machineId),
          machineName: this.herState.machineName,
          online: this.herState.statusPhase !== 'offline',
          sizeVp: 18,
          tiled: false,
          showDot: true,
          isDark: this.palette.isDark,
        })
        Text(this.herState.machineName)
          .fontSize(12.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.herState.statusPhase === 'offline' ? this.palette.inkSecondary : this.palette.ink)
          .maxLines(1)
        HermeshSymbol({
          name: 'chevron.down',
          sizeVp: 11,
          color: this.palette.inkTertiary,
          strokeWidth: 2.0,
        })
      }
      .height(32)
      .padding({ left: 10, right: 10 })
      .backgroundColor(this.palette.surfaceElevated)
      .borderRadius(16)
      .onClick(() => {
        triggerLightHaptic();
        this.envPickerOpen = true;
      })

      this.renderUnreadElsewhereChip()
      Blank()
    }
    .width('100%')
    .padding({ left: 16, right: 16, bottom: 8 })
  }

  @Builder
  renderUnreadElsewhereChip() {
    if (this.unreadOtherMachine() !== null) {
      Row({ space: 6 }) {
        EnvironmentBadgeView({
          platform: this.machinePlatformForId(this.unreadOtherMachine()?.machineId ?? ''),
          machineName: this.unreadOtherMachine()?.machineName ?? '',
          online: this.unreadOtherMachine()?.online ?? true,
          sizeVp: 16,
          tiled: false,
          showDot: true,
          isDark: this.palette.isDark,
        })
        Text(
          L(
            '%lld unread on %@',
            this.unreadOtherMachine()?.unreadCount ?? 0,
            this.unreadOtherMachine()?.machineName ?? ''
          )
        )
          .fontSize(12)
          .fontColor(this.palette.inkSecondary)
          .maxLines(1)
      }
      .height(30)
      .padding({ left: 10, right: 10 })
      .backgroundColor(this.palette.surfaceElevated)
      .borderRadius(15)
      .onClick(() => {
        const other = this.unreadOtherMachine();
        const eng = AppStore.instance.getEngine();
        if (eng !== null && other !== null) {
          triggerLightHaptic();
          eng.her.selectMachine(other.machineId);
        }
      })
    }
  }

  // --- `HerApprovalPanel` ---

  @Builder
  renderApprovalPanel() {
    if (this.herState.pendingApproval !== null) {
      Column() {
        Column({ space: 10 }) {
          Row({ space: 8 }) {
            HermeshMarkView({
              sizeVp: 20,
              isDark: this.palette.isDark,
            })
            Text(this.herState.pendingApproval.question)
              .fontSize(14.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
              .maxLines(2)
          }
          .width('100%')

          if (this.herState.pendingApproval.agentName.length > 0) {
            Text(herL('Sub-agent · %@', this.herState.pendingApproval.agentName))
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .width('100%')
          }

          if (this.herState.pendingApproval.reason.length > 0) {
            Text(this.herState.pendingApproval.reason)
              .fontSize(12.5)
              .lineHeight(18)
              .fontColor(this.palette.inkSecondary)
              .width('100%')
          }

          // Preview box (command / diff / content / args — never monospace for 'args' prose or more-lines summary)
          Scroll() {
            Column({ space: 3 }) {
              if (this.herState.pendingApproval.previewKind === 'diff') {
                ForEach(
                  this.herState.pendingApproval.diffLines,
                  (dl: HerApprovalDiffLineDto, dIdx: number) => {
                    Text(`${dl.sign} ${dl.text}`)
                      .fontSize(12)
                      .fontFamily('monospace')
                      .fontColor(
                        dl.sign === '+'
                          ? this.palette.diffAddFg
                          : dl.sign === '-'
                            ? this.palette.diffDelFg
                            : this.palette.ink
                      )
                  },
                  (_dl: HerApprovalDiffLineDto, dIdx: number) => `ap-dl-${dIdx}`
                )
              } else if (this.herState.pendingApproval.previewText.length > 0) {
                Text(this.herState.pendingApproval.previewText)
                  .fontSize(this.herState.pendingApproval.previewKind === 'args' ? 13 : 12)
                  .lineHeight(this.herState.pendingApproval.previewKind === 'args' ? 19 : 17)
                  .fontFamily(this.herState.pendingApproval.previewKind === 'args' ? 'sans-serif' : 'monospace')
                  .fontColor(this.palette.ink)
                  .copyOption(CopyOptions.LocalDevice)
              }
              if (this.herState.pendingApproval.moreLines > 0) {
                Text(L('%lld more lines', this.herState.pendingApproval.moreLines))
                  .fontSize(11.5)
                  .fontColor(this.palette.inkTertiary)
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }
          .align(Alignment.Top)
          .width('100%')
          .constraintSize({ maxHeight: 136 })
          .padding({ left: 11, right: 11, top: 9, bottom: 9 })
          .backgroundColor(this.palette.surfaceCode)
          .borderRadius(14)
          .border({ width: 0.5, color: this.palette.border })

          // Segmented scope selector pills — hidden when only `[Once]` is available
          if (this.approvalScopeCount(this.herState.pendingApproval) > 1) {
            Row({ space: 6 }) {
              this.renderScopeTab('once', L('Once'))
              if (this.herState.pendingApproval.canAlwaysAllow) {
                this.renderScopeTab('always', L('Always'))
              }
              if (this.herState.pendingApproval.canFullAccess && !AppStore.instance.isDemo) {
                this.renderScopeTab('fullAccess', L('Full Access'))
              }
            }
            .width('100%')
            .padding(3)
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(12)

            Text(
              this.approvalScopeHint(
                this.herState.pendingApproval,
                this.effectiveApprovalScope(this.herState.pendingApproval)
              )
            )
              .fontSize(11.5)
              .lineHeight(16)
              .fontColor(
                this.effectiveApprovalScope(this.herState.pendingApproval) === 'fullAccess'
                  ? this.palette.indicatorOrange
                  : this.palette.inkSecondary
              )
              .width('100%')
              .padding({ left: 2, right: 2 })
          }

          // Live Browser Takeover button when `canOpenLiveBrowser`
          if (this.herState.pendingApproval.canOpenLiveBrowser) {
            Row({ space: 6 }) {
              HermeshSymbol({
                name: 'globe',
                sizeVp: 16,
                color: this.palette.ink,
              })
              Text(herL('Open Remote Page'))
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
            }
            .width('100%')
            .height(40)
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(14)
            .border({ width: 0.5, color: this.palette.border })
            .justifyContent(FlexAlign.Center)
            .onClick(() => {
              const ap = this.herState.pendingApproval;
              if (ap === null) return;
              triggerLightHaptic();
              const r: AppRouteEntry = createRouteEntry('HerBrowser', ap.liveBrowserTab, this.herState.machineId);
              r.extra = 'live';
              r.path = ap.question;
              AppStore.instance.pushRoute(r);
            })
          }

          Row({ space: 6 }) {
            if (this.effectiveApprovalScope(this.herState.pendingApproval) === 'fullAccess') {
              HermeshSymbol({
                name: 'bolt.fill',
                sizeVp: 15,
                color: '#FFFFFF',
              })
            }
            Text(this.approvalPrimaryLabel(this.effectiveApprovalScope(this.herState.pendingApproval)))
              .fontSize(14.5)
              .fontWeight(FontWeight.Bold)
              .fontColor('#FFFFFF')
          }
          .width('100%')
          .height(44)
          .enabled(!this.approvalSubmitting)
          .opacity(this.approvalSubmitting ? 0.5 : 1.0)
          .backgroundColor(
            this.effectiveApprovalScope(this.herState.pendingApproval) === 'fullAccess'
              ? this.palette.indicatorOrange
              : this.palette.brandAccent
          )
          .borderRadius(22)
          .justifyContent(FlexAlign.Center)
          .onClick(() => {
            const ap = this.herState.pendingApproval;
            if (ap !== null && !this.approvalSubmitting) {
              this.submitApprovalDecision(this.effectiveApprovalScope(ap));
            }
          })

          Text(L('Deny'))
            .fontSize(14)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.danger)
            .textAlign(TextAlign.Center)
            .width('100%')
            .padding({ top: 4, bottom: 4 })
            .onClick(() => {
              this.submitApprovalDecision('deny');
            })
        }
        .width('100%')
        .padding(14)
        .backgroundColor(this.palette.surface)
        .borderRadius(26)
        .border({ width: 0.5, color: this.palette.border })
        .shadow({
          radius: 18,
          color: this.palette.isDark ? '#42000000' : '#16000000',
          offsetX: 0,
          offsetY: 4,
        })
      }
      .width('100%')
      .padding({ left: 10, right: 10, bottom: 8 })
    }
  }

  @Builder
  renderScopeTab(scopeId: string, label: string) {
    if (this.herState.pendingApproval !== null) {
      Row() {
        Text(label)
          .fontSize(12.5)
          .fontWeight(
            this.effectiveApprovalScope(this.herState.pendingApproval) === scopeId
              ? FontWeight.Bold
              : FontWeight.Regular
          )
          .fontColor(
            this.effectiveApprovalScope(this.herState.pendingApproval) === scopeId
              ? this.palette.ink
              : this.palette.inkSecondary
          )
      }
      .layoutWeight(1)
      .height(30)
      .borderRadius(9)
      .backgroundColor(
        this.effectiveApprovalScope(this.herState.pendingApproval) === scopeId
          ? this.palette.surface
          : 'transparent'
      )
      .justifyContent(FlexAlign.Center)
      .onClick(() => {
        triggerLightHaptic();
        this.approvalScope = scopeId;
      })
    }
  }

  // --- Unified Floating `HerComposer` Card ---

  @Builder
  renderComposer() {
    Column() {
      Column({ space: 6 }) {
        // Staged Quote / Mark Banner inside unified composer card
        if (this.stagedQuotes.length > 0) {
          Column({ space: 4 }) {
            ForEach(
              this.stagedQuotes,
              (q: HerReplyQuoteDto, qIdx: number) => {
                Row({ space: 8 }) {
                  Column()
                    .width(3)
                    .height(32)
                    .borderRadius(1.5)
                    .backgroundColor(q.mark ? '#E8A000' : this.palette.brandAccent)
                  Column({ space: 1 }) {
                    Row({ space: 4 }) {
                      HermeshSymbol({
                        name: q.mark ? 'highlighter' : 'arrowshape.turn.up.left',
                        sizeVp: 11.5,
                        color: q.mark ? '#E8A000' : this.palette.brandAccent,
                      })
                      Text(
                        q.mark
                          ? q.own
                            ? L('Your Words')
                            : L('%@’s Words', this.herState.botName)
                          : q.own
                            ? L('Replying to Your Message')
                            : L('Replying to %@', this.herState.botName)
                      )
                        .fontSize(11.5)
                        .fontWeight(FontWeight.Bold)
                        .fontColor(q.mark ? this.palette.ink : this.palette.brandAccent)
                        .maxLines(1)
                    }
                    Text(q.note.length > 0 ? `${q.text} — ${q.note}` : q.text)
                      .fontSize(12.5)
                      .fontColor(this.palette.inkSecondary)
                      .maxLines(1)
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)
                  .onClick(() => {
                    if (q.mark) {
                      triggerLightHaptic();
                      this.editingStagedQuoteIndex = qIdx;
                      this.markSheetQuote = q;
                      this.markNoteDraft = q.note;
                    }
                  })

                  Row() {
                    HermeshSymbol({
                      name: 'xmark.circle.fill',
                      sizeVp: 17,
                      color: this.palette.inkTertiary,
                    })
                  }
                  .width(32)
                  .height(32)
                  .borderRadius(16)
                  .justifyContent(FlexAlign.Center)
                  .onClick(() => {
                    triggerLightHaptic();
                    this.stagedQuotes = this.stagedQuotes.filter(
                      (_item: HerReplyQuoteDto, idx: number) => idx !== qIdx
                    );
                  })
                }
                .width('100%')
                .padding({ left: 10, right: 4, top: 5, bottom: 5 })
                .backgroundColor(this.palette.surfaceElevated)
                .borderRadius(14)
              },
              (_q: HerReplyQuoteDto, qIdx: number) => `sq-${qIdx}-${_q.note}`
            )
          }
          .width('100%')
          .padding({ left: 4, right: 4, top: 4 })
        }

        // Staged Photos & Files Chips (+ `Insert as Text` for >5000-char paste)
        if (this.stagedPhotos.length > 0 || this.stagedFiles.length > 0) {
          Scroll() {
            Row({ space: 8 }) {
              ForEach(
                this.stagedPhotos,
                (ph: StagedComposerPhoto) => {
                  Stack({ alignContent: Alignment.TopEnd }) {
                    Image(`data:image/jpeg;base64,${ph.base64Data}`)
                      .width(56)
                      .height(56)
                      .borderRadius(12)
                      .objectFit(ImageFit.Cover)
                    Row() {
                      Row() {
                        HermeshSymbol({
                          name: 'xmark.circle.fill',
                          sizeVp: 18,
                          color: '#FFFFFF',
                        })
                      }
                      .width(20)
                      .height(20)
                      .borderRadius(10)
                      .backgroundColor('#88000000')
                      .justifyContent(FlexAlign.Center)
                    }
                    .width(30)
                    .height(30)
                    .padding(3)
                    .justifyContent(FlexAlign.End)
                    .alignItems(VerticalAlign.Top)
                    .onClick(() => {
                      triggerLightHaptic();
                      this.stagedPhotos = this.stagedPhotos.filter(
                        (x: StagedComposerPhoto) => x.id !== ph.id
                      );
                    })
                  }
                },
                (ph: StagedComposerPhoto) => ph.id
              )

              ForEach(
                this.stagedFiles,
                (fi: StagedComposerFile) => {
                  Row({ space: 6 }) {
                    Row({ space: 5 }) {
                      HermeshSymbol({
                        name: 'doc',
                        sizeVp: 14,
                        color: this.palette.inkSecondary,
                      })
                      Text(fi.name)
                        .fontSize(12.5)
                        .fontColor(this.palette.ink)
                        .maxLines(1)
                      Row() {
                        HermeshSymbol({
                          name: 'xmark.circle.fill',
                          sizeVp: 16,
                          color: this.palette.inkTertiary,
                        })
                      }
                      .width(28)
                      .height(28)
                      .borderRadius(14)
                      .justifyContent(FlexAlign.Center)
                      .onClick(() => {
                        triggerLightHaptic();
                        this.stagedFiles = this.stagedFiles.filter(
                          (x: StagedComposerFile) => x.id !== fi.id
                        );
                      })
                    }
                    .padding({ left: 10, right: 4, top: 3, bottom: 3 })
                    .backgroundColor(this.palette.surfaceElevated)
                    .borderRadius(16)
                    .constraintSize({ maxWidth: 220 })

                    if (fi.isPasted && fi.pastedLength <= PASTE_TEXT_RESTORE_MAX) {
                      Text(herL('Insert as Text'))
                        .fontSize(12.5)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.palette.brandAccent)
                        .padding({ left: 6, right: 6, top: 6, bottom: 6 })
                        .onClick(() => {
                          this.insertPastedFileAsText(fi);
                        })
                    }
                  }
                },
                (fi: StagedComposerFile) => fi.id
              )
            }
          }
          .scrollable(ScrollDirection.Horizontal)
          .scrollBar(BarState.Off)
          .width('100%')
          .padding({ left: 6, right: 6, top: 4 })
        }

        // `/skill:` Pill Preview Row
        if (extractSkillMentions(this.composerText).length > 0) {
          Row({ space: 6 }) {
            ForEach(
              extractSkillMentions(this.composerText),
              (sk: string) => {
                Text(sk)
                  .fontSize(11.5)
                  .fontFamily('monospace')
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.brandAccent)
                  .backgroundColor(this.palette.brandAccentSoft)
                  .borderRadius(10)
                  .padding({ left: 8, right: 8, top: 3, bottom: 3 })
              },
              (sk: string) => `sk-pill-${sk}`
            )
          }
          .width('100%')
          .padding({ left: 6, right: 6, top: 2 })
        }

        // Input Row (`+` | Auto-Growing 1-6 Line TextArea | Send `↑`)
        Row({ space: 8 }) {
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
          .enabled(this.herState.statusPhase !== 'noModel' && !AppStore.instance.isDemo)
          .opacity(this.herState.statusPhase === 'noModel' || AppStore.instance.isDemo ? 0.45 : 1.0)
          .onClick(() => {
            if (this.herState.statusPhase === 'noModel' || AppStore.instance.isDemo) return;
            triggerLightHaptic();
            this.attachPopoverOpen = !this.attachPopoverOpen;
          })

          TextArea({
            text: this.composerText,
            placeholder:
              this.herState.statusPhase === 'noModel'
                ? herL('I can reply once a model is connected')
                : herL('Message %@', this.herState.botName),
          })
            .layoutWeight(1)
            .constraintSize({ minHeight: 36, maxHeight: 132 })
            .fontSize(15)
            .lineHeight(20)
            .fontColor(this.palette.ink)
            .placeholderColor(this.palette.inkTertiary)
            .backgroundColor('transparent')
            .padding({ left: 4, right: 4, top: 8, bottom: 8 })
            .enabled(this.herState.statusPhase !== 'noModel')
            .onChange((v: string) => {
              this.handleComposerTextChange(v);
            })

          Row() {
            HermeshSymbol({
              name: 'arrow.up',
              sizeVp: 16,
              color: '#FFFFFF',
              strokeWidth: 2.2,
            })
          }
          .width(36)
          .height(36)
          .borderRadius(18)
          .backgroundColor(this.palette.brandAccent)
          .enabled(this.canSendComposer())
          .opacity(this.canSendComposer() ? 1.0 : 0.4)
          .justifyContent(FlexAlign.Center)
          .onClick(() => {
            this.requestSendComposer();
          })
        }
        .width('100%')
        .alignItems(VerticalAlign.Bottom)
      }
      .width('100%')
      .padding(6)
      .backgroundColor(this.palette.surface)
      .borderRadius(24)
      .border({ width: 0.5, color: this.palette.border })
      .shadow({
        radius: 14,
        color: this.palette.isDark ? '#3A000000' : '#14000000',
        offsetX: 0,
        offsetY: 3,
      })
      .opacity(this.herState.statusPhase === 'noModel' ? 0.6 : 1.0)
    }
    .width('100%')
    .padding({ left: 12, right: 12, bottom: 8 })
  }

  // --- Floating `+` Attachment Popover (`Photos`, `Files`, `Connectors`) ---

  @Builder
  renderAttachPopoverOverlay() {
    Stack({ alignContent: Alignment.BottomStart }) {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#00000000')
        .hitTestBehavior(HitTestMode.Block)
        .onClick(() => {
          this.attachPopoverOpen = false;
        })

      Column() {
        Row({ space: 12 }) {
          HermeshSymbol({
            name: 'photo',
            sizeVp: 17,
            color: this.palette.ink,
          })
          Text(L('Photos'))
            .fontSize(15)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 12, bottom: 12 })
        .onClick(() => {
          this.pickAndStagePhotos();
        })

        Row({ space: 12 }) {
          HermeshSymbol({
            name: 'folder',
            sizeVp: 17,
            color: this.palette.ink,
          })
          Text(L('Files'))
            .fontSize(15)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 12, bottom: 12 })
        .onClick(() => {
          this.pickAndStageFiles();
        })

        Divider()
          .color(this.palette.borderSubtle)
          .strokeWidth(0.5)
          .margin({ top: 4, bottom: 4 })

        Row({ space: 12 }) {
          HermeshSymbol({
            name: 'powerplug',
            sizeVp: 17,
            color: this.palette.ink,
          })
          Text(L('Connectors'))
            .fontSize(15)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 12, bottom: 12 })
        .onClick(() => {
          triggerLightHaptic();
          this.openConnectorsQuickSheet();
        })
      }
      .width(200)
      .padding({ top: 6, bottom: 6 })
      .margin({ left: 16, bottom: 58 })
      .backgroundColor(this.palette.surface)
      .borderRadius(16)
      .border({ width: 0.5, color: this.palette.border })
      .shadow({
        radius: 22,
        color: this.palette.isDark ? '#50000000' : '#20000000',
        offsetX: 0,
        offsetY: 6,
      })
    }
    .width('100%')
    .height('100%')
  }

  // --- Overlays & Modals ---

  @Builder
  renderTaskListOverlay() {
    Stack({ alignContent: Alignment.Top }) {
      Column()
        .width('100%')
        .height('100%')
        .hitTestBehavior(HitTestMode.Block)
        .onClick(() => {
          this.taskListOpen = false;
        })

      Column({ space: 6 }) {
        Row({ space: 6 }) {
          Text(herL('Tasks from This Conversation'))
            .fontSize(15)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Text(`${this.herState.capsuleTasks.length}`)
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 14, bottom: 4 })

        Scroll() {
          Column() {
            ForEach(
              this.herState.capsuleTasks,
              (t: HerDelegatedTaskRowDto, idx: number) => {
                Column() {
                  if (idx > 0) {
                    Divider()
                      .color(this.palette.borderSubtle)
                      .strokeWidth(0.5)
                      .margin({ left: 16, right: 16 })
                  }
                  Row({ space: 8 }) {
                    Row({ space: 10 }) {
                      Row() {
                        if (t.status === 'waiting') {
                          Row().width(9).height(9).borderRadius(5).backgroundColor(this.palette.indicatorOrange)
                        } else if (t.status === 'failed') {
                          Row().width(9).height(9).borderRadius(5).backgroundColor(this.palette.danger)
                        } else if (t.status === 'running') {
                          AgentLogoView({
                            agentId: t.agent.length > 0 ? t.agent : t.agentTitle,
                            sizeVp: 18,
                            isDark: this.palette.isDark,
                          })
                        } else {
                          HermeshSymbol({
                            name: 'checkmark.circle.fill',
                            sizeVp: 16,
                            color: this.palette.success,
                          })
                        }
                      }
                      .width(20)
                      .justifyContent(FlexAlign.Center)

                      Column({ space: 1 }) {
                        Text(t.title)
                          .fontSize(14)
                          .fontColor(this.palette.ink)
                          .maxLines(1)
                        Text(t.agentTitle)
                          .fontSize(11.5)
                          .fontColor(this.palette.inkSecondary)
                      }
                      .layoutWeight(1)
                      .alignItems(HorizontalAlign.Start)

                      Text(
                        t.status === 'waiting'
                          ? L('Waiting')
                          : t.status === 'failed'
                            ? L('Failed')
                            : t.timeText
                      )
                        .fontSize(12)
                        .fontColor(
                          t.status === 'waiting'
                            ? this.palette.indicatorOrange
                            : t.status === 'failed'
                              ? this.palette.danger
                              : this.palette.inkSecondary
                        )
                    }
                    .layoutWeight(1)
                    .padding({ top: 9, bottom: 9 })
                    .onClick(() => {
                      triggerLightHaptic();
                      this.taskListOpen = false;
                      this.scrollToSessionRow(t.sessionId);
                    })
                    .gesture(
                      LongPressGesture().onAction(() => {
                        triggerLightHaptic();
                        this.taskListOpen = false;
                        AppStore.instance.openSessionById(t.sessionId, '');
                      })
                    )

                    // Secondary button to open the delegated task directly
                    Row() {
                      HermeshSymbol({
                        name: 'arrow.up.right.square',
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
                      triggerLightHaptic();
                      this.taskListOpen = false;
                      AppStore.instance.openSessionById(t.sessionId, '');
                    })
                  }
                  .width('100%')
                  .padding({ left: 16, right: 12 })
                }
                .width('100%')
              },
              (t: HerDelegatedTaskRowDto) => `ct-${t.sessionId}-${t.status}-${t.timeText}-${this.palette.isDark ? 'd' : 'l'}`
            )
          }
          .width('100%')
        }
        .align(Alignment.Top)
        .constraintSize({ maxHeight: 320 })
      }
      .width('92%')
      .constraintSize({ maxWidth: 420 })
      .margin({ top: 104 })
      .padding({ bottom: 8 })
      .backgroundColor(this.palette.surface)
      .borderRadius(26)
      .border({ width: 0.5, color: this.palette.border })
      .shadow({
        radius: 24,
        color: this.palette.isDark ? '#50000000' : '#1F000000',
        offsetX: 0,
        offsetY: 8,
      })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderMoreMenuOverlay() {
    Stack({ alignContent: Alignment.TopEnd }) {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#00000000')
        .hitTestBehavior(HitTestMode.Block)
        .onClick(() => {
          this.moreMenuOpen = false;
        })

      Column() {
        if (this.canOpenRemoteDesktop()) {
          Row({ space: 11 }) {
            HermeshSymbol({
              name: 'display',
              sizeVp: 17,
              color: this.palette.ink,
            })
            Text(L('Remote Desktop'))
              .fontSize(14.5)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
          }
          .width('100%')
          .padding({ left: 16, right: 16, top: 12, bottom: 12 })
          .onClick(() => {
            this.moreMenuOpen = false;
            const m = this.activeMachineDto();
            if (m !== null) {
              AppStore.instance.openRemoteDesktopWithAuth(
                m.machineId,
                m.name,
                m.platform.toLowerCase().includes('linux')
              );
            }
          })

          Divider()
            .color(this.palette.borderSubtle)
            .strokeWidth(0.5)
        }

        Row({ space: 11 }) {
          HermeshSymbol({
            name: 'arrow.up.right.square',
            sizeVp: 17,
            color: this.palette.ink,
          })
          Text(L('Manage Configuration'))
            .fontSize(14.5)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 12, bottom: 12 })
        .enabled(this.canManageHerConfiguration())
        .opacity(this.canManageHerConfiguration() ? 1.0 : 0.4)
        .onClick(() => {
          if (!this.canManageHerConfiguration()) return;
          this.moreMenuOpen = false;
          AppStore.instance.pushRoute(createRouteEntry('HerConsole'));
        })

        Divider()
          .color(this.palette.borderSubtle)
          .strokeWidth(0.5)

        Row({ space: 11 }) {
          HermeshSymbol({
            name: 'gearshape',
            sizeVp: 17,
            color: this.palette.ink,
          })
          Text(L('Her’s Settings'))
            .fontSize(14.5)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 12, bottom: 12 })
        .onClick(() => {
          this.moreMenuOpen = false;
          AppStore.instance.pushRoute(createRouteEntry('HerSettings'));
        })
      }
      .width(236)
      .padding({ top: 4, bottom: 4 })
      .margin({ top: 58, right: 16 })
      .backgroundColor(this.palette.surface)
      .borderRadius(16)
      .border({ width: 0.5, color: this.palette.border })
      .shadow({
        radius: 24,
        color: this.palette.isDark ? '#54000000' : '#22000000',
        offsetX: 0,
        offsetY: 8,
      })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderConnectorsQuickSheet() {
    Stack({ alignContent: Alignment.Bottom }) {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.connectorsSheetOpen = false;
        })

      Column({ space: 12 }) {
        Row() {
          Text(L('Connectors'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Blank()
          Text(L('Done'))
            .fontSize(14.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .padding({ left: 8, right: 4, top: 4, bottom: 4 })
            .onClick(() => {
              this.connectorsSheetOpen = false;
            })
        }
        .width('100%')

        if (!this.isHerConvOnline()) {
          Text(
            L(
              '%@ is offline. This is how things were last; changes can be made once it is back.',
              this.herState.machineName
            )
          )
            .fontSize(12.5)
            .fontColor(this.palette.inkSecondary)
            .width('100%')
        }

        if (this.connectorsLoading && this.quickConnectors.length === 0) {
          Row() {
            LoadingProgress()
              .width(24)
              .height(24)
              .color(this.palette.inkSecondary)
          }
          .width('100%')
          .padding({ top: 20, bottom: 20 })
          .justifyContent(FlexAlign.Center)
        } else if (this.quickConnectors.length === 0) {
          Row() {
            Text(L('No connectors yet.'))
              .fontSize(14)
              .fontColor(this.palette.inkSecondary)
          }
          .width('100%')
          .padding(16)
          .backgroundColor(this.palette.surface)
          .borderRadius(16)
          .border({ width: 0.5, color: this.palette.border })
        } else {
          Scroll() {
            Column() {
              ForEach(
                this.quickConnectors,
                (c: HerConnectorItemDto, idx: number) => {
                  Column() {
                    if (idx > 0) {
                      Divider()
                        .color(this.palette.borderSubtle)
                        .strokeWidth(0.5)
                        .margin({ left: 56 })
                    }

                    Row({ space: 12 }) {
                      if (rawfileIconForConnector(c.curatedId.length > 0 ? c.curatedId : c.name).length > 0) {
                        Row() {
                          Image($rawfile(rawfileIconForConnector(c.curatedId.length > 0 ? c.curatedId : c.name)))
                            .width(22)
                            .height(22)
                            .objectFit(ImageFit.Contain)
                        }
                        .width(30)
                        .height(30)
                        .backgroundColor('#FFFFFF')
                        .borderRadius(8)
                        .border({
                          width: 0.5,
                          color: this.palette.isDark ? '#26FFFFFF' : '#14000000',
                        })
                        .justifyContent(FlexAlign.Center)
                      } else if (c.iconDataUri.length > 0) {
                        Row() {
                          Image(c.iconDataUri)
                            .width(22)
                            .height(22)
                            .objectFit(ImageFit.Contain)
                        }
                        .width(30)
                        .height(30)
                        .backgroundColor('#FFFFFF')
                        .borderRadius(8)
                        .border({
                          width: 0.5,
                          color: this.palette.isDark ? '#26FFFFFF' : '#14000000',
                        })
                        .justifyContent(FlexAlign.Center)
                      } else if (c.isCommand) {
                        Row() {
                          HermeshSymbol({
                            name: 'terminal',
                            sizeVp: 16,
                            color: '#34D399',
                          })
                        }
                        .width(30)
                        .height(30)
                        .borderRadius(8)
                        .backgroundColor('#17171A')
                        .border({
                          width: 0.5,
                          color: this.palette.isDark ? '#26FFFFFF' : '#14000000',
                        })
                        .justifyContent(FlexAlign.Center)
                      } else {
                        Row() {
                          Text(c.title.slice(0, 2).toUpperCase())
                            .fontSize(11.5)
                            .fontWeight(FontWeight.Bold)
                            .fontColor(this.palette.inkSecondary)
                        }
                        .width(30)
                        .height(30)
                        .borderRadius(8)
                        .backgroundColor(this.palette.surfaceElevated)
                        .justifyContent(FlexAlign.Center)
                      }

                      Column({ space: 2 }) {
                        Text(c.title)
                          .fontSize(14.5)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(this.palette.ink)
                          .maxLines(1)
                        Row({ space: 5 }) {
                          Row()
                            .width(7)
                            .height(7)
                            .borderRadius(4)
                            .backgroundColor(
                              c.needsOwnerAction
                                ? this.palette.indicatorOrange
                                : c.statusLook === 'ok'
                                  ? this.palette.success
                                  : c.statusLook === 'failed'
                                    ? this.palette.danger
                                    : this.palette.inkTertiary
                            )
                          Text(c.statusLabel)
                            .fontSize(12)
                            .fontColor(
                              c.needsOwnerAction
                                ? this.palette.indicatorOrange
                                : this.palette.inkSecondary
                            )
                            .maxLines(1)
                        }
                      }
                      .layoutWeight(1)
                      .alignItems(HorizontalAlign.Start)

                      Toggle({ type: ToggleType.Switch, isOn: c.enabled })
                        .selectedColor(this.palette.brandAccent)
                        .enabled(this.isHerConvOnline() && c.editable)
                        .onChange((isOn: boolean) => {
                          if (isOn !== c.enabled) {
                            this.toggleQuickConnector(c, isOn);
                          }
                        })
                    }
                    .width('100%')
                    .padding({ left: 14, right: 14, top: 10, bottom: 10 })
                  }
                  .width('100%')
                },
                (c: HerConnectorItemDto) => `qc-${c.name}-${c.enabled}-${c.statusLook}`
              )
            }
            .width('100%')
          }
          .align(Alignment.Top)
          .constraintSize({ maxHeight: 300 })
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })

          Text(L('Her stops using a connector turned off from her next step.'))
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .width('100%')
            .padding({ left: 4, right: 4 })
        }

        Row({ space: 8 }) {
          Text(L('Manage Connectors'))
            .fontSize(14.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .layoutWeight(1)
          HermeshSymbol({
            name: 'chevron.right',
            sizeVp: 14,
            color: this.palette.inkTertiary,
          })
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 13, bottom: 13 })
        .backgroundColor(this.palette.surface)
        .borderRadius(16)
        .border({ width: 0.5, color: this.palette.border })
        .onClick(() => {
          triggerLightHaptic();
          this.connectorsSheetOpen = false;
          AppStore.instance.pushRoute(createRouteEntry('HerConnectors'));
        })
      }
      .width('100%')
      .constraintSize({ maxWidth: 540 })
      .padding(20)
      .backgroundColor(this.palette.bg)
      .borderRadius({ topLeft: 24, topRight: 24 })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderEnvPickerOverlay() {
    Stack({ alignContent: Alignment.BottomStart }) {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#28000000')
        .onClick(() => {
          this.envPickerOpen = false;
        })

      Column() {
        ForEach(
          this.herEnabledMachines(),
          (m: HerMachineOptionDto) => {
            Row({ space: 10 }) {
              EnvironmentBadgeView({
                platform: this.machinePlatformForId(m.machineId),
                machineName: m.machineName,
                online: m.online,
                sizeVp: 20,
                tiled: false,
                showDot: true,
                isDark: this.palette.isDark,
              })
              Text(m.machineName)
                .fontSize(14.5)
                .fontWeight(m.machineId === this.herState.machineId ? FontWeight.Bold : FontWeight.Regular)
                .fontColor(this.palette.ink)
                .layoutWeight(1)
              if (m.unreadCount > 0) {
                Text(`${m.unreadCount}`)
                  .fontSize(11.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor('#FFFFFF')
                  .backgroundColor(this.palette.brandAccent)
                  .borderRadius(10)
                  .padding({ left: 6, right: 6, top: 2, bottom: 2 })
              }
              if (m.machineId === this.herState.machineId) {
                HermeshSymbol({
                  name: 'checkmark',
                  sizeVp: 14,
                  color: this.palette.brandAccent,
                  strokeWidth: 2.1,
                })
              }
            }
            .width('100%')
            .padding({ left: 16, right: 16, top: 12, bottom: 12 })
            .onClick(() => {
              this.envPickerOpen = false;
              const eng = AppStore.instance.getEngine();
              if (eng !== null) {
                triggerLightHaptic();
                eng.her.selectMachine(m.machineId);
              }
            })
          },
          (m: HerMachineOptionDto) => `ep-${m.machineId}-${m.online ? 'up' : 'dn'}`
        )

        Divider()
          .color(this.palette.borderSubtle)
          .strokeWidth(0.5)
          .margin({ top: 4, bottom: 4 })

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
        .padding({ left: 16, right: 16, top: 12, bottom: 12 })
        .onClick(() => {
          triggerLightHaptic();
          this.envPickerOpen = false;
          this.addEnvSheetOpen = true;
        })
      }
      .width(260)
      .padding({ top: 6, bottom: 6 })
      .margin({ left: 16, bottom: 104 })
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
      .shadow({
        radius: 24,
        color: this.palette.isDark ? '#54000000' : '#22000000',
        offsetX: 0,
        offsetY: 8,
      })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderAddEnvironmentModal() {
    Stack({ alignContent: Alignment.Bottom }) {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.addEnvSheetOpen = false;
        })

      Column({ space: 14 }) {
        Row({ space: 8 }) {
          HerSmallCatView({
            sizeVp: 22,
            filled: true,
          })
          Text(L('Add an Environment'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Blank()
          Text(L('Close'))
            .fontSize(14)
            .fontColor(this.palette.inkSecondary)
            .onClick(() => {
              this.addEnvSheetOpen = false;
            })
        }
        .width('100%')

        Text(L('Her’s conversations, files and model keys stay on that machine.'))
          .fontSize(13.5)
          .fontColor(this.palette.inkSecondary)
          .width('100%')

        Scroll() {
          this.renderMachineChoicesList()
        }
        .align(Alignment.Top)
        .constraintSize({ maxHeight: 380 })
      }
      .width('100%')
      .constraintSize({ maxWidth: 560 })
      .padding(20)
      .backgroundColor(this.palette.bg)
      .borderRadius({ topLeft: 24, topRight: 24 })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderAiSharingConsentModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.aiConsentDialogOpen = false;
          this.pendingConsentPayload = null;
        })

      Column({ space: 14 }) {
        Text(L('Share data with third-party AI?'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)

        Text(
          L(
            'Data: messages, chat history, images, attachment contents, memory, and tool results, which may include data from connected services.\n\nPurpose: generate replies and perform Her’s tasks, including scheduled tasks on your computer.\n\nNote: Her sends data through your computer to the AI model service configured there, including any custom provider or gateway.'
          )
        )
          .fontSize(13)
          .lineHeight(19)
          .fontColor(this.palette.inkSecondary)

        Row({ space: 10 }) {
          Button(L('Don’t Allow'))
            .layoutWeight(1)
            .height(40)
            .fontSize(13.5)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(12)
            .onClick(() => {
              this.aiConsentDialogOpen = false;
              this.pendingConsentPayload = null;
            })

          Button(L('Allow AI Sharing'))
            .layoutWeight(1)
            .height(40)
            .fontSize(13.5)
            .fontWeight(FontWeight.Bold)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(12)
            .onClick(() => {
              AppStore.instance.setBoolPref('her-ai-consent', true);
              this.aiConsentDialogOpen = false;
              const pending = this.pendingConsentPayload;
              this.pendingConsentPayload = null;
              if (pending !== null) {
                this.composerText = '';
                this.stagedPhotos = [];
                this.stagedFiles = [];
                this.stagedQuotes = [];
                this.executeSendPayload(pending);
              }
            })
        }
        .width('100%')
      }
      .width('88%')
      .constraintSize({ maxWidth: 400 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderMarkNoteModal() {
    if (this.markSheetQuote !== null) {
      Stack() {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor('#66000000')
          .onClick(() => {
            this.editingStagedQuoteIndex = -1;
            this.markSheetQuote = null;
          })

        Column({ space: 12 }) {
          Text(L('Mark'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)

          Row({ space: 9 }) {
            Column()
              .width(3)
              .height(42)
              .borderRadius(1.5)
              .backgroundColor('#E8A000')

            Column({ space: 2 }) {
              Text(
                this.markSheetQuote.own
                  ? L('Your Words')
                  : L('%@’s Words', this.herState.botName)
              )
                .fontSize(11.5)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)
              Text(this.markSheetQuote.text)
                .fontSize(13.5)
                .lineHeight(19)
                .fontColor(this.palette.ink)
                .maxLines(4)
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)
          }
          .width('100%')
          .padding(10)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(12)
          .alignItems(VerticalAlign.Top)

          TextArea({
            text: this.markNoteDraft,
            placeholder: L('Ask, or Say Something (Optional)'),
          })
            .width('100%')
            .constraintSize({ minHeight: 84, maxHeight: 148 })
            .fontSize(14.5)
            .lineHeight(20)
            .fontColor(this.palette.ink)
            .placeholderColor(this.palette.inkTertiary)
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(12)
            .padding(12)
            .onChange((v: string) => {
              this.markNoteDraft = v;
            })

          Row({ space: 10 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(40)
              .fontSize(14)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(12)
              .onClick(() => {
                this.editingStagedQuoteIndex = -1;
                this.markSheetQuote = null;
              })

            Button(L('Done'))
              .layoutWeight(1)
              .height(40)
              .fontSize(14)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(12)
              .onClick(() => {
                this.commitMarkNote();
              })
          }
          .width('100%')
        }
        .width('88%')
        .constraintSize({ maxWidth: 400 })
        .padding(18)
        .backgroundColor(this.palette.surface)
        .borderRadius(20)
        .border({ width: 0.5, color: this.palette.border })
        .shadow({
          radius: 24,
          color: this.palette.isDark ? '#54000000' : '#22000000',
          offsetX: 0,
          offsetY: 8,
        })
      }
      .width('100%')
      .height('100%')
    }
  }

  @Builder
  renderDeliverablePreviewModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.previewSheetOpen = false;
        })

      Column({ space: 12 }) {
        Row({ space: 10 }) {
          Text(this.previewTitle)
            .fontSize(16)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .maxLines(1)
            .layoutWeight(1)

          if (this.previewLocalBytes !== null) {
            Text(L('Save'))
              .fontSize(14)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.brandAccent)
              .onClick(() => {
                const b = this.previewLocalBytes;
                if (b !== null) {
                  AppStore.instance.saveBytesWithDocumentPicker(this.previewTitle, b);
                }
              })
          }

          Text(L('Close'))
            .fontSize(14)
            .fontColor(this.palette.inkSecondary)
            .onClick(() => {
              this.previewSheetOpen = false;
            })
        }
        .width('100%')

        Scroll() {
          Column() {
            if (this.previewImageBase64.length > 0) {
              Image(`data:${this.previewImageMime};base64,${this.previewImageBase64}`)
                .width('100%')
                .objectFit(ImageFit.Contain)
            } else {
              MarkdownView({
                markdown: this.previewMarkdown,
                streaming: false,
                palette: this.palette,
              })
            }
          }
          .width('100%')
        }
        .align(Alignment.Top)
        .layoutWeight(1)
        .width('100%')
      }
      .width('92%')
      .constraintSize({ maxWidth: 600 })
      .height('80%')
      .padding(18)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
  }
}
