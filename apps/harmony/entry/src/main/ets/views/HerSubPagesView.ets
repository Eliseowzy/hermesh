// Complete 26-Route Interactive Sub-Pages Dispatcher (`HerRouteDispatcherView`) for Her Assistant:
//   - Work: `Progress`, `ProgressAgent`, `Routines`, `Routine`, `RoutineRun`, `HerFiles` (with `HerOffice`/`HerWorkbook` sheets)
//   - Hub: `HerSettings` (3-tab `Work` | `Abilities` | `Settings` + `Before Acting` mode + `Notifications` + `Clear Conversation`)
//   - Models: `HerModel`, `HerModelChoice`, `HerProvider` (ChatGPT & OpenCode OAuth, Token Plans, API keys, model visibility)
//   - Abilities: `HerMemory`, `HerSkills`, `HerSkill` (`.zip`/`.skill` loopback upload + dry-run install),
//     `HerConnectors`, `HerConnectorGroup`, `HerConnector`, `HerConnectorTools` (25 curated catalog + custom MCP probe/OAuth/token),
//     `HerChannels`, `HerChannelAdd`, `HerChannelAccount`, `HerChannelPlace` (Feishu 2s poll, WeChat QR + 8-digit code, Telegram, Lark),
//     `HerSearch` (master toggle, per-service key/test/remove), `HerBrowser` (settings + `HerLiveBrowserView` touch-mapped JPEG canvas)
//   - Environment: `HerEnvironment` (switch/enable/3-button Turn Off), `HerStorage` (proportional bar), `HerConsole` (biometric + loopback Web).

import { util } from '@kit.ArkTS';
import { webview } from '@kit.ArkWeb';
import { image } from '@kit.ImageKit';
import * as napi from 'libhermesh_napi.so';
import {
  AgentLogoView,
  copyTextToClipboard,
  EnvironmentBadgeView,
  HermeshMarkView,
  HermeshPalette,
  HermeshSymbol,
  LIGHT_PALETTE,
  MovingMarkView,
  rawfileIconForAgent,
  rawfileIconForChannel,
  rawfileIconForConnector,
  SessionFileIconView,
  triggerLightHaptic,
} from '../design/Theme';
import {
  createEmptyWorldSnapshot,
  currentBcp47Locale,
  formatDateOnly,
  HER_CURATED_CONNECTOR_CATALOG,
  HerApprovalCardDto,
  HerApprovalDiffLineDto,
  HerBrowserConfigEditDto,
  HerBrowserSettingsDto,
  HerBrowserSiteExceptionDto,
  HerCatalogConnectorDto,
  HerChannelAccountDetailDto,
  HerChannelAccountDto,
  HerChannelConnectedDto,
  HerChannelManualConnectParamsDto,
  HerChannelPersonDto,
  HerChannelPlaceDto,
  HerChannelRegistrationDto,
  HerChannelsViewDto,
  HerConnectorDetailDto,
  HerConnectorItemDto,
  HerConnectorProbeSaveResultDto,
  HerConnectorsViewDto,
  HerConnectorToolDto,
  HerConsoleHttpResponseDto,
  HerConsoleLoopbackFetcher,
  HerCuratedConnectorSpecDto,
  HerDeliverableDayGroupDto,
  HerDeliverableItemDto,
  HerDeliverablesViewDto,
  HerDeliverySourceOptionDto,
  HerDeliveryVersionDto,
  herL,
  HerLiveBrowserFrameDto,
  HerLiveBrowserInputDto,
  HerMachineOptionDto,
  HerMainStateDto,
  HerMemoryDto,
  HerMemoryPageDto,
  HerModelGroupDto,
  HerModelItemDto,
  HerModelsSettingsDto,
  HerProbeConnectorParamsDto,
  HerProgressAgentDetailDto,
  HerProgressPostDto,
  HerProviderRowDto,
  HerReplyQuoteDto,
  HerRoutineDetailDto,
  HerRoutineGroupDto,
  HerRoutineItemDto,
  HerRoutineRunDetailDto,
  HerRoutineRunRowDto,
  HerSkillDetailDto,
  HerSkillFileEntryDto,
  HerSkillInstallResultDto,
  HerSkillItemDto,
  HerSkillsViewDto,
  HerStepRowDto,
  HerStoragePartDto,
  HerStorageUsageDto,
  HerWebSearchDto,
  HerWebSearchSourceDto,
  L,
  MachineDto,
  MessageQuoteDto,
  sessionsL,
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
import { readBinaryFile } from '../security/HuksSigner';
import { HerAvatarView } from './HerAndOfficeView';

// --- Typed Internal Engine / Console Bridges (Strict ArkTS Nominal Interfaces) ---

interface HerConsoleUrlDto {
  url: string;
}

interface HerUploadPathDto {
  path: string;
}

interface SetHerAssistantModeReqDto {
  machineId: string;
  botId: string;
  permissionMode: string;
}

interface InternalHarmonyClientAccess {
  getHerConsole(machineId: string): Promise<HerConsoleUrlDto>;
  herUpload(machineId: string, botId: string, localPath: string): Promise<HerUploadPathDto>;
  setHerAssistantMode(req: SetHerAssistantModeReqDto): Promise<Object>;
}

interface InternalEngineClientCarrier {
  client: InternalHarmonyClientAccess;
}

interface InternalHerSessionCarrier {
  openedSessionId: string;
}

interface ConsoleUploadJsonDto {
  path?: string;
  error?: string;
}

interface RawHttpBodyCompat {
  body?: string;
  bodyText?: string;
}

function getEngineClient(): InternalHarmonyClientAccess | null {
  const eng = AppStore.instance.getEngine();
  if (eng === null) return null;
  const carrier: InternalEngineClientCarrier = (eng as Object) as InternalEngineClientCarrier;
  return carrier.client;
}

function getOpenedHerSessionId(herState: HerMainStateDto, routeSessionId: string): string {
  if (routeSessionId.length > 0) return routeSessionId;
  if (herState.liveBrowserFrame !== null && herState.liveBrowserFrame.sessionId.length > 0) {
    return herState.liveBrowserFrame.sessionId;
  }
  const eng = AppStore.instance.getEngine();
  if (eng !== null) {
    const reader: InternalHerSessionCarrier = (eng.her as Object) as InternalHerSessionCarrier;
    if (reader.openedSessionId && reader.openedSessionId.length > 0) {
      return reader.openedSessionId;
    }
  }
  return 'her-main';
}

function extractHttpResponseText(res: HerConsoleHttpResponseDto): string {
  const compat: RawHttpBodyCompat = (res as Object) as RawHttpBodyCompat;
  if (compat.body !== undefined && compat.body.length > 0) return compat.body;
  if (compat.bodyText !== undefined && compat.bodyText.length > 0) return compat.bodyText;
  return '';
}

class SubPageConsoleLoopbackFetcher implements HerConsoleLoopbackFetcher {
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
    const raw = await AppStore.instance.fetchConsoleHttp(url, method, reqHeaders, bodyBytes);
    const normalized: HerConsoleHttpResponseDto = {
      status: raw.status,
      body: extractHttpResponseText(raw),
    };
    return normalized;
  }

  async openExternalUrl(url: string): Promise<void> {
    await AppStore.instance.openExternalUrl(url);
  }
}

function emptySubHerState(): HerMainStateDto {
  const st: HerMainStateDto = {
    machineId: '',
    machineName: '',
    availableMachines: [],
    hasHerMachine: false,
    statusPhase: 'ready',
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
    currentThinking: 'default',
    permissionMode: 'auto',
    newDeliveriesCount: 0,
    routinesDot: '',
    liveBrowserFrame: null,
  };
  return st;
}

function formatBytesHuman(bytes: number): string {
  if (bytes <= 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

function formatDurationMs(ms: number): string {
  const sec = Math.max(1, Math.round(ms / 1000));
  if (sec < 60) return `${sec}s`;
  const min = Math.floor(sec / 60);
  const remSec = sec % 60;
  if (min < 60) return remSec > 0 ? `${min}m ${remSec}s` : `${min}m`;
  const hr = Math.floor(min / 60);
  const remMin = min % 60;
  return remMin > 0 ? `${hr}h ${remMin}m` : `${hr}h`;
}

function draftPromptIntoHerChat(promptText: string, replyQuote: HerReplyQuoteDto | null = null): void {
  const quotes: Array<MessageQuoteDto> = [];
  if (replyQuote !== null) {
    const mq: MessageQuoteDto = {
      itemId: replyQuote.ref,
      own: replyQuote.own,
      text: replyQuote.text,
      partial: replyQuote.partial,
      note: replyQuote.note,
      mark: replyQuote.mark,
    };
    quotes.push(mq);
  }
  const draft: ComposerDraftDto = {
    text: promptText,
    planMode: false,
    quotes: quotes,
    attachments: [],
  };
  AppStore.instance.saveComposerDraft('her-main', draft);
  AppStore.instance.openRoot('Her');
}

interface InternalAgentEntryDto {
  type?: string;
  ts?: number;
}

interface InternalAgentViewDto {
  entries?: Array<InternalAgentEntryDto>;
}

interface InternalSessionAgentDto {
  id?: string;
  call_id?: string;
  since?: number;
  view?: InternalAgentViewDto;
}

interface InternalActiveSessionViewDto {
  agents?: Array<InternalSessionAgentDto>;
}

interface InternalHerSessionViewAccess {
  activeSessionView?: () => InternalActiveSessionViewDto | null;
}

function getAgentEndedTimestampMs(post: HerProgressPostDto): number {
  const eng = AppStore.instance.getEngine();
  if (eng === null) return 0;
  const access: InternalHerSessionViewAccess = (eng.her as Object) as InternalHerSessionViewAccess;
  if (access.activeSessionView === undefined) return 0;
  const view: InternalActiveSessionViewDto | null = access.activeSessionView();
  if (view === null || view.agents === undefined) return 0;
  for (let i = 0; i < view.agents.length; i++) {
    const ag: InternalSessionAgentDto = view.agents[i];
    if ((post.agentId.length > 0 && ag.id === post.agentId) || ag.call_id === post.id) {
      const entries: Array<InternalAgentEntryDto> = ag.view?.entries ?? [];
      for (let j = entries.length - 1; j >= 0; j--) {
        const ent: InternalAgentEntryDto = entries[j];
        if (ent.type === 'task_end' && ent.ts !== undefined && ent.ts > 0) {
          return ent.ts;
        }
      }
      if (ag.since !== undefined && ag.since > 0) {
        return ag.since + Math.max(0, post.elapsedMs);
      }
    }
  }
  return 0;
}

function formatRelativeAgoMs(tsMs: number, nowMs: number, fallbackDurationMs: number): string {
  if (tsMs <= 0) {
    return fallbackDurationMs > 0 ? formatDurationMs(fallbackDurationMs) : sessionsL('just now');
  }
  const diffSec: number = Math.max(0, Math.floor((nowMs - tsMs) / 1000));
  if (diffSec < 60) return sessionsL('just now');
  const diffMin: number = Math.floor(diffSec / 60);
  if (diffMin < 60) return sessionsL('%lld min ago', diffMin);
  const diffHr: number = Math.floor(diffMin / 60);
  if (diffHr < 24) return sessionsL('%lld hr ago', diffHr);
  if (diffHr < 48) return sessionsL('Yesterday');
  return formatDateOnly(Math.trunc(tsMs / 1000));
}

function progressToolVerbLabel(category: string): string {
  const c: string = category.trim().toLowerCase();
  if (c === 'read') return L('Reading');
  if (c === 'edit') return L('Editing');
  if (c === 'delete') return L('Deleting');
  if (c === 'move') return L('Moving');
  if (c === 'search') return L('Searching');
  if (c === 'execute') return L('Running');
  if (c === 'fetch') return L('Fetching');
  return L('Calling');
}

function firstNonEmptyLine(raw: string): string {
  const lines: Array<string> = raw.split('\n');
  for (let i = 0; i < lines.length; i++) {
    const clean: string = lines[i].trim();
    if (clean.length > 0) return clean;
  }
  return '';
}

interface FileBadgeStyle {
  fg: string;
  bg: string;
  stripe: string;
  label: string;
}

function fileBadgeStyleFor(f: HerDeliverableItemDto): FileBadgeStyle {
  const ext: string = f.name.includes('.') ? (f.name.split('.').pop() ?? '').trim().toLowerCase() : '';
  const label: string = ext.length > 0 ? ext.slice(0, 4).toUpperCase() : f.kind.slice(0, 4).toUpperCase();
  const kind: string = f.kind.trim().toLowerCase();

  if (ext === 'pdf' || kind === 'pdf') {
    const s: FileBadgeStyle = { fg: '#DC2626', bg: '#24DC2626', stripe: '#73DC2626', label: label };
    return s;
  }
  if (kind === 'doc' || f.isDocx || ext === 'doc' || ext === 'docx' || ext === 'rtf' || ext === 'odt') {
    const s: FileBadgeStyle = { fg: '#2563EB', bg: '#242563EB', stripe: '#732563EB', label: label };
    return s;
  }
  if (
    kind === 'sheet' ||
    f.isLiveWorkbook ||
    ext === 'xls' ||
    ext === 'xlsx' ||
    ext === 'csv' ||
    ext === 'tsv' ||
    ext === 'ods'
  ) {
    const s: FileBadgeStyle = { fg: '#16A34A', bg: '#2416A34A', stripe: '#7316A34A', label: label };
    return s;
  }
  if (kind === 'slide' || f.isPptx || ext === 'ppt' || ext === 'pptx' || ext === 'key' || ext === 'odp') {
    const s: FileBadgeStyle = { fg: '#EA580C', bg: '#24EA580C', stripe: '#73EA580C', label: label };
    return s;
  }
  const codeExts: Array<string> = [
    'ts', 'tsx', 'js', 'jsx', 'mjs', 'cjs', 'py', 'rs', 'go', 'swift', 'kt', 'ets',
    'java', 'c', 'cpp', 'h', 'hpp', 'json', 'yaml', 'yml', 'toml', 'sh', 'sql', 'html', 'css',
  ];
  if (kind === 'code' || codeExts.includes(ext)) {
    const s: FileBadgeStyle = { fg: '#9333EA', bg: '#249333EA', stripe: '#739333EA', label: label };
    return s;
  }
  const mediaExts: Array<string> = [
    'png', 'jpg', 'jpeg', 'webp', 'gif', 'svg', 'heic', 'mp4', 'mov', 'webm', 'mp3', 'wav', 'm4a', 'aac',
  ];
  if (f.isMedia || kind === 'image' || kind === 'video' || kind === 'audio' || mediaExts.includes(ext)) {
    const s: FileBadgeStyle = { fg: '#DB2777', bg: '#24DB2777', stripe: '#73DB2777', label: label };
    return s;
  }
  const neutral: FileBadgeStyle = { fg: '#6B7280', bg: '#246B7280', stripe: '#736B7280', label: label };
  return neutral;
}

function chunkDeliverablesBy3(items: Array<HerDeliverableItemDto>): Array<Array<HerDeliverableItemDto>> {
  const rows: Array<Array<HerDeliverableItemDto>> = [];
  for (let i = 0; i < items.length; i += 3) {
    rows.push(items.slice(i, i + 3));
  }
  return rows;
}

function formatModelSlugClean(slug: string): string {
  const trimmed: string = slug.trim();
  if (trimmed.length === 0) return '';
  const rawName: string = trimmed.includes('/') ? (trimmed.split('/').pop() ?? trimmed) : trimmed;
  const withoutDate: string = rawName.replace(/-\d{8}$/, '');
  const dottedVer: string = withoutDate.replace(/(\d)-(\d)/g, '$1.$2');
  const tokens: Array<string> = dottedVer.split('-');
  const formatted: Array<string> = [];
  for (let i = 0; i < tokens.length; i++) {
    const tok: string = tokens[i];
    if (tok.length === 0) continue;
    const low: string = tok.toLowerCase();
    if (low === 'gpt') formatted.push('GPT');
    else if (low === 'glm') formatted.push('GLM');
    else if (low === 'claude') formatted.push('Claude');
    else if (low === 'sonnet') formatted.push('Sonnet');
    else if (low === 'opus') formatted.push('Opus');
    else if (low === 'haiku') formatted.push('Haiku');
    else if (low === 'deepseek') formatted.push('DeepSeek');
    else if (low === 'gemini') formatted.push('Gemini');
    else if (low === 'qwen') formatted.push('Qwen');
    else if (low === 'kimi') formatted.push('Kimi');
    else if (low === 'minimax') formatted.push('MiniMax');
    else if (low === 'grok') formatted.push('Grok');
    else if (/^o\d/.test(low) || /^\d/.test(low)) formatted.push(tok);
    else formatted.push(tok.slice(0, 1).toUpperCase() + tok.slice(1));
  }
  return formatted.join(' ');
}

function resolveModelDisplayTitle(
  slug: string,
  groups: Array<HerModelGroupDto>,
  includeProvider: boolean
): string {
  for (let g = 0; g < groups.length; g++) {
    const grp: HerModelGroupDto = groups[g];
    for (let m = 0; m < grp.models.length; m++) {
      const item: HerModelItemDto = grp.models[m];
      if (item.id === slug) {
        if (includeProvider && grp.providerName.length > 0) {
          return `${item.name} · ${grp.providerName}`;
        }
        return item.name;
      }
    }
  }
  return formatModelSlugClean(slug);
}

function resolveProviderAgentKey(providerId: string): string {
  const clean: string = providerId.trim().toLowerCase();
  if (rawfileIconForAgent(clean).length > 0) return clean;
  if (clean.includes('bailian') || clean.includes('qwen') || clean.includes('alibaba') || clean.includes('dashscope')) {
    return 'qwen';
  }
  if (clean.includes('moonshot') || clean.includes('kimi')) return 'kimi';
  if (clean.includes('opencode')) return 'opencode-go';
  if (clean.includes('anthropic') || clean.includes('claude')) return 'anthropic';
  if (clean.includes('openai') || clean.includes('chatgpt')) return 'openai';
  if (clean.includes('google') || clean.includes('gemini')) return 'gemini';
  if (clean.includes('deepseek')) return 'deepseek';
  if (clean.includes('xai') || clean.includes('grok')) return 'xai';
  if (clean.includes('minimax')) return 'minimax';
  return '';
}

function connectorRawfileIcon(id: string): string {
  return rawfileIconForConnector(id);
}

function isConnectorFullBleed(id: string): boolean {
  const clean: string = id.trim().toLowerCase().replace(/-/g, '_');
  for (let i = 0; i < HER_CURATED_CONNECTOR_CATALOG.length; i++) {
    const spec: HerCuratedConnectorSpecDto = HER_CURATED_CONNECTOR_CATALOG[i];
    if (spec.id.toLowerCase().replace(/-/g, '_') === clean) {
      return spec.fillsTile === true;
    }
  }
  return false;
}

function connectorMonogram(raw: string): string {
  const trimmed: string = raw.trim();
  if (trimmed.length === 0) return 'M';
  const parts: Array<string> = trimmed.split(/[-_\s]+/).filter((p: string) => p.length > 0);
  if (parts.length > 1) {
    return `${parts[0].slice(0, 1)}${parts[1].slice(0, 1)}`.toUpperCase();
  }
  return trimmed.slice(0, 2).toUpperCase();
}

function blendHexOverBase(tintHex: string, baseHex: string, alpha: number): string {
  const cleanTint: string = tintHex.startsWith('#') ? tintHex.slice(1) : tintHex;
  const cleanBase: string = baseHex.startsWith('#') ? baseHex.slice(1) : baseHex;
  if (cleanTint.length < 6 || cleanBase.length < 6) return baseHex;
  const tr: number = parseInt(cleanTint.slice(0, 2), 16);
  const tg: number = parseInt(cleanTint.slice(2, 4), 16);
  const tb: number = parseInt(cleanTint.slice(4, 6), 16);
  const br: number = parseInt(cleanBase.slice(0, 2), 16);
  const bg: number = parseInt(cleanBase.slice(2, 4), 16);
  const bb: number = parseInt(cleanBase.slice(4, 6), 16);
  const r: number = Math.min(255, Math.max(0, Math.round(br * (1 - alpha) + tr * alpha)));
  const g: number = Math.min(255, Math.max(0, Math.round(bg * (1 - alpha) + tg * alpha)));
  const b: number = Math.min(255, Math.max(0, Math.round(bb * (1 - alpha) + tb * alpha)));
  const rh: string = r.toString(16).padStart(2, '0');
  const gh: string = g.toString(16).padStart(2, '0');
  const bh: string = b.toString(16).padStart(2, '0');
  return `#${rh}${gh}${bh}`;
}

function webSearchFailureReasonLabel(kind: string): string {
  if (kind === 'auth_failed') return herL('key rejected');
  if (kind === 'quota_exhausted') return herL('out of quota');
  if (kind === 'rate_limited') return herL('limiting requests');
  if (kind === 'bad_response') return herL('unreadable answer');
  return herL('could not be reached');
}

function webSearchSourceSubtitle(src: HerWebSearchSourceDto, nowMs: number): string {
  if (src.needs === 'account' && !src.configured) {
    return herL('Connect %@ under Models first', src.name);
  }
  if (src.failureKind.length > 0) {
    const why: string = webSearchFailureReasonLabel(src.failureKind);
    if (src.failureAtMs > 0) {
      return `${why} · ${formatRelativeAgoMs(src.failureAtMs, nowMs, 0)}`;
    }
    return why;
  }
  if (src.keyOrigin === 'env' && src.keyEnv.length > 0) {
    return herL('Key from the environment variable %@', src.keyEnv);
  }
  const keyed: boolean = src.keyOrigin === 'saved';
  if (src.id === 'deepseek') return herL('Shares your model key · $0.75 per 1,000');
  if (src.id === 'exa') {
    return keyed
      ? herL('Key added · $4 per 1,000, $10 free a month')
      : herL('Free tier, no key needed');
  }
  if (src.id === 'parallel') {
    return keyed ? herL('Key added, higher limits') : herL('Free tier, no key needed');
  }
  if (src.id === 'tavily') {
    return keyed
      ? herL('Key added · 1,000 free a month')
      : herL('1,000 free a month, needs a key');
  }
  if (src.id === 'brave') {
    return keyed
      ? herL('Key added · $5 free a month')
      : herL('$5 free a month, needs a key');
  }
  if (src.id === 'bocha') {
    return keyed ? herL('Key added') : herL('Chinese content, needs a key');
  }
  return '';
}

function channelRawfileIcon(kind: string): string {
  const resolved: string = rawfileIconForChannel(kind === 'feishuByHand' ? 'feishu' : kind);
  return resolved.length > 0 ? resolved : 'icons/channel_feishu.svg';
}

function channelDisconnectTitle(kind: string): string {
  if (kind === 'feishu') return herL('Disconnect Feishu');
  if (kind === 'lark') return herL('Disconnect Lark');
  if (kind === 'telegram') return herL('Disconnect Telegram');
  if (kind === 'weixin') return herL('Disconnect WeChat');
  return L('Disconnect');
}

function channelPlaceClearNote(isGroup: boolean, kind: string): string {
  if (isGroup) {
    return herL(
      'Clears this group’s conversation and stops what Her is doing there; the same as deleting it from the session list. Her’s memory is not affected. Her stays in the group; to remove her, do it in %@.',
      channelInSentence(kind)
    );
  }
  return herL(
    'Clears this direct chat’s conversation and stops what Her is doing there; the same as deleting it from the session list. Her’s memory is not affected; the next message starts a new conversation.'
  );
}

function channelDisplayName(kind: string): string {
  if (kind === 'feishu') return herL('Feishu');
  if (kind === 'lark') return herL('Lark');
  if (kind === 'telegram') return herL('Telegram');
  if (kind === 'weixin') return herL('WeChat');
  return kind;
}

function channelInSentence(kind: string): string {
  if (kind === 'feishu') return herL('her.channel.in.feishu');
  if (kind === 'lark') return herL('her.channel.in.lark');
  if (kind === 'telegram') return herL('her.channel.in.telegram');
  if (kind === 'weixin') return herL('her.channel.in.weixin');
  return kind;
}

function thinkingLevelLabel(level: string): string {
  if (level === 'default') return L('Default');
  if (level === 'off') return herL('No Thinking');
  if (level === 'on') return herL('Thinking On');
  if (level === 'minimal') return herL('Minimal');
  if (level === 'low') return L('Low');
  if (level === 'medium') return L('Medium');
  if (level === 'high') return L('High');
  if (level === 'xhigh') return L('Max');
  return level;
}

function siteLevelLabel(level: string): string {
  if (level === 'act') return herL('Open and Act');
  if (level === 'navigate') return herL('Open Only');
  if (level === 'deny') return L('Deny');
  return herL('Ask First');
}

function normalizeSiteOrigin(raw: string): string {
  const clean = raw.trim().toLowerCase();
  if (clean.length === 0) return '';
  const withScheme = clean.startsWith('http://') || clean.startsWith('https://') ? clean : `https://${clean}`;
  const match = /^https?:\/\/[^/\s]+/.exec(withScheme);
  return match !== null ? match[0] : '';
}

interface StorageCategoryMeta {
  title: string;
  about: string;
  color: string;
}

function storageCategoryMeta(kind: string): StorageCategoryMeta {
  if (kind === 'conversations') {
    const m: StorageCategoryMeta = {
      title: herL('Conversations'),
      about: herL('Every conversation, with its tools’ full output'),
      color: '#5969CF',
    };
    return m;
  }
  if (kind === 'sent') {
    const m: StorageCategoryMeta = {
      title: herL('Files Sent to You'),
      about: herL('A copy of each file an assistant sent you, as it was when sent; the same content is kept once'),
      color: '#26948C',
    };
    return m;
  }
  if (kind === 'files') {
    const m: StorageCategoryMeta = {
      title: L('Files'),
      about: herL('What assistants and conversations made'),
      color: '#C4871F',
    };
    return m;
  }
  if (kind === 'browser') {
    const m: StorageCategoryMeta = {
      title: herL('Browser'),
      about: herL('The built-in browser’s sign-ins and downloads'),
      color: '#8F5CD6',
    };
    return m;
  }
  if (kind === 'cache') {
    const m: StorageCategoryMeta = {
      title: herL('Cache'),
      about: herL('Model lists, connectors’ tools, icons and logs; fetched again when gone'),
      color: '#8A8C99',
    };
    return m;
  }
  if (kind === 'trash') {
    const m: StorageCategoryMeta = {
      title: herL('Deleted Conversations'),
      about: herL('Moved aside when deleted, and not removed on their own'),
      color: '#E5474D',
    };
    return m;
  }
  if (kind === 'memory') {
    const m: StorageCategoryMeta = {
      title: herL('Memory'),
      about: herL('What each assistant remembers about you and your work'),
      color: '#E84F8C',
    };
    return m;
  }
  const fallback: StorageCategoryMeta = {
    title: herL('Settings and Other'),
    about: herL('Settings, skills, routines and the rest'),
    color: '#3B9652',
  };
  return fallback;
}

// --- Shared Sub-Page Header Bar (Symmetric 40x40vp Circular Back & Action/Spacer) ---

@Component
struct HerSubPageHeader {
  @Prop title: string = '';
  @Prop subtitle: string = '';
  @Prop trailingLabel: string = '';
  @Prop trailingIcon: string = '';
  @Prop trailingActive: boolean = false;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;
  onBack: () => void = () => {
    AppStore.instance.popRoute();
  };
  onTrailing: () => void = () => {};

  build() {
    Stack({ alignContent: Alignment.Center }) {
      if (this.title.length > 0 || this.subtitle.length > 0) {
        Column({ space: 1 }) {
          if (this.title.length > 0) {
            Text(this.title)
              .fontSize(16.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          if (this.subtitle.length > 0) {
            Text(this.subtitle)
              .fontSize(11.5)
              .fontColor(this.palette.inkSecondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }
        .constraintSize({ maxWidth: '56%' })
        .alignItems(HorizontalAlign.Center)
      }

      Row() {
        Row() {
          HermeshSymbol({
            name: 'chevron.left',
            sizeVp: 18,
            color: this.palette.ink,
          })
        }
        .width(40)
        .height(40)
        .backgroundColor(this.palette.surface)
        .borderRadius(20)
        .border({ width: 0.5, color: this.palette.border })
        .justifyContent(FlexAlign.Center)
        .alignItems(VerticalAlign.Center)
        .accessibilityText(L('Back'))
        .onClick(() => {
          triggerLightHaptic();
          this.onBack();
        })

        Blank()

        if (this.trailingIcon.length === 0 && this.trailingLabel.length === 0) {
          Row().width(40).height(40)
        } else if (this.trailingIcon.length > 0 && this.trailingLabel.length === 0) {
          Row() {
            HermeshSymbol({
              name: this.trailingIcon,
              sizeVp: 17,
              color: this.trailingActive ? '#FFFFFF' : this.palette.ink,
            })
          }
          .width(40)
          .height(40)
          .backgroundColor(this.trailingActive ? this.palette.brandAccent : this.palette.surface)
          .borderRadius(20)
          .border({
            width: 0.5,
            color: this.trailingActive ? this.palette.brandAccent : this.palette.border,
          })
          .justifyContent(FlexAlign.Center)
          .alignItems(VerticalAlign.Center)
          .onClick(() => {
            triggerLightHaptic();
            this.onTrailing();
          })
        } else if (this.trailingIcon.length > 0 && this.trailingLabel.length > 0) {
          Row({ space: 6 }) {
            HermeshSymbol({
              name: this.trailingIcon,
              sizeVp: 15,
              color: this.trailingActive ? '#FFFFFF' : this.palette.ink,
            })
            Text(this.trailingLabel)
              .fontSize(13)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.trailingActive ? '#FFFFFF' : this.palette.ink)
              .maxLines(1)
          }
          .height(40)
          .padding({ left: 13, right: 14 })
          .backgroundColor(this.trailingActive ? this.palette.brandAccent : this.palette.surface)
          .borderRadius(20)
          .border({
            width: 0.5,
            color: this.trailingActive ? this.palette.brandAccent : this.palette.border,
          })
          .justifyContent(FlexAlign.Center)
          .alignItems(VerticalAlign.Center)
          .onClick(() => {
            triggerLightHaptic();
            this.onTrailing();
          })
        } else {
          Row() {
            Text(this.trailingLabel)
              .fontSize(13)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.accentText)
              .maxLines(1)
          }
          .height(40)
          .constraintSize({ minWidth: 40 })
          .padding({ left: 13, right: 13 })
          .backgroundColor(this.palette.surface)
          .borderRadius(20)
          .border({ width: 0.5, color: this.palette.border })
          .justifyContent(FlexAlign.Center)
          .alignItems(VerticalAlign.Center)
          .onClick(() => {
            triggerLightHaptic();
            this.onTrailing();
          })
        }
      }
      .width('100%')
    }
    .width('100%')
    .padding({ left: 16, right: 16, top: 8, bottom: 10 })
    .backgroundColor(this.palette.bg)
    .border({
      width: { bottom: this.title.length > 0 ? 0.5 : 0 },
      color: this.palette.borderSubtle,
    })
  }
}

// --- Animated 8-Bar Equalizer (`StepBeat`) for Active Agents ---

const STEP_BEAT_HEIGHTS: Array<number> = [8, 12, 8, 16, 11, 8, 16, 12, 16, 11, 8, 14];

@Component
struct HerStepBeatView {
  @Prop count: number = 1;
  @Prop accentHex: string = '#3D5BFF';
  @State beatFactor: number = 1.0;

  private beatTimer: number = -1;
  private startMs: number = 0;

  aboutToAppear(): void {
    this.startMs = Date.now();
    this.beatTimer = setInterval(() => {
      const elapsedSec: number = (Date.now() - this.startMs) / 1000.0;
      // 1.8s period sinusoidal pulse between 0.45 and 1.0 matching iOS StepBeat
      const wave: number = (1.0 + Math.cos((2.0 * Math.PI * elapsedSec) / 1.8)) / 2.0;
      this.beatFactor = 0.45 + 0.55 * wave;
    }, 90);
  }

  aboutToDisappear(): void {
    if (this.beatTimer >= 0) {
      clearInterval(this.beatTimer);
      this.beatTimer = -1;
    }
  }

  private barIndices(): Array<number> {
    const n: number = Math.min(Math.max(this.count, 1), 8);
    const out: Array<number> = [];
    for (let i = 0; i < n; i++) {
      out.push(i);
    }
    return out;
  }

  private barHeight(idx: number): number {
    const n: number = Math.min(Math.max(this.count, 1), 8);
    const baseIdx: number =
      (((this.count - n + idx) % STEP_BEAT_HEIGHTS.length) + STEP_BEAT_HEIGHTS.length) %
      STEP_BEAT_HEIGHTS.length;
    const base: number = STEP_BEAT_HEIGHTS[baseIdx];
    if (idx === n - 1) {
      return Math.max(4, Math.round(base * this.beatFactor));
    }
    return base;
  }

  private isLastBar(idx: number): boolean {
    const n: number = Math.min(Math.max(this.count, 1), 8);
    return idx === n - 1;
  }

  build() {
    Row({ space: 3 }) {
      ForEach(
        this.barIndices(),
        (idx: number) => {
          Row()
            .width(4)
            .height(this.barHeight(idx))
            .borderRadius(2)
            .backgroundColor(this.accentHex)
            .opacity(this.isLastBar(idx) ? 1.0 : 0.34)
        },
        (idx: number) => `sb-${idx}-${this.isLastBar(idx) ? this.barHeight(idx) : idx}`
      )
    }
    .height(18)
    .alignItems(VerticalAlign.Bottom)
  }
}

// --- Inline Sub-Agent Approval Panel (`ProgressAgent`) ---

@Component
struct HerInlineApprovalPanelView {
  @Prop approval: HerApprovalCardDto = {
    callId: '',
    agentId: '',
    agentName: '',
    toolName: '',
    question: '',
    reason: '',
    previewKind: '',
    previewText: '',
    diffLines: [],
    moreLines: 0,
    canAlwaysAllow: false,
    alwaysAllowNote: '',
    canFullAccess: false,
    canOpenLiveBrowser: false,
    liveBrowserTab: '',
  };
  @Prop machineId: string = '';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State selectedScope: string = 'once';
  @State submitting: boolean = false;

  private effectiveScope(): string {
    if (this.selectedScope === 'always' && !this.approval.canAlwaysAllow) return 'once';
    if (this.selectedScope === 'fullAccess' && (!this.approval.canFullAccess || AppStore.instance.isDemo)) {
      return 'once';
    }
    return this.selectedScope;
  }

  private primaryLabel(): string {
    const sc: string = this.effectiveScope();
    if (sc === 'always') return herL('Always Allow');
    if (sc === 'fullAccess') return herL('Turn On Full Access & Allow');
    return herL('Allow Once');
  }

  private scopeHint(): string {
    const sc: string = this.effectiveScope();
    if (sc === 'always') return this.approval.alwaysAllowNote;
    if (sc === 'fullAccess') return herL('Her, sub-agents, and routines will act without asking.');
    return herL('Allow this once and ask again next time.');
  }

  private async submitDecision(scope: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.submitting) return;
    this.submitting = true;
    triggerLightHaptic();
    try {
      await eng.her.decideApproval(scope);
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.submitting = false;
    }
  }

  build() {
    Column({ space: 10 }) {
      Row({ space: 8 }) {
        HermeshMarkView({
          sizeVp: 20,
          isDark: this.palette.isDark,
        })
        Text(this.approval.question)
          .fontSize(14.5)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .layoutWeight(1)
          .maxLines(2)
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      if (this.approval.reason.length > 0) {
        Text(this.approval.reason)
          .fontSize(12.5)
          .fontColor(this.palette.inkSecondary)
          .width('100%')
      }

      if (this.approval.previewKind === 'diff' || this.approval.previewText.length > 0) {
        Scroll() {
          Column({ space: 2 }) {
            if (this.approval.previewKind === 'diff') {
              ForEach(
                this.approval.diffLines,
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
                (_dl: HerApprovalDiffLineDto, dIdx: number) => `iap-dl-${dIdx}`
              )
            } else if (this.approval.previewText.length > 0) {
              if (this.approval.previewKind === 'args') {
                Text(this.approval.previewText)
                  .fontSize(12)
                  .fontColor(this.palette.ink)
              } else {
                Text(this.approval.previewText)
                  .fontSize(12)
                  .fontFamily('monospace')
                  .fontColor(this.palette.ink)
              }
            }
            if (this.approval.moreLines > 0) {
              Text(L('%lld more lines', this.approval.moreLines))
                .fontSize(11.5)
                .fontColor(this.palette.inkTertiary)
            }
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }
        .align(Alignment.Top)
        .width('100%')
        .constraintSize({ maxHeight: 132 })
        .padding(10)
        .backgroundColor(this.palette.surfaceCode)
        .borderRadius(12)
        .border({ width: 0.5, color: this.palette.border })
      }

      Row({ space: 6 }) {
        this.renderScopeOption('once', L('Once'))
        if (this.approval.canAlwaysAllow) {
          this.renderScopeOption('always', L('Always'))
        }
        if (this.approval.canFullAccess && !AppStore.instance.isDemo) {
          this.renderScopeOption('fullAccess', L('Full Access'))
        }
      }
      .width('100%')
      .padding(3)
      .backgroundColor(this.palette.surfaceElevated)
      .borderRadius(12)

      Text(this.scopeHint())
        .fontSize(11.5)
        .fontColor(this.effectiveScope() === 'fullAccess' ? this.palette.warning : this.palette.inkSecondary)
        .width('100%')

      if (this.approval.canOpenLiveBrowser) {
        Button(herL('Open Remote Page'))
          .width('100%')
          .height(38)
          .fontSize(13.5)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(12)
          .onClick(() => {
            triggerLightHaptic();
            const r: AppRouteEntry = createRouteEntry('HerBrowser', this.approval.liveBrowserTab, this.machineId);
            r.extra = 'live';
            r.path = this.approval.question;
            AppStore.instance.pushRoute(r);
          })
      }

      Button(this.primaryLabel())
        .width('100%')
        .height(40)
        .fontSize(14)
        .fontWeight(FontWeight.Bold)
        .enabled(!this.submitting)
        .backgroundColor(this.effectiveScope() === 'fullAccess' ? this.palette.warning : this.palette.brandAccent)
        .fontColor('#FFFFFF')
        .borderRadius(14)
        .onClick(() => {
          this.submitDecision(this.effectiveScope());
        })

      Text(L('Deny'))
        .fontSize(13.5)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.palette.danger)
        .textAlign(TextAlign.Center)
        .width('100%')
        .padding({ top: 4, bottom: 2 })
        .onClick(() => {
          this.submitDecision('deny');
        })
    }
    .width('100%')
    .padding(14)
    .backgroundColor(this.palette.surface)
    .border({ width: { top: 0.5 }, color: this.palette.border })
  }

  @Builder
  renderScopeOption(scopeId: string, label: string) {
    Row() {
      Text(label)
        .fontSize(12.5)
        .fontWeight(this.effectiveScope() === scopeId ? FontWeight.Bold : FontWeight.Regular)
        .fontColor(this.effectiveScope() === scopeId ? this.palette.ink : this.palette.inkSecondary)
    }
    .layoutWeight(1)
    .height(30)
    .borderRadius(9)
    .backgroundColor(this.effectiveScope() === scopeId ? this.palette.surface : 'transparent')
    .justifyContent(FlexAlign.Center)
    .onClick(() => {
      this.selectedScope = scopeId;
    })
  }
}

// --- Shared Step List Renderer (`ProgressAgent` & `RoutineRun`, Thinking Expanded by Default) ---

@Component
struct HerStepsListView {
  @Prop steps: Array<HerStepRowDto> = [];
  @Prop palette: HermeshPalette = LIGHT_PALETTE;
  @State toggledKeys: Array<string> = [];

  private isExpanded(step: HerStepRowDto): boolean {
    const toggled: boolean = this.toggledKeys.includes(step.key);
    return step.kind === 'thinking' ? !toggled : toggled;
  }

  private toggleKey(key: string): void {
    if (this.toggledKeys.includes(key)) {
      this.toggledKeys = this.toggledKeys.filter((k: string) => k !== key);
    } else {
      const next = this.toggledKeys.slice();
      next.push(key);
      this.toggledKeys = next;
    }
  }

  private isShellToolStep(step: HerStepRowDto): boolean {
    const low: string = step.title.trim().toLowerCase();
    return (
      low === 'bash' ||
      low === 'shell' ||
      low === 'sh' ||
      low === 'zsh' ||
      low === 'command' ||
      low === 'execute' ||
      low === 'terminal' ||
      low === L('Running').toLowerCase()
    );
  }

  build() {
    Column({ space: 8 }) {
      ForEach(
        this.steps,
        (step: HerStepRowDto) => {
          if (step.kind === 'text') {
            Column() {
              MarkdownView({
                markdown: step.detail,
                streaming: step.live,
                palette: this.palette,
              })
            }
            .width('100%')
            .padding(12)
            .backgroundColor(this.palette.surface)
            .borderRadius(14)
            .border({ width: 0.5, color: this.palette.border })
          } else if (step.kind === 'workSummary') {
            Row({ space: 6 }) {
              HermeshSymbol({
                name: 'gearshape',
                sizeVp: 13,
                color: this.palette.inkTertiary,
              })
              Text(step.title)
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .layoutWeight(1)
            }
            .width('100%')
            .padding({ left: 8, right: 8, top: 4, bottom: 2 })
            .alignItems(VerticalAlign.Center)
          } else if (step.kind === 'thinking') {
            Column({ space: 4 }) {
              Row({ space: 6 }) {
                HermeshSymbol({
                  name: this.isExpanded(step) ? 'chevron.down' : 'chevron.right',
                  sizeVp: 12,
                  color: this.palette.inkTertiary,
                })
                Text(step.title.length > 0 ? step.title : herL('Thinking'))
                  .fontSize(13)
                  .fontColor(this.palette.inkSecondary)
                  .layoutWeight(1)
              }
              .width('100%')
              .alignItems(VerticalAlign.Center)
              .onClick(() => {
                this.toggleKey(step.key);
              })

              if (this.isExpanded(step) && step.detail.length > 0) {
                Text(step.detail)
                  .fontSize(12.5)
                  .fontColor(this.palette.inkSecondary)
                  .copyOption(CopyOptions.LocalDevice)
                  .width('100%')
                  .padding({ left: 18, top: 2 })
              }
            }
            .width('100%')
            .padding({ left: 10, right: 10, top: 8, bottom: 8 })
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(10)
          } else if (step.kind === 'tool') {
            Column({ space: 6 }) {
              Row({ space: 8 }) {
                HermeshSymbol({
                  name: this.isExpanded(step) ? 'chevron.down' : 'chevron.right',
                  sizeVp: 12,
                  color: this.palette.inkTertiary,
                })
                Text(step.title)
                  .fontSize(13)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
                if (this.isShellToolStep(step)) {
                  Text(step.detail)
                    .fontSize(12)
                    .fontFamily('monospace')
                    .fontColor(this.palette.inkSecondary)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                    .layoutWeight(1)
                } else {
                  Text(step.detail)
                    .fontSize(12)
                    .fontColor(this.palette.inkSecondary)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                    .layoutWeight(1)
                }
                if (step.live) {
                  LoadingProgress().width(14).height(14).color(this.palette.brandAccent)
                }
              }
              .width('100%')
              .alignItems(VerticalAlign.Center)
              .onClick(() => {
                this.toggleKey(step.key);
              })

              if (this.isExpanded(step)) {
                if (step.inputText.length > 0) {
                  Text(step.inputText)
                    .fontSize(11.5)
                    .fontFamily('monospace')
                    .fontColor(this.palette.ink)
                    .copyOption(CopyOptions.LocalDevice)
                    .width('100%')
                    .padding(8)
                    .backgroundColor(this.palette.surfaceCode)
                    .borderRadius(8)
                }
                if (step.outputText.length > 0) {
                  Text(step.outputText)
                    .fontSize(11.5)
                    .fontFamily('monospace')
                    .fontColor(this.palette.inkSecondary)
                    .copyOption(CopyOptions.LocalDevice)
                    .width('100%')
                    .padding(8)
                    .backgroundColor(this.palette.surfaceCode)
                    .borderRadius(8)
                }
              }
            }
            .width('100%')
            .padding(10)
            .backgroundColor(this.palette.surface)
            .borderRadius(12)
            .border({ width: 0.5, color: this.palette.border })
          } else if (step.kind === 'end') {
            Row({ space: 6 }) {
              HermeshSymbol({
                name: step.state === 'failed' ? 'exclamationmark.triangle.fill' : 'checkmark.circle.fill',
                sizeVp: 14,
                color: step.state === 'failed' ? this.palette.danger : this.palette.success,
              })
              Text(step.detail.length > 0 ? step.detail : step.title)
                .fontSize(12.5)
                .fontColor(step.state === 'failed' ? this.palette.danger : this.palette.inkSecondary)
            }
            .width('100%')
            .padding(8)
            .alignItems(VerticalAlign.Center)
          }
        },
        (step: HerStepRowDto) => `${step.key}-${step.state}-${this.isExpanded(step) ? '1' : '0'}`
      )
    }
    .width('100%')
  }
}

// --- 1 & 2. `Progress` & `ProgressAgent` Pages ---

@Component
struct HerProgressPageView {
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;
  @State selectedOriginPost: HerProgressPostDto | null = null;
  @State nowTick: number = Date.now();

  private liveTimer: number = -1;

  aboutToAppear(): void {
    this.nowTick = Date.now();
    this.liveTimer = setInterval(() => {
      this.nowTick = Date.now();
    }, 1000);
  }

  aboutToDisappear(): void {
    if (this.liveTimer >= 0) {
      clearInterval(this.liveTimer);
      this.liveTimer = -1;
    }
  }

  private allPosts(): Array<HerProgressPostDto> {
    // Reference this.nowTick so active elapsed durations tick live every second
    const tick: number = this.nowTick;
    const eng = AppStore.instance.getEngine();
    if (eng === null || tick < 0) return [];
    return eng.her.getProgressPosts();
  }

  private bucketPosts(bucket: string): Array<HerProgressPostDto> {
    return this.allPosts().filter((p: HerProgressPostDto) => p.bucket === bucket);
  }

  private isPostActive(post: HerProgressPostDto): boolean {
    return post.state === 'running' || post.state === 'starting' || post.state === 'waiting';
  }

  private postTimeText(post: HerProgressPostDto): string {
    if (this.isPostActive(post)) {
      return formatDurationMs(post.elapsedMs);
    }
    const endedMs: number = getAgentEndedTimestampMs(post);
    return formatRelativeAgoMs(endedMs, this.nowTick, post.elapsedMs);
  }

  private postTimeColor(post: HerProgressPostDto): string {
    if (post.state === 'running' || post.state === 'starting') {
      return this.palette.brandAccent;
    }
    if (post.state === 'waiting') {
      return this.palette.inkSecondary;
    }
    return this.palette.inkTertiary;
  }

  private siblingPosts(post: HerProgressPostDto): Array<HerProgressPostDto> {
    if (post.groupKey.length === 0 || post.groupKey === 'earlier') return [];
    return this.allPosts().filter((p: HerProgressPostDto) => p.groupKey === post.groupKey);
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title: herL('Progress'),
          palette: this.palette,
        })

        Scroll() {
          Column({ space: 18 }) {
            if (this.allPosts().length === 0) {
              Column({ space: 10 }) {
                HerAvatarView({
                  sizeVp: 56,
                  busy: false,
                  asleep: this.herState.statusPhase === 'offline',
                  greet: false,
                })
                Text(herL('No work sent out yet'))
                  .fontSize(17)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.ink)
                Text(herL('Give Her something to do: each part she sends out shows up here.'))
                  .fontSize(13.5)
                  .fontColor(this.palette.inkSecondary)
                  .textAlign(TextAlign.Center)
              }
              .width('100%')
              .padding({ left: 28, right: 28, top: 64, bottom: 32 })
              .alignItems(HorizontalAlign.Center)
            } else {
              if (this.bucketPosts('needsYou').length > 0) {
                this.renderBucketSection(herL('Needs you'), 'needsYou')
              }
              if (this.bucketPosts('now').length > 0) {
                this.renderBucketSection(herL('Now'), 'now')
              }
              if (this.bucketPosts('earlier').length > 0) {
                this.renderBucketSection(L('Earlier'), 'earlier')
              }
            }

            if (this.herState.hasMoreHistory) {
              Button(herL('Earlier Work'))
                .height(38)
                .fontSize(13.5)
                .backgroundColor(this.palette.surface)
                .fontColor(this.palette.accentText)
                .borderRadius(19)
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
          .padding(16)
        }
        .align(Alignment.Top)
        .layoutWeight(1)
        .width('100%')
      }
      .width('100%')
      .height('100%')

      if (this.selectedOriginPost !== null) {
        this.renderOriginModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderBucketSection(heading: string, bucketKey: string) {
    Column({ space: 10 }) {
      Text(heading)
        .fontSize(13)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.inkSecondary)
        .padding({ left: 4 })

      ForEach(
        this.bucketPosts(bucketKey),
        (post: HerProgressPostDto) => {
          Column({ space: 10 }) {
            Row({ space: 8 }) {
              if (post.state === 'waiting' || post.state === 'failed') {
                Row()
                  .width(8)
                  .height(8)
                  .borderRadius(4)
                  .backgroundColor(
                    post.state === 'waiting' ? this.palette.indicatorOrange : this.palette.danger
                  )
              }
              Text(post.title)
                .fontSize(15.5)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
                .layoutWeight(1)
                .maxLines(2)
              Text(post.stateLabel)
                .fontSize(12)
                .fontColor(
                  post.state === 'waiting'
                    ? this.palette.indicatorOrange
                    : post.state === 'failed'
                      ? this.palette.danger
                      : post.state === 'running' || post.state === 'starting'
                        ? this.palette.brandAccent
                        : this.palette.inkSecondary
                )
            }
            .width('100%')

            if (post.summaryLine.length > 0) {
              Text(post.summaryLine)
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
                .maxLines(4)
                .width('100%')
            }

            if (post.state === 'starting') {
              Row({ space: 10 }) {
                HerStepBeatView({
                  count: 1,
                  accentHex: this.palette.brandAccent,
                })
                Text(herL('Starting…'))
                  .fontSize(13)
                  .fontColor(this.palette.inkSecondary)
                  .layoutWeight(1)
              }
              .width('100%')
              .padding({ left: 12, right: 12, top: 10, bottom: 10 })
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(14)
            } else if (post.state === 'running') {
              Row({ space: 12 }) {
                HerStepBeatView({
                  count: post.callsCount,
                  accentHex: this.palette.brandAccent,
                })
                if (post.currentToolVerb.length > 0 || post.currentToolTarget.length > 0) {
                  Row({ space: 6 }) {
                    Text(progressToolVerbLabel(post.currentToolVerb))
                      .fontSize(12.5)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.inkSecondary)
                    Text(post.currentToolTarget)
                      .fontSize(12)
                      .fontFamily(post.currentToolVerb === 'execute' ? 'monospace' : 'sans-serif')
                      .fontColor(this.palette.ink)
                      .maxLines(1)
                      .layoutWeight(1)
                  }
                  .layoutWeight(1)
                } else {
                  Text(herL('Thinking about the next step'))
                    .fontSize(13)
                    .fontColor(this.palette.inkSecondary)
                    .layoutWeight(1)
                }
              }
              .width('100%')
              .padding({ left: 12, right: 12, top: 10, bottom: 10 })
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(14)
            } else if (post.state === 'waiting') {
              Row({ space: 8 }) {
                Text(herL('Needs your approval'))
                  .fontSize(13)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.indicatorOrange)
                  .layoutWeight(1)
                Text(herL('Review'))
                  .fontSize(12.5)
                  .fontWeight(FontWeight.Bold)
                  .fontColor('#FFFFFF')
                  .backgroundColor(this.palette.brandAccent)
                  .borderRadius(12)
                  .padding({ left: 11, right: 11, top: 5, bottom: 5 })
              }
              .width('100%')
              .padding({ left: 12, right: 12, top: 10, bottom: 10 })
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(14)
              .alignItems(VerticalAlign.Center)
            } else if (post.state === 'done' && post.editedFiles.length > 0) {
              Row({ space: 8 }) {
                SessionFileIconView({
                  name: post.editedFiles[0],
                  isDir: false,
                  sizeVp: 16,
                  isDark: this.palette.isDark,
                })
                Text(post.editedFiles[0])
                  .fontSize(12.5)
                  .fontColor(this.palette.ink)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .layoutWeight(1)
                if (post.editedFiles.length > 1) {
                  Text(L('%lld files', post.editedFiles.length))
                    .fontSize(12)
                    .fontColor(this.palette.inkSecondary)
                }
              }
              .width('100%')
              .padding({ left: 12, right: 12, top: 10, bottom: 10 })
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(14)
              .alignItems(VerticalAlign.Center)
            }

            Row({ space: 8 }) {
              Text(this.postTimeText(post))
                .fontSize(12)
                .fontWeight(post.state === 'running' || post.state === 'starting' ? FontWeight.Medium : FontWeight.Regular)
                .fontColor(this.postTimeColor(post))
              if (post.tokensLabel.length > 0) {
                Text(`· ${post.tokensLabel}`)
                  .fontSize(12)
                  .fontColor(this.palette.inkTertiary)
              }
              Blank()
              Row() {
                HermeshSymbol({
                  name: 'info.circle',
                  sizeVp: 17,
                  color: this.palette.inkSecondary,
                })
              }
              .width(34)
              .height(34)
              .borderRadius(17)
              .justifyContent(FlexAlign.Center)
              .alignItems(VerticalAlign.Center)
              .enabled(post.originKind !== 'earlier' || post.originSaid.length > 0)
              .opacity(post.originKind !== 'earlier' || post.originSaid.length > 0 ? 1.0 : 0.35)
              .onClick(() => {
                triggerLightHaptic();
                this.selectedOriginPost = post;
              })
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)
          }
          .width('100%')
          .padding(14)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })
          .onClick(() => {
            if (post.canOpen && post.agentId.length > 0) {
              triggerLightHaptic();
              AppStore.instance.pushRoute(createRouteEntry('ProgressAgent', post.agentId));
            }
          })
        },
        (post: HerProgressPostDto) => `${post.id}-${post.state}-${post.callsCount}-${this.postTimeText(post)}`
      )
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderOriginModal() {
    if (this.selectedOriginPost !== null) {
      Stack({ alignContent: Alignment.Bottom }) {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor('#66000000')
          .onClick(() => {
            this.selectedOriginPost = null;
          })

        Column({ space: 14 }) {
          Row() {
            Text(
              this.selectedOriginPost.originKind === 'user'
                ? herL('What you said')
                : herL('What set it off')
            )
              .fontSize(16.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            Blank()
            Text(L('Close'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 8, right: 4, top: 4, bottom: 4 })
              .onClick(() => {
                this.selectedOriginPost = null;
              })
          }
          .width('100%')

          Scroll() {
            Column({ space: 12 }) {
              if (this.selectedOriginPost.originKind === 'user') {
                // Owner chat bubble right-aligned in palette.bubble
                Row() {
                  Blank()
                  Text(this.selectedOriginPost.originLabel)
                    .fontSize(14.5)
                    .lineHeight(20)
                    .fontColor(this.palette.bubbleText)
                    .copyOption(CopyOptions.LocalDevice)
                    .padding({ left: 15, right: 15, top: 10, bottom: 10 })
                    .backgroundColor(this.palette.bubble)
                    .borderRadius(20)
                    .constraintSize({ maxWidth: '84%' })
                }
                .width('100%')
              } else {
                Row({ space: 8 }) {
                  HermeshSymbol({
                    name: 'clock',
                    sizeVp: 15,
                    color: this.palette.inkSecondary,
                  })
                  Text(
                    this.selectedOriginPost.originKind === 'routine'
                      ? `${herL('Scheduled Task')} · ${this.selectedOriginPost.originLabel}`
                      : this.selectedOriginPost.originLabel
                  )
                    .fontSize(13.5)
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)
                }
                .width('100%')
                .padding(12)
                .backgroundColor(this.palette.surfaceElevated)
                .borderRadius(14)
                .alignItems(VerticalAlign.Center)
              }

              if (this.selectedOriginPost.originSaid.length > 0) {
                // Her reply bubble left-aligned with HerAvatarView
                Row({ space: 8 }) {
                  HerAvatarView({
                    sizeVp: 26,
                    busy: false,
                    asleep: false,
                    greet: false,
                  })
                  Text(this.selectedOriginPost.originSaid)
                    .fontSize(14)
                    .lineHeight(20)
                    .fontColor(this.palette.ink)
                    .copyOption(CopyOptions.LocalDevice)
                    .padding({ left: 15, right: 15, top: 10, bottom: 10 })
                    .backgroundColor(this.palette.surfaceElevated)
                    .borderRadius(20)
                    .constraintSize({ maxWidth: '80%' })
                }
                .width('100%')
                .alignItems(VerticalAlign.Bottom)
              }

              if (this.siblingPosts(this.selectedOriginPost).length > 1) {
                Column({ space: 6 }) {
                  Text(herL('This sent out %lld', this.siblingPosts(this.selectedOriginPost).length))
                    .fontSize(12)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.inkSecondary)
                    .padding({ left: 4, top: 4 })

                  Column() {
                    ForEach(
                      this.siblingPosts(this.selectedOriginPost),
                      (sib: HerProgressPostDto, idx: number) => {
                        Column() {
                          if (idx > 0) {
                            Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 12 })
                          }
                          Row({ space: 10 }) {
                            if (sib.state === 'waiting' || sib.state === 'failed') {
                              Row()
                                .width(8)
                                .height(8)
                                .borderRadius(4)
                                .backgroundColor(
                                  sib.state === 'waiting' ? this.palette.indicatorOrange : this.palette.danger
                                )
                            } else if (sib.state === 'done') {
                              HermeshSymbol({
                                name: 'checkmark',
                                sizeVp: 13,
                                color: this.palette.success,
                              })
                            } else {
                              Row()
                                .width(8)
                                .height(8)
                                .borderRadius(4)
                                .backgroundColor(this.palette.brandAccent)
                            }

                            Column({ space: 1 }) {
                              Text(sib.title)
                                .fontSize(14)
                                .fontWeight(
                                  sib.id === this.selectedOriginPost?.id ? FontWeight.Bold : FontWeight.Regular
                                )
                                .fontColor(this.palette.ink)
                                .maxLines(1)
                              Text(sib.stateLabel)
                                .fontSize(11.5)
                                .fontColor(this.palette.inkSecondary)
                            }
                            .layoutWeight(1)
                            .alignItems(HorizontalAlign.Start)

                            if (sib.id === this.selectedOriginPost?.id) {
                              Text(herL('Here'))
                                .fontSize(11)
                                .fontColor(this.palette.inkSecondary)
                                .padding({ left: 8, right: 8, top: 2, bottom: 2 })
                                .backgroundColor(this.palette.surface)
                                .borderRadius(10)
                            } else {
                              HermeshSymbol({
                                name: 'chevron.right',
                                sizeVp: 13,
                                color: this.palette.inkTertiary,
                              })
                            }
                          }
                          .width('100%')
                          .padding(12)
                          .onClick(() => {
                            if (sib.id !== this.selectedOriginPost?.id && sib.canOpen && sib.agentId.length > 0) {
                              this.selectedOriginPost = null;
                              AppStore.instance.pushRoute(createRouteEntry('ProgressAgent', sib.agentId));
                            }
                          })
                        }
                      },
                      (sib: HerProgressPostDto) => `sib-${sib.id}-${sib.state}`
                    )
                  }
                  .width('100%')
                  .backgroundColor(this.palette.surfaceElevated)
                  .borderRadius(18)
                }
                .width('100%')
                .alignItems(HorizontalAlign.Start)
              }

              Button(herL('Open the Conversation'))
                .width('100%')
                .height(40)
                .fontSize(14)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(20)
                .onClick(() => {
                  this.selectedOriginPost = null;
                  AppStore.instance.openRoot('Her');
                })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }
          .align(Alignment.Top)
          .constraintSize({ maxHeight: 440 })
        }
        .width('100%')
        .constraintSize({ maxWidth: 540 })
        .padding(20)
        .backgroundColor(this.palette.surface)
        .borderRadius({ topLeft: 24, topRight: 24 })
      }
      .width('100%')
      .height('100%')
    }
  }
}

function emptyProgressAgentDetail(): HerProgressAgentDetailDto {
  const d: HerProgressAgentDetailDto = {
    agentId: '',
    callId: '',
    title: '',
    state: 'done',
    stateLabel: '',
    brief: '',
    callsCount: 0,
    tokensCount: 0,
    tokensLabel: '',
    elapsedMs: 0,
    originLabel: '',
    hasEarlierSteps: false,
    loadingEarlierSteps: false,
    canStop: false,
    errorMessage: '',
    steps: [],
  };
  return d;
}

@Component
struct HerProgressAgentPageView {
  @Prop agentId: string = '';
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;
  @State infoOpen: boolean = false;
  @State originOpen: boolean = false;
  @State stopping: boolean = false;
  @State nowTick: number = Date.now();

  private liveTimer: number = -1;

  aboutToAppear(): void {
    this.nowTick = Date.now();
    this.liveTimer = setInterval(() => {
      this.nowTick = Date.now();
    }, 1000);
  }

  aboutToDisappear(): void {
    if (this.liveTimer >= 0) {
      clearInterval(this.liveTimer);
      this.liveTimer = -1;
    }
  }

  private detail(): HerProgressAgentDetailDto | null {
    const tick: number = this.nowTick;
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.agentId.length === 0 || tick < 0) return null;
    return eng.her.getProgressAgentDetail(this.agentId);
  }

  private safeDetail(): HerProgressAgentDetailDto {
    return this.detail() ?? emptyProgressAgentDetail();
  }

  private matchingPost(): HerProgressPostDto | null {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.agentId.length === 0) return null;
    const posts: Array<HerProgressPostDto> = eng.her.getProgressPosts();
    for (let i = 0; i < posts.length; i++) {
      if (posts[i].agentId === this.agentId) return posts[i];
    }
    return null;
  }

  private hasMyPendingApproval(): boolean {
    return (
      this.herState.pendingApproval !== null &&
      this.agentId.length > 0 &&
      this.herState.pendingApproval.agentId === this.agentId
    );
  }

  private isAgentActive(d: HerProgressAgentDetailDto): boolean {
    return d.state === 'running' || d.state === 'starting' || d.canStop;
  }

  private async stopAgent(): Promise<void> {
    const d: HerProgressAgentDetailDto | null = this.detail();
    const eng = AppStore.instance.getEngine();
    if (eng === null || d === null || this.stopping) return;
    this.stopping = true;
    triggerLightHaptic();
    try {
      await eng.her.stopSubAgent(d.agentId);
      AppStore.instance.showToast(herL('Asked “%@” to stop', d.title));
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.stopping = false;
    }
  }

  build() {
    Stack() {
      this.renderBody()
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderBody() {
    if (this.detail() === null) {
      Column() {
        HerSubPageHeader({
          title: herL('Progress'),
          palette: this.palette,
        })
        Column({ space: 10 }) {
          HermeshSymbol({
            name: 'clock',
            sizeVp: 34,
            color: this.palette.inkTertiary,
          })
          Text(herL('This record is gone'))
            .fontSize(16)
            .fontColor(this.palette.inkSecondary)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
      }
      .width('100%')
      .height('100%')
    } else {
      Stack() {
        Column() {
          HerSubPageHeader({
            title: this.safeDetail().title,
            subtitle: herL('Sub-agent · %@', this.safeDetail().stateLabel),
            trailingIcon: 'info.circle',
            palette: this.palette,
            onTrailing: () => {
              this.infoOpen = true;
            },
          })

          Scroll() {
            Column({ space: 12 }) {
              if (this.safeDetail().brief.length > 0) {
                // Right-aligned prompt bubble in this.palette.bubble matching iOS PromptBubble
                Row() {
                  Blank()
                  Column({ space: 4 }) {
                    Row({ space: 5 }) {
                      HerAvatarView({
                        sizeVp: 16,
                        busy: false,
                        asleep: false,
                        greet: false,
                      })
                      Text(this.herState.botName)
                        .fontSize(11.5)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.palette.inkSecondary)
                    }
                    Text(this.safeDetail().brief)
                      .fontSize(14.5)
                      .lineHeight(20)
                      .fontColor(this.palette.bubbleText)
                      .copyOption(CopyOptions.LocalDevice)
                      .padding({ left: 15, right: 15, top: 10, bottom: 10 })
                      .backgroundColor(this.palette.bubble)
                      .borderRadius(20)
                  }
                  .constraintSize({ maxWidth: '86%' })
                  .alignItems(HorizontalAlign.End)
                }
                .width('100%')
              }

              if (this.safeDetail().hasEarlierSteps) {
                Button(this.safeDetail().loadingEarlierSteps ? herL('Checking…') : herL('Earlier Steps'))
                  .height(34)
                  .fontSize(12.5)
                  .backgroundColor(this.palette.surface)
                  .fontColor(this.palette.accentText)
                  .borderRadius(17)
                  .border({ width: 0.5, color: this.palette.border })
                  .onClick(() => {
                    const eng = AppStore.instance.getEngine();
                    const cur = this.detail();
                    if (eng !== null && cur !== null) {
                      eng.her.loadEarlierHistory(cur.agentId);
                    }
                  })
              }

              HerStepsListView({
                steps: this.safeDetail().steps,
                palette: this.palette,
              })

              if (this.safeDetail().state === 'waiting' && !this.hasMyPendingApproval()) {
                Text(herL('Another approval is ahead of this one; it shows here when its turn comes.'))
                  .fontSize(12.5)
                  .fontColor(this.palette.inkSecondary)
                  .textAlign(TextAlign.Center)
                  .width('100%')
                  .padding(10)
              } else if (this.safeDetail().state === 'failed') {
                Column({ space: 6 }) {
                  Row({ space: 6 }) {
                    Row().width(8).height(8).borderRadius(4).backgroundColor(this.palette.danger)
                    Text(herL('It failed, and stopped here'))
                      .fontSize(13)
                      .fontWeight(FontWeight.Bold)
                      .fontColor(this.palette.danger)
                  }
                  if (this.safeDetail().errorMessage.length > 0) {
                    Text(this.safeDetail().errorMessage)
                      .fontSize(13)
                      .fontColor(this.palette.danger)
                      .copyOption(CopyOptions.LocalDevice)
                  }
                }
                .width('100%')
                .padding(12)
                .backgroundColor(this.palette.dangerSoft)
                .borderRadius(14)
                .alignItems(HorizontalAlign.Start)
              } else if (this.safeDetail().state === 'stopped') {
                Text(herL('Stopped'))
                  .fontSize(12.5)
                  .fontColor(this.palette.inkSecondary)
                  .textAlign(TextAlign.Center)
                  .width('100%')
                  .padding(8)
              } else if (this.safeDetail().state === 'done') {
                Row({ space: 6 }) {
                  HermeshSymbol({
                    name: 'checkmark.circle.fill',
                    sizeVp: 14,
                    color: this.palette.success,
                  })
                  Text(herL('Done; its last words went back to %@ as its report.', this.herState.botName))
                    .fontSize(12.5)
                    .fontColor(this.palette.inkSecondary)
                    .layoutWeight(1)
                }
                .width('100%')
                .padding({ left: 8, right: 8, top: 6, bottom: 6 })
                .alignItems(VerticalAlign.Center)
              }
            }
            .width('100%')
            .padding(16)
          }
          .align(Alignment.Top)
          .layoutWeight(1)
          .width('100%')

          // Inline HerApprovalPanel if pending approval belongs to this sub-agent; else LiveBar while working
          if (this.hasMyPendingApproval() && this.herState.pendingApproval !== null) {
            HerInlineApprovalPanelView({
              approval: this.herState.pendingApproval,
              machineId: this.herState.machineId,
              palette: this.palette,
            })
          } else if (this.safeDetail().canStop) {
            Row({ space: 10 }) {
              HerAvatarView({
                sizeVp: 24,
                busy: true,
                asleep: false,
                greet: false,
              })
              HerStepBeatView({
                count: this.safeDetail().callsCount,
                accentHex: this.palette.brandAccent,
              })
              Column({ space: 1 }) {
                Text(
                  this.safeDetail().state === 'waiting'
                    ? herL('Needs your approval')
                    : herL('The sub-agent is working')
                )
                  .fontSize(13.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
                  .maxLines(1)
                Text(formatDurationMs(this.safeDetail().elapsedMs))
                  .fontSize(11.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.brandAccent)
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Button(L('Stop'))
                .height(36)
                .fontSize(13)
                .enabled(!this.stopping)
                .backgroundColor(this.palette.dangerSoft)
                .fontColor(this.palette.danger)
                .borderRadius(18)
                .onClick(() => {
                  this.stopAgent();
                })
            }
            .width('100%')
            .padding({ left: 16, right: 16, top: 10, bottom: 12 })
            .backgroundColor(this.palette.surface)
            .border({ width: { top: 0.5 }, color: this.palette.border })
          }
        }
        .width('100%')
        .height('100%')

        if (this.infoOpen) {
          Stack() {
            Column()
              .width('100%')
              .height('100%')
              .backgroundColor('#66000000')
              .onClick(() => {
                this.infoOpen = false;
              })

            Column({ space: 12 }) {
              Row() {
                Text(herL('Sub-agent Info'))
                  .fontSize(16.5)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.ink)
                Blank()
                Text(L('Close'))
                  .fontSize(13.5)
                  .fontColor(this.palette.inkSecondary)
                  .onClick(() => {
                    this.infoOpen = false;
                  })
              }
              .width('100%')

              Column({ space: 10 }) {
                Row() {
                  Text(herL('Sent out by'))
                    .fontSize(13.5)
                    .fontColor(this.palette.inkSecondary)
                  Blank()
                  Text(this.herState.botName)
                    .fontSize(13.5)
                    .fontColor(this.palette.ink)
                }
                .width('100%')

                Row({ space: 6 }) {
                  Text(L('Status'))
                    .fontSize(13.5)
                    .fontColor(this.palette.inkSecondary)
                  Blank()
                  if (this.isAgentActive(this.safeDetail())) {
                    HerStepBeatView({
                      count: this.safeDetail().callsCount,
                      accentHex: this.palette.brandAccent,
                    })
                  }
                  Text(this.safeDetail().stateLabel)
                    .fontSize(13.5)
                    .fontColor(
                      this.isAgentActive(this.safeDetail()) ? this.palette.brandAccent : this.palette.ink
                    )
                }
                .width('100%')

                Row() {
                  Text(this.isAgentActive(this.safeDetail()) ? herL('Running for') : herL('Took'))
                    .fontSize(13.5)
                    .fontColor(this.palette.inkSecondary)
                  Blank()
                  Text(formatDurationMs(this.safeDetail().elapsedMs))
                    .fontSize(13.5)
                    .fontWeight(
                      this.isAgentActive(this.safeDetail()) ? FontWeight.Medium : FontWeight.Regular
                    )
                    .fontColor(
                      this.isAgentActive(this.safeDetail()) ? this.palette.brandAccent : this.palette.ink
                    )
                }
                .width('100%')

                Row() {
                  Text(herL('Tokens'))
                    .fontSize(13.5)
                    .fontColor(this.palette.inkSecondary)
                  Blank()
                  Text(this.safeDetail().tokensLabel.length > 0 ? this.safeDetail().tokensLabel : '—')
                    .fontSize(13.5)
                    .fontColor(this.palette.ink)
                }
                .width('100%')

                Row() {
                  Text(herL('Steps'))
                    .fontSize(13.5)
                    .fontColor(this.palette.inkSecondary)
                  Blank()
                  Text(`${this.safeDetail().callsCount}`)
                    .fontSize(13.5)
                    .fontColor(this.palette.ink)
                }
                .width('100%')
              }
              .width('100%')
              .padding(12)
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(14)

              Column({ space: 6 }) {
                Text(herL('Set off by'))
                  .fontSize(12)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.inkSecondary)
                Row({ space: 8 }) {
                  HermeshSymbol({
                    name: 'text.bubble',
                    sizeVp: 14,
                    color: this.palette.inkSecondary,
                  })
                  Text(this.safeDetail().originLabel)
                    .fontSize(13)
                    .fontColor(this.palette.ink)
                    .maxLines(2)
                    .layoutWeight(1)
                  if (this.matchingPost() !== null) {
                    HermeshSymbol({
                      name: 'chevron.right',
                      sizeVp: 13,
                      color: this.palette.inkTertiary,
                    })
                  }
                }
                .width('100%')
                .padding(10)
                .backgroundColor(this.palette.surfaceElevated)
                .borderRadius(12)
                .alignItems(VerticalAlign.Center)
                .onClick(() => {
                  if (this.matchingPost() !== null) {
                    this.infoOpen = false;
                    this.originOpen = true;
                  }
                })
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
            }
            .width('88%')
            .constraintSize({ maxWidth: 410 })
            .padding(18)
            .backgroundColor(this.palette.surface)
            .borderRadius(20)
          }
          .width('100%')
          .height('100%')
        }

        if (this.originOpen && this.matchingPost() !== null) {
          this.renderAgentOriginModal()
        }
      }
      .width('100%')
      .height('100%')
    }
  }

  @Builder
  renderAgentOriginModal() {
    if (this.matchingPost() !== null) {
      Stack({ alignContent: Alignment.Bottom }) {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor('#66000000')
          .onClick(() => {
            this.originOpen = false;
          })

        Column({ space: 14 }) {
          Row() {
            Text(
              (this.matchingPost()?.originKind ?? '') === 'user'
                ? herL('What you said')
                : herL('What set it off')
            )
              .fontSize(16.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            Blank()
            Text(L('Close'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .onClick(() => {
                this.originOpen = false;
              })
          }
          .width('100%')

          if ((this.matchingPost()?.originKind ?? '') === 'user') {
            Row() {
              Blank()
              Text(this.matchingPost()?.originLabel ?? '')
                .fontSize(14.5)
                .lineHeight(20)
                .fontColor(this.palette.bubbleText)
                .copyOption(CopyOptions.LocalDevice)
                .padding({ left: 15, right: 15, top: 10, bottom: 10 })
                .backgroundColor(this.palette.bubble)
                .borderRadius(20)
                .constraintSize({ maxWidth: '84%' })
            }
            .width('100%')
          } else {
            Text(this.matchingPost()?.originLabel ?? '')
              .fontSize(14)
              .fontColor(this.palette.ink)
              .width('100%')
              .padding(12)
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(14)
          }

          if ((this.matchingPost()?.originSaid ?? '').length > 0) {
            Row({ space: 8 }) {
              HerAvatarView({
                sizeVp: 26,
                busy: false,
                asleep: false,
                greet: false,
              })
              Text(this.matchingPost()?.originSaid ?? '')
                .fontSize(14)
                .lineHeight(20)
                .fontColor(this.palette.ink)
                .copyOption(CopyOptions.LocalDevice)
                .padding({ left: 15, right: 15, top: 10, bottom: 10 })
                .backgroundColor(this.palette.surfaceElevated)
                .borderRadius(20)
                .constraintSize({ maxWidth: '80%' })
            }
            .width('100%')
            .alignItems(VerticalAlign.Bottom)
          }

          Button(herL('Open the Conversation'))
            .width('100%')
            .height(40)
            .fontSize(14)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(20)
            .onClick(() => {
              this.originOpen = false;
              AppStore.instance.openRoot('Her');
            })
        }
        .width('100%')
        .constraintSize({ maxWidth: 540 })
        .padding(20)
        .backgroundColor(this.palette.surface)
        .borderRadius({ topLeft: 24, topRight: 24 })
      }
      .width('100%')
      .height('100%')
    }
  }
}

// --- 3, 4 & 5. `Routines`, `Routine`, `RoutineRun` Pages ---

@Component
struct HerRoutinesPageView {
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;
  @State refreshTick: number = 0;

  private group(): HerRoutineGroupDto {
    const tick: number = this.refreshTick;
    const dot: string = this.herState.routinesDot;
    const eng = AppStore.instance.getEngine();
    if (eng === null || tick < 0 || dot.length < 0) {
      const empty: HerRoutineGroupDto = {
        active: [],
        paused: [],
        finished: [],
        dot: '',
        routinesError: '',
      };
      return empty;
    }
    return eng.her.getRoutines();
  }

  private async toggleRoutine(item: HerRoutineItemDto): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    triggerLightHaptic();
    try {
      await eng.her.setRoutineEnabled(item.id, !item.enabled);
      this.refreshTick += 1;
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  build() {
    Column() {
      HerSubPageHeader({
        title: herL('Scheduled Tasks'),
        trailingIcon: 'plus',
        palette: this.palette,
        onTrailing: () => {
          draftPromptIntoHerChat(herL('Set up a scheduled task for me: '));
        },
      })

      this.renderGroupBody()
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderGroupBody() {
    Scroll() {
      Column({ space: 16 }) {
        if (this.group().routinesError.length > 0) {
          Column({ space: 10 }) {
            HermeshSymbol({
              name: 'exclamationmark.triangle',
              sizeVp: 34,
              color: this.palette.danger,
            })
            Text(this.group().routinesError)
              .fontSize(13.5)
              .fontColor(this.palette.danger)
              .textAlign(TextAlign.Center)
          }
          .width('100%')
          .padding({ left: 28, right: 28, top: 56 })
          .alignItems(HorizontalAlign.Center)
        } else if (
          this.group().active.length === 0 &&
          this.group().paused.length === 0 &&
          this.group().finished.length === 0
        ) {
          Column({ space: 12 }) {
            HermeshSymbol({
              name: 'clock',
              sizeVp: 36,
              color: this.palette.inkTertiary,
            })
            Text(herL('No Scheduled Tasks Yet'))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            Text(
              herL(
                'Just tell %@, for example “give me a pre-market brief every morning at 8”.',
                this.herState.botName
              )
            )
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)
            Button(herL('New Scheduled Task'))
              .height(38)
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(19)
              .onClick(() => {
                draftPromptIntoHerChat(herL('Set up a scheduled task for me: '));
              })
          }
          .width('100%')
          .padding({ left: 28, right: 28, top: 64 })
          .alignItems(HorizontalAlign.Center)
        } else {
          if (this.group().active.length > 0) {
            this.renderSection('', 'active')
          }
          if (this.group().paused.length > 0) {
            this.renderSection(L('Paused'), 'paused')
          }
          if (this.group().finished.length > 0) {
            this.renderSection(herL('Finished'), 'finished')
          }
          Text(
            herL(
              'Scheduled tasks run on %@. They don’t run while it is off or asleep, and catch up once, with the latest, when it is back.',
              this.herState.machineName
            )
          )
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 8, right: 8 })
        }
      }
      .width('100%')
      .padding(16)
    }
    .align(Alignment.Top)
    .layoutWeight(1)
    .width('100%')
  }

  private routineSectionItems(sectionKey: string): Array<HerRoutineItemDto> {
    if (sectionKey === 'active') return this.group().active;
    if (sectionKey === 'paused') return this.group().paused;
    return this.group().finished;
  }

  @Builder
  renderSection(title: string, sectionKey: string) {
    Column({ space: 8 }) {
      if (title.length > 0) {
        Text(title)
          .fontSize(13)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 4 })
      }
      Column() {
        ForEach(
          this.routineSectionItems(sectionKey),
          (r: HerRoutineItemDto, idx: number) => {
            Column() {
              if (idx > 0) {
                Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 16 })
              }
              Row({ space: 10 }) {
                Column({ space: 3 }) {
                  Text(r.name)
                    .fontSize(15)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(r.enabled ? this.palette.ink : this.palette.inkSecondary)
                  Row({ space: 5 }) {
                    if (r.hasUnseenFailure) {
                      Row().width(7).height(7).borderRadius(4).backgroundColor(this.palette.indicatorOrange)
                    }
                    Text(r.subtitle)
                      .fontSize(12.5)
                      .fontColor(
                        r.hasUnseenFailure
                          ? this.palette.indicatorOrange
                          : r.running
                            ? this.palette.brandAccent
                            : this.palette.inkSecondary
                      )
                      .maxLines(1)
                  }
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)
                .onClick(() => {
                  AppStore.instance.pushRoute(createRouteEntry('Routine', r.id));
                })

                if (r.state === 'finished') {
                  HermeshSymbol({
                    name: 'chevron.right',
                    sizeVp: 14,
                    color: this.palette.inkTertiary,
                  })
                } else {
                  Toggle({ type: ToggleType.Switch, isOn: r.enabled })
                    .selectedColor(this.palette.brandAccent)
                    .onChange((isOn: boolean) => {
                      if (isOn !== r.enabled) {
                        this.toggleRoutine(r);
                      }
                    })
                }
              }
              .width('100%')
              .padding({ left: 16, right: 16, top: 12, bottom: 12 })
            }
          },
          (r: HerRoutineItemDto) => `rt-${r.id}-${r.enabled}-${r.running}-${this.refreshTick}`
        )
      }
      .width('100%')
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }
}

@Component
struct HerRoutineDetailPageView {
  @Prop routineId: string = '';
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State detail: HerRoutineDetailDto | null = null;
  @State loading: boolean = true;
  @State errorText: string = '';
  @State confirmAction: string = ''; // '' | 'run' | 'delete'
  @State busy: boolean = false;

  aboutToAppear(): void {
    this.reloadDetail();
  }

  private async reloadDetail(beforeRunId?: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.routineId.length === 0) return;
    if (beforeRunId === undefined) {
      this.loading = true;
    }
    try {
      const next = await eng.her.loadRoutineDetail(this.routineId, beforeRunId);
      if (beforeRunId !== undefined && this.detail !== null) {
        const mergedRuns = this.detail.runs.concat(next.runs);
        const combined: HerRoutineDetailDto = {
          id: next.id,
          name: next.name,
          state: next.state,
          enabled: next.enabled,
          running: next.running,
          when: next.when,
          prompt: next.prompt,
          upcomingRunsText: next.upcomingRunsText,
          runs: mergedRuns,
          hasMoreRuns: next.hasMoreRuns,
          lastRunId: next.lastRunId,
        };
        this.detail = combined;
      } else {
        this.detail = next;
      }
      this.errorText = '';
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.loading = false;
    }
  }

  private async runNow(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.busy = true;
    this.confirmAction = '';
    try {
      await eng.her.runRoutineNow(this.routineId);
      await this.reloadDetail();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.busy = false;
    }
  }

  private async stopNow(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.busy = true;
    try {
      await eng.her.stopRoutine(this.routineId);
      await this.reloadDetail();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.busy = false;
    }
  }

  private async removeRoutine(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.busy = true;
    this.confirmAction = '';
    const title = this.detail?.name ?? '';
    try {
      await eng.her.deleteRoutine(this.routineId);
      AppStore.instance.showToast(herL('Deleted the scheduled task “%@”', title));
      AppStore.instance.popRoute();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.busy = false;
    }
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title: this.detail?.name ?? herL('Scheduled Tasks'),
          palette: this.palette,
        })

        if (this.loading && this.detail === null) {
          Column() {
            MovingMarkView({ sizeVp: 26, isDark: this.palette.isDark })
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
          .alignItems(HorizontalAlign.Center)
        } else if (this.detail === null) {
          Column({ space: 10 }) {
            HermeshSymbol({
              name: this.errorText.length > 0 ? 'exclamationmark.triangle' : 'clock',
              sizeVp: 34,
              color: this.palette.inkTertiary,
            })
            Text(this.errorText.length > 0 ? this.errorText : herL('This Scheduled Task Is Gone'))
              .fontSize(14.5)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)
          }
          .width('100%')
          .layoutWeight(1)
          .padding(24)
          .justifyContent(FlexAlign.Center)
          .alignItems(HorizontalAlign.Center)
        } else {
          this.renderDetailContent()
        }
      }
      .width('100%')
      .height('100%')

      if (this.confirmAction.length > 0 && this.detail !== null) {
        this.renderConfirmModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderDetailContent() {
    if (this.detail !== null) {
      Scroll() {
        Column({ space: 16 }) {
          // Facts card
          Column({ space: 12 }) {
            if (this.detail.state !== 'finished') {
              Row() {
                Text(L('Enabled'))
                  .fontSize(15)
                  .fontColor(this.palette.ink)
                  .layoutWeight(1)
                Toggle({ type: ToggleType.Switch, isOn: this.detail.enabled })
                  .selectedColor(this.palette.brandAccent)
                  .onChange((isOn: boolean) => {
                    const eng = AppStore.instance.getEngine();
                    const cur = this.detail;
                    if (eng !== null && cur !== null && isOn !== cur.enabled) {
                      eng.her.setRoutineEnabled(cur.id, isOn).then(() => {
                        this.reloadDetail();
                      });
                    }
                  })
              }
              .width('100%')
            }

            Row() {
              Text(herL('When'))
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
              Blank()
              Text(this.detail.when)
                .fontSize(14)
                .fontColor(this.palette.ink)
            }
            .width('100%')

            if (this.detail.upcomingRunsText.length > 0) {
              Column({ space: 3 }) {
                Text(herL('Next Runs'))
                  .fontSize(13)
                  .fontColor(this.palette.inkSecondary)
                Text(this.detail.upcomingRunsText)
                  .fontSize(13.5)
                  .fontColor(this.palette.ink)
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
            }
          }
          .width('100%')
          .padding(16)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })

          // Prompt / Instructions
          Column({ space: 6 }) {
            Text(L('Instructions'))
              .fontSize(13)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4 })
            Text(this.detail.prompt)
              .fontSize(14)
              .lineHeight(20)
              .fontColor(this.palette.ink)
              .copyOption(CopyOptions.LocalDevice)
              .width('100%')
              .padding(14)
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          // Actions
          Column({ space: 8 }) {
            if (this.detail.running) {
              Button(L('Stop'))
                .width('100%')
                .height(40)
                .fontSize(14)
                .enabled(!this.busy)
                .backgroundColor(this.palette.surface)
                .fontColor(this.palette.ink)
                .borderRadius(12)
                .border({ width: 0.5, color: this.palette.border })
                .onClick(() => {
                  this.stopNow();
                })
            } else {
              Button(herL('Run Now'))
                .width('100%')
                .height(40)
                .fontSize(14)
                .fontWeight(FontWeight.Medium)
                .enabled(!this.busy)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(12)
                .onClick(() => {
                  this.confirmAction = 'run';
                })
            }

            Button(herL('Change in the Chat'))
              .width('100%')
              .height(40)
              .fontSize(14)
              .backgroundColor(this.palette.surface)
              .fontColor(this.palette.ink)
              .borderRadius(12)
              .border({ width: 0.5, color: this.palette.border })
              .onClick(() => {
                const name: string = this.detail?.name ?? '';
                draftPromptIntoHerChat(herL('Change the scheduled task “%@” to: ', name));
              })

            Button(herL('Delete Scheduled Task'))
              .width('100%')
              .height(40)
              .fontSize(14)
              .enabled(!this.busy)
              .backgroundColor(this.palette.dangerSoft)
              .fontColor(this.palette.danger)
              .borderRadius(12)
              .onClick(() => {
                this.confirmAction = 'delete';
              })
          }
          .width('100%')

          // Recent Runs
          Column({ space: 8 }) {
            Text(herL('Recent Runs'))
              .fontSize(13)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4 })

            if (this.detail.runs.length === 0) {
              Text(herL('It hasn’t run yet.'))
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
                .width('100%')
                .padding(16)
                .backgroundColor(this.palette.surface)
                .borderRadius(18)
                .border({ width: 0.5, color: this.palette.border })
            } else {
              Column() {
                ForEach(
                  this.detail.runs,
                  (runRow: HerRoutineRunRowDto, idx: number) => {
                    Column() {
                      if (idx > 0) {
                        Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 16 })
                      }
                      Row({ space: 10 }) {
                        Column({ space: 3 }) {
                          Text(runRow.atText)
                            .fontSize(14.5)
                            .fontWeight(FontWeight.Medium)
                            .fontColor(this.palette.ink)
                          if (runRow.subtitle.length > 0) {
                            Text(runRow.subtitle)
                              .fontSize(12.5)
                              .fontColor(this.palette.inkSecondary)
                              .maxLines(2)
                          }
                        }
                        .layoutWeight(1)
                        .alignItems(HorizontalAlign.Start)

                        Text(runRow.statusLabel)
                          .fontSize(12.5)
                          .fontColor(
                            runRow.isWarning
                              ? this.palette.danger
                              : runRow.outcome.length === 0 || runRow.outcome === 'running'
                                ? this.palette.brandAccent
                                : this.palette.inkSecondary
                          )

                        if (runRow.canOpen) {
                          HermeshSymbol({
                            name: runRow.isQuietFold ? 'chevron.down' : 'chevron.right',
                            sizeVp: 14,
                            color: this.palette.inkTertiary,
                          })
                        }
                      }
                      .width('100%')
                      .padding({ left: 16, right: 16, top: 12, bottom: 12 })
                      .alignItems(VerticalAlign.Center)
                      .onClick(() => {
                        const eng = AppStore.instance.getEngine();
                        const cur = this.detail;
                        if (eng === null || cur === null || !runRow.canOpen) return;
                        triggerLightHaptic();
                        if (runRow.isQuietFold) {
                          eng.her.unfoldQuietRoutineRuns(runRow.key);
                          this.reloadDetail();
                        } else {
                          const r: AppRouteEntry = createRouteEntry('RoutineRun', cur.id, this.herState.machineId);
                          r.extra = runRow.runId;
                          AppStore.instance.pushRoute(r);
                        }
                      })
                    }
                  },
                  (runRow: HerRoutineRunRowDto) => `${runRow.key}-${runRow.quietCount}`
                )
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })

              if (this.detail.hasMoreRuns && this.detail.lastRunId.length > 0) {
                Button(herL('Earlier Runs'))
                  .width('100%')
                  .height(38)
                  .fontSize(13.5)
                  .backgroundColor(this.palette.surface)
                  .fontColor(this.palette.accentText)
                  .borderRadius(12)
                  .border({ width: 0.5, color: this.palette.border })
                  .onClick(() => {
                    const lastId: string = this.detail?.lastRunId ?? '';
                    if (lastId.length > 0) {
                      this.reloadDetail(lastId);
                    }
                  })
              }
            }
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .padding(16)
      }
      .align(Alignment.Top)
      .layoutWeight(1)
      .width('100%')
    }
  }

  @Builder
  renderConfirmModal() {
    if (this.detail !== null) {
      Stack() {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor('#66000000')
          .onClick(() => {
            this.confirmAction = '';
          })

        Column({ space: 14 }) {
          Text(
            this.confirmAction === 'run'
              ? herL('Run “%@” now?', this.detail.name)
              : herL('Delete the scheduled task “%@”?', this.detail.name)
          )
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)

          Text(
            this.confirmAction === 'run'
              ? herL('It really does the task, as when its time comes.')
              : herL('It won’t run again.')
          )
            .fontSize(13.5)
            .fontColor(this.palette.inkSecondary)

          Row({ space: 10 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(40)
              .fontSize(13.5)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(12)
              .onClick(() => {
                this.confirmAction = '';
              })

            Button(this.confirmAction === 'run' ? herL('Run Now') : L('Delete'))
              .layoutWeight(1)
              .height(40)
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.confirmAction === 'run' ? this.palette.brandAccent : this.palette.danger)
              .fontColor('#FFFFFF')
              .borderRadius(12)
              .onClick(() => {
                if (this.confirmAction === 'run') {
                  this.runNow();
                } else {
                  this.removeRoutine();
                }
              })
          }
          .width('100%')
        }
        .width('86%')
        .constraintSize({ maxWidth: 380 })
        .padding(20)
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
      }
      .width('100%')
      .height('100%')
    }
  }
}

@Component
struct HerRoutineRunPageView {
  @Prop routineId: string = '';
  @Prop runId: string = '';
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State detail: HerRoutineRunDetailDto | null = null;
  @State loading: boolean = true;
  @State errorText: string = '';
  @State confirmRetryOpen: boolean = false;
  @State actionBusy: boolean = false;

  aboutToAppear(): void {
    this.loadRun();
  }

  private async loadRun(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.routineId.length === 0 || this.runId.length === 0) return;
    this.loading = true;
    try {
      this.detail = await eng.her.loadRoutineRunDetail(this.routineId, this.runId);
      this.errorText = '';
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.loading = false;
    }
  }

  private isRoutineRunning(d: HerRoutineRunDetailDto): boolean {
    if (d.outcome.length === 0 || d.outcome === 'running') {
      return true;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) return false;
    const grp: HerRoutineGroupDto = eng.her.getRoutines();
    const all: Array<HerRoutineItemDto> = grp.active.concat(grp.paused);
    for (let i = 0; i < all.length; i++) {
      if (all[i].id === d.routineId && all[i].running) {
        return true;
      }
    }
    return false;
  }

  private async stopRunningRoutine(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const d = this.detail;
    if (eng === null || d === null || this.actionBusy) return;
    this.actionBusy = true;
    triggerLightHaptic();
    try {
      await eng.her.stopRoutine(d.routineId);
      await this.loadRun();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.actionBusy = false;
    }
  }

  private async retryFailedRoutine(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const d = this.detail;
    if (eng === null || d === null || this.actionBusy) return;
    this.actionBusy = true;
    this.confirmRetryOpen = false;
    triggerLightHaptic();
    try {
      await eng.her.runRoutineNow(d.routineId);
      const stack = AppStore.instance.routeStack;
      const fromRoutine: boolean =
        stack.length >= 2 &&
        stack[stack.length - 2].kind === 'Routine' &&
        stack[stack.length - 2].id === d.routineId;
      if (fromRoutine) {
        AppStore.instance.popRoute();
      } else {
        AppStore.instance.pushRoute(createRouteEntry('Routine', d.routineId));
      }
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.actionBusy = false;
    }
  }

  private askHerAboutFailure(d: HerRoutineRunDetailDto): void {
    const first: string = firstNonEmptyLine(d.report);
    const snippet: string = first.length > 160 ? `${first.slice(0, 159)}…` : first;
    const prompt: string =
      snippet.length > 0
        ? herL('The scheduled task “%@” failed (%@). Can you check what happened?', d.routineName, snippet)
        : herL('The scheduled task “%@” failed. Can you check what happened?', d.routineName);
    draftPromptIntoHerChat(prompt);
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title: herL('One Run'),
          palette: this.palette,
        })

        if (this.loading && this.detail === null) {
          Column() {
            MovingMarkView({ sizeVp: 26, isDark: this.palette.isDark })
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
          .alignItems(HorizontalAlign.Center)
        } else if (this.detail === null) {
          Column({ space: 10 }) {
            HermeshSymbol({
              name: 'exclamationmark.triangle',
              sizeVp: 34,
              color: this.palette.inkTertiary,
            })
            Text(this.errorText.length > 0 ? this.errorText : herL('Can’t Read This Run'))
              .fontSize(14.5)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)
          }
          .width('100%')
          .layoutWeight(1)
          .padding(24)
          .justifyContent(FlexAlign.Center)
          .alignItems(HorizontalAlign.Center)
        } else {
          this.renderRunBody()
        }
      }
      .width('100%')
      .height('100%')

      if (this.confirmRetryOpen && this.detail !== null) {
        Stack() {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              this.confirmRetryOpen = false;
            })

          Column({ space: 14 }) {
            Text(herL('Run “%@” again?', this.detail.routineName))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)

            Text(herL('It really does the task, as when its time comes.'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)

            Row({ space: 10 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(40)
                .fontSize(13.5)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(12)
                .onClick(() => {
                  this.confirmRetryOpen = false;
                })

              Button(herL('Run Again'))
                .layoutWeight(1)
                .height(40)
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(12)
                .onClick(() => {
                  this.retryFailedRoutine();
                })
            }
            .width('100%')
          }
          .width('86%')
          .constraintSize({ maxWidth: 380 })
          .padding(20)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
        }
        .width('100%')
        .height('100%')
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderRunBody() {
    if (this.detail !== null) {
      Scroll() {
        Column({ space: 16 }) {
          // Facts
          Column({ space: 10 }) {
            if (this.detail.routineName.length > 0) {
              Row({ space: 6 }) {
                Text(herL('Scheduled Task'))
                  .fontSize(14)
                  .fontColor(this.palette.inkSecondary)
                Blank()
                Text(
                  this.detail.routineDeleted
                    ? herL('%@ (Deleted)', this.detail.routineName)
                    : this.detail.routineName
                )
                  .fontSize(14)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.detail.routineDeleted ? this.palette.inkSecondary : this.palette.accentText)
                if (!this.detail.routineDeleted) {
                  HermeshSymbol({
                    name: 'chevron.right',
                    sizeVp: 13,
                    color: this.palette.inkTertiary,
                  })
                }
              }
              .width('100%')
              .alignItems(VerticalAlign.Center)
              .onClick(() => {
                const cur = this.detail;
                if (cur !== null && !cur.routineDeleted) {
                  AppStore.instance.pushRoute(createRouteEntry('Routine', cur.routineId));
                }
              })
            }

            Row() {
              Text(herL('Result'))
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
              Blank()
              Text(this.detail.statusLabel)
                .fontSize(14)
                .fontWeight(FontWeight.Medium)
                .fontColor(
                  this.detail.isWarning
                    ? this.palette.indicatorOrange
                    : this.detail.outcome.length === 0 || this.detail.outcome === 'running'
                      ? this.palette.brandAccent
                      : this.palette.ink
                )
            }
            .width('100%')

            if (
              this.detail.lateMs > 0 &&
              this.detail.scheduledText.length > 0 &&
              this.detail.scheduledText !== '—'
            ) {
              Row() {
                Text(herL('Scheduled for'))
                  .fontSize(14)
                  .fontColor(this.palette.inkSecondary)
                Blank()
                Text(`${this.detail.scheduledText} · ${herL('%@ late', formatDurationMs(this.detail.lateMs))}`)
                  .fontSize(13.5)
                  .fontColor(this.palette.ink)
              }
              .width('100%')
            }

            Row() {
              Text(herL('Started'))
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
              Blank()
              Text(this.detail.startedText)
                .fontSize(14)
                .fontColor(this.palette.ink)
            }
            .width('100%')

            Row() {
              Text(herL('Took'))
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
              Blank()
              Text(this.detail.durationMs > 0 ? formatDurationMs(this.detail.durationMs) : '—')
                .fontSize(14)
                .fontColor(this.palette.ink)
            }
            .width('100%')

            Row() {
              Text(L('Usage'))
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
              Blank()
              Text(this.detail.tokensLabel.length > 0 ? this.detail.tokensLabel : '—')
                .fontSize(14)
                .fontColor(this.palette.ink)
            }
            .width('100%')

            if (this.detail.deliveredInChat) {
              Button(herL('Show in Chat'))
                .width('100%')
                .height(36)
                .fontSize(13)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.accentText)
                .borderRadius(10)
                .onClick(() => {
                  AppStore.instance.openRoot('Her');
                })
            }
          }
          .width('100%')
          .padding(16)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })

          // Quiet note
          if (this.detail.note.length > 0) {
            Column({ space: 6 }) {
              Text(herL('What It Found'))
                .fontSize(13)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)
              Text(this.detail.note)
                .fontSize(14)
                .fontColor(this.palette.ink)
                .copyOption(CopyOptions.LocalDevice)
                .width('100%')
                .padding(14)
                .backgroundColor(this.palette.surface)
                .borderRadius(16)
                .border({ width: 0.5, color: this.palette.border })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }

          // Report / Why
          if (this.detail.report.length > 0 || this.detail.errorHintText.length > 0) {
            Column({ space: 8 }) {
              Text(this.detail.outcome === 'failed' ? herL('Why') : herL('Report'))
                .fontSize(13)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)
              Column({ space: 8 }) {
                if (this.detail.errorHintText.length > 0) {
                  Text(this.detail.errorHintText)
                    .fontSize(13)
                    .fontColor(this.palette.warning)
                }
                if (this.detail.report.length > 0) {
                  MarkdownView({
                    markdown: this.detail.report,
                    streaming: false,
                    palette: this.palette,
                  })
                }
              }
              .width('100%')
              .padding(14)
              .backgroundColor(this.palette.surface)
              .borderRadius(16)
              .border({ width: 0.5, color: this.palette.border })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }

          // Stop (while running), Run Again & Ask Her to Check (when failed)
          if (!this.detail.routineDeleted && this.isRoutineRunning(this.detail)) {
            Button(L('Stop'))
              .width('100%')
              .height(40)
              .fontSize(14)
              .enabled(!this.actionBusy)
              .backgroundColor(this.palette.surface)
              .fontColor(this.palette.ink)
              .borderRadius(12)
              .border({ width: 0.5, color: this.palette.border })
              .onClick(() => {
                this.stopRunningRoutine();
              })
          } else if (this.detail.outcome === 'failed') {
            Column({ space: 8 }) {
              if (!this.detail.routineDeleted) {
                Button(herL('Run Again'))
                  .width('100%')
                  .height(40)
                  .fontSize(14)
                  .fontWeight(FontWeight.Medium)
                  .enabled(!this.actionBusy)
                  .backgroundColor(this.palette.brandAccent)
                  .fontColor('#FFFFFF')
                  .borderRadius(12)
                  .onClick(() => {
                    this.confirmRetryOpen = true;
                  })
              }

              Button(herL('Ask %@ to Check', this.herState.botName))
                .width('100%')
                .height(40)
                .fontSize(14)
                .backgroundColor(this.palette.surface)
                .fontColor(this.palette.accentText)
                .borderRadius(12)
                .border({ width: 0.5, color: this.palette.border })
                .onClick(() => {
                  const cur = this.detail;
                  if (cur !== null) {
                    this.askHerAboutFailure(cur);
                  }
                })
            }
            .width('100%')
          }

          if (this.detail.steps.length > 0) {
            Column({ space: 8 }) {
              Text(herL('Steps'))
                .fontSize(13)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)
              HerStepsListView({
                steps: this.detail.steps,
                palette: this.palette,
              })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }
        }
        .width('100%')
        .padding(16)
      }
      .align(Alignment.Top)
      .layoutWeight(1)
      .width('100%')
    }
  }
}

// --- 6. `HerFiles` (Deliverables Hub + 3-Col Media Grid + Color-Coded Badges + Office/Workbook Sheets) ---

@Component
struct HerFileBadgeView {
  @Prop item: HerDeliverableItemDto = {
    path: '',
    name: '',
    kind: 'other',
    isMedia: false,
    isNew: false,
    isLiveOfficeDoc: false,
    isDocx: false,
    isPptx: false,
    isLiveWorkbook: false,
    latestSentAtText: '',
    latestText: '',
    latestSizeBytes: 0,
    versionsCount: 1,
    versions: [],
  };

  build() {
    Column() {
      Column({ space: 3 }) {
        Row()
          .width('100%')
          .height(2)
          .borderRadius(1)
          .backgroundColor(fileBadgeStyleFor(this.item).stripe)
        Row()
          .width('100%')
          .height(2)
          .borderRadius(1)
          .backgroundColor(fileBadgeStyleFor(this.item).stripe)
        Row()
          .width('70%')
          .height(2)
          .borderRadius(1)
          .backgroundColor(fileBadgeStyleFor(this.item).stripe)
      }
      .width('100%')
      .padding({ left: 8, right: 8, top: 8 })
      .alignItems(HorizontalAlign.Start)

      Blank()

      Text(fileBadgeStyleFor(this.item).label)
        .fontSize(8.5)
        .fontWeight(FontWeight.Bold)
        .fontColor(fileBadgeStyleFor(this.item).fg)
        .maxLines(1)
        .padding({ bottom: 5 })
    }
    .width(38)
    .height(44)
    .borderRadius(8)
    .backgroundColor(fileBadgeStyleFor(this.item).bg)
    .alignItems(HorizontalAlign.Center)
  }
}

@Component
struct HerMediaThumbCellView {
  @Prop item: HerDeliverableItemDto = {
    path: '',
    name: '',
    kind: 'image',
    isMedia: true,
    isNew: false,
    isLiveOfficeDoc: false,
    isDocx: false,
    isPptx: false,
    isLiveWorkbook: false,
    latestSentAtText: '',
    latestText: '',
    latestSizeBytes: 0,
    versionsCount: 1,
    versions: [],
  };
  @Prop machineId: string = '';
  @Prop botId: string = '';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;
  onSelect: () => void = () => {};

  @State thumbDataUri: string = '';

  aboutToAppear(): void {
    this.loadThumbIfNeeded();
  }

  private isRasterImage(): boolean {
    const lower: string = this.item.name.toLowerCase();
    return (
      this.item.kind === 'image' ||
      lower.endsWith('.png') ||
      lower.endsWith('.jpg') ||
      lower.endsWith('.jpeg') ||
      lower.endsWith('.webp') ||
      lower.endsWith('.gif')
    );
  }

  private async loadThumbIfNeeded(): Promise<void> {
    if (!this.isRasterImage() || AppStore.instance.isDemo) return;
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.machineId.length === 0) return;
    const ver: HerDeliveryVersionDto | undefined = this.item.versions[0];
    const targetPath: string =
      ver !== undefined && ver.snapshotPath.length > 0 ? ver.snapshotPath : this.item.path;
    try {
      const localPath: string = await eng.downloadHerDeliverableToDir(
        this.machineId,
        this.botId,
        targetPath,
        AppStore.instance.tempDir
      );
      const bytes: Uint8Array | null = readBinaryFile(localPath);
      if (bytes !== null && bytes.byteLength <= 4 * 1024 * 1024) {
        const helper = new util.Base64Helper();
        const lower: string = this.item.name.toLowerCase();
        const mime: string = lower.endsWith('.png')
          ? 'image/png'
          : lower.endsWith('.webp')
            ? 'image/webp'
            : lower.endsWith('.gif')
              ? 'image/gif'
              : 'image/jpeg';
        this.thumbDataUri = `data:${mime};base64,${helper.encodeToStringSync(bytes)}`;
      }
    } catch {
      // Offline or uncached: keep file-type badge fallback
    }
  }

  build() {
    Stack({ alignContent: Alignment.TopEnd }) {
      if (this.thumbDataUri.length > 0) {
        Image(this.thumbDataUri)
          .width('100%')
          .height('100%')
          .objectFit(ImageFit.Cover)
      } else {
        Column({ space: 6 }) {
          HerFileBadgeView({ item: this.item })
          Text(this.item.name)
            .fontSize(10.5)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .padding({ left: 6, right: 6 })
        }
        .width('100%')
        .height('100%')
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
      }

      if (this.item.isNew) {
        Row()
          .width(9)
          .height(9)
          .borderRadius(5)
          .backgroundColor(this.palette.brandAccent)
          .margin(7)
      }
    }
    .layoutWeight(1)
    .aspectRatio(1)
    .backgroundColor(this.palette.surfaceElevated)
    .borderRadius(10)
    .clip(true)
    .border({ width: 0.5, color: this.palette.border })
    .onClick(() => {
      triggerLightHaptic();
      this.onSelect();
    })
  }
}

@Component
struct HerFilesPageView {
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State query: string = '';
  @State filterKind: string = 'all'; // 'all' | 'documents' | 'media'
  @State sourceKey: string = '';
  @State sourceLabel: string = '';
  @State sourcePickerOpen: boolean = false;

  @State viewData: HerDeliverablesViewDto | null = null;
  @State loading: boolean = true;
  @State errorText: string = '';

  @State selectedFile: HerDeliverableItemDto | null = null;
  @State selectedVersionIdx: number = 0;
  @State versionPreviewMarkdown: string = '';
  @State versionPreviewImageB64: string = '';
  @State versionBytes: Uint8Array | null = null;

  aboutToAppear(): void {
    this.reloadFiles();
  }

  aboutToDisappear(): void {
    this.markSeenIfNeeded();
  }

  private markSeenIfNeeded(): void {
    const eng = AppStore.instance.getEngine();
    const v = this.viewData;
    if (eng !== null && v !== null && v.latestSeq > v.seenSeq) {
      eng.her.markDeliverablesSeen(v.latestSeq).catch(() => {});
    }
  }

  private async reloadFiles(beforeSeq?: number): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    if (beforeSeq === undefined) {
      this.loading = true;
    }
    try {
      const res = await eng.her.loadDeliverables(
        this.query,
        this.filterKind,
        this.sourceKey.length > 0 ? this.sourceKey : undefined,
        beforeSeq
      );
      this.viewData = res;
      this.errorText = '';
      if (res.latestSeq > res.seenSeq) {
        eng.her.markDeliverablesSeen(res.latestSeq).catch(() => {});
      }
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.loading = false;
    }
  }

  private openOfficeOrWorkbookForDeliverable(item: HerDeliverableItemDto, verIdx: number): void {
    const ver: HerDeliveryVersionDto | undefined = item.versions[verIdx];
    const sessId = ver !== undefined ? ver.sessionId : '';
    const kind = item.isLiveWorkbook ? 'HerWorkbook' : 'HerOffice';
    const s: AppSheetEntry = createSheetEntry(kind, item.path, this.herState.machineId);
    s.machineId = this.herState.machineId;
    s.sessionId = sessId;
    s.extra = item.path;
    s.secondExtra = item.name;
    this.selectedFile = null;
    AppStore.instance.openSheet(s);
  }

  private async openDeliverableModal(item: HerDeliverableItemDto, verIdx: number): Promise<void> {
    this.selectedFile = item;
    this.selectedVersionIdx = verIdx;
    this.versionPreviewMarkdown = L('Loading preview…');
    this.versionPreviewImageB64 = '';
    this.versionBytes = null;

    const eng = AppStore.instance.getEngine();
    const ver: HerDeliveryVersionDto | undefined = item.versions[verIdx];
    if (eng === null || ver === undefined) return;

    if (AppStore.instance.isDemo) {
      this.versionPreviewMarkdown = `# ${item.name}\n\n${ver.text.length > 0 ? ver.text : formatBytesHuman(ver.sizeBytes)}`;
      return;
    }

    try {
      const targetPath = ver.snapshotPath.length > 0 ? ver.snapshotPath : item.path;
      const localPath = await eng.downloadHerDeliverableToDir(
        this.herState.machineId,
        this.herState.botId,
        targetPath,
        AppStore.instance.tempDir
      );
      const bytes = readBinaryFile(localPath);
      if (bytes === null) {
        this.versionPreviewMarkdown = L('Can’t Open This File');
        return;
      }
      this.versionBytes = bytes;
      const lower = item.name.toLowerCase();
      if (
        item.kind === 'image' ||
        lower.endsWith('.png') ||
        lower.endsWith('.jpg') ||
        lower.endsWith('.jpeg') ||
        lower.endsWith('.webp') ||
        lower.endsWith('.gif')
      ) {
        const helper = new util.Base64Helper();
        this.versionPreviewImageB64 = helper.encodeToStringSync(bytes);
        this.versionPreviewMarkdown = '';
        return;
      }
      if (lower.endsWith('.docx') || lower.endsWith('.pptx') || lower.endsWith('.xlsx')) {
        const enc = new util.TextEncoder();
        const inspectJson = await napi.officePreview(bytes, enc.encodeInto('{"kind":"inspect"}'));
        this.versionPreviewMarkdown = '```json\n' + inspectJson + '\n```';
        return;
      }
      if (bytes.byteLength <= 512 * 1024) {
        const dec = new util.TextDecoder('utf-8');
        const text = dec.decodeToString(bytes);
        this.versionPreviewMarkdown = lower.endsWith('.md') ? text : '```\n' + text + '\n```';
      } else {
        this.versionPreviewMarkdown = `**${item.name}** (${formatBytesHuman(bytes.byteLength)})`;
      }
    } catch (err) {
      this.versionPreviewMarkdown = err instanceof Error ? err.message : String(err);
    }
  }

  private isSearchingOrFiltered(): boolean {
    return this.query.trim().length > 0 || this.sourceKey.length > 0 || this.filterKind !== 'all';
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title: L('Files'),
          trailingIcon: 'line.3.horizontal.decrease',
          trailingActive: this.sourceKey.length > 0,
          palette: this.palette,
          onTrailing: () => {
            this.sourcePickerOpen = true;
          },
        })

        // Search + 3 Tabs (`All` | `Documents` | `Media`) + Active Source Filter Chip
        Column({ space: 8 }) {
          Row({ space: 6 }) {
            HermeshSymbol({
              name: 'magnifyingglass',
              sizeVp: 15,
              color: this.palette.inkTertiary,
            })
            TextInput({
              text: this.query,
              placeholder: herL('Search names, or what Her said'),
            })
              .layoutWeight(1)
              .height(36)
              .fontSize(14)
              .fontColor(this.palette.ink)
              .backgroundColor('transparent')
              .padding({ left: 2, right: 2 })
              .onChange((v: string) => {
                this.query = v;
                this.reloadFiles();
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
              .alignItems(VerticalAlign.Center)
              .onClick(() => {
                triggerLightHaptic();
                this.query = '';
                this.reloadFiles();
              })
            }
          }
          .width('100%')
          .height(38)
          .padding({ left: 12, right: 8 })
          .backgroundColor(this.palette.surface)
          .borderRadius(12)
          .border({ width: 0.5, color: this.palette.border })
          .alignItems(VerticalAlign.Center)

          Row({ space: 6 }) {
            this.renderFilterTab('all', L('All'))
            this.renderFilterTab('documents', herL('Documents'))
            this.renderFilterTab('media', herL('Media'))
          }
          .width('100%')
          .padding(3)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(12)

          if (this.sourceKey.length > 0) {
            Row({ space: 8 }) {
              HermeshSymbol({
                name: 'line.3.horizontal.decrease',
                sizeVp: 13,
                color: this.palette.brandAccent,
              })
              Text(this.sourceLabel)
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.brandAccent)
                .maxLines(1)
                .layoutWeight(1)
              Row() {
                HermeshSymbol({
                  name: 'xmark',
                  sizeVp: 12,
                  color: this.palette.brandAccent,
                })
              }
              .width(28)
              .height(28)
              .borderRadius(14)
              .backgroundColor(this.palette.brandAccentSoft)
              .justifyContent(FlexAlign.Center)
              .alignItems(VerticalAlign.Center)
              .accessibilityText(herL('Show All Sources'))
              .onClick(() => {
                triggerLightHaptic();
                this.sourceKey = '';
                this.sourceLabel = '';
                this.reloadFiles();
              })
            }
            .width('100%')
            .padding({ left: 12, right: 6, top: 5, bottom: 5 })
            .backgroundColor(this.palette.brandAccentSoft)
            .borderRadius(12)
            .alignItems(VerticalAlign.Center)
          }
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 8, bottom: 8 })

        this.renderDeliverablesList()
      }
      .width('100%')
      .height('100%')

      if (this.sourcePickerOpen && this.viewData !== null) {
        this.renderSourcePickerModal()
      }

      if (this.selectedFile !== null) {
        this.renderVersionPreviewModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderFilterTab(kind: string, label: string) {
    Row() {
      Text(label)
        .fontSize(13)
        .fontWeight(this.filterKind === kind ? FontWeight.Bold : FontWeight.Regular)
        .fontColor(this.filterKind === kind ? this.palette.ink : this.palette.inkSecondary)
    }
    .layoutWeight(1)
    .height(30)
    .borderRadius(9)
    .backgroundColor(this.filterKind === kind ? this.palette.surface : 'transparent')
    .justifyContent(FlexAlign.Center)
    .onClick(() => {
      if (this.filterKind !== kind) {
        this.filterKind = kind;
        this.reloadFiles();
      }
    })
  }

  @Builder
  renderDeliverablesList() {
    Scroll() {
      Column({ space: 16 }) {
        if (this.loading && this.viewData === null) {
          MovingMarkView({ sizeVp: 26, isDark: this.palette.isDark }).margin({ top: 48 })
        } else if (this.viewData === null) {
          Column({ space: 10 }) {
            HermeshSymbol({
              name: 'exclamationmark.triangle',
              sizeVp: 34,
              color: this.palette.inkTertiary,
            })
            Text(herL('Can’t Read the Files'))
              .fontSize(16)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            if (this.errorText.length > 0) {
              Text(this.errorText)
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
                .textAlign(TextAlign.Center)
            }
          }
          .width('100%')
          .padding({ left: 28, right: 28, top: 56 })
          .alignItems(HorizontalAlign.Center)
        } else if (this.viewData.groups.length === 0) {
          Column({ space: 10 }) {
            HermeshSymbol({
              name: this.isSearchingOrFiltered() ? 'magnifyingglass' : 'tray',
              sizeVp: 36,
              color: this.palette.inkTertiary,
            })
            Text(
              this.isSearchingOrFiltered()
                ? L('Nothing Found')
                : herL('The files Her sends you are kept here')
            )
              .fontSize(16.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .textAlign(TextAlign.Center)
            Text(
              this.isSearchingOrFiltered()
                ? herL('Try other words: names and what Her said with each file are both searched.')
                : herL('Reports, sheets, pictures: every file she sends in the conversation can be found here again.')
            )
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)
          }
          .width('100%')
          .padding({ left: 28, right: 28, top: 56 })
          .alignItems(HorizontalAlign.Center)
        } else {
          if (this.viewData.isOfflineCached) {
            Row({ space: 8 }) {
              HermeshSymbol({
                name: 'icloud.slash',
                sizeVp: 16,
                color: this.palette.inkSecondary,
              })
              Text(
                herL(
                  '%@ is offline. This is the list as last seen; files opened before are on this iPhone, the rest wait for it.',
                  this.herState.machineName
                )
              )
                .fontSize(12)
                .fontColor(this.palette.inkSecondary)
                .layoutWeight(1)
            }
            .width('100%')
            .padding(12)
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(12)
            .alignItems(VerticalAlign.Top)
          }

          ForEach(
            this.viewData.groups,
            (grp: HerDeliverableDayGroupDto) => {
              Column({ space: 8 }) {
                Row({ space: 6 }) {
                  Text(grp.dayTitle)
                    .fontSize(14)
                    .fontWeight(FontWeight.Bold)
                    .fontColor(this.palette.inkSecondary)
                  Text(`${grp.files.length}`)
                    .fontSize(13)
                    .fontColor(this.palette.inkTertiary)
                }
                .width('100%')
                .padding({ left: 4 })

                if (this.filterKind === 'media') {
                  // 3-Column Square Thumbnail Grid matching iOS Media tab
                  Column({ space: 8 }) {
                    ForEach(
                      chunkDeliverablesBy3(grp.files),
                      (rowItems: Array<HerDeliverableItemDto>, rIdx: number) => {
                        Row({ space: 8 }) {
                          ForEach(
                            rowItems,
                            (f: HerDeliverableItemDto) => {
                              HerMediaThumbCellView({
                                item: f,
                                machineId: this.herState.machineId,
                                botId: this.herState.botId,
                                palette: this.palette,
                                onSelect: () => {
                                  this.openDeliverableModal(f, 0);
                                },
                              })
                            },
                            (f: HerDeliverableItemDto) => `mth-${f.path}-${f.versionsCount}-${f.isNew}`
                          )
                          if (rowItems.length === 1) {
                            Column().layoutWeight(1).aspectRatio(1)
                            Column().layoutWeight(1).aspectRatio(1)
                          } else if (rowItems.length === 2) {
                            Column().layoutWeight(1).aspectRatio(1)
                          }
                        }
                        .width('100%')
                      },
                      (_rowItems: Array<HerDeliverableItemDto>, rIdx: number) => `mrow-${grp.dayKey}-${rIdx}`
                    )
                  }
                  .width('100%')
                  .padding(10)
                  .backgroundColor(this.palette.surface)
                  .borderRadius(18)
                  .border({ width: 0.5, color: this.palette.border })
                } else {
                  Column() {
                    ForEach(
                      grp.files,
                      (f: HerDeliverableItemDto, idx: number) => {
                        Column() {
                          if (idx > 0) {
                            Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 62 })
                          }
                          Row({ space: 10 }) {
                            HerFileBadgeView({ item: f })

                            Column({ space: 3 }) {
                              Row({ space: 6 }) {
                                Text(f.name)
                                  .fontSize(14.5)
                                  .fontWeight(FontWeight.Medium)
                                  .fontColor(this.palette.ink)
                                  .maxLines(1)
                                  .layoutWeight(1)
                                if (f.isNew) {
                                  Row().width(8).height(8).borderRadius(4).backgroundColor(this.palette.brandAccent)
                                }
                                Text(f.latestSentAtText)
                                  .fontSize(11.5)
                                  .fontColor(this.palette.inkTertiary)
                              }
                              .width('100%')

                              Row({ space: 6 }) {
                                Text(
                                  f.latestText.length > 0
                                    ? f.latestText
                                    : formatBytesHuman(f.latestSizeBytes)
                                )
                                  .fontSize(12.5)
                                  .fontColor(this.palette.inkSecondary)
                                  .maxLines(1)
                                  .layoutWeight(1)

                                if (f.versionsCount > 1) {
                                  Text(herL('%lld versions', f.versionsCount))
                                    .fontSize(11)
                                    .fontWeight(FontWeight.Bold)
                                    .fontColor(this.palette.brandAccent)
                                    .backgroundColor(this.palette.brandAccentSoft)
                                    .borderRadius(8)
                                    .padding({ left: 6, right: 6, top: 2, bottom: 2 })
                                }
                              }
                              .width('100%')
                            }
                            .layoutWeight(1)
                          }
                          .width('100%')
                          .padding({ left: 14, right: 14, top: 10, bottom: 10 })
                          .onClick(() => {
                            triggerLightHaptic();
                            if (f.isLiveOfficeDoc || f.isLiveWorkbook) {
                              this.openOfficeOrWorkbookForDeliverable(f, 0);
                            } else {
                              this.openDeliverableModal(f, 0);
                            }
                          })

                          if (f.isLiveOfficeDoc || f.isLiveWorkbook) {
                            Row({ space: 14 }) {
                              Text(
                                f.isLiveWorkbook
                                  ? herL('Open current workbook')
                                  : herL('View current document')
                              )
                                .fontSize(12.5)
                                .fontWeight(FontWeight.Medium)
                                .fontColor(this.palette.accentText)
                                .onClick(() => {
                                  this.openOfficeOrWorkbookForDeliverable(f, 0);
                                })

                              Text(L('Preview'))
                                .fontSize(12.5)
                                .fontColor(this.palette.inkSecondary)
                                .onClick(() => {
                                  this.openDeliverableModal(f, 0);
                                })
                            }
                            .width('100%')
                            .padding({ left: 62, right: 14, bottom: 10 })
                          }
                        }
                      },
                      (f: HerDeliverableItemDto) => `df-${f.path}-${f.versionsCount}-${f.isNew}`
                    )
                  }
                  .width('100%')
                  .backgroundColor(this.palette.surface)
                  .borderRadius(18)
                  .border({ width: 0.5, color: this.palette.border })
                }
              }
              .width('100%')
            },
            (grp: HerDeliverableDayGroupDto) => `dg-${grp.dayKey}-${grp.files.length}-${this.filterKind}`
          )

          if (this.viewData.nextCursor !== null) {
            Button(L('Load More'))
              .width('100%')
              .height(38)
              .fontSize(13.5)
              .backgroundColor(this.palette.surface)
              .fontColor(this.palette.accentText)
              .borderRadius(12)
              .border({ width: 0.5, color: this.palette.border })
              .onClick(() => {
                const cursor = this.viewData?.nextCursor ?? null;
                if (cursor !== null) {
                  this.reloadFiles(cursor);
                }
              })
          }
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, bottom: 24 })
    }
    .align(Alignment.Top)
    .layoutWeight(1)
    .width('100%')
  }

  @Builder
  renderSourcePickerModal() {
    if (this.viewData !== null) {
      Stack({ alignContent: Alignment.Bottom }) {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor('#66000000')
          .onClick(() => {
            this.sourcePickerOpen = false;
          })

        Column({ space: 10 }) {
          Row({ space: 10 }) {
            if (this.sourceKey.length > 0) {
              Text(L('Clear'))
                .fontSize(14)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.brandAccent)
                .padding({ top: 4, bottom: 4, right: 6 })
                .onClick(() => {
                  triggerLightHaptic();
                  this.sourceKey = '';
                  this.sourceLabel = '';
                  this.sourcePickerOpen = false;
                  this.reloadFiles();
                })
            }
            Text(herL('Filter by Source'))
              .fontSize(16.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            Blank()
            Text(L('Close'))
              .fontSize(14)
              .fontColor(this.palette.inkSecondary)
              .padding({ top: 4, bottom: 4, left: 6 })
              .onClick(() => {
                this.sourcePickerOpen = false;
              })
          }
          .width('100%')

          Scroll() {
            Column({ space: 8 }) {
              this.renderSourceRow('', herL('All Sources'), -1, false)

              if (this.viewData.conversationSource !== null) {
                this.renderSourceRow(
                  this.viewData.conversationSource.sourceKey,
                  this.viewData.conversationSource.name,
                  this.viewData.conversationSource.count,
                  this.viewData.conversationSource.deleted
                )
              }

              if (this.viewData.routineSources.length > 0) {
                Text(herL('Routines'))
                  .fontSize(12.5)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.inkSecondary)
                  .padding({ top: 6 })
                ForEach(
                  this.viewData.routineSources,
                  (s: HerDeliverySourceOptionDto) => {
                    this.renderSourceRow(s.sourceKey, s.name, s.count, s.deleted)
                  },
                  (s: HerDeliverySourceOptionDto) => `src-r-${s.sourceKey}`
                )
              }

              if (this.viewData.sessionSources.length > 0) {
                Text(herL('Coding Sessions'))
                  .fontSize(12.5)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.inkSecondary)
                  .padding({ top: 6 })
                ForEach(
                  this.viewData.sessionSources,
                  (s: HerDeliverySourceOptionDto) => {
                    this.renderSourceRow(s.sourceKey, s.name, s.count, s.deleted)
                  },
                  (s: HerDeliverySourceOptionDto) => `src-s-${s.sourceKey}`
                )
              }

              if (this.viewData.silentRoutinesCount > 0) {
                Text(
                  herL(
                    '%lld more routines haven’t sent a file, so they aren’t listed.',
                    this.viewData.silentRoutinesCount
                  )
                )
                  .fontSize(12)
                  .fontColor(this.palette.inkTertiary)
                  .padding({ top: 6 })
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }
          .align(Alignment.Top)
          .constraintSize({ maxHeight: 380 })
        }
        .width('100%')
        .constraintSize({ maxWidth: 560 })
        .padding(20)
        .backgroundColor(this.palette.surface)
        .borderRadius({ topLeft: 24, topRight: 24 })
      }
      .width('100%')
      .height('100%')
    }
  }

  @Builder
  renderSourceRow(key: string, name: string, count: number, deleted: boolean) {
    Row({ space: 8 }) {
      Column({ space: 1 }) {
        Text(name)
          .fontSize(14.5)
          .fontWeight(this.sourceKey === key ? FontWeight.Bold : FontWeight.Regular)
          .fontColor(this.palette.ink)
          .maxLines(1)
        if (deleted) {
          Text(L('Deleted'))
            .fontSize(11)
            .fontColor(this.palette.inkTertiary)
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      if (count >= 0) {
        Text(`${count}`)
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
      }
      if (this.sourceKey === key) {
        HermeshSymbol({
          name: 'checkmark',
          sizeVp: 15,
          color: this.palette.brandAccent,
        })
      }
    }
    .width('100%')
    .padding({ left: 12, right: 12, top: 10, bottom: 10 })
    .backgroundColor(this.palette.surfaceElevated)
    .borderRadius(12)
    .opacity(count === 0 && this.sourceKey !== key ? 0.45 : 1.0)
    .enabled(count !== 0 || this.sourceKey === key)
    .onClick(() => {
      this.sourceKey = key;
      this.sourceLabel = name;
      this.sourcePickerOpen = false;
      this.reloadFiles();
    })
  }

  @Builder
  renderVersionPreviewModal() {
    if (this.selectedFile !== null) {
      Stack() {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor('#66000000')
          .onClick(() => {
            this.selectedFile = null;
          })

        Column({ space: 10 }) {
          Row({ space: 10 }) {
            Text(this.selectedFile.name)
              .fontSize(16)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .maxLines(1)
              .layoutWeight(1)

            Text(L('Reply'))
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.accentText)
              .onClick(() => {
                const f = this.selectedFile;
                if (f !== null) {
                  const ver = f.versions[this.selectedVersionIdx];
                  this.selectedFile = null;
                  if (ver !== undefined) {
                    draftPromptIntoHerChat('', ver.replyQuote);
                  }
                }
              })

            if (this.versionBytes !== null) {
              Text(L('Save'))
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.accentText)
                .onClick(() => {
                  const b = this.versionBytes;
                  const f = this.selectedFile;
                  if (b !== null && f !== null) {
                    AppStore.instance.saveBytesWithDocumentPicker(f.name, b);
                  }
                })
            }

            Text(L('Close'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .onClick(() => {
                this.selectedFile = null;
              })
          }
          .width('100%')

          if (this.selectedFile.versions.length > 1) {
            Scroll() {
              Row({ space: 6 }) {
                ForEach(
                  this.selectedFile.versions,
                  (_ver: HerDeliveryVersionDto, vIdx: number) => {
                    Text(herL('Version %lld', (this.selectedFile?.versions.length ?? 1) - vIdx))
                      .fontSize(12)
                      .fontWeight(this.selectedVersionIdx === vIdx ? FontWeight.Bold : FontWeight.Regular)
                      .fontColor(this.selectedVersionIdx === vIdx ? '#FFFFFF' : this.palette.ink)
                      .backgroundColor(
                        this.selectedVersionIdx === vIdx
                          ? this.palette.brandAccent
                          : this.palette.surfaceElevated
                      )
                      .borderRadius(12)
                      .padding({ left: 10, right: 10, top: 5, bottom: 5 })
                      .onClick(() => {
                        const f = this.selectedFile;
                        if (f !== null) {
                          this.openDeliverableModal(f, vIdx);
                        }
                      })
                  },
                  (ver: HerDeliveryVersionDto) => `vp-${ver.seq}`
                )
              }
            }
            .scrollable(ScrollDirection.Horizontal)
            .scrollBar(BarState.Off)
            .width('100%')
          }

          if (this.selectedFile.isLiveOfficeDoc || this.selectedFile.isLiveWorkbook) {
            Button(
              this.selectedFile.isLiveWorkbook
                ? herL('Open current workbook')
                : herL('View current document')
            )
              .width('100%')
              .height(38)
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(12)
              .onClick(() => {
                const f = this.selectedFile;
                if (f !== null) {
                  this.openOfficeOrWorkbookForDeliverable(f, this.selectedVersionIdx);
                }
              })
          }

          Scroll() {
            Column({ space: 10 }) {
              if (
                this.selectedFile.versions[this.selectedVersionIdx] !== undefined &&
                this.selectedFile.versions[this.selectedVersionIdx].text.length > 0
              ) {
                Text(this.selectedFile.versions[this.selectedVersionIdx].text)
                  .fontSize(13)
                  .fontColor(this.palette.inkSecondary)
                  .width('100%')
                  .padding(10)
                  .backgroundColor(this.palette.surfaceElevated)
                  .borderRadius(10)
              }

              if (this.versionPreviewImageB64.length > 0) {
                Image(`data:image/png;base64,${this.versionPreviewImageB64}`)
                  .width('100%')
                  .objectFit(ImageFit.Contain)
              } else {
                MarkdownView({
                  markdown: this.versionPreviewMarkdown,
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
        .height('84%')
        .padding(18)
        .backgroundColor(this.palette.surface)
        .borderRadius(22)
      }
      .width('100%')
      .height('100%')
    }
  }
}

// --- Shared Connector Tile (`HerConnectorTile` iOS Parity: #FFFFFF Tile / #171717 Green Terminal / Monogram) ---

@Component
struct HerConnectorTileView {
  @Prop connectorId: string = '';
  @Prop title: string = '';
  @Prop iconDataUri: string = '';
  @Prop isCommand: boolean = false;
  @Prop sizeVp: number = 36;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  private tileRadius(): number {
    if (this.sizeVp >= 72) return 18;
    if (this.sizeVp >= 44) return 11;
    return 9;
  }

  private rawIconPath(): string {
    return connectorRawfileIcon(this.connectorId);
  }

  private imageSizeVp(): number {
    if (isConnectorFullBleed(this.connectorId)) return this.sizeVp;
    return Math.round(this.sizeVp * 0.72);
  }

  build() {
    if (this.rawIconPath().length > 0) {
      Row() {
        Image($rawfile(this.rawIconPath()))
          .width(this.imageSizeVp())
          .height(this.imageSizeVp())
          .objectFit(isConnectorFullBleed(this.connectorId) ? ImageFit.Cover : ImageFit.Contain)
      }
      .width(this.sizeVp)
      .height(this.sizeVp)
      .borderRadius(this.tileRadius())
      .backgroundColor('#FFFFFF')
      .clip(true)
      .border({ width: 0.5, color: this.palette.border })
      .justifyContent(FlexAlign.Center)
      .alignItems(VerticalAlign.Center)
    } else if (this.iconDataUri.length > 0) {
      Row() {
        Image(this.iconDataUri)
          .width(Math.round(this.sizeVp * 0.76))
          .height(Math.round(this.sizeVp * 0.76))
          .objectFit(ImageFit.Contain)
      }
      .width(this.sizeVp)
      .height(this.sizeVp)
      .borderRadius(this.tileRadius())
      .backgroundColor('#FFFFFF')
      .clip(true)
      .border({ width: 0.5, color: this.palette.border })
      .justifyContent(FlexAlign.Center)
      .alignItems(VerticalAlign.Center)
    } else if (this.isCommand) {
      Row() {
        HermeshSymbol({
          name: 'terminal',
          sizeVp: Math.round(this.sizeVp * 0.46),
          color: '#22C55E',
        })
      }
      .width(this.sizeVp)
      .height(this.sizeVp)
      .borderRadius(this.tileRadius())
      .backgroundColor('#171717')
      .border({ width: 0.5, color: '#2E2E34' })
      .justifyContent(FlexAlign.Center)
      .alignItems(VerticalAlign.Center)
    } else {
      Row() {
        Text(connectorMonogram(this.title.length > 0 ? this.title : this.connectorId))
          .fontSize(Math.max(11, Math.round(this.sizeVp * 0.36)))
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.inkSecondary)
      }
      .width(this.sizeVp)
      .height(this.sizeVp)
      .borderRadius(this.tileRadius())
      .backgroundColor(this.palette.surfaceElevated)
      .border({ width: 0.5, color: this.palette.border })
      .justifyContent(FlexAlign.Center)
      .alignItems(VerticalAlign.Center)
    }
  }
}

// --- 7. `HerSettings` (3-Tab Hub: Work | Abilities | Settings) ---

@Component
struct HerSettingsPageView {
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State activeTab: string = AppStore.instance.getPref('herTab', 'work');
  @State searchOn: boolean | null = null;
  @State browserOn: boolean | null = null;
  @State memoryEmpty: boolean | null = null;
  @State memoryPagesCount: number = 0;
  @State skillsActiveCount: number = -1;
  @State skillsBrokenCount: number = 0;
  @State filesTotalCount: number = -1;
  @State routinesActiveCount: number = 0;
  @State totalConnectorsCount: number = 0;
  @State enabledConnectors: Array<HerConnectorItemDto> = [];
  @State connectorsAttentionCount: number = 0;
  @State channelsAccounts: Array<HerChannelAccountDto> = [];
  @State channelsAttentionCount: number = 0;
  @State modelGroups: Array<HerModelGroupDto> = [];
  @State fullAccessConfirmOpen: boolean = false;
  @State clearConfirmOpen: boolean = false;

  aboutToAppear(): void {
    this.loadAbilitySummaries();
  }

  private loadAbilitySummaries(): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    try {
      const rt: HerRoutineGroupDto = eng.her.getRoutines();
      this.routinesActiveCount = rt.active.length;
    } catch {
      // Optional summary
    }
    eng.her
      .loadDeliverables('', 'all')
      .then((deliv: HerDeliverablesViewDto) => {
        let count: number = 0;
        for (let i = 0; i < deliv.groups.length; i++) {
          count += deliv.groups[i].files.length;
        }
        this.filesTotalCount = count;
      })
      .catch(() => {});
    eng.her
      .loadSkills()
      .then((sk: HerSkillsViewDto) => {
        this.skillsActiveCount = sk.activeCount;
        this.skillsBrokenCount = sk.brokenSkills.length;
      })
      .catch(() => {});
    eng.her
      .loadMemory()
      .then((mem: HerMemoryDto) => {
        this.memoryEmpty = mem.isEmpty;
        this.memoryPagesCount = mem.pages.length;
      })
      .catch(() => {});
    eng.her
      .loadWebSearchSettings()
      .then((ws: HerWebSearchDto) => {
        this.searchOn = ws.enabled;
      })
      .catch(() => {});
    eng.her
      .loadBrowserSettings()
      .then((br: HerBrowserSettingsDto) => {
        this.browserOn = br.controlling;
      })
      .catch(() => {});
    eng.her
      .loadConnectors()
      .then((conn: HerConnectorsViewDto) => {
        this.totalConnectorsCount = conn.connected.length;
        const onList: Array<HerConnectorItemDto> = conn.connected.filter(
          (c: HerConnectorItemDto) => c.enabled
        );
        this.enabledConnectors = onList;
        this.connectorsAttentionCount = onList.filter(
          (c: HerConnectorItemDto) => c.needsOwnerAction
        ).length;
      })
      .catch(() => {});
    eng.her
      .loadChannels()
      .then((ch: HerChannelsViewDto) => {
        this.channelsAccounts = ch.accounts;
        this.channelsAttentionCount = ch.attentionCount;
      })
      .catch(() => {});
    eng.her
      .loadModelsAndProviders()
      .then((ms: HerModelsSettingsDto) => {
        this.modelGroups = ms.menuGroups;
      })
      .catch(() => {});
  }

  private activeMachine(): MachineDto | null {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.herState.machineId) {
        return this.world.machines[i];
      }
    }
    return null;
  }

  private isHerMachineOnline(): boolean {
    if (this.herState.statusPhase === 'offline') return false;
    const m: MachineDto | null = this.activeMachine();
    if (m !== null) return m.online;
    for (let i = 0; i < this.herState.availableMachines.length; i++) {
      if (this.herState.availableMachines[i].machineId === this.herState.machineId) {
        return this.herState.availableMachines[i].online;
      }
    }
    return true;
  }

  private canRemoteDesktop(): boolean {
    const m = this.activeMachine();
    if (m === null) return false;
    return !m.local && m.online && m.screenAvailable && !m.screenOff;
  }

  private normalizedPermissionMode(): string {
    if (this.herState.permissionMode === 'bypass-permissions') return 'bypass-permissions';
    if (this.herState.permissionMode === 'auto') return 'auto';
    return 'manual';
  }

  private pastelColor(hex6: string): string {
    const baseHex: string = this.palette.isDark ? '#17171A' : '#FFFFFF';
    const alpha: number = this.palette.isDark ? 0.28 : 0.26;
    return blendHexOverBase(hex6, baseHex, alpha);
  }

  private currentRoutinesActiveCount(): number {
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      try {
        return eng.her.getRoutines().active.length;
      } catch {
        // Fallback to cached count
      }
    }
    return this.routinesActiveCount;
  }

  private filesCardSubtitle(): string {
    if (this.herState.newDeliveriesCount > 0) {
      return herL('%lld new', this.herState.newDeliveriesCount);
    }
    if (this.filesTotalCount > 0) {
      return L('%lld files', this.filesTotalCount);
    }
    if (this.filesTotalCount === 0) {
      return herL('None Yet');
    }
    return '';
  }

  private filesCardTone(): string {
    return this.herState.newDeliveriesCount > 0 ? 'active' : 'plain';
  }

  private routinesCardSubtitle(): string {
    if (this.herState.routinesDot === 'failed') {
      return herL('Last run failed');
    }
    if (this.herState.routinesDot === 'running') {
      return L('Running…');
    }
    const active: number = this.currentRoutinesActiveCount();
    if (active > 0) {
      return herL('%lld on', active);
    }
    return herL('None Yet');
  }

  private routinesCardTone(): string {
    if (this.herState.routinesDot === 'failed') return 'attention';
    if (this.herState.routinesDot === 'running') return 'active';
    return 'plain';
  }

  private memoryCardSubtitle(): string {
    if (this.memoryEmpty === true) return herL('Nothing Yet');
    if (this.memoryEmpty === false) {
      return this.memoryPagesCount > 0
        ? L('%lld files', this.memoryPagesCount)
        : herL('her.status.on');
    }
    return '';
  }

  private skillsCardSubtitle(): string {
    if (this.skillsBrokenCount > 0) {
      return herL('%lld skills didn’t load', this.skillsBrokenCount);
    }
    if (this.skillsActiveCount > 0) {
      return herL('%lld on', this.skillsActiveCount);
    }
    if (this.skillsActiveCount === 0) {
      return herL('None Yet');
    }
    return '';
  }

  private skillsCardTone(): string {
    return this.skillsBrokenCount > 0 ? 'attention' : 'plain';
  }

  private formattedModelLine(): string {
    const title: string = resolveModelDisplayTitle(
      this.herState.currentModel,
      this.modelGroups,
      false
    );
    if (
      this.herState.currentThinking.length > 0 &&
      this.herState.currentThinking !== 'default'
    ) {
      return `${title} · ${thinkingLevelLabel(this.herState.currentThinking)}`;
    }
    return title;
  }

  private trayRoom(): number {
    return this.enabledConnectors.length > 4 ? 3 : 4;
  }

  private async applyPermissionMode(mode: string): Promise<void> {
    const client = getEngineClient();
    if (client === null || this.herState.machineId.length === 0 || this.herState.botId.length === 0) {
      return;
    }
    triggerLightHaptic();
    try {
      const req: SetHerAssistantModeReqDto = {
        machineId: this.herState.machineId,
        botId: this.herState.botId,
        permissionMode: mode,
      };
      await client.setHerAssistantMode(req);
      if (mode === 'bypass-permissions') {
        AppStore.instance.showToast(herL('%@ has full access', this.herState.botName));
      }
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title: '',
          trailingIcon: this.canRemoteDesktop() ? 'display' : '',
          trailingLabel: this.canRemoteDesktop() ? L('Remote Desktop') : '',
          palette: this.palette,
          onTrailing: () => {
            const m = this.activeMachine();
            if (m !== null) {
              AppStore.instance.openRemoteDesktopWithAuth(
                m.machineId,
                m.name,
                m.platform.toLowerCase().includes('linux')
              );
            }
          },
        })

        Scroll() {
          Column({ space: 16 }) {
            // Avatar Hero (88vp HerAvatar + Name + Lit EnvironmentBadge Runs On Row)
            Column({ space: 7 }) {
              HerAvatarView({
                sizeVp: 88,
                busy: this.herState.busyText.length > 0,
                asleep: this.herState.statusPhase === 'offline',
                greet: false,
              })
              Text(this.herState.botName)
                .fontSize(21)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)

              Row({ space: 6 }) {
                Row()
                  .width(7)
                  .height(7)
                  .borderRadius(3.5)
                  .backgroundColor(
                    this.isHerMachineOnline() ? this.palette.success : this.palette.inkTertiary
                  )
                Text(herL('Runs on'))
                  .fontSize(13)
                  .fontColor(this.palette.inkSecondary)
                EnvironmentBadgeView({
                  platform: this.activeMachine()?.platform ?? 'macos',
                  machineName: this.herState.machineName,
                  online: this.isHerMachineOnline(),
                  sizeVp: 18,
                  tiled: false,
                  showDot: false,
                  isDark: this.palette.isDark,
                })
                Text(this.herState.machineName)
                  .fontSize(13)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
                  .maxLines(1)
              }
              .alignItems(VerticalAlign.Center)
            }
            .width('100%')
            .alignItems(HorizontalAlign.Center)

            // 3-Tab Capsule (`Work` | `Abilities` | `Settings`)
            Row({ space: 4 }) {
              this.renderHubTab(
                'work',
                'checklist',
                herL('Work'),
                this.herState.routinesDot === 'failed' && this.activeTab !== 'work'
              )
              this.renderHubTab('abilities', 'puzzlepiece', herL('Abilities'), false)
              this.renderHubTab('settings', 'gearshape', L('Settings'), false)
            }
            .width('100%')
            .padding(4)
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(25)
            .border({ width: 0.5, color: this.palette.borderSubtle })

            if (this.activeTab === 'work') {
              this.renderWorkTab()
            } else if (this.activeTab === 'abilities') {
              this.renderAbilitiesTab()
            } else {
              this.renderSettingsTab()
            }
          }
          .width('100%')
          .padding({ left: 16, right: 16, top: 4, bottom: 28 })
        }
        .align(Alignment.Top)
        .layoutWeight(1)
        .width('100%')
      }
      .width('100%')
      .height('100%')

      // Full Access Confirmation Dialog
      if (this.fullAccessConfirmOpen) {
        Stack() {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              this.fullAccessConfirmOpen = false;
            })

          Column({ space: 14 }) {
            Text(herL('Give “%@” full access?', this.herState.botName))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)

            Text(
              herL(
                'It acts on %@ without asking you, and so do the agents and scheduled tasks it starts. Her reads web pages and messages from anyone, so turn this on only if you trust everything on that machine to it.',
                this.herState.machineName
              )
            )
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)

            Row({ space: 10 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(40)
                .fontSize(13.5)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(12)
                .onClick(() => {
                  this.fullAccessConfirmOpen = false;
                })

              Button(herL('Turn On Full Access'))
                .layoutWeight(1)
                .height(40)
                .fontSize(13.5)
                .backgroundColor(this.palette.danger)
                .fontColor('#FFFFFF')
                .borderRadius(12)
                .onClick(() => {
                  this.fullAccessConfirmOpen = false;
                  this.applyPermissionMode('bypass-permissions');
                })
            }
            .width('100%')
          }
          .width('86%')
          .constraintSize({ maxWidth: 400 })
          .padding(20)
          .backgroundColor(this.palette.surface)
          .borderRadius(20)
        }
        .width('100%')
        .height('100%')
      }

      // Clear Conversation Confirmation Dialog
      if (this.clearConfirmOpen) {
        Stack() {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              this.clearConfirmOpen = false;
            })

          Column({ space: 14 }) {
            Text(herL('Clear your chat with “%@”?', this.herState.botName))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)

            Text(
              herL(
                'The chat history is cleared and the work it is doing stops. What it remembers, its files, scheduled tasks and settings stay.'
              )
            )
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)

            Row({ space: 10 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(40)
                .fontSize(13.5)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(12)
                .onClick(() => {
                  this.clearConfirmOpen = false;
                })

              Button(L('Clear'))
                .layoutWeight(1)
                .height(40)
                .fontSize(13.5)
                .backgroundColor(this.palette.danger)
                .fontColor('#FFFFFF')
                .borderRadius(12)
                .onClick(() => {
                  this.clearConfirmOpen = false;
                  const eng = AppStore.instance.getEngine();
                  if (eng !== null) {
                    eng.her.clearConversation().then(() => {
                      AppStore.instance.showToast(herL('Chat cleared'));
                    });
                  }
                })
            }
            .width('100%')
          }
          .width('86%')
          .constraintSize({ maxWidth: 400 })
          .padding(20)
          .backgroundColor(this.palette.surface)
          .borderRadius(20)
        }
        .width('100%')
        .height('100%')
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderHubTab(id: string, symbolName: string, title: string, showAttentionDot: boolean) {
    Row({ space: 6 }) {
      HermeshSymbol({
        name: symbolName,
        sizeVp: 15,
        color: this.activeTab === id ? this.palette.ink : this.palette.inkSecondary,
      })
      Text(title)
        .fontSize(13.5)
        .fontWeight(this.activeTab === id ? FontWeight.Bold : FontWeight.Medium)
        .fontColor(this.activeTab === id ? this.palette.ink : this.palette.inkSecondary)
        .maxLines(1)
      if (showAttentionDot) {
        Row()
          .width(7)
          .height(7)
          .borderRadius(3.5)
          .backgroundColor(this.palette.indicatorOrange)
      }
    }
    .layoutWeight(1)
    .height(42)
    .borderRadius(21)
    .backgroundColor(this.activeTab === id ? this.palette.surface : 'transparent')
    .shadow(
      this.activeTab === id
        ? { radius: 8, color: this.palette.isDark ? '#38000000' : '#14000000', offsetX: 0, offsetY: 2 }
        : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
    )
    .justifyContent(FlexAlign.Center)
    .alignItems(VerticalAlign.Center)
    .onClick(() => {
      if (this.activeTab !== id) {
        triggerLightHaptic();
        this.activeTab = id;
        AppStore.instance.setPref('herTab', id);
        this.loadAbilitySummaries();
      }
    })
  }

  @Builder
  renderEntryCard(
    title: string,
    symbolName: string,
    status: string,
    statusTone: string,
    routeKind: string,
    tintHexA: string,
    tintHexB: string
  ) {
    Stack({ alignContent: Alignment.BottomEnd }) {
      Column({ space: 4 }) {
        Text(title)
          .fontSize(18)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
        if (status.length > 0) {
          Row({ space: 5 }) {
            if (statusTone === 'attention') {
              Row()
                .width(8)
                .height(8)
                .borderRadius(4)
                .backgroundColor(this.palette.indicatorOrange)
            }
            Text(status)
              .fontSize(13)
              .fontWeight(statusTone === 'plain' ? FontWeight.Regular : FontWeight.Medium)
              .fontColor(
                statusTone === 'attention'
                  ? this.palette.indicatorOrange
                  : statusTone === 'active'
                    ? this.palette.brandAccent
                    : this.palette.inkSecondary
              )
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .alignItems(VerticalAlign.Center)
        }
      }
      .width('100%')
      .height('100%')
      .alignItems(HorizontalAlign.Start)

      Row() {
        HermeshSymbol({
          name: symbolName,
          sizeVp: 22,
          color: this.palette.inkSecondary,
        })
      }
      .opacity(0.78)
    }
    .layoutWeight(1)
    .height(106)
    .padding({ left: 16, right: 16, top: 15, bottom: 14 })
    .backgroundColor(this.palette.surface)
    .linearGradient({
      angle: 135,
      colors: [
        [this.pastelColor(tintHexA), 0.0],
        [this.pastelColor(tintHexB), 1.0],
      ],
    })
    .borderRadius(26)
    .border({ width: 0.5, color: this.palette.border })
    .shadow({
      radius: 14,
      color: this.palette.isDark ? '#33000000' : '#104B4660',
      offsetX: 0,
      offsetY: 4,
    })
    .onClick(() => {
      triggerLightHaptic();
      AppStore.instance.pushRoute(createRouteEntry(routeKind));
    })
  }

  @Builder
  renderWorkTab() {
    // iOS parity: ONLY Files + Scheduled Tasks side-by-side (Progress lives on the Her conversation header)
    Row({ space: 10 }) {
      this.renderEntryCard(
        L('Files'),
        'tray',
        this.filesCardSubtitle(),
        this.filesCardTone(),
        'HerFiles',
        '#8F9BF0',
        '#F29BC0'
      )
      this.renderEntryCard(
        herL('Scheduled Tasks'),
        'clock',
        this.routinesCardSubtitle(),
        this.routinesCardTone(),
        'Routines',
        '#F29BC0',
        '#B59CF2'
      )
    }
    .width('100%')
  }

  @Builder
  renderConnectorTrayCard() {
    Column({ space: 12 }) {
      Row({ space: 6 }) {
        Text(herL('Connectors'))
          .fontSize(18)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
        Blank()
        if (this.connectorsAttentionCount > 0) {
          Row({ space: 5 }) {
            Row()
              .width(8)
              .height(8)
              .borderRadius(4)
              .backgroundColor(this.palette.indicatorOrange)
            Text(herL('%lld need attention', this.connectorsAttentionCount))
              .fontSize(13)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.indicatorOrange)
          }
          .alignItems(VerticalAlign.Center)
        } else if (this.totalConnectorsCount === 0) {
          Text(herL('None Yet'))
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
        } else {
          Text(herL('%lld on', this.enabledConnectors.length))
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
        }
        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 14,
          color: this.palette.inkTertiary,
        })
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)
      .onClick(() => {
        triggerLightHaptic();
        AppStore.instance.pushRoute(createRouteEntry('HerConnectors'));
      })

      Row({ space: 12 }) {
        ForEach(
          this.enabledConnectors.slice(0, this.trayRoom()),
          (c: HerConnectorItemDto) => {
            Column({ space: 5 }) {
              Stack({ alignContent: Alignment.TopEnd }) {
                HerConnectorTileView({
                  connectorId: c.curatedId.length > 0 ? c.curatedId : c.name,
                  title: c.title,
                  iconDataUri: c.iconDataUri,
                  isCommand: c.isCommand,
                  sizeVp: 46,
                  palette: this.palette,
                })

                if (c.needsOwnerAction) {
                  Row()
                    .width(11)
                    .height(11)
                    .borderRadius(6)
                    .backgroundColor(this.palette.indicatorOrange)
                    .border({ width: 1.5, color: this.palette.surface })
                }
              }
              .width(46)
              .height(46)

              Text(c.title)
                .fontSize(11)
                .fontColor(this.palette.inkSecondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .constraintSize({ maxWidth: 58 })
            }
            .alignItems(HorizontalAlign.Center)
            .onClick(() => {
              triggerLightHaptic();
              AppStore.instance.pushRoute(createRouteEntry('HerConnector', c.name));
            })
          },
          (c: HerConnectorItemDto) => `tray-${c.name}-${c.needsOwnerAction}-${c.isCommand}`
        )

        if (this.enabledConnectors.length > this.trayRoom()) {
          Column({ space: 5 }) {
            Row() {
              Text(`+${this.enabledConnectors.length - this.trayRoom()}`)
                .fontSize(14.5)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)
            }
            .width(46)
            .height(46)
            .borderRadius(11)
            .backgroundColor(this.palette.surfaceElevated)
            .border({ width: 0.5, color: this.palette.border })
            .justifyContent(FlexAlign.Center)
            .alignItems(VerticalAlign.Center)

            Text(L('More'))
              .fontSize(11)
              .fontColor(this.palette.inkSecondary)
              .maxLines(1)
          }
          .alignItems(HorizontalAlign.Center)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.pushRoute(createRouteEntry('HerConnectors'));
          })
        }

        // Solid 1.2vp `+` Add tile matching iOS HerConnectorTray
        Column({ space: 5 }) {
          Row() {
            HermeshSymbol({
              name: 'plus',
              sizeVp: 20,
              color: this.palette.inkSecondary,
            })
          }
          .width(46)
          .height(46)
          .borderRadius(11)
          .border({ width: 1.2, color: this.palette.inkTertiary, style: BorderStyle.Solid })
          .justifyContent(FlexAlign.Center)
          .alignItems(VerticalAlign.Center)

          Text(L('Add'))
            .fontSize(11)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
        }
        .alignItems(HorizontalAlign.Center)
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.pushRoute(createRouteEntry('HerConnectors'));
        })
      }
      .width('100%')
      .alignItems(VerticalAlign.Top)
    }
    .width('100%')
    .padding({ left: 16, right: 16, top: 15, bottom: 13 })
    .backgroundColor(this.palette.surface)
    .linearGradient({
      angle: 135,
      colors: [
        [this.pastelColor('#8F9BF0'), 0.0],
        [this.pastelColor('#7FC4EA'), 1.0],
      ],
    })
    .borderRadius(26)
    .border({ width: 0.5, color: this.palette.border })
    .shadow({
      radius: 14,
      color: this.palette.isDark ? '#33000000' : '#104B4660',
      offsetX: 0,
      offsetY: 4,
    })
  }

  @Builder
  renderChannelsCard() {
    Column({ space: 10 }) {
      Row({ space: 6 }) {
        Text(herL('Channels'))
          .fontSize(18)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
        Blank()
        if (this.channelsAttentionCount > 0) {
          Row({ space: 5 }) {
            Row()
              .width(8)
              .height(8)
              .borderRadius(4)
              .backgroundColor(this.palette.indicatorOrange)
            Text(herL('%lld need attention', this.channelsAttentionCount))
              .fontSize(13)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.indicatorOrange)
          }
          .alignItems(VerticalAlign.Center)
        } else if (this.channelsAccounts.length > 0) {
          Text(herL('%lld connected', this.channelsAccounts.length))
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
        } else {
          Text(herL('None Yet'))
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
        }
        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 14,
          color: this.palette.inkTertiary,
        })
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      if (this.channelsAccounts.length > 0) {
        Row({ space: 10 }) {
          ForEach(
            this.channelsAccounts.slice(0, 5),
            (a: HerChannelAccountDto) => {
              Stack({ alignContent: Alignment.TopEnd }) {
                Image($rawfile(channelRawfileIcon(a.kind)))
                  .width(32)
                  .height(32)
                  .borderRadius(8)
                  .objectFit(ImageFit.Contain)
                  .border({ width: 0.5, color: this.palette.border })
                if (a.warns || !a.claimed) {
                  Row()
                    .width(9)
                    .height(9)
                    .borderRadius(5)
                    .backgroundColor(this.palette.indicatorOrange)
                    .border({ width: 1.2, color: this.palette.surface })
                }
              }
              .width(32)
              .height(32)
            },
            (a: HerChannelAccountDto) => `chc-${a.id}-${a.warns}-${a.claimed}`
          )
        }
        .width('100%')
      } else {
        Row({ space: 8 }) {
          Image($rawfile(channelRawfileIcon('weixin')))
            .width(28)
            .height(28)
            .borderRadius(7)
            .border({ width: 0.5, color: this.palette.border })
            .opacity(0.88)
          Image($rawfile(channelRawfileIcon('feishu')))
            .width(28)
            .height(28)
            .borderRadius(7)
            .border({ width: 0.5, color: this.palette.border })
            .opacity(0.88)
          Image($rawfile(channelRawfileIcon('telegram')))
            .width(28)
            .height(28)
            .borderRadius(7)
            .border({ width: 0.5, color: this.palette.border })
            .opacity(0.88)
        }
        .width('100%')
      }
    }
    .width('100%')
    .padding({ left: 16, right: 16, top: 15, bottom: 14 })
    .backgroundColor(this.palette.surface)
    .linearGradient({
      angle: 135,
      colors: [
        [this.pastelColor('#7FC4EA'), 0.0],
        [this.pastelColor('#F29BC0'), 1.0],
      ],
    })
    .borderRadius(26)
    .border({ width: 0.5, color: this.palette.border })
    .shadow({
      radius: 14,
      color: this.palette.isDark ? '#33000000' : '#104B4660',
      offsetX: 0,
      offsetY: 4,
    })
    .onClick(() => {
      triggerLightHaptic();
      AppStore.instance.pushRoute(createRouteEntry('HerChannels'));
    })
  }

  @Builder
  renderAbilitiesTab() {
    Column({ space: 10 }) {
      Row({ space: 10 }) {
        this.renderEntryCard(
          herL('Memory'),
          'brain',
          this.memoryCardSubtitle(),
          'plain',
          'HerMemory',
          '#8F9BF0',
          '#F29BC0'
        )
        this.renderEntryCard(
          herL('Skills'),
          'book',
          this.skillsCardSubtitle(),
          this.skillsCardTone(),
          'HerSkills',
          '#F29BC0',
          '#B59CF2'
        )
      }
      .width('100%')

      this.renderConnectorTrayCard()

      this.renderChannelsCard()

      Row({ space: 10 }) {
        this.renderEntryCard(
          herL('Web Search'),
          'magnifyingglass',
          this.searchOn === null ? '' : this.searchOn ? herL('her.status.on') : herL('her.status.off'),
          'plain',
          'HerSearch',
          '#7FC4EA',
          '#8F9BF0'
        )
        this.renderEntryCard(
          herL('Browser'),
          'macwindow',
          this.browserOn === null ? '' : this.browserOn ? herL('her.status.on') : herL('her.status.off'),
          'plain',
          'HerBrowser',
          '#B59CF2',
          '#7FC4EA'
        )
      }
      .width('100%')
    }
    .width('100%')
  }

  @Builder
  renderSettingsTab() {
    Column({ space: 14 }) {
      Column() {
        // Model Row (cleanly formatted display title)
        Row({ space: 8 }) {
          Text(L('Model'))
            .fontSize(15)
            .fontColor(this.palette.ink)
          Blank()
          Text(this.formattedModelLine())
            .fontSize(14)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .constraintSize({ maxWidth: '62%' })
          HermeshSymbol({
            name: 'chevron.right',
            sizeVp: 14,
            color: this.palette.inkTertiary,
          })
        }
        .width('100%')
        .padding(16)
        .alignItems(VerticalAlign.Center)
        .onClick(() => {
          AppStore.instance.pushRoute(createRouteEntry('HerModel'));
        })

        Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 16 })

        // Before Acting Mode (`Ask Me` | `Auto` | `Full Access`)
        Column({ space: 8 }) {
          Text(herL('Before Acting'))
            .fontSize(15)
            .fontColor(this.palette.ink)

          Row({ space: 4 }) {
            this.renderModeChoice('manual', herL('Ask Me'))
            this.renderModeChoice('auto', herL('Auto'))
            this.renderModeChoice('bypass-permissions', L('Full Access'))
          }
          .width('100%')
          .padding(3)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(12)
        }
        .width('100%')
        .padding(16)
        .alignItems(HorizontalAlign.Start)

        Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 16 })

        // Notifications Mute Switch
        Row() {
          Text(L('Notifications'))
            .fontSize(15)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
          Toggle({ type: ToggleType.Switch, isOn: !this.herState.muted })
            .selectedColor(this.palette.brandAccent)
            .onChange((isOn: boolean) => {
              const eng = AppStore.instance.getEngine();
              if (eng !== null && isOn === this.herState.muted) {
                eng.her.setMuted(!isOn);
              }
            })
        }
        .width('100%')
        .padding(16)
        .alignItems(VerticalAlign.Center)
      }
      .width('100%')
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.border })

      // Environment Row
      Row({ space: 8 }) {
        Text(L('Environment'))
          .fontSize(15)
          .fontColor(this.palette.ink)
        Blank()
        EnvironmentBadgeView({
          platform: this.activeMachine()?.platform ?? 'macos',
          machineName: this.herState.machineName,
          online: this.isHerMachineOnline(),
          sizeVp: 18,
          tiled: false,
          showDot: true,
          isDark: this.palette.isDark,
        })
        Text(this.herState.machineName)
          .fontSize(14)
          .fontColor(this.palette.inkSecondary)
        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 14,
          color: this.palette.inkTertiary,
        })
      }
      .width('100%')
      .padding(16)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.border })
      .alignItems(VerticalAlign.Center)
      .onClick(() => {
        AppStore.instance.pushRoute(createRouteEntry('HerEnvironment'));
      })

      // Clear Conversation Row
      Row() {
        Text(herL('Clear Conversation'))
          .fontSize(15)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.danger)
      }
      .width('100%')
      .padding(16)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.border })
      .onClick(() => {
        this.clearConfirmOpen = true;
      })
    }
    .width('100%')
  }

  @Builder
  renderModeChoice(modeId: string, label: string) {
    Row() {
      Text(label)
        .fontSize(12.5)
        .fontWeight(this.normalizedPermissionMode() === modeId ? FontWeight.Bold : FontWeight.Regular)
        .fontColor(this.normalizedPermissionMode() === modeId ? this.palette.ink : this.palette.inkSecondary)
    }
    .layoutWeight(1)
    .height(30)
    .borderRadius(9)
    .backgroundColor(this.normalizedPermissionMode() === modeId ? this.palette.surface : 'transparent')
    .justifyContent(FlexAlign.Center)
    .onClick(() => {
      if (modeId === 'bypass-permissions') {
        this.fullAccessConfirmOpen = true;
      } else if (modeId !== this.normalizedPermissionMode()) {
        this.applyPermissionMode(modeId);
      }
    })
  }
}

// --- 8, 9 & 10. `HerModel`, `HerModelChoice`, `HerProvider` Pages ---

@Component
struct HerProviderTileView {
  @Prop providerId: string = '';
  @Prop providerName: string = '';
  @Prop sizeVp: number = 34;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  private resolvedAgentKey(): string {
    return resolveProviderAgentKey(this.providerId);
  }

  build() {
    if (this.resolvedAgentKey().length > 0) {
      AgentLogoView({
        agentId: this.resolvedAgentKey(),
        sizeVp: this.sizeVp,
        isDark: this.palette.isDark,
      })
    } else {
      Row() {
        Text((this.providerName.length > 0 ? this.providerName : this.providerId).slice(0, 1).toUpperCase())
          .fontSize(Math.round(this.sizeVp * 0.42))
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.inkSecondary)
      }
      .width(this.sizeVp)
      .height(this.sizeVp)
      .borderRadius(Math.round(this.sizeVp * 0.26))
      .backgroundColor(this.palette.surfaceElevated)
      .border({ width: 0.5, color: this.palette.borderSubtle })
      .justifyContent(FlexAlign.Center)
      .alignItems(VerticalAlign.Center)
    }
  }
}

@Component
struct HerModelPageView {
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State settings: HerModelsSettingsDto | null = null;
  @State loading: boolean = true;
  @State errorText: string = '';
  @State oauthBusy: boolean = false;

  @State confirmForgetChatGpt: boolean = false;
  @State confirmDisconnectOpenCode: boolean = false;

  @State keyModalOpen: boolean = false;
  @State keyModalIsPlan: boolean = false;
  @State keyModalChoices: Array<HerProviderRowDto> = [];
  @State chosenKeyProvider: HerProviderRowDto | null = null;
  @State apiKeyDraft: string = '';
  @State savingKey: boolean = false;

  aboutToAppear(): void {
    this.reloadModels();
  }

  private async reloadModels(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    this.loading = true;
    try {
      this.settings = await eng.her.loadModelsAndProviders();
      this.errorText = '';
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.loading = false;
    }
  }

  private currentThinkingChoices(s: HerModelsSettingsDto): Array<string> {
    for (let g = 0; g < s.menuGroups.length; g++) {
      const grp = s.menuGroups[g];
      for (let m = 0; m < grp.models.length; m++) {
        if (grp.models[m].id === s.currentModel) {
          const out: Array<string> = ['default'];
          for (let k = 0; k < grp.models[m].thinkingLevels.length; k++) {
            const lv = grp.models[m].thinkingLevels[k];
            if (!out.includes(lv)) out.push(lv);
          }
          return out;
        }
      }
    }
    return ['default', 'off', 'low', 'medium', 'high'];
  }

  private async signInSubscription(kind: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.oauthBusy) return;
    this.oauthBusy = true;
    try {
      const res = await eng.her.startProviderOAuth(kind, new SubPageConsoleLoopbackFetcher());
      if (res.state === 'connected') {
        AppStore.instance.showToast(
          kind === 'chatgpt' ? herL('Signed in to ChatGPT') : herL('Signed in to OpenCode Go')
        );
      } else if (res.errorMessage.length > 0) {
        AppStore.instance.showToast(res.errorMessage);
      }
      await this.reloadModels();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.oauthBusy = false;
    }
  }

  private async saveProviderKey(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const pv = this.chosenKeyProvider;
    const rawKey = this.apiKeyDraft.trim();
    // Wipe API key immediately from state
    this.apiKeyDraft = '';
    if (eng === null || pv === null || rawKey.length === 0 || this.savingKey) return;
    this.savingKey = true;
    try {
      await eng.her.setOnboardingApiKey(pv.id, rawKey);
      this.keyModalOpen = false;
      this.chosenKeyProvider = null;
      await this.reloadModels();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.savingKey = false;
    }
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title: L('Model'),
          palette: this.palette,
        })

        if (this.loading && this.settings === null) {
          Column() {
            MovingMarkView({ sizeVp: 26, isDark: this.palette.isDark })
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
          .alignItems(HorizontalAlign.Center)
        } else if (this.settings === null) {
          Column({ space: 10 }) {
            HermeshSymbol({
              name: 'exclamationmark.triangle',
              sizeVp: 34,
              color: this.palette.inkTertiary,
            })
            Text(this.errorText)
              .fontSize(14)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)
          }
          .width('100%')
          .layoutWeight(1)
          .padding(24)
          .justifyContent(FlexAlign.Center)
          .alignItems(HorizontalAlign.Center)
        } else {
          this.renderSettingsBody()
        }
      }
      .width('100%')
      .height('100%')

      if (this.keyModalOpen) {
        this.renderKeyModal()
      }

      if (this.confirmForgetChatGpt) {
        Stack() {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              this.confirmForgetChatGpt = false;
            })

          Column({ space: 14 }) {
            Text(herL('Forget the ChatGPT account?'))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)

            Text(
              herL(
                'Her stops using the subscription on %@, and its sign-in is deleted there.',
                this.herState.machineName
              )
            )
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)

            Row({ space: 10 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13.5)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(10)
                .onClick(() => {
                  this.confirmForgetChatGpt = false;
                })
              Button(herL('Forget Account'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13.5)
                .backgroundColor(this.palette.danger)
                .fontColor('#FFFFFF')
                .borderRadius(10)
                .onClick(() => {
                  this.confirmForgetChatGpt = false;
                  const eng = AppStore.instance.getEngine();
                  if (eng !== null) {
                    eng.her.removeProviderAuth('chatgpt', false).then(() => {
                      this.reloadModels();
                    });
                  }
                })
            }
            .width('100%')
          }
          .width('86%')
          .constraintSize({ maxWidth: 380 })
          .padding(20)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
        }
        .width('100%')
        .height('100%')
      }

      if (this.confirmDisconnectOpenCode) {
        Stack() {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              this.confirmDisconnectOpenCode = false;
            })

          Column({ space: 14 }) {
            Text(herL('Disconnect OpenCode Go?'))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)

            Text(
              herL(
                'Her stops using the OpenCode Go subscription on %@, and its sign-in is deleted there.',
                this.herState.machineName
              )
            )
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)

            Row({ space: 10 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13.5)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(10)
                .onClick(() => {
                  this.confirmDisconnectOpenCode = false;
                })
              Button(L('Disconnect'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13.5)
                .backgroundColor(this.palette.danger)
                .fontColor('#FFFFFF')
                .borderRadius(10)
                .onClick(() => {
                  this.confirmDisconnectOpenCode = false;
                  const eng = AppStore.instance.getEngine();
                  if (eng !== null) {
                    eng.her.removeProviderAuth('opencode', false).then(() => {
                      this.reloadModels();
                    });
                  }
                })
            }
            .width('100%')
          }
          .width('86%')
          .constraintSize({ maxWidth: 380 })
          .padding(20)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
        }
        .width('100%')
        .height('100%')
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderSettingsBody() {
    if (this.settings !== null) {
      Scroll() {
        Column({ space: 18 }) {
          // Active Model & Thinking Level
          Column({ space: 12 }) {
            Row({ space: 8 }) {
              Text(L('Model'))
                .fontSize(15)
                .fontColor(this.palette.ink)
              Blank()
              Text(resolveModelDisplayTitle(this.settings.currentModel, this.settings.menuGroups, true))
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .constraintSize({ maxWidth: '64%' })
              HermeshSymbol({
                name: 'chevron.right',
                sizeVp: 14,
                color: this.palette.inkTertiary,
              })
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)
            .onClick(() => {
              AppStore.instance.pushRoute(createRouteEntry('HerModelChoice'));
            })

            Divider().color(this.palette.borderSubtle).strokeWidth(0.5)

            Column({ space: 6 }) {
              Text(herL('Thinking'))
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
              Scroll() {
                Row({ space: 6 }) {
                  ForEach(
                    this.currentThinkingChoices(this.settings),
                    (lv: string) => {
                      Text(thinkingLevelLabel(lv))
                        .fontSize(12.5)
                        .fontWeight(
                          (this.settings?.currentThinking ?? '') === lv ? FontWeight.Bold : FontWeight.Regular
                        )
                        .fontColor(
                          (this.settings?.currentThinking ?? '') === lv ? '#FFFFFF' : this.palette.ink
                        )
                        .backgroundColor(
                          (this.settings?.currentThinking ?? '') === lv
                            ? this.palette.brandAccent
                            : this.palette.surfaceElevated
                        )
                        .borderRadius(14)
                        .padding({ left: 10, right: 10, top: 6, bottom: 6 })
                        .onClick(() => {
                          const eng = AppStore.instance.getEngine();
                          const cur = this.settings;
                          if (eng !== null && cur !== null && lv !== cur.currentThinking) {
                            eng.her.setModelAndThinking(cur.currentModel, lv).then(() => {
                              this.reloadModels();
                            });
                          }
                        })
                    },
                    (lv: string) => `thk-${lv}-${this.settings?.currentThinking ?? ''}`
                  )
                }
              }
              .scrollable(ScrollDirection.Horizontal)
              .scrollBar(BarState.Off)
              .width('100%')
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }
          .width('100%')
          .padding(16)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })

          // Subscriptions (ChatGPT & OpenCode Go)
          Column({ space: 8 }) {
            Text(herL('Use a Subscription'))
              .fontSize(13)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4 })

            Column() {
              // ChatGPT
              Row({ space: 10 }) {
                HerProviderTileView({
                  providerId: 'openai',
                  providerName: 'ChatGPT',
                  sizeVp: 34,
                  palette: this.palette,
                })

                Column({ space: 2 }) {
                  Text('ChatGPT')
                    .fontSize(15)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.ink)
                  Text(
                    this.settings.chatGpt.ready
                      ? L('Connected')
                      : this.settings.chatGpt.expired
                        ? herL('The sign-in expired; sign in again')
                        : herL('Sign in with a ChatGPT account')
                  )
                    .fontSize(12.5)
                    .fontColor(this.settings.chatGpt.expired ? this.palette.warning : this.palette.inkSecondary)
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)

                if (this.settings.chatGpt.ready) {
                  Button(herL('Forget Account'))
                    .height(32)
                    .fontSize(12.5)
                    .backgroundColor(this.palette.surfaceElevated)
                    .fontColor(this.palette.danger)
                    .borderRadius(16)
                    .onClick(() => {
                      this.confirmForgetChatGpt = true;
                    })
                } else {
                  Button(L('Sign In'))
                    .height(32)
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Medium)
                    .enabled(!this.oauthBusy)
                    .backgroundColor(this.palette.brandAccent)
                    .fontColor('#FFFFFF')
                    .borderRadius(16)
                    .onClick(() => {
                      this.signInSubscription('chatgpt');
                    })
                }
              }
              .width('100%')
              .padding(14)

              Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 58 })

              // OpenCode Go
              Row({ space: 10 }) {
                HerProviderTileView({
                  providerId: 'opencode-go',
                  providerName: 'OpenCode Go',
                  sizeVp: 34,
                  palette: this.palette,
                })

                Column({ space: 2 }) {
                  Text(herL('OpenCode Go'))
                    .fontSize(15)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.ink)
                  Text(
                    this.settings.openCode.ready
                      ? L('Connected')
                      : this.settings.openCode.userCode.length > 0
                        ? herL('Confirm code %@ in the browser…', this.settings.openCode.userCode)
                        : herL('Sign in with an OpenCode account (Go)')
                  )
                    .fontSize(12.5)
                    .fontColor(this.palette.inkSecondary)
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)

                if (this.settings.openCode.ready) {
                  Button(L('Disconnect'))
                    .height(32)
                    .fontSize(12.5)
                    .backgroundColor(this.palette.surfaceElevated)
                    .fontColor(this.palette.danger)
                    .borderRadius(16)
                    .onClick(() => {
                      this.confirmDisconnectOpenCode = true;
                    })
                } else {
                  Button(L('Sign In'))
                    .height(32)
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Medium)
                    .enabled(!this.oauthBusy)
                    .backgroundColor(this.palette.brandAccent)
                    .fontColor('#FFFFFF')
                    .borderRadius(16)
                    .onClick(() => {
                      this.signInSubscription('opencode');
                    })
                }
              }
              .width('100%')
              .padding(14)
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })

            Text(herL('Uses the account’s subscription; API keys are billed separately.'))
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4 })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          // Token Plans
          Column({ space: 8 }) {
            Text(herL('Token Plan'))
              .fontSize(13)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4 })

            Column() {
              ForEach(
                this.settings.addedPlans,
                (pv: HerProviderRowDto, idx: number) => {
                  this.renderProviderRow(pv, idx > 0)
                },
                (pv: HerProviderRowDto) => `ap-${pv.id}-${pv.shownCount}`
              )

              if (this.settings.availablePlans.length > 0) {
                if (this.settings.addedPlans.length > 0) {
                  Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 58 })
                }
                Row({ space: 10 }) {
                  Row() {
                    HermeshSymbol({
                      name: 'plus',
                      sizeVp: 16,
                      color: this.palette.ink,
                    })
                  }
                  .width(34)
                  .height(34)
                  .borderRadius(9)
                  .backgroundColor(this.palette.surfaceElevated)
                  .justifyContent(FlexAlign.Center)
                  .alignItems(VerticalAlign.Center)

                  Column({ space: 2 }) {
                    Text(herL('Connect a Token Plan'))
                      .fontSize(14.5)
                      .fontColor(this.palette.ink)
                    Text(herL('Connect a model plan you already have'))
                      .fontSize(12)
                      .fontColor(this.palette.inkSecondary)
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)
                }
                .width('100%')
                .padding(14)
                .alignItems(VerticalAlign.Center)
                .onClick(() => {
                  const plans: Array<HerProviderRowDto> = this.settings?.availablePlans ?? [];
                  this.keyModalIsPlan = true;
                  this.keyModalChoices = plans;
                  this.chosenKeyProvider = plans.length === 1 ? plans[0] : null;
                  this.apiKeyDraft = '';
                  this.keyModalOpen = true;
                })
              }
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          // API and Custom Services
          Column({ space: 8 }) {
            Text(herL('API and Custom Services'))
              .fontSize(13)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4 })

            Column() {
              ForEach(
                this.settings.configuredProviders,
                (pv: HerProviderRowDto, idx: number) => {
                  this.renderProviderRow(pv, idx > 0)
                },
                (pv: HerProviderRowDto) => `cp-${pv.id}-${pv.shownCount}`
              )

              if (this.settings.availableKeyProviders.length > 0) {
                if (this.settings.configuredProviders.length > 0) {
                  Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 58 })
                }
                Row({ space: 8 }) {
                  HermeshSymbol({
                    name: 'plus',
                    sizeVp: 15,
                    color: this.palette.accentText,
                  })
                  Text(herL('Add an API Service'))
                    .fontSize(14.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.accentText)
                }
                .width('100%')
                .padding(14)
                .alignItems(VerticalAlign.Center)
                .onClick(() => {
                  const keys: Array<HerProviderRowDto> = this.settings?.availableKeyProviders ?? [];
                  this.keyModalIsPlan = false;
                  this.keyModalChoices = keys;
                  this.chosenKeyProvider = keys.length === 1 ? keys[0] : null;
                  this.apiKeyDraft = '';
                  this.keyModalOpen = true;
                })
              }
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .padding(16)
      }
      .align(Alignment.Top)
      .layoutWeight(1)
      .width('100%')
    }
  }

  @Builder
  renderProviderRow(pv: HerProviderRowDto, showTopDivider: boolean) {
    Column() {
      if (showTopDivider) {
        Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 58 })
      }
      Row({ space: 10 }) {
        HerProviderTileView({
          providerId: pv.id,
          providerName: pv.name,
          sizeVp: 34,
          palette: this.palette,
        })

        Column({ space: 2 }) {
          Text(pv.name)
            .fontSize(15)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
          Text(herL('%lld of %lld models shown', pv.shownCount, pv.modelsCount))
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
          if (pv.listingError.length > 0) {
            Text(pv.listingError)
              .fontSize(11.5)
              .fontColor(this.palette.warning)
              .maxLines(1)
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 14,
          color: this.palette.inkTertiary,
        })
      }
      .width('100%')
      .padding(14)
      .alignItems(VerticalAlign.Center)
      .onClick(() => {
        AppStore.instance.pushRoute(createRouteEntry('HerProvider', pv.id));
      })
    }
  }

  @Builder
  renderKeyModal() {
    Stack({ alignContent: Alignment.Bottom }) {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.apiKeyDraft = '';
          this.keyModalOpen = false;
        })

      Column({ space: 14 }) {
        Row() {
          Text(this.keyModalIsPlan ? herL('Connect a Token Plan') : herL('Add an API Service'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Blank()
          Text(L('Cancel'))
            .fontSize(14)
            .fontColor(this.palette.inkSecondary)
            .onClick(() => {
              this.apiKeyDraft = '';
              this.keyModalOpen = false;
            })
        }
        .width('100%')

        if (this.chosenKeyProvider === null) {
          Scroll() {
            Column({ space: 8 }) {
              ForEach(
                this.keyModalChoices,
                (c: HerProviderRowDto) => {
                  Row({ space: 10 }) {
                    HerProviderTileView({
                      providerId: c.id,
                      providerName: c.name,
                      sizeVp: 34,
                      palette: this.palette,
                    })
                    Text(c.name)
                      .fontSize(15)
                      .fontColor(this.palette.ink)
                      .layoutWeight(1)
                    HermeshSymbol({
                      name: 'chevron.right',
                      sizeVp: 14,
                      color: this.palette.inkTertiary,
                    })
                  }
                  .width('100%')
                  .padding(12)
                  .backgroundColor(this.palette.surfaceElevated)
                  .borderRadius(12)
                  .alignItems(VerticalAlign.Center)
                  .onClick(() => {
                    this.chosenKeyProvider = c;
                  })
                },
                (c: HerProviderRowDto) => `kmc-${c.id}`
              )
            }
          }
          .align(Alignment.Top)
          .constraintSize({ maxHeight: 320 })
        } else {
          this.renderKeyEntryForm()
        }
      }
      .width('100%')
      .constraintSize({ maxWidth: 540 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius({ topLeft: 24, topRight: 24 })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderKeyEntryForm() {
    if (this.chosenKeyProvider !== null) {
      Column({ space: 12 }) {
        Row({ space: 10 }) {
          HerProviderTileView({
            providerId: this.chosenKeyProvider.id,
            providerName: this.chosenKeyProvider.name,
            sizeVp: 40,
            palette: this.palette,
          })
          Text(this.chosenKeyProvider.name)
            .fontSize(16)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
        }
        .width('100%')

        TextInput({
          text: this.apiKeyDraft,
          placeholder: L('API Key'),
        })
          .type(InputType.Password)
          .width('100%')
          .height(42)
          .fontSize(14)
          .fontColor(this.palette.ink)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(12)
          .onChange((v: string) => {
            this.apiKeyDraft = v;
          })
          .onSubmit(() => {
            this.saveProviderKey();
          })

        if (this.chosenKeyProvider.keyUrl.length > 0) {
          Text(herL('Get a Key'))
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.accentText)
            .onClick(() => {
              const url: string = this.chosenKeyProvider?.keyUrl ?? '';
              if (url.length > 0) {
                AppStore.instance.openExternalUrl(url);
              }
            })
        }

        Button(this.savingKey ? herL('Checking…') : L('Save'))
          .width('100%')
          .height(42)
          .fontSize(14.5)
          .fontWeight(FontWeight.Medium)
          .enabled(!this.savingKey && this.apiKeyDraft.trim().length > 0)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(12)
          .onClick(() => {
            this.saveProviderKey();
          })
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
  }
}

@Component
struct HerModelChoicePageView {
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State query: string = '';
  @State groups: Array<HerModelGroupDto> = [];
  @State currentModel: string = '';

  aboutToAppear(): void {
    this.loadChoices();
  }

  private async loadChoices(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    try {
      const s = await eng.her.loadModelsAndProviders(this.query);
      this.groups = s.menuGroups;
      this.currentModel = s.currentModel;
    } catch {
      // Best-effort
    }
  }

  build() {
    Column() {
      HerSubPageHeader({
        title: L('Model'),
        palette: this.palette,
      })

      Column() {
        Row({ space: 6 }) {
          HermeshSymbol({
            name: 'magnifyingglass',
            sizeVp: 15,
            color: this.palette.inkTertiary,
          })
          TextInput({
            text: this.query,
            placeholder: herL('Search Models'),
          })
            .layoutWeight(1)
            .height(36)
            .fontSize(14)
            .fontColor(this.palette.ink)
            .backgroundColor('transparent')
            .padding({ left: 2, right: 2 })
            .onChange((v: string) => {
              this.query = v;
              this.loadChoices();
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
            .alignItems(VerticalAlign.Center)
            .onClick(() => {
              triggerLightHaptic();
              this.query = '';
              this.loadChoices();
            })
          }
        }
        .width('100%')
        .height(38)
        .padding({ left: 12, right: 8 })
        .backgroundColor(this.palette.surface)
        .borderRadius(12)
        .border({ width: 0.5, color: this.palette.border })
        .alignItems(VerticalAlign.Center)
      }
      .padding({ left: 16, right: 16, top: 8, bottom: 8 })

      Scroll() {
        Column({ space: 14 }) {
          ForEach(
            this.groups,
            (grp: HerModelGroupDto) => {
              Column({ space: 6 }) {
                Row({ space: 8 }) {
                  HerProviderTileView({
                    providerId: grp.providerId,
                    providerName: grp.providerName,
                    sizeVp: 22,
                    palette: this.palette,
                  })
                  Text(grp.providerName)
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Bold)
                    .fontColor(this.palette.inkSecondary)
                }
                .padding({ left: 4 })

                Column() {
                  ForEach(
                    grp.models,
                    (m: HerModelItemDto, idx: number) => {
                      Column() {
                        if (idx > 0) {
                          Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 14 })
                        }
                        Row({ space: 10 }) {
                          Column({ space: 2 }) {
                            Text(m.name)
                              .fontSize(14.5)
                              .fontWeight(m.id === this.currentModel ? FontWeight.Bold : FontWeight.Regular)
                              .fontColor(this.palette.ink)
                            Text(m.id)
                              .fontSize(11.5)
                              .fontFamily('monospace')
                              .fontColor(this.palette.inkTertiary)
                          }
                          .layoutWeight(1)
                          .alignItems(HorizontalAlign.Start)

                          if (m.id === this.currentModel) {
                            HermeshSymbol({
                              name: 'checkmark',
                              sizeVp: 16,
                              color: this.palette.brandAccent,
                            })
                          }
                        }
                        .width('100%')
                        .padding(14)
                        .alignItems(VerticalAlign.Center)
                        .onClick(() => {
                          const eng = AppStore.instance.getEngine();
                          if (eng !== null) {
                            triggerLightHaptic();
                            eng.her.setModelAndThinking(m.id, this.herState.currentThinking).then(() => {
                              AppStore.instance.popRoute();
                            });
                          }
                        })
                      }
                    },
                    (m: HerModelItemDto) => `mc-${m.id}`
                  )
                }
                .width('100%')
                .backgroundColor(this.palette.surface)
                .borderRadius(18)
                .border({ width: 0.5, color: this.palette.border })
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
            },
            (grp: HerModelGroupDto) => `mcg-${grp.providerId}`
          )
        }
        .width('100%')
        .padding(16)
      }
      .align(Alignment.Top)
      .layoutWeight(1)
      .width('100%')
    }
    .width('100%')
    .height('100%')
  }
}

@Component
struct HerProviderPageView {
  @Prop providerId: string = '';
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State providerRow: HerProviderRowDto | null = null;
  @State providerModels: Array<HerModelItemDto> = [];
  @State query: string = '';
  @State refreshing: boolean = false;
  @State replaceOpen: boolean = false;
  @State replaceKeyDraft: string = '';
  @State confirmRemoveOpen: boolean = false;

  aboutToAppear(): void {
    this.loadProvider();
  }

  private async loadProvider(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.providerId.length === 0) return;
    try {
      const s = await eng.her.loadModelsAndProviders();
      const allProviders = s.addedPlans
        .concat(s.availablePlans)
        .concat(s.configuredProviders)
        .concat(s.availableKeyProviders);
      for (let i = 0; i < allProviders.length; i++) {
        if (allProviders[i].id === this.providerId) {
          this.providerRow = allProviders[i];
          break;
        }
      }
      const nextModels: Array<HerModelItemDto> = [];
      for (let g = 0; g < s.menuGroups.length; g++) {
        if (s.menuGroups[g].providerId === this.providerId) {
          for (let m = 0; m < s.menuGroups[g].models.length; m++) {
            nextModels.push(s.menuGroups[g].models[m]);
          }
        }
      }
      // Keep previously loaded models that were toggled hidden so user can re-enable them
      for (let i = 0; i < this.providerModels.length; i++) {
        const old = this.providerModels[i];
        let exists = false;
        for (let j = 0; j < nextModels.length; j++) {
          if (nextModels[j].id === old.id) {
            exists = true;
            break;
          }
        }
        if (!exists) {
          nextModels.push(old);
        }
      }
      this.providerModels = nextModels;
    } catch {
      // Best-effort
    }
  }

  private filteredModels(): Array<HerModelItemDto> {
    const q = this.query.trim().toLowerCase();
    if (q.length === 0) return this.providerModels;
    return this.providerModels.filter(
      (m: HerModelItemDto) => m.name.toLowerCase().includes(q) || m.id.toLowerCase().includes(q)
    );
  }

  private removeConfirmMessage(pv: HerProviderRowDto): string {
    if (pv.isPlan) {
      return herL('The key saved in this environment is removed; your plan with the provider is not cancelled.');
    }
    if (pv.customHost.length > 0) {
      return herL('Its models leave the menu, and its saved key goes too.');
    }
    return herL(
      'Its key is deleted from the credential store on %@, and its models leave the menu.',
      this.herState.machineName
    );
  }

  private async toggleModelShown(m: HerModelItemDto, nextShown: boolean): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    const updated: Array<HerModelItemDto> = [];
    for (let i = 0; i < this.providerModels.length; i++) {
      const cur = this.providerModels[i];
      if (cur.id === m.id) {
        const copy: HerModelItemDto = {
          id: cur.id,
          name: cur.name,
          providerId: cur.providerId,
          providerName: cur.providerName,
          available: cur.available,
          shown: nextShown,
          thinkingLevels: cur.thinkingLevels,
          defaultThinking: cur.defaultThinking,
        };
        updated.push(copy);
      } else {
        updated.push(cur);
      }
    }
    this.providerModels = updated;
    try {
      await eng.her.setModelShown(m.id, nextShown);
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title: this.providerRow?.name ?? this.providerId,
          palette: this.palette,
        })

        Scroll() {
          Column({ space: 14 }) {
            Row({ space: 6 }) {
              HermeshSymbol({
                name: 'magnifyingglass',
                sizeVp: 15,
                color: this.palette.inkTertiary,
              })
              TextInput({
                text: this.query,
                placeholder: herL('Search Models'),
              })
                .layoutWeight(1)
                .height(36)
                .fontSize(14)
                .fontColor(this.palette.ink)
                .backgroundColor('transparent')
                .padding({ left: 2, right: 2 })
                .onChange((v: string) => {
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
                .width(26)
                .height(26)
                .justifyContent(FlexAlign.Center)
                .alignItems(VerticalAlign.Center)
                .onClick(() => {
                  triggerLightHaptic();
                  this.query = '';
                })
              }
            }
            .width('100%')
            .height(38)
            .padding({ left: 12, right: 8 })
            .backgroundColor(this.palette.surface)
            .borderRadius(12)
            .border({ width: 0.5, color: this.palette.border })
            .alignItems(VerticalAlign.Center)

            this.renderProviderInfo()

            Column() {
              if (this.filteredModels().length === 0) {
                Text(herL('No models match'))
                  .fontSize(13.5)
                  .fontColor(this.palette.inkSecondary)
                  .padding(16)
              } else {
                ForEach(
                  this.filteredModels(),
                  (m: HerModelItemDto, idx: number) => {
                    Column() {
                      if (idx > 0) {
                        Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 14 })
                      }
                      Row({ space: 10 }) {
                        Column({ space: 2 }) {
                          Text(m.name)
                            .fontSize(14.5)
                            .fontColor(this.palette.ink)
                          Text(m.id)
                            .fontSize(11.5)
                            .fontFamily('monospace')
                            .fontColor(this.palette.inkSecondary)
                        }
                        .layoutWeight(1)
                        .alignItems(HorizontalAlign.Start)

                        Toggle({ type: ToggleType.Switch, isOn: m.shown })
                          .selectedColor(this.palette.brandAccent)
                          .onChange((isOn: boolean) => {
                            if (isOn !== m.shown) {
                              this.toggleModelShown(m, isOn);
                            }
                          })
                      }
                      .width('100%')
                      .padding(14)
                    }
                  },
                  (m: HerModelItemDto) => `pm-${m.id}-${m.shown}`
                )
              }
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })

            Text(herL('Those turned on show in the model menu.'))
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .width('100%')
              .padding({ left: 4 })

            this.renderProviderActions()
          }
          .width('100%')
          .padding(16)
        }
        .align(Alignment.Top)
        .layoutWeight(1)
        .width('100%')
      }
      .width('100%')
      .height('100%')

      if (this.replaceOpen) {
        Stack() {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              this.replaceKeyDraft = '';
              this.replaceOpen = false;
            })

          Column({ space: 12 }) {
            Text(herL('Replace Key'))
              .fontSize(16.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)

            TextInput({
              text: this.replaceKeyDraft,
              placeholder: L('API Key'),
            })
              .type(InputType.Password)
              .width('100%')
              .height(40)
              .fontSize(14)
              .fontColor(this.palette.ink)
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(10)
              .onChange((v: string) => {
                this.replaceKeyDraft = v;
              })

            Row({ space: 10 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(38)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(10)
                .onClick(() => {
                  this.replaceKeyDraft = '';
                  this.replaceOpen = false;
                })
              Button(L('Save'))
                .layoutWeight(1)
                .height(38)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(10)
                .onClick(() => {
                  const eng = AppStore.instance.getEngine();
                  const k = this.replaceKeyDraft.trim();
                  this.replaceKeyDraft = '';
                  if (eng !== null && k.length > 0) {
                    eng.her.setOnboardingApiKey(this.providerId, k).then(() => {
                      this.replaceOpen = false;
                      this.loadProvider();
                    });
                  }
                })
            }
            .width('100%')
          }
          .width('86%')
          .constraintSize({ maxWidth: 380 })
          .padding(18)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
        }
        .width('100%')
        .height('100%')
      }

      if (this.confirmRemoveOpen && this.providerRow !== null) {
        Stack() {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              this.confirmRemoveOpen = false;
            })

          Column({ space: 14 }) {
            Text(herL('Remove %@?', this.providerRow.name))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)

            Text(this.removeConfirmMessage(this.providerRow))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)

            Row({ space: 10 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13.5)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(10)
                .onClick(() => {
                  this.confirmRemoveOpen = false;
                })
              Button(L('Remove'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13.5)
                .backgroundColor(this.palette.danger)
                .fontColor('#FFFFFF')
                .borderRadius(10)
                .onClick(() => {
                  this.confirmRemoveOpen = false;
                  const eng = AppStore.instance.getEngine();
                  const pv = this.providerRow;
                  if (eng !== null && pv !== null) {
                    const pName: string = pv.name;
                    eng.her.removeProviderAuth(this.providerId, pv.customHost.length > 0).then(() => {
                      AppStore.instance.showToast(herL('Removed %@', pName));
                      AppStore.instance.popRoute();
                    });
                  }
                })
            }
            .width('100%')
          }
          .width('86%')
          .constraintSize({ maxWidth: 380 })
          .padding(20)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
        }
        .width('100%')
        .height('100%')
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderProviderInfo() {
    if (this.providerRow !== null) {
      Row({ space: 12 }) {
        HerProviderTileView({
          providerId: this.providerRow.id,
          providerName: this.providerRow.name,
          sizeVp: 38,
          palette: this.palette,
        })

        Column({ space: 3 }) {
          Text(this.providerRow.name)
            .fontSize(15.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Text(herL('%lld of %lld models shown', this.providerRow.shownCount, this.providerRow.modelsCount))
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
          if (this.providerRow.listingError.length > 0) {
            Text(this.providerRow.listingError)
              .fontSize(12)
              .fontColor(this.palette.warning)
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)
      }
      .width('100%')
      .padding(14)
      .backgroundColor(this.palette.surface)
      .borderRadius(16)
      .border({ width: 0.5, color: this.palette.border })
    }
  }

  @Builder
  renderProviderActions() {
    if (this.providerRow !== null) {
      Column({ space: 8 }) {
        Button(this.refreshing ? herL('Refreshing…') : herL('Refresh the List'))
          .width('100%')
          .height(40)
          .fontSize(14)
          .enabled(!this.refreshing)
          .backgroundColor(this.palette.surface)
          .fontColor(this.palette.ink)
          .borderRadius(12)
          .border({ width: 0.5, color: this.palette.border })
          .onClick(() => {
            const eng = AppStore.instance.getEngine();
            if (eng !== null) {
              this.refreshing = true;
              eng.her
                .refreshProviderModels(this.providerId)
                .then(() => this.loadProvider())
                .finally(() => {
                  this.refreshing = false;
                });
            }
          })

        if (this.providerRow.removable) {
          Button(herL('Replace Key…'))
            .width('100%')
            .height(40)
            .fontSize(14)
            .backgroundColor(this.palette.surface)
            .fontColor(this.palette.ink)
            .borderRadius(12)
            .border({ width: 0.5, color: this.palette.border })
            .onClick(() => {
              this.replaceKeyDraft = '';
              this.replaceOpen = true;
            })

          Button(L('Remove'))
            .width('100%')
            .height(40)
            .fontSize(14)
            .backgroundColor(this.palette.dangerSoft)
            .fontColor(this.palette.danger)
            .borderRadius(12)
            .onClick(() => {
              this.confirmRemoveOpen = true;
            })
        }
      }
      .width('100%')
    }
  }
}

// --- 11. `HerMemory` Page ---

@Component
struct HerMemoryPageView {
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State memory: HerMemoryDto | null = null;
  @State loading: boolean = true;
  @State errorText: string = '';
  @State confirmClearOpen: boolean = false;
  @State pagePreviewTitle: string = '';
  @State pagePreviewText: string = '';

  aboutToAppear(): void {
    this.loadMem();
  }

  private async loadMem(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    this.loading = true;
    try {
      this.memory = await eng.her.loadMemory();
      this.errorText = '';
    } catch (err) {
      this.memory = null;
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.loading = false;
    }
  }

  private async openMemoryPage(p: HerMemoryPageDto): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    this.pagePreviewTitle = p.name;
    this.pagePreviewText = L('Loading preview…');
    try {
      if (AppStore.instance.isDemo) {
        this.pagePreviewText = `# ${p.name}\n\n\`${p.path}\``;
        return;
      }
      const localPath = await eng.downloadHerDeliverableToDir(
        this.herState.machineId,
        this.herState.botId,
        p.path,
        AppStore.instance.tempDir
      );
      const raw = readBinaryFile(localPath);
      if (raw !== null) {
        const dec = new util.TextDecoder('utf-8');
        this.pagePreviewText = dec.decodeToString(raw);
      }
    } catch (err) {
      this.pagePreviewText = err instanceof Error ? err.message : String(err);
    }
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title: herL('Memory'),
          palette: this.palette,
        })

        Scroll() {
          Column({ space: 16 }) {
            if (this.loading && this.memory === null) {
              MovingMarkView({ sizeVp: 26, isDark: this.palette.isDark }).margin({ top: 48 })
            } else if (this.memory === null) {
              Column({ space: 10 }) {
                HermeshSymbol({
                  name: 'exclamationmark.triangle',
                  sizeVp: 36,
                  color: this.palette.inkTertiary,
                })
                Text(herL('Can’t Read the Memory'))
                  .fontSize(17)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.ink)
                if (this.errorText.length > 0) {
                  Text(this.errorText)
                    .fontSize(13.5)
                    .fontColor(this.palette.inkSecondary)
                    .textAlign(TextAlign.Center)
                }
              }
              .width('100%')
              .padding({ left: 28, right: 28, top: 64 })
              .alignItems(HorizontalAlign.Center)
            } else if (this.memory.isEmpty) {
              Column({ space: 10 }) {
                HermeshSymbol({
                  name: 'bookmark',
                  sizeVp: 36,
                  color: this.palette.inkTertiary,
                })
                Text(herL('Nothing Remembered Yet'))
                  .fontSize(17)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.ink)
                Text(
                  herL(
                    'Your preferences, what you decide and where things are: Her notes them herself. You can also say “Remember …”.'
                  )
                )
                  .fontSize(13.5)
                  .fontColor(this.palette.inkSecondary)
                  .textAlign(TextAlign.Center)
              }
              .width('100%')
              .padding({ left: 28, right: 28, top: 64 })
              .alignItems(HorizontalAlign.Center)
            } else {
              if (this.memory.text.trim().length > 0) {
                Column({ space: 8 }) {
                  MarkdownView({
                    markdown: this.memory.text,
                    streaming: false,
                    palette: this.palette,
                  })
                }
                .width('100%')
                .padding(16)
                .backgroundColor(this.palette.surface)
                .borderRadius(18)
                .border({ width: 0.5, color: this.palette.border })

                Text(herL('This is what Her reads. To change something, tell her.'))
                  .fontSize(12)
                  .fontColor(this.palette.inkSecondary)
                  .padding({ left: 4 })
              }

              if (this.memory.pages.length > 0) {
                Column({ space: 8 }) {
                  Text(herL('Pages'))
                    .fontSize(13)
                    .fontWeight(FontWeight.Bold)
                    .fontColor(this.palette.inkSecondary)
                    .padding({ left: 4 })

                  Column() {
                    ForEach(
                      this.memory.pages,
                      (p: HerMemoryPageDto, idx: number) => {
                        Column() {
                          if (idx > 0) {
                            Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 39 })
                          }
                          Row({ space: 8 }) {
                            SessionFileIconView({
                              name: p.name,
                              isDir: false,
                              sizeVp: 17,
                              isDark: this.palette.isDark,
                            })
                            Text(p.name)
                              .fontSize(14.5)
                              .fontColor(this.palette.ink)
                              .layoutWeight(1)
                            Text(p.modifiedAt)
                              .fontSize(12)
                              .fontColor(this.palette.inkSecondary)
                            HermeshSymbol({
                              name: 'chevron.right',
                              sizeVp: 13,
                              color: this.palette.inkTertiary,
                            })
                          }
                          .width('100%')
                          .padding(14)
                          .alignItems(VerticalAlign.Center)
                          .onClick(() => {
                            this.openMemoryPage(p);
                          })
                        }
                      },
                      (p: HerMemoryPageDto) => `mp-${p.path}`
                    )
                  }
                  .width('100%')
                  .backgroundColor(this.palette.surface)
                  .borderRadius(18)
                  .border({ width: 0.5, color: this.palette.border })
                }
                .width('100%')
                .alignItems(HorizontalAlign.Start)
              }

              Button(herL('Clear Memory'))
                .width('100%')
                .height(40)
                .fontSize(14)
                .backgroundColor(this.palette.dangerSoft)
                .fontColor(this.palette.danger)
                .borderRadius(12)
                .onClick(() => {
                  this.confirmClearOpen = true;
                })
            }
          }
          .width('100%')
          .padding(16)
        }
        .align(Alignment.Top)
        .layoutWeight(1)
        .width('100%')
      }
      .width('100%')
      .height('100%')

      if (this.confirmClearOpen) {
        Stack() {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              this.confirmClearOpen = false;
            })

          Column({ space: 14 }) {
            Text(herL('Clear what “%@” remembers?', this.herState.botName))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            Text(herL('Its memory moves to the trash, and it stops remembering at once. The chat stays.'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
            Row({ space: 10 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(38)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(10)
                .onClick(() => {
                  this.confirmClearOpen = false;
                })
              Button(L('Clear'))
                .layoutWeight(1)
                .height(38)
                .backgroundColor(this.palette.danger)
                .fontColor('#FFFFFF')
                .borderRadius(10)
                .onClick(() => {
                  this.confirmClearOpen = false;
                  const eng = AppStore.instance.getEngine();
                  if (eng !== null) {
                    eng.her.clearMemory().then(() => {
                      AppStore.instance.showToast(herL('Memory cleared'));
                      this.loadMem();
                    });
                  }
                })
            }
            .width('100%')
          }
          .width('86%')
          .constraintSize({ maxWidth: 380 })
          .padding(18)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
        }
        .width('100%')
        .height('100%')
      }

      if (this.pagePreviewTitle.length > 0) {
        Stack() {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              this.pagePreviewTitle = '';
            })
          Column({ space: 10 }) {
            Row() {
              Text(this.pagePreviewTitle)
                .fontSize(16)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
              Blank()
              Text(L('Close'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
                .onClick(() => {
                  this.pagePreviewTitle = '';
                })
            }
            .width('100%')
            Scroll() {
              MarkdownView({
                markdown: this.pagePreviewText,
                streaming: false,
                palette: this.palette,
              })
            }
            .align(Alignment.Top)
            .layoutWeight(1)
            .width('100%')
          }
          .width('90%')
          .height('78%')
          .padding(18)
          .backgroundColor(this.palette.surface)
          .borderRadius(20)
        }
        .width('100%')
        .height('100%')
      }
    }
    .width('100%')
    .height('100%')
  }
}

// --- 12 & 13. `HerSkills` & `HerSkill` Pages ---

@Component
struct HerSkillsPageView {
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State skillsView: HerSkillsViewDto | null = null;
  @State loading: boolean = true;
  @State uploading: boolean = false;
  @State uploadedRemotePath: string = '';
  @State dryRunResult: HerSkillInstallResultDto | null = null;
  @State brokenOpen: boolean = false;

  aboutToAppear(): void {
    this.reloadSkills();
  }

  private async reloadSkills(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    this.loading = true;
    try {
      this.skillsView = await eng.her.loadSkills();
    } catch {
      this.skillsView = null;
    } finally {
      this.loading = false;
    }
  }

  private async pickAndDryRunUpload(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const client = getEngineClient();
    if (eng === null || client === null || this.uploading) return;
    const picked: Array<PickedLocalFileDto> = await AppStore.instance.pickDocumentsFromSystem(1);
    if (picked.length === 0) return;
    const archive = picked[0];
    this.uploading = true;
    try {
      let remotePath = '';
      if (AppStore.instance.isDemo) {
        const up = await client.herUpload(this.herState.machineId, this.herState.botId, archive.localPath);
        remotePath = up.path;
      } else {
        const consoleRes = await client.getHerConsole(this.herState.machineId);
        const baseUrl = consoleRes.url.endsWith('/') ? consoleRes.url : `${consoleRes.url}/`;
        const uploadHeaders: Record<string, string> = {};
        uploadHeaders['Content-Type'] = 'application/octet-stream';
        uploadHeaders['Her-File-Name'] = encodeURIComponent(archive.name);
        const httpRes = await AppStore.instance.fetchConsoleHttp(
          `${baseUrl}upload`,
          'POST',
          uploadHeaders,
          archive.bytes
        );
        const bodyText = extractHttpResponseText(httpRes);
        if (httpRes.status === 200 && bodyText.length > 0) {
          const parsed = JSON.parse(bodyText) as ConsoleUploadJsonDto;
          remotePath = parsed.path ?? '';
        }
        if (remotePath.length === 0) {
          const fallbackUp = await client.herUpload(
            this.herState.machineId,
            this.herState.botId,
            archive.localPath
          );
          remotePath = fallbackUp.path;
        }
      }
      const dry = await eng.her.installSkillArchive(remotePath, true, false);
      this.uploadedRemotePath = remotePath;
      this.dryRunResult = dry;
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.uploading = false;
    }
  }

  private async confirmInstallSkill(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const dry = this.dryRunResult;
    if (eng === null || dry === null || this.uploadedRemotePath.length === 0) return;
    const replace = dry.conflict.length > 0;
    try {
      const res = await eng.her.installSkillArchive(this.uploadedRemotePath, false, replace);
      const name = res.skill?.name ?? dry.skill?.name ?? '';
      AppStore.instance.showToast(
        replace
          ? herL('Replaced %@; the old one is in the Trash', name)
          : herL('Added %@; new conversations can use it', name)
      );
      this.dryRunResult = null;
      this.uploadedRemotePath = '';
      await this.reloadSkills();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title: herL('Skills'),
          trailingIcon: 'plus',
          palette: this.palette,
          onTrailing: () => {
            this.pickAndDryRunUpload();
          },
        })

        Scroll() {
          Column({ space: 16 }) {
            if (this.loading && this.skillsView === null) {
              MovingMarkView({ sizeVp: 26, isDark: this.palette.isDark }).margin({ top: 48 })
            } else if (this.skillsView !== null) {
              this.renderSkillsContent()
            }
          }
          .width('100%')
          .padding(16)
        }
        .align(Alignment.Top)
        .layoutWeight(1)
        .width('100%')
      }
      .width('100%')
      .height('100%')

      if (this.dryRunResult !== null) {
        this.renderDryRunModal()
      }

      if (this.brokenOpen && this.skillsView !== null) {
        this.renderBrokenSkillsModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderSkillsContent() {
    if (this.skillsView !== null) {
      Column({ space: 16 }) {
        if (this.skillsView.brokenSkills.length > 0) {
          Row({ space: 8 }) {
            HermeshSymbol({
              name: 'exclamationmark.triangle.fill',
              sizeVp: 16,
              color: this.palette.warning,
            })
            Text(herL('%lld skills didn’t load', this.skillsView.brokenSkills.length))
              .fontSize(14)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 14,
              color: this.palette.inkTertiary,
            })
          }
          .width('100%')
          .padding(14)
          .backgroundColor(this.palette.warningSoft)
          .borderRadius(16)
          .alignItems(VerticalAlign.Center)
          .onClick(() => {
            this.brokenOpen = true;
          })
        }

        this.renderSkillGroupSection(L('Installed'), 'user', true)
        if (this.skillsView.extraSkills.length > 0) {
          this.renderSkillGroupSection(herL('Configured Paths'), 'extra', false)
        }
        if (this.skillsView.systemSkills.length > 0) {
          this.renderSkillGroupSection(herL('Built In'), 'system', false)
        }

        Button(this.uploading ? herL('Checking…') : herL('Upload a Skill'))
          .width('100%')
          .height(42)
          .fontSize(14)
          .fontWeight(FontWeight.Medium)
          .enabled(!this.uploading)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(14)
          .onClick(() => {
            this.pickAndDryRunUpload();
          })
      }
      .width('100%')
    }
  }

  private skillGroupItems(groupKey: string): Array<HerSkillItemDto> {
    if (this.skillsView === null) return [];
    if (groupKey === 'user') return this.skillsView.userSkills;
    if (groupKey === 'extra') return this.skillsView.extraSkills;
    return this.skillsView.systemSkills;
  }

  @Builder
  renderSkillGroupSection(heading: string, groupKey: string, showEmptyHint: boolean) {
    Column({ space: 8 }) {
      Text(heading)
        .fontSize(13)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.inkSecondary)
        .padding({ left: 4 })

      if (this.skillGroupItems(groupKey).length === 0 && showEmptyHint) {
        Column({ space: 4 }) {
          Text(herL('No skills of your own yet'))
            .fontSize(14.5)
            .fontColor(this.palette.ink)
          Text(herL('Upload one as a .zip or .skill archive.'))
            .fontSize(12.5)
            .fontColor(this.palette.inkSecondary)
        }
        .width('100%')
        .padding(14)
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .border({ width: 0.5, color: this.palette.border })
        .alignItems(HorizontalAlign.Start)
      } else {
        Column() {
          ForEach(
            this.skillGroupItems(groupKey),
            (s: HerSkillItemDto, idx: number) => {
              Column() {
                if (idx > 0) {
                  Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 14 })
                }
                Row({ space: 10 }) {
                  Column({ space: 2 }) {
                    Text(s.name)
                      .fontSize(14.5)
                      .fontFamily('monospace')
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.ink)
                    Text(s.enabled ? s.description : herL('Turned off'))
                      .fontSize(12)
                      .fontColor(this.palette.inkSecondary)
                      .maxLines(2)
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)
                  .onClick(() => {
                    AppStore.instance.pushRoute(createRouteEntry('HerSkill', s.dir));
                  })

                  Toggle({ type: ToggleType.Switch, isOn: s.enabled })
                    .selectedColor(this.palette.brandAccent)
                    .onChange((isOn: boolean) => {
                      const eng = AppStore.instance.getEngine();
                      if (eng !== null && isOn !== s.enabled) {
                        eng.her.setSkillEnabled(s.dir, isOn).then(() => {
                          AppStore.instance.showToast(
                            isOn
                              ? herL('Turned on %@ for new conversations', s.name)
                              : herL('Turned off %@ for new conversations', s.name)
                          );
                          this.reloadSkills();
                        });
                      }
                    })
                }
                .width('100%')
                .padding(14)
              }
            },
            (s: HerSkillItemDto) => `sk-${s.dir}-${s.enabled}`
          )
        }
        .width('100%')
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .border({ width: 0.5, color: this.palette.border })
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderDryRunModal() {
    if (this.dryRunResult !== null) {
      Stack() {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor('#66000000')
          .onClick(() => {
            this.dryRunResult = null;
          })

        Column({ space: 12 }) {
          Text(herL('Upload a Skill'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)

          if (this.dryRunResult.skill !== null) {
            Row({ space: 6 }) {
              HermeshSymbol({
                name: 'checkmark.circle.fill',
                sizeVp: 16,
                color: this.palette.success,
              })
              Text(herL('Well formed'))
                .fontSize(14)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.success)
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)

            Text(this.dryRunResult.skill.name)
              .fontSize(15)
              .fontFamily('monospace')
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .width('100%')

            if (this.dryRunResult.skill.description.length > 0) {
              Text(this.dryRunResult.skill.description)
                .fontSize(13)
                .fontColor(this.palette.inkSecondary)
                .width('100%')
            }
          }

          Text(this.dryRunResult.targetDir)
            .fontSize(12)
            .fontFamily('monospace')
            .fontColor(this.palette.inkSecondary)
            .width('100%')
            .padding(10)
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(10)

          if (this.dryRunResult.conflict.length > 0) {
            Text(herL('There is a skill of this name. Replacing it moves the old one to the Trash first.'))
              .fontSize(12.5)
              .fontColor(this.palette.warning)
          }

          Row({ space: 10 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(38)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(10)
              .onClick(() => {
                this.dryRunResult = null;
              })
            Button(this.dryRunResult.conflict.length > 0 ? herL('Replace') : L('Add'))
              .layoutWeight(1)
              .height(38)
              .fontWeight(FontWeight.Medium)
              .enabled(this.dryRunResult.skill !== null)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(10)
              .onClick(() => {
                this.confirmInstallSkill();
              })
          }
          .width('100%')
        }
        .width('88%')
        .constraintSize({ maxWidth: 420 })
        .padding(18)
        .backgroundColor(this.palette.surface)
        .borderRadius(20)
      }
      .width('100%')
      .height('100%')
    }
  }

  @Builder
  renderBrokenSkillsModal() {
    if (this.skillsView !== null) {
      Stack() {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor('#66000000')
          .onClick(() => {
            this.brokenOpen = false;
          })

        Column({ space: 12 }) {
          Row() {
            Text(herL('Skills That Didn’t Load'))
              .fontSize(16)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            Blank()
            Text(L('Done'))
              .fontSize(14)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.accentText)
              .onClick(() => {
                this.brokenOpen = false;
              })
          }
          .width('100%')

          Scroll() {
            Column({ space: 10 }) {
              ForEach(
                this.skillsView.brokenSkills,
                (b: HerSkillItemDto) => {
                  Column({ space: 4 }) {
                    Text(b.path)
                      .fontSize(12)
                      .fontFamily('monospace')
                      .fontColor(this.palette.ink)
                    Text(b.problem)
                      .fontSize(12.5)
                      .fontColor(this.palette.warning)
                  }
                  .width('100%')
                  .padding(10)
                  .backgroundColor(this.palette.surfaceElevated)
                  .borderRadius(10)
                  .alignItems(HorizontalAlign.Start)
                },
                (b: HerSkillItemDto) => `brk-${b.path}`
              )
            }
          }
          .align(Alignment.Top)
          .constraintSize({ maxHeight: 320 })
        }
        .width('88%')
        .constraintSize({ maxWidth: 440 })
        .padding(18)
        .backgroundColor(this.palette.surface)
        .borderRadius(20)
      }
      .width('100%')
      .height('100%')
    }
  }
}

@Component
struct HerSkillDetailPageView {
  @Prop skillDir: string = '';
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State skillItem: HerSkillItemDto | null = null;
  @State detail: HerSkillDetailDto | null = null;
  @State fileModalOpen: boolean = false;
  @State confirmDeleteOpen: boolean = false;

  aboutToAppear(): void {
    this.loadSkill();
  }

  private skillSourceLabel(src: string): string {
    if (src === 'system') return herL('Built into Her');
    if (src === 'catalog') return herL('Featured');
    if (src === 'upload') return herL('Uploaded');
    if (src === 'local') return herL('Local');
    if (src === 'extra') return herL('Configured Paths');
    return src;
  }

  private async loadSkill(filePath?: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.skillDir.length === 0) return;
    try {
      const all = await eng.her.loadSkills();
      const combined = all.userSkills.concat(all.extraSkills).concat(all.systemSkills);
      for (let i = 0; i < combined.length; i++) {
        if (combined[i].dir === this.skillDir) {
          this.skillItem = combined[i];
          break;
        }
      }
      this.detail = await eng.her.loadSkillDetail(this.skillDir, filePath);
      if (filePath !== undefined) {
        this.fileModalOpen = true;
      }
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title: this.skillItem?.name ?? herL('Skills'),
          palette: this.palette,
        })

        Scroll() {
          Column({ space: 16 }) {
            this.renderSkillMeta()

            this.renderSkillFiles()

            if (this.skillItem !== null && this.skillItem.removable) {
              Button(herL('Delete Skill'))
                .width('100%')
                .height(40)
                .fontSize(14)
                .backgroundColor(this.palette.dangerSoft)
                .fontColor(this.palette.danger)
                .borderRadius(12)
                .onClick(() => {
                  this.confirmDeleteOpen = true;
                })
            }
          }
          .width('100%')
          .padding(16)
        }
        .align(Alignment.Top)
        .layoutWeight(1)
        .width('100%')
      }
      .width('100%')
      .height('100%')

      if (this.fileModalOpen && this.detail !== null) {
        this.renderFileViewerModal()
      }

      if (this.confirmDeleteOpen && this.skillItem !== null) {
        Stack() {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              this.confirmDeleteOpen = false;
            })

          Column({ space: 14 }) {
            Text(herL('Delete %@?', this.skillItem.name))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)

            Text(
              herL(
                'It moves to the Trash on %@, and new conversations no longer have it.',
                this.herState.machineName
              )
            )
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)

            Row({ space: 10 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13.5)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(10)
                .onClick(() => {
                  this.confirmDeleteOpen = false;
                })
              Button(L('Delete'))
                .layoutWeight(1)
                .height(38)
                .fontSize(13.5)
                .backgroundColor(this.palette.danger)
                .fontColor('#FFFFFF')
                .borderRadius(10)
                .onClick(() => {
                  this.confirmDeleteOpen = false;
                  const eng = AppStore.instance.getEngine();
                  const sName: string = this.skillItem?.name ?? '';
                  if (eng !== null) {
                    eng.her.removeSkill(this.skillDir).then(() => {
                      AppStore.instance.showToast(herL('Deleted %@; it is in the Trash', sName));
                      AppStore.instance.popRoute();
                    });
                  }
                })
            }
            .width('100%')
          }
          .width('86%')
          .constraintSize({ maxWidth: 380 })
          .padding(20)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
        }
        .width('100%')
        .height('100%')
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderSkillMeta() {
    if (this.skillItem !== null) {
      Column({ space: 12 }) {
        Row() {
          Text(herL('On'))
            .fontSize(15)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
          Toggle({ type: ToggleType.Switch, isOn: this.skillItem.enabled })
            .selectedColor(this.palette.brandAccent)
            .onChange((isOn: boolean) => {
              const eng = AppStore.instance.getEngine();
              const cur = this.skillItem;
              if (eng !== null && cur !== null && isOn !== cur.enabled) {
                eng.her.setSkillEnabled(cur.dir, isOn).then(() => {
                  this.loadSkill();
                });
              }
            })
        }
        .width('100%')

        if (this.skillItem.source.length > 0) {
          Row() {
            Text(L('Source'))
              .fontSize(14)
              .fontColor(this.palette.inkSecondary)
            Blank()
            Text(this.skillSourceLabel(this.skillItem.source))
              .fontSize(14)
              .fontColor(this.palette.ink)
          }
          .width('100%')
        }

        Row({ space: 8 }) {
          Text(herL('Invoke'))
            .fontSize(14)
            .fontColor(this.palette.inkSecondary)
          Blank()
          Text(this.skillItem.command)
            .fontSize(13.5)
            .fontFamily('monospace')
            .fontColor(this.palette.ink)
          Text(L('Copy'))
            .fontSize(13.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.accentText)
            .onClick(() => {
              const cmd: string = this.skillItem?.command ?? '';
              if (cmd.length > 0) {
                copyTextToClipboard(cmd);
                triggerLightHaptic();
                AppStore.instance.showToast(herL('Copied %@', cmd));
              }
            })
        }
        .width('100%')

        if (this.skillItem.description.length > 0) {
          Text(this.skillItem.description)
            .fontSize(13.5)
            .fontColor(this.palette.inkSecondary)
            .width('100%')
        }

        Text(this.skillItem.dir)
          .fontSize(12)
          .fontFamily('monospace')
          .fontColor(this.palette.inkTertiary)
          .copyOption(CopyOptions.LocalDevice)
          .width('100%')
      }
      .width('100%')
      .padding(16)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
    }
  }

  @Builder
  renderSkillFiles() {
    if (this.detail !== null) {
      Column({ space: 8 }) {
        Text(L('Files'))
          .fontSize(13)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 4 })

        Column() {
          ForEach(
            this.detail.files.filter((f: HerSkillFileEntryDto) => !f.isDir),
            (f: HerSkillFileEntryDto, idx: number) => {
              Column() {
                if (idx > 0) {
                  Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 39 })
                }
                Row({ space: 8 }) {
                  SessionFileIconView({
                    name: f.path,
                    isDir: false,
                    sizeVp: 17,
                    isDark: this.palette.isDark,
                  })
                  Text(f.path)
                    .fontSize(13.5)
                    .fontFamily('monospace')
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)
                  Text(formatBytesHuman(f.sizeBytes))
                    .fontSize(12)
                    .fontColor(this.palette.inkSecondary)
                  HermeshSymbol({
                    name: 'chevron.right',
                    sizeVp: 13,
                    color: this.palette.inkTertiary,
                  })
                }
                .width('100%')
                .padding(14)
                .alignItems(VerticalAlign.Center)
                .onClick(() => {
                  this.loadSkill(f.path);
                })
              }
            },
            (f: HerSkillFileEntryDto) => `sf-${f.path}`
          )
        }
        .width('100%')
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .border({ width: 0.5, color: this.palette.border })
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder
  renderFileViewerModal() {
    if (this.detail !== null) {
      Stack() {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor('#66000000')
          .onClick(() => {
            this.fileModalOpen = false;
          })

        Column({ space: 10 }) {
          Row() {
            Text(this.detail.selectedFile)
              .fontSize(15)
              .fontFamily('monospace')
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            Text(L('Done'))
              .fontSize(14)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.accentText)
              .onClick(() => {
                this.fileModalOpen = false;
              })
          }
          .width('100%')

          Scroll() {
            if (this.detail.isBinary) {
              Text(herL('This file isn’t text, so it can’t be shown here.'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
                .width('100%')
                .padding({ top: 12 })
            } else {
              Text(this.detail.contentText)
                .fontSize(12.5)
                .fontFamily('monospace')
                .fontColor(this.palette.ink)
                .copyOption(CopyOptions.LocalDevice)
                .width('100%')
            }
          }
          .align(Alignment.Top)
          .layoutWeight(1)
          .width('100%')
        }
        .width('92%')
        .height('80%')
        .padding(18)
        .backgroundColor(this.palette.surface)
        .borderRadius(20)
      }
      .width('100%')
      .height('100%')
    }
  }
}

// --- 14, 15, 16 & 17. `HerConnectors`, `HerConnectorGroup`, `HerConnector`, `HerConnectorTools` ---

interface CatalogGroupBucket {
  groupId: string;
  groupTitle: string;
  entries: Array<HerCatalogConnectorDto>;
}

@Component
struct HerConnectorConnectModal {
  @Prop initialName: string = '';
  @Prop initialTitle: string = '';
  @Prop initialUrl: string = '';
  @Prop tokenPageUrl: string = '';
  @Prop existingNames: Array<string> = [];
  @Prop machineName: string = '';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;
  onClose: () => void = () => {};
  onSaved: (savedName: string) => void = () => {};

  @State step: string = 'address'; // 'address' | 'intro' | 'token' | 'done' | 'failed'
  @State urlInput: string = '';
  @State tokenInput: string = '';
  @State probeRes: HerConnectorProbeSaveResultDto | null = null;
  @State busy: boolean = false;
  @State errorText: string = '';

  aboutToAppear(): void {
    this.urlInput = this.initialUrl;
    if (this.initialUrl.length > 0) {
      this.step = 'intro';
      this.runProbeOnly();
    } else {
      this.step = 'address';
    }
  }

  private async runProbeOnly(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const clean = this.urlInput.trim();
    if (eng === null || clean.length === 0 || this.busy) return;
    this.busy = true;
    try {
      const params: HerProbeConnectorParamsDto = {
        name: this.initialName.length > 0 ? this.initialName : undefined,
        url: clean,
        mode: 'probeOnly',
        existingNames: this.existingNames,
      };
      const res = await eng.her.probeAndSaveConnector(params);
      this.probeRes = res;
      if (res.errorMessage.length > 0) {
        this.errorText = res.errorMessage;
        this.step = 'failed';
      } else {
        this.step = res.connectWay === 'token' ? 'token' : 'intro';
      }
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
      this.step = 'failed';
    } finally {
      this.busy = false;
    }
  }

  private async saveWithMode(mode: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const clean = this.urlInput.trim();
    const rawToken = this.tokenInput.trim();
    // Wipe secret token immediately from UI state
    this.tokenInput = '';
    if (eng === null || clean.length === 0 || this.busy) return;
    this.busy = true;
    try {
      const resolvedName =
        this.initialName.length > 0 ? this.initialName : this.probeRes?.suggestedName ?? '';
      const params: HerProbeConnectorParamsDto = {
        name: resolvedName.length > 0 ? resolvedName : undefined,
        url: clean,
        mode: mode,
        token: mode === 'token' ? rawToken : undefined,
        existingNames: this.existingNames,
        consoleFetcher: new SubPageConsoleLoopbackFetcher(),
      };
      const res = await eng.her.probeAndSaveConnector(params);
      this.probeRes = res;
      if (!res.saved || res.errorMessage.length > 0) {
        this.errorText = res.errorMessage.length > 0 ? res.errorMessage : herL('Couldn’t connect');
        this.step = 'failed';
      } else {
        this.step = 'done';
        this.onSaved(res.suggestedName);
      }
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
      this.step = 'failed';
    } finally {
      this.busy = false;
    }
  }

  build() {
    Stack({ alignContent: Alignment.Bottom }) {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.tokenInput = '';
          this.onClose();
        })

      Column({ space: 14 }) {
        if (this.step === 'address') {
          Text(herL('Add a Custom Connector'))
            .fontSize(18)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Text(herL('Enter an MCP server’s address. %@ asks it how it signs in.', this.machineName))
            .fontSize(13.5)
            .fontColor(this.palette.inkSecondary)

          TextInput({
            text: this.urlInput,
            placeholder: 'https://mcp.example.com/mcp',
          })
            .width('100%')
            .height(42)
            .fontSize(13.5)
            .fontFamily('monospace')
            .fontColor(this.palette.ink)
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(12)
            .onChange((v: string) => {
              this.urlInput = v;
            })

          Row({ space: 10 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(40)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(20)
              .onClick(() => {
                this.onClose();
              })
            Button(this.busy ? herL('Checking…') : L('Continue'))
              .layoutWeight(1)
              .height(40)
              .fontWeight(FontWeight.Medium)
              .enabled(!this.busy && this.urlInput.trim().startsWith('http'))
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(20)
              .onClick(() => {
                this.runProbeOnly();
              })
          }
          .width('100%')
        } else if (this.step === 'intro') {
          Text(
            this.initialTitle.length > 0
              ? this.initialTitle
              : this.probeRes?.suggestedName ?? herL('Connectors')
          )
            .fontSize(18)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)

          Text(this.urlInput)
            .fontSize(12)
            .fontFamily('monospace')
            .fontColor(this.palette.inkSecondary)

          Row({ space: 10 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(40)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(20)
              .onClick(() => {
                this.onClose();
              })
            Button(
              this.busy
                ? L('Connecting…')
                : this.probeRes?.connectWay === 'account'
                  ? herL('Sign In and Connect')
                  : L('Connect')
            )
              .layoutWeight(1)
              .height(40)
              .fontWeight(FontWeight.Medium)
              .enabled(!this.busy)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(20)
              .onClick(() => {
                const way = this.probeRes?.connectWay ?? 'open';
                if (way === 'account') {
                  this.saveWithMode('oauth');
                } else if (way === 'token') {
                  this.step = 'token';
                } else {
                  this.saveWithMode('open');
                }
              })
          }
          .width('100%')

          Text(herL('Connect with a Token Instead'))
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.accentText)
            .onClick(() => {
              this.step = 'token';
            })
        } else if (this.step === 'token') {
          Text(
            herL(
              'Connect %@ with a Token',
              this.initialTitle.length > 0 ? this.initialTitle : this.probeRes?.suggestedName ?? ''
            )
          )
            .fontSize(18)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)

          TextInput({
            text: this.tokenInput,
            placeholder: herL('Paste the Token'),
          })
            .type(InputType.Password)
            .width('100%')
            .height(42)
            .fontSize(14)
            .fontColor(this.palette.ink)
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(12)
            .onChange((v: string) => {
              this.tokenInput = v;
            })

          if (this.tokenPageUrl.length > 0) {
            Text(herL('Get a token from %@', this.initialTitle))
              .fontSize(13)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.accentText)
              .onClick(() => {
                AppStore.instance.openExternalUrl(this.tokenPageUrl);
              })
          }

          Row({ space: 10 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(40)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(20)
              .onClick(() => {
                this.tokenInput = '';
                this.onClose();
              })
            Button(this.busy ? L('Connecting…') : L('Connect'))
              .layoutWeight(1)
              .height(40)
              .fontWeight(FontWeight.Medium)
              .enabled(!this.busy && this.tokenInput.trim().length > 0)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(20)
              .onClick(() => {
                this.saveWithMode('token');
              })
          }
          .width('100%')
        } else if (this.step === 'done') {
          Row({ space: 8 }) {
            HermeshSymbol({
              name: 'checkmark.circle.fill',
              sizeVp: 22,
              color: this.palette.success,
            })
            Text(herL('Added %@', this.probeRes?.suggestedName ?? this.initialTitle))
              .fontSize(18)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.success)
          }
          .alignItems(VerticalAlign.Center)
          Text(herL('%lld tools · Her can use it now', this.probeRes?.tools.length ?? 0))
            .fontSize(13.5)
            .fontColor(this.palette.inkSecondary)
          Button(L('Done'))
            .width('100%')
            .height(40)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(20)
            .onClick(() => {
              this.onClose();
            })
        } else {
          Text(herL('Couldn’t Connect %@', this.initialTitle.length > 0 ? this.initialTitle : 'MCP'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.danger)
          Text(this.errorText)
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
          Row({ space: 10 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(40)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(20)
              .onClick(() => {
                this.onClose();
              })
            Button(L('Try Again'))
              .layoutWeight(1)
              .height(40)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(20)
              .onClick(() => {
                this.step = 'address';
              })
          }
          .width('100%')
        }
      }
      .width('100%')
      .constraintSize({ maxWidth: 540 })
      .padding(22)
      .backgroundColor(this.palette.surface)
      .borderRadius({ topLeft: 24, topRight: 24 })
    }
    .width('100%')
    .height('100%')
  }
}

@Component
struct HerConnectorsPageView {
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State data: HerConnectorsViewDto | null = null;
  @State loading: boolean = true;
  @State query: string = '';

  @State connectOpen: boolean = false;
  @State connectName: string = '';
  @State connectTitle: string = '';
  @State connectUrl: string = '';
  @State connectTokenUrl: string = '';

  aboutToAppear(): void {
    this.reloadConnectors();
  }

  private async reloadConnectors(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    this.loading = true;
    try {
      this.data = await eng.her.loadConnectors();
    } catch {
      const fallbackCatalog: Array<HerCatalogConnectorDto> = [];
      for (let i = 0; i < HER_CURATED_CONNECTOR_CATALOG.length; i++) {
        const spec: HerCuratedConnectorSpecDto = HER_CURATED_CONNECTOR_CATALOG[i];
        const entry: HerCatalogConnectorDto = {
          id: spec.id,
          name: spec.name,
          groupId: spec.groupId,
          groupTitle: herL(spec.groupTitle),
          url: spec.url,
          about: herL(spec.about),
          openNoAuth: spec.openNoAuth === true,
          fillsTile: spec.fillsTile === true,
          tokenPageUrl: spec.tokenPageUrl ?? '',
          connected: false,
        };
        fallbackCatalog.push(entry);
      }
      const fallback: HerConnectorsViewDto = {
        connected: [],
        catalog: fallbackCatalog,
      };
      this.data = fallback;
    } finally {
      this.loading = false;
    }
  }

  private existingNames(): Array<string> {
    if (this.data === null) return [];
    return this.data.connected.map((c: HerConnectorItemDto) => c.name);
  }

  private filteredConnected(): Array<HerConnectorItemDto> {
    if (this.data === null) return [];
    const q: string = this.query.trim().toLowerCase();
    if (q.length === 0) return this.data.connected;
    return this.data.connected.filter(
      (c: HerConnectorItemDto) =>
        c.title.toLowerCase().includes(q) ||
        c.name.toLowerCase().includes(q) ||
        c.about.toLowerCase().includes(q) ||
        c.summary.toLowerCase().includes(q)
    );
  }

  private catalogGroups(): Array<CatalogGroupBucket> {
    if (this.data === null) return [];
    const q: string = this.query.trim().toLowerCase();
    const out: Array<CatalogGroupBucket> = [];
    for (let i = 0; i < this.data.catalog.length; i++) {
      const item = this.data.catalog[i];
      if (item.connected) continue;
      if (
        q.length > 0 &&
        !item.name.toLowerCase().includes(q) &&
        !item.about.toLowerCase().includes(q) &&
        !item.id.toLowerCase().includes(q)
      ) {
        continue;
      }
      let bucket: CatalogGroupBucket | null = null;
      for (let j = 0; j < out.length; j++) {
        if (out[j].groupId === item.groupId) {
          bucket = out[j];
          break;
        }
      }
      if (bucket === null) {
        const created: CatalogGroupBucket = {
          groupId: item.groupId,
          groupTitle: item.groupTitle,
          entries: [item],
        };
        out.push(created);
      } else {
        bucket.entries.push(item);
      }
    }
    return out;
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title: herL('Connectors'),
          trailingIcon: 'plus',
          palette: this.palette,
          onTrailing: () => {
            this.connectName = '';
            this.connectTitle = '';
            this.connectUrl = '';
            this.connectTokenUrl = '';
            this.connectOpen = true;
          },
        })

        Column() {
          Row({ space: 6 }) {
            HermeshSymbol({
              name: 'magnifyingglass',
              sizeVp: 15,
              color: this.palette.inkTertiary,
            })
            TextInput({
              text: this.query,
              placeholder: L('Search'),
            })
              .layoutWeight(1)
              .height(36)
              .fontSize(14)
              .fontColor(this.palette.ink)
              .backgroundColor('transparent')
              .padding({ left: 2, right: 2 })
              .onChange((v: string) => {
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
              .width(26)
              .height(26)
              .justifyContent(FlexAlign.Center)
              .alignItems(VerticalAlign.Center)
              .onClick(() => {
                triggerLightHaptic();
                this.query = '';
              })
            }
          }
          .width('100%')
          .height(38)
          .padding({ left: 12, right: 8 })
          .backgroundColor(this.palette.surface)
          .borderRadius(12)
          .border({ width: 0.5, color: this.palette.border })
          .alignItems(VerticalAlign.Center)
        }
        .padding({ left: 16, right: 16, top: 8, bottom: 8 })

        Scroll() {
          Column({ space: 18 }) {
            if (this.loading && this.data === null) {
              MovingMarkView({ sizeVp: 26, isDark: this.palette.isDark }).margin({ top: 48 })
            } else if (this.data !== null) {
              this.renderConnectorsBody()
            }
          }
          .width('100%')
          .padding({ left: 16, right: 16, bottom: 24 })
        }
        .align(Alignment.Top)
        .layoutWeight(1)
        .width('100%')
      }
      .width('100%')
      .height('100%')

      if (this.connectOpen) {
        HerConnectorConnectModal({
          initialName: this.connectName,
          initialTitle: this.connectTitle,
          initialUrl: this.connectUrl,
          tokenPageUrl: this.connectTokenUrl,
          existingNames: this.existingNames(),
          machineName: this.herState.machineName,
          palette: this.palette,
          onClose: () => {
            this.connectOpen = false;
          },
          onSaved: () => {
            this.reloadConnectors();
          },
        })
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderConnectorIcon(id: string, title: string, dataUri: string, isCommand: boolean) {
    HerConnectorTileView({
      connectorId: id,
      title: title,
      iconDataUri: dataUri,
      isCommand: isCommand,
      sizeVp: 36,
      palette: this.palette,
    })
  }

  @Builder
  renderConnectorsBody() {
    if (this.data !== null) {
      Column({ space: 18 }) {
        if (
          this.query.trim().length > 0 &&
          this.filteredConnected().length === 0 &&
          this.catalogGroups().length === 0
        ) {
          Column({ space: 6 }) {
            Text(herL('Nothing Called “%@” Here', this.query.trim()))
              .fontSize(16)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .textAlign(TextAlign.Center)
            Text(herL('With its MCP address, you can add it yourself.'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)
          }
          .width('100%')
          .padding(24)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })
          .alignItems(HorizontalAlign.Center)
        } else if (this.query.trim().length === 0 && this.data.connected.length === 0) {
          Column({ space: 6 }) {
            Text(herL('No Connectors Yet'))
              .fontSize(15.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            Text(
              herL(
                'Connect services such as GitHub or Notion, and Her can look things up and get things done there for you.'
              )
            )
              .fontSize(13)
              .lineHeight(18)
              .fontColor(this.palette.inkSecondary)
            Text(herL('You can also just tell Her: “Connect GitHub for me”.'))
              .fontSize(12.5)
              .fontColor(this.palette.inkTertiary)
          }
          .width('100%')
          .padding(16)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })
          .alignItems(HorizontalAlign.Start)
        }

        if (this.filteredConnected().length > 0) {
          Column({ space: 8 }) {
            Text(L('Connected'))
              .fontSize(14)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4 })

            Column() {
              ForEach(
                this.filteredConnected(),
                (c: HerConnectorItemDto, idx: number) => {
                  Column() {
                    if (idx > 0) {
                      Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 56 })
                    }
                    Row({ space: 10 }) {
                      this.renderConnectorIcon(
                        c.curatedId.length > 0 ? c.curatedId : c.name,
                        c.title,
                        c.iconDataUri,
                        c.isCommand
                      )

                      Column({ space: 2 }) {
                        Text(c.title)
                          .fontSize(14.5)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(this.palette.ink)
                        Text(c.statusLabel)
                          .fontSize(12)
                          .fontColor(c.needsOwnerAction ? this.palette.warning : this.palette.inkSecondary)
                      }
                      .layoutWeight(1)
                      .alignItems(HorizontalAlign.Start)
                      .onClick(() => {
                        AppStore.instance.pushRoute(createRouteEntry('HerConnector', c.name));
                      })

                      Toggle({ type: ToggleType.Switch, isOn: c.enabled })
                        .selectedColor(this.palette.brandAccent)
                        .enabled(c.editable)
                        .onChange((isOn: boolean) => {
                          const eng = AppStore.instance.getEngine();
                          if (eng !== null && isOn !== c.enabled) {
                            eng.her.setConnectorEnabled(c.name, isOn, c.disabledBy).then(() => {
                              this.reloadConnectors();
                            });
                          }
                        })
                    }
                    .width('100%')
                    .padding(12)
                    .alignItems(VerticalAlign.Center)
                  }
                },
                (c: HerConnectorItemDto) => `cn-${c.name}-${c.enabled}-${c.statusLook}`
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }

        // 25 Curated Catalog Groups
        ForEach(
          this.catalogGroups(),
          (grp: CatalogGroupBucket) => {
            Column({ space: 8 }) {
              Row() {
                Text(grp.groupTitle)
                  .fontSize(15)
                  .fontWeight(FontWeight.Bold)
                  .fontColor(this.palette.ink)
                  .layoutWeight(1)
                if (grp.entries.length > 4) {
                  Row({ space: 3 }) {
                    Text(herL('See All'))
                      .fontSize(13)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.accentText)
                    HermeshSymbol({
                      name: 'chevron.right',
                      sizeVp: 12,
                      color: this.palette.accentText,
                    })
                  }
                  .alignItems(VerticalAlign.Center)
                  .onClick(() => {
                    AppStore.instance.pushRoute(createRouteEntry('HerConnectorGroup', grp.groupId));
                  })
                }
              }
              .width('100%')
              .padding({ left: 4, right: 4 })
              .alignItems(VerticalAlign.Center)

              Column() {
                ForEach(
                  grp.entries.slice(0, 4),
                  (item: HerCatalogConnectorDto, idx: number) => {
                    Column() {
                      if (idx > 0) {
                        Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 58 })
                      }
                      Row({ space: 10 }) {
                        this.renderConnectorIcon(item.id, item.name, '', false)
                        Column({ space: 2 }) {
                          Text(item.name)
                            .fontSize(14.5)
                            .fontWeight(FontWeight.Medium)
                            .fontColor(this.palette.ink)
                          Text(item.about)
                            .fontSize(12)
                            .fontColor(this.palette.inkSecondary)
                            .maxLines(2)
                        }
                        .layoutWeight(1)
                        .alignItems(HorizontalAlign.Start)

                        Text(L('Connect'))
                          .fontSize(13)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(this.palette.brandAccent)
                          .padding({ left: 11, right: 11, top: 5, bottom: 5 })
                          .backgroundColor(this.palette.brandAccentSoft)
                          .borderRadius(14)
                      }
                      .width('100%')
                      .padding(12)
                      .alignItems(VerticalAlign.Center)
                      .onClick(() => {
                        this.connectName = item.id;
                        this.connectTitle = item.name;
                        this.connectUrl = item.url;
                        this.connectTokenUrl = item.tokenPageUrl;
                        this.connectOpen = true;
                      })
                    }
                  },
                  (item: HerCatalogConnectorDto) => `cat-${item.id}`
                )
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })
            }
            .width('100%')
          },
          (grp: CatalogGroupBucket) => `cg-${grp.groupId}-${grp.entries.length}`
        )

        Button(herL('Add a Custom Connector…'))
          .width('100%')
          .height(42)
          .fontSize(14)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.surface)
          .fontColor(this.palette.accentText)
          .borderRadius(14)
          .border({ width: 0.5, color: this.palette.border })
          .onClick(() => {
            this.connectName = '';
            this.connectTitle = '';
            this.connectUrl = '';
            this.connectTokenUrl = '';
            this.connectOpen = true;
          })
      }
      .width('100%')
    }
  }
}

@Component
struct HerConnectorGroupPageView {
  @Prop groupId: string = '';
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State entries: Array<HerCatalogConnectorDto> = [];
  @State groupTitle: string = '';
  @State connectOpen: boolean = false;
  @State connectEntry: HerCatalogConnectorDto | null = null;

  aboutToAppear(): void {
    this.loadGroup();
  }

  private async loadGroup(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    try {
      const v = await eng.her.loadConnectors();
      const match = v.catalog.filter((c: HerCatalogConnectorDto) => c.groupId === this.groupId);
      this.entries = match;
      if (match.length > 0) {
        this.groupTitle = match[0].groupTitle;
      }
    } catch {
      // Ignore
    }
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title: this.groupTitle.length > 0 ? this.groupTitle : herL('Connectors'),
          palette: this.palette,
        })

        Scroll() {
          Column() {
            Column() {
              ForEach(
                this.entries,
                (item: HerCatalogConnectorDto, idx: number) => {
                  Column() {
                    if (idx > 0) {
                      Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 60 })
                    }
                    Row({ space: 10 }) {
                      HerConnectorTileView({
                        connectorId: item.id,
                        title: item.name,
                        sizeVp: 36,
                        palette: this.palette,
                      })
                      Column({ space: 2 }) {
                        Text(item.name)
                          .fontSize(14.5)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(this.palette.ink)
                        Text(item.about)
                          .fontSize(12)
                          .fontColor(this.palette.inkSecondary)
                      }
                      .layoutWeight(1)
                      .alignItems(HorizontalAlign.Start)

                      Text(item.connected ? L('Connected') : L('Connect'))
                        .fontSize(13)
                        .fontWeight(item.connected ? FontWeight.Regular : FontWeight.Medium)
                        .fontColor(item.connected ? this.palette.inkSecondary : this.palette.accentText)
                    }
                    .width('100%')
                    .padding(14)
                    .alignItems(VerticalAlign.Center)
                    .onClick(() => {
                      if (item.connected) {
                        AppStore.instance.pushRoute(createRouteEntry('HerConnector', item.id));
                      } else {
                        this.connectEntry = item;
                        this.connectOpen = true;
                      }
                    })
                  }
                },
                (item: HerCatalogConnectorDto) => `cge-${item.id}-${item.connected}`
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
          }
          .width('100%')
          .padding(16)
        }
        .align(Alignment.Top)
        .layoutWeight(1)
        .width('100%')
      }
      .width('100%')
      .height('100%')

      if (this.connectOpen && this.connectEntry !== null) {
        HerConnectorConnectModal({
          initialName: this.connectEntry.id,
          initialTitle: this.connectEntry.name,
          initialUrl: this.connectEntry.url,
          tokenPageUrl: this.connectEntry.tokenPageUrl,
          existingNames: [],
          machineName: this.herState.machineName,
          palette: this.palette,
          onClose: () => {
            this.connectOpen = false;
          },
          onSaved: () => {
            this.loadGroup();
          },
        })
      }
    }
    .width('100%')
    .height('100%')
  }
}

@Component
struct HerConnectorDetailPageView {
  @Prop connectorName: string = '';
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State detail: HerConnectorDetailDto | null = null;
  @State checking: boolean = false;
  @State confirmDisconnect: boolean = false;

  aboutToAppear(): void {
    this.loadDetail();
  }

  private async loadDetail(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.connectorName.length === 0) return;
    try {
      this.detail = await eng.her.loadConnectorDetail(this.connectorName);
    } catch {
      this.detail = null;
    }
  }

  private async recheck(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.checking) return;
    this.checking = true;
    try {
      this.detail = await eng.her.checkConnector(this.connectorName);
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.checking = false;
    }
  }

  private authSymbol(c: HerConnectorItemDto): string {
    if (c.authKind === 'oauth' || c.curatedId.length > 0) return 'person.fill';
    if (c.authKind === 'credential') return 'key.fill';
    if (c.isCommand) return 'terminal';
    return 'bolt.fill';
  }

  private authTitle(c: HerConnectorItemDto): string {
    if (c.authKind === 'oauth' || c.curatedId.length > 0) {
      if (c.signedIn && c.account.length > 0) return c.account;
      return herL('Your %@ account', c.title);
    }
    if (c.authKind === 'credential') return herL('Token');
    if (c.isCommand) return herL('Runs as you');
    return herL('No sign-in needed');
  }

  private authSubtitle(c: HerConnectorItemDto): string {
    if (c.authKind === 'oauth' || c.curatedId.length > 0) {
      if (c.signedIn && c.account.length > 0) {
        return herL('Signed in with your %@ account', c.title);
      }
      return c.signedIn ? herL('Signed in') : herL('Not signed in');
    }
    if (c.authKind === 'credential') return herL('Saved on %@', this.herState.machineName);
    if (c.isCommand) return this.herState.machineName;
    return '';
  }

  private authKeptNote(c: HerConnectorItemDto): string {
    if (c.authKind === 'oauth' || c.curatedId.length > 0) {
      return herL(
        'The sign-in is kept on %@, not on this iPhone or Hermesh’s servers.',
        this.herState.machineName
      );
    }
    if (c.authKind === 'credential') {
      return herL(
        'The configuration only refers to the token; the token itself is kept on %@.',
        this.herState.machineName
      );
    }
    return '';
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title: this.detail?.connector?.title ?? this.connectorName,
          palette: this.palette,
        })

        if (this.detail === null || this.detail.connector === null) {
          Column({ space: 10 }) {
            HermeshSymbol({
              name: 'powerplug',
              sizeVp: 36,
              color: this.palette.inkTertiary,
            })
            Text(herL('This Connector Is Gone'))
              .fontSize(15.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
          .alignItems(HorizontalAlign.Center)
        } else {
          this.renderConnectorDetail()
        }
      }
      .width('100%')
      .height('100%')

      if (this.confirmDisconnect && this.detail !== null && this.detail.connector !== null) {
        this.renderDisconnectModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderConnectorDetail() {
    if (this.detail !== null && this.detail.connector !== null) {
      Scroll() {
        Column({ space: 16 }) {
          // 80x80 Hero Connector Tile
          Column({ space: 8 }) {
            HerConnectorTileView({
              connectorId:
                this.detail.connector.curatedId.length > 0
                  ? this.detail.connector.curatedId
                  : this.detail.connector.name,
              title: this.detail.connector.title,
              iconDataUri: this.detail.connector.iconDataUri,
              isCommand: this.detail.connector.isCommand,
              sizeVp: 80,
              palette: this.palette,
            })
            Text(this.detail.connector.title)
              .fontSize(21)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            Text(this.detail.connector.about)
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)
          }
          .width('100%')
          .padding({ top: 4, bottom: 2 })
          .alignItems(HorizontalAlign.Center)

          if (this.detail.connector.enabled && this.detail.connector.needsOwnerAction) {
            Column({ space: 8 }) {
              Text(
                this.detail.connector.statusLook === 'needsLogin'
                  ? herL('Her can’t use %@ until you sign in.', this.detail.connector.title)
                  : herL('Her can’t reach %@ now.', this.detail.connector.title)
              )
                .fontSize(14.5)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
              if (this.detail.connector.errorMessage.length > 0) {
                Text(this.detail.connector.errorMessage)
                  .fontSize(12)
                  .fontFamily('monospace')
                  .fontColor(this.palette.inkSecondary)
              }
              Button(
                this.detail.connector.statusLook === 'needsLogin'
                  ? herL('Sign In in the Browser')
                  : L('Retry')
              )
                .height(36)
                .fontSize(13)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(
                  this.detail.connector.statusLook === 'needsLogin'
                    ? this.palette.warning
                    : this.palette.danger
                )
                .fontColor('#FFFFFF')
                .borderRadius(18)
                .onClick(() => {
                  const eng = AppStore.instance.getEngine();
                  const cur = this.detail?.connector ?? null;
                  if (eng === null || cur === null) return;
                  if (cur.statusLook === 'needsLogin') {
                    eng.her
                      .startProviderOAuth(`mcp:${cur.name}`, new SubPageConsoleLoopbackFetcher())
                      .then(() => this.recheck());
                  } else {
                    this.recheck();
                  }
                })
            }
            .width('100%')
            .padding(14)
            .backgroundColor(this.palette.warningSoft)
            .borderRadius(16)
            .alignItems(HorizontalAlign.Start)
          }

          // Auth Summary Card (matching iOS HerConnectorPage account(c) & kept(c))
          Column({ space: 6 }) {
            Row({ space: 12 }) {
              Row() {
                HermeshSymbol({
                  name: this.authSymbol(this.detail.connector),
                  sizeVp: 18,
                  color: this.palette.inkSecondary,
                })
              }
              .width(42)
              .height(42)
              .borderRadius(21)
              .backgroundColor(this.palette.surfaceElevated)
              .justifyContent(FlexAlign.Center)
              .alignItems(VerticalAlign.Center)

              Column({ space: 2 }) {
                Text(this.authTitle(this.detail.connector))
                  .fontSize(15)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
                if (this.authSubtitle(this.detail.connector).length > 0) {
                  Text(this.authSubtitle(this.detail.connector))
                    .fontSize(12.5)
                    .fontColor(this.palette.inkSecondary)
                }
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)
            }
            .width('100%')
            .padding(14)
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
            .alignItems(VerticalAlign.Center)

            if (this.authKeptNote(this.detail.connector).length > 0) {
              Text(this.authKeptNote(this.detail.connector))
                .fontSize(12)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 8, right: 8 })
            }
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          Column({ space: 12 }) {
            Row() {
              Text(
                this.detail.connector.isCommand
                  ? herL('Run on %@', this.herState.machineName)
                  : herL('Let Her Use It')
              )
                .fontSize(15)
                .fontColor(this.palette.ink)
                .layoutWeight(1)
              Toggle({ type: ToggleType.Switch, isOn: this.detail.connector.enabled })
                .selectedColor(this.palette.brandAccent)
                .enabled(this.detail.connector.editable)
                .onChange((isOn: boolean) => {
                  const eng = AppStore.instance.getEngine();
                  const cur = this.detail?.connector ?? null;
                  if (eng !== null && cur !== null && isOn !== cur.enabled) {
                    eng.her.setConnectorEnabled(cur.name, isOn, cur.disabledBy).then(() => {
                      this.loadDetail();
                    });
                  }
                })
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)

            Divider().color(this.palette.borderSubtle).strokeWidth(0.5)

            Row({ space: 8 }) {
              Text(herL('Tools'))
                .fontSize(15)
                .fontColor(this.palette.ink)
              Blank()
              Text(
                `${this.detail.tools.length > 0 ? this.detail.tools.length : this.detail.connector.toolsCount}`
              )
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
              HermeshSymbol({
                name: 'chevron.right',
                sizeVp: 14,
                color: this.palette.inkTertiary,
              })
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)
            .onClick(() => {
              const cur = this.detail?.connector ?? null;
              if (cur !== null) {
                AppStore.instance.pushRoute(createRouteEntry('HerConnectorTools', cur.name));
              }
            })
          }
          .width('100%')
          .padding(16)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })

          Column({ space: 10 }) {
            Text(this.detail.connector.summary)
              .fontSize(12.5)
              .fontFamily('monospace')
              .fontColor(this.palette.ink)
              .copyOption(CopyOptions.LocalDevice)
            Row() {
              Text(herL('Last Checked'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
              Blank()
              Text(this.checking ? herL('Checking…') : herL('Check Again'))
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.accentText)
                .onClick(() => {
                  this.recheck();
                })
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)
          }
          .width('100%')
          .padding(16)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })
          .alignItems(HorizontalAlign.Start)

          if (this.detail.connector.editable) {
            Button(L('Disconnect'))
              .width('100%')
              .height(40)
              .fontSize(14)
              .backgroundColor(this.palette.dangerSoft)
              .fontColor(this.palette.danger)
              .borderRadius(12)
              .onClick(() => {
                this.confirmDisconnect = true;
              })
          }
        }
        .width('100%')
        .padding(16)
      }
      .align(Alignment.Top)
      .layoutWeight(1)
      .width('100%')
    }
  }

  @Builder
  renderDisconnectModal() {
    if (this.detail !== null && this.detail.connector !== null) {
      Stack() {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor('#66000000')
          .onClick(() => {
            this.confirmDisconnect = false;
          })

        Column({ space: 14 }) {
          Text(herL('Disconnect %@?', this.detail.connector.title))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Text(
            herL(
              'Her stops using it from her next step, and what was saved for it on %@ is deleted.',
              this.herState.machineName
            )
          )
            .fontSize(13.5)
            .fontColor(this.palette.inkSecondary)

          Row({ space: 10 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(38)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(10)
              .onClick(() => {
                this.confirmDisconnect = false;
              })
            Button(L('Disconnect'))
              .layoutWeight(1)
              .height(38)
              .backgroundColor(this.palette.danger)
              .fontColor('#FFFFFF')
              .borderRadius(10)
              .onClick(() => {
                const cur = this.detail?.connector ?? null;
                this.confirmDisconnect = false;
                const eng = AppStore.instance.getEngine();
                if (eng !== null && cur !== null) {
                  eng.her.disconnectConnector(cur.name, cur.curatedId.length > 0).then(() => {
                    AppStore.instance.popRoute();
                  });
                }
              })
          }
          .width('100%')
        }
        .width('86%')
        .constraintSize({ maxWidth: 380 })
        .padding(18)
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
      }
      .width('100%')
      .height('100%')
    }
  }
}

@Component
struct HerConnectorToolsPageView {
  @Prop connectorName: string = '';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;
  @State tools: Array<HerConnectorToolDto> = [];
  @State loading: boolean = true;

  aboutToAppear(): void {
    const eng = AppStore.instance.getEngine();
    if (eng !== null && this.connectorName.length > 0) {
      eng.her
        .loadConnectorTools(this.connectorName)
        .then((res: Array<HerConnectorToolDto>) => {
          this.tools = res;
        })
        .finally(() => {
          this.loading = false;
        });
    }
  }

  build() {
    Column() {
      HerSubPageHeader({
        title: herL('Tools'),
        palette: this.palette,
      })

      Scroll() {
        Column({ space: 8 }) {
          if (this.loading && this.tools.length === 0) {
            MovingMarkView({ sizeVp: 26, isDark: this.palette.isDark }).margin({ top: 48 })
          } else if (this.tools.length === 0) {
            Text(herL('Once connected, the tools it offers are listed here.'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .padding(20)
          } else {
            Column() {
              ForEach(
                this.tools,
                (t: HerConnectorToolDto, idx: number) => {
                  Column() {
                    if (idx > 0) {
                      Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 14 })
                    }
                    Column({ space: 3 }) {
                      if (t.description.length > 0) {
                        Text(t.description)
                          .fontSize(14)
                          .fontColor(this.palette.ink)
                      }
                      Text(t.name)
                        .fontSize(12)
                        .fontFamily('monospace')
                        .fontColor(this.palette.inkSecondary)
                    }
                    .width('100%')
                    .padding(14)
                    .alignItems(HorizontalAlign.Start)
                  }
                },
                (t: HerConnectorToolDto) => `ctool-${t.name}`
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
          }
        }
        .width('100%')
        .padding(16)
      }
      .align(Alignment.Top)
      .layoutWeight(1)
      .width('100%')
    }
    .width('100%')
    .height('100%')
  }
}

// --- 18, 19, 20 & 21. `HerChannels`, `HerChannelAdd`, `HerChannelAccount`, `HerChannelPlace` ---

@Component
struct HerChannelsPageView {
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State channelsView: HerChannelsViewDto | null = null;
  private pollTimer: number = -1;

  aboutToAppear(): void {
    this.fetchChannels();
    this.pollTimer = setInterval(() => {
      this.fetchChannels();
    }, 2000);
  }

  aboutToDisappear(): void {
    if (this.pollTimer >= 0) {
      clearInterval(this.pollTimer);
      this.pollTimer = -1;
    }
  }

  private async fetchChannels(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    try {
      this.channelsView = await eng.her.loadChannels();
    } catch {
      // Best-effort poll
    }
  }

  build() {
    Column() {
      HerSubPageHeader({
        title: herL('Channels'),
        palette: this.palette,
      })

      Scroll() {
        Column({ space: 18 }) {
          if (this.channelsView !== null && this.channelsView.accounts.length > 0) {
            Column({ space: 8 }) {
              Text(L('Connected'))
                .fontSize(13)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4 })

              Column() {
                ForEach(
                  this.channelsView.accounts,
                  (a: HerChannelAccountDto, idx: number) => {
                    Column() {
                      if (idx > 0) {
                        Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 54 })
                      }
                      Row({ space: 10 }) {
                        Image($rawfile(channelRawfileIcon(a.kind)))
                          .width(30)
                          .height(30)
                          .borderRadius(8)
                          .objectFit(ImageFit.Contain)
                          .border({ width: 0.5, color: this.palette.border })
                        Column({ space: 2 }) {
                          Text(a.name.length > 0 ? a.name : channelDisplayName(a.kind))
                            .fontSize(15)
                            .fontWeight(FontWeight.Medium)
                            .fontColor(this.palette.ink)
                          Text(
                            a.look === 'claim'
                              ? herL('Waiting to Be Claimed')
                              : a.look === 'unauthorized'
                                ? herL('Credentials No Longer Valid')
                                : a.look === 'failed'
                                  ? a.reason.length > 0
                                    ? a.reason
                                    : herL('Can’t Connect')
                                  : `${L('Connected')} · ${herL('%lld places', a.placesCount)}`
                          )
                            .fontSize(12)
                            .fontColor(a.warns ? this.palette.warning : this.palette.inkSecondary)
                        }
                        .layoutWeight(1)
                        .alignItems(HorizontalAlign.Start)

                        HermeshSymbol({
                          name: 'chevron.right',
                          sizeVp: 14,
                          color: this.palette.inkTertiary,
                        })
                      }
                      .width('100%')
                      .padding(14)
                      .alignItems(VerticalAlign.Center)
                      .onClick(() => {
                        AppStore.instance.pushRoute(createRouteEntry('HerChannelAccount', a.id));
                      })
                    }
                  },
                  (a: HerChannelAccountDto) => `cha-${a.id}-${a.state}-${a.placesCount}`
                )
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }

          Column({ space: 8 }) {
            Text(herL('Available'))
              .fontSize(13)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4 })

            Column() {
              this.renderChannelOffer(
                'weixin',
                herL('WeChat'),
                herL('Scan a QR code with WeChat to chat with Her there'),
                false
              )
              this.renderChannelOffer(
                'feishu',
                herL('Feishu'),
                herL('Scan a QR code to create the app in one step'),
                true
              )
              this.renderChannelOffer(
                'telegram',
                herL('Telegram'),
                herL('Enter a bot token from @BotFather'),
                true
              )
              this.renderChannelOffer(
                'lark',
                herL('Lark (International)'),
                herL('Create an app in the developer console, then enter it here'),
                true
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })

            Text(
              herL(
                'Feishu’s, Telegram’s and WeChat’s servers handle the content of these conversations, unlike end-to-end encrypted conversations in Hermesh. App credentials are stored on %@ and never pass through Hermesh’s servers.',
                this.herState.machineName
              )
            )
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4, right: 4 })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .padding(16)
      }
      .align(Alignment.Top)
      .layoutWeight(1)
      .width('100%')
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderChannelOffer(addKind: string, title: string, note: string, topDivider: boolean) {
    Column() {
      if (topDivider) {
        Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 54 })
      }
      Row({ space: 10 }) {
        Image($rawfile(channelRawfileIcon(addKind)))
          .width(30)
          .height(30)
          .borderRadius(8)
          .objectFit(ImageFit.Contain)
          .border({ width: 0.5, color: this.palette.border })
        Column({ space: 2 }) {
          Text(title)
            .fontSize(15)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
          Text(note)
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        Text(L('Connect'))
          .fontSize(13.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.accentText)
      }
      .width('100%')
      .padding(14)
      .alignItems(VerticalAlign.Center)
      .onClick(() => {
        AppStore.instance.pushRoute(createRouteEntry('HerChannelAdd', addKind));
      })
    }
  }
}

@Component
struct HerChannelAddPageView {
  @Prop addKind: string = 'feishu'; // 'feishu' | 'weixin' | 'telegram' | 'lark' | 'feishuByHand'
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State regId: string = '';
  @State regUrl: string = '';
  @State regStatus: HerChannelRegistrationDto | null = null;
  @State qrPixelMap: image.PixelMap | null = null;
  @State wxDigits: string = '';
  @State submittingDigits: boolean = false;

  @State botTokenInput: string = '';
  @State appIdInput: string = '';
  @State appSecretInput: string = '';
  @State manualScopesJson: string = '';
  @State manualEventsText: string = '';
  @State manualConnected: HerChannelConnectedDto | null = null;
  @State manualClaimed: boolean = false;
  @State busy: boolean = false;
  @State errorText: string = '';

  private pollTimer: number = -1;

  aboutToAppear(): void {
    if (this.addKind === 'feishu' || this.addKind === 'weixin') {
      this.startQrRegistration();
    } else if (this.addKind === 'lark' || this.addKind === 'feishuByHand') {
      this.loadManualSpec();
    }
  }

  aboutToDisappear(): void {
    if (this.pollTimer >= 0) {
      clearInterval(this.pollTimer);
      this.pollTimer = -1;
    }
    const eng = AppStore.instance.getEngine();
    if (
      eng !== null &&
      this.regId.length > 0 &&
      (this.regStatus === null || this.regStatus.state === 'waiting' || this.regStatus.state === 'scanned')
    ) {
      eng.her.cancelChannelRegistration(this.regId).catch(() => {});
    }
  }

  private effectiveKind(): string {
    return this.addKind === 'feishuByHand' ? 'feishu' : this.addKind;
  }

  private pageTitle(): string {
    if (this.addKind === 'weixin') return herL('Connect WeChat');
    if (this.addKind === 'telegram') return herL('Connect Telegram');
    if (this.addKind === 'lark') return herL('Connect Lark');
    return herL('Connect Feishu');
  }

  private setupSteps(): Array<string> {
    if (this.addKind === 'weixin') {
      return [
        herL('Scan the code above with WeChat on your phone, then confirm on the phone.'),
        herL(
          'Whoever scans becomes Her’s owner in WeChat; your WeChat chat with Her is the main conversation here.'
        ),
        herL('In WeChat, Her chats one to one and can’t be added to groups.'),
      ];
    }
    if (this.addKind === 'feishu') {
      return [
        herL('Feishu creates an app named “Her”, used only to send and receive Her’s messages.'),
        herL('Whoever scans becomes Her’s owner in Feishu.'),
        herL('Nothing to set up in the Feishu developer console.'),
      ];
    }
    if (this.addKind === 'telegram') {
      return [
        herL('In Telegram, find @BotFather, send /newbot and name your bot as prompted.'),
        herL('Paste the token it gives you below.'),
      ];
    }
    return [
      herL(
        'In the %@ developer console, create a custom app and enable its bot.',
        channelInSentence(this.effectiveKind())
      ),
      herL('Under Permissions, batch-import the permission list below.'),
      herL(
        'Under Events & Callbacks, choose the long connection, add the events and callbacks below, then publish a version.'
      ),
      herL('Enter the App ID and App Secret here.'),
    ];
  }

  private endedErrorNote(): string {
    if (this.regStatus?.state === 'blocked') {
      return herL('Too many wrong digits. Get a new code.');
    }
    if (this.errorText.length > 0) return this.errorText;
    return this.regStatus?.errorMessage ?? '';
  }

  private endedErrorTitle(): string {
    if (this.regStatus?.state === 'expired') return herL('The QR Code Has Expired');
    if (this.regStatus?.state === 'denied') return herL('Cancelled in Feishu');
    if (this.addKind === 'weixin') return herL('Couldn’t Connect WeChat');
    return herL('Couldn’t Create the App');
  }

  private whatsNextConnectedNote(claimedManual: boolean): string {
    const kind: string = this.effectiveKind();
    if (kind === 'weixin') {
      return herL('Send Her a message in WeChat to start.');
    }
    if (claimedManual) {
      const botLabel: string =
        this.manualConnected !== null && this.manualConnected.name.length > 0
          ? this.manualConnected.name
          : channelDisplayName(kind);
      return herL('%@ is now claimed by you.', botLabel);
    }
    return herL('Her has sent you a message in %@.', channelInSentence(kind));
  }

  private whatsNextFooter(): string {
    const kind: string = this.effectiveKind();
    if (kind === 'weixin') {
      return herL(
        'Her can do as much in WeChat as on this computer: read files, use your connectors and work in your projects.'
      );
    }
    return herL(
      'Her can do as much in %@ as on this computer: people in a group can have her read files, use your connectors and work in your projects. Only add her to groups you trust.',
      channelInSentence(kind)
    );
  }

  private async loadManualSpec(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    try {
      const ch = await eng.her.loadChannels();
      this.manualScopesJson = ch.manualScopesJson;
      this.manualEventsText = ch.manualEventsText;
    } catch {
      // Optional
    }
  }

  private async startQrRegistration(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    if (this.pollTimer >= 0) {
      clearInterval(this.pollTimer);
      this.pollTimer = -1;
    }
    this.errorText = '';
    this.regStatus = null;
    try {
      const started = await eng.her.registerChannel(this.addKind);
      this.regId = started.id;
      this.regUrl = started.url;
      if (started.url.length > 0) {
        this.qrPixelMap = await AppStore.instance.generateQrPixelMap(started.url, 420);
      }
      const intervalMs: number = this.addKind === 'weixin' ? 1000 : 2000;
      this.pollTimer = setInterval(() => {
        this.pollQrState();
      }, intervalMs);
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    }
  }

  private async pollQrState(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.regId.length === 0) return;
    try {
      const st = await eng.her.pollChannelRegistration(this.regId);
      this.regStatus = st;
      if (st.qrUrl.length > 0 && st.qrUrl !== this.regUrl) {
        this.regUrl = st.qrUrl;
        this.qrPixelMap = await AppStore.instance.generateQrPixelMap(st.qrUrl, 420);
      }
      if (
        st.state === 'connected' ||
        st.state === 'expired' ||
        st.state === 'failed' ||
        st.state === 'denied' ||
        st.state === 'blocked'
      ) {
        if (this.pollTimer >= 0) {
          clearInterval(this.pollTimer);
          this.pollTimer = -1;
        }
      }
    } catch {
      // Keep polling
    }
  }

  private async submitWeChatDigits(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const digits = this.wxDigits.trim();
    if (eng === null || this.regId.length === 0 || digits.length === 0 || this.submittingDigits) return;
    this.submittingDigits = true;
    try {
      await eng.her.submitChannelRegistrationCode(this.regId, digits);
      this.wxDigits = '';
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.submittingDigits = false;
    }
  }

  private async connectManualChannel(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    const isTg = this.addKind === 'telegram';
    const rawToken = this.botTokenInput.trim();
    const rawAppId = this.appIdInput.trim();
    const rawSecret = this.appSecretInput.trim();
    // Wipe secrets immediately
    this.botTokenInput = '';
    this.appSecretInput = '';

    if (isTg && rawToken.length === 0) return;
    if (!isTg && (rawAppId.length === 0 || rawSecret.length === 0)) return;

    this.busy = true;
    this.errorText = '';
    try {
      const targetKind = isTg ? 'telegram' : this.addKind === 'lark' ? 'lark' : 'feishu';
      const params: HerChannelManualConnectParamsDto = {
        token: isTg ? rawToken : undefined,
        appId: !isTg ? rawAppId : undefined,
        appSecret: !isTg ? rawSecret : undefined,
      };
      const connected = await eng.her.connectChannelManual(targetKind, params);
      this.manualConnected = connected;
      this.pollTimer = setInterval(() => {
        this.pollClaimStatus(connected.accountId);
      }, 2000);
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  private async pollClaimStatus(accountId: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    try {
      const acc = await eng.her.loadChannelAccount(accountId);
      if (acc.account !== null && acc.account.claimed) {
        this.manualClaimed = true;
        if (this.pollTimer >= 0) {
          clearInterval(this.pollTimer);
          this.pollTimer = -1;
        }
      }
    } catch {
      // Keep polling
    }
  }

  build() {
    Column() {
      HerSubPageHeader({
        title: this.pageTitle(),
        palette: this.palette,
      })

      Scroll() {
        Column({ space: 16 }) {
          if (this.addKind === 'feishu' || this.addKind === 'weixin') {
            this.renderQrRegistrationBody()
          } else {
            this.renderManualConnectBody()
          }
        }
        .width('100%')
        .padding(16)
      }
      .align(Alignment.Top)
      .layoutWeight(1)
      .width('100%')
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderNumberedSteps() {
    Column({ space: 10 }) {
      ForEach(
        this.setupSteps(),
        (stepText: string, idx: number) => {
          Row({ space: 10 }) {
            Row() {
              Text(`${idx + 1}`)
                .fontSize(12)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)
            }
            .width(22)
            .height(22)
            .borderRadius(11)
            .backgroundColor(this.palette.surfaceElevated)
            .justifyContent(FlexAlign.Center)

            Text(stepText)
              .fontSize(13.5)
              .lineHeight(19)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
          }
          .width('100%')
          .alignItems(VerticalAlign.Top)
        },
        (stepText: string, idx: number) => `chstep-${idx}-${stepText}`
      )
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderWhatsNextRow(title: string, note: string, topDivider: boolean) {
    Column() {
      if (topDivider) {
        Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 14 })
      }
      Column({ space: 3 }) {
        Text(title)
          .fontSize(14.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
        Text(note)
          .fontSize(12.5)
          .lineHeight(17)
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')
      .padding(14)
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder
  renderWhatsNextSummary(accountId: string, claimedManual: boolean) {
    Column({ space: 16 }) {
      Column({ space: 10 }) {
        Row() {
          HermeshSymbol({
            name: 'checkmark',
            sizeVp: 26,
            color: this.palette.success,
            strokeWidth: 2.2,
          })
        }
        .width(60)
        .height(60)
        .borderRadius(30)
        .backgroundColor(this.palette.successSoft)
        .justifyContent(FlexAlign.Center)
        .alignItems(VerticalAlign.Center)

        Text(L('Connected'))
          .fontSize(20)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)

        Text(this.whatsNextConnectedNote(claimedManual))
          .fontSize(13.5)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)
      }
      .width('100%')
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
      .alignItems(HorizontalAlign.Center)

      Column({ space: 8 }) {
        Text(herL('What’s Next'))
          .fontSize(13)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 4 })

        Column() {
          this.renderWhatsNextRow(
            herL('Chat with Her directly'),
            herL('It is the main conversation here; both sides are the same conversation'),
            false
          )
          if (this.effectiveKind() !== 'weixin') {
            this.renderWhatsNextRow(
              herL('Add Her to a group'),
              herL('Anyone in it can @ her with a question; each group is its own conversation'),
              true
            )
            this.renderWhatsNextRow(
              herL('People in those groups can chat with Her directly'),
              herL('Each person is their own conversation'),
              true
            )
          }
        }
        .width('100%')
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .border({ width: 0.5, color: this.palette.border })

        Text(this.whatsNextFooter())
          .fontSize(12)
          .lineHeight(17)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 4, right: 4 })
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)

      Button(L('Done'))
        .width('100%')
        .height(42)
        .fontWeight(FontWeight.Medium)
        .backgroundColor(this.palette.brandAccent)
        .fontColor('#FFFFFF')
        .borderRadius(21)
        .onClick(() => {
          AppStore.instance.popRoute();
          if (accountId.length > 0) {
            AppStore.instance.pushRoute(createRouteEntry('HerChannelAccount', accountId));
          }
        })
    }
    .width('100%')
  }

  @Builder
  renderQrRegistrationBody() {
    if (this.regStatus !== null && this.regStatus.state === 'connected') {
      this.renderWhatsNextSummary(this.regStatus.accountId, false)
    } else if (
      this.addKind === 'weixin' &&
      this.regStatus !== null &&
      (this.regStatus.state === 'need_code' || this.regStatus.state === 'bad_code')
    ) {
      // WeChat 8-digit confirmation code step
      Column({ space: 12 }) {
        Image($rawfile(channelRawfileIcon(this.addKind)))
          .width(36)
          .height(36)
          .borderRadius(9)
          .objectFit(ImageFit.Contain)
        Text(herL('Enter the Digits on Your Phone'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
        Text(
          this.regStatus.state === 'bad_code'
            ? herL('Those digits are wrong. Check your phone and enter them again.')
            : herL('WeChat on your phone shows a few digits. Enter them here.')
        )
          .fontSize(13.5)
          .fontColor(
            this.regStatus.state === 'bad_code' ? this.palette.warning : this.palette.inkSecondary
          )

        TextInput({
          text: this.wxDigits,
          placeholder: '123456',
        })
          .type(InputType.Number)
          .maxLength(8)
          .width('100%')
          .height(46)
          .fontSize(20)
          .fontFamily('monospace')
          .fontColor(this.palette.ink)
          .backgroundColor(this.palette.surface)
          .borderRadius(12)
          .border({ width: 0.5, color: this.palette.border })
          .onChange((v: string) => {
            this.wxDigits = v.replace(/[^0-9]/g, '').slice(0, 8);
          })

        Button(this.submittingDigits ? herL('Checking…') : L('Continue'))
          .width('100%')
          .height(42)
          .fontWeight(FontWeight.Medium)
          .enabled(!this.submittingDigits && this.wxDigits.length > 0)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(14)
          .onClick(() => {
            this.submitWeChatDigits();
          })
      }
      .width('100%')
      .padding(16)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
    } else if (
      this.errorText.length > 0 ||
      this.regStatus?.state === 'failed' ||
      this.regStatus?.state === 'expired' ||
      this.regStatus?.state === 'denied' ||
      this.regStatus?.state === 'blocked'
    ) {
      Column({ space: 12 }) {
        HermeshSymbol({
          name: 'exclamationmark.triangle',
          sizeVp: 36,
          color: this.palette.danger,
        })
        Text(this.endedErrorTitle())
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.danger)
        if (this.endedErrorNote().length > 0) {
          Text(this.endedErrorNote())
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)
        }
        Button(herL('Get a New Code'))
          .height(40)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(20)
          .onClick(() => {
            this.startQrRegistration();
          })
      }
      .width('100%')
      .padding(24)
      .alignItems(HorizontalAlign.Center)
    } else {
      Column({ space: 14 }) {
        Row({ space: 8 }) {
          Image($rawfile(channelRawfileIcon(this.addKind)))
            .width(28)
            .height(28)
            .borderRadius(7)
            .objectFit(ImageFit.Contain)
            .border({ width: 0.5, color: this.palette.border })
          Text(
            this.addKind === 'weixin'
              ? this.regStatus?.state === 'scanned'
                ? herL('Scanned')
                : herL('Scan with WeChat')
              : herL('Scan with Feishu')
          )
            .fontSize(16)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
        }
        .alignItems(VerticalAlign.Center)

        if (this.qrPixelMap !== null) {
          Image(this.qrPixelMap)
            .width(210)
            .height(210)
            .borderRadius(16)
            .padding(10)
            .backgroundColor('#FFFFFF')
            .border({ width: 0.5, color: this.palette.border })
            .opacity(this.regStatus?.state === 'scanned' ? 0.55 : 1.0)
        } else {
          MovingMarkView({ sizeVp: 28, isDark: this.palette.isDark })
        }

        Divider().color(this.palette.borderSubtle).strokeWidth(0.5)

        this.renderNumberedSteps()

        Row({ space: 6 }) {
          LoadingProgress().width(14).height(14).color(this.palette.brandAccent)
          Text(
            this.addKind === 'weixin'
              ? this.regStatus?.state === 'scanned'
                ? herL('Confirm in WeChat on your phone')
                : herL('The QR code is valid for 5 minutes · Waiting for a scan')
              : herL('The code is valid for 1 hour · Waiting for a scan')
          )
            .fontSize(12)
            .fontColor(
              this.regStatus?.state === 'scanned' ? this.palette.brandAccent : this.palette.inkSecondary
            )
        }

        if (this.addKind === 'feishu' && this.regUrl.length > 0) {
          Button(herL('Open in Feishu'))
            .width('100%')
            .height(42)
            .fontSize(14)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(14)
            .onClick(() => {
              AppStore.instance.openExternalUrl(this.regUrl);
            })
        }

        if (this.regUrl.length > 0) {
          Button(L('Copy Link'))
            .width('100%')
            .height(40)
            .fontSize(14)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.surface)
            .fontColor(this.palette.accentText)
            .borderRadius(14)
            .border({ width: 0.5, color: this.palette.border })
            .onClick(() => {
              copyTextToClipboard(this.regUrl);
              triggerLightHaptic();
              AppStore.instance.showToast(L('Copied'));
            })
        }

        if (this.addKind === 'feishu') {
          Text(herL('Already have a Feishu app? Enter it by hand'))
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.accentText)
            .padding({ top: 6 })
            .onClick(() => {
              AppStore.instance.pushRoute(createRouteEntry('HerChannelAdd', 'feishuByHand'));
            })
        }
      }
      .width('100%')
      .padding(18)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.border })
      .alignItems(HorizontalAlign.Center)
    }
  }

  @Builder
  renderManualConnectBody() {
    if (this.manualConnected !== null) {
      if (this.manualClaimed) {
        this.renderWhatsNextSummary(this.manualConnected.accountId, true)
      } else {
        // `pair <claimCode>` card
        Column({ space: 12 }) {
          Image($rawfile(channelRawfileIcon(this.addKind)))
            .width(34)
            .height(34)
            .borderRadius(8)
            .objectFit(ImageFit.Contain)

          Text(`pair ${this.manualConnected.claimCode}`)
            .fontSize(20)
            .fontFamily('monospace')
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .padding({ left: 18, right: 18, top: 10, bottom: 10 })
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(12)
            .onClick(() => {
              copyTextToClipboard(`pair ${this.manualConnected?.claimCode ?? ''}`);
              triggerLightHaptic();
              AppStore.instance.showToast(L('Copied'));
            })

          Row({ space: 8 }) {
            LoadingProgress().width(16).height(16).color(this.palette.inkSecondary)
            Text(herL('Valid for 1 hour · Waiting'))
              .fontSize(12.5)
              .fontColor(this.palette.inkSecondary)
          }
        }
        .width('100%')
        .padding(20)
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .border({ width: 0.5, color: this.palette.border })
        .alignItems(HorizontalAlign.Center)
      }
    } else if (this.addKind === 'telegram') {
      Column({ space: 14 }) {
        Row({ space: 8 }) {
          Image($rawfile(channelRawfileIcon('telegram')))
            .width(28)
            .height(28)
            .borderRadius(7)
            .objectFit(ImageFit.Contain)
          Text(herL('Telegram'))
            .fontSize(15.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
        }

        this.renderNumberedSteps()

        Divider().color(this.palette.borderSubtle).strokeWidth(0.5)

        Text(herL('Bot token'))
          .fontSize(13)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.inkSecondary)

        TextInput({
          text: this.botTokenInput,
          placeholder: '123456:ABC-DEF…',
        })
          .type(InputType.Password)
          .width('100%')
          .height(42)
          .fontSize(14)
          .fontColor(this.palette.ink)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(12)
          .onChange((v: string) => {
            this.botTokenInput = v;
          })

        if (this.errorText.length > 0) {
          Text(this.errorText)
            .fontSize(12.5)
            .fontColor(this.palette.danger)
        }

        Button(this.busy ? herL('Checking…') : L('Continue'))
          .width('100%')
          .height(42)
          .fontWeight(FontWeight.Medium)
          .enabled(!this.busy && this.botTokenInput.trim().length > 0)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(14)
          .onClick(() => {
            this.connectManualChannel();
          })
      }
      .width('100%')
      .padding(16)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
      .alignItems(HorizontalAlign.Start)
    } else {
      // Lark or Feishu manual App ID + App Secret
      Column({ space: 14 }) {
        Row({ space: 8 }) {
          Image($rawfile(channelRawfileIcon(this.addKind)))
            .width(28)
            .height(28)
            .borderRadius(7)
            .objectFit(ImageFit.Contain)
            .border({ width: 0.5, color: this.palette.border })
          Text(channelDisplayName(this.effectiveKind()))
            .fontSize(15.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
        }
        .alignItems(VerticalAlign.Center)

        this.renderNumberedSteps()

        Divider().color(this.palette.borderSubtle).strokeWidth(0.5)

        if (this.manualScopesJson.length > 0) {
          Row() {
            Text(herL('Permission list'))
              .fontSize(14)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            Text(L('Copy'))
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.accentText)
          }
          .width('100%')
          .padding(12)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(12)
          .onClick(() => {
            copyTextToClipboard(this.manualScopesJson);
            triggerLightHaptic();
            AppStore.instance.showToast(L('Copied'));
          })
        }

        if (this.manualEventsText.length > 0) {
          Row() {
            Text(herL('Events and callbacks'))
              .fontSize(14)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            Text(L('Copy'))
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.accentText)
          }
          .width('100%')
          .padding(12)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(12)
          .onClick(() => {
            copyTextToClipboard(this.manualEventsText);
            triggerLightHaptic();
            AppStore.instance.showToast(L('Copied'));
          })
        }

        Text(herL('App Credentials'))
          .fontSize(13)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.inkSecondary)

        TextInput({
          text: this.appIdInput,
          placeholder: herL('App ID'),
        })
          .width('100%')
          .height(42)
          .fontSize(14)
          .fontColor(this.palette.ink)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(12)
          .onChange((v: string) => {
            this.appIdInput = v;
          })

        TextInput({
          text: this.appSecretInput,
          placeholder: herL('App Secret'),
        })
          .type(InputType.Password)
          .width('100%')
          .height(42)
          .fontSize(14)
          .fontColor(this.palette.ink)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(12)
          .onChange((v: string) => {
            this.appSecretInput = v;
          })

        if (this.errorText.length > 0) {
          Text(this.errorText)
            .fontSize(12.5)
            .fontColor(this.palette.danger)
        }

        Button(this.busy ? herL('Checking…') : L('Continue'))
          .width('100%')
          .height(42)
          .fontWeight(FontWeight.Medium)
          .enabled(!this.busy && this.appIdInput.trim().length > 0 && this.appSecretInput.trim().length > 0)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(14)
          .onClick(() => {
            this.connectManualChannel();
          })
      }
      .width('100%')
      .padding(16)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
      .alignItems(HorizontalAlign.Start)
    }
  }
}

@Component
struct HerChannelAccountPageView {
  @Prop accountId: string = '';
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State detail: HerChannelAccountDetailDto | null = null;
  @State confirmRemove: boolean = false;
  private pollTimer: number = -1;

  aboutToAppear(): void {
    this.loadAcc();
    this.pollTimer = setInterval(() => {
      this.loadAcc();
    }, 2000);
  }

  aboutToDisappear(): void {
    if (this.pollTimer >= 0) {
      clearInterval(this.pollTimer);
      this.pollTimer = -1;
    }
  }

  private async loadAcc(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.accountId.length === 0) return;
    try {
      this.detail = await eng.her.loadChannelAccount(this.accountId);
    } catch {
      // Poll best-effort
    }
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title:
            this.detail !== null && this.detail.account !== null
              ? channelDisplayName(this.detail.account.kind)
              : herL('Channels'),
          palette: this.palette,
        })

        if (this.detail !== null && this.detail.account !== null) {
          this.renderAccountContent()
        } else {
          Column() {
            Text(herL('This connection has been removed.'))
              .fontSize(14.5)
              .fontColor(this.palette.inkSecondary)
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
        }
      }
      .width('100%')
      .height('100%')

      if (this.confirmRemove && this.detail !== null && this.detail.account !== null) {
        this.renderRemoveModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderAccountContent() {
    if (this.detail !== null && this.detail.account !== null) {
      Scroll() {
        Column({ space: 16 }) {
          Row({ space: 12 }) {
            Image($rawfile(channelRawfileIcon(this.detail.account.kind)))
              .width(36)
              .height(36)
              .borderRadius(9)
              .objectFit(ImageFit.Contain)
              .border({ width: 0.5, color: this.palette.border })
            Column({ space: 2 }) {
              Text(
                this.detail.account.username.length > 0
                  ? `${this.detail.account.name} · @${this.detail.account.username}`
                  : this.detail.account.name
              )
                .fontSize(15.5)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
              Text(this.detail.account.claimed ? L('Connected') : herL('Waiting to Be Claimed'))
                .fontSize(12.5)
                .fontColor(this.detail.account.warns ? this.palette.warning : this.palette.inkSecondary)
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)
          }
          .width('100%')
          .padding(16)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })

          if (this.detail.account.groupPrivacy) {
            Text(
              herL(
                'Telegram’s group privacy mode is on, so @ mentions in groups don’t reach the bot. Send /setprivacy to @BotFather and choose Disable, or make it a group admin, then add it to the group again.'
              )
            )
              .fontSize(12.5)
              .fontColor(this.palette.warning)
              .width('100%')
              .padding(12)
              .backgroundColor(this.palette.warningSoft)
              .borderRadius(14)
          }

          if (!this.detail.account.claimed && this.detail.claimCode.length > 0) {
            Column({ space: 8 }) {
              Text(`pair ${this.detail.claimCode}`)
                .fontSize(18)
                .fontFamily('monospace')
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
                .padding({ left: 16, right: 16, top: 8, bottom: 8 })
                .backgroundColor(this.palette.surfaceElevated)
                .borderRadius(10)
                .onClick(() => {
                  const code: string = this.detail?.claimCode ?? '';
                  copyTextToClipboard(`pair ${code}`);
                  triggerLightHaptic();
                  AppStore.instance.showToast(L('Copied'));
                })
            }
            .width('100%')
            .padding(16)
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
          }

          if (this.detail.account.claimed) {
            Column({ space: 8 }) {
              Text(herL('Places'))
                .fontSize(13)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4 })

              Column() {
                ForEach(
                  this.detail.places,
                  (p: HerChannelPlaceDto, idx: number) => {
                    Column() {
                      if (idx > 0) {
                        Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 54 })
                      }
                      Row({ space: 10 }) {
                        Row() {
                          HermeshSymbol({
                            name: p.isGroup ? 'person.2' : 'person',
                            sizeVp: 15,
                            color: this.palette.inkSecondary,
                          })
                        }
                        .width(30)
                        .height(30)
                        .borderRadius(15)
                        .backgroundColor(this.palette.surfaceElevated)
                        .justifyContent(FlexAlign.Center)
                        .alignItems(VerticalAlign.Center)

                        Column({ space: 2 }) {
                          Text(p.isMain ? L('You') : p.name)
                            .fontSize(14.5)
                            .fontWeight(FontWeight.Medium)
                            .fontColor(this.palette.ink)
                          Text(
                            p.isMain
                              ? herL('Direct Chat · Main Conversation')
                              : `${p.isGroup ? herL('Group Chat') : herL('Direct Chat')}${p.paused ? ` · ${L('Paused')}` : ''}`
                          )
                            .fontSize(12)
                            .fontColor(this.palette.inkSecondary)
                        }
                        .layoutWeight(1)
                        .alignItems(HorizontalAlign.Start)

                        HermeshSymbol({
                          name: 'chevron.right',
                          sizeVp: 14,
                          color: this.palette.inkTertiary,
                        })
                      }
                      .width('100%')
                      .padding(14)
                      .alignItems(VerticalAlign.Center)
                      .onClick(() => {
                        const r: AppRouteEntry = createRouteEntry(
                          'HerChannelPlace',
                          this.accountId,
                          this.herState.machineId
                        );
                        r.extra = p.id;
                        AppStore.instance.pushRoute(r);
                      })
                    }
                  },
                  (p: HerChannelPlaceDto) => `chp-${p.id}-${p.paused}`
                )
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }

          Button(channelDisconnectTitle(this.detail.account.kind))
            .width('100%')
            .height(40)
            .fontSize(14)
            .backgroundColor(this.palette.dangerSoft)
            .fontColor(this.palette.danger)
            .borderRadius(12)
            .onClick(() => {
              this.confirmRemove = true;
            })
        }
        .width('100%')
        .padding(16)
      }
      .align(Alignment.Top)
      .layoutWeight(1)
      .width('100%')
    }
  }

  @Builder
  renderRemoveModal() {
    if (this.detail !== null && this.detail.account !== null) {
      Stack() {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor('#66000000')
          .onClick(() => {
            this.confirmRemove = false;
          })

        Column({ space: 14 }) {
          Text(herL('Disconnect %@?', channelInSentence(this.detail.account.kind)))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)

          Text(
            herL(
              'Her stops replying in %@, and the app credentials are deleted from %@. Each place’s conversation is kept.',
              channelInSentence(this.detail.account.kind),
              this.herState.machineName
            )
          )
            .fontSize(13.5)
            .lineHeight(19)
            .fontColor(this.palette.inkSecondary)

          Row({ space: 10 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(38)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(10)
              .onClick(() => {
                this.confirmRemove = false;
              })
            Button(L('Disconnect'))
              .layoutWeight(1)
              .height(38)
              .backgroundColor(this.palette.danger)
              .fontColor('#FFFFFF')
              .borderRadius(10)
              .onClick(() => {
                this.confirmRemove = false;
                const eng = AppStore.instance.getEngine();
                if (eng !== null) {
                  eng.her.removeChannelAccount(this.accountId).then(() => {
                    AppStore.instance.showToast(L('Disconnected'));
                    AppStore.instance.popRoute();
                  });
                }
              })
          }
          .width('100%')
        }
        .width('86%')
        .constraintSize({ maxWidth: 380 })
        .padding(18)
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
      }
      .width('100%')
      .height('100%')
    }
  }
}

@Component
struct HerChannelPlacePageView {
  @Prop accountId: string = '';
  @Prop placeId: string = '';
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State place: HerChannelPlaceDto | null = null;
  @State accountKind: string = 'feishu';
  @State confirmClear: boolean = false;

  aboutToAppear(): void {
    this.loadPlace();
  }

  private async loadPlace(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.accountId.length === 0) return;
    try {
      const acc = await eng.her.loadChannelAccount(this.accountId);
      if (acc.account !== null) {
        this.accountKind = acc.account.kind;
      }
      for (let i = 0; i < acc.places.length; i++) {
        if (acc.places[i].id === this.placeId) {
          this.place = acc.places[i];
          break;
        }
      }
    } catch {
      // Ignore
    }
  }

  private nonOwnerPeople(): Array<HerChannelPersonDto> {
    if (this.place === null) return [];
    return this.place.people.filter((x: HerChannelPersonDto) => !x.isOwner);
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title:
            this.place !== null
              ? this.place.isMain
                ? herL('Main Conversation')
                : this.place.name
              : herL('Channels'),
          palette: this.palette,
        })

        if (this.place !== null) {
          this.renderPlaceBody()
        } else {
          Column() {
            MovingMarkView({ sizeVp: 26, isDark: this.palette.isDark })
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
          .alignItems(HorizontalAlign.Center)
        }
      }
      .width('100%')
      .height('100%')

      if (this.confirmClear && this.place !== null) {
        this.renderClearPlaceModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderPlaceBody() {
    if (this.place !== null) {
      Scroll() {
        Column({ space: 16 }) {
          Row() {
            Text(
              this.place.isMain
                ? herL('Reply to Your Messages')
                : this.place.isGroup
                  ? herL('Reply in This Group')
                  : herL('Reply to This Person')
            )
              .fontSize(15)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            Toggle({ type: ToggleType.Switch, isOn: !this.place.paused })
              .selectedColor(this.palette.brandAccent)
              .onChange((isOn: boolean) => {
                const eng = AppStore.instance.getEngine();
                const cur = this.place;
                if (eng !== null && cur !== null && isOn === cur.paused) {
                  eng.her.setChannelPlacePaused(this.accountId, this.placeId, !isOn).then(() => {
                    this.loadPlace();
                  });
                }
              })
          }
          .width('100%')
          .padding(16)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })

          if (!this.place.isMain) {
            Column({ space: 8 }) {
              Text(herL('People Who Asked'))
                .fontSize(13)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4 })

              Column() {
                if (this.nonOwnerPeople().length === 0) {
                  Text(herL('No one has asked anything here yet.'))
                    .fontSize(14)
                    .fontColor(this.palette.inkSecondary)
                    .padding(14)
                } else {
                  ForEach(
                    this.nonOwnerPeople(),
                    (person: HerChannelPersonDto, idx: number) => {
                      Column() {
                        if (idx > 0) {
                          Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 14 })
                        }
                        Row({ space: 8 }) {
                          Text(person.name)
                            .fontSize(14.5)
                            .fontColor(this.palette.ink)
                          if (person.blocked) {
                            Text(herL('Blocked'))
                              .fontSize(11)
                              .fontColor(this.palette.danger)
                              .backgroundColor(this.palette.dangerSoft)
                              .borderRadius(8)
                              .padding({ left: 6, right: 6, top: 2, bottom: 2 })
                          }
                          Blank()
                          Text(person.blocked ? herL('Unblock') : herL('Block'))
                            .fontSize(13)
                            .fontWeight(FontWeight.Medium)
                            .fontColor(person.blocked ? this.palette.accentText : this.palette.danger)
                            .padding({ left: 10, right: 10, top: 5, bottom: 5 })
                            .backgroundColor(this.palette.surfaceElevated)
                            .borderRadius(12)
                            .onClick(() => {
                              const eng = AppStore.instance.getEngine();
                              if (eng !== null) {
                                eng.her
                                  .setChannelPersonBlocked(this.accountId, person.id, !person.blocked)
                                  .then(() => this.loadPlace());
                              }
                            })
                        }
                        .width('100%')
                        .padding(14)
                      }
                    },
                    (person: HerChannelPersonDto) => `pp-${person.id}-${person.blocked}`
                  )
                }
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)

            Button(herL('Clear Conversation'))
              .width('100%')
              .height(40)
              .fontSize(14)
              .backgroundColor(this.palette.dangerSoft)
              .fontColor(this.palette.danger)
              .borderRadius(12)
              .onClick(() => {
                this.confirmClear = true;
              })
          }
        }
        .width('100%')
        .padding(16)
      }
      .align(Alignment.Top)
      .layoutWeight(1)
      .width('100%')
    }
  }

  @Builder
  renderClearPlaceModal() {
    if (this.place !== null) {
      Stack() {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor('#66000000')
          .onClick(() => {
            this.confirmClear = false;
          })

        Column({ space: 14 }) {
          Text(herL('Clear the conversation in “%@”?', this.place.name))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)

          Text(channelPlaceClearNote(this.place.isGroup, this.accountKind))
            .fontSize(13.5)
            .lineHeight(19)
            .fontColor(this.palette.inkSecondary)

          Row({ space: 10 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(38)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(10)
              .onClick(() => {
                this.confirmClear = false;
              })
            Button(herL('Clear Conversation'))
              .layoutWeight(1)
              .height(38)
              .backgroundColor(this.palette.danger)
              .fontColor('#FFFFFF')
              .borderRadius(10)
              .onClick(() => {
                this.confirmClear = false;
                const eng = AppStore.instance.getEngine();
                if (eng !== null) {
                  eng.her.clearChannelPlace(this.accountId, this.placeId).then(() => {
                    AppStore.instance.showToast(herL('Cleared'));
                    this.loadPlace();
                  });
                }
              })
          }
          .width('100%')
        }
        .width('86%')
        .constraintSize({ maxWidth: 380 })
        .padding(18)
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
      }
      .width('100%')
      .height('100%')
    }
  }
}

// --- 22. `HerSearch` Page ---

@Component
struct HerSearchPageView {
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State searchData: HerWebSearchDto | null = null;
  @State keyTarget: HerWebSearchSourceDto | null = null;
  @State confirmRemoveTarget: HerWebSearchSourceDto | null = null;
  @State keyDraft: string = '';
  @State savingKey: boolean = false;
  @State testingId: string = '';

  aboutToAppear(): void {
    this.loadSearch();
  }

  private async loadSearch(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    try {
      this.searchData = await eng.her.loadWebSearchSettings();
    } catch {
      // Ignore
    }
  }

  private async runTest(src: HerWebSearchSourceDto): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.testingId.length > 0) return;
    this.testingId = src.id;
    try {
      const res = await eng.her.testWebSearch(src.id);
      AppStore.instance.showToast(
        res.ok
          ? herL('%@ works · %lld results · %@ s', src.name, res.resultCount, res.elapsedSeconds.toFixed(1))
          : herL('%@ did not work: %@', src.name, res.errorMessage)
      );
      await this.loadSearch();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.testingId = '';
    }
  }

  private async saveAndTestKey(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const target = this.keyTarget;
    const rawKey = this.keyDraft.trim();
    // Wipe secret key immediately from component state
    this.keyDraft = '';
    if (eng === null || target === null || rawKey.length === 0 || this.savingKey) return;
    this.savingKey = true;
    try {
      const res = await eng.her.setWebSearchKey(target.id, rawKey);
      if (!res.saved) {
        AppStore.instance.showToast(herL('%@ refused this key. It was not saved.', target.name));
      } else {
        AppStore.instance.showToast(
          res.ok
            ? herL('%@ works · %lld results · %@ s', target.name, res.resultCount, res.elapsedSeconds.toFixed(1))
            : herL('Key saved, but the test did not get through')
        );
        this.keyTarget = null;
        await this.loadSearch();
      }
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.savingKey = false;
    }
  }

  private async confirmRemoveKey(): Promise<void> {
    const target = this.confirmRemoveTarget;
    this.confirmRemoveTarget = null;
    const eng = AppStore.instance.getEngine();
    if (eng === null || target === null) return;
    try {
      await eng.her.removeWebSearchKey(target.id);
      AppStore.instance.showToast(
        target.needs === 'key'
          ? herL('Key removed. Searches skip %@', target.name)
          : herL('Key removed. Searches go on with the free tier')
      );
      await this.loadSearch();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title: herL('Web Search'),
          palette: this.palette,
        })

        if (this.searchData !== null) {
          this.renderSearchContent()
        } else {
          Column() {
            MovingMarkView({ sizeVp: 26, isDark: this.palette.isDark })
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
          .alignItems(HorizontalAlign.Center)
        }
      }
      .width('100%')
      .height('100%')

      if (this.keyTarget !== null) {
        this.renderSearchKeyModal()
      }

      if (this.confirmRemoveTarget !== null) {
        this.renderRemoveKeyModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderSearchContent() {
    if (this.searchData !== null) {
      Scroll() {
        Column({ space: 16 }) {
          Row() {
            Text(herL('Let the Model Search the Web'))
              .fontSize(15)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            Toggle({ type: ToggleType.Switch, isOn: this.searchData.enabled })
              .selectedColor(this.palette.brandAccent)
              .onChange((isOn: boolean) => {
                const eng = AppStore.instance.getEngine();
                const cur = this.searchData;
                if (eng !== null && cur !== null && isOn !== cur.enabled) {
                  eng.her.setWebSearchEnabled(isOn).then(() => {
                    this.loadSearch();
                  });
                }
              })
          }
          .width('100%')
          .padding(16)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })
          .alignItems(VerticalAlign.Center)

          Column({ space: 8 }) {
            Text(herL('Search Services'))
              .fontSize(13)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4 })

            Column() {
              ForEach(
                this.searchData.sources,
                (src: HerWebSearchSourceDto, idx: number) => {
                  Column() {
                    if (idx > 0) {
                      Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 14 })
                    }
                    Column({ space: 8 }) {
                      Row({ space: 8 }) {
                        Column({ space: 2 }) {
                          Row({ space: 6 }) {
                            Text(src.name)
                              .fontSize(15)
                              .fontWeight(FontWeight.Medium)
                              .fontColor(this.palette.ink)
                            if (src.id === (this.searchData?.currentSourceId ?? '')) {
                              Text(herL('In use'))
                                .fontSize(11)
                                .fontWeight(FontWeight.Bold)
                                .fontColor(this.palette.brandAccent)
                                .backgroundColor(this.palette.brandAccentSoft)
                                .borderRadius(8)
                                .padding({ left: 7, right: 7, top: 2, bottom: 2 })
                            }
                          }
                          .alignItems(VerticalAlign.Center)

                          if (webSearchSourceSubtitle(src, Date.now()).length > 0) {
                            Text(webSearchSourceSubtitle(src, Date.now()))
                              .fontSize(12)
                              .fontColor(
                                src.failureKind.length > 0
                                  ? this.palette.warning
                                  : this.palette.inkSecondary
                              )
                              .maxLines(2)
                          }
                        }
                        .layoutWeight(1)
                        .alignItems(HorizontalAlign.Start)

                        Toggle({ type: ToggleType.Switch, isOn: src.enabled })
                          .selectedColor(this.palette.brandAccent)
                          .enabled(this.searchData?.enabled ?? false)
                          .onChange((isOn: boolean) => {
                            const eng = AppStore.instance.getEngine();
                            if (eng !== null && isOn !== src.enabled) {
                              eng.her.setSearchSourceEnabled(src.id, isOn).then(() => this.loadSearch());
                            }
                          })
                      }
                      .width('100%')
                      .alignItems(VerticalAlign.Center)

                      Row({ space: 12 }) {
                        if (src.needs === 'account' && !src.configured) {
                          Text(L('Connect'))
                            .fontSize(12.5)
                            .fontWeight(FontWeight.Medium)
                            .fontColor(this.palette.accentText)
                            .onClick(() => {
                              AppStore.instance.pushRoute(createRouteEntry('HerModel'));
                            })
                        } else if (src.needs !== 'account' && src.keyOrigin !== 'env') {
                          Text(src.keyOrigin === 'saved' ? herL('Replace Key') : herL('Add Key'))
                            .fontSize(12.5)
                            .fontWeight(FontWeight.Medium)
                            .fontColor(this.palette.accentText)
                            .onClick(() => {
                              this.keyDraft = '';
                              this.keyTarget = src;
                            })
                        }

                        if (src.configured) {
                          Text(this.testingId === src.id ? herL('Checking…') : herL('Test Search'))
                            .fontSize(12.5)
                            .fontWeight(FontWeight.Medium)
                            .fontColor(this.palette.accentText)
                            .onClick(() => {
                              this.runTest(src);
                            })
                        }

                        if (src.keyOrigin === 'saved') {
                          Text(herL('Remove Key'))
                            .fontSize(12.5)
                            .fontColor(this.palette.danger)
                            .onClick(() => {
                              this.confirmRemoveTarget = src;
                            })
                        }
                      }
                      .width('100%')
                    }
                    .width('100%')
                    .padding(14)
                  }
                },
                (src: HerWebSearchSourceDto) =>
                  `ws-${src.id}-${src.enabled}-${src.keyOrigin}-${src.failureKind}-${this.testingId}`
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })

            if (this.searchData.enabled && this.searchData.noneEnabled) {
              Text(herL('Every service is off, so the model can’t search right now.'))
                .fontSize(12.5)
                .fontColor(this.palette.warning)
                .padding({ left: 4, right: 4 })
            }
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
          .enabled(this.searchData.enabled)
          .opacity(this.searchData.enabled ? 1.0 : 0.5)
        }
        .width('100%')
        .padding(16)
      }
      .align(Alignment.Top)
      .layoutWeight(1)
      .width('100%')
    }
  }

  @Builder
  renderSearchKeyModal() {
    if (this.keyTarget !== null) {
      Stack() {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor('#66000000')
          .onClick(() => {
            this.keyDraft = '';
            this.keyTarget = null;
          })

        Column({ space: 12 }) {
          Text(
            this.keyTarget.keyOrigin === 'saved'
              ? herL('Replace %@ Key', this.keyTarget.name)
              : herL('Add %@ Key', this.keyTarget.name)
          )
            .fontSize(16.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)

          TextInput({
            text: this.keyDraft,
            placeholder: L('API Key'),
          })
            .type(InputType.Password)
            .width('100%')
            .height(40)
            .fontSize(14)
            .fontColor(this.palette.ink)
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(10)
            .onChange((v: string) => {
              this.keyDraft = v;
            })

          if (this.keyTarget.keyPageUrl.length > 0) {
            Text(herL('Get one from %@', this.keyTarget.name))
              .fontSize(13)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.accentText)
              .onClick(() => {
                const url: string = this.keyTarget?.keyPageUrl ?? '';
                if (url.length > 0) {
                  AppStore.instance.openExternalUrl(url);
                }
              })
          }

          Row({ space: 10 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(38)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(10)
              .onClick(() => {
                this.keyDraft = '';
                this.keyTarget = null;
              })
            Button(this.savingKey ? herL('Checking…') : herL('Save and Test'))
              .layoutWeight(1)
              .height(38)
              .fontWeight(FontWeight.Medium)
              .enabled(!this.savingKey && this.keyDraft.trim().length > 0)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(10)
              .onClick(() => {
                this.saveAndTestKey();
              })
          }
          .width('100%')
        }
        .width('86%')
        .constraintSize({ maxWidth: 380 })
        .padding(18)
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
      }
      .width('100%')
      .height('100%')
    }
  }

  @Builder
  renderRemoveKeyModal() {
    if (this.confirmRemoveTarget !== null) {
      Stack() {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor('#66000000')
          .onClick(() => {
            this.confirmRemoveTarget = null;
          })

        Column({ space: 14 }) {
          Text(herL('Remove the %@ key?', this.confirmRemoveTarget.name))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)

          Text(
            this.confirmRemoveTarget.needs === 'key'
              ? herL('The key is deleted from the credential store, and searches skip this service.')
              : herL('The key is deleted from the credential store, and searches go on with the free tier.')
          )
            .fontSize(13.5)
            .lineHeight(19)
            .fontColor(this.palette.inkSecondary)

          Row({ space: 10 }) {
            Button(L('Cancel'))
              .layoutWeight(1)
              .height(38)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(10)
              .onClick(() => {
                this.confirmRemoveTarget = null;
              })
            Button(L('Remove'))
              .layoutWeight(1)
              .height(38)
              .backgroundColor(this.palette.danger)
              .fontColor('#FFFFFF')
              .borderRadius(10)
              .onClick(() => {
                this.confirmRemoveKey();
              })
          }
          .width('100%')
        }
        .width('86%')
        .constraintSize({ maxWidth: 380 })
        .padding(18)
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
      }
      .width('100%')
      .height('100%')
    }
  }
}

// --- 23. `HerBrowser` (Browser Settings + Touch-Mapped `HerLiveBrowserView`) ---

interface MappedPagePoint {
  x: number;
  y: number;
}

@Component
struct HerLiveBrowserView {
  @Prop sessionId: string = '';
  @Prop initialTab: string = '';
  @Prop titleHint: string = '';
  @Prop approveOnDone: boolean = false;
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;
  onClose: () => void = () => {};

  @State activeTab: string = '';
  @State currentUrl: string = '';
  @State connecting: boolean = true;
  @State errorText: string = '';
  @State typedText: string = '';
  @State zoomScale: number = 1.0;

  private canvasWidthVp: number = 360;
  private canvasHeightVp: number = 540;
  private pinchBaseScale: number = 1.0;
  private touchDownX: number = 0;
  private touchDownY: number = 0;
  private lastTouchX: number = 0;
  private lastTouchY: number = 0;
  private lastWheelMs: number = 0;
  private didDrag: boolean = false;
  private stopped: boolean = false;

  aboutToAppear(): void {
    this.startStream();
  }

  aboutToDisappear(): void {
    this.stopStream();
  }

  private effectiveSessionId(): string {
    return getOpenedHerSessionId(this.herState, this.sessionId);
  }

  private controlsInteractive(): boolean {
    return !this.connecting && this.errorText.length === 0;
  }

  private async startStream(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    this.connecting = true;
    this.errorText = '';
    try {
      const started = await eng.her.startLiveBrowser(
        this.effectiveSessionId(),
        this.initialTab.length > 0 ? this.initialTab : undefined
      );
      this.activeTab = started.tab;
      this.currentUrl = started.url;
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.connecting = false;
    }
  }

  private stopStream(): void {
    if (this.stopped) return;
    this.stopped = true;
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      eng.her
        .stopLiveBrowser(
          this.effectiveSessionId(),
          this.activeTab.length > 0 ? this.activeTab : undefined
        )
        .catch(() => {});
    }
  }

  private mapTouchToRemotePage(touchX: number, touchY: number, frame: HerLiveBrowserFrameDto): MappedPagePoint | null {
    const cw = Math.max(1, this.canvasWidthVp);
    const ch = Math.max(1, this.canvasHeightVp);
    const fw = Math.max(1, frame.width);
    const fh = Math.max(1, frame.height);
    const z = Math.max(1.0, this.zoomScale);
    const cx = cw / 2;
    const cy = ch / 2;
    const unzoomedX = cx + (touchX - cx) / z;
    const unzoomedY = cy + (touchY - cy) / z;
    const scale = Math.min(cw / fw, ch / fh);
    const drawnW = fw * scale;
    const drawnH = fh * scale;
    const offsetX = (cw - drawnW) / 2;
    const offsetY = (ch - drawnH) / 2;
    const relX = (unzoomedX - offsetX) / Math.max(1, drawnW);
    const relY = (unzoomedY - offsetY) / Math.max(1, drawnH);
    if (relX < 0 || relX > 1 || relY < 0 || relY > 1) {
      return null;
    }
    const pt: MappedPagePoint = {
      x: Math.round(relX * fw),
      y: Math.round(relY * fh),
    };
    return pt;
  }

  private sendInputPayload(payload: Record<string, Object | string | number | boolean | null>): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null || !this.controlsInteractive()) return;
    const evt: HerLiveBrowserInputDto = {
      sessionId: this.effectiveSessionId(),
      tab: this.activeTab.length > 0 ? this.activeTab : undefined,
      payload: payload,
    };
    eng.her.sendLiveBrowserInput(evt).catch(() => {});
  }

  private sendClickAt(pt: MappedPagePoint): void {
    const downPayload: Record<string, Object | string | number | boolean | null> = {};
    downPayload['type'] = 'mouse_down';
    downPayload['x'] = pt.x;
    downPayload['y'] = pt.y;
    downPayload['button'] = 'left';
    downPayload['click_count'] = 1;
    const upPayload: Record<string, Object | string | number | boolean | null> = {};
    upPayload['type'] = 'mouse_up';
    upPayload['x'] = pt.x;
    upPayload['y'] = pt.y;
    upPayload['button'] = 'left';
    upPayload['click_count'] = 1;
    this.sendInputPayload(downPayload);
    this.sendInputPayload(upPayload);
  }

  private sendWheelAt(pt: MappedPagePoint, dx: number, dy: number): void {
    const wheelPayload: Record<string, Object | string | number | boolean | null> = {};
    wheelPayload['type'] = 'wheel';
    wheelPayload['x'] = pt.x;
    wheelPayload['y'] = pt.y;
    wheelPayload['delta_x'] = dx;
    wheelPayload['delta_y'] = dy;
    this.sendInputPayload(wheelPayload);
  }

  private sendTypedText(): void {
    if (this.typedText.length === 0 || !this.controlsInteractive()) return;
    const txt = this.typedText;
    this.typedText = '';
    const insertPayload: Record<string, Object | string | number | boolean | null> = {};
    insertPayload['type'] = 'insert_text';
    insertPayload['text'] = txt;
    this.sendInputPayload(insertPayload);
  }

  private sendKeyTap(keyName: string): void {
    if (!this.controlsInteractive()) return;
    const downPayload: Record<string, Object | string | number | boolean | null> = {};
    downPayload['type'] = 'key_down';
    downPayload['key'] = keyName;
    downPayload['modifiers'] = 0;
    const upPayload: Record<string, Object | string | number | boolean | null> = {};
    upPayload['type'] = 'key_up';
    upPayload['key'] = keyName;
    upPayload['modifiers'] = 0;
    this.sendInputPayload(downPayload);
    this.sendInputPayload(upPayload);
  }

  private handleTouch(ev: TouchEvent): void {
    if (!this.controlsInteractive()) return;
    const frame = this.herState.liveBrowserFrame;
    if (frame === null || ev.touches.length === 0) return;
    if (ev.touches.length > 1) {
      this.didDrag = true;
      return;
    }
    const t = ev.touches[0];
    if (ev.type === TouchType.Down) {
      this.touchDownX = t.x;
      this.touchDownY = t.y;
      this.lastTouchX = t.x;
      this.lastTouchY = t.y;
      this.didDrag = false;
    } else if (ev.type === TouchType.Move) {
      const dist = Math.hypot(t.x - this.touchDownX, t.y - this.touchDownY);
      if (dist > 10) {
        this.didDrag = true;
        const now = Date.now();
        if (now - this.lastWheelMs >= 60) {
          this.lastWheelMs = now;
          const dx = (-(t.x - this.lastTouchX) * 2) / Math.max(1.0, this.zoomScale);
          const dy = (-(t.y - this.lastTouchY) * 2) / Math.max(1.0, this.zoomScale);
          this.lastTouchX = t.x;
          this.lastTouchY = t.y;
          const pt = this.mapTouchToRemotePage(t.x, t.y, frame);
          if (pt !== null) {
            this.sendWheelAt(pt, dx, dy);
          }
        }
      }
    } else if (ev.type === TouchType.Up && !this.didDrag) {
      const pt = this.mapTouchToRemotePage(t.x, t.y, frame);
      if (pt !== null) {
        triggerLightHaptic();
        this.sendClickAt(pt);
      }
    }
  }

  build() {
    Column() {
      // Top Bar: Cancel | Remote Browser | Done
      Row({ space: 10 }) {
        Text(L('Cancel'))
          .fontSize(14.5)
          .fontColor(this.palette.inkSecondary)
          .onClick(() => {
            this.stopStream();
            this.onClose();
          })

        Text(this.titleHint.length > 0 ? this.titleHint : herL('Remote Browser'))
          .fontSize(16)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textAlign(TextAlign.Center)
          .layoutWeight(1)

        Text(L('Done'))
          .fontSize(14.5)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.accentText)
          .enabled(!this.connecting)
          .opacity(this.connecting ? 0.45 : 1.0)
          .onClick(() => {
            if (this.connecting) return;
            this.stopStream();
            const eng = AppStore.instance.getEngine();
            if (this.approveOnDone && eng !== null && this.herState.pendingApproval !== null) {
              eng.her.decideApproval('once').catch(() => {});
            }
            this.onClose();
          })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 10 })
      .backgroundColor(this.palette.surface)

      // URL Bar + 1x..4x Zoom Reset
      Row({ space: 6 }) {
        HermeshSymbol({
          name: 'lock.fill',
          sizeVp: 12,
          color: this.palette.inkTertiary,
        })
        Text(
          this.herState.liveBrowserFrame !== null && this.herState.liveBrowserFrame.url.length > 0
            ? this.herState.liveBrowserFrame.url
            : this.currentUrl.length > 0
              ? this.currentUrl
              : 'about:blank'
        )
          .fontSize(12)
          .fontFamily('monospace')
          .fontColor(this.palette.inkSecondary)
          .maxLines(1)
          .layoutWeight(1)

        if (this.zoomScale > 1.01) {
          Text(`${this.zoomScale.toFixed(1)}x · ${L('Reset')}`)
            .fontSize(11.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.accentText)
            .padding({ left: 8, right: 8, top: 2, bottom: 2 })
            .backgroundColor(this.palette.surface)
            .borderRadius(10)
            .onClick(() => {
              this.zoomScale = 1.0;
              this.pinchBaseScale = 1.0;
            })
        }
      }
      .width('100%')
      .padding({ left: 14, right: 14, top: 6, bottom: 6 })
      .backgroundColor(this.palette.surfaceElevated)
      .alignItems(VerticalAlign.Center)

      // Touch-Mapped Remote Page JPEG Canvas with 1x..4x PinchGesture Zoom
      Stack() {
        if (this.errorText.length > 0) {
          Text(this.errorText)
            .fontSize(13)
            .fontColor(this.palette.warning)
            .padding(20)
            .textAlign(TextAlign.Center)
        } else if (
          this.herState.liveBrowserFrame !== null &&
          this.herState.liveBrowserFrame.jpegBase64.length > 0
        ) {
          Image(`data:image/jpeg;base64,${this.herState.liveBrowserFrame.jpegBase64}`)
            .width('100%')
            .height('100%')
            .objectFit(ImageFit.Contain)
            .scale({ x: this.zoomScale, y: this.zoomScale })
        } else {
          Column({ space: 8 }) {
            LoadingProgress().width(28).height(28).color('#FFFFFF')
            Text(this.connecting ? herL('Connecting to remote page…') : herL('Waiting for frame…'))
              .fontSize(13)
              .fontColor('#CCCCCC')
          }
        }
      }
      .width('100%')
      .layoutWeight(1)
      .backgroundColor('#000000')
      .clip(true)
      .onAreaChange((_oldArea: Area, newArea: Area) => {
        const w = Number(newArea.width);
        const h = Number(newArea.height);
        if (w > 0) this.canvasWidthVp = w;
        if (h > 0) this.canvasHeightVp = h;
      })
      .onTouch((ev: TouchEvent) => {
        this.handleTouch(ev);
      })
      .gesture(
        PinchGesture({ fingers: 2 })
          .onActionStart(() => {
            this.pinchBaseScale = this.zoomScale;
            this.didDrag = true;
          })
          .onActionUpdate((ev: GestureEvent) => {
            const clamped: number = Math.min(4.0, Math.max(1.0, this.pinchBaseScale * ev.scale));
            this.zoomScale = clamped;
          })
      )

      // Focused Field Input + Backspace + Enter Bar (42x40vp buttons)
      Row({ space: 8 }) {
        TextInput({
          text: this.typedText,
          placeholder: herL('Type into focused field…'),
        })
          .layoutWeight(1)
          .height(40)
          .fontSize(14)
          .enabled(this.controlsInteractive())
          .fontColor(this.palette.ink)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(10)
          .onChange((v: string) => {
            this.typedText = v;
          })
          .onSubmit(() => {
            this.sendTypedText();
          })

        Button({ type: ButtonType.Normal }) {
          HermeshSymbol({
            name: 'arrow.up',
            sizeVp: 17,
            color: '#FFFFFF',
          })
        }
          .width(42)
          .height(40)
          .padding(0)
          .enabled(this.controlsInteractive() && this.typedText.length > 0)
          .backgroundColor(this.palette.brandAccent)
          .borderRadius(20)
          .onClick(() => {
            this.sendTypedText();
          })

        Button({ type: ButtonType.Normal }) {
          HermeshSymbol({
            name: 'delete.left',
            sizeVp: 17,
            color: this.palette.ink,
          })
        }
          .width(42)
          .height(40)
          .padding(0)
          .enabled(this.controlsInteractive())
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(10)
          .onClick(() => {
            this.sendKeyTap('Backspace');
          })

        Button({ type: ButtonType.Normal }) {
          HermeshSymbol({
            name: 'return',
            sizeVp: 17,
            color: this.palette.ink,
          })
        }
          .width(42)
          .height(40)
          .padding(0)
          .enabled(this.controlsInteractive())
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(10)
          .onClick(() => {
            this.sendKeyTap('Enter');
          })
      }
      .width('100%')
      .padding({ left: 12, right: 12, top: 8, bottom: 10 })
      .backgroundColor(this.palette.surface)
      .border({ width: { top: 0.5 }, color: this.palette.border })
      .opacity(this.controlsInteractive() ? 1.0 : 0.55)
    }
    .width('100%')
    .height('100%')
  }
}

@Component
struct HerBrowserPageView {
  @Prop route: AppRouteEntry = createRouteEntry('HerBrowser');
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State settings: HerBrowserSettingsDto | null = null;
  @State installing: boolean = false;
  @State newSiteInput: string = '';
  @State newSiteLevel: string = 'act';
  @State liveViewOpen: boolean = false;

  aboutToAppear(): void {
    if (this.route.extra === 'live') {
      this.liveViewOpen = true;
    } else {
      this.loadBrowser();
    }
  }

  private async loadBrowser(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    try {
      this.settings = await eng.her.loadBrowserSettings();
    } catch {
      // Ignore
    }
  }

  private async applyBrowserEdit(keyPath: string, value: boolean | string | null): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    const edit: HerBrowserConfigEditDto = {
      keyPath: keyPath,
      value: value,
    };
    try {
      await eng.her.updateBrowserConfig([edit]);
      await this.loadBrowser();
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    }
  }

  private addSiteException(): void {
    const origin = normalizeSiteOrigin(this.newSiteInput);
    if (origin.length === 0) {
      AppStore.instance.showToast(herL('Enter a site such as example.com or https://example.com.'));
      return;
    }
    this.newSiteInput = '';
    this.applyBrowserEdit(`browser.sites.${origin}`, this.newSiteLevel);
  }

  build() {
    if (this.liveViewOpen) {
      HerLiveBrowserView({
        sessionId: this.route.sessionId,
        initialTab: this.route.id,
        titleHint: this.route.path,
        approveOnDone: this.route.extra === 'live',
        herState: this.herState,
        palette: this.palette,
        onClose: () => {
          if (this.route.extra === 'live') {
            AppStore.instance.popRoute();
          } else {
            this.liveViewOpen = false;
            this.loadBrowser();
          }
        },
      })
    } else {
      Column() {
        HerSubPageHeader({
          title: herL('Browser'),
          palette: this.palette,
        })

        if (this.settings !== null) {
          this.renderBrowserSettings()
        } else {
          Column() {
            MovingMarkView({ sizeVp: 26, isDark: this.palette.isDark })
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
          .alignItems(HorizontalAlign.Center)
        }
      }
      .width('100%')
      .height('100%')
    }
  }

  @Builder
  renderBrowserSettings() {
    if (this.settings !== null) {
      Scroll() {
        Column({ space: 16 }) {
          // Master toggle
          Row() {
            Text(herL('Allow Her to Control Browsers'))
              .fontSize(15)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            Toggle({ type: ToggleType.Switch, isOn: this.settings.controlling })
              .selectedColor(this.palette.brandAccent)
              .onChange((isOn: boolean) => {
                const cur = this.settings;
                if (cur !== null && isOn !== cur.controlling) {
                  this.applyBrowserEdit('browser.enabled', isOn);
                }
              })
          }
          .width('100%')
          .padding(16)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })
          .alignItems(VerticalAlign.Center)

          // Lower browser settings dimmed & disabled when `controlling === false`
          Column({ space: 16 }) {
            // Default Browser & Your Chrome Extension
            Column({ space: 12 }) {
              Row() {
                Text(herL('Default Browser'))
                  .fontSize(14.5)
                  .fontColor(this.palette.ink)
                  .layoutWeight(1)

                Text(this.settings.prefersYours ? herL('Your Chrome') : herL('Built-in Browser'))
                  .fontSize(13.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.accentText)
                  .onClick(() => {
                    const cur = this.settings;
                    if (cur !== null && cur.yoursState === 'on') {
                      this.applyBrowserEdit('browser.default', cur.prefersYours ? 'builtin' : 'yours');
                    }
                  })
              }
              .width('100%')

              Divider().color(this.palette.borderSubtle).strokeWidth(0.5)

              Row() {
                Text(herL('Your Chrome'))
                  .fontSize(14.5)
                  .fontColor(this.palette.ink)
                  .layoutWeight(1)
                Text(
                  this.settings.yoursState === 'on'
                    ? herL('In use')
                    : this.settings.yoursState === 'ready'
                      ? L('Connected')
                      : herL('Not connected')
                )
                  .fontSize(13)
                  .fontColor(this.settings.yoursState === 'on' ? this.palette.success : this.palette.inkSecondary)
              }
              .width('100%')

              if (this.settings.yoursState === 'ready') {
                Button(herL('Use'))
                  .width('100%')
                  .height(36)
                  .fontSize(13)
                  .fontWeight(FontWeight.Medium)
                  .backgroundColor(this.palette.surfaceElevated)
                  .fontColor(this.palette.accentText)
                  .borderRadius(10)
                  .onClick(() => {
                    this.applyBrowserEdit('browser.extension', true);
                  })
              } else if (this.settings.yoursState === 'on' || this.settings.yoursState === 'lost') {
                Button(herL('Stop Using'))
                  .width('100%')
                  .height(36)
                  .fontSize(13)
                  .backgroundColor(this.palette.dangerSoft)
                  .fontColor(this.palette.danger)
                  .borderRadius(10)
                  .onClick(() => {
                    this.applyBrowserEdit('browser.extension', false);
                  })
              }
            }
            .width('100%')
            .padding(16)
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })

            // Built-in Browser
            Column({ space: 10 }) {
              Text(herL('Built-in Browser'))
                .fontSize(13)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)

              Text(
                this.settings.builtinProgram.length > 0 ? this.settings.builtinProgram : herL('Install Browser')
              )
                .fontSize(14)
                .fontColor(this.palette.ink)

              if (this.settings.builtinProgram.length === 0 && this.settings.canInstallBuiltin) {
                Button(this.installing ? herL('Installing…') : herL('Install Browser'))
                  .width('100%')
                  .height(38)
                  .fontSize(13.5)
                  .fontWeight(FontWeight.Medium)
                  .enabled(!this.installing)
                  .backgroundColor(this.palette.brandAccent)
                  .fontColor('#FFFFFF')
                  .borderRadius(12)
                  .onClick(() => {
                    const eng = AppStore.instance.getEngine();
                    if (eng !== null) {
                      this.installing = true;
                      eng.her
                        .installBuiltinBrowser()
                        .then(() => this.loadBrowser())
                        .finally(() => {
                          this.installing = false;
                        });
                    }
                  })
              }
            }
            .width('100%')
            .padding(16)
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
            .alignItems(HorizontalAlign.Start)

            // Site Permissions (`All Sites` & `Exceptions`)
            Column({ space: 10 }) {
              Text(herL('Site Permissions'))
                .fontSize(13)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)

              Row({ space: 6 }) {
                this.renderAllSitesChoice('ask', herL('Ask First'))
                this.renderAllSitesChoice('navigate', herL('Open Only'))
                this.renderAllSitesChoice('act', herL('Open and Act'))
              }
              .width('100%')
              .padding(3)
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(12)

              Text(herL('Exceptions'))
                .fontSize(13)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)
                .padding({ top: 6 })

              if (this.settings.siteExceptions.length === 0) {
                Text(herL('No exceptions yet. “Always allow” in a conversation adds a site here.'))
                  .fontSize(12.5)
                  .fontColor(this.palette.inkSecondary)
              }

              ForEach(
                this.settings.siteExceptions,
                (ex: HerBrowserSiteExceptionDto) => {
                  Row({ space: 8 }) {
                    Text(ex.origin)
                      .fontSize(13.5)
                      .fontColor(this.palette.ink)
                      .layoutWeight(1)
                    Text(siteLevelLabel(ex.level))
                      .fontSize(12.5)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.accentText)
                      .onClick(() => {
                        const next =
                          ex.level === 'act'
                            ? 'navigate'
                            : ex.level === 'navigate'
                              ? 'ask'
                              : ex.level === 'ask'
                                ? 'deny'
                                : 'act';
                        this.applyBrowserEdit(`browser.sites.${ex.origin}`, next);
                      })
                    Text(L('Remove'))
                      .fontSize(12)
                      .fontColor(this.palette.danger)
                      .onClick(() => {
                        this.applyBrowserEdit(`browser.sites.${ex.origin}`, null);
                      })
                  }
                  .width('100%')
                  .padding(10)
                  .backgroundColor(this.palette.surfaceElevated)
                  .borderRadius(10)
                },
                (ex: HerBrowserSiteExceptionDto) => `bex-${ex.origin}-${ex.level}`
              )

              Row({ space: 8 }) {
                TextInput({
                  text: this.newSiteInput,
                  placeholder: 'example.com',
                })
                  .layoutWeight(1)
                  .height(38)
                  .fontSize(13.5)
                  .fontColor(this.palette.ink)
                  .backgroundColor(this.palette.surfaceElevated)
                  .borderRadius(10)
                  .onChange((v: string) => {
                    this.newSiteInput = v;
                  })

                Text(siteLevelLabel(this.newSiteLevel))
                  .fontSize(12.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.accentText)
                  .onClick(() => {
                    this.newSiteLevel =
                      this.newSiteLevel === 'act'
                        ? 'navigate'
                        : this.newSiteLevel === 'navigate'
                          ? 'ask'
                          : this.newSiteLevel === 'ask'
                            ? 'deny'
                            : 'act';
                  })

                Button(L('Add'))
                  .height(36)
                  .fontSize(13)
                  .fontWeight(FontWeight.Medium)
                  .enabled(this.newSiteInput.trim().length > 0)
                  .backgroundColor(this.palette.brandAccent)
                  .fontColor('#FFFFFF')
                  .borderRadius(10)
                  .onClick(() => {
                    this.addSiteException();
                  })
              }
              .width('100%')
              .alignItems(VerticalAlign.Center)
            }
            .width('100%')
            .padding(16)
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
            .alignItems(HorizontalAlign.Start)
          }
          .width('100%')
          .enabled(this.settings.controlling)
          .opacity(this.settings.controlling ? 1.0 : 0.5)
        }
        .width('100%')
        .padding(16)
      }
      .align(Alignment.Top)
      .layoutWeight(1)
      .width('100%')
    }
  }

  @Builder
  renderAllSitesChoice(lv: string, label: string) {
    Row() {
      Text(label)
        .fontSize(12)
        .fontWeight((this.settings?.allSitesLevel ?? '') === lv ? FontWeight.Bold : FontWeight.Regular)
        .fontColor(
          (this.settings?.allSitesLevel ?? '') === lv ? this.palette.ink : this.palette.inkSecondary
        )
    }
    .layoutWeight(1)
    .height(30)
    .borderRadius(9)
    .backgroundColor((this.settings?.allSitesLevel ?? '') === lv ? this.palette.surface : 'transparent')
    .justifyContent(FlexAlign.Center)
    .onClick(() => {
      const cur = this.settings;
      if (cur !== null && cur.allSitesLevel !== lv) {
        this.applyBrowserEdit('browser.sites.*', lv);
      }
    })
  }
}

// --- 24, 25 & 26. `HerEnvironment`, `HerStorage`, `HerConsole` ---

@Component
struct HerEnvironmentPageView {
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State totalStorageBytes: number = -1;
  @State addMachineOpen: boolean = false;
  @State turnOffOpen: boolean = false;
  @State busy: boolean = false;

  aboutToAppear(): void {
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      eng.her
        .loadStorageUsage()
        .then((u: HerStorageUsageDto) => {
          this.totalStorageBytes = u.totalBytes;
        })
        .catch(() => {});
    }
  }

  private enabledMachines(): Array<HerMachineOptionDto> {
    return this.herState.availableMachines.filter((m: HerMachineOptionDto) => m.herEnabled);
  }

  private otherMachines(): Array<HerMachineOptionDto> {
    return this.herState.availableMachines.filter((m: HerMachineOptionDto) => !m.herEnabled);
  }

  private isMachineOnline(): boolean {
    if (this.herState.statusPhase === 'offline') return false;
    for (let i = 0; i < this.herState.availableMachines.length; i++) {
      const m: HerMachineOptionDto = this.herState.availableMachines[i];
      if (m.machineId === this.herState.machineId) {
        return m.online;
      }
    }
    return true;
  }

  private async turnOffHer(eraseData: boolean): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy || !this.isMachineOnline()) return;
    this.busy = true;
    this.turnOffOpen = false;
    try {
      const mName = this.herState.machineName;
      await eng.her.disableHerOnMachine(this.herState.machineId, eraseData);
      AppStore.instance.showToast(
        eraseData
          ? herL('Her is off on %@, and her data is erased', mName)
          : herL('Her is off on %@', mName)
      );
      let guard: number = 0;
      while (AppStore.instance.routeStack.length > 0 && guard < 32) {
        if (!AppStore.instance.popRoute()) {
          break;
        }
        guard++;
      }
    } catch (err) {
      AppStore.instance.showToast(err instanceof Error ? err.message : String(err));
    } finally {
      this.busy = false;
    }
  }

  build() {
    Stack() {
      Column() {
        HerSubPageHeader({
          title: L('Environment'),
          palette: this.palette,
        })

        Scroll() {
          Column({ space: 18 }) {
            // Runs On
            Column({ space: 8 }) {
              Text(herL('Runs On'))
                .fontSize(13)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4 })

              Column() {
                ForEach(
                  this.enabledMachines(),
                  (m: HerMachineOptionDto, idx: number) => {
                    Column() {
                      if (idx > 0) {
                        Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 14 })
                      }
                      Row({ space: 10 }) {
                        EnvironmentBadgeView({
                          machineName: m.machineName,
                          online: m.online,
                          sizeVp: 20,
                          tiled: false,
                          showDot: true,
                          isDark: this.palette.isDark,
                        })
                        Text(m.machineName)
                          .fontSize(15)
                          .fontWeight(m.machineId === this.herState.machineId ? FontWeight.Bold : FontWeight.Regular)
                          .fontColor(this.palette.ink)
                          .layoutWeight(1)
                        if (m.machineId === this.herState.machineId) {
                          HermeshSymbol({
                            name: 'checkmark',
                            sizeVp: 16,
                            color: this.palette.brandAccent,
                          })
                        }
                      }
                      .width('100%')
                      .padding(14)
                      .alignItems(VerticalAlign.Center)
                      .onClick(() => {
                        const eng = AppStore.instance.getEngine();
                        if (eng !== null) {
                          triggerLightHaptic();
                          eng.her.selectMachine(m.machineId);
                        }
                      })
                    }
                  },
                  (m: HerMachineOptionDto) => `envm-${m.machineId}-${this.herState.machineId}-${m.online}`
                )

                Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 14 })

                Row({ space: 8 }) {
                  HermeshSymbol({
                    name: 'plus',
                    sizeVp: 15,
                    color: this.palette.accentText,
                  })
                  Text(L('Turn On Her on Another Machine…'))
                    .fontSize(14.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.accentText)
                }
                .width('100%')
                .padding(14)
                .alignItems(VerticalAlign.Center)
                .onClick(() => {
                  this.addMachineOpen = true;
                })
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)

            // Storage & Manage Configuration
            Column() {
              Row({ space: 8 }) {
                Text(L('Storage'))
                  .fontSize(15)
                  .fontColor(this.palette.ink)
                Blank()
                if (this.totalStorageBytes >= 0) {
                  Text(formatBytesHuman(this.totalStorageBytes))
                    .fontSize(14)
                    .fontColor(this.palette.inkSecondary)
                }
                HermeshSymbol({
                  name: 'chevron.right',
                  sizeVp: 14,
                  color: this.palette.inkTertiary,
                })
              }
              .width('100%')
              .padding(16)
              .alignItems(VerticalAlign.Center)
              .onClick(() => {
                AppStore.instance.pushRoute(createRouteEntry('HerStorage'));
              })

              Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 16 })

              Row({ space: 8 }) {
                Text(L('Manage Configuration'))
                  .fontSize(15)
                  .fontColor(this.palette.ink)
                Blank()
                if (!this.isMachineOnline()) {
                  Text(L('Offline'))
                    .fontSize(12.5)
                    .fontColor(this.palette.inkTertiary)
                }
                HermeshSymbol({
                  name: 'chevron.right',
                  sizeVp: 14,
                  color: this.palette.inkTertiary,
                })
              }
              .width('100%')
              .padding(16)
              .alignItems(VerticalAlign.Center)
              .enabled(this.isMachineOnline())
              .opacity(this.isMachineOnline() ? 1.0 : 0.45)
              .onClick(() => {
                if (this.isMachineOnline()) {
                  AppStore.instance.pushRoute(createRouteEntry('HerConsole'));
                }
              })
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })

            // Turn Off Her (disabled when machine is offline)
            Button(herL('Turn Off Her on %@…', this.herState.machineName))
              .width('100%')
              .height(42)
              .fontSize(14.5)
              .enabled(!this.busy && this.isMachineOnline())
              .opacity(this.isMachineOnline() ? 1.0 : 0.45)
              .backgroundColor(this.palette.dangerSoft)
              .fontColor(this.palette.danger)
              .borderRadius(14)
              .onClick(() => {
                if (this.isMachineOnline()) {
                  this.turnOffOpen = true;
                }
              })
          }
          .width('100%')
          .padding(16)
        }
        .align(Alignment.Top)
        .layoutWeight(1)
        .width('100%')
      }
      .width('100%')
      .height('100%')

      // Add Another Machine Modal
      if (this.addMachineOpen) {
        Stack({ alignContent: Alignment.Bottom }) {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              this.addMachineOpen = false;
            })

          Column({ space: 12 }) {
            Row() {
              Text(L('Add an Environment'))
                .fontSize(17)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
              Blank()
              Text(L('Close'))
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
                .onClick(() => {
                  this.addMachineOpen = false;
                })
            }
            .width('100%')

            if (this.otherMachines().length === 0) {
              Text(L('Her runs on one of your Macs or Linux servers. Add one in Machines first.'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
                .padding(12)
            } else {
              ForEach(
                this.otherMachines(),
                (m: HerMachineOptionDto) => {
                  Row({ space: 10 }) {
                    Column({ space: 2 }) {
                      Text(m.machineName)
                        .fontSize(14.5)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.palette.ink)
                      if (m.unavailableReason.length > 0) {
                        Text(m.unavailableReason)
                          .fontSize(12)
                          .fontColor(this.palette.inkSecondary)
                      }
                    }
                    .layoutWeight(1)
                    .alignItems(HorizontalAlign.Start)

                    Button(L('Turn On Her'))
                      .height(34)
                      .fontSize(12.5)
                      .fontWeight(FontWeight.Medium)
                      .enabled(m.canEnable)
                      .backgroundColor(this.palette.brandAccent)
                      .fontColor('#FFFFFF')
                      .borderRadius(17)
                      .onClick(() => {
                        const eng = AppStore.instance.getEngine();
                        if (eng !== null) {
                          eng.her.enableHerOnMachine(m.machineId).then(() => {
                            this.addMachineOpen = false;
                          });
                        }
                      })
                  }
                  .width('100%')
                  .padding(12)
                  .backgroundColor(this.palette.surfaceElevated)
                  .borderRadius(14)
                },
                (m: HerMachineOptionDto) => `addm-${m.machineId}`
              )
            }
          }
          .width('100%')
          .constraintSize({ maxWidth: 540 })
          .padding(20)
          .backgroundColor(this.palette.surface)
          .borderRadius({ topLeft: 24, topRight: 24 })
        }
        .width('100%')
        .height('100%')
      }

      // 3-Button Turn Off Her Confirmation Modal (Keep Data vs Erase Data vs Cancel)
      if (this.turnOffOpen) {
        Stack() {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              this.turnOffOpen = false;
            })

          Column({ space: 12 }) {
            Text(herL('Turn off Her on “%@”?', this.herState.machineName))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)

            Text(
              herL(
                'Her stops there and can no longer use your computers. Kept, her data stays, and she carries on when you turn her on again. Erasing deletes her assistants, conversations, memory, routines, files, connectors and model logins on %@, and can’t be undone.',
                this.herState.machineName
              )
            )
              .fontSize(13)
              .lineHeight(18)
              .fontColor(this.palette.inkSecondary)

            Button(herL('Turn Off, Keep Her Data'))
              .width('100%')
              .height(40)
              .fontSize(14)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(12)
              .onClick(() => {
                this.turnOffHer(false);
              })

            Button(herL('Turn Off and Erase Her Data'))
              .width('100%')
              .height(40)
              .fontSize(14)
              .backgroundColor(this.palette.danger)
              .fontColor('#FFFFFF')
              .borderRadius(12)
              .onClick(() => {
                this.turnOffHer(true);
              })

            Button(L('Cancel'))
              .width('100%')
              .height(38)
              .fontSize(14)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(12)
              .onClick(() => {
                this.turnOffOpen = false;
              })
          }
          .width('88%')
          .constraintSize({ maxWidth: 400 })
          .padding(20)
          .backgroundColor(this.palette.surface)
          .borderRadius(20)
        }
        .width('100%')
        .height('100%')
      }
    }
    .width('100%')
    .height('100%')
  }
}

@Component
struct HerStoragePageView {
  @Prop palette: HermeshPalette = LIGHT_PALETTE;
  @State usage: HerStorageUsageDto | null = null;
  @State loading: boolean = true;
  @State errorText: string = '';

  aboutToAppear(): void {
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      this.loading = true;
      eng.her
        .loadStorageUsage()
        .then((u: HerStorageUsageDto) => {
          this.usage = u;
          this.errorText = '';
        })
        .catch((err: Object) => {
          this.errorText = err instanceof Error ? err.message : String(err);
        })
        .finally(() => {
          this.loading = false;
        });
    } else {
      this.loading = false;
    }
  }

  private nonZeroParts(): Array<HerStoragePartDto> {
    if (this.usage === null) return [];
    return this.usage.parts.filter((p: HerStoragePartDto) => p.bytes > 0);
  }

  build() {
    Column() {
      HerSubPageHeader({
        title: L('Storage'),
        palette: this.palette,
      })

      if (this.usage !== null) {
        this.renderStorageContent()
      } else if (this.loading) {
        Column() {
          MovingMarkView({ sizeVp: 26, isDark: this.palette.isDark })
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
      } else {
        Column({ space: 10 }) {
          HermeshSymbol({
            name: 'exclamationmark.triangle',
            sizeVp: 34,
            color: this.palette.inkTertiary,
          })
          Text(this.errorText.length > 0 ? this.errorText : L('Storage'))
            .fontSize(14)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)
        }
        .width('100%')
        .layoutWeight(1)
        .padding(24)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderStorageContent() {
    if (this.usage !== null) {
      Scroll() {
        Column({ space: 16 }) {
          // Proportional Multi-Segment Bar
          Row({ space: 2 }) {
            ForEach(
              this.nonZeroParts(),
              (part: HerStoragePartDto) => {
                Row()
                  .layoutWeight(Math.max(1, part.sharePercent))
                  .height(12)
                  .backgroundColor(storageCategoryMeta(part.kind).color)
              },
              (part: HerStoragePartDto) => `sb-${part.kind}`
            )
          }
          .width('100%')
          .height(12)
          .borderRadius(6)
          .clip(true)

          Text(herL('What It Holds · %@ in All', formatBytesHuman(this.usage.totalBytes)))
            .fontSize(13)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4 })

          Column() {
            ForEach(
              this.usage.parts,
              (part: HerStoragePartDto, idx: number) => {
                Column() {
                  if (idx > 0) {
                    Divider().color(this.palette.borderSubtle).strokeWidth(0.5).margin({ left: 14 })
                  }
                  Row({ space: 10 }) {
                    Row()
                      .width(10)
                      .height(10)
                      .borderRadius(3)
                      .backgroundColor(storageCategoryMeta(part.kind).color)
                    Column({ space: 2 }) {
                      Text(storageCategoryMeta(part.kind).title)
                        .fontSize(14.5)
                        .fontColor(this.palette.ink)
                      Text(storageCategoryMeta(part.kind).about)
                        .fontSize(12)
                        .fontColor(this.palette.inkSecondary)
                    }
                    .layoutWeight(1)
                    .alignItems(HorizontalAlign.Start)

                    Text(formatBytesHuman(part.bytes))
                      .fontSize(13.5)
                      .fontColor(this.palette.inkSecondary)
                  }
                  .width('100%')
                  .padding(14)
                }
              },
              (part: HerStoragePartDto) => `sp-${part.kind}`
            )
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })

          // Home Folder Location
          Column({ space: 8 }) {
            Text(herL('Location'))
              .fontSize(13)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4 })

            Row({ space: 10 }) {
              Column({ space: 2 }) {
                Text(this.usage.homePath)
                  .fontSize(13)
                  .fontFamily('monospace')
                  .fontColor(this.palette.ink)
                Text(this.usage.isCustomHome ? herL('Chosen with HER_HOME') : herL('The default location'))
                  .fontSize(12)
                  .fontColor(this.palette.inkSecondary)
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Button(herL('Copy Path'))
                .height(34)
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.accentText)
                .borderRadius(17)
                .onClick(() => {
                  const p: string = this.usage?.homePath ?? '';
                  copyTextToClipboard(p);
                  triggerLightHaptic();
                  AppStore.instance.showToast(herL('Path copied'));
                })
            }
            .width('100%')
            .padding(14)
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .padding(16)
      }
      .align(Alignment.Top)
      .layoutWeight(1)
      .width('100%')
    }
  }
}

@Component
struct HerConsolePageView {
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State consoleUrl: string = '';
  @State consoleOrigin: string = '';
  @State errorText: string = '';
  @State loading: boolean = true;

  private webCtrl: webview.WebviewController = new webview.WebviewController();
  private cleanedUp: boolean = false;

  aboutToAppear(): void {
    this.authenticateAndOpenConsole();
  }

  aboutToDisappear(): void {
    this.wipeWebData();
  }

  private wipeWebData(): void {
    if (this.cleanedUp) return;
    this.cleanedUp = true;
    try {
      this.webCtrl.removeCache(true);
    } catch {
      // Ignore if controller not attached
    }
    try {
      this.webCtrl.clearHistory();
    } catch {
      // Ignore if controller not attached
    }
    try {
      webview.WebStorage.deleteAllData();
    } catch {
      // Best-effort DOM storage wipe
    }
    try {
      webview.WebCookieManager.clearAllCookiesSync();
    } catch {
      // Best-effort cookie wipe
    }
  }

  private async authenticateAndOpenConsole(): Promise<void> {
    const ok = await AppStore.instance.confirmOwnerBiometric(
      L('Manage %@', this.herState.machineName)
    );
    if (!ok) {
      AppStore.instance.popRoute();
      return;
    }
    const client = getEngineClient();
    if (client === null) {
      this.loading = false;
      return;
    }
    try {
      const res = await client.getHerConsole(this.herState.machineId);
      const sep = res.url.includes('?') ? '&' : '?';
      const fullUrl = `${res.url}${sep}lang=${encodeURIComponent(currentBcp47Locale())}`;
      const originMatch = /^http:\/\/127\.0\.0\.1:\d+/.exec(res.url);
      this.consoleOrigin = originMatch !== null ? originMatch[0] : 'http://127.0.0.1';
      this.consoleUrl = fullUrl;
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.loading = false;
    }
  }

  build() {
    Column() {
      HerSubPageHeader({
        title: this.herState.machineName,
        palette: this.palette,
        onBack: () => {
          this.wipeWebData();
          AppStore.instance.popRoute();
        },
      })

      if (this.loading) {
        Column() {
          MovingMarkView({ sizeVp: 26, isDark: this.palette.isDark })
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
      } else if (this.errorText.length > 0 || this.consoleUrl.length === 0) {
        Column({ space: 10 }) {
          HermeshSymbol({
            name: 'exclamationmark.triangle',
            sizeVp: 36,
            color: this.palette.danger,
          })
          Text(herL('Can’t Open the Console'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.danger)
          if (this.errorText.length > 0) {
            Text(this.errorText)
              .fontSize(13)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)
          }
        }
        .width('100%')
        .layoutWeight(1)
        .padding(24)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
      } else if (AppStore.instance.isDemo) {
        Column({ space: 10 }) {
          Text(L('Manage Configuration'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Text(this.consoleUrl)
            .fontSize(12)
            .fontFamily('monospace')
            .fontColor(this.palette.inkSecondary)
        }
        .width('100%')
        .layoutWeight(1)
        .padding(24)
        .justifyContent(FlexAlign.Center)
      } else {
        Web({ src: this.consoleUrl, controller: this.webCtrl })
          .width('100%')
          .layoutWeight(1)
          .javaScriptAccess(true)
          .domStorageAccess(true)
          .fileAccess(false)
          .onLoadIntercept((event) => {
            if (!event) return false;
            const reqUrl = event.data.getRequestUrl();
            if (reqUrl.startsWith(this.consoleOrigin) || reqUrl.startsWith('about:')) {
              return false;
            }
            if (reqUrl.startsWith('https://')) {
              AppStore.instance.openExternalUrl(reqUrl);
            }
            return true;
          })
      }
    }
    .width('100%')
    .height('100%')
  }
}

// --- Exported 26-Route Dispatcher (`HerRouteDispatcherView`) ---

@Component
export struct HerRouteDispatcherView {
  @Prop route: AppRouteEntry = createRouteEntry('HerSettings');
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop herState: HerMainStateDto = emptySubHerState();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  build() {
    Column() {
      if (this.route.kind === 'Progress') {
        HerProgressPageView({
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'ProgressAgent') {
        HerProgressAgentPageView({
          agentId: this.route.id,
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'Routines') {
        HerRoutinesPageView({
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'Routine') {
        HerRoutineDetailPageView({
          routineId: this.route.id,
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'RoutineRun') {
        HerRoutineRunPageView({
          routineId: this.route.id,
          runId: this.route.extra.length > 0 ? this.route.extra : this.route.turnId,
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerFiles') {
        HerFilesPageView({
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerSettings') {
        HerSettingsPageView({
          world: this.world,
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerModel') {
        HerModelPageView({
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerModelChoice') {
        HerModelChoicePageView({
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerProvider') {
        HerProviderPageView({
          providerId: this.route.id.length > 0 ? this.route.id : this.route.providerId,
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerMemory') {
        HerMemoryPageView({
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerSkills') {
        HerSkillsPageView({
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerSkill') {
        HerSkillDetailPageView({
          skillDir: this.route.id.length > 0 ? this.route.id : this.route.path,
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerConnectors') {
        HerConnectorsPageView({
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerConnectorGroup') {
        HerConnectorGroupPageView({
          groupId: this.route.id,
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerConnector') {
        HerConnectorDetailPageView({
          connectorName: this.route.id,
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerConnectorTools') {
        HerConnectorToolsPageView({
          connectorName: this.route.id,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerChannels') {
        HerChannelsPageView({
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerChannelAdd') {
        HerChannelAddPageView({
          addKind: this.route.id,
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerChannelAccount') {
        HerChannelAccountPageView({
          accountId: this.route.id,
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerChannelPlace') {
        HerChannelPlacePageView({
          accountId: this.route.id,
          placeId: this.route.extra,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerSearch') {
        HerSearchPageView({
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerBrowser') {
        HerBrowserPageView({
          route: this.route,
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerEnvironment') {
        HerEnvironmentPageView({
          herState: this.herState,
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerStorage') {
        HerStoragePageView({
          palette: this.palette,
        })
      } else if (this.route.kind === 'HerConsole') {
        HerConsolePageView({
          herState: this.herState,
          palette: this.palette,
        })
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }
}
