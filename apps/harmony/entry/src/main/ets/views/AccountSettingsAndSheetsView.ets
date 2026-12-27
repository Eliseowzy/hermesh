// Account Settings Route Stack (Settings Root, Account & Multi-Profile Switcher, Sharing,
// Trusted Devices, Appearance, Notifications, Network Diagnostics & Log Export, Two-Step Erase)
// and Management Sheet Dispatcher (AddMachine, EnterCode, Scan, QR AddDevice, AddProject +
// Remote FolderBrowser, AddGroup, Grant Scope, Grant Renew, Wake Doorbell, ConnectAgent, McpOn).

import { pasteboard } from '@kit.BasicServicesKit';
import { image } from '@kit.ImageKit';
import { notificationManager } from '@kit.NotificationKit';
import { util } from '@kit.ArkTS';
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
  triggerLightHaptic,
  TrustedShieldGlyphView,
} from '../design/Theme';
import {
  ClientGrantDto,
  codingAgentTitle,
  createEmptyWorldSnapshot,
  defaultGrantScope,
  DeviceDto,
  EraseItemDto,
  formatDateTime,
  GrantScopeEditorDto,
  InviteForMeItemDto,
  isGrantScopeComplete,
  kitL,
  L,
  MachineDto,
  MachineFolderItemDto,
  MachineFolderListDto,
  MachineRepoDto,
  PairingDto,
  ProfileDto,
  ProjectDto,
  projectIdFromFolder,
  SessionShareEntryDto,
  SharedWithMeItemDto,
  SharingOverviewDto,
  SharingOverviewRequestItemDto,
  splitWakeWebhookPaste,
  StatusDto,
  WakeItemDto,
  WakeRingDto,
  WakeSaveResultDto,
  WorldSnapshotDto,
} from '../gen/hermesh_sdk';
import {
  AppRouteEntry,
  AppSheetEntry,
  AppStore,
  createRouteEntry,
  createSheetEntry,
  NotificationPrefsDto,
} from '../model/AppModel';

// ============================================================================
// Nominal Interfaces & Constants
// ============================================================================

interface SharedByMeEntry {
  shareId: string;
  ownerId: string;
  personName: string;
  role: string;
  online: boolean;
  sessionId: string;
  machineId: string;
  sessionTitle: string;
}

interface SharedByMePersonGroup {
  ownerId: string;
  personName: string;
  shares: Array<SharedByMeEntry>;
}

interface DiagnosticPresentation {
  symbol: string;
  statusSymbol: string;
  title: string;
  subtitle: string;
  badge: string;
  colorHex: string;
  softBgHex: string;
  iconColorHex: string;
  iconBgHex: string;
  errorText: string;
}

interface FolderBreadcrumb {
  label: string;
  targetPath: string;
  isCurrent: boolean;
}

interface GroupRepoCandidate {
  path: string;
  projectId: string;
  existing: boolean;
  branch: string;
  selected: boolean;
  defaultInNewSessions: boolean;
}

interface MachineProjectSection {
  machineId: string;
  machineName: string;
  platform: string;
  online: boolean;
  trusted: boolean;
  projects: Array<ProjectDto>;
}

interface PersonalAgentSpec {
  id: string;
  logoId: string;
  name: string;
  cliName: string;
  connector: boolean;
  onlyMode: string; // '' | 'cli' | 'mcp'
  badgeLetters: string;
  accentHex: string;
}

const INSTALL_UNIX_CMD: string =
  'curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh';
const INSTALL_WIN_SCRIPT_URL: string =
  'https://github.com/hermeshai/hermesh/releases/latest/download/install.ps1';
const DOWNLOAD_HOST_PATH: string = 'hermesh.io/download';
const PRIVACY_POLICY_URL: string = 'https://hermesh.io/privacy';
const OFFICIAL_MCP_CONNECTOR_URL: string = 'https://mcp.hermesh.io/mcp';

const KNOWN_CODING_AGENT_IDS: Array<string> = [
  'claude',
  'codex',
  'gemini',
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

const PERSONAL_AGENTS: Array<PersonalAgentSpec> = [
  {
    id: 'claude',
    logoId: 'claude',
    name: 'Claude',
    cliName: 'Claude Code',
    connector: true,
    onlyMode: '',
    badgeLetters: 'C',
    accentHex: '#D97757',
  },
  {
    id: 'chatgpt',
    logoId: 'chatgpt',
    name: 'ChatGPT',
    cliName: 'ChatGPT',
    connector: true,
    onlyMode: 'mcp',
    badgeLetters: 'G',
    accentHex: '#10A37F',
  },
  {
    id: 'grok',
    logoId: 'grokbot',
    name: 'Grok Bot',
    cliName: 'Grok Bot',
    connector: false,
    onlyMode: '',
    badgeLetters: 'X',
    accentHex: '#2563EB',
  },
  {
    id: 'muse',
    logoId: 'muse',
    name: 'Muse',
    cliName: 'Muse',
    connector: false,
    onlyMode: '',
    badgeLetters: 'M',
    accentHex: '#7C3AED',
  },
  {
    id: 'hermes',
    logoId: '',
    name: 'Hermes Agent',
    cliName: 'Hermes Agent',
    connector: false,
    onlyMode: 'cli',
    badgeLetters: 'H',
    accentHex: '#D97706',
  },
];

// ============================================================================
// Pure Formatting & Domain Helpers
// ============================================================================

function isFullHeightManagementSheet(kind: string): boolean {
  return kind === 'AddProject' || kind === 'AddGroup' || kind === 'Scope';
}

function extractUrlHost(rawUrl: string): string {
  const clean = rawUrl.trim();
  if (clean.length === 0) return '';
  const schemeIdx = clean.indexOf('://');
  const rest = schemeIdx >= 0 ? clean.slice(schemeIdx + 3) : clean;
  const slashIdx = rest.indexOf('/');
  const authority = slashIdx >= 0 ? rest.slice(0, slashIdx) : rest;
  const atIdx = authority.lastIndexOf('@');
  const hostPort = atIdx >= 0 ? authority.slice(atIdx + 1) : authority;
  if (hostPort.startsWith('[')) {
    const closeBracket = hostPort.indexOf(']');
    return closeBracket >= 0 ? hostPort.slice(1, closeBracket) : hostPort;
  }
  const colonIdx = hostPort.indexOf(':');
  return colonIdx >= 0 ? hostPort.slice(0, colonIdx) : hostPort;
}

function extractUrlHostWithPort(rawUrl: string): string {
  const clean = rawUrl.trim();
  if (clean.length === 0) return '';
  const schemeIdx = clean.indexOf('://');
  const rest = schemeIdx >= 0 ? clean.slice(schemeIdx + 3) : clean;
  const slashIdx = rest.indexOf('/');
  const authority = slashIdx >= 0 ? rest.slice(0, slashIdx) : rest;
  const atIdx = authority.lastIndexOf('@');
  return atIdx >= 0 ? authority.slice(atIdx + 1) : authority;
}

function extractUrlOrigin(rawUrl: string): string {
  const clean = rawUrl.trim();
  const schemeIdx = clean.indexOf('://');
  if (schemeIdx < 0) return '';
  const scheme = clean.slice(0, schemeIdx);
  const hostPort = extractUrlHostWithPort(clean);
  if (hostPort.length === 0) return '';
  return `${scheme}://${hostPort}`;
}

function mcpServerName(status: StatusDto): string {
  const raw = status.hosted ? status.consoleUrl : status.relayUrl;
  const hostPort = extractUrlHostWithPort(raw);
  return hostPort.length > 0 ? hostPort : raw;
}

function mcpConnectorAddress(status: StatusDto): string {
  return status.hosted ? OFFICIAL_MCP_CONNECTOR_URL : status.mcpUrl;
}

function buildCliConnectMessage(status: StatusDto, agentName: string): string {
  return L(
    'Please connect yourself to my computer (Hermesh):\n1. Install: curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh -s -- --cli\n2. Sign in: ~/.local/bin/hermesh auth login %@ --name "%@"\n3. Tell me the verification code shown on screen. Once I confirm it on my iPhone, you’re ready.\nThen use hermesh project list to see the projects you can use, hermesh session start --project <project> --prompt "…" to start working, and hermesh --help for every command.\nIf you can’t run commands, or can’t keep what you install for next time, tell me instead of connecting another way.',
    status.connectAddress,
    agentName
  );
}

function buildMcpConnectMessage(status: StatusDto, agentName: string): string {
  const origin = extractUrlOrigin(status.consoleUrl);
  if (status.hosted && origin.length > 0) {
    return L(
      'Connect to Hermesh over MCP: follow %@. Your name in Hermesh is “%@”.',
      `${origin}/connect/mcp`,
      agentName
    );
  }
  return L(
    'Connect to Hermesh over MCP: add the MCP server %@ and name the connector Hermesh. Your name in Hermesh is “%@”.',
    status.mcpUrl,
    agentName
  );
}

function tunnelPathLabel(path: string): string {
  if (path === 'quic_lan') return L('QUIC LAN');
  if (path === 'quic_ipv6') return L('QUIC IPv6');
  if (path === 'direct_lan') return L('Direct LAN');
  if (path === 'direct_ipv6') return L('Direct IPv6');
  if (path === 'local') return L('Local');
  if (path === 'relay') return L('Relay');
  return L('Unknown');
}

function networkSummaryText(world: WorldSnapshotDto, herMachineId: string): string {
  let activeMachine: MachineDto | null = null;
  if (herMachineId.length > 0) {
    for (let i = 0; i < world.machines.length; i++) {
      if (world.machines[i].machineId === herMachineId) {
        activeMachine = world.machines[i];
        break;
      }
    }
  }
  if (activeMachine === null) {
    for (let i = 0; i < world.machines.length; i++) {
      if (world.machines[i].online) {
        activeMachine = world.machines[i];
        break;
      }
    }
  }
  if (activeMachine !== null && activeMachine.online && activeMachine.tunnelPhase === 'ready') {
    const pLabel = tunnelPathLabel(activeMachine.tunnelPath);
    const rtt = Math.round(activeMachine.tunnelRttMs);
    return rtt > 0 ? `${pLabel} · ${rtt} ms` : pLabel;
  }
  if (world.status.relayConnected) {
    const rtt = Math.round(world.status.relayRttMs);
    return rtt > 0 ? `${rtt} ms` : L('Connected');
  }
  if (world.status.relayPhase === 'offline') {
    return L('Offline');
  }
  return L('Connecting…');
}

function pairingRequestTitle(p: PairingDto): string {
  if (p.kind === 'device') {
    return p.label.length > 0
      ? L('“%@” wants to become your trusted device', p.label)
      : L('Wants to become a trusted device');
  }
  if (p.kind === 'machine') {
    return p.label.length > 0
      ? L('A machine calling itself “%@” wants to join', p.label)
      : L('Approve Environment Pairing');
  }
  return p.label.length > 0
    ? L('“%@” wants to connect to your computer', p.label)
    : L('Agent Connection Request');
}

function wakeFailureReasonText(status: number, reason: string): string {
  if (status === 400) return L('It answered 400: is the routine paused?');
  if (status === 401 || status === 403) return L('It answered %lld: the key is wrong', status);
  if (status === 404 || status === 410) return L('It answered %lld: no such webhook, check the URL', status);
  if (status === 429) return L('It’s busy (429): try again in a while');
  if (status >= 500) return L('It failed (%lld): try again in a while', status);
  if (status === 0 && reason.length > 0) return L('Hermesh couldn’t reach the webhook');
  return reason;
}

function formatWakeRingLine(ring: WakeRingDto, doorbellName: string): string {
  let why = L('New messages');
  if (ring.isCheck) {
    why = L('A try');
  } else if (ring.asName.length > 0 && ring.asName !== doorbellName) {
    why = L('New messages for %@', ring.asName);
  }
  const outcome =
    ring.status >= 200 && ring.status < 300
      ? L('it took it')
      : wakeFailureReasonText(ring.status, 'unreachable');
  return `${why} · ${outcome}`;
}

function folderDisplayName(rawPath: string): string {
  const clean = rawPath.trim();
  if (clean === '~' || clean.length === 0) return L('Home');
  if (clean === '/' || clean === '\\') return clean;
  const trimmed = clean.replace(/[\\/]+$/, '');
  const parts = trimmed.split(/[\\/]/);
  for (let i = parts.length - 1; i >= 0; i--) {
    if (parts[i].length > 0) {
      return parts[i] === '~' ? L('Home') : parts[i];
    }
  }
  return clean;
}

function parentFolderPath(rawPath: string): string {
  const clean = rawPath.trim().replace(/[\\/]+$/, '');
  if (clean.length === 0 || clean === '~' || clean === '/') return '/';
  if (clean.startsWith('~/')) {
    const idx = clean.lastIndexOf('/');
    return idx <= 1 ? '~' : clean.slice(0, idx);
  }
  const slashIdx = Math.max(clean.lastIndexOf('/'), clean.lastIndexOf('\\'));
  if (slashIdx <= 0) return '/';
  return clean.slice(0, slashIdx);
}

function isUnchoosableFolderRoot(rawPath: string): boolean {
  const clean = rawPath.trim().replace(/[\\/]+$/, '');
  if (clean.length === 0 || clean === '/' || clean === '~') return true;
  if (clean.length === 2 && clean.charAt(1) === ':') return true;
  return false;
}

function buildFolderBreadcrumbs(shownPath: string): Array<FolderBreadcrumb> {
  const clean = shownPath.trim();
  const out: Array<FolderBreadcrumb> = [];
  if (clean === '~' || clean.startsWith('~/')) {
    out.push({ label: '/', targetPath: '/', isCurrent: false });
    const rel = clean === '~' ? '' : clean.slice(2);
    const segs = rel.length > 0 ? rel.split('/').filter((s: string) => s.length > 0) : [];
    out.push({ label: L('Home'), targetPath: '~', isCurrent: segs.length === 0 });
    let acc = '~';
    for (let i = 0; i < segs.length; i++) {
      acc = `${acc}/${segs[i]}`;
      out.push({
        label: segs[i],
        targetPath: acc,
        isCurrent: i === segs.length - 1,
      });
    }
    return out;
  }
  const isWinDrive = clean.length >= 2 && clean.charAt(1) === ':';
  if (isWinDrive) {
    const drive = clean.slice(0, 2);
    const rest = clean.slice(2).replace(/^[\\/]+/, '');
    const segs = rest.length > 0 ? rest.split(/[\\/]/).filter((s: string) => s.length > 0) : [];
    out.push({ label: drive, targetPath: `${drive}\\`, isCurrent: segs.length === 0 });
    let acc = drive;
    for (let i = 0; i < segs.length; i++) {
      acc = `${acc}\\${segs[i]}`;
      out.push({
        label: segs[i],
        targetPath: acc,
        isCurrent: i === segs.length - 1,
      });
    }
    return out;
  }
  const segs = clean.split('/').filter((s: string) => s.length > 0);
  out.push({ label: '/', targetPath: '/', isCurrent: segs.length === 0 });
  let acc = '';
  for (let i = 0; i < segs.length; i++) {
    acc = `${acc}/${segs[i]}`;
    out.push({
      label: segs[i],
      targetPath: acc,
      isCurrent: i === segs.length - 1,
    });
  }
  return out;
}

function shareRoleLabel(role: string): string {
  const norm = role.trim().toLowerCase();
  if (norm === 'collaborator_direct') return L('Collaborator · Sends Directly');
  if (norm === 'collaborator') return L('Collaborator · I Confirm');
  return L('Observer');
}

async function readClipboardPlainText(): Promise<string> {
  try {
    const sysBoard = pasteboard.getSystemPasteboard();
    const has = await sysBoard.hasData();
    if (!has) return '';
    const data = await sysBoard.getData();
    return data.getPrimaryText() ?? '';
  } catch {
    return '';
  }
}

function accountHostedInitial(status: StatusDto): string {
  const raw: string = status.account.trim();
  if (raw.length > 0) {
    return raw.slice(0, 1).toUpperCase();
  }
  return '';
}

function formatPlatformLabel(platform: string): string {
  if (platform.length === 0) return '';
  const parts: Array<string> = platform.split('/');
  const osRaw: string = parts[0];
  let osName: string = osRaw;
  if (osRaw === 'darwin') osName = 'macOS';
  else if (osRaw === 'linux') osName = 'Linux';
  else if (osRaw === 'windows') osName = 'Windows';
  const out: Array<string> = [];
  if (osName.length > 0) out.push(osName);
  for (let i = 1; i < parts.length; i++) {
    if (parts[i].length > 0) {
      out.push(parts[i]);
    }
  }
  return out.join(' · ');
}

function checkOsNotificationsEnabledSync(): boolean {
  try {
    return notificationManager.isNotificationEnabledSync();
  } catch {
    return false;
  }
}

@Component
struct AccountAvatarView {
  @Prop status: StatusDto = createEmptyWorldSnapshot().status;
  @Prop sizeVp: number = 54;
  @Prop fontSizeFp: number = 22;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State avatarFailed: boolean = false;

  private hasHttpsPhoto(): boolean {
    return (
      this.status.hosted &&
      this.status.accountAvatarUrl.trim().toLowerCase().startsWith('https://') &&
      !this.avatarFailed
    );
  }

  private isHostedWithIdentity(): boolean {
    return this.status.hosted && (accountHostedInitial(this.status).length > 0 || this.hasHttpsPhoto());
  }

  build() {
    if (this.isHostedWithIdentity()) {
      Stack({ alignContent: Alignment.Center }) {
        Column() {
          if (accountHostedInitial(this.status).length > 0) {
            Text(accountHostedInitial(this.status))
              .fontSize(this.fontSizeFp)
              .fontWeight(FontWeight.Medium)
              .fontColor('#FFFFFF')
          } else {
            HermeshSymbol({
              name: 'person.fill',
              sizeVp: Math.round(this.sizeVp * 0.44),
              color: '#FFFFFF',
            })
          }
        }
        .width(this.sizeVp)
        .height(this.sizeVp)
        .borderRadius(this.sizeVp / 2)
        .linearGradient({
          angle: 135,
          colors: [
            ['#0891B2', 0.0],
            ['#2E6BF0', 0.5],
            ['#6E3DF0', 1.0],
          ],
        })
        .justifyContent(FlexAlign.Center)

        if (this.hasHttpsPhoto()) {
          Image(this.status.accountAvatarUrl.trim())
            .width(this.sizeVp)
            .height(this.sizeVp)
            .borderRadius(this.sizeVp / 2)
            .objectFit(ImageFit.Cover)
            .onError(() => {
              this.avatarFailed = true;
            })
        }
      }
      .width(this.sizeVp)
      .height(this.sizeVp)
    } else {
      Stack({ alignContent: Alignment.Center }) {
        HermeshMarkView({
          sizeVp: Math.round(this.sizeVp * 0.62),
          isDark: this.palette.isDark,
        })
      }
      .width(this.sizeVp)
      .height(this.sizeVp)
      .borderRadius(Math.round(this.sizeVp * 0.26))
      .backgroundColor(this.palette.surfaceElevated)
      .border({ width: 0.5, color: this.palette.border })
    }
  }
}

// ============================================================================
// 1. EXPORTED: AccountSettingsRouteView (All 8 Account/Settings Routes)
// ============================================================================

@Component
export struct AccountSettingsRouteView {
  @Prop routeKind: string = '';
  @Prop route: AppRouteEntry = createRouteEntry('AccountSettingsRoot');
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop isDemo: boolean = false;
  @Prop darkMode: boolean = false;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  private effectiveKind(): string {
    if (this.routeKind.length > 0) return this.routeKind;
    if (this.route.kind.length > 0) return this.route.kind;
    return 'AccountSettingsRoot';
  }

  build() {
    Column() {
      if (this.effectiveKind() === 'Account') {
        AccountDetailRoutePane({
          world: this.world,
          isDemo: this.isDemo,
          palette: this.palette,
        })
      } else if (this.effectiveKind() === 'Sharing') {
        SharingSettingsRoutePane({
          world: this.world,
          palette: this.palette,
        })
      } else if (this.effectiveKind() === 'Devices') {
        TrustedDevicesRoutePane({
          world: this.world,
          palette: this.palette,
        })
      } else if (this.effectiveKind() === 'Appearance') {
        AppearanceRoutePane({
          darkMode: this.darkMode,
          palette: this.palette,
        })
      } else if (this.effectiveKind() === 'Notifications') {
        NotificationsRoutePane({
          palette: this.palette,
        })
      } else if (this.effectiveKind() === 'NetworkDiagnostics') {
        NetworkDiagnosticsRoutePane({
          world: this.world,
          palette: this.palette,
        })
      } else if (this.effectiveKind() === 'Erase') {
        TwoStepEraseRoutePane({
          world: this.world,
          palette: this.palette,
        })
      } else {
        AccountSettingsRootPane({
          world: this.world,
          isDemo: this.isDemo,
          darkMode: this.darkMode,
          palette: this.palette,
        })
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.palette.bg)
  }
}

// ----------------------------------------------------------------------------
// Route 1.1: AccountSettingsRoot
// ----------------------------------------------------------------------------

@Component
struct AccountSettingsRootPane {
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop isDemo: boolean = false;
  @Prop darkMode: boolean = false;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State osNotificationsEnabled: boolean = checkOsNotificationsEnabledSync();

  private unsubscribeStore: (() => void) | null = null;
  private lastBgEpoch: number = -1;

  aboutToAppear(): void {
    this.lastBgEpoch = AppStore.instance.backgroundEpoch;
    this.refreshOsNotificationStatus();
    this.unsubscribeStore = AppStore.instance.subscribe(() => {
      if (AppStore.instance.backgroundEpoch !== this.lastBgEpoch) {
        this.lastBgEpoch = AppStore.instance.backgroundEpoch;
        this.refreshOsNotificationStatus();
      }
    });
  }

  aboutToDisappear(): void {
    if (this.unsubscribeStore !== null) {
      this.unsubscribeStore();
      this.unsubscribeStore = null;
    }
  }

  private refreshOsNotificationStatus(): void {
    this.osNotificationsEnabled = checkOsNotificationsEnabledSync();
    try {
      notificationManager
        .isNotificationEnabled()
        .then((enabled: boolean) => {
          this.osNotificationsEnabled = enabled;
        })
        .catch(() => {});
    } catch {
      // Best-effort check on emulator
    }
  }

  private activeGrantsCount(): number {
    let n = 0;
    for (let i = 0; i < this.world.clients.length; i++) {
      if (!this.world.clients[i].revoked) {
        n += 1;
      }
    }
    return n;
  }

  private sharingTotalCount(): number {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return 0;
    const ov = eng.getSharingOverview();
    return ov.sharesCount + ov.sharedWithMe.length;
  }

  private notificationsSummaryValue(): string {
    if (!this.osNotificationsEnabled) {
      return L('Off');
    }
    const p = AppStore.instance.getNotificationPrefs();
    const anyOn = p.herReplies || p.results || p.sessionsStarted || p.herRequests || p.questions;
    return anyOn ? L('On') : L('Off');
  }

  private appearanceSummaryValue(): string {
    const mode = AppStore.instance.effectiveAppearanceMode();
    if (mode === 'light') return L('Light');
    if (mode === 'dark') return L('Dark');
    return L('System');
  }

  private activeHerMachine(): MachineDto | null {
    const remembered = AppStore.instance.herState.machineId;
    if (remembered.length > 0) {
      for (let i = 0; i < this.world.machines.length; i++) {
        const m = this.world.machines[i];
        if (m.machineId === remembered && m.herEnabled) {
          return m;
        }
      }
    }
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].herEnabled) {
        return this.world.machines[i];
      }
    }
    return null;
  }

  private herRowValue(): string {
    const m = this.activeHerMachine();
    if (m !== null) {
      return m.name.length > 0 ? m.name : m.machineId;
    }
    return L('Not on');
  }

  private isTrustedDeviceMachine(machineId: string): boolean {
    if (machineId.length === 0) return false;
    for (let i = 0; i < this.world.devices.length; i++) {
      if (this.world.devices[i].machineId === machineId) {
        return true;
      }
    }
    return false;
  }

  private accountTitleText(): string {
    if (this.world.status.hosted && this.world.status.account.length > 0) {
      return this.world.status.account;
    }
    return this.world.status.hosted ? L('Hermesh service') : L('Your own server');
  }

  private accountSubtitleText(): string {
    const svc = this.world.status.hosted ? L('Hermesh service') : L('Your own server');
    const conn = this.world.status.relayConnected ? L('Connected') : L('Not connected');
    return `${svc} · ${conn}`;
  }

  private navRowSummaryValue(rowKey: string): string {
    if (rowKey === 'notifications') return this.notificationsSummaryValue();
    if (rowKey === 'appearance') return this.appearanceSummaryValue();
    if (rowKey === 'her') return this.herRowValue();
    if (rowKey === 'devices') return `${this.world.devices.length}`;
    if (rowKey === 'grants') return `${this.activeGrantsCount()}`;
    if (rowKey === 'sharing') return `${this.sharingTotalCount()}`;
    if (rowKey === 'diagnostics') return networkSummaryText(this.world, AppStore.instance.herState.machineId);
    return '';
  }

  private openHerFromSettings(): void {
    const m = this.activeHerMachine();
    if (m !== null) {
      AppStore.instance.getEngine()?.her.selectMachine(m.machineId);
      AppStore.instance.pushRoute(createRouteEntry('HerSettings', m.machineId, m.machineId));
    } else {
      AppStore.instance.closeAccountSettings();
      AppStore.instance.openRoot('Her');
    }
  }

  build() {
    Column() {
      // Top Sheet Drag Grabber Pill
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

      // Top Navigation Bar
      Row() {
        Row().width(30).height(30)

        Text(L('Settings'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
          .layoutWeight(1)

        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'xmark',
            sizeVp: 14,
            color: this.palette.inkSecondary,
            strokeWidth: 2.1,
          })
        }
        .width(30)
        .height(30)
        .borderRadius(15)
        .backgroundColor(this.palette.surfaceElevated)
        .onClick(() => {
          triggerLightHaptic();
          if (AppStore.instance.accountSheetOpen) {
            AppStore.instance.closeAccountSettings();
          } else {
            AppStore.instance.popRoute();
          }
        })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 8, bottom: 10 })
      .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })

      Scroll() {
        Column({ space: 20 }) {
          // 1. Account Summary Card
          Row({ space: 14 }) {
            AccountAvatarView({
              status: this.world.status,
              sizeVp: 56,
              fontSizeFp: 22,
              palette: this.palette,
            })

            Column({ space: 4 }) {
              Text(this.accountTitleText())
                .fontSize(17)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })

              Row({ space: 6 }) {
                Row()
                  .width(7)
                  .height(7)
                  .borderRadius(3.5)
                  .backgroundColor(this.world.status.relayConnected ? this.palette.success : this.palette.inkTertiary)
                Text(this.accountSubtitleText())
                  .fontSize(13)
                  .fontColor(this.palette.inkSecondary)
                  .maxLines(1)
              }
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)

            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 15,
              color: this.palette.inkTertiary,
              strokeWidth: 2.0,
            })
          }
          .width('100%')
          .padding(14)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.pushRoute(createRouteEntry('Account'));
          })

          // 2. This Device Section
          Column({ space: 6 }) {
            Text(L('This phone'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 12 })

            Column() {
              if (!this.isDemo) {
                this.renderNavRow(
                  'bell',
                  L('Notifications'),
                  'notifications',
                  true,
                  () => {
                    AppStore.instance.pushRoute(createRouteEntry('Notifications'));
                  }
                )
              }
              this.renderNavRow(
                'circle.lefthalf.filled',
                L('Appearance'),
                'appearance',
                false,
                () => {
                  AppStore.instance.pushRoute(createRouteEntry('Appearance'));
                }
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          // 3. Workspace Section (Her, Devices, Grants/Access, Sharing)
          Column() {
            this.renderNavRow(
              '__her_cat__',
              'Her',
              'her',
              true,
              () => {
                this.openHerFromSettings();
              }
            )
            this.renderNavRow(
              'laptopcomputer',
              L('Devices'),
              'devices',
              true,
              () => {
                AppStore.instance.pushRoute(createRouteEntry('Devices'));
              }
            )
            this.renderNavRow(
              'key',
              L('Access'),
              'grants',
              this.world.sharingAvailable,
              () => {
                AppStore.instance.pushRoute(createRouteEntry('Grants'));
              }
            )
            if (this.world.sharingAvailable) {
              this.renderNavRow(
                'person.2',
                L('Sharing'),
                'sharing',
                false,
                () => {
                  AppStore.instance.pushRoute(createRouteEntry('Sharing'));
                }
              )
            }
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })

          // 4. Environments Section
          Column({ space: 6 }) {
            Text(L('Environments'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 12 })

            Column() {
              ForEach(
                this.world.machines,
                (m: MachineDto) => {
                  this.renderEnvironmentRow(m)
                },
                (m: MachineDto) =>
                  `acc-env-${m.machineId}-${m.name}-${m.platform}-${m.online}-${m.paused}-${m.runningSessions}-${m.lastSeenSec}-${m.unreachableError}-${this.isTrustedDeviceMachine(m.machineId)}`
              )

              Row({ space: 10 }) {
                Text(L('Add Environment…'))
                  .fontSize(15)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.brandAccent)
                Blank()
                HermeshSymbol({
                  name: 'plus',
                  sizeVp: 16,
                  color: this.palette.brandAccent,
                  strokeWidth: 2.0,
                })
              }
              .width('100%')
              .padding({ left: 16, right: 16, top: 14, bottom: 14 })
              .onClick(() => {
                triggerLightHaptic();
                AppStore.instance.openSheet(createSheetEntry('AddMachine'));
              })
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          // 5. About Section
          Column({ space: 6 }) {
            Text(L('About'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 12 })

            Column() {
              Row() {
                Text(L('Version'))
                  .fontSize(15)
                  .fontColor(this.palette.ink)
                Blank()
                Text(this.world.status.version.length > 0 ? this.world.status.version : '—')
                  .fontSize(14)
                  .fontFeature('"tnum" 1')
                  .fontColor(this.palette.inkSecondary)
              }
              .width('100%')
              .padding({ left: 16, right: 16, top: 14, bottom: 14 })

              Row() {
                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
              }
              .width('100%')
              .padding({ left: 16 })

              this.renderNavRow(
                '',
                L('Network Diagnostics'),
                'diagnostics',
                true,
                () => {
                  AppStore.instance.pushRoute(createRouteEntry('NetworkDiagnostics'));
                }
              )

              Row() {
                Text(L('Privacy Policy'))
                  .fontSize(15)
                  .fontColor(this.palette.ink)
                Blank()
                HermeshSymbol({
                  name: 'arrow.up.right',
                  sizeVp: 14,
                  color: this.palette.inkTertiary,
                  strokeWidth: 1.9,
                })
              }
              .width('100%')
              .padding({ left: 16, right: 16, top: 14, bottom: 14 })
              .onClick(() => {
                triggerLightHaptic();
                AppStore.instance.openExternalUrl(PRIVACY_POLICY_URL);
              })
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
        .padding({ left: 16, right: 16, top: 16, bottom: 28 })
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.Top)
    }
    .width('100%')
    .height('100%')
  }

  private environmentSubtitleText(m: MachineDto): string {
    if (m.online) {
      return formatPlatformLabel(m.platform);
    }
    const whenText: string = m.lastSeenSec > 0 ? formatDateTime(m.lastSeenSec) : L('a long time ago');
    return L('Last online %@', whenText);
  }

  @Builder
  renderNavRow(iconKey: string, title: string, rowKey: string, showDivider: boolean, onTap: () => void) {
    Column() {
      Row({ space: 12 }) {
        if (iconKey === '__her_cat__') {
          Row() {
            HerSmallCatView({ sizeVp: 19, strokeHex: this.palette.ink })
          }
          .width(22)
          .height(22)
          .justifyContent(FlexAlign.Center)
        } else if (iconKey.length > 0) {
          Row() {
            HermeshSymbol({
              name: iconKey,
              sizeVp: 18,
              color: this.palette.ink,
            })
          }
          .width(22)
          .height(22)
          .justifyContent(FlexAlign.Center)
        }

        Text(title)
          .fontSize(15)
          .fontColor(this.palette.ink)
          .layoutWeight(1)

        if (this.navRowSummaryValue(rowKey).length > 0) {
          Text(this.navRowSummaryValue(rowKey))
            .fontSize(14)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .constraintSize({ maxWidth: 190 })
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }

        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 15,
          color: this.palette.inkTertiary,
          strokeWidth: 2.0,
        })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 14, bottom: 14 })
      .onClick(() => {
        triggerLightHaptic();
        onTap();
      })

      if (showDivider) {
        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: iconKey.length > 0 ? 50 : 16 })
      }
    }
    .width('100%')
  }

  @Builder
  renderEnvironmentRow(m: MachineDto) {
    Column() {
      Row({ space: 12 }) {
        EnvironmentBadgeView({
          platform: m.platform,
          machineName: m.name,
          online: m.online && !m.paused,
          sizeVp: 36,
          tiled: true,
          showDot: true,
          isDark: this.palette.isDark,
        })

        Column({ space: 2 }) {
          Row({ space: 5 }) {
            Text(m.name.length > 0 ? m.name : m.machineId)
              .fontSize(15)
              .fontWeight(FontWeight.Medium)
              .fontColor(m.online ? this.palette.ink : this.palette.inkSecondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            if (this.isTrustedDeviceMachine(m.machineId)) {
              TrustedShieldGlyphView({
                sizeVp: 15,
                color: this.palette.success,
                checkColor: '#FFFFFF',
              })
            }
          }
          Text(this.environmentSubtitleText(m))
            .fontSize(12.5)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        if (m.online && !m.paused && m.runningSessions > 0) {
          Text(L('%lld running', m.runningSessions))
            .fontSize(12.5)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
        }

        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 15,
          color: this.palette.inkTertiary,
          strokeWidth: 2.0,
        })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 11, bottom: 11 })
      .onClick(() => {
        triggerLightHaptic();
        AppStore.instance.pushRoute(createRouteEntry('Machine', m.machineId, m.machineId));
      })

      Row() {
        Row()
          .width('100%')
          .height(0.5)
          .backgroundColor(this.palette.separator)
      }
      .width('100%')
      .padding({ left: 64 })
    }
    .width('100%')
  }
}

