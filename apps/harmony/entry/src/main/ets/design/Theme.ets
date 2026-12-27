// Hermesh custom non-Material visual design palette (Light & Dark modes), haptic feedback,
// clipboard helper, and unified vector icon & brand primitives matching iOS Components.swift.

import { pasteboard } from '@kit.BasicServicesKit';
import { vibrator } from '@kit.SensorServiceKit';

export interface HermeshPalette {
  isDark: boolean;
  bg: string;
  surface: string;
  surfaceElevated: string;
  surfaceCode: string;
  ink: string;
  inkSecondary: string;
  inkTertiary: string;
  border: string;
  borderSubtle: string;
  separator: string;
  fill: string;
  fill2: string;
  fill3: string;
  accent: string;
  accentSoft: string;
  accentText: string;
  brandAccent: string;
  brandAccentSoft: string;
  bubble: string;
  bubbleText: string;
  indicatorOrange: string;
  success: string;
  successSoft: string;
  warning: string;
  warningSoft: string;
  danger: string;
  dangerSoft: string;
  diffAddBg: string;
  diffAddFg: string;
  diffDelBg: string;
  diffDelFg: string;
  gitAdd: string;
  gitDel: string;
  gitMerged: string;
  gitDirty: string;
  mathArgb: number;
}

export const LIGHT_PALETTE: HermeshPalette = {
  isDark: false,
  bg: '#F2F2F7',
  surface: '#FFFFFF',
  surfaceElevated: '#F4F4F7',
  surfaceCode: '#F6F7FA',
  ink: '#111113',
  inkSecondary: '#636366',
  inkTertiary: '#8E8E93',
  border: '#E2E2E8',
  borderSubtle: '#ECECF0',
  separator: '#E5E5EA',
  fill: '#0C000000',
  fill2: '#14000000',
  fill3: '#20000000',
  accent: '#18181B',
  accentSoft: '#E8E8ED',
  accentText: '#2D4AE6',
  brandAccent: '#3D5BFF',
  brandAccentSoft: '#1A3D5BFF',
  bubble: '#3D5BFF',
  bubbleText: '#FFFFFF',
  indicatorOrange: '#FF9500',
  success: '#16794B',
  successSoft: '#E6F6EE',
  warning: '#B45309',
  warningSoft: '#FFF3DC',
  danger: '#C81E1E',
  dangerSoft: '#FEE6E6',
  diffAddBg: '#E7F6EC',
  diffAddFg: '#14532D',
  diffDelBg: '#FCE8E8',
  diffDelFg: '#7F1D1D',
  gitAdd: '#2F7D4A',
  gitDel: '#9F323B',
  gitMerged: '#6E4AC8',
  gitDirty: '#B56812',
  mathArgb: 0xff111113,
};

export const DARK_PALETTE: HermeshPalette = {
  isDark: true,
  bg: '#0B0B0D',
  surface: '#17171A',
  surfaceElevated: '#222227',
  surfaceCode: '#18181B',
  ink: '#F5F5F7',
  inkSecondary: '#98989F',
  inkTertiary: '#636368',
  border: '#2C2C32',
  borderSubtle: '#222227',
  separator: '#2A2A30',
  fill: '#0EFFFFFF',
  fill2: '#17FFFFFF',
  fill3: '#24FFFFFF',
  accent: '#F5F5F7',
  accentSoft: '#2A2A30',
  accentText: '#8FA2FF',
  brandAccent: '#4A66FF',
  brandAccentSoft: '#295B79FF',
  bubble: '#4A66FF',
  bubbleText: '#FFFFFF',
  indicatorOrange: '#FF9F0A',
  success: '#34D399',
  successSoft: '#132B21',
  warning: '#FBBF24',
  warningSoft: '#2D220D',
  danger: '#F87171',
  dangerSoft: '#2E1618',
  diffAddBg: '#0E291B',
  diffAddFg: '#86EFAC',
  diffDelBg: '#2F1215',
  diffDelFg: '#FCA5A5',
  gitAdd: '#70A365',
  gitDel: '#DC848A',
  gitMerged: '#A88CE8',
  gitDirty: '#E29D46',
  mathArgb: 0xfff5f5f7,
};

export function paletteForMode(darkMode: boolean): HermeshPalette {
  return darkMode ? DARK_PALETTE : LIGHT_PALETTE;
}

export function triggerLightHaptic(): void {
  try {
    const effect: vibrator.VibrateTime = {
      type: 'time',
      duration: 12,
    };
    const attr: vibrator.VibrateAttribute = {
      id: 0,
      usage: 'touch',
    };
    vibrator.startVibration(effect, attr).catch(() => {
      // Haptics unavailable on emulator
    });
  } catch {
    // Haptics unavailable on emulator
  }
}

export function copyTextToClipboard(text: string): void {
  try {
    const data = pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, text);
    const sysBoard = pasteboard.getSystemPasteboard();
    sysBoard.setData(data).catch(() => {
      // Best-effort clipboard write
    });
  } catch {
    // Best-effort clipboard write
  }
}

export function normalizeAgentKey(agentId: string): string {
  let clean: string = agentId.trim().toLowerCase();
  const parenIdx: number = clean.indexOf('(');
  if (parenIdx > 0) {
    clean = clean.slice(0, parenIdx).trim();
  }
  clean = clean.replace(/[\s_]+/g, '-');
  return clean;
}

export function rawfileIconForAgent(agentId: string): string {
  const clean: string = normalizeAgentKey(agentId);
  if (clean === 'claude' || clean === 'claude-code' || clean === 'anthropic') return 'icons/logo_claude.png';
  if (clean === 'codex' || clean === 'openai' || clean === 'chatgpt') return 'icons/logo_codex.png';
  if (clean === 'antigravity') return 'icons/logo_antigravity.png';
  if (clean === 'gemini' || clean === 'google' || clean === 'gemini-cli') return 'icons/logo_gemini.png';
  if (clean === 'cursor' || clean === 'cursor-agent') return 'icons/logo_cursor.png';
  if (clean === 'copilot' || clean === 'github-copilot') return 'icons/logo_copilot.svg';
  if (clean === 'deepseek') return 'icons/logo_deepseek.png';
  if (clean === 'grok' || clean === 'xai') return 'icons/logo_grok.png';
  if (clean === 'grokbot' || clean === 'grok-bot') return 'icons/logo_grokbot.png';
  if (clean === 'kimi' || clean === 'moonshot' || clean === 'kimi-cli') return 'icons/logo_kimi.png';
  if (clean === 'kiro') return 'icons/logo_kiro.png';
  if (clean === 'minimax') return 'icons/logo_minimax.png';
  if (clean === 'muse') return 'icons/logo_muse.png';
  if (clean === 'omp') return 'icons/logo_omp.png';
  if (clean === 'openclaw') return 'icons/logo_openclaw.png';
  if (clean === 'opencode' || clean === 'opencode-go') return 'icons/logo_opencode.png';
  if (clean === 'qoder' || clean === 'qoder-cn') return 'icons/logo_qoder.png';
  if (clean === 'qwen' || clean === 'qwen-code' || clean === 'bailian' || clean === 'dashscope') return 'icons/logo_qwen.svg';
  if (clean === 'qwenpaw') return 'icons/logo_qwenpaw.png';
  if (clean === 'auggie' || clean === 'augment') return 'icons/logo_auggie.svg';
  if (clean === 'codebuddy') return 'icons/logo_codebuddy.png';
  if (clean === 'goose') return 'icons/logo_goose.svg';
  return '';
}

function hsvToHex(hDeg: number, s: number, v: number): string {
  const c: number = v * s;
  const hh: number = ((hDeg % 360) + 360) % 360 / 60;
  const x: number = c * (1 - Math.abs((hh % 2) - 1));
  const m: number = v - c;
  let r1: number = 0;
  let g1: number = 0;
  let b1: number = 0;
  if (hh < 1) {
    r1 = c; g1 = x; b1 = 0;
  } else if (hh < 2) {
    r1 = x; g1 = c; b1 = 0;
  } else if (hh < 3) {
    r1 = 0; g1 = c; b1 = x;
  } else if (hh < 4) {
    r1 = 0; g1 = x; b1 = c;
  } else if (hh < 5) {
    r1 = x; g1 = 0; b1 = c;
  } else {
    r1 = c; g1 = 0; b1 = x;
  }
  const r: number = Math.min(255, Math.max(0, Math.round((r1 + m) * 255)));
  const g: number = Math.min(255, Math.max(0, Math.round((g1 + m) * 255)));
  const b: number = Math.min(255, Math.max(0, Math.round((b1 + m) * 255)));
  const rh: string = r.toString(16).padStart(2, '0');
  const gh: string = g.toString(16).padStart(2, '0');
  const bh: string = b.toString(16).padStart(2, '0');
  return `#${rh}${gh}${bh}`;
}

export function agentFallbackColorHex(agentId: string): string {
  const key: string = normalizeAgentKey(agentId);
  let hash: number = 5381;
  for (let i = 0; i < key.length; i++) {
    hash = ((hash << 5) + hash + key.charCodeAt(i)) & 0x7fffffff;
  }
  const hue: number = hash % 360;
  return hsvToHex(hue, 0.55, 0.78);
}