// ----------------------------------------------------------------------------
// Route 1.2: Account (Service Card, Web Console, Self-Hosted Addresses,
//            Multi-Profile Switcher, Sign Out / Leave, Erase Everything)
// ----------------------------------------------------------------------------

@Component
struct AccountDetailRoutePane {
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop isDemo: boolean = false;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State profiles: Array<ProfileDto> = [];
  @State loadingProfiles: boolean = false;
  @State busyProfileId: string = '';
  @State confirmWebConsoleOpen: boolean = false;
  @State confirmSignOutOpen: boolean = false;
  @State signingOutBusy: boolean = false;

  aboutToAppear(): void {
    this.reloadProfiles();
  }

  private async reloadProfiles(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    this.loadingProfiles = true;
    try {
      this.profiles = await eng.listProfiles();
    } catch {
      this.profiles = [];
    } finally {
      this.loadingProfiles = false;
    }
  }

  private async handleSwitchProfile(p: ProfileDto): Promise<void> {
    if (p.current || this.busyProfileId.length > 0) return;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    this.busyProfileId = p.id;
    triggerLightHaptic();
    try {
      const nextStatus = await eng.switchProfile(p.id);
      const label = p.account.length > 0 ? p.account : extractUrlHost(p.relayUrl);
      if (label.length > 0) {
        AppStore.instance.showToast(L('Switched to %@', label));
      }
      if (!nextStatus.initialized || nextStatus.signedOut) {
        AppStore.instance.closeAccountSettings();
      } else {
        await this.reloadProfiles();
      }
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.busyProfileId = '';
    }
  }

  private async handleAddProfile(): Promise<void> {
    if (this.busyProfileId.length > 0) return;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    this.busyProfileId = '__add__';
    triggerLightHaptic();
    try {
      const newId = await eng.addProfile();
      if (newId.length > 0) {
        await eng.switchProfile(newId);
      }
      AppStore.instance.closeAccountSettings();
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.busyProfileId = '';
    }
  }

  private async executeSignOutOrLeave(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.signingOutBusy) return;
    this.signingOutBusy = true;
    triggerLightHaptic();
    try {
      if (this.world.status.removed) {
        await eng.leaveAccount();
      } else {
        await eng.signOutAccount();
      }
      this.confirmSignOutOpen = false;
      AppStore.instance.routeStack = [];
      AppStore.instance.selectedSessionId = '';
      AppStore.instance.rootSessionId = '';
      AppStore.instance.rootMachineId = '';
      AppStore.instance.closeAccountSettings();
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.signingOutBusy = false;
    }
  }

  private serviceHeadline(): string {
    if (this.world.status.hosted && this.world.status.account.length > 0) {
      return this.world.status.account;
    }
    return this.world.status.hosted ? L('Hermesh service') : L('Your own server');
  }

  private serviceSubline(): string {
    if (this.world.status.hosted && this.world.status.account.length > 0) {
      return L('Hermesh service');
    }
    const host = extractUrlHostWithPort(this.world.status.relayUrl);
    return host.length > 0 ? host : this.world.status.relayUrl;
  }

  private profileDisplayTitle(p: ProfileDto): string {
    if (p.account.length > 0) return p.account;
    const host = extractUrlHostWithPort(p.relayUrl);
    if (host.length > 0) return host;
    return p.ownerId.length > 0 ? p.ownerId.slice(0, 12) : p.id;
  }

  private profileDisplaySubtitle(p: ProfileDto): string {
    if (p.signedOut) {
      return L('Signed out · Sign in again with your Hermesh account');
    }
    const host = extractUrlHostWithPort(p.relayUrl);
    const shortOwner = p.ownerId.length > 10 ? `${p.ownerId.slice(0, 10)}…` : p.ownerId;
    if (host.length > 0 && shortOwner.length > 0) {
      return `${host} · ${shortOwner}`;
    }
    return host.length > 0 ? host : shortOwner;
  }

  build() {
    Stack() {
      Column() {
        if (AppStore.instance.accountSheetOpen) {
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
        }

        this.renderSubHeader(L('Account'))

        Scroll() {
          Column({ space: 20 }) {
            // 1. Service & Account Hero Card
            Column({ space: 8 }) {
              AccountAvatarView({
                status: this.world.status,
                sizeVp: 72,
                fontSizeFp: 28,
                palette: this.palette,
              })

              Text(this.serviceHeadline())
                .fontSize(20)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })

              Text(this.serviceSubline())
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
                .maxLines(1)

              Row({ space: 6 }) {
                Row()
                  .width(7)
                  .height(7)
                  .borderRadius(3.5)
                  .backgroundColor(this.world.status.relayConnected ? this.palette.success : this.palette.inkTertiary)
                Text(this.world.status.relayConnected ? L('Connected') : L('Not connected'))
                  .fontSize(12.5)
                  .fontColor(this.palette.inkSecondary)
              }
            }
            .width('100%')
            .padding({ top: 12, bottom: 8, left: 16, right: 16 })
            .alignItems(HorizontalAlign.Center)

            // 2. Web Console & Self-Hosted Addresses
            if (this.world.status.consoleUrl.length > 0 || !this.world.status.hosted) {
              Column({ space: 6 }) {
                Column() {
                  if (this.world.status.consoleUrl.length > 0) {
                    Row() {
                      Text(L('Web Console'))
                        .fontSize(15)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.palette.brandAccent)
                      Blank()
                      HermeshSymbol({
                        name: 'arrow.up.right',
                        sizeVp: 14,
                        color: this.palette.inkTertiary,
                        strokeWidth: 1.9,
                      })
                    }
                    .width('100%')
                    .padding({ left: 16, right: 16, top: 14, bottom: 14 })
                    .onClick(() => {
                      triggerLightHaptic();
                      if (AppStore.instance.getBoolPref('consoleOpened', false)) {
                        AppStore.instance.openExternalUrl(this.world.status.consoleUrl);
                      } else {
                        this.confirmWebConsoleOpen = true;
                      }
                    })

                    if (
                      !this.world.status.hosted &&
                      (this.world.status.connectAddress.length > 0 || this.world.status.mcpUrl.length > 0)
                    ) {
                      Row() {
                        Row()
                          .width('100%')
                          .height(0.5)
                          .backgroundColor(this.palette.separator)
                      }
                      .width('100%')
                      .padding({ left: 16 })
                    }
                  }

                  if (!this.world.status.hosted && this.world.status.connectAddress.length > 0) {
                    this.renderCopyAddressRow(
                      L('Connection address'),
                      this.world.status.connectAddress,
                      this.world.status.mcpUrl.length > 0
                    )
                  }

                  if (!this.world.status.hosted && this.world.status.mcpUrl.length > 0) {
                    this.renderCopyAddressRow(
                      L('MCP address'),
                      this.world.status.mcpUrl,
                      false
                    )
                  }
                }
                .width('100%')
                .backgroundColor(this.palette.surface)
                .borderRadius(18)
                .border({ width: 0.5, color: this.palette.border })

                if (this.world.status.consoleUrl.length > 0) {
                  Text(L('View environments and access in any browser, or revoke access in an emergency.'))
                    .fontSize(12)
                    .fontColor(this.palette.inkTertiary)
                    .padding({ left: 12, right: 12 })
                }
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
            }

            // 3. Multi-Profile List & Switcher
            if (!this.isDemo) {
              Column({ space: 6 }) {
                Text(L('Switch Hermesh Account'))
                  .fontSize(12.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.inkSecondary)
                  .padding({ left: 12 })

                Column() {
                  ForEach(
                    this.profiles,
                    (p: ProfileDto) => {
                      this.renderProfileRow(p)
                    },
                    (p: ProfileDto) => `prof-${p.id}-${p.current}-${p.signedOut}-${this.busyProfileId === p.id}`
                  )

                  Row({ space: 10 }) {
                    Text(L('Use Another Account'))
                      .fontSize(15)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.brandAccent)
                      .layoutWeight(1)
                    if (this.busyProfileId === '__add__') {
                      MovingMarkView({
                        sizeVp: 18,
                        motion: 'pulse',
                        isDark: this.palette.isDark,
                      })
                    } else {
                      HermeshSymbol({
                        name: 'plus',
                        sizeVp: 16,
                        color: this.palette.brandAccent,
                        strokeWidth: 2.0,
                      })
                    }
                  }
                  .width('100%')
                  .padding({ left: 16, right: 16, top: 14, bottom: 14 })
                  .onClick(() => {
                    this.handleAddProfile();
                  })
                }
                .width('100%')
                .backgroundColor(this.palette.surface)
                .borderRadius(18)
                .border({ width: 0.5, color: this.palette.border })

                Text(L('Switch account, or use your own server'))
                  .fontSize(12)
                  .fontColor(this.palette.inkTertiary)
                  .padding({ left: 12, right: 12 })
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
            }

            // 4. Actions (Sign Out / Leave / Erase Everything / Exit Demo)
            if (this.isDemo) {
              Button(L('Exit Demo'))
                .width('100%')
                .height(46)
                .fontSize(15)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.warningSoft)
                .fontColor(this.palette.warning)
                .borderRadius(23)
                .onClick(() => {
                  triggerLightHaptic();
                  AppStore.instance.exitDemoMode(false);
                })
            } else {
              Column({ space: 6 }) {
                Text(L('Actions'))
                  .fontSize(12.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.inkSecondary)
                  .padding({ left: 12 })

                Column() {
                  Row() {
                    Text(L('Sign Out…'))
                      .fontSize(15)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.danger)
                      .textAlign(TextAlign.Center)
                      .width('100%')
                  }
                  .width('100%')
                  .padding({ left: 16, right: 16, top: 14, bottom: 14 })
                  .onClick(() => {
                    triggerLightHaptic();
                    this.confirmSignOutOpen = true;
                  })

                  if (!this.world.status.removed) {
                    Row() {
                      Row()
                        .width('100%')
                        .height(0.5)
                        .backgroundColor(this.palette.separator)
                    }
                    .width('100%')

                    Row() {
                      Text(L('Erase Everything…'))
                        .fontSize(15)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.palette.danger)
                        .textAlign(TextAlign.Center)
                        .width('100%')
                    }
                    .width('100%')
                    .padding({ left: 16, right: 16, top: 14, bottom: 14 })
                    .onClick(() => {
                      triggerLightHaptic();
                      AppStore.instance.pushRoute(createRouteEntry('Erase'));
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
          }
          .width('100%')
          .padding({ left: 16, right: 16, top: 14, bottom: 28 })
        }
        .width('100%')
        .layoutWeight(1)
        .align(Alignment.Top)
      }
      .width('100%')
      .height('100%')

      // First-time Web Console Confirmation Modal
      if (this.confirmWebConsoleOpen) {
        this.renderConfirmOverlay(
          L('Open the web console?'),
          L(
            'Safari opens %@, the web console: your machines and grants in any browser, and revoking access in an emergency.',
            extractUrlHost(this.world.status.consoleUrl).length > 0
              ? extractUrlHost(this.world.status.consoleUrl)
              : this.world.status.consoleUrl
          ),
          L('Open'),
          false,
          () => {
            this.confirmWebConsoleOpen = false;
            AppStore.instance.setBoolPref('consoleOpened', true);
            AppStore.instance.openExternalUrl(this.world.status.consoleUrl);
          },
          () => {
            this.confirmWebConsoleOpen = false;
          }
        )
      }

      // Sign Out / Leave Confirmation Modal
      if (this.confirmSignOutOpen) {
        this.renderConfirmOverlay(
          L('Sign this iPhone out?'),
          this.world.status.removed
            ? L(
                'This iPhone is no longer in your Hermesh account. After signing out, you can set it up again or join your account again.'
              )
            : L(
                'Notifications and connections on this iPhone will stop until you sign in again. Your management key stays on this iPhone, so signing back in won’t need another device.'
              ),
          L('Sign Out'),
          true,
          () => {
            this.executeSignOutOrLeave();
          },
          () => {
            if (!this.signingOutBusy) {
              this.confirmSignOutOpen = false;
            }
          }
        )
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderSubHeader(title: string) {
    Row() {
      Stack({ alignContent: Alignment.Center }) {
        HermeshSymbol({
          name: 'chevron.left',
          sizeVp: 17,
          color: this.palette.ink,
          strokeWidth: 2.0,
        })
      }
      .width(36)
      .height(36)
      .borderRadius(18)
      .backgroundColor(this.palette.surfaceElevated)
      .onClick(() => {
        triggerLightHaptic();
        AppStore.instance.popRoute();
      })

      Text(title)
        .fontSize(17)
        .fontWeight(FontWeight.Bold)
        .fontColor(this.palette.ink)
        .textAlign(TextAlign.Center)
        .layoutWeight(1)

      Row().width(36).height(36)
    }
    .width('100%')
    .padding({ left: 16, right: 16, top: AppStore.instance.accountSheetOpen ? 6 : 12, bottom: 10 })
    .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })
  }

  @Builder
  renderCopyAddressRow(title: string, address: string, showDivider: boolean) {
    Column() {
      Row({ space: 10 }) {
        Column({ space: 3 }) {
          Text(title)
            .fontSize(14.5)
            .fontColor(this.palette.ink)
          Text(address)
            .fontFamily('monospace')
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        HermeshSymbol({
          name: 'doc.on.doc',
          sizeVp: 16,
          color: this.palette.inkTertiary,
        })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 12 })
      .onClick(() => {
        triggerLightHaptic();
        copyTextToClipboard(address);
        AppStore.instance.showToast(L('Copied'));
      })

      if (showDivider) {
        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: 16 })
      }
    }
    .width('100%')
  }

  @Builder
  renderProfileRow(p: ProfileDto) {
    Column() {
      Row({ space: 12 }) {
        Column({ space: 3 }) {
          Row({ space: 6 }) {
            Text(this.profileDisplayTitle(p))
              .fontSize(15)
              .fontWeight(p.current ? FontWeight.Medium : FontWeight.Medium)
              .fontColor(this.palette.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            if (p.current) {
              Text(L('Current'))
                .fontSize(10.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.brandAccent)
                .backgroundColor(this.palette.brandAccentSoft)
                .borderRadius(999)
                .padding({ left: 7, right: 7, top: 2, bottom: 2 })
            }
          }
          Text(this.profileDisplaySubtitle(p))
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        if (this.busyProfileId === p.id) {
          MovingMarkView({
            sizeVp: 18,
            motion: 'pulse',
            isDark: this.palette.isDark,
          })
        } else if (p.current) {
          HermeshSymbol({
            name: 'checkmark',
            sizeVp: 16,
            color: this.palette.brandAccent,
            strokeWidth: 2.2,
          })
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 12 })
      .onClick(() => {
        this.handleSwitchProfile(p);
      })

      Row() {
        Row()
          .width('100%')
          .height(0.5)
          .backgroundColor(this.palette.separator)
      }
      .width('100%')
      .padding({ left: 16 })
    }
    .width('100%')
  }

  @Builder
  renderConfirmOverlay(
    title: string,
    body: string,
    confirmLabel: string,
    destructive: boolean,
    onConfirm: () => void,
    onCancel: () => void
  ) {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          onCancel();
        })

      Column({ space: 14 }) {
        Text(title)
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
        Text(body)
          .fontSize(13.5)
          .lineHeight(19)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)
        Row({ space: 10 }) {
          Button(L('Cancel'))
            .layoutWeight(1)
            .height(42)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(21)
            .onClick(() => {
              onCancel();
            })
          Button(confirmLabel)
            .layoutWeight(1)
            .height(42)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(destructive ? this.palette.danger : this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(21)
            .onClick(() => {
              onConfirm();
            })
        }
        .width('100%')
      }
      .width('86%')
      .constraintSize({ maxWidth: 380 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(22)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
  }
}

// ----------------------------------------------------------------------------
// Route 1.3: Sharing (Inline Account Name Editor, Shared by Me, Shared with Me)
// ----------------------------------------------------------------------------

@Component
struct SharingSettingsRoutePane {
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State editingName: boolean = false;
  @State draftName: string = '';
  @State savingName: boolean = false;
  @State nameError: string = '';
  @State myShareGroups: Array<SharedByMePersonGroup> = [];
  @State loadingShares: boolean = false;
  @State revokingPersonName: string = '';
  @State revokingShareIds: Array<string> = [];
  @State leavingItem: SharedWithMeItemDto | null = null;
  @State busyAction: boolean = false;

  aboutToAppear(): void {
    this.loadMyShares();
  }

  private currentOverview(): SharingOverviewDto {
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      return eng.getSharingOverview();
    }
    return {
      available: this.world.sharingAvailable,
      byEmail: false,
      accountName: this.world.accountName,
      accountEmail: this.world.accountEmail,
      outdatedMachineIds: [],
      sharesCount: 0,
      requests: [],
      sharedWithMe: [],
      pendingAccepted: [],
      invitesForMe: [],
    };
  }

  private async loadMyShares(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    const ov = eng.getSharingOverview();
    if (ov.sharesCount <= 0) {
      this.myShareGroups = [];
      return;
    }
    this.loadingShares = true;
    const collected: Array<SharedByMeEntry> = [];
    const maxScan = Math.min(this.world.sessions.length, 30);
    for (let i = 0; i < maxScan; i++) {
      const s = this.world.sessions[i];
      if (s.isHer) continue;
      try {
        const detail = await eng.loadRichSessionDetail(s.machineId, s.sessionId);
        const list: Array<SessionShareEntryDto> = detail.shareInfo.shares;
        for (let j = 0; j < list.length; j++) {
          const sh = list[j];
          collected.push({
            shareId: sh.shareId,
            ownerId: sh.ownerId,
            personName: sh.name.length > 0 ? sh.name : sh.accountHint.length > 0 ? sh.accountHint : sh.ownerId.slice(0, 8),
            role: sh.role,
            online: sh.online,
            sessionId: s.sessionId,
            machineId: s.machineId,
            sessionTitle: s.title.length > 0 ? s.title : s.sessionId.slice(0, 12),
          });
        }
      } catch {
        // Best-effort scan across sessions
      }
    }
    const groupsMap: Record<string, SharedByMePersonGroup> = {};
    const groupOrder: Array<string> = [];
    for (let i = 0; i < collected.length; i++) {
      const entry = collected[i];
      const key = entry.ownerId.length > 0 ? entry.ownerId : entry.personName;
      if (groupsMap[key] === undefined) {
        groupsMap[key] = {
          ownerId: entry.ownerId,
          personName: entry.personName,
          shares: [entry],
        };
        groupOrder.push(key);
      } else {
        groupsMap[key].shares.push(entry);
      }
    }
    const nextGroups: Array<SharedByMePersonGroup> = [];
    for (let i = 0; i < groupOrder.length; i++) {
      nextGroups.push(groupsMap[groupOrder[i]]);
    }
    this.myShareGroups = nextGroups;
    this.loadingShares = false;
  }

  private async saveAccountName(): Promise<void> {
    const clean = this.draftName.trim();
    if (clean.length === 0 || this.savingName) return;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    this.savingName = true;
    this.nameError = '';
    triggerLightHaptic();
    try {
      await eng.setOwnerAccountName(clean);
      this.editingName = false;
    } catch (err) {
      this.nameError = err instanceof Error ? err.message : String(err);
    } finally {
      this.savingName = false;
    }
  }

  private async confirmRevokeShares(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busyAction || this.revokingShareIds.length === 0) return;
    const targetName = this.revokingPersonName;
    const ids = this.revokingShareIds.slice();
    this.busyAction = true;
    triggerLightHaptic();
    try {
      for (let i = 0; i < ids.length; i++) {
        await eng.revokeCollaboratorShare(ids[i]);
      }
      this.revokingShareIds = [];
      this.revokingPersonName = '';
      AppStore.instance.showToast(L('Stopped sharing with %@', targetName));
      await this.loadMyShares();
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.busyAction = false;
    }
  }

  private async confirmLeaveSharedSession(): Promise<void> {
    const item = this.leavingItem;
    const eng = AppStore.instance.getEngine();
    if (item === null || eng === null || this.busyAction) return;
    this.busyAction = true;
    triggerLightHaptic();
    try {
      await eng.leaveSharedSession(item.shareId);
      this.leavingItem = null;
      AppStore.instance.showToast(L('Removed the share'));
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.busyAction = false;
    }
  }

  private async handleShareJoinRequest(req: SharingOverviewRequestItemDto, approve: boolean): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busyAction) return;
    this.busyAction = true;
    triggerLightHaptic();
    try {
      await eng.decideShareRequest(req.offerId, approve);
      await this.loadMyShares();
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.busyAction = false;
    }
  }

  private displayAccountName(): string {
    const ov = this.currentOverview();
    return ov.accountName.length > 0 ? ov.accountName : L('Not set');
  }

  private promptStopSharingAll(grp: SharedByMePersonGroup): void {
    triggerLightHaptic();
    const allIds: Array<string> = [];
    for (let i = 0; i < grp.shares.length; i++) {
      allIds.push(grp.shares[i].shareId);
    }
    this.revokingPersonName = grp.personName;
    this.revokingShareIds = allIds;
  }

  private openAcceptShareInvite(link: string): void {
    triggerLightHaptic();
    const s: AppSheetEntry = createSheetEntry('AcceptShare', link);
    s.extra = link;
    AppStore.instance.openSheet(s);
  }

  build() {
    Stack() {
      Column() {
        if (AppStore.instance.accountSheetOpen) {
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
        }

        Row() {
          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'chevron.left',
              sizeVp: 17,
              color: this.palette.ink,
              strokeWidth: 2.0,
            })
          }
          .width(36)
          .height(36)
          .borderRadius(18)
          .backgroundColor(this.palette.surfaceElevated)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.popRoute();
          })

          Text(L('Sharing'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .textAlign(TextAlign.Center)
            .layoutWeight(1)
          Row().width(36).height(36)
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: AppStore.instance.accountSheetOpen ? 6 : 12, bottom: 10 })
        .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })

        Scroll() {
          Column({ space: 20 }) {
            // 1. Inline Account Name (Nickname) Editor
            Column({ space: 6 }) {
              Column() {
                if (this.editingName) {
                  Column({ space: 10 }) {
                    TextInput({ text: this.draftName, placeholder: L('Nickname') })
                      .height(42)
                      .fontSize(15)
                      .fontColor(this.palette.ink)
                      .placeholderColor(this.palette.inkTertiary)
                      .placeholderFont({ size: 15, family: 'sans-serif' })
                      .backgroundColor(this.palette.bg)
                      .borderRadius(12)
                      .onChange((v: string) => {
                        this.draftName = v.length > 32 ? v.slice(0, 32) : v;
                        this.nameError = '';
                      })
                      .onSubmit(() => {
                        this.saveAccountName();
                      })

                    Row({ space: 10 }) {
                      Button(L('Cancel'))
                        .layoutWeight(1)
                        .height(38)
                        .fontSize(14)
                        .fontWeight(FontWeight.Medium)
                        .backgroundColor(this.palette.surfaceElevated)
                        .fontColor(this.palette.ink)
                        .borderRadius(19)
                        .onClick(() => {
                          this.editingName = false;
                          this.nameError = '';
                        })
                      Button(L('Save'))
                        .layoutWeight(1)
                        .height(38)
                        .fontSize(14)
                        .fontWeight(FontWeight.Medium)
                        .backgroundColor(this.palette.brandAccent)
                        .fontColor('#FFFFFF')
                        .borderRadius(19)
                        .enabled(!this.savingName && this.draftName.trim().length > 0)
                        .opacity(!this.savingName && this.draftName.trim().length > 0 ? 1.0 : 0.42)
                        .onClick(() => {
                          this.saveAccountName();
                        })
                    }
                    .width('100%')
                  }
                  .width('100%')
                  .padding(14)
                } else {
                  Row({ space: 10 }) {
                    Text(L('Nickname'))
                      .fontSize(15)
                      .fontColor(this.palette.ink)
                    Blank()
                    Text(this.displayAccountName())
                      .fontSize(14.5)
                      .fontColor(this.palette.inkSecondary)
                    HermeshSymbol({
                      name: 'chevron.right',
                      sizeVp: 15,
                      color: this.palette.inkTertiary,
                      strokeWidth: 2.0,
                    })
                  }
                  .width('100%')
                  .padding({ left: 16, right: 16, top: 14, bottom: 14 })
                  .onClick(() => {
                    triggerLightHaptic();
                    this.draftName = this.currentOverview().accountName;
                    this.nameError = '';
                    this.editingName = true;
                  })
                }
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })

              if (this.nameError.length > 0) {
                Text(this.nameError)
                  .fontSize(12)
                  .fontColor(this.palette.danger)
                  .padding({ left: 12 })
              } else {
                Text(L('What the people you share sessions with see. Your picture comes from how you sign in.'))
                  .fontSize(12)
                  .fontColor(this.palette.inkTertiary)
                  .padding({ left: 12, right: 12 })
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)

            // Pending Incoming Share Join Requests (if any)
            if (this.currentOverview().requests.length > 0) {
              Column({ space: 8 }) {
                ForEach(
                  this.currentOverview().requests,
                  (req: SharingOverviewRequestItemDto) => {
                    this.renderJoinRequestCard(req)
                  },
                  (req: SharingOverviewRequestItemDto) => `sh-req-${req.offerId}`
                )
              }
              .width('100%')
            }

            // 2. Shared by Me Section
            Column({ space: 10 }) {
              Text(L('Shared by Me'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 12 })

              if (this.loadingShares) {
                Row({ space: 10 }) {
                  MovingMarkView({
                    sizeVp: 18,
                    motion: 'pulse',
                    isDark: this.palette.isDark,
                  })
                  Text(L('Refreshing…'))
                    .fontSize(13.5)
                    .fontColor(this.palette.inkSecondary)
                }
                .width('100%')
                .padding(16)
                .backgroundColor(this.palette.surface)
                .borderRadius(18)
                .border({ width: 0.5, color: this.palette.border })
              } else if (this.myShareGroups.length === 0) {
                Row() {
                  Text(L('You don’t share any sessions. Share one from its ⋯ menu.'))
                    .fontSize(14)
                    .fontColor(this.palette.inkSecondary)
                }
                .width('100%')
                .padding(16)
                .backgroundColor(this.palette.surface)
                .borderRadius(18)
                .border({ width: 0.5, color: this.palette.border })
              } else {
                ForEach(
                  this.myShareGroups,
                  (grp: SharedByMePersonGroup) => {
                    this.renderSharedByMeGroupCard(grp)
                  },
                  (grp: SharedByMePersonGroup) => `sh-grp-${grp.ownerId}-${grp.shares.length}`
                )
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)

            // 3. Shared with Me Section
            Column({ space: 10 }) {
              Text(L('Shared with Me'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 12 })

              if (this.currentOverview().invitesForMe.length > 0) {
                ForEach(
                  this.currentOverview().invitesForMe,
                  (inv: InviteForMeItemDto) => {
                    this.renderInviteForMeRow(inv)
                  },
                  (inv: InviteForMeItemDto) => `sh-inv-${inv.offerId}`
                )
              }

              if (this.currentOverview().sharedWithMe.length === 0) {
                Row() {
                  Text(L('Nobody shares a session with you.'))
                    .fontSize(14)
                    .fontColor(this.palette.inkSecondary)
                }
                .width('100%')
                .padding(16)
                .backgroundColor(this.palette.surface)
                .borderRadius(18)
                .border({ width: 0.5, color: this.palette.border })
              } else {
                Column() {
                  ForEach(
                    this.currentOverview().sharedWithMe,
                    (item: SharedWithMeItemDto, idx: number) => {
                      this.renderSharedWithMeRow(item, idx < this.currentOverview().sharedWithMe.length - 1)
                    },
                    (item: SharedWithMeItemDto, idx: number) =>
                      `sh-wm-${idx}-${this.currentOverview().sharedWithMe.length}-${item.shareId}-${item.online}`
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
          .width('100%')
          .padding({ left: 16, right: 16, top: 16, bottom: 28 })
        }
        .width('100%')
        .layoutWeight(1)
        .align(Alignment.Top)
      }
      .width('100%')
      .height('100%')

      // Stop Sharing Confirmation Modal
      if (this.revokingShareIds.length > 0) {
        Stack() {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              if (!this.busyAction) {
                this.revokingShareIds = [];
                this.revokingPersonName = '';
              }
            })

          Column({ space: 14 }) {
            Text(L('Stop sharing with “%@”?', this.revokingPersonName))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .textAlign(TextAlign.Center)
            Text(L('They can no longer see this session, and what their devices saved of it is cleared.'))
              .fontSize(13.5)
              .lineHeight(19)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)
            Row({ space: 10 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(42)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(21)
                .onClick(() => {
                  this.revokingShareIds = [];
                  this.revokingPersonName = '';
                })
              Button(L('Stop Sharing'))
                .layoutWeight(1)
                .height(42)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.danger)
                .fontColor('#FFFFFF')
                .borderRadius(21)
                .enabled(!this.busyAction)
                .onClick(() => {
                  this.confirmRevokeShares();
                })
            }
            .width('100%')
          }
          .width('86%')
          .constraintSize({ maxWidth: 380 })
          .padding(20)
          .backgroundColor(this.palette.surface)
          .borderRadius(22)
          .border({ width: 0.5, color: this.palette.border })
        }
        .width('100%')
        .height('100%')
      }

      // Leave Shared Session Confirmation Modal
      if (this.leavingItem !== null) {
        this.renderLeaveConfirmModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderJoinRequestCard(req: SharingOverviewRequestItemDto) {
    Column({ space: 10 }) {
      Text(L('%@ accepted your invite to “%@” and waits for you to confirm', req.name, req.sessionTitle))
        .fontSize(14)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.palette.ink)
      Text(shareRoleLabel(req.role))
        .fontSize(12)
        .fontColor(this.palette.inkSecondary)
      if (req.here) {
        Row({ space: 10 }) {
          Button(L('Decline'))
            .layoutWeight(1)
            .height(36)
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(18)
            .enabled(!this.busyAction)
            .onClick(() => {
              this.handleShareJoinRequest(req, false);
            })
          Button(L('Approve'))
            .layoutWeight(1)
            .height(36)
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(18)
            .enabled(!this.busyAction)
            .onClick(() => {
              this.handleShareJoinRequest(req, true);
            })
        }
        .width('100%')
      } else {
        Text(L('Confirm it on the device where you made the invite.'))
          .fontSize(12)
          .fontColor(this.palette.inkTertiary)
      }
    }
    .width('100%')
    .padding(14)
    .backgroundColor(this.palette.surface)
    .borderRadius(18)
    .border({ width: 0.5, color: this.palette.border })
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderSharedByMeGroupCard(grp: SharedByMePersonGroup) {
    Column({ space: 6 }) {
      Row() {
        Text(`${grp.personName} · ${L('%lld sessions', grp.shares.length)}`)
          .fontSize(12.5)
          .fontWeight(FontWeight.Medium)
          .fontFeature('"tnum" 1')
          .fontColor(this.palette.inkSecondary)
        Blank()
        if (grp.shares.length > 1) {
          Text(L('Stop Sharing All'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.danger)
            .onClick(() => {
              this.promptStopSharingAll(grp);
            })
        }
      }
      .width('100%')
      .padding({ left: 12, right: 12 })

      Column() {
        ForEach(
          grp.shares,
          (entry: SharedByMeEntry, idx: number) => {
            this.renderSharedByMeEntryRow(entry, idx < grp.shares.length - 1)
          },
          (entry: SharedByMeEntry, idx: number) => `sh-mine-${idx}-${grp.shares.length}-${entry.shareId}`
        )
      }
      .width('100%')
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
  }

  @Builder
  renderSharedByMeEntryRow(entry: SharedByMeEntry, showDivider: boolean) {
    Column() {
      Row({ space: 10 }) {
        Column({ space: 2 }) {
          Text(entry.sessionTitle)
            .fontSize(14.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          Text(shareRoleLabel(entry.role))
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.closeAccountSettings();
          AppStore.instance.openSessionById(entry.sessionId, entry.machineId, false);
        })

        Text(L('Stop Sharing'))
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.danger)
          .onClick(() => {
            triggerLightHaptic();
            this.revokingPersonName = entry.personName;
            this.revokingShareIds = [entry.shareId];
          })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 12 })

      if (showDivider) {
        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: 16 })
      }
    }
    .width('100%')
  }

  @Builder
  renderInviteForMeRow(inv: InviteForMeItemDto) {
    Row({ space: 12 }) {
      Column({ space: 2 }) {
        Text(L('%@ invites you to collaborate on a session', inv.sharerName))
          .fontSize(14)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      Button(L('Accept'))
        .height(32)
        .padding({ left: 14, right: 14 })
        .fontSize(12.5)
        .fontWeight(FontWeight.Medium)
        .backgroundColor(this.palette.brandAccent)
        .fontColor('#FFFFFF')
        .borderRadius(16)
        .onClick(() => {
          this.openAcceptShareInvite(inv.link);
        })
    }
    .width('100%')
    .padding(14)
    .backgroundColor(this.palette.surface)
    .borderRadius(18)
    .border({ width: 0.5, color: this.palette.border })
  }

  @Builder
  renderSharedWithMeRow(item: SharedWithMeItemDto, showDivider: boolean) {
    Column() {
      Row({ space: 12 }) {
        Column() {
          Text(item.sharerName.length > 0 ? item.sharerName.slice(0, 1).toUpperCase() : '?')
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor('#FFFFFF')
        }
        .width(30)
        .height(30)
        .borderRadius(15)
        .backgroundColor(this.palette.brandAccent)
        .justifyContent(FlexAlign.Center)

        Column({ space: 2 }) {
          Text(item.title)
            .fontSize(14.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          Text(`${item.sharerName} · ${shareRoleLabel(item.role)}`)
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.closeAccountSettings();
          AppStore.instance.openSessionById(item.sessionId, item.machineId, false);
        })

        Text(L('Remove'))
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.danger)
          .onClick(() => {
            triggerLightHaptic();
            this.leavingItem = item;
          })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 12 })

      if (showDivider) {
        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: 58 })
      }
    }
    .width('100%')
  }

  @Builder
  renderLeaveConfirmModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          if (!this.busyAction) {
            this.leavingItem = null;
          }
        })

      Column({ space: 14 }) {
        Text(L('Remove this share?'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
        Text(
          L(
            'You can no longer see this session, and what this device saved of it is cleared. To see it again, %@ needs to invite you again.',
            this.leavingItem !== null ? this.leavingItem.sharerName : ''
          )
        )
          .fontSize(13.5)
          .lineHeight(19)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)
        Row({ space: 10 }) {
          Button(L('Cancel'))
            .layoutWeight(1)
            .height(42)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(21)
            .onClick(() => {
              this.leavingItem = null;
            })
          Button(L('Remove'))
            .layoutWeight(1)
            .height(42)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.danger)
            .fontColor('#FFFFFF')
            .borderRadius(21)
            .enabled(!this.busyAction)
            .onClick(() => {
              this.confirmLeaveSharedSession();
            })
        }
        .width('100%')
      }
      .width('86%')
      .constraintSize({ maxWidth: 380 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(22)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
  }
}

// ----------------------------------------------------------------------------
// Route 1.4: Devices (Trusted Devices List + Remove + Add Another…)
// ----------------------------------------------------------------------------

@Component
struct TrustedDevicesRoutePane {
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State removingDevice: DeviceDto | null = null;
  @State busyRemoving: boolean = false;

  private isThisDevice(d: DeviceDto): boolean {
    return (
      d.thisDevice ||
      (this.world.status.deviceKeyId.length > 0 && d.keyId === this.world.status.deviceKeyId)
    );
  }

  private isPhoneDevice(d: DeviceDto): boolean {
    const plat: string = d.platform.toLowerCase();
    return (
      this.isThisDevice(d) ||
      plat === 'ios' ||
      plat === 'android' ||
      plat === 'harmonyos' ||
      plat.includes('harmony') ||
      plat.includes('phone')
    );
  }

  private sortedDevices(): Array<DeviceDto> {
    const selfList: Array<DeviceDto> = [];
    const others: Array<DeviceDto> = [];
    for (let i = 0; i < this.world.devices.length; i++) {
      const d = this.world.devices[i];
      if (this.isThisDevice(d)) {
        selfList.push(d);
      } else {
        others.push(d);
      }
    }
    return selfList.concat(others);
  }

  private deviceRoleSubtitle(d: DeviceDto): string {
    if (d.machineId.length === 0) {
      return L('Approves; doesn’t run tasks');
    }
    return L('Also runs tasks · %@', d.machineOnline ? L('Online') : L('Offline'));
  }

  private async confirmRemoveDevice(): Promise<void> {
    const target = this.removingDevice;
    const eng = AppStore.instance.getEngine();
    if (target === null || eng === null || this.busyRemoving) return;
    this.busyRemoving = true;
    triggerLightHaptic();
    try {
      AppStore.instance.expectInAppSigning();
      await eng.removeDevice(target.keyId);
      this.removingDevice = null;
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.busyRemoving = false;
    }
  }

  build() {
    Stack() {
      Column() {
        if (AppStore.instance.accountSheetOpen) {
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
        }

        Row() {
          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'chevron.left',
              sizeVp: 17,
              color: this.palette.ink,
              strokeWidth: 2.0,
            })
          }
          .width(36)
          .height(36)
          .borderRadius(18)
          .backgroundColor(this.palette.surfaceElevated)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.popRoute();
          })

          Text(L('Devices'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .textAlign(TextAlign.Center)
            .layoutWeight(1)
          Row().width(36).height(36)
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: AppStore.instance.accountSheetOpen ? 6 : 12, bottom: 10 })
        .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })

        Scroll() {
          Column({ space: 18 }) {
            Column({ space: 6 }) {
              Text(L('Trusted Devices'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 12 })

              Column() {
                ForEach(
                  this.sortedDevices(),
                  (d: DeviceDto) => {
                    this.renderDeviceRow(d)
                  },
                  (d: DeviceDto) => `td-${d.keyId}-${this.isThisDevice(d)}-${d.machineOnline}`
                )

                Row({ space: 10 }) {
                  Text(L('Add Another…'))
                    .fontSize(15)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.brandAccent)
                  Blank()
                  HermeshSymbol({
                    name: 'plus',
                    sizeVp: 16,
                    color: this.palette.brandAccent,
                    strokeWidth: 2.0,
                  })
                }
                .width('100%')
                .padding({ left: 16, right: 16, top: 14, bottom: 14 })
                .onClick(() => {
                  triggerLightHaptic();
                  AppStore.instance.openSheet(createSheetEntry('AddDevice'));
                })
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })

              Text(
                L(
                  'Every trusted device can approve requests to connect. If one gets lost, remove it from another (swipe left on it).'
                )
              )
                .fontSize(12)
                .fontColor(this.palette.inkTertiary)
                .padding({ left: 12, right: 12 })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }
          .width('100%')
          .padding({ left: 16, right: 16, top: 16, bottom: 28 })
        }
        .width('100%')
        .layoutWeight(1)
        .align(Alignment.Top)
      }
      .width('100%')
      .height('100%')

      if (this.removingDevice !== null) {
        this.renderRemoveDeviceModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderDeviceRow(d: DeviceDto) {
    Column() {
      Row({ space: 12 }) {
        if (d.machineId.length > 0 && !this.isPhoneDevice(d)) {
          EnvironmentBadgeView({
            platform: d.platform,
            machineName: d.label,
            online: d.machineOnline,
            sizeVp: 34,
            tiled: true,
            showDot: true,
            isDark: this.palette.isDark,
          })
        } else {
          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: this.isPhoneDevice(d) ? 'iphone' : 'laptopcomputer',
              sizeVp: 18,
              color: this.isThisDevice(d) ? this.palette.brandAccent : this.palette.inkSecondary,
            })
          }
          .width(34)
          .height(34)
          .borderRadius(9)
          .backgroundColor(this.isThisDevice(d) ? this.palette.brandAccentSoft : this.palette.surfaceElevated)
        }

        Column({ space: 2 }) {
          Row({ space: 5 }) {
            Text(this.isThisDevice(d) ? L('This phone') : d.label)
              .fontSize(15)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            TrustedShieldGlyphView({
              sizeVp: 14,
              color: this.palette.success,
              checkColor: '#FFFFFF',
            })
          }
          Text(this.deviceRoleSubtitle(d))
            .fontSize(12.5)
            .fontColor(this.palette.inkSecondary)
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        if (!this.isThisDevice(d)) {
          Row({ space: 4 }) {
            HermeshSymbol({
              name: 'trash',
              sizeVp: 13,
              color: this.palette.danger,
            })
            Text(L('Remove'))
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.danger)
          }
          .height(30)
          .padding({ left: 10, right: 12 })
          .backgroundColor(this.palette.dangerSoft)
          .borderRadius(15)
          .alignItems(VerticalAlign.Center)
          .onClick(() => {
            triggerLightHaptic();
            this.removingDevice = d;
          })
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 12 })

      Row() {
        Row()
          .width('100%')
          .height(0.5)
          .backgroundColor(this.palette.separator)
      }
      .width('100%')
      .padding({ left: 62 })
    }
    .width('100%')
  }

  @Builder
  renderRemoveDeviceModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          if (!this.busyRemoving) {
            this.removingDevice = null;
          }
        })

      Column({ space: 14 }) {
        Text(L('Remove the trusted device “%@”?', this.removingDevice !== null ? this.removingDevice.label : ''))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
        Text(
          L(
            'This device will immediately lose approval rights and its own machine will be removed. Machines and agents it previously approved will be re-signed by this iPhone so they keep working (requires Face ID).'
          )
        )
          .fontSize(13.5)
          .lineHeight(19)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)
        Row({ space: 10 }) {
          Button(L('Cancel'))
            .layoutWeight(1)
            .height(42)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(21)
            .onClick(() => {
              this.removingDevice = null;
            })
          Button(L('Remove'))
            .layoutWeight(1)
            .height(42)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.danger)
            .fontColor('#FFFFFF')
            .borderRadius(21)
            .enabled(!this.busyRemoving)
            .onClick(() => {
              this.confirmRemoveDevice();
            })
        }
        .width('100%')
      }
      .width('86%')
      .constraintSize({ maxWidth: 390 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(22)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
  }
}

// ----------------------------------------------------------------------------
// Route 1.5: Appearance (System / Light / Dark Radio Preview Cards)
// ----------------------------------------------------------------------------

@Component
struct AppearanceRoutePane {
  @Prop darkMode: boolean = false;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State currentMode: string = AppStore.instance.effectiveAppearanceMode();

  aboutToAppear(): void {
    this.currentMode = AppStore.instance.effectiveAppearanceMode();
  }

  private selectMode(mode: string): void {
    triggerLightHaptic();
    this.currentMode = mode;
    AppStore.instance.setAppearanceMode(mode);
  }

  build() {
    Column() {
      if (AppStore.instance.accountSheetOpen) {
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
      }

      Row() {
        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'chevron.left',
            sizeVp: 17,
            color: this.palette.ink,
            strokeWidth: 2.0,
          })
        }
        .width(36)
        .height(36)
        .borderRadius(18)
        .backgroundColor(this.palette.surfaceElevated)
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.popRoute();
        })

        Text(L('Appearance'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
          .layoutWeight(1)
        Row().width(36).height(36)
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: AppStore.instance.accountSheetOpen ? 6 : 12, bottom: 10 })
      .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })

      Scroll() {
        Column({ space: 16 }) {
          Row({ space: 10 }) {
            this.renderAppearanceCard('system', L('System'))
            this.renderAppearanceCard('light', L('Light'))
            this.renderAppearanceCard('dark', L('Dark'))
          }
          .width('100%')
          .padding({ left: 14, right: 14, top: 20, bottom: 20 })
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 16, bottom: 28 })
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.Top)
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderAppearanceCard(tag: string, title: string) {
    Column({ space: 8 }) {
      // Miniature Phone Preview
      Row() {
        if (tag === 'system') {
          this.renderMiniHalf('#F2F2F7', '#FFFFFF', '#AEAEB2', true)
          this.renderMiniHalf('#0B0B0D', '#222227', '#6E6E73', false)
        } else if (tag === 'dark') {
          this.renderMiniFull('#0B0B0D', '#222227', '#6E6E73')
        } else {
          this.renderMiniFull('#F2F2F7', '#FFFFFF', '#AEAEB2')
        }
      }
      .width(68)
      .height(80)
      .borderRadius(14)
      .clip(true)
      .border({
        width: this.currentMode === tag ? 2.5 : 1,
        color: this.currentMode === tag ? this.palette.brandAccent : this.palette.border,
      })

      Text(title)
        .fontSize(13.5)
        .fontWeight(this.currentMode === tag ? FontWeight.Medium : FontWeight.Regular)
        .fontColor(this.palette.ink)

      Stack({ alignContent: Alignment.Center }) {
        if (this.currentMode === tag) {
          HermeshSymbol({
            name: 'checkmark',
            sizeVp: 12.5,
            color: '#FFFFFF',
            strokeWidth: 2.3,
          })
        }
      }
      .width(22)
      .height(22)
      .borderRadius(11)
      .backgroundColor(this.currentMode === tag ? this.palette.brandAccent : 'transparent')
      .border({
        width: 1.5,
        color: this.currentMode === tag ? this.palette.brandAccent : this.palette.inkTertiary,
      })
    }
    .layoutWeight(1)
    .alignItems(HorizontalAlign.Center)
    .onClick(() => {
      this.selectMode(tag);
    })
  }

  @Builder
  renderMiniFull(bgHex: string, cardHex: string, barHex: string) {
    Column({ space: 6 }) {
      Row().width(24).height(4).borderRadius(2).backgroundColor(barHex)
      Column()
        .width('100%')
        .height(24)
        .borderRadius(5)
        .backgroundColor(cardHex)
      Column()
        .width('100%')
        .height(16)
        .borderRadius(5)
        .backgroundColor(cardHex)
    }
    .width('100%')
    .height('100%')
    .padding(8)
    .alignItems(HorizontalAlign.Start)
    .backgroundColor(bgHex)
  }

  @Builder
  renderMiniHalf(bgHex: string, cardHex: string, barHex: string, isLeft: boolean) {
    Column({ space: 6 }) {
      Row().width(14).height(4).borderRadius(2).backgroundColor(barHex)
      Column()
        .width('100%')
        .height(24)
        .borderRadius(4)
        .backgroundColor(cardHex)
      Column()
        .width('100%')
        .height(16)
        .borderRadius(4)
        .backgroundColor(cardHex)
    }
    .width('50%')
    .height('100%')
    .padding({ left: isLeft ? 7 : 3, right: isLeft ? 3 : 7, top: 8, bottom: 8 })
    .alignItems(HorizontalAlign.Start)
    .backgroundColor(bgHex)
  }
}

// ----------------------------------------------------------------------------
// Route 1.6: Notifications (5 Switches Bound to AppStore NotificationPrefsDto)
// ----------------------------------------------------------------------------

@Component
struct NotificationsRoutePane {
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State prefs: NotificationPrefsDto = AppStore.instance.getNotificationPrefs();
  @State osNotificationsEnabled: boolean = checkOsNotificationsEnabledSync();

  private unsubscribeStore: (() => void) | null = null;
  private lastBgEpoch: number = -1;

  aboutToAppear(): void {
    this.lastBgEpoch = AppStore.instance.backgroundEpoch;
    this.refreshOsNotificationPermission();
    this.unsubscribeStore = AppStore.instance.subscribe(() => {
      if (AppStore.instance.backgroundEpoch !== this.lastBgEpoch) {
        this.lastBgEpoch = AppStore.instance.backgroundEpoch;
        this.refreshOsNotificationPermission();
      }
    });
  }

  aboutToDisappear(): void {
    if (this.unsubscribeStore !== null) {
      this.unsubscribeStore();
      this.unsubscribeStore = null;
    }
  }

  private refreshOsNotificationPermission(): void {
    this.osNotificationsEnabled = checkOsNotificationsEnabledSync();
    try {
      notificationManager
        .isNotificationEnabled()
        .then((enabled: boolean) => {
          this.osNotificationsEnabled = enabled;
        })
        .catch(() => {});
    } catch {
      // Best-effort check on emulator
    }
  }

  private async openSystemNotificationSettings(): Promise<void> {
    triggerLightHaptic();
    const ctx = AppStore.instance.getAbilityContext();
    if (ctx === null) return;
    try {
      await notificationManager.openNotificationSettings(ctx);
    } catch {
      try {
        await notificationManager.requestEnableNotification(ctx);
      } catch {
        // Best-effort system notification settings open
      }
    }
    this.refreshOsNotificationPermission();
  }

  private isPrefFieldEnabled(field: string): boolean {
    if (field === 'herReplies') return this.prefs.herReplies;
    if (field === 'results') return this.prefs.results;
    if (field === 'sessionsStarted') return this.prefs.sessionsStarted;
    if (field === 'herRequests') return this.prefs.herRequests;
    if (field === 'questions') return this.prefs.questions;
    return false;
  }

  private updatePrefField(field: string, value: boolean): void {
    const next: NotificationPrefsDto = {
      herReplies: field === 'herReplies' ? value : this.prefs.herReplies,
      results: field === 'results' ? value : this.prefs.results,
      sessionsStarted: field === 'sessionsStarted' ? value : this.prefs.sessionsStarted,
      herRequests: field === 'herRequests' ? value : this.prefs.herRequests,
      questions: field === 'questions' ? value : this.prefs.questions,
    };
    this.prefs = next;
    AppStore.instance.setNotificationPrefs(next);
  }

  build() {
    Column() {
      if (AppStore.instance.accountSheetOpen) {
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
      }

      Row() {
        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'chevron.left',
            sizeVp: 17,
            color: this.palette.ink,
            strokeWidth: 2.0,
          })
        }
        .width(36)
        .height(36)
        .borderRadius(18)
        .backgroundColor(this.palette.surfaceElevated)
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.popRoute();
        })

        Text(L('Notifications'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
          .layoutWeight(1)
        Row().width(36).height(36)
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: AppStore.instance.accountSheetOpen ? 6 : 12, bottom: 10 })
      .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })

      Scroll() {
        Column({ space: 20 }) {
          // System Notification Permission Warning Banner when OS notifications are off
          if (!this.osNotificationsEnabled) {
            Column({ space: 10 }) {
              Row({ space: 10 }) {
                HermeshSymbol({
                  name: 'bell.slash',
                  sizeVp: 18,
                  color: this.palette.warning,
                })
                Text(L('Notifications are off for Hermesh'))
                  .fontSize(14)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.warning)
                  .layoutWeight(1)
              }
              .width('100%')

              Row() {
                Text(L('Notification settings on this iPhone'))
                  .fontSize(14)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.brandAccent)
                Blank()
                HermeshSymbol({
                  name: 'arrow.up.right',
                  sizeVp: 14,
                  color: this.palette.brandAccent,
                  strokeWidth: 2.0,
                })
              }
              .width('100%')
              .onClick(() => {
                this.openSystemNotificationSettings();
              })
            }
            .width('100%')
            .padding(14)
            .backgroundColor(this.palette.warningSoft)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.indicatorOrange })
          }

          // Section 1: Sessions & Her Replies
          Column({ space: 6 }) {
            Text(L('notificationSettings.sessions'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 12 })

            Column() {
              this.renderSwitchRow(L('Her replies'), 'herReplies', true)
              this.renderSwitchRow(L('Session results'), 'results', true)
              this.renderSwitchRow(L('New sessions'), 'sessionsStarted', false)
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })

            Text(L('When a turn ends, show the reply or the reason it failed.'))
              .fontSize(12)
              .fontColor(this.palette.inkTertiary)
              .padding({ left: 12, right: 12 })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          // Section 2: Needs Your Attention
          Column({ space: 6 }) {
            Text(L('Needs your attention'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 12 })

            Column() {
              this.renderSwitchRow(L('Her questions and approvals'), 'herRequests', true)
              this.renderSwitchRow(L('Session questions and permissions'), 'questions', true)
              Row() {
                Text(L('Requests to connect'))
                  .fontSize(15)
                  .fontColor(this.palette.ink)
                Blank()
                Text(L('Always'))
                  .fontSize(14)
                  .fontColor(this.palette.inkSecondary)
              }
              .width('100%')
              .padding({ left: 16, right: 16, top: 14, bottom: 14 })
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })

            Text(L('Includes tool approvals, plan reviews, and requests for sensitive input.'))
              .fontSize(12)
              .fontColor(this.palette.inkTertiary)
              .padding({ left: 12, right: 12 })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          // Section 3: System Notification Settings
          Column({ space: 6 }) {
            Column() {
              Row() {
                Text(L('Notification settings on this iPhone'))
                  .fontSize(15)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.brandAccent)
                Blank()
                HermeshSymbol({
                  name: 'arrow.up.right',
                  sizeVp: 14,
                  color: this.palette.brandAccent,
                  strokeWidth: 1.9,
                })
              }
              .width('100%')
              .padding({ left: 16, right: 16, top: 14, bottom: 14 })
              .onClick(() => {
                this.openSystemNotificationSettings();
              })
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })

            Text(
              L('These settings apply to this device. Notifications stay quiet while you’re viewing the conversation.')
            )
              .fontSize(12)
              .fontColor(this.palette.inkTertiary)
              .padding({ left: 12, right: 12 })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 16, bottom: 28 })
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.Top)
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderSwitchRow(label: string, field: string, showDivider: boolean) {
    Column() {
      Row({ space: 12 }) {
        Text(label)
          .fontSize(15)
          .fontColor(this.palette.ink)
          .layoutWeight(1)

        Toggle({ type: ToggleType.Switch, isOn: this.isPrefFieldEnabled(field) })
          .selectedColor(this.palette.brandAccent)
          .onChange((val: boolean) => {
            if (val !== this.isPrefFieldEnabled(field)) {
              this.updatePrefField(field, val);
            }
          })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 11, bottom: 11 })

      if (showDivider) {
        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: 16 })
      }
    }
    .width('100%')
  }
}

// ----------------------------------------------------------------------------
// Route 1.7: NetworkDiagnostics (Hero Summary, Relay + RTT, Machine Tunnels,
//            Her Status, Reconnect Now, Diagnostics Log Export & Copy)
// ----------------------------------------------------------------------------

@Component
struct NetworkDiagnosticsRoutePane {
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State diagnosticsText: string = '';
  @State loadingDiag: boolean = false;
  @State diagExpanded: boolean = false;

  aboutToAppear(): void {
    this.refreshDiagnosticsLog();
  }