export function agentInitialText(agentId: string): string {
  const trimmed: string = agentId.trim();
  if (trimmed.length === 0) return 'A';
  for (let i = 0; i < trimmed.length; i++) {
    const ch: string = trimmed.charAt(i);
    if ((ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || trimmed.charCodeAt(i) > 127) {
      return ch.toUpperCase();
    }
  }
  return trimmed.charAt(0).toUpperCase();
}

export function rawfileIconForConnector(connectorId: string): string {
  const clean: string = connectorId.trim().toLowerCase().replace(/-/g, '_');
  const known: Array<string> = [
    'airtable', 'amplitude', 'apify', 'aws_knowledge', 'canva',
    'cloudflare_docs', 'context7', 'deepwiki', 'exa', 'fireflies',
    'github', 'gitmcp', 'granola', 'huggingface', 'jina',
    'linear', 'microsoft_learn', 'monday', 'neon', 'notion',
    'posthog', 'sentry', 'tavily', 'todoist', 'vercel',
  ];
  for (let i = 0; i < known.length; i++) {
    if (clean === known[i] || clean.includes(known[i])) {
      return `icons/connector_${known[i]}.png`;
    }
  }
  return '';
}

export function rawfileIconForChannel(kind: string): string {
  const clean: string = kind.trim().toLowerCase();
  if (clean === 'feishu' || clean === 'lark') return 'icons/channel_feishu.svg';
  if (clean === 'weixin' || clean === 'wechat') return 'icons/channel_weixin.svg';
  if (clean === 'telegram') return 'icons/channel_telegram.svg';
  return '';
}

function drawRoundedRectPath(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  w: number,
  h: number,
  r: number
): void {
  const cr: number = Math.max(0, Math.min(r, Math.min(w, h) / 2));
  ctx.beginPath();
  ctx.moveTo(x + cr, y);
  ctx.lineTo(x + w - cr, y);
  ctx.arcTo(x + w, y, x + w, y + cr, cr);
  ctx.lineTo(x + w, y + h - cr);
  ctx.arcTo(x + w, y + h, x + w - cr, y + h, cr);
  ctx.lineTo(x + cr, y + h);
  ctx.arcTo(x, y + h, x, y + h - cr, cr);
  ctx.lineTo(x, y + cr);
  ctx.arcTo(x, y, x + cr, y, cr);
  ctx.closePath();
}

// --- Signature 3-Beam Hermesh Mark (Components.swift:423-448) ---

@Component
export struct HermeshMarkView {
  @Prop @Watch('redraw') sizeVp: number = 22;
  @Prop @Watch('redraw') mono: boolean = false;
  @Prop @Watch('redraw') monoHex: string = '#8E8E93';
  @Prop @Watch('redraw') isDark: boolean = false;

  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private ready: boolean = false;

  redraw(): void {
    if (this.ready) {
      this.drawMark();
    }
  }

  private drawMark(): void {
    const s: number = Math.max(10, this.sizeVp);
    this.ctx.clearRect(0, 0, s, s);
    this.ctx.save();
    this.ctx.translate(s / 2.0, s / 2.0);
    const k: number = s / 104.0;
    this.ctx.scale(k, k);
    this.ctx.lineCap = 'round';
    this.ctx.lineWidth = 12.0;

    for (let i = 0; i < 3; i++) {
      const a: number = (i * Math.PI) / 3.0;
      const dx: number = Math.cos(a);
      const dy: number = Math.sin(a);
      const nx: number = -dy;
      const ny: number = dx;
      const mx: number = nx * 10.0;
      const my: number = ny * 10.0;
      const x0: number = mx - dx * 37.0;
      const y0: number = my - dy * 37.0;
      const x1: number = mx + dx * 37.0;
      const y1: number = my + dy * 37.0;

      if (this.mono) {
        this.ctx.strokeStyle = this.monoHex;
        this.ctx.globalAlpha = i === 1 ? 0.68 : 0.88;
      } else {
        const g = this.ctx.createLinearGradient(x0, y0, x1, y1);
        if (this.isDark) {
          g.addColorStop(0, '#22E1C9');
          g.addColorStop(0.5, '#3E7BFF');
          g.addColorStop(1, '#7B61FF');
          this.ctx.globalAlpha = 0.82;
        } else {
          g.addColorStop(0, '#0891B2');
          g.addColorStop(0.5, '#2F6BF0');
          g.addColorStop(1, '#6D3CF0');
          this.ctx.globalAlpha = 0.82;
        }
        this.ctx.strokeStyle = g;
      }
      this.ctx.beginPath();
      this.ctx.moveTo(x0, y0);
      this.ctx.lineTo(x1, y1);
      this.ctx.stroke();
    }

    this.ctx.restore();
  }

  build() {
    Canvas(this.ctx)
      .width(this.sizeVp)
      .height(this.sizeVp)
      .onReady(() => {
        this.ready = true;
        this.drawMark();
      })
  }
}

// --- Animated 3-Beam Hermesh MovingMark (Loading.swift:22-134) ---

@Component
export struct MovingMarkView {
  @Prop @Watch('redraw') sizeVp: number = 22;
  @Prop @Watch('redraw') motion: string = 'pulse'; // 'pulse' | 'seq' | 'wait'
  @Prop @Watch('redraw') isDark: boolean = false;
  @Prop @Watch('redraw') mono: boolean = false;
  @Prop @Watch('redraw') monoHex: string = '#8E8E93';

  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private ready: boolean = false;
  private timerId: number = -1;
  private phaseRad: number = 0;

  aboutToAppear(): void {
    this.startTimer();
  }

  aboutToDisappear(): void {
    this.stopTimer();
  }

  private startTimer(): void {
    this.stopTimer();
    this.timerId = setInterval(() => {
      this.phaseRad += 0.16;
      if (this.phaseRad > Math.PI * 200) {
        this.phaseRad = 0;
      }
      if (this.ready) {
        this.drawMoving();
      }
    }, 45);
  }

  private stopTimer(): void {
    if (this.timerId !== -1) {
      clearInterval(this.timerId);
      this.timerId = -1;
    }
  }

  redraw(): void {
    if (this.ready) {
      this.drawMoving();
    }
  }

  private drawMoving(): void {
    const s: number = Math.max(10, this.sizeVp);
    this.ctx.clearRect(0, 0, s, s);
    this.ctx.save();
    this.ctx.translate(s / 2.0, s / 2.0);
    const k: number = s / 104.0;
    this.ctx.scale(k, k);
    this.ctx.lineCap = 'round';
    this.ctx.lineWidth = 12.0;

    for (let i = 0; i < 3; i++) {
      const a: number = (i * Math.PI) / 3.0;
      const dx: number = Math.cos(a);
      const dy: number = Math.sin(a);
      const nx: number = -dy;
      const ny: number = dx;
      const mx: number = nx * 10.0;
      const my: number = ny * 10.0;

      const wave: number = 0.5 + 0.5 * Math.sin(this.phaseRad - i * 1.05);
      const halfLen: number = this.motion === 'pulse' ? 27.0 + 10.0 * wave : 24.0 + 13.0 * wave;
      const x0: number = mx - dx * halfLen;
      const y0: number = my - dy * halfLen;
      const x1: number = mx + dx * halfLen;
      const y1: number = my + dy * halfLen;

      if (this.mono) {
        this.ctx.strokeStyle = this.monoHex;
        this.ctx.globalAlpha = 0.35 + 0.55 * wave;
      } else {
        const g = this.ctx.createLinearGradient(x0, y0, x1, y1);
        if (this.isDark) {
          g.addColorStop(0, '#22E1C9');
          g.addColorStop(0.5, '#3E7BFF');
          g.addColorStop(1, '#7B61FF');
        } else {
          g.addColorStop(0, '#0891B2');
          g.addColorStop(0.5, '#2F6BF0');
          g.addColorStop(1, '#6D3CF0');
        }
        this.ctx.strokeStyle = g;
        this.ctx.globalAlpha = 0.38 + 0.52 * wave;
      }
      this.ctx.beginPath();
      this.ctx.moveTo(x0, y0);
      this.ctx.lineTo(x1, y1);
      this.ctx.stroke();
    }

    this.ctx.restore();
  }

  build() {
    Canvas(this.ctx)
      .width(this.sizeVp)
      .height(this.sizeVp)
      .onReady(() => {
        this.ready = true;
        this.drawMoving();
      })
  }
}

// --- Her Small Cat (monochrome outline OR full-color shaded lavender plush cat, DrawerView.swift & HerAvatar.swift) ---

@Component
export struct HerSmallCatView {
  @Prop @Watch('redraw') sizeVp: number = 20;
  @Prop @Watch('redraw') strokeHex: string = '#111113';
  @Prop @Watch('redraw') filled: boolean = false;

  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private ready: boolean = false;

  redraw(): void {
    if (this.ready) {
      this.drawCat();
    }
  }

  private drawCat(): void {
    const s: number = Math.max(10, this.sizeVp);
    this.ctx.clearRect(0, 0, s, s);
    const scale: number = s / 24.0;
    this.ctx.save();
    this.ctx.scale(scale, scale);
    this.ctx.lineCap = 'round';
    this.ctx.lineJoin = 'round';

    if (this.filled) {
      // Shaded lavender plush cat matching iOS HerAvatar
      // Ears
      this.ctx.fillStyle = '#C4CDF8';
      this.ctx.beginPath();
      this.ctx.moveTo(4.2, 12.2);
      this.ctx.quadraticCurveTo(3.8, 4.4, 5.4, 4.2);
      this.ctx.quadraticCurveTo(8.2, 4.8, 10.2, 7.8);
      this.ctx.closePath();
      this.ctx.fill();

      this.ctx.beginPath();
      this.ctx.moveTo(19.8, 12.2);
      this.ctx.quadraticCurveTo(20.2, 4.4, 18.6, 4.2);
      this.ctx.quadraticCurveTo(15.8, 4.8, 13.8, 7.8);
      this.ctx.closePath();
      this.ctx.fill();

      // Inner pink ear blush
      this.ctx.fillStyle = '#FFA3BE';
      this.ctx.globalAlpha = 0.55;
      this.ctx.beginPath();
      this.ctx.moveTo(5.4, 10.5);
      this.ctx.quadraticCurveTo(5.3, 6.2, 6.1, 6.0);
      this.ctx.quadraticCurveTo(7.8, 6.6, 8.9, 8.6);
      this.ctx.closePath();
      this.ctx.fill();

      this.ctx.beginPath();
      this.ctx.moveTo(18.6, 10.5);
      this.ctx.quadraticCurveTo(18.7, 6.2, 17.9, 6.0);
      this.ctx.quadraticCurveTo(16.2, 6.6, 15.1, 8.6);
      this.ctx.closePath();
      this.ctx.fill();
      this.ctx.globalAlpha = 1.0;

      // Head coat gradient
      const coat = this.ctx.createLinearGradient(12, 6, 12, 20.5);
      coat.addColorStop(0, '#E8ECFF');
      coat.addColorStop(0.55, '#CED6FC');
      coat.addColorStop(1, '#B2BCF0');
      this.ctx.fillStyle = coat;
      this.ctx.beginPath();
      this.ctx.moveTo(3.6, 13.8);
      this.ctx.quadraticCurveTo(3.5, 7.3, 12.0, 7.3);
      this.ctx.quadraticCurveTo(20.5, 7.3, 20.4, 13.8);
      this.ctx.quadraticCurveTo(20.3, 20.2, 12.0, 20.2);
      this.ctx.quadraticCurveTo(3.7, 20.2, 3.6, 13.8);
      this.ctx.closePath();
      this.ctx.fill();

      // Soft cream face patch
      this.ctx.fillStyle = '#FAFBFF';
      this.ctx.beginPath();
      this.ctx.ellipse(12.0, 14.4, 6.3, 4.7, 0, 0, Math.PI * 2);
      this.ctx.fill();

      // Cheek blush
      this.ctx.fillStyle = '#FFA3BE';
      this.ctx.globalAlpha = 0.45;
      this.ctx.beginPath();
      this.ctx.ellipse(7.5, 15.5, 1.35, 0.8, 0, 0, Math.PI * 2);
      this.ctx.fill();
      this.ctx.beginPath();
      this.ctx.ellipse(16.5, 15.5, 1.35, 0.8, 0, 0, Math.PI * 2);
      this.ctx.fill();
      this.ctx.globalAlpha = 1.0;

      // Oval dark plum eyes + white catchlights
      this.ctx.fillStyle = '#3C2F3A';
      this.ctx.beginPath();
      this.ctx.ellipse(9.1, 13.8, 1.15, 1.35, 0, 0, Math.PI * 2);
      this.ctx.fill();
      this.ctx.beginPath();
      this.ctx.ellipse(14.9, 13.8, 1.15, 1.35, 0, 0, Math.PI * 2);
      this.ctx.fill();

      this.ctx.fillStyle = '#FFFFFF';
      this.ctx.beginPath();
      this.ctx.arc(8.75, 13.35, 0.38, 0, Math.PI * 2);
      this.ctx.arc(14.55, 13.35, 0.38, 0, Math.PI * 2);
      this.ctx.fill();

      // Subtle 'w' cat mouth
      this.ctx.strokeStyle = '#6B5868';
      this.ctx.lineWidth = 0.85;
      this.ctx.beginPath();
      this.ctx.moveTo(10.8, 15.6);
      this.ctx.quadraticCurveTo(11.4, 16.3, 12.0, 15.7);
      this.ctx.quadraticCurveTo(12.6, 16.3, 13.2, 15.6);
      this.ctx.stroke();
    } else {
      // Crisp monochrome rounded cat outline matching iOS herCatUIImage
      this.ctx.strokeStyle = this.strokeHex;
      this.ctx.fillStyle = this.strokeHex;
      this.ctx.lineWidth = 1.7;

      this.ctx.beginPath();
      this.ctx.moveTo(4.2, 13.4);
      this.ctx.quadraticCurveTo(4.2, 9.2, 5.0, 5.3);
      this.ctx.quadraticCurveTo(5.3, 4.5, 6.1, 5.1);
      this.ctx.lineTo(9.5, 7.9);
      this.ctx.quadraticCurveTo(12.0, 7.3, 14.5, 7.9);
      this.ctx.lineTo(17.9, 5.1);
      this.ctx.quadraticCurveTo(18.7, 4.5, 19.0, 5.3);
      this.ctx.quadraticCurveTo(19.8, 9.2, 19.8, 13.4);
      this.ctx.quadraticCurveTo(19.9, 19.3, 12.0, 19.4);
      this.ctx.quadraticCurveTo(4.1, 19.3, 4.2, 13.4);
      this.ctx.closePath();
      this.ctx.stroke();

      this.ctx.beginPath();
      this.ctx.arc(9.2, 13.6, 1.15, 0, Math.PI * 2);
      this.ctx.arc(14.8, 13.6, 1.15, 0, Math.PI * 2);
      this.ctx.fill();
    }

    this.ctx.restore();
  }

  build() {
    Canvas(this.ctx)
      .width(this.sizeVp)
      .height(this.sizeVp)
      .onReady(() => {
        this.ready = true;
        this.drawCat();
      })
  }
}

// --- Full-Bleed AgentLogoView (Components.swift:71-136) ---

@Component
export struct AgentLogoView {
  @Prop agentId: string = '';
  @Prop sizeVp: number = 24;
  @Prop isDark: boolean = false;
  @Prop running: boolean = false;
  @Prop elevatedShadow: boolean = false;

  private radiusVp(): number {
    return Math.max(4, Math.round(this.sizeVp * 0.26));
  }

  private isHer(): boolean {
    return normalizeAgentKey(this.agentId) === 'her';
  }

  private iconPath(): string {
    return rawfileIconForAgent(this.agentId);
  }

  build() {
    if (this.isHer()) {
      Stack({ alignContent: Alignment.Center }) {
        HerSmallCatView({
          sizeVp: this.sizeVp,
          filled: true,
        })
      }
      .width(this.sizeVp)
      .height(this.sizeVp)
    } else if (this.iconPath().length > 0) {
      Stack({ alignContent: Alignment.Center }) {
        Image($rawfile(this.iconPath()))
          .width('100%')
          .height('100%')
          .objectFit(ImageFit.Cover)
      }
      .width(this.sizeVp)
      .height(this.sizeVp)
      .backgroundColor('#FFFFFF')
      .borderRadius(this.radiusVp())
      .clip(true)
      .border({
        width: this.running ? 1.5 : 0.5,
        color: this.running ? (this.isDark ? '#8FA2FF' : '#3D5BFF') : (this.isDark ? '#26FFFFFF' : '#14000000'),
      })
      .shadow(
        this.elevatedShadow
          ? { radius: 8, color: this.isDark ? '#40000000' : '#18000000', offsetX: 0, offsetY: 3 }
          : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
      )
    } else {
      Stack({ alignContent: Alignment.Center }) {
        Text(agentInitialText(this.agentId))
          .fontSize(Math.max(9, Math.round(this.sizeVp * 0.5)))
          .fontWeight(FontWeight.Medium)
          .fontColor('#FFFFFF')
          .textAlign(TextAlign.Center)
      }
      .width(this.sizeVp)
      .height(this.sizeVp)
      .backgroundColor(agentFallbackColorHex(this.agentId))
      .borderRadius(this.radiusVp())
      .clip(true)
      .border({
        width: this.running ? 1.5 : 0.5,
        color: this.running ? (this.isDark ? '#8FA2FF' : '#3D5BFF') : (this.isDark ? '#26FFFFFF' : '#14000000'),
      })
      .shadow(
        this.elevatedShadow
          ? { radius: 8, color: this.isDark ? '#40000000' : '#18000000', offsetX: 0, offsetY: 3 }
          : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
      )
    }
  }
}

// --- EnvironmentBadgeView: Lit/Unlit MacBook, Mac Studio/mini, Desktop, Linux Rack, Windows (EnvironmentBadge.swift) ---

@Component
export struct EnvironmentBadgeView {
  @Prop @Watch('redraw') platform: string = 'macos';
  @Prop @Watch('redraw') machineName: string = '';
  @Prop @Watch('redraw') online: boolean = true;
  @Prop @Watch('redraw') sizeVp: number = 34;
  @Prop @Watch('redraw') tiled: boolean = true;
  @Prop @Watch('redraw') showDot: boolean = true;
  @Prop @Watch('redraw') isDark: boolean = false;

  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private ready: boolean = false;

  redraw(): void {
    if (this.ready) {
      this.drawBadge();
    }
  }

  private detectKind(): string {
    const plat: string = this.platform.trim().toLowerCase();
    const name: string = this.machineName.trim().toLowerCase();
    const combined: string = `${plat} ${name}`;
    if (name.includes('windows') || plat === 'windows' || plat === 'win32' || plat === 'win') {
      return 'windows';
    }
    if (
      combined.includes('linux') ||
      combined.includes('ubuntu') ||
      combined.includes('debian') ||
      combined.includes('server') ||
      combined.includes('vps') ||
      combined.includes('cloud')
    ) {
      return 'linux';
    }
    if (name.includes('studio') || name.includes('mini')) return 'mac_studio';
    if (name.includes('imac') || (name.includes('pro') && name.includes('desk'))) return 'desktop';
    return 'macbook';
  }

  private drawBadge(): void {
    const s: number = Math.max(14, this.sizeVp);
    this.ctx.clearRect(0, 0, s, s);
    this.ctx.save();
    const k: number = s / 36.0;
    this.ctx.scale(k, k);

    const tileBgCutout: string = this.isDark ? '#17171A' : '#FFFFFF';
    if (this.tiled) {
      drawRoundedRectPath(this.ctx, 1.0, 1.0, 34.0, 34.0, 9.5);
      if (this.online) {
        const g = this.ctx.createLinearGradient(18, 1, 18, 35);
        if (this.isDark) {
          g.addColorStop(0, '#282A34');
          g.addColorStop(1, '#1C1D24');
        } else {
          g.addColorStop(0, '#FFFFFF');
          g.addColorStop(1, '#EDF2FA');
        }
        this.ctx.fillStyle = g;
      } else {
        this.ctx.fillStyle = this.isDark ? '#1D1D22' : '#F3F3F7';
      }
      this.ctx.fill();

      this.ctx.strokeStyle = this.isDark ? (this.online ? '#3A3D4A' : '#2A2A32') : (this.online ? '#D5DCE8' : '#E3E3E9');
      this.ctx.lineWidth = 0.8;
      this.ctx.stroke();
    }

    const fg: string = this.online
      ? (this.isDark ? '#E8ECF6' : '#273042')
      : (this.isDark ? '#787882' : '#8E8E96');
    const screenFill: string = this.online
      ? (this.isDark ? '#3B5BDB' : '#4C6EF5')
      : 'transparent';

    this.ctx.strokeStyle = fg;
    this.ctx.fillStyle = fg;
    this.ctx.lineWidth = 1.65;
    this.ctx.lineCap = 'round';
    this.ctx.lineJoin = 'round';

    const kind: string = this.detectKind();
    if (kind === 'linux') {
      // Stacked dual server chassis
      drawRoundedRectPath(this.ctx, 8.5, 9.5, 19.0, 7.2, 2.2);
      this.ctx.stroke();
      drawRoundedRectPath(this.ctx, 8.5, 19.3, 19.0, 7.2, 2.2);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.arc(12.2, 13.1, 1.1, 0, Math.PI * 2);
      this.ctx.arc(12.2, 22.9, 1.1, 0, Math.PI * 2);
      this.ctx.fill();
      this.ctx.beginPath();
      this.ctx.moveTo(20.5, 13.1);
      this.ctx.lineTo(24.2, 13.1);
      this.ctx.moveTo(20.5, 22.9);
      this.ctx.lineTo(24.2, 22.9);
      this.ctx.stroke();
    } else if (kind === 'windows') {
      // Monitor with 4-pane window grid
      drawRoundedRectPath(this.ctx, 8.5, 9.0, 19.0, 13.5, 2.2);
      this.ctx.stroke();
      this.ctx.lineWidth = 1.2;
      this.ctx.beginPath();
      this.ctx.moveTo(18.0, 11.8);
      this.ctx.lineTo(18.0, 19.7);
      this.ctx.moveTo(12.5, 15.75);
      this.ctx.lineTo(23.5, 15.75);
      this.ctx.stroke();
      this.ctx.lineWidth = 1.65;
      this.ctx.beginPath();
      this.ctx.moveTo(18.0, 22.5);
      this.ctx.lineTo(18.0, 26.2);
      this.ctx.moveTo(13.5, 26.2);
      this.ctx.lineTo(22.5, 26.2);
      this.ctx.stroke();
    } else if (kind === 'mac_studio') {
      // Sleek aluminum Mac Studio / Mac mini chassis + front slot & status LED
      drawRoundedRectPath(this.ctx, 7.8, 13.0, 20.4, 10.0, 3.2);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.moveTo(11.5, 18.2);
      this.ctx.lineTo(16.5, 18.2);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.arc(23.6, 18.2, 1.1, 0, Math.PI * 2);
      this.ctx.fill();
    } else {
      // Default MacBook silhouette
      if (this.online && this.tiled) {
        this.ctx.save();
        this.ctx.globalAlpha = this.isDark ? 0.25 : 0.14;
        this.ctx.fillStyle = screenFill;
        drawRoundedRectPath(this.ctx, 9.8, 10.3, 16.4, 11.2, 1.6);
        this.ctx.fill();
        this.ctx.restore();
      }
      drawRoundedRectPath(this.ctx, 9.2, 9.8, 17.6, 12.2, 2.0);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.moveTo(6.4, 24.4);
      this.ctx.lineTo(29.6, 24.4);
      this.ctx.stroke();
    }

    if (this.showDot) {
      const cx: number = this.tiled ? 30.2 : 29.5;
      const cy: number = this.tiled ? 30.2 : 29.5;
      // Cutout halo
      this.ctx.fillStyle = tileBgCutout;
      this.ctx.beginPath();
      this.ctx.arc(cx, cy, 5.2, 0, Math.PI * 2);
      this.ctx.fill();

      if (this.online) {
        this.ctx.fillStyle = '#22C55E';
        this.ctx.beginPath();
        this.ctx.arc(cx, cy, 3.6, 0, Math.PI * 2);
        this.ctx.fill();
      } else {
        this.ctx.strokeStyle = this.isDark ? '#6E6E77' : '#9A9AA2';
        this.ctx.lineWidth = 1.6;
        this.ctx.beginPath();
        this.ctx.arc(cx, cy, 3.0, 0, Math.PI * 2);
        this.ctx.stroke();
      }
    }

    this.ctx.restore();
  }

  build() {
    Canvas(this.ctx)
      .width(this.sizeVp)
      .height(this.sizeVp)
      .onReady(() => {
        this.ready = true;
        this.drawBadge();
      })
  }
}

// --- TrustedShieldGlyphView (checkmark.shield.fill) ---

@Component
export struct TrustedShieldGlyphView {
  @Prop @Watch('redraw') sizeVp: number = 18;
  @Prop @Watch('redraw') color: string = '#16794B';
  @Prop @Watch('redraw') checkColor: string = '#FFFFFF';

  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private ready: boolean = false;

  redraw(): void {
    if (this.ready) {
      this.drawShield();
    }
  }

  private drawShield(): void {
    const s: number = Math.max(10, this.sizeVp);
    this.ctx.clearRect(0, 0, s, s);
    this.ctx.save();
    const k: number = s / 24.0;
    this.ctx.scale(k, k);

    this.ctx.fillStyle = this.color;
    this.ctx.beginPath();
    this.ctx.moveTo(12.0, 2.4);
    this.ctx.lineTo(19.6, 5.4);
    this.ctx.lineTo(19.6, 11.4);
    this.ctx.quadraticCurveTo(19.6, 17.8, 12.0, 21.6);
    this.ctx.quadraticCurveTo(4.4, 17.8, 4.4, 11.4);
    this.ctx.lineTo(4.4, 5.4);
    this.ctx.closePath();
    this.ctx.fill();

    this.ctx.strokeStyle = this.checkColor;
    this.ctx.lineWidth = 2.1;
    this.ctx.lineCap = 'round';
    this.ctx.lineJoin = 'round';
    this.ctx.beginPath();
    this.ctx.moveTo(8.7, 12.1);
    this.ctx.lineTo(11.1, 14.5);
    this.ctx.lineTo(15.6, 9.6);
    this.ctx.stroke();

    this.ctx.restore();
  }

  build() {
    Canvas(this.ctx)
      .width(this.sizeVp)
      .height(this.sizeVp)
      .onReady(() => {
        this.ready = true;
        this.drawShield();
      })
  }
}

// --- FolderBadgeIconView (FolderBrowser.swift:225-244) ---

@Component
export struct FolderBadgeIconView {
  @Prop @Watch('redraw') sizeVp: number = 22;
  @Prop @Watch('redraw') color: string = '#3D5BFF';
  @Prop @Watch('redraw') badge: string = ''; // '' | 'git' | 'lock'
  @Prop @Watch('redraw') cutoutHex: string = '#FFFFFF';

  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private ready: boolean = false;

  redraw(): void {
    if (this.ready) {
      this.drawFolder();
    }
  }

  private drawFolder(): void {
    const s: number = Math.max(12, this.sizeVp);
    this.ctx.clearRect(0, 0, s, s);
    this.ctx.save();
    const k: number = s / 24.0;
    this.ctx.scale(k, k);

    this.ctx.fillStyle = this.color;
    this.ctx.beginPath();
    this.ctx.moveTo(3.0, 6.5);
    this.ctx.quadraticCurveTo(3.0, 4.5, 5.0, 4.5);
    this.ctx.lineTo(9.4, 4.5);
    this.ctx.lineTo(11.4, 6.8);
    this.ctx.lineTo(19.0, 6.8);
    this.ctx.quadraticCurveTo(21.0, 6.8, 21.0, 8.8);
    this.ctx.lineTo(21.0, 17.5);
    this.ctx.quadraticCurveTo(21.0, 19.5, 19.0, 19.5);
    this.ctx.lineTo(5.0, 19.5);
    this.ctx.quadraticCurveTo(3.0, 19.5, 3.0, 17.5);
    this.ctx.closePath();
    this.ctx.fill();

    if (this.badge.length > 0) {
      this.ctx.fillStyle = this.cutoutHex;
      this.ctx.beginPath();
      this.ctx.arc(18.2, 17.2, 5.2, 0, Math.PI * 2);
      this.ctx.fill();

      this.ctx.strokeStyle = this.color;
      this.ctx.fillStyle = this.color;
      this.ctx.lineWidth = 1.5;
      this.ctx.lineCap = 'round';
      if (this.badge === 'lock') {
        drawRoundedRectPath(this.ctx, 15.8, 17.0, 4.8, 3.6, 0.9);
        this.ctx.fill();
        this.ctx.beginPath();
        this.ctx.arc(18.2, 17.0, 1.5, Math.PI, 0);
        this.ctx.stroke();
      } else {
        // git branch mini glyph
        this.ctx.beginPath();
        this.ctx.moveTo(16.6, 14.8);
        this.ctx.lineTo(16.6, 19.6);
        this.ctx.moveTo(19.8, 15.6);
        this.ctx.quadraticCurveTo(19.8, 17.5, 16.6, 17.8);
        this.ctx.stroke();
        this.ctx.beginPath();
        this.ctx.arc(16.6, 14.8, 1.0, 0, Math.PI * 2);
        this.ctx.arc(19.8, 15.6, 1.0, 0, Math.PI * 2);
        this.ctx.arc(16.6, 19.6, 1.0, 0, Math.PI * 2);
        this.ctx.fill();
      }
    }

    this.ctx.restore();
  }

  build() {
    Canvas(this.ctx)
      .width(this.sizeVp)
      .height(this.sizeVp)
      .onReady(() => {
        this.ready = true;
        this.drawFolder();
      })
  }
}

// --- SharedGitDeliveryGlyphView (Octicon Git PR / Merged / Pushed / Unpushed / Branch) ---

@Component
export struct SharedGitDeliveryGlyphView {
  @Prop @Watch('redraw') state: string = 'branch'; // 'merged' | 'pr_open' | 'pushed' | 'unpushed' | 'dirty' | 'branch'
  @Prop @Watch('redraw') sizeVp: number = 15;
  @Prop @Watch('redraw') color: string = '';
  @Prop @Watch('redraw') isDark: boolean = false;

  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private ready: boolean = false;

  redraw(): void {
    if (this.ready) {
      this.drawGit();
    }
  }

  private resolvedColor(): string {
    if (this.color.length > 0) return this.color;
    const p: HermeshPalette = this.isDark ? DARK_PALETTE : LIGHT_PALETTE;
    if (this.state === 'merged') return p.gitMerged;
    if (this.state === 'pr_open' || this.state === 'open' || this.state === 'pushed') return p.gitAdd;
    if (this.state === 'unpushed' || this.state === 'dirty' || this.state === 'ahead') return p.gitDirty;
    if (this.state === 'closed') return p.gitDel;
    return p.inkSecondary;
  }

  private drawGit(): void {
    const s: number = Math.max(11, this.sizeVp);
    this.ctx.clearRect(0, 0, s, s);
    this.ctx.save();
    const k: number = s / 16.0;
    this.ctx.scale(k, k);

    const col: string = this.resolvedColor();
    this.ctx.strokeStyle = col;
    this.ctx.fillStyle = col;
    this.ctx.lineWidth = 1.45;
    this.ctx.lineCap = 'round';
    this.ctx.lineJoin = 'round';

    if (this.state === 'merged') {
      this.ctx.beginPath();
      this.ctx.arc(4.2, 3.6, 1.7, 0, Math.PI * 2);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.arc(4.2, 12.4, 1.7, 0, Math.PI * 2);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.arc(11.8, 8.8, 1.7, 0, Math.PI * 2);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.moveTo(4.2, 5.3);
      this.ctx.lineTo(4.2, 10.7);
      this.ctx.moveTo(4.2, 5.3);
      this.ctx.quadraticCurveTo(4.5, 8.8, 10.1, 8.8);
      this.ctx.stroke();
    } else if (this.state === 'pr_open' || this.state === 'open') {
      this.ctx.beginPath();
      this.ctx.arc(4.2, 3.6, 1.7, 0, Math.PI * 2);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.arc(4.2, 12.4, 1.7, 0, Math.PI * 2);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.arc(11.8, 12.4, 1.7, 0, Math.PI * 2);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.moveTo(4.2, 5.3);
      this.ctx.lineTo(4.2, 10.7);
      this.ctx.moveTo(11.8, 10.7);
      this.ctx.lineTo(11.8, 5.6);
      this.ctx.quadraticCurveTo(11.8, 3.6, 9.8, 3.6);
      this.ctx.lineTo(7.8, 3.6);
      this.ctx.moveTo(9.3, 2.1);
      this.ctx.lineTo(7.6, 3.6);
      this.ctx.lineTo(9.3, 5.1);
      this.ctx.stroke();
    } else if (this.state === 'unpushed' || this.state === 'ahead' || this.state === 'dirty') {
      // Git commit node with upward push arrow
      this.ctx.beginPath();
      this.ctx.arc(8.0, 10.6, 2.2, 0, Math.PI * 2);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.moveTo(8.0, 8.4);
      this.ctx.lineTo(8.0, 2.6);
      this.ctx.moveTo(5.4, 5.1);
      this.ctx.lineTo(8.0, 2.5);
      this.ctx.lineTo(10.6, 5.1);
      this.ctx.stroke();
    } else {
      // Standard git branch Octicon
      this.ctx.beginPath();
      this.ctx.arc(4.5, 3.5, 1.7, 0, Math.PI * 2);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.arc(4.5, 12.5, 1.7, 0, Math.PI * 2);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.arc(11.5, 5.2, 1.7, 0, Math.PI * 2);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.moveTo(4.5, 5.2);
      this.ctx.lineTo(4.5, 10.8);
      this.ctx.moveTo(11.5, 6.9);
      this.ctx.quadraticCurveTo(11.5, 9.4, 4.5, 9.6);
      this.ctx.stroke();
    }

    this.ctx.restore();
  }

  build() {
    Canvas(this.ctx)
      .width(this.sizeVp)
      .height(this.sizeVp)
      .onReady(() => {
        this.ready = true;
        this.drawGit();
      })
  }
}

// --- SessionFileIconView: Extension-Aware 20x20 Vector File & Folder Icons (SessionFiles.swift:1020-1242) ---

@Component
export struct SessionFileIconView {
  @Prop @Watch('redraw') name: string = '';
  @Prop @Watch('redraw') isDir: boolean = false;
  @Prop @Watch('redraw') sizeVp: number = 18;
  @Prop @Watch('redraw') isDark: boolean = false;

  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private ready: boolean = false;

  redraw(): void {
    if (this.ready) {
      this.drawFileIcon();
    }
  }

  private lowerName(): string {
    const clean: string = this.name.trim().toLowerCase();
    const slashIdx: number = clean.lastIndexOf('/');
    return slashIdx >= 0 ? clean.slice(slashIdx + 1) : clean;
  }

  private ext(): string {
    const base: string = this.lowerName();
    const dotIdx: number = base.lastIndexOf('.');
    return dotIdx >= 0 ? base.slice(dotIdx + 1) : '';
  }

  private drawFileIcon(): void {
    const s: number = Math.max(12, this.sizeVp);
    this.ctx.clearRect(0, 0, s, s);
    this.ctx.save();
    const k: number = s / 20.0;
    this.ctx.scale(k, k);
    this.ctx.lineCap = 'round';
    this.ctx.lineJoin = 'round';

    const base: string = this.lowerName();
    const e: string = this.ext();

    if (this.isDir) {
      const isTestDir: boolean = base === 'test' || base === 'tests' || base === '__tests__' || base === 'spec';
      const col: string = isTestDir
        ? (this.isDark ? '#56C8D8' : '#0F8A9E')
        : (this.isDark ? '#6EA8FE' : '#356EE0');
      this.ctx.fillStyle = col;
      this.ctx.strokeStyle = col;
      this.ctx.lineWidth = 1.5;

      this.ctx.globalAlpha = this.isDark ? 0.22 : 0.14;
      this.ctx.beginPath();
      this.ctx.moveTo(2.4, 5.5);
      this.ctx.quadraticCurveTo(2.4, 4.0, 3.9, 4.0);
      this.ctx.lineTo(7.8, 4.0);
      this.ctx.lineTo(9.4, 5.8);
      this.ctx.lineTo(16.1, 5.8);
      this.ctx.quadraticCurveTo(17.6, 5.8, 17.6, 7.3);
      this.ctx.lineTo(17.6, 14.7);
      this.ctx.quadraticCurveTo(17.6, 16.2, 16.1, 16.2);
      this.ctx.lineTo(3.9, 16.2);
      this.ctx.quadraticCurveTo(2.4, 16.2, 2.4, 14.7);
      this.ctx.closePath();
      this.ctx.fill();

      this.ctx.globalAlpha = 1.0;
      this.ctx.stroke();
      this.ctx.restore();
      return;
    }

    const isImg: boolean = e === 'png' || e === 'jpg' || e === 'jpeg' || e === 'webp' || e === 'gif' || e === 'svg' || e === 'heic';
    const isCode: boolean = e === 'ts' || e === 'tsx' || e === 'ets' || e === 'js' || e === 'jsx' || e === 'mjs' || e === 'swift' || e === 'kt' || e === 'py' || e === 'go' || e === 'rs' || e === 'c' || e === 'cpp' || e === 'h' || e === 'java' || e === 'html' || e === 'css';
    const isConfig: boolean = e === 'json' || e === 'json5' || e === 'yaml' || e === 'yml' || e === 'toml' || e === 'xml';
    const isMd: boolean = e === 'md' || e === 'mdx';
    const isShell: boolean = e === 'sh' || e === 'zsh' || e === 'bash' || base === 'makefile' || base === 'dockerfile';
    const isPdf: boolean = e === 'pdf';
    const isOffice: boolean = e === 'docx' || e === 'doc' || e === 'pptx' || e === 'xlsx' || e === 'xls' || e === 'csv';

    let col: string = this.isDark ? '#98989F' : '#636366';
    if (isImg) col = this.isDark ? '#5EEAD4' : '#0D9488';
    else if (isCode) col = (e === 'swift' || e === 'rs' || e === 'html') ? (this.isDark ? '#FB923C' : '#D95D16') : (this.isDark ? '#78B8FF' : '#2E69C4');
    else if (isConfig) col = this.isDark ? '#C084FC' : '#7E3AF2';
    else if (isMd) col = this.isDark ? '#78B8FF' : '#2E69C4';
    else if (isShell) col = this.isDark ? '#4ADE80' : '#16794B';
    else if (isPdf) col = this.isDark ? '#F87171' : '#CF333D';
    else if (isOffice) col = e === 'xlsx' || e === 'xls' || e === 'csv' ? (this.isDark ? '#4ADE80' : '#16794B') : (this.isDark ? '#78B8FF' : '#2E69C4');

    this.ctx.strokeStyle = col;
    this.ctx.fillStyle = col;
    this.ctx.lineWidth = 1.45;

    if (isImg) {
      drawRoundedRectPath(this.ctx, 2.8, 3.2, 14.4, 13.6, 2.6);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.arc(7.0, 7.4, 1.3, 0, Math.PI * 2);
      this.ctx.fill();
      this.ctx.beginPath();
      this.ctx.moveTo(3.6, 14.6);
      this.ctx.lineTo(8.3, 10.2);
      this.ctx.lineTo(11.4, 13.0);
      this.ctx.lineTo(13.8, 10.8);
      this.ctx.lineTo(16.5, 14.6);
      this.ctx.stroke();
    } else if (isCode) {
      // Crisp < / > code brackets
      this.ctx.lineWidth = 1.6;
      this.ctx.beginPath();
      this.ctx.moveTo(6.6, 6.5);
      this.ctx.lineTo(3.2, 10.0);
      this.ctx.lineTo(6.6, 13.5);
      this.ctx.moveTo(13.4, 6.5);
      this.ctx.lineTo(16.8, 10.0);
      this.ctx.lineTo(13.4, 13.5);
      this.ctx.moveTo(11.2, 5.2);
      this.ctx.lineTo(8.8, 14.8);
      this.ctx.stroke();
    } else if (isConfig) {
      // Curly braces { }
      this.ctx.lineWidth = 1.55;
      this.ctx.beginPath();
      this.ctx.moveTo(7.4, 4.5);
      this.ctx.quadraticCurveTo(5.4, 4.5, 5.4, 6.5);
      this.ctx.lineTo(5.4, 8.6);
      this.ctx.quadraticCurveTo(5.4, 10.0, 3.8, 10.0);
      this.ctx.quadraticCurveTo(5.4, 10.0, 5.4, 11.4);
      this.ctx.lineTo(5.4, 13.5);
      this.ctx.quadraticCurveTo(5.4, 15.5, 7.4, 15.5);

      this.ctx.moveTo(12.6, 4.5);
      this.ctx.quadraticCurveTo(14.6, 4.5, 14.6, 6.5);
      this.ctx.lineTo(14.6, 8.6);
      this.ctx.quadraticCurveTo(14.6, 10.0, 16.2, 10.0);
      this.ctx.quadraticCurveTo(14.6, 10.0, 14.6, 11.4);
      this.ctx.lineTo(14.6, 13.5);
      this.ctx.quadraticCurveTo(14.6, 15.5, 12.6, 15.5);
      this.ctx.stroke();
    } else if (isShell) {
      drawRoundedRectPath(this.ctx, 2.6, 3.6, 14.8, 12.8, 2.5);
      this.ctx.stroke();
      this.ctx.beginPath();
      this.ctx.moveTo(5.8, 7.6);
      this.ctx.lineTo(8.4, 10.0);
      this.ctx.lineTo(5.8, 12.4);
      this.ctx.moveTo(10.2, 12.4);
      this.ctx.lineTo(13.8, 12.4);
      this.ctx.stroke();
    } else {
      // Dog-eared document outline
      this.ctx.beginPath();
      this.ctx.moveTo(4.2, 2.6);
      this.ctx.lineTo(11.8, 2.6);
      this.ctx.lineTo(15.8, 6.6);
      this.ctx.lineTo(15.8, 16.2);
      this.ctx.quadraticCurveTo(15.8, 17.4, 14.6, 17.4);
      this.ctx.lineTo(5.4, 17.4);
      this.ctx.quadraticCurveTo(4.2, 17.4, 4.2, 16.2);
      this.ctx.closePath();
      this.ctx.stroke();

      this.ctx.beginPath();
      this.ctx.moveTo(11.6, 2.8);
      this.ctx.lineTo(11.6, 6.8);
      this.ctx.lineTo(15.6, 6.8);
      this.ctx.stroke();

      if (isMd) {
        this.ctx.lineWidth = 1.25;
        this.ctx.beginPath();
        this.ctx.moveTo(6.8, 13.6);
        this.ctx.lineTo(6.8, 9.8);
        this.ctx.lineTo(8.6, 11.8);
        this.ctx.lineTo(10.4, 9.8);
        this.ctx.lineTo(10.4, 13.6);
        this.ctx.moveTo(13.0, 9.8);
        this.ctx.lineTo(13.0, 13.6);
        this.ctx.stroke();
      } else {
        this.ctx.lineWidth = 1.25;
        this.ctx.beginPath();
        this.ctx.moveTo(7.0, 10.2);
        this.ctx.lineTo(13.0, 10.2);
        this.ctx.moveTo(7.0, 13.2);
        this.ctx.lineTo(11.4, 13.2);
        this.ctx.stroke();
      }
    }

    this.ctx.restore();
  }

  build() {
    Canvas(this.ctx)
      .width(this.sizeVp)
      .height(this.sizeVp)
      .onReady(() => {
        this.ready = true;
        this.drawFileIcon();
      })
  }
}

// --- RunningWaveDotsView: Continuous 1.2s 120-degree Sine-Wave 3-Dot Indicator ---

@Component
export struct RunningWaveDotsView {
  @Prop @Watch('redraw') widthVp: number = 18;
  @Prop @Watch('redraw') heightVp: number = 12;
  @Prop @Watch('redraw') dotSizeVp: number = 3.8;
  @Prop @Watch('redraw') color: string = '#FF9500';

  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private ready: boolean = false;
  private timerId: number = -1;
  private phase: number = 0;

  aboutToAppear(): void {
    this.stopTimer();
    this.timerId = setInterval(() => {
      this.phase += 0.24;
      if (this.phase > Math.PI * 200) {
        this.phase = 0;
      }
      if (this.ready) {
        this.drawDots();
      }
    }, 45);
  }

  aboutToDisappear(): void {
    this.stopTimer();
  }

  private stopTimer(): void {
    if (this.timerId !== -1) {
      clearInterval(this.timerId);
      this.timerId = -1;
    }
  }

  redraw(): void {
    if (this.ready) {
      this.drawDots();
    }
  }

  private drawDots(): void {
    const w: number = Math.max(12, this.widthVp);
    const h: number = Math.max(8, this.heightVp);
    const r: number = Math.max(1.4, this.dotSizeVp / 2.0);
    this.ctx.clearRect(0, 0, w, h);
    this.ctx.save();
    this.ctx.fillStyle = this.color;

    const gap: number = (w - r * 2) / 2.0;
    const cyBase: number = h / 2.0;
    const amp: number = Math.min(2.4, (h - r * 2) * 0.45);
    for (let i = 0; i < 3; i++) {
      const ang: number = this.phase - (i * Math.PI * 2.0) / 3.0;
      const dy: number = Math.sin(ang) * amp;
      const alpha: number = 0.45 + 0.55 * (0.5 + 0.5 * Math.sin(ang));
      this.ctx.globalAlpha = alpha;
      this.ctx.beginPath();
      this.ctx.arc(r + i * gap, cyBase + dy, r, 0, Math.PI * 2);
      this.ctx.fill();
    }
    this.ctx.restore();
  }

  build() {
    Canvas(this.ctx)
      .width(this.widthVp)
      .height(this.heightVp)
      .onReady(() => {
        this.ready = true;
        this.drawDots();
      })
  }
}

// --- Unified Crisp Vector Icon Component: HermeshSymbol (80+ SF Symbol equivalents on 24x24 grid) ---

@Component
export struct HermeshSymbol {
  @Prop @Watch('redraw') name: string = '';
  @Prop @Watch('redraw') sizeVp: number = 18;
  @Prop @Watch('redraw') color: string = '#111113';
  @Prop @Watch('redraw') strokeWidth: number = 1.75;

  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private ready: boolean = false;

  redraw(): void {
    if (this.ready) {
      this.drawSymbol();
    }
  }

  private drawSymbol(): void {
    const s: number = Math.max(8, this.sizeVp);
    const ctx = this.ctx;
    ctx.clearRect(0, 0, s, s);
    ctx.save();
    const k: number = s / 24.0;
    ctx.scale(k, k);
    ctx.strokeStyle = this.color;
    ctx.fillStyle = this.color;
    ctx.lineWidth = this.strokeWidth * (24.0 / Math.max(15.0, Math.min(24.0, s)));
    ctx.lineCap = 'round';
    ctx.lineJoin = 'round';

    const n: string = this.name.trim().toLowerCase();

    if (n === 'sidebar.left' || n === 'sidebar.menu' || n === 'menu') {
      // Hermesh staggered 2.5-bar menu
      ctx.beginPath();
      ctx.moveTo(4.0, 6.8); ctx.lineTo(20.0, 6.8);
      ctx.moveTo(4.0, 12.0); ctx.lineTo(15.5, 12.0);
      ctx.moveTo(4.0, 17.2); ctx.lineTo(18.0, 17.2);
      ctx.stroke();
    } else if (n === 'chevron.left') {
      ctx.beginPath();
      ctx.moveTo(14.8, 5.5); ctx.lineTo(8.3, 12.0); ctx.lineTo(14.8, 18.5);
      ctx.stroke();
    } else if (n === 'chevron.right') {
      ctx.beginPath();
      ctx.moveTo(9.2, 5.5); ctx.lineTo(15.7, 12.0); ctx.lineTo(9.2, 18.5);
      ctx.stroke();
    } else if (n === 'chevron.up') {
      ctx.beginPath();
      ctx.moveTo(5.5, 14.8); ctx.lineTo(12.0, 8.3); ctx.lineTo(18.5, 14.8);
      ctx.stroke();
    } else if (n === 'chevron.down') {
      ctx.beginPath();
      ctx.moveTo(5.5, 9.2); ctx.lineTo(12.0, 15.7); ctx.lineTo(18.5, 9.2);
      ctx.stroke();
    } else if (n === 'arrow.up') {
      ctx.beginPath();
      ctx.moveTo(12.0, 19.0); ctx.lineTo(12.0, 5.2);
      ctx.moveTo(6.2, 10.8); ctx.lineTo(12.0, 5.0); ctx.lineTo(17.8, 10.8);
      ctx.stroke();
    } else if (n === 'arrow.down') {
      ctx.beginPath();
      ctx.moveTo(12.0, 5.0); ctx.lineTo(12.0, 18.8);
      ctx.moveTo(6.2, 13.2); ctx.lineTo(12.0, 19.0); ctx.lineTo(17.8, 13.2);
      ctx.stroke();
    } else if (n === 'arrow.left') {
      ctx.beginPath();
      ctx.moveTo(19.0, 12.0); ctx.lineTo(5.2, 12.0);
      ctx.moveTo(10.8, 6.2); ctx.lineTo(5.0, 12.0); ctx.lineTo(10.8, 17.8);
      ctx.stroke();
    } else if (n === 'arrow.right') {
      ctx.beginPath();
      ctx.moveTo(5.0, 12.0); ctx.lineTo(18.8, 12.0);
      ctx.moveTo(13.2, 6.2); ctx.lineTo(19.0, 12.0); ctx.lineTo(13.2, 17.8);
      ctx.stroke();
    } else if (n === 'arrow.up.right') {
      ctx.beginPath();
      ctx.moveTo(7.0, 17.0); ctx.lineTo(17.0, 7.0);
      ctx.moveTo(8.8, 7.0); ctx.lineTo(17.0, 7.0); ctx.lineTo(17.0, 15.2);
      ctx.stroke();
    } else if (n === 'arrow.up.right.square') {
      drawRoundedRectPath(ctx, 3.8, 3.8, 16.4, 16.4, 3.8);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(8.8, 15.2); ctx.lineTo(15.2, 8.8);
      ctx.moveTo(10.2, 8.8); ctx.lineTo(15.2, 8.8); ctx.lineTo(15.2, 13.8);
      ctx.stroke();
    } else if (n === 'arrow.up.arrow.down') {
      ctx.beginPath();
      ctx.moveTo(8.0, 18.5); ctx.lineTo(8.0, 5.5);
      ctx.moveTo(4.8, 8.8); ctx.lineTo(8.0, 5.5); ctx.lineTo(11.2, 8.8);
      ctx.moveTo(16.0, 5.5); ctx.lineTo(16.0, 18.5);
      ctx.moveTo(12.8, 15.2); ctx.lineTo(16.0, 18.5); ctx.lineTo(19.2, 15.2);
      ctx.stroke();
    } else if (n === 'arrow.left.arrow.right') {
      ctx.beginPath();
      ctx.moveTo(18.5, 8.0); ctx.lineTo(5.5, 8.0);
      ctx.moveTo(8.8, 4.8); ctx.lineTo(5.5, 8.0); ctx.lineTo(8.8, 11.2);
      ctx.moveTo(5.5, 16.0); ctx.lineTo(18.5, 16.0);
      ctx.moveTo(15.2, 12.8); ctx.lineTo(18.5, 16.0); ctx.lineTo(15.2, 19.2);
      ctx.stroke();
    } else if (n === 'arrow.clockwise' || n === 'refresh') {
      ctx.beginPath();
      ctx.arc(12.0, 12.5, 6.8, -Math.PI * 0.72, Math.PI * 0.85);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(15.0, 3.8); ctx.lineTo(18.2, 6.8); ctx.lineTo(14.2, 8.2);
      ctx.stroke();
    } else if (n === 'arrow.uturn.backward' || n === 'undo') {
      ctx.beginPath();
      ctx.moveTo(5.0, 9.0); ctx.lineTo(14.5, 9.0);
      ctx.arc(14.5, 13.5, 4.5, -Math.PI / 2, Math.PI / 2);
      ctx.lineTo(8.5, 18.0);
      ctx.moveTo(8.8, 5.5); ctx.lineTo(5.0, 9.0); ctx.lineTo(8.8, 12.5);
      ctx.stroke();
    } else if (n === 'arrowshape.turn.up.left' || n === 'reply') {
      ctx.beginPath();
      ctx.moveTo(4.5, 10.2); ctx.lineTo(10.2, 5.2);
      ctx.moveTo(4.5, 10.2); ctx.lineTo(10.2, 15.2);
      ctx.moveTo(4.8, 10.2); ctx.lineTo(13.8, 10.2);
      ctx.quadraticCurveTo(19.2, 10.2, 19.2, 17.8);
      ctx.stroke();
    } else if (n === 'plus') {
      ctx.beginPath();
      ctx.moveTo(12.0, 5.2); ctx.lineTo(12.0, 18.8);
      ctx.moveTo(5.2, 12.0); ctx.lineTo(18.8, 12.0);
      ctx.stroke();
    } else if (n === 'minus') {
      ctx.beginPath();
      ctx.moveTo(5.5, 12.0); ctx.lineTo(18.5, 12.0);
      ctx.stroke();
    } else if (n === 'plusminus') {
      ctx.beginPath();
      ctx.moveTo(12.0, 4.8); ctx.lineTo(12.0, 13.2);
      ctx.moveTo(7.8, 9.0); ctx.lineTo(16.2, 9.0);
      ctx.moveTo(7.8, 18.0); ctx.lineTo(16.2, 18.0);
      ctx.stroke();
    } else if (n === 'xmark' || n === 'close') {
      ctx.beginPath();
      ctx.moveTo(6.5, 6.5); ctx.lineTo(17.5, 17.5);
      ctx.moveTo(17.5, 6.5); ctx.lineTo(6.5, 17.5);
      ctx.stroke();
    } else if (n === 'xmark.circle.fill') {
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 9.2, 0, Math.PI * 2);
      ctx.fill();
      ctx.globalCompositeOperation = 'destination-out';
      ctx.lineWidth = 2.0;
      ctx.beginPath();
      ctx.moveTo(8.8, 8.8); ctx.lineTo(15.2, 15.2);
      ctx.moveTo(15.2, 8.8); ctx.lineTo(8.8, 15.2);
      ctx.stroke();
      ctx.globalCompositeOperation = 'source-over';
    } else if (n === 'checkmark') {
      ctx.beginPath();
      ctx.moveTo(5.2, 12.6); ctx.lineTo(9.8, 17.2); ctx.lineTo(18.8, 7.2);
      ctx.stroke();
    } else if (n === 'checkmark.circle') {
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 8.8, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(8.3, 12.2); ctx.lineTo(10.9, 14.8); ctx.lineTo(15.8, 9.5);
      ctx.stroke();
    } else if (n === 'checkmark.circle.fill') {
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 9.2, 0, Math.PI * 2);
      ctx.fill();
      ctx.globalCompositeOperation = 'destination-out';
      ctx.lineWidth = 2.1;
      ctx.beginPath();
      ctx.moveTo(8.1, 12.3); ctx.lineTo(10.9, 15.1); ctx.lineTo(16.1, 9.3);
      ctx.stroke();
      ctx.globalCompositeOperation = 'source-over';
    } else if (n === 'checkmark.square') {
      drawRoundedRectPath(ctx, 4.0, 4.0, 16.0, 16.0, 4.0);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(8.0, 12.2); ctx.lineTo(10.8, 15.0); ctx.lineTo(16.2, 9.2);
      ctx.stroke();
    } else if (n === 'square') {
      drawRoundedRectPath(ctx, 4.0, 4.0, 16.0, 16.0, 4.0);
      ctx.stroke();
    } else if (n === 'ellipsis' || n === 'more') {
      ctx.beginPath();
      ctx.arc(6.0, 12.0, 1.75, 0, Math.PI * 2);
      ctx.arc(12.0, 12.0, 1.75, 0, Math.PI * 2);
      ctx.arc(18.0, 12.0, 1.75, 0, Math.PI * 2);
      ctx.fill();
    } else if (n === 'magnifyingglass' || n === 'search') {
      ctx.beginPath();
      ctx.arc(10.6, 10.6, 6.2, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(15.2, 15.2); ctx.lineTo(19.8, 19.8);
      ctx.stroke();
    } else if (n === 'line.3.horizontal.decrease' || n === 'filter') {
      ctx.beginPath();
      ctx.moveTo(4.0, 7.0); ctx.lineTo(20.0, 7.0);
      ctx.moveTo(7.0, 12.0); ctx.lineTo(17.0, 12.0);
      ctx.moveTo(10.0, 17.0); ctx.lineTo(14.0, 17.0);
      ctx.stroke();
    } else if (n === 'delete.left' || n === 'backspace') {
      ctx.beginPath();
      ctx.moveTo(8.6, 6.2); ctx.lineTo(19.5, 6.2);
      ctx.quadraticCurveTo(20.8, 6.2, 20.8, 7.5);
      ctx.lineTo(20.8, 16.5);
      ctx.quadraticCurveTo(20.8, 17.8, 19.5, 17.8);
      ctx.lineTo(8.6, 17.8);
      ctx.lineTo(3.5, 12.0);
      ctx.closePath();
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(11.5, 9.6); ctx.lineTo(16.3, 14.4);
      ctx.moveTo(16.3, 9.6); ctx.lineTo(11.5, 14.4);
      ctx.stroke();
    } else if (n === 'return') {
      ctx.beginPath();
      ctx.moveTo(19.0, 7.0); ctx.lineTo(19.0, 13.5);
      ctx.quadraticCurveTo(19.0, 15.5, 17.0, 15.5);
      ctx.lineTo(5.5, 15.5);
      ctx.moveTo(9.2, 11.8); ctx.lineTo(5.2, 15.5); ctx.lineTo(9.2, 19.2);
      ctx.stroke();
    } else if (n === 'gauge') {
      ctx.beginPath();
      ctx.arc(12.0, 13.4, 8.2, Math.PI * 0.85, Math.PI * 2.15);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(12.0, 13.4); ctx.lineTo(16.6, 8.6);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 13.4, 1.6, 0, Math.PI * 2);
      ctx.fill();
    } else if (n === 'chart.bar') {
      drawRoundedRectPath(ctx, 4.2, 12.5, 3.6, 7.2, 1.2);
      ctx.stroke();
      drawRoundedRectPath(ctx, 10.2, 8.2, 3.6, 11.5, 1.2);
      ctx.stroke();
      drawRoundedRectPath(ctx, 16.2, 4.8, 3.6, 14.9, 1.2);
      ctx.stroke();
    } else if (n === 'gearshape' || n === 'gear' || n === 'settings') {
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 3.2, 0, Math.PI * 2);
      ctx.stroke();
      for (let i = 0; i < 8; i++) {
        const a: number = (i * Math.PI) / 4.0;
        ctx.beginPath();
        ctx.moveTo(12.0 + Math.cos(a) * 6.2, 12.0 + Math.sin(a) * 6.2);
        ctx.lineTo(12.0 + Math.cos(a) * 8.8, 12.0 + Math.sin(a) * 8.8);
        ctx.stroke();
      }
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 6.4, 0, Math.PI * 2);
      ctx.stroke();
    } else if (n === 'bell' || n === 'bell.slash') {
      ctx.beginPath();
      ctx.moveTo(6.2, 16.2);
      ctx.lineTo(17.8, 16.2);
      ctx.quadraticCurveTo(16.4, 14.5, 16.4, 10.4);
      ctx.arc(12.0, 10.0, 4.4, 0, Math.PI, true);
      ctx.quadraticCurveTo(7.6, 14.5, 6.2, 16.2);
      ctx.closePath();
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 18.2, 1.8, 0.1, Math.PI - 0.1);
      ctx.stroke();
      if (n === 'bell.slash') {
        ctx.beginPath();
        ctx.moveTo(4.5, 4.5); ctx.lineTo(19.5, 19.5);
        ctx.stroke();
      }
    } else if (n === 'circle.lefthalf.filled' || n === 'appearance') {
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 8.5, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 8.5, Math.PI * 0.5, Math.PI * 1.5);
      ctx.closePath();
      ctx.fill();
    } else if (n === 'laptopcomputer') {
      drawRoundedRectPath(ctx, 4.8, 5.5, 14.4, 10.2, 1.8);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(2.6, 18.2); ctx.lineTo(21.4, 18.2);
      ctx.stroke();
    } else if (n === 'laptopcomputer.and.iphone') {
      drawRoundedRectPath(ctx, 3.2, 6.0, 12.8, 9.2, 1.6);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(1.8, 17.5); ctx.lineTo(14.5, 17.5);
      ctx.stroke();
      drawRoundedRectPath(ctx, 15.8, 9.2, 5.4, 9.6, 1.4);
      ctx.stroke();
    } else if (n === 'desktopcomputer' || n === 'display') {
      drawRoundedRectPath(ctx, 3.6, 4.6, 16.8, 11.6, 2.0);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(12.0, 16.2); ctx.lineTo(12.0, 19.6);
      ctx.moveTo(8.2, 19.6); ctx.lineTo(15.8, 19.6);
      ctx.stroke();
    } else if (n === 'iphone') {
      drawRoundedRectPath(ctx, 6.8, 3.2, 10.4, 17.6, 2.4);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(10.5, 18.0); ctx.lineTo(13.5, 18.0);
      ctx.stroke();
    } else if (n === 'server.rack' || n === 'server') {
      drawRoundedRectPath(ctx, 4.0, 5.0, 16.0, 5.8, 1.8);
      ctx.stroke();
      drawRoundedRectPath(ctx, 4.0, 13.2, 16.0, 5.8, 1.8);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(7.4, 7.9, 1.0, 0, Math.PI * 2);
      ctx.arc(7.4, 16.1, 1.0, 0, Math.PI * 2);
      ctx.fill();
      ctx.beginPath();
      ctx.moveTo(13.5, 7.9); ctx.lineTo(16.8, 7.9);
      ctx.moveTo(13.5, 16.1); ctx.lineTo(16.8, 16.1);
      ctx.stroke();
    } else if (n === 'externaldrive') {
      drawRoundedRectPath(ctx, 3.5, 7.5, 17.0, 9.0, 2.4);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(3.8, 13.2); ctx.lineTo(20.2, 13.2);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(16.8, 15.0, 0.9, 0, Math.PI * 2);
      ctx.fill();
    } else if (n === 'key' || n === 'key.fill') {
      ctx.beginPath();
      ctx.arc(8.4, 12.0, 4.0, 0, Math.PI * 2);
      if (n === 'key.fill') ctx.fill();
      else ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(12.4, 12.0); ctx.lineTo(20.2, 12.0);
      ctx.moveTo(17.2, 12.0); ctx.lineTo(17.2, 15.0);
      ctx.moveTo(19.8, 12.0); ctx.lineTo(19.8, 14.4);
      ctx.stroke();
    } else if (n === 'lock' || n === 'lock.fill') {
      drawRoundedRectPath(ctx, 5.5, 10.6, 13.0, 9.6, 2.4);
      if (n === 'lock.fill') ctx.fill();
      else ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 8.2, 3.6, Math.PI, 0);
      ctx.lineTo(15.6, 10.6);
      ctx.moveTo(8.4, 8.2); ctx.lineTo(8.4, 10.6);
      ctx.stroke();
    } else if (n === 'person' || n === 'person.fill') {
      ctx.beginPath();
      ctx.arc(12.0, 8.2, 3.6, 0, Math.PI * 2);
      if (n === 'person.fill') ctx.fill();
      else ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 20.2, 6.8, Math.PI * 1.12, Math.PI * 1.88);
      if (n === 'person.fill') {
        ctx.closePath();
        ctx.fill();
      } else {
        ctx.stroke();
      }
    } else if (n === 'person.crop.circle') {
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 9.0, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 9.6, 2.8, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 19.2, 5.4, Math.PI * 1.16, Math.PI * 1.84);
      ctx.stroke();
    } else if (n === 'person.2' || n === 'person.2.fill') {
      ctx.beginPath();
      ctx.arc(9.2, 8.6, 3.0, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(9.2, 19.4, 5.6, Math.PI * 1.12, Math.PI * 1.88);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(15.8, 9.4, 2.5, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(16.2, 19.4, 4.4, Math.PI * 1.2, Math.PI * 1.88);
      ctx.stroke();
    } else if (n === 'person.badge.plus') {
      ctx.beginPath();
      ctx.arc(9.6, 8.2, 3.3, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(9.6, 19.8, 6.0, Math.PI * 1.12, Math.PI * 1.86);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(18.0, 10.5); ctx.lineTo(18.0, 16.5);
      ctx.moveTo(15.0, 13.5); ctx.lineTo(21.0, 13.5);
      ctx.stroke();
    } else if (n === 'shield' || n === 'checkmark.shield' || n === 'shield.check.fill') {
      ctx.beginPath();
      ctx.moveTo(12.0, 3.2);
      ctx.lineTo(19.2, 6.0);
      ctx.lineTo(19.2, 11.5);
      ctx.quadraticCurveTo(19.2, 17.6, 12.0, 21.0);
      ctx.quadraticCurveTo(4.8, 17.6, 4.8, 11.5);
      ctx.lineTo(4.8, 6.0);
      ctx.closePath();
      ctx.stroke();
      if (n !== 'shield') {
        ctx.beginPath();
        ctx.moveTo(8.8, 12.0); ctx.lineTo(11.1, 14.3); ctx.lineTo(15.4, 9.6);
        ctx.stroke();
      }
    } else if (n === 'faceid' || n === 'biometric') {
      ctx.beginPath();
      ctx.moveTo(4.2, 8.2); ctx.lineTo(4.2, 5.8); ctx.quadraticCurveTo(4.2, 4.2, 5.8, 4.2); ctx.lineTo(8.2, 4.2);
      ctx.moveTo(15.8, 4.2); ctx.lineTo(18.2, 4.2); ctx.quadraticCurveTo(19.8, 4.2, 19.8, 5.8); ctx.lineTo(19.8, 8.2);
      ctx.moveTo(19.8, 15.8); ctx.lineTo(19.8, 18.2); ctx.quadraticCurveTo(19.8, 19.8, 18.2, 19.8); ctx.lineTo(15.8, 19.8);
      ctx.moveTo(8.2, 19.8); ctx.lineTo(5.8, 19.8); ctx.quadraticCurveTo(4.2, 19.8, 4.2, 18.2); ctx.lineTo(4.2, 15.8);
      ctx.moveTo(9.0, 9.2); ctx.lineTo(9.0, 11.0);
      ctx.moveTo(15.0, 9.2); ctx.lineTo(15.0, 11.0);
      ctx.moveTo(12.0, 9.4); ctx.lineTo(12.0, 13.0); ctx.lineTo(11.0, 13.0);
      ctx.moveTo(9.0, 15.4); ctx.quadraticCurveTo(12.0, 17.6, 15.0, 15.4);
      ctx.stroke();
    } else if (n === 'qrcode' || n === 'qrcode.viewfinder') {
      ctx.beginPath();
      ctx.moveTo(3.8, 8.0); ctx.lineTo(3.8, 5.4); ctx.quadraticCurveTo(3.8, 3.8, 5.4, 3.8); ctx.lineTo(8.0, 3.8);
      ctx.moveTo(16.0, 3.8); ctx.lineTo(18.6, 3.8); ctx.quadraticCurveTo(20.2, 3.8, 20.2, 5.4); ctx.lineTo(20.2, 8.0);
      ctx.moveTo(20.2, 16.0); ctx.lineTo(20.2, 18.6); ctx.quadraticCurveTo(20.2, 20.2, 18.6, 20.2); ctx.lineTo(16.0, 20.2);
      ctx.moveTo(8.0, 20.2); ctx.lineTo(5.4, 20.2); ctx.quadraticCurveTo(3.8, 20.2, 3.8, 18.6); ctx.lineTo(3.8, 16.0);
      ctx.stroke();
      drawRoundedRectPath(ctx, 7.2, 7.2, 3.8, 3.8, 0.8);
      ctx.stroke();
      drawRoundedRectPath(ctx, 13.0, 7.2, 3.8, 3.8, 0.8);
      ctx.stroke();
      drawRoundedRectPath(ctx, 7.2, 13.0, 3.8, 3.8, 0.8);
      ctx.stroke();
      ctx.fillRect(13.2, 13.2, 3.4, 3.4);
    } else if (n === 'number' || n === 'hash') {
      ctx.beginPath();
      ctx.moveTo(9.5, 4.5); ctx.lineTo(7.5, 19.5);
      ctx.moveTo(16.5, 4.5); ctx.lineTo(14.5, 19.5);
      ctx.moveTo(4.8, 9.5); ctx.lineTo(19.5, 9.5);
      ctx.moveTo(4.5, 14.5); ctx.lineTo(19.2, 14.5);
      ctx.stroke();
    } else if (n === 'link') {
      ctx.beginPath();
      ctx.moveTo(10.0, 14.0); ctx.lineTo(14.0, 10.0);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(8.2, 15.8, 3.6, Math.PI * 0.25, Math.PI * 1.25);
      ctx.lineTo(10.2, 11.2);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(15.8, 8.2, 3.6, -Math.PI * 0.75, Math.PI * 0.25);
      ctx.lineTo(13.8, 12.8);
      ctx.stroke();
    } else if (n === 'wifi' || n === 'wifi.slash' || n === 'wifi.exclamationmark') {
      ctx.beginPath();
      ctx.arc(12.0, 17.6, 10.5, -Math.PI * 0.76, -Math.PI * 0.24);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 17.6, 6.6, -Math.PI * 0.75, -Math.PI * 0.25);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 17.4, 1.5, 0, Math.PI * 2);
      ctx.fill();
      if (n === 'wifi.slash') {
        ctx.beginPath();
        ctx.moveTo(4.5, 4.5); ctx.lineTo(19.5, 19.5);
        ctx.stroke();
      }
    } else if (n === 'icloud.slash' || n === 'cloud.fill' || n === 'cloud') {
      ctx.beginPath();
      ctx.moveTo(6.8, 17.8);
      ctx.lineTo(17.4, 17.8);
      ctx.arc(17.4, 14.2, 3.6, Math.PI * 0.5, -Math.PI * 0.45, true);
      ctx.arc(12.4, 10.4, 4.8, -Math.PI * 0.1, Math.PI * 1.05, true);
      ctx.arc(6.8, 14.4, 3.4, -Math.PI * 0.5, Math.PI * 0.5, true);
      ctx.closePath();
      if (n === 'cloud.fill') ctx.fill();
      else ctx.stroke();
      if (n === 'icloud.slash') {
        ctx.beginPath();
        ctx.moveTo(4.5, 4.5); ctx.lineTo(19.5, 19.5);
        ctx.stroke();
      }
    } else if (n === 'globe' || n === 'safari') {
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 8.6, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.ellipse(12.0, 12.0, 4.0, 8.6, 0, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(3.6, 12.0); ctx.lineTo(20.4, 12.0);
      ctx.stroke();
    } else if (n === 'bolt' || n === 'bolt.fill' || n === 'bolt.circle.fill') {
      ctx.beginPath();
      ctx.moveTo(13.2, 3.2);
      ctx.lineTo(6.2, 13.2);
      ctx.lineTo(11.6, 13.2);
      ctx.lineTo(10.8, 20.8);
      ctx.lineTo(17.8, 10.8);
      ctx.lineTo(12.4, 10.8);
      ctx.closePath();
      if (n === 'bolt') ctx.stroke();
      else ctx.fill();
    } else if (n === 'folder' || n === 'folder.fill') {
      ctx.beginPath();
      ctx.moveTo(3.4, 6.8);
      ctx.quadraticCurveTo(3.4, 5.0, 5.2, 5.0);
      ctx.lineTo(9.4, 5.0);
      ctx.lineTo(11.2, 7.0);
      ctx.lineTo(18.8, 7.0);
      ctx.quadraticCurveTo(20.6, 7.0, 20.6, 8.8);
      ctx.lineTo(20.6, 17.2);
      ctx.quadraticCurveTo(20.6, 19.0, 18.8, 19.0);
      ctx.lineTo(5.2, 19.0);
      ctx.quadraticCurveTo(3.4, 19.0, 3.4, 17.2);
      ctx.closePath();
      if (n === 'folder.fill') ctx.fill();
      else ctx.stroke();
    } else if (n === 'tray' || n === 'tray.and.arrow.up') {
      drawRoundedRectPath(ctx, 3.6, 6.0, 16.8, 13.0, 2.6);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(3.8, 14.0); ctx.lineTo(8.6, 14.0);
      ctx.quadraticCurveTo(9.4, 16.4, 12.0, 16.4);
      ctx.quadraticCurveTo(14.6, 16.4, 15.4, 14.0);
      ctx.lineTo(20.2, 14.0);
      ctx.stroke();
      if (n === 'tray.and.arrow.up') {
        ctx.beginPath();
        ctx.moveTo(12.0, 12.2); ctx.lineTo(12.0, 4.2);
        ctx.moveTo(9.2, 6.8); ctx.lineTo(12.0, 4.0); ctx.lineTo(14.8, 6.8);
        ctx.stroke();
      }
    } else if (n === 'archivebox') {
      drawRoundedRectPath(ctx, 3.4, 4.8, 17.2, 3.8, 1.2);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(4.8, 8.6); ctx.lineTo(4.8, 17.6);
      ctx.quadraticCurveTo(4.8, 19.2, 6.4, 19.2);
      ctx.lineTo(17.6, 19.2);
      ctx.quadraticCurveTo(19.2, 19.2, 19.2, 17.6);
      ctx.lineTo(19.2, 8.6);
      ctx.moveTo(9.6, 12.6); ctx.lineTo(14.4, 12.6);
      ctx.stroke();
    } else if (n === 'square.stack.3d.up' || n === 'layers') {
      ctx.beginPath();
      ctx.moveTo(12.0, 4.0); ctx.lineTo(20.0, 8.2); ctx.lineTo(12.0, 12.4); ctx.lineTo(4.0, 8.2); ctx.closePath();
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(4.2, 12.4); ctx.lineTo(12.0, 16.4); ctx.lineTo(19.8, 12.4);
      ctx.moveTo(4.2, 16.2); ctx.lineTo(12.0, 20.2); ctx.lineTo(19.8, 16.2);
      ctx.stroke();
    } else if (n === 'doc' || n === 'doc.text') {
      ctx.beginPath();
      ctx.moveTo(5.6, 3.4);
      ctx.lineTo(13.8, 3.4);
      ctx.lineTo(18.4, 8.0);
      ctx.lineTo(18.4, 19.0);
      ctx.quadraticCurveTo(18.4, 20.6, 16.8, 20.6);
      ctx.lineTo(7.2, 20.6);
      ctx.quadraticCurveTo(5.6, 20.6, 5.6, 19.0);
      ctx.closePath();
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(13.6, 3.6); ctx.lineTo(13.6, 8.2); ctx.lineTo(18.2, 8.2);
      if (n === 'doc.text') {
        ctx.moveTo(8.6, 12.4); ctx.lineTo(15.4, 12.4);
        ctx.moveTo(8.6, 16.0); ctx.lineTo(13.6, 16.0);
      }
      ctx.stroke();
    } else if (n === 'doc.on.doc' || n === 'copy') {
      drawRoundedRectPath(ctx, 8.2, 6.8, 10.6, 13.2, 2.2);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(5.8, 16.4);
      ctx.lineTo(5.2, 16.4);
      ctx.quadraticCurveTo(4.0, 16.4, 4.0, 15.0);
      ctx.lineTo(4.0, 5.2);
      ctx.quadraticCurveTo(4.0, 3.8, 5.4, 3.8);
      ctx.lineTo(13.4, 3.8);
      ctx.quadraticCurveTo(14.8, 3.8, 14.8, 5.0);
      ctx.stroke();
    } else if (n === 'photo' || n === 'image') {
      drawRoundedRectPath(ctx, 3.6, 4.6, 16.8, 14.8, 2.6);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(8.4, 9.2, 1.5, 0, Math.PI * 2);
      ctx.fill();
      ctx.beginPath();
      ctx.moveTo(4.4, 17.2);
      ctx.lineTo(9.8, 12.2);
      ctx.lineTo(13.4, 15.4);
      ctx.lineTo(16.2, 13.0);
      ctx.lineTo(19.6, 17.2);
      ctx.stroke();
    } else if (n === 'paperclip') {
      ctx.beginPath();
      ctx.moveTo(15.8, 7.6);
      ctx.lineTo(8.8, 14.6);
      ctx.arc(10.2, 16.0, 2.0, Math.PI * 1.25, Math.PI * 0.25, true);
      ctx.lineTo(18.6, 9.0);
      ctx.arc(16.0, 6.4, 3.7, Math.PI * 0.25, Math.PI * 1.25, true);
      ctx.lineTo(6.4, 13.4);
      ctx.arc(9.8, 16.8, 4.8, Math.PI * 1.25, Math.PI * 0.25, true);
      ctx.stroke();
    } else if (n === 'square.and.arrow.up' || n === 'share') {
      ctx.beginPath();
      ctx.moveTo(12.0, 14.6); ctx.lineTo(12.0, 3.8);
      ctx.moveTo(8.4, 7.2); ctx.lineTo(12.0, 3.6); ctx.lineTo(15.6, 7.2);
      ctx.moveTo(7.4, 10.2); ctx.lineTo(5.8, 10.2);
      ctx.quadraticCurveTo(4.4, 10.2, 4.4, 11.8);
      ctx.lineTo(4.4, 18.6);
      ctx.quadraticCurveTo(4.4, 20.2, 6.0, 20.2);
      ctx.lineTo(18.0, 20.2);
      ctx.quadraticCurveTo(19.6, 20.2, 19.6, 18.6);
      ctx.lineTo(19.6, 11.8);
      ctx.quadraticCurveTo(19.6, 10.2, 18.2, 10.2);
      ctx.lineTo(16.6, 10.2);
      ctx.stroke();
    } else if (n === 'square.and.pencil' || n === 'compose') {
      ctx.beginPath();
      ctx.moveTo(12.2, 5.2); ctx.lineTo(6.2, 5.2);
      ctx.quadraticCurveTo(4.4, 5.2, 4.4, 7.0);
      ctx.lineTo(4.4, 17.8);
      ctx.quadraticCurveTo(4.4, 19.6, 6.2, 19.6);
      ctx.lineTo(17.0, 19.6);
      ctx.quadraticCurveTo(18.8, 19.6, 18.8, 17.8);
      ctx.lineTo(18.8, 11.8);
      ctx.moveTo(16.8, 4.2); ctx.lineTo(19.8, 7.2);
      ctx.lineTo(11.6, 15.4); ctx.lineTo(8.4, 15.6); ctx.lineTo(8.6, 12.4);
      ctx.closePath();
      ctx.stroke();
    } else if (n === 'pencil' || n === 'highlighter') {
      ctx.beginPath();
      ctx.moveTo(16.2, 4.4);
      ctx.lineTo(19.6, 7.8);
      ctx.lineTo(8.8, 18.6);
      ctx.lineTo(4.6, 19.4);
      ctx.lineTo(5.4, 15.2);
      ctx.closePath();
      ctx.stroke();
    } else if (n === 'brain') {
      ctx.beginPath();
      ctx.moveTo(12.0, 5.2); ctx.lineTo(12.0, 19.0);
      ctx.moveTo(12.0, 6.0);
      ctx.quadraticCurveTo(7.4, 4.6, 6.4, 8.6);
      ctx.quadraticCurveTo(4.2, 10.6, 5.6, 14.0);
      ctx.quadraticCurveTo(5.4, 18.4, 9.6, 18.8);
      ctx.quadraticCurveTo(11.4, 19.0, 12.0, 17.8);
      ctx.moveTo(12.0, 6.0);
      ctx.quadraticCurveTo(16.6, 4.6, 17.6, 8.6);
      ctx.quadraticCurveTo(19.8, 10.6, 18.4, 14.0);
      ctx.quadraticCurveTo(18.6, 18.4, 14.4, 18.8);
      ctx.quadraticCurveTo(12.6, 19.0, 12.0, 17.8);
      ctx.stroke();
    } else if (n === 'book') {
      ctx.beginPath();
      ctx.moveTo(12.0, 6.6);
      ctx.quadraticCurveTo(8.2, 5.2, 3.8, 6.0);
      ctx.lineTo(3.8, 18.2);
      ctx.quadraticCurveTo(8.2, 17.4, 12.0, 18.8);
      ctx.quadraticCurveTo(15.8, 17.4, 20.2, 18.2);
      ctx.lineTo(20.2, 6.0);
      ctx.quadraticCurveTo(15.8, 5.2, 12.0, 6.6);
      ctx.moveTo(12.0, 6.6); ctx.lineTo(12.0, 18.8);
      ctx.stroke();
    } else if (n === 'bookmark') {
      ctx.beginPath();
      ctx.moveTo(6.4, 4.2);
      ctx.lineTo(17.6, 4.2);
      ctx.lineTo(17.6, 20.0);
      ctx.lineTo(12.0, 15.8);
      ctx.lineTo(6.4, 20.0);
      ctx.closePath();
      ctx.stroke();
    } else if (n === 'macwindow' || n === 'browser') {
      drawRoundedRectPath(ctx, 3.4, 4.8, 17.2, 14.4, 2.6);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(3.6, 9.2); ctx.lineTo(20.4, 9.2);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(6.4, 7.0, 0.8, 0, Math.PI * 2);
      ctx.arc(9.0, 7.0, 0.8, 0, Math.PI * 2);
      ctx.fill();
    } else if (n === 'checklist') {
      ctx.beginPath();
      ctx.moveTo(4.2, 8.2); ctx.lineTo(6.0, 10.0); ctx.lineTo(9.0, 6.6);
      ctx.moveTo(11.6, 8.4); ctx.lineTo(19.6, 8.4);
      ctx.moveTo(4.2, 15.6); ctx.lineTo(6.0, 17.4); ctx.lineTo(9.0, 14.0);
      ctx.moveTo(11.6, 15.8); ctx.lineTo(19.6, 15.8);
      ctx.stroke();
    } else if (n === 'puzzlepiece' || n === 'puzzle' || n === 'puzzlepiece.extension') {
      ctx.beginPath();
      ctx.moveTo(5.6, 7.4);
      ctx.lineTo(9.8, 7.4);
      ctx.arc(11.8, 6.2, 2.0, Math.PI * 0.85, Math.PI * 0.15, false);
      ctx.lineTo(17.4, 7.4);
      ctx.lineTo(17.4, 11.4);
      ctx.arc(18.6, 13.4, 2.0, -Math.PI * 0.65, Math.PI * 0.65, false);
      ctx.lineTo(17.4, 19.0);
      ctx.lineTo(5.6, 19.0);
      ctx.closePath();
      ctx.stroke();
    } else if (n === 'powerplug' || n === 'connector') {
      ctx.beginPath();
      ctx.moveTo(9.0, 4.2); ctx.lineTo(9.0, 8.6);
      ctx.moveTo(15.0, 4.2); ctx.lineTo(15.0, 8.6);
      ctx.moveTo(6.2, 8.6); ctx.lineTo(17.8, 8.6);
      ctx.lineTo(17.8, 12.6);
      ctx.arc(12.0, 12.6, 5.8, 0, Math.PI);
      ctx.closePath();
      ctx.moveTo(12.0, 18.4); ctx.lineTo(12.0, 21.0);
      ctx.stroke();
    } else if (n === 'sparkles') {
      ctx.beginPath();
      ctx.moveTo(12.0, 3.6);
      ctx.quadraticCurveTo(12.4, 10.6, 19.4, 11.2);
      ctx.quadraticCurveTo(12.4, 11.8, 12.0, 18.8);
      ctx.quadraticCurveTo(11.6, 11.8, 4.6, 11.2);
      ctx.quadraticCurveTo(11.6, 10.6, 12.0, 3.6);
      ctx.closePath();
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(18.2, 4.0); ctx.lineTo(18.2, 7.2);
      ctx.moveTo(16.6, 5.6); ctx.lineTo(19.8, 5.6);
      ctx.stroke();
    } else if (n === 'envelope' || n === 'mail') {
      drawRoundedRectPath(ctx, 3.6, 5.8, 16.8, 12.4, 2.2);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(4.2, 6.8); ctx.lineTo(12.0, 12.6); ctx.lineTo(19.8, 6.8);
      ctx.stroke();
    } else if (n === 'bubble.left' || n === 'text.bubble' || n === 'chat') {
      ctx.beginPath();
      ctx.moveTo(6.2, 5.0);
      ctx.lineTo(17.8, 5.0);
      ctx.quadraticCurveTo(20.2, 5.0, 20.2, 7.4);
      ctx.lineTo(20.2, 14.4);
      ctx.quadraticCurveTo(20.2, 16.8, 17.8, 16.8);
      ctx.lineTo(9.8, 16.8);
      ctx.lineTo(5.6, 20.0);
      ctx.lineTo(6.2, 16.8);
      ctx.quadraticCurveTo(3.8, 16.8, 3.8, 14.4);
      ctx.lineTo(3.8, 7.4);
      ctx.quadraticCurveTo(3.8, 5.0, 6.2, 5.0);
      ctx.stroke();
    } else if (n === 'git.branch' || n === 'arrow.triangle.branch') {
      ctx.beginPath();
      ctx.arc(7.0, 5.6, 2.2, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(7.0, 18.4, 2.2, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(17.0, 8.0, 2.2, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(7.0, 7.8); ctx.lineTo(7.0, 16.2);
      ctx.moveTo(17.0, 10.2); ctx.quadraticCurveTo(17.0, 14.0, 7.0, 14.2);
      ctx.stroke();
    } else if (n === 'clock' || n === 'clock.arrow.circlepath' || n === 'clock.badge.xmark') {
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 8.6, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(12.0, 7.2); ctx.lineTo(12.0, 12.2); ctx.lineTo(15.6, 14.4);
      ctx.stroke();
    } else if (n === 'waveform') {
      ctx.beginPath();
      ctx.moveTo(4.2, 12.0); ctx.lineTo(7.2, 12.0);
      ctx.lineTo(9.4, 6.2); ctx.lineTo(12.6, 17.8);
      ctx.lineTo(15.4, 9.2); ctx.lineTo(17.2, 12.0); ctx.lineTo(19.8, 12.0);
      ctx.stroke();
    } else if (n === 'terminal') {
      drawRoundedRectPath(ctx, 3.6, 4.8, 16.8, 14.4, 2.6);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(7.2, 9.2); ctx.lineTo(10.2, 12.0); ctx.lineTo(7.2, 14.8);
      ctx.moveTo(12.2, 14.8); ctx.lineTo(16.4, 14.8);
      ctx.stroke();
    } else if (n === 'code') {
      ctx.beginPath();
      ctx.moveTo(8.0, 7.6); ctx.lineTo(3.8, 12.0); ctx.lineTo(8.0, 16.4);
      ctx.moveTo(16.0, 7.6); ctx.lineTo(20.2, 12.0); ctx.lineTo(16.0, 16.4);
      ctx.moveTo(13.6, 6.0); ctx.lineTo(10.4, 18.0);
      ctx.stroke();
    } else if (n === 'play.fill') {
      ctx.beginPath();
      ctx.moveTo(7.0, 5.2); ctx.lineTo(18.6, 12.0); ctx.lineTo(7.0, 18.8);
      ctx.closePath();
      ctx.fill();
    } else if (n === 'play.circle') {
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 8.8, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(10.0, 8.4); ctx.lineTo(15.8, 12.0); ctx.lineTo(10.0, 15.6);
      ctx.closePath();
      ctx.fill();
    } else if (n === 'stop.fill') {
      drawRoundedRectPath(ctx, 6.2, 6.2, 11.6, 11.6, 2.6);
      ctx.fill();
    } else if (n === 'stop.circle') {
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 8.8, 0, Math.PI * 2);
      ctx.stroke();
      drawRoundedRectPath(ctx, 9.0, 9.0, 6.0, 6.0, 1.4);
      ctx.fill();
    } else if (n === 'pause.circle.fill') {
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 9.0, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(10.0, 8.8); ctx.lineTo(10.0, 15.2);
      ctx.moveTo(14.0, 8.8); ctx.lineTo(14.0, 15.2);
      ctx.stroke();
    } else if (n === 'pin' || n === 'pin.fill' || n === 'pin.slash') {
      ctx.beginPath();
      ctx.moveTo(9.0, 4.6); ctx.lineTo(15.0, 4.6);
      ctx.lineTo(14.4, 10.6); ctx.lineTo(17.2, 13.4);
      ctx.lineTo(6.8, 13.4); ctx.lineTo(9.6, 10.6);
      ctx.closePath();
      if (n === 'pin.fill') ctx.fill();
      else ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(12.0, 13.4); ctx.lineTo(12.0, 20.0);
      if (n === 'pin.slash') {
        ctx.moveTo(4.6, 4.6); ctx.lineTo(19.4, 19.4);
      }
      ctx.stroke();
    } else if (n === 'trash') {
      ctx.beginPath();
      ctx.moveTo(4.8, 6.8); ctx.lineTo(19.2, 6.8);
      ctx.moveTo(9.2, 6.8); ctx.lineTo(9.2, 4.8);
      ctx.quadraticCurveTo(9.2, 3.8, 10.4, 3.8);
      ctx.lineTo(13.6, 3.8);
      ctx.quadraticCurveTo(14.8, 3.8, 14.8, 4.8);
      ctx.lineTo(14.8, 6.8);
      ctx.moveTo(6.6, 6.8); ctx.lineTo(7.4, 18.8);
      ctx.quadraticCurveTo(7.5, 20.2, 9.0, 20.2);
      ctx.lineTo(15.0, 20.2);
      ctx.quadraticCurveTo(16.5, 20.2, 16.6, 18.8);
      ctx.lineTo(17.4, 6.8);
      ctx.moveTo(10.2, 10.4); ctx.lineTo(10.4, 16.8);
      ctx.moveTo(13.8, 10.4); ctx.lineTo(13.6, 16.8);
      ctx.stroke();
    } else if (n === 'exclamationmark.triangle' || n === 'exclamationmark.triangle.fill') {
      ctx.beginPath();
      ctx.moveTo(12.0, 4.0);
      ctx.lineTo(20.6, 19.0);
      ctx.lineTo(3.4, 19.0);
      ctx.closePath();
      if (n === 'exclamationmark.triangle.fill') {
        ctx.fill();
        ctx.globalCompositeOperation = 'destination-out';
        ctx.lineWidth = 2.0;
      } else {
        ctx.stroke();
      }
      ctx.beginPath();
      ctx.moveTo(12.0, 9.4); ctx.lineTo(12.0, 13.8);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 16.6, 1.0, 0, Math.PI * 2);
      ctx.fill();
      ctx.globalCompositeOperation = 'source-over';
    } else if (n === 'exclamationmark.circle' || n === 'exclamationmark.circle.fill') {
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 8.8, 0, Math.PI * 2);
      if (n === 'exclamationmark.circle.fill') {
        ctx.fill();
        ctx.globalCompositeOperation = 'destination-out';
        ctx.lineWidth = 2.0;
      } else {
        ctx.stroke();
      }
      ctx.beginPath();
      ctx.moveTo(12.0, 7.6); ctx.lineTo(12.0, 12.8);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 16.0, 1.05, 0, Math.PI * 2);
      ctx.fill();
      ctx.globalCompositeOperation = 'source-over';
    } else if (n === 'info.circle' || n === 'info.circle.fill') {
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 8.8, 0, Math.PI * 2);
      if (n === 'info.circle.fill') {
        ctx.fill();
        ctx.globalCompositeOperation = 'destination-out';
        ctx.lineWidth = 2.0;
      } else {
        ctx.stroke();
      }
      ctx.beginPath();
      ctx.moveTo(12.0, 11.2); ctx.lineTo(12.0, 16.2);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 8.0, 1.05, 0, Math.PI * 2);
      ctx.fill();
      ctx.globalCompositeOperation = 'source-over';
    } else if (n === 'questionmark.circle') {
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 8.8, 0, Math.PI * 2);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 9.6, 2.2, Math.PI * 0.9, Math.PI * 0.15, false);
      ctx.quadraticCurveTo(14.2, 11.6, 12.0, 12.8);
      ctx.lineTo(12.0, 13.6);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 16.4, 1.0, 0, Math.PI * 2);
      ctx.fill();
    } else if (n === 'eye' || n === 'eye.slash') {
      ctx.beginPath();
      ctx.moveTo(3.0, 12.0);
      ctx.quadraticCurveTo(12.0, 5.2, 21.0, 12.0);
      ctx.quadraticCurveTo(12.0, 18.8, 3.0, 12.0);
      ctx.closePath();
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 2.6, 0, Math.PI * 2);
      ctx.stroke();
      if (n === 'eye.slash') {
        ctx.beginPath();
        ctx.moveTo(4.6, 4.6); ctx.lineTo(19.4, 19.4);
        ctx.stroke();
      }
    } else if (n === 'collapse.diagonal' || n === 'arrow.down.right.and.arrow.up.left') {
      ctx.beginPath();
      ctx.moveTo(4.5, 4.5); ctx.lineTo(10.0, 10.0);
      ctx.moveTo(5.6, 10.0); ctx.lineTo(10.0, 10.0); ctx.lineTo(10.0, 5.6);
      ctx.moveTo(19.5, 19.5); ctx.lineTo(14.0, 14.0);
      ctx.moveTo(18.4, 14.0); ctx.lineTo(14.0, 14.0); ctx.lineTo(14.0, 18.4);
      ctx.stroke();
    } else if (n === 'expand.diagonal') {
      ctx.beginPath();
      ctx.moveTo(14.0, 10.0); ctx.lineTo(19.5, 4.5);
      ctx.moveTo(15.0, 4.5); ctx.lineTo(19.5, 4.5); ctx.lineTo(19.5, 9.0);
      ctx.moveTo(10.0, 14.0); ctx.lineTo(4.5, 19.5);
      ctx.moveTo(9.0, 19.5); ctx.lineTo(4.5, 19.5); ctx.lineTo(4.5, 15.0);
      ctx.stroke();
    } else if (n === 'cursor.motion' || n === 'cursorarrow.motionlines' || n === 'trackpad') {
      ctx.beginPath();
      ctx.moveTo(6.5, 4.8);
      ctx.lineTo(6.5, 17.6);
      ctx.lineTo(10.2, 14.2);
      ctx.lineTo(13.0, 19.4);
      ctx.lineTo(15.2, 18.3);
      ctx.lineTo(12.4, 13.2);
      ctx.lineTo(17.2, 13.2);
      ctx.closePath();
      ctx.stroke();
    } else if (n === 'hand.tap' || n === 'touch') {
      ctx.beginPath();
      ctx.arc(11.0, 6.6, 3.0, Math.PI * 1.1, Math.PI * 1.9);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(9.4, 13.4); ctx.lineTo(9.4, 7.6);
      ctx.arc(11.0, 7.6, 1.6, Math.PI, 0);
      ctx.lineTo(12.6, 12.2);
      ctx.lineTo(16.8, 12.8);
      ctx.quadraticCurveTo(18.6, 13.2, 18.4, 15.4);
      ctx.lineTo(17.8, 18.6);
      ctx.quadraticCurveTo(17.4, 20.2, 15.4, 20.2);
      ctx.lineTo(9.8, 20.2);
      ctx.quadraticCurveTo(7.8, 20.2, 6.8, 18.2);
      ctx.lineTo(5.6, 15.4);
      ctx.stroke();
    } else if (n === 'hand.raised') {
      ctx.beginPath();
      ctx.moveTo(7.5, 13.0); ctx.lineTo(7.5, 7.4);
      ctx.moveTo(10.5, 12.2); ctx.lineTo(10.5, 5.2);
      ctx.moveTo(13.5, 12.2); ctx.lineTo(13.5, 5.8);
      ctx.moveTo(16.5, 13.4); ctx.lineTo(16.5, 7.8);
      ctx.moveTo(7.5, 13.0);
      ctx.lineTo(6.4, 15.2);
      ctx.quadraticCurveTo(6.2, 19.8, 12.0, 19.8);
      ctx.quadraticCurveTo(17.6, 19.8, 17.2, 13.4);
      ctx.stroke();
    } else if (n === 'viewfinder') {
      ctx.beginPath();
      ctx.moveTo(4.4, 8.6); ctx.lineTo(4.4, 5.8); ctx.quadraticCurveTo(4.4, 4.4, 5.8, 4.4); ctx.lineTo(8.6, 4.4);
      ctx.moveTo(15.4, 4.4); ctx.lineTo(18.2, 4.4); ctx.quadraticCurveTo(19.6, 4.4, 19.6, 5.8); ctx.lineTo(19.6, 8.6);
      ctx.moveTo(19.6, 15.4); ctx.lineTo(19.6, 18.2); ctx.quadraticCurveTo(19.6, 19.6, 18.2, 19.6); ctx.lineTo(15.4, 19.6);
      ctx.moveTo(8.6, 19.6); ctx.lineTo(5.8, 19.6); ctx.quadraticCurveTo(4.4, 19.6, 4.4, 18.2); ctx.lineTo(4.4, 15.4);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 2.2, 0, Math.PI * 2);
      ctx.stroke();
    } else if (n === 'keyboard' || n === 'keyboard.chevron.down') {
      const topY: number = n === 'keyboard.chevron.down' ? 4.4 : 6.0;
      drawRoundedRectPath(ctx, 3.2, topY, 17.6, 11.4, 2.4);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(6.6, topY + 3.6); ctx.lineTo(8.0, topY + 3.6);
      ctx.moveTo(11.3, topY + 3.6); ctx.lineTo(12.7, topY + 3.6);
      ctx.moveTo(16.0, topY + 3.6); ctx.lineTo(17.4, topY + 3.6);
      ctx.moveTo(8.0, topY + 7.6); ctx.lineTo(16.0, topY + 7.6);
      if (n === 'keyboard.chevron.down') {
        ctx.moveTo(9.2, 18.4); ctx.lineTo(12.0, 21.0); ctx.lineTo(14.8, 18.4);
      }
      ctx.stroke();
    } else {
      // Clean fallback circle dot so unknown symbol names never look broken
      ctx.beginPath();
      ctx.arc(12.0, 12.0, 5.0, 0, Math.PI * 2);
      ctx.stroke();
    }

    ctx.restore();
  }

  build() {
    Canvas(this.ctx)
      .width(this.sizeVp)
      .height(this.sizeVp)
      .onReady(() => {
        this.ready = true;
        this.drawSymbol();
      })
  }
}