  private async refreshDiagnosticsLog(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.loadingDiag) return;
    this.loadingDiag = true;
    try {
      this.diagnosticsText = await eng.getDiagnosticsText();
    } catch (err) {
      this.diagnosticsText = err instanceof Error ? err.message : String(err);
    } finally {
      this.loadingDiag = false;
    }
  }

  private async saveDiagnosticsToFile(): Promise<void> {
    if (this.diagnosticsText.length === 0) return;
    triggerLightHaptic();
    const enc = new util.TextEncoder();
    const bytes = enc.encodeInto(this.diagnosticsText);
    await AppStore.instance.saveBytesWithDocumentPicker('hermesh-diagnostics.txt', bytes);
  }

  private findCurrentDevice(): DeviceDto | null {
    const myKeyId: string = this.world.status.deviceKeyId;
    for (let i = 0; i < this.world.devices.length; i++) {
      const d: DeviceDto = this.world.devices[i];
      if (d.thisDevice || (myKeyId.length > 0 && d.keyId === myKeyId)) {
        return d;
      }
    }
    for (let i = 0; i < this.world.devices.length; i++) {
      const d: DeviceDto = this.world.devices[i];
      if (d.platform.toLowerCase().includes('harmony') && d.machineId.length === 0) {
        return d;
      }
    }
    return null;
  }

  private isTrustedDeviceMachine(machineId: string): boolean {
    if (machineId.length === 0) return false;
    for (let i = 0; i < this.world.devices.length; i++) {
      if (this.world.devices[i].machineId === machineId) {
        return true;
      }
    }
    return false;
  }

  private primaryMachine(): MachineDto | null {
    const herMid = AppStore.instance.herState.machineId;
    if (herMid.length > 0) {
      for (let i = 0; i < this.world.machines.length; i++) {
        if (this.world.machines[i].machineId === herMid) {
          return this.world.machines[i];
        }
      }
    }
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].online) {
        return this.world.machines[i];
      }
    }
    return this.world.machines.length > 0 ? this.world.machines[0] : null;
  }

  private heroPresentation(): DiagnosticPresentation {
    const st = this.world.status;
    const m = this.primaryMachine();
    if (!st.relayConnected && st.relayPhase === 'offline') {
      return {
        symbol: 'wifi.slash',
        statusSymbol: 'exclamationmark.triangle.fill',
        title: L('No network'),
        subtitle: extractUrlHostWithPort(st.relayUrl).length > 0 ? extractUrlHostWithPort(st.relayUrl) : L('Offline'),
        badge: L('Offline'),
        colorHex: this.palette.warning,
        softBgHex: this.palette.warningSoft,
        iconColorHex: this.palette.danger,
        iconBgHex: this.palette.dangerSoft,
        errorText: st.relayLastError,
      };
    }
    if (st.relayConnected && m !== null && !m.online && !m.local) {
      const mName = m.name.length > 0 ? m.name : m.machineId;
      const lastText = m.lastSeenSec > 0 ? L('Last online %@', formatDateTime(m.lastSeenSec)) : L('Offline');
      return {
        symbol: 'desktopcomputer',
        statusSymbol: 'exclamationmark.triangle.fill',
        title: L('%@ is offline', mName),
        subtitle: lastText,
        badge: L('Offline'),
        colorHex: this.palette.warning,
        softBgHex: this.palette.warningSoft,
        iconColorHex: this.palette.inkSecondary,
        iconBgHex: this.palette.surfaceElevated,
        errorText: m.unreachableError,
      };
    }
    if (m !== null && m.online && m.tunnelPhase === 'ready') {
      const mName = m.name.length > 0 ? m.name : m.machineId;
      const pLabel = tunnelPathLabel(m.tunnelPath);
      const rtt = Math.round(m.tunnelRttMs);
      const sub = rtt > 0 ? `${pLabel} · ${rtt} ms` : pLabel;
      const isDirect = m.tunnelPath.length > 0 && m.tunnelPath !== 'relay';
      const warn = rtt >= 250;
      return {
        symbol: isDirect ? 'bolt.fill' : 'cloud.fill',
        statusSymbol: warn ? 'exclamationmark.triangle.fill' : 'checkmark.circle.fill',
        title: isDirect ? L('Direct · %@', mName) : L('Relayed · %@', mName),
        subtitle: sub,
        badge: rtt > 0 ? `${rtt} ms` : L('Connected'),
        colorHex: warn ? this.palette.warning : this.palette.success,
        softBgHex: warn ? this.palette.warningSoft : this.palette.successSoft,
        iconColorHex: warn ? this.palette.warning : this.palette.success,
        iconBgHex: warn ? this.palette.warningSoft : this.palette.successSoft,
        errorText: '',
      };
    }
    if (st.relayConnected) {
      const host = extractUrlHostWithPort(st.relayUrl);
      const rtt = Math.round(st.relayRttMs);
      const warn = rtt >= 250;
      const dispHost = host.length > 0 ? host : L('Hermesh service');
      return {
        symbol: 'iphone',
        statusSymbol: warn ? 'exclamationmark.triangle.fill' : 'checkmark.circle.fill',
        title: L('Relay connected'),
        subtitle: rtt > 0 ? `${dispHost} · ${rtt} ms` : dispHost,
        badge: rtt > 0 ? `${rtt} ms` : L('Connected'),
        colorHex: warn ? this.palette.warning : this.palette.success,
        softBgHex: warn ? this.palette.warningSoft : this.palette.successSoft,
        iconColorHex: warn ? this.palette.warning : this.palette.success,
        iconBgHex: warn ? this.palette.warningSoft : this.palette.successSoft,
        errorText: '',
      };
    }
    return {
      symbol: 'arrow.clockwise',
      statusSymbol: 'exclamationmark.triangle.fill',
      title: L('Reconnecting…'),
      subtitle: extractUrlHostWithPort(st.relayUrl),
      badge: L('Connecting…'),
      colorHex: this.palette.warning,
      softBgHex: this.palette.warningSoft,
      iconColorHex: this.palette.warning,
      iconBgHex: this.palette.warningSoft,
      errorText: st.relayLastError,
    };
  }

  private relayPresentation(): DiagnosticPresentation {
    const st = this.world.status;
    const host = extractUrlHostWithPort(st.relayUrl);
    const dispHost = host.length > 0 ? host : st.relayUrl.length > 0 ? st.relayUrl : L('Hermesh service');
    if (st.relayConnected) {
      const rtt = Math.round(st.relayRttMs);
      const warn = rtt >= 250;
      return {
        symbol: 'cloud.fill',
        statusSymbol: warn ? 'exclamationmark.triangle.fill' : 'checkmark.circle.fill',
        title: L('Relay'),
        subtitle: dispHost,
        badge: rtt > 0 ? `${rtt} ms` : L('Connected'),
        colorHex: warn ? this.palette.warning : this.palette.success,
        softBgHex: warn ? this.palette.warningSoft : this.palette.successSoft,
        iconColorHex: warn ? this.palette.warning : this.palette.success,
        iconBgHex: warn ? this.palette.warningSoft : this.palette.successSoft,
        errorText: st.relayLastError,
      };
    }
    const isOff = st.relayPhase === 'offline';
    return {
      symbol: 'cloud.fill',
      statusSymbol: 'exclamationmark.triangle.fill',
      title: L('Relay'),
      subtitle: dispHost,
      badge: isOff ? L('Offline') : L('Connecting…'),
      colorHex: this.palette.warning,
      softBgHex: this.palette.warningSoft,
      iconColorHex: isOff ? this.palette.danger : this.palette.warning,
      iconBgHex: isOff ? this.palette.dangerSoft : this.palette.warningSoft,
      errorText: st.relayLastError,
    };
  }

  private machineTunnelPresentation(m: MachineDto): DiagnosticPresentation {
    const err = m.tunnelLastError.length > 0 ? m.tunnelLastError : m.unreachableError;
    const mName = m.name.length > 0 ? m.name : m.machineId;
    if (!m.online) {
      return {
        symbol: 'laptopcomputer',
        statusSymbol: err.length > 0 ? 'exclamationmark.triangle.fill' : '',
        title: mName,
        subtitle: L('Offline'),
        badge: L('Offline'),
        colorHex: err.length > 0 ? this.palette.warning : this.palette.inkSecondary,
        softBgHex: err.length > 0 ? this.palette.warningSoft : this.palette.surfaceElevated,
        iconColorHex: this.palette.inkSecondary,
        iconBgHex: this.palette.surfaceElevated,
        errorText: err,
      };
    }
    if (m.tunnelPhase === 'ready') {
      const rtt = Math.round(m.tunnelRttMs);
      const warn = rtt >= 250;
      return {
        symbol: 'laptopcomputer',
        statusSymbol: warn ? 'exclamationmark.triangle.fill' : 'checkmark.circle.fill',
        title: mName,
        subtitle: tunnelPathLabel(m.tunnelPath),
        badge: rtt > 0 ? `${rtt} ms` : L('Connected'),
        colorHex: warn ? this.palette.warning : this.palette.success,
        softBgHex: warn ? this.palette.warningSoft : this.palette.successSoft,
        iconColorHex: warn ? this.palette.warning : this.palette.success,
        iconBgHex: warn ? this.palette.warningSoft : this.palette.successSoft,
        errorText: err,
      };
    }
    if (m.tunnelPhase === 'dialing') {
      return {
        symbol: 'laptopcomputer',
        statusSymbol: 'exclamationmark.triangle.fill',
        title: mName,
        subtitle: L('Dialing…'),
        badge: L('Connecting…'),
        colorHex: this.palette.warning,
        softBgHex: this.palette.warningSoft,
        iconColorHex: this.palette.warning,
        iconBgHex: this.palette.warningSoft,
        errorText: err,
      };
    }
    if (m.tunnelPhase === 'retrying') {
      return {
        symbol: 'laptopcomputer',
        statusSymbol: 'exclamationmark.triangle.fill',
        title: mName,
        subtitle: L('Reconnecting…'),
        badge: L('Reconnecting'),
        colorHex: this.palette.warning,
        softBgHex: this.palette.warningSoft,
        iconColorHex: this.palette.warning,
        iconBgHex: this.palette.warningSoft,
        errorText: err,
      };
    }
    if (m.tunnelPhase === 'unreachable') {
      return {
        symbol: 'laptopcomputer',
        statusSymbol: 'exclamationmark.triangle.fill',
        title: mName,
        subtitle: L('Unreachable'),
        badge: L('Unreachable'),
        colorHex: this.palette.warning,
        softBgHex: this.palette.warningSoft,
        iconColorHex: this.palette.danger,
        iconBgHex: this.palette.dangerSoft,
        errorText: err,
      };
    }
    return {
      symbol: 'laptopcomputer',
      statusSymbol: 'checkmark.circle.fill',
      title: mName,
      subtitle: L('Online'),
      badge: L('Online'),
      colorHex: this.palette.success,
      softBgHex: this.palette.successSoft,
      iconColorHex: this.palette.success,
      iconBgHex: this.palette.successSoft,
      errorText: err,
    };
  }

  private herPresentation(): DiagnosticPresentation {
    const hs = AppStore.instance.herState;
    const sub = hs.machineName.length > 0 ? hs.machineName : L('Assistant');
    if (!hs.hasHerMachine) {
      return {
        symbol: '__her_cat__',
        statusSymbol: '',
        title: 'Her',
        subtitle: sub,
        badge: L('Not on'),
        colorHex: this.palette.inkSecondary,
        softBgHex: this.palette.surfaceElevated,
        iconColorHex: this.palette.inkSecondary,
        iconBgHex: this.palette.surfaceElevated,
        errorText: '',
      };
    }
    if (hs.statusPhase === 'ready' || hs.statusPhase === 'online' || hs.statusPhase === 'connected') {
      return {
        symbol: '__her_cat__',
        statusSymbol: 'checkmark.circle.fill',
        title: 'Her',
        subtitle: sub,
        badge: L('Connected'),
        colorHex: this.palette.success,
        softBgHex: this.palette.successSoft,
        iconColorHex: this.palette.success,
        iconBgHex: this.palette.surfaceElevated,
        errorText: '',
      };
    }
    if (hs.statusPhase === 'starting') {
      return {
        symbol: '__her_cat__',
        statusSymbol: 'exclamationmark.triangle.fill',
        title: 'Her',
        subtitle: sub,
        badge: L('Starting…'),
        colorHex: this.palette.warning,
        softBgHex: this.palette.warningSoft,
        iconColorHex: this.palette.warning,
        iconBgHex: this.palette.warningSoft,
        errorText: hs.statusDetail,
      };
    }
    if (hs.statusPhase === 'failed' || hs.statusPhase === 'error') {
      return {
        symbol: '__her_cat__',
        statusSymbol: 'exclamationmark.triangle.fill',
        title: 'Her',
        subtitle: sub,
        badge: L('Failed'),
        colorHex: this.palette.warning,
        softBgHex: this.palette.warningSoft,
        iconColorHex: this.palette.danger,
        iconBgHex: this.palette.dangerSoft,
        errorText: hs.statusDetail,
      };
    }
    if (hs.statusPhase === 'offline') {
      return {
        symbol: '__her_cat__',
        statusSymbol: '',
        title: 'Her',
        subtitle: sub,
        badge: L('Offline'),
        colorHex: this.palette.inkSecondary,
        softBgHex: this.palette.surfaceElevated,
        iconColorHex: this.palette.inkSecondary,
        iconBgHex: this.palette.surfaceElevated,
        errorText: hs.statusDetail,
      };
    }
    return {
      symbol: '__her_cat__',
      statusSymbol: 'checkmark.circle.fill',
      title: 'Her',
      subtitle: sub,
      badge: L('Connected'),
      colorHex: this.palette.success,
      softBgHex: this.palette.successSoft,
      iconColorHex: this.palette.success,
      iconBgHex: this.palette.surfaceElevated,
      errorText: hs.statusDetail,
    };
  }

  private thisDevicePresentation(): DiagnosticPresentation {
    const isOffline: boolean =
      !this.world.status.relayConnected && this.world.status.relayPhase === 'offline';
    const curDev: DeviceDto | null = this.findCurrentDevice();
    const rawLabel: string = curDev !== null ? curDev.label.trim() : '';
    const hasDistinctLabel: boolean =
      rawLabel.length > 0 && rawLabel !== L('This phone') && rawLabel !== L('This iPhone');
    const subText: string = isOffline
      ? hasDistinctLabel
        ? `${rawLabel} · ${L('No network')}`
        : L('No network')
      : hasDistinctLabel
        ? rawLabel
        : 'HarmonyOS';
    const info: DiagnosticPresentation = {
      symbol: 'iphone',
      statusSymbol: isOffline ? 'exclamationmark.triangle.fill' : 'checkmark.circle.fill',
      title: L('This phone'),
      subtitle: subText,
      badge: isOffline ? L('No network') : L('Healthy'),
      colorHex: isOffline ? this.palette.warning : this.palette.success,
      softBgHex: isOffline ? this.palette.warningSoft : this.palette.successSoft,
      iconColorHex: isOffline ? this.palette.danger : this.palette.brandAccent,
      iconBgHex: isOffline ? this.palette.dangerSoft : this.palette.brandAccentSoft,
      errorText: '',
    };
    return info;
  }

  build() {
    Column() {
      if (AppStore.instance.accountSheetOpen) {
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
      }

      Row() {
        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'chevron.left',
            sizeVp: 17,
            color: this.palette.ink,
            strokeWidth: 2.0,
          })
        }
        .width(36)
        .height(36)
        .borderRadius(18)
        .backgroundColor(this.palette.surfaceElevated)
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.popRoute();
        })

        Text(L('Network Diagnostics'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
          .layoutWeight(1)
        Row().width(36).height(36)
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: AppStore.instance.accountSheetOpen ? 6 : 12, bottom: 10 })
      .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })

      Scroll() {
        Column({ space: 18 }) {
          // 1. Summary Hero Card
          this.renderHeroCard()

          // 2. Connection Path (This Device + Relay)
          Column({ space: 6 }) {
            Text(L('Connection Path'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 12 })

            Column() {
              this.renderThisDeviceDiagRow()
              this.renderRelayDiagRow()
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          // 3. Machines Tunnels
          if (this.world.machines.length > 0) {
            Column({ space: 6 }) {
              Text(L('Machines'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 12 })

              Column() {
                ForEach(
                  this.world.machines,
                  (m: MachineDto, idx: number) => {
                    this.renderMachineDiagRow(m, idx < this.world.machines.length - 1)
                  },
                  (m: MachineDto, idx: number) =>
                    `diag-m-${idx}-${this.world.machines.length}-${m.machineId}-${m.name}-${m.platform}-${m.online}-${m.tunnelPhase}-${m.tunnelPath}-${m.tunnelRttMs}-${m.tunnelLastError}-${m.unreachableError}-${this.isTrustedDeviceMachine(m.machineId)}`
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

          // 4. Her Status
          Column({ space: 6 }) {
            Text('Her')
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 12 })

            Column() {
              this.renderHerDiagRow()
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          // 5. Reconnect Now Capsule CTA
          Button({ type: ButtonType.Capsule }) {
            Row({ space: 8 }) {
              HermeshSymbol({
                name: 'arrow.clockwise',
                sizeVp: 16,
                color: '#FFFFFF',
                strokeWidth: 2.0,
              })
              Text(L('Reconnect Now'))
                .fontSize(15)
                .fontWeight(FontWeight.Medium)
                .fontColor('#FFFFFF')
            }
            .alignItems(VerticalAlign.Center)
          }
          .width('100%')
          .height(46)
          .backgroundColor(this.palette.brandAccent)
          .borderRadius(23)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.reconnectNetworkNow();
            this.refreshDiagnosticsLog();
          })

          // 6. Diagnostics Log Export & Copy
          Column({ space: 10 }) {
            Row({ space: 8 }) {
              Text(L('Diagnostics'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
              Blank()
              Text(L('Refresh'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.brandAccent)
                .onClick(() => {
                  triggerLightHaptic();
                  this.refreshDiagnosticsLog();
                })
            }
            .width('100%')
            .padding({ left: 12, right: 12 })

            Column({ space: 12 }) {
              if (this.loadingDiag && this.diagnosticsText.length === 0) {
                Row({ space: 10 }) {
                  MovingMarkView({
                    sizeVp: 18,
                    motion: 'pulse',
                    isDark: this.palette.isDark,
                  })
                  Text(L('Refreshing…'))
                    .fontSize(13)
                    .fontColor(this.palette.inkSecondary)
                }
              } else if (this.diagnosticsText.length > 0) {
                Scroll() {
                  Text(this.diagnosticsText)
                    .fontFamily('monospace')
                    .fontSize(11)
                    .fontColor(this.palette.inkSecondary)
                    .copyOption(CopyOptions.LocalDevice)
                    .width('100%')
                }
                .width('100%')
                .constraintSize({ maxHeight: this.diagExpanded ? 320 : 140 })
                .align(Alignment.Top)
                .padding(10)
                .backgroundColor(this.palette.surfaceCode)
                .borderRadius(12)
              }

              Row({ space: 10 }) {
                Button({ type: ButtonType.Capsule }) {
                  Row({ space: 6 }) {
                    HermeshSymbol({
                      name: 'doc.on.doc',
                      sizeVp: 14,
                      color: this.palette.ink,
                    })
                    Text(L('Copy'))
                      .fontSize(13.5)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.ink)
                  }
                  .alignItems(VerticalAlign.Center)
                }
                .layoutWeight(1)
                .height(38)
                .backgroundColor(this.palette.surfaceElevated)
                .borderRadius(19)
                .enabled(this.diagnosticsText.length > 0)
                .opacity(this.diagnosticsText.length > 0 ? 1.0 : 0.42)
                .onClick(() => {
                  triggerLightHaptic();
                  copyTextToClipboard(this.diagnosticsText);
                  AppStore.instance.showToast(L('Copied'));
                })

                Button({ type: ButtonType.Capsule }) {
                  Row({ space: 6 }) {
                    HermeshSymbol({
                      name: 'square.and.arrow.up',
                      sizeVp: 14,
                      color: this.palette.ink,
                    })
                    Text(L('Save'))
                      .fontSize(13.5)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.ink)
                  }
                  .alignItems(VerticalAlign.Center)
                }
                .layoutWeight(1)
                .height(38)
                .backgroundColor(this.palette.surfaceElevated)
                .borderRadius(19)
                .enabled(this.diagnosticsText.length > 0)
                .opacity(this.diagnosticsText.length > 0 ? 1.0 : 0.42)
                .onClick(() => {
                  this.saveDiagnosticsToFile();
                })
              }
              .width('100%')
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
        .padding({ left: 16, right: 16, top: 16, bottom: 28 })
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.Top)
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderHeroCard() {
    Row({ space: 14 }) {
      Stack({ alignContent: Alignment.Center }) {
        HermeshSymbol({
          name: this.heroPresentation().symbol,
          sizeVp: 21,
          color: this.heroPresentation().iconColorHex,
          strokeWidth: 2.0,
        })
      }
      .width(44)
      .height(44)
      .borderRadius(22)
      .backgroundColor(this.heroPresentation().iconBgHex)

      Column({ space: 3 }) {
        Text(this.heroPresentation().title)
          .fontSize(16)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
        Text(this.heroPresentation().subtitle)
          .fontSize(13)
          .fontFeature('"tnum" 1')
          .fontColor(this.palette.inkSecondary)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      if (this.heroPresentation().statusSymbol.length > 0) {
        HermeshSymbol({
          name: this.heroPresentation().statusSymbol,
          sizeVp: 20,
          color: this.heroPresentation().colorHex,
        })
      }
    }
    .width('100%')
    .padding(14)
    .backgroundColor(this.palette.surface)
    .borderRadius(18)
    .border({ width: 0.5, color: this.palette.border })
  }

  @Builder
  renderThisDeviceDiagRow() {
    this.renderDiagRow(this.thisDevicePresentation(), true)
  }

  @Builder
  renderRelayDiagRow() {
    this.renderDiagRow(this.relayPresentation(), false)
  }

  @Builder
  renderHerDiagRow() {
    this.renderDiagRow(this.herPresentation(), false)
  }

  @Builder
  renderMachineDiagRow(m: MachineDto, showDivider: boolean) {
    Column() {
      Column({ space: 8 }) {
        Row({ space: 12 }) {
          EnvironmentBadgeView({
            platform: m.platform,
            machineName: m.name,
            online: m.online,
            sizeVp: 34,
            tiled: true,
            showDot: true,
            isDark: this.palette.isDark,
          })

          Column({ space: 2 }) {
            Row({ space: 5 }) {
              Text(this.machineTunnelPresentation(m).title)
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
              if (this.isTrustedDeviceMachine(m.machineId)) {
                TrustedShieldGlyphView({
                  sizeVp: 14,
                  color: this.palette.success,
                  checkColor: '#FFFFFF',
                })
              }
            }
            Text(this.machineTunnelPresentation(m).subtitle)
              .fontSize(12)
              .fontFeature('"tnum" 1')
              .fontColor(this.palette.inkSecondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)

          Row({ space: 5 }) {
            if (this.machineTunnelPresentation(m).statusSymbol.length > 0) {
              HermeshSymbol({
                name: this.machineTunnelPresentation(m).statusSymbol,
                sizeVp: 13,
                color: this.machineTunnelPresentation(m).colorHex,
              })
            }
            Text(this.machineTunnelPresentation(m).badge)
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontFeature('"tnum" 1')
              .fontColor(this.machineTunnelPresentation(m).colorHex)
          }
          .backgroundColor(this.machineTunnelPresentation(m).softBgHex)
          .borderRadius(999)
          .padding({ left: 9, right: 10, top: 4, bottom: 4 })
          .alignItems(VerticalAlign.Center)
        }
        .width('100%')

        if (this.machineTunnelPresentation(m).errorText.length > 0) {
          Text(this.machineTunnelPresentation(m).errorText)
            .fontSize(12)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
            .copyOption(CopyOptions.LocalDevice)
            .width('100%')
            .padding({ left: 10, right: 10, top: 6, bottom: 6 })
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(8)
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 12 })
      .alignItems(HorizontalAlign.Start)

      if (showDivider) {
        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: 62 })
      }
    }
    .width('100%')
  }

  @Builder
  renderDiagRow(p: DiagnosticPresentation, showDivider: boolean) {
    Column() {
      Column({ space: 8 }) {
        Row({ space: 12 }) {
          Stack({ alignContent: Alignment.Center }) {
            if (p.symbol === '__her_cat__') {
              HerSmallCatView({
                sizeVp: 20,
                filled: true,
              })
            } else {
              HermeshSymbol({
                name: p.symbol,
                sizeVp: 17,
                color: p.iconColorHex,
                strokeWidth: 1.9,
              })
            }
          }
          .width(32)
          .height(32)
          .borderRadius(9)
          .backgroundColor(p.iconBgHex)

          Column({ space: 2 }) {
            Text(p.title)
              .fontSize(14.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            Text(p.subtitle)
              .fontSize(12)
              .fontFeature('"tnum" 1')
              .fontColor(this.palette.inkSecondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)

          Row({ space: 5 }) {
            if (p.statusSymbol.length > 0) {
              HermeshSymbol({
                name: p.statusSymbol,
                sizeVp: 13,
                color: p.colorHex,
              })
            }
            Text(p.badge)
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontFeature('"tnum" 1')
              .fontColor(p.colorHex)
          }
          .backgroundColor(p.softBgHex)
          .borderRadius(999)
          .padding({ left: 9, right: 10, top: 4, bottom: 4 })
          .alignItems(VerticalAlign.Center)
        }
        .width('100%')

        if (p.errorText.length > 0) {
          Text(p.errorText)
            .fontSize(12)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
            .copyOption(CopyOptions.LocalDevice)
            .width('100%')
            .padding({ left: 10, right: 10, top: 6, bottom: 6 })
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(8)
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 12 })
      .alignItems(HorizontalAlign.Start)

      if (showDivider) {
        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: 60 })
      }
    }
    .width('100%')
  }
}

// ----------------------------------------------------------------------------
// Route 1.8: Erase (Two-Step Account Wipe with Live 1s Checklist Poll)
// ----------------------------------------------------------------------------

@Component
struct TwoStepEraseRoutePane {
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State eraseItems: Array<EraseItemDto> = [];
  @State itemsLoaded: boolean = false;
  @State eraseAccount: string = '';
  @State typedConfirm: string = '';
  @State eraseId: string = '';
  @State working: boolean = false;
  @State errorText: string = '';

  private unmounted: boolean = false;
  private pollTimerId: number = -1;

  aboutToAppear(): void {
    this.unmounted = false;
    this.loadInitialTargets();
  }

  aboutToDisappear(): void {
    this.unmounted = true;
    AppStore.instance.eraseInProgress = false;
    if (this.pollTimerId >= 0) {
      clearTimeout(this.pollTimerId);
      this.pollTimerId = -1;
    }
  }

  private async loadInitialTargets(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    try {
      const res = await eng.loadEraseStatus('');
      if (this.unmounted) return;
      this.eraseItems = res.items;
      this.eraseAccount = res.account;
      this.itemsLoaded = true;
    } catch (err) {
      if (!this.unmounted) {
        this.errorText = err instanceof Error ? err.message : String(err);
      }
    }
  }

  private relayHostPort(): string {
    const hp = extractUrlHostWithPort(this.world.status.relayUrl);
    return hp.length > 0 ? hp : this.world.status.relayUrl;
  }

  private expectedConfirmation(): string {
    if (this.world.status.hosted && this.eraseAccount.length > 0) {
      return this.eraseAccount;
    }
    if (this.world.status.hosted && this.world.status.account.length > 0) {
      return this.world.status.account;
    }
    return this.relayHostPort();
  }

  private confirmationMatches(): boolean {
    const exp = this.expectedConfirmation().trim().toLowerCase();
    return exp.length > 0 && this.typedConfirm.trim().toLowerCase() === exp;
  }

  private itemsOfKind(kind: string): Array<EraseItemDto> {
    const out: Array<EraseItemDto> = [];
    for (let i = 0; i < this.eraseItems.length; i++) {
      if (this.eraseItems[i].kind === kind) {
        out.push(this.eraseItems[i]);
      }
    }
    return out;
  }

  private eraseItemDisplayName(it: EraseItemDto): string {
    if (it.thisDevice) return L('This phone');
    const base = it.kind === 'agent' ? codingAgentTitle(it.name) : it.name;
    if (it.online || it.kind === 'agent') return base;
    return L('%@ (offline)', base);
  }

  private joinedNamesOfKind(kind: string): string {
    const list = this.itemsOfKind(kind);
    const names: Array<string> = [];
    for (let i = 0; i < list.length; i++) {
      names.push(this.eraseItemDisplayName(list[i]));
    }
    return names.join(', ');
  }

  private sortedProgressItems(): Array<EraseItemDto> {
    const remotes: Array<EraseItemDto> = [];
    const selfItems: Array<EraseItemDto> = [];
    for (let i = 0; i < this.eraseItems.length; i++) {
      if (this.eraseItems[i].thisDevice) {
        selfItems.push(this.eraseItems[i]);
      } else {
        remotes.push(this.eraseItems[i]);
      }
    }
    return remotes.concat(selfItems);
  }

  private waitOneSecond(): Promise<void> {
    return new Promise<void>((resolve: () => void) => {
      this.pollTimerId = setTimeout(() => {
        this.pollTimerId = -1;
        resolve();
      }, 1000);
    });
  }

  private async startTwoStepWipe(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.working || !this.confirmationMatches()) return;
    this.working = true;
    this.errorText = '';
    AppStore.instance.eraseInProgress = true;
    triggerLightHaptic();
    try {
      AppStore.instance.expectInAppSigning();
      const id = await eng.startTwoStepErase();
      if (this.unmounted) return;
      this.eraseId = id;
      const startMs = Date.now();
      while (!this.unmounted) {
        try {
          const st = await eng.loadEraseStatus(id);
          if (this.unmounted) return;
          this.eraseItems = st.items;
          if (st.allOnlineAcked) {
            break;
          }
        } catch {
          // Continue polling up to 15s timeout
        }
        if (Date.now() - startMs >= 15000) {
          break;
        }
        await this.waitOneSecond();
      }
      if (!this.unmounted) {
        await this.finishSecondStep();
      }
    } catch (err) {
      AppStore.instance.eraseInProgress = false;
      if (!this.unmounted) {
        this.errorText = err instanceof Error ? err.message : String(err);
      }
    } finally {
      if (!this.unmounted) {
        this.working = false;
      }
    }
  }

  private async finishSecondStep(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    this.working = true;
    this.errorText = '';
    AppStore.instance.eraseInProgress = true;
    try {
      AppStore.instance.expectInAppSigning();
      await eng.finishTwoStepErase();
      this.working = false;
      AppStore.instance.eraseInProgress = false;
      AppStore.instance.routeStack = [];
      AppStore.instance.selectedSessionId = '';
      AppStore.instance.rootSessionId = '';
      AppStore.instance.rootMachineId = '';
      AppStore.instance.closeAccountSettings();
    } catch (err) {
      AppStore.instance.eraseInProgress = false;
      const msg = err instanceof Error ? err.message : String(err);
      if (!this.unmounted) {
        this.working = false;
        this.errorText = L('This iPhone couldn’t erase itself: %@', msg);
      }
    }
  }

  build() {
    Column() {
      if (AppStore.instance.accountSheetOpen) {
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
      }

      // Header (Back button hidden while erase is in progress)
      Row() {
        if (this.eraseId.length === 0 && !this.working && !AppStore.instance.eraseInProgress) {
          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'chevron.left',
              sizeVp: 17,
              color: this.palette.ink,
              strokeWidth: 2.0,
            })
          }
          .width(36)
          .height(36)
          .borderRadius(18)
          .backgroundColor(this.palette.surfaceElevated)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.popRoute();
          })
        } else {
          Row().width(36).height(36)
        }

        Text(L('Erase Everything'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
          .layoutWeight(1)

        Row().width(36).height(36)
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: AppStore.instance.accountSheetOpen ? 6 : 12, bottom: 10 })
      .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })

      Scroll() {
        if (this.eraseId.length === 0) {
          this.renderConfirmationPhase()
        } else {
          this.renderLiveProgressPhase()
        }
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.Top)
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderConfirmationPhase() {
    Column({ space: 20 }) {
      // 1. Erases Section
      Column({ space: 6 }) {
        Text(L('Erases'))
          .fontSize(12.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 12 })

        Column() {
          if (this.itemsOfKind('device').length > 0) {
            this.renderEraseTargetGroup(
              'device',
              L('Trusted Devices'),
              L(
                'Signed out; their owner keys, sessions and settings erased, and, for one that also runs tasks, its projects list and worktrees'
              )
            )
          }
          if (this.itemsOfKind('machine').length > 0) {
            this.renderEraseTargetGroup(
              'machine',
              L('Machines'),
              L('Unpaired; their projects lists, sessions and the worktrees Hermesh made erased')
            )
          }
          if (this.itemsOfKind('agent').length > 0) {
            this.renderEraseTargetGroup(
              'agent',
              L('Agents'),
              L('Disconnected; their pairing on their own computers erased')
            )
          }

          Column({ space: 3 }) {
            Text(
              this.world.status.hosted
                ? L(
                    'Data on %@',
                    extractUrlHost(this.world.status.consoleUrl).length > 0
                      ? extractUrlHost(this.world.status.consoleUrl)
                      : this.relayHostPort()
                  )
                : L('Your Server · %@', this.relayHostPort())
            )
              .fontSize(14.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
            Text(
              this.world.status.hosted
                ? L('Messages, new-message alerts and connection approvals; every browser signed out')
                : L('Back to unclaimed, with a new claim code')
            )
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
          }
          .width('100%')
          .padding(14)
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .border({ width: 0.5, color: this.palette.border })

        Text(L('Hermesh on all your devices goes back to how it was when first installed.'))
          .fontSize(12)
          .fontColor(this.palette.inkTertiary)
          .padding({ left: 12, right: 12 })
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)

      // 2. Stays Section
      Column({ space: 6 }) {
        Text(L('Stays'))
          .fontSize(12.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 12 })

        Column({ space: 10 }) {
          Text(L('Your project directories and repositories, branches included'))
            .fontSize(13.5)
            .fontColor(this.palette.inkSecondary)
          Text(L('Worktrees with uncommitted changes: moved aside and kept, and you’re told where'))
            .fontSize(13.5)
            .fontColor(this.palette.inkSecondary)
          if (this.world.status.hosted) {
            Text(L('Your account: sign in with it again for a fresh start'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
          }
          Text(L('What offline devices hold, until each is reset'))
            .fontSize(13.5)
            .fontColor(this.palette.inkSecondary)
        }
        .width('100%')
        .padding(14)
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .border({ width: 0.5, color: this.palette.border })
        .alignItems(HorizontalAlign.Start)
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)

      // 3. Confirmation Input
      Column({ space: 6 }) {
        TextInput({ text: this.typedConfirm, placeholder: this.expectedConfirmation() })
          .height(46)
          .fontSize(14.5)
          .fontColor(this.palette.ink)
          .placeholderColor(this.palette.inkTertiary)
          .placeholderFont({ size: 14.5, family: 'sans-serif' })
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })
          .onChange((v: string) => {
            this.typedConfirm = v;
          })

        Text(L('This can’t be undone. Type %@ to confirm.', this.expectedConfirmation()))
          .fontSize(12)
          .fontColor(this.palette.inkTertiary)
          .padding({ left: 12, right: 12 })
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)

      // 4. Destructive Erase Button
      Button(this.working ? L('Erasing…') : L('Erase Everything'))
        .width('100%')
        .height(46)
        .fontSize(15)
        .fontWeight(FontWeight.Medium)
        .backgroundColor(this.palette.danger)
        .fontColor('#FFFFFF')
        .borderRadius(23)
        .enabled(this.confirmationMatches() && this.itemsLoaded && !this.working)
        .opacity(this.confirmationMatches() && this.itemsLoaded && !this.working ? 1.0 : 0.42)
        .onClick(() => {
          this.startTwoStepWipe();
        })

      if (this.errorText.length > 0) {
        Text(this.errorText)
          .fontSize(12.5)
          .fontColor(this.palette.danger)
      }
    }
    .width('100%')
    .padding({ left: 16, right: 16, top: 16, bottom: 28 })
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderEraseTargetGroup(kind: string, title: string, desc: string) {
    Column() {
      Column({ space: 3 }) {
        Text(title)
          .fontSize(14.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
        Text(this.joinedNamesOfKind(kind))
          .fontSize(13.5)
          .fontColor(this.palette.ink)
        Text(desc)
          .fontSize(12)
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')
      .padding(14)
      .alignItems(HorizontalAlign.Start)

      Row() {
        Row()
          .width('100%')
          .height(0.5)
          .backgroundColor(this.palette.separator)
      }
      .width('100%')
      .padding({ left: 14 })
    }
    .width('100%')
  }

  @Builder
  renderLiveProgressPhase() {
    Column({ space: 14 }) {
      Text(L('Erasing…'))
        .fontSize(12.5)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.palette.inkSecondary)
        .padding({ left: 12 })

      Column() {
        ForEach(
          this.sortedProgressItems(),
          (it: EraseItemDto, idx: number) => {
            this.renderProgressRow(it, idx < this.sortedProgressItems().length - 1)
          },
          (it: EraseItemDto, idx: number) =>
            `er-p-${idx}-${this.sortedProgressItems().length}-${it.kind}-${it.name}-${it.thisDevice}-${it.done}-${it.online}`
        )
      }
      .width('100%')
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })

      Text(L('Those online erase now; reset or pair the others again when you next use them.'))
        .fontSize(12.5)
        .fontColor(this.palette.inkSecondary)
        .padding({ left: 12, right: 12 })

      if (this.errorText.length > 0) {
        Text(this.errorText)
          .fontSize(13)
          .fontColor(this.palette.danger)
          .padding({ left: 12, right: 12 })

        Button(L('Try Again'))
          .width('100%')
          .height(46)
          .fontSize(15)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.danger)
          .fontColor('#FFFFFF')
          .borderRadius(23)
          .onClick(() => {
            triggerLightHaptic();
            this.finishSecondStep();
          })
      }
    }
    .width('100%')
    .padding({ left: 16, right: 16, top: 16, bottom: 28 })
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderProgressRow(it: EraseItemDto, showDivider: boolean) {
    Column() {
      Row({ space: 10 }) {
        Text(it.thisDevice ? L('This phone') : it.kind === 'agent' ? codingAgentTitle(it.name) : it.name)
          .fontSize(14.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
          .layoutWeight(1)

        if (it.done) {
          Row({ space: 5 }) {
            HermeshSymbol({
              name: 'checkmark',
              sizeVp: 14,
              color: this.palette.success,
              strokeWidth: 2.2,
            })
            Text(it.kind === 'agent' ? L('Disconnected') : L('Erased'))
              .fontSize(13)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.success)
          }
          .alignItems(VerticalAlign.Center)
        } else if (it.thisDevice || it.online) {
          Row({ space: 6 }) {
            MovingMarkView({
              sizeVp: 15,
              motion: 'pulse',
              isDark: this.palette.isDark,
            })
            Text(it.thisDevice ? L('Last') : L('Erasing'))
              .fontSize(13)
              .fontColor(this.palette.inkSecondary)
          }
          .alignItems(VerticalAlign.Center)
        } else {
          Text(
            it.kind === 'agent'
              ? L('Signs in again when next used')
              : it.kind === 'machine'
                ? L('To pair again when next online')
                : L('Offers a reset when next opened')
          )
            .fontSize(12)
            .fontColor(this.palette.inkTertiary)
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 13, bottom: 13 })

      if (showDivider) {
        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: 16 })
      }
    }
    .width('100%')
  }
}

// ============================================================================
// 2. EXPORTED: ManagementSheetDispatcherView (All 11 Management Sheets)
// ============================================================================

@Component
export struct ManagementSheetDispatcherView {
  @Prop sheet: AppSheetEntry = createSheetEntry('AddMachine');
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  build() {
    Column() {
      if (this.sheet.kind === 'AddMachine') {
        AddMachineSheetPane({
          world: this.world,
          palette: this.palette,
        })
      } else if (this.sheet.kind === 'EnterCode') {
        EnterPairingCodeSheetPane({
          world: this.world,
          palette: this.palette,
        })
      } else if (this.sheet.kind === 'Scan') {
        ScanPairingQrSheetPane({
          palette: this.palette,
        })
      } else if (this.sheet.kind === 'AddDevice') {
        AddTrustedDeviceSheetPane({
          world: this.world,
          palette: this.palette,
        })
      } else if (this.sheet.kind === 'AddProject') {
        AddProjectSheetPane({
          sheet: this.sheet,
          world: this.world,
          palette: this.palette,
        })
      } else if (this.sheet.kind === 'AddGroup') {
        AddProjectGroupSheetPane({
          sheet: this.sheet,
          world: this.world,
          palette: this.palette,
        })
      } else if (this.sheet.kind === 'Scope') {
        GrantScopeSheetPane({
          sheet: this.sheet,
          world: this.world,
          palette: this.palette,
        })
      } else if (this.sheet.kind === 'Renew') {
        RenewGrantSheetPane({
          sheet: this.sheet,
          world: this.world,
          palette: this.palette,
        })
      } else if (this.sheet.kind === 'Wake') {
        ClientWakeSheetPane({
          sheet: this.sheet,
          world: this.world,
          palette: this.palette,
        })
      } else if (this.sheet.kind === 'ConnectAgent') {
        ConnectAgentSheetPane({
          sheet: this.sheet,
          world: this.world,
          palette: this.palette,
        })
      } else if (this.sheet.kind === 'McpOn') {
        McpOnDisclosureSheetPane({
          sheet: this.sheet,
          world: this.world,
          palette: this.palette,
        })
      }
    }
    .width('100%')
    .height(isFullHeightManagementSheet(this.sheet.kind) ? '100%' : 'auto')
    .backgroundColor(this.palette.bg)
  }
}

// ----------------------------------------------------------------------------
// Sheet 2.1: AddMachine
// ----------------------------------------------------------------------------

@Component
struct AddMachineSheetPane {
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State osKind: string = 'mac'; // 'mac' | 'windows' | 'linux'
  @State preferApp: boolean = true;
  @State forThisDevice: boolean = false;

  private isViaApp(): boolean {
    return this.preferApp && this.osKind !== 'linux';
  }

  private usesQrScanFlow(): boolean {
    return !this.isViaApp() && this.world.status.hosted && !this.forThisDevice;
  }

  private activeInstallCommand(): string {
    const isWin = this.osKind === 'windows';
    if (this.usesQrScanFlow()) {
      return isWin ? `irm ${INSTALL_WIN_SCRIPT_URL} | iex` : INSTALL_UNIX_CMD;
    }
    const addr = this.world.status.connectAddress;
    if (isWin) {
      return `& ([scriptblock]::Create((irm ${INSTALL_WIN_SCRIPT_URL}))) ${addr}`;
    }
    return `${INSTALL_UNIX_CMD} -s -- ${addr}`;
  }

  private commandFooterNote(): string {
    if (this.usesQrScanFlow()) {
      return this.osKind === 'windows'
        ? L('In PowerShell, as the user you code as. It shows a code.')
        : L('As the user you code as. It shows a code.');
    }
    if (this.forThisDevice) {
      return L('With nothing to scan: its request comes here by itself. Compare the verification code.');
    }
    return this.osKind === 'windows'
      ? L(
          'In PowerShell, as the user you code as on that PC (Windows 10 or later). It installs Hermesh, runs it in the background, and shows a verification code.'
        )
      : L(
          'As the user you code as on that machine. It installs Hermesh, runs it in the background, and shows a verification code.'
        );
  }

  private pendingMachinePairing(): PairingDto | null {
    for (let i = 0; i < this.world.pairings.length; i++) {
      const p = this.world.pairings[i];
      if (p.kind === 'machine' || p.kind === 'device') {
        return p;
      }
    }
    return null;
  }

  private pendingMachinePairingTitle(): string {
    const p = this.pendingMachinePairing();
    return p !== null ? pairingRequestTitle(p) : '';
  }

  private openPendingMachinePairing(): void {
    const p = this.pendingMachinePairing();
    if (p !== null) {
      AppStore.instance.openSheet(createSheetEntry('Pairing', p.code));
    }
  }

  private selectInstallMode(viaApp: boolean): void {
    if (viaApp && this.osKind === 'linux') {
      return;
    }
    triggerLightHaptic();
    this.preferApp = viaApp;
    this.forThisDevice = false;
  }

  private codeCardDisplayText(kind: string): string {
    if (kind === 'download') return DOWNLOAD_HOST_PATH;
    if (kind === 'connect') return this.world.status.connectAddress;
    return this.activeInstallCommand();
  }

  private codeCardCopyValue(kind: string): string {
    if (kind === 'download') return `https://${DOWNLOAD_HOST_PATH}`;
    if (kind === 'connect') return this.world.status.connectAddress;
    return this.activeInstallCommand();
  }

  private osSymbolForTag(tag: string): string {
    if (tag === 'windows') return 'desktopcomputer';
    if (tag === 'linux') return 'terminal';
    return 'laptopcomputer';
  }

  build() {
    Column() {
      // Top Drag Grabber Pill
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

      // Header
      Row() {
        Row().width(30).height(30)
        Text(L('Add a Machine'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
          .layoutWeight(1)
        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'xmark',
            sizeVp: 14,
            color: this.palette.inkSecondary,
            strokeWidth: 2.1,
          })
        }
        .width(30)
        .height(30)
        .borderRadius(15)
        .backgroundColor(this.palette.surfaceElevated)
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.closeSheet();
        })
      }
      .width('100%')
      .padding({ left: 20, right: 20, top: 8, bottom: 10 })

      Scroll() {
        Column({ space: 14 }) {
          // OS Selector Tiles (Mac / Windows / Linux)
          Row({ space: 10 }) {
            this.renderOsTile('mac', 'Mac')
            this.renderOsTile('windows', 'Windows')
            this.renderOsTile('linux', 'Linux')
          }
          .width('100%')

          // Install Mode Segmented Toggle
          Row({ space: 4 }) {
            this.renderModeTab(true, L('Install the App'))
            this.renderModeTab(false, L('Terminal Command'))
          }
          .width('100%')
          .padding(3)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(11)

          Text(
            this.osKind === 'linux'
              ? `${L('Linux has no app: install it with the command.')} ${L('Agents use Claude Code and Codex on it.')}`
              : L('Agents use Claude Code and Codex on it.')
          )
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)

          // Numbered Steps Card
          Column({ space: 16 }) {
            if (this.isViaApp()) {
              this.renderStepHeader(
                '1',
                this.osKind === 'windows' ? L('On that PC, open') : L('On that Mac, open')
              )
              this.renderCopyCodeCard('download')

              if (this.world.status.hosted) {
                this.renderStepHeader('2', L('Install it, open it, and sign in with the same account'))
              } else {
                this.renderStepHeader('2', L('Install it, open it, and join'))
                if (this.world.status.connectAddress.length > 0) {
                  this.renderCopyCodeCard('connect')
                }
              }
            } else {
              this.renderStepHeader('1', L('On that machine, run'))
              this.renderCopyCodeCard('install')
              Text(this.commandFooterNote())
                .fontSize(12)
                .fontColor(this.palette.inkSecondary)

              if (this.usesQrScanFlow()) {
                this.renderStepHeader('2', L('Scan the code it shows'))
              } else {
                this.renderStepHeader('2', L('Approve it here'))
              }
            }
          }
          .width('100%')
          .padding(16)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })
          .alignItems(HorizontalAlign.Start)

          // Primary Scan QR & Enter Pairing Code Actions
          Button({ type: ButtonType.Capsule }) {
            Row({ space: 8 }) {
              HermeshSymbol({
                name: 'qrcode.viewfinder',
                sizeVp: 17,
                color: '#FFFFFF',
                strokeWidth: 1.9,
              })
              Text(L('Scan the QR Code'))
                .fontSize(15)
                .fontWeight(FontWeight.Medium)
                .fontColor('#FFFFFF')
            }
            .alignItems(VerticalAlign.Center)
          }
          .width('100%')
          .height(46)
          .backgroundColor(this.palette.brandAccent)
          .borderRadius(23)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.scanAndRouteQr();
          })

          Button({ type: ButtonType.Capsule }) {
            Row({ space: 8 }) {
              HermeshSymbol({
                name: 'keyboard',
                sizeVp: 16,
                color: this.palette.ink,
              })
              Text(L('Enter a Pairing Code…'))
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
            }
            .alignItems(VerticalAlign.Center)
          }
          .width('100%')
          .height(44)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(22)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.openSheet(createSheetEntry('EnterCode'));
          })

          // Live Incoming Machine Pairing Banner or Waiting Line
          if (this.pendingMachinePairing() !== null) {
            this.renderLivePairingButton()
          } else {
            Row({ space: 8 }) {
              MovingMarkView({
                sizeVp: 18,
                motion: 'wait',
                isDark: this.palette.isDark,
              })
              Text(L('Waiting for that machine to connect…'))
                .fontSize(12.5)
                .fontColor(this.palette.inkSecondary)
            }
            .width('100%')
            .justifyContent(FlexAlign.Center)
          }
        }
        .width('100%')
        .padding({ left: 20, right: 20, top: 6, bottom: 20 })
      }
      .width('100%')
      .constraintSize({ maxHeight: 540 })
      .align(Alignment.Top)
    }
    .width('100%')
  }

  @Builder
  renderOsTile(tag: string, label: string) {
    Column({ space: 7 }) {
      HermeshSymbol({
        name: this.osSymbolForTag(tag),
        sizeVp: 22,
        color: this.osKind === tag ? this.palette.brandAccent : this.palette.inkSecondary,
      })
      Text(label)
        .fontSize(13)
        .fontWeight(this.osKind === tag ? FontWeight.Medium : FontWeight.Regular)
        .fontColor(this.osKind === tag ? this.palette.ink : this.palette.inkSecondary)
    }
    .layoutWeight(1)
    .height(72)
    .justifyContent(FlexAlign.Center)
    .backgroundColor(this.osKind === tag ? this.palette.surface : this.palette.surfaceElevated)
    .borderRadius(18)
    .border({
      width: this.osKind === tag ? 1.5 : 0.5,
      color: this.osKind === tag ? this.palette.brandAccent : this.palette.border,
    })
    .onClick(() => {
      triggerLightHaptic();
      this.osKind = tag;
      this.forThisDevice = false;
    })
  }

  @Builder
  renderModeTab(isAppTab: boolean, label: string) {
    Column() {
      Text(label)
        .fontSize(12.5)
        .fontWeight(this.isViaApp() === isAppTab ? FontWeight.Medium : FontWeight.Medium)
        .fontColor(
          isAppTab && this.osKind === 'linux'
            ? this.palette.inkTertiary
            : this.isViaApp() === isAppTab
              ? this.palette.ink
              : this.palette.inkSecondary
        )
    }
    .layoutWeight(1)
    .height(34)
    .justifyContent(FlexAlign.Center)
    .backgroundColor(this.isViaApp() === isAppTab ? this.palette.surface : 'transparent')
    .borderRadius(8)
    .onClick(() => {
      this.selectInstallMode(isAppTab);
    })
  }

  @Builder
  renderStepHeader(numStr: string, title: string) {
    Row({ space: 10 }) {
      Column() {
        Text(numStr)
          .fontSize(11.5)
          .fontWeight(FontWeight.Medium)
          .fontFeature('"tnum" 1')
          .fontColor(this.palette.inkSecondary)
      }
      .width(22)
      .height(22)
      .borderRadius(11)
      .backgroundColor(this.palette.surfaceElevated)
      .justifyContent(FlexAlign.Center)

      Text(title)
        .fontSize(14)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.palette.ink)
        .layoutWeight(1)
    }
    .width('100%')
  }

  @Builder
  renderCopyCodeCard(kind: string) {
    Row({ space: 10 }) {
      Text(this.codeCardDisplayText(kind))
        .fontFamily('monospace')
        .fontSize(12)
        .fontColor(this.palette.ink)
        .copyOption(CopyOptions.LocalDevice)
        .layoutWeight(1)

      Row({ space: 5 }) {
        HermeshSymbol({
          name: 'doc.on.doc',
          sizeVp: 13,
          color: this.palette.ink,
        })
        Text(L('Copy'))
          .fontSize(12)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
      }
      .height(30)
      .padding({ left: 10, right: 12 })
      .backgroundColor(this.palette.surfaceElevated)
      .borderRadius(15)
      .alignItems(VerticalAlign.Center)
      .onClick(() => {
        triggerLightHaptic();
        copyTextToClipboard(this.codeCardCopyValue(kind));
        AppStore.instance.showToast(L('Copied'));
      })
    }
    .width('100%')
    .padding(12)
    .backgroundColor(this.palette.surfaceCode)
    .borderRadius(12)
  }

  @Builder
  renderLivePairingButton() {
    Button(this.pendingMachinePairingTitle())
      .width('100%')
      .height(44)
      .fontSize(13.5)
      .fontWeight(FontWeight.Medium)
      .backgroundColor(this.palette.successSoft)
      .fontColor(this.palette.success)
      .borderRadius(22)
      .onClick(() => {
        triggerLightHaptic();
        this.openPendingMachinePairing();
      })
  }
}

// ----------------------------------------------------------------------------
// Sheet 2.2: EnterCode
// ----------------------------------------------------------------------------

@Component
struct EnterPairingCodeSheetPane {
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State codeInput: string = '';
  @State busy: boolean = false;
  @State errorText: string = '';

  aboutToAppear(): void {
    if (AppStore.instance.isDemo && this.codeInput.length === 0 && this.world.pairings.length > 0) {
      this.codeInput = this.world.pairings[0].code;
    }
  }

  private async lookupCode(): Promise<void> {
    const clean = this.codeInput.trim().toUpperCase();
    const eng = AppStore.instance.getEngine();
    if (clean.length === 0 || eng === null || this.busy) return;
    this.busy = true;
    this.errorText = '';
    triggerLightHaptic();
    try {
      const p = await eng.lookupPairingCode(clean);
      AppStore.instance.openSheet(createSheetEntry('Pairing', p.code));
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
    } finally {
      this.busy = false;
    }
  }

  build() {
    Column({ space: 16 }) {
      // Top Drag Grabber Pill
      Row() {
        Row()
          .width(36)
          .height(4)
          .borderRadius(2)
          .backgroundColor(this.palette.border)
      }
      .width('100%')
      .padding({ top: 8 })
      .justifyContent(FlexAlign.Center)

      Row() {
        Row() {
          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: this.palette.inkSecondary,
              strokeWidth: 2.1,
            })
          }
          .width(30)
          .height(30)
          .borderRadius(15)
          .backgroundColor(this.palette.surfaceElevated)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.closeSheet();
          })
        }
        .width(78)

        Text(L('Enter a Pairing Code'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
          .layoutWeight(1)

        Row() {
          Button(this.busy ? L('Finding…') : L('Find'))
            .height(30)
            .padding({ left: 14, right: 14 })
            .fontSize(13.5)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(15)
            .enabled(!this.busy && this.codeInput.trim().length > 0)
            .opacity(!this.busy && this.codeInput.trim().length > 0 ? 1.0 : 0.42)
            .onClick(() => {
              this.lookupCode();
            })
        }
        .width(78)
        .justifyContent(FlexAlign.End)
      }
      .width('100%')

      TextInput({ text: this.codeInput, placeholder: L('Pairing code') })
        .height(48)
        .fontFamily(this.codeInput.length > 0 ? 'monospace' : 'sans-serif')
        .fontSize(16)
        .fontWeight(this.codeInput.length > 0 ? FontWeight.Medium : FontWeight.Regular)
        .fontColor(this.palette.ink)
        .placeholderColor(this.palette.inkTertiary)
        .placeholderFont({ size: 15.5, family: 'sans-serif' })
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .border({ width: 0.5, color: this.palette.border })
        .onChange((v: string) => {
          const up = v.toUpperCase();
          if (up !== this.codeInput) {
            this.codeInput = up;
          }
          this.errorText = '';
        })
        .onSubmit(() => {
          this.lookupCode();
        })

      if (this.errorText.length > 0) {
        Text(this.errorText)
          .fontSize(12.5)
          .fontColor(this.palette.danger)
      } else if (AppStore.instance.isDemo) {
        Text(L('A sample code is filled in. Tap Find to try approving a simulated machine.'))
          .fontSize(12.5)
          .fontColor(this.palette.inkSecondary)
      } else {
        Text(L('The code a machine or agent shows in its terminal. Its request then opens here, to approve.'))
          .fontSize(12.5)
          .fontColor(this.palette.inkSecondary)
      }
    }
    .width('100%')
    .padding({ left: 20, right: 20, top: 2, bottom: 24 })
    .alignItems(HorizontalAlign.Start)
  }
}

// ----------------------------------------------------------------------------
// Sheet 2.3: Scan (Launches @kit.ScanKit QR Scanner on Mount + Fallback)
// ----------------------------------------------------------------------------

@Component
struct ScanPairingQrSheetPane {
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State scanning: boolean = false;

  aboutToAppear(): void {
    this.launchScanner();
  }

  private async launchScanner(): Promise<void> {
    if (this.scanning) return;
    this.scanning = true;
    try {
      await AppStore.instance.scanAndRouteQr();
    } finally {
      this.scanning = false;
    }
  }

  build() {
    Column({ space: 16 }) {
      // Top Drag Grabber Pill
      Row() {
        Row()
          .width(36)
          .height(4)
          .borderRadius(2)
          .backgroundColor(this.palette.border)
      }
      .width('100%')
      .padding({ top: 8 })
      .justifyContent(FlexAlign.Center)

      Row() {
        Row().width(30).height(30)
        Text(L('Scan the Code'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
          .layoutWeight(1)
        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'xmark',
            sizeVp: 14,
            color: this.palette.inkSecondary,
            strokeWidth: 2.1,
          })
        }
        .width(30)
        .height(30)
        .borderRadius(15)
        .backgroundColor(this.palette.surfaceElevated)
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.closeSheet();
        })
      }
      .width('100%')

      Stack({ alignContent: Alignment.Center }) {
        HermeshSymbol({
          name: 'qrcode.viewfinder',
          sizeVp: 26,
          color: this.palette.brandAccent,
          strokeWidth: 1.9,
        })
      }
      .width(56)
      .height(56)
      .borderRadius(18)
      .backgroundColor(this.palette.brandAccentSoft)

      Text(L('Point the camera at the code in the terminal.'))
        .fontSize(14)
        .fontColor(this.palette.inkSecondary)
        .textAlign(TextAlign.Center)

      Button(L('Scan the QR Code'))
        .width('100%')
        .height(46)
        .fontSize(15)
        .fontWeight(FontWeight.Medium)
        .backgroundColor(this.palette.brandAccent)
        .fontColor('#FFFFFF')
        .borderRadius(23)
        .enabled(!this.scanning)
        .opacity(!this.scanning ? 1.0 : 0.42)
        .onClick(() => {
          triggerLightHaptic();
          this.launchScanner();
        })

      Button(L('Enter the Pairing Code…'))
        .width('100%')
        .height(44)
        .fontSize(14.5)
        .fontWeight(FontWeight.Medium)
        .backgroundColor(this.palette.surfaceElevated)
        .fontColor(this.palette.ink)
        .borderRadius(22)
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.openSheet(createSheetEntry('EnterCode'));
        })
    }
    .width('100%')
    .padding({ left: 20, right: 20, top: 2, bottom: 24 })
    .alignItems(HorizontalAlign.Center)
  }
}

// ----------------------------------------------------------------------------
// Sheet 2.4: AddDevice (createJoinInviteUrl + generateQrPixelMap + Live Pairing)
// ----------------------------------------------------------------------------

@Component
struct AddTrustedDeviceSheetPane {
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State inviteUrl: string = '';
  @State qrPixelMap: image.PixelMap | null = null;
  @State loadingInvite: boolean = true;
  @State errorText: string = '';

  private unmounted: boolean = false;

  aboutToAppear(): void {
    this.unmounted = false;
    this.generateJoinInviteAndQr();
  }

  aboutToDisappear(): void {
    this.unmounted = true;
  }

  private async generateJoinInviteAndQr(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      this.loadingInvite = false;
      return;
    }
    this.loadingInvite = true;
    this.errorText = '';
    try {
      const url = await eng.createJoinInviteUrl('HUAWEI HarmonyOS');
      if (this.unmounted) return;
      this.inviteUrl = url;
      const pm = await AppStore.instance.generateQrPixelMap(url, 480);
      if (this.unmounted) return;
      this.qrPixelMap = pm;
    } catch (err) {
      if (!this.unmounted) {
        this.errorText = err instanceof Error ? err.message : String(err);
      }
    } finally {
      if (!this.unmounted) {
        this.loadingInvite = false;
      }
    }
  }

  private incomingDevicePairing(): PairingDto | null {
    for (let i = 0; i < this.world.pairings.length; i++) {
      if (this.world.pairings[i].kind === 'device') {
        return this.world.pairings[i];
      }
    }
    return null;
  }

  private incomingDevicePairingTitle(): string {
    const p = this.incomingDevicePairing();
    return p !== null ? pairingRequestTitle(p) : '';
  }

  private openIncomingDevicePairing(): void {
    const p = this.incomingDevicePairing();
    if (p !== null) {
      AppStore.instance.openSheet(createSheetEntry('Pairing', p.code));
    }
  }

  private effectiveCopyLink(): string {
    if (this.inviteUrl.length > 0) return this.inviteUrl;
    return this.world.status.connectAddress;
  }

  build() {
    Column() {
      // Top Drag Grabber Pill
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

      // Header
      Row() {
        Row().width(30).height(30)
        Text(L('Add a Trusted Device'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
          .layoutWeight(1)
        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'xmark',
            sizeVp: 14,
            color: this.palette.inkSecondary,
            strokeWidth: 2.1,
          })
        }
        .width(30)
        .height(30)
        .borderRadius(15)
        .backgroundColor(this.palette.surfaceElevated)
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.closeSheet();
        })
      }
      .width('100%')
      .padding({ left: 20, right: 20, top: 8, bottom: 10 })

      Scroll() {
        Column({ space: 16 }) {
          Text(
            L(
              'Another iPhone or a Mac can approve too. If you lose this iPhone, it keeps your machines and agents working.'
            )
          )
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)

          // Step 1: Scannable QR Code + Copyable Invite Link
          Column({ space: 10 }) {
            Text(L('1. On the other device'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 8 })

            Column({ space: 12 }) {
              if (this.qrPixelMap !== null) {
                Column() {
                  Image(this.qrPixelMap)
                    .width(210)
                    .height(210)
                    .objectFit(ImageFit.Contain)
                }
                .padding(14)
                .backgroundColor('#FFFFFF')
                .borderRadius(18)
                .border({ width: 0.5, color: this.palette.border })
              } else if (this.loadingInvite) {
                Column({ space: 10 }) {
                  MovingMarkView({
                    sizeVp: 28,
                    motion: 'pulse',
                    isDark: this.palette.isDark,
                  })
                  Text(L('Generating end-to-end invite link…'))
                    .fontSize(12.5)
                    .fontColor(this.palette.inkSecondary)
                }
                .width(238)
                .height(238)
                .justifyContent(FlexAlign.Center)
                .backgroundColor(this.palette.surfaceElevated)
                .borderRadius(18)
              }

              Text(
                this.world.status.hosted
                  ? L('Install Hermesh on it and sign in with the same account.')
                  : L('Install Hermesh on it, choose Use Your Own Server…, and type this connection address:')
              )
                .fontSize(13)
                .fontColor(this.palette.inkSecondary)
                .textAlign(TextAlign.Center)

              if (this.effectiveCopyLink().length > 0) {
                Column({ space: 10 }) {
                  Text(this.effectiveCopyLink())
                    .fontFamily('monospace')
                    .fontSize(11.5)
                    .fontColor(this.palette.ink)
                    .maxLines(2)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                    .copyOption(CopyOptions.LocalDevice)
                    .width('100%')
                    .padding(10)
                    .backgroundColor(this.palette.surfaceCode)
                    .borderRadius(12)

                  Button({ type: ButtonType.Capsule }) {
                    Row({ space: 7 }) {
                      HermeshSymbol({
                        name: 'doc.on.doc',
                        sizeVp: 15,
                        color: '#FFFFFF',
                      })
                      Text(L('Copy Invite Link'))
                        .fontSize(14)
                        .fontWeight(FontWeight.Medium)
                        .fontColor('#FFFFFF')
                    }
                    .alignItems(VerticalAlign.Center)
                  }
                  .width('100%')
                  .height(42)
                  .backgroundColor(this.palette.brandAccent)
                  .borderRadius(21)
                  .onClick(() => {
                    triggerLightHaptic();
                    copyTextToClipboard(this.effectiveCopyLink());
                    AppStore.instance.showToast(L('Invite Link Copied'));
                  })
                }
                .width('100%')
              }

              if (this.errorText.length > 0) {
                Text(this.errorText)
                  .fontSize(12)
                  .fontColor(this.palette.danger)
              }
            }
            .width('100%')
            .padding(16)
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
            .alignItems(HorizontalAlign.Center)
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          // Step 2: Live Incoming Device Pairing Request Button
          Column({ space: 8 }) {
            Text(L('2. Approve it here'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 8 })

            if (this.incomingDevicePairing() !== null) {
              this.renderIncomingDeviceButton()
            } else {
              Row({ space: 10 }) {
                MovingMarkView({
                  sizeVp: 20,
                  motion: 'wait',
                  isDark: this.palette.isDark,
                })
                Text(L('Waiting for its request…'))
                  .fontSize(14)
                  .fontColor(this.palette.inkSecondary)
              }
              .width('100%')
              .padding(14)
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })
            }

            Text(L('Compare the code it shows, then type the two digits this iPhone shows on it.'))
              .fontSize(12)
              .fontColor(this.palette.inkTertiary)
              .padding({ left: 8, right: 8 })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .padding({ left: 20, right: 20, top: 6, bottom: 22 })
      }
      .width('100%')
      .constraintSize({ maxHeight: 545 })
      .align(Alignment.Top)
    }
    .width('100%')
  }

  @Builder
  renderIncomingDeviceButton() {
    Button(this.incomingDevicePairingTitle())
      .width('100%')
      .height(46)
      .fontSize(14.5)
      .fontWeight(FontWeight.Medium)
      .backgroundColor(this.palette.brandAccent)
      .fontColor('#FFFFFF')
      .borderRadius(23)
      .onClick(() => {
        triggerLightHaptic();
        this.openIncomingDevicePairing();
      })
  }
}

// ----------------------------------------------------------------------------
// Sheet 2.5: AddProject (Machine Selector, Recent Git Repos, Interactive
//            Remote FolderBrowser with Hidden Toggle & New Folder + gitInit,
//            projectIdFromFolder, Worktree vs In-Place, Default Branch, Save)
// ----------------------------------------------------------------------------

@Component
struct AddProjectSheetPane {
  @Prop sheet: AppSheetEntry = createSheetEntry('AddProject');
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State selectedMachineId: string = '';
  @State recentRepos: Array<MachineRepoDto> = [];
  @State loadingRepos: boolean = false;
  @State reposError: string = '';

  // Chosen folder & project configuration
  @State chosenPath: string = '';
  @State chosenListing: MachineFolderListDto | null = null;
  @State projectIdInput: string = '';
  @State projectIdEdited: boolean = false;
  @State useWorktree: boolean = true;
  @State defaultBranch: string = '';
  @State descriptionInput: string = '';
  @State nestedReposCount: number = 0;
  @State saving: boolean = false;

  // Interactive Remote FolderBrowser state
  @State browserOpen: boolean = false;
  @State browsePath: string = '~';
  @State showHiddenFolders: boolean = false;
  @State browserListing: MachineFolderListDto | null = null;
  @State browserLoading: boolean = false;
  @State browserError: string = '';
  @State typePathModalOpen: boolean = false;
  @State typedPathDraft: string = '';
  @State newFolderModalOpen: boolean = false;
  @State newFolderName: string = '';
  @State creatingFolder: boolean = false;
  @State protectedPromptFolder: MachineFolderItemDto | null = null;

  private readonly sheetBackHandler: () => boolean = (): boolean => {
    if (this.protectedPromptFolder !== null) {
      this.protectedPromptFolder = null;
      return true;
    }
    if (this.newFolderModalOpen) {
      if (!this.creatingFolder) {
        this.newFolderModalOpen = false;
      }
      return true;
    }
    if (this.typePathModalOpen) {
      this.typePathModalOpen = false;
      return true;
    }
    if (this.browserOpen) {
      this.browserOpen = false;
      return true;
    }
    return false;
  };

  aboutToAppear(): void {
    AppStore.instance.setSheetBackHandler(this.sheetBackHandler);
    this.showHiddenFolders = AppStore.instance.getBoolPref('showHiddenFolders', false);
    this.selectedMachineId = this.resolveInitialMachineId();
    if (this.selectedMachineId.length > 0) {
      this.loadRecentRepos(this.selectedMachineId);
    }
  }

  aboutToDisappear(): void {
    if (AppStore.instance.sheetBackHandler === this.sheetBackHandler) {
      AppStore.instance.setSheetBackHandler(null);
    }
  }

  private isForSession(): boolean {
    return this.sheet.extra.trim() === 'forSession' || this.sheet.flag === true;
  }

  private resolveInitialMachineId(): string {
    if (this.sheet.machineId.length > 0) return this.sheet.machineId;
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].online) {
        return this.world.machines[i].machineId;
      }
    }
    return this.world.machines.length > 0 ? this.world.machines[0].machineId : '';
  }

  private currentMachine(): MachineDto | null {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.selectedMachineId) {
        return this.world.machines[i];
      }
    }
    return null;
  }

  private currentMachineName(): string {
    const m = this.currentMachine();
    if (m !== null) return m.name.length > 0 ? m.name : m.machineId;
    return this.selectedMachineId;
  }

  private isCurrentMachineOnline(): boolean {
    const m = this.currentMachine();
    return m !== null && m.online;
  }

  private takenProjectIdsOnMachine(): Array<string> {
    const out: Array<string> = [];
    for (let i = 0; i < this.world.projects.length; i++) {
      if (this.world.projects[i].machineId === this.selectedMachineId) {
        out.push(this.world.projects[i].projectId);
      }
    }
    return out;
  }

  private unaddedRecentRepos(): Array<MachineRepoDto> {
    const out: Array<MachineRepoDto> = [];
    for (let i = 0; i < this.recentRepos.length; i++) {
      const r = this.recentRepos[i];
      let already = false;
      for (let j = 0; j < this.world.projects.length; j++) {
        const p = this.world.projects[j];
        if (p.machineId === this.selectedMachineId && p.path === r.path) {
          already = true;
          break;
        }
      }
      if (!already) {
        out.push(r);
      }
    }
    return out;
  }

  private existingProjectForChosenPath(): ProjectDto | null {
    const full =
      this.chosenListing !== null && this.chosenListing.fullPath.length > 0
        ? this.chosenListing.fullPath
        : this.chosenPath;
    if (full.length === 0) return null;
    for (let i = 0; i < this.world.projects.length; i++) {
      const p = this.world.projects[i];
      if (p.machineId === this.selectedMachineId && p.path === full) {
        return p;
      }
    }
    return null;
  }

  private existingProjectIdForChosenPath(): string {
    const p = this.existingProjectForChosenPath();
    return p !== null ? p.projectId : '';
  }

  private async loadRecentRepos(machineId: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || machineId.length === 0) return;
    this.loadingRepos = true;
    this.reposError = '';
    try {
      this.recentRepos = await eng.listRecentMachineRepos(machineId);
    } catch (err) {
      this.reposError = err instanceof Error ? err.message : String(err);
      this.recentRepos = [];
    } finally {
      this.loadingRepos = false;
    }
  }

  private async openFolderBrowser(targetPath: string): Promise<void> {
    this.browserOpen = true;
    await this.browseTo(targetPath);
  }

  private async browseTo(targetPath: string): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.selectedMachineId.length === 0) return;
    const clean = targetPath.trim().length > 0 ? targetPath.trim() : '~';
    this.browsePath = clean;
    this.browserLoading = true;
    this.browserError = '';
    try {
      const listing = await eng.browseMachineFolders(this.selectedMachineId, clean, this.showHiddenFolders);
      this.browserListing = listing;
      if (listing.path.length > 0) {
        this.browsePath = listing.path;
      }
    } catch (err) {
      this.browserListing = null;
      this.browserError = err instanceof Error ? err.message : String(err);
    } finally {
      this.browserLoading = false;
    }
  }

  private async createFolderAndEnter(gitInit: boolean): Promise<void> {
    const name = this.newFolderName.trim();
    const eng = AppStore.instance.getEngine();
    if (name.length === 0 || eng === null || this.creatingFolder) return;
    this.creatingFolder = true;
    triggerLightHaptic();
    try {
      const parent = this.browserListing !== null ? this.browserListing.path : this.browsePath;
      AppStore.instance.expectInAppSigning();
      const createdPath = await eng.createRemoteFolder(
        this.selectedMachineId,
        parent,
        name,
        gitInit
      );
      this.newFolderModalOpen = false;
      this.newFolderName = '';
      await this.browseTo(createdPath);
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.creatingFolder = false;
    }
  }

  private async chooseFolder(path: string, knownListing: MachineFolderListDto | null): Promise<void> {
    const clean = knownListing !== null && knownListing.path.length > 0 ? knownListing.path : path.trim();
    this.chosenPath = clean;
    this.chosenListing = knownListing;
    this.browserOpen = false;
    this.nestedReposCount = 0;
    this.defaultBranch = '';
    const derived = projectIdFromFolder(folderDisplayName(clean), this.takenProjectIdsOnMachine(), true);
    this.projectIdInput = derived;
    this.projectIdEdited = false;

    if (knownListing !== null) {
      this.applyChosenListing(knownListing);
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    try {
      const l = await eng.browseMachineFolders(this.selectedMachineId, clean, this.showHiddenFolders);
      if (this.chosenPath === clean) {
        this.chosenListing = l;
        this.applyChosenListing(l);
      }
    } catch {
      this.useWorktree = true;
    }
  }

  private async applyChosenListing(listing: MachineFolderListDto): Promise<void> {
    this.useWorktree = listing.isRepo;
    if (!listing.isRepo) {
      const eng = AppStore.instance.getEngine();
      if (eng !== null) {
        try {
          const under = listing.fullPath.length > 0 ? listing.fullPath : listing.path;
          const subRepos = await eng.listRecentMachineRepos(this.selectedMachineId, under);
          this.nestedReposCount = subRepos.length;
        } catch {
          this.nestedReposCount = 0;
        }
      }
    }
  }

  private canSaveProject(): boolean {
    const m = this.currentMachine();
    if (m === null || !m.online || this.saving) return false;
    if (this.chosenPath.trim().length === 0) return false;
    const existing = this.existingProjectForChosenPath();
    if (existing !== null) {
      return this.isForSession();
    }
    return this.projectIdInput.trim().length > 0;
  }

  private async saveProject(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || !this.canSaveProject()) return;
    const existing = this.existingProjectForChosenPath();
    if (existing !== null && this.isForSession()) {
      triggerLightHaptic();
      AppStore.instance.newSessionTargetMachineId = this.selectedMachineId;
      AppStore.instance.newSessionTargetProjectId = existing.projectId;
      AppStore.instance.closeSheet();
      return;
    }
    const pid = this.projectIdInput.trim();
    const targetPath =
      this.chosenListing !== null && this.chosenListing.fullPath.length > 0
        ? this.chosenListing.fullPath
        : this.chosenPath.trim();
    this.saving = true;
    triggerLightHaptic();
    try {
      AppStore.instance.expectInAppSigning();
      await eng.saveProjectConfig(
        this.selectedMachineId,
        pid,
        targetPath,
        this.useWorktree,
        this.useWorktree ? this.defaultBranch.trim() : '',
        this.descriptionInput.trim()
      );
      if (this.isForSession()) {
        AppStore.instance.newSessionTargetMachineId = this.selectedMachineId;
        AppStore.instance.newSessionTargetProjectId = pid;
      }
      AppStore.instance.showToast(L('Added project “%@”', pid));
      AppStore.instance.closeSheet();
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.saving = false;
    }
  }

  private openNewProjectGroupSheet(): void {
    triggerLightHaptic();
    const s: AppSheetEntry = createSheetEntry('AddGroup', '', this.selectedMachineId);
    if (this.isForSession()) {
      s.extra = 'forSession';
      s.flag = true;
    }
    AppStore.instance.openSheet(s);
  }

  private openMakeProjectGroupSheet(): void {
    triggerLightHaptic();
    const root: string =
      this.chosenListing !== null && this.chosenListing.fullPath.length > 0
        ? this.chosenListing.fullPath
        : this.chosenPath;
    const s: AppSheetEntry = createSheetEntry('AddGroup', '', this.selectedMachineId);
    s.extra = root;
    s.flag = this.isForSession();
    AppStore.instance.openSheet(s);
  }

  private submitTypedPathModal(): void {
    const next: string = this.typedPathDraft.trim();
    this.typePathModalOpen = false;
    if (this.browserOpen) {
      this.browseTo(next);
    } else {
      this.chooseFolder(next, null);
    }
  }

  private confirmOpenProtectedFolder(): void {
    const target: string = this.protectedPromptFolder !== null ? this.protectedPromptFolder.path : '';
    this.protectedPromptFolder = null;
    if (target.length > 0) {
      this.browseTo(target);
    }
  }

  private folderBadgeForItem(item: MachineFolderItemDto): string {
    if (item.isProtected) return 'lock';
    if (item.isRepo) return 'git';
    return '';
  }

  build() {
    Stack() {
      if (this.browserOpen) {
        this.renderFolderBrowserView()
      } else {
        this.renderProjectFormView()
      }

      // Type a Path Modal
      if (this.typePathModalOpen) {
        Stack() {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              this.typePathModalOpen = false;
            })
          Column({ space: 12 }) {
            Text(L('Type a Path'))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            Text(L('A folder on %@.', this.currentMachineName()))
              .fontSize(13)
              .fontColor(this.palette.inkSecondary)
            TextInput({ text: this.typedPathDraft, placeholder: '~/code/my-app' })
              .height(44)
              .fontSize(14)
              .fontColor(this.palette.ink)
              .placeholderColor(this.palette.inkTertiary)
              .placeholderFont({ size: 14, family: 'sans-serif' })
              .backgroundColor(this.palette.bg)
              .borderRadius(12)
              .onChange((v: string) => {
                this.typedPathDraft = v;
              })
            Row({ space: 10 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(42)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(21)
                .onClick(() => {
                  this.typePathModalOpen = false;
                })
              Button(L('Go'))
                .layoutWeight(1)
                .height(42)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(21)
                .enabled(this.typedPathDraft.trim().length > 0)
                .opacity(this.typedPathDraft.trim().length > 0 ? 1.0 : 0.42)
                .onClick(() => {
                  this.submitTypedPathModal();
                })
            }
            .width('100%')
          }
          .width('86%')
          .constraintSize({ maxWidth: 380 })
          .padding(20)
          .backgroundColor(this.palette.surface)
          .borderRadius(22)
          .border({ width: 0.5, color: this.palette.border })
        }
        .width('100%')
        .height('100%')
      }

      // New Folder Modal (with gitInit switch)
      if (this.newFolderModalOpen) {
        Stack() {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              if (!this.creatingFolder) {
                this.newFolderModalOpen = false;
              }
            })
          Column({ space: 12 }) {
            Text(L('New Folder'))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            Text(
              L(
                'In %@ on %@. A git repository can give each session its own worktree.',
                folderDisplayName(this.browsePath),
                this.currentMachineName()
              )
            )
              .fontSize(12.5)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)

            TextInput({ text: this.newFolderName, placeholder: L('Folder name') })
              .height(44)
              .fontSize(14.5)
              .fontColor(this.palette.ink)
              .placeholderColor(this.palette.inkTertiary)
              .placeholderFont({ size: 14.5, family: 'sans-serif' })
              .backgroundColor(this.palette.bg)
              .borderRadius(12)
              .onChange((v: string) => {
                this.newFolderName = v;
              })
              .onSubmit(() => {
                if (!this.creatingFolder && this.newFolderName.trim().length > 0) {
                  this.createFolderAndEnter(true);
                }
              })

            Column({ space: 8 }) {
              Button(L('Create Git Repository'))
                .width('100%')
                .height(42)
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(21)
                .enabled(!this.creatingFolder && this.newFolderName.trim().length > 0)
                .opacity(!this.creatingFolder && this.newFolderName.trim().length > 0 ? 1.0 : 0.42)
                .onClick(() => {
                  this.createFolderAndEnter(true);
                })

              Button(L('Create Empty Folder'))
                .width('100%')
                .height(42)
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(21)
                .enabled(!this.creatingFolder && this.newFolderName.trim().length > 0)
                .opacity(!this.creatingFolder && this.newFolderName.trim().length > 0 ? 1.0 : 0.42)
                .onClick(() => {
                  this.createFolderAndEnter(false);
                })

              Button(L('Cancel'))
                .width('100%')
                .height(38)
                .fontSize(14)
                .fontWeight(FontWeight.Medium)
                .backgroundColor('transparent')
                .fontColor(this.palette.inkSecondary)
                .borderRadius(19)
                .enabled(!this.creatingFolder)
                .onClick(() => {
                  this.newFolderModalOpen = false;
                })
            }
            .width('100%')
          }
          .width('86%')
          .constraintSize({ maxWidth: 390 })
          .padding(20)
          .backgroundColor(this.palette.surface)
          .borderRadius(22)
          .border({ width: 0.5, color: this.palette.border })
        }
        .width('100%')
        .height('100%')
      }

      // macOS Protected Folder Confirmation
      if (this.protectedPromptFolder !== null) {
        this.renderProtectedFolderModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderProjectFormView() {
    Column() {
      // Top Drag Grabber Pill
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

      // Header
      Row() {
        Row() {
          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: this.palette.inkSecondary,
              strokeWidth: 2.1,
            })
          }
          .width(30)
          .height(30)
          .borderRadius(15)
          .backgroundColor(this.palette.surfaceElevated)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.closeSheet();
          })
        }
        .width(72)

        Column({ space: 1 }) {
          Text(L('Add a Project'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          if (this.currentMachineName().length > 0) {
            Text(this.currentMachineName())
              .fontSize(11.5)
              .fontColor(this.palette.inkSecondary)
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Center)

        Row() {
          Button(L('Add'))
            .height(30)
            .padding({ left: 14, right: 14 })
            .fontSize(13.5)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(15)
            .enabled(this.canSaveProject())
            .opacity(this.canSaveProject() ? 1.0 : 0.42)
            .onClick(() => {
              this.saveProject();
            })
        }
        .width(72)
        .justifyContent(FlexAlign.End)
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 6, bottom: 10 })
      .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })

      Scroll() {
        Column({ space: 18 }) {
          // Machine Selector (if multiple machines)
          if (this.world.machines.length > 1) {
            Column({ space: 6 }) {
              Text(L('Environment'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 12 })

              Scroll() {
                Row({ space: 8 }) {
                  ForEach(
                    this.world.machines,
                    (m: MachineDto) => {
                      this.renderMachineChip(m)
                    },
                    (m: MachineDto) => `ap-m-${m.machineId}-${this.selectedMachineId === m.machineId}`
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

          if (!this.isCurrentMachineOnline()) {
            Column({ space: 8 }) {
              Row({ space: 10 }) {
                FolderBadgeIconView({
                  sizeVp: 22,
                  color: this.palette.inkTertiary,
                  badge: '',
                  cutoutHex: this.palette.surface,
                })
                Text(L('Choose a Folder'))
                  .fontSize(15)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
              }
              Text(
                L(
                  '%@ is offline. Once it’s back, you can browse its folders and add a project.',
                  this.currentMachineName()
                )
              )
                .fontSize(13)
                .fontColor(this.palette.inkSecondary)
            }
            .width('100%')
            .padding(16)
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
            .alignItems(HorizontalAlign.Start)
          } else if (this.chosenPath.length === 0) {
            // Recent Unadded Git Repos + Browse Folders
            Column({ space: 6 }) {
              if (this.unaddedRecentRepos().length > 0) {
                Text(L('Recent Repositories'))
                  .fontSize(12.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.inkSecondary)
                  .padding({ left: 12 })
              }

              Column() {
                if (this.loadingRepos) {
                  Row({ space: 10 }) {
                    MovingMarkView({
                      sizeVp: 18,
                      motion: 'pulse',
                      isDark: this.palette.isDark,
                    })
                    Text(L('Looking for repositories…'))
                      .fontSize(14)
                      .fontColor(this.palette.inkSecondary)
                  }
                  .width('100%')
                  .padding(14)

                  Row() {
                    Row()
                      .width('100%')
                      .height(0.5)
                      .backgroundColor(this.palette.separator)
                  }
                  .width('100%')
                  .padding({ left: 16 })
                } else {
                  ForEach(
                    this.unaddedRecentRepos().slice(0, 6),
                    (repo: MachineRepoDto) => {
                      this.renderRecentRepoRow(repo)
                    },
                    (repo: MachineRepoDto) => `ap-repo-${repo.path}`
                  )
                }

                Row({ space: 12 }) {
                  FolderBadgeIconView({
                    sizeVp: 22,
                    color: this.palette.brandAccent,
                    badge: '',
                    cutoutHex: this.palette.surface,
                  })
                  Text(L('Browse Other Folders…'))
                    .fontSize(15)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)
                  HermeshSymbol({
                    name: 'chevron.right',
                    sizeVp: 15,
                    color: this.palette.inkTertiary,
                    strokeWidth: 2.0,
                  })
                }
                .width('100%')
                .padding({ left: 16, right: 16, top: 14, bottom: 14 })
                .onClick(() => {
                  triggerLightHaptic();
                  this.openFolderBrowser('~');
                })

                Row() {
                  Row()
                    .width('100%')
                    .height(0.5)
                    .backgroundColor(this.palette.separator)
                }
                .width('100%')
                .padding({ left: 50 })

                Row({ space: 12 }) {
                  Row() {
                    HermeshSymbol({
                      name: 'square.stack.3d.up',
                      sizeVp: 19,
                      color: this.palette.brandAccent,
                    })
                  }
                  .width(22)
                  .height(22)
                  .justifyContent(FlexAlign.Center)

                  Text(L('New Project Group…'))
                    .fontSize(15)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)
                  HermeshSymbol({
                    name: 'chevron.right',
                    sizeVp: 15,
                    color: this.palette.inkTertiary,
                    strokeWidth: 2.0,
                  })
                }
                .width('100%')
                .padding({ left: 16, right: 16, top: 14, bottom: 14 })
                .onClick(() => {
                  this.openNewProjectGroupSheet();
                })
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })

              if (this.reposError.length > 0) {
                Text(L('Couldn’t list its repositories: %@', this.reposError))
                  .fontSize(12)
                  .fontColor(this.palette.danger)
                  .padding({ left: 12 })
              }
              Text(L('A project is a directory agents can work in. Then choose in each grant which projects it can use.'))
                .fontSize(12)
                .fontColor(this.palette.inkTertiary)
                .padding({ left: 12, right: 12 })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          } else {
            // Chosen Folder Summary & Configuration
            Column({ space: 6 }) {
              Text(L('Folder'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 12 })

              Row({ space: 12 }) {
                FolderBadgeIconView({
                  sizeVp: 28,
                  color: this.palette.brandAccent,
                  badge: this.chosenListing === null || this.chosenListing.isRepo ? 'git' : '',
                  cutoutHex: this.palette.surface,
                })
                Column({ space: 2 }) {
                  Text(folderDisplayName(this.chosenPath))
                    .fontSize(15.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.ink)
                  Text(this.chosenPath)
                    .fontSize(12)
                    .fontColor(this.palette.inkSecondary)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)

                HermeshSymbol({
                  name: 'chevron.right',
                  sizeVp: 15,
                  color: this.palette.inkTertiary,
                  strokeWidth: 2.0,
                })
              }
              .width('100%')
              .padding(14)
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })
              .onClick(() => {
                triggerLightHaptic();
                this.openFolderBrowser(parentFolderPath(this.chosenPath));
              })

              if (this.existingProjectIdForChosenPath().length > 0) {
                Text(
                  this.isForSession()
                    ? L(
                        'Already the project “%@”: the new session uses it.',
                        this.existingProjectIdForChosenPath()
                      )
                    : L('“%@” is already a project here.', this.existingProjectIdForChosenPath())
                )
                  .fontSize(12.5)
                  .fontColor(this.isForSession() ? this.palette.inkSecondary : this.palette.warning)
                  .padding({ left: 12 })
              } else if (this.chosenListing !== null && !this.chosenListing.isRepo) {
                Text(L('Not a git repository: agents change the files in this folder directly.'))
                  .fontSize(12)
                  .fontColor(this.palette.inkSecondary)
                  .padding({ left: 12 })
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)

            // Project ID Input
            if (this.existingProjectForChosenPath() === null) {
              Column({ space: 6 }) {
                Text(L('Name'))
                  .fontSize(12.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.inkSecondary)
                  .padding({ left: 12 })

                TextInput({ text: this.projectIdInput, placeholder: L('Name') })
                  .height(44)
                  .fontSize(14.5)
                  .fontColor(this.palette.ink)
                  .placeholderColor(this.palette.inkTertiary)
                  .placeholderFont({ size: 14.5, family: 'sans-serif' })
                  .backgroundColor(this.palette.surface)
                  .borderRadius(18)
                  .border({ width: 0.5, color: this.palette.border })
                  .onChange((v: string) => {
                    this.projectIdInput = v;
                    this.projectIdEdited = true;
                  })
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
            }

            // Offer Project Group if non-repo contains >= 2 git repos
            if (
              this.chosenListing !== null &&
              !this.chosenListing.isRepo &&
              this.existingProjectForChosenPath() === null &&
              this.nestedReposCount >= 2
            ) {
              Column({ space: 6 }) {
                Row({ space: 10 }) {
                  HermeshSymbol({
                    name: 'square.stack.3d.up',
                    sizeVp: 18,
                    color: this.palette.brandAccent,
                  })
                  Text(L('Make It a Project Group…'))
                    .fontSize(14.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.brandAccent)
                    .layoutWeight(1)
                  HermeshSymbol({
                    name: 'chevron.right',
                    sizeVp: 15,
                    color: this.palette.inkTertiary,
                    strokeWidth: 2.0,
                  })
                }
                .width('100%')
                .padding({ left: 16, right: 16, top: 14, bottom: 14 })
                .backgroundColor(this.palette.surface)
                .borderRadius(18)
                .border({ width: 0.5, color: this.palette.border })
                .onClick(() => {
                  this.openMakeProjectGroupSheet();
                })

                Text(
                  L(
                    'It holds %lld Git repositories: as a project group, a session works in them together.',
                    this.nestedReposCount
                  )
                )
                  .fontSize(12)
                  .fontFeature('"tnum" 1')
                  .fontColor(this.palette.inkTertiary)
                  .padding({ left: 12 })
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
            }

            // Workspace Mode & Default Base Branch
            if (
              (this.chosenListing === null || this.chosenListing.isRepo) &&
              this.existingProjectForChosenPath() === null
            ) {
              Column({ space: 8 }) {
                Text(L('How Agents Work'))
                  .fontSize(12.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.inkSecondary)
                  .padding({ left: 12 })

                Column() {
                  this.renderWorkspaceChoiceRow(
                    true,
                    L('Separate worktree'),
                    L('Each session gets its own branch; the files you’re changing are left alone'),
                    true
                  )
                  this.renderWorkspaceChoiceRow(
                    false,
                    L('In place'),
                    L('Agents change this folder directly, as if you worked in it yourself'),
                    false
                  )
                }
                .width('100%')
                .backgroundColor(this.palette.surface)
                .borderRadius(18)
                .border({ width: 0.5, color: this.palette.border })

                if (this.useWorktree && this.chosenListing !== null && this.chosenListing.isRepo) {
                  this.renderBranchSelector()
                }
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
            }
          }
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 16, bottom: 28 })
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.Top)
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderMachineChip(m: MachineDto) {
    Row({ space: 6 }) {
      Row()
        .width(7)
        .height(7)
        .borderRadius(3.5)
        .backgroundColor(
          this.selectedMachineId === m.machineId
            ? '#FFFFFF'
            : m.online
              ? this.palette.success
              : this.palette.inkTertiary
        )
      Text(m.name.length > 0 ? m.name : m.machineId)
        .fontSize(13)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.selectedMachineId === m.machineId ? '#FFFFFF' : this.palette.ink)
    }
    .padding({ left: 13, right: 13, top: 8, bottom: 8 })
    .backgroundColor(this.selectedMachineId === m.machineId ? this.palette.brandAccent : this.palette.surface)
    .borderRadius(999)
    .border({
      width: 0.5,
      color: this.selectedMachineId === m.machineId ? this.palette.brandAccent : this.palette.border,
    })
    .onClick(() => {
      if (this.selectedMachineId !== m.machineId) {
        triggerLightHaptic();
        this.selectedMachineId = m.machineId;
        this.chosenPath = '';
        this.chosenListing = null;
        this.loadRecentRepos(m.machineId);
      }
    })
  }

  @Builder
  renderRecentRepoRow(repo: MachineRepoDto) {
    Column() {
      Row({ space: 12 }) {
        FolderBadgeIconView({
          sizeVp: 24,
          color: this.palette.brandAccent,
          badge: 'git',
          cutoutHex: this.palette.surface,
        })
        Column({ space: 2 }) {
          Text(repo.name)
            .fontSize(14.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
            .maxLines(1)
          Text(
            `${repo.path}${repo.branch.length > 0 ? ` · ${repo.branch}` : ''}${repo.lastCommitText.length > 0 ? ` · ${repo.lastCommitText}` : ''}`
          )
            .fontSize(12)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 12 })
      .onClick(() => {
        triggerLightHaptic();
        this.chooseFolder(repo.path, null);
      })

      Row() {
        Row()
          .width('100%')
          .height(0.5)
          .backgroundColor(this.palette.separator)
      }
      .width('100%')
      .padding({ left: 52 })
    }
    .width('100%')
  }

  @Builder
  renderWorkspaceChoiceRow(worktreeVal: boolean, title: string, desc: string, showDivider: boolean) {
    Column() {
      Row({ space: 12 }) {
        Column({ space: 2 }) {
          Text(title)
            .fontSize(14.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
          Text(desc)
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        if (this.useWorktree === worktreeVal) {
          HermeshSymbol({
            name: 'checkmark',
            sizeVp: 16,
            color: this.palette.brandAccent,
            strokeWidth: 2.2,
          })
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 12 })
      .onClick(() => {
        triggerLightHaptic();
        this.useWorktree = worktreeVal;
      })

      if (showDivider) {
        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: 16 })
      }
    }
    .width('100%')
  }

  @Builder
  renderBranchSelector() {
    Column({ space: 8 }) {
      Text(L('New Branches From'))
        .fontSize(12.5)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.palette.inkSecondary)
        .padding({ left: 12 })

      Scroll() {
        Row({ space: 8 }) {
          Text(
            L(
              'Current branch (%@)',
              this.chosenListing !== null && this.chosenListing.branch.length > 0
                ? this.chosenListing.branch
                : 'HEAD'
            )
          )
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.defaultBranch.length === 0 ? '#FFFFFF' : this.palette.ink)
            .backgroundColor(this.defaultBranch.length === 0 ? this.palette.brandAccent : this.palette.surface)
            .borderRadius(999)
            .border({
              width: 0.5,
              color: this.defaultBranch.length === 0 ? this.palette.brandAccent : this.palette.border,
            })
            .padding({ left: 13, right: 13, top: 7, bottom: 7 })
            .onClick(() => {
              triggerLightHaptic();
              this.defaultBranch = '';
            })

          ForEach(
            this.chosenListing !== null ? this.chosenListing.branches : [],
            (br: string) => {
              Text(br)
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.defaultBranch === br ? '#FFFFFF' : this.palette.ink)
                .backgroundColor(this.defaultBranch === br ? this.palette.brandAccent : this.palette.surface)
                .borderRadius(999)
                .border({
                  width: 0.5,
                  color: this.defaultBranch === br ? this.palette.brandAccent : this.palette.border,
                })
                .padding({ left: 13, right: 13, top: 7, bottom: 7 })
                .onClick(() => {
                  triggerLightHaptic();
                  this.defaultBranch = br;
                })
            },
            (br: string) => `br-${br}-${this.defaultBranch === br}`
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

  @Builder
  renderFolderBrowserView() {
    Column() {
      // Top Drag Grabber Pill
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

      // Browser Top Bar
      Row({ space: 8 }) {
        Row() {
          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'chevron.left',
              sizeVp: 17,
              color: this.palette.ink,
              strokeWidth: 2.0,
            })
          }
          .width(36)
          .height(36)
          .borderRadius(18)
          .backgroundColor(this.palette.surfaceElevated)
          .onClick(() => {
            triggerLightHaptic();
            this.browserOpen = false;
          })
        }
        .width(108)

        Column({ space: 1 }) {
          Text(folderDisplayName(this.browsePath))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .maxLines(1)
          Text(this.currentMachineName())
            .fontSize(11.5)
            .fontColor(this.palette.inkSecondary)
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Center)

        Row() {
          Button(L('New Folder…'))
            .height(30)
            .padding({ left: 11, right: 11 })
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(15)
            .enabled(this.browserListing !== null)
            .opacity(this.browserListing !== null ? 1.0 : 0.42)
            .onClick(() => {
              triggerLightHaptic();
              this.newFolderName = '';
              this.newFolderModalOpen = true;
            })
        }
        .width(108)
        .justifyContent(FlexAlign.End)
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 6, bottom: 10 })
      .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })

      // Breadcrumb Bar + Up + Type a Path… + Show Hidden Folders
      Column({ space: 8 }) {
        Row({ space: 8 }) {
          if (this.browsePath !== '/') {
            Stack({ alignContent: Alignment.Center }) {
              HermeshSymbol({
                name: 'arrow.up',
                sizeVp: 14,
                color: this.palette.ink,
                strokeWidth: 2.0,
              })
            }
            .width(28)
            .height(28)
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(14)
            .onClick(() => {
              triggerLightHaptic();
              this.browseTo(parentFolderPath(this.browsePath));
            })
          }

          Scroll() {
            Row({ space: 4 }) {
              ForEach(
                buildFolderBreadcrumbs(this.browsePath),
                (crumb: FolderBreadcrumb) => {
                  this.renderBreadcrumbChip(crumb)
                },
                (crumb: FolderBreadcrumb) => `cr-${crumb.targetPath}-${crumb.isCurrent}`
              )
            }
          }
          .scrollable(ScrollDirection.Horizontal)
          .scrollBar(BarState.Off)
          .layoutWeight(1)

          Text(L('Type a Path…'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .onClick(() => {
              triggerLightHaptic();
              this.typedPathDraft = this.browsePath;
              this.typePathModalOpen = true;
            })
        }
        .width('100%')

        Row() {
          Text(L('Show Hidden Folders'))
            .fontSize(12.5)
            .fontColor(this.palette.inkSecondary)
          Blank()
          Toggle({ type: ToggleType.Switch, isOn: this.showHiddenFolders })
            .selectedColor(this.palette.brandAccent)
            .onChange((val: boolean) => {
              if (val !== this.showHiddenFolders) {
                this.showHiddenFolders = val;
                AppStore.instance.setBoolPref('showHiddenFolders', val);
                this.browseTo(this.browsePath);
              }
            })
        }
        .width('100%')
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 10, bottom: 8 })
      .backgroundColor(this.palette.surface)
      .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })

      // Folder List Content
      Scroll() {
        Column({ space: 12 }) {
          if (this.browserLoading) {
            Row({ space: 10 }) {
              MovingMarkView({
                sizeVp: 20,
                motion: 'pulse',
                isDark: this.palette.isDark,
              })
              Text(L('Reading %@…', this.currentMachineName()))
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
            }
            .width('100%')
            .padding(20)
            .justifyContent(FlexAlign.Center)
          } else if (this.browserError.length > 0) {
            Column({ space: 10 }) {
              Text(this.browserError)
                .fontSize(13.5)
                .fontColor(this.palette.danger)
              Button(L('Type a Path…'))
                .height(36)
                .padding({ left: 14, right: 14 })
                .fontSize(13)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(18)
                .onClick(() => {
                  this.typedPathDraft = this.browsePath;
                  this.typePathModalOpen = true;
                })
            }
            .width('100%')
            .padding(16)
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
          } else if (this.browserListing !== null) {
            this.renderBrowserFoldersCard()
          }
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 14, bottom: 20 })
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.Top)

      // Bottom Choose Current Folder Bar
      Column() {
        Button(
          isUnchoosableFolderRoot(this.browsePath)
            ? L('Open a Folder to Choose It')
            : L('Choose “%@”', folderDisplayName(this.browsePath))
        )
          .width('100%')
          .height(46)
          .fontSize(15)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(23)
          .enabled(this.browserListing !== null && !isUnchoosableFolderRoot(this.browsePath))
          .opacity(this.browserListing !== null && !isUnchoosableFolderRoot(this.browsePath) ? 1.0 : 0.42)
          .onClick(() => {
            if (this.browserListing !== null) {
              triggerLightHaptic();
              this.chooseFolder(this.browserListing.path, this.browserListing);
            }
          })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 10, bottom: 12 })
      .backgroundColor(this.palette.surface)
      .border({ width: { top: 0.5 }, color: this.palette.borderSubtle })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderBreadcrumbChip(crumb: FolderBreadcrumb) {
    Row({ space: 4 }) {
      Text(crumb.label)
        .fontSize(13)
        .fontWeight(crumb.isCurrent ? FontWeight.Medium : FontWeight.Regular)
        .fontColor(crumb.isCurrent ? this.palette.ink : this.palette.inkSecondary)
        .padding({ left: 6, right: 6, top: 4, bottom: 4 })
        .onClick(() => {
          if (!crumb.isCurrent) {
            triggerLightHaptic();
            this.browseTo(crumb.targetPath);
          }
        })
      if (!crumb.isCurrent) {
        HermeshSymbol({
          name: 'chevron.right',
          sizeVp: 11,
          color: this.palette.inkTertiary,
          strokeWidth: 2.0,
        })
      }
    }
    .alignItems(VerticalAlign.Center)
  }

  @Builder
  renderBrowserFoldersCard() {
    Column({ space: 8 }) {
      Column() {
        if (this.browserListing === null || this.browserListing.folders.length === 0) {
          Row() {
            Text(L('No folders'))
              .fontSize(14)
              .fontColor(this.palette.inkSecondary)
          }
          .width('100%')
          .padding(16)
        } else {
          ForEach(
            this.browserListing.folders,
            (item: MachineFolderItemDto, idx: number) => {
              this.renderBrowserFolderItemRow(
                item,
                idx < (this.browserListing !== null ? this.browserListing.folders.length - 1 : 0)
              )
            },
            (item: MachineFolderItemDto, idx: number) =>
              `bf-${idx}-${this.browserListing !== null ? this.browserListing.folders.length : 0}-${item.path}-${item.isRepo}-${item.isProtected}`
          )
        }
      }
      .width('100%')
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })

      if (this.browserListing !== null && this.browserListing.isRepo) {
        Text(
          L(
            'A git repository, on %@.',
            this.browserListing.branch.length > 0 ? this.browserListing.branch : 'HEAD'
          )
        )
          .fontSize(12)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 12 })
      }
      if (this.browserListing !== null && this.browserListing.filesCount > 0) {
        Text(L('%d files aren’t shown.', this.browserListing.filesCount))
          .fontSize(12)
          .fontFeature('"tnum" 1')
          .fontColor(this.palette.inkTertiary)
          .padding({ left: 12 })
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderBrowserFolderItemRow(item: MachineFolderItemDto, showDivider: boolean) {
    Column() {
      Row({ space: 12 }) {
        FolderBadgeIconView({
          sizeVp: 24,
          color: this.palette.brandAccent,
          badge: this.folderBadgeForItem(item),
          cutoutHex: this.palette.surface,
        })

        Column({ space: 2 }) {
          Text(item.name)
            .fontSize(14.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
            .opacity(item.name.startsWith('.') ? 0.65 : 1.0)
            .maxLines(1)
          if (item.isRepo) {
            Text(`git · ${item.branch}`)
              .fontSize(11.5)
              .fontColor(this.palette.inkSecondary)
          } else if (item.isProtected) {
            Text(L('macOS asks on that Mac before it opens'))
              .fontSize(11.5)
              .fontColor(this.palette.inkTertiary)
          }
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
      .padding({ left: 16, right: 16, top: 12, bottom: 12 })
      .onClick(() => {
        triggerLightHaptic();
        if (item.isProtected) {
          this.protectedPromptFolder = item;
        } else {
          this.browseTo(item.path);
        }
      })

      if (showDivider) {
        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: 52 })
      }
    }
    .width('100%')
  }

  @Builder
  renderProtectedFolderModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.protectedPromptFolder = null;
        })
      Column({ space: 14 }) {
        Text(L('Open “%@”?', this.protectedPromptFolder !== null ? this.protectedPromptFolder.name : ''))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
        Text(
          L(
            'macOS asks on %@ whether Hermesh may read this folder. Someone at that Mac has to click Allow.',
            this.currentMachineName()
          )
        )
          .fontSize(13.5)
          .lineHeight(19)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)
        Row({ space: 10 }) {
          Button(L('Cancel'))
            .layoutWeight(1)
            .height(42)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(21)
            .onClick(() => {
              this.protectedPromptFolder = null;
            })
          Button(L('Open'))
            .layoutWeight(1)
            .height(42)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(21)
            .onClick(() => {
              this.confirmOpenProtectedFolder();
            })
        }
        .width('100%')
      }
      .width('86%')
      .constraintSize({ maxWidth: 380 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(22)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
  }
}

// ----------------------------------------------------------------------------
// Sheet 2.6: AddGroup (Group Name + Multi-Repo Checklist >= 2 + Per-Member
//            Default Inclusion Toggle -> saveProjectGroupConfig)
// ----------------------------------------------------------------------------

@Component
struct AddProjectGroupSheetPane {
  @Prop sheet: AppSheetEntry = createSheetEntry('AddGroup');
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State targetMachineId: string = '';
  @State groupName: string = '';
  @State descriptionInput: string = '';
  @State candidates: Array<GroupRepoCandidate> = [];
  @State loadingCandidates: boolean = false;
  @State loadError: string = '';
  @State saving: boolean = false;

  aboutToAppear(): void {
    this.targetMachineId = this.resolveMachineId();
    this.loadCandidates();
  }

  private resolveMachineId(): string {
    if (this.sheet.machineId.length > 0) return this.sheet.machineId;
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].online) {
        return this.world.machines[i].machineId;
      }
    }
    return this.world.machines.length > 0 ? this.world.machines[0].machineId : '';
  }

  private isForSession(): boolean {
    return this.sheet.extra.trim() === 'forSession' || this.sheet.flag === true;
  }

  private rootPath(): string {
    const raw = this.sheet.extra.trim();
    return raw === 'forSession' ? '' : raw;
  }

  private machineName(): string {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.targetMachineId) {
        return this.world.machines[i].name.length > 0 ? this.world.machines[i].name : this.targetMachineId;
      }
    }
    return this.targetMachineId;
  }

  private isMachineOnline(): boolean {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.targetMachineId) {
        return this.world.machines[i].online;
      }
    }
    return false;
  }

  private takenProjectIds(): Array<string> {
    const out: Array<string> = [];
    for (let i = 0; i < this.world.projects.length; i++) {
      if (this.world.projects[i].machineId === this.targetMachineId) {
        out.push(this.world.projects[i].projectId);
      }
    }
    return out;
  }

  private isGroupNameTaken(): boolean {
    const clean = this.groupName.trim();
    if (clean.length === 0) return false;
    const keeping = this.sheet.secondExtra.trim();
    if (keeping.length > 0 && clean === keeping) return false;
    const taken = this.takenProjectIds();
    for (let i = 0; i < taken.length; i++) {
      if (taken[i] === clean) return true;
    }
    return false;
  }

  private selectedCandidates(): Array<GroupRepoCandidate> {
    const out: Array<GroupRepoCandidate> = [];
    for (let i = 0; i < this.candidates.length; i++) {
      if (this.candidates[i].selected) {
        out.push(this.candidates[i]);
      }
    }
    return out;
  }

  private defaultIncludedSelectedCount(): number {
    let n = 0;
    for (let i = 0; i < this.candidates.length; i++) {
      if (this.candidates[i].selected && this.candidates[i].defaultInNewSessions) {
        n += 1;
      }
    }
    return n;
  }

  private async loadCandidates(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.targetMachineId.length === 0) return;
    const root = this.rootPath();
    const taken = this.takenProjectIds();

    if (root.length > 0 && this.groupName.length === 0) {
      this.groupName =
        this.sheet.secondExtra.trim().length > 0
          ? this.sheet.secondExtra.trim()
          : projectIdFromFolder(folderDisplayName(root), taken, true);
    }

    if (root.length === 0) {
      const existingList: Array<GroupRepoCandidate> = [];
      for (let i = 0; i < this.world.projects.length; i++) {
        const p = this.world.projects[i];
        if (p.machineId === this.targetMachineId && !p.isGroup) {
          existingList.push({
            path: p.path,
            projectId: p.projectId,
            existing: true,
            branch: p.defaultBranch,
            selected: false,
            defaultInNewSessions: true,
          });
        }
      }
      this.candidates = existingList;
      return;
    }

    this.loadingCandidates = true;
    this.loadError = '';
    try {
      const repos = await eng.listRecentMachineRepos(this.targetMachineId, root);
      const usedNames = taken.concat(this.groupName.length > 0 ? [this.groupName] : []);
      const built: Array<GroupRepoCandidate> = [];
      for (let i = 0; i < repos.length; i++) {
        const r = repos[i];
        let matchedProj: ProjectDto | null = null;
        for (let j = 0; j < this.world.projects.length; j++) {
          const p = this.world.projects[j];
          if (p.machineId === this.targetMachineId && !p.isGroup && p.path === r.path) {
            matchedProj = p;
            break;
          }
        }
        if (matchedProj !== null) {
          built.push({
            path: r.path,
            projectId: matchedProj.projectId,
            existing: true,
            branch: r.branch,
            selected: true,
            defaultInNewSessions: true,
          });
        } else {
          const newId = projectIdFromFolder(folderDisplayName(r.path), usedNames, true);
          usedNames.push(newId);
          built.push({
            path: r.path,
            projectId: newId,
            existing: false,
            branch: r.branch,
            selected: true,
            defaultInNewSessions: true,
          });
        }
      }
      this.candidates = built;
    } catch (err) {
      this.loadError = err instanceof Error ? err.message : String(err);
    } finally {
      this.loadingCandidates = false;
    }
  }

  private toggleCandidateSelection(path: string): void {
    triggerLightHaptic();
    const next: Array<GroupRepoCandidate> = [];
    for (let i = 0; i < this.candidates.length; i++) {
      const c = this.candidates[i];
      if (c.path === path) {
        const nextSel = !c.selected;
        next.push({
          path: c.path,
          projectId: c.projectId,
          existing: c.existing,
          branch: c.branch,
          selected: nextSel,
          defaultInNewSessions: nextSel ? true : c.defaultInNewSessions,
        });
      } else {
        next.push(c);
      }
    }
    this.candidates = next;
  }

  private toggleDefaultInclusion(path: string, isOn: boolean): void {
    if (!isOn && this.defaultIncludedSelectedCount() <= 1) {
      return;
    }
    const next: Array<GroupRepoCandidate> = [];
    for (let i = 0; i < this.candidates.length; i++) {
      const c = this.candidates[i];
      if (c.path === path) {
        next.push({
          path: c.path,
          projectId: c.projectId,
          existing: c.existing,
          branch: c.branch,
          selected: c.selected,
          defaultInNewSessions: isOn,
        });
      } else {
        next.push(c);
      }
    }
    this.candidates = next;
  }

  private canSaveGroup(): boolean {
    return (
      !this.saving &&
      this.isMachineOnline() &&
      this.groupName.trim().length > 0 &&
      !this.isGroupNameTaken() &&
      this.selectedCandidates().length >= 2
    );
  }

  private async saveGroup(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || !this.canSaveGroup()) return;
    const picked = this.selectedCandidates();
    const gid = this.groupName.trim();
    this.saving = true;
    triggerLightHaptic();
    try {
      AppStore.instance.expectInAppSigning();
      const memberIds: Array<string> = [];
      const defaultIds: Array<string> = [];
      for (let i = 0; i < picked.length; i++) {
        const c = picked[i];
        if (!c.existing) {
          AppStore.instance.expectInAppSigning();
          await eng.saveProjectConfig(this.targetMachineId, c.projectId, c.path, true, '', '');
        }
        memberIds.push(c.projectId);
        if (c.defaultInNewSessions) {
          defaultIds.push(c.projectId);
        }
      }
      if (defaultIds.length === 0 && memberIds.length > 0) {
        defaultIds.push(memberIds[0]);
      }
      AppStore.instance.expectInAppSigning();
      await eng.saveProjectGroupConfig(
        this.targetMachineId,
        gid,
        this.rootPath(),
        this.descriptionInput.trim(),
        memberIds,
        defaultIds
      );
      if (this.isForSession()) {
        AppStore.instance.newSessionTargetMachineId = this.targetMachineId;
        AppStore.instance.newSessionTargetProjectId = gid;
      }
      AppStore.instance.showToast(L('Added project group “%@”', gid));
      AppStore.instance.closeSheet();
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.saving = false;
    }
  }

  build() {
    Column() {
      // Top Drag Grabber Pill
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

      // Header
      Row() {
        Row() {
          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: this.palette.inkSecondary,
              strokeWidth: 2.2,
            })
          }
          .width(30)
          .height(30)
          .borderRadius(15)
          .backgroundColor(this.palette.surfaceElevated)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.closeSheet();
          })
        }
        .width(72)

        Column({ space: 1 }) {
          Text(L('New Project Group'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          if (this.machineName().length > 0) {
            Text(this.machineName())
              .fontSize(11.5)
              .fontColor(this.palette.inkSecondary)
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Center)

        Row() {
          Button(L('Add'))
            .height(30)
            .padding({ left: 14, right: 14 })
            .fontSize(13.5)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(15)
            .enabled(this.canSaveGroup())
            .opacity(this.canSaveGroup() ? 1.0 : 0.42)
            .onClick(() => {
              this.saveGroup();
            })
        }
        .width(72)
        .justifyContent(FlexAlign.End)
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 6, bottom: 10 })
      .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })

      Scroll() {
        Column({ space: 18 }) {
          // Group Name, Root Folder & Description
          Column({ space: 8 }) {
            TextInput({ text: this.groupName, placeholder: L('Name') })
              .height(44)
              .fontSize(14.5)
              .fontColor(this.palette.ink)
              .placeholderColor(this.palette.inkTertiary)
              .placeholderFont({ size: 14.5, family: 'sans-serif' })
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })
              .onChange((v: string) => {
                this.groupName = v;
              })

            if (this.isGroupNameTaken()) {
              Text(L('“%@” is already a project here.', this.groupName.trim()))
                .fontSize(12)
                .fontColor(this.palette.danger)
                .padding({ left: 12 })
            }

            if (this.rootPath().length > 0) {
              Row({ space: 10 }) {
                FolderBadgeIconView({
                  sizeVp: 20,
                  color: this.palette.brandAccent,
                  badge: '',
                  cutoutHex: this.palette.surface,
                })
                Text(L('Root Folder'))
                  .fontSize(13.5)
                  .fontColor(this.palette.inkSecondary)
                Blank()
                Text(this.rootPath())
                  .fontSize(12.5)
                  .fontColor(this.palette.ink)
                  .maxLines(1)
                  .constraintSize({ maxWidth: 210 })
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
              .width('100%')
              .padding({ left: 14, right: 14, top: 11, bottom: 11 })
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })
            }

            TextInput({ text: this.descriptionInput, placeholder: L('Description') })
              .height(44)
              .fontSize(14)
              .fontColor(this.palette.ink)
              .placeholderColor(this.palette.inkTertiary)
              .placeholderFont({ size: 14, family: 'sans-serif' })
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })
              .onChange((v: string) => {
                this.descriptionInput = v;
              })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          // Multi-Repo Checklist
          Column({ space: 6 }) {
            Row() {
              Text(L('Repositories'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.inkSecondary)
              Blank()
              if (this.candidates.length > 0) {
                Text(L('%lld of %lld', this.selectedCandidates().length, this.candidates.length))
                  .fontSize(12)
                  .fontFeature('"tnum" 1')
                  .fontColor(this.palette.inkSecondary)
              }
            }
            .width('100%')
            .padding({ left: 12, right: 12 })

            Column() {
              if (this.loadingCandidates) {
                Row({ space: 10 }) {
                  MovingMarkView({
                    sizeVp: 18,
                    motion: 'pulse',
                    isDark: this.palette.isDark,
                  })
                  Text(L('Looking for repositories…'))
                    .fontSize(14)
                    .fontColor(this.palette.inkSecondary)
                }
                .width('100%')
                .padding(16)
              } else if (this.loadError.length > 0) {
                Text(L('Couldn’t list its repositories: %@', this.loadError))
                  .fontSize(13.5)
                  .fontColor(this.palette.danger)
                  .padding(16)
              } else if (this.candidates.length === 0) {
                Text(
                  this.rootPath().length === 0
                    ? L('This environment has no Git projects yet')
                    : L('No repositories in this folder')
                )
                  .fontSize(14)
                  .fontColor(this.palette.inkSecondary)
                  .padding(16)
              } else {
                ForEach(
                  this.candidates,
                  (cand: GroupRepoCandidate, idx: number) => {
                    this.renderCandidateRow(cand, idx < this.candidates.length - 1)
                  },
                  (cand: GroupRepoCandidate, idx: number) =>
                    `grp-c-${idx}-${this.candidates.length}-${cand.path}-${cand.selected}-${cand.defaultInNewSessions}`
                )
              }
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })

            Text(
              L(
                'A session works in the chosen repositories together, each in its own worktree. Choose at least two.'
              )
            )
              .fontSize(12)
              .fontColor(this.palette.inkTertiary)
              .padding({ left: 12, right: 12 })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 16, bottom: 28 })
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.Top)
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderCandidateRow(cand: GroupRepoCandidate, showDivider: boolean) {
    Column() {
      Column({ space: 10 }) {
        Row({ space: 12 }) {
          Stack({ alignContent: Alignment.Center }) {
            if (cand.selected) {
              HermeshSymbol({
                name: 'checkmark',
                sizeVp: 12,
                color: '#FFFFFF',
                strokeWidth: 2.3,
              })
            }
          }
          .width(22)
          .height(22)
          .borderRadius(11)
          .backgroundColor(cand.selected ? this.palette.brandAccent : 'transparent')
          .border({
            width: 1.5,
            color: cand.selected ? this.palette.brandAccent : this.palette.inkTertiary,
          })

          FolderBadgeIconView({
            sizeVp: 22,
            color: this.palette.brandAccent,
            badge: 'git',
            cutoutHex: this.palette.surface,
          })

          Column({ space: 2 }) {
            Row({ space: 6 }) {
              Text(cand.projectId)
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
              if (!cand.existing) {
                Text(L('New project'))
                  .fontSize(10.5)
                  .fontColor(this.palette.inkSecondary)
                  .backgroundColor(this.palette.surfaceElevated)
                  .borderRadius(6)
                  .padding({ left: 6, right: 6, top: 1, bottom: 1 })
              }
            }
            Text(`${cand.path}${cand.branch.length > 0 ? ` · ${cand.branch}` : ''}`)
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .onClick(() => {
          this.toggleCandidateSelection(cand.path);
        })

        if (cand.selected) {
          Row() {
            Text(L('In New Sessions'))
              .fontSize(12.5)
              .fontColor(this.palette.inkSecondary)
            Blank()
            Toggle({ type: ToggleType.Switch, isOn: cand.defaultInNewSessions })
              .selectedColor(this.palette.brandAccent)
              .enabled(!cand.defaultInNewSessions || this.defaultIncludedSelectedCount() > 1)
              .onChange((val: boolean) => {
                if (val !== cand.defaultInNewSessions) {
                  this.toggleDefaultInclusion(cand.path, val);
                }
              })
          }
          .width('100%')
          .padding({ left: 34 })
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 12 })

      if (showDivider) {
        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: 50 })
      }
    }
    .width('100%')
  }
}

// ----------------------------------------------------------------------------
// Sheet 2.7: Scope (All Projects Toggle + Per-Machine Project Checkboxes,
//            All Coding Agents Toggle + Agent Checkboxes -> saveGrantScope)
// ----------------------------------------------------------------------------

@Component
struct GrantScopeSheetPane {
  @Prop sheet: AppSheetEntry = createSheetEntry('Scope');
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State allProjects: boolean = false;
  @State projectKeys: Array<string> = [];
  @State allAgents: boolean = true;
  @State agents: Array<string> = [];
  @State ttlDays: number = 30;
  @State availableTtlDays: Array<number> = [7, 30, 90];
  @State saving: boolean = false;

  aboutToAppear(): void {
    const eng = AppStore.instance.getEngine();
    const initial: GrantScopeEditorDto =
      eng !== null ? eng.getGrantScopeEditor(this.sheet.id) : defaultGrantScope();
    this.allProjects = initial.allProjects;
    this.projectKeys = initial.projectKeys.slice();
    this.allAgents = initial.allAgents;
    this.agents = initial.agents.slice();
    this.ttlDays = initial.ttlDays > 0 ? initial.ttlDays : 30;
    this.availableTtlDays =
      initial.availableTtlDays.length > 0 ? initial.availableTtlDays.slice() : [7, 30, 90];
  }

  private grantLabel(): string {
    for (let i = 0; i < this.world.clients.length; i++) {
      const c = this.world.clients[i];
      if (c.grantId === this.sheet.id || c.clientId === this.sheet.id) {
        return c.label;
      }
    }
    return this.sheet.id;
  }

  private buildChoiceDto(): GrantScopeEditorDto {
    const draft: GrantScopeEditorDto = {
      allProjects: this.allProjects,
      projectKeys: this.projectKeys.slice(),
      allAgents: this.allAgents,
      agents: this.agents.slice(),
      ttlDays: this.ttlDays,
      availableTtlDays: this.availableTtlDays.slice(),
      isComplete: false,
    };
    draft.isComplete = isGrantScopeComplete(draft);
    return draft;
  }

  private isChoiceComplete(): boolean {
    return isGrantScopeComplete(this.buildChoiceDto());
  }

  private machineSections(): Array<MachineProjectSection> {
    const sectionsMap: Record<string, MachineProjectSection> = {};
    const order: Array<string> = [];
    for (let i = 0; i < this.world.projects.length; i++) {
      const p = this.world.projects[i];
      if (sectionsMap[p.machineId] === undefined) {
        let mName: string = p.machineId;
        let mPlatform: string = '';
        let mOnline: boolean = false;
        for (let j = 0; j < this.world.machines.length; j++) {
          if (this.world.machines[j].machineId === p.machineId) {
            mName =
              this.world.machines[j].name.length > 0
                ? this.world.machines[j].name
                : p.machineId;
            mPlatform = this.world.machines[j].platform;
            mOnline = this.world.machines[j].online;
            break;
          }
        }
        let mTrusted: boolean = false;
        for (let k = 0; k < this.world.devices.length; k++) {
          if (this.world.devices[k].machineId === p.machineId) {
            mTrusted = true;
            break;
          }
        }
        sectionsMap[p.machineId] = {
          machineId: p.machineId,
          machineName: mName,
          platform: mPlatform,
          online: mOnline,
          trusted: mTrusted,
          projects: [p],
        };
        order.push(p.machineId);
      } else {
        sectionsMap[p.machineId].projects.push(p);
      }
    }
    const out: Array<MachineProjectSection> = [];
    for (let i = 0; i < order.length; i++) {
      out.push(sectionsMap[order[i]]);
    }
    return out;
  }

  private listedCodingAgents(): Array<string> {
    const seen: Record<string, boolean> = {};
    const out: Array<string> = [];
    for (let i = 0; i < this.world.machines.length; i++) {
      const m = this.world.machines[i];
      for (let j = 0; j < m.agents.length; j++) {
        const ag = m.agents[j];
        if (ag.available && seen[ag.name] !== true) {
          seen[ag.name] = true;
        }
      }
    }
    for (let i = 0; i < this.agents.length; i++) {
      seen[this.agents[i]] = true;
    }
    for (let i = 0; i < KNOWN_CODING_AGENT_IDS.length; i++) {
      const id = KNOWN_CODING_AGENT_IDS[i];
      if (seen[id] === true) {
        out.push(id);
      }
    }
    return out;
  }

  private isProjectChecked(key: string): boolean {
    for (let i = 0; i < this.projectKeys.length; i++) {
      if (this.projectKeys[i] === key) return true;
    }
    return false;
  }

  private toggleProjectKey(key: string): void {
    triggerLightHaptic();
    if (this.isProjectChecked(key)) {
      this.projectKeys = this.projectKeys.filter((k: string) => k !== key);
    } else {
      this.projectKeys = this.projectKeys.concat([key]);
    }
  }

  private isAgentChecked(agent: string): boolean {
    for (let i = 0; i < this.agents.length; i++) {
      if (this.agents[i] === agent) return true;
    }
    return false;
  }

  private toggleAgent(agent: string): void {
    triggerLightHaptic();
    if (this.isAgentChecked(agent)) {
      this.agents = this.agents.filter((a: string) => a !== agent);
    } else {
      this.agents = this.agents.concat([agent]);
    }
  }

  private async saveScope(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.saving || !this.isChoiceComplete()) return;
    const label = this.grantLabel();
    this.saving = true;
    triggerLightHaptic();
    try {
      AppStore.instance.expectInAppSigning();
      await eng.saveGrantScope(this.sheet.id, this.buildChoiceDto());
      AppStore.instance.showToast(L('“%@” works with the new settings', label));
      AppStore.instance.closeSheet();
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.saving = false;
    }
  }

  build() {
    Column() {
      // Top Drag Grabber Pill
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

      // Header
      Row() {
        Row() {
          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: this.palette.inkSecondary,
              strokeWidth: 2.2,
            })
          }
          .width(30)
          .height(30)
          .borderRadius(15)
          .backgroundColor(this.palette.surfaceElevated)
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.closeSheet();
          })
        }
        .width(74)

        Text(L('What “%@” Can Use', this.grantLabel()))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)

        Row() {
          Button(L('Save'))
            .height(30)
            .padding({ left: 14, right: 14 })
            .fontSize(13.5)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(15)
            .enabled(!this.saving && this.isChoiceComplete())
            .opacity(!this.saving && this.isChoiceComplete() ? 1.0 : 0.42)
            .onClick(() => {
              this.saveScope();
            })
        }
        .width(74)
        .justifyContent(FlexAlign.End)
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 6, bottom: 10 })
      .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })

      Scroll() {
        Column({ space: 20 }) {
          // 1. Projects Scope Section
          Column({ space: 8 }) {
            Text(kitL('Projects'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 12 })

            Row({ space: 12 }) {
              Text(L('All projects (including ones added later)'))
                .fontSize(14.5)
                .fontColor(this.palette.ink)
                .layoutWeight(1)
              Toggle({ type: ToggleType.Switch, isOn: this.allProjects })
                .selectedColor(this.palette.brandAccent)
                .onChange((val: boolean) => {
                  this.allProjects = val;
                })
            }
            .width('100%')
            .padding({ left: 16, right: 16, top: 12, bottom: 12 })
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })

            if (!this.allProjects) {
              if (this.machineSections().length === 0) {
                Text(L('No projects yet. Add one on a machine’s page.'))
                  .fontSize(13.5)
                  .fontColor(this.palette.inkSecondary)
                  .padding({ left: 12, top: 4 })
              } else {
                ForEach(
                  this.machineSections(),
                  (sec: MachineProjectSection) => {
                    this.renderMachineProjectsSection(sec)
                  },
                  (sec: MachineProjectSection) => `sc-m-${sec.machineId}-${this.projectKeys.join(',')}`
                )
              }
            }
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          // 2. Coding Agents Scope Section
          Column({ space: 8 }) {
            Text(L('Coding Agents'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 12 })

            Row({ space: 12 }) {
              Text(L('All coding agents (including ones installed later)'))
                .fontSize(14.5)
                .fontColor(this.palette.ink)
                .layoutWeight(1)
              Toggle({ type: ToggleType.Switch, isOn: this.allAgents })
                .selectedColor(this.palette.brandAccent)
                .onChange((val: boolean) => {
                  this.allAgents = val;
                })
            }
            .width('100%')
            .padding({ left: 16, right: 16, top: 12, bottom: 12 })
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })

            if (!this.allAgents) {
              Column() {
                if (this.listedCodingAgents().length === 0) {
                  Text(L('No coding agent found on your machines.'))
                    .fontSize(13.5)
                    .fontColor(this.palette.inkSecondary)
                    .padding(16)
                } else {
                  ForEach(
                    this.listedCodingAgents(),
                    (ag: string, idx: number) => {
                      this.renderAgentCheckRow(ag, idx < this.listedCodingAgents().length - 1)
                    },
                    (ag: string, idx: number) =>
                      `sc-ag-${idx}-${this.listedCodingAgents().length}-${ag}-${this.isAgentChecked(ag)}`
                  )
                }
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .border({ width: 0.5, color: this.palette.border })
            }
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          if (!this.isChoiceComplete()) {
            Text(L('Choose at least one project, or All Projects, and one coding agent.'))
              .fontSize(12.5)
              .fontColor(this.palette.warning)
              .padding({ left: 12, right: 12 })
          }

          Text(
            L(
              'Once you confirm with Face ID, “%@” works with the new settings and the old ones stop working at once.',
              this.grantLabel()
            )
          )
            .fontSize(12)
            .fontColor(this.palette.inkTertiary)
            .padding({ left: 12, right: 12 })
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 16, bottom: 28 })
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.Top)
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderMachineProjectsSection(sec: MachineProjectSection) {
    Column({ space: 6 }) {
      Row({ space: 6 }) {
        EnvironmentBadgeView({
          platform: sec.platform,
          machineName: sec.machineName,
          online: sec.online,
          sizeVp: 18,
          tiled: false,
          showDot: false,
          isDark: this.palette.isDark,
        })
        Text(sec.machineName)
          .fontSize(12.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
        if (sec.trusted) {
          TrustedShieldGlyphView({
            sizeVp: 13,
            color: this.palette.success,
            checkColor: '#FFFFFF',
          })
        }
      }
      .padding({ left: 12, top: 4 })
      .alignItems(VerticalAlign.Center)

      Column() {
        ForEach(
          sec.projects,
          (p: ProjectDto, idx: number) => {
            this.renderProjectCheckRow(p, idx < sec.projects.length - 1)
          },
          (p: ProjectDto, idx: number) =>
            `sc-p-${idx}-${sec.projects.length}-${p.machineId}/${p.projectId}-${this.isProjectChecked(`${p.machineId}/${p.projectId}`)}`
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

  @Builder
  renderProjectCheckRow(p: ProjectDto, showDivider: boolean) {
    Column() {
      Row({ space: 12 }) {
        Stack({ alignContent: Alignment.Center }) {
          if (this.isProjectChecked(`${p.machineId}/${p.projectId}`)) {
            HermeshSymbol({
              name: 'checkmark',
              sizeVp: 12,
              color: '#FFFFFF',
              strokeWidth: 2.3,
            })
          }
        }
        .width(22)
        .height(22)
        .borderRadius(11)
        .backgroundColor(
          this.isProjectChecked(`${p.machineId}/${p.projectId}`) ? this.palette.brandAccent : 'transparent'
        )
        .border({
          width: 1.5,
          color: this.isProjectChecked(`${p.machineId}/${p.projectId}`)
            ? this.palette.brandAccent
            : this.palette.inkTertiary,
        })

        FolderBadgeIconView({
          sizeVp: 20,
          color: this.palette.brandAccent,
          badge: p.isGroup ? '' : 'git',
          cutoutHex: this.palette.surface,
        })

        Column({ space: 2 }) {
          Text(p.projectId)
            .fontSize(14.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.ink)
          if (p.path.length > 0) {
            Text(p.path)
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 12 })
      .onClick(() => {
        this.toggleProjectKey(`${p.machineId}/${p.projectId}`);
      })

      if (showDivider) {
        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: 50 })
      }
    }
    .width('100%')
  }

  @Builder
  renderAgentCheckRow(ag: string, showDivider: boolean) {
    Column() {
      Row({ space: 12 }) {
        Stack({ alignContent: Alignment.Center }) {
          if (this.isAgentChecked(ag)) {
            HermeshSymbol({
              name: 'checkmark',
              sizeVp: 12,
              color: '#FFFFFF',
              strokeWidth: 2.3,
            })
          }
        }
        .width(22)
        .height(22)
        .borderRadius(11)
        .backgroundColor(this.isAgentChecked(ag) ? this.palette.brandAccent : 'transparent')
        .border({
          width: 1.5,
          color: this.isAgentChecked(ag) ? this.palette.brandAccent : this.palette.inkTertiary,
        })

        AgentLogoView({
          agentId: ag,
          sizeVp: 26,
          isDark: this.palette.isDark,
        })

        Text(codingAgentTitle(ag))
          .fontSize(14.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
          .layoutWeight(1)
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 12, bottom: 12 })
      .onClick(() => {
        this.toggleAgent(ag);
      })

      if (showDivider) {
        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: 50 })
      }
    }
    .width('100%')
  }
}

// ----------------------------------------------------------------------------
// Sheet 2.8: Renew (7 / 30 / 90 Days Segmented Picker -> renewGrantTtl)
// ----------------------------------------------------------------------------

@Component
struct RenewGrantSheetPane {
  @Prop sheet: AppSheetEntry = createSheetEntry('Renew');
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State selectedDays: number = 30;
  @State busy: boolean = false;

  private grantLabel(): string {
    for (let i = 0; i < this.world.clients.length; i++) {
      const c = this.world.clients[i];
      if (c.grantId === this.sheet.id || c.clientId === this.sheet.id) {
        return c.label;
      }
    }
    return this.sheet.id;
  }

  private async confirmRenew(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy || this.sheet.id.length === 0) return;
    const label = this.grantLabel();
    const days = this.selectedDays;
    this.busy = true;
    triggerLightHaptic();
    try {
      AppStore.instance.expectInAppSigning();
      await eng.renewGrantTtl(this.sheet.id, days);
      AppStore.instance.showToast(L('Renewed “%@” for %lld days', label, days));
      AppStore.instance.closeSheet();
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.busy = false;
    }
  }

  build() {
    Column() {
      // Top Drag Grabber Pill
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

      Column({ space: 18 }) {
        Row() {
          Row() {
            Stack({ alignContent: Alignment.Center }) {
              HermeshSymbol({
                name: 'xmark',
                sizeVp: 14,
                color: this.palette.inkSecondary,
                strokeWidth: 2.2,
              })
            }
            .width(30)
            .height(30)
            .borderRadius(15)
            .backgroundColor(this.palette.surfaceElevated)
            .onClick(() => {
              triggerLightHaptic();
              AppStore.instance.closeSheet();
            })
          }
          .width(78)

          Text(L('Renew “%@”', this.grantLabel()))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .textAlign(TextAlign.Center)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)

          Row() {
            Button(L('Renew'))
              .height(30)
              .padding({ left: 14, right: 14 })
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(15)
              .enabled(!this.busy)
              .opacity(!this.busy ? 1.0 : 0.42)
              .onClick(() => {
                this.confirmRenew();
              })
          }
          .width(78)
          .justifyContent(FlexAlign.End)
        }
        .width('100%')

        // 7 / 30 / 90 Days Segmented Control
        Row({ space: 6 }) {
          this.renderDayOption(7)
          this.renderDayOption(30)
          this.renderDayOption(90)
        }
        .width('100%')
        .padding(4)
        .backgroundColor(this.palette.surfaceElevated)
        .borderRadius(14)

        Text(
          L(
            'Its projects and coding agents stay the same. Once you confirm with Face ID, “%@” works with the new expiry and the old grant stops working.',
            this.grantLabel()
          )
        )
          .fontSize(12.5)
          .fontColor(this.palette.inkSecondary)
      }
      .width('100%')
      .padding({ left: 20, right: 20, top: 8, bottom: 26 })
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
  }

  @Builder
  renderDayOption(days: number) {
    Column() {
      Text(L('%lld days', days))
        .fontSize(13.5)
        .fontFeature('"tnum" 1')
        .fontWeight(this.selectedDays === days ? FontWeight.Bold : FontWeight.Medium)
        .fontColor(this.selectedDays === days ? this.palette.ink : this.palette.inkSecondary)
    }
    .layoutWeight(1)
    .height(38)
    .justifyContent(FlexAlign.Center)
    .backgroundColor(this.selectedDays === days ? this.palette.surface : 'transparent')
    .borderRadius(10)
    .onClick(() => {
      triggerLightHaptic();
      this.selectedDays = days;
    })
  }
}

// ----------------------------------------------------------------------------
// Sheet 2.9: Wake (MANAGE / WEBHOOK / CHECK State Machine, splitWakeWebhookPaste,
//            saveClientWake, testClientWake, clearClientWake, One-Time Secret)
// ----------------------------------------------------------------------------

@Component
struct ClientWakeSheetPane {
  @Prop sheet: AppSheetEntry = createSheetEntry('Wake');
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State step: string = 'MANAGE'; // 'MANAGE' | 'WEBHOOK' | 'CHECK'
  @State wakeItem: WakeItemDto | null = null;
  @State wakeName: string = '';
  @State urlInput: string = '';
  @State keyInput: string = '';
  @State busy: boolean = false;
  @State checkResult: WakeSaveResultDto | null = null;
  @State savedNow: boolean = false;
  @State signingSecret: string = '';
  @State errorText: string = '';
  @State confirmStopOpen: boolean = false;

  private readonly sheetBackHandler: () => boolean = (): boolean => {
    if (this.confirmStopOpen) {
      if (!this.busy) {
        this.confirmStopOpen = false;
      }
      return true;
    }
    if (this.step === 'CHECK') {
      if (this.busy) {
        return true;
      }
      if (!this.savedNow) {
        this.step = 'WEBHOOK';
        return true;
      }
      return false;
    }
    if (this.step === 'WEBHOOK' && this.wakeItem !== null) {
      this.step = 'MANAGE';
      return true;
    }
    return false;
  };

  aboutToAppear(): void {
    AppStore.instance.setSheetBackHandler(this.sheetBackHandler);
    this.wakeName = this.sheet.extra;
    this.loadExistingWake();
  }

  aboutToDisappear(): void {
    if (AppStore.instance.sheetBackHandler === this.sheetBackHandler) {
      AppStore.instance.setSheetBackHandler(null);
    }
  }

  private resolvedClientId(): string {
    for (let i = 0; i < this.world.clients.length; i++) {
      const c = this.world.clients[i];
      if (c.clientId === this.sheet.id || c.grantId === this.sheet.id) {
        return c.clientId;
      }
    }
    return this.sheet.id;
  }

  private resolvedAgentLabel(): string {
    if (this.sheet.secondExtra.length > 0) return this.sheet.secondExtra;
    for (let i = 0; i < this.world.clients.length; i++) {
      const c = this.world.clients[i];
      if (c.clientId === this.sheet.id || c.grantId === this.sheet.id) {
        return c.label;
      }
    }
    return this.sheet.id;
  }

  private doorbellWho(): string {
    return this.wakeName.length > 0 ? this.wakeName : this.resolvedAgentLabel();
  }

  private canStepBack(): boolean {
    return (
      (this.step === 'WEBHOOK' && this.wakeItem !== null) ||
      (this.step === 'CHECK' && !this.busy && !this.savedNow)
    );
  }

  private isGrokCursorHost(): boolean {
    const host = extractUrlHost(this.urlInput).toLowerCase();
    return host.endsWith('cursor.sh');
  }

  private async loadExistingWake(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const cid = this.resolvedClientId();
    if (eng === null || cid.length === 0) {
      this.step = 'WEBHOOK';
      return;
    }
    try {
      const list = await eng.listClientWakes(cid);
      if (list !== null && list.length > 0) {
        let matched: WakeItemDto | null = null;
        for (let i = 0; i < list.length; i++) {
          if (list[i].name === this.wakeName) {
            matched = list[i];
            break;
          }
        }
        if (matched === null && this.wakeName.length === 0) {
          matched = list[0];
          this.wakeName = matched.name;
        }
        if (matched !== null && matched.url.length > 0) {
          this.wakeItem = matched;
          this.urlInput = matched.url;
          this.step = 'MANAGE';
          return;
        }
      }
      this.step = 'WEBHOOK';
    } catch {
      this.step = 'WEBHOOK';
    }
  }

  private handleWebhookFieldInput(rawText: string, intoField: string): void {
    const parts = splitWakeWebhookPaste(rawText);
    if (parts.url.length > 0 && (intoField === 'key' || parts.bearerKey.length > 0)) {
      this.urlInput = parts.url;
      this.keyInput = parts.bearerKey;
    } else if (intoField === 'url') {
      this.urlInput = rawText;
    } else {
      this.keyInput = rawText;
    }
  }

  private async pasteFromClipboardInto(intoField: string): Promise<void> {
    triggerLightHaptic();
    const clip = await readClipboardPlainText();
    if (clip.length > 0) {
      this.handleWebhookFieldInput(clip, intoField);
    }
  }

  private async saveAndWakeOnce(keepEvenIfFailed: boolean): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const cid = this.resolvedClientId();
    if (eng === null || cid.length === 0 || this.urlInput.trim().length === 0 || this.busy) return;
    this.step = 'CHECK';
    this.busy = true;
    this.checkResult = null;
    this.errorText = '';
    triggerLightHaptic();
    try {
      const res = await eng.saveClientWake(
        cid,
        this.wakeName,
        this.urlInput.trim(),
        this.keyInput.trim(),
        keepEvenIfFailed
      );
      this.checkResult = res;
      this.savedNow = res.wake !== null || res.ok || keepEvenIfFailed;
      this.signingSecret = res.signingSecret;
      if (res.wake !== null) {
        this.wakeItem = res.wake;
      }
    } catch (err) {
      this.errorText = err instanceof Error ? err.message : String(err);
      this.savedNow = false;
    } finally {
      this.busy = false;
    }
  }

  private async testExistingWake(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const cid = this.resolvedClientId();
    if (eng === null || cid.length === 0 || this.busy) return;
    this.busy = true;
    triggerLightHaptic();
    try {
      const res = await eng.testClientWake(cid, this.wakeName);
      if (res.wake !== null) {
        this.wakeItem = res.wake;
      }
      AppStore.instance.showToast(
        res.ok
          ? L('Webhook verified and working.')
          : wakeFailureReasonText(res.status, res.reason)
      );
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.busy = false;
    }
  }

  private async stopWakingNow(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    const cid = this.resolvedClientId();
    if (eng === null || cid.length === 0 || this.busy) return;
    const who = this.doorbellWho();
    this.busy = true;
    triggerLightHaptic();
    try {
      await eng.clearClientWake(cid, this.wakeName);
      this.confirmStopOpen = false;
      AppStore.instance.showToast(L('No longer waking %@', who));
      AppStore.instance.closeSheet();
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.busy = false;
    }
  }

  private recentRingsSlice(): Array<WakeRingDto> {
    if (this.wakeItem === null) return [];
    return this.wakeItem.recent.slice(0, 6);
  }

  build() {
    Stack() {
      Column() {
        // Top Drag Grabber Pill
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

        // Header
        Row() {
          if (this.canStepBack()) {
            Stack({ alignContent: Alignment.Center }) {
              HermeshSymbol({
                name: 'chevron.left',
                sizeVp: 16,
                color: this.palette.ink,
                strokeWidth: 2.2,
              })
            }
            .width(36)
            .height(36)
            .borderRadius(18)
            .backgroundColor(this.palette.surfaceElevated)
            .onClick(() => {
              triggerLightHaptic();
              this.sheetBackHandler();
            })
          } else {
            Row().width(36).height(36)
          }

          Text(L('Wake %@', this.doorbellWho()))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .textAlign(TextAlign.Center)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)

          Row() {
            Stack({ alignContent: Alignment.Center }) {
              HermeshSymbol({
                name: 'xmark',
                sizeVp: 14,
                color: this.palette.inkSecondary,
                strokeWidth: 2.2,
              })
            }
            .width(30)
            .height(30)
            .borderRadius(15)
            .backgroundColor(this.palette.surfaceElevated)
            .onClick(() => {
              triggerLightHaptic();
              AppStore.instance.closeSheet();
            })
          }
          .width(36)
          .justifyContent(FlexAlign.End)
        }
        .width('100%')
        .padding({ left: 20, right: 20, top: 6, bottom: 10 })

        Scroll() {
          Column({ space: 16 }) {
            if (this.step === 'WEBHOOK') {
              this.renderWebhookStep()
            } else if (this.step === 'CHECK') {
              this.renderCheckStep()
            } else {
              this.renderManageStep()
            }
          }
          .width('100%')
          .padding({ left: 20, right: 20, top: 6, bottom: 24 })
        }
        .width('100%')
        .constraintSize({ maxHeight: 540 })
        .align(Alignment.Top)
      }
      .width('100%')

      if (this.confirmStopOpen) {
        Stack() {
          Column()
            .width('100%')
            .height('100%')
            .backgroundColor('#66000000')
            .onClick(() => {
              this.confirmStopOpen = false;
            })
          Column({ space: 14 }) {
            Text(L('Stop waking %@?', this.doorbellWho()))
              .fontSize(17)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
              .textAlign(TextAlign.Center)
            Text(L('Hermesh stops calling its webhook. Its messages still wait for it.'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .textAlign(TextAlign.Center)
            Row({ space: 10 }) {
              Button(L('Cancel'))
                .layoutWeight(1)
                .height(42)
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.surfaceElevated)
                .fontColor(this.palette.ink)
                .borderRadius(21)
                .onClick(() => {
                  this.confirmStopOpen = false;
                })
              Button(L('Stop Waking'))
                .layoutWeight(1)
                .height(42)
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.danger)
                .fontColor('#FFFFFF')
                .borderRadius(21)
                .enabled(!this.busy)
                .opacity(!this.busy ? 1.0 : 0.42)
                .onClick(() => {
                  this.stopWakingNow();
                })
            }
            .width('100%')
          }
          .width('86%')
          .constraintSize({ maxWidth: 370 })
          .padding(20)
          .backgroundColor(this.palette.surface)
          .borderRadius(22)
          .border({ width: 0.5, color: this.palette.border })
        }
        .width('100%')
        .height('100%')
      }
    }
    .width('100%')
  }

  @Builder
  renderWebhookStep() {
    Column({ space: 14 }) {
      Text(L('Paste the URL and key'))
        .fontSize(12.5)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.palette.inkSecondary)
        .padding({ left: 8 })

      Column({ space: 10 }) {
        Row({ space: 8 }) {
          TextInput({ text: this.urlInput, placeholder: L('URL (POST to)') })
            .height(42)
            .fontFamily(this.urlInput.length > 0 ? 'monospace' : 'sans-serif')
            .fontSize(13.5)
            .fontColor(this.palette.ink)
            .placeholderColor(this.palette.inkTertiary)
            .placeholderFont({ size: 13.5, family: 'sans-serif' })
            .backgroundColor(this.palette.bg)
            .borderRadius(12)
            .layoutWeight(1)
            .onChange((v: string) => {
              this.handleWebhookFieldInput(v, 'url');
            })
          Button(L('Paste'))
            .height(34)
            .padding({ left: 14, right: 14 })
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(17)
            .onClick(() => {
              this.pasteFromClipboardInto('url');
            })
        }
        .width('100%')

        Row({ space: 8 }) {
          TextInput({ text: this.keyInput, placeholder: L('Key') })
            .height(42)
            .fontFamily(this.keyInput.length > 0 ? 'monospace' : 'sans-serif')
            .fontSize(13.5)
            .fontColor(this.palette.ink)
            .placeholderColor(this.palette.inkTertiary)
            .placeholderFont({ size: 13.5, family: 'sans-serif' })
            .backgroundColor(this.palette.bg)
            .borderRadius(12)
            .layoutWeight(1)
            .onChange((v: string) => {
              this.handleWebhookFieldInput(v, 'key');
            })
          Button(L('Paste'))
            .height(34)
            .padding({ left: 14, right: 14 })
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(17)
            .onClick(() => {
              this.pasteFromClipboardInto('key');
            })
        }
        .width('100%')
      }
      .width('100%')
      .padding(14)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })

      Text(
        L(
          'In Grok’s desktop app, open the routine the bot made: in its Webhook section, clicking “POST to” or “key” copies it. Pasting both into either box works too. The key stays in Hermesh; the bot never sees it.'
        )
      )
        .fontSize(12)
        .fontColor(this.palette.inkTertiary)
        .padding({ left: 6, right: 6 })

      Button(L('Wake It Once'))
        .width('100%')
        .height(46)
        .fontSize(15)
        .fontWeight(FontWeight.Medium)
        .backgroundColor(this.palette.brandAccent)
        .fontColor('#FFFFFF')
        .borderRadius(23)
        .enabled(this.urlInput.trim().length > 0 && !this.busy)
        .opacity(this.urlInput.trim().length > 0 && !this.busy ? 1.0 : 0.42)
        .onClick(() => {
          this.saveAndWakeOnce(false);
        })
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderCheckStep() {
    Column({ space: 14 }) {
      Column({ space: 10 }) {
        if (this.busy) {
          MovingMarkView({
            sizeVp: 28,
            motion: 'pulse',
            isDark: this.palette.isDark,
          })
          Text(L('Waking it…'))
            .fontSize(16)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Text(L('Hermesh wakes it once; it reads any messages already waiting.'))
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)
        } else if (this.checkResult !== null && this.checkResult.ok) {
          HermeshSymbol({
            name: 'checkmark.circle.fill',
            sizeVp: 44,
            color: this.palette.success,
          })

          Text(L('All Set'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
          Text(
            L(
              'It was just woken once, so it shows one more run. From now on, Hermesh wakes it like this when messages arrive.'
            )
          )
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)
          Text(L('Each time it’s woken, the bot runs once.'))
            .fontSize(12)
            .fontColor(this.palette.inkTertiary)
            .textAlign(TextAlign.Center)
        } else {
          HermeshSymbol({
            name: 'exclamationmark.circle.fill',
            sizeVp: 44,
            color: this.palette.danger,
          })

          Text(this.savedNow ? L('Saved, marked as not working') : L('It Didn’t Wake'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)

          Text(
            this.checkResult !== null
              ? wakeFailureReasonText(this.checkResult.status, this.checkResult.reason)
              : this.errorText
          )
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)
        }
      }
      .width('100%')
      .padding(18)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
      .alignItems(HorizontalAlign.Center)

      if (!this.busy) {
        if (this.savedNow && this.signingSecret.length > 0 && !this.isGrokCursorHost()) {
          Column({ space: 8 }) {
            Text(
              L(
                'Signing secret, only for a webhook you wrote yourself that checks signatures (shown this once)'
              )
            )
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.inkSecondary)

            Row({ space: 10 }) {
              Text(this.signingSecret)
                .fontFamily('monospace')
                .fontSize(12)
                .fontColor(this.palette.ink)
                .copyOption(CopyOptions.LocalDevice)
                .layoutWeight(1)
              Button(L('Copy'))
                .height(30)
                .padding({ left: 14, right: 14 })
                .fontSize(12.5)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(15)
                .onClick(() => {
                  triggerLightHaptic();
                  copyTextToClipboard(this.signingSecret);
                  AppStore.instance.showToast(L('Copied'));
                })
            }
            .width('100%')
            .padding(12)
            .backgroundColor(this.palette.surfaceCode)
            .borderRadius(14)
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }

        if (this.savedNow) {
          Button(L('Done'))
            .width('100%')
            .height(46)
            .fontSize(15)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(23)
            .onClick(() => {
              triggerLightHaptic();
              AppStore.instance.closeSheet();
            })
        } else {
          Row({ space: 10 }) {
            Button(L('Go Back'))
              .layoutWeight(1)
              .height(44)
              .fontSize(14.5)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(22)
              .onClick(() => {
                this.step = 'WEBHOOK';
              })
            if (this.checkResult !== null) {
              Button(L('Save Anyway'))
                .layoutWeight(1)
                .height(44)
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(22)
                .onClick(() => {
                  this.saveAndWakeOnce(true);
                })
            }
          }
          .width('100%')
        }
      }
    }
    .width('100%')
  }

  @Builder
  renderManageStep() {
    Column({ space: 16 }) {
      if (this.wakeItem !== null) {
        this.renderManageDetails()
      }

      Column({ space: 10 }) {
        Button(L('Wake It Once'))
          .width('100%')
          .height(46)
          .fontSize(15)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(23)
          .enabled(!this.busy)
          .opacity(!this.busy ? 1.0 : 0.42)
          .onClick(() => {
            this.testExistingWake();
          })

        Button(L('Replace URL and Key…'))
          .width('100%')
          .height(44)
          .fontSize(14.5)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(22)
          .onClick(() => {
            triggerLightHaptic();
            this.step = 'WEBHOOK';
          })

        Button(L('Stop Waking…'))
          .width('100%')
          .height(44)
          .fontSize(14.5)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.dangerSoft)
          .fontColor(this.palette.danger)
          .borderRadius(22)
          .onClick(() => {
            triggerLightHaptic();
            this.confirmStopOpen = true;
          })
      }
      .width('100%')
    }
    .width('100%')
  }

  @Builder
  renderManageDetails() {
    Column({ space: 14 }) {
      Column() {
        Row() {
          Text(L('Status'))
            .fontSize(14.5)
            .fontColor(this.palette.ink)
          Blank()
          Row({ space: 5 }) {
            HermeshSymbol({
              name:
                this.wakeItem !== null && this.wakeItem.state === 'on'
                  ? 'checkmark.circle.fill'
                  : 'exclamationmark.triangle.fill',
              sizeVp: 14,
              color:
                this.wakeItem !== null && this.wakeItem.state === 'on'
                  ? this.palette.success
                  : this.palette.danger,
            })
            Text(
              this.wakeItem !== null && this.wakeItem.state === 'on'
                ? L('Turned On')
                : L('Not working')
            )
              .fontSize(14)
              .fontWeight(FontWeight.Medium)
              .fontColor(
                this.wakeItem !== null && this.wakeItem.state === 'on'
                  ? this.palette.success
                  : this.palette.danger
              )
          }
          .alignItems(VerticalAlign.Center)
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 13, bottom: 13 })

        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: 16 })

        Row({ space: 10 }) {
          Text(L('Webhook'))
            .fontSize(14.5)
            .fontColor(this.palette.ink)
          Text(this.wakeItem !== null ? this.wakeItem.url : '')
            .fontFamily('monospace')
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .textAlign(TextAlign.End)
            .layoutWeight(1)
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 13, bottom: 13 })

        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: 16 })

        Row() {
          Text(L('Waiting messages'))
            .fontSize(14.5)
            .fontColor(this.palette.ink)
          Blank()
          Text(`${this.wakeItem !== null ? this.wakeItem.waiting : 0}`)
            .fontSize(14)
            .fontFeature('"tnum" 1')
            .fontColor(this.palette.inkSecondary)
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 13, bottom: 13 })
      }
      .width('100%')
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })

      if (this.wakeItem !== null && this.wakeItem.state !== 'on') {
        Text(wakeFailureReasonText(this.wakeItem.lastStatus, this.wakeItem.reason))
          .fontSize(12.5)
          .fontColor(this.palette.danger)
          .padding({ left: 10 })
      }

      Column({ space: 6 }) {
        Text(L('Recent'))
          .fontSize(12.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 10 })

        Column() {
          if (this.recentRingsSlice().length === 0) {
            Text(L('Not woken yet'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .padding(14)
          } else {
            ForEach(
              this.recentRingsSlice(),
              (ring: WakeRingDto, idx: number) => {
                this.renderWakeRingRow(ring, idx < this.recentRingsSlice().length - 1)
              },
              (ring: WakeRingDto, idx: number) =>
                `wr-${idx}-${this.recentRingsSlice().length}-${ring.atSec}-${ring.status}-${ring.isCheck}`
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
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder
  renderWakeRingRow(ring: WakeRingDto, showDivider: boolean) {
    Column() {
      Row({ space: 10 }) {
        Text(ring.atText)
          .fontSize(12.5)
          .fontFeature('"tnum" 1')
          .fontColor(this.palette.inkSecondary)
        Text(formatWakeRingLine(ring, this.wakeItem !== null ? this.wakeItem.name : ''))
          .fontSize(12.5)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.End)
          .layoutWeight(1)
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 11, bottom: 11 })

      if (showDivider) {
        Row() {
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
        }
        .width('100%')
        .padding({ left: 16 })
      }
    }
    .width('100%')
  }
}

// ----------------------------------------------------------------------------
// Sheet 2.10: ConnectAgent (CLI vs MCP Segmented Tabs, Personal Agent Selector,
//             Turn On MCP Gate, Copyable CLI Command / MCP URL)
// ----------------------------------------------------------------------------

@Component
struct ConnectAgentSheetPane {
  @Prop sheet: AppSheetEntry = createSheetEntry('ConnectAgent');
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State connectMethod: string = 'cli'; // 'cli' | 'mcp'
  @State selectedAgentId: string = 'claude';
  @State preferConnectorUrl: boolean = true;

  aboutToAppear(): void {
    this.connectMethod = this.sheet.flag ? 'mcp' : 'cli';
  }

  private currentAgent(): PersonalAgentSpec {
    for (let i = 0; i < PERSONAL_AGENTS.length; i++) {
      if (PERSONAL_AGENTS[i].id === this.selectedAgentId) {
        return PERSONAL_AGENTS[i];
      }
    }
    return PERSONAL_AGENTS[0];
  }

  private agentDisplayName(spec: PersonalAgentSpec): string {
    return this.connectMethod === 'cli' ? spec.cliName : spec.name;
  }

  private isAgentBlocked(spec: PersonalAgentSpec): boolean {
    return spec.onlyMode.length > 0 && spec.onlyMode !== this.connectMethod;
  }

  private canUseConnectorUrl(): boolean {
    const ag = this.currentAgent();
    const url = mcpConnectorAddress(this.world.status);
    return this.connectMethod === 'mcp' && ag.connector && url.length > 0;
  }

  private isShowingConnectorUrl(): boolean {
    return this.canUseConnectorUrl() && this.preferConnectorUrl;
  }

  private activeInstructionText(): string {
    const ag = this.currentAgent();
    const dispName = this.agentDisplayName(ag);
    if (this.connectMethod === 'cli') {
      return buildCliConnectMessage(this.world.status, dispName);
    }
    if (this.isShowingConnectorUrl()) {
      return mcpConnectorAddress(this.world.status);
    }
    return buildMcpConnectMessage(this.world.status, dispName);
  }

  private pendingClientPairing(): PairingDto | null {
    for (let i = 0; i < this.world.pairings.length; i++) {
      if (this.world.pairings[i].kind === 'client') {
        return this.world.pairings[i];
      }
    }
    return null;
  }

  private pendingClientPairingTitle(): string {
    const p = this.pendingClientPairing();
    return p !== null ? pairingRequestTitle(p) : '';
  }

  private openPendingClientPairing(): void {
    const p = this.pendingClientPairing();
    if (p !== null) {
      AppStore.instance.openSheet(createSheetEntry('Pairing', p.code));
    }
  }

  private openMcpDisclosureSheet(): void {
    triggerLightHaptic();
    const s: AppSheetEntry = createSheetEntry('McpOn');
    s.flag = true;
    AppStore.instance.openSheet(s);
  }

  build() {
    Column() {
      // Top Drag Grabber Pill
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

      // Header
      Row() {
        Row().width(30).height(30)
        Text(L('Connect Your Agent'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
          .layoutWeight(1)
        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'xmark',
            sizeVp: 14,
            color: this.palette.inkSecondary,
            strokeWidth: 2.2,
          })
        }
        .width(30)
        .height(30)
        .borderRadius(15)
        .backgroundColor(this.palette.surfaceElevated)
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.closeSheet();
        })
      }
      .width('100%')
      .padding({ left: 20, right: 20, top: 6, bottom: 10 })

      Scroll() {
        Column({ space: 14 }) {
          // CLI vs MCP Segmented Tabs
          Row({ space: 4 }) {
            this.renderMethodTab('cli')
            this.renderMethodTab('mcp')
          }
          .width('100%')
          .padding(3)
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(12)

          if (this.connectMethod === 'mcp' && !this.world.status.mcpAllowed) {
            // MCP Off Gate -> Opens McpOn sheet with flag = true
            Column({ space: 10 }) {
              Stack({ alignContent: Alignment.Center }) {
                HermeshSymbol({
                  name: 'lock',
                  sizeVp: 18,
                  color: this.palette.inkSecondary,
                })
              }
              .width(40)
              .height(40)
              .borderRadius(20)
              .backgroundColor(this.palette.surfaceElevated)

              Text(L('MCP Connections Are Off'))
                .fontSize(16)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
                .textAlign(TextAlign.Center)
              Text(
                L(
                  'An MCP connection’s key is held by %@, not by the agent. If the server is compromised, an attacker can act as these connections. An agent that can run commands should use the CLI.',
                  mcpServerName(this.world.status)
                )
              )
                .fontSize(12.5)
                .fontColor(this.palette.inkSecondary)
                .textAlign(TextAlign.Center)
            }
            .width('100%')
            .padding(18)
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.border })
            .alignItems(HorizontalAlign.Center)

            Button(L('Turn On MCP Connections…'))
              .width('100%')
              .height(46)
              .fontSize(15)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(23)
              .onClick(() => {
                this.openMcpDisclosureSheet();
              })
          } else {
            // Trust Line
            Column({ space: 3 }) {
              Row({ space: 6 }) {
                if (this.connectMethod === 'cli') {
                  TrustedShieldGlyphView({
                    sizeVp: 15,
                    color: this.palette.success,
                    checkColor: '#FFFFFF',
                  })
                } else {
                  HermeshSymbol({
                    name: 'exclamationmark.triangle.fill',
                    sizeVp: 15,
                    color: this.palette.warning,
                  })
                }
                Text(
                  this.connectMethod === 'cli'
                    ? L('End-to-end encrypted · zero trust')
                    : L('Connects through %@, which holds its key', mcpServerName(this.world.status))
                )
                  .fontSize(12.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.connectMethod === 'cli' ? this.palette.success : this.palette.warning)
                  .layoutWeight(1)
              }
              .width('100%')
              .alignItems(VerticalAlign.Center)

              Text(
                this.connectMethod === 'cli'
                  ? L('Only the agent holds its key: the server can’t act as it, even if it is compromised.')
                  : L('It can act as this agent within what you approve.')
              )
                .fontSize(12)
                .fontColor(this.palette.inkSecondary)
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)

            // Personal Agent Selector Row
            Row({ space: 6 }) {
              ForEach(
                PERSONAL_AGENTS,
                (spec: PersonalAgentSpec) => {
                  this.renderPersonalAgentTile(spec)
                },
                (spec: PersonalAgentSpec) =>
                  `pa-${spec.id}-${this.selectedAgentId === spec.id}-${this.connectMethod}`
              )
            }
            .width('100%')

            if (this.isAgentBlocked(this.currentAgent())) {
              this.renderBlockedAgentNotice()
            } else {
              // Optional Connector vs Message Segmented Sub-Tab
              if (this.canUseConnectorUrl()) {
                Row({ space: 4 }) {
                  this.renderConnectorSubTab(true)
                  this.renderConnectorSubTab(false)
                }
                .width('100%')
                .padding(3)
                .backgroundColor(this.palette.surfaceElevated)
                .borderRadius(11)
              }

              Text(
                this.isShowingConnectorUrl()
                  ? L('Add this connector in %@', this.agentDisplayName(this.currentAgent()))
                  : L('Send this to %@', this.agentDisplayName(this.currentAgent()))
              )
                .fontSize(13)
                .fontColor(this.palette.inkSecondary)
                .width('100%')

              // Copyable Instruction / URL Box
              Scroll() {
                Text(this.activeInstructionText())
                  .fontFamily(this.isShowingConnectorUrl() ? 'monospace' : 'sans-serif')
                  .fontSize(this.isShowingConnectorUrl() ? 12.5 : 13.5)
                  .lineHeight(19)
                  .fontColor(this.palette.ink)
                  .copyOption(CopyOptions.LocalDevice)
                  .width('100%')
              }
              .width('100%')
              .constraintSize({ maxHeight: 156 })
              .align(Alignment.Top)
              .padding(14)
              .backgroundColor(this.palette.surfaceCode)
              .borderRadius(16)
              .border({ width: 0.5, color: this.palette.border })

              // Waiting Indicator or Live Pairing Banner
              if (this.pendingClientPairing() !== null) {
                Button(this.pendingClientPairingTitle())
                  .width('100%')
                  .height(44)
                  .fontSize(13.5)
                  .fontWeight(FontWeight.Medium)
                  .backgroundColor(this.palette.successSoft)
                  .fontColor(this.palette.success)
                  .borderRadius(22)
                  .onClick(() => {
                    triggerLightHaptic();
                    this.openPendingClientPairing();
                  })
              } else {
                Row({ space: 8 }) {
                  MovingMarkView({
                    sizeVp: 18,
                    motion: 'wait',
                    isDark: this.palette.isDark,
                  })
                  Text(
                    this.connectMethod === 'mcp'
                      ? L('Once connected, its request shows up here.')
                      : L('Once it runs it, its request shows up here.')
                  )
                    .fontSize(12)
                    .fontColor(this.palette.inkSecondary)
                    .layoutWeight(1)
                }
                .width('100%')
                .alignItems(VerticalAlign.Center)
              }

              Row({ space: 8 }) {
                HermeshSymbol({
                  name: 'doc.on.doc',
                  sizeVp: 16,
                  color: '#FFFFFF',
                })
                Text(L('Copy'))
                  .fontSize(15)
                  .fontWeight(FontWeight.Medium)
                  .fontColor('#FFFFFF')
              }
              .width('100%')
              .height(46)
              .justifyContent(FlexAlign.Center)
              .alignItems(VerticalAlign.Center)
              .backgroundColor(this.palette.brandAccent)
              .borderRadius(23)
              .onClick(() => {
                triggerLightHaptic();
                copyTextToClipboard(this.activeInstructionText());
                AppStore.instance.showToast(L('Copied'));
              })
            }
          }
        }
        .width('100%')
        .padding({ left: 20, right: 20, top: 4, bottom: 22 })
      }
      .width('100%')
      .constraintSize({ maxHeight: 550 })
      .align(Alignment.Top)
    }
    .width('100%')
  }

  @Builder
  renderMethodTab(tag: string) {
    Column() {
      Text(
        tag === 'cli'
          ? L('CLI · Recommended')
          : this.world.status.mcpAllowed
            ? 'MCP'
            : L('MCP · Off')
      )
        .fontSize(12.5)
        .fontWeight(this.connectMethod === tag ? FontWeight.Bold : FontWeight.Medium)
        .fontColor(this.connectMethod === tag ? this.palette.ink : this.palette.inkSecondary)
    }
    .layoutWeight(1)
    .height(34)
    .justifyContent(FlexAlign.Center)
    .backgroundColor(this.connectMethod === tag ? this.palette.surface : 'transparent')
    .borderRadius(9)
    .onClick(() => {
      triggerLightHaptic();
      this.connectMethod = tag;
    })
  }

  @Builder
  renderConnectorSubTab(useConnector: boolean) {
    Column() {
      Text(useConnector ? L('Connector') : L('Message'))
        .fontSize(12.5)
        .fontWeight(this.preferConnectorUrl === useConnector ? FontWeight.Bold : FontWeight.Medium)
        .fontColor(this.preferConnectorUrl === useConnector ? this.palette.ink : this.palette.inkSecondary)
    }
    .layoutWeight(1)
    .height(32)
    .justifyContent(FlexAlign.Center)
    .backgroundColor(this.preferConnectorUrl === useConnector ? this.palette.surface : 'transparent')
    .borderRadius(8)
    .onClick(() => {
      triggerLightHaptic();
      this.preferConnectorUrl = useConnector;
    })
  }

  @Builder
  renderPersonalAgentTile(spec: PersonalAgentSpec) {
    Column({ space: 5 }) {
      Column() {
        Column() {
          AgentLogoView({
            agentId: spec.logoId.length > 0 ? spec.logoId : spec.name,
            sizeVp: 44,
            isDark: this.palette.isDark,
          })
        }
        .grayscale(this.isAgentBlocked(spec) ? 1 : 0)
        .opacity(this.isAgentBlocked(spec) ? 0.42 : 1.0)
      }
      .padding(3)
      .borderRadius(15)
      .border({
        width: this.selectedAgentId === spec.id ? 2 : 0,
        color: this.isAgentBlocked(spec) ? this.palette.inkSecondary : this.palette.brandAccent,
      })

      if (this.isAgentBlocked(spec)) {
        Text(spec.onlyMode === 'mcp' ? L('MCP only') : L('Use CLI'))
          .fontSize(9.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.inkSecondary)
          .maxLines(1)
      }

      Text(this.agentDisplayName(spec))
        .fontSize(11)
        .fontWeight(this.selectedAgentId === spec.id ? FontWeight.Bold : FontWeight.Regular)
        .fontColor(this.selectedAgentId === spec.id ? this.palette.ink : this.palette.inkSecondary)
        .maxLines(1)
        .textAlign(TextAlign.Center)
    }
    .layoutWeight(1)
    .alignItems(HorizontalAlign.Center)
    .onClick(() => {
      triggerLightHaptic();
      this.selectedAgentId = spec.id;
    })
  }

  @Builder
  renderBlockedAgentNotice() {
    Column({ space: 12 }) {
      Column({ space: 8 }) {
        Text(
          this.connectMethod === 'cli'
            ? L('%@ can’t use the CLI', this.agentDisplayName(this.currentAgent()))
            : L('Connect %@ with the CLI', this.agentDisplayName(this.currentAgent()))
        )
          .fontSize(15.5)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)

        Text(
          this.connectMethod === 'cli'
            ? L(
                '%@ is a chat app: it can’t run commands or keep a key of its own, so the CLI can’t connect it. It connects through MCP only.',
                this.agentDisplayName(this.currentAgent())
              )
            : L(
                '%@ can run commands. With the CLI its key stays with it, and nothing goes through %@.',
                this.agentDisplayName(this.currentAgent()),
                mcpServerName(this.world.status)
              )
        )
          .fontSize(12.5)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)
      }
      .width('100%')
      .padding(16)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })

      Button(this.connectMethod === 'cli' ? L('Use MCP') : L('Use the CLI'))
        .width('100%')
        .height(44)
        .fontSize(14.5)
        .fontWeight(FontWeight.Medium)
        .backgroundColor(this.palette.brandAccent)
        .fontColor('#FFFFFF')
        .borderRadius(22)
        .onClick(() => {
          triggerLightHaptic();
          this.connectMethod = this.connectMethod === 'cli' ? 'mcp' : 'cli';
        })
    }
    .width('100%')
  }
}

// ----------------------------------------------------------------------------
// Sheet 2.11: McpOn (Custodian Disclosure + Confirmation Toggle -> setMcpAllowed)
// ----------------------------------------------------------------------------

@Component
struct McpOnDisclosureSheetPane {
  @Prop sheet: AppSheetEntry = createSheetEntry('McpOn');
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State understood: boolean = false;
  @State busy: boolean = false;

  private returnOrClose(mcpNowOn: boolean): void {
    if (this.sheet.flag) {
      const next: AppSheetEntry = createSheetEntry('ConnectAgent');
      next.flag = mcpNowOn;
      AppStore.instance.openSheet(next);
    } else {
      AppStore.instance.closeSheet();
    }
  }

  private async turnOnMcp(): Promise<void> {
    const eng = AppStore.instance.getEngine();
    if (eng === null || !this.understood || this.busy) return;
    this.busy = true;
    triggerLightHaptic();
    try {
      AppStore.instance.expectInAppSigning();
      await eng.setMcpAllowed(true);
      this.returnOrClose(true);
    } catch (err) {
      AppStore.instance.showProblem(err instanceof Error ? err.message : String(err));
    } finally {
      this.busy = false;
    }
  }

  build() {
    Column() {
      // Top Drag Grabber Pill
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

      // Header
      Row() {
        Row().width(30).height(30)
        Text(L('Turn On MCP Connections?'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)
          .layoutWeight(1)
        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'xmark',
            sizeVp: 14,
            color: this.palette.inkSecondary,
            strokeWidth: 2.2,
          })
        }
        .width(30)
        .height(30)
        .borderRadius(15)
        .backgroundColor(this.palette.surfaceElevated)
        .onClick(() => {
          triggerLightHaptic();
          this.returnOrClose(false);
        })
      }
      .width('100%')
      .padding({ left: 20, right: 20, top: 6, bottom: 10 })

      Scroll() {
        Column({ space: 14 }) {
          Text(
            L(
              'Cloud apps such as ChatGPT and Claude connect only through MCP. An MCP connection’s key is held by %@, not by the agent.',
              mcpServerName(this.world.status)
            )
          )
            .fontSize(13.5)
            .fontColor(this.palette.inkSecondary)

          Row({ space: 10 }) {
            HermeshSymbol({
              name: 'exclamationmark.triangle.fill',
              sizeVp: 16,
              color: this.palette.warning,
            })
            Text(
              L(
                'If %@ is compromised, an attacker can act as your MCP connections: read and write files and run commands in the projects you approved for them, and read those tasks.',
                mcpServerName(this.world.status)
              )
            )
              .fontSize(13)
              .fontColor(this.palette.warning)
              .layoutWeight(1)
          }
          .width('100%')
          .padding(14)
          .backgroundColor(this.palette.warningSoft)
          .borderRadius(16)
          .alignItems(VerticalAlign.Top)

          Text(
            L(
              'You still approve each connection, which expires after 30 days. You can turn this off at any time: every MCP connection is then disconnected. CLI connections are end-to-end encrypted and zero trust, and are not affected.'
            )
          )
            .fontSize(12)
            .fontColor(this.palette.inkTertiary)

          Row({ space: 12 }) {
            Text(
              L('I understand: once on, these connections are only as safe as %@.', mcpServerName(this.world.status))
            )
              .fontSize(13.5)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            Toggle({ type: ToggleType.Switch, isOn: this.understood })
              .selectedColor(this.palette.brandAccent)
              .onChange((val: boolean) => {
                this.understood = val;
              })
          }
          .width('100%')
          .padding({ left: 16, right: 16, top: 13, bottom: 13 })
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.border })
          .onClick(() => {
            this.understood = !this.understood;
          })

          Row({ space: 8 }) {
            HermeshSymbol({
              name: 'lock',
              sizeVp: 16,
              color: '#FFFFFF',
            })
            Text(L('Turn On'))
              .fontSize(15)
              .fontWeight(FontWeight.Medium)
              .fontColor('#FFFFFF')
          }
          .width('100%')
          .height(46)
          .justifyContent(FlexAlign.Center)
          .alignItems(VerticalAlign.Center)
          .backgroundColor(this.palette.brandAccent)
          .borderRadius(23)
          .enabled(this.understood && !this.busy)
          .opacity(this.understood && !this.busy ? 1.0 : 0.42)
          .onClick(() => {
            this.turnOnMcp();
          })
        }
        .width('100%')
        .padding({ left: 20, right: 20, top: 4, bottom: 24 })
      }
      .width('100%')
      .constraintSize({ maxHeight: 520 })
      .align(Alignment.Top)
    }
    .width('100%')
  }
}
